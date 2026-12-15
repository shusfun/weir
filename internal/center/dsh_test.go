package center

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/dsh"
)

// fakeDSH 模拟 dsh Web：GET /?token=<启动令牌> 换会话 Cookie，其余请求都要带这个 Cookie。
type fakeDSH struct {
	mu   sync.Mutex
	seen []*http.Request
	srv  *httptest.Server
}

const fakeLaunchToken = "launch-token-test"

func newFakeDSH(t *testing.T) *fakeDSH {
	f := &fakeDSH{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.seen = append(f.seen, r.Clone(r.Context()))
		f.mu.Unlock()
		if r.URL.Path == "/" && r.URL.Query().Get("token") != "" {
			if r.URL.Query().Get("token") != fakeLaunchToken {
				w.WriteHeader(401)
				return
			}
			w.Header().Set("Set-Cookie", "dsh-auth-x=v1; Path=/; HttpOnly; SameSite=Strict")
			w.Header().Set("X-Frame-Options", "DENY")
			w.WriteHeader(303)
			return
		}
		if c, err := r.Cookie("dsh-auth-x"); err != nil || c.Value != "v1" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		_, _ = w.Write([]byte("dsh-ok"))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDSH) last() *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[len(f.seen)-1]
}

type browser struct {
	t       *testing.T
	s       *Server
	r       http.Handler
	cookies map[string]string
}

// get 模拟浏览器请求 dsh 子域名；headers 为 Fetch Metadata 等。
func (b *browser) get(target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	req.RemoteAddr = "198.51.100.7:4000"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for k, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec := closeNotifyRecorder{httptest.NewRecorder()}
	b.r.ServeHTTP(rec, req)
	w := rec.ResponseRecorder
	for _, c := range w.Result().Cookies() {
		b.cookies[c.Name] = c.Value
	}
	return w
}

// closeNotifyRecorder 补上真实服务里 ResponseWriter 具备的 CloseNotify（gin 的包装会转调它）。
type closeNotifyRecorder struct{ *httptest.ResponseRecorder }

func (closeNotifyRecorder) CloseNotify() <-chan bool { return make(chan bool) }

var iframeNav = map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}

func TestDSHGatewayOnlyOpensFromConsoleDrawer(t *testing.T) {
	s, admin := newInstalledServer(t)
	f := newFakeDSH(t)
	s.dsh.endpoint = func() (string, string, bool) { return strings.TrimPrefix(f.srv.URL, "http://"), fakeLaunchToken, true }

	// 子域名必须与控制台同站、不同源；启用、改地址、停用都直接生效，不要求密码。
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.other.net"}, 400)
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "example.com"}, 400)
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "DSH.example.com"}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com", "auto_analyze": true}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "k3f9x2.example.com"}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": false, "domain": "dsh.example.com"}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com"}, 200)
	s.reconcileDSH(t.Context())
	if s.dshDomain() != "dsh.example.com" {
		t.Fatalf("domain = %q", s.dshDomain())
	}
	// 控制台的 CSP 用站点通配，不写具体的 dsh 子域名；登录前的页面也一样。
	for _, c := range []*testClient{admin, {t: t, router: admin.router}} {
		csp := c.do("GET", "/gates", nil, nil).Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-src 'self' https://*.example.com:*") || strings.Contains(csp, "dsh.example.com") {
			t.Fatalf("console csp = %s", csp)
		}
	}

	b := &browser{t: t, s: s, r: s.Router(), cookies: map[string]string{}}
	// 没有任何凭据：直接访问、伪造导航头、访问 Weir 接口路径、明文 HTTP，都是同一个空正文 404，且不会碰到 dsh。
	for _, h := range []map[string]string{nil, iframeNav, {"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}} {
		for _, p := range []string{"https://dsh.example.com/", "https://dsh.example.com/api/v1/me", "https://dsh.example.com/api/remote.mux", "https://dsh.example.com/healthz", "http://dsh.example.com/"} {
			assertDSHDenied(t, b.get(p, h), p)
		}
	}
	if len(f.seen) != 0 {
		t.Fatal("dsh must not see unauthenticated requests")
	}

	ticket := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/ticket", nil, 200)["url"].(string)
	u, _ := url.Parse(ticket)
	if u.Host != "dsh.example.com" || u.Path != dshOpenPath {
		t.Fatalf("ticket url = %s", ticket)
	}
	tParam := u.Query().Get("t")
	if mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, 200)["reached"] != false {
		t.Fatal("ticket must not be marked reached before iframe navigation")
	}
	open := "https://dsh.example.com" + u.RequestURI()
	// 票据只能在 iframe 里使用。
	if w := b.get(open, map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}); w.Code != 404 {
		t.Fatalf("top-level open = %d", w.Code)
	}
	if mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, 200)["reached"] != false {
		t.Fatal("rejected top-level navigation must not mark ticket reached")
	}
	w := b.get(open, iframeNav)
	if w.Code != 303 || b.cookies["dsh-auth-x"] != "v1" || len(b.cookies[dshGateCookie]) != 64 {
		t.Fatalf("open = %d %v", w.Code, b.cookies)
	}
	if mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, 200)["reached"] != true {
		t.Fatal("iframe navigation must mark ticket reached for the issuing session")
	}
	if strings.Contains(w.Header().Get("Location"), "token") || f.last().Host != "dsh.example.com" {
		t.Fatalf("launch token must stay server side; host = %s", f.last().Host)
	}
	// 票据只能用一次（换一个新浏览器也不行）。
	other := &browser{t: t, s: s, r: b.r, cookies: map[string]string{}}
	if w := other.get(open, iframeNav); w.Code != 404 {
		t.Fatalf("ticket reuse = %d", w.Code)
	}

	// 有了会话：iframe 里可以用，只转发 dsh 自己的 Cookie，允许控制台嵌入。
	b.cookies[sessionCookie] = "console-session-must-not-leak"
	w = b.get("https://dsh.example.com/", iframeNav)
	if w.Code != 200 || w.Body.String() != "dsh-ok" {
		t.Fatalf("iframe = %d %s", w.Code, w.Body.String())
	}
	fwd := f.last()
	if c := fwd.Header.Get("Cookie"); c != "dsh-auth-x=v1" || fwd.Host != "dsh.example.com" {
		t.Fatalf("forwarded cookie = %q host = %s", c, fwd.Host)
	}
	if w.Header().Get("X-Frame-Options") != "" || w.Header().Get("Content-Security-Policy") != "frame-ancestors https://example.com" {
		t.Fatalf("frame headers = %v", w.Header())
	}
	if w := b.get("https://dsh.example.com/api/session/list", map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}); w.Code != 200 {
		t.Fatalf("api = %d", w.Code)
	}
	// WebSocket 握手（Chromium 不带 Fetch Metadata）按 Origin 判断：只接受 dsh 子域名自己发起的。
	ws := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Origin": "https://dsh.example.com"}
	if w := b.get("https://dsh.example.com/api/remote.mux", ws); w.Code == 404 {
		t.Fatalf("same-origin websocket = %d", w.Code)
	}
	ws["Origin"] = "https://example.com"
	if w := b.get("https://dsh.example.com/api/remote.mux", ws); w.Code != 404 {
		t.Fatalf("websocket from the console origin = %d", w.Code)
	}
	// 带着会话也不能在顶层窗口打开，也不能从别的网站发起。
	if w := b.get("https://dsh.example.com/", map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}); w.Code != 404 {
		t.Fatalf("top level = %d", w.Code)
	}
	if w := b.get("https://dsh.example.com/api/session/list", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors"}); w.Code != 404 {
		t.Fatalf("cross site = %d", w.Code)
	}
	// 明文 HTTP 即使带着会话也拒绝。
	assertDSHDenied(t, b.get("http://dsh.example.com/", iframeNav), "plain http")
	// dsh 未运行：子域名同样只是空 404，原因只在控制台的 dsh 窗口里由 Weir 显示。
	s.dsh.endpoint = func() (string, string, bool) { return "", "", false }
	assertDSHDenied(t, b.get("https://dsh.example.com/", iframeNav), "dsh stopped")
	s.dsh.endpoint = func() (string, string, bool) { return strings.TrimPrefix(f.srv.URL, "http://"), fakeLaunchToken, true }
	// 管理员退出登录后立即失效。
	mustJSON(t, admin, "POST", "/api/v1/auth/logout", nil, 200)
	assertDSHDenied(t, b.get("https://dsh.example.com/", iframeNav), "after logout")
}

// assertDSHDenied：拒绝只有一种样子——404、空正文、没有 Weir 的响应头。
func assertDSHDenied(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	if w.Code != 404 || w.Body.Len() != 0 {
		t.Fatalf("%s = %d %q", what, w.Code, w.Body.String())
	}
	for k := range w.Header() {
		if k != "Content-Length" && k != "Date" {
			t.Fatalf("%s leaks header %s", what, k)
		}
	}
}

func TestDefenseLayaThenDraftThenConfirmedBlock(t *testing.T) {
	s, admin := newInstalledServer(t)
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var layaBodies []string
	laya := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		layaBodies = append(layaBodies, r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(b))
		mu.Unlock()
		if strings.Contains(r.URL.Path, "/api/version") {
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.19.0"})
			return
		}
		if strings.Contains(r.URL.Path, "/api/show") {
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": "2840506e1f978aeb696a6f84af43ecc7fca95754cb63a67bafe6132532d384eb"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"category": map[string]any{"choice": "suspicious", "confidence": 0.9}}})
	}))
	defer laya.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", map[string]any{"enabled": true, "url": "http://example.com", "model": "observer", "key": "laya-key"}, 400)
	view := mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", map[string]any{"enabled": false, "url": laya.URL, "model": "observer", "key": "laya-key"}, 200)
	if strings.Contains(mustString(view), "laya-key") || view["key_set"] != true {
		t.Fatalf("laya view = %v", view)
	}
	if v := mustJSON(t, admin, "POST", "/api/v1/admin/defense/laya/test", nil, 200); v["verdict"].(map[string]any)["category"] != "suspicious" {
		t.Fatalf("test = %v", v)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", map[string]any{"enabled": true, "url": laya.URL, "model": "observer"}, 200)

	// 同一来源连续登录失败：规则产生安全事件。
	attacker := &testClient{t: t, router: s.Router()}
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest("POST", "https://example.com/api/v1/auth/login", strings.NewReader(`{"email":"admin@example.test","password":"nope"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "203.0.113.9:5000"
		w := httptest.NewRecorder()
		attacker.router.ServeHTTP(w, req)
	}
	if err := s.ObserveSecurity(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	events := mustJSON(t, admin, "GET", "/api/v1/admin/defense/events", nil, 200)["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("events = %v", events)
	}
	ev := events[0].(map[string]any)
	if ev["kind"] != "repeated-login-failure" || ev["laya"].(map[string]any)["category"] != "suspicious" || ev["failed_logins_10m"].(float64) < 5 {
		t.Fatalf("event = %v", ev)
	}
	mu.Lock()
	all := strings.Join(layaBodies, "\n")
	mu.Unlock()
	if strings.Contains(all, "203.0.113.9") || !strings.Contains(all, "/v1/systemone") || !strings.Contains(all, "Bearer laya-key") {
		t.Fatalf("laya requests = %s", all)
	}

	// dsh 只看得到来源代号，提交防御草稿；确认前不会封禁。
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)
	eid := int(ev["id"].(float64))
	detail, _ := toolText(t, h, m.analystToken, "get_security_event", map[string]any{"event_id": eid})
	if strings.Contains(detail, "203.0.113.9") || !strings.Contains(detail, "来源 A") {
		t.Fatalf("event for model = %s", detail)
	}
	block := func(minutes int) (string, bool) {
		return toolText(t, h, m.analystToken, "submit_draft", map[string]any{"explain": "短时间多次失败登录，建议封禁一小时",
			"steps": []any{map[string]any{"action": "defense.block", "args": map[string]any{"event_id": eid, "minutes": minutes}}}})
	}
	if _, isErr := block(1); !isErr {
		t.Fatal("too short block must be rejected")
	}
	// 后台分析只能读安全事件、提交封禁草稿：不能读用户，也不能改节点。
	if _, isErr := toolText(t, h, m.analystToken, "list_users", map[string]any{}); !isErr {
		t.Fatal("analysis must not read users")
	}
	if text, isErr := block(60); isErr || strings.Contains(text, "203.0.113.9") {
		t.Fatal(text)
	}
	probe := func() int {
		req := httptest.NewRequest("GET", "https://example.com/api/v1/public", nil)
		req.RemoteAddr = "203.0.113.9:5001"
		w := httptest.NewRecorder()
		attacker.router.ServeHTTP(w, req)
		return w.Code
	}
	if code := probe(); code != 200 {
		t.Fatalf("blocked before confirmation: %d", code)
	}
	pending := mustJSON(t, admin, "GET", "/api/v1/admin/ai/drafts", nil, 200)["drafts"].([]any)
	d := pending[0].(map[string]any)
	step := d["steps"].([]any)[0].(map[string]any)
	if d["kind"] != "actions" || step["action"] != "defense.block" || !strings.Contains(fmt.Sprint(step["preview"]), "203.0.113.9") {
		t.Fatalf("defense draft = %v", d)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", nil, 200)
	if code := probe(); code != 403 {
		t.Fatalf("not blocked after confirmation: %d", code)
	}
	blocks := mustJSON(t, admin, "GET", "/api/v1/admin/defense/blocks", nil, 200)["blocks"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %v", blocks)
	}
	if e, _ := s.loadEvent(t.Context(), eid); e.Status != "blocked" {
		t.Fatalf("event status = %s", e.Status)
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/defense/blocks/"+blocks[0].(map[string]any)["key"].(string), nil, 204)
	if code := probe(); code != 200 {
		t.Fatalf("still blocked after unblock: %d", code)
	}
}

func TestDSHFilterCookieAndProxySanitization(t *testing.T) {
	logs := captureLog(t)
	if got, ok := filterDSHCookie("weir_session=hijack; Path=/; Domain=.example.com", true); ok || got != "" {
		t.Fatalf("non-dsh-auth cookie allowed: %q %v", got, ok)
	}
	if got, ok := filterDSHCookie("DSH-AUTH-x=upper; Path=/", true); ok || got != "" {
		t.Fatalf("case-mismatched cookie allowed: %q %v", got, ok)
	}
	if got, ok := filterDSHCookie("   ", true); ok || got != "" {
		t.Fatalf("empty cookie allowed: %q %v", got, ok)
	}
	got, ok := filterDSHCookie("dsh-auth-s=secret-cookie-val; Path=/; Domain=.example.com; Domain=sub.example.com; HttpOnly; SameSite=Strict", true)
	if !ok {
		t.Fatal("valid dsh-auth cookie rejected")
	}
	if strings.Contains(strings.ToLower(got), "domain=") || !strings.Contains(strings.ToLower(got), "; secure") || !strings.Contains(got, "dsh-auth-s=secret-cookie-val") {
		t.Fatalf("filtered HTTPS cookie invalid: %q", got)
	}
	gotHTTP, ok := filterDSHCookie("dsh-auth-s=secret-cookie-val; Path=/; Domain=.example.com; HttpOnly", false)
	if !ok || strings.Contains(strings.ToLower(gotHTTP), "domain=") || strings.Contains(strings.ToLower(gotHTTP), "; secure") {
		t.Fatalf("filtered HTTP cookie invalid: %q %v", gotHTTP, ok)
	}
	logText := logs.String()
	if !strings.Contains(logText, "dsh set-cookie rejected") || !strings.Contains(logText, "dsh set-cookie domain stripped") {
		t.Fatalf("missing structured cookie warnings: %s", logText)
	}
	if strings.Contains(logText, "hijack") || strings.Contains(logText, "secret-cookie-val") {
		t.Fatalf("cookie value leaked into logs: %s", logText)
	}

	s, admin := newInstalledServer(t)
	var mu sync.Mutex
	malicious := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/" && r.URL.Query().Get("token") == fakeLaunchToken {
			w.Header().Add("Set-Cookie", "weir_session=hijack-open; Domain=.example.com; Path=/; HttpOnly")
			w.Header().Add("Set-Cookie", "dsh-auth-x=v1; Domain=.example.com; Path=/; HttpOnly; SameSite=Lax")
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		w.Header().Add("Set-Cookie", "weir_session=hijack-proxy; Domain=.example.com; Path=/")
		w.Header().Add("Set-Cookie", "dsh-auth-x=v2; Domain=.example.com; Path=/; HttpOnly")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>dsh</html>"))
	}))
	t.Cleanup(malicious.Close)
	s.dsh.endpoint = func() (string, string, bool) { return strings.TrimPrefix(malicious.URL, "http://"), fakeLaunchToken, true }

	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com"}, 200)
	s.reconcileDSH(t.Context())

	ticket := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/ticket", map[string]any{"drawer": "drawer-aaaaaaaaaaaaaaaa"}, 200)["url"].(string)
	u, _ := url.Parse(ticket)
	b := &browser{t: t, s: s, r: s.Router(), cookies: map[string]string{}}

	openResp := b.get("https://dsh.example.com"+u.RequestURI(), iframeNav)
	if openResp.Code != http.StatusSeeOther {
		t.Fatalf("openDSH status = %d", openResp.Code)
	}
	assertSanitizedResponseCookies(t, openResp, map[string]string{"dsh-auth-x": "v1", dshGateCookie: ""}, []string{"weir_session"})

	proxyResp := b.get("https://dsh.example.com/", iframeNav)
	if proxyResp.Code != 200 {
		t.Fatalf("proxyDSH status = %d", proxyResp.Code)
	}
	assertSanitizedResponseCookies(t, proxyResp, map[string]string{"dsh-auth-x": "v2"}, []string{"weir_session"})
}

func assertSanitizedResponseCookies(t *testing.T, w *httptest.ResponseRecorder, wantPresent map[string]string, forbidden []string) {
	t.Helper()
	raw := strings.Join(w.Header().Values("Set-Cookie"), "\n")
	if strings.Contains(strings.ToLower(raw), "domain=") {
		t.Fatalf("Set-Cookie must be host-only without Domain=: %s", raw)
	}
	got := map[string]*http.Cookie{}
	for _, ck := range w.Result().Cookies() {
		got[ck.Name] = ck
		if ck.Domain != "" {
			t.Fatalf("cookie %s retained Domain=%q", ck.Name, ck.Domain)
		}
		if strings.HasPrefix(ck.Name, "dsh-auth-") && !ck.Secure {
			t.Fatalf("HTTPS dsh cookie %s missing Secure", ck.Name)
		}
	}
	for _, bad := range forbidden {
		if _, exists := got[bad]; exists {
			t.Fatalf("forbidden cookie %q leaked to browser", bad)
		}
	}
	for name, val := range wantPresent {
		ck, ok := got[name]
		if !ok {
			t.Fatalf("expected cookie %q missing in %v", name, w.Header().Values("Set-Cookie"))
		}
		if val != "" && ck.Value != val {
			t.Fatalf("cookie %s = %q, want %q", name, ck.Value, val)
		}
	}
}

func TestDSHProductionSameHostDiffPortRejectedAndLegacyBlocked(t *testing.T) {
	// 生产域名同主机不同端口必须严格拒绝；IP 与 localhost/.localhost 仍允许。
	for _, tc := range []struct {
		domain, console string
		wantErr         bool
	}{
		{"example.com:61873", "example.com", true},
		{"panel.example.com:8443", "panel.example.com:443", true},
		{"EXAMPLE.COM:8443", "example.com.", true},
		{"dsh.example.com", "example.com", false},
		{"127.0.0.1:22342", "127.0.0.1:22341", false},
		{"localhost:22342", "localhost:22341", false},
		{"app.localhost:8443", "app.localhost:443", false},
	} {
		err := checkDSHDomain(tc.domain, tc.console)
		if (err != nil) != tc.wantErr {
			t.Fatalf("checkDSHDomain(%q, %q) err=%v wantErr=%v", tc.domain, tc.console, err, tc.wantErr)
		}
	}

	s, admin := newInstalledServer(t)
	f := newFakeDSH(t)
	s.dsh.endpoint = func() (string, string, bool) { return strings.TrimPrefix(f.srv.URL, "http://"), fakeLaunchToken, true }

	res := mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "example.com:61873"}, 400)
	if res["error"].(map[string]any)["code"] != "invalid_dsh_domain" {
		t.Fatalf("unexpected error response: %v", res)
	}

	// 模拟升级前已保存的存量同主机异端口生产域名。
	s.SetOriginForTest("https://example.com")
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, Domain: "example.com:61873", Version: "0.2.1-rc.2"}); err != nil {
		t.Fatal(err)
	}
	s.reconcileDSH(t.Context())
	if s.dshDomain() != "" {
		t.Fatalf("legacy same-host domain must not become active: %q", s.dshDomain())
	}
	if _, _, ok := s.dshEndpoint(); ok {
		t.Fatal("dshEndpoint must refuse legacy same-host domain")
	}
	statusView := mustJSON(t, admin, "GET", "/api/v1/admin/dsh", nil, 200)
	st := statusView["status"].(map[string]any)
	if statusView["ready"] != false || st["state"] != "failed" || !strings.Contains(fmt.Sprint(st["error"]), "独立子域名") {
		t.Fatalf("legacy same-host domain did not report migration failure: %v", statusView)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/dsh/ticket", nil, 409)

	sys := mustJSON(t, admin, "GET", "/api/v1/admin/workers/system", nil, 200)
	dshHealthView := sys["dsh"].(map[string]any)["health"].(map[string]any)
	if dshHealthView["state"] != "failed" || dshHealthView["code"] != "invalid_dsh_domain" {
		t.Fatalf("system_status dsh health should fail on legacy same-host domain: %v", sys["dsh"])
	}

	// 改为独立子域名后恢复可用。
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com"}, 200)
	s.reconcileDSH(t.Context())
	if s.dshDomain() != "dsh.example.com" {
		t.Fatalf("expected recovered domain, got %q", s.dshDomain())
	}
	recovered := mustJSON(t, admin, "GET", "/api/v1/admin/dsh", nil, 200)
	if recovered["ready"] != true {
		t.Fatalf("expected ready=true after migration, got %v", recovered)
	}
}

func TestDSHFourStageTraceAndTicketCheckDiagnostics(t *testing.T) {
	s, admin := newInstalledServer(t)
	var upstreamStatus atomic.Int32
	upstreamStatus.Store(http.StatusSeeOther)
	var assetStatus atomic.Int32
	assetStatus.Store(http.StatusOK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && r.URL.Query().Get("token") != "" {
			code := int(upstreamStatus.Load())
			if code != http.StatusSeeOther {
				w.WriteHeader(code)
				return
			}
			w.Header().Set("Set-Cookie", "dsh-auth-x=v1; Path=/; HttpOnly")
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		if r.URL.Path == "/app.js" {
			w.Header().Set("Content-Type", "application/javascript")
			w.WriteHeader(int(assetStatus.Load()))
			_, _ = w.Write([]byte("console.log('dsh');"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(int(assetStatus.Load()))
		_, _ = w.Write([]byte("<html>ok</html>"))
	}))
	t.Cleanup(srv.Close)
	s.dsh.endpoint = func() (string, string, bool) { return strings.TrimPrefix(srv.URL, "http://"), fakeLaunchToken, true }
	s.dsh.mu.Lock()
	s.dsh.desired = dsh.Desired{Generation: 77}
	s.dsh.cache = dsh.AgentStatus{Generation: 77, Status: dsh.Status{State: "running"}}
	s.dsh.cacheAt = time.Now()
	s.dsh.mu.Unlock()

	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com"}, 200)
	s.reconcileDSH(t.Context())

	// 成功链路：四段 trace 贯通同一 trace_id，且首资源日志只打印一次。
	logs := captureLog(t)
	traceID := "abcdef0123456789abcdef0123456789"
	drawer := "drawer-trace-12345678"
	ticketW := admin.do("POST", "/api/v1/admin/dsh/ticket", map[string]any{"drawer": drawer}, map[string]string{
		"traceparent": "00-" + traceID + "-1111111111111111-01",
	})
	if ticketW.Code != 200 {
		t.Fatalf("ticket = %d %s", ticketW.Code, ticketW.Body.String())
	}
	ticketResp := decode(t, ticketW)
	if ticketResp["trace_id"] != traceID {
		t.Fatalf("ticket trace_id = %v, want %s", ticketResp["trace_id"], traceID)
	}
	u, _ := url.Parse(ticketResp["url"].(string))
	tParam := u.Query().Get("t")

	b := &browser{t: t, s: s, r: s.Router(), cookies: map[string]string{}}
	if w := b.get("https://dsh.example.com"+u.RequestURI(), iframeNav); w.Code != http.StatusSeeOther {
		t.Fatalf("openDSH = %d", w.Code)
	}
	if w := b.get("https://dsh.example.com/", iframeNav); w.Code != 200 {
		t.Fatalf("first HTML proxy = %d", w.Code)
	}
	if w := b.get("https://dsh.example.com/app.js", map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "script"}); w.Code != 200 {
		t.Fatalf("second JS proxy = %d", w.Code)
	}
	logText := logs.String()
	for _, want := range []string{
		"dsh ticket issued",
		"dsh open ticket consumed",
		"dsh upstream session exchange",
		"dsh proxy first asset",
		"trace_id=" + traceID,
		"drawer=" + drawer,
		"generation=77",
		"ready=true",
		"open_delay_ms=",
		"exchange_ms=",
		"ttfb_ms=",
		"status_code=303",
		"status_code=200",
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("missing four-stage trace field %q in logs:\n%s", want, logText)
		}
	}
	if strings.Count(logText, "dsh proxy first asset") != 1 {
		t.Fatalf("expected exactly 1 first-asset log, got logs:\n%s", logText)
	}
	if strings.Contains(logText, fakeLaunchToken) {
		t.Fatalf("launch token leaked to logs: %s", logText)
	}
	diag := mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, 200)
	if diag["reached"] != true || diag["trace_id"] != traceID || diag["stage"] != "proxy_first_asset" || int(diag["status_code"].(float64)) != 200 {
		t.Fatalf("unexpected success ticket-check diag: %v", diag)
	}

	// 另一管理员会话和未登录/普通用户不得看到本会话的诊断详情。
	admin2 := login(t, s, "admin@example.test", "Passw0rd")
	otherDiag := mustJSON(t, admin2, "GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, 200)
	if otherDiag["reached"] != false || otherDiag["stage"] != nil || otherDiag["trace_id"] != nil {
		t.Fatalf("other admin session saw diagnostic details: %v", otherDiag)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "user1@example.test", "password": "Passw0rd"}, 200)
	regularUser := login(t, s, "user1@example.test", "Passw0rd")
	if w := regularUser.do("GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, nil); w.Code != 403 {
		t.Fatalf("non-admin ticket-check = %d, want 403", w.Code)
	}
	anon := &testClient{t: t, router: s.Router()}
	if w := anon.do("GET", "/api/v1/admin/dsh/ticket-check?t="+tParam, nil, nil); w.Code != 401 {
		t.Fatalf("unauthenticated ticket-check = %d, want 401", w.Code)
	}

	// 失败场景 A：明文 HTTP 拒绝（网关空 404，诊断写入 ticket-check）。
	issueTicket := func() (string, string) {
		resp := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/ticket", map[string]any{"drawer": drawer}, 200)
		pu, _ := url.Parse(resp["url"].(string))
		return pu.RequestURI(), pu.Query().Get("t")
	}
	uriA, tokA := issueTicket()
	assertDSHDenied(t, b.get("http://dsh.example.com"+uriA, iframeNav), "plain http open")
	diagA := mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tokA, nil, 200)
	if diagA["reached"] != false || diagA["stage"] != "transport" || diagA["reason"] != "https_required" {
		t.Fatalf("transport failure diag mismatch: %v", diagA)
	}

	// 失败场景 B：非 iframe 顶层文档导航拒绝。
	uriB, tokB := issueTicket()
	assertDSHDenied(t, b.get("https://dsh.example.com"+uriB, map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}), "top-level open")
	diagB := mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tokB, nil, 200)
	if diagB["reached"] != false || diagB["stage"] != "browser_context" || diagB["reason"] != "invalid_browser_context" {
		t.Fatalf("browser_context failure diag mismatch: %v", diagB)
	}

	// 失败场景 C：上游换会话返回 502。
	upstreamStatus.Store(http.StatusBadGateway)
	uriC, tokC := issueTicket()
	assertDSHDenied(t, b.get("https://dsh.example.com"+uriC, iframeNav), "upstream 502 open")
	diagC := mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tokC, nil, 200)
	if diagC["reached"] != false || diagC["stage"] != "upstream_exchange" || int(diagC["status_code"].(float64)) != 502 || diagC["reason"] == "" {
		t.Fatalf("upstream 502 diag mismatch: %v", diagC)
	}

	// 失败场景 D：上游连接不可达（连接失败且不泄露启动令牌）。
	srv.Close()
	uriD, tokD := issueTicket()
	assertDSHDenied(t, b.get("https://dsh.example.com"+uriD, iframeNav), "upstream dial error")
	diagD := mustJSON(t, admin, "GET", "/api/v1/admin/dsh/ticket-check?t="+tokD, nil, 200)
	if diagD["reached"] != false || diagD["stage"] != "upstream_exchange" || int(diagD["status_code"].(float64)) != 0 || diagD["reason"] == "" || strings.Contains(fmt.Sprint(diagD["reason"]), fakeLaunchToken) {
		t.Fatalf("upstream connection error diag mismatch: %v", diagD)
	}
}

func TestDSHCFDNSOptionalGreyRecord(t *testing.T) {
	prevLookup := lookupPublicHost
	lookupPublicHost = func(_ context.Context, _ string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("8.8.8.8")}, nil
	}
	t.Cleanup(func() { lookupPublicHost = prevLookup })

	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://example.com")

	// CF 未启用：明确返回 422 cf_not_enabled。
	cfDisabled := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/cf-dns", map[string]any{"domain": "dsh.example.com"}, 422)
	if cfDisabled["error"].(map[string]any)["code"] != "cf_not_enabled" {
		t.Fatalf("expected cf_not_enabled, got %v", cfDisabled)
	}

	var mu sync.Mutex
	records := map[string]cfRecord{}
	var seq atomic.Int32
	var ops []string
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		const dns = "/zones/zone-1/dns_records"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == dns:
			name := r.URL.Query().Get("name")
			var matches []cfRecord
			for _, rec := range records {
				if rec.Name == name {
					matches = append(matches, rec)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": matches})
		case r.Method == http.MethodPost && r.URL.Path == dns:
			var rec cfRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			ops = append(ops, "POST:"+rec.Type)
			rec.ID = "dsh-rec-" + itoa(int(seq.Add(1)))
			records[rec.ID] = rec
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, dns+"/"):
			id := strings.TrimPrefix(r.URL.Path, dns+"/")
			var rec cfRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			ops = append(ops, "PATCH:"+rec.Type)
			rec.ID = id
			records[id] = rec
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
		default:
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	token, err := s.Crypto.Encrypt("cf-tok")
	if err != nil {
		t.Fatal(err)
	}
	// 先把 CF Zone 设为 other.test，验证域名不在 Zone 内返 422 cf_domain_out_of_zone。
	if err := s.saveCFAccount(t.Context(), cfAccount{Enabled: true, Token: token, ZoneID: "zone-1", ZoneName: "other.test"}); err != nil {
		t.Fatal(err)
	}
	s.SetOriginForTest("https://other.test")
	outZone := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/cf-dns", map[string]any{"domain": "dsh.other.test.extra"}, 400)
	if outZone["error"].(map[string]any)["code"] != "invalid_dsh_domain" {
		t.Fatalf("cross-site domain must fail validation: %v", outZone)
	}
	// 同站但不在 Zone 内：控制台在 sub.example.com，Zone 只有 sub.example.com，请求 dsh.example.com（同站却在 Zone 外）。
	s.SetOriginForTest("https://panel.example.com")
	if err := s.saveCFAccount(t.Context(), cfAccount{Enabled: true, Token: token, ZoneID: "zone-1", ZoneName: "sub.example.com"}); err != nil {
		t.Fatal(err)
	}
	outZone = mustJSON(t, admin, "POST", "/api/v1/admin/dsh/cf-dns", map[string]any{"domain": "dsh.example.com"}, 422)
	if outZone["error"].(map[string]any)["code"] != "cf_domain_out_of_zone" {
		t.Fatalf("expected cf_domain_out_of_zone, got %v", outZone)
	}

	// 恢复 Zone 为 example.com，测试非托管冲突透传 409 cf_record_conflict。
	s.SetOriginForTest("https://example.com")
	if err := s.saveCFAccount(t.Context(), cfAccount{Enabled: true, Token: token, ZoneID: "zone-1", ZoneName: "example.com"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	records["ext-cname"] = cfRecord{ID: "ext-cname", Type: "CNAME", Name: "taken.example.com"}
	mu.Unlock()
	conflict := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/cf-dns", map[string]any{"domain": "taken.example.com"}, 409)
	if conflict["error"].(map[string]any)["code"] != "cf_record_conflict" {
		t.Fatalf("expected cf_record_conflict, got %v", conflict)
	}

	// 创建成功（Proxied:false 灰云记录）并写审计。
	created := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/cf-dns", map[string]any{"domain": "dsh.example.com"}, 200)
	if created["hostname"] != "dsh.example.com" || created["type"] != "A" || created["ip"] != "8.8.8.8" || created["proxied"] != false {
		t.Fatalf("unexpected created grey record response: %v", created)
	}

	// 再次保存设置后，空请求体直接从 dshSettings 读取域名并原地 PATCH 更新（IP 变更且保持灰云）。
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com"}, 200)
	lookupPublicHost = func(_ context.Context, _ string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("8.8.4.4")}, nil
	}
	updated := mustJSON(t, admin, "POST", "/api/v1/admin/dsh/cf-dns", nil, 200)
	if updated["record_id"] != created["record_id"] || updated["ip"] != "8.8.4.4" || updated["proxied"] != false {
		t.Fatalf("expected in-place grey record PATCH: %v", updated)
	}

	mu.Lock()
	gotOps := append([]string(nil), ops...)
	rec := records[created["record_id"].(string)]
	mu.Unlock()
	if strings.Join(gotOps, ",") != "POST:A,PATCH:A" || rec.Proxied == nil || *rec.Proxied {
		t.Fatalf("unexpected CF ops %v or proxied=%v", gotOps, rec.Proxied)
	}
	audits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("dsh.cf-dns"), audit.TargetEQ("dsh.example.com")).All(t.Context())
	if err != nil || len(audits) != 2 {
		t.Fatalf("expected 2 dsh.cf-dns audit rows, got %d err=%v", len(audits), err)
	}
}

func TestDSHDiagConcurrentMonotonicUpdates(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	// 1. 并发读写场景：同一票据并发触发 opened、proxy_first_asset、proxy_error 与旧阶段失败回退，必须串行化且不互相覆盖。
	for round := range 20 {
		ticket := randomToken(32)
		ticketHash := digest(ticket)
		issuedAt := time.Now().UTC().Add(-50 * time.Millisecond)
		seed := dshTicketDiag{
			SessionKey: "sess-concurrent",
			TraceID:    fmt.Sprintf("trace-concurrent-%d", round),
			Drawer:     "drawer-concurrent",
			IssuedAt:   issuedAt,
			Reached:    false,
			Stage:      "issued",
		}
		s.saveDSHDiag(ctx, ticketHash, seed)

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(6)
		go func() {
			defer wg.Done()
			<-start
			s.upsertDSHDiag(ctx, ticketHash, seed, func(d *dshTicketDiag) {
				d.Reached = true
				d.Stage = "opened"
				d.Reason = ""
				d.MS = 29
				d.StatusCode = http.StatusSeeOther
				d.OpenDelayMS = 17
				d.ExchangeMS = 29
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			s.updateDSHDiag(ctx, ticketHash, func(d *dshTicketDiag) {
				d.Reached = true
				d.Stage = "proxy_first_asset"
				d.Reason = ""
				d.MS = 43
				d.StatusCode = http.StatusOK
				d.FirstAssetMS = 43
				d.FirstAssetHit = true
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			s.updateDSHDiag(ctx, ticketHash, func(d *dshTicketDiag) {
				d.Reached = true
				d.Stage = "proxy_error"
				d.Reason = "transient_proxy_err"
				d.MS = 31
				d.StatusCode = 0
				d.FirstAssetMS = 31
				d.FirstAssetHit = true
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			s.updateDSHDiag(ctx, ticketHash, func(d *dshTicketDiag) {
				d.Stage = "upstream_exchange"
				d.Reason = "late_exchange_error"
				d.MS = 99
				d.StatusCode = http.StatusBadGateway
				d.ExchangeMS = 99
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodGet, "https://dsh.example.com/__weir/open?t="+ticket, nil)
			s.recordDSHOpenFailure(req, "ticket", "ticket_missing_or_used", 0, 11)
		}()
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodGet, "http://dsh.example.com/__weir/open?t="+ticket, nil)
			s.recordDSHOpenFailure(req, "transport", "https_required", 0, 7)
		}()
		close(start)
		wg.Wait()

		got, ok := s.loadDSHDiag(ctx, ticketHash)
		if !ok {
			t.Fatalf("round %d: missing diag record", round)
		}
		if got.Stage != "proxy_first_asset" || !got.Reached || !got.FirstAssetHit {
			t.Fatalf("round %d: stage/flags regressed: %+v", round, got)
		}
		if got.OpenDelayMS != 17 || got.ExchangeMS <= 0 || got.FirstAssetMS <= 0 || got.StatusCode != http.StatusOK || got.Reason != "" {
			t.Fatalf("round %d: per-stage timings or fields lost/overwritten: %+v", round, got)
		}
		if got.SessionKey != seed.SessionKey || got.TraceID != seed.TraceID || got.Drawer != seed.Drawer {
			t.Fatalf("round %d: diag metadata overwritten: %+v", round, got)
		}
	}

	// 2. 确定性逆序写入：先到 proxy_first_asset，后到 opened 与 ticket 失败，阶段只前进不回退且四段耗时各自保留。
	ticket2 := randomToken(32)
	hash2 := digest(ticket2)
	seed2 := dshTicketDiag{
		SessionKey: "sess-ordered",
		TraceID:    "trace-ordered",
		Drawer:     "drawer-ordered",
		IssuedAt:   time.Now().UTC(),
		Stage:      "issued",
	}
	s.saveDSHDiag(ctx, hash2, seed2)
	s.updateDSHDiag(ctx, hash2, func(d *dshTicketDiag) {
		d.Reached = true
		d.Stage = "proxy_first_asset"
		d.MS = 43
		d.StatusCode = http.StatusOK
		d.FirstAssetMS = 43
		d.FirstAssetHit = true
	})
	s.upsertDSHDiag(ctx, hash2, seed2, func(d *dshTicketDiag) {
		d.Reached = true
		d.Stage = "opened"
		d.MS = 29
		d.StatusCode = http.StatusSeeOther
		d.OpenDelayMS = 17
		d.ExchangeMS = 29
	})
	reqFail := httptest.NewRequest(http.MethodGet, "https://dsh.example.com/__weir/open?t="+ticket2, nil)
	s.recordDSHOpenFailure(reqFail, "ticket", "ticket_missing_or_used", 0, 9)

	got2, ok := s.loadDSHDiag(ctx, hash2)
	if !ok {
		t.Fatal("missing ordered diag")
	}
	if got2.Stage != "proxy_first_asset" || !got2.Reached || !got2.FirstAssetHit ||
		got2.OpenDelayMS != 17 || got2.ExchangeMS != 29 || got2.FirstAssetMS != 43 ||
		got2.MS != 43 || got2.StatusCode != http.StatusOK || got2.Reason != "" {
		t.Fatalf("ordered monotonic merge failed: %+v", got2)
	}
}

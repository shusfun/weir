package center

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/gate"
)

func restoreGlobalCFRanges(t *testing.T) {
	t.Helper()
	prev := activeCFRanges.Load()
	t.Cleanup(func() {
		activeCFRanges.Store(prev)
	})
}

func testCFRangesRouter(s *Server) (*gin.Engine, *string, *string, *string, *bool, *netip.Addr) {
	r := gin.New()
	_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	r.Use(s.cfRealIPMiddleware)
	r.Use(s.cfEdgeOriginMiddleware)
	var ginIP, helperIP, cfHeader string
	var viaCF bool
	var edgePeerVal netip.Addr
	r.GET("/inspect", func(c *gin.Context) {
		ginIP = c.ClientIP()
		helperIP = clientIP(c.Request)
		cfHeader = c.GetHeader("CF-Connecting-IP")
		viaCF = c.GetBool("edge_via_cf")
		if v, ok := c.Get("edge_peer"); ok {
			edgePeerVal, _ = v.(netip.Addr)
		}
		c.JSON(http.StatusOK, gin.H{"ip": ginIP})
	})
	return r, &ginIP, &helperIP, &cfHeader, &viaCF, &edgePeerVal
}

func TestCFEdgeRealIPViaCloudflareProxy(t *testing.T) {
	restoreGlobalCFRanges(t)
	s := &Server{}
	r, ginIP, helperIP, _, viaCF, peer := testCFRangesRouter(s)

	req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	req.RemoteAddr = "127.0.0.1:40001"
	req.Header.Set("X-Forwarded-For", "173.245.48.10")
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if *ginIP != "203.0.113.9" || *helperIP != "203.0.113.9" {
		t.Fatalf("ginIP=%q clientIP=%q, want 203.0.113.9", *ginIP, *helperIP)
	}
	if !*viaCF || peer.String() != "173.245.48.10" {
		t.Fatalf("viaCF=%v edge_peer=%v, want true 173.245.48.10", *viaCF, *peer)
	}

	// 多跳 XFF：从右向左跳过回环后首个对端是 CF 段 IP，仍应采信 CF-Connecting-IP。
	req2 := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	req2.RemoteAddr = "[::1]:40002"
	req2.Header.Set("X-Forwarded-For", "198.51.100.5, 2606:4700::1, 127.0.0.1")
	req2.Header.Set("CF-Connecting-IP", "2001:db8::9")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if *ginIP != "2001:db8::9" || *helperIP != "2001:db8::9" || !*viaCF || peer.String() != "2606:4700::1" {
		t.Fatalf("ipv6 hop got ginIP=%q clientIP=%q viaCF=%v peer=%v", *ginIP, *helperIP, *viaCF, *peer)
	}
}

func TestCFEdgeRealIPRejectsSpoofedHeaderFromNonCF(t *testing.T) {
	restoreGlobalCFRanges(t)
	s := &Server{}
	r, ginIP, helperIP, cfHeader, viaCF, _ := testCFRangesRouter(s)

	req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	req.RemoteAddr = "127.0.0.1:40010"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if *ginIP != "198.51.100.7" || *helperIP != "198.51.100.7" {
		t.Fatalf("ginIP=%q clientIP=%q, want 198.51.100.7", *ginIP, *helperIP)
	}
	if *cfHeader != "" || *viaCF {
		t.Fatalf("spoofed CF header not stripped: cfHeader=%q viaCF=%v", *cfHeader, *viaCF)
	}

	// CF 段对端但 CF-Connecting-IP 非法：必须删掉伪造值且不改写 XFF。
	reqBad := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	reqBad.RemoteAddr = "127.0.0.1:40011"
	reqBad.Header.Set("X-Forwarded-For", "173.245.48.10")
	reqBad.Header.Set("CF-Connecting-IP", "not-an-ip")
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, reqBad)
	if *ginIP != "173.245.48.10" || *helperIP != "173.245.48.10" || *cfHeader != "" || *viaCF {
		t.Fatalf("invalid CF header got ginIP=%q clientIP=%q cfHeader=%q viaCF=%v", *ginIP, *helperIP, *cfHeader, *viaCF)
	}

	// 回环直连（无转发头）不改写并删除伪造 CF 头。
	reqLoop := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	reqLoop.RemoteAddr = "127.0.0.1:40012"
	reqLoop.Header.Set("CF-Connecting-IP", "203.0.113.9")
	wLoop := httptest.NewRecorder()
	r.ServeHTTP(wLoop, reqLoop)
	if *ginIP != "127.0.0.1" || *helperIP != "127.0.0.1" || *cfHeader != "" || *viaCF {
		t.Fatalf("direct loopback got ginIP=%q clientIP=%q cfHeader=%q viaCF=%v", *ginIP, *helperIP, *cfHeader, *viaCF)
	}
	if reqLoop.Header.Get("X-Forwarded-For") != "" || reqLoop.Header.Get("X-Real-IP") != "" {
		t.Fatalf("direct loopback headers mutated: xff=%q xri=%q", reqLoop.Header.Get("X-Forwarded-For"), reqLoop.Header.Get("X-Real-IP"))
	}
}

func TestCFEdgeRealIPRejectsDirectNonLoopback(t *testing.T) {
	restoreGlobalCFRanges(t)
	s := &Server{}
	r, ginIP, helperIP, cfHeader, viaCF, _ := testCFRangesRouter(s)

	req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	req.RemoteAddr = "198.51.100.7:54321"
	req.Header.Set("X-Forwarded-For", "173.245.48.10")
	req.Header.Set("X-Real-IP", "173.245.48.10")
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if *ginIP != "198.51.100.7" || *helperIP != "198.51.100.7" {
		t.Fatalf("ginIP=%q clientIP=%q, want 198.51.100.7", *ginIP, *helperIP)
	}
	if *cfHeader != "" || *viaCF {
		t.Fatalf("direct non-loopback got cfHeader=%q viaCF=%v", *cfHeader, *viaCF)
	}
}

func TestCFEdgeOriginAllowlist(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, admin := newInstalledServer(t)
	activeGate := pairFakeGate(t, admin)
	revokedGate := pairFakeGate(t, admin)
	ctx := t.Context()
	if err := s.Store.Ent.Gate.UpdateOneID(int(activeGate.id)).SetPublicHost("203.0.113.55").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.Gate.UpdateOneID(int(revokedGate.id)).SetPublicHost("203.0.113.66").SetStatus(gate.StatusRevoked).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	hosts := []string{"weir.example.test"}
	var hostsErr error
	s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
		return hosts, hostsErr
	}
	s.invalidateCFEdge()
	router := s.Router()

	doReq := func(host, remote, xff, cfIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "https://"+host+"/api/v1/ip", nil)
		req.Host = host
		req.RemoteAddr = remote
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		if cfIP != "" {
			req.Header.Set("CF-Connecting-IP", cfIP)
		}
		req.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// Host 命中 + 对端 CF 段 → 200 且下游看到真实客户端 IP。
	w := doReq("weir.example.test", "127.0.0.1:41001", "173.245.48.10", "203.0.113.9")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"203.0.113.9"`) {
		t.Fatalf("cf peer = %d %s", w.Code, w.Body.String())
	}

	// Host 带端口和大写 + 活跃 Gate IP → 200。
	w = doReq("WEIR.EXAMPLE.TEST:443", "127.0.0.1:41002", "203.0.113.55", "")
	if w.Code != http.StatusOK {
		t.Fatalf("active gate peer = %d %s", w.Code, w.Body.String())
	}

	// 已撤销 Gate IP → 403。
	w = doReq("weir.example.test", "127.0.0.1:41003", "203.0.113.66", "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "edge_origin_forbidden") {
		t.Fatalf("revoked gate peer = %d %s", w.Code, w.Body.String())
	}

	// 回环直连 → 200。
	w = doReq("weir.example.test", "127.0.0.1:41004", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("loopback direct = %d %s", w.Code, w.Body.String())
	}

	// 非 CF、非 Gate 对端 → 403 及固定 JSON。
	w = doReq("weir.example.test", "127.0.0.1:41005", "198.51.100.7", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-cf peer status = %d %s", w.Code, w.Body.String())
	}
	var errBody struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("decode 403 body: %v (%s)", err, w.Body.String())
	}
	if errBody.Error.Code != "edge_origin_forbidden" || errBody.Error.Detail != "该地址只接受经 Cloudflare 的访问" {
		t.Fatalf("unexpected 403 body: %+v", errBody)
	}

	// 非回环直连伪造 CF XFF → 403。
	w = doReq("weir.example.test", "198.51.100.7:54321", "173.245.48.10", "203.0.113.9")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "edge_origin_forbidden") {
		t.Fatalf("spoofed non-loopback = %d %s", w.Code, w.Body.String())
	}

	// 畸形 XFF 不得被误判为回环直连 → 403。
	w = doReq("weir.example.test", "127.0.0.1:41006", "not-an-ip", "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "edge_origin_forbidden") {
		t.Fatalf("malformed xff = %d %s", w.Code, w.Body.String())
	}

	// Host 不在清单 → 不拦截。
	w = doReq("gate.example.test", "127.0.0.1:41007", "198.51.100.7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("unlisted host = %d %s", w.Code, w.Body.String())
	}

	// invalidateCFEdge 清缓存后新清单立即生效。
	hosts = []string{"alt.example.test"}
	s.invalidateCFEdge()
	w = doReq("weir.example.test", "127.0.0.1:41008", "198.51.100.7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("after invalidate old host = %d %s", w.Code, w.Body.String())
	}
	w = doReq("alt.example.test", "127.0.0.1:41009", "198.51.100.7", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("after invalidate new host = %d %s", w.Code, w.Body.String())
	}

	// 读清单出错 → 失败开放，不拦截。
	hostsErr = errors.New("store boom")
	s.invalidateCFEdge()
	w = doReq("alt.example.test", "127.0.0.1:41010", "198.51.100.7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("fail-open hosts error = %d %s", w.Code, w.Body.String())
	}
}

func TestCFRangesRefreshAndStaleAlert(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	var mode atomic.Int32
	var calls atomic.Int32
	var sawAuth atomic.Bool
	var lastPath atomic.Value
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		lastPath.Store(r.URL.Path)
		if r.Header.Get("Authorization") != "" {
			sawAuth.Store(true)
		}
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusInternalServerError)
		case 1:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"result":{"ipv4_cidrs":["192.0.2.0/24"],"ipv6_cidrs":[],"etag":"too-few"}}`))
		case 2:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"result":{"ipv4_cidrs":["192.0.2.0/24","198.18.0.0/24","198.18.1.0/24","198.18.2.0/24","198.18.3.0/24","198.18.4.0/24","198.18.5.0/24","198.18.6.0/24","198.18.7.0/24"],"ipv6_cidrs":["2001:db8:cf::/48"],"etag":"etag-v2"}}`))
		}
	}))
	defer cfSrv.Close()
	s.cfAPIBase = cfSrv.URL

	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	// 从未尝试 → unknown，不报正常也不报 warning；同时输出空的 cf.edge.gate_resolve 条件用于恢复判定。
	alerts, err := s.cfAlertConditions(ctx, t0)
	if err != nil || len(alerts) != 2 || alerts[0].Kind != "cf.ranges_stale" || !alerts[0].unknown || alerts[0].Severity != "" ||
		alerts[1].Kind != "cf.edge.gate_resolve" || alerts[1].Severity != "" {
		t.Fatalf("initial alerts = %+v err=%v", alerts, err)
	}

	// 500 失败 → 保留内置段，KV 写 last_error/failed_at，告警为 warning。
	mode.Store(0)
	if err := s.refreshCFRanges(ctx, t0); err == nil {
		t.Fatal("expected error on 500")
	}
	if sawAuth.Load() {
		t.Fatal("refresh must not send Authorization header")
	}
	if got, _ := lastPath.Load().(string); got != "/ips" {
		t.Fatalf("path = %q, want /ips", got)
	}
	rec, ok, err := s.readCFRangesRecord(ctx)
	if err != nil || !ok || rec.LastError == "" || rec.FailedAt.IsZero() {
		t.Fatalf("unexpected record after failure: ok=%v err=%v rec=%+v", ok, err, rec)
	}
	alerts, err = s.cfAlertConditions(ctx, t0.Add(time.Minute))
	if err != nil || len(alerts) != 2 || alerts[0].Kind != "cf.ranges_stale" || alerts[0].Severity != "warning" || !strings.Contains(alerts[0].Detail, "从未成功") || !strings.Contains(alerts[0].Detail, "500") ||
		alerts[1].Kind != "cf.edge.gate_resolve" || alerts[1].Severity != "" {
		t.Fatalf("failed-never-succeeded alerts = %+v err=%v", alerts, err)
	}
	if !s.cfRanges(ctx).contains(netip.MustParseAddr("173.245.48.10")) {
		t.Fatal("builtin range lost after failed refresh")
	}

	// 失败后 30 分钟内节流，不再请求远端。
	if err := s.refreshCFRanges(ctx, t0.Add(10*time.Minute)); err != nil {
		t.Fatalf("throttled retry err = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected throttled calls=1, got %d", calls.Load())
	}

	// 超过 30 分钟后返回少于 10 段 → 校验失败，保留内置段。
	mode.Store(1)
	if err := s.refreshCFRanges(ctx, t0.Add(31*time.Minute)); err == nil {
		t.Fatal("expected error on too few cidrs")
	}
	if !s.cfRanges(ctx).contains(netip.MustParseAddr("173.245.48.10")) {
		t.Fatal("builtin range lost after invalid payload")
	}

	// 再过 31 分钟返回合法 10 段（含内置段外的 192.0.2.0/24）→ 替换内存集合、写 KV、cloudflareIP 同步生效。
	tOK := t0.Add(62 * time.Minute)
	mode.Store(2)
	if err := s.refreshCFRanges(ctx, tOK); err != nil {
		t.Fatalf("valid refresh err = %v", err)
	}
	if !cloudflareIP(net.ParseIP("192.0.2.42")) {
		t.Fatal("cloudflareIP did not reflect refreshed range")
	}
	if cloudflareIP(net.ParseIP("173.245.48.10")) {
		t.Fatal("old builtin range still active after replacement")
	}
	r, ginIP, helperIP, _, viaCF, _ := testCFRangesRouter(s)
	req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/inspect", nil)
	req.RemoteAddr = "127.0.0.1:42001"
	req.Header.Set("X-Forwarded-For", "192.0.2.42")
	req.Header.Set("CF-Connecting-IP", "203.0.113.19")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if *ginIP != "203.0.113.19" || *helperIP != "203.0.113.19" || !*viaCF {
		t.Fatalf("new range not trusted: ginIP=%q clientIP=%q viaCF=%v", *ginIP, *helperIP, *viaCF)
	}

	// 成功后立即恢复正常；25 小时后触发 stale warning 且含最后成功时间。
	alerts, err = s.cfAlertConditions(ctx, tOK.Add(time.Minute))
	if err != nil || len(alerts) != 2 || alerts[0].Kind != "cf.ranges_stale" || alerts[0].Severity != "" || alerts[0].unknown ||
		alerts[1].Kind != "cf.edge.gate_resolve" || alerts[1].Severity != "" {
		t.Fatalf("healthy alerts = %+v err=%v", alerts, err)
	}
	alerts, err = s.cfAlertConditions(ctx, tOK.Add(25*time.Hour))
	if err != nil || len(alerts) != 2 || alerts[0].Kind != "cf.ranges_stale" || alerts[0].Severity != "warning" || !strings.Contains(alerts[0].Detail, tOK.Local().Format("2006-01-02 15:04")) ||
		alerts[1].Kind != "cf.edge.gate_resolve" || alerts[1].Severity != "" {
		t.Fatalf("stale alerts = %+v err=%v", alerts, err)
	}

	// 成功后 6 小时内节流。
	prevCalls := calls.Load()
	if err := s.refreshCFRanges(ctx, tOK.Add(5*time.Hour)); err != nil {
		t.Fatalf("throttled after success err = %v", err)
	}
	if calls.Load() != prevCalls {
		t.Fatalf("expected no fetch within 6h, calls %d -> %d", prevCalls, calls.Load())
	}

	// 6 小时后刷新失败 → 保留上次成功集合并记录 last_error。
	mode.Store(0)
	if err := s.refreshCFRanges(ctx, tOK.Add(7*time.Hour)); err == nil {
		t.Fatal("expected error on 7h failed refresh")
	}
	if !s.cfRanges(ctx).contains(netip.MustParseAddr("192.0.2.42")) {
		t.Fatal("previous valid range lost on subsequent failure")
	}
	rec, ok, err = s.readCFRangesRecord(ctx)
	if err != nil || !ok || rec.LastError == "" || !rec.FetchedAt.Equal(tOK) {
		t.Fatalf("unexpected record after 7h failure: ok=%v err=%v rec=%+v", ok, err, rec)
	}

	// 第二实例从共享 KV 懒加载最新段集合。
	s2 := &Server{Config: s.Config, Store: s.Store}
	if !s2.cfRanges(ctx).contains(netip.MustParseAddr("192.0.2.42")) {
		t.Fatal("second instance did not lazy-load refreshed ranges from KV")
	}
}

func TestCFEdgePureHelpers(t *testing.T) {
	parallelTest(t)
	if got := normalizeEdgeHost("Weir.Example.Test:8443."); got != "weir.example.test" {
		t.Fatalf("normalizeEdgeHost = %q", got)
	}
	if got := normalizeEdgeHost("[2001:DB8::1]:443"); got != "2001:db8::1" {
		t.Fatalf("normalizeEdgeHost ipv6 = %q", got)
	}

	req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	if got := edgePeer(req); got.String() != "127.0.0.1" {
		t.Fatalf("all-loopback xff peer = %v", got)
	}

	reqBad := httptest.NewRequest(http.MethodGet, "https://weir.example.test/", nil)
	reqBad.RemoteAddr = "127.0.0.1:1234"
	reqBad.Header.Set("X-Forwarded-For", "garbage")
	if got := edgePeer(reqBad); got.IsValid() {
		t.Fatalf("malformed xff peer should be invalid, got %v", got)
	}

	rs := &cfRangeSet{prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}
	if !edgeAllowed("weir.example.test", netip.MustParseAddr("::ffff:192.0.2.9"), []string{"weir.example.test"}, nil, rs) {
		t.Fatal("ipv4-mapped cf peer should be allowed")
	}
	if edgeAllowed("weir.example.test", netip.Addr{}, []string{"weir.example.test"}, nil, rs) {
		t.Fatal("invalid peer must be denied")
	}
}

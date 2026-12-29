package center

import (
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/mailer"
)

type brandTestMailer struct {
	subjects []string
}

func (m *brandTestMailer) Send(_ mailer.SMTPConfig, _, subject, _ string) error {
	m.subjects = append(m.subjects, subject)
	return nil
}

func TestBrandNotificationMailAndTelegram(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	const settings = "/api/v1/admin/settings/"
	mustJSON(t, admin, "PUT", settings+"brand", map[string]string{"name": "微澜"}, 200)
	mail := &brandTestMailer{}
	s.Mail = mail
	mustJSON(t, admin, "PUT", settings+"smtp", map[string]any{"host": "smtp.example.test", "port": 465, "from": "noreply@example.test", "use_tls": true}, 200)
	mustJSON(t, admin, "POST", settings+"smtp/test", nil, 200)
	mustJSON(t, admin, "PUT", settings+"security", map[string]any{"registration_enabled": true, "email_verification": true}, 200)
	anon := &testClient{t: t, router: admin.router}
	mustJSON(t, anon, "POST", "/api/v1/auth/email", map[string]any{"email": "admin@example.test", "purpose": "reset"}, 200)
	mustJSON(t, anon, "POST", "/api/v1/auth/email", map[string]any{"email": "new@example.test", "purpose": "register"}, 200)
	if err := s.sendAlert(ctx, "admin@example.test", "测试告警"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"微澜 测试邮件", "微澜 找回密码", "微澜 注册验证", "微澜 运维提醒"}; !slices.Equal(mail.subjects, want) {
		t.Fatalf("mail subjects = %v, want %v", mail.subjects, want)
	}

	messages := make(chan string, 4)
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		messages <- body.Text
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(tg.Close)
	mustJSON(t, admin, "PUT", settings+"notify", map[string]any{"enabled": true, "bot_token": "123:TEST", "chat_id": "42", "api_base": tg.URL}, 200)
	mustJSON(t, admin, "POST", settings+"notify/test", nil, 200)
	if err := s.notifySecurityTighten(ctx); err != nil {
		t.Fatal(err)
	}
	rules := defaultAlertRules()
	rules.Rules[alertSecurityTighten] = ChannelRule{Bell: true}
	mustJSON(t, admin, "PUT", settings+"alert-rules", rules, 200)
	if err := s.notifySecurityTighten(ctx); err != nil {
		t.Fatal(err)
	}
	const generic = "Weir 安全临时收紧记录 仅用于测试普通通知"
	if err := s.Notify(ctx, generic); err != nil {
		t.Fatal(err)
	}
	want := []string{"微澜 测试通知：通知设置可用。", "微澜 已临时收紧安全策略。\n/ops/observe?tab=security", generic}
	if len(messages) != len(want) {
		t.Fatalf("Telegram deliveries = %d, want %d", len(messages), len(want))
	}
	for _, expected := range want {
		if got := <-messages; got != expected {
			t.Errorf("Telegram text = %q, want %q", got, expected)
		}
	}
	now := time.Now().UTC()
	action := protectionAction{ID: "brand-test", Automatic: true, CreatedAt: now, Until: now.Add(time.Hour)}
	s.Store.Ent.Resource.Create().SetKind(protectionActionKind).SetKey(action.ID).SetData(mustToMap(t, action)).ExecX(ctx)
	alerts, err := s.systemAlertConditions(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(alerts, func(a alertCondition) bool { return a.Kind == alertSecurityTighten && a.ObjectName == "微澜" }) {
		t.Fatal("security alert did not use the configured brand", alerts)
	}
}

func TestBrandUninitializedDSHFallsBackToDefault(t *testing.T) {
	parallelTest(t)
	s := &Server{}
	if msg, failed := s.callTool(t.Context(), "dsh", "site_status", nil); !failed || msg != "Weir 尚未初始化" {
		t.Fatalf("uninitialized dsh response = %q, %t", msg, failed)
	}
}

func TestBrandPublicAndSubscriptionMetadata(t *testing.T) {
	parallelTest(t)
	empty := &Server{}
	public := &testClient{t: t, router: empty.Router()}
	got := mustJSON(t, public, "GET", "/api/v1/brand", nil, 200)
	if got["name"] != "Weir" || got["has_logo"] != false || got["logo_version"] != "" {
		t.Fatalf("default brand: %v", got)
	}
	s, admin := newInstalledServer(t)
	public = &testClient{t: t, router: s.Router()}
	path := "/api/v1/admin/settings/brand"
	mustJSON(t, public, "GET", path, nil, 401)
	mustJSON(t, admin, "PUT", path, map[string]string{"name": strings.Repeat("喵", 61)}, 422)
	mustJSON(t, admin, "PUT", path, map[string]string{"name": "微澜", "support_url": "javascript:alert(1)"}, 422)
	mustJSON(t, admin, "PUT", path, map[string]string{"name": " 微澜 ", "support_url": "https://help.example.test/contact"}, 200)
	got = mustJSON(t, public, "GET", "/api/v1/brand", nil, 200)
	if got["name"] != "微澜" || got["support_url"] != "https://help.example.test/contact" {
		t.Fatalf("public brand: %v", got)
	}
	w := admin.do("GET", "/api/v1/me/subscription", nil, nil)
	b := decode(t, w)
	if b["brand_name"] != "微澜" || b["import_name"] != "微澜" {
		t.Fatalf("subscription metadata: %v", b)
	}
	if title := w.Header().Get("Profile-Title"); title != "base64:"+base64.StdEncoding.EncodeToString([]byte("微澜")) {
		t.Fatalf("title: %s", title)
	}
	_, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || params["filename"] != "微澜" {
		t.Fatalf("filename: %v %v", params, err)
	}
}

// 订阅组分享链接已删除（D3），品牌响应头与 sing-box 顶层键改在主订阅 /sub/<token> 上验证。
func TestBrandSingboxGroupUsesHeaders(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	const support = "https://help.example.test/contact"
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/brand", map[string]string{"name": "微澜", "support_url": support}, 200)
	node := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/nodes", map[string]any{"url": "trojan://test@203.0.113.1:443?sni=example.test#test"}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "brand@example.test", "all_nodes": false}, 200)
	uid := int(u["id"].(float64))
	base := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	view := mustJSON(t, admin, "GET", base, nil, 200)
	ref := "manual:" + itoa(int(node["id"].(float64)))
	mustJSON(t, admin, "PUT", base+"/grants", map[string]any{"refs": []string{ref}, "revision": view["revision"]}, 204)
	member := login(t, s, "brand@example.test", u["password"].(string))
	link := mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "日常", "all_nodes": false, "catalog_refs": []string{ref}}, 200)
	public := &testClient{t: t, router: s.Router()}
	w := public.do("GET", "/sub/"+link["token"].(string)+"?target=singbox", nil, nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("sing-box subscription: HTTP %d, %s", w.Code, w.Body.String())
	}
	// 主订阅的导入名是「品牌名 · 链接名」。
	const title = "微澜 · 日常"
	if got := w.Header().Get("Profile-Title"); got != "base64:"+base64.StdEncoding.EncodeToString([]byte(title)) {
		t.Fatalf("Profile-Title = %q", got)
	}
	disposition, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != title {
		t.Fatalf("Content-Disposition = %s, %v (%v)", disposition, params, err)
	}
	if w.Header().Get("Support-Url") != support || w.Header().Get("Profile-Web-Page-Url") == "" {
		t.Fatal("missing profile links in headers")
	}
	body := decode(t, w)
	if outbounds, ok := body["outbounds"].([]any); !ok || len(outbounds) == 0 {
		t.Fatalf("missing sing-box outbounds: %v", body)
	}
	for _, key := range []string{"brand_name", "import_name", "support_url", "logo_version"} {
		if _, ok := body[key]; ok {
			t.Errorf("unexpected sing-box JSON top-level key %q", key)
		}
	}
}

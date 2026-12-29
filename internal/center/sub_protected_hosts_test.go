package center

import (
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/subout"
)

func hasChinese(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func TestProtectedHostsAdminCRUDValidationAndAuth(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	path := "/api/v1/admin/subscriptions/protected-hosts"

	// 默认空 + no-store
	doc, w := mustJSONWithHeaders(t, admin, "GET", path, nil, nil, 200)
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET Cache-Control = %q, want no-store", cc)
	}
	if hosts, ok := doc["hosts"].([]any); !ok || len(hosts) != 0 {
		t.Fatalf("default hosts = %#v, want empty array", doc["hosts"])
	}

	// 保存并规范化、去重
	saved, w := mustJSONWithHeaders(t, admin, "PUT", path, map[string]any{
		"hosts": []string{" Weir.Example.Test. ", "weir.example.test", "203.0.113.7", "2001:0db8::1", "2001:db8::1"},
	}, nil, 200)
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("PUT Cache-Control = %q, want no-store", cc)
	}
	wantSaved := []any{"weir.example.test", "203.0.113.7", "2001:db8::1"}
	if !reflect.DeepEqual(saved["hosts"], wantSaved) {
		t.Fatalf("saved hosts = %#v, want %#v", saved["hosts"], wantSaved)
	}
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("subscriptions.protected_hosts")).CountX(t.Context()); n != 1 {
		t.Fatalf("audit count = %d, want 1", n)
	}

	// 非法项返回 422 + 中文原因，且原值不变
	badInputs := []string{
		"",
		"https://a.com",
		"a.com:443",
		"*.a.com",
		"a.com/path",
		"user@a.com",
		"[2001:db8::1]",
		"a..com",
		"999.999.999.999",
		"a_b.com",
	}
	for _, bad := range badInputs {
		resp := mustJSON(t, admin, "PUT", path, map[string]any{"hosts": []string{bad}}, 422)
		errObj, _ := resp["error"].(map[string]any)
		detail, _ := errObj["detail"].(string)
		if detail == "" || !hasChinese(detail) {
			t.Fatalf("bad host %q expected Chinese detail, got %#v", bad, resp)
		}
	}
	afterBad := mustJSON(t, admin, "GET", path, nil, 200)
	if !reflect.DeepEqual(afterBad["hosts"], wantSaved) {
		t.Fatalf("hosts changed after rejected PUTs: %#v, want %#v", afterBad["hosts"], wantSaved)
	}

	// 未知字段拒绝（400）
	mustJSON(t, admin, "PUT", path, map[string]any{"hosts": []string{}, "unknown": true}, 400)

	// 普通用户 403；未登录 401
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "ph-user@example.test", "password": "Passw0rd"}, 200)
	user := login(t, s, "ph-user@example.test", "Passw0rd")
	mustJSON(t, user, "GET", path, nil, 403)
	mustJSON(t, user, "PUT", path, map[string]any{"hosts": []string{"evil.example.test"}}, 403)

	anon := &testClient{t: t, router: admin.router}
	mustJSON(t, anon, "GET", path, nil, 401)
	mustJSON(t, anon, "PUT", path, map[string]any{"hosts": []string{"evil.example.test"}}, 401)
}

func TestProtectedHostsResolutionOrderAndIsolation(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 写入 center-origin
	if err := s.Store.Ent.Setting.Create().
		SetKey(originSettingKey).
		SetValue(map[string]any{"origin": "https://weir.example.net"}).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// 默认情况下 quick.example.net 和 example.net 不进入保护集合
	got, err := s.protectedHosts(ctx, "https://weir.example.net:8443")
	if err != nil {
		t.Fatal(err)
	}
	want := []subout.ProtectedHost{
		{Host: "weir.example.net", Source: "center_origin"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("protectedHosts = %+v, want %+v", got, want)
	}
	if _, ok := subout.MatchesProtectedHost(got, "domain", "quick.example.net"); ok {
		t.Fatal("quick.example.net must not be protected by default")
	}
	if _, ok := subout.MatchesProtectedHost(got, "domain_suffix", "example.net"); ok {
		t.Fatal("example.net must not be protected by default")
	}
	if _, ok := subout.CoveredByProtectedSuffix(got, "domain_suffix", "example.net"); !ok {
		t.Fatal("example.net should be reported as covering weir.example.net")
	}

	// 管理员显式登记列表（含与 centerOrigin 重复项）+ 不同的 siteOrigin
	mustJSON(t, admin, "PUT", "/api/v1/admin/subscriptions/protected-hosts", map[string]any{
		"hosts": []string{"extra.example.test", "weir.example.net", "203.0.113.7"},
	}, 200)
	got, err = s.protectedHosts(ctx, "https://alt.example.test:443")
	if err != nil {
		t.Fatal(err)
	}
	want = []subout.ProtectedHost{
		{Host: "weir.example.net", Source: "center_origin"},
		{Host: "alt.example.test", Source: "center_origin"},
		{Host: "extra.example.test", Source: "admin_list"},
		{Host: "203.0.113.7", Source: "admin_list"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("protectedHosts with admin list = %+v, want %+v", got, want)
	}
	if _, ok := subout.MatchesProtectedHost(got, "domain", "quick.example.net"); ok {
		t.Fatal("quick.example.net must stay unprotected unless explicitly listed")
	}
	if _, ok := subout.MatchesProtectedHost(got, "domain_suffix", "example.net"); ok {
		t.Fatal("example.net must stay unprotected unless explicitly listed")
	}

	// 管理员显式填写后才进入保护集合
	mustJSON(t, admin, "PUT", "/api/v1/admin/subscriptions/protected-hosts", map[string]any{
		"hosts": []string{"quick.example.net", "example.net"},
	}, 200)
	got, err = s.protectedHosts(ctx, "https://weir.example.net")
	if err != nil {
		t.Fatal(err)
	}
	if ph, ok := subout.MatchesProtectedHost(got, "domain", "quick.example.net"); !ok || ph.Source != "admin_list" {
		t.Fatalf("explicit quick.example.net = (%+v, %v), want admin_list hit", ph, ok)
	}
	if ph, ok := subout.MatchesProtectedHost(got, "domain_suffix", "example.net"); !ok || ph.Source != "admin_list" {
		t.Fatalf("explicit example.net = (%+v, %v), want admin_list hit", ph, ok)
	}
}

func TestProtectedHostsLoadFailureReturns503(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "PHFailNode",
	}, 200)
	links := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := links[0].(map[string]any)["token"].(string)

	// 正常状态下可正常拉取订阅与 info
	for _, urlPath := range []string{"/sub/" + token + "?target=clash", "/sub/" + token + "?target=weir", "/sub/" + token + "/info"} {
		w := admin.do("GET", urlPath, nil, nil)
		if w.Code != 200 {
			t.Fatalf("healthy GET %s = %d body=%.200s", urlPath, w.Code, w.Body.String())
		}
	}

	// 写入损坏的设置行，触发 decodeStrict 失败
	if err := s.Store.Ent.Setting.Create().
		SetKey(subProtectedHostsKey).
		SetValue(map[string]any{"hosts": "not-a-slice"}).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := s.protectedHosts(ctx, "https://weir.example.net"); err == nil {
		t.Fatal("protectedHosts expected error on corrupt setting")
	}

	for _, urlPath := range []string{
		"/api/v1/admin/subscriptions/protected-hosts",
		"/sub/" + token + "?target=clash",
		"/sub/" + token + "?target=weir",
		"/sub/" + token + "/info",
	} {
		w := admin.do("GET", urlPath, nil, nil)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "settings_unavailable") {
			t.Fatalf("corrupt GET %s = %d body=%s, want 503 settings_unavailable", urlPath, w.Code, w.Body.String())
		}
	}
}

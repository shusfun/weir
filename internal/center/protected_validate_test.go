package center

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const testCenterOrigin = "https://weir.example.net"

func setTestCenterOrigin(t *testing.T, s *Server, origin string) {
	t.Helper()
	if err := s.Store.Ent.Setting.Create().
		SetKey(originSettingKey).
		SetValue(map[string]any{"origin": origin}).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.origin.Lock()
	s.origin.loaded = false
	s.origin.value = ""
	s.origin.Unlock()
}

func stubSubCheckOK(s *Server) {
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) {
		return "checker", "protected-validate-test", nil
	}
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) {
		return nil, nil
	}
}

func assertProtectedDirect422(t *testing.T, resp map[string]any) {
	t.Helper()
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error object, got %#v", resp)
	}
	code, _ := errObj["code"].(string)
	if code != "protected_host_direct" {
		t.Fatalf("error code = %q, want protected_host_direct (resp=%#v)", code, resp)
	}
	detail, _ := errObj["detail"].(string)
	if detail == "" || !hasChinese(detail) {
		t.Fatalf("error detail = %q, want non-empty Chinese reason", detail)
	}
}

func customEntryByValue(t *testing.T, custom map[string]any, kind, value string) map[string]any {
	t.Helper()
	rows, _ := custom["entries"].([]any)
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if m["kind"] == kind && m["value"] == value {
			return m
		}
	}
	t.Fatalf("entry (%s, %s) not found in custom.entries: %#v", kind, value, rows)
	return nil
}

func TestProtectedDirectCustomEntriesAndView(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	stubSubCheckOK(s)

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true,
	}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "pd-user@example.test", "password": "Password2026", "all_nodes": true,
	}, 200)
	uid := int(u["id"].(float64))
	owner := login(t, s, "pd-user@example.test", "Password2026")

	// 基线规则：确保原清单非空，用于验证拒绝后条数、内容、Revision 均不变。
	root := "/api/v1/proxy/custom"
	baseView := mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": 0,
		"source":   "DOMAIN,keep.example.com,DIRECT",
		"target":   "direct",
	}, 200)
	baseCustom := baseView["custom"].(map[string]any)
	baseEntries := baseCustom["entries"].([]any)
	baseRev := int(baseCustom["revision"].(float64))
	basePolicyRev := mustLoadPolicy(t, s.Store.Ent.User.GetX(t.Context(), uid)).Revision

	// 1. 追加 DOMAIN,weir.example.net,DIRECT -> 422 protected_host_direct + 原清单与 Revision 不变
	resp := mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": baseRev,
		"source":   "DOMAIN,weir.example.net,DIRECT",
		"target":   "direct",
	}, 422)
	assertProtectedDirect422(t, resp)
	afterView := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	afterCustom := afterView["custom"].(map[string]any)
	if !reflect.DeepEqual(afterCustom["entries"], baseEntries) {
		t.Fatalf("entries changed after 422: got %#v, want %#v", afterCustom["entries"], baseEntries)
	}
	if gotRev := mustLoadPolicy(t, s.Store.Ent.User.GetX(t.Context(), uid)).Revision; gotRev != basePolicyRev {
		t.Fatalf("policy revision changed after 422: got %d, want %d", gotRev, basePolicyRev)
	}

	// 2. 追加 DOMAIN-SUFFIX,weir.example.net,DIRECT（精确等于主机）-> 422
	resp = mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": baseRev,
		"source":   "DOMAIN-SUFFIX,weir.example.net,DIRECT",
		"target":   "direct",
	}, 422)
	assertProtectedDirect422(t, resp)

	// 3. 追加 DOMAIN-SUFFIX,example.net,DIRECT -> 成功，GET 后带 protection.state=covered
	view := mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": baseRev,
		"source":   "DOMAIN-SUFFIX,example.net,DIRECT",
		"target":   "direct",
	}, 200)
	rev := int(view["custom"].(map[string]any)["revision"].(float64))
	gotView := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	coveredEntry := customEntryByValue(t, gotView["custom"].(map[string]any), "domain_suffix", "example.net")
	prot, ok := coveredEntry["protection"].(map[string]any)
	if !ok || prot["state"] != "covered" || prot["host"] != "weir.example.net" || !hasChinese(prot["reason"].(string)) {
		t.Fatalf("example.net protection = %#v, want covered for weir.example.net", coveredEntry["protection"])
	}

	// 4. 追加 DOMAIN,quick.example.net,DIRECT -> 成功，无 protection 字段
	view = mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": rev,
		"source":   "DOMAIN,quick.example.net,DIRECT",
		"target":   "direct",
	}, 200)
	rev = int(view["custom"].(map[string]any)["revision"].(float64))
	gotView = mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	quickEntry := customEntryByValue(t, gotView["custom"].(map[string]any), "domain", "quick.example.net")
	if _, hasProt := quickEntry["protection"]; hasProt {
		t.Fatalf("quick.example.net should not have protection field, got %#v", quickEntry["protection"])
	}

	// 5. DOMAIN,weir.example.net,PROXY -> 成功（不是直连）
	view = mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": rev,
		"source":   "DOMAIN,weir.example.net,PROXY",
		"target":   "proxy",
	}, 200)
	rev = int(view["custom"].(map[string]any)["revision"].(float64))
	proxyEntry := customEntryByValue(t, view["custom"].(map[string]any), "domain", "weir.example.net")
	if _, hasProt := proxyEntry["protection"]; hasProt {
		t.Fatalf("proxy entry for weir.example.net should not have protection field, got %#v", proxyEntry["protection"])
	}

	// PATCH 将 PROXY 改为 DIRECT -> 422 且原清单不变
	resp = mustJSON(t, owner, "PATCH", root+"/entries/"+proxyEntry["id"].(string), map[string]any{
		"revision": rev,
		"target":   "direct",
	}, 422)
	assertProtectedDirect422(t, resp)

	// 6. 文本清单整体保存（putCustomRules）含精确中心直连 -> 422 且原清单不变
	beforePut := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)["custom"].(map[string]any)
	beforePutPolicyRev := mustLoadPolicy(t, s.Store.Ent.User.GetX(t.Context(), uid)).Revision
	resp = mustJSON(t, owner, "PUT", root, map[string]any{
		"revision": rev,
		"source":   "DOMAIN,weir.example.net,DIRECT",
		"entries": []map[string]any{
			{"id": "new-1", "kind": "domain", "value": "weir.example.net", "target": "direct", "enabled": true, "bypass": false},
		},
	}, 422)
	assertProtectedDirect422(t, resp)
	afterPut := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)["custom"].(map[string]any)
	if !reflect.DeepEqual(afterPut["entries"], beforePut["entries"]) {
		t.Fatalf("entries changed after PUT 422: got %#v, want %#v", afterPut["entries"], beforePut["entries"])
	}
	if gotRev := mustLoadPolicy(t, s.Store.Ent.User.GetX(t.Context(), uid)).Revision; gotRev != beforePutPolicyRev {
		t.Fatalf("policy revision changed after PUT 422: got %d, want %d", gotRev, beforePutPolicyRev)
	}
}

func TestProtectedDirectHistoricalIgnoredAndAdminHostIsolation(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	stubSubCheckOK(s)

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true,
	}, 200)
	// 管理员保护主机清单包含 secret.example.com
	mustJSON(t, admin, "PUT", "/api/v1/admin/subscriptions/protected-hosts", map[string]any{
		"hosts": []string{"secret.example.com"},
	}, 200)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "hist-user@example.test", "password": "Password2026", "all_nodes": true,
	}, 200)
	uid := int(u["id"].(float64))
	owner := login(t, s, "hist-user@example.test", "Password2026")

	// 直接写入历史 policy，绕过 validator。
	userEnt := s.Store.Ent.User.GetX(t.Context(), uid)
	pol := mustLoadPolicy(t, userEnt)
	pol.Custom.Entries = []contracts.CustomEntry{
		{ID: "hist-center", Kind: "domain", Value: "weir.example.net", Target: "direct", Enabled: true, Bypass: true},
		{ID: "hist-suffix", Kind: "domain_suffix", Value: "example.net", Target: "direct", Enabled: true},
		{ID: "hist-normal", Kind: "domain", Value: "ok.other.test", Target: "direct", Enabled: true},
		// 宽后缀覆盖管理员清单里的 secret.example.com：普通用户视图不得借此看到该主机。
		{ID: "hist-wide", Kind: "domain_suffix", Value: "example.com", Target: "direct", Enabled: true},
	}
	pol.Revision = 5
	pol.Custom.Revision = 5
	if _, err := userEnt.Update().SetProxyPolicy(mustPolicyMap(t, pol)).Save(t.Context()); err != nil {
		t.Fatal(err)
	}

	gotView := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	rawJSON, _ := json.Marshal(gotView)
	if strings.Contains(string(rawJSON), "secret.example.com") {
		t.Fatalf("ordinary user GET /api/v1/proxy leaked admin protected host secret.example.com: %s", string(rawJSON))
	}

	custom := gotView["custom"].(map[string]any)
	ignoredEntry := customEntryByValue(t, custom, "domain", "weir.example.net")
	prot, ok := ignoredEntry["protection"].(map[string]any)
	if !ok || prot["state"] != "ignored" || prot["host"] != "weir.example.net" || !hasChinese(prot["reason"].(string)) {
		t.Fatalf("historical weir.example.net protection = %#v, want ignored", ignoredEntry["protection"])
	}
	coveredEntry := customEntryByValue(t, custom, "domain_suffix", "example.net")
	if cprot, ok := coveredEntry["protection"].(map[string]any); !ok || cprot["state"] != "covered" {
		t.Fatalf("historical example.net protection = %#v, want covered", coveredEntry["protection"])
	}
	normalEntry := customEntryByValue(t, custom, "domain", "ok.other.test")
	if _, hasProt := normalEntry["protection"]; hasProt {
		t.Fatalf("ok.other.test should not have protection, got %#v", normalEntry["protection"])
	}

	// 历史 ignored 条目存在时，仍允许停用它与删除它，以及追加无关规则。
	v := mustJSON(t, owner, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": 5,
		"source":   "DOMAIN,another.other.test,DIRECT",
		"target":   "direct",
	}, 200)
	rev := int(v["custom"].(map[string]any)["revision"].(float64))
	v = mustJSON(t, owner, "PATCH", "/api/v1/proxy/custom/entries/hist-center", map[string]any{
		"revision": rev,
		"enabled":  false,
	}, 200)
	rev = int(v["custom"].(map[string]any)["revision"].(float64))
	mustJSON(t, owner, "DELETE", "/api/v1/proxy/custom/entries/hist-center", map[string]any{
		"revision": rev,
	}, 200)
}

func TestProtectedDirectScenarioAndAdvisor(t *testing.T) {
	parallelTest(t)
	f := newScenarioFixture(t)
	setTestCenterOrigin(t, f.s, testCenterOrigin)

	// 直接把历史中心直连写入 admin policy，检验 advisor 不再推荐它。
	adminU := f.s.Store.Ent.User.GetX(t.Context(), f.adminU.ID)
	pol := mustLoadPolicy(t, adminU)
	pol.Custom.Entries = []contracts.CustomEntry{
		{ID: "adv-hist-center", Kind: "domain", Value: "weir.example.net", Target: "direct", Enabled: true, Bypass: true},
		{ID: "adv-hist-suffix", Kind: "domain_suffix", Value: "example.net", Target: "direct", Enabled: true},
		{ID: "adv-hist-quick", Kind: "domain", Value: "quick.example.net", Target: "direct", Enabled: true},
	}
	if _, err := adminU.Update().SetProxyPolicy(mustPolicyMap(t, pol)).Save(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Advisor 不应把精确受保护主机放进 recommended_plan.direct_domains
	adv := mustJSON(t, f.admin, "GET", "/api/v1/admin/scenario/advisor", nil, 200)
	plan := adv["recommended_plan"].(map[string]any)
	dd, _ := plan["direct_domains"].([]any)
	for _, raw := range dd {
		if raw == "weir.example.net" {
			t.Fatalf("advisor recommended_plan.direct_domains contains protected host weir.example.net: %#v", dd)
		}
	}
	if len(dd) != 2 {
		t.Fatalf("advisor recommended_plan.direct_domains = %#v, want [example.net quick.example.net]", dd)
	}

	// 场景编排 DirectDomains 含 weir.example.net -> 422 protected_host_direct
	beforeRev := mustLoadPolicy(t, f.s.Store.Ent.User.GetX(t.Context(), f.adminU.ID)).Revision
	resp := mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
		"direct_domains":    []string{"weir.example.net"},
	}, 422)
	assertProtectedDirect422(t, resp)
	if gotRev := mustLoadPolicy(t, f.s.Store.Ent.User.GetX(t.Context(), f.adminU.ID)).Revision; gotRev != beforeRev {
		t.Fatalf("policy revision changed after scenario 422: got %d, want %d", gotRev, beforeRev)
	}

	// 场景编排 DirectDomains 含 example.net -> 成功（200）
	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
		"direct_domains":    []string{"example.net"},
	}, 200)
}

func TestProtectedDirectCorruptSettingFailsClosed503(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	stubSubCheckOK(s)

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true,
	}, 200)
	if err := s.Store.Ent.Setting.Create().
		SetKey(subProtectedHostsKey).
		SetValue(map[string]any{"hosts": "corrupt"}).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}

	// 保存路径读保护主机失败 -> 503，不放行
	mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": 0,
		"source":   "DOMAIN,any.example.com,DIRECT",
		"target":   "direct",
	}, 503)

	// GET 视图读保护主机失败 -> 503
	mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 503)
}

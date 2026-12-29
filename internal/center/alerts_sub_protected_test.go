package center

import (
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestSubAlertProtectedDirectAndRecovery(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	ctx := t.Context()
	now := time.Now().UTC()

	// GET /api/v1/admin/settings/alert-rules 的 rules 含 sub.protected_direct。
	rulesResp := mustJSON(t, admin, "GET", "/api/v1/admin/settings/alert-rules", nil, 200)
	rulesMap, ok := rulesResp["rules"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected alert-rules response: %#v", rulesResp)
	}
	if _, ok := rulesMap["sub.protected_direct"].(map[string]any); !ok {
		t.Fatalf("alert-rules missing sub.protected_direct: %#v", rulesMap)
	}

	userA := s.Store.Ent.User.Create().SetEmail("hist-a@example.test").SetName("Alice").SetPasswordHash("fixture").SaveX(ctx)
	userB := s.Store.Ent.User.Create().SetEmail("hist-b@example.test").SetName("Bob").SetPasswordHash("fixture").SaveX(ctx)

	// 直接写入历史 policy，绕过 validator。
	polA := mustLoadPolicy(t, userA)
	polA.Custom.Entries = []contracts.CustomEntry{
		{ID: "hist-center", Kind: "domain", Value: "weir.example.net", Target: "direct", Enabled: true},
		{ID: "hist-suffix", Kind: "domain_suffix", Value: "example.net", Target: "direct", Enabled: true},
	}
	polA.Revision = 1
	polA.Custom.Revision = 1
	userA = userA.Update().SetProxyPolicy(mustPolicyMap(t, polA)).SaveX(ctx)

	polB := mustLoadPolicy(t, userB)
	polB.Custom.Entries = []contracts.CustomEntry{
		{ID: "hist-other", Kind: "domain", Value: "quick.example.net", Target: "direct", Enabled: true},
	}
	polB.Revision = 1
	polB.Custom.Revision = 1
	_ = userB.Update().SetProxyPolicy(mustPolicyMap(t, polB)).SaveX(ctx)

	findProtectedDirect := func() []alertCondition {
		t.Helper()
		conds, err := s.alertConditions(ctx, now, defaultAlertRules())
		if err != nil {
			t.Fatal(err)
		}
		var out []alertCondition
		for _, c := range conds {
			if c.Kind == "sub.protected_direct" {
				out = append(out, c)
			}
		}
		return out
	}

	hits := findProtectedDirect()
	if len(hits) != 1 {
		t.Fatalf("want 1 sub.protected_direct condition, got %d: %+v", len(hits), hits)
	}
	a := hits[0]
	wantHref := "/users?user=" + itoa(userA.ID)
	wantNotifyName := "用户 #" + itoa(userA.ID)
	wantTitle := "用户「Alice」有 1 条直连规则指向中心域名，已被系统忽略"
	if a.Severity != "warning" || a.ObjectType != "user" || a.ObjectID != userA.ID || a.Href != wantHref {
		t.Fatalf("unexpected condition metadata: %+v", a)
	}
	if a.Title != wantTitle || a.Detail != "建议停用或删除这些条目" {
		t.Fatalf("unexpected condition text: title=%q detail=%q", a.Title, a.Detail)
	}
	if a.notifyName != wantNotifyName {
		t.Fatalf("notifyName=%q, want %q", a.notifyName, wantNotifyName)
	}
	if msg := alertMessage(a, false); strings.Contains(msg, "Alice") || strings.Contains(msg, "hist-a@example.test") || strings.Contains(msg, "weir.example.net") {
		t.Fatalf("notify message leaked sensitive info: %q", msg)
	}

	// 停用用户 A 指向中心域名的条目后，条件消失。
	polA.Custom.Entries[0].Enabled = false
	polA.Revision = 2
	polA.Custom.Revision = 2
	userA.Update().SetProxyPolicy(mustPolicyMap(t, polA)).ExecX(ctx)

	if after := findProtectedDirect(); len(after) != 0 {
		t.Fatalf("expected sub.protected_direct condition to clear after disabling entry, got %+v", after)
	}
}

package center

import (
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
)

func TestSubPullHistoryKeepsRevokedAndLabelsDeletedGate(t *testing.T) {
	parallelTest(t)
	s, admin, gRevoked := setupGate(t)
	gDeleted := pairFakeGate(t, admin)
	ctx := t.Context()

	revokedID := int(gRevoked.id)
	deletedID := int(gDeleted.id)
	s.Store.Ent.Gate.UpdateOneID(revokedID).SetName("revoked-hk").SetStatus(gate.StatusActive).SetPublicHost("203.0.113.10").ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(deletedID).SetName("deleted-sg").SetStatus(gate.StatusActive).SetPublicHost("203.0.113.11").ExecX(ctx)

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "pull-hist@example.test", "password": "Passw0rd-pull1", "node_ids": []int{},
	}, 200)
	uid := int(uResp["id"].(float64))
	lnk := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(ctx)
	userClient := login(t, s, "pull-hist@example.test", "Passw0rd-pull1")

	now := time.Now().UTC()
	s.Store.Ent.SubPull.Create().
		SetLinkID(lnk.ID).SetUserID(uid).SetAt(now.Add(-time.Minute)).
		SetTarget("clash").SetStatus("ok").SetPath("proxy").SetIP("203.0.113.11").SetViaGateID(deletedID).
		SaveX(ctx)
	s.Store.Ent.SubPull.Create().
		SetLinkID(lnk.ID).SetUserID(uid).SetAt(now).
		SetTarget("clash").SetStatus("ok").SetPath("proxy").SetIP("203.0.113.10").SetViaGateID(revokedID).
		SaveX(ctx)

	// 撤销第一台 Gate，物理删除第二台 Gate，并使活跃 IP 目录缓存失效。
	s.Store.Ent.Gate.UpdateOneID(revokedID).SetStatus(gate.StatusRevoked).ExecX(ctx)
	s.Store.Ent.Gate.DeleteOneID(deletedID).ExecX(ctx)
	s.invalidateGateIPDirectory()

	resp := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links/"+itoa(lnk.ID)+"/pulls", nil, 200)
	items := resp["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2: %#v", len(items), items)
	}
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	if got := first["via_gate_name"]; got != "revoked-hk" {
		t.Errorf("revoked gate pull via_gate_name = %#v, want %q", got, "revoked-hk")
	}
	if got := second["via_gate_name"]; got != "未知" {
		t.Errorf("deleted gate pull via_gate_name = %#v, want %q", got, "未知")
	}

	// link-stats 的 last_pull 也应保留已撤销 Gate 名称。
	statsResp := mustJSON(t, admin, "GET", "/api/v1/admin/link-stats", nil, 200)
	var found bool
	for _, raw := range statsResp["items"].([]any) {
		row := raw.(map[string]any)
		if int(row["id"].(float64)) != lnk.ID {
			continue
		}
		found = true
		lp, ok := row["last_pull"].(map[string]any)
		if !ok {
			t.Fatalf("link-stats missing last_pull: %#v", row)
		}
		if got := lp["via_gate_name"]; got != "revoked-hk" {
			t.Errorf("link-stats last_pull via_gate_name = %#v, want %q", got, "revoked-hk")
		}
	}
	if !found {
		t.Fatalf("link %d not found in admin link-stats", lnk.ID)
	}

	// 普通用户不得看到 via_gate_name 或来源 IP。
	userResp := mustJSON(t, userClient, "GET", "/api/v1/me/links/"+itoa(lnk.ID)+"/pulls", nil, 200)
	for _, raw := range userResp["items"].([]any) {
		item := raw.(map[string]any)
		for _, forbidden := range []string{"via_gate_name", "ip", "place", "org"} {
			if _, exists := item[forbidden]; exists {
				t.Errorf("user pulls leaked %q: %#v", forbidden, item)
			}
		}
	}
}

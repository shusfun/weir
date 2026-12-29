package center

import (
	"testing"
	"time"

	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func TestCustomViewAirportAutoEmptyFallback(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeID := int(n["id"].(float64))
	device := s.Store.Ent.Gate.GetX(ctx, int(g.id))
	s.Store.Ent.Gate.UpdateOneID(device.ID).
		SetLastSeenAt(time.Now()).
		SetAppliedRevision(device.ConfigRevision).
		SetKernelsRunning(map[string]string{"xray": "test", "sing-box": "test"}).
		SetListeningPorts([]map[string]any{{"port": n["port"]}}).
		ExecX(ctx)

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "custom-ap@example.test", "password": "CustomApPass2026!", "all_nodes": false, "node_ids": []int{nodeID}, "unlimited": true,
	}, 200)
	uid := int(uResp["id"].(float64))

	u := s.Store.Ent.User.GetX(ctx, uid)
	pol := mustLoadPolicy(t, u)
	pol.Custom.Entries = []contracts.CustomEntry{
		{ID: "rule-ap", Kind: "domain", Value: "airport-only.example", Target: "airport-auto", Enabled: true},
	}
	s.Store.Ent.User.UpdateOneID(uid).SetProxyPolicy(mustPolicyMap(t, pol)).ExecX(ctx)

	member := login(t, s, "custom-ap@example.test", "CustomApPass2026!")

	findRule := func(view map[string]any, id string) map[string]any {
		t.Helper()
		custom := view["custom"].(map[string]any)
		for _, raw := range custom["entries"].([]any) {
			entry := raw.(map[string]any)
			if entry["id"] == id {
				return entry
			}
		}
		t.Fatalf("custom entry %q not found in %+v", id, custom["entries"])
		return nil
	}

	// 1. 无机场节点时：effective_target 应回落到 proxy，且带 AirportPoolEmptyReason。
	emptyView := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	emptyEntry := findRule(emptyView, "rule-ap")
	if got, _ := emptyEntry["effective_target"].(string); got != "proxy" {
		t.Fatalf("empty airport pool effective_target = %q, want %q (entry=%+v)", got, "proxy", emptyEntry)
	}
	if got, _ := emptyEntry["warning"].(string); got != subout.AirportPoolEmptyReason {
		t.Fatalf("empty airport pool warning = %q, want %q (entry=%+v)", got, subout.AirportPoolEmptyReason, emptyEntry)
	}

	// 2. 授权可用机场节点后：effective_target 应保持 airport-auto，且不带 warning。
	_, srcRef := seedTestSourceNode(t, s, admin, "CustomAP", "trojan://appass@198.51.100.55:443?sni=ap.example#CustomAP")
	catBase := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	catView := mustJSON(t, admin, "GET", catBase, nil, 200)
	mustJSON(t, admin, "PUT", catBase+"/grants", map[string]any{
		"refs": []string{"node:" + itoa(nodeID), srcRef}, "revision": catView["revision"],
	}, 204)

	withAPView := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	withAPEntry := findRule(withAPView, "rule-ap")
	if got, _ := withAPEntry["effective_target"].(string); got != "airport-auto" {
		t.Fatalf("with airport node effective_target = %q, want %q (entry=%+v)", got, "airport-auto", withAPEntry)
	}
	if _, hasWarning := withAPEntry["warning"]; hasWarning {
		t.Fatalf("with airport node should not have warning, got entry=%+v", withAPEntry)
	}

	// 3. 禁用该机场协议后（airport 池再次为空）：effective_target 再次回落到 proxy 并带 warning。
	rev := int(withAPView["policy"].(map[string]any)["revision"].(float64))
	mustJSON(t, member, "PUT", "/api/v1/proxy", map[string]any{
		"revision":     rev,
		"disabled":     []string{"external:trojan"},
		"hidden_lines": []string{},
		"auto":         map[string]any{"refresh_minutes": 60},
	}, 200)

	disabledView := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	disabledEntry := findRule(disabledView, "rule-ap")
	if got, _ := disabledEntry["effective_target"].(string); got != "proxy" {
		t.Fatalf("disabled airport protocol effective_target = %q, want %q (entry=%+v)", got, "proxy", disabledEntry)
	}
	if got, _ := disabledEntry["warning"].(string); got != subout.AirportPoolEmptyReason {
		t.Fatalf("disabled airport protocol warning = %q, want %q (entry=%+v)", got, subout.AirportPoolEmptyReason, disabledEntry)
	}
}

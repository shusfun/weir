package center

import (
	"fmt"
	"strings"
	"testing"
)

func TestPreviewProfileReturnsCompatibility(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	// Import one supported trojan node and one unsupported xhttp node so sing-box preview emits a warning.
	trojan := "trojan://pass1@203.0.113.10:443?sni=example.com#OK-Trojan"
	xhttp := "vless://b831381d-6324-4d53-ad4f-8cda48b30811@203.0.113.11:443?type=xhttp&path=/xh&host=example.com#Skip-XHTTP"
	snell := "snell://psk123@203.0.113.12:6333?version=4#Skip-Snell"
	imp := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/nodes/import", map[string]any{
		"content": trojan + "\n" + xhttp + "\n" + snell,
		"group":   "测试",
	}, 200)
	if int(imp["imported"].(float64)) != 3 {
		t.Fatalf("expected 3 imported nodes, got %v", imp)
	}
	nodes := mustJSON(t, admin, "GET", "/api/v1/admin/subscriptions/nodes", nil, 200)["items"].([]any)
	nodeIDs := make([]int, 0, len(nodes))
	for _, n := range nodes {
		nodeIDs = append(nodeIDs, int(n.(map[string]any)["id"].(float64)))
	}
	p := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles", map[string]any{
		"name":     "singbox兼容预览",
		"node_ids": nodeIDs,
		"settings": map[string]any{"template": "builtin:clash_weir_minimal"},
	}, 200)
	pid := int(p["id"].(float64))

	pre := mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/subscriptions/profiles/%d/preview", pid), map[string]any{"target": "singbox"}, 200)
	rawCompat, ok := pre["compatibility"].([]any)
	if !ok || len(rawCompat) != 1 {
		t.Fatalf("expected compatibility array of length 1 matching /sub-info/:token shape, got %#v", pre["compatibility"])
	}
	item, ok := rawCompat[0].(map[string]any)
	if !ok {
		t.Fatalf("expected compatibility[0] object, got %#v", rawCompat[0])
	}
	for _, key := range []string{"target", "included_nodes", "excluded_nodes", "affected_groups", "affected_rules", "warnings"} {
		if _, exists := item[key]; !exists {
			t.Errorf("compatibility[0] missing field %q: %#v", key, item)
		}
	}
	if item["target"] != "singbox" {
		t.Errorf("compatibility[0].target = %v, want singbox", item["target"])
	}
	warnings, _ := item["warnings"].([]any)
	if len(warnings) < 2 {
		t.Fatalf("expected at least 2 warnings (xhttp, snell), got %#v", item["warnings"])
	}
	hasReason := func(substr string) bool {
		for _, w := range warnings {
			if m, ok := w.(map[string]any); ok {
				if r, _ := m["reason"].(string); strings.Contains(r, substr) && strings.Contains(r, "已跳过该节点") {
					return true
				}
			}
		}
		return false
	}
	if !hasReason("xhttp") || !hasReason("snell") {
		t.Errorf("expected xhttp and snell skip warnings, got %#v", warnings)
	}
}

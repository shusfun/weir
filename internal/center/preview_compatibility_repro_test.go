package center

import (
	"strings"
	"testing"
)

func TestPreviewSubscriptionIncludesCompatibilityReport(t *testing.T) {
	parallelTest(t)
	_, admin, fg := setupGate(t)
	gid := int(fg.id)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "EgernFPNode",
	}, 200)
	links := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	linkMap := links[0].(map[string]any)
	linkID := int(linkMap["id"].(float64))
	token := linkMap["token"].(string)

	// 先确认 /api/v1/sub-info/:token 的 egern compatibility report 会产出 TLS 指纹 warning。
	info := mustJSON(t, admin, "GET", "/api/v1/sub-info/"+token, nil, 200)
	var subInfoEgern map[string]any
	for _, raw := range info["compatibility"].([]any) {
		r := raw.(map[string]any)
		if r["target"] == "egern" {
			subInfoEgern = r
			break
		}
	}
	if subInfoEgern == nil {
		t.Fatal("sub-info missing egern compatibility report")
	}

	preview := mustJSON(t, admin, "GET", "/api/v1/proxy/preview?link_id="+itoa(linkID)+"&target=egern", nil, 200)
	list, _ := preview["compatibility"].([]any)
	if len(list) != 1 {
		t.Fatalf("GET /api/v1/proxy/preview compatibility must be a one-item array like /sub-info: %v", preview["compatibility"])
	}
	compat, ok := list[0].(map[string]any)
	if !ok {
		t.Fatalf("GET /api/v1/proxy/preview missing compatibility report object: %v", preview["compatibility"])
	}
	if compat["target"] != "egern" {
		t.Fatalf("preview compatibility.target = %v, want egern", compat["target"])
	}
	if compat["included_nodes"] != subInfoEgern["included_nodes"] {
		t.Fatalf("preview included_nodes = %v, sub-info = %v", compat["included_nodes"], subInfoEgern["included_nodes"])
	}
	for _, key := range []string{"excluded_nodes", "affected_groups", "affected_rules"} {
		if _, ok := compat[key].([]any); !ok {
			t.Fatalf("preview compatibility.%s is not array: %+v", key, compat)
		}
	}
	warnings, ok := compat["warnings"].([]any)
	if !ok || len(warnings) == 0 {
		t.Fatalf("preview compatibility missing warnings for egern: %+v", compat)
	}
	foundFP := false
	for _, raw := range warnings {
		w := raw.(map[string]any)
		if reason, _ := w["reason"].(string); strings.Contains(reason, "Egern 不支持 TLS 指纹") {
			foundFP = true
			break
		}
	}
	if !foundFP {
		t.Fatalf("preview compatibility warnings missing Egern TLS fingerprint warning: %+v", warnings)
	}
}

package center

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

var safeSubInfoNodeRefPattern = regexp.MustCompile(`^(?:node|chain):\d+(?::edge:[0-9a-f]{8})?$`)

func TestSubInfoNodesIncludeRefMatchingWarnings(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	gate, err := s.Store.Ent.Gate.Get(t.Context(), gid)
	if err != nil {
		t.Fatalf("get gate: %v", err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "EgernRefNode",
	}, 200)
	links := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := links[0].(map[string]any)["token"].(string)

	info := mustJSON(t, admin, "GET", "/api/v1/sub-info/"+token, nil, 200)
	nodes, ok := info["nodes"].([]any)
	if !ok || len(nodes) == 0 {
		t.Fatalf("sub-info missing nodes: %#v", info["nodes"])
	}

	nodeRefs := make(map[string]string, len(nodes))
	for _, raw := range nodes {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("sub-info node entry is not object: %#v", raw)
		}
		ref, _ := m["ref"].(string)
		name, _ := m["name"].(string)
		if ref == "" {
			t.Fatalf("sub-info node missing ref: %#v", m)
		}
		if !safeSubInfoNodeRefPattern.MatchString(ref) {
			t.Fatalf("sub-info node ref %q is not an opaque node/chain ref", ref)
		}
		if (gate.Name != "" && strings.Contains(ref, gate.Name)) || (gate.PublicHost != "" && strings.Contains(ref, gate.PublicHost)) {
			t.Fatalf("sub-info node ref %q leaked gate name or host", ref)
		}
		nodeRefs[ref] = name
	}

	var egernReport map[string]any
	for _, raw := range info["compatibility"].([]any) {
		r := raw.(map[string]any)
		if r["target"] == "egern" {
			egernReport = r
			break
		}
	}
	if egernReport == nil {
		t.Fatalf("sub-info missing egern compatibility report")
	}
	warnings, _ := egernReport["warnings"].([]any)
	if len(warnings) == 0 {
		t.Fatalf("sub-info egern report missing TLS fingerprint warning: %#v", egernReport)
	}
	matched := 0
	for _, raw := range warnings {
		w := raw.(map[string]any)
		id, _ := w["id"].(string)
		reason, _ := w["reason"].(string)
		if !strings.Contains(reason, "Egern 不支持 TLS 指纹") {
			continue
		}
		if id == "" {
			t.Fatalf("egern warning missing id: %#v", w)
		}
		if _, exists := nodeRefs[id]; !exists {
			t.Fatalf("egern warning id %q does not match any sub-info node ref: %#v", id, nodeRefs)
		}
		matched++
	}
	if matched == 0 {
		t.Fatalf("expected at least one egern TLS fingerprint warning matching sub-info node ref, got %#v", warnings)
	}
}

func TestProfilePreviewEgernIncludesNodeWarnings(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	fpNode := "trojan://pass1@203.0.113.10:443?sni=example.com&fp=chrome#HK-FP-Node"
	plainNode := "trojan://pass2@203.0.113.11:443?sni=example.com#SG-Plain-Node"
	imp := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/nodes/import", map[string]any{
		"content": fpNode + "\n" + plainNode,
		"group":   "测试",
	}, 200)
	if int(imp["imported"].(float64)) != 2 {
		t.Fatalf("expected 2 imported nodes, got %v", imp)
	}
	nodes := mustJSON(t, admin, "GET", "/api/v1/admin/subscriptions/nodes", nil, 200)["items"].([]any)
	nodeIDs := make([]int, 0, len(nodes))
	for _, n := range nodes {
		nodeIDs = append(nodeIDs, int(n.(map[string]any)["id"].(float64)))
	}
	p := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles", map[string]any{
		"name":     "egern兼容预览",
		"node_ids": nodeIDs,
		"settings": map[string]any{"template": "builtin:clash_weir_minimal"},
	}, 200)
	pid := int(p["id"].(float64))

	pre := mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/subscriptions/profiles/%d/preview", pid), map[string]any{"target": "egern"}, 200)
	rawCompat, ok := pre["compatibility"].([]any)
	if !ok || len(rawCompat) != 1 {
		t.Fatalf("expected compatibility array of length 1, got %#v", pre["compatibility"])
	}
	item := rawCompat[0].(map[string]any)
	if item["target"] != "egern" {
		t.Fatalf("compatibility[0].target = %v, want egern", item["target"])
	}
	warnings, ok := item["warnings"].([]any)
	if !ok || len(warnings) != 1 {
		t.Fatalf("expected 1 Egern TLS fingerprint warning, got %#v", item["warnings"])
	}
	w := warnings[0].(map[string]any)
	wName, _ := w["name"].(string)
	if !strings.Contains(wName, "HK-FP-Node") {
		t.Errorf("warning.name = %q, want display name containing HK-FP-Node", wName)
	}
	if out, _ := pre["output"].(string); !strings.Contains(out, wName) {
		t.Errorf("warning.name = %q not found in rendered egern output", wName)
	}
	if reason, _ := w["reason"].(string); !strings.Contains(reason, "Egern 不支持 TLS 指纹") {
		t.Errorf("warning.reason = %q, want Egern TLS fingerprint warning", reason)
	}
}

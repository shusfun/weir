package sub

import (
	"encoding/json"
	"strings"
	"testing"

	js "github.com/shusfun/weir/internal/sub/jscompat"
)

func TestSingboxFallbackMapsToURLTestWithWarning(t *testing.T) {
	nodes := "trojan://pass@jp.example.com:443?sni=jp.example.com#JP-01"
	tpl := "[Proxy Group]\n主备 = fallback, JP-01, DIRECT\n[Rule]\nFINAL,主备\n"
	out, warnings := RenderSingboxFromIniTemplate(tpl, js.Obj("nodeList", nodes, "addFlagEmoji", false))
	var doc struct {
		Outbounds []struct {
			Tag  string `json:"tag"`
			Type string `json:"type"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	found := false
	for _, ob := range doc.Outbounds {
		if ob.Tag == "主备" {
			found = true
			if ob.Type != "urltest" {
				t.Errorf("fallback group type = %q, want urltest", ob.Type)
			}
		}
	}
	if !found {
		t.Fatalf("fallback group 主备 missing from outbounds")
	}
	hasWarn := false
	for _, w := range warnings {
		if w.Name == "主备" && strings.Contains(w.Reason, "fallback") && strings.Contains(w.Reason, "urltest") {
			hasWarn = true
		}
	}
	if !hasWarn {
		t.Errorf("expected fallback downgrade warning matching subout, got %+v", warnings)
	}
}

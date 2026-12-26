package subgroup

import (
	"strings"
	"testing"
)

func TestRenderSingboxCompatibilityWarnings(t *testing.T) {
	nodes := strings.Join([]string{
		"trojan://pass@203.0.113.1:443?sni=example.com#OK",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@203.0.113.2:443?type=xhttp&path=/xh&host=example.com#XHTTP",
		"snell://psk@203.0.113.3:6333?version=4#Snell",
	}, "\n")
	tpl, ok := BuiltinTemplate("clash_weir_minimal")
	if !ok {
		t.Fatal("missing clash_weir_minimal template")
	}
	_, ct, report, err := Render(nodes, "singbox", RenderOptions{FileName: "compat"}, tpl)
	if err != nil {
		t.Fatalf("Render singbox failed: %v", err)
	}
	if !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("unexpected content-type: %q", ct)
	}
	if report.Target != "singbox" || report.IncludedNodes != 1 {
		t.Fatalf("unexpected report counts: %+v", report)
	}
	var hasXHTTP, hasSnell, hasFallback bool
	for _, w := range report.Warnings {
		if strings.Contains(w.Reason, "xhttp") && strings.Contains(w.Reason, "已跳过该节点") {
			hasXHTTP = true
		}
		if strings.Contains(w.Reason, "snell") && strings.Contains(w.Reason, "已跳过该节点") {
			hasSnell = true
		}
		if strings.Contains(w.Reason, "fallback") && strings.Contains(w.Reason, "urltest") {
			hasFallback = true
		}
	}
	if !hasXHTTP || !hasSnell || !hasFallback {
		t.Fatalf("expected xhttp, snell, and fallback warnings, got %+v", report.Warnings)
	}
}

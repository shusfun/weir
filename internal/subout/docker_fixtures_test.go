package subout

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
)

// TestWriteClientAcceptanceFixtures validates multi-protocol subscription outputs across
// Clash, sing-box, Shadowrocket, and base64. When WEIR_CLIENT_FIXTURE_DIR is set, it also
// exports the rendered fixtures for deploy/check_clients_docker.py offline container checks.
func TestWriteClientAcceptanceFixtures(t *testing.T) {
	items := []Item{
		{
			Ref:    "node:1",
			Type:   "hysteria2",
			Auto:   true,
			Direct: true,
			Link:   "hysteria2://secret-pass@198.51.100.10:29685?sni=hy2.example.com&obfs=salamander&obfs-password=obfspass#LA-Hy2",
		},
		{
			Ref:    "node:2",
			Type:   "vless-reality",
			Auto:   true,
			Direct: true,
			Link:   "vless://11111111-1111-4111-8111-111111111111@198.51.100.11:28620?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.amd.com&fp=chrome&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=abcd1234#LA-REALITY",
		},
		{
			Ref:    "node:3",
			Type:   "vless-httpupgrade",
			Auto:   false,
			Direct: true,
			Link:   "vless://22222222-2222-4222-8222-222222222222@198.51.100.12:2053?encryption=none&security=tls&sni=origin.example.com&fp=chrome&alpn=http%2F1.1&type=httpupgrade&host=origin.example.com&path=%2Fws-direct#Origin-Direct",
		},
		{
			Ref:               "node:3:edge:cand1",
			Type:              "vless-httpupgrade",
			EdgeCandidateCode: "cand1",
			Auto:              false,
			Direct:            true,
			Link:              "vless://22222222-2222-4222-8222-222222222222@cf-best.example.com:443?encryption=none&security=tls&sni=origin.example.com&fp=chrome&alpn=http%2F1.1&type=httpupgrade&host=origin.example.com&path=%2Fs%2Fabc123def456%2Ftoken#CF-Domain-Edge",
		},
	}

	plan := &Plan{
		ProtectedHosts: []ProtectedHost{
			{Host: "center.example.com", Source: "center_origin"},
		},
		Groups: []contracts.ProxyGroup{
			{ID: 1, Name: "AI-Main", Kind: "url-test", Members: []string{"node:1", "node:2"}, IntervalSeconds: contracts.DefaultGroupIntervalSeconds, ToleranceMS: 50},
			{ID: 2, Name: "CF-Fallback", Kind: "url-test", Members: []string{"node:3", "node:3:edge:cand1"}, IntervalSeconds: contracts.DefaultGroupIntervalSeconds, ToleranceMS: 50},
		},
		Rules: []Rule{
			{ID: "r-ai", Kind: "domain_suffix", Values: []string{"openai.com"}, Target: "group:1"},
			{ID: "r-cn-domains", Kind: "rule_set", Values: []string{CNDomainsRuleSetTag}, Target: "direct"},
			{ID: "r-cn", Kind: "geoip", Values: []string{"cn"}, Target: "direct"},
		},
		GroupURL: func(key string) string { return "https://center.example.com/sub/test-token/group/" + key },
		RuleSetURL: func(key, format string) string {
			return "https://center.example.com/sub/test-token/ruleset/" + key + "?format=" + format
		},
	}

	clashBody, _, clashReport, err := RenderPlanDetailed(items, "clash", plan)
	if err != nil || clashReport.IncludedNodes != 4 {
		t.Fatalf("clash render failed: included=%d err=%v", clashReport.IncludedNodes, err)
	}
	var clashDoc map[string]any
	if err := yaml.Unmarshal(clashBody, &clashDoc); err != nil {
		t.Fatalf("clash yaml invalid: %v", err)
	}
	if _, hasProv := clashDoc["proxy-providers"]; hasProv {
		t.Fatalf("clash output must not emit proxy-providers")
	}
	if proxies, _ := clashDoc["proxies"].([]any); len(proxies) != 4 {
		t.Fatalf("expected 4 inline clash proxies, got %d", len(proxies))
	}
	dnsMap, _ := clashDoc["dns"].(map[string]any)
	if dnsMap == nil || dnsMap["proxy-server-nameserver"] == nil {
		t.Fatalf("expected proxy-server-nameserver when domain host proxy is present")
	}

	sbBody, _, sbReport, err := RenderPlanDetailed(items, "singbox", plan)
	if err != nil || sbReport.IncludedNodes != 4 {
		t.Fatalf("singbox render failed: included=%d err=%v", sbReport.IncludedNodes, err)
	}
	if strings.Contains(string(sbBody), "download_detour") || strings.Contains(string(sbBody), "raw.githubusercontent.com") {
		t.Fatalf("singbox output must not depend on legacy download_detour or GitHub raw")
	}
	var sbDoc map[string]any
	if err := json.Unmarshal(sbBody, &sbDoc); err != nil {
		t.Fatalf("singbox json invalid: %v", err)
	}

	srBody, _, srReport, err := RenderPlanDetailed(items, "shadowrocket", plan)
	if err != nil || srReport.IncludedNodes != 4 {
		t.Fatalf("shadowrocket render failed: included=%d err=%v", srReport.IncludedNodes, err)
	}
	srText := string(srBody)
	for _, want := range []string{
		"[General]", "[Proxy Group]", "[Rule]",
		"policy-path=https://center.example.com/sub/test-token/group/group-1",
		"DOMAIN, center.example.com, " + GroupCenterDirect,
		"DOMAIN-SET, https://center.example.com/sub/test-token/ruleset/" + CNDomainsRuleSetTag + "?format=shadowrocket, DIRECT, update-interval=86400",
		"GEOIP, CN, DIRECT", "FINAL, PROXY",
	} {
		if !strings.Contains(srText, want) {
			t.Fatalf("shadowrocket output missing %q", want)
		}
	}

	g1Body, g1Count, err := GroupBase64Detailed(items, plan, "group-1")
	if err != nil || g1Count != 2 {
		t.Fatalf("group-1 base64 failed: count=%d err=%v", g1Count, err)
	}
	if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(g1Body))); err != nil || len(strings.Split(strings.TrimSpace(string(raw)), "\n")) != 2 {
		t.Fatalf("group-1 decoded base64 invalid: %v", err)
	}

	b64Body, _, b64Report, err := RenderPlanDetailed(items, "base64", plan)
	if err != nil || b64Report.IncludedNodes != 4 {
		t.Fatalf("base64 render failed: included=%d err=%v", b64Report.IncludedNodes, err)
	}

	outDir := strings.TrimSpace(os.Getenv("WEIR_CLIENT_FIXTURE_DIR"))
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir fixture dir: %v", err)
	}
	clashCNBody, _, _, err := RenderCNDomainsRuleSet("clash")
	if err != nil {
		t.Fatalf("render clash CN ruleset: %v", err)
	}
	sbCNBody, _, _, err := RenderCNDomainsRuleSet("singbox")
	if err != nil {
		t.Fatalf("render singbox CN ruleset: %v", err)
	}
	files := map[string][]byte{
		"clash.yaml":                  clashBody,
		"singbox.json":                sbBody,
		"shadowrocket.conf":           srBody,
		"group-1.b64":                 g1Body,
		"base64.txt":                  b64Body,
		CNDomainsRuleSetTag + ".txt":  clashCNBody,
		CNDomainsRuleSetTag + ".json": sbCNBody,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o600); err != nil {
			t.Fatalf("write fixture %s: %v", name, err)
		}
	}
}

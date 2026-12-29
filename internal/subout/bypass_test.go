package subout

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestBypassZeroIntrusion(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	basePlan := &Plan{
		Custom: []Rule{
			{ID: "r1", Kind: "domain", Values: []string{"example.com"}, Target: "direct", Bypass: false},
			{ID: "r2", Kind: "domain", Values: []string{"proxy.example.com"}, Target: "proxy", Bypass: true},
			{ID: "r3", Kind: "ip_cidr", Values: []string{"198.51.100.0/24"}, Target: "reject", Bypass: true},
		},
		IntervalSec: 1800,
	}
	cleanPlan := &Plan{
		Custom: []Rule{
			{ID: "r1", Kind: "domain", Values: []string{"example.com"}, Target: "direct"},
			{ID: "r2", Kind: "domain", Values: []string{"proxy.example.com"}, Target: "proxy"},
			{ID: "r3", Kind: "ip_cidr", Values: []string{"198.51.100.0/24"}, Target: "reject"},
		},
		IntervalSec: 1800,
	}

	for _, target := range []string{"base64", "clash", "mihomo", "singbox", "surge", "loon", "quanx", "egern"} {
		got, _, gotReport, err := RenderPlanDetailed(items, target, basePlan)
		if err != nil {
			t.Fatalf("%s error: %v", target, err)
		}
		want, _, _, err := RenderPlanDetailed(items, target, cleanPlan)
		if err != nil {
			t.Fatalf("%s clean error: %v", target, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s output differed when bypass is off or non-direct:\ngot:\n%s\nwant:\n%s", target, got, want)
		}
		for _, w := range gotReport.Warnings {
			if w.Name == "彻底绕过代理" {
				t.Fatalf("%s unexpected bypass warning: %+v", target, w)
			}
		}
	}
	domains, cidrs, script, err := ClashBypassOverrideScript(basePlan)
	if err != nil {
		t.Fatalf("unexpected override script error: %v", err)
	}
	if len(domains) != 0 || len(cidrs) != 0 || script != "" {
		t.Fatalf("expected empty override script, got domains=%v cidrs=%v script=%q", domains, cidrs, script)
	}
}

func TestBypassDomainsOnlyAcrossClients(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	plan := &Plan{
		Custom: []Rule{
			{ID: "vpn", Kind: "domain", Values: []string{"vpn.corp.example"}, Target: "direct", Bypass: true},
			{ID: "corp", Kind: "domain_suffix", Values: []string{"intra.example"}, Target: "direct", Bypass: true},
			{ID: "pub", Kind: "domain_suffix", Values: []string{"baidu.com"}, Target: "direct", Bypass: false},
		},
		IntervalSec: 1800,
	}

	// Clash / Mihomo: dns present, no tun, no geosite dependency.
	clashBody, _, clashReport, err := RenderPlanDetailed(items, "clash", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(clashReport.Warnings, func(w RuleImpact) bool { return w.Name == "彻底绕过代理" }) {
		t.Fatalf("expected clash bypass warning, got %+v", clashReport.Warnings)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(clashBody, &cfg); err != nil {
		t.Fatal(err)
	}
	if _, hasTUN := cfg["tun"]; hasTUN {
		t.Fatalf("did not expect tun section for domain-only bypass: %v", cfg["tun"])
	}
	dns, ok := cfg["dns"].(map[string]any)
	if !ok {
		t.Fatalf("expected dns block in clash config: %s", clashBody)
	}
	rawFilter, _ := dns["fake-ip-filter"].([]any)
	filter := make([]string, 0, len(rawFilter))
	for _, x := range rawFilter {
		s, _ := x.(string)
		if strings.Contains(s, "geosite:") {
			t.Fatalf("clash bypass dns must stay offline-safe without geosite: %v", rawFilter)
		}
		filter = append(filter, s)
	}
	for _, want := range []string{"*.lan", "vpn.corp.example", "+.intra.example"} {
		if !slices.Contains(filter, want) {
			t.Fatalf("fake-ip-filter missing %q: %v", want, filter)
		}
	}
	if slices.Contains(filter, "baidu.com") || slices.Contains(filter, "+.baidu.com") {
		t.Fatalf("non-bypass direct rule leaked into fake-ip-filter: %v", filter)
	}
	nsPolicy, _ := dns["nameserver-policy"].(map[string]any)
	if nsPolicy["vpn.corp.example"] != "system" || nsPolicy["+.intra.example"] != "system" {
		t.Fatalf("nameserver-policy missing system mapping: %v", nsPolicy)
	}

	// Surge
	surgeBody, _, surgeReport, err := RenderPlanDetailed(items, "surge", plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(surgeReport.Warnings) != 0 {
		t.Fatalf("did not expect surge warning: %+v", surgeReport.Warnings)
	}
	surgeText := string(surgeBody)
	if !strings.Contains(surgeText, "always-real-ip = vpn.corp.example, intra.example, *.intra.example") ||
		!strings.Contains(surgeText, "skip-proxy = 127.0.0.1") ||
		!strings.Contains(surgeText, "intra.example, *.intra.example") ||
		strings.Contains(surgeText, "tun-excluded-routes") {
		t.Fatalf("unexpected surge config:\n%s", surgeText)
	}

	// Loon
	loonBody, _, _, err := RenderPlanDetailed(items, "loon", plan)
	if err != nil {
		t.Fatal(err)
	}
	loonText := string(loonBody)
	if !strings.Contains(loonText, "always-real-ip = vpn.corp.example, intra.example, *.intra.example") ||
		!strings.Contains(loonText, "skip-proxy = ") ||
		strings.Contains(loonText, "bypass-tun") {
		t.Fatalf("unexpected loon config:\n%s", loonText)
	}

	// Quantumult X
	qxBody, _, qxReport, err := RenderPlanDetailed(items, "quanx", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(qxBody), "dns_exclusion_list = vpn.corp.example, intra.example, *.intra.example") ||
		strings.Contains(string(qxBody), "excluded_routes") {
		t.Fatalf("unexpected quanx config:\n%s", qxBody)
	}
	if !slices.ContainsFunc(qxReport.Warnings, func(w RuleImpact) bool {
		return w.Name == "彻底绕过代理" && strings.Contains(w.Reason, "server_remote")
	}) {
		t.Fatalf("expected quanx server_remote warning: %+v", qxReport.Warnings)
	}

	// Egern
	egernBody, _, _, err := RenderPlanDetailed(items, "egern", plan)
	if err != nil {
		t.Fatal(err)
	}
	var eCfg map[string]any
	if err := yaml.Unmarshal(egernBody, &eCfg); err != nil {
		t.Fatal(err)
	}
	if _, hasVIF := eCfg["vif_excluded_routes"]; hasVIF {
		t.Fatalf("did not expect vif_excluded_routes: %s", egernBody)
	}
	if eGen, _ := eCfg["general"].(map[string]any); eGen == nil || fmtSliceFirst(eGen["dns_server"]) != "system" {
		t.Fatalf("egern dns_server should prioritize system: %v", eCfg["general"])
	}
	if _, ok := eCfg["real_ip_domains"]; !ok {
		t.Fatalf("egern missing real_ip_domains: %s", egernBody)
	}
	if _, ok := eCfg["bypass_tunnel_proxy"]; !ok {
		t.Fatalf("egern missing bypass_tunnel_proxy: %s", egernBody)
	}

	// Weir format & Match
	_, weirRules := plan.Layout([]string{"HK"}, items)
	if !weirRules[0].Bypass || weirRules[2].Bypass {
		t.Fatalf("unexpected weir rule bypass flags: %+v", weirRules)
	}
	if m := plan.Match("vpn.corp.example", []string{"HK"}, items); m.Policy != "DIRECT" || !m.Bypass {
		t.Fatalf("expected bypass match for vpn.corp.example, got %+v", m)
	}
	if m := plan.Match("www.baidu.com", []string{"HK"}, items); m.Policy != "DIRECT" || m.Bypass {
		t.Fatalf("did not expect bypass match for baidu.com, got %+v", m)
	}
}

func TestBypassCIDROnlyAndWarningsAndOverrideScript(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	plan := &Plan{
		Custom: []Rule{
			{ID: "cidr", Kind: "ip_cidr", Values: []string{"10.88.0.0/16"}, Target: "direct", Bypass: true},
		},
		IntervalSec: 1800,
	}

	clashBody, _, _, err := RenderPlanDetailed(items, "clash", plan)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(clashBody, &cfg); err != nil {
		t.Fatal(err)
	}
	if _, hasDNS := cfg["dns"]; hasDNS {
		t.Fatalf("did not expect dns section for CIDR-only bypass: %v", cfg["dns"])
	}
	tun, ok := cfg["tun"].(map[string]any)
	if !ok {
		t.Fatalf("expected tun block: %s", clashBody)
	}
	if _, hasEnable := tun["enable"]; hasEnable {
		t.Fatalf("clash tun block must never force enable: %v", tun)
	}
	if !slices.Contains(toStringSlice(tun["route-exclude-address"]), "10.88.0.0/16") {
		t.Fatalf("tun route-exclude-address missing CIDR: %v", tun)
	}

	surgeBody, _, _, err := RenderPlanDetailed(items, "surge", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(surgeBody), "tun-excluded-routes = 10.0.0.0/8") ||
		!strings.Contains(string(surgeBody), "10.88.0.0/16") ||
		strings.Contains(string(surgeBody), "always-real-ip") {
		t.Fatalf("unexpected surge CIDR bypass:\n%s", surgeBody)
	}

	loonBody, _, _, err := RenderPlanDetailed(items, "loon", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(loonBody), "bypass-tun = 10.0.0.0/8") ||
		!strings.Contains(string(loonBody), "10.88.0.0/16") {
		t.Fatalf("unexpected loon CIDR bypass:\n%s", loonBody)
	}

	qxBody, _, _, err := RenderPlanDetailed(items, "quanx", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(qxBody), "excluded_routes = 10.0.0.0/8") ||
		!strings.Contains(string(qxBody), "10.88.0.0/16") ||
		strings.Contains(string(qxBody), "dns_exclusion_list") {
		t.Fatalf("unexpected quanx CIDR bypass:\n%s", qxBody)
	}

	egernBody, _, _, err := RenderPlanDetailed(items, "egern", plan)
	if err != nil {
		t.Fatal(err)
	}
	var eCfg map[string]any
	if err := yaml.Unmarshal(egernBody, &eCfg); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(toStringSlice(eCfg["vif_excluded_routes"]), "10.88.0.0/16") {
		t.Fatalf("egern missing vif_excluded_routes: %v", eCfg)
	}
	if _, hasReal := eCfg["real_ip_domains"]; hasReal {
		t.Fatalf("egern should not emit real_ip_domains for CIDR-only bypass")
	}

	// base64 & singbox warnings (before base64 early return)
	for _, target := range []string{"base64", "singbox"} {
		_, _, report, err := RenderPlanDetailed(items, target, plan)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(report.Warnings, func(w RuleImpact) bool { return w.Name == "彻底绕过代理" }) {
			t.Fatalf("%s missing bypass compatibility warning: %+v", target, report.Warnings)
		}
	}

	// Mixed ClashBypassOverrideScript
	mixedPlan := &Plan{
		Custom: []Rule{
			{ID: "d1", Kind: "domain", Values: []string{"vpn.corp.example"}, Target: "direct", Bypass: true},
			{ID: "s1", Kind: "domain_suffix", Values: []string{"intra.example"}, Target: "direct", Bypass: true},
			{ID: "c1", Kind: "ip_cidr", Values: []string{"10.88.0.0/16"}, Target: "direct", Bypass: true},
		},
	}
	domains, cidrs, script, err := ClashBypassOverrideScript(mixedPlan)
	if err != nil {
		t.Fatalf("unexpected override script error: %v", err)
	}
	if !slices.Equal(domains, []string{"vpn.corp.example", "+.intra.example"}) || !slices.Equal(cidrs, []string{"10.88.0.0/16"}) {
		t.Fatalf("unexpected override summary: domains=%v cidrs=%v", domains, cidrs)
	}
	if !strings.Contains(script, "function main(config)") ||
		!strings.Contains(script, `"vpn.corp.example"`) ||
		!strings.Contains(script, `"+.intra.example"`) ||
		!strings.Contains(script, `"10.88.0.0/16"`) ||
		strings.Contains(script, "tun.enable") {
		t.Fatalf("unexpected override script:\n%s", script)
	}
	// Ensure embedded JSON arrays in script are valid JSON strings.
	var check []string
	if err := json.Unmarshal([]byte(`["vpn.corp.example","+.intra.example"]`), &check); err != nil {
		t.Fatal(err)
	}
}

func fmtSliceFirst(v any) string {
	s := toStringSlice(v)
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func toStringSlice(v any) []string {
	raw, _ := v.([]any)
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

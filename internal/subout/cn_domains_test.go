package subout

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCNDomainsDatasetAndFormats(t *testing.T) {
	if n := CNDomainsCount(); n < 100000 {
		t.Fatalf("unexpected CN domain count: %d", n)
	}
	for _, host := range []string{"cloud.tencent.com", "console.cloud.tencent.com", "netease.com", "fp.ps.netease.com", "byteimg.com", "example.cn"} {
		if _, ok := MatchCNDomain(host); !ok {
			t.Fatalf("expected %q to match embedded CN domain list", host)
		}
	}
	for _, host := range []string{"google.com", "github.com", "openai.com", "notcn.example"} {
		if suffix, ok := MatchCNDomain(host); ok {
			t.Fatalf("expected %q NOT to match CN domain list, matched %q", host, suffix)
		}
	}
	for _, format := range []string{"clash", "singbox", "surge", "loon", "shadowrocket", "quanx", "egern"} {
		body, ct, etag, err := RenderCNDomainsRuleSet(format)
		if err != nil || len(body) == 0 || ct == "" || etag == "" {
			t.Fatalf("format %s failed: len=%d ct=%q etag=%q err=%v", format, len(body), ct, etag, err)
		}
		// Deterministic cached ETag.
		_, _, etag2, err := RenderCNDomainsRuleSet(format)
		if err != nil || etag2 != etag {
			t.Fatalf("format %s ETag not deterministic: %q vs %q (%v)", format, etag, etag2, err)
		}
	}
	if _, _, _, err := RenderCNDomainsRuleSet("unknown"); err == nil {
		t.Fatal("expected error for unknown ruleset format")
	}
}

func TestCNRuleSetAndDNSAcrossAllTargets(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	plan := &Plan{
		ProtectedHosts: []ProtectedHost{
			{Host: "center.example", Source: "center_origin"},
		},
		Rules: []Rule{
			{Kind: "rule_set", Values: []string{CNDomainsRuleSetTag}, Target: "direct", Label: "国内网站"},
			{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
		},
		RuleSetURL: func(key, format string) string {
			return "https://center.example/sub/tok/ruleset/" + key + "?format=" + format
		},
		IntervalSec: 1800,
	}

	// Clash / mihomo
	clashBody, _, clashReport, err := RenderPlanDetailed(items, "clash", plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(clashReport.Warnings) != 0 {
		t.Fatalf("unexpected clash warnings: %+v", clashReport.Warnings)
	}
	var cCfg map[string]any
	if err := yaml.Unmarshal(clashBody, &cCfg); err != nil {
		t.Fatal(err)
	}
	rp, _ := cCfg["rule-providers"].(map[string]any)
	cnRP, _ := rp[CNDomainsRuleSetTag].(map[string]any)
	if cnRP == nil || cnRP["behavior"] != "domain" || cnRP["format"] != "text" || cnRP["path"] != "./ruleset/"+CNDomainsRuleSetTag+".txt" {
		t.Fatalf("unexpected clash rule-providers: %+v", cCfg["rule-providers"])
	}
	cDNS, _ := cCfg["dns"].(map[string]any)
	if cDNS["respect-rules"] != true {
		t.Fatalf("expected respect-rules=true when geoip rule present, got %+v", cDNS["respect-rules"])
	}
	cPolicy, _ := cDNS["nameserver-policy"].(map[string]any)
	if cPolicy["rule-set:"+CNDomainsRuleSetTag] == nil {
		t.Fatalf("expected nameserver-policy entry for rule-set:%s, got %+v", CNDomainsRuleSetTag, cPolicy)
	}

	// sing-box
	sbBody, _, _, err := RenderPlanDetailed(items, "singbox", plan)
	if err != nil {
		t.Fatal(err)
	}
	var sbCfg map[string]any
	if err := json.Unmarshal(sbBody, &sbCfg); err != nil {
		t.Fatal(err)
	}
	route, _ := sbCfg["route"].(map[string]any)
	ruleSets, _ := route["rule_set"].([]any)
	var hasInlineGeoIP, hasRemoteCN bool
	for _, raw := range ruleSets {
		m := raw.(map[string]any)
		if m["tag"] == GeoIPCNRuleSetTag && m["type"] == "inline" {
			hasInlineGeoIP = true
		}
		if m["tag"] == CNDomainsRuleSetTag && m["type"] == "remote" && m["format"] == "source" {
			hasRemoteCN = true
		}
	}
	if !hasInlineGeoIP || !hasRemoteCN {
		t.Fatalf("sing-box rule_set missing inline geoip-cn (%v) or remote %s (%v)", hasInlineGeoIP, CNDomainsRuleSetTag, hasRemoteCN)
	}

	// Surge / Loon / Shadowrocket / QuanX / Egern
	surgeBody, _, _, err := RenderPlanDetailed(items, "surge", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(surgeBody), "encrypted-dns-server = https://223.5.5.5/dns-query") ||
		!strings.Contains(string(surgeBody), "DOMAIN, center.example, "+GroupCenterDirect) ||
		!strings.Contains(string(surgeBody), "DOMAIN-SET, https://center.example/sub/tok/ruleset/"+CNDomainsRuleSetTag+"?format=surge, DIRECT, update-interval=86400") {
		t.Fatalf("unexpected surge config:\n%s", surgeBody)
	}

	loonBody, _, _, err := RenderPlanDetailed(items, "loon", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(loonBody), "doh-server = https://223.5.5.5/dns-query") ||
		!strings.Contains(string(loonBody), "DOMAIN, center.example, "+GroupCenterDirect) ||
		!strings.Contains(string(loonBody), "[Remote Rule]") {
		t.Fatalf("unexpected loon config:\n%s", loonBody)
	}

	srBody, _, _, err := RenderPlanDetailed(items, "shadowrocket", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(srBody), "dns-server = 223.5.5.5, 119.29.29.29") ||
		!strings.Contains(string(srBody), "fallback-dns-server = system") ||
		!strings.Contains(string(srBody), "DOMAIN, center.example, "+GroupCenterDirect) ||
		!strings.Contains(string(srBody), "DOMAIN-SET, https://center.example/sub/tok/ruleset/"+CNDomainsRuleSetTag+"?format=shadowrocket, DIRECT, update-interval=86400") {
		t.Fatalf("unexpected shadowrocket config:\n%s", srBody)
	}

	qxBody, _, _, err := RenderPlanDetailed(items, "quanx", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(qxBody), "[dns]") ||
		!strings.Contains(string(qxBody), "doh-server = https://223.5.5.5/dns-query") ||
		!strings.Contains(string(qxBody), "[filter_remote]") {
		t.Fatalf("unexpected quanx config:\n%s", qxBody)
	}

	egernBody, _, _, err := RenderPlanDetailed(items, "egern", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(egernBody), "rule_set:") ||
		strings.Contains(string(egernBody), "1.1.1.1") {
		t.Fatalf("unexpected egern config:\n%s", egernBody)
	}

	// Missing RuleSetURL warns and keeps geoip:cn fallback without dangling RULE-SET reference.
	noURLPlan := *plan
	noURLPlan.RuleSetURL = nil
	body, _, rep, err := RenderPlanDetailed(items, "clash", &noURLPlan)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "RULE-SET,") || strings.Contains(string(body), "rule-set:") {
		t.Fatalf("clash must not emit dangling rule-set without URL:\n%s", body)
	}
	if !slices.ContainsFunc(rep.Warnings, func(w RuleImpact) bool { return w.Name == "国内网站规则集" }) {
		t.Fatalf("expected ruleset fallback warning, got %+v", rep.Warnings)
	}

	// base64 emits compatibility warning.
	_, _, b64Rep, err := RenderPlanDetailed(items, "base64", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(b64Rep.Warnings, func(w RuleImpact) bool { return w.Name == "国内网站规则集" }) {
		t.Fatalf("expected base64 ruleset warning, got %+v", b64Rep.Warnings)
	}
}

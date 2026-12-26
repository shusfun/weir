package subout

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCNRoutingRepro(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}

	// (a) + (b): No bypass domains, only a GEOIP,CN rule.
	// Clash subscription must still emit full CN-first DNS with fallback + fallback-filter geoip CN.
	t.Run("clash_cn_first_dns_without_bypass", func(t *testing.T) {
		plan := &Plan{
			Rules: []Rule{
				{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
			},
			IntervalSec: 1800,
		}
		body, _, err := RenderPlan(items, "clash", plan)
		if err != nil {
			t.Fatalf("RenderPlan(clash) error: %v", err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatalf("yaml.Unmarshal error: %v", err)
		}
		dns, ok := cfg["dns"].(map[string]any)
		if !ok || dns == nil {
			t.Fatalf("expected full dns block when geoip rule is present without bypass domains, got:\n%s", body)
		}
		ns := toStringSlice(dns["nameserver"])
		if len(ns) == 0 {
			t.Fatalf("expected non-empty domestic nameserver, got: %+v", dns)
		}
		for _, server := range ns {
			if strings.Contains(server, "1.1.1.1") || strings.Contains(server, "8.8.8.8") || strings.Contains(server, "dns.google") || strings.Contains(server, "cloudflare-dns") {
				t.Fatalf("clash nameserver must not contain overseas DoH %q: %v", server, ns)
			}
		}
		fb := toStringSlice(dns["fallback"])
		if len(fb) == 0 {
			t.Fatalf("expected non-empty fallback DNS servers, got: %+v", dns)
		}
		ff, ok := dns["fallback-filter"].(map[string]any)
		if !ok || ff["geoip"] != true || ff["geoip-code"] != "CN" {
			t.Fatalf("expected fallback-filter geoip=true geoip-code=CN, got: %+v", dns["fallback-filter"])
		}
		if len(toStringSlice(ff["ipcidr"])) == 0 {
			t.Fatalf("expected fallback-filter.ipcidr to include 240.0.0.0/4, got: %+v", ff)
		}
	})

	// (a) with bypass domain: nameserver must still be domestic-first (no 1.1.1.1/8.8.8.8 in nameserver).
	t.Run("clash_cn_first_dns_with_bypass", func(t *testing.T) {
		plan := &Plan{
			Custom: []Rule{
				{ID: "vpn", Kind: "domain", Values: []string{"vpn.example.cn"}, Target: "direct", Bypass: true},
			},
			Rules: []Rule{
				{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
			},
			IntervalSec: 1800,
		}
		body, _, err := RenderPlan(items, "clash", plan)
		if err != nil {
			t.Fatalf("RenderPlan(clash) error: %v", err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatalf("yaml.Unmarshal error: %v", err)
		}
		dns, _ := cfg["dns"].(map[string]any)
		ns := toStringSlice(dns["nameserver"])
		for _, server := range ns {
			if strings.Contains(server, "1.1.1.1") || strings.Contains(server, "8.8.8.8") {
				t.Fatalf("clash bypass nameserver must not contain overseas DoH %q: %v", server, ns)
			}
		}
		if len(toStringSlice(dns["fallback"])) == 0 {
			t.Fatalf("expected fallback DNS servers alongside domestic nameserver: %+v", dns)
		}
	})

	// (c) Key domestic domains missing from old hardcoded 24 suffixes must match the CN ruleset as DIRECT.
	t.Run("cn_domains_match_direct", func(t *testing.T) {
		plan := &Plan{
			Rules: []Rule{
				{Kind: "rule_set", Values: []string{"weir-cn-domains"}, Target: "direct", Label: "国内网站"},
				{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
			},
		}
		for _, host := range []string{"cloud.tencent.com", "console.cloud.tencent.com", "netease.com", "fp.ps.netease.com", "byteimg.com", "lf3-cdn-tos.byteimg.com", "qcloud.com", "tencent-cloud.com"} {
			m := plan.Match(host, []string{"HK"}, items)
			if m.Policy != "DIRECT" {
				t.Errorf("Match(%q) policy=%q (label=%q kind=%q value=%q), want DIRECT", host, m.Policy, m.Label, m.Kind, m.Value)
			}
		}
	})

	// (d) Egern & sing-box must not mix overseas DNS alongside domestic DNS for CN GeoIP evaluation.
	t.Run("egern_no_mixed_overseas_dns", func(t *testing.T) {
		plan := &Plan{
			Rules: []Rule{
				{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
			},
			IntervalSec: 1800,
		}
		body, _, err := RenderPlan(items, "egern", plan)
		if err != nil {
			t.Fatalf("RenderPlan(egern) error: %v", err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatalf("yaml.Unmarshal error: %v", err)
		}
		gen, _ := cfg["general"].(map[string]any)
		servers := toStringSlice(gen["dns_server"])
		for _, s := range servers {
			if s == "1.1.1.1" || s == "8.8.8.8" {
				t.Fatalf("egern dns_server must not mix overseas DNS %q with domestic DNS: %v", s, servers)
			}
		}
	})

	t.Run("egern_bypass_no_mixed_overseas_dns", func(t *testing.T) {
		plan := &Plan{
			Custom: []Rule{
				{ID: "vpn", Kind: "domain", Values: []string{"vpn.example.cn"}, Target: "direct", Bypass: true},
			},
			Rules: []Rule{
				{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
			},
			IntervalSec: 1800,
		}
		body, _, err := RenderPlan(items, "egern", plan)
		if err != nil {
			t.Fatalf("RenderPlan(egern) error: %v", err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatalf("yaml.Unmarshal error: %v", err)
		}
		gen, _ := cfg["general"].(map[string]any)
		servers := toStringSlice(gen["dns_server"])
		for _, s := range servers {
			if s == "1.1.1.1" || s == "8.8.8.8" {
				t.Fatalf("egern bypass dns_server must not mix overseas DNS %q with domestic DNS: %v", s, servers)
			}
		}
	})

	t.Run("singbox_emits_cn_first_dns", func(t *testing.T) {
		plan := &Plan{
			Rules: []Rule{
				{Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
			},
			IntervalSec: 1800,
		}
		body, _, err := RenderPlan(items, "singbox", plan)
		if err != nil {
			t.Fatalf("RenderPlan(singbox) error: %v", err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(body, &cfg); err != nil {
			t.Fatalf("json.Unmarshal error: %v", err)
		}
		dns, ok := cfg["dns"].(map[string]any)
		if !ok || dns == nil {
			t.Fatalf("expected sing-box dns block when geoip rule is present, got:\n%s", body)
		}
		finalTag, _ := dns["final"].(string)
		if !strings.Contains(finalTag, "cn") && !strings.Contains(finalTag, "local") && !strings.Contains(finalTag, "domestic") {
			t.Fatalf("expected sing-box dns.final to use domestic DNS tag, got %q (%+v)", finalTag, dns)
		}
	})
}

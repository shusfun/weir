package subout

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/subrender"
	"gopkg.in/yaml.v3"
)

func TestCNRuleSetFormatAndDirectDownloadRepro(t *testing.T) {
	t.Run("normalize_splits_client_formats", func(t *testing.T) {
		cases := map[string]string{
			"clash":        "clash",
			"mihomo":       "clash",
			"singbox":      "singbox",
			"sing-box":     "singbox",
			"surge":        "surge",
			"domain-set":   "surge",
			"shadowrocket": "shadowrocket",
			"loon":         "loon",
			"quanx":        "quanx",
			"egern":        "egern",
			"list":         "",
		}
		for in, want := range cases {
			if got := NormalizeRuleSetFormat(in); got != want {
				t.Errorf("NormalizeRuleSetFormat(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("domain_set_payload_syntax_per_client", func(t *testing.T) {
		for _, format := range []string{"surge", "shadowrocket"} {
			body, _, _, err := RenderCNDomainsRuleSet(format)
			if err != nil {
				t.Fatalf("RenderCNDomainsRuleSet(%q) error: %v", format, err)
			}
			text := string(body)
			if !strings.Contains(text, ".tencent.com\n") || strings.Contains(text, "DOMAIN-SUFFIX,") {
				t.Fatalf("format %q expected DOMAIN-SET leading-dot syntax, got sample: %q", format, text[:min(len(text), 120)])
			}
		}
		loonBody, _, _, err := RenderCNDomainsRuleSet("loon")
		if err != nil {
			t.Fatalf("RenderCNDomainsRuleSet(loon) error: %v", err)
		}
		if !strings.Contains(string(loonBody), "DOMAIN-SUFFIX,tencent.com\n") {
			t.Fatalf("loon format expected DOMAIN-SUFFIX rule lines")
		}
	})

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

	t.Run("mihomo_rule_provider_explicit_direct", func(t *testing.T) {
		body, _, _, err := RenderPlanDetailed(items, "clash", plan)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		rp := cfg["rule-providers"].(map[string]any)
		cn := rp[CNDomainsRuleSetTag].(map[string]any)
		if cn["proxy"] != GroupCenterDirect {
			t.Fatalf("expected mihomo rule-providers.%s.proxy=%q, got %+v", CNDomainsRuleSetTag, GroupCenterDirect, cn)
		}
	})

	t.Run("singbox_http_client_direct_and_cache_file", func(t *testing.T) {
		body, _, _, err := RenderPlanDetailed(items, "singbox", plan)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "download_detour") {
			t.Fatalf("sing-box output must not contain deprecated download_detour:\n%s", body)
		}
		var cfg map[string]any
		if err := json.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		clients, _ := cfg["http_clients"].([]any)
		var directTag string
		for _, raw := range clients {
			m, _ := raw.(map[string]any)
			if m["tag"] == subrender.RuleSetHTTPClientTag {
				if _, hasDetour := m["detour"]; hasDetour {
					t.Fatalf("sing-box http_clients entry %q must omit detour, got %+v", subrender.RuleSetHTTPClientTag, m)
				}
				directTag, _ = m["tag"].(string)
			}
		}
		if directTag == "" {
			t.Fatalf("expected sing-box top-level http_clients entry with tag=%q and no detour, got %+v", subrender.RuleSetHTTPClientTag, cfg["http_clients"])
		}
		route, _ := cfg["route"].(map[string]any)
		sets, _ := route["rule_set"].([]any)
		foundRemote := false
		for _, raw := range sets {
			m, _ := raw.(map[string]any)
			if m["tag"] == CNDomainsRuleSetTag {
				foundRemote = true
				if m["http_client"] != directTag {
					t.Fatalf("expected remote rule_set %s to set http_client=%q, got %+v", CNDomainsRuleSetTag, directTag, m)
				}
			}
		}
		if !foundRemote {
			t.Fatalf("missing remote rule_set %s in sing-box config", CNDomainsRuleSetTag)
		}
		exp, _ := cfg["experimental"].(map[string]any)
		cacheFile, _ := exp["cache_file"].(map[string]any)
		if cacheFile == nil || cacheFile["enabled"] != true {
			t.Fatalf("expected experimental.cache_file.enabled=true for remote rule_set persistence, got %+v", cfg["experimental"])
		}
	})

	t.Run("surge_and_shadowrocket_use_domain_set_and_direct_host", func(t *testing.T) {
		for _, target := range []string{"surge", "shadowrocket"} {
			body, _, _, err := RenderPlanDetailed(items, target, plan)
			if err != nil {
				t.Fatal(err)
			}
			text := string(body)
			wantLine := "DOMAIN-SET, https://center.example/sub/tok/ruleset/" + CNDomainsRuleSetTag + "?format=" + target + ", DIRECT, update-interval=86400"
			if !strings.Contains(text, wantLine) {
				t.Fatalf("%s missing %q:\n%s", target, wantLine, text)
			}
			hostIdx := strings.Index(text, "DOMAIN, center.example, "+GroupCenterDirect+"\n")
			setIdx := strings.Index(text, wantLine)
			if hostIdx < 0 || hostIdx > setIdx {
				t.Fatalf("%s must emit DOMAIN, center.example, %s before DOMAIN-SET:\n%s", target, GroupCenterDirect, text)
			}
		}
	})

	t.Run("loon_quanx_egern_direct_host_and_egern_schema", func(t *testing.T) {
		loonBody, _, _, err := RenderPlanDetailed(items, "loon", plan)
		if err != nil {
			t.Fatal(err)
		}
		loonText := string(loonBody)
		if !strings.Contains(loonText, "DOMAIN, center.example, "+GroupCenterDirect+"\n") ||
			!strings.Contains(loonText, "https://center.example/sub/tok/ruleset/"+CNDomainsRuleSetTag+"?format=loon, policy=DIRECT, tag="+CNDomainsRuleSetTag+", enabled=true") {
			t.Fatalf("unexpected loon output:\n%s", loonText)
		}

		qxBody, _, _, err := RenderPlanDetailed(items, "quanx", plan)
		if err != nil {
			t.Fatal(err)
		}
		qxText := string(qxBody)
		if !strings.Contains(qxText, "host, center.example, "+GroupCenterDirect+"\n") ||
			!strings.Contains(qxText, "?format=quanx, tag="+CNDomainsRuleSetTag+", force-policy=direct, update-interval=86400, enabled=true") {
			t.Fatalf("unexpected quanx output:\n%s", qxText)
		}

		egBody, _, _, err := RenderPlanDetailed(items, "egern", plan)
		if err != nil {
			t.Fatal(err)
		}
		var egCfg map[string]any
		if err := yaml.Unmarshal(egBody, &egCfg); err != nil {
			t.Fatal(err)
		}
		rules, _ := egCfg["rules"].([]any)
		hostIdx, rsIdx := -1, -1
		for i, raw := range rules {
			m, _ := raw.(map[string]any)
			if dom, ok := m["domain"].(map[string]any); ok && dom["match"] == "center.example" && dom["policy"] == GroupCenterDirect {
				hostIdx = i
			}
			if rs, ok := m["rule_set"].(map[string]any); ok && strings.Contains(rs["match"].(string), CNDomainsRuleSetTag) {
				rsIdx = i
				if rs["update_interval"] != 86400 {
					t.Fatalf("egern rule_set.update_interval must be inside rule_set map, got %+v", m)
				}
				if _, outer := m["update_interval"]; outer {
					t.Fatalf("egern update_interval must not sit outside rule_set map: %+v", m)
				}
			}
		}
		if hostIdx < 0 || rsIdx < 0 || hostIdx > rsIdx {
			t.Fatalf("egern must emit %s center.example domain rule before rule_set (hostIdx=%d rsIdx=%d):\n%s", GroupCenterDirect, hostIdx, rsIdx, egBody)
		}
	})

	t.Run("singbox_min_version_warning", func(t *testing.T) {
		oldPlan := *plan
		oldPlan.ClientUA = "sing-box/1.13.9"
		_, _, repOld, err := RenderPlanDetailed(items, "singbox", &oldPlan)
		if err != nil {
			t.Fatal(err)
		}
		foundWarn := false
		for _, w := range repOld.Warnings {
			if strings.Contains(w.Reason, "1.14.0") {
				foundWarn = true
			}
		}
		if !foundWarn {
			t.Fatalf("expected sing-box 1.13.9 warning mentioning 1.14.0, got %+v", repOld.Warnings)
		}

		newPlan := *plan
		newPlan.ClientUA = "sing-box/1.14.11"
		_, _, repNew, err := RenderPlanDetailed(items, "singbox", &newPlan)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range repNew.Warnings {
			if strings.Contains(w.Reason, "1.14.0") {
				t.Fatalf("unexpected version warning for sing-box/1.14.11: %+v", repNew.Warnings)
			}
		}
	})
}

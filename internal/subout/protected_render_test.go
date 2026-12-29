package subout

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/internal/subrender"
)

func protectedTestFixture() ([]Item, *Plan) {
	items := []Item{
		{
			Link:   "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK",
			Ref:    "node:1",
			Auto:   true,
			Direct: true,
		},
	}
	plan := &Plan{
		ProtectedHosts: []ProtectedHost{
			{Host: "weir.example.net", Source: "center_origin"},
		},
		Custom: []Rule{
			{ID: "c-center", Kind: "domain", Values: []string{"weir.example.net"}, Target: "direct", Bypass: true, Label: "中心直连"},
			{ID: "c-multi", Kind: "domain", Values: []string{"WEIR.EXAMPLE.NET.", "keep.example.com"}, Target: "direct", Bypass: false, Label: "多值混合"},
			{ID: "c-suffix", Kind: "domain_suffix", Values: []string{"example.net"}, Target: "direct", Bypass: true, Label: "父域后缀"},
			{ID: "c-sibling", Kind: "domain", Values: []string{"quick.example.net"}, Target: "direct", Bypass: true, Label: "兄弟域名"},
			{ID: "c-proxy", Kind: "domain", Values: []string{"weir.example.net"}, Target: "proxy", Bypass: false, Label: "非直连不忽略"},
		},
		Rules: []Rule{
			{ID: "r-cn-domains", Kind: "rule_set", Values: []string{CNDomainsRuleSetTag}, Target: "direct", Label: "国内网站"},
			{ID: "r-cn", Kind: "geoip", Values: []string{"cn"}, Target: "direct", Label: "国内网站"},
		},
		GroupURL: func(key string) string {
			return "https://weir.example.net/sub/x/group/" + key
		},
		RuleSetURL: func(key, format string) string {
			return "https://weir.example.net/sub/x/ruleset/" + key + "?format=" + format
		},
		IntervalSec: 1234,
	}
	return items, plan
}

func cloneCustomRules(rules []Rule) []Rule {
	out := make([]Rule, len(rules))
	for i, r := range rules {
		r.Values = slices.Clone(r.Values)
		out[i] = r
	}
	return out
}

func sectionLines(text, section string) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	in := false
	var out []string
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			if in {
				break
			}
			in = trim == section
			continue
		}
		if in && trim != "" {
			out = append(out, trim)
		}
	}
	return out
}

func assertNoExactProtectedHost(t *testing.T, label string, values []string, host string) {
	t.Helper()
	low := strings.ToLower(host)
	for _, v := range values {
		if strings.EqualFold(strings.TrimSpace(v), low) {
			t.Fatalf("%s unexpectedly contains exact protected host %q in %v", label, host, values)
		}
	}
}

func TestProtectedHostRenderAllFormats(t *testing.T) {
	const (
		centerGroup   = "中心直达"
		protectedHost = "weir.example.net"
		probeURL      = "https://weir.example.net/healthz"
	)

	targets := []string{"clash", "singbox", "shadowrocket", "surge", "loon", "quanx", "egern"}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			items, plan := protectedTestFixture()
			beforeCustom := cloneCustomRules(plan.Custom)
			beforeRules := cloneCustomRules(plan.Rules)

			body, _, report, err := RenderPlanDetailed(items, target, plan)
			if err != nil {
				t.Fatalf("RenderPlanDetailed(%s) failed: %v", target, err)
			}

			// Plan must not be mutated in place.
			if !reflect.DeepEqual(plan.Custom, beforeCustom) {
				t.Fatalf("%s mutated plan.Custom: got %+v want %+v", target, plan.Custom, beforeCustom)
			}
			if !reflect.DeepEqual(plan.Rules, beforeRules) {
				t.Fatalf("%s mutated plan.Rules: got %+v want %+v", target, plan.Rules, beforeRules)
			}

			// Warning for dropped exact direct / bypass entries; non-direct proxy entry must not warn.
			ignoreCount := 0
			hasSingboxFallbackWarn := false
			for _, w := range report.Warnings {
				if strings.Contains(w.Reason, "已忽略该直连条目") {
					if w.ID == "c-proxy" {
						t.Fatalf("%s must not warn/ignore non-direct proxy rule: %+v", target, w)
					}
					ignoreCount++
				}
				if target == "singbox" && strings.Contains(w.Reason, "sing-box 不支持 fallback") && strings.Contains(w.Reason, centerGroup) {
					hasSingboxFallbackWarn = true
				}
			}
			if ignoreCount != 2 {
				t.Fatalf("%s expected 2 ignored-direct warnings (c-center and c-multi), got %d: %+v", target, ignoreCount, report.Warnings)
			}
			if target == "singbox" && !hasSingboxFallbackWarn {
				t.Fatalf("singbox missing fallback downgrade warning for %s: %+v", centerGroup, report.Warnings)
			}

			text := string(body)
			switch target {
			case "clash":
				var cfg map[string]any
				if err := yaml.Unmarshal(body, &cfg); err != nil {
					t.Fatalf("clash yaml invalid: %v\n%s", err, text)
				}
				groups, _ := cfg["proxy-groups"].([]any)
				var g map[string]any
				for _, raw := range groups {
					m, _ := raw.(map[string]any)
					if m["name"] == centerGroup {
						g = m
					}
				}
				if g == nil {
					t.Fatalf("clash missing group %q:\n%s", centerGroup, text)
				}
				if g["type"] != "fallback" || g["hidden"] != true || g["url"] != probeURL || g["interval"] != 1234 || g["expected-status"] != "200" {
					t.Fatalf("clash %s group unexpected: %+v", centerGroup, g)
				}
				if got, _ := g["proxies"].([]any); !reflect.DeepEqual(got, []any{"DIRECT", "PROXY"}) {
					t.Fatalf("clash %s proxies = %v, want [DIRECT PROXY]", centerGroup, got)
				}
				rawRules, _ := cfg["rules"].([]any)
				rules := make([]string, len(rawRules))
				for i, r := range rawRules {
					rules[i], _ = r.(string)
				}
				if len(rules) == 0 || rules[0] != "DOMAIN,"+protectedHost+","+centerGroup {
					t.Fatalf("clash first rule = %v, want DOMAIN,%s,%s", rules, protectedHost, centerGroup)
				}
				for _, r := range rules {
					if r == "DOMAIN,"+protectedHost+",DIRECT" {
						t.Fatalf("clash still contains DIRECT rule for protected host: %v", rules)
					}
				}
				suffixIdx := slices.Index(rules, "DOMAIN-SUFFIX,example.net,DIRECT")
				siblingIdx := slices.Index(rules, "DOMAIN,quick.example.net,DIRECT")
				keepIdx := slices.Index(rules, "DOMAIN,keep.example.com,DIRECT")
				if suffixIdx <= 0 || siblingIdx <= 0 || keepIdx <= 0 {
					t.Fatalf("clash missing kept rules (suffix=%d sibling=%d keep=%d): %v", suffixIdx, siblingIdx, keepIdx, rules)
				}
				dnsMap, _ := cfg["dns"].(map[string]any)
				rawFilter, _ := dnsMap["fake-ip-filter"].([]any)
				filter := make([]string, 0, len(rawFilter))
				for _, f := range rawFilter {
					filter = append(filter, f.(string))
				}
				assertNoExactProtectedHost(t, "clash fake-ip-filter", filter, protectedHost)
				if !slices.Contains(filter, "+.example.net") || !slices.Contains(filter, "quick.example.net") {
					t.Fatalf("clash fake-ip-filter missing kept bypass entries: %v", filter)
				}
				nsPolicy, _ := dnsMap["nameserver-policy"].(map[string]any)
				if _, exists := nsPolicy[protectedHost]; exists {
					t.Fatalf("clash nameserver-policy contains exact protected host: %+v", nsPolicy)
				}
				if nsPolicy["+.example.net"] != "system" || nsPolicy["quick.example.net"] != "system" {
					t.Fatalf("clash nameserver-policy missing kept bypass entries: %+v", nsPolicy)
				}

			case "singbox":
				var cfg map[string]any
				if err := json.Unmarshal(body, &cfg); err != nil {
					t.Fatalf("singbox json invalid: %v\n%s", err, text)
				}
				outbounds, _ := cfg["outbounds"].([]any)
				var g map[string]any
				hasDirect := false
				for _, raw := range outbounds {
					m, _ := raw.(map[string]any)
					if m["tag"] == centerGroup {
						g = m
					}
					if m["type"] == "direct" && m["tag"] == "direct" {
						hasDirect = true
					}
				}
				if !hasDirect {
					t.Fatalf("singbox missing direct outbound")
				}
				if g == nil {
					t.Fatalf("singbox missing group %q:\n%s", centerGroup, text)
				}
				if g["type"] != "urltest" || g["url"] != probeURL || g["interval"] != "1234s" {
					t.Fatalf("singbox %s group unexpected: %+v", centerGroup, g)
				}
				if got, _ := g["outbounds"].([]any); !reflect.DeepEqual(got, []any{"direct", "PROXY"}) {
					t.Fatalf("singbox %s outbounds = %v, want [direct PROXY]", centerGroup, got)
				}
				route, _ := cfg["route"].(map[string]any)
				rules, _ := route["rules"].([]any)
				if len(rules) < 2 {
					t.Fatalf("singbox rules too short: %+v", rules)
				}
				first, _ := rules[1].(map[string]any)
				if first["outbound"] != centerGroup || !reflect.DeepEqual(first["domain"], []any{protectedHost}) {
					t.Fatalf("singbox first route rule = %+v, want domain=[%s] outbound=%s", first, protectedHost, centerGroup)
				}
				suffixIdx, siblingIdx, keepIdx := -1, -1, -1
				for i, raw := range rules {
					m, _ := raw.(map[string]any)
					if m["outbound"] == "direct" {
						if doms, _ := m["domain"].([]any); slices.ContainsFunc(doms, func(v any) bool { return v == protectedHost }) {
							t.Fatalf("singbox still contains direct rule for protected host: %+v", m)
						}
						if sfx, _ := m["domain_suffix"].([]any); slices.ContainsFunc(sfx, func(v any) bool { return v == "example.net" }) {
							suffixIdx = i
						}
						if doms, _ := m["domain"].([]any); slices.ContainsFunc(doms, func(v any) bool { return v == "quick.example.net" }) {
							siblingIdx = i
						}
						if doms, _ := m["domain"].([]any); slices.ContainsFunc(doms, func(v any) bool { return v == "keep.example.com" }) {
							keepIdx = i
						}
					}
				}
				if suffixIdx <= 1 || siblingIdx <= 1 || keepIdx <= 1 {
					t.Fatalf("singbox missing kept rules (suffix=%d sibling=%d keep=%d): %+v", suffixIdx, siblingIdx, keepIdx, rules)
				}
				dnsMap, _ := cfg["dns"].(map[string]any)
				dnsRules, _ := dnsMap["rules"].([]any)
				var keptSuffix, keptSibling bool
				for _, raw := range dnsRules {
					m, _ := raw.(map[string]any)
					for _, d := range sliceStrings(m["domain"]) {
						if strings.EqualFold(d, protectedHost) {
							t.Fatalf("singbox dns rule contains exact protected host: %+v", m)
						}
						if d == "quick.example.net" {
							keptSibling = true
						}
					}
					for _, s := range sliceStrings(m["domain_suffix"]) {
						if s == "example.net" {
							keptSuffix = true
						}
					}
				}
				if !keptSuffix || !keptSibling {
					t.Fatalf("singbox dns rules missing kept bypass entries (suffix=%v sibling=%v): %+v", keptSuffix, keptSibling, dnsRules)
				}

			case "surge", "loon", "shadowrocket":
				groups := sectionLines(text, "[Proxy Group]")
				wantPrefix := centerGroup + " = fallback, DIRECT, PROXY"
				foundGroup := ""
				for _, line := range groups {
					if strings.HasPrefix(line, centerGroup+" = ") {
						foundGroup = line
						break
					}
				}
				if !strings.HasPrefix(foundGroup, wantPrefix) {
					t.Fatalf("%s group = %q, want prefix %q (all=%v)", target, foundGroup, wantPrefix, groups)
				}
				if !strings.Contains(foundGroup, "interval=1234") {
					t.Fatalf("%s group missing interval=1234: %q", target, foundGroup)
				}
				if target == "surge" && !strings.Contains(foundGroup, "hidden=true") {
					t.Fatalf("surge group missing hidden=true: %q", foundGroup)
				}
				if target != "surge" && !strings.Contains(foundGroup, "url="+probeURL) {
					t.Fatalf("%s group missing url=%s: %q", target, probeURL, foundGroup)
				}
				if strings.Contains(foundGroup, "policy-path=") {
					t.Fatalf("%s center group must not emit policy-path: %q", target, foundGroup)
				}
				rules := sectionLines(text, "[Rule]")
				wantFirst := "DOMAIN, " + protectedHost + ", " + centerGroup
				if len(rules) == 0 || rules[0] != wantFirst {
					t.Fatalf("%s first rule = %v, want %q", target, rules, wantFirst)
				}
				if slices.Contains(rules, "DOMAIN, "+protectedHost+", DIRECT") {
					t.Fatalf("%s still contains DIRECT rule for protected host: %v", target, rules)
				}
				if slices.Index(rules, "DOMAIN-SUFFIX, example.net, DIRECT") <= 0 ||
					slices.Index(rules, "DOMAIN, quick.example.net, DIRECT") <= 0 ||
					slices.Index(rules, "DOMAIN, keep.example.com, DIRECT") <= 0 {
					t.Fatalf("%s missing kept rules: %v", target, rules)
				}
				general := sectionLines(text, "[General]")
				for _, line := range general {
					if strings.HasPrefix(line, "always-real-ip =") || strings.HasPrefix(line, "skip-proxy =") {
						_, rhs, _ := strings.Cut(line, "=")
						vals := strings.Split(rhs, ",")
						assertNoExactProtectedHost(t, target+" "+line, vals, protectedHost)
						if !slices.ContainsFunc(vals, func(s string) bool { return strings.TrimSpace(s) == "example.net" }) ||
							!slices.ContainsFunc(vals, func(s string) bool { return strings.TrimSpace(s) == "quick.example.net" }) {
							t.Fatalf("%s general line missing kept bypass entries: %q", target, line)
						}
					}
				}

			case "quanx":
				groups := sectionLines(text, "[policy]")
				wantGroup := "available=" + centerGroup + ", direct, PROXY, check-interval=1234"
				if !slices.Contains(groups, wantGroup) {
					t.Fatalf("quanx missing group %q (all=%v)", wantGroup, groups)
				}
				rules := sectionLines(text, "[filter_local]")
				wantFirst := "host, " + protectedHost + ", " + centerGroup
				if len(rules) == 0 || rules[0] != wantFirst {
					t.Fatalf("quanx first rule = %v, want %q", rules, wantFirst)
				}
				if slices.Contains(rules, "host, "+protectedHost+", direct") {
					t.Fatalf("quanx still contains direct rule for protected host: %v", rules)
				}
				if slices.Index(rules, "host-suffix, example.net, direct") <= 0 ||
					slices.Index(rules, "host, quick.example.net, direct") <= 0 ||
					slices.Index(rules, "host, keep.example.com, direct") <= 0 {
					t.Fatalf("quanx missing kept rules: %v", rules)
				}
				for _, line := range sectionLines(text, "[general]") {
					if strings.HasPrefix(line, "dns_exclusion_list =") {
						_, rhs, _ := strings.Cut(line, "=")
						vals := strings.Split(rhs, ",")
						assertNoExactProtectedHost(t, "quanx dns_exclusion_list", vals, protectedHost)
						if !slices.ContainsFunc(vals, func(s string) bool { return strings.TrimSpace(s) == "example.net" }) ||
							!slices.ContainsFunc(vals, func(s string) bool { return strings.TrimSpace(s) == "quick.example.net" }) {
							t.Fatalf("quanx dns_exclusion_list missing kept bypass entries: %q", line)
						}
					}
				}

			case "egern":
				var cfg map[string]any
				if err := yaml.Unmarshal(body, &cfg); err != nil {
					t.Fatalf("egern yaml invalid: %v\n%s", err, text)
				}
				groups, _ := cfg["policy_groups"].([]any)
				var g map[string]any
				for _, raw := range groups {
					m, _ := raw.(map[string]any)
					if fb, ok := m["fallback"].(map[string]any); ok && fb["name"] == centerGroup {
						g = fb
					}
				}
				if g == nil {
					t.Fatalf("egern missing fallback group %q:\n%s", centerGroup, text)
				}
				if g["hidden"] != true || g["interval"] != 1234 {
					t.Fatalf("egern %s group unexpected: %+v", centerGroup, g)
				}
				if got, _ := g["policies"].([]any); !reflect.DeepEqual(got, []any{"DIRECT", "PROXY"}) {
					t.Fatalf("egern %s policies = %v, want [DIRECT PROXY]", centerGroup, got)
				}
				rules, _ := cfg["rules"].([]any)
				if len(rules) == 0 {
					t.Fatalf("egern rules empty")
				}
				first, _ := rules[0].(map[string]any)
				if dom, _ := first["domain"].(map[string]any); dom["match"] != protectedHost || dom["policy"] != centerGroup {
					t.Fatalf("egern first rule = %+v, want domain %s -> %s", first, protectedHost, centerGroup)
				}
				suffixIdx, siblingIdx, keepIdx := -1, -1, -1
				for i, raw := range rules {
					m, _ := raw.(map[string]any)
					if dom, ok := m["domain"].(map[string]any); ok {
						if dom["match"] == protectedHost && dom["policy"] == "DIRECT" {
							t.Fatalf("egern still contains DIRECT rule for protected host: %+v", m)
						}
						if dom["match"] == "quick.example.net" && dom["policy"] == "DIRECT" {
							siblingIdx = i
						}
						if dom["match"] == "keep.example.com" && dom["policy"] == "DIRECT" {
							keepIdx = i
						}
					}
					if sfx, ok := m["domain_suffix"].(map[string]any); ok && sfx["match"] == "example.net" && sfx["policy"] == "DIRECT" {
						suffixIdx = i
					}
				}
				if suffixIdx <= 0 || siblingIdx <= 0 || keepIdx <= 0 {
					t.Fatalf("egern missing kept rules (suffix=%d sibling=%d keep=%d): %+v", suffixIdx, siblingIdx, keepIdx, rules)
				}
				realIP := sliceStrings(cfg["real_ip_domains"])
				assertNoExactProtectedHost(t, "egern real_ip_domains", realIP, protectedHost)
				if !slices.Contains(realIP, "example.net") || !slices.Contains(realIP, "quick.example.net") {
					t.Fatalf("egern real_ip_domains missing kept entries: %v", realIP)
				}
				bypassTunnel := sliceStrings(cfg["bypass_tunnel_proxy"])
				assertNoExactProtectedHost(t, "egern bypass_tunnel_proxy", bypassTunnel, protectedHost)
			}
		})
	}
}

func sliceStrings(raw any) []string {
	arr, _ := raw.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestProtectedHostOverrideScript(t *testing.T) {
	_, plan := protectedTestFixture()
	beforeCustom := cloneCustomRules(plan.Custom)

	domains, cidrs, script, err := ClashBypassOverrideScript(plan)
	if err != nil {
		t.Fatalf("unexpected override script error: %v", err)
	}
	if !reflect.DeepEqual(plan.Custom, beforeCustom) {
		t.Fatalf("ClashBypassOverrideScript mutated plan.Custom")
	}
	assertNoExactProtectedHost(t, "override domains", domains, "weir.example.net")
	if !slices.Contains(domains, "+.example.net") || !slices.Contains(domains, "quick.example.net") {
		t.Fatalf("override domains missing kept bypass entries: %v", domains)
	}
	if len(cidrs) != 0 {
		t.Fatalf("unexpected override cidrs: %v", cidrs)
	}
	if strings.Contains(script, `"weir.example.net"`) {
		t.Fatalf("override script still contains exact protected host:\n%s", script)
	}
	if !strings.Contains(script, `"+.example.net"`) || !strings.Contains(script, `"quick.example.net"`) {
		t.Fatalf("override script missing kept entries:\n%s", script)
	}
}

func TestProtectedHostEmptyNoIntrusion(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	plan := &Plan{
		Custom: []Rule{
			{ID: "c1", Kind: "domain", Values: []string{"weir.example.net"}, Target: "direct", Bypass: true},
		},
		IntervalSec: 1800,
	}
	for _, target := range []string{"clash", "singbox", "shadowrocket", "surge", "loon", "quanx", "egern"} {
		body, _, report, err := RenderPlanDetailed(items, target, plan)
		if err != nil {
			t.Fatalf("%s failed: %v", target, err)
		}
		if strings.Contains(string(body), "中心直达") {
			t.Fatalf("%s emitted 中心直达 when ProtectedHosts is empty:\n%s", target, body)
		}
		for _, w := range report.Warnings {
			if strings.Contains(w.Reason, "已忽略该直连条目") || strings.Contains(w.Reason, "中心直达") {
				t.Fatalf("%s unexpected protected warning when ProtectedHosts is empty: %+v", target, w)
			}
		}
	}
}

func TestProtectedHostIPv4AndIPv6AndWeirLayout(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	plan := &Plan{
		ProtectedHosts: []ProtectedHost{
			{Host: "203.0.113.7", Source: "admin_list"},
			{Host: "2001:db8::1", Source: "admin_list"},
		},
		Custom: []Rule{
			{ID: "ip4", Kind: "ip_cidr", Values: []string{"203.0.113.7/32"}, Target: "direct", Bypass: true},
			{ID: "ip4-wide", Kind: "ip_cidr", Values: []string{"203.0.113.0/24"}, Target: "direct", Bypass: true},
		},
		IntervalSec: 900,
	}
	clashBody, _, report, err := RenderPlanDetailed(items, "clash", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(report.Warnings, func(w RuleImpact) bool { return strings.Contains(w.Reason, "已忽略该直连条目") }) {
		t.Fatalf("expected warning for dropped IP /32 rule: %+v", report.Warnings)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(clashBody, &cfg); err != nil {
		t.Fatal(err)
	}
	groups, _ := cfg["proxy-groups"].([]any)
	foundProbe := ""
	for _, raw := range groups {
		m, _ := raw.(map[string]any)
		if m["name"] == "中心直达" {
			foundProbe, _ = m["url"].(string)
		}
	}
	if foundProbe != "https://203.0.113.7/healthz" {
		t.Fatalf("expected probe URL from first admin_list host, got %q", foundProbe)
	}
	rawRules, _ := cfg["rules"].([]any)
	if len(rawRules) < 2 ||
		rawRules[0] != "IP-CIDR,203.0.113.7/32,中心直达,no-resolve" ||
		rawRules[1] != "IP-CIDR,2001:db8::1/128,中心直达,no-resolve" {
		t.Fatalf("clash IP protected rules unexpected: %v", rawRules)
	}
	if slices.ContainsFunc(rawRules, func(r any) bool { return r == "IP-CIDR,203.0.113.7/32,DIRECT,no-resolve" }) {
		t.Fatalf("clash still has direct /32 rule: %v", rawRules)
	}
	if !slices.ContainsFunc(rawRules, func(r any) bool { return r == "IP-CIDR,203.0.113.0/24,DIRECT,no-resolve" }) {
		t.Fatalf("clash dropped wider /24 rule: %v", rawRules)
	}

	surgeBody, _, _, err := RenderPlanDetailed(items, "surge", plan)
	if err != nil {
		t.Fatal(err)
	}
	srRules := sectionLines(string(surgeBody), "[Rule]")
	if len(srRules) < 2 ||
		srRules[0] != "IP-CIDR, 203.0.113.7/32, 中心直达, no-resolve" ||
		srRules[1] != "IP-CIDR6, 2001:db8::1/128, 中心直达, no-resolve" {
		t.Fatalf("surge IP protected rules unexpected: %v", srRules)
	}

	// target=weir Layout
	groupsWeir, rulesWeir := plan.Layout([]string{"HK"}, items)
	hasGroup := false
	for _, g := range groupsWeir {
		if g.Name == "中心直达" {
			hasGroup = true
			if g.Kind != "fallback" || !reflect.DeepEqual(g.Members, []string{"DIRECT", "PROXY"}) || g.ProbeURL != "https://203.0.113.7/healthz" || g.IntervalSeconds != 900 || !g.Hidden {
				t.Fatalf("weir layout 中心直达 group unexpected: %+v", g)
			}
		}
	}
	if !hasGroup {
		t.Fatalf("weir layout missing 中心直达 group: %+v", groupsWeir)
	}
	if len(rulesWeir) < 2 || rulesWeir[0].Kind != "ip_cidr" || !reflect.DeepEqual(rulesWeir[0].Values, []string{"203.0.113.7/32"}) || rulesWeir[0].Policy != "中心直达" {
		t.Fatalf("weir layout first rule unexpected: %+v", rulesWeir)
	}
}

func TestCollectBypassStripsProtectedHostDefense(t *testing.T) {
	hosts := []ProtectedHost{{Host: "weir.example.net", Source: "center_origin"}, {Host: "203.0.113.7", Source: "admin_list"}}
	plan := &Plan{
		ProtectedHosts: hosts,
		Custom: []Rule{
			{Kind: "domain", Values: []string{"weir.example.net", "quick.example.net"}, Target: "direct", Bypass: true},
			{Kind: "domain_suffix", Values: []string{"example.net", "weir.example.net"}, Target: "direct", Bypass: true},
			{Kind: "ip_cidr", Values: []string{"203.0.113.7/32", "203.0.113.0/24"}, Target: "direct", Bypass: true},
		},
	}
	spec := collectBypassFromPlan(plan)
	if !reflect.DeepEqual(spec.Domains, []string{"quick.example.net"}) {
		t.Fatalf("collectBypassFromPlan Domains = %v, want [quick.example.net]", spec.Domains)
	}
	if !reflect.DeepEqual(spec.DomainSuffixes, []string{"example.net"}) {
		t.Fatalf("collectBypassFromPlan DomainSuffixes = %v, want [example.net]", spec.DomainSuffixes)
	}
	if !reflect.DeepEqual(spec.CIDRs, []string{"203.0.113.0/24"}) {
		t.Fatalf("collectBypassFromPlan CIDRs = %v, want [203.0.113.0/24]", spec.CIDRs)
	}
}

func TestCollectBypassLayoutStripsProtectedHostDefense(t *testing.T) {
	hosts := []ProtectedHost{{Host: "weir.example.net", Source: "center_origin"}, {Host: "203.0.113.7", Source: "admin_list"}}
	lay := layout{
		ProtectedHosts: hosts,
		Rules: []layoutRule{
			{Kind: "domain", Values: []string{"weir.example.net", "quick.example.net"}, Policy: "DIRECT", Bypass: true},
			{Kind: "domain_suffix", Values: []string{"example.net", "weir.example.net"}, Policy: "DIRECT", Bypass: true},
			{Kind: "ip_cidr", Values: []string{"203.0.113.7/32", "203.0.113.0/24"}, Policy: "DIRECT", Bypass: true},
		},
	}
	spec := collectBypass(lay)
	if !reflect.DeepEqual(spec.Domains, []string{"quick.example.net"}) {
		t.Fatalf("collectBypass Domains = %v, want [quick.example.net]", spec.Domains)
	}
	if !reflect.DeepEqual(spec.DomainSuffixes, []string{"example.net"}) {
		t.Fatalf("collectBypass DomainSuffixes = %v, want [example.net]", spec.DomainSuffixes)
	}
	if !reflect.DeepEqual(spec.CIDRs, []string{"203.0.113.0/24"}) {
		t.Fatalf("collectBypass CIDRs = %v, want [203.0.113.0/24]", spec.CIDRs)
	}
}

func TestRuleSetDownloadPathD1(t *testing.T) {
	items, protectedPlan := protectedTestFixture()

	t.Run("clash_rule_provider_with_protected_hosts_uses_center_direct", func(t *testing.T) {
		body, _, _, err := RenderPlanDetailed(items, "clash", protectedPlan)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		rp, _ := cfg["rule-providers"].(map[string]any)
		cn, _ := rp[CNDomainsRuleSetTag].(map[string]any)
		if cn["proxy"] != GroupCenterDirect {
			t.Fatalf("clash rule-providers.%s.proxy = %v, want %q", CNDomainsRuleSetTag, cn["proxy"], GroupCenterDirect)
		}
	})

	t.Run("clash_rule_provider_without_protected_hosts_keeps_direct", func(t *testing.T) {
		plainPlan := *protectedPlan
		plainPlan.ProtectedHosts = nil
		body, _, _, err := RenderPlanDetailed(items, "clash", &plainPlan)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		rp, _ := cfg["rule-providers"].(map[string]any)
		cn, _ := rp[CNDomainsRuleSetTag].(map[string]any)
		if cn["proxy"] != "DIRECT" {
			t.Fatalf("clash rule-providers.%s.proxy = %v, want DIRECT", CNDomainsRuleSetTag, cn["proxy"])
		}
	})

	t.Run("singbox_http_client_omits_detour", func(t *testing.T) {
		body, _, _, err := RenderPlanDetailed(items, "singbox", protectedPlan)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		clients, _ := cfg["http_clients"].([]any)
		found := false
		for _, raw := range clients {
			m, _ := raw.(map[string]any)
			if m["tag"] == subrender.RuleSetHTTPClientTag {
				found = true
				if _, hasDetour := m["detour"]; hasDetour {
					t.Fatalf("sing-box http_clients entry must omit detour, got %+v", m)
				}
			}
		}
		if !found {
			t.Fatalf("sing-box http_clients missing tag %q: %+v", subrender.RuleSetHTTPClientTag, cfg["http_clients"])
		}
		exp, _ := cfg["experimental"].(map[string]any)
		cacheFile, _ := exp["cache_file"].(map[string]any)
		if cacheFile == nil || cacheFile["enabled"] != true {
			t.Fatalf("expected experimental.cache_file.enabled=true, got %+v", cfg["experimental"])
		}
	})
}

func TestCenterDirectProbeURLOverrideAndFallback(t *testing.T) {
	items, basePlan := protectedTestFixture()
	findCenterDirectURL := func(t *testing.T, body []byte) (string, bool) {
		t.Helper()
		var cfg struct {
			Groups []map[string]any `yaml:"proxy-groups"`
		}
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		for _, g := range cfg.Groups {
			if g["name"] == GroupCenterDirect {
				u, _ := g["url"].(string)
				return u, true
			}
		}
		return "", false
	}

	t.Run("explicit_center_probe_url_preserves_port", func(t *testing.T) {
		plan := *basePlan
		plan.CenterProbeURL = "https://weir.example:8443/healthz"
		body, _, _, err := RenderPlanDetailed(items, "clash", &plan)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := findCenterDirectURL(t, body)
		if !ok || got != "https://weir.example:8443/healthz" {
			t.Fatalf("clash %s url = %q (ok=%v), want %q", GroupCenterDirect, got, ok, "https://weir.example:8443/healthz")
		}
	})

	t.Run("empty_center_probe_url_falls_back_to_host", func(t *testing.T) {
		plan := *basePlan
		plan.CenterProbeURL = ""
		body, _, _, err := RenderPlanDetailed(items, "clash", &plan)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := findCenterDirectURL(t, body)
		if !ok || got != "https://weir.example.net/healthz" {
			t.Fatalf("clash %s url = %q (ok=%v), want %q", GroupCenterDirect, got, ok, "https://weir.example.net/healthz")
		}
	})

	t.Run("empty_protected_hosts_omits_center_direct_even_with_probe_url", func(t *testing.T) {
		plan := *basePlan
		plan.ProtectedHosts = nil
		plan.CenterProbeURL = "https://weir.example:8443/healthz"
		body, _, _, err := RenderPlanDetailed(items, "clash", &plan)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := findCenterDirectURL(t, body); ok {
			t.Fatalf("clash must omit %s when ProtectedHosts is empty, got url=%q", GroupCenterDirect, got)
		}
	})
}

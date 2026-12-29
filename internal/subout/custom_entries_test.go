package subout

import (
	"strings"
	"testing"
)

func TestCustomEntriesPreserveOrderAndTargets(t *testing.T) {
	p, items := testPlan()
	p.Custom = []Rule{
		{ID: "exact", Kind: "domain", Values: []string{"child.example.com"}, Target: "proxy"},
		{ID: "suffix", Kind: "domain_suffix", Values: []string{"example.com"}, Target: "direct"},
		{ID: "ip", Kind: "ip_cidr", Values: []string{"8.8.8.0/24"}, Target: "proxy"},
	}
	for _, target := range []string{"clash", "singbox", "surge", "loon", "quanx", "egern"} {
		use := items
		if target == "surge" || target == "quanx" || target == "egern" {
			use = items[1:]
		}
		b, _, err := RenderPlan(use, target, p)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		i, j := strings.Index(string(b), "child.example.com"), strings.LastIndex(string(b), "example.com")
		if i < 0 || j < 0 || i > j {
			t.Fatalf("%s changed rule order: %s", target, b)
		}
	}
	m := p.Match("child.example.com", []string{"HK", "JP", "US"}, items)
	if m.EntryID != "exact" || m.Policy != "PROXY" {
		t.Fatalf("exact: %+v", m)
	}
	m = p.Match("other.example.com", []string{"HK", "JP", "US"}, items)
	if m.EntryID != "suffix" || m.Policy != "DIRECT" {
		t.Fatalf("suffix: %+v", m)
	}
	m = p.Match("8.8.8.8", []string{"HK", "JP", "US"}, items)
	if m.EntryID != "ip" || m.Policy != GroupProxy {
		t.Fatalf("ip: %+v", m)
	}
}

func TestCustomEntriesGroupAutoAndStrictReject(t *testing.T) {
	p, items := testPlan()
	p.Custom = []Rule{
		{ID: "gh", Kind: "domain_suffix", Values: []string{"github.com"}, Target: "group:1"},
		{ID: "dev", Kind: "domain_suffix", Values: []string{"githubusercontent.com"}, Target: "auto"},
		{ID: "dead", Kind: "domain", Values: []string{"empty-group.example"}, Target: "group:99"},
	}
	expected := map[string][]string{
		"clash":   {"DOMAIN-SUFFIX,github.com,主备", "DOMAIN-SUFFIX,githubusercontent.com,自动选择", "DOMAIN,empty-group.example,REJECT"},
		"singbox": {`"outbound": "主备"`, `"outbound": "自动选择"`, `"action": "reject"`},
		"surge":   {"DOMAIN-SUFFIX, github.com, 主备", "DOMAIN-SUFFIX, githubusercontent.com, 自动选择", "DOMAIN, empty-group.example, REJECT"},
		"loon":    {"DOMAIN-SUFFIX, github.com, 主备", "DOMAIN-SUFFIX, githubusercontent.com, 自动选择", "DOMAIN, empty-group.example, REJECT"},
		"quanx":   {"host-suffix, github.com, 主备", "host-suffix, githubusercontent.com, 自动选择", "host, empty-group.example, reject"},
		"egern":   {"policy: 主备", "policy: 自动选择", "policy: REJECT"},
	}
	for format, wants := range expected {
		body, _, report, err := RenderPlanDetailed(items, format, p)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if len(report.AffectedRules) != 1 || report.AffectedRules[0].ID != "dead" {
			t.Fatalf("%s affected rules = %+v", format, report.AffectedRules)
		}
		text := string(body)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing %q in:\n%s", format, want, text)
			}
		}
	}
	if m := p.Match("api.github.com", []string{"HK", "JP", "US"}, items); m.Policy != "主备" {
		t.Fatalf("group match = %+v", m)
	}
	if m := p.Match("raw.githubusercontent.com", []string{"HK", "JP", "US"}, items); m.Policy != GroupAuto {
		t.Fatalf("auto match = %+v", m)
	}
	if m := p.Match("empty-group.example", []string{"HK", "JP", "US"}, items); m.Policy != "REJECT" {
		t.Fatalf("empty group match = %+v", m)
	}

	// 仅剩链式节点、没有直连节点时，auto 走向改走 PROXY 手选，并在报告里标出受影响规则。
	chainedOnly := []Item{{Link: items[1].Link, Ref: "chain:2", Direct: false}}
	body, _, report, err := RenderPlanDetailed(chainedOnly, "clash", &Plan{
		Custom: []Rule{{ID: "auto-only", Kind: "domain_suffix", Values: []string{"github.com"}, Target: "auto"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.AffectedRules) != 1 || report.AffectedRules[0].ID != "auto-only" || !strings.Contains(string(body), "DOMAIN-SUFFIX,github.com,PROXY") {
		t.Fatalf("auto without direct nodes must fall back to PROXY: report=%+v body=%s", report, body)
	}
}

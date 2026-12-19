package subout

import (
	"testing"

	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
)

func TestRawClashEmptyFallback(t *testing.T) {
	_, items := testPlan()
	for _, target := range []string{"clash", "mihomo"} {
		body, _, err := RenderPlan(items, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Groups []map[string]any `yaml:"proxy-groups"`
		}
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Groups) != 1 || cfg.Groups[0]["empty-fallback"] != "REJECT" {
			t.Fatalf("raw subscription group can escape: %+v", cfg.Groups)
		}
	}
}

func TestProbePolicyAndEmptyGroups(t *testing.T) {
	for _, target := range []string{"clash", "mihomo"} {
		p, items := testPlan()
		p.Groups[0].IntervalSeconds = 123
		p.TestURL = SubscriptionProbeURL
		body, _, err := RenderPlan(items, target, p)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Proxies   []map[string]any          `yaml:"proxies"`
			Groups    []map[string]any          `yaml:"proxy-groups"`
			Providers map[string]map[string]any `yaml:"proxy-providers"`
		}
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Proxies) != len(items) || len(cfg.Providers) != 0 {
			t.Fatalf("%s expected inline proxies and no proxy-providers, got proxies=%d providers=%+v", target, len(cfg.Proxies), cfg.Providers)
		}
		check := func(h map[string]any) {
			t.Helper()
			if h["url"] != "https://www.gstatic.com/generate_204" || h["expected-status"] != "204" || h["timeout"] != 5000 || h["lazy"] != true {
				t.Fatalf("unsafe probe: %+v", h)
			}
		}
		for _, g := range cfg.Groups {
			if g["empty-fallback"] != "REJECT" {
				t.Fatalf("empty group can escape: %+v", g)
			}
			if g["type"] == "select" {
				continue
			}
			check(g)
			want := 123
			if g["name"] == GroupAuto {
				want = contracts.DefaultGroupIntervalSeconds
			}
			if g["interval"] != want {
				t.Fatalf("interval not preserved: %+v", g)
			}
		}
	}
}

func TestEdgeGroupProbePolicy600sAndLazy(t *testing.T) {
	items := []Item{
		{Link: "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.8:443?type=ws&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fs%2F0123456789ab%2Ft1#Edge-1", Ref: "node:1:edge:a1", EdgeCandidateCode: "a1", Direct: true, Auto: true},
		{Link: "trojan://pass2@203.0.113.2:443?security=tls&sni=example.com#Chain-1", Ref: "chain:2"},
		{Link: "trojan://pass3@203.0.113.3:443?security=tls&sni=example.com#Direct-1", Ref: "node:3", Direct: true, Auto: true},
	}
	makePlan := func() *Plan {
		return &Plan{
			TestURL:     SubscriptionProbeURL,
			IntervalSec: 1800,
			Groups: []contracts.ProxyGroup{
				{ID: 1, Name: "CF优选组", Kind: "url-test", Members: []string{"node:1:edge:a1"}, IntervalSeconds: 30, ToleranceMS: 50},
				{ID: 2, Name: "混合组", Kind: "fallback", Members: []string{"node:1:edge:a1", "chain:2"}, IntervalSeconds: 120, ToleranceMS: 50},
				{ID: 3, Name: "普通链式组", Kind: "url-test", Members: []string{"chain:2", "node:3"}, IntervalSeconds: 30, ToleranceMS: 50},
				{ID: 4, Name: "CF长间隔组", Kind: "url-test", Members: []string{"node:1:edge:a1"}, IntervalSeconds: 900, ToleranceMS: 50},
			},
		}
	}

	for _, target := range []string{"clash", "mihomo"} {
		p := makePlan()
		body, _, err := RenderPlan(items, target, p)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		var cfg struct {
			Proxies   []map[string]any          `yaml:"proxies"`
			Groups    []map[string]any          `yaml:"proxy-groups"`
			Providers map[string]map[string]any `yaml:"proxy-providers"`
		}
		if err := yaml.Unmarshal(body, &cfg); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Proxies) != len(items) || len(cfg.Providers) != 0 {
			t.Fatalf("%s expected inline proxies and no proxy-providers", target)
		}
		seen := map[string]bool{}
		for _, g := range cfg.Groups {
			name, _ := g["name"].(string)
			if name == "Weir · 候选探测" {
				t.Fatalf("unexpected hidden probe group in %s: %+v", target, g)
			}
			if g["type"] == "select" {
				continue
			}
			seen[name] = true
			wantInterval, wantLazy := 30, true
			switch name {
			case GroupAuto, "CF优选组 · 自动选择", "混合组 · 主备切换":
				wantInterval = contracts.DefaultEdgeGroupIntervalSeconds
			case "CF长间隔组 · 自动选择":
				wantInterval = 900
			case "普通链式组 · 自动选择":
				wantInterval = 30
			default:
				t.Fatalf("unexpected automatic group %q", name)
			}
			if g["interval"] != wantInterval || g["lazy"] != wantLazy {
				t.Fatalf("%s group %q got interval=%v lazy=%v, want interval=%d lazy=%v", target, name, g["interval"], g["lazy"], wantInterval, wantLazy)
			}
		}
		if len(seen) != 5 {
			t.Fatalf("missing expected groups: %+v", seen)
		}
	}

	sbBody, _, err := RenderPlan(items, "singbox", makePlan())
	if err != nil {
		t.Fatalf("singbox render failed: %v", err)
	}
	var sbDoc struct {
		Outbounds []map[string]any `yaml:"outbounds"`
	}
	if err := yaml.Unmarshal(sbBody, &sbDoc); err != nil {
		t.Fatal(err)
	}
	sbSeen := map[string]string{}
	for _, ob := range sbDoc.Outbounds {
		if ob["type"] == "urltest" {
			tag, _ := ob["tag"].(string)
			iv, _ := ob["interval"].(string)
			sbSeen[tag] = iv
		}
	}
	for tag, want := range map[string]string{
		GroupAuto:          "600s",
		"CF优选组 · 自动选择":    "600s",
		"混合组 · 主备切换":      "600s",
		"CF长间隔组 · 自动选择":   "900s",
		"普通链式组 · 自动选择":   "30s",
	} {
		if sbSeen[tag] != want {
			t.Fatalf("singbox urltest %q interval = %q, want %q (all=%+v)", tag, sbSeen[tag], want, sbSeen)
		}
	}
}

package subout

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/packages/contracts"
)

type parsedSub struct {
	autoMembers  []string
	hasAutoGroup bool
	proxyMembers []string
	allGroups    []string
	autoRulePol  string
	finalPol     string
	base64Nodes  []string
}

func parseRenderedFormat(t *testing.T, target string, body []byte) parsedSub {
	t.Helper()
	var out parsedSub
	text := string(body)
	switch target {
	case "base64":
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
		if err != nil {
			t.Fatalf("base64 decode failed: %v\nbody=%q", err, text)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				out.base64Nodes = append(out.base64Nodes, line)
			}
		}
	case "clash", "mihomo":
		var doc struct {
			Groups []struct {
				Name    string   `yaml:"name"`
				Proxies []string `yaml:"proxies"`
			} `yaml:"proxy-groups"`
			Rules []string `yaml:"rules"`
		}
		if err := yaml.Unmarshal(body, &doc); err != nil {
			t.Fatalf("clash yaml unmarshal failed: %v\n%s", err, text)
		}
		for _, g := range doc.Groups {
			out.allGroups = append(out.allGroups, g.Name)
			switch g.Name {
			case GroupAuto:
				out.hasAutoGroup = true
				out.autoMembers = g.Proxies
			case GroupProxy:
				out.proxyMembers = g.Proxies
			}
		}
		for _, r := range doc.Rules {
			parts := strings.Split(r, ",")
			if len(parts) >= 3 && parts[1] == "auto.example" {
				out.autoRulePol = strings.TrimSpace(parts[2])
			}
			if len(parts) >= 2 && parts[0] == "MATCH" {
				out.finalPol = strings.TrimSpace(parts[1])
			}
		}
	case "egern":
		var doc struct {
			Groups []map[string]struct {
				Name     string   `yaml:"name"`
				Policies []string `yaml:"policies"`
			} `yaml:"policy_groups"`
			Rules []map[string]struct {
				Match  string `yaml:"match"`
				Policy string `yaml:"policy"`
			} `yaml:"rules"`
		}
		if err := yaml.Unmarshal(body, &doc); err != nil {
			t.Fatalf("egern yaml unmarshal failed: %v\n%s", err, text)
		}
		for _, entry := range doc.Groups {
			for _, g := range entry {
				out.allGroups = append(out.allGroups, g.Name)
				switch g.Name {
				case GroupAuto:
					out.hasAutoGroup = true
					out.autoMembers = g.Policies
				case GroupProxy:
					out.proxyMembers = g.Policies
				}
			}
		}
		for _, entry := range doc.Rules {
			for kind, r := range entry {
				if r.Match == "auto.example" {
					out.autoRulePol = r.Policy
				}
				if kind == "default" {
					out.finalPol = r.Policy
				}
			}
		}
	case "singbox":
		var doc struct {
			Outbounds []struct {
				Tag       string   `json:"tag"`
				Type      string   `json:"type"`
				Outbounds []string `json:"outbounds"`
			} `json:"outbounds"`
			Route struct {
				Final string `json:"final"`
				Rules []struct {
					DomainSuffix []string `json:"domain_suffix"`
					Outbound     string   `json:"outbound"`
					Action       string   `json:"action"`
				} `json:"rules"`
			} `json:"route"`
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatalf("singbox json unmarshal failed: %v\n%s", err, text)
		}
		for _, ob := range doc.Outbounds {
			if ob.Type == "selector" || ob.Type == "urltest" {
				out.allGroups = append(out.allGroups, ob.Tag)
			}
			switch ob.Tag {
			case GroupAuto:
				out.hasAutoGroup = true
				out.autoMembers = ob.Outbounds
			case GroupProxy:
				out.proxyMembers = ob.Outbounds
			}
		}
		for _, r := range doc.Route.Rules {
			if slices.Contains(r.DomainSuffix, "auto.example") {
				if r.Action == "reject" {
					out.autoRulePol = "REJECT"
				} else {
					out.autoRulePol = r.Outbound
				}
			}
		}
		out.finalPol = doc.Route.Final
	case "surge", "loon", "shadowrocket":
		section := ""
		for _, rawLine := range strings.Split(text, "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = line
				continue
			}
			switch section {
			case "[Proxy Group]":
				name, rest, ok := strings.Cut(line, " = ")
				if !ok {
					continue
				}
				name = strings.TrimSpace(name)
				out.allGroups = append(out.allGroups, name)
				parts := strings.Split(rest, ",")
				var members []string
				for _, part := range parts[1:] {
					p := strings.TrimSpace(part)
					if strings.Contains(p, "=") {
						continue
					}
					members = append(members, p)
				}
				switch name {
				case GroupAuto:
					out.hasAutoGroup = true
					out.autoMembers = members
				case GroupProxy:
					out.proxyMembers = members
				}
			case "[Rule]":
				parts := strings.Split(line, ",")
				if len(parts) >= 3 && strings.TrimSpace(parts[1]) == "auto.example" {
					out.autoRulePol = strings.TrimSpace(parts[2])
				}
				if len(parts) >= 2 && strings.TrimSpace(parts[0]) == "FINAL" {
					out.finalPol = strings.TrimSpace(parts[1])
				}
			}
		}
	case "quanx":
		section := ""
		for _, rawLine := range strings.Split(text, "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = line
				continue
			}
			switch section {
			case "[policy]":
				_, rest, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				parts := strings.Split(rest, ",")
				if len(parts) < 2 {
					continue
				}
				name := strings.TrimSpace(parts[0])
				out.allGroups = append(out.allGroups, name)
				var members []string
				for _, part := range parts[1:] {
					p := strings.TrimSpace(part)
					if strings.Contains(p, "=") {
						continue
					}
					members = append(members, p)
				}
				switch name {
				case GroupAuto:
					out.hasAutoGroup = true
					out.autoMembers = members
				case GroupProxy:
					out.proxyMembers = members
				}
			case "[filter_local]":
				parts := strings.Split(line, ",")
				if len(parts) >= 3 && strings.TrimSpace(parts[1]) == "auto.example" {
					out.autoRulePol = strings.ToUpper(strings.TrimSpace(parts[2]))
				}
				if len(parts) >= 2 && strings.TrimSpace(parts[0]) == "final" {
					out.finalPol = strings.TrimSpace(parts[1])
				}
			}
		}
	default:
		t.Fatalf("unhandled subscription format: %s", target)
	}
	return out
}

func autoPoolFixtureItems(eligibleAllFalse bool) []Item {
	okAuto := !eligibleAllFalse
	return []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK-ok", Ref: "node:1", Auto: okAuto, Direct: true},
		{Link: "trojan://pass2@203.0.113.2:443?security=tls&sni=example.com#JP-bad", Ref: "node:2", Auto: false, Direct: true},
		{Link: "trojan://pass3@203.0.113.3:443?security=tls&sni=example.com#US-ok", Ref: "node:3", Auto: okAuto, Direct: true},
		{Link: "trojan://pass4@203.0.113.4:443?security=tls&sni=example.com#SG-bad", Ref: "node:4", Auto: false, Direct: true},
	}
}

func autoPoolFixturePlan() *Plan {
	return &Plan{
		Rules:       []Rule{{ID: "r-auto", Kind: "domain_suffix", Values: []string{"auto.example"}, Target: "auto", Label: "自动测试"}},
		IntervalSec: 1800,
	}
}

func TestAutoPoolExcludesIneligibleNodesAcrossFormats(t *testing.T) {
	if len(contracts.SubscriptionFormats) != 8 {
		t.Fatalf("expected 8 subscription formats, got %v", contracts.SubscriptionFormats)
	}
	items := autoPoolFixtureItems(false)
	for _, target := range contracts.SubscriptionFormats {
		t.Run(target, func(t *testing.T) {
			p := autoPoolFixturePlan()
			body, _, err := RenderPlan(items, target, p)
			if err != nil {
				t.Fatalf("RenderPlan(%s) failed: %v", target, err)
			}
			parsed := parseRenderedFormat(t, target, body)
			if target == "base64" {
				if len(parsed.base64Nodes) != 4 {
					t.Fatalf("base64 expected 4 nodes, got %d: %v", len(parsed.base64Nodes), parsed.base64Nodes)
				}
				return
			}
			if !parsed.hasAutoGroup {
				t.Fatalf("%s missing %q group; groups=%v\n%s", target, GroupAuto, parsed.allGroups, body)
			}
			wantAuto := []string{"HK-ok", "US-ok"}
			if !reflect.DeepEqual(parsed.autoMembers, wantAuto) {
				t.Fatalf("%s auto members = %v, want %v", target, parsed.autoMembers, wantAuto)
			}
			for _, bad := range []string{"JP-bad", "SG-bad"} {
				if slices.Contains(parsed.autoMembers, bad) {
					t.Fatalf("%s leaked ineligible node %s into auto group: %v", target, bad, parsed.autoMembers)
				}
				if !slices.Contains(parsed.proxyMembers, bad) {
					t.Fatalf("%s missing manually selectable ineligible node %s in PROXY: %v", target, bad, parsed.proxyMembers)
				}
			}
			if parsed.autoRulePol != GroupAuto {
				t.Fatalf("%s auto rule policy = %q, want %q", target, parsed.autoRulePol, GroupAuto)
			}
			if parsed.finalPol != GroupProxy {
				t.Fatalf("%s final policy = %q, want %q", target, parsed.finalPol, GroupProxy)
			}
		})
	}
}

func TestAutoPoolEmptyAcrossFormats(t *testing.T) {
	items := autoPoolFixtureItems(true)
	lp := autoPoolFixturePlan()
	lay := lp.layout([]string{"HK-ok", "JP-bad", "US-ok", "SG-bad"}, items)
	if slices.ContainsFunc(lay.Groups, func(g group) bool { return g.Ref == "auto" || g.Name == GroupAuto }) {
		t.Fatalf("layout should omit %q when auto pool is empty: %+v", GroupAuto, lay.Groups)
	}
	for _, target := range contracts.SubscriptionFormats {
		if target == "base64" {
			continue
		}
		_, _, rep, err := RenderPlanDetailed(items, target, autoPoolFixturePlan())
		if err != nil || !slices.ContainsFunc(rep.Warnings, func(w RuleImpact) bool { return w.ID == "auto" && w.Reason == AutoPoolEmptyReason }) {
			t.Fatalf("%s: expected empty auto pool warning in report, got %+v %v", target, rep.Warnings, err)
		}
	}
	for _, target := range contracts.SubscriptionFormats {
		t.Run(target, func(t *testing.T) {
			p := autoPoolFixturePlan()
			body, _, err := RenderPlan(items, target, p)
			if err != nil {
				t.Fatalf("RenderPlan(%s) failed: %v", target, err)
			}
			parsed := parseRenderedFormat(t, target, body)
			if target == "base64" {
				if len(parsed.base64Nodes) != 4 {
					t.Fatalf("base64 expected 4 nodes, got %d: %v", len(parsed.base64Nodes), parsed.base64Nodes)
				}
				return
			}
			if parsed.hasAutoGroup || slices.Contains(parsed.allGroups, GroupAuto) {
				t.Fatalf("%s should omit %q when auto pool is empty; groups=%v\n%s", target, GroupAuto, parsed.allGroups, body)
			}
			if slices.Contains(parsed.proxyMembers, GroupAuto) {
				t.Fatalf("%s PROXY should not reference missing %q: %v", target, GroupAuto, parsed.proxyMembers)
			}
			for _, name := range []string{"HK-ok", "JP-bad", "US-ok", "SG-bad"} {
				if !slices.Contains(parsed.proxyMembers, name) {
					t.Fatalf("%s PROXY missing node %s: %v", target, name, parsed.proxyMembers)
				}
			}
			if parsed.autoRulePol != GroupProxy {
				t.Fatalf("%s auto rule policy = %q, want %q when auto pool is empty", target, parsed.autoRulePol, GroupProxy)
			}
			if parsed.finalPol != GroupProxy || !slices.Contains(parsed.allGroups, parsed.finalPol) {
				t.Fatalf("%s final policy = %q points to missing group (groups=%v)", target, parsed.finalPol, parsed.allGroups)
			}
		})
	}
}

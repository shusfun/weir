package subout

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/packages/contracts"
)

type parsedAirportGroups struct {
	groups        map[string][]string
	groupOrder    []string
	airportRule   string
	airportTarget string
}

func parseAirportOutput(t *testing.T, target string, body []byte) parsedAirportGroups {
	t.Helper()
	out := parsedAirportGroups{groups: map[string][]string{}}
	text := string(body)
	switch target {
	case "clash":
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
			out.groupOrder = append(out.groupOrder, g.Name)
			out.groups[g.Name] = g.Proxies
		}
		for _, r := range doc.Rules {
			parts := strings.Split(r, ",")
			if len(parts) >= 3 && parts[1] == "airport.example" {
				out.airportRule = strings.TrimSpace(parts[2])
			}
			if len(parts) >= 3 && parts[1] == "single-airport.example" {
				out.airportTarget = strings.TrimSpace(parts[2])
			}
		}
	case "singbox":
		var doc struct {
			Outbounds []struct {
				Type      string   `json:"type"`
				Tag       string   `json:"tag"`
				Outbounds []string `json:"outbounds"`
			} `json:"outbounds"`
			Route struct {
				Rules []struct {
					Domain   []string `json:"domain"`
					Outbound string   `json:"outbound"`
					Action   string   `json:"action"`
				} `json:"rules"`
			} `json:"route"`
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatalf("singbox json unmarshal failed: %v\n%s", err, text)
		}
		for _, ob := range doc.Outbounds {
			if ob.Type == "selector" || ob.Type == "urltest" {
				out.groupOrder = append(out.groupOrder, ob.Tag)
				out.groups[ob.Tag] = ob.Outbounds
			}
		}
		for _, r := range doc.Route.Rules {
			pol := r.Outbound
			if r.Action == "reject" {
				pol = "REJECT"
			}
			if slices.Contains(r.Domain, "airport.example") {
				out.airportRule = pol
			}
			if slices.Contains(r.Domain, "single-airport.example") {
				out.airportTarget = pol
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
				out.groupOrder = append(out.groupOrder, g.Name)
				out.groups[g.Name] = g.Policies
			}
		}
		for _, entry := range doc.Rules {
			for _, r := range entry {
				if r.Match == "airport.example" {
					out.airportRule = r.Policy
				}
				if r.Match == "single-airport.example" {
					out.airportTarget = r.Policy
				}
			}
		}
	case "surge", "loon", "shadowrocket":
		section := ""
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = line
				continue
			}
			if line == "" {
				continue
			}
			switch section {
			case "[Proxy Group]":
				name, rest, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				name = strings.TrimSpace(name)
				parts := strings.Split(rest, ",")
				var members []string
				for i := 1; i < len(parts); i++ {
					part := strings.TrimSpace(parts[i])
					if strings.Contains(part, "=") {
						break
					}
					members = append(members, part)
				}
				out.groupOrder = append(out.groupOrder, name)
				out.groups[name] = members
			case "[Rule]":
				parts := strings.Split(line, ",")
				if len(parts) >= 3 && strings.TrimSpace(parts[1]) == "airport.example" {
					out.airportRule = strings.TrimSpace(parts[2])
				}
				if len(parts) >= 3 && strings.TrimSpace(parts[1]) == "single-airport.example" {
					out.airportTarget = strings.TrimSpace(parts[2])
				}
			}
		}
	case "quanx":
		section := ""
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = line
				continue
			}
			if line == "" {
				continue
			}
			switch section {
			case "[policy]":
				_, rest, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				parts := strings.Split(rest, ",")
				name := strings.TrimSpace(parts[0])
				var members []string
				for i := 1; i < len(parts); i++ {
					part := strings.TrimSpace(parts[i])
					if strings.Contains(part, "=") {
						break
					}
					members = append(members, part)
				}
				out.groupOrder = append(out.groupOrder, name)
				out.groups[name] = members
			case "[filter_local]":
				parts := strings.Split(line, ",")
				if len(parts) >= 3 && strings.TrimSpace(parts[1]) == "airport.example" {
					out.airportRule = strings.TrimSpace(parts[2])
				}
				if len(parts) >= 3 && strings.TrimSpace(parts[1]) == "single-airport.example" {
					out.airportTarget = strings.TrimSpace(parts[2])
				}
			}
		}
	default:
		t.Fatalf("unexpected target %q", target)
	}
	return out
}

func TestAirportGroupAcrossSevenFormats(t *testing.T) {
	items := []Item{
		{Ref: "node:1", Type: "trojan", Link: "trojan://pass1@198.51.100.1:443?sni=a.example#VPS-1", Auto: true, Direct: true},
		{Ref: "node:2", Type: "trojan", Link: "trojan://pass2@198.51.100.2:443?sni=b.example#VPS-2", Auto: true, Direct: true},
		// 即使调用方误传 Auto=true，机场节点也不得进入自建「自动选择」。
		{Ref: "source:3", Type: "external:trojan", Link: "trojan://ap1@203.0.113.3:443?sni=c.example#Airport-Src", Auto: true, Direct: true},
		{Ref: "manual:4", Type: "external:trojan", Link: "trojan://ap2@203.0.113.4:443?sni=d.example#Airport-Man", Auto: true, Direct: true},
	}
	plan := &Plan{
		Groups: []contracts.ProxyGroup{
			{ID: 10, Name: "混编组", Kind: "select", Members: []string{"node:1", "source:3", "manual:4"}},
		},
		Custom: []Rule{
			{ID: "r-auto", Kind: "domain", Values: []string{"airport.example"}, Target: "airport-auto"},
			{ID: "r-one", Kind: "domain", Values: []string{"single-airport.example"}, Target: "source:3"},
		},
	}
	targets := []string{"clash", "singbox", "surge", "loon", "quanx", "shadowrocket", "egern"}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			b1, _, _, err := RenderPlanDetailed(items, target, plan)
			if err != nil {
				t.Fatalf("render %s failed: %v", target, err)
			}
			b2, _, _, err := RenderPlanDetailed(items, target, plan)
			if err != nil {
				t.Fatalf("second render %s failed: %v", target, err)
			}
			if !bytes.Equal(b1, b2) {
				t.Fatalf("%s output drifted across consecutive renders", target)
			}
			parsed := parseAirportOutput(t, target, b1)

			airportMembers, ok := parsed.groups[GroupAirportAuto]
			if !ok {
				t.Fatalf("%s missing %q group; groups=%v\n%s", target, GroupAirportAuto, parsed.groupOrder, string(b1))
			}
			wantAirport := []string{"Airport-Src", "Airport-Man"}
			if !reflect.DeepEqual(airportMembers, wantAirport) {
				t.Fatalf("%s %q members=%v, want %v", target, GroupAirportAuto, airportMembers, wantAirport)
			}

			autoMembers, ok := parsed.groups[GroupAuto]
			if !ok {
				t.Fatalf("%s missing %q group", target, GroupAuto)
			}
			for _, m := range autoMembers {
				if m == "Airport-Src" || m == "Airport-Man" {
					t.Fatalf("%s %q leaked airport member %q: %v", target, GroupAuto, m, autoMembers)
				}
			}
			wantAuto := []string{"VPS-1", "VPS-2"}
			if !reflect.DeepEqual(autoMembers, wantAuto) {
				t.Fatalf("%s %q members=%v, want %v", target, GroupAuto, autoMembers, wantAuto)
			}

			proxyMembers := parsed.groups[GroupProxy]
			autoIdx := slices.Index(proxyMembers, GroupAuto)
			airportIdx := slices.Index(proxyMembers, GroupAirportAuto)
			if autoIdx < 0 || airportIdx != autoIdx+1 {
				t.Fatalf("%s PROXY order mismatch: autoIdx=%d airportIdx=%d members=%v", target, autoIdx, airportIdx, proxyMembers)
			}

			customMembers := parsed.groups["混编组"]
			wantCustom := []string{"VPS-1", "Airport-Src", "Airport-Man"}
			if !reflect.DeepEqual(customMembers, wantCustom) {
				t.Fatalf("%s 混编组 members=%v, want %v", target, customMembers, wantCustom)
			}

			if parsed.airportRule != GroupAirportAuto {
				t.Fatalf("%s airport-auto rule policy=%q, want %q", target, parsed.airportRule, GroupAirportAuto)
			}
			if parsed.airportTarget != "Airport-Src" {
				t.Fatalf("%s source:3 rule policy=%q, want Airport-Src", target, parsed.airportTarget)
			}
		})
	}

	// Weir layout 检查
	names := []string{"VPS-1", "VPS-2", "Airport-Src", "Airport-Man"}
	weirGroups, weirRules := plan.Layout(names, items)
	var foundAirport, foundCustom bool
	for _, g := range weirGroups {
		if g.Name == GroupAirportAuto {
			foundAirport = true
			if g.Kind != "url-test" || !reflect.DeepEqual(g.MemberRefs, []string{"source:3", "manual:4"}) {
				t.Fatalf("weir airport group = %+v", g)
			}
		}
		if g.Name == GroupAuto && (slices.Contains(g.MemberRefs, "source:3") || slices.Contains(g.MemberRefs, "manual:4")) {
			t.Fatalf("weir auto group leaked airport node: %+v", g)
		}
		if g.Name == "混编组" {
			foundCustom = true
			if !reflect.DeepEqual(g.MemberRefs, []string{"node:1", "source:3", "manual:4"}) {
				t.Fatalf("weir custom group = %+v", g)
			}
		}
	}
	if !foundAirport || !foundCustom {
		t.Fatalf("weir layout missing groups: foundAirport=%v foundCustom=%v groups=%+v", foundAirport, foundCustom, weirGroups)
	}
	if !slices.ContainsFunc(weirRules, func(r contracts.WeirRule) bool {
		return r.Kind == "domain" && slices.Contains(r.Values, "airport.example") && r.Policy == GroupAirportAuto
	}) {
		t.Fatalf("weir rules missing airport-auto target: %+v", weirRules)
	}
}

func TestWithoutAirportNodesOmitsAirportGroup(t *testing.T) {
	items := []Item{
		{Ref: "node:1", Type: "trojan", Link: "trojan://pass1@198.51.100.1:443?sni=a.example#VPS-1", Auto: true, Direct: true},
		{Ref: "node:2", Type: "trojan", Link: "trojan://pass2@198.51.100.2:443?sni=b.example#VPS-2", Auto: true, Direct: true},
	}
	plan := &Plan{
		Custom: []Rule{
			{ID: "r-auto", Kind: "domain", Values: []string{"airport.example"}, Target: "airport-auto"},
		},
	}
	for _, target := range []string{"clash", "singbox", "surge", "loon", "quanx", "shadowrocket", "egern"} {
		b, _, report, err := RenderPlanDetailed(items, target, plan)
		if err != nil {
			t.Fatalf("render %s failed: %v", target, err)
		}
		parsed := parseAirportOutput(t, target, b)
		if _, exists := parsed.groups[GroupAirportAuto]; exists {
			t.Fatalf("%s must omit %q when no airport nodes exist", target, GroupAirportAuto)
		}
		if slices.Contains(parsed.groups[GroupProxy], GroupAirportAuto) {
			t.Fatalf("%s PROXY must not reference %q when omitted", target, GroupAirportAuto)
		}
		if parsed.airportRule != GroupProxy {
			t.Fatalf("%s airport-auto rule without airport nodes=%q, want %q", target, parsed.airportRule, GroupProxy)
		}
		if len(report.AffectedRules) != 1 || report.AffectedRules[0].ID != "r-auto" || report.AffectedRules[0].Reason != AirportPoolEmptyReason {
			t.Fatalf("%s report should record affected airport-auto rule with AirportPoolEmptyReason: %+v", target, report.AffectedRules)
		}
	}
}

func TestEmptyAirportPoolFallsBackToProxy(t *testing.T) {
	items := []Item{
		{Ref: "node:1", Type: "trojan", Link: "trojan://pass1@198.51.100.1:443?sni=a.example#VPS-1", Auto: true, Direct: true},
		{Ref: "node:2", Type: "trojan", Link: "trojan://pass2@198.51.100.2:443?sni=b.example#VPS-2", Auto: true, Direct: true},
	}
	targets := []string{"clash", "singbox", "surge", "loon", "quanx", "shadowrocket", "egern"}

	planWithRef := &Plan{
		Custom: []Rule{
			{ID: "r-auto", Kind: "domain", Values: []string{"airport.example"}, Target: "airport-auto"},
		},
	}
	for _, target := range targets {
		t.Run("with_ref/"+target, func(t *testing.T) {
			b, _, report, err := RenderPlanDetailed(items, target, planWithRef)
			if err != nil {
				t.Fatalf("render %s failed: %v", target, err)
			}
			parsed := parseAirportOutput(t, target, b)
			if parsed.airportRule != GroupProxy {
				t.Fatalf("%s airport-auto rule without airport nodes=%q, want %q", target, parsed.airportRule, GroupProxy)
			}
			if !slices.ContainsFunc(report.Warnings, func(w RuleImpact) bool {
				return w.ID == "airport-auto" && w.Name == GroupAirportAuto && w.Reason == AirportPoolEmptyReason
			}) {
				t.Fatalf("%s report.Warnings missing airport-auto warning: %+v", target, report.Warnings)
			}
			if len(report.AffectedRules) != 1 || report.AffectedRules[0].ID != "r-auto" || report.AffectedRules[0].Reason != AirportPoolEmptyReason {
				t.Fatalf("%s report.AffectedRules mismatch: %+v", target, report.AffectedRules)
			}
		})
	}

	t.Run("layout_direct", func(t *testing.T) {
		lay := planWithRef.layout([]string{"VPS-1", "VPS-2"}, items)
		if !slices.ContainsFunc(lay.Rules, func(r layoutRule) bool {
			return slices.Contains(r.Values, "airport.example") && r.Policy == GroupProxy
		}) {
			t.Fatalf("layout airport-auto rule without airport nodes did not fall back to %q: %+v", GroupProxy, lay.Rules)
		}
	})

	planWithoutRef := &Plan{
		Custom: []Rule{
			{ID: "r-proxy", Kind: "domain", Values: []string{"other.example"}, Target: "proxy"},
		},
	}
	for _, target := range targets {
		t.Run("without_ref/"+target, func(t *testing.T) {
			_, _, report, err := RenderPlanDetailed(items, target, planWithoutRef)
			if err != nil {
				t.Fatalf("render %s failed: %v", target, err)
			}
			if slices.ContainsFunc(report.Warnings, func(w RuleImpact) bool {
				return w.ID == "airport-auto"
			}) {
				t.Fatalf("%s report.Warnings must not contain airport-auto when unreferenced: %+v", target, report.Warnings)
			}
			if len(report.AffectedRules) != 0 {
				t.Fatalf("%s report.AffectedRules should be empty when unreferenced: %+v", target, report.AffectedRules)
			}
		})
	}
}

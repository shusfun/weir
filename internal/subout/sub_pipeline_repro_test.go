package subout

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestSub03SingboxFinalRejectPreserved(t *testing.T) {
	items := []Item{
		{Link: "trojan://p@198.51.100.1:443?sni=example.com#HK", Ref: "node:1", Direct: true, Auto: false},
	}
	p := &Plan{}
	lay := p.layout([]string{"HK"}, items)
	lay.Final = "REJECT"
	b, err := singboxLayout(items, p, lay)
	if err != nil {
		t.Fatalf("singboxLayout final=REJECT: %v", err)
	}
	var doc struct {
		Route struct {
			Final string           `json:"final"`
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Route.Final == GroupAuto {
		t.Fatalf("singbox silently rewrote REJECT final to %q: %s", GroupAuto, b)
	}
	hasRejectFinal := len(doc.Route.Rules) > 0 && doc.Route.Rules[len(doc.Route.Rules)-1]["action"] == "reject" && len(doc.Route.Rules[len(doc.Route.Rules)-1]) == 1
	if !hasRejectFinal {
		t.Fatalf("singbox final=reject missing catch-all reject rule: %s", b)
	}
}

func TestSub04SingboxPureUDPNotSetTCP(t *testing.T) {
	no := false
	items := []Item{
		{Link: "hysteria2://pw@198.51.100.1:443?sni=hy2.example.com#HY2", Ref: "node:1", Direct: true, Auto: true, UDP: &no},
		{Link: "tuic://03618a13-809f-4cbe-9a75-521f2e0b32a9:pw@198.51.100.2:443?sni=tuic.example.com#TUIC", Ref: "node:2", Direct: true, Auto: true, UDP: &no},
	}
	b, _, report, err := RenderPlanDetailed(items, "singbox", &Plan{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, ob := range doc.Outbounds {
		if (ob["type"] == "hysteria2" || ob["type"] == "tuic") && ob["network"] == "tcp" {
			t.Fatalf("pure UDP protocol %s must not have network=tcp: %+v", ob["type"], ob)
		}
	}
	if len(report.Warnings) < 2 {
		t.Fatalf("expected warnings for pure UDP protocols with UDP=false, got %+v", report.Warnings)
	}
}

func TestSub05LoonUDPAndQuanXTagPosition(t *testing.T) {
	no := false
	items := []Item{
		{Link: "ss://aes-256-gcm:secret@198.51.100.1:8388#SS1", Ref: "node:1", Direct: true, Auto: true, UDP: &no},
		{Link: "trojan://pw@198.51.100.2:443?sni=example.com#TR1", Ref: "node:2", Direct: true, Auto: true, UDP: &no},
	}
	loonBody, _, err := RenderPlan(items, "loon", &Plan{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(loonBody), "udp-relay=") || !strings.Contains(string(loonBody), "udp=false") {
		t.Fatalf("Loon must use udp=false per ADR 0010, got:\n%s", loonBody)
	}
	qxBody, _, err := RenderPlan(items, "quanx", &Plan{})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(qxBody), "\n") {
		if strings.Contains(line, "udp-relay=false") {
			tagIdx := strings.Index(line, "tag=")
			udpIdx := strings.Index(line, "udp-relay=false")
			if tagIdx >= 0 && udpIdx > tagIdx {
				t.Fatalf("QuanX udp-relay=false appeared after tag=: %s", line)
			}
		}
	}
}

func TestSub10SingboxShadowTLSTagDeduplicated(t *testing.T) {
	const clashTag = "trojan://pw@198.51.100.2:443?sni=example.com#A%20%C2%B7%20shadowtls"
	const ssShadow = "ss://aes-256-gcm:secret@198.51.100.1:443?plugin=shadow-tls%3Bhost%3Dwww.microsoft.com%3Bpassword%3Dpw%3Bversion%3D3#A"
	items := []Item{
		{Link: clashTag, Ref: "node:1", Direct: true, Auto: true},
		{Link: ssShadow, Ref: "node:2", Direct: true, Auto: true},
	}
	b, _, report, err := RenderPlanDetailed(items, "singbox", &Plan{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.ExcludedNodes) > 0 {
		t.Fatalf("unexpected excluded nodes: %+v", report.ExcludedNodes)
	}
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ob := range doc.Outbounds {
		tag, _ := ob["tag"].(string)
		if seen[tag] {
			t.Fatalf("duplicate sing-box outbound tag %q in:\n%s", tag, b)
		}
		seen[tag] = true
	}
}

func TestSub18PlanGroupNameDeduplicatedAndSingboxFallbackWarning(t *testing.T) {
	items := []Item{
		{Link: "trojan://p@198.51.100.1:443?sni=example.com#HK", Ref: "node:1", Direct: true, Auto: true},
	}
	p := &Plan{
		Groups: []contracts.ProxyGroup{
			{ID: 1, Name: "A,B", Kind: "select", Members: []string{"node:1"}},
			{ID: 2, Name: "A=B", Kind: "fallback", Members: []string{"node:1"}},
		},
	}
	_, _, report, err := RenderPlanDetailed(items, "singbox", p)
	if err != nil {
		t.Fatal(err)
	}
	lay := p.layout([]string{"HK"}, items)
	seen := map[string]bool{}
	for _, g := range lay.Groups {
		if seen[g.Name] {
			t.Fatalf("duplicate group name after CleanLabel: %q", g.Name)
		}
		seen[g.Name] = true
	}
	foundFallbackWarn := false
	for _, w := range report.Warnings {
		if strings.Contains(w.Reason, "fallback") || strings.Contains(w.Reason, "主备") {
			foundFallbackWarn = true
		}
	}
	if !foundFallbackWarn {
		t.Fatalf("expected singbox fallback downgrade warning per ADR 0001, got %+v", report.Warnings)
	}
}

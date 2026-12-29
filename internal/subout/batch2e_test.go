package subout

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestBatch2EClashBypassOverrideScriptMarshalError(t *testing.T) {
	plan := &Plan{
		Custom: []Rule{
			{ID: "vpn", Kind: "domain", Values: []string{"vpn.corp.example"}, Target: "direct", Bypass: true},
			{ID: "lan", Kind: "ip_cidr", Values: []string{"10.88.0.0/16"}, Target: "direct", Bypass: true},
		},
	}
	boom := errors.New("marshal boom")
	call := 0
	if domains, cidrs, script, err := clashBypassOverrideScriptWith(plan, func(any) ([]byte, error) {
		call++
		return nil, boom
	}); !errors.Is(err, boom) || domains != nil || cidrs != nil || script != "" {
		t.Fatalf("domains marshal error = (%v, %v, %q, %v), want error", domains, cidrs, script, err)
	}
	call = 0
	if domains, cidrs, script, err := clashBypassOverrideScriptWith(plan, func(any) ([]byte, error) {
		call++
		if call == 2 {
			return nil, boom
		}
		return []byte(`["ok"]`), nil
	}); !errors.Is(err, boom) || domains != nil || cidrs != nil || script != "" {
		t.Fatalf("cidrs marshal error = (%v, %v, %q, %v), want error", domains, cidrs, script, err)
	}
}

func TestBatch2EUnknownTargetRoutesToProxyWithWarning(t *testing.T) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
	}
	plan := &Plan{
		Custom: []Rule{
			{ID: "legacy-rule", Kind: "domain_suffix", Values: []string{"legacy.example"}, Target: "legacy-unknown-target"},
		},
		IntervalSec: 1800,
	}

	lay := plan.layout([]string{"HK"}, items)
	var foundRule *layoutRule
	for i := range lay.Rules {
		if lay.Rules[i].ID == "legacy-rule" {
			foundRule = &lay.Rules[i]
			break
		}
	}
	if foundRule == nil || foundRule.Policy != GroupProxy {
		t.Fatalf("expected legacy rule routed to %s, got %+v", GroupProxy, foundRule)
	}
	if len(lay.Warnings) != 1 || lay.Warnings[0].ID != "legacy-rule" || !strings.Contains(lay.Warnings[0].Reason, "legacy-unknown-target") {
		t.Fatalf("expected warning for unknown target, got %+v", lay.Warnings)
	}

	body, _, report, err := RenderPlanDetailed(items, "clash", plan)
	if err != nil || len(body) == 0 {
		t.Fatalf("RenderPlanDetailed must not fail on legacy unknown target: len=%d err=%v", len(body), err)
	}
	if !slices.ContainsFunc(report.Warnings, func(w RuleImpact) bool { return w.ID == "legacy-rule" }) {
		t.Fatalf("RenderPlanDetailed report must carry the unknown target warning, got %+v", report.Warnings)
	}
}

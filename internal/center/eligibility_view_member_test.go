package center

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEligibilityViewContractMember(t *testing.T) {
	fx := setupEligibilityViewFixture(t)

	allowedReasons := map[string]bool{
		"未启用": true,
	}
	allowedWarnings := map[string]bool{
		"离线":        true,
		"本周期流量已用完":  true,
		"与中心同机":     true,
		"流量快用完":     true,
		"带宽偏低":      true,
		"晚高峰偏慢":     true,
		"速度偏慢":      true,
		"VPS 负载偏高":  true,
		"AI 线路延迟偏高": true,
	}
	digitRe := regexp.MustCompile(`\d`)
	assertMemberCleanList := func(label string, items []string, allowed map[string]bool) {
		t.Helper()
		for _, item := range items {
			if !allowed[item] {
				t.Errorf("%s contains unexpected value %q (not in fixed category set)", label, item)
			}
			if digitRe.MatchString(item) || strings.Contains(item, "ms") || strings.Contains(item, "%") || strings.Contains(item, "GB") {
				t.Errorf("%s leaks numeric/unit detail: %q", label, item)
			}
		}
	}

	// 1. 普通用户 GET /api/v1/proxy
	wMember := fx.member.do("GET", "/api/v1/proxy", nil, nil)
	if wMember.Code != 200 {
		t.Fatalf("member GET /api/v1/proxy = %d %s", wMember.Code, wMember.Body.String())
	}
	if fx.benchCalls[fx.gWarn.ID] != 1 {
		t.Errorf("GET /api/v1/proxy called gateEligibilityBatch %d times for warn gate, want 1", fx.benchCalls[fx.gWarn.ID])
	}
	memberBody := wMember.Body.String()
	for _, secret := range []string{fx.warnName, fx.warnIP, fx.offName, fx.offIP, fx.revName, fx.revIP} {
		if strings.Contains(memberBody, secret) {
			t.Errorf("member GET /api/v1/proxy leaked secret %q: %s", secret, memberBody)
		}
	}
	var memberView map[string]any
	if err := json.Unmarshal(wMember.Body.Bytes(), &memberView); err != nil {
		t.Fatalf("unmarshal member view: %v", err)
	}
	memberLines, _ := memberView["lines"].([]any)
	memberRanking, _ := memberView["ranking"].([]any)
	for _, raw := range memberLines {
		m := raw.(map[string]any)
		if _, has := m["gate_id"]; has {
			t.Errorf("member lines leaked gate_id: %+v", m)
		}
		assertMemberCleanList("member line reasons", readEligibilityStrings(t, m, "reasons"), allowedReasons)
		assertMemberCleanList("member line warnings", readEligibilityStrings(t, m, "warnings"), allowedWarnings)
	}
	for _, raw := range memberRanking {
		m := raw.(map[string]any)
		if _, has := m["gate_id"]; has {
			t.Errorf("member ranking leaked gate_id: %+v", m)
		}
		assertMemberCleanList("member ranking reasons", readEligibilityStrings(t, m, "reasons"), allowedReasons)
		assertMemberCleanList("member ranking warnings", readEligibilityStrings(t, m, "warnings"), allowedWarnings)
	}

	wantWarnMember := []string{"与中心同机", "带宽偏低", "晚高峰偏慢"}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, memberLines, fx.warnRef), "warnings"); !slices.Equal(got, wantWarnMember) {
		t.Errorf("member line warn warnings = %v, want %v", got, wantWarnMember)
	}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, memberLines, fx.offlineRef), "warnings"); !slices.Equal(got, []string{"离线"}) {
		t.Errorf("member line offline warnings = %v, want [离线]", got)
	}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, memberLines, fx.revokedRef), "reasons"); !slices.Equal(got, []string{"未启用"}) {
		t.Errorf("member line revoked reasons = %v, want [未启用]", got)
	}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, memberRanking, fx.warnRef), "warnings"); !slices.Equal(got, wantWarnMember) {
		t.Errorf("member ranking warn warnings = %v, want %v", got, wantWarnMember)
	}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, memberRanking, fx.offlineRef), "warnings"); !slices.Equal(got, []string{"离线"}) {
		t.Errorf("member ranking offline warnings = %v, want [离线]", got)
	}
}

func TestEligibilityViewTableMember(t *testing.T) {
	for _, tc := range eligibilityViewTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			gotUR, gotUW := eligibilityView(tc.res, false, tc.active)
			if !slices.Equal(gotUR, tc.wantUserReasons) {
				t.Errorf("user reasons = %#v, want %#v", gotUR, tc.wantUserReasons)
			}
			if !slices.Equal(gotUW, tc.wantUserWarns) {
				t.Errorf("user warnings = %#v, want %#v", gotUW, tc.wantUserWarns)
			}
			if tc.wantUserReasons == nil && gotUR != nil {
				t.Errorf("user reasons expected nil for omitempty, got %#v", gotUR)
			}
			if tc.wantUserWarns == nil && gotUW != nil {
				t.Errorf("user warnings expected nil for omitempty, got %#v", gotUW)
			}
		})
	}
}

func TestEligibilityViewUsesStructuredRateFlags(t *testing.T) {
	res := gateEligibilityResult{
		Facts: gateEligibilityFacts{
			Online:            true,
			RateLimited:       true,
			RateLimitPeakDrop: true,
		},
	}
	gotR, gotW := eligibilityView(res, false, true)
	if gotR != nil {
		t.Errorf("reasons = %#v, want nil", gotR)
	}
	wantW := []string{"晚高峰偏慢"}
	if !slices.Equal(gotW, wantW) {
		t.Errorf("warnings = %#v, want %#v", gotW, wantW)
	}
}

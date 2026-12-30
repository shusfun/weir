package center

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestEligibilityViewContractAdmin(t *testing.T) {
	fx := setupEligibilityViewFixture(t)

	// 2. 管理员 GET /api/v1/proxy?user=<uid>
	adminView := mustJSON(t, fx.f.admin, "GET", "/api/v1/proxy?user="+itoa(fx.memberID), nil, 200)
	adminLines, _ := adminView["lines"].([]any)
	adminRanking, _ := adminView["ranking"].([]any)
	assertAdminWarnDetails := func(label string, got []string) {
		t.Helper()
		joined := strings.Join(got, "；")
		for _, want := range []string{"中心同机", "12.3 Mbps", "62.5%"} {
			if !strings.Contains(joined, want) {
				t.Errorf("%s warnings = %v, want substring %q", label, got, want)
			}
		}
	}
	assertAdminWarnDetails("admin line warn", readEligibilityStrings(t, findEligibilityByRef(t, adminLines, fx.warnRef), "warnings"))
	assertAdminWarnDetails("admin ranking warn", readEligibilityStrings(t, findEligibilityByRef(t, adminRanking, fx.warnRef), "warnings"))
	if got := readEligibilityStrings(t, findEligibilityByRef(t, adminLines, fx.offlineRef), "warnings"); !slices.Contains(got, "离线") {
		t.Errorf("admin line offline warnings = %v, want contain 离线", got)
	}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, adminLines, fx.revokedRef), "reasons"); !slices.Contains(got, "未启用（已撤销）") {
		t.Errorf("admin line revoked reasons = %v, want contain 未启用（已撤销）", got)
	}
	if got := readEligibilityStrings(t, findEligibilityByRef(t, adminRanking, fx.offlineRef), "warnings"); !slices.Contains(got, "离线") {
		t.Errorf("admin ranking offline warnings = %v, want contain 离线", got)
	}

	// 3. 管理员 GET /api/v1/admin/scenario/advisor
	wAdv := fx.f.admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
	if wAdv.Code != 200 {
		t.Fatalf("admin GET /api/v1/admin/scenario/advisor = %d %s", wAdv.Code, wAdv.Body.String())
	}
	var advisor map[string]any
	if err := json.Unmarshal(wAdv.Body.Bytes(), &advisor); err != nil {
		t.Fatalf("unmarshal advisor: %v", err)
	}
	byGate := map[int]map[string]any{}
	if assets, ok := advisor["assets"].([]any); ok {
		for _, raw := range assets {
			a, _ := raw.(map[string]any)
			if a["kind"] == "gate" {
				byGate[int(a["id"].(float64))] = a
			}
		}
	}
	assertAdminWarnDetails("advisor asset warn", readEligibilityStrings(t, byGate[fx.gWarn.ID], "warnings"))
	if got := readEligibilityStrings(t, byGate[fx.gOffline.ID], "warnings"); !slices.Contains(got, "离线") {
		t.Errorf("advisor asset offline warnings = %v, want contain 离线", got)
	}
}

func TestEligibilityViewTableAdmin(t *testing.T) {
	for _, tc := range eligibilityViewTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			gotAR, gotAW := eligibilityView(tc.res, true, tc.active)
			if !slices.Equal(gotAR, tc.wantAdminReasons) {
				t.Errorf("admin reasons = %#v, want %#v", gotAR, tc.wantAdminReasons)
			}
			if !slices.Equal(gotAW, tc.wantAdminWarns) {
				t.Errorf("admin warnings = %#v, want %#v", gotAW, tc.wantAdminWarns)
			}
			if tc.wantAdminReasons == nil && gotAR != nil {
				t.Errorf("admin reasons expected nil for omitempty, got %#v", gotAR)
			}
			if tc.wantAdminWarns == nil && gotAW != nil {
				t.Errorf("admin warnings expected nil for omitempty, got %#v", gotAW)
			}
		})
	}
}

package center

import (
	"strings"
	"testing"
	"time"
)

func TestCFAlertWiringInAlertConditions(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	rules := defaultAlertRules()
	now := time.Now().UTC()

	findCF := func(conds []alertCondition) []alertCondition {
		var out []alertCondition
		for _, c := range conds {
			if c.Kind == alertCFRangesStale {
				out = append(out, c)
			}
		}
		return out
	}

	assertListContainsCF := func(want bool) {
		t.Helper()
		items := mustJSON(t, admin, "GET", "/api/v1/admin/alerts", nil, 200)["items"].([]any)
		found := false
		for _, raw := range items {
			m := raw.(map[string]any)
			if m["kind"] == alertCFRangesStale {
				found = true
				break
			}
		}
		if found != want {
			t.Fatalf("GET /api/v1/admin/alerts contains %s = %v, want %v (items=%#v)", alertCFRangesStale, found, want, items)
		}
	}

	// 1. 刷新失败（从未成功）：alertConditions 产生活跃 warning，且 /api/v1/admin/alerts 可见。
	if err := s.writeCFRangesRecord(ctx, cfRangesRecord{
		FailedAt:  now.Add(-time.Minute),
		LastError: "upstream 500",
	}); err != nil {
		t.Fatal(err)
	}
	conds, err := s.alertConditions(ctx, now, rules)
	if err != nil {
		t.Fatal(err)
	}
	cfConds := findCF(conds)
	if len(cfConds) != 1 || cfConds[0].Severity != "warning" || cfConds[0].unknown || !strings.Contains(cfConds[0].Detail, "upstream 500") {
		t.Fatalf("failed state cf conditions = %+v", cfConds)
	}
	assertListContainsCF(true)

	// 2. 恢复：alertConditions 不再有活跃 cf.ranges_stale，且 /api/v1/admin/alerts 消失。
	if err := s.writeCFRangesRecord(ctx, cfRangesRecord{
		Source:    cfRangesSourceRemote,
		FetchedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	conds, err = s.alertConditions(ctx, now, rules)
	if err != nil {
		t.Fatal(err)
	}
	cfConds = findCF(conds)
	if len(cfConds) != 1 || cfConds[0].Severity != "" || cfConds[0].unknown {
		t.Fatalf("recovered state cf conditions = %+v, want cleared (Severity=\"\", unknown=false)", cfConds)
	}
	assertListContainsCF(false)

	// 3. 过期：超过 cfRangesStaleAfter 再次产生 warning。
	if err := s.writeCFRangesRecord(ctx, cfRangesRecord{
		Source:    cfRangesSourceRemote,
		FetchedAt: now.Add(-cfRangesStaleAfter - time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	conds, err = s.alertConditions(ctx, now, rules)
	if err != nil {
		t.Fatal(err)
	}
	cfConds = findCF(conds)
	if len(cfConds) != 1 || cfConds[0].Severity != "warning" || cfConds[0].unknown {
		t.Fatalf("stale state cf conditions = %+v, want warning", cfConds)
	}
	assertListContainsCF(true)
}

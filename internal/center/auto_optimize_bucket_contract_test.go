package center

import (
	"context"
	"testing"
	"time"
)

func TestAutoOptimizeOverviewAnd24hBucketContract(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
		return []poolGroupCount{}, nil
	}

	runs := []autoOptimizeRun{
		{ID: "auto-blocked", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusBlocked, Target: "gate:1", CreatedAt: now.Add(-1 * time.Minute)},
		{ID: "auto-shadow", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusShadowRecorded, Target: "gate:1", CreatedAt: now.Add(-2 * time.Minute)},
		{ID: "auto-applied", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied, Target: "gate:1", CreatedAt: now.Add(-3 * time.Minute)},
		{ID: "shadow-applied", Mode: autoOptimizeModeShadow, Status: autoOptimizeStatusApplied, Target: "gate:1", CreatedAt: now.Add(-4 * time.Minute)},
	}
	for _, r := range runs {
		rr := r
		if err := s.saveAutoOptimizeRun(ctx, &rr); err != nil {
			t.Fatal(err)
		}
	}

	body := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/overview", nil, 200)
	runsMap := body["runs"].(map[string]any)
	idSet := func(raw any) map[string]bool {
		out := map[string]bool{}
		for _, item := range raw.([]any) {
			out[item.(map[string]any)["id"].(string)] = true
		}
		return out
	}
	shadowIDs := idSet(runsMap["shadow"])
	execIDs := idSet(runsMap["executed"])

	if shadowIDs["auto-blocked"] || execIDs["auto-blocked"] {
		t.Fatalf("mode=auto,status=blocked must be excluded from both overview lists: shadow=%v executed=%v", shadowIDs, execIDs)
	}
	if !shadowIDs["auto-shadow"] || execIDs["auto-shadow"] {
		t.Fatalf("mode=auto,status=shadow_recorded must be only in shadow: shadow=%v executed=%v", shadowIDs, execIDs)
	}
	if !execIDs["auto-applied"] || shadowIDs["auto-applied"] {
		t.Fatalf("mode=auto,status=applied must be only in executed: shadow=%v executed=%v", shadowIDs, execIDs)
	}
	if !execIDs["shadow-applied"] || shadowIDs["shadow-applied"] {
		t.Fatalf("mode=shadow,status=applied must be only in executed: shadow=%v executed=%v", shadowIDs, execIDs)
	}

	counts := body["counts_24h"].(map[string]any)
	if counts["shadow"] != float64(1) || counts["applied"] != float64(2) || counts["blocked"] != float64(1) {
		t.Fatalf("overview counts_24h mismatch: %v", counts)
	}
	direct := summarizeAutoOptimizeRuns24h(runs, now)
	if direct.Shadow != 1 || direct.Applied != 2 || direct.Blocked != 1 {
		t.Fatalf("summarizeAutoOptimizeRuns24h mismatch: %+v", direct)
	}
}

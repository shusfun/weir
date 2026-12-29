package center

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func TestAutoOptimizeSettingsDefaultsValidateConflictCorrupted(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	def, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		t.Fatalf("autoOptimizeSettings default error: %v", err)
	}
	if def.Mode != "off" || def.HourlyLimit != 3 || def.TargetCooldownMinutes != 30 || def.CircuitThreshold != 2 || def.MinIndependentGates != 2 {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	if def.Revision == "" {
		t.Fatal("default revision must not be empty")
	}

	badCases := []struct {
		name string
		in   autoOptimizeSettings
	}{
		{"empty mode", autoOptimizeSettings{Mode: "", HourlyLimit: 3, TargetCooldownMinutes: 30, CircuitThreshold: 2, MinIndependentGates: 2}},
		{"unknown mode", autoOptimizeSettings{Mode: "yolo", HourlyLimit: 3, TargetCooldownMinutes: 30, CircuitThreshold: 2, MinIndependentGates: 2}},
		{"hourly low", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 0, TargetCooldownMinutes: 30, CircuitThreshold: 2, MinIndependentGates: 2}},
		{"hourly high", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 11, TargetCooldownMinutes: 30, CircuitThreshold: 2, MinIndependentGates: 2}},
		{"cooldown low", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 3, TargetCooldownMinutes: 4, CircuitThreshold: 2, MinIndependentGates: 2}},
		{"cooldown high", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 3, TargetCooldownMinutes: 1441, CircuitThreshold: 2, MinIndependentGates: 2}},
		{"threshold low", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 3, TargetCooldownMinutes: 30, CircuitThreshold: 0, MinIndependentGates: 2}},
		{"threshold high", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 3, TargetCooldownMinutes: 30, CircuitThreshold: 11, MinIndependentGates: 2}},
		{"gates low", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 3, TargetCooldownMinutes: 30, CircuitThreshold: 2, MinIndependentGates: 0}},
		{"gates high", autoOptimizeSettings{Mode: "shadow", HourlyLimit: 3, TargetCooldownMinutes: 30, CircuitThreshold: 2, MinIndependentGates: 11}},
	}
	for _, tc := range badCases {
		if _, err := validateAutoOptimizeSettings(tc.in); err == nil {
			t.Fatalf("case %s expected validation error", tc.name)
		} else {
			var inv autoOptimizeInvalidError
			if !errors.As(err, &inv) {
				t.Fatalf("case %s expected autoOptimizeInvalidError, got %T: %v", tc.name, err, err)
			}
		}
	}

	// Empty or stale revision must conflict.
	next := autoOptimizeSettings{
		Mode:                  "shadow",
		HourlyLimit:           5,
		TargetCooldownMinutes: 60,
		CircuitThreshold:      3,
		MinIndependentGates:   4,
	}
	if _, err := s.saveAutoOptimizeSettings(ctx, next, "", 1); !errors.Is(err, errAutoOptimizeConflict) {
		t.Fatalf("empty revision expected conflict, got %v", err)
	}
	if _, err := s.saveAutoOptimizeSettings(ctx, next, "stale-rev", 1); !errors.Is(err, errAutoOptimizeConflict) {
		t.Fatalf("stale revision expected conflict, got %v", err)
	}

	saved, err := s.saveAutoOptimizeSettings(ctx, next, def.Revision, 1)
	if err != nil {
		t.Fatalf("saveAutoOptimizeSettings failed: %v", err)
	}
	if saved.Mode != "shadow" || saved.Revision == def.Revision {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
	audits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.settings")).All(ctx)
	if err != nil || len(audits) != 1 {
		t.Fatalf("expected 1 settings audit, got %d (err=%v)", len(audits), err)
	}

	// Corrupted JSON (unknown field) must fail instead of falling back to defaults.
	if err := s.Store.Ent.Setting.Create().
		SetKey(autoOptimizeSettingKey).
		SetValue(map[string]any{"mode": "auto", "unknown_field": true}).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.autoOptimizeSettings(ctx); err == nil {
		t.Fatal("expected error when reading corrupted settings JSON")
	}
}

func TestAutoOptimizeQuotaCheck(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	def, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.saveAutoOptimizeSettings(ctx, autoOptimizeSettings{
		Mode:                  "auto",
		HourlyLimit:           3,
		TargetCooldownMinutes: 30,
		CircuitThreshold:      2,
		MinIndependentGates:   2,
	}, def.Revision, 1); err != nil {
		t.Fatal(err)
	}

	seed := func(id, mode, status, target string, at time.Time) {
		t.Helper()
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID:        id,
			Mode:      mode,
			Status:    status,
			Target:    target,
			CreatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Shadow and blocked records do not count toward quota or cooldown.
	seed("shadow-1", "shadow", "shadow_recorded", "gate:1", now.Add(-5*time.Minute))
	seed("blocked-1", "auto", "blocked", "gate:1", now.Add(-4*time.Minute))
	if err := s.autoOptimizeQuotaCheck(ctx, "gate:1", now); err != nil {
		t.Fatalf("shadow/blocked should not block, got %v", err)
	}

	// One applied run triggers target_cooldown for same target only.
	seed("auto-1", "auto", "applied", "gate:1", now.Add(-10*time.Minute))
	var blk *autoOptimizeBlock
	if err := s.autoOptimizeQuotaCheck(ctx, "gate:1", now); !errors.As(err, &blk) || blk.Code != "target_cooldown" {
		t.Fatalf("expected target_cooldown for gate:1, got %v", err)
	}
	if err := s.autoOptimizeQuotaCheck(ctx, "gate:2", now); err != nil {
		t.Fatalf("different target gate:2 should pass, got %v", err)
	}

	// Add 1 revoked + 1 applied (total 3 auto runs in 1h including revoked) -> hourly_limit.
	seed("auto-2", "auto", "revoked", "gate:2", now.Add(-15*time.Minute))
	seed("auto-3", "auto", "applied", "gate:3", now.Add(-20*time.Minute))
	if err := s.autoOptimizeQuotaCheck(ctx, "gate:9", now); !errors.As(err, &blk) || blk.Code != "hourly_limit" {
		t.Fatalf("expected hourly_limit (revoked counts), got %v", err)
	}

	// Unknown status and mode are rejected instead of silently ignored.
	if _, err := autoOptimizeCountsTowardQuota(autoOptimizeRun{Mode: "auto", Status: "bogus"}); err == nil {
		t.Fatal("expected error for unknown status in autoOptimizeCountsTowardQuota")
	}
	if _, err := autoOptimizeCountsTowardQuota(autoOptimizeRun{Mode: "bogus", Status: "applied"}); err == nil {
		t.Fatal("expected error for unknown mode in autoOptimizeCountsTowardQuota")
	}
	// Open circuit takes precedence over hourly_limit.
	if err := s.saveAutoOptimizeCircuit(ctx, autoOptimizeCircuitState{Open: true, Reason: "手动模拟熔断"}); err != nil {
		t.Fatal(err)
	}
	if err := s.autoOptimizeQuotaCheck(ctx, "gate:9", now); !errors.As(err, &blk) || blk.Code != "circuit_open" {
		t.Fatalf("expected circuit_open, got %v", err)
	}
}

func TestAutoOptimizeCircuitBreaker(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Default CircuitThreshold is 2.
	record := func(id, mode, status, reason string) {
		t.Helper()
		if err := s.recordAutoOptimizeOutcome(ctx, &autoOptimizeRun{
			ID:        id,
			Mode:      mode,
			Status:    status,
			Target:    "gate:1",
			Reason:    reason,
			CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Shadow / blocked do not move circuit.
	record("c-shadow", "shadow", "rolled_back", "影子不计")
	record("c-blocked", "auto", "blocked", "拦截不计")
	st, err := s.autoOptimizeCircuit(ctx)
	if err != nil || st.Open || st.ConsecutiveFailures != 0 {
		t.Fatalf("shadow/blocked moved circuit: %+v err=%v", st, err)
	}

	// 1st rolled_back -> count=1, still closed.
	record("c-rb-1", "auto", "rolled_back", "延迟变差")
	st, err = s.autoOptimizeCircuit(ctx)
	if err != nil || st.Open || st.ConsecutiveFailures != 1 {
		t.Fatalf("expected count=1 closed, got %+v err=%v", st, err)
	}

	// Interleaved applied resets consecutive failures to 0.
	record("c-ok", "auto", "applied", "")
	st, err = s.autoOptimizeCircuit(ctx)
	if err != nil || st.Open || st.ConsecutiveFailures != 0 {
		t.Fatalf("expected reset to 0 after applied, got %+v err=%v", st, err)
	}

	// Two consecutive rolled_back open circuit and write audit.
	record("c-rb-2", "auto", "rolled_back", "第一次")
	record("c-rb-3", "auto", "rolled_back", "第二次")
	st, err = s.autoOptimizeCircuit(ctx)
	if err != nil || !st.Open || st.ConsecutiveFailures != 2 || st.OpenedAt == nil || st.Reason == "" {
		t.Fatalf("expected open circuit after 2 rollbacks, got %+v err=%v", st, err)
	}
	audits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.circuit_open")).All(ctx)
	if err != nil || len(audits) != 1 {
		t.Fatalf("expected 1 circuit_open audit, got %d err=%v", len(audits), err)
	}

	// Reset clears state and writes audit.
	reset, err := s.resetAutoOptimizeCircuit(ctx, 7)
	if err != nil || reset.Open || reset.ConsecutiveFailures != 0 || reset.OpenedAt != nil || reset.Reason != "" {
		t.Fatalf("unexpected reset state: %+v err=%v", reset, err)
	}
	resetAudits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.circuit_reset")).All(ctx)
	if err != nil || len(resetAudits) != 1 {
		t.Fatalf("expected 1 circuit_reset audit, got %d err=%v", len(resetAudits), err)
	}

	// Single rollback_failed immediately opens circuit.
	record("c-rbf-1", "auto", "rollback_failed", "VPS 失联")
	st, err = s.autoOptimizeCircuit(ctx)
	if err != nil || !st.Open || st.LastRunID != "c-rbf-1" {
		t.Fatalf("expected immediate open on rollback_failed, got %+v err=%v", st, err)
	}

	// Unknown status is rejected instead of silently treated as no-op.
	if err := s.recordAutoOptimizeOutcome(ctx, &autoOptimizeRun{
		ID:        "c-unknown",
		Mode:      "auto",
		Status:    "bogus_status",
		Target:    "gate:1",
		CreatedAt: now,
	}); err == nil {
		t.Fatal("expected error for unknown status in recordAutoOptimizeOutcome")
	}
}

func TestAutoOptimizeRunCleanupAndIdleNoWrite(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Insert one 31-day-old record and 505 fresh records.
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:        "old-31d",
		Mode:      "shadow",
		Status:    "shadow_recorded",
		Target:    "gate:1",
		CreatedAt: now.Add(-31 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 505 {
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID:        fmt.Sprintf("run-%03d", i),
			Mode:      "shadow",
			Status:    "shadow_recorded",
			Target:    "gate:1",
			CreatedAt: now.Add(time.Duration(i-600) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	total, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(autoOptimizeRunKind)).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if total != 500 {
		t.Fatalf("expected 500 retained runs, got %d", total)
	}
	if _, err := s.loadAutoOptimizeRun(ctx, "old-31d"); !errors.Is(err, errAutoOptimizeRunNotFound) {
		t.Fatalf("expected 31-day-old run to be pruned, got %v", err)
	}

	// Ensure idle reads/quota checks produce zero writes.
	def, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.saveAutoOptimizeSettings(ctx, def, def.Revision, 1); err != nil {
		t.Fatal(err)
	}
	beforeRow, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(autoOptimizeSettingKey)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	beforeCount, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(autoOptimizeRunKind)).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	beforeAudits, err := s.Store.Ent.Audit.Query().Count(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.listAutoOptimizeRuns(ctx, 50); err != nil {
		t.Fatal(err)
	}
	if err := s.autoOptimizeQuotaCheck(ctx, "gate:1", now); err != nil {
		t.Fatal(err)
	}

	afterRow, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(autoOptimizeSettingKey)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	afterCount, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(autoOptimizeRunKind)).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	afterAudits, err := s.Store.Ent.Audit.Query().Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !afterRow.UpdatedAt.Equal(beforeRow.UpdatedAt) {
		t.Fatalf("idle read modified setting updated_at: %v -> %v", beforeRow.UpdatedAt, afterRow.UpdatedAt)
	}
	if afterCount != beforeCount || afterAudits != beforeAudits {
		t.Fatalf("idle read wrote rows: resources %d->%d audits %d->%d", beforeCount, afterCount, beforeAudits, afterAudits)
	}

	// Ensure context cancellation is not masked.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.listAutoOptimizeRuns(cancelled, 10); err == nil {
		t.Fatal("expected error on cancelled context")
	}
}

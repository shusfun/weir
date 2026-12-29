package center

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestGateStateCorruptMarksWarningAndPreservesOnCleanApply(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()
	now := time.Now()
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetLastSeenAt(now).
		SetConfigRevision(3).
		SetAppliedRevision(2).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{
		StateCorrupt: true,
		Error:        "已隔离为 state.json.corrupt-123，并以新计量纪元继续运行",
	})
	if code != 200 {
		t.Fatalf("agentState status=%d body=%s", code, body)
	}

	got, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if got.LastError != "" {
		t.Fatalf("expected LastError untouched, got %q", got.LastError)
	}
	if !strings.HasPrefix(got.StateCorruptReason, contracts.GateStateCorruptPrefix) || got.StateCorruptAt == nil {
		t.Fatalf("expected corrupt fields set, got reason=%q at=%v", got.StateCorruptReason, got.StateCorruptAt)
	}
	// Idempotent duplicate report must not fail or alter fields.
	prevAt := *got.StateCorruptAt
	code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		StateCorrupt: true,
		Error:        "已隔离为 state.json.corrupt-123，并以新计量纪元继续运行",
	})
	if code != 200 {
		t.Fatalf("dup agentState status=%d body=%s", code, body)
	}
	dup, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if dup.StateCorruptAt == nil || !dup.StateCorruptAt.Equal(prevAt) {
		t.Fatalf("duplicate corrupt report rewrote timestamp: %v -> %v", prevAt, dup.StateCorruptAt)
	}

	// Normal config apply receipt with empty Error must not clear state_corrupt_* fields.
	code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 3,
		Error:           "",
	})
	if code != 200 {
		t.Fatalf("normal agentState status=%d body=%s", code, body)
	}
	after, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if after.AppliedRevision != 3 {
		t.Fatalf("expected applied_revision=3, got %d", after.AppliedRevision)
	}
	if !strings.HasPrefix(after.StateCorruptReason, contracts.GateStateCorruptPrefix) || after.StateCorruptAt == nil {
		t.Fatalf("expected corrupt fields preserved after apply, got reason=%q at=%v", after.StateCorruptReason, after.StateCorruptAt)
	}
	stAfter := gateObjectStateAt(after, now)
	if stAfter.Status != "ok" || stAfter.Label != "在线" {
		t.Fatalf("expected ok/在线 after clean apply, got %+v", stAfter)
	}
	assertObjectStateWarning(t, stAfter, "gate_state_corrupt", "状态损坏")

	// A real non-empty apply error goes into LastError without clobbering state_corrupt_*.
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetConfigRevision(4).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 3,
		FailedRevision:  4,
		Error:           "port conflict",
	})
	if code != 200 {
		t.Fatalf("failed apply status=%d body=%s", code, body)
	}
	withErr, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if withErr.LastError != "port conflict" || !strings.HasPrefix(withErr.StateCorruptReason, contracts.GateStateCorruptPrefix) {
		t.Fatalf("expected LastError and StateCorruptReason independent, got last_error=%q corrupt=%q", withErr.LastError, withErr.StateCorruptReason)
	}
	view := s.gateView(withErr)
	if view["state_corrupt_reason"] != withErr.StateCorruptReason || view["state_corrupt_at"] == nil {
		t.Fatalf("expected gateView to expose state_corrupt_* fields, got %v", view)
	}
}

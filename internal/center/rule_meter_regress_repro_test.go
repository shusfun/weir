package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func TestRuleMeterRegressionAndClockRollbackDoNotStallBatch(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gate := s.Store.Ent.Gate.GetX(ctx, int(g.id))
	exit, err := s.directExit(ctx, s.Store.Ent, gate.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := s.Store.Ent.Node.Create().SetName("regress-node").SetGateID(gate.ID).SetExitID(exit.ID).SetKernel("xray").SetProtocol("vless").SetPort(31012).SaveX(ctx)
	r1 := s.Store.Ent.Route.Create().SetGateID(gate.ID).SetExitID(exit.ID).SetNodeID(n.ID).SetDomain("domain:regressed.test").SetPriority(1).SaveX(ctx)
	r2 := s.Store.Ent.Route.Create().SetGateID(gate.ID).SetExitID(exit.ID).SetNodeID(n.ID).SetDomain("domain:healthy.test").SetPriority(2).SaveX(ctx)

	path := "/api/v1/admin/gates/" + itoa(gate.ID) + "/routes"
	readBytes := func() (float64, float64) {
		t.Helper()
		view := mustJSON(t, admin, "GET", path, nil, 200)
		items := view["items"].([]any)
		var b1, b2 float64
		for _, raw := range items {
			item := raw.(map[string]any)
			id := int(item["id"].(float64))
			usage := item["usage"].(map[string]any)
			if usage["bytes"] == nil {
				continue
			}
			v := usage["bytes"].(float64)
			if id == r1.ID {
				b1 = v
			} else if id == r2.ID {
				b2 = v
			}
		}
		return b1, b2
	}

	baseTime := time.Now().UTC().Truncate(time.Second)
	// Round 1: establish baselines (r1=100, r2=200).
	rep := contracts.MeterReport{
		Protocol: 2, Epoch: "regress-ep", Seq: 1, Status: "fresh",
		Rules: []contracts.RuleMeterSample{
			{RuleID: int64(r1.ID), Engine: "xray", Up: 10, Down: 90, ObservedAt: baseTime, Status: "fresh"},
			{RuleID: int64(r2.ID), Engine: "xray", Up: 20, Down: 180, ObservedAt: baseTime, Status: "fresh"},
		},
	}
	if code, b := g.call("POST", "/api/v1/agent/meter", rep); code != 200 {
		t.Fatalf("round 1 failed: %d %s", code, b)
	}
	if b1, b2 := readBytes(); b1 != 100 || b2 != 200 {
		t.Fatalf("round 1 bytes = (%v, %v), want (100, 200)", b1, b2)
	}

	// Round 2: r1 counter regresses (Down 90 -> 5), r2 increases normally (Down 180 -> 230) with clock rolled back 2s.
	rep.Seq = 2
	rep.Rules[0] = contracts.RuleMeterSample{RuleID: int64(r1.ID), Engine: "xray", Up: 10, Down: 5, ObservedAt: baseTime.Add(time.Second), Status: "fresh"}
	rep.Rules[1] = contracts.RuleMeterSample{RuleID: int64(r2.ID), Engine: "xray", Up: 20, Down: 230, ObservedAt: baseTime.Add(-2 * time.Second), Status: "fresh"}
	if code, b := g.call("POST", "/api/v1/agent/meter", rep); code != 200 {
		t.Fatalf("round 2 must not fail batch: %d %s", code, b)
	}
	if seq := s.Store.Ent.Gate.GetX(ctx, gate.ID).MeterSeq; seq != 2 {
		t.Fatalf("gate meter seq = %d, want 2", seq)
	}
	if b1, b2 := readBytes(); b1 != 100 || b2 != 250 {
		t.Fatalf("round 2 bytes = (%v, %v), want (100, 250)", b1, b2)
	}
	// Verify r2 ObservedAt was clamped to max(old, new) = baseTime.
	r2Key := itoa(gate.ID) + ":xray:" + itoa(r2.ID)
	r2Row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(ruleMeterKind), resource.KeyEQ(r2Key)).OnlyX(ctx)
	var r2Base ruleBaseline
	if err := decodeResource(r2Row, &r2Base); err != nil {
		t.Fatal(err)
	}
	if !r2Base.Sample.ObservedAt.Equal(baseTime) {
		t.Fatalf("r2 observed_at moved backwards: got %s, want %s", r2Base.Sample.ObservedAt, baseTime)
	}
	// Verify r1 baseline was reset to the new value with status marked reset.
	r1Key := itoa(gate.ID) + ":xray:" + itoa(r1.ID)
	r1Row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(ruleMeterKind), resource.KeyEQ(r1Key)).OnlyX(ctx)
	var r1Base ruleBaseline
	if err := decodeResource(r1Row, &r1Base); err != nil {
		t.Fatal(err)
	}
	if r1Base.Sample.Down != 5 || r1Base.Sample.Status != "reset" {
		t.Fatalf("r1 baseline not reset properly: %+v", r1Base)
	}

	// Round 3: r1 grows from reset baseline (Down 5 -> 25 => +20), r2 grows +10.
	rep.Seq = 3
	rep.Rules[0] = contracts.RuleMeterSample{RuleID: int64(r1.ID), Engine: "xray", Up: 10, Down: 25, ObservedAt: baseTime.Add(2 * time.Second), Status: "fresh"}
	rep.Rules[1] = contracts.RuleMeterSample{RuleID: int64(r2.ID), Engine: "xray", Up: 20, Down: 240, ObservedAt: baseTime.Add(2 * time.Second), Status: "fresh"}
	if code, b := g.call("POST", "/api/v1/agent/meter", rep); code != 200 {
		t.Fatalf("round 3 failed: %d %s", code, b)
	}
	if b1, b2 := readBytes(); b1 != 120 || b2 != 260 {
		t.Fatalf("round 3 bytes = (%v, %v), want (120, 260)", b1, b2)
	}
}

package center

import (
	"testing"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
)

func TestEdgePoolIdleRefreshDoesNotBumpConfigRevision(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	db := s.Store.Ent

	pool := db.EdgePool.Create().SetName("idle-rev-pool").SaveX(ctx)
	direct, err := s.directExit(ctx, db, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	db.Node.Create().
		SetName("idle-edge-node").
		SetGateID(int(g.id)).
		SetExitID(direct.ID).
		SetKernel("xray").
		SetProtocol("vless").
		SetNetwork("ws").
		SetSecurity("tls").
		SetPort(2053).
		SetEdgeMode("edge+direct").
		SetEdgePoolID(pool.ID).
		SaveX(ctx)

	gateRev0 := db.Gate.GetX(ctx, int(g.id)).ConfigRevision
	auditCount0 := db.Audit.Query().Where(audit.ActionEQ("config.revision"), audit.TargetEQ("gate:"+itoa(int(g.id)))).CountX(ctx)

	// Two consecutive refreshes with 0 effective candidates must NOT bump ConfigRevision or write config.revision audits.
	for i := 0; i < 2; i++ {
		if err := s.afterEdgePoolMutation(ctx, pool.ID); err != nil {
			t.Fatalf("idle refresh %d failed: %v", i+1, err)
		}
	}
	if got := db.Gate.GetX(ctx, int(g.id)).ConfigRevision; got != gateRev0 {
		t.Fatalf("idle 0->0 refresh bumped Gate.ConfigRevision: got %d, want %d", got, gateRev0)
	}
	if got := db.Audit.Query().Where(audit.ActionEQ("config.revision"), audit.TargetEQ("gate:"+itoa(int(g.id)))).CountX(ctx); got != auditCount0 {
		t.Fatalf("idle 0->0 refresh emitted config.revision audit: got %d, want %d", got, auditCount0)
	}

	// Effective candidates change 0 -> 1: MUST bump ConfigRevision once.
	db.EdgeCandidate.Create().
		SetPoolID(pool.ID).
		SetCode("a0010001").
		SetAddr("104.16.1.1").
		SetPort(443).
		SetLabel("c1").
		SetState(edgecandidate.StateActive).
		SaveX(ctx)
	if err := s.afterEdgePoolMutation(ctx, pool.ID); err != nil {
		t.Fatalf("0->1 refresh failed: %v", err)
	}
	if got := db.Gate.GetX(ctx, int(g.id)).ConfigRevision; got != gateRev0+1 {
		t.Fatalf("0->1 refresh ConfigRevision = %d, want %d", got, gateRev0+1)
	}

	// Repeating refresh with the exact same 1 effective candidate must NOT bump again.
	if err := s.afterEdgePoolMutation(ctx, pool.ID); err != nil {
		t.Fatalf("1->1 refresh failed: %v", err)
	}
	if got := db.Gate.GetX(ctx, int(g.id)).ConfigRevision; got != gateRev0+1 {
		t.Fatalf("1->1 refresh bumped Gate.ConfigRevision: got %d, want %d", got, gateRev0+1)
	}
	_ = admin
}

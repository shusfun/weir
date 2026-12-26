package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// Center side: a successful POST /agent/state after a failed revision must clear FailedRevision.
func TestAgentStateClearsFailedRevisionOnSuccess(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()

	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetConfigRevision(5).
		SetAppliedRevision(4).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 4,
		FailedRevision:  5,
		Error:           "boom",
	})
	if code != 200 {
		t.Fatalf("failed state = %d %s", code, body)
	}
	row, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if row.FailedRevision != 5 || row.LastError != "boom" {
		t.Fatalf("after failure: failed=%d err=%q", row.FailedRevision, row.LastError)
	}

	// Retry of revision 5 succeeds.
	code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 5,
		FailedRevision:  0,
		Error:           "",
	})
	if code != 200 {
		t.Fatalf("success state = %d %s", code, body)
	}
	row, err = s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	row.LastSeenAt = &now
	if row.FailedRevision != 0 || row.LastError != "" || gateObjectStateAt(row, now).Status != "ok" {
		t.Fatalf("expected cleared failure & ok status, got failed=%d err=%q state=%+v",
			row.FailedRevision, row.LastError, gateObjectStateAt(row, now))
	}
}

// Stale receipt must not overwrite a newer revision's LastError or FailedRevision.
func TestAgentStateStaleReceiptDoesNotOverwriteNewerLastError(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()

	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetConfigRevision(6).
		SetAppliedRevision(5).
		SetFailedRevision(6).
		SetLastError("new boom").
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// Stale success receipt for rev 4 arrives late.
	code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 4,
		FailedRevision:  0,
		Error:           "",
	})
	if code != 200 {
		t.Fatalf("stale state = %d %s", code, body)
	}
	row, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if row.LastError != "new boom" || row.FailedRevision != 6 {
		t.Fatalf("stale rev 4 receipt clobbered newer error: failed=%d err=%q", row.FailedRevision, row.LastError)
	}

	// Stale receipt for rev 5 (still older than failed rev 6) must also preserve rev 6 error.
	code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 5,
		FailedRevision:  0,
		Error:           "",
	})
	if code != 200 {
		t.Fatalf("rev 5 state = %d %s", code, body)
	}
	row, err = s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if row.LastError != "new boom" || row.FailedRevision != 6 {
		t.Fatalf("rev 5 receipt clobbered rev 6 error: failed=%d err=%q", row.FailedRevision, row.LastError)
	}

	// Delayed failure receipt for older rev 4 must not overwrite rev 6 error/failed revision.
	code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 4,
		FailedRevision:  4,
		Error:           "old boom",
	})
	if code != 200 {
		t.Fatalf("old fail state = %d %s", code, body)
	}
	row, err = s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if row.LastError != "new boom" || row.FailedRevision != 6 {
		t.Fatalf("stale rev 4 failure clobbered rev 6 error: failed=%d err=%q", row.FailedRevision, row.LastError)
	}
}

// Center side: compileGateConfig failure during agentPoll records redacted LastError once without spamming writes.
func TestAgentPollCompileFailureRecordsRedactedLastErrorOnce(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()

	// Create a broken node referencing a missing cert to trigger compileGateConfig failure.
	directExit, err := s.directExit(ctx, s.Store.Ent, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Ent.Node.Create().
		SetGateID(int(g.id)).
		SetExitID(directExit.ID).
		SetName("broken-node").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(24555).
		SetNetwork("tcp").
		SetSecurity("tls").
		SetCertID(999999).
		SetEnabled(true).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetConfigRevision(2).
		SetAppliedRevision(1).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	pollReq := contracts.AgentPoll{
		Protocol:       contracts.AgentProtocol,
		ConfigRevision: 1,
		Resources:      contracts.WorkerResources{Concurrency: 1},
	}
	code, body := g.call("POST", "/api/v1/agent/poll", pollReq)
	if code != 409 {
		t.Fatalf("expected 409 config_unavailable, got %d %s", code, body)
	}
	row1, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if row1.LastError == "" {
		t.Fatalf("expected compile failure recorded in LastError, got empty (resp=%s)", body)
	}

	// Second identical failure must not rewrite the gate row.
	code, body = g.call("POST", "/api/v1/agent/poll", pollReq)
	if code != 409 {
		t.Fatalf("second poll = %d %s", code, body)
	}
	row2, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if row2.LastError != row1.LastError {
		t.Fatalf("LastError changed unexpectedly: %q -> %q", row1.LastError, row2.LastError)
	}
}

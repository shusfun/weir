package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAgentStateDeduplicatesRepeatedFailureAudit(t *testing.T) {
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

	failState := contracts.GateState{
		AppliedRevision: 4,
		FailedRevision:  5,
		Error:           "xray config invalid",
	}
	for i := 0; i < 50; i++ {
		code, body := g.call("POST", "/api/v1/agent/state", failState)
		if code != 200 {
			t.Fatalf("attempt %d: status=%d body=%s", i+1, code, body)
		}
	}

	rows, err := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("gate.config.apply"), audit.TargetEQ(itoa(int(g.id)))).
		Order(ent.Asc(audit.FieldID)).
		All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("repeated identical failure wrote %d audit rows, want 1", len(rows))
	}
	if rows[0].Result != "failed" {
		t.Fatalf("audit result = %q, want failed", rows[0].Result)
	}

	row, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	row.LastSeenAt = &now
	if row.FailedRevision != 5 || row.LastError != "xray config invalid" {
		t.Fatalf("gate failure state lost: failed=%d err=%q", row.FailedRevision, row.LastError)
	}
	if st := gateObjectStateAt(row, now); st.Status != "failed" {
		t.Fatalf("gate object state = %+v, want failed", st)
	}
}

func TestAgentStateAuditDedupeTracksStateTransitions(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()

	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetConfigRevision(6).
		SetAppliedRevision(4).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// Failure on revision 5 (repeated twice).
	fail5 := contracts.GateState{AppliedRevision: 4, FailedRevision: 5, Error: "boom rev 5"}
	for i := 0; i < 2; i++ {
		if code, body := g.call("POST", "/api/v1/agent/state", fail5); code != 200 {
			t.Fatalf("fail5[%d] = %d %s", i, code, body)
		}
	}
	// New failure on revision 6 (repeated twice).
	fail6 := contracts.GateState{AppliedRevision: 4, FailedRevision: 6, Error: "boom rev 6"}
	for i := 0; i < 2; i++ {
		if code, body := g.call("POST", "/api/v1/agent/state", fail6); code != 200 {
			t.Fatalf("fail6[%d] = %d %s", i, code, body)
		}
	}
	// Recovery on revision 6.
	ok6 := contracts.GateState{AppliedRevision: 6, FailedRevision: 0, Error: ""}
	if code, body := g.call("POST", "/api/v1/agent/state", ok6); code != 200 {
		t.Fatalf("ok6 = %d %s", code, body)
	}

	rows, err := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("gate.config.apply"), audit.TargetEQ(itoa(int(g.id)))).
		Order(ent.Asc(audit.FieldID)).
		All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"failed", "failed", "ok"}
	if len(rows) != len(want) {
		got := make([]string, len(rows))
		for i, r := range rows {
			got[i] = r.Result
		}
		t.Fatalf("audit rows = %v (%d), want %v (%d)", got, len(rows), want, len(want))
	}
	for i, w := range want {
		if rows[i].Result != w {
			t.Fatalf("audit[%d].Result = %q, want %q", i, rows[i].Result, w)
		}
	}
}

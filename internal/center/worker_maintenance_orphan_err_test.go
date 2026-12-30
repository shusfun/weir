package center

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

func TestReconcileOrphanRunningActionsPropagatesGateActionGetError(t *testing.T) {
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()
	past := time.Now().UTC().Add(-time.Minute)

	a, err := s.Store.Ent.GateAction.Create().
		SetGateID(int(g.id)).
		SetKind(contracts.ActionLiveStart).
		SetPayload(map[string]any{"protocol": contracts.AgentProtocol}).
		SetStatus(gateaction.StatusRunning).
		SetExpiresAt(past).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req := taskqueue.Request{
		Kind:         contracts.ActionLiveStart,
		TraceID:      randomHex(16),
		Key:          "orphan-get-err:" + itoa(a.ID),
		Payload:      json.RawMessage(`{"seconds":10}`),
		Requirements: contracts.TaskRequirements{TargetGateID: int(g.id)},
		Candidates:   []int{int(g.id)},
		Deadline:     past,
		LegacyID:     a.ID,
	}
	rec, err := s.Store.Tasks.Enqueue(ctx, req, "sealed", past.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.WorkerTask.UpdateOneID(rec.Task.ID).
		SetStatus("succeeded").
		SetProjectionAfter(-1).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	wantErr := errors.New("simulated gateaction get failure")
	// Use a dedicated interceptor that fails GateAction.Get (after the initial list query).
	var calls int
	s.Store.Ent.GateAction.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(qctx context.Context, q ent.Query) (ent.Value, error) {
			calls++
			// Call 1 is the initial Query().Where(StatusRunning, ExpiresAtLT).All().
			// Fail the subsequent GateAction.Get(ctx, a.ID) call.
			if calls >= 2 {
				return nil, wantErr
			}
			return next.Query(qctx, q)
		})
	}))

	gotErr := s.reconcileOrphanRunningActions(ctx, time.Now().UTC())
	if !errors.Is(gotErr, wantErr) {
		t.Fatalf("reconcileOrphanRunningActions err = %v, want errors.Is(_, %v)", gotErr, wantErr)
	}
}

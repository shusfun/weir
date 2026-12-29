package center

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/packages/contracts"
)

func TestKernelEventsReadsDurableEventsAfterHotUserKVChurn(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gateID := int(pairFakeGate(t, admin).id)
	base := time.Now().UTC().Add(-24 * time.Hour)
	for batch := 0; batch < 120; batch++ {
		events := make([]contracts.KernelEvent, 40)
		for i := range events {
			events[i] = contracts.KernelEvent{At: base.Add(time.Duration(batch*40+i) * time.Second), Kernel: "xray", Kind: contracts.KernelEventHotUsersSucceeded}
		}
		if err := s.appendKernelEvents(ctx, gateID, int64(batch), "trace", events); err != nil {
			t.Fatal(err)
		}
	}
	for i, event := range []string{"crash", "recover"} {
		s.Store.Ent.GateEventRecord.Create().SetGateID(gateID).SetAt(time.Now().UTC().Add(time.Duration(i) * time.Second)).SetKernel("xray").SetEvent(event).SetRevision(9).SetReason(event + " reason").SetTraceID("durable-" + event).ExecX(ctx)
	}
	events := s.kernelEvents(ctx, gateID)
	if len(events) != 2+kernelEventLimit || events[len(events)-2]["kind"] != "crash" || events[len(events)-1]["kind"] != "recover" {
		t.Fatalf("durable kernel events missing after hot_users_succeeded churn: len=%d tail=%v", len(events), events[max(0, len(events)-3):])
	}
	if s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gateID)).CountX(ctx) != 2 {
		t.Fatal("hot_users_succeeded unexpectedly persisted")
	}
	encoded, err := json.Marshal(s.kernelEvents(ctx, gateID+100000))
	if err != nil || string(encoded) != "[]" {
		t.Fatalf("empty events encoded as %s, error %v", encoded, err)
	}
}

func TestValidAndPersistedHotUserKernelEvents(t *testing.T) {
	parallelTest(t)
	now := time.Now().UTC()
	if validKernelEvents([]contracts.KernelEvent{{At: now, Kernel: "xray", Kind: "hot_users"}}) {
		t.Fatal("legacy hot_users event kind must be rejected")
	}
	newEvents := []contracts.KernelEvent{
		{At: now.Add(-4 * time.Second), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersAttempted, Revision: 12},
		{At: now.Add(-3 * time.Second), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersSucceeded, Revision: 12},
		{At: now.Add(-2 * time.Second), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersFailed, Revision: 13, Reason: "status=500"},
		{At: now.Add(-1 * time.Second), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersFallback, Revision: 13, Reason: "unpatched_binary"},
	}
	if !validKernelEvents(newEvents) {
		t.Fatalf("expected new hot_users event kinds to be valid: %+v", newEvents)
	}
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gateID := int(pairFakeGate(t, admin).id)
	if err := s.appendKernelEvents(ctx, gateID, 13, "trace-hot", newEvents); err != nil {
		t.Fatal(err)
	}
	got := s.kernelEvents(ctx, gateID)
	if len(got) != 4 ||
		got[0]["kind"] != contracts.KernelEventHotUsersAttempted ||
		got[1]["kind"] != contracts.KernelEventHotUsersSucceeded ||
		got[2]["kind"] != contracts.KernelEventHotUsersFailed ||
		got[3]["kind"] != contracts.KernelEventHotUsersFallback {
		t.Fatalf("expected all 4 recent hot_users events returned in order, got %v", got)
	}
	if s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gateID)).CountX(ctx) != 2 {
		t.Fatal("attempted or succeeded unexpectedly persisted")
	}
}

func TestKernelEventsIncludesRecentHotUserEvents(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gateID := int(pairFakeGate(t, admin).id)
	now := time.Now().UTC().Truncate(time.Millisecond)
	disconnects := 2
	events := []contracts.KernelEvent{
		{At: now.Add(-25 * time.Hour), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersSucceeded, Reason: "expired-window"},
		{At: now.Add(-2 * time.Minute), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersSucceeded, Disconnects: &disconnects, Reason: "revoked"},
		{At: now.Add(-1 * time.Minute), Kernel: "sing-box", Kind: contracts.KernelEventHotUsersFailed, Reason: "status=500"},
	}
	if err := s.appendKernelEvents(ctx, gateID, 15, "trace-hot-merge", events); err != nil {
		t.Fatal(err)
	}
	got := s.kernelEvents(ctx, gateID)
	if len(got) != 2 {
		t.Fatalf("expected 2 recent events (succeeded + failed), got %d: %v", len(got), got)
	}
	if got[0]["kind"] != contracts.KernelEventHotUsersSucceeded || got[1]["kind"] != contracts.KernelEventHotUsersFailed {
		t.Fatalf("expected events sorted by time [hot_users_succeeded, hot_users_failed], got %v", got)
	}
	if got[0]["disconnects"] != disconnects {
		t.Fatalf("expected disconnects=%d preserved on hot_users_succeeded, got %#v (%T)", disconnects, got[0]["disconnects"], got[0]["disconnects"])
	}
	if _, hasPid := got[0]["pid"]; hasPid {
		t.Fatalf("expected nil pid omitted on hot_users_succeeded, got %v", got[0])
	}
	if got[0]["revision"] != int64(15) || got[0]["trace_id"] != "trace-hot-merge" || got[0]["reason"] != "revoked" {
		t.Fatalf("unexpected hot_users_succeeded fields: %#v", got[0])
	}
	if s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gateID)).CountX(ctx) != 1 {
		t.Fatal("hot_users_succeeded unexpectedly persisted")
	}
}

func TestKernelEventsIgnoresCorruptKV(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gateID := int(pairFakeGate(t, admin).id)
	s.Store.Ent.GateEventRecord.Create().SetGateID(gateID).SetAt(time.Now().UTC().Add(-time.Minute)).SetKernel("sing-box").SetEvent("recover").SetRevision(7).SetReason("ok").SetTraceID("durable-1").ExecX(ctx)
	if err := s.Store.KV.Set(ctx, "gate-kernel-events:"+itoa(gateID), "{broken-json", 0); err != nil {
		t.Fatal(err)
	}
	got := s.kernelEvents(ctx, gateID)
	if len(got) != 1 || got[0]["kind"] != "recover" {
		t.Fatalf("expected only durable event on corrupt KV, got %v", got)
	}
}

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
			events[i] = contracts.KernelEvent{At: base.Add(time.Duration(batch*40+i) * time.Second), Kernel: "xray", Kind: "hot_users"}
		}
		if err := s.appendKernelEvents(ctx, gateID, int64(batch), "trace", events); err != nil {
			t.Fatal(err)
		}
	}
	for i, event := range []string{"crash", "recover"} {
		s.Store.Ent.GateEventRecord.Create().SetGateID(gateID).SetAt(time.Now().UTC().Add(time.Duration(i) * time.Second)).SetKernel("xray").SetEvent(event).SetRevision(9).SetReason(event + " reason").SetTraceID("durable-" + event).ExecX(ctx)
	}
	events := s.kernelEvents(ctx, gateID)
	if len(events) != 2 || events[0]["kind"] != "crash" || events[1]["kind"] != "recover" {
		t.Fatalf("durable kernel events missing after hot_users churn: %v", events)
	}
	if s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gateID)).CountX(ctx) != 2 {
		t.Fatal("hot_users unexpectedly persisted")
	}
	encoded, err := json.Marshal(s.kernelEvents(ctx, gateID+100000))
	if err != nil || string(encoded) != "[]" {
		t.Fatalf("empty events encoded as %s, error %v", encoded, err)
	}
}

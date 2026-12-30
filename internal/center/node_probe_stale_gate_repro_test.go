package center

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

func TestNodeProbeReloadsGateAfterAcquiringSlot(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, s *Server, gid int)
	}{
		{
			name: "revoked_while_waiting_for_slot",
			mutate: func(t *testing.T, s *Server, gid int) {
				t.Helper()
				s.Store.Ent.Gate.UpdateOneID(gid).SetStatus(gate.StatusRevoked).ExecX(t.Context())
			},
		},
		{
			name: "offline_while_waiting_for_slot",
			mutate: func(t *testing.T, s *Server, gid int) {
				t.Helper()
				offline := time.Now().Add(-2 * gateOnlineTTL)
				s.Store.Ent.Gate.UpdateOneID(gid).SetLastSeenAt(offline).ExecX(t.Context())
				if err := s.Store.SetGateObservation(t.Context(), gid, store.GateObservation{SeenAt: offline}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "kernel_stopped_while_waiting_for_slot",
			mutate: func(t *testing.T, s *Server, gid int) {
				t.Helper()
				s.Store.Ent.Gate.UpdateOneID(gid).SetKernelsRunning(map[string]string{}).ExecX(t.Context())
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var entered atomic.Int32
			// Use onB (no background 50ms heartbeat simulator) so offline mutation stays deterministic.
			s, admin, _, target := probeConcurrencyFixture(t, 0, func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
				entered.Add(1)
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}, nil
			})
			release, err := s.nodeProbes.exec.acquire(t.Context(), target.ID, 0)
			if err != nil {
				t.Fatalf("acquire blocker slot: %v", err)
			}
			released := false
			t.Cleanup(func() {
				if !released {
					release()
				}
			})

			waiting := make(chan struct{}, 1)
			s.nodeProbes.exec.onWait = func(nodeID, _ int) {
				if nodeID == target.ID {
					select {
					case waiting <- struct{}{}:
					default:
					}
				}
			}
			job := startNodeTest(t, admin, target.ID)
			timer := time.NewTimer(3 * time.Second)
			defer timer.Stop()
			select {
			case <-waiting:
			case <-timer.C:
				j, _ := s.jobs.Get(job.ID)
				t.Fatalf("probe did not wait for slot: %+v", j)
			}

			tc.mutate(t, s, target.GateID)
			release()
			released = true

			res := finishNodeTest(t, s, job)
			if res.Status == "passed" || entered.Load() != 0 {
				t.Fatalf("stale gate dispatched after acquiring slot: entered=%d result=%+v", entered.Load(), res)
			}
			if !s.nodeProbes.exec.idle() {
				t.Fatal("probe slots leaked after rejected stale gate")
			}
		})
	}
}

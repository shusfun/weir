package center

import (
	"context"
	"testing"
	"time"
)

func TestCheckReachabilityAllIsolatedPerServer(t *testing.T) {
	parallelTest(t)
	s1, admin1, g1 := setupGate(t)
	s2, admin2, g2 := setupGate(t)
	followProbeRevisions(t, s1)
	followProbeRevisions(t, s2)

	n1 := mustJSON(t, admin1, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "skip_probe": true}, 200)
	n2 := mustJSON(t, admin2, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g2.id), "preset": "ss2022", "skip_probe": true}, 200)
	id1 := int(n1["id"].(float64))
	id2 := int(n2["id"].(float64))

	lockHeld := make(chan struct{})
	releaseLock := make(chan struct{})
	lockDone := make(chan struct{})
	go func() {
		defer close(lockDone)
		_ = s1.Store.Lock.Do(context.Background(), "internal-node-probes", func(context.Context) error {
			close(lockHeld)
			<-releaseLock
			return nil
		})
	}()
	t.Cleanup(func() {
		select {
		case <-releaseLock:
		default:
			close(releaseLock)
		}
		<-lockDone
	})

	<-lockHeld
	tenMin := time.Date(2026, 12, 22, 10, 10, 0, 0, time.UTC)

	// s1 starts CheckReachabilityAll and blocks waiting for its own internal-node-probes lock.
	s1.CheckReachabilityAll(t.Context(), tenMin)

	// s2 must NOT be blocked/skipped by s1's running reachability check.
	s2.CheckReachabilityAll(t.Context(), tenMin)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := s2.loadReach(t.Context(), id2); ok {
			close(releaseLock)
			<-lockDone
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	close(releaseLock)
	<-lockDone
	if _, ok := s1.loadReach(t.Context(), id1); ok {
		t.Log("s1 completed after release")
	}
	t.Fatalf("s2 node %d reachability was skipped while s1 held its lock", id2)
}

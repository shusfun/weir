package center

import (
	"context"
	"testing"
	"time"
)

// 没有后台协程时登记即同步执行；启动后多次登记合并，done 追上 requested，停止后协程退出。
func TestCredSyncerCoalesces(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	ctx := t.Context()
	seq, err := s.RequestCredSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st := s.credSyncStatus(); st.Done != seq || st.Requested != seq {
		t.Fatalf("inline sync status=%+v", st)
	}
	runCtx, stop := context.WithCancel(ctx)
	exited := make(chan struct{})
	go func() { s.runCredSync(runCtx); close(exited) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.creds.mu.Lock()
		started := s.creds.started
		s.creds.mu.Unlock()
		if started {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("syncer did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var last uint64
	for range 5 {
		if last, err = s.RequestCredSync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for {
		st := s.credSyncStatus()
		if st.Done == last {
			if st.Requested != last || st.LastError != "" {
				t.Fatalf("status=%+v", st)
			}
			break
		}
		if st.Done > last || time.Now().After(deadline) {
			t.Fatalf("sync did not catch up: %+v want %d", st, last)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("syncer goroutine leaked after stop")
	}
}

func TestSyncStatusOnlineOfflinePendingSplit(t *testing.T) {
	parallelTest(t)
	s, admin, onlineGate := setupGate(t)
	ctx := t.Context()
	offlineGate := pairFakeGate(t, admin)

	// Mark onlineGate pending & online; offlineGate pending & offline; plus a failed active online gate.
	s.Store.Ent.Gate.UpdateOneID(int(onlineGate.id)).SetConfigRevision(3).SetAppliedRevision(1).SetFailedRevision(3).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(offlineGate.id)).SetConfigRevision(2).SetAppliedRevision(0).SetLastSeenAt(time.Now().UTC().Add(-5 * time.Minute)).ExecX(ctx)

	st := mustJSON(t, admin, "GET", "/api/v1/admin/sync-status", nil, 200)
	if st["gates_pending"] != float64(1) {
		t.Fatalf("expected gates_pending=1 (online only), got %v", st)
	}
	if st["gates_offline_pending"] != float64(1) {
		t.Fatalf("expected gates_offline_pending=1, got %v", st)
	}
	if st["gates_failed"] != float64(1) {
		t.Fatalf("expected gates_failed=1, got %v", st)
	}
	offlineList := st["offline_pending_gates"].([]any)
	if len(offlineList) != 1 || offlineList[0].(map[string]any)["id"] != float64(offlineGate.id) {
		t.Fatalf("offline_pending_gates mismatch: %v", offlineList)
	}
}

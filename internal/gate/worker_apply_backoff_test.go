package gate

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestApplyBackoffGrowsMonotonicallyWithCapAndResets(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	b := newApplyBackoff(2*time.Second, 10*time.Second, func() time.Time { return now })
	cfg2 := contracts.GateConfig{Revision: 2}
	cfg3 := contracts.GateConfig{Revision: 3}

	if !b.allow(cfg2) {
		t.Fatal("initial apply must be allowed")
	}

	wantWaits := []time.Duration{
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		10 * time.Second,
		10 * time.Second,
	}
	for i, want := range wantWaits {
		got := b.recordFailure(cfg2)
		if got != want {
			t.Fatalf("failure %d: wait=%s, want %s", i+1, got, want)
		}
		if b.allow(cfg2) {
			t.Fatalf("failure %d: same revision must be blocked during backoff", i+1)
		}
		now = now.Add(got - time.Millisecond)
		if b.allow(cfg2) {
			t.Fatalf("failure %d: same revision allowed before backoff elapsed", i+1)
		}
		now = now.Add(time.Millisecond)
		if !b.allow(cfg2) {
			t.Fatalf("failure %d: same revision still blocked after backoff elapsed", i+1)
		}
	}

	// Receiving a new revision immediately resets backoff.
	b.recordFailure(cfg2)
	if !b.allow(cfg3) {
		t.Fatal("new revision must bypass backoff and reset state")
	}
	if got := b.recordFailure(cfg3); got != 2*time.Second {
		t.Fatalf("first failure after new revision wait=%s, want 2s", got)
	}

	// Explicit reset (after success) restores initial backoff.
	b.reset()
	if !b.allow(cfg3) {
		t.Fatal("apply must be allowed after reset")
	}
	if got := b.recordFailure(cfg3); got != 2*time.Second {
		t.Fatalf("first failure after reset wait=%s, want 2s", got)
	}
}

func TestWorkerLoopAppliesBackoffOnConfigRejection(t *testing.T) {
	var applyCalls atomic.Int32
	var stateCalls atomic.Int32
	var mu sync.Mutex
	var rev atomic.Int64
	rev.Store(2)
	var failedAt []time.Time

	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
		case "/apply":
			applyCalls.Add(1)
			if rev.Load() == 2 {
				_ = json.NewEncoder(w).Encode(ApplyResult{OK: false, Error: "invalid config"})
				return
			}
			_ = json.NewEncoder(w).Encode(ApplyResult{OK: true, Mode: contracts.ApplyRestart, PID: map[string]int{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gotApplied3 := make(chan struct{}, 1)

	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/poll":
			var req contracts.AgentPoll
			_ = json.NewDecoder(r.Body).Decode(&req)
			cur := rev.Load()
			reply := contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
			}
			if req.ConfigRevision < cur {
				reply.Config = &contracts.GateConfig{Revision: cur}
			}
			_ = json.NewEncoder(w).Encode(reply)
		case "/api/v1/agent/state":
			var st contracts.GateState
			_ = json.NewDecoder(r.Body).Decode(&st)
			stateCalls.Add(1)
			if st.FailedRevision == 2 {
				mu.Lock()
				failedAt = append(failedAt, time.Now())
				mu.Unlock()
			}
			if st.AppliedRevision == 3 && st.FailedRevision == 0 {
				select {
				case gotApplied3 <- struct{}{}:
				default:
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	a.workerSleep = func(ctx context.Context, _ time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		a.workerLoop(ctx)
	}()

	// 等到第一份「版本 2 失败」回执，再观察一个比轮询间隔长得多的窗口：默认 2 秒退避内不得重应用、重上报。
	// 以事件为起点而不是固定睡眠，负载高时应用变慢也不会误报。
	waitFirst := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(failedAt)
		mu.Unlock()
		if n > 0 || time.Now().After(waitFirst) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if got := applyCalls.Load(); got != 1 {
		cancel()
		<-done
		t.Fatalf("failed rev 2 applied %d times within 500ms, want 1 (missing backoff)", got)
	}
	// 只数「版本 2 失败」的回执：其它状态上报（如启动时的状态同步）与退避无关，按总数断言会在负载高时误报。
	mu.Lock()
	failedReports := len(failedAt)
	mu.Unlock()
	if failedReports != 1 {
		cancel()
		<-done
		t.Fatalf("failed rev 2 reported %d times within 500ms (all state reports %d), want 1", failedReports, stateCalls.Load())
	}

	// Advancing to revision 3 must reset backoff and apply promptly.
	rev.Store(3)
	select {
	case <-gotApplied3:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("rev 3 was not applied promptly after rev 2 backoff")
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(failedAt) != 1 {
		t.Fatalf("failedAt count = %d, want 1", len(failedAt))
	}
}

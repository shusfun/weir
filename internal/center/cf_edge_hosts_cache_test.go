package center

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/gate"
)

func TestCFEdgeHostsNotReadyDoesNotCacheEmpty(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	if err := s.saveCFCenterAccess(ctx, cfCenterAccess{
		Main: &cfCenterRecordState{Hostname: "panel.example.test", RecordID: "r1", Proxied: true},
	}); err != nil {
		t.Fatal(err)
	}
	s.invalidateCFEdge()

	// 模拟 store 尚未就绪。
	s.state.Lock()
	s.Config.Installed = false
	s.state.Unlock()

	hosts, err := s.cachedCFEdgeHosts(ctx)
	if err == nil || len(hosts) != 0 {
		t.Fatalf("while !ready: cachedCFEdgeHosts() = (%v, %v), want error and empty", hosts, err)
	}
	s.cfEdge.mu.Lock()
	loaded := s.cfEdge.hostsLoaded
	s.cfEdge.mu.Unlock()
	if loaded {
		t.Fatal("while !ready: hostsLoaded became true (empty list poisoned cache)")
	}

	// 立刻恢复 ready：下一次读取必须马上拿到真实 hosts，不得被 30 秒空缓存挡住。
	s.state.Lock()
	s.Config.Installed = true
	s.state.Unlock()

	hosts, err = s.cachedCFEdgeHosts(ctx)
	if err != nil {
		t.Fatalf("after ready: cachedCFEdgeHosts() err = %v", err)
	}
	if len(hosts) != 1 || hosts[0] != "panel.example.test" {
		t.Fatalf("after ready: hosts = %v, want [panel.example.test]", hosts)
	}
}

func TestCFEdgeHostsSingleflightBackoffAndRetention(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	var calls atomic.Int32
	var fail atomic.Bool
	entered := make(chan struct{})
	release := make(chan struct{})
	var blockOnce atomic.Bool

	s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
		n := calls.Add(1)
		if blockOnce.Load() && n == 1 {
			close(entered)
			<-release
		}
		if fail.Load() {
			return nil, errors.New("kv down")
		}
		return []string{"Panel.Example.Test."}, nil
	}
	s.invalidateCFEdge()

	// 预热。
	warm, err := s.cachedCFEdgeHosts(ctx)
	if err != nil || len(warm) != 1 || warm[0] != "panel.example.test" {
		t.Fatalf("warm cachedCFEdgeHosts() = (%v, %v)", warm, err)
	}

	// singleflight 合并并发刷新。
	s.cfEdge.mu.Lock()
	s.cfEdge.hostsAt = time.Now().Add(-cfEdgeHostsCacheTTL - time.Second)
	s.cfEdge.mu.Unlock()
	calls.Store(0)
	blockOnce.Store(true)

	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, e := s.cachedCFEdgeHosts(ctx)
			if e != nil || len(got) != 1 || got[0] != "panel.example.test" {
				errs <- errors.New("unexpected concurrent result")
			}
		}()
	}
	<-entered
	close(release)
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced hosts call, got %d", got)
	}

	// 刷新失败时保留旧快照并退避。
	blockOnce.Store(false)
	fail.Store(true)
	calls.Store(0)
	s.cfEdge.mu.Lock()
	s.cfEdge.hostsAt = time.Now().Add(-cfEdgeHostsCacheTTL - time.Second)
	s.cfEdge.mu.Unlock()

	for i := range 3 {
		got, e := s.cachedCFEdgeHosts(ctx)
		if e != nil || len(got) != 1 || got[0] != "panel.example.test" {
			t.Fatalf("call %d expected retained [panel.example.test], got (%v, %v)", i, got, e)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 hosts call during backoff window, got %d", got)
	}
}

func TestCFEdgeRefreshTotalTimeout(t *testing.T) {
	t.Run("gate_ip_directory_timeout", func(t *testing.T) {
		parallelTest(t)
		s, admin := newInstalledServer(t)
		ctx := t.Context()

		g := pairFakeGate(t, admin)
		s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetName("SlowGate").SetPublicHost("slow.example.test").SetStatus(gate.StatusActive).ExecX(ctx)
		s.invalidateGateIPDirectory()

		s.cfEdge.mu.Lock()
		s.cfEdge.refreshTimeout = 30 * time.Millisecond
		s.cfEdge.mu.Unlock()

		s.hooks.lookupPublicHost = func(lctx context.Context, _ string) ([]net.IP, error) {
			<-lctx.Done()
			return nil, lctx.Err()
		}

		start := time.Now()
		dir, known := s.gateIPDirectorySnapshot(ctx)
		elapsed := time.Since(start)
		if known || dir != nil {
			t.Fatalf("timed-out gate directory = (%+v, %v), want (nil, false)", dir, known)
		}
		if elapsed > time.Second {
			t.Fatalf("gate refresh did not respect total timeout: elapsed=%v", elapsed)
		}
		s.cfEdge.mu.Lock()
		retryAt := s.cfEdge.gateRetryAt
		s.cfEdge.mu.Unlock()
		if !retryAt.After(time.Now()) {
			t.Fatalf("expected backoff after timeout, retryAt=%v", retryAt)
		}
	})

	t.Run("edge_hosts_timeout", func(t *testing.T) {
		parallelTest(t)
		s, _ := newInstalledServer(t)
		ctx := t.Context()

		s.cfEdge.mu.Lock()
		s.cfEdge.refreshTimeout = 30 * time.Millisecond
		s.cfEdge.mu.Unlock()

		s.cfEdgeHostsFn = func(hctx context.Context) ([]string, error) {
			<-hctx.Done()
			return nil, hctx.Err()
		}
		s.invalidateCFEdge()

		start := time.Now()
		hosts, err := s.cachedCFEdgeHosts(ctx)
		elapsed := time.Since(start)
		if err == nil || len(hosts) != 0 {
			t.Fatalf("timed-out hosts = (%v, %v), want error and empty", hosts, err)
		}
		if elapsed > time.Second {
			t.Fatalf("hosts refresh did not respect total timeout: elapsed=%v", elapsed)
		}
		s.cfEdge.mu.Lock()
		retryAt := s.cfEdge.hostsRetryAt
		s.cfEdge.mu.Unlock()
		if !retryAt.After(time.Now()) {
			t.Fatalf("expected backoff after timeout, retryAt=%v", retryAt)
		}
	})
}

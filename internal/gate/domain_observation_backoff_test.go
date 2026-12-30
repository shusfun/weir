package gate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestCountryFetchBackoffProgressionAndReset(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var hits atomic.Int32
	version := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	prefix := netip.MustParsePrefix("203.0.113.0/24")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(contracts.CountryNetworks{Built: version, Fetched: version, Prefixes: []netip.Prefix{prefix}})
	}))
	t.Cleanup(srv.Close)

	now := version
	client := &centerClient{http: srv.Client(), center: srv.URL, token: "fixture", until: now.Add(24 * time.Hour)}
	agent := &Agent{center: client}
	agent.domains.nowFn = func() time.Time { return now }
	cfg := contracts.GateConfig{Observers: map[string]contracts.ConnectionObserver{"fixture": {}}}

	// 1st failure -> 10s, 2nd -> 30s, 3rd -> 2m, 4th -> 10m, 5th -> 10m (cap).
	steps := []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for i, wait := range steps {
		before := hits.Load()
		agent.collectDomains(t.Context(), cfg, nil)
		agent.domains.fetchWG.Wait()
		if hits.Load() != before+1 {
			t.Fatalf("step %d: expected 1 fetch, before=%d after=%d", i+1, before, hits.Load())
		}
		// 1s before backoff expires: must not retry.
		now = now.Add(wait - time.Second)
		agent.collectDomains(t.Context(), cfg, nil)
		agent.domains.fetchWG.Wait()
		if hits.Load() != before+1 {
			t.Fatalf("step %d: retried too early before %v", i+1, wait)
		}
		// Advance to exact retry time for the next loop iteration.
		now = now.Add(time.Second)
	}

	// Recover -> resets failure counter and schedules next fetch in 6h.
	fail.Store(false)
	before := hits.Load()
	agent.collectDomains(t.Context(), cfg, nil)
	agent.domains.fetchWG.Wait()
	if hits.Load() != before+1 {
		t.Fatalf("expected recovery fetch, before=%d after=%d", before, hits.Load())
	}
	if !agent.domains.Fetched.Equal(version) || !agent.domains.Prefixes[24][prefix.Addr()] {
		t.Fatal("expected prefixes applied after recovery")
	}
	// Inside 6h window: must not fetch.
	now = now.Add(6*time.Hour - time.Second)
	agent.collectDomains(t.Context(), cfg, nil)
	agent.domains.fetchWG.Wait()
	if hits.Load() != before+1 {
		t.Fatal("retried before 6h refresh interval after success")
	}
	// Next failure after 6h must start back at 10s (not 10m).
	fail.Store(true)
	now = now.Add(time.Second)
	agent.collectDomains(t.Context(), cfg, nil)
	agent.domains.fetchWG.Wait()
	if hits.Load() != before+2 {
		t.Fatal("expected refresh at 6h")
	}
	now = now.Add(10*time.Second - time.Second)
	agent.collectDomains(t.Context(), cfg, nil)
	agent.domains.fetchWG.Wait()
	if hits.Load() != before+2 {
		t.Fatal("retried before 10s after reset")
	}
	now = now.Add(time.Second)
	agent.collectDomains(t.Context(), cfg, nil)
	agent.domains.fetchWG.Wait()
	if hits.Load() != before+3 {
		t.Fatal("did not retry at 10s after reset")
	}
}

func TestCountryFetchDoesNotHoldAgentMuAndIsBounded(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var hits atomic.Int32
	version := time.Now().UTC().Truncate(time.Second)
	prefix := netip.MustParsePrefix("203.0.113.0/24")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(entered)
		}
		<-release
		_ = json.NewEncoder(w).Encode(contracts.CountryNetworks{Built: version, Fetched: version, Prefixes: []netip.Prefix{prefix}})
	}))
	t.Cleanup(srv.Close)

	client := &centerClient{http: srv.Client(), center: srv.URL, token: "fixture", until: time.Now().Add(time.Hour)}
	agent := &Agent{center: client}
	cfg := contracts.GateConfig{Observers: map[string]contracts.ConnectionObserver{"fixture": {}}}

	agent.mu.Lock()
	agent.collectDomains(t.Context(), cfg, nil)
	agent.mu.Unlock()

	<-entered
	// Another goroutine must be able to acquire agent.mu immediately while the fetch is blocked.
	acquired := make(chan bool, 1)
	go func() {
		ok := agent.mu.TryLock()
		if ok {
			agent.mu.Unlock()
		}
		acquired <- ok
	}()
	if !<-acquired {
		t.Fatal("agent.mu was blocked while country fetch was in flight")
	}

	// Second collectDomains while in-flight must not start another request.
	agent.mu.Lock()
	agent.collectDomains(t.Context(), cfg, nil)
	agent.mu.Unlock()
	if hits.Load() != 1 {
		t.Fatalf("expected at most 1 concurrent fetch, got %d", hits.Load())
	}

	close(release)
	agent.domains.fetchWG.Wait()
	if !agent.domains.Fetched.Equal(version) || !agent.domains.Prefixes[24][prefix.Addr()] {
		t.Fatal("expected snapshot applied after background fetch finished")
	}
}

func TestCountryFetchExitsOnContextCancel(t *testing.T) {
	entered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	client := &centerClient{http: srv.Client(), center: srv.URL, token: "fixture", until: time.Now().Add(time.Hour)}
	agent := &Agent{center: client}
	cfg := contracts.GateConfig{Observers: map[string]contracts.ConnectionObserver{"fixture": {}}}

	ctx, cancel := context.WithCancel(t.Context())
	agent.mu.Lock()
	agent.collectDomains(ctx, cfg, nil)
	agent.mu.Unlock()

	<-entered
	cancel()
	agent.domains.fetchWG.Wait()
}

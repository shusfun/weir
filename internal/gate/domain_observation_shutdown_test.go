package gate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestAgentRunWaitsForCountryFetchOnShutdown(t *testing.T) {
	entered := make(chan struct{})
	reqReturned := make(chan struct{})
	heartbeatDone := make(chan struct{})
	meterDone := make(chan struct{})
	var enteredOnce, returnedOnce, hbOnce, meterOnce sync.Once
	var requestReturned atomic.Bool

	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
		case "/apply":
			_ = json.NewEncoder(w).Encode(ApplyResult{OK: true, Mode: contracts.ApplyUnchanged, PID: map[string]int{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))

	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/country-networks":
			enteredOnce.Do(func() { close(entered) })
			<-r.Context().Done()
			requestReturned.Store(true)
			returnedOnce.Do(func() { close(reqReturned) })
		case "/api/v1/agent/heartbeat/v2":
			_ = json.NewEncoder(w).Encode(contracts.HeartbeatReply{HeartbeatProtocol: contracts.HeartbeatProtocol})
			hbOnce.Do(func() { close(heartbeatDone) })
		case "/api/v1/agent/meter":
			_ = json.NewEncoder(w).Encode(map[string]any{})
			meterOnce.Do(func() { close(meterDone) })
		case "/api/v1/agent/edge-obs":
			_ = json.NewEncoder(w).Encode([]contracts.EdgeObsBucketReport{})
		case "/api/v1/agent/poll":
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	})
	a.HeartbeatEvery = time.Hour
	a.MeterEvery = time.Hour
	a.EdgeObsEvery = time.Hour
	a.ClientGeoEvery = time.Hour
	a.ReportEvery = 1
	cfg := contracts.GateConfig{
		Revision:  1,
		Observers: map[string]contracts.ConnectionObserver{"fixture": {}},
	}
	a.st.Config = &cfg

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan error, 1)
	go func() {
		runDone <- a.Run(ctx)
	}()

	for name, ch := range map[string]<-chan struct{}{
		"country-networks": entered,
		"heartbeat":        heartbeatDone,
		"meter":            meterDone,
	} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			cancel()
			<-runDone
			t.Fatalf("Agent.Run never reached %s", name)
		}
	}

	// 持锁阻塞 fetchCountryNetworks 的 defer 收尾，确定性地暴露 Run 未等待 fetchWG。
	a.domains.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			a.domains.mu.Unlock()
		}
	}
	defer unlock()

	cancel()
	select {
	case <-reqReturned:
	case <-time.After(3 * time.Second):
		unlock()
		<-runDone
		t.Fatal("country-networks request did not return after Run context cancellation")
	}

	select {
	case <-runDone:
		t.Fatal("Agent.Run returned while fetchCountryNetworks was still running")
	case <-time.After(150 * time.Millisecond):
	}

	unlock()
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Agent.Run hung waiting for fetchCountryNetworks")
	}

	if !requestReturned.Load() {
		t.Fatal("expected country-networks request handler to have returned before Run exited")
	}
	a.domains.mu.Lock()
	inFlight := a.domains.inFlight
	failures := a.domains.Failures
	a.domains.mu.Unlock()
	if inFlight {
		t.Fatal("Agent.Run returned with domains.inFlight=true")
	}
	if failures != 1 {
		t.Fatalf("expected Failures=1 after canceled fetch, got %d", failures)
	}
}

func TestAgentRunExitsCleanlyWithoutObservers(t *testing.T) {
	pollStarted := make(chan struct{})
	var pollOnce sync.Once
	var countryHits atomic.Int32

	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
		case "/apply":
			_ = json.NewEncoder(w).Encode(ApplyResult{OK: true, Mode: contracts.ApplyUnchanged, PID: map[string]int{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))

	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/country-networks":
			countryHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case "/api/v1/agent/edge-obs":
			_ = json.NewEncoder(w).Encode([]contracts.EdgeObsBucketReport{})
		case "/api/v1/agent/poll":
			pollOnce.Do(func() { close(pollStarted) })
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	})
	a.HeartbeatEvery = time.Hour
	a.MeterEvery = time.Hour
	a.EdgeObsEvery = time.Hour
	a.ClientGeoEvery = time.Hour
	a.ReportEvery = 10
	cfg := contracts.GateConfig{Revision: 1}
	a.st.Config = &cfg

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan error, 1)
	go func() {
		runDone <- a.Run(ctx)
	}()

	select {
	case <-pollStarted:
	case <-time.After(3 * time.Second):
		cancel()
		<-runDone
		t.Fatal("Agent.Run never started polling")
	}

	cancel()
	select {
	case err := <-runDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Agent.Run hung on shutdown with no observers")
	}
	if got := countryHits.Load(); got != 0 {
		t.Fatalf("expected 0 country-networks requests with no observers, got %d", got)
	}
}

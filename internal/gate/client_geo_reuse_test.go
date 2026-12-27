package gate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/xray"
	"github.com/shusfun/weir/packages/contracts"
)

func TestClientGeoReusesStatsClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	port := portOf(t, srv.URL)
	addr := srv.Listener.Addr().String()
	defer xray.CloseStatsTransport(addr)

	a := &Agent{}
	defer a.closeStatsClients()

	var calls atomic.Int32
	factory := func(ctx context.Context, target, engine, service string) (*xray.GRPCStatsClient, error) {
		calls.Add(1)
		return a.getStatsClient(ctx, target, engine, service)
	}

	xc := &xrayGeoCollector{}
	cfg := contracts.GateConfig{
		Kernels: map[string]contracts.Kernel{"xray": {Version: "26.3.27"}},
		Drivers: map[string]string{"xray": "statsUserOnline: true"},
		Ports:   contracts.PortPlan{XrayStats: port},
	}

	now := time.Now().UTC()
	xc.collect(t.Context(), cfg, 100, nil, nil, nil, false, now, factory)
	xc.collect(t.Context(), cfg, 100, nil, nil, nil, false, now.Add(xrayRegularEvery+time.Second), factory)

	if calls.Load() != 2 {
		t.Fatalf("expected 2 factory invocations, got %d", calls.Load())
	}
	a.statsMu.Lock()
	clientCount := len(a.statsClients)
	cachedAddr := a.statsAddrs["xray\x00xray.app.stats.command.StatsService"]
	a.statsMu.Unlock()
	if clientCount != 1 {
		t.Fatalf("expected 1 cached stats client, got %d", clientCount)
	}
	if cachedAddr != addr {
		t.Fatalf("cached addr = %q, want %q", cachedAddr, addr)
	}

	// Simulate port change: cache must evict old address and retain only the new one.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv2.Close()
	addr2 := srv2.Listener.Addr().String()
	defer xray.CloseStatsTransport(addr2)
	cfg.Ports.XrayStats = portOf(t, srv2.URL)

	xc.collect(t.Context(), cfg, 100, nil, nil, nil, false, now.Add(2*(xrayRegularEvery+time.Second)), factory)
	a.statsMu.Lock()
	clientCount = len(a.statsClients)
	cachedAddr = a.statsAddrs["xray\x00xray.app.stats.command.StatsService"]
	a.statsMu.Unlock()
	if clientCount != 1 || cachedAddr != addr2 {
		t.Fatalf("expected cache updated to %q (count=1), got addr=%q count=%d", addr2, cachedAddr, clientCount)
	}

	a.closeStatsClients()
	a.statsMu.Lock()
	remaining := len(a.statsClients)
	a.statsMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 cached clients after closeStatsClients, got %d", remaining)
	}
}

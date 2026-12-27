package xray

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"testing"
	"time"
)

func TestGRPCStatsClientReusesTransportForSameAddr(t *testing.T) {
	addr, stop := startH2CStatsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		_, _ = w.Write(packGRPCMessage(marshalQueryStatsResponse(nil)))
		w.Header().Set("Grpc-Status", "0")
	})
	defer stop()
	defer CloseStatsTransport(addr)

	c1, err := NewGRPCStatsClient(context.Background(), addr)
	if err != nil {
		t.Fatalf("first client: %v", err)
	}
	c2, err := NewGRPCStatsClient(context.Background(), addr)
	if err != nil {
		t.Fatalf("second client: %v", err)
	}
	if c1.transport != c2.transport {
		t.Fatalf("expected reused transport for %s, got distinct instances (%p vs %p)", addr, c1.transport, c2.transport)
	}
	if _, err := c1.QueryTrafficStats(context.Background()); err != nil {
		t.Fatalf("first call: %v", err)
	}
	_ = c1.Close()
	if _, err := c2.QueryTrafficStats(context.Background()); err != nil {
		t.Fatalf("second call after c1.Close: %v", err)
	}
	_ = c2.Close()
}

func TestGRPCStatsClientQueryTrafficStatsTimeoutAndNoLeak(t *testing.T) {
	release := make(chan struct{})
	addr, stop := startH2CStatsServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	defer func() {
		close(release)
		stop()
		CloseStatsTransport(addr)
	}()

	client, err := NewGRPCStatsClient(context.Background(), addr)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	defer client.Close()

	// Use a short per-client timeout? Wait: verify the default client timeout itself.
	baseGoroutines := runtime.NumGoroutine()
	start := time.Now()
	// Give an external deadline larger than the internal RPC timeout so only
	// QueryTrafficStats's own timeout can trigger.
	outerCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = client.QueryTrafficStats(outerCtx)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error from stalled h2c server, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed >= 4500*time.Millisecond {
		t.Fatalf("expected internal timeout (<4.5s), took %v", elapsed)
	}
	var rpcErr *StatsRPCError
	if !errors.As(err, &rpcErr) || rpcErr.Stage == "" || rpcErr.Code != "timeout" {
		t.Fatalf("expected structured StatsRPCError with stage and code=timeout, got %T %v", err, err)
	}

	// Allow HTTP/2 stream teardown goroutines to settle.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseGoroutines+4 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseGoroutines+4 {
		t.Fatalf("goroutine leak after timeout: before=%d after=%d", baseGoroutines, after)
	}
}

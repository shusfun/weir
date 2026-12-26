package xray

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func startH2CStatsServer(t *testing.T, handler http.HandlerFunc) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Protocols: protos,
		Handler:   handler,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve h2c: %v", err)
		}
	}()
	return ln.Addr().String(), func() { _ = srv.Close() }
}

func TestGRPCStatsClientQueriesCounters(t *testing.T) {
	seed := []TrafficStat{
		{ScopeType: ScopeClient, ScopeKey: "user-a", Uplink: 111, Downlink: 222},
		{ScopeType: ScopeInbound, ScopeKey: "in-vless", Uplink: 33, Downlink: 44},
	}

	cases := []struct {
		name       string
		engine     string
		service    string
		wantEngine string
		wantPath   string
	}{
		{"default_xray", "", "", "xray", "/xray.app.stats.command.StatsService/QueryStats"},
		{"custom_engine_and_service", "singbox", "/v2ray.core.app.stats.command.StatsService/", "singbox", "/v2ray.core.app.stats.command.StatsService/QueryStats"},
		{"blank_service_falls_back", "singbox", "   ", "singbox", "/xray.app.stats.command.StatsService/QueryStats"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr, stop := startH2CStatsServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.wantPath {
					t.Errorf("path = %q, want %q", r.URL.Path, tc.wantPath)
					http.NotFound(w, r)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					http.Error(w, "read failed", http.StatusBadRequest)
					return
				}
				if !bytes.Contains(body, []byte(">>>traffic>>>")) {
					t.Errorf("missing traffic filter pattern in body %x", body)
					http.Error(w, "missing pattern", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				_, _ = w.Write(packGRPCMessage(marshalQueryStatsResponse(seed)))
				w.Header().Set("Grpc-Status", "0")
			})
			defer stop()

			var (
				client *GRPCStatsClient
				err    error
			)
			if tc.name == "default_xray" {
				client, err = NewGRPCStatsClient(context.Background(), addr)
			} else {
				client, err = NewGRPCStatsClientWithEngineAndService(context.Background(), addr, tc.engine, tc.service)
			}
			if err != nil {
				t.Fatalf("new client: %v", err)
			}
			defer client.Close()

			rows, err := client.QueryTrafficStats(context.Background())
			if err != nil {
				t.Fatalf("QueryTrafficStats: %v", err)
			}
			want := []TrafficStat{
				{Engine: tc.wantEngine, ScopeType: ScopeClient, ScopeKey: "user-a", Uplink: 111, Downlink: 222},
				{Engine: tc.wantEngine, ScopeType: ScopeInbound, ScopeKey: "in-vless", Uplink: 33, Downlink: 44},
			}
			if !reflect.DeepEqual(rows, want) {
				t.Fatalf("rows = %#v, want %#v", rows, want)
			}
		})
	}
}

func TestGRPCStatsClientOnlineRPCs(t *testing.T) {
	returnUnimpl := false
	var lastIPReq []byte

	addr, stop := startH2CStatsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		switch r.URL.Path {
		case "/xray.app.stats.command.StatsService/GetAllOnlineUsers":
			if returnUnimpl {
				w.Header().Set("Grpc-Status", "12")
				w.WriteHeader(http.StatusOK)
				return
			}
			_, _ = w.Write(packGRPCMessage(marshalOnlineUsersResponse([]string{"k1", "k2"})))
			w.Header().Set("Grpc-Status", "0")
		case "/xray.app.stats.command.StatsService/GetStatsOnlineIpList":
			lastIPReq, _ = io.ReadAll(r.Body)
			ips := map[string]int64{"192.0.2.10": 1700000001, "2001:db8::1": 1700000002}
			_, _ = w.Write(packGRPCMessage(marshalOnlineIPListResponse("user>>>k1>>>online", ips)))
			w.Header().Set("Grpc-Status", "0")
		default:
			http.NotFound(w, r)
		}
	})
	defer stop()

	client, err := NewGRPCStatsClient(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	users, err := client.GetAllOnlineUsers(context.Background())
	if err != nil || !reflect.DeepEqual(users, []string{"k1", "k2"}) {
		t.Fatalf("GetAllOnlineUsers = (%v, %v)", users, err)
	}

	ips, err := client.GetStatsOnlineIpList(context.Background(), "k1")
	if err != nil || len(ips) != 2 {
		t.Fatalf("GetStatsOnlineIpList = (%v, %v)", ips, err)
	}
	if !bytes.Contains(lastIPReq, []byte("user>>>k1>>>online")) {
		t.Fatalf("expected wrapped stats key in request, got %x", lastIPReq)
	}

	if _, err := client.GetStatsOnlineIpList(context.Background(), "user>>>raw>>>online"); err != nil {
		t.Fatalf("GetStatsOnlineIpList pre-qualified: %v", err)
	}
	if !bytes.Contains(lastIPReq, []byte("user>>>raw>>>online")) {
		t.Fatalf("expected pre-qualified stats key preserved, got %x", lastIPReq)
	}

	returnUnimpl = true
	if _, err := client.GetAllOnlineUsers(context.Background()); !errors.Is(err, ErrUnimplemented) {
		t.Fatalf("expected ErrUnimplemented, got %v", err)
	}
}

func TestGRPCStatsClientTrailersOnlyAndMissingStatus(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    string
		wantUnimp bool
	}{
		{"trailers_only_unimplemented", "12", true},
		{"missing_status", "", false},
		{"invalid_status_token", "bad_status", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/grpc")
				if tc.status != "" {
					w.Header().Set("Grpc-Status", tc.status)
					w.Header().Set("Grpc-Message", "unknown%20service")
				}
				w.WriteHeader(http.StatusOK)
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			defer srv.Close()

			client := &GRPCStatsClient{
				baseURL:   srv.URL,
				addr:      srv.URL,
				service:   "missing.Service",
				engine:    "singbox",
				transport: srv.Client().Transport,
			}
			_, err := client.QueryTrafficStats(context.Background())
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tc.wantUnimp && !errors.Is(err, ErrUnimplemented) {
				t.Fatalf("expected ErrUnimplemented, got %v", err)
			}
			if tc.status == "bad_status" && !strings.Contains(err.Error(), "grpc_status_unknown") {
				t.Fatalf("expected sanitized status unknown, got %v", err)
			}
		})
	}
}

func TestGRPCStatsClientErrorsAndLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewGRPCStatsClient(ctx, "127.0.0.1:10085"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx err = %v, want context.Canceled", err)
	}

	// HTTP error bodies must not leak upstream text or IP addresses.
	secret := "203.0.113.42"
	client := &GRPCStatsClient{
		baseURL: "http://127.0.0.1:10085",
		service: defaultStatsService,
		engine:  "xray",
		transport: stubRoundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("internal failure from " + secret)),
			}, nil
		}),
	}
	if _, err := client.QueryTrafficStats(context.Background()); err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "internal failure") {
		t.Fatalf("expected redacted HTTP error, got %v", err)
	}

	// Responses larger than maxGRPCResponseBytes must fail with response_limit.
	client.transport = stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Grpc-Status": []string{"0"}},
			Body:       io.NopCloser(bytes.NewReader(bytes.Repeat([]byte{'x'}, maxGRPCResponseBytes+8))),
		}, nil
	})
	if _, err := client.QueryTrafficStats(context.Background()); err == nil || !strings.Contains(err.Error(), "response_limit") {
		t.Fatalf("expected response_limit error, got %v", err)
	}
}

func TestResolveStatsEndpoint(t *testing.T) {
	cases := []struct {
		raw        string
		wantOrigin string
		wantDial   string
		wantErr    bool
	}{
		{"", "http://127.0.0.1:10085", "127.0.0.1:10085", false},
		{"127.0.0.1:19000", "http://127.0.0.1:19000", "127.0.0.1:19000", false},
		{"tcp:127.0.0.1:19001", "http://127.0.0.1:19001", "127.0.0.1:19001", false},
		{"http://127.0.0.1:19002/ignored", "http://127.0.0.1:19002", "127.0.0.1:19002", false},
		{"unix:/run/xray.sock", "", "", true},
		{"http://", "", "", true},
		{"tcp:   ", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			origin, dial, err := resolveStatsEndpoint(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got (%q, %q)", tc.raw, origin, dial)
				}
				return
			}
			if err != nil || origin != tc.wantOrigin || dial != tc.wantDial {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, nil)", origin, dial, err, tc.wantOrigin, tc.wantDial)
			}
		})
	}
}

func TestOnlineUsersProbeCache(t *testing.T) {
	var nilCache *OnlineUsersProbeCache
	nilCache.MarkUnsupported(1)
	nilCache.PruneExcept(1)
	if nilCache.IsUnsupported(1) {
		t.Fatal("nil cache must report false")
	}

	var cache OnlineUsersProbeCache
	cache.MarkUnsupported(0)
	cache.MarkUnsupported(-5)
	if cache.IsUnsupported(0) || cache.IsUnsupported(-5) {
		t.Fatal("non-positive PIDs must be ignored")
	}

	cache.MarkUnsupported(101)
	if !cache.IsUnsupported(101) || cache.IsUnsupported(102) {
		t.Fatal("unexpected cache membership")
	}
	cache.PruneExcept(101)
	if !cache.IsUnsupported(101) {
		t.Fatal("kept PID should remain cached")
	}
	cache.PruneExcept(202)
	if cache.IsUnsupported(101) {
		t.Fatal("old PID should be pruned")
	}

	for pid := 1; pid <= maxProbeCachePIDs+5; pid++ {
		cache.MarkUnsupported(pid)
	}
	if len(cache.unsupported) > maxProbeCachePIDs {
		t.Fatalf("cache exceeded bound: %d > %d", len(cache.unsupported), maxProbeCachePIDs)
	}
	cache.PruneExcept(0)
	if len(cache.unsupported) != 0 {
		t.Fatalf("PruneExcept(0) should clear cache, got %d", len(cache.unsupported))
	}
}

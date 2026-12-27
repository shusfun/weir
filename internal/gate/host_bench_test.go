package gate

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestClassifyReturnRoute(t *testing.T) {
	ip := func(a, b, c, d byte) string { return net.IPv4(a, b, c, d).String() }
	cases := []struct {
		name string
		hops []string
		want string
	}{
		{"CN2 GIA", []string{"10.0.0.1", ip(59, 43, 18, 1), ip(59, 43, 246, 2)}, "CN2 GIA"},
		{"CN2 GT", []string{"10.0.0.1", ip(202, 97, 33, 1), ip(59, 43, 18, 1)}, "CN2 GT"},
		{"9929", []string{"10.0.0.1", ip(210, 14, 128, 1), ip(218, 105, 2, 1)}, "9929"},
		{"CMI", []string{"10.0.0.1", ip(223, 120, 2, 1)}, "CMI"},
		{"4837", []string{"10.0.0.1", ip(219, 158, 3, 1)}, "4837"},
		{"163", []string{"10.0.0.1", ip(202, 97, 50, 1)}, "163"},
		{"empty", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyReturnRoute(tc.hops); got != tc.want {
				t.Fatalf("classifyReturnRoute(%v) = %q, want %q", tc.hops, got, tc.want)
			}
		})
	}
}

func TestHostBenchSpeedLimitAndTimeout(t *testing.T) {
	chunk := make([]byte, 64<<10)
	var written atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	mbps, n, err := measureDownloadSpeed(ctx, client, []string{srv.URL + "?bytes=%d"}, contracts.HostBenchMaxBytes)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("measureDownloadSpeed error = %v", err)
	}
	if n <= 0 || n > contracts.HostBenchMaxBytes {
		t.Fatalf("bytes read = %d, want (0, %d]", n, contracts.HostBenchMaxBytes)
	}
	if mbps == nil || *mbps <= 0 {
		t.Fatalf("mbps = %v, want > 0", mbps)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("elapsed = %v, want <= 5s", elapsed)
	}
}

func TestHostBenchClosedPortRTTAndFullRun(t *testing.T) {
	// 分配后立即关闭，构造确定拒绝连接的端口。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	if rtt := measureTargetRTT(context.Background(), defaultDialTCP, closedAddr); rtt != nil {
		t.Fatalf("closed port RTT = %v, want nil", *rtt)
	}

	// 启动一个仅返回 204 的测试服务与返回公网测试 IP 的服务，验证完整 runHostBench。
	speedChunk := make([]byte, 32<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/speed":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(speedChunk)
		case "/ip":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("203.0.113.10\n"))
		case "/generate_204":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var a Agent
	res := a.runHostBench(context.Background(), contracts.HostBenchTask{
		MaxBytes: 1 << 20,
		Seconds:  5,
		Targets:  []contracts.HostBenchTarget{{ExitID: 1, Label: "closed", Addr: closedAddr}},
	}, hostBenchDeps{
		httpClient: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}},
		speedURLs:  []string{srv.URL + "/speed?bytes=%d"},
		runTraceroute: func(_ context.Context, target string) ([]string, error) {
			switch target {
			case benchDefaultTraceTargets.CT:
				return []string{net.IPv4(59, 43, 1, 1).String()}, nil
			case benchDefaultTraceTargets.CU:
				return []string{net.IPv4(210, 14, 1, 1).String()}, nil
			case benchDefaultTraceTargets.CM:
				return []string{net.IPv4(223, 120, 1, 1).String()}, nil
			default:
				return nil, nil
			}
		},
		publicIPURLs:   []string{srv.URL + "/ip"},
		googleProbeURL: srv.URL + "/generate_204",
		geoLookup: func(string) (uint, string, bool) {
			return 13335, "Cloudflare, Inc.", true
		},
	})
	if !res.OK {
		t.Fatalf("res.OK = false, errors = %v", res.Errors)
	}
	if res.DownloadMbps == nil || *res.DownloadMbps <= 0 {
		t.Fatalf("download_mbps = %v", res.DownloadMbps)
	}
	if res.ReturnRoutes.CT != "CN2 GIA" || res.ReturnRoutes.CU != "9929" || res.ReturnRoutes.CM != "CMI" {
		t.Fatalf("return_routes = %+v", res.ReturnRoutes)
	}
	if len(res.ExitRTTs) != 1 || res.ExitRTTs[0].RTTMS != nil {
		t.Fatalf("exit_rtts = %+v, want closed port nil", res.ExitRTTs)
	}
	if res.IPPurity == nil || res.IPPurity.Type != "hosting" || res.IPPurity.Risk != "medium" || res.IPPurity.GoogleOK == nil || !*res.IPPurity.GoogleOK {
		t.Fatalf("ip_purity = %+v", res.IPPurity)
	}
}

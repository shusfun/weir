package nodeprobe

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func startMockSOCKS5Server(t *testing.T, allowHost func(addr string) bool) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
				defer stop()
				buf := make([]byte, 260)
				if _, err := io.ReadFull(conn, buf[:2]); err != nil || buf[0] != 0x05 {
					return
				}
				nm := int(buf[1])
				if _, err := io.ReadFull(conn, buf[:nm]); err != nil {
					return
				}
				_, _ = conn.Write([]byte{0x05, 0x00})
				if _, err := io.ReadFull(conn, buf[:4]); err != nil || buf[0] != 0x05 || buf[1] != 0x01 {
					return
				}
				var host string
				switch buf[3] {
				case 0x01:
					if _, err := io.ReadFull(conn, buf[:4]); err != nil {
						return
					}
					host = net.IP(buf[:4]).String()
				case 0x03:
					if _, err := io.ReadFull(conn, buf[:1]); err != nil {
						return
					}
					l := int(buf[0])
					if _, err := io.ReadFull(conn, buf[:l]); err != nil {
						return
					}
					host = string(buf[:l])
				default:
					return
				}
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}
				port := binary.BigEndian.Uint16(buf[:2])
				target := net.JoinHostPort(host, itoaTest(int(port)))
				if allowHost != nil && !allowHost(target) {
					_, _ = conn.Write([]byte{0x05, 0x02, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				up, err := net.DialTimeout("tcp", target, 2*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				go func() {
					_, _ = io.Copy(up, conn)
					_ = up.Close()
				}()
				_, _ = io.Copy(conn, up)
			}(c)
		}
	}()
	return ln.Addr().String(), func() {
		cancel()
		_ = ln.Close()
		wg.Wait()
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestRunConcurrencyOverProxyStepAndEarlyStop(t *testing.T) {
	var curActive atomic.Int32
	var maxActive atomic.Int32
	var hits atomic.Int32
	token := "test-token-123"
	payloadBytes := contracts.ConcurrencyPayloadNone

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// 前 4 路并发全数放行；第 3 级 concurrency=8 启动后记录到 peak>4，随后超过第 5 个请求均返回 429 模拟限流拐点。
		n := curActive.Add(1)
		for {
			prev := maxActive.Load()
			if n <= prev || maxActive.CompareAndSwap(prev, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		curActive.Add(-1)
		h := hits.Add(1)
		if h > 5 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if h%2 == 0 {
			w.Header().Set(ConcurrencyHeaderIP, "203.0.113.10")
		} else {
			w.Header().Set(ConcurrencyHeaderIP, "203.0.113.20")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(PayloadSized(token, payloadBytes))
	}))
	defer srv.Close()

	socksAddr, closeSocks := startMockSOCKS5Server(t, nil)
	defer closeSocks()
	proxyURL := &url.URL{Scheme: "socks5", Host: socksAddr}

	var stageCallbacks int
	res, err := runConcurrencyOverProxy(t.Context(), proxyURL, ConcurrencyOptions{
		Target:        srv.URL,
		Token:         token,
		Mode:          "step",
		Levels:        []int{1, 4, 8, 16},
		Rounds:        1,
		PayloadBytes:  payloadBytes,
		StopOnDegrade: true,
		MaxDuration:   15 * time.Second,
		Plan:          contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
		OnStageDone: func(stage contracts.ConcurrencyStageResult, idx, total int) {
			stageCallbacks++
		},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("result failed contracts validation: %v", err)
	}
	if maxActive.Load() < 4 {
		t.Fatalf("expected true concurrent connections >= 4, got maxActive=%d", maxActive.Load())
	}
	if !res.StoppedEarly || res.StopReason != "high_failure_rate" {
		t.Fatalf("expected early stop on high failure rate at stage 8, got stopped=%v reason=%q stages=%d", res.StoppedEarly, res.StopReason, len(res.Stages))
	}
	if len(res.Stages) != 3 || stageCallbacks != 3 {
		t.Fatalf("expected 3 stages before stopping at 16, got %d stages / %d callbacks", len(res.Stages), stageCallbacks)
	}
	if res.MaxStableConcurrency == nil || *res.MaxStableConcurrency != 4 {
		t.Fatalf("expected max_stable_concurrency=4, got %v", res.MaxStableConcurrency)
	}
	if res.IPDrift == nil || !*res.IPDrift || len(res.ExitIPs) != 2 {
		t.Fatalf("expected IP drift across 2 exit IPs, got drift=%v ips=%v", res.IPDrift, res.ExitIPs)
	}
	if res.PeakAggregateBps != nil {
		t.Fatalf("expected nil peak aggregate bps for 0-payload concurrency stage, got %v", res.PeakAggregateBps)
	}
	if res.Status != "degraded" {
		t.Fatalf("expected degraded status, got %q", res.Status)
	}
}

func TestRunConcurrencyAllFailedReturnsNilMetricsAndCancelStops(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	socksAddr, closeSocks := startMockSOCKS5Server(t, nil)
	defer closeSocks()
	proxyURL := &url.URL{Scheme: "socks5", Host: socksAddr}

	res, err := runConcurrencyOverProxy(t.Context(), proxyURL, ConcurrencyOptions{
		Target:       srv.URL,
		Token:        "tok",
		Mode:         "fixed",
		Levels:       []int{2},
		Rounds:       1,
		PayloadBytes: contracts.ConcurrencyPayloadNone,
		Plan:         contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != "failed" {
		t.Fatalf("expected failed status, got %q", res.Status)
	}
	if res.PeakAggregateBps != nil || res.BestP50MS != nil {
		t.Fatalf("expected nil metrics on 0 successes, got bps=%v p50=%v", res.PeakAggregateBps, res.BestP50MS)
	}
	if res.MaxStableConcurrency == nil || *res.MaxStableConcurrency != 0 {
		t.Fatalf("expected max_stable_concurrency=0 on all failed, got %v", res.MaxStableConcurrency)
	}
	if res.Stages[0].LatencyP50MS != nil || res.Stages[0].AggregateBps != nil {
		t.Fatalf("expected nil stage metrics on 0 successes, got %+v", res.Stages[0])
	}
	if res.Stages[0].ErrorBreakdown["http"] != 2 {
		t.Fatalf("expected 2 http errors, got %+v", res.Stages[0].ErrorBreakdown)
	}

	cctx, cancel := context.WithCancel(t.Context())
	cancel()
	cres, cerr := runConcurrencyOverProxy(cctx, proxyURL, ConcurrencyOptions{
		Target:       srv.URL,
		Token:        "tok",
		Mode:         "fixed",
		Levels:       []int{2},
		Rounds:       1,
		PayloadBytes: 0,
		Plan:         contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
	}, nil)
	if !errors.Is(cerr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", cerr)
	}
	if cres.Status != "unknown" {
		t.Fatalf("expected unknown status on cancel, got %q", cres.Status)
	}
}

package nodeprobe

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestRunConcurrencyStepStopsOnLatencyDegraded(t *testing.T) {
	var hits atomic.Int32
	token := "latency-stop-token"
	payloadBytes := contracts.ConcurrencyPayloadNone

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h := hits.Add(1)
		// 第 1 档（concurrency=1）快速返回建立低延迟基线；
		// 第 2 档（concurrency=2）陡增至 900ms，满足 P95 >= 基线×3 且增量 >= 500ms，应早停跳过 4 / 8 档。
		if h == 1 {
			time.Sleep(15 * time.Millisecond)
		} else {
			time.Sleep(900 * time.Millisecond)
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
		Levels:        []int{1, 2, 4, 8},
		Rounds:        1,
		PayloadBytes:  payloadBytes,
		StopOnDegrade: true,
		MaxDuration:   15 * time.Second,
		Plan:          contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
		OnStageDone: func(contracts.ConcurrencyStageResult, int, int) {
			stageCallbacks++
		},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("result failed contracts validation: %v", err)
	}
	if !res.StoppedEarly || res.StopReason != "latency_degraded" {
		t.Fatalf("expected early stop with reason=latency_degraded, got stopped=%v reason=%q stages=%d", res.StoppedEarly, res.StopReason, len(res.Stages))
	}
	if len(res.Stages) != 2 || stageCallbacks != 2 {
		t.Fatalf("expected 2 stages before stopping, got %d stages / %d callbacks", len(res.Stages), stageCallbacks)
	}
	if res.Status != "degraded" {
		t.Fatalf("expected degraded status, got %q", res.Status)
	}
}

func TestRunConcurrencyFixedModeIgnoresLatencyDegraded(t *testing.T) {
	var hits atomic.Int32
	token := "latency-fixed-token"
	payloadBytes := contracts.ConcurrencyPayloadNone

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := hits.Add(1)
		if h == 1 {
			time.Sleep(15 * time.Millisecond)
		} else {
			time.Sleep(750 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(PayloadSized(token, payloadBytes))
	}))
	defer srv.Close()

	socksAddr, closeSocks := startMockSOCKS5Server(t, nil)
	defer closeSocks()
	proxyURL := &url.URL{Scheme: "socks5", Host: socksAddr}

	res, err := runConcurrencyOverProxy(t.Context(), proxyURL, ConcurrencyOptions{
		Target:        srv.URL,
		Token:         token,
		Mode:          "fixed",
		Levels:        []int{1, 2, 2},
		Rounds:        1,
		PayloadBytes:  payloadBytes,
		StopOnDegrade: true,
		MaxDuration:   15 * time.Second,
		Plan:          contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.StoppedEarly {
		t.Fatalf("expected fixed mode not to stop early on latency spike, got reason=%q stages=%d", res.StopReason, len(res.Stages))
	}
	if len(res.Stages) != 3 {
		t.Fatalf("expected all 3 stages completed in fixed mode, got %d", len(res.Stages))
	}
}

func TestRunConcurrencyStepLatencyDegradeBelowDeltaDoesNotStop(t *testing.T) {
	var hits atomic.Int32
	token := "latency-small-delta-token"
	payloadBytes := contracts.ConcurrencyPayloadNone

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := hits.Add(1)
		// 基线约 15ms，后续档位约 180ms：虽超过 3 倍，但绝对增量远小于 500ms，不应触发早停。
		if h == 1 {
			time.Sleep(15 * time.Millisecond)
		} else {
			time.Sleep(180 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(PayloadSized(token, payloadBytes))
	}))
	defer srv.Close()

	socksAddr, closeSocks := startMockSOCKS5Server(t, nil)
	defer closeSocks()
	proxyURL := &url.URL{Scheme: "socks5", Host: socksAddr}

	res, err := runConcurrencyOverProxy(t.Context(), proxyURL, ConcurrencyOptions{
		Target:        srv.URL,
		Token:         token,
		Mode:          "step",
		Levels:        []int{1, 2, 4},
		Rounds:        1,
		PayloadBytes:  payloadBytes,
		StopOnDegrade: true,
		MaxDuration:   15 * time.Second,
		Plan:          contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.StoppedEarly {
		t.Fatalf("expected no early stop when delta < 500ms, got reason=%q stages=%d", res.StopReason, len(res.Stages))
	}
	if len(res.Stages) != 3 {
		t.Fatalf("expected all 3 stages completed, got %d", len(res.Stages))
	}
}

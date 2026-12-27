package nodeprobe

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func hostOfURL(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url %q: %v", raw, err)
	}
	return u.Hostname()
}

func TestCDNProbeRejectsNonWhitelistedHost(t *testing.T) {
	var cdnHits atomic.Int32
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 1024))
	}))
	defer cdnSrv.Close()

	res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
		Mode: "fixed",
		Plan: contracts.ProbeStagePlan{
			Stage:           contracts.ProbeStageThroughput,
			ThroughputBytes: contracts.MinThroughputBytes,
			ThroughputConns: 1,
			ByteBudget:      int64(2 << 20),
			CDNTargets:      []string{contracts.ProbeCDNCloudflare},
		},
		MaxDuration: 10 * time.Second,
		cdnResolve: func(key string, size int) (string, string, string, bool) {
			return cdnSrv.URL, "", "evil.example.invalid", true
		},
		cdnHostAllowed: contracts.AllowedProbeCDNHost,
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("result failed contracts validation: %v", err)
	}
	if cdnHits.Load() != 0 {
		t.Fatalf("expected 0 hits on non-whitelisted server, got %d", cdnHits.Load())
	}
	if res.Status != "failed" {
		t.Fatalf("expected failed status, got %q", res.Status)
	}
	if res.Throughput == nil || res.Throughput.Status != contracts.ThroughputStatusFailed {
		t.Fatalf("expected throughput status failed, got %+v", res.Throughput)
	}
	if !strings.Contains(res.Throughput.Why, "靶点不在白名单") {
		t.Fatalf("expected why to mention whitelist rejection, got %q", res.Throughput.Why)
	}
	if res.MaxStableConcurrency != nil || res.PeakAggregateBps != nil {
		t.Fatalf("expected nil MaxStableConcurrency and PeakAggregateBps on failed throughput-only probe, got %v / %v", res.MaxStableConcurrency, res.PeakAggregateBps)
	}
}

func TestCDNProbeRejectsCrossPortRedirect(t *testing.T) {
	var secondHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("b"), contracts.MinThroughputBytes))
	}))
	defer targetSrv.Close()

	var firstHits atomic.Int32
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstHits.Add(1)
		http.Redirect(w, r, targetSrv.URL+"/payload", http.StatusFound)
	}))
	defer redirectSrv.Close()

	allowedHost := hostOfURL(t, redirectSrv.URL)
	res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
		Mode: "fixed",
		Plan: contracts.ProbeStagePlan{
			Stage:           contracts.ProbeStageThroughput,
			ThroughputBytes: contracts.MinThroughputBytes,
			ThroughputConns: 2,
			ByteBudget:      int64(4 << 20),
			CDNTargets:      []string{contracts.ProbeCDNCloudflare},
		},
		MaxDuration: 10 * time.Second,
		cdnResolve: func(key string, size int) (string, string, string, bool) {
			return redirectSrv.URL, "", allowedHost, true
		},
		cdnHostAllowed: func(h string) bool {
			return strings.EqualFold(h, allowedHost)
		},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("result failed contracts validation: %v", err)
	}
	if firstHits.Load() == 0 {
		t.Fatalf("expected redirect server to be hit")
	}
	if secondHits.Load() != 0 {
		t.Fatalf("expected 0 hits on redirect target server, got %d", secondHits.Load())
	}
	if res.Status != "failed" {
		t.Fatalf("expected failed status, got %q", res.Status)
	}
	if res.Throughput == nil || res.Throughput.Status != contracts.ThroughputStatusFailed {
		t.Fatalf("expected throughput failed, got %+v", res.Throughput)
	}
}

func TestCDNProbeHardByteBudgetTruncates(t *testing.T) {
	const budget = int64(1 << 20)
	const perConn = 2 << 20
	payload := bytes.Repeat([]byte("x"), 64<<10)

	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		remaining := perConn
		for remaining > 0 {
			chunk := payload
			if remaining < len(chunk) {
				chunk = chunk[:remaining]
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			remaining -= len(chunk)
		}
	}))
	defer cdnSrv.Close()

	allowedHost := hostOfURL(t, cdnSrv.URL)
	res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
		Mode: "fixed",
		Plan: contracts.ProbeStagePlan{
			Stage:           contracts.ProbeStageThroughput,
			ThroughputBytes: perConn,
			ThroughputConns: 2,
			ByteBudget:      budget,
			CDNTargets:      []string{contracts.ProbeCDNCloudflare},
		},
		MaxDuration: 15 * time.Second,
		cdnResolve: func(key string, size int) (string, string, string, bool) {
			return cdnSrv.URL, "", allowedHost, true
		},
		cdnHostAllowed: func(h string) bool {
			return strings.EqualFold(h, allowedHost)
		},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("result failed contracts validation: %v", err)
	}
	if res.Status != "passed" {
		t.Fatalf("expected passed status, got %q (why=%q)", res.Status, res.Why)
	}
	if res.Throughput == nil || res.Throughput.Status != contracts.ThroughputStatusOK {
		t.Fatalf("expected throughput ok, got %+v", res.Throughput)
	}
	if !res.Throughput.Truncated {
		t.Fatalf("expected Truncated=true when 2x2MiB exceeds 1MiB budget")
	}
	if res.ByteBudgetLimit != budget {
		t.Fatalf("expected ByteBudgetLimit=%d, got %d", budget, res.ByteBudgetLimit)
	}
	if res.ByteBudgetUsed > res.ByteBudgetLimit {
		t.Fatalf("ByteBudgetUsed=%d exceeded ByteBudgetLimit=%d", res.ByteBudgetUsed, res.ByteBudgetLimit)
	}
	if res.Throughput.TotalBytes > budget {
		t.Fatalf("TotalBytes=%d exceeded budget=%d", res.Throughput.TotalBytes, budget)
	}
	if res.Throughput.TotalBytes <= 0 {
		t.Fatalf("expected positive TotalBytes, got %d", res.Throughput.TotalBytes)
	}
	if res.PeakAggregateBps == nil || res.Throughput.AggregateBps == nil || *res.PeakAggregateBps != *res.Throughput.AggregateBps {
		t.Fatalf("expected PeakAggregateBps to match throughput AggregateBps, got peak=%v tp=%v", res.PeakAggregateBps, res.Throughput.AggregateBps)
	}
	if res.MaxStableConcurrency != nil {
		t.Fatalf("expected nil MaxStableConcurrency when concurrency stage skipped, got %v", res.MaxStableConcurrency)
	}
}

func TestCDNProbeFallbackToOVHWithRange206(t *testing.T) {
	var cfHits atomic.Int32
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer cfSrv.Close()

	const wantBytes = contracts.MinThroughputBytes
	wantRange := fmt.Sprintf("bytes=0-%d", wantBytes-1)
	var ovhHits atomic.Int32
	var gotRange atomic.Value
	ovhData := bytes.Repeat([]byte("o"), wantBytes)

	ovhSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ovhHits.Add(1)
		gotRange.Store(r.Header.Get("Range"))
		if r.Header.Get("Range") != wantRange {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", wantBytes-1, contracts.ProbeCDNOVHFileBytes))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(ovhData)
	}))
	defer ovhSrv.Close()

	cfHost := hostOfURL(t, cfSrv.URL)
	ovhHost := hostOfURL(t, ovhSrv.URL)
	res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
		Mode: "fixed",
		Plan: contracts.ProbeStagePlan{
			Stage:           contracts.ProbeStageThroughput,
			ThroughputBytes: wantBytes,
			ThroughputConns: 2,
			ByteBudget:      int64(4 << 20),
			CDNTargets:      []string{contracts.ProbeCDNCloudflare, contracts.ProbeCDNOVH},
		},
		MaxDuration: 15 * time.Second,
		cdnResolve: func(key string, size int) (string, string, string, bool) {
			switch key {
			case contracts.ProbeCDNCloudflare:
				return cfSrv.URL, "", cfHost, true
			case contracts.ProbeCDNOVH:
				return ovhSrv.URL, fmt.Sprintf("bytes=0-%d", size-1), ovhHost, true
			default:
				return "", "", "", false
			}
		},
		cdnHostAllowed: func(h string) bool {
			return strings.EqualFold(h, cfHost) || strings.EqualFold(h, ovhHost)
		},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("result failed contracts validation: %v", err)
	}
	if cfHits.Load() == 0 {
		t.Fatalf("expected cloudflare target to be tried first")
	}
	if ovhHits.Load() == 0 {
		t.Fatalf("expected fallback to ovh target")
	}
	if gr, _ := gotRange.Load().(string); gr != wantRange {
		t.Fatalf("expected Range=%q, got %q", wantRange, gr)
	}
	if res.Status != "passed" {
		t.Fatalf("expected passed status, got %q (why=%q)", res.Status, res.Why)
	}
	if res.Throughput == nil || res.Throughput.Status != contracts.ThroughputStatusOK || res.Throughput.CDN != contracts.ProbeCDNOVH {
		t.Fatalf("expected throughput ok with cdn=ovh, got %+v", res.Throughput)
	}
	if res.Throughput.TotalBytes != int64(2*wantBytes) {
		t.Fatalf("expected TotalBytes=%d, got %d", 2*wantBytes, res.Throughput.TotalBytes)
	}
	if res.Throughput.AggregateBps == nil || res.Throughput.PerConnBps == nil || *res.Throughput.AggregateBps <= 0 {
		t.Fatalf("expected positive throughput bps, got agg=%v perConn=%v", res.Throughput.AggregateBps, res.Throughput.PerConnBps)
	}
}

func TestCDNProbeStageIsolationAndBoth(t *testing.T) {
	var echoHits atomic.Int32
	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		echoHits.Add(1)
		w.Header().Set(ConcurrencyHeaderIP, "203.0.113.55")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(ConcurrencyPingPayload))
	}))
	defer echoSrv.Close()

	const cdnBytes = contracts.MinThroughputBytes
	var cdnHits atomic.Int32
	cdnBody := bytes.Repeat([]byte("c"), cdnBytes)
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cdnBody)
	}))
	defer cdnSrv.Close()
	cdnHost := hostOfURL(t, cdnSrv.URL)
	resolve := func(key string, size int) (string, string, string, bool) {
		return cdnSrv.URL, "", cdnHost, true
	}
	allowed := func(h string) bool { return strings.EqualFold(h, cdnHost) }

	t.Run("concurrency-only", func(t *testing.T) {
		echoHits.Store(0)
		cdnHits.Store(0)
		res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
			Target:         echoSrv.URL,
			Levels:         []int{2},
			Rounds:         1,
			Plan:           contracts.ProbeStagePlan{Stage: contracts.ProbeStageConcurrency},
			MaxDuration:    10 * time.Second,
			cdnResolve:     resolve,
			cdnHostAllowed: allowed,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("result failed validation: %v", err)
		}
		if echoHits.Load() != 2 {
			t.Fatalf("expected 2 echo hits, got %d", echoHits.Load())
		}
		if cdnHits.Load() != 0 {
			t.Fatalf("expected 0 cdn hits in concurrency-only mode, got %d", cdnHits.Load())
		}
		if res.Throughput != nil && res.Throughput.Status != contracts.ThroughputStatusSkipped {
			t.Fatalf("expected nil or skipped throughput, got %+v", res.Throughput)
		}
		if res.ByteBudgetUsed != 0 || res.ByteBudgetLimit != 0 {
			t.Fatalf("expected zero byte budget in concurrency-only mode, got %d/%d", res.ByteBudgetUsed, res.ByteBudgetLimit)
		}
		if res.PeakAggregateBps != nil {
			t.Fatalf("expected nil PeakAggregateBps for 0-payload echo stage, got %v", res.PeakAggregateBps)
		}
		if res.MaxStableConcurrency == nil || *res.MaxStableConcurrency != 2 {
			t.Fatalf("expected MaxStableConcurrency=2, got %v", res.MaxStableConcurrency)
		}
		if res.Status != "passed" {
			t.Fatalf("expected passed, got %q", res.Status)
		}
	})

	t.Run("throughput-only", func(t *testing.T) {
		echoHits.Store(0)
		cdnHits.Store(0)
		res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
			Target: echoSrv.URL,
			Levels: nil,
			Rounds: 0,
			Plan: contracts.ProbeStagePlan{
				Stage:           contracts.ProbeStageThroughput,
				ThroughputBytes: cdnBytes,
				ThroughputConns: 2,
				ByteBudget:      int64(4 << 20),
				CDNTargets:      []string{contracts.ProbeCDNCloudflare},
			},
			MaxDuration:    10 * time.Second,
			cdnResolve:     resolve,
			cdnHostAllowed: allowed,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("result failed validation: %v", err)
		}
		if echoHits.Load() != 0 {
			t.Fatalf("expected 0 echo hits in throughput-only mode, got %d", echoHits.Load())
		}
		if cdnHits.Load() != 2 {
			t.Fatalf("expected 2 cdn hits, got %d", cdnHits.Load())
		}
		if len(res.Stages) != 0 {
			t.Fatalf("expected 0 concurrency stages, got %d", len(res.Stages))
		}
		if res.MaxStableConcurrency != nil {
			t.Fatalf("expected nil MaxStableConcurrency, got %v", res.MaxStableConcurrency)
		}
		if res.Throughput == nil || res.Throughput.Status != contracts.ThroughputStatusOK {
			t.Fatalf("expected throughput ok, got %+v", res.Throughput)
		}
		if res.Status != "passed" {
			t.Fatalf("expected passed, got %q", res.Status)
		}
	})

	t.Run("both", func(t *testing.T) {
		echoHits.Store(0)
		cdnHits.Store(0)
		res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
			Target: echoSrv.URL,
			Levels: []int{2},
			Rounds: 1,
			Plan: contracts.ProbeStagePlan{
				Stage:           contracts.ProbeStageBoth,
				ThroughputBytes: cdnBytes,
				ThroughputConns: 2,
				ByteBudget:      int64(4 << 20),
				CDNTargets:      []string{contracts.ProbeCDNCloudflare},
			},
			MaxDuration:    10 * time.Second,
			cdnResolve:     resolve,
			cdnHostAllowed: allowed,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("result failed validation: %v", err)
		}
		if echoHits.Load() != 2 || cdnHits.Load() != 2 {
			t.Fatalf("expected 2 echo and 2 cdn hits, got echo=%d cdn=%d", echoHits.Load(), cdnHits.Load())
		}
		if res.Stage != contracts.ProbeStageBoth {
			t.Fatalf("expected stage=both, got %q", res.Stage)
		}
		if res.MaxStableConcurrency == nil || *res.MaxStableConcurrency != 2 {
			t.Fatalf("expected MaxStableConcurrency=2, got %v", res.MaxStableConcurrency)
		}
		if res.Throughput == nil || res.Throughput.Status != contracts.ThroughputStatusOK {
			t.Fatalf("expected throughput ok, got %+v", res.Throughput)
		}
		if res.PeakAggregateBps == nil || *res.PeakAggregateBps != *res.Throughput.AggregateBps {
			t.Fatalf("expected PeakAggregateBps to come from throughput stage, got %v", res.PeakAggregateBps)
		}
		if res.Status != "passed" {
			t.Fatalf("expected passed, got %q", res.Status)
		}
	})

	t.Run("both-one-failed-is-degraded", func(t *testing.T) {
		res, err := runConcurrencyOverProxy(t.Context(), nil, ConcurrencyOptions{
			Target: echoSrv.URL,
			Levels: []int{1},
			Rounds: 1,
			Plan: contracts.ProbeStagePlan{
				Stage:           contracts.ProbeStageBoth,
				ThroughputBytes: cdnBytes,
				ThroughputConns: 1,
				ByteBudget:      int64(2 << 20),
				CDNTargets:      []string{contracts.ProbeCDNCloudflare},
			},
			MaxDuration: 10 * time.Second,
			cdnResolve: func(key string, size int) (string, string, string, bool) {
				return cdnSrv.URL, "", "blocked.invalid", true
			},
			cdnHostAllowed: contracts.AllowedProbeCDNHost,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("result failed validation: %v", err)
		}
		if res.Status != "degraded" {
			t.Fatalf("expected degraded when concurrency ok and throughput failed, got %q", res.Status)
		}
		if res.PeakAggregateBps != nil {
			t.Fatalf("expected nil PeakAggregateBps when throughput failed, got %v", res.PeakAggregateBps)
		}
	})
}

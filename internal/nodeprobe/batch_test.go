package nodeprobe

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLatestLogDetailExtractsRealDialErrors(t *testing.T) {
	before := "time=\"2026-11-29T02:00:00Z\" level=info msg=\"Start initial compatible provider\"\n"
	cases := []struct {
		name      string
		added     string
		wantSub   string
		wantStage string
	}{
		{
			name:      "quic_timeout",
			added:     "time=\"2026-11-29T02:00:05Z\" level=warning msg=\"[TCP] dial probe-5 (match Match/) 127.0.0.1:41234 --> www.gstatic.com:443 error: timeout: no recent network activity\"\n",
			wantSub:   "timeout: no recent network activity",
			wantStage: "请求超时",
		},
		{
			name:      "x509_mismatch",
			added:     "time=\"2026-11-29T02:00:06Z\" level=warning msg=\"[TCP] dial probe-4 --> www.gstatic.com:443 error: x509: certificate signed by unknown authority\"\n",
			wantSub:   "x509: certificate signed by unknown authority",
			wantStage: "协议握手失败",
		},
		{
			name:      "conn_refused",
			added:     "time=\"2026-11-29T02:00:07Z\" level=debug msg=\"[TCP] dial probe-3 error: dial tcp 198.51.100.1:443: connect: connection refused\"\n",
			wantSub:   "connect: connection refused",
			wantStage: "连接节点失败",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := latestLogDetail(before, before+tc.added)
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("latestLogDetail = %q, want substring %q", got, tc.wantSub)
			}
			diag := Diagnostic(got)
			if !strings.HasPrefix(diag, tc.wantStage+"：") {
				t.Fatalf("Diagnostic(%q) = %q, want prefix %q", got, diag, tc.wantStage)
			}
		})
	}
}

func TestRunBoundedBatchEnforcesConcurrencyLimit(t *testing.T) {
	names := make([]string, 12)
	for i := range names {
		names[i] = fmt.Sprintf("node-%d", i)
	}
	var active, peak atomic.Int32
	results, err := runBoundedBatch(context.Background(), names, 10, func(ctx context.Context, slot int, name string) (Check, error) {
		if slot < 0 || slot >= MaxBatchConcurrency {
			t.Errorf("slot %d out of [0, %d)", slot, MaxBatchConcurrency)
		}
		cur := active.Add(1)
		for {
			old := peak.Load()
			if cur <= old || peak.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(35 * time.Millisecond)
		active.Add(-1)
		return Check{Status: "passed", LatencyMS: 35}, nil
	})
	if err != nil {
		t.Fatalf("runBoundedBatch failed: %v", err)
	}
	if len(results) != len(names) {
		t.Fatalf("results len = %d, want %d", len(results), len(names))
	}
	if p := peak.Load(); p > MaxBatchConcurrency || p < 2 {
		t.Fatalf("peak concurrency = %d, want in [2, %d]", p, MaxBatchConcurrency)
	}
}

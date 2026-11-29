package nodeprobe

import (
	"strings"
	"testing"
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

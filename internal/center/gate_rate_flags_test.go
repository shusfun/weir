package center

import (
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestGateRateLimitedFlags(t *testing.T) {
	f64 := func(v float64) *float64 { return &v }
	cases := []struct {
		name       string
		bench      *contracts.GateBenchmark
		maxDrop    *float64
		wantLowBW  bool
		wantPeak   bool
		wantReason string
	}{
		{
			name: "nil_inputs",
		},
		{
			name:    "normal_both_below_threshold",
			bench:   &contracts.GateBenchmark{DownloadMbps: f64(advisorRateLimitedMbps)},
			maxDrop: f64(advisorPeakDropWarnPct - 0.1),
		},
		{
			name:       "low_bandwidth_only",
			bench:      &contracts.GateBenchmark{DownloadMbps: f64(12.5)},
			maxDrop:    f64(10.0),
			wantLowBW:  true,
			wantReason: "限速机：下行带宽 12.5 Mbps（低于 25 Mbps）",
		},
		{
			name:       "peak_drop_only",
			bench:      &contracts.GateBenchmark{DownloadMbps: f64(100.0)},
			maxDrop:    f64(advisorPeakDropWarnPct),
			wantPeak:   true,
			wantReason: "限速机：晚高峰跌幅 50.0%（达到 50%）",
		},
		{
			name:       "both_low_bandwidth_and_peak_drop",
			bench:      &contracts.GateBenchmark{DownloadMbps: f64(12.5)},
			maxDrop:    f64(55.0),
			wantLowBW:  true,
			wantPeak:   true,
			wantReason: "限速机：下行带宽 12.5 Mbps（低于 25 Mbps），晚高峰跌幅 55.0%（达到 50%）",
		},
		{
			name:    "nil_download_mbps_and_normal_drop",
			bench:   &contracts.GateBenchmark{},
			maxDrop: f64(49.9),
		},
		{
			name:       "nil_bench_with_high_drop",
			maxDrop:    f64(60.0),
			wantPeak:   true,
			wantReason: "限速机：晚高峰跌幅 60.0%（达到 50%）",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLowBW, gotPeak, gotReason := gateRateLimited(tc.bench, tc.maxDrop)
			if gotLowBW != tc.wantLowBW || gotPeak != tc.wantPeak || gotReason != tc.wantReason {
				t.Errorf("gateRateLimited() = (%v, %v, %q), want (%v, %v, %q)",
					gotLowBW, gotPeak, gotReason, tc.wantLowBW, tc.wantPeak, tc.wantReason)
			}
		})
	}
}

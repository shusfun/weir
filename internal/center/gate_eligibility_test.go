package center

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

func floatPtr(v float64) *float64 { return &v }

func makeTestGate(id int, name string, status gate.Status, centerURL string, lastSeen *time.Time, host map[string]any) *ent.Gate {
	return &ent.Gate{
		ID:         id,
		Name:       name,
		Status:     status,
		CenterURL:  centerURL,
		LastSeenAt: lastSeen,
		Host:       host,
	}
}

func makeTestBench(dlMbps *float64, exitID int, rttMS *float64) *contracts.GateBenchmark {
	b := &contracts.GateBenchmark{
		DownloadMbps: dlMbps,
		MeasuredAt:   time.Now().UTC(),
	}
	if exitID > 0 && rttMS != nil {
		b.ExitRTTs = []contracts.ExitRTT{{ExitID: exitID, RTTMS: rttMS}}
	}
	return b
}

func TestGateEligibilityTable(t *testing.T) {
	now := time.Now().UTC()
	onlineAt := now.Add(-10 * time.Second)
	offlineAt := now.Add(-5 * time.Minute)
	daysLeft := 2.5

	const (
		publicCenter = "https://center.example.test"
		localCenter  = "https://127.0.0.1:8443"
		aiExitID     = 42
	)

	cases := []struct {
		name            string
		purpose         gateEligibilityPurpose
		exitID          int
		in              gateEligibilityInput
		wantExcluded    bool
		wantUnknown     bool
		wantMissing     []string
		wantReasonParts []string
		wantWarnParts   []string
	}{
		{
			name:    "daily_healthy_all_known",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "ok", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				MaxDropPct: floatPtr(10),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.5),
			},
			wantExcluded: false,
			wantUnknown:  false,
		},
		{
			name:    "daily_colocated_warned",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "local", gate.StatusActive, localCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"中心同机"},
		},
		{
			name:    "daily_offline_stale_warned_not_excluded",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "off", gate.StatusActive, publicCenter, &offlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"离线"},
		},
		{
			name:    "daily_offline_nil_lastseen_warned_not_excluded",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "never", gate.StatusActive, publicCenter, nil, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"离线"},
		},
		{
			name:    "daily_status_revoked_excluded",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "rev", gate.StatusRevoked, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:    true,
			wantReasonParts: []string{"未启用"},
		},
		{
			name:    "daily_quota_none_allowed",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "q-none", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded: false,
		},
		{
			name:    "daily_quota_warn_warned",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "q-warn", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskWarn, EstimatedDaysLeft: &daysLeft},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"配额预警"},
		},
		{
			name:    "daily_quota_critical_warned",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "q-crit", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskCritical, EstimatedDaysLeft: &daysLeft},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"配额告急"},
		},
		{
			name:    "daily_ratelimit_download_below_threshold",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "slow-dl", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(20), aiExitID, floatPtr(120)),
				MaxDropPct: floatPtr(10),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"限速机", "下行带宽"},
		},
		{
			name:    "daily_ratelimit_download_at_threshold_allowed",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "edge-dl", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(25), aiExitID, floatPtr(120)),
				MaxDropPct: floatPtr(49.9),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded: false,
		},
		{
			name:    "daily_ratelimit_peak_drop_at_threshold",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "peak-drop", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				MaxDropPct: floatPtr(50),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"限速机", "晚高峰跌幅"},
		},
		{
			name:    "daily_steal_1h_high_warned",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "steal-hi", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(30.0),
			},
			wantExcluded:  false,
			wantWarnParts: []string{"CPU steal"},
		},
		{
			name:    "daily_steal_single_sample_high_but_1h_low_allowed",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate: makeTestGate(1, "steal-spike", gate.StatusActive, publicCenter, &onlineAt, map[string]any{
					"health": map[string]any{"cpu_steal": 35.0},
				}),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(2.0),
			},
			wantExcluded: false,
			wantUnknown:  false,
		},
		{
			name:    "daily_steal_missing_unknown_allowed",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate: makeTestGate(1, "steal-nil", gate.StatusActive, publicCenter, &onlineAt, map[string]any{
					"health": map[string]any{"cpu_steal": 35.0},
				}),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: nil,
			},
			wantExcluded: false,
			wantUnknown:  true,
			wantMissing:  []string{"cpu_steal_1h"},
		},
		{
			name:    "daily_all_data_missing_unknown_allowed",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:     makeTestGate(1, "all-missing", gate.StatusActive, publicCenter, &onlineAt, nil),
				Forecast: gateTrafficForecast{QuotaRisk: forecastRiskUnknown},
			},
			wantExcluded: false,
			wantUnknown:  true,
			wantMissing:  []string{"benchmark", "cpu_steal_1h"},
		},
		{
			name:    "ai_all_data_missing_unknown_allowed",
			purpose: gatePurposeAI,
			exitID:  aiExitID,
			in: gateEligibilityInput{
				Gate:     makeTestGate(1, "all-missing-ai", gate.StatusActive, publicCenter, &onlineAt, nil),
				Forecast: gateTrafficForecast{QuotaRisk: forecastRiskUnknown},
			},
			wantExcluded: false,
			wantUnknown:  true,
			wantMissing:  []string{"benchmark", "cpu_steal_1h", "exit_rtt"},
		},
		{
			name:    "ai_single_eligible_high_rtt_not_excluded",
			purpose: gatePurposeAI,
			exitID:  aiExitID,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "solo-ai", gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(100), aiExitID, floatPtr(585)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(1.0),
			},
			wantExcluded: false,
			wantUnknown:  false,
		},
		{
			name:    "daily_reason_and_warning_order_fixed",
			purpose: gatePurposeDaily,
			in: gateEligibilityInput{
				Gate:       makeTestGate(1, "all-bad", gate.StatusRevoked, localCenter, &offlineAt, nil),
				Bench:      makeTestBench(floatPtr(10), aiExitID, floatPtr(585)),
				MaxDropPct: floatPtr(60),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskCritical},
				StealAvg1h: floatPtr(35.0),
			},
			wantExcluded:    true,
			wantReasonParts: []string{"未启用"},
			wantWarnParts:   []string{"离线", "中心同机", "配额告急", "限速机", "CPU steal"},
		},
	}

	checkOrder := func(t *testing.T, label string, got []string, wantParts []string) {
		t.Helper()
		if len(wantParts) == 0 && len(got) != 0 {
			t.Fatalf("%s = %v, want empty", label, got)
		}
		if len(wantParts) == 0 {
			return
		}
		joined := strings.Join(got, " | ")
		lastIdx := -1
		for _, part := range wantParts {
			idx := strings.Index(joined, part)
			if idx < 0 {
				t.Fatalf("%s %v missing substring %q", label, got, part)
			}
			if idx < lastIdx {
				t.Fatalf("%s %v out of order for %q", label, got, part)
			}
			lastIdx = idx
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := evaluateGateEligibility(tc.in)
			if tc.purpose == gatePurposeAI {
				m := map[int]gateEligibilityResult{tc.in.Gate.ID: res}
				applyAIExitLatency(m, tc.exitID)
				res = m[tc.in.Gate.ID]
			}
			if res.Excluded != tc.wantExcluded {
				t.Fatalf("Excluded = %v, want %v (reasons=%v warnings=%v)", res.Excluded, tc.wantExcluded, res.Reasons, res.Warnings)
			}
			if res.Unknown != tc.wantUnknown {
				t.Fatalf("Unknown = %v, want %v (missing=%v)", res.Unknown, tc.wantUnknown, res.Facts.Missing)
			}
			checkOrder(t, "Reasons", res.Reasons, tc.wantReasonParts)
			checkOrder(t, "Warnings", res.Warnings, tc.wantWarnParts)
			for _, m := range tc.wantMissing {
				if !slices.Contains(res.Facts.Missing, m) {
					t.Fatalf("Missing = %v, want key %q", res.Facts.Missing, m)
				}
			}
		})
	}
}

func TestGateEligibilityAIExitLatencyRules(t *testing.T) {
	now := time.Now().UTC()
	onlineAt := now.Add(-10 * time.Second)
	offlineAt := now.Add(-5 * time.Minute)
	const (
		publicCenter = "https://center.example.test"
		aiExitID     = 99
	)

	makeRes := func(id int, status gate.Status, lastSeen *time.Time, rtt *float64) gateEligibilityResult {
		return evaluateGateEligibility(gateEligibilityInput{
			Gate:       makeTestGate(id, "g", status, publicCenter, lastSeen, nil),
			Bench:      makeTestBench(floatPtr(100), aiExitID, rtt),
			Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
			StealAvg1h: floatPtr(1.0),
		})
	}

	t.Run("585_vs_120_warns_585", func(t *testing.T) {
		m := map[int]gateEligibilityResult{
			1: makeRes(1, gate.StatusActive, &onlineAt, floatPtr(120)),
			2: makeRes(2, gate.StatusActive, &onlineAt, floatPtr(585)),
		}
		applyAIExitLatency(m, aiExitID)
		if m[1].Excluded || m[1].hasWarnings() {
			t.Fatalf("gate 1 should stay normal, got reasons=%v warnings=%v", m[1].Reasons, m[1].Warnings)
		}
		if m[2].Excluded {
			t.Fatalf("gate 2 (585ms vs 120ms) must not be excluded, only warned")
		}
		if !m[2].Facts.ExitRTTSlow {
			t.Fatalf("gate 2 ExitRTTSlow = false, want true")
		}
		want := "到 AI 落地延迟 585ms，明显慢于最优入口 120ms"
		if !slices.Contains(m[2].Warnings, want) {
			t.Fatalf("gate 2 warnings = %v, want %q", m[2].Warnings, want)
		}
		if m[1].Facts.ExitRTTMS == nil || *m[1].Facts.ExitRTTMS != 120 {
			t.Fatalf("gate 1 ExitRTTMS = %v, want 120", m[1].Facts.ExitRTTMS)
		}
		if m[2].Facts.ExitRTTMS == nil || *m[2].Facts.ExitRTTMS != 585 {
			t.Fatalf("gate 2 ExitRTTMS = %v, want 585", m[2].Facts.ExitRTTMS)
		}
	})

	t.Run("200_vs_120_keeps_both", func(t *testing.T) {
		m := map[int]gateEligibilityResult{
			1: makeRes(1, gate.StatusActive, &onlineAt, floatPtr(120)),
			2: makeRes(2, gate.StatusActive, &onlineAt, floatPtr(200)),
		}
		applyAIExitLatency(m, aiExitID)
		if m[1].Excluded || m[1].hasWarnings() || m[2].Excluded || m[2].hasWarnings() {
			t.Fatalf("expected both normal: g1=%+v g2=%+v", m[1], m[2])
		}
	})

	t.Run("2x_best_threshold_when_best_gt_125", func(t *testing.T) {
		m := map[int]gateEligibilityResult{
			1: makeRes(1, gate.StatusActive, &onlineAt, floatPtr(200)),
			2: makeRes(2, gate.StatusActive, &onlineAt, floatPtr(400)),
			3: makeRes(3, gate.StatusActive, &onlineAt, floatPtr(401)),
		}
		applyAIExitLatency(m, aiExitID)
		if m[1].Excluded || m[1].hasWarnings() || m[2].Excluded || m[2].hasWarnings() || m[3].Excluded || !m[3].Facts.ExitRTTSlow {
			t.Fatalf("unexpected latency classification: g1=%+v g2=%+v g3=%+v", m[1], m[2], m[3])
		}
	})

	t.Run("rtt_missing_marks_unknown_not_excluded", func(t *testing.T) {
		m := map[int]gateEligibilityResult{
			1: makeRes(1, gate.StatusActive, &onlineAt, floatPtr(120)),
			2: makeRes(2, gate.StatusActive, &onlineAt, nil),
		}
		applyAIExitLatency(m, aiExitID)
		if m[2].Excluded {
			t.Fatalf("missing RTT must not exclude: reasons=%v", m[2].Reasons)
		}
		if !m[2].Unknown || !slices.Contains(m[2].Facts.Missing, "exit_rtt") {
			t.Fatalf("missing RTT must mark unknown with exit_rtt: unknown=%v missing=%v", m[2].Unknown, m[2].Facts.Missing)
		}
	})

	t.Run("all_rtt_unknown_keeps_all", func(t *testing.T) {
		m := map[int]gateEligibilityResult{
			1: makeRes(1, gate.StatusActive, &onlineAt, nil),
			2: makeRes(2, gate.StatusActive, &onlineAt, nil),
		}
		applyAIExitLatency(m, aiExitID)
		for id, r := range m {
			if r.Excluded || !r.Unknown || !slices.Contains(r.Facts.Missing, "exit_rtt") {
				t.Fatalf("gate %d unexpected: %+v", id, r)
			}
		}
	})

	t.Run("offline_fast_gate_does_not_poison_best", func(t *testing.T) {
		m := map[int]gateEligibilityResult{
			1: makeRes(1, gate.StatusActive, &offlineAt, floatPtr(50)),
			2: makeRes(2, gate.StatusActive, &onlineAt, floatPtr(585)),
		}
		applyAIExitLatency(m, aiExitID)
		if m[1].Excluded || !slices.Contains(m[1].Warnings, "离线") {
			t.Fatalf("offline gate 1 must stay warned (not excluded), got reasons=%v warnings=%v", m[1].Reasons, m[1].Warnings)
		}
		if m[2].Excluded || m[2].Facts.ExitRTTSlow {
			t.Fatalf("only one healthy gate (585ms), must not be warned by offline gate 1: reasons=%v warnings=%v", m[2].Reasons, m[2].Warnings)
		}
	})
}

func TestGateEligibilityAIExitIDZeroEqualsDaily(t *testing.T) {
	now := time.Now().UTC()
	onlineAt := now.Add(-10 * time.Second)
	in := gateEligibilityInput{
		Gate:       makeTestGate(1, "g1", gate.StatusActive, "https://center.example.test", &onlineAt, nil),
		Bench:      makeTestBench(floatPtr(100), 42, floatPtr(585)),
		Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
		StealAvg1h: floatPtr(1.0),
	}
	daily := evaluateGateEligibility(in)
	aiMap := map[int]gateEligibilityResult{1: daily}
	applyAIExitLatency(aiMap, 0)
	if !reflect.DeepEqual(daily, aiMap[1]) {
		t.Fatalf("aiExitID=0 changed result:\ndaily=%+v\nai=%+v", daily, aiMap[1])
	}

	// Missing bench case too.
	inMissing := gateEligibilityInput{
		Gate:     makeTestGate(2, "g2", gate.StatusActive, "https://center.example.test", &onlineAt, nil),
		Forecast: gateTrafficForecast{QuotaRisk: forecastRiskUnknown},
	}
	dailyM := evaluateGateEligibility(inMissing)
	aiMapM := map[int]gateEligibilityResult{2: dailyM}
	applyAIExitLatency(aiMapM, 0)
	if !reflect.DeepEqual(dailyM, aiMapM[2]) {
		t.Fatalf("aiExitID=0 changed missing-bench result:\ndaily=%+v\nai=%+v", dailyM, aiMapM[2])
	}
}

func TestGateEligibilityBatch(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)

	// Refresh LastSeenAt relative to now for deterministic online checks.
	for _, g := range []*ent.Gate{f.gateB, f.gateD, f.gateC} {
		f.s.Store.Ent.Gate.UpdateOneID(g.ID).SetLastSeenAt(now).ExecX(ctx)
		g.LastSeenAt = &now
	}
	// Make gateD have a high single-sample cpu_steal in Host.health, which must be ignored.
	highSingleHost := map[string]any{"health": map[string]any{"cpu_steal": 25.0}}
	f.s.Store.Ent.Gate.UpdateOneID(f.gateD.ID).SetHost(highSingleHost).ExecX(ctx)
	f.gateD.Host = highSingleHost

	seedSample := func(gid int, at time.Time, steal *float64) {
		c := f.s.Store.Ent.Sample.Create().
			SetScope(sample.ScopeGate).
			SetSubjectID(gid).
			SetAt(at)
		if steal != nil {
			c.SetCPUSteal(*steal)
		}
		c.ExecX(ctx)
	}

	// gateB: inside 1h avg = (32+36)/2 = 34.0 (>= 30.0 -> excluded); outside 1h samples (0.0) and nil sample ignored.
	seedSample(f.gateB.ID, now.Add(-10*time.Minute), floatPtr(32.0))
	seedSample(f.gateB.ID, now.Add(-30*time.Minute), floatPtr(36.0))
	seedSample(f.gateB.ID, now.Add(-40*time.Minute), nil)
	seedSample(f.gateB.ID, now.Add(-61*time.Minute), floatPtr(0.0))
	seedSample(f.gateB.ID, now.Add(-2*time.Hour), floatPtr(0.0))

	// gateD: inside 1h avg = (2+4)/2 = 3.0 (< 30.0 -> allowed); outside 1h sample (50.0) ignored.
	seedSample(f.gateD.ID, now.Add(-5*time.Minute), floatPtr(2.0))
	seedSample(f.gateD.ID, now.Add(-55*time.Minute), floatPtr(4.0))
	seedSample(f.gateD.ID, now.Add(-65*time.Minute), floatPtr(50.0))

	// gateC: only outside 1h sample -> StealAvg1h must be nil (Unknown).
	seedSample(f.gateC.ID, now.Add(-90*time.Minute), floatPtr(12.0))

	const aiExitID = 7
	benches := map[int]*contracts.GateBenchmark{
		f.gateB.ID: makeTestBench(floatPtr(300), aiExitID, floatPtr(120)),
		f.gateD.ID: makeTestBench(floatPtr(200), aiExitID, floatPtr(585)),
		f.gateC.ID: nil,
	}
	peaks := map[int]contracts.PeakCompare{
		f.gateB.ID: {Nodes: []contracts.PeakNode{{DropPct: floatPtr(10), DaytimeP90BPS: floatPtr(10 * 1e6 / 8), SamplesDay: 12, SamplesPeak: 12}}},
		f.gateD.ID: {Nodes: []contracts.PeakNode{{DropPct: floatPtr(15), DaytimeP90BPS: floatPtr(10 * 1e6 / 8), SamplesDay: 12, SamplesPeak: 12}}},
	}
	installScenarioHooks(t, f.s, benches, nil, peaks, nil)

	forecasts := map[int]gateTrafficForecast{
		f.gateB.ID: {QuotaRisk: forecastRiskNone},
		f.gateD.ID: {QuotaRisk: forecastRiskNone},
		f.gateC.ID: {QuotaRisk: forecastRiskUnknown},
	}
	benchCalls := map[int]int{}
	f.s.hooks.advisorGateBenchmark = func(_ context.Context, gateID int) (*contracts.GateBenchmark, error) {
		benchCalls[gateID]++
		return benches[gateID], nil
	}
	f.s.hooks.advisorGateTrafficForecast = func(_ context.Context, gateID int, _ time.Time) (gateTrafficForecast, error) {
		return forecasts[gateID], nil
	}

	// Pass gateB twice to verify deduplication.
	gates := []*ent.Gate{f.gateB, f.gateD, f.gateB}
	gotDaily, err := f.s.gateEligibilityBatch(ctx, gates, gatePurposeDaily, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch daily error: %v", err)
	}
	if benchCalls[f.gateB.ID] != 1 {
		t.Fatalf("expected deduplicated single read for gateB, got %d", benchCalls[f.gateB.ID])
	}

	wantB := evaluateGateEligibility(gateEligibilityInput{
		Gate:       f.gateB,
		Bench:      benches[f.gateB.ID],
		MaxDropPct: floatPtr(10),
		Forecast:   forecasts[f.gateB.ID],
		StealAvg1h: floatPtr(34.0),
	})
	wantD := evaluateGateEligibility(gateEligibilityInput{
		Gate:       f.gateD,
		Bench:      benches[f.gateD.ID],
		MaxDropPct: floatPtr(15),
		Forecast:   forecasts[f.gateD.ID],
		StealAvg1h: floatPtr(3.0),
	})
	if !reflect.DeepEqual(gotDaily[f.gateB.ID], wantB) {
		t.Fatalf("gateB batch mismatch:\ngot =%+v\nwant=%+v", gotDaily[f.gateB.ID], wantB)
	}
	if !reflect.DeepEqual(gotDaily[f.gateD.ID], wantD) {
		t.Fatalf("gateD batch mismatch:\ngot =%+v\nwant=%+v", gotDaily[f.gateD.ID], wantD)
	}
	if gotDaily[f.gateB.ID].Excluded || !gotDaily[f.gateB.ID].hasWarnings() {
		t.Fatalf("gateB should be kept with warning due to 1h steal avg 34.0: %+v", gotDaily[f.gateB.ID])
	}
	if gotDaily[f.gateD.ID].Excluded || gotDaily[f.gateD.ID].hasWarnings() {
		t.Fatalf("gateD should stay normal (1h steal avg 3.0 despite single sample 25.0): reasons=%v warnings=%v", gotDaily[f.gateD.ID].Reasons, gotDaily[f.gateD.ID].Warnings)
	}

	// Verify aiExitID=0 matches daily exactly.
	gotAI0, err := f.s.gateEligibilityBatch(ctx, []*ent.Gate{f.gateB, f.gateD}, gatePurposeAI, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch ai(0) error: %v", err)
	}
	if !reflect.DeepEqual(gotDaily, gotAI0) {
		t.Fatalf("batch ai(0) != daily:\ndaily=%+v\nai0  =%+v", gotDaily, gotAI0)
	}

	// Verify AI latency applied when aiExitID > 0 (gateB is tier-2 warned, not excluded, so it still contributes best RTT).
	gotAI, err := f.s.gateEligibilityBatch(ctx, []*ent.Gate{f.gateB, f.gateD}, gatePurposeAI, aiExitID, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch ai error: %v", err)
	}
	wantAI := map[int]gateEligibilityResult{
		f.gateB.ID: wantB,
		f.gateD.ID: wantD,
	}
	applyAIExitLatency(wantAI, aiExitID)
	if !reflect.DeepEqual(gotAI, wantAI) {
		t.Fatalf("batch ai mismatch:\ngot =%+v\nwant=%+v", gotAI, wantAI)
	}

	// Verify gate with only >1h old sample has nil StealAvg1h and Unknown=true.
	gotOld, err := f.s.gateEligibilityBatch(ctx, []*ent.Gate{f.gateC}, gatePurposeDaily, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch gateC error: %v", err)
	}
	resC := gotOld[f.gateC.ID]
	if resC.Facts.StealAvg1h != nil || !resC.Unknown || resC.Excluded {
		t.Fatalf("gateC unexpected: %+v", resC)
	}
	if !slices.Contains(resC.Facts.Missing, "cpu_steal_1h") || !slices.Contains(resC.Facts.Missing, "benchmark") {
		t.Fatalf("gateC missing = %v", resC.Facts.Missing)
	}

	// Empty input returns empty map without error.
	emptyRes, err := f.s.gateEligibilityBatch(ctx, nil, gatePurposeDaily, 0, now)
	if err != nil || len(emptyRes) != 0 {
		t.Fatalf("empty batch got (%v, %v)", emptyRes, err)
	}

	// Unknown purpose fails explicitly.
	if _, err := f.s.gateEligibilityBatch(ctx, []*ent.Gate{f.gateD}, gateEligibilityPurpose("bogus"), 0, now); err == nil {
		t.Fatalf("expected error for unknown purpose")
	}

	// Read error propagation: must return error containing Gate ID and stage, not partial results.
	boom := errors.New("boom")
	f.s.hooks.advisorGateBenchmark = func(_ context.Context, gateID int) (*contracts.GateBenchmark, error) {
		if gateID == f.gateD.ID {
			return nil, boom
		}
		return benches[gateID], nil
	}
	resErr, err := f.s.gateEligibilityBatch(ctx, []*ent.Gate{f.gateB, f.gateD}, gatePurposeDaily, 0, now)
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("expected wrapped boom error, got (%v, %v)", resErr, err)
	}
	if resErr != nil {
		t.Fatalf("must not return partial results on error, got %v", resErr)
	}
	if !strings.Contains(err.Error(), "基准体检") {
		t.Fatalf("error should contain stage description, got %q", err.Error())
	}

	// Float precision check for avg.
	if gotDaily[f.gateB.ID].Facts.StealAvg1h == nil || math.Abs(*gotDaily[f.gateB.ID].Facts.StealAvg1h-34.0) > 1e-9 {
		t.Fatalf("gateB StealAvg1h = %v, want 34.0", gotDaily[f.gateB.ID].Facts.StealAvg1h)
	}
}

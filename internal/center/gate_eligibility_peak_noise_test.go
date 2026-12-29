package center

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

func mbpsToBPS(mbps float64) float64 {
	return mbps * 1e6 / 8
}

func seedPeakRollupBuckets(t *testing.T, s *Server, gid, nid int, nodeName string, now time.Time, dayCount int, dayBPS float64, peakCount int, peakBPS float64) {
	t.Helper()
	ctx := t.Context()
	// 从昨天开始往前逐日铺小时桶，保证全部落在 7 天窗口内且不与当前未闭合小时重叠。
	// UTC 01:00–09:00 = CST 09:00–17:00（白天 9 桶/天）；
	// UTC 11:00–15:00 = CST 19:00–23:00（晚高峰 5 桶/天）。
	baseDay := now.UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	for i := range dayCount {
		dayOffset := i / 9
		hourUTC := 1 + (i % 9)
		s.Store.Ent.RateHourlyRollup.Create().
			SetGateID(gid).
			SetNodeID(nid).
			SetChainID(0).
			SetBucketAt(baseDay.AddDate(0, 0, -dayOffset).Add(time.Duration(hourUTC) * time.Hour)).
			SetNodeName(nodeName).
			SetP90Bps(dayBPS).
			SetMaxBps(dayBPS).
			SaveX(ctx)
	}
	for i := range peakCount {
		dayOffset := i / 5
		hourUTC := 11 + (i % 5)
		s.Store.Ent.RateHourlyRollup.Create().
			SetGateID(gid).
			SetNodeID(nid).
			SetChainID(0).
			SetBucketAt(baseDay.AddDate(0, 0, -dayOffset).Add(time.Duration(hourUTC) * time.Hour)).
			SetNodeName(nodeName).
			SetP90Bps(peakBPS).
			SetMaxBps(peakBPS).
			SaveX(ctx)
	}
}

func setupPeakNoiseServer(t *testing.T, name string) (*Server, *ent.Gate, *ent.Node, time.Time) {
	t.Helper()
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)

	g := s.Store.Ent.Gate.Create().
		SetName("vps-" + name).
		SetPublicKey("pk-noise-" + name).
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.55").
		SetLastSeenAt(now).
		SaveX(ctx)
	ex := s.Store.Ent.Exit.Create().
		SetTag("exit-noise-" + name).
		SetKind(entexit.KindFreedom).
		SetEnabled(true).
		SaveX(ctx)
	n := s.Store.Ent.Node.Create().
		SetGateID(g.ID).
		SetName("node-" + name).
		SetKernel("xray").
		SetProtocol("hysteria2").
		SetExitID(ex.ID).
		SaveX(ctx)

	// 近 1 小时 CPU steal 26%（低于 30% 硬排除线），其它条件全合格。
	s.Store.Ent.Sample.Create().
		SetScope(sample.ScopeGate).
		SetSubjectID(g.ID).
		SetAt(now.Add(-15 * time.Minute)).
		SetCPUSteal(26.0).
		ExecX(ctx)

	dl := 29.2
	s.hooks.advisorGateBenchmark = func(_ context.Context, gateID int) (*contracts.GateBenchmark, error) {
		return &contracts.GateBenchmark{
			OK:           true,
			GateID:       gateID,
			DownloadMbps: &dl,
			MeasuredAt:   now,
		}, nil
	}
	s.hooks.advisorGateTrafficForecast = func(_ context.Context, _ int, _ time.Time) (gateTrafficForecast, error) {
		return gateTrafficForecast{QuotaRisk: forecastRiskNone}, nil
	}
	return s, g, n, now
}

// 用例 A：6 个白天桶约 0.35 Mbps、2 个晚高峰桶约 0.10 Mbps 的低流量噪声节点，
// 不得把整台合格 VPS 误判为限速机。
func TestGateEligibilityPeakNoiseLowTrafficIgnored(t *testing.T) {
	s, g, n, now := setupPeakNoiseServer(t, "case-a")
	logs := captureLog(t)

	seedPeakRollupBuckets(t, s, g.ID, n.ID, n.Name, now, 6, mbpsToBPS(0.35), 2, mbpsToBPS(0.10))

	got, err := s.gateEligibilityBatch(t.Context(), []*ent.Gate{g}, gatePurposeDaily, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch: %v", err)
	}
	res := got[g.ID]
	if res.Excluded || res.hasWarnings() {
		t.Fatalf("expected gate normal despite low-traffic peak noise, got excluded=%v reasons=%v warnings=%v maxDrop=%v", res.Excluded, res.Reasons, res.Warnings, res.Facts.MaxDropPct)
	}
	if res.Facts.MaxDropPct != nil {
		t.Fatalf("expected MaxDropPct nil for insufficient samples/traffic, got %v", *res.Facts.MaxDropPct)
	}
	if strings.Contains(logs.String(), "gate.eligibility.excluded") || strings.Contains(logs.String(), "gate.eligibility.warned") {
		t.Fatalf("normal gate must not emit gate.eligibility.excluded/warned, got logs:\n%s", logs.String())
	}
}

// 用例 B：白天/晚高峰各 >= 12 桶且白天 P90 40 Mbps、晚高峰 P90 15 Mbps（跌幅 62.5%），
// 应判为不合格并包含「晚高峰跌幅」。
func TestGateEligibilityPeakNoiseRealDropExcluded(t *testing.T) {
	s, g, n, now := setupPeakNoiseServer(t, "case-b")
	seedPeakRollupBuckets(t, s, g.ID, n.ID, n.Name, now, 12, mbpsToBPS(40), 12, mbpsToBPS(15))

	got, err := s.gateEligibilityBatch(t.Context(), []*ent.Gate{g}, gatePurposeDaily, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch: %v", err)
	}
	res := got[g.ID]
	if res.Excluded {
		t.Fatalf("expected gate kept (warned only) for real peak drop, got excluded reasons=%v", res.Reasons)
	}
	joined := strings.Join(res.Warnings, "；")
	if !strings.Contains(joined, "晚高峰跌幅") {
		t.Fatalf("expected warning containing 晚高峰跌幅, got %v", res.Warnings)
	}
	if res.Facts.MaxDropPct == nil || *res.Facts.MaxDropPct < 62.0 || *res.Facts.MaxDropPct > 63.0 {
		t.Fatalf("expected MaxDropPct around 62.5, got %v", res.Facts.MaxDropPct)
	}
}

// 用例 C：边界条件——样本不足（<12）或白天 P90 < 5 Mbps 的节点不参与判定，
// 全部不满足时 MaxDropPct 为 nil 且不触发跌幅排除；刚达阈值（12/12 且白天 P90 = 5 Mbps）仍会触发。
func TestGateEligibilityPeakNoiseInsufficientBoundaries(t *testing.T) {
	cases := []struct {
		name        string
		dayCount    int
		dayMbps     float64
		peakCount   int
		peakMbps    float64
		wantWarned  bool
		wantDropNil bool
	}{
		{"day_samples_11", 11, 40, 12, 10, false, true},
		{"peak_samples_11", 12, 40, 11, 10, false, true},
		{"day_throughput_below_5mbps", 12, 4.9, 12, 0.5, false, true},
		{"exact_threshold_warned", 12, 5.0, 12, 2.0, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, g, n, now := setupPeakNoiseServer(t, tc.name)
			seedPeakRollupBuckets(t, s, g.ID, n.ID, n.Name, now, tc.dayCount, mbpsToBPS(tc.dayMbps), tc.peakCount, mbpsToBPS(tc.peakMbps))

			got, err := s.gateEligibilityBatch(t.Context(), []*ent.Gate{g}, gatePurposeDaily, 0, now)
			if err != nil {
				t.Fatalf("gateEligibilityBatch: %v", err)
			}
			res := got[g.ID]
			if res.Excluded {
				t.Fatalf("peak drop must never exclude gate, got reasons=%v", res.Reasons)
			}
			if res.hasWarnings() != tc.wantWarned {
				t.Fatalf("hasWarnings = %v, want %v (warnings=%v, maxDrop=%v)", res.hasWarnings(), tc.wantWarned, res.Warnings, res.Facts.MaxDropPct)
			}
			if (res.Facts.MaxDropPct == nil) != tc.wantDropNil {
				t.Fatalf("MaxDropPct = %v, want nil=%v", res.Facts.MaxDropPct, tc.wantDropNil)
			}
		})
	}
}

// 用例 D：被排除时记 gate.eligibility.excluded trace，带 gate_id/purpose/reasons 以及触发跌幅的
// node_id/drop_pct/samples_day/samples_peak，且不泄露 VPS 公网 IP 或凭据。
func TestGateEligibilityPeakNoiseExcludedTrace(t *testing.T) {
	s, g, n, now := setupPeakNoiseServer(t, "case-d")
	logs := captureLog(t)

	// 节点 1：14 白天 / 13 晚高峰，40 Mbps -> 15 Mbps（62.5% 跌幅），应触发排除并出现在 trace 中。
	seedPeakRollupBuckets(t, s, g.ID, n.ID, n.Name, now, 14, mbpsToBPS(40), 13, mbpsToBPS(15))

	got, err := s.gateEligibilityBatch(t.Context(), []*ent.Gate{g}, gatePurposeAI, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch: %v", err)
	}
	if got[g.ID].Excluded || !got[g.ID].hasWarnings() {
		t.Fatalf("expected gate warned (not excluded): %+v", got[g.ID])
	}

	var warnedLine string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "operation=gate.eligibility.warned") {
			warnedLine = line
			break
		}
	}
	if warnedLine == "" {
		t.Fatalf("expected gate.eligibility.warned log line, got:\n%s", logs.String())
	}
	for _, want := range []string{
		"gate_id=" + strconv.Itoa(g.ID),
		"purpose=ai",
		"warnings=",
		"晚高峰跌幅",
		"node_id=" + strconv.Itoa(n.ID),
		"drop_pct=62.5",
		"samples_day=14",
		"samples_peak=13",
	} {
		if !strings.Contains(warnedLine, want) {
			t.Fatalf("warned trace missing %q in:\n%s", want, warnedLine)
		}
	}
	for _, forbidden := range []string{"203.0.113.55", "pk-noise-case-d"} {
		if strings.Contains(warnedLine, forbidden) {
			t.Fatalf("warned trace leaked sensitive value %q in:\n%s", forbidden, warnedLine)
		}
	}
}

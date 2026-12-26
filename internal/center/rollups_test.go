package center

import (
	"math"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
)

func TestRollupRateUsesOriginalSamplesAndPeakWindow(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)
	direct := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid)).OnlyX(ctx)
	n := s.Store.Ent.Node.Create().SetGateID(gid).SetExitID(direct.ID).SetName("rate-node").SetKernel("xray").SetProtocol("vless").SetPort(24101).SaveX(ctx)
	base := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for hour := 0; hour < 9; hour++ {
		bytes := int64(rateMinMinuteBytes + 100)
		s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(n.ID).SetAt(base.Add(-12*time.Hour + time.Duration(hour)*time.Hour)).SetBytes(bytes).SetSeconds(float64(bytes)).SaveX(ctx)
	}
	for i := 0; i < 60; i++ {
		bytes := int64(rateMinMinuteBytes + 100)
		s.Store.Ent.RateSample.Create().SetUserID(i + 2).SetNodeID(n.ID).SetAt(base.Add(time.Duration(i) * time.Second)).SetBytes(bytes).SetSeconds(float64(bytes) / 10000).SaveX(ctx)
	}
	s.Store.Ent.RateSample.Create().SetUserID(1000).SetNodeID(n.ID).SetAt(base.Add(61 * time.Second)).SetBytes(rateMinMinuteBytes - 1).SetSeconds(1).SaveX(ctx)
	s.Store.Ent.RateSample.Create().SetUserID(1001).SetNodeID(n.ID).SetAt(base.Add(62 * time.Second)).SetBytes(rateMinMinuteBytes + 100).SetSeconds(0).SaveX(ctx)
	if err := s.rollupRateSamples(ctx, gid, base.Add(-12*time.Hour), base.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	day := s.Store.Ent.RateDailyRollup.Query().Where(ratedailyrollup.GateIDEQ(gid), ratedailyrollup.NodeIDEQ(n.ID)).OnlyX(ctx)
	if day.P50Bps == nil || math.Abs(*day.P50Bps-10000) > .01 || day.P90Bps == nil || math.Abs(*day.P90Bps-10000) > .01 || day.MaxBps == nil || math.Abs(*day.MaxBps-10000) > .01 || day.PeakP90Bps == nil || math.Abs(*day.PeakP90Bps-10000) > .01 {
		t.Fatalf("daily original-sample percentiles mismatch: p90=%v peak=%v", day.P90Bps, day.PeakP90Bps)
	}
	if day.ValidMinutes != 10 || day.TotalBytes != int64(69)*(rateMinMinuteBytes+100) {
		t.Fatalf("daily counts mismatch: %+v", day)
	}
	hour := s.Store.Ent.RateHourlyRollup.Query().Where(ratehourlyrollup.GateIDEQ(gid), ratehourlyrollup.NodeIDEQ(n.ID), ratehourlyrollup.BucketAtEQ(base.Truncate(time.Hour))).OnlyX(ctx)
	if hour.P50Bps == nil || math.Abs(*hour.P50Bps-10000) > .01 || hour.P90Bps == nil || math.Abs(*hour.P90Bps-10000) > .01 || hour.MaxBps == nil || math.Abs(*hour.MaxBps-10000) > .01 {
		t.Fatalf("hourly p90 mismatch: %v", hour.P90Bps)
	}
	lowHour := s.Store.Ent.RateHourlyRollup.Query().Where(ratehourlyrollup.GateIDEQ(gid), ratehourlyrollup.NodeIDEQ(n.ID), ratehourlyrollup.BucketAtEQ(base.Add(-12*time.Hour))).OnlyX(ctx)
	if lowHour.P90Bps == nil || math.Abs(*lowHour.P90Bps-1) > .01 {
		t.Fatalf("low-rate hourly bucket mismatch: %v", lowHour.P90Bps)
	}
}

func TestRollupGateDailyUptimeTrafficAndTargetFlush(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	first, second := pairFakeGate(t, admin), pairFakeGate(t, admin)
	now := time.Date(2026, 12, 22, 12, 30, 14, 0, time.UTC)
	minute := now.Truncate(time.Minute)
	for _, at := range []time.Time{minute.Add(-time.Minute), minute.Add(10 * time.Second)} {
		s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(int(first.id)).SetAt(at).SaveX(ctx)
	}
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(int(second.id)).SetAt(minute).SaveX(ctx)
	day := now.Format("2006-01-02")
	s.Store.Ent.Resource.Create().SetKind(gateTrafficDailyKind).SetKey(day + ":" + itoa(int(first.id))).SetOwnerID(int(first.id)).SetData(map[string]any{"day": day, "gate_id": int(first.id), "rx": "321", "tx": "654", "billed": "975"}).ExecX(ctx)
	if err := s.flushGateRollups(ctx, int(first.id), now); err != nil {
		t.Fatal(err)
	}
	hour := s.Store.Ent.GateHourlyRollup.Query().Where(gatehourlyrollup.GateIDEQ(int(first.id)), gatehourlyrollup.BucketAtEQ(minute.Truncate(time.Hour))).OnlyX(ctx)
	if hour.SampleCount != 2 || hour.OnlineMinutes != 2 {
		t.Fatalf("target hourly rollup omitted samples or online minutes: %+v", hour)
	}
	if s.Store.Ent.GateHourlyRollup.Query().Where(gatehourlyrollup.GateIDEQ(int(second.id))).ExistX(ctx) {
		t.Fatal("flush wrote another Gate")
	}
	daily := s.Store.Ent.GateDailyRollup.Query().Where(gatedailyrollup.GateIDEQ(int(first.id)), gatedailyrollup.DayEQ(day)).OnlyX(ctx)
	elapsed := max(1, int(now.Sub(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC))/time.Minute))
	wantUptime := math.Min(100, 2/float64(elapsed)*100)
	if daily.OnlineMinutes != 2 || daily.UptimePct == nil || math.Abs(*daily.UptimePct-wantUptime) > .01 || daily.RxBytes != 321 || daily.TxBytes != 654 {
		t.Fatalf("daily rollup mismatch: %+v want uptime %.2f", daily, wantUptime)
	}
	if s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind)).CountX(ctx) != 1 {
		t.Fatal("traffic fixture missing")
	}
}

func TestRollupHistoryFollowsConfiguredDetailDays(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)
	direct := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid)).OnlyX(ctx)
	n := s.Store.Ent.Node.Create().SetGateID(gid).SetExitID(direct.ID).SetName("detail-node").SetKernel("xray").SetProtocol("vless").SetPort(24102).SaveX(ctx)

	cur := mustJSON(t, admin, "GET", "/api/v1/admin/settings/retention", nil, 200)
	policy := cur["policy"].(map[string]any)
	policy["detail_days"] = 14
	policy["hourly_days"] = 30
	policy["daily_days"] = 90
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/retention", map[string]any{
		"revision": cur["revision"],
		"policy":   policy,
	}, 200)

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	oldAt := now.Add(-11 * 24 * time.Hour)
	cpu := 28.5
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(gid).SetAt(oldAt).SetCPU(cpu).SaveX(ctx)
	s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(n.ID).SetAt(oldAt).SetBytes(2 << 20).SetSeconds(2).SaveX(ctx)

	if err := s.RollupHistory(ctx, now); err != nil {
		t.Fatal(err)
	}
	day := oldAt.UTC().Format("2006-01-02")
	hour := oldAt.UTC().Truncate(time.Hour)
	if !s.Store.Ent.GateHourlyRollup.Query().Where(gatehourlyrollup.GateIDEQ(gid), gatehourlyrollup.BucketAtEQ(hour)).ExistX(ctx) {
		t.Fatal("missing GateHourlyRollup for 11d old sample under 14d detail retention")
	}
	if !s.Store.Ent.GateDailyRollup.Query().Where(gatedailyrollup.GateIDEQ(gid), gatedailyrollup.DayEQ(day)).ExistX(ctx) {
		t.Fatal("missing GateDailyRollup for 11d old sample under 14d detail retention")
	}
	if !s.Store.Ent.RateHourlyRollup.Query().Where(ratehourlyrollup.GateIDEQ(gid), ratehourlyrollup.NodeIDEQ(n.ID), ratehourlyrollup.BucketAtEQ(hour)).ExistX(ctx) {
		t.Fatal("missing RateHourlyRollup for 11d old rate sample under 14d detail retention")
	}
	if !s.Store.Ent.RateDailyRollup.Query().Where(ratedailyrollup.GateIDEQ(gid), ratedailyrollup.NodeIDEQ(n.ID), ratedailyrollup.DayEQ(day)).ExistX(ctx) {
		t.Fatal("missing RateDailyRollup for 11d old rate sample under 14d detail retention")
	}
}

package center

import (
	"math"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

func TestHistoryRecordsKnownZeroAndLeavesGapsUnknown(t *testing.T) {
	parallelTest(t)
	_, admin, g := setupGate(t)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "h@example.test"}, 200)
	uid := int(u["id"].(float64))
	key := ""
	for _, cred := range g.config(0).Credentials {
		if cred.UserKey == userKey(uid) {
			key = cred.StatsKey
		}
	}

	// 还没有任何上报：全部是未知（null），不是 0。
	points := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/history?hours=1", nil, 200)["points"].([]any)
	if len(points) != 60 {
		t.Fatalf("points = %d", len(points))
	}
	for _, p := range points {
		if p.(map[string]any)["traffic"] != nil {
			t.Fatalf("no data must be unknown: %v", p)
		}
	}
	// 计数不可用的上报不记；可用的上报即使没有增量也记为 0，之后的增量累加。
	meter := func(seq int64, status string, down int64) {
		rep := contracts.MeterReport{Protocol: 2, Epoch: "e1", Seq: seq, Status: status, Usage: []contracts.MeterSample{{StatsKey: key, Down: down}}}
		if code, _ := g.call("POST", "/api/v1/agent/meter", rep); code != 200 {
			t.Fatalf("meter = %d", code)
		}
	}
	meter(1, "unavailable", 0)
	last := func(path string) map[string]any {
		ps := mustJSON(t, admin, "GET", path, nil, 200)["points"].([]any)
		return ps[len(ps)-1].(map[string]any)
	}
	if p := last("/api/v1/admin/users/" + itoa(uid) + "/history"); p["traffic"] != nil {
		t.Fatalf("unavailable counters must stay unknown: %v", p)
	}
	meter(2, "fresh", 0)
	if p := last("/api/v1/admin/users/" + itoa(uid) + "/history"); p["traffic"] != float64(0) {
		t.Fatalf("known zero = %v", p)
	}
	meter(3, "fresh", 5000)
	meter(4, "fresh", 8000)
	if p := last("/api/v1/admin/users/" + itoa(uid) + "/history?hours=24"); p["traffic"] != float64(8000) {
		t.Fatalf("user traffic = %v", p)
	}
	if p := last("/api/v1/admin/gates/" + itoa(int(g.id)) + "/history?hours=6"); p["traffic"] != float64(8000) {
		t.Fatalf("gate traffic = %v", p)
	}
	// 心跳的主机观测：读到的字段记下，读不到的保持未知。
	cpu, total, used := 12.5, uint64(4<<30), uint64(1<<30)
	heartbeat(t, g, contracts.Heartbeat{Host: &contracts.HostSample{ObservedAt: time.Now(), CPUPercent: &cpu, MemTotal: &total, MemUsed: &used}})
	p := last("/api/v1/admin/gates/" + itoa(int(g.id)) + "/history")
	if p["cpu"] != 12.5 || p["mem_used"] != float64(1<<30) || p["disk_used"] != nil {
		t.Fatalf("host point = %v", p)
	}
}

func TestHeartbeatExtendedValidationAndTelemetryAndSampleFields(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Invalid extended fields must be rejected by validHeartbeatHost.
	badVal := math.NaN()
	if validHeartbeatHost(&contracts.HostSample{ObservedAt: now, Load5: &badVal}, now) {
		t.Fatal("accepted NaN Load5")
	}
	neg := -1.0
	if validHeartbeatHost(&contracts.HostSample{ObservedAt: now, NetRxBps: &neg}, now) {
		t.Fatal("accepted negative NetRxBps")
	}
	swapTotal, swapUsed := uint64(100), uint64(200)
	if validHeartbeatHost(&contracts.HostSample{ObservedAt: now, SwapTotal: &swapTotal, SwapUsed: &swapUsed}, now) {
		t.Fatal("accepted SwapUsed > SwapTotal")
	}
	longStr := string(make([]byte, 256))
	if validHeartbeatHost(&contracts.HostSample{ObservedAt: now, CPUModel: &longStr}, now) {
		t.Fatal("accepted overly long CPUModel")
	}
	negConns := -5
	if validHeartbeatHost(&contracts.HostSample{ObservedAt: now, TCPConns: &negConns}, now) {
		t.Fatal("accepted negative TCPConns")
	}

	// Simulate gate previously offline so next heartbeat triggers "gate" nudge and telemetry broadcast.
	obs, err := s.Store.GateObservation(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if obs == nil {
		t.Fatal("missing initial gate observation")
	}
	obs.SeenAt = now.Add(-2 * time.Minute)
	if err := s.Store.SetGateObservation(ctx, int(g.id), *obs); err != nil {
		t.Fatal(err)
	}
	_, seqBefore, _ := s.events.since(^uint64(0))
	_, telSeqBefore := s.events.telemetrySince(0)

	cpu, load1, load5, load15 := 22.5, 1.25, 1.5, 1.75
	steal := 3.5
	rxBytes, txBytes := uint64(10000), uint64(20000)
	rxBps, txBps := 1250.5, 2500.5
	st, su := uint64(2<<30), uint64(512<<20)
	tcpC, udpC, cores := 42, 7, 4
	model, virt, osName, kver := "AMD EPYC", "kvm", "Debian 12", "6.1.0"
	heartbeat(t, g, contracts.Heartbeat{
		Host: &contracts.HostSample{
			ObservedAt:     time.Now().UTC(),
			CPUPercent:     &cpu,
			CPUCores:       &cores,
			CPUModel:       &model,
			Virtualization: &virt,
			OSName:         &osName,
			KernelVersion:  &kver,
			Load1:          &load1,
			Load5:          &load5,
			Load15:         &load15,
			SwapTotal:      &st,
			SwapUsed:       &su,
			NetRxBytes:     &rxBytes,
			NetTxBytes:     &txBytes,
			NetRxBps:       &rxBps,
			NetTxBps:       &txBps,
			TCPConns:       &tcpC,
			UDPConns:       &udpC,
			Health:         &contracts.HealthCheck{CPUSteal: &steal},
		},
	})

	row := s.Store.Ent.Sample.Query().
		Where(sample.ScopeEQ(sample.ScopeGate), sample.SubjectIDEQ(int(g.id))).
		Order(sample.ByAt()).
		AllX(ctx)
	if len(row) == 0 {
		t.Fatal("expected Sample row created")
	}
	latest := row[len(row)-1]
	if latest.Load1 == nil || *latest.Load1 != load1 || latest.CPUSteal == nil || *latest.CPUSteal != steal || latest.NetRxBps == nil || *latest.NetRxBps != rxBps || latest.NetTxBps == nil || *latest.NetTxBps != txBps {
		t.Fatalf("sample extended fields mismatch: %+v", latest)
	}

	telItems, telSeqAfter := s.events.telemetrySince(telSeqBefore)
	if telSeqAfter == telSeqBefore || len(telItems) == 0 {
		t.Fatalf("expected telemetry broadcast, items=%+v", telItems)
	}
	if telItems[0].GateID != int(g.id) || !telItems[0].Online || telItems[0].CPUSteal == nil || *telItems[0].CPUSteal != steal || telItems[0].TCPConns == nil || *telItems[0].TCPConns != tcpC {
		t.Fatalf("telemetry payload mismatch: %+v", telItems[0])
	}

	nudges, _, _ := s.events.since(seqBefore)
	sawGateNudge := false
	for _, n := range nudges {
		if n.Kind == "gate" && n.Key == itoa(int(g.id)) {
			sawGateNudge = true
		}
	}
	if !sawGateNudge {
		t.Fatalf("expected gate nudge on offline recovery, got %+v", nudges)
	}
	_ = admin
}

func TestGateHistoryRangesAndArchiveFallback(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)

	// Non-admin user must get 403.
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "viewer-hist@example.test", "password": "Passw0rd-hist"}, 200)
	_ = u
	norm := login(t, s, "viewer-hist@example.test", "Passw0rd-hist")
	mustJSON(t, norm, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/history?range=1h", nil, 403)

	// Invalid range / id returns 400; missing gate returns 404.
	mustJSON(t, admin, "GET", "/api/v1/admin/gates/abc/history", nil, 400)
	mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/history?range=bad", nil, 400)
	mustJSON(t, admin, "GET", "/api/v1/admin/gates/99999/history?range=7d", nil, 404)

	// 7d falls back to GateHourlyRollup when Sample table has no rows; 30d reads GateHourlyRollup; 90d reads GateDailyRollup.
	now := time.Now().UTC()
	hourAt := now.Truncate(time.Hour).Add(-2 * time.Hour)
	cpuAvg, cpuMax, memAvg, diskMax := 33.5, 81.0, float64(512<<20), float64(4<<30)
	s.Store.Ent.GateHourlyRollup.Create().
		SetGateID(gid).SetBucketAt(hourAt).
		SetCPUAvg(cpuAvg).SetCPUMax(cpuMax).SetMemAvg(memAvg).SetDiskMax(diskMax).
		SetLoad1Avg(1.1).SetStealAvg(2.2).SetRxBpsAvg(1000).SetTxBpsAvg(2000).
		SetSampleCount(10).SetOnlineMinutes(30).
		ExecX(ctx)
	memTotal := uint64(1 << 30)
	diskTotal := uint64(16 << 30)
	s.Store.Ent.Gate.UpdateOneID(gid).SetHost(map[string]any{"mem_total": float64(memTotal), "disk_total": float64(diskTotal)}).ExecX(ctx)

	res7d := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/history?range=7d", nil, 200)
	if res7d["granularity"] != "hour" || res7d["archived"] != false {
		t.Fatalf("unexpected 7d meta: %v", res7d)
	}
	found7d := false
	for _, raw := range res7d["points"].([]any) {
		pt := raw.(map[string]any)
		if pt["cpu"] == cpuAvg && pt["cpu_max"] == cpuMax && pt["mem_pct"] == float64(50) && pt["disk_pct"] == float64(25) && pt["uptime_pct"] == float64(50) {
			found7d = true
		}
	}
	if !found7d {
		t.Fatalf("7d hourly rollup fallback missing expected point: %v", res7d["points"])
	}

	res30d := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/history?range=30d", nil, 200)
	if res30d["granularity"] != "hour" || len(res30d["points"].([]any)) == 0 {
		t.Fatalf("unexpected 30d response: %v", res30d)
	}

	today := now.Format("2006-01-02")
	uptime := 98.5
	s.Store.Ent.GateDailyRollup.Create().
		SetGateID(gid).SetDay(today).
		SetCPUAvg(20).SetCPUMax(75).SetMemAvg(memAvg).SetDiskMax(diskMax).
		SetUptimePct(uptime).SetRxBytes(100).SetTxBytes(200).
		ExecX(ctx)
	res90d := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/history?range=90d", nil, 200)
	if res90d["granularity"] != "day" {
		t.Fatalf("unexpected 90d granularity: %v", res90d)
	}
	pts90 := res90d["points"].([]any)
	last90 := pts90[len(pts90)-1].(map[string]any)
	if last90["traffic"] != float64(300) || last90["uptime_pct"] != uptime || last90["cpu_max"] != float64(75) {
		t.Fatalf("90d last point mismatch: %v", last90)
	}
	// Missing earlier days stay nil (not zero-filled).
	if pts90[0].(map[string]any)["traffic"] != nil || pts90[0].(map[string]any)["uptime_pct"] != nil {
		t.Fatalf("missing day must stay nil: %v", pts90[0])
	}

	// Archived Gate history must work with archived=true.
	archID := 777
	s.Store.Ent.GateArchive.Create().SetGateID(archID).SetName("retired").SetRole("worker").SetCreatedAt(now.Add(-48 * time.Hour)).SetDeletedAt(now).ExecX(ctx)
	s.Store.Ent.GateDailyRollup.Create().SetGateID(archID).SetDay(today).SetUptimePct(88.0).SetRxBytes(50).SetTxBytes(60).ExecX(ctx)
	archRes := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(archID)+"/history?range=90d", nil, 200)
	if archRes["archived"] != true {
		t.Fatalf("expected archived=true, got %v", archRes)
	}
}

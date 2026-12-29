package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/nodeprobehistory"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/packages/contracts"
)

func ok() nodeHealth   { return nodeHealth{Status: "ok"} }
func down() nodeHealth { return nodeHealth{Status: "down"} }
func rate(bps float64) rateStat {
	if bps == 0 {
		return rateStat{}
	}
	return rateStat{P90: bps, Minutes: 10, From: "self"}
}

func TestRankEntriesByRate(t *testing.T) {
	parallelTest(t)
	in := rankInput{keys: []string{"slow", "fast", "unknown", "down"}, health: []nodeHealth{ok(), ok(), ok(), down()}, rates: []rateStat{rate(1e6), rate(9e6), rate(0), rate(20e6)}}
	r := rankEntries(in)
	if r[0].Rank != 2 || r[1].Rank != 1 || r[2].Rank != 3 || r[3].Rank != 0 {
		t.Fatal(r)
	}
	for i := range r {
		if r[i].Index != i {
			t.Fatal("排名改变输出顺序")
		}
	}
}

func TestP90(t *testing.T) {
	parallelTest(t)
	v := []float64{}
	for i := 1; i <= 10; i++ {
		v = append(v, float64(i))
	}
	if p90(v) != 9 || p90([]float64{3}) != 3 || p90(nil) != 0 {
		t.Fatalf("p90 = %v", p90(v))
	}
}

// 速率来自 Gate 按凭据上报的计数：相邻两次的下载增量 / 间隔；内核重启（纪元变化）与间隔过长不算。
func TestMeterRecordsRate(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "carol@example.test", "password": "Passw0rd-carol", "all_nodes": true}, 200)
	uid := int(created["id"].(float64))
	cred := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(nid)).OnlyX(ctx)
	report := func(seq int64, epoch string, down int64) {
		t.Helper()
		if code, body := g.call("POST", "/api/v1/agent/meter", contracts.MeterReport{Protocol: 2, Revision: 1, Epoch: epoch, Seq: seq, Status: "fresh",
			Usage: []contracts.MeterSample{{StatsKey: cred.StatsKey, Down: down}}}); code != 200 {
			t.Fatalf("meter = %d %s", code, body)
		}
	}
	report(1, "e1", 1000) // 第一次：没有上一次的时间，只记账
	if n := s.Store.Ent.RateSample.Query().CountX(ctx); n != 0 {
		t.Fatalf("first report must not record a rate: %d", n)
	}
	// 让上一次看起来是 10 秒前，再报 10 MB
	s.Store.Ent.Credential.UpdateOneID(cred.ID).SetMeterAt(time.Now().Add(-10 * time.Second)).ExecX(ctx)
	report(2, "e1", 1000+10<<20)
	rows := s.Store.Ent.RateSample.Query().Where(ratesample.UserIDEQ(uid), ratesample.NodeIDEQ(nid)).AllX(ctx)
	if len(rows) != 1 || rows[0].Bytes != 10<<20 || rows[0].Seconds < 9 || rows[0].Seconds > 12 {
		t.Fatalf("rate sample = %+v", rows)
	}
	// 内核重启（新纪元）：不算速率
	s.Store.Ent.Credential.UpdateOneID(cred.ID).SetMeterAt(time.Now().Add(-10 * time.Second)).ExecX(ctx)
	report(1, "e2", 5<<20)
	if b := s.Store.Ent.RateSample.Query().OnlyX(ctx).Bytes; b != 10<<20 {
		t.Fatalf("restart must not add rate bytes: %d", b)
	}
	// 断线很久后的第一次上报：不算速率
	s.Store.Ent.Credential.UpdateOneID(cred.ID).SetMeterAt(time.Now().Add(-time.Hour)).ExecX(ctx)
	report(2, "e2", 50<<20)
	if b := s.Store.Ent.RateSample.Query().OnlyX(ctx).Bytes; b != 10<<20 {
		t.Fatalf("long gap must not add rate bytes: %d", b)
	}
	s.Store.Ent.RateSample.Update().SetAt(minuteOf(time.Now()).Add(-time.Minute)).ExecX(ctx)
	now := time.Now()
	ownMap, err := s.userRatesAt(ctx, uid, now)
	if err != nil {
		t.Fatal(err)
	}
	allMap, err := s.nodeRatesAt(ctx, []int{nid}, now)
	if err != nil {
		t.Fatal(err)
	}
	own, all := ownMap[pathKey(nid, 0)], allMap[nid]
	if !own.known() || own.From != "self" || all.From != "all" || own.P90 < 800_000 || own.P90 > 1_200_000 {
		t.Fatalf("rates own=%+v all=%+v", own, all)
	}
	// 代理页的节点与排序带上速率
	carol := login(t, s, "carol@example.test", "Passw0rd-carol")
	v := mustJSON(t, carol, "GET", "/api/v1/proxy", nil, 200)
	r := v["ranking"].([]any)[0].(map[string]any)["rate"].(map[string]any)
	if r["from"] != "self" || r["minutes"].(float64) != 1 {
		t.Fatalf("proxy ranking rate = %v", r)
	}
}

func TestRateHistoryEndpointAndArchiveFallback(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)
	now := time.Now().UTC()
	hourAt := now.Truncate(time.Hour).Add(-time.Hour)
	day := now.Format("2006-01-02")

	s.Store.Ent.RateHourlyRollup.Create().
		SetGateID(gid).SetNodeID(51).SetChainID(0).SetBucketAt(hourAt).SetNodeName("fallback-node").
		SetP50Bps(1000).SetP90Bps(2000).SetMaxBps(3000).SetValidMinutes(5).SetTotalBytes(1024).
		ExecX(ctx)
	s.Store.Ent.RateDailyRollup.Create().
		SetGateID(gid).SetNodeID(51).SetChainID(0).SetDay(day).SetNodeName("fallback-node").
		SetP50Bps(1100).SetP90Bps(2100).SetPeakP90Bps(2500).SetMaxBps(3200).SetValidMinutes(12).SetTotalBytes(4096).
		ExecX(ctx)
	s.Store.Ent.NodeProbeHistory.Create().
		SetGateID(gid).SetNodeID(51).SetNodeName("fallback-node").SetAt(now.Add(-10 * time.Minute)).
		SetStatus("passed").SetTCPMs(25).SetUDPStatus("passed").SetProbeBps(500000).SetLocation("gate").SetExecutionGateID(gid).
		ExecX(ctx)

	mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/rates?range=1h", nil, 400)
	mustJSON(t, admin, "GET", "/api/v1/admin/gates/99999/rates?range=7d", nil, 404)

	r7 := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/rates?range=7d", nil, 200)
	if r7["granularity"] != "hour" || r7["archived"] != false || len(r7["series"].([]any)) != 1 || len(r7["probes"].([]any)) != 1 {
		t.Fatalf("unexpected 7d rates: %v", r7)
	}
	r90 := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/rates?range=90d", nil, 200)
	if r90["granularity"] != "day" {
		t.Fatalf("unexpected 90d granularity: %v", r90)
	}
	pt90 := r90["series"].([]any)[0].(map[string]any)["points"].([]any)[0].(map[string]any)
	if pt90["peak_p90_bps"] != float64(2500) {
		t.Fatalf("missing peak_p90_bps in 90d rates: %v", pt90)
	}

	// Archived Gate with NodeNamesJSON fallback.
	archID := 606
	s.Store.Ent.GateArchive.Create().
		SetGateID(archID).SetName("arch-rate").SetRole("worker").
		SetNodeNamesJSON(map[string]string{"node:88": "archived-hk"}).
		SetCreatedAt(now.Add(-24 * time.Hour)).SetDeletedAt(now).ExecX(ctx)
	s.Store.Ent.RateHourlyRollup.Create().
		SetGateID(archID).SetNodeID(88).SetChainID(0).SetBucketAt(hourAt).
		SetP50Bps(500).SetP90Bps(900).SetMaxBps(1200).ExecX(ctx)
	archRates := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(archID)+"/rates?range=30d", nil, 200)
	if archRates["archived"] != true {
		t.Fatalf("expected archived=true, got %v", archRates)
	}
	sr := archRates["series"].([]any)[0].(map[string]any)
	if sr["node_name"] != "archived-hk" {
		t.Fatalf("expected node_name from GateArchive, got %v", sr)
	}
}

func TestProbeHistoryRecordedOnNodeProbe(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	nResp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	n := s.Store.Ent.Node.Query().Where(node.IDEQ(int(nResp["id"].(float64)))).OnlyX(ctx)
	bps := 250000.0
	res := nodeTestResult{
		Status:          "passed",
		At:              time.Now().UTC(),
		Location:        "gate",
		ExecutionGateID: int(g.id),
		TCP:             nodeprobe.Check{Status: "passed", LatencyMS: 18},
		UDP:             nodeprobe.Check{Status: "passed"},
		ProbeBps:        &bps,
	}
	if err := s.recordNodeProbeHistory(ctx, n, res); err != nil {
		t.Fatal(err)
	}
	rows := s.Store.Ent.NodeProbeHistory.Query().Where(nodeprobehistory.GateIDEQ(int(g.id)), nodeprobehistory.NodeIDEQ(n.ID)).AllX(ctx)
	if len(rows) != 1 || rows[0].Status != "passed" || rows[0].TCPMs == nil || *rows[0].TCPMs != 18 || rows[0].ProbeBps == nil || *rows[0].ProbeBps != bps {
		t.Fatalf("probe history mismatch: %+v", rows)
	}
}

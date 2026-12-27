package center

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func seedPeakNode(t *testing.T, s *Server, name string) (int, int, int) {
	t.Helper()
	ctx := t.Context()
	g := s.Store.Ent.Gate.Create().
		SetName("peak-gate-" + name).
		SetPublicKey("pk-peak-" + name).
		SetStatus(gate.StatusActive).
		SetLastSeenAt(time.Now().UTC()).
		SaveX(ctx)
	ex := s.Store.Ent.Exit.Create().
		SetTag("exit-" + name).
		SetKind(entexit.KindFreedom).
		SaveX(ctx)
	n := s.Store.Ent.Node.Create().
		SetGateID(g.ID).
		SetName(name).
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(ex.ID).
		SaveX(ctx)
	return g.ID, n.ID, ex.ID
}

func TestPeakCompareWindowsAndDropPct(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gid, nid, exitID := seedPeakNode(t, s, "node-a")

	// 以昨天（UTC）为基准，保证落在 7 天窗口内。
	base := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	addRollup := func(hourUTC, chainID int, p90, max float64) {
		s.Store.Ent.RateHourlyRollup.Create().
			SetGateID(gid).
			SetNodeID(nid).
			SetChainID(chainID).
			SetBucketAt(base.Add(time.Duration(hourUTC) * time.Hour)).
			SetNodeName("node-a").
			SetP90Bps(p90).
			SetMaxBps(max).
			SaveX(ctx)
	}
	// UTC 01:00 = CST 09:00 → 白天
	addRollup(1, 0, 100, 150)
	// UTC 09:00 = CST 17:00 → 白天（上限）
	addRollup(9, 0, 200, 260)
	// UTC 10:00 = CST 18:00 → 丢弃
	addRollup(10, 0, 999, 999)
	// UTC 11:00 = CST 19:00 → 晚高峰
	addRollup(11, 0, 50, 90)
	// UTC 15:00 = CST 23:00 → 晚高峰（上限）
	addRollup(15, 0, 100, 120)
	// UTC 16:00 = CST 00:00 → 丢弃
	addRollup(16, 0, 888, 888)
	// chain_id != 0 → 排除
	addRollup(2, 7, 777, 777)

	w := admin.do("GET", "/api/v1/admin/gates/"+itoa(gid)+"/peak-compare?days=7", nil, nil)
	if w.Code != 200 {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	var pc contracts.PeakCompare
	if err := json.Unmarshal(w.Body.Bytes(), &pc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if pc.RangeDays != 7 || pc.DaytimeWindow != "09:00-18:00 CST" || pc.PeakWindow != "19:00-24:00 CST" {
		t.Fatalf("unexpected header: %+v", pc)
	}
	if len(pc.Nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(pc.Nodes))
	}
	got := pc.Nodes[0]
	if got.NodeID != nid || got.Name != "node-a" || got.ExitID == nil || *got.ExitID != exitID {
		t.Fatalf("unexpected node meta: %+v", got)
	}
	if got.SamplesDay != 2 || got.SamplesPeak != 2 {
		t.Fatalf("samples = (%d, %d), want (2, 2)", got.SamplesDay, got.SamplesPeak)
	}
	// p90([100, 200]) = 200, p90([50, 100]) = 100, drop = (200-100)/200*100 = 50
	if got.DaytimeP90BPS == nil || *got.DaytimeP90BPS != 200 {
		t.Fatalf("daytime_p90_bps = %v, want 200", got.DaytimeP90BPS)
	}
	if got.PeakP90BPS == nil || *got.PeakP90BPS != 100 {
		t.Fatalf("peak_p90_bps = %v, want 100", got.PeakP90BPS)
	}
	if got.DaytimeMaxBPS == nil || *got.DaytimeMaxBPS != 260 {
		t.Fatalf("daytime_max_bps = %v, want 260", got.DaytimeMaxBPS)
	}
	if got.PeakMaxBPS == nil || *got.PeakMaxBPS != 120 {
		t.Fatalf("peak_max_bps = %v, want 120", got.PeakMaxBPS)
	}
	if got.DropPct == nil || math.Abs(*got.DropPct-50) > 1e-6 {
		t.Fatalf("drop_pct = %v, want 50", got.DropPct)
	}
}

func TestPeakCompareOnlyDaytimeReturnsJSONNull(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gid, nid, _ := seedPeakNode(t, s, "node-day-only")

	base := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	// UTC 01:00 = CST 09:00 → 仅白天有样本
	s.Store.Ent.RateHourlyRollup.Create().
		SetGateID(gid).
		SetNodeID(nid).
		SetChainID(0).
		SetBucketAt(base.Add(1 * time.Hour)).
		SetNodeName("node-day-only").
		SetP90Bps(120).
		SetMaxBps(180).
		SaveX(ctx)

	w := admin.do("GET", "/api/v1/admin/gates/"+itoa(gid)+"/peak-compare", nil, nil)
	if w.Code != 200 {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if raw["range_days"].(float64) != 7 {
		t.Fatalf("default range_days = %v, want 7", raw["range_days"])
	}
	item := raw["nodes"].([]any)[0].(map[string]any)
	for _, field := range []string{"peak_p90_bps", "peak_max_bps", "drop_pct"} {
		val, exists := item[field]
		if !exists {
			t.Fatalf("missing field %s in %v", field, item)
		}
		if val != nil {
			t.Fatalf("%s = %#v, want JSON null", field, val)
		}
	}
	if item["samples_day"].(float64) != 1 || item["samples_peak"].(float64) != 0 {
		t.Fatalf("samples = (%v, %v), want (1, 0)", item["samples_day"], item["samples_peak"])
	}
}

func TestPeakCompareInvalidDays(t *testing.T) {
	s, admin := newInstalledServer(t)
	gid, _, _ := seedPeakNode(t, s, "node-days")

	for _, q := range []string{"days=0", "days=31", "days=abc"} {
		w := admin.do("GET", "/api/v1/admin/gates/"+itoa(gid)+"/peak-compare?"+q, nil, nil)
		if w.Code != 400 {
			t.Fatalf("%s: status = %d body = %s", q, w.Code, w.Body.String())
		}
		if code := decode(t, w)["error"].(map[string]any)["code"]; code != "invalid_days" {
			t.Fatalf("%s: code = %v, want invalid_days", q, code)
		}
	}
}

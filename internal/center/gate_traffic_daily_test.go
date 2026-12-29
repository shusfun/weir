package center

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGateTrafficDailyAccumulationAndView(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)
	path := "/api/v1/admin/gates/" + itoa(gid) + "/traffic"

	// Initial view: no observations -> total_rx/total_tx/billed/used are nil, daily has 30 unknown entries.
	initial := mustJSON(t, admin, "GET", path, nil, 200)
	for _, k := range []string{"used", "billed", "total_rx", "total_tx"} {
		if initial[k] != nil {
			t.Fatalf("expected %s to be nil before samples, got %v", k, initial[k])
		}
	}
	dailyList := initial["daily"].([]any)
	if len(dailyList) != 30 {
		t.Fatalf("expected 30 daily points, got %d", len(dailyList))
	}
	for i, raw := range dailyList {
		pt := raw.(map[string]any)
		if pt["known"] != false || pt["rx"] != nil || pt["tx"] != nil || pt["billed"] != nil {
			t.Fatalf("expected missing day %d to be unknown with null fields, got %v", i, pt)
		}
		if i > 0 {
			prev := dailyList[i-1].(map[string]any)["day"].(string)
			if prev >= pt["day"].(string) {
				t.Fatalf("daily points not ascending: %s >= %s", prev, pt["day"])
			}
		}
	}

	// Send first sample (establishes baseline) + second sample (+300 rx, +600 tx) on today UTC.
	now := time.Now().UTC().Add(-10 * time.Second)
	dayUTC := now.UTC().Format("2006-01-02")
	rx1, tx1 := uint64(1000), uint64(2000)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now, BootID: "boot-1", NetRxBytes: &rx1, NetTxBytes: &tx1}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rx2, tx2 := uint64(1300), uint64(2600)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now.Add(2 * time.Second), BootID: "boot-1", NetRxBytes: &rx2, NetTxBytes: &tx2}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	// Duplicate/stale sample must not double-count.
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now.Add(2 * time.Second), BootID: "boot-1", NetRxBytes: &rx2, NetTxBytes: &tx2}, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	// Reboot sample adds new boot counters (+50 rx, +100 tx).
	rx3, tx3 := uint64(50), uint64(100)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now.Add(5 * time.Second), BootID: "boot-2", NetRxBytes: &rx3, NetTxBytes: &tx3}, now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}

	// Verify DB row directly (rx/tx/billed stored as uint64 string, key is YYYY-MM-DD:gid).
	row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind), resource.KeyEQ(dayUTC+":"+itoa(gid))).OnlyX(ctx)
	if _, ok := row.Data["rx"].(string); !ok {
		t.Fatalf("expected rx to be stored as string, got %T (%v)", row.Data["rx"], row.Data["rx"])
	}
	var dailyRow gateTrafficDaily
	if err := decodeResource(row, &dailyRow); err != nil {
		t.Fatal(err)
	}
	if dailyRow.Day != dayUTC || dailyRow.GateID != gid || dailyRow.RX != 350 || dailyRow.TX != 700 || dailyRow.Billed != 1050 || dailyRow.Mode != "sum" {
		t.Fatalf("unexpected daily row: %+v", dailyRow)
	}

	// Query ?days=7 and check today's entry + prior missing days.
	view7 := mustJSON(t, admin, "GET", path+"?days=7", nil, 200)
	if view7["total_rx"] != float64(350) || view7["total_tx"] != float64(700) || view7["billed"] != float64(1050) || view7["used"] != float64(1050) {
		t.Fatalf("unexpected period totals: %v", view7)
	}
	items7 := view7["daily"].([]any)
	if len(items7) != 7 {
		t.Fatalf("expected 7 daily points, got %d", len(items7))
	}
	for i := 0; i < 6; i++ {
		pt := items7[i].(map[string]any)
		if pt["known"] != false || pt["rx"] != nil || pt["tx"] != nil || pt["billed"] != nil {
			t.Fatalf("expected earlier day %d to remain unknown, got %v", i, pt)
		}
	}
	last := items7[6].(map[string]any)
	if last["day"] != dayUTC || last["known"] != true || last["rx"] != float64(350) || last["tx"] != float64(700) || last["billed"] != float64(1050) {
		t.Fatalf("unexpected today daily point: %v", last)
	}

	// Invalid ?days bounds rejected with 400; 90 days allowed.
	mustJSON(t, admin, "GET", path+"?days=0", nil, 400)
	mustJSON(t, admin, "GET", path+"?days=91", nil, 400)
	mustJSON(t, admin, "GET", path+"?days=bad", nil, 400)
	view90 := mustJSON(t, admin, "GET", path+"?days=90", nil, 200)
	if len(view90["daily"].([]any)) != 90 {
		t.Fatalf("expected 90 daily points, got %d", len(view90["daily"].([]any)))
	}

	// Crossing a billing period boundary must not spill old period's baseline into daily delta.
	putBody := map[string]any{"quota": 10000, "mode": "outbound", "reset_day": now.Day(), "revision": view7["revision"]}
	if now.Day() == 1 {
		putBody["reset_day"] = 2
	}
	// Reset day change changes usage.Start != start on next sample, simulating period boundary crossing.
	mustJSON(t, admin, "PUT", path, putBody, 200)
	rx4, tx4 := uint64(99999), uint64(88888)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now.Add(7 * time.Second), BootID: "boot-2", NetRxBytes: &rx4, NetTxBytes: &tx4}, now.Add(8*time.Second)); err != nil {
		t.Fatal(err)
	}
	afterBoundary := s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind), resource.KeyEQ(dayUTC+":"+itoa(gid))).OnlyX(ctx)
	if err := decodeResource(afterBoundary, &dailyRow); err != nil {
		t.Fatal(err)
	}
	// Previous 350/700 stays intact without adding 99999/88888; billed reflects current mode "outbound".
	if dailyRow.RX != 350 || dailyRow.TX != 700 || dailyRow.Billed != 700 || dailyRow.Mode != "outbound" {
		t.Fatalf("period boundary leaked counters into daily: %+v", dailyRow)
	}

	// Verify gateTrafficView without DB still returns empty daily slice (not nil) and nil totals when out of period.
	rawView, _ := json.Marshal(gateTrafficView(gateTrafficSettings{Mode: "sum", ResetDay: 1}, gateNetworkUsage{}, now))
	var parsed map[string]any
	_ = json.Unmarshal(rawView, &parsed)
	if parsed["daily"] == nil || parsed["total_rx"] != nil || parsed["total_tx"] != nil || parsed["billed"] != nil {
		t.Fatalf("unexpected empty gateTrafficView: %v", parsed)
	}
}

func TestGateTrafficDailyPrune(t *testing.T) {
	parallelTest(t)
	s, _, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	seedDay := func(offsetDays int) {
		day := now.AddDate(0, 0, offsetDays).Format("2006-01-02")
		d := gateTrafficDaily{Day: day, GateID: gid, RX: 10, TX: 20, Billed: 30, Mode: "sum", ObservedAt: now}
		s.Store.Ent.Resource.Create().SetKind(gateTrafficDailyKind).SetKey(day + ":" + itoa(gid)).SetOwnerID(gid).SetData(mustToMap(t, d)).ExecX(ctx)
	}
	seedDay(-40)
	seedDay(-36)
	seedDay(-35)
	seedDay(-10)
	seedDay(0)

	// Prune respects the caller's keepDays directly (no 35-day clamp).
	if err := s.pruneGateTrafficDaily(ctx, now, 35); err != nil {
		t.Fatal(err)
	}
	rows := s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind)).AllX(ctx)
	gotDays := map[string]bool{}
	for _, r := range rows {
		var d gateTrafficDaily
		if err := decodeResource(r, &d); err != nil {
			t.Fatal(err)
		}
		gotDays[d.Day] = true
	}
	if len(gotDays) != 3 {
		t.Fatalf("expected 3 rows preserved (-35, -10, 0), got %v", gotDays)
	}
	for _, off := range []int{-35, -10, 0} {
		day := now.AddDate(0, 0, off).Format("2006-01-02")
		if !gotDays[day] {
			t.Fatalf("expected day %s to be preserved", day)
		}
	}
	if err := s.pruneGateTrafficDaily(ctx, now, 7); err != nil {
		t.Fatal(err)
	}
	rowsAfter := s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind)).AllX(ctx)
	if len(rowsAfter) != 1 {
		t.Fatalf("expected only today preserved after 7-day prune, got %d", len(rowsAfter))
	}
}

func TestGateTrafficArchivedReadOnly(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()
	archID := 808
	s.Store.Ent.GateArchive.Create().SetGateID(archID).SetName("archived-traffic").SetRole("worker").SetCreatedAt(now.Add(-24 * time.Hour)).SetDeletedAt(now).ExecX(ctx)
	day := now.Format("2006-01-02")
	d := gateTrafficDaily{Day: day, GateID: archID, RX: 120, TX: 240, Billed: 360, Mode: "sum", ObservedAt: now}
	s.Store.Ent.Resource.Create().SetKind(gateTrafficDailyKind).SetKey(day + ":" + itoa(archID)).SetOwnerID(archID).SetData(mustToMap(t, d)).ExecX(ctx)

	res := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(archID)+"/traffic?days=7", nil, 200)
	if res["archived"] != true || len(res["daily"].([]any)) != 7 {
		t.Fatalf("expected archived=true and 7 daily points, got %v", res)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/gates/"+itoa(archID)+"/traffic", map[string]any{"quota": 1000, "mode": "sum", "reset_day": 1}, 404)
	mustJSON(t, admin, "GET", "/api/v1/admin/gates/99999/traffic?days=7", nil, 404)
}

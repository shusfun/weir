package center

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAutoPoolEligibilityUsesDailyGateEligibility(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Add a quota-warn gate with a freedom node.
	gateW := f.s.Store.Ent.Gate.Create().
		SetName("warn-W").
		SetPublicKey("pk-warn-W").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.50").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)
	nodeWF := f.s.Store.Ent.Node.Create().
		SetGateID(gateW.ID).
		SetName("node-W-freedom").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(f.exitF.ID).
		SetEnabled(true).
		SaveX(ctx)

	// Give gateC a freedom node too so Chained=false isolates rate-limit exclusion.
	nodeCF := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateC.ID).
		SetName("node-C-freedom").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(f.exitF.ID).
		SetEnabled(true).
		SaveX(ctx)

	// Add an external airport source entry (no Gate).
	src := f.s.Store.Ent.SubSource.Create().SetName("airport-ext").SetURL("https://airport.example/sub").SaveX(ctx)
	extURI := "trojan://pass@airport.example:443?sni=airport.example#ExtNode"
	if err := f.s.syncSourceCatalog(ctx, src.ID, []string{extURI}); err != nil {
		t.Fatal(err)
	}
	extRow := f.s.Store.Ent.Resource.Query().Where(resource.KindEQ(catalogSourceKind), resource.OwnerIDEQ(src.ID)).OnlyX(ctx)
	extRef := "source:" + itoa(extRow.ID)
	mustJSON(t, f.admin, "PUT", "/api/v1/admin/node-catalog/source/"+itoa(extRow.ID)+"/selection", map[string]any{"selected": true}, 204)

	u := f.s.Store.Ent.User.Create().
		SetEmail("autopool@example.test").
		SetPasswordHash("x").
		SetAllNodes(true).
		SaveX(ctx)
	base := "/api/v1/admin/users/" + itoa(u.ID) + "/node-catalog"
	view := mustJSON(t, f.admin, "GET", base, nil, 200)
	nativeRefs := []string{
		"node:" + itoa(f.nodeA.ID),
		"node:" + itoa(f.nodeBF.ID),
		"node:" + itoa(f.nodeBX.ID),
		"node:" + itoa(nodeCF.ID),
		"node:" + itoa(f.nodeDF.ID),
		"node:" + itoa(nodeWF.ID),
	}
	grantRefs := append([]string{extRef}, nativeRefs...)
	mustJSON(t, f.admin, "PUT", base+"/grants", map[string]any{"refs": grantRefs, "revision": view["revision"]}, 204)

	// Re-fetch user after grant mutation.
	u = f.s.Store.Ent.User.GetX(ctx, u.ID)

	bwB := 400.0
	bwC := 20.0
	bwW := 300.0
	benches := map[int]*contracts.GateBenchmark{
		f.gateB.ID: {OK: true, GateID: f.gateB.ID, MeasuredAt: now, DownloadMbps: &bwB},
		f.gateC.ID: {OK: true, GateID: f.gateC.ID, MeasuredAt: now, DownloadMbps: &bwC},
		gateW.ID:   {OK: true, GateID: gateW.ID, MeasuredAt: now, DownloadMbps: &bwW},
		// f.gateD intentionally absent -> missing benchmark -> Eligible must remain true.
	}
	forecasts := map[int]gateTrafficForecast{
		f.gateA.ID: {QuotaRisk: forecastRiskNone},
		f.gateB.ID: {QuotaRisk: forecastRiskNone},
		f.gateC.ID: {QuotaRisk: forecastRiskNone},
		f.gateD.ID: {QuotaRisk: forecastRiskNone},
		gateW.ID:   {QuotaRisk: forecastRiskWarn},
	}
	benchCalls := map[int]int{}
	f.s.hooks.advisorGateBenchmark = func(_ context.Context, gateID int) (*contracts.GateBenchmark, error) {
		benchCalls[gateID]++
		return benches[gateID], nil
	}
	f.s.hooks.advisorPeakCompare = func(_ context.Context, _ int, _ int) (contracts.PeakCompare, error) {
		return contracts.PeakCompare{}, nil
	}
	f.s.hooks.advisorGateTrafficForecast = func(_ context.Context, gateID int, _ time.Time) (gateTrafficForecast, error) {
		return forecasts[gateID], nil
	}

	makeEntry := func(n *ent.Node) Entry {
		return Entry{
			NodeID: n.ID,
			Ref:    "node:" + itoa(n.ID),
			Name:   n.Name,
			Type:   "vless",
			URI:    "vless://00000000-0000-0000-0000-000000000001@203.0.113.1:443?security=tls#" + n.Name,
		}
	}
	entries := []Entry{
		makeEntry(f.nodeA),  // colocated -> false
		makeEntry(f.nodeBF), // healthy freedom -> true
		makeEntry(f.nodeBX), // healthy chained -> false
		makeEntry(nodeCF),   // rate-limited -> false
		makeEntry(f.nodeDF), // missing bench -> true
		makeEntry(nodeWF),   // quota warn -> false
		{Ref: extRef, Name: "ExtNode", Type: "trojan", URI: extURI},
	}

	p, err := f.s.planEntries(ctx, u, entries, false)
	if err != nil {
		t.Fatalf("planEntries failed: %v", err)
	}
	if len(p.Entries) != len(entries) {
		t.Fatalf("planned entries = %d, want %d", len(p.Entries), len(entries))
	}
	if benchCalls[f.gateB.ID] != 1 {
		t.Fatalf("gateEligibilityBatch must be called once per render; gateB bench reads = %d", benchCalls[f.gateB.ID])
	}

	gotAuto := map[string]bool{}
	for i, e := range p.Entries {
		gotAuto[e.Ref] = p.Ranked[i].Auto
	}
	wants := map[string]bool{
		"node:" + itoa(f.nodeA.ID):  true,  // 同机（第 2 档保留）
		"node:" + itoa(f.nodeBF.ID): true,  // 健康合格
		"node:" + itoa(f.nodeBX.ID): false, // 链式出口
		"node:" + itoa(nodeCF.ID):   true,  // 限速（第 2 档保留）
		"node:" + itoa(f.nodeDF.ID): true,  // 数据缺失（无 bench）保持合格
		"node:" + itoa(nodeWF.ID):   true,  // 配额 warn（第 2 档保留）
		extRef:                      false, // D2：机场节点不混进自建「自动选择」池，单独成「机场 · 自动」组
	}
	for ref, want := range wants {
		if gotAuto[ref] != want {
			t.Errorf("entry %s Auto = %v, want %v", ref, gotAuto[ref], want)
		}
	}

	// D2: external-only user must keep airport entry out of self-hosted auto pool.
	extOnlyUser := f.s.Store.Ent.User.Create().
		SetEmail("airport-only@example.test").
		SetPasswordHash("x").
		SetAllNodes(false).
		SaveX(ctx)
	extBase := "/api/v1/admin/users/" + itoa(extOnlyUser.ID) + "/node-catalog"
	extView := mustJSON(t, f.admin, "GET", extBase, nil, 200)
	mustJSON(t, f.admin, "PUT", extBase+"/grants", map[string]any{"refs": []string{extRef}, "revision": extView["revision"]}, 204)
	extOnlyUser = f.s.Store.Ent.User.GetX(ctx, extOnlyUser.ID)
	extPlan, err := f.s.planEntries(ctx, extOnlyUser, []Entry{{Ref: extRef, Name: "ExtNode", Type: "trojan", URI: extURI}}, false)
	if err != nil {
		t.Fatalf("external-only planEntries failed: %v", err)
	}
	if len(extPlan.Ranked) != 1 || extPlan.Ranked[0].Auto || extPlan.Ranked[0].Rank != 0 {
		t.Fatalf("external-only user must keep airport entry out of auto pool and ranking: %+v", extPlan.Ranked)
	}

	// Eligibility batch error must propagate, not silently mark nodes eligible.
	wantErr := errors.New("forecast unavailable")
	f.s.hooks.advisorGateTrafficForecast = func(_ context.Context, _ int, _ time.Time) (gateTrafficForecast, error) {
		return gateTrafficForecast{}, wantErr
	}
	if _, err := f.s.planEntries(ctx, u, entries, false); !errors.Is(err, wantErr) {
		t.Fatalf("expected eligibility error %v, got %v", wantErr, err)
	}
}

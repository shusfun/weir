package center

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGateOfflineDemoteKeptAndRankedLast(t *testing.T) {
	parallelTest(t)
	now := time.Now().UTC().Truncate(time.Second)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "goff-normal", bwMbps: 400, steal: 1, rttMS: 120},
		hardFactsGateSpec{name: "goff-offline", bwMbps: 400, steal: 1, rttMS: 60, offline: true},
		hardFactsGateSpec{name: "goff-overage", bwMbps: 400, steal: 1, rttMS: 50},
	)
	ctx := t.Context()
	overageGate := f.gates[2]
	start, next := networkPeriod(now, 1)
	f.s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(overageGate.ID)).
		SetOwnerID(overageGate.ID).
		SetData(mustToMap(t, gateTrafficSettings{Quota: 1000, Mode: "sum", ResetDay: 1, OverageBilling: true})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)
	f.s.Store.Ent.Resource.Create().
		SetKind(gateTrafficKind).
		SetKey(itoa(overageGate.ID)).
		SetOwnerID(overageGate.ID).
		SetData(mustToMap(t, gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: 1000})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminID)
	p, err := f.s.planEntries(ctx, adminU, f.entries, false)
	if err != nil {
		t.Fatalf("planEntries: %v", err)
	}
	autoByRef := map[string]bool{}
	healthByRef := map[string]nodeHealth{}
	for i, e := range p.Entries {
		autoByRef[e.Ref] = p.Ranked[i].Auto
		healthByRef[e.Ref] = p.Ranked[i].Health
	}

	normalDailyRef := "node:" + itoa(f.daily[0].ID)
	offlineDailyRef := "node:" + itoa(f.daily[1].ID)
	overageDailyRef := "node:" + itoa(f.daily[2].ID)
	normalAIRef := "node:" + itoa(f.ai[0].ID)
	offlineAIRef := "node:" + itoa(f.ai[1].ID)
	overageAIRef := "node:" + itoa(f.ai[2].ID)

	for _, ref := range []string{normalDailyRef, offlineDailyRef, overageDailyRef} {
		if !autoByRef[ref] {
			t.Fatalf("entry %s Auto = false, want true (demoted not removed)", ref)
		}
	}
	if h := healthByRef[offlineDailyRef]; h.Status != "down" || !strings.Contains(h.Why, "离线") {
		t.Fatalf("offline health = %+v, want down with 离线", h)
	}
	if h := healthByRef[overageDailyRef]; h.Status != "down" || !strings.Contains(h.Why, "超额按量计费") {
		t.Fatalf("overage health = %+v, want down with 超额按量计费", h)
	}

	// 自动选择与 AI 专线均保留三台，且正常节点排第一。
	doc, _, body := f.render(t)
	autoMembers, ok := doc.group(subout.GroupAuto)
	if !ok {
		t.Fatalf("自动选择 group missing\n%s", body)
	}
	for _, n := range f.daily {
		if !containsMemberNamed(autoMembers, n.Name) {
			t.Fatalf("自动选择 missing %s: %v", n.Name, autoMembers)
		}
	}
	if !strings.Contains(autoMembers[0], f.daily[0].Name) {
		t.Fatalf("自动选择 first = %q, want %s (all=%v)", autoMembers[0], f.daily[0].Name, autoMembers)
	}

	var aiRefs []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiRefs = g.Members
		}
	}
	for _, ref := range []string{normalAIRef, offlineAIRef, overageAIRef} {
		if !slices.Contains(aiRefs, ref) {
			t.Fatalf("AI 专线 missing %s: %v", ref, aiRefs)
		}
	}
	if aiRefs[0] != normalAIRef {
		t.Fatalf("AI 专线 first = %s, want %s (all=%v)", aiRefs[0], normalAIRef, aiRefs)
	}

	// 健康可用数与单点告警仍如实扣掉离线与超额按量耗尽 VPS。
	counts, err := f.s.poolGroupCounts(ctx, now, 2)
	if err != nil {
		t.Fatalf("poolGroupCounts: %v", err)
	}
	daily := findPoolCount(t, counts, "daily")
	if daily.CandidateGates != 3 || daily.EligibleGates != 1 || !daily.SinglePoint {
		t.Fatalf("daily pool count = %+v, want candidate=3 eligible=1 single_point=true", daily)
	}
	alerts := f.singlePointAlerts(t)
	if !slices.ContainsFunc(alerts, func(a alertCondition) bool {
		return a.ObjectType == "system" && a.Severity == "warning" && strings.Contains(a.Detail, "goff-normal")
	}) {
		t.Fatalf("expected pool.single_point warning for goff-normal, got %+v", alerts)
	}
}

func TestGateOfflineDemoteManualExclusionsUnchanged(t *testing.T) {
	parallelTest(t)
	now := time.Now().UTC().Truncate(time.Second)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "gman-normal", bwMbps: 400, steal: 1, rttMS: 100},
	)
	ctx := t.Context()

	revokedGate := f.s.Store.Ent.Gate.Create().
		SetName("gman-revoked").
		SetPublicKey("pk-gman-revoked").
		SetStatus(gate.StatusRevoked).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.99").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)
	revokedDaily := f.s.Store.Ent.Node.Create().
		SetGateID(revokedGate.ID).SetName("gman-revoked-daily").SetKernel("xray").
		SetProtocol("vless").SetPort(35901).SetExitID(f.exitF.ID).SetEnabled(true).SaveX(ctx)
	revokedAI := f.s.Store.Ent.Node.Create().
		SetGateID(revokedGate.ID).SetName("gman-revoked-ai").SetKernel("sing-box").
		SetProtocol("hysteria2").SetPort(35902).SetExitID(f.exitAI.ID).SetEnabled(true).SaveX(ctx)
	disabledNode := f.s.Store.Ent.Node.Create().
		SetGateID(f.gates[0].ID).SetName("gman-disabled").SetKernel("sing-box").
		SetProtocol("hysteria2").SetPort(35903).SetExitID(f.exitAI.ID).SetEnabled(false).SaveX(ctx)

	elig := evaluateGateEligibility(gateEligibilityInput{Gate: revokedGate})
	if !elig.Excluded || !slices.ContainsFunc(elig.Reasons, func(r string) bool { return strings.Contains(r, "未启用") }) {
		t.Fatalf("revoked gate eligibility = %+v, want Excluded=true with 未启用", elig)
	}

	entries := append(slices.Clone(f.entries),
		selectorEntryFor(revokedDaily, revokedGate),
		selectorEntryFor(revokedAI, revokedGate),
		selectorEntryFor(disabledNode, f.gates[0]),
	)
	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminID)
	p, err := f.s.planEntries(ctx, adminU, entries, false)
	if err != nil {
		t.Fatalf("planEntries: %v", err)
	}
	for _, excluded := range []*ent.Node{revokedDaily, revokedAI, disabledNode} {
		ref := "node:" + itoa(excluded.ID)
		if slices.ContainsFunc(p.Entries, func(e Entry) bool { return e.Ref == ref }) {
			t.Fatalf("manually excluded node %s (%s) leaked into planEntries", ref, excluded.Name)
		}
		for _, g := range p.Policy.Groups {
			if slices.Contains(g.Members, ref) {
				t.Fatalf("manually excluded node %s (%s) leaked into group %s: %v", ref, excluded.Name, g.Name, g.Members)
			}
		}
	}
	_ = contracts.ScenarioAIGroupName
}

func TestGateOfflineDemoteProxyTypesOverageAndSearchExitProbe(t *testing.T) {
	parallelTest(t)
	now := time.Now().UTC().Truncate(time.Second)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "gtype-normal", bwMbps: 400, steal: 1, rttMS: 100},
		hardFactsGateSpec{name: "gtype-overage", bwMbps: 400, steal: 1, rttMS: 80},
	)
	ctx := t.Context()
	overageGate := f.gates[1]
	start, next := networkPeriod(now, 1)
	f.s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(overageGate.ID)).
		SetOwnerID(overageGate.ID).
		SetData(mustToMap(t, gateTrafficSettings{Quota: 1000, Mode: "sum", ResetDay: 1, OverageBilling: true})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)
	f.s.Store.Ent.Resource.Create().
		SetKind(gateTrafficKind).
		SetKey(itoa(overageGate.ID)).
		SetOwnerID(overageGate.ID).
		SetData(mustToMap(t, gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: 1000})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminID)
	mustJSON(t, f.admin, "POST", "/api/v1/me/links", map[string]any{"name": "default"}, 200)
	seedSelectorConsoleCreds(t, f.s, adminU, []*ent.Node{f.daily[0], f.daily[1]})

	// 1. /api/v1/proxy 的 types[].nodes[] 必须与 lines[] 一致，叠加 applyGateEligibilityHealth。
	view := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	var typeNode map[string]any
	for _, rawT := range view["types"].([]any) {
		tm := rawT.(map[string]any)
		for _, rawN := range tm["nodes"].([]any) {
			nm := rawN.(map[string]any)
			if id, ok := nm["id"].(float64); ok && int(id) == f.daily[1].ID {
				typeNode = nm
			}
		}
	}
	if typeNode == nil {
		t.Fatalf("overage node %d missing in types[].nodes[]", f.daily[1].ID)
	}
	why, _ := typeNode["why"].(string)
	if typeNode["health"] != "down" || !strings.Contains(why, "超额按量计费") {
		t.Fatalf("types[].nodes[] overage node = health:%v why:%q, want down with 超额按量计费", typeNode["health"], why)
	}

	// 2. 全局搜索对出口实测失败通过 applyExitProbeHealth 标为 failed 并可按「实测失败」搜到。
	if err := f.s.saveExitProbe(ctx, exitOwner(f.exitAI.ID), &exitProbe{OK: false, Error: "DNS 解析超时", At: now}); err != nil {
		t.Fatal(err)
	}
	searchRes := mustJSON(t, f.admin, "GET", "/api/v1/search?q=实测失败", nil, 200)
	foundExit := false
	for _, rawG := range searchRes["groups"].([]any) {
		gm := rawG.(map[string]any)
		if gm["kind"] != "exit" {
			continue
		}
		for _, rawI := range gm["items"].([]any) {
			im := rawI.(map[string]any)
			if im["id"] == itoa(f.exitAI.ID) && im["status"] == "failed" {
				foundExit = true
			}
		}
	}
	if !foundExit {
		t.Fatalf("search 实测失败 did not return exit %d with status=failed: %+v", f.exitAI.ID, searchRes)
	}
}

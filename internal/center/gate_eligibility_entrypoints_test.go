package center

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

// TestGateEligibilityEntrypointsConsistency 验证同一组五台 VPS（同机、配额预警、限速、近 1h steal 高、正常）
// 在推荐 ExcludedGateIDs、编排校验、巡检 finding 与订阅 planEntries.Auto 四处入口结论一致。
func TestGateEligibilityEntrypointsConsistency(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)

	adminU, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).First(ctx)
	if err != nil {
		t.Fatal(err)
	}

	makeGate := func(name, centerURL, publicHost string) *ent.Gate {
		return s.Store.Ent.Gate.Create().
			SetName(name).
			SetPublicKey("pk-" + name).
			SetStatus(gate.StatusActive).
			SetCenterURL(centerURL).
			SetPublicHost(publicHost).
			SetLastSeenAt(now).
			SetHost(map[string]any{}).
			SaveX(ctx)
	}
	gColocated := makeGate("ent-colocated", "https://127.0.0.1:8443", "203.0.113.1")
	gQuota := makeGate("ent-quota-warn", "https://center.example.test", "203.0.113.2")
	gRate := makeGate("ent-rate-limited", "https://center.example.test", "203.0.113.3")
	gSteal := makeGate("ent-steal-high", "https://center.example.test", "203.0.113.4")
	gNormal := makeGate("ent-normal", "https://center.example.test", "203.0.113.5")
	gOffline := s.Store.Ent.Gate.Create().
		SetName("ent-offline").
		SetPublicKey("pk-ent-offline").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.6").
		SetLastSeenAt(now.Add(-time.Hour)).
		SetHost(map[string]any{}).
		SaveX(ctx)
	gDisabled := s.Store.Ent.Gate.Create().
		SetName("ent-disabled").
		SetPublicKey("pk-ent-disabled").
		SetStatus(gate.StatusRevoked).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.7").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)
	gOverage := makeGate("ent-overage-exhausted", "https://center.example.test", "203.0.113.8")
	start, next := networkPeriod(now, 1)
	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(gOverage.ID)).
		SetOwnerID(gOverage.ID).
		SetData(mustToMap(t, gateTrafficSettings{Quota: 1000, Mode: "sum", ResetDay: 1, OverageBilling: true})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)
	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficKind).
		SetKey(itoa(gOverage.ID)).
		SetOwnerID(gOverage.ID).
		SetData(mustToMap(t, gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: 1000})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)

	softGates := []*ent.Gate{gColocated, gQuota, gRate, gSteal, gNormal, gOffline, gOverage}
	hardGates := []*ent.Gate{gDisabled}
	allGates := append(append([]*ent.Gate{}, softGates...), hardGates...)
	hardExcludedIDs := []int{gDisabled.ID}
	sort.Ints(hardExcludedIDs)
	// vps_advisor.go 只查询 StatusActive 的 Gate，离线与超额按量达额度已改为降权保留（不硬剔除），因此 ExcludedGateIDs 为空。
	advisorExcludedIDs := []int{}

	seedSteal := func(gid int, at time.Time, v float64) {
		s.Store.Ent.Sample.Create().
			SetScope(sample.ScopeGate).
			SetSubjectID(gid).
			SetAt(at).
			SetCPUSteal(v).
			ExecX(ctx)
	}
	for _, g := range allGates {
		if g.ID == gSteal.ID {
			seedSteal(g.ID, now.Add(-10*time.Minute), 32.0)
			seedSteal(g.ID, now.Add(-30*time.Minute), 36.0)
		} else {
			seedSteal(g.ID, now.Add(-10*time.Minute), 1.0)
			seedSteal(g.ID, now.Add(-30*time.Minute), 1.5)
		}
	}

	exitAI := s.Store.Ent.Exit.Create().
		SetRemark("ai-res-exit").
		SetTag("ai-res-exit").
		SetKind(entexit.KindSocks5).
		SetAddress("198.51.100.10").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	aiNodes := map[int]*ent.Node{}
	directNodes := map[int]*ent.Node{}
	for _, g := range allGates {
		aiNodes[g.ID] = s.Store.Ent.Node.Create().
			SetGateID(g.ID).
			SetRole(node.RoleClient).
			SetName(g.Name + "-ai-sb").
			SetPreset("hysteria2").
			SetKernel("sing-box").
			SetProtocol("hysteria2").
			SetNetwork("udp").
			SetSecurity("tls").
			SetPort(24443).
			SetExitID(exitAI.ID).
			SetEnabled(true).
			SaveX(ctx)
		exF := s.Store.Ent.Exit.Create().
			SetGateID(g.ID).
			SetRemark(g.Name + "-freedom").
			SetTag(g.Name + "-freedom").
			SetKind(entexit.KindFreedom).
			SetEnabled(true).
			SaveX(ctx)
		directNodes[g.ID] = s.Store.Ent.Node.Create().
			SetGateID(g.ID).
			SetRole(node.RoleClient).
			SetName(g.Name + "-direct").
			SetPreset("ss2022").
			SetKernel("sing-box").
			SetProtocol("shadowsocks").
			SetPort(24444).
			SetExitID(exF.ID).
			SetEnabled(true).
			SaveX(ctx)
	}

	googleOK := true
	daysLeft := 2.0
	benches := map[int]*contracts.GateBenchmark{
		gColocated.ID: makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
		gQuota.ID:     makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
		gRate.ID:      makeTestBench(floatPtr(12), exitAI.ID, floatPtr(120)),
		gSteal.ID:     makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
		gNormal.ID:    makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
		gOffline.ID:   makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
		gDisabled.ID:  makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
		gOverage.ID:   makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
	}
	purities := map[int]*contracts.ExitPurity{
		exitAI.ID: {
			OK:         true,
			ExitID:     exitAI.ID,
			MeasuredAt: now,
			Risk:       "low",
			Type:       "residential",
			GoogleOK:   &googleOK,
		},
	}
	forecasts := map[int]gateTrafficForecast{
		gColocated.ID: {QuotaRisk: forecastRiskNone},
		gQuota.ID:     {QuotaRisk: forecastRiskWarn, EstimatedDaysLeft: &daysLeft},
		gRate.ID:      {QuotaRisk: forecastRiskNone},
		gSteal.ID:     {QuotaRisk: forecastRiskNone},
		gNormal.ID:    {QuotaRisk: forecastRiskNone},
		gOffline.ID:   {QuotaRisk: forecastRiskNone},
		gDisabled.ID:  {QuotaRisk: forecastRiskNone},
		gOverage.ID:   {QuotaRisk: forecastRiskNone},
	}
	installScenarioHooks(t, s, benches, purities, map[int]contracts.PeakCompare{}, nil)
	s.hooks.advisorGateTrafficForecast = func(_ context.Context, gateID int, _ time.Time) (gateTrafficForecast, error) {
		return forecasts[gateID], nil
	}

	// 1. 推荐：离线 / 超额按量计费已达额度改为降权保留（在 softGates 中），已停用（revoked）不进任何推荐集合，因此 ExcludedGateIDs 为空；
	//    第 2 档软提醒 VPS（含离线 / 超额）与正常机均保留在 DailyGateIDs，正常机 gNormal 排在 AIEntryGateIDs 第一。
	t.Run("advisor_excluded", func(t *testing.T) {
		w := admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
		if w.Code != 200 {
			t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
		}
		var adv contracts.ScenarioAdvisor
		if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
			t.Fatal(err)
		}
		gotExcluded := append([]int(nil), adv.RecommendedPlan.ExcludedGateIDs...)
		sort.Ints(gotExcluded)
		if len(gotExcluded) != len(advisorExcludedIDs) {
			t.Fatalf("ExcludedGateIDs = %v, want %v", gotExcluded, advisorExcludedIDs)
		}
		for i := range advisorExcludedIDs {
			if gotExcluded[i] != advisorExcludedIDs[i] {
				t.Fatalf("ExcludedGateIDs = %v, want %v", gotExcluded, advisorExcludedIDs)
			}
		}
		dailySet := map[int]bool{}
		for _, id := range adv.RecommendedPlan.DailyGateIDs {
			dailySet[id] = true
		}
		for _, g := range softGates {
			if !dailySet[g.ID] {
				t.Fatalf("soft/normal gate %s (id=%d) missing from DailyGateIDs=%v", g.Name, g.ID, adv.RecommendedPlan.DailyGateIDs)
			}
		}
		for _, g := range hardGates {
			if dailySet[g.ID] {
				t.Fatalf("hard-excluded gate %s (id=%d) leaked into DailyGateIDs=%v", g.Name, g.ID, adv.RecommendedPlan.DailyGateIDs)
			}
		}
		for _, id := range adv.RecommendedPlan.AIEntryGateIDs {
			if id == gDisabled.ID {
				t.Fatalf("hard-excluded gate id=%d leaked into AIEntryGateIDs=%v", id, adv.RecommendedPlan.AIEntryGateIDs)
			}
		}
		if len(adv.RecommendedPlan.AIEntryGateIDs) == 0 || adv.RecommendedPlan.AIEntryGateIDs[0] != gNormal.ID {
			t.Fatalf("AIEntryGateIDs = %v, want gNormal=%d first", adv.RecommendedPlan.AIEntryGateIDs, gNormal.ID)
		}
	})

	// 2. 编排校验：softGates（含软提醒 / 正常 / 离线 / 超额计费已超）7 台返回 200；硬剔除（已停用 gDisabled）1 台返回 422 scenario_invalid。
	t.Run("orchestrator_validate", func(t *testing.T) {
		for _, g := range softGates {
			mustJSON(t, admin, "POST", "/api/v1/admin/scenario/apply?dryRun=true", map[string]any{
				"ai_exit_id":        exitAI.ID,
				"ai_entry_gate_ids": []int{g.ID},
			}, 200)
		}
		for _, g := range hardGates {
			res := mustJSON(t, admin, "POST", "/api/v1/admin/scenario/apply?dryRun=true", map[string]any{
				"ai_exit_id":        exitAI.ID,
				"ai_entry_gate_ids": []int{g.ID},
			}, 422)
			if errObj, _ := res["error"].(map[string]any); errObj["code"] != "scenario_invalid" {
				t.Fatalf("hard-excluded gate %s (id=%d) got error = %+v, want scenario_invalid", g.Name, g.ID, res)
			}
		}
	})

	// 3. 巡检 finding：静态组精准告警硬剔除（已停用 gDisabled）1 台、不误报 softGates 7 台；选择器组在 softGates 节点全部禁用后报「AI 专线暂无合格入口」。
	t.Run("patrol_findings", func(t *testing.T) {
		members := make([]string, 0, len(allGates))
		for _, g := range allGates {
			members = append(members, "node:"+itoa(aiNodes[g.ID].ID))
		}
		pol := contracts.ProxyPolicy{
			Version: 3,
			Groups: []contracts.ProxyGroup{
				{
					ID:              1,
					Name:            contracts.ScenarioAIGroupName,
					Kind:            "select",
					Members:         members,
					IntervalSeconds: contracts.DefaultGroupIntervalSeconds,
					ToleranceMS:     50,
				},
			},
		}
		adminU.Update().SetProxyPolicy(mustPolicyMap(t, pol)).ExecX(ctx)
		findings, err := s.aiRouteFindings(ctx)
		if err != nil {
			t.Fatalf("aiRouteFindings (static) err: %v", err)
		}
		var flagged []int
		for _, fd := range findings {
			if fd.Kind == aiFindingRateLimited && fd.GateID > 0 {
				flagged = append(flagged, fd.GateID)
			}
		}
		sort.Ints(flagged)
		if len(flagged) != len(hardExcludedIDs) {
			t.Fatalf("static AI group flagged = %v, want %v (findings=%+v)", flagged, hardExcludedIDs, findings)
		}
		for i := range hardExcludedIDs {
			if flagged[i] != hardExcludedIDs[i] {
				t.Fatalf("static AI group flagged = %v, want %v (findings=%+v)", flagged, hardExcludedIDs, findings)
			}
		}

		// 选择器组存在在线入口时，不应报「AI 专线暂无合格入口」。
		selPol := contracts.ProxyPolicy{
			Version: 3,
			Groups: []contracts.ProxyGroup{
				{
					ID:              1,
					Name:            contracts.ScenarioAIGroupName,
					Kind:            "fallback",
					Selector:        &contracts.ProxyGroupSelector{ExitIDs: []int{exitAI.ID}},
					IntervalSeconds: contracts.DefaultGroupIntervalSeconds,
					ToleranceMS:     50,
				},
			},
		}
		adminU.Update().SetProxyPolicy(mustPolicyMap(t, selPol)).ExecX(ctx)
		findings, err = s.aiRouteFindings(ctx)
		if err != nil {
			t.Fatalf("aiRouteFindings (selector with normal) err: %v", err)
		}
		for _, fd := range findings {
			if strings.Contains(fd.Detail, "暂无合格入口") {
				t.Fatalf("unexpected no-eligible-entry finding when online gates exist: %+v", fd)
			}
		}

		// 禁用全部软提醒/正常入口（含离线与超额）的 sing-box 节点（只保留已停用 gDisabled 的节点启用），选择器组仍无合格入口，应报「AI 专线暂无合格入口」。
		for _, g := range softGates {
			aiNodes[g.ID].Update().SetEnabled(false).ExecX(ctx)
			defer aiNodes[g.ID].Update().SetEnabled(true).ExecX(ctx)
		}
		findings, err = s.aiRouteFindings(ctx)
		if err != nil {
			t.Fatalf("aiRouteFindings (selector only hard-excluded) err: %v", err)
		}
		foundNone := false
		for _, fd := range findings {
			if strings.Contains(fd.Detail, "AI 专线暂无合格入口") {
				foundNone = true
			}
		}
		if !foundNone {
			t.Fatalf("expected finding containing %q, got %+v", "AI 专线暂无合格入口", findings)
		}
	})

	// 4. 订阅 planEntries 的 Auto 标志：softGates（含软提醒 / 正常 / 离线 / 超额）7 台为 true；硬剔除（已停用 gDisabled）1 台为 false。
	t.Run("planEntries_auto", func(t *testing.T) {
		subUser := s.Store.Ent.User.Create().
			SetEmail("consistency-sub@example.test").
			SetPasswordHash("test").
			SetAllNodes(true).
			SaveX(ctx)
		entries := make([]Entry, 0, len(allGates))
		gateByNode := map[int]int{}
		for _, g := range allGates {
			n := directNodes[g.ID]
			gateByNode[n.ID] = g.ID
			entries = append(entries, Entry{
				NodeID: n.ID,
				Ref:    "node:" + itoa(n.ID),
				Name:   n.Name,
				Type:   "ss2022",
				URI:    "socks5://test:secret@" + g.PublicHost + ":1080#" + n.Name,
			})
		}
		p, err := s.planEntries(ctx, subUser, entries, false)
		if err != nil {
			t.Fatalf("planEntries err: %v", err)
		}
		autoByGate := map[int]bool{}
		for i, e := range p.Entries {
			autoByGate[gateByNode[e.NodeID]] = p.Ranked[i].Auto
		}
		for _, g := range softGates {
			if got := autoByGate[g.ID]; !got {
				t.Errorf("soft/normal gate %s (id=%d) planEntries Auto = %v, want true", g.Name, g.ID, got)
			}
		}
		for _, g := range hardGates {
			if got := autoByGate[g.ID]; got {
				t.Errorf("hard-excluded gate %s (id=%d) planEntries Auto = %v, want false", g.Name, g.ID, got)
			}
		}
	})
}

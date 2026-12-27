package center

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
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

	allGates := []*ent.Gate{gColocated, gQuota, gRate, gSteal, gNormal}
	badIDs := []int{gColocated.ID, gQuota.ID, gRate.ID, gSteal.ID}
	sort.Ints(badIDs)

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
	}
	installScenarioHooks(t, s, benches, purities, map[int]contracts.PeakCompare{}, nil)
	s.hooks.advisorGateTrafficForecast = func(_ context.Context, gateID int, _ time.Time) (gateTrafficForecast, error) {
		return forecasts[gateID], nil
	}

	// 1. 推荐 ExcludedGateIDs 必须恰好排除 4 台不合格 VPS。
	t.Run("advisor_excluded", func(t *testing.T) {
		w := admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
		if w.Code != 200 {
			t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
		}
		var adv contracts.ScenarioAdvisor
		if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
			t.Fatal(err)
		}
		gotExcluded := slices.Clone(adv.RecommendedPlan.ExcludedGateIDs)
		sort.Ints(gotExcluded)
		if !slices.Equal(gotExcluded, badIDs) {
			t.Fatalf("ExcludedGateIDs = %v, want %v (summary=%v)", gotExcluded, badIDs, adv.RecommendedPlan.SummaryLines)
		}
		if !slices.Equal(adv.RecommendedPlan.AIEntryGateIDs, []int{gNormal.ID}) {
			t.Fatalf("AIEntryGateIDs = %v, want [%d]", adv.RecommendedPlan.AIEntryGateIDs, gNormal.ID)
		}
	})

	// 2. 编排校验：逐台提交，4 台不合格返回 422，正常那台返回 200。
	t.Run("orchestrator_validate", func(t *testing.T) {
		for _, g := range allGates {
			wantStatus := 422
			if g.ID == gNormal.ID {
				wantStatus = 200
			}
			mustJSON(t, admin, "POST", "/api/v1/admin/scenario/apply?dryRun=true", map[string]any{
				"ai_exit_id":        exitAI.ID,
				"ai_entry_gate_ids": []int{g.ID},
			}, wantStatus)
		}
	})

	// 3. 巡检 finding：静态 AI 组报告全部 4 台不合格 VPS；选择器组仅在全部不合格时报告「AI 专线暂无合格入口」。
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
		adminU.Update().SetProxyPolicy(policyMap(pol)).ExecX(ctx)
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
		if !slices.Equal(flagged, badIDs) {
			t.Fatalf("static AI group flagged gates = %v, want %v (findings=%+v)", flagged, badIDs, findings)
		}

		// 选择器组存在正常入口时，不应报「AI 专线暂无合格入口」。
		selPol := contracts.ProxyPolicy{
			Version: 3,
			Groups: []contracts.ProxyGroup{
				{
					ID:              1,
					Name:            contracts.ScenarioAIGroupName,
					Kind:            "fallback",
					Selector:        &contracts.ProxyGroupSelector{ExitID: exitAI.ID},
					IntervalSeconds: contracts.DefaultGroupIntervalSeconds,
					ToleranceMS:     50,
				},
			},
		}
		adminU.Update().SetProxyPolicy(policyMap(selPol)).ExecX(ctx)
		findings, err = s.aiRouteFindings(ctx)
		if err != nil {
			t.Fatalf("aiRouteFindings (selector with normal) err: %v", err)
		}
		for _, fd := range findings {
			if strings.Contains(fd.Detail, "暂无合格入口") {
				t.Fatalf("unexpected no-eligible-entry finding when normal gate exists: %+v", fd)
			}
		}

		// 禁用正常入口的 sing-box 节点后，选择器组所有候选均不合格，应报「AI 专线暂无合格入口」。
		aiNodes[gNormal.ID].Update().SetEnabled(false).ExecX(ctx)
		defer aiNodes[gNormal.ID].Update().SetEnabled(true).ExecX(ctx)
		findings, err = s.aiRouteFindings(ctx)
		if err != nil {
			t.Fatalf("aiRouteFindings (selector all bad) err: %v", err)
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

	// 4. 订阅 planEntries 的 Auto 标志（依赖 E3a 接入 gateEligibilityBatch）。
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
		for _, g := range allGates {
			want := g.ID == gNormal.ID
			if got := autoByGate[g.ID]; got != want {
				t.Errorf("gate %s (id=%d) planEntries Auto = %v, want %v", g.Name, g.ID, got, want)
			}
		}
	})
}

package center

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

type hardFactsGateSpec struct {
	name     string
	bwMbps   float64
	steal    float64
	rttMS    float64
	offline  bool
	extraAI  bool // 在同一台 VPS 上再加一条 AI 线路（tuic），验证单点告警按 VPS 去重
	forecast gateTrafficForecast
}

type hardFactsFixture struct {
	s         *Server
	admin     *testClient
	adminID   int
	gates     []*ent.Gate
	daily     []*ent.Node
	ai        []*ent.Node
	exitF     *ent.Exit
	exitAI    *ent.Exit
	aiGroupID int
	entries   []Entry
}

func newHardFactsFixture(t *testing.T, specs ...hardFactsGateSpec) hardFactsFixture {
	t.Helper()
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	adminU, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exitF := s.Store.Ent.Exit.Create().SetRemark("hf-freedom").SetTag("hf-freedom").
		SetKind(entexit.KindFreedom).SetEnabled(true).SaveX(ctx)
	exitAI := s.Store.Ent.Exit.Create().SetRemark("hf-ai-exit").SetTag("hf-ai-exit").
		SetKind(entexit.KindSocks5).SetAddress("198.51.100.19").SetPort(1080).SetEnabled(true).SaveX(ctx)

	f := hardFactsFixture{s: s, admin: admin, adminID: adminU.ID, exitF: exitF, exitAI: exitAI}
	benches := map[int]*contracts.GateBenchmark{}
	forecasts := map[int]gateTrafficForecast{}
	for i, spec := range specs {
		seen := now
		if spec.offline {
			seen = now.Add(-time.Hour)
		}
		g := s.Store.Ent.Gate.Create().SetName(spec.name).SetPublicKey("pk-" + spec.name).
			SetStatus(gate.StatusActive).SetCenterURL("https://center.example.test").
			SetPublicHost(fmt.Sprintf("203.0.113.%d", 80+i)).SetLastSeenAt(seen).
			SetHost(map[string]any{}).SaveX(ctx)
		d := s.Store.Ent.Node.Create().SetGateID(g.ID).SetName(spec.name + "-daily").SetKernel("xray").
			SetProtocol("vless").SetPort(35001 + i).SetExitID(exitF.ID).SetEnabled(true).SaveX(ctx)
		a := s.Store.Ent.Node.Create().SetGateID(g.ID).SetName(spec.name + "-ai").SetKernel("sing-box").
			SetProtocol("hysteria2").SetPort(35101 + i).SetExitID(exitAI.ID).SetEnabled(true).SaveX(ctx)
		bw, rtt := spec.bwMbps, spec.rttMS
		benches[g.ID] = &contracts.GateBenchmark{OK: true, GateID: g.ID, MeasuredAt: now, DownloadMbps: &bw,
			ExitRTTs: []contracts.ExitRTT{{ExitID: exitAI.ID, Label: "AI", RTTMS: &rtt}}}
		fc := spec.forecast
		if fc.QuotaRisk == "" {
			fc = gateTrafficForecast{QuotaRisk: forecastRiskNone}
		}
		forecasts[g.ID] = fc
		for _, ago := range []time.Duration{10 * time.Minute, 30 * time.Minute} {
			s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(g.ID).
				SetAt(now.Add(-ago)).SetCPUSteal(spec.steal).ExecX(ctx)
		}
		f.gates = append(f.gates, g)
		f.daily = append(f.daily, d)
		f.ai = append(f.ai, a)
		f.entries = append(f.entries, selectorEntryFor(d, g), selectorEntryFor(a, g))
		if spec.extraAI {
			a2 := s.Store.Ent.Node.Create().SetGateID(g.ID).SetName(spec.name + "-ai-tuic").SetKernel("sing-box").
				SetProtocol("tuic").SetPort(35201 + i).SetExitID(exitAI.ID).SetEnabled(true).SaveX(ctx)
			f.entries = append(f.entries, selectorEntryFor(a2, g))
		}
	}
	installScenarioHooks(t, s, benches, nil, map[int]contracts.PeakCompare{}, nil)
	s.hooks.advisorGateTrafficForecast = func(_ context.Context, gateID int, _ time.Time) (gateTrafficForecast, error) {
		return forecasts[gateID], nil
	}

	mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": mustLoadPolicy(t, adminU).Revision,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{exitAI.ID}},
	}, 200)
	for _, g := range mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID)).Groups {
		if g.Selector != nil && slices.Contains(g.Selector.ExitIDs, exitAI.ID) {
			f.aiGroupID = g.ID
		}
	}
	if f.aiGroupID == 0 {
		t.Fatal("AI selector group not created")
	}
	return f
}

type hardFactsClashDoc struct {
	Groups []struct {
		Name    string   `yaml:"name"`
		Type    string   `yaml:"type"`
		Proxies []string `yaml:"proxies"`
	} `yaml:"proxy-groups"`
	Rules []string `yaml:"rules"`
}

func (c hardFactsClashDoc) group(name string) ([]string, bool) {
	for _, g := range c.Groups {
		if g.Name == name {
			return g.Proxies, true
		}
	}
	return nil, false
}

func (c hardFactsClashDoc) rulePolicy(domain string) string {
	for _, r := range c.Rules {
		parts := strings.Split(r, ",")
		if len(parts) >= 3 && parts[1] == domain {
			return parts[2]
		}
	}
	return ""
}

func (f hardFactsFixture) render(t *testing.T) (hardFactsClashDoc, subout.CompatibilityReport, string) {
	t.Helper()
	ctx := t.Context()
	u := f.s.Store.Ent.User.GetX(ctx, f.adminID)
	p, err := f.s.planEntries(ctx, u, f.entries, false)
	if err != nil {
		t.Fatalf("planEntries: %v", err)
	}
	plan, items := f.s.subPlan(ctx, p)
	plan.Custom = append(plan.Custom,
		subout.Rule{ID: "daily-auto", Kind: "domain_suffix", Values: []string{"daily.example"}, Target: "auto"},
		subout.Rule{ID: "ai-line", Kind: "domain_suffix", Values: []string{"ai.example"}, Target: fmt.Sprintf("group:%d", f.aiGroupID)},
	)
	body, _, rep, err := subout.RenderPlanDetailed(items, "clash", plan)
	if err != nil {
		t.Fatalf("RenderPlanDetailed(clash): %v", err)
	}
	var doc hardFactsClashDoc
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("parse clash: %v\n%s", err, body)
	}
	return doc, rep, string(body)
}

func (f hardFactsFixture) singlePointAlerts(t *testing.T) []alertCondition {
	t.Helper()
	conds, err := f.s.alertConditions(t.Context(), time.Now(), defaultAlertRules())
	if err != nil {
		t.Fatalf("alertConditions: %v", err)
	}
	var out []alertCondition
	for _, c := range conds {
		if c.Kind == "pool.single_point" && c.Severity != "" {
			out = append(out, c)
		}
	}
	return out
}

func containsMemberNamed(members []string, name string) bool {
	return slices.ContainsFunc(members, func(m string) bool { return strings.Contains(m, name) })
}

func memberIndexNamed(members []string, name string) int {
	return slices.IndexFunc(members, func(m string) bool { return strings.Contains(m, name) })
}

// A：一台正常最优、一台限速、一台 steal 高、一台延迟是 3 倍、一台配额预测会超 → 五台全进自动选择与 AI 主备组，正常且延迟最低的排第一。
func TestHardFactsSoftWarningsStayInPoolsAndRankAfterNormal(t *testing.T) {
	parallelTest(t)
	daysLeft := 2.0
	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "hf-rate", bwMbps: 10, steal: 1, rttMS: 100},
		hardFactsGateSpec{name: "hf-steal", bwMbps: 400, steal: 35, rttMS: 105},
		hardFactsGateSpec{name: "hf-slow-rtt", bwMbps: 400, steal: 1, rttMS: 300},
		hardFactsGateSpec{name: "hf-quota-pred", bwMbps: 400, steal: 1, rttMS: 110, forecast: gateTrafficForecast{QuotaRisk: forecastRiskCritical, EstimatedDaysLeft: &daysLeft}},
		hardFactsGateSpec{name: "hf-normal", bwMbps: 400, steal: 1, rttMS: 100},
	)
	doc, _, body := f.render(t)
	autoMembers, ok := doc.group(subout.GroupAuto)
	if !ok {
		t.Fatalf("自动选择 group missing\n%s", body)
	}
	for _, n := range f.daily {
		if !containsMemberNamed(autoMembers, n.Name) {
			t.Fatalf("自动选择 members %v missing %s\n%s", autoMembers, n.Name, body)
		}
	}
	aiMembers, ok := doc.group(contracts.ScenarioAIGroupName + " · 主备切换")
	if !ok {
		t.Fatalf("AI 主备切换 group missing\n%s", body)
	}
	for _, n := range f.ai {
		if !containsMemberNamed(aiMembers, n.Name) {
			t.Fatalf("AI 主备切换 members %v missing %s\n%s", aiMembers, n.Name, body)
		}
	}
	if first := aiMembers[0]; !strings.Contains(first, f.ai[4].Name) {
		t.Fatalf("AI 主备切换 first member = %q, want normal lowest-RTT %s (all=%v)", first, f.ai[4].Name, aiMembers)
	}
	// 四台第 2 档内部按到 AI 落地延迟升序：100 < 105 < 110 < 300。
	if memberIndexNamed(aiMembers, "hf-rate-ai") > memberIndexNamed(aiMembers, "hf-steal-ai") ||
		memberIndexNamed(aiMembers, "hf-steal-ai") > memberIndexNamed(aiMembers, "hf-quota-pred-ai") ||
		memberIndexNamed(aiMembers, "hf-quota-pred-ai") > memberIndexNamed(aiMembers, "hf-slow-rtt-ai") {
		t.Fatalf("AI 主备切换 tier-2 order = %v, want rate(100) < steal(105) < quota-pred(110) < slow-rtt(300)", aiMembers)
	}
}

// B：标了「超额按量计费」且实际已用量 >= 额度 → 剔除；已用量改为 90%（预测会超）→ 不剔除、排后面。
func TestHardFactsOverageBillingExclusionBoundary(t *testing.T) {
	parallelTest(t)
	daysLeft := 1.0
	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "hf-normal", bwMbps: 400, steal: 1, rttMS: 120},
		hardFactsGateSpec{name: "hf-overage", bwMbps: 400, steal: 1, rttMS: 80, forecast: gateTrafficForecast{QuotaRisk: forecastRiskCritical, EstimatedDaysLeft: &daysLeft}},
	)
	ctx := t.Context()
	overageGate := f.gates[1]
	path := "/api/v1/admin/gates/" + itoa(overageGate.ID) + "/traffic"
	cur := mustJSON(t, f.admin, "GET", path, nil, 200)
	curSettings, _ := cur["settings"].(map[string]any)
	if _, has := curSettings["overage_billing"]; !has {
		t.Fatalf("GET %s settings missing overage_billing: %+v", path, curSettings)
	}
	if curSettings["overage_billing"] != false {
		t.Fatalf("default overage_billing = %v, want false", curSettings["overage_billing"])
	}
	putRes := mustJSON(t, f.admin, "PUT", path, map[string]any{
		"quota":           1000,
		"mode":            "sum",
		"reset_day":       1,
		"overage_billing": true,
		"revision":        cur["revision"],
	}, 200)
	if got := putRes["settings"].(map[string]any)["overage_billing"]; got != true {
		t.Fatalf("PUT %s settings.overage_billing = %v, want true", path, got)
	}

	now := time.Now().UTC()
	start, next := networkPeriod(now, 1)
	saveUsage := func(totalTX uint64) {
		usage := gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: totalTX}
		f.s.Store.Ent.Resource.Create().SetKind(gateTrafficKind).SetKey(itoa(overageGate.ID)).
			SetData(mustToMap(t, usage)).OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().ExecX(ctx)
	}

	// 1. 实际已用量 == 额度（1000 / 1000）且 overage_billing=true → 保留进池并降权排在正常 VPS 后面。
	saveUsage(1000)
	doc, _, body := f.render(t)
	autoMembers, ok := doc.group(subout.GroupAuto)
	if !ok {
		t.Fatalf("自动选择 group missing\n%s", body)
	}
	if !containsMemberNamed(autoMembers, "hf-overage-daily") {
		t.Fatalf("overage exhausted gate must stay in 自动选择: %v", autoMembers)
	}
	if memberIndexNamed(autoMembers, "hf-normal-daily") > memberIndexNamed(autoMembers, "hf-overage-daily") {
		t.Fatalf("自动选择 should rank normal before overage exhausted: %v", autoMembers)
	}
	aiMembers, ok := doc.group(contracts.ScenarioAIGroupName + " · 主备切换")
	if !ok {
		t.Fatalf("AI 主备切换 group missing\n%s", body)
	}
	if !containsMemberNamed(aiMembers, "hf-overage-ai") {
		t.Fatalf("overage exhausted gate must stay in AI 主备切换: %v", aiMembers)
	}
	if memberIndexNamed(aiMembers, "hf-normal-ai") > memberIndexNamed(aiMembers, "hf-overage-ai") {
		t.Fatalf("AI 主备切换 should rank normal before overage exhausted even with lower RTT: %v", aiMembers)
	}

	// 2. 实际已用量改为额度的 90%（900 / 1000，预测会超）→ 不剔除，且因配额预警排在正常 VPS 后面。
	saveUsage(900)
	doc, _, _ = f.render(t)
	autoMembers, _ = doc.group(subout.GroupAuto)
	if !containsMemberNamed(autoMembers, "hf-overage-daily") {
		t.Fatalf("90%% usage (predicted overage) must stay in 自动选择: %v", autoMembers)
	}
	aiMembers, _ = doc.group(contracts.ScenarioAIGroupName + " · 主备切换")
	if !containsMemberNamed(aiMembers, "hf-overage-ai") {
		t.Fatalf("90%% usage (predicted overage) must stay in AI 主备切换: %v", aiMembers)
	}
	if memberIndexNamed(aiMembers, "hf-normal-ai") > memberIndexNamed(aiMembers, "hf-overage-ai") {
		t.Fatalf("AI 主备切换 should rank normal before predicted-overage even with lower RTT: %v", aiMembers)
	}

	// 3. quota > 0 且实际已用量 >= 额度，但 overage_billing=false → 不剔除、排后面。
	cur = mustJSON(t, f.admin, "GET", path, nil, 200)
	mustJSON(t, f.admin, "PUT", path, map[string]any{
		"quota":           1000,
		"mode":            "sum",
		"reset_day":       1,
		"overage_billing": false,
		"revision":        cur["revision"],
	}, 200)
	saveUsage(1200)
	doc, _, _ = f.render(t)
	autoMembers, _ = doc.group(subout.GroupAuto)
	if !containsMemberNamed(autoMembers, "hf-overage-daily") {
		t.Fatalf("exhausted gate without overage_billing must stay in 自动选择: %v", autoMembers)
	}
	aiMembers, _ = doc.group(contracts.ScenarioAIGroupName + " · 主备切换")
	if !containsMemberNamed(aiMembers, "hf-overage-ai") {
		t.Fatalf("exhausted gate without overage_billing must stay in AI 主备切换: %v", aiMembers)
	}
	if memberIndexNamed(aiMembers, "hf-normal-ai") > memberIndexNamed(aiMembers, "hf-overage-ai") {
		t.Fatalf("exhausted gate without overage_billing should rank after normal: %v", aiMembers)
	}

	// 4. quota == 0 表示不限，即使 overage_billing=true 且用量 > 0 也不剔除。
	cur = mustJSON(t, f.admin, "GET", path, nil, 200)
	mustJSON(t, f.admin, "PUT", path, map[string]any{
		"quota":           0,
		"mode":            "sum",
		"reset_day":       1,
		"overage_billing": true,
		"revision":        cur["revision"],
	}, 200)
	saveUsage(5000)
	doc, _, _ = f.render(t)
	autoMembers, _ = doc.group(subout.GroupAuto)
	if !containsMemberNamed(autoMembers, "hf-overage-daily") {
		t.Fatalf("quota=0 gate must never be excluded: %v", autoMembers)
	}
}

// C：全部离线 → 节点仍保留进池并降权，自动选择组与 AI 组不为空，无空池告警。
func TestHardFactsAllOfflineEmptyPools(t *testing.T) {
	parallelTest(t)
	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "hf-down-1", bwMbps: 400, steal: 1, rttMS: 100, offline: true},
		hardFactsGateSpec{name: "hf-down-2", bwMbps: 400, steal: 1, rttMS: 110, offline: true},
	)
	doc, rep, body := f.render(t)
	autoMembers, ok := doc.group(subout.GroupAuto)
	if !ok {
		t.Fatalf("自动选择 must remain when every VPS is offline\n%s", body)
	}
	if !containsMemberNamed(autoMembers, "hf-down-1-daily") || !containsMemberNamed(autoMembers, "hf-down-2-daily") {
		t.Fatalf("自动选择 members = %v, want both offline gates retained", autoMembers)
	}
	if pol := doc.rulePolicy("daily.example"); pol != subout.GroupAuto {
		t.Fatalf("auto rule policy = %q, want %q\n%s", pol, subout.GroupAuto, body)
	}
	if pol := doc.rulePolicy("ai.example"); pol != contracts.ScenarioAIGroupName {
		t.Fatalf("AI rule policy = %q, want %q\n%s", pol, contracts.ScenarioAIGroupName, body)
	}
	if slices.ContainsFunc(rep.Warnings, func(w subout.RuleImpact) bool { return w.Reason == subout.AutoPoolEmptyReason }) {
		t.Fatalf("unexpected empty auto pool warning when offline gates are retained: %+v", rep.Warnings)
	}
}

// D：池子里只剩 1 台 VPS（哪怕有 2 条线路）→ 产生 pool.single_point 告警；有 2 台 → 不产生。
func TestHardFactsPoolSinglePointAlert(t *testing.T) {
	parallelTest(t)

	// 1 台在线 VPS（带 2 条 AI 线路）+ 1 台离线 VPS → 日常与 AI 池各产生 1 条 pool.single_point。
	f1 := newHardFactsFixture(t,
		hardFactsGateSpec{name: "hf-solo", bwMbps: 400, steal: 1, rttMS: 100, extraAI: true},
		hardFactsGateSpec{name: "hf-off", bwMbps: 400, steal: 1, rttMS: 90, offline: true},
	)
	alerts := f1.singlePointAlerts(t)
	hasDaily := slices.ContainsFunc(alerts, func(a alertCondition) bool { return a.ObjectType == "system" })
	hasAI := slices.ContainsFunc(alerts, func(a alertCondition) bool { return a.ObjectType == "exit" && a.ObjectID == f1.exitAI.ID })
	if !hasDaily || !hasAI {
		t.Fatalf("single VPS pool alerts = %+v, want both system(daily) and exit(%d)", alerts, f1.exitAI.ID)
	}

	// 2 台在线 VPS（其中 1 台限速但未剔除）→ 两个池子都有 2 台 VPS，不产生 pool.single_point。
	f2 := newHardFactsFixture(t,
		hardFactsGateSpec{name: "hf-a", bwMbps: 400, steal: 1, rttMS: 100},
		hardFactsGateSpec{name: "hf-b", bwMbps: 10, steal: 1, rttMS: 110},
	)
	if got := f2.singlePointAlerts(t); len(got) != 0 {
		t.Fatalf("two-VPS pool must not emit pool.single_point, got %+v", got)
	}
}

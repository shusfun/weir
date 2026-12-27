package center

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

type scenarioFixture struct {
	s      *Server
	admin  *testClient
	adminU *ent.User
	gateA  *ent.Gate // 同机中心机
	gateB  *ent.Gate // 高带宽 400Mbps
	gateC  *ent.Gate // 限速机 20Mbps
	gateD  *ent.Gate // 未测速
	exitF  *ent.Exit // freedom
	exitX  *ent.Exit // 住宅 socks5 (purity low)
	exitY  *ent.Exit // hosting socks5 (purity high)
	exitZ  *ent.Exit // node 类型链式出口 (2 跳)
	nodeA  *ent.Node // gateA freedom
	nodeBX *ent.Node // gateB -> exitX
	nodeBF *ent.Node // gateB -> freedom
	nodeCX *ent.Node // gateC -> exitX
	nodeDF *ent.Node // gateD -> freedom
	nodeBZ *ent.Node // gateB -> exitZ
	nodeYS *ent.Node // gateB -> exitY (供 exitZ 指向，构成 2 跳)
}

func installScenarioHooks(t *testing.T, s *Server, benches map[int]*contracts.GateBenchmark, purities map[int]*contracts.ExitPurity, peaks map[int]contracts.PeakCompare, modes map[int]struct {
	mode      string
	followers int
}) {
	t.Helper()
	s.hooks.advisorGateBenchmark = func(_ context.Context, gateID int) (*contracts.GateBenchmark, error) {
		return benches[gateID], nil
	}
	s.hooks.advisorExitPurity = func(_ context.Context, exitID int) (*contracts.ExitPurity, error) {
		return purities[exitID], nil
	}
	s.hooks.advisorPeakCompare = func(_ context.Context, gateID, _ int) (contracts.PeakCompare, error) {
		return peaks[gateID], nil
	}
	s.hooks.advisorUserProxyMode = func(_ context.Context, uid int) (string, int, error) {
		if m, ok := modes[uid]; ok {
			return m.mode, m.followers, nil
		}
		return contracts.ProxyModeGlobalOwner, 0, nil
	}
}

func newScenarioFixture(t *testing.T) scenarioFixture {
	t.Helper()
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	adminU, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).First(ctx)
	if err != nil {
		t.Fatal(err)
	}

	makeGate := func(name, centerURL, publicHost string, host map[string]any) *ent.Gate {
		g := s.Store.Ent.Gate.Create().
			SetName(name).
			SetPublicKey("pk-" + name).
			SetStatus(gate.StatusActive).
			SetCenterURL(centerURL).
			SetPublicHost(publicHost).
			SetLastSeenAt(now).
			SetHost(host).
			SaveX(ctx)
		return g
	}
	stealHigh := 8.5
	qdiscNoFQ := "pfifo_fast"
	gateA := makeGate("center-A", "https://127.0.0.1:8443", "203.0.113.10", map[string]any{})
	gateB := makeGate("fast-B", "https://center.example.test", "203.0.113.20", map[string]any{
		"health": map[string]any{
			"actual_qdisc": qdiscNoFQ,
			"cpu_steal":    stealHigh,
		},
	})
	gateC := makeGate("slow-C", "https://center.example.test", "203.0.113.30", map[string]any{})
	gateD := makeGate("unbench-D", "https://center.example.test", "203.0.113.40", map[string]any{})

	exitF := s.Store.Ent.Exit.Create().
		SetRemark("freedom-direct").
		SetTag("freedom-direct").
		SetKind(entexit.KindFreedom).
		SetEnabled(true).
		SaveX(ctx)
	exitX := s.Store.Ent.Exit.Create().
		SetRemark("res-socks5-X").
		SetTag("res-socks5-x").
		SetKind(entexit.KindSocks5).
		SetAddress("198.51.100.1").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	exitY := s.Store.Ent.Exit.Create().
		SetRemark("hosting-socks5-Y").
		SetTag("hosting-socks5-y").
		SetKind(entexit.KindSocks5).
		SetAddress("198.51.100.2").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	makeNode := func(g *ent.Gate, ex *ent.Exit, name string) *ent.Node {
		return s.Store.Ent.Node.Create().
			SetGateID(g.ID).
			SetName(name).
			SetKernel("xray").
			SetProtocol("vless").
			SetExitID(ex.ID).
			SetEnabled(true).
			SaveX(ctx)
	}
	nodeA := makeNode(gateA, exitF, "node-A-freedom")
	nodeBX := makeNode(gateB, exitX, "node-B-exitX")
	nodeBF := makeNode(gateB, exitF, "node-B-freedom")
	nodeCX := makeNode(gateC, exitX, "node-C-exitX")
	nodeDF := makeNode(gateD, exitF, "node-D-freedom")
	nodeYS := makeNode(gateB, exitY, "node-target-Y")

	exitZ := s.Store.Ent.Exit.Create().
		SetRemark("chain-node-Z").
		SetTag("chain-node-z").
		SetKind(entexit.KindNode).
		SetExitNodeID(nodeYS.ID).
		SetEnabled(true).
		SaveX(ctx)
	nodeBZ := makeNode(gateB, exitZ, "node-B-exitZ")

	bwB := 400.0
	bwC := 20.0
	rttB := 18.0
	googleOK := true
	benches := map[int]*contracts.GateBenchmark{
		gateB.ID: {
			OK:           true,
			GateID:       gateB.ID,
			MeasuredAt:   now,
			DownloadMbps: &bwB,
			ExitRTTs:     []contracts.ExitRTT{{ExitID: exitX.ID, Label: "X", RTTMS: &rttB}},
		},
		gateC.ID: {
			OK:           true,
			GateID:       gateC.ID,
			MeasuredAt:   now,
			DownloadMbps: &bwC,
		},
	}
	purities := map[int]*contracts.ExitPurity{
		exitX.ID: {
			OK:         true,
			ExitID:     exitX.ID,
			MeasuredAt: now,
			Risk:       "low",
			Type:       "residential",
			GoogleOK:   &googleOK,
		},
		exitY.ID: {
			OK:         true,
			ExitID:     exitY.ID,
			MeasuredAt: now,
			Risk:       "high",
			Type:       "hosting",
			GoogleOK:   &googleOK,
		},
	}
	installScenarioHooks(t, s, benches, purities, map[int]contracts.PeakCompare{}, nil)

	return scenarioFixture{
		s: s, admin: admin, adminU: adminU,
		gateA: gateA, gateB: gateB, gateC: gateC, gateD: gateD,
		exitF: exitF, exitX: exitX, exitY: exitY, exitZ: exitZ,
		nodeA: nodeA, nodeBX: nodeBX, nodeBF: nodeBF, nodeCX: nodeCX, nodeDF: nodeDF, nodeBZ: nodeBZ, nodeYS: nodeYS,
	}
}

func policyJSONBytes(t *testing.T, s *Server, uid int) []byte {
	t.Helper()
	u := s.Store.Ent.User.GetX(t.Context(), uid)
	b, err := json.Marshal(u.ProxyPolicy)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExitHops(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()

	hops, err := f.s.exitHops(ctx, f.exitF)
	if err != nil || hops != 0 {
		t.Fatalf("freedom hops = %d, %v; want 0, nil", hops, err)
	}
	hops, err = f.s.exitHops(ctx, f.exitX)
	if err != nil || hops != 1 {
		t.Fatalf("socks5 hops = %d, %v; want 1, nil", hops, err)
	}
	hops, err = f.s.exitHops(ctx, f.exitZ)
	if err != nil || hops != 2 {
		t.Fatalf("node->socks5 hops = %d, %v; want 2, nil", hops, err)
	}

	// node -> freedom should be 1 hop.
	exitNodeFree := f.s.Store.Ent.Exit.Create().
		SetRemark("node-to-freedom").
		SetTag("node-to-freedom").
		SetKind(entexit.KindNode).
		SetExitNodeID(f.nodeBF.ID).
		SetEnabled(true).
		SaveX(ctx)
	hops, err = f.s.exitHops(ctx, exitNodeFree)
	if err != nil || hops != 1 {
		t.Fatalf("node->freedom hops = %d, %v; want 1, nil", hops, err)
	}

	// blackhole must error.
	exitBH := f.s.Store.Ent.Exit.Create().SetRemark("bh").SetTag("bh").SetKind(entexit.KindBlackhole).SetEnabled(true).SaveX(ctx)
	if _, err := f.s.exitHops(ctx, exitBH); err == nil {
		t.Fatal("expected error for blackhole exit")
	}

	// Cycle must error.
	cycA := f.s.Store.Ent.Exit.Create().SetRemark("cycA").SetTag("cyca").SetKind(entexit.KindNode).SetEnabled(true).SaveX(ctx)
	cycNodeA := f.s.Store.Ent.Node.Create().SetGateID(f.gateB.ID).SetName("cycNA").SetKernel("xray").SetProtocol("vless").SetExitID(cycA.ID).SetEnabled(true).SaveX(ctx)
	cycA.Update().SetExitNodeID(cycNodeA.ID).ExecX(ctx)
	if _, err := f.s.exitHops(ctx, cycA); err == nil {
		t.Fatal("expected error for cyclic node exit")
	}

	// Depth > 4 must error.
	prevExit := f.exitF
	for i := 0; i < 6; i++ {
		n := f.s.Store.Ent.Node.Create().SetGateID(f.gateB.ID).SetName("deep-" + itoa(i)).SetKernel("xray").SetProtocol("vless").SetExitID(prevExit.ID).SetEnabled(true).SaveX(ctx)
		prevExit = f.s.Store.Ent.Exit.Create().SetRemark("deepE-" + itoa(i)).SetTag("deepe-" + itoa(i)).SetKind(entexit.KindNode).SetExitNodeID(n.ID).SetEnabled(true).SaveX(ctx)
	}
	if _, err := f.s.exitHops(ctx, prevExit); err == nil {
		t.Fatal("expected error for exit hop depth > 4")
	}
}

func TestScenarioAdvisorAndApply(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()

	// 非管理员访问必须 403；不存在用户 404。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{"email": "member-sc@example.test", "password": "Passw0rd-sc"}, 200)
	member := login(t, f.s, "member-sc@example.test", "Passw0rd-sc")
	mustJSON(t, member, "GET", "/api/v1/admin/scenario/advisor", nil, 403)
	mustJSON(t, member, "POST", "/api/v1/admin/scenario/apply", map[string]any{"ai_exit_id": f.exitX.ID, "ai_entry_gate_ids": []int{f.gateB.ID}}, 403)
	mustJSON(t, f.admin, "GET", "/api/v1/admin/scenario/advisor?user=99999", nil, 404)
	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply?user=99999", map[string]any{"ai_exit_id": f.exitX.ID, "ai_entry_gate_ids": []int{f.gateB.ID}}, 404)

	// 1. Advisor 画像与推荐方案。
	w := f.admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
	}
	var adv contracts.ScenarioAdvisor
	if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
		t.Fatal(err)
	}
	if adv.Scope != "global" {
		t.Fatalf("scope = %q, want global", adv.Scope)
	}
	assetByKey := map[string]contracts.ScenarioAsset{}
	for _, a := range adv.Assets {
		assetByKey[a.Kind+":"+itoa(a.ID)] = a
	}
	if got := assetByKey["gate:"+itoa(f.gateA.ID)].Role; got != contracts.AssetRoleCenterOnly {
		t.Fatalf("gate A role = %q, want %q", got, contracts.AssetRoleCenterOnly)
	}
	if got := assetByKey["gate:"+itoa(f.gateB.ID)].Role; got != contracts.AssetRoleHighBandwidth {
		t.Fatalf("gate B role = %q, want %q", got, contracts.AssetRoleHighBandwidth)
	}
	if !slices.Contains(assetByKey["gate:"+itoa(f.gateD.ID)].Badges, "带宽未测") {
		t.Fatalf("gate D badges missing 带宽未测: %+v", assetByKey["gate:"+itoa(f.gateD.ID)].Badges)
	}
	if slices.Contains(assetByKey["gate:"+itoa(f.gateB.ID)].Badges, "流量配额预测未接入") {
		t.Fatalf("gate B badges still contain stale placeholder 流量配额预测未接入: %+v", assetByKey["gate:"+itoa(f.gateB.ID)].Badges)
	}
	hasOptimizeAction := false
	for _, act := range assetByKey["gate:"+itoa(f.gateB.ID)].Actions {
		if act.Kind == "optimize_network" {
			hasOptimizeAction = true
		}
	}
	if !hasOptimizeAction {
		t.Fatalf("gate B expected optimize_network action: %+v", assetByKey["gate:"+itoa(f.gateB.ID)].Actions)
	}
	if assetByKey["exit:"+itoa(f.exitX.ID)].Role != contracts.AssetRoleAIFixedExit {
		t.Fatalf("exit X role = %q, want %q", assetByKey["exit:"+itoa(f.exitX.ID)].Role, contracts.AssetRoleAIFixedExit)
	}
	if assetByKey["exit:"+itoa(f.exitY.ID)].Role == contracts.AssetRoleAIFixedExit {
		t.Fatalf("exit Y must not be ai_fixed_exit")
	}
	if assetByKey["exit:"+itoa(f.exitZ.ID)].Role == contracts.AssetRoleAIFixedExit {
		t.Fatalf("exit Z must not be ai_fixed_exit")
	}
	if adv.RecommendedPlan.AIExitID == nil || *adv.RecommendedPlan.AIExitID != f.exitX.ID {
		t.Fatalf("recommended ai_exit_id = %v, want %d", adv.RecommendedPlan.AIExitID, f.exitX.ID)
	}
	if slices.Contains(adv.RecommendedPlan.AIEntryGateIDs, f.gateA.ID) || slices.Contains(adv.RecommendedPlan.AIEntryGateIDs, f.gateC.ID) {
		t.Fatalf("ai_entry_gate_ids must exclude A and C: %+v", adv.RecommendedPlan.AIEntryGateIDs)
	}
	if !slices.Contains(adv.RecommendedPlan.ExcludedGateIDs, f.gateC.ID) {
		t.Fatalf("excluded_gate_ids missing C: %+v", adv.RecommendedPlan.ExcludedGateIDs)
	}
	if !strings.Contains(strings.Join(adv.RecommendedPlan.SummaryLines, "\n"), "限速") {
		t.Fatalf("summary_lines missing 限速 reason: %+v", adv.RecommendedPlan.SummaryLines)
	}

	// 2. 全部不变量负向测试：返回 422 且 ProxyPolicy 逐字节不变。
	beforePolicy := policyJSONBytes(t, f.s, f.adminU.ID)
	negCases := []struct {
		name     string
		req      map[string]any
		wantCode string
	}{
		{"exit_2_hops", map[string]any{"ai_exit_id": f.exitZ.ID, "ai_entry_gate_ids": []int{f.gateB.ID}}, "scenario_invalid"},
		{"entry_rate_limited_C", map[string]any{"ai_exit_id": f.exitX.ID, "ai_entry_gate_ids": []int{f.gateC.ID}}, "scenario_invalid"},
		{"entry_colocated_A", map[string]any{"ai_exit_id": f.exitX.ID, "ai_entry_gate_ids": []int{f.gateA.ID}}, "scenario_invalid"},
		{"exit_purity_high_Y", map[string]any{"ai_exit_id": f.exitY.ID, "ai_entry_gate_ids": []int{f.gateB.ID}}, "scenario_invalid"},
		{"missing_ai_node_D", map[string]any{"ai_exit_id": f.exitX.ID, "ai_entry_gate_ids": []int{f.gateD.ID}}, "scenario_missing_ai_node"},
		{"daily_colocated_A", map[string]any{"ai_exit_id": f.exitX.ID, "ai_entry_gate_ids": []int{f.gateB.ID}, "daily_gate_ids": []int{f.gateA.ID}}, "scenario_invalid"},
	}
	for _, tc := range negCases {
		res := mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", tc.req, 422)
		errObj, _ := res["error"].(map[string]any)
		if errObj["code"] != tc.wantCode {
			t.Fatalf("%s: error code = %v, want %s (body=%v)", tc.name, errObj["code"], tc.wantCode, res)
		}
		after := policyJSONBytes(t, f.s, f.adminU.ID)
		if !bytes.Equal(beforePolicy, after) {
			t.Fatalf("%s: ProxyPolicy mutated on failed apply", tc.name)
		}
	}

	// 3. Dry-run 不写库。
	dryRes := mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply?dryRun=true", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
		"daily_gate_ids":    []int{f.gateB.ID, f.gateD.ID},
		"direct_domains":    []string{"app.example.com"},
	}, 200)
	if dryRes["dry_run"] == nil {
		t.Fatalf("dry-run response missing dry_run field: %v", dryRes)
	}
	if !bytes.Equal(beforePolicy, policyJSONBytes(t, f.s, f.adminU.ID)) {
		t.Fatal("dry-run apply mutated ProxyPolicy")
	}

	// 4. 正常 apply + 幂等。
	applyBody := map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
		"daily_gate_ids":    []int{f.gateB.ID, f.gateD.ID},
		"direct_domains":    []string{"app.example.com"},
	}
	applyRes := mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", applyBody, 200)
	if applyRes["ok"] != true {
		t.Fatalf("apply ok = %v", applyRes["ok"])
	}
	pol := loadPolicy(f.s.Store.Ent.User.GetX(ctx, f.adminU.ID))
	var aiGrp *contracts.ProxyGroup
	for i := range pol.Groups {
		if pol.Groups[i].Name == contracts.ScenarioAIGroupName {
			aiGrp = &pol.Groups[i]
		}
	}
	if aiGrp == nil {
		t.Fatalf("missing group %q: %+v", contracts.ScenarioAIGroupName, pol.Groups)
	}
	if aiGrp.Kind != "select" || !slices.Equal(aiGrp.Members, []string{"node:" + itoa(f.nodeBX.ID)}) {
		t.Fatalf("unexpected AI group: %+v", aiGrp)
	}
	hasAccountsGoogle, hasCloudCode, hasDirectApp := false, false, false
	aiTarget := "group:" + itoa(aiGrp.ID)
	for _, e := range pol.Custom.Entries {
		if e.Value == "accounts.google.com" && e.Target == aiTarget && e.Enabled {
			hasAccountsGoogle = true
		}
		if e.Value == "cloudcode-pa.googleapis.com" && e.Target == aiTarget && e.Enabled {
			hasCloudCode = true
		}
		if e.Value == "app.example.com" && e.Target == "direct" && e.Bypass && e.Enabled {
			hasDirectApp = true
		}
	}
	if !hasAccountsGoogle || !hasCloudCode || !hasDirectApp {
		t.Fatalf("missing expected rules: accounts.google.com=%t cloudcode-pa.googleapis.com=%t app.example.com=%t", hasAccountsGoogle, hasCloudCode, hasDirectApp)
	}
	groupCount := len(pol.Groups)
	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", applyBody, 200)
	pol2 := loadPolicy(f.s.Store.Ent.User.GetX(ctx, f.adminU.ID))
	if len(pol2.Groups) != groupCount {
		t.Fatalf("apply not idempotent: groups before=%d after=%d", groupCount, len(pol2.Groups))
	}
	if n := f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("scenario.apply")).CountX(ctx); n < 2 {
		t.Fatalf("expected scenario.apply audits >= 2, got %d", n)
	}

	// 入口 VPS 同时存在 relay（隐藏落地）与 client 直出节点时，高速直连组只收录 client 节点。
	directExitB, err := f.s.directExit(ctx, f.s.Store.Ent, f.gateB.ID)
	if err != nil {
		t.Fatalf("directExit gateB: %v", err)
	}
	relayNode := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetRole(node.RoleRelay).
		SetName("B-Relay").
		SetPreset("").
		SetKernel("").
		SetProtocol("").
		SetNetwork("").
		SetSecurity("").
		SetExitID(directExitB.ID).
		SetEnabled(true).
		SaveX(ctx)
	directClient := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetRole(node.RoleClient).
		SetName("B-Direct").
		SetPreset("hysteria2").
		SetKernel("sing-box").
		SetProtocol("hysteria2").
		SetNetwork("udp").
		SetSecurity("tls").
		SetPort(29888).
		SetExitID(directExitB.ID).
		SetEnabled(true).
		SaveX(ctx)
	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
		"daily_gate_ids":    []int{f.gateB.ID},
		"direct_domains":    []string{"app.example.com"},
		"direct_bypass":     true,
	}, 200)
	pol3 := loadPolicy(f.s.Store.Ent.User.GetX(ctx, f.adminU.ID))
	var dailyGrp *contracts.ProxyGroup
	for i := range pol3.Groups {
		if pol3.Groups[i].Name == contracts.ScenarioDailyGroupName {
			dailyGrp = &pol3.Groups[i]
		}
	}
	if dailyGrp == nil {
		t.Fatalf("missing daily group %q", contracts.ScenarioDailyGroupName)
	}
	if !slices.Contains(dailyGrp.Members, "node:"+itoa(directClient.ID)) || slices.Contains(dailyGrp.Members, "node:"+itoa(relayNode.ID)) {
		t.Fatalf("daily group members=%v, must include client node %d and exclude relay node %d", dailyGrp.Members, directClient.ID, relayNode.ID)
	}
}

func TestAIRouteFindings(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()

	// 先 apply 正常场景。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
		"direct_domains":    []string{"self.example.com"},
		"direct_bypass":     false,
	}, 200)

	// 手工把 2 跳节点 nodeBZ 加进 AI 极速，并把 X 设 3 天后到期，缓存 self.example.com -> gateB.PublicHost IP。
	u := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	pol := loadPolicy(u)
	for i := range pol.Groups {
		if pol.Groups[i].Name == contracts.ScenarioAIGroupName {
			pol.Groups[i].Members = append(pol.Groups[i].Members, "node:"+itoa(f.nodeBZ.ID))
		}
	}
	u.Update().SetProxyPolicy(policyMap(pol)).ExecX(ctx)
	f.exitX.Update().SetExpiresAt(time.Now().UTC().Add(3 * 24 * time.Hour)).ExecX(ctx)
	f.s.resolveCache.put("self.example.com", f.gateB.PublicHost, time.Now())

	findings, err := f.s.aiRouteFindings(ctx)
	if err != nil {
		t.Fatalf("aiRouteFindings err: %v", err)
	}
	kinds := map[string]bool{}
	for _, fd := range findings {
		kinds[fd.Kind] = true
	}
	for _, want := range []string{aiFindingMultiHop, aiFindingSplitExit, aiFindingExitExpiring, aiFindingDirectLooping} {
		if !kinds[want] {
			t.Fatalf("missing finding %q in %+v", want, findings)
		}
	}
}

package center

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func seedSelectorConsoleCreds(t *testing.T, s *Server, u *ent.User, nodes []*ent.Node) {
	t.Helper()
	ctx := t.Context()
	links, err := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Order(ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) == 0 {
		t.Fatalf("user %d has no links", u.ID)
	}
	l := links[0]
	for i, n := range nodes {
		exists, err := s.Store.Ent.Credential.Query().
			Where(credential.UserIDEQ(u.ID), credential.LinkIDEQ(l.ID), credential.NodeIDEQ(n.ID)).
			Exist(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			continue
		}
		s.Store.Ent.Credential.Create().
			SetUserID(u.ID).
			SetLinkID(l.ID).
			SetNodeID(n.ID).
			SetStatsKey("sel-console-" + itoa(u.ID) + "-" + itoa(n.ID) + "-" + itoa(i)).
			SetUUID("11111111-1111-4111-8111-" + itoa(100000000000+u.ID*1000+n.ID)).
			SetPassword("pw-sel-" + itoa(u.ID) + "-" + itoa(n.ID)).
			SaveX(ctx)
	}
}

func setupSelectorConsoleFixture(t *testing.T) (scenarioFixture, map[int]*contracts.GateBenchmark) {
	t.Helper()
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 给节点补齐可生成 shareLink 的最小字段；禁用与测试无关的 2 跳节点。
	configureNode := func(n *ent.Node, port int, preset string) {
		n.Update().
			SetPort(port).
			SetNetwork("tcp").
			SetSecurity("tls").
			SetPreset(preset).
			SetSettings(map[string]any{"tls_sni": "node.example.test"}).
			ExecX(ctx)
	}
	configureNode(f.nodeA, 34001, "vless-tls")
	configureNode(f.nodeBF, 34002, "vless-tls")
	configureNode(f.nodeBX, 34003, "hysteria2")
	configureNode(f.nodeCX, 34004, "hysteria2")
	configureNode(f.nodeDF, 34005, "vless-tls")
	f.nodeBZ.Update().SetEnabled(false).ExecX(ctx)
	f.nodeYS.Update().SetEnabled(false).ExecX(ctx)

	// 确保管理员有可用于 customPlanned 的启用订阅链接和凭据。
	links, err := f.s.Store.Ent.Link.Query().Where(link.UserIDEQ(f.adminU.ID)).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) == 0 {
		mustJSON(t, f.admin, "POST", "/api/v1/me/links", map[string]any{"name": "default"}, 200)
	}
	seedSelectorConsoleCreds(t, f.s, f.adminU, []*ent.Node{f.nodeA, f.nodeBF, f.nodeBX, f.nodeCX, f.nodeDF})

	bwB, bwC, bwD := 400.0, 20.0, 400.0
	rttB, rttC := 18.0, 22.0
	googleOK := true
	benches := map[int]*contracts.GateBenchmark{
		f.gateB.ID: {
			OK:           true,
			GateID:       f.gateB.ID,
			MeasuredAt:   now,
			DownloadMbps: &bwB,
			ExitRTTs:     []contracts.ExitRTT{{ExitID: f.exitX.ID, Label: "X", RTTMS: &rttB}},
		},
		f.gateC.ID: {
			OK:           true,
			GateID:       f.gateC.ID,
			MeasuredAt:   now,
			DownloadMbps: &bwC,
			ExitRTTs:     []contracts.ExitRTT{{ExitID: f.exitX.ID, Label: "X", RTTMS: &rttC}},
		},
		f.gateD.ID: {
			OK:           true,
			GateID:       f.gateD.ID,
			MeasuredAt:   now,
			DownloadMbps: &bwD,
		},
	}
	purities := map[int]*contracts.ExitPurity{
		f.exitX.ID: {
			OK:         true,
			ExitID:     f.exitX.ID,
			MeasuredAt: now,
			Risk:       "low",
			Type:       "residential",
			GoogleOK:   &googleOK,
		},
	}
	installScenarioHooks(t, f.s, benches, purities, map[int]contracts.PeakCompare{}, nil)

	// 通过编排接口落库 AI 专线选择器组与 AI 域名规则。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{f.gateB.ID},
	}, 200)
	return f, benches
}

func findGroupCard(t *testing.T, view map[string]any, name string) map[string]any {
	t.Helper()
	groups, _ := view["groups"].([]any)
	for _, raw := range groups {
		card, _ := raw.(map[string]any)
		g, _ := card["group"].(map[string]any)
		if g["name"] == name {
			return card
		}
	}
	t.Fatalf("group card %q not found in %+v", name, groups)
	return nil
}

func findCustomEntryByTarget(t *testing.T, view map[string]any, target string) map[string]any {
	t.Helper()
	custom, _ := view["custom"].(map[string]any)
	entries, _ := custom["entries"].([]any)
	for _, raw := range entries {
		ev, _ := raw.(map[string]any)
		if ev["target"] == target {
			return ev
		}
	}
	t.Fatalf("custom entry with target %q not found in %+v", target, entries)
	return nil
}

func TestSelectorConsoleProxyViewAndEmptySelector(t *testing.T) {
	f, _ := setupSelectorConsoleFixture(t)
	ctx := t.Context()

	// 1. 正常态：管理员 GET /api/v1/proxy，AI 专线有展开成员、条目不是 reject。
	view := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	card := findGroupCard(t, view, contracts.ScenarioAIGroupName)
	gMap := card["group"].(map[string]any)
	gid := int(gMap["id"].(float64))
	wantTarget := "group:" + itoa(gid)
	if valid := int(card["valid_members"].(float64)); valid != 2 {
		t.Fatalf("ai selector valid_members = %d, want 2 (card=%+v)", valid, card)
	}
	if eff := card["effective_target"]; eff != wantTarget {
		t.Fatalf("ai selector effective_target = %v, want %q", eff, wantTarget)
	}
	if card["selector"] == nil {
		t.Fatalf("ai selector field missing: %+v", card)
	}
	members := card["members"].([]any)
	if len(members) != 2 || members[0].(map[string]any)["ref"] != "node:"+itoa(f.nodeBX.ID) || members[0].(map[string]any)["available"] != true || members[1].(map[string]any)["ref"] != "node:"+itoa(f.nodeCX.ID) {
		t.Fatalf("ai selector members = %+v, want [node:%d, node:%d] with fast gate first", members, f.nodeBX.ID, f.nodeCX.ID)
	}
	aiEntry := findCustomEntryByTarget(t, view, wantTarget)
	if aiEntry["effective_target"] == "reject" {
		t.Fatalf("ai custom entry effective_target = reject, want %q (entry=%+v)", wantTarget, aiEntry)
	}

	// 非管理员视图：展开成员仍可见，且不得泄露 VPS 名称或 IP。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "sel-view-member@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{f.nodeBX.ID},
	}, 200)
	member := login(t, f.s, "sel-view-member@example.test", "MemberPass2026!")
	memberU, err := f.s.Store.Ent.User.Query().Where(user.EmailEQ("sel-view-member@example.test")).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "member-default"}, 200)
	seedSelectorConsoleCreds(t, f.s, memberU, []*ent.Node{f.nodeBX})
	memberResp := member.do("GET", "/api/v1/proxy", nil, nil)
	if memberResp.Code != 200 {
		t.Fatalf("member GET /api/v1/proxy = %d %s", memberResp.Code, memberResp.Body.String())
	}
	memberBody := memberResp.Body.String()
	for _, secret := range []string{f.gateB.Name, f.gateB.PublicHost, f.gateC.Name, f.gateC.PublicHost} {
		if strings.Contains(memberBody, secret) {
			t.Fatalf("member /api/v1/proxy leaked %q: %s", secret, memberBody)
		}
	}
	var memberView map[string]any
	if err := json.Unmarshal(memberResp.Body.Bytes(), &memberView); err != nil {
		t.Fatal(err)
	}
	memberCard := findGroupCard(t, memberView, contracts.ScenarioAIGroupName)
	if valid := int(memberCard["valid_members"].(float64)); valid != 1 {
		t.Fatalf("member ai selector valid_members = %d, want 1 (card=%+v)", valid, memberCard)
	}

	// 2. 所有 AI 入口 Gate 设离线 -> 成员仍保留并降权（effective_target 仍指向分组，valid_members=0，成员警告含「离线」）。
	offline := time.Now().UTC().Add(-10 * time.Minute)
	f.gateB.Update().SetLastSeenAt(offline).ExecX(ctx)
	f.gateC.Update().SetLastSeenAt(offline).ExecX(ctx)

	emptyView := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	emptyCard := findGroupCard(t, emptyView, contracts.ScenarioAIGroupName)
	if eff := emptyCard["effective_target"]; eff != wantTarget {
		t.Fatalf("offline ai selector effective_target = %v, want %q (card=%+v)", eff, wantTarget, emptyCard)
	}
	if valid := int(emptyCard["valid_members"].(float64)); valid != 0 {
		t.Fatalf("offline ai selector valid_members = %d, want 0", valid)
	}
	emptyMembers, _ := emptyCard["members"].([]any)
	if len(emptyMembers) != 2 {
		t.Fatalf("offline ai selector members len = %d, want 2 (card=%+v)", len(emptyMembers), emptyCard)
	}
	for _, raw := range emptyMembers {
		m := raw.(map[string]any)
		if m["available"] != false {
			t.Fatalf("offline ai selector member available = %v, want false (member=%+v)", m["available"], m)
		}
		line, _ := m["line"].(map[string]any)
		if warns := readEligibilityStrings(t, line, "warnings"); !slices.Contains(warns, "离线") {
			t.Fatalf("offline ai selector member line warnings = %v, want contain 离线", warns)
		}
	}
	emptyEntry := findCustomEntryByTarget(t, emptyView, wantTarget)
	if eff := emptyEntry["effective_target"]; eff != wantTarget {
		t.Fatalf("offline ai entry effective_target = %v, want %q", eff, wantTarget)
	}
	if warn, ok := emptyEntry["warning"]; ok && warn != "" {
		t.Fatalf("offline ai entry warning = %v, want empty when members are retained", warn)
	}
}

func TestSelectorConsoleAutoPoolEmpty(t *testing.T) {
	f, benches := setupSelectorConsoleFixture(t)
	ctx := t.Context()

	// 写入一条 target=auto 的启用清单规则。
	u := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	pol := mustLoadPolicy(t, u)
	pol.Custom.Entries = append(pol.Custom.Entries, contracts.CustomEntry{
		ID:      "auto-rule-1",
		Kind:    "domain_suffix",
		Value:   "auto-test.example",
		Target:  "auto",
		Enabled: true,
	})
	u.Update().SetProxyPolicy(mustPolicyMap(t, pol)).ExecX(ctx)

	// 所有直连 Gate 均保持在线但设为限速（10Mbps）：限速只进提醒与排序不剔除，自动池仍包含它们，规则仍指向自动选择。
	slowBW := 10.0
	now := time.Now().UTC()
	benches[f.gateB.ID].DownloadMbps = &slowBW
	benches[f.gateB.ID].MeasuredAt = now
	benches[f.gateD.ID].DownloadMbps = &slowBW
	benches[f.gateD.ID].MeasuredAt = now

	view := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	autoEntry := findCustomEntryByTarget(t, view, "auto")
	if eff := autoEntry["effective_target"]; eff != "auto" {
		t.Fatalf("auto entry effective_target = %v, want auto when only soft-excluded VPS remain (entry=%+v)", eff, autoEntry)
	}
	if warn, ok := autoEntry["warning"]; ok {
		t.Fatalf("degraded auto pool must not warn as empty, got %v", warn)
	}

	// 直连 Gate 全部离线：仍保留进池并降权，自动池不为空，规则仍指向 auto 且不报空池警告。
	stale := now.Add(-time.Hour)
	for _, g := range []*ent.Gate{f.gateA, f.gateB, f.gateD} {
		f.s.Store.Ent.Gate.UpdateOneID(g.ID).SetLastSeenAt(stale).ExecX(ctx)
	}
	view = mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	autoEntry = findCustomEntryByTarget(t, view, "auto")
	if eff := autoEntry["effective_target"]; eff != "auto" {
		t.Fatalf("auto entry effective_target = %v, want auto when all gates offline but retained (entry=%+v)", eff, autoEntry)
	}
	if warn, ok := autoEntry["warning"]; ok {
		t.Fatalf("offline-retained auto pool must not warn as empty, got %v", warn)
	}
}

func TestSelectorConsoleCustomMatchPreview(t *testing.T) {
	f, _ := setupSelectorConsoleFixture(t)
	res := mustJSON(t, f.admin, "POST", "/api/v1/proxy/custom/test", map[string]any{
		"target": "api.openai.com",
	}, 200)
	match, _ := res["match"].(map[string]any)
	if got := match["policy"]; got != contracts.ScenarioAIGroupName {
		t.Fatalf("match.policy = %v, want %q (full=%+v)", got, contracts.ScenarioAIGroupName, res)
	}
}

func TestSelectorConsoleAILatencyBaseline(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 禁用 fixture 自带的 AI 节点，只保留本用例构造的 3 台 Gate。
	f.nodeBX.Update().SetEnabled(false).ExecX(ctx)
	f.nodeCX.Update().SetEnabled(false).ExecX(ctx)

	makeGate := func(name, host string) *ent.Gate {
		return f.s.Store.Ent.Gate.Create().
			SetName(name).
			SetPublicKey("pk-" + name).
			SetStatus(gate.StatusActive).
			SetCenterURL("https://center.example.test").
			SetPublicHost(host).
			SetLastSeenAt(now).
			SetHost(map[string]any{}).
			SaveX(ctx)
	}
	g1 := makeGate("ai-lat-1", "203.0.113.71")
	g2 := makeGate("ai-lat-2", "203.0.113.72")
	g3 := makeGate("non-ai-fast", "203.0.113.73")

	f.s.Store.Ent.Node.Create().
		SetGateID(g1.ID).SetRole(node.RoleClient).SetName("g1-sb-ai").
		SetKernel("sing-box").SetProtocol("hysteria2").SetExitID(f.exitX.ID).SetEnabled(true).SaveX(ctx)
	f.s.Store.Ent.Node.Create().
		SetGateID(g2.ID).SetRole(node.RoleClient).SetName("g2-sb-ai").
		SetKernel("sing-box").SetProtocol("hysteria2").SetExitID(f.exitX.ID).SetEnabled(true).SaveX(ctx)
	// g3 无 AI 节点，仅有直连 freedom 节点。
	f.s.Store.Ent.Node.Create().
		SetGateID(g3.ID).SetRole(node.RoleClient).SetName("g3-direct").
		SetKernel("xray").SetProtocol("vless").SetExitID(f.exitF.ID).SetEnabled(true).SaveX(ctx)

	// g1=260ms、g2=270ms；g3 无 AI 节点但 RTT=50ms。
	// 若 g3 混入基准：best=50ms、threshold=max(250, 100)=250ms，会把 g1/g2 全部误判为慢入口。
	// 正确口径仅看有 sing-box AI 节点的 Gate：best=260ms、threshold=max(250, 520)=520ms，g1/g2 均合格。
	bw := 300.0
	googleOK := true
	benches := map[int]*contracts.GateBenchmark{
		g1.ID:      makeTestBench(&bw, f.exitX.ID, floatPtr(260)),
		g2.ID:      makeTestBench(&bw, f.exitX.ID, floatPtr(270)),
		g3.ID:      makeTestBench(&bw, f.exitX.ID, floatPtr(50)),
		f.gateB.ID: makeTestBench(floatPtr(400), f.exitX.ID, nil),
		f.gateC.ID: makeTestBench(floatPtr(20), f.exitX.ID, nil),
	}
	purities := map[int]*contracts.ExitPurity{
		f.exitX.ID: {OK: true, ExitID: f.exitX.ID, MeasuredAt: now, Risk: "low", Type: "residential", GoogleOK: &googleOK},
	}
	installScenarioHooks(t, f.s, benches, purities, map[int]contracts.PeakCompare{}, nil)

	w := f.admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
	}
	var adv contracts.ScenarioAdvisor
	if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(adv.RecommendedPlan.AIEntryGateIDs, g1.ID) || !slices.Contains(adv.RecommendedPlan.AIEntryGateIDs, g2.ID) {
		t.Fatalf("recommended AIEntryGateIDs = %v, want containing both g1=%d and g2=%d (summary=%v)",
			adv.RecommendedPlan.AIEntryGateIDs, g1.ID, g2.ID, adv.RecommendedPlan.SummaryLines)
	}

	mustJSON(t, f.admin, "POST", "/api/v1/admin/scenario/apply", map[string]any{
		"ai_exit_id":        f.exitX.ID,
		"ai_entry_gate_ids": []int{g1.ID, g2.ID},
	}, 200)
}

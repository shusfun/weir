package center

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func TestHealthSingleSourceExitProbeConsistency(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 节点本身探测正常，出口实测失败；链式与非链式节点都应走 applyExitProbeHealth 得到一致的 down 与原因。
	f.putReach(t, f.nodeBX, "ok", f.binding(t, f.nodeBX), now)
	f.putReach(t, f.nodeBF, "ok", f.binding(t, f.nodeBF), now)
	if err := f.s.saveExitProbe(ctx, exitOwner(f.exitX.ID), &exitProbe{
		OK:    false,
		Error: "DNS 解析超时",
		At:    now,
	}); err != nil {
		t.Fatal(err)
	}

	chainExit := f.s.Store.Ent.Exit.Create().
		SetRemark("chain-probe-fail").
		SetTag("chain-probe-fail").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.88").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	if err := f.s.saveExitProbe(ctx, exitOwner(chainExit.ID), &exitProbe{
		OK:    false,
		Error: "SOCKS5 认证失败",
		At:    now,
	}); err != nil {
		t.Fatal(err)
	}
	ch := f.s.Store.Ent.Chain.Create().
		SetUserID(f.adminU.ID).
		SetEntryNodeID(f.nodeBF.ID).
		SetExitID(chainExit.ID).
		SetName("chain-fail").
		SetEnabled(true).
		SaveX(ctx)

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	pol, err := loadPolicy(adminU)
	if err != nil {
		t.Fatal(err)
	}
	nodeEntry := func(n *ent.Node, g *ent.Gate) Entry {
		port := 443
		if n.Port != nil && *n.Port > 0 {
			port = *n.Port
		}
		uri := "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@" + g.PublicHost + ":" + itoa(port) + "?security=tls#" + n.Name
		if n.Protocol == "hysteria2" {
			uri = "hysteria2://secret@" + g.PublicHost + ":" + itoa(port) + "?sni=hy2.example.test#" + n.Name
		}
		return Entry{
			NodeID:   n.ID,
			Ref:      "node:" + itoa(n.ID),
			Name:     n.Name,
			Protocol: n.Protocol,
			Type:     n.Protocol,
			Host:     g.PublicHost,
			URI:      uri,
		}
	}
	entries := []Entry{
		nodeEntry(f.nodeBX, f.gateB),
		{
			NodeID:  f.nodeBF.ID,
			ChainID: ch.ID,
			Ref:     "chain:" + itoa(ch.ID),
			Name:    "chain-fail",
			Type:    "vless",
			URI:     "vless://00000000-0000-0000-0000-000000000001@203.0.113.2:443?security=tls#chain-fail",
		},
	}
	p, err := f.s.planEntries(ctx, adminU, entries, false)
	if err != nil {
		t.Fatal(err)
	}
	planHealth := map[string]nodeHealth{}
	for i, e := range p.Entries {
		planHealth[e.Ref] = p.Ranked[i].Health
	}

	view := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	nodeBXRef := "node:" + itoa(f.nodeBX.ID)
	chainRef := "chain:" + itoa(ch.ID)

	// 1. 布局预览 /api/v1/proxy -> types[].nodes[]（proxy_routes.go）
	findTypeNode := func(nodeID int) map[string]any {
		t.Helper()
		for _, rawT := range view["types"].([]any) {
			tm := rawT.(map[string]any)
			for _, rawN := range tm["nodes"].([]any) {
				nm := rawN.(map[string]any)
				if id, ok := nm["id"].(float64); ok && int(id) == nodeID {
					return nm
				}
			}
		}
		t.Fatalf("node id %d not found in types[].nodes[]", nodeID)
		return nil
	}
	findLine := func(ref string) map[string]any {
		t.Helper()
		for _, rawL := range view["lines"].([]any) {
			lm := rawL.(map[string]any)
			if lm["ref"] == ref {
				return lm
			}
		}
		t.Fatalf("ref %s not found in lines[]", ref)
		return nil
	}

	// 非链式节点 nodeBX：三处均为 down 且原因一致（出口实测失败：DNS 解析超时）。
	wantNodeWhy := "出口实测失败：DNS 解析超时"
	if h := planHealth[nodeBXRef]; h.Status != "down" || h.Why != wantNodeWhy {
		t.Fatalf("planEntries health[%s] = %+v, want down/%q", nodeBXRef, h, wantNodeWhy)
	}
	typeNode := findTypeNode(f.nodeBX.ID)
	if typeNode["health"] != "down" || typeNode["why"] != wantNodeWhy {
		t.Fatalf("proxy_routes types node[%s] = health:%v why:%v, want down/%q", nodeBXRef, typeNode["health"], typeNode["why"], wantNodeWhy)
	}
	lineNode := findLine(nodeBXRef)
	if lineNode["health"] != "down" || lineNode["why"] != wantNodeWhy {
		t.Fatalf("proxy_groups line[%s] = health:%v why:%v, want down/%q", nodeBXRef, lineNode["health"], lineNode["why"], wantNodeWhy)
	}

	// 链式节点 chain：planEntries 与 proxy_groups line 一致（出口实测失败：SOCKS5 认证失败）。
	wantChainWhy := "出口实测失败：SOCKS5 认证失败"
	if h := planHealth[chainRef]; h.Status != "down" || h.Why != wantChainWhy {
		t.Fatalf("planEntries health[%s] = %+v, want down/%q", chainRef, h, wantChainWhy)
	}
	lineChain := findLine(chainRef)
	if lineChain["health"] != "down" || lineChain["why"] != wantChainWhy {
		t.Fatalf("proxy_groups line[%s] = health:%v why:%v, want down/%q", chainRef, lineChain["health"], lineChain["why"], wantChainWhy)
	}

	// 管理员策略保留不变时，普通用户仍经 redactHealthWhy 脱敏。
	_ = pol
	mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "exit-probe-member@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{f.nodeBX.ID},
	}, 200)
	member := login(t, f.s, "exit-probe-member@example.test", "MemberPass2026!")
	memberU := f.s.Store.Ent.User.Query().Where(user.EmailEQ("exit-probe-member@example.test")).OnlyX(ctx)
	seedSelectorConsoleCreds(t, f.s, memberU, []*ent.Node{f.nodeBX})
	mv := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	rawMV, _ := json.Marshal(mv)
	if strings.Contains(string(rawMV), "DNS 解析超时") {
		t.Fatalf("member /api/v1/proxy leaked exit probe detail: %s", rawMV)
	}
	for _, rawL := range mv["lines"].([]any) {
		lm := rawL.(map[string]any)
		if lm["ref"] == nodeBXRef && (lm["health"] != "down" || lm["why"] != "节点当前不可用") {
			t.Fatalf("member line[%s] = %+v, want down/节点当前不可用", nodeBXRef, lm)
		}
	}
}

func TestHealthSingleSourceEdgeCandidatesDemote(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	pool := f.s.Store.Ent.EdgePool.Create().SetName("edge-demote-pool").SaveX(ctx)
	cDown := f.s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("eddown01").SetAddr("104.16.10.1").SetLabel("down1").SetState(edgecandidate.StateActive).SaveX(ctx)
	cOK1 := f.s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("edok0001").SetAddr("104.16.10.2").SetLabel("ok1").SetState(edgecandidate.StateActive).SaveX(ctx)
	cOK2 := f.s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("edok0002").SetAddr("104.16.10.3").SetLabel("ok2").SetState(edgecandidate.StateActive).SaveX(ctx)

	// 让 nodeBX 与 nodeBF 启用 edge+direct 且非根路径，使直连与 CF 优选候选同时存在。
	setupEdgeNode := func(n *ent.Node) *ent.Node {
		updated := n.Update().
			SetEdgeMode("edge+direct").
			SetEdgePoolID(pool.ID).
			SetSettings(map[string]any{"tls_sni": "node.example.test", "cdn_host": "cdn.example.test", "ws_path": "/ws"}).
			SaveX(ctx)
		return updated
	}
	nodeBX := setupEdgeNode(f.nodeBX)
	nodeBF := setupEdgeNode(f.nodeBF)
	// 禁用无关节点，便于精确断言排序与保留。
	f.nodeA.Update().SetEnabled(false).ExecX(ctx)
	f.bad.Update().SetEnabled(false).ExecX(ctx)
	f.nodeCX.Update().SetEnabled(false).ExecX(ctx)
	f.nodeDF.Update().SetEnabled(false).ExecX(ctx)

	gb := f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	f.s.Store.Ent.Gate.UpdateOne(gb).SetAppliedRevision(gb.ConfigRevision).ExecX(ctx)

	putEdgeTest := func(n *ent.Node, c *ent.EdgeCandidate, r nodeTestResult) {
		base := f.binding(t, n)
		raw, err := json.Marshal(storedNodeTest{Result: r, Binding: edgeTestBinding(n, c, base)})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.s.Store.KV.Set(ctx, nodeEdgeTestKey(n.ID, c.Code), string(raw), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []*ent.Node{nodeBX, nodeBF} {
		putEdgeTest(n, cDown, failedTest(now, "CF 候选超时"))
		putEdgeTest(n, cOK1, passedTest(now, "passed"))
		putEdgeTest(n, cOK2, passedTest(now, "passed"))
	}

	makeEdgeEntry := func(n *ent.Node, c *ent.EdgeCandidate) Entry {
		return Entry{
			NodeID:            n.ID,
			Ref:               "node:" + itoa(n.ID) + ":edge:" + c.Code,
			EdgeCandidateCode: c.Code,
			Host:              c.Addr,
			Name:              n.Name + "-" + c.Label,
			Type:              "vless",
			URI:               "vless://00000000-0000-0000-0000-000000000001@" + c.Addr + ":443?security=tls#" + n.Name + "-" + c.Label,
		}
	}

	baseEntry := func(n *ent.Node, g *ent.Gate) Entry {
		port := 443
		if n.Port != nil && *n.Port > 0 {
			port = *n.Port
		}
		uri := "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@" + g.PublicHost + ":" + itoa(port) + "?security=tls#" + n.Name
		if n.Protocol == "hysteria2" {
			uri = "hysteria2://secret@" + g.PublicHost + ":" + itoa(port) + "?sni=hy2.example.test#" + n.Name
		}
		return Entry{
			NodeID:   n.ID,
			Ref:      "node:" + itoa(n.ID),
			Name:     n.Name,
			Protocol: n.Protocol,
			Type:     n.Protocol,
			Host:     g.PublicHost,
			URI:      uri,
		}
	}
	// 刻意把 down 候选放在 ok1 / ok2 前面，验证展开后稳定排序为 ok1 → ok2 → (unknown) → down。
	entries := []Entry{
		baseEntry(nodeBX, gb),
		makeEdgeEntry(nodeBX, cDown),
		makeEdgeEntry(nodeBX, cOK1),
		makeEdgeEntry(nodeBX, cOK2),
		baseEntry(nodeBF, gb),
		makeEdgeEntry(nodeBF, cDown),
		makeEdgeEntry(nodeBF, cOK1),
		makeEdgeEntry(nodeBF, cOK2),
	}
	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	p, err := f.s.planEntries(ctx, adminU, entries, false)
	if err != nil {
		t.Fatal(err)
	}

	var aiMembers []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiMembers = g.Members
		}
	}
	aiOK1 := "node:" + itoa(nodeBX.ID) + ":edge:" + cOK1.Code
	aiOK2 := "node:" + itoa(nodeBX.ID) + ":edge:" + cOK2.Code
	aiDown := "node:" + itoa(nodeBX.ID) + ":edge:" + cDown.Code
	if !slices.Contains(aiMembers, aiDown) {
		t.Fatalf("AI 专线 dropped down CF candidate %s: %v", aiDown, aiMembers)
	}
	iOK1, iOK2, iDown := slices.Index(aiMembers, aiOK1), slices.Index(aiMembers, aiOK2), slices.Index(aiMembers, aiDown)
	if iOK1 < 0 || iOK2 < 0 || !(iOK1 < iOK2 && iOK2 < iDown) {
		t.Fatalf("AI 专线 CF candidate order = %v, want ok1(%d) < ok2(%d) < down(%d)", aiMembers, iOK1, iOK2, iDown)
	}

	plan, items := f.s.subPlan(ctx, p)
	names := make([]string, len(items))
	for i, e := range p.Entries {
		names[i] = e.Name
	}
	groups, _ := plan.Layout(names, items)
	var autoRefs []string
	for _, g := range groups {
		if g.Name == subout.GroupAuto {
			autoRefs = g.MemberRefs
		}
	}
	autoOK1 := "node:" + itoa(nodeBF.ID) + ":edge:" + cOK1.Code
	autoOK2 := "node:" + itoa(nodeBF.ID) + ":edge:" + cOK2.Code
	autoDown := "node:" + itoa(nodeBF.ID) + ":edge:" + cDown.Code
	if !slices.Contains(autoRefs, autoDown) {
		t.Fatalf("自动选择 dropped down CF candidate %s: %v", autoDown, autoRefs)
	}
	aOK1, aOK2, aDown := slices.Index(autoRefs, autoOK1), slices.Index(autoRefs, autoOK2), slices.Index(autoRefs, autoDown)
	if aOK1 < 0 || aOK2 < 0 || !(aOK1 < aOK2 && aOK2 < aDown) {
		t.Fatalf("自动选择 CF candidate order = %v, want ok1(%d) < ok2(%d) < down(%d)", autoRefs, aOK1, aOK2, aDown)
	}
	// 确认 AI 专线组名仍存在（避免空选择器误过）。
	hasAI := slices.ContainsFunc(p.Policy.Groups, func(g contracts.ProxyGroup) bool {
		return g.Selector != nil && g.Name == contracts.ScenarioAIGroupName
	})
	if !hasAI {
		t.Fatalf("missing %s selector group in policy: %+v", contracts.ScenarioAIGroupName, p.Policy.Groups)
	}
}

func TestHealthSingleSourceReachNoCrossGateExecutor(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 只有一台远程 VPS，没有可用的其他 VPS / scout 代测。
	gateA := seedCrossGate(t, s, "vps-only", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
	aUDP1 := seedCrossNode(t, s, gateA, "a-hy2-1", "hysteria2", 443)
	aUDP2 := seedCrossNode(t, s, gateA, "a-hy2-2", "hysteria2", 8443)

	calls := setupSiteTimeoutReachEnv(t, s, []*ent.Gate{gateA}, []*ent.Node{aUDP1, aUDP2}, func(_ string) nodeprobe.Check {
		return nodeprobe.Check{Status: "failed", Why: "连接超时"}
	})
	s.checkReachabilitiesNow(ctx, []int{aUDP1.ID, aUDP2.ID}, 0)
	s.waitBG(5 * time.Second)

	if len(*calls) != 0 {
		t.Fatalf("expected 0 cross-gate calls without executor, got %v", *calls)
	}
	for _, n := range []*ent.Node{aUDP1, aUDP2} {
		r, ok := s.loadReach(ctx, n.ID)
		if !ok {
			t.Fatalf("node %s: expected reach result saved", n.Name)
		}
		if r.Status != "unknown" {
			t.Fatalf("node %s: status = %q, want unknown (why=%q)", n.Name, r.Status, r.Why)
		}
		if !strings.Contains(r.Why, "没有可代测") {
			t.Fatalf("node %s: why = %q, want contain 没有可代测", n.Name, r.Why)
		}
		if strings.Contains(r.Why, "将尝试由其他 VPS 代测") || strings.Contains(r.Why, "已代测") {
			t.Fatalf("node %s: misleading why = %q", n.Name, r.Why)
		}
		if got := redactHealthWhy(nodeHealth{Status: r.Status, Why: r.Why}); got != "连接状态待确认" {
			t.Fatalf("member redacted why = %q, want 连接状态待确认", got)
		}
	}
}

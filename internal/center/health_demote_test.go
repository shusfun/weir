package center

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func TestHealthDemoteNotRemoveAutoAndAISelector(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 在 gateB 新增一个 unknown 节点，连同 nodeBX(ok) 与 bad(down) 组成同组 3 档：
	// 创建顺序为 bad(down)、unk(unknown)、nodeBX(ok)，验证排序结果严格为 ok → unknown → down。
	unk := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("node-B-exitX-unk").
		SetKernel("sing-box").
		SetProtocol("hysteria2").
		SetExitID(f.exitX.ID).
		SetEnabled(true).
		SetPort(34010).
		SetNetwork("tcp").
		SetSecurity("tls").
		SetPreset("hysteria2").
		SetSettings(map[string]any{"tls_sni": "node.example.test"}).
		SaveX(ctx)
	// 新增 freedom 直连节点用于验证「自动选择」三档降权。
	autoOK := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("node-B-auto-ok").
		SetKernel("sing-box").
		SetProtocol("vless").
		SetExitID(f.exitF.ID).
		SetEnabled(true).
		SetPort(34011).
		SetNetwork("tcp").
		SetSecurity("tls").
		SetPreset("vless-tls").
		SetSettings(map[string]any{"tls_sni": "node.example.test"}).
		SaveX(ctx)
	autoUnk := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("node-B-auto-unk").
		SetKernel("sing-box").
		SetProtocol("vless").
		SetExitID(f.exitF.ID).
		SetEnabled(true).
		SetPort(34012).
		SetNetwork("tcp").
		SetSecurity("tls").
		SetPreset("vless-tls").
		SetSettings(map[string]any{"tls_sni": "node.example.test"}).
		SaveX(ctx)
	autoDown := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("node-B-auto-down").
		SetKernel("sing-box").
		SetProtocol("vless").
		SetExitID(f.exitF.ID).
		SetEnabled(true).
		SetPort(34013).
		SetNetwork("tcp").
		SetSecurity("tls").
		SetPreset("vless-tls").
		SetSettings(map[string]any{"tls_sni": "node.example.test"}).
		SaveX(ctx)
	seedSelectorConsoleCreds(t, f.s, f.adminU, []*ent.Node{unk, autoOK, autoUnk, autoDown})

	// 推进 gateB 就绪状态并标记监听端口。
	gb := f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	f.s.Store.Ent.Gate.UpdateOne(gb).
		SetAppliedRevision(gb.ConfigRevision).
		SetListeningPorts([]map[string]any{
			{"port": 34002, "proto": "tcp"},
			{"port": 34003, "proto": "udp"},
			{"port": 34009, "proto": "udp"},
			{"port": 34010, "proto": "udp"},
			{"port": 34011, "proto": "tcp"},
			{"port": 34012, "proto": "tcp"},
			{"port": 34013, "proto": "tcp"},
		}).
		ExecX(ctx)
	f.gateB = f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)

	f.putReach(t, f.nodeBX, "ok", f.binding(t, f.nodeBX), now)
	f.putTest(t, f.bad, failedTest(now, "TLS 握手失败"), f.binding(t, f.bad))
	// unk 不写观测 → unknown

	f.putReach(t, autoOK, "ok", f.binding(t, autoOK), now)
	f.putTest(t, autoDown, failedTest(now, "下载超时"), f.binding(t, autoDown))
	// autoUnk 不写观测 → unknown

	// 禁用其余无关节点，让自动选择与 AI 专线只含本次 3 档节点便于断言精确顺序。
	f.nodeA.Update().SetEnabled(false).ExecX(ctx)
	f.nodeBF.Update().SetEnabled(false).ExecX(ctx)
	f.nodeCX.Update().SetEnabled(false).ExecX(ctx)
	f.nodeDF.Update().SetEnabled(false).ExecX(ctx)

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	pol, err := loadPolicy(adminU)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.s.customPlanned(ctx, adminU, pol)
	if err != nil {
		t.Fatal(err)
	}

	okRef, unkRef, downRef := "node:"+itoa(f.nodeBX.ID), "node:"+itoa(unk.ID), "node:"+itoa(f.bad.ID)
	autoOKRef, autoUnkRef, autoDownRef := "node:"+itoa(autoOK.ID), "node:"+itoa(autoUnk.ID), "node:"+itoa(autoDown.ID)

	// 1. AI 专线选择器组：3 档全部保留，顺序严格为 ok → unknown → down。
	var aiMembers []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiMembers = g.Members
		}
	}
	wantAI := []string{okRef, unkRef, downRef}
	if !slices.Equal(aiMembers, wantAI) {
		t.Fatalf("AI selector members = %v, want %v", aiMembers, wantAI)
	}

	// 2. 自动选择池：down 节点 Auto == true，且 weirSubscription 中「自动选择」组成员顺序为 ok → unknown → down。
	autoByRef := map[string]bool{}
	for i, e := range p.Entries {
		autoByRef[e.Ref] = p.Ranked[i].Auto
	}
	for _, ref := range []string{autoOKRef, autoUnkRef, autoDownRef} {
		if !autoByRef[ref] {
			t.Fatalf("auto entry %s has Auto=false, want true", ref)
		}
	}

	plan, items := f.s.subPlan(ctx, p)
	names := make([]string, len(items))
	nameByRef := make(map[string]string, len(p.Entries))
	for i, e := range p.Entries {
		names[i] = e.Name
		nameByRef[e.Ref] = e.Name
	}
	groups, _ := plan.Layout(names, items)
	var autoGroupMembers []string
	for _, g := range groups {
		if g.Name == subout.GroupAuto {
			autoGroupMembers = g.Members
			break
		}
	}
	wantAuto := []string{nameByRef[autoOKRef], nameByRef[autoUnkRef], nameByRef[autoDownRef]}
	if !slices.Equal(autoGroupMembers, wantAuto) {
		t.Fatalf("auto group members = %v, want %v", autoGroupMembers, wantAuto)
	}

	// 3. 分组视图：down 成员仍在成员列表里并带异常提示；健康可用数不计它、总成员数计它。
	view := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	card := findGroupCard(t, view, contracts.ScenarioAIGroupName)
	if card["candidate_lines"] != float64(3) || card["eligible_lines"] != float64(2) || card["valid_members"] != float64(2) || card["excluded_count"] != float64(0) {
		t.Fatalf("admin ai card counts = %+v, want candidate=3 eligible=2 valid=2 excluded=0", card)
	}
	members := card["members"].([]any)
	if len(members) != 3 {
		t.Fatalf("admin ai members len = %d, want 3: %+v", len(members), members)
	}
	if members[0].(map[string]any)["ref"] != okRef || members[1].(map[string]any)["ref"] != unkRef || members[2].(map[string]any)["ref"] != downRef {
		t.Fatalf("admin ai member order = %+v, want [%s, %s, %s]", members, okRef, unkRef, downRef)
	}
	downCardMember := members[2].(map[string]any)
	if downCardMember["available"] != false || !strings.Contains(downCardMember["reason"].(string), "TLS 握手失败") {
		t.Fatalf("down member card = %+v, want available=false with reason", downCardMember)
	}

	// 4. 普通用户：分组视图原因脱敏，响应 JSON 全文不含 VPS 名称与 IP。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "demote-member@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{f.nodeBX.ID, unk.ID, f.bad.ID, autoOK.ID, autoUnk.ID, autoDown.ID},
	}, 200)
	member := login(t, f.s, "demote-member@example.test", "MemberPass2026!")
	memberU := f.s.Store.Ent.User.Query().Where(user.EmailEQ("demote-member@example.test")).OnlyX(ctx)
	mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "member-default"}, 200)
	seedSelectorConsoleCreds(t, f.s, memberU, []*ent.Node{f.nodeBX, unk, f.bad, autoOK, autoUnk, autoDown})
	adminPol, _ := loadPolicy(f.s.Store.Ent.User.GetX(ctx, f.adminU.ID))
	memberPol, _ := loadPolicy(memberU)
	for _, g := range adminPol.Groups {
		if g.Selector != nil {
			g.ID = 1
			memberPol.Groups = append(memberPol.Groups, g)
		}
	}
	pm, err := policyMap(memberPol)
	if err != nil {
		t.Fatal(err)
	}
	memberU.Update().SetProxyPolicy(pm).ExecX(ctx)
	gb = f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	f.s.Store.Ent.Gate.UpdateOne(gb).SetAppliedRevision(gb.ConfigRevision).ExecX(ctx)

	resp := member.do("GET", "/api/v1/proxy", nil, nil)
	if resp.Code != 200 {
		t.Fatalf("member GET /api/v1/proxy = %d %s", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	for _, secret := range []string{f.gateB.Name, f.gateB.PublicHost, f.gateC.Name, f.gateC.PublicHost, "TLS 握手失败", "下载超时"} {
		if strings.Contains(body, secret) {
			t.Fatalf("member /api/v1/proxy leaked %q: %s", secret, body)
		}
	}
	var mv map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &mv); err != nil {
		t.Fatal(err)
	}
	mc := findGroupCard(t, mv, contracts.ScenarioAIGroupName)
	for _, raw := range mc["members"].([]any) {
		mm := raw.(map[string]any)
		if mm["ref"] == downRef && (mm["available"] != false || mm["reason"] != "节点当前不可用") {
			t.Fatalf("member down item = %+v, want redacted 节点当前不可用", mm)
		}
	}
}

func TestHealthDemoteApplyFailureKeepsAndSortsLast(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// gateB 在线但配置应用失败（FailedRevision >= ConfigRevision），healthOf 合成 down；
	// gateC 正常在线且有 AI 节点 nodeCX。
	gc := f.s.Store.Ent.Gate.GetX(ctx, f.gateC.ID)
	f.s.Store.Ent.Gate.UpdateOne(gc).
		SetAppliedRevision(gc.ConfigRevision).
		SetKernelsRunning(map[string]string{"sing-box": "1.12.4", "xray": "26.3.27"}).
		SetListeningPorts([]map[string]any{{"port": 34004, "proto": "udp"}}).
		ExecX(ctx)
	f.gateC = f.s.Store.Ent.Gate.GetX(ctx, f.gateC.ID)
	f.putReach(t, f.nodeCX, "ok", f.binding(t, f.nodeCX), now)

	gb := f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	rev := max(gb.ConfigRevision, 1)
	f.s.Store.Ent.Gate.UpdateOne(gb).
		SetConfigRevision(rev).
		SetFailedRevision(rev).
		SetLastSeenAt(now).
		ExecX(ctx)

	if h := f.health(t, f.nodeBX); h.Status != "down" || !strings.Contains(h.Why, "配置应用失败") {
		t.Fatalf("apply-failed node health = %+v, want down with 配置应用失败", h)
	}

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	pol, err := loadPolicy(adminU)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.s.customPlanned(ctx, adminU, pol)
	if err != nil {
		t.Fatal(err)
	}

	var aiMembers []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiMembers = g.Members
		}
	}
	cRef, bRef, badRef := "node:"+itoa(f.nodeCX.ID), "node:"+itoa(f.nodeBX.ID), "node:"+itoa(f.bad.ID)
	// gateC(ok) 必须在最前，gateB(应用失败 synthetic down) 保留并排末尾。
	if len(aiMembers) != 3 || aiMembers[0] != cRef || !slices.Contains(aiMembers, bRef) || !slices.Contains(aiMembers, badRef) {
		t.Fatalf("ai members with gateB apply failure = %v, want [%s, %s/%s]", aiMembers, cRef, bRef, badRef)
	}

	// gateB 的直连节点也必须保留 Auto == true。
	for i, e := range p.Entries {
		if e.Ref == "node:"+itoa(f.nodeBF.ID) && !p.Ranked[i].Auto {
			t.Fatalf("apply-failed direct node %s has Auto=false, want true", e.Ref)
		}
	}
}

func TestHealthDemoteStructuralExclusionsUnchanged(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()

	// 1. 节点停用
	disabledNode := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).SetName("n-disabled").SetKernel("sing-box").
		SetProtocol("hysteria2").SetExitID(f.exitX.ID).SetEnabled(false).SetPort(34021).SaveX(ctx)
	// 2. 非 sing-box 节点
	xrayNode := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).SetName("n-xray").SetKernel("xray").
		SetProtocol("vless").SetExitID(f.exitX.ID).SetEnabled(true).SetPort(34022).SaveX(ctx)
	// 3. 中转角色节点
	relayNode := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).SetName("n-relay").SetRole(node.RoleRelay).SetKernel("sing-box").
		SetProtocol("hysteria2").SetExitID(f.exitX.ID).SetEnabled(true).SetPort(34023).SaveX(ctx)
	// 4. 已停用出口节点
	offExit := f.s.Store.Ent.Exit.Create().
		SetRemark("exit-off").SetTag("exit-off").SetKind(exit.KindSocks5).
		SetAddress("198.51.100.77").SetPort(1080).SetEnabled(false).SaveX(ctx)
	offExitNode := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).SetName("n-off-exit").SetKernel("sing-box").
		SetProtocol("hysteria2").SetExitID(offExit.ID).SetEnabled(true).SetPort(34024).SaveX(ctx)
	// 5. 已撤销 VPS 上的节点
	revokedGate := f.s.Store.Ent.Gate.Create().
		SetName("g-revoked").SetPublicKey("pk-revoked").SetStatus(gate.StatusRevoked).
		SetCenterURL("https://center.example.test").SetPublicHost("203.0.113.99").
		SetLastSeenAt(time.Now().UTC()).SetHost(map[string]any{}).SaveX(ctx)
	revokedNode := f.s.Store.Ent.Node.Create().
		SetGateID(revokedGate.ID).SetName("n-revoked").SetKernel("sing-box").
		SetProtocol("hysteria2").SetExitID(f.exitX.ID).SetEnabled(true).SetPort(34025).SaveX(ctx)

	seedSelectorConsoleCreds(t, f.s, f.adminU, []*ent.Node{disabledNode, xrayNode, relayNode, offExitNode, revokedNode})

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	pol, _ := loadPolicy(adminU)
	p, err := f.s.customPlanned(ctx, adminU, pol)
	if err != nil {
		t.Fatal(err)
	}
	var aiMembers []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiMembers = g.Members
		}
	}
	for _, excluded := range []*ent.Node{disabledNode, xrayNode, relayNode, offExitNode, revokedNode} {
		ref := "node:" + itoa(excluded.ID)
		if slices.Contains(aiMembers, ref) {
			t.Fatalf("structurally excluded node %s (%s) leaked into AI selector: %v", ref, excluded.Name, aiMembers)
		}
	}

	// 6. 未授权普通用户看不到管理员节点。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "unauth-member@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{},
	}, 200)
	unauthU := f.s.Store.Ent.User.Query().Where(user.EmailEQ("unauth-member@example.test")).OnlyX(ctx)
	up, err := f.s.customPlanned(ctx, unauthU, pol)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range up.Policy.Groups {
		if g.Selector != nil && len(g.Members) != 0 {
			t.Fatalf("unauthorized user got AI selector members: %v", g.Members)
		}
	}
}

func TestHealthDemotePoolAlertCountsHealthyOnly(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)

	// 禁用 nodeDF，只剩 gateB(nodeBF) 与 gateA(nodeA) 两个直连 freedom 节点。
	f.nodeDF.Update().SetEnabled(false).ExecX(ctx)
	// 把 nodeBF 实测标为 failed → down，不计入健康可用数，但仍计入资格成员数（candidate）。
	f.putTest(t, f.nodeBF, failedTest(now, "连接重置"), f.binding(t, f.nodeBF))
	// 确保 gateA 在线并作为唯一健康可用的直连节点。
	ga := f.s.Store.Ent.Gate.GetX(ctx, f.gateA.ID)
	f.s.Store.Ent.Gate.UpdateOne(ga).
		SetAppliedRevision(ga.ConfigRevision).
		SetLastSeenAt(now).
		ExecX(ctx)

	counts, err := f.s.poolGroupCounts(ctx, now, 2)
	if err != nil {
		t.Fatalf("poolGroupCounts: %v", err)
	}
	daily := findPoolCount(t, counts, "daily")
	if daily.CandidateGates != 2 || daily.EligibleGates != 1 || !daily.SinglePoint {
		t.Fatalf("daily pool count = %+v, want candidate_gates=2 eligible_gates=1 single_point=true", daily)
	}
	conds, err := f.s.poolAlertConditions(ctx, now)
	if err != nil {
		t.Fatalf("poolAlertConditions: %v", err)
	}
	hasWarn := slices.ContainsFunc(conds, func(c alertCondition) bool {
		return c.Kind == alertPoolSinglePoint && c.ObjectType == "system" && c.Severity == "warning"
	})
	if !hasWarn {
		t.Fatalf("expected pool.single_point warning when down node leaves 1 healthy gate, got %+v", conds)
	}
}

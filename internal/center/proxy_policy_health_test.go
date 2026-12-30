package center

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

// aiHealthFixture 在选择器控制台夹具上补一条与 nodeBX 同 VPS、同 AI 出口的坏节点，
// 并让 gateB 的两条节点都处于「就绪」，使健康判定真正走到观测合并。
type aiHealthFixture struct {
	scenarioFixture
	bad *ent.Node
}

func newAIHealthFixture(t *testing.T) aiHealthFixture {
	t.Helper()
	f, _ := setupSelectorConsoleFixture(t)
	ctx := t.Context()
	bad := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("node-B-exitX-bad").
		SetKernel("sing-box").
		SetProtocol("hysteria2").
		SetExitID(f.exitX.ID).
		SetEnabled(true).
		SetPort(34009).
		SetNetwork("tcp").
		SetSecurity("tls").
		SetPreset("hysteria2").
		SetSettings(map[string]any{"tls_sni": "node.example.test"}).
		SaveX(ctx)
	seedSelectorConsoleCreds(t, f.s, f.adminU, []*ent.Node{bad})
	g := f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	f.s.Store.Ent.Gate.UpdateOne(g).
		SetAppliedRevision(g.ConfigRevision).
		SetKernelsRunning(map[string]string{"sing-box": "1.12.4", "xray": "26.3.27"}).
		SetListeningPorts([]map[string]any{{"port": 34002, "proto": "tcp"}, {"port": 34003, "proto": "udp"}, {"port": 34009, "proto": "udp"}}).
		ExecX(ctx)
	f.gateB = f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	return aiHealthFixture{scenarioFixture: f, bad: bad}
}

func (f aiHealthFixture) binding(t *testing.T, n *ent.Node) string {
	t.Helper()
	n = f.s.Store.Ent.Node.GetX(t.Context(), n.ID)
	g := f.s.Store.Ent.Gate.GetX(t.Context(), n.GateID)
	b, err := f.s.probeFingerprint(t.Context(), n, g)
	if err != nil || b == "" {
		t.Fatalf("probe fingerprint for node %d: %q %v", n.ID, b, err)
	}
	return b
}

func (f aiHealthFixture) putReach(t *testing.T, n *ent.Node, status, binding string, at time.Time) {
	t.Helper()
	raw, err := json.Marshal(reachResult{Status: status, Why: "外部连接 " + status, At: at, Binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.Store.KV.Set(t.Context(), reachKey(n.ID), string(raw), time.Hour); err != nil {
		t.Fatal(err)
	}
}

func (f aiHealthFixture) putTest(t *testing.T, n *ent.Node, r nodeTestResult, binding string) {
	t.Helper()
	raw, err := json.Marshal(storedNodeTest{Result: r, Binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.Store.KV.Set(t.Context(), nodeTestKey(n.ID), string(raw), time.Hour); err != nil {
		t.Fatal(err)
	}
}

func (f aiHealthFixture) health(t *testing.T, n *ent.Node) nodeHealth {
	t.Helper()
	n = f.s.Store.Ent.Node.GetX(t.Context(), n.ID)
	return f.s.healthOf(t.Context(), n, f.s.Store.Ent.Gate.GetX(t.Context(), n.GateID))
}

func failedTest(at time.Time, why string) nodeTestResult {
	return nodeTestResult{Status: "failed", Why: why, At: at, External: "failed", Location: "center",
		TCP: nodeprobe.Check{Status: "failed", Why: why}, UDP: nodeprobe.Check{Status: "unknown"}}
}

func passedTest(at time.Time, external string) nodeTestResult {
	return nodeTestResult{Status: "passed", At: at, External: external, Location: "center",
		TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}
}

// 手动实测明确失败的节点必须被唯一资格口径剔除；后台检查与手动实测取较新的、配置指纹一致的结论。
func TestNodeHealthMergesManualTestWithReach(t *testing.T) {
	f := newAIHealthFixture(t)
	now := time.Now().UTC()
	badBinding, goodBinding := f.binding(t, f.bad), f.binding(t, f.nodeBX)

	if h := f.health(t, f.bad); h.Status != "unknown" || h.Why != "还没有外部连接结果" {
		t.Fatalf("no observation health = %+v, want unknown 还没有外部连接结果", h)
	}

	// 同一台 VPS：两条都是后台检查通过，坏节点随后手动实测失败。
	f.putReach(t, f.nodeBX, "ok", goodBinding, now.Add(-10*time.Minute))
	f.putReach(t, f.bad, "ok", badBinding, now.Add(-10*time.Minute))
	f.putTest(t, f.bad, failedTest(now.Add(-time.Minute), "TLS 握手失败"), badBinding)
	if h := f.health(t, f.bad); h.Status != "down" || !strings.Contains(h.Why, "TLS 握手失败") {
		t.Fatalf("newer failed manual test health = %+v, want down with test reason", h)
	}
	if h := f.health(t, f.nodeBX); h.Status != "ok" {
		t.Fatalf("good node on same VPS dragged down: %+v", h)
	}

	// 后台检查较新且通过：以较新结论为准。
	f.putReach(t, f.bad, "ok", badBinding, now)
	if h := f.health(t, f.bad); h.Status != "ok" {
		t.Fatalf("newer reach ok should win over older failed test: %+v", h)
	}

	// 较新的后台检查只是「未知」：不能覆盖已知失败。
	f.putReach(t, f.bad, "unknown", badBinding, now.Add(time.Minute))
	f.putTest(t, f.bad, failedTest(now.Add(-time.Minute), "TLS 握手失败"), badBinding)
	if h := f.health(t, f.bad); h.Status != "down" {
		t.Fatalf("ambiguous newer reach must not clear known failure: %+v", h)
	}

	// 配置指纹不一致的手动实测不计入。
	f.putReach(t, f.bad, "ok", badBinding, now.Add(-10*time.Minute))
	f.putTest(t, f.bad, failedTest(now, "旧配置失败"), "previous-binding")
	if h := f.health(t, f.bad); h.Status != "ok" {
		t.Fatalf("stale-binding test must be ignored: %+v", h)
	}
	// 没有配置指纹的历史记录同样不计入。
	f.putTest(t, f.bad, failedTest(now, "无指纹记录"), "")
	if h := f.health(t, f.bad); h.Status != "ok" {
		t.Fatalf("unbound test must be ignored: %+v", h)
	}

	// 只有手动实测、且通过了外部验证：可用；在本机实测通过（外部未知）不算外部结论。
	if err := f.s.Store.KV.Del(t.Context(), reachKey(f.bad.ID)); err != nil {
		t.Fatal(err)
	}
	f.putTest(t, f.bad, passedTest(now, "passed"), badBinding)
	if h := f.health(t, f.bad); h.Status != "ok" {
		t.Fatalf("externally passed manual test health = %+v, want ok", h)
	}
	f.putTest(t, f.bad, passedTest(now, "unknown"), badBinding)
	if h := f.health(t, f.bad); h.Status != "unknown" {
		t.Fatalf("own-VPS passed test must stay unknown: %+v", h)
	}
	// 运行中或待测记录不是结论。
	f.putTest(t, f.bad, nodeTestResult{Status: "running", At: now, External: "unknown"}, badBinding)
	if h := f.health(t, f.bad); h.Status != "unknown" {
		t.Fatalf("running test must not be a verdict: %+v", h)
	}
}

// 同 VPS 上一好一坏：AI 专线保留坏节点并降权排末尾，不剔除；
// 管理端如实区分「健康可用 / 总候选」，普通用户视图不泄露 VPS 名称、IP 与实测原文。
func TestAISelectorDropsOnlyFailedNodeAndReportsRealDenominator(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	badBinding, goodBinding := f.binding(t, f.bad), f.binding(t, f.nodeBX)
	f.putReach(t, f.nodeBX, "ok", goodBinding, now.Add(-10*time.Minute))
	f.putReach(t, f.bad, "ok", badBinding, now.Add(-10*time.Minute))
	leakWhy := "TLS 握手失败：dial " + f.gateB.PublicHost + ":34009"
	f.putTest(t, f.bad, failedTest(now.Add(-time.Minute), leakWhy), badBinding)

	badRef, goodRef, otherRef := "node:"+itoa(f.bad.ID), "node:"+itoa(f.nodeBX.ID), "node:"+itoa(f.nodeCX.ID)

	// 订阅计划：坏节点保留在 AI 专线并排在 ok 与 unknown 之后。
	pol, err := loadPolicy(f.s.Store.Ent.User.GetX(ctx, f.adminU.ID))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.s.customPlanned(ctx, f.s.Store.Ent.User.GetX(ctx, f.adminU.ID), pol)
	if err != nil {
		t.Fatal(err)
	}
	var aiMembers []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiMembers = g.Members
		}
	}
	if !slices.Equal(aiMembers, []string{goodRef, otherRef, badRef}) {
		t.Fatalf("subscription ai members = %v, want [%s %s %s]", aiMembers, goodRef, otherRef, badRef)
	}

	// 管理端：总候选 3、健康可用 2、硬剔除 0，坏节点在成员末尾带 available=false 与原因。
	view := mustJSON(t, f.admin, "GET", "/api/v1/proxy", nil, 200)
	card := findGroupCard(t, view, contracts.ScenarioAIGroupName)
	if card["candidate_lines"] != float64(3) || card["eligible_lines"] != float64(2) || card["excluded_count"] != float64(0) ||
		card["candidate_gates"] != float64(2) || card["eligible_gates"] != float64(2) || card["valid_members"] != float64(2) {
		t.Fatalf("admin ai card counts = %+v", card)
	}
	members := card["members"].([]any)
	state := map[string]bool{}
	reasons := map[string]string{}
	for _, raw := range members {
		m := raw.(map[string]any)
		state[m["ref"].(string)] = m["available"].(bool)
		reasons[m["ref"].(string)], _ = m["reason"].(string)
	}
	if len(members) != 3 || !state[goodRef] || !state[otherRef] || state[badRef] {
		t.Fatalf("admin ai members = %+v", members)
	}
	if members[0].(map[string]any)["ref"] != goodRef || members[2].(map[string]any)["ref"] != badRef {
		t.Fatalf("admin ai member order = %+v, want good ok node first and excluded candidate last", members)
	}
	if !strings.Contains(reasons[badRef], "TLS 握手失败") {
		t.Fatalf("admin excluded reason = %q, want manual test reason", reasons[badRef])
	}

	// 普通用户：只看到自己的线路，分母真实，且零泄露。
	mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "ai-health-member@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{f.nodeBX.ID, f.bad.ID},
	}, 200)
	member := login(t, f.s, "ai-health-member@example.test", "MemberPass2026!")
	memberU := f.s.Store.Ent.User.Query().Where(user.EmailEQ("ai-health-member@example.test")).OnlyX(ctx)
	mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "member-default"}, 200)
	seedSelectorConsoleCreds(t, f.s, memberU, []*ent.Node{f.nodeBX, f.bad})
	adminPol, err := loadPolicy(f.s.Store.Ent.User.GetX(ctx, f.adminU.ID))
	if err != nil {
		t.Fatal(err)
	}
	memberPol, err := loadPolicy(memberU)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range adminPol.Groups {
		if g.Selector != nil {
			g.ID = 1
			memberPol.Groups = append(memberPol.Groups, g)
		}
	}
	m, err := policyMap(memberPol)
	if err != nil {
		t.Fatal(err)
	}
	f.s.Store.Ent.User.UpdateOne(memberU).SetProxyPolicy(m).ExecX(ctx)
	// 新用户的凭据会推进 VPS 配置版本；夹具没有模拟 Gate，这里显式确认应用，使节点回到就绪。
	gb := f.s.Store.Ent.Gate.GetX(ctx, f.gateB.ID)
	f.s.Store.Ent.Gate.UpdateOne(gb).SetAppliedRevision(gb.ConfigRevision).ExecX(ctx)
	if h := f.health(t, f.bad); h.Status != "down" {
		t.Fatalf("bad node health after member setup = %+v, want down", h)
	}

	resp := member.do("GET", "/api/v1/proxy", nil, nil)
	if resp.Code != 200 {
		t.Fatalf("member GET /api/v1/proxy = %d %s", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	for _, secret := range []string{f.gateB.Name, f.gateB.PublicHost, f.gateC.Name, f.gateC.PublicHost, "TLS 握手失败", "gate_name"} {
		if strings.Contains(body, secret) {
			t.Fatalf("member /api/v1/proxy leaked %q: %s", secret, body)
		}
	}
	var memberView map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &memberView); err != nil {
		t.Fatal(err)
	}
	mc := findGroupCard(t, memberView, contracts.ScenarioAIGroupName)
	if mc["candidate_lines"] != float64(2) || mc["eligible_lines"] != float64(1) || mc["excluded_count"] != float64(0) || mc["valid_members"] != float64(1) {
		t.Fatalf("member ai card counts = %+v", mc)
	}
	for _, raw := range mc["members"].([]any) {
		mm := raw.(map[string]any)
		if mm["ref"] == badRef && (mm["available"] != false || mm["reason"] != "节点当前不可用") {
			t.Fatalf("member excluded candidate = %+v, want redacted 节点当前不可用", mm)
		}
	}
}

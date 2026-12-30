package center

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

type aiSelectorBenchFixture struct {
	scenarioFixture
	gateE        *ent.Gate
	nodeBHy2     *ent.Node
	nodeBTuic    *ent.Node
	nodeBVless   *ent.Node
	nodeBXray    *ent.Node
	nodeBExitF   *ent.Node
	nodeEHy2     *ent.Node
	nodeETuic    *ent.Node
	nodeEVless   *ent.Node
	nodeETrojan  *ent.Node
	nodeAHy2     *ent.Node
	entries      []Entry
	ranked       []rankedEntry
	gates        map[int]*ent.Gate
	nodeGateByID map[string]int
}

func newAISelectorBenchFixture(t *testing.T) aiSelectorBenchFixture {
	t.Helper()
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	gateE := f.s.Store.Ent.Gate.Create().
		SetName("fast-E").
		SetPublicKey("pk-fast-E").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.50").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)

	mkNode := func(g *ent.Gate, ex *ent.Exit, kernel, proto, name string, port int) *ent.Node {
		return f.s.Store.Ent.Node.Create().
			SetGateID(g.ID).
			SetName(name).
			SetKernel(kernel).
			SetProtocol(proto).
			SetPort(port).
			SetExitID(ex.ID).
			SetEnabled(true).
			SaveX(ctx)
	}

	// gateB: 创建顺序刻意打乱，验证排序不依赖 NodeID。
	nodeBVless := mkNode(f.gateB, f.exitX, "sing-box", "vless", "B-sb-vless", 32001)
	nodeBTuic := mkNode(f.gateB, f.exitX, "sing-box", "tuic", "B-sb-tuic", 32002)
	nodeBHy2 := mkNode(f.gateB, f.exitX, "sing-box", "hysteria2", "B-sb-hy2", 32003)
	nodeBXray := mkNode(f.gateB, f.exitX, "xray", "vless", "B-xray-vless", 32005)
	nodeBExitF := mkNode(f.gateB, f.exitF, "sing-box", "hysteria2", "B-sb-hy2-freedom", 32004)

	// gateE: 含两个其它协议（vless、trojan）验证同级按 NodeID 升序。
	nodeEVless := mkNode(gateE, f.exitX, "sing-box", "vless", "E-sb-vless", 32011)
	nodeETrojan := mkNode(gateE, f.exitX, "sing-box", "trojan", "E-sb-trojan", 32012)
	nodeETuic := mkNode(gateE, f.exitX, "sing-box", "tuic", "E-sb-tuic", 32013)
	nodeEHy2 := mkNode(gateE, f.exitX, "sing-box", "hysteria2", "E-sb-hy2", 32014)

	// gateA (中心同机): 即使带宽和 RTT 都好，也必须被资格检查拒绝。
	nodeAHy2 := mkNode(f.gateA, f.exitX, "sing-box", "hysteria2", "A-sb-hy2", 32021)

	bw := 400.0
	rttA, rttB, rttE := 10.0, 18.0, 22.0
	benches := map[int]*contracts.GateBenchmark{
		f.gateA.ID: {
			OK: true, GateID: f.gateA.ID, MeasuredAt: now, DownloadMbps: &bw,
			ExitRTTs: []contracts.ExitRTT{{ExitID: f.exitX.ID, Label: "X", RTTMS: &rttA}},
		},
		f.gateB.ID: {
			OK: true, GateID: f.gateB.ID, MeasuredAt: now, DownloadMbps: &bw,
			ExitRTTs: []contracts.ExitRTT{{ExitID: f.exitX.ID, Label: "X", RTTMS: &rttB}},
		},
		gateE.ID: {
			OK: true, GateID: gateE.ID, MeasuredAt: now, DownloadMbps: &bw,
			ExitRTTs: []contracts.ExitRTT{{ExitID: f.exitX.ID, Label: "X", RTTMS: &rttE}},
		},
	}
	installScenarioHooks(t, f.s, benches, nil, map[int]contracts.PeakCompare{}, nil)

	entryFor := func(n *ent.Node, g *ent.Gate) Entry {
		port := 443
		if n.Port != nil {
			port = *n.Port
		}
		var uri string
		switch n.Protocol {
		case "hysteria2":
			uri = fmt.Sprintf("hysteria2://secret@%s:%d?sni=hy2.example.test#%s", g.PublicHost, port, n.Name)
		case "tuic":
			uri = fmt.Sprintf("tuic://03618a13-809f-4cbe-9a75-521f2e0b32a9:secret@%s:%d?sni=tuic.example.test#%s", g.PublicHost, port, n.Name)
		case "trojan":
			uri = fmt.Sprintf("trojan://secret@%s:%d?security=tls&sni=trojan.example.test#%s", g.PublicHost, port, n.Name)
		default:
			uri = fmt.Sprintf("vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@%s:%d?security=tls&sni=vless.example.test#%s", g.PublicHost, port, n.Name)
		}
		return Entry{
			Ref:      "node:" + itoa(n.ID),
			Name:     n.Name,
			NodeID:   n.ID,
			Protocol: n.Protocol,
			Type:     n.Protocol,
			Host:     g.PublicHost,
			Port:     port,
			URI:      uri,
		}
	}

	nodes := []*ent.Node{
		nodeBXray, // xray vless -> exitX
		nodeBVless, nodeBTuic, nodeBHy2, nodeBExitF,
		nodeEVless, nodeETrojan, nodeETuic, nodeEHy2,
		nodeAHy2,
	}
	gateByID := map[int]*ent.Gate{
		f.gateA.ID: f.gateA,
		f.gateB.ID: f.gateB,
		gateE.ID:   gateE,
	}
	nodeGateByID := make(map[string]int, len(nodes))
	entries := make([]Entry, 0, len(nodes)+2)
	ranked := make([]rankedEntry, 0, len(nodes)+2)
	for _, n := range nodes {
		e := entryFor(n, gateByID[n.GateID])
		entries = append(entries, e)
		ranked = append(ranked, rankedEntry{Health: nodeHealth{Status: "ok"}})
		nodeGateByID[e.Ref] = n.GateID
	}
	// 附加链式线路与 CF 优选候选线路，均不得被选择器组直接收录。
	chained := entryFor(nodeBHy2, f.gateB)
	chained.Ref = "chain:99"
	chained.ChainID = 99
	chained.Chained = true
	edge := entryFor(nodeEHy2, gateE)
	edge.Ref = "node:" + itoa(nodeEHy2.ID) + ":edge:cf1"
	edge.EdgeCandidateCode = "cf1"
	entries = append(entries, chained, edge)
	ranked = append(ranked, rankedEntry{Health: nodeHealth{Status: "ok"}}, rankedEntry{Health: nodeHealth{Status: "ok"}})

	return aiSelectorBenchFixture{
		scenarioFixture: f,
		gateE:           gateE,
		nodeBHy2:        nodeBHy2,
		nodeBTuic:       nodeBTuic,
		nodeBVless:      nodeBVless,
		nodeBXray:       nodeBXray,
		nodeBExitF:      nodeBExitF,
		nodeEHy2:        nodeEHy2,
		nodeETuic:       nodeETuic,
		nodeEVless:      nodeEVless,
		nodeETrojan:     nodeETrojan,
		nodeAHy2:        nodeAHy2,
		entries:         entries,
		ranked:          ranked,
		gates:           gateByID,
		nodeGateByID:    nodeGateByID,
	}
}

func TestAISelectorGroupFilteringAndOrdering(t *testing.T) {
	f := newAISelectorBenchFixture(t)
	ctx := t.Context()

	staticMembers := []string{"node:" + itoa(f.nodeBF.ID)}
	pol := contracts.ProxyPolicy{
		Version: 3,
		Groups: []contracts.ProxyGroup{
			{
				ID:       1,
				Name:     contracts.ScenarioAIGroupName,
				Kind:     "fallback",
				Members:  []string{},
				Selector: &contracts.ProxyGroupSelector{ExitIDs: []int{f.exitX.ID}},
			},
			{
				ID:      2,
				Name:    "静态组",
				Kind:    "select",
				Members: staticMembers,
			},
		},
	}
	snapshot := contracts.ProxyPolicy{
		Version: pol.Version,
		Groups: []contracts.ProxyGroup{
			{
				ID:       pol.Groups[0].ID,
				Name:     pol.Groups[0].Name,
				Kind:     pol.Groups[0].Kind,
				Members:  []string{},
				Selector: &contracts.ProxyGroupSelector{ExitIDs: []int{f.exitX.ID}},
			},
			{
				ID:      pol.Groups[1].ID,
				Name:    pol.Groups[1].Name,
				Kind:    pol.Groups[1].Kind,
				Members: slices.Clone(pol.Groups[1].Members),
			},
		},
	}

	u := &ent.User{ID: 1}
	got, err := f.s.expandSelectorGroups(ctx, u, pol, f.entries, f.ranked, f.gates)
	if err != nil {
		t.Fatalf("expandSelectorGroups error: %v", err)
	}

	// 入参 policy 不得被修改。
	if !reflect.DeepEqual(pol, snapshot) {
		t.Fatalf("input policy was mutated:\ngot:  %+v\nwant: %+v", pol, snapshot)
	}

	// 正常 VPS 按 AI 落地延迟升序（gateB=18ms < gateE=22ms），第 2 档 gateA（中心同机，10ms）排在最后。
	want := []string{
		"node:" + itoa(f.nodeBHy2.ID), "node:" + itoa(f.nodeBTuic.ID), "node:" + itoa(f.nodeBVless.ID),
		"node:" + itoa(f.nodeEHy2.ID), "node:" + itoa(f.nodeETuic.ID), "node:" + itoa(f.nodeEVless.ID), "node:" + itoa(f.nodeETrojan.ID),
		"node:" + itoa(f.nodeAHy2.ID),
	}

	if !slices.Equal(got.Groups[0].Members, want) {
		t.Fatalf("expanded members = %v\nwant:             %v", got.Groups[0].Members, want)
	}
	// 静态组不受影响。
	if !slices.Equal(got.Groups[1].Members, staticMembers) {
		t.Fatalf("static group members = %v, want %v", got.Groups[1].Members, staticMembers)
	}
	// 不得包含 xray、不同出口、链式或 CF 候选。
	forbidden := []string{
		"node:" + itoa(f.nodeBXray.ID),
		"node:" + itoa(f.nodeBExitF.ID),
		"chain:99",
		"node:" + itoa(f.nodeEHy2.ID) + ":edge:cf1",
	}
	for _, ref := range forbidden {
		if slices.Contains(got.Groups[0].Members, ref) {
			t.Fatalf("forbidden ref %q appeared in selector members: %v", ref, got.Groups[0].Members)
		}
	}
}

func TestAISelectorGroupShardingAndDeterminism(t *testing.T) {
	f := newAISelectorBenchFixture(t)
	ctx := t.Context()

	pol := contracts.ProxyPolicy{
		Version: 3,
		Groups: []contracts.ProxyGroup{
			{
				ID:       1,
				Name:     contracts.ScenarioAIGroupName,
				Kind:     "fallback",
				Members:  []string{},
				Selector: &contracts.ProxyGroupSelector{ExitIDs: []int{f.exitX.ID}},
			},
		},
	}

	firstGateCounts := map[int]int{}
	for uid := 1; uid <= 10; uid++ {
		u := &ent.User{ID: uid}
		var firstMembers []string
		for run := 0; run < 5; run++ {
			got, err := f.s.expandSelectorGroups(ctx, u, pol, f.entries, f.ranked, f.gates)
			if err != nil {
				t.Fatalf("uid=%d run=%d error: %v", uid, run, err)
			}
			members := got.Groups[0].Members
			if len(members) == 0 {
				t.Fatalf("uid=%d run=%d expanded members empty", uid, run)
			}
			if run == 0 {
				firstMembers = slices.Clone(members)
			} else if !slices.Equal(members, firstMembers) {
				t.Fatalf("uid=%d run=%d nondeterministic: %v vs %v", uid, run, members, firstMembers)
			}
		}
		firstGate := f.nodeGateByID[firstMembers[0]]
		if firstGate != f.gateB.ID {
			t.Fatalf("uid=%d first gate = %d, want lowest-RTT normal gateB=%d", uid, firstGate, f.gateB.ID)
		}
		firstGateCounts[firstGate]++
	}
	if firstGateCounts[f.gateB.ID] != 10 {
		t.Fatalf("first gate counts = %+v, want all 10 on normal lowest-RTT gateB", firstGateCounts)
	}
}

func TestAISelectorGroupHealthDownAndEmpty(t *testing.T) {
	f := newAISelectorBenchFixture(t)
	ctx := t.Context()

	pol := contracts.ProxyPolicy{
		Version: 3,
		Groups: []contracts.ProxyGroup{
			{
				ID:       1,
				Name:     contracts.ScenarioAIGroupName,
				Kind:     "fallback",
				Members:  []string{},
				Selector: &contracts.ProxyGroupSelector{ExitIDs: []int{f.exitX.ID}},
			},
		},
		Custom: contracts.CustomRules{
			Version: 2,
			Entries: []contracts.CustomEntry{
				{ID: "r1", Kind: "domain_suffix", Value: "openai.com", Target: "group:1", Enabled: true},
			},
		},
	}

	// 1. gateB 全部节点 down → 正常 gateE 在前，第 2 档 gateA（中心同机）其次，down 的 gateB 保留并排末尾（不剔除）。
	rankedBDown := slices.Clone(f.ranked)
	for i, e := range f.entries {
		if f.nodeGateByID[e.Ref] == f.gateB.ID {
			rankedBDown[i].Health.Status = "down"
		}
	}
	gotBDown, err := f.s.expandSelectorGroups(ctx, &ent.User{ID: 1}, pol, f.entries, rankedBDown, f.gates)
	if err != nil {
		t.Fatalf("expandSelectorGroups (gateB down) error: %v", err)
	}
	wantEAB := []string{
		"node:" + itoa(f.nodeEHy2.ID),
		"node:" + itoa(f.nodeETuic.ID),
		"node:" + itoa(f.nodeEVless.ID),
		"node:" + itoa(f.nodeETrojan.ID),
		"node:" + itoa(f.nodeAHy2.ID),
		"node:" + itoa(f.nodeBHy2.ID),
		"node:" + itoa(f.nodeBTuic.ID),
		"node:" + itoa(f.nodeBVless.ID),
	}
	if !slices.Equal(gotBDown.Groups[0].Members, wantEAB) {
		t.Fatalf("gateB down members = %v, want %v", gotBDown.Groups[0].Members, wantEAB)
	}

	// 2. 全部节点探测 down → 仍保留全部结构合格成员（不因探测失败清空）。
	rankedAllDown := slices.Clone(f.ranked)
	for i := range rankedAllDown {
		rankedAllDown[i].Health.Status = "down"
	}
	gotAllDown, err := f.s.expandSelectorGroups(ctx, &ent.User{ID: 1}, pol, f.entries, rankedAllDown, f.gates)
	if err != nil {
		t.Fatalf("expandSelectorGroups (all down) error: %v", err)
	}
	wantAll := []string{
		"node:" + itoa(f.nodeBHy2.ID),
		"node:" + itoa(f.nodeBTuic.ID),
		"node:" + itoa(f.nodeBVless.ID),
		"node:" + itoa(f.nodeEHy2.ID),
		"node:" + itoa(f.nodeETuic.ID),
		"node:" + itoa(f.nodeEVless.ID),
		"node:" + itoa(f.nodeETrojan.ID),
		"node:" + itoa(f.nodeAHy2.ID),
	}
	if !slices.Equal(gotAllDown.Groups[0].Members, wantAll) {
		t.Fatalf("all down members = %v, want %v", gotAllDown.Groups[0].Members, wantAll)
	}

	// 3. 结构上无任何候选节点时 Members 置空切片，subPlan 标出空选择器告警；RenderPlan 省略该组并把规则改 REJECT。
	gotEmpty, err := f.s.expandSelectorGroups(ctx, &ent.User{ID: 1}, pol, nil, nil, f.gates)
	if err != nil {
		t.Fatalf("expandSelectorGroups (no candidates) error: %v", err)
	}
	if gotEmpty.Groups[0].Members == nil || len(gotEmpty.Groups[0].Members) != 0 {
		t.Fatalf("no candidates members = %#v, want empty non-nil slice", gotEmpty.Groups[0].Members)
	}

	// 4. subPlan 不查库且在 ExcludedNodes 标出空选择器告警；RenderPlan 省略该组并把规则改 REJECT。
	plan, items := f.s.subPlan(ctx, planned{
		Policy:  gotEmpty,
		Source:  f.entries,
		Entries: f.entries,
		Ranked:  rankedAllDown,
	})
	hasEmptyNotice := false
	for _, ex := range plan.ExcludedNodes {
		if ex.Ref == "group:1" && ex.Reason == "AI 专线暂无合格入口" {
			hasEmptyNotice = true
			break
		}
	}
	if !hasEmptyNotice {
		t.Fatalf("subPlan ExcludedNodes missing AI selector empty notice: %+v", plan.ExcludedNodes)
	}
	body, _, report, err := subout.RenderPlanDetailed(items, "clash", plan)
	if err != nil {
		t.Fatalf("RenderPlanDetailed(clash) error: %v", err)
	}
	if len(report.AffectedRules) == 0 {
		t.Fatalf("expected custom rule targeting empty selector group to be rejected, report=%+v", report)
	}
	if !containsAll(string(body), "openai.com", "REJECT") {
		t.Fatalf("expected openai.com rule to become REJECT in clash output:\n%s", string(body))
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !slices.ContainsFunc([]string{s}, func(v string) bool {
			return len(v) >= len(sub) && indexOf(v, sub) >= 0
		}) {
			return false
		}
	}
	return true
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

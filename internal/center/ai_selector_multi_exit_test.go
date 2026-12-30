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
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAISelectorMultiExitExpansionAndFailover(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 再建第二个 AI 出口与第二台合格入口 VPS。
	exit2 := f.s.Store.Ent.Exit.Create().
		SetRemark("ai-exit-2").
		SetTag("ai-exit-2").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.88").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	gateE := f.s.Store.Ent.Gate.Create().
		SetName("multi-E").
		SetPublicKey("pk-multi-E").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.88").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)

	nB1 := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).SetName("B-X1-hy2").SetKernel("sing-box").
		SetProtocol("hysteria2").SetPort(34001).SetExitID(f.exitX.ID).SetEnabled(true).SaveX(ctx)
	nE1 := f.s.Store.Ent.Node.Create().
		SetGateID(gateE.ID).SetName("E-X1-vless").SetKernel("sing-box").
		SetProtocol("vless").SetPort(34002).SetExitID(f.exitX.ID).SetEnabled(true).SaveX(ctx)
	nB2 := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).SetName("B-X2-hy2").SetKernel("sing-box").
		SetProtocol("hysteria2").SetPort(34003).SetExitID(exit2.ID).SetEnabled(true).SaveX(ctx)
	nE2 := f.s.Store.Ent.Node.Create().
		SetGateID(gateE.ID).SetName("E-X2-vless").SetKernel("sing-box").
		SetProtocol("vless").SetPort(34004).SetExitID(exit2.ID).SetEnabled(true).SaveX(ctx)

	bw := 400.0
	rttB, rttE := 18.0, 22.0
	benches := map[int]*contracts.GateBenchmark{
		f.gateB.ID: {
			OK: true, GateID: f.gateB.ID, MeasuredAt: now, DownloadMbps: &bw,
			ExitRTTs: []contracts.ExitRTT{
				{ExitID: f.exitX.ID, Label: "X1", RTTMS: &rttB},
				{ExitID: exit2.ID, Label: "X2", RTTMS: &rttB},
			},
		},
		gateE.ID: {
			OK: true, GateID: gateE.ID, MeasuredAt: now, DownloadMbps: &bw,
			ExitRTTs: []contracts.ExitRTT{
				{ExitID: f.exitX.ID, Label: "X1", RTTMS: &rttE},
				{ExitID: exit2.ID, Label: "X2", RTTMS: &rttE},
			},
		},
	}
	installScenarioHooks(t, f.s, benches, nil, map[int]contracts.PeakCompare{}, nil)

	allNodes := []*ent.Node{nB1, nE1, nB2, nE2}
	entries := []Entry{
		selectorEntryFor(nB1, f.gateB),
		selectorEntryFor(nE1, gateE),
		selectorEntryFor(nB2, f.gateB),
		selectorEntryFor(nE2, gateE),
	}
	ranked := make([]rankedEntry, len(entries))
	for i := range ranked {
		ranked[i].Health.Status = "ok"
	}
	gateMap := map[int]*ent.Gate{f.gateB.ID: f.gateB, gateE.ID: gateE}

	// 按升序排列两个出口 ID，故意以倒序传入选择器验证展开也会排序轮转。
	sortedExits := []int{f.exitX.ID, exit2.ID}
	slices.Sort(sortedExits)
	firstExit, secondExit := sortedExits[0], sortedExits[1]
	exitMembers := map[int][]string{}
	for _, n := range allNodes {
		exitMembers[n.ExitID] = append(exitMembers[n.ExitID], "node:"+itoa(n.ID))
	}
	// gateB (18ms) < gateE (22ms)，所以每个出口内部顺序为 B 在前、E 在后。
	refOf := func(eid int) []string {
		if eid == f.exitX.ID {
			return []string{"node:" + itoa(nB1.ID), "node:" + itoa(nE1.ID)}
		}
		return []string{"node:" + itoa(nB2.ID), "node:" + itoa(nE2.ID)}
	}

	pol := contracts.ProxyPolicy{
		Version: 3,
		Groups: []contracts.ProxyGroup{
			{
				ID:              1,
				Name:            contracts.ScenarioAIGroupName,
				Kind:            "fallback",
				Members:         []string{},
				Selector:        &contracts.ProxyGroupSelector{ExitIDs: []int{secondExit, firstExit}},
				IntervalSeconds: contracts.DefaultGroupIntervalSeconds,
				ToleranceMS:     50,
			},
		},
	}

	// uid=1 主用 firstExit，uid=2 主用 secondExit；主用出口全部入口排在前面，其余出口紧随其后。
	wantU1 := append(slices.Clone(refOf(firstExit)), refOf(secondExit)...)
	wantU2 := append(slices.Clone(refOf(secondExit)), refOf(firstExit)...)
	for run := 0; run < 5; run++ {
		got1, err := f.s.expandSelectorGroups(ctx, &ent.User{ID: 1}, pol, entries, ranked, gateMap)
		if err != nil {
			t.Fatalf("uid=1 run=%d expandSelectorGroups: %v", run, err)
		}
		if !slices.Equal(got1.Groups[0].Members, wantU1) {
			t.Fatalf("uid=1 run=%d members=%v, want %v", run, got1.Groups[0].Members, wantU1)
		}
		got2, err := f.s.expandSelectorGroups(ctx, &ent.User{ID: 2}, pol, entries, ranked, gateMap)
		if err != nil {
			t.Fatalf("uid=2 run=%d expandSelectorGroups: %v", run, err)
		}
		if !slices.Equal(got2.Groups[0].Members, wantU2) {
			t.Fatalf("uid=2 run=%d members=%v, want %v", run, got2.Groups[0].Members, wantU2)
		}
	}

	// uid=1 主用出口（firstExit）的全部节点探测 down 时，secondExit 的 ok 节点排到最前，firstExit 的 down 节点保留并排末尾。
	rankedPrimaryDown := slices.Clone(ranked)
	for i, n := range allNodes {
		if n.ExitID == firstExit {
			rankedPrimaryDown[i].Health.Status = "down"
		}
	}
	gotFailover, err := f.s.expandSelectorGroups(ctx, &ent.User{ID: 1}, pol, entries, rankedPrimaryDown, gateMap)
	if err != nil {
		t.Fatalf("failover expandSelectorGroups: %v", err)
	}
	wantFailover := append(slices.Clone(refOf(secondExit)), refOf(firstExit)...)
	if !slices.Equal(gotFailover.Groups[0].Members, wantFailover) {
		t.Fatalf("failover members=%v, want %v", gotFailover.Groups[0].Members, wantFailover)
	}
}

func TestAISelectorMultiExitHTTPValidationPermissionsAndAlerts(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()

	exA := s.Store.Ent.Exit.Create().
		SetRemark("multi-exit-A").SetTag("multi-exit-A").SetKind(exit.KindSocks5).
		SetAddress("198.51.100.41").SetPort(1080).SetEnabled(true).SaveX(ctx)
	exB := s.Store.Ent.Exit.Create().
		SetRemark("multi-exit-B").SetTag("multi-exit-B").SetKind(exit.KindSocks5).
		SetAddress("198.51.100.42").SetPort(1080).SetEnabled(true).SaveX(ctx)
	exDisabled := s.Store.Ent.Exit.Create().
		SetRemark("multi-exit-off").SetTag("multi-exit-off").SetKind(exit.KindSocks5).
		SetAddress("198.51.100.43").SetPort(1080).SetEnabled(false).SaveX(ctx)

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    g.id,
		"preset":     "ss2022",
		"skip_probe": true,
	}, 200)
	n1ID := int(n1["id"].(float64))

	adminU := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	rev := mustLoadPolicy(t, adminU).Revision

	sortedPair := []int{exA.ID, exB.ID}
	slices.Sort(sortedPair)
	lowID, highID := sortedPair[0], sortedPair[1]

	// 负向校验矩阵。
	badCases := []struct {
		name   string
		body   map[string]any
		status int
		code   string
	}{
		{"empty_exit_ids", map[string]any{"revision": rev, "name": "空出口", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{}}}, 400, "invalid_group_selector"},
		{"dup_exit_ids", map[string]any{"revision": rev, "name": "重复出口", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{exA.ID, exA.ID}}}, 400, "invalid_group_selector"},
		{"zero_exit_id", map[string]any{"revision": rev, "name": "零出口", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{0}}}, 400, "invalid_group_selector"},
		{"negative_exit_id", map[string]any{"revision": rev, "name": "负出口", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{-1}}}, 400, "invalid_group_selector"},
		{"non_fallback_kind", map[string]any{"revision": rev, "name": "非主备", "kind": "url-test", "selector": map[string]any{"exit_ids": []int{exA.ID}}}, 400, "invalid_group_selector"},
		{"with_static_members", map[string]any{"revision": rev, "name": "混用成员", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{exA.ID}}, "members": []string{"node:" + itoa(n1ID)}}, 422, "invalid_group_members"},
		{"missing_exit", map[string]any{"revision": rev, "name": "不存在出口", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{exA.ID, 999999}}}, 422, "invalid_group_selector"},
		{"disabled_exit", map[string]any{"revision": rev, "name": "停用出口", "kind": "fallback", "selector": map[string]any{"exit_ids": []int{exA.ID, exDisabled.ID}}}, 422, "invalid_group_selector"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", tc.body, tc.status)
			errObj, _ := resp["error"].(map[string]any)
			if got, _ := errObj["code"].(string); got != tc.code {
				t.Fatalf("case %s error code = %q, want %q (body=%v)", tc.name, got, tc.code, resp)
			}
		})
	}

	// 合法乱序 [high, low] 保存后按升序 [low, high] 落库。
	created := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{highID, lowID}},
	}, 200)
	gid := int(created["id"].(float64))
	pol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID))
	if len(pol.Groups) != 1 || pol.Groups[0].Selector == nil || !slices.Equal(pol.Groups[0].Selector.ExitIDs, sortedPair) {
		t.Fatalf("saved selector = %+v, want sorted %v", pol.Groups, sortedPair)
	}

	// PUT 移除一个出口变成单出口。
	mustJSON(t, admin, "PUT", "/api/v1/proxy/groups/"+itoa(gid), map[string]any{
		"revision": pol.Revision,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{lowID}},
	}, 200)
	pol = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID))
	if !slices.Equal(pol.Groups[0].Selector.ExitIDs, []int{lowID}) {
		t.Fatalf("after shrink selector = %+v, want [%d]", pol.Groups[0].Selector, lowID)
	}

	// PUT 再加回第二个出口（乱序传参依然升序落库）。
	mustJSON(t, admin, "PUT", "/api/v1/proxy/groups/"+itoa(gid), map[string]any{
		"revision": pol.Revision,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{highID, lowID}},
	}, 200)
	pol = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID))
	if !slices.Equal(pol.Groups[0].Selector.ExitIDs, sortedPair) {
		t.Fatalf("after expand selector = %+v, want %v", pol.Groups[0].Selector, sortedPair)
	}

	// 池告警 selectorExitIDs 收集多出口（升序去重）。
	collected, err := s.selectorExitIDs(ctx)
	if err != nil {
		t.Fatalf("selectorExitIDs: %v", err)
	}
	if !slices.Equal(collected, sortedPair) {
		t.Fatalf("selectorExitIDs = %v, want %v", collected, sortedPair)
	}

	// 权限与脱敏：普通用户禁止 POST 新建选择器组或 PUT 修改 selector.exit_ids，且 GET /api/v1/proxy 不含 VPS 名或公网 IP。
	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "sel-perm@example.test", "password": "SelPermPass2026!", "all_nodes": true,
	}, 200)
	memberID := int(uResp["id"].(float64))
	member := login(t, s, "sel-perm@example.test", "SelPermPass2026!")
	gateEnt := s.Store.Ent.Gate.GetX(ctx, int(g.id))
	if _, err := s.refreshGroupInheritance(ctx, memberID); err != nil {
		t.Fatalf("refreshGroupInheritance(member): %v", err)
	}
	memberPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, memberID))
	if len(memberPol.Groups) != 1 || memberPol.Groups[0].Selector == nil {
		t.Fatalf("member did not inherit selector group: %+v", memberPol.Groups)
	}
	memberSelGID := memberPol.Groups[0].ID

	// 普通用户 POST 新建选择器组（含不存在出口 ID）必须返回 403，不泄露出口存在性。
	mustJSON(t, member, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": memberPol.Revision,
		"name":     "越权选择器",
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{999999}},
	}, 403)
	// 普通用户 PUT 修改 selector.exit_ids 必须返回 403。
	mustJSON(t, member, "PUT", "/api/v1/proxy/groups/"+itoa(memberSelGID), map[string]any{
		"revision": memberPol.Revision,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{lowID}},
	}, 403)

	// 普通用户 GET /api/v1/proxy 响应不含 VPS 名称或公网 IP。
	view := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	rawView, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal proxy view: %v", err)
	}
	viewText := string(rawView)
	for _, secret := range []string{gateEnt.Name, gateEnt.PublicHost, exA.Address, exB.Address} {
		if secret != "" && strings.Contains(viewText, secret) {
			t.Fatalf("member GET /api/v1/proxy leaked %q: %s", secret, viewText)
		}
	}
}

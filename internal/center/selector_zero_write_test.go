package center

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func selectorEntryFor(n *ent.Node, g *ent.Gate) Entry {
	var uri string
	switch n.Protocol {
	case "hysteria2":
		uri = fmt.Sprintf("hysteria2://secret@%s:%d?sni=hy2.example.test#%s", g.PublicHost, *n.Port, n.Name)
	case "tuic":
		uri = fmt.Sprintf("tuic://03618a13-809f-4cbe-9a75-521f2e0b32a9:secret@%s:%d?sni=tuic.example.test#%s", g.PublicHost, *n.Port, n.Name)
	default:
		uri = fmt.Sprintf("vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@%s:%d?security=tls&sni=vless.example.test#%s", g.PublicHost, *n.Port, n.Name)
	}
	return Entry{
		Ref:      "node:" + itoa(n.ID),
		Name:     n.Name,
		NodeID:   n.ID,
		Protocol: n.Protocol,
		Type:     n.Protocol,
		Host:     g.PublicHost,
		Port:     *n.Port,
		URI:      uri,
	}
}

func setupSelectorRenderFixture(t *testing.T) (scenarioFixture, *ent.Gate, *ent.Node, *ent.Node, *ent.User, []Entry) {
	t.Helper()
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	gateE := f.s.Store.Ent.Gate.Create().
		SetName("render-E").
		SetPublicKey("pk-render-E").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.60").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)

	nodeBHy2 := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("B-AI-hy2").
		SetKernel("sing-box").
		SetProtocol("hysteria2").
		SetPort(33001).
		SetExitID(f.exitX.ID).
		SetEnabled(true).
		SaveX(ctx)
	nodeEHy2 := f.s.Store.Ent.Node.Create().
		SetGateID(gateE.ID).
		SetName("E-AI-hy2").
		SetKernel("sing-box").
		SetProtocol("hysteria2").
		SetPort(33002).
		SetExitID(f.exitX.ID).
		SetEnabled(true).
		SaveX(ctx)

	bw := 400.0
	rttB, rttE := 18.0, 22.0
	benches := map[int]*contracts.GateBenchmark{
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

	adminInitRev := mustLoadPolicy(t, f.adminU).Revision
	mustJSON(t, f.admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": adminInitRev,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{f.exitX.ID}},
	}, 200)

	follower := f.s.Store.Ent.User.Create().
		SetEmail("sel-render-follower@example.test").
		SetPasswordHash("hash").
		SetRole(user.RoleUser).
		SetAllNodes(false).
		SetNodeIds([]int{nodeBHy2.ID, nodeEHy2.ID}).
		SaveX(ctx)
	if _, err := f.s.refreshGroupInheritance(ctx, follower.ID); err != nil {
		t.Fatalf("refreshGroupInheritance failed: %v", err)
	}

	entries := []Entry{
		selectorEntryFor(nodeBHy2, f.gateB),
		selectorEntryFor(nodeEHy2, gateE),
	}
	return f, gateE, nodeBHy2, nodeEHy2, follower, entries
}

func attachProxyPolicyWriteCounter(s *Server) *atomic.Int64 {
	var writes atomic.Int64
	s.Store.Ent.User.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if m.Op().Is(ent.OpUpdate | ent.OpUpdateOne) {
				if _, ok := m.Field(user.FieldProxyPolicy); ok {
					writes.Add(1)
				}
			}
			return next.Mutate(ctx, m)
		})
	})
	return &writes
}

// G6a: 含选择器组的管理员与跟随者各渲染订阅 100 次，User.ProxyPolicy 写库次数必须为 0。
func TestSelectorZeroWriteOnRender(t *testing.T) {
	f, _, nodeBHy2, nodeEHy2, follower, entries := setupSelectorRenderFixture(t)
	ctx := t.Context()

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminU.ID)
	followerU := f.s.Store.Ent.User.GetX(ctx, follower.ID)
	writes := attachProxyPolicyWriteCounter(f.s)

	for _, tc := range []struct {
		name string
		u    *ent.User
	}{
		{name: "admin", u: adminU},
		{name: "follower", u: followerU},
	} {
		for i := 0; i < 100; i++ {
			p, err := f.s.planEntries(ctx, tc.u, entries, false)
			if err != nil {
				t.Fatalf("%s iter %d planEntries: %v", tc.name, i, err)
			}
			if len(p.Policy.Groups) != 1 || len(p.Policy.Groups[0].Members) != 2 {
				t.Fatalf("%s iter %d selector members = %+v, want 2 expanded members", tc.name, i, p.Policy.Groups)
			}
			plan, items := f.s.subPlan(ctx, p)
			for _, target := range []string{"clash", "singbox"} {
				body, _, err := subout.RenderPlan(items, target, plan)
				if err != nil {
					t.Fatalf("%s iter %d RenderPlan(%s): %v", tc.name, i, target, err)
				}
				text := string(body)
				if !strings.Contains(text, contracts.ScenarioAIGroupName) || !strings.Contains(text, nodeBHy2.Name) || !strings.Contains(text, nodeEHy2.Name) {
					t.Fatalf("%s iter %d target=%s missing expected group or nodes:\n%s", tc.name, i, target, text)
				}
			}
		}
	}
	if n := writes.Load(); n != 0 {
		t.Fatalf("User.ProxyPolicy written %d times during 200 subscription renders, want 0", n)
	}
}

// G7: 跟随者只拿到自己已授权节点；管理员增删同出口节点后跟随者 ProxyPolicy 写库 0 次，且下次渲染成员随之变化。
func TestSelectorFollowerAuthorizationAndDynamicMembership(t *testing.T) {
	f, _, nodeBHy2, nodeEHy2, follower, entries := setupSelectorRenderFixture(t)
	ctx := t.Context()

	// 初始仅授权 gateB 的 nodeBHy2。
	f.s.Store.Ent.User.UpdateOneID(follower.ID).SetNodeIds([]int{nodeBHy2.ID}).ExecX(ctx)
	writes := attachProxyPolicyWriteCounter(f.s)

	renderFollower := func(curEntries []Entry) ([]string, string, string) {
		t.Helper()
		fu := f.s.Store.Ent.User.GetX(ctx, follower.ID)
		p, err := f.s.planEntries(ctx, fu, curEntries, false)
		if err != nil {
			t.Fatalf("planEntries(follower): %v", err)
		}
		if len(p.Policy.Groups) != 1 {
			t.Fatalf("follower groups = %+v, want 1", p.Policy.Groups)
		}
		plan, items := f.s.subPlan(ctx, p)
		clashBody, _, err := subout.RenderPlan(items, "clash", plan)
		if err != nil {
			t.Fatalf("RenderPlan(clash): %v", err)
		}
		sbBody, _, err := subout.RenderPlan(items, "singbox", plan)
		if err != nil {
			t.Fatalf("RenderPlan(singbox): %v", err)
		}
		return p.Policy.Groups[0].Members, string(clashBody), string(sbBody)
	}

	// 1. 跟随者只含已授权 gateB 节点，不含未授权 gateE 节点。
	members, clashOut, sbOut := renderFollower(entries)
	wantInitial := []string{"node:" + itoa(nodeBHy2.ID)}
	if !slices.Equal(members, wantInitial) {
		t.Fatalf("initial follower selector members = %v, want %v", members, wantInitial)
	}
	if strings.Contains(clashOut, nodeEHy2.Name) || strings.Contains(sbOut, nodeEHy2.Name) {
		t.Fatalf("unauthorized gateE node leaked into follower output")
	}

	// 2. 管理员新增同出口节点并授权给跟随者（不触发任何策略写入），下次渲染自动包含。
	nodeBTuic := f.s.Store.Ent.Node.Create().
		SetGateID(f.gateB.ID).
		SetName("B-AI-tuic-new").
		SetKernel("sing-box").
		SetProtocol("tuic").
		SetPort(33003).
		SetExitID(f.exitX.ID).
		SetEnabled(true).
		SaveX(ctx)
	f.s.Store.Ent.User.UpdateOneID(follower.ID).SetNodeIds([]int{nodeBHy2.ID, nodeBTuic.ID}).ExecX(ctx)
	entriesWithNew := append(slices.Clone(entries), selectorEntryFor(nodeBTuic, f.gateB))

	members, clashOut, sbOut = renderFollower(entriesWithNew)
	wantAfterAdd := []string{"node:" + itoa(nodeBHy2.ID), "node:" + itoa(nodeBTuic.ID)}
	if !slices.Equal(members, wantAfterAdd) {
		t.Fatalf("after add follower selector members = %v, want %v", members, wantAfterAdd)
	}
	if !strings.Contains(clashOut, nodeBTuic.Name) || !strings.Contains(sbOut, nodeBTuic.Name) {
		t.Fatalf("new node missing from follower rendered output")
	}

	// 3. 管理员删除该节点（调用真实 DELETE API 触发 pruneGroupMembers 路径），下次渲染自动移除。
	mustJSON(t, f.admin, "DELETE", "/api/v1/admin/nodes/"+itoa(nodeBTuic.ID), nil, 204)
	members, clashOut, sbOut = renderFollower(entriesWithNew)
	if !slices.Equal(members, wantInitial) {
		t.Fatalf("after delete follower selector members = %v, want %v", members, wantInitial)
	}
	if strings.Contains(clashOut, nodeBTuic.Name) || strings.Contains(sbOut, nodeBTuic.Name) {
		t.Fatalf("deleted node still present in follower rendered output")
	}

	if n := writes.Load(); n != 0 {
		t.Fatalf("follower User.ProxyPolicy written %d times, want 0", n)
	}
}

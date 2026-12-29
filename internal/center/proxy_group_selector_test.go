package center

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestProxyGroupSelector(t *testing.T) {
	s, admin, gate := setupGate(t)
	ctx := t.Context()

	ex := s.Store.Ent.Exit.Create().
		SetRemark("sel-exit").
		SetTag("sel-exit").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.20").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gate.id,
		"preset":     "ss2022",
		"skip_probe": true,
	}, 200)
	n1ID := int(n1["id"].(float64))

	adminU := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	initRev := mustLoadPolicy(t, adminU).Revision

	// 1. selector + members → 422
	mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": initRev,
		"name":     "混用组",
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{ex.ID}},
		"members":  []string{"node:" + itoa(n1ID)},
	}, 422)

	// 2. selector 出口不存在 → 422
	mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": initRev,
		"name":     "缺出口组",
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{999999}},
	}, 422)

	// 3. 合法选择器组创建成功且 members 为空
	created := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": initRev,
		"name":     contracts.ScenarioAIGroupName,
		"kind":     "fallback",
		"selector": map[string]any{"exit_ids": []int{ex.ID}},
	}, 200)
	selGroupID := int(created["id"].(float64))
	adminPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID))
	var foundSel *contracts.ProxyGroup
	for i := range adminPol.Groups {
		if adminPol.Groups[i].ID == selGroupID {
			foundSel = &adminPol.Groups[i]
		}
	}
	if foundSel == nil || foundSel.Selector == nil || !slices.Equal(foundSel.Selector.ExitIDs, []int{ex.ID}) || len(foundSel.Members) != 0 || foundSel.Kind != "fallback" {
		t.Fatalf("created selector group = %+v", foundSel)
	}

	// 同时创建一个静态组，用于验证 groupInheritanceMinimums。
	staticCreated := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": adminPol.Revision,
		"name":     "静态组",
		"kind":     "url-test",
		"members":  []string{"node:" + itoa(n1ID)},
	}, 200)
	_ = staticCreated

	// 4. pruneUserGroupMembers 后选择器组仍在
	removed, err := s.pruneUserGroupMembers(ctx, adminU.ID, map[string]bool{"node:" + itoa(n1ID): true})
	if err != nil {
		t.Fatalf("pruneUserGroupMembers failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1 (only static group member)", removed)
	}
	afterPrune := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID))
	if len(afterPrune.Groups) != 1 || afterPrune.Groups[0].ID != selGroupID || afterPrune.Groups[0].Selector == nil || !slices.Equal(afterPrune.Groups[0].Selector.ExitIDs, []int{ex.ID}) {
		t.Fatalf("selector group lost after prune: %+v", afterPrune.Groups)
	}

	// 重新创建静态组并让跟随者继承（非 AllNodes，仅授权 n1 + n2）。
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gate.id,
		"preset":     "ss2022",
		"skip_probe": true,
	}, 200)
	n2ID := int(n2["id"].(float64))
	mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": afterPrune.Revision,
		"name":     "静态双线组",
		"kind":     "url-test",
		"members":  []string{"node:" + itoa(n1ID), "node:" + itoa(n2ID)},
	}, 200)

	follower := s.Store.Ent.User.Create().
		SetEmail("sel-follower@example.test").
		SetPasswordHash("hash").
		SetRole(user.RoleUser).
		SetAllNodes(false).
		SetNodeIds([]int{n1ID, n2ID}).
		SaveX(ctx)
	allNodesFollower := s.Store.Ent.User.Create().
		SetEmail("sel-follower-all@example.test").
		SetPasswordHash("hash").
		SetRole(user.RoleUser).
		SetAllNodes(true).
		SaveX(ctx)

	if _, err := s.refreshGroupInheritance(ctx, follower.ID); err != nil {
		t.Fatalf("refresh follower failed: %v", err)
	}
	if _, err := s.refreshGroupInheritance(ctx, allNodesFollower.ID); err != nil {
		t.Fatalf("refresh allNodes follower failed: %v", err)
	}

	fUser := s.Store.Ent.User.GetX(ctx, follower.ID)
	fPol := mustLoadPolicy(t, fUser)
	var fSelID, fStaticID int
	for _, g := range fPol.Groups {
		if g.Selector != nil && slices.Contains(g.Selector.ExitIDs, ex.ID) {
			fSelID = g.ID
		} else if g.Name == "静态双线组" {
			fStaticID = g.ID
		}
	}
	if fSelID == 0 || fStaticID == 0 {
		t.Fatalf("follower did not inherit expected groups: %+v", fPol.Groups)
	}

	// 验证 groupInheritanceMinimums：选择器组无条目，静态组按 AllNodes=1 / 否则 2。
	fMins := groupInheritanceMinimums(fUser, fPol)
	if _, exists := fMins[fSelID]; exists {
		t.Fatalf("groupInheritanceMinimums must omit selector group %d, got %+v", fSelID, fMins)
	}
	if got := fMins[fStaticID]; got != 2 {
		t.Fatalf("static group minimum for non-AllNodes follower = %d, want 2", got)
	}
	allUser := s.Store.Ent.User.GetX(ctx, allNodesFollower.ID)
	allPol := mustLoadPolicy(t, allUser)
	var aSelID, aStaticID int
	for _, g := range allPol.Groups {
		if g.Selector != nil && slices.Contains(g.Selector.ExitIDs, ex.ID) {
			aSelID = g.ID
		} else if g.Name == "静态双线组" {
			aStaticID = g.ID
		}
	}
	allMins := groupInheritanceMinimums(allUser, allPol)
	if _, exists := allMins[aSelID]; exists {
		t.Fatalf("groupInheritanceMinimums must omit selector group %d for AllNodes follower, got %+v", aSelID, allMins)
	}
	if got := allMins[aStaticID]; got != 1 {
		t.Fatalf("static group minimum for AllNodes follower = %d, want 1", got)
	}

	// 5. 管理员增删一个节点后，只含选择器组的跟随者 ProxyPolicy 写库 0 次，且保留 Selector。
	selOnlyFollower := s.Store.Ent.User.Create().
		SetEmail("sel-only@example.test").
		SetPasswordHash("hash").
		SetRole(user.RoleUser).
		SetAllNodes(false).
		SetNodeIds([]int{n1ID}). // 只有 1 个节点，不继承静态双线组，只继承选择器组
		SaveX(ctx)
	if _, err := s.refreshGroupInheritance(ctx, selOnlyFollower.ID); err != nil {
		t.Fatalf("refresh selOnlyFollower failed: %v", err)
	}
	soPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, selOnlyFollower.ID))
	if len(soPol.Groups) != 1 || soPol.Groups[0].Selector == nil || !slices.Equal(soPol.Groups[0].Selector.ExitIDs, []int{ex.ID}) {
		t.Fatalf("selOnlyFollower groups = %+v, want only selector group", soPol.Groups)
	}

	var followerWrites atomic.Int64
	s.Store.Ent.User.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if m.Op().Is(ent.OpUpdate | ent.OpUpdateOne) {
				if idVal, ok := m.Field(user.FieldID); ok && idVal == selOnlyFollower.ID {
					if _, hasPol := m.Field(user.FieldProxyPolicy); hasPol {
						followerWrites.Add(1)
					}
				} else if um, ok := m.(*ent.UserMutation); ok {
					if uid, hasID := um.ID(); hasID && uid == selOnlyFollower.ID {
						if _, hasPol := m.Field(user.FieldProxyPolicy); hasPol {
							followerWrites.Add(1)
						}
					}
				}
			}
			return next.Mutate(ctx, m)
		})
	})

	// 管理员新增节点并删除该节点
	extra := s.Store.Ent.Node.Create().
		SetGateID(int(gate.id)).
		SetRole(node.RoleClient).
		SetName("extra-sel").
		SetPreset("ss2022").
		SetKernel("sing-box").
		SetProtocol("shadowsocks").
		SetNetwork("tcp").
		SetSecurity("none").
		SetPort(30999).
		SetExitID(ex.ID).
		SetEnabled(true).
		SaveX(ctx)
	if _, err := s.refreshGroupInheritance(ctx, selOnlyFollower.ID); err != nil {
		t.Fatalf("refresh after add node failed: %v", err)
	}
	s.Store.Ent.Node.DeleteOneID(extra.ID).ExecX(ctx)
	if _, err := s.pruneGroupMembers(ctx, "node:"+itoa(extra.ID)); err != nil {
		t.Fatalf("prune after delete node failed: %v", err)
	}
	if _, err := s.refreshGroupInheritance(ctx, selOnlyFollower.ID); err != nil {
		t.Fatalf("refresh after delete node failed: %v", err)
	}
	if w := followerWrites.Load(); w != 0 {
		t.Fatalf("selOnlyFollower ProxyPolicy updated %d times after admin add/delete node, want 0", w)
	}
	soAfter := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, selOnlyFollower.ID))
	if len(soAfter.Groups) != 1 || soAfter.Groups[0].Selector == nil || !slices.Equal(soAfter.Groups[0].Selector.ExitIDs, []int{ex.ID}) {
		t.Fatalf("selOnlyFollower lost selector group: %+v", soAfter.Groups)
	}
}

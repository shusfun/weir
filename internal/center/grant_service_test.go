package center

import (
	"slices"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/resource"
)

func TestGrantServiceThreeEndpointsConvergeAndNoOpSkipsSync(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "name": "N1", "preset": "ss2022", "skip_probe": true}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "name": "N2", "preset": "vless-reality", "skip_probe": true}, 200)
	n1ID := int(n1["id"].(float64))
	n2ID := int(n2["id"].(float64))

	manual := s.Store.Ent.SubNode.Create().SetName("M1").SetURL("trojan://pw@203.0.113.10:443?sni=example.test#m1").SaveX(ctx)
	manualRef := "manual:" + itoa(manual.ID)

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "converge@example.test", "password": "Passw0rd-converge", "all_nodes": false, "node_ids": []int{}, "unlimited": true,
	}, 200)
	uid := int(uRes["id"].(float64))

	readState := func() (allNodes bool, nodeIDs []int, refs []string) {
		t.Helper()
		u := s.Store.Ent.User.GetX(ctx, uid)
		r, err := readCatalogGrantRefsTx(ctx, s.Store.Ent, uid)
		if err != nil {
			t.Fatal(err)
		}
		ids := slices.Clone(u.NodeIds)
		slices.Sort(ids)
		rs := slices.Clone(r)
		slices.Sort(rs)
		return u.AllNodes, ids, rs
	}

	// 1. PUT /api/v1/admin/users/:uid/node-catalog/grants 设置 {n1, manualRef}
	cat := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/node-catalog", nil, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(uid)+"/node-catalog/grants", map[string]any{
		"refs": []string{"node:" + itoa(n1ID), manualRef}, "revision": cat["revision"],
	}, 204)
	all1, nodes1, refs1 := readState()
	if all1 || !slices.Equal(nodes1, []int{n1ID}) || !slices.Equal(refs1, []string{manualRef}) {
		t.Fatalf("after catalog PUT: all=%v nodes=%v refs=%v", all1, nodes1, refs1)
	}

	// 无变化的 catalog PUT 不触发 RequestCredSync
	reqBefore := s.credSyncStatus().Requested
	cat = mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/node-catalog", nil, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(uid)+"/node-catalog/grants", map[string]any{
		"refs": []string{"node:" + itoa(n1ID), manualRef}, "revision": cat["revision"],
	}, 204)
	if got := s.credSyncStatus().Requested; got != reqBefore {
		t.Fatalf("no-op catalog PUT triggered cred sync: %d -> %d", reqBefore, got)
	}

	// 2. PATCH /api/v1/admin/users/:uid 改为 {n1, n2}，再改回 {n1}；目标状态与步骤 1 完全一致（catalog refs 保持不变）。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{"all_nodes": false, "node_ids": []int{n1ID, n2ID}}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{"all_nodes": false, "node_ids": []int{n1ID}}, 200)
	all2, nodes2, refs2 := readState()
	if all2 != all1 || !slices.Equal(nodes2, nodes1) || !slices.Equal(refs2, refs1) {
		t.Fatalf("after PATCH user: got (all=%v nodes=%v refs=%v), want (%v %v %v)", all2, nodes2, refs2, all1, nodes1, refs1)
	}

	// 3. PUT /api/v1/admin/nodes/:id/authorized-users 给 n2 加上 uid 再移除 uid；目标状态与步骤 1 完全一致。
	mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(n2ID)+"/authorized-users", map[string]any{"user_ids": []int{uid}}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(n2ID)+"/authorized-users", map[string]any{"user_ids": []int{}}, 200)
	all3, nodes3, refs3 := readState()
	if all3 != all1 || !slices.Equal(nodes3, nodes1) || !slices.Equal(refs3, refs1) {
		t.Fatalf("after node authorized-users PUT: got (all=%v nodes=%v refs=%v), want (%v %v %v)", all3, nodes3, refs3, all1, nodes1, refs1)
	}

	// 无变化的 SetNodeAuthorizedUsers 不触发 RequestCredSync
	reqBefore = s.credSyncStatus().Requested
	if _, changes, err := s.SetNodeAuthorizedUsers(ctx, n2ID, []int{}, false); err != nil || len(changes) != 0 {
		t.Fatalf("no-op SetNodeAuthorizedUsers: changes=%v err=%v", changes, err)
	}
	if got := s.credSyncStatus().Requested; got != reqBefore {
		t.Fatalf("no-op SetNodeAuthorizedUsers triggered cred sync: %d -> %d", reqBefore, got)
	}
}

func TestApplyUserGrantsDryRunDoesNotWriteOrSync(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "name": "D1", "preset": "ss2022", "skip_probe": true}, 200)
	n1ID := int(n1["id"].(float64))
	manual := s.Store.Ent.SubNode.Create().SetName("DM1").SetURL("trojan://pw@203.0.113.11:443?sni=example.test#dm1").SaveX(ctx)
	manualRef := "manual:" + itoa(manual.ID)

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "drygrant@example.test", "password": "Passw0rd-drygrant", "all_nodes": false, "node_ids": []int{}, "unlimited": true,
	}, 200)
	uid := int(uRes["id"].(float64))

	userBefore := s.Store.Ent.User.GetX(ctx, uid)
	grantRowExistsBefore := s.Store.Ent.Resource.Query().Where(resource.KindEQ(catalogGrantKind), resource.KeyEQ(itoa(uid))).ExistX(ctx)
	reqBefore := s.credSyncStatus().Requested

	allFalse := false
	nodes := []int{n1ID}
	refs := []string{manualRef}
	change, err := s.ApplyUserGrants(ctx, GrantRequest{
		UserID:      uid,
		AllNodes:    &allFalse,
		NodeIDs:     &nodes,
		CatalogRefs: &refs,
	}, true)
	if err != nil {
		t.Fatalf("ApplyUserGrants(dry=true) failed: %v", err)
	}
	if !change.Changed() || !slices.Equal(change.NodesAdded, []int{n1ID}) || !slices.Equal(change.RefsAdded, []string{manualRef}) {
		t.Fatalf("unexpected dry-run diff: %+v", change)
	}

	userAfter := s.Store.Ent.User.GetX(ctx, uid)
	grantRowExistsAfter := s.Store.Ent.Resource.Query().Where(resource.KindEQ(catalogGrantKind), resource.KeyEQ(itoa(uid))).ExistX(ctx)
	if userAfter.AllNodes != userBefore.AllNodes || !slices.Equal(userAfter.NodeIds, userBefore.NodeIds) || !userAfter.UpdatedAt.Equal(userBefore.UpdatedAt) {
		t.Fatalf("dry run mutated user row: before=%+v after=%+v", userBefore, userAfter)
	}
	if grantRowExistsAfter != grantRowExistsBefore {
		t.Fatalf("dry run mutated catalog-grants row: before=%v after=%v", grantRowExistsBefore, grantRowExistsAfter)
	}
	if got := s.credSyncStatus().Requested; got != reqBefore {
		t.Fatalf("dry run triggered cred sync: %d -> %d", reqBefore, got)
	}

	// 再做一次无变化的真实调用：不触发 RequestCredSync
	emptyNodes := []int{}
	emptyRefs := []string{}
	noChange, err := s.ApplyUserGrants(ctx, GrantRequest{
		UserID:      uid,
		AllNodes:    &allFalse,
		NodeIDs:     &emptyNodes,
		CatalogRefs: &emptyRefs,
	}, false)
	if err != nil {
		t.Fatalf("no-op ApplyUserGrants failed: %v", err)
	}
	if noChange.Changed() {
		t.Fatalf("expected no change, got %+v", noChange)
	}
	if got := s.credSyncStatus().Requested; got != reqBefore {
		t.Fatalf("no-op ApplyUserGrants triggered cred sync: %d -> %d", reqBefore, got)
	}
}

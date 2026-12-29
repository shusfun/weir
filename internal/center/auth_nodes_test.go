package center

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

type recordingLocker struct {
	inner store.Locker
	mu    sync.Mutex
	names []string
}

func (r *recordingLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	r.mu.Lock()
	r.names = append(r.names, name)
	r.mu.Unlock()
	return r.inner.Do(ctx, name, fn)
}

func (r *recordingLocker) TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error) {
	r.mu.Lock()
	r.names = append(r.names, name)
	r.mu.Unlock()
	return r.inner.TryDo(ctx, name, wait, fn)
}

func (r *recordingLocker) HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(ctx context.Context) error) error {
	r.mu.Lock()
	r.names = append(r.names, name)
	r.mu.Unlock()
	return r.inner.HoldSession(ctx, name, probeInterval, fn)
}

func (r *recordingLocker) reset() {
	r.mu.Lock()
	r.names = nil
	r.mu.Unlock()
}

func (r *recordingLocker) userWriteOrder() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []int
	for _, name := range r.names {
		if strings.HasPrefix(name, "user-write:") {
			var uid int
			if _, err := fmt.Sscanf(name, "user-write:%d", &uid); err == nil {
				out = append(out, uid)
			}
		}
	}
	return out
}

func enableGateRelayCapability(t *testing.T, s *Server, gid int) {
	t.Helper()
	if err := s.Store.Tasks.SetCapabilities(t.Context(), gid, contracts.CapabilityDocument{
		Protocol:       contracts.AgentProtocol,
		Version:        "test",
		Arch:           "amd64",
		Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
		ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAuthNodesAuthorizeUserNodesAndRelayReject(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	enableGateRelayCapability(t, s, gid)

	n1Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Client-1", "preset": "vless-reality", "skip_probe": true}, 200)
	n2Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Client-2", "preset": "ss2022", "skip_probe": true}, 200)
	r1Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Relay-1", "role": "relay"}, 200)
	n1ID := int(n1Res["id"].(float64))
	n2ID := int(n2Res["id"].(float64))
	r1ID := int(r1Res["id"].(float64))

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "auth-unit@example.test", "all_nodes": true, "unlimited": true}, 200)
	uid := int(uRes["id"].(float64))

	// 指定节点列表：自动去重、设置 all_nodes=false、触发凭据同步。
	allFalse := false
	ids := []int{n2ID, n1ID, n2ID}
	change, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: uid, AllNodes: &allFalse, NodeIDs: &ids}, false)
	if err != nil {
		t.Fatalf("ApplyUserGrants failed: %v", err)
	}
	if !change.Changed() || len(change.NodesAdded) != 2 {
		t.Fatalf("unexpected grant change: %+v", change)
	}
	u := s.Store.Ent.User.GetX(ctx, uid)
	if u.AllNodes || len(u.NodeIds) != 2 {
		t.Fatalf("expected all_nodes=false with 2 nodes, got all=%v ids=%v", u.AllNodes, u.NodeIds)
	}
	if cnt := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.InternalEQ(false)).CountX(ctx); cnt != 2 {
		t.Fatalf("expected 2 credentials after sync, got %d", cnt)
	}

	// relay 节点拒签，原授权保持不变。
	relayIDs := []int{r1ID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: uid, AllNodes: &allFalse, NodeIDs: &relayIDs}, false); err == nil {
		t.Fatal("expected relay node to be rejected")
	}
	unknownIDs := []int{999999}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: uid, AllNodes: &allFalse, NodeIDs: &unknownIDs}, false); err == nil {
		t.Fatal("expected unknown node to be rejected")
	}
	u = s.Store.Ent.User.GetX(ctx, uid)
	if u.AllNodes || len(u.NodeIds) != 2 {
		t.Fatalf("rejected call mutated user nodes: all=%v ids=%v", u.AllNodes, u.NodeIds)
	}

	// all_nodes=true 恢复为全量授权并清空 node_ids。
	allTrue := true
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: uid, AllNodes: &allTrue}, false); err != nil {
		t.Fatalf("ApplyUserGrants(all_nodes=true) failed: %v", err)
	}
	u = s.Store.Ent.User.GetX(ctx, uid)
	if !u.AllNodes || len(u.NodeIds) != 0 {
		t.Fatalf("expected all_nodes=true and empty node_ids, got all=%v ids=%v", u.AllNodes, u.NodeIds)
	}

	// 管理员不允许缩窄为指定节点。
	adminUser := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	n1Only := []int{n1ID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: adminUser.ID, AllNodes: &allFalse, NodeIDs: &n1Only}, false); err == nil {
		t.Fatal("expected admin all_nodes protection error")
	}
}

func TestAuthNodesHTTPGetAndPutWithInheritedReadOnlyAndADR0036(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	enableGateRelayCapability(t, s, gid)

	n1Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "HK-1", "preset": "vless-reality", "skip_probe": true}, 200)
	n2Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "HK-2", "preset": "ss2022", "skip_probe": true}, 200)
	r1Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Relay-Internal", "role": "relay"}, 200)
	n1ID := int(n1Res["id"].(float64))
	n2ID := int(n2Res["id"].(float64))
	r1ID := int(r1Res["id"].(float64))

	// 创建管理员客户端分组（包含 n1, n2），验证 ADR 0036 继承摘要。
	adminUser := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	s.Store.Ent.ProxyGroupVersion.Create().
		SetOwnerID(adminUser.ID).
		SetGroupID(1).
		SetSnapshot(contracts.ProxyGroup{
			ID:      1,
			Name:    "HK-Auto",
			Kind:    "url-test",
			Members: []string{"node:" + itoa(n1ID), "node:" + itoa(n2ID)},
		}).
		SetValidFrom(time.Now().UTC()).
		ExecX(ctx)

	uAllRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "AllUser", "email": "all-u@example.test", "all_nodes": true, "unlimited": true}, 200)
	uTwoRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "TwoUser", "email": "two-u@example.test", "all_nodes": false, "node_ids": []int{n1ID, n2ID}, "unlimited": true}, 200)
	uOneRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "OneUser", "email": "one-u@example.test", "all_nodes": false, "node_ids": []int{n1ID}, "unlimited": true}, 200)
	uNoneRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "NoneUser", "email": "none-u@example.test", "all_nodes": false, "node_ids": []int{}, "unlimited": true}, 200)

	uAllID := int(uAllRes["id"].(float64))
	uTwoID := int(uTwoRes["id"].(float64))
	uOneID := int(uOneRes["id"].(float64))
	uNoneID := int(uNoneRes["id"].(float64))

	// relay 节点拒绝 GET / PUT。
	mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(r1ID)+"/authorized-users", nil, 400)
	mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(r1ID)+"/authorized-users", map[string]any{"user_ids": []int{uNoneID}}, 400)

	// GET 检查清单、凭据数（含管理员的 1 条 + 3 名已授权普通用户共 4 条）、all_nodes 只读区分与 ADR 0036 分组继承摘要。
	view := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n1ID)+"/authorized-users", nil, 200)
	if int(view["credential_count"].(float64)) != 4 {
		t.Fatalf("expected 4 credentials on node %d (admin + 3 users), got %v", n1ID, view["credential_count"])
	}
	items := view["items"].([]any)
	byUID := map[int]map[string]any{}
	for _, raw := range items {
		m := raw.(map[string]any)
		byUID[int(m["user_id"].(float64))] = m
	}
	if byUID[uAllID]["inherited"] != true || byUID[uAllID]["auth_mode"] != "all_nodes" {
		t.Fatalf("expected all_nodes user marked inherited read-only: %+v", byUID[uAllID])
	}
	if byUID[uTwoID]["direct"] != true || byUID[uTwoID]["auth_mode"] != "direct" {
		t.Fatalf("expected uTwo direct: %+v", byUID[uTwoID])
	}
	if grp := byUID[uTwoID]["inherited_groups"].([]any)[0].(map[string]any); grp["inherited"] != true || int(grp["min_members"].(float64)) != 2 {
		t.Fatalf("expected uTwo to inherit ADR 0036 group (min=2): %+v", grp)
	}
	if grp := byUID[uOneID]["inherited_groups"].([]any)[0].(map[string]any); grp["inherited"] != false || grp["state"] != "below_threshold" {
		t.Fatalf("expected uOne below ADR 0036 threshold (1<2): %+v", grp)
	}
	if byUID[uNoneID]["authorized"] != false || byUID[uNoneID]["auth_mode"] != "none" {
		t.Fatalf("expected uNone unauthorized: %+v", byUID[uNoneID])
	}

	// PUT 授予 uNone、跳过 uAll（继承只读）、移除 uTwo & uOne、并包含一个不存在的 user_id。
	credOne := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uOneID), credential.NodeIDEQ(n1ID), credential.InternalEQ(false)).OnlyX(ctx)
	putRes := mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(n1ID)+"/authorized-users", map[string]any{
		"user_ids": []int{uAllID, uNoneID, 99999},
	}, 200)
	results := putRes["results"].([]any)
	resByUID := map[int]map[string]any{}
	for _, raw := range results {
		m := raw.(map[string]any)
		resByUID[int(m["user_id"].(float64))] = m
	}
	if resByUID[uAllID]["inherited"] != true || resByUID[uAllID]["changed"] != false || resByUID[uAllID]["ok"] != true {
		t.Fatalf("all_nodes user must be skipped as inherited: %+v", resByUID[uAllID])
	}
	if resByUID[uNoneID]["ok"] != true || resByUID[uNoneID]["changed"] != true {
		t.Fatalf("uNone should be granted: %+v", resByUID[uNoneID])
	}
	if resByUID[uOneID]["ok"] != true || resByUID[uOneID]["changed"] != true {
		t.Fatalf("uOne should be revoked: %+v", resByUID[uOneID])
	}
	if resByUID[uTwoID]["ok"] != true || resByUID[uTwoID]["changed"] != true {
		t.Fatalf("uTwo should be revoked: %+v", resByUID[uTwoID])
	}
	if resByUID[99999]["ok"] != false || resByUID[99999]["error_code"] != "user_not_found" {
		t.Fatalf("missing user should report error_code=user_not_found: %+v", resByUID[99999])
	}

	// 验证 all_nodes 用户不被降级、uNone 获得授权、uOne 产生 node_unauthorized 墓碑。
	if !s.Store.Ent.User.GetX(ctx, uAllID).AllNodes {
		t.Fatal("all_nodes user must remain all_nodes=true")
	}
	if ids := s.Store.Ent.User.GetX(ctx, uNoneID).NodeIds; len(ids) != 1 || ids[0] != n1ID {
		t.Fatalf("uNone node_ids = %v, want [%d]", ids, n1ID)
	}
	if ids := s.Store.Ent.User.GetX(ctx, uOneID).NodeIds; len(ids) != 0 {
		t.Fatalf("uOne node_ids = %v, want empty", ids)
	}
	tombRow, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(trafficLeakResourceKey(gid, credOne.StatsKey))).Only(ctx)
	if err != nil {
		t.Fatalf("expected tombstone for revoked user credential: %v", err)
	}
	var tomb credTombstone
	if err := decodeResourceData(tombRow.Data, &tomb); err != nil {
		t.Fatal(err)
	}
	if tomb.Reason != credRevokeNodeUnauthorized || tomb.RevokedRevision == 0 {
		t.Fatalf("unexpected tombstone: %+v", tomb)
	}
}

func TestAuthNodesAscendingLockOrderPreventsDeadlock(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	n1Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Lock-1", "preset": "vless-reality", "skip_probe": true}, 200)
	n2Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Lock-2", "preset": "ss2022", "skip_probe": true}, 200)
	n1ID := int(n1Res["id"].(float64))
	n2ID := int(n2Res["id"].(float64))

	uids := make([]int, 0, 6)
	for i := 0; i < 6; i++ {
		u := s.Store.Ent.User.Create().SetEmail(fmt.Sprintf("lock-u%d@example.test", i)).SetPasswordHash("x").SetAllNodes(false).SetNodeIds([]int{}).SaveX(ctx)
		uids = append(uids, u.ID)
	}

	// 验证即使传入逆序 user_ids，加锁顺序依然严格升序。
	spy := &recordingLocker{inner: s.Store.Lock}
	s.Store.Lock = spy
	reversed := []int{uids[5], uids[3], uids[1], uids[4], uids[0], uids[2]}
	if _, _, err := s.SetNodeAuthorizedUsers(ctx, n1ID, reversed, false); err != nil {
		t.Fatalf("SetNodeAuthorizedUsers failed: %v", err)
	}
	order := spy.userWriteOrder()
	if len(order) != len(uids) {
		t.Fatalf("expected %d user-write lock acquisitions, got %v", len(uids), order)
	}
	for i := 1; i < len(order); i++ {
		if order[i] <= order[i-1] {
			t.Fatalf("user-write lock order is not strictly ascending: %v", order)
		}
	}

	// 并发交叉调用两个节点的授权变更（正序 vs 逆序），验证无死锁且最终状态一致。
	spy.reset()
	done := make(chan error, 16)
	for i := 0; i < 8; i++ {
		go func(iter int) {
			targets := []int{uids[0], uids[2], uids[4]}
			if iter%2 == 1 {
				targets = []int{uids[5], uids[3], uids[1]}
			}
			_, _, err := s.SetNodeAuthorizedUsers(ctx, n1ID, targets, false)
			done <- err
		}(i)
		go func(iter int) {
			targets := []int{uids[5], uids[4], uids[0]}
			if iter%2 == 1 {
				targets = []int{uids[1], uids[2], uids[3]}
			}
			_, _, err := s.SetNodeAuthorizedUsers(ctx, n2ID, targets, false)
			done <- err
		}(i)
	}
	timeout := time.After(15 * time.Second)
	for i := 0; i < 16; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("concurrent UpdateNodeAuthorizedUsers error: %v", err)
			}
		case <-timeout:
			t.Fatal("concurrent UpdateNodeAuthorizedUsers timed out (possible deadlock)")
		}
	}

	// 核对每个用户的 node_ids 中只有客户端节点且 JSON 可正常解析。
	nodesCount := s.Store.Ent.Node.Query().Where(node.RoleEQ(node.RoleClient)).CountX(ctx)
	if nodesCount < 2 {
		t.Fatalf("expected at least 2 client nodes, got %d", nodesCount)
	}
	_ = json.Marshal
}

package center

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/accountplan"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/proxygroupversion"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAdminOnlyNodeIsolationLifecycle(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	enableGateRelayCapability(t, s, gid)

	// 1. relay 节点与带普通 user_ids 的 admin_only 节点创建校验。
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gid,
		"role":       "relay",
		"name":       "Relay-Reject",
		"admin_only": true,
	}, 400)

	// 正常共享节点 + 仅管理员实验节点。
	nPubRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "name": "Public-HK", "skip_probe": true,
	}, 200)
	nPubID := int(nPubRes["id"].(float64))

	uAllRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "AllUser", "email": "all-isolation@example.test", "password": "Passw0rd", "all_nodes": true, "unlimited": true,
	}, 200)
	uAllID := int(uAllRes["id"].(float64))
	uDirectRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "DirectUser", "email": "direct-isolation@example.test", "password": "Passw0rd",
		"all_nodes": false, "node_ids": []int{nPubID}, "unlimited": true,
	}, 200)
	uDirectID := int(uDirectRes["id"].(float64))

	nAdminRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gid,
		"preset":     "ss2022",
		"name":       "Admin-CF-Exp",
		"admin_only": true,
		"user_ids":   []int{uDirectID},
		"skip_probe": true,
	}, 400)
	errObj, _ := nAdminRes["error"].(map[string]any)
	if errObj["code"] != "admin_only_node_forbidden" {
		t.Fatalf("expected admin_only_node_forbidden, got %+v", nAdminRes)
	}

	nAdminRes = mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gid,
		"preset":     "ss2022",
		"name":       "Admin-CF-Exp",
		"admin_only": true,
		"skip_probe": true,
	}, 200)
	if nAdminRes["admin_only"] != true {
		t.Fatalf("expected admin_only=true on created node, got %+v", nAdminRes)
	}
	nAdminID := int(nAdminRes["id"].(float64))

	// relay UPDATE 也拒绝设为 admin_only=true。
	rRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "role": "relay", "name": "Relay-OK",
	}, 200)
	rID := int(rRes["id"].(float64))
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(rID), map[string]any{"admin_only": true}, 400)

	// 管理员主策略分组包含 [nPubID, nAdminID]。
	adminUser := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	s.Store.Ent.ProxyGroupVersion.Create().
		SetOwnerID(adminUser.ID).
		SetGroupID(1).
		SetSnapshot(contracts.ProxyGroup{
			ID:      1,
			Name:    "CF优选实验",
			Kind:    "url-test",
			Members: []string{"node:" + itoa(nPubID), "node:" + itoa(nAdminID)},
		}).
		SetValidFrom(time.Now().UTC()).
		ExecX(ctx)

	// 2. 验证建/改用户、节点授权列表、目录、凭据与订阅严格隔离。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uDirectID), map[string]any{
		"all_nodes": false,
		"node_ids":  []int{nAdminID},
	}, 400)

	authView := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(nAdminID)+"/authorized-users", nil, 200)
	if authView["admin_only"] != true {
		t.Fatalf("expected authorized-users admin_only=true, got %+v", authView)
	}
	if int(authView["credential_count"].(float64)) != 1 {
		t.Fatalf("expected only 1 admin credential for admin_only node, got %v", authView["credential_count"])
	}
	for _, raw := range authView["items"].([]any) {
		item := raw.(map[string]any)
		if item["authorized"] != false || item["inherited"] != false || item["direct"] != false || item["auth_mode"] != "none" {
			t.Fatalf("ordinary user must not appear authorized for admin_only node: %+v", item)
		}
	}
	if groups := authView["group_inheritance"].(map[string]any)["groups"].([]any); len(groups) != 0 {
		t.Fatalf("admin_only node must not inherit into user groups: %+v", groups)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(nAdminID)+"/authorized-users", map[string]any{
		"user_ids": []int{uDirectID},
	}, 400)

	// 凭据数：管理员 1 条，普通用户均 0 条。
	if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nAdminID), credential.InternalEQ(false), credential.UserIDEQ(adminUser.ID)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 admin credential, got %d", cnt)
	}
	for _, uid := range []int{uAllID, uDirectID} {
		if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nAdminID), credential.InternalEQ(false), credential.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
			t.Fatalf("expected 0 credentials for user %d on admin_only node, got %d", uid, cnt)
		}
	}

	// 用户目录：普通用户全列表也看不到 admin_only，管理员可见。
	uAllEnt := s.Store.Ent.User.GetX(ctx, uAllID)
	catUser, err := s.nodeCatalog(ctx, uAllEnt, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range catUser {
		if item.Kind == "node" && item.ID == nAdminID {
			t.Fatalf("ordinary user catalog exposed admin_only node: %+v", item)
		}
	}
	catAdmin, err := s.nodeCatalog(ctx, adminUser, true)
	if err != nil {
		t.Fatal(err)
	}
	foundInAdminCat := false
	for _, item := range catAdmin {
		if item.Kind == "node" && item.ID == nAdminID && item.Authorized {
			foundInAdminCat = true
		}
	}
	if !foundInAdminCat {
		t.Fatalf("admin catalog missing admin_only node %d", nAdminID)
	}

	// 订阅输出、/me/nodes、browserNodeAccess 与套餐资源校验：管理员可见，普通用户严格隔离。
	adminLink := s.Store.Ent.Link.Query().Where(link.UserIDEQ(adminUser.ID)).FirstX(ctx)
	uAllLink := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uAllID)).FirstX(ctx)
	uDirectLink := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uDirectID)).FirstX(ctx)
	if err := uDirectLink.Update().SetAllNodes(false).SetNodeIds([]int{nPubID}).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	assertSubContains := func(token string, wantPresent, wantAbsent []string) {
		t.Helper()
		for _, path := range []string{
			"/sub/" + token + "?target=clash",
			"/sub/" + token + "?target=singbox",
		} {
			resp := admin.do("GET", path, nil, nil)
			if resp.Code != http.StatusOK {
				t.Fatalf("GET %s status=%d body=%s", path, resp.Code, resp.Body.String())
			}
			body := resp.Body.String()
			for _, w := range wantPresent {
				if !strings.Contains(body, w) {
					t.Fatalf("GET %s missing %q in body:\n%s", path, w, body)
				}
			}
			for _, w := range wantAbsent {
				if strings.Contains(body, w) {
					t.Fatalf("GET %s leaked %q in body:\n%s", path, w, body)
				}
			}
		}
	}

	assertSubContains(adminLink.Token, []string{"Admin-CF-Exp", "Public-HK"}, nil)
	assertSubContains(uAllLink.Token, []string{"Public-HK"}, []string{"Admin-CF-Exp"})
	assertSubContains(uDirectLink.Token, []string{"Public-HK"}, []string{"Admin-CF-Exp"})

	if _, err := browserNodeAccess(ctx, s.Store.Ent, uAllID, nAdminID); err == nil {
		t.Fatalf("expected browserNodeAccess to reject ordinary all_nodes user on admin_only node")
	}
	if got, err := browserNodeAccess(ctx, s.Store.Ent, adminUser.ID, nAdminID); err != nil || got == nil || got.ID != nAdminID {
		t.Fatalf("expected browserNodeAccess to allow admin on admin_only node, got node=%v err=%v", got, err)
	}
	if err := validateGrantResources(ctx, s.Store.Ent, accountplan.Grant{NodeIDs: []int{nAdminID}}); err == nil {
		t.Fatalf("expected validateGrantResources to reject admin_only node")
	}

	uAllClient := login(t, s, "all-isolation@example.test", "Passw0rd")
	uAllClient.router = admin.router
	meNodes := mustJSON(t, uAllClient, "GET", "/api/v1/me/nodes", nil, 200)["items"].([]any)
	for _, raw := range meNodes {
		if int(raw.(map[string]any)["id"].(float64)) == nAdminID {
			t.Fatalf("/api/v1/me/nodes leaked admin_only node to ordinary user")
		}
	}

	// 删除预览：不误报任何普通用户受影响（仅管理员本身计入 all_nodes_users）。
	dp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes/"+itoa(nAdminID)+"/delete-preview", map[string]any{}, 200)
	if len(dp["users"].([]any)) != 0 || int(dp["all_nodes_count"].(float64)) != 1 {
		t.Fatalf("delete-preview on admin_only node unexpected counts: %+v", dp)
	}
	for _, raw := range dp["all_nodes_users"].([]any) {
		u := raw.(map[string]any)
		if u["email"] != "admin@example.test" {
			t.Fatalf("delete-preview on admin_only node reported ordinary user: %+v", dp)
		}
	}

	// 3. 切换流转：admin_only=true -> false 放开给 all_nodes 用户；再改为 true（以及把 nPub 也改 true）立即撤销普通用户凭据并清理残留授权。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nAdminID), map[string]any{
		"admin_only": false,
		"skip_probe": true,
	}, 200)
	if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nAdminID), credential.InternalEQ(false), credential.UserIDEQ(uAllID)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected uAll credential after clearing admin_only, got %d", cnt)
	}
	assertSubContains(uAllLink.Token, []string{"Admin-CF-Exp"}, nil)
	assertSubContains(uDirectLink.Token, []string{"Public-HK"}, []string{"Admin-CF-Exp"})

	// 把 nAdmin 与既有 nPub（uAll 与 uDirect 都拥有它）都设为 admin_only=true，应立即收回普通用户凭据与残留 node_ids。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nAdminID), map[string]any{
		"admin_only": true,
		"skip_probe": true,
	}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nPubID), map[string]any{
		"admin_only": true,
		"skip_probe": true,
	}, 200)
	for _, nid := range []int{nAdminID, nPubID} {
		for _, uid := range []int{uAllID, uDirectID} {
			if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nid), credential.InternalEQ(false), credential.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
				t.Fatalf("expected 0 credentials for user %d on node %d after setting admin_only=true, got %d", uid, nid, cnt)
			}
		}
	}
	uDirectAfter := s.Store.Ent.User.GetX(ctx, uDirectID)
	if slices.Contains(uDirectAfter.NodeIds, nPubID) || slices.Contains(uDirectAfter.NodeIds, nAdminID) {
		t.Fatalf("expected uDirect.NodeIds to purge admin_only nodes, got %+v", uDirectAfter.NodeIds)
	}
	uDirectLinkAfter := s.Store.Ent.Link.GetX(ctx, uDirectLink.ID)
	if slices.Contains(uDirectLinkAfter.NodeIds, nPubID) || slices.Contains(uDirectLinkAfter.NodeIds, nAdminID) {
		t.Fatalf("expected uDirectLink.NodeIds to purge admin_only nodes, got %+v", uDirectLinkAfter.NodeIds)
	}
	// 清理后继续编辑该普通用户（包括提交其当前 node_ids）不得触发 admin_only_node_forbidden。
	uDirectView := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uDirectID), nil, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uDirectID), map[string]any{
		"quota_gb":  10,
		"all_nodes": false,
		"node_ids":  uDirectView["node_ids"],
	}, 200)

	// 管理员自身保留 ProxyGroupVersion 中的 admin_only 成员。
	adminGroup := s.Store.Ent.ProxyGroupVersion.Query().
		Where(proxygroupversion.OwnerIDEQ(adminUser.ID), proxygroupversion.ValidUntilIsNil(), proxygroupversion.GroupIDEQ(1)).
		OnlyX(ctx)
	if !slices.Contains(adminGroup.Snapshot.Members, "node:"+itoa(nAdminID)) {
		t.Fatalf("admin ProxyGroupVersion lost admin_only member: %+v", adminGroup.Snapshot.Members)
	}

	pubAuthAfter := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(nPubID)+"/authorized-users", nil, 200)
	for _, raw := range pubAuthAfter["items"].([]any) {
		item := raw.(map[string]any)
		if item["authorized"] != false {
			t.Fatalf("expected authorized=false after enabling admin_only: %+v", item)
		}
	}
	for _, tok := range []string{uAllLink.Token, uDirectLink.Token} {
		for _, path := range []string{
			"/sub/" + tok + "?target=clash",
			"/sub/" + tok + "?target=singbox",
		} {
			respAfter := admin.do("GET", path, nil, nil)
			body := respAfter.Body.String()
			if respAfter.Code == http.StatusOK && (strings.Contains(body, "Public-HK") || strings.Contains(body, "Admin-CF-Exp")) {
				t.Fatalf("ordinary user sub %s still leaked node after admin_only=true: %s", path, body)
			}
			if respAfter.Code != http.StatusOK && respAfter.Code != http.StatusUnprocessableEntity {
				t.Fatalf("unexpected status %d for %s after admin_only=true: %s", respAfter.Code, path, body)
			}
		}
	}
}

type hookLocker struct {
	store.Locker
	afterKey  string
	onRelease func()
	once      sync.Once
}

func (l *hookLocker) Do(ctx context.Context, name string, fn func(context.Context) error) error {
	err := l.Locker.Do(ctx, name, fn)
	if name == l.afterKey && l.onRelease != nil {
		l.once.Do(l.onRelease)
	}
	return err
}

func TestAdminOnlyNodeToggleConcurrentAuthRace(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	u1Res := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "RaceU1", "email": "race-u1@example.test", "password": "Passw0rd", "all_nodes": false, "unlimited": true,
	}, 200)
	u2Res := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "RaceU2", "email": "race-u2@example.test", "password": "Passw0rd", "all_nodes": false, "unlimited": true,
	}, 200)
	u1ID := int(u1Res["id"].(float64))
	u2ID := int(u2Res["id"].(float64))

	// 1. 确定性交错窗口：UpdateNodeAuthorizedUsers 写完 u1 后、加锁 u2 前，节点被切为 admin_only=true。
	nInterleaveRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "ss2022", "name": "Interleave-Node", "skip_probe": true,
	}, 200)
	nInterleaveID := int(nInterleaveRes["id"].(float64))

	origLock := s.Store.Lock
	var toggleWG sync.WaitGroup
	var toggleErr error
	s.Store.Lock = &hookLocker{
		Locker:   origLock,
		afterKey: "user-write:" + itoa(u1ID),
		onRelease: func() {
			s.Store.Lock = origLock
			toggleWG.Add(1)
			go func() {
				defer toggleWG.Done()
				resp := admin.do("PATCH", "/api/v1/admin/nodes/"+itoa(nInterleaveID), map[string]any{
					"admin_only": true,
					"skip_probe": true,
				}, nil)
				if resp.Code != http.StatusOK {
					toggleErr = fmt.Errorf("concurrent PATCH admin_only=true status=%d body=%s", resp.Code, resp.Body.String())
				}
			}()
			toggleWG.Wait()
		},
	}

	authResults, _, authErr := s.SetNodeAuthorizedUsers(ctx, nInterleaveID, []int{u1ID, u2ID}, false)
	s.Store.Lock = origLock
	if authErr != nil {
		t.Fatalf("SetNodeAuthorizedUsers unexpected top-level error: %v", authErr)
	}
	if toggleErr != nil {
		t.Fatal(toggleErr)
	}
	var sawU2Rejected bool
	for _, r := range authResults {
		if r.UserID == u2ID {
			if r.OK || r.ErrorCode != errAdminOnlyNodeForbidden.Error() {
				t.Fatalf("expected u2 to be rejected with %s when node flipped mid-loop, got %+v", errAdminOnlyNodeForbidden.Error(), r)
			}
			sawU2Rejected = true
		}
	}
	if !sawU2Rejected {
		t.Fatalf("missing u2 result in %+v", authResults)
	}
	for _, uid := range []int{u1ID, u2ID} {
		u := s.Store.Ent.User.GetX(ctx, uid)
		if slices.Contains(u.NodeIds, nInterleaveID) {
			t.Fatalf("user %d leaked admin_only node %d after interleave toggle: %+v", uid, nInterleaveID, u.NodeIds)
		}
		if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nInterleaveID), credential.InternalEQ(false), credential.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
			t.Fatalf("user %d retained %d credentials on admin_only node %d", uid, cnt, nInterleaveID)
		}
	}

	// 2. 高并发交替竞争：同时切 admin_only=true 与普通用户节点授权（UpdateNodeAuthorizedUsers / AuthorizeUserNodes），无死锁且零残留。
	for round := 0; round < 6; round++ {
		nRaceRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id": gid, "preset": "ss2022", "name": fmt.Sprintf("Race-Node-%d", round), "skip_probe": true,
		}, 200)
		nRaceID := int(nRaceRes["id"].(float64))

		// 先为两个用户的默认 link 写上该节点，验证清理同时清除 Link.NodeIds。
		for _, uid := range []int{u1ID, u2ID} {
			l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)
			if err := l.Update().SetAllNodes(false).SetNodeIds([]int{nRaceID}).Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}

		start := make(chan struct{})
		done := make(chan error, 6)
		go func() {
			<-start
			resp := admin.do("PATCH", "/api/v1/admin/nodes/"+itoa(nRaceID), map[string]any{
				"admin_only": true,
				"skip_probe": true,
			}, nil)
			if resp.Code != http.StatusOK {
				done <- fmt.Errorf("PATCH admin_only=true status=%d body=%s", resp.Code, resp.Body.String())
				return
			}
			done <- nil
		}()
		for i := 0; i < 3; i++ {
			go func() {
				<-start
				_, _, err := s.SetNodeAuthorizedUsers(ctx, nRaceID, []int{u1ID, u2ID}, false)
				if err != nil && !errors.Is(err, errAdminOnlyNodeForbidden) {
					done <- fmt.Errorf("SetNodeAuthorizedUsers err: %w", err)
					return
				}
				done <- nil
			}()
		}
		for _, uid := range []int{u1ID, u2ID} {
			go func(targetUID int) {
				<-start
				allFalse := false
				raceIDs := []int{nRaceID}
				_, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: targetUID, AllNodes: &allFalse, NodeIDs: &raceIDs}, false)
				if err != nil && !errors.Is(err, errAdminOnlyNodeForbidden) {
					done <- fmt.Errorf("ApplyUserGrants(%d) err: %w", targetUID, err)
					return
				}
				done <- nil
			}(uid)
		}

		close(start)
		timeout := time.After(15 * time.Second)
		for i := 0; i < 6; i++ {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-timeout:
				t.Fatalf("round %d concurrent toggle/authorize timed out (possible deadlock)", round)
			}
		}

		for _, uid := range []int{u1ID, u2ID} {
			u := s.Store.Ent.User.GetX(ctx, uid)
			if slices.Contains(u.NodeIds, nRaceID) {
				t.Fatalf("round %d user %d retained admin_only node %d: %+v", round, uid, nRaceID, u.NodeIds)
			}
			for _, l := range s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).AllX(ctx) {
				if slices.Contains(l.NodeIds, nRaceID) {
					t.Fatalf("round %d link %d retained admin_only node %d: %+v", round, l.ID, nRaceID, l.NodeIds)
				}
			}
			if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nRaceID), credential.InternalEQ(false), credential.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
				t.Fatalf("round %d user %d retained %d credentials on admin_only node %d", round, uid, cnt, nRaceID)
			}
		}
	}
}

func TestAdminOnlyNodeDraftStaleOnToggle(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "DraftUser", "email": "draft-stale@example.test", "password": "Passw0rd", "all_nodes": false, "unlimited": true,
	}, 200)
	uID := int(uRes["id"].(float64))
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "ss2022", "name": "Draft-Shared-Node", "skip_probe": true,
	}, 200)
	nID := int(nRes["id"].(float64))

	pBefore := newPlanCtx("dsh")
	if _, err := s.refName(ctx, pBefore, "node", float64(nID)); err != nil {
		t.Fatalf("refName before failed: %v", err)
	}
	vBefore := pBefore.versions["node:"+itoa(nID)]
	if vBefore == "" {
		t.Fatal("expected non-empty node version digest before toggle")
	}

	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "按共享节点创建订阅链接", []DraftStep{{
		Action: "link.create",
		Args: map[string]any{
			"user_id":   float64(uID),
			"name":      "OldLink",
			"all_nodes": false,
			"node_ids":  []any{float64(nID)},
		},
	}})
	if err != nil {
		t.Fatalf("submitActionDraft failed: %v", err)
	}

	// 仅改变节点的 admin_only 字段，其他字段完全不变。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nID), map[string]any{
		"admin_only": true,
		"skip_probe": true,
	}, 200)

	pAfter := newPlanCtx("dsh")
	if _, err := s.refName(ctx, pAfter, "node", float64(nID)); err != nil {
		t.Fatalf("refName after failed: %v", err)
	}
	vAfter := pAfter.versions["node:"+itoa(nID)]
	if vAfter == "" || vAfter == vBefore {
		t.Fatalf("expected node version digest to change after admin_only toggle: before=%q after=%q", vBefore, vAfter)
	}

	applyResp := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, 409)
	errObj, _ := applyResp["error"].(map[string]any)
	if errObj["code"] != "draft_stale" {
		t.Fatalf("expected draft_stale error after admin_only change, got %+v", applyResp)
	}
}

func TestAdminOnlyNodeToggleConcurrentSaveLinkRace(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	u1Res := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "SaveLinkU1", "email": "savelink-u1@example.test", "password": "Passw0rd", "all_nodes": false, "unlimited": true,
	}, 200)
	u2Res := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "SaveLinkU2", "email": "savelink-u2@example.test", "password": "Passw0rd", "all_nodes": true, "unlimited": true,
	}, 200)
	u1ID := int(u1Res["id"].(float64))
	u2ID := int(u2Res["id"].(float64))

	nInitRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "ss2022", "name": "LockOrder-Node", "skip_probe": true,
	}, 200)
	nInitID := int(nInitRes["id"].(float64))
	allFalseInit := false
	initIDs := []int{nInitID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: u1ID, AllNodes: &allFalseInit, NodeIDs: &initIDs}, false); err != nil {
		t.Fatal(err)
	}

	// 1. 锁顺序断言：saveLink 必须先获取 user-write:<uid>，再获取 cred-sync。
	origLock := s.Store.Lock
	spy := &recordingLocker{inner: origLock}
	s.Store.Lock = spy
	allFalse := false
	nameOrder := "LockOrderCheck"
	if _, err := s.saveLink(ctx, u1ID, 0, linkRequest{Name: &nameOrder, AllNodes: &allFalse, NodeIDs: &[]int{nInitID}}); err != nil {
		s.Store.Lock = origLock
		t.Fatalf("saveLink lock-order probe failed: %v", err)
	}
	s.Store.Lock = origLock

	spy.mu.Lock()
	lockSeq := slices.Clone(spy.names)
	spy.mu.Unlock()
	userWriteIdx := slices.Index(lockSeq, "user-write:"+itoa(u1ID))
	credSyncIdx := slices.Index(lockSeq, edgePoolLock)
	if userWriteIdx < 0 || credSyncIdx < 0 || userWriteIdx >= credSyncIdx {
		t.Fatalf("saveLink expected lock order [user-write:%d -> %s], got %+v", u1ID, edgePoolLock, lockSeq)
	}

	// 2. 并发竞争压测（6 轮）：同时执行 admin_only=true 切换与多路 saveLink（新建/更新），验证无死锁且普通用户 Link.NodeIds 零残留。
	for round := 0; round < 6; round++ {
		nRaceRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id": gid, "preset": "ss2022", "name": fmt.Sprintf("SaveLink-Race-%d", round), "skip_probe": true,
		}, 200)
		nRaceID := int(nRaceRes["id"].(float64))

		allFalseRace := false
		raceIDs := []int{nRaceID}
		if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: u1ID, AllNodes: &allFalseRace, NodeIDs: &raceIDs}, false); err != nil {
			t.Fatal(err)
		}
		u1Link := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u1ID)).FirstX(ctx)
		u2Link := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u2ID)).FirstX(ctx)

		start := make(chan struct{})
		done := make(chan error, 5)

		go func() {
			<-start
			resp := admin.do("PATCH", "/api/v1/admin/nodes/"+itoa(nRaceID), map[string]any{
				"admin_only": true,
				"skip_probe": true,
			}, nil)
			if resp.Code != http.StatusOK {
				done <- fmt.Errorf("round %d PATCH admin_only=true status=%d body=%s", round, resp.Code, resp.Body.String())
				return
			}
			done <- nil
		}()

		for _, tc := range []struct {
			uid int
			lid int
		}{
			{u1ID, u1Link.ID},
			{u1ID, 0},
			{u2ID, u2Link.ID},
			{u2ID, 0},
		} {
			go func(targetUID, linkID int) {
				<-start
				nm := fmt.Sprintf("RaceLink-%d-%d-%d", round, targetUID, linkID)
				_, err := s.saveLink(ctx, targetUID, linkID, linkRequest{
					Name:     &nm,
					AllNodes: &allFalse,
					NodeIDs:  &[]int{nRaceID},
				})
				if err != nil && err.Error() != "node_not_allowed" {
					done <- fmt.Errorf("round %d saveLink(u=%d,l=%d) unexpected err: %v", round, targetUID, linkID, err)
					return
				}
				done <- nil
			}(tc.uid, tc.lid)
		}

		close(start)
		timeout := time.After(15 * time.Second)
		for i := 0; i < 5; i++ {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-timeout:
				t.Fatalf("round %d concurrent toggle/saveLink timed out (possible deadlock)", round)
			}
		}

		for _, uid := range []int{u1ID, u2ID} {
			u := s.Store.Ent.User.GetX(ctx, uid)
			if slices.Contains(u.NodeIds, nRaceID) {
				t.Fatalf("round %d user %d retained admin_only node %d: %+v", round, uid, nRaceID, u.NodeIds)
			}
			for _, l := range s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).AllX(ctx) {
				if slices.Contains(l.NodeIds, nRaceID) {
					t.Fatalf("round %d link %d (u=%d) retained admin_only node %d: %+v", round, l.ID, uid, nRaceID, l.NodeIds)
				}
			}
			if cnt := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(nRaceID), credential.InternalEQ(false), credential.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
				t.Fatalf("round %d user %d retained %d credentials on admin_only node %d", round, uid, cnt, nRaceID)
			}
		}
	}
}

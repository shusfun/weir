package center

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/packages/contracts"
)

func mountDeletePreviewForTest(s *Server, r *gin.Engine) {
	for _, ri := range r.Routes() {
		if ri.Method == "POST" && ri.Path == "/api/v1/admin/nodes/:id/delete-preview" {
			return
		}
	}
	admin := r.Group("/api/v1/admin", s.authenticate, s.auditProxyDenied, requireAdmin)
	s.deletePreviewRoutes(admin)
}

func TestNodeDeletePreviewImpactBlockingAndTokenVerification(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	mountDeletePreviewForTest(s, admin.router)
	ctx := t.Context()
	gid := int(fg.id)

	exDirect, err := s.directExit(ctx, s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	n1 := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(exDirect.ID).
		SetName("Node-Preview-1").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(33001).
		SaveX(ctx)
	n2 := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(exDirect.ID).
		SetName("Node-Keep-2").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(33002).
		SaveX(ctx)

	// 用户 1：显式授权 n1，且配置两个策略分组（一个仅含 n1 将被删除，一个含 n1+n2 保留）。
	uExplicit := s.Store.Ent.User.Create().
		SetEmail("explicit@example.test").
		SetName("ExplicitUser").
		SetPasswordHash("x").
		SetAllNodes(false).
		SetNodeIds([]int{n1.ID}).
		SetProxyPolicy(mustPolicyMap(t, contracts.ProxyPolicy{
			Version: 3,
			Groups: []contracts.ProxyGroup{
				{ID: 1, Name: "OnlyN1", Kind: "select", Members: []string{"node:" + itoa(n1.ID)}, IntervalSeconds: 60},
				{ID: 2, Name: "SharedGroup", Kind: "url-test", Members: []string{"node:" + itoa(n1.ID), "node:" + itoa(n2.ID)}, IntervalSeconds: 60},
			},
		})).
		SaveX(ctx)
	// 用户 2：all_nodes = true。
	s.Store.Ent.User.Create().
		SetEmail("allnodes@example.test").
		SetName("AllNodesUser").
		SetPasswordHash("x").
		SetAllNodes(true).
		SaveX(ctx)

	// 链式代理以 n1 为入口 + 路由引用 n1 + 另一个出口将 n1 作为 exit_node_id 导致阻塞。
	userExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uExplicit.ID).
		SetKind(entexit.KindSocks5).
		SetAddress("203.0.113.40").
		SetPort(1080).
		SetTag("u-chain-exit").
		SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().
		SetUserID(uExplicit.ID).
		SetEntryNodeID(n1.ID).
		SetName("ChainViaN1").
		SetExitID(userExit.ID).
		SaveX(ctx)
	s.Store.Ent.Route.Create().
		SetGateID(gid).
		SetNodeID(n1.ID).
		SetExitID(exDirect.ID).
		SetDomain("domain:example.test").
		SaveX(ctx)
	blockingExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindNode).
		SetExitNodeID(n1.ID).
		SetRemark("BlockedByExit").
		SetTag("node-exit-ref").
		SaveX(ctx)

	// 权限与 404 检查。
	_ = mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "nonadmin-dp@example.test", "password": "Passw0rd"}, 200)
	nonAdmin := login(t, s, "nonadmin-dp@example.test", "Passw0rd")
	nonAdmin.router = admin.router
	mustJSON(t, nonAdmin, "POST", "/api/v1/admin/nodes/"+itoa(n1.ID)+"/delete-preview", map[string]any{}, 403)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes/999999/delete-preview", map[string]any{}, 404)

	preview := mustJSON(t, admin, "POST", "/api/v1/admin/nodes/"+itoa(n1.ID)+"/delete-preview", map[string]any{}, 200)
	if preview["kind"] != "node" || preview["blocked"] != true {
		t.Fatalf("expected blocked node preview, got %v", preview)
	}
	if len(preview["blocking_exits"].([]any)) != 1 || int(preview["blocking_exits"].([]any)[0].(map[string]any)["id"].(float64)) != blockingExit.ID {
		t.Fatalf("unexpected blocking_exits: %v", preview["blocking_exits"])
	}
	if len(preview["users"].([]any)) != 1 || int(preview["users"].([]any)[0].(map[string]any)["id"].(float64)) != uExplicit.ID {
		t.Fatalf("unexpected explicit users: %v", preview["users"])
	}
	if int(preview["all_nodes_count"].(float64)) < 1 || !strings.Contains(preview["all_nodes_note"].(string), "全部节点") {
		t.Fatalf("expected all_nodes info, got count=%v note=%v", preview["all_nodes_count"], preview["all_nodes_note"])
	}
	if len(preview["chains"].([]any)) != 1 || int(preview["chains"].([]any)[0].(map[string]any)["id"].(float64)) != ch.ID {
		t.Fatalf("unexpected chains: %v", preview["chains"])
	}
	if len(preview["routes"].([]any)) != 1 {
		t.Fatalf("unexpected routes: %v", preview["routes"])
	}
	pgs := preview["policy_groups"].([]any)
	if len(pgs) != 2 {
		t.Fatalf("unexpected policy_groups: %v", pgs)
	}
	for _, raw := range pgs {
		m := raw.(map[string]any)
		switch m["group_name"] {
		case "OnlyN1":
			if m["will_delete"] != true {
				t.Fatalf("OnlyN1 should have will_delete=true: %v", m)
			}
		case "SharedGroup":
			if m["will_delete"] != false {
				t.Fatalf("SharedGroup should have will_delete=false: %v", m)
			}
		default:
			t.Fatalf("unexpected group: %v", m)
		}
	}

	// verifyDeletePreviewToken：正常通过、错 kind/id 失败、状态漂移失败。
	token := preview["preview_token"].(string)
	fp := preview["fingerprint"].(string)
	if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindNode, n1.ID, token, fp); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindSource, n1.ID, token, fp); err == nil {
		t.Fatal("wrong kind accepted")
	}
	if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindNode, n2.ID, token, fp); err == nil {
		t.Fatal("wrong id accepted")
	}
	if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindNode, n1.ID, "", fp); err == nil {
		t.Fatal("empty token accepted")
	}
	if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindNode, n1.ID, "tampered", fp); err == nil {
		t.Fatal("tampered token accepted")
	}

	// 解除 blockingExit，触发状态漂移 -> 旧 token 必须失效。
	s.Store.Ent.Exit.DeleteOneID(blockingExit.ID).ExecX(ctx)
	newFP, err := s.nodeDeleteFingerprint(ctx, n1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if newFP == fp {
		t.Fatal("fingerprint did not change after removing blocking exit")
	}
	if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindNode, n1.ID, token, newFP); err == nil {
		t.Fatal("stale token must be rejected after drift")
	}
}

func TestSubSourceDeletePreviewAndDeleteTokenVerification(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	mountDeletePreviewForTest(s, admin.router)
	ctx := t.Context()
	gid := int(fg.id)

	src := s.Store.Ent.SubSource.Create().SetName("Airport-X").SetURL("https://example.test/sub").SetEnabled(true).SaveX(ctx)
	srcUnused := s.Store.Ent.SubSource.Create().SetName("Airport-Unused").SetURL("https://example.test/unused").SetEnabled(true).SaveX(ctx)

	profExplicit := s.Store.Ent.SubProfile.Create().SetName("ExplicitGroup").SetSourceIds([]int{src.ID}).SetEnabled(true).SaveX(ctx)
	profAll := s.Store.Ent.SubProfile.Create().SetName("AllSourcesGroup").SetAllSources(true).SetEnabled(true).SaveX(ctx)
	_ = profExplicit
	_ = profAll

	// 创建引用 src 的 source 出口及其级联节点/链式代理/路由/策略分组。
	srcMap, err := sourceSpec{SourceID: src.ID, Mode: "filter", Match: "HK"}.toMap()
	if err != nil {
		t.Fatal(err)
	}
	srcExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSource).
		SetRemark("SourceExit-X").
		SetTag("src-exit-x").
		SetSource(srcMap).
		SaveX(ctx)
	nodeUsingSrc := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(srcExit.ID).
		SetName("Node-Via-Source").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(33101).
		SaveX(ctx)
	u := s.Store.Ent.User.Create().
		SetEmail("src-policy@example.test").
		SetPasswordHash("x").
		SetAllNodes(true).
		SetProxyPolicy(mustPolicyMap(t, contracts.ProxyPolicy{
			Version: 3,
			Groups: []contracts.ProxyGroup{
				{ID: 1, Name: "ViaSourceGroup", Kind: "select", Members: []string{"node:" + itoa(nodeUsingSrc.ID)}, IntervalSeconds: 60},
			},
		})).
		SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().
		SetUserID(u.ID).
		SetEntryNodeID(nodeUsingSrc.ID).
		SetName("ChainViaSource").
		SetExitID(srcExit.ID).
		SaveX(ctx)
	s.Store.Ent.Route.Create().
		SetGateID(gid).
		SetNodeID(nodeUsingSrc.ID).
		SetExitID(srcExit.ID).
		SetDomain("domain:src.test").
		SaveX(ctx)

	preview := mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/subscriptions/sources/%d/delete-preview", src.ID), map[string]any{}, 200)
	if preview["kind"] != "source" || preview["blocked"] != true {
		t.Fatalf("unexpected source preview: %v", preview)
	}
	if len(preview["exits"].([]any)) != 1 || int(preview["exits"].([]any)[0].(map[string]any)["id"].(float64)) != srcExit.ID {
		t.Fatalf("unexpected exits: %v", preview["exits"])
	}
	if len(preview["profiles"].([]any)) != 2 {
		t.Fatalf("unexpected profiles: %v", preview["profiles"])
	}
	if len(preview["nodes"].([]any)) != 1 || int(preview["nodes"].([]any)[0].(map[string]any)["id"].(float64)) != nodeUsingSrc.ID {
		t.Fatalf("unexpected nodes: %v", preview["nodes"])
	}
	if len(preview["chains"].([]any)) != 1 || int(preview["chains"].([]any)[0].(map[string]any)["id"].(float64)) != ch.ID {
		t.Fatalf("unexpected chains: %v", preview["chains"])
	}
	if len(preview["routes"].([]any)) != 1 {
		t.Fatalf("unexpected routes: %v", preview["routes"])
	}
	if len(preview["policy_groups"].([]any)) != 1 || preview["policy_groups"].([]any)[0].(map[string]any)["group_name"] != "ViaSourceGroup" {
		t.Fatalf("unexpected policy_groups: %v", preview["policy_groups"])
	}

	// 验证 subscriptions.go 的 preview_token 防漂移校验（传入即严验，不传保持兼容）。
	unusedPreview := mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/subscriptions/sources/%d/delete-preview", srcUnused.ID), map[string]any{}, 200)
	if unusedPreview["blocked"] != false {
		t.Fatalf("unused source preview should not be blocked: %v", unusedPreview)
	}
	staleToken := unusedPreview["preview_token"].(string)

	// 制造状态漂移：把 srcUnused 加入 profExplicit。
	mustJSON(t, admin, "PATCH", fmt.Sprintf("/api/v1/admin/subscriptions/profiles/%d", profExplicit.ID), map[string]any{
		"source_ids": []int{src.ID, srcUnused.ID},
	}, 200)

	// 用旧 token 删除必须返回 409 delete_preview_stale，且订阅源仍然存在。
	mustJSON(t, admin, "DELETE", fmt.Sprintf("/api/v1/admin/subscriptions/sources/%d", srcUnused.ID), map[string]any{
		"preview_token": staleToken,
	}, 409)
	if _, err := s.Store.Ent.SubSource.Get(ctx, srcUnused.ID); err != nil {
		t.Fatalf("source should not be deleted with stale token: %v", err)
	}

	// 重新预览并携带新 token 删除 -> 204 成功。
	freshPreview := mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/subscriptions/sources/%d/delete-preview", srcUnused.ID), map[string]any{}, 200)
	mustJSON(t, admin, "DELETE", fmt.Sprintf("/api/v1/admin/subscriptions/sources/%d", srcUnused.ID), map[string]any{
		"preview_token": freshPreview["preview_token"],
	}, 204)
	if _, err := s.Store.Ent.SubSource.Get(ctx, srcUnused.ID); err == nil {
		t.Fatal("source should have been deleted")
	}

	// 不存在订阅源返回 404。
	mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/sources/999999/delete-preview", map[string]any{}, 404)
}

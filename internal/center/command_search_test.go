package center

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func mountCommandSearchForTest(s *Server, r *gin.Engine) {
	for _, ri := range r.Routes() {
		if ri.Method == "GET" && ri.Path == "/api/v1/search" {
			return
		}
	}
	auth := r.Group("/api/v1", s.authenticate)
	s.searchRoutes(auth)
}

func searchGroupByKind(res map[string]any, kind string) map[string]any {
	groups, _ := res["groups"].([]any)
	for _, raw := range groups {
		g := raw.(map[string]any)
		if g["kind"] == kind {
			return g
		}
	}
	return nil
}

func TestCommandSearchAdminAndStatusKeywords(t *testing.T) {
	parallelTest(t)
	s, admin, fg1 := setupGate(t)
	mountCommandSearchForTest(s, admin.router)
	ctx := t.Context()

	// Gate 1: 在线，配置服务商、到期告警、流量告警。
	soon := time.Now().In(time.Local).AddDate(0, 0, 2).Format("2006-01-02")
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(fg1.id)), map[string]any{
		"public_host":   "203.0.113.10",
		"provider_name": "BandwagonHost",
		"expires_at":    soon,
		"billing_note":  "SECRET_BILLING_NOTE",
	}, 200)
	now := time.Now().UTC()
	start, next := networkPeriod(now, 1)
	s.Store.Ent.Resource.Create().SetKind(gateTrafficConfigKind).SetKey(itoa(int(fg1.id))).
		SetData(mustToMap(t, gateTrafficSettings{Quota: 1000, Mode: "sum", ResetDay: 1})).ExecX(ctx)
	s.Store.Ent.Resource.Create().SetKind(gateTrafficKind).SetKey(itoa(int(fg1.id))).
		SetData(mustToMap(t, gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: 850})).ExecX(ctx)

	// Gate 2: 离线且应用失败（异常）。
	fg2 := pairFakeGate(t, admin)
	staleAt := time.Now().Add(-10 * time.Minute)
	s.Store.Ent.Gate.UpdateOneID(int(fg2.id)).
		SetName("Tokyo-Edge").
		SetPublicHost("198.51.100.77").
		SetLastSeenAt(staleAt).
		SetConfigRevision(5).
		SetAppliedRevision(4).
		SetFailedRevision(5).
		ExecX(ctx)

	// 节点 + 落地代理 + CF 优选入口池 + 订阅组 + 用户。
	exDirect, err := s.directExit(ctx, s.Store.Ent, int(fg1.id))
	if err != nil {
		t.Fatal(err)
	}
	n1 := s.Store.Ent.Node.Create().
		SetGateID(int(fg1.id)).
		SetExitID(exDirect.ID).
		SetName("HK-VLESS-Home").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(32001).
		SetTags([]string{"家宽", "低延迟"}).
		SaveX(ctx)

	// 再加 9 个同名节点测试每组上限 8 条。
	for i := 0; i < 9; i++ {
		s.Store.Ent.Node.Create().
			SetGateID(int(fg1.id)).
			SetExitID(exDirect.ID).
			SetName(fmt.Sprintf("HK-Batch-%02d", i)).
			SetKernel("xray").
			SetProtocol("vless").
			SetPort(32100 + i).
			SaveX(ctx)
	}

	s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("SG-Relay-Exit").
		SetAddress("198.51.100.20").
		SetPort(1080).
		SetPassword("EXIT_SECRET_PW").
		SetTag("sg-relay").
		SetEnabled(false).
		SaveX(ctx)

	asiaPool := s.Store.Ent.EdgePool.Create().
		SetName("CF-Asia-Pool").
		SaveX(ctx)
	s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(asiaPool.ID).
		SetCode("0000e001").
		SetAddr("198.51.100.88").
		SetLabel("Osaka-CF").
		SetState(edgecandidate.StateActive).
		SaveX(ctx)

	s.Store.Ent.SubProfile.Create().
		SetName("日常订阅组").
		SetEnabled(true).
		SaveX(ctx)

	expiredAt := time.Now().Add(-24 * time.Hour)
	s.Store.Ent.User.Create().
		SetEmail("alice@example.test").
		SetName("Alice").
		SetPasswordHash("HASH_DO_NOT_LEAK").
		SetExpiresAt(expiredAt).
		SetNodeIds([]int{n1.ID}).
		SaveX(ctx)
	s.Store.Ent.User.Create().
		SetEmail("bob@example.test").
		SetName("Bob").
		SetPasswordHash("HASH_DO_NOT_LEAK").
		SetQuota(1000).
		SetUsed(1000).
		SaveX(ctx)

	// 空查询返回空分组。
	empty := mustJSON(t, admin, "GET", "/api/v1/search?q=", nil, 200)
	if len(empty["groups"].([]any)) != 0 {
		t.Fatalf("empty query should return empty groups: %v", empty)
	}

	// 按各实体特征搜索。
	for _, tc := range []struct {
		query string
		kind  string
		want  string
		href  string
	}{
		{"BandwagonHost", "gate", "HK-1", "/gates?gate=" + itoa(int(fg1.id))},
		{"203.0.113.10", "gate", "HK-1", "/gates?gate=" + itoa(int(fg1.id))},
		{"家宽", "node", "HK-VLESS-Home", "/gates?node=" + itoa(n1.ID)},
		{"alice@example.test", "user", "Alice", "/users?user="},
		{"SG-Relay-Exit", "exit", "SG-Relay-Exit", "/proxies?exit="},
		{"198.51.100.20", "exit", "SG-Relay-Exit", "/proxies?exit="},
		{"Osaka-CF", "edge_pool", "CF-Asia-Pool", "/edge-pools?pool=" + itoa(asiaPool.ID)},
		{"日常订阅组", "profile", "日常订阅组", "/subscriptions?tab=profiles&profile_detail="},
	} {
		res := mustJSON(t, admin, "GET", "/api/v1/search?q="+tc.query, nil, 200)
		g := searchGroupByKind(res, tc.kind)
		if g == nil {
			t.Fatalf("query %q missing group %s: %v", tc.query, tc.kind, res)
		}
		if !strings.Contains(jsonText(g["items"]), tc.want) {
			t.Fatalf("query %q group %s missing %q: %v", tc.query, tc.kind, tc.want, g)
		}
		var sawHref bool
		for _, raw := range g["items"].([]any) {
			if m := raw.(map[string]any); strings.Contains(m["href"].(string), tc.href) {
				sawHref = true
				break
			}
		}
		if !sawHref {
			t.Fatalf("query %q group %s missing canonical href %q: %v", tc.query, tc.kind, tc.href, g)
		}
	}

	// 状态关键词匹配：离线 / 异常 / 到期 / 流量。
	offlineRes := mustJSON(t, admin, "GET", "/api/v1/search?q=离线", nil, 200)
	if !strings.Contains(jsonText(searchGroupByKind(offlineRes, "gate")), "Tokyo-Edge") {
		t.Fatalf("offline search missing Tokyo-Edge: %v", offlineRes)
	}
	abnormalRes := mustJSON(t, admin, "GET", "/api/v1/search?q=异常", nil, 200)
	if !strings.Contains(jsonText(searchGroupByKind(abnormalRes, "gate")), "Tokyo-Edge") ||
		!strings.Contains(jsonText(searchGroupByKind(abnormalRes, "exit")), "SG-Relay-Exit") {
		t.Fatalf("abnormal search missing expected items: %v", abnormalRes)
	}
	expiryRes := mustJSON(t, admin, "GET", "/api/v1/search?q=到期", nil, 200)
	if !strings.Contains(jsonText(searchGroupByKind(expiryRes, "gate")), "HK-1") ||
		!strings.Contains(jsonText(searchGroupByKind(expiryRes, "user")), "Alice") {
		t.Fatalf("expiry search missing gate/user: %v", expiryRes)
	}
	trafficRes := mustJSON(t, admin, "GET", "/api/v1/search?q=流量", nil, 200)
	if !strings.Contains(jsonText(searchGroupByKind(trafficRes, "gate")), "HK-1") ||
		!strings.Contains(jsonText(searchGroupByKind(trafficRes, "user")), "Bob") {
		t.Fatalf("traffic search missing gate/user: %v", trafficRes)
	}

	// 脏参校验：超长 q、非法 limit。
	mustJSON(t, admin, "GET", "/api/v1/search?q="+strings.Repeat("a", 201), nil, 400)
	for _, bad := range []string{"0", "-1", "51", "abc"} {
		mustJSON(t, admin, "GET", "/api/v1/search?q=vless&limit="+bad, nil, 400)
	}
	limRes := mustJSON(t, admin, "GET", "/api/v1/search?q=vless&limit=2", nil, 200)
	if lg := searchGroupByKind(limRes, "node"); lg == nil || len(lg["items"].([]any)) != 2 {
		t.Fatalf("expected limit=2 node items, got %v", lg)
	}

	// 验证每组最多 8 条上限 & 不泄露敏感信息。
	batchRes := mustJSON(t, admin, "GET", "/api/v1/search?q=vless", nil, 200)
	nodeGroup := searchGroupByKind(batchRes, "node")
	if nodeGroup == nil || len(nodeGroup["items"].([]any)) != maxSearchGroupItems {
		t.Fatalf("expected capped %d items, got %v", maxSearchGroupItems, nodeGroup)
	}
	// 验证 ref 字段严格复用 objectRef 与 profile 类型名。
	profRes := mustJSON(t, admin, "GET", "/api/v1/search?q=日常订阅组", nil, 200)
	if pg := searchGroupByKind(profRes, "profile"); pg == nil {
		t.Fatalf("expected profile group, got %v", profRes)
	} else {
		first := pg["items"].([]any)[0].(map[string]any)
		ref := first["ref"].(map[string]any)
		if ref["type"] != "profile" || ref["name"] != "日常订阅组" {
			t.Fatalf("unexpected profile ref: %v", ref)
		}
	}
	// 管理员新增 link / chain / route 检索。
	uAliceRow := s.Store.Ent.User.Query().AllX(ctx)[0]
	s.Store.Ent.Link.Create().SetUserID(uAliceRow.ID).SetName("AdminFindLink").SetToken("tok-admin-find-secret").SaveX(ctx)
	ownEx := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetOwnerUserID(uAliceRow.ID).SetRemark("AdminFindExit").SetAddress("198.51.100.41").SetPort(1080).SetTag("af-ex").SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(uAliceRow.ID).SetEntryNodeID(n1.ID).SetExitID(ownEx.ID).SetName("AdminFindChain").SaveX(ctx)
	s.Store.Ent.Route.Create().SetGateID(int(fg1.id)).SetExitID(exDirect.ID).SetDomain("findroute.example").SetPriority(5).SaveX(ctx)
	for _, tc := range []struct{ q, kind string }{
		{"AdminFindLink", "link"},
		{"AdminFindChain", "chain"},
		{"findroute.example", "route"},
	} {
		r := mustJSON(t, admin, "GET", "/api/v1/search?q="+tc.q, nil, 200)
		if searchGroupByKind(r, tc.kind) == nil {
			t.Fatalf("admin search %q missing group %s: %v", tc.q, tc.kind, r)
		}
	}
	rawAll := jsonText(batchRes) + jsonText(abnormalRes)
	for _, secret := range []string{"SECRET_BILLING_NOTE", "EXIT_SECRET_PW", "HASH_DO_NOT_LEAK"} {
		if strings.Contains(rawAll, secret) {
			t.Fatalf("search leaked secret %s", secret)
		}
	}

	// cleanup resource unused import check
	_ = resource.FieldKind
}

func TestCommandSearchRegularUserStrictIsolation(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	mountCommandSearchForTest(s, admin.router)
	ctx := t.Context()

	exDirect, err := s.directExit(ctx, s.Store.Ent, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	nAllowed := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(exDirect.ID).
		SetName("Allowed-HK-Node").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(32201).
		SaveX(ctx)
	nDenied := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(exDirect.ID).
		SetName("Secret-Admin-Node").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(32202).
		SaveX(ctx)
	nRelay := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(exDirect.ID).
		SetRole("relay").
		SetName("Secret-Relay-Node").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(32203).
		SaveX(ctx)
	_ = nDenied
	_ = nRelay

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(fg.id)), map[string]any{
		"provider_name": "AdminSecretProvider",
		"public_host":   "203.0.113.99",
	}, 200)
	s.Store.Ent.EdgePool.Create().SetName("AdminSecretPool").SaveX(ctx)
	s.Store.Ent.SubProfile.Create().SetName("AdminSecretProfile").SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetRemark("AdminSecretExit").SetAddress("198.51.100.99").SetPort(1080).SetTag("sec-exit").SaveX(ctx)

	uAlice := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":     "alice-iso@example.test",
		"password":  "Passw0rd",
		"all_nodes": false,
		"node_ids":  []int{nAllowed.ID},
	}, 200)
	uBob := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":     "bob-iso@example.test",
		"password":  "Passw0rd",
		"all_nodes": false,
		"node_ids":  []int{nDenied.ID},
	}, 200)
	aliceID := int(uAlice["id"].(float64))
	bobID := int(uBob["id"].(float64))

	s.Store.Ent.Link.Create().SetUserID(aliceID).SetName("Alice专用订阅").SetToken("tok-alice-secret-123456789").SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Link.Create().SetUserID(bobID).SetName("Bob私密订阅").SetToken("tok-bob-secret-123456789").SetEnabled(true).SaveX(ctx)
	aliceOwnExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetOwnerUserID(aliceID).SetRemark("AliceOwnExit").SetAddress("198.51.100.61").SetPort(10861).SetTag("a-own-ex").SaveX(ctx)
	bobOwnExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetOwnerUserID(bobID).SetRemark("BobOwnExit").SetAddress("198.51.100.62").SetPort(10862).SetTag("b-own-ex").SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(aliceID).SetEntryNodeID(nAllowed.ID).SetExitID(aliceOwnExit.ID).SetName("AliceOwnChain").SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(bobID).SetEntryNodeID(nDenied.ID).SetExitID(bobOwnExit.ID).SetName("BobOwnChain").SaveX(ctx)
	_ = link.FieldUserID

	alice := login(t, s, "alice-iso@example.test", "Passw0rd")
	alice.router = admin.router
	anon := &testClient{t: t, router: admin.router}
	mustJSON(t, anon, "GET", "/api/v1/search?q=Allowed", nil, 401)

	// Alice 可以搜到自己的链接和被授权的客户端节点。
	linkRes := mustJSON(t, alice, "GET", "/api/v1/search?q=Alice专用", nil, 200)
	lg := searchGroupByKind(linkRes, "link")
	if lg == nil || !strings.Contains(jsonText(lg), "Alice专用订阅") {
		t.Fatalf("alice should find own link: %v", linkRes)
	}
	if strings.Contains(jsonText(linkRes), "tok-alice-secret") {
		t.Fatalf("link token leaked in search: %v", linkRes)
	}
	if !strings.Contains(jsonText(lg), "focus=link") {
		t.Fatalf("member link search missing focus param: %v", lg)
	}

	exitRes := mustJSON(t, alice, "GET", "/api/v1/search?q=AliceOwnExit", nil, 200)
	if searchGroupByKind(exitRes, "exit") == nil {
		t.Fatalf("alice should find own exit: %v", exitRes)
	}
	if strings.Contains(jsonText(exitRes), "198.51.100.61") || strings.Contains(jsonText(exitRes), "10861") {
		t.Fatalf("member exit search leaked host/port: %v", exitRes)
	}
	chainRes := mustJSON(t, alice, "GET", "/api/v1/search?q=AliceOwnChain", nil, 200)
	if searchGroupByKind(chainRes, "chain") == nil {
		t.Fatalf("alice should find own chain: %v", chainRes)
	}

	nodeRes := mustJSON(t, alice, "GET", "/api/v1/search?q=Allowed-HK-Node", nil, 200)
	ng := searchGroupByKind(nodeRes, "node")
	if ng == nil || !strings.Contains(jsonText(ng), "Allowed-HK-Node") {
		t.Fatalf("alice should find authorized node: %v", nodeRes)
	}

	// Alice 绝不能搜到他人的链接、未授权节点、中继节点或任何管理员资源。
	for _, forbidden := range []string{
		"Bob私密订阅",
		"BobOwnExit",
		"BobOwnChain",
		"198.51.100.61",
		"198.51.100.62",
		"bob-iso@example.test",
		"Secret-Admin-Node",
		"Secret-Relay-Node",
		"AdminSecretProvider",
		"203.0.113.99",
		"AdminSecretPool",
		"AdminSecretProfile",
		"AdminSecretExit",
	} {
		res := mustJSON(t, alice, "GET", "/api/v1/search?q="+forbidden, nil, 200)
		if len(res["groups"].([]any)) != 0 {
			t.Fatalf("regular user leaked data for query %q: %v", forbidden, res)
		}
	}
}

package center

import (
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/packages/contracts"
)

func TestObjectContextMatrixAndRedaction(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	exDirect, err := s.directExit(ctx, s.Store.Ent, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	sharedExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("ADMIN_SHARED_SECRET_REMARK").
		SetAddress("203.0.113.55").
		SetPort(10808).
		SetPassword("EXIT_SECRET_PASSWORD").
		SetTag("admin-shared-ctx").
		SetEnabled(true).
		SaveX(ctx)
	nAllowed := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(sharedExit.ID).
		SetName("Node-Allowed").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(34001).
		SaveX(ctx)
	nOther := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(exDirect.ID).
		SetName("Node-Other").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(34002).
		SaveX(ctx)
	s.Store.Ent.Route.Create().
		SetGateID(int(fg.id)).
		SetExitID(sharedExit.ID).
		SetDomain("example.com").
		SetPriority(10).
		SaveX(ctx)
	pool := s.Store.Ent.EdgePool.Create().SetName("Pool-Ctx").SaveX(ctx)
	s.Store.Ent.Node.UpdateOneID(nAllowed.ID).SetEdgePoolID(pool.ID).ExecX(ctx)

	uAlice := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "ctx-alice@example.test", "password": "Passw0rd", "all_nodes": false, "node_ids": []int{nAllowed.ID}, "allow_chain": true,
	}, 200)
	uBob := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "ctx-bob@example.test", "password": "Passw0rd", "all_nodes": false, "node_ids": []int{nOther.ID}, "allow_chain": true,
	}, 200)
	aliceID := int(uAlice["id"].(float64))
	bobID := int(uBob["id"].(float64))

	aliceLink := s.Store.Ent.Link.Create().SetUserID(aliceID).SetName("Alice-Link").SetToken("tok-ctx-alice-secret").SetAllNodes(true).SaveX(ctx)
	bobLink := s.Store.Ent.Link.Create().SetUserID(bobID).SetName("Bob-Link").SetToken("tok-ctx-bob-secret").SetAllNodes(true).SaveX(ctx)
	aliceExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetOwnerUserID(aliceID).SetRemark("Alice-Exit").SetAddress("198.51.100.11").SetPort(1080).SetTag("alice-own").SaveX(ctx)
	bobExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetOwnerUserID(bobID).SetRemark("Bob-Exit").SetAddress("198.51.100.22").SetPort(1080).SetTag("bob-own").SaveX(ctx)
	aliceChain := s.Store.Ent.Chain.Create().SetUserID(aliceID).SetEntryNodeID(nAllowed.ID).SetExitID(aliceExit.ID).SetName("Alice-Chain").SaveX(ctx)
	bobChain := s.Store.Ent.Chain.Create().SetUserID(bobID).SetEntryNodeID(nOther.ID).SetExitID(bobExit.ID).SetName("Bob-Chain").SaveX(ctx)

	s.Store.Ent.ExitBinding.Create().
		SetExitID(sharedExit.ID).SetGateID(int(fg.id)).
		SetStatus(exitbinding.StatusApplied).SetDesiredDigest("d1").
		SetKind(exitbinding.KindSocks5).SetAddress("203.0.113.55").SetPort(10808).
		SetVerifiedAt(time.Now().UTC()).ExecX(ctx)

	// 制造 6 条失败审计验证 issues 最多 5 条。
	for i := 0; i < 6; i++ {
		s.Store.Ent.Audit.Create().
			SetAction("gate.update").SetTarget("node:" + itoa(nAllowed.ID)).SetResult("failed").
			SetDetail(map[string]any{"trace_id": strings.Repeat("a", 32)}).
			ExecX(ctx)
	}

	alice := login(t, s, "ctx-alice@example.test", "Passw0rd")
	alice.router = admin.router

	// 400: 未知 type / 非法 key / 非数字 ID
	for _, path := range []string{
		"/api/v1/objects/unknown_type/1/context",
		"/api/v1/objects/gate/abc/context",
		"/api/v1/objects/gate/0/context",
		"/api/v1/objects/node/bad!key/context",
	} {
		mustJSON(t, admin, "GET", path, nil, 400)
	}

	// 403: 普通用户访问管理员专属对象类型
	for _, typ := range []string{"gate", "user", "edge_pool", "route", "source", "profile", "driver", "kernel", "cert", "audit", "center", "account_plan", "access_code"} {
		mustJSON(t, alice, "GET", "/api/v1/objects/"+typ+"/1/context", nil, 403)
	}

	// 404: 普通用户访问他人对象 / 未授权节点
	for _, path := range []string{
		"/api/v1/objects/link/" + itoa(bobLink.ID) + "/context",
		"/api/v1/objects/chain/" + itoa(bobChain.ID) + "/context",
		"/api/v1/objects/exit/" + itoa(bobExit.ID) + "/context",
		"/api/v1/objects/node/" + itoa(nOther.ID) + "/context",
	} {
		mustJSON(t, alice, "GET", path, nil, 404)
	}

	// 管理员查看 gate / node / link / user / exit / chain / edge_pool / route 上下文。
	gateCtx := mustJSON(t, admin, "GET", "/api/v1/objects/gate/"+itoa(int(fg.id))+"/context", nil, 200)
	live := gateCtx["live"].(map[string]any)
	if live["conns"] != nil || live["rate_up"] != nil || live["rate_down"] != nil || live["as_of"] != nil {
		t.Fatalf("expected null live fields without live frames, got %v", live)
	}
	reach := gateCtx["reach"].(map[string]any)
	if reach["probe"] != "untested" {
		t.Fatalf("expected untested probe, got %v", reach)
	}
	if _, hasRouteChain := gateCtx["route_chain"]; hasRouteChain {
		t.Fatalf("route_chain should only be returned for link/node")
	}

	nodeCtx := mustJSON(t, admin, "GET", "/api/v1/objects/node/"+itoa(nAllowed.ID)+"/context", nil, 200)
	if len(nodeCtx["issues"].([]any)) != 5 {
		t.Fatalf("expected issues capped at 5, got %d", len(nodeCtx["issues"].([]any)))
	}
	if len(nodeCtx["route_chain"].([]any)) == 0 {
		t.Fatalf("expected route_chain for node context")
	}

	// 普通用户查看自己的 link / node / chain / 共享出口：严格脱敏且含 route_chain（仅 link/node）。
	linkCtx := mustJSON(t, alice, "GET", "/api/v1/objects/link/"+itoa(aliceLink.ID)+"/context", nil, 200)
	if len(linkCtx["route_chain"].([]any)) == 0 {
		t.Fatalf("expected route_chain on link context")
	}
	memberSharedExit := mustJSON(t, alice, "GET", "/api/v1/objects/exit/"+itoa(sharedExit.ID)+"/context", nil, 200)
	memberNode := mustJSON(t, alice, "GET", "/api/v1/objects/node/"+itoa(nAllowed.ID)+"/context", nil, 200)
	_ = mustJSON(t, alice, "GET", "/api/v1/objects/chain/"+itoa(aliceChain.ID)+"/context", nil, 200)
	_ = mustJSON(t, alice, "GET", "/api/v1/objects/exit/"+itoa(aliceExit.ID)+"/context", nil, 200)

	rawMember := jsonText(linkCtx) + jsonText(memberSharedExit) + jsonText(memberNode)
	for _, secret := range []string{"ADMIN_SHARED_SECRET_REMARK", "203.0.113.55", "10808", "EXIT_SECRET_PASSWORD", "tok-ctx-alice-secret", "tok-ctx-bob-secret"} {
		if strings.Contains(rawMember, secret) {
			t.Fatalf("member object context leaked secret %q: %s", secret, rawMember)
		}
	}
}

func TestObjectContextUserLive(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	sharedExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("ADMIN_LIVE_EXIT_REMARK").
		SetAddress("203.0.113.88").
		SetPort(10888).
		SetPassword("LIVE_SECRET_PW").
		SetTag("admin-live-exit").
		SetEnabled(true).
		SaveX(ctx)
	n1 := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(sharedExit.ID).
		SetName("Live-Node-1").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(34101).
		SaveX(ctx)
	u := s.Store.Ent.User.Create().
		SetEmail("live-user@example.test").
		SetName("LiveUser").
		SetPasswordHash("x").
		SetEnabled(true).
		SetAllNodes(true).
		SaveX(ctx)
	l1 := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("手机订阅").SetToken("tok-live-1").SetAllNodes(true).SaveX(ctx)
	l2 := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("电脑订阅").SetToken("tok-live-2").SetAllNodes(true).SaveX(ctx)
	s.Store.Ent.Credential.Create().SetUserID(u.ID).SetLinkID(l1.ID).SetNodeID(n1.ID).SetStatsKey("k-live-1").SaveX(ctx)
	s.Store.Ent.Credential.Create().SetUserID(u.ID).SetLinkID(l2.ID).SetNodeID(n1.ID).SetStatsKey("k-live-2").SaveX(ctx)
	s.Store.Ent.Credential.Create().SetUserID(999).SetNodeID(n1.ID).SetStatsKey("k-other-user").SaveX(ctx)

	// 1. 无实时数据时：live 全为 null，route_chain 为空/省略。
	emptyRes := mustJSON(t, admin, "GET", "/api/v1/objects/user/"+itoa(u.ID)+"/context", nil, 200)
	emptyLive := emptyRes["live"].(map[string]any)
	if emptyLive["conns"] != nil || emptyLive["rate_up"] != nil || emptyLive["rate_down"] != nil || emptyLive["as_of"] != nil {
		t.Fatalf("expected all-null live without live frames, got %v", emptyLive)
	}
	if rc, ok := emptyRes["route_chain"]; ok && len(rc.([]any)) != 0 {
		t.Fatalf("expected empty route_chain without live data, got %v", rc)
	}

	// 2. 注入两帧实时上报（间隔 2s）与客户端连接数（不含他人的 k-other-user）：
	// k-live-1: up +2000B/2s = 1000 B/s, down +4000B/2s = 2000 B/s, clients = 2
	// k-live-2: up +1000B/2s = 500 B/s, down +6000B/2s = 3000 B/s, clients = 1
	now := time.Now().UTC()
	s.live.ingestAt(int(fg.id), contracts.LiveReport{
		At: now.Add(-2 * time.Second),
		Users: []contracts.MeterSample{
			{StatsKey: "k-live-1", Up: 100, Down: 200},
			{StatsKey: "k-live-2", Up: 50, Down: 100},
			{StatsKey: "k-other-user", Up: 0, Down: 0},
		},
	}, now.Add(-2*time.Second))
	s.live.ingestAt(int(fg.id), contracts.LiveReport{
		At: now,
		Users: []contracts.MeterSample{
			{StatsKey: "k-live-1", Up: 2100, Down: 4200},
			{StatsKey: "k-live-2", Up: 1050, Down: 6100},
			{StatsKey: "k-other-user", Up: 99999, Down: 99999},
		},
		GeoWindowMS: 2000,
		ClientGeo: []contracts.ClientGeoSample{
			{Source: contracts.ClientGeoSourceXray, Via: "direct", NodeID: int64(n1.ID), StatsKey: "k-live-1", Clients: 2, LastSeen: now},
			{Source: contracts.ClientGeoSourceXray, Via: "direct", NodeID: int64(n1.ID), StatsKey: "k-live-2", Clients: 1, LastSeen: now},
			{Source: contracts.ClientGeoSourceXray, Via: "direct", NodeID: int64(n1.ID), StatsKey: "k-other-user", Clients: 7, LastSeen: now},
		},
	}, now)

	liveRes := mustJSON(t, admin, "GET", "/api/v1/objects/user/"+itoa(u.ID)+"/context", nil, 200)
	live := liveRes["live"].(map[string]any)
	if int(live["conns"].(float64)) != 3 || int64(live["rate_up"].(float64)) != 1500 || int64(live["rate_down"].(float64)) != 5000 || live["as_of"] == nil {
		t.Fatalf("unexpected user live summary: %v", live)
	}
	chains := liveRes["route_chain"].([]any)
	if len(chains) != 2 {
		t.Fatalf("expected 2 active route_chain entries, got %d: %v", len(chains), chains)
	}
	first := chains[0].(map[string]any)
	if first["client"] != "电脑订阅" || int64(first["rate"].(float64)) != 3500 {
		t.Fatalf("expected highest rate link first (电脑订阅, 3500), got %v", first)
	}
	second := chains[1].(map[string]any)
	if second["client"] != "手机订阅" || int64(second["rate"].(float64)) != 3000 {
		t.Fatalf("expected second link (手机订阅, 3000), got %v", second)
	}

	// 3. 脱敏核对：普通用户视图下出口仅保留类型标签，不暴露管理员备注/IP/端口/密码。
	redactedLive, redactedChains, err := s.buildUserLiveAndRouteChain(ctx, u, nil, nil, u, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if redactedLive.Conns == nil || *redactedLive.Conns != 3 || len(redactedChains) != 2 {
		t.Fatalf("unexpected redacted user live: %+v chains=%+v", redactedLive, redactedChains)
	}
	rawRedacted := jsonText(redactedChains)
	for _, secret := range []string{"ADMIN_LIVE_EXIT_REMARK", "203.0.113.88", "10888", "LIVE_SECRET_PW"} {
		if strings.Contains(rawRedacted, secret) {
			t.Fatalf("redacted user route_chain leaked %q: %s", secret, rawRedacted)
		}
	}
	if redactedChains[0].Gate.Name != "入口节点" || redactedChains[0].Exit == nil || redactedChains[0].Exit.Name != "SOCKS5 代理" {
		t.Fatalf("expected redacted gate/exit labels, got %+v", redactedChains[0])
	}

	// 4. 过期帧（> liveStale）应回到 null，不显示陈旧速率。
	staleNow := now.Add(liveStale + 5*time.Second)
	staleLive, staleChains, err := s.buildUserLiveAndRouteChain(ctx, u, nil, nil, nil, true, staleNow)
	if err != nil {
		t.Fatal(err)
	}
	if staleLive.RateUp != nil || staleLive.RateDown != nil || staleLive.AsOf != nil || len(staleChains) != 0 {
		t.Fatalf("expected stale live to be null/empty, got %+v chains=%+v", staleLive, staleChains)
	}
}

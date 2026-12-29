package center

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

func setupMemberVisibilityFixture(t *testing.T) (*Server, *testClient, *testClient, int, int, int) {
	t.Helper()
	s, admin, fg := setupGate(t)
	fg.serveActions(t, s, nil)
	gid := int(fg.id)
	s.GeoDB = fakeGeo{
		"203.0.113.50": {IP: "203.0.113.50", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-HK-ORG", ASN: 64500},
		"198.51.100.5": {IP: "198.51.100.5", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP", Org: "SECRET-JP-ORG", ASN: 64501},
		"198.51.100.9": {IP: "198.51.100.9", Lat: 37.7, Lon: -122.4, City: "旧金山", Country: "US", Org: "OWN-US-ORG", ASN: 64509},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-ENTRY-VPS",
		"public_host": "203.0.113.50",
	}, 200)

	// 节点 1：显式名称，挂管理员共享 SOCKS5 出口（带敏感备注）。
	nSocks := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "MemberSocksNode",
		"exit": map[string]any{"kind": "socks5", "remark": "SECRET-SOCKS-REMARK", "address": "198.51.100.5", "port": 1080},
	}, 200)
	socksExitID := int(nSocks["exit_id"].(float64))
	s.saveLocatedProbe(t.Context(), exitOwner(socksExitID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.5", At: time.Now()})

	// 节点 2：默认直连名称包含 VPS 真名，直连出口带管理员备注。
	exDirect, err := s.directExit(t.Context(), s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Exit.UpdateOneID(exDirect.ID).SetRemark("SECRET-DIRECT-REMARK").ExecX(t.Context())
	s.Store.Ent.Node.Create().
		SetGateID(gid).SetExitID(exDirect.ID).SetName("SECRET-ENTRY-VPS VLESS REALITY").
		SetPreset("vless-reality").SetKernel("xray").SetProtocol("vless").SetPort(36202).SetEnabled(true).SaveX(t.Context())

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "vis-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	member := login(t, s, "vis-member@example.test", u["password"].(string))
	member.router = admin.router
	memberID := int(u["id"].(float64))

	uOther := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "vis-other@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	otherID := int(uOther["id"].(float64))

	// 构造普通用户自有出口（锁定在入口 VPS，库里保存着管理员 VPS 真名）。
	ownExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(memberID).
		SetKind(entexit.KindSocks5).
		SetRemark("MY-OWN-EXIT-REMARK").
		SetAddress("198.51.100.9").
		SetPort(2080).
		SetTag("exit-own-test").
		SetPinMode(entexit.PinModePinned).
		SetPinnedGateID(gid).
		SetPinnedGateName("SECRET-ENTRY-VPS").
		SetEnabled(true).
		SaveX(t.Context())
	s.saveLocatedProbe(t.Context(), exitOwner(ownExit.ID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.9", At: time.Now()})

	// 给普通用户建一条自有链式代理（挂自有出口）及给另一个用户建一条链式代理（挂同一自有出口测试引用隔离）。
	entryNodeID := int(nSocks["id"].(float64))
	s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetEntryNodeID(entryNodeID).SetExitID(ownExit.ID).SetName("MY-OWN-CHAIN").SetEnabled(true).SaveX(t.Context())
	s.Store.Ent.Chain.Create().
		SetUserID(otherID).SetEntryNodeID(entryNodeID).SetExitID(ownExit.ID).SetName("OTHER-USER-CHAIN").SetEnabled(true).SaveX(t.Context())

	// 给普通用户建一条指向节点 1 的默认类型出口链，验证 /proxy 的 types[].exit 脱敏。
	policyExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("SECRET-POLICY-REMARK").
		SetAddress("198.51.100.5").
		SetPort(1081).
		SetTag("exit-policy-test").
		SetPolicyType("vless-reality").
		SetEnabled(true).
		SaveX(t.Context())
	s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetEntryNodeID(entryNodeID).SetExitID(policyExit.ID).SetName("SECRET-POLICY-CHAIN").SetEnabled(true).SaveX(t.Context())

	// 给普通用户建一条链接，使 /api/v1/proxy 的 ranking 有条目。
	mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "默认", "all_nodes": true}, 200)

	return s, admin, member, memberID, ownExit.ID, entryNodeID
}

func assertNoSecrets(t *testing.T, label string, payload any, secrets []string) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	text := string(raw)
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaked %q to member: %s", label, secret, text)
		}
	}
}

func TestMemberVisibilitySentinelRedaction(t *testing.T) {
	parallelTest(t)
	_, _, member, _, ownExitID, _ := setupMemberVisibilityFixture(t)
	secrets := []string{
		"SECRET-ENTRY-VPS",
		"203.0.113.50",
		"SECRET-HK-ORG",
		"64500",
		"SECRET-SOCKS-REMARK",
		"198.51.100.5",
		"SECRET-JP-ORG",
		"64501",
		"SECRET-DIRECT-REMARK",
		"SECRET-POLICY-REMARK",
		"OTHER-USER-CHAIN",
	}

	// 1. GET /api/v1/me/nodes
	meNodes := mustJSON(t, member, "GET", "/api/v1/me/nodes", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/nodes", meNodes, secrets)
	for _, rawItem := range meNodes["items"].([]any) {
		item := rawItem.(map[string]any)
		for _, forbidden := range []string{"host", "port", "gate_name"} {
			if _, exists := item[forbidden]; exists {
				t.Fatalf("GET /api/v1/me/nodes should not expose %q: %v", forbidden, item)
			}
		}
		if item["name"] == "MemberSocksNode" {
			if item["protocol"] != "vless" {
				t.Fatalf("expected protocol vless on MemberSocksNode: %v", item)
			}
			place, ok := item["place"].(map[string]any)
			if !ok || place["country"] != "HK" || place["city"] != "香港" {
				t.Fatalf("expected coarse place HK/香港 on MemberSocksNode: %v", item)
			}
			if place["ip"] != nil || place["org"] != nil || (place["asn"] != nil && place["asn"] != float64(0)) {
				t.Fatalf("place leaked sensitive fields on /me/nodes: %v", place)
			}
		}
	}

	// 2. GET /api/v1/proxy
	proxy := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	assertNoSecrets(t, "GET /api/v1/proxy", proxy, secrets)
	rawProxy, _ := json.Marshal(proxy)
	if strings.Contains(string(rawProxy), `"gate_id"`) {
		t.Fatalf("GET /api/v1/proxy must not expose gate_id anywhere: %s", rawProxy)
	}
	for _, rawLine := range proxy["lines"].([]any) {
		line := rawLine.(map[string]any)
		if _, exists := line["gate_name"]; exists {
			t.Fatalf("GET /api/v1/proxy lines should not expose gate_name: %v", line)
		}
		if eg, ok := line["entry_group"].(string); !ok || !strings.HasPrefix(eg, "entry-") {
			t.Fatalf("GET /api/v1/proxy lines should expose anonymous entry_group: %v", line)
		}
	}

	// 3. GET /api/v1/me/exits and /api/v1/me/exits/:eid
	exits := mustJSON(t, member, "GET", "/api/v1/me/exits", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/exits", exits, secrets)
	rawExits, _ := json.Marshal(exits)
	for _, want := range []string{"MY-OWN-EXIT-REMARK", "198.51.100.9"} {
		if !strings.Contains(string(rawExits), want) {
			t.Fatalf("GET /api/v1/me/exits should preserve member own exit field %q: %s", want, rawExits)
		}
	}

	exitOne := mustJSON(t, member, "GET", "/api/v1/me/exits/"+itoa(ownExitID), nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/exits/:eid", exitOne, secrets)

	// 4. GET /api/v1/me/chains
	chains := mustJSON(t, member, "GET", "/api/v1/me/chains", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/chains", chains, secrets)
	rawChains, _ := json.Marshal(chains)
	for _, want := range []string{"MY-OWN-CHAIN", "MY-OWN-EXIT-REMARK"} {
		if !strings.Contains(string(rawChains), want) {
			t.Fatalf("GET /api/v1/me/chains should preserve member own chain field %q: %s", want, rawChains)
		}
	}

	// 5. GET /api/v1/me/node-catalog
	catalog := mustJSON(t, member, "GET", "/api/v1/me/node-catalog", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/node-catalog", catalog, secrets)

	// 6. GET /api/v1/me/subscription
	sub := mustJSON(t, member, "GET", "/api/v1/me/subscription", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/subscription", sub, secrets)

	// 7. GET /api/v1/search
	searchRes := mustJSON(t, member, "GET", "/api/v1/search?q=SECRET", nil, 200)
	assertNoSecrets(t, "GET /api/v1/search", searchRes, secrets)
}

func TestAdminVisibilityPreservesFullFields(t *testing.T) {
	parallelTest(t)
	_, admin, _, memberID, _, _ := setupMemberVisibilityFixture(t)

	adminNodes := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(memberID)+"/nodes", nil, 200)
	rawNodes, _ := json.Marshal(adminNodes)
	for _, want := range []string{"SECRET-ENTRY-VPS", "203.0.113.50", "SECRET-POLICY-REMARK", "gate_name", "host"} {
		if !strings.Contains(string(rawNodes), want) {
			t.Fatalf("admin /users/:uid/nodes missing %q: %s", want, rawNodes)
		}
	}

	adminProxy := mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(memberID), nil, 200)
	rawProxy, _ := json.Marshal(adminProxy)
	for _, want := range []string{"SECRET-ENTRY-VPS", "SECRET-POLICY-REMARK", "gate_name"} {
		if !strings.Contains(string(rawProxy), want) {
			t.Fatalf("admin /proxy?user= missing %q: %s", want, rawProxy)
		}
	}

	adminExits := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	rawExits, _ := json.Marshal(adminExits)
	for _, want := range []string{"SECRET-ENTRY-VPS", "SECRET-SOCKS-REMARK", "MY-OWN-EXIT-REMARK"} {
		if !strings.Contains(string(rawExits), want) {
			t.Fatalf("admin /exits missing %q: %s", want, rawExits)
		}
	}

	adminChains := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(memberID)+"/chains", nil, 200)
	rawChains, _ := json.Marshal(adminChains)
	for _, want := range []string{"SECRET-ENTRY-VPS", "MY-OWN-CHAIN", "MY-OWN-EXIT-REMARK"} {
		if !strings.Contains(string(rawChains), want) {
			t.Fatalf("admin /users/:uid/chains missing %q: %s", want, rawChains)
		}
	}
}

func TestBatchProbeRedactsGateNameForMember(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	fg.serveActions(t, s, nil)
	gid := int(fg.id)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-ENTRY-VPS",
		"public_host": "203.0.113.50",
	}, 200)
	g := s.Store.Ent.Gate.GetX(t.Context(), gid)
	ex := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("MY-EXIT").
		SetAddress("198.51.100.9").
		SetPort(1080).
		SetTag("exit-batch-test").
		SetEnabled(true).
		SaveX(t.Context())
	memberItem := s.runOneBatchExitProbe(t.Context(), ex, "gate", g, map[int]*ent.Gate{gid: g}, false, 0)
	if strings.Contains(memberItem.GateName, "SECRET-ENTRY-VPS") || memberItem.GateName != "" || memberItem.GateID != 0 {
		t.Fatalf("batch exit probe leaked gate info to member: %+v", memberItem)
	}
	adminItem := s.runOneBatchExitProbe(t.Context(), ex, "gate", g, map[int]*ent.Gate{gid: g}, true, 0)
	if adminItem.GateName != "SECRET-ENTRY-VPS" || adminItem.GateID != gid {
		t.Fatalf("batch exit probe should preserve gate info for admin: %+v", adminItem)
	}

	// batch node probe 同样必须对普通用户剥离 GateName/GateID 及默认节点名中的 VPS 真名。
	nCreated := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "SECRET-ENTRY-VPS VLESS REALITY",
	}, 200)
	nd := s.Store.Ent.Node.GetX(t.Context(), int(nCreated["id"].(float64)))
	g = s.Store.Ent.Gate.GetX(t.Context(), gid)
	g = s.Store.Ent.Gate.UpdateOneID(gid).
		SetAppliedRevision(g.ConfigRevision).
		SetKernelsRunning(map[string]string{nd.Kernel: "1.14.4"}).
		SaveX(t.Context())
	memberNodeItem := s.runOneBatchNodeProbe(t.Context(), nd, g, g, "https://example.com", false, 0, httpTrace{}, "job-test")
	if strings.Contains(memberNodeItem.GateName, "SECRET-ENTRY-VPS") || memberNodeItem.GateName != "" || memberNodeItem.GateID != 0 {
		t.Fatalf("batch node probe leaked gate info to member: %+v", memberNodeItem)
	}
	if strings.Contains(memberNodeItem.Name, "SECRET-ENTRY-VPS") {
		t.Fatalf("batch node probe leaked default gate name in node name: %+v", memberNodeItem)
	}
	adminNodeItem := s.runOneBatchNodeProbe(t.Context(), nd, g, g, "https://example.com", true, 0, httpTrace{}, "job-test")
	if adminNodeItem.GateName != "SECRET-ENTRY-VPS" || adminNodeItem.GateID != gid {
		t.Fatalf("batch node probe should preserve gate info for admin: %+v", adminNodeItem)
	}
}

func TestProtectionPromoteUpsertsAutoBlockIndex(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	now := time.Now().UTC()
	action := protectionAction{
		ID:        "act-promote-1",
		Kind:      "block",
		IP:        "198.51.100.77",
		Automatic: true,
		Permanent: false,
		Until:     now.Add(10 * time.Minute),
	}
	s.Store.Ent.Resource.Create().SetKind(protectionActionKind).SetKey(action.ID).SetData(mustToMap(t, action)).SaveX(t.Context())
	if err := s.upsertAutoBlockIndex(t.Context(), action); err != nil {
		t.Fatal(err)
	}
	rev, err := protectionActionRevision(action)
	if err != nil {
		t.Fatal(err)
	}
	step := &DraftStep{
		Args:   map[string]any{"action_id": action.ID},
		Result: map[string]any{"expected_revision": rev},
	}
	actor := s.Store.Ent.User.Query().FirstX(t.Context())
	gc, _ := gin.CreateTestContext(httptest.NewRecorder())
	gc.Set("user_id", actor.ID)
	x := &execCtx{actor: gc}
	if _, err := protectionPromotionCaps[0].exec(t.Context(), s, x, step); err != nil {
		t.Fatalf("promote failed: %v", err)
	}
	raw, ok, err := s.Store.KV.Get(t.Context(), autoBlockPrefix+digest("198.51.100.77"))
	if err != nil || !ok {
		t.Fatalf("auto-block index missing after promote: ok=%v err=%v", ok, err)
	}
	var entries []autoBlockIndexEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].Permanent || entries[0].Automatic || !entries[0].Until.IsZero() {
		t.Fatalf("expected permanent auto-block index entry after promote, got %+v", entries)
	}
}

func TestMemberPlaceWhyAndLinkMapRedaction(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	fg.serveActions(t, s, nil)
	gid := int(fg.id)

	// 提供已就绪的定位库，但故意不包含 203.0.113.77 与 198.51.100.77，触发「定位数据里没有 <ip>」。
	s.GeoDB = fakeGeo{
		"192.0.2.250": {IP: "192.0.2.250", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP"},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-ENTRY-VPS",
		"public_host": "203.0.113.77",
	}, 200)

	// 节点 1：默认名恰好等于 VPS 名称，挂直连出口。
	exDirect, err := s.directExit(t.Context(), s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Exit.UpdateOneID(exDirect.ID).SetRemark("SECRET-DIRECT-REMARK").ExecX(t.Context())
	nSameAsGate := s.Store.Ent.Node.Create().
		SetGateID(gid).SetExitID(exDirect.ID).SetName("SECRET-ENTRY-VPS").
		SetPreset("vless-reality").SetKernel("xray").SetProtocol("vless").SetPort(36301).SetEnabled(true).SaveX(t.Context())

	// 节点 2：管理员共享 SOCKS5 出口，实测出口 IP 也不在定位库里，触发 exits[].place.why 带出 IP。
	nSocks := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "MemberSharedSocks",
		"exit": map[string]any{"kind": "socks5", "remark": "SECRET-SOCKS-REMARK", "address": "198.51.100.77", "port": 1080},
	}, 200)
	socksExitID := int(nSocks["exit_id"].(float64))
	s.saveLocatedProbe(t.Context(), exitOwner(socksExitID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.77", At: time.Now()})

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "place-member@example.test", "all_nodes": true,
	}, 200)
	member := login(t, s, "place-member@example.test", u["password"].(string))
	member.router = admin.router

	if err := s.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}

	secrets := []string{
		"SECRET-ENTRY-VPS",
		"SECRET-DIRECT-REMARK",
		"SECRET-SOCKS-REMARK",
		"203.0.113.77",
		"198.51.100.77",
		"定位数据里没有 ",
	}

	// 1. GET /api/v1/me/nodes
	meNodes := mustJSON(t, member, "GET", "/api/v1/me/nodes", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/nodes", meNodes, secrets)
	for _, rawItem := range meNodes["items"].([]any) {
		item := rawItem.(map[string]any)
		place := item["place"].(map[string]any)
		if place["why"] != "IP 定位数据里没有该地址" {
			t.Fatalf("GET /api/v1/me/nodes place.why = %v, want %q", place["why"], "IP 定位数据里没有该地址")
		}
	}

	// 2. GET /api/v1/proxy
	proxy := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	assertNoSecrets(t, "GET /api/v1/proxy", proxy, secrets)

	// 3. GET /api/v1/me/linkmap
	lm := mustJSON(t, member, "GET", "/api/v1/me/linkmap", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/linkmap", lm, secrets)
	gates := lm["gates"].([]any)
	if len(gates) == 0 {
		t.Fatalf("expected gates in /me/linkmap: %v", lm)
	}
	foundNodeName := false
	for _, rawGate := range gates {
		g := rawGate.(map[string]any)
		gp := g["place"].(map[string]any)
		if gp["why"] != "IP 定位数据里没有该地址" {
			t.Fatalf("/me/linkmap gate place.why = %v, want %q", gp["why"], "IP 定位数据里没有该地址")
		}
		for _, rawNode := range g["nodes"].([]any) {
			mn := rawNode.(map[string]any)
			if int(mn["id"].(float64)) == nSameAsGate.ID {
				foundNodeName = true
				if mn["name"] != "VLESS + REALITY" {
					t.Fatalf("/me/linkmap gates[].nodes[].name = %q, want %q", mn["name"], "VLESS + REALITY")
				}
			}
		}
	}
	if !foundNodeName {
		t.Fatalf("node %d not found in /me/linkmap gates[].nodes", nSameAsGate.ID)
	}
	foundExitWhy := false
	for _, rawExit := range lm["exits"].([]any) {
		ex := rawExit.(map[string]any)
		ep := ex["place"].(map[string]any)
		if ep["why"] != "IP 定位数据里没有该地址" {
			t.Fatalf("/me/linkmap exit place.why = %v, want %q", ep["why"], "IP 定位数据里没有该地址")
		}
		foundExitWhy = true
	}
	if !foundExitWhy {
		t.Fatalf("expected exits in /me/linkmap: %v", lm)
	}
	foundPath := false
	for _, rawPath := range lm["paths"].([]any) {
		p := rawPath.(map[string]any)
		if int(p["node_id"].(float64)) == nSameAsGate.ID {
			foundPath = true
			if p["node"] != "VLESS + REALITY" {
				t.Fatalf("/me/linkmap paths[].node = %q, want %q", p["node"], "VLESS + REALITY")
			}
		}
	}
	if !foundPath {
		t.Fatalf("path for node %d not found in /me/linkmap paths", nSameAsGate.ID)
	}

	// 4. GET /api/v1/me/linkmap/live（首帧 SSE 全文）
	// 首帧读取走事件驱动 helper：固定 200ms 截止在 PG 全量负载下会截断 buildLinkMap，误报 query_failed。
	sse := readLinkMapLiveSSE(t, member, "/api/v1/me/linkmap/live")
	if !strings.Contains(sse, "event: hello") {
		t.Fatalf("/me/linkmap/live missing hello event: %q", sse)
	}
	for _, secret := range secrets {
		if strings.Contains(sse, secret) {
			t.Fatalf("/me/linkmap/live leaked %q: %s", secret, sse)
		}
	}

	// 5. 管理员视角保留原文便于排障。
	adminLM := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap", nil, 200)
	rawAdminLM, _ := json.Marshal(adminLM)
	for _, want := range []string{"SECRET-ENTRY-VPS", "定位数据里没有 203.0.113.77", "定位数据里没有 198.51.100.77"} {
		if !strings.Contains(string(rawAdminLM), want) {
			t.Fatalf("/admin/linkmap missing %q: %s", want, rawAdminLM)
		}
	}

	// 6. memberRedactPlace 边界用例。
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"定位数据里没有 203.0.113.77", "IP 定位数据里没有该地址"},
		{"secret.example.test 解析不到公网地址", "解析不到公网地址"},
		{"10.0.0.1 不是公网地址", "不是公网地址"},
		{"IP 定位数据下载失败：dial tcp 203.0.113.77:443: i/o timeout", "IP 定位数据暂不可用"},
		{"没有地址", "没有地址"},
		{"IP 定位数据还没有下载", "IP 定位数据还没有下载"},
		{"地区未知", "地区未知"},
		{"出口不可用", "出口不可用"},
		{"还没有这台 VPS 的落地实测", "还没有这台 VPS 的落地实测"},
	} {
		got := memberRedactPlace(geoPlace{Location: geoip.Location{IP: "203.0.113.77", Org: "SECRET-ORG", ASN: 64500}, Why: tc.in})
		if got.IP != "" || got.Org != "" || got.ASN != 0 || got.Why != tc.want {
			t.Fatalf("memberRedactPlace(%q) = %+v, want why=%q with empty ip/org/asn", tc.in, got, tc.want)
		}
	}
}

func TestZeroQuotaSubscriptionInfoNode(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "ZeroQuotaNode",
	}, 200)

	// 零额度且非不限量（traffic_state == idle）的用户，base64 信息节点应为「待分配额度」。
	uZero := &ent.User{Quota: 0, Used: 0, Unlimited: false}
	links := subscriptionInfoLinks(uZero, &ent.Link{})
	if len(links) == 0 {
		t.Fatal("expected info links")
	}
	v, err := url.Parse(links[0])
	if err != nil {
		t.Fatal(err)
	}
	if v.Fragment != "待分配额度" {
		t.Fatalf("zero-quota info node = %q, want %q", v.Fragment, "待分配额度")
	}

	// 异常数据：quota=0 且 used>0 且非不限量，仍归为「待分配额度」（与 userObjectState/traffic_state 一致）。
	uZeroUsed := &ent.User{Quota: 0, Used: 100, Unlimited: false}
	v2, err := url.Parse(subscriptionInfoLinks(uZeroUsed, &ent.Link{})[0])
	if err != nil {
		t.Fatal(err)
	}
	if v2.Fragment != "待分配额度" {
		t.Fatalf("zero-quota-used info node = %q, want %q", v2.Fragment, "待分配额度")
	}

	// 已分配额度但用完（quota>0 && used>=quota），仍显示「剩余 0.0 GB」。
	uExhausted := &ent.User{Quota: 1 << 30, Used: 2 << 30, Unlimited: false}
	v3, err := url.Parse(subscriptionInfoLinks(uExhausted, &ent.Link{})[0])
	if err != nil {
		t.Fatal(err)
	}
	if v3.Fragment != "剩余 0.0 GB" {
		t.Fatalf("exhausted info node = %q, want %q", v3.Fragment, "剩余 0.0 GB")
	}

	// 不限量用户仍显示「剩余 不限」。
	uUnlimited := &ent.User{Quota: 0, Used: 0, Unlimited: true}
	v4, err := url.Parse(subscriptionInfoLinks(uUnlimited, &ent.Link{})[0])
	if err != nil {
		t.Fatal(err)
	}
	if v4.Fragment != "剩余 不限" {
		t.Fatalf("unlimited info node = %q, want %q", v4.Fragment, "剩余 不限")
	}

	// 端到端 GET /sub/:token（base64）验证：信息节点为「待分配额度」，Subscription-Userinfo 保持数值语义不变。
	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "zero-quota@example.test", "quota": 0, "unlimited": false, "all_nodes": true,
	}, 200)
	member := login(t, s, "zero-quota@example.test", created["password"].(string))
	member.router = admin.router
	meLinks := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := meLinks[0].(map[string]any)["token"].(string)
	if err := s.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}

	resp := member.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": "v2rayN/7.0"})
	if resp.Code != 200 {
		t.Fatalf("GET /sub/ = %d %s", resp.Code, resp.Body.String())
	}
	if got := resp.Header().Get("Subscription-Userinfo"); got != "upload=0; download=0; total=0; expire=0" {
		t.Fatalf("Subscription-Userinfo = %q, want %q", got, "upload=0; download=0; total=0; expire=0")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(resp.Body.String()))
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	if strings.Contains(string(decoded), url.PathEscape("剩余 0.0 GB")) {
		t.Fatalf("base64 subscription should not show 剩余 0.0 GB for zero-quota user: %s", decoded)
	}
	if !strings.Contains(string(decoded), url.PathEscape("待分配额度")) {
		t.Fatalf("base64 subscription missing 待分配额度 info node: %s", decoded)
	}
}

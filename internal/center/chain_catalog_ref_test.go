package center

import (
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

type chainCatalogRefFixture struct {
	s           *Server
	admin       *testClient
	user        *testClient
	g           *fakeGate
	nodeID      int
	uid         int
	granted     string
	unreachable string
	ungranted   string
	body        func(ref string) map[string]any
	noLeak      func(what, text string)
}

func setupChainCatalogRefFixture(t *testing.T) chainCatalogRefFixture {
	t.Helper()
	s, admin, g := setupGate(t)
	// 198.51.100.12（JP-03）经 Gate 实测连不上，其余节点连得上。
	g.serveChainProbes(t, s, "198.51.100.12")
	ctx := t.Context()
	const sourceName = "机场备注-secret-name"
	const sourceURL = "https://secret-airport.example/sub?token=leaktoken"
	src := s.Store.Ent.SubSource.Create().SetName(sourceName).SetURL(sourceURL).SaveX(ctx)
	kvCache{s}.Store(ctx, src.ID, []string{
		"trojan://pw1@198.51.100.10:443?sni=b.example.com#HK-01",
		"trojan://pw2@198.51.100.11:443?sni=c.example.com#HK-秘密备注",
		"trojan://pw3@198.51.100.12:443?sni=d.example.com#JP-03",
	})
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	nodeID := int(n["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "ref@example.test", "allow_chain": true}, 200)
	uid := int(u["id"].(float64))
	refs := grantCatalogByName(t, s, admin, src.ID, uid, "HK-秘密备注", "JP-03")
	user := login(t, s, "ref@example.test", u["password"].(string))
	_ = s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetLastSeenAt(nowUTC()).Exec(ctx)
	body := func(ref string) map[string]any {
		return map[string]any{"name": "经机场", "entry_node_id": nodeID, "exit": map[string]any{"kind": "source", "ref": ref}}
	}
	leaks := []string{sourceName, "secret-airport", "leaktoken", "秘密备注", "HK-01", "JP-03"}
	noLeak := func(what, text string) {
		t.Helper()
		for _, leak := range leaks {
			if strings.Contains(text, leak) {
				t.Fatalf("%s leaks %q: %s", what, leak, text)
			}
		}
	}
	return chainCatalogRefFixture{
		s: s, admin: admin, user: user, g: g,
		nodeID: nodeID, uid: uid,
		granted: refs["HK-秘密备注"], unreachable: refs["JP-03"], ungranted: refs["HK-01"],
		body: body, noLeak: noLeak,
	}
}

// 用户自建链式代理改用机场节点授权（D3 + A2-G 删除 SubGrant）：
// 选已授权节点照旧经入口 Gate 实测后才保存，选未授权节点被拒；可选列表与链式代理视图不暴露订阅源名称、地址或节点原始备注；
// 授权收回后刷新不再沿用；旧 profile_id 记录判为不可用，不自动换节点。
func TestChainCatalogRefGrantProbeAndPrivacy(t *testing.T) {
	parallelTest(t)
	fx := setupChainCatalogRefFixture(t)
	s, admin, user := fx.s, fx.admin, fx.user
	ctx := t.Context()
	granted, unreachable, ungranted := fx.granted, fx.unreachable, fx.ungranted
	body, noLeak := fx.body, fx.noLeak
	uid, nodeID := fx.uid, fx.nodeID

	// 可选列表：只有授权的两个节点，名字是订阅里的机场命名。
	w := user.do("GET", "/api/v1/me/chain-sources", nil, nil)
	if w.Code != 200 {
		t.Fatalf("chain sources = %d %s", w.Code, w.Body.String())
	}
	noLeak("chain sources", w.Body.String())
	items := decode(t, w)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("chain sources = %v", items)
	}
	for _, item := range items {
		row := item.(map[string]any)
		if row["kind"] != "catalog" || row["ref"] != granted && row["ref"] != unreachable || !strings.HasPrefix(row["name"].(string), "机场 · ") {
			t.Fatalf("chain source option = %v", row)
		}
	}

	// 未授权节点：拒绝，且不经 Gate 实测。
	if w := user.do("POST", "/api/v1/me/chains", body(ungranted), nil); w.Code != 422 || !strings.Contains(w.Body.String(), "exit_not_allowed") {
		t.Fatalf("ungranted ref = %d %s", w.Code, w.Body.String())
	}
	// 已授权但 Gate 实测不通：不保存，报实测失败。
	w = user.do("POST", "/api/v1/me/chains", body(unreachable), nil)
	if code, raw, _, _ := settleActionJob(t, user, "POST", "/api/v1/me/chains", w, false); code != 202 || !strings.Contains(string(raw), "chain_probe_failed") {
		t.Fatalf("unreachable granted ref = %d %s", code, string(raw))
	}
	// 已授权且实测通过：保存；视图不带订阅源信息或节点原始备注。
	w = user.do("POST", "/api/v1/me/chains", body(granted), nil)
	if w.Code != 200 {
		t.Fatalf("granted ref = %d %s", w.Code, w.Body.String())
	}
	noLeak("saved chain", w.Body.String())
	if list := user.do("GET", "/api/v1/me/chains", nil, nil); list.Code != 200 {
		t.Fatalf("list chains = %d", list.Code)
	} else {
		noLeak("chain list", list.Body.String())
	}

	// 授权收回后，出口刷新重新核对授权，不沿用保存时的结论。
	e := s.Store.Ent.Exit.Query().Where(entexit.KindEQ(entexit.KindSource), entexit.OwnerUserIDEQ(uid)).OnlyX(ctx)
	sp, err := specOf(e.Source)
	if err != nil {
		t.Fatalf("specOf: %v", err)
	}
	if sp.Ref != granted || sp.Identity == "" {
		t.Fatalf("stored spec = %+v", sp)
	}
	base := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	view := mustJSON(t, admin, "GET", base, nil, 200)
	mustJSON(t, admin, "PUT", base+"/grants", map[string]any{"refs": []string{"node:" + itoa(nodeID)}, "revision": view["revision"]}, 204)
	if err := s.refreshSourceExit(ctx, exitOwner(e.ID), 0, sp, true, false); err == nil || !strings.Contains(err.Error(), "exit_not_allowed") {
		t.Fatalf("refresh after revoke = %v", err)
	}
}

func TestChainCatalogRefUnreachableForcedAsync(t *testing.T) {
	parallelTest(t)
	fx := setupChainCatalogRefFixture(t)
	prev := fx.s.hooks.actionInline
	fx.s.hooks.actionInline = time.Millisecond
	defer func() { fx.s.hooks.actionInline = prev }()

	w := fx.user.do("POST", "/api/v1/me/chains", fx.body(fx.unreachable), nil)
	if w.Code != 202 {
		t.Fatalf("initial status = %d %s, want 202", w.Code, w.Body.String())
	}
	initial := decode(t, w)
	job, _ := initial["job"].(map[string]any)
	jobID, _ := job["id"].(string)
	if !strings.HasPrefix(jobID, "action:") {
		t.Fatalf("initial job id = %q, want action: prefix (body=%s)", jobID, w.Body.String())
	}
	code, raw, _, settled := settleActionJob(t, fx.user, "POST", "/api/v1/me/chains", w, false)
	if !settled {
		t.Fatalf("expected action job %q to be settled", jobID)
	}
	if code != 202 || !strings.Contains(string(raw), "chain_probe_failed") {
		t.Fatalf("unreachable granted ref = %d %s", code, string(raw))
	}
}

// 旧记录里的 profile_id 无法可靠映射到单个节点：判为不可用并写明原因，不自动挑节点继续工作。
func TestChainLegacyProfileSourceIsUnavailable(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	src := s.Store.Ent.SubSource.Create().SetName("机场").SetURL("https://example.com/sub").SaveX(ctx)
	kvCache{s}.Store(ctx, src.ID, []string{"trojan://pw1@198.51.100.10:443?sni=b.example.com#HK-01"})
	legacy := map[string]any{"profile_id": 7, "mode": "node", "match": "HK-01"}
	e := s.Store.Ent.Exit.Create().SetKind(entexit.KindSource).SetTag("legacy-profile").SetSource(legacy).SaveX(ctx)
	sp, err := specOf(e.Source)
	if err != nil {
		t.Fatalf("specOf: %v", err)
	}
	if !sp.legacyProfile || sp.SourceID != 0 || sp.Ref != "" {
		t.Fatalf("legacy spec = %+v", sp)
	}
	m, err := sp.toMap()
	if err != nil {
		t.Fatalf("toMap: %v", err)
	}
	if _, ok := m["profile_id"]; ok {
		t.Fatal("legacy profile_id written back")
	}
	if err := sp.check(); err == nil || !strings.Contains(err.Error(), "来源订阅组已删除，请重新选择机场节点") {
		t.Fatalf("legacy check = %v", err)
	}
	if links, err := s.specLinks(ctx, sp); err == nil || len(links) != 0 {
		t.Fatalf("legacy links = %v, %v", links, err)
	}
	if err := s.refreshSourceExit(ctx, exitOwner(e.ID), 0, sp, true, false); err == nil || !strings.Contains(err.Error(), "来源订阅组已删除") {
		t.Fatalf("legacy refresh = %v", err)
	}
	if _, ok, err := s.loadExit(ctx, exitOwner(e.ID)); err != nil || ok {
		t.Fatalf("legacy exit resolved to a node: ok=%v err=%v", ok, err)
	}
}

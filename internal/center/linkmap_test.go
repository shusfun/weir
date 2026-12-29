package center

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/packages/contracts"
)

type fakeGeo map[string]geoip.Location

func (f fakeGeo) Lookup(ip string) (geoip.Location, bool) { l, ok := f[ip]; return l, ok }
func (f fakeGeo) Status() geoip.Status                    { return geoip.Status{Ready: true} }

func u64p(v uint64) *uint64 { return &v }

// frameCancelRecorder 在首帧 event: hello 与首帧 event: frame 完整 flush 后立即取消请求上下文，
// 避免用 300ms 短超时在 ensureLive 查库期间提前截断而误报 error。
type frameCancelRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (r *frameCancelRecorder) Flush() {
	r.ResponseRecorder.Flush()
	body := r.ResponseRecorder.Body.String()
	if strings.Contains(body, "event: hello\n") && strings.Contains(body, "event: frame\n") && strings.HasSuffix(body, "\n\n") {
		r.cancel()
	}
}

// 链路页：管理员看全部、用户只看自己的；管理员配的出口对用户只留类型与地区；
// 实时速率按相邻两次计数算，用户的出口速率只算自己的路径（出口计数里有别人的流量）。
func TestLinkMapScopesAndLiveRates(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	g.serveActions(t, s, nil)
	gid := int(g.id)
	s.GeoDB = fakeGeo{
		"203.0.113.50": {IP: "203.0.113.50", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "HK DC"},
		"198.51.100.5": {IP: "198.51.100.5", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP", Org: "Home ISP"},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"public_host": "203.0.113.50"}, 200)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true,
		"exit": map[string]any{"kind": "socks5", "address": "198.51.100.5", "port": 1080}}, 200)
	nid := int(n["id"].(float64))
	exitID := int(n["exit_id"].(float64))
	if v := s.exitPlace(t.Context(), s.Store.Ent.Exit.GetX(t.Context(), exitID)); v.Known {
		t.Fatal("unmeasured proxy address must not supply chain location")
	}
	s.saveLocatedProbe(t.Context(), exitOwner(exitID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.5", At: time.Now()})
	a := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "a@example.test", "all_nodes": true}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "b@example.test", "all_nodes": true}, 200)
	alice := login(t, s, "a@example.test", a["password"].(string))

	full := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap", nil, 200)
	// 两个用户 + 安装时就有默认链接的管理员
	if len(full["paths"].([]any)) != 3 || len(full["users"].([]any)) != 3 {
		t.Fatalf("admin map = %v", full)
	}
	mine := mustJSON(t, alice, "GET", "/api/v1/me/linkmap", nil, 200)
	paths := mine["paths"].([]any)
	if len(paths) != 1 || mine["users"] != nil || mine["admin"] != false {
		t.Fatalf("user map = %v", mine)
	}
	exit := mine["exits"].([]any)[0].(map[string]any)
	place := exit["place"].(map[string]any)
	wantExitID := mapExitID(exitID, gid)
	if exit["id"] != wantExitID || exit["exit_ref"] != float64(exitID) || exit["kind"] != "socks5" || exit["address"] != nil || exit["port"] != nil || exit["remark"] != nil || exit["bindings"] != nil || strings.Contains(exit["sub"].(string), "198.51.100.5") || place["known"] != true || place["city"] != "东京" || place["org"] != nil || place["ip"] != nil {
		t.Fatalf("admin exit must be redacted for users: %v", exit)
	}
	adminExit := full["exits"].([]any)[0].(map[string]any)
	if adminExit["id"] != wantExitID || adminExit["exit_ref"] != float64(exitID) || adminExit["link"] != "/proxies?exit="+itoa(exitID) || adminExit["port"] != float64(1080) {
		t.Fatalf("admin exit contract mismatch: %v", adminExit)
	}
	gate := mine["gates"].([]any)[0].(map[string]any)
	if gate["host"] != nil || gate["place"].(map[string]any)["city"] != "香港" {
		t.Fatalf("user gate = %v", gate)
	}

	// 两次上报之间 2 秒：每个用户的凭据各涨 2000 / 4000 字节，出口计数是两人之和。
	cfg := g.config(0)
	keys := map[int]string{}
	for _, c := range cfg.Credentials {
		if c.InboundID == int64(nid) && c.UserKey != "internal" {
			keys[len(keys)] = c.StatsKey
		}
	}
	t0 := time.Now().UTC()
	s.live.ingest(gid, contracts.LiveReport{At: t0, NetRx: u64p(0), NetTx: u64p(0), Users: []contracts.MeterSample{{StatsKey: keys[0]}, {StatsKey: keys[1]}}, Outbounds: []contracts.MeterSample{{StatsKey: "exit-" + itoa(exitID)}}})
	s.live.ingest(gid, contracts.LiveReport{At: t0.Add(2 * time.Second), NetRx: u64p(20000), NetTx: u64p(10000),
		Users: []contracts.MeterSample{{StatsKey: keys[0], Down: 2000}, {StatsKey: keys[1], Down: 4000}}, Outbounds: []contracts.MeterSample{{StatsKey: "exit-" + itoa(exitID), Down: 6000}}})
	ctx := context.Background()
	am, _ := s.buildLinkMap(ctx, 0)
	um, _ := s.buildLinkMap(ctx, int(a["id"].(float64)))
	frames := s.live.frames(gid, time.Time{})
	if len(frames) != 1 {
		t.Fatalf("frames = %d", len(frames))
	}
	ae, ue := am.eventFor(gid, frames[0]), um.eventFor(gid, frames[0])
	if ae.Exits[wantExitID].Down != 3000 || ae.Net == nil || ae.Net.Down != 10000 || len(ae.Paths) != 2 {
		t.Fatalf("admin event = %+v", ae)
	}
	if ue.Net != nil || len(ue.Paths) != 1 || ue.Exits[wantExitID].Down != 1000 && ue.Exits[wantExitID].Down != 2000 {
		t.Fatalf("user event = %+v", ue)
	}
	// 计数回退（内核重启）：这一帧算不出来，不当成 0。
	s.live.ingest(gid, contracts.LiveReport{At: t0.Add(4 * time.Second), Users: []contracts.MeterSample{{StatsKey: keys[0], Down: 10}}})
	if f := s.live.frames(gid, frames[0].At); len(f) != 1 || len(f[0].Keys) != 0 {
		t.Fatalf("counter reset must be unknown: %+v", f)
	}

	// SSE：先推 hello，再推历史帧；有人看时让 Gate 开始实时上报。
	// 等 hello 与 frame 完整 flush 后立即取消，不再依赖 300ms 截断窗口（10s 仅作防挂死上限）。
	rctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req := httptest.NewRequest("GET", "https://example.com/api/v1/me/linkmap/live", nil).WithContext(rctx)
	req.AddCookie(alice.cookie)
	w := &frameCancelRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	alice.router.ServeHTTP(w, req)
	body := w.Body.String()
	if !strings.Contains(body, "event: hello") || !strings.Contains(body, "event: frame") ||
		!strings.Contains(body, `"live_states":{"`+itoa(gid)+`":{"state":"receiving"`) || strings.Contains(body, `"net"`) {
		t.Fatalf("sse = %s", body)
	}
	if n, _ := s.Store.Ent.GateAction.Query().Count(ctx); n == 0 {
		t.Fatal("live.start not sent")
	}
}

func TestLinkMapSharedExitMultiLinkRulesAndUnused(t *testing.T) {
	parallelTest(t)
	s, admin, g1 := setupGate(t)
	followProbeRevisions(t, s)
	g1.serveActions(t, s, nil)
	g2 := pairFakeGate(t, admin)
	g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Arch: "amd64"})
	g2.serveActions(t, s, nil)
	gid1, gid2 := int(g1.id), int(g2.id)

	// Shared exit referenced by both VPS gates.
	shared := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "共享出口", "address": "198.51.100.9", "port": 10808,
	}, 200)
	sharedID := int(shared["id"].(float64))
	// Unused exit (should appear in unused_exits only for admin).
	unused := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "http", "remark": "冷备出口", "address": "198.51.100.88", "port": 8080,
	}, 200)
	unusedID := int(unused["id"].(float64))

	// Bind shared exit to both gates via nodes (skip_probe).
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid1, "preset": "ss2022", "skip_probe": true, "exit_id": sharedID,
	}, 200)
	_ = mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid2, "preset": "ss2022", "skip_probe": true, "exit_id": sharedID,
	}, 200)
	nid1 := int(n1["id"].(float64))

	// Route with BOTH domain and IP.
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid1)+"/routes", map[string]any{
		"exit_id": sharedID, "domain": "netflix.com", "ip": "1.1.1.1/32", "priority": 7,
	}, 200)

	// User with two enabled links and one disabled link on the same node.
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "multi@example.test", "name": "多设备", "all_nodes": true,
	}, 200)
	uid := int(u["id"].(float64))
	l2 := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(uid)+"/links", map[string]any{"name": "工作手机"}, 200)
	l3 := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(uid)+"/links", map[string]any{"name": "停用平板"}, 200)
	l2ID := int(l2["id"].(float64))
	l3ID := int(l3["id"].(float64))
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid)+"/links/"+itoa(l3ID), map[string]any{"enabled": false}, 200)
	if err := s.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}

	am, err := s.buildLinkMap(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// Both gates sharing sharedID must appear separately as exit:<id>@<gate>.
	id1, id2 := mapExitID(sharedID, gid1), mapExitID(sharedID, gid2)
	var found1, found2 *mapExit
	for _, ex := range am.Exits {
		if ex.ID == id1 {
			found1 = ex
		}
		if ex.ID == id2 {
			found2 = ex
		}
	}
	if found1 == nil || found2 == nil {
		t.Fatalf("shared exit deduplicated/dropped: exits=%+v", am.Exits)
	}
	if found1.ExitRef != sharedID || found2.ExitRef != sharedID || found1.Link != "/proxies?exit="+itoa(sharedID) || len(found1.Bindings) != 2 {
		t.Fatalf("shared exit metadata mismatch: f1=%+v f2=%+v", found1, found2)
	}

	// Same user + same node must be split by enabled link_id; disabled link excluded.
	var userPaths []*mapPath
	for _, p := range am.Paths {
		if p.UserID == uid && p.NodeID == nid1 {
			userPaths = append(userPaths, p)
		}
	}
	if len(userPaths) != 2 {
		t.Fatalf("expected 2 enabled link paths for user on node1, got %+v", userPaths)
	}
	var sawL2 bool
	for _, p := range userPaths {
		if p.LinkID == l3ID {
			t.Fatalf("disabled link leaked into linkmap: %+v", p)
		}
		if p.LinkID == l2ID && p.Link == "工作手机" {
			sawL2 = true
		}
	}
	if !sawL2 {
		t.Fatalf("missing link2 name/id in paths: %+v", userPaths)
	}

	// Live rates for shared exit stay isolated per gate.
	t0 := time.Now().UTC()
	tag := "exit-" + itoa(sharedID)
	s.live.ingest(gid1, contracts.LiveReport{At: t0, Outbounds: []contracts.MeterSample{{StatsKey: tag, Down: 0}}})
	s.live.ingest(gid1, contracts.LiveReport{At: t0.Add(2 * time.Second), Outbounds: []contracts.MeterSample{{StatsKey: tag, Down: 2000}}})
	s.live.ingest(gid2, contracts.LiveReport{At: t0, Outbounds: []contracts.MeterSample{{StatsKey: tag, Down: 0}}})
	s.live.ingest(gid2, contracts.LiveReport{At: t0.Add(2 * time.Second), Outbounds: []contracts.MeterSample{{StatsKey: tag, Down: 8000}}})
	f1 := s.live.frames(gid1, time.Time{})
	f2 := s.live.frames(gid2, time.Time{})
	ev1 := am.eventFor(gid1, f1[len(f1)-1])
	ev2 := am.eventFor(gid2, f2[len(f2)-1])
	if ev1.Exits[id1].Down != 1000 || ev2.Exits[id2].Down != 4000 {
		t.Fatalf("shared exit live rates collided: ev1=%+v ev2=%+v", ev1.Exits, ev2.Exits)
	}

	// Rule keeps both domain and IP and reports effective priority (1000+7).
	if len(am.Rules) != 1 {
		t.Fatalf("rules = %+v", am.Rules)
	}
	r := am.Rules[0]
	if r.Priority != adminRouteBase+7 || r.Domain != "netflix.com" || r.IP != "1.1.1.1/32" || !r.Enabled || !strings.Contains(r.Label, "netflix.com") || !strings.Contains(r.Label, "1.1.1.1/32") {
		t.Fatalf("rule mismatch = %+v", r)
	}

	// Unused exit visible to admin only.
	var sawUnused bool
	for _, ue := range am.UnusedExits {
		if ue.ID == unusedID && ue.Remark == "冷备出口" {
			sawUnused = true
		}
	}
	if !sawUnused {
		t.Fatalf("missing unused exit %d in %+v", unusedID, am.UnusedExits)
	}
	um, err := s.buildLinkMap(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(um.UnusedExits) != 0 {
		t.Fatalf("normal user must not see unused_exits: %+v", um.UnusedExits)
	}
}

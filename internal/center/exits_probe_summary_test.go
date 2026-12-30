package center

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

type probeSummaryFaultKV struct {
	store.KV
	keysErr     error
	keysPageErr error
	mgetErr     error
	keysCalls   atomic.Int64
	pageCalls   atomic.Int64
}

func (k *probeSummaryFaultKV) Keys(ctx context.Context, prefix string, limit int) ([]string, error) {
	k.keysCalls.Add(1)
	if k.keysErr != nil {
		return nil, k.keysErr
	}
	return k.KV.Keys(ctx, prefix, limit)
}

func (k *probeSummaryFaultKV) KeysPage(ctx context.Context, prefix, cursor string, limit int) ([]string, string, error) {
	k.pageCalls.Add(1)
	if k.keysPageErr != nil {
		return nil, "", k.keysPageErr
	}
	return k.KV.KeysPage(ctx, prefix, cursor, limit)
}

func (k *probeSummaryFaultKV) MGet(ctx context.Context, keys ...string) (map[string]string, error) {
	if k.mgetErr != nil {
		return nil, k.mgetErr
	}
	return k.KV.MGet(ctx, keys...)
}

func TestExitProbesIncludeUnreferencedGateAndRedactMember(t *testing.T) {
	parallelTest(t)
	s, admin, gA := setupGate(t)
	gB := pairFakeGate(t, admin)
	ctx := t.Context()
	gidA, gidB := int(gA.id), int(gB.id)

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidA), map[string]any{
		"name": "AUTH-GATE-ALPHA", "public_host": "203.0.113.10",
	}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidB), map[string]any{
		"name": "SECRET-GATE-BRAVO", "public_host": "203.0.113.99",
	}, 200)

	// 仅创建挂在 VPS A 上的节点并授权给普通用户，VPS B 未授权。
	nA := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidA, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeAID := int(nA["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "probe-member@example.test", "allow_chain": true, "node_ids": []int{nodeAID},
	}, 200)
	memberID := int(u["id"].(float64))
	member := login(t, s, "probe-member@example.test", u["password"].(string))
	member.router = admin.router

	// 创建未被任何节点引用的用户自建出口。
	ownExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(memberID).
		SetKind(entexit.KindSocks5).
		SetTag("exit-own-unreferenced").
		SetRemark("我的落地").
		SetAddress("198.51.100.40").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Second)
	if err := s.saveLocatedProbe(ctx, exitOwner(ownExit.ID), "gate", gidA, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 21, ExitIP: "198.51.100.41", Location: "gate", GateID: gidA, At: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocatedProbe(ctx, exitOwner(ownExit.ID), "gate", gidB, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 55, ExitIP: "198.51.100.42", Location: "gate", GateID: gidB, At: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocatedProbe(ctx, exitOwner(ownExit.ID), "center", 0, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 88, ExitIP: "198.51.100.43", Location: "center", At: now,
	}); err != nil {
		t.Fatal(err)
	}
	// 已删除 VPS 的残留实测键必须跳过且不报错。
	const deletedGateID = 999999
	if err := s.saveLocatedProbe(ctx, exitOwner(ownExit.ID), "gate", deletedGateID, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 99, ExitIP: "198.51.100.44", Location: "gate", GateID: deletedGateID, At: now,
	}); err != nil {
		t.Fatal(err)
	}

	// 管理员视图：uses 为空（未被任何节点引用），probes 包含 A、B、center，不含已删除 VPS。
	findExit := func(resp map[string]any, id int) map[string]any {
		t.Helper()
		for _, raw := range resp["items"].([]any) {
			item := raw.(map[string]any)
			if int(item["id"].(float64)) == id {
				return item
			}
		}
		t.Fatalf("exit %d not found in %+v", id, resp)
		return nil
	}
	assertAdminProbes := func(label string, item map[string]any) {
		t.Helper()
		uses, _ := item["uses"].([]any)
		if len(uses) != 0 {
			t.Fatalf("%s: unreferenced exit must have empty uses, got %+v", label, uses)
		}
		probes, _ := item["probes"].([]any)
		var sawA, sawB, sawCenter bool
		for _, raw := range probes {
			p := raw.(map[string]any)
			loc, _ := p["location"].(string)
			gid, _ := p["gate_id"].(float64)
			if int(gid) == deletedGateID {
				t.Fatalf("%s: deleted gate probe must be skipped, got %+v", label, p)
			}
			switch {
			case loc == "center":
				sawCenter = true
			case loc == "gate" && int(gid) == gidA:
				sawA = true
				if p["probe_source_gate_name"] != "AUTH-GATE-ALPHA" {
					t.Fatalf("%s: gate A name mismatch: %+v", label, p)
				}
			case loc == "gate" && int(gid) == gidB:
				sawB = true
				if p["probe_source_gate_name"] != "SECRET-GATE-BRAVO" {
					t.Fatalf("%s: gate B name mismatch: %+v", label, p)
				}
			}
		}
		if !sawA || !sawB || !sawCenter || len(probes) != 3 {
			t.Fatalf("%s: want A+B+center (3 probes), got sawA=%t sawB=%t sawCenter=%t probes=%+v", label, sawA, sawB, sawCenter, probes)
		}
	}

	adminList := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	assertAdminProbes("admin list", findExit(adminList, ownExit.ID))
	adminDetail := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(ownExit.ID), nil, 200)
	assertAdminProbes("admin detail", adminDetail)

	// 普通用户视图：仅保留已授权 VPS A（脱敏为入口节点）和 center；未授权 VPS B 整条剔除，响应全文不含 B 名称与 IP。
	assertMemberView := func(label string, payload map[string]any) {
		t.Helper()
		rawBytes, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		rawStr := string(rawBytes)
		for _, forbidden := range []string{"SECRET-GATE-BRAVO", "203.0.113.99", "AUTH-GATE-ALPHA", "203.0.113.10", "198.51.100.42"} {
			if strings.Contains(rawStr, forbidden) {
				t.Fatalf("%s leaked %q: %s", label, forbidden, rawStr)
			}
		}
		item := payload
		if _, hasItems := payload["items"]; hasItems {
			item = findExit(payload, ownExit.ID)
		}
		probes, _ := item["probes"].([]any)
		var sawA, sawCenter bool
		for _, raw := range probes {
			p := raw.(map[string]any)
			loc, _ := p["location"].(string)
			if _, hasGID := p["gate_id"]; hasGID {
				t.Fatalf("%s member probe must not expose gate_id: %+v", label, p)
			}
			if loc == "gate" {
				if p["exit_ip"] != "198.51.100.41" {
					t.Fatalf("%s must drop unauthorized/deleted gate probe: %+v", label, p)
				}
				sawA = true
				if p["probe_source_gate_name"] != memberEntryGateLabel {
					t.Fatalf("%s gate A name must be redacted, got %+v", label, p)
				}
			} else if loc == "center" {
				sawCenter = true
			} else {
				t.Fatalf("%s unexpected probe: %+v", label, p)
			}
		}
		if !sawA || !sawCenter || len(probes) != 2 {
			t.Fatalf("%s want A+center (2 probes), got sawA=%t sawCenter=%t probes=%+v", label, sawA, sawCenter, probes)
		}
	}

	meList := mustJSON(t, member, "GET", "/api/v1/me/exits", nil, 200)
	assertMemberView("member list", meList)
	meDetail := mustJSON(t, member, "GET", "/api/v1/me/exits/"+itoa(ownExit.ID), nil, 200)
	assertMemberView("member detail", meDetail)
}

func TestExitProbePrefixIsolationAndSingleListScan(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)

	// 创建足够多的出口，确保出现 ID 前缀包含关系（如 2 与 20）。
	var exits []*struct{ id int }
	for i := 0; i < 20; i++ {
		e := s.Store.Ent.Exit.Create().
			SetKind(entexit.KindSocks5).
			SetTag("exit-prefix-" + strconv.Itoa(i)).
			SetRemark("p-" + strconv.Itoa(i)).
			SetAddress("198.51.100." + strconv.Itoa(10+i)).
			SetPort(1080).
			SetEnabled(true).
			SaveX(ctx)
		exits = append(exits, &struct{ id int }{id: e.ID})
	}
	idShort := exits[0].id
	idLong := 0
	for _, e := range exits {
		if e.id != idShort && strings.HasPrefix(itoa(e.id), itoa(idShort)) {
			idLong = e.id
			break
		}
	}
	if idLong == 0 {
		t.Fatalf("expected an exit ID starting with %d among %+v", idShort, exits)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.saveLocatedProbe(ctx, exitOwner(idLong), "gate", gid, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 33, ExitIP: "198.51.100.201", Location: "gate", GateID: gid, At: now,
	}); err != nil {
		t.Fatal(err)
	}

	// idShort 不得串读到 idLong 的实测。
	shortDetail := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(idShort), nil, 200)
	if probes, _ := shortDetail["probes"].([]any); len(probes) != 0 {
		t.Fatalf("exit %d leaked probes from exit %d: %+v", idShort, idLong, probes)
	}
	longDetail := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(idLong), nil, 200)
	if probes, _ := longDetail["probes"].([]any); len(probes) != 1 {
		t.Fatalf("exit %d want 1 probe, got %+v", idLong, probes)
	}

	// 列表请求只做一次前缀扫描（不随 N 个出口退化为 N 次）。
	fkv := &probeSummaryFaultKV{KV: s.Store.KV}
	origKV := s.Store.KV
	s.Store.KV = fkv
	defer func() { s.Store.KV = origKV }()

	mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	if fkv.pageCalls.Load() != 1 || fkv.keysCalls.Load() != 0 {
		t.Fatalf("listExits should do 1 KeysPage scan and 0 Keys scans, got pageCalls=%d keysCalls=%d", fkv.pageCalls.Load(), fkv.keysCalls.Load())
	}

	// KV 故障必须返回 503 query_failed，不得静默吞成空。
	fkv.keysPageErr = errors.New("kv down")
	w := admin.do("GET", "/api/v1/admin/exits", nil, nil)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("listExits KV failure = %d %s, want 503 query_failed", w.Code, w.Body.String())
	}
	fkv.keysPageErr = nil
	fkv.keysErr = errors.New("kv down")
	w = admin.do("GET", "/api/v1/admin/exits/"+itoa(idLong), nil, nil)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("detail KV failure = %d %s, want 503 query_failed", w.Code, w.Body.String())
	}
}

func TestExitProbeNonOwnExitMemberRedaction(t *testing.T) {
	parallelTest(t)
	s, admin, gA := setupGate(t)
	gB := pairFakeGate(t, admin)
	ctx := t.Context()
	gidA, gidB := int(gA.id), int(gB.id)

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidA), map[string]any{
		"name": "AUTH-GATE-ALPHA", "public_host": "203.0.113.10",
	}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidB), map[string]any{
		"name": "SECRET-GATE-BRAVO", "public_host": "203.0.113.99",
	}, 200)

	nA := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidA, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nB := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidB, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeAID := int(nA["id"].(float64))
	nodeBID := int(nB["id"].(float64))

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "non-own-probe@example.test", "allow_chain": true, "node_ids": []int{nodeAID},
	}, 200)
	memberID := int(u["id"].(float64))
	member := login(t, s, "non-own-probe@example.test", u["password"].(string))
	member.router = admin.router

	// 创建非本人（管理员）出口，写入已授权 VPS A、未授权 VPS B 与中心三条实测。
	adminExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetTag("exit-admin-shared").
		SetRemark("管理员落地").
		SetAddress("198.51.100.60").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Second)
	for _, p := range []struct {
		loc   string
		gid   int
		ip    string
		errTx string
	}{
		{"gate", gidA, "198.51.100.61", "admin-alpha-error"},
		{"gate", gidB, "198.51.100.62", "admin-bravo-error"},
		{"center", 0, "198.51.100.63", "admin-center-error"},
	} {
		if err := s.saveLocatedProbe(ctx, exitOwner(adminExit.ID), p.loc, p.gid, &exitProbe{
			OK: false, Mode: "proxy", LatencyMS: 37, ExitIP: p.ip, Error: p.errTx,
			Location: p.loc, GateID: p.gid, At: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// /api/v1/me/exits/:eid 禁止普通用户读取非自有出口（internal/center/exits.go:487）。
	wMeExit := member.do("GET", "/api/v1/me/exits/"+itoa(adminExit.ID), nil, nil)
	if wMeExit.Code != 404 {
		t.Fatalf("GET /api/v1/me/exits/%d as member = %d %s, want 404", adminExit.ID, wMeExit.Code, wMeExit.Body.String())
	}

	// 经 /api/v1/me/chains（internal/center/users.go:1465）构造普通用户看到非自有出口的路径。
	chainA := s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetName("chain-auth-gate").SetEntryNodeID(nodeAID).SetExitID(adminExit.ID).SetEnabled(true).SaveX(ctx)
	chainB := s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetName("chain-unauth-gate").SetEntryNodeID(nodeBID).SetExitID(adminExit.ID).SetEnabled(true).SaveX(ctx)

	forbidden := []string{
		"SECRET-GATE-BRAVO", "203.0.113.99",
		"AUTH-GATE-ALPHA", "203.0.113.10",
		"198.51.100.60", "198.51.100.61", "198.51.100.62", "198.51.100.63",
		"admin-alpha-error", "admin-bravo-error", "admin-center-error",
		"管理员落地", "exit-admin-shared",
		`"gate_id":` + itoa(gidB),
	}
	assertNoLeak := func(label string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(b)
		for _, tok := range forbidden {
			if strings.Contains(raw, tok) {
				t.Fatalf("%s leaked %q: %s", label, tok, raw)
			}
		}
	}

	chainsResp := mustJSON(t, member, "GET", "/api/v1/me/chains", nil, 200)
	assertNoLeak("member chains", chainsResp)

	byChain := map[int]map[string]any{}
	for _, raw := range chainsResp["items"].([]any) {
		item := raw.(map[string]any)
		byChain[int(item["id"].(float64))] = item["exit"].(map[string]any)
	}
	exitA := byChain[chainA.ID]
	exitB := byChain[chainB.ID]
	if exitA == nil || exitB == nil {
		t.Fatalf("missing chains in /api/v1/me/chains: %+v", chainsResp)
	}
	// 非自有出口（isOwn=false）整块剔除 probes 与 uses。
	for name, ex := range map[string]map[string]any{"chainA": exitA, "chainB": exitB} {
		if _, has := ex["probes"]; has {
			t.Fatalf("%s non-own exit must drop probes[], got %+v", name, ex["probes"])
		}
		if _, has := ex["uses"]; has {
			t.Fatalf("%s non-own exit must drop uses[], got %+v", name, ex["uses"])
		}
	}
	// 已授权 VPS A 的单条 probe 保留，来源名替换为统一占位，exit_ip 与 error 被删除。
	probeA, ok := exitA["probe"].(map[string]any)
	if !ok {
		t.Fatalf("chainA authorized gate probe must be retained, got %+v", exitA)
	}
	if probeA["probe_source_gate_name"] != memberEntryGateLabel {
		t.Fatalf("chainA probe_source_gate_name = %v, want %q", probeA["probe_source_gate_name"], memberEntryGateLabel)
	}
	for _, k := range []string{"exit_ip", "error"} {
		if _, has := probeA[k]; has {
			t.Fatalf("chainA non-own exit probe must drop %q: %+v", k, probeA)
		}
	}
	// 未授权 VPS B 的单条 probe 整条剔除。
	if _, has := exitB["probe"]; has {
		t.Fatalf("chainB unauthorized gate probe must be dropped, got %+v", exitB["probe"])
	}

	// 直接调用 sanitizeMemberExitView 覆盖 isOwn=false 下 probes[] / uses[].probe / probe（含中心实测）全部分支。
	makeProbe := func(loc string, gid int, name, ip, errTx string) gin.H {
		p := gin.H{"location": loc, "gate_id": gid, "exit_ip": ip, "error": errTx}
		if name != "" {
			p["probe_source_gate_name"] = name
		}
		return p
	}
	for _, tc := range []struct {
		name      string
		probe     gin.H
		wantKept  bool
		wantLabel bool
	}{
		{"unauthorized-gate", makeProbe("gate", gidB, "SECRET-GATE-BRAVO", "198.51.100.62", "admin-bravo-error"), false, false},
		{"authorized-gate", makeProbe("gate", gidA, "AUTH-GATE-ALPHA", "198.51.100.61", "admin-alpha-error"), true, true},
		{"center", makeProbe("center", 0, "", "198.51.100.63", "admin-center-error"), true, false},
	} {
		v := gin.H{
			"remark":  "管理员落地",
			"address": "198.51.100.60",
			"tag":     "exit-admin-shared",
			"gate_id": gidB,
			"probes": []gin.H{
				makeProbe("gate", gidA, "AUTH-GATE-ALPHA", "198.51.100.61", "admin-alpha-error"),
				makeProbe("gate", gidB, "SECRET-GATE-BRAVO", "198.51.100.62", "admin-bravo-error"),
				makeProbe("center", 0, "", "198.51.100.63", "admin-center-error"),
			},
			"uses": []gin.H{
				{"gate_id": gidA, "gate_name": "AUTH-GATE-ALPHA", "probe": makeProbe("gate", gidA, "AUTH-GATE-ALPHA", "198.51.100.61", "admin-alpha-error")},
				{"gate_id": gidB, "gate_name": "SECRET-GATE-BRAVO", "probe": makeProbe("gate", gidB, "SECRET-GATE-BRAVO", "198.51.100.62", "admin-bravo-error")},
			},
			"probe": tc.probe,
		}
		got := s.sanitizeMemberExitView(ctx, v, adminExit, memberID)
		assertNoLeak("unit/"+tc.name, got)
		if _, has := got["probes"]; has {
			t.Fatalf("unit/%s non-own exit must drop probes[], got %+v", tc.name, got["probes"])
		}
		if _, has := got["uses"]; has {
			t.Fatalf("unit/%s non-own exit must drop uses[], got %+v", tc.name, got["uses"])
		}
		pRaw, hasProbe := got["probe"]
		if hasProbe != tc.wantKept {
			t.Fatalf("unit/%s hasProbe=%t, want %t (probe=%+v)", tc.name, hasProbe, tc.wantKept, pRaw)
		}
		if tc.wantKept {
			p := pRaw.(gin.H)
			for _, k := range []string{"exit_ip", "error"} {
				if _, has := p[k]; has {
					t.Fatalf("unit/%s probe must drop %q: %+v", tc.name, k, p)
				}
			}
			if tc.wantLabel && p["probe_source_gate_name"] != memberEntryGateLabel {
				t.Fatalf("unit/%s probe_source_gate_name = %v, want %q", tc.name, p["probe_source_gate_name"], memberEntryGateLabel)
			}
		}
	}
}

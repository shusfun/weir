package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/packages/contracts"
)

func TestExitShaperQuotaAllocation(t *testing.T) {
	parallelTest(t)
	if got := allocateExitShaperQuota(10, true, []int{7}, map[int]int{7: 0}); got[7] != 10 {
		t.Fatalf("pinned exit must get the full quota, got %v", got)
	}
	if got := allocateExitShaperQuota(10, false, []int{3}, nil); got[3] != 10 {
		t.Fatalf("single member must get the full quota, got %v", got)
	}
	got := allocateExitShaperQuota(20, false, []int{1, 2, 3}, map[int]int{1: 30, 2: 10, 3: 0})
	sum := 0
	for _, g := range []int{1, 2, 3} {
		if got[g] < exitShaperMinShare {
			t.Fatalf("gate %d below the floor: %v", g, got)
		}
		sum += got[g]
	}
	if sum != 20 || !(got[1] > got[2] && got[2] > got[3]) {
		t.Fatalf("demand split = %v (sum %d), want proportional with total 20", got, sum)
	}
	even := allocateExitShaperQuota(10, false, []int{4, 5, 6}, map[int]int{})
	if even[4]+even[5]+even[6] != 10 || even[4] < 3 || even[6] < 3 {
		t.Fatalf("zero demand must split evenly, got %v", even)
	}
	tight := allocateExitShaperQuota(3, false, []int{1, 2, 3, 4}, map[int]int{1: 100})
	for g, q := range tight {
		if q < 1 {
			t.Fatalf("gate %d got no quota with more members than total: %v", g, tight)
		}
	}
	if again := allocateExitShaperQuota(20, false, []int{1, 2, 3}, map[int]int{1: 30, 2: 10, 3: 0}); again[1] != got[1] || again[2] != got[2] || again[3] != got[3] {
		t.Fatalf("allocation must be deterministic: %v vs %v", got, again)
	}
}

func TestExitShaperRebalanceThresholds(t *testing.T) {
	parallelTest(t)
	at := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	prev := &exitShaperQuotaSnapshot{Total: 20, QueueMS: 1500, IdleEvictSec: 120, Members: []int{1, 2}, Quotas: map[string]int{"1": 10, "2": 10}, At: at}
	next := func(q1, q2 int) exitShaperQuotaSnapshot {
		return exitShaperQuotaSnapshot{Total: 20, QueueMS: 1500, IdleEvictSec: 120, Members: []int{1, 2}, Quotas: map[string]int{"1": q1, "2": q2}}
	}
	if shouldRebalanceExitShaper(prev, next(11, 9), at.Add(time.Hour)) {
		t.Fatal("a change below 20% must not rebalance")
	}
	if shouldRebalanceExitShaper(prev, next(14, 6), at.Add(9*time.Minute)) {
		t.Fatal("a large change inside the 10 minute cooldown must not rebalance")
	}
	if !shouldRebalanceExitShaper(prev, next(14, 6), at.Add(10*time.Minute)) {
		t.Fatal("a change of at least 20% after the cooldown must rebalance")
	}
	moved := next(10, 10)
	moved.Members = []int{1, 2, 3}
	if !shouldRebalanceExitShaper(prev, moved, at.Add(time.Minute)) {
		t.Fatal("a membership change must rebalance immediately")
	}
	retuned := next(10, 10)
	retuned.Total = 30
	if !shouldRebalanceExitShaper(prev, retuned, at.Add(time.Minute)) {
		t.Fatal("a config change must rebalance immediately")
	}
	if !shouldRebalanceExitShaper(nil, next(10, 10), at) {
		t.Fatal("no snapshot must compute one")
	}
}

func shaperErrorCode(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func TestExitShaperAPIValidatesKindAndRange(t *testing.T) {
	parallelTest(t)
	_, admin, _ := setupGate(t)
	for _, tc := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"kind": "http", "address": "198.51.100.10", "port": 8080, "max_concurrency": 3}, "shaper_unsupported_kind"},
		{map[string]any{"kind": "socks5", "address": "198.51.100.10", "port": 1080, "max_concurrency": 513}, "invalid_shaper_config"},
		{map[string]any{"kind": "socks5", "address": "198.51.100.10", "port": 1080, "max_concurrency": 5, "queue_ms": 5000}, "invalid_shaper_config"},
		{map[string]any{"kind": "socks5", "address": "198.51.100.10", "port": 1080, "max_concurrency": 5, "idle_evict_sec": 10}, "invalid_shaper_config"},
		{map[string]any{"kind": "socks5", "address": "198.51.100.10", "port": 1080, "max_concurrency": "x"}, "invalid_shaper_config"},
	} {
		if got := shaperErrorCode(mustJSON(t, admin, "POST", "/api/v1/admin/exits", tc.body, 400)); got != tc.code {
			t.Fatalf("body %v: code %q, want %q", tc.body, got, tc.code)
		}
	}
	saved := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "198.51.100.11", "port": 1080, "max_concurrency": 10, "queue_ms": 1200, "idle_evict_sec": 90}, 200)
	if saved["max_concurrency"] != float64(10) || saved["queue_ms"] != float64(1200) || saved["idle_evict_sec"] != float64(90) {
		t.Fatalf("saved shaper fields = %v", saved)
	}
	if v, ok := saved["connections"]; !ok || v != nil {
		t.Fatalf("admin view without any report must show connections as null (unknown), got %v (present=%v)", v, ok)
	}
	id := itoa(int(saved["id"].(float64)))
	patched := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+id, map[string]any{"max_concurrency": 0}, 200)
	if patched["max_concurrency"] != float64(0) || patched["queue_ms"] != float64(1200) {
		t.Fatalf("metadata-only shaper patch = %v", patched)
	}
	if got := shaperErrorCode(mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+id, map[string]any{"queue_ms": 99}, 400)); got != "invalid_shaper_config" {
		t.Fatalf("patch out of range: %q", got)
	}
}

// 普通用户的出口视图不含连接直方图、分摊份额与 VPS 名称；管理员看得到。
func TestExitShaperMemberViewRedactsConnectionsAndGateNames(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)
	gateName := "SECRET-GATE-NAME-W5"
	s.Store.Ent.Gate.UpdateOneID(gid).SetName(gateName).ExecX(ctx)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "shaper-member@example.test", "password": "Passw0rd", "all_nodes": true, "allow_chain": true}, 200)
	uid := int(u["id"].(float64))
	member := &testClient{t: t, router: admin.router}
	mustJSON(t, member, "POST", "/api/v1/auth/login", map[string]any{"email": "shaper-member@example.test", "password": "Passw0rd"}, 200)

	nodeRow := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "name": "shaper-entry", "skip_probe": true}, 200)
	nid := int(nodeRow["id"].(float64))
	e := s.Store.Ent.Exit.Create().SetOwnerUserID(uid).SetKind(entexit.KindSocks5).SetAddress("203.0.113.130").SetPort(1080).
		SetTag("u-shaper").SetPolicyType("ss2022").SetMaxConcurrency(6).SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(uid).SetName("ss2022").SetEntryNodeID(nid).SetExitID(e.ID).SetEnabled(true).SaveX(ctx)
	s.absorbExitConnections(ctx, gid, []contracts.ExitConnStat{{OutboundTag: e.Tag, ActiveTCP: 3, IdleTCP: 1, UDP: 2, ReapedTotal: 4}}, time.Now())
	if _, _, err := s.ensureExitShaperQuota(ctx, e, time.Now(), false); err != nil {
		t.Fatal(err)
	}

	adminView := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(e.ID), nil, 200)
	conns, _ := adminView["connections"].(map[string]any)
	if conns == nil || conns["active_tcp"] != float64(3) || conns["udp"] != float64(2) {
		t.Fatalf("admin connections = %v", adminView["connections"])
	}
	byGate, _ := conns["by_gate"].([]any)
	if len(byGate) != 1 || byGate[0].(map[string]any)["gate_name"] != gateName || byGate[0].(map[string]any)["shaper_quota"] != float64(6) {
		t.Fatalf("admin by_gate = %v", conns["by_gate"])
	}
	if adminView["shaper_quotas"] == nil {
		t.Fatal("admin view must include shaper_quotas")
	}

	for _, path := range []string{"/api/v1/me/exits/" + itoa(e.ID), "/api/v1/me/exits"} {
		w := member.do("GET", path, nil, nil)
		if w.Code != 200 {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body.String())
		}
		body := w.Body.String()
		for _, leak := range []string{`"connections"`, `"shaper_quotas"`, `"by_gate"`, gateName} {
			if strings.Contains(body, leak) {
				t.Fatalf("member view %s leaks %s: %s", path, leak, body)
			}
		}
		if !strings.Contains(body, `"max_concurrency":6`) {
			t.Fatalf("member must still see its own exit limit: %s", body)
		}
	}
}

// 编译配置：限流出口生成准入计划（端口稳定、配额来自分摊），内核配置改连回环；Gate 未声明能力时阻断该出口。
func TestExitShaperCompileGateConfig(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)
	nodeRow := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "name": "shaper-node", "skip_probe": true}, 200)
	nid := int(nodeRow["id"].(float64))
	sealed, err := s.seal("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	e := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetAddress("203.0.113.140").SetPort(1080).SetUsername("alice").SetPassword(sealed).
		SetTag("x-shaper").SetMaxConcurrency(8).SetQueueMs(1200).SetIdleEvictSec(60).SetPinMode(entexit.PinModePinned).SetPinnedGateID(gid).SetEnabled(true).SaveX(ctx)
	if _, err := s.Store.Ent.ExitBinding.Delete().Where(exitbinding.ExitIDEQ(e.ID)).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.ExitBinding.Create().SetExitID(e.ID).SetGateID(gid).SetKind("socks5").SetAddress("203.0.113.140").SetPort(1080).SetUsername("alice").SetPassword(sealed).SaveX(ctx)
	s.Store.Ent.Node.UpdateOneID(nid).SetExitID(e.ID).ExecX(ctx)
	s.Store.Ent.Route.Create().SetGateID(gid).SetExitID(e.ID).SetDomain("domain:shaper.example.test").SaveX(ctx)

	compile := func() contracts.GateConfig {
		t.Helper()
		row := s.Store.Ent.Gate.GetX(ctx, gid)
		cfg, err := s.compileGateConfig(ctx, row)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	// 未声明准入能力：出口与它的规则副本都阻断，不能不受限出站。
	cfg := compile()
	if len(cfg.ExitShapers) != 0 {
		t.Fatalf("gate without the capability got shapers: %v", cfg.ExitShapers)
	}
	for _, o := range cfg.Outbounds {
		if (o.ID == int64(e.ID) || o.RuleID > 0) && o.Protocol != "blackhole" {
			t.Fatalf("shaped outbound %q not blocked on an incapable gate: %+v", o.Tag, o)
		}
	}
	if !strings.Contains(cfg.Meta[e.Tag], "建连准入器") {
		t.Fatalf("missing explicit reason, meta=%v", cfg.Meta)
	}

	caps, _ := s.Store.Tasks.Capabilities(ctx, gid)
	if caps.ConfigFeatures == nil {
		caps.ConfigFeatures = map[string]int{}
	}
	caps.ConfigFeatures[contracts.ConfigExitShaper] = 1
	if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
		t.Fatal(err)
	}
	cfg = compile()
	if len(cfg.ExitShapers) != 2 {
		t.Fatalf("want shapers for the exit and its rule copy, got %+v", cfg.ExitShapers)
	}
	port := cfg.ExitShapers[0].ListenPort
	for _, sp := range cfg.ExitShapers {
		if sp.ListenPort != port || sp.MaxConcurrency != 8 || sp.QueueMS != 1200 || sp.IdleEvictSec != 60 || sp.UpstreamAddr != "203.0.113.140" || sp.UpstreamPort != 1080 {
			t.Fatalf("shaper spec = %+v", sp)
		}
	}
	if again := compile(); again.ExitShapers[0].ListenPort != port {
		t.Fatalf("shaper port must be stable across compiles: %d -> %d", port, again.ExitShapers[0].ListenPort)
	}
	managed, err := s.gateManagedPortsDB(ctx, s.Store.Ent, s.Store.Ent.Gate.GetX(ctx, gid))
	if err != nil || !managed[port] {
		t.Fatalf("shaper port %d not reserved among managed ports (%v)", port, err)
	}
	out, err := kernelconf.Build(cfg, kernelconf.Options{Now: time.Now()})
	if err != nil {
		t.Fatalf("kernel build with shapers: %v", err)
	}
	body := string(out.Xray) + string(out.Singbox)
	if strings.Contains(body, "203.0.113.140") {
		t.Fatalf("kernel config still dials the shaped upstream directly")
	}

	// 取消上限：准入计划与端口一并回收。
	s.Store.Ent.Exit.UpdateOneID(e.ID).SetMaxConcurrency(0).ExecX(ctx)
	if cfg = compile(); len(cfg.ExitShapers) != 0 {
		t.Fatalf("shapers remain after removing the limit: %+v", cfg.ExitShapers)
	}
	if managed, _ = s.gateManagedPortsDB(ctx, s.Store.Ent, s.Store.Ent.Gate.GetX(ctx, gid)); managed[port] {
		t.Fatal("shaper port still reserved after removing the limit")
	}
}

// 不限入口的出口在多台 Gate 间按需求分摊；变化 < 20% 或冷却未到不重算，重算只推进份额变化的 Gate。
func TestExitShaperUnrestrictedSplitAndCooldown(t *testing.T) {
	parallelTest(t)
	s, admin, g1 := setupGate(t)
	ctx := t.Context()
	g2 := pairFakeGate(t, admin)
	a, b := int(g1.id), int(g2.id)
	e := s.Store.Ent.Exit.Create().SetKind(entexit.KindSocks5).SetAddress("203.0.113.150").SetPort(1080).SetTag("x-split").SetMaxConcurrency(20).SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Route.Create().SetGateID(a).SetExitID(e.ID).SetDomain("domain:a.example.test").SaveX(ctx)
	r := s.Store.Ent.Route.Create().SetGateID(b).SetExitID(e.ID).SetDomain("domain:b.example.test").SaveX(ctx)
	t0 := time.Now()
	s.absorbExitConnections(ctx, a, []contracts.ExitConnStat{{OutboundTag: e.Tag, ActiveTCP: 12}}, t0)
	// 规则计量副本的需求并入所属出口。
	s.absorbExitConnections(ctx, b, []contracts.ExitConnStat{{OutboundTag: "rule-" + itoa(r.ID), ActiveTCP: 4}}, t0)

	snap, _, err := s.ensureExitShaperQuota(ctx, e, t0, false)
	if err != nil {
		t.Fatal(err)
	}
	qa, _ := snap.quota(a)
	qb, _ := snap.quota(b)
	if qa+qb != 20 || qa <= qb || qb < exitShaperMinShare {
		t.Fatalf("split = %d/%d, want demand-weighted total 20 with floor", qa, qb)
	}
	revA, revB := s.Store.Ent.Gate.GetX(ctx, a).ConfigRevision, s.Store.Ent.Gate.GetX(ctx, b).ConfigRevision

	// 需求翻转但仍在冷却期内：不重算、零写入、不推进版本。
	s.absorbExitConnections(ctx, b, []contracts.ExitConnStat{{OutboundTag: "rule-" + itoa(r.ID), ActiveTCP: 40}}, t0.Add(time.Minute))
	_, changed, err := s.ensureExitShaperQuota(ctx, e, t0.Add(5*time.Minute), true)
	if err != nil || len(changed) != 0 {
		t.Fatalf("inside cooldown: changed=%v err=%v", changed, err)
	}
	// 冷却期过后：重算并只推进份额变化的 Gate。
	if err = s.rebalanceExitShaperQuotas(ctx, t0.Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}
	_, after, _ := s.loadExitShaperQuota(ctx, e.ID)
	na, _ := after.quota(a)
	nb, _ := after.quota(b)
	if nb <= qb || na+nb != 20 {
		t.Fatalf("rebalanced split = %d/%d, want b to grow", na, nb)
	}
	if s.Store.Ent.Gate.GetX(ctx, a).ConfigRevision <= revA || s.Store.Ent.Gate.GetX(ctx, b).ConfigRevision <= revB {
		t.Fatal("gates whose share changed must get a new config revision")
	}
	// 稳定后再巡检：零变化。
	_, changed, err = s.ensureExitShaperQuota(ctx, e, t0.Add(30*time.Minute), true)
	if err != nil || len(changed) != 0 {
		t.Fatalf("steady state rebalanced again: changed=%v err=%v", changed, err)
	}
}

// 老 Gate 只声明 concurrency.probe v1：任务版本升到 2 后不再派给它。
func TestConcurrencyProbeTaskVersionTwo(t *testing.T) {
	parallelTest(t)
	if v := contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe); v != 2 {
		t.Fatalf("concurrency.probe schema version = %d, want 2", v)
	}
	if _, err := contracts.NewTaskRequest(contracts.TaskConcurrencyProbe, 1); err == nil {
		t.Fatal("version 1 concurrency.probe payload must be rejected")
	}
	s, _, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)
	caps, _ := s.Store.Tasks.Capabilities(ctx, gid)
	if caps.Tasks == nil {
		caps.Tasks = map[string]int{}
	}
	caps.Tasks[contracts.TaskConcurrencyProbe] = 1
	if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
		t.Fatal(err)
	}
	row := s.Store.Ent.Gate.GetX(ctx, gid)
	if ok, err := s.gateSupportsTask(ctx, row, contracts.TaskConcurrencyProbe); err != nil || ok {
		t.Fatalf("v1 gate must not be treated as supporting concurrency.probe v2 (ok=%v err=%v)", ok, err)
	}
	grantGateConcurrencyCap(t, s, gid)
	if ok, _ := s.gateSupportsTask(ctx, row, contracts.TaskConcurrencyProbe); !ok {
		t.Fatal("v2 gate must be supported")
	}
}

// pickConcurrencyProbeGate 的在线与资格判定只经 gateEligibilityBatch，不再手写 colocated / gateOnline。
func TestConcurrencyProbePickerUsesEligibilityBatch(t *testing.T) {
	parallelTest(t)
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "concurrency_probe.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var fn *ast.FuncDecl
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == "pickConcurrencyProbeGate" {
			fn = f
		}
	}
	if fn == nil {
		t.Fatal("pickConcurrencyProbeGate not found")
	}
	calls := map[string]int{}
	ast.Inspect(fn, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			switch f := c.Fun.(type) {
			case *ast.Ident:
				calls[f.Name]++
			case *ast.SelectorExpr:
				calls[f.Sel.Name]++
			}
		}
		return true
	})
	if calls["gateEligibilityBatch"] == 0 {
		t.Fatal("pickConcurrencyProbeGate must call gateEligibilityBatch")
	}
	for _, banned := range []string{"colocated", "gateOnline"} {
		if calls[banned] > 0 {
			t.Fatalf("pickConcurrencyProbeGate still hand-checks %s", banned)
		}
	}
}

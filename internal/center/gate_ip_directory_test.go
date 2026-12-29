package center

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

func TestGateIPDirectoryMultiIPAndPullPath(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	const (
		multiHost = "multi-gate.example.test"
		ipv4A     = "198.51.100.11"
		ipv4B     = "198.51.100.12"
		ipv6A     = "2001:db8::11"
		gateName  = "Multi-IP-VPS"
	)
	s.hooks.lookupPublicHost = func(_ context.Context, host string) ([]net.IP, error) {
		if host == multiHost {
			return []net.IP{net.ParseIP(ipv4A), net.ParseIP(ipv4B), net.ParseIP(ipv6A)}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}

	g1 := pairFakeGate(t, admin)
	g1Row := s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetName(gateName).SetPublicHost(multiHost).SetStatus(gate.StatusActive).SaveX(ctx)
	g2 := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g2.id)).SetName("Higher-ID-VPS").SetPublicHost(ipv4A).SetStatus(gate.StatusActive).ExecX(ctx)
	s.invalidateGateIPDirectory()

	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatalf("gateIPDirectorySnapshot() known=%v dir=%v, want known directory", known, dir)
	}
	if dir.ActiveGateCount != 2 || dir.UnresolvedActive != 0 {
		t.Fatalf("counts: active=%d unresolved=%d, want 2/0", dir.ActiveGateCount, dir.UnresolvedActive)
	}

	for _, raw := range []string{ipv4A, ipv4B, ipv6A} {
		addr := netip.MustParseAddr(raw)
		entry, ok := dir.Lookup(addr)
		if !ok || entry.GateID != g1Row.ID || entry.Name != gateName {
			t.Fatalf("Lookup(%s) = (%+v, %v), want gate %d (%s)", raw, entry, ok, g1Row.ID, gateName)
		}
	}
	all := dir.AllAddrs()
	if len(all) != 3 {
		t.Fatalf("AllAddrs() = %v, want 3 unique addrs", all)
	}

	// IPv4-mapped IPv6 也应命中规范化后的 IPv4 地址。
	if entry, ok := dir.Lookup(netip.MustParseAddr("::ffff:" + ipv4B)); !ok || entry.GateID != g1Row.ID {
		t.Fatalf("Lookup(v4-mapped %s) = (%+v, %v), want gate %d", ipv4B, entry, ok, g1Row.ID)
	}

	// 三个来源（含带方括号 IPv6）都应判为 proxy 且归属 Gate 1（冲突地址取最小 GateID）。
	for _, src := range []string{ipv4A, ipv4B, "[" + ipv6A + "]"} {
		path, via := s.classifyPullPath(ctx, src)
		if path != "proxy" || via == nil || *via != g1Row.ID {
			t.Fatalf("classifyPullPath(%q) = (%q, %v), want (proxy, %d)", src, path, via, g1Row.ID)
		}
	}

	// pullView: 管理员可见 via_gate_name；普通用户不得暴露 Gate 名或来源 IP。
	gid := g1Row.ID
	p := &ent.SubPull{At: time.Now().UTC(), Path: "proxy", IP: ipv4B, ViaGateID: &gid, Status: "ok"}
	gateNames, err := s.gateNamesByID(ctx, []int{gid})
	if err != nil {
		t.Fatalf("gateNamesByID failed: %v", err)
	}
	adminView := s.pullView(ctx, p, true, gateNames)
	if adminView["via_gate_name"] != gateName {
		t.Fatalf("admin pullView via_gate_name = %v, want %q", adminView["via_gate_name"], gateName)
	}
	userView := s.pullView(ctx, p, false, gateNames)
	for _, forbidden := range []string{"via_gate_name", "ip", "place", "org"} {
		if _, exists := userView[forbidden]; exists {
			t.Fatalf("user pullView leaked %q: %#v", forbidden, userView)
		}
	}
}

func TestGateIPDirectoryColdStartDBError(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("203.0.113.55").SetStatus(gate.StatusActive).ExecX(ctx)

	s.Store.Ent.Gate.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			return nil, errors.New("db unavailable")
		})
	}))

	dir, known := s.gateIPDirectorySnapshot(ctx)
	if known || dir != nil {
		t.Fatalf("cold start DB error: dir=%+v known=%v, want (nil, false)", dir, known)
	}
	ips, ok := s.cachedGateIPs(ctx)
	if ok || len(ips) != 0 {
		t.Fatalf("cold start DB error cachedGateIPs = (%v, %v), want (nil, false)", ips, ok)
	}
	path, via := s.classifyPullPath(ctx, "198.51.100.99")
	if path != "" || via != nil {
		t.Fatalf("cold start classifyPullPath = (%q, %v), want unknown", path, via)
	}
}

func TestGateIPDirectoryInvalidateOnDelete(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("198.51.100.41").SetStatus(gate.StatusActive).ExecX(ctx)
	s.invalidateGateIPDirectory()

	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		t.Fatal("expected known directory before delete")
	}
	if _, hit := dir.Lookup(netip.MustParseAddr("198.51.100.41")); !hit {
		t.Fatal("expected gate IP present before delete")
	}

	mustJSON(t, admin, "DELETE", "/api/v1/admin/gates/"+itoa(int(g.id)), map[string]any{}, http.StatusOK)

	after, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		t.Fatal("expected known directory after delete")
	}
	if _, hit := after.Lookup(netip.MustParseAddr("198.51.100.41")); hit {
		t.Fatal("deleted gate IP still present in directory immediately after delete")
	}
}

func TestGateIPDirectoryInvalidateOnUpdatePublicHost(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("198.51.100.21").SetStatus(gate.StatusActive).ExecX(ctx)
	s.invalidateGateIPDirectory()

	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		t.Fatal("expected known directory before update")
	}
	if _, hit := dir.Lookup(netip.MustParseAddr("198.51.100.21")); !hit {
		t.Fatal("expected old IP present before update")
	}

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(g.id)), map[string]any{
		"public_host": "198.51.100.22",
	}, http.StatusOK)

	after, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		t.Fatal("expected known directory after update")
	}
	if _, hit := after.Lookup(netip.MustParseAddr("198.51.100.21")); hit {
		t.Fatal("old public_host IP still hit immediately after update")
	}
	if entry, hit := after.Lookup(netip.MustParseAddr("198.51.100.22")); !hit || entry.GateID != int(g.id) {
		t.Fatalf("new public_host IP Lookup = (%+v, %v), want gate %d", entry, hit, g.id)
	}
}

func TestGateIPDirectoryInvalidateOnRevoke(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("198.51.100.61").SetStatus(gate.StatusActive).ExecX(ctx)
	s.invalidateGateIPDirectory()

	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		t.Fatal("expected known directory before revoke")
	}
	if _, hit := dir.Lookup(netip.MustParseAddr("198.51.100.61")); !hit {
		t.Fatal("expected gate IP present before revoke")
	}

	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(g.id))+"/revoke", nil, http.StatusOK)

	after, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		t.Fatal("expected known directory after revoke")
	}
	if _, hit := after.Lookup(netip.MustParseAddr("198.51.100.61")); hit {
		t.Fatal("revoked gate IP still present in directory immediately after revoke")
	}
}

func TestGateIPDirectoryColdStartDNSAllFail(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	const host = "cold-fail.example.test"
	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetName("ColdFail").SetPublicHost(host).SetStatus(gate.StatusActive).ExecX(ctx)

	s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
		return []string{"panel.example.test"}, nil
	}
	s.invalidateCFEdge()

	var dnsCalls atomic.Int32
	var shouldFail atomic.Bool
	shouldFail.Store(true)
	s.hooks.lookupPublicHost = func(_ context.Context, h string) ([]net.IP, error) {
		dnsCalls.Add(1)
		if shouldFail.Load() {
			return nil, &net.DNSError{Err: "server misbehaving", Name: h, IsTemporary: true}
		}
		return []net.IP{net.ParseIP("198.51.100.77")}, nil
	}

	// 冷启动 DNS 全失败：不得置 gateLoaded=true，必须返回 known=false 并进入退避。
	dir, known := s.gateIPDirectorySnapshot(ctx)
	if known || dir != nil {
		t.Fatalf("cold start all DNS fail: dir=%+v known=%v, want (nil, false)", dir, known)
	}
	s.cfEdge.mu.Lock()
	loaded := s.cfEdge.gateLoaded
	retryAt := s.cfEdge.gateRetryAt
	s.cfEdge.mu.Unlock()
	if loaded {
		t.Fatal("cold start all DNS fail set gateLoaded=true, want false")
	}
	if !retryAt.After(time.Now()) {
		t.Fatalf("expected backoff retryAt in future, got %v", retryAt)
	}

	// 中间件必须失败开放，不得拦成 403。
	router := s.Router()
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.test/api/v1/ip", nil)
	req.Host = "panel.example.test"
	req.RemoteAddr = "127.0.0.1:42001"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "198.51.100.77")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("cold start DNS failure middleware blocked gate: status=%d body=%s", w.Code, w.Body.String())
	}
	if got := dnsCalls.Load(); got != 1 {
		t.Fatalf("expected 1 DNS lookup during backoff window, got %d", got)
	}

	// 退避到期且 DNS 恢复后，下次读取应能成功加载。
	shouldFail.Store(false)
	s.cfEdge.mu.Lock()
	s.cfEdge.gateRetryAt = time.Now().Add(-time.Second)
	s.cfEdge.mu.Unlock()

	dir, known = s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatalf("after DNS recovery: dir=%+v known=%v, want known", dir, known)
	}
	if entry, hit := dir.Lookup(netip.MustParseAddr("198.51.100.77")); !hit || entry.GateID != int(g.id) {
		t.Fatalf("after DNS recovery Lookup = (%+v, %v), want gate %d", entry, hit, g.id)
	}
}

func TestGateIPDirectoryWarmPartialDNSFailureRetainsOldAddrAndAlerts(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	const (
		hostA = "gate-a.example.test"
		hostB = "gate-b.example.test"
		ipA   = "198.51.100.31"
		ipB1  = "198.51.100.32"
		ipB2  = "198.51.100.33"
	)
	gA := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(gA.id)).SetName("VPS-A").SetPublicHost(hostA).SetStatus(gate.StatusActive).ExecX(ctx)
	gB := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(gB.id)).SetName("VPS-B").SetPublicHost(hostB).SetStatus(gate.StatusActive).ExecX(ctx)
	s.invalidateGateIPDirectory()

	var failA atomic.Bool
	var bNew atomic.Bool
	s.hooks.lookupPublicHost = func(_ context.Context, h string) ([]net.IP, error) {
		switch h {
		case hostA:
			if failA.Load() {
				return nil, &net.DNSError{Err: "SERVFAIL", Name: h, IsTemporary: true}
			}
			return []net.IP{net.ParseIP(ipA)}, nil
		case hostB:
			if bNew.Load() {
				return []net.IP{net.ParseIP(ipB2)}, nil
			}
			return []net.IP{net.ParseIP(ipB1)}, nil
		default:
			return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
		}
	}

	// 热态首次加载成功。
	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatal("warm load failed")
	}
	if _, hit := dir.Lookup(netip.MustParseAddr(ipA)); !hit {
		t.Fatal("expected Gate A IP in warm directory")
	}

	// 过期后仅 Gate A 解析失败、Gate B 更新为新 IP。
	failA.Store(true)
	bNew.Store(true)
	s.cfEdge.mu.Lock()
	s.cfEdge.gateAt = time.Now().Add(-cfEdgeGateIPsCacheTTL - time.Second)
	s.cfEdge.mu.Unlock()

	dir, known = s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatal("partial DNS failure returned unknown")
	}
	if entry, hit := dir.Lookup(netip.MustParseAddr(ipA)); !hit || entry.GateID != int(gA.id) {
		t.Fatalf("Gate A old IP %s lost on partial DNS failure: (%+v, %v)", ipA, entry, hit)
	}
	if entry, hit := dir.Lookup(netip.MustParseAddr(ipB2)); !hit || entry.GateID != int(gB.id) {
		t.Fatalf("Gate B new IP %s missing after partial refresh: (%+v, %v)", ipB2, entry, hit)
	}

	// 告警 cf.edge.gate_resolve 必须可见且指向失败主机。
	conds, err := s.cfAlertConditions(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	var resolveAlert *alertCondition
	for i := range conds {
		if conds[i].Kind == "cf.edge.gate_resolve" {
			resolveAlert = &conds[i]
			break
		}
	}
	if resolveAlert == nil || resolveAlert.Severity != "warning" || !strings.Contains(resolveAlert.Detail, hostA) {
		t.Fatalf("expected warning cf.edge.gate_resolve mentioning %s, got %+v", hostA, conds)
	}

	// DNS 恢复、退避到期后重新加载：告警应清除。
	failA.Store(false)
	s.cfEdge.mu.Lock()
	s.cfEdge.gateRetryAt = time.Now().Add(-time.Second)
	s.cfEdge.mu.Unlock()

	dir, known = s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatal("recovery load failed")
	}
	conds, err = s.cfAlertConditions(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range conds {
		if c.Kind == "cf.edge.gate_resolve" && c.Severity != "" {
			t.Fatalf("expected cf.edge.gate_resolve cleared after recovery, got %+v", c)
		}
	}
}

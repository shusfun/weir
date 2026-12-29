package center

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

// TestBatch2CBProxyRoutesMissingGateCached 验证 proxyViewWithOrigin 对同一缺失 GateID 在单次请求内
// 只查询一次数据库（NotFound 写入 nil 负缓存）。
func TestBatch2CBProxyRoutesMissingGateCached(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	gid := int(g.id)
	s.Store.Ent.Gate.UpdateOneID(gid).SetStatus(gate.StatusActive).ExecX(ctx)

	ex := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetTag("neg-cache-exit").
		SetAddress("203.0.113.20").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	n1 := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(ex.ID).
		SetName("neg-cache-1").
		SetKernel("xray").
		SetProtocol("vless").
		SetNetwork("tcp").
		SetSecurity("none").
		SetPort(24441).
		SetEnabled(true).
		SaveX(ctx)
	n2 := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(ex.ID).
		SetName("neg-cache-2").
		SetKernel("xray").
		SetProtocol("vless").
		SetNetwork("tcp").
		SetSecurity("none").
		SetPort(24442).
		SetEnabled(true).
		SaveX(ctx)

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "neg-cache@example.test",
		"node_ids": []int{n1.ID, n2.ID},
	}, 200)
	uid := int(uResp["id"].(float64))
	u := s.Store.Ent.User.GetX(ctx, uid)

	var gateLookups atomic.Int32
	s.hooks.faultHook = func(site string) error {
		if site == "proxyViewWithOrigin.gateGet" {
			gateLookups.Add(1)
			return &ent.NotFoundError{}
		}
		return nil
	}

	if _, err := s.proxyView(ctx, u, true); err != nil {
		t.Fatalf("proxyView() error = %v", err)
	}
	if got := gateLookups.Load(); got != 1 {
		t.Fatalf("missing gate lookup count = %d, want 1", got)
	}
}

// TestBatch2CBActiveSubOverrideNoStaleBackfill 验证 activeSubOverride 查库与回填之间
// 发生并发 clearSubOverride 时，不会将旧快照回填进缓存，也不会返回旧覆盖。
func TestBatch2CBActiveSubOverrideNoStaleBackfill(t *testing.T) {
	var onBackfill atomic.Pointer[func(int)]
	s, admin := newInstalledServer(t, func(s *Server) {
		s.hooks.subOverrideBeforeBackfill = func(hookUID int) {
			if fn := onBackfill.Load(); fn != nil {
				(*fn)(hookUID)
			}
		}
	})
	ctx := t.Context()

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "override-race@example.test",
	}, 200)
	uid := int(uResp["id"].(float64))

	_, inputs, digest, err := canonicalSnapshotInputs(contracts.ProxyPolicy{})
	if err != nil {
		t.Fatalf("canonicalSnapshotInputs failed: %v", err)
	}
	snap := s.Store.Ent.SubSnapshot.Create().
		SetUserID(uid).
		SetDigest(digest).
		SetInputs(inputs).
		SetCreatedAt(time.Now().UTC()).
		SaveX(ctx)
	if err := s.restoreSubSnapshot(ctx, uid, uid, snap.ID); err != nil {
		t.Fatalf("restoreSubSnapshot failed: %v", err)
	}

	// 逐出缓存，迫使下一次 activeSubOverride 走查库回填路径。
	s.subSnapshots.evictUsers(s.Store, []int{uid})

	var cleared atomic.Bool
	trigger := func(hookUID int) {
		if hookUID == uid && cleared.CompareAndSwap(false, true) {
			if err := s.clearSubOverride(ctx, uid, "concurrent-clear"); err != nil {
				t.Errorf("concurrent clearSubOverride failed: %v", err)
			}
		}
	}
	onBackfill.Store(&trigger)
	t.Cleanup(func() { onBackfill.Store(nil) })

	got, err := s.activeSubOverride(ctx, uid)
	if err != nil {
		t.Fatalf("activeSubOverride error = %v", err)
	}
	if !cleared.Load() {
		t.Fatal("expected concurrent clear hook to fire")
	}
	if got != nil {
		t.Fatalf("activeSubOverride returned stale snapshot id=%d after concurrent clear, want nil", got.ID)
	}
	cached, err := s.activeSubOverride(ctx, uid)
	if err != nil {
		t.Fatalf("subsequent activeSubOverride error = %v", err)
	}
	if cached != nil {
		t.Fatalf("cache was polluted with stale snapshot id=%d after concurrent clear, want nil", cached.ID)
	}
}

// TestBatch2CBGateIPColdStartStaleRetriesExhausted 验证冷启动（loaded == false）下连续 3 次
// 重试均被代次抢占时：返回 (nil, false)、DNS 尝试 4 次，并记录 gate_ip_directory.stale_retry_exhausted。
func TestBatch2CBGateIPColdStartStaleRetriesExhausted(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetName("ColdExhaust").
		SetPublicHost("cold-exhaust.example.test").
		SetStatus(gate.StatusActive).
		ExecX(ctx)

	var lookups atomic.Int32
	s.hooks.lookupPublicHost = func(_ context.Context, _ string) ([]net.IP, error) {
		lookups.Add(1)
		s.invalidateGateIPDirectory()
		return []net.IP{net.ParseIP("203.0.113.99")}, nil
	}

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	s.invalidateGateIPDirectory()
	got, known := s.gateIPDirectorySnapshot(ctx)
	if known || got != nil {
		t.Fatalf("cold-start exhausted refresh = (dir=%+v, known=%v), want (nil, false)", got, known)
	}
	if n := lookups.Load(); n != 4 {
		t.Fatalf("lookup attempts = %d, want 4 (1 initial + 3 retries)", n)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, "gate_ip_directory.stale_retry_exhausted") {
		t.Fatalf("expected operationStage gate_ip_directory.stale_retry_exhausted in logs, got:\n%s", logged)
	}
	if !strings.Contains(logged, "loaded=false") {
		t.Fatalf("expected loaded=false in stale_retry_exhausted log, got:\n%s", logged)
	}
}

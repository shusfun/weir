package center

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

// TestBatch2A2GateIPWarmStaleGenBlocksNonCF 验证热态加载过程中被 invalidateGateIPDirectory 抢占时，
// 不会退化为 known:false 而放行非 CF、非 Gate 对端流量，并会按新代次重试发布最新目录。
func TestBatch2A2GateIPWarmStaleGenBlocksNonCF(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetName("WarmStale").
		SetPublicHost("warm-stale.example.test").
		SetStatus(gate.StatusActive).
		ExecX(ctx)

	hosts := []string{"weir.example.test"}
	s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
		return hosts, nil
	}
	s.invalidateCFEdge()

	var currentIP atomic.Value
	currentIP.Store("203.0.113.55")
	var invalidateOnce atomic.Bool
	var lookups atomic.Int32
	s.hooks.lookupPublicHost = func(_ context.Context, _ string) ([]net.IP, error) {
		lookups.Add(1)
		if invalidateOnce.CompareAndSwap(true, false) {
			currentIP.Store("203.0.113.56")
			s.invalidateGateIPDirectory()
			return []net.IP{net.ParseIP("203.0.113.55")}, nil
		}
		return []net.IP{net.ParseIP(currentIP.Load().(string))}, nil
	}

	// 先完成一次热态成功加载。
	s.invalidateGateIPDirectory()
	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatalf("initial warm load failed: dir=%+v known=%v", dir, known)
	}
	if _, hit := dir.Lookup(netip.MustParseAddr("203.0.113.55")); !hit {
		t.Fatalf("initial warm load missing expected gate IP 203.0.113.55")
	}

	// 下一次刷新期间触发 invalidateGateIPDirectory，模拟撤销/新增 Gate 并发抢占。
	invalidateOnce.Store(true)
	s.invalidateGateIPDirectory()
	router := s.Router()

	req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/api/v1/ip", nil)
	req.Host = "weir.example.test"
	req.RemoteAddr = "127.0.0.1:43001"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "edge_origin_forbidden") {
		t.Fatalf("non-cf peer bypassed cf_edge during warm stale-gen refresh: status=%d body=%s", w.Code, w.Body.String())
	}

	// 重试后目录应已更新到新 IP，且旧 IP 不再命中。
	after, known := s.gateIPDirectorySnapshot(ctx)
	if !known || after == nil {
		t.Fatalf("after retry: dir=%+v known=%v, want known", after, known)
	}
	if _, hit := after.Lookup(netip.MustParseAddr("203.0.113.56")); !hit {
		t.Fatalf("expected retried directory to contain new IP 203.0.113.56")
	}
	if _, hit := after.Lookup(netip.MustParseAddr("203.0.113.55")); hit {
		t.Fatalf("stale IP 203.0.113.55 remained in retried directory")
	}
	if got := lookups.Load(); got != 3 {
		t.Fatalf("lookup count = %d, want 3 (1 initial warm load + 1 stale refresh + 1 retry)", got)
	}
}

// TestBatch2A2GateIPWarmStaleRetriesExhausted 验证热态下连续 3 次重试均被抢占时：
// 1. 返回最近一次已发布目录且 known:true；
// 2. DNS 尝试次数为 1（首次）+ 3（重试）= 4 次；
// 3. 记录 operationStage "gate_ip_directory.stale_retry_exhausted"。
func TestBatch2A2GateIPWarmStaleRetriesExhausted(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetName("WarmExhaust").
		SetPublicHost("warm-exhaust.example.test").
		SetStatus(gate.StatusActive).
		ExecX(ctx)

	var keepInvalidating atomic.Bool
	var lookups atomic.Int32
	s.hooks.lookupPublicHost = func(_ context.Context, _ string) ([]net.IP, error) {
		if keepInvalidating.Load() {
			lookups.Add(1)
			s.invalidateGateIPDirectory()
			return []net.IP{net.ParseIP("203.0.113.88")}, nil
		}
		return []net.IP{net.ParseIP("203.0.113.77")}, nil
	}

	s.invalidateGateIPDirectory()
	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatalf("initial warm load failed: dir=%+v known=%v", dir, known)
	}

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))) // 改全局 logger，不能并行
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	keepInvalidating.Store(true)
	s.invalidateGateIPDirectory()

	got, known := s.gateIPDirectorySnapshot(ctx)
	if !known || got == nil {
		t.Fatalf("exhausted warm stale-gen refresh returned (dir=%+v, known=%v), want last published dir with known=true", got, known)
	}
	if _, hit := got.Lookup(netip.MustParseAddr("203.0.113.77")); !hit {
		t.Fatalf("expected last published IP 203.0.113.77 to remain in returned dir")
	}
	if _, hit := got.Lookup(netip.MustParseAddr("203.0.113.88")); hit {
		t.Fatalf("unpublished stale IP 203.0.113.88 leaked into returned dir")
	}
	if n := lookups.Load(); n != 4 {
		t.Fatalf("lookup attempts = %d, want 4 (1 initial + 3 retries)", n)
	}
	if !strings.Contains(logBuf.String(), "gate_ip_directory.stale_retry_exhausted") {
		t.Fatalf("expected operationStage gate_ip_directory.stale_retry_exhausted in logs, got:\n%s", logBuf.String())
	}
}

// TestBatch2A2ExitBindingGateLookupError 验证 exitProbeView 对非 NotFound 的 gate 查询错误显式上抛，
// 对 NotFound 则跳过 probe_source_gate_name 而不报错。
func TestBatch2A2ExitBindingGateLookupError(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	r := s.liveNodeViewReader(ctx)
	// NotFound: 应跳过而不报错。
	m, err := r.exitProbeView(exitProbe{Location: "gate", GateID: 999999})
	if err != nil {
		t.Fatalf("exitProbeView with NotFound gate returned error = %v, want nil", err)
	}
	if _, exists := m["probe_source_gate_name"]; exists {
		t.Fatalf("exitProbeView with NotFound gate set probe_source_gate_name: %#v", m)
	}

	// 非 NotFound 错误: 必须上抛。
	boom := errors.New("gate db boom")
	s.Store.Ent.Gate.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			return nil, boom
		})
	}))
	if _, err := r.exitProbeView(exitProbe{Location: "gate", GateID: 1}); !errors.Is(err, boom) {
		t.Fatalf("exitProbeView with DB error = %v, want %v", err, boom)
	}
}

// TestBatch2A2ExitViewCorruptKVReturns503 验证 source_exit.exitView 遇到损坏 KV 时返回 error，
// 由上层 HTTP 接口返回 503 query_failed，而不是返回带 "error" 字段的 map 与 200。
func TestBatch2A2ExitViewCorruptKVReturns503(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	ex := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSource).
		SetTag("corrupt-exit-view").
		SaveX(ctx)
	if err := s.Store.KV.Set(ctx, sourceExitKey(exitOwner(ex.ID)), "{broken-json", 0); err != nil {
		t.Fatalf("seed corrupt source exit KV: %v", err)
	}

	res := admin.do("GET", "/api/v1/admin/exits/"+itoa(ex.ID), nil, nil)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/v1/admin/exits/%d = %d %s, want 503 query_failed", ex.ID, res.Code, res.Body.String())
	}
	if !strings.Contains(res.Body.String(), "query_failed") {
		t.Fatalf("expected query_failed in 503 body, got %s", res.Body.String())
	}
}

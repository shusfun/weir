package center

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

// P1-5: 回环判断与转发头检查一致（含空值转发头键、IPv4/IPv6/mapped-IPv6 回环与非回环）。
func TestBatch2ALoopbackAndForwardedHeaders(t *testing.T) {
	parallelTest(t)

	makeCtx := func(remoteAddr string, headers map[string]string) *gin.Context {
		req := httptest.NewRequest(http.MethodGet, "http://center.example.test/api/v1/public", nil)
		req.RemoteAddr = remoteAddr
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return &gin.Context{Request: req}
	}

	cases := []struct {
		name      string
		addr      string
		headers   map[string]string
		wantLoop  bool
		wantDSHOK bool
	}{
		{name: "ipv4 loopback direct", addr: "127.0.0.1:5000", wantLoop: true, wantDSHOK: true},
		{name: "ipv6 loopback direct", addr: "[::1]:5000", wantLoop: true, wantDSHOK: true},
		{name: "ipv4-mapped ipv6 loopback direct", addr: "[::ffff:127.0.0.1]:5000", wantLoop: true, wantDSHOK: true},
		{name: "ipv4 loopback with XFF", addr: "127.0.0.1:5000", headers: map[string]string{"X-Forwarded-For": "198.51.100.1"}, wantLoop: false, wantDSHOK: false},
		{name: "ipv4 loopback with empty XFF key", addr: "127.0.0.1:5000", headers: map[string]string{"X-Forwarded-For": ""}, wantLoop: false, wantDSHOK: false},
		{name: "ipv6 loopback with Forwarded", addr: "[::1]:5000", headers: map[string]string{"Forwarded": "for=198.51.100.1"}, wantLoop: false, wantDSHOK: false},
		{name: "non-loopback direct", addr: "198.51.100.10:5000", wantLoop: false, wantDSHOK: false},
		{name: "non-loopback with XFP https", addr: "198.51.100.10:5000", headers: map[string]string{"X-Forwarded-Proto": "https"}, wantLoop: false, wantDSHOK: false},
		{name: "ipv4 loopback with XFP https", addr: "127.0.0.1:5000", headers: map[string]string{"X-Forwarded-Proto": "https"}, wantLoop: false, wantDSHOK: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := makeCtx(tc.addr, tc.headers)
			if got := directLoopback(c); got != tc.wantLoop {
				t.Errorf("directLoopback() = %v, want %v", got, tc.wantLoop)
			}
			if got := dshTransport(c.Request); got != tc.wantDSHOK {
				t.Errorf("dshTransport() = %v, want %v", got, tc.wantDSHOK)
			}
		})
	}
}

// P1-7: migratePolicyJSON 与 loadPolicy 遇到损坏 JSON 时必须返回错误，不能静默重置为默认值。
func TestBatch2APolicyDecodeErrorsSurfaced(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	t.Run("decodeSubSnapshotPolicy rejects corrupted legacy custom field", func(t *testing.T) {
		snap := &ent.SubSnapshot{
			Inputs: map[string]any{
				"version": 1,
				"custom":  "not-an-object",
			},
		}
		if _, err := decodeSubSnapshotPolicy(snap); err == nil {
			t.Fatal("decodeSubSnapshotPolicy accepted corrupted legacy custom field, want error")
		}
	})

	t.Run("effectivePolicy rejects corrupted user proxy_policy without overwriting", func(t *testing.T) {
		corrupted := map[string]any{"groups": "not-an-array"}
		u := s.Store.Ent.User.Create().
			SetEmail("corrupt-policy@example.test").
			SetPasswordHash("x").
			SetProxyPolicy(corrupted).
			SaveX(ctx)

		if _, _, err := s.effectivePolicy(ctx, u, nil, true); err == nil {
			t.Fatal("effectivePolicy silently reset corrupted proxy_policy to default, want error")
		}

		reloaded := s.Store.Ent.User.GetX(ctx, u.ID)
		if got, ok := reloaded.ProxyPolicy["groups"].(string); !ok || got != "not-an-array" {
			t.Fatalf("corrupted proxy_policy was mutated in DB: %#v", reloaded.ProxyPolicy)
		}
	})
}

// P1-7: decodeStrict 遇到不可编码的 map 值必须暴露 json.Marshal 错误，而非静默变成 EOF。
func TestBatch2APublicPagesDecodeStrictMarshalError(t *testing.T) {
	parallelTest(t)
	var d publicPageData
	err := decodeStrict(map[string]any{"bad": make(chan int)}, &d)
	var ute *json.UnsupportedTypeError
	if !errors.As(err, &ute) {
		t.Fatalf("decodeStrict err = %v (%T), want *json.UnsupportedTypeError", err, err)
	}
}

// P1-7: resolveSpec 不得吞掉 ParseLinks 错误；refreshSourceExit 不得吞掉已损坏的 KV 缓存并覆盖写入。
func TestBatch2ASourceExitErrorsSurfaced(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	src := s.Store.Ent.SubSource.Create().
		SetName("BrokenSub").
		SetURL("https://example.test/sub").
		SaveX(ctx)
	cache := kvCache{s}
	cache.Store(ctx, src.ID, []string{"not-a-valid-proxy-link"})

	sp := sourceSpec{SourceID: src.ID, Mode: "filter", Match: ".*"}
	if _, err := s.resolveSpec(ctx, nil, nil, sp, false); err == nil || !strings.Contains(err.Error(), "no supported subscription links found") {
		t.Fatalf("resolveSpec err = %v, want ParseLinks error containing %q", err, "no supported subscription links found")
	}

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetStatus(gate.StatusActive).ExecX(ctx)
	goodSrc := s.Store.Ent.SubSource.Create().
		SetName("ValidSub").
		SetURL("https://example.test/valid").
		SaveX(ctx)
	cache.Store(ctx, goodSrc.ID, []string{"ss://YWVzLTEyOC1nY206dGVzdA@198.51.100.5:8388#Demo"})
	ex := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSource).
		SetTag("src-exit-corrupt-kv").
		SaveX(ctx)

	cacheOwner := sourceExitGateOwner(exitOwner(ex.ID), int(g.id))
	const corruptKV = "{not-valid-json"
	if err := s.Store.KV.Set(ctx, sourceExitKey(cacheOwner), corruptKV, 0); err != nil {
		t.Fatalf("seed corrupt KV: %v", err)
	}

	err := s.refreshSourceExit(ctx, exitOwner(ex.ID), int(g.id), sourceSpec{SourceID: goodSrc.ID, Mode: "filter", Match: ".*"}, false, false)
	if err == nil {
		t.Fatal("refreshSourceExit succeeded despite corrupted source-exit KV, want error")
	}
	rawAfter, ok, getErr := s.Store.KV.Get(ctx, sourceExitKey(cacheOwner))
	if getErr != nil || !ok || rawAfter != corruptKV {
		t.Fatalf("corrupted KV was overwritten: ok=%v err=%v raw=%q", ok, getErr, rawAfter)
	}
}

// P1-11（已更新为重试语义）: 冷启动单次代次过期会按新代次重试并成功加载，不再直接返回 known:false。
func TestBatch2AGateIPDirectoryColdStartSingleStaleGenRetries(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetName("StaleGen").SetPublicHost("stale-gen.example.test").SetStatus(gate.StatusActive).ExecX(ctx)
	s.invalidateGateIPDirectory()

	var invalidated atomic.Bool
	s.hooks.lookupPublicHost = func(_ context.Context, _ string) ([]net.IP, error) {
		if invalidated.CompareAndSwap(false, true) {
			s.invalidateGateIPDirectory()
		}
		return []net.IP{net.ParseIP("198.51.100.77")}, nil
	}

	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known || dir == nil {
		t.Fatalf("cold-start single stale-generation refresh returned (dir=%+v, known=%v), want retried directory with known=true", dir, known)
	}
}

// P1-13: gateEligibilityBatch 应通过 readGateTrafficBatch 一次批量读取全部 Gate 流量配置与用量。
func TestBatch2AGateEligibilityBatchReadsTrafficOnce(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g1 := pairFakeGate(t, admin)
	g2 := pairFakeGate(t, admin)
	g3 := pairFakeGate(t, admin)
	gates := []*ent.Gate{
		s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetStatus(gate.StatusActive).SaveX(ctx),
		s.Store.Ent.Gate.UpdateOneID(int(g2.id)).SetStatus(gate.StatusActive).SaveX(ctx),
		s.Store.Ent.Gate.UpdateOneID(int(g3.id)).SetStatus(gate.StatusActive).SaveX(ctx),
	}

	s.hooks.advisorGateBenchmark = func(context.Context, int) (*contracts.GateBenchmark, error) {
		return nil, nil
	}
	s.hooks.advisorPeakCompare = func(context.Context, int, int) (contracts.PeakCompare, error) {
		return contracts.PeakCompare{}, nil
	}
	s.hooks.advisorGateTrafficForecast = func(context.Context, int, time.Time) (gateTrafficForecast, error) {
		return gateTrafficForecast{}, nil
	}

	var trafficQueries atomic.Int32
	s.Store.Ent.Resource.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			trafficQueries.Add(1)
			return next.Query(ctx, q)
		})
	}))

	// 确认至少存在一条流量配置资源，避免空查询干扰统计。
	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(gates[0].ID)).
		SetOwnerID(gates[0].ID).
		SetData(map[string]any{"mode": "sum", "reset_day": 1}).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).
		UpdateNewValues().
		ExecX(ctx)

	trafficQueries.Store(0)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	res, err := s.gateEligibilityBatch(ctx, gates, gatePurposeDaily, 0, now)
	if err != nil {
		t.Fatalf("gateEligibilityBatch() error = %v", err)
	}
	if len(res) != len(gates) {
		t.Fatalf("len(res) = %d, want %d", len(res), len(gates))
	}
	if got := trafficQueries.Load(); got != 1 {
		t.Fatalf("readGateTraffic query count = %d, want 1 batched query", got)
	}
}

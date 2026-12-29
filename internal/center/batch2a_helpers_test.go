package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func TestBatch2AHelperErrors(t *testing.T) {
	parallelTest(t)

	if _, err := loadPolicy(nil); err == nil {
		t.Fatal("loadPolicy(nil) = nil, want error")
	}
	if _, err := loadPolicy(&ent.User{ProxyPolicy: map[string]any{"bad": make(chan int)}}); err == nil {
		t.Fatal("loadPolicy with unmarshalable value = nil, want error")
	}
	if _, err := loadPolicy(&ent.User{ProxyPolicy: map[string]any{"groups": "not-an-array"}}); err == nil {
		t.Fatal("loadPolicy with corrupted groups = nil, want error")
	}
	if _, err := migratePolicyJSON(contracts.ProxyPolicy{Version: 1}, map[string]any{"rules": "not-a-map"}); err == nil {
		t.Fatal("migratePolicyJSON with corrupted legacy rules = nil, want error")
	}
	if _, err := migratePolicyJSON(contracts.ProxyPolicy{Version: 1}, map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("migratePolicyJSON with unmarshalable value = nil, want error")
	}
	if _, err := toMap(make(chan int)); err == nil {
		t.Fatal("toMap(chan) = nil, want error")
	}
	if _, err := toMap([]string{"a", "b"}); err == nil {
		t.Fatal("toMap(slice) = nil, want error")
	}
	if _, err := (nodeViewReader{}).exitProbeView(exitProbe{At: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}); err == nil {
		t.Fatal("exitProbeView with out-of-range time = nil, want error")
	}
}

func TestBatch2ARatesAtFixedNowStable(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true,
	}, 200)
	nid := int(n["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "fixednow@example.test", "password": "Passw0rd-fixednow", "all_nodes": true,
	}, 200)
	uid := int(u["id"].(float64))

	anchor := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	// 有效样本：窗口 [anchor-24h, minuteOf(anchor)) 内
	s.Store.Ent.RateSample.Create().SetUserID(uid).SetNodeID(nid).SetChainID(0).
		SetAt(anchor.Add(-2 * time.Hour)).SetBytes(2 << 20).SetSeconds(1).ExecX(ctx)
	// 过期样本：早于 anchor-24h
	s.Store.Ent.RateSample.Create().SetUserID(uid).SetNodeID(nid).SetChainID(0).
		SetAt(anchor.Add(-25 * time.Hour)).SetBytes(20 << 20).SetSeconds(1).ExecX(ctx)
	// 未来/当前分钟样本：不小于 minuteOf(anchor)
	s.Store.Ent.RateSample.Create().SetUserID(uid).SetNodeID(nid).SetChainID(0).
		SetAt(minuteOf(anchor)).SetBytes(50 << 20).SetSeconds(1).ExecX(ctx)

	own1, err := s.userRatesAt(ctx, uid, anchor)
	if err != nil {
		t.Fatalf("userRatesAt: %v", err)
	}
	own2, err := s.userRatesAt(ctx, uid, anchor)
	if err != nil {
		t.Fatalf("userRatesAt second: %v", err)
	}
	all1, err := s.nodeRatesAt(ctx, []int{nid}, anchor)
	if err != nil {
		t.Fatalf("nodeRatesAt: %v", err)
	}
	if own1[pathKey(nid, 0)] != own2[pathKey(nid, 0)] {
		t.Fatalf("userRatesAt not deterministic: %+v vs %+v", own1, own2)
	}
	if got := own1[pathKey(nid, 0)]; !got.known() || got.Minutes != 1 || got.P90 != float64(2<<20) {
		t.Fatalf("userRatesAt got %+v, want 1 minute at 2MiB/s", got)
	}
	if got := all1[nid]; !got.known() || got.Minutes != 1 || got.P90 != float64(2<<20) {
		t.Fatalf("nodeRatesAt got %+v, want 1 minute at 2MiB/s", got)
	}

	// 推进 anchor 后，原本过期的样本也进入/退出窗口，验证时间完全受传入 now 控制。
	later := anchor.Add(2 * time.Hour)
	ownLater, err := s.userRatesAt(ctx, uid, later)
	if err != nil {
		t.Fatalf("userRatesAt later: %v", err)
	}
	if got := ownLater[pathKey(nid, 0)]; !got.known() || got.Minutes != 2 || got.P90 != float64(50<<20) {
		t.Fatalf("userRatesAt(later) got %+v, want 2 minutes with p90 50MiB/s", got)
	}
}

func TestBatch2AGateEligibilityBatchErrorMatchesPerGate(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g1 := pairFakeGate(t, admin)
	gateRow := s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetStatus(gate.StatusActive).SaveX(ctx)

	s.hooks.advisorGateBenchmark = func(context.Context, int) (*contracts.GateBenchmark, error) {
		return nil, nil
	}
	s.hooks.advisorPeakCompare = func(context.Context, int, int) (contracts.PeakCompare, error) {
		return contracts.PeakCompare{}, nil
	}
	s.hooks.advisorGateTrafficForecast = func(context.Context, int, time.Time) (gateTrafficForecast, error) {
		return gateTrafficForecast{}, nil
	}

	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(gateRow.ID)).
		SetOwnerID(gateRow.ID).
		SetData(map[string]any{"quota": "not-a-number"}).
		ExecX(ctx)

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if _, err := s.gateEligibilityBatch(ctx, []*ent.Gate{gateRow}, gatePurposeDaily, 0, now); err == nil {
		t.Fatal("gateEligibilityBatch succeeded with corrupted traffic config, want error")
	}
}

func mustLoadPolicy(t testing.TB, u *ent.User) contracts.ProxyPolicy {
	t.Helper()
	p, err := loadPolicy(u)
	if err != nil {
		t.Fatalf("loadPolicy failed: %v", err)
	}
	return p
}

func mustPolicyMap(t testing.TB, p contracts.ProxyPolicy) map[string]any {
	t.Helper()
	m, err := policyMap(p)
	if err != nil {
		t.Fatalf("policyMap failed: %v", err)
	}
	return m
}

func mustToMap(t testing.TB, v any) map[string]any {
	t.Helper()
	m, err := toMap(v)
	if err != nil {
		t.Fatalf("toMap failed: %v", err)
	}
	return m
}

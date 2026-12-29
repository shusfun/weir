package center

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
)

type poolCountKV struct {
	store.KV
	sets     int
	setKeys  []string
	setTTLs  []time.Duration
	getErr   error
	failPref string
}

func (c *poolCountKV) Get(ctx context.Context, key string) (string, bool, error) {
	if c.getErr != nil && strings.HasPrefix(key, c.failPref) {
		return "", false, c.getErr
	}
	return c.KV.Get(ctx, key)
}

func (c *poolCountKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	c.sets++
	c.setKeys = append(c.setKeys, key)
	c.setTTLs = append(c.setTTLs, ttl)
	return c.KV.Set(ctx, key, value, ttl)
}

func findPoolCount(t *testing.T, counts []poolGroupCount, key string) poolGroupCount {
	t.Helper()
	for _, c := range counts {
		if c.Key == key {
			return c
		}
	}
	t.Fatalf("pool count %q not found in %+v", key, counts)
	return poolGroupCount{}
}

func TestPoolGroupCountDailySinglePointAndAlert(t *testing.T) {
	parallelTest(t)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "pc-a", bwMbps: 400, steal: 1, rttMS: 80},
		hardFactsGateSpec{name: "pc-b", bwMbps: 400, steal: 1, rttMS: 90},
		hardFactsGateSpec{name: "pc-off", bwMbps: 400, steal: 1, rttMS: 100, offline: true},
	)
	now := time.Now().UTC().Truncate(time.Second)

	// 3 台 VPS（1 台离线），minIndependent=0 按默认 2 处理。
	counts, err := f.s.poolGroupCounts(t.Context(), now, 0)
	if err != nil {
		t.Fatalf("poolGroupCounts: %v", err)
	}
	daily := findPoolCount(t, counts, "daily")
	if daily.EligibleGates != 2 || daily.CandidateGates != 3 || daily.EligibleLines != 2 || daily.CandidateLines != 3 {
		t.Fatalf("daily count = %+v, want eligible 2g/2l candidate 3g/3l", daily)
	}
	if daily.SinglePoint || daily.LowRedundancy || daily.MinIndependent != 2 {
		t.Fatalf("daily flags = %+v, want single_point=false low_redundancy=false min_independent_gates=2", daily)
	}
	if !daily.ObservedAt.Equal(now) {
		t.Fatalf("daily observed_at = %v, want %v", daily.ObservedAt, now)
	}

	// JSON 不应输出 EligibleGateIDs，应包含 min_independent_gates 与 observed_at。
	raw, err := json.Marshal(daily)
	if err != nil {
		t.Fatalf("marshal daily: %v", err)
	}
	if strings.Contains(string(raw), "EligibleGateIDs") || strings.Contains(string(raw), "eligible_gate_ids") {
		t.Fatalf("JSON must omit EligibleGateIDs: %s", raw)
	}
	if !strings.Contains(string(raw), `"min_independent_gates":2`) {
		t.Fatalf("JSON missing min_independent_gates: %s", raw)
	}

	// minIndependent=3 时，2 台合格 VPS 仍标 low_redundancy=true，但不标 single_point。
	counts3, err := f.s.poolGroupCounts(t.Context(), now, 3)
	if err != nil {
		t.Fatalf("poolGroupCounts(min=3): %v", err)
	}
	daily3 := findPoolCount(t, counts3, "daily")
	if daily3.SinglePoint || !daily3.LowRedundancy || daily3.MinIndependent != 3 {
		t.Fatalf("daily(min=3) = %+v, want single_point=false low_redundancy=true min=3", daily3)
	}

	// 再停一台 → eligible_gates=1、single_point=true，pool.single_point 告警条件 Severity=warning。
	f.s.Store.Ent.Gate.UpdateOneID(f.gates[1].ID).SetLastSeenAt(now.Add(-time.Hour)).ExecX(t.Context())
	counts2, err := f.s.poolGroupCounts(t.Context(), now, 2)
	if err != nil {
		t.Fatalf("poolGroupCounts after offline: %v", err)
	}
	daily2 := findPoolCount(t, counts2, "daily")
	if daily2.EligibleGates != 1 || daily2.CandidateGates != 3 || !daily2.SinglePoint || !daily2.LowRedundancy {
		t.Fatalf("daily after 2nd offline = %+v, want eligible=1 candidate=3 single_point=true low_redundancy=true", daily2)
	}
	conds, err := f.s.poolAlertConditions(t.Context(), now)
	if err != nil {
		t.Fatalf("poolAlertConditions: %v", err)
	}
	hasWarn := slices.ContainsFunc(conds, func(c alertCondition) bool {
		return c.Kind == alertPoolSinglePoint && c.ObjectType == "system" && c.Severity == "warning" && strings.Contains(c.Detail, "pc-a")
	})
	if !hasWarn {
		t.Fatalf("expected daily pool.single_point warning for pc-a, got %+v", conds)
	}
}

func TestPoolGroupCountTwoLinesOnOneVPS(t *testing.T) {
	parallelTest(t)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "pc-multi", bwMbps: 400, steal: 1, rttMS: 80, extraAI: true},
		hardFactsGateSpec{name: "pc-off", bwMbps: 400, steal: 1, rttMS: 90, offline: true},
	)
	now := time.Now().UTC().Truncate(time.Second)

	counts, err := f.s.poolGroupCounts(t.Context(), now, 2)
	if err != nil {
		t.Fatalf("poolGroupCounts: %v", err)
	}
	ai := findPoolCount(t, counts, "ai:"+itoa(f.exitAI.ID))
	if ai.Purpose != "ai" || ai.ExitID != f.exitAI.ID {
		t.Fatalf("ai meta = %+v", ai)
	}
	if ai.EligibleGates != 1 || ai.EligibleLines != 2 || ai.CandidateGates != 2 || ai.CandidateLines != 3 {
		t.Fatalf("ai count = %+v, want eligible 1g/2l candidate 2g/3l", ai)
	}
	if !ai.SinglePoint || !ai.LowRedundancy {
		t.Fatalf("ai flags = %+v, want single_point=true low_redundancy=true", ai)
	}
}

func TestPoolGroupCountHardFactsKeepSoftWarningsEligible(t *testing.T) {
	parallelTest(t)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "pc-normal", bwMbps: 400, steal: 1, rttMS: 80},
		hardFactsGateSpec{name: "pc-soft", bwMbps: 10, steal: 45, rttMS: 95},
	)
	now := time.Now().UTC().Truncate(time.Second)

	counts, err := f.s.poolGroupCounts(t.Context(), now, 2)
	if err != nil {
		t.Fatalf("poolGroupCounts: %v", err)
	}
	daily := findPoolCount(t, counts, "daily")
	if daily.EligibleGates != 2 || daily.CandidateGates != 2 || daily.SinglePoint || daily.LowRedundancy {
		t.Fatalf("soft-warned VPS must stay eligible: %+v", daily)
	}
}

func TestPoolGroupCountTraceOnChangeAndZeroWriteWhenIdle(t *testing.T) {
	// captureLog swaps global slog default logger, so do not run in parallel with other tests.
	logs := captureLog(t)
	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "pc-t1", bwMbps: 400, steal: 1, rttMS: 80},
		hardFactsGateSpec{name: "pc-t2", bwMbps: 400, steal: 1, rttMS: 90},
	)
	origKV := f.s.Store.KV
	ckv := &poolCountKV{KV: origKV, failPref: poolGroupCountKVPrefix}
	f.s.Store.KV = ckv
	t.Cleanup(func() { f.s.Store.KV = origKV })

	now := time.Now().UTC().Truncate(time.Second)
	countTraces := func() int {
		n := 0
		for _, line := range strings.Split(logs.String(), "\n") {
			if strings.Contains(line, "operation=scenario.pool.count ") {
				n++
			}
		}
		return n
	}
	baseTraces := countTraces()

	// 首次调用：daily + ai 各写一次 KV 和一次 trace。
	if _, err := f.s.poolGroupCounts(t.Context(), now, 2); err != nil {
		t.Fatalf("first poolGroupCounts: %v", err)
	}
	if ckv.sets != 2 || countTraces()-baseTraces != 2 {
		t.Fatalf("first call sets=%d traces=%d, want 2/2", ckv.sets, countTraces()-baseTraces)
	}
	for _, ttl := range ckv.setTTLs {
		if ttl != 7*24*time.Hour {
			t.Fatalf("snapshot ttl = %v, want 7d", ttl)
		}
	}

	// 第二次调用（相同数据）：空闲零写入，不产生新的 trace。
	if _, err := f.s.poolGroupCounts(t.Context(), now.Add(time.Minute), 2); err != nil {
		t.Fatalf("second poolGroupCounts: %v", err)
	}
	if ckv.sets != 2 || countTraces()-baseTraces != 2 {
		t.Fatalf("idle call must do zero writes: sets=%d traces=%d", ckv.sets, countTraces()-baseTraces)
	}

	// 下线一台 VPS：计数变化，写入新快照并记录带 previous 的 trace。
	f.s.Store.Ent.Gate.UpdateOneID(f.gates[1].ID).SetLastSeenAt(now.Add(-time.Hour)).ExecX(t.Context())
	if _, err := f.s.poolGroupCounts(t.Context(), now.Add(2*time.Minute), 2); err != nil {
		t.Fatalf("changed poolGroupCounts: %v", err)
	}
	if ckv.sets != 4 || countTraces()-baseTraces != 4 {
		t.Fatalf("changed call sets=%d traces=%d, want 4/4", ckv.sets, countTraces()-baseTraces)
	}
	if !strings.Contains(logs.String(), `previous="{\"eligible_gates\":2,`) && !strings.Contains(logs.String(), `"eligible_gates":2`) {
		t.Fatalf("expected previous snapshot in trace logs: %s", logs.String())
	}

	// 再次相同数据：仍然零写入。
	if _, err := f.s.poolGroupCounts(t.Context(), now.Add(3*time.Minute), 2); err != nil {
		t.Fatalf("fourth poolGroupCounts: %v", err)
	}
	if ckv.sets != 4 || countTraces()-baseTraces != 4 {
		t.Fatalf("second idle call must do zero writes: sets=%d traces=%d", ckv.sets, countTraces()-baseTraces)
	}

	// 读 KV 失败不阻断计数，但 pool.group_counts trace 记 outcome=failed。
	ckv.getErr = errors.New("kv read boom")
	counts, err := f.s.poolGroupCounts(t.Context(), now.Add(4*time.Minute), 2)
	if err != nil {
		t.Fatalf("KV read failure must not fail poolGroupCounts: %v", err)
	}
	if findPoolCount(t, counts, "daily").EligibleGates != 1 {
		t.Fatalf("expected daily count=1 even on KV read error, got %+v", counts)
	}
	if !strings.Contains(logs.String(), "operation=pool.group_counts ") || !strings.Contains(logs.String(), "outcome=failed") {
		t.Fatalf("expected pool.group_counts outcome=failed on KV error, logs=%s", logs.String())
	}
}

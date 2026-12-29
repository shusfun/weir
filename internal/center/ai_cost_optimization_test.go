package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
	"github.com/shusfun/weir/packages/laya"
)

func seedDegradedEdgeBucketScore(t *testing.T, s *Server, nodeID int, candCode, bucketID string, distinctUsers int, reachability, errRate float64) {
	t.Helper()
	ctx := t.Context()
	s.Store.Ent.EdgeScore.Create().
		SetNodeID(nodeID).
		SetCandidateCode(candCode).
		SetBucketID(bucketID).
		SetSourceBucketID(bucketID).
		SetDistinctUsers(distinctUsers).
		SetKAnonReady(distinctUsers >= contracts.DefaultEdgeScoreThresholds().MinDistinctUsers).
		SetActiveClientHours(2).
		SetHitClientHours(2).
		SetReachability(reachability).
		SetErrRate(errRate).
		SetComputedAt(time.Now().UTC()).
		OnConflictColumns(edgescore.FieldNodeID, edgescore.FieldCandidateCode, edgescore.FieldBucketID).
		UpdateNewValues().
		ExecX(ctx)
}

func TestAIOptimizationSettingsReadinessAndMultiCenterSchedule(t *testing.T) {
	parallelTest(t)
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()

	// 1. 默认设置与 readiness 未就绪（终态仅保留 5 个设置字段与 8 个就绪字段，彻底清理 standby/shadow 旧字段）
	initView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	initSettings := initView["settings"].(map[string]any)
	initReadiness := initView["readiness"].(map[string]any)
	if len(initSettings) != 5 ||
		initSettings["enabled"] != false || initSettings["interval_minutes"] != float64(60) ||
		initSettings["cooldown_minutes"] != float64(120) || initSettings["max_daily_runs"] != float64(4) ||
		initSettings["auto_draft"] != true {
		t.Fatalf("unexpected default optimization settings (want exact 5 fields): %v", initSettings)
	}
	for _, legacyKey := range []string{"probe_standby", "max_standby_probes", "probe_shadow", "max_shadow_probes"} {
		if _, exists := initSettings[legacyKey]; exists {
			t.Fatalf("legacy field %q leaked into settings: %v", legacyKey, initSettings)
		}
		res := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{"enabled": true, legacyKey: 1}, 400)
		if errObj, ok := res["error"].(map[string]any); !ok || errObj["code"] != "invalid_request" {
			t.Fatalf("legacy field %q expected 400 invalid_request, got %v", legacyKey, res)
		}
	}
	if len(initReadiness) != 8 || initReadiness["ready"] != false || initReadiness["cost_limit_configured"] != false {
		t.Fatalf("expected 8-field readiness initially false: %v", initReadiness)
	}
	for _, legacyReadiness := range []string{"standby_entries_count", "shadow_candidates_count"} {
		if _, exists := initReadiness[legacyReadiness]; exists {
			t.Fatalf("legacy field %q leaked into readiness: %v", legacyReadiness, initReadiness)
		}
	}

	// 2. 边界校验（含 max_daily_runs 422 边界、历史缺字段默认 4、显式 0 保留与审计字段）
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{"enabled": true, "interval_minutes": 5}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{"enabled": true, "cooldown_minutes": 5}, 422)
	negRunsErr := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{"enabled": true, "max_daily_runs": -1}, 422)
	if negErrObj, ok := negRunsErr["error"].(map[string]any); !ok || negErrObj["code"] != "invalid_ai_optimization_settings" {
		t.Fatalf("expected invalid_ai_optimization_settings for max_daily_runs=-1, got %v", negRunsErr)
	}
	overRunsErr := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{"enabled": true, "max_daily_runs": 101}, 422)
	if overErrObj, ok := overRunsErr["error"].(map[string]any); !ok || overErrObj["code"] != "invalid_ai_optimization_settings" {
		t.Fatalf("expected invalid_ai_optimization_settings for max_daily_runs=101, got %v", overRunsErr)
	}

	// 历史设置缺少 max_daily_runs 字段时，解码继承默认值 4
	if err := s.Store.Ent.Setting.Create().SetKey(aiOptimizationKey).SetValue(map[string]any{
		"enabled": false, "interval_minutes": 60, "cooldown_minutes": 120, "auto_draft": true,
	}).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	legacyView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	if legacyView["settings"].(map[string]any)["max_daily_runs"] != float64(4) {
		t.Fatalf("legacy ai-optimization without max_daily_runs should default to 4, got %v", legacyView["settings"])
	}

	// 显式 0 / 4 / 100 均合法且显式 0 保留为 0，审计记录包含 max_daily_runs
	for _, bound := range []int{0, 100, 4} {
		putRes := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
			"enabled": false, "interval_minutes": 60, "cooldown_minutes": 120,
			"max_daily_runs": bound, "auto_draft": true,
		}, 200)
		if putRes["settings"].(map[string]any)["max_daily_runs"] != float64(bound) {
			t.Fatalf("PUT max_daily_runs=%d returned %v", bound, putRes["settings"])
		}
		getRes := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
		if getRes["settings"].(map[string]any)["max_daily_runs"] != float64(bound) {
			t.Fatalf("GET max_daily_runs=%d returned %v", bound, getRes["settings"])
		}
	}
	optAudits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("settings.ai-optimization")).Order(ent.Desc(audit.FieldID)).All(ctx)
	if err != nil || len(optAudits) < 3 || optAudits[0].Detail["max_daily_runs"] != float64(4) {
		t.Fatalf("expected audit detail max_daily_runs, got %+v (%v)", optAudits, err)
	}

	// 3. 配齐前置依赖后检查终态 8 字段 readiness 清单（含活跃/劣化 k-匿名桶统计）
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands) != 2 {
		t.Fatal(cands, err)
	}
	cands[1] = cands[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx)
	seedDegradedEdgeBucketScore(t, s, n.ID, cands[0].Code, "as4134", 4, 0.25, 0.50)

	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	s.Store.Ent.Gate.UpdateOneID(g.ID).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).SetCenterURL("http://127.0.0.1:22341").
		SetListeningPorts([]map[string]any{{"port": n.Port, "proto": nodeProtos(n.Protocol)[0]}}).ExecX(ctx)

	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	model := opsLaya(t, "suspicious")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{"currency": "CNY", "daily_budget_minor": 500}, 200)

	savedView := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60, "auto_draft": true,
	}, 200)
	r := savedView["readiness"].(map[string]any)
	if len(r) != 8 || r["ready"] != true || r["dsh_enabled"] != true || r["auto_analyze"] != true ||
		r["edge_observation_enabled"] != true || r["cost_limit_configured"] != true ||
		r["laya_enabled"] != true || r["active_buckets_count"] != float64(1) || r["degraded_buckets_count"] != float64(1) {
		t.Fatalf("unexpected 8-field readiness view: %v", r)
	}

	// 4. k-匿名桶劣化驱动多中心并发调度 Lock+KV.SetNX 只跑一次、冷却防重入且绝不泄漏候选原始 IP
	now := time.Now().UTC()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.RunAIOptimization(ctx, now); err != nil {
				t.Errorf("RunAIOptimization err: %v", err)
			}
		}()
	}
	wg.Wait()
	pending, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).All(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("multi-center SetNX schedule expected 1 enqueued edge.bucket observation, got %d (%v)", len(pending), err)
	}
	obsText := jsonText(pending[0].Data)
	if strings.Contains(obsText, cands[0].Addr) || strings.Contains(obsText, cands[1].Addr) {
		t.Fatalf("observation leaked raw candidate IP into evidence: %s", obsText)
	}

	// 清 tick 但不撤节点冷却：同节点在冷却期内不再重复入队
	_ = s.Store.KV.Del(ctx, aiOptimizationTickKVKey)
	if err := s.RunAIOptimization(ctx, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if count, _ := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx); count != 1 {
		t.Fatalf("cooldown did not prevent duplicate optimization observation: count=%d", count)
	}
	afterView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	if afterView["last_run_at"] == nil {
		t.Fatalf("expected last_run_at populated: %v", afterView)
	}
}

func TestAICostPolicyPricingRoundingDirtyInputAndUnpricedUnknown(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	// 1. 策略校验（币种白名单、负数/越界拦截，含 cache_write_per_million）
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{"currency": "XXX"}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices":   map[string]any{"m1": map[string]any{"input_per_million": -1}},
	}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices":   map[string]any{"m1": map[string]any{"cache_write_per_million": -1}},
	}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices":   map[string]any{"m1": map[string]any{"cache_write_per_million": maxModelPricePerMillion + 1}},
	}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{"currency": "CNY", "daily_auto_runs_limit": 501}, 422)

	// 2. JPY 0 位小数 half-up 精度校验（每百万 token 30 JPY = 300,000 in 1e-4 JPY/M）
	jpyPolicy := aiCostPolicy{
		Currency: "JPY",
		Prices: map[string]aiModelPrice{
			"deepseek-chat": {
				InputPerMillion:      int64Ptr(300_000),
				CacheReadPerMillion:  int64Ptr(50_000),
				CacheWritePerMillion: int64Ptr(450_000),
				OutputPerMillion:     int64Ptr(600_000),
			},
			"partial-model": {
				InputPerMillion:  nil,
				OutputPerMillion: int64Ptr(100_000),
			},
			"no-cache-write-price": {
				InputPerMillion:     int64Ptr(300_000),
				CacheReadPerMillion: int64Ptr(50_000),
				OutputPerMillion:    int64Ptr(600_000),
			},
		},
		DailyAutoRunsLimit: defaultDailyAutoRunsLimit,
		UsageRetentionDays: defaultAIRetentionDays,
	}
	savedPolicy := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", jpyPolicy, 200)
	gotPrices := savedPolicy["prices"].(map[string]any)
	if gotPrices["deepseek-chat"].(map[string]any)["cache_write_per_million"] != float64(450_000) {
		t.Fatalf("cache_write_per_million not persisted in policy view: %v", gotPrices["deepseek-chat"])
	}

	// 16,667 tokens @ 300,000 -> 5,000,100,000 / 1e10 -> 1 JPY；16,666 tokens -> 4,999,800,000 / 1e10 -> 0 JPY
	if res := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"deepseek-chat": {InputTokens: 16_667},
	}, jpyPolicy); res.CostStatus != "known" || res.CostMinor == nil || *res.CostMinor != 1 {
		t.Fatalf("JPY half-up up-bound failed: %+v", res)
	}
	if res := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"deepseek-chat": {InputTokens: 16_666},
	}, jpyPolicy); res.CostStatus != "known" || res.CostMinor == nil || *res.CostMinor != 0 {
		t.Fatalf("JPY half-up down-bound failed: %+v", res)
	}

	// 2b. 4 种单价互不相同且 cache_write_tokens 非零的精确费用计算（分母 1e10）
	// 100k*2M + 300k*200k + 40k*2.5M + 10k*8M = (200B + 60B + 100B + 80B)/1e10 = 44 分
	fourTermPolicy := aiCostPolicy{
		Currency: "CNY",
		Prices: map[string]aiModelPrice{
			"deepseek-chat": {
				InputPerMillion:      int64Ptr(2_000_000),
				CacheReadPerMillion:  int64Ptr(200_000),
				CacheWritePerMillion: int64Ptr(2_500_000),
				OutputPerMillion:     int64Ptr(8_000_000),
			},
		},
	}
	if res := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"deepseek-chat": {InputTokens: 100_000, CacheReadTokens: 300_000, CacheWriteTokens: 40_000, OutputTokens: 10_000},
	}, fourTermPolicy); res.CostStatus != "known" || res.CostMinor == nil || *res.CostMinor != 44 {
		t.Fatalf("4-term exact cost = %+v, want known 44", res)
	}

	// 3. disjoint 口径与脏负值保护：
	//    disjoint: input=100k*2M(20) + cacheRead=150k*100k(1.5) + output=1M*8M(800) = 821.5 -> 822 分
	//    dirtyNeg: 负值截断为 0，绝不冲减 cacheRead/output 费用 -> 1.5 + 800 = 801.5 -> 802 分
	disjointPolicy := aiCostPolicy{
		Currency: "CNY",
		Prices: map[string]aiModelPrice{
			"deepseek-chat": {InputPerMillion: int64Ptr(2_000_000), CacheReadPerMillion: int64Ptr(100_000), CacheWritePerMillion: int64Ptr(2_500_000), OutputPerMillion: int64Ptr(8_000_000)},
		},
	}
	disjointRes := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"deepseek-chat": {InputTokens: 100_000, CacheReadTokens: 150_000, OutputTokens: 1_000_000},
	}, disjointPolicy)
	if disjointRes.CostStatus != "known" || disjointRes.CostMinor == nil || *disjointRes.CostMinor != 822 {
		t.Fatalf("disjoint cost = %+v, want 822", disjointRes)
	}
	dirtyNegRes := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"deepseek-chat": {InputTokens: -100_000, CacheReadTokens: 150_000, CacheWriteTokens: -50_000, OutputTokens: 1_000_000},
	}, disjointPolicy)
	if dirtyNegRes.CostStatus != "known" || dirtyNegRes.CostMinor == nil || *dirtyNegRes.CostMinor != 802 {
		t.Fatalf("dirty negative counters cost = %+v, want 802", dirtyNegRes)
	}

	// 4. cache_write_tokens > 0 但缺 cache_write_per_million 时严格标 unknown（其余 3 单价齐全亦不得折算）
	if res := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"no-cache-write-price": {InputTokens: 100_000, CacheReadTokens: 200_000, CacheWriteTokens: 1, OutputTokens: 50_000},
	}, jpyPolicy); res.CostStatus != "unknown" || res.CostMinor != nil || len(res.UnpricedModels) != 1 || res.UnpricedModels[0] != "no-cache-write-price" {
		t.Fatalf("cache_write_tokens>0 without cache_write_per_million must yield unknown: %+v", res)
	}
	// cache_write_tokens == 0 且缺 cache_write_per_million 时，按其余三项正常 known 计费（1M*300k/1e10 = 30 JPY）
	if res := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"no-cache-write-price": {InputTokens: 1_000_000, CacheWriteTokens: 0},
	}, jpyPolicy); res.CostStatus != "known" || res.CostMinor == nil || *res.CostMinor != 30 {
		t.Fatalf("cache_write_tokens=0 without cache_write_per_million should be known: %+v", res)
	}

	// 5. 未配模型或局部单价缺失时显 unknown、CostMinor=nil（绝不算 0），同时保留已定价部分 priced_cost_minor
	mixedRes := summarizeUsageSetCost(map[string]dsh.ModelTokenCounters{
		"deepseek-chat":        {InputTokens: 1_000_000}, // 30 JPY
		"unpriced-model":       {InputTokens: 10},
		"partial-model":        {InputTokens: 20, OutputTokens: 5},
		"no-cache-write-price": {InputTokens: 100_000, CacheWriteTokens: 50_000},
	}, jpyPolicy)
	if mixedRes.CostStatus != "unknown" || mixedRes.CostMinor != nil || mixedRes.PricedCostMinor != 30 {
		t.Fatalf("unpriced model must yield unknown and nil cost_minor: %+v", mixedRes)
	}
	if len(mixedRes.UnpricedModels) != 3 || mixedRes.UnpricedModels[0] != "no-cache-write-price" || mixedRes.UnpricedModels[1] != "partial-model" || mixedRes.UnpricedModels[2] != "unpriced-model" {
		t.Fatalf("unexpected unpriced_models: %v", mixedRes.UnpricedModels)
	}
}

func TestAIRunGateConcurrencyBudgetCooldownAlertAndLaya(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 1. 并发锁下 daily_auto_runs_limit 硬闸门：8 个并发协程争夺 limit=3，严格只放行 3 次，其余 5 次返回 errAIBudgetExceeded
	if err := s.saveAICostPolicy(ctx, aiCostPolicy{
		Currency: "CNY",
		Prices: map[string]aiModelPrice{
			"deepseek-flash": {InputPerMillion: int64Ptr(2_000_000), CacheReadPerMillion: int64Ptr(200_000), OutputPerMillion: int64Ptr(8_000_000)},
		},
		DailyAutoRunsLimit: 3,
		UsageRetentionDays: 90,
	}); err != nil {
		t.Fatal(err)
	}
	var allowed, blocked atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.checkAndReserveAIRun(ctx, true, "automatic-observe")
			switch {
			case err == nil:
				allowed.Add(1)
			case errors.Is(err, errAIBudgetExceeded):
				blocked.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 3 || blocked.Load() != 5 {
		t.Fatalf("concurrent auto_runs gate: allowed=%d blocked=%d, want 3/5", allowed.Load(), blocked.Load())
	}

	// 2. 冷却时间：设冷却后第1次人工/自动校验、自动第2次命中 errAIAutoCooldown
	s2, admin2 := newInstalledServer(t)
	ctx2 := t.Context()
	if err := s2.saveDSHSettings(ctx2, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	if err := s2.saveAICostPolicy(ctx2, aiCostPolicy{
		Currency: "CNY",
		Prices: map[string]aiModelPrice{
			"deepseek-flash": {InputPerMillion: int64Ptr(2_000_000), OutputPerMillion: int64Ptr(8_000_000)},
		},
		DailyBudgetMinor:       int64Ptr(20),
		DailyAutoRunsLimit:     10,
		AutoRunCooldownSeconds: 300,
		UsageRetentionDays:     90,
	}); err != nil {
		t.Fatal(err)
	}
	s2.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok", Model: "deepseek-flash", Usage: &dsh.Usage{
			InputTokens: 100_000, OutputTokens: 10_000, TotalTokens: 110_000, Steps: 1, Complete: true,
		}}}, nil
	}
	if _, err := s2.runDSHProfile(context.WithValue(ctx2, automaticDraftKey{}, true), "t1", "edge-optimize"); err != nil {
		t.Fatalf("1st auto run failed: %v", err)
	}
	// 同窗口第 2 次自动任务必受冷却拦截（28 分 < 20? Wait: 100k*2M/1e10=20, 10k*8M/1e10=8 -> total 28 >= 20；先测冷却前先放宽预算）
	if err := s2.saveAICostPolicy(ctx2, aiCostPolicy{
		Currency: "CNY",
		Prices: map[string]aiModelPrice{
			"deepseek-flash": {InputPerMillion: int64Ptr(2_000_000), OutputPerMillion: int64Ptr(8_000_000)},
		},
		DailyBudgetMinor:       int64Ptr(500),
		DailyAutoRunsLimit:     10,
		AutoRunCooldownSeconds: 300,
		UsageRetentionDays:     90,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.runDSHProfile(context.WithValue(ctx2, automaticDraftKey{}, true), "t2", "edge-optimize"); !errors.Is(err, errAIAutoCooldown) {
		t.Fatalf("expected errAIAutoCooldown, got %v", err)
	}
	// 清冷却后把预算收紧到 25（当前花掉 28 >= 25） -> 手动和自动均命中 ai_budget_exceeded
	_ = s2.Store.KV.Del(ctx2, aiAutoCooldownKey)
	if err := s2.saveAICostPolicy(ctx2, aiCostPolicy{
		Currency:               "CNY",
		DailyBudgetMinor:       int64Ptr(25),
		DailyAutoRunsLimit:     10,
		AutoRunCooldownSeconds: 0,
		UsageRetentionDays:     90,
		Prices: map[string]aiModelPrice{
			"deepseek-flash": {InputPerMillion: int64Ptr(2_000_000), OutputPerMillion: int64Ptr(8_000_000)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.runDSHProfile(ctx2, "t3", "edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("expected errAIBudgetExceeded when daily spend 28 >= 25, got %v", err)
	}

	// 3. 连续 3 次 usage 缺失触发 AI 告警（链接必须指向 /system?setting=ai-optimization），第 4 次返回完整 usage 后清除
	s3, admin3 := newInstalledServer(t)
	ctx3 := t.Context()
	s3.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		if req.Task == "ok-usage" {
			return dsh.JobResult{Result: dsh.Result{Completed: true, Model: "deepseek-flash", Usage: &dsh.Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15, Steps: 1, Complete: true}}}, nil
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true, Usage: &dsh.Usage{Steps: 1, Complete: false}}}, nil
	}
	findUsageCond := func(srv *Server) alertCondition {
		conds, err := srv.aiAlertConditions(ctx3, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range conds {
			if c.ObjectType == "dsh-usage" {
				return c
			}
		}
		t.Fatal("missing dsh-usage condition")
		return alertCondition{}
	}
	findUsageAdminAlert := func(tc *testClient) (map[string]any, bool) {
		res := mustJSON(t, tc, "GET", "/api/v1/admin/alerts", nil, 200)
		for _, raw := range res["items"].([]any) {
			item := raw.(map[string]any)
			if item["object_type"] == "dsh-usage" {
				return item, true
			}
		}
		return nil, false
	}
	if cond0 := findUsageCond(s3); cond0.Severity != "" || cond0.Href != "/system?setting=ai-optimization" {
		t.Fatalf("streak=0 dsh-usage mismatch: %+v", cond0)
	}
	for i := range 2 {
		if _, err := s3.runDSHProfile(ctx3, "missing-"+itoa(i), "observation"); err != nil {
			t.Fatal(err)
		}
		cond := findUsageCond(s3)
		if cond.Severity != "" || cond.Href != "/system?setting=ai-optimization" {
			t.Fatalf("streak=%d (<3) must stay inactive with /system?setting=ai-optimization href: %+v", i+1, cond)
		}
		if _, found := findUsageAdminAlert(admin3); found {
			t.Fatalf("streak=%d (<3) must not emit active alert", i+1)
		}
	}
	if _, err := s3.runDSHProfile(ctx3, "missing-2", "observation"); err != nil {
		t.Fatal(err)
	}
	cond3 := findUsageCond(s3)
	if cond3.Severity != "warning" || cond3.Href != "/system?setting=ai-optimization" {
		t.Fatalf("streak=3 expected warning and /system?setting=ai-optimization, got %+v", cond3)
	}
	alert3, found3 := findUsageAdminAlert(admin3)
	if !found3 || alert3["href"] != "/system?setting=ai-optimization" {
		t.Fatalf("expected active /admin/alerts dsh-usage href=/system?setting=ai-optimization, got found=%v item=%v", found3, alert3)
	}
	if _, err := s3.runDSHProfile(ctx3, "ok-usage", "observation"); err != nil {
		t.Fatal(err)
	}
	condRec := findUsageCond(s3)
	if s3.aiUsageMissingStreak(ctx3) != 0 || condRec.Severity != "" || condRec.Href != "/system?setting=ai-optimization" {
		t.Fatalf("expected dsh-usage alert to recover to 0 with /system?setting=ai-optimization: streak=%d cond=%+v", s3.aiUsageMissingStreak(ctx3), condRec)
	}
	if itemAfter, foundAfter := findUsageAdminAlert(admin3); foundAfter {
		t.Fatalf("expected dsh-usage alert cleared from /admin/alerts after recovery, got %v", itemAfter)
	}

	// 4. Laya 本地调用记录（local_no_api_cost: true）
	model := opsLaya(t, "normal")
	saveVerifiedLayaFixture(t, s3, admin3, map[string]any{"url": model.URL, "model": "observer"})
	if _, err := s3.classify(ctx3, layaSettings{URL: model.URL, Model: "observer"}, "benign login"); err != nil {
		t.Fatal(err)
	}
	usageView := mustJSON(t, admin3, "GET", "/api/v1/admin/ai/usage?days=30", nil, 200)
	layaView := usageView["totals"].(map[string]any)["laya"].(map[string]any)
	if layaView["local_no_api_cost"] != true || layaView["local_calls"].(float64) < 1 {
		t.Fatalf("laya local calls not tracked with local_no_api_cost: %v", layaView)
	}
	_ = admin
	_ = admin2
}

func TestAIUsageTimezoneSplitWebStatusUnknownAndRetentionPrune(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	// 设置站点时区为 Asia/Shanghai
	p, err := s.aiProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	shTZ := "Asia/Shanghai"
	p.Document.Site.Timezone = &shTZ
	if err := s.saveAIProfile(ctx, p.Document, p.Revision, 1); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices": map[string]any{
			"deepseek-chat": map[string]any{"input_per_million": 2_000_000, "cache_read_per_million": 200_000, "output_per_million": 8_000_000},
		},
		"usage_retention_days": 30,
	}, 200)

	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		return dsh.JobResult{Result: dsh.Result{Completed: true, Model: "deepseek-chat", Usage: &dsh.Usage{
			InputTokens: 500_000, OutputTokens: 100_000, TotalTokens: 600_000, Steps: 1, Complete: true,
		}}}, nil
	}
	if _, err := s.runDSHProfile(ctx, "hello", "observation"); err != nil {
		t.Fatal(err)
	}

	// 无 status/usage.json 时，web 与总费用必须严返 unknown/nil，同时保留 headless 已知费用（180 分）及 totals.priced_cost_minor=180
	outNoWeb := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=30", nil, 200)
	if outNoWeb["timezone"] != shTZ || outNoWeb["web_usage_status"] != "unknown" {
		t.Fatalf("unexpected usage header when usage.json missing: %v", outNoWeb)
	}
	totalsNoWeb := outNoWeb["totals"].(map[string]any)
	headlessNoWeb := totalsNoWeb["headless"].(map[string]any)
	webNoWeb := totalsNoWeb["web"].(map[string]any)
	if headlessNoWeb["cost_status"] != "known" || headlessNoWeb["cost_minor"] != float64(180) {
		t.Fatalf("headless cost mismatch when usage.json missing: %v", headlessNoWeb)
	}
	if webNoWeb["status"] != "unknown" || webNoWeb["cost_status"] != "unknown" || webNoWeb["cost_minor"] != nil {
		t.Fatalf("web usage must be unknown/nil when status/usage.json missing: %v", webNoWeb)
	}
	if totalsNoWeb["cost_status"] != "unknown" || totalsNoWeb["cost_minor"] != nil || totalsNoWeb["priced_cost_minor"] != float64(180) {
		t.Fatalf("totals must be unknown/nil with priced_cost_minor=180 when web usage unknown: %v", totalsNoWeb)
	}
	dayItemNoWeb := outNoWeb["items"].([]any)[0].(map[string]any)
	if dayItemNoWeb["cost_status"] != "unknown" || dayItemNoWeb["cost_minor"] != nil || dayItemNoWeb["priced_cost_minor"] != float64(180) {
		t.Fatalf("day item must be unknown/nil with priced_cost_minor=180 when web usage unknown: %v", dayItemNoWeb)
	}

	// 写入 status/usage.json（ready）并验证合并计费（Web 再加 250k input = +50 分 -> 230 分）
	loc, _ := time.LoadLocation(shTZ)
	todaySH := time.Now().In(loc).Format(time.DateOnly)
	statusDir := s.dshLayout().Status()
	if err := os.MkdirAll(statusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	webJSON, _ := json.Marshal(dsh.WebUsageSummary{
		SchemaVersion:  1,
		WebUsageStatus: "ready",
		Timezone:       shTZ,
		DefaultModel:   "deepseek-chat",
		UpdatedAt:      time.Now().UTC(),
		Days: map[string]dsh.WebUsageDay{
			todaySH: {Day: todaySH, ByModel: map[string]dsh.ModelTokenCounters{
				"deepseek-chat": {InputTokens: 250_000, Calls: 2},
			}},
		},
	})
	if err := os.WriteFile(filepath.Join(statusDir, "usage.json"), webJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	outWithWeb := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=30", nil, 200)
	totalsWeb := outWithWeb["totals"].(map[string]any)
	if outWithWeb["web_usage_status"] != "ready" || outWithWeb["web_default_model"] != "deepseek-chat" || totalsWeb["cost_minor"] != float64(230) {
		t.Fatalf("combined web+headless totals mismatch: %v", outWithWeb)
	}

	// 损坏 usage.json 时立即回退为 web_usage_status=unknown，totals 严返 unknown/nil 并保留 headless=known/180 与 priced_cost_minor=180
	if err := os.WriteFile(filepath.Join(statusDir, "usage.json"), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	outCorrupt := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=30", nil, 200)
	totalsCorrupt := outCorrupt["totals"].(map[string]any)
	headlessCorrupt := totalsCorrupt["headless"].(map[string]any)
	webCorrupt := totalsCorrupt["web"].(map[string]any)
	if outCorrupt["web_usage_status"] != "unknown" ||
		headlessCorrupt["cost_status"] != "known" || headlessCorrupt["cost_minor"] != float64(180) ||
		webCorrupt["cost_status"] != "unknown" || webCorrupt["cost_minor"] != nil ||
		totalsCorrupt["cost_status"] != "unknown" || totalsCorrupt["cost_minor"] != nil ||
		totalsCorrupt["priced_cost_minor"] != float64(180) {
		t.Fatalf("corrupted usage.json totals mismatch: %v", outCorrupt)
	}

	// 写入超保留期历史日记录并校验 pruneAIUsageDays 清理
	if err := s.Store.Ent.Resource.Create().SetKind(aiUsageDayKind).SetKey("2020-01-01").SetData(mustToMap(t, emptyAIUsageDay("2020-01-01", shTZ))).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.pruneAIUsageDays(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if exists, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(aiUsageDayKind), resource.KeyEQ("2020-01-01")).Exist(ctx); err != nil || exists {
		t.Fatalf("expired ai-usage-day was not pruned: exists=%v err=%v", exists, err)
	}
	if exists, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(aiUsageDayKind), resource.KeyEQ(todaySH)).Exist(ctx); err != nil || !exists {
		t.Fatalf("today ai-usage-day disappeared: exists=%v err=%v", exists, err)
	}
}

func TestAICacheWritePricingAndBudgetGate(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	// 4 种单价互不相同（单位 1e-4 CNY/M）
	// Input=2_000_000 (0.2分/1k), CacheRead=200_000 (0.02分/1k), CacheWrite=3_000_000 (0.3分/1k), Output=8_000_000 (0.8分/1k)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices": map[string]any{
			"deepseek-chat": map[string]any{
				"input_per_million":       2_000_000,
				"cache_read_per_million":  200_000,
				"cache_write_per_million": 3_000_000,
				"output_per_million":      8_000_000,
			},
		},
		"daily_budget_minor":    60,
		"daily_auto_runs_limit": 10,
		"usage_retention_days":  90,
	}, 200)

	// 1. disjoint 上报：input=100k, cacheRead=200k, cacheWrite=100k, output=10k
	// 费用 = 100k*2M + 200k*200k + 100k*3M + 10k*8M = (200B + 40B + 300B + 80B)/1e10 = 62 分
	// （若错误用 input 价算 cache_write 则为 52 分，小于 60 将误放行）
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		return dsh.JobResult{Result: dsh.Result{Completed: true, Model: "deepseek-chat", Usage: &dsh.Usage{
			InputTokens: 100_000, CacheReadTokens: 200_000, CacheWriteTokens: 100_000, OutputTokens: 10_000, TotalTokens: 410_000, Steps: 1, Complete: true,
		}}}, nil
	}
	if _, err := s.runDSHProfile(ctx, "cw-1", "observation"); err != nil {
		t.Fatalf("first run failed: %v", err)
	}
	if _, err := s.runDSHProfile(ctx, "cw-2", "observation"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("expected errAIBudgetExceeded when cache_write pushes spend to 62 >= 60, got %v", err)
	}

	// 放宽预算后验证 inclusive 上报：input=150k, cacheRead=50k, cacheWrite=50k, output=25k, total=175k -> uncached=50k
	// 增量费用 = 50k*2M + 50k*200k + 50k*3M + 25k*8M = (100B + 10B + 150B + 200B)/1e10 = 46 分；总费用 = 62 + 46 = 108 分
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices": map[string]any{
			"deepseek-chat": map[string]any{
				"input_per_million":       2_000_000,
				"cache_read_per_million":  200_000,
				"cache_write_per_million": 3_000_000,
				"output_per_million":      8_000_000,
			},
		},
		"daily_budget_minor":    109,
		"daily_auto_runs_limit": 10,
		"usage_retention_days":  90,
	}, 200)
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		return dsh.JobResult{Result: dsh.Result{Completed: true, Model: "deepseek-chat", Usage: &dsh.Usage{
			InputTokens: 150_000, CacheReadTokens: 50_000, CacheWriteTokens: 50_000, OutputTokens: 25_000, TotalTokens: 175_000, Steps: 1, Complete: true,
		}}}, nil
	}
	if _, err := s.runDSHProfile(ctx, "cw-3", "observation"); err != nil {
		t.Fatalf("inclusive run failed under budget 109: %v", err)
	}

	usageView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	headlessTotals := usageView["totals"].(map[string]any)["headless"].(map[string]any)
	tokens := headlessTotals["tokens"].(map[string]any)
	if tokens["input_tokens"] != float64(150_000) ||
		tokens["cache_read_tokens"] != float64(250_000) ||
		tokens["cache_write_tokens"] != float64(150_000) ||
		tokens["output_tokens"] != float64(35_000) {
		t.Fatalf("disjoint token counters mismatch: %v", tokens)
	}
	if headlessTotals["cost_status"] != "known" || headlessTotals["cost_minor"] != float64(108) {
		t.Fatalf("headless 4-term cost mismatch: %v", headlessTotals)
	}

	// 预算设为 108 应触发硬闸门；设为 109 若缺 cache_write_per_million 则总费用严判 unknown
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices": map[string]any{
			"deepseek-chat": map[string]any{
				"input_per_million":       2_000_000,
				"cache_read_per_million":  200_000,
				"cache_write_per_million": 3_000_000,
				"output_per_million":      8_000_000,
			},
		},
		"daily_budget_minor":    108,
		"daily_auto_runs_limit": 10,
		"usage_retention_days":  90,
	}, 200)
	if _, err := s.runDSHProfile(ctx, "cw-4", "observation"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("expected errAIBudgetExceeded at exact budget 108, got %v", err)
	}

	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices": map[string]any{
			"deepseek-chat": map[string]any{
				"input_per_million":      2_000_000,
				"cache_read_per_million": 200_000,
				"output_per_million":     8_000_000,
			},
		},
		"daily_auto_runs_limit": 10,
		"usage_retention_days":  90,
	}, 200)
	missingPriceView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	missingHeadless := missingPriceView["totals"].(map[string]any)["headless"].(map[string]any)
	if missingHeadless["cost_status"] != "unknown" || missingHeadless["cost_minor"] != nil {
		t.Fatalf("expected unknown/nil when cache_write_tokens>0 and cache_write_per_million=nil: %v", missingHeadless)
	}
}

func TestAIUsageStrictUnknownWhenHeadlessUsageMissingRunsPositive(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY",
		"prices": map[string]any{
			"deepseek-chat": map[string]any{
				"input_per_million":  2_000_000,
				"output_per_million": 8_000_000,
			},
		},
		"daily_auto_runs_limit": 10,
		"usage_retention_days":  90,
	}, 200)

	loc, tz := s.aiBusinessLocation(ctx)
	nowInTZ := time.Now().In(loc)
	dayOK := nowInTZ.Format(time.DateOnly)
	dayMissingZero := nowInTZ.AddDate(0, 0, -1).Format(time.DateOnly)
	dayMissingPriced := nowInTZ.AddDate(0, 0, -2).Format(time.DateOnly)

	seedDay := func(day string, headless aiHeadlessDayUsage) {
		rec := aiUsageDayRecord{
			Day:      day,
			Timezone: tz,
			Headless: headless,
			Laya:     aiLayaDayUsage{LocalNoAPICost: true},
		}
		if err := s.Store.Ent.Resource.Create().SetKind(aiUsageDayKind).SetKey(day).SetOwnerID(0).SetData(mustToMap(t, rec)).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// 正常日：500k input = 100 分，UsageMissingRuns=0
	seedDay(dayOK, aiHeadlessDayUsage{
		Calls: 1,
		ByModel: map[string]dsh.ModelTokenCounters{
			"deepseek-chat": {InputTokens: 500_000, TotalTokens: 500_000, Calls: 1},
		},
	})
	// 缺用量日（0 token）：UsageMissingRuns=1，ByModel 为空
	seedDay(dayMissingZero, aiHeadlessDayUsage{
		Calls:            1,
		UsageMissingRuns: 1,
		ByModel:          map[string]dsh.ModelTokenCounters{},
	})
	// 缺用量日（含全定价模型 token）：250k input = 50 分，但 UsageMissingRuns=1
	seedDay(dayMissingPriced, aiHeadlessDayUsage{
		Calls:            2,
		UsageMissingRuns: 1,
		ByModel: map[string]dsh.ModelTokenCounters{
			"deepseek-chat": {InputTokens: 250_000, TotalTokens: 250_000, Calls: 1},
		},
	})

	statusDir := s.dshLayout().Status()
	if err := os.MkdirAll(statusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	webJSON, _ := json.Marshal(dsh.WebUsageSummary{
		SchemaVersion:  1,
		WebUsageStatus: "ready",
		Timezone:       tz,
		DefaultModel:   "deepseek-chat",
		UpdatedAt:      time.Now().UTC(),
		Days: map[string]dsh.WebUsageDay{
			dayOK: {Day: dayOK, ByModel: map[string]dsh.ModelTokenCounters{
				"deepseek-chat": {InputTokens: 250_000, Calls: 1}, // 50 分
			}},
			dayMissingZero: {Day: dayMissingZero, ByModel: map[string]dsh.ModelTokenCounters{
				"deepseek-chat": {InputTokens: 100_000, Calls: 1}, // 20 分
			}},
			dayMissingPriced: {Day: dayMissingPriced, ByModel: map[string]dsh.ModelTokenCounters{
				"deepseek-chat": {InputTokens: 50_000, Calls: 1}, // 10 分
			}},
		},
	})
	if err := os.WriteFile(filepath.Join(statusDir, "usage.json"), webJSON, 0o644); err != nil {
		t.Fatal(err)
	}

	view := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	if view["web_usage_status"] != "ready" {
		t.Fatalf("expected web_usage_status=ready, got %v", view)
	}

	totals := view["totals"].(map[string]any)
	totalHeadless := totals["headless"].(map[string]any)
	totalWeb := totals["web"].(map[string]any)
	if totalHeadless["usage_missing_runs"] != float64(2) ||
		totalHeadless["cost_status"] != "unknown" || totalHeadless["cost_minor"] != nil ||
		totalHeadless["priced_cost_minor"] != float64(150) ||
		totalHeadless["currency"] != "CNY" || totalHeadless["currency_decimals"] != float64(2) ||
		len(totalHeadless["unpriced_models"].([]any)) != 0 {
		t.Fatalf("totals.headless must be unknown/nil while preserving priced_cost_minor=150: %v", totalHeadless)
	}
	if totalWeb["status"] != "ready" || totalWeb["cost_status"] != "known" || totalWeb["cost_minor"] != float64(80) {
		t.Fatalf("totals.web mismatch: %v", totalWeb)
	}
	if totals["cost_status"] != "unknown" || totals["cost_minor"] != nil ||
		totals["priced_cost_minor"] != float64(230) ||
		totals["currency"] != "CNY" || totals["currency_decimals"] != float64(2) ||
		len(totals["unpriced_models"].([]any)) != 0 {
		t.Fatalf("totals must be unknown/nil with priced_cost_minor=230: %v", totals)
	}

	byDay := map[string]map[string]any{}
	for _, raw := range view["items"].([]any) {
		item := raw.(map[string]any)
		byDay[item["day"].(string)] = item
	}

	okItem := byDay[dayOK]
	okHeadless := okItem["headless"].(map[string]any)
	if okHeadless["cost_status"] != "known" || okHeadless["cost_minor"] != float64(100) ||
		okItem["cost_status"] != "known" || okItem["cost_minor"] != float64(150) ||
		okItem["priced_cost_minor"] != float64(150) {
		t.Fatalf("normal day must stay known when other days have missing runs: %v", okItem)
	}

	zeroItem := byDay[dayMissingZero]
	zeroHeadless := zeroItem["headless"].(map[string]any)
	if zeroHeadless["cost_status"] != "unknown" || zeroHeadless["cost_minor"] != nil ||
		zeroHeadless["priced_cost_minor"] != float64(0) ||
		zeroHeadless["currency"] != "CNY" || zeroHeadless["currency_decimals"] != float64(2) ||
		zeroItem["cost_status"] != "unknown" || zeroItem["cost_minor"] != nil ||
		zeroItem["priced_cost_minor"] != float64(20) ||
		zeroItem["currency"] != "CNY" || zeroItem["currency_decimals"] != float64(2) {
		t.Fatalf("0-token missing day must strictly return unknown/nil: %v", zeroItem)
	}

	pricedItem := byDay[dayMissingPriced]
	pricedHeadless := pricedItem["headless"].(map[string]any)
	if pricedHeadless["cost_status"] != "unknown" || pricedHeadless["cost_minor"] != nil ||
		pricedHeadless["priced_cost_minor"] != float64(50) ||
		pricedItem["cost_status"] != "unknown" || pricedItem["cost_minor"] != nil ||
		pricedItem["priced_cost_minor"] != float64(60) {
		t.Fatalf("fully-priced missing day must strictly return unknown/nil: %v", pricedItem)
	}
}

func TestAIEdgeOptDailyRunsHardGateRollbackManualAndScheduleSkip(t *testing.T) {
	parallelTest(t)
	// 1. 默认上限 4：第 5 次优选自动任务被拦，observation 自动任务可继续跑到 10，手动任务不受次数限制，/admin/ai/usage 暴露字段
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok", Model: "deepseek-chat", Usage: &dsh.Usage{
			InputTokens: 100, OutputTokens: 50, TotalTokens: 150, Steps: 1, Complete: true,
		}}}, nil
	}
	autoCtx := context.WithValue(ctx, automaticDraftKey{}, true)
	for i := range 4 {
		profile := "edge-optimize"
		if i%2 == 1 {
			profile = "automatic-edge-optimize"
		}
		if _, err := s.runDSHProfile(autoCtx, "opt-"+itoa(i), profile); err != nil {
			t.Fatalf("auto edge-optimize run %d failed: %v", i+1, err)
		}
	}
	usageMid := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	midHeadless := usageMid["totals"].(map[string]any)["headless"].(map[string]any)
	if usageMid["today_edge_opt_auto_runs"] != float64(4) ||
		usageMid["daily_edge_opt_runs_limit"] != float64(4) ||
		usageMid["today_auto_runs"] != float64(4) ||
		usageMid["daily_auto_runs_limit"] != float64(10) ||
		midHeadless["edge_opt_auto_runs"] != float64(4) {
		t.Fatalf("unexpected usage counters after 4 edge-opt auto runs: %v", usageMid)
	}
	if _, err := s.runDSHProfile(autoCtx, "opt-5a", "edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("5th edge-optimize auto run expected errAIBudgetExceeded, got %v", err)
	}
	if _, err := s.runDSHProfile(autoCtx, "opt-5b", "automatic-edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("5th automatic-edge-optimize run expected errAIBudgetExceeded, got %v", err)
	}
	// 非优选自动任务仍可继续跑到全局 DailyAutoRunsLimit=10
	for i := range 6 {
		profile := "observation"
		if i%2 == 1 {
			profile = "automatic-observe"
		}
		if _, err := s.runDSHProfile(autoCtx, "obs-"+itoa(i), profile); err != nil {
			t.Fatalf("auto observation run %d should succeed while edge-opt is capped: %v", i+1, err)
		}
	}
	if _, err := s.runDSHProfile(autoCtx, "obs-11", "observation"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("11th auto run expected errAIBudgetExceeded, got %v", err)
	}
	// 手动执行（即使 profile 为 edge-optimize）不受 MaxDailyRuns 与 DailyAutoRunsLimit 限制
	if _, err := s.runDSHProfile(ctx, "manual-edge-opt", "edge-optimize"); err != nil {
		t.Fatalf("manual edge-optimize run should not be blocked by auto run limits: %v", err)
	}

	// 2. release() 幂等回滚、dsh-analysis-capacity 占满回滚与并发严格 4 次
	s2, admin2 := newInstalledServer(t)
	ctx2 := t.Context()
	opt := defaultAIOptimizationSettings()
	opt.MaxDailyRuns = 1
	if err := s2.saveAIOptimizationSettings(ctx2, opt); err != nil {
		t.Fatal(err)
	}
	rel, _, err := s2.checkAndReserveAIRun(ctx2, true, "edge-optimize")
	if err != nil {
		t.Fatalf("reserve 1 failed: %v", err)
	}
	if _, _, err := s2.checkAndReserveAIRun(ctx2, true, "automatic-edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("expected errAIBudgetExceeded when limit=1, got %v", err)
	}
	rel()
	rel() // 幂等：重复释放不得重复递减或报错
	uAfterRel := mustJSON(t, admin2, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	if uAfterRel["today_auto_runs"] != float64(0) || uAfterRel["today_edge_opt_auto_runs"] != float64(0) || uAfterRel["daily_edge_opt_runs_limit"] != float64(1) {
		t.Fatalf("expected 0/0 after release rollback: %v", uAfterRel)
	}
	// capacity busy 时 runDSHProfile 必须回滚 AutoRuns 与 EdgeOptAutoRuns
	if err := s2.saveDSHSettings(ctx2, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	s2.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		t.Fatal("jobRunner must not run when capacity is occupied")
		return dsh.JobResult{}, nil
	}
	if ok, kvErr := s2.Store.KV.SetNX(ctx2, "dsh-analysis-capacity", "occupied", time.Minute); kvErr != nil || !ok {
		t.Fatalf("seed capacity lock failed: ok=%v err=%v", ok, kvErr)
	}
	if _, err := s2.runDSHProfile(context.WithValue(ctx2, automaticDraftKey{}, true), "busy-opt", "edge-optimize"); !errors.Is(err, errDSHAnalysisBusy) {
		t.Fatalf("expected errDSHAnalysisBusy, got %v", err)
	}
	_ = s2.Store.KV.Del(ctx2, "dsh-analysis-capacity")
	uAfterBusy := mustJSON(t, admin2, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	if uAfterBusy["today_auto_runs"] != float64(0) || uAfterBusy["today_edge_opt_auto_runs"] != float64(0) {
		t.Fatalf("expected rollback after busy failure, got %v", uAfterBusy)
	}
	// 并发下 MaxDailyRuns=4 严格放行 4 次
	opt.MaxDailyRuns = 4
	if err := s2.saveAIOptimizationSettings(ctx2, opt); err != nil {
		t.Fatal(err)
	}
	var concOK, concBlocked atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s2.checkAndReserveAIRun(ctx2, true, "edge-optimize")
			switch {
			case err == nil:
				concOK.Add(1)
			case errors.Is(err, errAIBudgetExceeded):
				concBlocked.Add(1)
			default:
				t.Errorf("unexpected concurrent err: %v", err)
			}
		}()
	}
	wg.Wait()
	if concOK.Load() != 4 || concBlocked.Load() != 4 {
		t.Fatalf("concurrent edge-optimize gate: allowed=%d blocked=%d, want 4/4", concOK.Load(), concBlocked.Load())
	}

	// 3. RunAIOptimization 发现劣化桶但在达到 MaxDailyRuns 或 DailyAutoRunsLimit 时跳过入队且不设单节点冷却，放宽后可立即入队
	s3, admin3, n, pool := edgeDraftFixture(t)
	ctx3 := t.Context()
	cands3, err := s3.nodeEdgeCandidates(ctx3, pool.ID)
	if err != nil || len(cands3) != 2 {
		t.Fatal(cands3, err)
	}
	cands3[1] = cands3[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx3)
	seedDegradedEdgeBucketScore(t, s3, n.ID, cands3[0].Code, "as4134", 4, 0.25, 0.50)
	g := s3.Store.Ent.Gate.GetX(ctx3, n.GateID)
	s3.Store.Ent.Gate.UpdateOneID(g.ID).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).SetCenterURL("http://127.0.0.1:22341").
		SetListeningPorts([]map[string]any{{"port": n.Port, "proto": nodeProtos(n.Protocol)[0]}}).ExecX(ctx3)
	if err := s3.saveDSHSettings(ctx3, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin3, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60,
		"max_daily_runs": 4, "auto_draft": true,
	}, 200)
	for range 4 {
		if _, _, err := s3.checkAndReserveAIRun(ctx3, true, "edge-optimize"); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	if err := s3.RunAIOptimization(ctx3, now); err != nil {
		t.Fatal(err)
	}
	cooldownKey := aiOptimizationNodeCooldownPrefix + itoa(n.ID)
	if _, cooling, _ := s3.Store.KV.Get(ctx3, cooldownKey); cooling {
		t.Fatalf("node cooldown must NOT be consumed when EdgeOptAutoRuns reaches MaxDailyRuns")
	}
	if cnt, _ := s3.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx3); cnt != 0 {
		t.Fatalf("expected 0 observations enqueued when EdgeOptAutoRuns capped, got %d", cnt)
	}

	// 放宽 max_daily_runs=5，但将全局 daily_auto_runs_limit 收紧为 4（AutoRuns=4 >= 4）-> 仍跳过入队且不设单节点冷却
	mustJSON(t, admin3, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60,
		"max_daily_runs": 5, "auto_draft": true,
	}, 200)
	mustJSON(t, admin3, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY", "daily_auto_runs_limit": 4, "usage_retention_days": 90,
	}, 200)
	_ = s3.Store.KV.Del(ctx3, aiOptimizationTickKVKey)
	if err := s3.RunAIOptimization(ctx3, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, cooling, _ := s3.Store.KV.Get(ctx3, cooldownKey); cooling {
		t.Fatalf("node cooldown must NOT be consumed when AutoRuns reaches DailyAutoRunsLimit")
	}
	if cnt, _ := s3.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx3); cnt != 0 {
		t.Fatalf("expected 0 observations enqueued when AutoRuns capped, got %d", cnt)
	}

	// 放宽全局上限到 10 后，因先前未设节点冷却，可立即入队并设置冷却
	mustJSON(t, admin3, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY", "daily_auto_runs_limit": 10, "usage_retention_days": 90,
	}, 200)
	_ = s3.Store.KV.Del(ctx3, aiOptimizationTickKVKey)
	if err := s3.RunAIOptimization(ctx3, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if cnt, _ := s3.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx3); cnt != 1 {
		t.Fatalf("expected 1 observation enqueued once limits allow, got %d", cnt)
	}
	if _, cooling, _ := s3.Store.KV.Get(ctx3, cooldownKey); !cooling {
		t.Fatalf("expected node cooldown set after observation enqueued")
	}
}

func TestAIOptimizationNodeCooldownThrottleAndRelease(t *testing.T) {
	parallelTest(t)
	// 场景 A：同轮双节点受 max_daily_runs=1 节流停止后续入队；同身份 !created 释放刚占冷却；每日全局上限同样截断后续入队
	setupDualNodes := func(maxDailyRuns, dailyAutoLimit int) (*Server, *testClient, *ent.Node, *ent.Node, *ent.EdgePool) {
		t.Helper()
		s, admin, n1, pool := edgeDraftFixture(t)
		ctx := t.Context()
		created2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id": n1.GateID, "preset": "vless-reality", "skip_probe": true,
		}, 200)
		n2 := s.Store.Ent.Node.GetX(ctx, int(created2["id"].(float64)))
		n2 = n2.Update().SetPort(2054).SetNetwork("grpc").SetSecurity("tls").SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).
			SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir"}).SaveX(ctx)

		cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
		if err != nil || len(cands) != 2 {
			t.Fatal(cands, err)
		}
		cands[1] = cands[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx)
		seedDegradedEdgeBucketScore(t, s, n1.ID, cands[0].Code, "as4134", 4, 0.25, 0.50)
		seedDegradedEdgeBucketScore(t, s, n2.ID, cands[0].Code, "as4134", 4, 0.25, 0.50)
		g := s.Store.Ent.Gate.GetX(ctx, n1.GateID)
		s.Store.Ent.Gate.UpdateOneID(g.ID).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).SetCenterURL("http://127.0.0.1:22341").
			SetListeningPorts([]map[string]any{
				{"port": n1.Port, "proto": nodeProtos(n1.Protocol)[0]},
				{"port": n2.Port, "proto": nodeProtos(n2.Protocol)[0]},
			}).ExecX(ctx)
		if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
			t.Fatal(err)
		}
		model := opsLaya(t, "suspicious")
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
		mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
			"currency": "CNY", "daily_budget_minor": 500, "daily_auto_runs_limit": dailyAutoLimit, "usage_retention_days": 90,
		}, 200)
		mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
			"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60,
			"max_daily_runs": maxDailyRuns, "auto_draft": true,
		}, 200)
		return s, admin, n1, n2, pool
	}

	s, admin, n1, n2, _ := setupDualNodes(1, 10)
	ctx := t.Context()
	now := time.Now().UTC()
	if err := s.RunAIOptimization(ctx, now); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected exactly 1 enqueued observation when max_daily_runs=1, got %d (%v)", len(pending), err)
	}
	var firstRec observationRecord
	if err := decodeStrict(pending[0].Data, &firstRec); err != nil {
		t.Fatal(err)
	}
	n1CoolKey := aiOptimizationNodeCooldownPrefix + itoa(n1.ID)
	n2CoolKey := aiOptimizationNodeCooldownPrefix + itoa(n2.ID)
	tok1, hasN1Cool, err := s.Store.KV.Get(ctx, n1CoolKey)
	if err != nil || !hasN1Cool || len(tok1) != 24 {
		t.Fatalf("expected 24-hex cooldown token on node1, got ok=%v val=%q err=%v", hasN1Cool, tok1, err)
	}
	if firstRec.CooldownKey != n1CoolKey || firstRec.CooldownToken != tok1 {
		t.Fatalf("observation record missing cooldown ownership metadata: %+v", firstRec)
	}
	if strings.Contains(firstRec.ExternalData.Text, tok1) || strings.Contains(firstRec.ExternalData.Text, n1CoolKey) {
		t.Fatalf("cooldown metadata leaked into ExternalData.Text: %s", firstRec.ExternalData.Text)
	}
	if _, hasN2Cool, _ := s.Store.KV.Get(ctx, n2CoolKey); hasN2Cool {
		t.Fatalf("node2 must NOT acquire cooldown when tick stopped at max_daily_runs=1")
	}

	// 同分钟清 tick 与 node1 冷却并放宽 max_daily_runs=2 重跑：同分钟 EdgeScore 产出同文本去重 (!created) 并释放刚占的新冷却，node2 成功入队并占冷却
	_ = s.Store.KV.Del(ctx, aiOptimizationTickKVKey)
	_ = s.Store.KV.Del(ctx, n1CoolKey)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60,
		"max_daily_runs": 2, "auto_draft": true,
	}, 200)
	if err := s.RunAIOptimization(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt, _ := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx); cnt != 2 {
		t.Fatalf("expected node2 enqueued after node1 dedup (!created), count=%d", cnt)
	}
	if _, stillCooling, _ := s.Store.KV.Get(ctx, n1CoolKey); stillCooling {
		t.Fatalf("node1 cooldown must be released when enqueueObservationStatus returns created=false")
	}
	if _, hasN2Cool, _ := s.Store.KV.Get(ctx, n2CoolKey); !hasN2Cool {
		t.Fatalf("expected node2 cooldown set after node2 enqueued")
	}

	// 全局 daily_auto_runs_limit=1（即使 max_daily_runs=5）同样在单轮内阻止第 2 节点入队与占冷却
	sCap, _, capN1, capN2, _ := setupDualNodes(5, 1)
	if err := sCap.RunAIOptimization(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt, _ := sCap.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx); cnt != 1 {
		t.Fatalf("expected 1 observation when daily_auto_runs_limit=1, got %d", cnt)
	}
	if _, ok1, _ := sCap.Store.KV.Get(ctx, aiOptimizationNodeCooldownPrefix+itoa(capN1.ID)); !ok1 {
		t.Fatalf("expected first node cooldown when daily_auto_runs_limit=1")
	}
	if _, ok2, _ := sCap.Store.KV.Get(ctx, aiOptimizationNodeCooldownPrefix+itoa(capN2.ID)); ok2 {
		t.Fatalf("second node must NOT acquire cooldown when daily_auto_runs_limit=1 reached")
	}

	// 场景 B：analyzeObservation 派发前拒绝全分支释放冷却、CAS 防误删、入模隔离，及已派发成功/超时/未完成保留冷却
	seedQueuedObs := func(srv *Server, nodeNum int, token string) (int, observationRecord, string) {
		t.Helper()
		cKey := aiOptimizationNodeCooldownPrefix + itoa(nodeNum)
		if err := srv.Store.KV.Set(ctx, cKey, token, time.Hour); err != nil {
			t.Fatal(err)
		}
		profile, err := srv.aiProfile(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rec := observationRecord{
			ID:             randomHex(32),
			Point:          "edge.bucket",
			Resource:       "node:" + itoa(nodeNum),
			Origin:         "center.RunAIOptimization",
			TraceID:        randomHex(16),
			CreatedAt:      time.Now().UTC(),
			FinishedAt:     time.Now().UTC(),
			ProfileVersion: profile.Revision,
			Config:         profile.Effective.Observations["edge.bucket"],
			Timezone:       *profile.Effective.Timezone,
			Day:            time.Now().UTC().Format(time.DateOnly),
			CooldownKey:    cKey,
			CooldownToken:  token,
			DSHStatus:      "queued",
		}
		rec.ExternalData.Text = "edge latency improved"
		row, err := srv.Store.Ent.Resource.Create().SetKind(observationKind).SetKey(rec.ID).SetData(mustToMap(t, rec)).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return row.ID, rec, cKey
	}

	layaSrv := opsLaya(t, "suspicious")
	setupAutoEnv := func(srv *Server, srvAdmin *testClient) {
		t.Helper()
		saveVerifiedLayaFixture(t, srv, srvAdmin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		if err := srv.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
			t.Fatal(err)
		}
	}

	// 验证 cooldown_key / cooldown_token 不参与 key digest 去重键
	sDigest, adminDigest := newInstalledServer(t)
	setupAutoEnv(sDigest, adminDigest)
	idA, createdA, errA := sDigest.enqueueObservationStatus(ctx, observationInput{
		Point: "edge.bucket", Resource: "node:1", Identity: "same-id", Text: "same-text", Origin: "center.RunAIOptimization",
		CooldownKey: "k1", CooldownToken: "t1",
	})
	idB, createdB, errB := sDigest.enqueueObservationStatus(ctx, observationInput{
		Point: "edge.bucket", Resource: "node:1", Identity: "same-id", Text: "same-text", Origin: "center.RunAIOptimization",
		CooldownKey: "k2", CooldownToken: "t2",
	})
	if errA != nil || errB != nil || !createdA || createdB || idA != idB {
		t.Fatalf("cooldown metadata must not affect observation digest: idA=%q createdA=%v errA=%v idB=%q createdB=%v errB=%v", idA, createdA, errA, idB, createdB, errB)
	}

	rejectionCases := []struct {
		name            string
		wantStatus      string
		wantCode        string
		wantRunnerCalls int32
		setup           func(srv *Server, r *observationRecord)
	}{
		{
			name:       "disabled_auto_ai",
			wantStatus: "not_requested",
			wantCode:   "automatic_ai_disabled",
			setup: func(srv *Server, _ *observationRecord) {
				_ = srv.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: false})
			},
		},
		{
			name:       "profile_revision_mismatch",
			wantStatus: "paused",
			wantCode:   "analysis_profile_changed",
			setup: func(_ *Server, r *observationRecord) {
				r.ProfileVersion = "stale-profile-revision"
			},
		},
		{
			name:       "budget_exceeded",
			wantStatus: "paused",
			wantCode:   "ai_budget_exceeded",
			setup: func(srv *Server, _ *observationRecord) {
				_ = srv.saveAICostPolicy(ctx, aiCostPolicy{Currency: "CNY", Prices: map[string]aiModelPrice{}, DailyAutoRunsLimit: 0, UsageRetentionDays: 90})
			},
		},
		{
			name:       "auto_cooldown",
			wantStatus: "paused",
			wantCode:   "ai_auto_cooldown",
			setup: func(srv *Server, _ *observationRecord) {
				_ = srv.saveAICostPolicy(ctx, aiCostPolicy{Currency: "CNY", Prices: map[string]aiModelPrice{}, DailyAutoRunsLimit: 10, AutoRunCooldownSeconds: 300, UsageRetentionDays: 90})
				_ = srv.Store.KV.Set(ctx, aiAutoCooldownKey, "busy", time.Minute)
			},
		},
		{
			name:       "dsh_capacity_busy",
			wantStatus: "paused",
			wantCode:   "analysis_capacity",
			setup: func(srv *Server, _ *observationRecord) {
				_ = srv.Store.KV.Set(ctx, "dsh-analysis-capacity", "occupied", time.Minute)
			},
		},
		{
			name:       "unverified_dsh",
			wantStatus: "failed",
			wantCode:   "analysis_version_unverified",
			setup: func(srv *Server, _ *observationRecord) {
				srv.dsh.mu.Lock()
				srv.dsh.jobRunner = nil
				srv.dsh.verified = false
				srv.dsh.mu.Unlock()
			},
		},
		{
			name:            "job_not_dispatched",
			wantStatus:      "failed",
			wantCode:        "analysis_unavailable",
			wantRunnerCalls: 1,
			setup:           func(_ *Server, _ *observationRecord) {},
		},
	}

	for idx, tc := range rejectionCases {
		t.Run("release_"+tc.name, func(t *testing.T) {
			srv, srvAdmin := newInstalledServer(t)
			setupAutoEnv(srv, srvAdmin)
			var runnerCalls atomic.Int32
			srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
				runnerCalls.Add(1)
				return dsh.JobResult{Result: dsh.Result{Completed: true}}, nil
			}
			id, rec, cKey := seedQueuedObs(srv, 100+idx, "tok-"+tc.name)
			tc.setup(srv, &rec)
			if tc.name == "job_not_dispatched" {
				srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
					runnerCalls.Add(1)
					return dsh.JobResult{}, fmt.Errorf("write failed: %w", errDSHJobNotDispatched)
				}
			}
			_ = srv.analyzeObservation(ctx, id, &rec)
			if rec.DSHStatus != tc.wantStatus || rec.DSHCode != tc.wantCode || runnerCalls.Load() != tc.wantRunnerCalls {
				t.Fatalf("%s: status=%q code=%q calls=%d, want %q/%q/%d", tc.name, rec.DSHStatus, rec.DSHCode, runnerCalls.Load(), tc.wantStatus, tc.wantCode, tc.wantRunnerCalls)
			}
			if _, ok, _ := srv.Store.KV.Get(ctx, cKey); ok {
				t.Fatalf("%s: expected cooldown key %s released", tc.name, cKey)
			}
		})
	}

	// 完整 processObservation 链路在 errAIBudgetExceeded 时释放冷却（含 CAS 防误删新令牌校验）
	sFlow, adminFlow := newInstalledServer(t)
	setupAutoEnv(sFlow, adminFlow)
	if err := sFlow.saveAICostPolicy(ctx, aiCostPolicy{Currency: "CNY", Prices: map[string]aiModelPrice{}, DailyAutoRunsLimit: 0, UsageRetentionDays: 90}); err != nil {
		t.Fatal(err)
	}
	sFlow.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
		t.Fatal("jobRunner must not be invoked when DailyAutoRunsLimit=0")
		return dsh.JobResult{}, nil
	}
	flowCoolKey := aiOptimizationNodeCooldownPrefix + "77"
	flowToken := "tok-flow-release"
	if err := sFlow.Store.KV.Set(ctx, flowCoolKey, flowToken, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, created, err := sFlow.enqueueObservationStatus(ctx, observationInput{
		Point:         "edge.bucket",
		Resource:      "node:77",
		Identity:      "flow-budget-reject",
		Text:          "standby latency improved",
		Origin:        "center.RunAIOptimization",
		CooldownKey:   flowCoolKey,
		CooldownToken: flowToken,
	}); err != nil || !created {
		t.Fatalf("enqueue flow observation failed: created=%v err=%v", created, err)
	}
	_ = sFlow.processObservation(ctx)
	if _, ok, _ := sFlow.Store.KV.Get(ctx, flowCoolKey); ok {
		t.Fatalf("processObservation rejection by budget must release node cooldown")
	}

	// CAS 防误删：当 KV 中已有新令牌时，旧令牌释放不得删除新令牌
	casKey := aiOptimizationNodeCooldownPrefix + "88"
	idCAS, recCAS, _ := seedQueuedObs(sFlow, 88, "stale-token")
	if err := sFlow.Store.KV.Set(ctx, casKey, "newer-token", time.Hour); err != nil {
		t.Fatal(err)
	}
	_ = sFlow.analyzeObservation(ctx, idCAS, &recCAS)
	if recCAS.DSHStatus != "paused" || recCAS.DSHCode != "ai_budget_exceeded" {
		t.Fatalf("CAS check expected paused/ai_budget_exceeded, got %s/%s", recCAS.DSHStatus, recCAS.DSHCode)
	}
	if gotTok, ok, _ := sFlow.Store.KV.Get(ctx, casKey); !ok || gotTok != "newer-token" {
		t.Fatalf("stale token release deleted or mutated newer token: ok=%v got=%q", ok, gotTok)
	}

	// 对比：派发成功、派发后未完成、派发后超时均保留冷却，且入模任务 JSON 不含冷却字段
	retainCases := []struct {
		name           string
		expireOnRunner bool
		wantStatus     string
		wantCode       string
		jobRunner      func(context.Context, dsh.JobRequest) (dsh.JobResult, error)
	}{
		{
			name:       "dispatched_succeeded",
			wantStatus: "succeeded",
			wantCode:   "",
			jobRunner: func(_ context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
				if strings.Contains(req.Task, "cooldown_key") || strings.Contains(req.Task, "cooldown_token") || strings.Contains(req.Task, "tok-retain-") {
					return dsh.JobResult{}, errors.New("cooldown metadata leaked into model prompt")
				}
				return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
			},
		},
		{
			name:       "dispatched_incomplete",
			wantStatus: "unknown",
			wantCode:   "analysis_incomplete",
			jobRunner: func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
				return dsh.JobResult{Result: dsh.Result{Completed: false}}, nil
			},
		},
		{
			name:           "dispatched_timeout",
			expireOnRunner: true,
			wantStatus:     "unknown",
			wantCode:       "analysis_timeout",
			jobRunner: func(runCtx context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
				<-runCtx.Done()
				return dsh.JobResult{}, runCtx.Err()
			},
		},
	}

	for idx, tc := range retainCases {
		t.Run("retain_"+tc.name, func(t *testing.T) {
			srv, srvAdmin := newInstalledServer(t)
			setupAutoEnv(srv, srvAdmin)
			var runnerCalls atomic.Int32
			runCtx := ctx
			var expire func()
			if tc.expireOnRunner {
				manual := newManualDeadlineContext(ctx)
				runCtx = manual
				expire = manual.expire
			}
			srv.dsh.jobRunner = func(jobCtx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
				runnerCalls.Add(1)
				if expire != nil {
					expire()
				}
				return tc.jobRunner(jobCtx, req)
			}
			tok := "tok-retain-" + tc.name
			id, rec, cKey := seedQueuedObs(srv, 200+idx, tok)
			_ = srv.analyzeObservation(runCtx, id, &rec)
			if rec.DSHStatus != tc.wantStatus || rec.DSHCode != tc.wantCode || runnerCalls.Load() != 1 {
				t.Fatalf("%s: status=%q code=%q calls=%d, want %q/%q/1", tc.name, rec.DSHStatus, rec.DSHCode, runnerCalls.Load(), tc.wantStatus, tc.wantCode)
			}
			if gotTok, ok, _ := srv.Store.KV.Get(ctx, cKey); !ok || gotTok != tok {
				t.Fatalf("%s: expected cooldown retained (%q), got ok=%v val=%q", tc.name, tok, ok, gotTok)
			}
		})
	}
}

type manualDeadlineContext struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newManualDeadlineContext(parent context.Context) *manualDeadlineContext {
	return &manualDeadlineContext{Context: parent, done: make(chan struct{})}
}

func (c *manualDeadlineContext) Done() <-chan struct{} { return c.done }

func (c *manualDeadlineContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return c.Context.Err()
	}
}

func (c *manualDeadlineContext) expire() {
	c.once.Do(func() { close(c.done) })
}

const dispatchEventWaitTimeout = 10 * time.Second

func watchForDispatchedJobFile(t *testing.T, srv *Server, onDispatched func()) (<-chan bool, func()) {
	t.Helper()
	jobsDir := filepath.Join(srv.dshLayout().Control(), "jobs")
	if err := os.MkdirAll(jobsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srv.dshLayout().Status(), "jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	foundCh := make(chan bool, 1)
	var once sync.Once
	var stopOnce sync.Once
	hookID := srv.dsh.addJobDispatchHook(func(req dsh.JobRequest, path string) {
		if req.ID == "" || filepath.Dir(path) != jobsDir || !strings.HasSuffix(path, ".json") {
			return
		}
		once.Do(func() {
			onDispatched()
			foundCh <- true
		})
	})
	stop := func() {
		stopOnce.Do(func() {
			srv.dsh.removeJobDispatchHook(hookID)
			once.Do(func() { foundCh <- false })
		})
	}
	t.Cleanup(stop)
	return foundCh, stop
}

func waitForDispatchedJob(t *testing.T, foundCh <-chan bool, step string) bool {
	t.Helper()
	select {
	case ok := <-foundCh:
		return ok
	case <-time.After(dispatchEventWaitTimeout):
		t.Fatalf("timed out after %s waiting for dispatched job event at step %s", dispatchEventWaitTimeout, step)
		return false
	}
}

func TestAIObservationAnalyzePreDispatchExitAndProcessCooldown(t *testing.T) {
	parallelTest(t)
	setupAutoEnv := func(t *testing.T, layaURL string) *Server {
		t.Helper()
		srv, srvAdmin := newInstalledServer(t)
		saveVerifiedLayaFixture(t, srv, srvAdmin, map[string]any{"url": layaURL, "model": "observer"})
		if err := srv.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
			t.Fatal(err)
		}
		return srv
	}

	enqueuePendingWithCooldown := func(t *testing.T, srv *Server, nodeNum int, token, identity string) (string, string) {
		t.Helper()
		ctx := t.Context()
		cKey := aiOptimizationNodeCooldownPrefix + itoa(nodeNum)
		if err := srv.Store.KV.Set(ctx, cKey, token, time.Hour); err != nil {
			t.Fatal(err)
		}
		obsID, created, err := srv.enqueueObservationStatus(ctx, observationInput{
			Point:         "edge.bucket",
			Resource:      "node:" + itoa(nodeNum),
			Identity:      identity,
			Text:          "standby latency improved",
			Origin:        "center.RunAIOptimization",
			CooldownKey:   cKey,
			CooldownToken: token,
		})
		if err != nil || !created {
			t.Fatalf("enqueue observation failed: created=%v err=%v", created, err)
		}
		return obsID, cKey
	}

	loadFinalizedObs := func(t *testing.T, srv *Server, obsID string) observationRecord {
		t.Helper()
		ctx := t.Context()
		if cnt, err := srv.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx); err != nil || cnt != 0 {
			t.Fatalf("expected observation moved out of pending, got pending=%d err=%v", cnt, err)
		}
		row, err := srv.Store.Ent.Resource.Query().Where(resource.KindEQ(observationKind), resource.KeyEQ(obsID)).Only(ctx)
		if err != nil {
			t.Fatalf("expected finalized observation %s: %v", obsID, err)
		}
		var rec observationRecord
		if err := decodeStrict(row.Data, &rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}

	layaSuspicious := opsLaya(t, "suspicious")

	// 1. finishObservation 将行迁出 pending 并过 automaticAI 后，aiProfile(L568) 因上下文取消失败：返回原错、未调派发器且释放冷却
	t.Run("finish_then_ai_profile_canceled", func(t *testing.T) {
		srv := setupAutoEnv(t, layaSuspicious.URL)
		var runnerCalls atomic.Int32
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			runnerCalls.Add(1)
			t.Error("jobRunner must not run when aiProfile fails with context.Canceled")
			return dsh.JobResult{}, nil
		}
		obsID, cKey := enqueuePendingWithCooldown(t, srv, 401, "tok-f1-cancel", "f1-aiprofile-cancel")

		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var finishDone atomic.Bool
		var sawDSHAfterFinish atomic.Bool
		var sawLayaAfterFinish atomic.Bool
		var aiProfileEntered atomic.Int32

		origLock := srv.Store.Lock
		srv.Store.Lock = &testHookLocker{
			Locker: origLock,
			do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
				err := origLock.Do(lockCtx, name, fn)
				if err == nil && name == "observation-summary" {
					finishDone.Store(true)
				}
				return err
			},
		}
		defer func() { srv.Store.Lock = origLock }()

		srv.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(qCtx context.Context, query ent.Query) (ent.Value, error) {
				if finishDone.Load() && sawDSHAfterFinish.Load() && sawLayaAfterFinish.Load() {
					if aiProfileEntered.Add(1) == 1 {
						cancel()
					}
				}
				v, err := next.Query(qCtx, query)
				if err == nil && finishDone.Load() {
					if rows, ok := v.([]*ent.Setting); ok {
						for _, row := range rows {
							if row.Key == dshSettingKey {
								sawDSHAfterFinish.Store(true)
							}
							if row.Key == "laya" {
								sawLayaAfterFinish.Store(true)
							}
						}
					}
				}
				return v, err
			})
		}))

		err := srv.processObservation(runCtx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from aiProfile, got %v", err)
		}
		if aiProfileEntered.Load() != 1 || runnerCalls.Load() != 0 {
			t.Fatalf("expected aiProfile intercepted once and 0 jobRunner calls, got profile=%d runner=%d", aiProfileEntered.Load(), runnerCalls.Load())
		}
		rec := loadFinalizedObs(t, srv, obsID)
		if rec.DSHStatus != "queued" {
			t.Fatalf("expected observation left in queued after aiProfile failure, got %s/%s", rec.DSHStatus, rec.DSHCode)
		}
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected cooldown key %s released after finishObservation -> aiProfile cancel", cKey)
		}
	})

	// 2. finishObservation 将行迁出 pending 后，aiProfile(L568) 配置损坏报错：返回原错、未调派发器且释放冷却
	t.Run("finish_then_ai_profile_config_error", func(t *testing.T) {
		srv := setupAutoEnv(t, layaSuspicious.URL)
		var runnerCalls atomic.Int32
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			runnerCalls.Add(1)
			t.Error("jobRunner must not run when aiProfile fails with config error")
			return dsh.JobResult{}, nil
		}
		obsID, cKey := enqueuePendingWithCooldown(t, srv, 402, "tok-f1-cfg-err", "f1-aiprofile-cfg-err")

		origLock := srv.Store.Lock
		var injected atomic.Bool
		srv.Store.Lock = &testHookLocker{
			Locker: origLock,
			do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
				err := origLock.Do(lockCtx, name, fn)
				if err == nil && name == "observation-summary" && !injected.Swap(true) {
					if setErr := srv.Store.Ent.Setting.Create().SetKey(aiProfileKey).SetValue(map[string]any{"schema": 99}).
						OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(lockCtx); setErr != nil {
						return setErr
					}
				}
				return err
			},
		}
		defer func() { srv.Store.Lock = origLock }()

		err := srv.processObservation(t.Context())
		if err == nil || !strings.Contains(err.Error(), "unsupported AI profile document") {
			t.Fatalf("expected unsupported AI profile document error, got %v", err)
		}
		if runnerCalls.Load() != 0 {
			t.Fatalf("expected 0 jobRunner calls, got %d", runnerCalls.Load())
		}
		rec := loadFinalizedObs(t, srv, obsID)
		if rec.DSHStatus != "queued" {
			t.Fatalf("expected observation left in queued after aiProfile config error, got %s/%s", rec.DSHStatus, rec.DSHCode)
		}
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected cooldown key %s released after aiProfile config error", cKey)
		}
	})

	// 3. finishObservation 迁出 pending 后，saveObservationAnalysis(L579) 写 running 失败：返回原错、未调派发器且释放冷却
	t.Run("finish_then_save_running_failed", func(t *testing.T) {
		srv := setupAutoEnv(t, layaSuspicious.URL)
		var runnerCalls atomic.Int32
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			runnerCalls.Add(1)
			t.Error("jobRunner must not run when saveObservationAnalysis running fails")
			return dsh.JobResult{}, nil
		}
		obsID, cKey := enqueuePendingWithCooldown(t, srv, 403, "tok-f1-save-run", "f1-save-running-err")

		errSaveRunning := errors.New("save running analysis failed")
		var intercepted atomic.Int32
		srv.Store.Ent.Audit.Use(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(mCtx context.Context, m ent.Mutation) (ent.Value, error) {
				if am, ok := m.(*ent.AuditMutation); ok {
					action, _ := am.Action()
					result, _ := am.Result()
					if action == "observation.dispatch" && result == "running" {
						intercepted.Add(1)
						return nil, errSaveRunning
					}
				}
				return next.Mutate(mCtx, m)
			})
		})

		err := srv.processObservation(t.Context())
		if !errors.Is(err, errSaveRunning) {
			t.Fatalf("expected errSaveRunning, got %v", err)
		}
		if intercepted.Load() != 1 || runnerCalls.Load() != 0 {
			t.Fatalf("expected save running intercepted once and 0 jobRunner calls, got intercepted=%d runner=%d", intercepted.Load(), runnerCalls.Load())
		}
		rec := loadFinalizedObs(t, srv, obsID)
		if rec.DSHStatus != "queued" {
			t.Fatalf("expected observation rolled back to queued, got %s/%s", rec.DSHStatus, rec.DSHCode)
		}
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected cooldown key %s released after save running failure", cKey)
		}
	})

	// 4. 对照：processObservation 发布任务文件后等待期间取消，保留节点冷却
	t.Run("post_dispatch_wait_canceled_retains_cooldown", func(t *testing.T) {
		srv := setupAutoEnv(t, layaSuspicious.URL)
		srv.dsh.mu.Lock()
		srv.dsh.verified = true
		srv.dsh.mu.Unlock()
		tok := "tok-f1-post-cancel"
		obsID, cKey := enqueuePendingWithCooldown(t, srv, 404, tok, "f1-post-dispatch-cancel")

		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		foundCh, stopWatch := watchForDispatchedJobFile(t, srv, cancel)
		defer stopWatch()

		err := srv.processObservation(runCtx)
		if !waitForDispatchedJob(t, foundCh, "post_dispatch_wait_canceled_retains_cooldown") {
			t.Fatal("did not observe dispatched job file before cancel")
		}
		if err == nil || !strings.Contains(err.Error(), "analysis_cancelled") {
			t.Fatalf("expected analysis_cancelled error, got %v", err)
		}
		rec := loadFinalizedObs(t, srv, obsID)
		if rec.DSHStatus != "cancelled" || rec.DSHCode != "analysis_cancelled" {
			t.Fatalf("expected cancelled/analysis_cancelled, got %s/%s", rec.DSHStatus, rec.DSHCode)
		}
		if gotTok, ok, _ := srv.Store.KV.Get(t.Context(), cKey); !ok || gotTok != tok {
			t.Fatalf("expected cooldown retained (%q) after post-dispatch cancel, got ok=%v val=%q", tok, ok, gotTok)
		}
	})

	// 5. processObservation 非 queued 终态：paused 与 not_requested 释放冷却，blocked 保留冷却
	t.Run("process_observation_non_queued_cooldown", func(t *testing.T) {
		t.Run("paused_laya_version_unverified", func(t *testing.T) {
			unverifiedLaya := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/api/version"):
					_ = json.NewEncoder(w).Encode(map[string]string{"version": "99.0.0"})
				case strings.Contains(r.URL.Path, "/api/show"):
					_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"category": map[string]any{"choice": "suspicious", "confidence": 0.95}}})
				}
			}))
			defer unverifiedLaya.Close()

			srv := setupAutoEnv(t, unverifiedLaya.URL)
			var runnerCalls atomic.Int32
			srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
				runnerCalls.Add(1)
				return dsh.JobResult{}, nil
			}
			obsID, cKey := enqueuePendingWithCooldown(t, srv, 405, "tok-paused", "f1-paused-unverified")
			if err := srv.processObservation(t.Context()); err != nil {
				t.Fatalf("processObservation paused err: %v", err)
			}
			if runnerCalls.Load() != 0 {
				t.Fatalf("expected 0 jobRunner calls, got %d", runnerCalls.Load())
			}
			rec := loadFinalizedObs(t, srv, obsID)
			if rec.DSHStatus != "paused" || rec.DSHCode != "laya_version_unverified" {
				t.Fatalf("expected paused/laya_version_unverified, got %s/%s", rec.DSHStatus, rec.DSHCode)
			}
			if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
				t.Fatalf("expected cooldown key %s released when DSHStatus=paused", cKey)
			}
		})

		t.Run("not_requested_auto_ai_disabled_after_classify", func(t *testing.T) {
			var srvRef *Server
			toggleLaya := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/api/version"):
					_ = json.NewEncoder(w).Encode(map[string]string{"version": strings.TrimPrefix(laya.OllayaVersion, "v")})
				case strings.Contains(r.URL.Path, "/api/show"):
					_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
				default:
					if srvRef != nil {
						_ = srvRef.saveDSHSettings(r.Context(), DSHSettings{Enabled: true, AutoAnalyze: false})
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"category": map[string]any{"choice": "suspicious", "confidence": 0.95}}})
				}
			}))
			defer toggleLaya.Close()

			srv := setupAutoEnv(t, toggleLaya.URL)
			srvRef = srv
			var runnerCalls atomic.Int32
			srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
				runnerCalls.Add(1)
				return dsh.JobResult{}, nil
			}
			obsID, cKey := enqueuePendingWithCooldown(t, srv, 406, "tok-not-req", "f1-not-requested")
			if err := srv.processObservation(t.Context()); err != nil {
				t.Fatalf("processObservation not_requested err: %v", err)
			}
			if runnerCalls.Load() != 0 {
				t.Fatalf("expected 0 jobRunner calls, got %d", runnerCalls.Load())
			}
			rec := loadFinalizedObs(t, srv, obsID)
			if rec.DSHStatus != "not_requested" {
				t.Fatalf("expected DSHStatus=not_requested, got %s/%s", rec.DSHStatus, rec.DSHCode)
			}
			if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
				t.Fatalf("expected cooldown key %s released when DSHStatus=not_requested", cKey)
			}
		})

		t.Run("blocked_laya_not_actionable_retains_cooldown", func(t *testing.T) {
			layaNormal := opsLaya(t, "normal")
			srv := setupAutoEnv(t, layaNormal.URL)
			var runnerCalls atomic.Int32
			srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
				runnerCalls.Add(1)
				return dsh.JobResult{}, nil
			}
			tok := "tok-blocked-keep"
			obsID, cKey := enqueuePendingWithCooldown(t, srv, 407, tok, "f1-blocked")
			if err := srv.processObservation(t.Context()); err != nil {
				t.Fatalf("processObservation blocked err: %v", err)
			}
			if runnerCalls.Load() != 0 {
				t.Fatalf("expected 0 jobRunner calls, got %d", runnerCalls.Load())
			}
			rec := loadFinalizedObs(t, srv, obsID)
			if rec.DSHStatus != "blocked" || rec.DSHCode != "laya_not_actionable" {
				t.Fatalf("expected blocked/laya_not_actionable, got %s/%s", rec.DSHStatus, rec.DSHCode)
			}
			if gotTok, ok, _ := srv.Store.KV.Get(t.Context(), cKey); !ok || gotTok != tok {
				t.Fatalf("expected cooldown key %s retained (%q) when DSHStatus=blocked, got ok=%v val=%q", cKey, tok, ok, gotTok)
			}
		})
	})
}

func TestAIRunGateSharedLockAndAtomicSnapshot(t *testing.T) {
	parallelTest(t)
	// 1. 初始 AutoRuns=1, EdgeOptAutoRuns=1, 全局=10, 优选=1（初始即拒）：
	//    通过锁替身/屏障确保竞争 checkAndReserveAIRun 全部抵达 ai-cost-gate 闸门后，
	//    再按序执行 PUT cost-policy(10->1) 与 PUT optimization(1->4)，验证全程严拒、永不读到 (10,4) 混合快照且严格互斥。
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	if err := s.saveAICostPolicy(ctx, aiCostPolicy{
		Currency: "CNY", Prices: map[string]aiModelPrice{}, DailyAutoRunsLimit: 10, UsageRetentionDays: 90,
	}); err != nil {
		t.Fatal(err)
	}
	opt := defaultAIOptimizationSettings()
	opt.MaxDailyRuns = 1
	if err := s.saveAIOptimizationSettings(ctx, opt); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.checkAndReserveAIRun(ctx, true, "edge-optimize"); err != nil {
		t.Fatalf("initial reserve failed: %v", err)
	}
	if _, _, err := s.checkAndReserveAIRun(ctx, true, "edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("expected initial gate rejection at (AutoRuns=1, EdgeOpt=1, Global=10, Opt=1), got %v", err)
	}

	type gateTagKey struct{}
	type inCostGateCriticalKey struct{}
	const (
		tagReserve = "reserve"
		tagPolicy  = "put-policy"
		tagOpt     = "put-opt"
	)
	const workerCount = 8
	origLock := s.Store.Lock
	var inGate atomic.Int32
	var overlapDetected atomic.Bool
	var reserveArrived atomic.Int32
	var putLockCalls atomic.Int32
	var probeActive atomic.Bool
	var policyReadsInLock atomic.Int64
	var optReadsInLock atomic.Int64
	var unlockedPolicyReads atomic.Int64
	var unlockedOptReads atomic.Int64
	allReservesAtGate := make(chan struct{})
	var allReservesOnce sync.Once
	putPolicyAtGate := make(chan struct{})
	var putPolicyOnce sync.Once
	seenReserve := make([]atomic.Bool, workerCount)
	type reserveIDKey struct{}

	s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(qCtx context.Context, query ent.Query) (ent.Value, error) {
			if !probeActive.Load() {
				return next.Query(qCtx, query)
			}
			// putAIOptimization 在释放锁后渲染响应视图时也会读取 ai-cost-policy，该渲染路径不属闸门内读取。
			if tag, _ := qCtx.Value(gateTagKey{}).(string); tag == tagOpt {
				return next.Query(qCtx, query)
			}
			inLock, _ := qCtx.Value(inCostGateCriticalKey{}).(bool)
			lockedBefore := inLock && inGate.Load() == 1
			v, err := next.Query(qCtx, query)
			lockedAfter := inLock && inGate.Load() == 1
			if err == nil {
				if rows, ok := v.([]*ent.Setting); ok {
					for _, row := range rows {
						switch row.Key {
						case aiCostPolicyKey:
							if lockedBefore && lockedAfter {
								policyReadsInLock.Add(1)
							} else {
								unlockedPolicyReads.Add(1)
							}
						case aiOptimizationKey:
							if lockedBefore && lockedAfter {
								optReadsInLock.Add(1)
							} else {
								unlockedOptReads.Add(1)
							}
						}
					}
				}
			}
			return v, err
		})
	}))

	s.Store.Lock = &testHookLocker{
		Locker: origLock,
		do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
			if name == aiCostGateLockKey {
				switch tag, _ := lockCtx.Value(gateTagKey{}).(string); tag {
				case tagReserve:
					if id, ok := lockCtx.Value(reserveIDKey{}).(int); ok && id >= 0 && id < workerCount {
						if !seenReserve[id].Swap(true) && reserveArrived.Add(1) == workerCount {
							allReservesOnce.Do(func() { close(allReservesAtGate) })
						}
					}
				case tagPolicy:
					putLockCalls.Add(1)
					putPolicyOnce.Do(func() { close(putPolicyAtGate) })
				case tagOpt:
					putLockCalls.Add(1)
				}
			}
			return origLock.Do(lockCtx, name, func(innerCtx context.Context) error {
				if name == aiCostGateLockKey {
					if inGate.Add(1) != 1 {
						overlapDetected.Store(true)
					}
					defer inGate.Add(-1)
					innerCtx = context.WithValue(innerCtx, inCostGateCriticalKey{}, true)
				}
				return fn(innerCtx)
			})
		},
	}

	// 先在独立协程持有 aiCostGateLockKey（不占 SQLite 连接），让竞争协程与首条 PUT 在闸门前真实汇聚
	holderEntered := make(chan struct{})
	releaseHold := make(chan struct{})
	holderDone := make(chan struct{})
	go func() {
		defer close(holderDone)
		_ = origLock.Do(ctx, aiCostGateLockKey, func(context.Context) error {
			close(holderEntered)
			<-releaseHold
			return nil
		})
	}()
	<-holderEntered

	var allowed, blocked, afterSecondPutRejected atomic.Int32
	var secondPutDone, stopContention atomic.Bool
	probeActive.Store(true)
	var wg sync.WaitGroup
	for i := range workerCount {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			rCtx := context.WithValue(context.WithValue(ctx, gateTagKey{}, tagReserve), reserveIDKey{}, id)
			for !stopContention.Load() {
				startedAfterSecondPut := secondPutDone.Load()
				_, _, err := s.checkAndReserveAIRun(rCtx, true, "edge-optimize")
				switch {
				case err == nil:
					allowed.Add(1)
				case errors.Is(err, errAIBudgetExceeded):
					blocked.Add(1)
					if startedAfterSecondPut {
						afterSecondPutRejected.Add(1)
					}
				default:
					t.Errorf("unexpected error during concurrent snapshot check: %v", err)
				}
				runtime.Gosched()
			}
		}(i)
	}

	select {
	case <-allReservesAtGate:
	case <-time.After(5 * time.Second):
		close(releaseHold)
		stopContention.Store(true)
		wg.Wait()
		<-holderDone
		probeActive.Store(false)
		s.Store.Lock = origLock
		t.Fatal("timed out waiting for contending checkAndReserveAIRun workers at gate")
	}

	doTaggedPUT := func(tag, path string, payload any) int {
		b, _ := json.Marshal(payload)
		reqCtx := context.WithValue(ctx, gateTagKey{}, tag)
		req := httptest.NewRequest("PUT", "https://example.com"+path, strings.NewReader(string(b))).WithContext(reqCtx)
		req.Header.Set("Content-Type", "application/json")
		if admin.cookie != nil {
			req.AddCookie(admin.cookie)
		}
		w := httptest.NewRecorder()
		admin.router.ServeHTTP(w, req)
		return w.Code
	}

	policyCodeCh := make(chan int, 1)
	go func() {
		policyCodeCh <- doTaggedPUT(tagPolicy, "/api/v1/admin/ai/cost-policy", map[string]any{
			"currency": "CNY", "daily_auto_runs_limit": 1, "usage_retention_days": 90,
		})
	}()
	select {
	case <-putPolicyAtGate:
	case <-time.After(5 * time.Second):
		close(releaseHold)
		stopContention.Store(true)
		wg.Wait()
		<-holderDone
		probeActive.Store(false)
		s.Store.Lock = origLock
		t.Fatal("timed out waiting for PUT cost-policy at gate")
	}

	// 放行闸门持锁协程，让争抢者与 PUT cost-policy(10->1) 在同锁串行执行
	close(releaseHold)
	if code := <-policyCodeCh; code != 200 {
		stopContention.Store(true)
		wg.Wait()
		<-holderDone
		probeActive.Store(false)
		s.Store.Lock = origLock
		t.Fatalf("PUT cost-policy(10->1) returned %d", code)
	}

	// 紧接着按序执行 PUT optimization(1->4)，并发竞争期间不得存在 (10,4) 窗口
	if code := doTaggedPUT(tagOpt, "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 60, "cooldown_minutes": 120,
		"max_daily_runs": 4, "auto_draft": true,
	}); code != 200 {
		stopContention.Store(true)
		wg.Wait()
		<-holderDone
		probeActive.Store(false)
		s.Store.Lock = origLock
		t.Fatalf("PUT ai/optimization(1->4) returned %d", code)
	}
	secondPutDone.Store(true)

	deadline := time.Now().Add(5 * time.Second)
	for afterSecondPutRejected.Load() < workerCount && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	stopContention.Store(true)
	wg.Wait()
	<-holderDone
	probeActive.Store(false)
	s.Store.Lock = origLock

	if overlapDetected.Load() {
		t.Fatal("detected concurrent entry into aiCostGateLockKey critical section")
	}
	if putLockCalls.Load() < 2 {
		t.Fatalf("expected both PUT handlers to acquire %s, got %d", aiCostGateLockKey, putLockCalls.Load())
	}
	if unlockedPolicyReads.Load() != 0 || unlockedOptReads.Load() != 0 {
		t.Fatalf("detected gate setting reads outside %s critical section: policy=%d opt=%d", aiCostGateLockKey, unlockedPolicyReads.Load(), unlockedOptReads.Load())
	}
	totalReserveCalls := int64(allowed.Load() + blocked.Load())
	if policyReadsInLock.Load() != totalReserveCalls || optReadsInLock.Load() != totalReserveCalls {
		t.Fatalf("expected every checkAndReserveAIRun (%d calls) to read policy/opt inside %s lock, got policy=%d opt=%d",
			totalReserveCalls, aiCostGateLockKey, policyReadsInLock.Load(), optReadsInLock.Load())
	}
	if allowed.Load() != 0 || blocked.Load() < workerCount || afterSecondPutRejected.Load() < 1 {
		t.Fatalf("expected 0 allowed / >=%d blocked / >=1 afterSecondPutRejected across sequential (10,1)->(1,1)->(1,4), got allowed=%d blocked=%d afterSecondPutRejected=%d",
			workerCount, allowed.Load(), blocked.Load(), afterSecondPutRejected.Load())
	}
	usageView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	if usageView["today_auto_runs"] != float64(1) || usageView["today_edge_opt_auto_runs"] != float64(1) ||
		usageView["daily_auto_runs_limit"] != float64(1) || usageView["daily_edge_opt_runs_limit"] != float64(4) {
		t.Fatalf("unexpected usage counters/limits after sequential atomic updates: %v", usageView)
	}

	// 2. 全新实例在 daily_auto_runs_limit=1 且 max_daily_runs=4 下并发竞争，严格仅放行 1 次
	s2, admin2 := newInstalledServer(t)
	ctx2 := t.Context()
	mustJSON(t, admin2, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY", "daily_auto_runs_limit": 1, "usage_retention_days": 90,
	}, 200)
	mustJSON(t, admin2, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 60, "cooldown_minutes": 120,
		"max_daily_runs": 4, "auto_draft": true,
	}, 200)
	var ok2, rej2 atomic.Int32
	start2 := make(chan struct{})
	var wg2 sync.WaitGroup
	for range 8 {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			<-start2
			_, _, err := s2.checkAndReserveAIRun(ctx2, true, "edge-optimize")
			switch {
			case err == nil:
				ok2.Add(1)
			case errors.Is(err, errAIBudgetExceeded):
				rej2.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start2)
	wg2.Wait()
	if ok2.Load() != 1 || rej2.Load() != 7 {
		t.Fatalf("expected 1 allowed / 7 blocked under limit=1 vs opt=4, got %d/%d", ok2.Load(), rej2.Load())
	}
}

func TestAIDSHJobDispatchFailureRollbackAndTimeoutRetention(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	s.dsh.mu.Lock()
	s.dsh.verified = true
	s.dsh.mu.Unlock()

	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY", "daily_auto_runs_limit": 1, "auto_run_cooldown_seconds": 300, "usage_retention_days": 90,
	}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 60, "cooldown_minutes": 120,
		"max_daily_runs": 1, "auto_draft": true,
	}, 200)

	// 1. control/jobs 被普通文件占位导致 WriteShared 失败：必须回滚配额与冷却且不记用量，随后可立即重领
	controlDir := s.dshLayout().Control()
	if err := os.MkdirAll(controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jobsPath := filepath.Join(controlDir, "jobs")
	if err := os.WriteFile(jobsPath, []byte("occupy"), 0o644); err != nil {
		t.Fatal(err)
	}
	autoCtx := context.WithValue(ctx, automaticDraftKey{}, true)
	if _, err := s.runDSHProfile(autoCtx, "write-fail", "edge-optimize"); !errors.Is(err, errDSHJobNotDispatched) {
		t.Fatalf("expected errDSHJobNotDispatched when control/jobs is a file, got %v", err)
	}
	uAfterFail := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	failHeadless := uAfterFail["totals"].(map[string]any)["headless"].(map[string]any)
	if uAfterFail["today_auto_runs"] != float64(0) || uAfterFail["today_edge_opt_auto_runs"] != float64(0) ||
		failHeadless["calls"] != float64(0) || failHeadless["usage_missing_runs"] != float64(0) {
		t.Fatalf("expected full quota and usage rollback when WriteShared failed: %v", uAfterFail)
	}
	if _, active, _ := s.Store.KV.Get(ctx, aiAutoCooldownKey); active {
		t.Fatalf("expected aiAutoCooldownKey rolled back when WriteShared failed")
	}

	// 2. 移除占位文件后建好目录，控制文件成功写出但等待状态超时：必须保留配额与冷却
	if err := os.Remove(jobsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(jobsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.dshLayout().Status(), "jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	timeoutCtx := newManualDeadlineContext(autoCtx)
	found, stopWatch := watchForDispatchedJobFile(t, s, timeoutCtx.expire)
	_, timeoutErr := s.runDSHProfile(timeoutCtx, "dispatched-then-timeout", "edge-optimize")
	stopWatch()
	if !waitForDispatchedJob(t, found, "dispatched-then-timeout") {
		t.Fatalf("did not observe dispatched job file before deadline (err=%v)", timeoutErr)
	}
	if !errors.Is(timeoutErr, context.DeadlineExceeded) || errors.Is(timeoutErr, errDSHJobNotDispatched) {
		t.Fatalf("expected DeadlineExceeded after dispatch (not errDSHJobNotDispatched), got %v", timeoutErr)
	}
	uAfterTimeout := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	if uAfterTimeout["today_auto_runs"] != float64(1) || uAfterTimeout["today_edge_opt_auto_runs"] != float64(1) {
		t.Fatalf("expected quota retained after job file written and timed out: %v", uAfterTimeout)
	}
	if _, active, _ := s.Store.KV.Get(ctx, aiAutoCooldownKey); !active {
		t.Fatalf("expected aiAutoCooldownKey retained after job file written and timed out")
	}
	_ = s.Store.KV.Del(ctx, aiAutoCooldownKey)
	if _, _, err := s.checkAndReserveAIRun(ctx, true, "edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("expected errAIBudgetExceeded because quota remained consumed after timeout, got %v", err)
	}
}

func TestAIOptimizationExplicitNullAndDirtyTypeValidation(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	// 先存 max_daily_runs=0
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": false, "interval_minutes": 60, "cooldown_minutes": 120,
		"max_daily_runs": 0, "auto_draft": true,
	}, 200)

	assertStillZero := func(label string) {
		t.Helper()
		view := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
		if view["settings"].(map[string]any)["max_daily_runs"] != float64(0) {
			t.Fatalf("%s: expected persisted max_daily_runs to stay 0, got %v", label, view["settings"])
		}
	}
	putRaw := func(raw string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "https://example.com/api/v1/admin/ai/optimization", strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if admin.cookie != nil {
			req.AddCookie(admin.cookie)
		}
		w := httptest.NewRecorder()
		admin.router.ServeHTTP(w, req)
		return w
	}

	// 根值非对象 JSON（null、数组、数字、字符串、布尔等）必须返回 400 invalid_request 且不覆写已有 0 值
	for _, rawBody := range []string{"null", "  null  ", "[]", "123", `"str"`, "true"} {
		w := putRaw(rawBody)
		if w.Code != 400 {
			t.Fatalf("root body %s: expected 400, got %d (%s)", rawBody, w.Code, w.Body.String())
		}
		res := decode(t, w)
		if errObj, ok := res["error"].(map[string]any); !ok || errObj["code"] != "invalid_request" {
			t.Fatalf("root body %s: expected error.code=invalid_request, got %v", rawBody, res)
		}
		assertStillZero("root_" + rawBody)
	}

	// 根体 {} 仍返回 200 且全字段套默认值（max_daily_runs=4）
	emptyObjW := putRaw("{}")
	if emptyObjW.Code != 200 {
		t.Fatalf("empty object {}: expected 200, got %d (%s)", emptyObjW.Code, emptyObjW.Body.String())
	}
	emptyObjRes := decode(t, emptyObjW)
	if emptyObjRes["settings"].(map[string]any)["max_daily_runs"] != float64(4) {
		t.Fatalf("empty object {} expected default max_daily_runs=4, got %v", emptyObjRes["settings"])
	}
	emptyObjGet := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	if emptyObjGet["settings"].(map[string]any)["max_daily_runs"] != float64(4) {
		t.Fatalf("GET after {} expected default max_daily_runs=4, got %v", emptyObjGet["settings"])
	}

	// 写回 max_daily_runs=0 再验证字段级 null / 脏类型 422 与未知字段 / 废弃字段 400
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": false, "interval_minutes": 60, "cooldown_minutes": 120,
		"max_daily_runs": 0, "auto_draft": true,
	}, 200)

	assert422 := func(label string, payload map[string]any) {
		t.Helper()
		res := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", payload, 422)
		errObj, ok := res["error"].(map[string]any)
		if !ok || errObj["code"] != "invalid_ai_optimization_settings" {
			t.Fatalf("%s: expected 422 invalid_ai_optimization_settings, got %v", label, res)
		}
		assertStillZero(label)
	}

	// 全部 5 个终态字段显式 null 及脏类型均返 422 且不覆写已有 0 值
	for _, field := range []string{"enabled", "interval_minutes", "cooldown_minutes", "max_daily_runs", "auto_draft"} {
		assert422("null_"+field, map[string]any{field: nil})
	}
	dirtyCases := map[string]any{
		"enabled":          "true",
		"interval_minutes": "60",
		"cooldown_minutes": 120.5,
		"max_daily_runs":   "4",
		"auto_draft":       map[string]any{},
	}
	for field, val := range dirtyCases {
		assert422("type_"+field, map[string]any{field: val})
	}

	// 未知字段及已删除的旧 standby / shadow 过渡字段均返 400 invalid_request 且不覆写 0 值
	for _, badField := range []string{"unknown_field", "probe_standby", "max_standby_probes", "probe_shadow", "max_shadow_probes"} {
		unknownRes := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{badField: 1}, 400)
		if errObj, ok := unknownRes["error"].(map[string]any); !ok || errObj["code"] != "invalid_request" {
			t.Fatalf("expected 400 invalid_request for %s, got %v", badField, unknownRes)
		}
		assertStillZero(badField)
	}

	// 缺字段仅在缺失时套默认值 4
	omittedRes := mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{"enabled": true}, 200)
	if omittedRes["settings"].(map[string]any)["max_daily_runs"] != float64(4) {
		t.Fatalf("expected omitted max_daily_runs to default to 4, got %v", omittedRes["settings"])
	}
}

type testHookLocker struct {
	store.Locker
	do func(ctx context.Context, name string, fn func(context.Context) error) error
}

func (l *testHookLocker) Do(ctx context.Context, name string, fn func(context.Context) error) error {
	if l.do != nil {
		return l.do(ctx, name, fn)
	}
	return l.Locker.Do(ctx, name, fn)
}

type testHookKV struct {
	store.KV
	setNX func(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	set   func(ctx context.Context, key, value string, ttl time.Duration) error
}

func (k *testHookKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	if k.setNX != nil {
		return k.setNX(ctx, key, value, ttl)
	}
	return k.KV.SetNX(ctx, key, value, ttl)
}

func (k *testHookKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if k.set != nil {
		return k.set(ctx, key, value, ttl)
	}
	return k.KV.Set(ctx, key, value, ttl)
}

func TestAIDSHDispatchStatusPreCancelKVFailureVsPostCancel(t *testing.T) {
	parallelTest(t)
	layaSrv := opsLaya(t, "suspicious")

	setupEnv := func(t *testing.T) (*Server, *testClient) {
		t.Helper()
		srv, srvAdmin := newInstalledServer(t)
		ctx := t.Context()
		saveVerifiedLayaFixture(t, srv, srvAdmin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		if err := srv.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
			t.Fatal(err)
		}
		mustJSON(t, srvAdmin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
			"currency": "CNY", "daily_auto_runs_limit": 1, "auto_run_cooldown_seconds": 300, "usage_retention_days": 90,
		}, 200)
		mustJSON(t, srvAdmin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
			"enabled": true, "interval_minutes": 60, "cooldown_minutes": 120,
			"max_daily_runs": 1, "auto_draft": true,
		}, 200)
		return srv, srvAdmin
	}

	seedObs := func(t *testing.T, srv *Server, nodeNum int, token, text string) (int, observationRecord, string) {
		t.Helper()
		ctx := t.Context()
		cKey := aiOptimizationNodeCooldownPrefix + itoa(nodeNum)
		if err := srv.Store.KV.Set(ctx, cKey, token, time.Hour); err != nil {
			t.Fatal(err)
		}
		profile, err := srv.aiProfile(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rec := observationRecord{
			ID:             randomHex(32),
			Point:          "edge.bucket",
			Resource:       "node:" + itoa(nodeNum),
			Origin:         "center.RunAIOptimization",
			TraceID:        randomHex(16),
			CreatedAt:      time.Now().UTC(),
			FinishedAt:     time.Now().UTC(),
			ProfileVersion: profile.Revision,
			Config:         profile.Effective.Observations["edge.bucket"],
			Timezone:       *profile.Effective.Timezone,
			Day:            time.Now().UTC().Format(time.DateOnly),
			CooldownKey:    cKey,
			CooldownToken:  token,
			DSHStatus:      "queued",
		}
		rec.ExternalData.Text = text
		row, err := srv.Store.Ent.Resource.Create().SetKind(observationKind).SetKey(rec.ID).SetData(mustToMap(t, rec)).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return row.ID, rec, cKey
	}

	assertQuota := func(t *testing.T, srv *Server, srvAdmin *testClient, wantRuns int64, wantAutoCool bool, label string) {
		t.Helper()
		u := mustJSON(t, srvAdmin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
		if u["today_auto_runs"] != float64(wantRuns) || u["today_edge_opt_auto_runs"] != float64(wantRuns) {
			t.Fatalf("%s: expected today_auto_runs/edge_opt=%d, got %v", label, wantRuns, u)
		}
		_, active, err := srv.Store.KV.Get(t.Context(), aiAutoCooldownKey)
		if err != nil || active != wantAutoCool {
			t.Fatalf("%s: expected aiAutoCooldownKey active=%v, got %v (err=%v)", label, wantAutoCool, active, err)
		}
	}

	// 1. 发布前在容量锁阶段 context.Canceled：dispatched=false、配额回滚为 0、释放节点冷却
	t.Run("pre_dispatch_capacity_canceled", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			t.Fatal("jobRunner must not run on pre-dispatch cancel")
			return dsh.JobResult{}, nil
		}
		origLock := srv.Store.Lock
		var activeCancel context.CancelFunc
		srv.Store.Lock = &testHookLocker{
			Locker: origLock,
			do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
				if name == "dsh-analysis-capacity" && activeCancel != nil {
					activeCancel()
				}
				return origLock.Do(lockCtx, name, fn)
			},
		}

		runCtx1, cancel1 := context.WithCancel(t.Context())
		activeCancel = cancel1
		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(runCtx1, automaticDraftKey{}, true), "pre-cancel", "edge-optimize")
		if dispatched || !errors.Is(err, context.Canceled) {
			t.Fatalf("direct pre-cancel: dispatched=%v err=%v, want false / context.Canceled", dispatched, err)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_pre_cancel")

		runCtx2, cancel2 := context.WithCancel(t.Context())
		activeCancel = cancel2
		id, rec, cKey := seedObs(t, srv, 301, "tok-pre-cancel", "edge latency improved")
		_ = srv.analyzeObservation(runCtx2, id, &rec)
		if rec.DSHStatus != "cancelled" || rec.DSHCode != "analysis_cancelled" {
			t.Fatalf("obs pre-cancel: status=%q code=%q, want cancelled/analysis_cancelled", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "obs_pre_cancel")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected node cooldown released on pre-dispatch cancel")
		}
	})

	// 2. 发布前容量 KV SetNX 失败：dispatched=false、保留原错误、配额回滚为 0、释放节点冷却
	t.Run("pre_dispatch_capacity_kv_error", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			t.Fatal("jobRunner must not run when capacity KV fails")
			return dsh.JobResult{}, nil
		}
		errCapKV := errors.New("capacity kv outage")
		origKV := srv.Store.KV
		srv.Store.KV = &testHookKV{
			KV: origKV,
			setNX: func(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
				if key == "dsh-analysis-capacity" {
					return false, errCapKV
				}
				return origKV.SetNX(ctx, key, value, ttl)
			},
		}

		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(t.Context(), automaticDraftKey{}, true), "cap-kv", "edge-optimize")
		if dispatched || !errors.Is(err, errCapKV) {
			t.Fatalf("direct capacity kv fail: dispatched=%v err=%v, want false / errCapKV", dispatched, err)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_cap_kv_fail")

		id, rec, cKey := seedObs(t, srv, 302, "tok-cap-kv", "edge latency improved")
		_ = srv.analyzeObservation(t.Context(), id, &rec)
		if rec.DSHStatus != "failed" || rec.DSHCode != "analysis_unavailable" {
			t.Fatalf("obs capacity kv fail: status=%q code=%q, want failed/analysis_unavailable", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "obs_cap_kv_fail")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected node cooldown released on capacity KV failure")
		}
	})

	// 3. 发布前 security-run KV Set 失败：dispatched=false、保留原错误（不再包 errDSHJobNotDispatched）、配额回滚为 0、释放节点冷却
	t.Run("pre_dispatch_security_run_kv_error", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			t.Fatal("jobRunner must not run when security-run KV fails")
			return dsh.JobResult{}, nil
		}
		errSecKV := errors.New("security-run kv outage")
		origKV := srv.Store.KV
		srv.Store.KV = &testHookKV{
			KV: origKV,
			set: func(ctx context.Context, key, value string, ttl time.Duration) error {
				if strings.HasPrefix(key, "security-run:") {
					return errSecKV
				}
				return origKV.Set(ctx, key, value, ttl)
			},
		}

		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(t.Context(), automaticDraftKey{}, true), "sec-kv", "edge-optimize")
		if dispatched || !errors.Is(err, errSecKV) || errors.Is(err, errDSHJobNotDispatched) {
			t.Fatalf("direct security-run kv fail: dispatched=%v err=%v, want false / errSecKV without errDSHJobNotDispatched", dispatched, err)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_sec_kv_fail")

		id, rec, cKey := seedObs(t, srv, 303, "tok-sec-kv", "edge latency improved")
		_ = srv.analyzeObservation(t.Context(), id, &rec)
		if rec.DSHStatus != "failed" || rec.DSHCode != "analysis_unavailable" {
			t.Fatalf("obs security-run kv fail: status=%q code=%q, want failed/analysis_unavailable", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "obs_sec_kv_fail")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected node cooldown released on security-run KV failure")
		}
	})

	// 4. 发布前 observation-evidence KV Set 失败：dispatched=false、配额为 0、释放节点冷却
	t.Run("pre_dispatch_observation_evidence_kv_error", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			t.Fatal("jobRunner must not run when observation-evidence KV fails")
			return dsh.JobResult{}, nil
		}
		errEvKV := errors.New("observation-evidence kv outage")
		origKV := srv.Store.KV
		srv.Store.KV = &testHookKV{
			KV: origKV,
			set: func(ctx context.Context, key, value string, ttl time.Duration) error {
				if strings.HasPrefix(key, "observation-evidence:") {
					return errEvKV
				}
				return origKV.Set(ctx, key, value, ttl)
			},
		}

		largeEvidence := map[string]any{"blob": strings.Repeat("x", 9000)}
		_, dispatched, err := srv.runEvidenceAnalysisWithProfileDispatch(context.WithValue(t.Context(), automaticDraftKey{}, true), randomHex(32), "edge-optimize", "分析观察证据", largeEvidence)
		if dispatched || !errors.Is(err, errEvKV) {
			t.Fatalf("direct observation-evidence kv fail: dispatched=%v err=%v, want false / errEvKV", dispatched, err)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_ev_kv_fail")

		id, rec, cKey := seedObs(t, srv, 304, "tok-ev-kv", strings.Repeat("x", 9000))
		_ = srv.analyzeObservation(t.Context(), id, &rec)
		if rec.DSHStatus != "failed" || rec.DSHCode != "analysis_unavailable" {
			t.Fatalf("obs observation-evidence kv fail: status=%q code=%q, want failed/analysis_unavailable", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "obs_ev_kv_fail")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected node cooldown released on observation-evidence KV failure")
		}
	})

	// 5. 发布前 security-run KV 成功 Set 后立刻取消上下文：精准命中 dsh.go:548 ctx.Err() 守卫，jobRunner 零调用、dispatched=false、双配额回滚为 0、节点与全局冷却释放、观察状态为 cancelled/analysis_cancelled
	t.Run("pre_dispatch_security_run_post_set_cancel_guard", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		var runnerCalls atomic.Int32
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			runnerCalls.Add(1)
			t.Error("jobRunner must not run when ctx is canceled after security-run KV Set")
			return dsh.JobResult{}, nil
		}

		var activeCancel context.CancelFunc
		var secSetCount atomic.Int32
		var lastSecKey atomic.Value
		origKV := srv.Store.KV
		srv.Store.KV = &testHookKV{
			KV: origKV,
			set: func(kvCtx context.Context, key, value string, ttl time.Duration) error {
				err := origKV.Set(kvCtx, key, value, ttl)
				if err == nil && strings.HasPrefix(key, "security-run:") {
					lastSecKey.Store(key)
					secSetCount.Add(1)
					if activeCancel != nil {
						activeCancel()
					}
				}
				return err
			},
		}

		runCtx1, cancel1 := context.WithCancel(t.Context())
		defer cancel1()
		activeCancel = cancel1
		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(runCtx1, automaticDraftKey{}, true), "sec-post-set-cancel", "edge-optimize")
		if dispatched || !errors.Is(err, context.Canceled) {
			t.Fatalf("direct security-run post-set cancel: dispatched=%v err=%v, want false / context.Canceled", dispatched, err)
		}
		if secSetCount.Load() != 1 || runnerCalls.Load() != 0 {
			t.Fatalf("direct security-run post-set cancel: secSet=%d runner=%d, want 1/0", secSetCount.Load(), runnerCalls.Load())
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_sec_post_set_cancel")
		if k, _ := lastSecKey.Load().(string); k == "" {
			t.Fatal("expected security-run key recorded")
		} else if _, ok, _ := srv.Store.KV.Get(t.Context(), k); ok {
			t.Fatalf("expected %s cleaned up on ctx.Err() guard", k)
		}
		if _, ok, _ := srv.Store.KV.Get(t.Context(), "dsh-analysis-capacity"); ok {
			t.Fatal("expected dsh-analysis-capacity cleaned up on ctx.Err() guard")
		}

		runCtx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		activeCancel = cancel2
		id, rec, cKey := seedObs(t, srv, 306, "tok-sec-post-set-cancel", "edge latency improved")
		_ = srv.analyzeObservation(runCtx2, id, &rec)
		if secSetCount.Load() != 2 || runnerCalls.Load() != 0 {
			t.Fatalf("obs security-run post-set cancel: secSet=%d runner=%d, want 2/0", secSetCount.Load(), runnerCalls.Load())
		}
		if rec.DSHStatus != "cancelled" || rec.DSHCode != "analysis_cancelled" {
			t.Fatalf("obs security-run post-set cancel: status=%q code=%q, want cancelled/analysis_cancelled", rec.DSHStatus, rec.DSHCode)
		}
		row, getErr := srv.Store.Ent.Resource.Get(t.Context(), id)
		if getErr != nil {
			t.Fatal(getErr)
		}
		var persisted observationRecord
		if decErr := decodeStrict(row.Data, &persisted); decErr != nil {
			t.Fatal(decErr)
		}
		if persisted.DSHStatus != "cancelled" || persisted.DSHCode != "analysis_cancelled" {
			t.Fatalf("persisted obs post-set cancel: status=%q code=%q, want cancelled/analysis_cancelled", persisted.DSHStatus, persisted.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "obs_sec_post_set_cancel")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected node cooldown %s released on ctx.Err() guard", cKey)
		}
		if k, _ := lastSecKey.Load().(string); k != "" {
			if _, ok, _ := srv.Store.KV.Get(t.Context(), k); ok {
				t.Fatalf("expected %s cleaned up on obs ctx.Err() guard", k)
			}
		}
		if _, ok, _ := srv.Store.KV.Get(t.Context(), "dsh-analysis-capacity"); ok {
			t.Fatal("expected dsh-analysis-capacity cleaned up on obs ctx.Err() guard")
		}
	})

	// 6. 对照：控制文件成功写出后等待期间 context.Canceled -> dispatched=true、配额保留为 1、保留节点冷却
	t.Run("post_dispatch_wait_canceled_retains_quota_and_cooldown", func(t *testing.T) {
		srv1, admin1 := setupEnv(t)
		srv1.dsh.mu.Lock()
		srv1.dsh.verified = true
		srv1.dsh.mu.Unlock()
		ctx1, cancel1 := context.WithCancel(t.Context())
		found1, stopWatch1 := watchForDispatchedJobFile(t, srv1, cancel1)
		defer stopWatch1()
		_, dispatched, err := srv1.runDSHProfileDispatch(context.WithValue(ctx1, automaticDraftKey{}, true), "post-cancel", "edge-optimize")
		if !waitForDispatchedJob(t, found1, "direct_post_cancel") {
			t.Fatal("did not observe dispatched job file before cancel")
		}
		if !dispatched || !errors.Is(err, context.Canceled) {
			t.Fatalf("direct post-cancel: dispatched=%v err=%v, want true / context.Canceled", dispatched, err)
		}
		assertQuota(t, srv1, admin1, 1, true, "direct_post_cancel")

		srv2, admin2 := setupEnv(t)
		srv2.dsh.mu.Lock()
		srv2.dsh.verified = true
		srv2.dsh.mu.Unlock()
		tok := "tok-post-cancel"
		id, rec, cKey := seedObs(t, srv2, 305, tok, "edge latency improved")
		ctx2, cancel2 := context.WithCancel(t.Context())
		found2, stopWatch2 := watchForDispatchedJobFile(t, srv2, cancel2)
		defer stopWatch2()
		_ = srv2.analyzeObservation(ctx2, id, &rec)
		if !waitForDispatchedJob(t, found2, "obs_post_cancel") {
			t.Fatal("did not observe dispatched job file before cancel in analyzeObservation")
		}
		if rec.DSHStatus != "cancelled" || rec.DSHCode != "analysis_cancelled" {
			t.Fatalf("obs post-cancel: status=%q code=%q, want cancelled/analysis_cancelled", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv2, admin2, 1, true, "obs_post_cancel")
		if gotTok, ok, _ := srv2.Store.KV.Get(t.Context(), cKey); !ok || gotTok != tok {
			t.Fatalf("expected node cooldown retained (%q) on post-dispatch cancel, got ok=%v val=%q", tok, ok, gotTok)
		}
	})
}

func TestAIOptimizationTickFixedBaselineExternalLedgerIncrement(t *testing.T) {
	parallelTest(t)
	s, admin, n1, pool := edgeDraftFixture(t)
	ctx := t.Context()
	created2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": n1.GateID, "preset": "vless-reality", "skip_probe": true,
	}, 200)
	n2 := s.Store.Ent.Node.GetX(ctx, int(created2["id"].(float64)))
	n2 = n2.Update().SetPort(2054).SetNetwork("grpc").SetSecurity("tls").SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir"}).SaveX(ctx)

	cands2, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands2) != 2 {
		t.Fatal(cands2, err)
	}
	cands2[1] = cands2[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx)
	seedDegradedEdgeBucketScore(t, s, n1.ID, cands2[0].Code, "as4134", 4, 0.25, 0.50)
	seedDegradedEdgeBucketScore(t, s, n2.ID, cands2[0].Code, "as4134", 4, 0.25, 0.50)
	g := s.Store.Ent.Gate.GetX(ctx, n1.GateID)
	s.Store.Ent.Gate.UpdateOneID(g.ID).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).SetCenterURL("http://127.0.0.1:22341").
		SetListeningPorts([]map[string]any{
			{"port": n1.Port, "proto": nodeProtos(n1.Protocol)[0]},
			{"port": n2.Port, "proto": nodeProtos(n2.Protocol)[0]},
		}).ExecX(ctx)
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	model := opsLaya(t, "suspicious")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY", "daily_budget_minor": 500, "daily_auto_runs_limit": 2, "auto_run_cooldown_seconds": 0, "usage_retention_days": 90,
	}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60,
		"max_daily_runs": 2, "auto_draft": true,
	}, 200)

	// 首项入队且释放 observation-enqueue 锁后，外部立即预占 1 次配额使账本外部增 1；
	// 因 RunAIOptimization 本轮使用固定基线 (0+1 < 2)，第 2 候选节点仍能入队。
	origLock := s.Store.Lock
	var externalIncr atomic.Int32
	s.Store.Lock = &testHookLocker{
		Locker: origLock,
		do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
			err := origLock.Do(lockCtx, name, fn)
			if err == nil && name == "observation-enqueue" && externalIncr.Add(1) == 1 {
				if _, _, rErr := s.checkAndReserveAIRun(lockCtx, true, "edge-optimize"); rErr != nil {
					t.Errorf("external checkAndReserveAIRun failed: %v", rErr)
				}
			}
			return err
		},
	}
	defer func() { s.Store.Lock = origLock }()

	now := time.Now().UTC()
	if err := s.RunAIOptimization(ctx, now); err != nil {
		t.Fatalf("RunAIOptimization failed: %v", err)
	}
	if externalIncr.Load() < 1 {
		t.Fatalf("expected external ledger increment hook triggered, got %d", externalIncr.Load())
	}
	pending, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil || len(pending) != 2 {
		t.Fatalf("expected both candidate nodes enqueued despite mid-tick external increment, got %d (%v)", len(pending), err)
	}
	for _, id := range []int{n1.ID, n2.ID} {
		if _, ok, _ := s.Store.KV.Get(ctx, aiOptimizationNodeCooldownPrefix+itoa(id)); !ok {
			t.Fatalf("expected cooldown set for node %d", id)
		}
	}
	usageView := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
	if usageView["today_auto_runs"] != float64(1) || usageView["today_edge_opt_auto_runs"] != float64(1) {
		t.Fatalf("expected ledger counters at 1/1 from external increment, got %v", usageView)
	}
	// 硬上限仍由执行闸门守住：再预占 1 次到达 2/2 后，下一次必须被拒绝
	if _, _, err := s.checkAndReserveAIRun(ctx, true, "edge-optimize"); err != nil {
		t.Fatalf("2nd reserve within limit=2 failed: %v", err)
	}
	if _, _, err := s.checkAndReserveAIRun(ctx, true, "edge-optimize"); !errors.Is(err, errAIBudgetExceeded) {
		t.Fatalf("3rd reserve exceeding limit=2 expected errAIBudgetExceeded, got %v", err)
	}
}

func TestAIOptimizationStrategyLayerKAnonymityPrivacyAndNoDirectTransition(t *testing.T) {
	parallelTest(t)
	// 1. AST 静态不变量断言：ai_optimization.go 严禁直调 transitionCandidateStateTx / probeEdgeCandidate，严禁导入或引用 edgebucketuser。
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "ai_optimization.go", nil, 0)
	if err != nil {
		t.Fatalf("parse ai_optimization.go: %v", err)
	}
	for _, imp := range astFile.Imports {
		if strings.Contains(imp.Path.Value, "edgebucketuser") {
			t.Fatalf("ai_optimization.go must NOT import edgebucketuser: %s", imp.Path.Value)
		}
	}
	ast.Inspect(astFile, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.Ident:
			if x.Name == "transitionCandidateStateTx" || x.Name == "probeEdgeCandidate" || x.Name == "edgebucketuser" {
				t.Fatalf("ai_optimization.go must NOT reference %s", x.Name)
			}
		}
		return true
	})

	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands) != 2 {
		t.Fatal(cands, err)
	}
	secretIP := "104.16.88.99"
	cands[0] = cands[0].Update().SetAddr(secretIP).SaveX(ctx)
	cands[1] = cands[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx)
	beforeRev := pool.Revision

	// 写入 EdgeBucketUser 明细行，确保即使表中有真实用户 ID，策略层也绝不会读取或写入模型。
	hour := time.Now().UTC().Truncate(time.Hour)
	for _, uid := range []int{99010001, 99020002, 99030003, 99040004} {
		s.Store.Ent.EdgeBucketUser.Create().
			SetNodeID(n.ID).
			SetCandidateCode(cands[0].Code).
			SetBucketID("as4809").
			SetHourAt(hour).
			SetUserID(uid).
			SetOffered(true).
			SetHit(true).
			OnConflictColumns(
				edgebucketuser.FieldNodeID,
				edgebucketuser.FieldCandidateCode,
				edgebucketuser.FieldBucketID,
				edgebucketuser.FieldHourAt,
				edgebucketuser.FieldUserID,
			).
			UpdateNewValues().
			ExecX(ctx)
	}

	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	s.Store.Ent.Gate.UpdateOneID(g.ID).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).SetCenterURL("http://127.0.0.1:22341").
		SetListeningPorts([]map[string]any{{"port": n.Port, "proto": nodeProtos(n.Protocol)[0]}}).ExecX(ctx)
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	layaSrv := opsLaya(t, "suspicious")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
		"currency": "CNY", "daily_budget_minor": 500, "daily_auto_runs_limit": 10, "usage_retention_days": 90,
	}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
		"enabled": true, "interval_minutes": 30, "cooldown_minutes": 60, "max_daily_runs": 4, "auto_draft": true,
	}, 200)

	// 2. k-匿名门槛拦截：DistinctUsers=2 (< MinDistinctUsers=3) 不计入活跃桶、不计劣化桶、RunAIOptimization 零入队。
	seedDegradedEdgeBucketScore(t, s, n.ID, cands[0].Code, "as4809", 2, 0.15, 0.70)
	viewLowK := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	readinessLowK := viewLowK["readiness"].(map[string]any)
	if readinessLowK["active_buckets_count"] != float64(0) || readinessLowK["degraded_buckets_count"] != float64(0) {
		t.Fatalf("k<min bucket leaked into readiness: %v", readinessLowK)
	}
	now := time.Now().UTC()
	if err := s.RunAIOptimization(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt, _ := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).Count(ctx); cnt != 0 {
		t.Fatalf("k<min bucket unexpectedly enqueued observation: count=%d", cnt)
	}

	// 3. 满足 k-匿名门限（DistinctUsers=4）：计入活跃与劣化桶并入队 edge.bucket 观察；零原始 IP / 零用户 ID；零状态直调。
	seedDegradedEdgeBucketScore(t, s, n.ID, cands[0].Code, "as4809", 4, 0.15, 0.70)
	viewOK := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	readinessOK := viewOK["readiness"].(map[string]any)
	if readinessOK["active_buckets_count"] != float64(1) || readinessOK["degraded_buckets_count"] != float64(1) {
		t.Fatalf("k>=min bucket missing from readiness: %v", readinessOK)
	}
	_ = s.Store.KV.Del(ctx, aiOptimizationTickKVKey)
	if err := s.RunAIOptimization(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	afterPool := s.Store.Ent.EdgePool.GetX(ctx, pool.ID)
	afterCands, _ := s.nodeEdgeCandidates(ctx, pool.ID)
	if afterPool.Revision != beforeRev || afterCands[0].State != edgecandidate.StateActive || afterCands[1].State != edgecandidate.StateShadow {
		t.Fatalf("RunAIOptimization must NEVER mutate candidate state or pool revision: rev %d->%d cands=%+v", beforeRev, afterPool.Revision, afterCands)
	}

	pending, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).All(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 enqueued edge.bucket observation, got %d (%v)", len(pending), err)
	}
	sanitizedObs := make(map[string]any, len(pending[0].Data))
	for k, v := range pending[0].Data {
		if k == "trace_id" {
			continue
		}
		sanitizedObs[k] = v
	}
	obsJSON := jsonText(sanitizedObs)
	for _, forbidden := range []string{secretIP, "99010001", "99020002", "99030003", "99040004"} {
		if strings.Contains(obsJSON, forbidden) {
			t.Fatalf("privacy leak: %q appeared in observation payload: %s", forbidden, obsJSON)
		}
	}

	// 4. 端到端 processObservation 派发：仅允许 3 个候选池策略动作，所提草稿强制为 laya_remediation 且仅 passed（永不自动执行）。
	mcp := s.mcpHandler(&mcpServer{})
	var submittedID string
	s.dsh.jobRunner = func(_ context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		for _, forbidden := range []string{secretIP, "99010001", "99020002", "99030003", "99040004"} {
			if strings.Contains(req.Task, forbidden) {
				return dsh.JobResult{}, fmt.Errorf("privacy leak %q in task prompt", forbidden)
			}
		}
		actions, failed := toolText(t, mcp, req.ToolToken, "list_actions", map[string]any{})
		if failed ||
			!strings.Contains(actions, "edge.pool.adopt_candidate") ||
			!strings.Contains(actions, "edge.pool.update_policy") ||
			!strings.Contains(actions, "edge.pool.retire_candidate") ||
			strings.Contains(actions, `"edge.enable"`) ||
			strings.Contains(actions, "ai.profile.update") ||
			strings.Contains(actions, "node.update") {
			return dsh.JobResult{}, fmt.Errorf("laya_remediation action whitelist mismatch: %s", actions)
		}
		text, failed := toolText(t, mcp, req.ToolToken, "draft_edge_change", map[string]any{
			"explain":      "桶级评分持续劣化，放宽 top_k 策略",
			"action":       "edge.pool.update_policy",
			"node_id":      n.ID,
			"edge_pool_id": pool.ID,
			"top_k":        4,
			"dry_run":      false,
		})
		if failed {
			return dsh.JobResult{}, fmt.Errorf("draft_edge_change failed: %s", text)
		}
		var out struct {
			DraftID string `json:"draft_id"`
		}
		if json.Unmarshal([]byte(text), &out) != nil || out.DraftID == "" {
			return dsh.JobResult{}, fmt.Errorf("missing draft_id in %s", text)
		}
		submittedID = out.DraftID
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "已提交候选池策略草稿"}}, nil
	}
	if err := s.processObservation(ctx); err != nil {
		t.Fatalf("processObservation failed: %v", err)
	}
	if submittedID == "" {
		t.Fatal("expected draft submitted during edge.bucket observation dispatch")
	}
	draft, err := s.loadDraft(ctx, submittedID)
	if err != nil || draft.Origin != DraftOriginLayaRemediation || draft.Status != "passed" {
		t.Fatalf("laya_remediation draft must require admin confirmation (status=passed): %+v err=%v", draft, err)
	}
	poolAfterDispatch := s.Store.Ent.EdgePool.GetX(ctx, pool.ID)
	if poolAfterDispatch.Revision != beforeRev || poolAfterDispatch.TopK == 4 {
		t.Fatalf("laya_remediation must NEVER auto-apply before admin confirm: %+v", poolAfterDispatch)
	}
}

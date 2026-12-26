package center

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/dsh"
)

func TestAIOptimizationReadyWithoutLayaAndSecurityRedLine(t *testing.T) {
	parallelTest(t)
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()

	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{"currency": "CNY", "daily_budget_minor": 500}, 200)

	// 1. Laya 未启用时，Ready 仍应为 true，且 laya_enabled 如实返回 false
	view := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	r := view["readiness"].(map[string]any)
	if r["ready"] != true || r["laya_enabled"] != false || r["dsh_enabled"] != true ||
		r["auto_analyze"] != true || r["edge_observation_enabled"] != true || r["cost_limit_configured"] != true {
		t.Fatalf("expected ready=true with laya_enabled=false, got %v", r)
	}

	// 2. 在 automaticDraftKey 上下文中，Laya 关闭时 laya_remediation 仍可起草（仅要求管理员确认），
	//    但 security_event 和 ops_analysis 仍被严格拦截。
	autoCtx := context.WithValue(ctx, automaticDraftKey{}, true)
	layaDraft, err := s.submitActionDraft(autoCtx, DraftOriginLayaRemediation, "Laya 未启用时调整入口池策略", []DraftStep{
		{Action: "edge.pool.update_policy", Args: map[string]any{"node_id": float64(n.ID), "edge_pool_id": float64(pool.ID), "top_k": float64(4)}},
	})
	if err != nil || layaDraft.Status != "passed" {
		t.Fatalf("laya_remediation draft should succeed without Laya when DSH AutoAnalyze is on: draft=%+v err=%v", layaDraft, err)
	}
	if _, err := s.submitActionDraft(autoCtx, DraftOriginOpsAnalysis, "Laya 关闭时禁止自动运维分析草稿", []DraftStep{
		{Action: "edge.pool.update_policy", Args: map[string]any{"node_id": float64(n.ID), "edge_pool_id": float64(pool.ID), "top_k": float64(4)}},
	}); err == nil {
		t.Fatal("ops_analysis draft must stay blocked under automaticDraftKey when Laya is disabled")
	}

	ev := &SecurityEvent{ID: 901, Kind: "auth_burst", Failures: 12, SourceIP: "198.51.100.77", Status: "analyzing", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if _, err := s.submitActionDraft(autoCtx, DraftOriginSecurityEvent, "Laya 关闭时禁止安全事件自动处置", []DraftStep{
		{Action: "defense.block", Args: map[string]any{"event_id": float64(ev.ID), "minutes": float64(15)}},
	}); err == nil {
		t.Fatal("security_event draft must stay blocked under automaticDraftKey when Laya is disabled")
	}
	// 非自动上下文提交的 security_event 草稿，在确认执行前仍须因 Laya 不可用被拦下
	secDraft, err := s.submitActionDraft(ctx, DraftOriginSecurityEvent, "人工提交安全事件草稿", []DraftStep{
		{Action: "defense.block", Args: map[string]any{"event_id": float64(ev.ID), "minutes": float64(15)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+secDraft.ID+"/apply", map[string]any{}, 409)
	if _, exists, _ := s.Store.KV.Get(ctx, blockPrefix+digest(ev.SourceIP)); exists {
		t.Fatal("security_event executed without Laya")
	}

	// 3. 管理员确认 laya_remediation 草稿：执行前跳过 Laya 复判，执行后复测通过并记录说明
	out := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+layaDraft.ID+"/apply", map[string]any{}, 200)
	if out["ops_status"] != "applied" {
		t.Fatalf("expected ops_status=applied, got %v", out)
	}
	if got := s.Store.Ent.EdgePool.GetX(ctx, pool.ID); got.TopK != 4 {
		t.Fatalf("expected pool TopK updated to 4, got %d", got.TopK)
	}
	applyAudit := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).OnlyX(ctx)
	if applyAudit.Detail["rejudge_note"] != "Laya 未启用，由管理员确认并执行后复测" {
		t.Fatalf("expected rejudge_note in ai.apply audit, got %v", applyAudit.Detail)
	}

	// 4. Laya 未启用时，center.RunAIOptimization 入队的 edge.bucket 观察可直接派发 dsh.jobRunner
	var dispatched atomic.Int32
	s.dsh.jobRunner = func(context.Context, dsh.JobRequest) (dsh.JobResult, error) {
		dispatched.Add(1)
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
	}
	obsID, err := s.enqueueObservation(ctx, observationInput{
		Point:    "edge.bucket",
		Resource: "node:" + itoa(n.ID),
		Identity: "ai-opt-without-laya",
		Text:     `{"trigger":"ai_optimization","strategy_only":true}`,
		Origin:   "center.RunAIOptimization",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.processObservation(ctx); err != nil {
		t.Fatal(err)
	}
	if dispatched.Load() != 1 {
		t.Fatalf("expected RunAIOptimization edge.bucket to dispatch dsh without Laya, got %d", dispatched.Load())
	}
	if rec := readObservation(t, s, obsID); rec.DSHStatus != "succeeded" {
		t.Fatalf("expected observation DSHStatus=succeeded, got %+v", rec)
	}

	// 5. 任一其余必需前置条件缺失时，Ready 仍必须为 false
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: false}); err != nil {
		t.Fatal(err)
	}
	view2 := mustJSON(t, admin, "GET", "/api/v1/admin/ai/optimization", nil, 200)
	if r2 := view2["readiness"].(map[string]any); r2["ready"] != false {
		t.Fatalf("expected ready=false when auto_analyze=false, got %v", r2)
	}
}

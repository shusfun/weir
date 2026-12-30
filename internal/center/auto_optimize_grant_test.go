package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/dsh"
)

// TestAutoOptimizeGrantOpsAutoReproMisjudgment 复现 ops_auto 非 ai.route 触发被误判为 security_event 的问题：
// 修复前 runDSHJob 传入空 profile、铸造 security-run grant，MCP 将其解析为 security_event；
// 修复后应传入 automatic-optimize profile、只铸造 optimize-run grant，MCP 解析为 auto_optimize。
func TestAutoOptimizeGrantOpsAutoReproMisjudgment(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	judgeSrv := opsJudge(t, "suspicious")
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": judgeSrv.URL, "model": "observer"})
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	g := pairFakeGate(t, admin)

	var (
		gotProfile string
		gotToken   string
		hasSecKV   bool
		hasOptKV   bool
	)
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		gotProfile = req.Profile
		gotToken = req.ToolToken
		if _, ok, _ := s.Store.KV.Get(ctx, "security-run:"+digest(req.ToolToken)); ok {
			hasSecKV = true
		}
		if _, ok, _ := s.Store.KV.Get(ctx, "optimize-run:"+digest(req.ToolToken)); ok {
			hasOptKV = true
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "done"}}, nil
	}

	s.triggerOps(t.Context(), int(g.id), "host.health", "系统 DNS 被污染")
	waitOpsRecord(t, admin, func(r map[string]any) bool {
		return r["status"] != "judging" && r["status"] != "drafting"
	})

	if gotProfile != "automatic-optimize" {
		t.Errorf("dsh profile = %q, want %q", gotProfile, "automatic-optimize")
	}
	if hasSecKV {
		t.Errorf("KV unexpectedly contains security-run grant for token")
	}
	if !hasOptKV {
		t.Errorf("KV missing optimize-run grant for token")
	}
	if gotToken == "" {
		t.Fatal("dsh tool token is empty")
	}
}

func TestAutoOptimizeGrantOriginsAndSingleUse(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	judgeSrv := opsJudge(t, "suspicious")
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": judgeSrv.URL, "model": "observer"})
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	g := pairFakeGate(t, admin)
	m := &mcpServer{}
	h := s.mcpHandler(m)

	// 1. ai.route 触发仍走 observation / ops_analysis，不走 optimize-run。
	var aiRouteProfile string
	var aiRouteOptKV bool
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		aiRouteProfile = req.Profile
		if _, ok, _ := s.Store.KV.Get(ctx, "optimize-run:"+digest(req.ToolToken)); ok {
			aiRouteOptKV = true
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
	}
	s.triggerOps(ctx, int(g.id), "ai.route.check", "AI 线路检查")
	waitOpsRecord(t, admin, func(r map[string]any) bool {
		return r["origin"] == "ai.route.check" && r["status"] != "judging" && r["status"] != "drafting"
	})
	if aiRouteProfile != "automatic-observe" || aiRouteOptKV {
		t.Fatalf("ai.route profile=%q optKV=%v, want automatic-observe/false", aiRouteProfile, aiRouteOptKV)
	}

	// 2. 非 ai.route 触发的 optimize-run token 经 MCP 解析为 auto_optimize。
	var resolvedOrigin DraftOrigin
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		og, ok := s.optimizeRunForToken(ctx, req.ToolToken)
		if !ok || og.GateID != int(g.id) {
			t.Errorf("optimizeRunForToken ok=%v grant=%+v want gate=%d", ok, og, g.id)
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1/mcp", nil)
		r = r.WithContext(context.WithValue(r.Context(), optimizeRunKey{}, og))
		var rOK bool
		resolvedOrigin, rOK = s.resolveMCPOrigin(r, m)
		if !rOK {
			t.Error("resolveMCPOrigin returned false for valid optimize grant")
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
	}
	s.triggerOps(ctx, int(g.id), "kernel.crash", "xray 崩溃")
	waitOpsRecord(t, admin, func(r map[string]any) bool {
		return r["origin"] == "kernel.crash" && r["status"] != "judging" && r["status"] != "drafting"
	})
	if resolvedOrigin != DraftOriginAutoOptimize {
		t.Fatalf("resolvedOrigin = %q, want %q", resolvedOrigin, DraftOriginAutoOptimize)
	}

	// 3. 无 grant 提交 auto_optimize 草稿被拒。
	steps := []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}
	if _, err := s.submitActionDraft(ctx, DraftOriginAutoOptimize, "无授权提交", steps); err == nil || !strings.Contains(err.Error(), "只能由自动运维提交") {
		t.Fatalf("submit without grant err = %v", err)
	}

	// 4. 同一 grant 只能提交一份草稿，第二份被拒。
	grant := autoOptimizeGrant{RunID: randomHex(16), TraceID: randomHex(16), GateID: int(g.id), Until: time.Now().Add(time.Minute)}
	optCtx := context.WithValue(withTrace(ctx, grant.TraceID), optimizeRunKey{}, grant)
	d1, err := s.submitActionDraft(optCtx, DraftOriginAutoOptimize, "首次提交", steps)
	if err != nil {
		t.Fatalf("first submit err = %v", err)
	}
	if d1.AutoRunID != grant.RunID || d1.Status != "passed" {
		t.Fatalf("first draft = %+v", d1)
	}
	if _, err := s.submitActionDraft(optCtx, DraftOriginAutoOptimize, "第二次提交", steps); err == nil || !strings.Contains(err.Error(), "已用过") {
		t.Fatalf("second submit err = %v", err)
	}

	// 5. security 与 optimize 同时命中：resolveMCPOrigin 返回 ("", false)，mcpHandler 返回 401。
	secGrant := securityRunGrant{RunID: randomHex(16), TraceID: randomHex(16), Until: time.Now().Add(time.Minute)}
	bothReq := httptest.NewRequest("POST", "http://127.0.0.1/mcp", nil)
	bothCtx := context.WithValue(bothReq.Context(), securityRunKey{}, secGrant)
	bothCtx = context.WithValue(bothCtx, optimizeRunKey{}, grant)
	if got, ok := s.resolveMCPOrigin(bothReq.WithContext(bothCtx), m); ok || got != "" {
		t.Fatalf("both grants resolveMCPOrigin = (%q, %v), want (\"\", false)", got, ok)
	}
	dualTok := randomHex(32)
	secBytes, _ := json.Marshal(secGrant)
	optBytes, _ := json.Marshal(grant)
	_ = s.Store.KV.Set(ctx, "security-run:"+digest(dualTok), string(secBytes), time.Minute)
	_ = s.Store.KV.Set(ctx, "optimize-run:"+digest(dualTok), string(optBytes), time.Minute)
	w := httptest.NewRecorder()
	httpReq := httptest.NewRequest("POST", "http://127.0.0.1/mcp", strings.NewReader(`{}`))
	httpReq.Header.Set("Authorization", "Bearer "+dualTok)
	h.ServeHTTP(w, httpReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("dual token HTTP status = %d, want 401", w.Code)
	}
}

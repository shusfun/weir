package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/laya"
)

func TestAutoOptimizeRevokeStaleRevokingAndAudits(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 1. 新鲜 revoking（未超租约）：必须拒绝为 409，不执行逆操作。
	freshAt := now
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:         "revoking-fresh",
		Mode:       autoOptimizeModeAuto,
		Status:     autoOptimizeStatusRevoking,
		Target:     "gate:1",
		CreatedAt:  now,
		RevokingAt: &freshAt,
		Inverse:    []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	var freshCalls atomic.Int32
	s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
		freshCalls.Add(1)
		return nil
	}
	resp := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/revoking-fresh/revoke", nil, 409)
	if resp["error"].(map[string]any)["code"] != "auto_optimize_not_revocable" || freshCalls.Load() != 0 {
		t.Fatalf("fresh revoking = %v calls=%d, want 409 and 0 calls", resp, freshCalls.Load())
	}

	// 2. 超时 revoking（模拟进程中途崩溃）：允许再次撤销并收口为 revoked，写 ok 审计且含 reason。
	staleAt := now.Add(-autoOptimizeRevokeLease - time.Minute)
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:         "revoking-stale",
		Mode:       autoOptimizeModeAuto,
		Status:     autoOptimizeStatusRevoking,
		Target:     "gate:1",
		CreatedAt:  now,
		RevokingAt: &staleAt,
		Inverse:    []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
		return nil
	}
	res := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/revoking-stale/revoke", nil, 200)
	if res["status"] != autoOptimizeStatusRevoked || res["revoking_at"] != nil {
		t.Fatalf("stale revoking result = %v, want revoked and nil revoking_at", res)
	}
	okAudit := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ("revoking-stale")).OnlyX(ctx)
	if okAudit.Result != "ok" || okAudit.Detail["reason"] == "" {
		t.Fatalf("ok revoke audit = %+v", okAudit)
	}

	// 3. 无 RevokingAt 的 revoking：同样视为可重试。
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:        "revoking-nil-ts",
		Mode:      autoOptimizeModeAuto,
		Status:    autoOptimizeStatusRevoking,
		Target:    "gate:1",
		CreatedAt: now,
		Inverse:   []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	res = mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/revoking-nil-ts/revoke", nil, 200)
	if res["status"] != autoOptimizeStatusRevoked {
		t.Fatalf("nil-ts revoking result = %v, want revoked", res)
	}

	// 4. 失败分支：状态写 revoke_failed、清空 revoking_at、写 failed 审计且带脱敏 reason。
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:        "revoke-fail-audit",
		Mode:      autoOptimizeModeAuto,
		Status:    autoOptimizeStatusApplied,
		Target:    "gate:1",
		CreatedAt: now,
		Inverse:   []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
		return errors.New("节点离线 token=supersecret123")
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/revoke-fail-audit/revoke", nil, 422)
	loadedFail, err := s.loadAutoOptimizeRun(ctx, "revoke-fail-audit")
	if err != nil || loadedFail.Status != autoOptimizeStatusRevokeFailed || loadedFail.RevokingAt != nil {
		t.Fatalf("failed run = %+v err=%v", loadedFail, err)
	}
	failAudit := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ("revoke-fail-audit")).OnlyX(ctx)
	failReason, _ := failAudit.Detail["reason"].(string)
	if failAudit.Result != "failed" || !strings.Contains(failReason, "节点离线") || strings.Contains(failReason, "supersecret123") {
		t.Fatalf("fail revoke audit = %+v", failAudit)
	}

	// 5. 走真实 revokeAutoOptimizeRun（executeDraft）：只写 auto_optimize.revoke，不混入 ai.apply。
	s.hooks.autoOptimizeRevoke = nil
	g := pairFakeGate(t, admin)
	seedGateCongestion(t, s, int(g.id), "cubic+fq")
	stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
		return func(context.Context) error { return nil }, nil
	})
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:        "revoke-real-exec",
		Mode:      autoOptimizeModeAuto,
		Status:    autoOptimizeStatusApplied,
		Target:    "gate:" + itoa(int(g.id)),
		CreatedAt: now,
		Inverse:   []DraftStep{{Action: "host.repair", Title: "恢复拥塞控制", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "cubic"}}},
	}); err != nil {
		t.Fatal(err)
	}
	aiApplyBefore := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).CountX(ctx)
	res = mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/revoke-real-exec/revoke", nil, 200)
	if res["status"] != autoOptimizeStatusRevoked {
		t.Fatalf("real revoke result = %v, want revoked", res)
	}
	aiApplyAfter := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).CountX(ctx)
	if aiApplyAfter != aiApplyBefore {
		t.Fatalf("real revoke polluted ai.apply audit: before=%d after=%d", aiApplyBefore, aiApplyAfter)
	}
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ("revoke-real-exec")).CountX(ctx); n != 1 {
		t.Fatalf("expected 1 auto_optimize.revoke audit for revoke-real-exec, got %d", n)
	}
}

func TestAutoOptimizeOverviewErrorsContract(t *testing.T) {
	parallelTest(t)

	getOverview := func(t *testing.T, admin *testClient) map[string]any {
		t.Helper()
		w := admin.do("GET", "/api/v1/admin/auto-optimize/overview", nil, nil)
		if w.Code != 200 {
			t.Fatalf("overview status = %d: %s", w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	// 健康态：所有 *_error 字段必须为空串。
	t.Run("healthy_empty_errors", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
			return []poolGroupCount{}, nil
		}
		body := getOverview(t, admin)
		for _, k := range []string{"settings_error", "pools_error", "circuit_error", "runs_error", "pending_drafts_error"} {
			if v, exists := body[k]; !exists || v != "" {
				t.Fatalf("healthy %s = %#v (exists=%v), want empty string", k, v, exists)
			}
		}
		if body["mode"] != autoOptimizeModeOff || body["min_independent_gates"] != float64(2) {
			t.Fatalf("unexpected healthy settings fields: %v", body)
		}
	})

	// 1. settings 失败：mode/min_independent_gates/pools 全部 null，settings_error == pools_error 且非空。
	t.Run("settings_error", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
			t.Fatal("poolCounts must not be called when settings failed")
			return nil, nil
		}
		s.Store.Ent.Setting.Create().
			SetKey(autoOptimizeSettingKey).
			SetValue(map[string]any{"bad": "value"}).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			ExecX(t.Context())

		body := getOverview(t, admin)
		se, _ := body["settings_error"].(string)
		pe, _ := body["pools_error"].(string)
		if body["mode"] != nil || body["min_independent_gates"] != nil || body["pools"] != nil {
			t.Fatalf("expected null mode/min_independent_gates/pools, got %v", body)
		}
		if se == "" || pe != se {
			t.Fatalf("settings_error=%q pools_error=%q, want non-empty and identical", se, pe)
		}
		if body["circuit"] == nil || body["runs"] == nil || body["counts_24h"] == nil || body["pending_drafts"] == nil {
			t.Fatalf("unrelated fields should stay normal: %v", body)
		}
		if body["circuit_error"] != "" || body["runs_error"] != "" || body["pending_drafts_error"] != "" {
			t.Fatalf("unrelated errors should stay empty: %v", body)
		}
	})

	// 2. circuit 失败：circuit=null、circuit_error 非空，其余正常。
	t.Run("circuit_error", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
			return []poolGroupCount{}, nil
		}
		s.Store.Ent.Setting.Create().
			SetKey(autoOptimizeCircuitKey).
			SetValue(map[string]any{"unknown_field": true}).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			ExecX(t.Context())

		body := getOverview(t, admin)
		if body["circuit"] != nil || body["circuit_error"] == "" {
			t.Fatalf("expected circuit=null and non-empty circuit_error, got %v", body)
		}
		if body["mode"] == nil || body["pools"] == nil || body["runs"] == nil || body["counts_24h"] == nil || body["pending_drafts"] == nil {
			t.Fatalf("unrelated fields should stay normal: %v", body)
		}
		if body["settings_error"] != "" || body["pools_error"] != "" || body["runs_error"] != "" || body["pending_drafts_error"] != "" {
			t.Fatalf("unrelated errors should stay empty: %v", body)
		}
	})

	// 3. runs 失败：runs=null、counts_24h=null、runs_error 非空，其余正常。
	t.Run("runs_error", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
			return []poolGroupCount{}, nil
		}
		s.Store.Ent.Resource.Create().
			SetKind(autoOptimizeRunKind).
			SetKey("corrupt-run").
			SetData(map[string]any{"bogus": 1}).
			SetCreatedAt(time.Now().UTC()).
			ExecX(t.Context())

		body := getOverview(t, admin)
		if body["runs"] != nil || body["counts_24h"] != nil || body["runs_error"] == "" {
			t.Fatalf("expected runs=null, counts_24h=null, non-empty runs_error, got %v", body)
		}
		if body["mode"] == nil || body["pools"] == nil || body["circuit"] == nil || body["pending_drafts"] == nil {
			t.Fatalf("unrelated fields should stay normal: %v", body)
		}
		if body["settings_error"] != "" || body["pools_error"] != "" || body["circuit_error"] != "" || body["pending_drafts_error"] != "" {
			t.Fatalf("unrelated errors should stay empty: %v", body)
		}
	})

	// 4. pendingDrafts 失败：pending_drafts=null、pending_drafts_error 非空且已脱敏，其余正常。
	t.Run("pending_drafts_error_redacted", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
			return []poolGroupCount{}, nil
		}
		origKV := s.Store.KV
		s.Store.KV = errKeysKV{KV: origKV, err: errors.New("postgres://admin:secretpass@db.internal:5432/weir?sslmode=disable token=tok123")}
		t.Cleanup(func() { s.Store.KV = origKV })

		body := getOverview(t, admin)
		pde, _ := body["pending_drafts_error"].(string)
		if body["pending_drafts"] != nil || pde == "" {
			t.Fatalf("expected pending_drafts=null and non-empty pending_drafts_error, got %v", body)
		}
		if strings.Contains(pde, "secretpass") || strings.Contains(pde, "tok123") || strings.Contains(pde, "sslmode=disable") {
			t.Fatalf("pending_drafts_error leaked secrets: %q", pde)
		}
		if body["mode"] == nil || body["pools"] == nil || body["circuit"] == nil || body["runs"] == nil || body["counts_24h"] == nil {
			t.Fatalf("unrelated fields should stay normal: %v", body)
		}
		if body["settings_error"] != "" || body["pools_error"] != "" || body["circuit_error"] != "" || body["runs_error"] != "" {
			t.Fatalf("unrelated errors should stay empty: %v", body)
		}
	})
}

func TestAutoOptimizeMCPSubmitDraftReplies(t *testing.T) {
	cases := []struct {
		name     string
		setup    func(t *testing.T, s *Server)
		wantText string
	}{
		{
			name:     "shadow",
			setup:    func(t *testing.T, s *Server) { setAutoOptimizeMode(t, s, autoOptimizeModeShadow, nil) },
			wantText: "仅记录不执行",
		},
		{
			name:     "auto",
			setup:    func(t *testing.T, s *Server) { setAutoOptimizeMode(t, s, autoOptimizeModeAuto, nil) },
			wantText: "将按护栏判定",
		},
		{
			name:     "off",
			setup:    func(t *testing.T, s *Server) { setAutoOptimizeMode(t, s, autoOptimizeModeOff, nil) },
			wantText: "已弹窗请管理员确认",
		},
		{
			name: "settings_error",
			setup: func(t *testing.T, s *Server) {
				s.Store.Ent.Setting.Create().
					SetKey(autoOptimizeSettingKey).
					SetValue(map[string]any{"bad": true}).
					OnConflictColumns(setting.FieldKey).
					UpdateNewValues().
					ExecX(t.Context())
			},
			wantText: "读取自优化模式失败",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			ctx := t.Context()
			layaSrv := opsLaya(t, "suspicious")
			saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
			if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
				t.Fatal(err)
			}
			g := pairFakeGate(t, admin)
			tc.setup(t, s)

			token, _, err := s.mintOptimizeGrant(ctx, s.Store, "mcp-reply-"+tc.name)
			if err != nil {
				t.Fatal(err)
			}
			mcp := s.mcpHandler(&mcpServer{})
			body, failed := toolText(t, mcp, token, "submit_draft", map[string]any{
				"explain": "测试 MCP 回复 " + tc.name,
				"steps": []any{map[string]any{
					"action": "host.repair",
					"args":   map[string]any{"gate_id": g.id, "key": "dns.resolvers", "value": "public"},
				}},
			})
			if failed {
				t.Fatalf("submit_draft failed: %s", body)
			}
			if !strings.Contains(body, tc.wantText) {
				t.Fatalf("reply = %q, want substring %q", body, tc.wantText)
			}
			if tc.name == "auto" && strings.Contains(body, "已由") {
				t.Fatalf("auto reply must use future tense without 已由: %q", body)
			}
		})
	}
}

func TestAutoOptimizeMCPSubmitDraftReplyModes(t *testing.T) {
	ctx := t.Context()
	cases := []struct {
		mode      string
		wantText  string
		forbidSub string
		wantWarn  bool
	}{
		{mode: autoOptimizeModeShadow, wantText: "仅记录不执行"},
		{mode: autoOptimizeModeAuto, wantText: "将按护栏判定", forbidSub: "已由"},
		{mode: autoOptimizeModeOff, wantText: "当前自优化模式已关闭，已弹窗请管理员确认"},
		{mode: "mystery_mode", wantText: "自优化模式未知（mystery_mode），已弹窗请管理员确认", wantWarn: true},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			var buf bytes.Buffer
			orig := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
			t.Cleanup(func() { slog.SetDefault(orig) })

			got := autoOptimizeSubmitDraftReply(ctx, "d1", []string{"修复 DNS"}, tc.mode)
			if !strings.Contains(got, tc.wantText) {
				t.Fatalf("reply = %q, want substring %q", got, tc.wantText)
			}
			if tc.forbidSub != "" && strings.Contains(got, tc.forbidSub) {
				t.Fatalf("reply = %q must not contain %q", got, tc.forbidSub)
			}
			if tc.wantWarn && (!strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), tc.mode)) {
				t.Fatalf("expected WARN log mentioning %q, got %q", tc.mode, buf.String())
			}
			if !tc.wantWarn && buf.Len() > 0 {
				t.Fatalf("unexpected warn log for mode %q: %q", tc.mode, buf.String())
			}
		})
	}
}

func TestAutoOptimizeOverviewUnknownMode(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	s.hooks.autoOptimizePoolCounts = func(context.Context, time.Time, int) ([]poolGroupCount, error) {
		return []poolGroupCount{}, nil
	}
	for _, r := range []autoOptimizeRun{
		{ID: "unk-mode-1", Mode: "experimental", Status: autoOptimizeStatusApplied, Target: "gate:1", CreatedAt: now},
		{ID: "unk-mode-2", Mode: "experimental", Status: autoOptimizeStatusShadowRecorded, Target: "gate:1", CreatedAt: now},
		{ID: "unk-mode-blocked", Mode: "experimental", Status: autoOptimizeStatusBlocked, Target: "gate:1", CreatedAt: now},
		{ID: "unk-mode-empty", Mode: "experimental", Status: "", Target: "gate:1", CreatedAt: now},
		{ID: "unk-mode-weird", Mode: "experimental", Status: "weird", Target: "gate:1", CreatedAt: now},
	} {
		rr := r
		if err := s.saveAutoOptimizeRun(ctx, &rr); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
	t.Cleanup(func() { slog.SetDefault(orig) })

	body := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/overview", nil, 200)
	runs := body["runs"].(map[string]any)
	shadowList := runs["shadow"].([]any)
	execList := runs["executed"].([]any)
	if len(shadowList) != 1 || len(execList) != 1 {
		t.Fatalf("unexpected overview lists: shadow=%d executed=%d (blocked/empty/weird must be excluded from both)", len(shadowList), len(execList))
	}
	if shadowList[0].(map[string]any)["id"] != "unk-mode-2" {
		t.Fatalf("unexpected shadow run: %v", shadowList[0])
	}
	if execList[0].(map[string]any)["id"] != "unk-mode-1" {
		t.Fatalf("unexpected executed run: %v", execList[0])
	}
	counts := body["counts_24h"].(map[string]any)
	if counts["shadow"] != float64(1) || counts["applied"] != float64(1) || counts["blocked"] != float64(1) || counts["unknown"] != float64(2) {
		t.Fatalf("counts_24h mismatch: %v", counts)
	}
	if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "experimental") {
		t.Fatalf("expected WARN log for unknown mode, got %q", buf.String())
	}
}

func TestSummarizeAutoOptimizeRuns24h(t *testing.T) {
	now := time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC)
	runs := []autoOptimizeRun{
		{ID: "sh", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusShadowRecorded, CreatedAt: now.Add(-time.Hour)},
		{ID: "ap", Mode: autoOptimizeModeShadow, Status: autoOptimizeStatusApplied, CreatedAt: now.Add(-2 * time.Hour)},
		{ID: "rb", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRolledBack, CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "rbf", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRollbackFailed, CreatedAt: now.Add(-4 * time.Hour)},
		{ID: "blk", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusBlocked, CreatedAt: now.Add(-5 * time.Hour)},
		{ID: "rvg", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRevoking, CreatedAt: now.Add(-6 * time.Hour)},
		{ID: "rvd", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRevoked, CreatedAt: now.Add(-7 * time.Hour)},
		{ID: "rvf", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRevokeFailed, CreatedAt: now.Add(-8 * time.Hour)},
		{ID: "boundary-in", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied, CreatedAt: now.Add(-24 * time.Hour)},
		{ID: "boundary-out", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied, CreatedAt: now.Add(-24*time.Hour - time.Nanosecond)},
		{ID: "unk", Mode: autoOptimizeModeAuto, Status: "mystery_state", CreatedAt: now.Add(-10 * time.Minute)},
	}

	var buf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	got := summarizeAutoOptimizeRuns24h(runs, now)
	want := autoOptimizeCounts24h{
		Shadow:         1,
		Applied:        2,
		RolledBack:     1,
		RollbackFailed: 1,
		Blocked:        1,
		Revoking:       1,
		Revoked:        1,
		RevokeFailed:   1,
		Unknown:        1,
	}
	if got != want {
		t.Fatalf("summarizeAutoOptimizeRuns24h = %+v, want %+v", got, want)
	}
	if !strings.Contains(buf.String(), "mystery_state") || !strings.Contains(buf.String(), "WARN") {
		t.Fatalf("expected WARN log for unknown status, got %q", buf.String())
	}
}

func TestDailyBriefAutoOptimizeSettingsErrorLowRedundancyUnknown(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	var tgStatus atomic.Int32
	tgStatus.Store(200)
	tg, getMsgs := newFakeTelegramServer(t, &tgStatus)

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"bot_token":   "123:ABC",
		"chat_id":     "42",
		"api_base":    tg.URL,
		"daily_brief": map[string]any{"enabled": true, "time": "08:00"},
	}, 200)

	s.Store.Ent.Setting.Create().
		SetKey(autoOptimizeSettingKey).
		SetValue(map[string]any{"corrupt": true}).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		ExecX(ctx)

	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.Local)
	if err := s.DailyBrief(ctx, now); err != nil {
		t.Fatalf("DailyBrief failed: %v", err)
	}
	msgs := getMsgs()
	if len(msgs) != 1 {
		t.Fatalf("want 1 message, got %d", len(msgs))
	}
	text := msgs[0]
	if !strings.Contains(text, "低冗余池 未知") || !strings.Contains(text, "当前模式：未知") {
		t.Fatalf("expected unknown low-redundancy and mode, got:\n%s", text)
	}
	if strings.Contains(text, "低冗余池 0 个") {
		t.Fatalf("must not fall back to default minGates=2 count:\n%s", text)
	}
}

func TestAutoOptimizeRunExitMatrix(t *testing.T) {
	cases := []struct {
		name       string
		run        func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome
		wantStatus string
		wantReason string
	}{
		{
			name: "nil_draft",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				return s.runAutoOptimize(t.Context(), nil, nil)
			},
			wantStatus: "",
		},
		{
			name: "settings_error",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				s.Store.Ent.Setting.Create().
					SetKey(autoOptimizeSettingKey).
					SetValue(map[string]any{"bad": true}).
					OnConflictColumns(setting.FieldKey).
					UpdateNewValues().
					ExecX(t.Context())
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "dns.resolvers", "value": "public"}}}, "exit-settings")
				return s.runAutoOptimize(t.Context(), r, d)
			},
			wantStatus: autoOptimizeStatusBlocked,
			wantReason: "读不到自优化设置",
		},
		{
			name: "mode_off",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				setAutoOptimizeMode(t, s, autoOptimizeModeOff, nil)
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "dns.resolvers", "value": "public"}}}, "exit-off")
				return s.runAutoOptimize(t.Context(), r, d)
			},
			wantStatus: "pending",
			wantReason: "管理员确认",
		},
		{
			name: "inverse_build_error",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				setAutoOptimizeMode(t, s, autoOptimizeModeAuto, nil)
				// group_id 不存在会导致 buildAutoOptimizeInverse 报错。
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "proxy.group_update", Title: "修改分组", Args: map[string]any{"user_id": float64(1), "group_id": float64(99999), "members": "node:1"}}}, "exit-inv")
				return s.runAutoOptimize(t.Context(), r, d)
			},
			wantStatus: autoOptimizeStatusBlocked,
		},
		{
			name: "applying_lock_busy",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				setAutoOptimizeMode(t, s, autoOptimizeModeAuto, nil)
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "exit-lock")
				if ok, err := s.Store.KV.SetNX(t.Context(), draftApplying+d.ID, "admin", time.Minute); err != nil || !ok {
					t.Fatalf("seed applying lock: ok=%v err=%v", ok, err)
				}
				return s.runAutoOptimize(t.Context(), r, d)
			},
			wantStatus: autoOptimizeStatusBlocked,
			wantReason: "管理员正在处理",
		},
		{
			name: "system_actor_missing",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				setAutoOptimizeMode(t, s, autoOptimizeModeAuto, nil)
				s.Store.Ent.User.Update().SetEnabled(false).ExecX(t.Context())
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "exit-actor")
				return s.runAutoOptimize(t.Context(), r, d)
			},
			wantStatus: autoOptimizeStatusBlocked,
			wantReason: "找不到可用的管理员身份",
		},
		{
			name: "rollback_failed",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case strings.Contains(r.URL.Path, "/api/version"):
						_, _ = w.Write([]byte(`{"version":"` + strings.TrimPrefix(laya.OllayaVersion, "v") + `"}`))
					case strings.Contains(r.URL.Path, "/api/show"):
						_, _ = w.Write([]byte(`{"digest":"` + laya.ModelManifestSHA256 + `"}`))
					default:
						_, _ = w.Write([]byte(`{"answers":{"category":{"choice":"suspicious","confidence":0.9}}}`))
					}
				}))
				t.Cleanup(srv.Close)
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": srv.URL, "model": "observer"})
				setAutoOptimizeMode(t, s, autoOptimizeModeAuto, func(c *autoOptimizeSettings) { c.HourlyLimit = 5; c.TargetCooldownMinutes = 5 })
				stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
					return func(context.Context) error { return errors.New("undo exploded") }, nil
				})
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "exit-rbf")
				return s.runAutoOptimize(t.Context(), r, d)
			},
			wantStatus: autoOptimizeStatusRollbackFailed,
			wantReason: "undo exploded",
		},
		{
			name: "exec_lock_cancelled",
			run: func(t *testing.T, s *Server, admin *testClient, gid int) autoOptimizeOutcome {
				setAutoOptimizeMode(t, s, autoOptimizeModeAuto, nil)
				r, d := makeAutoDraft(t, s, gid, []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "exit-ctx")
				cctx, cancel := context.WithCancel(t.Context())
				cancel()
				return s.runAutoOptimize(cctx, r, d)
			},
			wantStatus: "blocked",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			g := pairFakeGate(t, admin)
			seedGateCongestion(t, s, int(g.id), "cubic+fq")
			got := tc.run(t, s, admin, int(g.id))
			if got.Status != tc.wantStatus {
				t.Fatalf("outcome.Status = %q, want %q (reason=%q)", got.Status, tc.wantStatus, got.Reason)
			}
			if tc.wantReason != "" && !strings.Contains(got.Reason, tc.wantReason) {
				t.Fatalf("outcome.Reason = %q, want substring %q", got.Reason, tc.wantReason)
			}
		})
	}
}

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
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
)

func TestAutoOptimizeRevokeExecTimeoutLessThanLease(t *testing.T) {
	if autoOptimizeRevokeExecTimeout <= 0 || autoOptimizeRevokeExecTimeout >= autoOptimizeRevokeLease {
		t.Fatalf("autoOptimizeRevokeExecTimeout (%v) must be > 0 and < autoOptimizeRevokeLease (%v)", autoOptimizeRevokeExecTimeout, autoOptimizeRevokeLease)
	}
}

func TestAutoOptimizeRevokeLeaseLostFailureAndTimeout(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	inverse := []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}}

	// 1. 失败分支丢租约：hook 先重新占位再返回错误，期望 409，库里仍是新占位，审计写明原因。
	t.Run("failure_branch_lease_lost", func(t *testing.T) {
		runID := "revoke-fail-lease-lost"
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
			Target: "gate:1", CreatedAt: now, Inverse: inverse,
		}); err != nil {
			t.Fatal(err)
		}
		takeoverAt := now.Add(2 * time.Hour)
		s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
			if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
				ID: run.ID, Mode: run.Mode, Status: autoOptimizeStatusRevoking, Target: run.Target,
				CreatedAt: run.CreatedAt, RevokingAt: &takeoverAt, Inverse: run.Inverse,
			}); err != nil {
				return err
			}
			return errors.New("撤销执行失败")
		}
		resp := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil, 409)
		errObj := resp["error"].(map[string]any)
		if errObj["code"] != "auto_optimize_revoke_lease_lost" {
			t.Fatalf("code = %v, want auto_optimize_revoke_lease_lost", errObj["code"])
		}
		detail, _ := errObj["detail"].(string)
		if !strings.Contains(detail, "撤销失败，且租约已被另一请求接手，未写入终态") {
			t.Fatalf("detail = %q, want failure lease-lost message", detail)
		}
		cur, err := s.loadAutoOptimizeRun(ctx, runID)
		if err != nil || cur.Status != autoOptimizeStatusRevoking || cur.RevokingAt == nil || !cur.RevokingAt.Equal(takeoverAt) {
			t.Fatalf("run overwritten after failure lease lost: %+v err=%v", cur, err)
		}
		a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ(runID)).OnlyX(ctx)
		reason, _ := a.Detail["reason"].(string)
		if a.Result != "failed" || !strings.Contains(reason, "撤销失败，且租约已被另一请求接手，未写入终态") {
			t.Fatalf("audit = %+v", a)
		}
	})

	// 2. 成功分支丢租约：响应与审计必须写明「撤销步骤已执行，但状态未写入」。
	t.Run("success_branch_lease_lost_message", func(t *testing.T) {
		runID := "revoke-ok-lease-lost-msg"
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
			Target: "gate:1", CreatedAt: now, Inverse: inverse,
		}); err != nil {
			t.Fatal(err)
		}
		takeoverAt := now.Add(3 * time.Hour)
		s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
			return s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
				ID: run.ID, Mode: run.Mode, Status: autoOptimizeStatusRevoking, Target: run.Target,
				CreatedAt: run.CreatedAt, RevokingAt: &takeoverAt, Inverse: run.Inverse,
			})
		}
		resp := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil, 409)
		errObj := resp["error"].(map[string]any)
		if errObj["code"] != "auto_optimize_revoke_lease_lost" {
			t.Fatalf("code = %v, want auto_optimize_revoke_lease_lost", errObj["code"])
		}
		detail, _ := errObj["detail"].(string)
		if !strings.Contains(detail, "撤销步骤已执行，但状态未写入") {
			t.Fatalf("detail = %q, want executed-but-unsaved message", detail)
		}
		cur, err := s.loadAutoOptimizeRun(ctx, runID)
		if err != nil || cur.Status != autoOptimizeStatusRevoking || cur.RevokingAt == nil || !cur.RevokingAt.Equal(takeoverAt) {
			t.Fatalf("run overwritten after success lease lost: %+v err=%v", cur, err)
		}
		a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ(runID)).OnlyX(ctx)
		reason, _ := a.Detail["reason"].(string)
		if a.Result != "failed" || !strings.Contains(reason, "撤销步骤已执行，但状态未写入") {
			t.Fatalf("audit = %+v", a)
		}
	})

	// 3. 父请求 ctx 取消后，终态仍能落库。
	t.Run("parent_ctx_cancelled_still_persists", func(t *testing.T) {
		runID := "revoke-parent-cancelled"
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
			Target: "gate:1", CreatedAt: now, Inverse: inverse,
		}); err != nil {
			t.Fatal(err)
		}
		parentCtx, cancelParent := context.WithCancel(ctx)
		defer cancelParent()
		s.hooks.autoOptimizeRevoke = func(execCtx context.Context, c *gin.Context, run *autoOptimizeRun) error {
			cancelParent()
			return nil
		}
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil).WithContext(parentCtx)
		gc.Request = req
		gc.Params = gin.Params{{Key: "id", Value: runID}}
		gc.Set("user_id", 1)
		s.postAutoOptimizeRunRevoke(gc)
		if rec.Code != 200 {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		cur, err := s.loadAutoOptimizeRun(ctx, runID)
		if err != nil || cur.Status != autoOptimizeStatusRevoked || cur.RevokingAt != nil {
			t.Fatalf("expected revoked persisted after parent ctx cancel, got %+v err=%v", cur, err)
		}
	})

	// 4. 默认逆操作 ctx 带 deadline 且早于「占位时间 + 租约」。
	t.Run("inverse_ctx_has_deadline_before_lease", func(t *testing.T) {
		runID := "revoke-deadline-check"
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
			Target: "gate:1", CreatedAt: now, Inverse: inverse,
		}); err != nil {
			t.Fatal(err)
		}
		s.hooks.autoOptimizeRevokeExecTimeout = 0
		var (
			gotHasDeadline bool
			gotDeadline    time.Time
			gotClaimedAt   time.Time
		)
		s.hooks.autoOptimizeRevoke = func(execCtx context.Context, c *gin.Context, run *autoOptimizeRun) error {
			gotDeadline, gotHasDeadline = execCtx.Deadline()
			if run.RevokingAt != nil {
				gotClaimedAt = *run.RevokingAt
			}
			return nil
		}
		mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil, 200)
		if !gotHasDeadline {
			t.Fatal("expected revoke exec ctx to have deadline")
		}
		leaseExpiry := gotClaimedAt.Add(autoOptimizeRevokeLease)
		if !gotDeadline.Before(leaseExpiry) {
			t.Fatalf("exec deadline %v must be before claim+lease %v", gotDeadline, leaseExpiry)
		}
	})

	// 5. 逆操作超时：hook 阻塞至 ctx.Done()，应失败并写入 revoke_failed。
	t.Run("inverse_exec_timeout_blocks_until_done", func(t *testing.T) {
		runID := "revoke-exec-timeout"
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
			Target: "gate:1", CreatedAt: now, Inverse: inverse,
		}); err != nil {
			t.Fatal(err)
		}
		s.hooks.autoOptimizeRevokeExecTimeout = 50 * time.Millisecond
		defer func() { s.hooks.autoOptimizeRevokeExecTimeout = 0 }()
		s.hooks.autoOptimizeRevoke = func(execCtx context.Context, c *gin.Context, run *autoOptimizeRun) error {
			<-execCtx.Done()
			return execCtx.Err()
		}
		resp := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil, 422)
		raw, _ := json.Marshal(resp)
		if !strings.Contains(string(raw), "deadline exceeded") {
			t.Fatalf("timeout resp = %s, want deadline exceeded", raw)
		}
		cur, err := s.loadAutoOptimizeRun(ctx, runID)
		if err != nil || cur.Status != autoOptimizeStatusRevokeFailed {
			t.Fatalf("expected revoke_failed after timeout, got %+v err=%v", cur, err)
		}
	})
}

func TestAutoOptimizeRevokeStateUnsaved(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	inverse := []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}}

	var failResourceWrite atomic.Bool
	saveErrSentinel := errors.New("resource save boom")
	s.Store.Ent.Resource.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(mCtx context.Context, m ent.Mutation) (ent.Value, error) {
			if failResourceWrite.Load() && m.Op().Is(ent.OpCreate) {
				return nil, saveErrSentinel
			}
			return next.Mutate(mCtx, m)
		})
	})

	callRevoke := func(runID string) (*httptest.ResponseRecorder, *gin.Context) {
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil).WithContext(ctx)
		gc.Params = gin.Params{{Key: "id", Value: runID}}
		gc.Set("user_id", 1)
		s.postAutoOptimizeRunRevoke(gc)
		return rec, gc
	}

	t.Run("failure_branch_non_lease_save_error", func(t *testing.T) {
		runID := "revoke-fail-save-err"
		failResourceWrite.Store(false)
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
			Target: "gate:1", CreatedAt: now, Inverse: inverse,
		}); err != nil {
			t.Fatal(err)
		}
		revokeErrSentinel := errors.New("revoke step exploded")
		s.hooks.autoOptimizeRevoke = func(context.Context, *gin.Context, *autoOptimizeRun) error {
			failResourceWrite.Store(true)
			return revokeErrSentinel
		}
		rec, gc := callRevoke(runID)
		failResourceWrite.Store(false)

		if rec.Code != 503 {
			t.Fatalf("status = %d body=%s, want 503", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v body=%s", err, rec.Body.String())
		}
		errObj := body["error"].(map[string]any)
		if errObj["code"] != "auto_optimize_revoke_failed_unsaved" {
			t.Fatalf("code = %v, want auto_optimize_revoke_failed_unsaved", errObj["code"])
		}
		if detail, _ := errObj["detail"].(string); detail != "撤销失败，且终态未写入，请刷新核对" {
			t.Fatalf("detail = %q, want %q", detail, "撤销失败，且终态未写入，请刷新核对")
		}
		if msg, ok := hasTaskFailure(s, "auto-optimize-revoke-save"); !ok || !strings.Contains(msg, saveErrSentinel.Error()) {
			t.Fatalf("expected task auto-optimize-revoke-save failure on failure branch, got ok=%v msg=%q", ok, msg)
		}
		a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ(runID)).OnlyX(ctx)
		reason, _ := a.Detail["reason"].(string)
		if a.Result != "failed" || !strings.Contains(reason, "撤销失败，且终态未写入（保存失败：") || !strings.Contains(reason, saveErrSentinel.Error()) || !strings.Contains(reason, revokeErrSentinel.Error()) {
			t.Fatalf("audit reason = %q result=%q", reason, a.Result)
		}
		if last := gc.Errors.Last(); last == nil || !errors.Is(last.Err, revokeErrSentinel) || !errors.Is(last.Err, saveErrSentinel) {
			t.Fatalf("stageErr = %v, want errors.Join containing both revokeErr and saveErr", last)
		}
	})
}

func TestAutoOptimizeRevokeStateUnsavedSuccessBranch(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	inverse := []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}}

	var failResourceWrite atomic.Bool
	saveErrSentinel := errors.New("resource save boom")
	s.Store.Ent.Resource.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(mCtx context.Context, m ent.Mutation) (ent.Value, error) {
			if failResourceWrite.Load() && m.Op().Is(ent.OpCreate) {
				return nil, saveErrSentinel
			}
			return next.Mutate(mCtx, m)
		})
	})

	callRevoke := func(runID string) (*httptest.ResponseRecorder, *gin.Context) {
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil).WithContext(ctx)
		gc.Params = gin.Params{{Key: "id", Value: runID}}
		gc.Set("user_id", 1)
		s.postAutoOptimizeRunRevoke(gc)
		return rec, gc
	}

	runID := "revoke-ok-save-err"
	failResourceWrite.Store(false)
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
		Target: "gate:1", CreatedAt: now, Inverse: inverse,
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(context.Context, *gin.Context, *autoOptimizeRun) error {
		failResourceWrite.Store(true)
		return nil
	}
	s.tasks.mu.Lock()
	delete(s.tasks.failing, "auto-optimize-revoke-save")
	s.tasks.mu.Unlock()
	var warnBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	rec, gc := callRevoke(runID)
	failResourceWrite.Store(false)

	if rec.Code != 503 {
		t.Fatalf("status = %d body=%s, want 503", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, rec.Body.String())
	}
	errObj := body["error"].(map[string]any)
	if errObj["code"] != "auto_optimize_revoke_done_unsaved" {
		t.Fatalf("code = %v, want auto_optimize_revoke_done_unsaved", errObj["code"])
	}
	if detail, _ := errObj["detail"].(string); detail != "撤销步骤已执行，但状态未写入（保存失败）" {
		t.Fatalf("detail = %q, want %q", detail, "撤销步骤已执行，但状态未写入（保存失败）")
	}
	if msg, ok := hasTaskFailure(s, "auto-optimize-revoke-save"); !ok || !strings.Contains(msg, saveErrSentinel.Error()) {
		t.Fatalf("expected task auto-optimize-revoke-save failure on success branch, got ok=%v msg=%q", ok, msg)
	}
	if !strings.Contains(warnBuf.String(), "WARN") || !strings.Contains(warnBuf.String(), runID) {
		t.Fatalf("expected WARN log mentioning run_id on success branch, got %q", warnBuf.String())
	}
	a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ(runID)).OnlyX(ctx)
	reason, _ := a.Detail["reason"].(string)
	if a.Result != "failed" || !strings.Contains(reason, "撤销步骤已执行，但状态未写入（保存失败：") || !strings.Contains(reason, saveErrSentinel.Error()) {
		t.Fatalf("audit reason = %q result=%q", reason, a.Result)
	}
	if last := gc.Errors.Last(); last == nil || !errors.Is(last.Err, saveErrSentinel) {
		t.Fatalf("stageErr = %v, want saveErr", last)
	}
}

func TestAutoOptimizeAuditRevokeRespectsStoreSnapshot(t *testing.T) {
	s, _ := newInstalledServer(t)
	s.state.Lock()
	s.storeClosed = true
	s.state.Unlock()

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	rec := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(rec)
	gc.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/auto-optimize/runs/x/revoke", nil)
	// 不得 panic 或向已标记关闭的 storeSnapshot 写入审计。
	s.auditAutoOptimizeRevoke(gc, "x", "failed", "test")
	s.state.Lock()
	s.storeClosed = false
	s.state.Unlock()
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ("x")).CountX(t.Context()); n != 0 {
		t.Fatalf("expected 0 audits written when storeClosed=true, got %d", n)
	}
	if !strings.Contains(logBuf.String(), "auto-optimize revoke audit skipped") {
		t.Fatalf("expected WARN log containing %q, got %q", "auto-optimize revoke audit skipped", logBuf.String())
	}
}

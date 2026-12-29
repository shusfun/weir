package center

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) autoOptimizeRoutes(admin *gin.RouterGroup) {
	admin.GET("/auto-optimize/settings", s.getAutoOptimizeSettings)
	admin.PUT("/auto-optimize/settings", s.putAutoOptimizeSettings)
	admin.GET("/auto-optimize/runs", s.getAutoOptimizeRuns)
	admin.POST("/auto-optimize/runs/:id/revoke", s.postAutoOptimizeRunRevoke)
	admin.POST("/auto-optimize/circuit/reset", s.postAutoOptimizeCircuitReset)
	admin.GET("/auto-optimize/overview", s.getAutoOptimizeOverview)
}

func (s *Server) getAutoOptimizeSettings(c *gin.Context) {
	cfg, err := s.autoOptimizeSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.JSON(200, cfg)
}

func (s *Server) putAutoOptimizeSettings(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	var req autoOptimizeSettings
	if err := contracts.DecodeStrict(raw, &req, 16<<10); err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	saved, err := s.saveAutoOptimizeSettings(c.Request.Context(), req, req.Revision, c.GetInt("user_id"))
	if err != nil {
		var inv autoOptimizeInvalidError
		switch {
		case errors.Is(err, errAutoOptimizeConflict):
			failDetail(c, 409, "auto_optimize_conflict", "自优化设置已被其他操作修改，请刷新后重试", nil)
		case errors.As(err, &inv):
			failDetail(c, 422, "auto_optimize_invalid", inv.Error(), nil)
		default:
			failInternal(c, 503, "settings_unavailable", err)
		}
		return
	}
	c.JSON(200, saved)
}

func (s *Server) getAutoOptimizeRuns(c *gin.Context) {
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 200 {
			failure(c, 400, "invalid_query")
			return
		}
		limit = v
	}
	runs, err := s.listAutoOptimizeRuns(c.Request.Context(), limit)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"runs": runs})
}

// sanitizeAutoOptimizeError 委托给统一脱敏函数，避免将凭据、URL 参数、UUID 等原文透给前端。
func sanitizeAutoOptimizeError(err error) string {
	if err == nil {
		return ""
	}
	if msg := sanitizeReasonError(err); msg != "" {
		return msg
	}
	return "读取失败"
}

func (s *Server) auditAutoOptimizeRevoke(c *gin.Context, runID, result, reason string) {
	if s == nil {
		return
	}
	st, ready := s.storeSnapshot()
	if !ready || st == nil || st.Ent == nil {
		slog.WarnContext(c.Request.Context(), "auto-optimize revoke audit skipped: store not ready", "run_id", runID, "result", result)
		return
	}
	detail := traceDetail(c)
	detail["reason"] = ""
	if reason != "" {
		detail["reason"] = sanitizeReasonText(reason)
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
	defer cancel()
	if _, err := st.Ent.Audit.Create().
		SetActor(c.GetInt("user_id")).
		SetAction("auto_optimize.revoke").
		SetTarget(runID).
		SetResult(result).
		SetIP(c.ClientIP()).
		SetDetail(detail).
		Save(saveCtx); err != nil {
		slog.WarnContext(saveCtx, "auto-optimize revoke audit write failed", "run_id", runID, "result", result, "err", sanitizeReasonError(err))
		s.tasks.note("auto-optimize-audit", err)
	} else {
		s.tasks.note("auto-optimize-audit", nil)
	}
}

func (s *Server) recordAutoOptimizeRevokeSaveFailure(saveCtx context.Context, runID, logMsg string, saveErr error) {
	s.tasks.note("auto-optimize-revoke-save", saveErr)
	slog.WarnContext(saveCtx, logMsg, "run_id", runID, "err", sanitizeReasonError(saveErr))
}

func (s *Server) postAutoOptimizeRunRevoke(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	var stageErr error
	finish := operationStage(ctx, "auto_optimize.revoke", "run_id", id)
	defer func() { finish(stageErr) }()

	run, err := s.claimAutoOptimizeRunRevoke(ctx, id, time.Now().UTC())
	if err != nil {
		stageErr = err
		switch {
		case errors.Is(err, errAutoOptimizeRunNotFound):
			failDetail(c, 404, "auto_optimize_run_not_found", "未找到该自优化运行记录", nil)
		case errors.Is(err, errAutoOptimizeNotRevocable):
			failDetail(c, 409, "auto_optimize_not_revocable", "只有已执行的自优化记录才能撤销", nil)
		case errors.Is(err, errAutoOptimizeMissingInverse):
			failDetail(c, 422, "auto_optimize_revoke_failed", "这条记录没有撤销步骤", nil)
		default:
			failInternal(c, 503, "settings_unavailable", err)
		}
		return
	}
	claimedAt := *run.RevokingAt
	execCtx, execCancel := context.WithTimeout(ctx, s.autoOptimizeRevokeExecTimeoutDuration())
	revokeErr := s.autoOptimizeRevokeFn()(execCtx, c, run)
	execCancel()
	// 终态落库的 5 秒超时必须在撤销执行完之后才开始计时，否则撤销耗时超过 5 秒时终态写不进去，
	// 记录卡在 revoking，租约到期后会被再次撤销。
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := revokeErr; err != nil {
		now := time.Now().UTC()
		run.Status = autoOptimizeStatusRevokeFailed
		run.Reason = sanitizeAutoOptimizeError(err)
		run.RevokingAt = nil
		run.FinishedAt = &now
		if saveErr := s.finishAutoOptimizeRunRevoke(saveCtx, run, claimedAt); saveErr != nil {
			stageErr = saveErr
			if errors.Is(saveErr, errAutoOptimizeRevokeLeaseLost) {
				s.auditAutoOptimizeRevoke(c, run.ID, "failed", "撤销失败，且租约已被另一请求接手，未写入终态："+run.Reason)
				failDetail(c, 409, "auto_optimize_revoke_lease_lost", "撤销失败，且租约已被另一请求接手，未写入终态", nil)
				return
			}
			s.recordAutoOptimizeRevokeSaveFailure(saveCtx, run.ID, "auto-optimize revoke_failed state not saved", saveErr)
			stageErr = errors.Join(err, saveErr)
			_ = c.Error(stageErr)
			s.auditAutoOptimizeRevoke(c, run.ID, "failed", "撤销失败，且终态未写入（保存失败："+sanitizeReasonError(saveErr)+"）："+run.Reason)
			failDetail(c, 503, "auto_optimize_revoke_failed_unsaved", "撤销失败，且终态未写入，请刷新核对", nil)
			return
		}
		s.tasks.note("auto-optimize-revoke-save", nil)
		s.auditAutoOptimizeRevoke(c, run.ID, "failed", run.Reason)
		stageErr = err
		failDetail(c, 422, "auto_optimize_revoke_failed", run.Reason, nil)
		return
	}
	now := time.Now().UTC()
	run.Status = autoOptimizeStatusRevoked
	run.RevokedAt = &now
	run.RevokedBy = c.GetInt("user_id")
	run.RevokingAt = nil
	run.FinishedAt = &now
	if err := s.finishAutoOptimizeRunRevoke(saveCtx, run, claimedAt); err != nil {
		stageErr = err
		if errors.Is(err, errAutoOptimizeRevokeLeaseLost) {
			reason := "撤销步骤已执行，但状态未写入（租约已被另一请求接手）"
			s.auditAutoOptimizeRevoke(c, run.ID, "failed", reason)
			failDetail(c, 409, "auto_optimize_revoke_lease_lost", reason, nil)
			return
		}
		s.recordAutoOptimizeRevokeSaveFailure(saveCtx, run.ID, "auto-optimize revoked state not saved", err)
		s.auditAutoOptimizeRevoke(c, run.ID, "failed", "撤销步骤已执行，但状态未写入（保存失败："+sanitizeReasonError(err)+"）")
		_ = c.Error(err)
		failDetail(c, 503, "auto_optimize_revoke_done_unsaved", "撤销步骤已执行，但状态未写入（保存失败）", nil)
		return
	}
	s.tasks.note("auto-optimize-revoke-save", nil)
	s.auditAutoOptimizeRevoke(c, run.ID, "ok", "已撤销")
	c.JSON(200, run)
}

func (s *Server) postAutoOptimizeCircuitReset(c *gin.Context) {
	state, err := s.resetAutoOptimizeCircuit(c.Request.Context(), c.GetInt("user_id"))
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.JSON(200, state)
}

func (s *Server) getAutoOptimizeOverview(c *gin.Context) {
	ctx := c.Request.Context()
	now := time.Now().UTC()

	var (
		mode          any
		minIndep      any
		settingsError string
		pools         any
		poolsError    string
	)
	if cfg, err := s.autoOptimizeSettings(ctx); err != nil {
		settingsError = sanitizeAutoOptimizeError(err)
		poolsError = settingsError
	} else {
		mode = cfg.Mode
		minIndep = cfg.MinIndependentGates
		if got, err := s.autoOptimizePoolCountsFn()(ctx, now, cfg.MinIndependentGates); err != nil {
			poolsError = sanitizeAutoOptimizeError(err)
		} else {
			pools = got
		}
	}

	var (
		circuit      any
		circuitError string
	)
	if cs, err := s.autoOptimizeCircuit(ctx); err != nil {
		circuitError = sanitizeAutoOptimizeError(err)
	} else {
		circuit = cs
	}

	var (
		runsResp   any
		countsResp any
		runsError  string
	)
	if runs, err := s.listAutoOptimizeRuns(ctx, autoOptimizeMaxRuns); err != nil {
		runsError = sanitizeAutoOptimizeError(err)
	} else {
		shadowRuns := []autoOptimizeRun{}
		executedRuns := []autoOptimizeRun{}
		for _, r := range runs {
			if r.Mode != autoOptimizeModeShadow && r.Mode != autoOptimizeModeAuto {
				slog.WarnContext(ctx, "unknown auto-optimize run mode in overview", "run_id", r.ID, "mode", r.Mode, "status", r.Status)
			}
			bucket, ok := autoOptimizeRunBucket(r.Status)
			if !ok {
				continue
			}
			switch bucket {
			case "shadow":
				if len(shadowRuns) < 5 {
					shadowRuns = append(shadowRuns, r)
				}
			case "executed":
				if len(executedRuns) < 5 {
					executedRuns = append(executedRuns, r)
				}
			}
		}
		runsResp = gin.H{"shadow": shadowRuns, "executed": executedRuns}
		countsResp = summarizeAutoOptimizeRuns24h(runs, now)
	}

	var (
		pendingDrafts      *int
		pendingDraftsError string
	)
	if drafts, unreadable, err := s.pendingDrafts(ctx); err != nil {
		pendingDraftsError = sanitizeAutoOptimizeError(err)
	} else {
		n := len(drafts)
		pendingDrafts = &n
		if unreadable > 0 {
			pendingDraftsError = fmt.Sprintf("%d 份草稿读取失败", unreadable)
		}
	}

	c.JSON(200, gin.H{
		"pools":                 pools,
		"pools_error":           poolsError,
		"runs":                  runsResp,
		"runs_error":            runsError,
		"counts_24h":            countsResp,
		"circuit":               circuit,
		"circuit_error":         circuitError,
		"mode":                  mode,
		"min_independent_gates": minIndep,
		"settings_error":        settingsError,
		"pending_drafts":        pendingDrafts,
		"pending_drafts_error":  pendingDraftsError,
	})
}

package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const autoOptimizeExecLockKey = "auto-optimize-exec"

func (s *Server) revokeAutoOptimizeRun(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
	if run == nil || len(run.Inverse) == 0 {
		return errors.New("这条记录没有撤销步骤")
	}
	d := &Draft{ID: "revoke-" + run.ID, Kind: "actions", Origin: DraftOriginConsole, Status: "passed", Explain: "撤销自优化 " + run.ID, CreatedAt: time.Now().UTC(), Steps: cloneDraftSteps(run.Inverse)}
	if err := s.planDraft(ctx, d, true); err != nil {
		return err
	}
	_, err := s.executeDraft(ctx, d, &execCtx{actor: c, created: map[string]int{}, tags: map[string]string{}}, draftExecOptions{
		ActorID:   c.GetInt("user_id"),
		ClientIP:  c.ClientIP(),
		RequestID: c.GetString("request_id"),
		SkipAudit: true,
	})
	return err
}

func cloneDraftSteps(in []DraftStep) []DraftStep {
	out := make([]DraftStep, len(in))
	for i, st := range in {
		st.Args = maps.Clone(st.Args)
		out[i] = st
	}
	return out
}
func autoOptimizeSanitizedSteps(steps []DraftStep) []autoOptimizeStep {
	n := min(len(steps), autoOptimizeMaxSteps)
	out := make([]autoOptimizeStep, 0, n)
	for _, st := range steps[:n] {
		args := maps.Clone(st.Args)
		if c, ok := findCap("auto_optimize", st.Action); ok {
			args = withoutSecrets(c.Params, st.Args)
		} else if c, ok := findCap("dsh", st.Action); ok {
			args = withoutSecrets(c.Params, st.Args)
		}
		out = append(out, autoOptimizeStep{Action: st.Action, Title: st.Title, Args: args, Verified: st.Verified})
	}
	return out
}
func appendAutoOptimizeReason(run *autoOptimizeRun, msg string) {
	if msg == "" {
		return
	}
	if run.Reason != "" {
		run.Reason += "；" + msg
		return
	}
	run.Reason = msg
}
func (s *Server) auditAutoOptimize(ctx context.Context, action, target, result string, detail map[string]any) error {
	if s == nil {
		slog.WarnContext(ctx, "auto-optimize audit write failed", "action", action, "target", target, "err", sanitizeReasonError(errStoreClosed))
		return errStoreClosed
	}
	st, ready := s.storeSnapshot()
	if !ready || st == nil || st.Ent == nil {
		slog.WarnContext(ctx, "auto-optimize audit write failed", "action", action, "target", target, "err", sanitizeReasonError(errStoreClosed))
		s.tasks.note("auto-optimize-audit", errStoreClosed)
		return errStoreClosed
	}
	if _, err := st.Ent.Audit.Create().SetActor(0).SetAction(action).SetTarget(target).SetResult(result).SetDetail(detail).Save(ctx); err != nil {
		slog.WarnContext(ctx, "auto-optimize audit write failed", "action", action, "target", target, "err", sanitizeReasonError(err))
		s.tasks.note("auto-optimize-audit", err)
		return err
	}
	s.tasks.note("auto-optimize-audit", nil)
	return nil
}
func (s *Server) saveBlockedRun(ctx context.Context, run *autoOptimizeRun, reason string) error {
	now := time.Now().UTC()
	safeReason := sanitizeReasonText(reason)
	run.Status, run.Reason, run.FinishedAt = autoOptimizeStatusBlocked, safeReason, &now
	if auditErr := s.auditAutoOptimize(ctx, "auto_optimize.blocked", run.ID, autoOptimizeStatusBlocked, map[string]any{"trace_id": run.TraceID, "draft_id": run.DraftID, "target": run.Target, "reason": safeReason}); auditErr != nil {
		appendAutoOptimizeReason(run, "审计记录写入失败："+sanitizeReasonError(auditErr))
	}
	if err := s.saveAutoOptimizeRun(ctx, run); err != nil {
		s.tasks.note("auto-optimize-save", err)
	}
	return errors.New(run.Reason)
}

type autoOptimizeOutcome struct {
	Status string
	Reason string
}

func (s *Server) runAutoOptimize(ctx context.Context, r *opsRecord, d *Draft) autoOptimizeOutcome {
	if s == nil || d == nil {
		return autoOptimizeOutcome{}
	}
	traceID := firstNonEmpty(d.TraceID, taskTrace(ctx))
	if r != nil && r.TraceID != "" {
		traceID = r.TraceID
	}
	run := &autoOptimizeRun{ID: randomHex(8), Mode: autoOptimizeModeAuto, DraftID: d.ID, Origin: string(d.Origin), Explain: d.Explain, Steps: autoOptimizeSanitizedSteps(d.Steps), TraceID: traceID, CreatedAt: time.Now().UTC()}
	cfg, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		stageErr := s.saveBlockedRun(ctx, run, "读不到自优化设置："+sanitizeReasonError(err))
		operationStage(ctx, "auto_optimize.execute", "draft", d.ID, "mode", "unknown")(stageErr)
		return autoOptimizeOutcome{Status: autoOptimizeStatusBlocked, Reason: run.Reason}
	}
	if cfg.Mode == autoOptimizeModeOff {
		return autoOptimizeOutcome{Status: "pending", Reason: "自优化已关闭，等待管理员确认"}
	}
	run.Mode = cfg.Mode
	opName := "auto_optimize.execute"
	if cfg.Mode == autoOptimizeModeShadow {
		opName = "auto_optimize.shadow"
	}
	var stageErr error
	var outcome autoOptimizeOutcome
	finish := operationStage(ctx, opName, "draft", d.ID, "mode", cfg.Mode, "auto_run_id", d.AutoRunID)
	defer func() { finish(stageErr) }()
	block := func(reason string) {
		stageErr = s.saveBlockedRun(ctx, run, reason)
		outcome = autoOptimizeOutcome{Status: autoOptimizeStatusBlocked, Reason: run.Reason}
	}
	target, err := s.precheckAutoOptimize(ctx, d)
	if err != nil {
		block(sanitizeReasonError(err))
		return outcome
	}
	run.Target = target
	// 额度检查、撤销快照、执行与结果入账在独立锁内串行；勿用 autoOptimizeLockKey 以免与 recordAutoOptimizeOutcome 嵌套死锁。
	lockErr := s.Store.Lock.Do(ctx, autoOptimizeExecLockKey, func(lockCtx context.Context) error {
		if err := s.autoOptimizeQuotaCheck(lockCtx, run.Target, time.Now().UTC()); err != nil {
			var blk *autoOptimizeBlock
			if errors.As(err, &blk) {
				block(sanitizeReasonText(blk.Reason))
			} else {
				block("自优化额度检查失败：" + sanitizeReasonError(err))
			}
			return nil
		}
		inverse, dryInverse, adoptions, err := s.buildAutoOptimizeInverse(lockCtx, run.ID, d.Steps)
		if err != nil {
			block(sanitizeReasonError(err))
			return nil
		}
		if err := s.validateAutoOptimizeInverse(lockCtx, dryInverse); err != nil {
			block("撤销步骤试运行失败：" + sanitizeReasonError(err))
			return nil
		}
		run.Inverse = inverse
		if cfg.Mode == autoOptimizeModeShadow {
			fin := time.Now().UTC()
			run.Status, run.Reason, run.FinishedAt = autoOptimizeStatusShadowRecorded, "影子模式仅记录，未执行", &fin
			if auditErr := s.auditAutoOptimize(lockCtx, "auto_optimize.shadow", run.ID, "ok", map[string]any{"trace_id": traceID, "draft_id": d.ID, "target": run.Target}); auditErr != nil {
				appendAutoOptimizeReason(run, "审计记录写入失败："+sanitizeReasonError(auditErr))
			}
			if stageErr = s.saveAutoOptimizeRun(lockCtx, run); stageErr != nil {
				outcome = autoOptimizeOutcome{Status: "unknown", Reason: "保存影子记录失败：" + sanitizeReasonError(stageErr)}
				return stageErr
			}
			outcome = autoOptimizeOutcome{Status: autoOptimizeStatusShadowRecorded, Reason: run.Reason}
			return nil
		}
		applyingKey := draftApplying + d.ID
		if acquired, err := s.Store.KV.SetNX(lockCtx, applyingKey, "auto", 30*time.Minute); err != nil || !acquired {
			block("管理员正在处理这份草稿")
			return nil
		}
		defer s.releaseDraftApplying(lockCtx, d.ID, applyingKey)
		actor, err := s.systemActor(lockCtx)
		if err != nil {
			block("找不到可用的管理员身份：" + sanitizeReasonError(err))
			return nil
		}
		execOnce := func(execContext context.Context) (draftExecResult, error) {
			return s.executeDraft(execContext, d, &execCtx{actor: actor, created: map[string]int{}, tags: map[string]string{}}, draftExecOptions{
				RequireUndo: true,
				ActorID:     0,
				RequestID:   traceID,
				SkipOpsMark: true,
			})
		}
		var res draftExecResult
		var execErr error
		if jobOf(lockCtx) == nil {
			// retestEdgeDraft 对 active 候选晋升与 edge.enable 需要 JobRun 跑节点实测。
			jobID := "auto:" + run.ID
			done := make(chan struct{})
			s.jobs.StartWith(jobSpec{ID: jobID, Kind: "action", Title: "自优化自动执行 " + run.ID, Trace: traceID, Hidden: true},
				func(jCtx context.Context, jr JobRun) (map[string]any, error) {
					defer close(done)
					jCtx = context.WithValue(withTrace(jCtx, traceID), jobCtxKey{}, &jr)
					res, execErr = execOnce(jCtx)
					return nil, execErr
				})
			stopCancel := context.AfterFunc(lockCtx, func() { _ = s.jobs.Cancel(jobViewer{admin: true}, jobID) })
			<-done
			stopCancel()
		} else {
			res, execErr = execOnce(lockCtx)
		}
		stageErr = s.classifyAutoOptimizeResult(lockCtx, run, res, execErr, traceID, d.ID, d.Steps)
		if run.Status == autoOptimizeStatusApplied && len(adoptions) > 0 {
			if adoptErr := s.saveAutoOptimizeAdoptions(lockCtx, run, adoptions); adoptErr != nil {
				appendAutoOptimizeReason(run, "采纳记录写入失败："+sanitizeReasonError(adoptErr))
				if stageErr == nil {
					stageErr = adoptErr
				}
				s.tasks.note("auto-optimize-adoption-save", adoptErr)
			}
		}
		outcome = autoOptimizeOutcome{Status: run.Status, Reason: run.Reason}
		if outErr := s.recordAutoOptimizeOutcome(lockCtx, run); outErr != nil {
			s.tasks.note("auto-optimize-outcome", outErr)
			appendAutoOptimizeReason(run, "记录自优化结果失败："+sanitizeReasonError(outErr))
			outcome.Reason = run.Reason
			return outErr
		}
		return nil
	})
	if lockErr != nil {
		if stageErr == nil {
			stageErr = lockErr
			s.tasks.note("auto-optimize-exec", lockErr)
		}
		if outcome.Status == "" {
			outcome = autoOptimizeOutcome{Status: "unknown", Reason: "获取自优化执行锁失败：" + sanitizeReasonError(lockErr)}
		}
	}
	return outcome
}

func (s *Server) precheckAutoOptimize(ctx context.Context, d *Draft) (string, error) {
	if strings.TrimSpace(d.AutoRunID) == "" {
		return "", errors.New("草稿没有自优化授权")
	}
	if len(d.Steps) == 0 {
		return "", errors.New("草稿没有可执行步骤")
	}
	if len(d.Steps) > autoOptimizeMaxSteps {
		return "", fmt.Errorf("超过 %d 步（共 %d 步）", autoOptimizeMaxSteps, len(d.Steps))
	}
	for _, st := range d.Steps {
		if !containsStr(autoOptimizeAutoApply, st.Action) {
			return "", errors.New("含只能人工确认的动作：" + firstNonEmpty(st.Title, st.Action))
		}
	}
	target, err := autoOptimizeDraftTarget(d.Steps)
	if err != nil {
		return "", err
	}
	return target, s.checkAutoOptimizeOnlyAdd(ctx, d.Steps)
}

func (s *Server) classifyAutoOptimizeResult(ctx context.Context, run *autoOptimizeRun, res draftExecResult, execErr error, traceID, draftID string, steps []DraftStep) error {
	fin := time.Now().UTC()
	run.FinishedAt = &fin
	if execErr == nil {
		if len(steps) > 0 {
			run.Steps = autoOptimizeSanitizedSteps(steps)
		}
		reason := firstNonEmpty(res.RejudgeNote, "已自动执行，复测通过")
		if res.AuditError != "" {
			reason += "；" + res.AuditError
		}
		run.Status, run.Reason = autoOptimizeStatusApplied, sanitizeReasonText(reason)
		if auditErr := s.auditAutoOptimize(ctx, "auto_optimize.apply", run.ID, "ok", map[string]any{"trace_id": traceID, "draft_id": draftID, "target": run.Target}); auditErr != nil {
			appendAutoOptimizeReason(run, "审计记录写入失败："+sanitizeReasonError(auditErr))
		}
		return nil
	}
	action, result := "auto_optimize.rollback", autoOptimizeStatusRolledBack
	var de *draftExecError
	if errors.As(execErr, &de) {
		run.Reason = sanitizeReasonText(de.Message)
		switch {
		case de.Code == "draft_blocked":
			run.Status, action, result = autoOptimizeStatusBlocked, "auto_optimize.blocked", autoOptimizeStatusBlocked
		case de.Extra["ops_status"] == "rollback_failed":
			run.Status, result = autoOptimizeStatusRollbackFailed, autoOptimizeStatusRollbackFailed
		case de.Extra["ops_status"] == "rolled_back":
			run.Status = autoOptimizeStatusRolledBack
		default:
			if rf, _ := de.Extra["rollback_failed"].(bool); rf {
				run.Status, result = autoOptimizeStatusRollbackFailed, autoOptimizeStatusRollbackFailed
			}
		}
	} else {
		run.Status, run.Reason = autoOptimizeStatusRolledBack, sanitizeReasonError(execErr)
	}
	if auditErr := s.auditAutoOptimize(ctx, action, run.ID, result, map[string]any{"trace_id": traceID, "draft_id": draftID, "target": run.Target, "reason": run.Reason}); auditErr != nil {
		appendAutoOptimizeReason(run, "审计记录写入失败："+sanitizeReasonError(auditErr))
	}
	return execErr
}

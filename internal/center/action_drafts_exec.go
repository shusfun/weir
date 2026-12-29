package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

type draftExecOptions struct {
	Edits       map[string]map[string]any // 确认窗改的字段；自动执行为 nil
	Commit      func() bool               // HTTP 包装传 func() bool { return jobCommit(c) }；nil 视为 jobCommitCtx(ctx)
	RequireUndo bool                      // true：任一步 exec 返回 undo==nil（含 capb.Last）即按失败倒序撤回，Code=draft_failed，Stage=exec，Message 写「第 N 步（标题）没有撤回办法，自动执行不允许」
	ActorID     int                       // 审计操作者；0 表示系统（审计 SetActor(0)，detail 加 "actor_type":"system"）
	ClientIP    string
	RequestID   string
	SkipAudit   bool // 由调用方写专属审计（如 auto_optimize.revoke），跳过默认的 ai.apply 审计
	SkipOpsMark bool // 由调用方统一回写 ops 记录（如 runAutoOptimize 返回结果交由 ops_auto 回写）
}

type draftExecResult struct {
	Applied     int
	Outputs     []map[string]any
	Nodes       []int
	Gates       []int
	OpsStatus   string // "" | applied | rolled_back | rollback_failed | blocked
	RejudgeNote string
	AuditError  string
}

type draftExecError struct {
	Status  int
	Code    string // draft_stale | draft_version_unavailable | draft_invalid | draft_blocked | draft_failed | draft_retest_failed | invalid_edit | invalid_draft_origin | job_cancelled
	Message string
	Stage   string // stale | edit | plan | rejudge | exec | rollback | retest | commit
	Extra   map[string]any
}

func (e *draftExecError) Error() string { return e.Code + ": " + e.Message }

func rollbackDraftUndo(ctx context.Context, draftID, reason string, undo []func(context.Context) error) []string {
	// 撤回不跟着取消与时限：前面的步骤必须撤干净
	bg := context.WithoutCancel(ctx)
	var failed []string
	finish := operationStage(bg, "draft.rollback",
		"draft", draftID,
		"reason", reason,
		"failed", stageValue(func() slog.Value { return slog.IntValue(len(failed)) }),
	)
	for j := len(undo) - 1; j >= 0; j-- {
		if undo[j] != nil {
			if e := undo[j](bg); e != nil {
				failed = append(failed, e.Error())
			}
		}
	}
	var rbErr error
	if len(failed) > 0 {
		rbErr = errors.New(strings.Join(failed, "；"))
	}
	finish(rbErr)
	return failed
}

// executeDraft 是确认窗与自动执行共用的草稿执行内核：
// 不读写 HTTP 请求/响应，只经 execCtx 把 actor 传给各能力处理函数。
func (s *Server) executeDraft(ctx context.Context, d *Draft, x *execCtx, opt draftExecOptions) (draftExecResult, error) {
	stage := "stale"
	opsStatus := ""
	var res draftExecResult
	var retErr error
	draftID, origin, stepCount := "", "", 0
	if d != nil {
		draftID = d.ID
		origin = string(d.Origin)
		stepCount = len(d.Steps)
	}
	finish := operationStage(ctx, "draft.apply",
		"draft", draftID,
		"origin", origin,
		"steps", stepCount,
		"stage", stageValue(func() slog.Value { return slog.StringValue(stage) }),
		"ops_status", stageValue(func() slog.Value { return slog.StringValue(opsStatus) }),
	)
	defer func() { finish(retErr) }()

	if d == nil {
		stage = "plan"
		retErr = &draftExecError{Status: 422, Code: "invalid_draft_origin", Message: "草稿来源无效或已失效，请重新生成", Stage: "plan"}
		return res, retErr
	}
	policy, err := draftPolicy(d.Origin)
	if err != nil {
		stage = "plan"
		retErr = &draftExecError{Status: 422, Code: "invalid_draft_origin", Message: "草稿来源无效或已失效，请重新生成", Stage: "plan"}
		return res, retErr
	}
	if x == nil {
		x = &execCtx{created: map[string]int{}, tags: map[string]string{}}
	}
	jobTitle(ctx, fmt.Sprintf("确认 dsh 草稿（%d 步）", len(d.Steps)))
	before := d.Versions
	// 先只读一遍引用对象的版本：数据已被改动就直接拒绝，不在旧数据上再跑一次实测。
	quick := newPlanCtx(policy.CapScope)
	quickOrder, orderErr := s.resolveDraftTopoOrder(policy.CapScope, d.Steps)
	if orderErr != nil {
		for i := range d.Steps {
			quickOrder = append(quickOrder, i)
		}
	}
	for _, i := range quickOrder {
		st := d.Steps[i]
		if capb, ok := s.findCap(policy.CapScope, st.Action); ok {
			// 探测失败会在随后的版本比对中按已改动拒绝，此处仅记调试日志。
			if err := s.checkArgs(ctx, quick, capb.Params, st.Args); err != nil {
				slog.DebugContext(ctx, "draft version probe skipped", "draft", d.ID, "action", st.Action, "err", redact(err.Error()))
			}
			if st.As != "" {
				quick.refs[st.As] = capb.Object
			}
		}
	}
	versionUnavailable := func(key string, err error) (draftExecResult, error) {
		reason := sanitizeReasonError(err)
		slog.WarnContext(ctx, "read draft dependency version failed", "draft", d.ID, "key", key, "err", reason)
		retErr = &draftExecError{Status: 503, Code: "draft_version_unavailable", Message: "读取草稿依赖版本失败（" + key + "）：" + reason, Stage: "stale"}
		return res, retErr
	}
	for k := range before {
		if k == workerPolicyKey {
			profile, _, err := s.workerPolicy(ctx)
			if err != nil {
				return versionUnavailable(k, err)
			}
			quick.versions[k] = profile.Revision
		}
		if id, ok := strings.CutPrefix(k, "protection-action:"); ok {
			row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(protectionActionKind), resource.KeyEQ(id)).Only(ctx)
			if ent.IsNotFound(err) {
				continue
			}
			if err != nil {
				return versionUnavailable(k, err)
			}
			var action protectionAction
			if err := decodeStrict(row.Data, &action); err != nil {
				return versionUnavailable(k, err)
			}
			rev, revErr := protectionActionRevision(action)
			if revErr != nil {
				return versionUnavailable(k, revErr)
			}
			quick.versions[k] = rev
		}
		if k == protectionPolicyKey {
			profile, _, err := s.protectionPolicy(ctx)
			if err != nil {
				return versionUnavailable(k, err)
			}
			quick.versions[k] = profile.Revision
		}
		if k == accountPolicyKey {
			profile, err := s.accountPolicy(ctx)
			if err != nil {
				return versionUnavailable(k, err)
			}
			quick.versions[k] = profile.Revision
		}
		if k == "ai-profile" {
			profile, err := s.aiProfile(ctx)
			if err != nil {
				return versionUnavailable(k, err)
			}
			quick.versions[k] = profile.Revision
		}
		if name, ok := strings.CutPrefix(k, "driver:"); ok {
			rev, revErr := driverVersion(ctx, s, name)
			if revErr != nil {
				return versionUnavailable(k, revErr)
			}
			quick.versions[k] = rev
		}
	}
	for k, v := range before {
		if quick.versions[k] != v {
			s.recordDraft(ctx, d, draftFailed, "草稿依据的数据已被改动，要重新生成", nil, nil)
			retErr = &draftExecError{Status: 409, Code: "draft_stale", Message: "草稿依据的数据已被改动，请让 dsh 重新生成", Stage: "stale"}
			return res, retErr
		}
	}
	stage = "edit"
	for idx, fields := range opt.Edits {
		i, err := strconv.Atoi(idx)
		if err != nil || i < 0 || i >= len(d.Steps) {
			retErr = &draftExecError{Status: 400, Code: "invalid_edit", Message: "invalid_edit", Stage: "edit"}
			return res, retErr
		}
		st := &d.Steps[i]
		for k, v := range fields {
			if key, ok := strings.CutPrefix(k, "set."); ok {
				set, _ := st.Args["set"].(map[string]any)
				if set == nil {
					set = map[string]any{}
				}
				set[key] = v
				st.Args["set"] = set
			} else {
				st.Args[k] = v
			}
			st.Edited = append(st.Edited, k)
		}
	}
	stage = "plan"
	jobStep(ctx, "正在按确认时的数据重新试运行", 0)
	if err := s.planDraft(ctx, d, true); err != nil {
		slog.Warn("draft rejected at confirm", "trace", opt.RequestID, "draft", d.ID, "err", redact(err.Error()))
		s.recordDraft(ctx, d, draftFailed, err.Error(), nil, nil)
		retErr = &draftExecError{Status: 422, Code: draftFailureCode(err, "draft_invalid"), Message: err.Error(), Stage: "plan"}
		return res, retErr
	}
	stage = "stale"
	for k, v := range before {
		if d.Versions[k] != v {
			s.recordDraft(ctx, d, draftFailed, "草稿依据的数据已被改动，要重新生成", nil, nil)
			retErr = &draftExecError{Status: 409, Code: "draft_stale", Message: "草稿依据的数据已被改动，请让 dsh 重新生成", Stage: "stale"}
			return res, retErr
		}
	}
	judged := policy.NeedsLayaRejudge
	rejudgeNote := ""
	if judged {
		stage = "rejudge"
		var blocked bool
		rejudgeNote, blocked = s.rejudgeOpsDraft(ctx, d)
		if blocked {
			d.OpsStatus = "blocked"
			opsStatus = d.OpsStatus
			// 保存失败不影响本次拦下结果，但控制台可能看不到 blocked 标记。
			if err := s.saveDraft(ctx, d); err != nil {
				slog.WarnContext(ctx, "draft blocked status not saved", "draft", d.ID, "err", redact(err.Error()))
			}
			if !opt.SkipOpsMark {
				s.markOpsRecord(ctx, d, "blocked", rejudgeNote)
			}
			retErr = &draftExecError{Status: 409, Code: "draft_blocked", Message: rejudgeNote, Stage: "rejudge", Extra: map[string]any{"ops_status": "blocked"}}
			return res, retErr
		}
	}
	stage = "plan"
	execOrder, err := s.resolveDraftTopoOrder(policy.CapScope, d.Steps)
	if err != nil {
		s.recordDraft(ctx, d, draftFailed, err.Error(), nil, nil)
		retErr = &draftExecError{Status: 422, Code: draftFailureCode(err, "draft_invalid"), Message: err.Error(), Stage: "plan"}
		return res, retErr
	}
	// 开始执行后不再接受取消：做了一半的步骤要么做完，要么按失败撤回
	stage = "commit"
	commit := opt.Commit
	if commit == nil {
		commit = func() bool { return jobCommitCtx(ctx) }
	}
	if !commit() {
		retErr = &draftExecError{Status: 409, Code: "job_cancelled", Message: "已取消，没有保存任何改动", Stage: "commit"}
		return res, retErr
	}
	stage = "exec"
	var undo []func(context.Context) error
	var kept []string // 已执行、没有撤回办法的步骤（如开始下载内核、重启内核）
	for pos, idx := range execOrder {
		st := &d.Steps[idx]
		capb, _ := s.findCap(policy.CapScope, st.Action)
		prefix := fmt.Sprintf("第 %d/%d 步（%s）· ", pos+1, len(d.Steps), st.Title)
		jobStep(ctx, prefix+"正在执行", 0)
		if opt.RequireUndo && capb.Last {
			failed := rollbackDraftUndo(ctx, d.ID, "missing_undo", undo)
			retErr = &draftExecError{Status: 422, Code: "draft_failed", Message: fmt.Sprintf("第 %d 步（%s）不能撤回，自动执行不允许；本步没有执行", idx+1, st.Title), Stage: "exec", Extra: map[string]any{"rollback_failed": len(failed) > 0}}
			s.recordDraft(context.WithoutCancel(ctx), d, draftFailed, retErr.Error(), nil, nil)
			return res, retErr
		}
		// 步骤经确认者的请求调用处理函数（invoke）：它报告的步骤也带上是第几步
		var origReq *http.Request
		if x.actor != nil && x.actor.Request != nil {
			origReq = x.actor.Request
			x.actor.Request = origReq.WithContext(jobPrefix(origReq.Context(), prefix))
		}
		u, err := capb.exec(jobPrefix(ctx, prefix), s, x, st)
		if origReq != nil {
			x.actor.Request = origReq
		}
		if err != nil {
			failed := rollbackDraftUndo(ctx, d.ID, "exec_failed", undo)
			msg := fmt.Sprintf("第 %d 步（%s）失败：%v。前面的步骤已撤回，草稿没有生效。", idx+1, st.Title, err)
			if len(kept) > 0 {
				msg = fmt.Sprintf("第 %d 步（%s）失败：%v。前面能撤回的步骤已撤回；以下步骤已经执行、无法撤回：%s。", idx+1, st.Title, err, strings.Join(kept, "、"))
			}
			if len(failed) > 0 {
				msg += "撤回时出错：" + strings.Join(failed, "；")
			}
			slog.Warn("draft failed", "trace", opt.RequestID, "draft", d.ID, "step", idx+1, "action", st.Action, "err", redact(msg))
			s.recordDraft(context.WithoutCancel(ctx), d, draftFailed, msg, nil, nil)
			retErr = &draftExecError{Status: 422, Code: draftFailureCode(err, "draft_failed"), Message: msg, Stage: "exec", Extra: map[string]any{"rollback_failed": len(failed) > 0}}
			return res, retErr
		}
		if opt.RequireUndo && u == nil {
			failed := rollbackDraftUndo(ctx, d.ID, "missing_undo", undo)
			msg := fmt.Sprintf("第 %d 步（%s）已执行但没有撤回办法，自动执行不允许；前面的步骤已撤回，本步无法撤回", idx+1, st.Title)
			if len(kept) > 0 {
				msg += "。以下步骤已经执行、无法撤回：" + strings.Join(kept, "、")
			}
			if len(failed) > 0 {
				msg += "。撤回时出错：" + strings.Join(failed, "；")
			}
			slog.Warn("draft failed", "trace", opt.RequestID, "draft", d.ID, "step", idx+1, "action", st.Action, "err", redact(msg))
			s.recordDraft(context.WithoutCancel(ctx), d, draftFailed, msg, nil, nil)
			retErr = &draftExecError{Status: 422, Code: "draft_failed", Message: msg, Stage: "exec", Extra: map[string]any{"rollback_failed": true}}
			return res, retErr
		}
		if u == nil && !capb.Last {
			kept = append(kept, st.Title)
		}
		undo = append(undo, u)
	}
	// 删除失败不影响已生效步骤；草稿会在 1 小时 TTL 后过期，但期间可能再次弹出确认窗。
	if err := s.Store.KV.Del(ctx, draftPrefix+d.ID); err != nil {
		slog.WarnContext(ctx, "draft key not deleted after apply", "draft", d.ID, "err", redact(err.Error()))
	}
	s.notifyConsole("drafts", "")
	steps := make([]map[string]any, 0, len(d.Steps))
	for _, st := range d.Steps {
		capb, _ := s.findCap(policy.CapScope, st.Action)
		steps = append(steps, map[string]any{"action": st.Action, "title": st.Title, "args": withoutSecrets(capb.Params, st.Args), "edited": st.Edited})
	}
	if judged {
		stage = "retest"
		reason, blocked := s.retestOpsDraft(ctx, d)
		if blocked {
			stage = "rollback"
			bg := context.WithoutCancel(ctx)
			failed := rollbackDraftUndo(ctx, d.ID, "retest_failed", undo)
			d.OpsStatus = "rolled_back"
			msg := "执行后复测没有改善，已回退：" + reason
			if rejudgeNote != "" {
				msg = rejudgeNote + "；" + msg
			}
			if len(kept) > 0 {
				msg += "。无法撤回：" + strings.Join(kept, "、")
			}
			if len(failed) > 0 {
				d.OpsStatus = "rollback_failed"
				msg = "执行后复测未通过，回退未完成：" + reason + "。" + strings.Join(failed, "；")
				if rejudgeNote != "" {
					msg = rejudgeNote + "；" + msg
				}
			}
			opsStatus = d.OpsStatus
			s.recordDraft(bg, d, draftFailed, msg, nil, nil)
			if !opt.SkipOpsMark {
				s.markOpsRecord(bg, d, d.OpsStatus, msg)
			}
			retErr = &draftExecError{Status: 422, Code: "draft_retest_failed", Message: msg, Stage: "retest", Extra: map[string]any{"ops_status": d.OpsStatus}}
			return res, retErr
		}
		d.OpsStatus = "applied"
		opsStatus = d.OpsStatus
		appliedNote := "已执行，复测有改善"
		if rejudgeNote != "" {
			appliedNote = rejudgeNote + "；" + appliedNote
		}
		if !opt.SkipOpsMark {
			s.markOpsRecord(ctx, d, "applied", appliedNote)
		}
	}
	stage = "done"
	auditDetail := map[string]any{"origin": string(d.Origin), "explain": d.Explain, "steps": steps, "trace_id": taskTrace(ctx), "request_id": opt.RequestID}
	if rejudgeNote != "" {
		auditDetail["rejudge_note"] = rejudgeNote
	}
	if opt.ActorID == 0 {
		auditDetail["actor_type"] = "system"
	}
	// 改动此时已生效，审计写入失败不上抛为失败以免误导；经 AuditError 返回给 HTTP 响应与自动执行记录。
	var auditError string
	if !opt.SkipAudit {
		if _, err := s.Store.Ent.Audit.Create().SetActor(opt.ActorID).SetAction("ai.apply").SetTarget("dsh 草稿 · 管理员确认 " + d.ID).SetResult("ok").SetIP(opt.ClientIP).
			SetDetail(auditDetail).Save(ctx); err != nil {
			slog.ErrorContext(ctx, "draft apply audit not saved", "draft", d.ID, "err", redact(err.Error()))
			auditError = "审计记录写入失败：" + redact(err.Error())
		}
	}
	s.recordDraft(ctx, d, draftApplied, "", x.nodes, x.gates)
	res = draftExecResult{
		Applied:     len(d.Steps),
		Outputs:     x.outputs,
		Nodes:       x.nodes,
		Gates:       x.gates,
		OpsStatus:   d.OpsStatus,
		RejudgeNote: rejudgeNote,
		AuditError:  auditError,
	}
	return res, nil
}

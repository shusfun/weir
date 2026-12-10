package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

// 草稿：dsh 提交 → 后端用手动操作的同一套校验试运行（不改数据）→ 不通过把原因原样交回 dsh，不打扰管理员；
// 通过则保存，控制台弹出 Weir 自己的通用确认窗。一份草稿可以有多步，后面的步骤用 "$名字" 引用前面新建的对象；
// 一次确认、整体生效，任一步失败已执行的步骤倒序撤回。草稿记下所依据的数据版本，1 小时未处理自动作废。

var refNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,23}$`)

// submitActionDraft 校验并试运行一份草稿；不通过返回原因，通过后保存等管理员确认。
func (s *Server) submitActionDraft(ctx context.Context, source, explain string, steps []DraftStep) (*Draft, error) {
	if ctx.Value(automaticDraftKey{}) != nil {
		if _, enabled := s.automaticAI(ctx); !enabled {
			return nil, errors.New("自动运维已关闭")
		}
	}
	explain = strings.TrimSpace(explain)
	if explain == "" || len(explain) > 2000 {
		return nil, errors.New("explain 必须是一句不超过 2000 字的说明")
	}
	if len(steps) == 0 || len(steps) > maxDraftSteps {
		return nil, fmt.Errorf("一份草稿要有 1 到 %d 步", maxDraftSteps)
	}
	d := &Draft{ID: randomToken(12), Kind: "actions", Source: source, Explain: explain, CreatedAt: time.Now().UTC(), Steps: steps, TraceID: taskTrace(ctx)}
	if source == "dsh" {
		_, d.Drawer, _ = s.activeContext(ctx)
	}
	if existing, err := s.existingProtectionReceipt(ctx, d); err != nil {
		return nil, err
	} else if existing {
		return d, nil
	}
	if err := s.planDraft(ctx, d, false); err != nil {
		return nil, err
	}
	if applied, err := s.tryAutomaticProtection(ctx, d); err != nil {
		return nil, err
	} else if applied {
		return d, nil
	}
	if ctx.Value(automaticDraftKey{}) != nil {
		if _, enabled := s.automaticAI(ctx); !enabled {
			return nil, errors.New("自动运维已关闭")
		}
	}
	d.Status = "passed"
	if err := s.saveDraft(ctx, d); err != nil {
		return nil, err
	}
	for _, st := range d.Steps {
		if st.Action == "defense.block" {
			s.markEvent(ctx, intArg(st.Args, "event_id"), "drafted", "")
		}
	}
	_, _ = s.Store.Ent.Audit.Create().SetAction("ai.draft").SetTarget(source + " " + d.ID).SetResult("passed").SetDetail(map[string]any{"trace_id": taskTrace(ctx)}).Save(ctx)
	s.recordDraft(ctx, d, draftPending, "", nil, nil)
	return d, nil
}

// maxDraftSteps 是一份草稿的步数上限：够从建节点、开用户、分配到建链接一次做完。
const maxDraftSteps = 20

// planDraft 逐步校验并试运行，填好确认窗的字段与预演，记下所依据的数据版本（d.Versions）。
// confirm 为真时是管理员点确认后的重新试运行：机密参数此时已由管理员填好。
func (s *Server) planDraft(ctx context.Context, d *Draft, confirm bool) error {
	p := newPlanCtx(d.Source)
	p.confirm = confirm
	d.Danger = false
	for i := range d.Steps {
		st := &d.Steps[i]
		c, ok := findCap(d.Source, st.Action)
		if !ok || c.Kind != "draft" {
			return fmt.Errorf("第 %d 步：没有能力 %q（用 list_actions 查看可以提交的能力）", i+1, st.Action)
		}
		if c.Last && i != len(d.Steps)-1 {
			return fmt.Errorf("第 %d 步：%s 不能撤回，只能是最后一步", i+1, c.Title)
		}
		if st.Args == nil {
			st.Args = map[string]any{}
		}
		if err := s.checkArgs(ctx, p, c.Params, st.Args); err != nil {
			return fmt.Errorf("第 %d 步（%s）：%v", i+1, c.Title, err)
		}
		if st.As != "" {
			if !c.Creates {
				return fmt.Errorf("第 %d 步：%s 不新建对象，不能用 as", i+1, c.Title)
			}
			if !refNamePattern.MatchString(st.As) || p.refs[st.As] != "" {
				return fmt.Errorf("第 %d 步：as 必须是小写字母开头、不重复的名字", i+1)
			}
		}
		st.Risk, st.Preview, st.Fields = c.Risk, nil, s.fields(ctx, p, c.Params, st.Args)
		if err := c.plan(ctx, s, p, st); err != nil {
			return fmt.Errorf("第 %d 步（%s）：%v", i+1, c.Title, err)
		}
		if st.Title == "" {
			st.Title = c.Title
		}
		if st.As != "" {
			p.refs[st.As] = c.Object
			email, _ := st.Args["email"].(string)
			name, _ := st.Args["name"].(string)
			tag, _ := st.Args["tag"].(string)
			p.names[st.As] = firstNonEmpty(email, name, tag, c.Title)
		}
		d.Danger = d.Danger || c.Risk == "danger"
	}
	if draftActionPrefix("edge.")(d) {
		seen := map[int]bool{}
		for i := range d.Steps {
			if !strings.HasPrefix(d.Steps[i].Action, "edge.") {
				return errors.New("优选调整草稿只包含优选步骤，以便按入口复测和回退")
			}
			for _, id := range d.Steps[i].EdgeBefore.NodeIDs {
				if seen[id] {
					return errors.New("同一节点的一次优选调整需要独立复测")
				}
				seen[id] = true
			}
		}
		n, err := s.Store.Ent.Node.Get(ctx, intArg(d.Steps[0].Args, "node_id"))
		if err != nil {
			return err
		}
		d.GateID = n.GateID
	} else if d.Source == "analysis" {
		for _, st := range d.Steps {
			if id := intArg(st.Args, "gate_id"); id > 0 {
				d.GateID = id
				break
			}
		}
	}
	d.Versions = p.versions
	return nil
}

// applyActionDraft 以点确认的管理员身份执行。管理员可以在确认窗里改字段（edits: 步骤序号 → 字段 → 新值），
// 改过的字段做标记并重新试运行；相关数据自起草后被改动则拒绝。
func (s *Server) applyActionDraft(c *gin.Context, d *Draft) {
	var req struct {
		Edits map[string]map[string]any `json:"edits"`
	}
	_ = c.ShouldBindJSON(&req)
	// 确认时的重新试运行与执行都带上这次请求的编号：处理函数的 5xx 与下面的失败记录用同一个编号。
	ctx := withTrace(c.Request.Context(), c.GetString("request_id"))
	jobTitle(ctx, fmt.Sprintf("确认 dsh 草稿（%d 步）", len(d.Steps)))
	before := d.Versions
	// 先只读一遍引用对象的版本：数据已被改动就直接拒绝，不在旧数据上再跑一次实测。
	quick := newPlanCtx(d.Source)
	for _, st := range d.Steps {
		if capb, ok := findCap(d.Source, st.Action); ok {
			_ = s.checkArgs(ctx, quick, capb.Params, st.Args)
		}
		if st.As != "" {
			if capb, ok := findCap(d.Source, st.Action); ok {
				quick.refs[st.As] = capb.Object
			}
		}
	}
	for k := range before {
		if k == workerPolicyKey {
			profile, _, err := s.workerPolicy(ctx)
			if err == nil {
				quick.versions[k] = profile.Revision
			}
		}
		if id, ok := strings.CutPrefix(k, "protection-action:"); ok {
			row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(protectionActionKind), resource.KeyEQ(id)).Only(ctx)
			if err == nil {
				var action protectionAction
				if decodeStrict(row.Data, &action) == nil {
					quick.versions[k] = protectionActionRevision(action)
				}
			}
		}
		if k == protectionPolicyKey {
			profile, _, err := s.protectionPolicy(ctx)
			if err == nil {
				quick.versions[k] = profile.Revision
			}
		}
		if k == accountPolicyKey {
			profile, err := s.accountPolicy(ctx)
			if err == nil {
				quick.versions[k] = profile.Revision
			}
		}
		if k == "ai-profile" {
			profile, err := s.aiProfile(ctx)
			if err == nil {
				quick.versions[k] = profile.Revision
			}
		}
		if name, ok := strings.CutPrefix(k, "driver:"); ok {
			quick.versions[k] = driverVersion(ctx, s, name)
		}
	}
	for k, v := range before {
		if quick.versions[k] != v {
			s.recordDraft(ctx, d, draftFailed, "草稿依据的数据已被改动，要重新生成", nil, nil)
			failDetail(c, 409, "draft_stale", "草稿依据的数据已被改动，请让 dsh 重新生成", nil)
			return
		}
	}
	for idx, fields := range req.Edits {
		i, err := strconv.Atoi(idx)
		if err != nil || i < 0 || i >= len(d.Steps) {
			failure(c, 400, "invalid_edit")
			return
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
	jobStep(ctx, "正在按确认时的数据重新试运行", 0)
	if err := s.planDraft(ctx, d, true); err != nil {
		slog.Warn("draft rejected at confirm", "trace", c.GetString("request_id"), "draft", d.ID, "err", redact(err.Error()))
		s.recordDraft(ctx, d, draftFailed, err.Error(), nil, nil)
		failDetail(c, 422, "draft_invalid", err.Error(), nil)
		return
	}
	for k, v := range before {
		if d.Versions[k] != v {
			s.recordDraft(ctx, d, draftFailed, "草稿依据的数据已被改动，要重新生成", nil, nil)
			failDetail(c, 409, "draft_stale", "草稿依据的数据已被改动，请让 dsh 重新生成", nil)
			return
		}
	}
	judged := d.Source == "analysis" || d.OpsStatus != "" || draftActionPrefix("edge.")(d)
	if judged {
		reason, blocked := s.rejudgeOpsDraft(ctx, d)
		if blocked {
			d.OpsStatus = "blocked"
			_ = s.saveDraft(ctx, d)
			s.markOpsRecord(ctx, d, "blocked", reason)
			failDetail(c, 409, "draft_blocked", reason, gin.H{"ops_status": "blocked"})
			return
		}
	}
	// 开始执行后不再接受取消：做了一半的步骤要么做完，要么按失败撤回
	if !jobCommit(c) {
		return
	}
	x := &execCtx{actor: c, created: map[string]int{}, tags: map[string]string{}}
	var undo []func(context.Context) error
	var kept []string // 已执行、没有撤回办法的步骤（如开始下载内核、重启内核）
	for i := range d.Steps {
		st := &d.Steps[i]
		capb, _ := findCap(d.Source, st.Action)
		prefix := fmt.Sprintf("第 %d/%d 步（%s）· ", i+1, len(d.Steps), st.Title)
		jobStep(ctx, prefix+"正在执行", 0)
		// 步骤经确认者的请求调用处理函数（invoke）：它报告的步骤也带上是第几步
		orig := c.Request
		c.Request = orig.WithContext(jobPrefix(orig.Context(), prefix))
		u, err := capb.exec(jobPrefix(ctx, prefix), s, x, st)
		c.Request = orig
		if err != nil {
			var failed []string
			// 撤回不跟着取消与时限：前面的步骤必须撤干净
			bg := context.WithoutCancel(ctx)
			for j := len(undo) - 1; j >= 0; j-- {
				if undo[j] != nil {
					if e := undo[j](bg); e != nil {
						failed = append(failed, e.Error())
					}
				}
			}
			msg := fmt.Sprintf("第 %d 步（%s）失败：%v。前面的步骤已撤回，草稿没有生效。", i+1, st.Title, err)
			if len(kept) > 0 {
				msg = fmt.Sprintf("第 %d 步（%s）失败：%v。前面能撤回的步骤已撤回；以下步骤已经执行、无法撤回：%s。", i+1, st.Title, err, strings.Join(kept, "、"))
			}
			if len(failed) > 0 {
				msg += "撤回时出错：" + strings.Join(failed, "；")
			}
			slog.Warn("draft failed", "trace", c.GetString("request_id"), "draft", d.ID, "step", i+1, "action", st.Action, "err", redact(msg))
			s.recordDraft(context.WithoutCancel(ctx), d, draftFailed, msg, nil, nil)
			failDetail(c, 422, "draft_failed", msg, nil)
			return
		}
		if u == nil && !capb.Last {
			kept = append(kept, st.Title)
		}
		undo = append(undo, u)
	}
	_ = s.Store.KV.Del(ctx, draftPrefix+d.ID)
	s.notifyConsole("drafts", "")
	steps := make([]map[string]any, 0, len(d.Steps))
	for _, st := range d.Steps {
		capb, _ := findCap(d.Source, st.Action)
		steps = append(steps, map[string]any{"action": st.Action, "title": st.Title, "args": withoutSecrets(capb.Params, st.Args), "edited": st.Edited})
	}
	if judged {
		reason, blocked := s.retestOpsDraft(ctx, d)
		if blocked {
			bg := context.WithoutCancel(ctx)
			var failed []string
			for j := len(undo) - 1; j >= 0; j-- {
				if undo[j] != nil {
					if e := undo[j](bg); e != nil {
						failed = append(failed, e.Error())
					}
				}
			}
			d.OpsStatus = "rolled_back"
			msg := "执行后复测没有改善，已回退：" + reason
			if len(kept) > 0 {
				msg += "。无法撤回：" + strings.Join(kept, "、")
			}
			if len(failed) > 0 {
				d.OpsStatus = "rollback_failed"
				msg = "执行后复测未通过，回退未完成：" + reason + "。" + strings.Join(failed, "；")
			}
			s.recordDraft(bg, d, draftFailed, msg, nil, nil)
			s.markOpsRecord(bg, d, d.OpsStatus, msg)
			failDetail(c, 422, "draft_retest_failed", msg, gin.H{"ops_status": d.OpsStatus})
			return
		}
		d.OpsStatus = "applied"
		s.markOpsRecord(ctx, d, "applied", "已执行，复测有改善")
	}
	_, _ = s.Store.Ent.Audit.Create().SetActor(c.GetInt("user_id")).SetAction("ai.apply").SetTarget("dsh 草稿 · 管理员确认 " + d.ID).SetResult("ok").SetIP(c.ClientIP()).
		SetDetail(map[string]any{"source": d.Source, "explain": d.Explain, "steps": steps, "trace_id": taskTrace(ctx), "request_id": c.GetString("request_id")}).Save(ctx)
	s.recordDraft(ctx, d, draftApplied, "", x.nodes, x.gates)
	c.JSON(200, gin.H{"applied": len(d.Steps), "outputs": x.outputs, "node_ids": x.nodes, "gate_ids": x.gates, "ops_status": d.OpsStatus})
}

package center

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// 草稿：dsh 提交 → 后端用手动操作的同一套校验试运行（不改数据）→ 不通过把原因原样交回 dsh，不打扰管理员；
// 通过则保存，控制台弹出 Weir 自己的通用确认窗。一份草稿可以有多步，后面的步骤用 "$名字" 引用前面新建的对象；
// 一次确认、整体生效，任一步失败已执行的步骤倒序撤回。草稿记下所依据的数据版本，1 小时未处理自动作废。

var refNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,23}$`)

func (s *Server) automaticDraftAllowed(ctx context.Context, origin DraftOrigin) bool {
	if origin == DraftOriginJudgeRemediation {
		d := s.dshSettings(ctx)
		return d.Enabled && d.AutoAnalyze
	}
	_, enabled := s.automaticAI(ctx)
	return enabled
}

// submitActionDraft 校验并试运行一份草稿；不通过返回原因，通过后保存等管理员确认。
// origin 必须属于六态 DraftOrigin，空值或未知值一律硬拒绝 invalid_draft_origin，绝不默认回落。
func (s *Server) submitActionDraft(ctx context.Context, origin DraftOrigin, explain string, steps []DraftStep) (*Draft, error) {
	policy, err := draftPolicy(origin)
	if err != nil {
		return nil, err
	}
	if ctx.Value(automaticDraftKey{}) != nil && !s.automaticDraftAllowed(ctx, origin) {
		return nil, errors.New("自动运维已关闭")
	}
	explain = strings.TrimSpace(explain)
	if explain == "" || len(explain) > 2000 {
		return nil, errors.New("explain 必须是一句不超过 2000 字的说明")
	}
	if len(steps) == 0 || len(steps) > maxDraftSteps {
		return nil, fmt.Errorf("一份草稿要有 1 到 %d 步", maxDraftSteps)
	}
	d := &Draft{ID: randomToken(12), Kind: "actions", Origin: origin, Explain: explain, CreatedAt: time.Now().UTC(), Steps: steps, TraceID: taskTrace(ctx)}
	var optGrant autoOptimizeGrant
	if origin == DraftOriginAutoOptimize {
		g, ok := ctx.Value(optimizeRunKey{}).(autoOptimizeGrant)
		if !ok || g.RunID == "" || !g.Until.After(time.Now()) {
			return nil, errors.New("自优化草稿只能由自动运维提交")
		}
		optGrant = g
	}
	if origin == DraftOriginAdminChat {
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
	if origin == DraftOriginAutoOptimize {
		usedKey := "optimize-run-used:" + optGrant.RunID
		acquired, err := s.Store.KV.SetNX(ctx, usedKey, d.ID, 6*time.Minute)
		if err != nil {
			return nil, err
		}
		if !acquired {
			return nil, errors.New("本次自优化授权已用过，一次运行只能提交一份草稿")
		}
		d.AutoRunID = optGrant.RunID
	} else if policy.AllowAutoApply {
		if applied, err := s.tryAutomaticProtection(ctx, d); err != nil {
			return nil, err
		} else if applied {
			return d, nil
		}
	}
	if ctx.Value(automaticDraftKey{}) != nil && !s.automaticDraftAllowed(ctx, origin) {
		return nil, errors.New("自动运维已关闭")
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
	_, _ = s.Store.Ent.Audit.Create().SetAction("ai.draft").SetTarget(string(origin) + " " + d.ID).SetResult("passed").SetDetail(map[string]any{"origin": string(origin), "trace_id": taskTrace(ctx)}).Save(ctx)
	s.recordDraft(ctx, d, draftPending, "", nil, nil)
	return d, nil
}

// maxDraftSteps 是一份草稿的步数上限：够从建节点、开用户、分配到建链接一次做完。
const maxDraftSteps = 20

// resolveDraftTopoOrder 校验全部能力存在性、as 别名定义、$alias 依赖引用与有向无环图约束，
// 显式拒绝未定义别名与循环依赖，并按确定性（原索引优先）拓扑序返回步骤下标。
func (s *Server) resolveDraftTopoOrder(capScope string, steps []DraftStep) ([]int, error) {
	caps := make([]Capability, len(steps))
	aliasDef := make(map[string]int, len(steps))
	aliasKind := make(map[string]string, len(steps))
	for i := range steps {
		st := &steps[i]
		c, ok := s.findCap(capScope, st.Action)
		if !ok || c.Kind != "draft" {
			return nil, fmt.Errorf("第 %d 步：没有能力 %q（用 list_actions 查看可以提交的能力）", i+1, st.Action)
		}
		caps[i] = c
		if st.As != "" {
			if !c.Creates {
				return nil, fmt.Errorf("第 %d 步：%s 不新建对象，不能用 as", i+1, c.Title)
			}
			if !refNamePattern.MatchString(st.As) {
				return nil, fmt.Errorf("第 %d 步：as 必须是小写字母开头的名字", i+1)
			}
			if _, dup := aliasDef[st.As]; dup {
				return nil, fmt.Errorf("第 %d 步：as 名字 $%s 重复", i+1, st.As)
			}
			aliasDef[st.As] = i
			aliasKind[st.As] = c.Object
		}
	}

	adj := make([][]int, len(steps))
	inDegree := make([]int, len(steps))
	for i := range steps {
		st := &steps[i]
		if st.Args == nil {
			continue
		}
		seenDep := map[int]bool{}
		for _, ref := range stepAliasRefs(caps[i].Params, st.Args) {
			depIdx, ok := aliasDef[ref.Alias]
			if !ok {
				return nil, fmt.Errorf("第 %d 步：引用了未定义别名 $%s", i+1, ref.Alias)
			}
			if depIdx == i {
				return nil, fmt.Errorf("第 %d 步：别名 $%s 存在循环依赖", i+1, ref.Alias)
			}
			if ref.Kind != "" && aliasKind[ref.Alias] != ref.Kind {
				return nil, fmt.Errorf("第 %d 步：$%s 是%s，这里要%s", i+1, ref.Alias, objectNames[aliasKind[ref.Alias]], objectNames[ref.Kind])
			}
			if !seenDep[depIdx] {
				seenDep[depIdx] = true
				adj[depIdx] = append(adj[depIdx], i)
				inDegree[i]++
			}
		}
	}

	order := make([]int, 0, len(steps))
	used := make([]bool, len(steps))
	for len(order) < len(steps) {
		picked := -1
		for i := range steps {
			if !used[i] && inDegree[i] == 0 {
				picked = i
				break
			}
		}
		if picked < 0 {
			return nil, errors.New("草稿步骤存在循环依赖，无法按拓扑顺序执行")
		}
		used[picked] = true
		order = append(order, picked)
		for _, nxt := range adj[picked] {
			inDegree[nxt]--
		}
	}
	for pos, idx := range order {
		if caps[idx].Last && pos != len(order)-1 {
			return nil, fmt.Errorf("第 %d 步：%s 不能撤回，只能是最后一步", idx+1, caps[idx].Title)
		}
	}
	return order, nil
}

// planDraft 按拓扑序逐步校验并试运行，填好确认窗的字段与预演，记下所依据的数据版本（d.Versions）。
// confirm 为真时是管理员点确认后的重新试运行：机密参数此时已由管理员填好。
func (s *Server) planDraft(ctx context.Context, d *Draft, confirm bool) error {
	if d == nil {
		return errInvalidDraftOrigin
	}
	policy, err := draftPolicy(d.Origin)
	if err != nil {
		return err
	}
	order, err := s.resolveDraftTopoOrder(policy.CapScope, d.Steps)
	if err != nil {
		return err
	}
	p := newPlanCtx(policy.CapScope)
	p.confirm = confirm
	d.Danger = false
	for _, i := range order {
		st := &d.Steps[i]
		c, _ := s.findCap(policy.CapScope, st.Action)
		if st.Args == nil {
			st.Args = map[string]any{}
		}
		if err := s.checkArgs(ctx, p, c.Params, st.Args); err != nil {
			return fmt.Errorf("第 %d 步（%s）：%w", i+1, c.Title, err)
		}
		st.Risk, st.Preview, st.Fields = c.Risk, nil, s.fields(ctx, p, c.Params, st.Args)
		if err := c.plan(ctx, s, p, st); err != nil {
			return fmt.Errorf("第 %d 步（%s）：%w", i+1, c.Title, err)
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
	if d.GateID == 0 {
		for _, i := range order {
			st := &d.Steps[i]
			if strings.HasPrefix(st.Action, "edge.") {
				if nid := intArg(st.Args, "node_id"); nid > 0 {
					if n, err := s.Store.Ent.Node.Get(ctx, nid); err == nil {
						d.GateID = n.GateID
						break
					}
				} else if st.EdgeBefore != nil && len(st.EdgeBefore.NodeIDs) > 0 {
					if n, err := s.Store.Ent.Node.Get(ctx, st.EdgeBefore.NodeIDs[0]); err == nil {
						d.GateID = n.GateID
						break
					}
				}
			}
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
	x := &execCtx{actor: c, created: map[string]int{}, tags: map[string]string{}}
	res, err := s.executeDraft(ctx, d, x, draftExecOptions{
		Edits:     req.Edits,
		Commit:    func() bool { return jobCommit(c) },
		ActorID:   c.GetInt("user_id"),
		ClientIP:  c.ClientIP(),
		RequestID: c.GetString("request_id"),
	})
	if err != nil {
		if c.Writer.Written() {
			return
		}
		var e *draftExecError
		if errors.As(err, &e) {
			if e.Code == "invalid_edit" {
				failure(c, 400, "invalid_edit")
				return
			}
			failDetail(c, e.Status, e.Code, e.Message, gin.H(e.Extra))
			return
		}
		failDetail(c, 422, "draft_failed", err.Error(), nil)
		return
	}
	resp := gin.H{"applied": res.Applied, "outputs": res.Outputs, "node_ids": res.Nodes, "gate_ids": res.Gates, "ops_status": res.OpsStatus}
	if res.AuditError != "" {
		resp["audit_error"] = res.AuditError
	}
	c.JSON(200, resp)
}

func draftFailureCode(err error, fallback string) string {
	var ge *edgeGuardError
	if errors.As(err, &ge) && ge.Code != "" {
		return ge.Code
	}
	return fallback
}

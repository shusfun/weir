package center

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func mergedAIDomains() []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(aiDomains())+len(aiLoginDomains()))
	for _, group := range [][]string{aiDomains(), aiLoginDomains()} {
		for _, d := range group {
			d = strings.ToLower(strings.TrimSpace(d))
			if d == "" || seen[d] {
				continue
			}
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func uniqueInts(in []int) []int {
	seen := make(map[int]bool, len(in))
	out := make([]int, 0, len(in))
	for _, id := range in {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

type scenarioApplyError struct {
	status int
	code   string
	detail string
}

func (e *scenarioApplyError) Error() string { return e.code + ": " + e.detail }

func (s *Server) applyScenario(c *gin.Context) {
	target, _, ok := s.resolveScenarioTarget(c)
	if !ok {
		return
	}
	var req contracts.ScenarioApplyRequest
	if !bind(c, &req) {
		return
	}
	ctx := WithRevisionCause(c.Request.Context(), "scenario.apply", c.GetInt("user_id"))

	plan, err := s.validateScenarioPlan(ctx, req)
	if err != nil {
		var se *scenarioApplyError
		if errors.As(err, &se) {
			failDetail(c, se.status, se.code, se.detail, nil)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}

	if dryRun(c, dryResult{Preview: plan.preview}) {
		return
	}

	applied, err := s.commitScenarioPlan(ctx, target.ID, c.GetInt("user_id"), c.ClientIP(), traceDetail(c), plan)
	if err != nil {
		var se *scenarioApplyError
		if errors.As(err, &se) {
			failDetail(c, se.status, se.code, se.detail, nil)
			return
		}
		failInternal(c, 500, "update_failed", err)
		return
	}
	if _, err := s.refreshGroupInheritance(ctx, target.ID); err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, contracts.ScenarioApplyResult{
		OK:             true,
		AppliedChanges: applied,
	})
}

type validatedScenarioPlan struct {
	aiExit        *ent.Exit
	aiMembers     []string
	dailyMembers  []string
	directDomains []string
	directBypass  bool
	preview       []string
}

func (s *Server) validateScenarioPlan(ctx context.Context, req contracts.ScenarioApplyRequest) (*validatedScenarioPlan, error) {
	if req.AIExitID == nil || *req.AIExitID <= 0 {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: "必须指定 ai_exit_id"}
	}
	aiExit, err := s.Store.Ent.Exit.Get(ctx, *req.AIExitID)
	if ent.IsNotFound(err) {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 出口 #%d 不存在", *req.AIExitID)}
	}
	if err != nil {
		return nil, err
	}
	if !aiExit.Enabled {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 出口「%s」已停用", exitLabel(aiExit))}
	}
	hops, err := s.exitHops(ctx, aiExit)
	if err != nil {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: "AI 出口跳数校验失败：" + err.Error()}
	}
	if hops > advisorMaxAIHops {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 出口「%s」为 %d 跳，超过上限 %d 跳", exitLabel(aiExit), hops, advisorMaxAIHops)}
	}
	purity, err := s.advisorExitPurityFn(ctx, aiExit.ID)
	if err != nil {
		return nil, fmt.Errorf("读取 AI 出口 %d 纯净度失败: %w", aiExit.ID, err)
	}
	if purity != nil && purity.Risk == "high" {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 出口「%s」纯净度风险为 high，不可用于 AI 组", exitLabel(aiExit))}
	}

	aiGateIDs := uniqueInts(req.AIEntryGateIDs)
	if len(aiGateIDs) == 0 {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: "至少需要选择 1 台 AI 入口 VPS"}
	}
	aiMembers := make([]string, 0)
	missingGates := make([]string, 0)
	for _, gid := range aiGateIDs {
		g, err := s.Store.Ent.Gate.Get(ctx, gid)
		if ent.IsNotFound(err) {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 入口 VPS #%d 不存在", gid)}
		}
		if err != nil {
			return nil, err
		}
		if g.Status != "active" {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 入口 VPS「%s」已撤销", g.Name)}
		}
		if colocated(g) {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 入口 VPS「%s」是中心机（同机部署），不能用于 AI 组", g.Name)}
		}
		bench, err := s.advisorGateBenchmarkFn(ctx, g.ID)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 基准体检失败: %w", g.ID, err)
		}
		pc, err := s.advisorPeakCompareFn(ctx, g.ID, advisorPeakCompareDays)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 晚高峰对比失败: %w", g.ID, err)
		}
		if limited, reason := gateRateLimited(bench, peakMaxDropPct(pc)); limited {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 入口 VPS「%s」为%s，不能用于 AI 组", g.Name, reason)}
		}
		nodes, err := s.Store.Ent.Node.Query().
			Where(node.GateIDEQ(g.ID), node.RoleEQ(node.RoleClient), node.EnabledEQ(true), node.ExitIDEQ(aiExit.ID)).
			Order(ent.Asc(node.FieldID)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		if len(nodes) == 0 {
			missingGates = append(missingGates, g.Name)
			continue
		}
		for _, n := range nodes {
			aiMembers = append(aiMembers, "node:"+itoa(n.ID))
		}
	}
	if len(missingGates) > 0 {
		return nil, &scenarioApplyError{
			status: 422,
			code:   "scenario_missing_ai_node",
			detail: fmt.Sprintf("以下入口 VPS 尚无指向出口「%s」的启用节点：%s，请先在对应 VPS 创建节点后重试", exitLabel(aiExit), strings.Join(missingGates, "、")),
		}
	}

	dailyGateIDs := uniqueInts(req.DailyGateIDs)
	dailyMembers := make([]string, 0)
	for _, gid := range dailyGateIDs {
		g, err := s.Store.Ent.Gate.Get(ctx, gid)
		if ent.IsNotFound(err) {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("日常入口 VPS #%d 不存在", gid)}
		}
		if err != nil {
			return nil, err
		}
		if g.Status != "active" {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("日常入口 VPS「%s」已撤销", g.Name)}
		}
		if colocated(g) {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("日常入口 VPS「%s」是中心机（同机部署），不能用于日常直连组", g.Name)}
		}
		nodes, err := s.Store.Ent.Node.Query().
			Where(node.GateIDEQ(g.ID), node.RoleEQ(node.RoleClient), node.EnabledEQ(true), node.HasExitWith(entexit.KindEQ(entexit.KindFreedom))).
			Order(ent.Asc(node.FieldID)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, n := range nodes {
			dailyMembers = append(dailyMembers, "node:"+itoa(n.ID))
		}
	}

	directBypass := true
	if req.DirectBypass != nil {
		directBypass = *req.DirectBypass
	}
	if directBypass && !customEntrySupportsBypass("domain_suffix", "direct") {
		return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: customBypassRejectionReason("domain_suffix", "direct")}
	}
	seenDomains := make(map[string]bool, len(req.DirectDomains))
	directDomains := make([]string, 0, len(req.DirectDomains))
	for _, raw := range req.DirectDomains {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		rule, why := customTyped("domain_suffix", trimmed)
		if why != "" {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: "直连域名无效：" + why}
		}
		if seenDomains[rule.Value] {
			continue
		}
		seenDomains[rule.Value] = true
		directDomains = append(directDomains, rule.Value)
	}

	aiDomainList := mergedAIDomains()
	preview := []string{
		fmt.Sprintf("创建或更新固定分组「%s」（select，%d 条成员，固定出口「%s」）", contracts.ScenarioAIGroupName, len(aiMembers), exitLabel(aiExit)),
		fmt.Sprintf("写入 %d 条 AI 与登录鉴权域名规则（domain_suffix → group:%s）", len(aiDomainList), contracts.ScenarioAIGroupName),
	}
	if len(dailyMembers) > 0 {
		preview = append(preview, fmt.Sprintf("创建或更新自动测速分组「%s」（url-test，%d 条直出成员）", contracts.ScenarioDailyGroupName, len(dailyMembers)))
	}
	if len(directDomains) > 0 {
		bypassText := "不绕过"
		if directBypass {
			bypassText = "开启彻底绕过"
		}
		preview = append(preview, fmt.Sprintf("写入 %d 条自建业务直连域名规则（target=direct，%s）", len(directDomains), bypassText))
	}
	return &validatedScenarioPlan{
		aiExit:        aiExit,
		aiMembers:     aiMembers,
		dailyMembers:  dailyMembers,
		directDomains: directDomains,
		directBypass:  directBypass,
		preview:       preview,
	}, nil
}

func (s *Server) commitScenarioPlan(ctx context.Context, uid, actorID int, clientIP string, detail map[string]any, plan *validatedScenarioPlan) ([]string, error) {
	var applied []string
	err := s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(uid), func(lockCtx context.Context) error {
		lockCtx = withProxyPolicyLock(lockCtx, uid)
		latest, err := s.Store.Ent.User.Get(lockCtx, uid)
		if err != nil {
			return err
		}
		userNodes, err := s.userNodeIDs(lockCtx, latest)
		if err != nil {
			return err
		}
		targets := make(map[string]bool, len(userNodes))
		for id := range userNodes {
			targets["node:"+itoa(id)] = true
		}

		pol := loadPolicy(latest)
		upsertGroup := func(name, kind string, members []string) (contracts.ProxyGroup, bool, error) {
			idx := slices.IndexFunc(pol.Groups, func(g contracts.ProxyGroup) bool {
				return strings.EqualFold(g.Name, name)
			})
			isNew := idx < 0
			var g contracts.ProxyGroup
			if isNew {
				if len(pol.Groups) >= contracts.MaxProxyGroups {
					return g, false, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("分组数量已达上限（%d）", contracts.MaxProxyGroups)}
				}
				g = contracts.ProxyGroup{
					ID:              allocateProxyGroupID(&pol),
					Name:            name,
					Kind:            kind,
					Members:         slices.Clone(members),
					IntervalSeconds: contracts.DefaultGroupIntervalSeconds,
					ToleranceMS:     50,
				}
			} else {
				g = pol.Groups[idx]
				g.Name = name
				g.Kind = kind
				g.Members = slices.Clone(members)
				if g.IntervalSeconds < 30 {
					g.IntervalSeconds = contracts.DefaultGroupIntervalSeconds
				}
				if g.ToleranceMS < 0 || g.ToleranceMS > 10000 {
					g.ToleranceMS = 50
				}
			}
			if field, msg := validateProxyGroup(g, pol, targets); field != "" {
				return g, false, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("分组「%s」校验失败（%s）：%s", name, field, msg)}
			}
			if isNew {
				pol.Groups = append(pol.Groups, g)
			} else {
				pol.Groups[idx] = g
			}
			return g, isNew, nil
		}

		aiGroup, aiCreated, err := upsertGroup(contracts.ScenarioAIGroupName, "select", plan.aiMembers)
		if err != nil {
			return err
		}
		var dailyGroup *contracts.ProxyGroup
		dailyCreated := false
		if len(plan.dailyMembers) > 0 {
			g, created, err := upsertGroup(contracts.ScenarioDailyGroupName, "url-test", plan.dailyMembers)
			if err != nil {
				return err
			}
			dailyGroup = &g
			dailyCreated = created
		}

		entryIdx := make(map[customRule]int, len(pol.Custom.Entries))
		for i, e := range pol.Custom.Entries {
			entryIdx[customRule{e.Kind, e.Value}] = i
		}
		upsertEntry := func(kind, value, target string, bypass bool) error {
			if bypass && !customEntrySupportsBypass(kind, target) {
				return &scenarioApplyError{status: 422, code: "scenario_invalid", detail: customBypassRejectionReason(kind, target)}
			}
			key := customRule{kind, value}
			if idx, exists := entryIdx[key]; exists {
				cur := &pol.Custom.Entries[idx]
				cur.Target = target
				cur.Enabled = true
				cur.Bypass = bypass
				cur.Notice = ""
				cur.Inherited = nil
				return nil
			}
			if len(pol.Custom.Entries) >= customMaxRules {
				return &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("清单规则超过上限（%d）", customMaxRules)}
			}
			entryIdx[key] = len(pol.Custom.Entries)
			pol.Custom.Entries = append(pol.Custom.Entries, contracts.CustomEntry{
				ID:      randomHex(12),
				Kind:    kind,
				Value:   value,
				Target:  target,
				Enabled: true,
				Bypass:  bypass,
			})
			return nil
		}

		aiTarget := "group:" + itoa(aiGroup.ID)
		aiDomainList := mergedAIDomains()
		for _, d := range aiDomainList {
			if err := upsertEntry("domain_suffix", d, aiTarget, false); err != nil {
				return err
			}
		}
		for _, d := range plan.directDomains {
			if err := upsertEntry("domain_suffix", d, "direct", plan.directBypass); err != nil {
				return err
			}
		}

		pol.Revision++
		pol.Custom.Revision++

		tx, err := s.Store.Ent.Tx(lockCtx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if latest.Role == user.RoleAdmin {
			if err := writeGroupVersion(lockCtx, tx, latest.ID, groupWithBoundRules(pol, aiGroup), false); err != nil {
				return err
			}
			if dailyGroup != nil {
				if err := writeGroupVersion(lockCtx, tx, latest.ID, groupWithBoundRules(pol, *dailyGroup), false); err != nil {
					return err
				}
			}
		}
		if err := tx.User.UpdateOneID(latest.ID).SetProxyPolicy(policyMap(pol)).Exec(lockCtx); err != nil {
			return err
		}
		if err := tx.Audit.Create().
			SetActor(actorID).
			SetAction("scenario.apply").
			SetTarget("user:" + itoa(latest.ID)).
			SetResult("ok").
			SetIP(clientIP).
			SetDetail(detail).
			Exec(lockCtx); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}

		verb := "更新"
		if aiCreated {
			verb = "创建"
		}
		applied = append(applied, fmt.Sprintf("已%s固定分组「%s」（%d 条成员，落地「%s」）", verb, aiGroup.Name, len(aiGroup.Members), exitLabel(plan.aiExit)))
		applied = append(applied, fmt.Sprintf("已写入 %d 条 AI 与登录鉴权域名规则并指向「%s」", len(aiDomainList), aiGroup.Name))
		if dailyGroup != nil {
			dVerb := "更新"
			if dailyCreated {
				dVerb = "创建"
			}
			applied = append(applied, fmt.Sprintf("已%s自动测速分组「%s」（%d 条直出成员）", dVerb, dailyGroup.Name, len(dailyGroup.Members)))
		}
		if len(plan.directDomains) > 0 {
			applied = append(applied, fmt.Sprintf("已写入 %d 条自建业务直连域名规则（bypass=%t）", len(plan.directDomains), plan.directBypass))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return applied, nil
}

// aiRouteFinding 是确定性巡检对 AI 线路的一条发现；Kind 取 aiFinding* 常量。
type aiRouteFinding struct {
	Kind    string
	UserID  int
	GroupID int
	GateID  int
	ExitID  int
	Detail  string
}

const (
	aiFindingMultiHop      = "ai_multi_hop"      // AI 组成员到落地超过 1 跳
	aiFindingSplitExit     = "ai_split_exit"     // AI 组出现多个落地，出口 IP 会分裂
	aiFindingRateLimited   = "ai_rate_limited"   // 限速机或中心机混入 AI 组
	aiFindingExitDown      = "ai_exit_down"      // AI 固定落地失效
	aiFindingExitExpiring  = "ai_exit_expiring"  // AI 固定落地临近到期
	aiFindingDirectLooping = "ai_direct_looping" // 自建业务域名没走直连绕过而绕圈
)

func cachedResolveIP(s *Server, host string, now time.Time) string {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	if ip, ok := s.resolveCache.get(host, now); ok {
		return ip
	}
	return ""
}

// aiRouteFindings 是 AI 线路规则的唯一实现，场景编排校验与运维巡检共用。只读，不修改任何数据。
func (s *Server) aiRouteFindings(ctx context.Context) ([]aiRouteFinding, error) {
	now := time.Now().UTC()
	users, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	gates, err := s.Store.Ent.Gate.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := s.Store.Ent.Node.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	exits, err := s.Store.Ent.Exit.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	chains, err := s.Store.Ent.Chain.Query().All(ctx)
	if err != nil {
		return nil, err
	}

	gateByID := make(map[int]*ent.Gate, len(gates))
	gateIPs := make(map[string]int, len(gates))
	for _, g := range gates {
		gateByID[g.ID] = g
		if ip := cachedResolveIP(s, g.PublicHost, now); ip != "" {
			if _, exists := gateIPs[ip]; !exists {
				gateIPs[ip] = g.ID
			}
		}
	}
	nodeByID := make(map[int]*ent.Node, len(nodes))
	for _, n := range nodes {
		nodeByID[n.ID] = n
	}
	exitByID := make(map[int]*ent.Exit, len(exits))
	for _, ex := range exits {
		exitByID[ex.ID] = ex
	}
	chainByID := make(map[int]*ent.Chain, len(chains))
	for _, ch := range chains {
		chainByID[ch.ID] = ch
	}

	benchCache := make(map[int]*contracts.GateBenchmark)
	dropCache := make(map[int]*float64)
	purityCache := make(map[int]*contracts.ExitPurity)
	getGateLimit := func(gid int) (bool, string, error) {
		bench, ok := benchCache[gid]
		if !ok {
			var err error
			bench, err = s.advisorGateBenchmarkFn(ctx, gid)
			if err != nil {
				return false, "", fmt.Errorf("读取 VPS %d 基准体检失败: %w", gid, err)
			}
			benchCache[gid] = bench
			pc, err := s.advisorPeakCompareFn(ctx, gid, advisorPeakCompareDays)
			if err != nil {
				return false, "", fmt.Errorf("读取 VPS %d 晚高峰对比失败: %w", gid, err)
			}
			dropCache[gid] = peakMaxDropPct(pc)
		}
		limited, reason := gateRateLimited(bench, dropCache[gid])
		return limited, reason, nil
	}
	getPurity := func(eid int) (*contracts.ExitPurity, error) {
		if p, ok := purityCache[eid]; ok {
			return p, nil
		}
		p, err := s.advisorExitPurityFn(ctx, eid)
		if err != nil {
			return nil, fmt.Errorf("读取出口 %d 纯净度失败: %w", eid, err)
		}
		purityCache[eid] = p
		return p, nil
	}

	findings := make([]aiRouteFinding, 0)
	for _, u := range users {
		pol := loadPolicy(u)
		firstAIGateID := 0
		for _, grp := range pol.Groups {
			if !strings.EqualFold(grp.Name, contracts.ScenarioAIGroupName) {
				continue
			}
			groupFirstGate := 0
			exitIDSet := make(map[int]bool)
			exitIDOrder := make([]int, 0)
			for _, ref := range grp.Members {
				var n *ent.Node
				var exitID int
				switch {
				case strings.HasPrefix(ref, "node:"):
					if nid, convErr := strconv.Atoi(strings.TrimPrefix(ref, "node:")); convErr == nil {
						n = nodeByID[nid]
						if n != nil {
							exitID = n.ExitID
						}
					}
				case strings.HasPrefix(ref, "chain:"):
					if cid, convErr := strconv.Atoi(strings.TrimPrefix(ref, "chain:")); convErr == nil {
						if ch := chainByID[cid]; ch != nil {
							n = nodeByID[ch.EntryNodeID]
							exitID = ch.ExitID
						}
					}
				}
				gateID := 0
				var g *ent.Gate
				if n != nil {
					gateID = n.GateID
					g = gateByID[n.GateID]
					if groupFirstGate == 0 {
						groupFirstGate = gateID
					}
				}
				if exitID > 0 && !exitIDSet[exitID] {
					exitIDSet[exitID] = true
					exitIDOrder = append(exitIDOrder, exitID)
				}
				if ex := exitByID[exitID]; ex != nil {
					hops, hopErr := s.exitHops(ctx, ex)
					if hopErr != nil || hops > advisorMaxAIHops {
						detail := fmt.Sprintf("分组「%s」成员 %s 使用出口「%s」跳数为 %d（超过上限 %d 跳）", grp.Name, ref, exitLabel(ex), hops, advisorMaxAIHops)
						if hopErr != nil {
							detail = fmt.Sprintf("分组「%s」成员 %s 使用出口「%s」跳数异常：%s", grp.Name, ref, exitLabel(ex), hopErr.Error())
						}
						findings = append(findings, aiRouteFinding{
							Kind:    aiFindingMultiHop,
							UserID:  u.ID,
							GroupID: grp.ID,
							GateID:  gateID,
							ExitID:  ex.ID,
							Detail:  detail,
						})
					}
				}
				if g != nil {
					if colocated(g) {
						findings = append(findings, aiRouteFinding{
							Kind:    aiFindingRateLimited,
							UserID:  u.ID,
							GroupID: grp.ID,
							GateID:  g.ID,
							ExitID:  exitID,
							Detail:  fmt.Sprintf("分组「%s」混入中心机（同机部署）VPS「%s」", grp.Name, g.Name),
						})
					} else {
						limited, reason, err := getGateLimit(g.ID)
						if err != nil {
							return nil, err
						}
						if limited {
							findings = append(findings, aiRouteFinding{
								Kind:    aiFindingRateLimited,
								UserID:  u.ID,
								GroupID: grp.ID,
								GateID:  g.ID,
								ExitID:  exitID,
								Detail:  fmt.Sprintf("分组「%s」混入限速 VPS「%s」（%s）", grp.Name, g.Name, reason),
							})
						}
					}
				}
			}
			if firstAIGateID == 0 && groupFirstGate > 0 {
				firstAIGateID = groupFirstGate
			}
			if len(exitIDOrder) > 1 {
				names := make([]string, 0, len(exitIDOrder))
				for _, eid := range exitIDOrder {
					names = append(names, exitLabel(exitByID[eid]))
				}
				findings = append(findings, aiRouteFinding{
					Kind:    aiFindingSplitExit,
					UserID:  u.ID,
					GroupID: grp.ID,
					GateID:  groupFirstGate,
					ExitID:  exitIDOrder[0],
					Detail:  fmt.Sprintf("分组「%s」包含 %d 个不同出口（%s），可能导致 AI 出口 IP 分裂", grp.Name, len(exitIDOrder), strings.Join(names, "、")),
				})
			}
			for _, eid := range exitIDOrder {
				ex := exitByID[eid]
				if ex == nil || !ex.Enabled {
					findings = append(findings, aiRouteFinding{
						Kind:    aiFindingExitDown,
						UserID:  u.ID,
						GroupID: grp.ID,
						GateID:  groupFirstGate,
						ExitID:  eid,
						Detail:  fmt.Sprintf("分组「%s」使用的固定出口「%s」已停用或不存在", grp.Name, exitLabel(ex)),
					})
					continue
				}
				purity, err := getPurity(eid)
				if err != nil {
					return nil, err
				}
				if purity != nil && purity.GoogleOK != nil && !*purity.GoogleOK {
					findings = append(findings, aiRouteFinding{
						Kind:    aiFindingExitDown,
						UserID:  u.ID,
						GroupID: grp.ID,
						GateID:  groupFirstGate,
						ExitID:  eid,
						Detail:  fmt.Sprintf("分组「%s」使用的固定出口「%s」最近探测 Google 不可达", grp.Name, exitLabel(ex)),
					})
				}
				if ex.ExpiresAt != nil && !ex.ExpiresAt.IsZero() && ex.ExpiresAt.Sub(now) <= advisorExitExpiringDays*24*time.Hour {
					findings = append(findings, aiRouteFinding{
						Kind:    aiFindingExitExpiring,
						UserID:  u.ID,
						GroupID: grp.ID,
						GateID:  groupFirstGate,
						ExitID:  eid,
						Detail:  fmt.Sprintf("分组「%s」使用的固定出口「%s」将于 %s 到期（7 天内或已过期）", grp.Name, exitLabel(ex), ex.ExpiresAt.Format("2006-01-02")),
					})
				}
			}
		}

		for _, e := range pol.Custom.Entries {
			if !e.Enabled || e.Target != "direct" || e.Bypass || (e.Kind != "domain" && e.Kind != "domain_suffix") {
				continue
			}
			ip := cachedResolveIP(s, e.Value, now)
			if ip == "" {
				continue
			}
			if gid, ok := gateIPs[ip]; ok {
				if gid == 0 {
					gid = firstAIGateID
				}
				findings = append(findings, aiRouteFinding{
					Kind:   aiFindingDirectLooping,
					UserID: u.ID,
					GateID: gid,
					Detail: fmt.Sprintf("直连域名「%s」解析到 VPS「%s」（%s）但未开启彻底绕过，可能产生回环绕圈", e.Value, gateByID[gid].Name, ip),
				})
			}
		}
	}
	return findings, nil
}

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
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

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
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	ctx := withProtectedSiteOrigin(WithRevisionCause(c.Request.Context(), "scenario.apply", c.GetInt("user_id")), siteOrigin)

	plan, err := s.validateScenarioPlan(ctx, req)
	if err != nil {
		var pe *protectedDirectError
		if errors.As(err, &pe) {
			failDetail(c, pe.status, pe.code, pe.detail, nil)
			return
		}
		var se *scenarioApplyError
		if errors.As(err, &se) {
			failDetail(c, se.status, se.code, se.detail, nil)
			return
		}
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}

	if c.GetBool(dryRunKey) {
		userNodes, nErr := s.userNodeIDs(ctx, target)
		if nErr != nil {
			failInternal(c, 503, "query_failed", nErr)
			return
		}
		targets := make(map[string]bool, len(userNodes))
		for id := range userNodes {
			targets["node:"+itoa(id)] = true
		}
		candPol, _, _, bErr := buildScenarioPolicy(target, plan, targets)
		if bErr != nil {
			var se *scenarioApplyError
			if errors.As(bErr, &se) {
				failDetail(c, se.status, se.code, se.detail, nil)
				return
			}
			failInternal(c, 500, "preview_failed", bErr)
			return
		}
		candPol = candPol.Normalized()
		impact, pErr := s.previewSubscriptionImpact(ctx, s.actorIsAdmin(c), []subCandidate{{
			User:   cloneUserCopy(target),
			Policy: &candPol,
		}})
		if pErr != nil {
			failPreviewImpact(c, pErr)
			return
		}
		dryRun(c, dryResult{Preview: plan.preview, Impact: &impact})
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
	clearErr := s.clearSubOverride(ctx, target.ID, "scenario.apply")
	if _, err := s.refreshGroupInheritance(ctx, target.ID); err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if clearErr != nil {
		s.failClearSubOverride(c, clearErr)
		return
	}
	c.JSON(200, contracts.ScenarioApplyResult{
		OK:             true,
		AppliedChanges: applied,
	})
}

type validatedScenarioPlan struct {
	aiExit         *ent.Exit
	aiEntryCount   int
	dailyGateCount int
	includeCF      bool
	directDomains  []string
	directBypass   bool
	preview        []string
}

func (s *Server) validateScenarioPlan(ctx context.Context, req contracts.ScenarioApplyRequest) (*validatedScenarioPlan, error) {
	now := time.Now().UTC()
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
	aiGates := make([]*ent.Gate, 0, len(aiGateIDs))
	for _, gid := range aiGateIDs {
		g, err := s.Store.Ent.Gate.Get(ctx, gid)
		if ent.IsNotFound(err) {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 入口 VPS #%d 不存在", gid)}
		}
		if err != nil {
			return nil, err
		}
		aiGates = append(aiGates, g)
	}
	// 延迟基准仅纳入有指向该出口、已启用 client sing-box 节点的 active Gate，与订阅渲染口径一致。
	aiNodes, err := s.Store.Ent.Node.Query().
		Where(
			node.ExitIDEQ(aiExit.ID),
			node.EnabledEQ(true),
			node.RoleEQ(node.RoleClient),
			node.KernelEQ("sing-box"),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	aiNodeGateIDs := make([]int, 0, len(aiNodes))
	for _, n := range aiNodes {
		aiNodeGateIDs = append(aiNodeGateIDs, n.GateID)
	}
	aiNodeGateIDs = uniqueInts(aiNodeGateIDs)
	var benchGates []*ent.Gate
	if len(aiNodeGateIDs) > 0 {
		benchGates, err = s.Store.Ent.Gate.Query().
			Where(gate.StatusEQ(gate.StatusActive), gate.IDIn(aiNodeGateIDs...)).
			Order(ent.Asc(gate.FieldID)).
			All(ctx)
		if err != nil {
			return nil, err
		}
	}
	aiEligibility, err := s.gateEligibilityBatch(ctx, benchGates, gatePurposeAI, aiExit.ID, now)
	if err != nil {
		return nil, err
	}
	var extraGates []*ent.Gate
	for _, g := range aiGates {
		if _, ok := aiEligibility[g.ID]; !ok {
			extraGates = append(extraGates, g)
		}
	}
	if len(extraGates) > 0 {
		extraEligibility, err := s.gateEligibilityBatch(ctx, extraGates, gatePurposeDaily, 0, now)
		if err != nil {
			return nil, err
		}
		for id, res := range extraEligibility {
			aiEligibility[id] = res
		}
	}

	missingGates := make([]string, 0)
	xrayOnlyGates := make([]string, 0)
	for _, g := range aiGates {
		res := aiEligibility[g.ID]
		if res.Excluded {
			return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("AI 入口 VPS「%s」不符合资格：%s", g.Name, strings.Join(res.Reasons, "；"))}
		}
		nodes, err := s.Store.Ent.Node.Query().
			Where(node.GateIDEQ(g.ID), node.RoleEQ(node.RoleClient), node.EnabledEQ(true), node.ExitIDEQ(aiExit.ID)).
			Order(ent.Asc(node.FieldID)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		hasSingBox, hasXray := false, false
		for _, n := range nodes {
			switch n.Kernel {
			case "sing-box":
				hasSingBox = true
			case "xray":
				hasXray = true
			}
		}
		if !hasSingBox {
			if hasXray {
				xrayOnlyGates = append(xrayOnlyGates, g.Name)
			} else {
				missingGates = append(missingGates, g.Name)
			}
		}
	}
	if len(xrayOnlyGates) > 0 || len(missingGates) > 0 {
		var parts []string
		if len(xrayOnlyGates) > 0 {
			parts = append(parts, fmt.Sprintf("该入口仅有 Xray 节点，请在该 VPS 创建 sing-box 的 Hysteria2/TUIC 节点：%s", strings.Join(xrayOnlyGates, "、")))
		}
		if len(missingGates) > 0 {
			parts = append(parts, fmt.Sprintf("以下入口 VPS 尚无指向出口「%s」的启用 sing-box 节点：%s，请先在对应 VPS 创建节点后重试", exitLabel(aiExit), strings.Join(missingGates, "、")))
		}
		return nil, &scenarioApplyError{
			status: 422,
			code:   "scenario_missing_ai_node",
			detail: strings.Join(parts, "；"),
		}
	}

	dailyGateIDs := uniqueInts(req.DailyGateIDs)
	if len(dailyGateIDs) > 0 {
		dailyGates := make([]*ent.Gate, 0, len(dailyGateIDs))
		for _, gid := range dailyGateIDs {
			g, err := s.Store.Ent.Gate.Get(ctx, gid)
			if ent.IsNotFound(err) {
				return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("日常入口 VPS #%d 不存在", gid)}
			}
			if err != nil {
				return nil, err
			}
			dailyGates = append(dailyGates, g)
		}
		dailyEligibility, err := s.gateEligibilityBatch(ctx, dailyGates, gatePurposeDaily, 0, now)
		if err != nil {
			return nil, err
		}
		for _, g := range dailyGates {
			res := dailyEligibility[g.ID]
			if res.Excluded {
				return nil, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("日常入口 VPS「%s」不符合资格：%s", g.Name, strings.Join(res.Reasons, "；"))}
			}
		}
	}

	includeCF := true
	if req.IncludeCloudflareChallenge != nil {
		includeCF = *req.IncludeCloudflareChallenge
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
	if len(directDomains) > 0 {
		refs := make([]ruleRef, 0, len(directDomains))
		for _, d := range directDomains {
			refs = append(refs, ruleRef{
				Kind:   "domain_suffix",
				Value:  d,
				Target: "direct",
				Bypass: directBypass,
				Source: "scenario",
			})
		}
		if err := s.validateProtectedDirect(ctx, refs); err != nil {
			return nil, err
		}
	}

	aiDomainList := mergedAIDomains(includeCF)
	preview := []string{
		fmt.Sprintf("创建或更新 %s（fallback，按用户错峰，落地「%s」）", contracts.ScenarioAIGroupName, exitLabel(aiExit)),
		fmt.Sprintf("写入 %d 条 AI 与登录鉴权域名规则（domain_suffix → group:%s）", len(aiDomainList), contracts.ScenarioAIGroupName),
	}
	if len(dailyGateIDs) > 0 {
		preview = append(preview, fmt.Sprintf("内置自动选择将包含 %d 台合格 VPS（不合格的仅保留手选）", len(dailyGateIDs)))
	}
	if len(directDomains) > 0 {
		bypassText := "不绕过"
		if directBypass {
			bypassText = "开启彻底绕过"
		}
		preview = append(preview, fmt.Sprintf("写入 %d 条自建业务直连域名规则（target=direct，%s）", len(directDomains), bypassText))
	}
	return &validatedScenarioPlan{
		aiExit:         aiExit,
		aiEntryCount:   len(aiGates),
		dailyGateCount: len(dailyGateIDs),
		includeCF:      includeCF,
		directDomains:  directDomains,
		directBypass:   directBypass,
		preview:        preview,
	}, nil
}

func buildScenarioPolicy(latest *ent.User, plan *validatedScenarioPlan, targets map[string]bool) (contracts.ProxyPolicy, contracts.ProxyGroup, bool, error) {
	loaded, err := loadPolicy(latest)
	if err != nil {
		return contracts.ProxyPolicy{}, contracts.ProxyGroup{}, false, err
	}
	pol := clonePolicyForSnapshot(loaded)
	idx := slices.IndexFunc(pol.Groups, func(g contracts.ProxyGroup) bool {
		return strings.EqualFold(g.Name, contracts.ScenarioAIGroupName)
	})
	aiCreated := idx < 0
	var aiGroup contracts.ProxyGroup
	if aiCreated {
		if len(pol.Groups) >= contracts.MaxProxyGroups {
			return contracts.ProxyPolicy{}, contracts.ProxyGroup{}, false, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("分组数量已达上限（%d）", contracts.MaxProxyGroups)}
		}
		aiGroup = contracts.ProxyGroup{
			ID:              allocateProxyGroupID(&pol),
			Name:            contracts.ScenarioAIGroupName,
			Kind:            "fallback",
			Selector:        &contracts.ProxyGroupSelector{ExitID: plan.aiExit.ID},
			Members:         nil,
			IntervalSeconds: contracts.DefaultGroupIntervalSeconds,
			ToleranceMS:     50,
		}
	} else {
		aiGroup = pol.Groups[idx]
		aiGroup.Name = contracts.ScenarioAIGroupName
		aiGroup.Kind = "fallback"
		aiGroup.Selector = &contracts.ProxyGroupSelector{ExitID: plan.aiExit.ID}
		aiGroup.Members = nil
		if aiGroup.IntervalSeconds < 30 {
			aiGroup.IntervalSeconds = contracts.DefaultGroupIntervalSeconds
		}
		if aiGroup.ToleranceMS < 0 || aiGroup.ToleranceMS > 10000 {
			aiGroup.ToleranceMS = 50
		}
	}
	if field, msg := validateProxyGroup(aiGroup, pol, targets); field != "" {
		return contracts.ProxyPolicy{}, contracts.ProxyGroup{}, false, &scenarioApplyError{status: 422, code: "scenario_invalid", detail: fmt.Sprintf("分组「%s」校验失败（%s）：%s", contracts.ScenarioAIGroupName, field, msg)}
	}
	if aiCreated {
		pol.Groups = append(pol.Groups, aiGroup)
	} else {
		pol.Groups[idx] = aiGroup
	}

	aiTarget := "group:" + itoa(aiGroup.ID)
	pruneDomains := make(map[string]bool)
	for _, d := range aiDemotedLoginDomains() {
		pruneDomains[strings.ToLower(strings.TrimSpace(d))] = true
	}
	if !plan.includeCF {
		for _, d := range aiExtendedLoginDomains() {
			pruneDomains[strings.ToLower(strings.TrimSpace(d))] = true
		}
	}
	if len(pruneDomains) > 0 && len(pol.Custom.Entries) > 0 {
		pol.Custom.Entries = slices.DeleteFunc(pol.Custom.Entries, func(e contracts.CustomEntry) bool {
			return (e.Kind == "domain" || e.Kind == "domain_suffix") &&
				e.Target == aiTarget &&
				pruneDomains[strings.ToLower(strings.TrimSpace(e.Value))]
		})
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

	aiDomainList := mergedAIDomains(plan.includeCF)
	for _, d := range aiDomainList {
		if err := upsertEntry("domain_suffix", d, aiTarget, false); err != nil {
			return contracts.ProxyPolicy{}, contracts.ProxyGroup{}, false, err
		}
	}
	for _, d := range plan.directDomains {
		if err := upsertEntry("domain_suffix", d, "direct", plan.directBypass); err != nil {
			return contracts.ProxyPolicy{}, contracts.ProxyGroup{}, false, err
		}
	}
	return pol, aiGroup, aiCreated, nil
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

		pol, aiGroup, aiCreated, err := buildScenarioPolicy(latest, plan, targets)
		if err != nil {
			return err
		}
		aiDomainList := mergedAIDomains(plan.includeCF)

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
		}
		pm, err := policyMap(pol)
		if err != nil {
			return err
		}
		if err := tx.User.UpdateOneID(latest.ID).SetProxyPolicy(pm).Exec(lockCtx); err != nil {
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
		applied = append(applied, fmt.Sprintf("已%s「%s」（fallback 选择器，落地「%s」）", verb, aiGroup.Name, exitLabel(plan.aiExit)))
		applied = append(applied, fmt.Sprintf("已写入 %d 条 AI 与登录鉴权域名规则并指向「%s」", len(aiDomainList), aiGroup.Name))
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

	purityCache := make(map[int]*contracts.ExitPurity)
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
	checkExitHealth := func(uid, groupID, gateID, eid int, grpName string) error {
		ex := exitByID[eid]
		if ex == nil || !ex.Enabled {
			findings = append(findings, aiRouteFinding{
				Kind:    aiFindingExitDown,
				UserID:  uid,
				GroupID: groupID,
				GateID:  gateID,
				ExitID:  eid,
				Detail:  fmt.Sprintf("分组「%s」使用的固定出口「%s」已停用或不存在", grpName, exitLabel(ex)),
			})
			return nil
		}
		purity, err := getPurity(eid)
		if err != nil {
			return err
		}
		if purity != nil && purity.GoogleOK != nil && !*purity.GoogleOK {
			findings = append(findings, aiRouteFinding{
				Kind:    aiFindingExitDown,
				UserID:  uid,
				GroupID: groupID,
				GateID:  gateID,
				ExitID:  eid,
				Detail:  fmt.Sprintf("分组「%s」使用的固定出口「%s」最近探测 Google 不可达", grpName, exitLabel(ex)),
			})
		}
		if ex.ExpiresAt != nil && !ex.ExpiresAt.IsZero() && ex.ExpiresAt.Sub(now) <= advisorExitExpiringDays*24*time.Hour {
			findings = append(findings, aiRouteFinding{
				Kind:    aiFindingExitExpiring,
				UserID:  uid,
				GroupID: groupID,
				GateID:  gateID,
				ExitID:  eid,
				Detail:  fmt.Sprintf("分组「%s」使用的固定出口「%s」将于 %s 到期（7 天内或已过期）", grpName, exitLabel(ex), ex.ExpiresAt.Format("2006-01-02")),
			})
		}
		return nil
	}

	for _, u := range users {
		pol, pErr := loadPolicy(u)
		if pErr != nil {
			return nil, pErr
		}
		firstAIGateID := 0
		for _, grp := range pol.Groups {
			if !strings.EqualFold(grp.Name, contracts.ScenarioAIGroupName) {
				continue
			}
			if grp.Selector != nil {
				exitID := grp.Selector.ExitID
				gateSet := make(map[int]bool)
				selectorGates := make([]*ent.Gate, 0)
				for _, n := range nodes {
					if !n.Enabled || n.Role != node.RoleClient || n.Kernel != "sing-box" || n.ExitID != exitID {
						continue
					}
					if gateSet[n.GateID] {
						continue
					}
					if g := gateByID[n.GateID]; g != nil {
						gateSet[n.GateID] = true
						selectorGates = append(selectorGates, g)
					}
				}
				slices.SortFunc(selectorGates, func(a, b *ent.Gate) int { return a.ID - b.ID })
				firstGateID := 0
				if len(selectorGates) > 0 {
					firstGateID = selectorGates[0].ID
				}
				if firstAIGateID == 0 && firstGateID > 0 {
					firstAIGateID = firstGateID
				}
				if ex := exitByID[exitID]; ex != nil {
					hops, hopErr := s.exitHops(ctx, ex)
					if hopErr != nil || hops > advisorMaxAIHops {
						detail := fmt.Sprintf("分组「%s」使用出口「%s」跳数为 %d（超过上限 %d 跳）", grp.Name, exitLabel(ex), hops, advisorMaxAIHops)
						if hopErr != nil {
							detail = fmt.Sprintf("分组「%s」使用出口「%s」跳数异常：%s", grp.Name, exitLabel(ex), hopErr.Error())
						}
						findings = append(findings, aiRouteFinding{
							Kind:    aiFindingMultiHop,
							UserID:  u.ID,
							GroupID: grp.ID,
							GateID:  firstGateID,
							ExitID:  ex.ID,
							Detail:  detail,
						})
					}
				}
				if err := checkExitHealth(u.ID, grp.ID, firstGateID, exitID, grp.Name); err != nil {
					return nil, err
				}
				eligMap, err := s.gateEligibilityBatch(ctx, selectorGates, gatePurposeAI, exitID, now)
				if err != nil {
					return nil, err
				}
				eligibleCount := 0
				for _, g := range selectorGates {
					if !eligMap[g.ID].Excluded {
						eligibleCount++
					}
				}
				if eligibleCount == 0 {
					detail := fmt.Sprintf("%s暂无合格入口", grp.Name)
					if len(selectorGates) > 0 {
						detail = fmt.Sprintf("%s暂无合格入口（共 %d 台候选入口均不符合资格）", grp.Name, len(selectorGates))
					} else {
						detail = fmt.Sprintf("%s暂无合格入口（无可用的 sing-box 节点）", grp.Name)
					}
					findings = append(findings, aiRouteFinding{
						Kind:    aiFindingRateLimited,
						UserID:  u.ID,
						GroupID: grp.ID,
						GateID:  firstGateID,
						ExitID:  exitID,
						Detail:  detail,
					})
				}
				continue
			}

			// 兼容仍使用静态成员的旧组（如迁移未覆盖的手工组），资格判定统一走 gateEligibilityBatch。
			groupFirstGate := 0
			exitIDSet := make(map[int]bool)
			exitIDOrder := make([]int, 0)
			memberGates := make([]*ent.Gate, 0, len(grp.Members))
			memberGateSeen := make(map[int]bool, len(grp.Members))
			memberGateExit := make(map[int]int, len(grp.Members))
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
				if n != nil {
					gateID = n.GateID
					if g := gateByID[n.GateID]; g != nil {
						if groupFirstGate == 0 {
							groupFirstGate = gateID
						}
						if !memberGateSeen[g.ID] {
							memberGateSeen[g.ID] = true
							memberGates = append(memberGates, g)
							memberGateExit[g.ID] = exitID
						}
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
			}
			purpose := gatePurposeDaily
			commonExitID := 0
			if len(exitIDOrder) == 1 {
				purpose = gatePurposeAI
				commonExitID = exitIDOrder[0]
			}
			eligMap, err := s.gateEligibilityBatch(ctx, memberGates, purpose, commonExitID, now)
			if err != nil {
				return nil, err
			}
			for _, g := range memberGates {
				res := eligMap[g.ID]
				if res.Excluded {
					findings = append(findings, aiRouteFinding{
						Kind:    aiFindingRateLimited,
						UserID:  u.ID,
						GroupID: grp.ID,
						GateID:  g.ID,
						ExitID:  memberGateExit[g.ID],
						Detail:  fmt.Sprintf("分组「%s」混入不符合资格的 VPS「%s」（%s）", grp.Name, g.Name, strings.Join(res.Reasons, "；")),
					})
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
				if err := checkExitHealth(u.ID, grp.ID, groupFirstGate, eid, grp.Name); err != nil {
					return nil, err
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

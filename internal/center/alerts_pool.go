package center

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/subout"
)

const alertPoolSinglePoint = "pool.single_point"

// nodeRouteHealth 判定节点是否有可用路由（直连或 active/shadow 优选候选）并返回最佳路由健康度。
// 订阅规划与池子告警共用此口径。
func (s *Server) nodeRouteHealth(ctx context.Context, n *ent.Node, g *ent.Gate, poolCands map[int][]*ent.EdgeCandidate) (hasRoute bool, h nodeHealth, err error) {
	if nodeHasEffectiveDirectRoute(n) {
		hasRoute = true
		h = s.healthOf(ctx, n, g)
		if h.Status != "down" {
			return true, h, nil
		}
	}
	if n.EdgePoolID == nil || effectiveEdgeMode(n.EdgeMode) == "off" {
		return hasRoute, h, nil
	}
	cands, loaded := poolCands[*n.EdgePoolID]
	if !loaded {
		cands, err = s.nodeEdgeCandidates(ctx, *n.EdgePoolID)
		if err != nil {
			return false, nodeHealth{}, err
		}
		poolCands[*n.EdgePoolID] = cands
	}
	for _, cand := range cands {
		if cand == nil || (cand.State != edgecandidate.StateActive && cand.State != edgecandidate.StateShadow) {
			continue
		}
		hasRoute = true
		eh := s.edgeHealthOf(ctx, n, g, cand)
		if eh.Status != "down" {
			return true, eh, nil
		}
		if h.Status == "" {
			h = eh
		}
	}
	return hasRoute, h, nil
}

// applyExitProbeHealth 在出口实测明确失败时把非 down 路由标记为 down。
func (s *Server) applyExitProbeHealth(ctx context.Context, exitID int, h nodeHealth) nodeHealth {
	if h.Status == "down" {
		return h
	}
	if pr, ok := s.loadExitProbe(ctx, exitOwner(exitID)); ok && !pr.OK {
		why := "出口实测失败"
		if detail := firstNonEmpty(pr.Error, pr.Note); detail != "" {
			why += "：" + detail
		}
		return nodeHealth{Status: "down", Why: why}
	}
	return h
}

// applyGateEligibilityHealth 把离线与超额按量耗尽等非手动异常降权为 down，保留成员并排到末尾。
func applyGateEligibilityHealth(res gateEligibilityResult, h nodeHealth) nodeHealth {
	if h.Status == "down" {
		return h
	}
	if !res.Facts.Online {
		return nodeHealth{Status: "down", Why: "VPS 离线"}
	}
	if res.Facts.QuotaExhausted {
		return nodeHealth{Status: "down", Why: gateQuotaExhaustedMsg(res.Facts)}
	}
	return h
}

// nodeHealthTier 返回三档降权顺序：ok(0) → unknown(1) → down(2)。
// 任何非 ok / 非 down 的状态（未测、过期、受限等）统一归为 unknown(1)。
func nodeHealthTier(status string) int {
	switch status {
	case "ok":
		return 0
	case "down":
		return 2
	default:
		return 1
	}
}

// sortRefsByHealthTier 按 ok(0) → unknown(1) → down(2) 稳定排序，未知引用归为 unknown。
func sortRefsByHealthTier(refs []string, tierByRef map[string]int) {
	if len(refs) < 2 || len(tierByRef) == 0 {
		return
	}
	tier := func(ref string) int {
		if t, ok := tierByRef[ref]; ok {
			return t
		}
		return nodeHealthTier("")
	}
	slices.SortStableFunc(refs, func(a, b string) int { return tier(a) - tier(b) })
}

// isDailyPoolEligible 是日常「自动选择」池的结构资格（不看健康）：非链式。
func isDailyPoolEligible(chained bool) bool {
	return !chained
}

// isAISelectorCandidate 是 AI 专线候选的结构条件（不看健康）：启用、sing-box、非中转、指向该出口。
// 展开、池计数与管理端分母共用，避免分母和成员各算一份。
func isAISelectorCandidate(n *ent.Node, exitID int) bool {
	return n != nil && n.Enabled && n.Kernel == "sing-box" && n.Role != node.RoleRelay && n.ExitID == exitID
}

// isNodeHealthAvailable 判定观测健康是否可用（只供计数、告警与面板提示，不参与成员剔除）。
func isNodeHealthAvailable(health nodeHealth) bool {
	return health.Status != "down"
}

type systemPoolCandidates struct {
	candidateGates       []*ent.Gate
	routableGates        []*ent.Gate
	candidateLinesByGate map[int]int
	routableLinesByGate  map[int]int
	candidateLines       int
}

func (p *systemPoolCandidates) add(g *ent.Gate, routable bool) {
	if g == nil {
		return
	}
	if p.candidateLinesByGate == nil {
		p.candidateLinesByGate = make(map[int]int)
	}
	if !slices.ContainsFunc(p.candidateGates, func(cur *ent.Gate) bool { return cur.ID == g.ID }) {
		p.candidateGates = append(p.candidateGates, g)
	}
	p.candidateLinesByGate[g.ID]++
	p.candidateLines++
	if !routable {
		return
	}
	if p.routableLinesByGate == nil {
		p.routableLinesByGate = make(map[int]int)
	}
	if !slices.ContainsFunc(p.routableGates, func(cur *ent.Gate) bool { return cur.ID == g.ID }) {
		p.routableGates = append(p.routableGates, g)
	}
	p.routableLinesByGate[g.ID]++
}

// collectSystemPoolGates 按与订阅规划相同的口径收集各池子候选与可路由 VPS 及线路数（按 Gate 去重）。
func (s *Server) collectSystemPoolGates(ctx context.Context, selectorExits []int) (daily systemPoolCandidates, aiPools map[int]systemPoolCandidates, exitByID map[int]*ent.Exit, gateNames map[int]string, err error) {
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(gate.ByID()).All(ctx)
	if err != nil {
		return systemPoolCandidates{}, nil, nil, nil, fmt.Errorf("读取 VPS 失败: %w", err)
	}
	gateByID := make(map[int]*ent.Gate, len(gates))
	gateNames = make(map[int]string, len(gates))
	for _, g := range gates {
		gateByID[g.ID] = g
		gateNames[g.ID] = g.Name
	}
	nodes, err := s.Store.Ent.Node.Query().Where(node.EnabledEQ(true)).Order(node.ByID()).All(ctx)
	if err != nil {
		return systemPoolCandidates{}, nil, nil, nil, fmt.Errorf("读取节点失败: %w", err)
	}
	exits, err := s.Store.Ent.Exit.Query().Where(entexit.EnabledEQ(true)).All(ctx)
	if err != nil {
		return systemPoolCandidates{}, nil, nil, nil, fmt.Errorf("读取出口失败: %w", err)
	}
	exitByID = make(map[int]*ent.Exit, len(exits))
	for _, ex := range exits {
		exitByID[ex.ID] = ex
	}

	aiPools = make(map[int]systemPoolCandidates, len(selectorExits))
	poolCands := map[int][]*ent.EdgeCandidate{}
	for _, n := range nodes {
		ex := exitByID[n.ExitID]
		g := gateByID[n.GateID]
		if ex == nil || g == nil {
			continue
		}
		hasRoute, h, err := s.nodeRouteHealth(ctx, n, g, poolCands)
		if err != nil {
			return systemPoolCandidates{}, nil, nil, nil, err
		}
		if !hasRoute {
			continue
		}
		h = s.applyExitProbeHealth(ctx, n.ExitID, h)
		healthy := isNodeHealthAvailable(h)
		if ex.Kind == entexit.KindFreedom && isDailyPoolEligible(false) {
			daily.add(g, healthy)
		}
		if slices.Contains(selectorExits, n.ExitID) && isAISelectorCandidate(n, n.ExitID) {
			p := aiPools[n.ExitID]
			p.add(g, healthy)
			aiPools[n.ExitID] = p
		}
	}
	return daily, aiPools, exitByID, gateNames, nil
}

// poolAlertConditions 按全部已启用节点与订阅规划同一口径评估池子：
// 日常自动选择看直连出口节点所在的 VPS，每个被 AI 选择器组引用的出口看指向它的 sing-box 入口所在的 VPS。
// 每个池子都输出一条条件，未触发单点时 Severity 为空，供去重与恢复通知使用。
func (s *Server) poolAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	counts, gateNames, exitNames, err := s.collectPoolGroupCounts(ctx, now, 2)
	if err != nil {
		return nil, err
	}
	out := make([]alertCondition, 0, len(counts))
	for _, c := range counts {
		out = append(out, poolAlert(now, c, gateNames, exitNames))
	}
	return out, nil
}

func poolAlert(now time.Time, c poolGroupCount, gateNames, exitNames map[int]string) alertCondition {
	objectType, name := "system", subout.GroupAuto
	if c.Purpose == string(gatePurposeAI) {
		objectType = "exit"
		name = firstNonEmpty(exitNames[c.ExitID], "出口 #"+itoa(c.ExitID))
	}
	a := newAlert(now, alertPoolSinglePoint, "", objectType, c.ExitID, name, c.Name+"：自动池只剩一台 VPS", "", "/gates")
	if !c.SinglePoint || len(c.EligibleGateIDs) != 1 {
		return a
	}
	gateID := c.EligibleGateIDs[0]
	gateName := firstNonEmpty(gateNames[gateID], "VPS #"+itoa(gateID))
	a.Severity = "warning"
	a.Detail = fmt.Sprintf("%s当前只有 1 台可用 VPS（%s），该机故障时池子将中断；建议增加冗余", c.Name, gateName)
	a.message = fmt.Sprintf("%s仅剩 1 台可用 VPS，建议增加冗余", c.Name)
	return a
}

// selectorExitIDs 汇总全部用户策略里 AI 选择器组引用的出口（升序去重）。
func (s *Server) selectorExitIDs(ctx context.Context) ([]int, error) {
	users, err := s.Store.Ent.User.Query().All(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取用户失败: %w", err)
	}
	var out []int
	for _, u := range users {
		pol, err := loadPolicy(u)
		if err != nil {
			return nil, fmt.Errorf("读取用户 #%d 代理策略失败: %w", u.ID, err)
		}
		for _, g := range pol.Groups {
			if g.Selector == nil {
				continue
			}
			for _, eid := range g.Selector.ExitIDs {
				if eid > 0 && !slices.Contains(out, eid) {
					out = append(out, eid)
				}
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

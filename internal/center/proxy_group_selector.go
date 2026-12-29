package center

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

func uniqueSortedPositiveInts(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func normalizeSelectorExitIDs(ids []int) ([]int, string) {
	if len(ids) == 0 {
		return nil, "选择器至少需要绑定一个出口"
	}
	out := slices.Clone(ids)
	for _, id := range out {
		if id <= 0 {
			return nil, "选择器出口编号须大于 0"
		}
	}
	slices.Sort(out)
	for i := 1; i < len(out); i++ {
		if out[i] == out[i-1] {
			return nil, "选择器出口编号不能重复"
		}
	}
	return out, ""
}

func resolveSelectorForWrite(isAdmin bool, id int, reqSel, existingSel *contracts.ProxyGroupSelector, memberCount int) (*contracts.ProxyGroupSelector, bool) {
	if !isAdmin && reqSel != nil && (id == 0 || !reqSel.Equal(existingSel)) {
		return nil, true
	}
	if reqSel != nil {
		return reqSel.Clone(), false
	}
	if id > 0 && existingSel != nil && memberCount == 0 {
		return existingSel.Clone(), false
	}
	return nil, false
}

func (s *Server) normalizeAndValidateSelector(ctx context.Context, sel *contracts.ProxyGroupSelector) (string, error) {
	norm, msg := normalizeSelectorExitIDs(sel.ExitIDs)
	if msg != "" {
		// 非法结构（空、非正、重复）留给 validateProxyGroup 返回 400 invalid_group_selector。
		return "", nil
	}
	sel.ExitIDs = norm
	return s.validateSelectorExits(ctx, norm)
}

func (s *Server) validateSelectorExits(ctx context.Context, exitIDs []int) (string, error) {
	for _, exitID := range exitIDs {
		ex, err := s.Store.Ent.Exit.Get(ctx, exitID)
		if ent.IsNotFound(err) {
			return "选择器出口不存在", nil
		}
		if err != nil {
			return "", err
		}
		if !ex.Enabled {
			return "选择器出口已停用", nil
		}
	}
	return "", nil
}

func (s *Server) inspectSelectorGroupAIFindings(
	ctx context.Context,
	u *ent.User,
	grp contracts.ProxyGroup,
	nodes []*ent.Node,
	gateByID map[int]*ent.Gate,
	exitByID map[int]*ent.Exit,
	now time.Time,
	checkExitHealth func(uid, groupID, gateID, eid int, grpName string) error,
) (int, []aiRouteFinding, error) {
	exitIDs := uniqueSortedPositiveInts(grp.Selector.ExitIDs)
	firstAIGateID := 0
	var findings []aiRouteFinding
	for _, exitID := range exitIDs {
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
			return 0, nil, err
		}
		eligMap, err := s.gateEligibilityBatch(ctx, selectorGates, gatePurposeAI, exitID, now)
		if err != nil {
			return 0, nil, err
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
	}
	return firstAIGateID, findings, nil
}

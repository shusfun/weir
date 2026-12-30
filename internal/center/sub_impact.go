package center

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

// subCandidate 描述一位用户改动后的订阅输入；nil 字段表示沿用库里现值。
type subCandidate struct {
	User        *ent.User              // 必填：用户副本，AllNodes/NodeIds 已替换为候选值（授权改动时）
	CatalogRefs map[string]bool        // 机场节点授权候选值；nil 读库（catalogGrants）
	Policy      *contracts.ProxyPolicy // 编排候选值；nil 读库（loadPolicy）

	// 仅在预演内部使用，不走 context 传递。
	preview        bool
	ignoreOverride bool
	newNodeIDs     map[int]bool
}

type subImpactFormat struct {
	Target  string `json:"target"`
	Changed bool   `json:"changed"`
	// Check：passed | failed | unknown（内核检查超时或未执行等真正无法判定）| skipped（未变化、无启用链接或该格式不做内核检查，不是未知）。
	Check string `json:"check"`
	Error string `json:"error,omitempty"`
}

type subImpactUser struct {
	UserID        int               `json:"user_id"`
	Name          string            `json:"name,omitempty"` // 仅管理员视图
	GroupsAdded   []string          `json:"groups_added"`
	GroupsRemoved []string          `json:"groups_removed"`
	GroupsChanged []string          `json:"groups_changed"` // 成员有变化的组
	NodesAdded    []string          `json:"nodes_added"`    // 该用户订阅里看到的节点名
	NodesRemoved  []string          `json:"nodes_removed"`
	Formats       []subImpactFormat `json:"formats"`
	// SkippedEmptyLinks 是改动前后都没有可输出节点、因此不参与格式结论合并的链接数；Notice 是给人看的汇总。
	SkippedEmptyLinks int    `json:"skipped_empty_links"`
	Notice            string `json:"notice,omitempty"`
}

type subImpactGate struct {
	GateID  int    `json:"gate_id"`
	Name    string `json:"name"`
	Reason  string `json:"reason"`  // 中文，例如「新增 2 个用户凭据」
	Restart string `json:"restart"` // hot（热更新不重启）| restart（需要重启内核）| unknown
}

type subImpact struct {
	Users []subImpactUser `json:"users"`
	Gates []subImpactGate `json:"gates,omitempty"` // 仅管理员视图；普通用户视图恒为空
}

// previewSubscriptionTargets 返回除 base64 外的 7 种结构化订阅格式，保持 contracts.SubscriptionFormats 为唯一真源。
func previewSubscriptionTargets() []string {
	out := make([]string, 0, len(subout.Formats))
	for _, t := range subout.Formats {
		if t == "base64" {
			continue
		}
		out = append(out, t)
	}
	return out
}

var errPreviewOriginUnavailable = errors.New("origin_unavailable: 无法确定中心访问地址，请先确认中心地址设置")

// previewSubscriptionImpact 只读预演一组候选改动对订阅输出、内核检查与受影响 VPS 的影响。
// 全程不写业务表、不触发同步、不记拉取、不写快照或审计。
func (s *Server) previewSubscriptionImpact(ctx context.Context, viewerAdmin bool, cands []subCandidate) (subImpact, error) {
	targets := previewSubscriptionTargets()
	impact := subImpact{
		Users: make([]subImpactUser, 0, len(cands)),
	}
	origin := protectedSiteOriginFromContext(ctx)
	if origin == "" {
		o, err := s.centerOriginChecked(ctx)
		if err != nil {
			return subImpact{}, fmt.Errorf("%w: %w", errPreviewOriginUnavailable, err)
		}
		if o == "" {
			return subImpact{}, errPreviewOriginUnavailable
		}
		origin = o
	}

	type gateAgg struct {
		added   int
		removed int
		kernels map[string]bool
	}
	gateImpacts := map[int]*gateAgg{}
	recordGate := func(n *ent.Node, isAdd bool) {
		if n == nil || !viewerAdmin {
			return
		}
		agg := gateImpacts[n.GateID]
		if agg == nil {
			agg = &gateAgg{kernels: map[string]bool{}}
			gateImpacts[n.GateID] = agg
		}
		if isAdd {
			agg.added++
		} else {
			agg.removed++
		}
		if n.Kernel != "" {
			agg.kernels[n.Kernel] = true
		}
	}

	for _, cand := range cands {
		if cand.User == nil || cand.User.ID <= 0 {
			continue
		}
		dbUser, err := s.Store.Ent.User.Get(ctx, cand.User.ID)
		if err != nil {
			return subImpact{}, err
		}
		beforeNodes, err := s.userNodeIDs(ctx, dbUser)
		if err != nil {
			return subImpact{}, err
		}
		afterNodes, err := s.userNodeIDs(ctx, cand.User)
		if err != nil {
			return subImpact{}, err
		}
		newNodeIDs := map[int]bool{}
		for nid, n := range afterNodes {
			if beforeNodes[nid] == nil {
				newNodeIDs[nid] = true
				recordGate(n, true)
			}
		}
		for nid, n := range beforeNodes {
			if afterNodes[nid] == nil {
				recordGate(n, false)
			}
		}

		links, err := s.Store.Ent.Link.Query().
			Where(link.UserIDEQ(dbUser.ID), link.EnabledEQ(true)).
			Order(ent.Asc(link.FieldID)).
			All(ctx)
		if err != nil {
			return subImpact{}, err
		}

		beforeCand := subCandidate{
			User:    cloneUserCopy(dbUser),
			preview: true,
		}
		afterCand := subCandidate{
			User:           cloneUserCopy(cand.User),
			CatalogRefs:    cand.CatalogRefs,
			Policy:         cand.Policy,
			preview:        true,
			ignoreOverride: true,
			newNodeIDs:     newNodeIDs,
		}

		beforeNodeSet := map[string]bool{}
		afterNodeSet := map[string]bool{}
		beforeGroups := map[string]map[string]bool{}
		afterGroups := map[string]map[string]bool{}
		groupMemberUnionBefore := map[string][]string{}
		groupMemberUnionAfter := map[string][]string{}

		fmtStats := make(map[string]*impactFormatAgg, len(targets))
		for _, t := range targets {
			fmtStats[t] = &impactFormatAgg{}
		}
		skippedEmpty := 0

		for _, l := range links {
			bEntries, bBucket, err := s.linkEntriesFor(ctx, beforeCand, l)
			if err != nil {
				return subImpact{}, err
			}
			bPlanned, err := s.planEntriesFor(ctx, beforeCand, bEntries)
			if err != nil {
				return subImpact{}, err
			}
			bPlanned.BucketID = bBucket
			bPlan, bItems := s.subPlan(ctx, bPlanned)
			bNodes, bGroups := subImpactLayout(bPlanned, bPlan, bItems)
			for n := range bNodes {
				beforeNodeSet[n] = true
			}
			for gName, members := range bGroups {
				if beforeGroups[gName] == nil {
					beforeGroups[gName] = map[string]bool{}
				}
				for _, m := range members {
					beforeGroups[gName][m] = true
				}
				if _, ok := groupMemberUnionBefore[gName]; !ok {
					groupMemberUnionBefore[gName] = members
				}
			}

			aEntries, aBucket, err := s.linkEntriesFor(ctx, afterCand, l)
			if err != nil {
				return subImpact{}, err
			}
			aPlanned, err := s.planEntriesFor(ctx, afterCand, aEntries)
			if err != nil {
				return subImpact{}, err
			}
			aPlanned.BucketID = aBucket
			aPlan, aItems := s.subPlan(ctx, aPlanned)
			aNodes, aGroups := subImpactLayout(aPlanned, aPlan, aItems)
			for n := range aNodes {
				afterNodeSet[n] = true
			}
			for gName, members := range aGroups {
				if afterGroups[gName] == nil {
					afterGroups[gName] = map[string]bool{}
				}
				for _, m := range members {
					afterGroups[gName][m] = true
				}
				if _, ok := groupMemberUnionAfter[gName]; !ok {
					groupMemberUnionAfter[gName] = members
				}
			}

			// 改动前后都没有节点的链接不参与格式结论，只计数；改完才变空的仍走下面的失败分支。
			if len(bPlanned.Entries) == 0 && len(aPlanned.Entries) == 0 {
				skippedEmpty++
				continue
			}
			for _, target := range targets {
				st := fmtStats[target]
				var bBody, aBody []byte
				var bErr, aErr error
				if len(bPlanned.Entries) == 0 {
					bErr = fmt.Errorf("没有可输出的代理节点")
				} else {
					bBody, _, _, bErr = s.renderSubscriptionWithParams(ctx, origin, "", beforeCand.User, l, bPlanned, target)
				}
				if len(aPlanned.Entries) == 0 {
					aErr = fmt.Errorf("没有可输出的代理节点")
				} else {
					aBody, _, _, aErr = s.renderSubscriptionWithParams(ctx, origin, "", afterCand.User, l, aPlanned, target)
				}

				switch {
				case bErr == nil && aErr == nil:
					linkChanged := subContentDigest(target, bBody) != subContentDigest(target, aBody)
					if linkChanged {
						st.changed = true
						st.record(s.impactCheck(ctx, target, aBody))
					}
				case bErr != nil && aErr == nil:
					st.changed = true
					st.record(s.impactCheck(ctx, target, aBody))
				case bErr == nil && aErr != nil:
					st.changed = true
					st.check = mergeCheckStatus(st.check, "failed")
					st.errMsg = aErr.Error()
				default:
					if bErr.Error() != aErr.Error() {
						st.changed = true
					}
					st.check = mergeCheckStatus(st.check, "unknown")
					if st.errMsg == "" {
						st.errMsg = aErr.Error()
					}
				}
			}
		}

		nodesAdded, nodesRemoved := diffStringMaps(beforeNodeSet, afterNodeSet)
		bGroupNames := make(map[string]bool, len(beforeGroups))
		for k := range beforeGroups {
			bGroupNames[k] = true
		}
		aGroupNames := make(map[string]bool, len(afterGroups))
		for k := range afterGroups {
			aGroupNames[k] = true
		}
		groupsAdded, groupsRemoved := diffStringMaps(bGroupNames, aGroupNames)
		groupsChanged := []string{}
		for gName, aMembers := range afterGroups {
			bMembers, existed := beforeGroups[gName]
			if !existed {
				continue
			}
			// 检查成员集合变化或首条链接下的顺序变化。
			memberDiff := false
			if len(bMembers) != len(aMembers) {
				memberDiff = true
			} else {
				for m := range aMembers {
					if !bMembers[m] {
						memberDiff = true
						break
					}
				}
			}
			if !memberDiff && !slices.Equal(groupMemberUnionBefore[gName], groupMemberUnionAfter[gName]) {
				memberDiff = true
			}
			if memberDiff {
				groupsChanged = append(groupsChanged, gName)
			}
		}
		sort.Strings(groupsChanged)

		formats := make([]subImpactFormat, 0, len(targets))
		allEmpty := len(links) > 0 && skippedEmpty == len(links)
		for _, target := range targets {
			st := fmtStats[target]
			f := subImpactFormat{
				Target:  target,
				Changed: st.changed,
				Check:   st.check,
				Error:   st.errMsg,
			}
			if !f.Changed {
				switch {
				case len(links) == 0:
					f.Check, f.Error = "skipped", "无启用订阅链接"
				case allEmpty:
					f.Check, f.Error = "skipped", "链接改动前后都没有可输出的节点"
				case f.Check == "":
					f.Check, f.Error = "skipped", "未变化"
				}
			} else if f.Check == "" {
				f.Check = "unknown"
			}
			formats = append(formats, f)
		}

		iu := subImpactUser{
			UserID:            dbUser.ID,
			GroupsAdded:       groupsAdded,
			GroupsRemoved:     groupsRemoved,
			GroupsChanged:     groupsChanged,
			NodesAdded:        nodesAdded,
			NodesRemoved:      nodesRemoved,
			Formats:           formats,
			SkippedEmptyLinks: skippedEmpty,
		}
		if skippedEmpty > 0 {
			iu.Notice = fmt.Sprintf("跳过了 %d 条空链接（改动前后都没有可输出的节点）", skippedEmpty)
		}
		if viewerAdmin {
			iu.Name = firstNonEmpty(dbUser.Name, dbUser.Email)
		}
		impact.Users = append(impact.Users, iu)
	}

	if viewerAdmin && len(gateImpacts) > 0 {
		gateIDs := make([]int, 0, len(gateImpacts))
		for gid := range gateImpacts {
			gateIDs = append(gateIDs, gid)
		}
		sort.Ints(gateIDs)
		impact.Gates = make([]subImpactGate, 0, len(gateIDs))
		for _, gid := range gateIDs {
			agg := gateImpacts[gid]
			g, err := s.Store.Ent.Gate.Get(ctx, gid)
			if err != nil {
				if ent.IsNotFound(err) {
					continue
				}
				return subImpact{}, err
			}
			restart := ""
			for kernel := range agg.kernels {
				mode, hotErr := s.gateKernelHotUsers(ctx, g, kernel)
				if hotErr != nil {
					return subImpact{}, hotErr
				}
				restart = mergeGateRestart(restart, mode)
			}
			if restart == "" {
				// 兜底检查节点表
				nErr := s.checkFault("previewSubscriptionImpact.fallbackNodeQuery")
				var nodes []*ent.Node
				if nErr == nil {
					nodes, nErr = s.Store.Ent.Node.Query().Where(node.GateIDEQ(gid), node.EnabledEQ(true)).All(ctx)
				}
				if nErr != nil && !ent.IsNotFound(nErr) {
					return subImpact{}, nErr
				}
				for _, n := range nodes {
					mode, hotErr := s.gateKernelHotUsers(ctx, g, n.Kernel)
					if hotErr != nil {
						return subImpact{}, hotErr
					}
					restart = mergeGateRestart(restart, mode)
				}
			}
			if restart == "" {
				restart = "unknown"
			}
			impact.Gates = append(impact.Gates, subImpactGate{
				GateID:  g.ID,
				Name:    g.Name,
				Reason:  formatGateReason(agg.added, agg.removed),
				Restart: restart,
			})
		}
	}

	return impact, nil
}

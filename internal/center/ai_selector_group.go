package center

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

func selectorProtocolPriority(protocol string) int {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "hysteria2":
		return 0
	case "tuic":
		return 1
	default:
		return 2
	}
}

func clonePolicyForSelector(policy contracts.ProxyPolicy) contracts.ProxyPolicy {
	out := policy
	if policy.Groups != nil {
		out.Groups = slices.Clone(policy.Groups)
		for i := range out.Groups {
			out.Groups[i].Selector = out.Groups[i].Selector.Clone()
			if out.Groups[i].Members != nil {
				out.Groups[i].Members = slices.Clone(out.Groups[i].Members)
			}
		}
	}
	return out
}

// expandSelectorGroups 返回在内存副本里展开了 Selector 组成员的策略；绝不写库。
func (s *Server) expandSelectorGroups(ctx context.Context, u *ent.User, policy contracts.ProxyPolicy, entries []Entry, ranked []rankedEntry, gates map[int]*ent.Gate) (contracts.ProxyPolicy, error) {
	out := clonePolicyForSelector(policy)

	exitSet := make(map[int]struct{})
	hasSelector := false
	for _, g := range out.Groups {
		if g.Selector == nil {
			continue
		}
		hasSelector = true
		for _, eid := range g.Selector.ExitIDs {
			if eid > 0 {
				exitSet[eid] = struct{}{}
			}
		}
	}
	if !hasSelector {
		return out, nil
	}
	if u == nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("展开选择器组失败: 用户为空")
	}
	if len(entries) != len(ranked) {
		return contracts.ProxyPolicy{}, fmt.Errorf("展开选择器组失败: 线路数量 %d 与健康结果数量 %d 不一致", len(entries), len(ranked))
	}

	type rawCand struct {
		ref    string
		nodeID int
		health nodeHealth
	}
	rawCands := make([]rawCand, 0, len(entries))
	nodeIDSet := make(map[int]struct{}, len(entries))
	nodeIDs := make([]int, 0, len(entries))
	seenRef := make(map[string]struct{}, len(entries))
	for i, e := range entries {
		// 仅收录节点默认线路；CF 优选候选由后续 edgeOutputPolicy 扩展。
		if e.ChainID != 0 || e.EdgeCandidateCode != "" || e.NodeID <= 0 {
			continue
		}
		if _, dup := seenRef[e.Ref]; dup {
			continue
		}
		seenRef[e.Ref] = struct{}{}
		rawCands = append(rawCands, rawCand{ref: e.Ref, nodeID: e.NodeID, health: ranked[i].Health})
		if _, ok := nodeIDSet[e.NodeID]; !ok {
			nodeIDSet[e.NodeID] = struct{}{}
			nodeIDs = append(nodeIDs, e.NodeID)
		}
	}

	if len(nodeIDs) == 0 || len(exitSet) == 0 {
		for i := range out.Groups {
			if out.Groups[i].Selector != nil {
				out.Groups[i].Members = []string{}
			}
		}
		return out, nil
	}
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("展开选择器组失败: store 未初始化")
	}

	// 单次批量查库取得候选节点，避免按用户×节点循环查询。
	nodeRows, err := s.Store.Ent.Node.Query().
		Where(node.IDIn(nodeIDs...)).
		All(ctx)
	if err != nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("展开选择器组批量读取节点失败: %w", err)
	}
	nodeByID := make(map[int]*ent.Node, len(nodeRows))
	for _, n := range nodeRows {
		nodeByID[n.ID] = n
	}

	type nodeCand struct {
		ref      string
		nodeID   int
		gateID   int
		protocol string
		// healthTier 按 ok(0) → unknown(1) → down(2) 三档降权，探测失败不剔除。
		healthTier int
	}
	candsByExit := make(map[int][]nodeCand, len(exitSet))
	tierByRef := make(map[string]int, len(rawCands))
	missingGateSet := make(map[int]struct{})
	for _, rc := range rawCands {
		n := nodeByID[rc.nodeID]
		if n == nil {
			continue
		}
		if _, needed := exitSet[n.ExitID]; !needed || !isAISelectorCandidate(n, n.ExitID) {
			continue
		}
		tier := nodeHealthTier(rc.health.Status)
		tierByRef[rc.ref] = tier
		candsByExit[n.ExitID] = append(candsByExit[n.ExitID], nodeCand{
			ref:        rc.ref,
			nodeID:     n.ID,
			gateID:     n.GateID,
			protocol:   n.Protocol,
			healthTier: tier,
		})
		if gates[n.GateID] == nil {
			missingGateSet[n.GateID] = struct{}{}
		}
	}

	// 不修改调用方传入的 gates map；缺失条目单次批量补齐。
	gateByID := make(map[int]*ent.Gate, len(gates)+len(missingGateSet))
	for id, g := range gates {
		if g != nil {
			gateByID[id] = g
		}
	}
	if len(missingGateSet) > 0 {
		missingIDs := make([]int, 0, len(missingGateSet))
		for id := range missingGateSet {
			missingIDs = append(missingIDs, id)
		}
		fetched, gErr := s.Store.Ent.Gate.Query().
			Where(gate.IDIn(missingIDs...)).
			All(ctx)
		if gErr != nil {
			return contracts.ProxyPolicy{}, fmt.Errorf("展开选择器组批量读取 VPS 失败: %w", gErr)
		}
		for _, g := range fetched {
			gateByID[g.ID] = g
		}
	}

	exitIDs := make([]int, 0, len(exitSet))
	for id := range exitSet {
		exitIDs = append(exitIDs, id)
	}
	sort.Ints(exitIDs)

	now := time.Now().UTC()
	expandedByExit := make(map[int][]string, len(exitIDs))
	for _, exitID := range exitIDs {
		cands := candsByExit[exitID]
		if len(cands) == 0 {
			expandedByExit[exitID] = []string{}
			continue
		}
		gateSeen := make(map[int]struct{}, len(cands))
		gateList := make([]*ent.Gate, 0, len(cands))
		for _, c := range cands {
			if _, ok := gateSeen[c.gateID]; ok {
				continue
			}
			gateSeen[c.gateID] = struct{}{}
			if g := gateByID[c.gateID]; g != nil {
				gateList = append(gateList, g)
			}
		}
		if len(gateList) == 0 {
			expandedByExit[exitID] = []string{}
			continue
		}

		elig, err := s.gateEligibilityBatch(ctx, gateList, gatePurposeAI, exitID, now)
		if err != nil {
			return contracts.ProxyPolicy{}, fmt.Errorf("展开选择器组评估出口 %d 的 VPS 资格失败: %w", exitID, err)
		}

		// 候选全部指向同一 AI 出口：只剔除第 1 档硬事实，绝不换成非 AI 出口。
		candGates := make([]int, 0, len(gateList))
		for _, g := range gateList {
			candGates = append(candGates, g.ID)
		}
		allowed := selectGatePool(elig, candGates)
		byGate := make(map[int][]nodeCand, len(elig))
		for _, c := range cands {
			if allowed[c.gateID] {
				byGate[c.gateID] = append(byGate[c.gateID], c)
			}
		}
		if len(byGate) == 0 {
			expandedByExit[exitID] = []string{}
			continue
		}

		gs := make([]int, 0, len(byGate))
		gateTier := make(map[int]int, len(byGate))
		for gid, list := range byGate {
			gs = append(gs, gid)
			best := nodeHealthTier("down")
			for _, c := range list {
				if c.healthTier < best {
					best = c.healthTier
				}
			}
			gateTier[gid] = best
		}
		sort.Ints(gs)

		// 同档且同延迟时按 (userID, exitID) 稳定轮转打散。
		rotIndex := make(map[int]int, len(gs))
		offset := ((u.ID - 1) + exitID) % len(gs)
		if offset < 0 {
			offset += len(gs)
		}
		for i := range gs {
			rotIndex[gs[(offset+i)%len(gs)]] = i
		}
		sort.Slice(gs, func(i, j int) bool {
			if gateTier[gs[i]] != gateTier[gs[j]] {
				return gateTier[gs[i]] < gateTier[gs[j]]
			}
			ei, ej := elig[gs[i]], elig[gs[j]]
			wi, wj := ei.hasWarnings(), ej.hasWarnings()
			if wi != wj {
				return !wi
			}
			ri, rj := ei.Facts.ExitRTTMS, ej.Facts.ExitRTTMS
			if (ri != nil) != (rj != nil) {
				return ri != nil
			}
			if ri != nil && rj != nil && *ri != *rj {
				return *ri < *rj
			}
			return rotIndex[gs[i]] < rotIndex[gs[j]]
		})

		members := make([]string, 0, len(cands))
		for _, gid := range gs {
			list := byGate[gid]
			sort.Slice(list, func(i, j int) bool {
				if list[i].healthTier != list[j].healthTier {
					return list[i].healthTier < list[j].healthTier
				}
				pi, pj := selectorProtocolPriority(list[i].protocol), selectorProtocolPriority(list[j].protocol)
				if pi != pj {
					return pi < pj
				}
				return list[i].nodeID < list[j].nodeID
			})
			for _, item := range list {
				members = append(members, item.ref)
			}
		}
		sortRefsByHealthTier(members, tierByRef)
		expandedByExit[exitID] = members
	}

	for i := range out.Groups {
		if out.Groups[i].Selector == nil {
			continue
		}
		groupExits := uniqueSortedPositiveInts(out.Groups[i].Selector.ExitIDs)
		if len(groupExits) == 0 {
			out.Groups[i].Members = []string{}
			continue
		}
		start := (u.ID - 1) % len(groupExits)
		if start < 0 {
			start += len(groupExits)
		}
		members := make([]string, 0)
		seen := make(map[string]struct{})
		for k := 0; k < len(groupExits); k++ {
			eid := groupExits[(start+k)%len(groupExits)]
			for _, ref := range expandedByExit[eid] {
				if _, dup := seen[ref]; dup {
					continue
				}
				seen[ref] = struct{}{}
				members = append(members, ref)
			}
		}
		sortRefsByHealthTier(members, tierByRef)
		out.Groups[i].Members = members
	}
	return out, nil
}

// edgeOutputPolicy 把节点基础引用展开为其 CF 优选候选，并按 ok → unknown → down 稳定降权（不剔除）。
func edgeOutputPolicy(policy contracts.ProxyPolicy, entries []Entry, ranked []rankedEntry) contracts.ProxyPolicy {
	byRef, byRefSeen, tierByRef := map[string][]string{}, map[string]map[string]struct{}{}, map[string]int{}
	hasHealth := len(ranked) == len(entries) && len(entries) > 0
	for i, e := range entries {
		base, _, _ := strings.Cut(e.Ref, ":edge:")
		seen := byRefSeen[base]
		if seen == nil {
			seen = map[string]struct{}{}
			byRefSeen[base] = seen
		}
		if _, dup := seen[e.Ref]; dup {
			continue
		}
		seen[e.Ref] = struct{}{}
		byRef[base] = append(byRef[base], e.Ref)
		if hasHealth {
			tierByRef[e.Ref] = nodeHealthTier(ranked[i].Health.Status)
		}
	}
	if hasHealth {
		for base := range byRef {
			sortRefsByHealthTier(byRef[base], tierByRef)
		}
	}
	expand := func(refs []string) []string {
		out := make([]string, 0, len(refs))
		seen := make(map[string]struct{}, len(refs))
		add := func(ref string) {
			if _, dup := seen[ref]; dup {
				return
			}
			seen[ref] = struct{}{}
			out = append(out, ref)
		}
		for _, ref := range refs {
			if candidates := byRef[ref]; len(candidates) > 0 {
				for _, c := range candidates {
					add(c)
				}
			} else {
				add(ref)
			}
		}
		return out
	}
	policy.Groups = slices.Clone(policy.Groups)
	for i := range policy.Groups {
		policy.Groups[i].Members = expand(policy.Groups[i].Members)
		if hasHealth && policy.Groups[i].Selector != nil {
			sortRefsByHealthTier(policy.Groups[i].Members, tierByRef)
		}
	}
	policy.HiddenLines = expand(policy.HiddenLines)
	return policy
}

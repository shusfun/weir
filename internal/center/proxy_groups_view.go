package center

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/packages/contracts"
)

func proxyGroupsView(p contracts.ProxyPolicy, lines []proxyLine, minimums map[int]int, expanded map[int][]string, minIndependent *int) []gin.H {
	byRef := map[string]proxyLine{}
	for _, l := range lines {
		byRef[l.Ref] = l
	}
	usedBy := map[int][]string{}
	for _, e := range p.Custom.Entries {
		if !strings.HasPrefix(e.Target, "group:") {
			continue
		}
		if gid, err := strconv.Atoi(strings.TrimPrefix(e.Target, "group:")); err == nil && gid > 0 {
			usedBy[gid] = append(usedBy[gid], e.Value)
		}
	}
	out := []gin.H{}
	for _, g := range p.Groups {
		members := []gin.H{}
		valid := 0
		candGates := map[string]struct{}{}
		eligGates := map[string]struct{}{}
		addGate := func(m map[string]struct{}, l proxyLine) {
			if l.GateID > 0 {
				m["g:"+itoa(l.GateID)] = struct{}{}
			} else if l.EntryGroup != "" {
				m["e:"+l.EntryGroup] = struct{}{}
			}
		}
		excluded := 0
		if g.Selector != nil {
			// 分子（valid_members / eligible_lines）是健康可用（非 down）的展开成员数，
			// 分母（candidate_lines）是同结构条件下的全部候选数；探测 down 的成员仍在 expanded 中保留并降权，
			// 仅在 available=false 与 reason 上提示异常，不剔除。
			covered := map[string]bool{}
			for _, ref := range expanded[g.ID] {
				base, _, _ := strings.Cut(ref, ":edge:")
				covered[base] = true
				l, ok := byRef[ref]
				if !ok {
					l = byRef[base]
				}
				addGate(candGates, l)
				healthy := l.Health != "down"
				why := ""
				if healthy {
					addGate(eligGates, l)
					valid++
				} else {
					why = firstNonEmpty(l.Why, "节点当前不可用")
				}
				members = append(members, gin.H{"ref": ref, "line": l, "available": healthy, "reason": why})
			}
			exits := uniqueSortedPositiveInts(g.Selector.ExitIDs)
			for _, l := range lines {
				if l.aiExitID == 0 || !slices.Contains(exits, l.aiExitID) || covered[l.Ref] {
					continue
				}
				addGate(candGates, l)
				members = append(members, gin.H{"ref": l.Ref, "line": l, "available": false, "reason": selectorExclusionReason(l)})
				excluded++
			}
		} else {
			for _, ref := range g.Members {
				l, ok := byRef[ref]
				why := l.Why
				if !ok {
					why = "线路已删除或取消授权"
				} else {
					addGate(candGates, l)
				}
				if ok && l.Available {
					addGate(eligGates, l)
					valid++
				}
				members = append(members, gin.H{"ref": ref, "line": l, "available": ok && l.Available, "reason": why})
			}
		}
		used := usedBy[g.ID]
		if used == nil {
			used = []string{}
		}
		minimum := max(1, minimums[g.ID])
		effective := "reject"
		reason := ""
		if g.Selector != nil {
			if len(expanded[g.ID]) > 0 {
				effective = "group:" + itoa(g.ID)
			} else {
				reason = "AI 专线暂无合格入口"
			}
		} else if valid >= minimum {
			effective = "group:" + itoa(g.ID)
		}
		item := gin.H{
			"group":            g,
			"members":          members,
			"valid_members":    valid,
			"eligible_lines":   valid,
			"eligible_gates":   len(eligGates),
			"used_by":          used,
			"effective_target": effective,
		}
		var lowRedundancy any
		if minIndependent != nil {
			low := poolLowRedundancy(len(eligGates), *minIndependent)
			if g.Selector != nil {
				lowRedundancy = low
			} else {
				lowRedundancy = len(g.Members) > 0 && low
			}
		}
		if g.Selector != nil {
			item["candidate_lines"], item["candidate_gates"], item["excluded_count"] = len(expanded[g.ID])+excluded, len(candGates), excluded
			item["low_redundancy"] = lowRedundancy
		} else {
			candLines := len(g.Members)
			item["candidate_lines"], item["candidate_gates"], item["excluded_count"] = candLines, len(candGates), candLines-valid
			item["low_redundancy"] = lowRedundancy
		}
		if reason != "" {
			item["reason"] = reason
		}
		if g.Selector != nil {
			item["selector"] = g.Selector
		}
		out = append(out, item)
	}
	return out
}

// selectorExclusionReason 说明 AI 专线候选为什么没进成员；line 已按查看者脱敏，普通用户只看到通用原因。
// 探测 down 不再导致剔除，仅作为成员级异常提示。
func selectorExclusionReason(l proxyLine) string {
	if !l.Available {
		return firstNonEmpty(l.Why, "节点或所属类型已停用")
	}
	return "VPS 未通过 AI 专线资格检查"
}

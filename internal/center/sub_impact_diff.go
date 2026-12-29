package center

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/subout"
)

// 订阅预演的差异比对与 VPS 影响判定：集合差分、布局提取及热更新/重启合并。

// gateKernelHotUsers 判断某台 Gate 上的内核版本对应驱动是否支持热增删用户。
// 与 gate/agent.go hotUsers 保持一致，线 2 B 波次会扩展 sing-box 热更新，届时同步。
func (s *Server) gateKernelHotUsers(ctx context.Context, g *ent.Gate, kernel string) (string, error) {
	if g == nil || kernel == "" {
		return "unknown", nil
	}
	version := g.KernelPins[kernel]
	if version == "" {
		version = s.explicitDefault(ctx, kernel)
	}
	if version == "" {
		version = g.KernelsRunning[kernel]
	}
	if version == "" {
		version = s.defaultKernelVersion(ctx, kernel, g.Arch)
	}
	if version == "" {
		return "unknown", nil
	}
	drvSet, err := s.drivers(ctx)
	if err != nil {
		s.tasks.note("driver-read", err)
		return "unknown", err
	}
	s.tasks.note("driver-read", nil)
	_, text, err := drvSet.Select(kernel, version)
	if err != nil {
		return "unknown", nil
	}
	d, err := kernelconf.ParseDriver(text)
	if err != nil {
		return "unknown", nil
	}
	if d.Has("handler_users") {
		return "hot", nil
	}
	return "restart", nil
}

func mergeGateRestart(cur, next string) string {
	if cur == "" {
		return next
	}
	if cur == "restart" || next == "restart" {
		return "restart"
	}
	if cur == "unknown" || next == "unknown" {
		return "unknown"
	}
	return "hot"
}

func mergeCheckStatus(cur, next string) string {
	if cur == "" {
		return next
	}
	if cur == "failed" || next == "failed" {
		return "failed"
	}
	if cur == "unknown" || next == "unknown" {
		return "unknown"
	}
	return "passed"
}

func sortedMapKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func diffStringMaps(before, after map[string]bool) (added, removed []string) {
	a, r := diffStringSets(sortedMapKeys(before), sortedMapKeys(after))
	return nonNilStrings(a), nonNilStrings(r)
}

func subImpactLayout(p planned, plan *subout.Plan, items []subout.Item) (nodes map[string]bool, groups map[string][]string) {
	nodes = map[string]bool{}
	groups = map[string][]string{}
	if len(p.Entries) == 0 {
		return nodes, groups
	}
	used := subout.ReservedGroupSet(plan.Groups)
	names := make([]string, len(items))
	for i, e := range p.Entries {
		name := subout.UniqueName(e.Name, used)
		names[i] = name
		nodes[name] = true
	}
	laidOut, _ := plan.Layout(names, items)
	for _, g := range laidOut {
		if g.Hidden {
			continue
		}
		groups[g.Name] = slices.Clone(g.Members)
	}
	return nodes, groups
}

func formatGateReason(added, removed int) string {
	var parts []string
	if added > 0 {
		parts = append(parts, fmt.Sprintf("新增 %d 个用户凭据", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("移除 %d 个用户凭据", removed))
	}
	if len(parts) == 0 {
		return "无凭据变化"
	}
	return strings.Join(parts, "，")
}

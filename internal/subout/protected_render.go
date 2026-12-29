package subout

import (
	"slices"
	"strings"
)

const (
	// centerDirectGroupRef 是「中心直达」组的内部引用标识。
	centerDirectGroupRef = "center_direct"
	// CenterDirectExpectedStatus 是 /healthz 健康检查期望的 HTTP 状态码。
	CenterDirectExpectedStatus = "200"
	// protectedDirectIgnoredReason 是丢弃精确指向保护主机的 direct / bypass 用户条目时的告警文案。
	protectedDirectIgnoredReason = "中心域名已由系统单独保护，已忽略该直连条目"
	// singboxCenterDirectWarningReason 是 sing-box 不原生支持 fallback 时针对「中心直达」的降级告警文案。
	singboxCenterDirectWarningReason = "sing-box 不支持 fallback，『中心直达』按测速择优"
)

// protectPlan 返回过滤后的 Plan 副本：丢弃精确指向保护主机的 direct / bypass 用户条目，
// 并把每条丢弃写进 report.Warnings。入参 plan 不会被修改。
func protectPlan(plan *Plan, report *CompatibilityReport) *Plan {
	if plan == nil || len(plan.ProtectedHosts) == 0 {
		return plan
	}
	filtered := *plan
	filterRules := func(rules []Rule) []Rule {
		if len(rules) == 0 {
			return nil
		}
		out := make([]Rule, 0, len(rules))
		for _, r := range rules {
			isDirect := strings.EqualFold(strings.TrimSpace(r.Target), "direct")
			if !isDirect && !r.Bypass {
				r.Values = slices.Clone(r.Values)
				out = append(out, r)
				continue
			}
			kept := make([]string, 0, len(r.Values))
			for _, v := range r.Values {
				if _, matched := MatchesProtectedHost(plan.ProtectedHosts, r.Kind, v); matched {
					if report != nil {
						report.Warnings = append(report.Warnings, RuleImpact{
							ID:     r.ID,
							Name:   v,
							Reason: protectedDirectIgnoredReason,
						})
					}
					continue
				}
				kept = append(kept, v)
			}
			if len(kept) > 0 {
				r.Values = kept
				out = append(out, r)
			}
		}
		return out
	}
	filtered.Custom = filterRules(plan.Custom)
	filtered.Rules = filterRules(plan.Rules)
	return &filtered
}

// centerDirectProbeURL 优先使用中心层传入的 probeURL（保留非默认端口）；
// 为空时优先选用 Source=center_origin 的第一个保护主机拼接健康检查地址；
// 若没有 center_origin，则退而使用列表中的第一个有效保护主机。
func centerDirectProbeURL(hosts []ProtectedHost, probeURL string) string {
	if u := strings.TrimSpace(probeURL); u != "" {
		return u
	}
	chosen := ""
	for _, ph := range hosts {
		if ph.Source == "center_origin" {
			if h := normalizeProtectedHost(ph.Host); h != "" {
				chosen = h
				break
			}
		}
	}
	if chosen == "" {
		for _, ph := range hosts {
			if h := normalizeProtectedHost(ph.Host); h != "" {
				chosen = h
				break
			}
		}
	}
	if chosen == "" {
		return ""
	}
	if addr, ok := parseProtectedIP(chosen); ok && addr.Is6() {
		chosen = "[" + addr.String() + "]"
	}
	return "https://" + chosen + "/healthz"
}

func protectedLayoutRules(hosts []ProtectedHost) []layoutRule {
	if len(hosts) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(hosts))
	var out []layoutRule
	for _, ph := range hosts {
		if addr, ok := parseProtectedIP(ph.Host); ok {
			key := addr.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			mask := "/32"
			if addr.Is6() {
				mask = "/128"
			}
			out = append(out, layoutRule{
				Kind:   "ip_cidr",
				Values: []string{key + mask},
				Policy: GroupCenterDirect,
				Label:  GroupCenterDirect,
			})
			continue
		}
		h := normalizeProtectedHost(ph.Host)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, layoutRule{
			Kind:   "domain",
			Values: []string{h},
			Policy: GroupCenterDirect,
			Label:  GroupCenterDirect,
		})
	}
	return out
}

func centerDirectGroup(hosts []ProtectedHost, intervalSec int, probeURL string) (group, bool) {
	if len(hosts) == 0 {
		return group{}, false
	}
	probe := centerDirectProbeURL(hosts, probeURL)
	if probe == "" {
		return group{}, false
	}
	return group{
		Ref:         centerDirectGroupRef,
		Name:        GroupCenterDirect,
		Kind:        "fallback",
		Members:     []string{GroupDirect, GroupProxy},
		MemberRefs:  []string{"direct", "proxy"},
		TestURL:     probe,
		IntervalSec: intervalSec,
		Hidden:      true,
	}, true
}

func stripProtectedFromBypass(spec *bypassSpec, hosts []ProtectedHost) {
	if spec == nil || len(hosts) == 0 {
		return
	}
	filter := func(items []string, kind string) ([]string, map[string]bool) {
		if len(items) == 0 {
			return items, nil
		}
		out := make([]string, 0, len(items))
		seen := make(map[string]bool, len(items))
		for _, v := range items {
			if _, matched := MatchesProtectedHost(hosts, kind, v); matched {
				continue
			}
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		return out, seen
	}
	spec.Domains, spec.seenDomains = filter(spec.Domains, "domain")
	spec.DomainSuffixes, spec.seenSuffixes = filter(spec.DomainSuffixes, "domain_suffix")
	spec.CIDRs, spec.seenCIDRs = filter(spec.CIDRs, "ip_cidr")
}

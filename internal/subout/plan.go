package subout

import (
	"fmt"
	"slices"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

// AutoPoolEmptyReason 是自动池为空时写入兼容报告的原因；指向自动选择的规则改走 PROXY，用户仍可手选。
const AutoPoolEmptyReason = "没有可用的 VPS，自动选择已停用，相关规则改走 PROXY 手选"

// AirportPoolEmptyReason 是机场池为空时写入兼容报告的原因；指向机场自动选择的规则改走 PROXY，用户仍可手选。
const AirportPoolEmptyReason = "没有可用的机场节点，「机场 · 自动」已停用，相关规则改走 PROXY 手选"

// Plan 让全部格式、匹配预览与结构化订阅使用同一份分组和规则。
type Plan struct {
	ExcludedNodes          []NodeExclusion
	Warnings               []RuleImpact // 中心层判定的池子告警说明，原样并入兼容报告
	Groups                 []contracts.ProxyGroup
	InheritedGroupMinimums map[int]int // Minimum visible members for a group following the administrator.
	HiddenLines            []string
	Rules                  []Rule
	TestURL                string
	IntervalSec            int
	GroupURL               func(key string) string
	RuleSetURL             func(key, format string) string
	ManagedURL             string
	UpdateSec              int
	ClientUA               string // Raw client User-Agent for version compatibility warnings.
	Custom                 []Rule
	ProtectedHosts         []ProtectedHost // 中心主机与管理员登记的保护主机，渲染时置于全部用户规则之前。
	CenterProbeURL         string          // 中心自身的健康检查地址（含端口），由中心层按 centerOrigin 填入
}

const CustomRuleSetSec = 300
const CustomRuleSetName = "weir-custom"
const CustomLabel = "自定义清单"
const SingleProvider = "single"
const AutoProvider = "auto"
const AirportAutoProvider = "airport-auto"

// AirportAutoRef 是「机场 · 自动」隐藏策略组的引用 ID 与规则目标标识（与 AirportAutoProvider 同值但语义不同）。
const AirportAutoRef = "airport-auto"

// IsAirportRef 判断引用是否为外部机场节点（订阅源或手动节点）。
func IsAirportRef(ref string) bool {
	return strings.HasPrefix(ref, "source:") || strings.HasPrefix(ref, "manual:")
}

// IsSelectableMemberRef 判断引用是否可作为自建分组成员（自有节点、链式代理或机场节点）。
func IsSelectableMemberRef(ref string) bool {
	return strings.HasPrefix(ref, "node:") || strings.HasPrefix(ref, "chain:") || IsAirportRef(ref)
}

func isAirportItem(it Item) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(it.Type)), "external:") || IsAirportRef(it.Ref)
}

// SubscriptionProbeURL requires an authenticated HTTPS response from the probe target.
const SubscriptionProbeURL = "https://www.gstatic.com/generate_204"
const SubscriptionProbeTimeoutMS = 5000
const SubscriptionProbeExpectedStatus = "204"

// Ref 对应节点默认线路或用户自建链式线路；名称变化不改变引用。
type Item struct {
	// nil means the exit capability has not been established.
	UDP               *bool
	Link              string
	Type              string
	Ref               string
	EdgeCandidateCode string
	Health            string // ok | unknown | down；空值按 unknown 处理
	Auto              bool
	Direct            bool
}

func itemHealthTier(status string) int {
	switch status {
	case "ok":
		return 0
	case "down":
		return 2
	default:
		return 1
	}
}

func (it Item) isEdge() bool { return strings.TrimSpace(it.EdgeCandidateCode) != "" }

type Rule struct {
	ID     string
	Kind   string
	Values []string
	Target string
	Label  string
	Bypass bool
}

func CleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case ',', '=', ';', '#', '[', ']', '"', '\r', '\n', '\t':
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func itemsOf(links []string) []Item {
	out := make([]Item, len(links))
	for i, link := range links {
		out[i] = Item{Link: link, Auto: true, Direct: true}
	}
	return out
}

func linksOf(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Link
	}
	return out
}

type group struct {
	Ref, Name, Kind, Provider, TestURL string
	Members, MemberRefs                []string
	IntervalSec                        int
	Root                               bool
	Hidden                             bool
	HasEdge                            bool
	ToleranceMS                        int
}

type layoutRule struct {
	ID     string
	Kind   string
	Values []string
	Policy string
	Label  string
	Bypass bool
}

type layout struct {
	Groups         []group
	Rules          []layoutRule
	Final          string
	ProtectedHosts []ProtectedHost
	Warnings       []RuleImpact
}

func (p *Plan) reserved(used map[string]bool) {
	for _, name := range reservedGroupNames {
		used[name] = true
	}
	for _, g := range p.Groups {
		used[CleanLabel(g.Name)] = true
	}
	for _, name := range p.automaticGroupNames(nil) {
		used[name] = true
	}
}

func (p *Plan) automaticGroupNames(nodes []string) map[int]string {
	used := make(map[string]bool, len(reservedPolicyNames)+len(nodes)+len(p.Groups))
	for _, name := range reservedPolicyNames {
		used[name] = true
	}
	for _, name := range nodes {
		used[name] = true
	}
	for _, g := range p.Groups {
		used[CleanLabel(g.Name)] = true
	}
	names := map[int]string{}
	for _, g := range p.Groups {
		if g.Kind == "select" {
			continue
		}
		suffix := " · 自动选择"
		if g.Kind == "fallback" {
			suffix = " · 主备切换"
		}
		base := CleanLabel(g.Name) + suffix
		name := base
		for i := 2; used[name]; i++ {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		used[name], names[g.ID] = true, name
	}
	return names
}

func (p *Plan) layout(names []string, items []Item) layout {
	refs := map[string]string{}
	edgeByRef := map[string]bool{}
	type autoMember struct {
		name string
		ref  string
		tier int
	}
	var autoMembers []autoMember
	var airport, airportRefs []string
	var autoHasEdge bool
	for i, item := range items {
		isEdge := item.isEdge()
		if item.Ref != "" {
			refs[item.Ref] = names[i]
			if isEdge {
				edgeByRef[item.Ref] = true
			}
		}
		if isAirportItem(item) {
			airport = append(airport, names[i])
			airportRefs = append(airportRefs, item.Ref)
			continue
		}
		if item.Direct && item.Auto {
			autoMembers = append(autoMembers, autoMember{name: names[i], ref: item.Ref, tier: itemHealthTier(item.Health)})
			if isEdge {
				autoHasEdge = true
			}
		}
	}
	slices.SortStableFunc(autoMembers, func(a, b autoMember) int { return a.tier - b.tier })
	auto := make([]string, len(autoMembers))
	autoRefs := make([]string, len(autoMembers))
	for i, m := range autoMembers {
		auto[i], autoRefs[i] = m.name, m.ref
	}
	var custom, automatic []group
	automaticNames := p.automaticGroupNames(names)
	grouped := map[string]bool{}
	groupNames := map[string]string{}
	usedGroupNames := ReservedGroupSet(nil)
	for _, name := range automaticNames {
		usedGroupNames[name] = true
	}
	for _, g := range p.Groups {
		members, memberRefs := []string{}, []string{}
		seen := map[string]bool{}
		for _, ref := range g.Members {
			if name, ok := refs[ref]; ok && IsSelectableMemberRef(ref) && !seen[ref] {
				members, memberRefs = append(members, name), append(memberRefs, ref)
				seen[ref] = true
			}
		}
		minimum := p.InheritedGroupMinimums[g.ID]
		if len(members) < max(1, minimum) {
			continue
		}
		if minimum == 0 {
			for _, ref := range memberRefs {
				grouped[ref] = true
			}
		}
		ref := fmt.Sprintf("group:%d", g.ID)
		name := uniqueNodeName(CleanLabel(g.Name), usedGroupNames)
		groupNames[ref] = name
		provider := fmt.Sprintf("group-%d", g.ID)
		groupHasEdge := false
		for _, memberRef := range memberRefs {
			if edgeByRef[memberRef] {
				groupHasEdge = true
				break
			}
		}
		selection := group{Ref: ref, Name: name, Kind: "select", Members: members, MemberRefs: memberRefs, Provider: provider, HasEdge: groupHasEdge}
		if g.Kind != "select" {
			// 可见入口始终可手选节点，原自动策略作为默认成员保留。
			innerRef, innerName := ref+":auto", automaticNames[g.ID]
			automatic = append(automatic, group{Ref: innerRef, Name: innerName, Kind: g.Kind, Members: members, MemberRefs: memberRefs, Provider: provider, Hidden: true, HasEdge: groupHasEdge, TestURL: p.testURL(), IntervalSec: g.IntervalSeconds, ToleranceMS: g.ToleranceMS})
			selection.Members = append([]string{innerName}, members...)
			selection.MemberRefs = append([]string{innerRef}, memberRefs...)
		}
		custom = append(custom, selection)
	}
	out := layout{Final: GroupProxy, ProtectedHosts: p.ProtectedHosts}
	policy := func(r Rule) string {
		target := r.Target
		switch target {
		case "direct":
			return GroupDirect
		case "reject":
			return GroupReject
		case "auto":
			if len(auto) > 0 {
				return GroupAuto
			}
			return GroupProxy
		case AirportAutoRef:
			if len(airport) > 0 {
				return GroupAirportAuto
			}
			return GroupProxy
		case "", "proxy":
			return GroupProxy
		default:
			if strings.HasPrefix(target, "group:") {
				if name, ok := groupNames[target]; ok {
					return name
				}
				return GroupReject
			}
			if IsAirportRef(target) {
				if name, ok := refs[target]; ok {
					return name
				}
				return GroupReject
			}
			out.Warnings = append(out.Warnings, RuleImpact{
				ID:     r.ID,
				Name:   ruleRuleName(r),
				Reason: fmt.Sprintf("规则目标 %q 未识别，已回退到 %s", target, GroupProxy),
			})
			return GroupProxy
		}
	}
	root := group{Ref: "proxy", Name: GroupProxy, Kind: "select", Provider: SingleProvider, Root: true, Members: []string{}, MemberRefs: []string{}}
	if len(auto) > 0 {
		out.Groups = append(out.Groups, group{Ref: "auto", Name: GroupAuto, Kind: "url-test", Hidden: true, HasEdge: autoHasEdge, Members: auto, MemberRefs: autoRefs, Provider: AutoProvider, TestURL: p.testURL(), IntervalSec: contracts.DefaultGroupIntervalSeconds, ToleranceMS: 50})
		root.Members, root.MemberRefs = append(root.Members, GroupAuto), append(root.MemberRefs, "auto")
		if autoHasEdge {
			root.HasEdge = true
		}
	}
	if len(airport) > 0 {
		out.Groups = append(out.Groups, group{Ref: AirportAutoRef, Name: GroupAirportAuto, Kind: "url-test", Hidden: true, Members: airport, MemberRefs: airportRefs, Provider: AirportAutoProvider, TestURL: p.testURL(), IntervalSec: contracts.DefaultGroupIntervalSeconds, ToleranceMS: 50})
		root.Members, root.MemberRefs = append(root.Members, GroupAirportAuto), append(root.MemberRefs, AirportAutoRef)
	}
	out.Groups = append(out.Groups, custom...)
	out.Groups = append(out.Groups, automatic...)
	for _, g := range custom {
		root.Members, root.MemberRefs = append(root.Members, g.Name), append(root.MemberRefs, g.Ref)
		if g.HasEdge {
			root.HasEdge = true
		}
	}
	for i, it := range items {
		if !grouped[it.Ref] && !slices.Contains(p.HiddenLines, it.Ref) {
			root.Members, root.MemberRefs = append(root.Members, names[i]), append(root.MemberRefs, it.Ref)
			if it.isEdge() {
				root.HasEdge = true
			}
		}
	}
	out.Groups = append([]group{root}, out.Groups...)
	// 仅在存在保护主机时附加系统保护组；不加入 root.Members，避免 PROXY -> 中心直达 -> PROXY 成环。
	if pg, ok := centerDirectGroup(p.ProtectedHosts, p.interval(), p.CenterProbeURL); ok {
		out.Groups = append(out.Groups, pg)
	}
	out.Rules = append(out.Rules, protectedLayoutRules(p.ProtectedHosts)...)
	for _, r := range p.Custom {
		if len(r.Values) > 0 {
			out.Rules = append(out.Rules, layoutRule{ID: r.ID, Kind: r.Kind, Values: r.Values, Policy: policy(r), Label: CustomLabel, Bypass: r.Bypass})
		}
	}
	out.Rules = append(out.Rules, layoutRule{Kind: "ip_cidr", Values: privateCIDRs, Policy: GroupDirect, Label: "局域网与本机"})
	for _, r := range p.Rules {
		if len(r.Values) > 0 {
			out.Rules = append(out.Rules, layoutRule{ID: r.ID, Kind: r.Kind, Values: r.Values, Policy: policy(r), Label: r.Label, Bypass: r.Bypass})
		}
	}
	return out
}

func (p *Plan) testURL() string {
	if p.TestURL != "" {
		return p.TestURL
	}
	return contracts.GroupProbeURL
}
func (p *Plan) interval() int {
	if p.IntervalSec > 0 {
		return p.IntervalSec
	}
	return 1800
}
func (g group) testURL() string {
	if g.TestURL != "" {
		return g.TestURL
	}
	return contracts.GroupProbeURL
}
func (g group) interval() int {
	if g.IntervalSec > 0 {
		return g.IntervalSec
	}
	return contracts.DefaultGroupIntervalSeconds
}
func (g group) effectiveInterval() int {
	iv := g.interval()
	if g.HasEdge {
		return max(iv, contracts.DefaultEdgeGroupIntervalSeconds)
	}
	return iv
}

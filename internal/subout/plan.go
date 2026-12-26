package subout

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

// Plan 让全部格式、匹配预览与结构化订阅使用同一份分组和规则。
type Plan struct {
	ExcludedNodes          []NodeExclusion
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
}

const CustomRuleSetSec = 300
const CustomRuleSetName = "weir-custom"
const CustomLabel = "自定义清单"
const GroupAuto = "自动选择"
const GroupProxy = "PROXY"
const SingleProvider = "single"
const AutoProvider = "auto"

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
	Auto              bool
	Direct            bool
	Deprioritized     bool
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
	Groups []group
	Rules  []layoutRule
	Final  string
}

func (p *Plan) reserved(used map[string]bool) {
	for _, name := range []string{GroupProxy, GroupAuto, "DIRECT", "REJECT", "direct", "block", "proxy", "reject"} {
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
	used := map[string]bool{GroupProxy: true, GroupAuto: true, "DIRECT": true, "REJECT": true}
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
	var auto, autoRefs, direct, directRefs []string
	var autoHasEdge, directHasEdge bool
	for i, item := range items {
		isEdge := item.isEdge()
		if item.Ref != "" {
			refs[item.Ref] = names[i]
			if isEdge {
				edgeByRef[item.Ref] = true
			}
		}
		if item.Direct {
			direct = append(direct, names[i])
			directRefs = append(directRefs, item.Ref)
			if isEdge {
				directHasEdge = true
			}
		}
		if item.Direct && item.Auto {
			auto = append(auto, names[i])
			autoRefs = append(autoRefs, item.Ref)
			if isEdge {
				autoHasEdge = true
			}
		}
	}
	if len(auto) == 0 {
		auto, autoRefs, autoHasEdge = direct, directRefs, directHasEdge
	}
	// Capacity only changes the built-in automatic candidate order. Explicit
	// selections and user-defined fallback order retain their original meaning.
	deprioritized := map[string]bool{}
	for _, item := range items {
		deprioritized[item.Ref] = item.Deprioritized
	}
	order := make([]int, len(auto))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return !deprioritized[autoRefs[order[i]]] && deprioritized[autoRefs[order[j]]] })
	namesSorted, refsSorted := make([]string, len(auto)), make([]string, len(auto))
	for i, from := range order {
		namesSorted[i], refsSorted[i] = auto[from], autoRefs[from]
	}
	auto, autoRefs = namesSorted, refsSorted
	var custom, automatic []group
	automaticNames := p.automaticGroupNames(names)
	grouped := map[string]bool{}
	groupNames := map[string]string{}
	usedGroupNames := map[string]bool{GroupProxy: true, GroupAuto: true, "DIRECT": true, "REJECT": true, "direct": true, "block": true, "proxy": true, "reject": true}
	for _, name := range automaticNames {
		usedGroupNames[name] = true
	}
	for _, g := range p.Groups {
		members, memberRefs := []string{}, []string{}
		seen := map[string]bool{}
		for _, ref := range g.Members {
			if name, ok := refs[ref]; ok && (strings.HasPrefix(ref, "node:") || strings.HasPrefix(ref, "chain:")) && !seen[ref] {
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
	policy := func(target string) string {
		switch target {
		case "direct":
			return "DIRECT"
		case "reject":
			return "REJECT"
		case "auto":
			if len(auto) > 0 {
				return GroupAuto
			}
			return "REJECT"
		case "", "proxy":
			return GroupProxy
		default:
			if strings.HasPrefix(target, "group:") {
				if name, ok := groupNames[target]; ok {
					return name
				}
				return "REJECT"
			}
			return GroupProxy
		}
	}
	out := layout{Final: GroupProxy}
	root := group{Ref: "proxy", Name: GroupProxy, Kind: "select", Provider: SingleProvider, Root: true, Members: []string{}, MemberRefs: []string{}}
	if len(auto) > 0 {
		out.Groups = append(out.Groups, group{Ref: "auto", Name: GroupAuto, Kind: "url-test", Hidden: true, HasEdge: autoHasEdge, Members: auto, MemberRefs: autoRefs, Provider: AutoProvider, TestURL: p.testURL(), IntervalSec: contracts.DefaultGroupIntervalSeconds, ToleranceMS: 50})
		root.Members, root.MemberRefs = append(root.Members, GroupAuto), append(root.MemberRefs, "auto")
		if autoHasEdge {
			root.HasEdge = true
		}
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
	for _, r := range p.Custom {
		if len(r.Values) > 0 {
			out.Rules = append(out.Rules, layoutRule{ID: r.ID, Kind: r.Kind, Values: r.Values, Policy: policy(r.Target), Label: CustomLabel, Bypass: r.Bypass})
		}
	}
	out.Rules = append(out.Rules, layoutRule{Kind: "ip_cidr", Values: privateCIDRs, Policy: "DIRECT", Label: "局域网与本机"})
	for _, r := range p.Rules {
		if len(r.Values) > 0 {
			out.Rules = append(out.Rules, layoutRule{ID: r.ID, Kind: r.Kind, Values: r.Values, Policy: policy(r.Target), Label: r.Label, Bypass: r.Bypass})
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

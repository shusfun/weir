package subout

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/internal/subrender"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

// ErrGroupEmpty indicates the requested group key exists but has no compatible direct members.
var ErrGroupEmpty = errors.New("group has no available members")

// RenderPlan 按计划输出带分组与分流的订阅；plan 为空时与 Render 相同。
func RenderPlan(items []Item, target string, plan *Plan) ([]byte, string, error) {
	body, contentType, _, err := RenderPlanDetailed(items, target, plan)
	return body, contentType, err
}

// RenderPlanDetailed renders the compatible node subset and returns safe omission details.
func RenderPlanDetailed(items []Item, target string, plan *Plan) ([]byte, string, CompatibilityReport, error) {
	report := emptyReport(target)
	if !knownTarget(target) {
		return nil, "", report, fmt.Errorf("unsupported target %q", target)
	}
	items, report = compatibleItems(items, target)
	if target == "" || target == "base64" || target == "egern" {
		for _, item := range items {
			if item.UDP != nil && !*item.UDP {
				report.Warnings = append(report.Warnings, RuleImpact{ID: item.Ref, Name: "UDP 限制", Reason: "该线路出口不支持 UDP；此格式未映射逐节点 UDP 限制，请在客户端关闭该线路 UDP。"})
			}
			if target == "egern" {
				if w, ok := EgernLinkWarning(item.Link, item.Ref, "TLS 指纹"); ok {
					report.Warnings = append(report.Warnings, w)
				}
			}
		}
	}
	if target == "singbox" || target == "sing-box" {
		for _, item := range items {
			if item.UDP == nil || *item.UDP {
				continue
			}
			low := strings.ToLower(strings.TrimSpace(item.Link))
			if strings.HasPrefix(low, "hysteria2://") || strings.HasPrefix(low, "hy2://") || strings.HasPrefix(low, "tuic://") {
				report.Warnings = append(report.Warnings, RuleImpact{ID: item.Ref, Name: "UDP 限制", Reason: "该线路为纯 UDP 传输协议，sing-box 不支持设置仅 TCP；出口不支持 UDP，由服务端兜底拒绝 UDP 流量。"})
			}
		}
	}
	if plan != nil {
		report.ExcludedNodes = append(report.ExcludedNodes, plan.ExcludedNodes...)
	}
	protected := protectPlan(plan, &report)
	filtered := FilterPlanForCompatibility(protected, &report)
	if filtered != nil && target != "" && target != "base64" {
		report.Warnings = append(report.Warnings, filtered.Warnings...)
	}
	if filtered != nil && target != "" && target != "base64" && !slices.ContainsFunc(items, func(item Item) bool { return item.Direct && item.Auto && !isAirportItem(item) }) {
		report.Warnings = append(report.Warnings, RuleImpact{ID: "auto", Name: GroupAuto, Reason: AutoPoolEmptyReason})
		proxyAuto := func(rules []Rule) []Rule {
			out := make([]Rule, 0, len(rules))
			for _, rule := range rules {
				if rule.Target == "auto" {
					name := ruleRuleName(rule)
					report.AffectedRules = append(report.AffectedRules, RuleImpact{ID: rule.ID, Name: name, Reason: AutoPoolEmptyReason})
					rule.Target = "proxy"
				}
				out = append(out, rule)
			}
			return out
		}
		filtered.Custom = proxyAuto(filtered.Custom)
		filtered.Rules = proxyAuto(filtered.Rules)
	}
	if filtered != nil && target != "" && target != "base64" && !slices.ContainsFunc(items, isAirportItem) {
		airportAffected := false
		proxyAirport := func(rules []Rule) []Rule {
			out := make([]Rule, 0, len(rules))
			for _, rule := range rules {
				if rule.Target == AirportAutoRef {
					name := ruleRuleName(rule)
					report.AffectedRules = append(report.AffectedRules, RuleImpact{ID: rule.ID, Name: name, Reason: AirportPoolEmptyReason})
					rule.Target = "proxy"
					airportAffected = true
				}
				out = append(out, rule)
			}
			return out
		}
		filtered.Custom = proxyAirport(filtered.Custom)
		filtered.Rules = proxyAirport(filtered.Rules)
		if airportAffected {
			report.Warnings = append(report.Warnings, RuleImpact{ID: AirportAutoRef, Name: GroupAirportAuto, Reason: AirportPoolEmptyReason})
		}
	}
	if filtered != nil && (target == "singbox" || target == "sing-box") {
		if w, ok := SingboxVersionWarning(filtered.ClientUA); ok {
			report.Warnings = append(report.Warnings, w)
		}
		for _, g := range filtered.Groups {
			if g.Kind == "fallback" {
				report.Warnings = append(report.Warnings, RuleImpact{ID: fmt.Sprintf("group:%d", g.ID), Name: g.Name, Reason: subrender.FallbackWarningReason})
			}
		}
		if _, ok := centerDirectGroup(filtered.ProtectedHosts, filtered.interval(), filtered.CenterProbeURL); ok {
			report.Warnings = append(report.Warnings, RuleImpact{ID: centerDirectGroupRef, Name: GroupCenterDirect, Reason: singboxCenterDirectWarningReason})
		}
	}
	if len(items) == 0 {
		return nil, "", report, noCompatibleNodesError(report)
	}
	appendBypassCompatibilityWarnings(target, collectBypassFromPlan(filtered), &report)
	if planHasCNRuleSet(filtered) {
		switch {
		case target == "" || target == "base64":
			report.Warnings = append(report.Warnings, RuleImpact{Name: "国内网站规则集", Reason: "base64 仅含节点链接，无法下发国内域名规则集与分流设置。"})
		case filtered.RuleSetURL == nil:
			report.Warnings = append(report.Warnings, RuleImpact{Name: "国内网站规则集", Reason: "未提供远程规则集地址，已仅保留 geoip:cn 兜底。"})
		}
	}
	if plan == nil || target == "" || target == "base64" {
		b, contentType, err := renderRaw(linksOf(items), target)
		if err == nil {
			b, err = applyUDPBody(b, items, target)
		}
		return b, contentType, report, err
	}
	names := make([]string, len(items))
	for i := range names {
		names[i] = fmt.Sprintf("node-%d", i)
	}
	lay := filtered.layout(names, items)
	if len(lay.Groups[0].Members) == 0 {
		return nil, "", report, fmt.Errorf("%s：PROXY 没有可输出成员", target)
	}
	report.Warnings = append(report.Warnings, lay.Warnings...)
	switch target {
	case "clash", "mihomo":
		b, err := clashPlan(items, filtered)
		return b, "application/yaml; charset=utf-8", report, err
	case "singbox", "sing-box":
		b, err := singboxPlan(items, filtered)
		return b, "application/json", report, err
	case "surge", "loon", "quanx":
		b, err := iniPlan(items, target, filtered)
		return b, "text/plain; charset=utf-8", report, err
	case "shadowrocket":
		b, err := shadowrocketPlan(items, filtered)
		return b, "text/plain; charset=utf-8", report, err
	case "egern":
		b, err := egernPlan(items, filtered)
		return b, "application/yaml; charset=utf-8", report, err
	}
	// 通用链接列表（v2rayN 等）表达不了分组：按计划里的顺序给出节点
	b, contentType, err := renderRaw(linksOf(items), target)
	return b, contentType, report, err
}

// GroupBase64Detailed returns Base64-encoded node links for a specific group key (auto / single / group-<id>).
func GroupBase64Detailed(items []Item, plan *Plan, key string) ([]byte, int, error) {
	var report CompatibilityReport
	items, report = compatibleItems(items, "shadowrocket")
	if plan != nil {
		report.ExcludedNodes = append(report.ExcludedNodes, plan.ExcludedNodes...)
	}
	plan = FilterPlanForCompatibility(plan, &report)
	if plan == nil {
		plan = &Plan{}
	}
	names, err := shadowrocketNames(items, plan)
	if err != nil {
		return nil, 0, err
	}
	lay := plan.layout(names, items)
	if len(lay.Groups) == 0 || len(lay.Groups[0].Members) == 0 {
		return nil, 0, fmt.Errorf("PROXY 没有可输出成员: %w", ErrGroupEmpty)
	}
	nameToLink := make(map[string]string, len(names))
	for i, name := range names {
		nameToLink[name] = items[i].Link
	}
	var wanted []string
	if key == SingleProvider {
		for _, member := range lay.Groups[0].Members {
			if link, ok := nameToLink[member]; ok {
				wanted = append(wanted, link)
			}
		}
	} else {
		for _, g := range lay.Groups {
			if !g.Root && g.Provider == key {
				for _, member := range g.Members {
					if link, ok := nameToLink[member]; ok {
						wanted = append(wanted, link)
					}
				}
				break
			}
		}
	}
	if len(wanted) == 0 {
		return nil, 0, fmt.Errorf("节点列表 %s 没有可用成员: %w", key, ErrGroupEmpty)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(strings.Join(wanted, "\n")))
	return []byte(encoded), len(wanted), nil
}

func itemsForTarget(items []Item, target string) []Item {
	kept, _ := compatibleItems(items, target)
	return kept
}

func compatibleItems(items []Item, target string) ([]Item, CompatibilityReport) {
	report := emptyReport(target)
	kept := make([]Item, 0, len(items))
	for i, item := range items {
		if err := validateTargetLink(item.Link, target); err != nil {
			ref := item.Ref
			if ref == "" {
				ref = fmt.Sprintf("node:%d", i+1)
			}
			report.ExcludedNodes = append(report.ExcludedNodes, exclusionFor(item.Link, ref, err))
			continue
		}
		kept = append(kept, item)
	}
	report.IncludedNodes = len(kept)
	return kept, report
}

// FilterPlanForCompatibility removes references recorded in report from a plan and records their impacts.
func FilterPlanForCompatibility(plan *Plan, report *CompatibilityReport) *Plan {
	report.AffectedGroups = []GroupImpact{}
	report.AffectedRules = []RuleImpact{}
	if plan == nil {
		return nil
	}
	filtered := *plan
	if report.Target == "base64" || report.Target == "" {
		return &filtered
	}
	excluded := make(map[string]bool, len(report.ExcludedNodes))
	for _, node := range report.ExcludedNodes {
		excluded[node.Ref] = true
	}
	keptGroups := make(map[string]bool, len(plan.Groups))
	filtered.Groups = make([]contracts.ProxyGroup, 0, len(plan.Groups))
	for _, group := range plan.Groups {
		members := make([]string, 0, len(group.Members))
		removed := false
		for _, ref := range group.Members {
			if excluded[ref] {
				removed = true
				continue
			}
			members = append(members, ref)
		}
		minimum := max(1, plan.InheritedGroupMinimums[group.ID])
		removedGroup := len(members) < minimum
		if removed {
			reason := "已移除不兼容节点"
			if removedGroup {
				reason = "组内没有可导入节点，已移除该组"
				if len(members) > 0 {
					reason = "可导入节点不足两条，已移除继承分组"
				}
			}
			report.AffectedGroups = append(report.AffectedGroups, GroupImpact{ID: group.ID, Name: group.Name, Removed: removedGroup, Reason: reason})
		}
		if removedGroup {
			excluded[fmt.Sprintf("group:%d", group.ID)] = true
			excluded[fmt.Sprintf("group:%d:auto", group.ID)] = true
			continue
		}
		keptGroups[fmt.Sprintf("group:%d", group.ID)] = true
		group.Members = members
		filtered.Groups = append(filtered.Groups, group)
	}
	filtered.HiddenLines = make([]string, 0, len(plan.HiddenLines))
	for _, ref := range plan.HiddenLines {
		if !excluded[ref] {
			filtered.HiddenLines = append(filtered.HiddenLines, ref)
		}
	}
	filterRules := func(rules []Rule) []Rule {
		out := make([]Rule, 0, len(rules))
		for _, rule := range rules {
			if excluded[rule.Target] || (strings.HasPrefix(rule.Target, "group:") && !keptGroups[rule.Target]) {
				name := ruleRuleName(rule)
				report.AffectedRules = append(report.AffectedRules, RuleImpact{ID: rule.ID, Name: name, Reason: "目标分组当前无可用兼容节点，已改为拒绝连接"})
				rule.Target = "reject"
			}
			out = append(out, rule)
		}
		return out
	}
	filtered.Custom = filterRules(plan.Custom)
	filtered.Rules = filterRules(plan.Rules)
	return &filtered
}

func ruleRuleName(rule Rule) string {
	if len(rule.Values) > 0 && rule.Label == "" {
		return strings.Join(rule.Values, ", ")
	}
	if rule.Label != "" {
		return rule.Label
	}
	return rule.ID
}

func reservedNames(plan *Plan, extra ...string) map[string]bool {
	used := map[string]bool{}
	plan.reserved(used)
	for _, e := range extra {
		used[e] = true
	}
	return used
}

var privateCIDRs = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16"}

// ---- Clash / mihomo ----

func layoutHasGeoIP(lay layout) bool {
	for _, r := range lay.Rules {
		if r.Kind == "geoip" && len(r.Values) > 0 {
			return true
		}
	}
	return false
}

func layoutHasCNRuleSet(lay layout) bool {
	for _, r := range lay.Rules {
		if r.Kind == "rule_set" && slices.Contains(r.Values, CNDomainsRuleSetTag) {
			return true
		}
	}
	return false
}

func planHasCNRuleSet(plan *Plan) bool {
	if plan == nil {
		return false
	}
	for _, r := range plan.Rules {
		if r.Kind == "rule_set" && slices.Contains(r.Values, CNDomainsRuleSetTag) {
			return true
		}
	}
	return false
}

func clashRule(kind, value, policy string) string {
	switch kind {
	case "domain":
		return "DOMAIN," + value + "," + policy
	case "domain_suffix":
		return "DOMAIN-SUFFIX," + value + "," + policy
	case "domain_keyword":
		return "DOMAIN-KEYWORD," + value + "," + policy
	case "ip_cidr":
		return "IP-CIDR," + value + "," + policy + ",no-resolve"
	case "geoip":
		return "GEOIP," + strings.ToUpper(value) + "," + policy
	case "rule_set":
		return "RULE-SET," + value + "," + policy
	}
	return ""
}

func clashPlan(items []Item, plan *Plan) ([]byte, error) {
	used := reservedNames(plan)
	proxies, names, err := clashProxies(linksOf(items), used)
	if err != nil {
		return nil, err
	}
	applyClashUDP(proxies, items)
	lay := plan.layout(names, items)
	cfg := map[string]any{"mixed-port": 7890, "mode": "rule"}
	if len(lay.Groups[0].Members) == 0 {
		return nil, fmt.Errorf("PROXY 没有可输出成员")
	}
	var groups []any
	for _, g := range lay.Groups {
		m := map[string]any{"name": g.Name, "type": g.Kind, "hidden": g.Hidden, "empty-fallback": GroupReject, "proxies": g.Members}
		if g.Kind != "select" {
			m["url"], m["interval"], m["lazy"] = g.testURL(), g.effectiveInterval(), true
			m["timeout"], m["expected-status"] = SubscriptionProbeTimeoutMS, SubscriptionProbeExpectedStatus
			if g.Ref == centerDirectGroupRef {
				m["expected-status"] = CenterDirectExpectedStatus
			}
			if g.Kind == "url-test" {
				m["tolerance"] = g.ToleranceMS
			}
		}
		groups = append(groups, m)
	}
	cfg["proxies"] = proxies
	ruleProviders := map[string]any{}
	rules := []string{}
	for _, r := range lay.Rules {
		for _, v := range r.Values {
			if r.Kind == "rule_set" {
				if v != CNDomainsRuleSetTag || plan.RuleSetURL == nil {
					continue
				}
				if _, exists := ruleProviders[v]; !exists {
					// 直连失败时经「中心直达」fallback 回 PROXY，避免规则集卡死。
					proxy := GroupDirect
					if _, ok := centerDirectGroup(plan.ProtectedHosts, plan.interval(), plan.CenterProbeURL); ok {
						proxy = GroupCenterDirect
					}
					ruleProviders[v] = subrender.BuildClashHTTPRuleProvider("domain", "text", plan.RuleSetURL(v, "clash"), "./ruleset/"+v+".txt", proxy)
				}
			}
			if line := clashRule(r.Kind, v, r.Policy); line != "" {
				rules = append(rules, line)
			}
		}
	}
	hasCNProvider := ruleProviders[CNDomainsRuleSetTag] != nil
	hasGeoIP := layoutHasGeoIP(lay)
	bypass := collectBypass(lay)
	if bypass.hasDomains() || hasGeoIP || hasCNProvider {
		cfg["dns"] = clashDNS(bypass, hasCNProvider, hasGeoIP)
	} else if clashHasDomainServer(proxies) {
		cfg["dns"] = clashProxyServerDNS()
	}
	if bypass.hasCIDRs() {
		cfg["tun"] = clashBypassTUN(bypass)
	}
	if len(ruleProviders) > 0 {
		cfg["rule-providers"] = ruleProviders
	}
	cfg["proxy-groups"] = groups
	cfg["rules"] = append(rules, "MATCH,"+lay.Final)
	return yaml.Marshal(cfg)
}

func clashProxyServerDNS() map[string]any {
	return map[string]any{
		"enable":                  true,
		"default-nameserver":      subrender.DomesticPlainDNS(),
		"proxy-server-nameserver": subrender.DomesticPlainDNS(),
	}
}

func clashHasDomainServer(proxies []map[string]any) bool {
	for _, p := range proxies {
		host, _ := p["server"].(string)
		host = strings.TrimSpace(strings.Trim(host, "[]"))
		if host == "" {
			continue
		}
		if net.ParseIP(host) == nil {
			return true
		}
	}
	return false
}

func isGroupName(lay layout, name string) bool {
	for _, g := range lay.Groups {
		if g.Name == name {
			return true
		}
	}
	return false
}

// ---- sing-box ----

func singboxPlan(items []Item, plan *Plan) ([]byte, error) {
	out, endpoints, names, err := singboxNodes(linksOf(items), reservedNames(plan, "direct", "block", "proxy"))
	if err != nil {
		return nil, err
	}
	applySingboxUDP(out, names, items)
	return singboxLayoutWithOutbounds(out, endpoints, plan.layout(names, items), plan.RuleSetURL)
}

func singboxLayout(items []Item, plan *Plan, lay layout) ([]byte, error) {
	out, endpoints, names, err := singboxNodes(linksOf(items), reservedNames(plan, "direct", "block", "proxy"))
	if err != nil {
		return nil, err
	}
	applySingboxUDP(out, names, items)
	var ruleSetURL func(key, format string) string
	if plan != nil {
		ruleSetURL = plan.RuleSetURL
	}
	return singboxLayoutWithOutbounds(out, endpoints, lay, ruleSetURL)
}

func singboxDomesticDNSServers(domesticPlain []string) ([]map[string]any, error) {
	if len(domesticPlain) == 0 {
		return nil, errors.New("domestic plain DNS list is empty")
	}
	servers := []map[string]any{
		subrender.SingboxDNSServerMap(subrender.SingboxDNSServerSpec{Tag: "dns-cn", Type: "https", Server: domesticPlain[0]}),
	}
	if len(domesticPlain) >= 2 {
		servers = append(servers, subrender.SingboxDNSServerMap(subrender.SingboxDNSServerSpec{Tag: "dns-cn-backup", Type: "udp", Server: domesticPlain[1]}))
	}
	return servers, nil
}

func singboxLayoutWithOutbounds(out, endpoints []map[string]any, lay layout, ruleSetURL func(key, format string) string) ([]byte, error) {
	tag := func(policy string) string {
		if policy == GroupDirect {
			return "direct"
		}
		return policy
	}
	var groups []map[string]any
	for _, g := range lay.Groups {
		members := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			members = append(members, tag(m))
		}
		if subrender.SingboxGroupType(g.Kind) == "urltest" {
			iv := g.effectiveInterval()
			groups = append(groups, map[string]any{"type": "urltest", "tag": g.Name, "outbounds": members, "url": g.testURL(), "interval": strconv.Itoa(iv) + "s", "idle_timeout": strconv.Itoa(max(1800, iv)) + "s", "tolerance": g.ToleranceMS})
		} else {
			groups = append(groups, map[string]any{"type": "selector", "tag": g.Name, "outbounds": members, "default": members[0]})
		}
	}
	out = append(append(groups, out...), map[string]any{"type": "direct", "tag": "direct"})
	rules := []map[string]any{{"action": "sniff"}}
	sets := []map[string]any{}
	addedSet := map[string]bool{}
	for _, r := range lay.Rules {
		var rule map[string]any
		switch r.Kind {
		case "domain":
			rule = map[string]any{"domain": r.Values}
		case "domain_suffix":
			rule = map[string]any{"domain_suffix": r.Values}
		case "domain_keyword":
			rule = map[string]any{"domain_keyword": r.Values}
		case "ip_cidr":
			rule = map[string]any{"ip_cidr": r.Values}
		case "rule_set":
			var tags []string
			for _, rsTag := range r.Values {
				if rsTag != CNDomainsRuleSetTag || ruleSetURL == nil {
					continue
				}
				tags = append(tags, rsTag)
				if !addedSet[rsTag] {
					addedSet[rsTag] = true
					// sing-box 1.14+ replaces deprecated download_detour with shared http_clients.
					sets = append(sets, subrender.BuildSingboxRemoteRuleSet(rsTag, ruleSetURL(rsTag, "singbox")))
				}
			}
			if len(tags) == 0 {
				continue
			}
			rule = map[string]any{"rule_set": tags}
		case "geoip":
			for _, country := range r.Values {
				if country != "cn" {
					return nil, fmt.Errorf("sing-box：不支持 GeoIP %s", country)
				}
			}
			rule = map[string]any{"rule_set": []string{GeoIPCNRuleSetTag}}
			if !addedSet[GeoIPCNRuleSetTag] {
				addedSet[GeoIPCNRuleSetTag] = true
				sets = append(sets, InlineGeoIPCNRuleSet())
			}
		default:
			continue
		}
		if r.Policy == GroupReject {
			rule["action"] = "reject"
		} else {
			rule["outbound"] = tag(r.Policy)
		}
		rules = append(rules, rule)
	}
	route := map[string]any{"rules": rules, "auto_detect_interface": true}
	final := tag(lay.Final)
	if final == GroupReject {
		// sing-box 1.11+ uses rule action "reject" instead of legacy block outbound.
		rules = append(rules, map[string]any{"action": "reject"})
		route["rules"] = rules
	} else {
		route["final"] = final
	}
	cfg := map[string]any{"outbounds": out, "route": route}
	bypass := collectBypass(lay)
	if layoutHasGeoIP(lay) || addedSet[CNDomainsRuleSetTag] || bypass.hasDomains() {
		// sing-box 1.12+ typed DNS server format (legacy address field removed in 1.14).
		// Default/final DNS uses domestic DoH so CN GeoIP evaluation never uses overseas answers.
		dnsServers, err := singboxDomesticDNSServers(subrender.DomesticPlainDNS())
		if err != nil {
			return nil, err
		}
		dnsRules := []map[string]any{}
		if bypass.hasDomains() {
			dnsServers = append(dnsServers, subrender.SingboxDNSServerMap(subrender.SingboxDNSServerSpec{Tag: "dns-system", Type: "local"}))
			br := map[string]any{"server": "dns-system"}
			if len(bypass.Domains) > 0 {
				br["domain"] = slices.Clone(bypass.Domains)
			}
			if len(bypass.DomainSuffixes) > 0 {
				br["domain_suffix"] = slices.Clone(bypass.DomainSuffixes)
			}
			dnsRules = append(dnsRules, br)
		}
		if addedSet[CNDomainsRuleSetTag] {
			dnsRules = append(dnsRules, map[string]any{"rule_set": []string{CNDomainsRuleSetTag}, "server": "dns-cn"})
		}
		cfg["dns"] = subrender.BuildSingboxDNSMap(dnsServers, dnsRules, "dns-cn")
		route["default_domain_resolver"] = subrender.SingboxDefaultDomainResolver("dns-cn")
	}
	if len(sets) > 0 {
		route["rule_set"] = sets
	}
	if addedSet[CNDomainsRuleSetTag] {
		// Explicit direct HTTP client avoids circular proxy dependency during cold start
		// and avoids sing-box 1.14+ deprecation warnings for implicit default HTTP client.
		cfg["http_clients"] = []map[string]any{
			// 1.14 拒绝 detour 指向空 direct 出站；省略 detour 可正常直连启动。
			{"tag": subrender.RuleSetHTTPClientTag},
		}
		// Persist downloaded remote rule-sets across restarts so transient failures do not block boot.
		cfg["experimental"] = map[string]any{
			"cache_file": map[string]any{"enabled": true},
		}
	}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// ---- Surge / Loon / QuanX ----

func iniPlan(items []Item, target string, plan *Plan) ([]byte, error) {
	lines, names, sections, err := iniNodes(linksOf(items), target, reservedNames(plan, "direct", "reject"))
	if err != nil {
		return nil, err
	}
	applyINIUDP(lines, items, target)
	lay := plan.layout(names, items)
	if target == "quanx" {
		return quanxPlan(lines, lay, plan)
	}
	var b strings.Builder
	if target == "surge" && plan.ManagedURL != "" {
		fmt.Fprintf(&b, "#!MANAGED-CONFIG %s interval=%d strict=false\n\n", plan.ManagedURL, max(plan.UpdateSec, 3600))
	}
	bypass := collectBypass(lay)
	b.WriteString("[General]\nproxy-test-url = " + plan.testURL() + "\n")
	if layoutHasGeoIP(lay) || (layoutHasCNRuleSet(lay) && plan.RuleSetURL != nil) || bypass.hasDomains() {
		writeINIDNSGeneral(&b, target)
	}
	writeINIBypassGeneral(&b, target, bypass)
	b.WriteString("\n[Proxy]\n" + strings.Join(lines, "\n") + "\n\n[Proxy Group]\n")
	for _, g := range lay.Groups {
		fmt.Fprintf(&b, "%s = %s, %s", g.Name, g.Kind, strings.Join(g.Members, ", "))
		if g.Kind != "select" {
			if target != "surge" {
				fmt.Fprintf(&b, ", url=%s", g.testURL())
			}
			fmt.Fprintf(&b, ", interval=%d", g.effectiveInterval())
			if g.Kind == "url-test" {
				fmt.Fprintf(&b, ", tolerance=%d", g.ToleranceMS)
			}
		}
		if target == "surge" && g.Hidden {
			b.WriteString(", hidden=true")
		}
		b.WriteByte('\n')
	}
	var remoteRules []string
	b.WriteString("\n[Rule]\n")
	for _, r := range lay.Rules {
		for _, v := range r.Values {
			switch r.Kind {
			case "domain":
				fmt.Fprintf(&b, "DOMAIN, %s, %s\n", v, r.Policy)
			case "domain_suffix":
				fmt.Fprintf(&b, "DOMAIN-SUFFIX, %s, %s\n", v, r.Policy)
			case "domain_keyword":
				fmt.Fprintf(&b, "DOMAIN-KEYWORD, %s, %s\n", v, r.Policy)
			case "ip_cidr":
				kw := "IP-CIDR"
				if strings.Contains(v, ":") {
					kw = "IP-CIDR6"
				}
				fmt.Fprintf(&b, "%s, %s, %s, no-resolve\n", kw, v, r.Policy)
			case "rule_set":
				if v != CNDomainsRuleSetTag || plan.RuleSetURL == nil {
					continue
				}
				u := plan.RuleSetURL(v, target)
				if target == "loon" {
					remoteRules = append(remoteRules, fmt.Sprintf("%s, policy=%s, tag=%s, enabled=true", u, r.Policy, v))
				} else {
					fmt.Fprintf(&b, "DOMAIN-SET, %s, %s, update-interval=86400\n", u, r.Policy)
				}
			case "geoip":
				fmt.Fprintf(&b, "GEOIP, %s, %s\n", strings.ToUpper(v), r.Policy)
			}
		}
	}
	fmt.Fprintf(&b, "FINAL, %s\n", lay.Final)
	if len(remoteRules) > 0 {
		b.WriteString("\n[Remote Rule]\n" + strings.Join(remoteRules, "\n") + "\n")
	}
	if len(sections) > 0 {
		b.WriteString("\n" + strings.Join(sections, "\n\n"))
	} else {
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}

// ---- Shadowrocket ----

func shadowrocketNames(items []Item, plan *Plan) ([]string, error) {
	parsed, err := subscription.ParseLinks(linksOf(items))
	if err != nil || len(parsed.Nodes) != len(items) || len(parsed.Skipped) > 0 {
		return nil, fmt.Errorf("invalid shadowrocket node")
	}
	used := reservedNames(plan, "direct", "reject")
	names := make([]string, len(parsed.Nodes))
	for i, n := range parsed.Nodes {
		names[i] = uniqueNodeName(iniNodeName(n.Remark), used)
	}
	return names, nil
}

func shadowrocketPlan(items []Item, plan *Plan) ([]byte, error) {
	names, err := shadowrocketNames(items, plan)
	if err != nil {
		return nil, err
	}
	lay := plan.layout(names, items)
	var b strings.Builder
	bypass := collectBypass(lay)
	b.WriteString("[General]\nbypass-system = true\nproxy-test-url = " + plan.testURL() + "\n")
	if layoutHasGeoIP(lay) || (layoutHasCNRuleSet(lay) && plan.RuleSetURL != nil) || bypass.hasDomains() {
		writeINIDNSGeneral(&b, "shadowrocket")
	}
	writeINIBypassGeneral(&b, "shadowrocket", bypass)
	if plan.GroupURL == nil {
		b.WriteString("\n[Proxy]\n")
		for i, item := range items {
			fmt.Fprintf(&b, "%s = %s\n", names[i], item.Link)
		}
	}
	b.WriteString("\n[Proxy Group]\n")
	for _, g := range lay.Groups {
		opts := []string{g.Kind}
		if plan.GroupURL != nil {
			var fixed, nodes []string
			for _, member := range g.Members {
				if isGroupName(lay, member) || member == GroupDirect || member == GroupReject {
					fixed = append(fixed, member)
				} else {
					nodes = append(nodes, member)
				}
			}
			opts = append(opts, fixed...)
			if len(nodes) > 0 {
				opts = append(opts, "policy-path="+plan.GroupURL(g.Provider))
			}
		} else {
			opts = append(opts, g.Members...)
		}
		if g.Kind != "select" {
			opts = append(opts, "url="+g.testURL(), fmt.Sprintf("interval=%d", g.effectiveInterval()), "timeout=5")
			if g.Kind == "url-test" {
				opts = append(opts, fmt.Sprintf("tolerance=%d", g.ToleranceMS))
			}
		}
		fmt.Fprintf(&b, "%s = %s\n", g.Name, strings.Join(opts, ", "))
	}
	b.WriteString("\n[Rule]\n")
	for _, r := range lay.Rules {
		for _, v := range r.Values {
			switch r.Kind {
			case "domain":
				fmt.Fprintf(&b, "DOMAIN, %s, %s\n", v, r.Policy)
			case "domain_suffix":
				fmt.Fprintf(&b, "DOMAIN-SUFFIX, %s, %s\n", v, r.Policy)
			case "domain_keyword":
				fmt.Fprintf(&b, "DOMAIN-KEYWORD, %s, %s\n", v, r.Policy)
			case "ip_cidr":
				kw := "IP-CIDR"
				if strings.Contains(v, ":") {
					kw = "IP-CIDR6"
				}
				fmt.Fprintf(&b, "%s, %s, %s, no-resolve\n", kw, v, r.Policy)
			case "rule_set":
				if v != CNDomainsRuleSetTag || plan.RuleSetURL == nil {
					continue
				}
				u := plan.RuleSetURL(v, "shadowrocket")
				fmt.Fprintf(&b, "DOMAIN-SET, %s, %s, update-interval=86400\n", u, r.Policy)
			case "geoip":
				fmt.Fprintf(&b, "GEOIP, %s, %s\n", strings.ToUpper(v), r.Policy)
			}
		}
	}
	fmt.Fprintf(&b, "FINAL, %s\n", lay.Final)
	return []byte(b.String()), nil
}

func quanxPlan(lines []string, lay layout, plan *Plan) ([]byte, error) {
	probe, err := sharedProbeURL(lay, "QuanX")
	if err != nil {
		return nil, err
	}
	if probe == "" && len(lay.ProtectedHosts) > 0 {
		probe = plan.testURL()
	}
	policy := func(p string) string {
		switch p {
		case GroupDirect:
			return "direct"
		case GroupReject:
			return "reject"
		}
		return p
	}
	var b strings.Builder
	bypass := collectBypass(lay)
	b.WriteString("[general]\nserver_check_url = " + probe + "\n")
	writeQuanxBypassGeneral(&b, bypass)
	if layoutHasGeoIP(lay) || (layoutHasCNRuleSet(lay) && plan.RuleSetURL != nil) || bypass.hasDomains() {
		// Quantumult X：启用 doh-server 后会忽略系统 DNS 与普通 server，仅保留国内 DoH 确保 geoip,cn 走国内解析。
		b.WriteString("\n[dns]\nno-system\n")
		for _, srv := range subrender.DomesticPlainDNS() {
			fmt.Fprintf(&b, "server = %s\n", srv)
		}
		fmt.Fprintf(&b, "doh-server = %s\n", strings.Join(subrender.DomesticDoHServers(), ", "))
	}
	b.WriteString("\n[server_local]\n" + strings.Join(lines, "\n") + "\n\n[policy]\n")
	for _, g := range lay.Groups {
		members := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			members = append(members, policy(m))
		}
		if g.Kind == "url-test" {
			fmt.Fprintf(&b, "url-latency-benchmark=%s, %s, check-interval=%d, tolerance=%d\n", g.Name, strings.Join(members, ", "), g.effectiveInterval(), g.ToleranceMS)
		} else if g.Kind == "fallback" {
			fmt.Fprintf(&b, "available=%s, %s, check-interval=%d\n", g.Name, strings.Join(members, ", "), g.effectiveInterval())
		} else {
			fmt.Fprintf(&b, "static=%s, %s\n", g.Name, strings.Join(members, ", "))
		}
	}
	var filterRemote []string
	b.WriteString("\n[filter_local]\n")
	for _, r := range lay.Rules {
		for _, v := range r.Values {
			switch r.Kind {
			case "domain":
				fmt.Fprintf(&b, "host, %s, %s\n", v, policy(r.Policy))
			case "domain_suffix":
				fmt.Fprintf(&b, "host-suffix, %s, %s\n", v, policy(r.Policy))
			case "domain_keyword":
				fmt.Fprintf(&b, "host-keyword, %s, %s\n", v, policy(r.Policy))
			case "ip_cidr":
				kw := "ip-cidr"
				if strings.Contains(v, ":") {
					kw = "ip6-cidr"
				}
				fmt.Fprintf(&b, "%s, %s, %s\n", kw, v, policy(r.Policy))
			case "rule_set":
				if v != CNDomainsRuleSetTag || plan.RuleSetURL == nil {
					continue
				}
				u := plan.RuleSetURL(v, "quanx")
				filterRemote = append(filterRemote, fmt.Sprintf("%s, tag=%s, force-policy=%s, update-interval=86400, enabled=true", u, v, policy(r.Policy)))
			case "geoip":
				fmt.Fprintf(&b, "geoip, %s, %s\n", strings.ToLower(v), policy(r.Policy))
			}
		}
	}
	fmt.Fprintf(&b, "final, %s\n", policy(lay.Final))
	if len(filterRemote) > 0 {
		b.WriteString("\n[filter_remote]\n" + strings.Join(filterRemote, "\n") + "\n")
	}
	return []byte(b.String()), nil
}

// ---- Egern ----

func egernPlan(items []Item, plan *Plan) ([]byte, error) {
	proxies, names, err := egernNodes(linksOf(items), reservedNames(plan))
	if err != nil {
		return nil, err
	}
	lay := plan.layout(names, items)
	probe, err := sharedProbeURL(lay, "Egern")
	if err != nil {
		return nil, err
	}
	if probe == "" && len(lay.ProtectedHosts) > 0 {
		probe = plan.testURL()
	}
	var groups []any
	for _, g := range lay.Groups {
		kind := g.Kind
		if kind == "url-test" {
			kind = "auto_test"
		}
		body := map[string]any{"name": g.Name, "policies": g.Members, "hidden": g.Hidden}
		if kind != "select" {
			body["interval"] = g.effectiveInterval()
			if kind == "auto_test" {
				body["tolerance"] = g.ToleranceMS
			}
		}
		groups = append(groups, map[string]any{kind: body})
	}
	rules := []any{}
	for _, r := range lay.Rules {
		for _, v := range r.Values {
			switch r.Kind {
			case "domain":
				rules = append(rules, map[string]any{"domain": map[string]any{"match": v, "policy": r.Policy}})
			case "domain_keyword":
				rules = append(rules, map[string]any{"domain_keyword": map[string]any{"match": v, "policy": r.Policy}})
			case "domain_suffix":
				rules = append(rules, map[string]any{"domain_suffix": map[string]any{"match": v, "policy": r.Policy}})
			case "ip_cidr":
				rules = append(rules, map[string]any{"ip_cidr": map[string]any{"match": v, "policy": r.Policy, "no_resolve": true}})
			case "rule_set":
				if v != CNDomainsRuleSetTag || plan.RuleSetURL == nil {
					continue
				}
				u := plan.RuleSetURL(v, "egern")
				rules = append(rules, map[string]any{"rule_set": map[string]any{"match": u, "policy": r.Policy, "update_interval": 86400}})
			case "geoip":
				rules = append(rules, map[string]any{"geoip": map[string]any{"match": strings.ToUpper(v), "policy": r.Policy}})
			}
		}
	}
	rules = append(rules, map[string]any{"default": map[string]any{"policy": lay.Final}})
	// Egern general.dns_server 并发竞速，仅放国内 DNS 避免海外结果抢答导致 GEOIP,CN 失判。
	general := map[string]any{"http_test_url": probe, "dns_server": subrender.DomesticPlainDNS(), "ipv6": subrender.DefaultDNSIPv6}
	doc := map[string]any{"general": general, "proxies": proxies, "policy_groups": groups, "rules": rules}
	applyEgernBypass(doc, general, collectBypass(lay))
	return yaml.Marshal(doc)
}

// Layout 给 Weir 自己的格式用：按节点名排出各组与规则（names 与 items 一一对应，由调用方保证唯一）。
// 与其它格式一样先经 protectPlan 丢弃精确指向保护主机的直连条目；告警由其它格式的渲染报告给出。
func (p *Plan) Layout(names []string, items []Item) ([]contracts.WeirGroup, []contracts.WeirRule) {
	lay := protectPlan(p, nil).layout(names, items)
	groups := make([]contracts.WeirGroup, 0, len(lay.Groups))
	for _, g := range lay.Groups {
		iv := g.IntervalSec
		if g.Kind != "select" && g.HasEdge {
			iv = g.effectiveInterval()
		}
		groups = append(groups, contracts.WeirGroup{Ref: g.Ref, Name: g.Name, Kind: g.Kind, Members: g.Members, MemberRefs: g.MemberRefs, ProbeURL: g.TestURL, IntervalSeconds: iv, Hidden: g.Hidden, ToleranceMS: g.ToleranceMS})
	}
	rules := []contracts.WeirRule{}
	for _, r := range lay.Rules {
		rules = append(rules, contracts.WeirRule{Kind: r.Kind, Values: r.Values, Policy: r.Policy, Bypass: r.Bypass && r.Policy == GroupDirect})
	}
	return groups, append(rules, contracts.WeirRule{Kind: "final", Policy: lay.Final})
}

// 这两种格式只提供全局探测地址，不能把多个不同地址静默合并。
func sharedProbeURL(lay layout, format string) (string, error) {
	probe := ""
	for _, g := range lay.Groups {
		if g.Kind == "select" || g.Ref == centerDirectGroupRef {
			continue
		}
		if probe != "" && probe != g.testURL() {
			return "", fmt.Errorf("%s：分组「%s」的探测地址与其他组不同，该格式只能设置一个探测地址", format, g.Name)
		}
		probe = g.testURL()
	}
	return probe, nil
}

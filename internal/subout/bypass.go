package subout

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

var (
	defaultBypassPrivateCIDRs = []string{"10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16"}
	defaultSurgeSkipProxy     = []string{"127.0.0.1", "192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12", "100.64.0.0/10", "localhost", "*.local"}
	defaultEgernBypassProxy   = []string{"*.local", "localhost", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16"}
	defaultClashFakeIPFilter  = []string{"*.lan", "*.local", "*.localdomain", "*.arpa", "localhost", "time.*.com", "ntp.*.com", "+.pool.ntp.org"}
	defaultClashSystemDomains = []string{"+.lan", "+.local", "+.localdomain", "+.arpa"}
)

type bypassSpec struct {
	Domains        []string
	DomainSuffixes []string
	CIDRs          []string
	seenDomains    map[string]bool
	seenSuffixes   map[string]bool
	seenCIDRs      map[string]bool
}

func (b *bypassSpec) add(kind string, values []string) {
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		switch kind {
		case "domain":
			if b.seenDomains == nil {
				b.seenDomains = map[string]bool{}
			}
			if !b.seenDomains[v] {
				b.seenDomains[v] = true
				b.Domains = append(b.Domains, v)
			}
		case "domain_suffix":
			if b.seenSuffixes == nil {
				b.seenSuffixes = map[string]bool{}
			}
			if !b.seenSuffixes[v] {
				b.seenSuffixes[v] = true
				b.DomainSuffixes = append(b.DomainSuffixes, v)
			}
		case "ip_cidr":
			if b.seenCIDRs == nil {
				b.seenCIDRs = map[string]bool{}
			}
			if !b.seenCIDRs[v] {
				b.seenCIDRs[v] = true
				b.CIDRs = append(b.CIDRs, v)
			}
		}
	}
}

func (b bypassSpec) hasDomains() bool { return len(b.Domains) > 0 || len(b.DomainSuffixes) > 0 }
func (b bypassSpec) hasCIDRs() bool   { return len(b.CIDRs) > 0 }
func (b bypassSpec) empty() bool      { return !b.hasDomains() && !b.hasCIDRs() }
func (b bypassSpec) count() int       { return len(b.Domains) + len(b.DomainSuffixes) + len(b.CIDRs) }

func collectBypass(lay layout) bypassSpec {
	var spec bypassSpec
	for _, r := range lay.Rules {
		if r.Bypass && r.Policy == "DIRECT" {
			spec.add(r.Kind, r.Values)
		}
	}
	return spec
}

func collectBypassFromPlan(plan *Plan) bypassSpec {
	var spec bypassSpec
	if plan == nil {
		return spec
	}
	for _, r := range plan.Custom {
		if r.Bypass && r.Target == "direct" {
			spec.add(r.Kind, r.Values)
		}
	}
	for _, r := range plan.Rules {
		if r.Bypass && r.Target == "direct" {
			spec.add(r.Kind, r.Values)
		}
	}
	return spec
}

func appendUniqueStrings(groups ...[]string) []string {
	out := make([]string, 0)
	seen := map[string]bool{}
	for _, group := range groups {
		for _, item := range group {
			item = strings.TrimSpace(item)
			if item == "" || seen[item] {
				continue
			}
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

func clashBypassDomainPatterns(spec bypassSpec) []string {
	patterns := make([]string, 0, len(spec.Domains)+len(spec.DomainSuffixes))
	for _, d := range spec.Domains {
		patterns = append(patterns, d)
	}
	for _, s := range spec.DomainSuffixes {
		patterns = append(patterns, "+."+s)
	}
	return appendUniqueStrings(patterns)
}

func iniBypassDomainPatterns(spec bypassSpec) []string {
	patterns := make([]string, 0, len(spec.Domains)+len(spec.DomainSuffixes)*2)
	for _, d := range spec.Domains {
		patterns = append(patterns, d)
	}
	for _, s := range spec.DomainSuffixes {
		patterns = append(patterns, s, "*."+s)
	}
	return appendUniqueStrings(patterns)
}

// clashBypassDNS 仅使用纯字面通配符并避开 geosite，保证无外部数据库时 mihomo -t 离线可过。
func clashBypassDNS(spec bypassSpec) map[string]any {
	domainPatterns := clashBypassDomainPatterns(spec)
	policy := map[string]any{}
	for _, d := range appendUniqueStrings(defaultClashSystemDomains, domainPatterns) {
		policy[d] = "system"
	}
	return map[string]any{
		"enable":                        true,
		"ipv6":                          false,
		"enhanced-mode":                 "fake-ip",
		"fake-ip-range":                 "198.18.0.1/16",
		"fake-ip-filter-mode":           "blacklist",
		"fake-ip-filter":                appendUniqueStrings(defaultClashFakeIPFilter, domainPatterns),
		"use-hosts":                     true,
		"use-system-hosts":              true,
		"respect-rules":                 true,
		"default-nameserver":            []string{"223.5.5.5", "119.29.29.29"},
		"proxy-server-nameserver":       []string{"223.5.5.5", "119.29.29.29"},
		"direct-nameserver":             []string{"223.5.5.5", "119.29.29.29"},
		"direct-nameserver-follow-policy": true,
		"nameserver":                    []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"},
		"nameserver-policy":             policy,
	}
}

// clashBypassTUN 绝不写入 enable: true，避免误伤未开启 TUN 的客户端。
func clashBypassTUN(spec bypassSpec) map[string]any {
	return map[string]any{
		"route-exclude-address": slices.Clone(spec.CIDRs),
	}
}

// ClashBypassOverrideScript 生成适用于 FlClash / Clash Verge / Mihomo Party 的增量覆写脚本。
func ClashBypassOverrideScript(plan *Plan) (domains []string, cidrs []string, script string) {
	spec := collectBypassFromPlan(plan)
	if spec.empty() {
		return nil, nil, ""
	}
	domains = clashBypassDomainPatterns(spec)
	if domains == nil {
		domains = []string{}
	}
	cidrs = appendUniqueStrings(spec.CIDRs)
	if cidrs == nil {
		cidrs = []string{}
	}
	domainsJSON, _ := json.Marshal(domains)
	cidrsJSON, _ := json.Marshal(cidrs)
	script = fmt.Sprintf(`// Weir 增量覆写脚本：安全追加彻底绕过域名与网段，不覆盖原有 DNS 与 TUN 开关
function main(config) {
  const bypassDomains = %s;
  const bypassCidrs = %s;
  if (bypassDomains.length > 0) {
    const dns = config.dns && typeof config.dns === "object" && !Array.isArray(config.dns) ? config.dns : {};
    const filter = Array.isArray(dns["fake-ip-filter"]) ? [...dns["fake-ip-filter"]] : [];
    for (const d of bypassDomains) {
      if (!filter.includes(d)) filter.push(d);
    }
    dns["fake-ip-filter"] = filter;
    const policy =
      dns["nameserver-policy"] && typeof dns["nameserver-policy"] === "object" && !Array.isArray(dns["nameserver-policy"])
        ? { ...dns["nameserver-policy"] }
        : {};
    for (const d of bypassDomains) {
      policy[d] = "system";
    }
    dns["nameserver-policy"] = policy;
    config.dns = dns;
  }
  if (bypassCidrs.length > 0) {
    const tun = config.tun && typeof config.tun === "object" && !Array.isArray(config.tun) ? config.tun : {};
    const excluded = Array.isArray(tun["route-exclude-address"]) ? [...tun["route-exclude-address"]] : [];
    for (const cidr of bypassCidrs) {
      if (!excluded.includes(cidr)) excluded.push(cidr);
    }
    tun["route-exclude-address"] = excluded;
    config.tun = tun;
  }
  return config;
}
`, string(domainsJSON), string(cidrsJSON))
	return domains, cidrs, script
}

func writeINIBypassGeneral(b *strings.Builder, target string, spec bypassSpec) {
	if spec.empty() {
		return
	}
	domainPatterns := iniBypassDomainPatterns(spec)
	if spec.hasDomains() {
		fmt.Fprintf(b, "always-real-ip = %s\n", strings.Join(domainPatterns, ", "))
	}
	fmt.Fprintf(b, "skip-proxy = %s\n", strings.Join(appendUniqueStrings(defaultSurgeSkipProxy, domainPatterns, spec.CIDRs), ", "))
	if spec.hasCIDRs() {
		key := "tun-excluded-routes"
		if target == "loon" {
			key = "bypass-tun"
		}
		fmt.Fprintf(b, "%s = %s\n", key, strings.Join(appendUniqueStrings(defaultBypassPrivateCIDRs, spec.CIDRs), ", "))
	}
}

func writeQuanxBypassGeneral(b *strings.Builder, spec bypassSpec) {
	if spec.empty() {
		return
	}
	if spec.hasDomains() {
		fmt.Fprintf(b, "dns_exclusion_list = %s\n", strings.Join(iniBypassDomainPatterns(spec), ", "))
	}
	if spec.hasCIDRs() {
		fmt.Fprintf(b, "excluded_routes = %s\n", strings.Join(appendUniqueStrings(defaultBypassPrivateCIDRs, spec.CIDRs), ", "))
	}
}

func applyEgernBypass(doc, general map[string]any, spec bypassSpec) {
	if spec.empty() {
		return
	}
	domainPatterns := iniBypassDomainPatterns(spec)
	if spec.hasDomains() {
		general["dns_server"] = []string{"system", "223.5.5.5", "1.1.1.1"}
		doc["real_ip_domains"] = domainPatterns
	}
	doc["bypass_tunnel_proxy"] = appendUniqueStrings(defaultEgernBypassProxy, domainPatterns, spec.CIDRs)
	if spec.hasCIDRs() {
		doc["vif_excluded_routes"] = appendUniqueStrings(defaultBypassPrivateCIDRs, spec.CIDRs)
	}
}

func appendBypassCompatibilityWarnings(target string, spec bypassSpec, report *CompatibilityReport) {
	if report == nil || spec.empty() {
		return
	}
	n := spec.count()
	var reason string
	switch target {
	case "", "base64":
		reason = fmt.Sprintf("此订阅包含 %d 条彻底绕过规则，但 base64 仅含节点链接，无法下发分流与绕过设置。", n)
	case "singbox", "sing-box":
		reason = fmt.Sprintf("此订阅包含 %d 条彻底绕过规则；sing-box 订阅未接管客户端 DNS 与 TUN，仅下发直连分流规则，如需免 FakeIP 或排除 TUN 请在客户端配置。", n)
	case "quanx":
		reason = fmt.Sprintf("此订阅包含 %d 条彻底绕过规则；Quantumult X 通过远程节点（server_remote）导入时不会读取 [general] 绕过配置，如需生效请下载或导入完整配置。", n)
	case "clash", "mihomo":
		reason = "订阅已写入免 FakeIP / 本机 DNS 或 TUN 排除路由；若在 FlClash 等客户端开启了「覆写 DNS」或由界面接管 TUN，请关闭覆写或使用下方增量覆写脚本。"
	default:
		return
	}
	report.Warnings = append(report.Warnings, RuleImpact{Name: "彻底绕过代理", Reason: reason})
}

package subout

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/shusfun/weir/internal/subrender"
)

var (
	defaultBypassPrivateCIDRs = []string{"10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16"}
	defaultSurgeSkipProxy     = []string{"127.0.0.1", "192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12", "100.64.0.0/10", "localhost", "*.local"}
	defaultEgernBypassProxy   = []string{"*.local", "localhost", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16"}
	defaultClashFakeIPFilter  = []string{"*.lan", "*.local", "*.localdomain", "*.arpa", "localhost", "time.*.com", "ntp.*.com", "+.pool.ntp.org"}
	defaultClashSystemDomains = []string{"+.lan", "+.local", "+.localdomain", "+.arpa"}
	clashFallbackIPCIDRs      = []string{"240.0.0.0/4"}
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
		if r.Bypass && r.Policy == GroupDirect {
			spec.add(r.Kind, r.Values)
		}
	}
	stripProtectedFromBypass(&spec, lay.ProtectedHosts)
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
	stripProtectedFromBypass(&spec, plan.ProtectedHosts)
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

// clashDNS 生成 Clash / mihomo / Stash 的单一完整 DNS 块（国内优先、按 GeoIP 回退）。
// 当存在 geoip 规则时开启 respect-rules：223.5.5.5 与经纯 IP default-nameserver 解析的 doh.pub
// 命中 GEOIP,CN,DIRECT 直连，fallback 海外 DoH 落入 MATCH,PROXY 经代理发出，且 proxy-server-nameserver
// 使用国内纯 IP 避免启动循环；若仅含彻底绕过域名而无 geoip 规则，关闭 respect-rules 防止国内 DoH 被送进 PROXY。
// 全程仅用字面通配符与按需 rule-set 引用，避开 geosite，保证离线校验可过。
func clashDNS(spec bypassSpec, hasCNRuleSet, hasGeoIP bool) map[string]any {
	domainPatterns := clashBypassDomainPatterns(spec)
	policy := map[string]any{}
	for _, d := range appendUniqueStrings(defaultClashSystemDomains, domainPatterns) {
		policy[d] = "system"
	}
	if hasCNRuleSet {
		policy["rule-set:"+CNDomainsRuleSetTag] = subrender.DomesticDoHServers()
	}
	return map[string]any{
		"enable":                          true,
		"ipv6":                            subrender.DefaultDNSIPv6,
		"enhanced-mode":                   subrender.DefaultEnhancedMode,
		"fake-ip-range":                   subrender.DefaultFakeIPRange,
		"fake-ip-filter-mode":             subrender.DefaultFakeIPFilterMode,
		"fake-ip-filter":                  appendUniqueStrings(defaultClashFakeIPFilter, domainPatterns),
		"use-hosts":                       true,
		"use-system-hosts":                true,
		"respect-rules":                   hasGeoIP,
		"default-nameserver":              subrender.DomesticPlainDNS(),
		"proxy-server-nameserver":         subrender.DomesticPlainDNS(),
		"direct-nameserver":               subrender.DomesticPlainDNS(),
		"direct-nameserver-follow-policy": true,
		"nameserver":                      subrender.DomesticDoHServers(),
		"fallback":                        subrender.OverseasDoHServers(),
		"fallback-filter":                 subrender.BuildClashFallbackFilter(clashFallbackIPCIDRs),
		"nameserver-policy":               policy,
	}
}

// clashBypassTUN 绝不写入 enable: true，避免误伤未开启 TUN 的客户端。
func clashBypassTUN(spec bypassSpec) map[string]any {
	return map[string]any{
		"route-exclude-address": slices.Clone(spec.CIDRs),
	}
}

// ClashBypassOverrideScript 生成适用于 FlClash / Clash Verge / Mihomo Party 的增量覆写脚本。
func ClashBypassOverrideScript(plan *Plan) (domains []string, cidrs []string, script string, err error) {
	return clashBypassOverrideScriptWith(plan, json.Marshal)
}

func clashBypassOverrideScriptWith(plan *Plan, marshal func(any) ([]byte, error)) (domains []string, cidrs []string, script string, err error) {
	var report CompatibilityReport
	spec := collectBypassFromPlan(protectPlan(plan, &report))
	if spec.empty() {
		return nil, nil, "", nil
	}
	domains = clashBypassDomainPatterns(spec)
	if domains == nil {
		domains = []string{}
	}
	cidrs = appendUniqueStrings(spec.CIDRs)
	if cidrs == nil {
		cidrs = []string{}
	}
	domainsJSON, err := marshal(domains)
	if err != nil {
		return nil, nil, "", fmt.Errorf("编码绕过域名失败: %w", err)
	}
	cidrsJSON, err := marshal(cidrs)
	if err != nil {
		return nil, nil, "", fmt.Errorf("编码绕过网段失败: %w", err)
	}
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
	return domains, cidrs, script, nil
}

func writeINIDNSGeneral(b *strings.Builder, target string) {
	switch target {
	case "surge":
		// Surge：配置 encrypted-dns-server 后普通查询仅走加密 DNS，dns-server 仅作 bootstrap 并发解析 DoH 域名。
		fmt.Fprintf(b, "dns-server = %s\n", strings.Join(subrender.DomesticPlainDNS(), ", "))
		fmt.Fprintf(b, "encrypted-dns-server = %s\n", strings.Join(subrender.DomesticDoHServers(), ", "))
	case "loon":
		// Loon：同项内多个服务器并发竞速，仅放国内 DNS/DoH 避免海外结果参与 GEOIP,CN 判定。
		fmt.Fprintf(b, "dns-server = %s\n", strings.Join(subrender.DomesticPlainDNS(), ", "))
		fmt.Fprintf(b, "doh-server = %s\n", strings.Join(subrender.DomesticDoHServers(), ", "))
	case "shadowrocket":
		// Shadowrocket：主 DNS 仅国内；fallback-dns-server 仅在主 DNS 失败时兜底，回落 system 避免海外结果干扰 GeoIP。
		fmt.Fprintf(b, "dns-server = %s\n", strings.Join(subrender.DomesticPlainDNS(), ", "))
		b.WriteString("fallback-dns-server = system\n")
	}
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
		// Egern general.dns_server 并发竞速，移除 1.1.1.1 防止海外结果抢答导致 GEOIP,CN 失判。
		general["dns_server"] = []string{"system", "223.5.5.5", "119.29.29.29"}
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

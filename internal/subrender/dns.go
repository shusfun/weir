// Package subrender 提供 internal/sub、internal/subout 与 internal/subgroup 共用的
// 订阅渲染常量、DNS 默认值、sing-box 出站/传输/TLS 构造器与规则集构造器。
// 本包是零内部依赖的叶子包，不引入 jscompat 或上层业务包。
package subrender

import (
	"slices"
	"strings"
)

const (
	// DefaultDNSIPv6 是 Clash / Egern 等订阅渲染的默认 IPv6 开关单一真源。
	DefaultDNSIPv6 = false
	// DefaultEnhancedMode 是 Clash 默认 DNS 增强模式。
	DefaultEnhancedMode = "fake-ip"
	// DefaultFakeIPRange 是 Clash 默认 Fake-IP 网段。
	DefaultFakeIPRange = "198.18.0.1/16"
	// DefaultFakeIPFilterMode 是 Clash 默认 Fake-IP 过滤模式。
	DefaultFakeIPFilterMode = "blacklist"
	// DefaultFallbackGeoIPCode 是 Clash fallback-filter 的默认 GeoIP 国家码。
	DefaultFallbackGeoIPCode = "CN"
	// DefaultSingboxDNSStrategy 是 sing-box DNS 的默认解析策略。
	DefaultSingboxDNSStrategy = "prefer_ipv4"
	// DefaultDoHPath 是 DoH 解析器的默认路径。
	DefaultDoHPath = "/dns-query"
)

var (
	domesticPlainDNS   = []string{"223.5.5.5", "119.29.29.29"}
	domesticDoHServers = []string{"https://223.5.5.5/dns-query", "https://doh.pub/dns-query"}
	foreignPlainDNS    = []string{"udp://8.8.8.8:53", "udp://1.1.1.1:53"}
	overseasDoHServers = []string{"https://8.8.8.8/dns-query", "https://1.1.1.1/dns-query"}
)

// DomesticPlainDNS 返回国内纯 IP DNS 列表的副本。
func DomesticPlainDNS() []string { return slices.Clone(domesticPlainDNS) }

// DomesticDoHServers 返回国内 DoH DNS 列表的副本。
func DomesticDoHServers() []string { return slices.Clone(domesticDoHServers) }

// ForeignPlainDNS 返回海外纯 IP UDP DNS 列表的副本。
func ForeignPlainDNS() []string { return slices.Clone(foreignPlainDNS) }

// OverseasDoHServers 返回海外 DoH DNS 列表的副本（顺序与上游 JS safe-dns.js 一致）。
func OverseasDoHServers() []string { return slices.Clone(overseasDoHServers) }

// DefaultDNSPort 返回 DNS 协议对应的标准端口。
func DefaultDNSPort(typ string) int {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "https":
		return 443
	case "tls":
		return 853
	default:
		return 53
	}
}

// BuildClashFallbackFilter 构造 Clash DNS 的 fallback-filter 对象。
func BuildClashFallbackFilter(ipcidrs []string) map[string]any {
	return map[string]any{
		"geoip":      true,
		"geoip-code": DefaultFallbackGeoIPCode,
		"ipcidr":     slices.Clone(ipcidrs),
	}
}

// SingboxDNSServerSpec 描述 sing-box 1.12+ 类型化 DNS 服务器。
type SingboxDNSServerSpec struct {
	Tag        string
	Type       string
	Server     string
	ServerPort int
	Detour     string
	Path       string
}

// SingboxDNSServerMap 构造 sing-box 1.12+ 类型化 DNS 服务器对象（不含已废弃的 address / domestic detour）。
func SingboxDNSServerMap(spec SingboxDNSServerSpec) map[string]any {
	typ := strings.ToLower(strings.TrimSpace(spec.Type))
	m := map[string]any{
		"tag":  spec.Tag,
		"type": typ,
	}
	if spec.Server != "" {
		m["server"] = spec.Server
	}
	if typ != "local" && spec.Server != "" {
		port := spec.ServerPort
		if port <= 0 {
			port = DefaultDNSPort(typ)
		}
		m["server_port"] = port
	}
	if spec.Detour != "" {
		m["detour"] = spec.Detour
	}
	if typ == "https" {
		path := spec.Path
		if path == "" {
			path = DefaultDoHPath
		}
		m["path"] = path
	}
	if typ == "tls" && spec.Server != "" {
		m["tls"] = map[string]any{"enabled": true, "server_name": spec.Server}
	}
	return m
}

// BuildSingboxDNSMap 构造 sing-box 1.12+ DNS 配置对象。
func BuildSingboxDNSMap(servers []map[string]any, rules []map[string]any, finalTag string) map[string]any {
	dns := map[string]any{
		"strategy": DefaultSingboxDNSStrategy,
		"servers":  servers,
	}
	if len(rules) > 0 {
		dns["rules"] = rules
	}
	if finalTag != "" {
		dns["final"] = finalTag
	}
	return dns
}

// SingboxDefaultDomainResolver 返回 sing-box 1.12+–1.14+ 规范的 default_domain_resolver 对象。
func SingboxDefaultDomainResolver(serverTag string) map[string]any {
	return map[string]any{"server": serverTag}
}

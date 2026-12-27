package subrender

import (
	"slices"
	"strings"
)

const (
	// GeoIPCNRuleSetTag 是内嵌 geoip-cn 规则集在 sing-box 中的 tag。
	GeoIPCNRuleSetTag = "geoip-cn"
	// CNDomainsRuleSetTag 是内嵌国内域名后缀规则集的 tag。
	CNDomainsRuleSetTag = "weir-cn-domains"
	// RuleSetUpdateIntervalSec 是 Clash 等格式远程规则集的默认更新间隔（秒）。
	RuleSetUpdateIntervalSec = 86400
	// RuleSetUpdateIntervalSingbox 是 sing-box 远程规则集的默认更新间隔。
	RuleSetUpdateIntervalSingbox = "1d"
	// RuleSetHTTPClientTag 是 sing-box 1.14+ 下载远程规则集所用的直连 http_clients 标签。
	RuleSetHTTPClientTag = "http-direct"
)

// IsGeoIPCN 判断 GeoIP 规则参数是否为 CN（忽略大小写与首尾空白）。
func IsGeoIPCN(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "cn")
}

// BuildSingboxInlineRuleSet 构造 sing-box inline ip_cidr 规则集对象。
func BuildSingboxInlineRuleSet(tag string, ipCIDRs []string) map[string]any {
	return map[string]any{
		"type":  "inline",
		"tag":   tag,
		"rules": []map[string]any{{"ip_cidr": slices.Clone(ipCIDRs)}},
	}
}

// BuildSingboxRemoteRuleSet 构造 sing-box 1.14+ remote 规则集对象（使用 http_client 替代废弃的 download_detour）。
func BuildSingboxRemoteRuleSet(tag, url string) map[string]any {
	return map[string]any{
		"type":            "remote",
		"tag":             tag,
		"format":          "source",
		"url":             url,
		"http_client":     RuleSetHTTPClientTag,
		"update_interval": RuleSetUpdateIntervalSingbox,
	}
}

// BuildClashHTTPRuleProvider 构造 Clash / mihomo HTTP rule-provider 定义。
func BuildClashHTTPRuleProvider(behavior, format, url, path string, proxy string) map[string]any {
	m := map[string]any{
		"type":     "http",
		"behavior": behavior,
		"url":      url,
		"path":     path,
		"interval": RuleSetUpdateIntervalSec,
	}
	if format != "" {
		m["format"] = format
	}
	if proxy != "" {
		m["proxy"] = proxy
	}
	return m
}

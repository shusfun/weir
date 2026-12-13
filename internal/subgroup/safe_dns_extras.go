package subgroup

import (
	"strings"

	"github.com/shusfun/weir/internal/sub"
	js "github.com/shusfun/weir/internal/sub/jscompat"
)

var reservedSafeDNSPolicyKeys = map[string]bool{
	"geosite:private":         true,
	"geosite:cn":              true,
	"geosite:geolocation-!cn": true,
}

// IsReservedSafeDNSPolicyKey 判断 nameserver-policy 的键是否触及安全 DNS 内置防泄漏策略键。
func IsReservedSafeDNSPolicyKey(key string) bool {
	for _, part := range strings.Split(key, ",") {
		if reservedSafeDNSPolicyKeys[strings.ToLower(strings.TrimSpace(part))] {
			return true
		}
	}
	return false
}

func unwrapCustomDNSOverride(raw string) *js.Object {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parsed, err := js.YAMLLoad(trimmed)
	if err != nil {
		return nil
	}
	obj, ok := parsed.(*js.Object)
	if !ok {
		return nil
	}
	if nested, ok := obj.Get("dns").(*js.Object); ok {
		return nested
	}
	return obj
}

func safeDNSInputObject(raw string) (*js.Object, bool) {
	override := unwrapCustomDNSOverride(raw)
	if override == nil || sub.IsExplicitDNSBlock(override) {
		return nil, false
	}
	if policy, ok := override.Get("policy").(*js.Object); ok {
		override = override.Clone().Assign(policy)
	}
	return override, true
}

func appendUniqueStringArray(arr *js.Array, values []any) {
	seen := map[string]bool{}
	for _, existing := range arr.Items {
		if s, ok := existing.(string); ok {
			seen[s] = true
		}
	}
	for _, item := range values {
		s, ok := item.(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		arr.Push(trimmed)
	}
}

// mergeSafeDNSExtras 在安全 DNS 模式下把 custom_dns 中的 fake-ip-filter 与 nameserver-policy 增量合并到 Clash 输出。
// 这样保留了 internal/sub 的默认防泄漏规则与上游对照测试一致性，同时支持用户追加绕过规则。
func mergeSafeDNSExtras(content, customDNS string) string {
	override, ok := safeDNSInputObject(customDNS)
	if !ok {
		return content
	}
	filterAdd, hasFilter := override.Get("fake-ip-filter").(*js.Array)
	policyAdd, hasPolicy := override.Get("nameserver-policy").(*js.Object)
	if (!hasFilter || filterAdd.Len() == 0) && (!hasPolicy || policyAdd.Len() == 0) {
		return content
	}

	prefix := ""
	yamlText := content
	if strings.HasPrefix(content, "#SUBSCRIBED ") {
		if line, rest, found := strings.Cut(content, "\n"); found {
			prefix = line + "\n"
			yamlText = rest
		}
	}

	parsed, err := js.YAMLLoad(yamlText)
	if err != nil {
		return content
	}
	cfg, ok := parsed.(*js.Object)
	if !ok {
		return content
	}
	dnsObj, ok := cfg.Get("dns").(*js.Object)
	if !ok {
		return content
	}

	if hasFilter && filterAdd.Len() > 0 {
		existing, ok := dnsObj.Get("fake-ip-filter").(*js.Array)
		if !ok {
			existing = js.Arr()
		}
		appendUniqueStringArray(existing, filterAdd.Items)
		dnsObj.Set("fake-ip-filter", existing)
	}

	if hasPolicy && policyAdd.Len() > 0 {
		existing, ok := dnsObj.Get("nameserver-policy").(*js.Object)
		if !ok {
			existing = js.NewObject()
		}
		existingKeys := map[string]bool{}
		for _, kv := range existing.Entries() {
			if ek := strings.ToLower(strings.TrimSpace(kv.Key)); ek != "" {
				existingKeys[ek] = true
			}
		}
		for _, kv := range policyAdd.Entries() {
			k := strings.TrimSpace(kv.Key)
			lower := strings.ToLower(k)
			// 保护安全 DNS 默认防泄漏策略及既有键不被 custom_dns 覆写。
			if k == "" || IsReservedSafeDNSPolicyKey(k) || existingKeys[lower] {
				continue
			}
			existing.Set(k, kv.Value)
			existingKeys[lower] = true
		}
		dnsObj.Set("nameserver-policy", existing)
	}

	dumped, err := js.YAMLDump(cfg, js.YAMLDumpOptions{DoubleQuote: true})
	if err != nil {
		return content
	}
	return prefix + sub.ClashFix(dumped)
}

package center

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/sub"
	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

var (
	reSafeDNSDomain         = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$`)
	reSafeDNSResolverScheme = regexp.MustCompile(`^(?i)(?:udp|tcp|tls|https)://`)
)

func hasYAMLControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isDigitsAndDots(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

func isValidSafeDNSResolver(raw string) bool {
	if hasYAMLControlChar(raw) || strings.Contains(raw, "#") {
		return false
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 {
		return false
	}
	if trimmed == "system" {
		return true
	}
	candidate := trimmed
	if !reSafeDNSResolverScheme.MatchString(trimmed) {
		candidate = "udp://" + trimmed
	}
	u, err := url.Parse(candidate)
	if err != nil || u.Opaque != "" || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != portStr {
			return false
		}
	}
	host := strings.Trim(u.Hostname(), "[]")
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == "" && !addr.IsLoopback() && !addr.IsUnspecified()
	}
	if strings.Contains(host, ":") || isDigitsAndDots(host) {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	return reSafeDNSDomain.MatchString(host)
}

func validateSafeDNSExtras(root *js.Object) error {
	dnsObj := root
	if rawDNS := root.Get("dns"); rawDNS != nil {
		nested, ok := rawDNS.(*js.Object)
		if !ok {
			return errors.New("invalid_custom_dns")
		}
		dnsObj = nested
	}
	if sub.IsExplicitDNSBlock(dnsObj) {
		return nil
	}
	if policy, ok := dnsObj.Get("policy").(*js.Object); ok {
		dnsObj = dnsObj.Clone().Assign(policy)
	}
	if rawFilter := dnsObj.Get("fake-ip-filter"); rawFilter != nil {
		arr, ok := rawFilter.(*js.Array)
		if !ok || arr.Len() > 512 {
			return errors.New("invalid_custom_dns")
		}
		for _, item := range arr.Items {
			s, ok := item.(string)
			trimmed := strings.TrimSpace(s)
			if !ok || hasYAMLControlChar(s) || trimmed == "" || len(trimmed) > 253 {
				return errors.New("invalid_custom_dns")
			}
		}
	}
	if rawPolicy := dnsObj.Get("nameserver-policy"); rawPolicy != nil {
		obj, ok := rawPolicy.(*js.Object)
		if !ok || obj.Len() > 256 {
			return errors.New("invalid_custom_dns")
		}
		for _, kv := range obj.Entries() {
			k := strings.TrimSpace(kv.Key)
			if k == "" || len(k) > 253 || hasYAMLControlChar(kv.Key) || subgroup.IsReservedSafeDNSPolicyKey(k) {
				return errors.New("invalid_custom_dns")
			}
			switch v := kv.Value.(type) {
			case string:
				if !isValidSafeDNSResolver(v) {
					return errors.New("invalid_custom_dns")
				}
			case *js.Array:
				if v.Len() == 0 {
					return errors.New("invalid_custom_dns")
				}
				for _, item := range v.Items {
					s, ok := item.(string)
					if !ok || !isValidSafeDNSResolver(s) {
						return errors.New("invalid_custom_dns")
					}
				}
			default:
				return errors.New("invalid_custom_dns")
			}
		}
	}
	return nil
}

func checkSubscriptionRendering(mode, dns string, regions []any) error {
	if mode != "" && mode != "clean" && mode != "polluted" {
		return errors.New("invalid_dns_mode")
	}
	if len(dns) > 32<<10 {
		return errors.New("custom_dns_too_large")
	}
	if strings.TrimSpace(dns) != "" {
		value, err := js.YAMLLoad(dns)
		obj, ok := value.(*js.Object)
		if err != nil || !ok {
			return errors.New("invalid_custom_dns")
		}
		if err := validateSafeDNSExtras(obj); err != nil {
			return err
		}
	}
	if len(regions) > 64 {
		return errors.New("too_many_region_overrides")
	}
	for i, raw := range regions {
		var rule struct {
			Pattern string `json:"pattern"`
			Region  string `json:"region"`
			Flags   string `json:"flags"`
		}
		b, err := json.Marshal(raw)
		if err != nil || contracts.DecodeStrict(b, &rule, 2048) != nil || len(rule.Pattern) == 0 || len(rule.Pattern) > 512 || strings.TrimSpace(rule.Region) == "" || len(rule.Region) > 80 {
			return fmt.Errorf("invalid_region_override:%d", i+1)
		}
		if rule.Flags == "" {
			rule.Flags = "i"
		}
		if _, err := sub.CompileRegionPattern(rule.Pattern, rule.Flags); err != nil {
			return fmt.Errorf("invalid_region_pattern:%d", i+1)
		}
	}
	return nil
}

func subscriptionRenderingField(err error) string {
	switch code := err.Error(); {
	case strings.Contains(code, "dns_mode"):
		return "dns_mode"
	case strings.Contains(code, "dns"):
		return "custom_dns"
	default:
		return "region_overrides"
	}
}

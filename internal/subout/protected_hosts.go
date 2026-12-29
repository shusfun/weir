package subout

import (
	"net/netip"
	"strings"
)

// ProtectedHost 记录受保护的主机及其来源。
type ProtectedHost struct {
	Host   string // 规范化后的主机名或 IP 字面量
	Source string // "center_origin" | "admin_list"
}

func normalizeRuleKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "domain":
		return "domain"
	case "suffix", "domain_suffix":
		return "domain_suffix"
	case "keyword", "domain_keyword":
		return "domain_keyword"
	case "ip_cidr":
		return "ip_cidr"
	default:
		return ""
	}
}

func parseProtectedIP(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = s[1 : len(s)-1]
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func normalizeProtectedHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if addr, ok := parseProtectedIP(s); ok {
		return addr.String()
	}
	return strings.TrimRight(strings.ToLower(s), ".")
}

// MatchesProtectedHost 判断规则是否精确指向某个保护主机。
// kind 同时接受短名（domain|suffix|keyword|ip_cidr）与长名（domain_suffix|domain_keyword）。
func MatchesProtectedHost(hosts []ProtectedHost, kind, value string) (ProtectedHost, bool) {
	if len(hosts) == 0 {
		return ProtectedHost{}, false
	}
	switch normalizeRuleKind(kind) {
	case "domain", "domain_suffix":
		target := normalizeProtectedHost(value)
		if target == "" {
			return ProtectedHost{}, false
		}
		for _, ph := range hosts {
			if normalizeProtectedHost(ph.Host) == target {
				return ph, true
			}
		}
	case "domain_keyword":
		return ProtectedHost{}, false
	case "ip_cidr":
		v := strings.TrimSpace(value)
		if v == "" {
			return ProtectedHost{}, false
		}
		var target netip.Addr
		if addr, ok := parseProtectedIP(v); ok {
			target = addr
		} else if pre, err := netip.ParsePrefix(v); err == nil && pre.Addr().Zone() == "" {
			addr := pre.Addr()
			bits := pre.Bits()
			if addr.Is4In6() && bits >= 96 {
				addr = addr.Unmap()
				bits -= 96
			}
			if bits != addr.BitLen() {
				return ProtectedHost{}, false
			}
			target = addr.Unmap()
		} else {
			return ProtectedHost{}, false
		}
		for _, ph := range hosts {
			if hostAddr, ok := parseProtectedIP(ph.Host); ok && hostAddr == target {
				return ph, true
			}
		}
	}
	return ProtectedHost{}, false
}

// CoveredByProtectedSuffix 判断 suffix 规则是否是某个保护主机的上级后缀（如 example.net 覆盖 weir.example.net）。
// 仅用于控制台提示，不影响渲染过滤。
func CoveredByProtectedSuffix(hosts []ProtectedHost, kind, value string) (ProtectedHost, bool) {
	if len(hosts) == 0 || normalizeRuleKind(kind) != "domain_suffix" {
		return ProtectedHost{}, false
	}
	target := normalizeProtectedHost(value)
	if target == "" {
		return ProtectedHost{}, false
	}
	if _, isIP := parseProtectedIP(target); isIP {
		return ProtectedHost{}, false
	}
	suffix := "." + target
	for _, ph := range hosts {
		h := normalizeProtectedHost(ph.Host)
		if h == "" {
			continue
		}
		if _, isIP := parseProtectedIP(h); isIP {
			continue
		}
		if strings.HasSuffix(h, suffix) {
			return ph, true
		}
	}
	return ProtectedHost{}, false
}

package model

import (
	"fmt"
	"slices"
	"strings"
)

const (
	// CoreXray 标识 Xray 内核。
	CoreXray = "xray"
	// CoreSingbox 标识 sing-box 内核。
	CoreSingbox = "sing-box"
)

type outboundAuthKind uint8

const (
	authNone outboundAuthKind = iota
	authUUID
	authPassword
	authMethodAndPassword
	authUUIDAndPassword
)

type outboundSpec struct {
	cores         []string
	needsEndpoint bool
	auth          outboundAuthKind
}

var outboundAliases = map[string]string{
	"socks5": "socks",
	"direct": "freedom",
	"block":  "blackhole",
}

var outboundRegistry = func() map[string]outboundSpec {
	both := []string{CoreXray, CoreSingbox}
	singOnly := []string{CoreSingbox}
	return map[string]outboundSpec{
		"freedom":     {cores: both},
		"blackhole":   {cores: both},
		"dns":         {cores: both},
		"socks":       {cores: both, needsEndpoint: true},
		"http":        {cores: both, needsEndpoint: true},
		"https":       {cores: both, needsEndpoint: true},
		"vmess":       {cores: both, needsEndpoint: true, auth: authUUID},
		"vless":       {cores: both, needsEndpoint: true, auth: authUUID},
		"trojan":      {cores: both, needsEndpoint: true, auth: authPassword},
		"shadowsocks": {cores: both, needsEndpoint: true, auth: authMethodAndPassword},
		"anytls":      {cores: singOnly, needsEndpoint: true, auth: authPassword},
		"hysteria2":   {cores: singOnly, needsEndpoint: true, auth: authPassword},
		"tuic":        {cores: singOnly, needsEndpoint: true, auth: authUUIDAndPassword},
		"shadowtls":   {cores: singOnly, needsEndpoint: true, auth: authPassword},
	}
}()

// NormalizeCore 把内核标识规范为 CoreXray 或 CoreSingbox，无法识别时回落到 Xray。
func NormalizeCore(name string) string {
	token := strings.ToLower(strings.TrimSpace(name))
	if token == CoreSingbox || token == "singbox" {
		return CoreSingbox
	}
	return CoreXray
}

// InferInboundCore 按入站协议与传输层推断默认承载内核。
// 仅 Xray 独占能力（xhttp 传输）落在 Xray，其余常规协议默认收敛到 sing-box。
func InferInboundCore(proto, network string) string {
	if strings.EqualFold(strings.TrimSpace(network), "xhttp") {
		return CoreXray
	}
	return CoreSingbox
}

// InboundCore 返回入站实际归属内核；未显式指定时按协议与传输层推断。
func InboundCore(in Inbound) string {
	if strings.TrimSpace(in.Core) == "" {
		return InferInboundCore(in.Protocol, in.Network)
	}
	return NormalizeCore(in.Core)
}

// NormalizeOutboundProtocol 规整出站协议名及常见别名。
func NormalizeOutboundProtocol(proto string) string {
	key := strings.ToLower(strings.TrimSpace(proto))
	if canonical, ok := outboundAliases[key]; ok {
		return canonical
	}
	return key
}

// OutboundProtocolSupportedCores 返回指定出站协议支持的内核列表副本。
func OutboundProtocolSupportedCores(proto string) []string {
	spec, ok := outboundRegistry[NormalizeOutboundProtocol(proto)]
	if !ok {
		return []string{}
	}
	return slices.Clone(spec.cores)
}

// SupportsCore 判断目标内核是否在给定列表中（允许别名与大小写差异）。
func SupportsCore(list []string, target string) bool {
	want := NormalizeCore(target)
	for _, entry := range list {
		if NormalizeCore(entry) == want {
			return true
		}
	}
	return false
}

// OutboundSupportsCore 判断出站配置能否在目标内核中渲染。
func OutboundSupportsCore(out Outbound, target string) bool {
	return SupportsCore(OutboundProtocolSupportedCores(out.Protocol), target)
}

// ResolveRuleOutbound 按规则的 OutboundID 查找目标出站。
func ResolveRuleOutbound(rule RoutingRule, outs []Outbound) (Outbound, bool) {
	if rule.OutboundID <= 0 {
		return Outbound{}, false
	}
	for _, candidate := range outs {
		if candidate.ID == rule.OutboundID {
			return candidate, true
		}
	}
	return Outbound{}, false
}

// ValidateOutboundProfile 校验出站的地址、端口及协议必需凭据。
func ValidateOutboundProfile(out Outbound) error {
	proto := NormalizeOutboundProtocol(out.Protocol)
	spec, ok := outboundRegistry[proto]
	if !ok {
		return nil
	}
	if spec.needsEndpoint {
		if strings.TrimSpace(out.Address) == "" {
			return fmt.Errorf("%s outbound requires address", proto)
		}
		if out.Port <= 0 || out.Port > 65535 {
			return fmt.Errorf("%s outbound requires valid port", proto)
		}
	}
	return validateOutboundAuth(proto, spec.auth, out)
}

func validateOutboundAuth(proto string, kind outboundAuthKind, out Outbound) error {
	switch kind {
	case authUUID:
		if !IsUUID(out.Username) {
			return fmt.Errorf("%s outbound requires valid uuid in username", proto)
		}
	case authPassword:
		if strings.TrimSpace(out.Password) == "" {
			return fmt.Errorf("%s outbound requires password", proto)
		}
	case authMethodAndPassword:
		if strings.TrimSpace(out.Username) == "" {
			return fmt.Errorf("%s outbound requires method in username", proto)
		}
		if strings.TrimSpace(out.Password) == "" {
			return fmt.Errorf("%s outbound requires password", proto)
		}
	case authUUIDAndPassword:
		if !IsUUID(out.Username) {
			return fmt.Errorf("%s outbound requires valid uuid in username", proto)
		}
		if strings.TrimSpace(out.Password) == "" {
			return fmt.Errorf("%s outbound requires password", proto)
		}
	}
	return nil
}

// GeneratedInboundTag 生成入站在内核配置与统计接口中的稳定标签。
func GeneratedInboundTag(in Inbound) string {
	return fmt.Sprintf("inbound-%d-%s", in.ID, strings.ToLower(strings.TrimSpace(in.Protocol)))
}

// GeneratedOutboundTag 生成出站在指定内核配置中的稳定标签；无正数 ID 时回退到 trimmed fallback。
func GeneratedOutboundTag(target string, id int64, fallback string) string {
	if id <= 0 {
		return strings.TrimSpace(fallback)
	}
	if NormalizeCore(target) == CoreSingbox {
		return fmt.Sprintf("singbox-out-%d", id)
	}
	return fmt.Sprintf("xray-out-%d", id)
}

// RoutingRuleAppliesToCore 判断分流规则是否作用于目标内核上已启用的入站。
// 优先级：ClientID > InboundID > InboundTag > 全局（任一启用入站属于该内核或入站列表为空）。
func RoutingRuleAppliesToCore(rule RoutingRule, inbounds []Inbound, target string) bool {
	want := NormalizeCore(target)
	activeOnCore := func(in Inbound) bool {
		return in.Enabled && InboundCore(in) == want
	}
	if rule.ClientID > 0 {
		for _, in := range inbounds {
			if hasClientID(in.Clients, rule.ClientID) {
				return activeOnCore(in)
			}
		}
		return false
	}
	if rule.InboundID > 0 {
		for _, in := range inbounds {
			if in.ID == rule.InboundID {
				return activeOnCore(in)
			}
		}
		return false
	}
	tag := strings.TrimSpace(rule.InboundTag)
	if tag == "" {
		if len(inbounds) == 0 {
			return true
		}
		return slices.ContainsFunc(inbounds, activeOnCore)
	}
	for _, in := range inbounds {
		if GeneratedInboundTag(in) == tag || strings.TrimSpace(in.Remark) == tag {
			return activeOnCore(in)
		}
	}
	return false
}

func hasClientID(clients []Client, id int64) bool {
	for _, c := range clients {
		if c.ID == id {
			return true
		}
	}
	return false
}

// IsUUID 校验字符串是否为标准 36 位带连字符的十六进制 UUID。
func IsUUID(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) != 36 {
		return false
	}
	for idx := 0; idx < len(s); idx++ {
		ch := s[idx]
		if idx == 8 || idx == 13 || idx == 18 || idx == 23 {
			if ch != '-' {
				return false
			}
			continue
		}
		if !isASCIIHex(ch) {
			return false
		}
	}
	return true
}

func isASCIIHex(ch byte) bool {
	return (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')
}

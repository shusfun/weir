package subrender

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	// DefaultBrowserUserAgent 是 ws / httpupgrade / xhttp 未指定 UA 时的默认浏览器 UA。
	DefaultBrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// DefaultTLSFingerprint 是支持 uTLS 协议（vless/vmess/trojan）的默认指纹。
	DefaultTLSFingerprint = "chrome"
	// DefaultTUICCongestionControl 是 TUIC 默认拥塞控制算法。
	DefaultTUICCongestionControl = "cubic"
	// FallbackWarningReason 是 sing-box 不原生支持 fallback 分组时的统一告警文案。
	FallbackWarningReason = "sing-box 不原生支持 fallback（主备切换）分组，已按 urltest 输出。"
)

var defaultWireGuardAllowedIPs = []string{"0.0.0.0/0", "::/0"}

// DefaultWireGuardAllowedIPs 返回 WireGuard 默认 allowed_ips 副本。
func DefaultWireGuardAllowedIPs() []string { return slices.Clone(defaultWireGuardAllowedIPs) }

// SupportsTLSFingerprint 判断协议是否允许注入默认 uTLS/client-fingerprint。
// Hysteria2 / TUIC 等协议不得被注入该字段。
func SupportsTLSFingerprint(protocol string) bool {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "vless", "vmess", "trojan":
		return true
	default:
		return false
	}
}

// DefaultFingerprint 返回最终应写入的 TLS 指纹；对不支持的协议保持空串。
func DefaultFingerprint(protocol, explicit string) string {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit
	}
	if SupportsTLSFingerprint(protocol) {
		return DefaultTLSFingerprint
	}
	return ""
}

// SingboxGroupType 把策略组类型映射为 sing-box 支持的类型（fallback 降级为 urltest）。
func SingboxGroupType(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "url-test", "fallback":
		return "urltest"
	default:
		return "selector"
	}
}

// ParseBandwidthMbps 解析 Hysteria2 up/down 带宽字符串为 Mbps 正整数（sing-box up_mbps/down_mbps）。
// 遵循 Hysteria2 URI 规范：裸数字默认单位为 Mbps；支持 mbps/m、gbps/g、kbps/k（忽略大小写与空白）。
func ParseBandwidthMbps(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	// 分离前缀数字（含可选小数点）与单位后缀。
	split := 0
	dotSeen := false
	for split < len(s) {
		ch := s[split]
		if ch >= '0' && ch <= '9' {
			split++
			continue
		}
		if ch == '.' && !dotSeen {
			dotSeen = true
			split++
			continue
		}
		break
	}
	if split == 0 {
		return 0, false
	}
	val, err := strconv.ParseFloat(s[:split], 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0, false
	}
	unit := strings.TrimSpace(s[split:])
	var mbps float64
	switch unit {
	case "", "m", "mb", "mbps":
		mbps = val
	case "g", "gb", "gbps":
		mbps = val * 1000
	case "k", "kb", "kbps":
		mbps = val / 1000
	default:
		return 0, false
	}
	rounded := int(math.Round(mbps))
	if rounded <= 0 {
		return 0, false
	}
	return rounded, true
}

// NormalizeCIDRAddr 为裸 IP 补齐 /32 或 /128 前缀。
func NormalizeCIDRAddr(raw string) string {
	a := strings.TrimSpace(raw)
	if a == "" {
		return ""
	}
	if strings.Contains(a, "/") {
		return a
	}
	if strings.Contains(a, ":") {
		return a + "/128"
	}
	return a + "/32"
}

// ClashHeaders 构造 Clash ws/httpupgrade/xhttp 的请求头（含默认 User-Agent，省略空 Host）。
func ClashHeaders(userAgent, host string) map[string]any {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		ua = DefaultBrowserUserAgent
	}
	headers := map[string]any{"User-Agent": ua}
	if host != "" {
		headers["Host"] = host
	}
	return headers
}

// SingboxRealityConfig 描述 sing-box tls.reality 配置。
type SingboxRealityConfig struct {
	PublicKey string
	ShortID   string
	SpiderX   string
}

// SingboxTLSConfig 描述 sing-box tls 对象参数。
type SingboxTLSConfig struct {
	ServerName      string
	ALPN            []string
	Insecure        bool
	Fingerprint     string
	PublicKeySHA256 []string
	Reality         *SingboxRealityConfig
}

// BuildSingboxTLS 构造 sing-box 1.12+ tls 对象。启用 REALITY 时保证同时启用 uTLS（默认 chrome）。
func BuildSingboxTLS(cfg SingboxTLSConfig) map[string]any {
	tls := map[string]any{
		"enabled":     true,
		"server_name": cfg.ServerName,
	}
	if len(cfg.ALPN) > 0 {
		tls["alpn"] = slices.Clone(cfg.ALPN)
	}
	if cfg.Insecure {
		tls["insecure"] = true
	}
	if len(cfg.PublicKeySHA256) > 0 {
		tls["certificate_public_key_sha256"] = slices.Clone(cfg.PublicKeySHA256)
	}
	fp := strings.TrimSpace(cfg.Fingerprint)
	if cfg.Reality != nil {
		if fp == "" {
			fp = DefaultTLSFingerprint
		}
		reality := map[string]any{
			"enabled":    true,
			"public_key": cfg.Reality.PublicKey,
			"short_id":   cfg.Reality.ShortID,
		}
		if cfg.Reality.SpiderX != "" {
			reality["spider_x"] = cfg.Reality.SpiderX
		}
		tls["reality"] = reality
	}
	if fp != "" {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
	}
	return tls
}

// SingboxTransportSpec 描述 sing-box V2Ray 传输层（ws / grpc / httpupgrade）。
type SingboxTransportSpec struct {
	Type           string
	Path           string
	Host           string
	ServiceName    string
	Headers        map[string]string
	AlwaysSendPath bool
	AlwaysSendHdrs bool
}

// BuildSingboxTransport 构造 sing-box transport 对象；不支持的传输返回 false。
func BuildSingboxTransport(spec SingboxTransportSpec) (map[string]any, bool) {
	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "ws":
		tr := map[string]any{"type": "ws"}
		if spec.AlwaysSendPath || spec.Path != "" {
			tr["path"] = spec.Path
		}
		if spec.AlwaysSendHdrs || len(spec.Headers) > 0 {
			hdrs := spec.Headers
			if hdrs == nil {
				hdrs = map[string]string{}
			}
			tr["headers"] = hdrs
		}
		return tr, true
	case "grpc":
		tr := map[string]any{"type": "grpc"}
		if spec.ServiceName != "" {
			tr["service_name"] = spec.ServiceName
		}
		return tr, true
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade"}
		if spec.AlwaysSendPath || spec.Path != "" {
			tr["path"] = spec.Path
		}
		if spec.Host != "" {
			tr["host"] = spec.Host
		}
		if len(spec.Headers) > 0 {
			tr["headers"] = spec.Headers
		}
		return tr, true
	default:
		return nil, false
	}
}

// ApplyHysteria2SingboxOptions 通过 set 回调统一写入 Hysteria2 的 obfs、up_mbps、down_mbps。
func ApplyHysteria2SingboxOptions(set func(key string, val any), obfs, obfsPassword, up, down string) {
	if obfs = strings.TrimSpace(obfs); obfs != "" {
		m := map[string]any{"type": obfs}
		if obfsPassword != "" {
			m["password"] = obfsPassword
		}
		set("obfs", m)
	}
	if n, ok := ParseBandwidthMbps(up); ok {
		set("up_mbps", n)
	}
	if n, ok := ParseBandwidthMbps(down); ok {
		set("down_mbps", n)
	}
}

// SingboxWireGuardEndpointSpec 描述 sing-box 1.11+ WireGuard endpoint。
type SingboxWireGuardEndpointSpec struct {
	Tag          string
	Server       string
	Port         any
	Address      []string
	PrivateKey   string
	PublicKey    string
	PresharedKey string
	AllowedIPs   []string
	Reserved     []int
	MTU          int
	Keepalive    int
}

// BuildSingboxWireGuardEndpoint 构造 sing-box 1.11+ endpoints 格式的 WireGuard 配置。
func BuildSingboxWireGuardEndpoint(spec SingboxWireGuardEndpointSpec) map[string]any {
	allowed := spec.AllowedIPs
	if len(allowed) == 0 {
		allowed = DefaultWireGuardAllowedIPs()
	} else {
		allowed = slices.Clone(allowed)
	}
	peer := map[string]any{
		"address":     spec.Server,
		"port":        spec.Port,
		"public_key":  spec.PublicKey,
		"allowed_ips": allowed,
	}
	if spec.PresharedKey != "" {
		peer["pre_shared_key"] = spec.PresharedKey
	}
	if len(spec.Reserved) > 0 {
		peer["reserved"] = slices.Clone(spec.Reserved)
	}
	if spec.Keepalive > 0 {
		peer["persistent_keepalive_interval"] = spec.Keepalive
	}
	ep := map[string]any{
		"type":        "wireguard",
		"tag":         spec.Tag,
		"system":      false,
		"address":     slices.Clone(spec.Address),
		"private_key": spec.PrivateKey,
		"peers":       []any{peer},
	}
	if spec.MTU > 0 {
		ep["mtu"] = spec.MTU
	}
	return ep
}

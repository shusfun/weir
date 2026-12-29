package model

import (
	"encoding/json"
	"log/slog"
	"strings"
)

// OutboundSourceSubscription 标识由订阅源同步生成的出站记录。
const OutboundSourceSubscription = "subscription"

// Inbound 描述交给内核模板引擎渲染的单条入站配置。
// JSON 标签同时用于控制面 settings 严格校验与 AI 草稿可编辑字段枚举，增删字段须同步核对。
type Inbound struct {
	// 基础标识与监听参数
	ID       int64  `json:"id"`
	UUID     string `json:"uuid"`
	Remark   string `json:"remark"`
	Protocol string `json:"protocol"`
	Core     string `json:"core"`
	Listen   string `json:"listen,omitempty"`
	Port     int    `json:"port"`
	Network  string `json:"network"`
	Security string `json:"security"`
	Enabled  bool   `json:"enabled"`

	// 传输层参数（WS / HTTPUpgrade / gRPC / XHTTP）
	WsPath          string `json:"ws_path"`
	WsHost          string `json:"ws_host"`
	HTTPUpgradePath string `json:"httpupgrade_path"`
	HTTPUpgradeHost string `json:"httpupgrade_host"`
	GrpcServiceName string `json:"grpc_service_name"`
	XHTTPPath       string `json:"xhttp_path"`
	XHTTPMode       string `json:"xhttp_mode"`

	// TLS 与托管证书
	CertificateID  int64  `json:"certificate_id,omitempty"`
	TLSCertFile    string `json:"tls_cert_file"`
	TLSKeyFile     string `json:"tls_key_file"`
	TLSSNI         string `json:"tls_sni"`
	TLSFingerprint string `json:"tls_fingerprint"`
	TLSALPN        string `json:"tls_alpn"`

	// REALITY 参数
	RealityDest        string `json:"reality_dest"`
	RealityServerNames string `json:"reality_server_names"`
	RealityShortID     string `json:"reality_short_id"`
	RealityPrivateKey  string `json:"reality_private_key"`
	RealityPublicKey   string `json:"reality_public_key"`

	// Shadowsocks 与内部传输选项
	SSMethod   string `json:"ss_method"`
	SSPassword string `json:"ss_password"`
	TCPOnly    bool   `json:"tcp_only,omitempty"`

	// Hysteria2 参数
	Hy2UpMbps       int    `json:"hy2_up_mbps"`
	Hy2DownMbps     int    `json:"hy2_down_mbps"`
	Hy2Obfs         string `json:"hy2_obfs"`
	Hy2ObfsPassword string `json:"hy2_obfs_password"`
	Hy2MPort        string `json:"hy2_mport"`

	// TUIC 参数
	TuicCongestionControl string `json:"tuic_congestion_control"`
	TuicZeroRTT           bool   `json:"tuic_zero_rtt"`

	// WireGuard 参数
	WgPrivateKey    string `json:"wg_private_key"`
	WgAddress       string `json:"wg_address"`
	WgPeerPublicKey string `json:"wg_peer_public_key"`
	WgAllowedIPs    string `json:"wg_allowed_ips"`
	WgEndpoint      string `json:"wg_endpoint"`
	WgPresharedKey  string `json:"wg_preshared_key"`
	WgMTU           int    `json:"wg_mtu"`

	// ShadowTLS 参数
	ShadowTLSVersion  int    `json:"shadowtls_version"`
	ShadowTLSPassword string `json:"shadowtls_password"`

	// 入站凭据列表
	Clients []Client `json:"clients"`
}

// Client 表示绑定在入站上的一条用户或内部凭据。
type Client struct {
	ID                int64  `json:"id"`
	InboundID         int64  `json:"inbound_id"`
	UUID              string `json:"uuid"`
	CredentialID      string `json:"credential_id,omitempty"`
	Password          string `json:"password,omitempty"`
	SubscriptionToken string `json:"subscription_token,omitempty"`
	StatsKey          string `json:"stats_key,omitempty"`
	Email             string `json:"email"`
	Enabled           bool   `json:"enabled"`
	TrafficLimit      int64  `json:"traffic_limit"`
	ExpiryAt          int64  `json:"expiry_at"`
}

// CredentialIDValue 优先返回去掉首尾空白后的 CredentialID，为空时回落到 UUID。
func (c Client) CredentialIDValue() string {
	if trimmed := strings.TrimSpace(c.CredentialID); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(c.UUID)
}

// PasswordValue 在 Password 含非空白字符时原样返回，否则回落到 UUID。
func (c Client) PasswordValue() string {
	if strings.TrimSpace(c.Password) != "" {
		return c.Password
	}
	return c.UUID
}

// Outbound 描述内核模板引擎使用的出站节点档案。
type Outbound struct {
	ID                   int64    `json:"id"`
	Tag                  string   `json:"tag"`
	Remark               string   `json:"remark"`
	Protocol             string   `json:"protocol"`
	Address              string   `json:"address"`
	Port                 int      `json:"port"`
	Username             string   `json:"username"`
	Password             string   `json:"password"`
	SupportedCores       []string `json:"supported_cores"`
	Enabled              bool     `json:"enabled"`
	Sort                 int      `json:"sort"`
	Source               string   `json:"source"`
	SubscriptionID       int64    `json:"subscription_id,omitempty"`
	SubscriptionIdentity string   `json:"subscription_identity,omitempty"`
	RawLink              string   `json:"raw_link,omitempty"`
	SettingsJSON         string   `json:"settings_json,omitempty"`
	LastSeenAt           string   `json:"last_seen_at,omitempty"`
}

// RoutingRule 描述一条按优先级排列的分流规则。
type RoutingRule struct {
	ID          int64  `json:"id"`
	InboundID   int64  `json:"inbound_id,omitempty"`
	InboundTag  string `json:"inbound_tag"`
	ClientID    int64  `json:"client_id,omitempty"`
	ClientEmail string `json:"client_email,omitempty"`
	OutboundID  int64  `json:"outbound_id,omitempty"`
	OutboundTag string `json:"outbound_tag"`
	Domain      string `json:"domain"`
	IP          string `json:"ip"`
	RuleSet     string `json:"rule_set"`
	Protocol    string `json:"protocol"`
	Enabled     bool   `json:"enabled"`
	Sort        int    `json:"sort"`
}

// MaterializedSubscriptionOutbound 表示订阅解析后待持久化的出站条目。
type MaterializedSubscriptionOutbound struct {
	ID                   int64
	Position             int
	Tag                  string
	Remark               string
	Protocol             string
	Address              string
	Port                 int
	Username             string
	Password             string
	SubscriptionIdentity string
	RawLink              string
	SettingsJSON         string
}

// OutboundSettings 汇总出站节点的传输、TLS、REALITY 与协议特有选项。
type OutboundSettings struct {
	// 传输层
	Network     string `json:"network,omitempty"`
	Host        string `json:"host,omitempty"`
	Path        string `json:"path,omitempty"`
	ServiceName string `json:"service_name,omitempty"`
	Mode        string `json:"mode,omitempty"` // XHTTP 模式：auto / packet-up / stream-up / stream-one
	Flow        string `json:"flow,omitempty"`
	Method      string `json:"method,omitempty"`
	UDPOverTCP  bool   `json:"udp_over_tcp,omitempty"`

	// 安全层与证书校验
	Security           string   `json:"security,omitempty"`
	TLS                bool     `json:"tls,omitempty"`
	Reality            bool     `json:"reality,omitempty"`
	SNI                string   `json:"sni,omitempty"`
	Fingerprint        string   `json:"fp,omitempty"`
	ALPN               []string `json:"alpn,omitempty"`
	PublicKey          string   `json:"pbk,omitempty"`
	ShortID            string   `json:"sid,omitempty"`
	AllowInsecure      bool     `json:"allow_insecure,omitempty"`
	TrustedCertificate string   `json:"trusted_certificate,omitempty"`
	SPKI               string   `json:"spki,omitempty"`

	// 特定协议扩展
	Obfs              string `json:"obfs,omitempty"`
	ObfsPassword      string `json:"obfs_password,omitempty"`
	CongestionControl string `json:"congestion_control,omitempty"`
	ZeroRTT           bool   `json:"zero_rtt,omitempty"`
	ShadowTLSVersion  int    `json:"shadowtls_version,omitempty"`
}

// ParseOutboundSettings 将出站 settings JSON 解码为 OutboundSettings；空白输入返回零值。
func ParseOutboundSettings(raw string) OutboundSettings {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return OutboundSettings{}
	}
	var out OutboundSettings
	// json-err-tolerated: ParseOutboundSettings preserves single-return API for render/view callers and logs WARN on invalid JSON
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		slog.Warn("kernelconf: parse outbound settings failed", "err", err)
	}
	return out
}

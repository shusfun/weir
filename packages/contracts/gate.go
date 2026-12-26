package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// GateConfig 是中心下发给某台 Gate 的完整期望配置。Gate 只按版本号整份应用，
// 用同一程序内的构建器生成内核配置；中心离线时仍可据此在本地剔除到期 / 超额凭据。
type GateConfig struct {
	TraceID     string                        `json:"trace_id,omitempty"`
	Revision    int64                         `json:"revision"`
	Version     string                        `json:"version"` // 中心程序版本；与 Gate 不一致时 Gate 先自更新
	Kernels     map[string]Kernel             `json:"kernels"` // "xray" / "sing-box"
	Drivers     map[string]string             `json:"drivers"` // 内核 → 驱动 YAML（已按锁定版本选好、展开 extends）
	Ports       PortPlan                      `json:"ports"`
	Inbounds    []Inbound                     `json:"inbounds"`
	Outbounds   []Outbound                    `json:"outbounds"`
	Routes      []Route                       `json:"routes"`
	Credentials []Credential                  `json:"credentials"`
	Certs       []CertRef                     `json:"certs"`
	Budgets     map[string]GateBudget         `json:"budgets"` // 用户键 → 本 Gate 可用额度
	Meta        map[string]string             `json:"meta,omitempty"`
	Firewall    *FirewallPlan                 `json:"firewall,omitempty"`
	Bridges     []OutboundBridge              `json:"bridges,omitempty"`
	Observers   map[string]ConnectionObserver `json:"observers,omitempty"`
	BrowserTest *BrowserTestPlan              `json:"browser_test,omitempty"`
	EdgeFront   *EdgeFrontConfig              `json:"edge_front,omitempty"`
	// ExecutionOnly 为真时，这份正文只携带额度等执行状态，不能当作内核配置应用。
	// CertOnly 为真时只同步证书文件，不应用内核配置、不推进已应用版本。
	ExecutionOnly   bool  `json:"execution_only,omitempty"`
	CertOnly        bool  `json:"cert_only,omitempty"`
	ExecutionSeq    int64 `json:"execution_seq,omitempty"`
	ForceDisconnect *bool `json:"force_disconnect,omitempty"`
}

// Kernel pins a verified archive or an explicitly imported binary. SHA256 is
// the binary digest for legacy/offline imports; Artifact is preferred.
type Kernel struct {
	Version  string          `json:"version"`
	SHA256   string          `json:"sha256,omitempty"`
	Artifact *KernelArtifact `json:"artifact,omitempty"`
}

// PortPlan 由中心按 Gate 上报的占用端口分配，只监听回环。
type PortPlan struct {
	XrayStats    int `json:"xray_stats"`
	SingboxStats int `json:"singbox_stats"`
}

// Inbound 对应一个节点。Settings 存放协议相关字段（与构建器字段同名）。
type Inbound struct {
	ID       int64          `json:"id"`
	Tag      string         `json:"tag"`
	Kernel   string         `json:"kernel"`
	Protocol string         `json:"protocol"`
	Port     int            `json:"port"`
	Network  string         `json:"network"`
	Security string         `json:"security"`
	CertID   int64          `json:"cert_id,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

// Outbound 是出口：直连、家宽 SOCKS5、另一台 Gate 或其他协议。
type Outbound struct {
	RuleID   int64          `json:"rule_id,omitempty"`
	ID       int64          `json:"id"`
	Tag      string         `json:"tag"`
	Protocol string         `json:"protocol"`
	Address  string         `json:"address,omitempty"`
	Port     int            `json:"port,omitempty"`
	Username string         `json:"username,omitempty"`
	Password string         `json:"password,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
	// Client is the locally converted mihomo proxy. ClientOnly prevents native
	// rendering from discarding parameters that its driver cannot express.
	Client     map[string]any `json:"client,omitempty"`
	ClientOnly bool           `json:"client_only,omitempty"`
	// Members 非空表示这是「一组」出口（Protocol 为 group）：全部成员都下发，由内核按延迟自动选、出故障自动切换
	// （Xray balancer + observatory，sing-box urltest）。成员的 ID / Tag 由生成器分配。
	Members []Outbound `json:"members,omitempty"`
}

// OutboundBridge is an authenticated, loopback-only SOCKS handoff. The original
// outbound remains the target; a failed handoff must never select direct.
type OutboundBridge struct {
	FromKernel  string `json:"from_kernel"`
	OutboundTag string `json:"outbound_tag"`
	Kernel      string `json:"kernel"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
}

const ConfigOutboundBridges = "outbound-bridges"
const ConfigUoT = "udp-over-tcp"

// MaxGroupMembers 是「一组」出口的成员上限。
const MaxGroupMembers = 50

// 「一组」出口由内核探测成员延迟：探测地址与间隔（端到端测试中换成本机地址与更短的间隔）。
var (
	GroupProbeURL   = "https://www.gstatic.com/generate_204"
	GroupProbeEvery = "3m"
)

// Route 把某入站（可限定某凭据）的流量送往指定出口；Priority 小者优先。
type Route struct {
	ID          int64  `json:"id"`
	InboundTag  string `json:"inbound_tag,omitempty"`
	StatsKey    string `json:"stats_key,omitempty"`
	OutboundTag string `json:"outbound_tag"`
	Domain      string `json:"domain,omitempty"`
	IP          string `json:"ip,omitempty"`
	Priority    int    `json:"priority"`
}

// Credential 是某个链接在某个节点上的独立凭据。StatsKey 用作内核里的用户标识。
// Internal 为真时是系统内部凭据（如链式代理入口到出口那一跳），不计入用户额度。
// StartsAt / ExpiresAt 是这条凭据的可用时段（链接的生效时间与用户到期取交集），Gate 本地按时启停。
type Credential struct {
	ID        int64      `json:"id"`
	InboundID int64      `json:"inbound_id"`
	StatsKey  string     `json:"stats_key"`
	UserKey   string     `json:"user_key"`
	UUID      string     `json:"uuid,omitempty"`
	Password  string     `json:"password,omitempty"`
	StartsAt  *time.Time `json:"starts_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Internal  bool       `json:"internal,omitempty"`
	// Revoke 非空表示这条凭据仍要下发，但不得进入内核：disabled 是停用。
	// 到期和额度用尽由 Gate 本地判断，用来和普通删除区分，避免误重启。
	Revoke string `json:"revoke,omitempty"`
}

// InWindow 判断此刻是否在凭据的可用时段内。
func (c Credential) InWindow(now time.Time) bool {
	if c.StartsAt != nil && now.Before(*c.StartsAt) {
		return false
	}
	return c.ExpiresAt == nil || now.Before(*c.ExpiresAt)
}

// GateBudget 是某用户在本 Gate 上累计可用的字节数；Unlimited 时不限。
// Used 是中心已记账的该用户在本 Gate 的累计用量：Gate 在此基础上叠加尚未上报的本地用量，
// 中心离线时仍能在用满 Allocated 时停用该用户。
type GateBudget struct {
	Allocated int64 `json:"allocated"`
	Used      int64 `json:"used"`
	Unlimited bool  `json:"unlimited,omitempty"`
}

// CertRef 引用一张证书；Gate 按 ID 下载 PEM 并核对摘要。
// Panel 非空表示这是 VPS 上 1Panel 管理的本机 IP 证书（值为该 IP）：私钥只在 Gate 本机，
// Gate 缺文件时经 1Panel 取得，不从中心下载，也不核对摘要（1Panel 会自动续签）。
type CertRef struct {
	ID     int64  `json:"id"`
	SHA256 string `json:"sha256"`
	Panel  string `json:"panel,omitempty"`
}

// GateState 是 Gate 应用配置后的上报。
type GateState struct {
	AppliedRevision int64        `json:"applied_revision"`
	FailedRevision  int64        `json:"failed_revision,omitempty"`
	Error           string       `json:"error,omitempty"`
	ConflictPort    int          `json:"conflict_port,omitempty"`
	Apply           *ApplyReport `json:"apply,omitempty"`
	ExecutionSeq    int64        `json:"execution_seq,omitempty"`
	// CertSynced 表示这次只确认证书文件已换上，不是新的配置版本。
	CertSynced bool `json:"cert_synced,omitempty"`
}

// CertSum 是证书与私钥一起计算的摘要；中心下发、Gate 核对已安装文件都用它。
func CertSum(certPEM, keyPEM string) string {
	h := sha256.New()
	h.Write([]byte(certPEM))
	h.Write([]byte{0})
	h.Write([]byte(keyPEM))
	return hex.EncodeToString(h.Sum(nil))
}

// WireGuard 地址：服务端固定 10.77.0.1/16，每个凭据按 ID 分到一个 /32（中心生成节点链接、Gate 生成配置都用它）。
const WGServerAddress = "10.77.0.1/16"

func WGClientAddress(credentialID int64) string {
	n := credentialID%65532 + 2
	return fmt.Sprintf("10.77.%d.%d/32", n/256, n%256)
}

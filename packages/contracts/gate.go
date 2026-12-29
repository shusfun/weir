package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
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
	// ConnectionReaper 非空时 Gate 经 Observers["sing-box"] 观测链式出口连接并回收空闲 TCP。
	ConnectionReaper *ConnectionReaperPlan `json:"connection_reaper,omitempty"`
	// ExitShapers 是配置了并发上限的 SOCKS5 出口的建连准入计划；内核把这些出站改连回环准入端口。
	ExitShapers []ExitShaperSpec `json:"exit_shapers,omitempty"`
	BrowserTest *BrowserTestPlan `json:"browser_test,omitempty"`
	EdgeFront   *EdgeFrontConfig `json:"edge_front,omitempty"`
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

// 空闲连接回收的边界。sing-box 对中继 TCP 只有 10 分钟 keep-alive、没有空闲回收；
// SSE 等流式回复的思考阶段可能超过 60 秒没有字节，所以空闲判定不低于 300 秒。
const (
	ConnectionReaperMinIdleSec   = 300
	ConnectionReaperMaxIdleSec   = 86400
	ConnectionReaperDefaultWater = 48
	ConnectionReaperMaxWater     = 4096
)

// ConnectionReaperPlan 是 Gate 链式出口的空闲 TCP 回收计划。某出口的连接总数（TCP + UDP）
// 超过软水位时，只关闭连续 IdleSec 以上没有字节增量的 TCP，从空闲最久的开始，最多关到回到水位；
// UDP 与有字节增量的连接永不关闭，不超水位不关闭任何连接。PerOutbound 按出口 Tag 覆盖默认水位。
type ConnectionReaperPlan struct {
	Enabled      bool           `json:"enabled"`
	IdleSec      int            `json:"idle_sec"`
	DefaultWater int            `json:"default_water"`
	PerOutbound  map[string]int `json:"per_outbound,omitempty"`
}

// DefaultConnectionReaperPlan 是中心对存在 sing-box 链式出口的 Gate 默认下发的计划。
func DefaultConnectionReaperPlan() ConnectionReaperPlan {
	return ConnectionReaperPlan{Enabled: true, IdleSec: ConnectionReaperMinIdleSec, DefaultWater: ConnectionReaperDefaultWater}
}

func (p ConnectionReaperPlan) Validate() error {
	if p.IdleSec < ConnectionReaperMinIdleSec || p.IdleSec > ConnectionReaperMaxIdleSec {
		return fmt.Errorf("connection reaper idle_sec must be %d-%d", ConnectionReaperMinIdleSec, ConnectionReaperMaxIdleSec)
	}
	if p.DefaultWater < 1 || p.DefaultWater > ConnectionReaperMaxWater {
		return fmt.Errorf("connection reaper default_water must be 1-%d", ConnectionReaperMaxWater)
	}
	if len(p.PerOutbound) > MaxExitConnStats {
		return fmt.Errorf("connection reaper per_outbound allows at most %d outbounds", MaxExitConnStats)
	}
	for tag, water := range p.PerOutbound {
		if tag == "" || len(tag) > 128 || water < 1 || water > ConnectionReaperMaxWater {
			return fmt.Errorf("connection reaper watermark for %q must be 1-%d", tag, ConnectionReaperMaxWater)
		}
	}
	return nil
}

// ConfigExitShaper 是 Gate 声明能托管建连准入器（第二档出口连接治理）的配置特性。
const ConfigExitShaper = "exit-shaper"

// 建连准入器的边界。排队上限必须严格小于 sing-box v1.12 的 TCP 拨号超时（constant.TCPConnectTimeout = 5s），
// 否则内核先放弃拨号，准入器之后放行的连接会成为没人接的半开连接。
const (
	SingboxTCPConnectTimeoutMS = 5000
	DefaultExitShaperQueueMS   = 1500
	MinExitShaperQueueMS       = 100
	MaxExitShaperQueueMS       = 2500
	DefaultExitShaperIdleSec   = 120
	MinExitShaperIdleSec       = 30
	MaxExitShaperIdleSec       = 3600
	MaxExitShaperConcurrency   = 512
	DefaultExitShaperMaxConns  = 512
	// MaxExitShapers 是一台 Gate 上准入计划的条数上限（出口 Tag 与分流规则计量副本合计）。
	MaxExitShapers = 256
)

// 编译期断言：排队上限严格小于 sing-box 默认 TCP 拨号超时。
var _ [SingboxTCPConnectTimeoutMS - MaxExitShaperQueueMS - 1]byte

// ExitShaperSpec 是一个出站经回环准入端口连上游 SOCKS5 的计划。同一上游的多个出站 Tag
// （出口本身与分流规则计量副本）共用同一个 ListenPort，参数必须完全一致，共享同一份并发配额。
// MaxConcurrency 是本 Gate 分得的 TCP 并发配额；UDP ASSOCIATE 控制连接不计入、永不驱逐。
type ExitShaperSpec struct {
	OutboundTag    string `json:"outbound_tag"`
	ListenPort     int    `json:"listen_port"`
	UpstreamAddr   string `json:"upstream_addr"`
	UpstreamPort   int    `json:"upstream_port"`
	MaxConcurrency int    `json:"max_concurrency"`
	QueueMS        int    `json:"queue_ms"`
	IdleEvictSec   int    `json:"idle_evict_sec"`
	MaxTotalConns  int    `json:"max_total_conns"`
}

// Validate 检查单条计划的取值范围；端口冲突与同端口一致性由 ValidateExitShapers 检查。
func (s ExitShaperSpec) Validate() error {
	switch {
	case s.OutboundTag == "" || len(s.OutboundTag) > 128:
		return errors.New("exit shaper outbound_tag must be 1-128 bytes")
	case s.ListenPort < 1 || s.ListenPort > 65535:
		return fmt.Errorf("exit shaper %q listen_port must be 1-65535", s.OutboundTag)
	case strings.TrimSpace(s.UpstreamAddr) == "" || len(s.UpstreamAddr) > 255:
		return fmt.Errorf("exit shaper %q upstream_addr missing", s.OutboundTag)
	case s.UpstreamPort < 1 || s.UpstreamPort > 65535:
		return fmt.Errorf("exit shaper %q upstream_port must be 1-65535", s.OutboundTag)
	case s.MaxConcurrency < 1 || s.MaxConcurrency > MaxExitShaperConcurrency:
		return fmt.Errorf("exit shaper %q max_concurrency must be 1-%d", s.OutboundTag, MaxExitShaperConcurrency)
	case s.QueueMS < MinExitShaperQueueMS || s.QueueMS > MaxExitShaperQueueMS:
		return fmt.Errorf("exit shaper %q queue_ms must be %d-%d", s.OutboundTag, MinExitShaperQueueMS, MaxExitShaperQueueMS)
	case s.IdleEvictSec < MinExitShaperIdleSec || s.IdleEvictSec > MaxExitShaperIdleSec:
		return fmt.Errorf("exit shaper %q idle_evict_sec must be %d-%d", s.OutboundTag, MinExitShaperIdleSec, MaxExitShaperIdleSec)
	case s.MaxTotalConns < s.MaxConcurrency || s.MaxTotalConns > 4*DefaultExitShaperMaxConns:
		return fmt.Errorf("exit shaper %q max_total_conns must be %d-%d", s.OutboundTag, s.MaxConcurrency, 4*DefaultExitShaperMaxConns)
	}
	return nil
}

// sameListener 报告两条计划是否可共用一个准入端口（除 OutboundTag 外完全一致）。
func (s ExitShaperSpec) sameListener(o ExitShaperSpec) bool {
	s.OutboundTag, o.OutboundTag = "", ""
	return s == o
}

// ValidateExitShapers 检查整批计划：每条取值合法、Tag 不重复、共用端口的计划参数一致。
func ValidateExitShapers(specs []ExitShaperSpec) error {
	if len(specs) > MaxExitShapers {
		return fmt.Errorf("at most %d exit shapers", MaxExitShapers)
	}
	tags := map[string]bool{}
	byPort := map[int]ExitShaperSpec{}
	for _, s := range specs {
		if err := s.Validate(); err != nil {
			return err
		}
		if tags[s.OutboundTag] {
			return fmt.Errorf("exit shaper %q declared twice", s.OutboundTag)
		}
		tags[s.OutboundTag] = true
		if prev, ok := byPort[s.ListenPort]; ok && !prev.sameListener(s) {
			return fmt.Errorf("exit shapers %q and %q share port %d with different parameters", prev.OutboundTag, s.OutboundTag, s.ListenPort)
		}
		byPort[s.ListenPort] = s
	}
	return nil
}

// ExitShaperPorts 返回整批计划占用的回环端口（去重、升序）。
func ExitShaperPorts(specs []ExitShaperSpec) []int {
	seen := map[int]bool{}
	var out []int
	for _, s := range specs {
		if !seen[s.ListenPort] {
			seen[s.ListenPort] = true
			out = append(out, s.ListenPort)
		}
	}
	sort.Ints(out)
	return out
}

// Watermark 返回某出口的软水位。
func (p ConnectionReaperPlan) Watermark(outboundTag string) int {
	if w, ok := p.PerOutbound[outboundTag]; ok {
		return w
	}
	return p.DefaultWater
}

// ChainedOutbound 判断经此出口的流量是否还要再走一跳（直连、阻断、DNS 是 Gate 本机动作，不算）。
// 「一组」出口只要有一个成员是链式就算。
func ChainedOutbound(o Outbound) bool {
	if o.Protocol == "group" {
		for _, m := range o.Members {
			if ChainedOutbound(m) {
				return true
			}
		}
		return false
	}
	switch strings.ToLower(strings.TrimSpace(o.Protocol)) {
	case "", "freedom", "direct", "blackhole", "block", "dns":
		return false
	}
	return true
}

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

// GateStateCorruptPrefix marks Gate.LastError when the Gate detected a corrupt local state file,
// quarantined it, and continued running with a fresh metering epoch.
const GateStateCorruptPrefix = "本地状态文件损坏已隔离："

// GateStateCorruptDefaultReason is the fallback message recorded when a Gate reports
// state corruption without a more specific detail string.
const GateStateCorruptDefaultReason = GateStateCorruptPrefix + "Gate 本地状态文件损坏并已隔离，已以新计量纪元继续运行"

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
	// StateCorrupt 表示 Gate 本地 state.json 解码失败（或重启时仍存在未确认上报的隔离文件），
	// 已隔离并以新计量纪元继续运行。
	StateCorrupt bool `json:"state_corrupt,omitempty"`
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

package contracts

import "time"

// PairRequest 是 Gate 首次配对。Token 为一次性预批准凭证（本机配对或「添加 Gate」生成）。
type PairRequest struct {
	Name      string `json:"name"`
	PublicKey string `json:"public_key"` // Ed25519，base64
	Token     string `json:"token"`
	Role      string `json:"role,omitempty"`
}

type PairResult struct {
	GateID int64 `json:"gate_id"`
}

// Heartbeat 每 30 秒上报一次；ListeningPorts 为本机实际在监听的端口（含其他程序）。
type Heartbeat struct {
	Protocol        int               `json:"protocol,omitempty"`
	Digest          string            `json:"digest,omitempty"`
	Full            bool              `json:"full,omitempty"`
	NodeTestVersion int               `json:"node_test_version,omitempty"`
	Version         string            `json:"version,omitempty"`
	Hostname        string            `json:"hostname,omitempty"`
	Arch            string            `json:"arch,omitempty"`
	ListeningPorts  []ListeningPort   `json:"listening_ports,omitempty"`
	Kernels         map[string]string `json:"kernels,omitempty"` // 实际运行的内核版本；全量报文中缺失表示未运行
	Host            *HostSample       `json:"host,omitempty"`
	Center          string            `json:"center,omitempty"` // Gate 正在连接的中心地址
	Panel           *PanelStatus      `json:"panel,omitempty"`
	// PanelCerts 是本机 1Panel 证书的当前状态（证书 ID → 摘要与到期），1Panel 续签后中心据此更新。
	PanelCerts map[string]PanelCert `json:"panel_certs,omitempty"`
	// Firewall 是本机防火墙的状态（读不到时为空，中心显示「未知」）。
	Firewall *FirewallStatus `json:"firewall,omitempty"`
	// SelfUpdate 是最近一次自更新失败的原因；更新成功（进程已换成新版本）或已与中心同版本时为空。
	SelfUpdate *SelfUpdateStatus `json:"self_update,omitempty"`
	// KernelEvents 是上次心跳之后发生的内核启停。崩溃发生在两次应用之间时也从这里上报。
	KernelEvents []KernelEvent `json:"kernel_events,omitempty"`
	// ExitConnections 是 sing-box 链式出口的连接直方图（每个链式出口一条，零连接也列出），
	// 随每次心跳上报、不计入摘要；为空表示这台 Gate 没有可观测的链式出口或本轮读不到，中心显示「未知」。
	ExitConnections []ExitConnStat `json:"exit_connections,omitempty"`
	// ActiveConnections 是各内核当前的活跃连接数（内核名 → 当前连接数）；
	// 读不到时对应值为 nil，中心显示「未知」，不能写成 0；不计入心跳摘要。
	ActiveConnections map[string]*int `json:"active_connections,omitempty"`
	// CenterSwitch 是最近一次切换中心地址失败或回滚的状态，不计入心跳摘要；
	// 切换失败或回滚后每次心跳都带，直到成功切换或目标变化。
	CenterSwitch *CenterSwitchStatus `json:"center_switch,omitempty"`
}

// CenterSwitchStatus 是 Gate 切换中心地址失败或回滚时随心跳上报的状态。
type CenterSwitchStatus struct {
	Target     string    `json:"target"`
	Error      string    `json:"error,omitempty"`
	RolledBack bool      `json:"rolled_back,omitempty"`
	At         time.Time `json:"at"`
}

// MaxExitConnStats 是一次心跳里出口连接直方图的条数上限。
const MaxExitConnStats = 64

// ExitConnStat 是某个链式出口（GateConfig 里的出口 Tag）此刻的连接数。IdleTCP 是连续
// ConnectionReaperPlan.IdleSec 以上没有字节增量的 TCP；ReapedTotal 是 Gate 进程启动以来因超软水位关闭的空闲 TCP 累计数。
type ExitConnStat struct {
	OutboundTag string `json:"outbound_tag"`
	ActiveTCP   int    `json:"active_tcp"`
	IdleTCP     int    `json:"idle_tcp"`
	UDP         int    `json:"udp"`
	ReapedTotal int64  `json:"reaped_total,omitempty"`
}

// SelfUpdateStatus 是 Gate 自更新到中心版本的进度或失败原因。State：downloading（Done / Total / Source 为进度）、
// replacing（交给辅助程序替换）、failed（Error 为原因，失败后 10 分钟内不自动重试，手动更新不受限）。
type SelfUpdateStatus struct {
	Version string    `json:"version"` // 要更新到的版本（中心的版本）
	State   string    `json:"state,omitempty"`
	Done    int64     `json:"done,omitempty"`
	Total   int64     `json:"total,omitempty"`
	Speed   int64     `json:"speed,omitempty"`
	Source  string    `json:"source,omitempty"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
}

// ReleaseTarget 是心跳回复里 Gate 要更新到的版本：Gate 版本与中心不同时才有。
// URLs 是这台 Gate 架构的发布包（weir-<版本>-linux-<架构>.tar.gz）按「GitHub 加速」顺序的下载地址，
// SHA256 是中心从 GitHub 读到的官方摘要；Gate 下载后按它校验，再按包内 SHA256SUMS 校验程序。
// 都失败（或没有正式发布、URLs 为空）时从中心的 /agent/release/<版本> 下载。
type ReleaseTarget struct {
	Version         string   `json:"version"`
	SHA256          string   `json:"sha256,omitempty"`
	URLs            []string `json:"urls,omitempty"`
	CenterSHA256    string   `json:"center_sha256,omitempty"`
	CenterSize      int64    `json:"center_size,omitempty"`
	RolloutRevision int64    `json:"rollout_revision,omitempty"` // >0 表示受控灰度批次修订号，变更时允许重试而不受 10 分钟自动冷却限制
}

// PanelStatus 是 Gate 本机 1Panel 的状态。API 密钥只存在 Gate 本机（root 可读），从不上报。
type PanelStatus struct {
	HTTP01Webroot bool   `json:"http01_webroot,omitempty"`
	Kind          string `json:"kind,omitempty"`
	Detected      bool   `json:"detected"`
	Configured    bool   `json:"configured"`
	Version       string `json:"version,omitempty"`
	Error         string `json:"error,omitempty"`
}

// PanelCert 是 1Panel 管理的一张证书：证书正文（公开）、证书与私钥一起的摘要、到期时间。
type PanelCert struct {
	CertPEM  string    `json:"cert_pem,omitempty"`
	SHA256   string    `json:"sha256"`
	NotAfter time.Time `json:"not_after"`
}

// FirewallStatus 是 Gate 本机的防火墙：Tool 为 ufw / firewalld / iptables / none（没有防火墙）；
// Active 为假表示未启用（全部放行）；Rules 是放行的端口，形如 443/tcp、20000:20100/udp、8443（不分协议）。
type FirewallStatus struct {
	ManagedVersion int      `json:"managed_version,omitempty"`
	Tool           string   `json:"tool"`
	Active         bool     `json:"active"`
	Rules          []string `json:"rules,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// HeartbeatReply 是中心对心跳的回复。Center 为中心记录的公共地址；GateOrigin 为 Gate 专用中心地址，
// 为空时沿用 Center。目标地址与 Gate 当前连接的不同时，Gate 先用新地址完成设备认证，成功后改用新地址（单机角色经回环连接，不切换）。
type HeartbeatReply struct {
	HeartbeatProtocol int            `json:"heartbeat_protocol,omitempty"`
	Digest            string         `json:"digest,omitempty"`
	NeedFull          bool           `json:"need_full,omitempty"`
	ConfigRevision    int64          `json:"config_revision"`
	Center            string         `json:"center,omitempty"`
	GateOrigin        string         `json:"gate_origin,omitempty"` // Gate 专用中心地址；空 = 沿用 Center
	Release           *ReleaseTarget `json:"release,omitempty"`
}

type PortOwner struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
}

type ListeningPort struct {
	Port    int        `json:"port"`
	Proto   string     `json:"proto"` // tcp / udp
	Process string     `json:"process,omitempty"`
	Owner   *PortOwner `json:"owner,omitempty"`
}

// HostSample 只读主机观测；读取失败的字段保持为空，中心显示为「未知」。
type HostSample struct {
	BootID                string                   `json:"boot_id,omitempty"`
	Processes             map[string]ProcessSample `json:"processes,omitempty"`
	ObservationID         string                   `json:"observation_id,omitempty"`
	ObservedAt            time.Time                `json:"observed_at"`
	CPUPercent            *float64                 `json:"cpu_percent,omitempty"`
	CPUCores              *int                     `json:"cpu_cores,omitempty"`
	CPUModel              *string                  `json:"cpu_model,omitempty"`
	Virtualization        *string                  `json:"virtualization,omitempty"`
	OSName                *string                  `json:"os_name,omitempty"`
	KernelVersion         *string                  `json:"kernel_version,omitempty"`
	Load1                 *float64                 `json:"load1,omitempty"`
	Load5                 *float64                 `json:"load5,omitempty"`
	Load15                *float64                 `json:"load15,omitempty"`
	MemTotal              *uint64                  `json:"mem_total,omitempty"`
	MemUsed               *uint64                  `json:"mem_used,omitempty"`
	SwapTotal             *uint64                  `json:"swap_total,omitempty"`
	SwapUsed              *uint64                  `json:"swap_used,omitempty"`
	DiskTotal             *uint64                  `json:"disk_total,omitempty"`
	DiskUsed              *uint64                  `json:"disk_used,omitempty"`
	NetRxBytes            *uint64                  `json:"net_rx_bytes,omitempty"`
	NetTxBytes            *uint64                  `json:"net_tx_bytes,omitempty"`
	NetRxBps              *float64                 `json:"net_rx_bps,omitempty"`
	NetTxBps              *float64                 `json:"net_tx_bps,omitempty"`
	PhysicalIface         string                   `json:"physical_iface,omitempty"`
	ExcludedVirtualIfaces []string                 `json:"excluded_virtual_ifaces,omitempty"`
	TCPConns              *int                     `json:"tcp_conns,omitempty"`
	UDPConns              *int                     `json:"udp_conns,omitempty"`
	UptimeSecs            *uint64                  `json:"uptime_secs,omitempty"`
	Health                *HealthCheck             `json:"health,omitempty"`
}

// HealthCheck 的字段都是指针。读不到时省略，控制台显示「未知」，不能写成 0 或正常。
type HealthCheck struct {
	DNS            *string    `json:"dns,omitempty"`
	Congestion     *string    `json:"congestion,omitempty"`
	UDPBuffer      *int       `json:"udp_buffer,omitempty"`
	CPUSteal       *float64   `json:"cpu_steal,omitempty"`
	IPv6           *bool      `json:"ipv6,omitempty"`
	MTU            *int       `json:"mtu,omitempty"`
	Conntrack      *float64   `json:"conntrack_free,omitempty"`
	FileHandles    *float64   `json:"file_handles_free,omitempty"`
	CertDays       *int       `json:"cert_days,omitempty"`
	CertID         *int64     `json:"cert_id,omitempty"`
	CertNotBefore  *time.Time `json:"cert_not_before,omitempty"`
	CertExpiresAt  *time.Time `json:"cert_expires_at,omitempty"`
	CertExpiring   *bool      `json:"cert_expiring,omitempty"`
	CertObservedAt *time.Time `json:"cert_observed_at,omitempty"`
	// ActualQdisc 是物理主网卡根上实际挂的 qdisc（tc 读到的），与 default_qdisc 不是一回事。
	ActualQdisc      *string     `json:"actual_qdisc,omitempty"`
	TCPRmemMax       *int        `json:"tcp_rmem_max,omitempty"`
	TCPWmemMax       *int        `json:"tcp_wmem_max,omitempty"`
	TCPMSSClamped    *bool       `json:"tcpmss_clamped,omitempty"`
	TopNonProxyProcs []ProcUsage `json:"top_non_proxy_procs,omitempty"`
}

// ProcessSample distinguishes a confirmed stop from an unreadable observation.
// CPU is a percentage of the host's total capacity; MemoryRSS is in bytes.
type ProcessSample struct {
	ObservedAt time.Time `json:"observed_at"`
	State      string    `json:"state"`
	CPUPercent *float64  `json:"cpu_percent,omitempty"`
	MemoryRSS  *uint64   `json:"memory_rss,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// MeterReport 上报每个凭据自开机以来的累计字节数（单调递增，带纪元以识别内核重启）。
// 中心按差值记账；累计值回退或纪元变化时只按新纪元重新起算，不重复扣减。
type MeterReport struct {
	Protocol       int                 `json:"protocol,omitempty"`
	Partial        bool                `json:"partial,omitempty"`
	Revision       int64               `json:"revision"`
	Epoch          string              `json:"epoch"`
	Seq            int64               `json:"seq"`
	Usage          []MeterSample       `json:"usage"`
	Rules          []RuleMeterSample   `json:"rules,omitempty"`
	Domains        []DomainObservation `json:"domains,omitempty"`
	DomainCoverage []DomainCoverage    `json:"domain_coverage,omitempty"`
	Status         string              `json:"status"` // fresh / unavailable
}

// RuleMeterSample is native outbound observation, independent of billed credentials.
// Engine baselines are separate so restarting one engine cannot replay another.
type RuleMeterSample struct {
	RuleID     int64     `json:"rule_id"`
	Engine     string    `json:"engine"`
	Up         int64     `json:"up"`
	Down       int64     `json:"down"`
	ObservedAt time.Time `json:"observed_at"`
	Status     string    `json:"status"`
}

type MeterAck struct {
	Epoch    string `json:"epoch"`
	Seq      int64  `json:"seq"`
	Accepted bool   `json:"accepted"`
}

type MeterSample struct {
	StatsKey string `json:"stats_key"`
	Up       int64  `json:"up"`
	Down     int64  `json:"down"`
}

// Action 是 Gate 需要执行的一次性动作（白名单）；与期望配置分开，按 ID 幂等。
type Action struct {
	ID        int64          `json:"id"`
	Kind      string         `json:"kind"`
	Payload   map[string]any `json:"payload,omitempty"`
	ExpiresAt time.Time      `json:"expires_at"`
}

// 允许的动作种类；Gate 收到其他种类一律拒绝。
const (
	ActionReleaseReplace = "release.replace"
	ActionRealityProbe   = "reality.probe"
	ActionChainProbe     = "chain.probe"
	// ActionLiveStart 让 Gate 在 seconds 秒内每 2 秒上报一次实时计数（有人打开链路页时才发）。
	ActionLiveStart     = "live.start"
	ActionOutboundProbe = "outbound.probe"
	ActionDiagnostics   = "core.diagnostics"
	ActionCoreRestart   = "core.restart"
	ActionUninstall     = "gate.uninstall"
	// ActionNodeTest 在 Gate 本机回环上实测一份候选入站：起服务端内核与 sing-box 客户端，经代理真实下载。
	ActionNodeTest      = "node.test"
	ActionPanelDiscover = "panel.discover"
	// ActionACMEHTTP01 让 Gate 临时在 80 端口应答一次 ACME HTTP-01 验证（只回应验证路径，用完即关）。
	ActionACMEHTTP01 = "acme.http01"
	// ActionPanelConfigure 把管理员填写的 1Panel API 密钥交给 Gate（经一次性编号取回，中心不落库）。
	ActionPanelConfigure = "panel.configure"
	ActionPanelRemove    = "panel.remove"
	// ActionPanelCert 让 Gate 经本机 1Panel 申请（或找到已有的）本机 IP 证书。
	ActionPanelCert = "panel.cert"
	// ActionAssetFetch 让 Gate 替中心下载一个 GitHub 发布文件并分块上传给中心（见 AssetFetch）。
	ActionAssetFetch = "asset.fetch"
	// ActionHostRepair 只允许白名单里的系统参数，执行前备份，复测失败就回退。
	ActionHostRepair = "host.repair"
	// ActionSourceProbe 让 Gate 测一个下载来源的速度（见 SourceProbe），用于「GitHub 加速」的测速。
	ActionSourceProbe = "source.probe"
)

// AssetFetch 是 asset.fetch 的参数。URLs 只能是 github.com 的 https 地址及其镜像地址（Gate 再按 ghrelease 规则检查）；
// Gate 下载到本机临时文件、按 SHA256 校验通过后，用 PUT /agent/uploads/<UploadID>?offset=N 分块上传
// （每块不超过 UploadChunk；中心回复已收到的字节数，断开后从那里续传），最后由中心再按 SHA256 校验。
type AssetFetchResult struct {
	Size int64 `json:"size"`
}

type AssetFetch struct {
	UploadID string   `json:"upload_id"`
	URLs     []string `json:"urls"`
	SHA256   string   `json:"sha256"`
	Size     int64    `json:"size"`
	MaxSize  int64    `json:"max_size"`
}

// UploadChunk 是 Gate 上传的单块大小：低于反代常见的 1 MB 请求体限制。
const UploadChunk = 512 << 10

// UploadState 是中心对上传请求的回复：已收到并写入的字节数。
type UploadState struct {
	Received int64 `json:"received"`
}

// UploadProgress 是 Gate 替中心下载时上报的进度（POST /agent/uploads/<UploadID>/progress），只用于显示。
type UploadProgress struct {
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Speed  int64  `json:"speed"`
	Source string `json:"source,omitempty"`
}

// SourceProbe 是 source.probe 的参数：用 Range 取 URL 的前 Bytes 字节，返回 SourceProbeResult。
type SourceProbe struct {
	URL   string `json:"url"`
	Bytes int64  `json:"bytes"`
}

// SourceProbeResult 是测速结果：TTFBMs 为首字节延迟，Speed 为字节 / 秒；失败时 Error 为原因。
type SourceProbeResult struct {
	TTFBMs int64  `json:"ttfb_ms"`
	Bytes  int64  `json:"bytes"`
	Speed  int64  `json:"speed"`
	Error  string `json:"error,omitempty"`
}

type ActionResult struct {
	ID     int64          `json:"id"`
	OK     bool           `json:"ok"`
	Error  string         `json:"error,omitempty"`
	Result map[string]any `json:"result,omitempty"`
}

// LiveReport 是实时上报：各凭据与各出口（GateConfig 里的出口标签，两个内核相加）的累计计数，以及网卡收发累计；中心按相邻两次算速率。
// 只放在中心内存里，不写数据库；额度与用量仍以 MeterReport 为准。
type LiveReport struct {
	At           time.Time           `json:"at"`
	Users        []MeterSample       `json:"users"`
	Outbounds    []MeterSample       `json:"outbounds"`
	NetRx        *uint64             `json:"net_rx,omitempty"`
	NetTx        *uint64             `json:"net_tx,omitempty"`
	GeoWindowMS  int64               `json:"geo_window_ms,omitempty"`
	ClientGeo    []ClientGeoSample   `json:"client_geo,omitempty"`
	GeoTruncated bool                `json:"geo_truncated,omitempty"`
	GeoCoverage  []ClientGeoCoverage `json:"geo_coverage,omitempty"`
}

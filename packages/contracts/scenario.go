package contracts

import "time"

const (
	// ActionHostHealth 让 Gate 现场重读一次宿主网络体检（不等下一次采样），供调优前后复测。
	ActionHostHealth = "host.health"
	// ActionHostBench 让 Gate 做一次有界的基准体检：限量测速、回程特征、到落地 RTT 与本机出口 IP 纯净度。
	ActionHostBench = "host.bench"
	// ActionHostOptimize 让 Gate 一次应用 HostOptimizeTask 里的白名单项：逐项备份原值、应用、复测，任一项失败就按备份回退已改的项。
	// 回退写的是备份的原值，不受白名单约束，所以只能在 Gate 侧完成，不能由中心逐项调 host.repair 拼出来。
	ActionHostOptimize = "host.optimize"
)

// 基准体检的硬上限，中心与 Gate 共用：测速最多下载这么多字节，整次体检不超过这个时长。
const (
	HostBenchMaxBytes   = 15 << 20
	HostBenchMaxSeconds = 15
	HostBenchMaxTargets = 16
)

// ProcUsage 是一个非代理进程的资源占用。CPUPct 是占整机算力的百分比。
type ProcUsage struct {
	Name   string  `json:"name"`
	CPUPct float64 `json:"cpu_pct"`
	MemMB  float64 `json:"mem_mb"`
}

// HostNetworkProfile 是一键代理网络调优按顺序应用的白名单项。
// tc.qdisc 对物理主网卡即时生效；net.tcpmss 只在主网卡 MTU < 1500 时由中心追加。
var HostNetworkProfile = []HostRepairTask{
	{Key: "net.ipv4.tcp_congestion_control", Value: "bbr"},
	{Key: "net.core.default_qdisc", Value: "fq"},
	{Key: "tc.qdisc", Value: "fq"},
	{Key: "net.core.rmem_max", Value: "16777216"},
	{Key: "net.core.wmem_max", Value: "16777216"},
	{Key: "net.ipv4.tcp_rmem", Value: "4096 262144 16777216"},
	{Key: "net.ipv4.tcp_wmem", Value: "4096 262144 16777216"},
	{Key: "net.core.somaxconn", Value: "8192"},
	{Key: "net.core.netdev_max_backlog", Value: "16384"},
	{Key: "net.ipv4.tcp_slow_start_after_idle", Value: "0"},
	{Key: "net.ipv4.tcp_mtu_probing", Value: "1"},
}

// HostOptimizeTask 是 host.optimize 的参数，Items 只能取自 HostNetworkProfile 与 HostTCPMSSRepair。
type HostOptimizeTask struct {
	Items []HostRepairTask `json:"items"`
}

// HostTCPMSSRepair 在主网卡 MTU < 1500 时追加：幂等配置 MSS 钳制。
var HostTCPMSSRepair = HostRepairTask{Key: "net.tcpmss", Value: "clamp"}

// HostOptimizeStep 记录一项调优：Before / After 是应用前后从系统实际读到的值，Live 表示不用重启已生效。
type HostOptimizeStep struct {
	Key    string `json:"key"`
	Before string `json:"before"`
	After  string `json:"after"`
	Live   bool   `json:"live"`
}

// HostOptimizeError 记录没能应用或复测不符的项，Stage 取 apply / verify / rollback。
type HostOptimizeError struct {
	Key   string `json:"key"`
	Stage string `json:"stage"`
	Error string `json:"error"`
}

// HostOptimizeResult 是一键调优的结果。OK 只有全部项应用且复测一致时才为 true。
type HostOptimizeResult struct {
	OK         bool                `json:"ok"`
	Applied    []HostOptimizeStep  `json:"applied"`
	RolledBack []string            `json:"rolled_back,omitempty"`
	Errors     []HostOptimizeError `json:"errors,omitempty"`
	Health     *HealthCheck        `json:"health"`
}

// HostBenchTarget 是一个到落地的 RTT 测量目标；Addr 为 host:port，Gate 只做 TCP 建连计时。
type HostBenchTarget struct {
	ExitID int    `json:"exit_id"`
	Label  string `json:"label"`
	Addr   string `json:"addr"`
}

// HostBenchTask 是 host.bench 的参数。
type HostBenchTask struct {
	MaxBytes int64             `json:"max_bytes"`
	Seconds  int               `json:"seconds"`
	Targets  []HostBenchTarget `json:"targets,omitempty"`
}

// ReturnRoutes 是三网回程特征，取值如 "CN2 GIA" / "CN2 GT" / "9929" / "CMI" / "4837" / "163"；测不到就省略。
type ReturnRoutes struct {
	CT string `json:"ct,omitempty"`
	CU string `json:"cu,omitempty"`
	CM string `json:"cm,omitempty"`
}

type ExitRTT struct {
	ExitID int      `json:"exit_id"`
	Label  string   `json:"label"`
	RTTMS  *float64 `json:"rtt_ms"`
}

// IPPurity 的 Risk 取 low / medium / high / unknown，Type 取 residential / isp / hosting / unknown。
type IPPurity struct {
	Risk     string `json:"risk"`
	Type     string `json:"type"`
	GoogleOK *bool  `json:"google_ok"`
}

// GateBenchmark 是一次基准体检的结果，缓存在 Resource（kind = gate-benchmark，key = Gate 编号）。
type GateBenchmark struct {
	OK           bool         `json:"ok"`
	GateID       int          `json:"gate_id"`
	MeasuredAt   time.Time    `json:"measured_at"`
	DownloadMbps *float64     `json:"download_mbps"`
	ReturnRoutes ReturnRoutes `json:"return_routes"`
	ExitRTTs     []ExitRTT    `json:"exit_rtts"`
	IPPurity     *IPPurity    `json:"ip_purity,omitempty"`
	Errors       []string     `json:"errors,omitempty"`
}

// ExitPurity 是一个落地出口的纯净度与连通性，缓存在 Resource（kind = exit-purity，key = 出口编号）。
type ExitPurity struct {
	OK         bool      `json:"ok"`
	ExitID     int       `json:"exit_id"`
	MeasuredAt time.Time `json:"measured_at"`
	Risk       string    `json:"risk"`
	Type       string    `json:"type"`
	UDPOK      *bool     `json:"udp_ok"`
	GoogleOK   *bool     `json:"google_ok"`
	OpenAIOK   *bool     `json:"openai_ok"`
	ClaudeOK   *bool     `json:"claude_ok"`
	Errors     []string  `json:"errors,omitempty"`
	// *Status 是三家 AI 固定端点的实测分类（AIProbe* 枚举），*OK 由 AIProbeOK 从它映射。
	GoogleStatus string `json:"google_status,omitempty"`
	OpenAIStatus string `json:"openai_status,omitempty"`
	ClaudeStatus string `json:"claude_status,omitempty"`
}

const (
	ResourceKindGateBenchmark = "gate-benchmark"
	ResourceKindExitPurity    = "exit-purity"
)

// PeakCompare 的时间窗按 Asia/Shanghai 计：白天 09:00–18:00，晚高峰 19:00–24:00。
type PeakCompare struct {
	RangeDays     int        `json:"range_days"`
	DaytimeWindow string     `json:"daytime_window"`
	PeakWindow    string     `json:"peak_window"`
	Nodes         []PeakNode `json:"nodes"`
}

// PeakNode 的速率与跌幅缺样本时为 null，不能写 0。DropPct = (白天 P90 − 晚高峰 P90) / 白天 P90 × 100。
type PeakNode struct {
	NodeID        int      `json:"node_id"`
	Name          string   `json:"name"`
	ExitID        *int     `json:"exit_id"`
	DaytimeP90BPS *float64 `json:"daytime_p90_bps"`
	PeakP90BPS    *float64 `json:"peak_p90_bps"`
	DaytimeMaxBPS *float64 `json:"daytime_max_bps"`
	PeakMaxBPS    *float64 `json:"peak_max_bps"`
	DropPct       *float64 `json:"drop_pct"`
	SamplesDay    int      `json:"samples_day"`
	SamplesPeak   int      `json:"samples_peak"`
}

// 用户的代理清单模式：管理员本人是全局所有者；普通用户默认跟随全局，切 custom 后脱离全局同步。
const (
	ProxyModeGlobalOwner = "global_owner"
	ProxyModeInherit     = "inherit"
	ProxyModeCustom      = "custom"
)

type ProxyModeRequest struct {
	Mode string `json:"mode"`
}

// 资产角色标签。
const (
	AssetRoleAIFixedExit    = "ai_fixed_exit"
	AssetRolePrimaryEntry   = "primary_entry"
	AssetRoleHighBandwidth  = "high_bandwidth"
	AssetRoleCenterOnly     = "center_only"
	AssetRoleQuotaProtected = "quota_protected"
	AssetRoleIdleCleanup    = "idle_cleanup"
)

type ScenarioChecklistItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"` // ready | missing | warn
	Requirement string `json:"requirement"`
	Detail      string `json:"detail"`
}

type ScenarioAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // optimize_network | benchmark | open_detail
}

type ScenarioAsset struct {
	Kind     string           `json:"kind"` // gate | exit
	ID       int              `json:"id"`
	Name     string           `json:"name"`
	Role     string           `json:"role"`
	Badges   []string         `json:"badges"`
	Summary  string           `json:"summary"`
	Actions  []ScenarioAction `json:"actions"`
	Reasons  []string         `json:"reasons,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
}

type ScenarioAdvice struct {
	ID          string `json:"id"`
	Severity    string `json:"severity"`    // critical | warn | info
	TargetKind  string `json:"target_kind"` // gate | exit | node | group
	TargetID    int    `json:"target_id"`
	Title       string `json:"title"`
	Reason      string `json:"reason"`
	ActionLabel string `json:"action_label"`
	ActionKind  string `json:"action_kind"` // optimize_network | apply_scenario | open_detail
}

type ScenarioPlan struct {
	AIExitID                   *int     `json:"ai_exit_id"`
	AIExitName                 string   `json:"ai_exit_name"`
	AIEntryGateIDs             []int    `json:"ai_entry_gate_ids"`
	DailyGateIDs               []int    `json:"daily_gate_ids"`
	ExcludedGateIDs            []int    `json:"excluded_gate_ids"`
	DirectDomains              []string `json:"direct_domains"`
	IncludeCloudflareChallenge bool     `json:"include_cloudflare_challenge"`
	SummaryLines               []string `json:"summary_lines"`
	ChangesPreview             []string `json:"changes_preview"`
}

type ScenarioAdvisor struct {
	Scope           string                  `json:"scope"` // global | user
	UserID          int                     `json:"user_id"`
	UserName        string                  `json:"user_name"`
	OverrideMode    string                  `json:"override_mode"`
	FollowersCount  int                     `json:"followers_count"`
	Checklist       []ScenarioChecklistItem `json:"checklist"`
	Assets          []ScenarioAsset         `json:"assets"`
	Advice          []ScenarioAdvice        `json:"advice"`
	RecommendedPlan ScenarioPlan            `json:"recommended_plan"`
}

type ScenarioApplyRequest struct {
	AIExitID                   *int     `json:"ai_exit_id"`
	AIEntryGateIDs             []int    `json:"ai_entry_gate_ids"`
	DailyGateIDs               []int    `json:"daily_gate_ids"`
	DirectDomains              []string `json:"direct_domains"`
	DirectBypass               *bool    `json:"direct_bypass,omitempty"`
	IncludeCloudflareChallenge *bool    `json:"include_cloudflare_challenge,omitempty"` // nil 视为 true
}

type ScenarioApplyResult struct {
	OK             bool     `json:"ok"`
	AppliedChanges []string `json:"applied_changes"`
}

// 一键场景编排标准分组名；LegacyScenarioAIGroupName 仅用于定向迁移识别旧组。
const (
	ScenarioAIGroupName       = "AI 专线"
	LegacyScenarioAIGroupName = "AI 极速"
)

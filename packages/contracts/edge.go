package contracts

import (
	"errors"
	"math"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/text/width"

	"github.com/shusfun/weir/internal/publicnet"
)

// EdgeCandidateState 表示 CF 优选候选地址在候选池中的生命周期状态。
type EdgeCandidateState string

const (
	EdgeCandidateProposed    EdgeCandidateState = "proposed"
	EdgeCandidateShadow      EdgeCandidateState = "shadow"
	EdgeCandidateActive      EdgeCandidateState = "active"
	EdgeCandidateQuarantined EdgeCandidateState = "quarantined"
	EdgeCandidateRetired     EdgeCandidateState = "retired"
)

// ValidEdgeCandidateState 判断状态值是否属于已定义的候选状态集合。
func ValidEdgeCandidateState(s EdgeCandidateState) bool {
	switch s {
	case EdgeCandidateProposed,
		EdgeCandidateShadow,
		EdgeCandidateActive,
		EdgeCandidateQuarantined,
		EdgeCandidateRetired:
		return true
	default:
		return false
	}
}

var allowedEdgeCandidateTransitions = map[EdgeCandidateState]map[EdgeCandidateState]bool{
	EdgeCandidateProposed: {
		EdgeCandidateShadow:  true,
		EdgeCandidateActive:  true,
		EdgeCandidateRetired: true,
	},
	EdgeCandidateShadow: {
		EdgeCandidateActive:      true,
		EdgeCandidateQuarantined: true,
		EdgeCandidateRetired:     true,
	},
	EdgeCandidateActive: {
		EdgeCandidateShadow:      true,
		EdgeCandidateQuarantined: true,
		EdgeCandidateRetired:     true,
	},
	EdgeCandidateQuarantined: {
		EdgeCandidateShadow:  true,
		EdgeCandidateActive:  true,
		EdgeCandidateRetired: true,
	},
	EdgeCandidateRetired: {
		EdgeCandidateShadow: true,
	},
}

// CanTransitionEdgeCandidate 校验候选地址状态迁移是否合法（禁止同态迁移、退回 proposed 或从 retired 直接激活/隔离）。
func CanTransitionEdgeCandidate(from, to EdgeCandidateState) bool {
	if !ValidEdgeCandidateState(from) || !ValidEdgeCandidateState(to) || from == to {
		return false
	}
	nexts, ok := allowedEdgeCandidateTransitions[from]
	return ok && nexts[to]
}

// EdgeCandidateDTO 描述对控制台与内部接口暴露的候选条目视图。
type EdgeCandidateDTO struct {
	ID              int                `json:"id"`
	PoolID          int                `json:"pool_id"`
	Code            string             `json:"code"`
	Addr            string             `json:"addr"`
	Port            int                `json:"port"`
	Label           string             `json:"label"`
	State           EdgeCandidateState `json:"state"`
	Source          string             `json:"source"`
	FeedID          *int               `json:"feed_id,omitempty"`
	ColoHint        string             `json:"colo_hint,omitempty"`
	Priority        int                `json:"priority"`
	QuarantineCount int                `json:"quarantine_count"`
	RecommendRetire bool               `json:"recommend_retire"`
	LastStateAt     *time.Time         `json:"last_state_at,omitempty"`
	LastSeenAt      *time.Time         `json:"last_seen_at,omitempty"`
	StateReason     string             `json:"state_reason,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
}

// EdgeFeedFormat 定义优选源解析格式。
type EdgeFeedFormat string

const (
	EdgeFeedFormatAuto    EdgeFeedFormat = "auto"
	EdgeFeedFormatText    EdgeFeedFormat = "text"
	EdgeFeedFormatCFSTCSV EdgeFeedFormat = "cfst_csv"
	EdgeFeedFormatJSON    EdgeFeedFormat = "json"
)

// ValidEdgeFeedFormat 判断优选源格式是否属于已定义的枚举值。
func ValidEdgeFeedFormat(f EdgeFeedFormat) bool {
	switch f {
	case EdgeFeedFormatAuto, EdgeFeedFormatText, EdgeFeedFormatCFSTCSV, EdgeFeedFormatJSON:
		return true
	default:
		return false
	}
}

// EdgeFeedDTO 描述优选源配置及最近一次同步状态（未同步时 last_status 为 unknown、last_count 为 nil）。
type EdgeFeedDTO struct {
	ID              int            `json:"id"`
	PoolID          int            `json:"pool_id"`
	Name            string         `json:"name"`
	URL             string         `json:"url"`
	Format          EdgeFeedFormat `json:"format"`
	Enabled         bool           `json:"enabled"`
	IntervalMinutes int            `json:"interval_minutes"`
	MaxCandidates   int            `json:"max_candidates"`
	DefaultPort     int            `json:"default_port"`
	TargetState     string         `json:"target_state"`
	FetchGateID     *int           `json:"fetch_gate_id,omitempty"`
	AutoRetireStale bool           `json:"auto_retire_stale"`
	PruneAfterHours int            `json:"prune_after_hours"`
	LastSyncAt      *time.Time     `json:"last_sync_at,omitempty"`
	LastStatus      string         `json:"last_status"`
	LastError       string         `json:"last_error,omitempty"`
	LastCount       *int           `json:"last_count,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// ValidEdgeCandidatePort 校验优选候选端口范围（0 表示跟随节点原端口，1..65535 表示显式指定端口）。
func ValidEdgeCandidatePort(port int) bool {
	return port >= 0 && port <= 65535
}

func parseExplicitPort(raw string) (int, bool) {
	if raw == "" || len(raw) > 5 {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return 0, false
	}
	return p, true
}

// ParseEdgeAddrPort 解析并规范化优选候选地址与可选端口（ip、ip:port、ipv6、[ipv6]:port、domain、domain:port）。
// 仅省略端口时返回 port=0；显式写出端口时要求 1..65535。
func ParseEdgeAddrPort(raw string) (addr string, port int, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" || strings.Contains(v, "://") || strings.ContainsAny(v, "/?#\\@ \t\r\n") {
		return "", 0, false
	}
	if strings.HasPrefix(v, "[") {
		idx := strings.IndexByte(v, ']')
		if idx <= 1 {
			return "", 0, false
		}
		host := v[1:idx]
		if net.ParseIP(host) == nil {
			return "", 0, false
		}
		addr = NormalizeEdgeAddr(host)
		if addr == "" {
			return "", 0, false
		}
		rest := v[idx+1:]
		if rest == "" {
			return addr, 0, true
		}
		if !strings.HasPrefix(rest, ":") {
			return "", 0, false
		}
		p, pok := parseExplicitPort(rest[1:])
		if !pok {
			return "", 0, false
		}
		return addr, p, true
	}
	if strings.Count(v, ":") == 1 {
		host, portStr, _ := strings.Cut(v, ":")
		p, pok := parseExplicitPort(portStr)
		if !pok {
			return "", 0, false
		}
		addr = NormalizeEdgeAddr(host)
		if addr == "" {
			return "", 0, false
		}
		return addr, p, true
	}
	addr = NormalizeEdgeAddr(v)
	if addr == "" {
		return "", 0, false
	}
	return addr, 0, true
}

const (
	// MaxEdgeMinGoodputBps 限制优选池策略允许配置的最低有效吞吐阈值上限（100 MiB/s）。
	MaxEdgeMinGoodputBps int64 = 104857600
	// GoodputScoreRefBytesPerSec 为综合评分计算中 1.0 吞吐分对应的基准速度（125 KB/s = 1 Mbps）。
	GoodputScoreRefBytesPerSec = 125000.0
	// DefaultStalledTransferBytesPerSec 定义传输停滞判定的默认最低速率（8 KiB/s）。
	DefaultStalledTransferBytesPerSec int64 = 8192

	EdgeProbeVantageLocalScout   = "local_scout"
	EdgeProbeVantageOverseasGate = "overseas_gate"
	EdgeProbeVantageCenter       = "center"
)

// ValidEdgeProbeVantage 判断主动探测执行视角是否属于已定义的枚举值。
func ValidEdgeProbeVantage(v string) bool {
	switch v {
	case EdgeProbeVantageLocalScout, EdgeProbeVantageOverseasGate, EdgeProbeVantageCenter:
		return true
	default:
		return false
	}
}

func edgeDNSLabel(v string) bool {
	if v == "" || len(v) > 63 || v[0] == '-' || v[len(v)-1] == '-' {
		return false
	}
	for _, ch := range v {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
			return false
		}
	}
	return true
}

func normalizeEdgeHost(raw string) string {
	h := strings.ReplaceAll(width.Fold.String(strings.TrimSpace(raw)), "。", ".")
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	if i := strings.LastIndexByte(h, '@'); i >= 0 {
		h = h[i+1:]
	}
	switch {
	case strings.HasPrefix(h, "["):
		end := strings.IndexByte(h, ']')
		if end < 0 {
			return ""
		}
		h = h[1:end]
	case strings.Count(h, ":") == 1:
		h = h[:strings.IndexByte(h, ':')]
	}
	h = strings.TrimSuffix(h, ".")
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}
	if strings.ContainsAny(h, ":%") {
		return ""
	}
	ascii, err := idna.Lookup.ToASCII(h)
	if err != nil || !strings.Contains(ascii, ".") || len(ascii) > 253 {
		return ""
	}
	return ascii
}

// NormalizeEdgeAddr 规范化优选入口候选地址：接受公网 IP（含方括号包裹的 IPv6）或合法域名（含中文域名 punycode），拒绝私网、带路径/端口或非法域名。
func NormalizeEdgeAddr(raw string) string {
	v := strings.TrimSpace(raw)
	if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	}
	if ip := net.ParseIP(v); ip != nil {
		if addr, ok := netip.AddrFromSlice(ip); ok && publicnet.Public(addr) {
			return ip.String()
		}
		return ""
	}
	if strings.ContainsAny(v, "/:@?#[]") {
		return ""
	}
	v = normalizeEdgeHost(v)
	if net.ParseIP(v) != nil || v == "" {
		return ""
	}
	for _, label := range strings.Split(v, ".") {
		if !edgeDNSLabel(label) {
			return ""
		}
	}
	return v
}

// EdgePoolPolicy 定义优选入口池的选路配额与非 AI 自动生命周期开关。
type EdgePoolPolicy struct {
	TopK            int   `json:"top_k"`
	ExploreRatioPct int   `json:"explore_ratio_pct"`
	MinUsers        int   `json:"min_users"`
	MinGoodputBps   int64 `json:"min_goodput_bps"`
	AutoAdoptProbed bool  `json:"auto_adopt_probed"`
	AutoPromote     bool  `json:"auto_promote"`
	AutoQuarantine  bool  `json:"auto_quarantine"`
}

// DefaultEdgePoolPolicy 返回新建优选池的默认策略（Top-3、10% 探索、最少 3 位独立用户、关闭最低吞吐门槛、开启自动升降级）。
func DefaultEdgePoolPolicy() EdgePoolPolicy {
	return EdgePoolPolicy{
		TopK:            3,
		ExploreRatioPct: 10,
		MinUsers:        3,
		MinGoodputBps:   0,
		AutoPromote:     true,
		AutoQuarantine:  true,
	}
}

// Validate 校验优选池策略参数是否在允许范围内。
func (p EdgePoolPolicy) Validate() error {
	if p.TopK < 1 || p.TopK > 20 {
		return errors.New("edge_invalid_top_k")
	}
	if p.ExploreRatioPct < 0 || p.ExploreRatioPct > 50 {
		return errors.New("edge_invalid_explore_ratio")
	}
	if p.MinUsers < 1 || p.MinUsers > 100 {
		return errors.New("edge_invalid_min_users")
	}
	if p.MinGoodputBps < 0 || p.MinGoodputBps > MaxEdgeMinGoodputBps {
		return errors.New("edge_invalid_min_goodput_bps")
	}
	return nil
}

// EdgeScoreThresholds 是非 AI 边缘评分与自动晋升/隔离规则引擎的唯一阈值真源。
type EdgeScoreThresholds struct {
	MinDistinctUsers        int     `json:"min_distinct_users"`
	BetaPriorWeight         float64 `json:"beta_prior_weight"`
	PromoteMinReachability  float64 `json:"promote_min_reachability"`
	PromoteMaxErrRate       float64 `json:"promote_max_err_rate"`
	PromoteMinActiveHours   int     `json:"promote_min_active_hours"`
	QuarantineReachability  float64 `json:"quarantine_reachability"`
	QuarantineMaxErrRate    float64 `json:"quarantine_max_err_rate"`
	QuarantineMinObsSamples int     `json:"quarantine_min_obs_samples"`
	RetireQuarantineCount   int     `json:"retire_quarantine_count"`
	RollupRetentionDays     int     `json:"rollup_retention_days"`
}

// DefaultEdgeScoreThresholds 返回默认边缘评分与自动状态迁移阈值。
func DefaultEdgeScoreThresholds() EdgeScoreThresholds {
	return EdgeScoreThresholds{
		MinDistinctUsers:        3,
		BetaPriorWeight:         4.0,
		PromoteMinReachability:  0.85,
		PromoteMaxErrRate:       0.05,
		PromoteMinActiveHours:   3,
		QuarantineReachability:  0.50,
		QuarantineMaxErrRate:    0.30,
		QuarantineMinObsSamples: 3,
		RetireQuarantineCount:   3,
		RollupRetentionDays:     14,
	}
}

// HasSpareActiveForNodes 检查若隔离当前 active 候选，所有已启用关联节点是否仍至少有可用路径
// （满足 poolActiveCount > 1 或节点 edge_mode == "edge+direct"）。对空/未知模式采取 fail-closed。
func HasSpareActiveForNodes(poolActiveCount int, attachedNodeEdgeModes []string) bool {
	if poolActiveCount < 0 {
		return false
	}
	for _, mode := range attachedNodeEdgeModes {
		switch mode {
		case "edge+direct":
			continue
		case "edge":
			if poolActiveCount <= 1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// ShouldRecommendRetire 判断候选因累计隔离次数过多是否应推荐管理员退役（>=3）。
func ShouldRecommendRetire(quarantineCount int) bool {
	return quarantineCount >= DefaultEdgeScoreThresholds().RetireQuarantineCount
}

// AutoCandidateTransitionInput 为非 AI 自动升降级评估提供完整输入。
type AutoCandidateTransitionInput struct {
	State                 EdgeCandidateState
	Policy                EdgePoolPolicy
	Thresholds            EdgeScoreThresholds
	DistinctUsers         int
	ActiveClientHours     int
	ObsSamples            int64
	TrafficConns          int64
	Reachability          *float64
	GoodputP50Bps         *float64
	LowGoodputRatio       *float64
	ErrRate               *float64
	ConsecutiveBadWindows int
	PoolActiveCount       int
	AttachedNodeEdgeModes []string
}

// AutoCandidateTransitionDecision 表示非 AI 自动升降级决策结果。
type AutoCandidateTransitionDecision struct {
	ShouldTransition bool
	ToState          EdgeCandidateState
	Reason           string
}

func validUnitMetric(p *float64) (float64, bool) {
	if p == nil {
		return 0, false
	}
	v := *p
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return 0, false
	}
	return v, true
}

// EvalAutoCandidateTransition 评估候选是否触发自动晋升或自动隔离；缺失/NaN/Inf 指标或无兜底入口时一律不触发。
func EvalAutoCandidateTransition(in AutoCandidateTransitionInput) AutoCandidateTransitionDecision {
	th := in.Thresholds
	if th == (EdgeScoreThresholds{}) {
		th = DefaultEdgeScoreThresholds()
	}
	if in.ActiveClientHours <= 0 {
		return AutoCandidateTransitionDecision{}
	}
	reach, reachOK := validUnitMetric(in.Reachability)
	if !reachOK {
		return AutoCandidateTransitionDecision{}
	}
	if in.ErrRate != nil {
		if _, errOK := validUnitMetric(in.ErrRate); !errOK {
			return AutoCandidateTransitionDecision{}
		}
	}
	minUsers := max(1, in.Policy.MinUsers)
	if in.DistinctUsers < minUsers {
		return AutoCandidateTransitionDecision{}
	}
	switch in.State {
	case EdgeCandidateShadow:
		if !in.Policy.AutoPromote {
			return AutoCandidateTransitionDecision{}
		}
		errRate, errOK := validUnitMetric(in.ErrRate)
		if !errOK {
			return AutoCandidateTransitionDecision{}
		}
		if in.ActiveClientHours >= th.PromoteMinActiveHours &&
			reach >= th.PromoteMinReachability &&
			errRate <= th.PromoteMaxErrRate {
			return AutoCandidateTransitionDecision{
				ShouldTransition: true,
				ToState:          EdgeCandidateActive,
				Reason:           "auto_promote_healthy",
			}
		}
	case EdgeCandidateActive:
		if !in.Policy.AutoQuarantine {
			return AutoCandidateTransitionDecision{}
		}
		quarantineReason := ""
		if in.ActiveClientHours >= th.QuarantineMinObsSamples && reach < th.QuarantineReachability {
			quarantineReason = "auto_quarantine_low_reachability"
		} else if errRate, errOK := validUnitMetric(in.ErrRate); errOK &&
			in.ObsSamples >= int64(th.QuarantineMinObsSamples) &&
			errRate > th.QuarantineMaxErrRate {
			quarantineReason = "auto_quarantine_high_err_rate"
		} else if in.Policy.MinGoodputBps > 0 &&
			in.TrafficConns >= int64(th.QuarantineMinObsSamples) &&
			in.ConsecutiveBadWindows >= 2 {
			gpBad := in.GoodputP50Bps != nil &&
				!math.IsNaN(*in.GoodputP50Bps) &&
				!math.IsInf(*in.GoodputP50Bps, 0) &&
				*in.GoodputP50Bps >= 0 &&
				*in.GoodputP50Bps < float64(in.Policy.MinGoodputBps)
			ratio, ratioOK := validUnitMetric(in.LowGoodputRatio)
			ratioBad := ratioOK && ratio >= 0.6
			if gpBad || ratioBad {
				quarantineReason = "auto_quarantine_low_goodput"
			}
		}
		if quarantineReason == "" {
			return AutoCandidateTransitionDecision{}
		}
		if !HasSpareActiveForNodes(in.PoolActiveCount, in.AttachedNodeEdgeModes) {
			return AutoCandidateTransitionDecision{
				ShouldTransition: false,
				Reason:           "no_spare_active",
			}
		}
		return AutoCandidateTransitionDecision{
			ShouldTransition: true,
			ToState:          EdgeCandidateQuarantined,
			Reason:           quarantineReason,
		}
	}
	return AutoCandidateTransitionDecision{}
}

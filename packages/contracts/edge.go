package contracts

import (
	"errors"
	"math"
	"time"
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
	Label           string             `json:"label"`
	State           EdgeCandidateState `json:"state"`
	Source          string             `json:"source"`
	ColoHint        string             `json:"colo_hint,omitempty"`
	Priority        int                `json:"priority"`
	QuarantineCount int                `json:"quarantine_count"`
	RecommendRetire bool               `json:"recommend_retire"`
	LastStateAt     *time.Time         `json:"last_state_at,omitempty"`
	StateReason     string             `json:"state_reason,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
}

// EdgePoolPolicy 定义优选入口池的选路配额与非 AI 自动生命周期开关。
type EdgePoolPolicy struct {
	TopK            int  `json:"top_k"`
	ExploreRatioPct int  `json:"explore_ratio_pct"`
	ShadowMinUsers  int  `json:"shadow_min_users"`
	AutoPromote     bool `json:"auto_promote"`
	AutoQuarantine  bool `json:"auto_quarantine"`
}

// DefaultEdgePoolPolicy 返回新建优选池的默认策略（Top-3、10% 探索、最少 3 位独立用户、开启自动升降级）。
func DefaultEdgePoolPolicy() EdgePoolPolicy {
	return EdgePoolPolicy{
		TopK:            3,
		ExploreRatioPct: 10,
		ShadowMinUsers:  3,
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
	if p.ShadowMinUsers < 1 || p.ShadowMinUsers > 100 {
		return errors.New("edge_invalid_shadow_min_users")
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
	Reachability          *float64
	ErrRate               *float64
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
	minUsers := max(in.Policy.ShadowMinUsers, th.MinDistinctUsers)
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
		if !HasSpareActiveForNodes(in.PoolActiveCount, in.AttachedNodeEdgeModes) {
			return AutoCandidateTransitionDecision{}
		}
		if in.ActiveClientHours >= th.QuarantineMinObsSamples && reach < th.QuarantineReachability {
			return AutoCandidateTransitionDecision{
				ShouldTransition: true,
				ToState:          EdgeCandidateQuarantined,
				Reason:           "auto_quarantine_low_reachability",
			}
		}
		if errRate, errOK := validUnitMetric(in.ErrRate); errOK &&
			in.ObsSamples >= int64(th.QuarantineMinObsSamples) &&
			errRate > th.QuarantineMaxErrRate {
			return AutoCandidateTransitionDecision{
				ShouldTransition: true,
				ToState:          EdgeCandidateQuarantined,
				Reason:           "auto_quarantine_high_err_rate",
			}
		}
	}
	return AutoCandidateTransitionDecision{}
}

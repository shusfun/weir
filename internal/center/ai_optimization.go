package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	aiOptimizationKey                = "ai-optimization"
	aiOptimizationNotifyTopic        = "settings:ai-optimization"
	aiOptimizationScheduleLockKey    = "ai-optimization-schedule"
	aiOptimizationTickKVKey          = "ai-optimization:tick"
	aiOptimizationLastRunKVKey       = "ai-optimization:last-run"
	aiOptimizationNodeCooldownPrefix = "ai-optimization:cooldown:node:"
)

// aiOptimizationSettings 保存在设置键 ai-optimization 下，与 aiProfile[edge.bucket] 职责分离；
// 策略层仅保留周期、冷却、单日自动分析上限与自动起草开关，不再主动探活候选 IP。
type aiOptimizationSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
	CooldownMinutes int  `json:"cooldown_minutes"`
	MaxDailyRuns    int  `json:"max_daily_runs"`
	AutoDraft       bool `json:"auto_draft"`
}

// aiOptimizationReadiness 返回持续策略优化的前置条件与当前 k-匿名活跃/劣化桶概览。
type aiOptimizationReadiness struct {
	Ready                  bool `json:"ready"`
	DSHEnabled             bool `json:"dsh_enabled"`
	AutoAnalyze            bool `json:"auto_analyze"`
	EdgeObservationEnabled bool `json:"edge_observation_enabled"`
	CostLimitConfigured    bool `json:"cost_limit_configured"`
	JudgeEnabled           bool `json:"judge_enabled"`
	ActiveBucketsCount     int  `json:"active_buckets_count"`
	DegradedBucketsCount   int  `json:"degraded_buckets_count"`
}

func defaultAIOptimizationSettings() aiOptimizationSettings {
	return aiOptimizationSettings{
		Enabled:         false,
		IntervalMinutes: 60,
		CooldownMinutes: 120,
		MaxDailyRuns:    4,
		AutoDraft:       true,
	}
}

func validateAIOptimizationSettings(opt aiOptimizationSettings) error {
	if opt.IntervalMinutes < 10 || opt.IntervalMinutes > 1440 {
		return errors.New("invalid interval_minutes")
	}
	if opt.CooldownMinutes < 10 || opt.CooldownMinutes > 10080 {
		return errors.New("invalid cooldown_minutes")
	}
	if opt.MaxDailyRuns < 0 || opt.MaxDailyRuns > 100 {
		return errors.New("invalid max_daily_runs")
	}
	return nil
}

func readAIOptimizationSettings(ctx context.Context, client *ent.SettingClient) (aiOptimizationSettings, error) {
	opt := defaultAIOptimizationSettings()
	row, err := client.Query().Where(setting.KeyEQ(aiOptimizationKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return opt, nil
	}
	if err != nil {
		return opt, err
	}
	if err := decodeStrict(row.Value, &opt); err != nil {
		return opt, err
	}
	if err := validateAIOptimizationSettings(opt); err != nil {
		return opt, err
	}
	return opt, nil
}

func (s *Server) aiOptimizationSettings(ctx context.Context) (aiOptimizationSettings, error) {
	return readAIOptimizationSettings(ctx, s.Store.Ent.Setting)
}

func (s *Server) closeAIOptimizationCache() {
	if s == nil {
		return
	}
	c := &s.aiOptCache
	c.Lock()
	unsub := c.unsub
	c.unsub = nil
	c.ch = nil
	c.store = nil
	c.loaded = false
	c.gen++
	c.Unlock()
	if unsub != nil {
		unsub()
	}
}

func (s *Server) invalidateAIOptimizationSettings(ctx context.Context) {
	if s == nil {
		return
	}
	c := &s.aiOptCache
	c.Lock()
	c.loaded = false
	c.gen++
	c.Unlock()
	if st, ready := s.storeSnapshot(); ready && st.Notifications != nil {
		_ = st.Notifications.Publish(ctx, aiOptimizationNotifyTopic)
	}
}

func (s *Server) drainAIOptimizationInvalidationsLocked() {
	if s.aiOptCache.ch == nil {
		return
	}
	for {
		select {
		case <-s.aiOptCache.ch:
			s.aiOptCache.loaded = false
			s.aiOptCache.gen++
		default:
			return
		}
	}
}

func (s *Server) aiOptimizationSettingsCached(ctx context.Context) (aiOptimizationSettings, error) {
	st, ready := s.storeSnapshot()
	if !ready {
		return defaultAIOptimizationSettings(), errors.New("中心尚未初始化")
	}
	c := &s.aiOptCache
	c.Lock()
	var oldUnsub func()
	if c.store != st {
		oldUnsub = c.unsub
		c.store = st
		c.loaded = false
		c.ch = nil
		c.unsub = nil
		c.gen++
	}
	if c.ch == nil && st.Notifications != nil {
		c.ch, c.unsub = st.Notifications.Subscribe(aiOptimizationNotifyTopic)
	}
	s.drainAIOptimizationInvalidationsLocked()
	if c.loaded {
		opt := c.value
		c.Unlock()
		if oldUnsub != nil {
			oldUnsub()
		}
		return opt, nil
	}
	gen := c.gen
	c.Unlock()
	if oldUnsub != nil {
		oldUnsub()
	}

	opt, err := readAIOptimizationSettings(ctx, st.Ent.Setting)
	if err != nil {
		return opt, err
	}
	c.Lock()
	if c.store == st {
		s.drainAIOptimizationInvalidationsLocked()
		if c.gen == gen {
			c.value = opt
			c.loaded = true
		}
	}
	c.Unlock()
	return opt, nil
}

func (s *Server) saveAIOptimizationSettings(ctx context.Context, opt aiOptimizationSettings) error {
	if err := validateAIOptimizationSettings(opt); err != nil {
		return err
	}
	optMap, encErr := toMap(opt)
	if encErr != nil {
		return encErr
	}
	err := s.Store.Lock.Do(ctx, aiCostGateLockKey, func(ctx context.Context) error {
		return s.Store.Ent.Setting.Create().
			SetKey(aiOptimizationKey).
			SetValue(optMap).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			Exec(ctx)
	})
	if err == nil {
		s.invalidateAIOptimizationSettings(ctx)
	}
	return err
}

func (s *Server) aiOptimizationReadiness(ctx context.Context) (aiOptimizationReadiness, error) {
	var r aiOptimizationReadiness
	dshSet := s.dshSettings(ctx)
	r.DSHEnabled = dshSet.Enabled
	r.AutoAnalyze = dshSet.AutoAnalyze

	profile, err := s.aiProfile(ctx)
	if err != nil {
		return r, err
	}
	if obs, ok := profile.Effective.Observations["edge.bucket"]; ok {
		r.EdgeObservationEnabled = obs.Enabled
	}

	costPolicy, err := s.aiCostPolicy(ctx)
	if err != nil {
		return r, err
	}
	r.CostLimitConfigured = costPolicy.DailyBudgetMinor != nil || costPolicy.MonthlyBudgetMinor != nil

	judgeCfg, _ := s.judgeConfig(ctx)
	r.JudgeEnabled = judgeCfg.Enabled

	activeCount, degradedCount, _, err := s.collectDegradedEdgeBuckets(ctx)
	if err != nil {
		return r, err
	}
	r.ActiveBucketsCount = activeCount
	r.DegradedBucketsCount = degradedCount
	r.Ready = r.DSHEnabled && r.AutoAnalyze && r.EdgeObservationEnabled && r.CostLimitConfigured
	return r, nil
}

func (s *Server) aiOptimizationView(ctx context.Context, opt aiOptimizationSettings) (gin.H, error) {
	readiness, err := s.aiOptimizationReadiness(ctx)
	if err != nil {
		return nil, err
	}
	var lastRunAt *string
	if raw, ok, _ := s.Store.KV.Get(ctx, aiOptimizationLastRunKVKey); ok && strings.TrimSpace(raw) != "" {
		v := strings.TrimSpace(raw)
		lastRunAt = &v
	}
	return gin.H{
		"settings":    opt,
		"readiness":   readiness,
		"last_run_at": lastRunAt,
	}, nil
}

func (s *Server) aiOptimizationRoutes(admin *gin.RouterGroup) {
	admin.GET("/ai/optimization", s.getAIOptimization)
	admin.PUT("/ai/optimization", s.putAIOptimization)
}

func (s *Server) getAIOptimization(c *gin.Context) {
	ctx := c.Request.Context()
	opt, err := s.aiOptimizationSettings(ctx)
	if err != nil {
		failInternal(c, 503, "ai_optimization_unavailable", err)
		return
	}
	view, err := s.aiOptimizationView(ctx, opt)
	if err != nil {
		failInternal(c, 503, "ai_optimization_unavailable", err)
		return
	}
	c.JSON(200, view)
}

func (s *Server) putAIOptimization(c *gin.Context) {
	var rawRoot json.RawMessage
	if !bindAdminSettings(c, &rawRoot) {
		return
	}
	trimmed := bytes.TrimSpace(rawRoot)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		failure(c, 400, "invalid_request")
		return
	}
	var rawReq struct {
		Enabled         json.RawMessage `json:"enabled"`
		IntervalMinutes json.RawMessage `json:"interval_minutes"`
		CooldownMinutes json.RawMessage `json:"cooldown_minutes"`
		MaxDailyRuns    json.RawMessage `json:"max_daily_runs"`
		AutoDraft       json.RawMessage `json:"auto_draft"`
	}
	if contracts.DecodeStrict(trimmed, &rawReq, 32<<10) != nil {
		failure(c, 400, "invalid_request")
		return
	}
	decodeField := func(raw json.RawMessage, dst any) bool {
		if len(raw) == 0 {
			return true
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return false
		}
		return json.Unmarshal(trimmed, dst) == nil
	}
	req := defaultAIOptimizationSettings()
	if !decodeField(rawReq.Enabled, &req.Enabled) ||
		!decodeField(rawReq.IntervalMinutes, &req.IntervalMinutes) ||
		!decodeField(rawReq.CooldownMinutes, &req.CooldownMinutes) ||
		!decodeField(rawReq.MaxDailyRuns, &req.MaxDailyRuns) ||
		!decodeField(rawReq.AutoDraft, &req.AutoDraft) {
		failure(c, 422, "invalid_ai_optimization_settings")
		return
	}
	if err := validateAIOptimizationSettings(req); err != nil {
		failure(c, 422, "invalid_ai_optimization_settings")
		return
	}
	ctx := c.Request.Context()
	if err := s.Store.Lock.Do(ctx, aiCostGateLockKey, func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		reqMap, encErr := toMap(req)
		if encErr != nil {
			return encErr
		}
		if err := tx.Setting.Create().SetKey(aiOptimizationKey).SetValue(reqMap).
			OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		if err := tx.Audit.Create().
			SetActor(c.GetInt("user_id")).
			SetAction("settings.ai-optimization").
			SetTarget(aiOptimizationKey).
			SetResult("ok").
			SetDetail(map[string]any{"trace_id": c.GetString("trace_id"), "enabled": req.Enabled, "interval_minutes": req.IntervalMinutes, "cooldown_minutes": req.CooldownMinutes, "max_daily_runs": req.MaxDailyRuns, "auto_draft": req.AutoDraft}).
			Exec(ctx); err != nil {
			return err
		}
		return tx.Commit()
	}); err != nil {
		failInternal(c, 503, "save_failed", err)
		return
	}
	s.invalidateAIOptimizationSettings(ctx)
	view, err := s.aiOptimizationView(ctx, req)
	if err != nil {
		failInternal(c, 503, "ai_optimization_unavailable", err)
		return
	}
	c.JSON(200, view)
}

// edgeBucketCandidateSummary 只向模型暴露 k-匿名聚合评分与脱敏元数据，严禁包含候选 Addr/IP/用户身份与 distinct_users。
type edgeBucketCandidateSummary struct {
	CandidateCode        string   `json:"candidate_code"`
	State                string   `json:"state"`
	ColoHint             string   `json:"colo_hint,omitempty"`
	KAnonReady           bool     `json:"k_anon_ready"`
	ActiveHours          int      `json:"active_client_hours"`
	HitHours             int      `json:"hit_client_hours"`
	Reachability         *float64 `json:"reachability"`
	GoodputP50Bps        *float64 `json:"goodput_p50_bps,omitempty"`
	LowGoodputRatio      *float64 `json:"low_goodput_ratio,omitempty"`
	ErrRate              *float64 `json:"err_rate,omitempty"`
	LocalProbeOKRate     *float64 `json:"local_probe_ok_rate,omitempty"`
	LocalProbeGoodputBps *float64 `json:"local_probe_goodput_bps,omitempty"`
	OriginCheckOK        *bool    `json:"origin_check_ok,omitempty"`
	CompositeScore       *float64 `json:"composite_score,omitempty"`
	QuarantineCount      int      `json:"quarantine_count"`
	RecommendRetire      bool     `json:"recommend_retire,omitempty"`
}

type edgeBucketDegradation struct {
	NodeID           int                          `json:"node_id"`
	EdgePoolID       int                          `json:"edge_pool_id"`
	BucketID         string                       `json:"bucket_id"`
	Policy           contracts.EdgePoolPolicy     `json:"policy"`
	ActiveCandidates []edgeBucketCandidateSummary `json:"active_candidates"`
	ShadowCandidates []edgeBucketCandidateSummary `json:"shadow_candidates,omitempty"`
	RetireCandidates []edgeBucketCandidateSummary `json:"retire_candidates,omitempty"`
}

type edgeCandidateLookupEntry struct {
	EdgePoolID      int    `json:"edge_pool_id"`
	CandidateCode   string `json:"candidate_code"`
	Label           string `json:"label"`
	State           string `json:"state"`
	ColoHint        string `json:"colo_hint,omitempty"`
	Priority        int    `json:"priority"`
	QuarantineCount int    `json:"quarantine_count"`
	RecommendRetire bool   `json:"recommend_retire,omitempty"`
}

func safeCandidateLabel(label, addr, code string) string {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return code
	}
	normAddr := normalizeEdgeAddr(addr)
	if trimmed == strings.TrimSpace(addr) || (normAddr != "" && strings.EqualFold(trimmed, normAddr)) {
		return code
	}
	if net.ParseIP(strings.Trim(trimmed, "[]")) != nil {
		return code
	}
	cleaned := redact(trimmed)
	if cleaned == "" || cleaned != trimmed {
		return code
	}
	return trimmed
}

func (s *Server) edgePoolCandidateLookup(ctx context.Context, poolIDs []int) ([]edgeCandidateLookupEntry, error) {
	if s == nil || s.Store == nil || s.Store.Ent == nil || len(poolIDs) == 0 {
		return nil, nil
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDIn(poolIDs...)).
		Order(edgecandidate.ByPoolID(), edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]edgeCandidateLookupEntry, 0, len(cands))
	for _, cd := range cands {
		out = append(out, edgeCandidateLookupEntry{
			EdgePoolID:      cd.PoolID,
			CandidateCode:   cd.Code,
			Label:           safeCandidateLabel(cd.Label, cd.Addr, cd.Code),
			State:           string(cd.State),
			ColoHint:        cd.ColoHint,
			Priority:        cd.Priority,
			QuarantineCount: cd.QuarantineCount,
			RecommendRetire: contracts.ShouldRecommendRetire(cd.QuarantineCount),
		})
	}
	return out, nil
}

func edgeScoreIsDegraded(proj edgeScoreProjection, policy contracts.EdgePoolPolicy, th contracts.EdgeScoreThresholds) bool {
	if !proj.KAnonReady || proj.Reachability == nil {
		return false
	}
	if *proj.Reachability < th.QuarantineReachability {
		return true
	}
	if proj.ErrRate != nil && *proj.ErrRate > th.QuarantineMaxErrRate {
		return true
	}
	if policy.MinGoodputBps > 0 && proj.TrafficConns != nil && *proj.TrafficConns >= int64(th.QuarantineMinObsSamples) {
		if (proj.GoodputP50Bps != nil && *proj.GoodputP50Bps < float64(policy.MinGoodputBps)) ||
			(proj.LowGoodputRatio != nil && *proj.LowGoodputRatio >= 0.6) {
			return true
		}
	}
	return false
}

// collectDegradedEdgeBuckets 仅消费 EdgeScore k-匿名桶级劣化证据，零原始 IP、零 EdgeBucketUser 用户 ID，
// 也绝不主动探测或直接变更候选状态。
func (s *Server) collectDegradedEdgeBuckets(ctx context.Context) (activeBuckets, degradedBuckets int, byNode map[int][]edgeBucketDegradation, err error) {
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return 0, 0, nil, nil
	}
	nodes, err := s.Store.Ent.Node.Query().
		Where(node.EnabledEQ(true), node.RoleEQ(node.RoleClient), node.EdgePoolIDNotNil(), node.EdgeModeNEQ(""), node.EdgeModeNEQ("off")).
		Order(node.ByID()).
		All(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	if len(nodes) == 0 {
		return 0, 0, nil, nil
	}
	nodeIDs := make([]int, 0, len(nodes))
	nodeByID := make(map[int]*ent.Node, len(nodes))
	poolIDSet := make(map[int]bool)
	for _, n := range nodes {
		if n.EdgePoolID == nil || *n.EdgePoolID <= 0 {
			continue
		}
		nodeIDs = append(nodeIDs, n.ID)
		nodeByID[n.ID] = n
		poolIDSet[*n.EdgePoolID] = true
	}
	if len(nodeIDs) == 0 {
		return 0, 0, nil, nil
	}
	poolIDs := make([]int, 0, len(poolIDSet))
	for pid := range poolIDSet {
		poolIDs = append(poolIDs, pid)
	}
	pools, err := s.Store.Ent.EdgePool.Query().Where(edgepool.IDIn(poolIDs...)).All(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	poolsByID := make(map[int]*ent.EdgePool, len(pools))
	for _, p := range pools {
		poolsByID[p.ID] = p
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDIn(poolIDs...)).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	type poolCodeKey struct {
		poolID int
		code   string
	}
	candByPoolCode := make(map[poolCodeKey]*ent.EdgeCandidate, len(cands))
	for _, cd := range cands {
		candByPoolCode[poolCodeKey{poolID: cd.PoolID, code: cd.Code}] = cd
	}

	scores, err := s.Store.Ent.EdgeScore.Query().
		Where(edgescore.NodeIDIn(nodeIDs...)).
		Order(edgescore.ByNodeID(), edgescore.ByBucketID(), edgescore.ByCandidateCode()).
		All(ctx)
	if err != nil {
		return 0, 0, nil, err
	}

	th := contracts.DefaultEdgeScoreThresholds()
	type poolBucketKey struct {
		poolID   int
		bucketID string
	}
	type nodeBucketKey struct {
		nodeID   int
		bucketID string
	}
	type bucketAgg struct {
		nodeID         int
		poolID         int
		bucketID       string
		policy         contracts.EdgePoolPolicy
		activeObserved int
		activeDegraded int
		actives        []edgeBucketCandidateSummary
		shadows        []edgeBucketCandidateSummary
		retires        []edgeBucketCandidateSummary
	}

	activeKeys := make(map[poolBucketKey]bool)
	degradedKeys := make(map[poolBucketKey]bool)
	aggMap := make(map[nodeBucketKey]*bucketAgg)
	var aggOrder []nodeBucketKey

	for _, row := range scores {
		// 仅使用当前地理桶自己的原生样本（不放大继承父桶统计）。
		if row.BucketID == "" || row.SourceBucketID != row.BucketID {
			continue
		}
		n := nodeByID[row.NodeID]
		if n == nil || n.EdgePoolID == nil {
			continue
		}
		pool := poolsByID[*n.EdgePoolID]
		if pool == nil {
			continue
		}
		policy := edgePoolPolicyFromEnt(pool)
		proj := projectEdgeScore(row, true)
		if !proj.KAnonReady || row.ActiveClientHours <= 0 || proj.Reachability == nil {
			continue
		}
		cand := candByPoolCode[poolCodeKey{poolID: pool.ID, code: row.CandidateCode}]
		if cand == nil {
			continue
		}
		pb := poolBucketKey{poolID: pool.ID, bucketID: row.BucketID}
		activeKeys[pb] = true

		nb := nodeBucketKey{nodeID: n.ID, bucketID: row.BucketID}
		agg := aggMap[nb]
		if agg == nil {
			agg = &bucketAgg{
				nodeID:   n.ID,
				poolID:   pool.ID,
				bucketID: row.BucketID,
				policy:   policy,
			}
			aggMap[nb] = agg
			aggOrder = append(aggOrder, nb)
		}

		item := edgeBucketCandidateSummary{
			CandidateCode:        cand.Code,
			State:                string(cand.State),
			ColoHint:             cand.ColoHint,
			KAnonReady:           proj.KAnonReady,
			ActiveHours:          row.ActiveClientHours,
			HitHours:             row.HitClientHours,
			Reachability:         proj.Reachability,
			GoodputP50Bps:        proj.GoodputP50Bps,
			LowGoodputRatio:      proj.LowGoodputRatio,
			ErrRate:              proj.ErrRate,
			LocalProbeOKRate:     proj.LocalProbeOKRate,
			LocalProbeGoodputBps: proj.LocalProbeGoodputBps,
			OriginCheckOK:        proj.OriginCheckOK,
			CompositeScore:       proj.CompositeScore,
			QuarantineCount:      cand.QuarantineCount,
			RecommendRetire:      contracts.ShouldRecommendRetire(cand.QuarantineCount),
		}
		switch cand.State {
		case edgecandidate.StateActive:
			agg.activeObserved++
			if edgeScoreIsDegraded(proj, policy, th) {
				agg.activeDegraded++
			}
			agg.actives = append(agg.actives, item)
		case edgecandidate.StateShadow, edgecandidate.StateProposed:
			agg.shadows = append(agg.shadows, item)
		case edgecandidate.StateQuarantined:
			if item.RecommendRetire {
				agg.retires = append(agg.retires, item)
			}
		}
	}

	byNode = make(map[int][]edgeBucketDegradation)
	for _, nb := range aggOrder {
		agg := aggMap[nb]
		if agg.activeObserved == 0 || agg.activeDegraded < agg.activeObserved {
			continue
		}
		degradedKeys[poolBucketKey{poolID: agg.poolID, bucketID: agg.bucketID}] = true
		byNode[agg.nodeID] = append(byNode[agg.nodeID], edgeBucketDegradation{
			NodeID:           agg.nodeID,
			EdgePoolID:       agg.poolID,
			BucketID:         agg.bucketID,
			Policy:           agg.policy,
			ActiveCandidates: agg.actives,
			ShadowCandidates: agg.shadows,
			RetireCandidates: agg.retires,
		})
	}
	return len(activeKeys), len(degradedKeys), byNode, nil
}

func (s *Server) releaseAIOptNodeCooldown(ctx context.Context, key, token string) {
	if key == "" || token == "" {
		return
	}
	relCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.Store.Lock.Do(relCtx, key, func(ctx context.Context) error {
		cur, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil || !ok || cur != token {
			return err
		}
		return s.Store.KV.Del(ctx, key)
	})
}

// RunAIOptimization 按巡检周期在多中心互斥下读取 k-匿名 EdgeScore 桶级劣化证据，
// 在预算与冷却闸门内入队 edge.bucket 观察，供模型起草策略层 judge_remediation 草稿（强制管理员确认）。
func (s *Server) RunAIOptimization(ctx context.Context, now time.Time) error {
	opt, err := s.aiOptimizationSettingsCached(ctx)
	if err != nil || !opt.Enabled {
		return err
	}
	d := s.dshSettings(ctx)
	if !d.Enabled || !d.AutoAnalyze {
		return nil
	}
	profile, err := s.aiProfile(ctx)
	if err != nil {
		return err
	}
	if obs, ok := profile.Effective.Observations["edge.bucket"]; !ok || !obs.Enabled {
		return nil
	}
	var acquired bool
	if err := s.Store.Lock.Do(ctx, aiOptimizationScheduleLockKey, func(ctx context.Context) error {
		ok, kvErr := s.Store.KV.SetNX(ctx, aiOptimizationTickKVKey, "1", time.Duration(opt.IntervalMinutes)*time.Minute)
		if kvErr != nil {
			return kvErr
		}
		acquired = ok
		return nil
	}); err != nil || !acquired {
		return err
	}
	_ = s.Store.KV.Set(ctx, aiOptimizationLastRunKVKey, now.UTC().Format(time.RFC3339), 30*24*time.Hour)

	if !opt.AutoDraft {
		return nil
	}
	_, _, degradedByNode, err := s.collectDegradedEdgeBuckets(ctx)
	if err != nil {
		return err
	}
	if len(degradedByNode) == 0 {
		return nil
	}
	nodeIDs := make([]int, 0, len(degradedByNode))
	for nid := range degradedByNode {
		nodeIDs = append(nodeIDs, nid)
	}
	sort.Ints(nodeIDs)

	var (
		baselineLoaded  bool
		basePolicy      aiCostPolicy
		baseEdgeOptRuns int64
		baseAutoRuns    int64
		enqueuedInTick  int64
		runErr          error
	)
	for _, nid := range nodeIDs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		buckets := degradedByNode[nid]
		if len(buckets) == 0 {
			continue
		}
		cooldownKey := aiOptimizationNodeCooldownPrefix + itoa(nid)
		if _, cooling, _ := s.Store.KV.Get(ctx, cooldownKey); cooling {
			continue
		}
		if !baselineLoaded {
			policy, pErr := s.aiCostPolicy(ctx)
			if pErr != nil {
				runErr = errors.Join(runErr, pErr)
				continue
			}
			todayUsage, uErr := s.todayAIUsage(ctx, now)
			if uErr != nil {
				runErr = errors.Join(runErr, uErr)
				continue
			}
			basePolicy = policy
			baseEdgeOptRuns = todayUsage.Headless.EdgeOptAutoRuns
			baseAutoRuns = todayUsage.Headless.AutoRuns
			baselineLoaded = true
		}
		if baseEdgeOptRuns+enqueuedInTick >= int64(opt.MaxDailyRuns) ||
			baseAutoRuns+enqueuedInTick >= int64(basePolicy.DailyAutoRunsLimit) {
			continue
		}
		var cooldownToken string
		var coolOK bool
		if lockErr := s.Store.Lock.Do(ctx, cooldownKey, func(ctx context.Context) error {
			cooldownToken = randomHex(12)
			ok, kvErr := s.Store.KV.SetNX(ctx, cooldownKey, cooldownToken, time.Duration(opt.CooldownMinutes)*time.Minute)
			if kvErr != nil {
				return kvErr
			}
			coolOK = ok
			return nil
		}); lockErr != nil {
			runErr = errors.Join(runErr, lockErr)
			continue
		}
		if !coolOK {
			continue
		}
		poolIDSet := make(map[int]bool, len(buckets))
		var poolIDs []int
		for _, b := range buckets {
			if b.EdgePoolID > 0 && !poolIDSet[b.EdgePoolID] {
				poolIDSet[b.EdgePoolID] = true
				poolIDs = append(poolIDs, b.EdgePoolID)
			}
		}
		sort.Ints(poolIDs)
		candidates, candErr := s.edgePoolCandidateLookup(ctx, poolIDs)
		if candErr != nil {
			s.releaseAIOptNodeCooldown(ctx, cooldownKey, cooldownToken)
			runErr = errors.Join(runErr, candErr)
			continue
		}
		text := jsonText(map[string]any{
			"trigger":          "ai_optimization",
			"strategy_only":    true,
			"allowed_actions":  []string{"edge.pool.adopt_candidate", "edge.pool.update_policy", "edge.pool.retire_candidate"},
			"degraded_buckets": buckets,
			"candidates":       candidates,
		})
		_, created, enqErr := s.enqueueObservationStatus(ctx, observationInput{
			Point:         "edge.bucket",
			Resource:      "node:" + itoa(nid),
			Identity:      "ai-opt:" + now.UTC().Format("200601021504"),
			Text:          text,
			Origin:        "center.RunAIOptimization",
			CooldownKey:   cooldownKey,
			CooldownToken: cooldownToken,
		})
		if enqErr != nil {
			s.releaseAIOptNodeCooldown(ctx, cooldownKey, cooldownToken)
			runErr = errors.Join(runErr, enqErr)
			continue
		}
		if !created {
			s.releaseAIOptNodeCooldown(ctx, cooldownKey, cooldownToken)
			continue
		}
		enqueuedInTick++
	}
	return runErr
}

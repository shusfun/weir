package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	aiOptimizationKey                = "ai-optimization"
	aiOptimizationScheduleLockKey    = "ai-optimization-schedule"
	aiOptimizationTickKVKey          = "ai-optimization:tick"
	aiOptimizationLastRunKVKey       = "ai-optimization:last-run"
	aiOptimizationNodeCooldownPrefix = "ai-optimization:cooldown:node:"
)

// aiOptimizationSettings 保存在设置键 ai-optimization 下，与 aiProfile[edge.entry] 职责分离，
// 控制定时热备巡检、冷却、单日优选次数上限与自动优化起草频率。
type aiOptimizationSettings struct {
	Enabled          bool `json:"enabled"`
	IntervalMinutes  int  `json:"interval_minutes"`
	CooldownMinutes  int  `json:"cooldown_minutes"`
	ProbeStandby     bool `json:"probe_standby"`
	MaxStandbyProbes int  `json:"max_standby_probes"`
	MaxDailyRuns     int  `json:"max_daily_runs"`
	AutoDraft        bool `json:"auto_draft"`
}

type aiOptimizationReadiness struct {
	Ready                   bool `json:"ready"`
	DSHEnabled              bool `json:"dsh_enabled"`
	AutoAnalyze             bool `json:"auto_analyze"`
	EdgeObservationEnabled  bool `json:"edge_observation_enabled"`
	CostLimitConfigured     bool `json:"cost_limit_configured"`
	LayaEnabled             bool `json:"laya_enabled"`
	StandbyEntriesCount     int  `json:"standby_entries_count"`
}

func defaultAIOptimizationSettings() aiOptimizationSettings {
	return aiOptimizationSettings{
		Enabled:          false,
		IntervalMinutes:  60,
		CooldownMinutes:  120,
		ProbeStandby:     true,
		MaxStandbyProbes: 2,
		MaxDailyRuns:     4,
		AutoDraft:        true,
	}
}

func validateAIOptimizationSettings(opt aiOptimizationSettings) error {
	if opt.IntervalMinutes < 10 || opt.IntervalMinutes > 1440 {
		return errors.New("invalid interval_minutes")
	}
	if opt.CooldownMinutes < 10 || opt.CooldownMinutes > 10080 {
		return errors.New("invalid cooldown_minutes")
	}
	if opt.MaxStandbyProbes < 0 || opt.MaxStandbyProbes > 10 {
		return errors.New("invalid max_standby_probes")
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

func (s *Server) saveAIOptimizationSettings(ctx context.Context, opt aiOptimizationSettings) error {
	if err := validateAIOptimizationSettings(opt); err != nil {
		return err
	}
	return s.Store.Lock.Do(ctx, aiCostGateLockKey, func(ctx context.Context) error {
		return s.Store.Ent.Setting.Create().
			SetKey(aiOptimizationKey).
			SetValue(toMap(opt)).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			Exec(ctx)
	})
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
	if obs, ok := profile.Effective.Observations["edge.entry"]; ok {
		r.EdgeObservationEnabled = obs.Enabled
	}

	costPolicy, err := s.aiCostPolicy(ctx)
	if err != nil {
		return r, err
	}
	r.CostLimitConfigured = costPolicy.DailyBudgetMinor != nil || costPolicy.MonthlyBudgetMinor != nil

	layaCfg, _ := s.layaConfig(ctx)
	r.LayaEnabled = layaCfg.Enabled

	pools, err := s.Store.Ent.EdgePool.Query().Select(edgepool.FieldEntries).All(ctx)
	if err != nil {
		return r, err
	}
	for _, p := range pools {
		for _, e := range p.Entries {
			if !e.Enabled {
				r.StandbyEntriesCount++
			}
		}
	}
	r.Ready = r.DSHEnabled && r.AutoAnalyze && r.EdgeObservationEnabled && r.CostLimitConfigured && r.LayaEnabled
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
		Enabled          json.RawMessage `json:"enabled"`
		IntervalMinutes  json.RawMessage `json:"interval_minutes"`
		CooldownMinutes  json.RawMessage `json:"cooldown_minutes"`
		ProbeStandby     json.RawMessage `json:"probe_standby"`
		MaxStandbyProbes json.RawMessage `json:"max_standby_probes"`
		MaxDailyRuns     json.RawMessage `json:"max_daily_runs"`
		AutoDraft        json.RawMessage `json:"auto_draft"`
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
		!decodeField(rawReq.ProbeStandby, &req.ProbeStandby) ||
		!decodeField(rawReq.MaxStandbyProbes, &req.MaxStandbyProbes) ||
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
		if err := tx.Setting.Create().SetKey(aiOptimizationKey).SetValue(toMap(req)).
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
	view, err := s.aiOptimizationView(ctx, req)
	if err != nil {
		failInternal(c, 503, "ai_optimization_unavailable", err)
		return
	}
	c.JSON(200, view)
}

type edgeOptimizationCandidate struct {
	FromEntryID string `json:"from_entry_id"`
	ToEntryID   string `json:"to_entry_id"`
	ToStandby   bool   `json:"to_standby"`
}

func findEdgeOptimizationCandidates(ev edgeNodeEvidence) []edgeOptimizationCandidate {
	var actives []edgePathEvidence
	var targets []edgePathEvidence
	for _, entry := range ev.Entries {
		if entry.Enabled {
			actives = append(actives, entry)
		}
		if entry.Status == "passed" {
			targets = append(targets, entry)
		}
	}
	if len(actives) == 0 && ev.Direct.Status == "failed" {
		actives = append(actives, ev.Direct)
	}
	var out []edgeOptimizationCandidate
	for _, cur := range actives {
		for _, cand := range targets {
			if cand.EntryID == cur.EntryID {
				continue
			}
			if edgeImproved(cur, cand, ev.PeerMedianLatency) {
				out = append(out, edgeOptimizationCandidate{
					FromEntryID: cur.EntryID,
					ToEntryID:   cand.EntryID,
					ToStandby:   cand.Standby,
				})
			}
		}
	}
	return out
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

// RunAIOptimization 按配置的巡检周期在多中心互斥下探测热备优选入口，发现可证实改善时提交 edge.entry 观察。
func (s *Server) RunAIOptimization(ctx context.Context, now time.Time) error {
	opt, err := s.aiOptimizationSettings(ctx)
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
	if obs, ok := profile.Effective.Observations["edge.entry"]; !ok || !obs.Enabled {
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

	nodes, err := s.Store.Ent.Node.Query().
		Where(node.EnabledEQ(true), node.RoleEQ(node.RoleClient), node.EdgePoolIDNotNil()).
		Order(node.ByID()).
		All(ctx)
	if err != nil {
		return err
	}
	var (
		baselineLoaded  bool
		basePolicy      aiCostPolicy
		baseEdgeOptRuns int64
		baseAutoRuns    int64
		enqueuedInTick  int64
		runErr          error
	)
	for _, n := range nodes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cooldownKey := aiOptimizationNodeCooldownPrefix + itoa(n.ID)
		if _, cooling, _ := s.Store.KV.Get(ctx, cooldownKey); cooling {
			continue
		}
		pool, pErr := s.nodeEdgePool(ctx, n)
		if pErr != nil || pool == nil {
			continue
		}
		if opt.ProbeStandby && opt.MaxStandbyProbes > 0 {
			probed := 0
			for _, entry := range pool.Entries {
				if entry.Enabled || probed >= opt.MaxStandbyProbes || ctx.Err() != nil {
					continue
				}
				cached := s.loadEdgeNodeTest(ctx, n, entry)
				if cached != nil && !cached.At.IsZero() && now.Sub(cached.At) <= rateWindow {
					continue
				}
				if _, probeErr := s.probeEdgeEntry(ctx, n, entry, 0, JobRun{}); probeErr != nil {
					runErr = errors.Join(runErr, probeErr)
				}
				probed++
			}
		}
		if !opt.AutoDraft {
			continue
		}
		ev, eErr := s.edgeEntryStats(ctx, n.ID, "")
		if eErr != nil {
			runErr = errors.Join(runErr, eErr)
			continue
		}
		candidates := findEdgeOptimizationCandidates(ev)
		if len(candidates) == 0 {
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
		text := jsonText(map[string]any{
			"trigger":    "ai_optimization",
			"evidence":   ev,
			"candidates": candidates,
		})
		_, created, enqErr := s.enqueueObservationStatus(ctx, observationInput{
			Point:         "edge.entry",
			Resource:      "node:" + itoa(n.ID),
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

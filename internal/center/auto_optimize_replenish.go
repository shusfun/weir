package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

const (
	poolReplenishKVPrefix       = "pool-replenish:"
	poolReplenishKVTTL          = 7 * 24 * time.Hour
	poolReplenishMaxSuggestions = 5
)

type poolReplenishSuggestion struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type poolReplenishSnapshot struct {
	EligibleGates int   `json:"eligible_gates"`
	SuggestionIDs []int `json:"suggestion_ids"`
}

// CheckPoolReplenish 确定性检查各关键池的独立 VPS 数量：低于下限时记录 trace、Audit 与最多 5 条补位建议，
// 状态未变化时零写入，池子恢复到下限及以上时写入一次恢复 Audit 并清理 KV 快照。
// 本检查只做提示，不新增、修改或删除任何节点、分组或授权。
func (s *Server) CheckPoolReplenish(ctx context.Context, now time.Time) (err error) {
	poolsCount, shortCount := 0, 0
	finish := operationStage(ctx, "scenario.pool.replenish",
		"pools", stageValue(func() slog.Value { return slog.IntValue(poolsCount) }),
		"short", stageValue(func() slog.Value { return slog.IntValue(shortCount) }),
	)
	defer func() { finish(err) }()

	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	cfg, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		return fmt.Errorf("读取自优化设置失败: %w", err)
	}
	minGates := effectiveMinIndependentGates(cfg.MinIndependentGates)

	counts, err := s.poolGroupCounts(ctx, now, minGates)
	if err != nil {
		return fmt.Errorf("读取池计数失败: %w", err)
	}
	poolsCount = len(counts)

	var activeGates []*ent.Gate
	activeLoaded := false
	traceID := taskTrace(ctx)

	var stepErrs error
	for _, c := range counts {
		kvKey := poolReplenishKVPrefix + c.Key
		if !c.LowRedundancy {
			_, found, getErr := s.Store.KV.Get(ctx, kvKey)
			if getErr != nil {
				stepErrs = errors.Join(stepErrs, fmt.Errorf("读取池补位快照 %s 失败: %w", c.Key, getErr))
				continue
			}
			if !found {
				continue
			}
			detail := map[string]any{
				"pool":           c.Key,
				"eligible_gates": c.EligibleGates,
				"min":            c.MinIndependent,
				"recovered":      true,
				"trace_id":       traceID,
			}
			if _, auditErr := s.Store.Ent.Audit.Create().
				SetActor(0).
				SetAction("auto_optimize.replenish_check").
				SetTarget("pool:" + c.Key).
				SetResult("recovered").
				SetDetail(detail).
				Save(ctx); auditErr != nil {
				stepErrs = errors.Join(stepErrs, fmt.Errorf("写入池补位恢复审计 %s 失败: %w", c.Key, auditErr))
				continue
			}
			if delErr := s.Store.KV.Del(ctx, kvKey); delErr != nil {
				stepErrs = errors.Join(stepErrs, fmt.Errorf("删除池补位快照 %s 失败: %w", c.Key, delErr))
			}
			continue
		}

		shortCount++
		if !activeLoaded {
			activeGates, err = s.Store.Ent.Gate.Query().
				Where(gate.StatusEQ(gate.StatusActive)).
				Order(gate.ByID()).
				All(ctx)
			if err != nil {
				return errors.Join(stepErrs, fmt.Errorf("读取启用 VPS 列表失败: %w", err))
			}
			activeLoaded = true
		}

		suggestions, sugErr := s.poolReplenishSuggestions(ctx, c, activeGates, now)
		if sugErr != nil {
			stepErrs = errors.Join(stepErrs, fmt.Errorf("计算池 %s 补位建议失败: %w", c.Key, sugErr))
			continue
		}
		suggestionIDs := make([]int, 0, len(suggestions))
		for _, item := range suggestions {
			suggestionIDs = append(suggestionIDs, item.ID)
		}
		snap := poolReplenishSnapshot{
			EligibleGates: c.EligibleGates,
			SuggestionIDs: suggestionIDs,
		}
		raw, marshalErr := json.Marshal(snap)
		if marshalErr != nil {
			stepErrs = errors.Join(stepErrs, marshalErr)
			continue
		}
		encoded := string(raw)

		prev, found, getErr := s.Store.KV.Get(ctx, kvKey)
		if getErr != nil {
			stepErrs = errors.Join(stepErrs, fmt.Errorf("读取池补位快照 %s 失败: %w", c.Key, getErr))
			continue
		}
		if found && prev == encoded {
			continue
		}

		detail := map[string]any{
			"pool":           c.Key,
			"eligible_gates": c.EligibleGates,
			"min":            c.MinIndependent,
			"suggestions":    suggestions,
			"trace_id":       traceID,
		}
		if _, auditErr := s.Store.Ent.Audit.Create().
			SetActor(0).
			SetAction("auto_optimize.replenish_check").
			SetTarget("pool:" + c.Key).
			SetResult("short").
			SetDetail(detail).
			Save(ctx); auditErr != nil {
			stepErrs = errors.Join(stepErrs, fmt.Errorf("写入池补位审计 %s 失败: %w", c.Key, auditErr))
			continue
		}
		if setErr := s.Store.KV.Set(ctx, kvKey, encoded, poolReplenishKVTTL); setErr != nil {
			stepErrs = errors.Join(stepErrs, fmt.Errorf("写入池补位快照 %s 失败: %w", c.Key, setErr))
		}
	}
	return stepErrs
}

func (s *Server) poolReplenishSuggestions(ctx context.Context, c poolGroupCount, activeGates []*ent.Gate, now time.Time) ([]poolReplenishSuggestion, error) {
	candidates := make([]*ent.Gate, 0, len(activeGates))
	for _, g := range activeGates {
		if g == nil || slices.Contains(c.EligibleGateIDs, g.ID) {
			continue
		}
		candidates = append(candidates, g)
	}
	suggestions := make([]poolReplenishSuggestion, 0)
	if len(candidates) == 0 {
		return suggestions, nil
	}
	results, err := s.gateEligibilityBatch(ctx, candidates, gateEligibilityPurpose(c.Purpose), c.ExitID, now)
	if err != nil {
		return nil, err
	}
	for _, g := range candidates {
		res, ok := results[g.ID]
		if !ok || res.Excluded || !isNodeHealthAvailable(applyGateEligibilityHealth(res, nodeHealth{Status: "ok"})) {
			continue
		}
		suggestions = append(suggestions, poolReplenishSuggestion{ID: g.ID, Name: g.Name})
		if len(suggestions) >= poolReplenishMaxSuggestions {
			break
		}
	}
	return suggestions, nil
}

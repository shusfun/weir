package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/shusfun/weir/internal/subout"
)

const (
	poolGroupCountKVPrefix = "pool-group-count:"
	poolGroupCountKVTTL    = 7 * 24 * time.Hour
)

type poolGroupCount struct {
	Key             string    `json:"key"`     // "daily" | "ai:<exitID>"
	Name            string    `json:"name"`    // 「自动选择」或「AI 专线（出口「…」）」；名字给管理员看
	Purpose         string    `json:"purpose"` // daily | ai
	ExitID          int       `json:"exit_id"`
	EligibleGates   int       `json:"eligible_gates"`  // 健康可用（非 down）且通过 VPS 硬事实资格检查的独立 VPS 数（供告警与冗余判断）
	CandidateGates  int       `json:"candidate_gates"` // 资格成员数：有结构合格线路的独立 VPS 数（含探测 down，不因探测失败剔除）
	EligibleLines   int       `json:"eligible_lines"`  // 健康可用（非 down）且通过 VPS 硬事实资格检查的线路（节点）数
	CandidateLines  int       `json:"candidate_lines"` // 资格成员数：结构合格的线路（节点）数（含探测 down）
	SinglePoint     bool      `json:"single_point"`    // EligibleGates == 1
	LowRedundancy   bool      `json:"low_redundancy"`  // EligibleGates < MinIndependent
	MinIndependent  int       `json:"min_independent_gates"`
	EligibleGateIDs []int     `json:"-"` // 仅中心内部（补位、告警文案）使用，不出接口
	ObservedAt      time.Time `json:"observed_at"`
}

type poolGroupCountSnapshot struct {
	EligibleGates  int `json:"eligible_gates"`
	CandidateGates int `json:"candidate_gates"`
	EligibleLines  int `json:"eligible_lines"`
	CandidateLines int `json:"candidate_lines"`
}

// poolGroupCounts 采集并评估系统日常「自动选择」池与各 AI 选择器池的 VPS / 线路计数。
// 计数发生变化时写入 KV 快照与 scenario.pool.count trace；未变化时零写入。
func (s *Server) poolGroupCounts(ctx context.Context, now time.Time, minIndependent int) ([]poolGroupCount, error) {
	counts, _, _, err := s.collectPoolGroupCounts(ctx, now, minIndependent)
	return counts, err
}

func (s *Server) collectPoolGroupCounts(ctx context.Context, now time.Time, minIndependent int) (counts []poolGroupCount, gateNames map[int]string, exitNames map[int]string, err error) {
	finish := operationStage(ctx, "pool.group_counts")
	var traceErr error
	defer func() { finish(errors.Join(err, traceErr)) }()

	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	minIndependent = effectiveMinIndependentGates(minIndependent)

	selectorExits, err := s.selectorExitIDs(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	daily, aiPools, exitByID, gateNames, err := s.collectSystemPoolGates(ctx, selectorExits)
	if err != nil {
		return nil, nil, nil, err
	}

	counts = make([]poolGroupCount, 0, 1+len(selectorExits))
	exitNames = make(map[int]string, len(selectorExits))

	dc, err := s.buildPoolGroupCount(ctx, now, minIndependent, "daily", subout.GroupAuto, gatePurposeDaily, 0, daily)
	if err != nil {
		return nil, nil, nil, err
	}
	counts = append(counts, dc)

	for _, exitID := range selectorExits {
		ex := exitByID[exitID]
		if ex == nil {
			continue
		}
		exitName := firstNonEmpty(ex.Remark, "出口 #"+itoa(exitID))
		exitNames[exitID] = exitName
		poolName := "AI 专线（出口「" + exitName + "」）"
		ac, err := s.buildPoolGroupCount(ctx, now, minIndependent, "ai:"+itoa(exitID), poolName, gatePurposeAI, exitID, aiPools[exitID])
		if err != nil {
			return nil, nil, nil, err
		}
		counts = append(counts, ac)
	}

	for _, c := range counts {
		if kvErr := s.recordPoolGroupCountChange(ctx, c); kvErr != nil {
			traceErr = errors.Join(traceErr, kvErr)
		}
	}
	return counts, gateNames, exitNames, nil
}

func (s *Server) buildPoolGroupCount(ctx context.Context, now time.Time, minIndependent int, key, name string, purpose gateEligibilityPurpose, exitID int, pool systemPoolCandidates) (poolGroupCount, error) {
	c := poolGroupCount{
		Key:            key,
		Name:           name,
		Purpose:        string(purpose),
		ExitID:         exitID,
		CandidateGates: len(pool.candidateGates),
		CandidateLines: pool.candidateLines,
		MinIndependent: minIndependent,
		ObservedAt:     now,
	}
	if len(pool.routableGates) > 0 {
		results, err := s.gateEligibilityBatch(ctx, pool.routableGates, purpose, exitID, now)
		if err != nil {
			return poolGroupCount{}, fmt.Errorf("评估%s的 VPS 资格失败: %w", name, err)
		}
		ids := make([]int, 0, len(pool.routableGates))
		for _, g := range pool.routableGates {
			ids = append(ids, g.ID)
		}
		allowed := selectGatePool(results, ids)
		seen := make(map[int]struct{}, len(ids))
		for _, id := range ids {
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			if allowed[id] && isNodeHealthAvailable(applyGateEligibilityHealth(results[id], nodeHealth{Status: "ok"})) {
				c.EligibleGateIDs = append(c.EligibleGateIDs, id)
				c.EligibleLines += pool.routableLinesByGate[id]
			}
		}
		slices.Sort(c.EligibleGateIDs)
		c.EligibleGates = len(c.EligibleGateIDs)
	}
	c.SinglePoint = c.EligibleGates == 1
	c.LowRedundancy = poolLowRedundancy(c.EligibleGates, minIndependent)
	return c, nil
}

func (s *Server) recordPoolGroupCountChange(ctx context.Context, c poolGroupCount) error {
	if s.Store == nil || s.Store.KV == nil {
		return nil
	}
	snap := poolGroupCountSnapshot{
		EligibleGates:  c.EligibleGates,
		CandidateGates: c.CandidateGates,
		EligibleLines:  c.EligibleLines,
		CandidateLines: c.CandidateLines,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	encoded := string(raw)
	kvKey := poolGroupCountKVPrefix + c.Key
	prev, found, err := s.Store.KV.Get(ctx, kvKey)
	if err != nil {
		return fmt.Errorf("读取池计数快照 %s 失败: %w", kvKey, err)
	}
	if found && prev == encoded {
		return nil
	}
	prevVal := ""
	if found {
		prevVal = prev
	}
	operationStage(ctx, "scenario.pool.count",
		"pool", c.Key,
		"eligible_gates", c.EligibleGates,
		"candidate_gates", c.CandidateGates,
		"eligible_lines", c.EligibleLines,
		"candidate_lines", c.CandidateLines,
		"previous", prevVal,
	)(nil)
	if err := s.Store.KV.Set(ctx, kvKey, encoded, poolGroupCountKVTTL); err != nil {
		return fmt.Errorf("写入池计数快照 %s 失败: %w", kvKey, err)
	}
	return nil
}

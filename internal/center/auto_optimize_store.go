package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	autoOptimizeMaxRuns      = 500
	autoOptimizeRunRetention = 30 * 24 * time.Hour
	autoOptimizeLockKey      = "auto-optimize"
	autoOptimizePushPrefix   = "auto-optimize-pushed:"
	autoOptimizePushTTL      = 7 * 24 * time.Hour
)

func (s *Server) autoOptimizeSettings(ctx context.Context) (autoOptimizeSettings, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(autoOptimizeSettingKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return defaultAutoOptimizeSettings()
	}
	if err != nil {
		return autoOptimizeSettings{}, err
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return autoOptimizeSettings{}, err
	}
	var cfg autoOptimizeSettings
	if err := contracts.DecodeStrict(raw, &cfg, 16<<10); err != nil {
		return autoOptimizeSettings{}, fmt.Errorf("auto-optimize settings corrupted: %w", err)
	}
	validated, err := validateAutoOptimizeSettings(cfg)
	if err != nil {
		return autoOptimizeSettings{}, fmt.Errorf("auto-optimize settings invalid: %w", err)
	}
	return validated, nil
}

func (s *Server) saveAutoOptimizeSettings(ctx context.Context, in autoOptimizeSettings, expectedRevision string, actor int) (autoOptimizeSettings, error) {
	after, err := validateAutoOptimizeSettings(in)
	if err != nil {
		return autoOptimizeSettings{}, err
	}
	var saved autoOptimizeSettings
	err = s.Store.Lock.Do(ctx, autoOptimizeLockKey, func(ctx context.Context) error {
		before, err := s.autoOptimizeSettings(ctx)
		if err != nil {
			return err
		}
		if expectedRevision == "" || expectedRevision != before.Revision {
			return errAutoOptimizeConflict
		}
		valMap, err := autoOptimizeToMap(after)
		if err != nil {
			return err
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = tx.Setting.Create().
			SetKey(autoOptimizeSettingKey).
			SetValue(valMap).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			Exec(ctx); err != nil {
			return err
		}
		if _, err = tx.Audit.Create().
			SetActor(actor).
			SetAction("auto_optimize.settings").
			SetTarget(autoOptimizeSettingKey).
			SetResult("ok").
			SetDetail(map[string]any{
				"trace_id": taskTrace(ctx),
				"previous": before.Revision,
				"revision": after.Revision,
				"mode":     after.Mode,
			}).
			Save(ctx); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		saved = after
		return nil
	})
	if err != nil {
		return autoOptimizeSettings{}, err
	}
	return saved, nil
}

func decodeAutoOptimizeRun(row *ent.Resource) (autoOptimizeRun, error) {
	raw, err := json.Marshal(row.Data)
	if err != nil {
		return autoOptimizeRun{}, err
	}
	var run autoOptimizeRun
	if err := contracts.DecodeStrict(raw, &run, 64<<10); err != nil {
		return autoOptimizeRun{}, fmt.Errorf("auto-optimize run %q corrupted: %w", row.Key, err)
	}
	return run, nil
}

func (s *Server) saveAutoOptimizeRunLocked(ctx context.Context, run *autoOptimizeRun) error {
	if run == nil || strings.TrimSpace(run.ID) == "" {
		return errors.New("auto-optimize run id required")
	}
	if len(run.Steps) > autoOptimizeMaxSteps {
		return fmt.Errorf("auto-optimize steps exceed limit %d", autoOptimizeMaxSteps)
	}
	if run.CreatedAt.IsZero() {
		run.CreatedAt = time.Now().UTC()
	} else {
		run.CreatedAt = run.CreatedAt.UTC()
	}
	exists, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(autoOptimizeRunKind), resource.KeyEQ(run.ID)).
		Exist(ctx)
	if err != nil {
		return err
	}
	dataMap, err := autoOptimizeToMap(run)
	if err != nil {
		return err
	}
	if err = s.Store.Ent.Resource.Create().
		SetKind(autoOptimizeRunKind).
		SetKey(run.ID).
		SetData(dataMap).
		SetCreatedAt(run.CreatedAt).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).
		UpdateNewValues().
		Exec(ctx); err != nil {
		return err
	}
	if !exists {
		return s.pruneAutoOptimizeRuns(ctx, time.Now().UTC())
	}
	return nil
}

func (s *Server) saveAutoOptimizeRun(ctx context.Context, run *autoOptimizeRun) error {
	return s.Store.Lock.Do(ctx, autoOptimizeLockKey, func(ctx context.Context) error {
		return s.saveAutoOptimizeRunLocked(ctx, run)
	})
}

// finishAutoOptimizeRunRevoke 在锁内写入撤销终态，写入前核对占位令牌（revoking + claimedAt）。
// 租约到期后若已被另一请求重新占位，旧请求的终态不得覆盖新状态，返回 errAutoOptimizeRevokeLeaseLost。
func (s *Server) finishAutoOptimizeRunRevoke(ctx context.Context, run *autoOptimizeRun, claimedAt time.Time) error {
	return s.Store.Lock.Do(ctx, autoOptimizeLockKey, func(lockCtx context.Context) error {
		cur, err := s.loadAutoOptimizeRun(lockCtx, run.ID)
		if err != nil {
			return err
		}
		if cur.Status != autoOptimizeStatusRevoking || cur.RevokingAt == nil || !cur.RevokingAt.Equal(claimedAt) {
			return errAutoOptimizeRevokeLeaseLost
		}
		return s.saveAutoOptimizeRunLocked(lockCtx, run)
	})
}

// claimAutoOptimizeRunRevoke 在同一把锁内执行 CAS 占位，把状态从 applied（或超时的 revoking）改为 revoking。
// 进程崩溃后无独立巡检路径恢复 revoking；当 RevokingAt 为空或超过 autoOptimizeRevokeLease 时视为可再次撤销。
func (s *Server) claimAutoOptimizeRunRevoke(ctx context.Context, id string, now time.Time) (*autoOptimizeRun, error) {
	var claimed *autoOptimizeRun
	utcNow := now.UTC()
	err := s.Store.Lock.Do(ctx, autoOptimizeLockKey, func(lockCtx context.Context) error {
		run, err := s.loadAutoOptimizeRun(lockCtx, id)
		if err != nil {
			return err
		}
		switch run.Status {
		case autoOptimizeStatusApplied:
		case autoOptimizeStatusRevoking:
			if run.RevokingAt != nil && utcNow.Sub(*run.RevokingAt) < autoOptimizeRevokeLease {
				return errAutoOptimizeNotRevocable
			}
		default:
			return errAutoOptimizeNotRevocable
		}
		if len(run.Inverse) == 0 {
			return errAutoOptimizeMissingInverse
		}
		run.Status = autoOptimizeStatusRevoking
		run.RevokingAt = &utcNow
		if err := s.saveAutoOptimizeRunLocked(lockCtx, run); err != nil {
			return err
		}
		claimed = run
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (s *Server) pruneAutoOptimizeRuns(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-autoOptimizeRunRetention)
	if _, err := s.Store.Ent.Resource.Delete().
		Where(
			resource.KindEQ(autoOptimizeRunKind),
			resource.CreatedAtLT(cutoff),
		).
		Exec(ctx); err != nil {
		return err
	}
	if err := s.pruneAutoOptimizeAdoptions(ctx, now); err != nil {
		return err
	}
	for {
		ids, err := s.Store.Ent.Resource.Query().
			Where(resource.KindEQ(autoOptimizeRunKind)).
			Order(ent.Desc(resource.FieldCreatedAt), ent.Desc(resource.FieldID)).
			Limit(autoOptimizeMaxRuns + 1000).
			IDs(ctx)
		if err != nil {
			return err
		}
		if len(ids) <= autoOptimizeMaxRuns {
			return nil
		}
		if _, err := s.Store.Ent.Resource.Delete().
			Where(resource.IDIn(ids[autoOptimizeMaxRuns:]...)).
			Exec(ctx); err != nil {
			return err
		}
	}
}

func (s *Server) loadAutoOptimizeRun(ctx context.Context, id string) (*autoOptimizeRun, error) {
	row, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(autoOptimizeRunKind), resource.KeyEQ(id)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errAutoOptimizeRunNotFound
	}
	if err != nil {
		return nil, err
	}
	run, err := decodeAutoOptimizeRun(row)
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *Server) listAutoOptimizeRuns(ctx context.Context, limit int) ([]autoOptimizeRun, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > autoOptimizeMaxRuns {
		limit = autoOptimizeMaxRuns
	}
	rows, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(autoOptimizeRunKind)).
		Order(ent.Desc(resource.FieldCreatedAt), ent.Desc(resource.FieldID)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]autoOptimizeRun, 0, len(rows))
	for _, row := range rows {
		run, err := decodeAutoOptimizeRun(row)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, nil
}

func (s *Server) autoOptimizeQuotaCheck(ctx context.Context, target string, now time.Time) error {
	cfg, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		return err
	}
	circuit, err := s.autoOptimizeCircuit(ctx)
	if err != nil {
		return err
	}
	if circuit.Open {
		return &autoOptimizeBlock{
			Code:   "circuit_open",
			Reason: firstNonEmpty(circuit.Reason, "自优化熔断器处于打开状态，请先排查并手动复位"),
		}
	}
	cooldown := time.Duration(cfg.TargetCooldownMinutes) * time.Minute
	lookback := max(time.Hour, cooldown)
	since := now.Add(-lookback)
	rows, err := s.Store.Ent.Resource.Query().
		Where(
			resource.KindEQ(autoOptimizeRunKind),
			resource.CreatedAtGTE(since),
		).
		Order(ent.Desc(resource.FieldCreatedAt), ent.Desc(resource.FieldID)).
		Limit(autoOptimizeMaxRuns).
		All(ctx)
	if err != nil {
		return err
	}
	hourAgo := now.Add(-time.Hour)
	cooldownAgo := now.Add(-cooldown)
	hourlyCount := 0
	targetCooling := false
	for _, row := range rows {
		run, err := decodeAutoOptimizeRun(row)
		if err != nil {
			return err
		}
		counts, err := autoOptimizeCountsTowardQuota(run)
		if err != nil {
			return err
		}
		if !counts {
			continue
		}
		if run.CreatedAt.After(hourAgo) {
			hourlyCount++
		}
		if target != "" && run.Target == target && run.CreatedAt.After(cooldownAgo) {
			targetCooling = true
		}
	}
	if hourlyCount >= cfg.HourlyLimit {
		return &autoOptimizeBlock{
			Code:   "hourly_limit",
			Reason: fmt.Sprintf("近 1 小时自动执行已达上限（%d/%d）", hourlyCount, cfg.HourlyLimit),
		}
	}
	if targetCooling {
		return &autoOptimizeBlock{
			Code:   "target_cooldown",
			Reason: fmt.Sprintf("目标 %s 在 %d 分钟冷却期内已有自动执行记录", target, cfg.TargetCooldownMinutes),
		}
	}
	return nil
}

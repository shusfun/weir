package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) autoOptimizeCircuit(ctx context.Context) (autoOptimizeCircuitState, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(autoOptimizeCircuitKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return autoOptimizeCircuitState{}, nil
	}
	if err != nil {
		return autoOptimizeCircuitState{}, err
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return autoOptimizeCircuitState{}, err
	}
	var state autoOptimizeCircuitState
	if err := contracts.DecodeStrict(raw, &state, 16<<10); err != nil {
		return autoOptimizeCircuitState{}, fmt.Errorf("auto-optimize circuit corrupted: %w", err)
	}
	return state, nil
}

func (s *Server) saveAutoOptimizeCircuit(ctx context.Context, state autoOptimizeCircuitState) error {
	valMap, err := autoOptimizeToMap(state)
	if err != nil {
		return err
	}
	return s.Store.Ent.Setting.Create().
		SetKey(autoOptimizeCircuitKey).
		SetValue(valMap).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(ctx)
}

func (s *Server) resetAutoOptimizeCircuit(ctx context.Context, actor int) (state autoOptimizeCircuitState, err error) {
	finish := operationStage(ctx, "auto_optimize.circuit_reset", "actor", actor)
	defer func() { finish(err) }()
	err = s.Store.Lock.Do(ctx, autoOptimizeLockKey, func(ctx context.Context) error {
		next := autoOptimizeCircuitState{}
		valMap, err := autoOptimizeToMap(next)
		if err != nil {
			return err
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = tx.Setting.Create().
			SetKey(autoOptimizeCircuitKey).
			SetValue(valMap).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			Exec(ctx); err != nil {
			return err
		}
		if _, err = tx.Audit.Create().
			SetActor(actor).
			SetAction("auto_optimize.circuit_reset").
			SetTarget(autoOptimizeCircuitKey).
			SetResult("ok").
			SetDetail(map[string]any{"trace_id": taskTrace(ctx)}).
			Save(ctx); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		state = next
		return nil
	})
	if err != nil {
		return autoOptimizeCircuitState{}, err
	}
	return state, nil
}

func (s *Server) recordAutoOptimizeOutcome(ctx context.Context, run *autoOptimizeRun) error {
	if run == nil || strings.TrimSpace(run.ID) == "" {
		return errors.New("auto-optimize run id required")
	}
	var (
		circuitJustOpened bool
		openedState       autoOptimizeCircuitState
	)
	err := s.Store.Lock.Do(ctx, autoOptimizeLockKey, func(ctx context.Context) error {
		if err := s.saveAutoOptimizeRunLocked(ctx, run); err != nil {
			return err
		}
		if run.Mode != autoOptimizeModeAuto {
			return nil
		}
		switch run.Status {
		case autoOptimizeStatusApplied:
			state, err := s.autoOptimizeCircuit(ctx)
			if err != nil {
				return err
			}
			if state.ConsecutiveFailures == 0 && state.LastRunID == run.ID {
				return nil
			}
			state.ConsecutiveFailures = 0
			state.LastRunID = run.ID
			return s.saveAutoOptimizeCircuit(ctx, state)
		case autoOptimizeStatusRolledBack, autoOptimizeStatusRollbackFailed:
			cfg, err := s.autoOptimizeSettings(ctx)
			if err != nil {
				return err
			}
			state, err := s.autoOptimizeCircuit(ctx)
			if err != nil {
				return err
			}
			wasOpen := state.Open
			state.ConsecutiveFailures++
			state.LastRunID = run.ID
			shouldOpen := run.Status == autoOptimizeStatusRollbackFailed || state.ConsecutiveFailures >= cfg.CircuitThreshold
			if shouldOpen && !wasOpen {
				finish := operationStage(ctx, "auto_optimize.circuit_break",
					"run_id", run.ID,
					"status", run.Status,
					"consecutive_failures", state.ConsecutiveFailures,
				)
				now := time.Now().UTC()
				state.Open = true
				state.OpenedAt = &now
				if run.Status == autoOptimizeStatusRollbackFailed {
					if r := strings.TrimSpace(run.Reason); r != "" {
						state.Reason = "自动回退失败：" + r
					} else {
						state.Reason = "自动回退失败，熔断器已自动打开"
					}
				} else {
					state.Reason = fmt.Sprintf("连续 %d 次复测回退（阈值 %d），熔断器已自动打开", state.ConsecutiveFailures, cfg.CircuitThreshold)
				}
				valMap, mapErr := autoOptimizeToMap(state)
				if mapErr != nil {
					finish(mapErr)
					return mapErr
				}
				tx, txErr := s.Store.Ent.Tx(ctx)
				if txErr != nil {
					finish(txErr)
					return txErr
				}
				defer tx.Rollback()
				if err := tx.Setting.Create().
					SetKey(autoOptimizeCircuitKey).
					SetValue(valMap).
					OnConflictColumns(setting.FieldKey).
					UpdateNewValues().
					Exec(ctx); err != nil {
					finish(err)
					return err
				}
				if _, err := tx.Audit.Create().
					SetActor(0).
					SetAction("auto_optimize.circuit_open").
					SetTarget(run.ID).
					SetResult("ok").
					SetDetail(map[string]any{
						"trace_id":             firstNonEmpty(run.TraceID, taskTrace(ctx)),
						"reason":               state.Reason,
						"consecutive_failures": state.ConsecutiveFailures,
						"status":               run.Status,
					}).
					Save(ctx); err != nil {
					finish(err)
					return err
				}
				if err := tx.Commit(); err != nil {
					finish(err)
					return err
				}
				finish(nil)
				circuitJustOpened = true
				openedState = state
				return nil
			}
			return s.saveAutoOptimizeCircuit(ctx, state)
		case autoOptimizeStatusBlocked, autoOptimizeStatusShadowRecorded, autoOptimizeStatusRevoking, autoOptimizeStatusRevoked, autoOptimizeStatusRevokeFailed:
			return nil
		default:
			return fmt.Errorf("未知的自优化运行状态 %q", run.Status)
		}
	})
	if err != nil {
		return err
	}
	if run.Mode == autoOptimizeModeAuto && (run.Status == autoOptimizeStatusRolledBack || run.Status == autoOptimizeStatusRollbackFailed || circuitJustOpened) {
		s.pushAutoOptimizeAlerts(ctx, run, circuitJustOpened, openedState)
	}
	return nil
}

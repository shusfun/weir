package center

import (
	"context"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

const (
	alertAutoOptimizeCircuitOpen    = "auto_optimize.circuit_open"
	alertAutoOptimizeRollbackFailed = "auto_optimize.rollback_failed"
	alertAutoOptimizeRolledBack     = "auto_optimize.rolled_back"
	autoOptimizeAlertHref           = "/ops/observe?tab=judge#auto-optimize"
)

func autoOptimizeCircuitAlert(now time.Time, circuit autoOptimizeCircuitState) alertCondition {
	a := newAlert(now, alertAutoOptimizeCircuitOpen, "", "auto_optimize", 0, "自优化熔断器", "自优化熔断器已打开", "", autoOptimizeAlertHref)
	a.notifyName = "自优化"
	if circuit.Open {
		a.Severity = "warning"
		a.Detail = firstNonEmpty(circuit.Reason, "自优化熔断器处于打开状态，请排查后手动复位。")
		a.message = firstNonEmpty(circuit.Reason, "自优化熔断器已打开")
		if circuit.OpenedAt != nil && !circuit.OpenedAt.IsZero() {
			a.UpdatedAt = circuit.OpenedAt.UTC()
		}
	}
	return a
}

func autoOptimizeRunAlert(run autoOptimizeRun, kind, severity string, now time.Time) alertCondition {
	ts := run.CreatedAt
	if run.FinishedAt != nil && !run.FinishedAt.IsZero() {
		ts = *run.FinishedAt
	}
	if ts.IsZero() {
		ts = now
	}
	title := "自优化已复测回退"
	fallbackMsg := "自优化复测未改善，已自动回退"
	if kind == alertAutoOptimizeRollbackFailed {
		title = "自优化回退失败"
		fallbackMsg = "自优化复测未改善且回退失败，需人工介入"
	}
	a := newAlert(ts, kind, severity, "auto_optimize_run", 0, run.ID, title, firstNonEmpty(run.Reason, run.Explain, fallbackMsg), autoOptimizeAlertHref)
	a.ID = kind + ":auto_optimize_run:" + run.ID
	a.notifyName = "自优化"
	a.message = firstNonEmpty(run.Reason, fallbackMsg)
	return a
}

func (s *Server) autoOptimizeAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	circuit, err := s.autoOptimizeCircuit(ctx)
	if err != nil {
		return nil, err
	}
	out := []alertCondition{autoOptimizeCircuitAlert(now, circuit)}
	rows, err := s.Store.Ent.Resource.Query().
		Where(
			resource.KindEQ(autoOptimizeRunKind),
			resource.CreatedAtGTE(now.Add(-24*time.Hour)),
		).
		Order(ent.Desc(resource.FieldCreatedAt), ent.Desc(resource.FieldID)).
		Limit(autoOptimizeMaxRuns).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		run, err := decodeAutoOptimizeRun(row)
		if err != nil {
			return nil, err
		}
		if run.Mode != autoOptimizeModeAuto {
			continue
		}
		switch run.Status {
		case autoOptimizeStatusRollbackFailed:
			out = append(out, autoOptimizeRunAlert(run, alertAutoOptimizeRollbackFailed, "critical", now))
		case autoOptimizeStatusRolledBack:
			out = append(out, autoOptimizeRunAlert(run, alertAutoOptimizeRolledBack, "warning", now))
		}
	}
	return out, nil
}

func (s *Server) pushAutoOptimizeAlerts(ctx context.Context, run *autoOptimizeRun, circuitJustOpened bool, circuit autoOptimizeCircuitState) {
	rules, err := s.alertRules(ctx)
	if err != nil {
		s.tasks.note("auto-optimize-alert-delivery", err)
		return
	}
	pushed, err := s.Store.KV.SetNX(ctx, autoOptimizePushPrefix+run.ID, "1", autoOptimizePushTTL)
	if err != nil {
		s.tasks.note("auto-optimize-alert-delivery", err)
		return
	}
	if !pushed {
		return
	}
	now := time.Now().UTC()
	var alerts []alertCondition
	switch run.Status {
	case autoOptimizeStatusRollbackFailed:
		alerts = append(alerts, autoOptimizeRunAlert(*run, alertAutoOptimizeRollbackFailed, "critical", now))
	case autoOptimizeStatusRolledBack:
		alerts = append(alerts, autoOptimizeRunAlert(*run, alertAutoOptimizeRolledBack, "warning", now))
	}
	if circuitJustOpened {
		alerts = append(alerts, autoOptimizeCircuitAlert(now, circuit))
	}
	for _, a := range alerts {
		if !rules.Rules[a.Kind].Telegram {
			continue
		}
		if err := s.Store.Lock.Do(ctx, "alert-delivery", func(ctx context.Context) error {
			return s.sendActiveAlert(ctx, now, a, 0, "")
		}); err != nil && err.Error() != "notify_not_configured" {
			s.tasks.note("auto-optimize-alert-delivery", err)
		}
	}
}

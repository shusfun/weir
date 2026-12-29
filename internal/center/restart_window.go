package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	gateRestartWindowKey          = "gate-restart-window"
	gateDeliveredConfigKeyPrefix  = "gate-delivered-config:"
	gateDeliveredPendingKeyPrefix = "gate-delivered-pending:"
	gateRestartHoldKeyPrefix      = "gate-restart-window:"
	gateRestartAllowKeyPrefix     = "gate-restart-window-allow:"
	gateRestartAllowTTL           = 24 * time.Hour

	defaultRestartWindowEnabled = true
	defaultRestartWindowMaxWait = 30
	minRestartWindowMaxWait     = 1
	maxRestartWindowMaxWait     = 240
	minRestartWindowThreshold   = 0
	maxRestartWindowThreshold   = 100000

	gateChangeUsersOnly = "users_only"
	gateChangeSecurity  = "security"
	gateChangeRestart   = "restart"
	restartHoldReason   = "改动需要重启内核，等待低峰"
	// 下发配置没有连接观测器（如纯 Xray）时读不到连接数，等也等不到低峰，直接放行。
	restartNoObserverReason = "该内核不上报连接数，立即生效"

	activeConnBucket  = time.Minute
	activeConnBuckets = 60
	activeConnMaxAge  = 2 * time.Minute

	securityRevisionAuditLimit         = 50
	securitySourceReason               = "security_source"
	securitySourceUnparsedReason       = "security_source_unparsed"
	securitySourceWindowExceededReason = "security_source_window_exceeded"
)

type restartWindowSettings struct {
	Enabled        bool `json:"enabled"`
	MaxWaitMinutes int  `json:"max_wait_minutes"`
	Threshold      *int `json:"threshold"`
}

func defaultRestartWindowSettings() restartWindowSettings {
	return restartWindowSettings{
		Enabled:        defaultRestartWindowEnabled,
		MaxWaitMinutes: defaultRestartWindowMaxWait,
		Threshold:      nil,
	}
}

func (c restartWindowSettings) validate() error {
	if c.MaxWaitMinutes < minRestartWindowMaxWait || c.MaxWaitMinutes > maxRestartWindowMaxWait {
		return errors.New("max_wait_minutes must be between 1 and 240")
	}
	if c.Threshold != nil && (*c.Threshold < minRestartWindowThreshold || *c.Threshold > maxRestartWindowThreshold) {
		return errors.New("threshold must be null or between 0 and 100000")
	}
	return nil
}

type restartHold struct {
	Revision   int64     `json:"revision"`
	Since      time.Time `json:"since"`
	Deadline   time.Time `json:"deadline"`
	Kind       string    `json:"kind"`
	Reason     string    `json:"reason"`
	Observable bool      `json:"observable"`
}

type restartCompileError struct {
	err error
}

func (e *restartCompileError) Error() string { return e.err.Error() }
func (e *restartCompileError) Unwrap() error { return e.err }

func (s *Server) readRestartWindowSettings(ctx context.Context) (restartWindowSettings, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(gateRestartWindowKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return defaultRestartWindowSettings(), nil
	}
	if err != nil {
		return restartWindowSettings{}, err
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return restartWindowSettings{}, err
	}
	var cfg restartWindowSettings
	if err := contracts.DecodeStrict(raw, &cfg, 4096); err != nil {
		return restartWindowSettings{}, err
	}
	if err := cfg.validate(); err != nil {
		return restartWindowSettings{}, err
	}
	return cfg, nil
}

func (s *Server) saveRestartWindowSettings(ctx context.Context, cfg restartWindowSettings) error {
	value := map[string]any{
		"enabled":          cfg.Enabled,
		"max_wait_minutes": cfg.MaxWaitMinutes,
		"threshold":        cfg.Threshold,
	}
	return s.Store.Ent.Setting.Create().
		SetKey(gateRestartWindowKey).
		SetValue(value).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(ctx)
}

func effectiveHoldDeadline(hold restartHold, settings restartWindowSettings) time.Time {
	effective := hold.Deadline
	if settings.MaxWaitMinutes > 0 {
		limit := hold.Since.Add(time.Duration(settings.MaxWaitMinutes) * time.Minute)
		if effective.IsZero() || limit.Before(effective) {
			effective = limit
		}
	}
	return effective
}

func (s *Server) deliverableRevision(ctx context.Context, g *ent.Gate) (int64, *restartHold, error) {
	return s.deliverableRevisionAt(ctx, g, time.Now().UTC())
}

func (s *Server) deliverableRevisionAt(ctx context.Context, g *ent.Gate, now time.Time) (int64, *restartHold, error) {
	now = now.UTC()
	if g.AppliedRevision >= g.ConfigRevision && !s.restartWindows().hasHold(g.ID) {
		return g.ConfigRevision, nil, nil
	}
	settings, err := s.readRestartWindowSettings(ctx)
	if err != nil {
		return 0, nil, err
	}
	if !settings.Enabled {
		if err := s.clearRestartHold(ctx, g.ID); err != nil {
			return 0, nil, err
		}
		return g.ConfigRevision, nil, nil
	}
	delivered, hasDelivered, err := s.loadDeliveredProjection(ctx, g.ID)
	if err != nil {
		return 0, nil, err
	}
	if !hasDelivered {
		return g.ConfigRevision, nil, nil
	}
	if g.ConfigRevision <= delivered.Revision {
		if err := s.clearRestartHold(ctx, g.ID); err != nil {
			return 0, nil, err
		}
		if err := s.clearRestartAllow(ctx, g.ID); err != nil {
			return 0, nil, err
		}
		return g.ConfigRevision, nil, nil
	}
	allowRev, hasAllow, err := s.loadRestartAllowRevision(ctx, g.ID)
	if err != nil {
		return 0, nil, err
	}
	if hasAllow && g.ConfigRevision <= allowRev {
		if err := s.clearRestartHold(ctx, g.ID); err != nil {
			return 0, nil, err
		}
		operationStage(ctx, "gate.restart_window.release", "gate_id", g.ID, "revision", g.ConfigRevision, "reason", "apply_now")(nil)
		return g.ConfigRevision, nil, nil
	}
	isSecSource, secReason, err := s.hasSecurityRevisionSource(ctx, g.ID, delivered.Revision, g.ConfigRevision)
	if err != nil {
		return 0, nil, err
	}
	if isSecSource {
		if err := s.clearRestartHold(ctx, g.ID); err != nil {
			return 0, nil, err
		}
		operationStage(ctx, "gate.restart_window.release", "gate_id", g.ID, "revision", g.ConfigRevision, "reason", secReason)(nil)
		return g.ConfigRevision, nil, nil
	}
	hold, hasHold, err := s.loadRestartHold(ctx, g.ID)
	if err != nil {
		return 0, nil, err
	}
	var kind string
	observable := delivered.Observable
	if hasHold && hold.Revision == g.ConfigRevision && hold.Kind != "" {
		kind = hold.Kind
		s.restartWindows().setClassified(g.ID, g.ConfigRevision, kind, observable)
	} else if cachedKind, _, ok := s.restartWindows().cachedClassification(g.ID, g.ConfigRevision); ok {
		kind = cachedKind
	} else {
		nextCfg, err := s.compileGateConfig(ctx, g)
		if err != nil {
			return 0, nil, &restartCompileError{err: err}
		}
		nextProj, err := projectGateConfig(nextCfg, now)
		if err != nil {
			return 0, nil, err
		}
		kind = classifyProjectionChange(delivered, nextProj)
		s.restartWindows().setClassified(g.ID, g.ConfigRevision, kind, observable)
	}
	if kind == gateChangeUsersOnly || kind == gateChangeSecurity {
		if hasHold {
			if err := s.clearRestartHold(ctx, g.ID); err != nil {
				return 0, nil, err
			}
		}
		operationStage(ctx, "gate.restart_window.release", "gate_id", g.ID, "revision", g.ConfigRevision, "reason", kind)(nil)
		return g.ConfigRevision, nil, nil
	}
	if !observable {
		if hasHold {
			if err := s.clearRestartHold(ctx, g.ID); err != nil {
				return 0, nil, err
			}
		}
		operationStage(ctx, "gate.restart_window.release", "gate_id", g.ID, "revision", g.ConfigRevision, "reason", "no_observer", "detail", restartNoObserverReason)(nil)
		return g.ConfigRevision, nil, nil
	}

	active, minLastHour := s.activeConnSnapshot(g.ID, now)
	threshold := resolveRestartThreshold(settings, minLastHour)
	isIdle := active != nil && *active == 0
	deadlineReached := hasHold && !now.Before(effectiveHoldDeadline(*hold, settings))
	belowThreshold := active != nil && threshold != nil && *active <= *threshold
	if deadlineReached || isIdle || belowThreshold {
		if hasHold {
			if err := s.clearRestartHold(ctx, g.ID); err != nil {
				return 0, nil, err
			}
		}
		if err := s.saveRestartAllowRevision(ctx, g.ID, g.ConfigRevision); err != nil {
			return 0, nil, err
		}
		reason := "threshold"
		if deadlineReached {
			reason = "deadline"
		} else if isIdle {
			reason = "idle"
		}
		operationStage(ctx, "gate.restart_window.release", "gate_id", g.ID, "revision", g.ConfigRevision, "reason", reason, "active_connections", optIntValue(active), "threshold", optIntValue(threshold))(nil)
		return g.ConfigRevision, nil, nil
	}

	if !hasHold {
		hold = &restartHold{
			Revision:   g.ConfigRevision,
			Since:      now,
			Deadline:   now.Add(time.Duration(settings.MaxWaitMinutes) * time.Minute),
			Kind:       kind,
			Reason:     restartHoldReason,
			Observable: observable,
		}
		if err := s.saveRestartHold(ctx, g.ID, *hold); err != nil {
			return 0, nil, err
		}
	} else if hold.Revision != g.ConfigRevision || hold.Kind != kind || hold.Reason != restartHoldReason || hold.Observable != observable {
		// 版本在 hold 期间再次推进：沿用原 since/deadline，不重置等待。
		hold.Revision = g.ConfigRevision
		hold.Kind = kind
		hold.Reason = restartHoldReason
		hold.Observable = observable
		if err := s.saveRestartHold(ctx, g.ID, *hold); err != nil {
			return 0, nil, err
		}
	}

	operationStage(ctx, "gate.restart_window.hold", "gate_id", g.ID, "revision", g.ConfigRevision, "delivered_revision", delivered.Revision, "deadline", hold.Deadline, "active_connections", optIntValue(active), "threshold", optIntValue(threshold))(nil)
	return delivered.Revision, hold, nil
}

func (s *Server) heartbeatConfigRevision(ctx context.Context, g *ent.Gate) int64 {
	rev, _, err := s.deliverableRevision(ctx, g)
	if err != nil {
		slog.WarnContext(ctx, "restart window check failed in heartbeat", "operation", "gate.restart_window.check", "gate_id", g.ID, "error", err)
		return g.ConfigRevision
	}
	return rev
}

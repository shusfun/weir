package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

var errRestartWindowNotPending = errors.New("restart window not pending")

type restartWindowHTTPError struct {
	status int
	code   string
	err    error
}

func (e *restartWindowHTTPError) Error() string { return e.err.Error() }
func (e *restartWindowHTTPError) Unwrap() error { return e.err }

type gateRestartWindowViewData struct {
	Revision          int64  `json:"revision"`
	Since             string `json:"since"`
	ETA               string `json:"eta"`
	Reason            string `json:"reason"`
	ActiveConnections *int   `json:"active_connections"`
	Threshold         *int   `json:"threshold"`
}

func (s *Server) restartWindowViews(ctx context.Context, gates []*ent.Gate) map[int]*gateRestartWindowViewData {
	out := map[int]*gateRestartWindowViewData{}
	if s == nil || s.Store == nil || len(gates) == 0 {
		return out
	}
	pending := make([]*ent.Gate, 0, len(gates))
	keys := make([]string, 0, len(gates))
	for _, g := range gates {
		if g == nil || g.AppliedRevision >= g.ConfigRevision {
			continue
		}
		pending = append(pending, g)
		keys = append(keys, restartHoldKey(g.ID))
	}
	if len(pending) == 0 {
		return out
	}
	rawByKey, err := s.Store.KV.MGet(ctx, keys...)
	if err != nil {
		slog.WarnContext(ctx, "restart window holds unreadable", "operation", "gate.restart_window.view", "error", err)
		return out
	}
	holds := make(map[int]*restartHold, len(rawByKey))
	for _, g := range pending {
		raw, ok := rawByKey[restartHoldKey(g.ID)]
		if !ok || raw == "" {
			s.restartWindows().setHold(g.ID, false)
			continue
		}
		var h restartHold
		if err := json.Unmarshal([]byte(raw), &h); err != nil { // json-err-tolerated: skip unreadable restart hold entry while rendering remaining gates
			slog.WarnContext(ctx, "restart window hold unreadable", "operation", "gate.restart_window.view", "gate_id", g.ID, "error", sanitizeReasonError(err))
			continue
		}
		s.restartWindows().setHold(g.ID, true)
		holds[g.ID] = &h
	}
	if len(holds) == 0 {
		return out
	}
	settings, sErr := s.readRestartWindowSettings(ctx)
	if sErr != nil {
		slog.WarnContext(ctx, "restart window settings unreadable", "operation", "gate.restart_window.view", "error", sErr)
	}
	now := time.Now().UTC()
	for _, g := range pending {
		hold := holds[g.ID]
		if hold == nil {
			continue
		}
		active, minLastHour := s.activeConnSnapshot(g.ID, now)
		eta := hold.Deadline
		var threshold *int
		if sErr == nil {
			eta = effectiveHoldDeadline(*hold, settings)
			threshold = resolveRestartThreshold(settings, minLastHour)
		}
		out[g.ID] = &gateRestartWindowViewData{
			Revision:          hold.Revision,
			Since:             hold.Since.UTC().Format(time.RFC3339),
			ETA:               eta.UTC().Format(time.RFC3339),
			Reason:            hold.Reason,
			ActiveConnections: active,
			Threshold:         threshold,
		}
	}
	return out
}

func (s *Server) getRestartWindowSettings(c *gin.Context) {
	cfg, err := s.readRestartWindowSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "restart_window_unavailable", err)
		return
	}
	c.JSON(200, cfg)
}

func (s *Server) putRestartWindowSettings(c *gin.Context) {
	var req restartWindowSettings
	if !bindWorker(c, &req, 4096) {
		return
	}
	if err := req.validate(); err != nil {
		failDetail(c, 400, "invalid_restart_window", err.Error(), nil)
		return
	}
	ctx := c.Request.Context()
	if err := s.saveRestartWindowSettings(ctx, req); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Select(gate.FieldID).All(ctx)
	if err != nil {
		operationStage(ctx, "restart_window.notify_gates")(err)
		s.audit(c, "gate.restart_window.settings", "system", "partial")
		failInternal(c, 503, "restart_window_notify_failed", err)
		return
	}
	s.audit(c, "gate.restart_window.settings", "system", "ok")
	ids := make([]int, 0, len(gates))
	for _, g := range gates {
		ids = append(ids, g.ID)
	}
	s.notifyRevocations(ctx, ids)
	c.JSON(200, req)
}

type restartWindowApplyNowResponse struct {
	GateID   int   `json:"gate_id"`
	Revision int64 `json:"revision"`
	Released bool  `json:"released"`
}

func (s *Server) applyNowRestartWindow(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var releasedRev int64
	err := s.Store.Lock.Do(ctx, restartWindowLockKey(g.ID), func(ctx context.Context) error {
		hold, hasHold, err := s.loadRestartHold(ctx, g.ID)
		if err != nil {
			return &restartWindowHTTPError{status: 503, code: "restart_window_unavailable", err: err}
		}
		if !hasHold || hold == nil {
			return errRestartWindowNotPending
		}
		cur, err := s.Store.Ent.Gate.Get(ctx, g.ID)
		if err != nil {
			return &restartWindowHTTPError{status: 503, code: "restart_window_unavailable", err: err}
		}
		if err := s.saveRestartAllowRevision(ctx, g.ID, cur.ConfigRevision); err != nil {
			return &restartWindowHTTPError{status: 500, code: "save_failed", err: err}
		}
		if err := s.clearRestartHold(ctx, g.ID); err != nil {
			return &restartWindowHTTPError{status: 500, code: "save_failed", err: err}
		}
		releasedRev = cur.ConfigRevision
		return nil
	})
	if err != nil {
		if errors.Is(err, errRestartWindowNotPending) {
			failure(c, 409, "restart_window_not_pending")
			return
		}
		var rwErr *restartWindowHTTPError
		if errors.As(err, &rwErr) {
			failInternal(c, rwErr.status, rwErr.code, rwErr.err)
			return
		}
		failInternal(c, 503, "restart_window_unavailable", err)
		return
	}
	operationStage(ctx, "gate.restart_window.release", "gate_id", g.ID, "revision", releasedRev, "reason", "apply_now")(nil)
	s.audit(c, "gate.restart_window.apply_now", strconv.Itoa(g.ID), "ok")
	s.notifyRevocations(ctx, []int{g.ID})
	c.JSON(200, restartWindowApplyNowResponse{GateID: g.ID, Revision: releasedRev, Released: true})
}

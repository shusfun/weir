package center

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/clientproto"
)

const (
	clientDiagPrefix         = "client-diag:"
	clientDiagTTL            = 24 * time.Hour
	clientDiagExpireAfter    = 10 * time.Minute
	clientDiagResultMaxBytes = 64 << 10
)

type clientDiagnoseRecord struct {
	ID          string                      `json:"id"`
	Action      string                      `json:"action"`
	Line        string                      `json:"line,omitempty"`
	RequestedAt time.Time                   `json:"requested_at"`
	Status      string                      `json:"status"`
	Delivered   bool                        `json:"delivered"`
	Result      *clientproto.DiagnoseResult `json:"result"`
}

type clientDiagnoseView struct {
	ID          string                      `json:"id"`
	Action      string                      `json:"action"`
	Line        string                      `json:"line,omitempty"`
	RequestedAt time.Time                   `json:"requested_at"`
	Status      string                      `json:"status"`
	Result      *clientproto.DiagnoseResult `json:"result"`
}

func clientDiagKey(deviceID int) string {
	return clientDiagPrefix + itoa(deviceID)
}

// takeDiagnoseEvent returns a pending, undelivered diagnose push event for the device, or nil if none exists.
func (s *Server) takeDiagnoseEvent(ctx context.Context, deviceID int) (*clientproto.PushEvent, error) {
	key := clientDiagKey(deviceID)
	var event *clientproto.PushEvent
	err := s.Store.Lock.Do(ctx, key, func(ctx context.Context) error {
		raw, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		var rec clientDiagnoseRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return err
		}
		if rec.Status != "pending" || rec.Delivered {
			return nil
		}
		now := s.clientNow().UTC()
		ttl := rec.RequestedAt.Add(clientDiagTTL).Sub(now)
		if ttl <= 0 {
			return nil
		}
		rec.Delivered = true
		updated, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if err := s.Store.KV.Set(ctx, key, string(updated), ttl); err != nil {
			return err
		}
		action := clientproto.DiagnoseAction{
			ID:     rec.ID,
			Action: rec.Action,
			Line:   rec.Line,
		}
		event = &clientproto.PushEvent{
			Kind:     clientproto.PushDiagnose,
			Diagnose: &action,
			At:       now,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return event, nil
}

// clientDiagnoseView returns the device's latest diagnose view for detail responses, or nil when absent.
func (s *Server) clientDiagnoseView(ctx context.Context, deviceID int, now time.Time) (any, error) {
	raw, ok, err := s.Store.KV.Get(ctx, clientDiagKey(deviceID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	var rec clientDiagnoseRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, err
	}
	status := rec.Status
	if status == "pending" && now.UTC().Sub(rec.RequestedAt) > clientDiagExpireAfter {
		status = "expired"
	}
	return &clientDiagnoseView{
		ID:          rec.ID,
		Action:      rec.Action,
		Line:        rec.Line,
		RequestedAt: rec.RequestedAt,
		Status:      status,
		Result:      rec.Result,
	}, nil
}

func (s *Server) clientDiagnoseRoutes(device, auth *gin.RouterGroup) {
	auth.POST("/me/client-devices/:id/diagnose", s.createClientDiagnose)
	device.POST("/diagnose-result", s.submitClientDiagnoseResult)
}

func (s *Server) createClientDiagnose(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, http.StatusNotFound, "client_device_not_found")
		return
	}
	v := viewerOf(c)
	ctx := c.Request.Context()
	dev, err := s.Store.Ent.ClientDevice.Get(ctx, id)
	if ent.IsNotFound(err) || (err == nil && !v.admin && dev.UserID != v.uid) {
		failure(c, http.StatusNotFound, "client_device_not_found")
		return
	}
	if err != nil {
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
		return
	}

	var req struct {
		Action string `json:"action"`
		Line   string `json:"line"`
	}
	if !bind(c, &req) {
		return
	}
	action := clientproto.DiagnoseAction{
		ID:     randomToken(16),
		Action: strings.TrimSpace(req.Action),
		Line:   strings.TrimSpace(req.Line),
	}
	if err := action.Validate(); err != nil {
		failure(c, http.StatusBadRequest, "diagnose_not_allowed")
		return
	}
	if dev.RevokedAt != nil {
		failure(c, http.StatusConflict, "client_device_revoked")
		return
	}

	key := clientDiagKey(dev.ID)
	var marshalErr error
	err = s.Store.Lock.Do(ctx, key, func(ctx context.Context) error {
		now := s.clientNow().UTC()
		rec := clientDiagnoseRecord{
			ID:          action.ID,
			Action:      action.Action,
			Line:        action.Line,
			RequestedAt: now,
			Status:      "pending",
			Delivered:   false,
			Result:      nil,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			marshalErr = err
			return err
		}
		return s.Store.KV.Set(ctx, key, string(raw), clientDiagTTL)
	})
	if marshalErr != nil {
		failInternal(c, http.StatusInternalServerError, "create_failed", marshalErr)
		return
	}
	if err != nil {
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
		return
	}
	if err := s.wakeClientDevice(ctx, dev.ID); err != nil {
		slog.Warn("wake client device after diagnose", "device_id", dev.ID, "err", sanitizeReasonError(err))
	}
	s.audit(c, "client.device.diagnose", "client_device:"+itoa(dev.ID), "ok")
	c.JSON(http.StatusAccepted, gin.H{"id": action.ID})
}

func (s *Server) submitClientDiagnoseResult(c *gin.Context) {
	dev, _, _ := clientDeviceFrom(c)
	if dev == nil {
		failure(c, http.StatusUnauthorized, "client_auth_missing")
		return
	}
	res, err := clientproto.DecodeDiagnoseResult(http.MaxBytesReader(c.Writer, c.Request.Body, clientDiagResultMaxBytes))
	if err != nil {
		failure(c, http.StatusBadRequest, "diagnose_result_invalid")
		return
	}

	ctx := c.Request.Context()
	key := clientDiagKey(dev.ID)
	var failStatus int
	var failCode string
	lockErr := s.Store.Lock.Do(ctx, key, func(ctx context.Context) error {
		raw, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil {
			return err
		}
		if !ok {
			failStatus = http.StatusNotFound
			failCode = "diagnose_not_found"
			return nil
		}
		var rec clientDiagnoseRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return err
		}
		if rec.ID != res.ID {
			failStatus = http.StatusNotFound
			failCode = "diagnose_not_found"
			return nil
		}
		if rec.Action != res.Action {
			failStatus = http.StatusBadRequest
			failCode = "diagnose_result_invalid"
			return nil
		}
		now := s.clientNow().UTC()
		ttl := rec.RequestedAt.Add(clientDiagTTL).Sub(now)
		if ttl <= 0 {
			failStatus = http.StatusNotFound
			failCode = "diagnose_not_found"
			return nil
		}
		resCopy := res
		rec.Status = "done"
		rec.Delivered = true
		rec.Result = &resCopy
		updated, err := json.Marshal(rec)
		if err != nil {
			failStatus = http.StatusInternalServerError
			failCode = "create_failed"
			return err
		}
		return s.Store.KV.Set(ctx, key, string(updated), ttl)
	})
	if lockErr != nil {
		if failStatus == http.StatusInternalServerError {
			failInternal(c, failStatus, failCode, lockErr)
			return
		}
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", lockErr)
		return
	}
	if failStatus != 0 {
		failure(c, failStatus, failCode)
		return
	}
	c.Status(http.StatusNoContent)
}

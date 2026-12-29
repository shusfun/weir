package center

import (
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/selfupdate"
	"time"
)

// normalizeHostOperation 把重启前中断或已超时的宿主操作统一归一为 failed，避免状态端点继续返回卡死的进行中状态。
func normalizeHostOperation(st selfupdate.Status, now time.Time) selfupdate.Status {
	if !st.Stale(now) {
		return st
	}
	rebooted := st.RebootInterrupted()
	reason := st.StaleReason()
	st.State = "failed"
	st.Error = reason
	st.Progress = nil
	if st.Finished == nil {
		at := now
		if !rebooted && !st.Started.IsZero() {
			at = st.Started.Add(selfupdate.OperationTimeout)
		}
		st.Finished = &at
	}
	return st
}

func (s *Server) getHostOperation(c *gin.Context) {
	st, ok := selfupdate.ReadOperation(c.Param("operation"))
	if !ok {
		failure(c, 404, "host_operation_not_found")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, normalizeHostOperation(st, time.Now()))
}

func (s *Server) previewLayaPreparation(c *gin.Context) {
	if why := selfUpdateBlocker(); why != "" {
		failDetail(c, 409, "laya_preparation_unavailable", why, nil)
		return
	}
	p := localGatePreview{Actor: c.GetInt("user_id"), Role: selfupdate.LocalRole(), Expires: time.Now().Add(10 * time.Minute), Action: "prepare-laya"}
	id := randomHex(16)
	b, err := json.Marshal(p)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err := s.Store.KV.Set(c.Request.Context(), "host-preview:"+id, string(b), 10*time.Minute); err != nil {
		failInternal(c, 503, "save_failed", err)
		return
	}
	c.JSON(200, gin.H{"id": id, "expires_at": p.Expires})
}

func (s *Server) confirmLayaPreparation(c *gin.Context) {
	ctx := c.Request.Context()
	err := s.Store.Lock.Do(ctx, "host-operation:laya:"+c.Param("id"), func(ctx context.Context) error {
		raw, ok, err := s.Store.KV.Get(ctx, "host-preview:"+c.Param("id"))
		if err != nil {
			return err
		}
		var p localGatePreview
		if !ok {
			failure(c, 409, "host_preview_expired")
			return nil
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Actor != c.GetInt("user_id") || p.Action != "prepare-laya" || p.Role != selfupdate.LocalRole() || time.Now().After(p.Expires) {
			failure(c, 409, "host_preview_expired")
			return nil
		}
		id := "laya-" + c.Param("id")
		if st, ok := selfupdate.ReadOperation(id); ok {
			c.JSON(200, normalizeHostOperation(st, time.Now()))
			return nil
		}
		if err = selfupdate.WriteRequest(selfupdate.Request{ID: id, Action: p.Action, TraceID: taskTrace(ctx)}); err != nil {
			return err
		}
		s.audit(c, "laya.prepare", "center", "queued")
		c.JSON(202, gin.H{"id": id, "state": "queued"})
		return nil
	})
	if err != nil {
		failInternal(c, 409, "host_operation_busy", err)
	}
}

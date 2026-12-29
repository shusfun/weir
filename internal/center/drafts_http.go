package center

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

func (s *Server) loadDraftOrRespond(c *gin.Context, id string) (*Draft, bool) {
	d, err := s.loadDraft(c.Request.Context(), id)
	if err == nil {
		return d, true
	}
	if errors.Is(err, errInvalidDraftOrigin) {
		failDetail(c, 422, "invalid_draft_origin", "草稿来源无效或已失效，请重新生成", nil)
		return nil, false
	}
	if errors.Is(err, errDraftNotFound) {
		failure(c, 404, "draft_not_found")
		return nil, false
	}
	failInternal(c, 503, "draft_unavailable", err)
	return nil, false
}

func (s *Server) listDrafts(c *gin.Context) {
	list, unreadable, err := s.pendingDrafts(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	}
	if list == nil {
		list = []*Draft{}
	}
	status, gateID := c.Query("ops_status"), 0
	if raw := c.Query("gate_id"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			failure(c, 400, "invalid_query")
			return
		}
		gateID = v
	}
	if status != "" || gateID > 0 {
		filtered := make([]*Draft, 0, len(list))
		for _, d := range list {
			if status != "" && d.OpsStatus != status {
				continue
			}
			if gateID > 0 && d.GateID != gateID {
				continue
			}
			filtered = append(filtered, d)
		}
		list = filtered
	}
	for _, d := range list {
		d.Impact = s.computeDraftImpact(d)
	}
	resp := gin.H{"drafts": list}
	if unreadable > 0 {
		resp["unreadable_count"] = unreadable
	}
	c.JSON(200, resp)
}

func (s *Server) getDraft(c *gin.Context) {
	d, ok := s.loadDraftOrRespond(c, c.Param("id"))
	if !ok {
		return
	}
	d.Impact = s.computeDraftImpact(d)
	c.JSON(200, d)
}

func (s *Server) discardDraft(c *gin.Context) {
	ctx := c.Request.Context()
	d, ok := s.loadDraftOrRespond(c, c.Param("id"))
	if !ok {
		return
	}
	if _, applying, err := s.Store.KV.Get(ctx, draftApplying+d.ID); err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	} else if applying {
		failDetail(c, 409, "draft_applying", "这份草稿正在执行，结束后会提示结果", nil)
		return
	}
	if err := s.Store.KV.Del(ctx, draftPrefix+d.ID); err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	}
	s.notifyConsole("drafts", "")
	s.markOpsRecord(ctx, d, "discarded", "管理员放弃了草稿")
	for _, st := range d.Steps {
		if st.Action == "defense.block" {
			s.markEvent(ctx, intArg(st.Args, "event_id"), "dismissed", "")
		}
	}
	s.audit(c, "ai.discard", d.Kind+":"+d.ID, "ok")
	s.recordDraft(ctx, d, draftDiscarded, "", nil, nil)
	c.Status(204)
}

// applyDraft 只接受已通过试运行且 origin 合法的草稿，按拓扑顺序执行。
func (s *Server) applyDraft(c *gin.Context) {
	d, ok := s.loadDraftOrRespond(c, c.Param("id"))
	if !ok {
		return
	}
	if err := canApplyDraft(d); err != nil {
		if errors.Is(err, errInvalidDraftOrigin) {
			failDetail(c, 422, "invalid_draft_origin", "草稿来源无效或已失效，请重新生成", nil)
			return
		}
		failure(c, 409, "draft_not_passed")
		return
	}
	// 确认在后台任务里执行，可能要几分钟：期间同一份草稿不能再确认一次（如刷新页面后确认窗又弹出来）
	key := draftApplying + d.ID
	applied, err := s.Store.KV.SetNX(c.Request.Context(), key, "1", 30*time.Minute)
	if err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	}
	if !applied {
		failDetail(c, 409, "draft_applying", "这份草稿正在执行，结束后会提示结果", nil)
		return
	}
	defer s.releaseDraftApplying(c.Request.Context(), d.ID, key)
	s.notifyConsole("drafts", "")
	s.applyActionDraft(c, d)
}

func (s *Server) releaseDraftApplying(ctx context.Context, draftID, key string) {
	cleanup := context.WithoutCancel(ctx)
	if err := s.Store.KV.Del(cleanup, key); err != nil {
		slog.WarnContext(cleanup, "release draft applying mark failed", "draft_id", draftID, "err", sanitizeReasonError(err))
		s.tasks.note("draft-lock-release", err)
		return
	}
	s.tasks.note("draft-lock-release", nil)
}

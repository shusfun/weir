package center

// 本文件注册订阅快照的 HTTP 路由：列出快照、恢复为覆盖与取消覆盖（本人与管理员两套入口）。

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/subsnapshot"
)

func (s *Server) subSnapshotRoutes(auth, admin *gin.RouterGroup) {
	auth.GET("/me/subscription/snapshots", func(c *gin.Context) { s.listSubSnapshots(c, false) })
	auth.POST("/me/subscription/snapshots/:sid/restore", func(c *gin.Context) { s.restoreSubSnapshotHandler(c, false) })
	auth.DELETE("/me/subscription/override", func(c *gin.Context) { s.clearSubOverrideHandler(c, false) })
	admin.GET("/users/:uid/subscription/snapshots", func(c *gin.Context) { s.listSubSnapshots(c, true) })
	admin.POST("/users/:uid/subscription/snapshots/:sid/restore", func(c *gin.Context) { s.restoreSubSnapshotHandler(c, true) })
	admin.DELETE("/users/:uid/subscription/override", func(c *gin.Context) { s.clearSubOverrideHandler(c, true) })
}

func (s *Server) snapshotSubject(c *gin.Context, admin bool) (*ent.User, bool) {
	actor := c.MustGet("account").(*ent.User)
	if !admin {
		return actor, true
	}
	id, err := strconv.Atoi(c.Param("uid"))
	if err != nil || id <= 0 {
		failDetail(c, 400, "invalid_user", "无效的用户编号", nil)
		return nil, false
	}
	u, err := s.Store.Ent.User.Get(c.Request.Context(), id)
	if ent.IsNotFound(err) {
		failDetail(c, 404, "user_not_found", "用户不存在", nil)
		return nil, false
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return nil, false
	}
	return u, true
}

func (s *Server) listSubSnapshots(c *gin.Context, admin bool) {
	u, ok := s.snapshotSubject(c, admin)
	if !ok {
		return
	}
	rows, err := s.Store.Ent.SubSnapshot.Query().
		Where(subsnapshot.UserIDEQ(u.ID)).
		Order(ent.Desc(subsnapshot.FieldCreatedAt), ent.Desc(subsnapshot.FieldID)).
		All(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, gin.H{
			"id":          row.ID,
			"created_at":  row.CreatedAt,
			"override":    row.OverrideAt != nil,
			"override_at": row.OverrideAt,
		})
	}
	c.JSON(200, gin.H{"items": items})
}

func (s *Server) restoreSubSnapshotHandler(c *gin.Context, admin bool) {
	u, ok := s.snapshotSubject(c, admin)
	if !ok {
		return
	}
	sid, err := strconv.Atoi(c.Param("sid"))
	if err != nil || sid <= 0 {
		failDetail(c, 400, "invalid_snapshot", "无效的快照编号", nil)
		return
	}
	actorID := c.GetInt("user_id")
	if err := s.restoreSubSnapshot(c.Request.Context(), actorID, u.ID, sid); err != nil {
		switch {
		case errors.Is(err, errSubSnapshotNotFound):
			failDetail(c, 404, "snapshot_not_found", "快照不存在", nil)
		case errors.Is(err, errSubSnapshotForbidden):
			failDetail(c, 403, "snapshot_forbidden", "无权操作该快照", nil)
		case errors.Is(err, errSubSnapshotInvalid):
			failDetail(c, 422, "snapshot_invalid", "快照内容无效或已损坏", nil)
		default:
			failInternal(c, 500, "update_failed", err)
		}
		return
	}
	s.audit(c, "subscription.snapshot.restore", "user:"+itoa(u.ID), "ok")
	c.JSON(200, gin.H{"ok": true, "snapshot_id": sid, "override": true})
}

func (s *Server) clearSubOverrideHandler(c *gin.Context, admin bool) {
	u, ok := s.snapshotSubject(c, admin)
	if !ok {
		return
	}
	if err := s.clearSubOverride(c.Request.Context(), u.ID, "manual"); err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	s.audit(c, "subscription.snapshot.cancel", "user:"+itoa(u.ID), "ok")
	c.JSON(200, gin.H{"ok": true, "override": false})
}

func (s *Server) failClearSubOverride(c *gin.Context, err error) {
	if err != nil {
		_ = c.Error(err)
	}
	failDetail(c, 500, "sub_override_clear_failed", "配置已保存，但取消订阅快照覆盖失败，请稍后手动取消覆盖", nil)
}

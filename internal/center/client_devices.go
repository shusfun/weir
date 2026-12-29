package center

import (
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientdevice"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
)

type clientOperatorView struct {
	ASN int64  `json:"asn"`
	Org string `json:"org"`
}

type clientPushView struct {
	LastPushAt   *time.Time `json:"last_push_at"`
	LastPullAt   *time.Time `json:"last_pull_at"`
	PulledDigest *string    `json:"pulled_digest"`
	CenterDigest *string    `json:"center_digest"`
	Behind       *bool      `json:"behind"`
}

type clientDeviceView struct {
	ID         int                 `json:"id"`
	Name       string              `json:"name"`
	Platform   string              `json:"platform"`
	Format     *string             `json:"format"`
	UserID     *int                `json:"user_id,omitempty"`
	UserName   *string             `json:"user_name,omitempty"`
	LinkID     int                 `json:"link_id"`
	LinkName   string              `json:"link_name"`
	CreatedAt  time.Time           `json:"created_at"`
	RevokedAt  *time.Time          `json:"revoked_at"`
	Online     bool                `json:"online"`
	LastSeenAt *time.Time          `json:"last_seen_at"`
	Operator   *clientOperatorView `json:"operator"`
	Push       clientPushView      `json:"push"`
}

type clientDeviceDetailView struct {
	clientDeviceView
	Diagnose any `json:"diagnose"`
}

func nonEmptyStringPtr(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func (s *Server) buildClientDeviceView(dev *ent.ClientDevice, linkName, userName string, includeUser bool) clientDeviceView {
	var op *clientOperatorView
	if dev.LastAsn != nil && *dev.LastAsn > 0 {
		op = &clientOperatorView{ASN: *dev.LastAsn, Org: dev.LastOrg}
	}
	var behind *bool
	if dev.CenterDigest != "" && dev.DeliveredDigest != "" {
		b := dev.CenterDigest != dev.DeliveredDigest
		behind = &b
	}
	view := clientDeviceView{
		ID:         dev.ID,
		Name:       dev.Name,
		Platform:   dev.Platform,
		Format:     nonEmptyStringPtr(dev.Format),
		LinkID:     dev.LinkID,
		LinkName:   linkName,
		CreatedAt:  dev.CreatedAt,
		RevokedAt:  dev.RevokedAt,
		Online:     s.client.isOnline(dev.ID),
		LastSeenAt: dev.LastSeenAt,
		Operator:   op,
		Push: clientPushView{
			LastPushAt:   dev.PushedAt,
			LastPullAt:   dev.DeliveredAt,
			PulledDigest: nonEmptyStringPtr(dev.DeliveredDigest),
			CenterDigest: nonEmptyStringPtr(dev.CenterDigest),
			Behind:       behind,
		},
	}
	if includeUser {
		uid := dev.UserID
		uname := userName
		view.UserID = &uid
		view.UserName = &uname
	}
	return view
}

func (s *Server) listClientDevices(c *gin.Context) {
	v := viewerOf(c)
	ctx := c.Request.Context()
	q := s.Store.Ent.ClientDevice.Query().Order(ent.Desc(clientdevice.FieldID))
	if !v.admin {
		q.Where(clientdevice.UserIDEQ(v.uid))
	} else if c.Query("all") == "1" {
		// Return all users' devices.
	} else if raw := strings.TrimSpace(c.Query("user")); raw != "" {
		uid, err := strconv.Atoi(raw)
		if err != nil || uid <= 0 {
			failure(c, 400, "invalid_request")
			return
		}
		q.Where(clientdevice.UserIDEQ(uid))
	} else {
		q.Where(clientdevice.UserIDEQ(v.uid))
	}
	devs, err := q.All(ctx)
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	linkIDs := make([]int, 0, len(devs))
	userIDs := make([]int, 0, len(devs))
	seenLinks := make(map[int]struct{}, len(devs))
	seenUsers := make(map[int]struct{}, len(devs))
	for _, d := range devs {
		if _, ok := seenLinks[d.LinkID]; !ok {
			seenLinks[d.LinkID] = struct{}{}
			linkIDs = append(linkIDs, d.LinkID)
		}
		if v.admin {
			if _, ok := seenUsers[d.UserID]; !ok {
				seenUsers[d.UserID] = struct{}{}
				userIDs = append(userIDs, d.UserID)
			}
		}
	}
	linkNames := make(map[int]string, len(linkIDs))
	if len(linkIDs) > 0 {
		links, err := s.Store.Ent.Link.Query().Where(link.IDIn(linkIDs...)).All(ctx)
		if err != nil {
			failInternal(c, 503, "client_unavailable", err)
			return
		}
		for _, l := range links {
			linkNames[l.ID] = l.Name
		}
	}
	userNames := make(map[int]string, len(userIDs))
	if v.admin && len(userIDs) > 0 {
		users, err := s.Store.Ent.User.Query().Where(user.IDIn(userIDs...)).All(ctx)
		if err != nil {
			failInternal(c, 503, "client_unavailable", err)
			return
		}
		for _, u := range users {
			userNames[u.ID] = firstNonEmpty(u.Name, u.Email)
		}
	}
	views := make([]clientDeviceView, 0, len(devs))
	for _, d := range devs {
		views = append(views, s.buildClientDeviceView(d, linkNames[d.LinkID], userNames[d.UserID], v.admin))
	}
	c.JSON(200, gin.H{"devices": views})
}

func (s *Server) getClientDevice(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 404, "client_device_not_found")
		return
	}
	v := viewerOf(c)
	ctx := c.Request.Context()
	dev, err := s.Store.Ent.ClientDevice.Get(ctx, id)
	if ent.IsNotFound(err) || (err == nil && !v.admin && dev.UserID != v.uid) {
		failure(c, 404, "client_device_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	var linkName, userName string
	if l, err := s.Store.Ent.Link.Get(ctx, dev.LinkID); err == nil {
		linkName = l.Name
	} else if !ent.IsNotFound(err) {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	if v.admin {
		if u, err := s.Store.Ent.User.Get(ctx, dev.UserID); err == nil {
			userName = firstNonEmpty(u.Name, u.Email)
		} else if !ent.IsNotFound(err) {
			failInternal(c, 503, "client_unavailable", err)
			return
		}
	}
	diag, err := s.clientDiagnoseView(ctx, dev.ID, s.clientNow())
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	c.JSON(200, clientDeviceDetailView{
		clientDeviceView: s.buildClientDeviceView(dev, linkName, userName, v.admin),
		Diagnose:         diag,
	})
}

func (s *Server) revokeClientDevice(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 404, "client_device_not_found")
		return
	}
	v := viewerOf(c)
	ctx := c.Request.Context()
	dev, err := s.Store.Ent.ClientDevice.Get(ctx, id)
	if ent.IsNotFound(err) || (err == nil && !v.admin && dev.UserID != v.uid) {
		failure(c, 404, "client_device_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	if dev.RevokedAt != nil {
		c.JSON(200, gin.H{"ok": true})
		return
	}
	if _, err := s.Store.Ent.ClientDevice.UpdateOneID(dev.ID).SetRevokedAt(s.clientNow().UTC()).Save(ctx); err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	if err := s.wakeClientDevice(ctx, dev.ID); err != nil {
		slog.Warn("wake client device after revoke", "device_id", dev.ID, "err", sanitizeReasonError(err))
	}
	s.audit(c, "client.device.revoke", "client_device:"+itoa(dev.ID), "ok")
	c.JSON(200, gin.H{"ok": true})
}

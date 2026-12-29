package center

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientdevice"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/clientproto"
)

func (s *Server) ensureSweepKick() chan struct{} {
	s.client.mu.Lock()
	defer s.client.mu.Unlock()
	if s.client.sweepKick == nil {
		s.client.sweepKick = make(chan struct{}, 1)
	}
	return s.client.sweepKick
}

func (s *Server) kickClientSweep() {
	s.client.mu.Lock()
	ch := s.client.sweepKick
	s.client.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *Server) ensureClientSweeper() {
	if s.Store == nil {
		return
	}
	kick := s.ensureSweepKick()
	s.client.sweepOnce.Do(func() {
		s.startBG(func(bg context.Context) {
			ticker := time.NewTicker(clientSweepInterval)
			defer ticker.Stop()
			for {
				select {
				case <-bg.Done():
					return
				case <-ticker.C:
				case <-kick:
				}
				if err := s.clientSweepOnce(bg, s.clientNow().UTC()); err != nil {
					slog.Warn("client push sweep", "err", redact(err.Error()))
				}
			}
		})
	})
}

func (s *Server) clientEvents(c *gin.Context) {
	dev, _, _ := clientDeviceFrom(c)

	ctx, done, ok := s.enterBG(c.Request.Context(), "client.events:"+itoa(dev.ID))
	if !ok {
		failure(c, 503, "client_unavailable")
		return
	}
	defer done()
	s.ensureClientSweeper()

	if !s.client.acquirePoll(dev.UserID, dev.ID) {
		failure(c, 429, "client_connections_exhausted")
		return
	}
	defer s.client.releasePoll(dev.UserID, dev.ID)

	// Subscribe before the first DB read so a wake published concurrently cannot be lost.
	wake, unsubscribe := s.Store.Notifications.Subscribe("client-device:" + itoa(dev.ID))
	defer unsubscribe()
	timer := time.NewTimer(s.client.getPollTimeout())
	defer timer.Stop()

	finishCanceled := func() {
		// 客户端主动断开时不写状态码；服务端关停取消时显式返回 503，避免 Gin 输出空 200。
		if c.Request.Context().Err() != nil {
			return
		}
		failure(c, 503, "client_unavailable")
	}

	for {
		cur, err := s.Store.Ent.ClientDevice.Get(ctx, dev.ID)
		if ent.IsNotFound(err) || (err == nil && cur.RevokedAt != nil) {
			failure(c, 401, "client_device_revoked")
			return
		}
		if err != nil {
			if ctx.Err() != nil {
				finishCanceled()
				return
			}
			failInternal(c, 503, "client_unavailable", err)
			return
		}
		var events []clientproto.PushEvent
		if cur.PushedDigest != "" && cur.PushedDigest != cur.DeliveredDigest {
			at := s.clientNow().UTC()
			if cur.PushedAt != nil {
				at = cur.PushedAt.UTC()
			}
			events = append(events, clientproto.PushEvent{
				Kind:   clientproto.PushConfigChanged,
				Digest: cur.PushedDigest,
				At:     at,
			})
		}
		diag, err := s.takeDiagnoseEvent(ctx, cur.ID)
		if err != nil {
			if ctx.Err() != nil {
				finishCanceled()
				return
			}
			failInternal(c, 503, "client_unavailable", err)
			return
		}
		if diag != nil {
			events = append(events, *diag)
		}
		if len(events) > 0 {
			c.JSON(200, clientproto.EventsReply{Events: events})
			return
		}
		if s.hooks.clientEventsWaiting != nil {
			s.hooks.clientEventsWaiting()
		}
		select {
		case <-ctx.Done():
			finishCanceled()
			return
		case <-timer.C:
			c.JSON(200, clientproto.EventsReply{Events: []clientproto.PushEvent{}})
			return
		case <-wake:
		}
	}
}

func (s *Server) clientSweepOnce(ctx context.Context, now time.Time) error {
	now = now.UTC()
	ids := s.client.onlineDeviceIDs(clientMaxSweepDevs)
	if len(ids) == 0 {
		return nil
	}
	devs, err := s.Store.Ent.ClientDevice.Query().
		Where(clientdevice.IDIn(ids...), clientdevice.RevokedAtIsNil()).
		All(ctx)
	if err != nil {
		return err
	}
	if len(devs) == 0 {
		return nil
	}

	linkIDs := make([]int, 0, len(devs))
	userIDs := make([]int, 0, len(devs))
	seenLinks := make(map[int]struct{}, len(devs))
	seenUsers := make(map[int]struct{}, len(devs))
	groups := make(map[clientDigestKey][]*ent.ClientDevice)
	groupOrder := make([]clientDigestKey, 0)
	for _, d := range devs {
		if d.Format == "" {
			continue
		}
		target, ok := clientFormatTarget(d.Format)
		if !ok {
			continue
		}
		key := clientDigestKey{linkID: d.LinkID, target: target}
		if _, exists := groups[key]; !exists {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], d)
		if _, ok := seenLinks[d.LinkID]; !ok {
			seenLinks[d.LinkID] = struct{}{}
			linkIDs = append(linkIDs, d.LinkID)
		}
		if _, ok := seenUsers[d.UserID]; !ok {
			seenUsers[d.UserID] = struct{}{}
			userIDs = append(userIDs, d.UserID)
		}
	}
	if len(groupOrder) == 0 {
		return nil
	}

	links, err := s.Store.Ent.Link.Query().Where(link.IDIn(linkIDs...)).All(ctx)
	if err != nil {
		return err
	}
	linkByID := make(map[int]*ent.Link, len(links))
	for _, l := range links {
		linkByID[l.ID] = l
	}
	users, err := s.Store.Ent.User.Query().Where(user.IDIn(userIDs...)).All(ctx)
	if err != nil {
		return err
	}
	userByID := make(map[int]*ent.User, len(users))
	for _, u := range users {
		userByID[u.ID] = u
	}

	var errs []error
	for _, key := range groupOrder {
		groupDevs := groups[key]
		l := linkByID[key.linkID]
		if l == nil || !l.Enabled {
			continue
		}
		u := userByID[l.UserID]
		if u == nil || !u.Enabled || windowState(u, l, now) != "active" {
			continue
		}
		finish := operationStage(ctx, "client.push.sweep", "link_id", key.linkID, "target", key.target)
		rendered, renderErr := s.renderClientConfig(ctx, u, l, key.target)
		finish(renderErr)
		if renderErr != nil {
			errs = append(errs, renderErr)
			continue
		}
		s.client.setDigest(key.linkID, key.target, rendered.digest, now)
		for _, dev := range groupDevs {
			if dev.DeliveredDigest != rendered.digest && dev.PushedDigest != rendered.digest {
				_, updErr := s.Store.Ent.ClientDevice.UpdateOneID(dev.ID).
					SetPushedDigest(rendered.digest).
					SetPushedAt(now).
					SetCenterDigest(rendered.digest).
					SetCenterDigestAt(now).
					Save(ctx)
				if updErr != nil {
					errs = append(errs, updErr)
					continue
				}
				if wakeErr := s.wakeClientDevice(ctx, dev.ID); wakeErr != nil {
					errs = append(errs, wakeErr)
				}
			} else if dev.DeliveredDigest == rendered.digest && (dev.CenterDigest != rendered.digest || (dev.PushedDigest != "" && dev.PushedDigest != rendered.digest)) {
				upd := s.Store.Ent.ClientDevice.UpdateOneID(dev.ID)
				if dev.CenterDigest != rendered.digest {
					upd.SetCenterDigest(rendered.digest).SetCenterDigestAt(now)
				}
				if dev.PushedDigest != "" && dev.PushedDigest != rendered.digest {
					upd.SetPushedDigest("")
				}
				if _, updErr := upd.Save(ctx); updErr != nil {
					errs = append(errs, updErr)
				}
			}
		}
	}
	return errors.Join(errs...)
}

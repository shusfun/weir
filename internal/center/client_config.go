package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/clientproto"
)

var (
	errClientNoNodes             = errors.New("subscription has no nodes")
	errClientSettingsUnavailable = errors.New("client settings unavailable")
	errClientFormatConversion    = errors.New("format conversion failed")
)

type clientRenderedConfig struct {
	body           []byte
	digest         string
	protectedHosts []clientproto.ProtectedHost
}

func (s *Server) clientConfigRoutes(device *gin.RouterGroup) {
	device.POST("/hello", s.clientHello)
	device.POST("/events", s.clientEvents)
}

func clientFormatTarget(format string) (string, bool) {
	switch format {
	case clientproto.FormatMihomo:
		return "clash", true
	case clientproto.FormatSingbox:
		return "singbox", true
	default:
		return "", false
	}
}

func decodeClientHello(r io.Reader) (clientproto.Hello, error) {
	var req clientproto.Hello
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return clientproto.Hello{}, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return clientproto.Hello{}, errors.New("trailing json content")
	}
	if err := req.Validate(); err != nil {
		return clientproto.Hello{}, err
	}
	return req, nil
}

// renderClientConfig renders a device subscription through the same plan and render path as serveSub
// without recording pull history, snapshots, edge offers, or link.last_used_at.
func (s *Server) renderClientConfig(ctx context.Context, u *ent.User, l *ent.Link, target string) (clientRenderedConfig, error) {
	entries, bucketID, err := s.linkEntriesWithBucket(ctx, u, l)
	if err != nil {
		return clientRenderedConfig{}, err
	}
	p, err := s.planEntries(ctx, u, entries, true)
	if err != nil {
		return clientRenderedConfig{}, err
	}
	p.BucketID = bucketID
	if len(p.Entries) == 0 {
		return clientRenderedConfig{}, errClientNoNodes
	}
	origin, err := s.centerOriginChecked(ctx)
	if err != nil {
		return clientRenderedConfig{}, fmt.Errorf("%w: %w", errClientSettingsUnavailable, err)
	}
	if origin == "" {
		return clientRenderedConfig{}, fmt.Errorf("%w: center origin not configured", errClientSettingsUnavailable)
	}
	body, _, _, err := s.renderSubscriptionWithParams(ctx, origin, "", u, l, p, target)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			return clientRenderedConfig{}, fmt.Errorf("%w: %w", errClientSettingsUnavailable, err)
		}
		return clientRenderedConfig{}, fmt.Errorf("%w: %w", errClientFormatConversion, err)
	}
	rawHosts, err := s.protectedHosts(ctx, origin)
	if err != nil {
		return clientRenderedConfig{}, fmt.Errorf("%w: %w", errClientSettingsUnavailable, err)
	}
	hosts := make([]clientproto.ProtectedHost, len(rawHosts))
	for i, h := range rawHosts {
		hosts[i] = clientproto.ProtectedHost{Host: h.Host, Source: h.Source}
	}
	return clientRenderedConfig{
		body:           body,
		digest:         subContentDigest(target, body),
		protectedHosts: hosts,
	}, nil
}

func (s *Server) clientHello(c *gin.Context) {
	dev, l, u := clientDeviceFrom(c)
	req, err := decodeClientHello(c.Request.Body)
	if err != nil {
		failure(c, 400, "invalid_hello")
		return
	}
	target, ok := clientFormatTarget(req.Format)
	if !ok {
		failure(c, 400, "invalid_hello")
		return
	}
	now := s.clientNow().UTC()
	if req.Digest != "" {
		if cached, hit := s.client.getDigest(l.ID, target, now); hit && cached == req.Digest {
			c.JSON(200, clientproto.HelloReply{
				Protocol:         clientproto.Protocol,
				Changed:          false,
				PollAfterSeconds: clientPollInterval,
			})
			return
		}
	}

	ctx := c.Request.Context()
	finish := operationStage(ctx, "client.hello.render", "device_id", dev.ID, "link_id", l.ID, "target", target)
	planCtx := withSubscriptionClientIP(ctx, c.ClientIP())
	rendered, renderErr := s.renderClientConfig(planCtx, u, l, target)
	finish(renderErr)
	if renderErr != nil {
		switch {
		case errors.Is(renderErr, errClientNoNodes):
			failDetail(c, 422, "subscription_no_nodes", "没有可输出的代理节点", nil)
		case errors.Is(renderErr, errClientSettingsUnavailable), errors.Is(renderErr, errProtectedHostsUnavailable):
			failInternal(c, 503, "settings_unavailable", renderErr)
		case errors.Is(renderErr, errClientFormatConversion):
			failDetail(c, 422, "format_conversion_failed", renderErr.Error(), nil)
		default:
			failInternal(c, 503, "subscription_unavailable", renderErr)
		}
		return
	}

	s.client.setDigest(l.ID, target, rendered.digest, now)
	if req.Digest != "" && rendered.digest == req.Digest {
		c.JSON(200, clientproto.HelloReply{
			Protocol:         clientproto.Protocol,
			Changed:          false,
			PollAfterSeconds: clientPollInterval,
		})
		return
	}

	needUpdate := dev.DeliveredDigest != rendered.digest || dev.Format != req.Format || dev.CenterDigest != rendered.digest
	if needUpdate {
		upd := s.Store.Ent.ClientDevice.UpdateOneID(dev.ID)
		if dev.DeliveredDigest != rendered.digest {
			upd.SetDeliveredDigest(rendered.digest).SetDeliveredAt(now)
		}
		if dev.Format != req.Format {
			upd.SetFormat(req.Format)
		}
		if dev.CenterDigest != rendered.digest {
			upd.SetCenterDigest(rendered.digest).SetCenterDigestAt(now)
		}
		if _, err := upd.Save(ctx); err != nil {
			failInternal(c, 503, "client_unavailable", err)
			return
		}
	}

	c.JSON(200, clientproto.HelloReply{
		Protocol: clientproto.Protocol,
		Changed:  true,
		Config: &clientproto.ConfigEnvelope{
			Version:        clientproto.Protocol,
			Digest:         rendered.digest,
			Format:         req.Format,
			ProtectedHosts: rendered.protectedHosts,
			Body:           string(rendered.body),
		},
		PollAfterSeconds: clientPollInterval,
	})
}

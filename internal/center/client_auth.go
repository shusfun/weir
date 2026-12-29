package center

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/clientproto"
)

const (
	clientPairPrefix    = "client-pair:"
	clientPairTTL       = 10 * time.Minute
	clientTouchInterval = 10 * time.Minute
	clientMaxBodyBytes  = 1 << 20
)

type clientPairInvite struct {
	UserID    int   `json:"user_id"`
	LinkID    int   `json:"link_id"`
	ExpiresAt int64 `json:"expires_at,omitempty"`
}

func (s *Server) createClientPairCode(c *gin.Context) {
	var req struct {
		LinkID int `json:"link_id"`
	}
	if !bind(c, &req) {
		return
	}
	if req.LinkID <= 0 {
		failure(c, 400, "invalid_request")
		return
	}
	v := viewerOf(c)
	ctx := c.Request.Context()
	l, err := s.Store.Ent.Link.Get(ctx, req.LinkID)
	if ent.IsNotFound(err) || (err == nil && l.UserID != v.uid) {
		failure(c, 404, "link_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	code := randomToken(32)
	expiresAt := s.clientNow().UTC().Add(clientPairTTL)
	raw, err := json.Marshal(clientPairInvite{
		UserID:    v.uid,
		LinkID:    l.ID,
		ExpiresAt: expiresAt.UnixNano(),
	})
	if err != nil {
		failInternal(c, 500, "create_failed", err)
		return
	}
	if err := s.Store.KV.Set(ctx, clientPairPrefix+digest(code), string(raw), clientPairTTL); err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	c.JSON(201, gin.H{
		"code":       code,
		"expires_at": expiresAt.Format(time.RFC3339),
		"link_id":    l.ID,
	})
}

func (s *Server) checkClientLinkActive(ctx context.Context, userID, linkID int, now time.Time) (*ent.Link, *ent.User, string, error) {
	l, err := s.Store.Ent.Link.Get(ctx, linkID)
	if ent.IsNotFound(err) {
		return nil, nil, "disabled", nil
	}
	if err != nil {
		return nil, nil, "", err
	}
	if l.UserID != userID || !l.Enabled {
		return l, nil, "disabled", nil
	}
	u, err := s.Store.Ent.User.Get(ctx, userID)
	if ent.IsNotFound(err) {
		return l, nil, "disabled", nil
	}
	if err != nil {
		return nil, nil, "", err
	}
	if !u.Enabled {
		return l, u, "disabled", nil
	}
	return l, u, windowState(u, l, now), nil
}

func (s *Server) clientPair(c *gin.Context) {
	if !s.rate(c, "client-pair", 20) {
		return
	}
	var req clientproto.Pair
	if !bind(c, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		failure(c, 400, "invalid_device")
		return
	}
	// Verify proof of possession before consuming the one-time pair code so bad signatures do not burn it.
	pub, pubErr := base64.StdEncoding.DecodeString(req.PublicKey)
	sig, sigErr := base64.StdEncoding.DecodeString(req.Signature)
	if pubErr != nil || sigErr != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, clientproto.PairSigningString(req.Code, req.PublicKey), sig) {
		failure(c, 401, "signature_invalid")
		return
	}
	ctx := c.Request.Context()
	now := s.clientNow().UTC()
	raw, ok, err := s.Store.KV.GetDel(ctx, clientPairPrefix+digest(req.Code))
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	if !ok {
		s.securityEvent(c, "client-pair-rejected", "client", "warning")
		failure(c, 403, "pair_code_invalid")
		return
	}
	var inv clientPairInvite
	if err := json.Unmarshal([]byte(raw), &inv); err != nil || inv.UserID <= 0 || inv.LinkID <= 0 || (inv.ExpiresAt > 0 && !now.Before(time.Unix(0, inv.ExpiresAt))) {
		s.securityEvent(c, "client-pair-rejected", "client", "warning")
		failure(c, 403, "pair_code_invalid")
		return
	}
	finish := operationStage(ctx, "client.pair", "user_id", inv.UserID)
	var opErr error
	defer func() { finish(opErr) }()

	_, _, state, err := s.checkClientLinkActive(ctx, inv.UserID, inv.LinkID, now)
	if err != nil {
		opErr = err
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	if state != "active" {
		opErr = errors.New("subscription_" + state)
		failure(c, 403, "subscription_"+state)
		return
	}
	dev, err := s.Store.Ent.ClientDevice.Create().
		SetUserID(inv.UserID).
		SetLinkID(inv.LinkID).
		SetPublicKey(req.PublicKey).
		SetName(strings.TrimSpace(req.Name)).
		SetPlatform(req.Platform).
		SetCreatedAt(now).
		Save(ctx)
	if err != nil {
		opErr = err
		if ent.IsConstraintError(err) {
			failure(c, 409, "device_already_registered")
			return
		}
		failInternal(c, 500, "create_failed", err)
		return
	}
	s.audit(c, "client.device.pair", "client_device:"+itoa(dev.ID), "ok")
	c.JSON(201, clientproto.PairResult{DeviceID: int64(dev.ID)})
}

func (s *Server) clientDeviceAuth(c *gin.Context) {
	devHdr := c.GetHeader(clientproto.HeaderDevice)
	tsHdr := c.GetHeader(clientproto.HeaderTimestamp)
	nonce := c.GetHeader(clientproto.HeaderNonce)
	sigHdr := c.GetHeader(clientproto.HeaderSignature)
	if devHdr == "" || tsHdr == "" || nonce == "" || sigHdr == "" {
		failure(c, 401, "client_auth_missing")
		return
	}
	now := s.clientNow().UTC()
	ts, err := strconv.ParseInt(tsHdr, 10, 64)
	if err != nil || ts < now.Unix()-clientproto.MaxClockSkew || ts > now.Unix()+clientproto.MaxClockSkew {
		failure(c, 401, "client_clock_skew")
		return
	}
	deviceID, err := strconv.ParseInt(devHdr, 10, 64)
	if err != nil || deviceID <= 0 || deviceID > math.MaxInt || !clientproto.ValidNonce(nonce) {
		failure(c, 401, "signature_invalid")
		return
	}
	sig, err := base64.StdEncoding.DecodeString(sigHdr)
	if err != nil || len(sig) != ed25519.SignatureSize || strings.ContainsAny(sigHdr, " \t\r\n") {
		failure(c, 401, "signature_invalid")
		return
	}
	var body []byte
	if c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, clientMaxBodyBytes)
		body, err = c.GetRawData()
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				failure(c, 413, "request_too_large")
				return
			}
			failure(c, 400, "invalid_request")
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
	}

	ctx := c.Request.Context()
	dev, err := s.Store.Ent.ClientDevice.Get(ctx, int(deviceID))
	if ent.IsNotFound(err) {
		failure(c, 401, "signature_invalid")
		return
	}
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	pub, err := base64.StdEncoding.DecodeString(dev.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		failure(c, 401, "signature_invalid")
		return
	}
	msg := clientproto.RequestSigningString(c.Request.Method, c.Request.URL.Path, deviceID, ts, nonce, body)
	if !ed25519.Verify(pub, msg, sig) {
		failure(c, 401, "signature_invalid")
		return
	}
	if dev.RevokedAt != nil {
		failure(c, 401, "client_device_revoked")
		return
	}
	// Record nonce only after signature verification passes so unauthenticated traffic cannot poison the cache.
	if s.client.seen(deviceID, nonce, now) {
		failure(c, 401, "client_nonce_replayed")
		return
	}
	l, u, state, err := s.checkClientLinkActive(ctx, dev.UserID, dev.LinkID, now)
	if err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	if l == nil {
		failure(c, 401, "client_device_revoked")
		return
	}
	if state != "active" {
		failure(c, 403, "subscription_"+state)
		return
	}
	if err := s.touchClientDevice(ctx, dev, c.ClientIP(), now); err != nil {
		failInternal(c, 503, "client_unavailable", err)
		return
	}
	c.Set("client_device", dev)
	c.Set("client_link", l)
	c.Set("client_user", u)
	c.Next()
}

func clientDeviceFrom(c *gin.Context) (*ent.ClientDevice, *ent.Link, *ent.User) {
	dev, _ := c.Get("client_device")
	l, _ := c.Get("client_link")
	u, _ := c.Get("client_user")
	cd, _ := dev.(*ent.ClientDevice)
	cl, _ := l.(*ent.Link)
	cu, _ := u.(*ent.User)
	return cd, cl, cu
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// touchClientDevice writes last_seen_at / last_asn / last_org only when last_seen_at is empty,
// at least 10 minutes old, or the resolved ASN/Org changed.
func (s *Server) touchClientDevice(ctx context.Context, dev *ent.ClientDevice, ip string, now time.Time) error {
	var (
		hasASN     bool
		asn        int64
		org        string
		asnChanged bool
	)
	if ip != "" {
		if loc, ok := s.geoDB().Lookup(ip); ok && loc.ASN > 0 {
			hasASN = true
			asn = int64(loc.ASN)
			org = truncateUTF8Bytes(loc.Org, 128)
			if dev.LastAsn == nil || *dev.LastAsn != asn || dev.LastOrg != org {
				asnChanged = true
			}
		}
	}
	seenStale := dev.LastSeenAt == nil || !now.Before(dev.LastSeenAt.Add(clientTouchInterval))
	if !seenStale && !asnChanged {
		return nil
	}
	upd := s.Store.Ent.ClientDevice.UpdateOneID(dev.ID).SetLastSeenAt(now.UTC())
	if hasASN {
		upd.SetLastAsn(asn).SetLastOrg(org)
	}
	updated, err := upd.Save(ctx)
	if err != nil {
		return err
	}
	*dev = *updated
	return nil
}

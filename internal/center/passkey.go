package center

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/passkey"
)

type passkeyUser struct {
	account     *ent.User
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(u.account.ID))
	return b
}
func (u passkeyUser) WebAuthnName() string                       { return u.account.Email }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.account.Email }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// webAuthn 的依赖方取当前访问域名；通行密钥与域名绑定，换域名需重新注册。
func (s *Server) webAuthn(r *http.Request) (*webauthn.WebAuthn, error) {
	origin := requestOrigin(r)
	u, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	return webauthn.New(&webauthn.Config{RPDisplayName: "Weir", RPID: u.Hostname(), RPOrigins: []string{origin}, AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired}})
}

func (s *Server) passUser(c *gin.Context, u *ent.User) (passkeyUser, error) {
	p := passkeyUser{account: u}
	items, err := s.Store.Ent.Passkey.Query().Where(passkey.UserIDEQ(u.ID)).All(c.Request.Context())
	if err != nil {
		return p, err
	}
	for _, item := range items {
		var credential webauthn.Credential
		if err := json.Unmarshal(item.Credential, &credential); err != nil {
			slog.ErrorContext(c.Request.Context(), "passkey credential decode failed", "user_id", u.ID, "passkey_id", item.ID, "err", sanitizeReasonError(err))
			return p, fmt.Errorf("passkey %d 凭据损坏，需重新登记: %w", item.ID, err)
		}
		p.credentials = append(p.credentials, credential)
	}
	return p, nil
}

type passSession struct {
	UserID int                  `json:"user_id"`
	Kind   string               `json:"kind"`
	Data   webauthn.SessionData `json:"data"`
}

func (s *Server) passkeyRoutes(ready, auth *gin.RouterGroup) {
	ready.POST("/auth/passkey/begin", s.passLoginBegin)
	ready.POST("/auth/passkey/finish", s.passLoginFinish)
	auth.POST("/security/passkey/begin", s.passRegisterBegin)
	auth.POST("/security/passkey/finish", s.passRegisterFinish)
	auth.GET("/security/passkeys", s.listPasskeys)
	auth.DELETE("/security/passkeys/:id", s.deletePasskey)
}

func (s *Server) passEnabled(c *gin.Context) bool {
	policy, ok := s.securityPolicy(c)
	if !ok {
		return false
	}
	if !policy.Passkey {
		failure(c, 403, "passkey_disabled")
		return false
	}
	return true
}

func (s *Server) savePassSession(c *gin.Context, id int, kind string, data *webauthn.SessionData, options any) {
	token := randomToken(32)
	b, err := json.Marshal(passSession{UserID: id, Kind: kind, Data: *data})
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err := s.Store.KV.Set(c.Request.Context(), "passkey:"+digest(token), string(b), 5*time.Minute); err != nil {
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"token": token, "options": options})
}

func (s *Server) consumePassSession(c *gin.Context, kind string) (passSession, bool) {
	var ses passSession
	raw, ok, err := s.Store.KV.GetDel(c.Request.Context(), "passkey:"+digest(c.GetHeader("X-Passkey-Token")))
	if err != nil {
		failInternal(c, 503, "session_unavailable", err)
		return ses, false
	}
	if !ok {
		failure(c, 401, "passkey_challenge_invalid")
		return ses, false
	}
	if err = json.Unmarshal([]byte(raw), &ses); err != nil || ses.Kind != kind {
		failure(c, 401, "passkey_challenge_invalid")
		return ses, false
	}
	return ses, true
}

func (s *Server) passLoginBegin(c *gin.Context) {
	if !s.rate(c, "passkey", 20) || !s.passEnabled(c) {
		return
	}
	wa, err := s.webAuthn(c.Request)
	if err != nil {
		failInternal(c, 500, "passkey_configuration_invalid", err)
		return
	}
	options, data, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		failure(c, 401, "passkey_unavailable")
		return
	}
	s.savePassSession(c, 0, "login", data, options)
}

func (s *Server) passLoginFinish(c *gin.Context) {
	if !s.rate(c, "passkey", 20) || !s.passEnabled(c) {
		return
	}
	ses, ok := s.consumePassSession(c, "login")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	wa, err := s.webAuthn(c.Request)
	if err != nil {
		failInternal(c, 500, "passkey_configuration_invalid", err)
		return
	}
	var u *ent.User
	var storeErr error
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	credential, err := wa.FinishDiscoverableLogin(func(rawID, handle []byte) (webauthn.User, error) {
		if len(handle) != 8 {
			return nil, errors.New("invalid passkey user handle")
		}
		key, err := s.Store.Ent.Passkey.Query().Where(passkey.CredentialIDEQ(digest(string(rawID)))).Only(ctx)
		if err != nil {
			if !ent.IsNotFound(err) {
				storeErr = err
			}
			return nil, errors.New("passkey unavailable")
		}
		account, err := s.Store.Ent.User.Get(ctx, key.UserID)
		if err != nil {
			if !ent.IsNotFound(err) {
				storeErr = err
			}
			return nil, errors.New("passkey unavailable")
		}
		if !account.Enabled {
			return nil, errors.New("passkey unavailable")
		}
		pu, err := s.passUser(c, account)
		if err != nil || !bytes.Equal(pu.WebAuthnID(), handle) {
			return nil, errors.New("passkey unavailable")
		}
		u = account
		return pu, nil
	}, ses.Data, c.Request)
	if storeErr != nil {
		failInternal(c, 503, "session_unavailable", storeErr)
		return
	}
	if err != nil || u == nil {
		failure(c, 401, "passkey_verification_failed")
		return
	}
	b, err := json.Marshal(credential)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	// 写回签名计数等变化；凭据必须属于该用户。
	n, err := s.Store.Ent.Passkey.Update().Where(passkey.CredentialIDEQ(digest(string(credential.ID))), passkey.UserIDEQ(u.ID)).SetCredential(b).SetLastUsedAt(time.Now()).Save(ctx)
	if err != nil {
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	if n != 1 {
		failure(c, 401, "passkey_not_found")
		return
	}
	s.issueSession(c, u, true)
}

func (s *Server) passRegisterBegin(c *gin.Context) {
	if !s.passEnabled(c) {
		return
	}
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !bind(c, &req) || !s.reauth(c, req.Password, req.Code) {
		return
	}
	u := c.MustGet("account").(*ent.User)
	wa, err := s.webAuthn(c.Request)
	if err != nil {
		failInternal(c, 500, "passkey_configuration_invalid", err)
		return
	}
	pu, err := s.passUser(c, u)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	options, data, err := wa.BeginRegistration(pu, webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired))
	if err != nil {
		failure(c, 400, "passkey_registration_failed")
		return
	}
	s.savePassSession(c, u.ID, "register", data, options)
}

func (s *Server) passRegisterFinish(c *gin.Context) {
	if !s.passEnabled(c) {
		return
	}
	ses, ok := s.consumePassSession(c, "register")
	if !ok {
		return
	}
	if ses.UserID != c.GetInt("user_id") {
		failure(c, 403, "forbidden")
		return
	}
	u := c.MustGet("account").(*ent.User)
	wa, err := s.webAuthn(c.Request)
	if err != nil {
		failInternal(c, 500, "passkey_configuration_invalid", err)
		return
	}
	pu, err := s.passUser(c, u)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	credential, err := wa.FinishRegistration(pu, ses.Data, c.Request)
	if err != nil {
		failure(c, 400, "passkey_verification_failed")
		return
	}
	b, err := json.Marshal(credential)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if _, err = s.Store.Ent.Passkey.Create().SetUserID(u.ID).SetCredentialID(digest(string(credential.ID))).SetCredential(b).Save(c.Request.Context()); err != nil {
		if ent.IsConstraintError(err) {
			failure(c, 409, "passkey_already_exists")
			return
		}
		failInternal(c, 503, "save_failed", err)
		return
	}
	s.audit(c, "auth.passkey.enroll", fmt.Sprint(u.ID), "ok")
	c.JSON(201, gin.H{"created": true})
}

func (s *Server) listPasskeys(c *gin.Context) {
	items, err := s.Store.Ent.Passkey.Query().Where(passkey.UserIDEQ(c.GetInt("user_id"))).Order(ent.Asc(passkey.FieldID)).All(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, item := range items {
		out = append(out, gin.H{"id": item.ID, "name": item.Name, "created_at": item.CreatedAt, "last_used_at": item.LastUsedAt})
	}
	c.JSON(200, gin.H{"items": out})
}

func (s *Server) deletePasskey(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !bind(c, &req) || !s.reauth(c, req.Password, req.Code) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	uid := c.GetInt("user_id")
	if err != nil {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		failInternal(c, 503, "delete_failed", err)
		return
	}
	defer tx.Rollback()
	n, err := tx.Passkey.Delete().Where(passkey.IDEQ(id), passkey.UserIDEQ(uid)).Exec(ctx)
	if err != nil {
		failInternal(c, 503, "delete_failed", err)
		return
	}
	if n != 1 {
		failure(c, 404, "passkey_not_found")
		return
	}
	if _, err = tx.User.UpdateOneID(uid).SetSessionsValidAfter(time.Now().UTC()).Save(ctx); err != nil {
		failInternal(c, 503, "delete_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		failInternal(c, 503, "delete_failed", err)
		return
	}
	if err = s.revokeAll(ctx, uid); err != nil {
		slog.Warn("revoke sessions after passkey delete failed", "user_id", uid, "err", sanitizeReasonError(err))
	}
	s.audit(c, "auth.passkey.delete", "self", "ok")
	c.JSON(200, gin.H{"ok": true})
}

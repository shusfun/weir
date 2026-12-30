package center

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"github.com/shusfun/weir/internal/accountsecurity"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/recoverycode"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/user"
)

type entUser = ent.User

const (
	sessionCookie        = "weir_session"
	sessionTTL           = 30 * 24 * time.Hour
	sessionMaxTTL        = 90 * 24 * time.Hour
	sessionRenewInterval = 24 * time.Hour
)

// SecuritySettings 是登录安全策略；未保存时使用默认值（允许 TOTP 与通行密钥）。
type SecuritySettings struct {
	TOTP            bool `json:"totp_enabled"`
	Passkey         bool `json:"passkey_enabled"`
	RequireAdminMFA bool `json:"require_admin_mfa"`
	// Registration 自助注册（默认关闭）；EmailVerification 注册时须验证邮箱（需要邮件服务）。
	Registration      bool `json:"registration_enabled"`
	EmailVerification bool `json:"email_verification"`
}

func defaultSecurity() SecuritySettings { return SecuritySettings{TOTP: true, Passkey: true} }

// Session 存在 KV 的 session:<用户 ID>:<令牌摘要> 键下，按用户前缀即可列出或撤销。
type Session struct {
	UserID      int       `json:"user_id"`
	MFA         bool      `json:"mfa"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	LastRenewed time.Time `json:"last_renewed,omitempty"`
	IP          string    `json:"ip"`
}

var defaultNonexistentAccountHash, _ = bcrypt.GenerateFromPassword([]byte("weir-nonexistent-account"), bcrypt.DefaultCost)

func sessionPrefix(uid int) string            { return fmt.Sprintf("session:%d:", uid) }
func sessionKey(uid int, token string) string { return sessionPrefix(uid) + digest(token) }

// loadSecurityPolicy 读取登录安全策略；读取或解析失败时返回错误供调用方 fail-closed。
func (s *Server) loadSecurityPolicy(ctx context.Context) (SecuritySettings, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ("security")).Only(ctx)
	if ent.IsNotFound(err) {
		return defaultSecurity(), nil
	}
	if err != nil {
		return SecuritySettings{}, err
	}
	policy := defaultSecurity()
	if b, err := json.Marshal(row.Value); err != nil {
		return SecuritySettings{}, err
	} else if err = json.Unmarshal(b, &policy); err != nil {
		return SecuritySettings{}, err
	}
	return policy, nil
}

// 读取或解析失败时拒绝（503），不能把策略缺失当作「关闭 MFA」；客户端取消仅中止不记 503。
func (s *Server) securityPolicy(c *gin.Context) (SecuritySettings, bool) {
	if policy, err := s.loadSecurityPolicy(c.Request.Context()); err == nil {
		return policy, true
	} else if errors.Is(err, context.Canceled) && errors.Is(c.Request.Context().Err(), context.Canceled) {
		c.Abort()
	} else {
		failInternal(c, 503, "security_policy_unavailable", err)
	}
	return SecuritySettings{}, false
}

func (s *Server) rate(c *gin.Context, kind string, limit int64) bool {
	n, err := s.Store.KV.Incr(c.Request.Context(), "limit:"+kind+":"+digest(c.ClientIP()), 10*time.Minute)
	if err != nil {
		failInternal(c, 503, "rate_limit_unavailable", err)
		return false
	}
	if n > limit {
		if n == limit+1 {
			s.securityEvent(c, "rate-limit", kind, "warning")
		}
		failure(c, 429, "rate_limited")
		return false
	}
	return true
}

func (s *Server) rateUser(c *gin.Context, kind string, uid int, limit int64) bool {
	key := "limit:" + kind + ":" + strconv.Itoa(uid) + ":" + digest(c.ClientIP())
	n, err := s.Store.KV.Incr(c.Request.Context(), key, 10*time.Minute)
	if err != nil {
		failInternal(c, 503, "rate_limit_unavailable", err)
		return false
	}
	if n > limit {
		if n == limit+1 {
			s.securityEvent(c, "rate-limit", kind, "warning")
		}
		failure(c, 429, "rate_limited")
		return false
	}
	return true
}

// securityEvent 写入审计（action 以 security. 开头）；ObserveSecurity 据此生成安全事件交给判断模型与 dsh 研判。
func (s *Server) securityEvent(c *gin.Context, kind, scope, severity string) {
	s.audit(c, "security."+kind, scope, severity)
}

func failedLoginIPKey(c *gin.Context) string { return "failed-login:" + digest(c.ClientIP()) }

// failedLoginAccountKey 按邮箱计失败次数：换 IP 猜同一个账号也要过人机验证。只要求验证、不锁账号，免得别人故意输错把主人锁在门外。
func failedLoginAccountKey(email string) string { return "failed-login-account:" + digest(email) }

func (s *Server) failedLoginEvent(c *gin.Context, email string) bool {
	h, ok := s.humanService(c)
	if !ok {
		return false
	}
	accountThreshold := int64(h.Policy.LoginFailures)
	ipThreshold := int64(s.loginIPFailureThreshold(c.Request.Context(), c.ClientIP(), h.Policy.LoginFailures))
	n, err := s.Store.KV.Incr(c.Request.Context(), failedLoginIPKey(c), 10*time.Minute)
	if err == nil && email != "" {
		var m int64
		if m, err = s.Store.KV.Incr(c.Request.Context(), failedLoginAccountKey(email), 10*time.Minute); err == nil && m == accountThreshold && n < ipThreshold {
			s.securityEvent(c, "repeated-login-failure", "authentication", "warning")
		}
	}
	if err != nil {
		failInternal(c, 503, "human_verification_unavailable", err)
		return false
	}
	if n == ipThreshold {
		s.securityEvent(c, "repeated-login-failure", "authentication", "warning")
	}
	return true
}

func userView(u *ent.User) gin.H {
	weak := u.PasswordWeak != nil && *u.PasswordWeak
	weakReason := ""
	if weak {
		weakReason = u.PasswordWeakReason
	}
	return gin.H{
		"object_state": userObjectState(u),
		"id":           u.ID, "email": u.Email, "name": u.Name, "role": u.Role, "enabled": u.Enabled,
		"quota": u.Quota, "unlimited": u.Unlimited, "used": u.Used, "expires_at": u.ExpiresAt, "monthly_reset": u.MonthlyReset,
		"all_nodes": u.AllNodes, "allow_chain": u.AllowChain, "can_issue_codes": u.CodeIssuerDailyLimit > 0 && len(u.CodeIssuerPlanIds) > 0,
		"totp_enrolled": u.TotpSecret != "", "password_weak": weak, "password_weak_reason": weakReason,
		"email_verified": true, "created_at": u.CreatedAt,
	}
}

func (s *Server) publicSettings(c *gin.Context) {
	p, ok := s.securityPolicy(c)
	if !ok {
		return
	}
	_, smtp, _ := s.smtpSettings(c.Request.Context())
	allow := []string{}
	inviteRequired := false
	if p.Registration {
		view, err := s.effectiveAccountPolicy(c.Request.Context())
		if err != nil {
			failInternal(c, 503, "account_policy_unavailable", err)
			return
		}
		policy, err := accountsecurity.ParsePolicy(view.Effective)
		if err != nil {
			failInternal(c, 503, "account_policy_unavailable", err)
			return
		}
		allow = policy.Allow
		inviteRequired = policy.InviteRequired
	}
	required, ok := s.loginHumanRequired(c, "")
	if !ok {
		return
	}
	c.JSON(200, gin.H{"human_login_required": required, "registration_enabled": p.Registration, "invite_required": inviteRequired, "email_verification": p.EmailVerification && smtp, "registration_email_suffixes": allow, "password_reset": smtp, "totp_enabled": p.TOTP, "passkey_enabled": p.Passkey})
}

func (s *Server) storeSession(c *gin.Context, u *ent.User, mfa bool) error {
	token := randomToken(32)
	now := time.Now().UTC()
	b, err := json.Marshal(Session{UserID: u.ID, MFA: mfa, CreatedAt: now, ExpiresAt: now.Add(sessionTTL), LastRenewed: now, IP: c.ClientIP()})
	if err != nil {
		return err
	}
	if err := s.Store.KV.Set(c.Request.Context(), sessionKey(u.ID, token), string(b), sessionTTL); err != nil {
		return err
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(sessionCookie, fmt.Sprintf("%d.%s", u.ID, token), int(sessionTTL.Seconds()), "/", "", requestSecure(c.Request), true)
	c.Set("user_id", u.ID)
	return nil
}

func (s *Server) issueSession(c *gin.Context, u *ent.User, mfa bool) {
	if err := s.storeSession(c, u, mfa); err != nil {
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	s.audit(c, "auth.login", fmt.Sprint(u.ID), "ok")
	c.JSON(200, gin.H{"user": userView(u), "mfa": mfa})
}

func parseSessionCookie(v string) (int, string, bool) {
	id, token, ok := strings.Cut(v, ".")
	uid, err := strconv.Atoi(id)
	if !ok || err != nil || uid <= 0 || len(token) != 64 {
		return 0, "", false
	}
	return uid, token, true
}

func (s *Server) login(c *gin.Context) {
	if !s.rate(c, "login", 20) {
		return
	}
	var req struct {
		humanProof
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !bind(c, &req) {
		return
	}
	email, _ := accountsecurity.Mailbox(req.Email)
	required, ok := s.loginHumanRequired(c, email)
	if !ok {
		return
	}
	if req.Website != "" || required {
		if !s.verifyHuman(c, "login", req.humanProof) {
			return
		}
	}
	u, err := s.Store.Ent.User.Query().Where(user.EmailEQ(email)).Only(c.Request.Context())
	if err != nil && !ent.IsNotFound(err) {
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	hash := s.nonexistentAccountHashBytes()
	if err == nil {
		hash = []byte(u.PasswordHash)
	}
	passwordErr := bcrypt.CompareHashAndPassword(hash, []byte(req.Password))
	if err != nil || !u.Enabled || passwordErr != nil {
		s.audit(c, "auth.login", "", "denied")
		if !s.failedLoginEvent(c, email) {
			return
		}
		failure(c, 401, "invalid_credentials")
		return
	}
	if _, ok := s.securityPolicy(c); !ok {
		return
	}
	for _, key := range []string{failedLoginIPKey(c), failedLoginAccountKey(email)} {
		if _, _, err := s.Store.KV.GetDel(c.Request.Context(), key); err != nil {
			failInternal(c, 503, "human_verification_unavailable", err)
			return
		}
	}
	weak, weakReason := assessAccountPassword(req.Password, u.Email)
	if u.PasswordWeak == nil || *u.PasswordWeak != weak || u.PasswordWeakReason != weakReason {
		if _, err := s.Store.Ent.User.UpdateOneID(u.ID).SetPasswordWeak(weak).SetPasswordWeakReason(weakReason).Save(c.Request.Context()); err != nil {
			slog.Warn("save password strength failed", "user_id", u.ID, "error", err)
		} else {
			u.PasswordWeak = &weak
			u.PasswordWeakReason = weakReason
		}
	}
	if u.TotpSecret != "" {
		challenge := randomToken(32)
		if err = s.Store.KV.Set(c.Request.Context(), "mfa:"+digest(challenge), strconv.Itoa(u.ID), 5*time.Minute); err != nil {
			failInternal(c, 503, "session_unavailable", err)
			return
		}
		c.JSON(200, gin.H{"mfa_required": true, "challenge": challenge})
		return
	}
	s.issueSession(c, u, false)
}

// verifyTOTP 接受前后各一个时间片；同一时间片不可重放。也接受一次性恢复码。
func (s *Server) verifyTOTP(ctx context.Context, u *ent.User, code string) bool {
	if secret, err := s.Crypto.Decrypt(u.TotpSecret); err == nil {
		now := time.Now().Unix() / 30
		for _, step := range []int64{now - 1, now, now + 1} {
			if step <= u.TotpStep {
				continue
			}
			expected, err := totp.GenerateCodeCustom(secret, time.Unix(step*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
			if err == nil && subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
				n, e := s.Store.Ent.User.Update().Where(user.IDEQ(u.ID), user.TotpStepLT(step)).SetTotpStep(step).Save(ctx)
				return e == nil && n == 1
			}
		}
	}
	n, err := s.Store.Ent.RecoveryCode.Update().Where(recoverycode.UserIDEQ(u.ID), recoverycode.DigestEQ(digest(code)), recoverycode.UsedAtIsNil()).SetUsedAt(time.Now()).Save(ctx)
	return err == nil && n == 1
}

func (s *Server) completeMFA(c *gin.Context) {
	if !s.rate(c, "mfa", 15) {
		return
	}
	var req struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	challengeDigest := digest(req.Challenge)
	key := "mfa:" + challengeDigest
	var (
		u       *ent.User
		errCode string
	)
	// 按 challenge 串行化：错码不销毁 challenge，并发提交不同有效恢复码只消费第一个。
	lockErr := s.Store.Lock.Do(ctx, "mfa-lock:"+challengeDigest, func(lockCtx context.Context) error {
		raw, ok, err := s.Store.KV.Get(lockCtx, key)
		if err != nil {
			return err
		}
		id, convErr := strconv.Atoi(raw)
		if !ok || convErr != nil {
			errCode = "challenge_expired"
			return nil
		}
		acct, err := s.Store.Ent.User.Get(lockCtx, id)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if ent.IsNotFound(err) || !acct.Enabled || !s.verifyTOTP(lockCtx, acct, req.Code) {
			errCode = "invalid_second_factor"
			return nil
		}
		_, consumed, err := s.Store.KV.GetDel(lockCtx, key)
		if err != nil {
			return err
		}
		if !consumed {
			errCode = "challenge_used"
			return nil
		}
		u = acct
		return nil
	})
	if lockErr != nil {
		failInternal(c, 503, "mfa_unavailable", lockErr)
		return
	}
	if errCode != "" {
		failure(c, 401, errCode)
		return
	}
	s.issueSession(c, u, true)
}

func (s *Server) sessionAccount(c *gin.Context) (*ent.User, Session, bool, error) {
	raw, err := c.Cookie(sessionCookie)
	uid, token, ok := parseSessionCookie(raw)
	if err != nil || !ok {
		return nil, Session{}, false, nil
	}
	b, found, err := s.Store.KV.Get(c.Request.Context(), sessionKey(uid, token))
	if err != nil {
		return nil, Session{}, false, err
	}
	if !found {
		return nil, Session{}, false, nil
	}
	var session Session
	if err := json.Unmarshal([]byte(b), &session); err != nil {
		slog.ErrorContext(c.Request.Context(), "session decode failed", "user_id", uid, "err", sanitizeReasonError(err))
		return nil, Session{}, false, err
	}
	if session.UserID != uid {
		return nil, Session{}, false, nil
	}
	u, err := s.Store.Ent.User.Get(c.Request.Context(), uid)
	if ent.IsNotFound(err) {
		return nil, Session{}, false, nil
	}
	if err != nil {
		return nil, Session{}, false, err
	}
	if !u.Enabled || !sessionValidFor(u, session, time.Now().UTC()) {
		return nil, Session{}, false, nil
	}
	return u, session, true, nil
}

// adminSessionAuthorized 验证管理员会话 cookie 与 MFA 策略，供非拦截型守卫（如 /install/gate.*）复用；
// 存储或策略不可用时直接写 503 并返回 (false, false)。
func (s *Server) adminSessionAuthorized(c *gin.Context) (bool, bool) {
	u, session, found, err := s.sessionAccount(c)
	if err != nil {
		failInternal(c, 503, "session_unavailable", err)
		return false, false
	}
	if !found || u.Role != user.RoleAdmin {
		return false, true
	}
	policy, ok := s.securityPolicy(c)
	if !ok {
		return false, false
	}
	if policy.RequireAdminMFA && !session.MFA {
		return false, true
	}
	return true, true
}

// viewer 返回当前登录用户（未登录或会话无效时为 nil），不中断请求；供匿名也可访问的接口区分身份。
func (s *Server) viewer(c *gin.Context) *ent.User {
	u, _, ok, _ := s.sessionAccount(c)
	if !ok {
		return nil
	}
	return u
}

func (s *Server) authenticate(c *gin.Context) {
	raw, err := c.Cookie(sessionCookie)
	uid, token, ok := parseSessionCookie(raw)
	if err != nil || !ok {
		failure(c, 401, "unauthorized")
		return
	}
	key := sessionKey(uid, token)
	b, found, err := s.Store.KV.Get(c.Request.Context(), key)
	if err != nil {
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	if !found {
		failure(c, 401, "session_expired")
		return
	}
	var session Session
	if err := json.Unmarshal([]byte(b), &session); err != nil {
		slog.ErrorContext(c.Request.Context(), "session decode failed", "user_id", uid, "err", sanitizeReasonError(err))
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	if session.UserID != uid {
		failure(c, 401, "session_expired")
		return
	}
	u, err := s.Store.Ent.User.Get(c.Request.Context(), uid)
	if err != nil && !ent.IsNotFound(err) {
		failInternal(c, 503, "session_unavailable", err)
		return
	}
	if ent.IsNotFound(err) || !u.Enabled {
		failure(c, 401, "account_disabled")
		return
	}
	now := time.Now().UTC()
	if !sessionValidFor(u, session, now) {
		failure(c, 401, "session_expired")
		return
	}
	c.Set("user_id", u.ID)
	c.Set("account", u)
	c.Set("role", string(u.Role)) // 未登录时为空：附加功能据此区分登录受众与匿名受众
	c.Set("session_key", key)
	c.Set("session", session)
	policy, ok := s.securityPolicy(c)
	if !ok {
		return
	}
	if policy.RequireAdminMFA && u.Role == user.RoleAdmin && !session.MFA {
		path := c.Request.URL.Path
		if path != "/api/v1/me" && !strings.HasPrefix(path, "/api/v1/security/") && path != "/api/v1/auth/logout" {
			failure(c, 403, "mfa_enrollment_or_login_required")
			return
		}
	}
	s.maybeRenewSession(c, key, uid, token, &session, now)
	c.Set("session", session)
	c.Next()
}

// requireAdmin 用于管理员接口；后端强制校验角色，不依赖前端隐藏菜单。
func requireAdmin(c *gin.Context) {
	if u, ok := c.MustGet("account").(*ent.User); !ok || u.Role != user.RoleAdmin {
		failure(c, 403, "forbidden")
		return
	}
	c.Next()
}

func sessionMaxDeadline(session Session) time.Time {
	if session.CreatedAt.IsZero() {
		return time.Time{}
	}
	return session.CreatedAt.Add(sessionMaxTTL)
}

func sessionEffectiveExpiry(session Session) time.Time {
	maxEnd := sessionMaxDeadline(session)
	switch {
	case session.ExpiresAt.IsZero():
		return maxEnd
	case maxEnd.IsZero(), session.ExpiresAt.Before(maxEnd):
		return session.ExpiresAt
	default:
		return maxEnd
	}
}

func sessionValidFor(u *ent.User, session Session, now time.Time) bool {
	if u.SessionsValidAfter != nil && session.CreatedAt.Before(*u.SessionsValidAfter) {
		return false
	}
	end := sessionEffectiveExpiry(session)
	return end.IsZero() || !now.After(end)
}

func (s *Server) maybeRenewSession(c *gin.Context, key string, uid int, token string, session *Session, now time.Time) {
	if c.Request.URL.Path == "/api/v1/auth/logout" {
		return
	}
	desiredEnd := now.Add(sessionTTL)
	if maxEnd := sessionMaxDeadline(*session); !maxEnd.IsZero() && desiredEnd.After(maxEnd) {
		desiredEnd = maxEnd
	}
	if !desiredEnd.After(session.ExpiresAt) {
		return
	}
	lastRenew := session.LastRenewed
	if lastRenew.IsZero() {
		lastRenew = session.CreatedAt
	}
	if !lastRenew.IsZero() && now.Sub(lastRenew) < sessionRenewInterval && session.ExpiresAt.Sub(now) > sessionTTL/2 {
		return
	}
	ttl := desiredEnd.Sub(now)
	if ttl <= 0 {
		return
	}
	next := *session
	next.ExpiresAt = desiredEnd
	next.LastRenewed = now
	b, err := json.Marshal(next)
	if err != nil { // json-err-tolerated: sliding session renewal is best-effort; current valid session remains intact
		slog.ErrorContext(c.Request.Context(), "session sliding renewal encode failed", "user_id", uid, "err", sanitizeReasonError(err))
		return
	}
	if err := s.Store.KV.Set(c.Request.Context(), key, string(b), ttl); err != nil {
		slog.Warn("session sliding renewal failed", "user_id", uid, "error", err)
		return
	}
	*session = next
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(sessionCookie, fmt.Sprintf("%d.%s", uid, token), max(1, int(ttl.Seconds())), "/", "", requestSecure(c.Request), true)
}

func (s *Server) me(c *gin.Context) { c.JSON(200, userView(c.MustGet("account").(*ent.User))) }

func (s *Server) logout(c *gin.Context) {
	_ = s.Store.KV.Del(c.Request.Context(), c.GetString("session_key"))
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(sessionCookie, "", -1, "/", "", requestSecure(c.Request), true)
	c.JSON(200, gin.H{"ok": true})
}

// revokeAll 撤销某用户的全部会话（改密码、改二次验证、管理员停用时调用）。
func (s *Server) revokeAll(ctx context.Context, uid int) error {
	keys, err := s.Store.KV.Keys(ctx, sessionPrefix(uid), 5000)
	if err != nil {
		return err
	}
	return s.Store.KV.Del(ctx, keys...)
}

func (s *Server) reauth(c *gin.Context, password, code string) bool {
	u := c.MustGet("account").(*ent.User)
	if !s.rateUser(c, "reauth", u.ID, 15) {
		return false
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		failure(c, 401, "password_required")
		return false
	}
	if u.TotpSecret != "" && !s.verifyTOTP(c.Request.Context(), u, code) {
		failure(c, 401, "second_factor_required")
		return false
	}
	return true
}

func (s *Server) setupTOTP(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !bind(c, &req) || !s.reauth(c, req.Password, req.Code) {
		return
	}
	policy, ok := s.securityPolicy(c)
	if !ok {
		return
	}
	if !policy.TOTP {
		failure(c, 403, "totp_disabled")
		return
	}
	u := c.MustGet("account").(*ent.User)
	if u.TotpSecret != "" {
		failure(c, 409, "already_enrolled")
		return
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Weir", AccountName: u.Email})
	if err != nil {
		failInternal(c, 500, "key_generation_failed", err)
		return
	}
	sealed, err := s.Crypto.Encrypt(key.Secret())
	if err != nil {
		failInternal(c, 500, "key_generation_failed", err)
		return
	}
	if err = s.Store.KV.Set(c.Request.Context(), fmt.Sprintf("totp-setup:%d", u.ID), sealed, 5*time.Minute); err != nil {
		failInternal(c, 503, "setup_unavailable", err)
		return
	}
	_ = s.Store.KV.Del(c.Request.Context(), fmt.Sprintf("totp-setup-fails:%d", u.ID))
	c.JSON(200, gin.H{"secret": key.Secret(), "url": key.URL()})
}

func (s *Server) confirmTOTP(c *gin.Context) {
	u := c.MustGet("account").(*ent.User)
	if !s.rateUser(c, "totp-confirm", u.ID, 15) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	key := fmt.Sprintf("totp-setup:%d", u.ID)
	failKey := fmt.Sprintf("totp-setup-fails:%d", u.ID)
	sealed, ok, err := s.Store.KV.Get(ctx, key)
	plain, decErr := s.Crypto.Decrypt(sealed)
	if err != nil || !ok || decErr != nil || !totp.Validate(req.Code, plain) {
		if ok && err == nil && decErr == nil {
			if n, iErr := s.Store.KV.Incr(ctx, failKey, 5*time.Minute); iErr == nil && n >= 5 {
				_ = s.Store.KV.Del(ctx, key, failKey)
			}
		}
		failure(c, 400, "invalid_code")
		return
	}
	codes, err := s.enrollTOTP(ctx, u.ID, sealed)
	if errors.Is(err, errAlreadyEnrolled) {
		failure(c, 409, "already_enrolled")
		return
	}
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	_ = s.Store.KV.Del(ctx, key, failKey)
	s.audit(c, "auth.totp.enroll", "self", "ok")
	if err := s.revokeAll(ctx, u.ID); err != nil {
		slog.Warn("revoke sessions after totp enroll failed", "user_id", u.ID, "err", sanitizeReasonError(err))
	}
	c.JSON(200, gin.H{"recovery_codes": codes, "login_required": true})
}

var errAlreadyEnrolled = errors.New("already enrolled")

// enrollTOTP 用条件更新串行化并发确认，并在同一事务里生成 8 个恢复码（只存摘要）。
func (s *Server) enrollTOTP(ctx context.Context, uid int, sealed string) ([]string, error) {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	n, err := tx.User.Update().Where(user.IDEQ(uid), user.TotpSecretEQ("")).SetTotpSecret(sealed).SetTotpStep(now.Unix() / 30).SetSessionsValidAfter(now).Save(ctx)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, errAlreadyEnrolled
	}
	if _, err = tx.RecoveryCode.Delete().Where(recoverycode.UserIDEQ(uid)).Exec(ctx); err != nil {
		return nil, err
	}
	codes := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		code := randomToken(8)
		if _, err = tx.RecoveryCode.Create().SetUserID(uid).SetDigest(digest(code)).Save(ctx); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, tx.Commit()
}

func (s *Server) disableTOTP(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !bind(c, &req) || !s.reauth(c, req.Password, req.Code) {
		return
	}
	ctx := c.Request.Context()
	id := c.GetInt("user_id")
	if _, err := s.Store.Ent.User.UpdateOneID(id).SetTotpSecret("").SetTotpStep(0).SetSessionsValidAfter(time.Now().UTC()).Save(ctx); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	_, _ = s.Store.Ent.RecoveryCode.Delete().Where(recoverycode.UserIDEQ(id)).Exec(ctx)
	if err := s.revokeAll(ctx, id); err != nil {
		slog.Warn("revoke sessions after totp disable failed", "user_id", id, "err", sanitizeReasonError(err))
	}
	s.audit(c, "auth.totp.disable", "self", "ok")
	c.JSON(200, gin.H{"ok": true})
}

func (s *Server) changePassword(c *gin.Context) {
	var req struct {
		Password    string `json:"password"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if !bind(c, &req) || !s.reauth(c, req.Password, req.Code) {
		return
	}
	if !validAccountPassword(req.NewPassword) {
		failure(c, 400, "password_policy")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), s.passwordHashCostValue())
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	u := c.MustGet("account").(*ent.User)
	weak, weakReason := assessAccountPassword(req.NewPassword, u.Email)
	if _, err = s.Store.Ent.User.UpdateOneID(u.ID).SetPasswordHash(string(hash)).SetPasswordWeak(weak).SetPasswordWeakReason(weakReason).SetSessionsValidAfter(time.Now().UTC()).Save(c.Request.Context()); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	if err := s.revokeAll(c.Request.Context(), u.ID); err != nil {
		slog.Warn("revoke sessions after password change failed", "user_id", u.ID, "err", sanitizeReasonError(err))
	}
	s.audit(c, "auth.password.change", "self", "ok")
	c.JSON(200, gin.H{"ok": true})
}

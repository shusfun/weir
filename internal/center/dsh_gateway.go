package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
)

// dsh 子域名网关：请求的 Host 是设置里的 dsh 子域名时，由这里处理，永远不会进入 Weir 的页面与接口。
// 只有同时满足以下条件才转给 dsh，否则一律返回同一个空正文 404（不区分原因、不带 Weir 特有的响应头），
// 看起来就像这个域名不存在：
//   - 由控制台签发的一次性票据进入（60 秒、只能用一次、绑定管理员会话），换得网关会话；
//   - 浏览器标明请求来自同站（Sec-Fetch-Site），页面只能作为 iframe 加载（Sec-Fetch-Dest）；
//   - 网关会话对应的管理员会话仍然有效、账号仍是启用的管理员（退出登录或降级立即失效）；
//   - 经 HTTPS 访问（本地开发直连回环除外），dsh 正在运行。
// dsh 自己只监听回环；启动令牌只在这里用来换取 dsh 的会话 Cookie，从不出现在浏览器里。

const (
	dshOpenPath      = "/__weir/open"
	dshGateCookie    = "weir_dsh"
	dshGateTTL       = 12 * time.Hour
	dshDiagTTL       = 2 * time.Minute
	dshFirstAssetTTL = 5 * time.Minute
)

type dshGrant struct {
	UserID     int       `json:"user_id"`
	SessionKey string    `json:"session_key"`
	Origin     string    `json:"origin"` // 打开 dsh 窗口的控制台来源，只允许它嵌入
	TraceID    string    `json:"trace_id,omitempty"`
	Drawer     string    `json:"drawer,omitempty"`
	IssuedAt   time.Time `json:"issued_at,omitempty"`
	TicketHash string    `json:"ticket_hash,omitempty"`
}

// dshTicketDiag 记录票据签发、网关消费、上游换会话与首资源响应的诊断状态，只经管理员接口 ticket-check 读取。
type dshTicketDiag struct {
	SessionKey    string    `json:"session_key"`
	TraceID       string    `json:"trace_id,omitempty"`
	Drawer        string    `json:"drawer,omitempty"`
	IssuedAt      time.Time `json:"issued_at,omitempty"`
	Reached       bool      `json:"reached"`
	Stage         string    `json:"stage,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	MS            int64     `json:"ms,omitempty"`
	StatusCode    int       `json:"status_code,omitempty"`
	OpenDelayMS   int64     `json:"open_delay_ms,omitempty"`
	ExchangeMS    int64     `json:"exchange_ms,omitempty"`
	FirstAssetMS  int64     `json:"first_asset_ms,omitempty"`
	FirstAssetHit bool      `json:"first_asset_hit,omitempty"`
}

func dshDiagKey(ticketHash string) string { return "dsh-diag:" + ticketHash }
func dshFirstKey(gateHash string) string  { return "dsh-first:" + gateHash }

func sanitizeDSHReason(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := redact(err.Error())
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "<redacted>")
	}
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

func (s *Server) loadDSHDiag(ctx context.Context, ticketHash string) (dshTicketDiag, bool) {
	var diag dshTicketDiag
	if ticketHash == "" {
		return diag, false
	}
	s.state.RLock()
	store := s.Store
	s.state.RUnlock()
	if store == nil {
		return diag, false
	}
	raw, ok, err := store.KV.Get(ctx, dshDiagKey(ticketHash))
	if err != nil || !ok {
		return dshTicketDiag{}, false
	}
	if err := json.Unmarshal([]byte(raw), &diag); err != nil { // json-err-tolerated: corrupt diagnostic snapshot treated as absent
		slog.WarnContext(ctx, "decode dsh diag failed", "err", sanitizeReasonError(err))
		return dshTicketDiag{}, false
	}
	return diag, true
}

func (s *Server) saveDSHDiag(ctx context.Context, ticketHash string, diag dshTicketDiag) {
	if ticketHash == "" {
		return
	}
	s.state.RLock()
	store := s.Store
	s.state.RUnlock()
	if store == nil {
		return
	}
	b, err := json.Marshal(diag)
	if err != nil { // json-err-tolerated: best-effort diagnostic snapshot write; does not affect auth flow
		slog.WarnContext(ctx, "encode dsh diag failed", "err", sanitizeReasonError(err))
		return
	}
	_ = store.KV.Set(ctx, dshDiagKey(ticketHash), string(b), dshDiagTTL)
}

func dshDiagStageRank(stage string) int {
	switch stage {
	case "issued":
		return 1
	case "transport", "browser_context", "open_method":
		return 2
	case "ticket":
		return 3
	case "endpoint":
		return 4
	case "upstream_exchange":
		return 5
	case "session_store":
		return 6
	case "opened":
		return 7
	case "proxy_error":
		return 8
	case "proxy_first_asset":
		return 9
	default:
		if stage != "" {
			return 1
		}
		return 0
	}
}

func mergeDSHDiag(prev, next dshTicketDiag) dshTicketDiag {
	prevRank := dshDiagStageRank(prev.Stage)
	nextRank := dshDiagStageRank(next.Stage)
	regressed := nextRank < prevRank || (prev.Reached && !next.Reached && nextRank <= prevRank)

	out := next
	if regressed {
		out.Stage = prev.Stage
		out.Reason = prev.Reason
		out.MS = prev.MS
		out.StatusCode = prev.StatusCode
	}
	if prev.SessionKey != "" && out.SessionKey == "" {
		out.SessionKey = prev.SessionKey
	}
	if prev.TraceID != "" && out.TraceID == "" {
		out.TraceID = prev.TraceID
	}
	if prev.Drawer != "" && out.Drawer == "" {
		out.Drawer = prev.Drawer
	}
	if !prev.IssuedAt.IsZero() && out.IssuedAt.IsZero() {
		out.IssuedAt = prev.IssuedAt
	}
	out.Reached = prev.Reached || next.Reached
	out.FirstAssetHit = prev.FirstAssetHit || next.FirstAssetHit
	if prev.OpenDelayMS > 0 && (regressed || out.OpenDelayMS <= 0) {
		out.OpenDelayMS = prev.OpenDelayMS
	}
	if prev.ExchangeMS > 0 && (regressed || out.ExchangeMS <= 0) {
		out.ExchangeMS = prev.ExchangeMS
	}
	if prev.FirstAssetMS > 0 && (regressed || out.FirstAssetMS <= 0) {
		out.FirstAssetMS = prev.FirstAssetMS
	}
	return out
}

func (s *Server) modifyDSHDiag(ctx context.Context, ticketHash string, createIfMissing bool, seed dshTicketDiag, fn func(*dshTicketDiag)) (dshTicketDiag, bool) {
	if ticketHash == "" {
		return dshTicketDiag{}, false
	}
	s.state.RLock()
	store := s.Store
	s.state.RUnlock()
	if store == nil {
		return dshTicketDiag{}, false
	}
	diagCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	// 未签发票据的拒绝路径不抢占分布式锁，避免未鉴权请求放大锁竞争。
	if !createIfMissing {
		if _, ok := s.loadDSHDiag(diagCtx, ticketHash); !ok {
			return dshTicketDiag{}, false
		}
	}
	var result dshTicketDiag
	var updated bool
	_ = store.Lock.Do(diagCtx, dshDiagKey(ticketHash), func(lockCtx context.Context) error {
		diag, ok := s.loadDSHDiag(lockCtx, ticketHash)
		if !ok {
			if !createIfMissing {
				return nil
			}
			diag = seed
		}
		next := diag
		fn(&next)
		merged := mergeDSHDiag(diag, next)
		s.saveDSHDiag(lockCtx, ticketHash, merged)
		result = merged
		updated = true
		return nil
	})
	return result, updated
}

func (s *Server) updateDSHDiag(ctx context.Context, ticketHash string, fn func(*dshTicketDiag)) {
	_, _ = s.modifyDSHDiag(ctx, ticketHash, false, dshTicketDiag{}, fn)
}

func (s *Server) upsertDSHDiag(ctx context.Context, ticketHash string, seed dshTicketDiag, fn func(*dshTicketDiag)) {
	_, _ = s.modifyDSHDiag(ctx, ticketHash, true, seed, fn)
}

func (s *Server) consumeDSHFirstAsset(ctx context.Context, gateHash string) bool {
	if gateHash == "" {
		return false
	}
	s.state.RLock()
	store := s.Store
	s.state.RUnlock()
	if store == nil {
		return false
	}
	_, ok, err := store.KV.GetDel(ctx, dshFirstKey(gateHash))
	return err == nil && ok
}

func (s *Server) recordDSHOpenFailure(r *http.Request, stage, reason string, statusCode int, overrideMS int64) {
	t := r.URL.Query().Get("t")
	if len(t) != 64 {
		slog.Warn("dsh open rejected", "stage", stage, "reason", reason, "status_code", statusCode)
		return
	}
	ticketHash := digest(t)
	var diag dshTicketDiag
	var ms int64
	_, ok := s.modifyDSHDiag(r.Context(), ticketHash, false, dshTicketDiag{}, func(d *dshTicketDiag) {
		ms = overrideMS
		if ms < 0 {
			if !d.IssuedAt.IsZero() {
				ms = max(int64(0), time.Since(d.IssuedAt).Milliseconds())
			} else {
				ms = 0
			}
		}
		diag = *d
		if d.Reached {
			return
		}
		d.Stage = stage
		d.Reason = reason
		d.MS = ms
		d.StatusCode = statusCode
	})
	if !ok {
		slog.Warn("dsh open rejected", "stage", stage, "reason", reason, "status_code", statusCode)
		return
	}
	slog.Warn("dsh open rejected",
		"trace_id", diag.TraceID,
		"drawer", diag.Drawer,
		"stage", stage,
		"reason", reason,
		"ms", ms,
		"status_code", statusCode,
	)
}

// dshGatewayMiddleware 在所有其他处理之前按 Host 分流。
func (s *Server) dshGatewayMiddleware(c *gin.Context) {
	domain := s.dshDomain()
	if domain == "" || requestHost(c.Request) != domain {
		c.Next()
		return
	}
	c.Abort()
	s.serveDSH(c.Writer, c.Request)
	// 空正文的 404 也要立即写出，否则 gin 会在未匹配路由时补上自己的默认正文。
	c.Writer.WriteHeaderNow()
}

// dshDeny 是唯一的拒绝响应：404、正文为空，只有 Go 默认的 Date / Content-Length。
func dshDeny(w http.ResponseWriter) {
	for k := range w.Header() {
		delete(w.Header(), k)
	}
	w.WriteHeader(http.StatusNotFound)
}

// dshTransport 只接受 HTTPS；本地开发直接连回环、不带转发头的明文请求放行。
func dshTransport(r *http.Request) bool {
	if requestSecure(r) {
		return true
	}
	return isDirectLoopback(r)
}

// browserContext 检查浏览器自带、页面脚本无法伪造的请求头：普通请求看 Fetch Metadata（必须来自同站，
// 导航只能是 iframe）；Chromium 的 WebSocket 握手不带 Fetch Metadata，改看 Origin，必须是 dsh 子域名自己。
func browserContext(r *http.Request) bool {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		u, err := url.Parse(r.Header.Get("Origin"))
		return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && strings.EqualFold(u.Scheme, requestScheme(r)) && u.Host != "" && strings.EqualFold(u.Host, requestHost(r))
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "same-site":
	default:
		return false
	}
	if r.Header.Get("Sec-Fetch-Mode") == "navigate" || r.Header.Get("Sec-Fetch-Dest") == "document" {
		return r.Header.Get("Sec-Fetch-Dest") == "iframe"
	}
	return true
}

// checkGrant 确认网关会话背后的管理员会话仍然有效，并区分存储故障与凭据失效。
func (s *Server) checkGrant(r *http.Request, g dshGrant) (bool, error) {
	s.state.RLock()
	defer s.state.RUnlock()
	if s.Store == nil || g.SessionKey == "" {
		return false, nil
	}
	raw, ok, err := s.Store.KV.Get(r.Context(), g.SessionKey)
	if err != nil {
		return false, err
	}
	var sess Session
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal([]byte(raw), &sess); err != nil { // json-err-tolerated: corrupt session record treated as unauthenticated
		slog.WarnContext(r.Context(), "decode dsh gateway session failed", "err", sanitizeReasonError(err))
		return false, nil
	}
	if sess.UserID != g.UserID {
		return false, nil
	}
	u, err := s.Store.Ent.User.Get(r.Context(), g.UserID)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !u.Enabled || u.Role != user.RoleAdmin || !sessionValidFor(u, sess, time.Now().UTC()) {
		return false, nil
	}
	policy, err := s.loadSecurityPolicy(r.Context())
	if err != nil {
		return false, err
	}
	if policy.RequireAdminMFA && !sess.MFA {
		return false, nil
	}
	return !s.blocked(r), nil
}

// validGrant 确认网关会话背后的管理员会话仍然有效。
func (s *Server) validGrant(r *http.Request, g dshGrant) bool {
	ok, err := s.checkGrant(r, g)
	return err == nil && ok
}

func (s *Server) serveDSH(w http.ResponseWriter, r *http.Request) {
	if !dshTransport(r) {
		if r.URL.Path == dshOpenPath {
			s.recordDSHOpenFailure(r, "transport", "https_required", 0, -1)
		}
		dshDeny(w)
		return
	}
	if !browserContext(r) {
		if r.URL.Path == dshOpenPath {
			s.recordDSHOpenFailure(r, "browser_context", "invalid_browser_context", 0, -1)
		}
		dshDeny(w)
		return
	}
	if r.URL.Path == dshOpenPath {
		s.openDSH(w, r)
		return
	}
	c, err := r.Cookie(dshGateCookie)
	if err != nil || len(c.Value) != 64 {
		dshDeny(w)
		return
	}
	var g dshGrant
	gateHash := digest(c.Value)
	s.state.RLock()
	raw, ok, err := "", false, error(nil)
	if s.Store != nil {
		raw, ok, err = s.Store.KV.Get(r.Context(), "dsh-gw:"+gateHash)
	}
	s.state.RUnlock()
	if err != nil {
		slog.Error("dsh gateway session lookup failed", "err", redact(err.Error()))
		dshDeny(w)
		return
	}
	if !ok {
		dshDeny(w)
		return
	}
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		slog.WarnContext(r.Context(), "decode dsh gateway grant failed", "err", sanitizeReasonError(err))
		dshDeny(w)
		return
	}
	grantOK, grantErr := s.checkGrant(r, g)
	if grantErr != nil {
		slog.Error("dsh gateway grant check failed", "err", redact(grantErr.Error()))
		dshDeny(w)
		return
	}
	if !grantOK {
		dshDeny(w)
		return
	}
	addr, _, running := s.dshEndpoint()
	if !running {
		dshDeny(w)
		return
	}
	s.proxyDSH(w, r, addr, g, gateHash)
}

// openDSH 校验一次性票据，在服务端用启动令牌向 dsh 换取会话 Cookie，再发放网关会话。
func (s *Server) openDSH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		s.recordDSHOpenFailure(r, "open_method", "iframe_get_required", 0, -1)
		dshDeny(w)
		return
	}
	t := r.URL.Query().Get("t")
	if len(t) != 64 {
		s.recordDSHOpenFailure(r, "ticket", "invalid_ticket", 0, -1)
		dshDeny(w)
		return
	}
	ticketHash := digest(t)
	var g dshGrant
	s.state.RLock()
	raw, ok, err := "", false, error(nil)
	if s.Store != nil {
		raw, ok, err = s.Store.KV.GetDel(r.Context(), "dsh-ticket:"+ticketHash)
	}
	s.state.RUnlock()
	if err != nil {
		s.recordDSHOpenFailure(r, "ticket", "ticket_store_error", 0, -1)
		dshDeny(w)
		return
	}
	if !ok {
		s.recordDSHOpenFailure(r, "ticket", "ticket_missing_or_used", 0, -1)
		dshDeny(w)
		return
	}
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		slog.WarnContext(r.Context(), "decode dsh open ticket grant failed", "err", sanitizeReasonError(err))
		s.recordDSHOpenFailure(r, "ticket", "ticket_corrupt", 0, -1)
		dshDeny(w)
		return
	}
	if g.TicketHash == "" {
		g.TicketHash = ticketHash
	}
	grantOK, grantErr := s.checkGrant(r, g)
	if grantErr != nil {
		slog.Error("dsh open grant check failed", "trace_id", g.TraceID, "err", redact(grantErr.Error()))
		s.recordDSHOpenFailure(r, "ticket", "grant_store_error", 0, -1)
		dshDeny(w)
		return
	}
	if !grantOK {
		s.recordDSHOpenFailure(r, "ticket", "grant_invalid", 0, -1)
		dshDeny(w)
		return
	}
	openDelayMS := int64(0)
	if !g.IssuedAt.IsZero() {
		openDelayMS = max(int64(0), time.Since(g.IssuedAt).Milliseconds())
	}
	slog.Info("dsh open ticket consumed",
		"trace_id", g.TraceID,
		"drawer", g.Drawer,
		"ms", openDelayMS,
		"open_delay_ms", openDelayMS,
	)
	addr, token, running := s.dshEndpoint()
	if !running {
		slog.Warn("dsh open rejected",
			"trace_id", g.TraceID,
			"drawer", g.Drawer,
			"stage", "endpoint",
			"reason", "dsh_not_running",
			"ms", openDelayMS,
			"status_code", 0,
		)
		s.updateDSHDiag(r.Context(), g.TicketHash, func(d *dshTicketDiag) {
			if d.Reached {
				return
			}
			d.Stage = "endpoint"
			d.Reason = "dsh_not_running"
			d.MS = openDelayMS
			d.StatusCode = 0
			d.OpenDelayMS = openDelayMS
		})
		dshDeny(w)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://"+addr+"/?token="+url.QueryEscape(token), nil)
	req.Host = requestHost(r)
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	exchangeStart := time.Now()
	resp, err := client.Do(req)
	exchangeMS := time.Since(exchangeStart).Milliseconds()
	if err != nil {
		reason := sanitizeDSHReason(err, token)
		slog.Warn("dsh upstream session exchange",
			"trace_id", g.TraceID,
			"drawer", g.Drawer,
			"ms", exchangeMS,
			"exchange_ms", exchangeMS,
			"status_code", 0,
			"reason", reason,
		)
		s.updateDSHDiag(r.Context(), g.TicketHash, func(d *dshTicketDiag) {
			if d.Reached {
				return
			}
			d.Stage = "upstream_exchange"
			d.Reason = reason
			d.MS = exchangeMS
			d.StatusCode = 0
			d.OpenDelayMS = openDelayMS
			d.ExchangeMS = exchangeMS
		})
		dshDeny(w)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		reason := fmt.Sprintf("unexpected_upstream_status_%d", resp.StatusCode)
		slog.Warn("dsh upstream session exchange",
			"trace_id", g.TraceID,
			"drawer", g.Drawer,
			"ms", exchangeMS,
			"exchange_ms", exchangeMS,
			"status_code", resp.StatusCode,
			"reason", reason,
		)
		s.updateDSHDiag(r.Context(), g.TicketHash, func(d *dshTicketDiag) {
			if d.Reached {
				return
			}
			d.Stage = "upstream_exchange"
			d.Reason = reason
			d.MS = exchangeMS
			d.StatusCode = resp.StatusCode
			d.OpenDelayMS = openDelayMS
			d.ExchangeMS = exchangeMS
		})
		dshDeny(w)
		return
	}
	slog.Info("dsh upstream session exchange",
		"trace_id", g.TraceID,
		"drawer", g.Drawer,
		"ms", exchangeMS,
		"exchange_ms", exchangeMS,
		"status_code", resp.StatusCode,
		"reason", "",
	)
	secure := requestSecure(r)
	var filteredCookies []string
	for _, v := range resp.Header.Values("Set-Cookie") {
		if filtered, ok := filterDSHCookie(v, secure); ok {
			filteredCookies = append(filteredCookies, filtered)
		}
	}
	session := randomToken(32)
	gateHash := digest(session)
	b, err := json.Marshal(g)
	if err != nil {
		slog.ErrorContext(r.Context(), "encode dsh gateway grant failed", "trace_id", g.TraceID, "err", sanitizeReasonError(err))
		dshDeny(w)
		return
	}
	s.state.RLock()
	store := s.Store
	s.state.RUnlock()
	if store == nil {
		s.updateDSHDiag(r.Context(), g.TicketHash, func(d *dshTicketDiag) {
			if d.Reached {
				return
			}
			d.Stage = "session_store"
			d.Reason = "session_store_failed"
			d.MS = exchangeMS
			d.StatusCode = resp.StatusCode
			d.OpenDelayMS = openDelayMS
			d.ExchangeMS = exchangeMS
		})
		dshDeny(w)
		return
	}
	err = store.KV.Set(r.Context(), "dsh-gw:"+gateHash, string(b), dshGateTTL)
	if err != nil {
		s.updateDSHDiag(r.Context(), g.TicketHash, func(d *dshTicketDiag) {
			if d.Reached {
				return
			}
			d.Stage = "session_store"
			d.Reason = "session_store_failed"
			d.MS = exchangeMS
			d.StatusCode = resp.StatusCode
			d.OpenDelayMS = openDelayMS
			d.ExchangeMS = exchangeMS
		})
		dshDeny(w)
		return
	}
	_ = store.KV.Set(r.Context(), dshFirstKey(gateHash), "1", dshFirstAssetTTL)
	s.upsertDSHDiag(r.Context(), g.TicketHash, dshTicketDiag{
		SessionKey: g.SessionKey,
		TraceID:    g.TraceID,
		Drawer:     g.Drawer,
		IssuedAt:   g.IssuedAt,
	}, func(d *dshTicketDiag) {
		d.Reached = true
		d.Stage = "opened"
		d.Reason = ""
		d.MS = exchangeMS
		d.StatusCode = resp.StatusCode
		d.OpenDelayMS = openDelayMS
		d.ExchangeMS = exchangeMS
	})
	for _, v := range filteredCookies {
		w.Header().Add("Set-Cookie", v)
	}
	http.SetCookie(w, &http.Cookie{Name: dshGateCookie, Value: session, Path: "/", MaxAge: int(dshGateTTL.Seconds()), HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Location", safeDSHRedirectLocation(resp.Header.Get("Location")))
	w.WriteHeader(http.StatusSeeOther)
}

// safeDSHRedirectLocation 仅放行同源相对路径 Location（含安全 query 与 fragment），拦截外域、协议相对、控制符、反斜杠或含 token 参数的跳转并回退 "/"。
func safeDSHRedirectLocation(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
		return "/"
	}
	if strings.ContainsRune(trimmed, '\\') {
		return "/"
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil {
		return "/"
	}
	if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	if u.RawQuery != "" {
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return "/"
		}
		for k := range q {
			if strings.Contains(strings.ToLower(k), "token") {
				return "/"
			}
		}
	}
	return u.RequestURI() + func() string {
		if u.Fragment != "" {
			return "#" + u.Fragment
		}
		return ""
	}()
}

// filterDSHCookie 仅放行名称以 dsh-auth- 开头的 Set-Cookie，强制剥离任何 Domain= 属性以确保 host-only，
// 并在 HTTPS 下补齐/保留 Secure。拦截或剥离时写结构化告警，且绝不记录 Cookie 值。
func filterDSHCookie(raw string, secure bool) (string, bool) {
	ck, err := http.ParseSetCookie(raw)
	if err != nil || ck == nil || ck.Name == "" {
		slog.Warn("dsh set-cookie rejected", "reason", "invalid_cookie")
		return "", false
	}
	if !strings.HasPrefix(ck.Name, "dsh-auth-") {
		slog.Warn("dsh set-cookie rejected", "reason", "disallowed_name", "name", ck.Name)
		return "", false
	}
	hasDomainAttr := ck.Domain != ""
	if !hasDomainAttr {
		for _, part := range strings.Split(raw, ";")[1:] {
			k, _, _ := strings.Cut(strings.TrimSpace(part), "=")
			if strings.EqualFold(strings.TrimSpace(k), "domain") {
				hasDomainAttr = true
				break
			}
		}
	}
	if hasDomainAttr {
		ck.Domain = ""
		slog.Warn("dsh set-cookie domain stripped", "name", ck.Name)
	}
	if secure {
		ck.Secure = true
	}
	out := ck.String()
	if out == "" {
		slog.Warn("dsh set-cookie rejected", "reason", "invalid_serialized_cookie", "name", ck.Name)
		return "", false
	}
	return out, true
}

func isDSHHTMLOrJS(r *http.Request, resp *http.Response) bool {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	if resp != nil {
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/html") || strings.Contains(ct, "javascript") || strings.Contains(ct, "ecmascript") {
			return true
		}
	}
	p := strings.ToLower(r.URL.Path)
	if p == "/" || strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".htm") || strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".mjs") {
		return true
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "iframe", "document", "script":
		return true
	}
	return false
}

// proxyDSH 只把 dsh 自己的 Cookie 转给 dsh（控制台会话、网关会话一律去掉），保留浏览器看到的 Host，
// 允许被打开它的控制台嵌入；长连接（WebSocket、事件流）不受服务的读写超时限制。
func (s *Server) proxyDSH(w http.ResponseWriter, r *http.Request, addr string, g dshGrant, gateHash string) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	host := requestHost(r)
	secure := requestSecure(r)
	start := time.Now()
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: addr})
			pr.Out.Host = host
			var keep []string
			for _, ck := range pr.In.Cookies() {
				if strings.HasPrefix(ck.Name, "dsh-auth-") {
					keep = append(keep, ck.Name+"="+ck.Value)
				}
			}
			pr.Out.Header.Del("Cookie")
			if len(keep) > 0 {
				pr.Out.Header.Set("Cookie", strings.Join(keep, "; "))
			}
			for _, h := range forwardedHeaders {
				pr.Out.Header.Del(h)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("X-Frame-Options")
			resp.Header.Set("Content-Security-Policy", "frame-ancestors "+g.Origin)
			resp.Header.Set("Referrer-Policy", "no-referrer")
			if cookies := resp.Header.Values("Set-Cookie"); len(cookies) > 0 {
				resp.Header.Del("Set-Cookie")
				for _, v := range cookies {
					if filtered, ok := filterDSHCookie(v, secure); ok {
						resp.Header.Add("Set-Cookie", filtered)
					}
				}
			}
			if isDSHHTMLOrJS(r, resp) && s.consumeDSHFirstAsset(r.Context(), gateHash) {
				ttfbMS := time.Since(start).Milliseconds()
				slog.Info("dsh proxy first asset",
					"trace_id", g.TraceID,
					"drawer", g.Drawer,
					"path", r.URL.Path,
					"ttfb_ms", ttfbMS,
					"status_code", resp.StatusCode,
				)
				s.updateDSHDiag(r.Context(), g.TicketHash, func(d *dshTicketDiag) {
					d.Reached = true
					d.Stage = "proxy_first_asset"
					d.MS = ttfbMS
					d.StatusCode = resp.StatusCode
					d.FirstAssetMS = ttfbMS
					d.FirstAssetHit = true
					if resp.StatusCode >= 400 {
						d.Reason = fmt.Sprintf("upstream_http_%d", resp.StatusCode)
					} else {
						d.Reason = ""
					}
				})
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			ttfbMS := time.Since(start).Milliseconds()
			reason := sanitizeDSHReason(err, "")
			slog.Warn("dsh proxy error",
				"trace_id", g.TraceID,
				"drawer", g.Drawer,
				"path", req.URL.Path,
				"ttfb_ms", ttfbMS,
				"reason", reason,
			)
			if s.consumeDSHFirstAsset(req.Context(), gateHash) {
				s.updateDSHDiag(req.Context(), g.TicketHash, func(d *dshTicketDiag) {
					d.Reached = true
					d.Stage = "proxy_error"
					d.Reason = reason
					d.MS = ttfbMS
					d.StatusCode = 0
					d.FirstAssetMS = ttfbMS
					d.FirstAssetHit = true
				})
			}
			dshDeny(w)
		},
	}
	proxy.ServeHTTP(w, r)
}

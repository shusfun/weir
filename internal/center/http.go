package center

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

func failure(c *gin.Context, status int, code string) {
	c.Set("error_code", code)
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": code}})
}

// failDetail 返回固定错误码与附加说明（如 Gate 实测的原因）；extra 中的字段一并返回给页面。
func failDetail(c *gin.Context, status int, code, detail string, extra gin.H) {
	c.Set("error_code", code)
	body := gin.H{"code": code, "message": code, "detail": detail}
	for k, v := range extra {
		body[k] = v
	}
	c.AbortWithStatusJSON(status, gin.H{"error": body})
}

// failErr 把 "错误码: 原因" 形式的错误拆成错误码与说明。
func failErr(c *gin.Context, status int, err error) {
	code, detail, _ := strings.Cut(err.Error(), ": ")
	failDetail(c, status, code, detail, nil)
}

type causeError struct {
	msg   string
	cause error
}

func (e causeError) Error() string { return e.msg }
func (e causeError) Unwrap() error { return e.cause }

// wrapErrCause preserves the exact public/API error message while keeping cause reachable via errors.Is/As.
func wrapErrCause(msg string, cause error) error {
	if cause == nil {
		return errors.New(msg)
	}
	return causeError{msg: msg, cause: cause}
}

type sentinelCauseError struct {
	sentinel error
	cause    error
}

func (e sentinelCauseError) Error() string   { return e.sentinel.Error() }
func (e sentinelCauseError) Unwrap() []error { return []error{e.sentinel, e.cause} }

// wrapSentinelCause keeps sentinel equality (errors.Is and Error()) while retaining cause.
func wrapSentinelCause(sentinel, cause error) error {
	if cause == nil {
		return sentinel
	}
	return sentinelCauseError{sentinel: sentinel, cause: cause}
}

func bind(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(v); err != nil {
		failure(c, 400, "invalid_request")
		return false
	}
	return true
}

// forwardedHeaders 是本机反代可能注入的转发头清单；回环直连检查与 dsh 网关剥头共用同一份定义。
var forwardedHeaders = []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "Forwarded"}

func hasForwardedHeaders(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, header := range forwardedHeaders {
		if len(r.Header.Values(header)) > 0 {
			return true
		}
	}
	return false
}

// 只有来自本机回环的连接（同机反代）才信任 X-Forwarded-Proto / X-Forwarded-Host。
func fromLocalProxy(r *http.Request) bool {
	if r == nil {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func validHost(h string) bool {
	if h == "" || len(h) > 255 {
		return false
	}
	for _, ch := range h {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		case strings.ContainsRune(".-:[]", ch):
		default:
			return false
		}
	}
	return true
}

func firstForwarded(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func normalizeIP(raw string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}

// lastUntrustedForwarded 按与 gin ClientIP 一致的从右向左顺序跳过回环代理，取最后一个合法客户端地址。
func lastUntrustedForwarded(v string) string {
	parts := strings.Split(v, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			return ""
		}
		addr = addr.Unmap()
		if !addr.IsLoopback() {
			return addr.String()
		}
	}
	return ""
}

// dryRunHTTPAllowed 仅放行在第一次写入前真正实现 dryRun() 合同的 HTTP 路由，防止 ?dryRun=true 绕过 s.audit()。
func dryRunHTTPAllowed(method, fullPath string) bool {
	switch method + " " + fullPath {
	case "PUT /api/v1/admin/settings/retention",
		"POST /api/v1/proxy/pending-exits/:candidate/retry",
		"DELETE /api/v1/proxy/pending-exits/:candidate",
		"POST /api/v1/proxy/groups",
		"PUT /api/v1/proxy/groups/:group",
		"DELETE /api/v1/proxy/groups/:group",
		"POST /api/v1/proxy/migration/ack",
		"PUT /api/v1/proxy",
		"PUT /api/v1/proxy/custom",
		"POST /api/v1/proxy/custom/append",
		"PATCH /api/v1/proxy/custom/entries/:entry",
		"DELETE /api/v1/proxy/custom/entries/:entry",
		"PUT /api/v1/proxy/types/:type/exit",
		"DELETE /api/v1/proxy/types/:type/exit",
		"POST /api/v1/admin/gates/:id/optimize-network",
		"POST /api/v1/admin/scenario/apply",
		"PATCH /api/v1/admin/users/:uid",
		"PUT /api/v1/admin/nodes/:id/authorized-users",
		"PUT /api/v1/admin/users/:uid/node-catalog/grants":
		return true
	default:
		return false
	}
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if fromLocalProxy(r) && strings.EqualFold(firstForwarded(r.Header.Get("X-Forwarded-Proto")), "https") {
		return "https"
	}
	return "http"
}

func requestHost(r *http.Request) string {
	if fromLocalProxy(r) {
		if h := firstForwarded(r.Header.Get("X-Forwarded-Host")); validHost(h) {
			return strings.ToLower(h)
		}
	}
	if validHost(r.Host) {
		return strings.ToLower(r.Host)
	}
	return "localhost"
}

// isDirectLoopback 只认直接来自本机回环、且不带任何转发头键的请求（同机反代转发的请求不算）。
func isDirectLoopback(r *http.Request) bool {
	if r == nil || hasForwardedHeaders(r) {
		return false
	}
	return fromLocalProxy(r)
}

// directLoopback 只认直接来自本机回环、且不带任何转发头键的请求（同机反代转发的请求不算）。
func directLoopback(c *gin.Context) bool {
	if c == nil {
		return false
	}
	return isDirectLoopback(c.Request)
}

func requestSecure(r *http.Request) bool   { return requestScheme(r) == "https" }
func requestOrigin(r *http.Request) string { return requestScheme(r) + "://" + requestHost(r) }

// sameOriginRequest 防 CSRF：现代浏览器看 Sec-Fetch-Site，旧浏览器比较 Origin 与本站主机；
// 两者都没有的请求不是浏览器跨站提交（Gate、命令行），放行。
func sameOriginRequest(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
	default:
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && strings.EqualFold(u.Scheme, requestScheme(r)) && u.Host != "" && strings.EqualFold(u.Host, requestHost(r))
}

func validEmail(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, "\r\n ") {
		return false
	}
	a := strings.Split(s, "@")
	return len(a) == 2 && len(a[0]) > 0 && strings.Contains(a[1], ".")
}

// validAccountPassword 只用于设置新密码：至少 6 个字符，最多 72 字节。
func validAccountPassword(password string) bool {
	return utf8.RuneCountInString(password) >= 6 && len(password) <= 72
}

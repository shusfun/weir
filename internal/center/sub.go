package center

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) subRoutes(r *gin.Engine, ready *gin.RouterGroup) {
	r.GET("/sub/:token", s.serveSub)
	r.GET("/sub/:token/info", s.subInfo)
	r.GET("/sub/:token/group/:key", s.serveGroupNodes)
	r.GET("/sub/:token/ruleset/:key", s.serveRuleSet)
	ready.GET("/sub-info/:token", s.subInfo)
	s.edgeObsRoutes(ready)
}

type subClientIPKey struct{}

func withSubscriptionClientIP(ctx context.Context, ip string) context.Context {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ctx
	}
	return context.WithValue(ctx, subClientIPKey{}, ip)
}

func subscriptionClientIPFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	ip, _ := ctx.Value(subClientIPKey{}).(string)
	return ip
}

// Entry 是订阅里的一个节点：自有节点或用户自建链式代理，各带本链接独立的凭据。
type Entry struct {
	Ref               string `json:"ref"`
	Name              string `json:"name"`
	NodeID            int    `json:"node_id"`
	ChainID           int    `json:"chain_id,omitempty"`
	EdgeCandidateCode string `json:"edge_candidate_code,omitempty"`
	Shadow            bool   `json:"shadow,omitempty"`
	Chained           bool   `json:"chained"`
	Protocol          string `json:"protocol"`
	Type              string `json:"type"` // 代理页的类型（协议方案）
	Host              string `json:"host"`
	Port              int    `json:"port"`
	UUID              string `json:"uuid,omitempty"`
	Password          string `json:"password,omitempty"`
	URI               string `json:"uri"`
	Error             string `json:"error,omitempty"`
	UDP               *bool  `json:"udp,omitempty"`
}

// certPins 返回证书指纹（Clash / Hysteria2 链接用 DER 十六进制）与 SPKI 摘要（sing-box 用 base64）。
func certPins(certPEM string) (string, string) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return "", ""
	}
	x, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", ""
	}
	der := sha256.Sum256(block.Bytes)
	spki := sha256.Sum256(x.RawSubjectPublicKeyInfo)
	return fmt.Sprintf("%x", der), base64.StdEncoding.EncodeToString(spki[:])
}

// shareLink 生成节点的标准节点链接；参数与入站配置一致，自签证书时附带指纹固定。
type subscriptionDial struct {
	server, sni, host, authority, path, serviceName string
	port                                            int
	stripPin                                        bool
}

func shareLink(n *ent.Node, dial subscriptionDial, cred *ent.Credential, name string, cert *ent.Certificate) (string, error) {
	host := dial.server
	if host == "" {
		return "", fmt.Errorf("VPS 没有公网地址")
	}
	st := n.Settings
	portNum := nodePort(n)
	if dial.port > 0 {
		portNum = dial.port
	}
	addr := net.JoinHostPort(host, strconv.Itoa(portNum))
	q := url.Values{}
	frag := "#" + url.PathEscape(name)
	pin, spki := "", ""
	if !dial.stripPin && cert != nil && cert.Source == "self_signed" {
		pin, spki = certPins(cert.CertPem)
	}
	sni := firstNonEmpty(dial.sni, nodeSetting(st, "tls_sni"))
	if strings.HasPrefix(sni, "*.") {
		sni = host
	}
	transport := func() {
		q.Set("type", n.Network)
		if n.Network == "ws" {
			q.Set("path", firstNonEmpty(dial.path, nodeSetting(st, "ws_path")))
			if h := firstNonEmpty(dial.host, nodeSetting(st, "ws_host")); h != "" {
				q.Set("host", h)
			}
			if ua := nodeSettingAny(st, "ws_user_agent", "user_agent", "User-Agent"); ua != "" {
				q.Set("User-Agent", ua)
			}
		}
		if n.Network == "httpupgrade" {
			q.Set("path", firstNonEmpty(dial.path, nodeSetting(st, "httpupgrade_path"), nodeSetting(st, "ws_path"), "/"))
			if h := firstNonEmpty(dial.host, nodeSetting(st, "httpupgrade_host"), nodeSetting(st, "ws_host")); h != "" {
				q.Set("host", h)
			}
			if ua := nodeSettingAny(st, "httpupgrade_user_agent", "ws_user_agent", "user_agent", "User-Agent"); ua != "" {
				q.Set("User-Agent", ua)
			}
		}
		if n.Network == "grpc" {
			q.Set("serviceName", firstNonEmpty(dial.serviceName, nodeSetting(st, "grpc_service_name")))
			if authority := firstNonEmpty(dial.authority, sni); authority != "" && n.Security == "tls" {
				q.Set("authority", authority)
			}
		}
		if n.Network == "xhttp" {
			q.Set("path", firstNonEmpty(dial.path, nodeSetting(st, "xhttp_path"), "/"))
			q.Set("mode", firstNonEmpty(nodeSetting(st, "xhttp_mode"), "stream-one"))
			if h := firstNonEmpty(dial.host, nodeSetting(st, "xhttp_host"), nodeSetting(st, "xhttp-host"), nodeSetting(st, "host")); h != "" {
				q.Set("host", h)
			}
			if ua := nodeSettingAny(st, "xhttp_user_agent", "user_agent", "User-Agent"); ua != "" {
				q.Set("User-Agent", ua)
			}
			for _, pair := range [][2]string{
				{"xPaddingBytes", "xhttp_padding_bytes"},
				{"xPaddingObfsMode", "xhttp_padding_obfs_mode"},
				{"xPaddingKey", "xhttp_padding_key"},
				{"xPaddingHeader", "xhttp_padding_header"},
				{"xPaddingPlacement", "xhttp_padding_placement"},
			} {
				if val := nodeSettingAny(st, pair[1], pair[0]); val != "" {
					q.Set(pair[0], val)
				}
			}
		}
		switch n.Security {
		case "reality":
			q.Set("security", "reality")
			q.Set("pbk", nodeSetting(st, "reality_public_key"))
			q.Set("sid", firstOf(nodeSetting(st, "reality_short_id")))
			q.Set("sni", firstOf(nodeSetting(st, "reality_server_names")))
			q.Set("fp", firstNonEmpty(nodeSetting(st, "tls_fingerprint"), "chrome"))
		case "tls":
			q.Set("security", "tls")
			q.Set("sni", sni)
			q.Set("fp", firstNonEmpty(nodeSetting(st, "tls_fingerprint"), "chrome"))
			if a := nodeSetting(st, "tls_alpn"); a != "" {
				q.Set("alpn", a)
			}
		default:
			q.Set("security", "none")
		}
	}
	switch n.Protocol {
	case "vless":
		transport()
		if n.Security == "reality" && n.Network == "tcp" {
			q.Set("flow", "xtls-rprx-vision")
		}
		q.Set("encryption", "none")
		return "vless://" + cred.UUID + "@" + addr + "?" + q.Encode() + frag, nil
	case "trojan":
		transport()
		return "trojan://" + url.PathEscape(cred.Password) + "@" + addr + "?" + q.Encode() + frag, nil
	case "vmess":
		vmessPath := firstNonEmpty(dial.path, nodeSetting(st, "ws_path"))
		vmessHost := firstNonEmpty(dial.host, nodeSetting(st, "httpupgrade_host"), nodeSetting(st, "ws_host"))
		if n.Network == "httpupgrade" {
			vmessPath = firstNonEmpty(dial.path, nodeSetting(st, "httpupgrade_path"), nodeSetting(st, "ws_path"), "/")
		} else if n.Network == "xhttp" {
			vmessPath = firstNonEmpty(dial.path, nodeSetting(st, "xhttp_path"), "/")
			vmessHost = firstNonEmpty(dial.host, nodeSetting(st, "xhttp_host"), nodeSetting(st, "xhttp-host"), nodeSetting(st, "host"))
		}
		doc := map[string]string{"v": "2", "ps": name, "add": host, "port": strconv.Itoa(portNum), "id": cred.UUID, "aid": "0", "scy": "auto", "net": n.Network, "type": "none",
			"path": vmessPath, "host": vmessHost, "tls": "", "sni": "", "alpn": ""}
		if n.Network == "grpc" {
			doc["path"] = firstNonEmpty(dial.serviceName, nodeSetting(st, "grpc_service_name"))
		}
		if n.Security == "tls" {
			doc["tls"], doc["sni"], doc["alpn"], doc["fp"] = "tls", sni, nodeSetting(st, "tls_alpn"), firstNonEmpty(nodeSetting(st, "tls_fingerprint"), "chrome")
		}
		b, err := json.Marshal(doc)
		if err != nil {
			return "", fmt.Errorf("编码 VMess 链接失败: %w", err)
		}
		return "vmess://" + base64.StdEncoding.EncodeToString(b), nil
	case "shadowsocks":
		secret := nodeSetting(st, "ss_password") + ":" + cred.Password
		return "ss://" + ssShareUserInfo(nodeSetting(st, "ss_method"), secret) + "@" + addr + frag, nil
	case "hysteria2":
		q.Set("sni", sni)
		if o := nodeSetting(st, "hy2_obfs"); o != "" {
			q.Set("obfs", o)
			q.Set("obfs-password", nodeSetting(st, "hy2_obfs_password"))
		}
		if pin != "" {
			q.Set("pinSHA256", pin)
			q.Set("spki", spki)
		}
		return "hysteria2://" + url.PathEscape(cred.Password) + "@" + addr + "?" + q.Encode() + frag, nil
	case "anytls":
		q.Set("sni", sni)
		if pin != "" {
			q.Set("pinSHA256", pin)
			q.Set("spki", spki)
		}
		return "anytls://" + url.PathEscape(cred.Password) + "@" + addr + "?" + q.Encode() + frag, nil
	case "socks", "http":
		// 本地代理：用户名密码认证、不加密。
		scheme := "socks5"
		if n.Protocol == "http" {
			scheme = "http"
		}
		return (&url.URL{Scheme: scheme, User: url.UserPassword(cred.UUID, cred.Password), Host: addr, Fragment: name}).String(), nil
	case "shadowtls":
		// 没有通用节点链接：按 SIP003 写成带 shadow-tls 插件的 Shadowsocks 2022，Clash / sing-box 订阅据此生成。
		q.Set("plugin", "shadow-tls;host="+firstNonEmpty(nodeSetting(st, "tls_sni"), "www.microsoft.com")+";password="+cred.Password+";version=3")
		secret := nodeSetting(st, "ss_password") + ":" + cred.Password
		return "ss://" + ssShareUserInfo(firstNonEmpty(nodeSetting(st, "ss_method"), ss2022Method), secret) + "@" + addr + "?" + q.Encode() + frag, nil
	case "wireguard":
		pub := wgPublicKey(nodeSetting(st, "wg_private_key"))
		if pub == "" {
			return "", fmt.Errorf("WireGuard 节点缺少服务端密钥")
		}
		q.Set("publickey", pub)
		q.Set("address", contracts.WGClientAddress(int64(cred.ID)))
		if m := numberOf(st["wg_mtu"]); m > 0 {
			q.Set("mtu", strconv.Itoa(m))
		}
		return (&url.URL{Scheme: "wireguard", User: url.User(cred.Password), Host: addr, RawQuery: q.Encode(), Fragment: name}).String(), nil
	case "tuic":
		q.Set("sni", sni)
		q.Set("alpn", firstNonEmpty(nodeSetting(st, "tls_alpn"), "h3"))
		q.Set("congestion_control", firstNonEmpty(nodeSetting(st, "tuic_congestion_control"), "bbr"))
		if pin != "" {
			q.Set("pinSHA256", pin)
			q.Set("spki", spki)
		}
		return "tuic://" + cred.UUID + ":" + url.PathEscape(cred.Password) + "@" + addr + "?" + q.Encode() + frag, nil
	}
	return "", fmt.Errorf("协议 %s 暂不能生成节点链接", n.Protocol)
}

func ssShareUserInfo(method, secret string) string {
	if strings.HasPrefix(strings.ToLower(method), "2022-blake3-") {
		// SIP022 requires percent-encoding +, /, = (and :) in base64 keys; Go's url.UserPassword leaves + and = unescaped.
		esc := strings.NewReplacer("+", "%2B", "=", "%3D")
		return url.PathEscape(method) + ":" + esc.Replace(url.PathEscape(secret))
	}
	// SIP002 encodes stream/AEAD method:password as base64url without padding.
	return base64.RawURLEncoding.EncodeToString([]byte(method + ":" + secret))
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func nodeSettingAny(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch typed := v.(type) {
		case string:
			if s := strings.TrimSpace(typed); s != "" {
				return s
			}
		case bool:
			return strconv.FormatBool(typed)
		}
	}
	return ""
}

// linkEntries 列出某条链接在订阅里输出的节点（停用的节点、链式代理不输出）。
// 代理页的设置在这里生效：关掉的类型不输出；类型加了出口时，同一入口只输出经出口的那条，不再输出直连。
func (s *Server) linkEntries(ctx context.Context, u *ent.User, l *ent.Link) ([]Entry, error) {
	entries, _, err := s.linkEntriesWithBucket(ctx, u, l)
	return entries, err
}

func (s *Server) linkEntriesWithBucket(ctx context.Context, u *ent.User, l *ent.Link) ([]Entry, string, error) {
	return s.linkEntriesFor(ctx, subCandidate{User: u}, l)
}

func (s *Server) linkEntriesFor(ctx context.Context, cand subCandidate, l *ent.Link) ([]Entry, string, error) {
	es, bucketID, err := s.selectSubscriptionEntriesFor(ctx, cand, l)
	if err != nil {
		return nil, "", err
	}
	external, err := s.catalogEntriesFor(ctx, cand.User, l, cand.CatalogRefs)
	if err != nil {
		return nil, "", err
	}
	es = append(es, external...)
	s.nameSubscriptionEntries(ctx, cand.User, es)
	return s.renderSubscriptionEntries(ctx, es), bucketID, nil
}

func (s *Server) linkByToken(ctx context.Context, token string) (*ent.Link, *ent.User, bool) {
	if len(token) < 16 || len(token) > 128 {
		return nil, nil, false
	}
	l, err := s.Store.Ent.Link.Query().Where(link.TokenEQ(token)).Only(ctx)
	if err != nil || !l.Enabled {
		return nil, nil, false
	}
	u, err := s.Store.Ent.User.Get(ctx, l.UserID)
	if err != nil || !u.Enabled {
		return nil, nil, false
	}
	return l, u, true
}

func (s *Server) rejectIfDisguised(c *gin.Context, html bool) bool {
	ok, err := s.disguised(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return true
	}
	if !ok {
		return false
	}
	if !html {
		failure(c, 404, "subscription_not_found")
		return true
	}
	writeDisguisePage(c.Writer)
	c.Abort()
	return true
}

func wantsBrowserPage(c *gin.Context) bool {
	ua := c.GetHeader("User-Agent")
	return c.Query("target") == "" && strings.Contains(c.GetHeader("Accept"), "text/html") &&
		strings.Contains(ua, "Mozilla") && subout.TargetForUA(ua) == "base64"
}

// serveSub 输出订阅：客户端按 User-Agent 自动选格式（?target= 可指定）；浏览器打开时显示一键导入页。
// 不在生效时间内（链接的开始 / 结束与用户到期取交集）时拿不到节点；超额由 Gate 执行，这里仍返回节点。
// 节点按代理页的设置分组、分流；target=weir 是 Weir 自己的结构化格式。每次拉取记一条，供「订阅管理」统计。
func (s *Server) serveSub(c *gin.Context) {
	if !s.Config.Installed || s.Store == nil {
		failure(c, 503, "setup_required")
		return
	}
	ctx := c.Request.Context()
	l, u, ok := s.linkByToken(ctx, c.Param("token"))
	if !ok {
		failure(c, 404, "subscription_not_found")
		return
	}
	if wantsBrowserPage(c) {
		if !s.rejectIfDisguised(c, true) {
			s.spa(c)
		}
		return
	}
	initPol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	delivery := beginSubscriptionDelivery(c, l.ID, initPol.Revision, "main")
	defer delivery.finish()
	target := c.Query("target")
	if target == "" {
		target = subout.TargetForUA(c.GetHeader("User-Agent"))
	}
	if state := windowState(u, l, time.Now()); state != "active" {
		s.recordPull(c, l, target, state, 0)
		failure(c, 403, "subscription_"+state)
		return
	}
	delivery.stage = "plan"
	planCtx := withSubscriptionClientIP(ctx, c.ClientIP())
	entries, bucketID, err := s.linkEntriesWithBucket(planCtx, u, l)
	if err != nil {
		s.recordPull(c, l, target, "failed", 0)
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	p, err := s.planEntries(planCtx, u, entries, true)
	if err != nil {
		s.recordPull(c, l, target, "failed", 0)
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	p.BucketID = bucketID
	delivery.setRevision(p.Policy.Revision)
	if len(p.Entries) == 0 {
		s.recordPull(c, l, target, "failed", 0)
		failDetail(c, 422, "subscription_no_nodes", "没有可输出的代理节点", nil)
		return
	}
	delivery.stage = "render"
	body, contentType, report, err := s.renderSubscriptionDetailed(c, u, l, p, target)
	if err != nil {
		recordSubscriptionCompatibility(withTrace(ctx, c.GetString("trace_id")), report)
		s.recordPull(c, l, target, "failed", 0)
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failDetail(c, 422, "format_conversion_failed", err.Error(), nil)
		return
	}
	recordSubscriptionCompatibility(withTrace(ctx, c.GetString("trace_id")), report)
	_, end := linkWindow(u, l)
	expire := int64(0)
	if end != nil {
		expire = end.Unix()
	}
	total := u.Quota
	if u.Unlimited {
		total = 0
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Subscription-Userinfo", fmt.Sprintf("upload=0; download=%d; total=%d; expire=%d", u.Used, total, expire))
	// 整份配置按小时更新（客户端只认小时）
	c.Header("Profile-Update-Interval", strconv.Itoa(max(1, (p.Policy.Auto.RefreshMinutes+59)/60)))
	brand, err := s.readBrand(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	brand.forSubscription(l.Name).headers(c, s.siteOrigin(c)+"/sub/"+l.Token)
	etag := `"` + subContentDigest(target, body) + `"`
	c.Header("ETag", etag)
	if target == "weir" {
		c.Header("X-Weir-Generated-At", time.Now().UTC().Format(time.RFC3339))
	}
	_ = l.Update().SetLastUsedAt(time.Now()).Exec(ctx)
	// 304 也是一次成功拉取：客户端已拿到 Profile-Update-Interval，断档判定沿用同一间隔。
	s.recordPull(c, l, target, "ok", max(1, (p.Policy.Auto.RefreshMinutes+59)/60)*3600)
	if snapErr := s.captureSubSnapshot(withTrace(ctx, c.GetString("trace_id")), u, p); snapErr != nil {
		slog.WarnContext(ctx, "capture subscription snapshot failed", "trace", c.GetString("trace_id"), "user_id", u.ID, "err", redact(snapErr.Error()))
	}
	if matchETagHeader(c.GetHeader("If-None-Match"), etag) {
		delivery.members, delivery.stage = report.IncludedNodes, "delivered"
		c.Status(304)
		return
	}
	s.recordSubCheck(withTrace(ctx, c.GetString("trace_id")), "link-"+itoa(l.ID), firstNonEmpty(l.Name, "订阅")+" · "+u.Email, target, body)
	var offers []edgeOfferKey
	for _, e := range p.Entries {
		if e.EdgeCandidateCode != "" {
			offers = append(offers, edgeOfferKey{nodeID: e.NodeID, code: e.EdgeCandidateCode})
		}
	}
	if offerErr := s.recordEdgeOffers(ctx, u.ID, p.BucketID, offers, time.Now()); offerErr != nil {
		s.tasks.note("edge-offer-record", offerErr)
	}
	delivery.members, delivery.stage = report.IncludedNodes, "delivered"
	c.Data(200, contentType, body)
}

// serveGroupNodes 返回指定分组的 Base64 节点列表（供 Shadowrocket policy-path 按组拉取）。
// 生效时间与主订阅相同；不单独计一次拉取。
func (s *Server) serveGroupNodes(c *gin.Context) {
	if !s.Config.Installed || s.Store == nil {
		failure(c, 503, "setup_required")
		return
	}
	ctx := c.Request.Context()
	l, u, ok := s.linkByToken(ctx, c.Param("token"))
	if !ok {
		failure(c, 404, "subscription_not_found")
		return
	}
	initPol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	delivery := beginSubscriptionDelivery(c, l.ID, initPol.Revision, "unknown")
	defer delivery.finish()
	if state := windowState(u, l, time.Now()); state != "active" {
		failure(c, 403, "subscription_"+state)
		return
	}
	key := c.Param("key")
	delivery.stage = "plan"
	planCtx := withSubscriptionClientIP(ctx, c.ClientIP())
	entries, bucketID, err := s.linkEntriesWithBucket(planCtx, u, l)
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	p, err := s.planEntries(planCtx, u, entries, false)
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	p.BucketID = bucketID
	delivery.setRevision(p.Policy.Revision)
	plan, items := s.subPlan(ctx, p)
	found := key == subout.AutoProvider || key == subout.SingleProvider || key == subout.AirportAutoProvider
	for _, g := range plan.Groups {
		found = found || key == "group-"+itoa(g.ID)
	}
	if !found {
		failure(c, 404, "group_not_found")
		return
	}
	delivery.provider, delivery.stage = key, "render"
	body, count, err := subout.GroupBase64Detailed(items, plan, key)
	if err != nil {
		if errors.Is(err, subout.ErrGroupEmpty) {
			failure(c, 404, "group_not_found")
			return
		}
		failDetail(c, 422, "format_conversion_failed", err.Error(), nil)
		return
	}
	delivery.members, delivery.stage = count, "delivered"
	c.Header("Cache-Control", "no-store")
	c.Data(200, "text/plain; charset=utf-8", body)
}

// serveRuleSet 按订阅令牌下发中心内置的国内域名规则集（不含任何节点或用户信息）。
// 与主订阅共用同一令牌鉴权、生效时间与 HTTPS 约束，并带 ETag 与私有缓存头。
func (s *Server) serveRuleSet(c *gin.Context) {
	if !s.Config.Installed || s.Store == nil {
		failure(c, 503, "setup_required")
		return
	}
	ctx := c.Request.Context()
	l, u, ok := s.linkByToken(ctx, c.Param("token"))
	if !ok {
		failure(c, 404, "subscription_not_found")
		return
	}
	if state := windowState(u, l, time.Now()); state != "active" {
		failure(c, 403, "subscription_"+state)
		return
	}
	key := c.Param("key")
	if key != subout.CNDomainsRuleSetTag {
		failure(c, 404, "ruleset_not_found")
		return
	}
	body, contentType, etag, err := subout.RenderCNDomainsRuleSet(c.Query("format"))
	if err != nil {
		failDetail(c, 400, "invalid_format", "不支持的规则集格式", nil)
		return
	}
	c.Header("ETag", etag)
	c.Header("Cache-Control", "private, max-age=3600")
	if matchETagHeader(c.GetHeader("If-None-Match"), etag) {
		c.Status(304)
		return
	}
	c.Data(200, contentType, body)
}

func matchETagHeader(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	for part := range strings.SplitSeq(header, ",") {
		tag := strings.TrimSpace(part)
		if tag == "*" || tag == etag || tag == "W/"+etag {
			return true
		}
	}
	return false
}

// centerProbeURL 返回中心自身的健康检查地址（保留非默认端口）：优先用 centerOrigin，未设置时退回 siteOrigin。
func (s *Server) centerProbeURL(ctx context.Context, siteOrigin string) (string, error) {
	orig, err := s.centerOriginChecked(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(orig) == "" {
		orig = siteOrigin
	}
	orig = strings.TrimRight(strings.TrimSpace(orig), "/")
	if orig == "" {
		return "", nil
	}
	return orig + "/healthz", nil
}

// weirSubscription 是 target=weir 的内容：节点仍是节点链接，带名次、状况与分组、规则。
func (s *Server) weirSubscription(ctx context.Context, u *ent.User, l *ent.Link, p planned, protected []subout.ProtectedHost, centerProbeURL string) contracts.WeirSubscription {
	plan, items := s.subPlan(ctx, p)
	plan.ProtectedHosts = protected
	plan.CenterProbeURL = centerProbeURL
	start, end := linkWindow(u, l)
	out := contracts.WeirSubscription{Version: contracts.WeirSubscriptionVersion, Name: firstNonEmpty(l.Name, "订阅"),
		Usage: contracts.WeirUsage{Used: u.Used, Quota: u.Quota, Unlimited: u.Unlimited}, Window: contracts.WeirWindow{StartsAt: start, EndsAt: end},
		Refresh: p.Policy.Auto.RefreshMinutes, Auto: p.Policy.Auto, Types: map[string]string{}}
	used := subout.ReservedGroupSet(plan.Groups)
	for _, e := range p.Entries {
		out.Types[e.Type] = e.Type
	}
	names := make([]string, len(items))
	for i, e := range p.Entries {
		name := subout.UniqueName(e.Name, used)
		names[i] = name
		r := p.Ranked[i]
		health := map[string]string{"ok": "ok", "down": "degraded"}[r.Health.Status]
		node := contracts.WeirNode{Ref: e.Ref, Name: name, Type: e.Type, URI: e.URI, Rank: r.Rank, Health: firstNonEmpty(health, "unknown"), Auto: r.Auto, UDP: e.UDP}
		if r.Rate.known() {
			node.RateBps, node.RateMinutes, node.RateFrom = int64(r.Rate.P90), r.Rate.Minutes, r.Rate.From
		}
		out.Nodes = append(out.Nodes, node)
	}
	out.Groups, out.Rules = plan.Layout(names, items)
	return out
}

// subInfo 供浏览器订阅页使用：只返回本链接的用量、到期与节点名称，不含凭据。
func (s *Server) subInfo(c *gin.Context) {
	ctx := c.Request.Context()
	// 伪装页打开时，匿名的订阅信息接口与不存在的订阅一样返回 404；登录后在「我的订阅」查看。
	if s.Store == nil || !s.Config.Installed {
		failure(c, 503, "setup_required")
		return
	}
	if s.rejectIfDisguised(c, false) {
		return
	}
	l, u, ok := s.linkByToken(ctx, c.Param("token"))
	if !ok {
		failure(c, 404, "subscription_not_found")
		return
	}
	entries, err := s.linkEntries(ctx, u, l)
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	p, err := s.planEntries(ctx, u, entries, true)
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	available := make(map[string]bool, len(p.Entries))
	for _, entry := range p.Entries {
		available[entry.Ref] = true
	}
	nodes := make([]gin.H, 0, len(entries))
	for _, e := range entries {
		nodes = append(nodes, gin.H{"ref": e.Ref, "name": e.Name, "protocol": e.Protocol, "chain": e.Chained, "available": available[e.Ref]})
	}
	compatibility := s.subscriptionCompatibility(c, u, l, p)
	plan, _ := s.subPlan(ctx, p)
	siteOrig := s.siteOrigin(c)
	protected, err := s.protectedHosts(ctx, siteOrig)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	probeURL, err := s.centerProbeURL(ctx, siteOrig)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	plan.ProtectedHosts = protected
	plan.CenterProbeURL = probeURL
	bypassDomains, bypassCIDRs, clashOverrideScript, err := subout.ClashBypassOverrideScript(plan)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	start, end := linkWindow(u, l)
	brand, err := s.readBrand(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	page := siteOrig + "/sub/" + l.Token
	meta := brand.forSubscription(l.Name)
	meta.headers(c, page)
	now := time.Now()
	payload := gin.H{"name": l.Name, "quota": u.Quota, "unlimited": u.Unlimited, "used": u.Used, "expires_at": end, "starts_at": start, "state": windowState(u, l, now), "next_reset": resetHint(u),
		"formats": subout.Formats, "url": page, "nodes": nodes, "compatibility": compatibility}
	if clashOverrideScript != "" {
		payload["bypass_override"] = gin.H{
			"domains":      bypassDomains,
			"cidrs":        bypassCIDRs,
			"clash_script": clashOverrideScript,
		}
	}
	for k, v := range subscriptionStatusFields(u, end, now) {
		payload[k] = v
	}
	c.JSON(200, meta.fields(payload))
}

func (s *Server) renderSubscriptionDetailed(c *gin.Context, u *ent.User, l *ent.Link, p planned, target string) ([]byte, string, subout.CompatibilityReport, error) {
	return s.renderSubscriptionWithParams(c.Request.Context(), s.siteOrigin(c), c.GetHeader("User-Agent"), u, l, p, target)
}

func (s *Server) renderSubscriptionWithParams(ctx context.Context, origin, clientUA string, u *ent.User, l *ent.Link, p planned, target string) ([]byte, string, subout.CompatibilityReport, error) {
	var err error
	var body []byte
	contentType := "application/json"
	report := subout.CompatibilityReport{Target: target, ExcludedNodes: []subout.NodeExclusion{}, AffectedGroups: []subout.GroupImpact{}, AffectedRules: []subout.RuleImpact{}}
	if target == "weir" {
		brand, brandErr := s.readBrand(ctx)
		if brandErr != nil {
			return nil, contentType, report, brandErr
		}
		meta := brand.forSubscription(l.Name)
		hosts, hostErr := s.protectedHosts(ctx, origin)
		if hostErr != nil {
			return nil, contentType, report, protectedHostsErr(hostErr)
		}
		probeURL, probeErr := s.centerProbeURL(ctx, origin)
		if probeErr != nil {
			return nil, contentType, report, protectedHostsErr(probeErr)
		}
		doc := s.weirSubscription(ctx, u, l, p, hosts, probeURL)
		doc.Name = meta.ImportName
		body, err = json.Marshal(struct {
			contracts.WeirSubscription
			subscriptionBrand
		}{doc, meta})
		report.IncludedNodes = len(p.Entries)
	} else {
		plan, items := s.subPlan(ctx, p)
		plan.ClientUA = clientUA
		hosts, hostErr := s.protectedHosts(ctx, origin)
		if hostErr != nil {
			return nil, contentType, report, protectedHostsErr(hostErr)
		}
		probeURL, probeErr := s.centerProbeURL(ctx, origin)
		if probeErr != nil {
			return nil, contentType, report, protectedHostsErr(probeErr)
		}
		plan.ProtectedHosts = hosts
		plan.CenterProbeURL = probeURL
		plan.RuleSetURL = func(key, format string) string {
			return origin + "/sub/" + l.Token + "/ruleset/" + url.PathEscape(key) + "?format=" + url.QueryEscape(format)
		}
		switch target {
		case "surge":
			plan.ManagedURL = origin + "/sub/" + l.Token + "?target=surge"
		case "shadowrocket":
			plan.GroupURL = func(key string) string { return origin + "/sub/" + l.Token + "/group/" + url.PathEscape(key) }
		}
		body, contentType, report, err = subout.RenderPlanDetailed(items, target, plan)
		if target == "base64" && err == nil {
			// Usage labels are not nodes and must not make an empty subscription importable.
			decoded, decodeErr := base64.StdEncoding.DecodeString(string(body))
			if decodeErr != nil {
				return nil, contentType, report, decodeErr
			}
			links := append(subscriptionInfoLinks(u, l), string(decoded))
			body = []byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n"))))
		}
	}
	if len(p.snapshotWarnings) > 0 {
		report.Warnings = append(report.Warnings, p.snapshotWarnings...)
	}
	return body, contentType, report, err
}

func (s *Server) subscriptionCompatibility(c *gin.Context, u *ent.User, l *ent.Link, p planned) []subout.CompatibilityReport {
	reports := make([]subout.CompatibilityReport, 0, len(subout.Formats))
	for _, target := range subout.Formats {
		_, _, report, err := s.renderSubscriptionDetailed(c, u, l, p, target)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "subscription compatibility check failed", "trace", c.GetString("trace_id"), "target", target, "err", redact(err.Error()))
		}
		reports = append(reports, report)
	}
	return reports
}

func recordSubscriptionCompatibility(ctx context.Context, report subout.CompatibilityReport) {
	if len(report.ExcludedNodes) == 0 && len(report.AffectedGroups) == 0 && len(report.AffectedRules) == 0 && len(report.Warnings) == 0 {
		return
	}
	counts := map[string]int{}
	for _, node := range report.ExcludedNodes {
		counts[node.ReasonCode]++
	}
	slog.InfoContext(ctx, "subscription conversion", "trace", taskTrace(ctx), "target", report.Target,
		"included", report.IncludedNodes, "excluded", len(report.ExcludedNodes), "groups", len(report.AffectedGroups), "rules", len(report.AffectedRules), "warnings", len(report.Warnings), "reasons", counts)
}

func (s *Server) previewSubscription(c *gin.Context) {
	u, ok := s.proxySubject(c, false)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(c.Query("link_id"))
	q := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID))
	if id > 0 {
		q.Where(link.IDEQ(id))
	}
	l, err := q.Order(ent.Asc(link.FieldID)).First(c.Request.Context())
	if ent.IsNotFound(err) {
		failure(c, 404, "subscription_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	target := c.DefaultQuery("target", "clash")
	entries, err := s.linkEntries(c.Request.Context(), u, l)
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	p, err := s.planEntries(c.Request.Context(), u, entries, true)
	if err != nil {
		failInternal(c, 503, "subscription_unavailable", err)
		return
	}
	if len(p.Entries) == 0 {
		failure(c, 422, "subscription_no_nodes")
		return
	}
	body, contentType, report, err := s.renderSubscriptionDetailed(c, u, l, p, target)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failure(c, 422, "format_conversion_failed")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"body": string(body), "content_type": contentType, "link_id": l.ID, "link_name": l.Name, "target": target, "compatibility": []subout.CompatibilityReport{report}})
}

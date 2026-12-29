package center

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/publicnet"
)

// 中心公共地址：安装时不填域名。管理员第一次经 HTTPS 域名打开控制台时由前端写入；
// 之后访问地址与记录不同，由管理员确认后更新，已配对的 Gate 经心跳收到新地址后自行切换。
// 订阅地址与「添加 Gate」命令都用这个地址，未记录时退回按请求推导。
const (
	originSettingKey          = "center-origin"
	gateOriginSettingKey      = "gate-origin"
	gateCenterSwitchKeyPrefix = "gate-center-switch:"
	gateCenterSwitchTTL       = 24 * time.Hour
	gateOriginProbeTimeout    = 5 * time.Second
)

type gateOriginCache struct {
	mu     sync.Mutex
	value  string
	loaded bool
}

// requireHTTPS 拒绝经公网或反代的明文请求：中心必须配好 HTTPS 才能使用。
// 直接来自本机回环、不带转发头的请求（SSH 隧道、本地开发、单机角色的本机 Gate）不受限。
func requireHTTPS(c *gin.Context) {
	if requestSecure(c.Request) || directLoopback(c) || c.Request.URL.Path == "/healthz" {
		c.Next()
		return
	}
	if strings.HasPrefix(c.Request.URL.Path, "/api/") {
		failDetail(c, 403, "https_required", "中心只接受 HTTPS 访问，请先在反代上配置证书", nil)
		return
	}
	c.Data(403, "text/plain; charset=utf-8", []byte("中心只接受 HTTPS 访问，请先在反代上配置证书。\n"))
	c.Abort()
}

// normalizedHost 统一规范化主机名（转小写并去掉 DNS 绝对域名末尾的根点），供地址登记与安装校验共用。
func normalizedHost(host string) string {
	return strings.TrimRight(strings.ToLower(host), ".")
}

func isLoopbackOrUnspecifiedHost(host string) bool {
	h := normalizedHost(host)
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

// domainOrigin 判断是否为可记录的公共地址：HTTPS + 域名（不是 IP、localhost 或单标签主机名）。
func domainOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !validHost(u.Host) {
		return false
	}
	h := normalizedHost(u.Hostname())
	return net.ParseIP(h) == nil && !isLoopbackOrUnspecifiedHost(h) && strings.Contains(h, ".")
}

func (s *Server) loadCenterOrigin(ctx context.Context) (string, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(originSettingKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	v, _ := row.Value["origin"].(string)
	return v, nil
}

// centerOriginChecked 返回已记录的公共地址；只有读取成功或明确未设置（IsNotFound）时才缓存，读取出错时不缓存且允许后续重试。
func (s *Server) centerOriginChecked(ctx context.Context) (string, error) {
	s.origin.Lock()
	if s.origin.loaded {
		v := s.origin.value
		s.origin.Unlock()
		return v, nil
	}
	store := s.Store
	s.origin.Unlock()
	if store == nil {
		return "", nil
	}
	v, err := s.loadCenterOrigin(ctx)
	if err != nil {
		return "", err
	}
	s.origin.Lock()
	if !s.origin.loaded {
		s.origin.value, s.origin.loaded = v, true
	}
	out := s.origin.value
	s.origin.Unlock()
	return out, nil
}

// centerOrigin 返回已记录的公共地址（未记录为空）；结果缓存在内存，心跳每次都会读。
func (s *Server) centerOrigin(ctx context.Context) string {
	v, _ := s.centerOriginChecked(ctx)
	return v
}

func (s *Server) loadGateOrigin(ctx context.Context) (string, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(gateOriginSettingKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	v, _ := row.Value["origin"].(string)
	return strings.TrimRight(strings.TrimSpace(v), "/"), nil
}

// gateOriginChecked 返回已配置的 Gate 专用中心地址；只有读取成功或明确未设置时才缓存，读取出错时不缓存且允许后续重试。
func (s *Server) gateOriginChecked(ctx context.Context) (string, error) {
	if s.Store == nil {
		return "", nil
	}
	cache := &s.gateOrigin
	cache.mu.Lock()
	if cache.loaded {
		v := cache.value
		cache.mu.Unlock()
		return v, nil
	}
	cache.mu.Unlock()
	v, err := s.loadGateOrigin(ctx)
	if err != nil {
		return "", err
	}
	cache.mu.Lock()
	if !cache.loaded {
		cache.value, cache.loaded = v, true
	}
	out := cache.value
	cache.mu.Unlock()
	return out, nil
}

func (s *Server) gateOriginEffectiveChecked(ctx context.Context) (string, error) {
	configured, err := s.gateOriginChecked(ctx)
	if err != nil {
		return "", err
	}
	if configured != "" {
		return configured, nil
	}
	return s.centerOriginChecked(ctx)
}

// gateOriginEffective 返回 Gate 实际应连接的中心地址；未配置 gate_origin 时回落到 centerOrigin。
func (s *Server) gateOriginEffective(ctx context.Context) string {
	v, _ := s.gateOriginEffectiveChecked(ctx)
	return v
}

func checkGateOriginRedirect(req *http.Request, _ []*http.Request) error {
	if _, err := publicnet.URL(req.URL.String()); err != nil {
		return err
	}
	return http.ErrUseLastResponse
}

func probeGateOriginWith(ctx context.Context, origin string, resolver publicnet.Resolver, dialer *net.Dialer) error {
	probeCtx, cancel := context.WithTimeout(ctx, gateOriginProbeTimeout)
	defer cancel()
	u, err := publicnet.URL(origin)
	if err != nil {
		return err
	}
	if u.Scheme != "https" {
		return fmt.Errorf("public_url_invalid")
	}
	if _, err := publicnet.Resolve(probeCtx, u.Hostname(), resolver); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, origin+"/healthz", nil)
	if err != nil {
		return err
	}
	if dialer == nil {
		dialer = &net.Dialer{Timeout: gateOriginProbeTimeout}
	}
	client := &http.Client{
		Timeout: gateOriginProbeTimeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (publicnet.Transport{Resolver: resolver, Dialer: dialer}).DialContext,
			TLSHandshakeTimeout: gateOriginProbeTimeout,
		},
		CheckRedirect: checkGateOriginRedirect,
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func defaultProbeGateOrigin(ctx context.Context, origin string) error {
	return probeGateOriginWith(ctx, origin, nil, nil)
}

func (s *Server) saveGateCenterSwitch(ctx context.Context, gateID int, status *contracts.CenterSwitchStatus) error {
	if s.Store == nil || s.Store.Transient == nil {
		return nil
	}
	key := gateCenterSwitchKeyPrefix + itoa(gateID)
	existing, found, err := s.Store.Transient.Get(ctx, key)
	if err != nil {
		return err
	}
	if status == nil {
		if !found {
			return nil
		}
		return s.Store.Transient.Del(ctx, key)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	if found && existing == string(raw) {
		return nil
	}
	return s.Store.Transient.Set(ctx, key, string(raw), gateCenterSwitchTTL)
}

func (s *Server) loadGateCenterSwitch(ctx context.Context, gateID int) (*contracts.CenterSwitchStatus, error) {
	if s.Store == nil || s.Store.Transient == nil {
		return nil, nil
	}
	raw, ok, err := s.Store.Transient.Get(ctx, gateCenterSwitchKeyPrefix+itoa(gateID))
	if err != nil || !ok {
		return nil, err
	}
	var out contracts.CenterSwitchStatus
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Server) siteOriginChecked(c *gin.Context) (string, error) {
	if o, err := s.centerOriginChecked(c.Request.Context()); err != nil {
		return "", err
	} else if o != "" {
		return o, nil
	}
	return requestOrigin(c.Request), nil
}

// siteOrigin 是对外展示的地址：优先用记录的公共地址，未记录时按请求推导。
func (s *Server) siteOrigin(c *gin.Context) string {
	v, _ := s.siteOriginChecked(c)
	return v
}

// reachableHTTPSOrigin 判断中心地址能否被远端 VPS 通过 HTTPS 访问：必须是公网、非回环、非未指定地址的 HTTPS 源。
func reachableHTTPSOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if origin == "" || err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !validHost(u.Host) {
		return false
	}
	h := normalizedHost(u.Hostname())
	if isLoopbackOrUnspecifiedHost(h) {
		return false
	}
	if ip := net.ParseIP(h); ip != nil && !publicAddr(ip) {
		return false
	}
	return true
}

func (s *Server) originRoutes(admin *gin.RouterGroup) {
	admin.GET("/center-origin", s.getCenterOrigin)
	admin.PUT("/center-origin", s.putCenterOrigin)
	admin.GET("/gate-origin", s.getGateOrigin)
	admin.PUT("/gate-origin", s.putGateOrigin)
}

// pendingGates 是仍连接其他地址的 Gate（单机角色经回环连接，不需要切换）。
func (s *Server) pendingGates(ctx context.Context, origin string) ([]gin.H, error) {
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := []gin.H{}
	for _, g := range gates {
		if origin == "" || g.CenterURL == origin || loopbackOrigin(g.CenterURL) {
			continue
		}
		out = append(out, gin.H{"id": g.ID, "name": g.Name, "center_url": g.CenterURL})
	}
	return out, nil
}

func loopbackOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := normalizedHost(u.Hostname())
	ip := net.ParseIP(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || ip != nil && ip.IsLoopback()
}

// SetOriginForTest 让隔离验收把实测目标指到本机 HTTPS，并绕过「只能记录当前域名」的页面限制。
func (s *Server) SetOriginForTest(origin string) {
	s.origin.Lock()
	s.origin.value, s.origin.loaded = origin, true
	s.origin.Unlock()
}

func (s *Server) getCenterOrigin(c *gin.Context) {
	ctx := c.Request.Context()
	origin, err := s.centerOriginChecked(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	current := requestOrigin(c.Request)
	effective, err := s.gateOriginEffectiveChecked(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	pending, err := s.pendingGates(ctx, effective)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, gin.H{"origin": origin, "current": current, "recordable": domainOrigin(current), "pending_gates": pending})
}

type gateOriginGateView struct {
	ID         int        `json:"id"`
	Name       string     `json:"name"`
	CenterURL  string     `json:"center_url"`
	Version    string     `json:"version"`
	State      string     `json:"state"`
	Target     string     `json:"target"`
	Error      string     `json:"error"`
	ReportedAt *time.Time `json:"reported_at"`
}

type gateOriginView struct {
	GateOrigin    string               `json:"gate_origin"`
	CenterOrigin  string               `json:"center_origin"`
	Effective     string               `json:"effective"`
	CenterVersion string               `json:"center_version"`
	Gates         []gateOriginGateView `json:"gates"`
}

func (s *Server) buildGateOriginView(ctx context.Context, configured, centerOrigin string) (gateOriginView, error) {
	effective := configured
	if effective == "" {
		effective = centerOrigin
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		return gateOriginView{}, err
	}
	now := time.Now().UTC()
	items := make([]gateOriginGateView, 0, len(gates))
	for _, g := range gates {
		item := gateOriginGateView{
			ID:        g.ID,
			Name:      g.Name,
			CenterURL: g.CenterURL,
			Version:   g.Version,
		}
		if loopbackOrigin(g.CenterURL) {
			item.State = "loopback"
			items = append(items, item)
			continue
		}
		seen, seenErr := s.effectiveGateSeenAt(ctx, g)
		sw, swErr := s.loadGateCenterSwitch(ctx, g.ID)
		if swErr != nil {
			sw = nil
		}
		switch {
		case seenErr != nil || seen == nil:
			item.State = "unknown"
		case now.Sub(*seen) > gateOnlineTTL:
			item.State = "offline"
		case effective != "" && g.CenterURL == effective:
			item.State = "connected"
		case effective != "" && sw != nil && sw.Target == effective && sw.RolledBack:
			item.State = "rolled_back"
			item.Target = sw.Target
			item.Error = sw.Error
			if !sw.At.IsZero() {
				at := sw.At.UTC()
				item.ReportedAt = &at
			}
		case effective != "" && sw != nil && sw.Target == effective && sw.Error != "":
			item.State = "switch_failed"
			item.Target = sw.Target
			item.Error = sw.Error
			if !sw.At.IsZero() {
				at := sw.At.UTC()
				item.ReportedAt = &at
			}
		case g.Version != buildinfo.Version:
			item.State = "pending_upgrade"
		default:
			item.State = "switching"
		}
		items = append(items, item)
	}
	return gateOriginView{
		GateOrigin:    configured,
		CenterOrigin:  centerOrigin,
		Effective:     effective,
		CenterVersion: buildinfo.Version,
		Gates:         items,
	}, nil
}

func (s *Server) getGateOrigin(c *gin.Context) {
	ctx := c.Request.Context()
	configured, err := s.gateOriginChecked(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	centerOrigin, err := s.centerOriginChecked(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	view, err := s.buildGateOriginView(ctx, configured, centerOrigin)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) putGateOrigin(c *gin.Context) {
	ctx := c.Request.Context()
	finish := operationStage(ctx, "gate.origin.set")
	var req struct {
		GateOrigin string `json:"gate_origin"`
	}
	if !bind(c, &req) {
		finish(fmt.Errorf("invalid request body"))
		return
	}
	next := strings.TrimRight(strings.TrimSpace(req.GateOrigin), "/")
	centerOrigin, err := s.centerOriginChecked(ctx)
	if err != nil {
		finish(err)
		failInternal(c, 503, "query_failed", err)
		return
	}
	if next != "" {
		if !reachableHTTPSOrigin(next) {
			finish(fmt.Errorf("invalid_gate_origin"))
			failDetail(c, http.StatusUnprocessableEntity, "invalid_gate_origin", "VPS 专用地址必须是可从远端访问的公网 HTTPS 地址（不含路径或查询参数，不能是回环或内网地址）", nil)
			return
		}
		if centerOrigin != "" && next == strings.TrimRight(centerOrigin, "/") {
			finish(fmt.Errorf("invalid_gate_origin_same_as_center"))
			failDetail(c, http.StatusUnprocessableEntity, "invalid_gate_origin", "VPS 专用地址不能与中心公共地址相同", nil)
			return
		}
		if probeErr := s.probeGateOriginFn()(ctx, next); probeErr != nil {
			finish(probeErr)
			failDetail(c, http.StatusUnprocessableEntity, "gate_origin_unreachable", fmt.Sprintf("中心访问 %s/healthz 失败：%v", next, probeErr), nil)
			return
		}
	}
	var (
		before      string
		auditAction string
		sameCenter  bool
		saveErr     bool
	)
	err = s.Store.Lock.Do(ctx, gateOriginSettingKey, func(ctx context.Context) error {
		curCenter, loadErr := s.centerOriginChecked(ctx)
		if loadErr != nil {
			return loadErr
		}
		centerOrigin = curCenter
		if next != "" && centerOrigin != "" && next == strings.TrimRight(centerOrigin, "/") {
			sameCenter = true
			return fmt.Errorf("invalid_gate_origin_same_as_center")
		}
		before, loadErr = s.loadGateOrigin(ctx)
		if loadErr != nil {
			return loadErr
		}
		if before == next {
			return nil
		}
		if next == "" {
			_, loadErr = s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(gateOriginSettingKey)).Exec(ctx)
		} else {
			loadErr = s.Store.Ent.Setting.Create().SetKey(gateOriginSettingKey).SetValue(map[string]any{"origin": next}).
				OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
		}
		if loadErr != nil {
			saveErr = true
			return loadErr
		}
		cache := &s.gateOrigin
		cache.mu.Lock()
		cache.value, cache.loaded = next, true
		cache.mu.Unlock()
		auditAction = "center.gate_origin.change"
		if before == "" {
			auditAction = "center.gate_origin.set"
		} else if next == "" {
			auditAction = "center.gate_origin.clear"
		}
		return nil
	})
	if err != nil {
		finish(err)
		switch {
		case sameCenter:
			failDetail(c, http.StatusUnprocessableEntity, "invalid_gate_origin", "VPS 专用地址不能与中心公共地址相同", nil)
		case saveErr:
			failInternal(c, http.StatusInternalServerError, "save_failed", err)
		default:
			failInternal(c, http.StatusServiceUnavailable, "query_failed", err)
		}
		return
	}
	if auditAction != "" {
		s.audit(c, auditAction, before+" → "+next, "ok")
	}
	view, err := s.buildGateOriginView(ctx, next, centerOrigin)
	if err != nil {
		finish(err)
		failInternal(c, 503, "query_failed", err)
		return
	}
	finish(nil)
	c.JSON(http.StatusOK, view)
}

// putCenterOrigin 只能记录管理员此刻正在访问的地址，不能填任意值。
// 更改已记录的地址会影响订阅地址和全部 Gate，写审计。
func (s *Server) putCenterOrigin(c *gin.Context) {
	var req struct {
		Origin string `json:"origin"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	current := requestOrigin(c.Request)
	if req.Origin != current || !domainOrigin(current) {
		failDetail(c, 400, "invalid_origin", "只能记录当前正在访问的 HTTPS 域名地址", nil)
		return
	}
	before, err := s.centerOriginChecked(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if before == current {
		c.JSON(200, gin.H{"origin": current})
		return
	}
	err = s.Store.Ent.Setting.Create().SetKey(originSettingKey).SetValue(map[string]any{"origin": current}).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.origin.Lock()
	s.origin.value, s.origin.loaded = current, true
	s.origin.Unlock()
	action := "center.origin.set"
	if before != "" {
		action = "center.origin.change"
	}
	s.audit(c, action, before+" → "+current, "ok")
	c.JSON(http.StatusOK, gin.H{"origin": current})
}

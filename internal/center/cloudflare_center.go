package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

const (
	cfCenterAccessKey = "cf-center-access"

	cfPermZoneRead   = "区域读取（Zone · Zone · Read）"
	cfPermSettingsRd = "区域设置读取（Zone · Zone Settings · Read）"
	cfPermDNSEdit    = "DNS 编辑（Zone · DNS · Edit）"
	cfPermWAFEdit    = "WAF 规则编辑（Zone · Zone WAF · Edit）"
)

type cfCenterAccess struct {
	TestHostname string               `json:"test_hostname"`
	Main         *cfCenterRecordState `json:"main,omitempty"`
	Test         *cfCenterRecordState `json:"test,omitempty"`
	WAF          *cfWAFSkipState      `json:"waf,omitempty"`
	Zone         cfZoneFacts          `json:"zone"`
	Missing      []string             `json:"missing,omitempty"` // 最近一次检查的中文缺项
	CheckedAt    *time.Time           `json:"checked_at,omitempty"`
	LastError    string               `json:"last_error,omitempty"`
}

type cfCenterRecordState struct {
	Hostname        string    `json:"hostname"`
	RecordID        string    `json:"record_id"`
	Created         bool      `json:"created"` // true=Weir 新建，关闭时删除；false=接管已有记录，关闭时恢复 OriginalProxied
	OriginalProxied bool      `json:"original_proxied"`
	Proxied         bool      `json:"proxied"`
	IP              string    `json:"ip"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type cfWAFSkipState struct {
	RulesetID   string    `json:"ruleset_id"`
	RuleID      string    `json:"rule_id"`
	Hosts       []string  `json:"hosts"`
	InstalledAt time.Time `json:"installed_at"`
}

type cfZoneFacts struct {
	Plan    string `json:"plan"`     // free|pro|business|enterprise|unknown
	SSLMode string `json:"ssl_mode"` // off|flexible|full|strict|unknown
}

// cfCenterAccessStored 在不改变契约结构体字段的前提下，将最近一次 WAF 核对状态一并原子存盘。
type cfCenterAccessStored struct {
	cfCenterAccess
	WAFStatus string `json:"waf_status,omitempty"`
	WAFError  string `json:"waf_error,omitempty"`
}

type cfCenterError struct {
	status int
	code   string
	msg    string
	extra  gin.H
}

func (e *cfCenterError) Error() string { return e.msg }

func newCFCenterError(status int, code, msg string, extra gin.H) *cfCenterError {
	return &cfCenterError{status: status, code: code, msg: msg, extra: extra}
}

func cfCenterFail(c *gin.Context, status int, code, msg string, extra gin.H) {
	failDetail(c, status, code, msg, extra)
}

func respondCFCenterErr(c *gin.Context, err error) {
	var ce *cfCenterError
	if errors.As(err, &ce) {
		cfCenterFail(c, ce.status, ce.code, ce.msg, ce.extra)
		return
	}
	if errors.Is(err, errCFUnconfigured) {
		cfCenterFail(c, 422, "cloudflare_not_configured", "尚未配置并启用 Cloudflare 账号", nil)
		return
	}
	cfCenterFail(c, 502, "cloudflare_failed", trimErr(err), nil)
}

func (s *Server) readCFCenterAccessStored(ctx context.Context) (cfCenterAccessStored, error) {
	var st cfCenterAccessStored
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(cfCenterAccessKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	raw, err := json.Marshal(row.Value)
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	return st, err
}

func (s *Server) readCFCenterAccess(ctx context.Context) (cfCenterAccess, error) {
	st, err := s.readCFCenterAccessStored(ctx)
	return st.cfCenterAccess, err
}

func (s *Server) saveCFCenterAccessStored(ctx context.Context, st cfCenterAccessStored) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil {
		return err
	}
	err = s.Store.Ent.Setting.Create().SetKey(cfCenterAccessKey).SetValue(value).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	if err == nil {
		s.invalidateCFEdge()
	}
	return err
}

func (s *Server) saveCFCenterAccess(ctx context.Context, st cfCenterAccess) error {
	cur, err := s.readCFCenterAccessStored(ctx)
	if err != nil {
		return err
	}
	cur.cfCenterAccess = st
	return s.saveCFCenterAccessStored(ctx, cur)
}

func cfCenterAccessActive(st cfCenterAccess) bool {
	if st.Main != nil && st.Main.Proxied {
		return true
	}
	if st.Test != nil && st.Test.Proxied {
		return true
	}
	return st.WAF != nil && st.WAF.RuleID != ""
}

// cfEdgeHosts 返回已开橙云、要求「只放行 CF 与 Gate」的中心主机名（小写、无端口）；未配置或未开橙云时为空。
func (s *Server) cfEdgeHosts(ctx context.Context) ([]string, error) {
	st, err := s.readCFCenterAccess(ctx)
	if err != nil {
		return nil, err
	}
	var hosts []string
	seen := map[string]bool{}
	for _, rec := range []*cfCenterRecordState{st.Main, st.Test} {
		if rec == nil || !rec.Proxied {
			continue
		}
		h := normalizedHost(rec.Hostname)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		hosts = append(hosts, h)
	}
	return hosts, nil
}

func cfCenterMainHostname(origin string) string {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	h := normalizedHost(u.Hostname())
	if h == "" || net.ParseIP(h) != nil || isLoopbackOrUnspecifiedHost(h) {
		return ""
	}
	return h
}

func isCFHostnameInZone(zoneName, hostname string) bool {
	zoneName = normalizedHost(zoneName)
	hostname = normalizedHost(hostname)
	if zoneName == "" || hostname == "" || len(hostname) > 253 || net.ParseIP(hostname) != nil {
		return false
	}
	if hostname == zoneName {
		return true
	}
	label, ok := strings.CutSuffix(hostname, "."+zoneName)
	if !ok || label == "" {
		return false
	}
	for _, part := range strings.Split(label, ".") {
		if !cfDNSLabel(part) {
			return false
		}
	}
	return true
}

func cfPermissionDenied(err error) bool {
	var apiErr *cfAPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Status == http.StatusForbidden {
		return true
	}
	for _, code := range apiErr.Codes {
		if code == 10000 || code == 9109 {
			return true
		}
	}
	return false
}

func cfMissingPermErr(missing []string) *cfCenterError {
	msg := "缺少 Cloudflare 权限：" + strings.Join(missing, "、")
	return newCFCenterError(422, "cf_permission_missing", msg, gin.H{"missing": missing})
}

func cfNormalizePlan(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "free", "pro", "business", "enterprise":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "unknown"
	}
}

func cfNormalizeSSLMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "flexible", "full", "strict":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "unknown"
	}
}

type cfProbeResult struct {
	zone           cfZoneFacts
	missing        []string
	rulesetMissing bool
	ruleset        cfWAFRuleset
	wafStatus      string
	wafError       string
}

func (s *Server) cfProbeZone(ctx context.Context, a cfAccount, existingWAF *cfWAFSkipState) cfProbeResult {
	res := cfProbeResult{
		zone: cfZoneFacts{Plan: "unknown", SSLMode: "unknown"},
	}
	addMissing := func(perm string) {
		if !slices.Contains(res.missing, perm) {
			res.missing = append(res.missing, perm)
		}
	}

	var zoneInfo struct {
		Plan struct {
			LegacyID string `json:"legacy_id"`
		} `json:"plan"`
	}
	if err := s.cfAPI(ctx, a.Token, http.MethodGet, "/zones/"+url.PathEscape(a.ZoneID), nil, &zoneInfo); err != nil {
		if cfPermissionDenied(err) {
			addMissing(cfPermZoneRead)
		}
	} else {
		res.zone.Plan = cfNormalizePlan(zoneInfo.Plan.LegacyID)
	}

	var sslInfo struct {
		Value string `json:"value"`
	}
	if err := s.cfAPI(ctx, a.Token, http.MethodGet, "/zones/"+url.PathEscape(a.ZoneID)+"/settings/ssl", nil, &sslInfo); err != nil {
		if cfPermissionDenied(err) {
			addMissing(cfPermSettingsRd)
		}
	} else {
		res.zone.SSLMode = cfNormalizeSSLMode(sslInfo.Value)
	}

	var records []cfRecord
	if err := s.cfRequest(ctx, a, http.MethodGet, "?per_page=1", nil, &records); err != nil {
		if cfPermissionDenied(err) {
			addMissing(cfPermDNSEdit)
		}
	}

	entrypointPath := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/phases/" + cfWAFPhaseCustom + "/entrypoint"
	if err := s.cfAPI(ctx, a.Token, http.MethodGet, entrypointPath, nil, &res.ruleset); err != nil {
		var apiErr *cfAPIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			res.rulesetMissing = true
			if existingWAF != nil && existingWAF.RuleID != "" {
				res.wafStatus = "missing"
				res.wafError = "Cloudflare 上未找到对应的 WAF 规则集"
			} else {
				res.wafStatus = "not_installed"
			}
		} else if cfPermissionDenied(err) {
			addMissing(cfPermWAFEdit)
			if existingWAF != nil && existingWAF.RuleID != "" {
				res.wafStatus = "error"
				res.wafError = cfPermWAFEdit
			}
		} else if existingWAF != nil && existingWAF.RuleID != "" {
			res.wafStatus = "error"
			res.wafError = trimErr(err)
		}
	} else if existingWAF != nil && existingWAF.RuleID != "" {
		found := false
		for _, r := range res.ruleset.Rules {
			if r.ID == existingWAF.RuleID {
				found = true
				break
			}
		}
		if found {
			res.wafStatus = "installed"
		} else {
			res.wafStatus = "missing"
			res.wafError = "Cloudflare 上未找到已安装的 WAF 跳过规则"
		}
	} else {
		res.wafStatus = "not_installed"
	}

	return res
}

func (s *Server) applyProbeToStored(st *cfCenterAccessStored, probe cfProbeResult) {
	now := time.Now().UTC()
	st.Zone = probe.zone
	st.Missing = probe.missing
	st.CheckedAt = &now
	if probe.wafStatus != "" {
		st.WAFStatus = probe.wafStatus
		st.WAFError = probe.wafError
	}
}

func (s *Server) cfCenterAccessView(ctx context.Context, a cfAccount, st cfCenterAccessStored) gin.H {
	configured := a.Enabled && a.Token != "" && a.ZoneID != "" && a.ZoneName != ""
	hostname := cfCenterMainHostname(s.centerOrigin(ctx))
	wafStatus := "not_installed"
	var ruleID, rulesetID string
	hosts := []string{}
	var installedAt any
	wafErr := ""
	if st.WAF != nil && st.WAF.RuleID != "" {
		ruleID = st.WAF.RuleID
		rulesetID = st.WAF.RulesetID
		if len(st.WAF.Hosts) > 0 {
			hosts = st.WAF.Hosts
		}
		installedAt = st.WAF.InstalledAt
		switch st.WAFStatus {
		case "missing", "error":
			wafStatus = st.WAFStatus
			wafErr = st.WAFError
		default:
			wafStatus = "installed"
		}
	} else if st.WAFStatus == "error" && st.WAFError != "" {
		wafStatus = "error"
		wafErr = st.WAFError
	}
	notes := []string{}
	if st.Zone.Plan == "free" {
		notes = append(notes, cfWAFFreeBotNote)
	}
	missing := st.Missing
	if missing == nil {
		missing = []string{}
	}
	var checkedAt any
	if st.CheckedAt != nil {
		checkedAt = st.CheckedAt
	}
	return gin.H{
		"configured":    configured,
		"hostname":      hostname,
		"test_hostname": st.TestHostname,
		"main":          st.Main,
		"test":          st.Test,
		"waf": gin.H{
			"status":       wafStatus,
			"rule_id":      ruleID,
			"ruleset_id":   rulesetID,
			"hosts":        hosts,
			"installed_at": installedAt,
			"error":        wafErr,
			"notes":        notes,
		},
		"zone": gin.H{
			"plan":     st.Zone.Plan,
			"ssl_mode": st.Zone.SSLMode,
		},
		"missing":    missing,
		"checked_at": checkedAt,
		"last_error": st.LastError,
	}
}

func (s *Server) requireCFAccountAndOrigin(ctx context.Context) (cfAccount, string, error) {
	a, err := s.readCFAccount(ctx)
	if err != nil {
		return a, "", err
	}
	if !a.Enabled || a.Token == "" || a.ZoneID == "" || a.ZoneName == "" {
		return a, "", newCFCenterError(422, "cloudflare_not_configured", "尚未配置并启用 Cloudflare 账号", nil)
	}
	mainHost := cfCenterMainHostname(s.centerOrigin(ctx))
	if mainHost == "" {
		return a, "", newCFCenterError(422, "center_origin_missing", "中心尚未记录 HTTPS 公共地址", nil)
	}
	return a, mainHost, nil
}

func (s *Server) saveCFCenterLastError(ctx context.Context, st cfCenterAccessStored, msg string) {
	st.LastError = msg
	if err := s.saveCFCenterAccessStored(context.WithoutCancel(ctx), st); err != nil {
		operationStage(ctx, "cf.center.last_error.save")(err)
	}
}

func (s *Server) getCFCenterAccess(c *gin.Context) {
	ctx := c.Request.Context()
	a, err := s.readCFAccount(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	st, err := s.readCFCenterAccessStored(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.JSON(200, s.cfCenterAccessView(ctx, a, st))
}

func (s *Server) putCFCenterAccess(c *gin.Context) {
	var req struct {
		TestHostname string `json:"test_hostname"`
	}
	if !bindAdminSettings(c, &req) {
		return
	}
	ctx := c.Request.Context()
	var view gin.H
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, mainHost, err := s.requireCFAccountAndOrigin(ctx)
		if err != nil {
			return err
		}
		st, err := s.readCFCenterAccessStored(ctx)
		if err != nil {
			return err
		}
		raw := strings.TrimSpace(req.TestHostname)
		newHost := ""
		if raw != "" {
			if strings.ContainsAny(raw, ":/ \t\r\n") {
				return newCFCenterError(422, "invalid_test_hostname", "测试子域名必须是合法主机名（不含协议、端口或路径）", nil)
			}
			newHost = normalizedHost(raw)
			if newHost == mainHost {
				return newCFCenterError(422, "invalid_test_hostname", "测试子域名不能与中心主机名相同", nil)
			}
			if !isCFHostnameInZone(a.ZoneName, newHost) {
				return newCFCenterError(422, "cf_host_out_of_zone", fmt.Sprintf("测试子域名 %s 不在当前 Cloudflare 区域（%s）内", newHost, a.ZoneName), nil)
			}
		}
		if newHost != st.TestHostname && st.Test != nil && st.Test.RecordID != "" {
			return newCFCenterError(409, "cf_test_record_active", "先关闭测试子域名橙云再改名", nil)
		}
		if newHost != st.TestHostname && st.WAF != nil && st.WAF.RuleID != "" && st.WAF.RulesetID != "" {
			hosts := cfWAFTargetHosts(mainHost, newHost)
			if err := s.cfPatchWAFSkipRule(ctx, a, st.WAF.RulesetID, st.WAF.RuleID, hosts); err != nil {
				if cfPermissionDenied(err) {
					st.Missing = []string{cfPermWAFEdit}
					s.saveCFCenterLastError(ctx, st, "缺少 Cloudflare 权限："+cfPermWAFEdit)
					return cfMissingPermErr([]string{cfPermWAFEdit})
				}
				s.saveCFCenterLastError(ctx, st, trimErr(err))
				return err
			}
			st.WAF.Hosts = hosts
		}
		st.TestHostname = newHost
		st.LastError = ""
		if err := s.saveCFCenterAccessStored(ctx, st); err != nil {
			return err
		}
		view = s.cfCenterAccessView(ctx, a, st)
		return nil
	})
	if err != nil {
		s.audit(c, "cf.center.config", cfCenterAccessKey, "failed")
		respondCFCenterErr(c, err)
		return
	}
	s.audit(c, "cf.center.config", cfCenterAccessKey, "ok")
	c.JSON(200, view)
}

func (s *Server) checkCFCenterAccess(c *gin.Context) {
	ctx := c.Request.Context()
	var err error
	finish := operationStage(ctx, "cf.center.check")
	defer func() { finish(err) }()

	var view gin.H
	err = s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, _, err := s.requireCFAccountAndOrigin(ctx)
		if err != nil {
			return err
		}
		st, err := s.readCFCenterAccessStored(ctx)
		if err != nil {
			return err
		}
		probe := s.cfProbeZone(ctx, a, st.WAF)
		s.applyProbeToStored(&st, probe)
		if len(probe.missing) > 0 {
			st.LastError = "缺少 Cloudflare 权限：" + strings.Join(probe.missing, "、")
		} else {
			st.LastError = ""
		}
		if err := s.saveCFCenterAccessStored(ctx, st); err != nil {
			return err
		}
		view = s.cfCenterAccessView(ctx, a, st)
		return nil
	})
	if err != nil {
		s.audit(c, "cf.center.check", cfCenterAccessKey, "failed")
		respondCFCenterErr(c, err)
		return
	}
	s.audit(c, "cf.center.check", cfCenterAccessKey, "ok")
	c.JSON(200, view)
}

func (s *Server) proxyCFCenterAccess(c *gin.Context) {
	var req struct {
		Target  string `json:"target"`
		Proxied *bool  `json:"proxied"`
	}
	if !bindAdminSettings(c, &req) {
		return
	}
	if (req.Target != "test" && req.Target != "main") || req.Proxied == nil {
		failure(c, 400, "invalid_request")
		return
	}
	proxied := *req.Proxied
	auditAction := "cf.center.proxy.on"
	if !proxied {
		auditAction = "cf.center.proxy.off"
	}
	ctx := c.Request.Context()
	var err error
	finish := operationStage(ctx, "cf.center.proxy", "target", req.Target, "proxied", proxied)
	defer func() { finish(err) }()

	var view gin.H
	err = s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, mainHost, err := s.requireCFAccountAndOrigin(ctx)
		if err != nil {
			return err
		}
		st, err := s.readCFCenterAccessStored(ctx)
		if err != nil {
			return err
		}
		if proxied {
			if err := s.enableCFCenterProxy(ctx, a, &st, mainHost, req.Target); err != nil {
				return err
			}
		} else {
			if err := s.disableCFCenterProxy(ctx, a, &st, req.Target); err != nil {
				return err
			}
		}
		st.LastError = ""
		if err := s.saveCFCenterAccessStored(ctx, st); err != nil {
			return err
		}
		view = s.cfCenterAccessView(ctx, a, st)
		return nil
	})
	if err != nil {
		s.audit(c, auditAction, cfCenterAccessKey+":"+req.Target, "failed")
		respondCFCenterErr(c, err)
		return
	}
	s.audit(c, auditAction, cfCenterAccessKey+":"+req.Target, "ok")
	c.JSON(200, view)
}

func (s *Server) enableCFCenterProxy(ctx context.Context, a cfAccount, st *cfCenterAccessStored, mainHost, target string) error {
	targetHost := mainHost
	if target == "test" {
		if st.TestHostname == "" {
			return newCFCenterError(422, "cf_test_hostname_missing", "请先配置测试子域名", nil)
		}
		targetHost = st.TestHostname
	}
	if !isCFHostnameInZone(a.ZoneName, targetHost) {
		return newCFCenterError(422, "cf_host_out_of_zone", fmt.Sprintf("主机名 %s 不在当前 Cloudflare 区域（%s）内", targetHost, a.ZoneName), nil)
	}
	if target == "main" {
		if st.WAF == nil || st.WAF.RuleID == "" || st.WAFStatus == "missing" || st.WAFStatus == "error" {
			return newCFCenterError(422, "cf_waf_required", "先安装订阅路由的 WAF 跳过规则", nil)
		}
	}

	probe := s.cfProbeZone(ctx, a, st.WAF)
	s.applyProbeToStored(st, probe)
	if len(probe.missing) > 0 {
		pe := cfMissingPermErr(probe.missing)
		s.saveCFCenterLastError(ctx, *st, pe.msg)
		return pe
	}
	if probe.zone.SSLMode != "full" && probe.zone.SSLMode != "strict" {
		var msg string
		if probe.zone.SSLMode == "unknown" {
			msg = "zone 的 SSL 模式未知，CF 回源可能走 HTTP 被中心拒绝，请确认为 Full 或 Full (strict)"
		} else {
			msg = fmt.Sprintf("zone 的 SSL 模式为 %s，CF 回源走 HTTP 会被中心拒绝，请改为 Full 或 Full (strict)", probe.zone.SSLMode)
		}
		s.saveCFCenterLastError(ctx, *st, msg)
		return newCFCenterError(422, "cf_ssl_mode_unsafe", msg, nil)
	}

	existing, err := s.cfListAddrRecordsByName(ctx, a, targetHost)
	if err != nil {
		return s.handleCFDNSWriteErr(ctx, st, err)
	}

	now := time.Now().UTC()
	if target == "test" {
		return s.enableCFTestProxy(ctx, a, st, mainHost, targetHost, existing, now)
	}
	return s.enableCFMainProxy(ctx, a, st, mainHost, existing, now)
}

func (s *Server) enableCFTestProxy(ctx context.Context, a cfAccount, st *cfCenterAccessStored, mainHost, targetHost string, existing []cfRecord, now time.Time) error {
	ownedID := ""
	if st.Test != nil {
		ownedID = st.Test.RecordID
	}
	var ownedRecord *cfRecord
	for i := range existing {
		item := &existing[i]
		if ownedID != "" && item.ID == ownedID {
			ownedRecord = item
			continue
		}
		msg := "测试子域名已存在其他 DNS 记录，请更换测试子域名或手动清理"
		s.saveCFCenterLastError(ctx, *st, msg)
		return newCFCenterError(409, "cf_record_conflict", msg, nil)
	}

	ip, err := s.resolveCenterPublicIP(ctx, mainHost)
	if err != nil {
		msg := "无法确定中心公网 IP，请先配置或核对本机公网地址"
		s.saveCFCenterLastError(ctx, *st, msg)
		return newCFCenterError(422, "cloudflare_invalid_origin_ip", msg, nil)
	}
	typ := cfRecordTypeForIP(ip)
	proxied := true
	payload := cfRecord{Type: typ, Name: targetHost, Content: ip, TTL: 1, Proxied: &proxied}

	if ownedRecord != nil && ownedRecord.ID != "" {
		if err := s.cfPatchRecord(ctx, a, ownedRecord.ID, payload); err != nil {
			return s.handleCFDNSWriteErr(ctx, st, err)
		}
		st.Test = &cfCenterRecordState{
			Hostname:        targetHost,
			RecordID:        ownedRecord.ID,
			Created:         true,
			OriginalProxied: false,
			Proxied:         true,
			IP:              ip,
			UpdatedAt:       now,
		}
		return nil
	}

	created, err := s.cfCreateRecord(ctx, a, payload)
	if err != nil {
		return s.handleCFDNSWriteErr(ctx, st, err)
	}
	st.Test = &cfCenterRecordState{
		Hostname:        targetHost,
		RecordID:        created.ID,
		Created:         true,
		OriginalProxied: false,
		Proxied:         true,
		IP:              ip,
		UpdatedAt:       now,
	}
	return nil
}

func (s *Server) enableCFMainProxy(ctx context.Context, a cfAccount, st *cfCenterAccessStored, mainHost string, existing []cfRecord, now time.Time) error {
	var target *cfRecord
	if st.Main != nil && st.Main.RecordID != "" {
		for i := range existing {
			if existing[i].ID == st.Main.RecordID {
				target = &existing[i]
				break
			}
		}
	}
	if target == nil && len(existing) > 0 {
		target = &existing[0]
	}

	if target != nil {
		if target.ID == "" {
			msg := "Cloudflare 返回的 DNS 记录缺少 ID"
			s.saveCFCenterLastError(ctx, *st, msg)
			return newCFCenterError(502, "cloudflare_failed", msg, nil)
		}
		created := false
		origProxied := target.Proxied != nil && *target.Proxied
		if st.Main != nil && st.Main.RecordID == target.ID {
			created = st.Main.Created
			origProxied = st.Main.OriginalProxied
		}
		if err := s.cfPatchRecord(ctx, a, target.ID, map[string]any{"proxied": true}); err != nil {
			return s.handleCFDNSWriteErr(ctx, st, err)
		}
		ip := target.Content
		if ip == "" && st.Main != nil {
			ip = st.Main.IP
		}
		st.Main = &cfCenterRecordState{
			Hostname:        mainHost,
			RecordID:        target.ID,
			Created:         created,
			OriginalProxied: origProxied,
			Proxied:         true,
			IP:              ip,
			UpdatedAt:       now,
		}
		return nil
	}

	ip, err := s.resolveCenterPublicIP(ctx, mainHost)
	if err != nil {
		msg := "无法确定中心公网 IP，请先配置或核对本机公网地址"
		s.saveCFCenterLastError(ctx, *st, msg)
		return newCFCenterError(422, "cloudflare_invalid_origin_ip", msg, nil)
	}
	typ := cfRecordTypeForIP(ip)
	proxied := true
	payload := cfRecord{Type: typ, Name: mainHost, Content: ip, TTL: 1, Proxied: &proxied}
	created, err := s.cfCreateRecord(ctx, a, payload)
	if err != nil {
		return s.handleCFDNSWriteErr(ctx, st, err)
	}
	st.Main = &cfCenterRecordState{
		Hostname:        mainHost,
		RecordID:        created.ID,
		Created:         true,
		OriginalProxied: false,
		Proxied:         true,
		IP:              ip,
		UpdatedAt:       now,
	}
	return nil
}

func (s *Server) disableCFCenterProxy(ctx context.Context, a cfAccount, st *cfCenterAccessStored, target string) error {
	var rec *cfCenterRecordState
	if target == "test" {
		rec = st.Test
	} else {
		rec = st.Main
	}
	if rec == nil {
		return nil
	}

	probe := s.cfProbeZone(ctx, a, st.WAF)
	s.applyProbeToStored(st, probe)
	if slices.Contains(probe.missing, cfPermDNSEdit) {
		pe := cfMissingPermErr([]string{cfPermDNSEdit})
		s.saveCFCenterLastError(ctx, *st, pe.msg)
		return pe
	}

	if rec.RecordID == "" {
		if target == "test" {
			st.Test = nil
		} else {
			st.Main = nil
		}
		return nil
	}

	if rec.Created {
		remote, found, err := s.cfGetRecord(ctx, a, rec.RecordID)
		if err != nil {
			return s.handleCFDNSWriteErr(ctx, st, err)
		}
		if found {
			if normalizedHost(remote.Name) != normalizedHost(rec.Hostname) {
				msg := "远端 DNS 记录主机名与本地记录不一致，已拒绝删除"
				s.saveCFCenterLastError(ctx, *st, msg)
				return newCFCenterError(409, "cf_record_conflict", msg, nil)
			}
			if err := s.cfDeleteRecord(ctx, a, rec.RecordID); err != nil {
				return s.handleCFDNSWriteErr(ctx, st, err)
			}
		}
	} else {
		// 接管的已有主域名记录只恢复 OriginalProxied，绝不删除。
		if err := s.cfPatchRecord(ctx, a, rec.RecordID, map[string]any{"proxied": rec.OriginalProxied}); err != nil {
			return s.handleCFDNSWriteErr(ctx, st, err)
		}
	}

	if target == "test" {
		st.Test = nil
	} else {
		st.Main = nil
	}
	return nil
}

func (s *Server) handleCFDNSWriteErr(ctx context.Context, st *cfCenterAccessStored, err error) error {
	if cfPermissionDenied(err) {
		if !slices.Contains(st.Missing, cfPermDNSEdit) {
			st.Missing = append(st.Missing, cfPermDNSEdit)
		}
		pe := cfMissingPermErr([]string{cfPermDNSEdit})
		s.saveCFCenterLastError(ctx, *st, pe.msg)
		return pe
	}
	s.saveCFCenterLastError(ctx, *st, trimErr(err))
	return err
}

func cfRecordTypeForIP(ip string) string {
	if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() == nil {
		return "AAAA"
	}
	return "A"
}

func (s *Server) cfListAddrRecordsByName(ctx context.Context, a cfAccount, hostname string) ([]cfRecord, error) {
	var all []cfRecord
	if err := s.cfRequest(ctx, a, http.MethodGet, "?name="+url.QueryEscape(hostname), nil, &all); err != nil {
		return nil, err
	}
	var out []cfRecord
	for _, item := range all {
		typ := strings.ToUpper(strings.TrimSpace(item.Type))
		if typ == "A" || typ == "AAAA" || typ == "CNAME" {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Server) cfGetRecord(ctx context.Context, a cfAccount, id string) (cfRecord, bool, error) {
	var rec cfRecord
	err := s.cfRequest(ctx, a, http.MethodGet, "/"+url.PathEscape(id), nil, &rec)
	if err != nil {
		var apiErr *cfAPIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return cfRecord{}, false, nil
		}
		return cfRecord{}, false, err
	}
	return rec, true, nil
}

func (s *Server) cfPatchRecord(ctx context.Context, a cfAccount, id string, body any) error {
	var out cfRecord
	err := s.cfRequest(ctx, a, http.MethodPatch, "/"+url.PathEscape(id), body, &out)
	if err != nil {
		return err
	}
	if out.ID != "" && out.ID != id {
		return errors.New("Cloudflare PATCH 返回的 DNS 记录 ID 与预期不符")
	}
	return nil
}

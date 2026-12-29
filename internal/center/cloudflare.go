package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/acme"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	cfAccountKey  = "cf-account"
	cfVerifiedTTL = 30 * time.Minute
)

func cfVerifiedKey(plainToken, zoneID string) string {
	return "cf-verified:" + digest(plainToken+"\x00"+zoneID)
}

type cfAccount struct {
	Enabled             bool                       `json:"enabled"`
	Token               string                     `json:"api_token"`
	ZoneID              string                     `json:"zone_id"`
	ZoneName            string                     `json:"zone_name"`
	Prefix              string                     `json:"subdomain_prefix"`
	WildcardCertID      int                        `json:"wildcard_cert_id"`
	VerifiedAt          *time.Time                 `json:"verified_at"`
	Records             map[int]cfManagedRecord    `json:"managed_records"`
	ServiceRecords      map[string]cfServiceRecord `json:"service_records,omitempty"`
	LastError           string                     `json:"last_error"`
	OriginRulesStatus   string                     `json:"origin_rules_status,omitempty"`
	OriginRulesCount    *int                       `json:"origin_rules_count,omitempty"`
	OriginRulesSyncedAt *time.Time                 `json:"origin_rules_synced_at,omitempty"`
	OriginRulesError    string                     `json:"origin_rules_error,omitempty"`
}

type cfServiceRecord struct {
	Hostname  string    `json:"hostname"`
	RecordID  string    `json:"record_id"`
	Type      string    `json:"type"`
	IP        string    `json:"ip"`
	UpdatedAt time.Time `json:"updated_at"`
}

type cfManagedRecord struct {
	Hostname       string    `json:"hostname"`
	RecordID       string    `json:"record_id"`
	Type           string    `json:"type"`
	IP             string    `json:"ip"`
	ManualOrigin   *bool     `json:"manual_origin,omitempty"`
	StaleRecordIDs []string  `json:"stale_record_ids,omitempty"`
	GateID         int       `json:"gate_id"`
	GateName       string    `json:"gate_name"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type cfRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied *bool  `json:"proxied,omitempty"`
	TTL     int    `json:"ttl"`
}

func (a cfAccount) domain() string {
	if a.Prefix == "" {
		return a.ZoneName
	}
	return a.Prefix + "." + a.ZoneName
}

func (s *Server) cloudflareRoutes(admin *gin.RouterGroup) {
	admin.GET("/settings/cloudflare", s.getCFAccount)
	admin.PUT("/settings/cloudflare", s.putCFAccount)
	admin.DELETE("/settings/cloudflare", s.deleteCFAccount)
	admin.DELETE("/settings/cloudflare/records/:id", s.deleteCFManagedRecord)
	admin.POST("/settings/cloudflare/test", s.testCFAccount)
	admin.POST("/settings/cloudflare/migrate", s.migrateCFRecords)
	admin.POST("/settings/cloudflare/origin-rules/sync", s.syncCFOriginRulesHandler)
	admin.GET("/settings/cloudflare/center-access", s.getCFCenterAccess)
	admin.PUT("/settings/cloudflare/center-access", s.putCFCenterAccess)
	admin.POST("/settings/cloudflare/center-access/check", s.checkCFCenterAccess)
	admin.POST("/settings/cloudflare/center-access/proxy", s.proxyCFCenterAccess)
	admin.POST("/settings/cloudflare/center-access/waf", s.wafCFCenterAccess)
	admin.POST("/gates/:id/cf-dns", s.createGateCFDNS)
	admin.DELETE("/gates/:id/cf-dns", s.deleteGateCFDNS)
}

func (s *Server) readCFAccount(ctx context.Context) (cfAccount, error) {
	a := cfAccount{Records: map[int]cfManagedRecord{}, ServiceRecords: map[string]cfServiceRecord{}}
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(cfAccountKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	raw, err := json.Marshal(row.Value)
	if err == nil {
		err = json.Unmarshal(raw, &a)
	}
	if a.Records == nil {
		a.Records = map[int]cfManagedRecord{}
	}
	if a.ServiceRecords == nil {
		a.ServiceRecords = map[string]cfServiceRecord{}
	}
	return a, err
}

func (s *Server) saveCFAccount(ctx context.Context, a cfAccount) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil {
		return err
	}
	return s.Store.Ent.Setting.Create().SetKey(cfAccountKey).SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
}

func (s *Server) cfAccountView(ctx context.Context, a cfAccount) (gin.H, error) {
	type recordView struct {
		cfManagedRecord
		Orphaned     bool       `json:"orphaned"`
		Legacy       bool       `json:"legacy"`
		CertID       *int       `json:"cert_id,omitempty"`
		CertHealth   string     `json:"cert_health,omitempty"`
		CertNotAfter *time.Time `json:"cert_not_after,omitempty"`
	}
	records := make(map[int]recordView, len(a.Records))
	legacyRecords := []gin.H{}
	staleRecords := []gin.H{}
	staleRecordIDSet := map[string]struct{}{}
	orphans := 0
	now := time.Now()
	if len(a.Records) > 0 {
		gates, err := s.Store.Ent.Gate.Query().Select(gate.FieldID, gate.FieldName, gate.FieldPublicHost).All(ctx)
		if err != nil {
			return nil, err
		}
		gateByID := make(map[int]*ent.Gate, len(gates))
		for _, g := range gates {
			gateByID[g.ID] = g
		}
		cfCerts, err := s.Store.Ent.Certificate.Query().
			Where(certificate.SourceEQ(certificate.SourceCfDNS), certificate.GateIDNotNil()).
			Order(ent.Desc(certificate.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		type certKey struct {
			gid    int
			domain string
		}
		exactCerts := make(map[certKey]*ent.Certificate, len(cfCerts))
		for _, c := range cfCerts {
			if c.GateID == nil {
				continue
			}
			k := certKey{gid: *c.GateID, domain: normalizeEdgeAddr(c.Domain)}
			if _, exists := exactCerts[k]; !exists {
				exactCerts[k] = c
			}
		}
		ids := make([]int, 0, len(a.Records))
		for id := range a.Records {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			record := a.Records[id]
			g, exists := gateByID[id]
			host := ""
			if exists {
				host = g.PublicHost
			}
			orphaned := !exists
			if orphaned {
				orphans++
			}
			if record.ManualOrigin == nil {
				record.ManualOrigin = boolPtr(recordIsManualOrigin(record, host))
			}
			staleIDs := cfRecordStaleIDs(record)
			record.StaleRecordIDs = staleIDs
			legacy := !isFirstLevelCFHostname(a.ZoneName, record.Hostname)
			rv := recordView{cfManagedRecord: record, Orphaned: orphaned, Legacy: legacy}
			if cert, ok := exactCerts[certKey{gid: id, domain: normalizeEdgeAddr(record.Hostname)}]; ok {
				cid := cert.ID
				rv.CertID = &cid
				rv.CertHealth = certHealth(cert, now)
				rv.CertNotAfter = cert.NotAfter
			}
			records[id] = rv
			gateName := record.GateName
			if exists {
				gateName = firstNonEmpty(record.GateName, g.Name)
			}
			if len(staleIDs) > 0 {
				for _, staleID := range staleIDs {
					staleRecordIDSet[staleID] = struct{}{}
				}
				staleRecords = append(staleRecords, gin.H{
					"gate_id":          id,
					"gate_name":        gateName,
					"hostname":         record.Hostname,
					"stale_record_ids": staleIDs,
					"orphaned":         orphaned,
				})
			}
			if legacy {
				targetHost := ""
				targetGate := g
				if targetGate == nil {
					targetGate = &ent.Gate{ID: id, Name: record.GateName}
				}
				if h, err := gateCFHostname(a, targetGate); err == nil {
					targetHost = h
				}
				legacyRecords = append(legacyRecords, gin.H{
					"gate_id":         id,
					"gate_name":       firstNonEmpty(record.GateName, targetGate.Name),
					"hostname":        record.Hostname,
					"target_hostname": targetHost,
					"record_id":       record.RecordID,
					"orphaned":        orphaned,
				})
			}
		}
	}
	migrationPending, err := s.cfMigrationPending(ctx, a)
	if err != nil {
		return nil, err
	}
	centerAccess, err := s.readCFCenterAccess(ctx)
	if err != nil {
		return nil, err
	}
	v := gin.H{
		"enabled":                a.Enabled,
		"token_set":              a.Token != "",
		"zone_id":                a.ZoneID,
		"zone_name":              a.ZoneName,
		"subdomain_prefix":       a.Prefix,
		"wildcard_cert_id":       nil,
		"wildcard_cert_health":   "unknown",
		"wildcard_not_after":     nil,
		"verified_at":            a.VerifiedAt,
		"managed_records_count":  len(records),
		"managed_records":        records,
		"orphaned_records_count": orphans,
		"migration_pending":      migrationPending,
		"legacy_records":         legacyRecords,
		"stale_records_count":    len(staleRecordIDSet),
		"stale_records":          staleRecords,
		"last_error":             a.LastError,
		"center_access_active":   cfCenterAccessActive(centerAccess),
		"origin_rules": gin.H{
			"status":    firstNonEmpty(a.OriginRulesStatus, "unknown"),
			"count":     a.OriginRulesCount,
			"synced_at": a.OriginRulesSyncedAt,
			"error":     a.OriginRulesError,
		},
	}
	if a.WildcardCertID > 0 {
		v["wildcard_cert_id"] = a.WildcardCertID
		if c, err := s.Store.Ent.Certificate.Get(ctx, a.WildcardCertID); err == nil {
			v["wildcard_cert_health"], v["wildcard_not_after"] = certHealth(c, now), c.NotAfter
		}
	}
	return v, nil
}

func (s *Server) getCFAccount(c *gin.Context) {
	ctx := c.Request.Context()
	a, err := s.readCFAccount(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v, err := s.cfAccountView(ctx, a)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.JSON(200, v)
}

func cfDNSLabel(v string) bool {
	if v == "" || len(v) > 63 || v[0] == '-' || v[len(v)-1] == '-' {
		return false
	}
	for _, ch := range v {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
			return false
		}
	}
	return true
}

func cfDNSLabelNoDoubleDash(v string) bool {
	return cfDNSLabel(v) && !strings.Contains(v, "--")
}

func isFirstLevelCFHostname(zoneName, hostname string) bool {
	zoneName = normalizeEdgeAddr(zoneName)
	hostname = normalizeEdgeAddr(hostname)
	if zoneName == "" || hostname == "" {
		return false
	}
	label, ok := strings.CutSuffix(hostname, "."+zoneName)
	return ok && !strings.Contains(label, ".") && cfDNSLabel(label)
}

func isLegacyCFHostname(a cfAccount, host string) bool {
	if a.Prefix == "" || a.ZoneName == "" {
		return false
	}
	host = normalizeEdgeAddr(host)
	label, ok := strings.CutSuffix(host, "."+normalizeEdgeAddr(a.Prefix)+"."+normalizeEdgeAddr(a.ZoneName))
	return ok && !strings.Contains(label, ".") && cfDNSLabel(label)
}

func (s *Server) putCFAccount(c *gin.Context) {
	var req struct {
		Enabled  bool    `json:"enabled"`
		Token    *string `json:"api_token"`
		ZoneID   string  `json:"zone_id"`
		ZoneName string  `json:"zone_name"`
		Prefix   string  `json:"subdomain_prefix"`
	}
	if !bindAdminSettings(c, &req) {
		return
	}
	req.ZoneName = normalizeEdgeAddr(req.ZoneName)
	req.ZoneID = strings.TrimSpace(req.ZoneID)
	req.Prefix = strings.ToLower(strings.TrimSpace(req.Prefix))
	ctx := c.Request.Context()
	if req.Prefix != "" && !cfDNSLabelNoDoubleDash(req.Prefix) {
		failure(c, 422, "invalid_cloudflare_settings")
		return
	}
	maxGateID := 1
	if latest, err := s.Store.Ent.Gate.Query().Order(ent.Desc(gate.FieldID)).Select(gate.FieldID).First(ctx); err == nil && latest.ID > maxGateID {
		maxGateID = latest.ID
	}
	prefixCost := 0
	if req.Prefix != "" {
		prefixCost = len(req.Prefix) + 1
	}
	slugMax := 63 - prefixCost - 1 - len(itoa(maxGateID))
	if !cfDNSLabel(req.ZoneID) || req.ZoneName == "" || net.ParseIP(req.ZoneName) != nil || slugMax < 1 || 63+1+len(req.ZoneName) > 253 {
		failure(c, 422, "invalid_cloudflare_settings")
		return
	}
	if req.Token != nil && (len(*req.Token) > 4096 || strings.ContainsAny(*req.Token, "\r\n")) {
		failure(c, 422, "invalid_cloudflare_settings")
		return
	}
	var centerActive bool
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if !req.Enabled || a.ZoneID != req.ZoneID || a.ZoneName != req.ZoneName {
			st, err := s.readCFCenterAccess(ctx)
			if err != nil {
				return err
			}
			if cfCenterAccessActive(st) {
				centerActive = true
				return errors.New("cf_center_access_active")
			}
		}
		if req.Prefix != a.Prefix {
			pending, err := s.cfMigrationPending(ctx, a)
			if err != nil {
				return err
			}
			if pending {
				return errCFMigrationInProgress
			}
		}
		scopeChanged := a.ZoneID != req.ZoneID || a.ZoneName != req.ZoneName || a.Prefix != req.Prefix
		if scopeChanged && len(a.Records) > 0 {
			return errCFRecordsInUse
		}
		oldToken := ""
		if a.Token != "" {
			oldToken, _ = s.Crypto.Decrypt(a.Token)
		}
		oldZoneID := a.ZoneID
		newToken := oldToken
		if req.Token != nil {
			if trimmed := strings.TrimSpace(*req.Token); trimmed != "" {
				newToken = trimmed
			}
		}
		tokenChanged := newToken != oldToken
		zoneChanged := req.ZoneID != oldZoneID
		credOrZoneChanged := tokenChanged || zoneChanged
		if tokenChanged && newToken != "" {
			if a.Token, err = s.Crypto.Encrypt(newToken); err != nil {
				return err
			}
		}
		if req.Enabled && a.Token == "" {
			return errCFUnconfigured
		}
		if scopeChanged {
			a.WildcardCertID = 0
		}
		if credOrZoneChanged {
			a.OriginRulesStatus = ""
			a.OriginRulesCount = nil
			a.OriginRulesSyncedAt = nil
			a.OriginRulesError = ""
		}
		if newToken != "" && req.ZoneID != "" {
			if rawTS, ok, kvErr := s.Store.KV.Get(ctx, cfVerifiedKey(newToken, req.ZoneID)); kvErr == nil && ok && rawTS != "" {
				if parsed, pErr := time.Parse(time.RFC3339Nano, rawTS); pErr == nil {
					ts := parsed.UTC()
					if a.VerifiedAt == nil || ts.After(*a.VerifiedAt) {
						a.VerifiedAt = &ts
					}
				}
			} else if credOrZoneChanged {
				a.VerifiedAt = nil
			}
		} else if credOrZoneChanged {
			a.VerifiedAt = nil
		}
		a.Enabled, a.ZoneID, a.ZoneName, a.Prefix, a.LastError = req.Enabled, req.ZoneID, req.ZoneName, req.Prefix, ""
		return s.saveCFAccount(ctx, a)
	})
	if centerActive {
		cfCenterFail(c, 409, "cf_center_access_active", "先关闭中心接入的橙云与 WAF 规则，再停用或修改 Cloudflare Zone", nil)
		return
	}
	if err != nil {
		failCF(c, err)
		return
	}
	s.audit(c, "settings.cloudflare", cfAccountKey, "ok")
	s.getCFAccount(c)
}

var (
	errCFUnconfigured           = errors.New("cloudflare_not_configured")
	errCFRecordsInUse           = errors.New("cloudflare_managed_records_in_use")
	errCFOriginIP               = errors.New("cloudflare_invalid_origin_ip")
	errCFGateNotFound           = errors.New("gate_not_found")
	errCFGateNotActive          = errors.New("gate_not_active")
	errCFRecordConflict         = errors.New("cf_record_conflict")
	errCFMigrationInProgress    = errors.New("cf_migration_in_progress")
	errCFHostOutOfZone          = errors.New("cf_host_out_of_zone")
	errCFOriginRulesPermission  = errors.New("cf_origin_rules_permission_required")
	errCFOriginRulePortConflict = errors.New("cf_origin_rule_port_conflict")
)

func failCF(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errCFUnconfigured), errors.Is(err, errCFOriginIP), errors.Is(err, errCFHostOutOfZone):
		failure(c, 422, err.Error())
	case errors.Is(err, errCFOriginRulesPermission):
		failDetail(c, 403, errCFOriginRulesPermission.Error(), trimErr(err), nil)
	case errors.Is(err, errCFOriginRulePortConflict):
		failDetail(c, 409, errCFOriginRulePortConflict.Error(), trimErr(err), nil)
	case errors.Is(err, errCFRecordsInUse), errors.Is(err, errCFGateNotActive), errors.Is(err, errCFRecordConflict), errors.Is(err, errCFMigrationInProgress):
		failure(c, 409, err.Error())
	default:
		failDetail(c, 502, "cloudflare_failed", trimErr(err), nil)
	}
}

func (s *Server) deleteCFAccount(c *gin.Context) {
	ctx := c.Request.Context()
	var centerActive bool
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		st, err := s.readCFCenterAccess(ctx)
		if err != nil {
			return err
		}
		if cfCenterAccessActive(st) {
			centerActive = true
			return errors.New("cf_center_access_active")
		}
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if len(a.Records) > 0 && c.Query("force") != "true" {
			return errCFRecordsInUse
		}
		if a.Token != "" && a.ZoneID != "" {
			if plain, decErr := s.Crypto.Decrypt(a.Token); decErr == nil && plain != "" {
				_ = s.Store.KV.Del(ctx, cfVerifiedKey(plain, a.ZoneID))
			}
		}
		_, err = s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(cfAccountKey)).Exec(ctx)
		return err
	})
	if centerActive {
		cfCenterFail(c, 409, "cf_center_access_active", "先关闭中心接入的橙云与 WAF 规则", nil)
		return
	}
	if err != nil {
		failCF(c, err)
		return
	}
	s.audit(c, "settings.cloudflare", cfAccountKey, "deleted")
	s.getCFAccount(c)
}

type cfAPIError struct {
	Status int
	Codes  []int
}

func (e *cfAPIError) Error() string {
	return fmt.Sprintf("Cloudflare HTTP %d（错误码 %v）", e.Status, e.Codes)
}

func (s *Server) cfRequest(ctx context.Context, a cfAccount, method, path string, body, result any) error {
	if a.ZoneID == "" {
		return errCFUnconfigured
	}
	return s.cfAPI(ctx, a.Token, method, "/zones/"+url.PathEscape(a.ZoneID)+"/dns_records"+path, body, result)
}

func (s *Server) cfRetryDelay(attempt int, retryAfter string) time.Duration {
	delay := s.cfAPIRetryBaseDelayDuration()
	if attempt > 0 {
		for i := 0; i < attempt; i++ {
			if delay >= defaultCFAPIRetryMaxDelay {
				delay = defaultCFAPIRetryMaxDelay
				break
			}
			delay *= 2
		}
	}
	if delay > defaultCFAPIRetryMaxDelay {
		delay = defaultCFAPIRetryMaxDelay
	}
	if ra := strings.TrimSpace(retryAfter); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs >= 0 {
			parsed := time.Duration(secs) * time.Second
			if parsed > defaultCFAPIRetryMaxDelay {
				parsed = defaultCFAPIRetryMaxDelay
			}
			if parsed > delay {
				delay = parsed
			}
		} else if t, err := http.ParseTime(ra); err == nil {
			parsed := time.Until(t)
			if parsed < 0 {
				parsed = 0
			}
			if parsed > defaultCFAPIRetryMaxDelay {
				parsed = defaultCFAPIRetryMaxDelay
			}
			if parsed > delay {
				delay = parsed
			}
		}
	}
	return delay
}

func (s *Server) cfAPI(ctx context.Context, sealed, method, path string, body, result any) error {
	if sealed == "" {
		return errCFUnconfigured
	}
	token, err := s.Crypto.Decrypt(sealed)
	if err != nil {
		return err
	}
	base := firstNonEmpty(s.cfAPIBase, "https://api.cloudflare.com/client/v4")
	var rawBody []byte
	if body != nil {
		rawBody, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	attempts := defaultCFAPIRetryMaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := 0; attempt < attempts; attempt++ {
		var r io.Reader
		if rawBody != nil {
			r = bytes.NewReader(rawBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, r)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		retryAfter := resp.Header.Get("Retry-After")
		statusCode := resp.StatusCode
		resp.Body.Close()
		if (statusCode == http.StatusTooManyRequests || statusCode == http.StatusServiceUnavailable) && attempt+1 < attempts {
			delay := s.cfRetryDelay(attempt, retryAfter)
			if delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			} else if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		var payload struct {
			Success bool            `json:"success"`
			Result  json.RawMessage `json:"result"`
			Errors  []struct {
				Code int `json:"code"`
			} `json:"errors"`
		}
		decodeErr := json.Unmarshal(rawResp, &payload)
		if readErr != nil || decodeErr != nil || !payload.Success || statusCode < 200 || statusCode >= 300 {
			e := &cfAPIError{Status: statusCode}
			for _, item := range payload.Errors {
				e.Codes = append(e.Codes, item.Code)
			}
			return e
		}
		if result != nil {
			return json.Unmarshal(payload.Result, result)
		}
		return nil
	}
	return &cfAPIError{Status: http.StatusServiceUnavailable}
}

func (s *Server) cfCreateRecord(ctx context.Context, a cfAccount, r cfRecord) (cfRecord, error) {
	var out cfRecord
	err := s.cfRequest(ctx, a, http.MethodPost, "", r, &out)
	if err == nil && out.ID == "" {
		err = errors.New("Cloudflare 未返回 DNS 记录 ID")
	}
	return out, err
}

func (s *Server) cfDeleteRecord(ctx context.Context, a cfAccount, id string) error {
	if id == "" {
		return errors.New("Cloudflare DNS 记录 ID 为空")
	}
	err := s.cfRequest(ctx, a, http.MethodDelete, "/"+url.PathEscape(id), nil, nil)
	var apiErr *cfAPIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return nil
	}
	return err
}

func (s *Server) testCFAccount(c *gin.Context) {
	var req struct {
		Token  string `json:"api_token"`
		ZoneID string `json:"zone_id"`
	}
	if c.Request.ContentLength != 0 && !bindAdminSettings(c, &req) {
		return
	}
	req.Token, req.ZoneID = strings.TrimSpace(req.Token), strings.TrimSpace(req.ZoneID)
	if req.ZoneID != "" && !cfDNSLabel(req.ZoneID) || len(req.Token) > 4096 || strings.ContainsAny(req.Token, "\r\n") {
		failure(c, 422, "invalid_cloudflare_settings")
		return
	}
	ctx := c.Request.Context()
	var a cfAccount
	var zones []cfZone
	var needZone bool
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		var err error
		if a, err = s.readCFAccount(ctx); err != nil {
			return err
		}
		draft := req.Token != "" || req.ZoneID != "" && req.ZoneID != a.ZoneID
		plainToken := req.Token
		if plainToken != "" {
			if a.Token, err = s.Crypto.Encrypt(plainToken); err != nil {
				return err
			}
		} else if a.Token != "" {
			plainToken, _ = s.Crypto.Decrypt(a.Token)
		}
		if req.ZoneID != "" && req.ZoneID != a.ZoneID {
			a.ZoneID, a.ZoneName = req.ZoneID, ""
		}
		if a.ZoneID == "" {
			if err := s.cfAPI(ctx, a.Token, http.MethodGet, "/zones?per_page=50", nil, &zones); err != nil {
				return err
			}
			if len(zones) == 0 {
				return errCFUnconfigured
			}
			if len(zones) > 1 {
				needZone = true
				return nil
			}
			a.ZoneID, a.ZoneName = zones[0].ID, zones[0].Name
		} else if a.ZoneName == "" {
			var zone cfZone
			if err := s.cfAPI(ctx, a.Token, http.MethodGet, "/zones/"+url.PathEscape(a.ZoneID), nil, &zone); err != nil {
				return err
			}
			a.ZoneName = zone.Name
		}
		if a.ZoneName == "" {
			return errCFUnconfigured
		}
		name := "_weir-test-" + randomHex(6) + "." + a.ZoneName
		err = s.cfRequest(ctx, a, http.MethodGet, "?name="+url.QueryEscape(name), nil, nil)
		if err == nil {
			var record cfRecord
			record, err = s.cfCreateRecord(ctx, a, cfRecord{Type: "TXT", Name: name, Content: randomHex(12), TTL: 60})
			if err == nil {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
				defer cancel()
				err = s.cfDeleteRecord(cleanup, a, record.ID)
			}
		}
		writeCtx := context.WithoutCancel(ctx)
		if plainToken != "" && a.ZoneID != "" {
			if err == nil {
				now := time.Now().UTC()
				_ = s.Store.KV.Set(writeCtx, cfVerifiedKey(plainToken, a.ZoneID), now.Format(time.RFC3339Nano), cfVerifiedTTL)
			} else {
				_ = s.Store.KV.Del(writeCtx, cfVerifiedKey(plainToken, a.ZoneID))
			}
		}
		if draft {
			return err
		}
		if err != nil {
			a.LastError = trimErr(err)
			a.VerifiedAt = nil
		} else {
			now := time.Now().UTC()
			a.VerifiedAt = &now
			a.LastError = ""
		}
		return errors.Join(err, s.saveCFAccount(writeCtx, a))
	})
	if err != nil {
		failCF(c, err)
		return
	}
	if needZone {
		c.JSON(200, gin.H{"ok": false, "need_zone": true, "zones": zones,
			"error": "检测到多个可用域名，请先选择目标域名后再次点击测通，以校验 DNS 读写权限。"})
		return
	}
	out := gin.H{"ok": true, "zone_id": a.ZoneID, "zone_name": a.ZoneName}
	if len(zones) > 0 {
		out["zones"] = zones
	}
	c.JSON(200, out)
}

type cfZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) issueCFDNSCert(ctx context.Context, a cfAccount, domain string) (cert, key string, err error) {
	domain = normalizeEdgeAddr(domain)
	if !a.Enabled || domain == "" || strings.Contains(domain, "*") || !isFirstLevelCFHostname(a.ZoneName, domain) {
		return "", "", errCFUnconfigured
	}
	client, err := s.acmeClient(ctx)
	if err != nil {
		return "", "", err
	}
	records := []string{}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		for _, id := range records {
			err = errors.Join(err, s.cfDeleteRecord(cleanup, a, id))
		}
	}()
	return client.IssueDNS01(ctx, domain, func(ctx context.Context, ch acme.DNSChallenge) error {
		r, err := s.cfCreateRecord(ctx, a, cfRecord{Type: "TXT", Name: ch.TXTRecord, Content: ch.TXTDigestValue, TTL: 60})
		if err != nil {
			return err
		}
		records = append(records, r.ID)
		if s.cfAPIBase != "" {
			return nil
		}
		wait, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			values, _ := s.cfLookupTXTFn()(wait, ch.TXTRecord)
			for _, v := range values {
				if v == ch.TXTDigestValue {
					return nil
				}
			}
			select {
			case <-wait.Done():
				return fmt.Errorf("Cloudflare DNS-01 TXT 尚未传播：%w", wait.Err())
			case <-ticker.C:
			}
		}
	})
}

func (s *Server) findCFExactCert(ctx context.Context, gateID int, hostname string) (*ent.Certificate, error) {
	hostname = normalizeEdgeAddr(hostname)
	if gateID <= 0 || hostname == "" {
		return nil, nil
	}
	list, err := s.Store.Ent.Certificate.Query().
		Where(certificate.SourceEQ(certificate.SourceCfDNS), certificate.GateIDEQ(gateID), certificate.DomainEQ(hostname)).
		Order(ent.Desc(certificate.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return list[0], nil
}

func (s *Server) issueCFExactCert(ctx context.Context, a cfAccount, gateID int, hostname string) (*ent.Certificate, error) {
	hostname = normalizeEdgeAddr(hostname)
	if !a.Enabled || gateID <= 0 || !isFirstLevelCFHostname(a.ZoneName, hostname) {
		return nil, errCFUnconfigured
	}
	now := time.Now()
	existing, err := s.findCFExactCert(ctx, gateID, hostname)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if ok, _ := certUsable(existing, now); ok && !renewDue(existing, now) {
			return existing, nil
		}
	}
	certPEM, keyPEM, err := s.issueCFDNSCert(ctx, a, hostname)
	if err != nil {
		return nil, err
	}
	writeCtx := context.WithoutCancel(ctx)
	if existing != nil {
		parsed, parseErr := parseCertPair(certPEM, keyPEM)
		if parseErr != nil {
			return nil, parseErr
		}
		sealed, sealErr := s.Crypto.Encrypt(keyPEM)
		if sealErr != nil {
			return nil, sealErr
		}
		err = s.updateIssuedCertificate(writeCtx, existing, func(u *ent.CertificateUpdate) {
			u.SetCertPem(certPEM).SetKeyPem(sealed).SetNotAfter(parsed.NotAfter).
				SetSha256(contracts.CertSum(certPEM, keyPEM)).SetStatus(certificate.StatusReady).
				SetLastError("").SetRenewedAt(time.Now())
		})
		if err != nil {
			return nil, err
		}
		updated, err := s.Store.Ent.Certificate.Get(writeCtx, existing.ID)
		if err != nil {
			return nil, err
		}
		if err := s.pushCertFiles(writeCtx, updated.ID); err != nil {
			return nil, err
		}
		return updated, nil
	}
	return s.storeCert(writeCtx, clipRunes("CF "+hostname, 96), hostname, certificate.SourceCfDNS, &gateID, certPEM, keyPEM)
}

func gateCFSlug(name string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "vps"
	}
	if len(slug) > maxLen {
		slug = strings.TrimRight(slug[:maxLen], "-")
	}
	if slug == "" {
		if maxLen >= len("vps") {
			slug = "vps"
		} else {
			slug = "vps"[:maxLen]
		}
	}
	return slug
}

func gateCFHostname(a cfAccount, g *ent.Gate) (string, error) {
	if a.ZoneName == "" || g == nil || g.ID <= 0 {
		return "", errCFUnconfigured
	}
	if a.Prefix != "" && !cfDNSLabelNoDoubleDash(a.Prefix) {
		return "", errors.New("invalid_cloudflare_settings")
	}
	idStr := itoa(g.ID)
	prefixCost := 0
	if a.Prefix != "" {
		prefixCost = len(a.Prefix) + 1
	}
	slugMax := 63 - prefixCost - 1 - len(idStr)
	if slugMax < 1 {
		return "", errors.New("Cloudflare 子域名前缀过长，无法生成合法一级域名")
	}
	slug := gateCFSlug(g.Name, slugMax)
	label := slug + "-" + idStr
	if a.Prefix != "" {
		label = a.Prefix + "-" + label
	}
	if len(label) > 63 || !cfDNSLabelNoDoubleDash(label) {
		return "", errors.New("Cloudflare 主机标签无效")
	}
	hostname := label + "." + a.ZoneName
	if len(hostname) > 253 {
		return "", errors.New("Cloudflare 托管域名超过 253 字符")
	}
	return hostname, nil
}

func boolPtr(v bool) *bool { return &v }

func recordIsManualOrigin(rec cfManagedRecord, publicHost string) bool {
	if rec.ManualOrigin != nil {
		return *rec.ManualOrigin
	}
	// Legacy records have no origin mode. Keep the stored IP unless the Gate's literal matches it.
	hostIP := net.ParseIP(normalizePublicHost(publicHost))
	return hostIP == nil || !hostIP.Equal(net.ParseIP(rec.IP))
}

func mergeStaleRecordIDs(existing []string, addID, excludeID string) []string {
	seen := map[string]bool{"": true, excludeID: true}
	var ids []string
	for _, id := range existing {
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	if !seen[addID] {
		ids = append(ids, addID)
	}
	return ids
}

func (s *Server) deleteCFRecordIDs(ctx context.Context, a cfAccount, ids []string) (remaining []string, err error) {
	for _, id := range ids {
		if deleteErr := s.cfDeleteRecord(ctx, a, id); deleteErr != nil {
			remaining = append(remaining, id)
			err = errors.Join(err, deleteErr)
		}
	}
	return remaining, err
}

func cfRecordStaleIDs(rec cfManagedRecord) []string {
	return mergeStaleRecordIDs(rec.StaleRecordIDs, "", rec.RecordID)
}

func cfRecordNeedsMigration(zoneName string, rec cfManagedRecord) bool {
	return !isFirstLevelCFHostname(zoneName, rec.Hostname) || len(cfRecordStaleIDs(rec)) > 0
}

func cfAccountHasPendingRecords(a cfAccount) bool {
	for _, rec := range a.Records {
		if cfRecordNeedsMigration(a.ZoneName, rec) {
			return true
		}
	}
	return false
}

func (s *Server) cleanupCFStaleRecords(ctx context.Context, a cfAccount, record *cfManagedRecord) error {
	ids := cfRecordStaleIDs(*record)
	remaining, err := s.deleteCFRecordIDs(ctx, a, ids)
	if len(remaining) == len(record.StaleRecordIDs) && slices.Equal(remaining, record.StaleRecordIDs) {
		return err
	}
	record.StaleRecordIDs = remaining
	a.Records[record.GateID] = *record
	return errors.Join(err, s.saveCFAccount(ctx, a))
}

func (s *Server) cleanupGateCFStaleRecords(ctx context.Context, gateID int) error {
	return s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if !a.Enabled {
			return errCFUnconfigured
		}
		rec, ok := a.Records[gateID]
		if !ok {
			return nil
		}
		rec.GateID = gateID
		if err := s.cleanupCFStaleRecords(ctx, a, &rec); err != nil {
			return err
		}
		if latest, rErr := s.readCFAccount(ctx); rErr == nil {
			a = latest
		}
		return s.tryCleanupCFWildcardCert(ctx, &a)
	})
}

func (s *Server) resolveCFOriginIP(ctx context.Context, originIP, publicHost string) (net.IP, error) {
	usable := func(ip net.IP) bool {
		return publicAddr(ip) && !cloudflareIP(ip)
	}
	if raw := strings.TrimSpace(originIP); raw != "" {
		if bare, ok := strings.CutPrefix(raw, "["); ok {
			if bare, ok = strings.CutSuffix(bare, "]"); ok {
				raw = bare
			}
		}
		if ip := net.ParseIP(raw); usable(ip) {
			return ip, nil
		}
		return nil, errCFOriginIP
	}
	host := normalizePublicHost(publicHost)
	if host == "" {
		return nil, errCFOriginIP
	}
	if ip := net.ParseIP(host); ip != nil {
		if usable(ip) {
			return ip, nil
		}
		return nil, errCFOriginIP
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := s.lookupPublicHostFn()(ctx, host)
	if err != nil {
		return nil, errCFOriginIP
	}
	var ipv6 net.IP
	for _, ip := range ips {
		if !usable(ip) {
			continue
		}
		if ip.To4() != nil {
			return ip, nil
		}
		if ipv6 == nil {
			ipv6 = ip
		}
	}
	if ipv6 != nil {
		return ipv6, nil
	}
	return nil, errCFOriginIP
}

func readCFOriginRequest(c *gin.Context) (originIP string, hasOriginIP, ok bool) {
	const maxBody = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", false, true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var fields map[string]json.RawMessage
	if raw[0] != '{' {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	if err := dec.Decode(&fields); err != nil {
		slog.WarnContext(c.Request.Context(), "decode cloudflare origin ip request failed", "err", sanitizeReasonError(err))
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	if dec.Decode(new(any)) != io.EOF {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	if len(fields) == 0 {
		return "", false, true
	}
	value := bytes.TrimSpace(fields["origin_ip"])
	if len(fields) != 1 || len(value) == 0 || value[0] != '"' {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	if err := json.Unmarshal(value, &originIP); err != nil {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	return originIP, true, true
}

func (s *Server) cfCheckUnmanagedConflict(ctx context.Context, a cfAccount, hostname string, ownedIDs map[string]bool) error {
	var existing []cfRecord
	if err := s.cfRequest(ctx, a, http.MethodGet, "?name="+url.QueryEscape(hostname), nil, &existing); err != nil {
		return err
	}
	for _, item := range existing {
		typ := strings.ToUpper(strings.TrimSpace(item.Type))
		if typ != "A" && typ != "AAAA" && typ != "CNAME" {
			continue
		}
		if !ownedIDs[item.ID] {
			return errCFRecordConflict
		}
	}
	return nil
}

func (s *Server) createGateCFDNS(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	originIP, hasOriginIP, ok := readCFOriginRequest(c)
	if !ok {
		return
	}
	record, err := s.syncGateCFDNS(c.Request.Context(), g.ID, originIP, hasOriginIP)
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "gate_not_found")
			return
		}
		failCF(c, err)
		return
	}
	s.audit(c, "gate.cf-dns", "gate:"+itoa(g.ID), "ok")
	c.JSON(200, record)
}

func (s *Server) syncGateCFDNS(ctx context.Context, gateID int, originIP string, hasOriginIP bool) (cfManagedRecord, error) {
	var record cfManagedRecord
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		g, err := s.Store.Ent.Gate.Get(ctx, gateID)
		if err != nil {
			return err
		}
		if g.Status != gate.StatusActive {
			return errCFGateNotActive
		}
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if !a.Enabled {
			return errCFUnconfigured
		}
		old, hasOld := a.Records[g.ID]
		origin := strings.TrimSpace(originIP)
		manualOrigin := hasOriginIP && origin != ""
		if !hasOriginIP && hasOld && recordIsManualOrigin(old, g.PublicHost) {
			origin, manualOrigin = old.IP, true
		}
		publicHost := g.PublicHost
		if manualOrigin {
			publicHost = ""
		}
		addr, err := s.resolveCFOriginIP(ctx, origin, publicHost)
		if err != nil {
			return err
		}
		name, err := gateCFHostname(a, g)
		if err != nil {
			return err
		}
		if hasOld && isFirstLevelCFHostname(a.ZoneName, old.Hostname) {
			name = old.Hostname
		}
		typ := "AAAA"
		if addr.To4() != nil {
			typ = "A"
		}
		ownedIDs := map[string]bool{}
		if old.RecordID != "" {
			ownedIDs[old.RecordID] = true
		}
		for _, staleID := range old.StaleRecordIDs {
			if staleID != "" {
				ownedIDs[staleID] = true
			}
		}
		if err := s.cfCheckUnmanagedConflict(ctx, a, name, ownedIDs); err != nil {
			return err
		}
		proxied := true
		data := cfRecord{Type: typ, Name: name, Content: addr.String(), TTL: 1, Proxied: &proxied}
		patch := hasOld && old.RecordID != "" && old.Type == typ && name == old.Hostname
		recordID := old.RecordID
		if patch {
			if err := s.cfRequest(ctx, a, http.MethodPatch, "/"+url.PathEscape(old.RecordID), data, nil); err != nil {
				return err
			}
		} else {
			item, err := s.cfCreateRecord(ctx, a, data)
			if err != nil {
				return err
			}
			recordID = item.ID
		}
		record = cfManagedRecord{
			Hostname: name, RecordID: recordID, Type: typ, IP: data.Content,
			ManualOrigin: boolPtr(manualOrigin), GateID: g.ID, GateName: g.Name,
			UpdatedAt:      time.Now().UTC(),
			StaleRecordIDs: mergeStaleRecordIDs(old.StaleRecordIDs, old.RecordID, recordID),
		}
		a.Records[g.ID] = record
		// Persist the replacement and its cleanup work before deleting the old DNS record.
		if err := s.saveCFAccount(ctx, a); err != nil {
			if patch {
				return err
			}
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			return errors.Join(err, s.cfDeleteRecord(cleanup, a, recordID))
		}
		cert, err := s.issueCFExactCert(ctx, a, g.ID, name)
		if err != nil {
			a.LastError = trimErr(err)
			_ = s.saveCFAccount(context.WithoutCancel(ctx), a)
			return err
		}
		nodeUpdated := false
		if err := s.withCertificateGate(context.WithoutCancel(ctx), &g.ID, func(txCtx context.Context) error {
			tx, err := s.Store.Ent.Tx(txCtx)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			nodes, err := tx.Node.Query().Where(node.GateIDEQ(g.ID)).All(txCtx)
			if err != nil {
				return err
			}
			for _, n := range nodes {
				if isRelayNode(n) {
					continue
				}
				cdnHost := nodeSetting(n.Settings, "cdn_host")
				matchesOld := hasOld && old.Hostname != "" && cdnHost == old.Hostname
				matchesLegacy := isLegacyCFHostname(a, cdnHost)
				matchesWildcard := a.WildcardCertID > 0 && n.CertID != nil && *n.CertID == a.WildcardCertID
				matchesNew := cdnHost == name && (n.CertID == nil || *n.CertID != cert.ID || nodeSetting(n.Settings, "tls_sni") != name)
				if !matchesOld && !matchesLegacy && !matchesWildcard && !matchesNew {
					continue
				}
				st := maps.Clone(n.Settings)
				if st == nil {
					st = map[string]any{}
				}
				changed := false
				if cdnHost != name && (matchesOld || matchesLegacy || matchesNew || matchesWildcard || hasNodeEdgePool(n) || cdnHost != "") {
					st["cdn_host"] = name
					changed = true
				}
				if nodeSetting(st, "tls_sni") != name {
					st["tls_sni"] = name
					changed = true
				}
				needCert := n.CertID == nil || *n.CertID != cert.ID
				if !changed && !needCert {
					continue
				}
				upd := tx.Node.UpdateOneID(n.ID)
				if changed {
					upd.SetSettings(st)
				}
				if needCert {
					upd.SetCertID(cert.ID)
				}
				if err := upd.Exec(txCtx); err != nil {
					return err
				}
				nodeUpdated = true
			}
			if nodeUpdated {
				if err := tx.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Exec(txCtx); err != nil {
					return err
				}
			}
			return tx.Commit()
		}); err != nil {
			return err
		}
		if nodeUpdated {
			pubCtx := context.WithoutCancel(ctx)
			_ = s.pushCertFiles(pubCtx, cert.ID)
			s.waiters.notify(g.ID)
			_ = s.Store.Notifications.Publish(pubCtx, "gate:"+itoa(g.ID))
			_ = s.Store.InvalidateSubscriptionCache(pubCtx)
			s.notifyConsole("gate", itoa(g.ID))
		}
		if err := s.cleanupCFStaleRecords(ctx, a, &record); err != nil {
			return err
		}
		if latest, rErr := s.readCFAccount(ctx); rErr == nil {
			a = latest
			record = a.Records[g.ID]
		}
		if a.LastError != "" {
			a.LastError = ""
			if err := s.saveCFAccount(ctx, a); err != nil {
				return err
			}
		}
		return s.tryCleanupCFWildcardCert(ctx, &a)
	})
	return record, err
}

func (s *Server) cfMigrationJobRunning() bool {
	j, ok := s.jobs.Get("cf-migrate")
	return ok && j.Status == jobRunning
}

func (s *Server) cfWildcardStillReferenced(ctx context.Context, a cfAccount) (bool, error) {
	if a.WildcardCertID <= 0 {
		return false, nil
	}
	n, err := s.Store.Ent.Node.Query().Where(node.CertIDEQ(a.WildcardCertID)).Count(ctx)
	if err != nil {
		return true, err
	}
	return n > 0, nil
}

func (s *Server) cfMigrationPending(ctx context.Context, a cfAccount) (bool, error) {
	if s.cfMigrationJobRunning() {
		return true, nil
	}
	if cfAccountHasPendingRecords(a) {
		return true, nil
	}
	return s.cfWildcardStillReferenced(ctx, a)
}

func (s *Server) tryCleanupCFWildcardCert(ctx context.Context, a *cfAccount) error {
	if a == nil || a.WildcardCertID <= 0 {
		return nil
	}
	if cfAccountHasPendingRecords(*a) {
		return nil
	}
	refCount, err := s.Store.Ent.Node.Query().Where(node.CertIDEQ(a.WildcardCertID)).Count(ctx)
	if err != nil || refCount > 0 {
		return err
	}
	oldID := a.WildcardCertID
	if err := s.Store.Ent.Certificate.DeleteOneID(oldID).Exec(ctx); err != nil && !ent.IsNotFound(err) {
		return err
	}
	a.WildcardCertID = 0
	return s.saveCFAccount(ctx, *a)
}

func (s *Server) migrateCFRecords(c *gin.Context) {
	ctx := c.Request.Context()
	a, err := s.readCFAccount(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	if !a.Enabled || a.ZoneID == "" || a.ZoneName == "" {
		failure(c, 422, errCFUnconfigured.Error())
		return
	}
	force := c.Query("force") == "true"
	actor, ip := c.GetInt("user_id"), c.ClientIP()
	trace := taskTrace(ctx)
	job := s.jobs.StartWith(jobSpec{
		ID:        "cf-migrate",
		Kind:      "cloudflare",
		Title:     "迁移 Cloudflare 一级域名与精确证书",
		Owner:     actor,
		Trace:     trace,
		CancelMsg: "已取消 Cloudflare 迁移",
	}, func(bg context.Context, run JobRun) (map[string]any, error) {
		bg = withTrace(bg, trace)
		return s.runCFMigration(bg, run, actor, ip, force)
	})
	c.JSON(202, gin.H{"job": job})
}

func (s *Server) runCFMigration(ctx context.Context, run JobRun, actor int, ip string, force bool) (map[string]any, error) {
	a, err := s.readCFAccount(ctx)
	if err != nil {
		return nil, err
	}
	if !a.Enabled {
		return nil, errCFUnconfigured
	}
	ids := make([]int, 0, len(a.Records))
	for id := range a.Records {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	migrated := []int{}
	skipped := []map[string]any{}
	failed := []map[string]any{}
	now := time.Now()
	for i, gid := range ids {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if force {
			_ = s.Store.KV.Del(ctx, "cf-migrate-wait:"+itoa(gid))
		}
		rec := a.Records[gid]
		isLegacy := !isFirstLevelCFHostname(a.ZoneName, rec.Hostname)
		hasStale := len(cfRecordStaleIDs(rec)) > 0
		staleOnly := false
		stepLabel := "正在迁移 VPS #" + itoa(gid)
		g, gErr := s.Store.Ent.Gate.Get(ctx, gid)
		if gErr != nil {
			if ent.IsNotFound(gErr) {
				if !isLegacy && hasStale {
					staleOnly = true
					stepLabel = "正在清理 VPS #" + itoa(gid) + "（" + firstNonEmpty(rec.GateName, "已删除 VPS") + "）残留 DNS 记录"
				} else {
					skipped = append(skipped, map[string]any{"gate_id": gid, "reason": "orphaned"})
					continue
				}
			} else {
				failed = append(failed, map[string]any{"gate_id": gid, "error": trimErr(gErr)})
				continue
			}
		} else if g.Status != gate.StatusActive {
			if !isLegacy && hasStale {
				staleOnly = true
				stepLabel = "正在清理 VPS #" + itoa(gid) + "（" + g.Name + "）残留 DNS 记录"
			} else {
				skipped = append(skipped, map[string]any{"gate_id": gid, "reason": "gate_not_active"})
				continue
			}
		} else {
			cert, cErr := s.findCFExactCert(ctx, gid, rec.Hostname)
			usable := cErr == nil && cert != nil
			if usable {
				usable, _ = certUsable(cert, now)
			}
			needsNodeSync := false
			if usable {
				nodes, nErr := s.Store.Ent.Node.Query().Where(node.GateIDEQ(gid)).All(ctx)
				if nErr == nil {
					for _, n := range nodes {
						if isRelayNode(n) {
							continue
						}
						cdnHost := nodeSetting(n.Settings, "cdn_host")
						if a.WildcardCertID > 0 && n.CertID != nil && *n.CertID == a.WildcardCertID ||
							isLegacyCFHostname(a, cdnHost) ||
							cdnHost == rec.Hostname && (n.CertID == nil || *n.CertID != cert.ID || nodeSetting(n.Settings, "tls_sni") != rec.Hostname) {
							needsNodeSync = true
							break
						}
					}
				}
			}
			if !isLegacy && !hasStale && usable && !needsNodeSync {
				continue
			}
			if !isLegacy && usable && !needsNodeSync {
				staleOnly = true
				stepLabel = "正在清理 VPS #" + itoa(gid) + "（" + g.Name + "）残留 DNS 记录"
			} else {
				stepLabel = "正在迁移 VPS #" + itoa(gid) + "（" + g.Name + "）"
			}
		}
		if !force {
			if _, waiting, _ := s.Store.KV.Get(ctx, "cf-migrate-wait:"+itoa(gid)); waiting {
				skipped = append(skipped, map[string]any{"gate_id": gid, "reason": "backoff"})
				continue
			}
		}
		run.Step(stepLabel)
		var opErr error
		if staleOnly {
			opErr = s.cleanupGateCFStaleRecords(ctx, gid)
		} else {
			_, opErr = s.syncGateCFDNS(ctx, gid, "", false)
		}
		if opErr != nil {
			backoff := s.kvBackoff(ctx, "cf-migrate-fail:"+itoa(gid))
			_ = s.Store.KV.Set(ctx, "cf-migrate-wait:"+itoa(gid), "1", backoff)
			failed = append(failed, map[string]any{"gate_id": gid, "error": trimErr(opErr), "retry_after": backoff.String()})
		} else {
			_ = s.Store.KV.Del(ctx, "cf-migrate-fail:"+itoa(gid))
			_ = s.Store.KV.Del(ctx, "cf-migrate-wait:"+itoa(gid))
			migrated = append(migrated, gid)
		}
		run.SetOutput(map[string]any{"migrated": migrated, "failed": failed, "skipped": skipped})
		pace := s.cfMigratePaceDuration()
		if i+1 < len(ids) && pace > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(pace):
			}
		}
	}
	wildcardCleaned := false
	_ = s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		latest, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		hadWildcard := latest.WildcardCertID > 0
		if err := s.tryCleanupCFWildcardCert(ctx, &latest); err != nil {
			return err
		}
		wildcardCleaned = hadWildcard && latest.WildcardCertID == 0
		return nil
	})
	auditResult := "ok"
	if len(failed) > 0 {
		auditResult = "failed"
	}
	_, _ = s.Store.Ent.Audit.Create().SetActor(actor).SetAction("cloudflare.migrate").SetTarget(cfAccountKey).SetResult(auditResult).SetIP(ip).
		SetDetail(map[string]any{"migrated": migrated, "failed": failed, "skipped": skipped, "wildcard_cleaned": wildcardCleaned}).Save(context.WithoutCancel(ctx))
	res := map[string]any{"migrated": migrated, "failed": failed, "skipped": skipped, "wildcard_cleaned": wildcardCleaned}
	if len(failed) > 0 {
		return res, fmt.Errorf("%d 台 VPS Cloudflare 迁移失败", len(failed))
	}
	return res, nil
}

func (s *Server) ensureCFGreyHostRecord(ctx context.Context, hostname, rawIP string) (cfRecord, error) {
	hostname = normalizeEdgeAddr(hostname)
	if hostname == "" {
		return cfRecord{}, errCFHostOutOfZone
	}
	addr, err := s.resolveCFOriginIP(ctx, rawIP, "")
	if err != nil {
		return cfRecord{}, err
	}
	typ := "AAAA"
	if addr.To4() != nil {
		typ = "A"
	}
	var out cfRecord
	err = s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if !a.Enabled || a.ZoneID == "" || a.ZoneName == "" {
			return errCFUnconfigured
		}
		label, ok := strings.CutSuffix(hostname, "."+a.ZoneName)
		if !ok || label == "" || len(hostname) > 253 {
			return errCFHostOutOfZone
		}
		for _, part := range strings.Split(label, ".") {
			if !cfDNSLabel(part) {
				return errCFHostOutOfZone
			}
		}
		for _, rec := range a.Records {
			if strings.EqualFold(rec.Hostname, hostname) {
				return errCFRecordConflict
			}
		}
		owned := map[string]bool{}
		old, hasOld := a.ServiceRecords[hostname]
		if hasOld && old.RecordID != "" {
			owned[old.RecordID] = true
		}
		if err := s.cfCheckUnmanagedConflict(ctx, a, hostname, owned); err != nil {
			return err
		}
		proxied := false
		data := cfRecord{Type: typ, Name: hostname, Content: addr.String(), TTL: 1, Proxied: &proxied}
		if hasOld && old.RecordID != "" && old.Type == typ {
			if err := s.cfRequest(ctx, a, http.MethodPatch, "/"+url.PathEscape(old.RecordID), data, nil); err != nil {
				return err
			}
			out = data
			out.ID = old.RecordID
		} else {
			created, err := s.cfCreateRecord(ctx, a, data)
			if err != nil {
				return err
			}
			out = created
			if out.Name == "" {
				out.Name = hostname
			}
			if out.Type == "" {
				out.Type = typ
			}
			if out.Content == "" {
				out.Content = addr.String()
			}
			if out.Proxied == nil {
				out.Proxied = &proxied
			}
		}
		if a.ServiceRecords == nil {
			a.ServiceRecords = map[string]cfServiceRecord{}
		}
		a.ServiceRecords[hostname] = cfServiceRecord{
			Hostname:  hostname,
			RecordID:  out.ID,
			Type:      typ,
			IP:        addr.String(),
			UpdatedAt: time.Now().UTC(),
		}
		if err := s.saveCFAccount(ctx, a); err != nil {
			if !(hasOld && old.RecordID != "" && old.Type == typ) {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
				defer cancel()
				_ = s.cfDeleteRecord(cleanup, a, out.ID)
			}
			return err
		}
		if hasOld && old.RecordID != "" && old.RecordID != out.ID {
			_ = s.cfDeleteRecord(ctx, a, old.RecordID)
		}
		return nil
	})
	return out, err
}

func (s *Server) removeGateCFDNS(ctx context.Context, id int, requireGateIfMissing bool) (bool, error) {
	var deleted bool
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		record, ok := a.Records[id]
		if !ok {
			if requireGateIfMissing {
				exists, err := s.Store.Ent.Gate.Query().Where(gate.IDEQ(id)).Exist(ctx)
				if err != nil {
					return err
				}
				if !exists {
					return errCFGateNotFound
				}
			}
			return nil
		}
		var primaryErr error
		if record.RecordID != "" {
			primaryErr = s.cfDeleteRecord(ctx, a, record.RecordID)
		}
		ids := mergeStaleRecordIDs(record.StaleRecordIDs, "", record.RecordID)
		remaining, staleErr := s.deleteCFRecordIDs(ctx, a, ids)
		if primaryErr == nil {
			record.RecordID = ""
		}
		record.StaleRecordIDs = remaining
		clean := record.RecordID == "" && len(remaining) == 0
		if clean {
			delete(a.Records, id)
		} else {
			a.Records[id] = record
		}
		saveErr := s.saveCFAccount(ctx, a)
		deleted = clean && saveErr == nil
		return errors.Join(primaryErr, staleErr, saveErr)
	})
	return deleted, err
}

func (s *Server) deleteCFManagedRecord(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	deleted, err := s.removeGateCFDNS(c.Request.Context(), id, false)
	if err != nil {
		failCF(c, err)
		return
	}
	if !deleted {
		failure(c, 404, "cf_record_not_found")
		return
	}
	s.audit(c, "settings.cloudflare.record", "gate:"+itoa(id), "deleted")
	c.JSON(200, gin.H{"deleted": true})
}

func (s *Server) deleteGateCFDNS(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	_, err = s.removeGateCFDNS(c.Request.Context(), id, true)
	if errors.Is(err, errCFGateNotFound) {
		failure(c, 404, "gate_not_found")
		return
	}
	if err != nil {
		failCF(c, err)
		return
	}
	s.audit(c, "gate.cf-dns", "gate:"+itoa(id), "deleted")
	c.JSON(200, gin.H{"deleted": true})
}

func (s *Server) cleanupGateCFDNS(ctx context.Context, gateID int) string {
	if _, err := s.removeGateCFDNS(ctx, gateID, false); err != nil {
		return "Cloudflare DNS 清理失败：" + trimErr(err)
	}
	return ""
}

func (s *Server) gateCFDNSHostname(ctx context.Context, gateID int) string {
	a, err := s.readCFAccount(ctx)
	if err != nil {
		return ""
	}
	return a.Records[gateID].Hostname
}

func (s *Server) cfCertificateForHost(ctx context.Context, host string) (*ent.Certificate, error) {
	host = normalizeEdgeAddr(host)
	if host == "" || strings.Contains(host, "*") {
		return nil, nil
	}
	a, err := s.readCFAccount(ctx)
	if err != nil || !a.Enabled {
		return nil, err
	}
	now := time.Now()
	exactList, err := s.Store.Ent.Certificate.Query().
		Where(certificate.SourceEQ(certificate.SourceCfDNS), certificate.DomainEQ(host)).
		Order(ent.Desc(certificate.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, cert := range exactList {
		if ready, _ := certUsable(cert, now); ready {
			return cert, nil
		}
	}
	// 仅对未迁移的旧二级前缀域保留只读泛域名回退。
	if a.WildcardCertID > 0 && a.Prefix != "" {
		if label, ok := strings.CutSuffix(host, "."+a.Prefix+"."+a.ZoneName); ok && cfDNSLabel(label) {
			cert, err := s.Store.Ent.Certificate.Get(ctx, a.WildcardCertID)
			if ent.IsNotFound(err) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			if ready, _ := certUsable(cert, now); cert.Source == certificate.SourceCfDNS && ready {
				return cert, nil
			}
		}
	}
	return nil, nil
}

func (s *Server) cfCertForGate(ctx context.Context, gateID int) (*ent.Certificate, string) {
	host := s.gateCFDNSHostname(ctx, gateID)
	if host == "" {
		return nil, ""
	}
	if cert, err := s.findCFExactCert(ctx, gateID, host); err == nil && cert != nil {
		if ready, _ := certUsable(cert, time.Now()); ready {
			return cert, host
		}
	}
	cert, err := s.cfCertificateForHost(ctx, host)
	if err != nil || cert == nil {
		return nil, ""
	}
	return cert, host
}

func nodeCertificateSNI(cert *ent.Certificate, settings map[string]any) string {
	if cert.Source != certificate.SourceCfDNS {
		if suffix, wildcard := strings.CutPrefix(cert.Domain, "*."); wildcard {
			host := nodeSetting(settings, "cdn_host")
			if label, ok := strings.CutSuffix(host, "."+suffix); ok && cfDNSLabel(label) {
				return host
			}
		}
	}
	return cert.Domain
}

const weirOriginRuleRefPrefix = "weir-origin-"

func cfOriginRulePermissionDenied(err error) bool {
	var apiErr *cfAPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Status == http.StatusForbidden || apiErr.Status == http.StatusUnauthorized
}

func cloneCFCustomOriginRule(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == "version" || k == "last_updated" {
			continue
		}
		out[k] = v
	}
	return out
}

func (s *Server) syncCFOriginRulesHandler(c *gin.Context) {
	res, err := s.syncCFOriginRules(c.Request.Context())
	if err != nil {
		s.audit(c, "settings.cloudflare.origin_rules", cfAccountKey, "failed")
		failCF(c, err)
		return
	}
	s.audit(c, "settings.cloudflare.origin_rules", cfAccountKey, "ok")
	c.JSON(200, res)
}

// syncCFOriginRules 按托管 zone 下启用了 CF 优选的节点汇总 hostname -> nodePort，
// 通过 Cloudflare Rulesets API (http_request_origin) 仅维护 weir-origin-* 规则并保留用户既有规则。
func (s *Server) syncCFOriginRules(ctx context.Context) (gin.H, error) {
	var res gin.H
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if !a.Enabled || a.Token == "" || a.ZoneID == "" || a.ZoneName == "" {
			return errCFUnconfigured
		}

		edgeNodes, err := s.Store.Ent.Node.Query().
			Where(node.EnabledEQ(true), node.EdgeModeIn("edge", "edge+direct")).
			Order(node.ByID()).
			All(ctx)
		if err != nil {
			return err
		}
		desired := map[string]int{}
		for _, n := range edgeNodes {
			if !supportsNodeEdge(n) {
				continue
			}
			host := normalizeEdgeAddr(nodeSetting(n.Settings, "cdn_host"))
			if host == "" {
				continue
			}
			if !isFirstLevelCFHostname(a.ZoneName, host) && !isLegacyCFHostname(a, host) {
				continue
			}
			port := nodePort(n)
			if port <= 0 {
				continue
			}
			if prevPort, exists := desired[host]; exists && prevPort != port {
				return fmt.Errorf("%w: %s 同时指向端口 %d 与 %d", errCFOriginRulePortConflict, host, prevPort, port)
			}
			desired[host] = port
		}

		entrypointPath := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/phases/http_request_origin/entrypoint"
		var entrypoint struct {
			ID    string           `json:"id"`
			Rules []map[string]any `json:"rules"`
		}
		rulesetMissing := false
		if err := s.cfAPI(ctx, a.Token, http.MethodGet, entrypointPath, nil, &entrypoint); err != nil {
			var apiErr *cfAPIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				rulesetMissing = true
			} else if cfOriginRulePermissionDenied(err) {
				a.OriginRulesStatus = "permission_missing"
				a.OriginRulesError = "Cloudflare API Token 缺少 Origin Rules 编辑权限（需开通 Zone: Origin Rules: Edit）"
				_ = s.saveCFAccount(context.WithoutCancel(ctx), a)
				return fmt.Errorf("%w: %s", errCFOriginRulesPermission, a.OriginRulesError)
			} else {
				a.OriginRulesStatus = "error"
				a.OriginRulesError = trimErr(err)
				_ = s.saveCFAccount(context.WithoutCancel(ctx), a)
				return err
			}
		}

		merged := make([]map[string]any, 0, len(entrypoint.Rules)+len(desired))
		preservedCustom := 0
		for _, r := range entrypoint.Rules {
			ref, _ := r["ref"].(string)
			if strings.HasPrefix(ref, weirOriginRuleRefPrefix) {
				continue
			}
			merged = append(merged, cloneCFCustomOriginRule(r))
			preservedCustom++
		}

		hosts := make([]string, 0, len(desired))
		for h := range desired {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			port := desired[h]
			merged = append(merged, map[string]any{
				"ref":         weirOriginRuleRefPrefix + digest(h)[:16],
				"expression":  fmt.Sprintf("(http.host eq %q)", h),
				"description": "Weir managed origin port for " + h,
				"action":      "route",
				"action_parameters": map[string]any{
					"origin": map[string]any{
						"port": port,
					},
				},
				"enabled": true,
			})
		}

		if !(rulesetMissing && len(desired) == 0 && len(merged) == 0) {
			body := map[string]any{"rules": merged}
			if err := s.cfAPI(ctx, a.Token, http.MethodPut, entrypointPath, body, &entrypoint); err != nil {
				if cfOriginRulePermissionDenied(err) {
					a.OriginRulesStatus = "permission_missing"
					a.OriginRulesError = "Cloudflare API Token 缺少 Origin Rules 编辑权限（需开通 Zone: Origin Rules: Edit）"
					_ = s.saveCFAccount(context.WithoutCancel(ctx), a)
					return fmt.Errorf("%w: %s", errCFOriginRulesPermission, a.OriginRulesError)
				}
				a.OriginRulesStatus = "error"
				a.OriginRulesError = trimErr(err)
				_ = s.saveCFAccount(context.WithoutCancel(ctx), a)
				return err
			}
		}

		now := time.Now().UTC()
		cnt := len(desired)
		a.OriginRulesStatus = "ok"
		a.OriginRulesCount = &cnt
		a.OriginRulesSyncedAt = &now
		a.OriginRulesError = ""
		if err := s.saveCFAccount(context.WithoutCancel(ctx), a); err != nil {
			return err
		}
		res = gin.H{
			"ok":               true,
			"managed_rules":    cnt,
			"preserved_custom": preservedCustom,
			"synced_at":        now,
			"rules":            hosts,
		}
		return nil
	})
	return res, err
}

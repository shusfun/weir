package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/acme"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const cfAccountKey = "cf-account"

type cfAccount struct {
	Enabled        bool                    `json:"enabled"`
	Token          string                  `json:"api_token"`
	ZoneID         string                  `json:"zone_id"`
	ZoneName       string                  `json:"zone_name"`
	Prefix         string                  `json:"subdomain_prefix"`
	WildcardCertID int                     `json:"wildcard_cert_id"`
	VerifiedAt     *time.Time              `json:"verified_at"`
	Records        map[int]cfManagedRecord `json:"managed_records"`
	LastError      string                  `json:"last_error"`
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

func (a cfAccount) domain() string { return a.Prefix + "." + a.ZoneName }

func (s *Server) cloudflareRoutes(admin *gin.RouterGroup) {
	admin.GET("/settings/cloudflare", s.getCFAccount)
	admin.PUT("/settings/cloudflare", s.putCFAccount)
	admin.DELETE("/settings/cloudflare", s.deleteCFAccount)
	admin.DELETE("/settings/cloudflare/records/:id", s.deleteCFManagedRecord)
	admin.POST("/settings/cloudflare/test", s.testCFAccount)
	admin.POST("/settings/cloudflare/issue-wildcard", s.issueCFWildcard)
	admin.POST("/gates/:id/cf-dns", s.createGateCFDNS)
	admin.DELETE("/gates/:id/cf-dns", s.deleteGateCFDNS)
}

func (s *Server) readCFAccount(ctx context.Context) (cfAccount, error) {
	a := cfAccount{Records: map[int]cfManagedRecord{}}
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
		Orphaned bool `json:"orphaned"`
	}
	records := make(map[int]recordView, len(a.Records))
	orphans := 0
	if len(a.Records) > 0 {
		gates, err := s.Store.Ent.Gate.Query().Select(gate.FieldID, gate.FieldPublicHost).All(ctx)
		if err != nil {
			return nil, err
		}
		hostByGate := make(map[int]string, len(gates))
		for _, g := range gates {
			hostByGate[g.ID] = g.PublicHost
		}
		for id, record := range a.Records {
			host, exists := hostByGate[id]
			orphaned := !exists
			if orphaned {
				orphans++
			}
			if record.ManualOrigin == nil {
				record.ManualOrigin = boolPtr(recordIsManualOrigin(record, host))
			}
			records[id] = recordView{cfManagedRecord: record, Orphaned: orphaned}
		}
	}
	v := gin.H{"enabled": a.Enabled, "token_set": a.Token != "", "zone_id": a.ZoneID, "zone_name": a.ZoneName, "subdomain_prefix": a.Prefix, "wildcard_cert_id": nil, "wildcard_cert_health": "unknown", "wildcard_not_after": nil, "verified_at": a.VerifiedAt, "managed_records_count": len(records), "managed_records": records, "orphaned_records_count": orphans, "last_error": a.LastError}
	if a.WildcardCertID > 0 {
		v["wildcard_cert_id"] = a.WildcardCertID
		if c, err := s.Store.Ent.Certificate.Get(ctx, a.WildcardCertID); err == nil {
			v["wildcard_cert_health"], v["wildcard_not_after"] = certHealth(c, time.Now()), c.NotAfter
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
	if !cfDNSLabel(req.ZoneID) || req.ZoneName == "" || net.ParseIP(req.ZoneName) != nil || !cfDNSLabel(req.Prefix) || len(req.Prefix)+len(req.ZoneName) > 241 {
		failure(c, 422, "invalid_cloudflare_settings")
		return
	}
	if req.Token != nil && (len(*req.Token) > 4096 || strings.ContainsAny(*req.Token, "\r\n")) {
		failure(c, 422, "invalid_cloudflare_settings")
		return
	}
	ctx := c.Request.Context()
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		scopeChanged := a.ZoneID != req.ZoneID || a.ZoneName != req.ZoneName || a.Prefix != req.Prefix
		if scopeChanged && len(a.Records) > 0 {
			return errCFRecordsInUse
		}
		if req.Token != nil && strings.TrimSpace(*req.Token) != "" {
			if a.Token, err = s.Crypto.Encrypt(strings.TrimSpace(*req.Token)); err != nil {
				return err
			}
			a.VerifiedAt = nil
		}
		if req.Enabled && a.Token == "" {
			return errCFUnconfigured
		}
		if scopeChanged {
			a.WildcardCertID = 0
			a.VerifiedAt = nil
		}
		a.Enabled, a.ZoneID, a.ZoneName, a.Prefix, a.LastError = req.Enabled, req.ZoneID, req.ZoneName, req.Prefix, ""
		return s.saveCFAccount(ctx, a)
	})
	if err != nil {
		failCF(c, err)
		return
	}
	s.audit(c, "settings.cloudflare", cfAccountKey, "ok")
	s.getCFAccount(c)
}

var (
	errCFUnconfigured  = errors.New("cloudflare_not_configured")
	errCFRecordsInUse  = errors.New("cloudflare_managed_records_in_use")
	errCFOriginIP      = errors.New("cloudflare_invalid_origin_ip")
	errCFGateNotFound  = errors.New("gate_not_found")
	errCFGateNotActive = errors.New("gate_not_active")
)

func failCF(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errCFUnconfigured), errors.Is(err, errCFOriginIP):
		failure(c, 422, err.Error())
	case errors.Is(err, errCFRecordsInUse), errors.Is(err, errCFGateNotActive):
		failure(c, 409, err.Error())
	default:
		failDetail(c, 502, "cloudflare_failed", trimErr(err), nil)
	}
}

func (s *Server) deleteCFAccount(c *gin.Context) {
	ctx := c.Request.Context()
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, err := s.readCFAccount(ctx)
		if err != nil {
			return err
		}
		if len(a.Records) > 0 && c.Query("force") != "true" {
			return errCFRecordsInUse
		}
		_, err = s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(cfAccountKey)).Exec(ctx)
		return err
	})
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

func (s *Server) cfAPI(ctx context.Context, sealed, method, path string, body, result any) error {
	if sealed == "" {
		return errCFUnconfigured
	}
	token, err := s.Crypto.Decrypt(sealed)
	if err != nil {
		return err
	}
	base := firstNonEmpty(s.cfAPIBase, "https://api.cloudflare.com/client/v4")
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var payload struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Errors  []struct {
			Code int `json:"code"`
		} `json:"errors"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload)
	if err != nil || !payload.Success || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e := &cfAPIError{Status: resp.StatusCode}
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
		if req.Token != "" {
			if a.Token, err = s.Crypto.Encrypt(req.Token); err != nil {
				return err
			}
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
		return errors.Join(err, s.saveCFAccount(context.WithoutCancel(ctx), a))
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

var cfLookupTXT = net.DefaultResolver.LookupTXT

func (s *Server) issueCFDNSCert(ctx context.Context, a cfAccount, domain string) (cert, key string, err error) {
	if !a.Enabled || domain != "*."+a.domain() {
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
			values, _ := cfLookupTXT(wait, ch.TXTRecord)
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

func (s *Server) issueCFWildcard(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Minute)
	defer cancel()
	var a cfAccount
	var cert *ent.Certificate
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		var err error
		if a, err = s.readCFAccount(ctx); err != nil {
			return err
		}
		domain := "*." + a.domain()
		certPEM, keyPEM, err := s.issueCFDNSCert(ctx, a, domain)
		if err != nil {
			a.LastError = trimErr(err)
			return errors.Join(err, s.saveCFAccount(context.WithoutCancel(ctx), a))
		}
		ctx = context.WithoutCancel(ctx)
		if a.WildcardCertID > 0 {
			cert, err = s.Store.Ent.Certificate.Get(ctx, a.WildcardCertID)
			if err == nil {
				parsed, parseErr := parseCertPair(certPEM, keyPEM)
				if parseErr != nil {
					return parseErr
				}
				sealed, sealErr := s.Crypto.Encrypt(keyPEM)
				if sealErr != nil {
					return sealErr
				}
				err = s.updateIssuedCertificate(ctx, cert, func(u *ent.CertificateUpdate) {
					u.SetCertPem(certPEM).SetKeyPem(sealed).SetNotAfter(parsed.NotAfter).SetSha256(contracts.CertSum(certPEM, keyPEM)).SetStatus(certificate.StatusReady).SetLastError("").SetRenewedAt(time.Now())
				})
				if err == nil {
					cert, err = s.Store.Ent.Certificate.Get(ctx, a.WildcardCertID)
				}
				if err == nil {
					err = s.pushCertFiles(ctx, a.WildcardCertID)
				}
			}
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
		}
		if cert == nil {
			cert, err = s.storeCert(ctx, "Cloudflare 泛域名证书", domain, certificate.SourceCfDNS, nil, certPEM, keyPEM)
			if err != nil {
				return err
			}
		}
		a.WildcardCertID, a.LastError = cert.ID, ""
		return s.saveCFAccount(ctx, a)
	})
	if err != nil {
		failCF(c, err)
		return
	}
	v, err := s.cfAccountView(ctx, a)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v["cert_id"], v["domain"], v["not_after"], v["health"] = cert.ID, cert.Domain, cert.NotAfter, certHealth(cert, time.Now())
	c.JSON(200, v)
}

func gateCFSlug(g *ent.Gate) string {
	var b strings.Builder
	for _, r := range strings.ToLower(g.Name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= 45 {
			break
		}
	}
	label := strings.Trim(b.String(), "-")
	if label == "" {
		return "gate-" + itoa(g.ID)
	}
	return label + "-" + itoa(g.ID)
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

func (s *Server) cleanupCFStaleRecords(ctx context.Context, a cfAccount, record *cfManagedRecord) error {
	ids := mergeStaleRecordIDs(record.StaleRecordIDs, "", record.RecordID)
	remaining, err := s.deleteCFRecordIDs(ctx, a, ids)
	if len(remaining) == len(record.StaleRecordIDs) {
		return err
	}
	record.StaleRecordIDs = remaining
	a.Records[record.GateID] = *record
	return errors.Join(err, s.saveCFAccount(ctx, a))
}

func resolveCFOriginIP(ctx context.Context, originIP, publicHost string) (net.IP, error) {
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
	ips, err := lookupPublicHost(ctx, host)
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
	if raw[0] != '{' || dec.Decode(&fields) != nil || dec.Decode(new(any)) != io.EOF {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	if len(fields) == 0 {
		return "", false, true
	}
	value := bytes.TrimSpace(fields["origin_ip"])
	if len(fields) != 1 || len(value) == 0 || value[0] != '"' || json.Unmarshal(value, &originIP) != nil {
		failure(c, 400, "invalid_request")
		return "", false, false
	}
	return originIP, true, true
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
	ctx := c.Request.Context()
	var record cfManagedRecord
	err := s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		current, err := s.Store.Ent.Gate.Get(ctx, g.ID)
		if err != nil {
			return err
		}
		if current.Status != gate.StatusActive {
			return errCFGateNotActive
		}
		g = current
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
		addr, err := resolveCFOriginIP(ctx, origin, publicHost)
		if err != nil {
			return err
		}
		name, typ := gateCFSlug(g)+"."+a.domain(), "AAAA"
		if len(name) > 253 {
			return errors.New("Cloudflare 托管域名超过 253 字符")
		}
		if addr.To4() != nil {
			typ = "A"
		}
		if hasOld && old.Hostname != "" {
			name = old.Hostname
		}
		proxied := true
		data := cfRecord{Type: typ, Name: name, Content: addr.String(), TTL: 1, Proxied: &proxied}
		patch := hasOld && old.RecordID != "" && old.Type == typ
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
		record = cfManagedRecord{Hostname: name, RecordID: recordID, Type: typ, IP: data.Content, ManualOrigin: boolPtr(manualOrigin),
			GateID: g.ID, GateName: g.Name, UpdatedAt: time.Now().UTC(),
			StaleRecordIDs: mergeStaleRecordIDs(old.StaleRecordIDs, old.RecordID, recordID)}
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
		return s.cleanupCFStaleRecords(ctx, a, &record)
	})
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
	a, err := s.readCFAccount(ctx)
	if err != nil || !a.Enabled || a.WildcardCertID == 0 {
		return nil, err
	}
	label, ok := strings.CutSuffix(host, "."+a.domain())
	if !ok || !cfDNSLabel(label) {
		return nil, nil
	}
	cert, err := s.Store.Ent.Certificate.Get(ctx, a.WildcardCertID)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if ready, _ := certUsable(cert, time.Now()); cert.Source != certificate.SourceCfDNS || !ready {
		return nil, nil
	}
	return cert, nil
}

func (s *Server) cfCertForGate(ctx context.Context, gateID int) (*ent.Certificate, string) {
	host := s.gateCFDNSHostname(ctx, gateID)
	if host == "" {
		return nil, ""
	}
	cert, err := s.cfCertificateForHost(ctx, host)
	if err != nil {
		return nil, ""
	}
	return cert, host
}

func nodeCertificateSNI(cert *ent.Certificate, settings map[string]any) string {
	if suffix, wildcard := strings.CutPrefix(cert.Domain, "*."); wildcard {
		host := nodeSetting(settings, "cdn_host")
		if label, ok := strings.CutSuffix(host, "."+suffix); ok && cfDNSLabel(label) {
			return host
		}
	}
	return cert.Domain
}

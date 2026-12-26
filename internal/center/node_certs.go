package center

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/acme"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

// 节点证书：加 VPS 不需要加 DNS 解析。建节点向导不再有证书一步，中心只决定「为这台 VPS 准备证书」：
//   - Hysteria2 / TUIC 未选证书：按下面同一顺序取可信证书，都取不到才用这台 VPS 共用的 10 年自签（订阅中固定指纹），并记下原因；
//   - Trojan、WS + TLS：必须可信证书，按顺序取得：
//     1. VPS 上有 1Panel 且已填 API 密钥：Gate 经本机 1Panel 申请，1Panel 自动续签；
//     2. 没有 1Panel、Gate 上报 80 端口空闲：中心运行 ACME（shortlived），Gate 临时在 80 端口应答，到期前续签；
//     3. 都不可用：全项目共用的「节点证书域名」（兜底），中心经本机反代完成 HTTP 验证并续签。
// 证书已过期或状态不明的节点不写进订阅；手动上传保留为高级选项。

const nodeCertSettingKey = "node-certs"

// NodeCertSettings 是节点证书设置。account_key 是加密保存的 ACME 账户私钥，不返回给页面。
type NodeCertSettings struct {
	EdgeDomain string `json:"edge_domain"`
	Email      string `json:"email"`
	Staging    bool   `json:"staging"`
	AccountKey string `json:"account_key,omitempty"`
}

func (s *Server) nodeCertSettings(ctx context.Context) NodeCertSettings {
	var v NodeCertSettings
	if row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(nodeCertSettingKey)).Only(ctx); err == nil {
		b, _ := json.Marshal(row.Value)
		_ = json.Unmarshal(b, &v)
	}
	return v
}

func (s *Server) saveNodeCertSettings(ctx context.Context, v NodeCertSettings) error {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return s.Store.Ent.Setting.Create().SetKey(nodeCertSettingKey).SetValue(m).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
}

// SetACMEDirectoryForTest 把签发地址换成隔离测试 CA，并返回恢复函数。生产路径不调用。
func (s *Server) SetACMEDirectoryForTest(fn func(NodeCertSettings) string) func() {
	if fn == nil {
		fn = defaultACMEDirectory
	}
	prev := s.acmeDir.Swap(&fn)
	return func() {
		if prev == nil {
			s.acmeDir.Store(nil)
		} else {
			s.acmeDir.Store(prev)
		}
	}
}

// acmeClient 取得 ACME 客户端；账户私钥第一次使用时生成并加密保存。
func (s *Server) acmeClient(ctx context.Context) (*acme.Client, error) {
	v := s.nodeCertSettings(ctx)
	var key = v.AccountKey
	if key != "" {
		plain, err := s.reveal(key)
		if err != nil {
			return nil, err
		}
		k, err := acme.DecodeKey(plain)
		if err != nil {
			return nil, err
		}
		return &acme.Client{Directory: s.acmeDirectoryURL(v), Key: k, Email: v.Email}, nil
	}
	k, err := acme.NewKey()
	if err != nil {
		return nil, err
	}
	plain, err := acme.EncodeKey(k)
	if err != nil {
		return nil, err
	}
	if v.AccountKey, err = s.Crypto.Encrypt(plain); err != nil {
		return nil, err
	}
	if err = s.saveNodeCertSettings(ctx, v); err != nil {
		return nil, err
	}
	return &acme.Client{Directory: s.acmeDirectoryURL(v), Key: k, Email: v.Email}, nil
}

// —— 1Panel API 密钥：只转发一次，不落库、不写日志、不进审计详情 ——

type panelSecret struct {
	gate    int
	apiKey  string
	expires time.Time
}

var panelSecrets = struct {
	sync.Mutex
	m map[string]panelSecret
}{m: map[string]panelSecret{}}

func putPanelSecret(gate int, apiKey string) string {
	nonce := randomToken(24)
	panelSecrets.Lock()
	defer panelSecrets.Unlock()
	for k, v := range panelSecrets.m {
		if time.Now().After(v.expires) {
			delete(panelSecrets.m, k)
		}
	}
	panelSecrets.m[nonce] = panelSecret{gate: gate, apiKey: apiKey, expires: time.Now().Add(2 * time.Minute)}
	return nonce
}

// takePanelSecret 只能取一次，且只能由提交时指定的那台 Gate 取。
func takePanelSecret(gate int, nonce string) (string, bool) {
	panelSecrets.Lock()
	defer panelSecrets.Unlock()
	v, ok := panelSecrets.m[nonce]
	if !ok || v.gate != gate || time.Now().After(v.expires) {
		return "", false
	}
	delete(panelSecrets.m, nonce)
	return v.apiKey, true
}

func (s *Server) agentPanelSecret(c *gin.Context) {
	var req struct {
		Nonce string `json:"nonce"`
	}
	if !bind(c, &req) {
		return
	}
	key, ok := takePanelSecret(gateFrom(c).ID, req.Nonce)
	if !ok {
		failure(c, 404, "secret_not_found")
		return
	}
	c.JSON(200, gin.H{"api_key": key})
}

func (s *Server) nodeCertRoutes(admin *gin.RouterGroup) {
	admin.GET("/node-certs", s.getNodeCertSettings)
	admin.PUT("/node-certs", s.putNodeCertSettings)
	admin.PUT("/gates/:id/panel", s.asJob("1Panel 测试并保存", "已取消，没有保存 1Panel 密钥", s.putGatePanel))
	admin.POST("/gates/:id/panel/discover", s.asJob("自动接入本机证书授权", "已取消本机证书授权检测", s.discoverGatePanel))
	admin.DELETE("/gates/:id/panel", s.deleteGatePanel)
	admin.POST("/certs/:id/renew", s.asJob("立即续签证书", "已取消续签，证书保持原样", s.renewCertNow))
}

func (s *Server) getNodeCertSettings(c *gin.Context) {
	v := s.nodeCertSettings(c.Request.Context())
	c.JSON(200, gin.H{"edge_domain": v.EdgeDomain, "email": v.Email, "staging": v.Staging, "center_origin": s.centerOrigin(c.Request.Context())})
}

func (s *Server) discoverGatePanel(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	supported, err := s.gateSupportsTask(c.Request.Context(), g, contracts.ActionPanelDiscover)
	if err != nil {
		failInternal(c, 503, "capabilities_unavailable", err)
		return
	}
	if !supported {
		failDetail(c, 409, "agent_upgrade_required", "请先升级 Gate 并等待心跳", nil)
		return
	}
	res, err := s.gateProbe(c.Request.Context(), g, contracts.ActionPanelDiscover, nil, 30*time.Second)
	if err != nil {
		failDetail(c, 422, "panel_failed", err.Error(), nil)
		return
	}
	if err = g.Update().SetPanel(res).Exec(c.Request.Context()); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "gate.panel.discover", "gate:"+itoa(g.ID), "ok")
	s.notifyConsole("gate", itoa(g.ID))
	c.JSON(200, res)
}

func (s *Server) putNodeCertSettings(c *gin.Context) {
	var req struct {
		EdgeDomain string `json:"edge_domain"`
		Email      string `json:"email"`
		Staging    bool   `json:"staging"`
	}
	if !bind(c, &req) {
		return
	}
	req.EdgeDomain = strings.ToLower(strings.TrimSpace(req.EdgeDomain))
	if req.EdgeDomain != "" && (!validHost(req.EdgeDomain) || net.ParseIP(req.EdgeDomain) != nil || !strings.Contains(req.EdgeDomain, ".") || strings.Contains(req.EdgeDomain, ":")) {
		failDetail(c, 400, "invalid_edge_domain", "请填写一个域名，例如 edge.example.com", nil)
		return
	}
	if req.Email = strings.TrimSpace(req.Email); req.Email != "" && !validEmail(req.Email) {
		failure(c, 400, "invalid_email")
		return
	}
	ctx := c.Request.Context()
	v := s.nodeCertSettings(ctx)
	if v.Staging != req.Staging {
		v.AccountKey = "" // 换 ACME 服务时换账户
	}
	v.EdgeDomain, v.Email, v.Staging = req.EdgeDomain, req.Email, req.Staging
	if err := s.saveNodeCertSettings(ctx, v); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "certs.settings", req.EdgeDomain, "ok")
	c.JSON(200, gin.H{"edge_domain": v.EdgeDomain, "email": v.Email, "staging": v.Staging})
}

// putGatePanel 把 1Panel API 密钥交给 Gate：中心只在内存里放 2 分钟，由 Gate 凭一次性编号取走；
// Gate 测试连接通过才保存。
func (s *Server) putGatePanel(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	var req struct {
		Port   int    `json:"port"`
		HTTPS  bool   `json:"https"`
		APIKey string `json:"api_key"`
	}
	if !bind(c, &req) {
		return
	}
	if req.Port <= 0 || req.Port > 65535 {
		failure(c, 400, "invalid_port")
		return
	}
	if l := len(strings.TrimSpace(req.APIKey)); l < 8 || l > 256 {
		failure(c, 400, "invalid_api_key")
		return
	}
	// Gate 收到后就会保存密钥：发出之后不再接受取消
	if !jobCommit(c) {
		return
	}
	jobTitle(c.Request.Context(), "1Panel 测试并保存（"+g.Name+"）")
	jobStep(c.Request.Context(), "正在让 VPS 连接本机 1Panel 并保存密钥（"+g.Name+"）", 60*time.Second)
	nonce := putPanelSecret(g.ID, strings.TrimSpace(req.APIKey))
	res, err := s.gateProbe(c.Request.Context(), g, contracts.ActionPanelConfigure, map[string]any{"nonce": nonce, "port": req.Port, "https": req.HTTPS}, 60*time.Second)
	takePanelSecret(g.ID, nonce)
	if err != nil {
		failDetail(c, 422, "panel_failed", err.Error(), nil)
		return
	}
	s.audit(c, "gate.panel.set", "gate:"+itoa(g.ID), "ok")
	c.JSON(200, gin.H{"version": res["version"]})
}

func (s *Server) deleteGatePanel(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	if _, err := s.gateProbe(c.Request.Context(), g, contracts.ActionPanelRemove, nil, 30*time.Second); err != nil {
		failDetail(c, 422, "panel_failed", err.Error(), nil)
		return
	}
	s.audit(c, "gate.panel.remove", "gate:"+itoa(g.ID), "ok")
	c.Status(204)
}

// absorbPanelReport 记下心跳里的 1Panel 状态；1Panel 续签了证书时更新中心记录的证书与到期。
func (s *Server) absorbPanelReport(ctx context.Context, g *ent.Gate, hb contracts.Heartbeat) {
	if hb.Panel != nil {
		v := map[string]any{"http01_webroot": hb.Panel.HTTP01Webroot, "kind": hb.Panel.Kind, "detected": hb.Panel.Detected, "configured": hb.Panel.Configured, "version": hb.Panel.Version, "error": hb.Panel.Error, "at": time.Now().UTC()}
		if jsonText(withoutObservationTime(g.Panel)) != jsonText(withoutObservationTime(v)) {
			_ = g.Update().SetPanel(v).Exec(ctx)
		}
	}
	for id, pc := range hb.PanelCerts {
		if pc.NotAfter.IsZero() || !time.Now().Before(pc.NotAfter) || !strings.Contains(pc.CertPEM, "BEGIN CERTIFICATE") {
			continue
		}
		ct, err := s.Store.Ent.Certificate.Query().Where(certificate.IDEQ(atoiOr(id)), certificate.GateIDEQ(g.ID), certificate.SourceEQ(certificate.SourcePanel)).Only(ctx)
		if err != nil || ct.Sha256 == pc.SHA256 {
			continue
		}
		upd := ct.Update().SetSha256(pc.SHA256).SetStatus(certificate.StatusReady).SetLastError("").SetRenewedAt(time.Now())
		if !pc.NotAfter.IsZero() {
			upd.SetNotAfter(pc.NotAfter)
		}
		if strings.Contains(pc.CertPEM, "BEGIN CERTIFICATE") {
			upd.SetCertPem(pc.CertPEM)
		}
		_ = upd.Exec(ctx)
	}
}

func atoiOr(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// —— 为一台 VPS 准备证书 ——

// certUsable：证书能否写进订阅。自签有效期 10 年；其他证书没有到期时间（申请中）或已过期都不可用。
func certUsable(c *ent.Certificate, now time.Time) (bool, string) {
	switch {
	case c.Status == certificate.StatusPending:
		return false, "证书正在申请"
	case c.NotAfter == nil:
		return false, "证书状态未知"
	case now.After(*c.NotAfter):
		return false, "证书已过期"
	}
	return true, ""
}

// certHealth 是页面显示的证书状态：ready / renewing / pending / failed / expired / unknown。
func certHealth(c *ent.Certificate, now time.Time) string {
	switch {
	case c.Status == certificate.StatusPending:
		return "pending"
	case c.NotAfter == nil:
		return "unknown"
	case now.After(*c.NotAfter):
		return "expired"
	case c.Status == certificate.StatusFailed:
		return "failed"
	case renewDue(c, now):
		return "renewing"
	}
	return "ready"
}

// renewDue：剩余不足三分之一有效期时开始续签（IP 证书约 6 天，即剩 2 天时）。
func renewDue(c *ent.Certificate, now time.Time) bool {
	if c.NotAfter == nil {
		return false
	}
	start := c.CreatedAt
	if c.RenewedAt != nil {
		start = *c.RenewedAt
	}
	if x := certNotBefore(c.CertPem); !x.IsZero() {
		start = x
	}
	life := c.NotAfter.Sub(start)
	return life > 0 && c.NotAfter.Sub(now) < life/3
}

func certNotBefore(certPEM string) time.Time {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return time.Time{}
	}
	x, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}
	}
	return x.NotBefore
}

func certExpiry(certPEM string) *time.Time {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return nil
	}
	x, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return &x.NotAfter
}

// errCertUnavailable 带上每种方式不可用的原因。
type errCertUnavailable []string

func (e errCertUnavailable) Error() string {
	return "这台 VPS 暂时拿不到证书：" + strings.Join(e, "；") + "。可以在 VPS 详情里填写 1Panel API 密钥，或在「系统设置 → 节点证书」填写节点证书域名，或在建节点时手动上传证书。"
}

// gateCert 返回这台 VPS 上来源为 src 的可用证书（同一台 VPS 的节点共用）。
func (s *Server) gateCert(ctx context.Context, gid int, src certificate.Source) *ent.Certificate {
	list, err := s.Store.Ent.Certificate.Query().Where(certificate.GateIDEQ(gid), certificate.SourceEQ(src)).Order(ent.Desc(certificate.FieldID)).All(ctx)
	if err != nil {
		return nil
	}
	for _, c := range list {
		if ok, _ := certUsable(c, time.Now()); ok {
			return c
		}
	}
	return nil
}

// selfSignedFor 返回这台 VPS 共用的自签证书，没有时生成一张（10 年，指纹长期不变）。
func (s *Server) selfSignedFor(ctx context.Context, g *ent.Gate) (*ent.Certificate, error) {
	if c := s.gateCert(ctx, g.ID, certificate.SourceSelfSigned); c != nil {
		return c, nil
	}
	// 旧版按节点生成的自签：同一台 VPS 上已有的继续沿用（归到这台 VPS），客户端不必重新导入。
	if nodes, err := s.Store.Ent.Node.Query().Where(node.GateIDEQ(g.ID), node.CertIDNotNil()).All(ctx); err == nil {
		for _, n := range nodes {
			c, err := s.Store.Ent.Certificate.Query().Where(certificate.IDEQ(*n.CertID), certificate.SourceEQ(certificate.SourceSelfSigned), certificate.GateIDIsNil()).Only(ctx)
			if err == nil {
				err = s.withCertificateGate(ctx, &g.ID, func(ctx context.Context) error {
					return s.updateIssuedCertificate(ctx, c, func(u *ent.CertificateUpdate) { u.SetGateID(g.ID) })
				})
				if err != nil {
					return nil, err
				}
				return s.Store.Ent.Certificate.Get(ctx, c.ID)
			}
		}
	}
	domain := g.PublicHost
	if domain == "" {
		domain = "gate-" + itoa(g.ID) + ".invalid"
	}
	certPEM, keyPEM, err := selfSigned(domain)
	if err != nil {
		return nil, err
	}
	return s.storeCert(ctx, fmt.Sprintf("%s 自签", g.Name), domain, certificate.SourceSelfSigned, &g.ID, certPEM, keyPEM)
}

// storeCert 保存一张证书（私钥加密）。
func (s *Server) storeCert(ctx context.Context, name, domain string, src certificate.Source, gid *int, certPEM, keyPEM string) (*ent.Certificate, error) {
	x, err := parseCertPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	sealed, err := s.Crypto.Encrypt(keyPEM)
	if err != nil {
		return nil, err
	}
	var saved *ent.Certificate
	err = s.withCertificateGate(ctx, gid, func(ctx context.Context) error {
		var err error
		saved, err = s.Store.Ent.Certificate.Create().SetName(name).SetDomain(domain).SetSource(src).SetNillableGateID(gid).
			SetCertPem(certPEM).SetKeyPem(sealed).SetSha256(contracts.CertSum(certPEM, keyPEM)).SetNotAfter(x.NotAfter).
			SetStatus(certificate.StatusReady).Save(ctx)
		return err
	})
	return saved, err
}

var errCertificateChanged = errors.New("证书或所属 VPS 已变化，本次签发结果未写入，请重新检查")

// Do not hold the device lock during CA or panel calls. Only the final write
// shares the deletion lock; the row revision also fences concurrent renewals.
func (s *Server) withCertificateGate(ctx context.Context, gid *int, write func(context.Context) error) error {
	if gid == nil {
		return write(ctx)
	}
	return s.Store.Lock.Do(ctx, "gate-network:"+itoa(*gid), func(ctx context.Context) error {
		ok, err := s.Store.Ent.Gate.Query().Where(gate.IDEQ(*gid), gate.StatusEQ(gate.StatusActive)).Exist(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return errCertificateChanged
		}
		return write(ctx)
	})
}

func (s *Server) updateIssuedCertificate(ctx context.Context, old *ent.Certificate, change func(*ent.CertificateUpdate)) error {
	finish := operationStage(ctx, "certificate.result.persist", "certificate_id", old.ID)
	err := s.withCertificateGate(ctx, old.GateID, func(ctx context.Context) error {
		revision, err := s.certificateRevision(ctx, old)
		if err != nil {
			return err
		}
		u := s.Store.Ent.Certificate.Update().Where(certificate.IDEQ(old.ID), revision, certificate.SourceEQ(old.Source), certificate.DomainEQ(old.Domain),
			certificate.NameEQ(old.Name), certificate.StatusEQ(old.Status), certificate.CertPemEQ(old.CertPem), certificate.KeyPemEQ(old.KeyPem), certificate.Sha256EQ(old.Sha256), certificate.LastErrorEQ(old.LastError))
		if old.GateID == nil {
			u.Where(certificate.GateIDIsNil())
		} else {
			u.Where(certificate.GateIDEQ(*old.GateID))
		}
		change(u)
		stamp := time.Now()
		if !stamp.After(old.UpdatedAt.Add(time.Microsecond)) {
			stamp = old.UpdatedAt.Add(time.Microsecond)
		}
		u.SetUpdatedAt(stamp)
		n, err := u.Save(ctx)
		if err == nil && n != 1 {
			return errCertificateChanged
		}
		return err
	})
	finish(err)
	return err
}

func (s *Server) certificateRevision(ctx context.Context, old *ent.Certificate) (predicate.Certificate, error) {
	if s.Store.Driver != store.DriverSQLite {
		return certificate.UpdatedAtEQ(old.UpdatedAt), nil
	}
	// SQLite stores a time's original zone spelling. A read preserves the instant
	// but may lose that spelling, so compare the instant then CAS the exact stored
	// text. The pair is read in one statement; later mutations still fail the CAS.
	stored, found, err := s.Store.SQLiteCertificateStoredTimes(ctx, old.ID)
	sameTime := func(a store.StoredTime, b *time.Time) bool {
		return !a.Valid && b == nil || a.Valid && b != nil && a.Time.Equal(*b)
	}
	if err == nil && (!found || !stored.UpdatedAt.Time.Equal(old.UpdatedAt) || !sameTime(stored.NotAfter, old.NotAfter) || !sameTime(stored.RenewedAt, old.RenewedAt)) {
		return nil, errCertificateChanged
	}
	if err != nil {
		return nil, err
	}
	return func(sel *entsql.Selector) {
		sel.Where(entsql.EQ(sel.C(certificate.FieldUpdatedAt), stored.UpdatedAt.Text))
		for _, field := range []struct {
			name  string
			value store.StoredTime
		}{{certificate.FieldNotAfter, stored.NotAfter}, {certificate.FieldRenewedAt, stored.RenewedAt}} {
			if field.value.Valid {
				sel.Where(entsql.EQ(sel.C(field.name), field.value.Text))
			} else {
				sel.Where(entsql.IsNull(sel.C(field.name)))
			}
		}
	}, nil
}

// port80Free：Gate 上报过端口且 80 没有被其他程序占用。
func (s *Server) port80Free(ctx context.Context, g *ent.Gate) bool {
	if g.LastSeenAt == nil || g.ListeningPorts == nil {
		return false
	}
	own, err := s.gateOwnPorts(ctx, g)
	return err == nil && !foreignPorts(g, own)[80]
}

func panelReady(g *ent.Gate) (bool, string) {
	if g.Panel != nil && g.Panel["kind"] == "baota" {
		return false, fmt.Sprint(g.Panel["error"])
	}
	switch {
	case g.Panel == nil:
		return false, "没有检测到 1Panel"
	case g.Panel["configured"] != true:
		if g.Panel["detected"] == true {
			return false, "检测到 1Panel，但还没有填写 API 密钥"
		}
		return false, "没有检测到 1Panel"
	case g.Panel["error"] != nil && g.Panel["error"] != "":
		return false, fmt.Sprint("1Panel 连接失败：", g.Panel["error"])
	}
	return true, ""
}

// ipCertFor 为 VPS 公网 IP 准备证书：1Panel → 中心 ACME（Gate 应答 80 端口）。
func (s *Server) ipCertFor(ctx context.Context, g *ent.Gate) (*ent.Certificate, []string) {
	for _, src := range []certificate.Source{certificate.SourcePanel, certificate.SourceAcme} {
		if c := s.gateCert(ctx, g.ID, src); c != nil {
			return c, nil
		}
	}
	var why []string
	ip := net.ParseIP(g.PublicHost)
	if ip == nil || cloudflareIP(ip) {
		return nil, []string{"VPS 还没有公网 IP"}
	}
	if ok, reason := panelReady(g); ok {
		c, err := s.panelCert(ctx, g, ip.String())
		if err == nil {
			return c, nil
		}
		why = append(why, "1Panel 申请失败："+err.Error())
	} else {
		why = append(why, reason)
	}
	if !s.port80Free(ctx, g) && !(g.Panel["kind"] == "baota" && g.Panel["http01_webroot"] == true) {
		why = append(why, "80 端口被其他程序占用（或 VPS 还没有上报端口），无法直接验证 IP")
		return nil, why
	}
	certPEM, keyPEM, err := s.issueIPCert(ctx, g, ip.String())
	if err != nil {
		return nil, append(why, "IP 证书申请失败："+err.Error())
	}
	c, err := s.storeCert(ctx, g.Name+" IP 证书", ip.String(), certificate.SourceAcme, &g.ID, certPEM, keyPEM)
	if err != nil {
		return nil, append(why, "保存证书失败")
	}
	return c, nil
}

// certBlocker 是这台 VPS 拿不到可信证书的原因（与 ipCertFor、edgeCert 同一套条件，但不申请）；能拿到时为空。
func (s *Server) certBlocker(ctx context.Context, g *ent.Gate) string {
	for _, src := range []certificate.Source{certificate.SourcePanel, certificate.SourceAcme} {
		if s.gateCert(ctx, g.ID, src) != nil {
			return ""
		}
	}
	if s.nodeCertSettings(ctx).EdgeDomain != "" {
		return ""
	}
	if c, _ := s.cfCertForGate(ctx, g.ID); c != nil {
		return ""
	}
	if ip := net.ParseIP(g.PublicHost); ip == nil || cloudflareIP(ip) {
		return "公网地址不是 IP，也没有设置节点证书域名"
	}
	ok, reason := panelReady(g)
	if ok || s.port80Free(ctx, g) || g.Panel["kind"] == "baota" && g.Panel["http01_webroot"] == true {
		return ""
	}
	return reason + "；80 端口被其他程序占用（或 VPS 还没有上报端口），也没有设置节点证书域名"
}

// panelCert 让 Gate 经本机 1Panel 申请 IP 证书；私钥留在 Gate，中心只记证书与指纹。
func (s *Server) panelCert(ctx context.Context, g *ent.Gate, ip string) (*ent.Certificate, error) {
	var c *ent.Certificate
	err := s.withCertificateGate(ctx, &g.ID, func(ctx context.Context) error {
		var err error
		c, err = s.Store.Ent.Certificate.Create().SetName(g.Name + " 1Panel 证书").SetDomain(ip).SetSource(certificate.SourcePanel).SetGateID(g.ID).
			SetCertPem("").SetKeyPem("").SetStatus(certificate.StatusPending).Save(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	c, err = s.Store.Ent.Certificate.Get(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	jobStep(ctx, "正在经 1Panel 申请 IP 证书（"+ip+"）", 170*time.Second)
	res, err := s.gateProbe(ctx, g, contracts.ActionPanelCert, map[string]any{"cert_id": c.ID, "ip": ip}, 170*time.Second)
	certPEM, _ := res["cert_pem"].(string)
	sum, _ := res["sha256"].(string)
	if err == nil && !strings.Contains(certPEM, "BEGIN CERTIFICATE") {
		err = errors.New("1Panel 没有返回证书")
	}
	if err != nil {
		// A detached certificate can still be used by another device.
		if revision, revisionErr := s.certificateRevision(ctx, c); revisionErr == nil {
			_, _ = s.Store.Ent.Certificate.Delete().Where(certificate.IDEQ(c.ID), revision, certificate.GateIDEQ(g.ID)).Exec(ctx)
		}
		return nil, err
	}
	err = s.updateIssuedCertificate(ctx, c, func(u *ent.CertificateUpdate) {
		u.SetCertPem(certPEM).SetSha256(sum).SetNillableNotAfter(certExpiry(certPEM)).SetStatus(certificate.StatusReady).SetRenewedAt(time.Now())
	})
	if err != nil {
		return nil, err
	}
	return s.Store.Ent.Certificate.Get(ctx, c.ID)
}

// issueIPCert 由中心运行 ACME（shortlived profile），Gate 临时在 80 端口应答验证。
func (s *Server) issueIPCert(ctx context.Context, g *ent.Gate, ip string) (string, string, error) {
	if addr := net.ParseIP(ip); addr == nil || cloudflareIP(addr) {
		return "", "", errors.New("IP 证书需要 VPS 源站 IP，不能使用 Cloudflare 代理地址")
	}
	client, err := s.acmeClient(ctx)
	if err != nil {
		return "", "", err
	}
	jobStep(ctx, "正在向证书机构签发 IP 证书（"+ip+"）", 150*time.Second)
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	return client.Issue(ctx, ip, acme.ProfileShortLived, func(ctx context.Context, ch acme.Challenge) error {
		_, err := s.gateProbe(ctx, g, contracts.ActionACMEHTTP01, map[string]any{"token": ch.Token, "key_auth": ch.KeyAuth, "seconds": 150, "host": ip}, 30*time.Second)
		return err
	})
}

// edgeCert 返回全项目共用的节点证书域名证书；没有时由中心经本机反代完成 HTTP 验证签发。
func (s *Server) edgeCert(ctx context.Context) (*ent.Certificate, error) {
	v := s.nodeCertSettings(ctx)
	if v.EdgeDomain == "" {
		return nil, errors.New("没有设置节点证书域名")
	}
	list, _ := s.Store.Ent.Certificate.Query().Where(certificate.SourceEQ(certificate.SourceEdge), certificate.DomainEQ(v.EdgeDomain)).Order(ent.Desc(certificate.FieldID)).All(ctx)
	for _, c := range list {
		if ok, _ := certUsable(c, time.Now()); ok {
			return c, nil
		}
	}
	certPEM, keyPEM, err := s.issueEdgeCert(ctx, v.EdgeDomain)
	if err != nil {
		return nil, err
	}
	return s.storeCert(ctx, "节点证书域名 "+v.EdgeDomain, v.EdgeDomain, certificate.SourceEdge, nil, certPEM, keyPEM)
}

func (s *Server) issueEdgeCert(ctx context.Context, domain string) (string, string, error) {
	client, err := s.acmeClient(ctx)
	if err != nil {
		return "", "", err
	}
	jobStep(ctx, "正在向证书机构签发证书（"+domain+"）", 150*time.Second)
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	return client.Issue(ctx, domain, "", func(ctx context.Context, ch acme.Challenge) error {
		return s.Store.KV.Set(ctx, "acme-http01:"+ch.Token, domain+"\n"+ch.KeyAuth, 10*time.Minute)
	})
}

// serveACMEChallenge 回应节点证书域名的 HTTP-01 验证（反代把该域名的 80 端口转到中心）。
// 只在这个路径、只对节点证书域名回应；验证必须经明文 HTTP，所以排在 HTTPS 拦截之前。
func (s *Server) serveACMEChallenge(c *gin.Context) {
	token := strings.TrimPrefix(c.Request.URL.Path, acmeChallengePath)
	if s.Store == nil || len(token) < 16 || len(token) > 128 || strings.ContainsAny(token, "/.") {
		c.AbortWithStatus(404)
		return
	}
	raw, ok, err := s.Store.KV.Get(c.Request.Context(), "acme-http01:"+token)
	domain, keyAuth, _ := strings.Cut(raw, "\n")
	if err != nil || !ok || !strings.EqualFold(requestHost(c.Request), domain) {
		c.AbortWithStatus(404)
		return
	}
	c.Data(http.StatusOK, "text/plain", []byte(keyAuth))
	c.Abort()
}

const acmeChallengePath = "/.well-known/acme-challenge/"

// trustedCert 返回这台 VPS 已经有或现在就能签到的可信证书。签不到时返回原因，不生成自签证书。
func (s *Server) trustedCert(ctx context.Context, g *ent.Gate) (*ent.Certificate, string) {
	// 与 Trojan 等必须可信证书的协议同一顺序：已有证书 → 1Panel → 80 端口签 IP 证书 → 共用的节点证书域名。
	c, why := s.ipCertFor(ctx, g)
	if c != nil {
		return c, ""
	}
	if s.nodeCertSettings(ctx).EdgeDomain != "" {
		e, err := s.edgeCert(ctx)
		if err == nil {
			return e, ""
		}
		why = append(why, err.Error())
	}
	if len(why) == 0 {
		return nil, "没有可用的可信证书"
	}
	return nil, strings.Join(why, "；")
}

// certForNode 为新节点准备证书（建节点时没有手动选择证书）。返回证书与写进节点的 SNI。
func (s *Server) certForNode(ctx context.Context, g *ent.Gate, mode string) (*ent.Certificate, string, error) {
	if mode == "required" || mode == "self_signed_ok" {
		if c, host := s.cfCertForGate(ctx, g.ID); c != nil {
			return c, host, nil
		}
	}
	switch mode {
	case "self_signed_ok":
		if c, why := s.trustedCert(ctx, g); c != nil {
			return c, c.Domain, nil
		} else {
			c, err := s.selfSignedFor(ctx, g)
			if err != nil {
				return nil, "", err
			}
			if why == "" {
				why = "没有可用的可信证书"
			}
			msg := "未取得可信证书，已改用自签证书：" + why
			if c.LastError != msg {
				_ = c.Update().SetLastError(msg).Exec(ctx)
				c.LastError = msg
			}
			return c, c.Domain, nil
		}
	case "required":
		c, why := s.ipCertFor(ctx, g)
		if c != nil {
			return c, c.Domain, nil
		}
		e, err := s.edgeCert(ctx)
		if err == nil {
			return e, e.Domain, nil
		}
		return nil, "", append(errCertUnavailable(why), err.Error())
	}
	return nil, "", nil
}

// —— 续签 ——

// RenewCerts 每 10 分钟检查一次：中心签发的 IP 证书与节点证书域名证书剩余不足三分之一时续签；
// 失败按退避重试（10 分钟起，最长 6 小时）并提醒。1Panel 证书由 1Panel 自己续签，Gate 心跳上报新证书。
func (s *Server) RenewCerts(ctx context.Context, now time.Time) error {
	if ok, err := s.Store.KV.SetNX(ctx, "cert-renew-scan", "1", 10*time.Minute); err != nil || !ok {
		return err
	}
	list, err := s.Store.Ent.Certificate.Query().Where(certificate.SourceIn(certificate.SourceAcme, certificate.SourceEdge, certificate.SourceCfDNS)).All(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.Source == certificate.SourceAcme && c.GateID == nil {
			continue
		}
		if !renewDue(c, now) && (c.NotAfter == nil || now.Before(*c.NotAfter)) {
			continue
		}
		if _, waiting, _ := s.Store.KV.Get(ctx, fmt.Sprintf("cert-renew-wait:%d", c.ID)); waiting {
			continue
		}
		if ok, _ := s.Store.KV.SetNX(ctx, fmt.Sprintf("cert-renew-run:%d", c.ID), "1", 5*time.Minute); !ok {
			continue
		}
		st, ready := s.storeSnapshot()
		if !ready {
			_ = s.Store.KV.Del(context.WithoutCancel(ctx), fmt.Sprintf("cert-renew-run:%d", c.ID))
			return nil
		}
		certRow := c
		started := s.startBG(func(bg context.Context) {
			runCtx, cancel := context.WithTimeout(bg, 4*time.Minute)
			defer cancel()
			cur, ok := s.storeSnapshot()
			if ok && cur == st {
				_ = s.renewCert(runCtx, certRow)
			}
		})
		if !started {
			_ = st.KV.Del(context.WithoutCancel(ctx), fmt.Sprintf("cert-renew-run:%d", c.ID))
		}
	}
	return nil
}

type manualCertRenewKey struct{}

// renewCert 续签一张证书并下发给用到它的 Gate。
func (s *Server) renewCert(ctx context.Context, c *ent.Certificate) error {
	var certPEM, keyPEM string
	var err error
	switch c.Source {
	case certificate.SourceAcme:
		var g *ent.Gate
		if c.GateID == nil {
			return errors.New("certificate has no gate")
		}
		if g, err = s.Store.Ent.Gate.Get(ctx, *c.GateID); err == nil {
			certPEM, keyPEM, err = s.issueIPCert(ctx, g, c.Domain)
		}
	case certificate.SourceEdge:
		certPEM, keyPEM, err = s.issueEdgeCert(ctx, c.Domain)
	case certificate.SourceCfDNS:
		if strings.Contains(c.Domain, "*") {
			err = errors.New("Cloudflare 泛域名证书已停止续签，请迁移为按 VPS 精确主机名证书")
		} else {
			err = s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
				a, err := s.readCFAccount(ctx)
				if err != nil {
					return err
				}
				certPEM, keyPEM, err = s.issueCFDNSCert(ctx, a, c.Domain)
				return err
			})
		}
	default:
		return nil
	}
	if err == nil {
		// 证书已经签下来：保存与下发不再跟着取消，免得白签一张
		jobCommitCtx(ctx)
		ctx = context.WithoutCancel(ctx)
		var x *x509.Certificate
		var sealed string
		if x, err = parseCertPair(certPEM, keyPEM); err == nil {
			if sealed, err = s.Crypto.Encrypt(keyPEM); err == nil {
				err = s.updateIssuedCertificate(ctx, c, func(u *ent.CertificateUpdate) {
					u.SetCertPem(certPEM).SetKeyPem(sealed).SetSha256(contracts.CertSum(certPEM, keyPEM)).SetNotAfter(x.NotAfter).
						SetStatus(certificate.StatusReady).SetLastError("").SetRenewedAt(time.Now())
				})
			}
		}
	}
	// 管理员取消了这次续签：证书保持原样，不记失败、不推迟下次自动续签
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	if err != nil {
		if errors.Is(err, errCertificateChanged) {
			return err
		}
		// 失败原因用不跟着取消的上下文写：调用方的时限到了也要记下来
		ctx := context.WithoutCancel(ctx)
		if writeErr := s.updateIssuedCertificate(ctx, c, func(u *ent.CertificateUpdate) {
			u.SetStatus(certificate.StatusFailed).SetLastError(trimErr(err))
		}); writeErr != nil {
			return errors.Join(err, writeErr)
		}
		backoff := s.renewBackoff(ctx, c.ID)
		_ = s.Store.KV.Set(ctx, fmt.Sprintf("cert-renew-wait:%d", c.ID), "1", backoff)
		s.notifyOnce(ctx, fmt.Sprintf("cert-renew:%d:%s", c.ID, time.Now().Format("2006-01-02")), fmt.Sprintf("证书「%s」续签失败：%s。将在 %s 后重试。", c.Name, trimErr(err), backoff))
		if ctx.Value(manualCertRenewKey{}) == nil {
			s.auditSystemCertRenew(ctx, c, err)
		}
		return err
	}
	_ = s.Store.KV.Del(ctx, fmt.Sprintf("cert-renew-fail:%d", c.ID))
	jobStep(ctx, "正在把新证书文件发给用到它的 VPS", 0)
	pushErr := s.pushCertFiles(ctx, c.ID)
	if ctx.Value(manualCertRenewKey{}) == nil {
		s.auditSystemCertRenew(ctx, c, pushErr)
	}
	return pushErr
}

func (s *Server) auditSystemCertRenew(ctx context.Context, c *ent.Certificate, err error) {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result := "ok"
	detail := map[string]any{"actor_type": "system", "domain": c.Domain, "source": string(c.Source)}
	if err != nil {
		result = "failed"
		detail["error"] = trimErr(err)
	}
	_, _ = s.Store.Ent.Audit.Create().SetActor(0).SetAction("cert.renew").SetTarget("cert:" + itoa(c.ID)).SetResult(result).SetDetail(detail).Save(auditCtx)
}

// renewBackoff 是连续失败后的等待时间：10 分钟起每次翻倍，最长 6 小时。
func (s *Server) renewBackoff(ctx context.Context, id int) time.Duration {
	return s.kvBackoff(ctx, fmt.Sprintf("cert-renew-fail:%d", id))
}

func (s *Server) kvBackoff(ctx context.Context, failKey string) time.Duration {
	n, _ := s.Store.KV.Incr(ctx, failKey, 7*24*time.Hour)
	d := 10 * time.Minute
	for i := int64(1); i < n && d < 6*time.Hour; i++ {
		d *= 2
	}
	if d > 6*time.Hour {
		d = 6 * time.Hour
	}
	return d
}

func trimErr(err error) string {
	m := err.Error()
	if len(m) > 300 {
		m = m[:300] + "…"
	}
	return m
}

func certPushKey(gid int) string { return "cert-push:" + itoa(gid) }

// pushCertFiles 让 Gate 换上新证书文件。不推进配置版本：内核配置仍指向同一路径，重启或 SIGHUP 都会断开已有连接。
// PushCertFiles 把已保存的证书文件同步到用到它的 Gate，不推进配置版本。
func (s *Server) PushCertFiles(ctx context.Context, id int) error {
	return s.pushCertFiles(ctx, id)
}

func (s *Server) pushCertFiles(ctx context.Context, id int) error {
	nodes, err := s.Store.Ent.Node.Query().Where(node.CertIDEQ(id)).All(ctx)
	if err != nil {
		return err
	}
	seen := map[int]bool{}
	for _, n := range nodes {
		if seen[n.GateID] {
			continue
		}
		seen[n.GateID] = true
		if err = s.Store.KV.Set(ctx, certPushKey(n.GateID), "1", 0); err != nil {
			return err
		}
		s.waiters.notify(n.GateID)
		_ = s.Store.Notifications.Publish(ctx, "gate:"+itoa(n.GateID))
	}
	return nil
}

func (s *Server) renewCertNow(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	ct, err := s.Store.Ent.Certificate.Get(ctx, id)
	if err != nil {
		failure(c, 404, "cert_not_found")
		return
	}
	if ct.Source != certificate.SourceAcme && ct.Source != certificate.SourceEdge && ct.Source != certificate.SourceCfDNS {
		failDetail(c, 409, "cert_not_renewable", "只有中心签发的证书可以在这里续签；1Panel 证书由 1Panel 续签", nil)
		return
	}
	if ct.Source == certificate.SourceCfDNS && strings.Contains(ct.Domain, "*") {
		failDetail(c, 409, "cert_not_renewable", "Cloudflare 泛域名证书已停止续签，请迁移为按 VPS 精确主机名证书", nil)
		return
	}
	if dryRun(c, dryResult{Preview: []string{"立即续签证书 " + ct.Domain + "，用它的节点随后换上新证书"}}) {
		return
	}
	jobTitle(ctx, "续签证书 "+ct.Domain)
	_ = s.Store.KV.Del(ctx, fmt.Sprintf("cert-renew-wait:%d", id))
	if err = s.renewCert(context.WithValue(ctx, manualCertRenewKey{}, true), ct); err != nil {
		failDetail(c, 422, "renew_failed", trimErr(err), nil)
		return
	}
	s.audit(c, "cert.renew", "cert:"+itoa(id), "ok")
	ct, _ = s.Store.Ent.Certificate.Get(ctx, id)
	c.JSON(200, certView(ct))
}

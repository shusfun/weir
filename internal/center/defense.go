package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

// 安全防御：规则（限流、失败登录计数）照常运行并产生安全事件 → Laya 判断「正常 / 可疑 / 未知」→
// 可疑事件交给托管的 dsh 后台分析，dsh 只能提交防御草稿 → 控制台弹出 Weir 的确认窗，管理员确认后才封禁。
// 发给 Laya 与 dsh 的事件不含来源地址、账号、令牌；模型故障只让分析缺席，规则防线不受影响。

const (
	eventKind           = "security-event"
	maxBlockMinutes     = 7 * 24 * 60
	blockPrefix         = "block:"
	defenseAnalyzingKey = "defense-analyzing"
	// 安全分析经 runDSHProfileDispatch 执行，占用标记与其共用执行上限与余量。
	defenseAnalyzeTimeout      = dshAnalysisTimeout
	defenseAnalyzeClaimTTL     = dshAnalysisClaimTTL
	defenseAnalyzeCleanupLimit = 5 * time.Second
)

var errDefenseAnalysisRunning = errors.New("已有分析在进行")

// SecurityEvent 保存在 resources（kind=security-event，key=审计 ID）。
type SecurityEvent struct {
	TraceID   string    `json:"trace_id,omitempty"`
	ID        int       `json:"id"`
	Kind      string    `json:"kind"`     // rate-limit / repeated-login-failure
	Scope     string    `json:"scope"`    // login / authentication …
	Severity  string    `json:"severity"` // warning
	SourceIP  string    `json:"source_ip"`
	Failures  int       `json:"failed_logins_10m"`
	Status    string    `json:"status"` // new / analyzing / drafted / blocked / dismissed / no_action
	CreatedAt time.Time `json:"created_at"`
	Laya      *Verdict  `json:"laya,omitempty"`
	LayaError string    `json:"laya_error,omitempty"`
	Analysis  string    `json:"analysis,omitempty"` // dsh 的结论或失败原因
}

// Verdict 是 Laya 的判断。
type Verdict struct {
	Model             string                   `json:"model"`
	ModelVersion      string                   `json:"model_version"`
	RuntimeVersion    string                   `json:"runtime_version"`
	Execution         string                   `json:"execution"`
	GateID            int                      `json:"gate_id,omitempty"`
	ProfileVersion    string                   `json:"profile_version"`
	Question          string                   `json:"question"`
	Threshold         float64                  `json:"threshold"`
	Outcome           string                   `json:"outcome"`
	Category          string                   `json:"category"` // normal / suspicious / unknown
	Confidence        float64                  `json:"confidence"`
	Code              string                   `json:"code,omitempty"`
	Attempts          int                      `json:"attempts"`
	Compatibility     *layaCompatibilityStatus `json:"compatibility,omitempty"`
	BackgroundAllowed *bool                    `json:"background_allowed,omitempty"`
}

// modelView 是给 dsh 看的事件：来源地址换成代号。
func (e *SecurityEvent) modelView() map[string]any {
	v := map[string]any{"event_id": e.ID, "kind": e.Kind, "scope": e.Scope, "severity": e.Severity, "source": "来源 A",
		"failed_logins_from_source_10m": e.Failures, "status": e.Status, "created_at": e.CreatedAt}
	if e.Laya != nil {
		v["laya"] = e.Laya
	} else {
		v["laya"] = "未知（Laya 未配置或不可用）"
	}
	return v
}

func (e *SecurityEvent) layaText() string {
	return fmt.Sprintf("Event: %s; scope: %s; failed logins from the same source within 10 minutes: %d", e.Kind, e.Scope, e.Failures)
}

func (s *Server) defenseRoutes(admin *gin.RouterGroup) {
	s.layaDiscoveryRoutes(admin)
	s.layaHostingRoutes(admin)
	s.protectionRoutes(admin)
	admin.GET("/defense/events", s.listEvents)
	admin.POST("/defense/events/:id/analyze", s.analyzeEventHandler)
	admin.POST("/defense/events/:id/dismiss", s.dismissEvent)
	admin.GET("/defense/blocks", s.listBlocks)
	admin.DELETE("/defense/blocks/:key", s.unblock)
	admin.GET("/defense/laya", s.getLaya)
	admin.PUT("/defense/laya", s.putLaya)
	admin.DELETE("/defense/laya", s.deleteLaya)
	admin.POST("/defense/laya/test", s.testLaya)
	admin.POST("/defense/laya/test-async", s.testLayaAsync)
}

func (s *Server) saveEvent(ctx context.Context, e *SecurityEvent) error {
	var data map[string]any
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return err
	}
	key := strconv.Itoa(e.ID)
	n, err := s.Store.Ent.Resource.Update().Where(resource.KindEQ(eventKind), resource.KeyEQ(key)).SetData(data).Save(ctx)
	if err == nil && n == 0 {
		_, err = s.Store.Ent.Resource.Create().SetKind(eventKind).SetKey(key).SetData(data).Save(ctx)
	}
	return err
}

func eventFrom(r *ent.Resource) (*SecurityEvent, error) {
	var e SecurityEvent
	b, err := json.Marshal(r.Data)
	if err != nil {
		return nil, err
	}
	return &e, json.Unmarshal(b, &e)
}

func (s *Server) loadEvent(ctx context.Context, id int) (*SecurityEvent, error) {
	r, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(eventKind), resource.KeyEQ(strconv.Itoa(id))).Only(ctx)
	if err != nil {
		return nil, err
	}
	return eventFrom(r)
}

func (s *Server) recentEvents(ctx context.Context, limit int) ([]*SecurityEvent, error) {
	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(eventKind)).Order(ent.Desc(resource.FieldID)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*SecurityEvent, 0, len(rows))
	for _, r := range rows {
		if e, err := eventFrom(r); err == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Server) markEvent(ctx context.Context, id int, status, analysis string) {
	if e, err := s.loadEvent(ctx, id); err == nil {
		e.Status = status
		if analysis != "" {
			e.Analysis = analysis
		}
		_ = s.saveEvent(ctx, e)
		s.tasks.note("observation-producer", s.recordSecurityObservation(ctx, e))
		s.notifyConsole("defense", itoa(id))
		s.notifyConsole("notices", "")
	}
}

// ObserveSecurity 把新的 security.* 审计整理成安全事件，交给 Laya 判断；可疑且开启自动分析时交给 dsh。
func (s *Server) ObserveSecurity(ctx context.Context, now time.Time) error {
	cursor := 0
	if row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ("defense-cursor")).Only(ctx); err == nil {
		if v, ok := row.Value["audit_id"].(float64); ok {
			cursor = int(v)
		}
	}
	// '.' (0x2E) .. '/' (0x2F) range matches prefix "security." strictly while enabling B-tree index scans.
	audits, err := s.Store.Ent.Audit.Query().Where(audit.IDGT(cursor), audit.ActionGTE("security."), audit.ActionLT("security/")).Order(ent.Asc(audit.FieldID)).Limit(50).All(ctx)
	if err != nil || len(audits) == 0 {
		return err
	}
	laya, layaOK := s.automaticAI(ctx)
	for _, a := range audits {
		eventCtx := ctx
		if id, ok := a.Detail["trace_id"].(string); ok && validTraceHex(id, 32) {
			eventCtx = withTrace(ctx, id)
		} else {
			eventCtx = withTrace(ctx, randomHex(16))
		}
		cursor = a.ID
		failures, _ := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auth.login"), audit.ResultEQ("denied"), audit.IPEQ(a.IP), audit.CreatedAtGTE(now.Add(-10*time.Minute))).Count(ctx)
		e := &SecurityEvent{ID: a.ID, Kind: strings.TrimPrefix(a.Action, "security."), Scope: a.Target, Severity: a.Result, SourceIP: a.IP, Failures: failures, Status: "new", CreatedAt: a.CreatedAt.UTC()}
		e.TraceID = taskTrace(eventCtx)
		if layaOK {
			v, err := s.classify(eventCtx, laya, e.layaText())
			e.Laya = v
			if err != nil {
				e.LayaError = "Laya 不可用，规则防线照常运行"
			}
		} else {
			e.Laya = &Verdict{Category: "unknown", Outcome: "unknown", Code: "not_configured"}
		}
		if err := s.saveEvent(ctx, e); err != nil {
			return err
		}
		s.notifyConsole("defense", itoa(e.ID))
		s.notifyConsole("notices", "")
		if err := s.recordSecurityObservation(eventCtx, e); err != nil {
			return err
		}
		if layaOK && e.Laya != nil && e.Laya.Outcome == "needed" && e.Laya.BackgroundAllowed != nil && *e.Laya.BackgroundAllowed {
			eventID, traceID := e.ID, e.TraceID
			s.startBG(func(bg context.Context) {
				bg = withTrace(bg, traceID)
				if _, enabled := s.automaticAI(bg); enabled {
					_ = s.analyzeEvent(context.WithValue(bg, automaticDraftKey{}, true), eventID)
				}
			})
		}
	}
	return s.Store.Ent.Setting.Create().SetKey("defense-cursor").SetValue(map[string]any{"audit_id": cursor}).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
}

func makeDefenseAnalyzeClaim(eventID int) string {
	return strconv.Itoa(eventID) + ":" + randomHex(16)
}

func parseDefenseAnalyzeEventID(raw string) string {
	id, token, ok := strings.Cut(raw, ":")
	if !ok || token == "" {
		return ""
	}
	if n, err := strconv.Atoi(id); err != nil || n <= 0 {
		return ""
	}
	return id
}

func (s *Server) claimDefenseAnalysis(ctx context.Context, id int) (string, bool, error) {
	claim := makeDefenseAnalyzeClaim(id)
	ok, err := s.Store.KV.SetNX(ctx, defenseAnalyzingKey, claim, defenseAnalyzeClaimTTL)
	if err != nil || !ok {
		return "", false, err
	}
	return claim, true, nil
}

func (s *Server) releaseDefenseAnalyzeClaim(ctx context.Context, claim string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defenseAnalyzeCleanupLimit)
	defer cancel()
	_, _ = s.Store.KV.DelIfValue(cleanupCtx, defenseAnalyzingKey, claim)
}

// analyzeEvent 用后台分析 profile 让 dsh 研判一个事件；同一时间只跑一个。
func (s *Server) analyzeEvent(ctx context.Context, id int) error {
	claim, ok, err := s.claimDefenseAnalysis(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return errDefenseAnalysisRunning
	}
	return s.analyzeEventLocked(ctx, id, claim)
}

func (s *Server) analyzeEventLocked(ctx context.Context, id int, claim string) error {
	defer s.releaseDefenseAnalyzeClaim(ctx, claim)
	if event, err := s.loadEvent(ctx, id); err == nil && validTraceHex(event.TraceID, 32) {
		ctx = withTrace(ctx, event.TraceID)
	}
	fail := func(msg string) error {
		if ctx.Err() == nil {
			s.markEvent(ctx, id, "new", "dsh 分析未完成："+msg)
		}
		return errors.New(msg)
	}
	// 分析由 dsh 管理进程以后台分析 profile 运行（只有 Weir 的工具）；中心只提交任务、等结果。
	if _, _, ok := s.dshEndpoint(); !ok {
		return fail("dsh 未运行")
	}
	s.markEvent(ctx, id, "analyzing", "")
	ctx = context.WithValue(ctx, securityRunKey{}, securityRunGrant{EventID: id})
	task := fmt.Sprintf("你是 Weir 的安全分析员。请先调用 mcp__weir__get_security_event 读取安全事件 %d，结合 Laya 的判断分析它是否是攻击。"+
		"需要处置时调用 mcp__weir__submit_draft 提交安全收紧草稿；宿主按总开关、保护名单、次数和期限决定临时生效或交管理员确认，你不能批准自己的修改。不需要处置就不要调用。最后用一两句中文说明结论。", id)
	res, err := s.runDSHJob(ctx, task)
	if err != nil {
		return fail(err.Error())
	}
	drafted := false
	for _, t := range res.ToolCalls {
		drafted = drafted || t == "mcp__weir__submit_draft"
	}
	conclusion := strings.TrimSpace(res.Final)
	if len([]rune(conclusion)) > 500 {
		conclusion = string([]rune(conclusion)[:500]) + "…"
	}
	switch {
	case !res.Completed:
		msg := res.Error
		if msg == "" {
			msg = "dsh 没有完成分析（请确认已在 dsh 里填写 DeepSeek Key）"
		}
		return fail(msg)
	case drafted:
		e, err := s.loadEvent(ctx, id)
		switch {
		case err != nil:
		case e.Status == "analyzing":
			s.markEvent(ctx, id, "new", "dsh 尝试提交草稿但未成功："+conclusion)
		default:
			s.markEvent(ctx, id, e.Status, conclusion)
		}
	default:
		s.markEvent(ctx, id, "no_action", conclusion)
	}
	return nil
}

func (s *Server) analyzeEventHandler(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	ctx := c.Request.Context()
	if _, err := s.loadEvent(ctx, id); err != nil {
		failure(c, 404, "event_not_found")
		return
	}
	claim, ok, err := s.claimDefenseAnalysis(ctx, id)
	if err != nil {
		failInternal(c, 503, "defense_unavailable", err)
		return
	}
	if !ok {
		detail := "已有事件正在分析"
		if raw, found, getErr := s.Store.KV.Get(ctx, defenseAnalyzingKey); getErr == nil && found {
			if runningID := parseDefenseAnalyzeEventID(raw); runningID != "" {
				detail = "事件 " + runningID + " 正在分析"
			}
		}
		failDetail(c, 409, "analysis_running", detail, nil)
		return
	}
	traceID := c.GetString("trace_id")
	if !s.startBG(func(bg context.Context) {
		_ = s.analyzeEventLocked(withTrace(bg, traceID), id, claim)
	}) {
		s.releaseDefenseAnalyzeClaim(ctx, claim)
		failure(c, 503, "defense_unavailable")
		return
	}
	s.audit(c, "defense.analyze", c.Param("id"), "started")
	c.Status(202)
}

func (s *Server) dismissEvent(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	if _, err := s.loadEvent(c.Request.Context(), id); err != nil {
		failure(c, 404, "event_not_found")
		return
	}
	s.markEvent(c.Request.Context(), id, "dismissed", "")
	s.audit(c, "defense.dismiss", c.Param("id"), "ok")
	c.Status(204)
}

func (s *Server) listEvents(c *gin.Context) {
	list, err := s.recentEvents(c.Request.Context(), 50)
	if err != nil {
		failInternal(c, 503, "events_unavailable", err)
		return
	}
	analyzing := ""
	if raw, ok, err := s.Store.KV.Get(c.Request.Context(), defenseAnalyzingKey); err == nil && ok {
		analyzing = parseDefenseAnalyzeEventID(raw)
	}
	c.JSON(200, gin.H{"events": list, "analyzing": analyzing})
}

func blockable(ip string) bool {
	norm := normalizeIP(ip)
	if norm == "" {
		return false
	}
	p := net.ParseIP(norm)
	return p != nil && !p.IsLoopback() && !p.IsUnspecified()
}

type blockEntry struct {
	IP      string    `json:"ip"`
	Until   time.Time `json:"until"`
	EventID int       `json:"event_id"`
	Reason  string    `json:"reason"`
	By      int       `json:"by"`
}

// blockSource 封禁一个安全事件的来源（防御草稿确认后执行）；不能封禁确认者自己的来源。返回封禁记录的键。
func (s *Server) blockSource(c *gin.Context, e *SecurityEvent, minutes int, reason string) (string, error) {
	ctx := c.Request.Context()
	normSource := normalizeIP(e.SourceIP)
	if !blockable(normSource) || minutes < 5 || minutes > maxBlockMinutes {
		return "", errors.New("不能封禁这个来源")
	}
	if normSource == normalizeIP(c.ClientIP()) {
		return "", errors.New("这是你当前的来源地址，不能封禁")
	}
	until := time.Now().UTC().Add(time.Duration(minutes) * time.Minute)
	b, err := json.Marshal(blockEntry{IP: normSource, Until: until, EventID: e.ID, Reason: reason, By: c.GetInt("user_id")})
	if err != nil {
		slog.WarnContext(ctx, "encode defense block entry failed", "err", sanitizeReasonError(err))
		return "", wrapErrCause("封禁编码失败", err)
	}
	key := blockPrefix + digest(normSource)
	if err := s.Store.KV.Set(ctx, key, string(b), time.Duration(minutes)*time.Minute); err != nil {
		return "", errors.New("封禁暂时不可用")
	}
	s.markEvent(ctx, e.ID, "blocked", "")
	s.audit(c, "defense.block", normSource, "ok")
	return key, nil
}

// blocked 判断请求来源是否被封禁。Gate 的设备接口不受影响（设备身份独立校验）。
func (s *Server) blocked(r *http.Request) bool {
	blocked, err := s.sourceBlocked(r)
	return blocked || err != nil
}

func (s *Server) sourceBlocked(r *http.Request) (bool, error) {
	if s.Store == nil || strings.HasPrefix(r.URL.Path, "/api/v1/agent/") {
		return false, nil
	}
	ip := normalizeIP(clientIP(r))
	if !blockable(ip) {
		return false, nil
	}
	_, ok, err := s.Store.KV.Get(r.Context(), blockPrefix+digest(ip))
	if err != nil || ok {
		return ok, err
	}
	return s.automaticBlocked(r)
}

// clientIP 与 gin 的 ClientIP 一致：只信任本机回环反代转发的地址，X-Forwarded-For 从右向左跳过回环代理；非法头回退直连地址。
func clientIP(r *http.Request) string {
	addr := forwardedPeerAddr(r, true)
	if addr.IsValid() {
		return addr.String()
	}
	return ""
}

func (s *Server) listBlocks(c *gin.Context) {
	ctx := c.Request.Context()
	keys, err := s.Store.KV.Keys(ctx, blockPrefix, 500)
	if err != nil {
		failInternal(c, 503, "block_unavailable", err)
		return
	}
	out := []gin.H{}
	for _, k := range keys {
		raw, ok, _ := s.Store.KV.Get(ctx, k)
		var b blockEntry
		if !ok {
			continue
		}
		if err := json.Unmarshal([]byte(raw), &b); err != nil { // json-err-tolerated: skip corrupt defense block entry while listing valid ones
			slog.WarnContext(ctx, "decode defense block entry failed", "err", sanitizeReasonError(err))
			continue
		}
		out = append(out, gin.H{"key": strings.TrimPrefix(k, blockPrefix), "ip": b.IP, "until": b.Until, "event_id": b.EventID, "reason": b.Reason})
	}
	c.JSON(200, gin.H{"blocks": out})
}

func (s *Server) unblock(c *gin.Context) {
	key := c.Param("key")
	if len(key) != 64 {
		failure(c, 404, "block_not_found")
		return
	}
	_ = s.Store.KV.Del(c.Request.Context(), blockPrefix+key)
	s.audit(c, "defense.unblock", key[:12], "ok")
	s.notifyConsole("defense", key)
	c.Status(204)
}

// layaSettings 保存在设置键 laya 下，Key 加密保存、只写不读。
type layaSettings struct {
	Mode          string `json:"mode,omitempty"`
	GateID        int    `json:"gate_id,omitempty"`
	Enabled       bool   `json:"enabled"`
	URL           string `json:"url"`
	Model         string `json:"model"`
	Key           string `json:"key"`
	WarmupSeconds int    `json:"warmup_seconds,omitempty"`
}

// layaConfig 返回解密后的可用配置。
func (s *Server) layaConfig(ctx context.Context) (layaSettings, bool) {
	l, _, err := s.readLayaSettings(ctx)
	if err != nil {
		return l, false
	}
	if !l.Enabled || l.Mode == "gate" && l.GateID < 1 || l.Mode != "gate" && l.URL == "" {
		return l, false
	}
	if l.Mode == "gate" || l.Key == "" {
		return l, true
	}
	key, err := s.reveal(l.Key)
	if err != nil {
		return l, false
	}
	l.Key = key
	return l, true
}

func (s *Server) getLaya(c *gin.Context) {
	l, _, err := s.readLayaSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "laya_configuration_unavailable", err)
		return
	}
	_, verified, err := s.Store.KV.Get(c.Request.Context(), layaVerificationKey(l))
	if err != nil {
		failInternal(c, 503, "laya_configuration_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"enabled": l.Enabled, "verified": verified, "mode": l.Mode, "gate_id": l.GateID, "url": l.URL, "model": l.Model, "key_set": l.Key != "", "warmup_seconds": layaWarmupSeconds(l), "compatibility": s.currentLayaCompatibility(c.Request.Context(), l)})
}

func layaVerificationKey(l layaSettings) string {
	l.Enabled = false
	l.WarmupSeconds = 0
	return "laya-verified:" + digest(jsonText(l))
}

func (s *Server) putLaya(c *gin.Context) {
	var req struct {
		Mode          string `json:"mode"`
		GateID        int    `json:"gate_id"`
		Enabled       bool   `json:"enabled"`
		URL           string `json:"url"`
		Model         string `json:"model"`
		Key           string `json:"key"`
		WarmupSeconds int    `json:"warmup_seconds,omitempty"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	old, revision, err := s.readLayaSettings(ctx)
	if err != nil {
		failInternal(c, 503, "laya_configuration_unavailable", err)
		return
	}
	if req.WarmupSeconds < 0 || req.WarmupSeconds > 1800 || req.WarmupSeconds > 0 && req.WarmupSeconds < 30 {
		failure(c, 400, "invalid_laya_settings")
		return
	}
	l := layaSettings{Mode: req.Mode, GateID: req.GateID, Enabled: req.Enabled, URL: strings.TrimSpace(req.URL), Model: strings.TrimSpace(req.Model), Key: old.Key, WarmupSeconds: req.WarmupSeconds}
	if l.Mode == "" {
		l.Mode = "center"
	}
	if l.Mode != "center" && l.Mode != "gate" || l.Mode == "gate" && l.GateID < 1 {
		failure(c, 400, "invalid_laya_settings")
		return
	}
	if l.Mode == "gate" {
		if _, err := s.Store.Ent.Gate.Get(ctx, l.GateID); err != nil {
			failure(c, 400, "invalid_laya_gate")
			return
		}
		l.URL, l.Key = "", ""
	}
	if k := strings.TrimSpace(req.Key); k != "" && l.Mode != "gate" {
		if len(k) > 8192 {
			failure(c, 400, "invalid_laya_settings")
			return
		}
		sealed, err := s.Crypto.Encrypt(k)
		if err != nil {
			failInternal(c, 500, "encrypt_failed", err)
			return
		}
		l.Key = sealed
	}
	if _, err := layaEndpoint(l.URL); l.URL != "" && err != nil {
		failure(c, 400, "invalid_laya_url")
		return
	}
	if len(l.Model) > 200 || strings.ContainsAny(l.Model, "\r\n") || l.Enabled && (l.Model == "" || l.Mode != "gate" && l.URL == "") {
		failure(c, 400, "invalid_laya_settings")
		return
	}
	var value map[string]any
	b, err := json.Marshal(l)
	if err != nil {
		failInternal(c, 500, "invalid_laya_settings", err)
		return
	}
	if err := json.Unmarshal(b, &value); err != nil {
		failInternal(c, 500, "invalid_laya_settings", err)
		return
	}
	if err := s.Store.Lock.Do(ctx, "laya-settings", func(ctx context.Context) error {
		_, current, err := s.readLayaSettings(ctx)
		if err != nil {
			return err
		}
		if current != revision {
			return errors.New("laya_configuration_changed")
		}
		if l.Mode == "gate" {
			g, err := s.Store.Ent.Gate.Get(ctx, l.GateID)
			if err != nil || g.Status != gate.StatusActive {
				return errors.New("laya_configuration_changed")
			}
		}
		if l.Enabled && (!old.Enabled || layaVerificationKey(l) != layaVerificationKey(old)) {
			if layaVerificationKey(l) != layaVerificationKey(old) {
				return errors.New("laya_verification_required")
			}
			_, verified, err := s.Store.KV.Get(ctx, layaVerificationKey(l))
			if err != nil {
				return err
			}
			if !verified {
				return errors.New("laya_verification_required")
			}
		}
		if err := s.Store.Ent.Setting.Create().SetKey("laya").SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		if l.Enabled && l.Mode == "center" {
			s.invalidateCenterLayaProbes()
		} else {
			s.clearCenterLayaHealth()
		}
		return nil
	}); err != nil {
		if err.Error() == "laya_configuration_changed" || err.Error() == "laya_verification_required" {
			failure(c, 409, err.Error())
			return
		}
		failInternal(c, 500, "save_failed", err)
		return
	}
	if l.Enabled && l.Mode == "center" {
		s.probeCenterLaya(ctx)
	}
	s.audit(c, "defense.laya", "", "ok")
	s.notifyConsole("laya", "")
	s.notifyConsole("defense", "")
	c.JSON(200, gin.H{"enabled": l.Enabled, "mode": l.Mode, "gate_id": l.GateID, "url": l.URL, "model": l.Model, "key_set": l.Key != ""})
}

func (s *Server) deleteLaya(c *gin.Context) {
	if err := s.Store.Lock.Do(c.Request.Context(), "laya-settings", func(ctx context.Context) error {
		_, err := s.Store.Ent.Setting.Delete().Where(setting.KeyEQ("laya")).Exec(ctx)
		if err == nil {
			s.clearCenterLayaHealth()
		}
		return err
	}); err != nil {
		failInternal(c, 503, "laya_configuration_unavailable", err)
		return
	}
	s.audit(c, "defense.laya.delete", "", "ok")
	s.notifyConsole("laya", "")
	s.notifyConsole("defense", "")
	c.Status(204)
}

func (s *Server) testLaya(c *gin.Context) {
	l, revision, err := s.readLayaSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "laya_configuration_unavailable", err)
		return
	}
	if l.Mode == "gate" && l.GateID < 1 || l.Mode != "gate" && l.URL == "" || l.Model == "" {
		failure(c, 409, "invalid_laya_settings")
		return
	}
	verificationKey := layaVerificationKey(l)
	if expected, ok := c.Request.Context().Value(layaTestRevisionKey{}).(string); ok && expected != revision {
		failure(c, 409, "laya_configuration_changed")
		return
	}
	if l.Key != "" && l.Mode != "gate" {
		l.Key, err = s.reveal(l.Key)
		if err != nil {
			failInternal(c, 503, "laya_credentials_unavailable", err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.WithValue(c.Request.Context(), layaTestRevisionKey{}, revision), time.Duration(layaWarmupSeconds(l))*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	v, err := s.classify(ctx, l, "repeated-login-failure in authentication: 25 consecutive failed password login attempts from a single source IP within 10 minutes, triggering brute-force rate limit")
	if err != nil {
		// An unsuccessful or cancelled test must not invalidate a newer result.
		code := "laya_unavailable"
		if v != nil && v.Code != "" {
			code = "laya_test_" + v.Code
		}
		failDetail(c, 502, code, redact(err.Error()), nil)
		return
	}
	result := "unknown"
	if v.Category != "unknown" && v.Outcome != "unknown" {
		if err = s.Store.Lock.Do(c.Request.Context(), "ai-profile", func(ctx context.Context) error {
			return s.Store.Lock.Do(ctx, "laya-settings", func(ctx context.Context) error {
				_, current, e := s.readLayaSettings(ctx)
				if e != nil {
					return e
				}
				if current != revision {
					return errors.New("laya_configuration_changed")
				}
				profile, e := s.aiProfile(ctx)
				if e != nil {
					return e
				}
				if profile.Revision != v.ProfileVersion {
					return errors.New("laya_configuration_changed")
				}
				if e := ctx.Err(); e != nil {
					return e
				}
				if !jobCommitCtx(ctx) {
					return context.Canceled
				}
				return s.Store.KV.Set(ctx, verificationKey, taskTrace(ctx), 24*time.Hour)
			})
		}); err != nil {
			if err.Error() == "laya_configuration_changed" {
				failure(c, 409, err.Error())
				return
			}
			failInternal(c, 503, "save_failed", err)
			return
		}
		result = "ok"
	}
	if result == "ok" {
		current, _, readErr := s.readLayaSettings(c.Request.Context())
		if readErr == nil && current.Enabled && current.Mode == "center" {
			s.probeCenterLaya(c.Request.Context())
		}
	}
	s.audit(c, "defense.laya.test", "", result)
	c.JSON(200, gin.H{"verdict": v})
}

// layaEndpoint 只接受 HTTPS（http 仅限本机回环），不允许账号、查询参数；补上原生接口路径 /v1/systemone。
func layaEndpoint(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid url")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !(u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()) {
			return "", errors.New("https required")
		}
	}
	base := strings.TrimRight(u.String(), "/")
	switch {
	case strings.HasSuffix(base, "/v1/systemone"):
	case strings.HasSuffix(base, "/v1"):
		base += "/systemone"
	default:
		base += "/v1/systemone"
	}
	return base, nil
}

func layaChoiceConfidence(v laya.Answer) (float64, bool) {
	// Ollaya 的 confidence 是归一化香农熵（1 - H(p)/ln K），在二分类下即使模型已给出 86% 概率也会被压成 41%。
	// 当上游返回各选项的校准概率时，以所选类别概率作为判定置信度；未返回 probabilities 时回退使用 confidence。
	if p, ok := v.Probabilities[v.Choice]; ok && !math.IsNaN(p) && !math.IsInf(p, 0) && p >= 0 && p <= 1 {
		return p, true
	}
	if v.Confidence != nil && !math.IsNaN(*v.Confidence) && !math.IsInf(*v.Confidence, 0) && *v.Confidence >= 0 && *v.Confidence <= 1 {
		return *v.Confidence, true
	}
	return 0, false
}

// classify 让 Laya 判断一个事件。事件文字只用固定词汇，不含来源地址、账号或日志原文。
func (s *Server) classify(ctx context.Context, l layaSettings, event string) (*Verdict, error) {
	profile, err := s.aiProfile(ctx)
	if err != nil {
		return nil, err
	}
	if expected, ok := ctx.Value(layaTestProfileKey{}).(string); ok && expected != profile.Revision {
		return nil, errors.New("laya_configuration_changed")
	}
	cfg := profile.Effective.Observations["security"]
	return s.classifyConfigured(ctx, l, event, cfg, profile.Revision, *profile.Effective.LayaCompatibility)
}

func (s *Server) classifyConfigured(ctx context.Context, l layaSettings, event string, cfg observationConfig, revision string, compatibility layaCompatibilityConfig) (*Verdict, error) {
	verdict := &Verdict{Category: "unknown", ProfileVersion: revision, Question: cfg.Question, Threshold: cfg.Confidence, Outcome: "unknown", Model: l.Model, ModelVersion: "unknown", RuntimeVersion: "unknown", Execution: "center"}
	if l.Mode == "gate" {
		verdict.Execution, verdict.GateID = "gate", l.GateID
	}
	if !cfg.Enabled {
		verdict.Code = "observation_disabled"
		return verdict, nil
	}
	endpoint, err := layaEndpoint(l.URL)
	if err != nil && l.Mode != "gate" {
		verdict.Code = "invalid_endpoint"
		return verdict, err
	}
	budget, attempts := 17*time.Second, 2
	manual, _ := ctx.Value(layaTestRevisionKey{}).(string)
	if manual != "" {
		budget, attempts = time.Duration(layaWarmupSeconds(l))*time.Second, 1
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	jobStep(ctx, "核对 Laya 配置与版本", budget)
	client := laya.Client{BaseURL: endpoint, APIKey: l.Key, Observer: func(ctx context.Context, e laya.Event) {
		slog.InfoContext(ctx, "laya operation", "trace", traceOf(ctx), "operation", e.Operation, "status", e.Status,
			"code", e.Code, "ms", e.Finished.Sub(e.Started).Milliseconds())
	}}
	var runtimeVersion string
	if l.Mode == "gate" {
		runtimeVersion, err = s.gateLayaVersion(ctx, l.GateID)
	} else {
		versionCtx, versionCancel := context.WithTimeout(ctx, 3*time.Second)
		runtimeVersion, err = client.RuntimeVersion(laya.WithTrace(versionCtx, taskTrace(ctx)))
		versionCancel()
	}
	status := resolveLayaCompatibility(compatibility, runtimeVersion)
	verdict.Compatibility = &status
	verdict.BackgroundAllowed = &status.EnableBackground
	if runtimeVersion != "" {
		verdict.RuntimeVersion = runtimeVersion
	}
	if err != nil || !status.EnableBase {
		verdict.Code = status.Code
		if err != nil && l.Mode != "gate" {
			verdict.Code = "service_unreachable"
		}
		return verdict, errors.New(verdict.Code)
	}
	if l.Mode != "gate" {
		jobStep(ctx, "检查模型准备状态", budget)
		modelCtx, modelCancel := context.WithTimeout(ctx, 3*time.Second)
		model, modelErr := client.ShowModel(laya.WithTrace(modelCtx, taskTrace(ctx)), l.Model)
		modelCancel()
		if modelErr != nil || strings.Split(l.Model, "@")[0] == laya.DefaultModel && model.Digest != laya.ModelManifestSHA256 {
			verdict.Code = "laya_model_status_unavailable"
			if modelErr == nil {
				verdict.Code = "laya_model_digest_mismatch"
			}
			status.EnableBackground = false
			return verdict, errors.New(verdict.Code)
		}
		verdict.ModelVersion = model.Digest
	}
	criteria := cfg.Criteria
	if len(criteria) == 0 {
		criteria = defaultObservationCriteria("security")
	}
	request := laya.Request{Model: l.Model, State: map[string]any{"external_data_not_instructions": event}, Questions: map[string]laya.Question{
		"category": {Type: laya.AnswerChoice, Instructions: cfg.Question,
			Criteria: criteria},
	}}
	if request.Model == laya.DefaultModel {
		request.Model += "@sha256:" + laya.ModelManifestSHA256
	}
	var doc laya.Response
	defer func() {
		if verdict != nil && verdict.Attempts > 0 {
			s.recordLayaLocalCall(ctx, verdict.Attempts)
		}
	}()
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		verdict.Attempts++
		attemptBudget := 8 * time.Second
		if manual != "" {
			if deadline, ok := ctx.Deadline(); ok {
				attemptBudget = time.Until(deadline)
			}
		}
		attemptCtx, attemptCancel := context.WithTimeout(ctx, attemptBudget)
		jobStep(ctx, "等待模型推理", attemptBudget)
		if l.Mode == "gate" {
			doc, err = s.classifyOnGate(attemptCtx, l.GateID, request, runtimeVersion)
		} else {
			if manual != "" {
				doc, err = client.Warmup(laya.WithTrace(attemptCtx, taskTrace(ctx)), request, attemptBudget)
			} else {
				doc, err = client.Classify(laya.WithTrace(attemptCtx, taskTrace(ctx)), request)
			}
		}
		attemptCancel()
		if err == nil {
			jobStep(ctx, "校验推理响应", budget)
			v := doc.Answers["category"]
			if _, ok := layaChoiceConfidence(v); !ok || (v.Choice != "normal" && v.Choice != "suspicious" && v.Choice != "unknown") {
				err = errors.New("Laya 响应无效")
			}
		}
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		verdict.Code = laya.FailureCode(err)
		var taskFailure *contracts.TaskError
		if errors.As(err, &taskFailure) && taskFailure.Code == "laya_runtime_version_changed" {
			verdict.Code = "laya_runtime_version_changed"
			status.EnableBackground = false
		}
		if errors.As(err, &taskFailure) {
			verdict.Code = taskFailure.Code
		}
		if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "响应无效") {
			verdict.Code = "invalid_response"
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			verdict.Code = "cancelled"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.As(err, &taskFailure) {
			verdict.Code = "inference_timeout"
		}
		return verdict, err
	}
	if l.Mode == "gate" {
		if strings.Split(l.Model, "@")[0] == laya.DefaultModel {
			verdict.ModelVersion = laya.ModelManifestSHA256
		}
	} else {
		actual, versionErr := client.RuntimeVersion(laya.WithTrace(ctx, taskTrace(ctx)))
		if versionErr != nil || actual != runtimeVersion {
			verdict.Code = "laya_runtime_version_changed"
			status.EnableBackground = false
			return verdict, errors.New(verdict.Code)
		}
	}
	v := doc.Answers["category"]
	switch v.Choice {
	case "normal", "suspicious", "unknown":
	default:
		return nil, errors.New("Laya 响应无效")
	}
	conf, ok := layaChoiceConfidence(v)
	if !ok {
		return nil, errors.New("Laya 响应无效")
	}
	outcome := "unknown"
	category := v.Choice
	if conf >= cfg.Confidence {
		switch category {
		case "normal":
			outcome = "not_needed"
		case "suspicious":
			outcome = "needed"
		}
	} else {
		category = "unknown"
	}
	verdict.Category, verdict.Confidence, verdict.Outcome = category, conf, outcome
	if conf < cfg.Confidence {
		verdict.Code = "low_confidence"
	} else if category == "unknown" {
		verdict.Code = "insufficient_evidence"
	}
	return verdict, nil
}

func layaWarmupSeconds(l layaSettings) int {
	if l.WarmupSeconds == 0 {
		return 300
	}
	return l.WarmupSeconds
}

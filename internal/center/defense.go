package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

// 安全防御：规则（限流、失败登录计数）照常运行并产生安全事件 → 判断模型判断「正常 / 可疑 / 未知」→
// 可疑事件交给托管的 dsh 后台分析，dsh 只能提交防御草稿 → 控制台弹出 Weir 的确认窗，管理员确认后才封禁。
// 发给判断模型与 dsh 的事件不含来源地址、账号、令牌；模型故障只让分析缺席，规则防线不受影响。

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
	TraceID    string    `json:"trace_id,omitempty"`
	ID         int       `json:"id"`
	Kind       string    `json:"kind"`     // rate-limit / repeated-login-failure
	Scope      string    `json:"scope"`    // login / authentication …
	Severity   string    `json:"severity"` // warning
	SourceIP   string    `json:"source_ip"`
	Failures   int       `json:"failed_logins_10m"`
	Status     string    `json:"status"` // new / analyzing / drafted / blocked / dismissed / no_action
	CreatedAt  time.Time `json:"created_at"`
	Judge      *Verdict  `json:"judge,omitempty"`
	JudgeError string    `json:"judge_error,omitempty"`
	Analysis   string    `json:"analysis,omitempty"` // dsh 的结论或失败原因
}

// Verdict 是判断模型的结论。
type Verdict struct {
	Model          string  `json:"model"`
	ProfileVersion string  `json:"profile_version"`
	Question       string  `json:"question"`
	Threshold      float64 `json:"threshold"`
	Outcome        string  `json:"outcome"`  // needed / not_needed / unknown
	Category       string  `json:"category"` // normal / suspicious / unknown
	Confidence     float64 `json:"confidence"`
	Code           string  `json:"code,omitempty"`
	Attempts       int     `json:"attempts"`
	LatencyMS      int64   `json:"latency_ms,omitempty"`
}

// modelView 是给 dsh 看的事件：来源地址换成代号。
func (e *SecurityEvent) modelView() map[string]any {
	v := map[string]any{"event_id": e.ID, "kind": e.Kind, "scope": e.Scope, "severity": e.Severity, "source": "来源 A",
		"failed_logins_from_source_10m": e.Failures, "status": e.Status, "created_at": e.CreatedAt}
	if e.Judge != nil {
		v["judge"] = e.Judge
	} else {
		v["judge"] = "未知（判断模型未配置或不可用）"
	}
	return v
}

func (e *SecurityEvent) judgeText() string {
	return fmt.Sprintf("Event: %s; scope: %s; failed logins from the same source within 10 minutes: %d", e.Kind, e.Scope, e.Failures)
}

func (s *Server) defenseRoutes(admin *gin.RouterGroup) {
	s.protectionRoutes(admin)
	s.judgeRoutes(admin)
	admin.GET("/defense/events", s.listEvents)
	admin.POST("/defense/events/:id/analyze", s.analyzeEventHandler)
	admin.POST("/defense/events/:id/dismiss", s.dismissEvent)
	admin.GET("/defense/blocks", s.listBlocks)
	admin.DELETE("/defense/blocks/:key", s.unblock)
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

// ObserveSecurity 把新的 security.* 审计整理成安全事件，交给判断模型判断；可疑且开启自动分析时交给 dsh。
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
	judgeCfg, judgeOK := s.automaticAI(ctx)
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
		if judgeOK {
			v, err := s.classify(eventCtx, judgeCfg, e.judgeText())
			e.Judge = v
			if err != nil {
				e.JudgeError = "判断模型不可用，规则防线照常运行"
			}
		} else {
			e.Judge = &Verdict{Category: "unknown", Outcome: "unknown", Code: "not_configured"}
		}
		if err := s.saveEvent(ctx, e); err != nil {
			return err
		}
		s.notifyConsole("defense", itoa(e.ID))
		s.notifyConsole("notices", "")
		if err := s.recordSecurityObservation(eventCtx, e); err != nil {
			return err
		}
		if judgeOK && e.Judge != nil && e.Judge.Outcome == "needed" {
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
	task := fmt.Sprintf("你是 Weir 的安全分析员。请先调用 mcp__weir__get_security_event 读取安全事件 %d，结合判断模型的结论分析它是否是攻击。"+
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

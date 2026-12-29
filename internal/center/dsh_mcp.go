package center

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/dsh"
)

type observationPointKey struct{}

// Weir 给 dsh 的 MCP 工具（Streamable HTTP，JSON 响应）：只监听本机回环的随机端口，不经过反代；
// 令牌每次中心启动重新生成，只能读取脱敏后的状态、提交草稿，不能确认或执行任何改动。
// dsh_mcp 作为 MCP 与后台观察唯一 Origin 判定点：webToken / analystToken / observationToken 及 grant 统一映射六态 DraftOrigin。

type mcpServer struct {
	addr             string
	webToken         string
	analystToken     string
	observationToken string
	listener         net.Listener
	server           *http.Server
}

func (s *Server) ensureMCP() (*mcpServer, error) {
	s.dsh.mu.Lock()
	defer s.dsh.mu.Unlock()
	if s.dsh.mcp != nil {
		return s.dsh.mcp, nil
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &mcpServer{addr: l.Addr().String(), webToken: randomToken(32), analystToken: randomToken(32), observationToken: randomToken(32), listener: l}
	srv := &http.Server{Handler: s.mcpHandler(m), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 4 * time.Minute}
	m.server = srv
	// 归属：mcpServer 自身生命周期，在 Server.Close 等待后台任务退出后由 s.closeMCP(mcpCtx) 优雅关闭。
	go func() { _ = srv.Serve(m.listener) }()
	s.dsh.mcp = m
	return m, nil
}

func (s *Server) closeMCP(ctx context.Context) {
	s.dsh.mu.Lock()
	m := s.dsh.mcp
	s.dsh.mcp = nil
	s.dsh.mu.Unlock()
	if m == nil {
		return
	}
	if m.server != nil {
		if err := m.server.Shutdown(ctx); err != nil {
			slog.WarnContext(ctx, "mcp server shutdown incomplete", "err", sanitizeReasonError(err))
		}
	}
	if m.listener != nil {
		_ = m.listener.Close()
	}
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// obj 生成工具参数的 JSON Schema。required 必须是数组：Go 的 nil 切片会编码成 null，
// MCP SDK 会因此拒绝整个工具列表（dsh 里一个 Weir 工具都看不到）。
func obj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

// paramSchema 把参数说明转成 JSON Schema；说明里带中文名、单位、可选值的显示名与引用对象类型。
func paramSchema(pa Param) map[string]any {
	desc := pa.Label
	if pa.Unit != "" {
		desc += "（" + pa.Unit + "）"
	}
	if pa.Hint != "" {
		desc += "。" + pa.Hint
	}
	if pa.Secret {
		desc += "。机密：不要填，留空提交，由管理员在确认窗里填"
	}
	m := map[string]any{}
	switch pa.Kind {
	case "bool":
		m["type"] = "boolean"
	case "int", "gb", "days":
		m["type"] = "number"
		if pa.Min != nil {
			m["minimum"] = *pa.Min
		}
		if pa.Max != nil {
			m["maximum"] = *pa.Max
		}
	case "enum":
		m["type"] = "string"
		vals := []string{}
		for _, o := range pa.Options {
			vals = append(vals, o[0])
			desc += fmt.Sprintf("；%s=%s", o[0], o[1])
		}
		m["enum"] = vals
	// 引用写明整数类型：只写描述时模型会把编号当字符串传（"1"），也会照描述去填 "$名字"。
	// 这里只用于只读工具；草稿的参数在 submit_draft 的 args 里，"$名字" 的说明在 submit_draft 与 list_actions 里。
	case "ref":
		m["type"], m["minimum"] = "integer", 1
		desc += "：" + objectNames[pa.Ref] + "编号（数字）" + listHint(pa.Ref)
	case "refs":
		m["type"], m["items"] = "array", map[string]any{"type": "integer", "minimum": 1}
		desc += "：" + objectNames[pa.Ref] + "编号列表（数字）" + listHint(pa.Ref)
	case "object":
		m["type"] = "object"
	case "members":
		m["type"], m["maxItems"] = "array", maxSubscriptionMembers
		m["items"] = map[string]any{"type": "object", "additionalProperties": false, "required": []string{"kind", "id"}, "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"source", "node", "profile"}}, "id": map[string]any{"type": "integer", "minimum": 1}}}
	default:
		m["type"] = "string"
	}
	m["description"] = desc
	return m
}

func paramsSchema(params []Param) map[string]any {
	props, req := map[string]any{}, []string{}
	for _, pa := range params {
		props[pa.Key] = paramSchema(pa)
		if pa.Required {
			req = append(req, pa.Key)
		}
	}
	return obj(props, req...)
}

// mcpToolsFor 由能力目录生成工具列表：只读能力各一个工具；提交草稿统一用 submit_draft（list_actions 列出可提交的能力）。
// 界面导航与控制台上下文只给 admin_chat 对话。
func mcpToolsFor(origin DraftOrigin) []mcpTool {
	policy, err := draftPolicy(origin)
	if err != nil {
		return nil
	}
	tools := []mcpTool{}
	if origin == DraftOriginAdminChat {
		tools = append(tools, consoleTools...)
	}
	var actions []string
	for _, c := range catalog(policy.CapScope) {
		if c.Kind == "read" || c.Kind == "proposal" {
			tools = append(tools, mcpTool{c.Name, c.Purpose, paramsSchema(c.Params)})
		} else {
			actions = append(actions, c.Name+"（"+c.Title+"）")
		}
	}
	tools = append(tools,
		mcpTool{"list_actions", "列出可以提交草稿的能力：名称、用途、风险、参数说明（中文名、单位、可选值、引用类型）。拼草稿前先读。", obj(map[string]any{})},
		mcpTool{"submit_draft", "提交草稿。Weir 用手动操作的同一套校验试运行：不通过会返回原因（可以修改后重新提交）；通过后弹出 Weir 的确认窗，你无法确认。例外只有两种受护栏限制的后台任务：绑定安全事件的临时收紧（返回 auto_applied），以及自优化任务（auto_optimize）在开启自动模式且通过 Laya 复判、白名单与撤销检查后可能自动执行，复测未改善自动回退。其他操作及自身规则修改始终需管理员确认。" +
			fmt.Sprintf("一份草稿可以有 1 到 %d 步，把多项能力拼成一件事（如建节点 → 建用户分配这个节点 → 建链接）：新建对象的步骤用 as 起名，后面的步骤用 \"$名字\" 引用；任一步失败，能撤回的全部撤回。一件事只提交一份草稿，不要拆成几份让管理员按顺序点。", maxDraftSteps) +
			"标了机密（secret）的参数不要填，留空提交，由管理员在确认窗里直接填。可提交的能力：" + strings.Join(actions, "、"),
			obj(map[string]any{
				"explain": map[string]any{"type": "string", "description": "一句中文说明：为什么这样做。"},
				"steps": map[string]any{"type": "array", "description": fmt.Sprintf("1 到 %d 步", maxDraftSteps), "items": obj(map[string]any{
					"action": map[string]any{"type": "string", "description": "能力名称，见 list_actions"},
					"as":     map[string]any{"type": "string", "description": "可选：新建对象的占位名（小写字母开头）"},
					"args":   map[string]any{"type": "object", "description": "参数，见 list_actions"},
				}, "action", "args")},
			}, "explain", "steps")},
	)
	return tools
}

func (s *Server) observationPointByTrace(ctx context.Context, traceID string) string {
	if s == nil || s.Store == nil || s.Store.Ent == nil || strings.TrimSpace(traceID) == "" {
		return ""
	}
	row, err := s.Store.Ent.Resource.Query().
		Where(
			resource.KindIn(observationKind, observationPendingKind),
			func(sel *sql.Selector) {
				sel.Where(sqljson.ValueEQ(resource.FieldData, traceID, sqljson.Path("trace_id")))
			},
		).
		Order(ent.Desc(resource.FieldID)).
		First(ctx)
	if err != nil || row == nil || row.Data == nil {
		return ""
	}
	point, _ := row.Data["point"].(string)
	return strings.TrimSpace(point)
}

func (s *Server) resolveMCPOrigin(r *http.Request, m *mcpServer) (DraftOrigin, bool) {
	ctx := r.Context()
	now := time.Now()
	secGrant, secOK := ctx.Value(securityRunKey{}).(securityRunGrant)
	secValid := secOK && secGrant.Until.After(now)
	optGrant, optOK := ctx.Value(optimizeRunKey{}).(autoOptimizeGrant)
	optValid := optOK && optGrant.Until.After(now)
	if optValid {
		if secValid {
			return "", false
		}
		return DraftOriginAutoOptimize, true
	}
	if secValid {
		if !secGrant.Observation {
			return DraftOriginSecurityEvent, true
		}
		point := strings.TrimSpace(secGrant.Point)
		if point == "" {
			if p, ok := ctx.Value(observationPointKey{}).(string); ok {
				point = strings.TrimSpace(p)
			}
		}
		if point == "" {
			point = s.observationPointByTrace(ctx, secGrant.TraceID)
		}
		if point == "edge.bucket" {
			return DraftOriginLayaRemediation, true
		}
		return DraftOriginOpsAnalysis, true
	}
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if auth == "" {
		return "", false
	}
	if m != nil && m.webToken != "" && subtle.ConstantTimeCompare([]byte(auth), []byte(m.webToken)) == 1 {
		return DraftOriginAdminChat, true
	}
	if m != nil && m.analystToken != "" && subtle.ConstantTimeCompare([]byte(auth), []byte(m.analystToken)) == 1 {
		return DraftOriginSecurityEvent, true
	}
	if m != nil && m.observationToken != "" && subtle.ConstantTimeCompare([]byte(auth), []byte(m.observationToken)) == 1 {
		point, _ := ctx.Value(observationPointKey{}).(string)
		point = strings.TrimSpace(point)
		if point == "" {
			point = s.observationPointByTrace(ctx, traceOf(ctx))
		}
		if point == "edge.bucket" {
			return DraftOriginLayaRemediation, true
		}
		return DraftOriginOpsAnalysis, true
	}
	return "", false
}

const mcpInstructions = "这些工具连接 Weir 中心。节点参数里的机密值已替换为 <redacted>，不要尝试修改它们。所有草稿都要经过系统实测与管理员确认，你无法直接改动任何配置。"

func autoOptimizeSubmitDraftReply(ctx context.Context, draftID string, titles []string, mode string) string {
	joined := strings.Join(titles, "；")
	switch mode {
	case autoOptimizeModeShadow:
		return fmt.Sprintf("试运行通过（自优化草稿编号 %s，只用于 withdraw_draft）：%s。当前为影子模式，仅记录不执行；草稿保留供管理员参考或确认。", draftID, joined)
	case autoOptimizeModeAuto:
		return fmt.Sprintf("试运行通过（自优化草稿编号 %s，只用于 withdraw_draft）：%s。当前为自动执行模式，任务结束后将按护栏判定：通过 Laya 复判、白名单与撤销检查后由自优化执行、可撤销；未通过或复测未改善会自动回退或转人工。", draftID, joined)
	case autoOptimizeModeOff:
		return fmt.Sprintf("试运行通过（自优化草稿编号 %s，只用于 withdraw_draft）：%s。当前自优化模式已关闭，已弹窗请管理员确认；在管理员确认前不会生效。", draftID, joined)
	default:
		slog.WarnContext(ctx, "unknown auto-optimize mode in mcp submit_draft reply", "draft_id", draftID, "mode", mode)
		return fmt.Sprintf("试运行通过（自优化草稿编号 %s，只用于 withdraw_draft）：%s。自优化模式未知（%s），已弹窗请管理员确认；在管理员确认前不会生效。", draftID, joined, sanitizeReasonText(mode))
	}
}

func (s *Server) mcpHandler(m *mcpServer) http.Handler {
	handler := dsh.MCPHandler(dsh.MCPConfig{
		Name: "weir", Version: "1", Instructions: mcpInstructions,
		Authenticate: func(r *http.Request) (string, bool) {
			origin, ok := s.resolveMCPOrigin(r, m)
			return string(origin), ok
		},
		Context: func(r *http.Request) context.Context {
			return dsh.WithObservation(r.Context(), traceOf(r.Context()), dshObservation)
		},
		Registry: func(ctx context.Context, source string) (*dsh.Registry, error) {
			origin := DraftOrigin(source)
			tools := []dsh.Tool{}
			for _, declaration := range mcpToolsFor(origin) {
				name := declaration.Name
				tools = append(tools, dsh.Tool{Name: name, Description: declaration.Description, InputSchema: declaration.InputSchema,
					Sources: []string{source}, Handle: func(ctx context.Context, source string, args json.RawMessage) (dsh.ToolResult, error) {
						started := time.Now()
						text, failed := s.callTool(ctx, DraftOrigin(source), name, args)
						if failed {
							slog.WarnContext(ctx, "mcp tool failed", "trace", traceOf(ctx), "origin", source, "tool", name,
								"args", argShape(args), "ms", time.Since(started).Milliseconds(), "err", redact(text))
							text += "\n（排查编号 " + traceOf(ctx) + "）"
						}
						return dsh.ToolResult{Text: text, IsError: failed}, nil
					}})
			}
			return dsh.NewRegistry(dshObservation, tools...)
		},
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCtx, leaveBG, ok := s.enterBG(r.Context(), "mcp.request")
		if !ok {
			http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
			return
		}
		defer leaveBG()
		trace := newHTTPTrace(r.Header.Get("traceparent"))
		// auto_optimize 接线
		grantCtx, grantTrace, grantOK, conflict := s.resolveRunGrant(reqCtx, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if conflict {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if grantOK {
			trace.ID = grantTrace
		}
		// auto_optimize 接线
		w.Header().Set("X-Request-Id", requestID())
		w.Header().Set("X-Trace-Id", trace.ID)
		w.Header().Set("traceparent", trace.parent())
		ctx := context.WithValue(withTrace(grantCtx, trace.ID), httpTraceKey{}, trace)
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

type traceKey struct{}

// withTrace 把排查编号放进上下文：试运行与只读工具在进程内调用处理函数时，处理函数的 5xx 用同一个编号记日志。
func withTrace(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceKey{}, id)
}

func traceOf(ctx context.Context) string {
	id, _ := ctx.Value(traceKey{}).(string)
	if id == "" {
		trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
		id = trace.ID
	}
	return id
}

// taskTrace preserves a valid HTTP/operation trace and gives scheduled work
// its own root when there is no incoming operation.
func taskTrace(ctx context.Context) string {
	id := traceOf(ctx)
	if validTraceHex(id, 32) && strings.ToLower(id) == id {
		return id
	}
	if trace, ok := ctx.Value(httpTraceKey{}).(httpTrace); ok && validTraceHex(trace.ID, 32) && strings.ToLower(trace.ID) == trace.ID {
		return trace.ID
	}
	return randomHex(16)
}

// callTool 执行一个工具，返回给模型的文本与是否出错。
func (s *Server) callTool(ctx context.Context, origin DraftOrigin, name string, raw json.RawMessage) (string, bool) {
	toolCtx, leaveBG, ok := s.enterBG(ctx, "mcp.tool:"+name)
	if !ok {
		return "中心正在关闭", true
	}
	defer leaveBG()
	ctx = toolCtx
	s.state.RLock()
	if s.storeClosed {
		s.state.RUnlock()
		return errStoreClosed.Error(), true
	}
	if s.Store == nil {
		brand := s.brandName(ctx)
		s.state.RUnlock()
		return brand + " 尚未初始化", true
	}
	s.state.RUnlock()
	policy, err := draftPolicy(origin)
	if err != nil {
		return errInvalidDraftOrigin.Error(), true
	}
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil { // json-err-tolerated: returns user-facing MCP tool error response instead of proceeding
			slog.WarnContext(ctx, "decode mcp tool args failed", "tool", name, "err", sanitizeReasonError(err))
			return "参数不是有效的 JSON 对象", true
		}
	}
	if c, ok := s.findCap(policy.CapScope, name); ok && c.Kind == "read" {
		if keys := pendingRefs(c.Params, args); len(keys) > 0 {
			return fmt.Sprintf("参数 %s 要填编号（数字，如 1）；\"$名字\" 只能在 submit_draft 里引用前面步骤新建的对象", strings.Join(keys, "、")), true
		}
	}
	switch name {
	case "get_console_context", "navigate_console", "withdraw_draft":
		if origin != DraftOriginAdminChat {
			return "后台分析不能使用这个工具", true
		}
		if name == "get_console_context" {
			return jsonText(s.consoleContextForModel(ctx)), false
		}
		if name == "withdraw_draft" {
			id, _ := args["draft"].(string)
			if err := s.withdrawDraft(ctx, id); err != nil {
				return "不能撤回：" + err.Error(), true
			}
			return "已撤回，管理员不会再看到这份草稿。", false
		}
		if err := s.queueNavigation(ctx, args); err != nil {
			return "不能跳转：" + err.Error(), true
		}
		return "已让控制台打开该页面（只换页面，不改任何数据）。", false
	case "list_actions":
		out := []Capability{}
		for _, c := range catalog(policy.CapScope) {
			if c.Kind == "draft" {
				out = append(out, c)
			}
		}
		return jsonText(out), false
	case "submit_draft":
		if ctx.Value(automaticDraftKey{}) != nil {
			if _, enabled := s.automaticAI(ctx); !enabled {
				return "自动运维已关闭", true
			}
		}
		var req struct {
			Explain string `json:"explain"`
			Steps   []struct {
				Action string         `json:"action"`
				As     string         `json:"as"`
				Args   map[string]any `json:"args"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(raw, &req); err != nil { // json-err-tolerated: returns user-facing MCP tool error response instead of proceeding
			slog.WarnContext(ctx, "decode mcp submit_draft args failed", "err", sanitizeReasonError(err))
			return "参数格式不对：需要 explain 与 steps", true
		}
		// 只取模型能给的三个字段；标题、字段、预演、实测结果一律由 Weir 重新生成。
		steps := make([]DraftStep, 0, len(req.Steps))
		for _, st := range req.Steps {
			steps = append(steps, DraftStep{Action: st.Action, As: st.As, Args: st.Args})
		}
		d, err := s.submitActionDraft(ctx, origin, req.Explain, steps)
		if err != nil {
			return "草稿没有通过，没有改动任何数据：" + err.Error() + "\n请根据原因修改后重新提交。", true
		}
		titles := make([]string, 0, len(d.Steps))
		for _, st := range d.Steps {
			titles = append(titles, st.Title)
		}
		if d.Status == "auto_applied" {
			return fmt.Sprintf("宿主已按自动安全护栏临时生效：%s。记录 %s，管理员可以撤销；到期自动失效。", strings.Join(titles, "；"), d.ID), false
		}
		if d.Status == "auto_receipt" {
			return fmt.Sprintf("该任务已有安全处置记录 %s，本次没有新增或重新生效任何修改。当前是否生效以观测面板为准；撤销、到期或总开关变化不会被重复提交恢复。", d.ID), false
		}
		if d.Origin == DraftOriginAutoOptimize {
			cfg, cfgErr := s.autoOptimizeSettings(ctx)
			if cfgErr != nil {
				return fmt.Sprintf("试运行通过（自优化草稿编号 %s，只用于 withdraw_draft）：%s。当前读取自优化模式失败，是否自动执行将在后台判定，如需人工处理会等待管理员确认。", d.ID, strings.Join(titles, "；")), false
			}
			return autoOptimizeSubmitDraftReply(ctx, d.ID, titles, cfg.Mode), false
		}
		return fmt.Sprintf("试运行通过，已弹窗请管理员确认（草稿编号 %s，只用于 withdraw_draft；对管理员用标题称呼它，不要报编号）：%s。在管理员确认前不会生效；结果下一轮从 get_console_context 的 drafts 读取。", d.ID, strings.Join(titles, "；")), false
	}
	c, ok := s.findCap(policy.CapScope, name)
	if !ok || c.Kind != "read" && c.Kind != "proposal" {
		return "未知工具 " + name, true
	}
	if c.Kind == "proposal" {
		// 先于参数校验执行自动运维关闭门禁，防止在自动通道关闭后因参数格式误泄露业务差异。
		if ctx.Value(automaticDraftKey{}) != nil {
			if _, enabled := s.automaticAI(ctx); !enabled {
				return "自动运维已关闭", true
			}
		}
		if err := s.checkArgs(ctx, newPlanCtx(policy.CapScope), c.Params, args); err != nil {
			return err.Error(), true
		}
		v, err := c.propose(ctx, s, origin, args)
		if err != nil {
			return err.Error(), true
		}
		return jsonText(v), false
	}
	if err := s.checkArgs(ctx, newPlanCtx(policy.CapScope), c.Params, args); err != nil {
		return err.Error(), true
	}
	v, err := c.read(ctx, s, args)
	if c.Probe {
		result := "ok"
		if err != nil {
			result = "failed"
		}
		targetBytes, marshalErr := json.Marshal(args)
		target := string(targetBytes)
		if marshalErr != nil {
			slog.WarnContext(ctx, "encode dsh probe audit target failed", "tool", name, "err", sanitizeReasonError(marshalErr))
			target = "<args_encode_failed>"
		}
		_, _ = s.Store.Ent.Audit.Create().SetAction("dsh.probe").SetTarget(name + " " + target).SetResult(result).Save(ctx)
	}
	if err != nil {
		return err.Error(), true
	}
	return jsonText(v), false
}

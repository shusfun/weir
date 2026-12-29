package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/ai"
)

// 声明式登记的后端操作：每项只写对应的处理函数、参数说明和怎么取改前的值；
// 试运行、执行、撤回由这里的通用逻辑完成，所以 dsh 能把任意几项拼进一份草稿。
// - 试运行：以试运行模式调用同一个处理函数，它做完全部校验与实测、在第一次写入前用 dryRun 停下；
//   系统替草稿定下的值（自动分配的端口、实测选中的伪装目标）写回参数，确认时原样使用。
// - 执行：以点确认的管理员身份调用同一个处理函数（同一份写入与审计）。
// - 撤回：新建的调用对应的删除；修改的把改过的字段写回改前的值；删除只能是最后一步。
// 处理函数没接入 dryRun 时试运行直接报错，不会退回成真的执行。

type opSpec struct {
	kind    string // create / update / delete / action
	method  string
	handler func(s *Server) gin.HandlerFunc
	// path 由参数算出路由参数（参数里的引用此时都已是真实编号）；pathKeys 是只用于路由的参数，不进请求体。
	path     func(ctx context.Context, s *Server, args map[string]any) (gin.Params, error)
	pathKeys []string
	query    func(args map[string]any) url.Values
	// body 把参数换成处理函数的请求字段；不给时参数去掉 pathKeys 后原样作请求体。
	body func(args map[string]any) map[string]any
	// self 是指向被修改 / 删除对象的参数；load 读出它现在的值（与参数同名同单位），用于显示改前值、撤回。
	self string
	load func(ctx context.Context, s *Server, args map[string]any) (map[string]any, error)
	// full 表示处理函数整体覆盖对象：没给的字段用改前的值补齐，否则会被清空。
	full bool
	// undo 是撤回新建对象用的删除能力；idKey 是它的对象参数名。
	undo, idKey string
	// probe 表示处理函数支持 skip_probe：试运行已实测通过时，执行不再重复实测。
	probe bool
	// needs 返回这次必须由管理员在确认窗里填的机密参数（按协议等条件才需要的）。
	needs func(args map[string]any) []string
	// secrets 返回这次用得上的机密参数：其余的不在确认窗里出现（如直连节点不问代理密码）。不给时全部出现。
	secrets func(args map[string]any) []string
	// noUndo 表示这项修改没有可靠的撤回办法（如重新分配会换新的订阅地址）。
	noUndo bool
	title  func(ctx context.Context, s *Server, p *planCtx, args map[string]any) string
}

// keys 生成从参数取路由参数的 path：keys("gate_id", "id") 表示参数 gate_id 填进路由的 :id。
func keys(pairs ...string) func(context.Context, *Server, map[string]any) (gin.Params, error) {
	return func(_ context.Context, _ *Server, args map[string]any) (gin.Params, error) {
		var out gin.Params
		for i := 0; i+1 < len(pairs); i += 2 {
			out = append(out, gin.Param{Key: pairs[i+1], Value: itoa(numberOf(args[pairs[i]]))})
		}
		return out, nil
	}
}

// reqBody 是给处理函数的请求体。
func (o *opSpec) reqBody(args map[string]any) map[string]any {
	if o.body != nil {
		return o.body(args)
	}
	out := map[string]any{}
	for k, v := range args {
		if !containsStr(o.pathKeys, k) {
			out[k] = v
		}
	}
	return out
}

type aliasRef struct {
	Key   string
	Alias string
	Kind  string
}

// stepAliasRefs 提取步骤参数中全部 "$名字" / "node:$名字" / "chain:$名字" 依赖引用。
func stepAliasRefs(params []Param, args map[string]any) []aliasRef {
	var out []aliasRef
	add := func(key, alias, kind string) {
		if alias != "" {
			out = append(out, aliasRef{Key: key, Alias: alias, Kind: kind})
		}
	}
	for _, pa := range params {
		v, exists := args[pa.Key]
		if !exists || v == nil {
			continue
		}
		switch pa.Kind {
		case "ref":
			if str, ok := v.(string); ok {
				if alias, isRef := strings.CutPrefix(strings.TrimSpace(str), "$"); isRef {
					add(pa.Key, alias, pa.Ref)
				}
			}
		case "refs":
			if list, ok := v.([]any); ok {
				for _, item := range list {
					if str, ok := item.(string); ok {
						if alias, isRef := strings.CutPrefix(strings.TrimSpace(str), "$"); isRef {
							add(pa.Key, alias, pa.Ref)
						}
					}
				}
			}
		case "string":
			str, ok := v.(string)
			if !ok {
				continue
			}
			if pa.TagRef {
				if alias, isRef := strings.CutPrefix(strings.TrimSpace(str), "$"); isRef {
					add(pa.Key, alias, "exit")
				}
			} else if pa.MemberRefs {
				for _, tok := range strings.Split(str, ",") {
					tok = strings.TrimSpace(tok)
					if alias, isRef := strings.CutPrefix(tok, "node:$"); isRef {
						add(pa.Key, alias, "node")
					} else if alias, isRef := strings.CutPrefix(tok, "chain:$"); isRef {
						add(pa.Key, alias, "chain")
					}
				}
			}
		}
	}
	return out
}

// pendingRefs 是引用了前面步骤新建对象（"$名字"）的参数：这些对象确认时才存在。
func pendingRefs(params []Param, args map[string]any) []string {
	var out []string
	for _, ref := range stepAliasRefs(params, args) {
		if !containsStr(out, ref.Key) {
			out = append(out, ref.Key)
		}
	}
	return out
}

// resolveStepArgs 统一解析参数里的 "$名字" / "node:$名字" / "chain:$名字"；
// 存在未定义或尚未创建的别名时明确报错，绝不透传原始 "$..." 字符串。
func resolveStepArgs(x *execCtx, params []Param, args map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	lookupID := func(alias string) (int, error) {
		if x == nil || x.created == nil {
			return 0, fmt.Errorf("引用了未定义别名 $%s", alias)
		}
		id, ok := x.created[alias]
		if !ok {
			return 0, fmt.Errorf("引用了未定义别名 $%s", alias)
		}
		return id, nil
	}
	sub := func(v any) (any, error) {
		if s, ok := v.(string); ok {
			if alias, isRef := strings.CutPrefix(strings.TrimSpace(s), "$"); isRef {
				id, err := lookupID(alias)
				if err != nil {
					return nil, err
				}
				return float64(id), nil
			}
		}
		return v, nil
	}
	for _, pa := range params {
		switch v := out[pa.Key]; pa.Kind {
		case "ref":
			nv, err := sub(v)
			if err != nil {
				return nil, fmt.Errorf("参数 %s：%w", pa.Key, err)
			}
			out[pa.Key] = nv
		case "string":
			str, ok := v.(string)
			if !ok {
				continue
			}
			if pa.TagRef {
				if alias, isRef := strings.CutPrefix(strings.TrimSpace(str), "$"); isRef {
					if x == nil || x.tags == nil {
						return nil, fmt.Errorf("参数 %s：引用了未定义别名 $%s", pa.Key, alias)
					}
					tag, ok := x.tags[alias]
					if !ok {
						return nil, fmt.Errorf("参数 %s：引用了未定义别名 $%s", pa.Key, alias)
					}
					out[pa.Key] = tag
				}
			} else if pa.MemberRefs {
				parts := strings.Split(str, ",")
				for i, part := range parts {
					tok := strings.TrimSpace(part)
					if alias, has := strings.CutPrefix(tok, "node:$"); has {
						id, err := lookupID(alias)
						if err != nil {
							return nil, fmt.Errorf("参数 %s：%w", pa.Key, err)
						}
						parts[i] = "node:" + itoa(id)
					} else if alias, has := strings.CutPrefix(tok, "chain:$"); has {
						id, err := lookupID(alias)
						if err != nil {
							return nil, fmt.Errorf("参数 %s：%w", pa.Key, err)
						}
						parts[i] = "chain:" + itoa(id)
					}
				}
				out[pa.Key] = strings.Join(parts, ",")
			}
		case "refs":
			if list, ok := v.([]any); ok {
				ids := make([]any, len(list))
				for i, item := range list {
					nv, err := sub(item)
					if err != nil {
						return nil, fmt.Errorf("参数 %s：%w", pa.Key, err)
					}
					ids[i] = nv
				}
				out[pa.Key] = ids
			}
		}
	}
	return out, nil
}

func paramByKey(params []Param, key string) (Param, bool) {
	for _, pa := range params {
		if pa.Key == key {
			return pa, true
		}
	}
	return Param{}, false
}

// missingSecrets 是这次需要、还没填的机密参数（中文名）。
func missingSecrets(c Capability, args map[string]any) []string {
	var keys []string
	for _, pa := range c.Params {
		if pa.Secret && pa.Required {
			keys = append(keys, pa.Key)
		}
	}
	if c.op.needs != nil {
		keys = append(keys, c.op.needs(args)...)
	}
	var out []string
	for _, k := range keys {
		if v, _ := args[k].(string); strings.TrimSpace(v) == "" {
			if pa, ok := paramByKey(c.Params, k); ok && !containsStr(out, pa.Label) {
				out = append(out, pa.Label)
			}
		}
	}
	return out
}

// relevantSecrets 去掉这次用不上的机密字段，并把必须填的标为必填（确认窗据此提示）。
func relevantSecrets(c Capability, args map[string]any, missing []string, fields []StepField) []StepField {
	var keep []string
	if c.op.secrets != nil {
		keep = c.op.secrets(args)
	}
	out := fields[:0]
	for _, f := range fields {
		if f.Secret && c.op.secrets != nil && !containsStr(keep, f.Key) {
			continue
		}
		if f.Secret && containsStr(missing, f.Label) {
			f.Required = true
		}
		out = append(out, f)
	}
	return out
}

func (s *Server) opTitle(ctx context.Context, p *planCtx, c Capability, args map[string]any) string {
	if c.op.title != nil {
		return c.op.title(ctx, s, p, args)
	}
	if c.op.self != "" {
		if pa, ok := paramByKey(c.Params, c.op.self); ok {
			if name, err := s.refName(ctx, p, pa.Ref, args[c.op.self]); err == nil {
				return c.Title + " " + name
			}
		}
	}
	for _, k := range []string{"name", "tag", "version"} {
		if v, _ := args[k].(string); v != "" {
			return c.Title + " " + v
		}
	}
	return c.Title
}

func merged(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

func mergeFullArgs(capName string, before, args map[string]any) map[string]any {
	eff := merged(before, args)
	if capName == "exit.update" {
		if pm, _ := args["pin_mode"].(string); strings.TrimSpace(pm) == "unrestricted" {
			if _, hasGate := args["pinned_gate_id"]; !hasGate {
				eff["pinned_gate_id"] = nil
			}
		}
	}
	return eff
}

// planOp 是声明式能力的试运行：显示改前 / 改后，调用处理函数的试运行，记下系统定下的值。
func planOp(c Capability) func(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	return func(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
		o := c.op
		st.Title = s.opTitle(ctx, p, c, st.Args)
		pending := pendingRefs(c.Params, st.Args)
		var before map[string]any
		if o.load != nil && !containsStr(pending, o.self) {
			var err error
			if before, err = o.load(ctx, s, st.Args); err != nil {
				return err
			}
		}
		if o.kind == "update" && before != nil {
			changed := false
			for i := range st.Fields {
				f := &st.Fields[i]
				if f.Key == o.self || containsStr(o.pathKeys, f.Key) {
					continue
				}
				v, given := st.Args[f.Key]
				switch {
				case f.Secret:
					f.Before = s.display(ctx, p, f.Param, before[f.Key])
					if given && v != "" {
						f.Changed = true
					} else {
						f.Display = "不改"
					}
				case f.Kind == "text":
					old, _ := before[f.Key].(string)
					f.Changed = v != old
				default:
					if b, ok := before[f.Key]; ok {
						f.Before = s.display(ctx, p, f.Param, b)
						f.Changed = f.Before != f.Display
					} else {
						f.Changed = true
					}
				}
				changed = changed || f.Changed
			}
			if !changed {
				return errors.New("草稿与现在的设置相同")
			}
		}
		for _, pa := range c.Params {
			if after, ok := st.Args[pa.Key].(string); ok && pa.Kind == "text" {
				old, _ := before[pa.Key].(string)
				st.Diff = diffLines(old, after)
			}
		}
		eff := st.Args
		if o.full && before != nil {
			eff = mergeFullArgs(c.Name, before, st.Args)
		}
		missing := missingSecrets(c, eff)
		st.Fields = relevantSecrets(c, eff, missing, st.Fields)
		if len(pending) > 0 || len(missing) > 0 {
			st.Tested, st.Checked, st.Result = "", nil, nil
			if len(missing) > 0 {
				if p.confirm {
					return fmt.Errorf("请在确认窗里填写「%s」", strings.Join(missing, "」「"))
				}
				st.Preview = append(st.Preview, "「"+strings.Join(missing, "」「")+"」不经过 dsh，请在这里直接填写；确认时再试运行")
			}
			if len(pending) > 0 {
				st.Preview = append(st.Preview, "引用了前面步骤新建的对象：确认时按顺序试运行并执行，任一步不通过整份草稿撤回")
			}
			return nil
		}
		request := func(args map[string]any) (params gin.Params, q url.Values, body map[string]any, h string, err error) {
			if params, err = o.path(ctx, s, args); err != nil {
				return
			}
			if o.query != nil {
				q = o.query(args)
			}
			body = o.reqBody(args)
			h, err = settingsHash(map[string]any{"path": params, "query": q, "body": body})
			return
		}
		params, q, body, h, err := request(eff)
		if err != nil {
			return err
		}
		if h != st.Tested {
			actor, err := s.systemActor(ctx)
			if err != nil {
				return err
			}
			code, out := call(actor, o.handler(s), o.method, params, q, body, true)
			if code >= 300 {
				return handlerError(code, out)
			}
			raw, ok := out["dry_run"]
			if !ok {
				return fmt.Errorf("%s 还没有接入试运行，不能作为草稿提交", c.Name)
			}
			var r dryResult
			b, err := json.Marshal(raw)
			if err != nil {
				return fmt.Errorf("编码试运行结果失败：%w", err)
			}
			if err := json.Unmarshal(b, &r); err != nil {
				return fmt.Errorf("解码试运行结果失败：%w", err)
			}
			pinned := false
			for k, v := range r.Pin {
				if _, given := st.Args[k]; !given {
					if _, known := paramByKey(c.Params, k); known {
						st.Args[k], pinned = v, true
					}
				}
			}
			if pinned {
				if eff = st.Args; o.full && before != nil {
					eff = mergeFullArgs(c.Name, before, st.Args)
				}
				st.Fields = relevantSecrets(c, eff, missing, s.fields(ctx, p, c.Params, st.Args))
				if _, _, _, h, err = request(eff); err != nil {
					return err
				}
			}
			st.Result, st.Checked, st.Tested = r.Result, r.Preview, h
		}
		st.Preview = append(st.Preview, st.Checked...)
		return nil
	}
}

// execOp 以点确认的管理员身份调用处理函数，返回撤回函数。
func execOp(c Capability) func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	return func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
		o := c.op
		args, err := resolveStepArgs(x, c.Params, st.Args)
		if err != nil {
			return nil, err
		}
		var before map[string]any
		if o.load != nil {
			var err error
			if before, err = o.load(ctx, s, args); err != nil {
				return nil, err
			}
		}
		eff := args
		if o.full && before != nil {
			eff = mergeFullArgs(c.Name, before, args)
		}
		params, err := o.path(ctx, s, eff)
		if err != nil {
			return nil, err
		}
		body := o.reqBody(eff)
		if o.probe && st.Tested != "" {
			body["skip_probe"] = true // 试运行时已经实测通过
		}
		var q url.Values
		if o.query != nil {
			q = o.query(eff)
		}
		code, out := call(x.actor, o.handler(s), o.method, params, q, body, false)
		if code >= 300 {
			return nil, handlerError(code, out)
		}
		if pending, ok := out["pending"].(map[string]any); ok {
			cancelCandidate := func(context.Context) error {
				id, _ := pending["id"].(string)
				code, result := call(x.actor, s.discardPendingExit, "DELETE", pathOf("candidate", id), nil, map[string]any{"revision": pending["revision"]}, false)
				if code >= 300 {
					return handlerError(code, result)
				}
				return nil
			}
			if st.As != "" {
				if err := cancelCandidate(ctx); err != nil {
					return nil, fmt.Errorf("新资源尚未验证通过，回收候选失败：%w", err)
				}
				return nil, errors.New("新资源尚未验证通过，无法供后续步骤引用；本次候选已放弃，请单独提交出口草稿")
			}
			x.outputs = append(x.outputs, map[string]any{"pending_exit": modelSafe(pending)})
			return cancelCandidate, nil
		}
		x.touched(c, args, params, numberOf(out["id"]))
		if o.kind == "create" {
			id := numberOf(out["id"])
			if st.As != "" {
				x.created[st.As] = id
				if o.idKey == "exit_id" {
					x.tags[st.As] = "exit-" + itoa(id)
				}
			}
			del, ok := findOpCap(o.undo)
			if !ok || id == 0 {
				return nil, nil
			}
			return func(ctx context.Context) error {
				undoArgs := merged(args, map[string]any{o.idKey: float64(id)})
				p, err := del.op.path(ctx, s, undoArgs)
				if err != nil {
					return err
				}
				if err := s.refreshProxyUndoRevision(ctx, c.Name, undoArgs); err != nil {
					return err
				}
				if code, out := call(x.actor, del.op.handler(s), del.op.method, p, nil, del.op.reqBody(undoArgs), false); code >= 300 {
					return handlerError(code, out)
				}
				return nil
			}, nil
		}
		if o.kind != "update" || o.noUndo || before == nil {
			return nil, nil
		}
		// 撤回：改过的字段写回改前的值（整体覆盖的处理函数写回全部字段）。
		prev := map[string]any{}
		for k, v := range before {
			if _, given := args[k]; o.full || given {
				prev[k] = v
			}
		}
		if c.Name == "profile.update" {
			for _, key := range []string{"members", "source_ids", "node_ids", "all_sources"} {
				if _, given := args[key]; given {
					delete(prev, "source_ids")
					delete(prev, "node_ids")
					prev["all_sources"] = before["all_sources"]
					prev["members"] = before["members"]
					if before["all_sources"] == true {
						prev["members"] = nil
					}
					break
				}
			}
		}
		ub := o.reqBody(prev)
		if o.probe {
			ub["skip_probe"] = true
		}
		return func(ctx context.Context) error {
			prev["user_id"] = args["user_id"]
			if err := s.refreshProxyUndoRevision(ctx, c.Name, prev); err != nil {
				return err
			}
			ub = o.reqBody(prev)
			if code, out := call(x.actor, o.handler(s), o.method, params, nil, ub, false); code >= 300 {
				return handlerError(code, out)
			}
			return nil
		}, nil
	}
}

// touched 记下这一步改动的节点与 VPS，确认后据此显示它们实际跑起来没有。
func (x *execCtx) touched(c Capability, args map[string]any, params gin.Params, id int) {
	switch {
	case c.Object == "node" && c.op != nil && c.op.kind == "create" && id > 0:
		x.nodes = append(x.nodes, id)
	case c.Object == "node" && numberOf(args["node_id"]) > 0 && c.op != nil && c.op.kind != "delete":
		x.nodes = append(x.nodes, numberOf(args["node_id"]))
	}
	gate := numberOf(args["gate_id"])
	if v, err := strconv.Atoi(params.ByName("id")); err == nil && (c.Object == "exit" || c.Object == "route") {
		gate = v
	}
	if gate > 0 && !containsInt(x.gates, gate) {
		x.gates = append(x.gates, gate)
	}
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func findOpCap(name string) (Capability, bool) {
	for _, c := range opDraftCaps {
		if c.Name == name {
			return c, true
		}
	}
	return Capability{}, false
}

func init() {
	for i := range opDraftCaps {
		opDraftCaps[i].plan, opDraftCaps[i].exec = planOp(opDraftCaps[i]), execOp(opDraftCaps[i])
	}
}

// —— 只读能力的通用部分 ——

// readVia 以只读方式调用手动操作的处理函数（GET 或实测类），结果去掉机密后交给模型。
type modelReadKey struct{}

func (s *Server) readVia(ctx context.Context, handler gin.HandlerFunc, method string, params gin.Params, q url.Values, body any) (any, error) {
	actor, err := s.systemActor(context.WithValue(ctx, modelReadKey{}, true))
	if err != nil {
		return nil, err
	}
	code, out := call(actor, handler, method, params, q, body, false)
	if code >= 300 {
		err := handlerError(code, out)
		if e, ok := out["error"].(map[string]any); ok && e["result"] != nil {
			b, marshalErr := json.Marshal(modelSafe(e["result"]))
			if marshalErr != nil { // json-err-tolerated: fall back to returning primary handler error without detail suffix
				slog.WarnContext(ctx, "encode capability error result failed", "err", sanitizeReasonError(marshalErr))
				return nil, err
			}
			return nil, fmt.Errorf("%v；结果：%s", err, b)
		}
		return nil, err
	}
	return modelSafe(out), nil
}

// modelSafe 去掉发给模型的数据里的机密：按字段名识别的密码、密钥、令牌、UUID 换成 <redacted>，
// 地址类字段（订阅地址、节点链接）只留协议与主机。
func modelSafe(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			lk := strings.ToLower(k)
			switch lk {
			case "billing_note", "provider_name", "provider_url", "renewal_cycle", "renewal_amount_minor", "renewal_currency":
				continue
			}
			switch {
			case (ai.IsSecret(k) || strings.HasSuffix(lk, "_key") || lk == "key_pem") && !isBool(item):
				if item != nil && item != "" {
					out[k] = "<redacted>"
				} else {
					out[k] = item
				}
			case lk == "url" || lk == "link" || lk == "uri" || strings.HasSuffix(lk, "_url") || strings.HasSuffix(lk, "_link"):
				if str, ok := item.(string); ok {
					out[k] = maskURL(str)
				} else {
					out[k] = modelSafe(item)
				}
			default:
				out[k] = modelSafe(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = modelSafe(item)
		}
		return out
	case string:
		return redactText(t)
	}
	return v
}

// 字段名识别不到的机密：日志、错误、外部文本里夹带的凭据。凭据 UUID 只用作节点密码，对象编号都是整数或十六进制，不会误伤。
var (
	secretPEM   = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)
	secretUUID  = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	secretLink  = regexp.MustCompile(`(?i)\b(vless|vmess|trojan|ss|ssr|hysteria2|hy2|tuic|socks5?|https?|anytls|wireguard|wg)://[^\s"'<>]+`)
	secretPair  = regexp.MustCompile(`(?i)\b(password|passwd|pass|token|secret|private[_-]?key|psk|uuid|auth)\s*[=:]\s*("[^"]*"|'[^']*'|[^\s,;&"']+)`)
	secretSubID = regexp.MustCompile(`/sub/[A-Za-z0-9_-]{16,}`)
)

func redactText(s string) string {
	if len(s) < 8 {
		return s
	}
	s = secretPEM.ReplaceAllString(s, "<redacted>")
	s = secretLink.ReplaceAllStringFunc(s, maskURL)
	s = secretSubID.ReplaceAllString(s, "/sub/<redacted>")
	s = secretPair.ReplaceAllString(s, "$1=<redacted>")
	return secretUUID.ReplaceAllString(s, "<redacted>")
}

func isBool(v any) bool { _, ok := v.(bool); return ok }

// maskURL 只留协议与主机（订阅地址的路径和查询里常带令牌，节点链接的用户名就是密码）。
func maskURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Hostname() == "" || !strings.Contains(u.Hostname(), ".") && !strings.Contains(u.Hostname(), ":") {
		return "<redacted>"
	}
	return u.Scheme + "://" + u.Hostname() + "/<redacted>"
}

// withoutSecrets 是写进审计的参数：机密参数只记已填 / 未填。
func withoutSecrets(params []Param, args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		if pa, ok := paramByKey(params, k); ok && pa.Secret {
			if v != nil && v != "" {
				v = "已填"
			}
		}
		out[k] = v
	}
	return out
}

// toModel 把结构体（视图）转成 map 再去掉机密。
func toModel(v any) any {
	b, err := json.Marshal(v)
	if err != nil { // json-err-tolerated: preserves nil-on-error contract asserted by TestCenterJSONErrors/capability_ops_toModel and logs WARN
		slog.Warn("encode value for model view failed", "err", sanitizeReasonError(err))
		return nil
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil { // json-err-tolerated: preserves nil-on-error contract for model view conversion and logs WARN
		slog.Warn("decode value for model view failed", "err", sanitizeReasonError(err))
		return nil
	}
	return modelSafe(out)
}

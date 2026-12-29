package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
)

// exitDisplayName 生成脱敏、可读的出口展示名：优先备注，其次直接出站/拦截与地区摘要，再次非敏感类型+地址；
// 绝不返回原始内部 Tag（如 exit-12）或密码、令牌、节点链接原文。
func (s *Server) exitDisplayName(ctx context.Context, o *ent.Exit) string {
	if o == nil {
		return "未知出口"
	}
	if remark := strings.TrimSpace(o.Remark); remark != "" {
		return remark
	}
	switch string(o.Kind) {
	case "freedom":
		return "直接出站"
	case "blackhole":
		return "拦截"
	}
	summary := s.exitSummary(ctx, o, "")
	if name := strings.TrimSpace(summary.Name); name != "" && name != "地区未知" {
		return name
	}
	switch string(o.Kind) {
	case "socks5", "http", "https":
		kindLabel := strings.ToUpper(string(o.Kind))
		if addr := strings.TrimSpace(o.Address); addr != "" {
			if o.Port > 0 {
				return kindLabel + " " + net.JoinHostPort(addr, itoa(o.Port))
			}
			return kindLabel + " " + addr
		}
		return kindLabel + " 代理"
	case "node":
		if o.ExitNodeID != nil {
			if tn, err := s.Store.Ent.Node.Get(ctx, *o.ExitNodeID); err == nil && strings.TrimSpace(tn.Name) != "" {
				return "节点出口 · " + strings.TrimSpace(tn.Name)
			}
		}
		return "节点出口"
	case "source":
		return "订阅源出口"
	case "link":
		return "代理节点"
	}
	return firstNonEmpty(string(o.Kind), "未命名出口")
}

var objectNames = map[string]string{"account_plan": "套餐", "user": "用户", "node": "节点", "gate": "VPS", "gate_or_archive": "VPS", "link": "链接", "event": "安全事件", "edge_pool": "优选入口池",
	"exit": "出口", "route": "分流规则", "source": "订阅源", "profile": "订阅组", "template": "规则模板", "manual": "手动节点", "cert": "证书"}

// listTools 是查各类对象编号的只读工具，写进参数说明与报错里。
var listTools = map[string]string{"account_plan": "list_account_plans", "user": "list_users", "node": "list_nodes", "gate": "list_gates", "gate_or_archive": "list_gates", "link": "get_user", "event": "list_security_events", "edge_pool": "edge_pools",
	"exit": "list_exits", "route": "list_routes", "source": "list_sources", "profile": "list_profiles", "template": "list_templates",
	"manual": "list_manual_nodes", "cert": "list_certs"}

func listHint(kind string) string {
	if t := listTools[kind]; t != "" {
		return "，见 " + t
	}
	return ""
}

// display 把参数值写成给人看的文本：单位、枚举显示名、引用名称；密码类只标已填 / 未填。
func (s *Server) display(ctx context.Context, p *planCtx, pa Param, v any) string {
	if v == nil {
		return "（不填）"
	}
	if pa.Secret {
		if str, _ := v.(string); str != "" {
			return "已填"
		}
		return "未填"
	}
	if str, _ := v.(string); pa.TagRef && strings.HasPrefix(str, "$") {
		return firstNonEmpty(p.names[str[1:]], str)
	}
	if str, _ := v.(string); pa.MemberRefs {
		parts := strings.Split(str, ",")
		for i, part := range parts {
			tok := strings.TrimSpace(part)
			if alias, isRef := strings.CutPrefix(tok, "node:$"); isRef {
				parts[i] = firstNonEmpty(p.names[alias], tok)
			} else if alias, isRef := strings.CutPrefix(tok, "chain:$"); isRef {
				parts[i] = firstNonEmpty(p.names[alias], tok)
			}
		}
		return strings.Join(parts, "、")
	}
	switch pa.Kind {
	case "text":
		str, _ := v.(string)
		return fmt.Sprintf("%d 行（内容见下方差异）", strings.Count(strings.TrimRight(str, "\n"), "\n")+1)
	case "bool":
		if v == true {
			return "是"
		}
		return "否"
	case "gb":
		if n, _ := v.(float64); n > 0 {
			return fmt.Sprintf("%g GB", n)
		}
		return "不限"
	case "days":
		if n, _ := v.(float64); n > 0 {
			return fmt.Sprintf("%g 天后到期", n)
		}
		return "不到期"
	case "enum":
		for _, o := range pa.Options {
			if o[0] == v {
				return o[1]
			}
		}
	case "ref":
		return s.displayRefName(ctx, p, pa.Ref, v, "")
	case "refs":
		list, _ := v.([]any)
		names := make([]string, 0, len(list))
		for _, item := range list {
			names = append(names, s.displayRefName(ctx, p, pa.Ref, item, ""))
		}
		if len(names) == 0 {
			return "无"
		}
		return strings.Join(names, "、")
	case "members":
		b, err := json.Marshal(v)
		if err != nil { // json-err-tolerated: display formatter returns explicit 未知 when members field cannot encode
			slog.WarnContext(ctx, "encode capability members field failed", "err", sanitizeReasonError(err))
			return "未知"
		}
		var members []struct {
			Kind string `json:"kind"`
			ID   int    `json:"id"`
		}
		if err := json.Unmarshal(b, &members); err != nil { // json-err-tolerated: display formatter returns explicit 未知 when members field cannot decode
			slog.WarnContext(ctx, "decode capability members field failed", "err", sanitizeReasonError(err))
			return "未知"
		}
		var names []string
		for _, m := range members {
			ref := map[string]string{"source": "source", "node": "manual", "profile": "profile"}[m.Kind]
			if ref == "" {
				slog.WarnContext(ctx, "unknown capability member kind", "kind", m.Kind, "id", m.ID)
				names = append(names, fmt.Sprintf("未知引用（%s #%d）", firstNonEmpty(m.Kind, "空"), m.ID))
				continue
			}
			names = append(names, s.displayRefName(ctx, p, ref, float64(m.ID), fmt.Sprintf("%s #%d", m.Kind, m.ID)))
		}
		if len(names) == 0 {
			return "无"
		}
		return strings.Join(names, " → ")
	case "object":
		b, err := json.Marshal(v)
		if err != nil { // json-err-tolerated: display formatter returns explicit 未知 when object field cannot encode
			slog.WarnContext(ctx, "encode capability object field failed", "err", sanitizeReasonError(err))
			return "未知"
		}
		return string(b)
	}
	if pa.Unit != "" {
		return fmt.Sprint(v) + " " + pa.Unit
	}
	return fmt.Sprint(v)
}

// fields 生成确认窗的字段：所有给了值的参数，按目录顺序。
func (s *Server) displayRefName(ctx context.Context, p *planCtx, kind string, v any, label string) string {
	name, err := s.refName(ctx, p, kind, v)
	if err != nil {
		slog.WarnContext(ctx, "resolve capability reference name failed", "kind", kind, "ref", label, "err", sanitizeReasonError(err))
		if label != "" {
			return "未知引用（" + label + "）"
		}
		return "未知引用"
	}
	return name
}

func (s *Server) fields(ctx context.Context, p *planCtx, params []Param, args map[string]any) []StepField {
	out := []StepField{}
	for _, pa := range params {
		v, ok := args[pa.Key]
		if !ok && !pa.Secret {
			continue
		}
		// 机密参数总是列出来，由管理员在确认窗里填；值不回传给页面，只标已填 / 未填。
		f := StepField{Param: pa, Value: v, Display: s.display(ctx, p, pa, v)}
		if pa.Secret {
			f.Value = nil
			if !ok || v == nil || v == "" {
				f.Display = "未填"
			}
		}
		out = append(out, f)
	}
	return out
}

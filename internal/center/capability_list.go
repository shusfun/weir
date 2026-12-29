package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	entnode "github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/ruletemplate"
	"github.com/shusfun/weir/internal/store/ent/subnode"
	"github.com/shusfun/weir/internal/store/ent/subprofile"
	"github.com/shusfun/weir/internal/store/ent/subsource"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

// 声明式登记的能力：草稿能力对应手动操作的处理函数（通用逻辑见 capability_ops.go），
// 只读能力返回去掉机密的状态。参数的中文名、单位与提示尽量与控制台表单一致。

func noPath(context.Context, *Server, map[string]any) (gin.Params, error) { return nil, nil }

// pick 从参数里取给了的字段作请求体。
func pick(args map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := args[k]; ok {
			out[k] = v
		}
	}
	return out
}

func idList[T ~int](ids []T) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, float64(id))
	}
	return out
}

func refOrNil(id *int) any {
	if id == nil {
		return nil
	}
	return float64(*id)
}

func pathOf(pairs ...string) gin.Params {
	var out gin.Params
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, gin.Param{Key: pairs[i], Value: pairs[i+1]})
	}
	return out
}

// —— 节点 ——

var nodeCreateParams = []Param{
	{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true},
	{Key: "role", Label: "节点角色", Kind: "enum", Options: [][2]string{{"client", "面向客户端入站"}, {"relay", "隐藏落地节点（不开放公网入站，只接内部 UoT）"}}},
	{Key: "preset", Label: "协议方案", Kind: "string", Hint: "面向客户端节点必填，方案编号见 list_presets（如 vless-reality、hysteria2、ss2022）；relay 中转节点留空"},
	{Key: "name", Label: "节点名称", Kind: "string", Hint: "不填时用「VPS 名 + 方案名」（中转节点为「VPS 名 中转」）"},
	{Key: "port", Label: "端口", Kind: "int", Min: num(1024), Max: num(65535), Hint: "不填时自动分配（REALITY 优先 443）；先用 check_port 确认没被占用"},
	{Key: "reality_target", Label: "伪装目标", Kind: "string", Hint: "只用于 REALITY 方案，如 www.microsoft.com；不填时由目标 VPS 用 DoH 解析内置候选，再取 TLS 1.3、h2 且握手最快的。DoH 失败不算合适"},
	{Key: "cert_id", Label: "证书", Kind: "ref", Ref: "cert", Hint: "只用于需要证书的方案；不填时由中心为这台 VPS 准备"},
	{Key: "settings", Label: "高级参数", Kind: "object", Hint: "只能改方案 fields 里列出的字段"},
	{Key: "chain_kind", Label: "出口", Kind: "enum", Options: [][2]string{{"none", "直接出去"}, {"node", "经另一台 VPS 上的节点"}, {"source", "经订阅源里的节点"},
		{"socks5", "经 SOCKS5 代理"}, {"http", "经 HTTP 代理"}, {"https", "经 HTTPS 代理"}, {"link", "经节点链接"}},
		Hint: "这个节点的全部流量从这里出去；要按网站分流才用 exit.create 加 route.create"},
	{Key: "chain_remark", Label: "出口备注", Kind: "string", Hint: "会显示在订阅节点名里"},
	{Key: "exit_id", Label: "已有出口", Kind: "ref", Ref: "exit"},
	{Key: "chain_address", Label: "代理地址", Kind: "string", Hint: "代理类出口填写，只能是公网地址"},
	{Key: "chain_port", Label: "代理端口", Kind: "int", Min: num(1), Max: num(65535)},
	{Key: "chain_username", Label: "代理用户名", Kind: "string"},
	{Key: "chain_password", Label: "代理密码", Kind: "string", Secret: true, Hint: "由管理员在确认窗里填，草稿里留空"},
	{Key: "chain_link", Label: "出口节点链接", Kind: "string", Secret: true, Hint: "由管理员在确认窗里粘贴，草稿里留空"},
	{Key: "chain_node_id", Label: "出口节点", Kind: "ref", Ref: "node"},
	{Key: "chain_source_id", Label: "出口订阅源", Kind: "ref", Ref: "source"},
	{Key: "chain_mode", Label: "选择方式", Kind: "enum", Options: [][2]string{{"node", "指定一个节点"}, {"filter", "按名称筛选一组，由内核自动选择"}}},
	{Key: "chain_match", Label: "节点名称或筛选", Kind: "string", Hint: "指定节点时填完整名称；筛选时填正则，如 ^HK"},
	{Key: "edge_mode", Label: "优选模式", Kind: "enum", Options: [][2]string{{"off", "关闭优选"}, {"edge", "仅走优选"}, {"edge+direct", "优选并保留直连"}}},
	{Key: "edge_pool_id", Label: "优选入口池", Kind: "ref", Ref: "edge_pool"},
}

func nodeCreateBody(args map[string]any) map[string]any {
	body := pick(args, "gate_id", "role", "preset", "name", "port", "reality_target", "cert_id", "settings", "exit_id", "edge_mode", "edge_pool_id")
	switch kind, _ := args["chain_kind"].(string); kind {
	case "node":
		body["exit"] = map[string]any{"kind": "node", "node_id": args["chain_node_id"]}
	case "source":
		body["exit"] = map[string]any{"kind": "source", "source_id": args["chain_source_id"], "mode": args["chain_mode"], "match": args["chain_match"]}
	case "socks5", "http", "https":
		body["exit"] = map[string]any{"kind": kind, "address": args["chain_address"], "port": args["chain_port"], "username": args["chain_username"], "password": args["chain_password"]}
	case "link":
		body["exit"] = map[string]any{"kind": kind, "link": args["chain_link"]}
	}
	if v, ok := body["exit"].(map[string]any); ok {
		v["remark"] = args["chain_remark"]
	}
	return body
}

func nodeCreateSecrets(args map[string]any) []string {
	switch args["chain_kind"] {
	case "socks5", "http", "https":
		return []string{"chain_password"}
	case "link":
		return []string{"chain_link"}
	}
	return nil
}

func exitSecrets(args map[string]any) []string {
	switch args["kind"] {
	case "socks5", "http", "https":
		return []string{"password"}
	case "link":
		return []string{"link"}
	}
	return nil
}

// nodeCreateNeeds：代理出口有用户名就必须有密码，节点链接必填；没填的出口实测不了，保存下来也连不上。
func nodeCreateNeeds(args map[string]any) []string {
	switch args["chain_kind"] {
	case "socks5", "http", "https":
		if user, _ := args["chain_username"].(string); strings.TrimSpace(user) != "" {
			return []string{"chain_password"}
		}
	case "link":
		return []string{"chain_link"}
	}
	return nil
}

func nodeCreateTitle(ctx context.Context, s *Server, p *planCtx, args map[string]any) string {
	gate, _ := s.refName(ctx, p, "gate", args["gate_id"])
	if role, _ := args["role"].(string); role == "relay" {
		if name, _ := args["name"].(string); name != "" {
			return fmt.Sprintf("在 %s 上新建中转节点 %s", gate, name)
		}
		return fmt.Sprintf("在 %s 上新建隐藏中转节点", gate)
	}
	preset, _ := args["preset"].(string)
	if pr, ok, err := s.findPresetByID(ctx, preset); err == nil && ok {
		preset = pr.Name
	} else if err != nil {
		slog.WarnContext(ctx, "read preset for node create title failed", "preset", preset, "err", sanitizeReasonError(err))
	}
	if name, _ := args["name"].(string); name != "" {
		return fmt.Sprintf("在 %s 上新建节点 %s（%s）", gate, name, preset)
	}
	return fmt.Sprintf("在 %s 上新建 %s 节点", gate, preset)
}

// —— VPS ——

func loadGate(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	g, err := s.Store.Ent.Gate.Get(ctx, numberOf(args["gate_id"]))
	if err != nil {
		return nil, errors.New("VPS 不存在")
	}
	pins := map[string]any{}
	for k, v := range g.KernelPins {
		pins[k] = v
	}
	out := map[string]any{"name": g.Name, "public_host": g.PublicHost, "kernel_pins": pins, "expires_at": nil}
	if g.ExpiresAt != nil {
		out["expires_at"] = g.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	return out, nil
}

// —— 出口与分流规则 ——

func exitParams(update bool) []Param {
	first := Param{Key: "remark", Label: "备注", Kind: "string"}
	if update {
		first = Param{Key: "exit_id", Label: "出口", Kind: "ref", Ref: "exit", Required: true}
	}
	ps := []Param{first,
		{Key: "kind", Label: "类型", Kind: "enum", Required: !update, Options: exitKindOptions()},
		{Key: "address", Label: "地址", Kind: "string", Hint: "代理类填写"},
		{Key: "port", Label: "端口", Kind: "int", Min: num(1), Max: num(65535)},
		{Key: "username", Label: "用户名", Kind: "string"},
		{Key: "password", Label: "密码", Kind: "string", Secret: true, Hint: "代理密码由管理员在确认窗里填，草稿里留空"},
		{Key: "link", Label: "节点链接", Kind: "string", Secret: true, Hint: "一个节点的链接，由管理员在确认窗里粘贴，草稿里留空"},
		{Key: "source_id", Label: "订阅源", Kind: "ref", Ref: "source"},
		{Key: "mode", Label: "选择方式", Kind: "enum", Options: [][2]string{{"node", "指定一个节点"}, {"filter", "按名称筛选一组，由内核自动选择"}}},
		{Key: "match", Label: "节点名称或筛选", Kind: "string", Hint: "指定节点时填完整名称；筛选时填正则，如 ^HK"},
		{Key: "node_id", Label: "目标节点", Kind: "ref", Ref: "node", Hint: "类型为 node（经另一台 VPS 上的节点）时填写，可引用同草稿新建节点（如 $relay）"},
		{Key: "pin_mode", Label: "单源绑定", Kind: "enum", Options: [][2]string{{"unrestricted", "不限制入口"}, {"pinned", "锁定单一入口 VPS"}}, Hint: "静态家宽等只允许一个来源 IP 的出口建议设为 pinned"},
		{Key: "pinned_gate_id", Label: "绑定入口 VPS", Kind: "ref", Ref: "gate", Hint: "pin_mode 为 pinned 时必填"},
		{Key: "expires_at", Label: "到期时间", Kind: "string", Hint: "仅外部出口可用，YYYY-MM-DD 或 RFC3339，空串清除"},
		{Key: "max_concurrency", Label: "建连并发上限", Kind: "int", Min: num(0), Max: num(contracts.MaxExitShaperConcurrency), Hint: "仅 SOCKS5 出口；0 表示不限制。多台入口 VPS 按近 1 小时需求分摊，每台至少 2 条"},
		{Key: "queue_ms", Label: "满额排队毫秒", Kind: "int", Min: num(contracts.MinExitShaperQueueMS), Max: num(contracts.MaxExitShaperQueueMS), Hint: "并发满且没有可驱逐的空闲连接时最多等待多久，超时直接断开"},
		{Key: "idle_evict_sec", Label: "空闲驱逐秒数", Kind: "int", Min: num(contracts.MinExitShaperIdleSec), Max: num(contracts.MaxExitShaperIdleSec), Hint: "并发满时优先关闭空闲至少这么久的 TCP 连接；UDP 不受影响"},
	}
	if update {
		ps = append(ps,
			Param{Key: "remark", Label: "备注", Kind: "string"},
			Param{Key: "enabled", Label: "启用", Kind: "bool"},
			Param{Key: "confirm_offline_switch", Label: "确认强制离线切换", Kind: "bool", Hint: "仅原绑定入口已离线/吊销且管理员明确确认时设为 true"},
		)
	}
	return ps
}

func exitNeeds(args map[string]any) []string {
	switch args["kind"] {
	case "link":
		return []string{"link"}
	case "socks5", "http", "https":
		// 有用户名就必须有密码：缺了能保存，但出口实际连不上。
		if user, _ := args["username"].(string); strings.TrimSpace(user) != "" {
			return []string{"password"}
		}
	}
	return nil
}

func exitPath(ctx context.Context, s *Server, args map[string]any) (gin.Params, error) {
	o, err := s.Store.Ent.Exit.Get(ctx, numberOf(args["exit_id"]))
	if err != nil {
		return nil, errors.New("出口不存在")
	}
	return pathOf("eid", itoa(o.ID)), nil
}

// loadExit 读出口的现值；密码与节点链接只在中心内部用于整体覆盖，给人看时只标已填 / 未填。
func loadExit(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	o, err := s.Store.Ent.Exit.Get(ctx, numberOf(args["exit_id"]))
	if err != nil {
		return nil, errors.New("出口不存在")
	}
	spec, err := s.exitSpec(o)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("编码出口配置失败：%w", err)
	}
	v := map[string]any{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("解码出口配置失败：%w", err)
	}
	v["enabled"] = o.Enabled
	v["pin_mode"] = string(o.PinMode)
	v["max_concurrency"], v["queue_ms"], v["idle_evict_sec"] = o.MaxConcurrency, o.QueueMs, o.IdleEvictSec
	v["pinned_gate_id"] = nil
	if o.PinnedGateID != nil {
		v["pinned_gate_id"] = *o.PinnedGateID
	}
	v["expires_at"] = nil
	if o.ExpiresAt != nil {
		v["expires_at"] = o.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	return v, nil
}

func routeParams(update bool) []Param {
	first := Param{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}
	if update {
		first = Param{Key: "route_id", Label: "分流规则", Kind: "ref", Ref: "route", Required: true}
	}
	ps := []Param{first,
		{Key: "exit_id", Label: "出口", Kind: "ref", Ref: "exit", Required: !update},
		{Key: "domain", Label: "域名", Kind: "string", Hint: "每行或逗号一条：domain:netflix.com、geosite:disney、full:api.example.com"},
		{Key: "ip", Label: "IP", Kind: "string", Hint: "每行或逗号一条：1.1.1.1/32、geoip:jp"},
		{Key: "node_id", Label: "只对这个节点", Kind: "ref", Ref: "node"},
		{Key: "user_id", Label: "只对这个用户", Kind: "ref", Ref: "user"},
		{Key: "priority", Label: "优先级", Kind: "int", Min: num(0), Max: num(100000), Hint: "数字越小越先匹配"},
	}
	if update {
		ps = append(ps, Param{Key: "enabled", Label: "启用", Kind: "bool"})
	}
	return ps
}

func routePath(ctx context.Context, s *Server, args map[string]any) (gin.Params, error) {
	r, err := s.Store.Ent.Route.Get(ctx, numberOf(args["route_id"]))
	if err != nil {
		return nil, errors.New("分流规则不存在")
	}
	return pathOf("id", itoa(r.GateID), "rid", itoa(r.ID)), nil
}

func loadRoute(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	r, err := s.Store.Ent.Route.Get(ctx, numberOf(args["route_id"]))
	if err != nil {
		return nil, errors.New("分流规则不存在")
	}
	return map[string]any{"exit_id": float64(r.ExitID), "domain": r.Domain, "ip": r.IP, "node_id": refOrNil(r.NodeID), "user_id": refOrNil(r.UserID),
		"priority": float64(r.Priority), "enabled": r.Enabled}, nil
}

// —— 订阅源 ——

func sourceParams(update bool) []Param {
	ps := []Param{}
	if update {
		ps = append(ps, Param{Key: "source_id", Label: "订阅源", Kind: "ref", Ref: "source", Required: true})
	}
	return append(ps,
		Param{Key: "name", Label: "名称", Kind: "string"},
		Param{Key: "url", Label: "订阅地址", Kind: "string", Secret: true, Required: !update, Hint: "订阅地址带令牌，由管理员在确认窗里粘贴，草稿里留空"},
		Param{Key: "enabled", Label: "启用", Kind: "bool"},
		Param{Key: "user_agent", Label: "User-Agent", Kind: "string", Hint: "拉取订阅时用的 UA；不填用默认"},
		Param{Key: "filter_include", Label: "只保留", Kind: "string", Hint: "每行一条，支持正则"},
		Param{Key: "filter_exclude", Label: "排除", Kind: "string", Hint: "每行一条，支持正则"},
		Param{Key: "plus_as_space", Label: "名称中的 + 视为空格", Kind: "bool"},
		Param{Key: "node_cache", Label: "拉取失败时用上次的节点", Kind: "bool"},
		Param{Key: "exclude_traffic", Label: "不计入上游流量合计", Kind: "bool"},
		Param{Key: "website", Label: "官网", Kind: "string"},
		Param{Key: "remark", Label: "备注", Kind: "string"},
	)
}

func loadSource(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	v, err := s.Store.Ent.SubSource.Get(ctx, numberOf(args["source_id"]))
	if err != nil {
		return nil, errors.New("订阅源不存在")
	}
	return map[string]any{"name": v.Name, "url": v.URL, "enabled": v.Enabled, "user_agent": v.UserAgent, "filter_include": v.FilterInclude, "filter_exclude": v.FilterExclude,
		"plus_as_space": v.PlusAsSpace, "node_cache": v.NodeCache, "exclude_traffic": v.ExcludeTraffic, "website": v.Website, "remark": v.Remark}, nil
}

func profileParams(update bool) []Param {
	ps := []Param{}
	if update {
		ps = append(ps, Param{Key: "profile_id", Label: "订阅组", Kind: "ref", Ref: "profile", Required: true})
	}
	return append(ps,
		Param{Key: "name", Label: "名称", Kind: "string", Required: !update},
		Param{Key: "enabled", Label: "启用", Kind: "bool"},
		Param{Key: "all_sources", Label: "包含全部已启用的订阅源与手动节点", Kind: "bool"},
		Param{Key: "source_ids", Label: "订阅源", Kind: "refs", Ref: "source", Hint: "按这个顺序输出"},
		Param{Key: "node_ids", Label: "手动节点", Kind: "refs", Ref: "manual"},
		Param{Key: "members", Label: "有序成员", Kind: "members", Hint: "数组，每项为 {kind:source/node/profile,id:数据库编号}；与 source_ids/node_ids 二选一，all_sources 必须为 false；嵌套最多向下三层"},
		Param{Key: "settings", Label: "输出设置", Kind: "object", Hint: "可选键：template（builtin:编号 / custom:编号，见 list_templates）、rule_level、flag_emoji、prepend_manual、manual_prefix、prepend_sources、prepend_group_name、filter_include、filter_exclude、traffic_nodes、pick（挑选条件 {regions:[地区名], max_multiplier:数字或 null, include_unlabeled_multiplier:布尔, keywords:[关键词], only_alive:布尔}，每次按最新节点重新挑选）；不给的沿用默认设置"},
		Param{Key: "expires_days", Label: "有效天数", Kind: "days", Unit: "天", Min: num(0), Max: num(3650), Hint: "从确认时起算；0 为不到期"},
	)
}

func profileBody(args map[string]any) map[string]any {
	body := pick(args, "name", "enabled", "all_sources", "source_ids", "node_ids", "settings", "members")
	if v, ok := args["expires_days"].(float64); ok {
		if v > 0 {
			body["expires_at"] = time.Now().Add(time.Duration(v*24) * time.Hour).UTC()
		} else {
			body["expires_at"] = nil
		}
	}
	return body
}

func loadProfile(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	v, err := s.Store.Ent.SubProfile.Get(ctx, numberOf(args["profile_id"]))
	if err != nil {
		return nil, errors.New("订阅组不存在")
	}
	days := float64(0)
	if v.ExpiresAt != nil {
		days = float64(int(time.Until(*v.ExpiresAt).Hours()/24 + 0.5))
	}
	settings := map[string]any{}
	for k, x := range v.Settings {
		settings[k] = x
	}
	return map[string]any{"name": v.Name, "enabled": v.Enabled, "all_sources": v.AllSources, "source_ids": idList(v.SourceIds), "node_ids": idList(v.NodeIds),
		"members": append([]contracts.SubscriptionMember{}, profileMembers(v)...), "settings": settings, "expires_days": days}, nil
}

func templateParams(update bool) []Param {
	ps := []Param{}
	if update {
		ps = append(ps, Param{Key: "template_id", Label: "规则模板", Kind: "ref", Ref: "template", Required: true})
	}
	return append(ps,
		Param{Key: "name", Label: "名称", Kind: "string", Required: !update},
		Param{Key: "format", Label: "模板格式", Kind: "enum", Required: !update, Options: [][2]string{{"ini", "INI（ACL4SSR 风格）"}, {"yaml", "YAML（Clash 规则片段）"}}},
		Param{Key: "content", Label: "内容", Kind: "text", Required: !update},
	)
}

func loadTemplate(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	v, err := s.Store.Ent.RuleTemplate.Get(ctx, numberOf(args["template_id"]))
	if err != nil {
		return nil, errors.New("规则模板不存在")
	}
	return map[string]any{"name": v.Name, "format": string(v.Format), "content": v.Content}, nil
}

func manualParams(update bool) []Param {
	ps := []Param{}
	if update {
		ps = append(ps, Param{Key: "manual_id", Label: "手动节点", Kind: "ref", Ref: "manual", Required: true})
	}
	return append(ps,
		Param{Key: "name", Label: "显示名称", Kind: "string"},
		Param{Key: "url", Label: "节点链接", Kind: "string", Secret: true, Required: !update, Hint: "节点链接里带密码，由管理员在确认窗里粘贴，草稿里留空"},
		Param{Key: "group", Label: "分组", Kind: "string"},
		Param{Key: "enabled", Label: "启用", Kind: "bool"},
	)
}

func loadManual(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	v, err := s.Store.Ent.SubNode.Get(ctx, numberOf(args["manual_id"]))
	if err != nil {
		return nil, errors.New("手动节点不存在")
	}
	return map[string]any{"name": v.Name, "url": v.URL, "group": v.Group, "enabled": v.Enabled}, nil
}

func linkPath(ctx context.Context, s *Server, args map[string]any) (gin.Params, error) {
	l, err := s.Store.Ent.Link.Get(ctx, numberOf(args["link_id"]))
	if err != nil {
		return nil, errors.New("链接不存在")
	}
	return pathOf("uid", itoa(l.UserID), "lid", itoa(l.ID)), nil
}

func loadLink(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	l, err := s.Store.Ent.Link.Get(ctx, numberOf(args["link_id"]))
	if err != nil {
		return nil, errors.New("链接不存在")
	}
	v := map[string]any{"name": l.Name, "all_nodes": l.AllNodes, "node_ids": idList(l.NodeIds), "enabled": l.Enabled, "starts_at": nil, "ends_at": nil}
	if l.StartsAt != nil {
		v["starts_at"] = l.StartsAt.Format(time.RFC3339)
	}
	if l.EndsAt != nil {
		v["ends_at"] = l.EndsAt.Format(time.RFC3339)
	}
	return v, nil
}

func h(f func(s *Server) gin.HandlerFunc) func(*Server) gin.HandlerFunc { return f }

func forceQuery(args map[string]any) url.Values {
	if args["force"] == true {
		return url.Values{"force": {"1"}}
	}
	return nil
}

var opDraftCaps = []Capability{
	{Name: "node.create", Title: "新建节点", Purpose: "在一台 VPS 上按协议方案新建节点，与手动「新建节点」同一流程：试运行校验参数、端口与安全边界，确认后保存并下发，再排队用真实内核实测。失败保留节点和端口，可调整防火墙后重试；链式出口仍须先验证通过。",
		Kind: "draft", Risk: "normal", Object: "node", Creates: true, Params: nodeCreateParams,
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.createNode }), path: noPath, body: nodeCreateBody,
			undo: "node.delete", idKey: "node_id", title: nodeCreateTitle, needs: nodeCreateNeeds, secrets: nodeCreateSecrets}},
	{Name: "node.delete", Title: "删除节点", Purpose: "删除节点及其用户凭据与分流规则；已导入客户端的这个节点随即失效。被其他节点当作出口时拒绝；被用户自建链式代理当作出口时要 force 才一并删除。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "node", Last: true,
		Params: []Param{{Key: "node_id", Label: "节点", Kind: "ref", Ref: "node", Required: true}, {Key: "force", Label: "一并删除依赖它的用户链式代理", Kind: "bool"}},
		op:     &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return s.deleteNode }), path: keys("node_id", "id"), pathKeys: []string{"node_id"}, query: forceQuery, self: "node_id"}},
	{Name: "gate.update", Title: "修改 VPS", Purpose: "修改 VPS 的名称、公网地址（客户端连接节点用；保存前检查格式与解析）、内核版本锁定或到期时间（仅改名称或到期时间不递增配置版本）。",
		Kind: "draft", Risk: "normal", Object: "gate",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}, {Key: "name", Label: "名称", Kind: "string"},
			{Key: "public_host", Label: "公网地址", Kind: "string", Hint: "域名或公网 IP，不带协议与端口"},
			{Key: "kernel_pins", Label: "内核版本锁定", Kind: "object", Hint: "如 {\"xray\": \"26.3.27\"}；不写某个内核表示跟随默认版本"},
			{Key: "expires_at", Label: "到期时间", Kind: "string", Hint: "YYYY-MM-DD 或 RFC3339，空串清除"}},
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return s.updateGate }), path: keys("gate_id", "id"), pathKeys: []string{"gate_id"}, self: "gate_id", load: loadGate}},

	{Name: "exit.create", Title: "新建出口", Purpose: "单独保存公共出口资料，不选择入口 VPS，也不要求实测通过。类型包括代理、节点链接、订阅源、另一台 VPS 和拦截；直连由系统创建。某台 VPS 引用它时才检查是否支持、是否连通。",
		Kind: "draft", Risk: "normal", Object: "exit", Creates: true, Params: exitParams(false),
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.saveExit(c, true) } }), path: noPath, body: exitBody,
			needs: exitNeeds, secrets: exitSecrets, undo: "exit.delete", idKey: "exit_id"}},
	{Name: "exit.update", Title: "修改出口", Purpose: "修改出口资料；没给的字段保持原样。标签固定；仍被启用对象引用时不能停用。只改备注不验证。连接参数变化后，每台正在使用的 VPS 验证通过才替换生效配置，失败的保留原配置并写明原因。",
		Kind: "draft", Risk: "normal", Object: "exit", Sources: []string{"dsh", "observation"}, Params: exitParams(true),
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.saveExit(c, true) } }), path: exitPath, body: exitBody, pathKeys: []string{"exit_id"},
			self: "exit_id", load: loadExit, full: true, needs: exitNeeds, secrets: exitSecrets}},
	{Name: "exit.delete", Title: "删除出口", Purpose: "删除出口；仍被节点、用户链路或分流引用时返回占用对象。系统直连不能删除。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "exit", Last: true, Params: []Param{{Key: "exit_id", Label: "出口", Kind: "ref", Ref: "exit", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.deleteExitConfirmed(c, true, true) } }), path: exitPath, pathKeys: []string{"exit_id"}, self: "exit_id"}},
	{Name: "route.create", Title: "新建分流规则", Purpose: "在一台 VPS 上新建分流规则：匹配域名或 IP 的流量走指定出口；可以只对某个节点或某个用户生效。",
		Kind: "draft", Risk: "normal", Object: "route", Creates: true, Params: routeParams(false),
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.saveRoute }), path: keys("gate_id", "id"), pathKeys: []string{"gate_id"},
			undo: "route.delete", idKey: "route_id"}},
	{Name: "route.update", Title: "修改分流规则", Purpose: "修改分流规则；没给的字段保持原样。",
		Kind: "draft", Risk: "normal", Object: "route", Params: routeParams(true),
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return s.saveRoute }), path: routePath, pathKeys: []string{"route_id"},
			self: "route_id", load: loadRoute, full: true}},
	{Name: "route.delete", Title: "删除分流规则", Purpose: "删除分流规则。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "route", Last: true, Params: []Param{{Key: "route_id", Label: "分流规则", Kind: "ref", Ref: "route", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return s.deleteRoute }), path: routePath, pathKeys: []string{"route_id"}, self: "route_id"}},

	{Name: "source.create", Title: "新建订阅源", Purpose: "新建订阅源（机场等上游订阅）。订阅地址带令牌，草稿里留空，由管理员在确认窗里粘贴；保存后可以加一步 source.refresh 拉取节点。",
		Kind: "draft", Risk: "normal", Object: "source", Creates: true, Params: sourceParams(false),
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.saveSource }), path: noPath, undo: "source.delete", idKey: "source_id"}},
	{Name: "source.update", Title: "修改订阅源", Purpose: "修改订阅源；没给的字段保持原样（订阅地址不给就不改）。",
		Kind: "draft", Risk: "normal", Object: "source", Params: sourceParams(true),
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return s.saveSource }), path: keys("source_id", "id"), pathKeys: []string{"source_id"}, self: "source_id", load: loadSource}},
	{Name: "source.delete", Title: "删除订阅源", Purpose: "删除订阅源，并从所有订阅组里移除。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "source", Last: true, Params: []Param{{Key: "source_id", Label: "订阅源", Kind: "ref", Ref: "source", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return s.deleteSource }), path: keys("source_id", "id"), pathKeys: []string{"source_id"}, self: "source_id"}},
	{Name: "source.refresh", Title: "刷新订阅源", Purpose: "立即重新拉取订阅源，更新节点缓存与用量。",
		Kind: "draft", Risk: "normal", Object: "source", Params: []Param{{Key: "source_id", Label: "订阅源", Kind: "ref", Ref: "source", Required: true}},
		op: &opSpec{kind: "action", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.refreshSource }), path: keys("source_id", "id"), pathKeys: []string{"source_id"}, self: "source_id"}},
	{Name: "profile.create", Title: "新建订阅组", Purpose: "新建订阅组：选哪些订阅源与手动节点、按什么规则模板输出。",
		Kind: "draft", Risk: "normal", Object: "profile", Creates: true, Params: profileParams(false),
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.saveProfile }), path: noPath, body: profileBody, undo: "profile.delete", idKey: "profile_id"}},
	{Name: "profile.update", Title: "修改订阅组", Purpose: "修改订阅组；没给的字段保持原样。",
		Kind: "draft", Risk: "normal", Object: "profile", Params: profileParams(true),
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return s.saveProfile }), path: keys("profile_id", "id"), pathKeys: []string{"profile_id"},
			self: "profile_id", load: loadProfile, body: profileBody}},
	{Name: "profile.delete", Title: "删除订阅组", Purpose: "删除订阅组。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "profile", Last: true, Params: []Param{{Key: "profile_id", Label: "订阅组", Kind: "ref", Ref: "profile", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return s.deleteProfile }), path: keys("profile_id", "id"), pathKeys: []string{"profile_id"}, self: "profile_id"}},
	{Name: "template.create", Title: "新建规则模板", Purpose: "新建自定义规则模板（保存前检查格式）；订阅组的 settings.template 写 custom:编号 使用它。",
		Kind: "draft", Risk: "normal", Object: "template", Creates: true, Params: templateParams(false),
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.saveTemplate }), path: noPath, undo: "template.delete", idKey: "template_id"}},
	{Name: "template.update", Title: "修改规则模板", Purpose: "修改自定义规则模板；确认窗显示与现在内容的逐行差异。",
		Kind: "draft", Risk: "normal", Object: "template", Params: templateParams(true),
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return s.saveTemplate }), path: keys("template_id", "id"), pathKeys: []string{"template_id"},
			self: "template_id", load: loadTemplate, full: true}},
	{Name: "template.delete", Title: "删除规则模板", Purpose: "删除自定义规则模板；还有订阅组或默认设置在用时拒绝。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "template", Last: true, Params: []Param{{Key: "template_id", Label: "规则模板", Kind: "ref", Ref: "template", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return s.deleteTemplate }), path: keys("template_id", "id"), pathKeys: []string{"template_id"}, self: "template_id"}},
	{Name: "manual.create", Title: "新建手动节点", Purpose: "新建手动节点（一条节点链接，给订阅组用）。链接带密码，草稿里留空，由管理员在确认窗里粘贴。",
		Kind: "draft", Risk: "normal", Object: "manual", Creates: true, Params: manualParams(false),
		op: &opSpec{kind: "create", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.saveManualNode }), path: noPath, undo: "manual.delete", idKey: "manual_id"}},
	{Name: "manual.update", Title: "修改手动节点", Purpose: "修改手动节点；没给的字段保持原样（链接不给就不改）。",
		Kind: "draft", Risk: "normal", Object: "manual", Params: manualParams(true),
		op: &opSpec{kind: "update", method: "PATCH", handler: h(func(s *Server) gin.HandlerFunc { return s.saveManualNode }), path: keys("manual_id", "id"), pathKeys: []string{"manual_id"}, self: "manual_id", load: loadManual}},
	{Name: "manual.delete", Title: "删除手动节点", Purpose: "删除手动节点，并从所有订阅组里移除。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "manual", Last: true, Params: []Param{{Key: "manual_id", Label: "手动节点", Kind: "ref", Ref: "manual", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: h(func(s *Server) gin.HandlerFunc { return s.deleteManualNode }), path: keys("manual_id", "id"), pathKeys: []string{"manual_id"}, self: "manual_id"}},

	{Name: "kernel.fetch", Title: "下载内核版本", Purpose: "开始下载一个 Xray / sing-box / mihomo 版本（按官方摘要校验，后台进行）。可选版本用 list_kernel_releases 查；这一步开始后不能撤回。",
		Kind: "draft", Risk: "normal",
		Params: []Param{{Key: "kernel", Label: "内核", Kind: "enum", Required: true, Options: [][2]string{{"xray", "Xray"}, {"sing-box", "sing-box"}, {"mihomo", "mihomo"}}},
			{Key: "version", Label: "版本", Kind: "string", Required: true, Hint: "如 26.3.27，不带 v"}},
		op: &opSpec{kind: "action", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.fetchKernel }), pathKeys: []string{"kernel"},
			path: func(_ context.Context, _ *Server, args map[string]any) (gin.Params, error) {
				k, _ := args["kernel"].(string)
				return pathOf("kernel", k), nil
			},
			title: func(_ context.Context, _ *Server, _ *planCtx, args map[string]any) string {
				return fmt.Sprintf("下载 %v %v", args["kernel"], args["version"])
			}}},
	{Name: "kernel.restart", Title: "重启内核", Purpose: "重启 VPS 上的一个内核：这个内核上的节点会断开几秒，客户端自动重连。用于内核卡住、诊断显示异常时；这一步不能撤回。",
		Kind: "draft", Risk: "normal", Object: "gate",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}, {Key: "kernel", Label: "内核", Kind: "enum", Required: true, Options: [][2]string{{"xray", "Xray"}, {"sing-box", "sing-box"}}}},
		op: &opSpec{kind: "action", method: "POST", handler: func(s *Server) gin.HandlerFunc { return s.gateKernelAction(contracts.ActionCoreRestart) }, pathKeys: []string{"gate_id", "kernel"},
			path: func(_ context.Context, _ *Server, args map[string]any) (gin.Params, error) {
				k, _ := args["kernel"].(string)
				return pathOf("id", itoa(numberOf(args["gate_id"])), "kernel", k), nil
			},
			title: func(ctx context.Context, s *Server, p *planCtx, args map[string]any) string {
				g, _ := s.refName(ctx, p, "gate", args["gate_id"])
				return fmt.Sprintf("重启 %s 上的 %v", g, args["kernel"])
			}}},
	{Name: "cert.renew", Title: "续签证书", Purpose: "立即续签中心签发的证书（IP 证书、节点证书域名）；1Panel 证书由 1Panel 续签。",
		Kind: "draft", Risk: "normal", Object: "cert", Params: []Param{{Key: "cert_id", Label: "证书", Kind: "ref", Ref: "cert", Required: true}},
		op: &opSpec{kind: "action", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.renewCertNow }), path: keys("cert_id", "id"), pathKeys: []string{"cert_id"}, self: "cert_id"}},
	{Name: "user.reset_usage", Title: "清零用量", Purpose: "把用户的已用流量清零、从现在重新计算。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "normal", Object: "user", Last: true, Params: []Param{{Key: "user_id", Label: "用户", Kind: "ref", Ref: "user", Required: true}},
		op: &opSpec{kind: "action", method: "POST", handler: h(func(s *Server) gin.HandlerFunc { return s.resetUsageHandler }), path: keys("user_id", "uid"), pathKeys: []string{"user_id"}, self: "user_id"}},
	{Name: "link.update", Title: "修改订阅链接", Purpose: "修改订阅链接的名称、包含的节点、生效时间或是否启用；订阅地址不变。生效时间之外拉不到节点，VPS 也停用这条链接的凭据。",
		Kind: "draft", Risk: "normal", Object: "link",
		Params: []Param{{Key: "link_id", Label: "链接", Kind: "ref", Ref: "link", Required: true}, {Key: "name", Label: "名称", Kind: "string"},
			{Key: "all_nodes", Label: "包含全部节点", Kind: "bool"}, {Key: "node_ids", Label: "包含的节点", Kind: "refs", Ref: "node"}, {Key: "enabled", Label: "启用", Kind: "bool"},
			{Key: "starts_at", Label: "开始时间", Kind: "string", Hint: "RFC 3339 时间，如 2026-11-01T00:00:00+08:00；null 为不限"},
			{Key: "ends_at", Label: "结束时间", Kind: "string", Hint: "RFC 3339 时间；null 为不限；不能晚于用户到期时间"}},
		op: &opSpec{kind: "update", method: "PATCH", handler: func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.updateLink(c, true) } }, path: linkPath, pathKeys: []string{"link_id"},
			self: "link_id", load: loadLink}},
	{Name: "link.delete", Title: "删除订阅链接", Purpose: "删除订阅链接：这个订阅地址与它在各节点上的凭据随即失效。不能撤回，只能是最后一步。",
		Kind: "draft", Risk: "danger", Object: "link", Last: true, Params: []Param{{Key: "link_id", Label: "链接", Kind: "ref", Ref: "link", Required: true}},
		op: &opSpec{kind: "delete", method: "DELETE", handler: func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.deleteLink(c, true) } }, path: linkPath, pathKeys: []string{"link_id"}, self: "link_id"}},
}

func subgroupBuiltinTemplates() any { return subgroup.BuiltinTemplates() }

func listOf[T any](items []T, view func(T) any) []any {
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, toModel(view(it)))
	}
	return out
}

var (
	edgeReadSources   = []string{"dsh", "observation", "laya_remediation"}
	edgeEnableSources = []string{"dsh", "observation"}
	edgePoolSources   = []string{"dsh", "observation", "laya_remediation"}
)

var edgeNodeParam = Param{Key: "node_id", Label: "节点", Kind: "ref", Ref: "node"}
var edgeReqNodeParam = Param{Key: "node_id", Label: "节点", Kind: "ref", Ref: "node", Required: true}
var edgePoolParam = Param{Key: "edge_pool_id", Label: "优选入口池", Kind: "ref", Ref: "edge_pool", Required: true}
var edgeCandCodeParam = Param{Key: "candidate_code", Label: "候选编号", Kind: "string"}
var edgeReqCandCodeParam = Param{Key: "candidate_code", Label: "候选编号", Kind: "string", Required: true}
var edgeHostParam = Param{Key: "cdn_host", Label: "Cloudflare 代理域名", Kind: "string", Required: true}
var edgePortParam = Param{Key: "port", Label: "候选端口", Kind: "int", Min: num(0), Max: num(65535), Hint: "0 表示跟随节点原端口"}
var edgeAutoAdoptParam = Param{Key: "auto_adopt_probed", Label: "自动采纳探活通过候选", Kind: "bool"}

func edgeCapabilities() []Capability {
	return []Capability{
		{Name: "edge_pools", Title: "优选入口池", Purpose: "列出全局入口池编号、名称、策略与候选状态计数和关联节点数。", Kind: "read", Sources: edgeReadSources,
			read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) { return s.modelEdgePools(ctx) }},
		{Name: "edge_entry_stats", Title: "优选入口实测与速率", Purpose: "按节点查询直连和分候选的 TCP、UDP 实测、延迟及分桶评分，缺样本为未知。", Kind: "read", Sources: edgeReadSources,
			Params: []Param{edgeReqNodeParam, edgeCandCodeParam},
			read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				code, _ := args["candidate_code"].(string)
				return s.edgeEntryStats(ctx, intArg(args, "node_id"), code)
			}},
		{Name: "draft_edge_change", Title: "起草 Cloudflare 优选策略调整", Purpose: "默认仅试运行。明确传 dry_run=false 才保存待管理员确认的草稿。支持启用节点优选（edge.enable，需 node_id 与 cdn_host）、采纳/晋升候选（edge.pool.adopt_candidate）、更新入口池策略（edge.pool.update_policy）与退役候选（edge.pool.retire_candidate）。", Kind: "proposal", Sources: edgeReadSources,
			Params: []Param{
				{Key: "action", Label: "操作", Kind: "enum", Required: true, Options: [][2]string{
					{"edge.enable", "启用节点优选"},
					{"edge.pool.adopt_candidate", "采纳或晋升优选候选"},
					{"edge.pool.update_policy", "更新优选入口池策略"},
					{"edge.pool.retire_candidate", "退役优选候选"},
				}},
				{Key: "explain", Label: "说明", Kind: "string", Required: true},
				{Key: "dry_run", Label: "仅试运行", Kind: "bool"},
				edgePoolParam,
				edgeNodeParam,
				edgeCandCodeParam,
				{Key: "addr", Label: "候选公网地址", Kind: "string"},
				edgePortParam,
				{Key: "label", Label: "候选显示标签", Kind: "string"},
				{Key: "colo_hint", Label: "节点数据中心提示", Kind: "string"},
				{Key: "state", Label: "目标状态", Kind: "enum", Options: [][2]string{{"shadow", "影子候选"}, {"active", "活跃候选"}}},
				{Key: "top_k", Label: "活跃优选数 Top-K", Kind: "int", Min: num(1), Max: num(20)},
				{Key: "explore_ratio_pct", Label: "影子探索比例", Kind: "int", Unit: "%", Min: num(0), Max: num(50)},
				{Key: "min_users", Label: "k-匿名最少用户数", Kind: "int", Min: num(1), Max: num(100)},
				{Key: "min_goodput_bps", Label: "最低有效吞吐阈值", Kind: "int", Unit: "B/s", Min: num(0), Max: num(float64(contracts.MaxEdgeMinGoodputBps))},
				edgeAutoAdoptParam,
				{Key: "auto_promote", Label: "自动晋升", Kind: "bool"},
				{Key: "auto_quarantine", Label: "自动隔离", Kind: "bool"},
				{Key: "reason", Label: "变更依据", Kind: "string"},
				{Key: "cdn_host", Label: "Cloudflare 代理域名", Kind: "string"},
			}, propose: proposeEdgeChange},
		{Name: "edge.enable", Title: "启用优选并保留直连", Purpose: "为节点启用优选入口池，同时保留已有直连。", Kind: "draft", Object: "node", Sources: edgeEnableSources,
			Params: []Param{edgeReqNodeParam, edgePoolParam, edgeHostParam}, plan: planEdgeChange, exec: execEdgeChange},
		{Name: "edge.pool.adopt_candidate", Title: "采纳或晋升优选候选", Purpose: "向优选入口池加入新公网候选（默认进入 shadow），或将既有候选迁入 shadow/active 状态；管理员确认并复测后生效。", Kind: "draft", Object: "edge_pool", Sources: edgePoolSources,
			Params: []Param{
				edgePoolParam,
				edgeNodeParam,
				edgeCandCodeParam,
				{Key: "addr", Label: "候选公网地址", Kind: "string"},
				edgePortParam,
				{Key: "label", Label: "候选显示标签", Kind: "string"},
				{Key: "colo_hint", Label: "节点数据中心提示", Kind: "string"},
				{Key: "state", Label: "目标状态", Kind: "enum", Options: [][2]string{{"shadow", "影子候选"}, {"active", "活跃候选"}}},
				{Key: "reason", Label: "变更依据", Kind: "string"},
			}, plan: planEdgeChange, exec: execEdgeChange},
		{Name: "edge.pool.update_policy", Title: "更新优选入口池策略", Purpose: "调整全局优选入口池的 Top-K、探索比例、k-匿名最少用户数及自动晋升/隔离开关；须管理员确认。", Kind: "draft", Object: "edge_pool", Sources: edgePoolSources,
			Params: []Param{
				edgePoolParam,
				edgeNodeParam,
				{Key: "top_k", Label: "活跃优选数 Top-K", Kind: "int", Min: num(1), Max: num(20)},
				{Key: "explore_ratio_pct", Label: "影子探索比例", Kind: "int", Unit: "%", Min: num(0), Max: num(50)},
				{Key: "min_users", Label: "k-匿名最少用户数", Kind: "int", Min: num(1), Max: num(100)},
				{Key: "min_goodput_bps", Label: "最低有效吞吐阈值", Kind: "int", Unit: "B/s", Min: num(0), Max: num(float64(contracts.MaxEdgeMinGoodputBps))},
				edgeAutoAdoptParam,
				{Key: "auto_promote", Label: "自动晋升", Kind: "bool"},
				{Key: "auto_quarantine", Label: "自动隔离", Kind: "bool"},
			}, plan: planEdgeChange, exec: execEdgeChange},
		{Name: "edge.pool.retire_candidate", Title: "退役优选候选", Purpose: "将长期劣化或失效的候选迁移为 retired（可用 candidate_code 或唯一的 addr / label 指定），从活跃优选移除并保留历史计量；须管理员确认。", Kind: "draft", Object: "edge_pool", Sources: edgePoolSources,
			Params: []Param{
				edgePoolParam,
				edgeCandCodeParam,
				{Key: "addr", Label: "候选公网地址", Kind: "string"},
				edgePortParam,
				{Key: "label", Label: "候选显示标签", Kind: "string"},
				edgeNodeParam,
				{Key: "reason", Label: "变更依据", Kind: "string"},
			}, plan: planEdgeChange, exec: execEdgeChange},
		{Name: "edge.pool.unadopt_candidate", Title: "撤回自优化采纳的候选", Purpose: "只撤回同一次自优化运行采纳的候选，将其恢复到采纳前状态；删除本次新建的候选不能撤回。",
			Kind: "draft", Risk: "normal", Object: "edge_pool", Sources: []string{"dsh"}, Last: false,
			Params: []Param{
				{Key: "run_id", Label: "自优化运行编号", Kind: "string", Required: true},
				edgePoolParam,
				edgeCandCodeParam,
				{Key: "addr", Label: "候选公网地址", Kind: "string"},
				edgePortParam,
			}, plan: planEdgeUnadoptCandidate, exec: execEdgeUnadoptCandidate},
	}
}

var hostRepairKeyLabels = map[string]string{
	"net.ipv4.tcp_congestion_control":    "拥塞控制",
	"net.core.default_qdisc":             "排队规则",
	"net.core.rmem_max":                  "接收缓冲",
	"net.core.wmem_max":                  "发送缓冲",
	"net.ipv4.tcp_slow_start_after_idle": "空闲慢启动",
	"net.ipv4.tcp_mtu_probing":           "MTU 探测",
	"net.ipv4.tcp_fastopen":              "TCP Fast Open",
	"net.ipv4.tcp_notsent_lowat":         "未发缓冲低水位",
	"net.ipv4.tcp_tw_reuse":              "TIME_WAIT 复用",
	"net.ipv4.tcp_rmem":                  "TCP 接收缓冲",
	"net.ipv4.tcp_wmem":                  "TCP 发送缓冲",
	"net.core.somaxconn":                 "监听队列上限",
	"net.core.netdev_max_backlog":        "网卡收包队列",
	"tc.qdisc":                           "网卡排队规则",
	"net.tcpmss":                         "MSS 钳制",
	"dns.resolvers":                      "系统 DNS",
}

func hostRepairKeyOptions() [][2]string {
	keys := contracts.HostRepairKeysOf(contracts.HostRepairTuning, contracts.HostRepairDNS)
	out := make([][2]string, 0, len(keys))
	for _, k := range keys {
		label := hostRepairKeyLabels[k]
		if label == "" {
			label = k
		}
		out = append(out, [2]string{k, label})
	}
	return out
}

func hostRepairValueHint() string {
	keys := contracts.HostRepairKeysOf(contracts.HostRepairTuning, contracts.HostRepairDNS)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		label := hostRepairKeyLabels[k]
		if label == "" {
			label = k
		}
		parts = append(parts, label+" "+strings.Join(contracts.HostRepairValues(k), "/"))
	}
	return strings.Join(parts, "；")
}

var opReadCaps = []Capability{
	{Name: "list_domain_candidates", Title: "国内域名优化候选", Purpose: "近 30 天原生连接快照的已观测流量、日趋势、主要节点及覆盖状态；人数为识别下限，不参与额度扣费。可供管理员在控制台核对并加入订阅直连规则。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate"}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			q := url.Values{}
			if id := intArg(args, "gate_id"); id > 0 {
				q.Set("gate", itoa(id))
			}
			return s.readVia(ctx, s.listDomainCandidates, "GET", nil, q, nil)
		}},
	{Name: "get_gate_traffic", Title: "VPS 供应商用量", Purpose: "读取 VPS 网卡周期用量、供应商额度、重置日期与覆盖状态；与用户计费分开，缺观测保持未知。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			return s.readVia(ctx, s.getGateTraffic, "GET", pathOf("id", itoa(intArg(args, "gate_id"))), nil, nil)
		}},
	{Name: "list_gate_archives", Title: "已退役 VPS 归档", Purpose: "列出已退役 VPS 归档的基本信息、地域与历史节点名（已脱敏，不含财务与凭据）。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			rows, err := s.listGateArchives(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(rows))
			for _, a := range rows {
				var place any
				if len(a.PlaceJSON) > 0 {
					place = maps.Clone(a.PlaceJSON)
				}
				out = append(out, map[string]any{
					"gate_id":     a.GateID,
					"name":        a.Name,
					"role":        a.Role,
					"hostname":    a.Hostname,
					"public_host": a.PublicHost,
					"arch":        a.Arch,
					"version":     a.Version,
					"place":       place,
					"node_names":  gateArchiveNodeNames(a.NodeNamesJSON),
					"created_at":  a.CreatedAt,
					"deleted_at":  a.DeletedAt,
				})
			}
			return out, nil
		}},
	{Name: "get_gate_history", Title: "VPS 历史与归档详情", Purpose: "查询活跃或已退役 VPS 的历史概览、三层资源统计、速率聚合汇总与近 24 小时内核事件（已脱敏，不含财务与凭据）。", Kind: "read",
		Params: []Param{
			{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate_or_archive", Required: true},
			{Key: "range", Label: "时间范围", Kind: "enum", Options: [][2]string{{"1h", "1 小时"}, {"6h", "6 小时"}, {"24h", "24 小时"}, {"7d", "7 天"}, {"30d", "30 天"}, {"90d", "90 天"}}},
		},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			return s.readGateHistoryForDSH(ctx, intArg(args, "gate_id"), stringArg(args, "range"))
		}},
	{Name: "get_node_usage", Title: "节点用量排行", Purpose: "读取近 30 天已观测的节点与用户用量，内部中转不重复扣费；机场直用未知，断线补报记到收到当天。", Kind: "read",
		Params: []Param{{Key: "node_id", Label: "节点", Kind: "ref", Ref: "node", Required: true}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			return s.readVia(ctx, s.getNodeUsage, "GET", pathOf("id", itoa(intArg(args, "node_id"))), nil, nil)
		}},
	{Name: "list_presets", Title: "协议方案", Purpose: "列出建节点可选的协议方案（就是「新建节点」第 1 步的选项）：编号、名称、说明、内核、协议、传输、安全（reality / tls / none）、是否需要证书、能否作出口，以及「高级」里可以改的字段。给 gate_id 时还返回这台 VPS 现在能不能用（available）及原因（why），先看这个再选方案，不要逐个提交草稿试错。推荐协议前先读，不要凭印象。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate"}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			return s.readPresetsTool(ctx, args)
		}},
	{Name: "get_gate", Title: "VPS 详情", Purpose: "读取一台 VPS 的详情：在线、配置是否生效、程序版本、系统与架构、公网地址、运行中的内核、内核版本锁定、正在监听的端口（VPS 上报的）、防火墙、1Panel，以及这台 VPS 上的节点、出口、分流规则数量。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			g, err := s.Store.Ent.Gate.Get(ctx, intArg(args, "gate_id"))
			if err != nil {
				return nil, errors.New("VPS 不存在")
			}
			v, _ := toModel(s.gateView(g)).(map[string]any)
			v["nodes"], _ = s.Store.Ent.Node.Query().Where(entnode.GateIDEQ(g.ID)).Count(ctx)
			v["outbounds"], _ = s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(g.ID)).Count(ctx)
			v["routes"], _ = s.Store.Ent.Route.Query().Where(route.GateIDEQ(g.ID)).Count(ctx)
			return v, nil
		}},
	{Name: "check_port", Title: "端口检查", Purpose: "检查一台 VPS 上某个端口能不能给新节点用（本项目的节点、统计端口与 VPS 上报的其他程序都算占用）；不给端口时返回系统会自动分配的端口。VPS 还没上报监听端口时其他程序的占用是「未知」。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}, {Key: "port", Label: "端口", Kind: "int", Min: num(1), Max: num(65535)},
			{Key: "reality", Label: "REALITY 节点", Kind: "bool", Hint: "REALITY 自动分配时优先 443"}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			g, err := s.Store.Ent.Gate.Get(ctx, intArg(args, "gate_id"))
			if err != nil {
				return nil, errors.New("VPS 不存在")
			}
			reported := g.ListeningPorts != nil
			out := map[string]any{"ports_reported": reported}
			if !reported {
				out["note"] = "这台 VPS 还没上报正在监听的端口：只能确认本项目自己没占用，其他程序是否占用未知"
			}
			if port := intArg(args, "port"); port > 0 {
				out["port"] = port
				switch err := s.checkPort(ctx, g, port, 0); {
				case err == nil && reported:
					out["free"] = true
				case err == nil:
					out["free"] = "未知"
				case err.Error() == "invalid_port":
					out["free"], out["reason"] = false, "手动指定的端口要在 1024–65535（443 只能由系统为 REALITY 自动分配）"
				default:
					out["free"], out["reason"] = false, "已被本项目的其他节点、统计端口或 VPS 上的其他程序占用"
				}
			}
			if p, err := s.allocateNodePort(ctx, g, args["reality"] == true); err == nil {
				out["suggested"] = p
			}
			return out, nil
		}},
	{Name: "probe_reality", Title: "伪装目标实测", Purpose: "让 VPS 实测内置的 REALITY 伪装候选站点，返回每个站点能不能用作伪装目标与延迟（新建 REALITY 节点不填伪装目标时就按这个结果选）。会让 VPS 实际发起连接，记审计。", Kind: "read", Probe: true,
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			return s.readVia(ctx, s.probeReality, "POST", pathOf("id", itoa(intArg(args, "gate_id"))), nil, nil)
		}},
	{Name: "test_node", Title: "节点实测", Purpose: "由中心连接已部署节点的实际地址和端口，使用有效用户凭据验证真实下载及适用的 UDP 转发，流量计入所选用户用量。同机检测不证明外部可达性；返回后台任务及分项结果，不返回凭据。", Kind: "read", Probe: true,
		Params: []Param{{Key: "node_id", Label: "节点", Kind: "ref", Ref: "node", Required: true}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			return s.readVia(ctx, s.testNodeHandler, "POST", pathOf("id", itoa(intArg(args, "node_id"))), nil, nil)
		}},
	{Name: "probe_exit", Title: "出口实测", Purpose: "从中心或指定 VPS 经这个出口真连一次。必须且只能指定 location=center 或 gate_id。同一次结果包含连通、落地 IP、地区和下载速率；下载未完成或没有定位时对应项为未知。结果只代表所选位置，不建立使用关系。中心测通不代表某台 VPS 可用。会实际发起连接，记审计。", Kind: "read", Probe: true,
		Params: []Param{{Key: "exit_id", Label: "出口", Kind: "ref", Ref: "exit", Required: true}, {Key: "location", Label: "位置", Kind: "enum", Options: [][2]string{{"center", "中心"}}}, {Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate"}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			p, err := exitPath(ctx, s, args)
			if err != nil {
				return nil, err
			}
			body := map[string]any{}
			if args["location"] == "center" {
				body["location"] = "center"
			}
			if id := intArg(args, "gate_id"); id > 0 {
				body["gate_id"] = id
			}
			return s.readVia(ctx, func(c *gin.Context) { s.probeSavedExit(c, true) }, "POST", p, nil, body)
		}},
	{Name: "host.repair", Title: "宿主修复", Purpose: "按白名单修改一台 VPS 的系统参数或把被污染的系统 DNS 改到公网解析器。执行前备份，执行后按体检同样的方法复测，没有改善就回退，不重启代理内核。只能在管理员确认并且 Laya 复判通过后执行。", Kind: "draft", Risk: "normal", Object: "gate", Sources: []string{"dsh", "analysis"},
		Params: []Param{
			{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true},
			{Key: "key", Label: "项目", Kind: "enum", Required: true, Options: hostRepairKeyOptions()},
			{Key: "value", Label: "目标值", Kind: "string", Required: true, Hint: hostRepairValueHint()},
		},
		plan: func(ctx context.Context, s *Server, _ *planCtx, st *DraftStep) error {
			key, _ := st.Args["key"].(string)
			value, _ := st.Args["value"].(string)
			if !hostRepairAllowed(key, value) {
				return fmt.Errorf("不允许修改 %s=%s", key, value)
			}
			st.Preview = []string{"写前备份，复测没有改善就回退，不重启代理内核"}
			st.Checked = []string{key + " → " + value}
			return nil
		},
		exec: func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			gid := intArg(st.Args, "gate_id")
			key, _ := st.Args["key"].(string)
			value, _ := st.Args["value"].(string)
			prev, err := s.applyHostRepair(ctx, gid, key, value)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context) error {
				if prev == "" {
					return nil
				}
				_, err := s.applyHostRepair(ctx, gid, key, prev)
				return err
			}, nil
		}},
	{Name: "get_kernel_diagnostics", Title: "内核诊断", Purpose: "读取 VPS 上一个内核的诊断：错误分类计数与最近的日志（来源 IP 已遮盖）。排查连不上、断流时先读。会让 VPS 执行一次读取，记审计。", Kind: "read", Probe: true,
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}, {Key: "kernel", Label: "内核", Kind: "enum", Required: true, Options: [][2]string{{"xray", "Xray"}, {"sing-box", "sing-box"}}}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			k, _ := args["kernel"].(string)
			return s.readVia(ctx, s.gateKernelAction(contracts.ActionDiagnostics), "POST", pathOf("id", itoa(intArg(args, "gate_id")), "kernel", k), nil, nil)
		}},
	{Name: "list_kernels", Title: "内核版本", Purpose: "列出已下载的 Xray / sing-box / mihomo 版本：各架构是否齐全、是否默认版本、对应驱动、被哪些 VPS 锁定或正在运行。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			return s.readVia(ctx, s.listKernels, "GET", nil, nil, nil)
		}},
	{Name: "list_kernel_releases", Title: "内核发布版本", Purpose: "列出某个内核在 GitHub 上最近的发布版本（最多 20 个），下载前先查。", Kind: "read",
		Params: []Param{{Key: "kernel", Label: "内核", Kind: "enum", Required: true, Options: [][2]string{{"xray", "Xray"}, {"sing-box", "sing-box"}, {"mihomo", "mihomo"}}}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			k, _ := args["kernel"].(string)
			return s.readVia(ctx, s.kernelReleases, "GET", pathOf("kernel", k), nil, nil)
		}},
	{Name: "list_exits", Title: "出口", Purpose: "列出出口资料。可按 gate_id 只看某台 VPS 正在引用的出口。返回每台 VPS 的生效状态和分位置实测；没有实测时是未知。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate"}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			q := s.Store.Ent.Exit.Query()
			if gid := intArg(args, "gate_id"); gid > 0 {
				used, err := s.exitsUsedOnGate(ctx, gid)
				if err != nil {
					return nil, err
				}
				ids := []int{}
				for id := range used {
					ids = append(ids, id)
				}
				if len(ids) == 0 {
					return []any{}, nil
				}
				q.Where(entexit.IDIn(ids...))
			}
			items, err := q.Order(ent.Asc(entexit.FieldID)).All(ctx)
			return listOf(items, func(o *ent.Exit) any {
				v, err := s.exitResourceView(ctx, o)
				if err != nil {
					return map[string]any{"id": o.ID, "error": "出口状态未知"}
				}
				return v
			}), err
		}},
	{Name: "list_routes", Title: "分流规则", Purpose: "列出一台 VPS 上的分流规则：编号、出口标签、域名、IP、只对哪个节点 / 用户、优先级、是否启用。", Kind: "read",
		Params: []Param{{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate", Required: true}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			items, err := s.Store.Ent.Route.Query().Where(route.GateIDEQ(intArg(args, "gate_id"))).Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).All(ctx)
			return listOf(items, func(r *ent.Route) any { return routeView(r) }), err
		}},
	{Name: "list_sources", Title: "订阅源", Purpose: "列出订阅源：编号、名称、启用、订阅地址（只留主机）、筛选、节点数、上游用量与到期、最近一次拉取的时间与错误。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			items, err := s.Store.Ent.SubSource.Query().Order(ent.Asc(subsource.FieldPosition), ent.Asc(subsource.FieldID)).All(ctx)
			return listOf(items, func(v *ent.SubSource) any { return s.subscriptionSourceView(ctx, v) }), err
		}},
	{Name: "list_manual_nodes", Title: "手动节点", Purpose: "列出手动节点：编号、名称、协议与主机（链接里的密码不给）、分组、是否启用。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			items, err := s.Store.Ent.SubNode.Query().Order(ent.Asc(subnode.FieldPosition), ent.Asc(subnode.FieldID)).All(ctx)
			return listOf(items, func(v *ent.SubNode) any { return manualView(v) }), err
		}},
	{Name: "list_profiles", Title: "订阅组", Purpose: "列出订阅组：编号、名称、启用、包含的订阅源与手动节点、输出设置、到期、分配给哪些用户、下载次数。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			items, err := s.Store.Ent.SubProfile.Query().Order(ent.Asc(subprofile.FieldPosition), ent.Asc(subprofile.FieldID)).All(ctx)
			if err != nil {
				return nil, err
			}
			return s.profileViews(ctx, items)
		}},
	{Name: "list_templates", Title: "规则模板", Purpose: "列出规则模板：内置模板（引用写 builtin:编号）与自定义模板（custom:编号，含内容）。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			items, err := s.Store.Ent.RuleTemplate.Query().Order(ent.Asc(ruletemplate.FieldID)).All(ctx)
			custom := listOf(items, func(v *ent.RuleTemplate) any {
				return map[string]any{"id": v.ID, "ref": "custom:" + itoa(v.ID), "name": v.Name, "format": v.Format, "content": v.Content, "updated_at": v.UpdatedAt}
			})
			return map[string]any{"builtin": toModel(subgroupBuiltinTemplates()), "custom": custom}, err
		}},
	{Name: "list_certs", Title: "证书", Purpose: "列出证书：编号、名称、域名、来源（上传 / 自签 / 中心签发 / 1Panel）、所属 VPS、到期时间与状态、续签错误。不含私钥。", Kind: "read",
		read: func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			items, err := s.Store.Ent.Certificate.Query().Order(ent.Asc(certificate.FieldID)).All(ctx)
			return listOf(items, func(v *ent.Certificate) any { return certView(v) }), err
		}},
	{Name: "list_audit", Title: "操作审计", Purpose: "查最近的操作审计（新到旧，最多 50 条）：操作、目标、结果、时间；q 匹配操作名或目标。不含来源地址。", Kind: "read",
		Params: []Param{{Key: "q", Label: "关键词", Kind: "string"}, {Key: "result", Label: "结果", Kind: "string", Hint: "如 ok、failed"}},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			q := s.Store.Ent.Audit.Query()
			if v, _ := args["q"].(string); strings.TrimSpace(v) != "" {
				q = q.Where(audit.Or(audit.ActionContains(v), audit.TargetContains(v)))
			}
			if v, _ := args["result"].(string); v != "" {
				q = q.Where(audit.ResultEQ(v))
			}
			items, err := q.Order(ent.Desc(audit.FieldID)).Limit(50).All(ctx)
			return listOf(items, func(a *ent.Audit) any {
				return map[string]any{"id": a.ID, "actor": a.Actor, "action": a.Action, "target": a.Target, "result": a.Result, "created_at": a.CreatedAt}
			}), err
		}},
	{Name: "client_geo_summary", Title: "客户端位置聚合", Purpose: "读取满足 k-匿名门槛（独立用户数 ≥ 3）的全球客户端国家/城市聚合位置，含防补集差分推算与不可验证节点排除计数。不含用户、链接、凭据、ASN、组织、省份、运营商或机房。", Kind: "read",
		Params: []Param{
			{Key: "range", Label: "时间窗", Kind: "enum", Options: [][2]string{{"1h", "近 1 小时"}, {"24h", "近 24 小时"}}},
			{Key: "gate_id", Label: "VPS", Kind: "ref", Ref: "gate"},
		},
		read: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
			rng := stringArg(args, "range")
			if rng == "" {
				rng = "1h"
			}
			return s.clientGeoSummary(ctx, rng, intArg(args, "gate_id"))
		}},
}

func stringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func (s *Server) readGateHistoryForDSH(ctx context.Context, gid int, rangeSpec string) (any, error) {
	if rangeSpec == "" {
		rangeSpec = "7d"
	}
	g, a, archived, err := s.resolveGateOrArchive(ctx, gid)
	if err != nil {
		return nil, errors.New("VPS 或归档不存在")
	}
	granularity, _, points, err := s.gateHistory(ctx, gid, rangeSpec)
	if err != nil {
		return nil, err
	}
	rateRange := rangeSpec
	if rateRange != "30d" && rateRange != "90d" {
		rateRange = "7d"
	}
	rates, err := s.gateRates(ctx, gid, rateRange)
	if err != nil {
		return nil, err
	}
	gateInfo := map[string]any{"gate_id": gid, "archived": archived}
	if archived && a != nil {
		var place any
		if len(a.PlaceJSON) > 0 {
			place = maps.Clone(a.PlaceJSON)
		}
		gateInfo["name"] = a.Name
		gateInfo["role"] = a.Role
		gateInfo["hostname"] = a.Hostname
		gateInfo["public_host"] = a.PublicHost
		gateInfo["arch"] = a.Arch
		gateInfo["version"] = a.Version
		gateInfo["online"] = false
		gateInfo["place"] = place
		gateInfo["node_names"] = gateArchiveNodeNames(a.NodeNamesJSON)
		gateInfo["created_at"] = a.CreatedAt
		gateInfo["deleted_at"] = a.DeletedAt
	} else if g != nil {
		gateInfo["name"] = g.Name
		gateInfo["role"] = contracts.EffectiveGateRole(string(g.Role))
		gateInfo["hostname"] = g.Hostname
		gateInfo["public_host"] = g.PublicHost
		gateInfo["arch"] = g.Arch
		gateInfo["version"] = g.Version
		gateInfo["online"] = gateOnline(g)
		gateInfo["place"] = s.locate(ctx, g.PublicHost)
		gateInfo["created_at"] = g.CreatedAt
	}

	var trafficTotal *int64
	var cpuSum, memPctSum, loadSum, stealSum, rxSum, txSum, uptimeSum float64
	var cpuCnt, memCnt, loadCnt, stealCnt, rxCnt, txCnt, uptimeCnt, nonEmpty int
	var cpuMax, diskPctMax *float64
	for _, p := range points {
		hasAny := p.Traffic != nil || p.CPU != nil || p.MemPct != nil || p.DiskPct != nil || p.Load1 != nil || p.CPUSteal != nil || p.NetRxBps != nil || p.NetTxBps != nil || p.UptimePct != nil
		if hasAny {
			nonEmpty++
		}
		if p.Traffic != nil {
			v := *p.Traffic
			if trafficTotal != nil {
				v += *trafficTotal
			}
			trafficTotal = &v
		}
		if p.CPU != nil {
			cpuSum += *p.CPU
			cpuCnt++
			if cpuMax == nil || *p.CPU > *cpuMax {
				v := *p.CPU
				cpuMax = &v
			}
		}
		if p.CPUMax != nil && (cpuMax == nil || *p.CPUMax > *cpuMax) {
			v := *p.CPUMax
			cpuMax = &v
		}
		if p.MemPct != nil {
			memPctSum += *p.MemPct
			memCnt++
		}
		if p.DiskPct != nil && (diskPctMax == nil || *p.DiskPct > *diskPctMax) {
			v := *p.DiskPct
			diskPctMax = &v
		}
		if p.Load1 != nil {
			loadSum += *p.Load1
			loadCnt++
		}
		if p.CPUSteal != nil {
			stealSum += *p.CPUSteal
			stealCnt++
		}
		if p.NetRxBps != nil {
			rxSum += *p.NetRxBps
			rxCnt++
		}
		if p.NetTxBps != nil {
			txSum += *p.NetTxBps
			txCnt++
		}
		if p.UptimePct != nil {
			uptimeSum += *p.UptimePct
			uptimeCnt++
		}
	}
	avgOrNil := func(sum float64, cnt int) *float64 {
		if cnt == 0 {
			return nil
		}
		v := sum / float64(cnt)
		return &v
	}

	rateSummaries, err := s.gateHistoryRateSummaries(ctx, gid, rateRange, archived, rates)
	if err != nil {
		return nil, err
	}
	recentProbes := rates.Probes
	if len(recentProbes) > 20 {
		recentProbes = recentProbes[:20]
	}

	return map[string]any{
		"gate":        gateInfo,
		"range":       rangeSpec,
		"granularity": granularity,
		"archived":    archived,
		"summary": map[string]any{
			"bucket_count":   len(points),
			"sample_buckets": nonEmpty,
			"traffic_total":  trafficTotal,
			"cpu_avg":        avgOrNil(cpuSum, cpuCnt),
			"cpu_max":        cpuMax,
			"mem_pct_avg":    avgOrNil(memPctSum, memCnt),
			"disk_pct_max":   diskPctMax,
			"load1_avg":      avgOrNil(loadSum, loadCnt),
			"cpu_steal_avg":  avgOrNil(stealSum, stealCnt),
			"net_rx_bps_avg": avgOrNil(rxSum, rxCnt),
			"net_tx_bps_avg": avgOrNil(txSum, txCnt),
			"uptime_pct_avg": avgOrNil(uptimeSum, uptimeCnt),
		},
		"rate_summary":  rateSummaries,
		"recent_probes": recentProbes,
		"kernel_events": s.kernelEvents(ctx, gid),
	}, nil
}

func (s *Server) gateHistoryRateSummaries(ctx context.Context, gid int, rateRange string, archived bool, rates gateRatesResponse) ([]map[string]any, error) {
	detailDays := 7
	if doc, err := s.retentionPolicy(ctx); err == nil && doc.Policy.DetailDays > 0 {
		detailDays = doc.Policy.DetailDays
	}
	windowDays := map[string]int{"7d": 7, "30d": 30, "90d": 90}[rateRange]
	useRawQuantiles := !archived && windowDays > 0 && windowDays <= detailDays

	if useRawQuantiles {
		nodeNames, chainNames, err := s.gateRateNameMaps(ctx, gid, nil)
		if err != nil {
			return nil, err
		}
		nodeIDs := make([]int, 0, len(nodeNames))
		for id := range nodeNames {
			nodeIDs = append(nodeIDs, id)
		}
		chainIDs := make([]int, 0, len(chainNames))
		for id := range chainNames {
			chainIDs = append(chainIDs, id)
		}
		rawBySeries := map[[2]int][]*ent.RateSample{}
		if len(nodeIDs) > 0 || len(chainIDs) > 0 {
			var preds []predicate.RateSample
			if len(nodeIDs) > 0 {
				preds = append(preds, ratesample.NodeIDIn(nodeIDs...))
			}
			if len(chainIDs) > 0 {
				preds = append(preds, ratesample.ChainIDIn(chainIDs...))
			}
			now := time.Now().UTC()
			start := now.Add(-time.Duration(windowDays) * 24 * time.Hour)
			rows, qErr := s.Store.Ent.RateSample.Query().
				Where(ratesample.Or(preds...), ratesample.AtGTE(start), ratesample.AtLT(now)).
				All(ctx)
			if qErr != nil {
				return nil, qErr
			}
			for _, row := range rows {
				if row.NodeID > 0 && nodeNames[row.NodeID] == "" {
					continue
				}
				if row.ChainID > 0 && chainNames[row.ChainID] == "" {
					continue
				}
				k := [2]int{row.NodeID, row.ChainID}
				rawBySeries[k] = append(rawBySeries[k], row)
			}
		}
		seriesByKey := map[[2]int]gateRateSeries{}
		var keys [][2]int
		for _, sr := range rates.Series {
			cid := 0
			if sr.ChainID != nil {
				cid = *sr.ChainID
			}
			k := [2]int{sr.NodeID, cid}
			seriesByKey[k] = sr
			keys = append(keys, k)
		}
		for k := range rawBySeries {
			if _, ok := seriesByKey[k]; !ok {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool {
			return keys[i][0] < keys[j][0] || keys[i][0] == keys[j][0] && keys[i][1] < keys[j][1]
		})
		out := make([]map[string]any, 0, len(keys))
		for _, k := range keys {
			sr := seriesByKey[k]
			nodeName := sr.NodeName
			if nodeName == "" {
				nodeName = resolveRateSeriesName(k[0], k[1], "", nodeNames, chainNames)
			}
			var chainIDPtr *int
			if k[1] > 0 {
				v := k[1]
				chainIDPtr = &v
			}
			rawRows := rawBySeries[k]
			p50, p90, maxBps, totalBytes := rollupRateRows(rawRows)
			peakP90 := rollupPeakP90(rawRows)
			validMinutes := rateValidMinutes(rawRows)
			if len(rawRows) == 0 {
				for _, pt := range sr.Points {
					if pt.MaxBps != nil && (maxBps == nil || *pt.MaxBps > *maxBps) {
						v := *pt.MaxBps
						maxBps = &v
					}
					if pt.TotalBytes != nil {
						totalBytes += *pt.TotalBytes
					}
					if pt.ValidMinutes != nil {
						validMinutes += *pt.ValidMinutes
					}
				}
			}
			out = append(out, map[string]any{
				"node_id":         k[0],
				"chain_id":        chainIDPtr,
				"node_name":       nodeName,
				"quantile_source": "raw_samples",
				"p50_bps":         p50,
				"p90_bps":         p90,
				"peak_p90_bps":    peakP90,
				"max_bps":         maxBps,
				"bucket_count":    len(sr.Points),
				"valid_minutes":   validMinutes,
				"total_bytes":     totalBytes,
			})
		}
		return out, nil
	}

	out := make([]map[string]any, 0, len(rates.Series))
	for _, sr := range rates.Series {
		var maxBps, maxBucketP90, maxBucketPeakP90, latestBucketP50, latestBucketP90 *float64
		var totalBytes int64
		var validMinutes int
		for _, pt := range sr.Points {
			if pt.MaxBps != nil && (maxBps == nil || *pt.MaxBps > *maxBps) {
				v := *pt.MaxBps
				maxBps = &v
			}
			if pt.P90Bps != nil && (maxBucketP90 == nil || *pt.P90Bps > *maxBucketP90) {
				v := *pt.P90Bps
				maxBucketP90 = &v
			}
			if pt.PeakP90Bps != nil && (maxBucketPeakP90 == nil || *pt.PeakP90Bps > *maxBucketPeakP90) {
				v := *pt.PeakP90Bps
				maxBucketPeakP90 = &v
			}
			if pt.P50Bps != nil {
				v := *pt.P50Bps
				latestBucketP50 = &v
			}
			if pt.P90Bps != nil {
				v := *pt.P90Bps
				latestBucketP90 = &v
			}
			if pt.TotalBytes != nil {
				totalBytes += *pt.TotalBytes
			}
			if pt.ValidMinutes != nil {
				validMinutes += *pt.ValidMinutes
			}
		}
		_ = slices.Clip(sr.Points)
		out = append(out, map[string]any{
			"node_id":                 sr.NodeID,
			"chain_id":                sr.ChainID,
			"node_name":               sr.NodeName,
			"quantile_source":         "rollup_buckets",
			"p50_bps":                 (*float64)(nil),
			"p90_bps":                 (*float64)(nil),
			"peak_p90_bps":            (*float64)(nil),
			"max_bps":                 maxBps,
			"max_bucket_p90_bps":      maxBucketP90,
			"max_bucket_peak_p90_bps": maxBucketPeakP90,
			"latest_bucket_p50_bps":   latestBucketP50,
			"latest_bucket_p90_bps":   latestBucketP90,
			"bucket_count":            len(sr.Points),
			"valid_minutes":           validMinutes,
			"total_bytes":             totalBytes,
		})
	}
	return out, nil
}

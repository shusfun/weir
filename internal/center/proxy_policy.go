package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

// 用户策略管理客户端分组、单独显示和全局清单；速度仅用于展示。
// 清单预设只提供快捷添加内容，不决定订阅走向。
type RuleCategory struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Hint     string   `json:"hint"`
	Domains  []string `json:"-"`
	RuleSets []string `json:"-"`
	CIDRs    []string `json:"-"`
	GeoIP    []string `json:"-"`
}

func cnCategoryLabel() string {
	return fmt.Sprintf("国内网站（%d 个域名）", subout.CNDomainsCount())
}

var ruleCategories = []RuleCategory{
	{Key: "github", Label: "GitHub", Hint: "GitHub 网页、API、Raw、Release 与容器镜像", Domains: []string{
		"github.com", "github.io", "githubusercontent.com", "githubassets.com", "githubstatus.com", "ghcr.io"}},
	{Key: "ai", Label: "AI 服务", Hint: "ChatGPT、Claude、Gemini、Copilot 等", Domains: aiDomains()},
	{Key: "streaming", Label: "流媒体", Hint: "Netflix、YouTube、Disney+、Spotify 等", Domains: []string{
		"netflix.com", "netflix.net", "nflxvideo.net", "nflximg.net", "nflxext.com", "nflxso.net",
		"youtube.com", "googlevideo.com", "ytimg.com", "youtu.be", "youtube-nocookie.com",
		"disneyplus.com", "disney-plus.net", "dssott.com", "bamgrid.com",
		"hbomax.com", "max.com", "primevideo.com", "aiv-cdn.net", "spotify.com", "scdn.co", "twitch.tv", "ttvnw.net", "tiktok.com", "tiktokcdn.com"}},
	{Key: "google", Label: "Google", Hint: "搜索、Gmail、Drive 等 Google 服务", Domains: []string{
		"google.com", "googleapis.com", "gstatic.com", "googleusercontent.com", "ggpht.com", "gmail.com", "google.com.hk", "withgoogle.com", "android.com", "gvt1.com", "gvt2.com"}},
	{Key: "telegram", Label: "Telegram", Domains: []string{"telegram.org", "t.me", "telegram.me", "telesco.pe", "tdesktop.com"},
		CIDRs: []string{"91.108.4.0/22", "91.108.8.0/22", "91.108.12.0/22", "91.108.16.0/22", "91.108.56.0/22", "149.154.160.0/20", "2001:b28:f23d::/48", "2001:67c:4e8::/48"}},
	{Key: "cn", Label: cnCategoryLabel(), Hint: "国内常用网站（dnsmasq-china-list）与国内 IP",
		RuleSets: []string{subout.CNDomainsRuleSetTag},
		GeoIP:    []string{"cn"}},
}

func aiDomains() []string {
	return []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com", "anthropic.com", "claude.ai", "claude.com", "claudeusercontent.com",
		"gemini.google.com", "aistudio.google.com", "generativelanguage.googleapis.com", "copilot.microsoft.com", "githubcopilot.com",
		"x.ai", "grok.com", "perplexity.ai", "mistral.ai", "poe.com", "huggingface.co", "openrouter.ai"}
}

// aiLoginDomains 是仅由「AI 专线」场景编排合并使用的登录鉴权域名，避免账号会话与 API 出口 IP 分裂。
func aiLoginDomains() []string {
	return []string{
		"accounts.google.com", "accounts.youtube.com", "myaccount.google.com",
		"oauth2.googleapis.com", "apis.google.com",
		"cloudcode-pa.googleapis.com", "daily-cloudcode-pa.googleapis.com",
		"auth.openai.com", "auth0.openai.com", "ab.chatgpt.com",
		"console.anthropic.com", "api.anthropic.com", "statsig.anthropic.com",
	}
}

// aiExtendedLoginDomains 是可按需并入 AI 专线的扩展验证域名。
func aiExtendedLoginDomains() []string {
	return []string{"challenges.cloudflare.com"}
}

// aiDemotedLoginDomains 是从 AI 登录域名降级、不再默认并入 AI 专线的域名，迁移与场景编排据此清理旧指向。
func aiDemotedLoginDomains() []string {
	return []string{"www.googleapis.com", "ssl.gstatic.com"}
}

func mergedAIDomains(includeCF bool) []string {
	groups := [][]string{aiDomains(), aiLoginDomains()}
	capHint := len(groups[0]) + len(groups[1])
	if includeCF {
		ext := aiExtendedLoginDomains()
		groups = append(groups, ext)
		capHint += len(ext)
	}
	seen := make(map[string]bool, capHint)
	out := make([]string, 0, capHint)
	for _, group := range groups {
		for _, d := range group {
			d = strings.ToLower(strings.TrimSpace(d))
			if d == "" || seen[d] {
				continue
			}
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// loadPolicy 读用户的代理设置（缺省为默认值），遇到损坏的 JSON 或编码错误时显式返回错误。
func loadPolicy(u *ent.User) (contracts.ProxyPolicy, error) {
	if u == nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("用户为空，无法读取代理策略")
	}
	var p contracts.ProxyPolicy
	if len(u.ProxyPolicy) > 0 {
		b, err := json.Marshal(u.ProxyPolicy)
		if err != nil {
			return contracts.ProxyPolicy{}, fmt.Errorf("编码代理策略失败: %w", err)
		}
		if err := json.Unmarshal(b, &p); err != nil {
			return contracts.ProxyPolicy{}, fmt.Errorf("解析代理策略失败: %w", err)
		}
	}
	return migratePolicyJSON(p.Normalized(), u.ProxyPolicy)
}

// policyMap 把 ProxyPolicy 编码成 JSON map，遇到编解码错误时显式返回错误。
func policyMap(p contracts.ProxyPolicy) (map[string]any, error) {
	var m map[string]any
	b, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("编码代理策略失败: %w", err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("解析代理策略映射失败: %w", err)
	}
	return m, nil
}

// ---- 类型 ----

// nodeType 是节点的类型：用建节点时的方案；没有方案（手填字段的旧节点）时按协议、安全层与传输归类。
type nodeType struct {
	Key, Label string
	Order      int
}

var protocolLabels = map[string]string{"vless": "VLESS", "vmess": "VMess", "trojan": "Trojan", "shadowsocks": "Shadowsocks", "hysteria2": "Hysteria2",
	"tuic": "TUIC", "wireguard": "WireGuard", "shadowtls": "ShadowTLS", "socks": "SOCKS5", "http": "HTTP"}

// typeIndex 在一次请求里缓存方案表。
type typeIndex map[string]Preset

func (s *Server) typeIndex(ctx context.Context) (typeIndex, error) {
	list, err := s.presets(ctx)
	if err != nil {
		s.tasks.note("driver-read", err)
		return nil, err
	}
	s.tasks.note("driver-read", nil)
	out := typeIndex{}
	for _, p := range list {
		out[p.ID] = p
	}
	return out, nil
}

func (s *Server) checkExitPolicyType(ctx context.Context, nodeID int, policyType string) error {
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if ent.IsNotFound(err) {
		return errors.New("exit_not_allowed")
	}
	if err != nil {
		slog.ErrorContext(ctx, "check exit policy type node lookup failed", "node_id", nodeID, "err", sanitizeReasonError(err))
		return wrapSentinelCause(newExitPinError(503, "query_failed", "查询节点类型失败，请稍后重试"), err)
	}
	ti, err := s.typeIndex(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "check exit policy type presets lookup failed", "node_id", nodeID, "err", sanitizeReasonError(err))
		return wrapSentinelCause(newExitPinError(503, "query_failed", "查询节点类型失败，请稍后重试"), err)
	}
	if ti.of(n).Key != policyType {
		return errors.New("exit_not_allowed")
	}
	return nil
}

func (s *Server) loadPolicyAndTypes(ctx context.Context, u *ent.User) (contracts.ProxyPolicy, typeIndex, error) {
	pol, err := loadPolicy(u)
	if err != nil {
		return contracts.ProxyPolicy{}, nil, err
	}
	ti, err := s.typeIndex(ctx)
	if err != nil {
		return contracts.ProxyPolicy{}, nil, err
	}
	return pol, ti, nil
}

func (s *Server) disabledTypesForCandidate(ctx context.Context, u *ent.User, cand subCandidate) (map[string]bool, typeIndex, error) {
	pol, _, err := s.effectivePolicy(ctx, u, cand.Policy, cand.ignoreOverride)
	if err != nil {
		return nil, nil, err
	}
	disabled := map[string]bool{}
	for _, t := range pol.Disabled {
		disabled[t] = true
	}
	ti, err := s.typeIndex(ctx)
	if err != nil {
		return nil, nil, err
	}
	return disabled, ti, nil
}

func (ti typeIndex) of(n *ent.Node) nodeType {
	if p, ok := ti[n.Preset]; ok && n.Preset != "" {
		return nodeType{Key: p.ID, Label: p.Name, Order: p.Order}
	}
	label := firstNonEmpty(protocolLabels[n.Protocol], n.Protocol)
	key := n.Protocol
	switch {
	case n.Security == "reality":
		label, key = label+" REALITY", key+"-reality"
	case n.Network == "ws":
		label, key = label+" WS", key+"-ws"
	case n.Security == "tls" && n.Protocol != "hysteria2" && n.Protocol != "tuic":
		label, key = label+" TLS", key+"-tls"
	}
	return nodeType{Key: key, Label: label, Order: 1000}
}

// ---- 节点状况与排序 ----

// nodeHealth：ok 可用；down 已知不可用（VPS 离线、配置应用失败、外部连不上、节点或出口实测失败）；unknown 没有足够的观测。
// 只决定能不能用；排先后看速率（见 rate_rank.go）。
type nodeHealth struct {
	Status string `json:"status"`
	Why    string `json:"why,omitempty"`
	CPU    *float64
}

func hostCPU(g *ent.Gate) *float64 {
	if g == nil || g.Host == nil {
		return nil
	}
	if v, ok := g.Host["cpu_percent"].(float64); ok {
		return &v
	}
	return nil
}

func (s *Server) healthOf(ctx context.Context, n *ent.Node, g *ent.Gate) nodeHealth {
	switch {
	case g == nil || g.Status != gate.StatusActive:
		return nodeHealth{Status: "down", Why: "VPS 已撤销"}
	case g.LastSeenAt == nil || time.Since(*g.LastSeenAt) >= gateOnlineTTL:
		return nodeHealth{Status: "down", Why: "VPS 离线"}
	case g.FailedRevision >= g.ConfigRevision && g.ConfigRevision > 0:
		return nodeHealth{Status: "down", Why: "VPS 配置应用失败"}
	case !n.Enabled:
		return nodeHealth{Status: "down", Why: "节点已停用"}
	}
	h := nodeHealth{Status: "unknown", CPU: hostCPU(g)}
	if state, why := s.nodeReadiness(ctx, n, g); state != "ready" {
		h.Why = why
		return h
	}
	o, ok := s.latestNodeObservation(ctx, n, g)
	switch {
	case !ok:
		h.Why = "还没有外部连接结果"
	case o.Status == "failed":
		return nodeHealth{Status: "down", Why: o.Why}
	case o.Status == "ok":
		h.Status = "ok"
	default:
		h.Why = o.Why
	}
	return h
}

func redactHealthWhy(h nodeHealth) string {
	switch {
	case h.Status == "ok":
		return ""
	case h.Why == "还没有外部连接结果":
		return h.Why
	case h.Status == "down":
		return "节点当前不可用"
	default:
		return "连接状态待确认"
	}
}

// subPlan 把代理设置转成订阅的输出计划。
func (s *Server) subPlan(ctx context.Context, p planned) (*subout.Plan, []subout.Item) {
	p.Policy = migrateProxyTargets(p.Policy)
	items := make([]subout.Item, len(p.Entries))
	for i, e := range p.Entries {
		items[i] = subout.Item{Link: e.URI, Type: e.Type, Ref: e.Ref, EdgeCandidateCode: e.EdgeCandidateCode, Health: p.Ranked[i].Health.Status, Auto: p.Ranked[i].Auto, Direct: !e.Chained, UDP: e.UDP}
	}
	plan := &subout.Plan{Groups: p.Policy.Groups, HiddenLines: p.Policy.HiddenLines, IntervalSec: p.Policy.Auto.RefreshMinutes * 60, UpdateSec: p.Policy.Auto.RefreshMinutes * 60, TestURL: subout.SubscriptionProbeURL}
	plan.InheritedGroupMinimums = p.InheritedGroupMinimums
	available := make(map[string]bool, len(p.Entries))
	for _, e := range p.Entries {
		available[e.Ref] = true
	}
	for _, e := range p.Source {
		if !available[e.Ref] {
			plan.ExcludedNodes = append(plan.ExcludedNodes, subout.NodeExclusion{
				Ref: e.Ref, Name: e.Name, Protocol: e.Protocol,
				ReasonCode: "node_unavailable", Reason: "节点当前不可用或已在代理设置中停用",
			})
		}
	}
	for _, g := range p.Policy.Groups {
		if g.Selector != nil && len(g.Members) == 0 {
			plan.ExcludedNodes = append(plan.ExcludedNodes, subout.NodeExclusion{
				Ref:        fmt.Sprintf("group:%d", g.ID),
				Name:       g.Name,
				ReasonCode: "ai_selector_empty",
				Reason:     "AI 专线暂无合格入口",
			})
		}
	}
	custom := p.Policy.Custom
	for _, e := range custom.Entries {
		if e.Enabled {
			plan.Custom = append(plan.Custom, subout.Rule{ID: e.ID, Kind: e.Kind, Values: []string{e.Value}, Target: e.Target, Bypass: e.Bypass})
		}
	}
	for _, c := range ruleCategories {
		if c.Key != "cn" {
			continue
		}
		target := "direct"
		if len(c.Domains) > 0 {
			plan.Rules = append(plan.Rules, subout.Rule{Kind: "domain_suffix", Values: c.Domains, Target: target, Label: c.Label})
		}
		if len(c.RuleSets) > 0 {
			plan.Rules = append(plan.Rules, subout.Rule{Kind: "rule_set", Values: c.RuleSets, Target: target, Label: c.Label})
		}
		if len(c.CIDRs) > 0 {
			plan.Rules = append(plan.Rules, subout.Rule{Kind: "ip_cidr", Values: c.CIDRs, Target: target, Label: c.Label})
		}
		for _, g := range c.GeoIP {
			plan.Rules = append(plan.Rules, subout.Rule{Kind: "geoip", Values: []string{g}, Target: target, Label: c.Label})
		}
	}
	return plan, items
}

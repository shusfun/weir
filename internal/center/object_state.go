package center

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

type objectWarning struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Reason string `json:"reason"`
}

type objectState struct {
	GateBlock  string          `json:"gate_block,omitempty"`
	Status     string          `json:"status"`
	Label      string          `json:"label,omitempty"`
	Reason     string          `json:"reason"`
	ObservedAt *time.Time      `json:"observed_at"`
	Next       []string        `json:"next"`
	Warnings   []objectWarning `json:"warnings"`
}

func (s objectState) MarshalJSON() ([]byte, error) {
	type alias objectState
	out := alias(s)
	if out.Warnings == nil {
		out.Warnings = []objectWarning{}
	}
	return json.Marshal(out)
}

func gateBlockOf(g *ent.Gate, now time.Time, restartHeld bool) string {
	switch {
	case g == nil:
		return "deleted"
	case g.Status == gate.StatusRevoked:
		return "revoked"
	case g.LastSeenAt == nil:
		return "unreported"
	case gateOfflineAt(g, now):
		return "offline"
	case g.ConfigRevision > 0 && g.FailedRevision >= g.ConfigRevision:
		return "failed"
	case g.AppliedRevision < g.ConfigRevision:
		if restartHeld {
			return "restart_window"
		}
		return "pending"
	default:
		return ""
	}
}

func gateObjectState(g *ent.Gate) objectState {
	return gateObjectStateAt(g, time.Now())
}

func gateObjectStateAt(g *ent.Gate, now time.Time) objectState {
	v := objectState{Next: []string{"connect"}, Warnings: []objectWarning{}}
	if g != nil {
		v.ObservedAt = g.LastSeenAt
	}
	// VPS 自身对象也带阻断档，控制台 VPS 卡片与节点共用 gateBlockOf 这一个口径，不在页面里按 status 反推。
	v.GateBlock = gateBlockOf(g, now, false)
	switch v.GateBlock {
	case "deleted":
		v.Status, v.Label, v.Reason, v.Next = "unavailable", "未知", "VPS 已删除", []string{}
		return v
	case "revoked":
		v.Status, v.Label, v.Reason, v.Next = "revoked", "已撤销", "设备身份已撤销，不能再获取配置", []string{"delete"}
	case "unreported":
		v.Status, v.Label, v.Reason, v.Next = "unknown", "未知", "VPS 尚未上报心跳", []string{"connect", "delete"}
	case "offline":
		v.Status, v.Label, v.Reason = "stale", "离线", "超过 90 秒没有收到心跳，当前运行状态未知"
	case "failed":
		v.Status, v.Label, v.Reason, v.Next = "failed", "应用失败", "最新配置应用失败，请查看回执原因", []string{"details", "retry"}
	case "pending":
		v.Status, v.Label, v.Reason, v.Next = "pending", "待生效", "配置已更新，等待 VPS 应用回执", []string{"details"}
	default:
		v.Status, v.Label, v.Reason, v.Next = "ok", "在线", "已收到心跳且配置已生效；节点连通性以各路径实测为准", []string{"details"}
	}
	if g.StateCorruptReason != "" || g.StateCorruptAt != nil {
		reason := g.StateCorruptReason
		if reason == "" {
			reason = contracts.GateStateCorruptDefaultReason
		}
		v.Warnings = append(v.Warnings, objectWarning{
			Code:   "gate_state_corrupt",
			Label:  "状态损坏",
			Reason: reason,
		})
	}
	return v
}

func (s *Server) nodeObjectState(ctx context.Context, n *ent.Node, g *ent.Gate) objectState {
	now := time.Now()
	restartHeld := g != nil && s.restartWindows().hasHold(g.ID)
	var state, why string
	var obs nodeObservation
	var hasObs bool
	var test *nodeTestResult
	if n.Enabled && gateBlockOf(g, now, restartHeld) == "" {
		state, why = s.nodeReadiness(ctx, n, g)
		if state == "ready" && !isRelayNode(n) && nodeHasEffectiveDirectRoute(n) {
			obs, hasObs = s.latestNodeObservation(ctx, n, g)
			test = s.loadNodeTest(ctx, n)
		}
	}
	return computeNodeObjectState(n, g, state, why, obs, hasObs, test, now, restartHeld)
}

func computeNodeObjectState(n *ent.Node, g *ent.Gate, state, why string, obs nodeObservation, hasObs bool, test *nodeTestResult, now time.Time, restartHeld bool) objectState {
	if !n.Enabled {
		return objectState{Status: "disabled", Label: "已停用", Reason: "节点已停用，不在订阅里", Next: []string{"enable"}}
	}
	v := gateObjectStateAt(g, now)
	// 告警属于 Gate 对象本身，节点状态只继承阻断结论，避免各分支有的带、有的不带。
	v.Warnings = nil
	if block := gateBlockOf(g, now, restartHeld); block != "" {
		v.GateBlock = block
		if block == "restart_window" {
			v.Status, v.Label, v.Reason, v.Next = "pending", "待低峰生效", "VPS 在线，配置等待低峰重启后生效", []string{"details"}
		}
		return v
	}
	if state != "ready" {
		v.Status, v.Label, v.Reason, v.Next = "unknown", "未知", why, []string{"details"}
		if state == "credentials" {
			v.Status, v.Label, v.Next = "pending", "待分配", []string{"authorize"}
		}
		if state == "pending" {
			v.Status, v.Label = "pending", "待生效"
		}
		if state == "uot_unsupported" {
			v.Status, v.Label = "failed", "不支持"
		}
		return v
	}
	if isRelayNode(n) {
		return objectState{Status: "ok", Label: "就绪", Reason: "中转节点通过内部加密 UoT 承载流量，已就绪", ObservedAt: g.LastSeenAt, Next: []string{"details"}}
	}
	for _, p := range nodePorts(n, g) {
		if p.Firewall == "blocked" {
			return objectState{Status: "failed", Label: "未放行", Reason: p.Why, ObservedAt: g.LastSeenAt, Next: []string{"details"}}
		}
	}
	// 进行中的手动实测优先展示「实测中」；已有明确结论或后台观测时统一服从 latestNodeObservation。
	if test != nil && (test.Status == "running" || test.Status == "pending") {
		return nodeTestObjectStateAt(test, now)
	}
	if hasObs {
		if obs.Source == "test" && obs.Test != nil {
			return nodeTestObjectStateAt(obs.Test, now)
		}
		if obs.Source == "reach" && obs.Reach != nil {
			return reachObjectStateAt(g, *obs.Reach, true, now)
		}
	}
	if test != nil && (test.Binding != "" || test.Status == "unknown") {
		return nodeTestObjectStateAt(test, now)
	}
	return reachObjectStateAt(g, reachResult{}, false, now)
}

func reachObjectStateAt(g *ent.Gate, r reachResult, ok bool, now time.Time) objectState {
	v := objectState{Status: "unknown", Label: "未知", Reason: "还没有当前配置的外部连接结果", Next: []string{"test"}}
	if colocated(g) {
		if ok && !r.At.IsZero() {
			v.ObservedAt = &r.At
		}
		v.Label = "本机未外测"
		v.Reason = "中心与这台 VPS 在同一台机器上，无法由中心验证外部连接；可在其他 VPS 上实测"
		v.Next = []string{"test", "details"}
		return v
	}
	if !ok {
		return v
	}
	v.ObservedAt = &r.At
	if r.At.IsZero() || now.Sub(r.At) > 15*time.Minute {
		v.Status, v.Reason = "stale", "外部连接观测已过期，请重新实测"
		return v
	}
	switch r.Status {
	case "ok":
		v.Status, v.Label, v.Reason = "partial", "可达", "中心协议延迟检查通过；完整下载与 UDP 能力以路径实测为准"
	case "failed":
		v.Status, v.Label, v.Reason = "failed", "连不上", "中心外部连接失败："+r.Why
	default:
		v.Reason = firstNonEmpty(r.Why, v.Reason)
	}
	return v
}

func nodeTestObjectState(result *nodeTestResult) objectState {
	return nodeTestObjectStateAt(result, time.Now())
}

func nodeTestObjectStateAt(result *nodeTestResult, now time.Time) objectState {
	v := objectState{Status: "unknown", Label: "未知", Reason: "当前配置尚无完整实测结果", ObservedAt: &result.At, Next: []string{"test", "details"}}
	switch {
	case result.Status == "running" || result.Status == "pending":
		v.Status, v.Label, v.Reason = "pending", "实测中", "等待协议连接与路径实测结果"
	case result.Status == "unknown":
		v.Reason = firstNonEmpty(result.Why, v.Reason)
	case result.At.IsZero() || now.Sub(result.At) > 5*time.Minute:
		v.Status, v.Label, v.Reason = "stale", "观测已过期", "路径实测已超过五分钟，请重新实测"
	case result.Status == "failed" || result.TCP.Status == "failed" || result.UDP.Status == "failed":
		v.Status, v.Label, v.Reason = "failed", "实测失败", "协议或路径实测未通过，请查看实测详情"
	case result.Status == "passed" && result.External == "passed" && result.TCP.Status == "passed" && result.UDP.Status == "passed":
		v.Status, v.Label, v.Reason = "ok", "实测通过", "当前配置的外部 TCP 协议连接与 UDP 往返均通过"
	case result.Status == "passed" && result.TCP.Status == "passed":
		v.Status, v.Label, v.Reason = "partial", "部分通过", "协议 TCP 连接通过；UDP 或公网独立观测尚未完整覆盖"
		if result.External == "passed" && result.UDP.Status == "not_applicable" {
			v.Label, v.Reason = "仅 TCP", "当前配置的外部 TCP 协议连接通过；此路径不提供 UDP"
		}
	}
	return v
}

func userObjectState(u *ent.User) objectState {
	v := objectState{Status: "ok", Label: "可使用", Reason: "账户已启用且授权期限有效", Next: []string{"details"}}
	switch {
	case !u.Enabled:
		v.Status, v.Label, v.Reason, v.Next = "disabled", "已停用", "账户已停用，订阅和节点均不可使用", []string{"enable"}
	case u.ExpiresAt != nil && !time.Now().Before(*u.ExpiresAt):
		v.Status, v.Label, v.Reason, v.Next = "failed", "已到期", "账户已到期，续期后恢复", []string{"renew"}
	case !u.Unlimited && u.Quota == 0:
		v.Status, v.Label, v.Reason, v.Next = "idle", "待分配额度", "尚未分配流量额度", []string{"renew", "details"}
	case !u.Unlimited && u.Used >= u.Quota:
		v.Status, v.Label, v.Reason, v.Next = "failed", "额度已用完", "没有可用流量额度", []string{"renew"}
	case !u.Unlimited && u.Quota > 0 && float64(u.Used)/float64(u.Quota) >= .9:
		v.Status, v.Label, v.Reason = "warning", "临近额度", "流量已使用至少 90%"
	case u.ExpiresAt != nil && time.Until(*u.ExpiresAt) < 7*24*time.Hour:
		v.Status, v.Label, v.Reason, v.Next = "warning", "即将到期", "账户将在七天内到期", []string{"renew"}
	}
	return v
}

func exitUsageState(e *ent.Exit, applied, kept, unknown int, centerOK bool, centerAt *time.Time) objectState {
	if e != nil && e.PinMode == entexit.PinModePendingRebind {
		reason := "原绑定入口 VPS 已删除，请重新绑定入口 VPS 或解除单源绑定"
		if trimmed := strings.TrimSpace(e.PinnedGateName); trimmed != "" {
			reason = fmt.Sprintf("原绑定入口 VPS「%s」已删除，请重新绑定入口 VPS 或解除单源绑定", trimmed)
		}
		return objectState{Status: "warning", Label: "待重新绑定", Reason: reason, Next: []string{"rebind", "details"}}
	}
	if e != nil && !e.Enabled {
		return objectState{Status: "disabled", Label: "已停用", Reason: "出口已停用", Next: []string{"enable", "details"}}
	}
	if applied+kept+unknown == 0 {
		if centerOK {
			return objectState{Status: "partial", Label: "仅中心测通", Reason: "中心实测通过，尚未在 VPS 上验证", ObservedAt: centerAt, Next: []string{"probe", "details"}}
		}
		if centerAt != nil {
			return objectState{Status: "unknown", Label: "未知", Reason: "尚未在 VPS 上使用；中心实测未通过", ObservedAt: centerAt, Next: []string{"probe", "details"}}
		}
		return objectState{Status: "unknown", Label: "未知", Reason: "尚未在 VPS 上使用，也没有实测", Next: []string{"probe", "details"}}
	}
	switch {
	case kept > 0:
		return objectState{Status: "partial", Label: "部分未替换", Reason: "有 VPS 仍使用上一次生效配置，详情里写明原因", Next: []string{"probe", "details"}}
	case unknown > 0:
		return objectState{Status: "unknown", Label: "部分未知", Reason: "有 VPS 还没有验证结果", Next: []string{"probe", "details"}}
	case applied > 0:
		return objectState{Status: "ok", Label: "已生效", Reason: "引用它的 VPS 都在使用当前连接参数", Next: []string{"details"}}
	default:
		return objectState{Status: "unknown", Label: "未知", Reason: "还没有可确认的使用结果", Next: []string{"details"}}
	}
}

func exitObjectState(e *ent.Exit, g *ent.Gate, p exitProbe, hasProbe bool) objectState {
	if !e.Enabled {
		return objectState{Status: "disabled", Label: "已停用", Reason: "出口已停用", Next: []string{"enable", "details"}}
	}
	v := gateObjectState(g)
	if v.Status != "ok" {
		return v
	}
	if e.Kind == "freedom" || e.Kind == "blackhole" {
		v.Label, v.Reason = "配置已生效", "本地出口配置已应用；外部连接能力以路径实测为准"
		return v
	}
	v = objectState{Status: "unknown", Label: "未知", Reason: "还没有当前出口的协议实测结果", Next: []string{"probe", "details"}}
	if !hasProbe {
		return v
	}
	v.ObservedAt = &p.At
	if p.At.IsZero() || time.Since(p.At) > 5*time.Minute {
		v.Status, v.Label, v.Reason = "stale", "观测已过期", "出口实测已超过五分钟，请重新实测"
	} else if !p.OK {
		v.Status, v.Label, v.Reason = "failed", "实测失败", "协议连接未通过，请查看实测详情"
	} else if p.Mode != "proxy" {
		v.Status, v.Label, v.Reason = "partial", "端口可达", "仅完成端口检查，协议握手与 UDP 未确认"
	} else if p.UDP == nil {
		v.Status, v.Label, v.Reason = "partial", "TCP 通过", "协议请求通过，UDP 能力未知"
	} else if !*p.UDP {
		v.Status, v.Label, v.Reason = "partial", "仅 TCP", "协议请求通过，UDP 实测未通过"
	} else {
		v.Status, v.Label, v.Reason = "ok", "实测通过", "协议请求与 UDP 实测均通过"
	}
	return v
}

func sourceObjectState(v *ent.SubSource, refreshHours int) objectState {
	state := objectState{Status: "unknown", Label: "未知", Reason: "还没有成功拉取记录", ObservedAt: v.FetchedAt, Next: []string{"refresh", "details"}}
	switch {
	case !v.Enabled:
		state.Status, state.Label, state.Reason, state.Next = "disabled", "已停用", "订阅源已停用", []string{"enable", "details"}
	case v.LastError != "":
		state.Status, state.Label, state.Reason = "failed", "刷新失败", "本次刷新未成功，请查看刷新详情"
		if v.FetchedAt != nil {
			state.Status, state.Label, state.Reason = "partial", "保留旧缓存", "本次刷新失败，保留上次成功缓存和时间；当前节点可用性未知"
		}
	case v.FetchedAt == nil || v.FetchedAt.IsZero():
	case v.NodeCount == 0:
		state.Status, state.Label, state.Reason = "warning", "没有节点", "最近一次成功拉取没有节点"
	case refreshHours > 0 && time.Since(*v.FetchedAt) > time.Duration(refreshHours)*time.Hour:
		state.Status, state.Label, state.Reason = "stale", "缓存已过期", "成功拉取时间已超过设定刷新周期，请重新刷新"
	default:
		state.Status, state.Label, state.Reason = "partial", "已缓存", "已有订阅节点缓存；协议连通性和 UDP 需按节点实测"
	}
	return state
}

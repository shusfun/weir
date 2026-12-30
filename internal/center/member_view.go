package center

import (
	"context"
	"log/slog"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const memberEntryGateLabel = "入口节点"

func memberRedactLiveGateState(st LiveGateState) LiveGateState {
	switch st.State {
	case "receiving":
		return LiveGateState{State: "receiving"}
	case "requested":
		return LiveGateState{State: "requested", Reason: "实时上报已请求，等待可计算速率的样本"}
	case "offline":
		return LiveGateState{State: "offline", Reason: "VPS 暂不可用"}
	case "unsupported":
		return LiveGateState{State: "unsupported", Reason: "当前入口暂不支持实时上报"}
	case "error":
		return LiveGateState{State: "error", Reason: "实时上报暂不可用"}
	default:
		return LiveGateState{State: st.State, Reason: "实时上报暂不可用"}
	}
}

func memberRedactLiveGateStates(states map[int]LiveGateState) map[int]LiveGateState {
	if len(states) == 0 {
		return states
	}
	out := make(map[int]LiveGateState, len(states))
	for gid, st := range states {
		out[gid] = memberRedactLiveGateState(st)
	}
	return out
}

func redactMemberNodeExit(e *mapExit) {
	if e == nil {
		return
	}
	e.Address = ""
	e.Bindings = nil
	e.Place = memberRedactPlace(e.Place)
	if e.Probe != nil {
		p := *e.Probe
		p.ExitIP = ""
		p.Error = ""
		e.Probe = &p
	}
}

func memberRedactPlaceWhy(why string) string {
	switch {
	case why == "":
		return ""
	case strings.HasPrefix(why, "定位数据里没有 "):
		return "IP 定位数据里没有该地址"
	case strings.HasSuffix(why, " 解析不到公网地址"):
		return "解析不到公网地址"
	case strings.HasSuffix(why, " 不是公网地址"):
		return "不是公网地址"
	case why == "没有地址",
		why == "IP 定位数据还没有下载",
		why == "地区未知",
		why == "没有出口",
		why == "VPS 不存在",
		why == "落地位置按测试位置分别记录",
		why == "还没有这台 VPS 的落地实测",
		why == "出口不可用",
		why == "缺少这台 VPS 的生效配置",
		why == "丢弃流量，不出去",
		why == "出口节点已不存在",
		why == "回显没有给出可解析的出口 IP",
		why == "中心没有记录公网地址，测不到落地 IP":
		return why
	default:
		// 其余非白名单说明（例如 geoip 下载错误详情）不得透出给普通用户。
		return "IP 定位数据暂不可用"
	}
}

func memberRedactPlace(p geoPlace) geoPlace {
	p.IP = ""
	p.Org = ""
	p.ASN = 0
	p.Why = memberRedactPlaceWhy(p.Why)
	return p
}

func (r nodeViewReader) memberNodeName(n *ent.Node, g *ent.Gate, e *ent.Exit) string {
	if n == nil {
		return memberEntryGateLabel
	}
	name := strings.TrimSpace(n.Name)
	gateName := ""
	if g != nil {
		gateName = strings.TrimSpace(g.Name)
	}
	isDefault := r.isDefaultDirectNodeName(n, g, e)
	containsGate := gateName != "" && strings.Contains(name, gateName)
	if name == "" || isDefault || containsGate {
		if n.Preset != "" {
			if preset, ok := r.preset(n.Preset); ok && strings.TrimSpace(preset.Name) != "" {
				return strings.TrimSpace(preset.Name)
			}
		}
		if tag := nodeShortTransportTag(n); tag != "" {
			return tag
		}
		return memberEntryGateLabel
	}
	return name
}

func (r nodeViewReader) memberExitSummary(e *ent.Exit, chainName string, gateID int, viewerID int) DisplaySummary {
	if e == nil {
		return DisplaySummary{Name: "出口未知", Kind: "unknown", Region: "地区未知"}
	}
	if e.OwnerUserID != nil && *e.OwnerUserID == viewerID {
		return r.exitSummaryOnGate(e, chainName, gateID)
	}
	var p geoPlace
	if e.Kind == "freedom" {
		if g, err := r.gate(exitGateID(e)); err == nil && g != nil {
			p = r.locate(g.PublicHost)
		} else {
			p = geoPlace{Why: "地区未知"}
		}
	} else if obs, ok := r.observedExitPlace(e, gateID); ok {
		p = obs
	} else {
		p = geoPlace{Why: "地区未知"}
	}
	p = memberRedactPlace(p)
	kind := string(e.Kind)
	name := exitKindLabel(kind)
	if kind == "freedom" {
		name = exitKindLabel("freedom")
	}
	return DisplaySummary{
		Name:    name,
		Kind:    kind,
		Region:  subscriptionPlace(p),
		Country: placeCountry(p),
	}
}

func (r nodeViewReader) memberNodeDisplayName(n *ent.Node, g *ent.Gate, e *ent.Exit, ch *ent.Chain, viewerID int) string {
	nodeName := r.memberNodeName(n, g, e)
	if e != nil && e.Kind != "freedom" {
		fallback := ""
		if ch != nil && e.PolicyType == "" {
			fallback = ch.Name
		}
		gid := 0
		if g != nil {
			gid = g.ID
		}
		summary := r.memberExitSummary(e, fallback, gid, viewerID)
		if e.OwnerUserID != nil && *e.OwnerUserID == viewerID {
			return formatRegionDisplayName(summary.Country, summary.Region, summary.Name)
		}
		return formatRegionDisplayName(summary.Country, summary.Region, nodeName)
	}
	var p geoPlace
	if g != nil {
		p = memberRedactPlace(r.locate(g.PublicHost))
	}
	return formatRegionDisplayName(placeCountry(p), subscriptionPlace(p), nodeName)
}

func (s *Server) memberNodeChoice(ctx context.Context, n *ent.Node, g *ent.Gate, ch *ent.Chain, viewerID int) map[string]any {
	return s.liveNodeViewReader(ctx).memberNodeChoice(n, g, ch, viewerID)
}

func (r nodeViewReader) memberNodeChoice(n *ent.Node, g *ent.Gate, ch *ent.Chain, viewerID int) map[string]any {
	eid := n.ExitID
	if ch != nil {
		eid = ch.ExitID
	}
	e, _ := r.exit(eid)
	nodeName := r.memberNodeName(n, g, e)
	displayName := r.memberNodeDisplayName(n, g, e, ch, viewerID)
	v := map[string]any{
		"id":           n.ID,
		"role":         string(n.Role),
		"name":         nodeName,
		"display_name": displayName,
		"protocol":     n.Protocol,
		"network":      n.Network,
		"security":     n.Security,
		"preset":       n.Preset,
	}
	if g != nil {
		v["place"] = memberRedactPlace(r.locate(g.PublicHost))
	}
	if e != nil {
		fallback := ""
		if ch != nil && e.PolicyType == "" {
			fallback = ch.Name
		}
		gid := 0
		if g != nil {
			gid = g.ID
		}
		v["exit_summary"] = r.memberExitSummary(e, fallback, gid, viewerID)
	}
	return v
}

func (r nodeViewReader) memberExitReferences(id int, viewerID int) ([]gin.H, error) {
	ns, cs, _, err := r.references(id)
	if err != nil {
		return nil, err
	}
	refs := []gin.H{}
	var viewer *ent.User
	if r.server != nil && r.server.Store != nil && viewerID > 0 {
		viewer, _ = r.server.Store.Ent.User.Get(r.ctx, viewerID)
	}
	for _, n := range ns {
		if !n.Enabled {
			continue
		}
		if viewer == nil || !userCanAccessNode(viewer, n) {
			continue
		}
		g, _ := r.gate(n.GateID)
		e, _ := r.exit(n.ExitID)
		refs = append(refs, gin.H{
			"type":    "node",
			"id":      n.ID,
			"name":    r.memberNodeName(n, g, e),
			"enabled": n.Enabled,
		})
	}
	for _, c := range cs {
		if c.UserID != viewerID {
			continue
		}
		refs = append(refs, gin.H{
			"type":    "chain",
			"id":      c.ID,
			"name":    c.Name,
			"owner":   c.UserID,
			"enabled": c.Enabled,
		})
	}
	return refs, nil
}

func sanitizeProbeSourceGate(probe any, redactExitFields bool) {
	p, ok := probe.(gin.H)
	if m, isMap := probe.(map[string]any); isMap {
		p, ok = gin.H(m), true
	}
	if !ok {
		return
	}
	if _, has := p["probe_source_gate_name"]; has {
		p["probe_source_gate_name"] = memberEntryGateLabel
	}
	// 非本人出口的实测落地定位也属管理员侧信息：与出口 IP、错误一起剥离 IP / 运营商 / ASN。
	if redactExitFields {
		delete(p, "exit_ip")
		delete(p, "error")
		sanitizeMemberPlace(p)
	}
}

func sanitizeMemberPlace(v gin.H) {
	switch p := v["place"].(type) {
	case geoPlace:
		v["place"] = memberRedactPlace(p)
	case map[string]any:
		delete(p, "ip")
		delete(p, "org")
		delete(p, "asn")
		if why, ok := p["why"].(string); ok {
			p["why"] = memberRedactPlaceWhy(why)
		}
	}
}

// sanitizeMemberExitView 统一剥离非管理员出口视图中的管理员侧信息（VPS 真名、财务信息、其他用户引用、管理员出口详情）。
// 用户自有出口（e.OwnerUserID == viewerID）保留备注、地址、端口、自身实测出口 IP；管理员出口仅保留类型与粗粒度地理位置。
func (s *Server) sanitizeMemberExitView(ctx context.Context, v gin.H, e *ent.Exit, viewerID int) gin.H {
	if v == nil {
		return nil
	}
	stripNonAdminExitFields(v)
	isOwn := e != nil && e.OwnerUserID != nil && *e.OwnerUserID == viewerID

	if e != nil && e.PinnedGateID != nil && *e.PinnedGateID > 0 {
		v["pinned_gate_name"] = memberEntryGateLabel
	} else {
		delete(v, "pinned_gate_name")
	}

	uses, _ := v["uses"].([]gin.H)
	probes, _ := v["probes"].([]gin.H)
	singleProbe, hasSingleProbe := v["probe"]
	allowedGates := map[int]bool{}
	// 无论出口归谁，普通用户只看中心实测与其授权 VPS 的实测，其余 VPS 的结果整条剔除，避免借 gate_id 枚举管理员 VPS。
	if len(probes) > 0 || len(uses) > 0 || hasSingleProbe {
		if u, uErr := s.Store.Ent.User.Get(ctx, viewerID); uErr != nil {
			slog.WarnContext(ctx, "sanitizeMemberExitView user lookup failed", "user_id", viewerID, "err", sanitizeReasonError(uErr))
		} else if nodes, nErr := s.userNodeIDs(ctx, u); nErr != nil {
			slog.WarnContext(ctx, "sanitizeMemberExitView user nodes lookup failed", "user_id", viewerID, "err", sanitizeReasonError(nErr))
		} else {
			for _, n := range nodes {
				if n != nil && n.Enabled {
					allowedGates[n.GateID] = true
				}
			}
		}
	}
	probes = sanitizeMemberExitProbes(v, uses, probes, singleProbe, hasSingleProbe, allowedGates, isOwn)
	sanitizeMemberExitApplications(v)
	delete(v, "gate_id")
	if isOwn {
		if e.Kind == "node" {
			// 目标节点属于管理员 VPS，即使链式出口记录归当前用户所有，也不得透出目标 VPS 地址、定位错误、绑定原因或实测出口 IP/错误。
			delete(v, "address")
			sanitizeMemberPlace(v)
			redactNodeProbe := func(p any) {
				sanitizeProbeSourceGate(p, true)
				if m := asGinMap(p); m != nil {
					sanitizeMemberPlace(m)
				}
			}
			if p, has := v["probe"]; has {
				redactNodeProbe(p)
			}
			for _, p := range probes {
				redactNodeProbe(p)
			}
			for _, item := range uses {
				switch item["status"] {
				case "applied":
					item["reason"] = "已生效"
				case "kept", "failed", "waiting":
					item["reason"] = "暂未生效"
				default:
					item["reason"] = "未知"
				}
				if p, has := item["probe"]; has {
					redactNodeProbe(p)
				}
			}
		}
		if refs, err := s.liveNodeViewReader(ctx).memberExitReferences(e.ID, viewerID); err == nil {
			v["references"] = refs
		} else {
			v["references"] = []gin.H{}
		}
		return v
	}

	// 管理员出口：只保留类型与粗粒度地区，不暴露备注、地址、端口、凭据状态、引用关系、绑定与源配置。
	for _, key := range []string{
		"remark", "address", "port", "username", "has_password", "has_link",
		"source", "resolved", "tag", "references", "uses", "probes", "policy_type",
		"pinned_gate_id", "pinned_gate_name", "pin_mode",
	} {
		delete(v, key)
	}
	sanitizeMemberPlace(v)
	kind := "unknown"
	if e != nil {
		kind = string(e.Kind)
	}
	if summary, ok := v["summary"].(DisplaySummary); ok {
		summary.Name = exitKindLabel(kind)
		v["summary"] = summary
	} else {
		v["summary"] = DisplaySummary{Name: exitKindLabel(kind), Kind: kind, Region: "地区未知"}
	}
	return v
}

func (s *Server) actorIsAdmin(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if acc, ok := c.Get("account"); ok {
		if u, ok := acc.(*ent.User); ok && u != nil {
			return u.Role == user.RoleAdmin
		}
	}
	return c.GetString("role") == string(user.RoleAdmin)
}

// memberSubscriptionNodeDisplayName 生成普通用户订阅输出里的节点显示名：
// 1. 用户自有非直连出口：保留地区与用户自己的备注/链名；
// 2. 管理员非直连出口：不暴露 VPS 名与管理员出口备注，显式节点名（不含 VPS 名）原样保留，默认名/含 VPS 名退回地区；
// 3. 直连节点：默认名或含 VPS 名退回地区（由 sub_names 沿用现有传输标签与序号避让逻辑），显式节点名原样保留。
func (r nodeViewReader) memberSubscriptionNodeDisplayName(n *ent.Node, g *ent.Gate, e *ent.Exit, ch *ent.Chain, viewerID int, defaultName bool) string {
	gateName := ""
	if g != nil {
		gateName = strings.TrimSpace(g.Name)
	}
	nodeName := ""
	if n != nil {
		nodeName = strings.TrimSpace(n.Name)
	}
	containsGate := gateName != "" && strings.Contains(nodeName, gateName)
	if e != nil && e.Kind != "freedom" {
		fallback := ""
		if ch != nil && e.PolicyType == "" {
			fallback = ch.Name
		}
		gid := 0
		if g != nil {
			gid = g.ID
		}
		summary := r.memberExitSummary(e, fallback, gid, viewerID)
		if e.OwnerUserID != nil && *e.OwnerUserID == viewerID {
			return formatRegionDisplayName(summary.Country, summary.Region, summary.Name)
		}
		if nodeName == "" || defaultName || containsGate {
			return formatRegionDisplayName(summary.Country, summary.Region, "")
		}
		return formatRegionDisplayName(summary.Country, summary.Region, nodeName)
	}
	var p geoPlace
	if g != nil {
		p = memberRedactPlace(r.locate(g.PublicHost))
	}
	if nodeName == "" || defaultName || containsGate {
		return formatRegionDisplayName(placeCountry(p), subscriptionPlace(p), "")
	}
	return formatRegionDisplayName(placeCountry(p), subscriptionPlace(p), nodeName)
}

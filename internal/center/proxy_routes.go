package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

// 代理接口统一按登录账号与 user 查询参数解析归属。
func (s *Server) proxyRoutes(auth, admin *gin.RouterGroup) {
	s.pendingExitRoutes(auth)
	auth.GET("/proxy/preview", s.previewSubscription)
	auth.GET("/proxy", func(c *gin.Context) { s.getProxy(c, false) })
	auth.POST("/proxy/groups", func(c *gin.Context) { s.writeProxyGroup(c, false) })
	auth.PUT("/proxy/groups/:group", func(c *gin.Context) { s.writeProxyGroup(c, false) })
	auth.DELETE("/proxy/groups/:group", func(c *gin.Context) { s.writeProxyGroup(c, false) })
	auth.POST("/proxy/migration/ack", func(c *gin.Context) { s.ackProxyMigration(c, false) })
	auth.PUT("/proxy", func(c *gin.Context) { s.putProxy(c, false) })
	auth.PUT("/proxy/custom", s.asJob("保存自定义清单", "已取消，清单保持原样", func(c *gin.Context) { s.putCustomRules(c, false) }))
	auth.POST("/proxy/custom/parse", func(c *gin.Context) { s.parseCustomList(c, false) })
	auth.POST("/proxy/custom/append", s.asJob("添加清单规则", "已取消，清单保持原样", func(c *gin.Context) { s.appendCustomEntries(c, false) }))
	auth.PATCH("/proxy/custom/entries/:entry", s.asJob("更新清单规则", "已取消，清单保持原样", func(c *gin.Context) { s.changeCustomEntry(c, false) }))
	auth.DELETE("/proxy/custom/entries/:entry", s.asJob("删除清单规则", "已取消，清单保持原样", func(c *gin.Context) { s.changeCustomEntry(c, false) }))
	auth.POST("/proxy/custom/entries/:entry/test", func(c *gin.Context) { s.testCustomEntry(c, false) })
	auth.POST("/proxy/custom/test", func(c *gin.Context) { s.testCustomRules(c, false) })
	auth.PUT("/proxy/types/:type/exit", s.asJob("给一类节点加出口", "已取消，出口保持原样", func(c *gin.Context) { s.putTypeExit(c, false) }))
	auth.DELETE("/proxy/types/:type/exit", func(c *gin.Context) { s.deleteTypeExit(c, false) })
}

func (s *Server) proxySubject(c *gin.Context, internal bool) (*ent.User, bool) {
	actor := c.MustGet("account").(*ent.User)
	raw := c.Query("user")
	if internal && c.Param("uid") != "" {
		raw = c.Param("uid")
	}
	if raw == "" {
		raw = itoa(actor.ID)
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_user")
		return nil, false
	}
	if actor.Role != user.RoleAdmin && id != actor.ID {
		s.audit(c, "proxy.denied", "user:"+itoa(id), "forbidden")
		failure(c, 403, "forbidden")
		return nil, false
	}
	u, err := s.Store.Ent.User.Get(c.Request.Context(), id)
	if ent.IsNotFound(err) {
		failure(c, 404, "user_not_found")
		return nil, false
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return nil, false
	}
	return u, true
}

// proxyType 是代理页里的一个类型：节点、是否放进订阅、统一出口。
type proxyType struct {
	nodeType
	nodes         []*ent.Node
	externalItems []catalogNode
}

// userTypes 把用户可用、已启用的节点与已授权机场节点按类型归类（按方案顺序）。
func (s *Server) userTypes(ctx context.Context, u *ent.User) ([]*proxyType, error) {
	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return nil, err
	}
	ti, err := s.typeIndex(ctx)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*proxyType{}
	var out []*proxyType
	for _, n := range sortedNodes(nodes) {
		if !n.Enabled {
			continue
		}
		t := ti.of(n)
		pt, ok := byKey[t.Key]
		if !ok {
			pt = &proxyType{nodeType: t}
			byKey[t.Key] = pt
			out = append(out, pt)
		}
		pt.nodes = append(pt.nodes, n)
	}
	catalog, err := s.nodeCatalog(ctx, u, false)
	if err != nil {
		return nil, err
	}
	for _, item := range catalog {
		if (item.Kind != "source" && item.Kind != "manual") || !item.Authorized || !item.Selected || item.State.Status == "unavailable" || item.State.Status == "disabled" {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(item.Protocol))
		if proto == "" {
			continue
		}
		key := "external:" + proto
		pt, ok := byKey[key]
		if !ok {
			pt = &proxyType{nodeType: nodeType{Key: key, Label: externalProtocolLabel(proto), Order: 2000}}
			byKey[key] = pt
			out = append(out, pt)
		}
		pt.externalItems = append(pt.externalItems, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

func (s *Server) policyChains(ctx context.Context, uid int, typ string) ([]*ent.Chain, error) {
	return s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(uid), chain.HasExitWith(entexit.PolicyTypeEQ(typ))).Order(ent.Asc(chain.FieldID)).All(ctx)
}

func (s *Server) getProxy(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	ctx := WithRevisionCause(c.Request.Context(), "proxy.group", c.GetInt("user_id"))
	u, err := s.refreshGroupInheritance(ctx, u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v, err := s.proxyViewWithOrigin(ctx, u, s.actorIsAdmin(c), siteOrigin)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, v)
}

func (s *Server) proxyView(ctx context.Context, u *ent.User, admin bool) (gin.H, error) {
	return s.proxyViewWithOrigin(ctx, u, admin, "")
}

func (s *Server) proxyViewWithOrigin(ctx context.Context, u *ent.User, admin bool, siteOrigin string) (gin.H, error) {
	types, err := s.userTypes(ctx, u)
	if err != nil {
		return nil, err
	}
	pol, err := loadPolicy(u)
	if err != nil {
		return nil, err
	}
	disabled := map[string]bool{}
	for _, t := range pol.Disabled {
		disabled[t] = true
	}
	gates := map[int]*ent.Gate{}
	var nodeIDs []int
	for _, t := range types {
		for _, n := range t.nodes {
			nodeIDs = append(nodeIDs, n.ID)
		}
	}
	now := time.Now()
	own, err := s.userRatesAt(ctx, u.ID, now)
	if err != nil {
		return nil, err
	}
	all, err := s.nodeRatesAt(ctx, nodeIDs, now)
	if err != nil {
		return nil, err
	}
	items := []gin.H{}
	for _, t := range types {
		if isExternalType(t.Key) {
			extNodes := make([]gin.H, 0, len(t.externalItems))
			for _, item := range t.externalItems {
				name := item.Name
				if !admin {
					name = memberExternalEntryName(item.Protocol)
				}
				extNodes = append(extNodes, gin.H{
					"ref":          item.Ref,
					"name":         name,
					"display_name": name,
					"protocol":     strings.ToLower(item.Protocol),
					"health":       "unknown",
					"why":          "机场直用路径未观测",
					"rate":         rateStat{},
				})
			}
			items = append(items, gin.H{"key": t.Key, "label": t.Label, "enabled": !disabled[t.Key], "nodes": extNodes, "online": 0, "missing_exit": []string(nil), "udp": nil})
			continue
		}
		chains, err := s.policyChains(ctx, u.ID, t.Key)
		if err != nil {
			return nil, err
		}
		byEntry := map[int]*ent.Chain{}
		for _, ch := range chains {
			byEntry[ch.EntryNodeID] = ch
		}
		nodes := []gin.H{}
		var missing []string
		online := 0
		reader := s.liveNodeViewReader(ctx)
		for _, n := range t.nodes {
			g, ok := gates[n.GateID]
			if !ok {
				err = s.checkFault("proxyViewWithOrigin.gateGet")
				if err == nil {
					g, err = s.Store.Ent.Gate.Get(ctx, n.GateID)
				}
				if err == nil {
					gates[n.GateID] = g
				} else if ent.IsNotFound(err) {
					gates[n.GateID] = nil
				} else {
					return nil, err
				}
			}
			h := s.healthOf(ctx, n, g)
			chainID := 0
			if ch := byEntry[n.ID]; ch != nil {
				chainID = ch.ID
				if p, ok := s.loadExitProbe(ctx, exitOwner(ch.ExitID)); ok && !p.OK && h.Status != "down" {
					h = nodeHealth{Status: "down", Why: "出口实测失败"}
				}
			} else if len(chains) > 0 {
				if admin {
					missing = append(missing, n.Name)
				} else {
					var ex *ent.Exit
					if n.ExitID > 0 {
						err = s.checkFault("proxyViewWithOrigin.readerExit")
						if err == nil {
							ex, err = reader.exit(n.ExitID)
						}
						if err != nil && !ent.IsNotFound(err) {
							return nil, err
						}
					}
					missing = append(missing, reader.memberNodeName(n, g, ex))
				}
			}
			if h.Status != "down" {
				online++
			}
			rate := pathRate(own, all, n.ID, chainID)
			var item gin.H
			if admin {
				item = s.nodeChoice(ctx, n, g, byEntry[n.ID])
				if g != nil {
					item["gate_id"], item["gate_name"] = g.ID, g.Name
				}
			} else {
				item = s.memberNodeChoice(ctx, n, g, byEntry[n.ID], u.ID)
			}
			why := h.Why
			if !admin {
				why = redactHealthWhy(h)
			}
			item["health"], item["why"], item["rate"] = h.Status, why, rate
			nodes = append(nodes, item)
		}
		v := gin.H{"key": t.Key, "label": t.Label, "enabled": !disabled[t.Key], "nodes": nodes, "online": online, "missing_exit": missing, "udp": typeUDP(s, ctx, t.nodes)}
		if len(chains) > 0 {
			if v["exit"], err = s.chainExitView(ctx, chains[0], u.ID, admin); err != nil {
				return nil, err
			}
		}
		items = append(items, v)
	}
	// 先计算 planned 以复用其 dailyEligibility，避免为 lines 再调一次 gateEligibilityBatch。
	preview, err := s.customPlanned(ctx, u, pol)
	if err != nil {
		return nil, err
	}
	lines, err := s.proxyLinesWithEligibility(ctx, u, admin, preview.dailyEligibility)
	if err != nil {
		return nil, err
	}
	lineNames := make(map[string]string, len(lines))
	for _, line := range lines {
		lineNames[line.Ref] = line.Name
	}
	// 名次仅供展示，客户端成员顺序由统一布局决定。
	ranking := []gin.H{}
	for i, e := range preview.Entries {
		if isExternalEntry(e) {
			continue
		}
		r := preview.Ranked[i]
		name := e.Name
		if !admin {
			if safeName, ok := lineNames[e.Ref]; ok && safeName != "" {
				name = safeName
			} else {
				name = memberEntryGateLabel
			}
		}
		why := r.Health.Why
		if !admin {
			why = redactHealthWhy(r.Health)
		}
		row := gin.H{"ref": e.Ref, "node_id": e.NodeID, "chain_id": e.ChainID, "name": name, "type": e.Type, "health": r.Health.Status, "why": why, "rate": r.Rate, "rank": r.Rank, "auto": r.Auto}
		if gateID, ok := preview.entryGate[e.Ref]; ok {
			if elig, ok := preview.dailyEligibility[gateID]; ok {
				// planEntriesFor 已过滤 g.Status != gate.StatusActive，进入 ranking 的条目均处于 active 状态。
				eligReasons, eligWarnings := eligibilityView(elig, admin, true)
				if len(eligReasons) > 0 {
					row["reasons"] = eligReasons
				}
				if len(eligWarnings) > 0 {
					row["warnings"] = eligWarnings
				}
			}
		}
		ranking = append(ranking, row)
	}
	sort.SliceStable(ranking, func(i, j int) bool {
		ri, rj := ranking[i]["rank"].(int), ranking[j]["rank"].(int)
		if (ri == 0) != (rj == 0) {
			return ri != 0
		}
		return ri < rj
	})
	minimums := groupInheritanceMinimums(u, pol)
	expanded := make(map[int][]string)
	for _, g := range preview.Policy.Groups {
		if g.Selector != nil {
			expanded[g.ID] = g.Members
		}
	}
	autoAvailable := false
	autoRefs := make(map[string]bool, len(preview.Ranked))
	for i, r := range preview.Ranked {
		if r.Auto {
			autoAvailable = true
			autoRefs[preview.Entries[i].Ref] = true
		}
	}
	airportAvailable := slices.ContainsFunc(preview.Entries, isExternalEntry)
	// 布局预览与订阅同口径：自动池取 planEntries 的资格结论，选择器组用展开后的成员。
	layoutGroups := slices.Clone(pol.Groups)
	for i := range layoutGroups {
		if layoutGroups[i].Selector != nil {
			layoutGroups[i].Members = expanded[layoutGroups[i].ID]
		}
	}
	protectedHosts, err := s.protectedHosts(ctx, siteOrigin)
	if err != nil {
		return nil, protectedHostsErr(err)
	}
	var minIndep *int
	if autoOptCfg, err := s.autoOptimizeSettings(ctx); err != nil {
		slog.WarnContext(ctx, "load auto-optimize settings for proxy groups failed", "err", sanitizeReasonError(err))
	} else {
		v := autoOptCfg.MinIndependentGates
		minIndep = &v
	}
	groups := proxyGroupsView(pol, lines, minimums, expanded, minIndep)
	custom := customView(pol, lines, minimums, expanded, autoAvailable, airportAvailable, protectedHosts)
	custom["revision"] = pol.Revision
	names, planItems := []string{}, []subout.Item{}
	usedNames := subout.ReservedGroupSet(layoutGroups)
	seenLineRefs := map[string]bool{}
	for _, line := range lines {
		if !line.Available {
			continue
		}
		seenLineRefs[line.Ref] = true
		base := line.Name
		if base == "" {
			base = line.Ref
		}
		names = append(names, subout.UniqueName(base, usedNames))
		planItems = append(planItems, subout.Item{Ref: line.Ref, Direct: !line.Chained, Auto: autoRefs[line.Ref]})
	}
	for _, e := range preview.Entries {
		if !isExternalEntry(e) || seenLineRefs[e.Ref] {
			continue
		}
		seenLineRefs[e.Ref] = true
		base := e.Name
		if base == "" {
			base = e.Ref
		}
		names = append(names, subout.UniqueName(base, usedNames))
		planItems = append(planItems, subout.Item{Ref: e.Ref, Type: e.Type, Direct: true, Auto: false})
	}
	plan := subout.Plan{Groups: layoutGroups, InheritedGroupMinimums: minimums, HiddenLines: pol.HiddenLines}
	layout, _ := plan.Layout(names, planItems)
	presets := []gin.H{}
	for _, rc := range ruleCategories {
		if rc.Key == "cn" || rc.Key == "final" {
			continue
		}
		presets = append(presets, gin.H{"key": rc.Key, "label": rc.Label, "domains": rc.Domains})
	}
	mode, followers, err := s.userProxyMode(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	pol.Custom = contracts.CustomRules{}
	out := gin.H{"user_id": u.ID, "policy": pol, "custom": custom, "types": items, "layout": layout, "presets": presets, "ranking": ranking, "allow_chain": u.AllowChain,
		"min_refresh": contracts.MinRefreshMinutes, "groups": groups, "lines": lines, "proxy_mode": mode}
	if admin {
		out["followers_count"] = followers
	}
	return out, nil
}

// chainExitView 与出口目录使用同一脱敏视图。
func (s *Server) chainExitView(ctx context.Context, ch *ent.Chain, viewerID int, admin bool) (gin.H, error) {
	e, err := s.Store.Ent.Exit.Get(ctx, ch.ExitID)
	if ent.IsNotFound(err) {
		return gin.H{"error": "出口未知"}, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := s.exitResourceView(ctx, e)
	if err != nil {
		return nil, err
	}
	nErr := s.checkFault("chainExitView.nodeGet")
	var entry *ent.Node
	if nErr == nil {
		entry, nErr = s.Store.Ent.Node.Get(ctx, ch.EntryNodeID)
	}
	if nErr == nil {
		if err := s.attachMatchingProbe(ctx, v, e.ID, entry.GateID); err != nil {
			return nil, err
		}
	} else if !ent.IsNotFound(nErr) {
		return nil, nErr
	}
	if admin {
		return v, nil
	}
	return s.sanitizeMemberExitView(ctx, v, e, viewerID), nil
}

type proxyRequest struct {
	Revision    *int                 `json:"revision"`
	Disabled    []string             `json:"disabled"`
	HiddenLines []string             `json:"hidden_lines"`
	Auto        contracts.AutoPolicy `json:"auto"`
}

func (s *Server) putProxy(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	var req proxyRequest
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	conflict, invalid, unprocessable := errors.New("proxy revision conflict"), errors.New("invalid settings"), errors.New("unprocessable settings")
	var code, detail string
	var dryUser *ent.User
	var dryPolicy contracts.ProxyPolicy
	isDry := c.GetBool(dryRunKey)
	err := s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(u.ID), func(ctx context.Context) error {
		latest, err := s.Store.Ent.User.Get(ctx, u.ID)
		if err != nil {
			return err
		}
		p, err := loadPolicy(latest)
		if err != nil {
			return err
		}
		if req.Revision == nil || *req.Revision != p.Revision {
			return conflict
		}
		if req.Auto.RefreshMinutes < 30 || req.Auto.RefreshMinutes > 1440 {
			code, detail = "invalid_refresh", "刷新间隔须为 30 至 1440 分钟"
			return invalid
		}
		types, err := s.userTypes(ctx, latest)
		if err != nil {
			return err
		}
		for _, key := range req.Disabled {
			if !slices.ContainsFunc(types, func(t *proxyType) bool { return t.Key == key }) {
				code, detail = "invalid_disabled", "请选择已授权的协议类型"
				return invalid
			}
		}
		lines, err := s.proxyLines(ctx, latest, s.actorIsAdmin(c))
		if err != nil {
			return err
		}
		grants, err := s.catalogGrants(ctx, latest.ID)
		if err != nil {
			return err
		}
		for _, ref := range req.HiddenLines {
			if subout.IsAirportRef(ref) {
				if !grants[ref] {
					code, detail = "invalid_hidden_lines", "机场节点未授权或已撤销，不能加入隐藏线路"
					return unprocessable
				}
				continue
			}
			if !slices.Contains(p.HiddenLines, ref) && !slices.ContainsFunc(lines, func(l proxyLine) bool { return l.Ref == ref }) {
				code, detail = "invalid_hidden_lines", "请选择已授权的线路"
				return invalid
			}
		}
		p.Disabled, p.HiddenLines, p.Auto = dedupeStr(req.Disabled), dedupeStr(req.HiddenLines), req.Auto
		p = p.Normalized()
		if isDry {
			dryUser = cloneUserCopy(latest)
			dryPolicy = clonePolicyForSnapshot(p)
			return nil
		}
		p.Revision++
		pm, err := policyMap(p)
		if err != nil {
			return err
		}
		u, err = latest.Update().SetProxyPolicy(pm).Save(ctx)
		return err
	})
	if errors.Is(err, conflict) {
		failure(c, 409, "proxy_revision_conflict")
		return
	}
	if errors.Is(err, unprocessable) {
		failDetail(c, 422, code, detail, nil)
		return
	}
	if errors.Is(err, invalid) {
		failDetail(c, 400, code, detail, nil)
		return
	}
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	if isDry {
		siteOrigin, oErr := s.siteOriginChecked(c)
		if oErr != nil {
			failInternal(c, 503, "settings_unavailable", oErr)
			return
		}
		impact, pErr := s.previewSubscriptionImpact(withProtectedSiteOrigin(ctx, siteOrigin), s.actorIsAdmin(c), []subCandidate{{
			User:   dryUser,
			Policy: &dryPolicy,
		}})
		if pErr != nil {
			failPreviewImpact(c, pErr)
			return
		}
		dryRun(c, dryResult{Preview: []string{"客户端下次更新订阅时生效，订阅地址不变"}, Impact: &impact})
		return
	}
	if c.Writer.Written() {
		return
	}
	s.audit(c, "proxy.update", "user:"+itoa(u.ID), "ok")
	if err := s.clearSubOverride(ctx, u.ID, "proxy.update"); err != nil {
		s.failClearSubOverride(c, err)
		return
	}
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v, err := s.proxyViewWithOrigin(ctx, u, s.actorIsAdmin(c), siteOrigin)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, v)
}

func dedupeStr(v []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range v {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// typeParam 找到用户可用的某个类型。
func (s *Server) typeParam(c *gin.Context, u *ent.User) (*proxyType, bool) {
	types, err := s.userTypes(c.Request.Context(), u)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return nil, false
	}
	for _, t := range types {
		if t.Key == c.Param("type") {
			return t, true
		}
	}
	failure(c, 404, "type_not_found")
	return nil, false
}

// putTypeExit 给一个类型的全部节点加同一个出口：每个节点一条链式代理（入口是这个节点），保存前逐个由入口 VPS 实测，
// 有一个不通就整体不保存并列出原因。出口是另一个节点时，那个节点自己作入口时跳过（不能经自己出去）。
// 以后新增的这类节点不会自动加出口，页面上会列出还没加的节点，再保存一次即可。
func (s *Server) putTypeExitNow(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	if !u.AllowChain {
		failure(c, 403, "chain_disabled")
		return
	}
	t, ok := s.typeParam(c, u)
	if !ok {
		return
	}
	if isExternalType(t.Key) {
		failDetail(c, 422, "type_exit_unsupported", "机场类型不支持设置统一出口", nil)
		return
	}
	var req struct {
		Exit     ExitSpec `json:"exit"`
		Revision *int     `json:"revision"`
	}
	if !bind(c, &req) {
		return
	}
	curPol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	if req.Revision == nil || *req.Revision != curPol.Revision {
		failure(c, 409, "proxy_revision_conflict")
		return
	}
	ctx := c.Request.Context()
	existingPre, err := s.policyChains(ctx, u.ID, t.Key)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	var existingExits []*ent.Exit
	for _, ch := range existingPre {
		eerr := s.checkFault("putTypeExitNow.existingExitGet")
		var ex *ent.Exit
		if eerr == nil {
			ex, eerr = s.Store.Ent.Exit.Get(ctx, ch.ExitID)
		}
		if eerr != nil {
			failInternal(c, 503, "query_failed", eerr)
			return
		}
		existingExits = append(existingExits, ex)
	}
	type planned struct {
		node        *ent.Node
		probe       *exitProbe
		displayName string
		chainName   string
	}
	gates := map[int]*ent.Gate{}
	for _, n := range t.nodes {
		if req.Exit.Kind == "node" && req.Exit.NodeID == n.ID {
			continue
		}
		for _, ex := range existingExits {
			if policyErr := checkExitPinPolicy(ex, n.GateID); policyErr != nil {
				failWithPinError(c, 409, policyErr)
				return
			}
		}
		g, e := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if e != nil {
			failInternal(c, 503, "query_failed", e)
			return
		}
		gates[n.GateID] = g
		if _, _, _, e = s.validateExitSelection(ctx, g, n.ID, &u.ID, 0, &req.Exit, true, c.MustGet("account").(*ent.User).Role == user.RoleAdmin, n.Kernel); e != nil {
			failWithPinError(c, 422, e)
			return
		}
	}
	isAdmin := s.actorIsAdmin(c)
	ownerIsAdmin := u.Role == user.RoleAdmin
	var reader nodeViewReader
	if !isAdmin || !ownerIsAdmin {
		reader = s.liveNodeViewReader(ctx)
	}
	var ok2 []planned
	var failed []gin.H
	var verificationFailures []error
	jobTitle(ctx, "给「"+t.Label+"」加出口")
	for i, n := range t.nodes {
		if req.Exit.Kind == "node" && req.Exit.NodeID == n.ID {
			continue
		}
		displayName, chainName := n.Name, n.Name
		if !isAdmin || !ownerIsAdmin {
			var ex *ent.Exit
			if n.ExitID > 0 {
				err = s.checkFault("putTypeExitNow.readerExit")
				if err == nil {
					ex, err = reader.exit(n.ExitID)
				}
				if err != nil && !ent.IsNotFound(err) {
					failInternal(c, 503, "query_failed", err)
					return
				}
			}
			safeName := reader.memberNodeName(n, gates[n.GateID], ex)
			if !isAdmin {
				displayName = safeName
			}
			if !ownerIsAdmin {
				chainName = safeName
			}
		}
		// 每个节点经出口的实测在 checkUserChain 里报步骤，这里给它加上是第几个节点
		pctx := jobPrefix(ctx, fmt.Sprintf("第 %d/%d 个节点（%s）· ", i+1, len(t.nodes), displayName))
		_, probe, err := s.checkUserChain(pctx, u, &chainRequest{EntryNodeID: n.ID, Exit: req.Exit}, admin)
		if err != nil {
			var verification exitVerificationError
			if errors.As(err, &verification) {
				verificationFailures = append(verificationFailures, fmt.Errorf("%s：%w", displayName, err))
			}
			code, detail, _ := strings.Cut(err.Error(), ": ")
			failed = append(failed, gin.H{"node_id": n.ID, "name": displayName, "code": code, "detail": detail})
			continue
		}
		ok2 = append(ok2, planned{node: n, probe: probe, displayName: displayName, chainName: chainName})
	}
	if len(failed) > 0 {
		if len(verificationFailures) > 0 && s.deferExitChange(c, exitVerificationError{errors.Join(verificationFailures...)}) {
			return
		}
		s.audit(c, "proxy.type_exit", "user:"+itoa(u.ID), "failed")
		failDetail(c, 422, "type_exit_failed", "有节点经这个出口连不通，没有保存", gin.H{"nodes": failed})
		return
	}
	if len(ok2) == 0 {
		failure(c, 400, "type_exit_no_nodes")
		return
	}
	if dryRun(c, dryResult{Preview: []string{t.Label + " 的 " + itoa(len(ok2)) + " 个节点改为经这个出口；订阅里这些节点换成经出口的版本"}}) {
		return
	}
	if !jobCommit(c) {
		return
	}
	existing, err := s.policyChains(ctx, u.ID, t.Key)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	byEntry := map[int]*ent.Chain{}
	for _, ch := range existing {
		byEntry[ch.EntryNodeID] = ch
	}
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	defer tx.Rollback()
	var shared, previous *ent.Exit
	for _, ch := range existing {
		e, eerr := tx.Exit.Get(ctx, ch.ExitID)
		if eerr != nil {
			failInternal(c, 500, "query_failed", eerr)
			return
		}
		previous = e
	}
	keep := map[int]bool{}
	for _, p := range ok2 {
		e := shared
		if e == nil {
			e, err = s.persistExit(ctx, tx.Client(), 0, &u.ID, t.Key, req.Exit, previous)
			if err != nil {
				failInternal(c, 500, "save_failed", err)
				return
			}
			shared = e
		}
		if err == nil {
			err = s.bindApplied(ctx, tx.Client(), e.ID, p.node.GateID, req.Exit, p.probe)
		}
		if err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
		var ch *ent.Chain
		if prev := byEntry[p.node.ID]; prev != nil {
			ch, err = tx.Chain.UpdateOneID(prev.ID).SetExitID(e.ID).SetEnabled(true).Save(ctx)
		} else {
			ch, err = tx.Chain.Create().SetUserID(u.ID).SetEntryNodeID(p.node.ID).SetName(truncate(p.chainName+" · 经"+exitKindLabel(req.Exit.Kind), 100)).SetExitID(e.ID).Save(ctx)
		}
		if err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
		keep[ch.ID] = true
	}
	bumpedDropped, errCode, err := s.dropPolicyChainsTx(ctx, tx, existing, keep, "save_failed")
	if err != nil {
		failInternal(c, 500, errCode, err)
		return
	}
	freshU, err := tx.User.Get(ctx, u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	pol, err := loadPolicy(freshU)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	pol.Revision++
	pm, err := policyMap(pol)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err = tx.User.UpdateOneID(u.ID).SetProxyPolicy(pm).Exec(ctx); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	for _, gid := range bumpedDropped {
		s.publishOperationRevision(ctx, gid)
	}
	if shared != nil {
		if err = s.refreshExit(ctx, shared, nil); err != nil {
			failInternal(c, 500, "source_exit_failed", err)
			return
		}
	}
	if err = s.afterChainChange(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	if _, perr := s.pruneUserGroupMembers(ctx, u.ID, nil); len(bumpedDropped) > 0 {
		s.noteProxyGroupPrune(perr)
	}
	s.audit(c, "proxy.type_exit", "user:"+itoa(u.ID), "ok")
	err = s.checkFault("putTypeExitNow.postSaveUserGet")
	if err == nil {
		u, err = s.Store.Ent.User.Get(ctx, u.ID)
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v, err := s.proxyViewWithOrigin(ctx, u, s.actorIsAdmin(c), siteOrigin)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, v)
}

// dropPolicyChainsTx 在事务内删除不在 keep 里的类型出口链、撤销凭据，并按 Gate 递增修订与记录待撤出口。
func (s *Server) dropPolicyChainsTx(ctx context.Context, tx *ent.Tx, chains []*ent.Chain, keep map[int]bool, failCode string) ([]int, string, error) {
	droppedRevokes := map[int][]int{}
	for _, ch := range chains {
		if keep[ch.ID] {
			continue
		}
		err := s.checkFault("dropPolicyChainsTx.nodeGet")
		var entryNode *ent.Node
		if err == nil {
			entryNode, err = tx.Node.Get(ctx, ch.EntryNodeID)
		}
		if err != nil {
			return nil, failCode, err
		}
		creds, err := tx.Credential.Query().Where(credential.ChainIDEQ(ch.ID)).All(ctx)
		if err == nil {
			err = revokeUserCredentials(ctx, tx.Client(), creds, credRevokeChainRemoved)
		}
		if err == nil {
			err = tx.Chain.DeleteOneID(ch.ID).Exec(ctx)
		}
		if err != nil {
			return nil, failCode, err
		}
		if ch.ExitID > 0 {
			droppedRevokes[entryNode.GateID] = append(droppedRevokes[entryNode.GateID], ch.ExitID)
		}
	}
	var bumpedDropped []int
	for gid := range droppedRevokes {
		bumpedDropped = append(bumpedDropped, gid)
	}
	bumpedDropped = dedupeSortedInts(bumpedDropped)
	if len(bumpedDropped) == 0 {
		return nil, "", nil
	}
	if err := lockActiveGates(ctx, tx.Client(), bumpedDropped...); err != nil {
		return nil, failCode, err
	}
	for _, gid := range bumpedDropped {
		ug, err := tx.Gate.UpdateOneID(gid).AddConfigRevision(1).Save(ctx)
		if err != nil {
			return nil, "sync_failed", err
		}
		if err := backfillTombstoneRevisionTx(ctx, tx, gid, ug.ConfigRevision); err != nil {
			return nil, failCode, err
		}
		for _, eid := range dedupeSortedInts(droppedRevokes[gid]) {
			if err := recordExitRevokePendingTx(ctx, tx, eid, gid, ug.ConfigRevision); err != nil {
				return nil, failCode, err
			}
		}
	}
	return bumpedDropped, "", nil
}

// deleteTypeExit 去掉类型出口：这类节点恢复直接出去。
func (s *Server) deleteTypeExitNow(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	var req struct {
		Revision *int `json:"revision"`
	}
	if !bind(c, &req) {
		return
	}
	curPol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	if req.Revision == nil || *req.Revision != curPol.Revision {
		failure(c, 409, "proxy_revision_conflict")
		return
	}
	ctx := c.Request.Context()
	typ := c.Param("type")
	chains, err := s.policyChains(ctx, u.ID, typ)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if len(chains) == 0 {
		failErr(c, 404, errors.New("type_exit_not_found"))
		return
	}
	if dryRun(c, dryResult{Preview: []string{"这类节点恢复直接从 VPS 出去"}}) {
		return
	}
	if !jobCommit(c) {
		return
	}
	gates, err := s.userGates(ctx, u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	defer tx.Rollback()
	bumpedDropped, errCode, err := s.dropPolicyChainsTx(ctx, tx, chains, nil, "delete_failed")
	if err != nil {
		failInternal(c, 500, errCode, err)
		return
	}
	freshU, err := tx.User.Get(ctx, u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	pol, err := loadPolicy(freshU)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	pol.Revision++
	pm, err := policyMap(pol)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err = tx.User.UpdateOneID(u.ID).SetProxyPolicy(pm).Exec(ctx); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	for _, gid := range bumpedDropped {
		s.publishOperationRevision(ctx, gid)
	}
	if err = s.afterChainChange(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	if err = s.bumpGates(ctx, gates); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	_, perr := s.pruneUserGroupMembers(ctx, u.ID, nil)
	s.noteProxyGroupPrune(perr)
	u, err = s.Store.Ent.User.Get(ctx, u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	s.audit(c, "proxy.type_exit_delete", "user:"+itoa(u.ID), "ok")
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v, err := s.proxyViewWithOrigin(ctx, u, s.actorIsAdmin(c), siteOrigin)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, v)
}

// setUserProxyMode 的用户编号取路由参数 :uid（与既有 /users/:uid 路由一致）。
func (s *Server) setUserProxyMode(c *gin.Context) {
	if !s.actorIsAdmin(c) {
		failure(c, 403, "forbidden")
		return
	}
	uid, err := strconv.Atoi(c.Param("uid"))
	if err != nil || uid <= 0 {
		failure(c, 400, "invalid_user")
		return
	}
	var req contracts.ProxyModeRequest
	if !bind(c, &req) {
		return
	}
	targetMode := strings.TrimSpace(req.Mode)
	if targetMode != contracts.ProxyModeInherit && targetMode != contracts.ProxyModeCustom {
		failure(c, 400, "invalid_mode")
		return
	}
	ctx := c.Request.Context()
	owner, err := s.globalOwner(ctx)
	if err != nil && !ent.IsNotFound(err) {
		failInternal(c, 503, "query_failed", err)
		return
	}
	errNotFound := errors.New("user not found")
	errOwnerFixed := errors.New("owner mode fixed")
	var resultMode string
	err = s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(uid), func(ctx context.Context) error {
		latest, err := s.Store.Ent.User.Get(ctx, uid)
		if ent.IsNotFound(err) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if owner != nil && latest.ID == owner.ID {
			return errOwnerFixed
		}
		policy, err := loadPolicy(latest)
		if err != nil {
			return err
		}
		fromMode := contracts.ProxyModeInherit
		if latest.Role == user.RoleAdmin {
			fromMode = contracts.ProxyModeCustom
			if targetMode == contracts.ProxyModeInherit {
				return errOwnerFixed
			}
		} else if policy.OverrideGlobal {
			fromMode = contracts.ProxyModeCustom
		}
		if fromMode == targetMode {
			resultMode = fromMode
			return nil
		}
		if targetMode == contracts.ProxyModeCustom {
			policy.OverrideGlobal = true
			policy.Revision++
		} else {
			policy.OverrideGlobal = false
			oldGroupNames := make(map[int]string, len(policy.Groups))
			for _, g := range policy.Groups {
				oldGroupNames[g.ID] = g.Name
			}
			boundLocalIDs := make(map[int]bool, len(policy.GroupInheritance))
			for _, b := range policy.GroupInheritance {
				boundLocalIDs[b.LocalID] = true
			}
			policy.Groups = slices.DeleteFunc(policy.Groups, func(g contracts.ProxyGroup) bool {
				return boundLocalIDs[g.ID]
			})
			keptGroups := make(map[int]bool, len(policy.Groups))
			for _, g := range policy.Groups {
				keptGroups[g.ID] = true
			}
			nextEntries := make([]contracts.CustomEntry, 0, len(policy.Custom.Entries))
			entriesChanged := false
			for _, e := range policy.Custom.Entries {
				if e.Inherited != nil {
					entriesChanged = true
					continue
				}
				if strings.HasPrefix(e.Target, "group:") {
					if gid, convErr := strconv.Atoi(strings.TrimPrefix(e.Target, "group:")); convErr == nil && !keptGroups[gid] {
						name := firstNonEmpty(oldGroupNames[gid], e.Target)
						e.Enabled = false
						e.Target = "proxy"
						e.Notice = fmt.Sprintf("原目标分组「%s」已不可用，规则已停用，请重新选择走向", name)
						entriesChanged = true
					}
				}
				nextEntries = append(nextEntries, e)
			}
			if entriesChanged {
				policy.Custom.Entries = nextEntries
				policy.Custom.Revision++
			}
			policy.GroupInheritance = nil
			policy.RejectedRules = nil
			policy.Revision++
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		pm, err := policyMap(policy)
		if err != nil {
			return err
		}
		updated, err := tx.User.UpdateOneID(latest.ID).SetProxyPolicy(pm).Save(ctx)
		if err != nil {
			return err
		}
		detail := traceDetail(c)
		detail["from"] = fromMode
		detail["to"] = targetMode
		if detail["trace_id"] == "" {
			detail["trace_id"] = taskTrace(ctx)
		}
		if err := tx.Audit.Create().
			SetActor(c.GetInt("user_id")).
			SetAction("proxy.mode").
			SetTarget("user:" + itoa(latest.ID)).
			SetResult("ok").
			SetIP(c.ClientIP()).
			SetDetail(detail).
			Exec(ctx); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if targetMode == contracts.ProxyModeInherit {
			syncCtx := WithRevisionCause(ctx, "proxy.mode", c.GetInt("user_id"))
			if _, err := s.syncGroupInheritanceLocked(syncCtx, updated.Unwrap(), true); err != nil {
				return err
			}
		}
		resultMode = targetMode
		return nil
	})
	if errors.Is(err, errNotFound) {
		failure(c, 404, "user_not_found")
		return
	}
	if errors.Is(err, errOwnerFixed) {
		failure(c, 400, "owner_mode_fixed")
		return
	}
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	c.JSON(200, gin.H{"ok": true, "proxy_mode": resultMode})
}

// userProxyMode 返回用户的代理清单模式（contracts.ProxyMode*）与跟随全局的普通用户数（只对 global_owner 有意义）。
func (s *Server) userProxyMode(ctx context.Context, uid int) (mode string, followers int, err error) {
	items, err := s.Store.Ent.User.Query().
		Select(user.FieldID, user.FieldRole, user.FieldCreatedAt, user.FieldAllNodes, user.FieldNodeIds, user.FieldProxyPolicy).
		Order(ent.Asc(user.FieldCreatedAt, user.FieldID)).
		All(ctx)
	if err != nil {
		return "", 0, err
	}
	_, totalFollowers, modes, err := computeProxyModes(items)
	if err != nil {
		return "", 0, err
	}
	mode, ok := modes[uid]
	if !ok {
		if _, gerr := s.Store.Ent.User.Get(ctx, uid); gerr != nil {
			return "", 0, gerr
		}
		return "", 0, &ent.NotFoundError{}
	}
	if mode == contracts.ProxyModeGlobalOwner {
		return mode, totalFollowers, nil
	}
	return mode, 0, nil
}

package center

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/subprofile"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const (
	defaultSearchGroupItems = 8
	maxSearchGroupItems     = 8
	maxSearchLimit          = 50
)

type searchItem struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Title    string    `json:"title"`
	Subtitle string    `json:"subtitle,omitempty"`
	Href     string    `json:"href"`
	Status   string    `json:"status,omitempty"`
	Ref      objectRef `json:"ref"`
}

type searchGroup struct {
	Kind  string       `json:"kind"`
	Label string       `json:"label"`
	Items []searchItem `json:"items"`
}

func (s *Server) searchRoutes(auth *gin.RouterGroup) {
	auth.GET("/search", s.commandSearch)
}

func searchTokens(raw string) []string {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(raw)))
	return parts
}

func matchesSearch(tokens []string, fields ...string) bool {
	if len(tokens) == 0 {
		return false
	}
	lowered := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			lowered = append(lowered, strings.ToLower(f))
		}
	}
	for _, tok := range tokens {
		found := false
		for _, f := range lowered {
			if strings.Contains(f, tok) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func joinNonEmpty(sep string, parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func parseSearchLimit(raw string) (int, bool) {
	if strings.TrimSpace(raw) == "" {
		return defaultSearchGroupItems, true
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 || n > maxSearchLimit {
		return 0, false
	}
	return n, true
}

func countSearchItems(groups []searchGroup) int {
	n := 0
	for _, g := range groups {
		n += len(g.Items)
	}
	return n
}

func (s *Server) commandSearch(c *gin.Context) {
	ctx := c.Request.Context()
	rawQ := strings.TrimSpace(c.Query("q"))
	if len(rawQ) > 200 {
		failure(c, 400, "invalid_query")
		return
	}
	limit, ok := parseSearchLimit(c.Query("limit"))
	if !ok {
		failure(c, 400, "invalid_query")
		return
	}
	isAdmin := c.GetString("role") == string(user.RoleAdmin)
	resultCount := 0
	var opErr error
	finish := operationStage(ctx, "command.search",
		"type", "all",
		"key_count", limit,
		"result_count", stageValue(func() slog.Value { return slog.IntValue(resultCount) }),
		"owner_filter_hit", !isAdmin,
	)
	defer func() { finish(opErr) }()

	tokens := searchTokens(rawQ)
	if len(tokens) == 0 {
		c.JSON(200, gin.H{"groups": []searchGroup{}})
		return
	}
	if isAdmin {
		groups, err := s.adminCommandSearch(c, tokens, limit)
		if err != nil {
			opErr = err
			failInternal(c, 503, "query_failed", err)
			return
		}
		resultCount = countSearchItems(groups)
		c.JSON(200, gin.H{"groups": groups})
		return
	}
	groups, err := s.userCommandSearch(c, tokens, limit)
	if err != nil {
		opErr = err
		failInternal(c, 503, "query_failed", err)
		return
	}
	resultCount = countSearchItems(groups)
	c.JSON(200, gin.H{"groups": groups})
}

func (s *Server) adminCommandSearch(c *gin.Context, tokens []string, limit int) ([]searchGroup, error) {
	ctx := c.Request.Context()
	now := time.Now()
	groups := make([]searchGroup, 0, 9)

	gates, err := s.Store.Ent.Gate.Query().Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	gateByID := make(map[int]*ent.Gate, len(gates))
	for _, g := range gates {
		gateByID[g.ID] = g
	}
	settingsByGate, usageByGate, trafficErr := s.readGateTrafficBatch(ctx, gates)

	var gateItems []searchItem
	for _, g := range gates {
		st := gateObjectStateAt(g, now)
		expStatus, _ := computeExpiry(g.ExpiresAt, now)
		tState := ""
		if trafficErr == nil {
			tState, _ = gateTrafficState(settingsByGate[g.ID], usageByGate[g.ID], now)
		}
		var kw []string
		kw = append(kw, st.Label, st.Status)
		if st.Status == "stale" || g.LastSeenAt == nil {
			kw = append(kw, "离线", "offline")
		}
		if st.Status == "failed" || st.Status == string(gate.StatusRevoked) || st.Status == "stale" || (g.ConfigRevision > 0 && g.FailedRevision >= g.ConfigRevision) {
			kw = append(kw, "异常")
		}
		switch expStatus {
		case "expired":
			kw = append(kw, "到期", "已到期", "过期", "异常")
		case "expiring":
			kw = append(kw, "到期", "即将到期")
		}
		if tState == "warning" || tState == "critical" {
			kw = append(kw, "流量", "流量告警", "异常")
		}
		if matchesSearch(tokens, g.Name, g.PublicHost, g.Hostname, g.ProviderName, g.Arch, g.Version, strings.Join(kw, " ")) {
			status := st.Status
			if status == "ok" && (tState == "critical" || expStatus == "expired") {
				status = "critical"
			} else if status == "ok" && (tState == "warning" || expStatus == "expiring") {
				status = "warning"
			}
			gateItems = append(gateItems, searchItem{
				ID:       itoa(g.ID),
				Kind:     "gate",
				Title:    g.Name,
				Subtitle: joinNonEmpty(" · ", firstNonEmpty(g.PublicHost, g.Hostname), g.ProviderName, st.Label),
				Href:     "/gates?gate=" + itoa(g.ID),
				Status:   status,
				Ref:      objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: g.Name},
			})
			if len(gateItems) >= limit {
				break
			}
		}
	}
	if len(gateItems) > 0 {
		groups = append(groups, searchGroup{Kind: "gate", Label: "VPS", Items: gateItems})
	}

	nodes, err := s.Store.Ent.Node.Query().Order(ent.Asc(node.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var nodeItems []searchItem
	for _, n := range nodes {
		g := gateByID[n.GateID]
		gateName := ""
		status := "unknown"
		var kw []string
		if !n.Enabled {
			status = "disabled"
			kw = append(kw, "已停用", "停用", "异常")
		} else if g != nil {
			gst := gateObjectStateAt(g, now)
			gateName = g.Name
			status = gst.Status
			if gst.Status != "ok" {
				kw = append(kw, "异常", gst.Label)
			} else {
				kw = append(kw, "启用", "正常")
			}
		}
		tagText := strings.Join(n.Tags, " ")
		if matchesSearch(tokens, n.Name, n.Protocol, n.Kernel, n.Preset, tagText, gateName, strings.Join(kw, " ")) {
			nodeItems = append(nodeItems, searchItem{
				ID:       itoa(n.ID),
				Kind:     "node",
				Title:    n.Name,
				Subtitle: joinNonEmpty(" · ", n.Protocol, n.Kernel, strings.Join(n.Tags, ", "), gateName),
				Href:     "/gates?node=" + itoa(n.ID),
				Status:   status,
				Ref:      objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: n.Name},
			})
			if len(nodeItems) >= limit {
				break
			}
		}
	}
	if len(nodeItems) > 0 {
		groups = append(groups, searchGroup{Kind: "node", Label: "节点", Items: nodeItems})
	}

	users, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	userByID := make(map[int]*ent.User, len(users))
	for _, u := range users {
		userByID[u.ID] = u
	}
	var userItems []searchItem
	for _, u := range users {
		st := userObjectState(u)
		kw := []string{st.Label, st.Status, string(u.Role)}
		if !u.Enabled || st.Status == "failed" {
			kw = append(kw, "异常")
		}
		if st.Label == "已到期" || st.Label == "即将到期" {
			kw = append(kw, "到期")
		}
		if st.Label == "额度已用完" || st.Label == "临近额度" {
			kw = append(kw, "流量", "额度")
		}
		if matchesSearch(tokens, u.Email, u.Name, strings.Join(kw, " ")) {
			title := firstNonEmpty(u.Name, u.Email)
			sub := st.Label
			if u.Name != "" {
				sub = joinNonEmpty(" · ", u.Email, st.Label)
			}
			userItems = append(userItems, searchItem{
				ID:       itoa(u.ID),
				Kind:     "user",
				Title:    title,
				Subtitle: sub,
				Href:     "/users?user=" + itoa(u.ID),
				Status:   st.Status,
				Ref:      objectRef{Type: "user", ID: u.ID, Key: itoa(u.ID), Name: title},
			})
			if len(userItems) >= limit {
				break
			}
		}
	}
	if len(userItems) > 0 {
		groups = append(groups, searchGroup{Kind: "user", Label: "用户", Items: userItems})
	}

	exits, err := s.Store.Ent.Exit.Query().Where(entexit.TagNEQ("direct")).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var exitItems []searchItem
	for _, e := range exits {
		kindLabel := exitKindLabel(string(e.Kind))
		expStatus, _ := computeExpiry(e.ExpiresAt, now)
		status := "ok"
		kw := []string{kindLabel, string(e.Kind), e.ProviderName}
		if !e.Enabled {
			status = "disabled"
			kw = append(kw, "已停用", "停用", "异常")
		} else if e.PinMode == entexit.PinModePendingRebind {
			status = "warning"
			kw = append(kw, "待重新绑定", "异常")
		} else {
			switch expStatus {
			case "expired":
				status = "failed"
				kw = append(kw, "已到期", "到期", "异常")
			case "expiring":
				status = "warning"
				kw = append(kw, "即将到期", "到期")
			}
		}
		if s.applyExitProbeHealth(ctx, e.ID, nodeHealth{Status: "ok"}).Status == "down" {
			if status == "ok" {
				status = "failed"
			}
			kw = append(kw, "实测失败", "异常")
		}
		addr := e.Address
		if addr != "" && e.Port > 0 {
			addr += ":" + itoa(e.Port)
		}
		title := firstNonEmpty(e.Remark, kindLabel+" #"+itoa(e.ID))
		if matchesSearch(tokens, e.Remark, addr, e.Address, e.ProviderName, strings.Join(kw, " ")) {
			exitItems = append(exitItems, searchItem{
				ID:       itoa(e.ID),
				Kind:     "exit",
				Title:    title,
				Subtitle: joinNonEmpty(" · ", kindLabel, addr, e.ProviderName),
				Href:     "/proxies?exit=" + itoa(e.ID),
				Status:   status,
				Ref:      objectRef{Type: "exit", ID: e.ID, Key: itoa(e.ID), Name: title},
			})
			if len(exitItems) >= limit {
				break
			}
		}
	}
	if len(exitItems) > 0 {
		groups = append(groups, searchGroup{Kind: "exit", Label: "落地代理", Items: exitItems})
	}

	pools, err := s.Store.Ent.EdgePool.Query().Order(edgepool.ByPosition(), edgepool.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	candsByPool := map[int][]*ent.EdgeCandidate{}
	if len(pools) > 0 {
		poolIDs := make([]int, 0, len(pools))
		for _, p := range pools {
			poolIDs = append(poolIDs, p.ID)
		}
		cands, cErr := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDIn(poolIDs...)).Order(edgecandidate.ByPriority(), edgecandidate.ByID()).All(ctx)
		if cErr != nil {
			return nil, cErr
		}
		for _, cd := range cands {
			candsByPool[cd.PoolID] = append(candsByPool[cd.PoolID], cd)
		}
	}
	var poolItems []searchItem
	for _, p := range pools {
		cands := candsByPool[p.ID]
		entryTexts := make([]string, 0, len(cands)*3+2)
		entryTexts = append(entryTexts, p.Name, "cf 优选 池 入口池")
		for _, cd := range cands {
			entryTexts = append(entryTexts, cd.Label, cd.Addr, cd.Code)
		}
		if matchesSearch(tokens, entryTexts...) {
			status := "ok"
			if len(cands) == 0 {
				status = "empty"
			}
			poolItems = append(poolItems, searchItem{
				ID:       itoa(p.ID),
				Kind:     "edge_pool",
				Title:    p.Name,
				Subtitle: fmt.Sprintf("%d 个候选", len(cands)),
				Href:     "/edge-pools?pool=" + itoa(p.ID),
				Status:   status,
				Ref:      objectRef{Type: "edge_pool", ID: p.ID, Key: itoa(p.ID), Name: p.Name},
			})
			if len(poolItems) >= limit {
				break
			}
		}
	}
	if len(poolItems) > 0 {
		groups = append(groups, searchGroup{Kind: "edge_pool", Label: "CF 优选池", Items: poolItems})
	}

	profiles, err := s.Store.Ent.SubProfile.Query().Order(ent.Asc(subprofile.FieldPosition), ent.Asc(subprofile.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var profileItems []searchItem
	for _, p := range profiles {
		expStatus, _ := computeExpiry(p.ExpiresAt, now)
		status := "ok"
		statusLabel := "已启用"
		kw := []string{"启用", "订阅组"}
		if !p.Enabled {
			status = "disabled"
			statusLabel = "已停用"
			kw = append(kw, "已停用", "停用", "异常")
		} else if expStatus == "expired" {
			status = "failed"
			statusLabel = "已到期"
			kw = append(kw, "已到期", "到期", "异常")
		} else if expStatus == "expiring" {
			status = "warning"
			statusLabel = "即将到期"
			kw = append(kw, "即将到期", "到期")
		}
		if matchesSearch(tokens, p.Name, statusLabel, status, strings.Join(kw, " ")) {
			profileItems = append(profileItems, searchItem{
				ID:       itoa(p.ID),
				Kind:     "profile",
				Title:    p.Name,
				Subtitle: statusLabel,
				Href:     "/subscriptions?tab=profiles&profile_detail=" + itoa(p.ID),
				Status:   status,
				Ref:      objectRef{Type: "profile", ID: p.ID, Key: itoa(p.ID), Name: p.Name},
			})
			if len(profileItems) >= limit {
				break
			}
		}
	}
	if len(profileItems) > 0 {
		groups = append(groups, searchGroup{Kind: "profile", Label: "订阅组", Items: profileItems})
	}

	links, err := s.Store.Ent.Link.Query().Order(ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var linkItems []searchItem
	for _, l := range links {
		owner := userByID[l.UserID]
		ownerName := ""
		st := "unknown"
		if owner != nil {
			ownerName = firstNonEmpty(owner.Name, owner.Email)
			st = windowState(owner, l, now)
		}
		label, kw := linkStateSearchText(st)
		title := firstNonEmpty(l.Name, "链接 #"+itoa(l.ID))
		if matchesSearch(tokens, title, ownerName, kw, "订阅链接") {
			linkItems = append(linkItems, searchItem{
				ID:       itoa(l.ID),
				Kind:     "link",
				Title:    title,
				Subtitle: joinNonEmpty(" · ", ownerName, label),
				Href:     "/links?user=" + itoa(l.UserID) + "&focus=link%3A" + itoa(l.ID),
				Status:   mapLinkState(st),
				Ref:      objectRef{Type: "link", ID: l.ID, Key: itoa(l.ID), Name: title, Owner: l.UserID},
			})
			if len(linkItems) >= limit {
				break
			}
		}
	}
	if len(linkItems) > 0 {
		groups = append(groups, searchGroup{Kind: "link", Label: "订阅链接", Items: linkItems})
	}

	chains, err := s.Store.Ent.Chain.Query().Order(ent.Asc(chain.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var chainItems []searchItem
	for _, ch := range chains {
		owner := userByID[ch.UserID]
		ownerName := ""
		if owner != nil {
			ownerName = firstNonEmpty(owner.Name, owner.Email)
		}
		status := "ok"
		statusLabel := "已启用"
		kw := []string{"链式代理", "chain", "启用"}
		if !ch.Enabled {
			status = "disabled"
			statusLabel = "已停用"
			kw = append(kw, "已停用", "停用", "异常")
		}
		if matchesSearch(tokens, ch.Name, ownerName, statusLabel, strings.Join(kw, " ")) {
			chainItems = append(chainItems, searchItem{
				ID:       itoa(ch.ID),
				Kind:     "chain",
				Title:    ch.Name,
				Subtitle: joinNonEmpty(" · ", ownerName, statusLabel),
				Href:     "/users?user=" + itoa(ch.UserID) + "&detail_tab=chains&focus=chain%3A" + itoa(ch.ID),
				Status:   status,
				Ref:      objectRef{Type: "chain", ID: ch.ID, Key: itoa(ch.ID), Name: ch.Name, Owner: ch.UserID},
			})
			if len(chainItems) >= limit {
				break
			}
		}
	}
	if len(chainItems) > 0 {
		groups = append(groups, searchGroup{Kind: "chain", Label: "链式代理", Items: chainItems})
	}

	routes, err := s.Store.Ent.Route.Query().Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var routeItems []searchItem
	for _, r := range routes {
		g := gateByID[r.GateID]
		gateName := ""
		if g != nil {
			gateName = g.Name
		}
		title := routeLabel(r)
		status := "ok"
		statusLabel := "已启用"
		kw := []string{"分流", "分流规则", "route", "启用"}
		if !r.Enabled {
			status = "disabled"
			statusLabel = "已停用"
			kw = append(kw, "已停用", "停用", "异常")
		}
		if matchesSearch(tokens, title, r.Domain, r.IP, gateName, statusLabel, strings.Join(kw, " ")) {
			routeItems = append(routeItems, searchItem{
				ID:       itoa(r.ID),
				Kind:     "route",
				Title:    title,
				Subtitle: joinNonEmpty(" · ", gateName, statusLabel),
				Href:     "/gates?gate=" + itoa(r.GateID) + "&view=routes&focus=route%3A" + itoa(r.ID),
				Status:   status,
				Ref:      objectRef{Type: "route", ID: r.ID, Key: itoa(r.ID), Name: title, Owner: r.GateID},
			})
			if len(routeItems) >= limit {
				break
			}
		}
	}
	if len(routeItems) > 0 {
		groups = append(groups, searchGroup{Kind: "route", Label: "分流规则", Items: routeItems})
	}

	return groups, nil
}

func linkStateSearchText(st string) (label string, keywords string) {
	switch st {
	case "active":
		return "可用", "可用 正常 启用 active"
	case "disabled":
		return "已停用", "已停用 停用 异常 disabled"
	case "expired":
		return "已到期", "已到期 到期 异常 expired"
	case "pending":
		return "未生效", "未生效 未开始 待生效 pending"
	default:
		return st, st
	}
}

func (s *Server) userCommandSearch(c *gin.Context, tokens []string, limit int) ([]searchGroup, error) {
	ctx := c.Request.Context()
	u := c.MustGet("account").(*ent.User)
	now := time.Now()
	groups := make([]searchGroup, 0, 4)

	links, err := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Order(ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var linkItems []searchItem
	for _, l := range links {
		st := windowState(u, l, now)
		label, kw := linkStateSearchText(st)
		title := firstNonEmpty(l.Name, "链接 #"+itoa(l.ID))
		if matchesSearch(tokens, title, kw) {
			linkItems = append(linkItems, searchItem{
				ID:       itoa(l.ID),
				Kind:     "link",
				Title:    title,
				Subtitle: label,
				Href:     "/links?focus=link%3A" + itoa(l.ID),
				Status:   st,
				Ref:      objectRef{Type: "link", ID: l.ID, Key: itoa(l.ID), Name: title, Owner: u.ID},
			})
			if len(linkItems) >= limit {
				break
			}
		}
	}
	if len(linkItems) > 0 {
		groups = append(groups, searchGroup{Kind: "link", Label: "订阅链接", Items: linkItems})
	}

	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return nil, err
	}
	reader := s.liveNodeViewReader(ctx)
	var nodeItems []searchItem
	for _, n := range sortedNodes(nodes) {
		if !n.Enabled {
			continue
		}
		g, _ := reader.gate(n.GateID)
		status := "ok"
		if g != nil {
			if gst := gateObjectStateAt(g, now); gst.Status != "ok" {
				status = gst.Status
			}
		}
		// 避免 nodeChoice() 将管理员出口备注或 VPS 真名泄露给普通用户（与 member_view.go 一致）。
		ex, _ := reader.exit(n.ExitID)
		title := reader.memberNodeName(n, g, ex)
		if matchesSearch(tokens, title, n.Protocol) {
			nodeItems = append(nodeItems, searchItem{
				ID:       itoa(n.ID),
				Kind:     "node",
				Title:    title,
				Subtitle: joinNonEmpty(" · ", n.Protocol, "入口节点"),
				Href:     "/my/nodes?focus=node%3A" + itoa(n.ID),
				Status:   status,
				Ref:      objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: title},
			})
			if len(nodeItems) >= limit {
				break
			}
		}
	}
	if len(nodeItems) > 0 {
		groups = append(groups, searchGroup{Kind: "node", Label: "我的节点", Items: nodeItems})
	}

	ownExits, err := s.Store.Ent.Exit.Query().Where(entexit.OwnerUserIDEQ(u.ID)).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var exitItems []searchItem
	for _, e := range ownExits {
		kindLabel := exitKindLabel(string(e.Kind))
		status := "ok"
		statusLabel := "已启用"
		kw := []string{kindLabel, string(e.Kind), "落地代理", "出口"}
		if !e.Enabled {
			status = "disabled"
			statusLabel = "已停用"
			kw = append(kw, "已停用", "停用", "异常")
		}
		title := firstNonEmpty(e.Remark, kindLabel+" #"+itoa(e.ID))
		// 普通用户搜索结果严格剥离 IP、端口、精确主机地址、备注凭据等敏感字段。
		if matchesSearch(tokens, title, strings.Join(kw, " ")) {
			exitItems = append(exitItems, searchItem{
				ID:       itoa(e.ID),
				Kind:     "exit",
				Title:    title,
				Subtitle: joinNonEmpty(" · ", kindLabel, statusLabel),
				Href:     "/my/exits?focus=exit%3A" + itoa(e.ID),
				Status:   status,
				Ref:      objectRef{Type: "exit", ID: e.ID, Key: itoa(e.ID), Name: title, Owner: u.ID},
			})
			if len(exitItems) >= limit {
				break
			}
		}
	}
	if len(exitItems) > 0 {
		groups = append(groups, searchGroup{Kind: "exit", Label: "我的出口", Items: exitItems})
	}

	ownChains, err := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID)).Order(ent.Asc(chain.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var chainItems []searchItem
	for _, ch := range ownChains {
		status := "ok"
		statusLabel := "已启用"
		kw := []string{"链式代理", "chain", "启用"}
		if !ch.Enabled {
			status = "disabled"
			statusLabel = "已停用"
			kw = append(kw, "已停用", "停用", "异常")
		}
		if matchesSearch(tokens, ch.Name, statusLabel, strings.Join(kw, " ")) {
			chainItems = append(chainItems, searchItem{
				ID:       itoa(ch.ID),
				Kind:     "chain",
				Title:    ch.Name,
				Subtitle: statusLabel,
				Href:     "/my/exits?focus=chain%3A" + itoa(ch.ID),
				Status:   status,
				Ref:      objectRef{Type: "chain", ID: ch.ID, Key: itoa(ch.ID), Name: ch.Name, Owner: u.ID},
			})
			if len(chainItems) >= limit {
				break
			}
		}
	}
	if len(chainItems) > 0 {
		groups = append(groups, searchGroup{Kind: "chain", Label: "链式代理", Items: chainItems})
	}

	return groups, nil
}

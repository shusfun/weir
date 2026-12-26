package center

import (
	"fmt"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	entnode "github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/user"
)

// 拓扑：Gate 详情里的只读配置关系图：用户 → 入口节点 → 路由（用户自建链式代理、服务端分流）→ 出口。
// 点击跳到对应资源，不在图上编辑。与 /linkmap 的实时关系分开：这里表达静态授权与路由优先级配置。

type topoNode struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"` // user / node / route / exit
	Role          string `json:"role,omitempty"`
	Label         string `json:"label"`
	Sub           string `json:"sub,omitempty"`
	Link          string `json:"link,omitempty"`
	Enabled       bool   `json:"enabled"`
	ObjectType    string `json:"object_type"`
	RawID         int    `json:"raw_id"`
	HasCredential *bool  `json:"has_credential,omitempty"`
	ToNode        int    `json:"to_node,omitempty"`
	ToGate        int    `json:"to_gate,omitempty"`
}

type topoEdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Kind     string `json:"kind"` // grant / default / route / chain / relay
	Priority *int   `json:"priority,omitempty"`
	Label    string `json:"label,omitempty"`
	Enabled  bool   `json:"enabled"`
}

func (s *Server) gateTopology(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	// Bulk load nodes once (also resolves cross-gate relay target nodes without N+1).
	allNodeRows, err := s.Store.Ent.Node.Query().Order(ent.Asc(entnode.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	allNodes := make(map[int]*ent.Node, len(allNodeRows))
	var nodes []*ent.Node
	var nodeIDs []int
	for _, n := range allNodeRows {
		allNodes[n.ID] = n
		if n.GateID == g.ID {
			nodes = append(nodes, n)
			nodeIDs = append(nodeIDs, n.ID)
		}
	}

	var creds []*ent.Credential
	var chains []*ent.Chain
	if len(nodeIDs) > 0 {
		creds, err = s.Store.Ent.Credential.Query().Where(
			credential.NodeIDIn(nodeIDs...),
			credential.InternalEQ(false),
			credential.UserIDNotNil(),
			credential.ProbeParentIDIsNil(),
		).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		chains, err = s.Store.Ent.Chain.Query().Where(chain.EntryNodeIDIn(nodeIDs...)).Order(ent.Asc(chain.FieldID)).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
	}
	rules, err := s.Store.Ent.Route.Query().Where(route.GateIDEQ(g.ID)).Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	userRows, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	usersByID := make(map[int]*ent.User, len(userRows))
	for _, u := range userRows {
		usersByID[u.ID] = u
	}

	exitIDSet := map[int]bool{}
	for _, n := range nodes {
		exitIDSet[n.ExitID] = true
	}
	for _, ch := range chains {
		exitIDSet[ch.ExitID] = true
	}
	for _, r := range rules {
		exitIDSet[r.ExitID] = true
	}
	exitIDs := keysOf(exitIDSet)
	exitsByID := make(map[int]*ent.Exit, len(exitIDs))
	if len(exitIDs) > 0 {
		exitRows, eErr := s.Store.Ent.Exit.Query().Where(entexit.IDIn(exitIDs...)).All(ctx)
		if eErr != nil {
			failInternal(c, 503, "query_failed", eErr)
			return
		}
		for _, e := range exitRows {
			exitsByID[e.ID] = e
		}
	}

	// Index credentials per (node, user) and per user across this gate.
	credOnNode := map[int]map[int]bool{}
	userHasCred := map[int]bool{}
	for _, cr := range creds {
		uid := *cr.UserID
		if credOnNode[cr.NodeID] == nil {
			credOnNode[cr.NodeID] = map[int]bool{}
		}
		credOnNode[cr.NodeID][uid] = true
		userHasCred[uid] = true
	}

	var out []topoNode
	var edges []topoEdge
	seen := map[string]int{}
	add := func(n topoNode) {
		if _, ok := seen[n.ID]; !ok {
			seen[n.ID] = len(out)
			out = append(out, n)
		}
	}
	addUser := func(u *ent.User) string {
		id := "user-" + itoa(u.ID)
		hasCred := userHasCred[u.ID]
		var subParts []string
		if !hasCred {
			subParts = append(subParts, "未建凭据")
		}
		if !u.Enabled {
			subParts = append(subParts, "已停用")
		}
		add(topoNode{
			ID:            id,
			Kind:          "user",
			Label:         firstNonEmpty(u.Name, u.Email),
			Sub:           joinNonEmpty(" · ", subParts...),
			Link:          "/users?user=" + itoa(u.ID),
			Enabled:       u.Enabled,
			ObjectType:    "user",
			RawID:         u.ID,
			HasCredential: boolPtr(hasCred),
		})
		return id
	}
	exitOf := func(id int) (topoNode, bool) {
		e := exitsByID[id]
		if e == nil {
			return topoNode{
				ID:         exitOwner(id),
				Kind:       "exit",
				Label:      "出口未知",
				Enabled:    false,
				ObjectType: "exit",
				RawID:      id,
				Link:       "/proxies?exit=" + itoa(id),
			}, false
		}
		sub := exitKindLabel(string(e.Kind))
		if !e.Enabled {
			sub += " · 已停用"
		}
		tn := topoNode{
			ID:         exitOwner(id),
			Kind:       "exit",
			Label:      firstNonEmpty(e.Remark, exitKindLabel(string(e.Kind))),
			Sub:        sub,
			Link:       "/proxies?exit=" + itoa(id),
			Enabled:    e.Enabled,
			ObjectType: "exit",
			RawID:      id,
		}
		if e.Kind == "node" && e.ExitNodeID != nil {
			tn.ToNode = *e.ExitNodeID
			if target := allNodes[*e.ExitNodeID]; target != nil {
				tn.ToGate = target.GateID
			}
		}
		return tn, e.Kind == "node"
	}

	nodeByID := make(map[int]*ent.Node, len(nodes))
	for _, n := range nodes {
		nodeByID[n.ID] = n
		nid := "node-" + itoa(n.ID)
		sub := n.Protocol + " :" + itoa(nodePort(n))
		if isRelayNode(n) {
			sub = "中转节点 · UoT"
		}
		if !n.Enabled {
			sub += " · 停用"
		}
		add(topoNode{
			ID:         nid,
			Kind:       "node",
			Role:       string(n.Role),
			Label:      n.Name,
			Sub:        sub,
			Link:       "/gates?node=" + itoa(n.ID),
			Enabled:    n.Enabled,
			ObjectType: "node",
			RawID:      n.ID,
		})

		// Include both users holding credentials on this node and users authorized without credentials yet.
		seenOnNode := map[int]bool{}
		for uid := range credOnNode[n.ID] {
			if u := usersByID[uid]; u != nil {
				seenOnNode[uid] = true
				userNodeID := addUser(u)
				edges = append(edges, topoEdge{
					From:    userNodeID,
					To:      nid,
					Kind:    "grant",
					Enabled: u.Enabled && n.Enabled,
				})
			}
		}
		for _, u := range userRows {
			if seenOnNode[u.ID] || !u.Enabled || !userCanAccessNode(u, n) {
				continue
			}
			userNodeID := addUser(u)
			edges = append(edges, topoEdge{
				From:    userNodeID,
				To:      nid,
				Kind:    "grant",
				Label:   "未建凭据",
				Enabled: u.Enabled && n.Enabled,
			})
		}

		ex, isRelay := exitOf(n.ExitID)
		add(ex)
		edgeKind, edgeLabel := "default", "默认出口"
		if isRelay {
			edgeKind, edgeLabel = "relay", "跨 VPS 中转"
		}
		edges = append(edges, topoEdge{
			From:     nid,
			To:       ex.ID,
			Kind:     edgeKind,
			Priority: intPtr(nodeRouteBase),
			Label:    edgeLabel,
			Enabled:  n.Enabled && ex.Enabled,
		})
	}

	// 用户自建链式代理：优先级 0，高于服务端分流与节点默认出口。
	for _, ch := range chains {
		u := usersByID[ch.UserID]
		if u == nil || !u.AllowChain {
			continue
		}
		entry := nodeByID[ch.EntryNodeID]
		entryEnabled := entry != nil && entry.Enabled
		cid := "chain-" + itoa(ch.ID)
		uid := addUser(u)
		chEnabled := ch.Enabled && u.Enabled && u.AllowChain
		sub := "优先级 #0 · 只对 " + firstNonEmpty(u.Name, u.Email)
		if !ch.Enabled {
			sub += " · 已停用"
		}
		add(topoNode{
			ID:         cid,
			Kind:       "route",
			Label:      "链式代理 " + ch.Name,
			Sub:        sub,
			Link:       "/users?user=" + itoa(ch.UserID) + "&detail_tab=chains",
			Enabled:    chEnabled,
			ObjectType: "chain",
			RawID:      ch.ID,
		})
		ex, isRelay := exitOf(ch.ExitID)
		add(ex)
		exitEdgeKind := "chain"
		if isRelay {
			exitEdgeKind = "relay"
		}
		edges = append(edges,
			topoEdge{From: uid, To: cid, Kind: "chain", Priority: intPtr(0), Label: ch.Name, Enabled: chEnabled},
			topoEdge{From: "node-" + itoa(ch.EntryNodeID), To: cid, Kind: "chain", Priority: intPtr(0), Label: "链式优先", Enabled: chEnabled && entryEnabled},
			topoEdge{From: cid, To: ex.ID, Kind: exitEdgeKind, Priority: intPtr(0), Enabled: chEnabled && ex.Enabled},
		)
	}

	// 服务端分流规则：优先级 1000 + priority。
	for _, r := range rules {
		rid := "route-" + itoa(r.ID)
		label := routeLabel(r)
		prio := adminRouteBase + r.Priority
		sub := fmt.Sprintf("优先级 #%d", prio)
		var scopedUser *ent.User
		if r.UserID != nil {
			scopedUser = usersByID[*r.UserID]
			if scopedUser != nil {
				sub += " · 只对 " + firstNonEmpty(scopedUser.Name, scopedUser.Email)
			}
		}
		if !r.Enabled {
			sub += " · 已停用"
		}
		add(topoNode{
			ID:         rid,
			Kind:       "route",
			Label:      label,
			Sub:        sub,
			Link:       "/gates?gate=" + itoa(g.ID) + "&view=routes",
			Enabled:    r.Enabled,
			ObjectType: "route",
			RawID:      r.ID,
		})
		ex, isRelay := exitOf(r.ExitID)
		add(ex)
		exitEdgeKind := "route"
		if isRelay {
			exitEdgeKind = "relay"
		}
		if scopedUser != nil {
			uid := addUser(scopedUser)
			edges = append(edges, topoEdge{
				From:     uid,
				To:       rid,
				Kind:     "route",
				Priority: intPtr(prio),
				Label:    label,
				Enabled:  r.Enabled && scopedUser.Enabled,
			})
		}
		edges = append(edges, topoEdge{
			From:     rid,
			To:       ex.ID,
			Kind:     exitEdgeKind,
			Priority: intPtr(prio),
			Enabled:  r.Enabled && ex.Enabled,
		})
		for _, n := range nodes {
			if r.NodeID == nil || *r.NodeID == n.ID {
				edges = append(edges, topoEdge{
					From:     "node-" + itoa(n.ID),
					To:       rid,
					Kind:     "route",
					Priority: intPtr(prio),
					Label:    label,
					Enabled:  r.Enabled && n.Enabled,
				})
			}
		}
	}
	if out == nil {
		out = []topoNode{}
	}
	if edges == nil {
		edges = []topoEdge{}
	}
	c.JSON(200, gin.H{"nodes": out, "edges": edges})
}

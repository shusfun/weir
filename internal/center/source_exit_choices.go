package center

import (
	"sort"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/subout"
)

// 链式代理可选的订阅源与机场节点列表。

// chainSources 列出链式代理出口可以选的订阅节点：
//   - 管理员（/admin/chain-sources，建节点的出口与分流规则）：全部订阅源及其节点名；
//   - 用户自建（/me/chain-sources，或管理员代建 /admin/users/:uid/chain-sources）：只有授权给该用户且当前可用的机场节点，
//     名称与该用户订阅里的机场命名一致，不带订阅源名称、地址、备注或节点原始备注。
func (s *Server) chainSources(c *gin.Context, admin bool) {
	ctx := c.Request.Context()
	type option struct {
		Kind  string             `json:"kind"` // source / catalog
		ID    int                `json:"id"`
		Ref   string             `json:"ref,omitempty"`
		Name  string             `json:"name"`
		Nodes []string           `json:"nodes"`
		Items []sourceNodeChoice `json:"node_items"`
	}
	choice := func(kind string, id int, name string, links []string) option {
		v := option{Kind: kind, ID: id, Name: name, Nodes: []string{}, Items: sourceNodeChoices(links)}
		for _, item := range v.Items {
			v.Nodes = append(v.Nodes, item.Name)
		}
		return v
	}
	out := []option{}
	var subject *ent.User
	if c.Param("uid") != "" {
		u, ok := s.subject(c, true)
		if !ok {
			return
		}
		subject = u
	} else if !admin {
		u, err := s.Store.Ent.User.Get(ctx, c.GetInt("user_id"))
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		subject = u
	}
	if subject == nil {
		srcs, err := s.Store.Ent.SubSource.Query().Order(ent.Asc("position"), ent.Asc("id")).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, src := range srcs {
			links, _ := kvCache{s}.Load(ctx, src.ID)
			out = append(out, choice("source", src.ID, firstNonEmpty(src.Name, "订阅源 #"+itoa(src.ID)), links))
		}
		c.JSON(200, gin.H{"items": out})
		return
	}
	nodes, err := s.nodeCatalog(ctx, subject, false)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	type candidate struct {
		node   catalogNode
		choice sourceNodeChoice
	}
	var candidates []candidate
	var entries []subscriptionEntry
	for _, n := range nodes {
		if !subout.IsAirportRef(n.Ref) || !n.Authorized || !n.Selected || n.State.Status == "unavailable" || n.State.Status == "disabled" {
			continue
		}
		items := sourceNodeChoices([]string{n.URI})
		if len(items) != 1 {
			continue
		}
		candidates = append(candidates, candidate{node: n, choice: items[0]})
		entries = append(entries, subscriptionEntry{Entry: Entry{Ref: n.Ref, Name: n.Name, Protocol: n.Protocol}, external: true})
	}
	// 用订阅的命名规则给普通用户命名：机场节点只显示「机场 · 协议」与重名序号。
	s.nameSubscriptionEntries(ctx, subject, entries)
	for i, cand := range candidates {
		name := entries[i].Name
		item := cand.choice
		item.Name = name
		out = append(out, option{Kind: "catalog", ID: cand.node.ID, Ref: cand.node.Ref, Name: name, Nodes: []string{name}, Items: []sourceNodeChoice{item}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	c.JSON(200, gin.H{"items": out})
}

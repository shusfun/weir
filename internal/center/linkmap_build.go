package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/user"
)

type linkMapBuilder struct {
	server         *Server
	ctx            context.Context
	admin          bool
	reader         nodeViewReader
	gates          map[int]*mapGate
	entGates       map[int]*ent.Gate
	nodes          map[int]*ent.Node
	exits          map[int]*ent.Exit
	bindingsByExit map[int][]*ent.ExitBinding
	bindingByKey   map[[2]int]*ent.ExitBinding
}

func routeLabel(r *ent.Route) string {
	switch {
	case r.Domain != "" && r.IP != "":
		return "域名 " + r.Domain + " · IP " + r.IP
	case r.Domain != "":
		return "域名 " + r.Domain
	case r.IP != "":
		return "IP " + r.IP
	default:
		return "全部流量"
	}
}

// buildLinkMap 生成链路页的实时快照。viewer 为 0 时是管理员视图（全部），否则只含这个用户的路径。
func (s *Server) buildLinkMap(ctx context.Context, viewer int) (*linkMap, error) {
	return s.buildLinkMapWithRange(ctx, viewer, "live")
}

// buildLinkMapWithRange 生成指定时间窗（live / 1h / 24h）的链路页快照。
func (s *Server) buildLinkMapWithRange(ctx context.Context, viewer int, rng string) (*linkMap, error) {
	admin := viewer == 0
	m := &linkMap{Admin: admin, Geo: s.geoDB().Status(), Gates: []*mapGate{}, Exits: []*mapExit{}, Paths: []*mapPath{},
		index: liveIndex{keys: map[int]map[string]string{}, tags: map[int]map[string]string{}, members: map[int]map[string][]string{}}}
	gs, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	ns, err := s.Store.Ent.Node.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make(map[int]*ent.Node, len(ns))
	for _, n := range ns {
		nodes[n.ID] = n
	}
	gates, entGates := make(map[int]*mapGate, len(gs)), make(map[int]*ent.Gate, len(gs))
	geoCache := map[string]geoPlace{}
	locateCached := func(host string) geoPlace {
		if p, ok := geoCache[host]; ok {
			return p
		}
		p := s.locate(ctx, host)
		geoCache[host] = p
		return p
	}
	for _, g := range gs {
		entGates[g.ID] = g
		mg := &mapGate{ID: g.ID, Name: g.Name, Online: g.LastSeenAt != nil && time.Since(*g.LastSeenAt) < gateOnlineTTL, Place: locateCached(g.PublicHost), Nodes: []mapNode{}}
		if admin {
			v := s.gateView(g)
			mg.Host, mg.State, mg.LastError, mg.Kernels, mg.Version, mg.LastSeen = g.Host, v["state"].(string), g.LastError, g.KernelsRunning, g.Version, g.LastSeenAt
		}
		gates[g.ID] = mg
	}
	q := s.Store.Ent.Credential.Query().Where(credential.InternalEQ(false), credential.UserIDNotNil(), credential.ProbeParentIDIsNil())
	if !admin {
		q = q.Where(credential.UserIDEQ(viewer))
	}
	creds, err := q.Order(ent.Asc(credential.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	userIDs, linkIDs, chainIDs := make([]int, 0, len(creds)), make([]int, 0, len(creds)), make([]int, 0, len(creds))
	for _, c := range creds {
		if c.UserID != nil {
			userIDs = append(userIDs, *c.UserID)
		}
		if c.LinkID != nil {
			linkIDs = append(linkIDs, *c.LinkID)
		}
		if c.ChainID != nil {
			chainIDs = append(chainIDs, *c.ChainID)
		}
	}
	users, err := nodeViewMap(userIDs, func(ids []int) ([]*ent.User, error) {
		return s.Store.Ent.User.Query().Where(user.IDIn(ids...)).All(ctx)
	}, func(u *ent.User) int { return u.ID })
	if err != nil {
		return nil, err
	}
	links, err := nodeViewMap(linkIDs, func(ids []int) ([]*ent.Link, error) {
		return s.Store.Ent.Link.Query().Where(link.IDIn(ids...)).All(ctx)
	}, func(l *ent.Link) int { return l.ID })
	if err != nil {
		return nil, err
	}
	chains, err := nodeViewMap(chainIDs, func(ids []int) ([]*ent.Chain, error) {
		return s.Store.Ent.Chain.Query().Where(chain.IDIn(ids...)).All(ctx)
	}, func(ch *ent.Chain) int { return ch.ID })
	if err != nil {
		return nil, err
	}
	allExits, err := s.Store.Ent.Exit.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, err
	}
	exitsByID := make(map[int]*ent.Exit, len(allExits))
	for _, e := range allExits {
		exitsByID[e.ID] = e
	}
	allBindings, err := s.Store.Ent.ExitBinding.Query().Order(ent.Asc(exitbinding.FieldExitID), ent.Asc(exitbinding.FieldGateID)).All(ctx)
	if err != nil {
		return nil, err
	}
	bindingsByExit := map[int][]*ent.ExitBinding{}
	bindingByKey := make(map[[2]int]*ent.ExitBinding, len(allBindings))
	for _, eb := range allBindings {
		bindingsByExit[eb.ExitID] = append(bindingsByExit[eb.ExitID], eb)
		bindingByKey[[2]int{eb.ExitID, eb.GateID}] = eb
	}
	var rules []*ent.Route
	if admin {
		rules, err = s.Store.Ent.Route.Query().Where(route.EnabledEQ(true)).Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
	}

	// Collect all KV probe keys and traffic-day keys once to avoid per-object KV round trips.
	today := todayTrafficDay(time.Now())
	kvKeySet := map[string]bool{}
	addProbeKey := func(eid, gid int) {
		if eid > 0 && gid > 0 {
			kvKeySet[exitProbeKey(exitProbeLocationOwner(exitOwner(eid), "gate", gid))] = true
		}
	}
	for _, eb := range allBindings {
		addProbeKey(eb.ExitID, eb.GateID)
	}
	for _, n := range ns {
		addProbeKey(n.ExitID, n.GateID)
	}
	for _, ch := range chains {
		if n := nodes[ch.EntryNodeID]; n != nil {
			addProbeKey(ch.ExitID, n.GateID)
		}
	}
	for _, r := range rules {
		addProbeKey(r.ExitID, r.GateID)
	}
	for _, c := range creds {
		kvKeySet["traffic-day:"+today+":"+itoa(c.ID)] = true
	}
	kvKeys := make([]string, 0, len(kvKeySet))
	for k := range kvKeySet {
		kvKeys = append(kvKeys, k)
	}
	var kvMap map[string]string
	kvOK := true
	if len(kvKeys) > 0 {
		kvMap, err = s.Store.KV.MGet(ctx, kvKeys...)
		if err != nil {
			kvOK = false
			kvMap = map[string]string{}
		}
	} else {
		kvMap = map[string]string{}
	}

	snap := &nodeViewSnapshot{
		nodes:      nodes,
		gates:      entGates,
		exits:      exitsByID,
		bindings:   bindingByKey,
		kv:         kvMap,
		exitPlaces: map[int]geoPlace{},
		geoCache:   geoCache,
	}
	if !admin {
		if err = s.populateSnapPresets(ctx, snap); err != nil {
			return nil, err
		}
	}
	b := &linkMapBuilder{
		server:         s,
		ctx:            ctx,
		admin:          admin,
		reader:         nodeViewReader{server: s, ctx: ctx, now: time.Now(), snapshot: snap},
		gates:          gates,
		entGates:       entGates,
		nodes:          nodes,
		exits:          exitsByID,
		bindingsByExit: bindingsByExit,
		bindingByKey:   bindingByKey,
	}

	exits := map[string]*mapExit{}
	addExit := func(e *mapExit) *mapExit {
		if old, ok := exits[e.ID]; ok {
			return old
		}
		exits[e.ID] = e
		m.Exits = append(m.Exits, e)
		return e
	}
	paths := map[string]*mapPath{}
	pathCreds := map[string][]int{}
	nodeUsers := map[int]map[int]bool{}
	for _, c := range creds {
		n := nodes[c.NodeID]
		if n == nil || !n.Enabled || gates[n.GateID] == nil {
			continue
		}
		u := users[*c.UserID]
		if u == nil || !u.Enabled {
			continue
		}
		var l *ent.Link
		if c.LinkID != nil {
			l = links[*c.LinkID]
			if l == nil || !l.Enabled {
				continue
			}
		}
		var ch *ent.Chain
		if c.ChainID != nil {
			ch = chains[*c.ChainID]
			if ch == nil || !ch.Enabled || !u.AllowChain {
				continue
			}
		}
		linkID, linkName := 0, ""
		if l != nil {
			linkID = l.ID
			linkName = firstNonEmpty(l.Name, "链接 #"+itoa(l.ID))
		}
		pid := fmt.Sprintf("p:%d:%d:%d", u.ID, linkID, n.ID)
		if ch != nil {
			pid += ":" + itoa(ch.ID)
		}
		p := paths[pid]
		if p == nil {
			nodeName := n.Name
			if !admin {
				nodeName = b.reader.memberNodeName(n, entGates[n.GateID], exitsByID[n.ExitID])
			}
			p = &mapPath{
				ID:     pid,
				UserID: u.ID,
				User:   firstNonEmpty(u.Name, u.Email),
				LinkID: linkID,
				Link:   linkName,
				NodeID: n.ID,
				Node:   nodeName,
				GateID: n.GateID,
				Route:  "direct",
			}
			var e *mapExit
			if ch != nil {
				p.ChainID, p.Chain, p.Route = ch.ID, ch.Name, "chain"
				e = addExit(b.chainExit(ch, n.GateID))
			} else {
				e = addExit(b.nodeChainExit(n))
				if e.Kind != "direct" {
					p.Route = "nodechain"
				}
			}
			p.ExitID = e.ID
			paths[pid] = p
			m.Paths = append(m.Paths, p)
		}
		pathCreds[pid] = append(pathCreds[pid], c.ID)
		if m.index.keys[n.GateID] == nil {
			m.index.keys[n.GateID] = map[string]string{}
		}
		m.index.keys[n.GateID][c.StatsKey] = pid
		if nodeUsers[n.ID] == nil {
			nodeUsers[n.ID] = map[int]bool{}
		}
		nodeUsers[n.ID][u.ID] = true
	}
	entry := map[int]bool{}
	for _, p := range m.Paths {
		entry[p.GateID] = true
	}
	if admin {
		// 管理员：没有人用的节点也画出来（出口照常），以及分流规则指向的出口。
		for _, n := range ns {
			if n.Enabled && gates[n.GateID] != nil {
				entry[n.GateID] = true
				addExit(b.nodeChainExit(n))
			}
		}
		for _, r := range rules {
			if gates[r.GateID] == nil {
				continue
			}
			e := b.mapStoredExit(r.ExitID, r.GateID)
			exitID := addExit(e).ID
			m.Rules = append(m.Rules, mapRule{
				ID:       r.ID,
				GateID:   r.GateID,
				Priority: adminRouteBase + r.Priority,
				Domain:   r.Domain,
				IP:       r.IP,
				Enabled:  r.Enabled,
				Label:    routeLabel(r),
				ExitID:   exitID,
				NodeID:   r.NodeID,
				UserID:   r.UserID,
			})
		}
	} else {
		if entryIDs := keysOf(entry); len(entryIDs) > 0 {
			m.Hidden, _ = s.Store.Ent.Route.Query().Where(route.EnabledEQ(true), route.Or(route.UserIDIsNil(), route.UserIDEQ(viewer)), route.GateIDIn(entryIDs...)).Count(ctx)
		}
	}
	s.finishLinkMap(ctx, m, admin, b.reader, exitsByID, gates, entGates, ns, allExits, entry, nodeUsers, pathCreds, kvMap, kvOK, today)
	if err := s.populateClientPlaces(ctx, m, viewer, rng, nodes, creds, links, users); err != nil {
		return nil, err
	}
	return m, nil
}

func keysOf(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// finishLinkMap：节点列表、出口标签索引、用户版的脱敏、今天的流量、用户列表、未用出口与版本号。
func (s *Server) finishLinkMap(ctx context.Context, m *linkMap, admin bool, reader nodeViewReader, exitsByID map[int]*ent.Exit, gates map[int]*mapGate, entGates map[int]*ent.Gate, ns []*ent.Node, allExits []*ent.Exit, entry map[int]bool, nodeUsers map[int]map[int]bool, pathCreds map[string][]int, kvMap map[string]string, kvOK bool, today string) {
	mine := map[int]bool{}
	for _, p := range m.Paths {
		mine[p.NodeID] = true
	}
	for _, n := range ns {
		g := gates[n.GateID]
		if g == nil || !admin && !mine[n.ID] || admin && !n.Enabled && !entry[n.GateID] {
			continue
		}
		nodeName := n.Name
		if !admin {
			nodeName = reader.memberNodeName(n, entGates[n.GateID], exitsByID[n.ExitID])
		}
		mn := mapNode{ID: n.ID, Role: string(n.Role), Name: nodeName, Protocol: n.Protocol, Network: n.Network, Security: n.Security, Port: nodePort(n), Enabled: n.Enabled}
		if admin {
			mn.Kernel, mn.Ports, mn.Users = n.Kernel, nodePorts(n, entGates[n.GateID]), len(nodeUsers[n.ID])
			if obs, ok := s.latestNodeObservation(ctx, n, entGates[n.GateID]); ok {
				mn.Reach = obs.toReachResult()
			}
		}
		g.Nodes = append(g.Nodes, mn)
		g.Entry = true
	}
	need := map[int]bool{}
	for k := range entry {
		need[k] = true
	}
	if admin {
		for id := range gates {
			need[id] = true // 管理员：还没有节点的 VPS 也画出来
		}
	}
	usedExitRefs := map[int]bool{}
	for _, e := range m.Exits {
		usedExitRefs[e.ExitRef] = true
		if !admin && e.Owner == "admin" {
			redactExit(e)
		}
		if e.ToGate > 0 {
			need[e.ToGate] = true
		}
		if admin {
			s.indexExit(m, e)
		}
	}
	if admin {
		for _, e := range allExits {
			if e.Tag == "direct" || e.OwnerUserID != nil || !e.Enabled || usedExitRefs[e.ID] {
				continue
			}
			m.UnusedExits = append(m.UnusedExits, mapUnusedExit{
				ID:     e.ID,
				Label:  firstNonEmpty(e.Remark, exitKindLabel(string(e.Kind))),
				Kind:   string(e.Kind),
				Remark: e.Remark,
			})
		}
	}
	for _, id := range keysOf(need) {
		g := gates[id]
		if g == nil {
			continue
		}
		if !admin {
			// 普通用户：入口与出口落点 VPS 均剥离名称、IP、运营商与 ASN，仅保留粗粒度地理位置。
			g.Name = "入口节点"
			g.Place = memberRedactPlace(g.Place)
		}
		m.Gates = append(m.Gates, g)
	}
	m.index.gates = keysOf(entry)
	for _, p := range m.Paths {
		if !kvOK {
			continue
		}
		var sum int64
		for _, cid := range pathCreds[p.ID] {
			if raw, ok := kvMap["traffic-day:"+today+":"+itoa(cid)]; ok {
				var v int64
				fmt.Sscan(raw, &v)
				sum += v
			}
		}
		p.TodayBytes = &sum
	}
	if admin {
		byUser := map[int]*mapUser{}
		for _, p := range m.Paths {
			u := byUser[p.UserID]
			if u == nil {
				u = &mapUser{ID: p.UserID, Name: p.User}
				byUser[p.UserID] = u
			}
			u.Paths = append(u.Paths, p.ID)
		}
		for _, id := range sortedKeys(byUser) {
			m.Users = append(m.Users, *byUser[id])
		}
	}
	h := sha256.New()
	for _, g := range m.Gates {
		fmt.Fprintf(h, "g%d:%s:%d;", g.ID, g.Name, len(g.Nodes))
	}
	for _, e := range m.Exits {
		fmt.Fprintf(h, "e%s:%s:%d;", e.ID, e.Label, len(e.Members))
	}
	for _, p := range m.Paths {
		fmt.Fprintf(h, "p%s:%s:%s;", p.ID, p.Link, p.ExitID)
	}
	for _, r := range m.Rules {
		fmt.Fprintf(h, "r%d:%d:%t:%s;", r.ID, r.Priority, r.Enabled, r.ExitID)
	}
	m.Version = hex.EncodeToString(h.Sum(nil))[:16]
}

func sortedKeys[T any](m map[int]T) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// indexExit 记下出口在 Gate 配置里的标签，实时计数据此对应到这条线；一组的成员是「标签-m序号」。
func (s *Server) indexExit(m *linkMap, e *mapExit) {
	if e.tag == "" {
		return
	}
	g := e.FromGate
	if m.index.tags[g] == nil {
		m.index.tags[g] = map[string]string{}
		m.index.members[g] = map[string][]string{}
	}
	m.index.tags[g][e.tag] = e.ID
	if e.Group {
		m.index.members[g][e.ID] = nil
		for i := range e.Members {
			m.index.members[g][e.ID] = append(m.index.members[g][e.ID], fmt.Sprintf("%s-m%d", e.tag, i+1))
		}
	}
}

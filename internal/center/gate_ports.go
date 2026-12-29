package center

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	portMin                      = 20000
	portMax                      = 60000
	edgeBackendPortsResourceKind = "edge-backend-ports"
)

// reservedPorts 避免 pickPort（20000–60000）的随机端口与默认保留端口冲突。
// Cloudflare 优选回源使用 cfEdgePorts（2053、8443、2083、2087、2096），其中 8443 仅对普通随机分配保留。
var reservedPorts = map[int]bool{22: true, 80: true, 443: true, 8080: true, 8443: true, 19810: true}

// gateOwnPorts 是本项目在该 Gate 上已分配的端口（节点入站 + 统计端口）。
func (s *Server) gateOwnPorts(ctx context.Context, g *ent.Gate) (map[int]bool, error) {
	return s.gateOwnPortsDB(ctx, s.Store.Ent, g)
}

func (s *Server) gateOwnPortsDB(ctx context.Context, db *ent.Client, g *ent.Gate) (map[int]bool, error) {
	own := map[int]bool{}
	nodes, err := db.Node.Query().Where(node.GateIDEQ(g.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if p := nodePort(n); p > 0 {
			own[p] = true
		}
	}
	managed, err := s.gateManagedPortsDB(ctx, db, g)
	if err != nil {
		return nil, err
	}
	for port := range managed {
		own[port] = true
	}
	return own, nil
}

func (s *Server) gateManagedPortsDB(ctx context.Context, db *ent.Client, g *ent.Gate) (map[int]bool, error) {
	own := map[int]bool{}
	if g.XrayStatsPort > 0 {
		own[g.XrayStatsPort] = true
	}
	if g.SingboxStatsPort > 0 {
		own[g.SingboxStatsPort] = true
	}
	_, bridges, err := s.loadOutboundBridges(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for _, b := range bridges {
		own[b.Port] = true
	}
	_, observers, err := s.loadDomainObservers(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for _, o := range observers {
		own[o.Port] = true
	}
	shaperPorts, err := exitShaperManagedPorts(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for _, p := range shaperPorts {
		own[p] = true
	}
	probe, err := readBrowserConfig(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	if probe != nil {
		own[probe.Plan.Port], own[probe.Plan.RTCPort] = true, true
	}
	rows, err := db.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.OwnerIDEQ(g.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		p, err := decodeUoT(row)
		if err != nil {
			return nil, err
		}
		own[p.Port] = true
	}
	_, edgeBackends, err := s.loadEdgeBackendPortsDB(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for _, port := range edgeBackends {
		if port > 0 {
			own[port] = true
		}
	}
	return own, nil
}

// numberOf 读取 JSON 字段里的整数：刚保存的实体是 int，从数据库读回的是 float64。
func numberOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// foreignPorts 是 Gate 上报正在监听、但不是本项目分配的端口（x-ui、nginx 等其他程序）。
func foreignPorts(g *ent.Gate, own map[int]bool) map[int]bool {
	out := map[int]bool{}
	for _, p := range g.ListeningPorts {
		if v := numberOf(p["port"]); v > 0 && !own[v] {
			out[v] = true
		}
	}
	return out
}

// pickPort 在 20000–60000 中随机选一个未保留、未被本项目使用、Gate 上也没有其他程序占用的端口。
func pickPort(taken ...map[int]bool) (int, error) {
	span := big.NewInt(portMax - portMin)
	for attempt := 0; attempt < 4000; attempt++ {
		n, err := rand.Int(rand.Reader, span)
		if err != nil {
			return 0, err
		}
		port := portMin + int(n.Int64())
		if reservedPorts[port] {
			continue
		}
		free := true
		for _, set := range taken {
			if set[port] {
				free = false
				break
			}
		}
		if free {
			return port, nil
		}
	}
	return 0, errors.New("no free port on this gate")
}

// AllocateNodePort 为新节点在指定 Gate 上分配端口。
func (s *Server) AllocateNodePort(ctx context.Context, g *ent.Gate) (int, error) {
	return s.allocateNodePort(ctx, g, false)
}

var cfEdgePorts = []int{2053, 8443, 2083, 2087, 2096}

var errEdgeNoFreePort = errors.New("edge_no_free_port")

func isCFEdgePort(port int) bool {
	return slices.Contains(cfEdgePorts, port)
}

func pickEdgePort(taken ...map[int]bool) (int, error) {
next:
	for _, port := range cfEdgePorts {
		for _, set := range taken {
			if set[port] {
				continue next
			}
		}
		return port, nil
	}
	return 0, errEdgeNoFreePort
}

func (s *Server) allocateEdgePort(ctx context.Context, g *ent.Gate) (int, error) {
	own, err := s.gateOwnPorts(ctx, g)
	if err != nil {
		return 0, err
	}
	return pickEdgePort(own, foreignPorts(g, own))
}

// allocateNodePort：REALITY 节点在 443 空闲时优先用 443（伪装更自然）。是否空闲只看 Gate 上报的实际占用
// （1Panel 的 OpenResty、其他网站、x-ui 等占着时照常随机分配），这台 VPS 上已有本项目节点用 443 时也不用。
// Gate 还没有上报过端口时不知道 443 是否空闲，也照常随机分配。其他协议不分配 443。
func (s *Server) allocateNodePort(ctx context.Context, g *ent.Gate, reality bool) (int, error) {
	own, err := s.gateOwnPorts(ctx, g)
	if err != nil {
		return 0, err
	}
	foreign := foreignPorts(g, own)
	if reality && g.LastSeenAt != nil && g.ListeningPorts != nil && !own[443] && !foreign[443] {
		return 443, nil
	}
	return pickPort(own, foreign)
}

// ensureStatsPorts 为 Gate 分配两个只监听回环的统计端口；已分配且未与其他程序冲突时保持不变。
func (s *Server) ensureStatsPorts(ctx context.Context, g *ent.Gate) (*ent.Gate, error) {
	if g != nil && g.Role == gate.RoleScout {
		return g, nil
	}
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockActiveGates(ctx, tx.Client(), g.ID); err != nil {
		return nil, err
	}
	g, err = tx.Gate.Get(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	own, err := s.gateOwnPortsDB(ctx, tx.Client(), g)
	if err != nil {
		return nil, err
	}
	foreign := foreignPorts(g, own)
	xp, sp := g.XrayStatsPort, g.SingboxStatsPort
	if xp == 0 || foreign[xp] {
		if xp, err = pickPort(own, foreign); err != nil {
			return nil, err
		}
		own[xp] = true
	}
	if sp == 0 || foreign[sp] {
		if sp, err = pickPort(own, foreign); err != nil {
			return nil, err
		}
	}
	if xp == g.XrayStatsPort && sp == g.SingboxStatsPort {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return g.Unwrap(), nil
	}
	g, err = tx.Gate.UpdateOneID(g.ID).SetXrayStatsPort(xp).SetSingboxStatsPort(sp).AddConfigRevision(1).Save(ctx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return g.Unwrap(), nil
}

// resolvePortConflict 在 Gate 报告某端口被其他程序占用时，给占用它的节点或统计端口换一个端口。
func (s *Server) resolvePortConflict(ctx context.Context, g *ent.Gate, port int) error {
	if g != nil && g.Role == gate.RoleScout {
		return nil
	}
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockActiveGates(ctx, tx.Client(), g.ID); err != nil {
		return err
	}
	current, err := tx.Gate.Get(ctx, g.ID)
	if err != nil {
		return err
	}
	if err = s.resolvePortConflictDB(ctx, tx.Client(), current, port); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) resolvePortConflictDB(ctx context.Context, db *ent.Client, g *ent.Gate, port int) error {
	own, err := s.gateOwnPortsDB(ctx, db, g)
	if err != nil {
		return err
	}
	taken := foreignPorts(g, own)
	taken[port] = true
	uotRows, err := db.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.OwnerIDEQ(g.ID)).All(ctx)
	if err != nil {
		return err
	}
	for _, row := range uotRows {
		p, err := decodeUoT(row)
		if err != nil {
			return err
		}
		if p.Port != port {
			continue
		}
		if p.Port, err = pickPort(own, taken); err != nil {
			return err
		}
		if p.Probe {
			pData, encErr := toMap(p)
			if encErr != nil {
				return encErr
			}
			if err = db.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx); err != nil {
				return err
			}
			return db.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Exec(ctx)
		}
		entryGates := map[int]bool{}
		for i := range p.Entries {
			p.Entries[i].Ready = false
			p.Entries[i].ReceiverRevision = g.ConfigRevision + 1
			entryGates[p.Entries[i].EntryID] = true
		}
		pData, encErr := toMap(p)
		if encErr != nil {
			return encErr
		}
		if err = db.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx); err != nil {
			return err
		}
		for entryID := range entryGates {
			if err = db.Gate.UpdateOneID(entryID).AddConfigRevision(1).Exec(ctx); err != nil && !ent.IsNotFound(err) {
				return err
			}
		}
		return db.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Exec(ctx)
	}
	if released, err := releaseExitShaperPortDB(ctx, db, g.ID, port); err != nil || released {
		return err
	}
	observerRow, observers, err := s.loadDomainObservers(ctx, db, g.ID)
	if err != nil {
		return err
	}
	for engine, o := range observers {
		if o.Port != port {
			continue
		}
		if o.Port, err = pickPort(own, taken); err != nil {
			return err
		}
		observers[engine] = o
		if err = s.saveDomainObservers(ctx, db, g.ID, observerRow, observers); err != nil {
			return err
		}
		return db.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Exec(ctx)
	}
	row, bridges, err := s.loadOutboundBridges(ctx, db, g.ID)
	if err != nil {
		return err
	}
	for i := range bridges {
		if bridges[i].Port != port {
			continue
		}
		next, err := pickPort(own, taken)
		if err != nil {
			return err
		}
		bridges[i].Port = next
		if err := s.saveOutboundBridges(ctx, db, g.ID, row, bridges); err != nil {
			return err
		}
		_, err = db.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(ctx)
		return err
	}
	if g.XrayStatsPort == port || g.SingboxStatsPort == port {
		next, err := pickPort(own, taken)
		if err != nil {
			return err
		}
		update := g.Update().AddConfigRevision(1)
		if g.XrayStatsPort == port {
			update.SetXrayStatsPort(next)
		} else {
			update.SetSingboxStatsPort(next)
		}
		_, err = update.Save(ctx)
		return err
	}
	ebRow, edgeBackends, err := s.loadEdgeBackendPortsDB(ctx, db, g.ID)
	if err != nil {
		return err
	}
	for nid, bPort := range edgeBackends {
		if bPort != port {
			continue
		}
		next, err := pickPort(own, taken)
		if err != nil {
			return err
		}
		edgeBackends[nid] = next
		if err := s.saveEdgeBackendPortsDB(ctx, db, g.ID, ebRow, edgeBackends); err != nil {
			return err
		}
		_, err = db.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(ctx)
		return err
	}
	n, err := db.Node.Query().Where(node.GateIDEQ(g.ID), node.PortEQ(port)).Only(ctx)
	if err != nil {
		return err
	}
	pick := pickPort
	if n.EdgeMode != "" && n.EdgeMode != "off" {
		pick = pickEdgePort
	}
	next, err := pick(own, taken)
	if err != nil {
		return err
	}
	if _, err = n.Update().SetPort(next).Save(ctx); err != nil {
		return err
	}
	_, err = db.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(ctx)
	return err
}

func (s *Server) loadEdgeBackendPortsDB(ctx context.Context, db *ent.Client, gateID int) (*ent.Resource, map[int]int, error) {
	out := map[int]int{}
	row, err := db.Resource.Query().
		Where(resource.KindEQ(edgeBackendPortsResourceKind), resource.KeyEQ(itoa(gateID))).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, out, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if rawMap, ok := row.Data["ports"].(map[string]any); ok {
		for k, v := range rawMap {
			nid, convErr := strconv.Atoi(k)
			p := numberOf(v)
			if convErr == nil && nid > 0 && p > 0 {
				out[nid] = p
			}
		}
	}
	return row, out, nil
}

func (s *Server) saveEdgeBackendPortsDB(ctx context.Context, db *ent.Client, gateID int, row *ent.Resource, ports map[int]int) error {
	raw := make(map[string]int, len(ports))
	for nid, p := range ports {
		if nid > 0 && p > 0 {
			raw[itoa(nid)] = p
		}
	}
	data := map[string]any{"ports": raw}
	if row == nil {
		return db.Resource.Create().
			SetKind(edgeBackendPortsResourceKind).
			SetKey(itoa(gateID)).
			SetOwnerID(gateID).
			SetData(data).
			OnConflictColumns(resource.FieldKind, resource.FieldKey).
			UpdateNewValues().
			Exec(ctx)
	}
	return row.Update().SetData(data).Exec(ctx)
}

func (s *Server) ensureEdgeBackendPortsDB(ctx context.Context, db *ent.Client, g *ent.Gate, edgeNodes []*ent.Node) (map[int]int, error) {
	row, current, err := s.loadEdgeBackendPortsDB(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	need := make(map[int]bool, len(edgeNodes))
	for _, n := range edgeNodes {
		need[n.ID] = true
	}
	if len(need) == 0 && len(current) == 0 {
		return map[int]int{}, nil
	}
	own, err := s.gateOwnPortsDB(ctx, db, g)
	if err != nil {
		return nil, err
	}
	foreign := foreignPorts(g, own)
	next := make(map[int]int, len(need))
	changed := len(current) != len(need)
	// 先保留无冲突的既有回环后端端口，并释放在已下线节点上的旧映射。
	taken := make(map[int]bool, len(own)+len(foreign))
	for p := range own {
		taken[p] = true
	}
	for p := range foreign {
		taken[p] = true
	}
	for nid, oldPort := range current {
		if !need[nid] {
			delete(taken, oldPort)
			changed = true
			continue
		}
		if oldPort > 0 && !foreign[oldPort] {
			next[nid] = oldPort
		} else {
			changed = true
		}
	}
	for _, n := range edgeNodes {
		if next[n.ID] > 0 {
			continue
		}
		p, pickErr := pickPort(taken)
		if pickErr != nil {
			return nil, pickErr
		}
		taken[p] = true
		next[n.ID] = p
		changed = true
	}
	if changed {
		if err := s.saveEdgeBackendPortsDB(ctx, db, g.ID, row, next); err != nil {
			return nil, err
		}
	}
	return next, nil
}

func (s *Server) gatePortOwnersDB(ctx context.Context, db *ent.Client, g *ent.Gate) (map[int]contracts.PortOwner, error) {
	owners := map[int]contracts.PortOwner{}
	if g == nil {
		return owners, nil
	}
	nodes, err := db.Node.Query().Where(node.GateIDEQ(g.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	nodeNames := make(map[int]string, len(nodes))
	for _, n := range nodes {
		nodeNames[n.ID] = n.Name
		if p := nodePort(n); p > 0 {
			owners[p] = contracts.PortOwner{Kind: "node", ID: itoa(n.ID), Label: n.Name}
		}
	}
	_, edgeBackends, err := s.loadEdgeBackendPortsDB(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for nid, p := range edgeBackends {
		if p > 0 {
			label := "优选回环后端"
			if name := nodeNames[nid]; name != "" {
				label = name + " 回环后端"
			}
			owners[p] = contracts.PortOwner{Kind: "edge_backend", ID: itoa(nid), Label: label}
		}
	}
	if g.XrayStatsPort > 0 {
		owners[g.XrayStatsPort] = contracts.PortOwner{Kind: "stats", ID: "xray", Label: "Xray 统计接口"}
	}
	if g.SingboxStatsPort > 0 {
		owners[g.SingboxStatsPort] = contracts.PortOwner{Kind: "stats", ID: "sing-box", Label: "sing-box 统计接口"}
	}
	_, bridges, err := s.loadOutboundBridges(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for _, b := range bridges {
		if b.Port > 0 {
			owners[b.Port] = contracts.PortOwner{Kind: "bridge", ID: b.OutboundTag, Label: "出口桥接 · " + b.OutboundTag}
		}
	}
	_, observers, err := s.loadDomainObservers(ctx, db, g.ID)
	if err != nil {
		return nil, err
	}
	for engine, o := range observers {
		if o.Port > 0 {
			owners[o.Port] = contracts.PortOwner{Kind: "observer", ID: engine, Label: "域名观测 · " + engine}
		}
	}
	if probe, err := readBrowserConfig(ctx, db, g.ID); err == nil && probe != nil {
		if probe.Plan.Port > 0 {
			owners[probe.Plan.Port] = contracts.PortOwner{Kind: "browser_test", ID: "socks", Label: "浏览器测试入口"}
		}
		if probe.Plan.RTCPort > 0 {
			owners[probe.Plan.RTCPort] = contracts.PortOwner{Kind: "browser_test", ID: "rtc", Label: "浏览器测试 RTC"}
		}
	}
	rows, err := db.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.OwnerIDEQ(g.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if p, decErr := decodeUoT(row); decErr == nil && p.Port > 0 {
			owners[p.Port] = contracts.PortOwner{Kind: "uot", ID: row.Key, Label: "内部中转接收"}
		}
	}
	return owners, nil
}

func projectListeningPorts(g *ent.Gate, owners map[int]contracts.PortOwner) []gin.H {
	if g == nil || len(g.ListeningPorts) == 0 {
		return []gin.H{}
	}
	out := make([]gin.H, 0, len(g.ListeningPorts))
	for _, lp := range g.ListeningPorts {
		item := gin.H{}
		for k, v := range lp {
			item[k] = v
		}
		port := numberOf(lp["port"])
		if _, hasOwner := lp["owner"]; !hasOwner {
			if owner, ok := owners[port]; ok {
				item["owner"] = owner
			}
		}
		out = append(out, item)
	}
	return out
}

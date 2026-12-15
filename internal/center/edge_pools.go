package center

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

// Pool mutations and credential reconciliation must agree on which entry IDs exist.
const edgePoolLock = "cred-sync"

func (s *Server) edgePoolRoutes(admin *gin.RouterGroup) {
	admin.GET("/edge-pools", s.listEdgePools)
	admin.POST("/edge-pools", s.saveEdgePool)
	admin.PATCH("/edge-pools/:id", s.saveEdgePool)
	admin.POST("/edge-pools/:id/delete-preview", s.edgePoolDeletePreview)
	admin.DELETE("/edge-pools/:id", s.deleteEdgePool)
}

func (s *Server) edgePoolView(ctx context.Context, p *ent.EdgePool) (gin.H, error) {
	count, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(p.ID)).Count(ctx)
	return gin.H{"id": p.ID, "name": p.Name, "entries": p.Entries, "revision": p.Revision, "position": p.Position, "node_count": count, "created_at": p.CreatedAt, "updated_at": p.UpdatedAt}, err
}

func (s *Server) listEdgePools(c *gin.Context) {
	ctx := c.Request.Context()
	pools, err := s.Store.Ent.EdgePool.Query().Order(edgepool.ByPosition(), edgepool.ByID()).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	items := make([]gin.H, 0, len(pools))
	for _, p := range pools {
		item, err := s.edgePoolView(ctx, p)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		items = append(items, item)
	}
	c.JSON(200, gin.H{"items": items})
}

func normalizeEdgeAddr(raw string) string {
	v := strings.TrimSpace(raw)
	if ip := net.ParseIP(v); ip != nil {
		if publicAddr(ip) {
			return ip.String()
		}
		return ""
	}
	if strings.ContainsAny(v, "/:@?#[]") {
		return ""
	}
	v = normalizePublicHost(v)
	if net.ParseIP(v) != nil || v == "" {
		return ""
	}
	for _, label := range strings.Split(v, ".") {
		if !cfDNSLabel(label) {
			return ""
		}
	}
	return v
}

func normalizeEdgeEntries(entries, old []contracts.EdgePoolEntry) ([]contracts.EdgePoolEntry, error) {
	if len(entries) > 20 {
		return nil, errors.New("edge_pool_too_many_entries")
	}
	seenID, seenAddr := map[string]bool{}, map[string]bool{}
	requestedIDs := map[string]bool{}
	oldByAddr, oldID := map[string]string{}, map[string]bool{}
	oldByID := map[string]contracts.EdgePoolEntry{}
	for _, e := range old {
		oldByAddr[e.Addr] = e.ID
		oldID[e.ID] = true
		oldByID[e.ID] = e
	}
	out := make([]contracts.EdgePoolEntry, 0, len(entries))
	for _, e := range entries {
		e.Addr = normalizeEdgeAddr(e.Addr)
		e.Label = strings.TrimSpace(e.Label)
		if e.Addr == "" || e.Label == "" || len(e.Label) > 100 || strings.IndexFunc(e.Label, unicode.IsControl) >= 0 {
			return nil, errors.New("edge_invalid_entry")
		}
		if seenAddr[e.Addr] {
			return nil, errors.New("edge_duplicate_entry")
		}
		if e.ID == "" {
			e.ID = oldByAddr[e.Addr]
		} else {
			if !oldID[e.ID] {
				return nil, errors.New("edge_invalid_entry_id")
			}
			if requestedIDs[e.ID] {
				return nil, errors.New("edge_duplicate_entry_id")
			}
			requestedIDs[e.ID] = true
			if oldByID[e.ID].Addr != e.Addr {
				e.ID = ""
			}
		}
		if e.ID == "" {
			for e.ID == "" || oldID[e.ID] || seenID[e.ID] {
				e.ID = randomHex(6)
			}
		}
		if seenID[e.ID] {
			return nil, errors.New("edge_duplicate_entry_id")
		}
		seenID[e.ID], seenAddr[e.Addr] = true, true
		out = append(out, e)
	}
	return out, nil
}

type edgePoolRequest struct {
	Name     *string                    `json:"name"`
	Entries  *[]contracts.EdgePoolEntry `json:"entries"`
	Position *int                       `json:"position"`
}

func (s *Server) saveEdgePool(c *gin.Context) {
	var req edgePoolRequest
	if !bindAdminSettings(c, &req) {
		return
	}
	id, _ := strconv.Atoi(c.Param("id"))
	if c.Param("id") != "" && id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	var saved *ent.EdgePool
	var reconcile bool
	ctx := c.Request.Context()
	guard, _ := ctx.Value(edgeDraftKey{}).(*edgeDraftGuard)
	err := s.Store.Lock.Do(ctx, edgePoolLock, func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		name, pos := "", 0
		var old []contracts.EdgePoolEntry
		if id != 0 {
			p, err := tx.EdgePool.Get(ctx, id)
			if err != nil {
				return err
			}
			name, pos, old = p.Name, p.Position, p.Entries
			if guard != nil {
				if err := guard.checkPool(ctx, tx.Client(), id, p.Revision); err != nil {
					return err
				}
			}
		}
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		if req.Position != nil {
			pos = *req.Position
		}
		if name == "" || len(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errors.New("invalid_name")
		}
		entries := old
		if req.Entries != nil {
			entries, err = normalizeEdgeEntries(*req.Entries, old)
			if err != nil {
				return err
			}
		}
		if entries == nil {
			entries = []contracts.EdgePoolEntry{}
		}
		if c.GetBool(dryRunKey) {
			if id > 0 && enabledEdgeCount(entries) > 8 {
				return errors.New("edge_pool_too_many_entries")
			}
			return nil
		}
		if id == 0 {
			saved, err = tx.EdgePool.Create().SetName(name).SetPosition(pos).SetEntries(entries).Save(ctx)
		} else {
			ids, err := tx.Node.Query().Where(node.EdgePoolIDEQ(id)).IDs(ctx)
			if err != nil {
				return err
			}
			if len(ids) > 0 && enabledEdgeCount(entries) > 8 {
				return errors.New("edge_pool_too_many_entries")
			}
			reconcile = len(ids) > 0 && req.Entries != nil
			saved, err = tx.EdgePool.UpdateOneID(id).SetName(name).SetPosition(pos).SetEntries(entries).AddRevision(1).Save(ctx)
			if err != nil {
				return err
			}
			if reconcile {
				kept := map[string]bool{}
				for _, e := range entries {
					kept[e.ID] = true
				}
				var removed []string
				for _, e := range old {
					if !kept[e.ID] {
						removed = append(removed, e.ID)
					}
				}
				if len(removed) > 0 {
					creds, err := tx.Credential.Query().Where(credential.NodeIDIn(ids...), credential.EdgeEntryIDIn(removed...)).All(ctx)
					if err != nil {
						return err
					}
					if err := revokeUserCredentials(ctx, tx.Client(), creds, credRevokeEdgeEntryRemoved); err != nil {
						return err
					}
				}
			}
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
		} else if errors.Is(err, errEdgeDraftStale) {
			failure(c, 409, "draft_stale")
		} else if ent.IsConstraintError(err) {
			failure(c, 409, "edge_pool_conflict")
		} else if strings.HasPrefix(err.Error(), "edge_") || err.Error() == "invalid_name" {
			failure(c, 422, err.Error())
		} else {
			failInternal(c, 503, "save_failed", err)
		}
		return
	}
	if dryRun(c, dryResult{Preview: []string{"更新优选入口池"}}) {
		return
	}
	if guard != nil {
		guard.savedPool = saved
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	err = s.Store.InvalidateSubscriptionCache(cleanup)
	if reconcile {
		err = errors.Join(err, s.edgePoolChanged(cleanup, saved.ID))
	}
	if err != nil {
		failInternal(c, 503, "edge_pool_sync_failed", err)
		return
	}
	v, err := s.edgePoolView(ctx, saved)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	s.audit(c, "edge_pool.save", "edge-pool:"+itoa(saved.ID), "ok")
	c.JSON(200, v)
}

func (s *Server) edgePoolChanged(ctx context.Context, id int) error {
	nodes, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(id)).All(ctx)
	if err != nil {
		return err
	}
	gates := map[int]bool{}
	for _, n := range nodes {
		gates[n.GateID] = true
	}
	if len(gates) == 0 {
		return nil
	}
	if _, err = s.RequestCredSync(ctx); err != nil {
		return err
	}
	for id := range gates {
		if _, err := s.bumpGate(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) edgePoolDeletePreview(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	ctx := c.Request.Context()
	p, err := s.Store.Ent.EdgePool.Get(ctx, id)
	if err != nil {
		failure(c, 404, "edge_pool_not_found")
		return
	}
	ns, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(id)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out := make([]gin.H, 0, len(ns))
	for _, n := range ns {
		g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		out = append(out, gin.H{"id": n.ID, "name": n.Name, "gate_id": g.ID, "gate_name": g.Name, "edge_mode": n.EdgeMode})
	}
	c.JSON(200, gin.H{"pool_id": id, "name": p.Name, "nodes": out})
}

func (s *Server) deleteEdgePool(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	ctx := c.Request.Context()
	err := s.Store.Lock.Do(ctx, edgePoolLock, func(ctx context.Context) error {
		used, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(id)).Exist(ctx)
		if err != nil {
			return err
		}
		if used {
			return errors.New("edge_pool_in_use")
		}
		return s.Store.Ent.EdgePool.DeleteOneID(id).Exec(ctx)
	})
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
		} else if err.Error() == "edge_pool_in_use" {
			failure(c, 409, err.Error())
		} else {
			failInternal(c, 503, "delete_failed", err)
		}
		return
	}
	c.JSON(200, gin.H{"id": id, "deleted": true})
}

func enabledEdgeCount(es []contracts.EdgePoolEntry) int {
	count := 0
	for _, e := range es {
		if e.Enabled {
			count++
		}
	}
	return count
}

func supportsNodeEdge(n *ent.Node) bool {
	return !isRelayNode(n) && supportsEdgeTransport(n.Protocol, n.Network, n.Security)
}

func supportsEdgeTransport(protocol, network, security string) bool {
	return security == "tls" && (network == "ws" || network == "grpc" || network == "xhttp") &&
		(protocol == "vless" || protocol == "vmess" || protocol == "trojan")
}

func hasNodeEdgePool(n *ent.Node) bool {
	return n.EdgePoolID != nil && n.EdgeMode != "" && n.EdgeMode != "off"
}

func edgeMembershipPoolID(n *ent.Node) int {
	if !hasNodeEdgePool(n) {
		return 0
	}
	return *n.EdgePoolID
}

func bumpEdgePoolRevisions(ctx context.Context, db *ent.Client, ids ...int) error {
	for _, id := range dedupeSortedInts(ids) {
		if err := db.EdgePool.UpdateOneID(id).AddRevision(1).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func validateNodeEdge(ctx context.Context, db *ent.Client, n *ent.Node) error {
	if n.EdgeMode == "" || n.EdgeMode == "off" {
		n.EdgeMode = "off"
		n.EdgePoolID = nil
		return nil
	}
	if n.EdgeMode != "edge" && n.EdgeMode != "edge+direct" {
		return errors.New("edge_invalid_mode")
	}
	if !supportsNodeEdge(n) {
		return errors.New("edge_unsupported_transport")
	}
	if !isCFEdgePort(nodePort(n)) {
		return errors.New("edge_invalid_port")
	}
	if n.CertID != nil {
		cert, err := db.Certificate.Get(ctx, *n.CertID)
		if err != nil {
			return err
		}
		if cert.Source == "self_signed" {
			return errors.New("edge_self_signed_forbidden")
		}
	}
	host := normalizeEdgeAddr(nodeSetting(n.Settings, "cdn_host"))
	if host == "" || net.ParseIP(host) != nil {
		return errors.New("edge_invalid_cdn_host")
	}
	n.Settings["cdn_host"] = host
	if n.EdgePoolID == nil {
		return errors.New("edge_pool_required")
	}
	p, err := db.EdgePool.Get(ctx, *n.EdgePoolID)
	if ent.IsNotFound(err) {
		return errors.New("edge_pool_not_found")
	}
	if err != nil {
		return err
	}
	if enabledEdgeCount(p.Entries) > 8 {
		return errors.New("edge_pool_too_many_entries")
	}
	return nil
}

func (s *Server) nodeEdgePool(ctx context.Context, n *ent.Node) (*ent.EdgePool, error) {
	if !hasNodeEdgePool(n) {
		return nil, nil
	}
	return s.Store.Ent.EdgePool.Get(ctx, *n.EdgePoolID)
}

func edgeID(c *ent.Credential) string {
	if c.EdgeEntryID == nil {
		return ""
	}
	return *c.EdgeEntryID
}

func edgeEntry(p *ent.EdgePool, id string) (contracts.EdgePoolEntry, bool) {
	if p != nil {
		for _, e := range p.Entries {
			if e.ID == id {
				return e, true
			}
		}
	}
	return contracts.EdgePoolEntry{}, false
}

func nodeEdgeDial(n *ent.Node, g *ent.Gate, e *contracts.EdgePoolEntry) subscriptionDial {
	if e == nil {
		return subscriptionDial{server: g.PublicHost}
	}
	host := nodeSetting(n.Settings, "cdn_host")
	return subscriptionDial{server: e.Addr, sni: host, host: host, authority: host, stripPin: true}
}

func (s *Server) attachEdgeView(ctx context.Context, n *ent.Node, v gin.H) {
	s.liveNodeViewReader(ctx).attachEdgeView(n, v)
}

func (s *Server) readNodeEdgePools(ctx context.Context, nodes []*ent.Node) (map[int]*ent.EdgePool, error) {
	ids := make([]int, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, edgeMembershipPoolID(n))
	}
	rows, err := nodeViewRows(ids, func(ids []int) ([]*ent.EdgePool, error) {
		return s.Store.Ent.EdgePool.Query().Where(edgepool.IDIn(ids...)).All(ctx)
	})
	pools := make(map[int]*ent.EdgePool, len(rows))
	for _, p := range rows {
		pools[p.ID] = p
	}
	return pools, err
}

func (r nodeViewReader) attachEdgeView(n *ent.Node, v gin.H) {
	v["edge_mode"], v["edge_pool_id"], v["edge_pool_name"] = n.EdgeMode, n.EdgePoolID, ""
	entries := []gin.H{}
	p, err := r.edgePool(n)
	if err == nil && p != nil {
		v["edge_pool_name"] = p.Name
		rates, err := r.edgeRates(n.ID)
		if err != nil {
			r.server.tasks.note("node-edge-rates", err)
		}
		for _, e := range p.Entries {
			item := gin.H{
				"entry_id":         e.ID,
				"label":            e.Label,
				"addr":             e.Addr,
				"enabled":          e.Enabled,
				"standby":          !e.Enabled,
				"probe_status":     "unknown",
				"probe_latency_ms": nil,
				"probe_bps":        nil,
				"probe_at":         nil,
				"p90_bps":          nil,
			}
			if n.Enabled {
				if result := r.loadEdgeNodeTest(n, e); result != nil {
					item["probe_status"], item["probe_at"] = result.Status, result.At
					if result.TCP.Status == "passed" {
						item["probe_latency_ms"] = result.TCP.LatencyMS
					}
					if bps := probeDownloadBps(result); bps != nil {
						item["probe_bps"] = *bps
					}
				}
			}
			if rate, ok := rates[e.ID]; ok {
				item["p90_bps"] = rate
			}
			entries = append(entries, item)
		}
	}
	v["edge_entries"] = entries
}

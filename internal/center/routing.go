package center

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	entnode "github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/route"
	"strconv"
	"strings"
	"time"
)

func (s *Server) routingRoutes(admin *gin.RouterGroup) {
	admin.GET("/gates/:id/routes", s.listRoutes)
	admin.PUT("/gates/:id/routes/order", s.reorderRoutes)
	admin.POST("/gates/:id/routes", s.saveRoute)
	admin.PATCH("/gates/:id/routes/:rid", s.saveRoute)
	admin.DELETE("/gates/:id/routes/:rid", s.deleteRoute)
}
func subParam(c *gin.Context, name string) (int, bool) {
	if c.Param(name) == "" {
		return 0, true
	}
	id, err := strconv.Atoi(c.Param(name))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_id")
		return 0, false
	}
	return id, true
}

func (s *Server) checkGateKernels(ctx context.Context, g *ent.Gate, spec ExitSpec) error {
	if spec.Kind == "freedom" || spec.Kind == "blackhole" {
		return nil
	}
	ex, err := s.resolveExitSpec(ctx, 0, spec, false, chainCtx{admin: true, gate: g})
	if err != nil {
		_, detail, _ := strings.Cut(err.Error(), ": ")
		return errors.New(firstNonEmpty(detail, err.Error()))
	}
	nodes, err := s.Store.Ent.Node.Query().Where(entnode.GateIDEQ(g.ID), entnode.EnabledEQ(true)).All(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, n := range nodes {
		if seen[n.Kernel] {
			continue
		}
		seen[n.Kernel] = true
		if err = s.checkOutboundKernel(ctx, g, n.Kernel, ex.members()); err != nil {
			return err
		}
	}
	return nil
}

func routeView(r *ent.Route) gin.H {
	return gin.H{"id": r.ID, "gate_id": r.GateID, "node_id": r.NodeID, "user_id": r.UserID, "exit_id": r.ExitID, "domain": r.Domain, "ip": r.IP, "enabled": r.Enabled, "priority": r.Priority}
}

func (s *Server) listRoutes(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	items, err := s.Store.Ent.Route.Query().Where(route.GateIDEQ(g.ID)).Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	exitIDs := make([]int, 0, len(items))
	seenExit := map[int]bool{}
	for _, r := range items {
		if r.ExitID > 0 && !seenExit[r.ExitID] {
			seenExit[r.ExitID] = true
			exitIDs = append(exitIDs, r.ExitID)
		}
	}
	exitNames := map[int]string{}
	if len(exitIDs) > 0 {
		exits, exErr := s.Store.Ent.Exit.Query().Where(entexit.IDIn(exitIDs...)).All(ctx)
		if exErr != nil {
			failInternal(c, 503, "query_failed", exErr)
			return
		}
		var nodeIDs []int
		seenNode := map[int]bool{}
		for _, ex := range exits {
			if ex.Kind == entexit.KindNode && strings.TrimSpace(ex.Remark) == "" && ex.ExitNodeID != nil && *ex.ExitNodeID > 0 && !seenNode[*ex.ExitNodeID] {
				seenNode[*ex.ExitNodeID] = true
				nodeIDs = append(nodeIDs, *ex.ExitNodeID)
			}
		}
		nodeNames := map[int]string{}
		if len(nodeIDs) > 0 {
			nodes, nErr := s.Store.Ent.Node.Query().Where(entnode.IDIn(nodeIDs...)).Select(entnode.FieldID, entnode.FieldName).All(ctx)
			if nErr != nil {
				failInternal(c, 503, "query_failed", nErr)
				return
			}
			for _, n := range nodes {
				nodeNames[n.ID] = n.Name
			}
		}
		for _, ex := range exits {
			name := strings.TrimSpace(ex.Remark)
			if name == "" && ex.Kind == entexit.KindNode && ex.ExitNodeID != nil {
				name = strings.TrimSpace(nodeNames[*ex.ExitNodeID])
			}
			if name == "" {
				name = exitKindLabel(string(ex.Kind))
			}
			exitNames[ex.ID] = name
		}
	}
	out := make([]gin.H, 0, len(items))
	usage, err := s.ruleUsageViews(ctx, g, items, time.Now().UTC())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	for _, r := range items {
		v := routeView(r)
		v["usage"] = usage[r.ID]
		if name := exitNames[r.ExitID]; name != "" {
			v["exit_name"] = name
		}
		out = append(out, v)
	}
	c.JSON(200, gin.H{"items": out, "revision": g.ConfigRevision})
}

func (s *Server) reorderRoutes(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	var req struct {
		Revision *int64 `json:"revision"`
		IDs      []int  `json:"ids"`
	}
	if !bind(c, &req) {
		return
	}
	if req.Revision == nil {
		failure(c, 400, "invalid_request")
		return
	}
	ctx := c.Request.Context()
	keyCount := len(req.IDs)
	var opErr error
	finish := operationStage(ctx, "route.reorder", "type", "route", "gate_id", g.ID, "key_count", keyCount)
	defer func() { finish(opErr) }()

	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		opErr = err
		failInternal(c, 500, "save_failed", err)
		return
	}
	defer tx.Rollback()

	freshGate, err := tx.Gate.Get(ctx, g.ID)
	if err != nil {
		opErr = err
		failInternal(c, 500, "query_failed", err)
		return
	}
	if freshGate.ConfigRevision != *req.Revision {
		opErr = errors.New("revision_conflict")
		failure(c, 409, "revision_conflict")
		return
	}
	existing, err := tx.Route.Query().Where(route.GateIDEQ(g.ID)).Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).All(ctx)
	if err != nil {
		opErr = err
		failInternal(c, 503, "query_failed", err)
		return
	}
	if len(req.IDs) != len(existing) {
		opErr = errors.New("invalid_route_order")
		failure(c, 400, "invalid_route_order")
		return
	}
	existingSet := make(map[int]*ent.Route, len(existing))
	for _, r := range existing {
		existingSet[r.ID] = r
	}
	seen := make(map[int]bool, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 || seen[id] {
			opErr = errors.New("invalid_route_order")
			failure(c, 400, "invalid_route_order")
			return
		}
		if _, exists := existingSet[id]; !exists {
			opErr = errors.New("invalid_route_order")
			failure(c, 400, "invalid_route_order")
			return
		}
		seen[id] = true
	}
	if len(req.IDs) == 0 {
		c.JSON(200, gin.H{"revision": freshGate.ConfigRevision, "ids": []int{}})
		return
	}
	for i, id := range req.IDs {
		priority := (i + 1) * 10
		if err = tx.Route.UpdateOneID(id).SetPriority(priority).Exec(ctx); err != nil {
			opErr = err
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	updatedGate, err := tx.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(ctx)
	if err != nil {
		opErr = err
		failInternal(c, 500, "sync_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		opErr = err
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.recordRevision(ctx, g.ID, updatedGate.ConfigRevision-1, updatedGate.ConfigRevision)
	if _, credErr := s.RequestCredSync(ctx); credErr != nil {
		s.tasks.note("route-cred-sync-"+itoa(g.ID), credErr)
	}
	s.publishOperationRevision(ctx, g.ID)
	s.audit(c, "route.reorder", "gate:"+itoa(g.ID), "ok")
	c.JSON(200, gin.H{"revision": updatedGate.ConfigRevision, "ids": req.IDs})
}

// cleanList 规范化逗号 / 换行分隔的域名或 IP 规则；每条最长 255，最多 2000 条。
func cleanList(raw string) (string, bool) {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if len(p) > 255 || strings.ContainsAny(p, " \t\"'") {
			return "", false
		}
		out = append(out, p)
	}
	return strings.Join(out, ","), len(out) <= 2000
}

func (s *Server) saveRoute(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	rid, ok := subParam(c, "rid")
	if !ok {
		return
	}
	var req struct {
		NodeID   *int   `json:"node_id"`
		UserID   *int   `json:"user_id"`
		ExitID   int    `json:"exit_id"`
		Domain   string `json:"domain"`
		IP       string `json:"ip"`
		Enabled  *bool  `json:"enabled"`
		Priority int    `json:"priority"`
	}
	ctx := c.Request.Context()
	if rid != 0 {
		old, err := s.Store.Ent.Route.Query().Where(route.IDEQ(rid), route.GateIDEQ(g.ID)).Only(ctx)
		if err != nil {
			failure(c, 404, "route_not_found")
			return
		}
		req.NodeID, req.UserID, req.ExitID, req.Domain, req.IP, req.Priority, req.Enabled = old.NodeID, old.UserID, old.ExitID, old.Domain, old.IP, old.Priority, &old.Enabled
	}
	var raw json.RawMessage
	if !bind(c, &raw) {
		return
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		failure(c, 400, "invalid_route_match")
		return
	}
	e, err := s.Store.Ent.Exit.Get(ctx, req.ExitID)
	if err != nil || e.OwnerUserID != nil || e.Tag == "direct" && exitGateID(e) != g.ID {
		failure(c, 400, "exit_not_allowed")
		return
	}
	if policyErr := checkExitPinPolicy(e, g.ID); policyErr != nil {
		failWithPinError(c, 409, policyErr)
		return
	}
	if !e.Enabled {
		failure(c, 400, "exit_not_allowed")
		return
	}
	domain, ok1 := cleanList(req.Domain)
	ip, ok2 := cleanList(req.IP)
	if !ok1 || !ok2 || domain == "" && ip == "" {
		failure(c, 400, "invalid_route_match")
		return
	}
	if req.Priority < 0 || req.Priority > 100000 {
		failure(c, 400, "invalid_priority")
		return
	}
	if req.NodeID != nil {
		if n, err := s.Store.Ent.Node.Get(ctx, *req.NodeID); err != nil || n.GateID != g.ID {
			failure(c, 400, "unknown_node")
			return
		}
	}
	if req.UserID != nil {
		if _, err := s.Store.Ent.User.Get(ctx, *req.UserID); err != nil {
			failure(c, 400, "unknown_user")
			return
		}
	}
	var routeSpec ExitSpec
	var measured *exitProbe
	if e.Tag != "direct" {
		spec, specErr := s.exitSpec(e)
		if specErr != nil {
			failInternal(c, 500, "decrypt_failed", specErr)
			return
		}
		if err := s.checkGateKernels(ctx, g, spec); err != nil {
			failErr(c, 422, err)
			return
		}
		p, probeErr := s.verifyExitOnGate(ctx, g, e.ID, nil, spec, true, true, "")
		if probeErr != nil {
			failErr(c, 422, probeErr)
			return
		}
		routeSpec, measured = spec, p
	}
	if dryRun(c, dryResult{Preview: []string{"确认时在 " + g.Name + " 实测出口，通过后保存并重新生成配置"}}) {
		return
	}
	var saved *ent.Route
	var updatedGate *ent.Gate
	saveRouteCommit := func(runCtx context.Context) (int, string, error) {
		tx, txErr := s.Store.Ent.Tx(runCtx)
		if txErr != nil {
			return 500, "save_failed", txErr
		}
		defer tx.Rollback()
		txdb := tx.Client()
		if e.Tag != "direct" {
			freshExit, gErr := txdb.Exit.Get(runCtx, e.ID)
			if gErr != nil {
				return 404, "exit_not_found", gErr
			}
			if !freshExit.Enabled {
				return 409, "exit_not_allowed", errors.New("exit_disabled")
			}
			if pErr := checkExitPinPolicy(freshExit, g.ID); pErr != nil {
				return 409, "", pErr
			}
		}
		oldExitID := 0
		if rid == 0 {
			saved, txErr = txdb.Route.Create().SetGateID(g.ID).SetNillableNodeID(req.NodeID).SetNillableUserID(req.UserID).
				SetExitID(req.ExitID).SetDomain(domain).SetIP(ip).SetPriority(req.Priority).SetNillableEnabled(req.Enabled).Save(runCtx)
		} else {
			old, gerr := txdb.Route.Query().Where(route.IDEQ(rid), route.GateIDEQ(g.ID)).Only(runCtx)
			if gerr != nil {
				return 404, "route_not_found", gerr
			}
			oldExitID = old.ExitID
			upd := old.Update().SetExitID(req.ExitID).SetDomain(domain).SetIP(ip).SetPriority(req.Priority).ClearNodeID().ClearUserID().
				SetNillableNodeID(req.NodeID).SetNillableUserID(req.UserID)
			if req.Enabled != nil {
				upd.SetEnabled(*req.Enabled)
			}
			saved, txErr = upd.Save(runCtx)
		}
		if txErr != nil {
			return 500, "save_failed", txErr
		}
		if e.Tag != "direct" {
			if txErr = s.bindApplied(runCtx, txdb, e.ID, g.ID, routeSpec, measured); txErr != nil {
				return 500, "save_failed", txErr
			}
		}
		updatedGate, txErr = tx.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(runCtx)
		if txErr != nil {
			return 500, "sync_failed", txErr
		}
		if rid != 0 && oldExitID > 0 && oldExitID != req.ExitID {
			if txErr = recordExitRevokePendingTx(runCtx, tx, oldExitID, g.ID, updatedGate.ConfigRevision); txErr != nil {
				return 500, "save_failed", txErr
			}
		}
		if txErr = tx.Commit(); txErr != nil {
			return 500, "save_failed", txErr
		}
		return 0, "", nil
	}
	var failStatus int
	var failCode string
	if e.Tag != "direct" {
		err = s.Store.Lock.Do(ctx, exitPolicyLockKey(e.ID), func(lockCtx context.Context) error {
			var e2 error
			failStatus, failCode, e2 = saveRouteCommit(lockCtx)
			return e2
		})
	} else {
		failStatus, failCode, err = saveRouteCommit(ctx)
	}
	if err != nil {
		var pe *exitPinError
		if errors.As(err, &pe) {
			failWithPinError(c, pe.Status, err)
			return
		}
		if failStatus == 404 || failStatus == 409 {
			failure(c, failStatus, failCode)
			return
		}
		if failCode == "" {
			failCode = "save_failed"
		}
		failInternal(c, failStatus, failCode, err)
		return
	}
	s.recordRevision(ctx, g.ID, updatedGate.ConfigRevision-1, updatedGate.ConfigRevision)
	if _, credErr := s.RequestCredSync(ctx); credErr != nil {
		s.tasks.note("route-cred-sync-"+itoa(g.ID), credErr)
	}
	s.publishOperationRevision(ctx, g.ID)
	s.audit(c, "route.save", "route:"+itoa(saved.ID), "ok")
	c.JSON(200, routeView(saved))
}

func (s *Server) deleteRoute(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	rid, ok := subParam(c, "rid")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if c.GetBool(dryRunKey) {
		if n, _ := s.Store.Ent.Route.Query().Where(route.IDEQ(rid), route.GateIDEQ(g.ID)).Count(ctx); n == 0 {
			failure(c, 404, "route_not_found")
			return
		}
		dryRun(c, dryResult{Preview: []string{"删除 " + g.Name + " 上的这条分流规则"}})
		return
	}
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	defer tx.Rollback()
	old, err := tx.Route.Query().Where(route.IDEQ(rid), route.GateIDEQ(g.ID)).Only(ctx)
	if err != nil {
		failure(c, 404, "route_not_found")
		return
	}
	if err = tx.Route.DeleteOneID(old.ID).Exec(ctx); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	updatedGate, err := tx.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(ctx)
	if err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	if err = recordExitRevokePendingTx(ctx, tx, old.ExitID, g.ID, updatedGate.ConfigRevision); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	s.recordRevision(ctx, g.ID, updatedGate.ConfigRevision-1, updatedGate.ConfigRevision)
	s.publishOperationRevision(ctx, g.ID)
	if _, credErr := s.RequestCredSync(ctx); credErr != nil {
		s.tasks.note("route-cred-sync-"+itoa(g.ID), credErr)
	}
	s.audit(c, "route.delete", "route:"+itoa(rid), "ok")
	c.Status(204)
}

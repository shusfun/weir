package center

import (
	"context"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/internal/store/ent/link"
	entnode "github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/subpull"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const maxContextIssues = 5

type contextLink struct {
	Ref      objectRef `json:"ref"`
	Relation string    `json:"relation"` // grant / default / route / chain / relay / serves / uses
	Label    string    `json:"label,omitempty"`
}

type contextIssue struct {
	At      string     `json:"at"`
	Kind    string     `json:"kind"`
	Summary string     `json:"summary"`
	TraceID string     `json:"trace_id,omitempty"`
	Ref     *objectRef `json:"ref,omitempty"`
}

type contextRouteChain struct {
	Client string     `json:"client"`
	Gate   objectRef  `json:"gate"`
	Node   objectRef  `json:"node"`
	Exit   *objectRef `json:"exit"`
	Rate   *int64     `json:"rate"`
}

type objectContextResponse struct {
	Object     objectRef           `json:"object"`
	State      objectState         `json:"state"`
	Upstream   []contextLink       `json:"upstream"`
	Downstream []contextLink       `json:"downstream"`
	Live       contextLiveJSON     `json:"live"`
	Reach      contextReachJSON    `json:"reach"`
	Issues     []contextIssue      `json:"issues"`
	RouteChain []contextRouteChain `json:"route_chain,omitempty"`
}

type contextLiveJSON struct {
	Conns    *int    `json:"conns"`
	RateUp   *int64  `json:"rate_up"`
	RateDown *int64  `json:"rate_down"`
	AsOf     *string `json:"as_of"`
}

type contextReachJSON struct {
	Control     string  `json:"control"`
	ControlAt   *string `json:"control_at"`
	Probe       string  `json:"probe"`
	ProbeAt     *string `json:"probe_at"`
	ProbeReason string  `json:"probe_reason,omitempty"`
}

func timePtrRFC3339(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	v := t.UTC().Format(time.RFC3339)
	return &v
}

func (s *Server) latestGateLive(gid int) (contextLiveJSON, bool) {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	lg := s.live.gates[gid]
	if lg == nil || len(lg.frames) == 0 {
		return contextLiveJSON{}, false
	}
	last := lg.frames[len(lg.frames)-1]
	if time.Since(last.At) > liveStale {
		return contextLiveJSON{}, false
	}
	asOf := last.At.UTC().Format(time.RFC3339)
	out := contextLiveJSON{AsOf: &asOf}
	if last.Net != nil {
		up := int64(last.Net.Up)
		down := int64(last.Net.Down)
		out.RateUp, out.RateDown = &up, &down
	}
	return out, true
}

func (s *Server) latestExitRate(gid, exitID int) *int64 {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	lg := s.live.gates[gid]
	if lg == nil || len(lg.frames) == 0 {
		return nil
	}
	last := lg.frames[len(lg.frames)-1]
	if time.Since(last.At) > liveStale {
		return nil
	}
	tag := "exit-" + itoa(exitID)
	if r, ok := last.Outbounds[tag]; ok {
		v := int64(r.total())
		return &v
	}
	return nil
}

func gateControlReach(g *ent.Gate, now time.Time) (string, *string) {
	if g == nil || g.LastSeenAt == nil || g.LastSeenAt.IsZero() {
		return "unknown", nil
	}
	at := timePtrRFC3339(g.LastSeenAt)
	if g.Status == "revoked" || now.Sub(*g.LastSeenAt) >= 90*time.Second {
		return "offline", at
	}
	return "online", at
}

func redactedExitRef(e *ent.Exit) objectRef {
	if e == nil {
		return objectRef{Type: "exit", Name: "管理员配置的出口"}
	}
	return objectRef{
		Type: "exit",
		ID:   e.ID,
		Key:  itoa(e.ID),
		Name: exitKindLabel(string(e.Kind)),
	}
}

func (s *Server) getObjectContext(c *gin.Context) {
	ctx := c.Request.Context()
	objType := strings.TrimSpace(c.Param("type"))
	key := strings.TrimSpace(c.Param("key"))
	isAdmin := c.GetString("role") == string(user.RoleAdmin)
	ownerFilterHit := false
	var opErr error
	finish := operationStage(ctx, "object.context",
		"type", objType,
		"key_count", 1,
		"owner_filter_hit", stageValue(func() slog.Value { return slog.BoolValue(ownerFilterHit) }),
	)
	defer func() { finish(opErr) }()

	if !knownObjectType(objType) || !objectKey.MatchString(key) {
		failure(c, 400, "invalid_object")
		return
	}
	if numericObjectTypes[objType] {
		if id, err := strconv.Atoi(key); err != nil || id <= 0 {
			failure(c, 400, "invalid_object")
			return
		}
	}
	if !isAdmin && !memberAllowedObjectTypes[objType] {
		failure(c, 403, "forbidden")
		return
	}

	var viewer *ent.User
	if !isAdmin {
		viewer = c.MustGet("account").(*ent.User)
	}
	ref, ok := s.resolveObject(ctx, objType, key)
	if !ok {
		failure(c, 404, "object_not_found")
		return
	}
	resp, status, code, err := s.buildObjectContext(ctx, ref, viewer, isAdmin)
	if err != nil {
		opErr = err
		failInternal(c, 503, "query_failed", err)
		return
	}
	if status == 404 {
		ownerFilterHit = true
		failure(c, 404, code)
		return
	}
	c.JSON(200, resp)
}

func (s *Server) buildObjectContext(ctx context.Context, ref objectRef, viewer *ent.User, isAdmin bool) (*objectContextResponse, int, string, error) {
	now := time.Now().UTC()
	since := now.Add(-24 * time.Hour)
	resp := &objectContextResponse{
		Object:     ref,
		State:      objectState{Status: "unknown", Label: "未知", Reason: "暂无运行状态摘要", Next: []string{"details"}},
		Upstream:   []contextLink{},
		Downstream: []contextLink{},
		Reach:      contextReachJSON{Control: "unknown", Probe: "untested"},
		Issues:     []contextIssue{},
	}
	appendIssue := func(it contextIssue) {
		if len(resp.Issues) >= maxContextIssues {
			return
		}
		resp.Issues = append(resp.Issues, it)
	}

	db := s.Store.Ent
	switch ref.Type {
	case "gate":
		g, err := db.Gate.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		resp.State = gateObjectStateAt(g, now)
		resp.Reach.Control, resp.Reach.ControlAt = gateControlReach(g, now)
		if lv, ok := s.latestGateLive(g.ID); ok {
			resp.Live = lv
		}
		nodes, err := db.Node.Query().Where(entnode.GateIDEQ(g.ID)).Order(ent.Asc(entnode.FieldID)).All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		for _, n := range nodes {
			resp.Downstream = append(resp.Downstream, contextLink{
				Ref:      objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: n.Name},
				Relation: "serves",
			})
		}
		rules, err := db.Route.Query().Where(route.GateIDEQ(g.ID)).Order(ent.Asc(route.FieldPriority), ent.Asc(route.FieldID)).Limit(20).All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		for _, r := range rules {
			resp.Downstream = append(resp.Downstream, contextLink{
				Ref:      objectRef{Type: "route", ID: r.ID, Key: itoa(r.ID), Name: routeLabel(r), Owner: g.ID},
				Relation: "route",
			})
		}
		events, err := db.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(g.ID), gateeventrecord.AtGTE(since)).Order(ent.Desc(gateeventrecord.FieldAt)).Limit(maxContextIssues).All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		for _, ev := range events {
			if ev.Event == "crash" || ev.Event == "stop" {
				appendIssue(contextIssue{
					At:      ev.At.UTC().Format(time.RFC3339),
					Kind:    "kernel." + ev.Event,
					Summary: firstNonEmpty(ev.Reason, ev.Kernel+" "+ev.Event),
					TraceID: ev.TraceID,
					Ref:     &ref,
				})
			}
		}

	case "node":
		n, err := db.Node.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		if !isAdmin {
			allowed, err := s.userNodeIDs(ctx, viewer)
			if err != nil {
				return nil, 0, "", err
			}
			if allowed[n.ID] == nil || !n.Enabled {
				return nil, 404, "object_not_found", nil
			}
		}
		g, _ := db.Gate.Get(ctx, n.GateID)
		resp.State = s.nodeObjectState(ctx, n, g)
		resp.Reach.Control, resp.Reach.ControlAt = gateControlReach(g, now)
		if test := s.loadNodeTest(ctx, n); test != nil {
			resp.Reach.ProbeAt = timePtrRFC3339(&test.At)
			switch test.Status {
			case "passed":
				resp.Reach.Probe = "ok"
			case "failed":
				resp.Reach.Probe = "failed"
				if isAdmin {
					resp.Reach.ProbeReason = firstNonEmpty(test.Why, "实测未通过")
				} else {
					resp.Reach.ProbeReason = "实测未通过"
				}
			default:
				resp.Reach.Probe = "unknown"
				if isAdmin {
					resp.Reach.ProbeReason = test.Why
				}
			}
		} else if r, ok := s.loadReach(ctx, n.ID); ok {
			resp.Reach.ProbeAt = timePtrRFC3339(&r.At)
			if r.Status == "ok" {
				resp.Reach.Probe = "ok"
			} else if r.Status == "failed" {
				resp.Reach.Probe = "failed"
				if isAdmin {
					resp.Reach.ProbeReason = r.Why
				} else {
					resp.Reach.ProbeReason = "实测未通过"
				}
			} else {
				resp.Reach.Probe = "unknown"
			}
		}
		ex, _ := db.Exit.Get(ctx, n.ExitID)
		var exitRef *objectRef
		if ex != nil {
			if isAdmin || (ex.OwnerUserID != nil && *ex.OwnerUserID == viewer.ID) {
				er := objectRef{Type: "exit", ID: ex.ID, Key: itoa(ex.ID), Name: firstNonEmpty(ex.Remark, exitKindLabel(string(ex.Kind)))}
				exitRef = &er
			} else {
				er := redactedExitRef(ex)
				exitRef = &er
			}
			resp.Downstream = append(resp.Downstream, contextLink{Ref: *exitRef, Relation: "default"})
		}
		if isAdmin {
			if g != nil {
				resp.Upstream = append(resp.Upstream, contextLink{
					Ref:      objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: g.Name},
					Relation: "serves",
				})
			}
			if n.EdgePoolID != nil && *n.EdgePoolID > 0 {
				if p, pErr := db.EdgePool.Get(ctx, *n.EdgePoolID); pErr == nil {
					resp.Upstream = append(resp.Upstream, contextLink{
						Ref:      objectRef{Type: "edge_pool", ID: p.ID, Key: itoa(p.ID), Name: p.Name},
						Relation: "uses",
					})
				}
			}
			resp.Object.Name = n.Name
		} else {
			reader := s.liveNodeViewReader(ctx)
			reader.presets = s.presetMap(ctx, nil)
			// 避免将节点原名（可能含 VPS 名）或管理员出口备注泄露给普通用户。
			resp.Object.Name = reader.memberNodeName(n, g, ex)
		}
		if g != nil {
			if lv, ok := s.latestGateLive(g.ID); ok && isAdmin {
				resp.Live = lv
			}
			gateName := g.Name
			if !isAdmin {
				gateName = "入口节点"
			}
			var rate *int64
			if isAdmin {
				rate = s.latestExitRate(g.ID, n.ExitID)
			}
			resp.RouteChain = append(resp.RouteChain, contextRouteChain{
				Client: "客户端",
				Gate:   objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: gateName},
				Node:   resp.Object,
				Exit:   exitRef,
				Rate:   rate,
			})
		}
		if isAdmin {
			if err := s.appendAuditIssues(ctx, "node:"+itoa(n.ID), since, &ref, appendIssue); err != nil {
				return nil, 0, "", err
			}
		}

	case "link":
		l, err := db.Link.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		if !isAdmin && l.UserID != viewer.ID {
			return nil, 404, "object_not_found", nil
		}
		u, err := db.User.Get(ctx, l.UserID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		st := windowState(u, l, now)
		label, _ := linkStateSearchText(st)
		resp.State = objectState{
			Status:     mapLinkState(st),
			Label:      label,
			Reason:     "订阅链接当前状态：" + label,
			ObservedAt: l.LastUsedAt,
			Next:       []string{"details"},
		}
		if isAdmin {
			resp.Upstream = append(resp.Upstream, contextLink{
				Ref:      objectRef{Type: "user", ID: u.ID, Key: itoa(u.ID), Name: firstNonEmpty(u.Name, u.Email)},
				Relation: "uses",
			})
		}
		nodes, err := s.userNodeIDs(ctx, u)
		if err != nil {
			return nil, 0, "", err
		}
		linkNodeSet := map[int]bool{}
		if !l.AllNodes {
			for _, id := range l.NodeIds {
				linkNodeSet[id] = true
			}
		}
		reader := s.liveNodeViewReader(ctx)
		if !isAdmin {
			reader.presets = s.presetMap(ctx, nil)
		}
		for _, n := range sortedNodes(nodes) {
			if !n.Enabled || (!l.AllNodes && !linkNodeSet[n.ID]) {
				continue
			}
			g, _ := reader.gate(n.GateID)
			ex, eErr := db.Exit.Get(ctx, n.ExitID)
			nodeName := n.Name
			if !isAdmin {
				nodeName = reader.memberNodeName(n, g, ex)
			}
			nRef := objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: nodeName}
			resp.Downstream = append(resp.Downstream, contextLink{Ref: nRef, Relation: "grant"})
			if g != nil && len(resp.RouteChain) < 10 {
				var exRef *objectRef
				if eErr == nil && ex != nil {
					if isAdmin || (ex.OwnerUserID != nil && *ex.OwnerUserID == viewer.ID) {
						er := objectRef{Type: "exit", ID: ex.ID, Key: itoa(ex.ID), Name: firstNonEmpty(ex.Remark, exitKindLabel(string(ex.Kind)))}
						exRef = &er
					} else {
						er := redactedExitRef(ex)
						exRef = &er
					}
				}
				gateName := g.Name
				if !isAdmin {
					gateName = "入口节点"
				}
				var rate *int64
				if isAdmin {
					rate = s.latestExitRate(g.ID, n.ExitID)
				}
				resp.RouteChain = append(resp.RouteChain, contextRouteChain{
					Client: firstNonEmpty(l.Name, "订阅链接"),
					Gate:   objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: gateName},
					Node:   nRef,
					Exit:   exRef,
					Rate:   rate,
				})
			}
		}
		pulls, err := db.SubPull.Query().
			Where(subpull.LinkIDEQ(l.ID), subpull.AtGTE(since)).
			Order(ent.Desc(subpull.FieldAt)).
			Limit(maxContextIssues * 4).
			All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		if len(pulls) > 0 {
			last := pulls[0]
			resp.Reach.ProbeAt = timePtrRFC3339(&last.At)
			if last.Status == "ok" {
				resp.Reach.Probe = "ok"
			} else {
				resp.Reach.Probe = "failed"
				resp.Reach.ProbeReason = "最近拉取状态：" + last.Status
			}
		}
		for _, p := range pulls {
			if p.Status != "ok" {
				summary := "订阅拉取异常（" + p.Status + "）"
				appendIssue(contextIssue{
					At:      p.At.UTC().Format(time.RFC3339),
					Kind:    "sub_pull." + p.Status,
					Summary: summary,
					TraceID: p.TraceID,
					Ref:     &ref,
				})
			}
		}

	case "user":
		u, err := db.User.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		resp.State = userObjectState(u)
		links, err := db.Link.Query().Where(link.UserIDEQ(u.ID)).Order(ent.Asc(link.FieldID)).All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		for _, l := range links {
			resp.Downstream = append(resp.Downstream, contextLink{
				Ref:      objectRef{Type: "link", ID: l.ID, Key: itoa(l.ID), Name: firstNonEmpty(l.Name, "链接 #"+itoa(l.ID)), Owner: u.ID},
				Relation: "uses",
			})
		}
		chains, err := db.Chain.Query().Where(chain.UserIDEQ(u.ID)).Order(ent.Asc(chain.FieldID)).All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		for _, ch := range chains {
			resp.Downstream = append(resp.Downstream, contextLink{
				Ref:      objectRef{Type: "chain", ID: ch.ID, Key: itoa(ch.ID), Name: ch.Name, Owner: u.ID},
				Relation: "chain",
			})
		}
		liveSummary, routeChains, liveErr := s.buildUserLiveAndRouteChain(ctx, u, links, chains, viewer, isAdmin, now)
		if liveErr != nil {
			return nil, 0, "", liveErr
		}
		resp.Live = liveSummary
		resp.RouteChain = routeChains
		if err := s.appendAuditIssues(ctx, "user:"+itoa(u.ID), since, &ref, appendIssue); err != nil {
			return nil, 0, "", err
		}

	case "exit":
		e, err := db.Exit.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		isOwn := !isAdmin && e.OwnerUserID != nil && *e.OwnerUserID == viewer.ID
		if !isAdmin && !isOwn {
			if e.OwnerUserID != nil {
				return nil, 404, "object_not_found", nil
			}
			refs, err := s.memberReferencedExitIDs(ctx, viewer)
			if err != nil {
				return nil, 0, "", err
			}
			if !refs[e.ID] {
				return nil, 404, "object_not_found", nil
			}
			// 管理员配置的共享出口对普通用户严格脱敏（复用 redactExit 原则：只留类型与地区）。
			resp.Object = redactedExitRef(e)
		}
		if isAdmin || isOwn {
			_, probes, st, err := s.exitUsageView(ctx, e)
			if err != nil {
				return nil, 0, "", err
			}
			resp.State = st
			if len(probes) > 0 {
				latest := probes[0]
				for _, p := range probes[1:] {
					if p.At.After(latest.At) {
						latest = p
					}
				}
				resp.Reach.ProbeAt = timePtrRFC3339(&latest.At)
				if latest.OK {
					resp.Reach.Probe = "ok"
				} else {
					resp.Reach.Probe = "failed"
					resp.Reach.ProbeReason = "出口实测未通过"
				}
			}
			bindings, err := db.ExitBinding.Query().Where(exitbinding.ExitIDEQ(e.ID)).All(ctx)
			if err != nil {
				return nil, 0, "", err
			}
			for _, b := range bindings {
				if isAdmin {
					if g, gErr := db.Gate.Get(ctx, b.GateID); gErr == nil {
						resp.Upstream = append(resp.Upstream, contextLink{
							Ref:      objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: g.Name},
							Relation: "uses",
						})
					}
				}
				if b.Status == exitbinding.StatusFailed {
					summary := firstNonEmpty(b.Reason, "下发失败")
					if !isAdmin && e.Kind == "node" {
						summary = "下发失败"
					}
					appendIssue(contextIssue{
						At:      firstNonEmptyTime(b.VerifiedAt, now),
						Kind:    "exit.apply_failed",
						Summary: summary,
						Ref:     &ref,
					})
				}
			}
		} else {
			if !e.Enabled {
				resp.State = objectState{Status: "disabled", Label: "已停用", Reason: "出口已停用", Next: []string{}}
			} else {
				resp.State = objectState{Status: "ok", Label: "可使用", Reason: "管理员配置的出口", Next: []string{}}
			}
		}
		if isAdmin {
			if err := s.appendAuditIssues(ctx, "exit:"+itoa(e.ID), since, &ref, appendIssue); err != nil {
				return nil, 0, "", err
			}
		}

	case "chain":
		ch, err := db.Chain.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		if !isAdmin && ch.UserID != viewer.ID {
			return nil, 404, "object_not_found", nil
		}
		if !ch.Enabled {
			resp.State = objectState{Status: "disabled", Label: "已停用", Reason: "链式代理已停用", Next: []string{"enable"}}
		} else if n, nErr := db.Node.Get(ctx, ch.EntryNodeID); nErr == nil {
			g, _ := db.Gate.Get(ctx, n.GateID)
			resp.Reach.Control, resp.Reach.ControlAt = gateControlReach(g, now)
			if ex, eErr := db.Exit.Get(ctx, ch.ExitID); eErr == nil {
				p, hasP := s.loadLocatedProbe(ctx, exitOwner(ex.ID), "gate", n.GateID)
				resp.State = exitObjectState(ex, g, p, hasP)
				if hasP {
					resp.Reach.ProbeAt = timePtrRFC3339(&p.At)
					if p.OK {
						resp.Reach.Probe = "ok"
					} else {
						resp.Reach.Probe = "failed"
						resp.Reach.ProbeReason = "出口实测未通过"
					}
				}
				if isAdmin || (ex.OwnerUserID != nil && *ex.OwnerUserID == viewer.ID) {
					resp.Downstream = append(resp.Downstream, contextLink{
						Ref:      objectRef{Type: "exit", ID: ex.ID, Key: itoa(ex.ID), Name: firstNonEmpty(ex.Remark, exitKindLabel(string(ex.Kind)))},
						Relation: "chain",
					})
				} else {
					resp.Downstream = append(resp.Downstream, contextLink{
						Ref:      redactedExitRef(ex),
						Relation: "chain",
					})
				}
			}
			nodeName := n.Name
			if !isAdmin {
				reader := s.liveNodeViewReader(ctx)
				reader.presets = s.presetMap(ctx, nil)
				entryExit, _ := db.Exit.Get(ctx, n.ExitID)
				nodeName = reader.memberNodeName(n, g, entryExit)
			}
			resp.Upstream = append(resp.Upstream, contextLink{
				Ref:      objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: nodeName},
				Relation: "chain",
			})
		}
		if isAdmin {
			if err := s.appendAuditIssues(ctx, "chain:"+itoa(ch.ID), since, &ref, appendIssue); err != nil {
				return nil, 0, "", err
			}
		}

	case "edge_pool":
		p, err := db.EdgePool.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		nodes, err := db.Node.Query().Where(entnode.EdgePoolIDEQ(p.ID)).Order(ent.Asc(entnode.FieldID)).All(ctx)
		if err != nil {
			return nil, 0, "", err
		}
		sum, err := s.readEdgeCandidateSummary(ctx, p.ID)
		if err != nil {
			return nil, 0, "", err
		}
		edgeOnlyCount := 0
		for _, n := range nodes {
			if effectiveEdgeMode(n.EdgeMode) == "edge" {
				edgeOnlyCount++
			}
		}
		resp.State, _ = computeEdgePoolObjectState(len(nodes), edgeOnlyCount, sum.ActiveCount, sum.ShadowCount)
		for _, n := range nodes {
			resp.Downstream = append(resp.Downstream, contextLink{
				Ref:      objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: n.Name},
				Relation: "uses",
			})
		}

	case "route":
		r, err := db.Route.Get(ctx, ref.ID)
		if err != nil {
			return nil, 404, "object_not_found", nil
		}
		if r.Enabled {
			resp.State = objectState{Status: "ok", Label: "已启用", Reason: "分流规则已启用", Next: []string{"details"}}
		} else {
			resp.State = objectState{Status: "disabled", Label: "已停用", Reason: "分流规则已停用", Next: []string{"enable"}}
		}
		if g, gErr := db.Gate.Get(ctx, r.GateID); gErr == nil {
			resp.Reach.Control, resp.Reach.ControlAt = gateControlReach(g, now)
			resp.Upstream = append(resp.Upstream, contextLink{
				Ref:      objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: g.Name},
				Relation: "route",
			})
		}
		if ex, eErr := db.Exit.Get(ctx, r.ExitID); eErr == nil {
			resp.Downstream = append(resp.Downstream, contextLink{
				Ref:      objectRef{Type: "exit", ID: ex.ID, Key: itoa(ex.ID), Name: firstNonEmpty(ex.Remark, exitKindLabel(string(ex.Kind)))},
				Relation: "route",
			})
		}
	default:
		// 其余管理员只读类型返回基础对象与状态（避免无意义的 500）。
		if err := s.appendAuditIssues(ctx, ref.Type+":"+ref.Key, since, &ref, appendIssue); err != nil {
			return nil, 0, "", err
		}
	}
	return resp, 200, "", nil
}

func (s *Server) buildUserLiveAndRouteChain(
	ctx context.Context,
	u *ent.User,
	links []*ent.Link,
	chains []*ent.Chain,
	viewer *ent.User,
	isAdmin bool,
	now time.Time,
) (contextLiveJSON, []contextRouteChain, error) {
	db := s.Store.Ent
	creds, err := db.Credential.Query().
		Where(
			credential.UserIDEQ(u.ID),
			credential.InternalEQ(false),
			credential.ProbeParentIDIsNil(),
		).
		Order(ent.Asc(credential.FieldID)).
		All(ctx)
	if err != nil {
		return contextLiveJSON{}, nil, err
	}
	if len(creds) == 0 {
		return contextLiveJSON{}, nil, nil
	}

	linkByID := make(map[int]*ent.Link, len(links))
	linkByTag := make(map[string]*ent.Link, len(links))
	for _, l := range links {
		linkByID[l.ID] = l
		if l.EdgeLinkTag != nil && *l.EdgeLinkTag != "" {
			linkByTag[*l.EdgeLinkTag] = l
		}
	}
	chainByID := make(map[int]*ent.Chain, len(chains))
	for _, ch := range chains {
		chainByID[ch.ID] = ch
	}

	nodeIDSet := map[int]bool{}
	for _, c := range creds {
		nodeIDSet[c.NodeID] = true
	}
	nodeIDs := keysOf(nodeIDSet)
	nodes, err := db.Node.Query().Where(entnode.IDIn(nodeIDs...)).All(ctx)
	if err != nil {
		return contextLiveJSON{}, nil, err
	}
	nodeByID := make(map[int]*ent.Node, len(nodes))
	gateIDSet := map[int]bool{}
	exitIDSet := map[int]bool{}
	for _, n := range nodes {
		nodeByID[n.ID] = n
		gateIDSet[n.GateID] = true
		if n.ExitID > 0 {
			exitIDSet[n.ExitID] = true
		}
	}
	for _, ch := range chains {
		if ch.ExitID > 0 {
			exitIDSet[ch.ExitID] = true
		}
	}
	gateIDs := keysOf(gateIDSet)
	gateByID := make(map[int]*ent.Gate, len(gateIDs))
	if len(gateIDs) > 0 {
		gates, gErr := db.Gate.Query().Where(gate.IDIn(gateIDs...)).All(ctx)
		if gErr != nil {
			return contextLiveJSON{}, nil, gErr
		}
		for _, g := range gates {
			gateByID[g.ID] = g
		}
	}
	exitIDs := keysOf(exitIDSet)
	exitByID := make(map[int]*ent.Exit, len(exitIDs))
	if len(exitIDs) > 0 {
		exits, eErr := db.Exit.Query().Where(entexit.IDIn(exitIDs...)).All(ctx)
		if eErr != nil {
			return contextLiveJSON{}, nil, eErr
		}
		for _, ex := range exits {
			exitByID[ex.ID] = ex
		}
	}

	type pathKey struct {
		linkID  int
		nodeID  int
		chainID int
	}
	type pathAgg struct {
		key      pathKey
		hasRate  bool
		up       float64
		down     float64
		hasConns bool
		conns    int64
	}
	paths := map[pathKey]*pathAgg{}
	ensurePath := func(pk pathKey) *pathAgg {
		p := paths[pk]
		if p == nil {
			p = &pathAgg{key: pk}
			paths[pk] = p
		}
		return p
	}
	credByStatsKey := make(map[string]*ent.Credential, len(creds))
	credsByGate := map[int][]*ent.Credential{}
	for _, c := range creds {
		n := nodeByID[c.NodeID]
		if n == nil || gateByID[n.GateID] == nil {
			continue
		}
		credByStatsKey[c.StatsKey] = c
		credsByGate[n.GateID] = append(credsByGate[n.GateID], c)
	}

	var hasRate, hasConns bool
	var totalUp, totalDown float64
	var totalConns int64
	var latestAsOf time.Time
	updateAsOf := func(t time.Time) {
		if !t.IsZero() && t.After(latestAsOf) {
			latestAsOf = t
		}
	}

	// 只调用 liveHub 现有只读方法，避免触碰 G2 文件与持有 DB 锁。
	since := now.Add(-liveStale)
	for _, gid := range gateIDs {
		frames := s.live.frames(gid, since)
		if len(frames) > 0 {
			last := frames[len(frames)-1]
			if now.Sub(last.At) <= liveStale {
				for _, c := range credsByGate[gid] {
					r, ok := last.Keys[c.StatsKey]
					if !ok {
						continue
					}
					linkID, chainID := 0, 0
					if c.LinkID != nil {
						linkID = *c.LinkID
					}
					if c.ChainID != nil {
						chainID = *c.ChainID
					}
					p := ensurePath(pathKey{linkID: linkID, nodeID: c.NodeID, chainID: chainID})
					p.hasRate = true
					p.up += r.Up
					p.down += r.Down
					hasRate = true
					totalUp += r.Up
					totalDown += r.Down
					updateAsOf(last.At)
				}
			}
		}

		samples, _ := s.live.geoSnapshot(gid, now)
		for _, sm := range samples {
			if sm.clients <= 0 {
				continue
			}
			var matchedCred *ent.Credential
			var matchedLink *ent.Link
			if sm.statsKey != "" {
				matchedCred = credByStatsKey[sm.statsKey]
				if matchedCred == nil {
					continue
				}
			} else if sm.linkTag != "" {
				matchedLink = linkByTag[sm.linkTag]
				if matchedLink == nil {
					continue
				}
			} else {
				continue
			}
			hasConns = true
			totalConns += sm.clients
			updateAsOf(sm.lastSeen)
			if matchedCred != nil {
				linkID, chainID := 0, 0
				if matchedCred.LinkID != nil {
					linkID = *matchedCred.LinkID
				}
				if matchedCred.ChainID != nil {
					chainID = *matchedCred.ChainID
				}
				p := ensurePath(pathKey{linkID: linkID, nodeID: matchedCred.NodeID, chainID: chainID})
				p.hasConns = true
				p.conns += sm.clients
			} else if matchedLink != nil && sm.nodeID > 0 {
				p := ensurePath(pathKey{linkID: matchedLink.ID, nodeID: sm.nodeID, chainID: 0})
				p.hasConns = true
				p.conns += sm.clients
			}
		}
	}

	var liveSummary contextLiveJSON
	if hasRate {
		up := int64(totalUp)
		down := int64(totalDown)
		liveSummary.RateUp = &up
		liveSummary.RateDown = &down
	}
	if hasConns {
		conns := int(totalConns)
		liveSummary.Conns = &conns
	}
	if !latestAsOf.IsZero() {
		asOf := latestAsOf.UTC().Format(time.RFC3339)
		liveSummary.AsOf = &asOf
	}

	if len(paths) == 0 {
		return liveSummary, nil, nil
	}
	aggList := make([]*pathAgg, 0, len(paths))
	for _, p := range paths {
		if !p.hasRate && p.conns <= 0 {
			continue
		}
		aggList = append(aggList, p)
	}
	sort.Slice(aggList, func(i, j int) bool {
		ri, rj := aggList[i].up+aggList[i].down, aggList[j].up+aggList[j].down
		if ri != rj {
			return ri > rj
		}
		if aggList[i].conns != aggList[j].conns {
			return aggList[i].conns > aggList[j].conns
		}
		if aggList[i].key.linkID != aggList[j].key.linkID {
			return aggList[i].key.linkID < aggList[j].key.linkID
		}
		if aggList[i].key.nodeID != aggList[j].key.nodeID {
			return aggList[i].key.nodeID < aggList[j].key.nodeID
		}
		return aggList[i].key.chainID < aggList[j].key.chainID
	})
	const maxUserRouteChains = 20
	if len(aggList) > maxUserRouteChains {
		aggList = aggList[:maxUserRouteChains]
	}

	viewerID := 0
	if viewer != nil {
		viewerID = viewer.ID
	}
	var reader nodeViewReader
	if !isAdmin {
		reader = s.liveNodeViewReader(ctx)
		reader.presets = s.presetMap(ctx, nil)
	}
	routeChains := make([]contextRouteChain, 0, len(aggList))
	for _, p := range aggList {
		n := nodeByID[p.key.nodeID]
		if n == nil {
			continue
		}
		g := gateByID[n.GateID]
		if g == nil {
			continue
		}
		clientLabel := "订阅链接"
		if p.key.linkID > 0 {
			if l := linkByID[p.key.linkID]; l != nil {
				clientLabel = firstNonEmpty(l.Name, "链接 #"+itoa(l.ID))
			} else {
				clientLabel = "链接 #" + itoa(p.key.linkID)
			}
		}
		gateName := g.Name
		nodeName := n.Name
		if !isAdmin {
			gateName = "入口节点"
			nodeName = reader.memberNodeName(n, g, exitByID[n.ExitID])
		}
		exitID := n.ExitID
		if p.key.chainID > 0 {
			if ch := chainByID[p.key.chainID]; ch != nil && ch.ExitID > 0 {
				exitID = ch.ExitID
			}
		}
		var exRef *objectRef
		if ex := exitByID[exitID]; ex != nil {
			if isAdmin || (ex.OwnerUserID != nil && *ex.OwnerUserID == viewerID) {
				er := objectRef{Type: "exit", ID: ex.ID, Key: itoa(ex.ID), Name: firstNonEmpty(ex.Remark, exitKindLabel(string(ex.Kind)))}
				exRef = &er
			} else {
				er := redactedExitRef(ex)
				exRef = &er
			}
		}
		var ratePtr *int64
		if p.hasRate {
			r := int64(p.up + p.down)
			ratePtr = &r
		}
		routeChains = append(routeChains, contextRouteChain{
			Client: clientLabel,
			Gate:   objectRef{Type: "gate", ID: g.ID, Key: itoa(g.ID), Name: gateName},
			Node:   objectRef{Type: "node", ID: n.ID, Key: itoa(n.ID), Name: nodeName},
			Exit:   exRef,
			Rate:   ratePtr,
		})
	}
	return liveSummary, routeChains, nil
}

func mapLinkState(st string) string {
	switch st {
	case "active":
		return "ok"
	case "disabled":
		return "disabled"
	case "expired":
		return "failed"
	case "pending":
		return "pending"
	default:
		return "unknown"
	}
}

func firstNonEmptyTime(t *time.Time, fallback time.Time) string {
	if t != nil && !t.IsZero() {
		return t.UTC().Format(time.RFC3339)
	}
	return fallback.UTC().Format(time.RFC3339)
}

func (s *Server) appendAuditIssues(ctx context.Context, target string, since time.Time, ref *objectRef, add func(contextIssue)) error {
	rows, err := s.Store.Ent.Audit.Query().
		Where(
			audit.TargetEQ(target),
			audit.CreatedAtGTE(since),
			audit.Or(audit.ResultIn("failed", "denied"), audit.ResultHasPrefix("failed "), audit.ResultHasPrefix("denied ")),
		).
		Order(ent.Desc(audit.FieldCreatedAt)).
		Limit(maxContextIssues).
		All(ctx)
	if err != nil {
		return err
	}
	for _, a := range rows {
		trace, _ := a.Detail["trace_id"].(string)
		if !validTraceHex(trace, 32) {
			trace = ""
		}
		add(contextIssue{
			At:      a.CreatedAt.UTC().Format(time.RFC3339),
			Kind:    a.Action,
			Summary: auditActionLabel(a.Action) + "：" + a.Result,
			TraceID: trace,
			Ref:     ref,
		})
	}
	return nil
}

var _ = edgepool.FieldID

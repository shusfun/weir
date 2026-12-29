package center

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/text/unicode/norm"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/store/ent/workercapability"
	"github.com/shusfun/weir/packages/contracts"
)

func nodePort(n *ent.Node) int {
	if n == nil || n.Port == nil {
		return 0
	}
	return *n.Port
}

func isRelayNode(n *ent.Node) bool {
	return n != nil && n.Role == node.RoleRelay
}

func clientAuthorizableNode(n *ent.Node) bool {
	return n != nil && n.Role != node.RoleRelay
}

func userCanAccessNode(u *ent.User, n *ent.Node) bool {
	return clientAuthorizableNode(n) && (!n.AdminOnly || (u != nil && u.Role == user.RoleAdmin))
}

func (s *Server) nodeRoutes(admin *gin.RouterGroup) {
	admin.GET("/presets", s.listPresetsHandler)
	admin.GET("/nodes", s.listNodes)
	admin.POST("/nodes", s.asJob("新建节点", "已取消，节点没有建出来", s.createNode))
	admin.GET("/nodes/:id", s.getNode)
	admin.GET("/nodes/:id/edge-candidates", s.listNodeEdgeCandidates)
	admin.PATCH("/nodes/:id", s.updateNode)
	admin.DELETE("/nodes/:id", s.deleteNode)
	admin.POST("/nodes/:id/probe-credential", s.rotateNodeProbe)
	admin.GET("/settings/force-disconnect", s.getForceDisconnect)
	admin.PUT("/settings/force-disconnect", s.putForceDisconnect)
	admin.POST("/gates/:id/probe-reality", s.probeReality)
}

// ExitSpec 描述链式代理出口：SOCKS5 / HTTP / HTTPS 代理、单条节点链接、另一台 VPS 上的节点或订阅源里的节点。
type ExitSpec struct {
	Remark   string `json:"remark,omitempty"`
	Kind     string `json:"kind"` // freedom / blackhole / socks5 / http / https / link / node / source
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	Link     string `json:"link,omitempty"` // link：一条节点链接（不接受订阅地址）
	NodeID   int    `json:"node_id"`
	// source：管理员用 source_id（任意订阅源），mode node / filter，match 名称或正则；
	// 用户自建用 ref（授权给他的单个机场节点 source:<id> / manual:<id>），mode 只能为空或 node。
	SourceID           int      `json:"source_id,omitempty"`
	Ref                string   `json:"ref,omitempty"`
	Mode               string   `json:"mode,omitempty"`
	Match              string   `json:"match,omitempty"`
	Identity           string   `json:"identity,omitempty"`
	InsecureIdentities []string `json:"insecure_identities,omitempty"`
	// legacyProfile 来自已存记录里的旧 profile_id（订阅组来源已删除）；不接受也不输出。
	legacyProfile bool
}

func (c ExitSpec) source() sourceSpec {
	mode := c.Mode
	if c.Ref != "" && mode == "" {
		mode = "node"
	}
	return sourceSpec{SourceID: c.SourceID, Ref: strings.TrimSpace(c.Ref), Mode: mode, Match: strings.TrimSpace(c.Match), Identity: c.Identity, InsecureIdentities: c.InsecureIdentities, legacyProfile: c.legacyProfile}
}

// chainCtx 是校验链式代理出口时的上下文：入口节点用的内核（判断能否自动切换）、
// 用户自建时是哪个用户（只能选分给他的订阅组），管理员代建可以选任意订阅源。
type chainCtx struct {
	kernel string
	userID int
	admin  bool
	gate   *ent.Gate // 入口 VPS（订阅源出口按它的内核筛成员）
	exitID int
}

var errGateOffline = errors.New("gate_offline")

// gateProbe 让 Gate 执行一次探测动作并等待结果；Gate 离线时立即失败。
func (s *Server) gateProbe(ctx context.Context, g *ent.Gate, kind string, payload map[string]any, timeout time.Duration) (map[string]any, error) {
	if g.LastSeenAt == nil || time.Since(*g.LastSeenAt) > gateOnlineTTL {
		return nil, errGateOffline
	}
	var a *ent.GateAction
	var err error
	if eid := probeExitIDFrom(ctx); eid > 0 && kind == contracts.ActionChainProbe {
		err = s.Store.Lock.Do(ctx, exitPolicyLockKey(eid), func(lockCtx context.Context) error {
			e, getErr := s.Store.Ent.Exit.Get(lockCtx, eid)
			if getErr != nil {
				return getErr
			}
			if policyErr := checkExitPinPolicy(e, g.ID); policyErr != nil {
				return policyErr
			}
			a, getErr = s.enqueueAction(lockCtx, g.ID, kind, payload, timeout)
			return getErr
		})
	} else {
		a, err = s.enqueueAction(ctx, g.ID, kind, payload, timeout)
	}
	if err != nil {
		return nil, err
	}
	if a, err = s.waitAction(ctx, a.ID, timeout); err != nil {
		return nil, err
	}
	switch a.Status {
	case gateaction.StatusDone:
		return a.Result, nil
	case gateaction.StatusFailed:
		if a.Error == "" {
			a.Error = "probe_failed"
		}
		return a.Result, errors.New(a.Error)
	default:
		return nil, errors.New("probe_timeout")
	}
}

// probeReality 由 Gate 实测候选伪装站点，返回每个站点的结果与推荐目标。
func (s *Server) probeReality(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	res, err := s.probeRealityTargets(c.Request.Context(), g)
	if err != nil || realityBest(res) == "" {
		detail := "没有找到合适的伪装目标"
		if err != nil {
			detail = err.Error()
		}
		failDetail(c, 422, "reality_probe_failed", detail, gin.H{"result": res})
		return
	}
	c.JSON(200, res)
}

func (s *Server) probeRealityTargets(ctx context.Context, g *ent.Gate) (map[string]any, error) {
	targets := make([]any, 0, len(realityTargets))
	for _, target := range realityTargets {
		targets = append(targets, target)
	}
	return s.gateProbe(ctx, g, contracts.ActionRealityProbe, map[string]any{"targets": targets}, 50*time.Second)
}

func realityBest(res map[string]any) string {
	if res == nil {
		return ""
	}
	best, _ := res["best"].(string)
	return best
}

func (s *Server) nodeView(ctx context.Context, n *ent.Node) gin.H {
	r := s.liveNodeViewReader(ctx)
	r.fingerprints = map[int]nodeFingerprint{}
	return r.nodeView(n)
}

func (r nodeViewReader) nodeView(n *ent.Node) gin.H {
	g, _ := r.gate(n.GateID)
	choice := r.nodeChoice(n, g, nil)
	state, why := r.nodeReadiness(n, g)
	hasDirect := nodeHasEffectiveDirectRoute(n)
	var test *nodeTestResult
	var reach reachResult
	var hasReach bool
	if hasDirect {
		test = r.loadNodeTest(n)
		reach, hasReach = r.loadReach(n.ID, n, g)
	}
	view := gin.H{
		"object_state": computeNodeObjectState(n, g, state, why, test, reach, hasReach, r.now),
		"id":           n.ID, "gate_id": n.GateID, "role": string(n.Role), "name": n.Name, "preset": n.Preset, "kernel": n.Kernel, "protocol": n.Protocol,
		"port": n.Port, "network": n.Network, "security": n.Security, "settings": n.Settings, "cert_id": n.CertID,
		"enabled": n.Enabled, "admin_only": n.AdminOnly, "tags": func() []string {
			if len(n.Tags) == 0 {
				return []string{}
			}
			return slices.Clone(n.Tags)
		}(), "credentials": r.credentialCount(n.ID), "created_at": n.CreatedAt,
		"exit_id": n.ExitID,
	}
	view["display_name"], view["exit_summary"] = choice["display_name"], choice["exit_summary"]
	if e, err := r.exit(n.ExitID); err == nil {
		view["exit"] = r.exitForNode(e, n.GateID)
	}
	if g != nil {
		applied := "applied"
		if g.AppliedRevision < g.ConfigRevision {
			applied = "pending"
		}
		if g.FailedRevision > 0 && g.FailedRevision >= g.ConfigRevision {
			applied = "failed"
		}
		view["application"] = gin.H{"state": applied, "revision": g.ConfigRevision, "applied_revision": g.AppliedRevision}
		view["readiness"] = gin.H{"state": state, "why": why}
		view["gate_name"], view["host"] = g.Name, g.PublicHost
		view["ports"] = nodePorts(n, g)
	}
	view["probe_path"] = "direct"
	if !hasDirect {
		view["probe_path"] = "edge"
		whyText := "此节点仅通过优选入口提供服务，请查看各入口实测"
		if nodeEdgeDirectRootForbidden(n) {
			whyText = "此节点直连根路径已被跳过，仅通过优选入口提供服务，请查看各入口实测"
		}
		view["reach"] = reachResult{Status: "unknown", Why: whyText}
	} else if hasReach {
		view["reach"] = reach
	} else {
		view["reach"] = reachResult{Status: "unknown", Why: "还没有检查过"}
	}
	// 全部用户直连这个节点时的下载速率（近 24 小时第 90 百分位）；没有流量时 minutes 为 0，页面显示「未知」
	rate, rateErr := r.nodeRate(n.ID)
	view["rate"] = rate
	if rateErr != nil {
		r.server.tasks.note("node-rates", rateErr)
		view["rate_error"] = "下载速度读取失败"
	} else {
		r.server.tasks.note("node-rates", nil)
	}
	if test != nil && hasDirect {
		view["test"] = test
	}
	var probeBps *float64
	var probeWhy string
	if hasDirect {
		_, _, probeBps, probeWhy, _ = candidateProbeView(test)
	}
	view["probe_bps"] = probeBps
	view["probe_why"] = probeWhy
	view["subscription_coverage"] = r.subscriptionCoverage(n)
	r.attachEdgeView(n, view)
	r.attachRelayView(n, view)
	return view
}

// nodeViewReader uses the same rendering rules for detail and list reads.
// The list provides a request-local snapshot so rendering never refetches its entities.
type nodeViewReader struct {
	server       *Server
	ctx          context.Context
	now          time.Time
	presets      map[string]Preset
	snapshot     *nodeViewSnapshot
	fingerprints map[int]nodeFingerprint
}

type nodeFingerprint struct {
	value string
	err   error
}

func (s *Server) liveNodeViewReader(ctx context.Context) nodeViewReader {
	return nodeViewReader{server: s, ctx: ctx, now: time.Now()}
}

func nodeViewEntity[T any](rows map[int]*T, id int) (*T, error) {
	if v := rows[id]; v != nil {
		return v, nil
	}
	return nil, &ent.NotFoundError{}
}

func (r nodeViewReader) node(id int) (*ent.Node, error) {
	if r.snapshot != nil {
		return nodeViewEntity(r.snapshot.nodes, id)
	}
	return r.server.Store.Ent.Node.Get(r.ctx, id)
}

func (r nodeViewReader) gate(id int) (*ent.Gate, error) {
	if r.snapshot != nil {
		return nodeViewEntity(r.snapshot.gates, id)
	}
	return r.server.Store.Ent.Gate.Get(r.ctx, id)
}

func (r nodeViewReader) exit(id int) (*ent.Exit, error) {
	if r.snapshot != nil {
		return nodeViewEntity(r.snapshot.exits, id)
	}
	return r.server.Store.Ent.Exit.Get(r.ctx, id)
}

func (r nodeViewReader) certificate(id int) (*ent.Certificate, error) {
	if r.snapshot != nil {
		return nodeViewEntity(r.snapshot.certificates, id)
	}
	return r.server.Store.Ent.Certificate.Get(r.ctx, id)
}

func (r nodeViewReader) preset(id string) (Preset, bool) {
	if r.presets != nil {
		v, ok := r.presets[id]
		return v, ok
	}
	if r.snapshot != nil {
		v, ok := r.snapshot.presets[id]
		return v, ok
	}
	p, ok, err := r.server.findPresetByID(r.ctx, id)
	if err != nil {
		slog.WarnContext(r.ctx, "read preset failed", "preset", id, "err", sanitizeReasonError(err))
		return Preset{}, false
	}
	return p, ok
}

func (r nodeViewReader) locate(host string) geoPlace {
	if r.snapshot == nil {
		return r.server.locate(r.ctx, host)
	}
	if v, ok := r.snapshot.geoCache[host]; ok {
		return v
	}
	v := r.server.locate(r.ctx, host)
	r.snapshot.geoCache[host] = v
	return v
}

func (r nodeViewReader) exitPlace(e *ent.Exit) geoPlace {
	if r.snapshot == nil || e == nil {
		return r.exitPlaceThroughNodes(e, map[int]bool{})
	}
	if v, ok := r.snapshot.exitPlaces[e.ID]; ok {
		return v
	}
	v := r.exitPlaceThroughNodes(e, map[int]bool{})
	r.snapshot.exitPlaces[e.ID] = v
	return v
}

func (r nodeViewReader) probeFingerprint(n *ent.Node, g *ent.Gate) (string, error) {
	if v, ok := r.fingerprints[n.ID]; ok {
		return v.value, v.err
	}
	v, err := r.probePathFingerprint(n, g, map[int]bool{})
	if r.fingerprints != nil {
		r.fingerprints[n.ID] = nodeFingerprint{v, err}
	}
	return v, err
}

func (r nodeViewReader) sourceProbeConfig(e *ent.Exit) (string, error) {
	sp, err := specOf(e.Source)
	if err != nil {
		return "", err
	}
	if r.snapshot == nil {
		sources, err := r.server.readProbeSources(r.ctx, []sourceSpec{sp})
		if err != nil {
			return "", err
		}
		return sources.sourceConfig(sp)
	}
	key := probeSourceKey(sp)
	if v, ok := r.snapshot.sourceConfigs[key]; ok {
		return v.value, v.err
	}
	value, err := r.snapshot.sources.sourceConfig(sp)
	r.snapshot.sourceConfigs[key] = nodeFingerprint{value, err}
	return value, err
}

// probeSourceKey 区分订阅源出口、机场节点出口与旧订阅组记录，作快照里指纹的缓存键。
func probeSourceKey(sp sourceSpec) string {
	switch {
	case sp.legacyProfile:
		return "legacy-profile"
	case sp.Ref != "":
		return "ref:" + sp.Ref
	default:
		return "source-id:" + itoa(sp.SourceID)
	}
}

func (r nodeViewReader) loadReach(id int, n *ent.Node, g *ent.Gate) (reachResult, bool) {
	raw, ok, err := r.readKV(reachKey(id))
	if err != nil {
		slog.ErrorContext(r.ctx, "loadReach kv read failed", "node_id", id, "err", sanitizeReasonError(err))
		return reachResult{}, false
	}
	if !ok {
		return reachResult{}, false
	}
	var result reachResult
	if err = json.Unmarshal([]byte(raw), &result); err != nil { // json-err-tolerated: treat corrupt cached reach probe as cache miss
		slog.ErrorContext(r.ctx, "loadReach decode failed", "node_id", id, "err", sanitizeReasonError(err))
		return reachResult{}, false
	}
	if result.Binding == "" {
		return reachResult{}, false
	}
	if n == nil {
		n, err = r.node(id)
		if err != nil {
			return reachResult{}, false
		}
	}
	if g == nil {
		g, err = r.gate(n.GateID)
		if err != nil {
			return reachResult{}, false
		}
	}
	binding, err := r.probeFingerprint(n, g)
	if err != nil || result.Binding != binding {
		return reachResult{}, false
	}
	return result, true
}

func (r nodeViewReader) readKV(key string) (string, bool, error) {
	if r.snapshot != nil {
		v, ok := r.snapshot.kv[key]
		return v, ok, nil
	}
	return r.server.Store.KV.Get(r.ctx, key)
}

func (r nodeViewReader) locatedProbe(exitID int, location string, gateID int) (exitProbe, bool, error) {
	owner := exitProbeLocationOwner(exitOwner(exitID), location, gateID)
	raw, ok, err := r.readKV(exitProbeKey(owner))
	if err != nil {
		return exitProbe{}, false, err
	}
	if !ok {
		return exitProbe{}, false, nil
	}
	var p exitProbe
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return exitProbe{}, false, fmt.Errorf("解析出口探测结果失败: %w", err)
	}
	return p, true, nil
}

func (r nodeViewReader) binding(exitID, gateID int) (*ent.ExitBinding, error) {
	if r.snapshot != nil {
		return r.snapshot.bindings[[2]int{exitID, gateID}], nil
	}
	return r.server.exitBinding(r.ctx, exitID, gateID)
}

func (r nodeViewReader) loadGateExit(exitID, gateID int) (storedExit, bool, error) {
	if r.snapshot == nil {
		return r.server.loadGateExit(r.ctx, exitID, gateID)
	}
	b, err := r.binding(exitID, gateID)
	if ent.IsNotFound(err) {
		return storedExit{}, false, nil
	}
	if err != nil {
		return storedExit{}, false, err
	}
	if b == nil || b.Kind != exitbinding.KindSource {
		return storedExit{}, false, nil
	}
	return decodeStoredExit(b.Resolved)
}

func (r nodeViewReader) sourceExitView(id int) (gin.H, error) {
	owner := exitOwner(id)
	if r.snapshot == nil {
		return r.server.exitView(r.ctx, owner)
	}
	raw, ok, err := r.readKV(sourceExitKey(owner))
	if err != nil {
		return nil, err
	}
	if !ok {
		return gin.H{"resolved": nil}, nil
	}
	v, decoded, err := decodeStoredExit([]byte(raw))
	if err != nil {
		return nil, err
	}
	if !decoded {
		return gin.H{"resolved": nil}, nil
	}
	return gin.H(storedExitView(v)), nil
}

func (r nodeViewReader) gateIsActive(gateID int) bool {
	if gateID <= 0 {
		return false
	}
	g, err := r.gate(gateID)
	return err == nil && g != nil && g.Status == gate.StatusActive
}

func (r nodeViewReader) filterActiveReferences(ns []*ent.Node, cs []*ent.Chain, rs []*ent.Route) ([]*ent.Node, []*ent.Chain, []*ent.Route) {
	outN := make([]*ent.Node, 0, len(ns))
	for _, n := range ns {
		if n == nil || !n.Enabled || !r.gateIsActive(n.GateID) {
			continue
		}
		outN = append(outN, n)
	}
	outC := make([]*ent.Chain, 0, len(cs))
	for _, ch := range cs {
		if ch == nil || !ch.Enabled {
			continue
		}
		entry, err := r.node(ch.EntryNodeID)
		if err != nil || entry == nil || !entry.Enabled || !r.gateIsActive(entry.GateID) {
			continue
		}
		outC = append(outC, ch)
	}
	outR := make([]*ent.Route, 0, len(rs))
	for _, rt := range rs {
		if rt == nil || !rt.Enabled || !r.gateIsActive(rt.GateID) {
			continue
		}
		if rt.NodeID != nil {
			n, err := r.node(*rt.NodeID)
			if err != nil || n == nil || !n.Enabled {
				continue
			}
		}
		outR = append(outR, rt)
	}
	return outN, outC, outR
}

func (r nodeViewReader) references(id int) ([]*ent.Node, []*ent.Chain, []*ent.Route, error) {
	if r.snapshot != nil {
		ns, cs, rs := r.filterActiveReferences(r.snapshot.refNodes[id], r.snapshot.refChains[id], r.snapshot.refRoutes[id])
		return ns, cs, rs, nil
	}
	db := r.server.Store.Ent
	ns, err := db.Node.Query().Where(node.ExitIDEQ(id)).Order(ent.Asc(node.FieldID)).All(r.ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	cs, err := db.Chain.Query().Where(chain.ExitIDEQ(id)).Order(ent.Asc(chain.FieldID)).All(r.ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	rs, err := db.Route.Query().Where(route.ExitIDEQ(id)).Order(ent.Asc(route.FieldID)).All(r.ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	fns, fcs, frs := r.filterActiveReferences(ns, cs, rs)
	return fns, fcs, frs, nil
}

func (r nodeViewReader) relayExits(nodeID int) ([]*ent.Exit, error) {
	if r.snapshot != nil {
		return r.snapshot.relayExitsByNode[nodeID], nil
	}
	return r.server.Store.Ent.Exit.Query().
		Where(entexit.KindEQ(entexit.KindNode), entexit.ExitNodeIDEQ(nodeID)).
		Order(ent.Asc(entexit.FieldID)).
		All(r.ctx)
}

func (r nodeViewReader) attachRelayView(n *ent.Node, view gin.H) {
	relayExits, err := r.relayExits(n.ID)
	if err != nil {
		return
	}
	if !isRelayNode(n) && len(relayExits) == 0 {
		return
	}
	var sharedExit *ent.Exit
	refs := []gin.H{}
	for _, ex := range relayExits {
		if ex.OwnerUserID == nil && sharedExit == nil {
			sharedExit = ex
		}
		ns, cs, rs, refErr := r.references(ex.ID)
		if refErr != nil {
			continue
		}
		for _, entry := range ns {
			eg, _ := r.gate(entry.GateID)
			gateName := ""
			if eg != nil {
				gateName = eg.Name
			}
			refs = append(refs, gin.H{
				"type":        "node",
				"node_id":     entry.ID,
				"node_name":   entry.Name,
				"gate_id":     entry.GateID,
				"gate_name":   gateName,
				"gate_online": eg != nil && gateOnline(eg),
			})
		}
		for _, ch := range cs {
			entry, nErr := r.node(ch.EntryNodeID)
			if nErr != nil || entry == nil {
				continue
			}
			eg, _ := r.gate(entry.GateID)
			gateName := ""
			if eg != nil {
				gateName = eg.Name
			}
			refs = append(refs, gin.H{
				"type":        "chain",
				"chain_id":    ch.ID,
				"chain_name":  ch.Name,
				"node_id":     entry.ID,
				"node_name":   entry.Name,
				"gate_id":     entry.GateID,
				"gate_name":   gateName,
				"gate_online": eg != nil && gateOnline(eg),
			})
		}
		for _, rt := range rs {
			eg, _ := r.gate(rt.GateID)
			gateName := ""
			if eg != nil {
				gateName = eg.Name
			}
			item := gin.H{
				"type":        "route",
				"route_id":    rt.ID,
				"gate_id":     rt.GateID,
				"gate_name":   gateName,
				"gate_online": eg != nil && gateOnline(eg),
			}
			if rt.NodeID != nil {
				if entry, nErr := r.node(*rt.NodeID); nErr == nil && entry != nil {
					item["node_id"] = entry.ID
					item["node_name"] = entry.Name
				}
			}
			refs = append(refs, item)
		}
	}
	view["relay_refs"] = refs
	if sharedExit != nil {
		view["relay_exit_id"] = sharedExit.ID
		view["relay_remark"] = sharedExit.Remark
	} else {
		view["relay_exit_id"] = (*int)(nil)
		view["relay_remark"] = (*string)(nil)
	}
}

func (r nodeViewReader) exitForNode(e *ent.Exit, gateID int) gin.H {
	var v gin.H
	if r.snapshot == nil {
		v, _ = r.exitResourceView(e)
	} else {
		base, ok := r.snapshot.exitBaseCache[e.ID]
		if !ok {
			base, _ = r.exitResourceView(e)
			r.snapshot.exitBaseCache[e.ID] = base
		}
		v = maps.Clone(base)
	}
	if err := r.attachMatchingProbe(v, e.ID, gateID); err != nil {
		slog.ErrorContext(r.ctx, "exitForNode attachMatchingProbe failed", "exit_id", e.ID, "gate_id", gateID, "error", err)
	}
	return v
}

func (r nodeViewReader) credentialCount(id int) int {
	if r.snapshot == nil {
		count, _ := r.server.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(id), credential.InternalEQ(false), credential.ProbeParentIDIsNil()).Count(r.ctx)
		return count
	}
	count := 0
	for _, c := range r.snapshot.credentials.byNode[id] {
		if !c.Internal && c.ProbeParentID == nil {
			count++
		}
	}
	return count
}

func (r nodeViewReader) nodeReadiness(n *ent.Node, g *ent.Gate) (string, string) {
	if r.snapshot == nil {
		return r.server.nodeReadiness(r.ctx, n, g)
	}
	pool, err := r.edgePool(n)
	in := nodeReadinessInputs{data: r.snapshot.credentials, pool: pool, err: err}
	if isRelayNode(n) {
		c := r.snapshot.uotCaps[n.GateID]
		in.uot, in.err = c.supported, c.err
	}
	return evaluateNodeReadiness(n, g, in, r.now)
}

func (r nodeViewReader) edgePool(n *ent.Node) (*ent.EdgePool, error) {
	if r.snapshot == nil {
		return r.server.nodeEdgePool(r.ctx, n)
	}
	if hasNodeEdgePool(n) {
		return nodeViewEntity(r.snapshot.pools, *n.EdgePoolID)
	}
	return nil, nil
}

func (r nodeViewReader) edgeCandidateSummary(poolID int) (edgeCandidateSummary, bool) {
	if poolID <= 0 {
		return newEdgeCandidateSummary(), false
	}
	if r.snapshot != nil {
		sum, ok := r.snapshot.edgeSummaries[poolID]
		return sum, ok
	}
	sum, err := r.server.readEdgeCandidateSummary(r.ctx, poolID)
	if err != nil {
		return newEdgeCandidateSummary(), false
	}
	return sum, true
}

func (r nodeViewReader) subscriptionCoverage(n *ent.Node) gin.H {
	var users []*ent.User
	var links []*ent.Link
	if r.snapshot != nil && r.snapshot.coverageLoaded {
		users = r.snapshot.coverageUsers
		links = r.snapshot.coverageLinks
	} else if r.server != nil && r.server.Store != nil {
		var err error
		users, err = r.server.Store.Ent.User.Query().Where(user.EnabledEQ(true)).All(r.ctx)
		if err != nil {
			users = nil
		}
		links, err = r.server.Store.Ent.Link.Query().Where(link.EnabledEQ(true)).All(r.ctx)
		if err != nil {
			links = nil
		}
	}
	authUsers := map[int]bool{}
	for _, u := range users {
		if !u.Enabled || !userCanAccessNode(u, n) {
			continue
		}
		if u.ExpiresAt != nil && !u.ExpiresAt.After(r.now) {
			continue
		}
		if n.Protocol == "wireguard" && !u.Unlimited {
			continue
		}
		if u.AllNodes || contains(u.NodeIds, n.ID) {
			authUsers[u.ID] = true
		}
	}
	activeLinks := 0
	for _, l := range links {
		if !l.Enabled || !authUsers[l.UserID] {
			continue
		}
		if l.StartsAt != nil && r.now.Before(*l.StartsAt) {
			continue
		}
		if l.EndsAt != nil && !l.EndsAt.After(r.now) {
			continue
		}
		if l.AllNodes || contains(l.NodeIds, n.ID) {
			activeLinks++
		}
	}
	activeCands, shadowCands := 0, 0
	if hasNodeEdgePool(n) && n.EdgePoolID != nil {
		if sum, ok := r.edgeCandidateSummary(*n.EdgePoolID); ok {
			activeCands = sum.ActiveCount
			shadowCands = sum.ShadowCount
		}
	}
	return gin.H{
		"authorized_users":       len(authUsers),
		"active_links":           activeLinks,
		"edge_active_candidates": activeCands,
		"edge_shadow_candidates": shadowCands,
	}
}

func (r nodeViewReader) nodeRate(id int) (rateStat, error) {
	if r.snapshot != nil {
		return r.snapshot.rates[id], r.snapshot.rateErr
	}
	rows, err := r.server.nodeRatesAt(r.ctx, []int{id}, time.Now())
	return rows[id], err
}

type nodeViewSnapshot struct {
	sources          *probeSourceSnapshot
	nodes            map[int]*ent.Node
	gates            map[int]*ent.Gate
	exits            map[int]*ent.Exit
	certificates     map[int]*ent.Certificate
	bindings         map[[2]int]*ent.ExitBinding
	refNodes         map[int][]*ent.Node
	refChains        map[int][]*ent.Chain
	refRoutes        map[int][]*ent.Route
	relayExitsByNode map[int][]*ent.Exit
	routesByGate     map[int][]*ent.Route
	uot              map[string]*uotEndpoint
	uotCaps          map[int]nodeUoTCapability
	credentials      nodeCredentials
	pools            map[int]*ent.EdgePool
	edgeSummaries    map[int]edgeCandidateSummary
	coverageUsers    []*ent.User
	coverageLinks    []*ent.Link
	coverageLoaded   bool
	presets          map[string]Preset
	kv               map[string]string
	rates            map[int]rateStat
	rateErr          error
	exitBaseCache    map[int]gin.H
	exitPlaces       map[int]geoPlace
	geoCache         map[string]geoPlace
	sourceConfigs    map[string]nodeFingerprint
}

type nodeUoTCapability struct {
	supported bool
	err       error
}

func nodeViewRows[T any](ids []int, load func([]int) ([]*T, error)) ([]*T, error) {
	var rows []*T
	for chunk := range slices.Chunk(dedupeSortedInts(ids), 500) {
		batch, err := load(chunk)
		if err != nil {
			return nil, err
		}
		rows = append(rows, batch...)
	}
	return rows, nil
}

func nodeViewMap[T any](ids []int, load func([]int) ([]*T, error), key func(*T) int) (map[int]*T, error) {
	rows, err := nodeViewRows(ids, load)
	return indexNodeViewRows(rows, key), err
}

func indexNodeViewRows[T any](rows []*T, key func(*T) int) map[int]*T {
	out := make(map[int]*T, len(rows))
	for _, row := range rows {
		out[key(row)] = row
	}
	return out
}

func nodeViewMapEither[T any](ids, other []int, load func([]int, []int) ([]*T, error), key func(*T) int) (map[int]*T, error) {
	ids, other = dedupeSortedInts(ids), dedupeSortedInts(other)
	out := map[int]*T{}
	for len(ids)+len(other) > 0 {
		a := min(len(ids), 500)
		b := min(len(other), 500-a)
		rows, err := load(ids[:a], other[:b])
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[key(row)] = row
		}
		ids, other = ids[a:], other[b:]
	}
	return out, nil
}

func (s *Server) nodeViews(ctx context.Context, items []*ent.Node) ([]gin.H, error) {
	out := make([]gin.H, 0, len(items))
	if len(items) == 0 {
		return out, nil
	}
	snap, err := s.readNodeViewSnapshot(ctx, items)
	if err != nil {
		return nil, err
	}
	r := s.liveNodeViewReader(ctx)
	r.snapshot = snap
	r.fingerprints = make(map[int]nodeFingerprint, len(items))
	for _, n := range items {
		out = append(out, r.nodeView(n))
	}
	return out, nil
}

func (s *Server) readNodeViewSnapshot(ctx context.Context, items []*ent.Node) (*nodeViewSnapshot, error) {
	db := s.Store.Ent
	d := &nodeViewSnapshot{
		nodes: indexNodeViewRows(items, func(n *ent.Node) int { return n.ID }),
		exits: map[int]*ent.Exit{}, bindings: map[[2]int]*ent.ExitBinding{},
		refNodes: map[int][]*ent.Node{}, refChains: map[int][]*ent.Chain{}, refRoutes: map[int][]*ent.Route{},
		relayExitsByNode: map[int][]*ent.Exit{},
		routesByGate:     map[int][]*ent.Route{}, uot: map[string]*uotEndpoint{}, uotCaps: map[int]nodeUoTCapability{},
		exitBaseCache: map[int]gin.H{}, exitPlaces: map[int]geoPlace{}, geoCache: map[string]geoPlace{}, sourceConfigs: map[string]nodeFingerprint{},
	}
	var nodeIDs, rootExitIDs, relayGateIDs []int
	for _, n := range items {
		nodeIDs = append(nodeIDs, n.ID)
		rootExitIDs = append(rootExitIDs, n.ExitID)
		if isRelayNode(n) {
			relayGateIDs = append(relayGateIDs, n.GateID)
		}
	}
	relayNodeIDs := dedupeSortedInts(nodeIDs)
	baseExitIDs := dedupeSortedInts(rootExitIDs)
	depth0Exits, rErr := nodeViewMapEither(baseExitIDs, relayNodeIDs, func(exitIDs, targetNodeIDs []int) ([]*ent.Exit, error) {
		var preds []predicate.Exit
		if len(exitIDs) > 0 {
			preds = append(preds, entexit.IDIn(exitIDs...))
		}
		if len(targetNodeIDs) > 0 {
			preds = append(preds, entexit.And(entexit.KindEQ(entexit.KindNode), entexit.ExitNodeIDIn(targetNodeIDs...)))
		}
		return db.Exit.Query().Where(entexit.Or(preds...)).Order(ent.Asc(entexit.FieldID)).All(ctx)
	}, func(e *ent.Exit) int { return e.ID })
	if rErr != nil {
		return nil, fmt.Errorf("节点出口: %w", rErr)
	}
	nodeIDSet := make(map[int]bool, len(nodeIDs))
	for _, id := range nodeIDs {
		nodeIDSet[id] = true
	}
	depth0List := make([]*ent.Exit, 0, len(depth0Exits))
	for _, ex := range depth0Exits {
		depth0List = append(depth0List, ex)
		d.exits[ex.ID] = ex
		if ex.Kind == entexit.KindNode && ex.ExitNodeID != nil && nodeIDSet[*ex.ExitNodeID] {
			d.relayExitsByNode[*ex.ExitNodeID] = append(d.relayExitsByNode[*ex.ExitNodeID], ex)
			rootExitIDs = append(rootExitIDs, ex.ID)
		}
	}
	for _, list := range d.relayExitsByNode {
		slices.SortFunc(list, func(a, b *ent.Exit) int { return a.ID - b.ID })
	}
	rootExitIDs = dedupeSortedInts(rootExitIDs)
	var err error
	d.credentials, err = s.readNodeCredentials(ctx, items, rootExitIDs)
	if err != nil {
		return nil, fmt.Errorf("节点凭据或链式代理: %w", err)
	}
	entryNodes := d.indexChainReferences(rootExitIDs)
	uotKeys, err := d.readExitPaths(ctx, db, rootExitIDs, depth0List, entryNodes)
	if err != nil {
		return nil, fmt.Errorf("出口路径: %w", err)
	}
	var capGateIDs []int
	readResources := func(extra []predicate.Resource) ([]*ent.Resource, error) {
		artifacts, gates, e := d.readNodeViewResources(ctx, db, uotKeys, extra)
		capGateIDs, err = gates, e
		return artifacts, e
	}
	specs, err := d.sourceExitSpecs()
	if err != nil {
		return nil, fmt.Errorf("出口订阅源规格: %w", err)
	}
	d.sources, err = s.readProbeSources(ctx, specs)
	if err != nil {
		return nil, fmt.Errorf("出口订阅源: %w", err)
	}
	if d.needsPresets(items) {
		var pErr error
		d.presets, pErr = s.presetMap(ctx, readResources)
		if err == nil && pErr != nil {
			return nil, fmt.Errorf("节点方案: %w", pErr)
		}
	} else {
		_, err = readResources(nil)
	}
	if err != nil {
		return nil, fmt.Errorf("节点路径资源: %w", err)
	}
	certIDs, gateIDs := d.relatedNodesAndGates()
	gateIDs = append(gateIDs, capGateIDs...)
	d.gates, err = nodeViewMap(gateIDs, func(ids []int) ([]*ent.Gate, error) {
		return db.Gate.Query().Where(gate.IDIn(ids...)).All(ctx)
	}, func(g *ent.Gate) int { return g.ID })
	if err != nil {
		return nil, fmt.Errorf("VPS 及心跳: %w", err)
	}
	d.certificates, err = nodeViewMap(certIDs, func(ids []int) ([]*ent.Certificate, error) {
		return db.Certificate.Query().Where(certificate.IDIn(ids...)).Select(certificate.FieldCertPem, certificate.FieldSha256).All(ctx)
	}, func(c *ent.Certificate) int { return c.ID })
	if err != nil {
		return nil, fmt.Errorf("节点证书: %w", err)
	}
	if err = d.readUoTCapabilities(ctx, db, append(capGateIDs, relayGateIDs...)); err != nil {
		return nil, fmt.Errorf("VPS 能力: %w", err)
	}
	d.pools, err = s.readNodeEdgePools(ctx, items)
	if err != nil {
		return nil, fmt.Errorf("优选入口池: %w", err)
	}
	d.edgeSummaries, err = s.readNodeEdgeCandidateSummaries(ctx, d.pools)
	if err != nil {
		return nil, fmt.Errorf("优选候选摘要: %w", err)
	}
	d.rates, d.rateErr = s.nodeRatesAt(ctx, nodeIDs, time.Now())
	if len(items) > 0 {
		d.coverageUsers, err = db.User.Query().Where(user.EnabledEQ(true)).All(ctx)
		if err != nil {
			return nil, fmt.Errorf("订阅覆盖用户: %w", err)
		}
		d.coverageLinks, err = db.Link.Query().Where(link.EnabledEQ(true)).All(ctx)
		if err != nil {
			return nil, fmt.Errorf("订阅覆盖链接: %w", err)
		}
		d.coverageLoaded = true
	}
	d.kv, err = s.Store.KV.MGet(ctx, d.observationKeys(items, rootExitIDs)...)
	if err != nil {
		return nil, fmt.Errorf("节点及出口观测: %w", err)
	}
	return d, nil
}

func (d *nodeViewSnapshot) indexChainReferences(exits []int) []int {
	var entryNodes []int
	for _, ch := range d.credentials.chains {
		if _, ok := slices.BinarySearch(exits, ch.ExitID); ok {
			d.refChains[ch.ExitID] = append(d.refChains[ch.ExitID], ch)
			entryNodes = append(entryNodes, ch.EntryNodeID)
		}
	}
	for _, chains := range d.refChains {
		slices.SortFunc(chains, func(a, b *ent.Chain) int { return a.ID - b.ID })
	}
	return entryNodes
}

// Walk desired paths for fingerprints and locations, and applied paths for UDP.
// The three consumers cap their traversal at eight links (nine entities).
func (d *nodeViewSnapshot) readExitPaths(ctx context.Context, db *ent.Client, rootExitIDs []int, depth0Exits []*ent.Exit, entryNodes []int) ([]string, error) {
	seenExits, seenNodes, seenRouteGates := map[int]bool{}, map[int]bool{}, map[int]bool{}
	var keys []string
	exitIDs := rootExitIDs
	for depth := 0; depth <= 8 && (len(exitIDs) != 0 || len(entryNodes) != 0); depth++ {
		exitIDs = markNodeViewIDs(seenExits, exitIDs)
		var exits []*ent.Exit
		var err error
		if depth == 0 {
			exits = depth0Exits
			for _, e := range exits {
				seenExits[e.ID] = true
			}
		} else {
			exits, err = nodeViewRows(exitIDs, func(ids []int) ([]*ent.Exit, error) {
				return db.Exit.Query().Where(entexit.IDIn(ids...)).All(ctx)
			})
			if err != nil {
				return nil, err
			}
		}
		bindingIDs := exitIDs
		if depth > 0 {
			bindingIDs = nil
			for _, e := range exits {
				if e.Tag != "direct" || e.Kind == entexit.KindSource {
					bindingIDs = append(bindingIDs, e.ID)
				}
			}
		}
		bindings, err := nodeViewRows(bindingIDs, func(ids []int) ([]*ent.ExitBinding, error) {
			return db.ExitBinding.Query().Where(exitbinding.ExitIDIn(ids...)).All(ctx)
		})
		if err != nil {
			return nil, err
		}
		var downstream, missingNodes []int
		for _, e := range exits {
			d.exits[e.ID] = e
			if e.ExitNodeID != nil {
				downstream = append(downstream, *e.ExitNodeID)
				if e.Kind == entexit.KindNode {
					keys = append(keys, uotFormalKey(e.ID, *e.ExitNodeID))
				}
			}
		}
		for _, b := range bindings {
			d.bindings[[2]int{b.ExitID, b.GateID}] = b
			if b.Kind == exitbinding.KindNode && b.ExitNodeID != nil {
				downstream = append(downstream, *b.ExitNodeID)
				keys = append(keys, uotFormalKey(b.ExitID, *b.ExitNodeID))
			}
		}
		downstream = markNodeViewIDs(seenNodes, downstream)
		for _, id := range append(entryNodes, downstream...) {
			if d.nodes[id] == nil {
				missingNodes = append(missingNodes, id)
			}
		}
		entryNodes = nil
		var rootRefs []int
		if depth == 0 {
			rootRefs = rootExitIDs
		}
		ns, err := nodeViewMapEither(missingNodes, rootRefs, func(ids, exits []int) ([]*ent.Node, error) {
			return db.Node.Query().Where(node.Or(node.IDIn(ids...), node.ExitIDIn(exits...))).All(ctx)
		}, func(n *ent.Node) int { return n.ID })
		if err != nil {
			return nil, err
		}
		for id, n := range ns {
			if _, exists := d.nodes[id]; !exists {
				d.nodes[id] = n
			}
			if _, ok := slices.BinarySearch(rootRefs, n.ExitID); ok {
				d.refNodes[n.ExitID] = append(d.refNodes[n.ExitID], n)
			}
		}
		for _, id := range rootRefs {
			slices.SortFunc(d.refNodes[id], func(a, b *ent.Node) int { return a.ID - b.ID })
		}
		var routeGates []int
		exitIDs = nil
		for _, id := range downstream {
			if n := d.nodes[id]; n != nil {
				exitIDs = append(exitIDs, n.ExitID)
				routeGates = append(routeGates, n.GateID)
			}
		}
		newRouteGates := markNodeViewIDs(seenRouteGates, routeGates)
		slices.Sort(newRouteGates)
		routes, err := nodeViewMapEither(rootRefs, newRouteGates, func(exits, gates []int) ([]*ent.Route, error) {
			return db.Route.Query().Where(route.Or(route.ExitIDIn(exits...), route.And(route.GateIDIn(gates...), route.EnabledEQ(true), route.Or(route.UserIDIsNil(), route.UserIDEQ(0))))).All(ctx)
		}, func(r *ent.Route) int { return r.ID })
		if err != nil {
			return nil, err
		}
		for _, rule := range routes {
			if _, ok := slices.BinarySearch(rootRefs, rule.ExitID); ok {
				d.refRoutes[rule.ExitID] = append(d.refRoutes[rule.ExitID], rule)
			}
			if _, ok := slices.BinarySearch(newRouteGates, rule.GateID); ok && rule.Enabled && (rule.UserID == nil || *rule.UserID == 0) {
				d.routesByGate[rule.GateID] = append(d.routesByGate[rule.GateID], rule)
			}
		}
		for _, id := range rootRefs {
			slices.SortFunc(d.refRoutes[id], func(a, b *ent.Route) int { return a.ID - b.ID })
		}
		for _, id := range downstream {
			if n := d.nodes[id]; n != nil {
				for _, rule := range d.routesByGate[n.GateID] {
					if rule.NodeID == nil || *rule.NodeID == n.ID {
						exitIDs = append(exitIDs, rule.ExitID)
					}
				}
			}
		}
	}
	return keys, nil
}

func markNodeViewIDs(seen map[int]bool, ids []int) []int {
	var out []int
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (d *nodeViewSnapshot) readNodeViewResources(ctx context.Context, db *ent.Client, keys []string, extra []predicate.Resource) ([]*ent.Resource, []int, error) {
	slices.Sort(keys)
	keys = slices.Compact(keys)
	var artifacts []*ent.Resource
	var gateIDs []int
	for len(keys) != 0 || len(extra) != 0 {
		count := min(500, len(keys))
		predicates := extra
		if count > 0 {
			predicates = append(predicates, resource.And(resource.KindEQ(uotResourceKind), resource.KeyIn(keys[:count]...)))
		}
		rows, err := db.Resource.Query().Where(resource.Or(predicates...)).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		extra, keys = nil, keys[count:]
		for _, row := range rows {
			if row.Kind == kernelArtifactKind {
				artifacts = append(artifacts, row)
				continue
			}
			p, err := decodeUoT(row)
			if err != nil || p.Probe {
				continue
			}
			d.uot[row.Key] = p
			gateIDs = append(gateIDs, p.GateID)
			for _, entry := range p.Entries {
				gateIDs = append(gateIDs, entry.EntryID)
			}
		}
	}
	return artifacts, gateIDs, nil
}

func (d *nodeViewSnapshot) readUoTCapabilities(ctx context.Context, db *ent.Client, ids []int) error {
	rows, err := nodeViewRows(ids, func(ids []int) ([]*ent.WorkerCapability, error) {
		return db.WorkerCapability.Query().Where(workercapability.IDIn(ids...)).All(ctx)
	})
	if err != nil {
		return err
	}
	for _, row := range rows {
		var c contracts.CapabilityDocument
		err := contracts.DecodeStrict([]byte(row.Document), &c, 256<<10)
		if err == nil {
			err = c.Validate()
		}
		d.uotCaps[row.ID] = nodeUoTCapability{supported: err == nil && c.ConfigFeatures[contracts.ConfigUoT] >= 1 && c.ConfigFeatures[contracts.ConfigOutboundBridges] >= 1, err: err}
	}
	return nil
}

func (d *nodeViewSnapshot) relatedNodesAndGates() (certIDs, gateIDs []int) {
	for _, n := range d.nodes {
		gateIDs = append(gateIDs, n.GateID)
		if n.CertID != nil {
			certIDs = append(certIDs, *n.CertID)
		}
	}
	for _, e := range d.exits {
		gateIDs = append(gateIDs, exitGateID(e))
	}
	for _, rs := range d.refRoutes {
		for _, r := range rs {
			gateIDs = append(gateIDs, r.GateID)
		}
	}
	return certIDs, gateIDs
}

func (d *nodeViewSnapshot) needsPresets(items []*ent.Node) bool {
	for _, n := range items {
		if d.nodeNeedsPreset(n) {
			return true
		}
	}
	for _, ns := range d.refNodes {
		for _, n := range ns {
			if d.nodeNeedsPreset(n) {
				return true
			}
		}
	}
	return false
}

func (d *nodeViewSnapshot) nodeNeedsPreset(n *ent.Node) bool {
	e := d.exits[n.ExitID]
	return n.Preset != "" && (e == nil || e.Kind == entexit.KindFreedom)
}

func (d *nodeViewSnapshot) sourceExitSpecs() ([]sourceSpec, error) {
	var specs []sourceSpec
	for _, n := range d.nodes {
		e := d.exits[n.ExitID]
		if e == nil || e.Kind != entexit.KindSource || hasAppliedSource(d.bindings[[2]int{e.ID, n.GateID}]) {
			continue
		}
		sp, err := specOf(e.Source)
		if err != nil {
			return nil, fmt.Errorf("出口 #%d: %w", e.ID, err)
		}
		specs = append(specs, sp)
	}
	return specs, nil
}

func (d *nodeViewSnapshot) observationKeys(items []*ent.Node, rootExitIDs []int) []string {
	keys := map[string]bool{}
	addProbe := func(id, gid int) { keys[exitProbeKey(exitProbeLocationOwner(exitOwner(id), "gate", gid))] = true }
	for _, n := range items {
		keys[reachKey(n.ID)], keys[nodeTestKey(n.ID)] = true, true
	}
	for _, id := range rootExitIDs {
		if e := d.exits[id]; e != nil && e.Kind == entexit.KindSource {
			keys[sourceExitKey(exitOwner(id))] = true
		}
		keys[exitProbeKey(exitProbeLocationOwner(exitOwner(id), "center", 0))] = true
		for _, ch := range d.refChains[id] {
			if n := d.nodes[ch.EntryNodeID]; n != nil {
				addProbe(id, n.GateID)
			}
		}
		for _, r := range d.refRoutes[id] {
			addProbe(id, r.GateID)
		}
	}
	for _, n := range d.nodes {
		addProbe(n.ExitID, n.GateID)
	}
	for _, b := range d.bindings {
		addProbe(b.ExitID, b.GateID)
	}
	return slices.Sorted(maps.Keys(keys))
}

func (s *Server) listNodes(c *gin.Context) {
	ctx := c.Request.Context()
	q := s.Store.Ent.Node.Query().Order(ent.Asc(node.FieldGateID), ent.Asc(node.FieldID))
	if gid, err := strconv.Atoi(c.Query("gate_id")); err == nil {
		q = q.Where(node.GateIDEQ(gid))
	}
	items, err := q.All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out, err := s.nodeViews(ctx, items)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if len(items) > 0 {
		usage, usageErr := s.nodeUsages(ctx)
		for i, n := range items {
			withNodeUsage(out[i], usage, usageErr, n.ID)
		}
	}
	c.JSON(200, gin.H{"items": out})
}

// withNodeUsage 附上近 7 天用量；读取失败时给出原因，不当作没有用量。
func withNodeUsage(view gin.H, usage map[int]nodeUsage, err error, id int) gin.H {
	if err != nil {
		view["usage_error"] = "用量读取失败"
		return view
	}
	u := usage[id]
	u.Days = nodeUsageDays
	view["usage"] = u
	return view
}

func (s *Server) nodeParam(c *gin.Context) (*ent.Node, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		failure(c, 400, "invalid_id")
		return nil, false
	}
	n, err := s.Store.Ent.Node.Get(c.Request.Context(), id)
	if err != nil {
		failure(c, 404, "node_not_found")
		return nil, false
	}
	return n, true
}

func (s *Server) getNode(c *gin.Context) {
	if n, ok := s.nodeParam(c); ok {
		usage, err := s.nodeUsages(c.Request.Context())
		c.JSON(200, withNodeUsage(s.nodeView(c.Request.Context(), n), usage, err, n.ID))
	}
}

// checkPort 校验手动指定的端口没有被本项目其他节点或 Gate 上的其他程序占用。
func (s *Server) checkPort(ctx context.Context, g *ent.Gate, port, self int) error {
	if port < 1024 || port > 65535 {
		return errors.New("invalid_port")
	}
	return s.checkPortDB(ctx, s.Store.Ent, g, port, self)
}

func failNodePort(c *gin.Context, err error) {
	status := 409
	if err.Error() == "port_in_use_on_gate" {
		status = 422
	}
	failure(c, status, err.Error())
}

func (s *Server) checkPortDB(ctx context.Context, db *ent.Client, g *ent.Gate, port, self int) error {
	nodes, err := db.Node.Query().Where(node.GateIDEQ(g.ID), node.PortEQ(port)).All(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.ID != self {
			return errors.New("port_in_use")
		}
	}
	managed, err := s.gateManagedPortsDB(ctx, db, g)
	if err != nil {
		return err
	}
	if managed[port] {
		return errors.New("port_in_use")
	}
	own, err := s.gateOwnPortsDB(ctx, db, g)
	if err != nil {
		return err
	}
	if port == g.XrayStatsPort || port == g.SingboxStatsPort {
		return errors.New("port_in_use")
	}
	if foreignPorts(g, own)[port] {
		return errors.New("port_in_use_on_gate")
	}
	return nil
}

// resolveExitSpec 把出口描述解析成具体出口（还不实测）。self 是正在保存的节点（不能以自己为出口）。
func (s *Server) resolveExitSpec(ctx context.Context, self int, spec ExitSpec, publicOnly bool, cc chainCtx) (resolvedExit, error) {
	switch spec.Kind {
	case "socks5", "http", "https":
		if publicOnly && (literalPrivate(spec.Address) || strings.EqualFold(strings.Trim(strings.TrimSpace(spec.Address), "[]"), "localhost")) {
			return resolvedExit{}, errors.New("exit_not_public: 只能填公网地址")
		}
		if !validHostPort(spec.Address, spec.Port) || len(spec.Username) > 255 || len(spec.Password) > 255 {
			return resolvedExit{}, errors.New("invalid_chain: 请填写有效的地址与 1–65535 的端口")
		}
		o := proxyExit(spec.Kind, spec.Address, spec.Port, spec.Username, spec.Password)
		return resolvedExit{Outbound: o, Links: []string{proxyLink(spec.Kind, spec.Address, spec.Port, spec.Username, spec.Password)}}, nil
	case "link":
		o, name, err := parseConfirmedExitLink(spec.Link, spec.InsecureIdentities)
		if err != nil {
			return resolvedExit{}, fmt.Errorf("invalid_link: %v", err)
		}
		if publicOnly && (literalPrivate(o.Address) || strings.EqualFold(o.Address, "localhost")) {
			return resolvedExit{}, errors.New("exit_not_public: 只能用公网地址的节点")
		}
		return resolvedExit{Outbound: o, Names: []string{name}, Links: []string{strings.TrimSpace(spec.Link)}}, nil
	case "source":
		sp := spec.source()
		if err := s.checkSourceAccess(ctx, sp, cc); err != nil {
			return resolvedExit{}, err
		}
		if sp.SourceID > 0 {
			if _, err := s.Store.Ent.SubSource.Get(ctx, sp.SourceID); err != nil {
				return resolvedExit{}, errors.New("source_not_found")
			}
		}
		var kernels []string
		if cc.kernel != "" {
			kernels = []string{cc.kernel}
		} else if cc.gate != nil {
			var err error
			kernels, err = s.gateExitKernels(ctx, cc.gate.ID)
			if err != nil {
				return resolvedExit{}, err
			}
		}
		ex, err := s.resolveSpec(ctx, cc.gate, kernels, sp, publicOnly)
		if err != nil {
			return resolvedExit{}, fmt.Errorf("chain_exit_unavailable: %v", err)
		}
		return ex, nil
	case "node":
		if spec.NodeID == self {
			return resolvedExit{}, errors.New("chain_self")
		}
		exit, err := s.Store.Ent.Node.Get(ctx, spec.NodeID)
		if err != nil || !exit.Enabled {
			return resolvedExit{}, errors.New("chain_exit_unavailable")
		}
		if cc.gate != nil && cc.gate.ID == exit.GateID {
			return resolvedExit{}, errors.New("exit_same_gate")
		}
		if cc.gate == nil {
			return resolvedExit{}, errors.New("链路两端必须支持原生 UDP over TCP")
		}
		entryCap, capErr := s.uotCapability(ctx, cc.gate.ID)
		if capErr != nil {
			return resolvedExit{}, capErr
		}
		exitCap, capErr := s.uotCapability(ctx, exit.GateID)
		if capErr != nil {
			return resolvedExit{}, capErr
		}
		if !entryCap || !exitCap {
			return resolvedExit{}, errors.New("链路两端必须支持原生 UDP over TCP")
		}
		// 出口节点自身也走链时可能成环：最多追 8 跳。
		seen := map[int]bool{}
		for hop, cur := 0, exit; cur != nil; hop++ {
			if cur.ID == self || seen[cur.ID] || hop > 8 {
				return resolvedExit{}, errors.New("chain_cycle")
			}
			seen[cur.ID] = true
			e, err := s.Store.Ent.Exit.Get(ctx, cur.ExitID)
			if err != nil {
				return resolvedExit{}, err
			}
			if e.Kind != "node" || e.ExitNodeID == nil {
				break
			}
			cur, err = s.Store.Ent.Node.Get(ctx, *e.ExitNodeID)
			if err != nil {
				return resolvedExit{}, err
			}
		}

		eg, err := s.Store.Ent.Gate.Get(ctx, exit.GateID)
		if err != nil || eg.PublicHost == "" {
			return resolvedExit{}, errors.New("chain_exit_no_address")
		}
		o := contracts.Outbound{Protocol: "shadowsocks", Address: eg.PublicHost, Port: nodePort(exit), Username: uotMethod, Password: "probe", Settings: map[string]any{"udp_over_tcp": true}}
		return resolvedExit{Outbound: o, Names: []string{exit.Name}, TestNodeID: exit.ID}, nil
	}
	return resolvedExit{}, errors.New("invalid_chain")
}

// validateExitSpec 校验链式代理出口、确认入口内核能连接它，并在入口 Gate 上实测（probe 为真时）。
// 返回实测结果，由调用方在保存后记到所属对象上。
func (s *Server) validateExitSpec(ctx context.Context, entry *ent.Gate, self int, spec ExitSpec, publicOnly, probe bool, cc chainCtx) (*exitProbe, error) {
	if spec.Kind == "freedom" || spec.Kind == "blackhole" {
		return nil, nil
	}
	cc.gate = entry
	ex, err := s.resolveExitSpec(ctx, self, spec, publicOnly, cc)
	if err != nil {
		return nil, err
	}
	ex.ExitID = cc.exitID
	if ex.Outbound.Protocol == "group" {
		if err = s.checkGroupSupport(ctx, entry, cc.kernel); err != nil {
			return nil, fmt.Errorf("group_unsupported: %v", err)
		}
	}
	if err = s.checkOutboundKernel(ctx, entry, cc.kernel, ex.members()); err != nil {
		return nil, fmt.Errorf("exit_unsupported: %v", err)
	}
	var resolved json.RawMessage
	if spec.Kind == "source" {
		resolved, err = json.Marshal(storedExit{Outbound: ex.Outbound, Names: ex.Names, Skipped: ex.Skipped, At: time.Now().UTC()})
		if err != nil {
			return nil, err
		}
	}
	if !probe || isPreview(ctx) {
		if resolved != nil {
			return &exitProbe{resolved: resolved}, nil
		}
		return nil, nil
	}
	result, err := s.probeExit(ctx, entry, ex, publicOnly)
	if err != nil {
		return result, exitVerificationError{err}
	}
	if spec.Kind == "source" {
		resolved, err = json.Marshal(storedExit{Outbound: ex.Outbound, Names: ex.Names, Skipped: ex.Skipped, At: time.Now().UTC()})
		if err != nil {
			return nil, err
		}
	}
	result.resolved = resolved
	result.Location, result.GateID = "gate", entry.ID
	return result, nil
}

// seal 加密保存的出口凭据；空值不加密。
func (s *Server) seal(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return s.Crypto.Encrypt(plain)
}

// editableSettings 是高级编辑可改的入站字段；身份、证书文件路径与客户端列表由系统管理。
var lockedSettings = map[string]bool{"id": true, "uuid": true, "remark": true, "protocol": true, "core": true, "port": true, "network": true, "security": true, "enabled": true, "clients": true, "tls_cert_file": true, "tls_key_file": true, "certificate_id": true, "tcp_only": true}

// checkSettings 拒绝未知或系统管理的字段，并用构建器实际生成一次，确保保存后的节点能下发。
// 已下载该内核时按 Gate 实际使用的版本档案检查（协议 / 传输 / 安全层是否受支持）。
// kernelUnavailableError：节点要用的内核在中心还拿不到（未下载、正在下载、没有驱动），与参数无关。
type kernelUnavailableError struct{ err error }

func (e kernelUnavailableError) Error() string { return e.err.Error() }
func (e kernelUnavailableError) Unwrap() error { return e.err }

// failSettings 按 checkSettings 的错误回应：内核拿不到返回 409 kernel_unavailable，其余是参数无效。
func failSettings(c *gin.Context, err error) {
	var ku kernelUnavailableError
	if errors.As(err, &ku) {
		failDetail(c, 409, "kernel_unavailable", ku.Error(), nil)
		return
	}
	failDetail(c, 400, "invalid_node_settings", err.Error(), nil)
}

func (s *Server) checkSettings(ctx context.Context, g *ent.Gate, kernel, protocol, network, security string, port int, settings map[string]any) error {
	for k := range settings {
		if lockedSettings[k] {
			return fmt.Errorf("setting %s is managed by the system", k)
		}
	}
	settings = kernelNodeSettings(settings)
	b, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("invalid settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var probe model.Inbound
	if err := dec.Decode(&probe); err != nil {
		return fmt.Errorf("invalid settings: %w", err)
	}
	id, password := newSecret(protocol)
	cfg := contracts.GateConfig{
		Ports:       contracts.PortPlan{XrayStats: 1, SingboxStats: 2},
		Inbounds:    []contracts.Inbound{{ID: 1, Tag: "check", Kernel: kernel, Protocol: protocol, Port: port, Network: network, Security: security, Settings: settings}},
		Credentials: []contracts.Credential{{ID: 1, InboundID: 1, StatsKey: "check", UserKey: "u0", UUID: id, Password: password}},
	}
	// 内核未下载或正在下载时没有驱动，配置必然生成失败；返回真实原因，不当作参数错误。
	_, profiles, err := s.gateKernels(ctx, g, map[string]bool{kernel: true})
	if err != nil {
		return kernelUnavailableError{err}
	}
	cfg.Drivers = profiles
	if security == "tls" {
		cfg.Inbounds[0].CertID = 1
	}
	dir, err := os.MkdirTemp("", "weir-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// 构建器只在证书文件存在时使用托管证书；Gate 上证书先于构建安装，这里放占位文件模拟。
	for _, f := range []string{"1.crt", "1.key"} {
		if err = os.WriteFile(filepath.Join(dir, f), []byte("placeholder"), 0600); err != nil {
			return err
		}
	}
	if _, err = kernelconf.Build(cfg, kernelconf.Options{CertDir: dir, Now: time.Now()}); err != nil {
		return fmt.Errorf("config rejected: %w", err)
	}
	return nil
}

const (
	maxNodeTags   = 10
	maxNodeTagLen = 32
)

// normalizeNodeTags normalizes node tags (NFKC, trimmed, lowercased), enforces
// length/count bounds, and deduplicates while preserving first-seen order.
func normalizeNodeTags(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	out := make([]string, 0, min(len(raw), maxNodeTags))
	seen := make(map[string]bool, min(len(raw), maxNodeTags))
	for _, item := range raw {
		if !utf8.ValidString(item) {
			return nil, errors.New("标签包含无效字符")
		}
		tag := strings.ToLower(strings.TrimSpace(norm.NFKC.String(item)))
		if tag == "" || strings.ContainsAny(tag, "\x00\r\n") {
			return nil, errors.New("标签不能为空")
		}
		if utf8.RuneCountInString(tag) > maxNodeTagLen {
			return nil, errors.New("单个标签不能超过 32 个字符")
		}
		if seen[tag] {
			continue
		}
		seen[tag] = true
		if len(out) >= maxNodeTags {
			return nil, errors.New("最多设置 10 个标签")
		}
		out = append(out, tag)
	}
	return out, nil
}

// createNode 建节点：协议（预设）、VPS、出口。伪装参数由预设与 Gate 实测决定。
func (s *Server) createNodeNow(c *gin.Context) {
	var req struct {
		GateID        int            `json:"gate_id"`
		Role          string         `json:"role"`
		EdgeMode      string         `json:"edge_mode"`
		EdgePoolID    *int           `json:"edge_pool_id"`
		Preset        string         `json:"preset"`
		Name          string         `json:"name"`
		Port          int            `json:"port"`
		CertID        int            `json:"cert_id"`
		RealityTarget string         `json:"reality_target"`
		ExitID        int            `json:"exit_id"`
		Exit          *ExitSpec      `json:"exit"`
		Settings      map[string]any `json:"settings"` // 高级：只能改预设列出的字段
		Tags          []string       `json:"tags"`
		AdminOnly     bool           `json:"admin_only"`
		SkipProbe     bool           `json:"skip_probe"`
		// UserIDs 是建节点时勾选的用户：把这个节点分给他们，保存后返回他们的节点链接。
		UserIDs []int `json:"user_ids"`
	}
	if !bind(c, &req) {
		return
	}
	tags, err := normalizeNodeTags(req.Tags)
	if err != nil {
		failDetail(c, 400, "invalid_node_tags", err.Error(), nil)
		return
	}
	ctx := c.Request.Context()
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = string(node.RoleClient)
	}
	if role != string(node.RoleClient) && role != string(node.RoleRelay) {
		failure(c, 400, "invalid_node_role")
		return
	}
	g, err := s.Store.Ent.Gate.Get(ctx, req.GateID)
	if err != nil || g.Status != gate.StatusActive {
		failure(c, 404, "gate_not_found")
		return
	}
	if g.Role == gate.RoleScout {
		failure(c, 400, "scout_gate_cannot_host_nodes")
		return
	}
	if role == string(node.RoleRelay) {
		if req.EdgeMode != "" && req.EdgeMode != "off" {
			failure(c, 422, "edge_unsupported_transport")
			return
		}
		if req.Port != 0 || strings.TrimSpace(req.Preset) != "" || req.CertID != 0 || strings.TrimSpace(req.RealityTarget) != "" || len(req.Settings) > 0 {
			failDetail(c, 400, "relay_node_no_public_listener", "中转节点不监听公网端口或客户端协议参数", nil)
			return
		}
		if len(req.UserIDs) > 0 || req.AdminOnly {
			failDetail(c, 400, "relay_node_not_authorizable", "中转节点不面向客户端开放，不能分配给用户或设为仅管理员可见", nil)
			return
		}
		if g.PublicHost == "" {
			failDetail(c, 422, "gate_no_public_host", "请先确认并保存这台 VPS 的连接地址（供入口 VPS 连接中转）", gin.H{"hint": s.publicHostHint(g)})
			return
		}
		hasUoT, capErr := s.uotCapability(ctx, g.ID)
		if capErr != nil {
			failInternal(c, 503, "capabilities_unavailable", capErr)
			return
		}
		if !hasUoT {
			failDetail(c, 422, "relay_requires_uot", "这台 VPS 当前能力档案不支持原生 UDP over TCP，无法作为中转节点", nil)
			return
		}
		jobTitle(ctx, "在 "+g.Name+" 上新建中转节点")
		selected, spec, probe, err := s.validateExitSelection(ctx, g, 0, nil, req.ExitID, req.Exit, false, true, "sing-box")
		if err != nil {
			if s.deferExitChange(c, err) {
				return
			}
			failWithPinError(c, 422, err)
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = fmt.Sprintf("%s 中转", g.Name)
		}
		if len(name) > 100 {
			failure(c, 400, "invalid_name")
			return
		}
		tested := gin.H{"done": false, "pending": false, "status": "unknown", "why": "中转节点通过内部加密 UoT 承载流量，无需公网探活"}
		if c.GetBool(dryRunKey) {
			dryRun(c, dryResult{Pin: map[string]any{}, Preview: []string{fmt.Sprintf("在 %s 上新建隐藏中转节点「%s」（无公网入站，仅内部 UoT 承载）", g.Name, name)}})
			return
		}
		if !jobCommit(c) {
			return
		}
		jobStep(ctx, "正在保存并下发给 "+g.Name, 0)
		newExit := selected == nil
		var n *ent.Node
		commitRelay := func(runCtx context.Context) error {
			tx, txErr := s.Store.Ent.Tx(runCtx)
			if txErr != nil {
				return txErr
			}
			defer tx.Rollback()
			if txErr = lockActiveGates(runCtx, tx.Client(), g.ID); txErr != nil {
				return txErr
			}
			if selected != nil && selected.Tag != "direct" {
				freshExit, gErr := tx.Exit.Get(runCtx, selected.ID)
				if gErr != nil {
					return gErr
				}
				if !freshExit.Enabled {
					return errors.New("exit_not_allowed")
				}
				if pErr := checkExitPinPolicy(freshExit, g.ID); pErr != nil {
					return pErr
				}
			}
			curSelected := selected
			if curSelected == nil {
				curSelected, txErr = s.persistExit(runCtx, tx.Client(), g.ID, nil, "", spec, nil)
			}
			if txErr == nil {
				txErr = s.bindApplied(runCtx, tx.Client(), curSelected.ID, g.ID, spec, probe)
			}
			if txErr != nil {
				return txErr
			}
			created, txErr := tx.Node.Create().
				SetGateID(g.ID).
				SetRole(node.RoleRelay).
				SetName(name).
				SetPreset("").
				SetKernel("").
				SetProtocol("").
				SetNetwork("").
				SetSecurity("").
				SetSettings(map[string]any{}).
				SetTags(tags).
				SetExitID(curSelected.ID).
				Save(runCtx)
			if txErr != nil {
				return txErr
			}
			if txErr = tx.Commit(); txErr != nil {
				return txErr
			}
			selected = curSelected
			n = created
			return nil
		}
		if selected != nil && selected.ID > 0 && selected.Tag != "direct" {
			err = s.Store.Lock.Do(ctx, exitPolicyLockKey(selected.ID), commitRelay)
		} else {
			err = commitRelay(ctx)
		}
		if err != nil {
			var pe *exitPinError
			if errors.As(err, &pe) {
				failWithPinError(c, pe.Status, err)
				return
			}
			failInternal(c, 409, "node_conflict", err)
			return
		}
		warnings := []string{}
		if newExit || probe != nil {
			if err = s.refreshExit(ctx, selected, probe); err != nil {
				warnings = append(warnings, "出口观测尚未更新，请在节点详情核对")
			}
		}
		if err = s.afterNodeChange(WithRevisionCause(ctx, "node.create", c.GetInt("user_id")), n); err != nil {
			warnings = append(warnings, "配置尚未下发，请重试应用")
		}
		s.audit(c, "node.create", "node:"+itoa(n.ID), "ok")
		view := s.nodeView(ctx, n)
		view["tested"] = tested
		view["saved"] = true
		view["warnings"] = warnings
		view["shares"] = []gin.H{}
		c.JSON(200, view)
		return
	}
	p, ok, pErr := s.findPresetByID(ctx, req.Preset)
	if pErr != nil {
		failInternal(c, 503, "drivers_unavailable", pErr)
		return
	}
	if !ok {
		failure(c, 400, "unknown_preset")
		return
	}
	if req.AdminOnly && len(req.UserIDs) > 0 {
		failure(c, 400, "admin_only_node_forbidden")
		return
	}
	jobTitle(ctx, "在 "+g.Name+" 上新建 "+p.Name+" 节点")
	autoPort := req.Port == 0
	edgeRequested := req.EdgeMode != "" && req.EdgeMode != "off"
	if edgeRequested {
		if !supportsEdgeTransport(p.Protocol, p.Network, p.Security) {
			failure(c, 422, "edge_unsupported_transport")
			return
		}
		if autoPort {
			req.Port, err = s.allocateEdgePort(ctx, g)
			if errors.Is(err, errEdgeNoFreePort) {
				failDetail(c, 422, "edge_no_free_port", "这台 VPS 没有可用的 Cloudflare HTTPS 端口", nil)
				return
			}
			if err != nil {
				failInternal(c, 503, "port_allocation_failed", err)
				return
			}
		}
	}
	// 连接地址须显式确认保存，网卡探测建议不能直接写进订阅。
	if g.PublicHost == "" {
		failDetail(c, 422, "gate_no_public_host", "请先确认并保存这台 VPS 的节点连接地址（客户端用它连接节点）", gin.H{"hint": s.publicHostHint(g)})
		return
	}
	st, err := presetSettings(p)
	if err != nil {
		failInternal(c, 500, "preset_failed", err)
		return
	}
	for k, v := range req.Settings {
		if k != "cdn_host" && !p.advancedAllowed(k) {
			failDetail(c, 400, "invalid_node_settings", "这个方案不能修改字段 "+k, nil)
			return
		}
		st[k] = v
	}
	if p.ID == "hysteria2" && st["hy2_obfs"] == "" {
		delete(st, "hy2_obfs")
		delete(st, "hy2_obfs_password")
	}
	var certID *int
	if edgeRequested {
		if !autoPort {
			if err := s.checkPort(ctx, g, req.Port, 0); err != nil {
				failNodePort(c, err)
				return
			}
		}
		candidate := &ent.Node{Role: node.RoleClient, Protocol: p.Protocol, Network: p.Network, Security: p.Security, Port: &req.Port, Settings: st, EdgeMode: req.EdgeMode, EdgePoolID: req.EdgePoolID}
		if err := validateNodeEdge(ctx, s.Store.Ent, candidate); err != nil {
			failure(c, 422, err.Error())
			return
		}
		if req.CertID == 0 {
			cert, err := s.cfCertificateForHost(ctx, nodeSetting(st, "cdn_host"))
			if err != nil {
				failInternal(c, 503, "settings_unavailable", err)
				return
			}
			if cert != nil {
				req.CertID = cert.ID
			}
		}
	}
	switch {
	case req.CertID > 0:
		// 高级：手动选择的证书（上传的或已有的）。
		ct, err := s.Store.Ent.Certificate.Get(ctx, req.CertID)
		if err != nil {
			failure(c, 404, "cert_not_found")
			return
		}
		if edgeRequested && ct.Source == "self_signed" {
			failure(c, 422, "edge_self_signed_forbidden")
			return
		}
		if p.Cert == "required" && ct.Source == "self_signed" {
			failDetail(c, 422, "cert_untrusted", "这个协议的通用订阅需要可信证书，不能使用自签证书；请选择面板托管或上传的可信证书", nil)
			return
		}
		certID, st["tls_sni"] = &ct.ID, nodeCertificateSNI(ct, st)
	case p.Cert == "required" || p.Cert == "self_signed_ok":
		// 不选证书时由中心为这台 VPS 准备：自签共用一张；Trojan / WS + TLS 用这台 VPS 公网 IP 的证书。
		jobStep(ctx, "正在准备证书（"+g.Name+"）", 0)
		ct, sni, err := s.certForNode(ctx, g, p.Cert)
		if err != nil {
			var why errCertUnavailable
			if errors.As(err, &why) {
				failDetail(c, 422, "cert_unavailable", err.Error(), nil)
			} else {
				failInternal(c, 500, "cert_failed", err)
			}
			return
		}
		certID, st["tls_sni"] = &ct.ID, sni
	}
	// Reachability is observed after saving; an unopened inbound port must not
	// prevent the administrator from obtaining its configuration.
	if p.Security == "reality" && nodeSetting(st, "reality_dest") == "" {
		target := strings.TrimSpace(req.RealityTarget)
		if target == "" {
			if req.SkipProbe {
				target = realityTargets[0]
			} else {
				jobStep(ctx, "正在从这台 VPS 实测伪装目标", 0)
				result, probeErr := s.probeRealityTargets(ctx, g)
				target = realityBest(result)
				if probeErr != nil || target == "" {
					detail := "没有找到合适的伪装目标，请手动选择后重试"
					if probeErr != nil {
						detail = probeErr.Error()
					}
					failDetail(c, 422, "reality_probe_failed", detail, gin.H{"result": result})
					return
				}
			}
		}
		if !probeHostPattern(target) {
			failure(c, 400, "invalid_reality_target")
			return
		}
		st["reality_dest"], st["reality_server_names"] = target+":443", target
	}
	if autoPort && !edgeRequested {
		if req.Port, err = s.allocateNodePort(ctx, g, p.Security == "reality"); err != nil {
			failure(c, 409, "no_free_port")
			return
		}
	} else if !autoPort && !edgeRequested {
		if err = s.checkPort(ctx, g, req.Port, 0); err != nil {
			failNodePort(c, err)
			return
		}
	}
	edgeConfig := &ent.Node{Role: node.RoleClient, Protocol: p.Protocol, Network: p.Network, Security: p.Security, Port: &req.Port, Settings: st, CertID: certID, EdgeMode: req.EdgeMode, EdgePoolID: req.EdgePoolID}
	if err = validateNodeEdge(ctx, s.Store.Ent, edgeConfig); err != nil {
		failure(c, 422, err.Error())
		return
	}
	if err = s.checkSettings(ctx, g, p.Kernel, p.Protocol, p.Network, p.Security, req.Port, st); err != nil {
		failSettings(c, err)
		return
	}
	selected, spec, probe, err := s.validateExitSelection(ctx, g, 0, nil, req.ExitID, req.Exit, false, true, p.Kernel)
	if err != nil {
		if s.deferExitChange(c, err) {
			return
		}
		failWithPinError(c, 422, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = g.Name
	}
	tested := gin.H{"done": false, "pending": !req.SkipProbe, "status": "unknown", "why": "已保存后等待配置应用与后台实测"}
	if c.GetBool(dryRunKey) {
		r := dryResult{Pin: map[string]any{"port": req.Port}, Preview: []string{fmt.Sprintf("在 %s 上新建 %s 节点「%s」，端口 %d", g.Name, p.Name, name, req.Port)}}
		// 自动选中的 443 不能作为手动端口写回（手动端口要 ≥ 1024）：确认时它仍空闲就再次选中，否则换一个随机端口。
		if autoPort && req.Port < 1024 {
			delete(r.Pin, "port")
			r.Preview[0] += "（确认时 443 已被占用就自动换一个端口）"
		}
		if p.Security == "reality" {
			r.Pin["reality_target"] = nodeSetting(st, "reality_server_names")
			r.Preview = append(r.Preview, "伪装目标 "+nodeSetting(st, "reality_server_names"))
		}
		if tested["done"] == true {
			r.Result = map[string]any{"latency_ms": tested["latency_ms"], "stage": tested["stage"]}
			r.Preview = append(r.Preview, "已在这台 VPS 上用真实内核实测通过")
		}
		if certID != nil {
			r.Preview = append(r.Preview, "使用证书 "+nodeSetting(st, "tls_sni"))
		}
		if req.AdminOnly {
			r.Preview = append(r.Preview, "仅管理员可见：普通用户不可见也不生成订阅凭据")
		}
		dryRun(c, r)
		return
	}
	if !jobCommit(c) {
		return
	}
	jobStep(ctx, "正在保存并下发给 "+g.Name, 0)
	newExit := selected == nil
	var n *ent.Node
	commitNode := func(runCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(runCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		if txErr = lockActiveGates(runCtx, tx.Client(), g.ID); txErr != nil {
			return txErr
		}
		currentGate, txErr := tx.Gate.Get(runCtx, g.ID)
		if txErr == nil {
			txErr = s.checkPortDB(runCtx, tx.Client(), currentGate, req.Port, 0)
		}
		if txErr != nil {
			return txErr
		}
		curSelected := selected
		if curSelected != nil && curSelected.Tag != "direct" {
			freshExit, gErr := tx.Exit.Get(runCtx, curSelected.ID)
			if gErr != nil {
				return gErr
			}
			if !freshExit.Enabled {
				return errors.New("exit_not_allowed")
			}
			if pErr := checkExitPinPolicy(freshExit, g.ID); pErr != nil {
				return pErr
			}
		}
		if curSelected == nil {
			curSelected, txErr = s.persistExit(runCtx, tx.Client(), g.ID, nil, "", spec, nil)
		}
		if txErr == nil {
			txErr = s.bindApplied(runCtx, tx.Client(), curSelected.ID, g.ID, spec, probe)
		}
		if txErr != nil {
			return txErr
		}
		if txErr = validateNodeEdge(runCtx, tx.Client(), edgeConfig); txErr != nil {
			return txErr
		}
		created, txErr := tx.Node.Create().SetGateID(g.ID).SetName(name).SetPreset(p.ID).SetKernel(p.Kernel).SetProtocol(p.Protocol).SetPort(req.Port).SetNetwork(p.Network).SetSecurity(p.Security).SetSettings(st).SetTags(tags).SetAdminOnly(req.AdminOnly).SetNillableCertID(certID).SetExitID(curSelected.ID).SetEdgeMode(edgeConfig.EdgeMode).SetNillableEdgePoolID(edgeConfig.EdgePoolID).Save(runCtx)
		if txErr != nil {
			return txErr
		}
		if txErr = bumpEdgePoolRevisions(runCtx, tx.Client(), edgeMembershipPoolID(created)); txErr != nil {
			return txErr
		}
		if txErr = tx.Commit(); txErr != nil {
			return txErr
		}
		selected = curSelected
		n = created
		return nil
	}
	commitWithExit := func(ctx context.Context) error {
		if selected != nil && selected.ID > 0 && selected.Tag != "direct" {
			return s.Store.Lock.Do(ctx, exitPolicyLockKey(selected.ID), commitNode)
		}
		return commitNode(ctx)
	}
	if edgeConfig.EdgePoolID != nil {
		err = s.Store.Lock.Do(ctx, edgePoolLock, commitWithExit)
	} else {
		err = commitWithExit(ctx)
	}
	if err != nil {
		if strings.HasPrefix(err.Error(), "edge_") {
			failure(c, 422, err.Error())
			return
		}
		if err.Error() == "port_in_use_on_gate" {
			failNodePort(c, err)
			return
		}
		var pe *exitPinError
		if errors.As(err, &pe) {
			failWithPinError(c, pe.Status, err)
			return
		}
		failInternal(c, 409, "node_conflict", err)
		return
	}
	warnings := []string{}
	if newExit || probe != nil {
		if err = s.refreshExit(ctx, selected, probe); err != nil {
			warnings = append(warnings, "出口观测尚未更新，请在节点详情核对")
		}
	}
	// 请求里指定的用户：没有「全部节点」的用户把这个节点加进可用节点（「全部节点」的用户本来就有）。
	if clientAuthorizableNode(n) && !n.AdminOnly {
		uids := dedupe(req.UserIDs)
		slices.Sort(uids)
		for _, uid := range uids {
			if err := s.withUserWriteLock(ctx, uid, func(lockCtx context.Context) error {
				tx, txErr := s.Store.Ent.Tx(lockCtx)
				if txErr != nil {
					return txErr
				}
				defer tx.Rollback()
				u, txErr := tx.User.Get(lockCtx, uid)
				if ent.IsNotFound(txErr) {
					return nil
				}
				if txErr != nil {
					return txErr
				}
				if _, txErr = addUserNodeGrantTx(lockCtx, tx, u, n.ID); txErr != nil {
					return txErr
				}
				return tx.Commit()
			}); err != nil {
				warnings = append(warnings, "部分用户节点授权未能保存，请在节点授权页核对")
			}
		}
	}
	if _, err = s.ensureProbeCredential(ctx, n); err != nil {
		warnings = append(warnings, "内部实测凭据待准备")
	}
	if err = s.afterNodeChange(WithRevisionCause(ctx, "node.create", c.GetInt("user_id")), n); err != nil {
		warnings = append(warnings, "配置尚未下发，请重试应用")
	}
	if !req.SkipProbe {
		if nodeHasEffectiveDirectRoute(n) {
			if err = s.queueNodeProbe(ctx, n, c.GetInt("user_id")); err != nil {
				warnings = append(warnings, "实测排队失败，请在节点详情重试")
			}
		}
		if hasNodeEdgePool(n) {
			s.startCFNodeFirstProbe(context.WithoutCancel(ctx), n.ID, c.GetInt("user_id"))
		}
	}
	traced := ctx
	s.startBG(func(bg context.Context) {
		s.checkAfterApplied(inheritTrace(bg, traced), n.ID, g.ID)
	})
	s.audit(c, "node.create", "node:"+itoa(n.ID), "ok")
	view := s.nodeView(ctx, n)
	view["tested"] = tested
	view["saved"] = true
	view["warnings"] = warnings
	view["shares"] = s.nodeShares(ctx, n, req.UserIDs)
	c.JSON(200, view)
}

// nodeShares 是指定用户在这个节点上的节点链接（每条包含该节点的链接一条）；拿不到时说明原因。
func (s *Server) nodeShares(ctx context.Context, n *ent.Node, uids []int) []gin.H {
	out := []gin.H{}
	for _, uid := range dedupe(uids) {
		u, err := s.Store.Ent.User.Get(ctx, uid)
		if err != nil {
			continue
		}
		item := gin.H{"user_id": u.ID, "email": u.Email, "name": u.Name, "links": []gin.H{}}
		if n.Protocol == "wireguard" && !u.Unlimited {
			item["error"] = "WireGuard 只给不限额度的用户"
			out = append(out, item)
			continue
		}
		links, _ := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID), link.EnabledEQ(true)).All(ctx)
		var got []gin.H
		for _, l := range links {
			entries, err := s.linkEntries(ctx, u, l)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if e.NodeID == n.ID && e.ChainID == 0 {
					got = append(got, gin.H{"link": firstNonEmpty(l.Name, "订阅"), "uri": e.URI, "error": e.Error})
				}
			}
		}
		if len(got) == 0 {
			item["error"] = "这个用户的链接都只选了部分节点，没有包含新节点；可以在用户详情里给链接加上"
		} else {
			item["links"] = got
		}
		out = append(out, item)
	}
	return out
}

func probeHostPattern(host string) bool {
	if len(host) == 0 || len(host) > 253 || strings.ContainsAny(host, "/:@ ") {
		return false
	}
	return strings.Contains(host, ".")
}

// afterNodeChange 同步凭据，并让引用此节点作出口的入口 Gate 重新生成出口配置。
func (s *Server) afterNodeChange(ctx context.Context, n *ent.Node) error {
	if _, err := s.RequestCredSync(ctx); err != nil {
		return err
	}
	gates := []int{n.GateID}
	deps, err := s.Store.Ent.Exit.Query().Where(entexit.ExitNodeIDEQ(n.ID)).All(ctx)
	if err != nil {
		return err
	}
	for _, e := range deps {
		if id := exitGateID(e); id != 0 {
			gates = append(gates, id)
		}
		bound, err := s.referencingGates(ctx, e.ID)
		if err != nil {
			return err
		}
		gates = append(gates, bound...)
	}
	return s.bumpGates(ctx, gates)
}

// An exit-IP observation belongs to the tested path, including downstream nodes.
// A changed downstream configuration invalidates observations of every path that uses it.
func (s *Server) invalidateExitDependents(ctx context.Context, exitID int) error {
	ns, err := s.Store.Ent.Node.Query().Where(node.ExitIDEQ(exitID)).All(ctx)
	if err != nil {
		return err
	}
	for _, n := range ns {
		if err := s.invalidateDependentExitProbes(ctx, n.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) invalidateDependentExitProbes(ctx context.Context, nodeID int) error {
	queue, seen := []int{nodeID}, map[int]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		deps, err := s.Store.Ent.Exit.Query().Where(entexit.ExitNodeIDEQ(id)).All(ctx)
		if err != nil {
			return err
		}
		for _, e := range deps {
			if err := s.Store.KV.Del(ctx, exitProbeKey(exitOwner(e.ID))); err != nil {
				return err
			}
			ns, err := s.Store.Ent.Node.Query().Where(node.ExitIDEQ(e.ID)).All(ctx)
			if err != nil {
				return err
			}
			for _, n := range ns {
				queue = append(queue, n.ID)
			}
		}
	}
	return nil
}

func validateNodeEdgeUpdate(ctx context.Context, db *ent.Client, current, next *ent.Node, enabled *bool) error {
	nextEnabled := current.Enabled
	if enabled != nil {
		nextEnabled = *enabled
	}
	// A node can be taken out of service with its saved configuration even if current validation would reject it.
	if !nextEnabled && nodePort(next) == nodePort(current) && next.EdgeMode == current.EdgeMode &&
		reflect.DeepEqual(next.EdgePoolID, current.EdgePoolID) && reflect.DeepEqual(next.CertID, current.CertID) &&
		(len(next.Settings) == 0 && len(current.Settings) == 0 || reflect.DeepEqual(next.Settings, current.Settings)) {
		return nil
	}
	return validateNodeEdge(ctx, db, next)
}

func (s *Server) updateNodeNow(c *gin.Context) {
	n, ok := s.nodeParam(c)
	if !ok {
		return
	}
	var req struct {
		Role          *string        `json:"role"`
		EdgeMode      *string        `json:"edge_mode"`
		EdgePoolID    *int           `json:"edge_pool_id"`
		Name          *string        `json:"name"`
		Enabled       *bool          `json:"enabled"`
		Port          *int           `json:"port"`
		CertID        *int           `json:"cert_id"`
		Settings      map[string]any `json:"settings"`
		ExitID        *int           `json:"exit_id"`
		Exit          *ExitSpec      `json:"exit"`
		RealityTarget *string        `json:"reality_target"`
		Tags          *[]string      `json:"tags"`
		AdminOnly     *bool          `json:"admin_only"`
		SkipProbe     bool           `json:"skip_probe"`
	}
	if !bind(c, &req) {
		return
	}
	var nextTags []string
	if req.Tags != nil {
		var tagErr error
		nextTags, tagErr = normalizeNodeTags(*req.Tags)
		if tagErr != nil {
			failDetail(c, 400, "invalid_node_tags", tagErr.Error(), nil)
			return
		}
	}
	if req.Role != nil && strings.TrimSpace(*req.Role) != string(n.Role) {
		failDetail(c, 409, "node_role_immutable", "节点创建后不能更改角色，请删除后重建", nil)
		return
	}
	ctx := c.Request.Context()
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		failure(c, 404, "gate_not_found")
		return
	}
	previous := n
	edgeGuard, _ := ctx.Value(edgeDraftKey{}).(*edgeDraftGuard)
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 100 {
			failure(c, 400, "invalid_name")
			return
		}
	}
	if isRelayNode(n) && req.AdminOnly != nil && *req.AdminOnly {
		failDetail(c, 400, "relay_node_not_authorizable", "中转节点不面向客户端开放，无需设置仅管理员可见", nil)
		return
	}
	if isRelayNode(n) && ((req.Port != nil && *req.Port != 0) || (req.CertID != nil && *req.CertID != 0) || (req.RealityTarget != nil && strings.TrimSpace(*req.RealityTarget) != "") || len(req.Settings) > 0) {
		failDetail(c, 400, "relay_node_no_public_listener", "中转节点不监听公网端口或客户端协议参数", nil)
		return
	}
	port := nodePort(n)
	if !isRelayNode(n) && req.Port != nil && *req.Port != port {
		if err = s.checkPort(ctx, g, *req.Port, n.ID); err != nil {
			failNodePort(c, err)
			return
		}
		port = *req.Port
	}
	st := map[string]any{}
	for k, v := range n.Settings {
		st[k] = v
	}
	if !isRelayNode(n) {
		for k, v := range req.Settings {
			if v == nil {
				delete(st, k)
			} else {
				st[k] = v
			}
		}
		if req.RealityTarget != nil {
			target := strings.TrimSpace(*req.RealityTarget)
			if n.Security != "reality" || !probeHostPattern(target) {
				failure(c, 400, "invalid_reality_target")
				return
			}
			if target != nodeSetting(st, "reality_server_names") && !c.GetBool(dryRunKey) {
				res, probeErr := s.gateProbe(ctx, g, contracts.ActionRealityProbe, map[string]any{"targets": []any{target}}, 50*time.Second)
				if probeErr != nil || realityBest(res) != target {
					failDetail(c, 422, "reality_probe_failed", "VPS 未能验证所选伪装目标", nil)
					return
				}
			}
			st["reality_dest"], st["reality_server_names"] = target+":443", target
		}
		if req.CertID != nil {
			if *req.CertID == 0 {
				if n.Security == "tls" {
					failure(c, 400, "cert_required")
					return
				}
			} else {
				ct, err := s.Store.Ent.Certificate.Get(ctx, *req.CertID)
				if err != nil {
					failure(c, 404, "cert_not_found")
					return
				}
				st["tls_sni"] = nodeCertificateSNI(ct, st)
			}
		}
		if err = s.checkSettings(ctx, g, n.Kernel, n.Protocol, n.Network, n.Security, port, st); err != nil {
			failSettings(c, err)
			return
		}
	}
	edgeConfig := *n
	edgeConfig.Port, edgeConfig.Settings = &port, st
	if req.EdgeMode != nil {
		edgeConfig.EdgeMode = *req.EdgeMode
	}
	if req.EdgePoolID != nil {
		edgeConfig.EdgePoolID = req.EdgePoolID
	}
	if req.CertID != nil {
		edgeConfig.CertID = req.CertID
		if *req.CertID == 0 {
			edgeConfig.CertID = nil
		}
	}
	if err = validateNodeEdgeUpdate(ctx, s.Store.Ent, n, &edgeConfig, req.Enabled); err != nil {
		failure(c, 422, err.Error())
		return
	}
	var selected *ent.Exit
	var spec ExitSpec
	var probe *exitProbe
	if req.ExitID != nil || req.Exit != nil {
		id := 0
		if req.ExitID != nil {
			if *req.ExitID <= 0 {
				failure(c, 400, "invalid_exit_id")
				return
			}
			if req.Exit != nil {
				failure(c, 400, "ambiguous_exit")
				return
			}
			id = *req.ExitID
		}
		kernel := n.Kernel
		if isRelayNode(n) {
			kernel = "sing-box"
		}
		selected, spec, probe, err = s.validateExitSelection(ctx, g, n.ID, nil, id, req.Exit, id == n.ExitID, true, kernel)
		if err != nil {
			if s.deferExitChange(c, err) {
				return
			}
			failWithPinError(c, 422, err)
			return
		}
	}
	if req.Enabled != nil && *req.Enabled && req.ExitID == nil && req.Exit == nil {
		e, eerr := s.Store.Ent.Exit.Get(ctx, n.ExitID)
		if eerr != nil {
			failure(c, 409, "exit_not_allowed")
			return
		}
		if policyErr := checkExitPinPolicy(e, g.ID); policyErr != nil {
			failWithPinError(c, 409, policyErr)
			return
		}
		if !e.Enabled {
			failure(c, 409, "exit_not_allowed")
			return
		}
	}
	if dryRun(c, dryResult{Preview: []string{"修改节点「" + n.Name + "」"}}) {
		return
	}
	if !jobCommit(c) {
		return
	}
	exitChanged := selected != nil || req.Exit != nil || req.ExitID != nil
	newExit := exitChanged && selected == nil
	exitID := n.ExitID
	var revokeRecorded bool
	var becameAdminOnly bool
	updateCommit := func(runCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(runCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		if txErr = lockActiveGates(runCtx, tx.Client(), g.ID); txErr == nil && !isRelayNode(n) {
			var current *ent.Gate
			current, txErr = tx.Gate.Get(runCtx, g.ID)
			if txErr == nil {
				txErr = s.checkPortDB(runCtx, tx.Client(), current, port, n.ID)
			}
		}
		if txErr != nil {
			return txErr
		}
		if edgeGuard != nil {
			if txErr = edgeGuard.checkNode(runCtx, tx.Client(), n.ID); txErr != nil {
				return txErr
			}
		}
		currentNode, txErr := tx.Node.Get(runCtx, n.ID)
		if txErr != nil {
			return txErr
		}
		oldPoolID := edgeMembershipPoolID(currentNode)
		if oldPoolID != edgeMembershipPoolID(previous) {
			return errEdgeDraftStale
		}
		curSelected := selected
		if exitChanged && curSelected != nil && curSelected.Tag != "direct" {
			freshExit, gErr := tx.Exit.Get(runCtx, curSelected.ID)
			if gErr != nil {
				return gErr
			}
			if !freshExit.Enabled {
				return errors.New("exit_not_allowed")
			}
			if pErr := checkExitPinPolicy(freshExit, g.ID); pErr != nil {
				return pErr
			}
		}
		if newExit {
			curSelected, txErr = s.persistExit(runCtx, tx.Client(), g.ID, nil, "", spec, nil)
		}
		if txErr == nil && exitChanged {
			exitID = curSelected.ID
			txErr = s.bindApplied(runCtx, tx.Client(), curSelected.ID, g.ID, spec, probe)
		}
		var savedNode *ent.Node
		if txErr == nil {
			if txErr = validateNodeEdgeUpdate(runCtx, tx.Client(), currentNode, &edgeConfig, req.Enabled); txErr != nil {
				return txErr
			}
			m := tx.Node.UpdateOneID(n.ID).SetSettings(st).SetExitID(exitID).SetEdgeMode(edgeConfig.EdgeMode)
			if edgeConfig.EdgePoolID == nil {
				m.ClearEdgePoolID()
			} else {
				m.SetEdgePoolID(*edgeConfig.EdgePoolID)
			}
			if isRelayNode(n) {
				m.ClearPort()
			} else {
				m.SetPort(port)
			}
			if req.Name != nil {
				m.SetName(strings.TrimSpace(*req.Name))
			}
			if req.Enabled != nil {
				m.SetEnabled(*req.Enabled)
			}
			if req.Tags != nil {
				m.SetTags(nextTags)
			}
			if req.AdminOnly != nil {
				m.SetAdminOnly(*req.AdminOnly)
			}
			if req.CertID != nil && *req.CertID > 0 {
				m.SetCertID(*req.CertID)
			} else if req.CertID != nil {
				m.ClearCertID()
			}
			savedNode, txErr = m.Save(runCtx)
		}
		var newPoolID int
		if txErr == nil {
			becameAdminOnly = (!currentNode.AdminOnly || !previous.AdminOnly) && savedNode.AdminOnly
			newPoolID = edgeMembershipPoolID(savedNode)
			if oldPoolID != newPoolID {
				txErr = bumpEdgePoolRevisions(runCtx, tx.Client(), oldPoolID, newPoolID)
			}
		}
		recorded := false
		if txErr == nil && previous.ExitID > 0 && previous.ExitID != exitID {
			ug, gErr := tx.Gate.UpdateOneID(g.ID).AddConfigRevision(1).Save(runCtx)
			if gErr != nil {
				txErr = gErr
			} else if rErr := recordExitRevokePendingTx(runCtx, tx, previous.ExitID, g.ID, ug.ConfigRevision); rErr != nil {
				txErr = rErr
			} else {
				recorded = true
			}
		}
		if txErr == nil {
			txErr = tx.Commit()
		}
		if txErr != nil {
			return txErr
		}
		selected = curSelected
		n = savedNode
		if edgeGuard != nil {
			edgeGuard.savedNode = n
			if oldPoolID != newPoolID && (oldPoolID == edgeGuard.poolID || newPoolID == edgeGuard.poolID) {
				edgeGuard.poolRevision++
			}
		}
		revokeRecorded = recorded
		return nil
	}
	commitWithExit := func(ctx context.Context) error {
		if exitChanged && selected != nil && selected.ID > 0 && selected.Tag != "direct" {
			return s.Store.Lock.Do(ctx, exitPolicyLockKey(selected.ID), updateCommit)
		}
		return updateCommit(ctx)
	}
	if edgeGuard != nil || edgeConfig.EdgePoolID != nil || previous.EdgePoolID != nil {
		err = s.Store.Lock.Do(ctx, edgePoolLock, commitWithExit)
	} else {
		err = commitWithExit(ctx)
	}
	if err != nil {
		if errors.Is(err, errEdgeDraftStale) {
			failure(c, 409, "draft_stale")
			return
		}
		if strings.HasPrefix(err.Error(), "edge_") {
			failure(c, 422, err.Error())
			return
		}
		if err.Error() == "port_in_use_on_gate" {
			failNodePort(c, err)
			return
		}
		var pe *exitPinError
		if errors.As(err, &pe) {
			failWithPinError(c, pe.Status, err)
			return
		}
		failInternal(c, 409, "node_conflict", err)
		return
	}
	if revokeRecorded {
		s.publishOperationRevision(ctx, g.ID)
	}
	if newExit || probe != nil {
		if err = s.refreshExit(ctx, selected, probe); err != nil {
			failInternal(c, 500, "source_exit_failed", err)
			return
		}
	}

	if nodePort(n) != nodePort(previous) || n.ExitID != previous.ExitID || n.Enabled != previous.Enabled || !reflect.DeepEqual(n.Settings, previous.Settings) || !reflect.DeepEqual(n.CertID, previous.CertID) {
		if err = s.invalidateDependentExitProbes(ctx, n.ID); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	if n.Protocol != previous.Protocol && !isRelayNode(n) {
		if err = s.rewriteProbeSecret(ctx, n); err != nil {
			failInternal(c, 500, "probe_credential_failed", err)
			return
		}
	}
	warnings := []string{}
	if n.AdminOnly && (becameAdminOnly || !previous.AdminOnly) {
		// 必须在 edgePoolLock 释放后再逐用户按 uid 升序持 user-write 锁清理，避免与 nodeCatalog 等路径交叉死锁并消除竞态覆盖。
		if pErr := s.purgeNodeFromOrdinaryUsers(ctx, n.ID); pErr != nil {
			warnings = append(warnings, "已切换为仅管理员可见，但清理普通用户残留节点授权失败")
		}
	}
	if err = s.afterNodeChange(WithRevisionCause(ctx, "node.update", c.GetInt("user_id")), n); err != nil {
		warnings = append(warnings, "配置尚未下发，请在节点详情重试应用")
	}
	if n.AdminOnly && (becameAdminOnly || !previous.AdminOnly) {
		if _, pErr := s.pruneGroupMembers(WithRevisionCause(ctx, "node.update", c.GetInt("user_id"))); pErr != nil {
			warnings = append(warnings, "已切换为仅管理员可见，但清理普通用户客户端分组残留成员失败")
		}
	}
	s.audit(c, "node.update", "node:"+itoa(n.ID), "ok")
	if !isRelayNode(n) && (nodePort(n) != nodePort(previous) || n.ExitID != previous.ExitID || n.Enabled != previous.Enabled || n.EdgeMode != previous.EdgeMode || !reflect.DeepEqual(n.EdgePoolID, previous.EdgePoolID) || !reflect.DeepEqual(n.Settings, previous.Settings) || !reflect.DeepEqual(n.CertID, previous.CertID)) {
		if n.Enabled && !req.SkipProbe && nodeHasEffectiveDirectRoute(n) {
			if e := s.queueNodeProbe(ctx, n, c.GetInt("user_id")); e != nil {
				warnings = append(warnings, "实测排队失败，请在节点详情重试")
			}
		} else if !nodeHasEffectiveDirectRoute(n) {
			s.clearNodePendingProbe(ctx, n.ID)
		}
		traced := ctx
		s.startBG(func(bg context.Context) {
			s.checkAfterApplied(inheritTrace(bg, traced), n.ID, g.ID)
		})
	}
	view := s.nodeView(ctx, n)
	view["saved"] = true
	view["warnings"] = warnings
	c.JSON(200, view)
}

// purgeNodeFromOrdinaryUsers 在节点提交且释放 edgePoolLock 后，严格按 user_id 升序持 user-write 锁，
// 从所有普通用户及其链接中移除已切换为 admin_only 的节点。
func (s *Server) purgeNodeFromOrdinaryUsers(ctx context.Context, nodeID int) error {
	nonAdmins, err := s.Store.Ent.User.Query().
		Where(user.RoleNEQ(user.RoleAdmin)).
		Order(ent.Asc(user.FieldID)).
		All(ctx)
	if err != nil {
		return err
	}
	remove := []int{nodeID}
	for _, item := range nonAdmins {
		uid := item.ID
		if lockErr := s.withUserWriteLock(ctx, uid, func(lockCtx context.Context) error {
			tx, txErr := s.Store.Ent.Tx(lockCtx)
			if txErr != nil {
				return txErr
			}
			defer tx.Rollback()

			freshNode, nodeErr := tx.Node.Get(lockCtx, nodeID)
			if ent.IsNotFound(nodeErr) {
				return nil
			}
			if nodeErr != nil {
				return nodeErr
			}
			if !freshNode.AdminOnly {
				return nil
			}

			u, txErr := tx.User.Get(lockCtx, uid)
			if ent.IsNotFound(txErr) {
				return nil
			}
			if txErr != nil {
				return txErr
			}
			if u.Role == user.RoleAdmin {
				return nil
			}
			changed, txErr := removeUserNodeGrantTx(lockCtx, tx, u, nodeID)
			if txErr != nil {
				return txErr
			}
			links, lErr := tx.Link.Query().Where(link.UserIDEQ(u.ID)).All(lockCtx)
			if lErr != nil {
				return lErr
			}
			for _, l := range links {
				if slices.Contains(l.NodeIds, nodeID) {
					if txErr = tx.Link.UpdateOneID(l.ID).SetNodeIds(withoutIDs(l.NodeIds, remove)).Exec(lockCtx); txErr != nil {
						return txErr
					}
					changed = true
				}
			}
			if !changed {
				return nil
			}
			return tx.Commit()
		}); lockErr != nil {
			return lockErr
		}
	}
	return nil
}

func (s *Server) rotateNodeProbe(c *gin.Context) {
	n, ok := s.nodeParam(c)
	if !ok {
		return
	}
	if dryRun(c, dryResult{Preview: []string{"轮换节点「" + n.Name + "」的内部实测凭据，这个节点的内核会重启一次"}}) {
		return
	}
	ctx := WithRevisionCause(c.Request.Context(), "probe.rotate", c.GetInt("user_id"))
	if _, err := s.rotateProbeCredential(ctx, n); err != nil {
		failInternal(c, 500, "probe_credential_failed", err)
		return
	}
	s.audit(c, "node.probe_rotate", "node:"+itoa(n.ID), "ok")
	c.JSON(200, gin.H{"node_id": n.ID, "rotated": true})
}

// deleteNode 删除节点及其凭据、路由；被其他节点或用户链式代理当作出口时拒绝（force 时一并删除用户链）。
func (s *Server) deleteNode(c *gin.Context) {
	n, ok := s.nodeParam(c)
	if !ok {
		return
	}
	var req struct {
		PreviewToken string `json:"preview_token"`
	}
	if c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			failure(c, 400, "invalid_request")
			return
		}
	}
	previewToken := strings.TrimSpace(req.PreviewToken)
	if previewToken == "" {
		previewToken = strings.TrimSpace(c.Query("preview_token"))
	}
	ctx := WithRevisionCause(c.Request.Context(), "node.delete", c.GetInt("user_id"))
	var chains int
	var committed, notFound, stalePreview bool
	var previewQueryErr error
	err := s.Store.Lock.Do(ctx, edgePoolLock, func(ctx context.Context) error {
		if previewToken != "" {
			fp, fpErr := s.nodeDeleteFingerprint(ctx, n.ID)
			if fpErr != nil {
				if ent.IsNotFound(fpErr) {
					notFound = true
					return nil
				}
				previewQueryErr = fpErr
				return nil
			}
			if err := s.verifyDeletePreviewToken(ctx, deletePreviewKindNode, n.ID, previewToken, fp); err != nil {
				stalePreview = true
				return nil
			}
		}
		return retryRevocationTransaction(ctx, func() error {
			var txErr error
			chains, committed, txErr = s.deleteNodeTransaction(ctx, c, n.ID)
			return txErr
		})
	})
	if notFound {
		failure(c, 404, "node_not_found")
		return
	}
	if previewQueryErr != nil {
		failInternal(c, 503, "query_failed", previewQueryErr)
		return
	}
	if stalePreview {
		failDetail(c, 409, "delete_preview_stale", "影响范围已变化或预览已过期，请重新预览", nil)
		return
	}
	if err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	if !committed {
		return
	}
	s.notifyRevocations(ctx, []int{n.GateID})
	s.reconcileDeletion(ctx)
	s.logDeletionCleanup(ctx, "node.probe.cleanup", s.forgetNodeProbes(ctx, n.ID))
	_, err = s.pruneGroupMembers(ctx)
	s.logDeletionCleanup(ctx, "proxy.group.prune", err)
	s.audit(c, "node.delete", "node:"+itoa(n.ID), fmt.Sprintf("ok chains=%d", chains))
	c.Status(204)
}

func (s *Server) deleteNodeTransaction(ctx context.Context, c *gin.Context, nodeID int) (int, bool, error) {
	tx, err := s.Store.Ent.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	n, err := tx.Node.Get(ctx, nodeID)
	if ent.IsNotFound(err) {
		failure(c, 404, "node_not_found")
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if deps, err := tx.Exit.Query().Where(entexit.ExitNodeIDEQ(n.ID)).Count(ctx); err != nil {
		return 0, false, err
	} else if deps > 0 {
		failDetail(c, 409, "node_in_use", "先修改引用此节点的出口", gin.H{"exits": deps})
		return 0, false, nil
	}
	chains, err := tx.Chain.Query().Where(chain.EntryNodeIDEQ(n.ID)).All(ctx)
	if err != nil {
		return 0, false, err
	}
	if c.GetBool(dryRunKey) {
		creds, err := tx.Credential.Query().Where(credential.NodeIDEQ(n.ID), credential.InternalEQ(false), credential.ProbeParentIDIsNil()).Count(ctx)
		if err != nil {
			return 0, false, err
		}
		preview := []string{fmt.Sprintf("删除节点「%s」：%d 份用户凭据随之删除，已导入客户端的这个节点随即失效", n.Name, creds)}
		if len(chains) > 0 {
			preview = append(preview, fmt.Sprintf("一并删除以它为入口或出口的 %d 条用户自建链式代理", len(chains)))
		}
		dryRun(c, dryResult{Preview: preview})
		return 0, false, nil
	}
	nodeRoutes, err := tx.Route.Query().Where(route.NodeIDEQ(n.ID)).All(ctx)
	if err != nil {
		return 0, false, err
	}
	droppedExits := []int{n.ExitID}
	for _, ch := range chains {
		droppedExits = append(droppedExits, ch.ExitID)
	}
	for _, rt := range nodeRoutes {
		droppedExits = append(droppedExits, rt.ExitID)
	}
	if err = removeNodeTx(ctx, tx, n, chains); err == nil {
		err = bumpEdgePoolRevisions(ctx, tx.Client(), edgeMembershipPoolID(n))
	}
	if err == nil {
		err = advanceRevocations(ctx, tx, []int{n.GateID})
	}
	if err == nil {
		var ug *ent.Gate
		if ug, err = tx.Gate.Get(ctx, n.GateID); err == nil {
			for _, eid := range dedupeSortedInts(droppedExits) {
				if err = recordExitRevokePendingTx(ctx, tx, eid, n.GateID, ug.ConfigRevision); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		return 0, false, err
	}
	if err = tx.Commit(); err != nil {
		return 0, false, err
	}
	return len(chains), true, nil
}

// removeNodeTx 在事务里删除节点及随它失效的数据：以它为入口的链式代理、凭据和分流规则。
// 删节点、删代理的级联与删 VPS 都经这里，事务提交后再调用 forgetNodeProbes、pruneGroupMembers。
func removeNodeTx(ctx context.Context, tx *ent.Tx, n *ent.Node, chains []*ent.Chain) error {
	for _, ch := range chains {
		if err := removeChainTx(ctx, tx, ch); err != nil {
			return err
		}
	}
	creds, err := tx.Credential.Query().Where(credential.NodeIDEQ(n.ID)).All(ctx)
	if err != nil {
		return err
	}
	if err := revokeUserCredentials(ctx, tx.Client(), creds, credRevokeNodeDeleted); err != nil {
		return err
	}
	if _, err := tx.Route.Delete().Where(route.NodeIDEQ(n.ID)).Exec(ctx); err != nil {
		return err
	}
	return tx.Node.DeleteOne(n).Exec(ctx)
}

// forgetNodeProbes 取消已删除节点的实测任务并清掉排队、结果与观测冷却状态。
func (s *Server) forgetNodeProbes(ctx context.Context, id int) error {
	s.nodeProbes.Lock()
	defer s.nodeProbes.Unlock()
	if jobID := s.nodeProbes.jobs[id]; jobID != "" {
		_ = s.jobs.Cancel(jobViewer{admin: true}, jobID)
		delete(s.nodeProbes.jobs, id)
	}
	sid := itoa(id)
	exact := []string{
		pendingNodeProbePrefix + sid,
		nodeTestKey(id),
		reachKey(id),
		concurrencySnapshotKey("node", id),
		aiOptimizationNodeCooldownPrefix + sid,
		"observation-streak:node:" + sid,
		"observation-rate:node:" + sid,
	}
	err := s.Store.KV.Del(ctx, exact...)
	prefixes := []string{
		nodeTestKey(id) + ":edge:",
		"edge-probe-cd:" + sid + ":",
		"observation-streak:node:" + sid + ":",
		"observation-rate:node:" + sid + ":",
	}
	for _, prefix := range prefixes {
		err = errors.Join(err, s.Store.KV.DelPrefix(ctx, prefix))
	}
	return err
}

// suitableTargets 取 REALITY 实测结果中合适的站点，按延迟从低到高。
func suitableTargets(res map[string]any) []string {
	list, _ := res["results"].([]any)
	type item struct {
		host string
		ms   float64
	}
	var ok []item
	for _, v := range list {
		m, _ := v.(map[string]any)
		if m["suitable"] == true {
			h, _ := m["host"].(string)
			ms, _ := m["latency_ms"].(float64)
			ok = append(ok, item{h, ms})
		}
	}
	sort.Slice(ok, func(i, j int) bool { return ok[i].ms < ok[j].ms })
	out := make([]string, 0, len(ok))
	for _, it := range ok {
		out = append(out, it.host)
	}
	return out
}

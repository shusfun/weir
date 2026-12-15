package center

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/packages/contracts"
)

type draftJudge struct {
	observation string
	matches     func(*Draft) bool
	current     func(*Server, context.Context, *Draft) (string, error)
	retest      func(*Server, context.Context, *Draft) (string, bool)
}

func draftActionPrefix(prefix string) func(*Draft) bool {
	return func(d *Draft) bool {
		for _, step := range d.Steps {
			if step.Action == prefix || strings.HasSuffix(prefix, ".") && strings.HasPrefix(step.Action, prefix) {
				return true
			}
		}
		return false
	}
}

var gateDraftJudge = draftJudge{observation: "gate.kernel", matches: draftActionPrefix("kernel."), current: (*Server).currentGateOpsText, retest: (*Server).retestHostDraft}

var draftJudges = []draftJudge{
	{observation: "gate.kernel", matches: draftActionPrefix("defense.block"), current: (*Server).currentDefenseOpsText, retest: func(*Server, context.Context, *Draft) (string, bool) { return "", false }},
	{observation: "edge.entry", matches: draftActionPrefix("edge."), current: (*Server).currentEdgeOpsText, retest: (*Server).retestEdgeDraft},
	{observation: "gate.kernel", matches: draftActionPrefix("host.repair"), current: (*Server).currentGateOpsText, retest: (*Server).retestHostDraft},
	gateDraftJudge,
}

func judgeForDraft(d *Draft) draftJudge {
	for _, judge := range draftJudges {
		if judge.matches(d) {
			return judge
		}
	}
	return gateDraftJudge
}

// rejudgeOpsDraft 在第一次系统写入前重新采集当前状态再判断。
// 不需要、低置信度、未知或 Laya 不可用都拦下。不用旧草稿说明代替当前观测。
func (s *Server) rejudgeOpsDraft(ctx context.Context, d *Draft) (string, bool) {
	judge := judgeForDraft(d)
	text, err := judge.current(s, ctx, d)
	if err != nil || strings.TrimSpace(text) == "" {
		return "没有采集到当前状态，已拦下", true
	}
	d.OpsBefore = text
	v, reason, blocked := s.judgeObservationText(ctx, judge.observation, text)
	if blocked {
		return reason, true
	}
	if v != nil {
		d.Confidence = v.Confidence
	}
	return "", false
}

// retestOpsDraft 在执行后重新采集并比较。问题消失算改善；仍需要处理或结果未知不算通过。
func (s *Server) retestOpsDraft(ctx context.Context, d *Draft) (string, bool) {
	judge := judgeForDraft(d)
	return judge.retest(s, ctx, d)
}

func (s *Server) retestHostDraft(ctx context.Context, d *Draft) (string, bool) {
	text, err := s.currentGateOpsText(ctx, d)
	if err != nil || strings.TrimSpace(text) == "" {
		return "执行后没有采集到当前状态，不能确认改善", true
	}
	if fresh, err := s.freshDNSStatus(ctx, d); err == nil && fresh != "" {
		text = text + "\nfresh_dns=" + fresh
	}
	_, reason, blocked := s.judgeOpsText(ctx, text)
	if blocked {
		if strings.Contains(reason, "不需要") || strings.Contains(reason, "正常") {
			return "", false
		}
		return reason, true
	}
	return "执行后仍然需要处理，没有改善", true
}

func (s *Server) judgeOpsText(ctx context.Context, text string) (*Verdict, string, bool) {
	return s.judgeObservationText(ctx, "gate.kernel", text)
}

func (s *Server) judgeObservationText(ctx context.Context, observation, text string) (*Verdict, string, bool) {
	l, configured := s.layaConfig(ctx)
	if !configured {
		return nil, "Laya 不可用，已拦下，没有强制执行", true
	}
	profile, err := s.aiProfile(ctx)
	if err != nil {
		return nil, "无法读取判断配置，已拦下", true
	}
	cfg, ok := profile.Effective.Observations[observation]
	if !ok || !cfg.Enabled {
		return nil, "没有运维判断配置，已拦下", true
	}
	compatibility := defaultLayaCompatibility()
	if profile.Effective.LayaCompatibility != nil {
		compatibility = *profile.Effective.LayaCompatibility
	}
	v, err := s.classifyConfigured(ctx, l, redactText(text), cfg, profile.Revision, compatibility)
	if err != nil || v == nil || v.Category == "unknown" || v.Outcome == "unknown" || v.Confidence < v.Threshold {
		code := "unknown"
		if v != nil && v.Code != "" {
			code = v.Code
		}
		return v, fmt.Sprintf("复判未达到处理条件（%s），已拦下", code), true
	}
	if v.Outcome != "needed" {
		return v, fmt.Sprintf("当前状态不需要处理（%s），已拦下", v.Outcome), true
	}
	return v, "", false
}

func (s *Server) freshDNSStatus(ctx context.Context, d *Draft) (string, error) {
	for _, st := range d.Steps {
		if st.Action != "host.repair" || st.Args["key"] != "dns.resolvers" {
			continue
		}
		gid := intArg(st.Args, "gate_id")
		if gid == 0 {
			gid = d.GateID
		}
		return s.applyHostRepair(ctx, gid, "dns.recheck", "read")
	}
	return "", nil
}

func (s *Server) currentDefenseOpsText(ctx context.Context, d *Draft) (string, error) {
	for _, st := range d.Steps {
		if st.Action != "defense.block" {
			continue
		}
		event, err := s.loadEvent(ctx, intArg(st.Args, "event_id"))
		if err != nil || event == nil {
			return "", fmt.Errorf("没有采集到当前安全事件")
		}
		body, _ := json.Marshal(map[string]any{"event_id": event.ID, "kind": event.Kind, "status": event.Status, "failed_logins_10m": event.Failures, "trace_id": d.TraceID})
		return string(body), nil
	}
	return "", fmt.Errorf("草稿没有关联可复测的安全事件")
}

func (s *Server) currentGateOpsText(ctx context.Context, d *Draft) (string, error) {
	gid := d.GateID
	if gid == 0 {
		for _, st := range d.Steps {
			if n := intArg(st.Args, "gate_id"); n > 0 {
				gid = n
				break
			}
		}
	}
	if gid == 0 {
		return "", fmt.Errorf("草稿没有关联可复测的资源")
	}
	g, err := s.Store.Ent.Gate.Get(ctx, gid)
	if err != nil {
		return "", err
	}
	health := map[string]any{}
	if g.Host != nil {
		if raw, ok := g.Host["health"]; ok {
			health, _ = raw.(map[string]any)
		}
	}
	body, _ := json.Marshal(toModel(map[string]any{
		"gate": g.Name, "online": g.LastSeenAt != nil, "last_error": g.LastError,
		"health": health, "kernel_events": s.kernelEvents(ctx, gid), "trace_id": d.TraceID,
	}))
	if len(strings.TrimSpace(string(body))) == 0 || string(body) == "null" {
		return "", fmt.Errorf("当前状态为空")
	}
	return string(body), nil
}

type edgePathEvidence struct {
	EntryID  string     `json:"edge_entry_id,omitempty"`
	Enabled  bool       `json:"enabled"`
	Standby  bool       `json:"standby,omitempty"`
	Status   string     `json:"status"`
	TCP      string     `json:"tcp"`
	UDP      string     `json:"udp"`
	Latency  *int64     `json:"latency_ms"`
	ProbeBps *float64   `json:"probe_bps,omitempty"`
	P90      *float64   `json:"p90_bps"`
	At       *time.Time `json:"tested_at"`
}

type edgeNodeEvidence struct {
	NodeID            int                `json:"node_id"`
	GateID            int                `json:"gate_id"`
	PoolID            *int               `json:"edge_pool_id"`
	CFDNSHostname     string             `json:"cf_dns_hostname,omitempty"`
	PeerMedianLatency *int64             `json:"peer_median_latency_ms,omitempty"`
	Direct            edgePathEvidence   `json:"direct"`
	Entries           []edgePathEvidence `json:"entries"`
}

func maskHostname(host string) string {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return ""
	}
	norm := normalizeEdgeAddr(trimmed)
	if norm == "" {
		return "<redacted:" + digest(trimmed)[:8] + ">"
	}
	prefix := "***"
	if first, _, ok := strings.Cut(norm, "."); ok && len(first) >= 4 {
		prefix = first[:1] + "***"
	}
	return prefix + ".<redacted:" + digest(norm)[:8] + ">"
}

func probeDownloadBps(result *nodeTestResult) *float64 {
	if result == nil || result.TCP.Status != "passed" || result.TCP.Bytes <= 0 || result.TCP.LatencyMS <= 0 {
		return nil
	}
	bps := float64(result.TCP.Bytes) * 1000.0 / float64(result.TCP.LatencyMS)
	return &bps
}

func edgeEvidence(id string, enabled bool, result *nodeTestResult, rate *float64) edgePathEvidence {
	v := edgePathEvidence{EntryID: id, Enabled: enabled, Standby: id != "" && !enabled, Status: "unknown", TCP: "unknown", UDP: "unknown", P90: rate}
	if result == nil || result.At.IsZero() || time.Since(result.At) > rateWindow {
		return v
	}
	v.At = &result.At
	// A colocated direct check cannot establish external reachability.
	if result.External != "passed" && result.External != "failed" {
		return v
	}
	v.Status, v.TCP, v.UDP = result.External, firstNonEmpty(result.TCP.Status, "unknown"), firstNonEmpty(result.UDP.Status, "unknown")
	if result.TCP.Status == "passed" && result.TCP.LatencyMS > 0 {
		v.Latency = &result.TCP.LatencyMS
	}
	v.ProbeBps = probeDownloadBps(result)
	return v
}

func (s *Server) edgePeerMedianLatency(ctx context.Context, n *ent.Node, pool *ent.EdgePool, excludeIDs ...string) *int64 {
	if n == nil || pool == nil || !n.Enabled {
		return nil
	}
	excluded := map[string]bool{}
	for _, id := range excludeIDs {
		if id != "" {
			excluded[id] = true
		}
	}
	var latencies []int64
	for _, entry := range pool.Entries {
		if !entry.Enabled || excluded[entry.ID] {
			continue
		}
		res := s.loadEdgeNodeTest(ctx, n, entry)
		if res == nil || res.At.IsZero() || time.Since(res.At) > rateWindow {
			continue
		}
		if res.External == "passed" && res.TCP.Status == "passed" && res.TCP.LatencyMS > 0 {
			latencies = append(latencies, res.TCP.LatencyMS)
		}
	}
	if len(latencies) == 0 {
		return nil
	}
	slices.Sort(latencies)
	var median int64
	mid := len(latencies) / 2
	if len(latencies)%2 == 1 {
		median = latencies[mid]
	} else {
		median = (latencies[mid-1] + latencies[mid]) / 2
	}
	return &median
}

func (s *Server) modelEdgePools(ctx context.Context) (any, error) {
	pools, err := s.Store.Ent.EdgePool.Query().Order(edgepool.ByPosition(), edgepool.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(pools))
	for _, pool := range pools {
		view, err := s.edgePoolView(ctx, pool)
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"id": pool.ID, "name": safeAlertName(pool.Name, "入口池 #"+itoa(pool.ID)), "entry_count": len(pool.Entries), "enabled_entry_count": enabledEdgeCount(pool.Entries), "node_count": view["node_count"]})
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) edgeEntryStats(ctx context.Context, nodeID int, entryID string) (edgeNodeEvidence, error) {
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	pool, err := s.nodeEdgePool(ctx, n)
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	if _, ok := edgeEntry(pool, entryID); entryID != "" && !ok {
		return edgeNodeEvidence{}, fmt.Errorf("优选入口不在所选节点的入口池中")
	}
	direct, err := s.nodeRates(ctx, []int{nodeID})
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	var directP90 *float64
	if r := direct[nodeID]; r.known() {
		directP90 = &r.P90
	}
	var directProbe *nodeTestResult
	if n.Enabled && n.EdgeMode != "edge" {
		directProbe = s.loadNodeTest(ctx, n)
	}
	v := edgeNodeEvidence{
		NodeID:            n.ID,
		GateID:            n.GateID,
		PoolID:            n.EdgePoolID,
		CFDNSHostname:     maskHostname(s.gateCFDNSHostname(ctx, n.GateID)),
		PeerMedianLatency: s.edgePeerMedianLatency(ctx, n, pool, entryID),
		Direct:            edgeEvidence("", n.EdgeMode != "edge" && n.Enabled, directProbe, directP90),
		Entries:           []edgePathEvidence{},
	}
	if pool != nil {
		rates, err := s.edgeRates(ctx, n.ID)
		if err != nil {
			return edgeNodeEvidence{}, err
		}
		for _, entry := range pool.Entries {
			if entryID != "" && entry.ID != entryID {
				continue
			}
			var p90 *float64
			if rate, ok := rates[entry.ID]; ok {
				p90 = &rate
			}
			var probeRes *nodeTestResult
			if n.Enabled {
				probeRes = s.loadEdgeNodeTest(ctx, n, entry)
			}
			v.Entries = append(v.Entries, edgeEvidence(entry.ID, entry.Enabled && n.Enabled, probeRes, p90))
		}
	}
	return v, nil
}

func (s *Server) currentEdgeOpsText(ctx context.Context, d *Draft) (string, error) {
	type stepEvidence struct {
		Action  string             `json:"action"`
		PoolID  int                `json:"edge_pool_id"`
		EntryID string             `json:"edge_entry_id,omitempty"`
		Nodes   []edgeNodeEvidence `json:"nodes"`
	}
	var data []stepEvidence
	for _, st := range d.Steps {
		_, poolID, entryID := edgeStepTarget(&st)
		if st.EdgeBefore == nil {
			return "", errEdgeDraftStale
		}
		evidence := stepEvidence{Action: st.Action, PoolID: poolID, EntryID: entryID}
		for _, nid := range st.EdgeBefore.NodeIDs {
			item, err := s.edgeEntryStats(ctx, nid, entryID)
			if err != nil {
				return "", err
			}
			evidence.Nodes = append(evidence.Nodes, item)
		}
		data = append(data, evidence)
	}
	b, err := json.Marshal(data)
	return string(b), err
}

func edgeImproved(before, after edgePathEvidence, peerMedianLatency *int64) bool {
	if after.Status != "passed" || (after.Latency == nil && (after.ProbeBps == nil || *after.ProbeBps <= 0)) {
		return false
	}
	if before.Status == "failed" {
		return true
	}
	if before.ProbeBps != nil && *before.ProbeBps > 0 && after.ProbeBps != nil && *after.ProbeBps > 0 {
		return *after.ProbeBps > *before.ProbeBps
	}
	if after.Latency == nil || *after.Latency <= 0 {
		return false
	}
	if before.Status == "passed" && before.Latency != nil && *before.Latency > 0 {
		return *after.Latency < *before.Latency
	}
	return peerMedianLatency != nil && *peerMedianLatency > 0 && *after.Latency <= *peerMedianLatency
}

func edgeRetestEntries(st *DraftStep, pool *ent.EdgePool) []contracts.EdgePoolEntry {
	_, _, selected := edgeStepTarget(st)
	addr, _ := st.Args["addr"].(string)
	addr = normalizeEdgeAddr(addr)
	var entries []contracts.EdgePoolEntry
	for _, entry := range pool.Entries {
		if entry.Enabled && (st.Action != "edge.replace_entry" || entry.ID != selected && entry.Addr == addr) {
			entries = append(entries, entry)
		}
	}
	return entries
}

func (s *Server) retestEdgeDraft(ctx context.Context, d *Draft) (string, bool) {
	var evidence []struct {
		Nodes []edgeNodeEvidence `json:"nodes"`
	}
	if json.Unmarshal([]byte(d.OpsBefore), &evidence) != nil || len(evidence) != len(d.Steps) {
		return "执行前的入口证据缺失", true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	job := jobOf(ctx)
	if job == nil {
		return "实测任务不可用", true
	}
	for i := range d.Steps {
		st := &d.Steps[i]
		selectedID, poolID, _ := edgeStepTarget(st)
		guard := st.edgeAfter
		if guard == nil {
			return "未找到已应用的优选调整", true
		}
		pool, err := s.Store.Ent.EdgePool.Get(ctx, poolID)
		if err != nil || !edgeRevisionMatches(pool, guard) {
			return "优选入口池在复测前已变化", true
		}
		entries := edgeRetestEntries(st, pool)
		if len(entries) == 0 {
			return "没有启用的入口可供复测", true
		}
		for _, previous := range evidence[i].Nodes {
			n, err := s.Store.Ent.Node.Get(ctx, previous.NodeID)
			if err != nil || n.EdgePoolID == nil || *n.EdgePoolID != poolID {
				return "关联节点或入口池已变化", true
			}
			if !n.Enabled {
				if n.ID == selectedID {
					return "目标节点已停用，无法完成复测", true
				}
				continue
			}
			if guard.savedNode != nil && edgeNodeVersion(n) != edgeNodeVersion(guard.savedNode) {
				return "目标节点在复测前已变化", true
			}
			base := previous.Direct
			if st.Action != "edge.enable" {
				if len(previous.Entries) != 1 {
					return "原入口实测未知", true
				}
				base = previous.Entries[0]
			}
			changed := false
			for _, entry := range entries {
				if ip := net.ParseIP(entry.Addr); ip != nil && !publicAddr(ip) {
					return "入口不使用公网地址", true
				}
				probeCtx := context.WithValue(ctx, nodeProbeEdgeKey{}, entry.ID)
				r, err := s.runDeployedNodeTest(probeCtx, n.ID, 0, *job)
				if err != nil || r.Binding == "" {
					return "节点 #" + itoa(n.ID) + " 的入口实测未知", true
				}
				r.At = time.Now().UTC()
				if err := s.saveEdgeNodeTest(ctx, n, entry, r); err != nil {
					return "复测期间配置已变化或结果保存失败", true
				}
				after := edgeEvidence(entry.ID, true, &r, nil)
				if after.Status != "passed" {
					return "节点 #" + itoa(n.ID) + " 仍有入口实测未通过", true
				}
				peerMedian := previous.PeerMedianLatency
				if peerMedian == nil {
					peerMedian = s.edgePeerMedianLatency(ctx, n, pool, base.EntryID, entry.ID)
				}
				changed = changed || edgeImproved(base, after, peerMedian)
			}
			if !changed {
				return "节点 #" + itoa(n.ID) + " 未证实延迟或连通性改善", true
			}
		}
		current, err := s.Store.Ent.EdgePool.Get(ctx, poolID)
		if err != nil || !edgeRevisionMatches(current, guard) {
			return "优选入口池在复测期间已变化", true
		}
		if guard.checkMembership {
			ids, err := edgeNodeIDs(ctx, s.Store.Ent, poolID)
			if err != nil || !slices.Equal(ids, guard.nodeIDs) {
				return "入口池关联节点在复测期间已变化", true
			}
		}
	}
	return "", false
}

func edgeRevisionMatches(pool *ent.EdgePool, guard *edgeDraftGuard) bool {
	if guard.savedPool != nil {
		return pool.Revision == guard.savedPool.Revision
	}
	return pool.Revision == guard.poolRevision
}

package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	draftStepMeasured   = "measured"
	draftStepUnmeasured = "unmeasured"
)

type retestOutcome string

const (
	retestOutcomeMeasured   retestOutcome = draftStepMeasured
	retestOutcomeUnmeasured retestOutcome = draftStepUnmeasured
	retestOutcomeFailed     retestOutcome = "failed"
)

type draftJudge struct {
	observation string
	matches     func(*Draft) bool
	current     func(*Server, context.Context, *Draft) (string, error)
	retest      func(*Server, context.Context, *Draft) (string, bool)
}

type draftJudgeGroup struct {
	Key         string
	Observation string
	StepIndices []int
	judge       draftJudge
}

type opsBeforeEnvelope struct {
	Groups map[string]string `json:"groups"`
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

var (
	defenseDraftJudge = draftJudge{observation: "gate.kernel", matches: func(d *Draft) bool {
		return draftActionPrefix("defense.block")(d) || draftActionPrefix("defense.tighten")(d)
	}, current: (*Server).currentDefenseOpsText, retest: func(*Server, context.Context, *Draft) (string, bool) { return "", false }}
	edgeDraftJudge    = draftJudge{observation: "edge.bucket", matches: draftActionPrefix("edge."), current: (*Server).currentEdgeOpsText, retest: (*Server).retestEdgeDraft}
	hostDraftJudge    = draftJudge{observation: "gate.kernel", matches: draftActionPrefix("host.repair"), current: (*Server).currentGateOpsText, retest: (*Server).retestHostDraft}
	gateDraftJudge    = draftJudge{observation: "gate.kernel", matches: draftActionPrefix("kernel."), current: (*Server).currentGateOpsText, retest: (*Server).retestHostDraft}
	aiRouteDraftJudge = draftJudge{
		observation: "gate.kernel",
		matches: func(d *Draft) bool {
			return draftActionPrefix("proxy.")(d) || draftActionPrefix("node.")(d) || draftActionPrefix("exit.")(d)
		},
		current: (*Server).currentAIRouteOpsText,
		retest:  (*Server).retestAIRouteDraft,
	}
)

var draftJudges = []draftJudge{
	defenseDraftJudge,
	edgeDraftJudge,
	hostDraftJudge,
	gateDraftJudge,
	aiRouteDraftJudge,
}

func isAIRouteAction(action string) bool {
	return strings.HasPrefix(action, "proxy.") || strings.HasPrefix(action, "node.") || strings.HasPrefix(action, "exit.")
}

func judgeKeyForAction(action string) string {
	switch {
	case action == "defense.block" || action == "defense.tighten":
		return "defense"
	case strings.HasPrefix(action, "edge."):
		return "edge"
	case action == "host.repair" || strings.HasPrefix(action, "kernel."):
		return "host"
	default:
		return ""
	}
}

func judgeKeyForDraftAction(action string, isAIRoute bool) string {
	if isAIRoute && isAIRouteAction(action) {
		return "ai_route"
	}
	return judgeKeyForAction(action)
}

func judgeByKey(key string) draftJudge {
	switch key {
	case "defense":
		return defenseDraftJudge
	case "edge":
		return edgeDraftJudge
	case "ai_route":
		return aiRouteDraftJudge
	default:
		return hostDraftJudge
	}
}

func (s *Server) opsRecordForDraft(ctx context.Context, d *Draft) (*opsRecord, error) {
	if s == nil || d == nil || d.OpsRecord == "" {
		return nil, nil
	}
	st, ready := s.storeSnapshot()
	if !ready || st == nil {
		return nil, nil
	}
	raw, ok, err := st.KV.Get(ctx, opsRecordPrefix+d.OpsRecord)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	var r opsRecord
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Server) draftJudgeGroupsWithContext(ctx context.Context, d *Draft) ([]draftJudgeGroup, error) {
	rec, err := s.opsRecordForDraft(ctx, d)
	if err != nil {
		return nil, err
	}
	isAIRoute := rec != nil && strings.HasPrefix(rec.Origin, aiRouteOriginPrefix)
	return draftJudgeGroupsFor(s, d, isAIRoute), nil
}

// draftJudgeGroups 按策略分组（defense / edge / host / ai_route）聚合异构草稿中的受监管步骤，
// 使每组可分别调用对应的观察点复判与执行后复测。
func draftJudgeGroups(d *Draft) []draftJudgeGroup {
	return draftJudgeGroupsFor(nil, d, false)
}

func draftJudgeGroupsFor(s *Server, d *Draft, isAIRoute bool) []draftJudgeGroup {
	if d == nil {
		return nil
	}
	order := make([]int, 0, len(d.Steps))
	if policy, err := draftPolicy(d.Origin); err == nil {
		if topo, oErr := s.resolveDraftTopoOrder(policy.CapScope, d.Steps); oErr == nil {
			order = topo
		}
	}
	if len(order) != len(d.Steps) {
		order = make([]int, len(d.Steps))
		for i := range d.Steps {
			order[i] = i
		}
	}
	groups := []draftJudgeGroup{}
	byKey := map[string]int{}
	for _, idx := range order {
		key := judgeKeyForDraftAction(d.Steps[idx].Action, isAIRoute)
		if key == "" {
			continue
		}
		if pos, ok := byKey[key]; ok {
			groups[pos].StepIndices = append(groups[pos].StepIndices, idx)
			continue
		}
		j := judgeByKey(key)
		byKey[key] = len(groups)
		groups = append(groups, draftJudgeGroup{
			Key:         key,
			Observation: j.observation,
			StepIndices: []int{idx},
			judge:       j,
		})
	}
	return groups
}

func subDraftForGroup(d *Draft, g draftJudgeGroup) *Draft {
	sub := &Draft{
		ID:        d.ID,
		Kind:      d.Kind,
		Origin:    d.Origin,
		OpsStatus: d.OpsStatus,
		OpsRecord: d.OpsRecord,
		GateID:    d.GateID,
		TraceID:   d.TraceID,
		Steps:     make([]DraftStep, 0, len(g.StepIndices)),
	}
	for _, idx := range g.StepIndices {
		sub.Steps = append(sub.Steps, d.Steps[idx])
	}
	return sub
}

func judgeForDraft(d *Draft) draftJudge {
	if groups := draftJudgeGroups(d); len(groups) > 0 {
		return groups[0].judge
	}
	return gateDraftJudge
}

// rejudgeOpsDraft 按策略分组在第一次系统写入前重新采集当前状态再判断。
// 任一组不需要、低置信度、未知或 Laya 不可用即整份草稿拦下；不用旧草稿说明代替当前观测。
// laya_remediation 草稿永不自动执行且强制管理员确认：Laya 未启用时不卡死，仅采集基线并记录提示，执行后仍照常复测与回滚。
func (s *Server) rejudgeOpsDraft(ctx context.Context, d *Draft) (note string, blocked bool) {
	draftID, origin := "", ""
	if d != nil {
		draftID, origin = d.ID, string(d.Origin)
	}
	finish := operationStage(ctx, "draft.rejudge", "draft", draftID, "origin", origin)
	defer func() {
		if blocked {
			finish(errors.New(note))
			return
		}
		finish(nil)
	}()
	groups, err := s.draftJudgeGroupsWithContext(ctx, d)
	if err != nil {
		return "无法读取运维触发记录，已拦下", true
	}
	if len(groups) == 0 {
		if d.Origin == DraftOriginOpsAnalysis {
			return "", false
		}
		return "草稿没有匹配可复判的运维策略分组，已拦下", true
	}
	_, layaConfigured := s.layaConfig(ctx)
	skipLaya := d.Origin == DraftOriginLayaRemediation && !layaConfigured
	beforeGroups := make(map[string]string, len(groups))
	minConfidence := -1.0
	for _, g := range groups {
		sub := subDraftForGroup(d, g)
		text, err := g.judge.current(s, ctx, sub)
		if err != nil || strings.TrimSpace(text) == "" {
			return "没有采集到当前状态（" + g.Key + "），已拦下", true
		}
		if g.Key == "ai_route" {
			if resolved, reason := aiRouteBeforeResolved(text); resolved {
				return reason, true
			}
		}
		beforeGroups[g.Key] = text
		if skipLaya {
			continue
		}
		v, reason, blocked := s.judgeObservationText(ctx, g.Observation, text)
		if blocked {
			return reason, true
		}
		if v != nil && (minConfidence < 0 || v.Confidence < minConfidence) {
			minConfidence = v.Confidence
		}
	}
	encoded, err := json.Marshal(opsBeforeEnvelope{Groups: beforeGroups})
	if err != nil { // json-err-tolerated: returns explicit blocked=true reason to stop execution
		slog.WarnContext(ctx, "encode ops before envelope failed", "draft", d.ID, "err", sanitizeReasonError(err))
		return "无法记录执行前基线，已拦下", true
	}
	d.OpsBefore = string(encoded)
	if minConfidence >= 0 {
		d.Confidence = minConfidence
	}
	if skipLaya {
		note := "Laya 未启用，由管理员确认并执行后复测"
		slog.InfoContext(ctx, "draft rejudge skipped", "trace", taskTrace(ctx), "draft", d.ID, "origin", string(d.Origin), "reason", note)
		return note, false
	}
	return "", false
}

// retestOpsDraft 按策略分组在执行后重新采集并比较。任一组未改善或结果未知立即拦下并触发整体回退。
func (s *Server) retestOpsDraft(ctx context.Context, d *Draft) (reason string, blocked bool) {
	draftID, origin := "", ""
	if d != nil {
		draftID, origin = d.ID, string(d.Origin)
	}
	finish := operationStage(ctx, "draft.retest", "draft", draftID, "origin", origin)
	defer func() {
		if blocked {
			finish(errors.New(reason))
			return
		}
		finish(nil)
	}()
	groups, err := s.draftJudgeGroupsWithContext(ctx, d)
	if err != nil {
		return "无法读取运维触发记录，不能确认改善", true
	}
	if len(groups) == 0 {
		return "", false
	}
	var env opsBeforeEnvelope
	hasEnvelope := false
	if d.OpsBefore != "" {
		if err := json.Unmarshal([]byte(d.OpsBefore), &env); err != nil { // json-err-tolerated: fall back to single-group raw OpsBefore when envelope cannot decode
			slog.WarnContext(ctx, "decode ops before envelope failed", "draft", d.ID, "err", sanitizeReasonError(err))
		} else {
			hasEnvelope = len(env.Groups) > 0
		}
	}
	for _, g := range groups {
		sub := subDraftForGroup(d, g)
		if hasEnvelope {
			sub.OpsBefore = env.Groups[g.Key]
		} else if len(groups) == 1 {
			sub.OpsBefore = d.OpsBefore
		}
		if reason, blocked := g.judge.retest(s, ctx, sub); blocked {
			return reason, true
		}
		for i, idx := range g.StepIndices {
			d.Steps[idx].Verified = sub.Steps[i].Verified
		}
	}
	return "", false
}

func isVerdictNotNeeded(v *Verdict) bool {
	return v != nil && v.Category != "unknown" && v.Outcome != "unknown" && v.Confidence >= v.Threshold && v.Outcome != "needed"
}

func (s *Server) evalHostDraftRetest(ctx context.Context, d *Draft) (retestOutcome, string) {
	text, err := s.currentGateOpsText(ctx, d)
	if err != nil || strings.TrimSpace(text) == "" {
		return retestOutcomeFailed, "执行后没有采集到当前状态，不能确认改善"
	}
	if fresh, err := s.freshDNSStatus(ctx, d); err == nil && fresh != "" {
		text = text + "\nfresh_dns=" + fresh
	}
	v, reason, blocked := s.judgeOpsText(ctx, text)
	if !blocked {
		return retestOutcomeFailed, "执行后仍然需要处理，没有改善"
	}
	if isVerdictNotNeeded(v) {
		for i := range d.Steps {
			d.Steps[i].Verified = draftStepMeasured
		}
		return retestOutcomeMeasured, ""
	}
	return retestOutcomeFailed, reason
}

func (s *Server) retestHostDraft(ctx context.Context, d *Draft) (string, bool) {
	outcome, reason := s.evalHostDraftRetest(ctx, d)
	if outcome == retestOutcomeFailed {
		return reason, true
	}
	return "", false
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
		if st.Action != "defense.block" && st.Action != "defense.tighten" {
			continue
		}
		event, err := s.loadEvent(ctx, intArg(st.Args, "event_id"))
		if err != nil || event == nil {
			return "", fmt.Errorf("没有采集到当前安全事件")
		}
		body, err := json.Marshal(map[string]any{"event_id": event.ID, "kind": event.Kind, "status": event.Status, "failed_logins_10m": event.Failures, "trace_id": d.TraceID})
		if err != nil {
			return "", err
		}
		return string(body), nil
	}
	return "", fmt.Errorf("草稿没有关联可复测的安全事件")
}

func (s *Server) currentGateOpsText(ctx context.Context, d *Draft) (string, error) {
	gid := 0
	for _, st := range d.Steps {
		if n := intArg(st.Args, "gate_id"); n > 0 {
			gid = n
			break
		}
	}
	if gid == 0 {
		gid = d.GateID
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
	body, err := json.Marshal(toModel(map[string]any{
		"gate": g.Name, "online": g.LastSeenAt != nil, "last_error": g.LastError,
		"health": health, "kernel_events": s.kernelEvents(ctx, gid), "trace_id": d.TraceID,
	}))
	if err != nil {
		return "", err
	}
	if len(strings.TrimSpace(string(body))) == 0 || string(body) == "null" {
		return "", fmt.Errorf("当前状态为空")
	}
	return string(body), nil
}

type edgePathEvidence struct {
	EntryID              string     `json:"candidate_code,omitempty"`
	Enabled              bool       `json:"enabled"`
	Shadow               bool       `json:"shadow,omitempty"`
	KAnonReady           bool       `json:"k_anon_ready"`
	Status               string     `json:"status"`
	TCP                  string     `json:"tcp"`
	UDP                  string     `json:"udp"`
	Latency              *int64     `json:"latency_ms"`
	ProbeBps             *float64   `json:"probe_bps,omitempty"`
	P90                  *float64   `json:"p90_bps"`
	Reachability         *float64   `json:"reachability,omitempty"`
	LowGoodputRatio      *float64   `json:"low_goodput_ratio,omitempty"`
	ErrRate              *float64   `json:"err_rate,omitempty"`
	LocalProbeOKRate     *float64   `json:"local_probe_ok_rate,omitempty"`
	LocalProbeGoodputBps *float64   `json:"local_probe_goodput_bps,omitempty"`
	OriginCheckOK        *bool      `json:"origin_check_ok,omitempty"`
	CompositeScore       *float64   `json:"composite_score,omitempty"`
	At                   *time.Time `json:"tested_at"`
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
	v := edgePathEvidence{EntryID: id, Enabled: enabled, Shadow: id != "" && !enabled, Status: "unknown", TCP: "unknown", UDP: "unknown", P90: rate}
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
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil {
		return nil
	}
	var latencies []int64
	for _, cand := range cands {
		if cand.State != edgecandidate.StateActive || excluded[cand.Code] {
			continue
		}
		res := s.loadCandidateNodeTest(ctx, n, cand)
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
	views, err := s.buildEdgePoolViews(ctx, s.Store.Ent, pools)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(pools))
	for i, pool := range pools {
		view := views[i]
		items = append(items, map[string]any{
			"id":                pool.ID,
			"name":              safeAlertName(pool.Name, "入口池 #"+itoa(pool.ID)),
			"candidate_count":   view["candidate_count"],
			"active_count":      view["active_count"],
			"node_count":        view["node_count"],
			"top_k":             view["top_k"],
			"explore_ratio_pct": view["explore_ratio_pct"],
			"min_users":         view["min_users"],
			"min_goodput_bps":   view["min_goodput_bps"],
			"auto_adopt_probed": view["auto_adopt_probed"],
			"auto_promote":      view["auto_promote"],
			"auto_quarantine":   view["auto_quarantine"],
		})
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) edgeEntryStats(ctx context.Context, nodeID int, candCode string) (edgeNodeEvidence, error) {
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	pool, err := s.nodeEdgePool(ctx, n)
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	cands, err := s.nodeEdgeCandidates(ctx, edgeMembershipPoolID(n))
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	if candCode != "" {
		found := false
		for _, cd := range cands {
			if cd.Code == candCode {
				found = true
				break
			}
		}
		if !found {
			return edgeNodeEvidence{}, fmt.Errorf("优选候选不在所选节点的入口池中")
		}
	}
	direct, err := s.nodeRatesAt(ctx, []int{nodeID}, time.Now())
	if err != nil {
		return edgeNodeEvidence{}, err
	}
	var directP90 *float64
	if r := direct[nodeID]; r.known() {
		directP90 = &r.P90
	}
	var directProbe *nodeTestResult
	if n.Enabled && nodeHasEffectiveDirectRoute(n) {
		directProbe = s.loadNodeTest(ctx, n)
	}
	v := edgeNodeEvidence{
		NodeID:            n.ID,
		GateID:            n.GateID,
		PoolID:            n.EdgePoolID,
		CFDNSHostname:     maskHostname(s.gateCFDNSHostname(ctx, n.GateID)),
		PeerMedianLatency: s.edgePeerMedianLatency(ctx, n, pool, candCode),
		Direct:            edgeEvidence("", nodeHasEffectiveDirectRoute(n) && n.Enabled, directProbe, directP90),
		Entries:           []edgePathEvidence{},
	}
	if pool != nil {
		scores, _ := s.readNodeEdgeGlobalScores(ctx, []int{n.ID})
		nodeScores := scores[n.ID]
		for _, cd := range cands {
			if candCode != "" && cd.Code != candCode {
				continue
			}
			proj := projectEdgeScore(nodeScores[cd.Code], true)
			var probeRes *nodeTestResult
			if n.Enabled {
				probeRes = s.loadCandidateNodeTest(ctx, n, cd)
			}
			ev := edgeEvidence(cd.Code, cd.State == edgecandidate.StateActive && n.Enabled, probeRes, proj.GoodputP50Bps)
			ev.Shadow = cd.State == edgecandidate.StateShadow
			ev.KAnonReady = proj.KAnonReady
			ev.Reachability = proj.Reachability
			ev.LowGoodputRatio = proj.LowGoodputRatio
			ev.ErrRate = proj.ErrRate
			ev.LocalProbeOKRate = proj.LocalProbeOKRate
			ev.LocalProbeGoodputBps = proj.LocalProbeGoodputBps
			ev.OriginCheckOK = proj.OriginCheckOK
			ev.CompositeScore = proj.CompositeScore
			v.Entries = append(v.Entries, ev)
		}
	}
	return v, nil
}

func (s *Server) currentEdgeOpsText(ctx context.Context, d *Draft) (string, error) {
	type stepEvidence struct {
		Action  string                   `json:"action"`
		PoolID  int                      `json:"edge_pool_id"`
		EntryID string                   `json:"candidate_code,omitempty"`
		Policy  contracts.EdgePoolPolicy `json:"policy"`
		Nodes   []edgeNodeEvidence       `json:"nodes"`
		Buckets []edgeBucketDegradation  `json:"degraded_buckets,omitempty"`
	}
	_, _, degradedByNode, _ := s.collectDegradedEdgeBuckets(ctx)
	var data []stepEvidence
	for _, st := range d.Steps {
		_, poolID, code := edgeStepTarget(&st)
		if st.EdgeBefore == nil {
			return "", errEdgeDraftStale
		}
		if code == "" {
			code = st.EdgeBefore.CandidateCode
		}
		pool, err := s.Store.Ent.EdgePool.Get(ctx, poolID)
		if err != nil {
			return "", err
		}
		evidence := stepEvidence{
			Action:  st.Action,
			PoolID:  poolID,
			EntryID: code,
			Policy:  edgePoolPolicyFromEnt(pool),
			Nodes:   []edgeNodeEvidence{},
		}
		seenNode := map[int]bool{}
		for _, nid := range st.EdgeBefore.NodeIDs {
			item, err := s.edgeEntryStats(ctx, nid, code)
			if err != nil {
				return "", err
			}
			evidence.Nodes = append(evidence.Nodes, item)
			if !seenNode[nid] {
				seenNode[nid] = true
				evidence.Buckets = append(evidence.Buckets, degradedByNode[nid]...)
			}
		}
		data = append(data, evidence)
	}
	b, err := json.Marshal(data)
	return string(b), err
}

func edgeCandidateImproved(before, after edgePathEvidence, peerMedianLatency *int64) bool {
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

func edgeRetestEntries(st *DraftStep, guard *edgeDraftGuard, cands []*ent.EdgeCandidate) []*ent.EdgeCandidate {
	var out []*ent.EdgeCandidate
	targetCode := ""
	if guard != nil && guard.newCandidateCode != "" {
		targetCode = guard.newCandidateCode
	}
	for _, cd := range cands {
		if cd.State != edgecandidate.StateActive {
			continue
		}
		if st.Action == "edge.pool.adopt_candidate" && targetCode != "" {
			if cd.Code == targetCode {
				out = append(out, cd)
			}
			continue
		}
		out = append(out, cd)
	}
	return out
}

func (s *Server) retestEdgeDraft(ctx context.Context, d *Draft) (string, bool) {
	var evidence []struct {
		Nodes []edgeNodeEvidence `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(d.OpsBefore), &evidence); err != nil { // json-err-tolerated: returns explicit blocked=true reason when baseline evidence cannot be decoded
		slog.WarnContext(ctx, "decode edge ops before evidence failed", "draft", d.ID, "err", sanitizeReasonError(err))
		return "执行前的入口证据缺失", true
	}
	if len(evidence) != len(d.Steps) {
		return "执行前的入口证据缺失", true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for i := range d.Steps {
		st := &d.Steps[i]
		selectedID, poolID, candCode := edgeStepTarget(st)
		guard := st.edgeAfter
		if guard == nil {
			return "未找到已应用的优选调整", true
		}
		if candCode == "" && st.EdgeBefore != nil {
			candCode = st.EdgeBefore.CandidateCode
		}
		pool, err := s.Store.Ent.EdgePool.Get(ctx, poolID)
		if err != nil || !edgeRevisionMatches(pool, guard) {
			return "优选入口池在复测前已变化", true
		}
		if guard.checkMembership {
			ids, err := edgeNodeIDs(ctx, s.Store.Ent, poolID)
			if err != nil || !slices.Equal(ids, guard.nodeIDs) {
				return "入口池关联节点在复测前已变化", true
			}
		}
		allCands, err := s.nodeEdgeCandidates(ctx, pool.ID)
		if err != nil {
			return "优选候选读取失败", true
		}
		switch st.Action {
		case "edge.pool.update_policy":
			if guard.savedPool == nil || edgePoolPolicyFromEnt(pool) != edgePoolPolicyFromEnt(guard.savedPool) || edgePoolPolicyFromEnt(pool).Validate() != nil {
				return "优选入口池策略未按预期生效", true
			}
			st.Verified = draftStepUnmeasured
			continue
		case "edge.pool.adopt_candidate":
			targetCode := guard.newCandidateCode
			if targetCode == "" {
				targetCode = candCode
			}
			var adopted *ent.EdgeCandidate
			for _, cd := range allCands {
				if cd.Code == targetCode {
					adopted = cd
					break
				}
			}
			wantState := guard.savedTargetState
			if wantState == "" {
				wantState = contracts.EdgeCandidateShadow
			}
			if adopted == nil || contracts.EdgeCandidateState(adopted.State) != wantState {
				return "采纳后的候选状态与预期不符", true
			}
			if ip := net.ParseIP(adopted.Addr); ip != nil && !publicAddr(ip) {
				return "候选不使用公网地址", true
			}
			// 仅进入 shadow 探索池且不切换活跃节点时，校验状态与成员版本一致即可放行；
			// 若直接采纳/晋升至 active，继续用绑定节点真测验证改善。
			if wantState != contracts.EdgeCandidateActive || len(evidence[i].Nodes) == 0 {
				st.Verified = draftStepUnmeasured
				continue
			}
		case "edge.pool.retire_candidate":
			var retired *ent.EdgeCandidate
			for _, cd := range allCands {
				if cd.Code == candCode {
					retired = cd
					break
				}
			}
			if retired == nil || contracts.EdgeCandidateState(retired.State) != contracts.EdgeCandidateRetired {
				return "退役后的候选状态与预期不符", true
			}
			// 非活跃候选退役仅影响候选池结构，校验剩余活跃状态与池版本即可；
			// 活跃候选退役则在有启用绑定节点时实测剩余活跃候选确认改善。
			if st.EdgeBefore == nil || st.EdgeBefore.PrevState != contracts.EdgeCandidateActive || len(evidence[i].Nodes) == 0 {
				st.Verified = draftStepUnmeasured
				continue
			}
		}
		job := jobOf(ctx)
		if job == nil {
			return "实测任务不可用", true
		}
		cands := edgeRetestEntries(st, guard, allCands)
		if len(cands) == 0 {
			return "没有活跃的候选可供复测", true
		}
		measured := false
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
			if st.Action != "edge.enable" && len(previous.Entries) > 0 {
				base = previous.Entries[0]
				if candCode == "" && st.Action == "edge.pool.adopt_candidate" {
					for _, e := range previous.Entries {
						if e.Status == "failed" {
							base = e
							break
						}
					}
				} else {
					for _, e := range previous.Entries {
						if e.EntryID == candCode {
							base = e
							break
						}
					}
				}
			}
			changed := false
			for _, cand := range cands {
				if ip := net.ParseIP(cand.Addr); ip != nil && !publicAddr(ip) {
					return "候选不使用公网地址", true
				}
				probeCtx := withEdgeProbeBypassCooldown(context.WithValue(ctx, nodeProbeEdgeKey{}, cand.Code))
				r, err := s.runDeployedNodeTest(probeCtx, n.ID, 0, *job)
				if err != nil || r.Binding == "" {
					return "节点 #" + itoa(n.ID) + " 的候选实测未知", true
				}
				r.At = time.Now().UTC()
				if err := s.saveCandidateNodeTest(ctx, n, cand, r); err != nil {
					return "复测期间配置已变化或结果保存失败", true
				}
				after := edgeEvidence(cand.Code, true, &r, nil)
				if after.Status != "passed" {
					return "节点 #" + itoa(n.ID) + " 仍有候选实测未通过", true
				}
				measured = true
				peerMedian := previous.PeerMedianLatency
				if peerMedian == nil {
					peerMedian = s.edgePeerMedianLatency(ctx, n, pool, base.EntryID, cand.Code)
				}
				changed = changed || edgeCandidateImproved(base, after, peerMedian)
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
		if measured {
			st.Verified = draftStepMeasured
		} else {
			st.Verified = draftStepUnmeasured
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

type aiRouteFindingSnapshot struct {
	Kind    string `json:"kind"`
	UserID  int    `json:"user_id,omitempty"`
	GroupID int    `json:"group_id,omitempty"`
	GateID  int    `json:"gate_id,omitempty"`
	ExitID  int    `json:"exit_id,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type aiRouteOpsSnapshot struct {
	Origin        string                   `json:"origin"`
	GateID        int                      `json:"gate_id"`
	GateState     map[string]any           `json:"gate_state,omitempty"`
	Findings      []aiRouteFindingSnapshot `json:"findings"`
	FindingsCount int                      `json:"findings_count"`
	TraceID       string                   `json:"trace_id,omitempty"`
}

func aiRouteFindingKey(f aiRouteFindingSnapshot) string {
	return fmt.Sprintf("%s|%d|%d|%d|%d", f.Kind, f.GateID, f.GroupID, f.UserID, f.ExitID)
}

func aiRouteBeforeResolved(text string) (bool, string) {
	var snap aiRouteOpsSnapshot
	if err := json.Unmarshal([]byte(text), &snap); err != nil { // json-err-tolerated: unparseable snapshot treated as unresolved (false) so action is not falsely skipped
		slog.Warn("decode ai route before snapshot failed", "err", sanitizeReasonError(err))
		return false, ""
	}
	if snap.FindingsCount == 0 {
		return true, "原 AI 线路发现已消失，不需要执行，已拦下"
	}
	return false, ""
}

func relatedAIRouteFindings(findings []aiRouteFinding, gid int, originKind string) []aiRouteFindingSnapshot {
	out := []aiRouteFindingSnapshot{}
	for _, f := range findings {
		if gid > 0 && f.GateID != gid {
			continue
		}
		if originKind != "" && f.Kind != originKind {
			continue
		}
		out = append(out, aiRouteFindingSnapshot{
			Kind:    f.Kind,
			UserID:  f.UserID,
			GroupID: f.GroupID,
			GateID:  f.GateID,
			ExitID:  f.ExitID,
			Detail:  redactText(clipRunes(f.Detail, 300)),
		})
	}
	return out
}

func (s *Server) currentAIRouteOpsText(ctx context.Context, d *Draft) (string, error) {
	rec, err := s.opsRecordForDraft(ctx, d)
	if err != nil {
		return "", err
	}
	origin := ""
	gid := d.GateID
	if rec != nil {
		origin = rec.Origin
		if gid == 0 {
			gid = rec.GateID
		}
	}
	originKind := strings.TrimPrefix(origin, aiRouteOriginPrefix)
	gateText, err := s.currentGateOpsText(ctx, &Draft{GateID: gid, TraceID: d.TraceID, Steps: d.Steps})
	if err != nil {
		return "", err
	}
	var gateState map[string]any
	if err := json.Unmarshal([]byte(gateText), &gateState); err != nil {
		return "", fmt.Errorf("解码 VPS 运维基线失败：%w", err)
	}
	findings, err := s.fetchAIRouteFindings(ctx)
	if err != nil {
		return "", err
	}
	related := relatedAIRouteFindings(findings, gid, originKind)
	snap := aiRouteOpsSnapshot{
		Origin:        origin,
		GateID:        gid,
		GateState:     gateState,
		Findings:      related,
		FindingsCount: len(related),
		TraceID:       d.TraceID,
	}
	b, err := json.Marshal(snap)
	return string(b), err
}

func (s *Server) retestAIRouteDraft(ctx context.Context, d *Draft) (string, bool) {
	var snap aiRouteOpsSnapshot
	hasSnap := false
	if d.OpsBefore != "" {
		if err := json.Unmarshal([]byte(d.OpsBefore), &snap); err != nil { // json-err-tolerated: fall back to ops record lookup when snapshot cannot decode
			slog.WarnContext(ctx, "decode ai route ops snapshot failed", "draft", d.ID, "err", sanitizeReasonError(err))
		} else {
			hasSnap = true
		}
	}
	origin := snap.Origin
	gid := snap.GateID
	if origin == "" || gid == 0 {
		rec, err := s.opsRecordForDraft(ctx, d)
		if err != nil {
			return "无法读取运维触发记录，不能确认改善", true
		}
		if rec != nil {
			if origin == "" {
				origin = rec.Origin
			}
			if gid == 0 {
				gid = rec.GateID
			}
		}
	}
	if gid == 0 {
		gid = d.GateID
	}
	originKind := strings.TrimPrefix(origin, aiRouteOriginPrefix)
	beforeSet := map[string]bool{}
	for _, f := range snap.Findings {
		beforeSet[aiRouteFindingKey(f)] = true
	}
	after, err := s.fetchAIRouteFindings(ctx)
	if err != nil {
		return "执行后 AI 线路巡检失败，不能确认改善：" + err.Error(), true
	}
	for _, f := range after {
		fs := aiRouteFindingSnapshot{Kind: f.Kind, UserID: f.UserID, GroupID: f.GroupID, GateID: f.GateID, ExitID: f.ExitID}
		if originKind != "" && f.Kind == originKind && (gid <= 0 || f.GateID == gid) {
			return fmt.Sprintf("执行后原 AI 线路发现 %s 仍在（VPS #%d）", f.Kind, f.GateID), true
		}
		if hasSnap && beforeSet[aiRouteFindingKey(fs)] {
			return fmt.Sprintf("执行后原 AI 线路发现 %s 仍在（VPS #%d）", f.Kind, f.GateID), true
		}
		if (f.Kind == aiFindingMultiHop || f.Kind == aiFindingSplitExit) && (!hasSnap || !beforeSet[aiRouteFindingKey(fs)]) {
			return fmt.Sprintf("执行后出现新的 %s（VPS #%d）", f.Kind, f.GateID), true
		}
	}
	for i := range d.Steps {
		d.Steps[i].Verified = draftStepMeasured
	}
	return "", false
}

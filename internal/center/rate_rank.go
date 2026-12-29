package center

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/nodeprobehistory"
	"github.com/shusfun/weir/internal/store/ent/ratedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

// 按速率排序：速率来自各节点自己的统计。Gate 每 30 秒上报每条凭据的累计流量，中心按相邻两次的下载增量与间隔
// 算出速率，按「用户 × 入口节点（× 链式代理）」累计分钟样本。排序只取最近 24 小时已完成且下载至少 1 MiB 的分钟，
// 用有效采样秒数计算速度后取第 90 百分位；没有有效分钟就是「未知」，不当成 0。

const (
	// 过滤心跳和探测流量，否则统计到的是用量而不是下载速度；在分钟累计后判断。
	rateMinMinuteBytes = 1 << 20
	rateWindow         = 24 * time.Hour
	rateMaxGap         = 5 * time.Minute // 两次上报隔太久（中心或 Gate 断过线）时不算速率
	rateMinGap         = 5 * time.Second
)

func (s *Server) pruneRates(ctx context.Context, now time.Time) error {
	doc, err := s.retentionPolicy(ctx)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -doc.Policy.DetailDays)
	_, err = pruneInBatches(ctx, s.pruneBatchSize(), func(ctx context.Context, limit int) (int, error) {
		ids, qerr := s.Store.Ent.RateSample.Query().Where(ratesample.AtLT(cutoff)).Order(ratesample.ByAt()).Limit(limit).IDs(ctx)
		if qerr != nil || len(ids) == 0 {
			return 0, qerr
		}
		return s.Store.Ent.RateSample.Delete().Where(ratesample.IDIn(ids...), ratesample.AtLT(cutoff)).Exec(ctx)
	})
	return err
}

// rateStat 是一条路径（或一个节点）最近 24 小时的下载速度：P90 字节/秒，Minutes 是有效分钟数。
type rateStat struct {
	P90     float64 `json:"p90_bps"`
	Minutes int     `json:"minutes"`
	From    string  `json:"from"` // self：这个用户自己；all：全部用户（他自己没有数据时补上）
}

func (r rateStat) known() bool { return r.Minutes > 0 }

func p90(rates []float64) float64 {
	if len(rates) == 0 {
		return 0
	}
	sort.Float64s(rates)
	return rates[int(math.Ceil(0.9*float64(len(rates))))-1]
}

func rowRate(r *ent.RateSample) float64 {
	if r.Seconds <= 0 {
		return 0
	}
	return float64(r.Bytes) / r.Seconds
}

func pathKey(nodeID, chainID int) string { return itoa(nodeID) + "/" + itoa(chainID) }

// userRatesAt 在指定时间窗口 now 下读取单个用户在各条路径上的速率。
func (s *Server) userRatesAt(ctx context.Context, uid int, now time.Time) (map[string]rateStat, error) {
	rows, err := s.Store.Ent.RateSample.Query().Where(ratesample.UserIDEQ(uid), ratesample.AtGTE(now.Add(-rateWindow)), ratesample.AtLT(minuteOf(now))).All(ctx)
	out := map[string]rateStat{}
	if err != nil {
		return nil, err
	}
	by := map[string][]float64{}
	for _, r := range rows {
		if r.Bytes < rateMinMinuteBytes || r.Seconds <= 0 {
			continue
		}
		k := pathKey(r.NodeID, r.ChainID)
		by[k] = append(by[k], rowRate(r))
	}
	for k, v := range by {
		out[k] = rateStat{P90: p90(v), Minutes: len(v), From: "self"}
	}
	return out, nil
}

// nodeRatesAt 在指定时间窗口 now 下读取各节点全部用户直连速率。
func (s *Server) nodeRatesAt(ctx context.Context, nodeIDs []int, now time.Time) (map[int]rateStat, error) {
	out := map[int]rateStat{}
	if len(nodeIDs) == 0 {
		return out, nil
	}
	rows, err := nodeViewRows(nodeIDs, func(ids []int) ([]*ent.RateSample, error) {
		return s.Store.Ent.RateSample.Query().Where(ratesample.NodeIDIn(ids...), ratesample.ChainIDEQ(0), ratesample.AtGTE(now.Add(-rateWindow)), ratesample.AtLT(minuteOf(now))).All(ctx)
	})
	if err != nil {
		return nil, err
	}
	by := map[int][]float64{}
	minutes := map[int]map[time.Time]bool{}
	for _, r := range rows {
		if r.Bytes < rateMinMinuteBytes || r.Seconds <= 0 {
			continue
		}
		by[r.NodeID] = append(by[r.NodeID], rowRate(r))
		if minutes[r.NodeID] == nil {
			minutes[r.NodeID] = map[time.Time]bool{}
		}
		minutes[r.NodeID][r.At] = true
	}
	for id, v := range by {
		out[id] = rateStat{P90: p90(v), Minutes: len(minutes[id]), From: "all"}
	}
	return out, nil
}

// pathRate：先用这个用户自己的；没有时用全部用户在这个节点上的（只对直连那条）。
func pathRate(own map[string]rateStat, all map[int]rateStat, nodeID, chainID int) rateStat {
	if r, ok := own[pathKey(nodeID, chainID)]; ok && r.known() {
		return r
	}
	if chainID == 0 {
		if r, ok := all[nodeID]; ok && r.known() {
			return r
		}
	}
	return rateStat{}
}

// rankedEntry 保存展示名次和节点状况，与订阅成员顺序一一对应。
type rankedEntry struct {
	Index  int
	Health nodeHealth
	Rate   rateStat
	Rank   int
	Auto   bool
}

// rankInput 是展示名次所需的线路、状况与速率。
type rankInput struct {
	keys     []string
	health   []nodeHealth
	rates    []rateStat
	external []bool
}

// 名次只供展示；订阅成员顺序和选路不依赖速度。
func rankEntries(in rankInput) []rankedEntry {
	out := make([]rankedEntry, len(in.keys))
	var order []int
	for i := range in.keys {
		out[i] = rankedEntry{Index: i, Health: in.health[i], Rate: in.rates[i]}
		if i < len(in.external) && in.external[i] {
			continue
		}
		if in.health[i].Status != "down" {
			order = append(order, i)
			out[i].Auto = true
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := in.rates[order[a]], in.rates[order[b]]
		if x.known() != y.known() {
			return x.known()
		}
		return x.P90 > y.P90
	})
	for rank, i := range order {
		out[i].Rank = rank + 1
	}
	return out
}

// planned 保留线路的稳定顺序，Ranked 与 Entries 一一对应。
type planned struct {
	InheritedGroupMinimums map[int]int
	BucketID               string
	Source                 []Entry
	Entries                []Entry
	Ranked                 []rankedEntry
	Policy                 contracts.ProxyPolicy
	rawPolicy              *contracts.ProxyPolicy
	overrideActive         bool
	snapshotWarnings       []subout.RuleImpact
	dailyEligibility       map[int]gateEligibilityResult
	entryGate              map[string]int
}

// planEntries 在输出前复核当前授权，速度只决定展示名次。
func (s *Server) planEntries(ctx context.Context, u *ent.User, entries []Entry, _ bool) (planned, error) {
	return s.planEntriesFor(ctx, subCandidate{User: u}, entries)
}

func (s *Server) planEntriesFor(ctx context.Context, cand subCandidate, entries []Entry) (planned, error) {
	u := cand.User
	var err error
	if !cand.preview {
		u, err = s.refreshGroupInheritance(ctx, u.ID)
		if err != nil {
			return planned{}, err
		}
	} else if cand.Policy == nil {
		u, err = s.syncGroupInheritanceLocked(ctx, u, false)
		if err != nil {
			return planned{}, err
		}
	}
	pol, overrideActive, err := s.effectivePolicy(ctx, u, cand.Policy, cand.ignoreOverride)
	if err != nil {
		return planned{}, err
	}
	rawPol := clonePolicyForSnapshot(pol)
	if !u.Enabled {
		return planned{Policy: pol, Source: entries, rawPolicy: &rawPol, overrideActive: overrideActive}, nil
	}
	authorized, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return planned{}, err
	}
	in := rankInput{}
	var kept []Entry
	gates := map[int]*ent.Gate{}
	poolCands := map[int]map[string]*ent.EdgeCandidate{}
	entryGates := map[string]int{}
	var nodeIDs []int
	for _, e := range entries {
		if e.URI != "" {
			nodeIDs = append(nodeIDs, e.NodeID)
		}
	}
	now := time.Now()
	own, err := s.userRatesAt(ctx, u.ID, now)
	if err != nil {
		return planned{}, err
	}
	all, err := s.nodeRatesAt(ctx, nodeIDs, now)
	if err != nil {
		return planned{}, err
	}
	catalog, err := s.nodeCatalogFor(ctx, u, false, cand.CatalogRefs)
	if err != nil {
		return planned{}, err
	}
	external := map[string]catalogNode{}
	for _, item := range catalog {
		if item.Kind == "source" || item.Kind == "manual" {
			external[item.Ref] = item
		}
	}
	for _, e := range entries {
		if e.URI == "" {
			continue
		}
		if item, ok := external[e.Ref]; ok {
			if !item.Authorized || !item.Selected || item.State.Status == "unavailable" || item.State.Status == "disabled" || subscription.InventoryIdentity(item.URI) != subscription.InventoryIdentity(e.URI) || slices.Contains(pol.Disabled, e.Type) {
				continue
			}
			kept = append(kept, e)
			in.keys = append(in.keys, e.Ref)
			in.health = append(in.health, nodeHealth{Status: "unknown", Why: "机场直用路径未观测"})
			in.rates = append(in.rates, rateStat{})
			in.external = append(in.external, true)
			continue
		}
		n, err := s.Store.Ent.Node.Get(ctx, e.NodeID)
		if ent.IsNotFound(err) {
			continue
		}
		if err != nil {
			return planned{}, err
		}
		if !n.Enabled || authorized[n.ID] == nil || slices.Contains(pol.Disabled, e.Type) {
			continue
		}
		g, ok := gates[n.GateID]
		if !ok {
			g, err = s.Store.Ent.Gate.Get(ctx, n.GateID)
			if ent.IsNotFound(err) {
				continue
			}
			if err != nil {
				return planned{}, err
			}
			gates[n.GateID] = g
		}
		if g.Status != gate.StatusActive {
			continue
		}
		h := s.healthOf(ctx, n, g)
		if e.EdgeCandidateCode != "" {
			if n.EdgePoolID == nil || effectiveEdgeMode(n.EdgeMode) == "off" {
				continue
			}
			byCode, loaded := poolCands[*n.EdgePoolID]
			if !loaded {
				list, err := s.nodeEdgeCandidates(ctx, *n.EdgePoolID)
				if err != nil {
					return planned{}, err
				}
				byCode = make(map[string]*ent.EdgeCandidate, len(list))
				for _, cd := range list {
					byCode[cd.Code] = cd
				}
				poolCands[*n.EdgePoolID] = byCode
			}
			cand := byCode[e.EdgeCandidateCode]
			if cand == nil || cand.Addr != e.Host {
				continue
			}
			if cand.State != edgecandidate.StateActive && cand.State != edgecandidate.StateShadow {
				continue
			}
			h = s.edgeHealthOf(ctx, n, g, cand)
		} else if !nodeHasEffectiveDirectRoute(n) {
			continue
		}
		exitID := n.ExitID
		if e.ChainID != 0 {
			ch, err := s.Store.Ent.Chain.Get(ctx, e.ChainID)
			if ent.IsNotFound(err) {
				continue
			}
			if err != nil {
				return planned{}, err
			}
			if !u.AllowChain || !ch.Enabled || ch.UserID != u.ID || ch.EntryNodeID != n.ID {
				continue
			}
			exitID = ch.ExitID
		}
		ex, err := s.Store.Ent.Exit.Get(ctx, exitID)
		if ent.IsNotFound(err) {
			continue
		}
		if err != nil {
			return planned{}, err
		}
		if !ex.Enabled {
			continue
		}
		e.Chained = ex.Kind != "freedom"
		h = s.applyExitProbeHealth(ctx, exitID, h)
		kept = append(kept, e)
		in.keys = append(in.keys, rankKey(e))
		entryGates[e.Ref] = n.GateID
		in.health = append(in.health, h)
		in.rates = append(in.rates, pathRate(own, all, e.NodeID, e.ChainID))
		in.external = append(in.external, false)
	}
	ranked := rankEntries(in)
	gateList := make([]*ent.Gate, 0, len(gates))
	for _, g := range gates {
		gateList = append(gateList, g)
	}
	daily, err := s.gateEligibilityBatch(ctx, gateList, gatePurposeDaily, 0, now)
	if err != nil {
		return planned{}, err
	}
	p := planned{
		Policy:                 pol,
		Source:                 entries,
		InheritedGroupMinimums: groupInheritanceMinimums(u, pol),
		rawPolicy:              &rawPol,
		overrideActive:         overrideActive,
		dailyEligibility:       daily,
		entryGate:              entryGates,
	}
	// 机场节点没有 Gate 观测，不进自建「自动选择」池（D2），单独成「机场 · 自动」组。
	autoCandidate := func(i int) bool {
		return !isExternalEntry(kept[i]) && !(i < len(in.external) && in.external[i]) && isDailyPoolCandidate(kept[i].Chained, ranked[i].Health)
	}
	var poolGates []int
	for i, entry := range kept {
		if gateID, ok := entryGates[entry.Ref]; ok && isDailyPoolCandidate(entry.Chained, ranked[i].Health) {
			poolGates = append(poolGates, gateID)
		}
	}
	allowed := selectGatePool(daily, poolGates)
	for i, entry := range kept {
		auto := false
		if autoCandidate(i) {
			if gateID, ok := entryGates[entry.Ref]; ok {
				auto = allowed[gateID]
			}
		}
		ranked[i].Auto = auto
		p.Entries = append(p.Entries, entry)
		p.Ranked = append(p.Ranked, ranked[i])
	}
	if overrideActive {
		p.Policy, p.snapshotWarnings = dropUnavailableSnapshotRefs(p.Policy, p.Entries)
	}
	p.Policy, err = s.expandSelectorGroups(ctx, u, p.Policy, p.Entries, p.Ranked, gates)
	if err != nil {
		return planned{}, err
	}
	p.Policy = edgeOutputPolicy(p.Policy, p.Entries)
	return p, nil
}

func edgeOutputPolicy(policy contracts.ProxyPolicy, entries []Entry) contracts.ProxyPolicy {
	byRef := map[string][]string{}
	byRefSeen := map[string]map[string]struct{}{}
	for _, e := range entries {
		base, _, _ := strings.Cut(e.Ref, ":edge:")
		seen := byRefSeen[base]
		if seen == nil {
			seen = map[string]struct{}{}
			byRefSeen[base] = seen
		}
		if _, dup := seen[e.Ref]; dup {
			continue
		}
		seen[e.Ref] = struct{}{}
		byRef[base] = append(byRef[base], e.Ref)
	}
	expand := func(refs []string) []string {
		out := make([]string, 0, len(refs))
		seen := make(map[string]struct{}, len(refs))
		add := func(ref string) {
			if _, dup := seen[ref]; dup {
				return
			}
			seen[ref] = struct{}{}
			out = append(out, ref)
		}
		for _, ref := range refs {
			if candidates := byRef[ref]; len(candidates) > 0 {
				for _, c := range candidates {
					add(c)
				}
			} else {
				add(ref)
			}
		}
		return out
	}
	policy.Groups = slices.Clone(policy.Groups)
	for i := range policy.Groups {
		policy.Groups[i].Members = expand(policy.Groups[i].Members)
	}
	policy.HiddenLines = expand(policy.HiddenLines)
	return policy
}

func (s *Server) edgeHealthOf(ctx context.Context, n *ent.Node, g *ent.Gate, cand *ent.EdgeCandidate) nodeHealth {
	if !gateOnline(g) || g.FailedRevision > 0 && g.FailedRevision >= g.ConfigRevision {
		return nodeHealth{Status: "down", Why: "VPS 离线或配置应用失败"}
	}
	h := nodeHealth{Status: "unknown", CPU: hostCPU(g)}
	if state, why := s.nodeReadiness(ctx, n, g); state != "ready" {
		h.Why = why
		return h
	}
	if p := s.loadCandidateNodeTest(ctx, n, cand); p != nil {
		switch p.External {
		case "passed":
			h.Status = "ok"
		case "failed":
			h.Status, h.Why = "down", p.Why
		}
	}
	return h
}

func rankKey(e Entry) string {
	if e.NodeID == 0 {
		return e.Ref
	}
	key := pathKey(e.NodeID, e.ChainID)
	if e.EdgeCandidateCode != "" {
		key += "/" + e.EdgeCandidateCode
	}
	return key
}

type gateRatePoint struct {
	At           time.Time `json:"at"`
	P50Bps       *float64  `json:"p50_bps"`
	P90Bps       *float64  `json:"p90_bps"`
	PeakP90Bps   *float64  `json:"peak_p90_bps,omitempty"`
	MaxBps       *float64  `json:"max_bps"`
	ValidMinutes *int      `json:"valid_minutes,omitempty"`
	TotalBytes   *int64    `json:"total_bytes,omitempty"`
}

type gateRateSeries struct {
	NodeID   int             `json:"node_id"`
	ChainID  *int            `json:"chain_id,omitempty"`
	NodeName string          `json:"node_name"`
	Points   []gateRatePoint `json:"points"`
}

type gateRateProbe struct {
	At              time.Time `json:"at"`
	NodeID          int       `json:"node_id"`
	NodeName        string    `json:"node_name"`
	Status          string    `json:"status"`
	TCPMs           *float64  `json:"tcp_ms,omitempty"`
	UDPStatus       string    `json:"udp_status,omitempty"`
	ProbeBps        *float64  `json:"probe_bps,omitempty"`
	Location        string    `json:"location,omitempty"`
	ExecutionGateID *int      `json:"execution_gate_id,omitempty"`
	Why             string    `json:"why,omitempty"`
}

type gateRatesResponse struct {
	Range       string           `json:"range"`
	Granularity string           `json:"granularity"`
	Archived    bool             `json:"archived"`
	Series      []gateRateSeries `json:"series"`
	Probes      []gateRateProbe  `json:"probes"`
}

func (s *Server) gateRateNameMaps(ctx context.Context, gid int, archive *ent.GateArchive) (nodeNames, chainNames map[int]string, err error) {
	nodeNames = map[int]string{}
	chainNames = map[int]string{}
	if archive != nil {
		for key, name := range archive.NodeNamesJSON {
			if strings.HasPrefix(key, "node:") {
				if id := atoiOr(strings.TrimPrefix(key, "node:")); id > 0 && strings.TrimSpace(name) != "" {
					nodeNames[id] = name
				}
			} else if strings.HasPrefix(key, "chain:") {
				if id := atoiOr(strings.TrimPrefix(key, "chain:")); id > 0 && strings.TrimSpace(name) != "" {
					chainNames[id] = name
				}
			}
		}
	}
	ns, err := s.Store.Ent.Node.Query().Where(node.GateIDEQ(gid)).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	nodeIDs := make([]int, 0, len(ns))
	for _, n := range ns {
		nodeNames[n.ID] = n.Name
		nodeIDs = append(nodeIDs, n.ID)
	}
	if len(nodeIDs) > 0 {
		chs, err := s.Store.Ent.Chain.Query().Where(chain.EntryNodeIDIn(nodeIDs...)).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, ch := range chs {
			chainNames[ch.ID] = ch.Name
		}
	}
	return nodeNames, chainNames, nil
}

func resolveRateSeriesName(nodeID, chainID int, rowName string, nodeNames, chainNames map[int]string) string {
	if nodeID > 0 {
		if name := strings.TrimSpace(nodeNames[nodeID]); name != "" {
			return name
		}
	}
	if chainID > 0 {
		if name := strings.TrimSpace(chainNames[chainID]); name != "" {
			return name
		}
	}
	if name := strings.TrimSpace(rowName); name != "" {
		return name
	}
	if nodeID > 0 {
		return "节点 #" + itoa(nodeID)
	}
	if chainID > 0 {
		return "链式 #" + itoa(chainID)
	}
	return "未知节点"
}

func (s *Server) gateRates(ctx context.Context, gid int, rangeSpec string) (gateRatesResponse, error) {
	_, archive, archived, err := s.resolveGateOrArchive(ctx, gid)
	if err != nil {
		return gateRatesResponse{}, err
	}
	if rangeSpec == "" {
		rangeSpec = "7d"
	}
	days := map[string]int{"7d": 7, "30d": 30, "90d": 90}[rangeSpec]
	if days == 0 {
		return gateRatesResponse{}, errors.New("invalid_range")
	}
	nodeNames, chainNames, err := s.gateRateNameMaps(ctx, gid, archive)
	if err != nil {
		return gateRatesResponse{}, err
	}
	now := time.Now().UTC()
	seriesMap := map[[2]int]*gateRateSeries{}
	ensureSeries := func(nodeID, chainID int, rowName string) *gateRateSeries {
		key := [2]int{nodeID, chainID}
		if s, ok := seriesMap[key]; ok {
			return s
		}
		var cid *int
		if chainID > 0 {
			v := chainID
			cid = &v
		}
		s := &gateRateSeries{
			NodeID:   nodeID,
			ChainID:  cid,
			NodeName: resolveRateSeriesName(nodeID, chainID, rowName, nodeNames, chainNames),
			Points:   []gateRatePoint{},
		}
		seriesMap[key] = s
		return s
	}
	granularity := "hour"
	var probeStart time.Time
	if rangeSpec == "90d" {
		granularity = "day"
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		fromDate := today.AddDate(0, 0, -(days - 1))
		probeStart = fromDate
		fromDay := fromDate.Format("2006-01-02")
		rows, err := s.Store.Ent.RateDailyRollup.Query().
			Where(ratedailyrollup.GateIDEQ(gid), ratedailyrollup.DayGTE(fromDay)).
			Order(ent.Asc(ratedailyrollup.FieldDay)).
			All(ctx)
		if err != nil {
			return gateRatesResponse{}, err
		}
		for _, r := range rows {
			at, parseErr := time.ParseInLocation("2006-01-02", r.Day, time.UTC)
			if parseErr != nil {
				continue
			}
			vm, tb := r.ValidMinutes, r.TotalBytes
			sr := ensureSeries(r.NodeID, r.ChainID, r.NodeName)
			sr.Points = append(sr.Points, gateRatePoint{
				At:           at,
				P50Bps:       r.P50Bps,
				P90Bps:       r.P90Bps,
				PeakP90Bps:   r.PeakP90Bps,
				MaxBps:       r.MaxBps,
				ValidMinutes: &vm,
				TotalBytes:   &tb,
			})
		}
	} else {
		end := now.Truncate(time.Hour).Add(time.Hour)
		start := end.Add(-time.Duration(days) * 24 * time.Hour)
		probeStart = start
		rows, err := s.Store.Ent.RateHourlyRollup.Query().
			Where(ratehourlyrollup.GateIDEQ(gid), ratehourlyrollup.BucketAtGTE(start)).
			Order(ent.Asc(ratehourlyrollup.FieldBucketAt)).
			All(ctx)
		if err != nil {
			return gateRatesResponse{}, err
		}
		for _, r := range rows {
			vm, tb := r.ValidMinutes, r.TotalBytes
			sr := ensureSeries(r.NodeID, r.ChainID, r.NodeName)
			sr.Points = append(sr.Points, gateRatePoint{
				At:           r.BucketAt.UTC(),
				P50Bps:       r.P50Bps,
				P90Bps:       r.P90Bps,
				MaxBps:       r.MaxBps,
				ValidMinutes: &vm,
				TotalBytes:   &tb,
			})
		}
	}
	series := make([]gateRateSeries, 0, len(seriesMap))
	for _, sr := range seriesMap {
		sort.Slice(sr.Points, func(i, j int) bool { return sr.Points[i].At.Before(sr.Points[j].At) })
		series = append(series, *sr)
	}
	sort.Slice(series, func(i, j int) bool {
		if series[i].NodeID != series[j].NodeID {
			return series[i].NodeID < series[j].NodeID
		}
		ci, cj := 0, 0
		if series[i].ChainID != nil {
			ci = *series[i].ChainID
		}
		if series[j].ChainID != nil {
			cj = *series[j].ChainID
		}
		return ci < cj
	})
	probeRows, err := s.Store.Ent.NodeProbeHistory.Query().
		Where(nodeprobehistory.GateIDEQ(gid), nodeprobehistory.AtGTE(probeStart)).
		Order(ent.Desc(nodeprobehistory.FieldAt), ent.Desc(nodeprobehistory.FieldID)).
		Limit(200).
		All(ctx)
	if err != nil {
		return gateRatesResponse{}, err
	}
	probes := make([]gateRateProbe, 0, len(probeRows))
	for _, p := range probeRows {
		probes = append(probes, gateRateProbe{
			At:              p.At.UTC(),
			NodeID:          p.NodeID,
			NodeName:        resolveRateSeriesName(p.NodeID, 0, p.NodeName, nodeNames, chainNames),
			Status:          p.Status,
			TCPMs:           p.TCPMs,
			UDPStatus:       p.UDPStatus,
			ProbeBps:        p.ProbeBps,
			Location:        p.Location,
			ExecutionGateID: p.ExecutionGateID,
			Why:             p.Why,
		})
	}
	return gateRatesResponse{
		Range:       rangeSpec,
		Granularity: granularity,
		Archived:    archived,
		Series:      series,
		Probes:      probes,
	}, nil
}

func (s *Server) getGateRates(c *gin.Context) {
	id := atoiOr(c.Param("id"))
	if id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	rangeSpec := c.DefaultQuery("range", "7d")
	if rangeSpec != "7d" && rangeSpec != "30d" && rangeSpec != "90d" {
		failure(c, 400, "invalid_query")
		return
	}
	res, err := s.gateRates(c.Request.Context(), id, rangeSpec)
	if errors.Is(err, errGateHistoryNotFound) {
		failure(c, 404, "gate_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, res)
}

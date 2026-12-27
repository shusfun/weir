package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/xray"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	maxSingboxPrevConns    = 10000
	maxClientsPerGeoBucket = 1024
	xrayLiveMinEvery       = 5 * time.Second
	xrayRegularEvery       = 30 * time.Second
	xrayFallbackBudget     = 2 * time.Second
)

type clientGeoAggKey struct {
	Source   string
	Via      string
	NodeID   int64
	StatsKey string
	LinkTag  string
	GeoKey   string
	Colo     string
}

type clientGeoAggEntry struct {
	sample       contracts.ClientGeoSample
	clients      map[uint64]struct{}
	extraClients int64 // 仅用于合并跨进程已去重样本（如 Helper IPC）
}

// clientGeoAggregator 在内存里按窗口聚合位置样本，去重集合仅存 HMAC-SHA256 64 位摘要。
// Drain 后清空并重建 map，保证空闲时零内存常驻、不发批次。
type clientGeoAggregator struct {
	mu         sync.Mutex
	entries    map[clientGeoAggKey]*clientGeoAggEntry
	dropped    int64
	truncated  bool
	maxEntries int
}

func newClientGeoAggregator(maxEntries int) *clientGeoAggregator {
	if maxEntries <= 0 {
		maxEntries = contracts.MaxClientGeoAggEntries
	}
	return &clientGeoAggregator{
		entries:    map[clientGeoAggKey]*clientGeoAggEntry{},
		maxEntries: maxEntries,
	}
}

func (a *clientGeoAggregator) ensureOtherBucketLocked(source, via string, nodeID int64, statsKey string, now time.Time) *clientGeoAggEntry {
	foldStatsKey := ""
	if source == contracts.ClientGeoSourceXray {
		foldStatsKey = statsKey
	}
	fk := clientGeoAggKey{
		Source:   source,
		Via:      via,
		NodeID:   nodeID,
		StatsKey: foldStatsKey,
		GeoKey:   "other",
	}
	if e := a.entries[fk]; e != nil {
		return e
	}
	// 不突破 maxEntries 上限：优先把同 (source, via, nodeID, foldStatsKey) 的一个现有桶迁入 "other"，保留全部字节与计数。
	var victimKey clientGeoAggKey
	var victim *clientGeoAggEntry
	for k, e := range a.entries {
		if k.GeoKey == "other" {
			continue
		}
		if k.Source == source && k.Via == via && k.NodeID == nodeID && k.StatsKey == foldStatsKey {
			victimKey, victim = k, e
			break
		}
	}
	if victim == nil {
		return nil
	}
	delete(a.entries, victimKey)
	other := &clientGeoAggEntry{
		sample: contracts.ClientGeoSample{
			Source:     source,
			Via:        via,
			NodeID:     nodeID,
			StatsKey:   foldStatsKey,
			Geo:        contracts.ClientGeoKey{City: "other"},
			BytesKnown: victim.sample.BytesKnown,
			Up:         victim.sample.Up,
			Down:       victim.sample.Down,
			Errors:     victim.sample.Errors,
			LowGoodput: victim.sample.LowGoodput,
			LastSeen:   victim.sample.LastSeen,
		},
		clients:      victim.clients,
		extraClients: victim.extraClients,
	}
	if other.clients == nil {
		other.clients = map[uint64]struct{}{}
	}
	if now.UTC().After(other.sample.LastSeen) {
		other.sample.LastSeen = now.UTC()
	}
	a.entries[fk] = other
	return other
}

func (a *clientGeoAggregator) addClientHash(e *clientGeoAggEntry, clientHash uint64) {
	if clientHash == 0 {
		return
	}
	if e.clients == nil {
		e.clients = map[uint64]struct{}{}
	}
	if _, exists := e.clients[clientHash]; exists {
		return
	}
	// 每桶客户端集合设硬上限，超限后饱和不再扩张 map，防止高基数洪峰 OOM。
	if len(e.clients) >= maxClientsPerGeoBucket {
		return
	}
	e.clients[clientHash] = struct{}{}
}

func (a *clientGeoAggregator) Record(
	source, via string,
	nodeID int64,
	statsKey, linkTag string,
	geo contracts.ClientGeoKey,
	clientHash uint64,
	bytesKnown bool,
	up, down, errs, lowGoodput int64,
	colo string,
	now time.Time,
) {
	if nodeID <= 0 || kernelconf.IsSyntheticUoTInbound(nodeID, "") {
		return
	}
	if !bytesKnown {
		up, down = 0, 0
	}
	if up < 0 {
		up = 0
	}
	if down < 0 {
		down = 0
	}
	if errs < 0 {
		errs = 0
	}
	if lowGoodput < 0 {
		lowGoodput = 0
	}
	geoKey := geo.Key()
	k := clientGeoAggKey{
		Source:   source,
		Via:      via,
		NodeID:   nodeID,
		StatsKey: statsKey,
		LinkTag:  linkTag,
		GeoKey:   geoKey,
		Colo:     colo,
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.entries[k]
	if e == nil {
		if len(a.entries) >= a.maxEntries {
			a.dropped++
			a.truncated = true
			e = a.ensureOtherBucketLocked(source, via, nodeID, statsKey, now)
			if e == nil {
				return
			}
		} else {
			e = &clientGeoAggEntry{
				sample: contracts.ClientGeoSample{
					Source:     source,
					Via:        via,
					NodeID:     nodeID,
					StatsKey:   statsKey,
					LinkTag:    linkTag,
					Geo:        geo,
					BytesKnown: bytesKnown,
					Colo:       colo,
					LastSeen:   now.UTC(),
				},
				clients: map[uint64]struct{}{},
			}
			a.entries[k] = e
		}
	}
	a.addClientHash(e, clientHash)
	if bytesKnown {
		e.sample.BytesKnown = true
		e.sample.Up += up
		e.sample.Down += down
	}
	e.sample.Errors += errs
	e.sample.LowGoodput += lowGoodput
	if now.UTC().After(e.sample.LastSeen) {
		e.sample.LastSeen = now.UTC()
	}
}

func (a *clientGeoAggregator) MergeSample(s contracts.ClientGeoSample) {
	if s.NodeID <= 0 {
		return
	}
	if !s.BytesKnown {
		s.Up, s.Down = 0, 0
	}
	if s.Up < 0 {
		s.Up = 0
	}
	if s.Down < 0 {
		s.Down = 0
	}
	if s.Clients < 0 {
		s.Clients = 0
	}
	if s.Errors < 0 {
		s.Errors = 0
	}
	if s.LowGoodput < 0 {
		s.LowGoodput = 0
	}
	geoKey := s.Geo.Key()
	k := clientGeoAggKey{
		Source:   s.Source,
		Via:      s.Via,
		NodeID:   s.NodeID,
		StatsKey: s.StatsKey,
		LinkTag:  s.LinkTag,
		GeoKey:   geoKey,
		Colo:     s.Colo,
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.entries[k]
	if e == nil {
		if len(a.entries) >= a.maxEntries {
			a.dropped++
			a.truncated = true
			e = a.ensureOtherBucketLocked(s.Source, s.Via, s.NodeID, s.StatsKey, s.LastSeen)
			if e == nil {
				return
			}
		} else {
			e = &clientGeoAggEntry{
				sample:       s,
				extraClients: s.Clients,
			}
			a.entries[k] = e
			return
		}
	}
	if s.Clients > e.extraClients {
		e.extraClients = s.Clients
	}
	if s.BytesKnown {
		e.sample.BytesKnown = true
		e.sample.Up += s.Up
		e.sample.Down += s.Down
	}
	e.sample.Errors += s.Errors
	e.sample.LowGoodput += s.LowGoodput
	if s.LastSeen.After(e.sample.LastSeen) {
		e.sample.LastSeen = s.LastSeen
	}
}

func (a *clientGeoAggregator) Drain() (samples []contracts.ClientGeoSample, dropped int64, truncated bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.entries) == 0 && a.dropped == 0 && !a.truncated {
		return nil, 0, false
	}
	samples = make([]contracts.ClientGeoSample, 0, len(a.entries))
	for _, e := range a.entries {
		s := e.sample
		c := int64(len(e.clients))
		if e.extraClients > c {
			c = e.extraClients
		}
		s.Clients = c
		samples = append(samples, s)
	}
	dropped = a.dropped
	truncated = a.truncated
	// 立即清空并重建 map，确保空闲时零内存常驻。
	a.entries = map[clientGeoAggKey]*clientGeoAggEntry{}
	a.dropped = 0
	a.truncated = false
	return samples, dropped, truncated
}

// pendingClientGeoBuffer 保存中心不可达时等待重试上报的位置样本，硬上限 MaxClientGeoAggEntries。
// 超限时优先丢弃最旧样本并累加 dropped / truncated。
type pendingClientGeoBuffer struct {
	mu        sync.Mutex
	max       int
	batches   []contracts.ClientGeoBatch
	total     int
	dropped   int64
	truncated bool
}

func newPendingClientGeoBuffer(maxSamples int) *pendingClientGeoBuffer {
	if maxSamples <= 0 {
		maxSamples = contracts.MaxClientGeoAggEntries
	}
	return &pendingClientGeoBuffer{max: maxSamples}
}

func (p *pendingClientGeoBuffer) Push(b contracts.ClientGeoBatch) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(b.Samples) == 0 {
		return
	}
	if len(b.Samples) > p.max {
		excess := len(b.Samples) - p.max
		b.Samples = append([]contracts.ClientGeoSample(nil), b.Samples[excess:]...)
		b.Dropped += int64(excess)
		b.Truncated = true
		p.dropped += int64(excess)
		p.truncated = true
	}
	p.batches = append(p.batches, b)
	p.total += len(b.Samples)
	for p.total > p.max && len(p.batches) > 0 {
		oldest := p.batches[0]
		if len(oldest.Samples) <= p.total-p.max {
			p.batches = p.batches[1:]
			p.total -= len(oldest.Samples)
			p.dropped += int64(len(oldest.Samples))
			p.truncated = true
			continue
		}
		trim := p.total - p.max
		oldest.Samples = append([]contracts.ClientGeoSample(nil), oldest.Samples[trim:]...)
		oldest.Dropped += int64(trim)
		oldest.Truncated = true
		p.batches[0] = oldest
		p.total -= trim
		p.dropped += int64(trim)
		p.truncated = true
	}
}

func (p *pendingClientGeoBuffer) PopAll() (batches []contracts.ClientGeoBatch, dropped int64, truncated bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	batches = p.batches
	dropped = p.dropped
	truncated = p.truncated
	p.batches = nil
	p.total = 0
	p.dropped = 0
	p.truncated = false
	return batches, dropped, truncated
}

func (p *pendingClientGeoBuffer) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.total
}

// singboxPrevConnBinding 仅保存去重后的 HMAC 摘要，类型层面杜绝明文 IP 留堆。
type singboxPrevConnBinding struct {
	Start      string
	NodeID     int64
	ClientHash uint64
}

type singboxPrevConn struct {
	Up      int64
	Down    int64
	LastAt  time.Time
	Binding singboxPrevConnBinding
}

type singboxGeoCollector struct {
	mu       sync.Mutex
	prev     map[string]singboxPrevConn
	secret   string
	warm     bool
	evicted  int64
	maxConns int
}

func newSingboxGeoCollector() *singboxGeoCollector {
	return &singboxGeoCollector{
		prev:     map[string]singboxPrevConn{},
		maxConns: maxSingboxPrevConns,
	}
}

func (c *singboxGeoCollector) absorb(
	cfg contracts.GateConfig,
	plan contracts.ConnectionObserver,
	geoDB *gateGeoDB,
	liveAgg, batchAgg *clientGeoAggregator,
	conns []nativeConnection,
	now time.Time,
) (coverage []contracts.ClientGeoCoverage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prev == nil {
		c.prev = map[string]singboxPrevConn{}
	}
	if c.maxConns <= 0 {
		c.maxConns = maxSingboxPrevConns
	}
	if c.secret != plan.Secret {
		c.prev = map[string]singboxPrevConn{}
		c.secret = plan.Secret
		c.warm = false
	}

	// WireGuard 隧道内网源地址暂不支持定位，显式报告 unsupported_protocol。
	for _, in := range cfg.Inbounds {
		if in.Kernel == "sing-box" && strings.EqualFold(in.Protocol, "wireguard") {
			coverage = append(coverage, contracts.ClientGeoCoverage{
				Source: contracts.ClientGeoSourceSingBox,
				NodeID: in.ID,
				Status: contracts.ClientGeoCoverageUnsupportedProtocol,
				Reason: "WireGuard 隧道内网源地址暂不支持定位",
			})
		}
	}
	if geoDB != nil && !geoDB.Ready() {
		coverage = append(coverage, contracts.ClientGeoCoverage{
			Source: contracts.ClientGeoSourceSingBox,
			Status: contracts.ClientGeoCoverageDBUnready,
			Reason: "GeoIP 数据库尚未就绪",
		})
	}

	nativeNames := kernelconf.NativeInboundNames(cfg, "sing-box")
	internalKeys := map[int64]map[string]bool{}
	for _, cred := range cfg.Credentials {
		if cred.Internal && cred.StatsKey != "" {
			if internalKeys[cred.InboundID] == nil {
				internalKeys[cred.InboundID] = map[string]bool{}
			}
			internalKeys[cred.InboundID][cred.StatsKey] = true
		}
	}

	seen := make(map[string]bool, len(conns))
	for _, conn := range conns {
		if conn.ID == "" || len(conn.ID) > 256 || conn.Upload < 0 || conn.Download < 0 {
			continue
		}
		inboundName := conn.inboundName("sing-box")
		// ShadowTLS + SS2022 的回环内层入站跳过，避免双倍字节与 127.0.0.1 污染未知计数。
		if strings.HasSuffix(inboundName, "-ss") || kernelconf.IsSyntheticUoTInbound(0, inboundName) {
			continue
		}
		nodeID := nativeNames[inboundName]
		if nodeID <= 0 || kernelconf.IsSyntheticUoTInbound(nodeID, inboundName) {
			continue
		}
		statsKey := ""
		if conn.Metadata.InboundUser != "" {
			if internalKeys[nodeID][conn.Metadata.InboundUser] {
				continue
			}
			statsKey = conn.Metadata.InboundUser
		}
		// 栈内立即查库并计算 HMAC 摘要，之后不再引用 conn.Metadata.SourceIP。
		geo, clientHash, _ := geoDB.LookupAndHash(conn.Metadata.SourceIP)
		if clientHash == 0 {
			// 非法、私网或回环地址跳过。
			continue
		}
		binding := singboxPrevConnBinding{
			Start:      conn.Start,
			NodeID:     nodeID,
			ClientHash: clientHash,
		}
		seen[conn.ID] = true
		prior, hadPrior := c.prev[conn.ID]
		if !hadPrior && len(c.prev) >= c.maxConns {
			c.evictOldestLocked()
		}
		c.prev[conn.ID] = singboxPrevConn{
			Up:      conn.Upload,
			Down:    conn.Download,
			LastAt:  now,
			Binding: binding,
		}
		if !c.warm {
			continue
		}
		var deltaUp, deltaDown int64
		if hadPrior {
			if prior.Binding != binding || conn.Upload < prior.Up || conn.Download < prior.Down {
				// 绑定变更或计数回退视为新连接，重设基线。
				continue
			}
			deltaUp = conn.Upload - prior.Up
			deltaDown = conn.Download - prior.Down
		} else {
			deltaUp = conn.Upload
			deltaDown = conn.Download
		}
		if liveAgg != nil {
			liveAgg.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, nodeID, statsKey, "", geo, clientHash, true, deltaUp, deltaDown, 0, 0, "", now)
		}
		if batchAgg != nil {
			batchAgg.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, nodeID, statsKey, "", geo, clientHash, true, deltaUp, deltaDown, 0, 0, "", now)
		}
	}
	for id := range c.prev {
		if !seen[id] {
			delete(c.prev, id)
		}
	}
	c.warm = true
	return coverage
}

func (c *singboxGeoCollector) evictOldestLocked() {
	var oldestID string
	var oldestAt time.Time
	for id, v := range c.prev {
		if oldestID == "" || v.LastAt.Before(oldestAt) {
			oldestID = id
			oldestAt = v.LastAt
		}
	}
	if oldestID != "" {
		delete(c.prev, oldestID)
		c.evicted++
	}
}

type xrayGeoCollector struct {
	mu           sync.Mutex
	probe        xray.OnlineUsersProbeCache
	lastPoll     time.Time
	lastCounters map[string]Counter
	lastCoverage []contracts.ClientGeoCoverage
}

func driverHasStatsUserOnline(cfg contracts.GateConfig) bool {
	text := cfg.Drivers["xray"]
	if text == "" {
		return false
	}
	return strings.Contains(text, "statsUserOnline")
}

func (x *xrayGeoCollector) shouldPoll(now time.Time, live bool) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.lastPoll.IsZero() {
		return true
	}
	minGap := xrayRegularEvery
	if live {
		minGap = xrayLiveMinEvery
	}
	return now.Sub(x.lastPoll) >= minGap
}

func (x *xrayGeoCollector) collect(
	ctx context.Context,
	cfg contracts.GateConfig,
	pid int,
	geoDB *gateGeoDB,
	liveAgg, batchAgg *clientGeoAggregator,
	live bool,
	now time.Time,
	getClient statsClientFactory,
) []contracts.ClientGeoCoverage {
	port := cfg.Ports.XrayStats
	if _, used := cfg.Kernels["xray"]; !used || port <= 0 {
		return nil
	}
	if !driverHasStatsUserOnline(cfg) {
		cov := []contracts.ClientGeoCoverage{{
			Source: contracts.ClientGeoSourceXray,
			Status: contracts.ClientGeoCoverageUnsupportedKernel,
			Reason: "内核版本低于支持 statsUserOnline 的最小版本",
		}}
		x.mu.Lock()
		x.lastCoverage = cov
		x.mu.Unlock()
		return cov
	}
	if !x.shouldPoll(now, live) {
		x.mu.Lock()
		defer x.mu.Unlock()
		return append([]contracts.ClientGeoCoverage(nil), x.lastCoverage...)
	}
	if getClient == nil {
		getClient = xray.NewGRPCStatsClientWithEngineAndService
	}
	client, err := getClient(ctx, fmt.Sprintf("127.0.0.1:%d", port), "xray", "xray.app.stats.command.StatsService")
	if err != nil {
		return []contracts.ClientGeoCoverage{{
			Source: contracts.ClientGeoSourceXray,
			Status: contracts.ClientGeoCoverageUnavailable,
			Reason: "Xray stats 接口不可用",
		}}
	}

	x.mu.Lock()
	x.lastPoll = now
	x.probe.PruneExcept(pid)
	useFallback := x.probe.IsUnsupported(pid)
	x.mu.Unlock()

	credNode := map[string]int64{}
	for _, cred := range cfg.Credentials {
		if cred.Internal || cred.StatsKey == "" || !cred.InWindow(now) {
			continue
		}
		credNode[cred.StatsKey] = cred.InboundID
	}

	var onlineUsers []string
	if !useFallback {
		users, err := client.GetAllOnlineUsers(ctx)
		if errors.Is(err, xray.ErrUnimplemented) {
			x.mu.Lock()
			x.probe.MarkUnsupported(pid)
			x.mu.Unlock()
			useFallback = true
		} else if err == nil {
			for _, u := range users {
				if _, ok := credNode[u]; ok {
					onlineUsers = append(onlineUsers, u)
				}
			}
		} else {
			return []contracts.ClientGeoCoverage{{
				Source: contracts.ClientGeoSourceXray,
				Status: contracts.ClientGeoCoverageUnavailable,
				Reason: "查询在线用户失败",
			}}
		}
	}
	if useFallback {
		fctx, cancel := context.WithTimeout(ctx, xrayFallbackBudget)
		defer cancel()
		stats, err := client.QueryTrafficStats(fctx)
		if err != nil {
			return []contracts.ClientGeoCoverage{{
				Source: contracts.ClientGeoSourceXray,
				Status: contracts.ClientGeoCoverageUnavailable,
				Reason: "降级查询流量增量失败",
			}}
		}
		x.mu.Lock()
		prev := x.lastCounters
		next := make(map[string]Counter, len(stats))
		for _, st := range stats {
			if st.ScopeType != "client" {
				continue
			}
			if _, ok := credNode[st.ScopeKey]; !ok {
				continue
			}
			cur := Counter{Up: st.Uplink, Down: st.Downlink}
			next[st.ScopeKey] = cur
			if p, ok := prev[st.ScopeKey]; !ok || cur.Up > p.Up || cur.Down > p.Down {
				onlineUsers = append(onlineUsers, st.ScopeKey)
			}
		}
		x.lastCounters = next
		x.mu.Unlock()
	}

	for _, key := range onlineUsers {
		nodeID := credNode[key]
		if nodeID <= 0 {
			continue
		}
		ips, err := client.GetStatsOnlineIpList(ctx, key)
		if err != nil {
			continue
		}
		for _, rawIP := range ips {
			geo, clientHash, _ := geoDB.LookupAndHash(rawIP)
			if clientHash == 0 {
				continue
			}
			if liveAgg != nil {
				liveAgg.Record(contracts.ClientGeoSourceXray, contracts.ClientGeoViaDirect, nodeID, key, "", geo, clientHash, false, 0, 0, 0, 0, "", now)
			}
			if batchAgg != nil {
				batchAgg.Record(contracts.ClientGeoSourceXray, contracts.ClientGeoViaDirect, nodeID, key, "", geo, clientHash, false, 0, 0, 0, 0, "", now)
			}
		}
	}

	var cov []contracts.ClientGeoCoverage
	if geoDB != nil && !geoDB.Ready() {
		cov = append(cov, contracts.ClientGeoCoverage{
			Source: contracts.ClientGeoSourceXray,
			Status: contracts.ClientGeoCoverageDBUnready,
			Reason: "GeoIP 数据库尚未就绪",
		})
	} else {
		cov = append(cov, contracts.ClientGeoCoverage{
			Source: contracts.ClientGeoSourceXray,
			Status: contracts.ClientGeoCoverageSupported,
		})
	}
	x.mu.Lock()
	x.lastCoverage = cov
	x.mu.Unlock()
	return cov
}

func (a *Agent) initClientGeo() {
	a.clientGeoMu.Lock()
	defer a.clientGeoMu.Unlock()
	if a.clientGeoLive == nil {
		a.clientGeoLive = newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	}
	if a.clientGeoBatch == nil {
		a.clientGeoBatch = newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	}
	if a.pendingClientGeo == nil {
		a.pendingClientGeo = newPendingClientGeoBuffer(contracts.MaxClientGeoAggEntries)
	}
}

func (a *Agent) setClientGeoCoverage(cov []contracts.ClientGeoCoverage) {
	a.clientGeoMu.Lock()
	defer a.clientGeoMu.Unlock()
	byKey := map[string]contracts.ClientGeoCoverage{}
	for _, c := range a.clientGeoCoverage {
		byKey[fmt.Sprintf("%s:%d", c.Source, c.NodeID)] = c
	}
	for _, c := range cov {
		byKey[fmt.Sprintf("%s:%d", c.Source, c.NodeID)] = c
	}
	out := make([]contracts.ClientGeoCoverage, 0, len(byKey))
	for _, c := range byKey {
		out = append(out, c)
		if len(out) >= contracts.MaxClientGeoCoverageEntries {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].NodeID < out[j].NodeID
	})
	a.clientGeoCoverage = out
}

func (a *Agent) getClientGeoCoverage() []contracts.ClientGeoCoverage {
	a.clientGeoMu.Lock()
	defer a.clientGeoMu.Unlock()
	return append([]contracts.ClientGeoCoverage(nil), a.clientGeoCoverage...)
}

func (a *Agent) collectSingboxClientGeo(ctx context.Context, cfg contracts.GateConfig, round *nativeRound, now time.Time) {
	plan, ok := cfg.Observers["sing-box"]
	if !ok || plan.Port <= 0 || len(plan.Secret) < 32 {
		return
	}
	a.initClientGeo()
	if round == nil {
		round = &nativeRound{}
	}
	conns, err := round.connections(ctx, "sing-box", plan)
	if err != nil {
		a.setClientGeoCoverage([]contracts.ClientGeoCoverage{{
			Source: contracts.ClientGeoSourceSingBox,
			Status: contracts.ClientGeoCoverageUnavailable,
			Reason: "sing-box 连接 API 不可用",
		}})
		return
	}
	cov := a.singboxGeo.absorb(cfg, plan, a.ensureGeoDB(), a.clientGeoLive, a.clientGeoBatch, conns, now)
	a.setClientGeoCoverage(cov)
}

func (a *Agent) reportClientGeo(ctx context.Context) error {
	if a.isScout() || a.center == nil {
		return nil
	}
	a.initClientGeo()
	a.mu.Lock()
	var cfg contracts.GateConfig
	if a.st.Config != nil {
		cfg = *a.st.Config
	}
	pid := a.pids["xray"]
	a.mu.Unlock()

	now := time.Now().UTC()
	if cfg.Ports.XrayStats > 0 {
		cov := a.xrayGeo.collect(ctx, cfg, pid, a.ensureGeoDB(), a.clientGeoLive, a.clientGeoBatch, false, now, a.getStatsClient)
		if len(cov) > 0 {
			a.setClientGeoCoverage(cov)
		}
	}
	if a.helper != nil {
		var reply contracts.EdgeFrontClientGeoReply
		if err := a.helper.call(ctx, "POST", "/edgefront/client-geo/drain", nil, &reply); err == nil {
			for _, s := range reply.Samples {
				a.clientGeoBatch.MergeSample(s)
			}
			if reply.Dropped > 0 || reply.Truncated {
				a.clientGeoBatch.mu.Lock()
				a.clientGeoBatch.dropped += reply.Dropped
				a.clientGeoBatch.truncated = a.clientGeoBatch.truncated || reply.Truncated
				a.clientGeoBatch.mu.Unlock()
			}
			if !reply.DBReady {
				a.setClientGeoCoverage([]contracts.ClientGeoCoverage{{
					Source: contracts.ClientGeoSourceEdgeFront,
					Status: contracts.ClientGeoCoverageDBUnready,
					Reason: "GeoIP 数据库尚未就绪",
				}})
			}
		} else {
			log.Printf("operation=edgefront.client_geo.ipc mode=drain outcome=failed error_code=ipc_unavailable")
		}
	}

	samples, dropped, truncated := a.clientGeoBatch.Drain()
	pending, pDropped, pTruncated := a.pendingClientGeo.PopAll()
	dropped += pDropped
	truncated = truncated || pTruncated

	var toSend []contracts.ClientGeoBatch
	toSend = append(toSend, pending...)
	if len(samples) > 0 || dropped > 0 || truncated {
		batch := contracts.ClientGeoBatch{
			GateID:    a.cfg.GateID,
			SentAt:    now,
			WindowMS:  contracts.ClientGeoBatchWindowMS,
			Samples:   samples,
			Dropped:   dropped,
			Truncated: truncated,
			Coverage:  a.getClientGeoCoverage(),
		}
		toSend = append(toSend, batch)
	}
	if len(toSend) == 0 {
		return nil
	}
	var firstErr error
	for _, b := range toSend {
		if err := b.Validate(); err != nil {
			log.Printf("operation=geo.report.batch outcome=failed error_code=invalid_batch")
			continue
		}
		code, err := a.center.call(ctx, "POST", "/agent/client-geo", b, nil)
		if err != nil {
			if code == 0 || code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500 {
				a.pendingClientGeo.Push(b)
				if firstErr == nil {
					firstErr = errors.New("client_geo_batch_upload_failed")
				}
			} else {
				log.Printf("operation=geo.report.batch outcome=dropped status=%d error_code=%s samples=%d", code, centerErrorCode(err), len(b.Samples))
			}
		}
	}
	return firstErr
}

// applyLiveReportBudget 按计划 §5.7 执行确定性两级折叠与截断，确保：
// ClientGeo <= 256 KiB 且 <= 512 条，整帧 LiveReport <= 768 KiB。
func applyLiveReportBudget(rep *contracts.LiveReport) {
	if rep == nil || len(rep.ClientGeo) == 0 {
		return
	}
	if liveReportWithinBudget(rep) {
		return
	}
	rep.GeoTruncated = true
	// 一级折叠：按 (source, via, node_id, stats_key, link_tag, cc, asn) 合并。
	rep.ClientGeo = foldClientGeoLevel1(rep.ClientGeo)
	if liveReportWithinBudget(rep) {
		return
	}
	// 二级折叠：按 (source, via, node_id, cc) 合并（清空 asn/org/stats_key/link_tag）。
	rep.ClientGeo = foldClientGeoLevel2(rep.ClientGeo)
	if liveReportWithinBudget(rep) {
		return
	}
	// 最终按 Clients desc, Up+Down desc 截断。
	sort.SliceStable(rep.ClientGeo, func(i, j int) bool {
		if rep.ClientGeo[i].Clients != rep.ClientGeo[j].Clients {
			return rep.ClientGeo[i].Clients > rep.ClientGeo[j].Clients
		}
		return (rep.ClientGeo[i].Up + rep.ClientGeo[i].Down) > (rep.ClientGeo[j].Up + rep.ClientGeo[j].Down)
	})
	if len(rep.ClientGeo) > contracts.MaxClientGeoLiveSamples {
		rep.ClientGeo = rep.ClientGeo[:contracts.MaxClientGeoLiveSamples]
	}
	for len(rep.ClientGeo) > 0 && !liveReportWithinBudget(rep) {
		nextLen := len(rep.ClientGeo) / 2
		if nextLen == len(rep.ClientGeo) {
			nextLen = 0
		}
		rep.ClientGeo = rep.ClientGeo[:nextLen]
	}
}

func liveReportWithinBudget(rep *contracts.LiveReport) bool {
	if len(rep.ClientGeo) > contracts.MaxClientGeoLiveSamples {
		return false
	}
	geoBytes, err := json.Marshal(rep.ClientGeo)
	if err != nil || len(geoBytes) > contracts.MaxClientGeoLiveBytes {
		return false
	}
	totalBytes, err := json.Marshal(rep)
	if err != nil || len(totalBytes) > contracts.MaxLiveReportTotalBudget {
		return false
	}
	return true
}

func foldClientGeoLevel1(in []contracts.ClientGeoSample) []contracts.ClientGeoSample {
	type k1 struct {
		Source   string
		Via      string
		NodeID   int64
		StatsKey string
		LinkTag  string
		Country  string
		ASN      uint32
	}
	m := map[k1]*contracts.ClientGeoSample{}
	for _, s := range in {
		key := k1{s.Source, s.Via, s.NodeID, s.StatsKey, s.LinkTag, s.Geo.Country, s.Geo.ASN}
		cur := m[key]
		if cur == nil {
			cp := s
			cp.Geo = contracts.ClientGeoKey{Country: s.Geo.Country, ASN: s.Geo.ASN, Org: s.Geo.Org}
			m[key] = &cp
			continue
		}
		mergeFoldedSample(cur, s)
	}
	return mapValuesSamples(m)
}

func foldClientGeoLevel2(in []contracts.ClientGeoSample) []contracts.ClientGeoSample {
	type k2 struct {
		Source  string
		Via     string
		NodeID  int64
		Country string
	}
	m := map[k2]*contracts.ClientGeoSample{}
	for _, s := range in {
		key := k2{s.Source, s.Via, s.NodeID, s.Geo.Country}
		cur := m[key]
		if cur == nil {
			cp := s
			cp.StatsKey = ""
			cp.LinkTag = ""
			cp.Colo = ""
			cp.Geo = contracts.ClientGeoKey{Country: s.Geo.Country}
			m[key] = &cp
			continue
		}
		mergeFoldedSample(cur, s)
	}
	return mapValuesSamples(m)
}

func mergeFoldedSample(dst *contracts.ClientGeoSample, src contracts.ClientGeoSample) {
	// 不同地理桶通常是不同客户端，折叠时累加客户端数作为近似值。
	dst.Clients += src.Clients
	if src.BytesKnown {
		dst.BytesKnown = true
		dst.Up += src.Up
		dst.Down += src.Down
	}
	dst.Errors += src.Errors
	dst.LowGoodput += src.LowGoodput
	if src.LastSeen.After(dst.LastSeen) {
		dst.LastSeen = src.LastSeen
	}
}

func mapValuesSamples[K comparable](m map[K]*contracts.ClientGeoSample) []contracts.ClientGeoSample {
	out := make([]contracts.ClientGeoSample, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	return out
}

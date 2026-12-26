package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

// 链路页的实时数据：只在中心内存里（单个中心进程），不写数据库。
// 有人在看时才让 Gate 每 2 秒上报（live.start，期限 60 秒，看的人还在就每 30 秒续一次）；
// 中心按相邻两次计数算速率，每台 Gate 留最近 5 分钟，新打开页面先拿到这段历史。
// 计数回退（内核重启）或间隔异常时那一项算不出速率，页面显示「未知」，不当成 0。

const (
	liveKeep    = 150 // 2 秒一帧，约 5 分钟
	liveLease   = 60  // live.start 的期限（秒）
	liveRenew   = 30 * time.Second
	liveStale   = 10 * time.Second // 超过这么久没有新帧，页面显示「数据中断」
	liveMaxSpan = 30 * time.Second // 两帧间隔超过它不算速率
)

// liveFrame 是某台 Gate 一帧的速率（字节 / 秒）；没有的键表示这一项算不出来（未知）。
type liveFrame struct {
	At        time.Time           `json:"at"`
	Net       *liveRate           `json:"net,omitempty"`
	Keys      map[string]liveRate `json:"-"`
	Outbounds map[string]liveRate `json:"-"`
}

type liveRate struct {
	Up   float64 `json:"up"`
	Down float64 `json:"down"`
}

func (r liveRate) total() float64 { return r.Up + r.Down }

type liveGeoSample struct {
	source     string
	via        string
	nodeID     int
	statsKey   string
	linkTag    string
	geoKey     string
	geo        contracts.ClientGeoKey
	colo       string
	clients    int64
	bytesKnown bool
	rate       *float64
	rateSplit  string
	errors     int64
	lowGoodput int64
	lastSeen   time.Time
}

type liveGeoSourceSnapshot struct {
	samples   []liveGeoSample
	updatedAt time.Time
	ttl       time.Duration
}

type liveGeoCoverageEntry struct {
	cov       contracts.ClientGeoCoverage
	updatedAt time.Time
	ttl       time.Duration
}

func clientGeoLiveTTL(source string) time.Duration {
	if source == contracts.ClientGeoSourceXray {
		return 15 * time.Second // 采样间隔(>=5s) * 3，防止 2s 清空帧导致地图闪烁
	}
	return liveStale // sing-box / edgefront：10s
}

type liveGate struct {
	frames       []liveFrame
	last         *contracts.LiveReport
	geoBySource  map[string]liveGeoSourceSnapshot
	geoCoverage  map[string]liveGeoCoverageEntry
	started      time.Time // 上一次发 live.start 的时间
	requestError string
	requesting   bool
	actionID     int
}

type liveHub struct {
	mu     sync.Mutex
	gates  map[int]*liveGate
	notify chan struct{} // 有新帧时关闭并换一个新的，唤醒推送
}

func (h *liveHub) gate(id int) *liveGate {
	if h.gates == nil {
		h.gates = map[int]*liveGate{}
	}
	g := h.gates[id]
	if g == nil {
		g = &liveGate{}
		h.gates[id] = g
	}
	return g
}

// wait 返回下一次有新帧时会关闭的通道。
func (h *liveHub) wait() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.notify == nil {
		h.notify = make(chan struct{})
	}
	return h.notify
}

func rateOf(prev, cur contracts.MeterSample, secs float64) (liveRate, bool) {
	if cur.Up < prev.Up || cur.Down < prev.Down {
		return liveRate{}, false
	}
	return liveRate{Up: float64(cur.Up-prev.Up) / secs, Down: float64(cur.Down-prev.Down) / secs}, true
}

// ingest 收下一次上报，和上一次相比算出速率。
func (h *liveHub) ingest(gid int, rep contracts.LiveReport) {
	now := time.Now().UTC()
	h.ingestAt(gid, rep, now)
}

func (h *liveHub) ingestGeoLocked(g *liveGate, rep contracts.LiveReport, now time.Time) bool {
	changed := false
	if g.geoBySource == nil {
		g.geoBySource = map[string]liveGeoSourceSnapshot{}
	}
	if g.geoCoverage == nil {
		g.geoCoverage = map[string]liveGeoCoverageEntry{}
	}
	for src, snap := range g.geoBySource {
		if now.Sub(snap.updatedAt) >= snap.ttl {
			delete(g.geoBySource, src)
		}
	}
	for k, entry := range g.geoCoverage {
		if now.Sub(entry.updatedAt) >= entry.ttl {
			delete(g.geoCoverage, k)
		}
	}
	if len(rep.ClientGeo) > 0 {
		bySrc := map[string][]liveGeoSample{}
		for _, s := range rep.ClientGeo {
			var rate *float64
			split := "unsplit"
			if s.BytesKnown && rep.GeoWindowMS > 0 {
				v := float64(s.Up+s.Down) / (float64(rep.GeoWindowMS) / 1000.0)
				rate = &v
				split = "exact"
			}
			bySrc[s.Source] = append(bySrc[s.Source], liveGeoSample{
				source:     s.Source,
				via:        s.Via,
				nodeID:     int(s.NodeID),
				statsKey:   s.StatsKey,
				linkTag:    s.LinkTag,
				geoKey:     s.Geo.Key(),
				geo:        s.Geo,
				colo:       s.Colo,
				clients:    s.Clients,
				bytesKnown: s.BytesKnown,
				rate:       rate,
				rateSplit:  split,
				errors:     s.Errors,
				lowGoodput: s.LowGoodput,
				lastSeen:   s.LastSeen.UTC(),
			})
		}
		for src, list := range bySrc {
			g.geoBySource[src] = liveGeoSourceSnapshot{
				samples:   list,
				updatedAt: now,
				ttl:       clientGeoLiveTTL(src),
			}
		}
		changed = true
	}
	if len(rep.GeoCoverage) > 0 {
		for _, cov := range rep.GeoCoverage {
			key := cov.Source + ":" + itoa(int(cov.NodeID))
			g.geoCoverage[key] = liveGeoCoverageEntry{
				cov:       cov,
				updatedAt: now,
				ttl:       clientGeoLiveTTL(cov.Source),
			}
		}
		changed = true
	}
	return changed
}

func (h *liveHub) ingestAt(gid int, rep contracts.LiveReport, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gate(gid)
	// R-13：首帧 prev == nil 早退之前先更新按源带 TTL 的位置快照，不丢首帧且不进 150 帧历史切片。
	geoChanged := h.ingestGeoLocked(g, rep, now)
	prev := g.last
	g.last = &rep
	if prev == nil {
		if geoChanged {
			if h.notify != nil {
				close(h.notify)
			}
			h.notify = make(chan struct{})
		}
		return
	}
	secs := rep.At.Sub(prev.At).Seconds()
	if secs <= 0 || time.Duration(secs*float64(time.Second)) > liveMaxSpan {
		if geoChanged {
			if h.notify != nil {
				close(h.notify)
			}
			h.notify = make(chan struct{})
		}
		return
	}
	// 间隔按 Gate 的时钟算（两次上报之间一致），帧的时间用中心收到的时间（页面据此判断是否中断）。
	f := liveFrame{At: now, Keys: map[string]liveRate{}, Outbounds: map[string]liveRate{}}
	if rep.NetRx != nil && rep.NetTx != nil && prev.NetRx != nil && prev.NetTx != nil && *rep.NetRx >= *prev.NetRx && *rep.NetTx >= *prev.NetTx {
		f.Net = &liveRate{Up: float64(*rep.NetTx-*prev.NetTx) / secs, Down: float64(*rep.NetRx-*prev.NetRx) / secs}
	}
	index := func(list []contracts.MeterSample) map[string]contracts.MeterSample {
		m := make(map[string]contracts.MeterSample, len(list))
		for _, x := range list {
			m[x.StatsKey] = x
		}
		return m
	}
	rates := func(previous, current []contracts.MeterSample, out map[string]liveRate) {
		before := index(previous)
		for _, cur := range current {
			prev, found := before[cur.StatsKey]
			rate, valid := rateOf(prev, cur, secs)
			if found && valid {
				out[cur.StatsKey] = rate
			}
		}
	}
	rates(prev.Users, rep.Users, f.Keys)
	rates(prev.Outbounds, rep.Outbounds, f.Outbounds)
	g.frames = append(g.frames, f)
	if len(g.frames) > liveKeep {
		g.frames = g.frames[len(g.frames)-liveKeep:]
	}
	if h.notify != nil {
		close(h.notify)
	}
	h.notify = make(chan struct{})
}

// geoSnapshot 返回某台 Gate 当前所有未过期的实时位置样本与覆盖状态（不进历史帧切片）。
func (h *liveHub) geoSnapshot(gid int, now time.Time) ([]liveGeoSample, []contracts.ClientGeoCoverage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gates[gid]
	if g == nil {
		return nil, nil
	}
	var samples []liveGeoSample
	for src, snap := range g.geoBySource {
		if now.Sub(snap.updatedAt) >= snap.ttl {
			delete(g.geoBySource, src)
			continue
		}
		samples = append(samples, snap.samples...)
	}
	var coverage []contracts.ClientGeoCoverage
	for k, entry := range g.geoCoverage {
		if now.Sub(entry.updatedAt) >= entry.ttl {
			delete(g.geoCoverage, k)
			continue
		}
		coverage = append(coverage, entry.cov)
	}
	return samples, coverage
}

// frames 返回某台 Gate 在 since 之后的帧（since 为零时返回全部历史）。
func (h *liveHub) frames(gid int, since time.Time) []liveFrame {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gates[gid]
	if g == nil {
		return nil
	}
	var out []liveFrame
	for _, f := range g.frames {
		if f.At.After(since) {
			out = append(out, f)
		}
	}
	return out
}

type LiveGateState struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// ensureLive returns the state of every requested Gate and renews live.start only when due.
func (s *Server) ensureLive(ctx context.Context, gids []int) map[int]LiveGateState {
	out := make(map[int]LiveGateState, len(gids))
	if len(gids) == 0 {
		return out
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(gids...)).Select(gate.FieldID, gate.FieldStatus, gate.FieldLastSeenAt, gate.FieldVersion).All(ctx)
	if err != nil {
		for _, id := range gids {
			out[id] = LiveGateState{State: "error", Reason: "无法读取 VPS 状态：" + redact(err.Error())}
		}
		return out
	}
	for _, id := range gids {
		out[id] = LiveGateState{State: "offline", Reason: "VPS 已删除或尚未登记"}
	}
	for _, g := range gates {
		seen, err := s.effectiveGateSeenAt(ctx, g)
		if err != nil {
			out[g.ID] = LiveGateState{State: "error", Reason: "无法读取 VPS 心跳：" + redact(err.Error())}
			continue
		}
		if g.Status != gate.StatusActive || seen == nil || time.Since(*seen) >= 90*time.Second {
			out[g.ID] = LiveGateState{State: "offline", Reason: "VPS 未在线"}
			continue
		}
		state := s.ensureLiveGate(ctx, g.ID, g.Version)
		out[g.ID] = state
	}
	return out
}

func (s *Server) checkLiveGateCapability(ctx context.Context, id int, agentVersion string) (LiveGateState, bool) {
	caps, err := s.Store.Tasks.Capabilities(ctx, id)
	want := contracts.TaskSchemaVersion(contracts.ActionLiveStart)
	switch {
	case errors.Is(err, taskqueue.ErrNotFound):
		return LiveGateState{State: "unsupported", Reason: "VPS " + firstNonEmpty(agentVersion, "版本未知") + " 尚未上报任务能力"}, false
	case errors.Is(err, taskqueue.ErrInvalidCapabilities):
		return LiveGateState{State: "unsupported", Reason: "VPS 上报的任务能力文档无效"}, false
	case err != nil:
		return LiveGateState{State: "error", Reason: "无法读取任务能力：" + redact(err.Error())}, false
	case caps.Tasks[contracts.ActionLiveStart] != want:
		return LiveGateState{State: "unsupported", Reason: fmt.Sprintf("VPS %s 上报的 live.start 版本为 %d，需要版本 %d", caps.Version, caps.Tasks[contracts.ActionLiveStart], want)}, false
	default:
		return LiveGateState{}, true
	}
}

func (s *Server) ensureLiveGate(ctx context.Context, id int, agentVersion string) LiveGateState {
	// 能力检查优先于请求缓存窗口，避免 VPS 移除或降级 live.start 后仍返回旧的 error / requested。
	if st, ok := s.checkLiveGateCapability(ctx, id, agentVersion); !ok {
		if st.State == "unsupported" {
			s.live.mu.Lock()
			if g := s.live.gates[id]; g != nil && !g.requesting {
				g.started = time.Time{}
				g.requestError = ""
				g.actionID = 0
			}
			s.live.mu.Unlock()
		}
		return st
	}
	now := time.Now()
	s.live.mu.Lock()
	g := s.live.gate(id)
	fresh := len(g.frames) > 0 && now.Sub(g.frames[len(g.frames)-1].At) < liveStale
	if g.requesting || now.Sub(g.started) < liveRenew {
		failure, actionID := g.requestError, g.actionID
		s.live.mu.Unlock()
		if fresh {
			return LiveGateState{State: "receiving"}
		}
		if failure != "" {
			return LiveGateState{State: "error", Reason: failure}
		}
		if actionID > 0 {
			action, err := s.Store.Ent.GateAction.Get(ctx, actionID)
			switch {
			case err != nil:
				return LiveGateState{State: "error", Reason: "无法读取实时上报请求：" + redact(err.Error())}
			case action.Status == gateaction.StatusFailed || action.Status == gateaction.StatusExpired:
				return LiveGateState{State: "error", Reason: "实时上报请求未成功：" + firstNonEmpty(redact(action.Error), string(action.Status))}
			}
		}
		return LiveGateState{State: "requested", Reason: "实时上报已请求，等待可计算速率的样本"}
	}
	g.requesting = true
	s.live.mu.Unlock()
	defer func() {
		s.live.mu.Lock()
		g.requesting = false
		s.live.mu.Unlock()
	}()

	action, err := s.enqueueWorkerTask(ctx, id, contracts.ActionLiveStart, map[string]any{"seconds": liveLease}, time.Duration(liveLease)*time.Second)
	s.live.mu.Lock()
	g.started = time.Now()
	g.requestError = ""
	g.actionID = 0
	if err != nil {
		g.requestError = "请求实时上报失败：" + redact(err.Error())
	} else {
		g.actionID = action.ID
	}
	failure := g.requestError
	s.live.mu.Unlock()
	if fresh {
		return LiveGateState{State: "receiving"}
	}
	if failure != "" {
		return LiveGateState{State: "error", Reason: failure}
	}
	return LiveGateState{State: "requested", Reason: "实时上报已请求，等待可计算速率的样本"}
}

// agentLive 收 Gate 的实时上报。
func (s *Server) agentLive(c *gin.Context) {
	var rep contracts.LiveReport
	if !bind(c, &rep) {
		return
	}
	if rep.At.IsZero() || len(rep.Users) > 50000 || len(rep.Outbounds) > 5000 {
		failure(c, 400, "invalid_live_report")
		return
	}
	if rep.GeoWindowMS < 0 || rep.GeoWindowMS > contracts.MaxClientGeoWindowMS ||
		len(rep.ClientGeo) > contracts.MaxClientGeoLiveSamples ||
		len(rep.GeoCoverage) > contracts.MaxClientGeoCoverageEntries {
		failure(c, 400, "invalid_live_report")
		return
	}
	g := gateFrom(c)
	ctx := c.Request.Context()
	if len(rep.ClientGeo) > 0 || len(rep.GeoCoverage) > 0 {
		if g.Role == gate.RoleScout {
			failure(c, 403, "scout_cannot_report_client_geo")
			return
		}
		var geoErrCode string
		var geoErr error
		finishGeo := operationStage(ctx, "center.live.geo",
			"gate_id", g.ID,
			"samples", len(rep.ClientGeo),
			"truncated", rep.GeoTruncated,
			"error_code", stageValue(func() slog.Value { return slog.StringValue(geoErrCode) }),
		)
		validCov := make([]contracts.ClientGeoCoverage, 0, len(rep.GeoCoverage))
		for _, cov := range rep.GeoCoverage {
			if err := cov.Validate(); err != nil {
				geoErrCode = err.Error()
				geoErr = err
				break
			}
			validCov = append(validCov, cov)
		}
		if geoErr != nil {
			rep.GeoCoverage = nil
		} else {
			rep.GeoCoverage = validCov
		}
		if len(rep.ClientGeo) > 0 {
			valid, _, code := s.validateClientGeoSamples(ctx, g.ID, rep.ClientGeo, time.Now().UTC(), rep.GeoTruncated)
			if code != "" {
				geoErrCode = code
				geoErr = errors.New(code)
				rawCount := len(rep.ClientGeo)
				// 地理数据校验失败不拖垮基础实时速率链路：仅丢弃本帧位置部分，保留 Users/Outbounds/Net。
				rep.ClientGeo = nil
				rep.GeoCoverage = nil
				rep.GeoWindowMS = 0
				rep.GeoTruncated = false
				if code == "invalid_client_geo_key" {
					detail := traceDetail(c)
					detail["origin"] = "center.agentLive"
					detail["error_code"] = code
					detail["samples"] = rawCount
					_, saveErr := s.Store.Ent.Audit.Create().
						SetAction("client_geo.rejected").
						SetTarget(itoa(g.ID)).
						SetResult("failed").
						SetDetail(detail).
						Save(ctx)
					s.tasks.note("client-geo-reject-audit", saveErr)
				}
			} else {
				rep.ClientGeo = valid
			}
		}
		finishGeo(geoErr)
	}
	s.live.ingest(g.ID, rep)
	c.Status(204)
}

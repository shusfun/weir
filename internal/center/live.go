package center

import (
	"context"
	"errors"
	"fmt"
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

type liveGate struct {
	frames       []liveFrame
	last         *contracts.LiveReport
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
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gate(gid)
	prev := g.last
	g.last = &rep
	if prev == nil {
		return
	}
	secs := rep.At.Sub(prev.At).Seconds()
	if secs <= 0 || time.Duration(secs*float64(time.Second)) > liveMaxSpan {
		return
	}
	// 间隔按 Gate 的时钟算（两次上报之间一致），帧的时间用中心收到的时间（页面据此判断是否中断）。
	f := liveFrame{At: time.Now().UTC(), Keys: map[string]liveRate{}, Outbounds: map[string]liveRate{}}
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

func (s *Server) ensureLiveGate(ctx context.Context, id int, agentVersion string) LiveGateState {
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

	caps, err := s.Store.Tasks.Capabilities(ctx, id)
	want := contracts.TaskSchemaVersion(contracts.ActionLiveStart)
	switch {
	case errors.Is(err, taskqueue.ErrNotFound):
		return LiveGateState{State: "unsupported", Reason: "VPS " + firstNonEmpty(agentVersion, "版本未知") + " 尚未上报任务能力"}
	case errors.Is(err, taskqueue.ErrInvalidCapabilities):
		return LiveGateState{State: "unsupported", Reason: "VPS 上报的任务能力文档无效"}
	case err != nil:
		return LiveGateState{State: "error", Reason: "无法读取任务能力：" + redact(err.Error())}
	case caps.Tasks[contracts.ActionLiveStart] != want:
		return LiveGateState{State: "unsupported", Reason: fmt.Sprintf("VPS %s 上报的 live.start 版本为 %d，需要版本 %d", caps.Version, caps.Tasks[contracts.ActionLiveStart], want)}
	}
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
	s.live.ingest(gateFrom(c).ID, rep)
	c.Status(204)
}

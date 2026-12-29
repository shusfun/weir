package center

import (
	"math"
	"sync"
	"time"
)

type classifiedRev struct {
	rev        int64
	kind       string
	observable bool
}

// restartWindowState 仅驻留内存，按分钟桶保存每台 Gate 近 60 分钟的最低活跃连接数，
// 并缓存各 Gate 当前版本的分类结果与是否存在 hold。
// 中心重启后历史丢失 → 阈值未知 → 只按 max_wait_minutes 时限下发，这是可接受的取舍。
type restartWindowState struct {
	mu         sync.Mutex
	gates      map[int]*gateActiveConns
	classified map[int]classifiedRev
	held       map[int]bool
}

type activeConnSlot struct {
	start time.Time
	min   int
}

type gateActiveConns struct {
	mu              sync.Mutex
	current         *int
	observedAt      time.Time
	firstObservedAt time.Time
	buckets         []activeConnSlot
}

func (s *Server) restartWindows() *restartWindowState {
	return &s.restartWindow
}

func (st *restartWindowState) hasHold(gid int) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.held[gid]
}

func (st *restartWindowState) setHold(gid int, held bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !held {
		delete(st.held, gid)
		return
	}
	if st.held == nil {
		st.held = map[int]bool{}
	}
	st.held[gid] = true
}

func (st *restartWindowState) cachedClassification(gid int, rev int64) (string, bool, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	entry, ok := st.classified[gid]
	if !ok || entry.rev != rev {
		return "", false, false
	}
	return entry.kind, entry.observable, true
}

func (st *restartWindowState) setClassified(gid int, rev int64, kind string, observable bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.classified == nil {
		st.classified = map[int]classifiedRev{}
	}
	st.classified[gid] = classifiedRev{rev: rev, kind: kind, observable: observable}
}

func (st *restartWindowState) clearClassified(gid int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.classified, gid)
}

func (st *restartWindowState) forget(gid int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.gates, gid)
	delete(st.classified, gid)
	delete(st.held, gid)
}

func (st *restartWindowState) gate(gid int) *gateActiveConns {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.gates == nil {
		st.gates = map[int]*gateActiveConns{}
	}
	g := st.gates[gid]
	if g == nil {
		g = &gateActiveConns{}
		st.gates[gid] = g
	}
	return g
}

func validActiveConnections(conns map[string]*int) bool {
	if len(conns) > 8 {
		return false
	}
	for name, count := range conns {
		if name != "xray" && name != "sing-box" {
			return false
		}
		if count != nil && (*count < 0 || *count > maxExitConnCount) {
			return false
		}
	}
	return true
}

func (s *Server) recordActiveConnections(gid int, conns map[string]*int, now time.Time) {
	now = now.UTC()
	g := s.restartWindows().gate(gid)
	g.mu.Lock()
	defer g.mu.Unlock()

	start := now.Truncate(activeConnBucket)
	oldest := start.Add(-(activeConnBuckets - 1) * activeConnBucket)
	keep := g.buckets[:0]
	for _, b := range g.buckets {
		if !b.start.Before(oldest) && !b.start.After(start) {
			keep = append(keep, b)
		}
	}
	g.buckets = keep
	// 历史桶全部过期（长时间没有有效样本）等同重新开始观测，要重新攒满 60 分钟才有最低水位。
	if len(g.buckets) == 0 {
		g.firstObservedAt = time.Time{}
	}

	// 空映射或任一内核为 nil 均视为该样本未知：清掉当前值且不入桶。
	if len(conns) == 0 {
		g.current = nil
		g.observedAt = now
		return
	}
	total := 0
	for _, v := range conns {
		if v == nil || *v < 0 || *v > math.MaxInt-total {
			g.current = nil
			g.observedAt = now
			return
		}
		total += *v
	}
	g.current = &total
	g.observedAt = now
	if g.firstObservedAt.IsZero() {
		g.firstObservedAt = now
	}
	if n := len(g.buckets); n > 0 && g.buckets[n-1].start.Equal(start) {
		if total < g.buckets[n-1].min {
			g.buckets[n-1].min = total
		}
		return
	}
	g.buckets = append(g.buckets, activeConnSlot{start: start, min: total})
}

func (s *Server) activeConnSnapshot(gid int, now time.Time) (current *int, minLastHour *int) {
	now = now.UTC()
	st := s.restartWindows()
	st.mu.Lock()
	g := st.gates[gid]
	st.mu.Unlock()
	if g == nil {
		return nil, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.current != nil && !g.observedAt.IsZero() && now.Sub(g.observedAt) <= activeConnMaxAge {
		v := *g.current
		current = &v
	}
	if g.firstObservedAt.IsZero() || now.Sub(g.firstObservedAt) < activeConnBuckets*activeConnBucket {
		return current, nil
	}
	start := now.Truncate(activeConnBucket)
	oldest := start.Add(-(activeConnBuckets - 1) * activeConnBucket)
	for _, b := range g.buckets {
		if b.start.Before(oldest) || b.start.After(start) {
			continue
		}
		if minLastHour == nil || b.min < *minLastHour {
			v := b.min
			minLastHour = &v
		}
	}
	return current, minLastHour
}

func optIntValue(v *int) any {
	if v == nil {
		return "unknown"
	}
	return *v
}

func resolveRestartThreshold(settings restartWindowSettings, minLastHour *int) *int {
	if settings.Threshold != nil {
		v := *settings.Threshold
		return &v
	}
	if minLastHour == nil {
		return nil
	}
	v := *minLastHour
	return &v
}

package center

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/packages/contracts"
)

// Exit connection histograms arrive with every heartbeat (30s) but change far
// less often. Memory absorbs the stream; KV keeps the latest histogram only to
// survive a center restart, written when it changed and at most every 30s.
const (
	exitConnKVPrefix     = "gate-exit-conns:"
	exitConnKVTTL        = 2 * time.Hour
	exitConnPersistEvery = 30 * time.Second
	exitDemandBucket     = 5 * time.Minute
	exitDemandBuckets    = 12 // one hour
	maxExitConnCount     = 1 << 20
)

type exitConnObserver struct {
	mu    sync.Mutex
	gates map[int]*exitConnGate
}

type exitConnGate struct {
	mu sync.Mutex
	// current is the last histogram received; nil means unknown.
	current   []contracts.ExitConnStat
	persisted []contracts.ExitConnStat
	durable   bool // persisted reflects what KV holds
	writtenAt time.Time
	buckets   []exitDemandSlot
}

// exitDemandSlot is the peak live demand (active TCP + UDP) per exit within one
// 5-minute bucket. Idle TCP is excluded: it is reclaimable, not demand.
type exitDemandSlot struct {
	start time.Time
	peak  map[string]int
}

func validExitConnStats(stats []contracts.ExitConnStat) bool {
	if len(stats) > contracts.MaxExitConnStats {
		return false
	}
	seen := map[string]bool{}
	for _, st := range stats {
		if st.OutboundTag == "" || len(st.OutboundTag) > 128 || seen[st.OutboundTag] ||
			st.ActiveTCP < 0 || st.IdleTCP < 0 || st.UDP < 0 || st.ReapedTotal < 0 ||
			st.ActiveTCP > maxExitConnCount || st.IdleTCP > maxExitConnCount || st.UDP > maxExitConnCount {
			return false
		}
		seen[st.OutboundTag] = true
	}
	return true
}

func (o *exitConnObserver) gate(gid int) *exitConnGate {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.gates == nil {
		o.gates = map[int]*exitConnGate{}
	}
	g := o.gates[gid]
	if g == nil {
		g = &exitConnGate{}
		o.gates[gid] = g
	}
	return g
}

// absorbExitConnections takes a validated heartbeat histogram. Persistence
// failures are logged and retried on the next heartbeat; they never fail it.
func (s *Server) absorbExitConnections(ctx context.Context, gid int, stats []contracts.ExitConnStat, now time.Time) {
	stats = slices.Clone(stats)
	slices.SortFunc(stats, func(a, b contracts.ExitConnStat) int {
		switch {
		case a.OutboundTag < b.OutboundTag:
			return -1
		case a.OutboundTag > b.OutboundTag:
			return 1
		}
		return 0
	})
	if len(stats) == 0 {
		stats = nil
	}
	g := s.exitConns.gate(gid)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.current = stats
	g.noteDemand(stats, now)
	if slices.Equal(stats, g.persisted) && (g.durable || stats == nil) {
		return
	}
	if g.durable && now.Sub(g.writtenAt) < exitConnPersistEvery {
		return
	}
	key := exitConnKVPrefix + itoa(gid)
	var err error
	if stats == nil {
		err = s.Store.KV.Del(ctx, key)
	} else {
		var raw []byte
		if raw, err = json.Marshal(stats); err == nil {
			err = s.Store.KV.Set(ctx, key, string(raw), exitConnKVTTL)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "exit connection histogram not persisted", "operation", "gate.exit_connections.persist", "gate_id", gid, "error", err)
		return
	}
	g.persisted, g.durable, g.writtenAt = stats, true, now
}

func (g *exitConnGate) noteDemand(stats []contracts.ExitConnStat, now time.Time) {
	start := now.Truncate(exitDemandBucket)
	oldest := start.Add(-(exitDemandBuckets - 1) * exitDemandBucket)
	keep := g.buckets[:0]
	for _, b := range g.buckets {
		if !b.start.Before(oldest) && !b.start.After(start) {
			keep = append(keep, b)
		}
	}
	g.buckets = keep
	if stats == nil {
		return
	}
	if n := len(g.buckets); n == 0 || !g.buckets[n-1].start.Equal(start) {
		g.buckets = append(g.buckets, exitDemandSlot{start: start, peak: map[string]int{}})
	}
	slot := g.buckets[len(g.buckets)-1]
	for _, st := range stats {
		if demand := st.ActiveTCP + st.UDP; demand > slot.peak[st.OutboundTag] {
			slot.peak[st.OutboundTag] = demand
		}
	}
}

// gateExitConnStats returns the latest histogram of one Gate, nil when unknown.
func (s *Server) gateExitConnStats(ctx context.Context, gid int) []contracts.ExitConnStat {
	s.exitConns.mu.Lock()
	g := s.exitConns.gates[gid]
	s.exitConns.mu.Unlock()
	if g != nil {
		g.mu.Lock()
		defer g.mu.Unlock()
		return slices.Clone(g.current)
	}
	raw, ok, err := s.Store.KV.Get(ctx, exitConnKVPrefix+itoa(gid))
	if err != nil {
		slog.WarnContext(ctx, "exit connection histogram unreadable", "operation", "gate.exit_connections.read", "gate_id", gid, "error", err)
		return nil
	}
	if !ok {
		return nil
	}
	var stats []contracts.ExitConnStat
	if err := json.Unmarshal([]byte(raw), &stats); err != nil { // json-err-tolerated: treat corrupt exit connection histogram as unavailable (nil)
		slog.WarnContext(ctx, "exit connection histogram decode failed", "operation", "gate.exit_connections.read", "gate_id", gid, "error", sanitizeReasonError(err))
		return nil
	}
	if !validExitConnStats(stats) || len(stats) == 0 {
		return nil
	}
	return stats
}

// exitRecentDemandByGate returns, per Gate, the peak live connection demand
// (active TCP + UDP) on one exit over the last hour. Gates without samples for
// the exit are absent rather than zero.
func (s *Server) exitRecentDemandByGate(exitTag string) map[int]int {
	return s.exitRecentDemandAt(exitTag, time.Now())
}

func (s *Server) exitRecentDemandAt(exitTag string, now time.Time) map[int]int {
	s.exitConns.mu.Lock()
	gates := make(map[int]*exitConnGate, len(s.exitConns.gates))
	for gid, g := range s.exitConns.gates {
		gates[gid] = g
	}
	s.exitConns.mu.Unlock()
	start := now.Truncate(exitDemandBucket)
	oldest := start.Add(-(exitDemandBuckets - 1) * exitDemandBucket)
	result := map[int]int{}
	for gid, g := range gates {
		g.mu.Lock()
		for _, b := range g.buckets {
			if b.start.Before(oldest) || b.start.After(start) {
				continue
			}
			if v, ok := b.peak[exitTag]; ok && v >= result[gid] {
				result[gid] = v
			}
		}
		g.mu.Unlock()
	}
	return result
}

// compileConnectionReaper enables idle TCP reclaim on Gates whose sing-box
// carries at least one chained exit and already hosts the loopback Clash API.
func compileConnectionReaper(cfg *contracts.GateConfig) {
	cfg.ConnectionReaper = nil
	if _, ok := cfg.Observers["sing-box"]; !ok || !singboxCarriesChainedExit(*cfg) {
		return
	}
	plan := contracts.DefaultConnectionReaperPlan()
	cfg.ConnectionReaper = &plan
}

func singboxCarriesChainedExit(cfg contracts.GateConfig) bool {
	if _, ok := cfg.Kernels["sing-box"]; !ok {
		return false
	}
	referenced := kernelconf.ReferencedOutboundTags(cfg, "sing-box")
	for _, o := range cfg.Outbounds {
		if referenced[o.Tag] && contracts.ChainedOutbound(o) {
			return true
		}
	}
	byTag := map[string]contracts.Outbound{}
	for _, o := range cfg.Outbounds {
		byTag[o.Tag] = o
	}
	for _, b := range cfg.Bridges {
		if b.Kernel == "sing-box" && contracts.ChainedOutbound(byTag[b.OutboundTag]) {
			return true
		}
	}
	return false
}

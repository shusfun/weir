package gate

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/internal/releasefiles"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	// maxTrackedReaperConns bounds per-connection idle state. Connections past the
	// cap stay untracked (never idle, never closed) instead of displacing tracked
	// ones: displacement would reset idle timers and make idle detection impossible.
	maxTrackedReaperConns = 4096
	// maxReapPerRound bounds loopback DELETE calls per meter round; the remainder
	// is handled ten seconds later.
	maxReapPerRound = 64
)

type trackedConn struct {
	outbound     string
	lastBytes    int64
	lastActiveAt time.Time
}

// connReaper observes sing-box chained exits through the Clash API snapshot and
// closes idle TCP above the soft watermark. All state is memory-only: a restart
// starts every connection as freshly active, which can only delay eviction.
type connReaper struct {
	mu      sync.Mutex
	tracked map[string]*trackedConn
	reaped  map[string]int64
	stats   []contracts.ExitConnStat
	// closeConn is replaced in tests; nil uses the loopback Clash API.
	closeConn func(ctx context.Context, plan contracts.ConnectionObserver, id string) error
}

// singboxChainOutbounds maps native sing-box outbound tags to the GateConfig
// exit tag they carry. Group members and the urltest group itself map to the
// group's exit; a bridge target hosted for Xray maps to the bridged exit.
func singboxChainOutbounds(cfg contracts.GateConfig) map[string]string {
	result := map[string]string{}
	expanded, err := kernelconf.ExpandedOutbounds(cfg)
	if err != nil {
		return result
	}
	referenced := kernelconf.ReferencedOutboundTags(cfg, "sing-box")
	parent := map[string]string{}
	chained := map[string]bool{}
	for _, o := range cfg.Outbounds {
		chained[o.Tag] = contracts.ChainedOutbound(o)
		parent[o.Tag] = o.Tag
		if o.Protocol == "group" {
			// Same deterministic member tags as kernelconf.expandGroups.
			for i, m := range o.Members {
				tag := fmt.Sprintf("%s-m%d", o.Tag, i+1)
				parent[tag], chained[tag] = o.Tag, contracts.ChainedOutbound(m)
			}
		}
	}
	for _, o := range expanded {
		exit, ok := parent[o.Tag]
		if !ok || !chained[exit] || !chained[o.Tag] && o.Tag != exit || referenced != nil && !referenced[o.Tag] {
			continue
		}
		result[model.GeneratedOutboundTag(model.CoreSingbox, o.ID, o.Tag)] = exit
	}
	for i, b := range cfg.Bridges {
		if b.Kernel == "sing-box" && chained[b.OutboundTag] {
			result[fmt.Sprintf("weir-bridge-%d-target", i+1)] = b.OutboundTag
		}
	}
	return result
}

// exitOf returns the first known chained exit on the connection's path.
func exitOf(c nativeConnection, tags map[string]string) string {
	for _, tag := range c.Chains {
		if exit, ok := tags[tag]; ok {
			return exit
		}
	}
	return ""
}

func (r *connReaper) snapshot() []contracts.ExitConnStat {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contracts.ExitConnStat(nil), r.stats...)
}

// reset forgets all state when the plan is gone or invalid.
func (r *connReaper) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tracked, r.reaped, r.stats = nil, nil, nil
}

// unknown drops the published histogram after a failed read, so the center shows
// unknown instead of a stale count. Idle timers survive a transient failure.
func (r *connReaper) unknown() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats = nil
}

type reapVictim struct {
	id, exit string
	idle     time.Duration
}

// observe absorbs one snapshot, closes eligible idle TCP and publishes the histogram.
func (r *connReaper) observe(ctx context.Context, cfg contracts.GateConfig, connections []nativeConnection, now time.Time) {
	plan := cfg.ConnectionReaper
	observer, ok := cfg.Observers["sing-box"]
	if plan == nil || !ok {
		r.reset()
		return
	}
	if err := plan.Validate(); err != nil {
		r.reset()
		log.Printf("operation=gate.connections.reap outcome=failed reason=invalid_plan error=%q", err.Error())
		return
	}
	tags := singboxChainOutbounds(cfg)
	idleAfter := time.Duration(plan.IdleSec) * time.Second

	r.mu.Lock()
	if r.tracked == nil {
		r.tracked = map[string]*trackedConn{}
	}
	if r.reaped == nil {
		r.reaped = map[string]int64{}
	}
	present := make(map[string]bool, len(connections))
	for _, c := range connections {
		present[c.ID] = true
	}
	// Closed or vanished connections leave the table before new ones claim slots.
	for id := range r.tracked {
		if !present[id] {
			delete(r.tracked, id)
		}
	}
	counts := map[string]*contracts.ExitConnStat{}
	for _, exit := range tags {
		if counts[exit] == nil {
			counts[exit] = &contracts.ExitConnStat{OutboundTag: exit}
		}
	}
	var candidates []reapVictim
	for _, c := range connections {
		exit := exitOf(c, tags)
		if exit == "" || c.ID == "" || len(c.ID) > 256 || c.Upload < 0 || c.Download < 0 || c.Upload > math.MaxInt64-c.Download {
			continue
		}
		switch {
		case strings.EqualFold(c.Metadata.Network, "udp"):
			counts[exit].UDP++
			continue
		case !strings.EqualFold(c.Metadata.Network, "tcp"):
			continue
		}
		bytes := c.Upload + c.Download
		t := r.tracked[c.ID]
		if t == nil || t.outbound != exit {
			if t != nil || len(r.tracked) < maxTrackedReaperConns {
				r.tracked[c.ID] = &trackedConn{outbound: exit, lastBytes: bytes, lastActiveAt: now}
			}
			counts[exit].ActiveTCP++
			continue
		}
		if bytes != t.lastBytes {
			t.lastBytes, t.lastActiveAt = bytes, now
		}
		if idle := now.Sub(t.lastActiveAt); idle >= idleAfter {
			counts[exit].IdleTCP++
			candidates = append(candidates, reapVictim{c.ID, exit, idle})
		} else {
			counts[exit].ActiveTCP++
		}
	}
	for exit := range r.reaped {
		if counts[exit] == nil {
			delete(r.reaped, exit)
		}
	}
	// Longest idle first; ID breaks ties so eviction is deterministic.
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].idle != candidates[j].idle {
			return candidates[i].idle > candidates[j].idle
		}
		return candidates[i].id < candidates[j].id
	})
	excess := map[string]int{}
	for exit, st := range counts {
		if total := st.ActiveTCP + st.IdleTCP + st.UDP; total > plan.Watermark(exit) {
			excess[exit] = total - plan.Watermark(exit)
		}
	}
	var victims []reapVictim
	if plan.Enabled {
		for _, v := range candidates {
			if len(victims) >= maxReapPerRound {
				break
			}
			if excess[v.exit] > 0 {
				excess[v.exit]--
				victims = append(victims, v)
			}
		}
	}
	closeConn := r.closeConn
	r.mu.Unlock()

	if closeConn == nil {
		closeConn = closeNativeConnection
	}
	closed := 0
	var failure error
	for _, v := range victims {
		if err := closeConn(ctx, observer, v.id); err != nil {
			failure = err
			continue
		}
		closed++
		r.mu.Lock()
		delete(r.tracked, v.id)
		counts[v.exit].IdleTCP--
		r.reaped[v.exit]++
		r.mu.Unlock()
	}

	r.mu.Lock()
	stats := make([]contracts.ExitConnStat, 0, len(counts))
	for exit, st := range counts {
		st.ReapedTotal = r.reaped[exit]
		stats = append(stats, *st)
	}
	sort.Slice(stats, func(i, j int) bool { return stats[i].OutboundTag < stats[j].OutboundTag })
	if len(stats) > contracts.MaxExitConnStats {
		stats = stats[:contracts.MaxExitConnStats]
	}
	if len(stats) == 0 {
		stats = nil
	}
	r.stats = stats
	r.mu.Unlock()
	if len(victims) > 0 {
		outcome, reason := "succeeded", ""
		if failure != nil {
			outcome, reason = "partial", failure.Error()
		}
		log.Printf("operation=gate.connections.reap trace=%s outcome=%s reason=%s planned=%d closed=%d code.file.path=internal/gate/conn_reaper.go service.version=%s", releasefiles.Trace(ctx), outcome, reason, len(victims), closed, buildinfo.Version)
	}
}

// closeNativeConnection asks sing-box to close one connection. The Clash API
// answers 204; redirects are never followed.
func closeNativeConnection(ctx context.Context, plan contracts.ConnectionObserver, id string) error {
	if plan.Port < 1 || plan.Port > 65535 || len(plan.Secret) < 32 || id == "" || len(id) > 256 {
		return errors.New("observer_configuration_invalid")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, "http://127.0.0.1:"+strconv.Itoa(plan.Port)+"/connections/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+plan.Secret)
	resp, err := nativeObservationHTTP.Do(req)
	if err != nil {
		return errors.New("native_api_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return errors.New("native_api_rejected")
	}
	return nil
}

// reapConnections runs the reaper on this round's sing-box snapshot. It holds
// no Agent lock: DELETE calls must not stall heartbeats or state saves.
func (a *Agent) reapConnections(ctx context.Context, cfg contracts.GateConfig, round *nativeRound, now time.Time) {
	plan, ok := cfg.Observers["sing-box"]
	if cfg.ConnectionReaper == nil || !ok {
		a.reaper.reset()
		return
	}
	connections, err := round.connections(ctx, "sing-box", plan)
	if err != nil {
		a.reaper.unknown()
		log.Printf("operation=gate.connections.observe trace=%s outcome=failed reason=%s code.file.path=internal/gate/conn_reaper.go", releasefiles.Trace(ctx), err.Error())
		return
	}
	a.reaper.observe(ctx, cfg, connections, now)
}

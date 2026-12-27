package center

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/packages/contracts"
)

// countingKV counts writes to exit connection keys only; other heartbeat
// bookkeeping has its own budget and tests.
type countingKV struct {
	store.KV
	writes atomic.Int64
}

func (k *countingKV) note(keys ...string) {
	for _, key := range keys {
		if strings.HasPrefix(key, exitConnKVPrefix) {
			k.writes.Add(1)
		}
	}
}

func (k *countingKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	k.note(key)
	return k.KV.Set(ctx, key, value, ttl)
}

func (k *countingKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	k.note(key)
	return k.KV.SetNX(ctx, key, value, ttl)
}

func (k *countingKV) Del(ctx context.Context, keys ...string) error {
	k.note(keys...)
	return k.KV.Del(ctx, keys...)
}

func exitConnLight(t *testing.T, stats []contracts.ExitConnStat) contracts.Heartbeat {
	t.Helper()
	full := contracts.Heartbeat{Protocol: 2, Full: true, Version: "test", Arch: "amd64", Hostname: "host"}
	digest, err := contracts.HeartbeatDigest(full)
	if err != nil {
		t.Fatal(err)
	}
	return contracts.Heartbeat{Protocol: 2, Digest: digest, ExitConnections: stats}
}

func TestExitConnObsIdleHeartbeatsWriteNothing(t *testing.T) {
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	kv := &countingKV{KV: s.Store.KV}
	s.Store.KV = kv
	full := contracts.Heartbeat{Protocol: 2, Full: true, Version: "test", Arch: "amd64", Hostname: "host"}
	full.Digest, _ = contracts.HeartbeatDigest(full)
	if code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", full); code != 200 {
		t.Fatalf("full heartbeat: %d %s", code, body)
	}
	for range 50 {
		if code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", exitConnLight(t, nil)); code != 200 {
			t.Fatalf("empty heartbeat: %d %s", code, body)
		}
	}
	if kv.writes.Load() != 0 {
		t.Fatalf("empty histogram wrote KV %d times", kv.writes.Load())
	}
	stats := []contracts.ExitConnStat{{OutboundTag: "exit-a", ActiveTCP: 4, IdleTCP: 2, UDP: 1, ReapedTotal: 3}}
	if code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", exitConnLight(t, stats)); code != 200 {
		t.Fatalf("histogram heartbeat: %d %s", code, body)
	}
	if kv.writes.Load() != 1 {
		t.Fatalf("first histogram writes = %d, want 1", kv.writes.Load())
	}
	kv.writes.Store(0)
	for range 50 {
		if code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", exitConnLight(t, stats)); code != 200 {
			t.Fatalf("unchanged heartbeat: %d %s", code, body)
		}
	}
	if kv.writes.Load() != 0 {
		t.Fatalf("unchanged histogram wrote KV %d times", kv.writes.Load())
	}
	got := s.gateExitConnStats(t.Context(), int(g.id))
	if len(got) != 1 || got[0] != stats[0] {
		t.Fatalf("stored histogram: %+v", got)
	}
	// Memory lost (center restart): the durable copy still answers.
	s.exitConns = exitConnObserver{}
	if got = s.gateExitConnStats(t.Context(), int(g.id)); len(got) != 1 || got[0] != stats[0] {
		t.Fatalf("restart histogram: %+v", got)
	}
	bad := exitConnLight(t, []contracts.ExitConnStat{{OutboundTag: "", ActiveTCP: -1}})
	if code, _ := g.call("POST", "/api/v1/agent/heartbeat/v2", bad); code != 400 {
		t.Fatalf("invalid histogram accepted: %d", code)
	}
}

func TestExitConnObsChangesAreThrottled(t *testing.T) {
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	kv := &countingKV{KV: s.Store.KV}
	s.Store.KV = kv
	gid := int(g.id)
	now := time.Unix(1_800_000_000, 0)
	at := func(d time.Duration, active int) {
		s.absorbExitConnections(t.Context(), gid, []contracts.ExitConnStat{{OutboundTag: "exit-a", ActiveTCP: active}}, now.Add(d))
	}
	at(0, 1)
	at(10*time.Second, 2)
	at(20*time.Second, 3)
	if kv.writes.Load() != 1 {
		t.Fatalf("writes within throttle = %d, want 1", kv.writes.Load())
	}
	at(31*time.Second, 3) // unchanged but not yet durable: flushed once the throttle passes
	at(41*time.Second, 3)
	if kv.writes.Load() != 2 {
		t.Fatalf("pending change flushed %d times, want 2 total", kv.writes.Load())
	}
	if got := s.gateExitConnStats(t.Context(), gid); len(got) != 1 || got[0].ActiveTCP != 3 {
		t.Fatalf("latest histogram: %+v", got)
	}
	s.absorbExitConnections(t.Context(), gid, nil, now.Add(80*time.Second))
	if got := s.gateExitConnStats(t.Context(), gid); got != nil {
		t.Fatalf("unknown histogram reported as %+v", got)
	}
	s.exitConns = exitConnObserver{}
	if got := s.gateExitConnStats(t.Context(), gid); got != nil {
		t.Fatalf("cleared histogram survived restart: %+v", got)
	}
}

func TestExitConnObsDigestIgnoresHistogram(t *testing.T) {
	h := contracts.Heartbeat{Version: "v", Arch: "amd64", Hostname: "h"}
	base, err := contracts.HeartbeatDigest(h)
	if err != nil {
		t.Fatal(err)
	}
	for _, stats := range [][]contracts.ExitConnStat{{{OutboundTag: "a", ActiveTCP: 1}}, {{OutboundTag: "a", ActiveTCP: 9, IdleTCP: 3, UDP: 2, ReapedTotal: 40}, {OutboundTag: "b"}}} {
		h.ExitConnections = stats
		if got, _ := contracts.HeartbeatDigest(h); got != base {
			t.Fatalf("histogram %+v changed digest", stats)
		}
	}
}

func TestExitConnObsCompileInjectsObserverAndReaperForChainedSingbox(t *testing.T) {
	s, _, fake := setupGate(t)
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, int(fake.id))
	if err := s.Store.Tasks.SetCapabilities(ctx, g.ID, contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Arch: "amd64", Version: "test", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion}, ConfigFeatures: map[string]int{contracts.ConfigDomainObservation: 1}}); err != nil {
		t.Fatal(err)
	}
	build := func(exitProtocol string) contracts.GateConfig {
		t.Helper()
		pins, drivers, err := s.gateKernels(ctx, g, map[string]bool{"sing-box": true})
		if err != nil {
			t.Fatal(err)
		}
		cfg := contracts.GateConfig{Kernels: pins, Drivers: drivers,
			Inbounds:  []contracts.Inbound{{ID: 1, Tag: "n1", Kernel: "sing-box", Protocol: "socks", Port: 31001, Network: "tcp"}},
			Outbounds: []contracts.Outbound{{ID: 9, Tag: "exit-9", Protocol: exitProtocol, Address: "198.51.100.9", Port: 1080}},
			Routes:    []contracts.Route{{ID: 1, InboundTag: "n1", OutboundTag: "exit-9"}},
		}
		if err := s.compileDomainObservers(ctx, g, &cfg); err != nil {
			t.Fatal(err)
		}
		compileConnectionReaper(&cfg)
		return cfg
	}
	chained := build("socks")
	obs, ok := chained.Observers["sing-box"]
	if !ok || obs.Port == 0 || len(obs.Secret) < 32 {
		t.Fatalf("loopback observer missing: %+v", chained.Observers)
	}
	want := contracts.DefaultConnectionReaperPlan()
	if chained.ConnectionReaper == nil || chained.ConnectionReaper.Enabled != want.Enabled || chained.ConnectionReaper.IdleSec != 300 || chained.ConnectionReaper.DefaultWater != 48 || chained.ConnectionReaper.Validate() != nil {
		t.Fatalf("reaper plan: %+v", chained.ConnectionReaper)
	}
	for _, protocol := range []string{"freedom", "blackhole", "direct"} {
		if cfg := build(protocol); cfg.ConnectionReaper != nil {
			t.Fatalf("%s exit got a reaper plan", protocol)
		}
	}
	// A Gate that cannot host the native observer gets neither.
	if err := s.Store.Tasks.SetCapabilities(ctx, g.ID, contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Arch: "amd64", Version: "test", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion}}); err != nil {
		t.Fatal(err)
	}
	if cfg := build("socks"); len(cfg.Observers) != 0 || cfg.ConnectionReaper != nil {
		t.Fatalf("incapable Gate got observer %+v reaper %+v", cfg.Observers, cfg.ConnectionReaper)
	}
}

func TestExitConnObsRecentDemandIsBoundedAndNonNegative(t *testing.T) {
	s, _ := newInstalledServer(t)
	now := time.Unix(1_800_000_000, 0)
	// Gate 1: two hours of samples every 30s; only the last hour counts.
	for i := 0; i < 240; i++ {
		active := 2
		if i == 200 {
			active = 9 // peak inside the last hour
		}
		if i == 10 {
			active = 50 // peak outside the window
		}
		s.absorbExitConnections(t.Context(), 1, []contracts.ExitConnStat{{OutboundTag: "exit-a", ActiveTCP: active, IdleTCP: 30, UDP: 1}, {OutboundTag: "exit-b", ActiveTCP: 1}}, now.Add(time.Duration(i)*30*time.Second))
	}
	end := now.Add(239 * 30 * time.Second)
	s.absorbExitConnections(t.Context(), 2, []contracts.ExitConnStat{{OutboundTag: "exit-a", UDP: 4}}, end)
	s.absorbExitConnections(t.Context(), 3, []contracts.ExitConnStat{{OutboundTag: "exit-b", ActiveTCP: 7}}, end)
	got := s.exitRecentDemandAt("exit-a", end)
	if len(got) != 2 || got[1] != 10 || got[2] != 4 {
		t.Fatalf("demand = %v, want gate1=10 (9 active + 1 UDP) gate2=4", got)
	}
	for _, v := range got {
		if v < 0 {
			t.Fatalf("negative demand %v", got)
		}
	}
	if n := len(s.exitConns.gates[1].buckets); n > exitDemandBuckets {
		t.Fatalf("gate kept %d buckets", n)
	}
	if got := s.exitRecentDemandAt("exit-a", end.Add(2*time.Hour)); len(got) != 0 {
		t.Fatalf("expired demand still reported: %v", got)
	}
	if got := s.exitRecentDemandByGate("exit-z"); len(got) != 0 {
		t.Fatalf("unknown exit demand: %v", got)
	}
}

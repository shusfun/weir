package gate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

const reaperTestSecret = "0123456789abcdef0123456789abcdef"

// reaperTestConfig has one sing-box entry routed to a chained SOCKS exit, a
// group exit with two chained members, and a direct exit that must be ignored.
func reaperTestConfig(water int) contracts.GateConfig {
	plan := contracts.DefaultConnectionReaperPlan()
	plan.DefaultWater = water
	return contracts.GateConfig{
		Inbounds: []contracts.Inbound{{ID: 1, Tag: "entry", Kernel: "sing-box", Protocol: "socks", Port: 20001, Network: "tcp"}},
		Outbounds: []contracts.Outbound{
			{ID: 5, Tag: "exit-a", Protocol: "socks", Address: "198.51.100.7", Port: 1080},
			{ID: 6, Tag: "exit-g", Protocol: "group", Members: []contracts.Outbound{{Protocol: "vless", Address: "198.51.100.8", Port: 443}, {Protocol: "trojan", Address: "198.51.100.9", Port: 443}}},
			{ID: 7, Tag: "local", Protocol: "freedom"},
		},
		Routes: []contracts.Route{
			{ID: 1, InboundTag: "entry", OutboundTag: "exit-a", Domain: "a.example"},
			{ID: 2, InboundTag: "entry", OutboundTag: "exit-g", Domain: "g.example"},
			{ID: 3, InboundTag: "entry", OutboundTag: "local"},
		},
		Observers:        map[string]contracts.ConnectionObserver{"sing-box": {Port: 28001, Secret: reaperTestSecret}},
		ConnectionReaper: &plan,
	}
}

func nativeTagFor(t *testing.T, cfg contracts.GateConfig, canonical string) []string {
	t.Helper()
	var tags []string
	for native, tag := range singboxChainOutbounds(cfg) {
		if tag == canonical {
			tags = append(tags, native)
		}
	}
	if len(tags) == 0 {
		t.Fatalf("no native tag for %s", canonical)
	}
	return tags
}

func conn(id, network string, bytes int64, chains ...string) nativeConnection {
	c := nativeConnection{ID: id, Upload: bytes / 2, Download: bytes - bytes/2, Chains: chains}
	c.Metadata.Network = network
	return c
}

type recordedClose struct {
	mu  sync.Mutex
	ids []string
}

func (r *recordedClose) fn(_ context.Context, _ contracts.ConnectionObserver, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
	return nil
}

func statFor(stats []contracts.ExitConnStat, tag string) (contracts.ExitConnStat, bool) {
	for _, s := range stats {
		if s.OutboundTag == tag {
			return s, true
		}
	}
	return contracts.ExitConnStat{}, false
}

func TestConnReaperNeverClosesUDP(t *testing.T) {
	cfg := reaperTestConfig(1)
	native := nativeTagFor(t, cfg, "exit-a")[0]
	closed := &recordedClose{}
	r := &connReaper{closeConn: closed.fn}
	t0 := time.Unix(1_800_000_000, 0)
	var conns []nativeConnection
	for i := range 5 {
		conns = append(conns, conn(fmt.Sprintf("udp-%d", i), "udp", 0, native))
	}
	for step := range 10 {
		r.observe(t.Context(), cfg, conns, t0.Add(time.Duration(step)*time.Minute))
	}
	if len(closed.ids) != 0 {
		t.Fatalf("closed UDP connections: %v", closed.ids)
	}
	st, ok := statFor(r.snapshot(), "exit-a")
	if !ok || st.UDP != 5 || st.ActiveTCP != 0 || st.IdleTCP != 0 || st.ReapedTotal != 0 {
		t.Fatalf("UDP histogram: %+v %v", st, ok)
	}
	if len(r.tracked) != 0 {
		t.Fatalf("UDP connections entered the idle table: %d", len(r.tracked))
	}
}

func TestConnReaperNeverClosesStreamingTCP(t *testing.T) {
	cfg := reaperTestConfig(1)
	native := nativeTagFor(t, cfg, "exit-a")[0]
	closed := &recordedClose{}
	r := &connReaper{closeConn: closed.fn}
	t0 := time.Unix(1_800_000_000, 0)
	for step := range 60 {
		var conns []nativeConnection
		for i := range 5 {
			// SSE: a few bytes every 10 seconds for ten minutes.
			conns = append(conns, conn(fmt.Sprintf("sse-%d", i), "tcp", int64(100+step), native))
		}
		r.observe(t.Context(), cfg, conns, t0.Add(time.Duration(step)*10*time.Second))
	}
	if len(closed.ids) != 0 {
		t.Fatalf("closed streaming TCP: %v", closed.ids)
	}
	st, _ := statFor(r.snapshot(), "exit-a")
	if st.ActiveTCP != 5 || st.IdleTCP != 0 {
		t.Fatalf("streaming histogram: %+v", st)
	}
}

func TestConnReaperNoEvictionAtOrBelowWatermark(t *testing.T) {
	for _, total := range []int{1, 10, 48} {
		t.Run(strconv.Itoa(total), func(t *testing.T) {
			cfg := reaperTestConfig(48)
			native := nativeTagFor(t, cfg, "exit-a")[0]
			closed := &recordedClose{}
			r := &connReaper{closeConn: closed.fn}
			t0 := time.Unix(1_800_000_000, 0)
			var conns []nativeConnection
			for i := range total {
				conns = append(conns, conn(fmt.Sprintf("idle-%d", i), "tcp", 10, native))
			}
			for _, at := range []time.Duration{0, 5 * time.Minute, time.Hour} {
				r.observe(t.Context(), cfg, conns, t0.Add(at))
			}
			if len(closed.ids) != 0 {
				t.Fatalf("evicted at or below watermark: %v", closed.ids)
			}
			st, _ := statFor(r.snapshot(), "exit-a")
			if st.IdleTCP != total || st.ReapedTotal != 0 {
				t.Fatalf("histogram: %+v", st)
			}
		})
	}
}

func TestConnReaperEvictsLongestIdleTCPOverWatermarkViaLoopbackDelete(t *testing.T) {
	var mu sync.Mutex
	var deleted []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodDelete || !strings.HasPrefix(req.URL.Path, "/connections/") || req.Header.Get("Authorization") != "Bearer "+reaperTestSecret {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		id, _ := url.PathUnescape(strings.TrimPrefix(req.URL.Path, "/connections/"))
		mu.Lock()
		deleted = append(deleted, id)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer api.Close()
	u, _ := url.Parse(api.URL)
	port, _ := strconv.Atoi(u.Port())

	cfg := reaperTestConfig(3)
	cfg.Observers["sing-box"] = contracts.ConnectionObserver{Port: port, Secret: reaperTestSecret}
	exitA := nativeTagFor(t, cfg, "exit-a")[0]
	r := &connReaper{}
	t0 := time.Unix(1_800_000_000, 0)
	round := func(at time.Duration, conns ...nativeConnection) {
		r.observe(t.Context(), cfg, conns, t0.Add(at))
	}
	oldest := conn("oldest", "tcp", 10, exitA)
	older := conn("older", "tcp", 10, "not-ours", exitA)
	recent := conn("recent", "tcp", 10, exitA)
	udp := conn("udp", "udp", 0, exitA)
	direct := conn("direct", "tcp", 0, "singbox-out-7")
	round(0, oldest, udp, direct)
	round(50*time.Second, oldest, older, udp, direct)
	round(200*time.Second, oldest, older, recent, udp, direct)
	stream := func(n int64) nativeConnection { return conn("stream", "tcp", n, exitA) }
	// Five connections on exit-a, watermark three: only TCP idle >= 300s qualifies.
	round(330*time.Second, oldest, older, recent, udp, direct, stream(1))
	mu.Lock()
	if len(deleted) != 1 || deleted[0] != "oldest" {
		mu.Unlock()
		t.Fatalf("first eviction %v, want only the connection idle >= 300s", deleted)
	}
	mu.Unlock()
	round(400*time.Second, older, recent, udp, direct, stream(2))
	mu.Lock()
	got := append([]string(nil), deleted...)
	mu.Unlock()
	if strings.Join(got, ",") != "oldest,older" {
		t.Fatalf("evicted %v, want oldest,older", got)
	}
	st, _ := statFor(r.snapshot(), "exit-a")
	if st.ReapedTotal != 2 || st.UDP != 1 || st.ActiveTCP != 2 || st.IdleTCP != 0 {
		t.Fatalf("histogram after eviction: %+v", st)
	}
	if _, ok := statFor(r.snapshot(), "local"); ok {
		t.Fatal("direct outbound reported as a chained exit")
	}
}

func TestConnReaperRejectsUnexpectedDeleteStatus(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "http://127.0.0.1:1/connections/x", http.StatusFound)
	}))
	defer api.Close()
	u, _ := url.Parse(api.URL)
	port, _ := strconv.Atoi(u.Port())
	err := closeNativeConnection(t.Context(), contracts.ConnectionObserver{Port: port, Secret: reaperTestSecret}, "abc")
	if err == nil {
		t.Fatal("redirect accepted as a closed connection")
	}
}

func TestConnReaperGroupMembersAttributeToGroupExit(t *testing.T) {
	cfg := reaperTestConfig(48)
	members := nativeTagFor(t, cfg, "exit-g")
	if len(members) < 3 {
		t.Fatalf("group and members not mapped: %v", members)
	}
	r := &connReaper{closeConn: (&recordedClose{}).fn}
	var conns []nativeConnection
	for i, tag := range members {
		conns = append(conns, conn("g-"+strconv.Itoa(i), "tcp", 1, tag))
	}
	r.observe(t.Context(), cfg, conns, time.Unix(1_800_000_000, 0))
	st, ok := statFor(r.snapshot(), "exit-g")
	if !ok || st.ActiveTCP != len(members) {
		t.Fatalf("group histogram: %+v", st)
	}
}

func TestConnReaperTrackingTableIsBounded(t *testing.T) {
	cfg := reaperTestConfig(contracts.ConnectionReaperMaxWater)
	native := nativeTagFor(t, cfg, "exit-a")[0]
	r := &connReaper{closeConn: (&recordedClose{}).fn}
	t0 := time.Unix(1_800_000_000, 0)
	for wave := range 3 {
		conns := make([]nativeConnection, 0, 10000)
		for i := range 10000 {
			conns = append(conns, conn(fmt.Sprintf("w%d-%d", wave, i), "tcp", 1, native))
		}
		r.observe(t.Context(), cfg, conns, t0.Add(time.Duration(wave)*10*time.Second))
		if len(r.tracked) > maxTrackedReaperConns {
			t.Fatalf("wave %d tracked %d > %d", wave, len(r.tracked), maxTrackedReaperConns)
		}
		for id := range r.tracked {
			if !strings.HasPrefix(id, fmt.Sprintf("w%d-", wave)) {
				t.Fatalf("absent connection %s kept", id)
			}
		}
	}
	st, _ := statFor(r.snapshot(), "exit-a")
	if st.ActiveTCP+st.IdleTCP != 10000 {
		t.Fatalf("untracked connections missing from histogram: %+v", st)
	}
}

func TestConnReaperDisabledOrInvalidPlanReportsUnknown(t *testing.T) {
	native := ""
	for _, plan := range []*contracts.ConnectionReaperPlan{nil, {Enabled: true, IdleSec: 60, DefaultWater: 48}} {
		cfg := reaperTestConfig(1)
		if native == "" {
			native = nativeTagFor(t, cfg, "exit-a")[0]
		}
		cfg.ConnectionReaper = plan
		closed := &recordedClose{}
		r := &connReaper{closeConn: closed.fn}
		r.observe(t.Context(), cfg, []nativeConnection{conn("x", "tcp", 0, native), conn("y", "tcp", 0, native)}, time.Unix(1_800_000_000, 0))
		r.observe(t.Context(), cfg, []nativeConnection{conn("x", "tcp", 0, native), conn("y", "tcp", 0, native)}, time.Unix(1_800_001_000, 0))
		if len(closed.ids) != 0 || r.snapshot() != nil {
			t.Fatalf("plan %+v: closed %v stats %+v", plan, closed.ids, r.snapshot())
		}
	}
}

func TestNativeRoundReadsConnectionsOnce(t *testing.T) {
	var mu sync.Mutex
	reads := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		reads++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"connections": []map[string]any{{"id": "c1", "upload": 1, "download": 2, "chains": []string{"singbox-out-5"}, "metadata": map[string]any{"network": "tcp"}}}})
	}))
	defer api.Close()
	u, _ := url.Parse(api.URL)
	port, _ := strconv.Atoi(u.Port())
	plan := contracts.ConnectionObserver{Port: port, Secret: reaperTestSecret}
	round := &nativeRound{}
	for range 3 {
		conns, err := round.connections(t.Context(), "sing-box", plan)
		if err != nil || len(conns) != 1 || conns[0].Metadata.Network != "tcp" || conns[0].Chains[0] != "singbox-out-5" {
			t.Fatalf("decoded %+v %v", conns, err)
		}
	}
	if reads != 1 {
		t.Fatalf("native API read %d times in one round", reads)
	}
}

func TestHeartbeatCarriesExitConnectionsOutsideDigest(t *testing.T) {
	var state heartbeatState
	now := time.Now()
	snapshot := contracts.Heartbeat{Version: "v1", Hostname: "host", Arch: "amd64"}
	first, err := state.prepare(snapshot, now, 5*time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	state.acknowledge(first, contracts.HeartbeatReply{Digest: first.Digest}, now)
	snapshot.ExitConnections = []contracts.ExitConnStat{{OutboundTag: "exit-a", ActiveTCP: 3, UDP: 1}}
	light, err := state.prepare(snapshot, now.Add(30*time.Second), 5*time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if light.Full || light.Digest != first.Digest || len(light.ExitConnections) != 1 || light.ExitConnections[0].ActiveTCP != 3 {
		t.Fatalf("histogram changed the digest or was dropped from a light heartbeat: %+v", light)
	}
}

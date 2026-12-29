package center

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

const nodesN1Path = "/api/v1/admin/nodes"

type nodesN1Log struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *nodesN1Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *nodesN1Log) count(t *testing.T, trace string) int {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range bytes.Split(l.buf.Bytes(), []byte("\n")) {
		var entry struct {
			Trace string `json:"trace"`
			Route string `json:"route"`
			Count int    `json:"sql_count"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.Trace == trace && entry.Route == nodesN1Path {
			return entry.Count
		}
	}
	t.Fatal("node list request did not record sql_count")
	return 0
}

func TestNodesN1(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	logs := &nodesN1Log{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	read := func(path string, want int, compare bool) ([]map[string]any, int) {
		t.Helper()
		w := admin.do("GET", path, nil, nil)
		if w.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
		}
		var body struct{ Items []map[string]any }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Items) != want || body.Items == nil {
			t.Fatalf("GET %s: items=%d want=%d err=%v", path, len(body.Items), want, err)
		}
		count := logs.count(t, w.Header().Get("X-Trace-Id"))
		if count == 0 || count > 25 {
			t.Logf("GET %s: %d nodes used %d SQL statements", path, want, count)
		}
		if compare {
			for _, item := range body.Items {
				id := int(item["id"].(float64))
				detail := mustJSON(t, admin, "GET", nodesN1Path+"/"+itoa(id), nil, 200)
				for key, want := range detail {
					if !reflect.DeepEqual(item[key], want) {
						t.Errorf("%s node %d field %s: list=%v detail=%v", path, id, key, item[key], want)
					}
				}
				if len(item) != len(detail) {
					t.Errorf("%s node %d field count: list=%d detail=%d", path, id, len(item), len(detail))
				}
			}
		}
		return body.Items, count
	}
	read(nodesN1Path, 0, false)
	g1, g2 := nodesN1Gate(t, s, "entry"), nodesN1Gate(t, s, "receiver")
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Second)
	p, ok, pErr := s.findPresetByID(ctx, "ss2022")
	if pErr != nil || !ok {
		t.Fatalf("missing fixture preset ss2022: ok=%v err=%v", ok, pErr)
	}
	direct1, err := s.directExit(ctx, db, g1.ID)
	if err != nil {
		t.Fatal(err)
	}
	direct2, err := s.directExit(ctx, db, g2.ID)
	if err != nil {
		t.Fatal(err)
	}
	relay := db.Node.Create().SetGateID(g2.ID).SetName("relay").SetPreset("").SetKernel("sing-box").SetProtocol("shadowsocks").SetRole(node.RoleRelay).SetExitID(direct2.ID).SaveX(ctx)
	viaNode := db.Exit.Create().SetKind(exit.KindNode).SetTag("uot").SetExitNodeID(relay.ID).SaveX(ctx)
	viaSrcMap, err := sourceSpec{SourceID: 1, Mode: "node", Match: "fixture"}.toMap()
	if err != nil {
		t.Fatal(err)
	}
	viaSource := db.Exit.Create().SetKind(exit.KindSource).SetTag("upstream").SetSource(viaSrcMap).SaveX(ctx)
	nodesN1SetKV(t, s, sourceCacheKey(1), []string{"fixture"})
	nodesN1SetKV(t, s, sourceExitKey(exitOwner(viaSource.ID)), storedExit{Outbound: contracts.Outbound{Protocol: "http"}, Names: []string{"catalog"}, At: now})
	for i, g := range []*ent.Gate{g1, g2} {
		name := "resolved-" + g.Name
		resolved, err := json.Marshal(storedExit{Outbound: contracts.Outbound{Protocol: "http"}, Names: []string{name}, At: now})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.writeExitBinding(ctx, db, viaSource.ID, g.ID, ExitSpec{Kind: "source", SourceID: 1, Mode: "node", Match: "fixture"}, exitbinding.StatusApplied, "", resolved); err != nil {
			t.Fatal(err)
		}
		probe := exitProbe{At: now, OK: true, Mode: "proxy", ExitIP: fmt.Sprintf("1.1.1.%d", i+1), Place: &geoPlace{Known: true}}
		if err := s.saveLocatedProbe(ctx, exitOwner(viaSource.ID), "gate", g.ID, &probe); err != nil {
			t.Fatal(err)
		}
	}
	centerProbe := exitProbe{At: now, OK: true, Mode: "proxy", ExitIP: "1.1.1.3"}
	if err := s.saveLocatedProbe(ctx, exitOwner(viaSource.ID), "center", 0, &centerProbe); err != nil {
		t.Fatal(err)
	}
	if err := s.writeExitBinding(ctx, db, viaNode.ID, g1.ID, ExitSpec{Kind: "node", NodeID: relay.ID}, exitbinding.StatusApplied, "", nil); err != nil {
		t.Fatal(err)
	}
	key, err := s.sealNewUoTKey()
	if err != nil {
		t.Fatal(err)
	}
	endpoint := uotEndpoint{ExitID: viaNode.ID, NodeID: relay.ID, GateID: g2.ID, Port: 30000, ServerKey: key, Entries: []uotEntry{{EntryID: g1.ID, UserKey: key, StatsKey: "relay", Ready: true}}}
	db.Resource.Create().SetKind(uotResourceKind).SetKey(uotFormalKey(viaNode.ID, relay.ID)).SetOwnerID(g2.ID).SetData(mustToMap(t, endpoint)).ExecX(ctx)
	db.Route.Create().SetGateID(g2.ID).SetExitID(viaSource.ID).SetDomain("route.example.test").ExecX(ctx)
	pool := db.EdgePool.Create().SetName("pool").SaveX(ctx)
	c1 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("000000e1").SetAddr("edge.example.test").SetLabel("entry").SetState(edgecandidate.StateActive).SaveX(ctx)
	db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("000000e2").SetAddr("off.example.test").SetLabel("off").SetState(edgecandidate.StateShadow).SaveX(ctx)
	u1 := db.User.Create().SetEmail("limited@example.test").SetPasswordHash("x").SetAllowChain(true).SaveX(ctx)
	u2 := db.User.Create().SetEmail("unlimited@example.test").SetPasswordHash("x").SetUnlimited(true).SaveX(ctx)
	l1 := db.Link.Create().SetUserID(u1.ID).SetToken("limited-fixture").SetName("limited").SaveX(ctx)
	l2 := db.Link.Create().SetUserID(u2.ID).SetToken("disabled-fixture").SetName("disabled").SetEnabled(false).SaveX(ctx)
	l3 := db.Link.Create().SetUserID(u2.ID).SetToken("expired-fixture").SetName("expired").SetEndsAt(now.Add(-time.Hour)).SaveX(ctx)
	for _, g := range []*ent.Gate{g1, g2} {
		db.Budget.Create().SetUserID(u1.ID).SetGateID(g.ID).SetAllocated(200).SetUsed(20).ExecX(ctx)
	}
	var chains = map[int]*ent.Chain{}
	ports := map[int][]map[string]any{}
	seed := func(from, to int) {
		t.Helper()
		for i := from; i < to; i++ {
			g, e := g1, direct1
			if i%2 == 1 {
				g, e = g2, direct2
			}
			if i%5 == 1 || i%5 == 2 {
				e = viaSource
			} else if i%10 == 4 {
				e = viaNode
			}
			port := 20000 + i
			create := db.Node.Create().SetGateID(g.ID).SetName(g.Name + " " + p.Name).SetExitID(e.ID).SetPort(port).SetPreset(p.ID).SetKernel(p.Kernel).SetProtocol("shadowsocks").SetNetwork("tcp")
			if i%5 == 0 {
				create.SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID)
			}
			n := create.SaveX(ctx)
			ports[g.ID] = append(ports[g.ID], map[string]any{"port": port, "proto": "tcp"})
			if chains[g.ID] == nil {
				chains[g.ID] = db.Chain.Create().SetEntryNodeID(n.ID).SetExitID(viaSource.ID).SetUserID(u1.ID).SetName("chain-" + g.Name).SaveX(ctx)
			}
			db.Credential.Create().SetNodeID(n.ID).SetUserID(u1.ID).SetLinkID(l1.ID).SetStatsKey("limited-" + itoa(n.ID)).ExecX(ctx)
			db.Credential.Create().SetNodeID(n.ID).SetUserID(u2.ID).SetLinkID(l2.ID).SetStatsKey("disabled-" + itoa(n.ID)).ExecX(ctx)
			db.Credential.Create().SetNodeID(n.ID).SetUserID(u2.ID).SetLinkID(l3.ID).SetStatsKey("expired-" + itoa(n.ID)).ExecX(ctx)
			probe := db.Credential.Create().SetNodeID(n.ID).SetInternal(true).SetPurpose("probe").SetStatsKey("probe-" + itoa(n.ID)).SaveX(ctx)
			db.Credential.Create().SetNodeID(n.ID).SetProbeParentID(probe.ID).SetStatsKey("child-" + itoa(n.ID)).ExecX(ctx)
			if i%5 == 0 {
				db.Credential.Create().SetNodeID(n.ID).SetUserID(u1.ID).SetLinkID(l1.ID).SetChainID(chains[g.ID].ID).SetStatsKey("edge-" + itoa(n.ID)).ExecX(ctx)
				db.RateSample.Create().SetUserID(u1.ID).SetNodeID(n.ID).SetChainID(chains[g.ID].ID).SetAt(minuteOf(now.Add(-time.Minute))).SetBytes(1 << 20).SetSeconds(2).ExecX(ctx)
			}
			db.RateSample.Create().SetUserID(u1.ID).SetNodeID(n.ID).SetAt(minuteOf(now.Add(-time.Minute))).SetBytes(1 << 20).SetSeconds(4).ExecX(ctx)
			fingerprint, err := s.probeFingerprint(ctx, n, g)
			if err != nil {
				t.Fatal(err)
			}
			nodesN1SetKV(t, s, reachKey(n.ID), reachResult{Status: "ok", At: now, Binding: fingerprint})
			if i%3 == 0 {
				nodesN1SetKV(t, s, nodeTestKey(n.ID), storedNodeTest{Binding: fingerprint, Result: nodeTestResult{At: now, Status: "passed", TCP: nodeprobe.Check{Status: "passed"}}})
			}
			if n.EdgePoolID != nil {
				nodesN1SetKV(t, s, nodeEdgeTestKey(n.ID, c1.Code), storedNodeTest{Binding: edgeTestBinding(n, c1, fingerprint), Result: nodeTestResult{At: now, Status: "passed", TCP: nodeprobe.Check{Status: "passed", LatencyMS: 3}}})
			}
		}
		for gid, listening := range ports {
			db.Gate.UpdateOneID(gid).SetKernelsRunning(map[string]string{p.Kernel: "test"}).SetListeningPorts(listening).ExecX(ctx)
		}
	}
	seed(0, 9)
	filter := nodesN1Path + "?gate_id=" + itoa(g1.ID)
	_, all10 := read(nodesN1Path, 10, true)
	_, filtered10 := read(filter, 5, true)
	seed(9, 29)
	items, all30 := read(nodesN1Path, 30, true)
	_, filtered30 := read(filter, 15, true)
	if all10 != all30 || filtered10 != filtered30 {
		t.Fatalf("SQL count grew: all %d -> %d, gate filter %d -> %d", all10, all30, filtered10, filtered30)
	}
	t.Logf("SQL count: all %d -> %d, gate filter %d -> %d", all10, all30, filtered10, filtered30)
	seenProbes := map[int]bool{}
	for _, item := range items {
		e := item["exit"].(map[string]any)
		gid := int(item["gate_id"].(float64))
		if int(e["id"].(float64)) == viaSource.ID {
			probe := e["probe"].(map[string]any)
			if int(probe["gate_id"].(float64)) != gid {
				t.Fatalf("shared exit probe belongs to %v, want %d", probe["gate_id"], gid)
			}
			seenProbes[gid] = true
		}
		if int(item["id"].(float64)) == relay.ID && item["object_state"].(map[string]any)["status"] != "ok" {
			t.Fatalf("relay state: %v", item["object_state"])
		}
	}
	if !seenProbes[g1.ID] || !seenProbes[g2.ID] {
		t.Fatal("fixture did not exercise both Gate probes")
	}
}

// 订阅组作出口已删除（D3）：出口来源只剩订阅源（source_id）与单个机场节点（ref）。偶数节点用手动节点 ref、奇数节点用订阅源，
// 两种来源各自变化只让对应节点的观测失效，且列表查询数不随出口数增长。
func TestNodesN1DistinctSourceExits(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	db := s.Store.Ent
	g := nodesN1Gate(t, s, "profile-entry")
	now := time.Now().UTC().Truncate(time.Second)
	logs := &nodesN1Log{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	var nodes []*ent.Node
	var leaves []*ent.SubNode
	var sources []*ent.SubSource
	bindings := map[int]string{}
	seed := func(total int) {
		t.Helper()
		for len(nodes) < total {
			i := len(nodes)
			name := "fixture-" + itoa(i)
			link := "trojan://fixture@203.0.113.1:443#" + name
			manual := db.SubNode.Create().SetName(name).SetURL(link).SaveX(ctx)
			source := db.SubSource.Create().SetName(name).SetURL("https://" + name + ".example.test/sub").SaveX(ctx)
			src := toSource(source)
			nodesN1SetKV(t, s, scopedSourceCacheKey(src, subgroup.SourceUserAgent(src, "clash-meta/2.5.0")), []string{"trojan://fixture@203.0.113.2:443#cached-" + name})
			spec := sourceSpec{SourceID: source.ID, Mode: "filter", Match: ".*"}
			if i%2 == 0 {
				spec = sourceSpec{Ref: "manual:" + itoa(manual.ID), Mode: "node"}
			}
			specMap, err := spec.toMap()
			if err != nil {
				t.Fatal(err)
			}
			e := db.Exit.Create().SetKind(exit.KindSource).SetTag(name).SetSource(specMap).SaveX(ctx)
			n := db.Node.Create().SetGateID(g.ID).SetName(name).SetExitID(e.ID).SetKernel("sing-box").SetProtocol("shadowsocks").SetPort(21000 + i).SaveX(ctx)
			fp, err := s.probeFingerprint(ctx, n, g)
			if err != nil || fp == "" {
				t.Fatalf("node %d fingerprint = %q, %v", n.ID, fp, err)
			}
			bindings[n.ID] = fp
			nodes = append(nodes, n)
			leaves = append(leaves, manual)
			sources = append(sources, source)
			nodesN1SetKV(t, s, reachKey(n.ID), reachResult{Status: "ok", Binding: fp, At: now})
			nodesN1SetKV(t, s, nodeTestKey(n.ID), storedNodeTest{Binding: fp, Result: nodeTestResult{Status: "passed", At: now}})
		}
	}
	read := func(want int, invalid map[int]bool) int {
		t.Helper()
		w := admin.do("GET", nodesN1Path, nil, nil)
		var list struct{ Items []map[string]any }
		if err := json.Unmarshal(w.Body.Bytes(), &list); w.Code != 200 || err != nil || len(list.Items) != want {
			t.Fatalf("list distinct profiles: HTTP %d, items %d, err %v", w.Code, len(list.Items), err)
		}
		count := logs.count(t, w.Header().Get("X-Trace-Id"))
		for _, item := range list.Items {
			id := int(item["id"].(float64))
			detail := mustJSON(t, admin, "GET", nodesN1Path+"/"+itoa(id), nil, 200)
			if !reflect.DeepEqual(item, detail) {
				t.Fatalf("node %d list and detail differ", id)
			}
			reach := item["reach"].(map[string]any)
			result := item["test"].(map[string]any)
			if invalid[id] {
				if reach["status"] != "unknown" || result["status"] != "unknown" {
					t.Fatalf("node %d kept observations after its input changed", id)
				}
			} else if reach["status"] != "ok" || reach["binding"] != bindings[id] || result["status"] != "passed" {
				t.Fatalf("node %d did not retain its matching observations", id)
			}
		}
		return count
	}
	seed(10)
	small := read(10, nil)
	seed(30)
	large := read(30, nil)
	if small != large || large > 25 {
		t.Fatalf("10/30 distinct profiles used %d/%d SQL statements", small, large)
	}
	t.Logf("10/30 distinct profiles used %d/%d SQL statements", small, large)

	db.SubNode.UpdateOneID(leaves[0].ID).SetURL("trojan://fixture@203.0.113.3:443#changed").ExecX(ctx)
	src := toSource(sources[1])
	if err := s.Store.KV.Del(ctx, scopedSourceCacheKey(src, subgroup.SourceUserAgent(src, "clash-meta/2.5.0"))); err != nil {
		t.Fatal(err)
	}
	read(30, map[int]bool{nodes[0].ID: true})
	db.SubSource.UpdateOneID(sources[1].ID).SetUserAgent("changed").ExecX(ctx)
	read(30, map[int]bool{nodes[0].ID: true, nodes[1].ID: true})
}

func TestReachSourceExitAfterCacheEviction(t *testing.T) {
	s, admin, n := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	db := s.Store.Ent
	db.Gate.UpdateOneID(n.GateID).SetPublicHost("203.0.113.10").ExecX(ctx)
	g := db.Gate.GetX(ctx, n.GateID)
	src := db.SubSource.Create().SetName("upstream").SetURL("https://upstream.example.test/sub").SaveX(ctx)
	spec := ExitSpec{Kind: "source", SourceID: src.ID, Mode: "filter", Match: ".*"}
	specMap, err := spec.source().toMap()
	if err != nil {
		t.Fatal(err)
	}
	e := db.Exit.Create().SetKind(exit.KindSource).SetTag("upstream").SetSource(specMap).SaveX(ctx)
	n = db.Node.UpdateOne(n).SetExitID(e.ID).SaveX(ctx)
	writeBinding := func(address string) {
		t.Helper()
		resolved, err := json.Marshal(storedExit{Outbound: contracts.Outbound{Protocol: "http", Address: address, Port: 8080}, Names: []string{"upstream"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.writeExitBinding(ctx, db, e.ID, g.ID, spec, exitbinding.StatusApplied, "", resolved); err != nil {
			t.Fatal(err)
		}
	}
	fingerprints := func() string {
		t.Helper()
		live, err := s.probeFingerprint(ctx, n, g)
		if err != nil || live == "" {
			t.Fatalf("live fingerprint = %q, %v", live, err)
		}
		detail, err := s.nodeTestBinding(ctx, n, g, nil)
		if err != nil || detail != live {
			t.Fatalf("detail fingerprint = %q, %v, want %q", detail, err, live)
		}
		snapshot, err := s.readNodeViewSnapshot(ctx, []*ent.Node{n})
		if err != nil {
			t.Fatal(err)
		}
		reader := s.liveNodeViewReader(ctx)
		reader.snapshot = snapshot
		batch, err := reader.nodeTestFingerprint(n, snapshot.gates[g.ID])
		if err != nil || batch != live {
			t.Fatalf("list fingerprint = %q, %v, want %q", batch, err, live)
		}
		return live
	}
	readReach := func(wantStatus, wantBinding string) {
		t.Helper()
		list := mustJSON(t, admin, "GET", nodesN1Path, nil, 200)["items"].([]any)
		if len(list) != 1 {
			t.Fatalf("list contains %d nodes, want 1", len(list))
		}
		item := list[0].(map[string]any)
		detail := mustJSON(t, admin, "GET", nodesN1Path+"/"+itoa(n.ID), nil, 200)
		if !reflect.DeepEqual(item, detail) {
			t.Fatal("list and detail differ")
		}
		reach := detail["reach"].(map[string]any)
		if reach["status"] != wantStatus || reach["binding"] != wantBinding {
			t.Fatalf("reach = %v, want status %s and binding %q", reach, wantStatus, wantBinding)
		}
	}
	source := toSource(src)
	cacheKey := scopedSourceCacheKey(source, subgroup.SourceUserAgent(source, "clash-meta/2.5.0"))
	nodesN1SetKV(t, s, cacheKey, []string{"trojan://fixture@203.0.113.11:443#upstream"})
	writeBinding("203.0.113.12")
	applied := fingerprints()
	if err := s.Store.KV.Del(ctx, cacheKey); err != nil {
		t.Fatal(err)
	}
	if got := fingerprints(); got != applied {
		t.Fatal("eviction changed the applied fingerprint")
	}
	stubDeployedProbe(t, s, nil)
	var probes int
	s.hooks.batchNodeProbe = func(_ context.Context, opts nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
		probes += len(opts.Proxies)
		out := make(map[string]nodeprobe.Check, len(opts.Proxies))
		for _, proxy := range opts.Proxies {
			out[fmt.Sprint(proxy["name"])] = nodeprobe.Check{Status: "passed", LatencyMS: 12}
		}
		return out, nil
	}
	s.checkReachabilitiesNow(ctx, []int{n.ID}, 0)
	if result, ok := s.loadReach(ctx, n.ID); probes != 1 || !ok || result.Status != "ok" || result.Binding != applied {
		t.Fatalf("probes=%d reach=%+v valid=%t", probes, result, ok)
	}
	readReach("ok", applied)

	writeBinding("203.0.113.13")
	reapplied := fingerprints()
	if reapplied == applied {
		t.Fatal("reapplying a changed outbound kept the old fingerprint")
	}
	readReach("unknown", "")

	binding, err := s.exitBinding(ctx, e.ID, g.ID)
	if err != nil || binding == nil {
		t.Fatalf("missing applied binding: %v", err)
	}
	db.ExitBinding.UpdateOne(binding).ClearResolved().ExecX(ctx)
	configured := fingerprints()
	if got := fingerprints(); got != configured || got == reapplied {
		t.Fatal("binding without a resolved snapshot did not use the stable persisted configuration")
	}
	db.SubSource.UpdateOneID(src.ID).SetPosition(9).ExecX(ctx)
	if got := fingerprints(); got == configured {
		t.Fatal("changing the persisted source position kept the old configuration fingerprint")
	}
}

func TestNodeReadinessDanglingEdgePool(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	g := nodesN1Gate(t, s, "edge-entry")
	e, err := s.directExit(ctx, s.Store.Ent, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, poolID := range []int{0, 9999} {
		s.Store.Ent.Node.Create().SetGateID(g.ID).SetName("missing-pool-" + itoa(poolID)).SetExitID(e.ID).
			SetKernel("sing-box").SetProtocol("shadowsocks").SetEdgeMode("edge").SetEdgePoolID(poolID).ExecX(ctx)
	}
	list := mustJSON(t, admin, "GET", nodesN1Path, nil, 200)["items"].([]any)
	if len(list) != 2 {
		t.Fatalf("fixture list contains %d nodes, want 2", len(list))
	}
	for _, raw := range list {
		item := raw.(map[string]any)
		id := int(item["id"].(float64))
		detail := mustJSON(t, admin, "GET", nodesN1Path+"/"+itoa(id), nil, 200)
		want := map[string]any{"state": "unknown", "why": "无法读取节点配置状态"}
		if !reflect.DeepEqual(item["readiness"], want) || !reflect.DeepEqual(detail["readiness"], want) {
			t.Fatalf("node %d readiness: list=%v detail=%v", id, item["readiness"], detail["readiness"])
		}
	}
}

func nodesN1Gate(t *testing.T, s *Server, name string) *ent.Gate {
	t.Helper()
	ctx := t.Context()
	g := s.Store.Ent.Gate.Create().SetName(name).SetPublicKey("fixture-" + name).SetPublicHost(name + ".example.test").SetConfigRevision(1).SetAppliedRevision(1).SetLastSeenAt(time.Now().Add(-time.Hour)).SaveX(ctx)
	if err := s.Store.SetGateObservation(ctx, g.ID, store.GateObservation{SeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Tasks.SetCapabilities(ctx, g.ID, contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1}}); err != nil {
		t.Fatal(err)
	}
	return g
}

func nodesN1SetKV(t *testing.T, s *Server, key string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(t.Context(), key, string(raw), time.Hour); err != nil {
		t.Fatal(err)
	}
}

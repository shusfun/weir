package center

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

// The coordinator is exercised through the same leased task channel as a Gate.
// The fake worker supplies only the protocol probe result; kernel traffic has a separate fixture.
func serveUoTProbeTasks(t *testing.T, g *fakeGate) {
	t.Helper()
	s := testServerFor(g.c.router)
	if s == nil {
		t.Fatal("missing test server for fakeGate")
	}
	stop, done := make(chan struct{}), make(chan struct{})
	gateWake, unsubGate := s.Store.Notifications.Subscribe("gate:" + itoa(int(g.id)))
	allWake, unsubAll := s.Store.Notifications.Subscribe("workers")
	t.Cleanup(func() {
		close(stop)
		s.actionWaiters.notify(int(g.id))
		<-done
		unsubGate()
		unsubAll()
	})
	go func() {
		defer close(done)
		// 事件为主，50ms 兜底节拍确保跨源唤醒不漏任务。
		beat := time.NewTicker(50 * time.Millisecond)
		defer beat.Stop()
		for {
			actionWait := s.actionWaiters.wait(int(g.id))
			select {
			case <-stop:
				return
			default:
			}
			code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: contracts.AgentProtocol, ConfigRevision: -1, Resources: contracts.WorkerResources{Concurrency: 1}})
			var reply contracts.AgentPollReply
			if code != 200 || json.Unmarshal(body, &reply) != nil {
				t.Errorf("worker poll: %d %s", code, body)
				return
			}
			if len(reply.Tasks) == 0 {
				select {
				case <-stop:
					return
				case <-actionWait:
				case <-gateWake:
				case <-allWake:
				case <-beat.C:
				}
				continue
			}
			for _, task := range reply.Tasks {
				if task.Kind != contracts.ActionChainProbe {
					t.Errorf("unexpected task kind: %s", task.Kind)
					return
				}
				update := contracts.TaskUpdate{Attempt: task.Attempt, LeaseToken: task.LeaseToken, Result: json.RawMessage(`{"latency_ms":1}`)}
				if code, body := g.call("POST", "/api/v1/agent/tasks/"+task.ID+"/result", update); code != 204 {
					t.Errorf("worker result: %d %s", code, body)
					return
				}
			}
		}
	}()
}

func TestUoTStableIdentityAndReceiverRoutes(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	other := pairFakeGate(t, admin)
	for _, gid := range []int{int(fg.id), int(other.id)} {
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion}, ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	direct, err := s.directExit(ctx, s.Store.Ent, int(other.id))
	if err != nil {
		t.Fatal(err)
	}
	n := s.Store.Ent.Node.Create().SetGateID(int(other.id)).SetExitID(direct.ID).SetName("receiver").SetKernel("xray").SetProtocol("vless").SetPort(31051).SaveX(ctx)
	e := s.Store.Ent.Exit.Create().SetGateID(int(fg.id)).SetRemark("internal").SetTag("internal-exit").SetKind(exit.KindNode).SetExitNodeID(n.ID).SaveX(ctx)
	if _, err = s.syncInternalLocked(ctx); err != nil {
		t.Fatal(err)
	}
	first, err := readUoT(ctx, s.Store.Ent, e.ID, n.ID)
	if err != nil || first == nil || len(first.Entries) != 1 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	if _, err = s.syncInternalLocked(ctx); err != nil {
		t.Fatal(err)
	}
	second, err := readUoT(ctx, s.Store.Ent, e.ID, n.ID)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("transport identity changed", err)
	}
	if _, err := s.uotOutboundForEntry(ctx, e, int(fg.id)); err == nil {
		t.Fatal("entry enabled before receiver acknowledged")
	}
	rev := first.Entries[0].ReceiverRevision
	if err := s.acknowledgeUoT(ctx, first.GateID, rev-1); err != nil {
		t.Fatal(err)
	}
	if p, _ := readUoT(ctx, s.Store.Ent, e.ID, n.ID); p.Entries[0].Ready {
		t.Fatal("stale receiver acknowledgement unlocked entry")
	}
	if err := s.acknowledgeUoT(ctx, first.GateID, rev); err != nil {
		t.Fatal(err)
	}
	readyEntry := s.Store.Ent.Gate.GetX(ctx, first.Entries[0].EntryID)
	if err := s.acknowledgeUoT(ctx, first.GateID, rev); err != nil {
		t.Fatal(err)
	}
	if again := s.Store.Ent.Gate.GetX(ctx, first.Entries[0].EntryID); again.ConfigRevision != readyEntry.ConfigRevision {
		t.Fatal("duplicate acknowledgement advanced entry")
	}
	server, user, err := s.uotEntryKeys(first, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(uotResourceKind)).OnlyX(ctx)
	if strings.Contains(row.String(), server) || strings.Contains(row.String(), user) {
		t.Fatal("unsealed keys")
	}
	g := s.Store.Ent.Gate.GetX(ctx, int(other.id))
	if err = s.checkPort(ctx, g, first.Port, 0); err == nil {
		t.Fatal("node can steal UoT port")
	}
	cfg := contracts.GateConfig{Inbounds: []contracts.Inbound{{ID: int64(n.ID), Tag: nodeTag(n.ID), Kernel: "xray", Protocol: "vless", Port: nodePort(n)}}, Routes: []contracts.Route{{ID: 1, InboundTag: nodeTag(n.ID), OutboundTag: "selected", Domain: "example.test", Priority: 1001}}}
	need := map[string]bool{"xray": true}
	if err = s.compileUoTReceivers(ctx, g, &cfg, need); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Inbounds) != 2 || !need["sing-box"] || len(cfg.Credentials) != 1 || !cfg.Credentials[0].Internal {
		t.Fatal("receiver or internal accounting absent")
	}
	if len(cfg.Routes) != 2 || cfg.Routes[1].Domain != "example.test" || cfg.Routes[1].OutboundTag != "selected" || cfg.Routes[1].Priority != 1001 {
		t.Fatal("receiver bypassed selected routing", cfg.Routes)
	}
	http := s.Store.Ent.Exit.Create().SetGateID(n.GateID).SetTag("receiver-tcp").SetKind(exit.KindHTTP).SetAddress("203.0.113.20").SetPort(8080).SaveX(ctx)
	s.Store.Ent.Route.Create().SetGateID(n.GateID).SetNodeID(n.ID).SetExitID(http.ID).SetDomain("tcp.example.test").SaveX(ctx)
	if _, known := s.exitUDP(ctx, e.ID, map[int]bool{}); known {
		t.Fatal("UoT capability ignored the receiving node's selective routes")
	}
	e.Update().SetEnabled(false).ExecX(ctx)
	if _, err = s.syncInternalLocked(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := readUoT(ctx, s.Store.Ent, e.ID, n.ID); err != nil || p != nil {
		t.Fatal("disabled exit retained transport", err)
	}
}

func followGateApply(t *testing.T, s *Server, g *fakeGate) {
	t.Helper()
	gateWake, unsubGate := s.Store.Notifications.Subscribe("gate:" + itoa(int(g.id)))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
		unsubGate()
	})
	go func() {
		defer close(done)
		// 事件为主，50ms 兜底节拍保证漏掉的唤醒源不会让模拟器停住。
		beat := time.NewTicker(50 * time.Millisecond)
		defer beat.Stop()
		for {
			wake := s.events.wait()
			if ctx.Err() != nil {
				return
			}
			if row, err := s.Store.Ent.Gate.Get(ctx, int(g.id)); err == nil && row.AppliedRevision < row.ConfigRevision {
				_, _ = g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: row.ConfigRevision})
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-gateWake:
			case <-beat.C:
			}
		}
	}()
}

func TestUoTMultiEntryZeroDowntimeAndProbeReuse(t *testing.T) {
	parallelTest(t)
	s, admin, entry1 := setupGate(t)
	ctx := t.Context()
	entry2 := pairFakeGate(t, admin)
	targetA := pairFakeGate(t, admin)
	targetB := pairFakeGate(t, admin)
	for _, g := range []*fakeGate{entry2, targetA, targetB} {
		if code, _ := g.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "g", Arch: "amd64"}); code != 200 {
			t.Fatalf("heartbeat = %d", code)
		}
	}
	for _, gid := range []int{int(entry1.id), int(entry2.id), int(targetA.id), int(targetB.id)} {
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{
			Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
			Tasks:          map[string]int{contracts.ActionChainProbe: 1, contracts.TaskCoreInstall: contracts.TaskVersion},
			ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}
	serveUoTProbeTasks(t, entry1)
	serveUoTProbeTasks(t, entry2)
	followGateApply(t, s, targetA)
	followGateApply(t, s, targetB)

	directA, _ := s.directExit(ctx, s.Store.Ent, int(targetA.id))
	directB, _ := s.directExit(ctx, s.Store.Ent, int(targetB.id))
	nodeA := s.Store.Ent.Node.Create().SetGateID(int(targetA.id)).SetExitID(directA.ID).SetName("targetA").SetKernel("xray").SetProtocol("vless").SetPort(31101).SaveX(ctx)
	nodeB := s.Store.Ent.Node.Create().SetGateID(int(targetB.id)).SetExitID(directB.ID).SetName("targetB").SetKernel("xray").SetProtocol("vless").SetPort(31102).SaveX(ctx)
	sharedExit := s.Store.Ent.Exit.Create().SetRemark("shared").SetTag("shared-node").SetKind(exit.KindNode).SetExitNodeID(nodeA.ID).SaveX(ctx)

	// Bind both entry1 and entry2 to nodeA; targetA confirms READY before binding swap.
	specA := ExitSpec{Kind: "node", NodeID: nodeA.ID}
	for _, gID := range []int{int(entry1.id), int(entry2.id)} {
		gEnt := s.Store.Ent.Gate.GetX(ctx, gID)
		res := s.applyExitOnGate(ctx, sharedExit, gEnt, specA, true)
		if res.Status != "applied" {
			t.Fatalf("applyExitOnGate entry=%d status=%+v", gID, res)
		}
	}

	// Single shared resource (exitID:nodeA.ID) with 1 port and 2 distinct entries + StatsKeys.
	rowA, err := readUoT(ctx, s.Store.Ent, sharedExit.ID, nodeA.ID)
	if err != nil || rowA == nil || len(rowA.Entries) != 2 {
		t.Fatalf("expected 2 shared entries on nodeA, got %+v err=%v", rowA, err)
	}
	if rowA.Entries[0].StatsKey == rowA.Entries[1].StatsKey || rowA.Entries[0].UserKey == rowA.Entries[1].UserKey {
		t.Fatalf("entries share credential or key: %+v", rowA.Entries)
	}

	// probeUoT on READY entry reuses formal receiver with ZERO revision bump on targetA.
	revBeforeProbe := s.Store.Ent.Gate.GetX(ctx, int(targetA.id)).ConfigRevision
	entry1Gate := s.Store.Ent.Gate.GetX(ctx, int(entry1.id))
	if probe, err := s.probeUoT(ctx, entry1Gate, nodeA.ID, sharedExit.ID, false); err != nil || !probe.OK {
		t.Fatalf("probeUoT reuse failed: probe=%+v err=%v", probe, err)
	}
	if revAfterProbe := s.Store.Ent.Gate.GetX(ctx, int(targetA.id)).ConfigRevision; revAfterProbe != revBeforeProbe {
		t.Fatalf("probeUoT mutated receiver revision on READY formal entry: %d -> %d", revBeforeProbe, revAfterProbe)
	}

	// Switch entry3 manually (no auto-ACK on entry3) from nodeA -> nodeB to inspect staggered drain window.
	entry3 := pairFakeGate(t, admin)
	if code, _ := entry3.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "e3", Arch: "amd64"}); code != 200 {
		t.Fatal(code)
	}
	_ = s.Store.Tasks.SetCapabilities(ctx, int(entry3.id), contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
		Tasks:          map[string]int{contracts.ActionChainProbe: 1, contracts.TaskCoreInstall: contracts.TaskVersion},
		ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1},
	})
	serveUoTProbeTasks(t, entry3)
	res3A := s.applyExitOnGate(ctx, sharedExit, s.Store.Ent.Gate.GetX(ctx, int(entry3.id)), specA, true)
	if res3A.Status != "applied" {
		t.Fatalf("entry3 bind nodeA failed: %+v", res3A)
	}
	specB := ExitSpec{Kind: "node", NodeID: nodeB.ID}
	res3B := s.applyExitOnGate(ctx, sharedExit, s.Store.Ent.Gate.GetX(ctx, int(entry3.id)), specB, true)
	if res3B.Status != "applied" {
		t.Fatalf("entry3 bind nodeB failed: %+v", res3B)
	}
	if b, bErr := s.exitBinding(ctx, sharedExit.ID, int(entry3.id)); bErr != nil || b == nil || b.ExitNodeID == nil || *b.ExitNodeID != nodeB.ID {
		t.Fatalf("entry3 binding not switched to nodeB: %+v err=%v", b, bErr)
	}
	rowB, err := readUoT(ctx, s.Store.Ent, sharedExit.ID, nodeB.ID)
	if err != nil || rowB == nil || len(rowB.Entries) != 1 || !rowB.Entries[0].Ready {
		t.Fatalf("targetB entry missing/unready after switchover: %+v err=%v", rowB, err)
	}
	rowADrain, err := readUoT(ctx, s.Store.Ent, sharedExit.ID, nodeA.ID)
	if err != nil || rowADrain == nil {
		t.Fatalf("rowA missing during drain: %v", err)
	}
	_, drainEnt := rowADrain.findEntry(int(entry3.id))
	if drainEnt == nil || drainEnt.DrainUntilRevision == 0 {
		t.Fatalf("expected entry3 draining on nodeA before entry3 ACK, got %+v", rowADrain.Entries)
	}
	// Stale ACK below DrainUntilRevision keeps entry3 alive on nodeA!
	if code, _ := entry3.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: drainEnt.DrainUntilRevision - 1}); code != 200 {
		t.Fatalf("stale state post = %d", code)
	}
	rowAStill, _ := readUoT(ctx, s.Store.Ent, sharedExit.ID, nodeA.ID)
	if _, still := rowAStill.findEntry(int(entry3.id)); still == nil {
		t.Fatal("stale entry ACK prematurely pruned draining entry")
	}
	// nodeA config compilation MUST continue emitting entry3's draining credential until switchRev ACKed!
	cfgA := targetA.config(0)
	var hasEntry3Cred bool
	for _, c := range cfgA.Credentials {
		if c.StatsKey == drainEnt.StatsKey {
			hasEntry3Cred = true
		}
	}
	if !hasEntry3Cred {
		t.Fatalf("nodeA stopped compiling draining credential before entry3 confirmed switchover")
	}
	// Final ACK >= DrainUntilRevision via /api/v1/agent/state prunes ONLY entry3 while keeping entry2 intact!
	if code, _ := entry3.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: drainEnt.DrainUntilRevision}); code != 200 {
		t.Fatalf("final state post = %d", code)
	}
	rowAFinal, _ := readUoT(ctx, s.Store.Ent, sharedExit.ID, nodeA.ID)
	if rowAFinal == nil {
		t.Fatal("nodeA resource deleted when entry2 remained")
	}
	if _, gone := rowAFinal.findEntry(int(entry3.id)); gone != nil {
		t.Fatal("entry3 not pruned after entry ACK >= DrainUntilRevision")
	}
	if _, keep2 := rowAFinal.findEntry(int(entry2.id)); keep2 == nil {
		t.Fatal("entry2 unexpectedly dropped when entry3 finished draining")
	}
}

func TestUoTSwitchToSocks5PreservesReceiverUntilACKAndCleansRevokedAndOffline(t *testing.T) {
	parallelTest(t)
	s, admin, entry := setupGate(t)
	ctx := t.Context()
	target := pairFakeGate(t, admin)
	if code, _ := target.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "target", Arch: "amd64"}); code != 200 {
		t.Fatalf("target heartbeat = %d", code)
	}
	for _, gid := range []int{int(entry.id), int(target.id)} {
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{
			Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
			Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
			ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}
	followGateApply(t, s, target)
	serveUoTProbeTasks(t, entry)

	relayRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(target.id),
		"role":    "relay",
		"name":    "Relay-Switch",
		"exit":    map[string]any{"kind": "freedom"},
	}, 200)
	relayID := int(relayRes["id"].(float64))

	entryNode := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(entry.id),
		"preset":     "ss2022",
		"name":       "Entry-1",
		"skip_probe": true,
		"exit":       map[string]any{"kind": "node", "node_id": relayID},
	}, 200)
	exitID := int(entryNode["exit_id"].(float64))
	exRow := s.Store.Ent.Exit.GetX(ctx, exitID)

	// 1. Offline target cleanup: create an extra offline target node and confirm ensureUoTEntryReady leaves no stale unready entry.
	offTarget := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(offTarget.id)).SetPublicHost("203.0.113.210").ExecX(ctx)
	if err := s.Store.Tasks.SetCapabilities(ctx, int(offTarget.id), contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
		Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
		ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
	}); err != nil {
		t.Fatal(err)
	}
	offRelay := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(offTarget.id),
		"role":    "relay",
		"name":    "Relay-Off",
		"exit":    map[string]any{"kind": "freedom"},
	}, 200)
	offRelayID := int(offRelay["id"].(float64))
	entryGateRow := s.Store.Ent.Gate.GetX(ctx, int(entry.id))
	if _, err := s.ensureUoTEntryReady(ctx, exRow, entryGateRow, offRelayID); err == nil {
		t.Fatal("expected offline error from ensureUoTEntryReady")
	}
	if staleOff, err := readUoT(ctx, s.Store.Ent, exitID, offRelayID); err != nil || staleOff != nil {
		t.Fatalf("expected unready UoT row cleaned immediately after offline fail, got %+v err=%v", staleOff, err)
	}

	// 2. Switch exit away from KindNode to socks5: old UoT entry drains until entry ACKs switchRevision.
	exRow = s.Store.Ent.Exit.UpdateOneID(exitID).SetKind(exit.KindSocks5).ClearExitNodeID().SetAddress("198.51.100.88").SetPort(1080).SaveX(ctx)
	resSwitch := s.applyExitOnGate(ctx, exRow, s.Store.Ent.Gate.GetX(ctx, int(entry.id)), ExitSpec{Kind: "socks5", Address: "198.51.100.88", Port: 1080}, true)
	if resSwitch.Status != "applied" {
		t.Fatalf("switch to socks5 failed: %+v", resSwitch)
	}
	rowDuring, _ := readUoT(ctx, s.Store.Ent, exitID, relayID)
	if rowDuring == nil {
		t.Fatal("UoT receiver dropped before entry ACKed switch away from KindNode")
	}
	_, draining := rowDuring.findEntry(int(entry.id))
	if draining == nil || draining.DrainUntilRevision == 0 {
		t.Fatalf("expected draining entry after switching away from KindNode, got %+v", rowDuring.Entries)
	}
	if _, _, err := s.syncUoT(ctx, s.Store.Ent.Exit.Query().AllX(ctx)); err != nil {
		t.Fatalf("syncUoT during drain failed: %v", err)
	}
	cfgDuring := target.config(0)
	var sawDrainingCred bool
	for _, c := range cfgDuring.Credentials {
		if c.StatsKey == draining.StatsKey {
			sawDrainingCred = true
		}
	}
	if !sawDrainingCred {
		t.Fatal("target Gate missing draining credential before entry ACK")
	}
	if code, _ := entry.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: draining.DrainUntilRevision}); code != 200 {
		t.Fatalf("entry ACK failed: %d", code)
	}
	if rowGone, _ := readUoT(ctx, s.Store.Ent, exitID, relayID); rowGone != nil {
		t.Fatalf("draining UoT row still exists after entry ACK: %+v", rowGone)
	}

	// 3. Revoking a receiver Gate allows syncUoT to clean up its UoT resource row without gate_not_active.
	s.Store.Ent.Resource.Create().
		SetKind(uotResourceKind).
		SetKey(uotFormalKey(exitID, offRelayID)).
		SetOwnerID(int(offTarget.id)).
		SetData(map[string]any{
			"exit_id":    exitID,
			"node_id":    offRelayID,
			"gate_id":    int(offTarget.id),
			"port":       40001,
			"server_key": "dummy",
			"entries":    []map[string]any{{"entry_id": int(entry.id), "user_key": "dummy", "stats_key": "exitx-dummy", "ready": true}},
		}).
		SaveX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(offTarget.id)).SetStatus(gate.StatusRevoked).ExecX(ctx)
	if _, _, err := s.syncUoT(ctx, s.Store.Ent.Exit.Query().AllX(ctx)); err != nil {
		t.Fatalf("syncUoT failed cleaning revoked receiver Gate: %v", err)
	}
	if cleaned, err := readUoT(ctx, s.Store.Ent, exitID, offRelayID); err != nil || cleaned != nil {
		t.Fatalf("expected revoked receiver UoT row cleaned, got %+v err=%v", cleaned, err)
	}
}

func TestUoTSyncAllReconcilesFailedSwitchProvisioningReadyCredsAndRevokedBindings(t *testing.T) {
	parallelTest(t)
	s, admin, entry1 := setupGate(t)
	ctx := t.Context()
	entry2 := pairFakeGate(t, admin)
	target1 := pairFakeGate(t, admin)
	target2 := pairFakeGate(t, admin)
	for _, g := range []*fakeGate{entry2, target1, target2} {
		if code, _ := g.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "g-" + itoa(int(g.id)), Arch: "amd64"}); code != 200 {
			t.Fatalf("heartbeat gate %d = %d", g.id, code)
		}
	}
	for _, gid := range []int{int(entry1.id), int(entry2.id), int(target1.id), int(target2.id)} {
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{
			Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
			Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
			ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}
	followGateApply(t, s, target1)
	followGateApply(t, s, target2)

	probeHandler := map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(a contracts.Action) contracts.ActionResult {
			if addr, _ := a.Payload["address"].(string); addr == "198.51.100.250" {
				return contracts.ActionResult{OK: false, Error: "socks5 connect failed"}
			}
			return contracts.ActionResult{OK: true, Result: map[string]any{"mode": "proxy", "latency_ms": 5, "exit_ip": "198.51.100.90", "udp": true}}
		},
	}
	entry1.serveActions(t, s, probeHandler)
	entry2.serveActions(t, s, probeHandler)

	relay1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(target1.id),
		"role":    "relay",
		"name":    "Relay-1",
		"exit":    map[string]any{"kind": "freedom"},
	}, 200)
	relay1ID := int(relay1["id"].(float64))

	relay2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(target2.id),
		"role":    "relay",
		"name":    "Relay-2",
		"exit":    map[string]any{"kind": "freedom"},
	}, 200)
	relay2ID := int(relay2["id"].(float64))

	// Create shared node exit attached cleanly to entry1 -> relay1.
	entry1Node := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(entry1.id),
		"preset":  "ss2022",
		"name":    "Entry-1",
		"exit":    map[string]any{"kind": "node", "node_id": relay1ID},
	}, 200)
	exitID := int(entry1Node["exit_id"].(float64))
	eRow := s.Store.Ent.Exit.GetX(ctx, exitID)

	// 1. [P1 #3] Switch exit desired kind to socks5 whose probe FAILS: ExitBinding remains KindNode,
	// and entry1 has AppliedRevision == ConfigRevision. Real s.SyncAll must keep entry1's UoT entry & cred.
	eRow = s.Store.Ent.Exit.UpdateOneID(exitID).SetKind(exit.KindSocks5).ClearExitNodeID().SetAddress("198.51.100.250").SetPort(1080).SaveX(ctx)
	resFail := s.applyExitOnGate(ctx, eRow, s.Store.Ent.Gate.GetX(ctx, int(entry1.id)), ExitSpec{Kind: "socks5", Address: "198.51.100.250", Port: 1080}, true)
	if resFail.Status == "applied" {
		t.Fatalf("expected failed socks5 switch, got %+v", resFail)
	}
	g1Now := s.Store.Ent.Gate.GetX(ctx, int(entry1.id))
	if code, _ := entry1.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: g1Now.ConfigRevision}); code != 200 {
		t.Fatalf("entry1 state post = %d", code)
	}
	if err := s.SyncAll(ctx); err != nil {
		t.Fatalf("SyncAll during failed socks5 switch: %v", err)
	}
	rowAfterSwitchFail, err := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	if err != nil || rowAfterSwitchFail == nil {
		t.Fatalf("expected formal UoT row preserved after failed socks5 switch, got %+v err=%v", rowAfterSwitchFail, err)
	}
	_, ent1 := rowAfterSwitchFail.findEntry(int(entry1.id))
	if ent1 == nil {
		t.Fatalf("expected entry1 preserved in UoT row after SyncAll")
	}
	if exists, qErr := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(relay1ID), credential.StatsKeyEQ(ent1.StatsKey), credential.InternalEQ(true)).Exist(ctx); qErr != nil || !exists {
		t.Fatalf("expected internal credential %s preserved after SyncAll, exists=%v err=%v", ent1.StatsKey, exists, qErr)
	}

	// 2. [P1 #4a] Provision entry2 without committing ExitBinding yet: receiver ACKs -> Ready=true,
	// ProvisioningAt!=nil. SyncAll must preserve both entry2 and its cred while ProvisioningAt lease is active,
	// then cleanupUoT removes the uncommitted entry & next SyncAll prunes its orphaned credential.
	cleanup2, err := s.ensureUoTEntryReady(ctx, eRow, s.Store.Ent.Gate.GetX(ctx, int(entry2.id)), relay1ID)
	if err != nil {
		t.Fatalf("ensureUoTEntryReady(entry2) = %v", err)
	}
	rowProv, _ := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	_, ent2Prov := rowProv.findEntry(int(entry2.id))
	if ent2Prov == nil || !ent2Prov.Ready || ent2Prov.ProvisioningAt == nil {
		t.Fatalf("expected Ready=true & ProvisioningAt!=nil before commit, got %+v", ent2Prov)
	}
	if err := s.SyncAll(ctx); err != nil {
		t.Fatalf("SyncAll while Ready uncommitted entry is provisioning: %v", err)
	}
	rowProvStill, _ := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	_, ent2Still := rowProvStill.findEntry(int(entry2.id))
	if ent2Still == nil || !ent2Still.Ready {
		t.Fatalf("SyncAll dropped Ready uncommitted provisioning entry: %+v", rowProvStill)
	}
	if exists, qErr := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(relay1ID), credential.StatsKeyEQ(ent2Still.StatsKey), credential.InternalEQ(true)).Exist(ctx); qErr != nil || !exists {
		t.Fatalf("SyncAll dropped provisioning credential %s", ent2Still.StatsKey)
	}
	cleanup2()
	rowAfterClean, _ := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	if rowAfterClean == nil {
		t.Fatal("row unexpectedly deleted while entry1 remained")
	}
	if _, gone := rowAfterClean.findEntry(int(entry2.id)); gone != nil {
		t.Fatalf("cleanup2 failed to remove Ready uncommitted entry2: %+v", gone)
	}
	if err := s.SyncAll(ctx); err != nil {
		t.Fatalf("SyncAll after cleanup2: %v", err)
	}
	if exists, _ := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(relay1ID), credential.StatsKeyEQ(ent2Still.StatsKey), credential.InternalEQ(true)).Exist(ctx); exists {
		t.Fatalf("expected unreferenced credential %s deleted after cleanup2+SyncAll", ent2Still.StatsKey)
	}

	// 3. [P1 #4b] deleteUnusedUoTCredential retains live UoT cred and deletes genuinely unreferenced one.
	liveCred, err := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(relay1ID), credential.StatsKeyEQ(ent1.StatsKey), credential.InternalEQ(true)).Only(ctx)
	if err != nil {
		t.Fatalf("query live cred: %v", err)
	}
	if deleted, delErr := s.deleteUnusedUoTCredential(ctx, liveCred); delErr != nil || deleted {
		t.Fatalf("deleteUnusedUoTCredential must keep live UoT cred, deleted=%v err=%v", deleted, delErr)
	}
	orphanCred := s.Store.Ent.Credential.Create().SetNodeID(relay1ID).SetStatsKey("exitx-9999-n9999-g9999").SetUUID("u").SetPassword("p").SetInternal(true).SaveX(ctx)
	if deleted, delErr := s.deleteUnusedUoTCredential(ctx, orphanCred); delErr != nil || !deleted {
		t.Fatalf("deleteUnusedUoTCredential must delete unreferenced cred, deleted=%v err=%v", deleted, delErr)
	}

	// 4. Commit entry2 -> relay1, then bind to working socks5 and verify SyncAll preserves DrainUntilRevision before ACK.
	eNodeRow := s.Store.Ent.Exit.UpdateOneID(exitID).SetKind(exit.KindNode).SetExitNodeID(relay1ID).SetAddress("").SetPort(0).SaveX(ctx)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(entry2.id),
		"preset":  "ss2022",
		"name":    "Entry-2-Relay1",
		"exit_id": exitID,
	}, 200)
	// First ensure entry2's binding uses KindNode -> relay1 cleanly via applyExitOnGate.
	if resBind := s.applyExitOnGate(ctx, eNodeRow, s.Store.Ent.Gate.GetX(ctx, int(entry2.id)), ExitSpec{Kind: "node", NodeID: relay1ID}, true); resBind.Status != "applied" {
		t.Fatalf("bind entry2 to relay1 failed: %+v", resBind)
	}
	rowClearProv, _ := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	if _, e2Clr := rowClearProv.findEntry(int(entry2.id)); e2Clr == nil || e2Clr.ProvisioningAt != nil {
		t.Fatalf("expected ProvisioningAt cleared after applyExitOnGate commit, got %+v", e2Clr)
	}
	eSocksOK := s.Store.Ent.Exit.UpdateOneID(exitID).SetKind(exit.KindSocks5).ClearExitNodeID().SetAddress("198.51.100.88").SetPort(1080).SaveX(ctx)
	if resDrain := s.applyExitOnGate(ctx, eSocksOK, s.Store.Ent.Gate.GetX(ctx, int(entry2.id)), ExitSpec{Kind: "socks5", Address: "198.51.100.88", Port: 1080}, true); resDrain.Status != "applied" {
		t.Fatalf("switch entry2 to socks5 failed: %+v", resDrain)
	}
	rowPreSync, _ := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	_, e2PreSync := rowPreSync.findEntry(int(entry2.id))
	if e2PreSync == nil || e2PreSync.DrainUntilRevision == 0 {
		t.Fatalf("expected DrainUntilRevision set before SyncAll, got %+v", e2PreSync)
	}
	if err := s.SyncAll(ctx); err != nil {
		t.Fatalf("SyncAll during active drain: %v", err)
	}
	rowPostSync, _ := readUoT(ctx, s.Store.Ent, exitID, relay1ID)
	_, e2PostSync := rowPostSync.findEntry(int(entry2.id))
	if e2PostSync == nil || e2PostSync.DrainUntilRevision != e2PreSync.DrainUntilRevision {
		t.Fatalf("SyncAll altered DrainUntilRevision: before=%+v after=%+v", e2PreSync, e2PostSync)
	}
	if code, _ := entry2.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: e2PostSync.DrainUntilRevision}); code != 200 {
		t.Fatalf("entry2 drain ack = %d", code)
	}

	// 5. [P1 #5] Revoke receiver Gate (target2) WITH live ExitBinding(KindNode) pointing to relay2;
	// real SyncAll must succeed (no gate_not_active) and clean up relay2's UoT row & credential.
	ex2Res := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":    "node",
		"node_id": relay2ID,
		"remark":  "To-Relay2",
	}, 200)
	ex2ID := int(ex2Res["id"].(float64))
	ex2Row := s.Store.Ent.Exit.GetX(ctx, ex2ID)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(entry2.id),
		"preset":     "ss2022",
		"name":       "Entry-2-Relay2",
		"exit_id":    ex2ID,
		"skip_probe": true,
	}, 200)
	if resBind2 := s.applyExitOnGate(ctx, ex2Row, s.Store.Ent.Gate.GetX(ctx, int(entry2.id)), ExitSpec{Kind: "node", NodeID: relay2ID}, true); resBind2.Status != "applied" {
		t.Fatalf("bind entry2 to relay2 failed: %+v", resBind2)
	}
	if bCnt := s.Store.Ent.ExitBinding.Query().Where(exitbinding.ExitIDEQ(ex2ID), exitbinding.GateIDEQ(int(entry2.id))).CountX(ctx); bCnt != 1 {
		t.Fatalf("expected live ExitBinding for ex2, count=%d", bCnt)
	}
	s.Store.Ent.Gate.UpdateOneID(int(target2.id)).SetStatus(gate.StatusRevoked).ExecX(ctx)
	if err := s.SyncAll(ctx); err != nil {
		t.Fatalf("SyncAll with revoked receiver gate having live ExitBinding failed: %v", err)
	}
	if row2, err := readUoT(ctx, s.Store.Ent, ex2ID, relay2ID); err != nil || row2 != nil {
		t.Fatalf("expected relay2 UoT row deleted on revoked gate, got %+v err=%v", row2, err)
	}
	if cnt, err := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(relay2ID), credential.InternalEQ(true)).Count(ctx); err != nil || cnt != 0 {
		t.Fatalf("expected relay2 internal UoT credentials cleaned on revoked gate, cnt=%d err=%v", cnt, err)
	}
}

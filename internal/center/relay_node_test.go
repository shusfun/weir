package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

func TestRelayNodeCreationCompilationAuthAndViews(t *testing.T) {
	parallelTest(t)
	s, admin, entry := setupGate(t)
	ctx := t.Context()
	backend := pairFakeGate(t, admin)
	if code, _ := backend.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "backend", Arch: "amd64"}); code != 200 {
		t.Fatalf("backend heartbeat = %d", code)
	}
	for _, gid := range []int{int(entry.id), int(backend.id)} {
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{
			Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
			Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
			ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}
	followGateApply(t, s, backend)
	serveUoTProbeTasks(t, entry)

	// Reject public listener fields or user assignments on relay create.
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(backend.id),
		"role":    "relay",
		"port":    20001,
	}, 400)
	u := s.Store.Ent.User.Create().SetEmail("client@example.test").SetPasswordHash("x").SetAllNodes(false).SaveX(ctx)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":  int(backend.id),
		"role":     "relay",
		"user_ids": []int{u.ID},
	}, 400)

	// Dry-run works without port allocation.
	dry := mustJSON(t, admin, "POST", "/api/v1/admin/nodes?dry_run=1", map[string]any{
		"gate_id": int(backend.id),
		"role":    "relay",
		"name":    "隐藏落地",
	}, 200)
	if pin, _ := dry["pin"].(map[string]any); len(pin) != 0 {
		t.Fatalf("relay dry_run unexpectedly pinned port: %+v", dry)
	}

	// Create two relay nodes on the SAME Gate cleanly (both port = nil).
	r1Resp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(backend.id),
		"role":    "relay",
		"name":    "隐藏落地-1",
	}, 200)
	r1ID := int(r1Resp["id"].(float64))
	r2Resp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(backend.id),
		"role":    "relay",
		"name":    "隐藏落地-2",
	}, 200)
	r2ID := int(r2Resp["id"].(float64))

	r1 := s.Store.Ent.Node.GetX(ctx, r1ID)
	r2 := s.Store.Ent.Node.GetX(ctx, r2ID)
	if r1.Role != node.RoleRelay || r1.Port != nil || r2.Port != nil {
		t.Fatalf("unexpected relay DB state: r1=%+v r2=%+v", r1, r2)
	}
	if r1Resp["role"] != "relay" || r1Resp["port"] != nil {
		t.Fatalf("unexpected relay API view: %+v", r1Resp)
	}

	// Role is immutable on PATCH, and public fields are rejected.
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(r1ID), map[string]any{"role": "client"}, 409)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(r1ID), map[string]any{"port": 23456}, 400)

	// Public client test is rejected; reach_probe skips relay nodes; after Gate applies revision, object_state is ok/ready.
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes/"+itoa(r1ID)+"/test", nil, 400)
	s.checkReachabilitiesNow(ctx, []int{r1ID}, 0)
	if _, ok := s.loadReach(ctx, r1ID); ok {
		t.Fatal("reach_probe ran on relay node")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		gCur := s.Store.Ent.Gate.GetX(ctx, int(backend.id))
		st := s.nodeObjectState(ctx, r1, gCur)
		if st.Status == "ok" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay object_state should become ok/ready after gate apply, got %+v", st)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Cannot authorize relay node to normal users via node_ids, applyPlan, nodeCatalog, or putCatalogGrants.
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(u.ID), map[string]any{"node_ids": []int{r1ID}}, 400)
	cat := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(u.ID)+"/node-catalog", nil, 200)
	catBytes, _ := json.Marshal(cat["items"])
	if strings.Contains(string(catBytes), "node:"+itoa(r1ID)) {
		t.Fatalf("relay node appeared in nodeCatalog: %s", catBytes)
	}
	uFull := s.Store.Ent.User.Create().SetEmail("all@example.test").SetPasswordHash("x").SetAllNodes(true).SaveX(ctx)
	authorized, err := s.userNodeIDs(ctx, uFull)
	if err != nil {
		t.Fatal(err)
	}
	if authorized[r1ID] != nil || authorized[r2ID] != nil {
		t.Fatalf("userNodeIDs exposed relay nodes to AllNodes user: %+v", authorized)
	}

	// Create entry client node on entry Gate pointing via relay node r1, plus HTTP default + selective HTTP rule on r1.
	httpDefault := s.Store.Ent.Exit.Create().SetGateID(int(backend.id)).SetTag("relay-http-def").SetKind(exit.KindHTTP).SetAddress("203.0.113.49").SetPort(8080).SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().SetExitID(httpDefault.ID).SetGateID(int(backend.id)).SetKind("http").SetAddress("203.0.113.49").SetPort(8080).ExecX(ctx)
	r1 = r1.Update().SetExitID(httpDefault.ID).SaveX(ctx)
	httpExit := s.Store.Ent.Exit.Create().SetGateID(int(backend.id)).SetTag("relay-http").SetKind(exit.KindHTTP).SetAddress("203.0.113.50").SetPort(8080).SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().SetExitID(httpExit.ID).SetGateID(int(backend.id)).SetKind("http").SetAddress("203.0.113.50").SetPort(8080).ExecX(ctx)
	s.Store.Ent.Route.Create().SetGateID(int(backend.id)).SetNodeID(r1.ID).SetExitID(httpExit.ID).SetDomain("tcp-only.example.test").SaveX(ctx)

	entryNodeResp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(entry.id),
		"preset":     "vless-reality",
		"name":       "HK入口",
		"skip_probe": true,
		"user_ids":   []int{u.ID},
		"exit":       map[string]any{"kind": "node", "node_id": r1ID},
	}, 200)
	entryNodeID := int(entryNodeResp["id"].(float64))
	_ = entryNodeID

	// Two-stage compilation on backend Gate:
	// ZERO public inbound emitted for r1/r2, while UoT sing-box receiver compiles with reject_udp and selective route!
	backendGateEnt := s.Store.Ent.Gate.GetX(ctx, int(backend.id))
	cfg, err := s.compileGateConfig(ctx, backendGateEnt)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range cfg.Inbounds {
		if in.ID == int64(r1ID) || in.ID == int64(r2ID) {
			t.Fatalf("relay node leaked public inbound: %+v", in)
		}
	}
	var uotInbound *contracts.Inbound
	for i := range cfg.Inbounds {
		if strings.HasPrefix(cfg.Inbounds[i].Tag, "weir-uot-") {
			uotInbound = &cfg.Inbounds[i]
		}
	}
	if uotInbound == nil {
		t.Fatalf("missing sing-box UoT receiver on backend relay Gate: inbounds=%+v", cfg.Inbounds)
	}
	if uotInbound.Settings["reject_udp"] != true {
		t.Fatalf("expected reject_udp propagated from relay selective HTTP route, got %+v", uotInbound.Settings)
	}
	var hasRelayRule, hasOrphanTag bool
	for _, r := range cfg.Routes {
		if r.InboundTag == nodeTag(r1.ID) {
			hasOrphanTag = true
		}
		if r.InboundTag == uotInbound.Tag && r.Domain == "tcp-only.example.test" && strings.HasPrefix(r.OutboundTag, "rule-") {
			hasRelayRule = true
		}
	}
	if hasOrphanTag || !hasRelayRule {
		t.Fatalf("routes compilation invalid: hasOrphanTag=%v hasRelayRule=%v routes=%+v", hasOrphanTag, hasRelayRule, cfg.Routes)
	}

	// Admin topology exposes relay role clearly; normal user linkmap redacts hidden backend Gate completely.
	topo := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(int(backend.id))+"/topology", nil, 200)
	topoBytes, _ := json.Marshal(topo["nodes"])
	if !strings.Contains(string(topoBytes), `"role":"relay"`) {
		t.Fatalf("admin topology missing relay role: %s", topoBytes)
	}

	userMap, err := s.buildLinkMap(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, mg := range userMap.Gates {
		if mg.ID == int(backend.id) {
			t.Fatalf("normal user linkmap leaked hidden backend relay Gate: %+v", mg)
		}
	}
	for _, me := range userMap.Exits {
		if me.ToGate != 0 {
			t.Fatalf("normal user linkmap leaked ToGate in exit: %+v", me)
		}
	}
	adminMap, err := s.buildLinkMap(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sawRelayInAdmin bool
	for _, mg := range adminMap.Gates {
		for _, mn := range mg.Nodes {
			if mn.ID == r1ID && mn.Role == "relay" {
				sawRelayInAdmin = true
			}
		}
	}
	if !sawRelayInAdmin {
		t.Fatalf("admin linkmap missing relay node role: %+v", adminMap.Gates)
	}

	// Relay node detail & list expose relay_refs, relay_exit_id, relay_remark.
	relayList := mustJSON(t, admin, "GET", "/api/v1/admin/nodes", nil, 200)["items"].([]any)
	var relayItem map[string]any
	for _, raw := range relayList {
		m := raw.(map[string]any)
		if int(m["id"].(float64)) == r1ID {
			relayItem = m
			break
		}
	}
	if relayItem == nil || relayItem["relay_exit_id"] == nil {
		t.Fatalf("relay item missing relay_exit_id in /admin/nodes: %v", relayItem)
	}
	refs := relayItem["relay_refs"].([]any)
	if len(refs) == 0 || refs[0].(map[string]any)["node_id"] != float64(entryNodeID) || refs[0].(map[string]any)["gate_online"] != true {
		t.Fatalf("unexpected relay_refs in list: %v", refs)
	}
	relayExitID := int(relayItem["relay_exit_id"].(float64))
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(relayExitID), map[string]any{"remark": "东京落地备注"}, 200)
	relaySingle := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(r1ID), nil, 200)
	if relaySingle["relay_remark"] != "东京落地备注" || len(relaySingle["relay_refs"].([]any)) == 0 {
		t.Fatalf("unexpected relay single view after remark patch: %v", relaySingle)
	}
}

func TestRelayNodeCreatesExitBindingImmediately(t *testing.T) {
	parallelTest(t)
	s, admin, backend := setupGate(t)
	ctx := t.Context()
	if err := s.Store.Tasks.SetCapabilities(ctx, int(backend.id), contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
		Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
		ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
	}); err != nil {
		t.Fatal(err)
	}
	serveUoTProbeTasks(t, backend)

	res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(backend.id),
		"role":    "relay",
		"name":    "Relay-With-Socks",
		"exit": map[string]any{
			"kind":    "socks5",
			"remark":  "DirectUpstreamSocks",
			"address": "198.51.100.77",
			"port":    1080,
		},
	}, 200)
	exitID := int(res["exit_id"].(float64))
	if b, err := s.exitBinding(ctx, exitID, int(backend.id)); err != nil || b == nil {
		t.Fatalf("expected ExitBinding created with relay node, got %v err=%v", b, err)
	}
	cfg := backend.config(0)
	var sawSocks bool
	for _, ob := range cfg.Outbounds {
		if ob.ID == int64(exitID) {
			if ob.Protocol == "blackhole" {
				t.Fatalf("relay exit compiled to blackhole due to missing ExitBinding: %+v", ob)
			}
			if ob.Protocol == "socks" || ob.Protocol == "socks5" {
				sawSocks = true
			}
		}
	}
	if !sawSocks {
		t.Fatalf("expected socks5 outbound in relay config, got %+v", cfg.Outbounds)
	}
}

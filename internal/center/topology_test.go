package center

import (
	"github.com/shusfun/weir/packages/contracts"
	"testing"
)

func TestGateTopologyUsersNodesRoutesExits(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	followProbeRevisions(t, s)
	g.serveActions(t, s, nil)
	gid := itoa(int(g.id))
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "topo@example.test", "name": "小明"}, 200)
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "blackhole", "remark": "拦截"}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+gid+"/routes", map[string]any{"exit_id": ex["id"], "domain": "example.org", "ip": "203.0.113.0/24", "priority": 10, "user_id": u["id"]}, 200)
	// Authorized user without any credentials yet.
	noCred := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "nocred@example.test", "name": "未建凭据用户", "all_nodes": false}, 200)
	noCredID := itoa(int(noCred["id"].(float64)))
	s.Store.Ent.User.UpdateOneID(int(noCred["id"].(float64))).SetNodeIds([]int{int(n["id"].(float64))}).ExecX(t.Context())

	v := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+gid+"/topology", nil, 200)
	kinds, links := map[string]int{}, map[string]string{}
	byNodeID := map[string]map[string]any{}
	for _, raw := range v["nodes"].([]any) {
		m := raw.(map[string]any)
		kinds[m["kind"].(string)]++
		byNodeID[m["id"].(string)] = m
		if l, _ := m["link"].(string); l != "" {
			links[m["id"].(string)] = l
		}
	}
	// 用户 + 有默认链接的管理员 + 已授权未建凭据用户
	if kinds["user"] != 3 || kinds["node"] != 1 || kinds["route"] != 1 || kinds["exit"] != 2 {
		t.Fatalf("topology nodes = %v", v["nodes"])
	}
	uid, nid := itoa(int(u["id"].(float64))), itoa(int(n["id"].(float64)))
	if links["user-"+uid] != "/users?user="+uid {
		t.Fatalf("user link = %v", links)
	}
	if nc := byNodeID["user-"+noCredID]; nc == nil || nc["has_credential"] != false || nc["object_type"] != "user" {
		t.Fatalf("expected authorized user without credential: %v", nc)
	}
	if uNode := byNodeID["user-"+uid]; uNode == nil || uNode["has_credential"] != true || uNode["enabled"] != true {
		t.Fatalf("expected credentialed user: %v", uNode)
	}
	edgeMap := map[string]map[string]any{}
	for _, raw := range v["edges"].([]any) {
		e := raw.(map[string]any)
		edgeMap[e["from"].(string)+">"+e["to"].(string)] = e
	}
	if e := edgeMap["user-"+uid+">node-"+nid]; e == nil || e["kind"] != "grant" || e["enabled"] != true {
		t.Fatalf("grant edge mismatch: %v", e)
	}
	if e := edgeMap["user-"+noCredID+">node-"+nid]; e == nil || e["kind"] != "grant" || e["label"] != "未建凭据" {
		t.Fatalf("no-cred grant edge mismatch: %v", e)
	}
	if e := edgeMap["node-"+nid+">"+exitOwner(int(n["exit_id"].(float64)))]; e == nil || e["kind"] != "default" || e["priority"] != float64(nodeRouteBase) {
		t.Fatalf("default edge mismatch: %v", e)
	}
	if links["node-"+nid] != "/gates?node="+nid {
		t.Fatalf("node link = %v", links)
	}
	// Check route node keeps both domain and IP and links to new routes view.
	var routeNode map[string]any
	for _, m := range byNodeID {
		if m["object_type"] == "route" {
			routeNode = m
			break
		}
	}
	if routeNode == nil || routeNode["link"] != "/gates?gate="+gid+"&view=routes" || routeNode["enabled"] != true {
		t.Fatalf("route node mismatch: %v", routeNode)
	}
	rLabel := routeNode["label"].(string)
	if rLabel != "域名 example.org · IP 203.0.113.0/24" {
		t.Fatalf("route label dropped IP or domain: %q", rLabel)
	}
	if e := edgeMap["user-"+uid+">"+routeNode["id"].(string)]; e == nil || e["kind"] != "route" || e["priority"] != float64(adminRouteBase+10) {
		t.Fatalf("missing user->route edge: %v", v["edges"])
	}

	// 用户链路与跨 VPS 节点出口共用出口身份，入口统一跳转 /proxies?exit=。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+uid, map[string]any{"allow_chain": true}, 200)
	ch := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+uid+"/chains", map[string]any{"name": "家里", "entry_node_id": n["id"], "exit": map[string]any{"kind": "socks5", "address": "203.0.113.5", "port": 1080}, "skip_probe": true}, 200)
	chDisabled := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+uid+"/chains", map[string]any{"name": "停用链", "entry_node_id": n["id"], "exit": map[string]any{"kind": "socks5", "address": "203.0.113.6", "port": 1080}, "skip_probe": true}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+uid+"/chains/"+itoa(int(chDisabled["id"].(float64))), map[string]any{"enabled": false}, 200)

	eg := pairFakeGate(t, admin)
	eg.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Arch: "amd64"})
	for _, gate := range []*fakeGate{g, eg} {
		if err := s.Store.Tasks.SetCapabilities(t.Context(), int(gate.id), contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1}, ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	serveUoTProbeTasks(t, g)
	rx := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(eg.id), "preset": "vless-reality", "skip_probe": true}, 200)
	via := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true, "exit": map[string]any{"kind": "node", "node_id": rx["id"]}}, 200)
	xExitID := int(via["exit_id"].(float64))
	xid := exitOwner(xExitID)
	v = mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+gid+"/topology", nil, 200)
	byID := map[string]map[string]any{}
	for _, raw := range v["nodes"].([]any) {
		m := raw.(map[string]any)
		byID[m["id"].(string)] = m
	}
	cid := itoa(int(ch["id"].(float64)))
	disCid := itoa(int(chDisabled["id"].(float64)))
	ceid := exitOwner(int(ch["exit_id"].(float64)))
	if c := byID["chain-"+cid]; c == nil || c["kind"] != "route" || c["object_type"] != "chain" || c["enabled"] != true || c["link"] != "/users?user="+uid+"&detail_tab=chains" || byID[ceid]["sub"] != "SOCKS5 代理" {
		t.Fatalf("user chain missing/invalid in topology: %v", v["nodes"])
	}
	if dc := byID["chain-"+disCid]; dc == nil || dc["enabled"] != false {
		t.Fatalf("disabled chain must carry enabled=false: %v", dc)
	}
	if x := byID[xid]; x == nil || x["sub"] != "另一台 VPS" || x["link"] != "/proxies?exit="+itoa(xExitID) || x["to_node"] != rx["id"] || x["to_gate"] != float64(eg.id) {
		t.Fatalf("relay exit mismatch = %v", x)
	}
	edges := map[string]map[string]any{}
	for _, raw := range v["edges"].([]any) {
		e := raw.(map[string]any)
		edges[e["from"].(string)+">"+e["to"].(string)] = e
	}
	vid := itoa(int(via["id"].(float64)))
	for _, k := range []string{"user-" + uid + ">chain-" + cid, "node-" + nid + ">chain-" + cid, "chain-" + cid + ">" + ceid, "node-" + vid + ">" + xid} {
		if edges[k] == nil {
			t.Fatalf("missing edge %s in %v", k, v["edges"])
		}
	}
	if edges["node-"+vid+">"+xid]["kind"] != "relay" {
		t.Fatalf("expected relay edge kind: %v", edges["node-"+vid+">"+xid])
	}
	if edges["user-"+uid+">chain-"+cid]["kind"] != "chain" || edges["user-"+uid+">chain-"+cid]["priority"] != float64(0) {
		t.Fatalf("expected chain edge priority 0: %v", edges["user-"+uid+">chain-"+cid])
	}
	if edges["node-"+nid+">chain-"+disCid]["enabled"] != false {
		t.Fatalf("expected disabled chain edge enabled=false: %v", edges["node-"+nid+">chain-"+disCid])
	}
}

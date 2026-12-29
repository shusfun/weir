package center

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/subsnapshot"
	"github.com/shusfun/weir/internal/subout"
)

// 订阅预演保存类用例：快照覆盖恢复与清除、保护主机拒绝及机场分组路由。

func TestSnapshotOverrideRestoresDisabledProtocols(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "name": "node-ss", "skip_probe": true,
	}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "name": "node-vless", "skip_probe": true,
	}, 200)

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "ov-dis@example.test", "password": "Passw0rd-ovDis", "all_nodes": true,
	}, 200)
	uid := int(uResp["id"].(float64))
	tok := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(ctx).Token
	owner := login(t, s, "ov-dis@example.test", "Passw0rd-ovDis")

	// 1. 拉取初始订阅（此时 Disabled 为空，两个协议都在），捕获快照 1。
	w1 := owner.do("GET", "/sub/"+tok+"?target=clash", nil, nil)
	if w1.Code != 200 {
		t.Fatalf("initial pull failed: %d %s", w1.Code, w1.Body.String())
	}
	snaps := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uid)).AllX(ctx)
	if len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot, got %d", len(snaps))
	}
	snapDisabledNone := snaps[0].ID

	// 2. 通过 PUT /api/v1/proxy 禁用其中一个协议，再拉一次捕获快照 2。
	view := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	types := view["types"].([]any)
	var ssKey string
	for _, item := range types {
		m := item.(map[string]any)
		k := m["key"].(string)
		if strings.Contains(k, "shadowsocks") || strings.HasPrefix(k, "ss") {
			ssKey = k
			break
		}
	}
	if ssKey == "" {
		t.Fatalf("ss type key not found in %#v", types)
	}
	pol := view["policy"].(map[string]any)
	rev := int(pol["revision"].(float64))
	auto := pol["auto"].(map[string]any)
	mustJSON(t, owner, "PUT", "/api/v1/proxy", map[string]any{
		"revision": rev,
		"disabled": []string{ssKey},
		"auto":     auto,
	}, 200)

	w2 := owner.do("GET", "/sub/"+tok+"?target=clash", nil, nil)
	if w2.Code != 200 {
		t.Fatalf("disabled pull failed: %d %s", w2.Code, w2.Body.String())
	}
	if strings.Contains(w2.Body.String(), "type: ss") {
		t.Fatalf("expected ss node filtered out when disabled, got:\n%s", w2.Body.String())
	}

	// 3. 恢复快照 1（Disabled 为空）：期望 ss 节点重新出现！
	//    修前 sub_names.go:297 直接读 loadPolicy(u).Disabled（仍含 ssKey），导致 ss 节点缺失。
	mustJSON(t, owner, "POST", "/api/v1/me/subscription/snapshots/"+itoa(snapDisabledNone)+"/restore", nil, 200)

	w3 := owner.do("GET", "/sub/"+tok+"?target=clash", nil, nil)
	if w3.Code != 200 {
		t.Fatalf("restored pull failed: %d %s", w3.Code, w3.Body.String())
	}
	if !strings.Contains(w3.Body.String(), "type: ss") {
		t.Fatalf("expected ss node restored by snapshot override (Disabled=[]), got:\n%s", w3.Body.String())
	}
}

func TestProtectedDirectRejectedInDryRun(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	stubSubCheckOK(s)

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true,
	}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "prot-dry@example.test", "password": "Passw0rd-prot", "all_nodes": true,
	}, 200)
	owner := login(t, s, "prot-dry@example.test", "Passw0rd-prot")
	view := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	rev := int(view["policy"].(map[string]any)["revision"].(float64))

	dbBefore := captureImpactDBSnapshot(t, s)
	// PUT /api/v1/proxy/custom?dryRun=true
	respPut := mustJSON(t, owner, "PUT", "/api/v1/proxy/custom?dryRun=true", map[string]any{
		"revision": rev,
		"source":   "DOMAIN,weir.example.net,DIRECT",
		"entries": []map[string]any{
			{"id": "p1", "kind": "domain", "value": "weir.example.net", "target": "direct", "enabled": true},
		},
	}, 422)
	assertProtectedDirect422(t, respPut)

	// POST /api/v1/proxy/custom/append?dryRun=true
	respAppend := mustJSON(t, owner, "POST", "/api/v1/proxy/custom/append?dryRun=true", map[string]any{
		"revision": rev,
		"source":   "DOMAIN,weir.example.net,DIRECT",
		"target":   "direct",
	}, 422)
	assertProtectedDirect422(t, respAppend)

	assertImpactDBUnchanged(t, dbBefore, captureImpactDBSnapshot(t, s))
}

func TestSaveClearsSnapshotOverride(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	stubSubCheckOK(s)

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true,
	}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true,
	}, 200)
	n1ID := int(n1["id"].(float64))
	n2ID := int(n2["id"].(float64))
	_, srcRef := seedTestSourceNode(t, s, admin, "OvAirport", "trojan://pass@198.51.100.30:443?sni=ov.example#OvAP")

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "clear-ov@example.test", "password": "Passw0rd-clear", "all_nodes": false, "node_ids": []int{n1ID}, "unlimited": true,
	}, 200)
	uid := int(uResp["id"].(float64))
	tok := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(ctx).Token
	owner := login(t, s, "clear-ov@example.test", "Passw0rd-clear")

	// 拉一次订阅生成快照
	if w := owner.do("GET", "/sub/"+tok+"?target=weir", nil, nil); w.Code != 200 {
		t.Fatalf("pull failed: %d %s", w.Code, w.Body.String())
	}
	snapID := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uid)).FirstX(ctx).ID
	setOverride := func() {
		t.Helper()
		mustJSON(t, owner, "POST", "/api/v1/me/subscription/snapshots/"+itoa(snapID)+"/restore", nil, 200)
		if ov, err := s.activeSubOverride(ctx, uid); err != nil || ov == nil {
			t.Fatalf("expected active override, got ov=%v err=%v", ov, err)
		}
	}
	assertCleared := func(step string) {
		t.Helper()
		if ov, err := s.activeSubOverride(ctx, uid); err != nil || ov != nil {
			t.Fatalf("%s: expected override cleared, got ov=%v err=%v", step, ov, err)
		}
	}
	getRev := func() (int, map[string]any) {
		v := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
		pol := v["policy"].(map[string]any)
		return int(pol["revision"].(float64)), pol
	}

	// 1. PUT /api/v1/proxy
	setOverride()
	rev, pol := getRev()
	mustJSON(t, owner, "PUT", "/api/v1/proxy", map[string]any{
		"revision": rev, "disabled": []string{}, "hidden_lines": []string{}, "auto": pol["auto"],
	}, 200)
	assertCleared("PUT /proxy")

	// 2. POST /api/v1/proxy/groups
	setOverride()
	rev, _ = getRev()
	mustJSON(t, owner, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": "清覆盖组", "kind": "select", "members": []string{"node:" + itoa(n1ID)},
	}, 200)
	assertCleared("POST /proxy/groups")

	// 3. POST /api/v1/proxy/custom/append
	setOverride()
	rev, _ = getRev()
	mustJSON(t, owner, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "DOMAIN,example.org,DIRECT", "target": "direct",
	}, 200)
	assertCleared("POST /proxy/custom/append")

	// 4. PUT /api/v1/admin/users/:uid/node-catalog/grants
	setOverride()
	catBase := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	catView := mustJSON(t, admin, "GET", catBase, nil, 200)
	mustJSON(t, admin, "PUT", catBase+"/grants", map[string]any{
		"refs": []string{"node:" + itoa(n1ID), srcRef}, "revision": catView["revision"],
	}, 204)
	assertCleared("PUT node-catalog/grants")

	// 5. PUT /api/v1/admin/nodes/:id/authorized-users
	setOverride()
	mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(n2ID)+"/authorized-users", map[string]any{
		"user_ids": []int{uid},
	}, 200)
	assertCleared("PUT nodes/:id/authorized-users")

	// 6. PATCH /api/v1/admin/users/:uid
	setOverride()
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{
		"node_ids": []int{n1ID},
	}, 200)
	assertCleared("PATCH admin/users/:uid")
}

func TestAirportGroupSelectionAndAirportAutoRoute(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true,
	}, 200)
	n1ID := int(n1["id"].(float64))
	_, srcRef := seedTestSourceNode(t, s, admin, "AuthAP", "trojan://authpass@198.51.100.40:443?sni=auth.example#SecretAPName")
	_, unauthRef := seedTestSourceNode(t, s, admin, "UnauthAP", "trojan://otherpass@198.51.100.41:443?sni=unauth.example#OtherAP")

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "ap-group@example.test", "password": "Passw0rd-apGrp", "all_nodes": false, "node_ids": []int{n1ID}, "unlimited": true,
	}, 200)
	uid := int(uResp["id"].(float64))
	tok := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(ctx).Token
	owner := login(t, s, "ap-group@example.test", "Passw0rd-apGrp")

	// 1. 无机场节点时 /sub/<token>/group/airport-auto -> 404
	wNoAP := owner.do("GET", "/sub/"+tok+"/group/"+subout.AirportAutoProvider, nil, nil)
	if wNoAP.Code != 404 {
		t.Fatalf("expected 404 for airport-auto without airport nodes, got %d %s", wNoAP.Code, wNoAP.Body.String())
	}

	// 2. 授权 srcRef（不授权 unauthRef）
	catBase := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	catView := mustJSON(t, admin, "GET", catBase, nil, 200)
	mustJSON(t, admin, "PUT", catBase+"/grants", map[string]any{
		"refs": []string{"node:" + itoa(n1ID), srcRef}, "revision": catView["revision"],
	}, 204)

	// 3. 有机场节点时 /sub/<token>/group/airport-auto -> 200
	wWithAP := owner.do("GET", "/sub/"+tok+"/group/"+subout.AirportAutoProvider, nil, nil)
	if wWithAP.Code != 200 {
		t.Fatalf("expected 200 for airport-auto with airport node, got %d %s", wWithAP.Code, wWithAP.Body.String())
	}

	view := mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	rev := int(view["policy"].(map[string]any)["revision"].(float64))

	// 4. 保留名「机场 · 自动」被拒绝（沿用保留名错误码 400 invalid_group_name）
	reservedRes := mustJSON(t, owner, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": subout.GroupAirportAuto, "kind": "select", "members": []string{srcRef},
	}, 400)
	if reservedRes["error"].(map[string]any)["code"] != "invalid_group_name" {
		t.Fatalf("expected invalid_group_name for reserved name, got %+v", reservedRes)
	}

	// 5. 未授权机场 ref 返回 422 + 中文原因「只能选择授权给你的机场节点」
	unauthRes := mustJSON(t, owner, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": "越权机场组", "kind": "select", "members": []string{unauthRef},
	}, 422)
	errObj := unauthRes["error"].(map[string]any)
	if !strings.Contains(errObj["detail"].(string), "只能选择授权给你的机场节点") {
		t.Fatalf("expected 中文越权原因, got %+v", unauthRes)
	}

	// 6. 已授权机场 ref 建组 -> 200，且订阅 clash 中该组包含该机场节点
	mustJSON(t, owner, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": "机场精选", "kind": "select", "members": []string{srcRef},
	}, 200)
	wSub := owner.do("GET", "/sub/"+tok+"?target=clash", nil, nil)
	if wSub.Code != 200 {
		t.Fatalf("clash sub failed: %d %s", wSub.Code, wSub.Body.String())
	}
	var doc struct {
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(wSub.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal clash yaml: %v", err)
	}
	found := false
	for _, g := range doc.ProxyGroups {
		if g.Name == "机场精选" {
			found = len(g.Proxies) > 0
			break
		}
	}
	if !found {
		t.Fatalf("expected clash subscription group 机场精选 to contain authorized airport node, got:\n%s", wSub.Body.String())
	}
}

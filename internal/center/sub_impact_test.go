package center

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/resource"
)

type impactDBSnapshot struct {
	userNodes    map[int][]int
	userAllNodes map[int]bool
	userPolicies map[int]string
	grantRows    map[string]string
	auditCount   int
	snapCount    int
	pullCount    int
}

func captureImpactDBSnapshot(t *testing.T, s *Server) impactDBSnapshot {
	t.Helper()
	ctx := t.Context()
	snap := impactDBSnapshot{
		userNodes:    map[int][]int{},
		userAllNodes: map[int]bool{},
		userPolicies: map[int]string{},
		grantRows:    map[string]string{},
	}
	users := s.Store.Ent.User.Query().AllX(ctx)
	for _, u := range users {
		snap.userNodes[u.ID] = append([]int(nil), u.NodeIds...)
		snap.userAllNodes[u.ID] = u.AllNodes
		b, _ := json.Marshal(u.ProxyPolicy)
		snap.userPolicies[u.ID] = string(b)
	}
	rows := s.Store.Ent.Resource.Query().Where(resource.KindEQ(catalogGrantKind)).AllX(ctx)
	for _, r := range rows {
		b, _ := json.Marshal(r.Data)
		snap.grantRows[r.Key] = string(b)
	}
	snap.auditCount = s.Store.Ent.Audit.Query().CountX(ctx)
	snap.snapCount = s.Store.Ent.SubSnapshot.Query().CountX(ctx)
	snap.pullCount = s.Store.Ent.SubPull.Query().CountX(ctx)
	return snap
}

func assertImpactDBUnchanged(t *testing.T, before, after impactDBSnapshot) {
	t.Helper()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("dryRun mutated DB!\nbefore=%+v\nafter=%+v", before, after)
	}
}

func seedTestSourceNode(t *testing.T, s *Server, admin *testClient, name, uri string) (int, string) {
	t.Helper()
	ctx := t.Context()
	src := s.Store.Ent.SubSource.Create().
		SetName(name).
		SetURL("https://airport.example/sub?token=secret-" + name).
		SetRemark("REMARK-" + name).
		SetEnabled(true).
		SaveX(ctx)
	if err := s.syncSourceCatalog(ctx, src.ID, []string{uri}); err != nil {
		t.Fatal(err)
	}
	row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(catalogSourceKind), resource.OwnerIDEQ(src.ID)).OnlyX(ctx)
	mustJSON(t, admin, "PUT", "/api/v1/admin/node-catalog/source/"+itoa(row.ID)+"/selection", map[string]any{"selected": true}, 204)
	return row.ID, "source:" + itoa(row.ID)
}

func assertImpactHasAll7Targets(t *testing.T, formats []any) map[string]map[string]any {
	t.Helper()
	want := map[string]bool{
		"clash": true, "singbox": true, "shadowrocket": true,
		"surge": true, "loon": true, "quanx": true, "egern": true,
	}
	got := map[string]map[string]any{}
	for _, raw := range formats {
		f := raw.(map[string]any)
		tgt := f["target"].(string)
		got[tgt] = f
		if f["check"] == "passed" {
			t.Fatalf("expected check != passed when no kernel binary ran, got %+v", f)
		}
		if f["changed"] == false {
			// 未变化是 skipped；两边都渲染失败（无兼容节点）才是真正的 unknown。
			errStr, _ := f["error"].(string)
			switch {
			case errStr == "未变化":
				if f["check"] != "skipped" {
					t.Fatalf("unchanged target %s should be skipped, got %+v", tgt, f)
				}
			case strings.Contains(errStr, "no compatible nodes"):
				if f["check"] != "unknown" {
					t.Fatalf("unchanged unrenderable target %s should be unknown, got %+v", tgt, f)
				}
			default:
				t.Fatalf("unchanged target %s unexpected result %+v", tgt, f)
			}
		}
	}
	if len(got) != len(want) {
		t.Fatalf("expected 7 target formats, got %d: %+v", len(got), got)
	}
	for tgt := range want {
		if _, ok := got[tgt]; !ok {
			t.Fatalf("missing target format %q in %+v", tgt, got)
		}
	}
	return got
}

func TestSubImpactGrantDryRunAndZeroWrite(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	device := s.Store.Ent.Gate.GetX(ctx, int(fg.id))
	s.Store.Ent.Gate.UpdateOneID(device.ID).SetName("SECRET-GATE-VPS").ExecX(ctx)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "name": "node-one", "skip_probe": true,
	}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "name": "node-two", "skip_probe": true,
	}, 200)
	n1ID := int(n1["id"].(float64))
	n2ID := int(n2["id"].(float64))
	_, srcRef := seedTestSourceNode(t, s, admin, "TestAirport", "trojan://pass1@198.51.100.20:443?sni=ap.example#AirportOne")

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "impact-grant@example.test", "password": "Passw0rd-grant", "all_nodes": false, "node_ids": []int{n1ID}, "unlimited": true,
	}, 200)
	uid := int(uResp["id"].(float64))

	catBase := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	catView := mustJSON(t, admin, "GET", catBase, nil, 200)

	// 1. PUT /api/v1/admin/users/:uid/node-catalog/grants?dryRun=true 添加机场节点
	dbBefore := captureImpactDBSnapshot(t, s)
	resCat := mustJSON(t, admin, "PUT", catBase+"/grants?dryRun=true", map[string]any{
		"refs":     []string{"node:" + itoa(n1ID), srcRef},
		"revision": catView["revision"],
	}, 200)
	assertImpactDBUnchanged(t, dbBefore, captureImpactDBSnapshot(t, s))

	dryCat := resCat["dry_run"].(map[string]any)
	impCat := dryCat["impact"].(map[string]any)
	usersCat := impCat["users"].([]any)
	if len(usersCat) != 1 {
		t.Fatalf("expected 1 impacted user, got %+v", usersCat)
	}
	uCat := usersCat[0].(map[string]any)
	if int(uCat["user_id"].(float64)) != uid || uCat["name"] == "" {
		t.Fatalf("admin view should include user_id and name, got %+v", uCat)
	}
	if len(uCat["nodes_added"].([]any)) == 0 {
		t.Fatalf("expected nodes_added to include new airport node, got %+v", uCat)
	}
	formatsCat := assertImpactHasAll7Targets(t, uCat["formats"].([]any))
	if formatsCat["clash"]["changed"] != true {
		t.Fatalf("expected clash changed=true when airport node added, got %+v", formatsCat["clash"])
	}

	// 2. PUT /api/v1/admin/nodes/:id/authorized-users?dryRun=true 添加自建节点给该用户
	dbBefore2 := captureImpactDBSnapshot(t, s)
	resNode := mustJSON(t, admin, "PUT", "/api/v1/admin/nodes/"+itoa(n2ID)+"/authorized-users?dryRun=true", map[string]any{
		"user_ids": []int{uid},
	}, 200)
	assertImpactDBUnchanged(t, dbBefore2, captureImpactDBSnapshot(t, s))

	dryNode := resNode["dry_run"].(map[string]any)
	impNode := dryNode["impact"].(map[string]any)
	usersNode := impNode["users"].([]any)
	if len(usersNode) != 1 {
		t.Fatalf("expected 1 impacted user for node auth dryRun, got %+v", usersNode)
	}
	uNode := usersNode[0].(map[string]any)
	if len(uNode["nodes_added"].([]any)) == 0 {
		t.Fatalf("expected nodes_added to include newly granted self-hosted node, got %+v", uNode)
	}
	assertImpactHasAll7Targets(t, uNode["formats"].([]any))
	gatesNode, _ := impNode["gates"].([]any)
	if len(gatesNode) != 1 {
		t.Fatalf("expected 1 impacted gate in admin view, got %+v", impNode["gates"])
	}
	g0 := gatesNode[0].(map[string]any)
	if int(g0["gate_id"].(float64)) != int(fg.id) || g0["name"] != "SECRET-GATE-VPS" {
		t.Fatalf("unexpected gate impact: %+v", g0)
	}
	if r := g0["restart"].(string); r != "hot" && r != "restart" && r != "unknown" {
		t.Fatalf("invalid restart value: %q", r)
	}

	// 3. PATCH /api/v1/admin/users/:uid?dryRun=true 改授权与其它字段
	dbBefore3 := captureImpactDBSnapshot(t, s)
	resPatch := mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid)+"?dryRun=true", map[string]any{
		"name":      "RenamedUser",
		"all_nodes": false,
		"node_ids":  []int{n1ID, n2ID},
	}, 200)
	assertImpactDBUnchanged(t, dbBefore3, captureImpactDBSnapshot(t, s))
	dryPatch := resPatch["dry_run"].(map[string]any)
	if impPatch, ok := dryPatch["impact"].(map[string]any); !ok || len(impPatch["users"].([]any)) != 1 {
		t.Fatalf("expected PATCH dryRun impact, got %+v", dryPatch)
	}
	joinedPreview := strings.Join(toStringSlice(dryPatch["preview"]), " ")
	if !strings.Contains(joinedPreview, "名称") {
		t.Fatalf("expected PATCH dryRun preview to mention non-grant field 名称, got %q", joinedPreview)
	}
}

func toStringSlice(raw any) []string {
	arr, _ := raw.([]any)
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestSubImpactPolicyDryRunAndMemberPrivacy(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	device := s.Store.Ent.Gate.GetX(ctx, int(fg.id))
	s.Store.Ent.Gate.UpdateOneID(device.ID).SetName("HIDDEN-VPS-ALPHA").ExecX(ctx)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true,
	}, 200)
	n1ID := int(n1["id"].(float64))

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "member-priv@example.test", "password": "Passw0rd-priv", "all_nodes": false, "node_ids": []int{n1ID}, "unlimited": true,
	}, 200)
	member := login(t, s, "member-priv@example.test", "Passw0rd-priv")

	view := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	pol := view["policy"].(map[string]any)
	rev := int(pol["revision"].(float64))

	// 1. 普通用户 POST /api/v1/proxy/groups?dryRun=true 新增分组：groups_added 含该组，gates 为空，name 为空，无 VPS 名
	dbBefore := captureImpactDBSnapshot(t, s)
	resGroup := mustJSON(t, member, "POST", "/api/v1/proxy/groups?dryRun=true", map[string]any{
		"revision": rev,
		"name":     "我的专线",
		"kind":     "select",
		"members":  []string{"node:" + itoa(n1ID)},
	}, 200)
	assertImpactDBUnchanged(t, dbBefore, captureImpactDBSnapshot(t, s))

	rawRes, _ := json.Marshal(resGroup)
	if strings.Contains(string(rawRes), "HIDDEN-VPS-ALPHA") || strings.Contains(string(rawRes), `"gate_id"`) {
		t.Fatalf("member dryRun leaked VPS name or gate_id: %s", string(rawRes))
	}
	imp := resGroup["dry_run"].(map[string]any)["impact"].(map[string]any)
	if gates, ok := imp["gates"].([]any); ok && len(gates) > 0 {
		t.Fatalf("member dryRun must have empty gates, got %+v", gates)
	}
	uImp := imp["users"].([]any)[0].(map[string]any)
	if name, _ := uImp["name"].(string); name != "" {
		t.Fatalf("member dryRun user name must be empty, got %q", name)
	}
	addedGroups := toStringSlice(uImp["groups_added"])
	if !strings.Contains(strings.Join(addedGroups, ","), "我的专线") {
		t.Fatalf("expected groups_added to contain 我的专线, got %v", addedGroups)
	}
	formats := assertImpactHasAll7Targets(t, uImp["formats"].([]any))
	if formats["clash"]["changed"] != true {
		t.Fatalf("expected clash changed=true for new group, got %+v", formats["clash"])
	}

	// 2. 普通用户 PUT /api/v1/proxy?dryRun=true 隐藏线路：gates 为空，无 VPS 名，7 个格式全在
	dbBefore2 := captureImpactDBSnapshot(t, s)
	resProxy := mustJSON(t, member, "PUT", "/api/v1/proxy?dryRun=true", map[string]any{
		"revision":     rev,
		"disabled":     []string{},
		"hidden_lines": []string{},
		"auto":         pol["auto"],
	}, 200)
	assertImpactDBUnchanged(t, dbBefore2, captureImpactDBSnapshot(t, s))
	impProxy := resProxy["dry_run"].(map[string]any)["impact"].(map[string]any)
	if gates, ok := impProxy["gates"].([]any); ok && len(gates) > 0 {
		t.Fatalf("member PUT /proxy dryRun must have empty gates, got %+v", gates)
	}
	uProxy := impProxy["users"].([]any)[0].(map[string]any)
	assertImpactHasAll7Targets(t, uProxy["formats"].([]any))
}

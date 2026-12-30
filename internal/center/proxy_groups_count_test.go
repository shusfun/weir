package center

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestProxyGroupsViewCountStaticAndSelector(t *testing.T) {
	parallelTest(t)

	pol := contracts.ProxyPolicy{
		Groups: []contracts.ProxyGroup{
			{ID: 1, Name: "静态组", Kind: "select", Members: []string{"node:1", "node:2", "node:3"}},
			{ID: 2, Name: "含外部成员", Kind: "select", Members: []string{"node:1", "source:9:1"}},
			{ID: 3, Name: "AI 专线", Kind: "fallback", Selector: &contracts.ProxyGroupSelector{ExitIDs: []int{10}}},
			{ID: 4, Name: "空静态组", Kind: "select", Members: []string{}},
		},
	}
	lines := []proxyLine{
		{Ref: "node:1", NodeID: 1, GateID: 101, Available: true, aiExitID: 10},
		{Ref: "node:2", NodeID: 2, GateID: 101, Available: false, Why: "停用"},
		{Ref: "node:3", NodeID: 3, GateID: 102, Available: true, Health: "down", Why: "节点当前不可用", aiExitID: 10},
		{Ref: "source:9:1", GateID: 0, Available: true},
	}
	expanded := map[int][]string{
		3: {"node:1"},
	}

	minIndep := 2
	view := proxyGroupsView(pol, lines, map[int]int{}, expanded, &minIndep)
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatalf("unmarshal view: %v", err)
	}

	// 静态组：3 条成员分布在 2 台 VPS、其中 1 条不可用。
	st := items[0]
	if st["valid_members"] != float64(2) ||
		st["candidate_lines"] != float64(3) ||
		st["eligible_lines"] != float64(2) ||
		st["candidate_gates"] != float64(2) ||
		st["eligible_gates"] != float64(2) ||
		st["excluded_count"] != float64(1) ||
		st["low_redundancy"] != false {
		t.Fatalf("static group counts = %+v", st)
	}

	// 静态组含 GateID==0 的外部成员：计入线路数，不计入 VPS 数。
	ext := items[1]
	if ext["candidate_lines"] != float64(2) ||
		ext["eligible_lines"] != float64(2) ||
		ext["candidate_gates"] != float64(1) ||
		ext["eligible_gates"] != float64(1) ||
		ext["excluded_count"] != float64(0) ||
		ext["low_redundancy"] != true {
		t.Fatalf("static group with external member = %+v", ext)
	}

	// selector 组：node:3 因探测 down 未被剔除（仍在 expanded），但健康可用数不计它、总候选计它；
	// 仅未出现在 expanded 中的结构候选才计入 excluded_count 且不再返回 down 剔除原因。
	sel := items[2]
	if sel["candidate_lines"] != float64(2) || sel["candidate_gates"] != float64(2) || sel["excluded_count"] != float64(1) {
		t.Fatalf("selector candidate counts = %+v", sel)
	}
	if sel["eligible_lines"] != float64(1) || sel["eligible_gates"] != float64(1) || sel["low_redundancy"] != true {
		t.Fatalf("selector counts = %+v", sel)
	}
	selMembers := sel["members"].([]any)
	if len(selMembers) != 2 || selMembers[1].(map[string]any)["ref"] != "node:3" || selMembers[1].(map[string]any)["available"] != false ||
		selMembers[1].(map[string]any)["reason"] != "VPS 未通过 AI 专线资格检查" {
		t.Fatalf("selector members = %+v, want unexpanded candidate node:3 with eligibility reason", selMembers)
	}

	// expanded 包含探测 down 的 node:3 时：excluded_count=0，仍保留在成员里并带异常提示，但健康可用数不计它。
	expandedWithDown := map[int][]string{
		3: {"node:1", "node:3"},
	}
	viewDown := proxyGroupsView(pol, lines, map[int]int{}, expandedWithDown, &minIndep)
	rawDown, err := json.Marshal(viewDown)
	if err != nil {
		t.Fatalf("marshal viewDown: %v", err)
	}
	var itemsDown []map[string]any
	if err := json.Unmarshal(rawDown, &itemsDown); err != nil {
		t.Fatalf("unmarshal viewDown: %v", err)
	}
	selDown := itemsDown[2]
	if selDown["candidate_lines"] != float64(2) || selDown["candidate_gates"] != float64(2) || selDown["excluded_count"] != float64(0) ||
		selDown["eligible_lines"] != float64(1) || selDown["eligible_gates"] != float64(1) || selDown["valid_members"] != float64(1) ||
		selDown["effective_target"] != "group:3" {
		t.Fatalf("selector with down member counts = %+v", selDown)
	}
	downMembers := selDown["members"].([]any)
	dm1 := downMembers[1].(map[string]any)
	if len(downMembers) != 2 || dm1["ref"] != "node:3" || dm1["available"] != false ||
		dm1["reason"] != "节点当前不可用" {
		t.Fatalf("selector with down members = %+v, want node:3 kept with available=false and reason", downMembers)
	}

	// 空静态组：low_redundancy=false。
	empty := items[3]
	if empty["candidate_lines"] != float64(0) || empty["eligible_lines"] != float64(0) || empty["low_redundancy"] != false {
		t.Fatalf("empty static group = %+v", empty)
	}

	// 自定义阈值 minIndependent=3：2 台合格 VPS 也应标记 low_redundancy=true。
	minThree := 3
	view3 := proxyGroupsView(pol, lines, map[int]int{}, expanded, &minThree)
	if view3[0]["low_redundancy"] != true {
		t.Fatalf("static group with min=3 should be low_redundancy=true, got %v", view3[0]["low_redundancy"])
	}

	// minIndependent=nil（设置读失败）：low_redundancy 必须为 nil，不得落回 2。
	viewNil := proxyGroupsView(pol, lines, map[int]int{}, expanded, nil)
	for i, item := range viewNil {
		val, exists := item["low_redundancy"]
		if !exists || val != nil {
			t.Fatalf("group %d low_redundancy with nil threshold = (%#v, exists=%v), want nil", i, val, exists)
		}
	}
}

func TestProxyGroupsViewCountMemberMatchesAdminAndNoLeak(t *testing.T) {
	parallelTest(t)

	s, admin, fg1 := setupGate(t)
	fg2 := pairFakeGate(t, admin)
	ctx := t.Context()
	now := time.Now().UTC()
	s.Store.Ent.Gate.UpdateOneID(int(fg1.id)).SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(fg2.id)).SetLastSeenAt(now).SetPublicHost("203.0.113.20").ExecX(ctx)

	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fg1.id, "preset": "ss2022", "skip_probe": true}, 200)["id"].(float64))
	n2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fg1.id, "preset": "vless-reality", "skip_probe": true}, 200)["id"].(float64))
	n3 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fg2.id, "preset": "ss2022", "skip_probe": true}, 200)["id"].(float64))

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "group-count-member@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{n1, n2, n3},
	}, 200)
	member := login(t, s, "group-count-member@example.test", "MemberPass2026!")
	memberU := s.Store.Ent.User.Query().Where(user.EmailEQ("group-count-member@example.test")).FirstX(ctx)

	pol, err := loadPolicy(memberU)
	if err != nil {
		t.Fatal(err)
	}
	mustJSON(t, member, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": pol.Revision,
		"name":     "我的双机",
		"kind":     "select",
		"members":  []string{"node:" + itoa(n1), "node:" + itoa(n2), "node:" + itoa(n3)},
	}, 200)

	// 停用节点 2，使 3 条成员里 1 条不可用（仍分布在 2 台 VPS）。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(n2), map[string]any{"enabled": false}, 200)

	adminView := mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(memberU.ID), nil, 200)
	memberView := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)

	adminCard := findGroupCard(t, adminView, "我的双机")
	memberCard := findGroupCard(t, memberView, "我的双机")

	for _, k := range []string{"valid_members", "candidate_lines", "eligible_lines", "candidate_gates", "eligible_gates", "excluded_count", "low_redundancy"} {
		if adminCard[k] != memberCard[k] {
			t.Fatalf("field %s differs: admin=%v member=%v", k, adminCard[k], memberCard[k])
		}
	}
	if memberCard["candidate_lines"] != float64(3) ||
		memberCard["eligible_lines"] != float64(2) ||
		memberCard["candidate_gates"] != float64(2) ||
		memberCard["eligible_gates"] != float64(2) ||
		memberCard["excluded_count"] != float64(1) ||
		memberCard["low_redundancy"] != false {
		t.Fatalf("unexpected member counts: %+v", memberCard)
	}

	// 断言普通用户 group item 的键集合精确受控，不包含 gate_name / gate_id / IP 等字段。
	wantKeys := []string{
		"candidate_gates",
		"candidate_lines",
		"effective_target",
		"eligible_gates",
		"eligible_lines",
		"excluded_count",
		"group",
		"low_redundancy",
		"members",
		"used_by",
		"valid_members",
	}
	gotKeys := make([]string, 0, len(memberCard))
	for k := range memberCard {
		gotKeys = append(gotKeys, k)
	}
	slices.Sort(gotKeys)
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("member group item keys = %v, want %v", gotKeys, wantKeys)
	}
}

func TestProxyGroupsSettingsErrorReturnsNullLowRedundancy(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetLastSeenAt(now).ExecX(ctx)
	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fg.id, "preset": "ss2022", "skip_probe": true}, 200)["id"].(float64))

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    "group-null-red@example.test",
		"password": "MemberPass2026!",
		"role":     "user",
		"node_ids": []int{n1},
	}, 200)
	uid := int(uResp["id"].(float64))
	u := s.Store.Ent.User.GetX(ctx, uid)
	pol, err := loadPolicy(u)
	if err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "POST", "/api/v1/proxy/groups?user="+itoa(uid), map[string]any{
		"revision": pol.Revision,
		"name":     "设置失败测试组",
		"kind":     "select",
		"members":  []string{"node:" + itoa(n1)},
	}, 200)

	// 破坏 auto-optimize 设置，使 autoOptimizeSettings 返回错误。
	s.Store.Ent.Setting.Create().
		SetKey(autoOptimizeSettingKey).
		SetValue(map[string]any{"corrupt": true}).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		ExecX(ctx)

	// 实际路由为 GET /api/v1/proxy（见 proxy_routes.go:29）。
	view := mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(uid), nil, 200)
	card := findGroupCard(t, view, "设置失败测试组")
	val, exists := card["low_redundancy"]
	if !exists || val != nil {
		t.Fatalf("low_redundancy = (%#v, exists=%v), want JSON null when settings fail", val, exists)
	}
}

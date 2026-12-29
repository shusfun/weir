package center

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func setupProxyModeFixture(t *testing.T) (*Server, *testClient, int, int, int, *testClient, int, *testClient) {
	t.Helper()
	s, admin, gate := setupGate(t)
	// 本文件用 example.com 作普通直连示例；中心地址另设，避免与保护主机冲突。
	setTestCenterOrigin(t, s, testCenterOrigin)
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) {
		return "checker", "proxy-mode-test", nil
	}
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) { return nil, nil }
	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": "节点甲", "skip_probe": true}, 200)["id"].(float64))
	n2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": "节点乙", "skip_probe": true}, 200)["id"].(float64))
	tonyRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "tony@example.test", "password": "TonyUser2026", "all_nodes": false, "node_ids": []int{n1, n2},
	}, 200)
	amyRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "amy@example.test", "password": "AmyUser2026!", "all_nodes": false, "node_ids": []int{n1, n2},
	}, 200)
	tonyID := int(tonyRes["id"].(float64))
	amyID := int(amyRes["id"].(float64))
	tony := login(t, s, "tony@example.test", "TonyUser2026")
	amy := login(t, s, "amy@example.test", "AmyUser2026!")
	return s, admin, n1, n2, tonyID, tony, amyID, amy
}

func findEntryByValue(entries []contracts.CustomEntry, value string) (contracts.CustomEntry, bool) {
	for _, e := range entries {
		if e.Value == value {
			return e, true
		}
	}
	return contracts.CustomEntry{}, false
}

func TestSharedDirectEntriesSyncAndBypassAndDelete(t *testing.T) {
	s, admin, n1, n2, tonyID, tony, amyID, amy := setupProxyModeFixture(t)
	ctx := t.Context()
	owner, err := s.globalOwner(ctx)
	if err != nil {
		t.Fatalf("查询全局所有者失败：%v", err)
	}

	// 管理员先建分组并绑一条规则，再追加直连（带彻底绕过）和一条代理规则。
	adminView := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	rev := int(adminView["policy"].(map[string]any)["revision"].(float64))
	gRes := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": "G1", "kind": "url-test", "members": []string{"node:" + itoa(n1), "node:" + itoa(n2)},
	}, 200)
	g1ID := int(gRes["id"].(float64))
	rev = int(gRes["policy"].(map[string]any)["revision"].(float64))
	appended := mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "group.example.com", "target": "group:" + itoa(g1ID),
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))
	appended = mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "example.com", "target": "direct", "bypass": true,
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))
	appended = mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "proxy-only.example.com", "target": "proxy",
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))

	// 此时先不往管理员清单塞重复项，避免后续 HTTP DELETE 触发 duplicate_custom_entry 校验；重复优先级在文末单独验证。

	wantID := "inh-" + digest(fmt.Sprintf("%d:0:domain_suffix:example.com", owner.ID))[:20]

	// 未先调 GET /api/v1/proxy 时，跟随者数据库也已由 refreshGlobalFollowers 同步。
	for _, tc := range []struct {
		name string
		uid  int
		cli  *testClient
	}{
		{"tony", tonyID, tony},
		{"amy", amyID, amy},
	} {
		pol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tc.uid))
		direct, ok := findEntryByValue(pol.Custom.Entries, "example.com")
		if !ok {
			t.Fatalf("%s 缺少共享直连条目 example.com：%#v", tc.name, pol.Custom.Entries)
		}
		if direct.ID != wantID || direct.Target != "direct" || !direct.Enabled || !direct.Bypass {
			t.Fatalf("%s 共享直连条目字段异常：got=%+v wantID=%s", tc.name, direct, wantID)
		}
		if direct.Inherited == nil || direct.Inherited.OwnerID != owner.ID || direct.Inherited.GroupID != 0 {
			t.Fatalf("%s 共享直连条目 Inherited 异常：%+v", tc.name, direct.Inherited)
		}
		if _, found := findEntryByValue(pol.Custom.Entries, "proxy-only.example.com"); found {
			t.Fatalf("%s 不应继承非 direct 规则 proxy-only.example.com", tc.name)
		}
		grpIdx := slices.IndexFunc(pol.Custom.Entries, func(e contracts.CustomEntry) bool { return e.Value == "group.example.com" })
		dirIdx := slices.IndexFunc(pol.Custom.Entries, func(e contracts.CustomEntry) bool { return e.Value == "example.com" })
		if grpIdx < 0 || dirIdx <= grpIdx {
			t.Fatalf("%s 共享直连条目应排在分组继承规则之后：grpIdx=%d dirIdx=%d entries=%+v", tc.name, grpIdx, dirIdx, pol.Custom.Entries)
		}
		mustJSON(t, tc.cli, "GET", "/api/v1/proxy", nil, 200)
	}

	// Tony 删除继承的直连条目后，应记入 RejectedRules（GroupID=0）且再次同步不复活。
	tonyPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID))
	mustJSON(t, tony, "DELETE", "/api/v1/proxy/custom/entries/"+wantID, map[string]any{"revision": tonyPol.Revision}, 200)
	mustJSON(t, tony, "GET", "/api/v1/proxy", nil, 200)
	tonyPol = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID))
	if _, found := findEntryByValue(tonyPol.Custom.Entries, "example.com"); found {
		t.Fatalf("Tony 删除的共享直连条目在重新同步后不应复活：%+v", tonyPol.Custom.Entries)
	}
	wantRej := contracts.RejectedInheritedRule{OwnerID: owner.ID, GroupID: 0, Kind: "domain_suffix", Value: "example.com"}
	if !slices.Contains(tonyPol.RejectedRules, wantRej) {
		t.Fatalf("Tony RejectedRules 缺少 GroupID=0 记录：%#v", tonyPol.RejectedRules)
	}

	// Amy 修改共享直连条目的 bypass 后，转为本地覆盖且不重复继承。
	amyPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, amyID))
	mustJSON(t, amy, "PATCH", "/api/v1/proxy/custom/entries/"+wantID, map[string]any{"revision": amyPol.Revision, "bypass": false}, 200)
	mustJSON(t, amy, "GET", "/api/v1/proxy", nil, 200)
	amyPol = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, amyID))
	var amyMatches []contracts.CustomEntry
	for _, e := range amyPol.Custom.Entries {
		if e.Value == "example.com" {
			amyMatches = append(amyMatches, e)
		}
	}
	if len(amyMatches) != 1 || amyMatches[0].Bypass || amyMatches[0].Inherited != nil {
		t.Fatalf("Amy 修改共享直连条目后应仅保留本地覆盖：%+v", amyMatches)
	}

	// 验证管理员删除 example.com 后，新跟随者不再继承。
	var adminDirectID string
	for _, e := range mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, owner.ID)).Custom.Entries {
		if e.Value == "example.com" {
			adminDirectID = e.ID
			break
		}
	}
	mustJSON(t, admin, "DELETE", "/api/v1/proxy/custom/entries/"+adminDirectID, map[string]any{"revision": rev}, 200)

	// 新跟随者同步时不应再有已删除的 example.com。
	bobRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "bob@example.test", "password": "BobUser2026!", "all_nodes": false, "node_ids": []int{n1, n2},
	}, 200)
	bobID := int(bobRes["id"].(float64))
	bob := login(t, s, "bob@example.test", "BobUser2026!")
	mustJSON(t, bob, "GET", "/api/v1/proxy", nil, 200)
	if _, found := findEntryByValue(mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, bobID)).Custom.Entries, "example.com"); found {
		t.Fatalf("全局所有者删除直连条目后新跟随者不应再看到 example.com")
	}

	// 同域名同时出现在分组规则与直连清单时，分组规则排在前面并优先命中（不重复生成直连继承条目）。
	ownerView := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	ownerRev := int(ownerView["policy"].(map[string]any)["revision"].(float64))
	mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": ownerRev, "source": "dup.example.com", "target": "group:" + itoa(g1ID),
	}, 200)
	ownerPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, owner.ID))
	ownerPol.Custom.Entries = append(ownerPol.Custom.Entries, contracts.CustomEntry{
		ID: randomHex(12), Kind: "domain_suffix", Value: "dup.example.com", Target: "direct", Enabled: true, Bypass: true,
	})
	s.Store.Ent.User.UpdateOneID(owner.ID).SetProxyPolicy(mustPolicyMap(t, ownerPol)).ExecX(ctx)
	s.refreshGlobalFollowers(ctx, owner.ID)
	bobPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, bobID))
	var dupMatches []contracts.CustomEntry
	for _, e := range bobPol.Custom.Entries {
		if e.Value == "dup.example.com" {
			dupMatches = append(dupMatches, e)
		}
	}
	if len(dupMatches) != 1 || dupMatches[0].Inherited == nil || dupMatches[0].Inherited.GroupID == 0 || !strings.HasPrefix(dupMatches[0].Target, "group:") {
		t.Fatalf("Bob 同域名同时在分组与直连时应仅继承分组规则：%+v", dupMatches)
	}
}

func TestProxyModeCustomFreezeRestoreAndValidation(t *testing.T) {
	s, admin, n1, n2, tonyID, tony, amyID, amy := setupProxyModeFixture(t)
	ctx := t.Context()
	owner, err := s.globalOwner(ctx)
	if err != nil {
		t.Fatalf("查询全局所有者失败：%v", err)
	}

	// 额外创建一个未授权节点的用户（应为 inherit 但不计入 followers_count）和一个副管理员（应为 custom 且不计入 followers_count）。
	noNodeRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "nonode@example.test", "password": "NoNodeUser2026", "all_nodes": false, "node_ids": []int{},
	}, 200)
	noNodeID := int(noNodeRes["id"].(float64))
	secAdmin := s.Store.Ent.User.Create().
		SetEmail("admin2@example.test").
		SetName("副管理员").
		SetPasswordHash("x").
		SetRole(user.RoleAdmin).
		SetAllNodes(true).
		SaveX(ctx)

	// 全局所有者创建 G1 与直连规则 example.com (bypass=true)。
	adminView := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	rev := int(adminView["policy"].(map[string]any)["revision"].(float64))
	gRes := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": "G1", "kind": "url-test", "members": []string{"node:" + itoa(n1), "node:" + itoa(n2)},
	}, 200)
	g1ID := int(gRes["id"].(float64))
	rev = int(gRes["policy"].(map[string]any)["revision"].(float64))
	appended := mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "example.com", "target": "direct", "bypass": true,
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))
	appended = mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "g1.example.com", "target": "group:" + itoa(g1ID),
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))

	// Tony、Amy 初次同步。
	mustJSON(t, tony, "GET", "/api/v1/proxy", nil, 200)
	mustJSON(t, amy, "GET", "/api/v1/proxy", nil, 200)
	tonyBefore := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID))
	if _, ok := findEntryByValue(tonyBefore.Custom.Entries, "example.com"); !ok {
		t.Fatalf("Tony 切换前缺少 example.com")
	}

	// 非法参数、越权、全局所有者与不存在用户校验。
	mustJSON(t, tony, "PUT", "/api/v1/admin/users/"+itoa(tonyID)+"/proxy-mode", map[string]any{"mode": "custom"}, 403)
	ownerErr := mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(owner.ID)+"/proxy-mode", map[string]any{"mode": "custom"}, 400)
	if ownerErr["error"].(map[string]any)["code"] != "owner_mode_fixed" {
		t.Fatalf("全局所有者切模式错误码异常：%v", ownerErr)
	}
	badMode := mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(tonyID)+"/proxy-mode", map[string]any{"mode": "foo"}, 400)
	if badMode["error"].(map[string]any)["code"] != "invalid_mode" {
		t.Fatalf("非法 mode 错误码异常：%v", badMode)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/users/999999/proxy-mode", map[string]any{"mode": "custom"}, 404)

	// 幂等校验：inherit -> inherit 不写库、不 bump revision。
	idemInherit := mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(tonyID)+"/proxy-mode", map[string]any{"mode": "inherit"}, 200)
	if idemInherit["ok"] != true || idemInherit["proxy_mode"] != contracts.ProxyModeInherit {
		t.Fatalf("幂等切换 inherit 响应异常：%v", idemInherit)
	}
	if mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID)).Revision != tonyBefore.Revision {
		t.Fatalf("幂等切换 inherit 不应修改 revision")
	}

	// Tony 切为 custom。
	swCustom := mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(tonyID)+"/proxy-mode", map[string]any{"mode": "custom"}, 200)
	if swCustom["ok"] != true || swCustom["proxy_mode"] != contracts.ProxyModeCustom {
		t.Fatalf("切换 custom 响应异常：%v", swCustom)
	}
	tonyCustomPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID))
	if !tonyCustomPol.OverrideGlobal || tonyCustomPol.Revision != tonyBefore.Revision+1 {
		t.Fatalf("切换 custom 状态异常：override=%v rev=%d before=%d", tonyCustomPol.OverrideGlobal, tonyCustomPol.Revision, tonyBefore.Revision)
	}
	// 重复切 custom 幂等、revision 不变。
	mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(tonyID)+"/proxy-mode", map[string]any{"mode": "custom"}, 200)
	if mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID)).Revision != tonyCustomPol.Revision {
		t.Fatalf("重复切换 custom 不应修改 revision")
	}
	// 审计校验：proxy.mode 包含 from/to/trace_id。
	aud, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("proxy.mode"), audit.TargetEQ("user:"+itoa(tonyID))).Order(ent.Desc(audit.FieldID)).First(ctx)
	if err != nil {
		t.Fatalf("缺少 proxy.mode 审计记录：%v", err)
	}
	if aud.Detail["from"] != "inherit" || aud.Detail["to"] != "custom" || strings.TrimSpace(fmt.Sprint(aud.Detail["trace_id"])) == "" {
		t.Fatalf("proxy.mode 审计明细异常：%#v", aud.Detail)
	}

	// 管理员再加 G2、加直连 b.example.com、删 example.com。
	g2Res := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision": rev, "name": "G2", "kind": "fallback", "members": []string{"node:" + itoa(n1), "node:" + itoa(n2)},
	}, 200)
	rev = int(g2Res["policy"].(map[string]any)["revision"].(float64))
	appended = mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "b.example.com", "target": "direct", "bypass": false,
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))
	var exID string
	for _, e := range mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, owner.ID)).Custom.Entries {
		if e.Value == "example.com" {
			exID = e.ID
			break
		}
	}
	mustJSON(t, admin, "DELETE", "/api/v1/proxy/custom/entries/"+exID, map[string]any{"revision": rev}, 200)

	// Tony 处于 custom：Groups 与 Custom.Entries 逐字段与切换前完全一致。
	mustJSON(t, tony, "GET", "/api/v1/proxy", nil, 200)
	tonyAfterGlobal := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID))
	if !reflect.DeepEqual(tonyAfterGlobal.Groups, tonyBefore.Groups) {
		t.Fatalf("custom 模式下 Tony Groups 受全局变更影响：\nbefore=%#v\nafter=%#v", tonyBefore.Groups, tonyAfterGlobal.Groups)
	}
	if !reflect.DeepEqual(tonyAfterGlobal.Custom.Entries, tonyBefore.Custom.Entries) {
		t.Fatalf("custom 模式下 Tony Custom.Entries 受全局变更影响：\nbefore=%#v\nafter=%#v", tonyBefore.Custom.Entries, tonyAfterGlobal.Custom.Entries)
	}

	// Amy 处于 inherit：随全局变化。
	mustJSON(t, amy, "GET", "/api/v1/proxy", nil, 200)
	amyAfterGlobal := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, amyID))
	if len(amyAfterGlobal.Groups) != 2 {
		t.Fatalf("Amy 应同步到两个分组（G1, G2）：%#v", amyAfterGlobal.Groups)
	}
	if _, found := findEntryByValue(amyAfterGlobal.Custom.Entries, "example.com"); found {
		t.Fatalf("Amy 不应再有已删除的 example.com")
	}
	if _, found := findEntryByValue(amyAfterGlobal.Custom.Entries, "b.example.com"); !found {
		t.Fatalf("Amy 应同步到新增的 b.example.com")
	}

	// 校验 GET /api/v1/admin/users 与 GET /api/v1/proxy 的 proxy_mode / followers_count。
	usersResp := mustJSON(t, admin, "GET", "/api/v1/admin/users", nil, 200)["items"].([]any)
	byID := map[int]map[string]any{}
	for _, raw := range usersResp {
		m := raw.(map[string]any)
		byID[int(m["id"].(float64))] = m
	}
	if byID[owner.ID]["proxy_mode"] != "global_owner" || int(byID[owner.ID]["followers_count"].(float64)) != 1 {
		t.Fatalf("所有者视图异常：%#v", byID[owner.ID])
	}
	if byID[tonyID]["proxy_mode"] != "custom" {
		t.Fatalf("Tony 视图 proxy_mode 异常：%#v", byID[tonyID])
	}
	if _, exists := byID[tonyID]["followers_count"]; exists {
		t.Fatalf("非所有者不应返回 followers_count：%#v", byID[tonyID])
	}
	if byID[amyID]["proxy_mode"] != "inherit" {
		t.Fatalf("Amy 视图 proxy_mode 异常：%#v", byID[amyID])
	}
	if byID[noNodeID]["proxy_mode"] != "inherit" {
		t.Fatalf("无节点普通用户 proxy_mode 应为 inherit：%#v", byID[noNodeID])
	}
	if byID[secAdmin.ID]["proxy_mode"] != "custom" {
		t.Fatalf("副管理员 proxy_mode 应为 custom：%#v", byID[secAdmin.ID])
	}

	tonyProxy := mustJSON(t, tony, "GET", "/api/v1/proxy", nil, 200)
	if tonyProxy["proxy_mode"] != "custom" {
		t.Fatalf("Tony GET /proxy 缺少 proxy_mode=custom：%#v", tonyProxy["proxy_mode"])
	}
	if _, exists := tonyProxy["followers_count"]; exists {
		t.Fatalf("普通用户 GET /proxy 不得包含 followers_count")
	}
	amyProxy := mustJSON(t, amy, "GET", "/api/v1/proxy", nil, 200)
	if amyProxy["proxy_mode"] != "inherit" {
		t.Fatalf("Amy GET /proxy 缺少 proxy_mode=inherit：%#v", amyProxy["proxy_mode"])
	}
	if _, exists := amyProxy["followers_count"]; exists {
		t.Fatalf("普通用户 GET /proxy 不得包含 followers_count")
	}
	ownerProxy := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	if ownerProxy["proxy_mode"] != "global_owner" || int(ownerProxy["followers_count"].(float64)) != 1 {
		t.Fatalf("管理员 GET /proxy 异常：mode=%v followers=%v", ownerProxy["proxy_mode"], ownerProxy["followers_count"])
	}
	adminViewTony := mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(tonyID), nil, 200)
	if adminViewTony["proxy_mode"] != "custom" || int(adminViewTony["followers_count"].(float64)) != 0 {
		t.Fatalf("管理员查看他人 GET /proxy 异常：mode=%v followers=%v", adminViewTony["proxy_mode"], adminViewTony["followers_count"])
	}

	// Tony 在 custom 下自建条目 tony.example.com 和一条指向旧本地分组 G1 的条目。
	tonyLocalG1 := tonyAfterGlobal.Groups[0].ID
	tonyAdd := mustJSON(t, tony, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": tonyAfterGlobal.Revision, "source": "tony.example.com", "target": "direct",
	}, 200)
	tonyRev := int(tonyAdd["policy"].(map[string]any)["revision"].(float64))
	mustJSON(t, tony, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": tonyRev, "source": "old-group.example.com", "target": "group:" + itoa(tonyLocalG1),
	}, 200)

	// Tony 切回 inherit：分组与继承条目与 Amy 一致，tony.example.com 保留，指向被删分组的规则停用并写 notice。
	swBack := mustJSON(t, admin, "PUT", "/api/v1/admin/users/"+itoa(tonyID)+"/proxy-mode", map[string]any{"mode": "inherit"}, 200)
	if swBack["ok"] != true || swBack["proxy_mode"] != contracts.ProxyModeInherit {
		t.Fatalf("切回 inherit 响应异常：%v", swBack)
	}
	tonyRestored := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, tonyID))
	if tonyRestored.OverrideGlobal {
		t.Fatalf("切回 inherit 后 OverrideGlobal 应为 false")
	}
	if got, ok := findEntryByValue(tonyRestored.Custom.Entries, "tony.example.com"); !ok || !got.Enabled || got.Inherited != nil {
		t.Fatalf("切回 inherit 后应保留用户自建条目 tony.example.com：%+v", got)
	}
	if got, ok := findEntryByValue(tonyRestored.Custom.Entries, "old-group.example.com"); !ok || got.Enabled || got.Target != "proxy" || got.Notice == "" {
		t.Fatalf("切回 inherit 后指向被删分组的用户条目应停用并写 notice：%+v", got)
	}
	// 比较 Tony 与 Amy 的分组（忽略本地 GroupID）和继承条目（忽略 ID 和本地 GroupID）。
	groupKey := func(g contracts.ProxyGroup) string {
		return fmt.Sprintf("%s|%s|%d|%d|%s", g.Name, g.Kind, g.IntervalSeconds, g.ToleranceMS, strings.Join(g.Members, ","))
	}
	var tonyGKeys, amyGKeys []string
	for _, g := range tonyRestored.Groups {
		tonyGKeys = append(tonyGKeys, groupKey(g))
	}
	for _, g := range amyAfterGlobal.Groups {
		amyGKeys = append(amyGKeys, groupKey(g))
	}
	slices.Sort(tonyGKeys)
	slices.Sort(amyGKeys)
	if !reflect.DeepEqual(tonyGKeys, amyGKeys) {
		t.Fatalf("切回 inherit 后 Tony 分组与 Amy 不一致：\ntony=%v\namy=%v", tonyGKeys, amyGKeys)
	}
	inhSignature := func(pol contracts.ProxyPolicy) []string {
		gNames := map[int]string{}
		for _, g := range pol.Groups {
			gNames[g.ID] = g.Name
		}
		var out []string
		for _, e := range pol.Custom.Entries {
			if e.Inherited == nil {
				continue
			}
			target := e.Target
			if strings.HasPrefix(target, "group:") {
				if gid, convErr := strconv.Atoi(strings.TrimPrefix(target, "group:")); convErr == nil {
					target = "group:" + gNames[gid]
				}
			}
			out = append(out, fmt.Sprintf("%d:%d|%s|%s|%s|%t|%t", e.Inherited.OwnerID, e.Inherited.GroupID, e.Kind, e.Value, target, e.Enabled, e.Bypass))
		}
		slices.Sort(out)
		return out
	}
	if !reflect.DeepEqual(inhSignature(tonyRestored), inhSignature(amyAfterGlobal)) {
		t.Fatalf("切回 inherit 后 Tony 继承条目与 Amy 不一致：\ntony=%v\namy=%v", inhSignature(tonyRestored), inhSignature(amyAfterGlobal))
	}

	// 切回后所有者 followers_count 应恢复为 2。
	_, followers, err := s.userProxyMode(ctx, owner.ID)
	if err != nil || followers != 2 {
		t.Fatalf("切回 inherit 后 followers 应为 2：got=%d err=%v", followers, err)
	}
}

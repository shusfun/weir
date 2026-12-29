package center

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/proxygroupversion"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
)

func TestProxyTargetsMigration(t *testing.T) {
	p := contracts.ProxyPolicy{Custom: contracts.CustomRules{Version: 2, Entries: []contracts.CustomEntry{{ID: "a", Target: "group:2", Enabled: true}, {ID: "b", Target: "reject", Value: "keep.example", Enabled: true}}, Pending: &contracts.CustomCandidate{Entries: []contracts.CustomEntry{{ID: "c", Target: "node:9", Enabled: true}}}}}
	p = migrateProxyTargets(p)
	if p.Version != 3 || p.Custom.Entries[0].Target != "proxy" || p.Custom.Entries[1].Enabled || p.Custom.Entries[1].Notice != "已不支持拒绝" || p.Custom.Pending.Entries[0].Target != "proxy" {
		t.Fatal(p)
	}
	if !reflect.DeepEqual(p, migrateProxyTargets(p)) {
		t.Fatal("迁移不幂等")
	}
	p.TargetMigration = nil
	if len(migrateProxyTargets(p).TargetMigration) > 0 {
		t.Fatal("重复提示")
	}
}

func TestProxyGroupValidation(t *testing.T) {
	g := contracts.ProxyGroup{ID: 1, Name: "主备", Kind: "fallback", Members: []string{"node:1", "chain:2"}, IntervalSeconds: 60}
	for _, tt := range []struct {
		name, field string
		change      func(*contracts.ProxyGroup)
	}{
		{"空名", "name", func(g *contracts.ProxyGroup) { g.Name = "" }},
		{"内置重名", "name", func(g *contracts.ProxyGroup) { g.Name = "DIRECT" }},
		{"重名", "name", func(g *contracts.ProxyGroup) { g.Name = "已有" }},
		{"空成员", "members", func(g *contracts.ProxyGroup) { g.Members = nil }},
		{"组嵌套", "members", func(g *contracts.ProxyGroup) { g.Members = []string{"group:2"} }},
		{"未授权", "members", func(g *contracts.ProxyGroup) { g.Members = []string{"node:9"} }},
		{"重复", "members", func(g *contracts.ProxyGroup) { g.Members = []string{"node:1", "node:1"} }},
		{"过多", "members", func(g *contracts.ProxyGroup) { g.Members = make([]string, 51) }},
		{"方式", "kind", func(g *contracts.ProxyGroup) { g.Kind = "load-balance" }},
		{"容差", "tolerance_ms", func(g *contracts.ProxyGroup) { g.ToleranceMS = -1 }},
		{"间隔", "interval_seconds", func(g *contracts.ProxyGroup) { g.IntervalSeconds = 29 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidate := g
			tt.change(&candidate)
			field, _ := validateProxyGroup(candidate, contracts.ProxyPolicy{Groups: []contracts.ProxyGroup{{ID: 2, Name: "已有"}}}, map[string]bool{"node:1": true, "chain:2": true, "group:2": true})
			if field != tt.field {
				t.Fatalf("字段=%s", field)
			}
		})
	}
	if f, d := validateProxyGroup(g, contracts.ProxyPolicy{}, map[string]bool{"node:1": true, "chain:2": true}); f != "" {
		t.Fatal(f, d)
	}
}

func TestProxyGroupsHTTPFlow(t *testing.T) {
	s, admin, gate := setupGate(t)
	ctx := t.Context()
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	user := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "groups@example.test", "password": "Groups2026", "all_nodes": true}, 200)
	uid := int(user["id"].(float64))
	owner := login(t, s, "groups@example.test", "Groups2026")
	buf := captureLog(t)
	trace := "0123456789abcdef0123456789abcdef"
	headers := map[string]string{"traceparent": "00-" + trace + "-1111111111111111-01"}
	body := map[string]any{"revision": 0, "name": "测试组", "members": []string{"node:" + itoa(nid)}}
	w := owner.do("POST", "/api/v1/proxy/groups", body, headers)
	if w.Code != 200 || w.Header().Get("X-Trace-Id") != trace {
		t.Fatal(w.Code, w.Body)
	}
	created := decode(t, w)
	id := int(created["id"].(float64))
	layout := created["layout"].([]any)
	selection := layout[2].(map[string]any)
	automatic := layout[3].(map[string]any)
	if selection["kind"] != "select" || selection["hidden"] != false || !reflect.DeepEqual(selection["member_refs"], []any{"group:" + itoa(id) + ":auto", "node:" + itoa(nid)}) || automatic["kind"] != "url-test" || automatic["hidden"] != true {
		t.Fatalf("默认延迟组必须同时提供自动和手动选择：%v", layout)
	}
	p := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	if p.Revision != 1 || p.Groups[0].Kind != "url-test" || p.Groups[0].ToleranceMS != 50 {
		t.Fatal(p)
	}
	a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("proxy.group.post")).OnlyX(ctx)
	if a.Detail["trace_id"] != trace || !strings.Contains(buf.String(), "status=200") {
		t.Fatal("trace缺失")
	}
	mustJSON(t, owner, "PUT", "/api/v1/proxy?user=1", body, 403)
	mustJSON(t, owner, "POST", "/api/v1/proxy/groups", body, 409)
	// 同一并发版本只能有一个写入成功。
	body["revision"] = 1
	body["name"] = "管理员改名"
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes <- admin.do("PUT", "/api/v1/proxy/groups/"+itoa(id)+"?user="+itoa(uid), body, nil).Code
	}()
	go func() {
		defer wg.Done()
		codes <- owner.do("PUT", "/api/v1/proxy", map[string]any{"revision": 1, "hidden_lines": []string{"node:" + itoa(nid)}, "auto": map[string]any{"refresh_minutes": 60}}, nil).Code
	}()
	wg.Wait()
	close(codes)
	success, conflict := 0, 0
	for code := range codes {
		if code == 200 {
			success++
		}
		if code == 409 {
			conflict++
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("并发未受保护", success, conflict)
	}
	p = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	mustJSON(t, owner, "DELETE", "/api/v1/proxy/groups/"+itoa(id), map[string]any{"revision": p.Revision}, 200)
	p = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	body["revision"] = p.Revision
	body["name"] = "第二组"
	v := mustJSON(t, owner, "POST", "/api/v1/proxy/groups", body, 200)
	if int(v["id"].(float64)) <= id {
		t.Fatal("编号被复用")
	}
	s.Store.Ent.Gate.UpdateOneID(int(gate.id)).SetStatus("revoked").ExecX(ctx)
	v = mustJSON(t, owner, "GET", "/api/v1/proxy", nil, 200)
	if v["groups"].([]any)[0].(map[string]any)["valid_members"] != float64(0) {
		t.Fatal("撤销后仍输出成员")
	}
}

func TestAdminGroupsInheritAndUserOverride(t *testing.T) {
	s, admin, gate := setupGate(t)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "inherited@example.test", "password": "Groups2026", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	group := mustJSON(t, admin, "POST", "/api/v1/proxy/groups?user=1", map[string]any{"revision": 0, "name": "公共组", "kind": "select", "members": []string{"node:" + itoa(nid)}}, 200)
	if len(s.Store.Ent.ProxyGroupVersion.Query().AllX(t.Context())) != 1 {
		t.Fatal("管理员分组版本未写入")
	}
	view := mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(uid), nil, 200)
	if len(view["groups"].([]any)) != 1 {
		t.Fatalf("用户未继承管理员分组: %v", view["groups"])
	}
	local := view["groups"].([]any)[0].(map[string]any)["group"].(map[string]any)
	rev := int(view["policy"].(map[string]any)["revision"].(float64))
	mustJSON(t, admin, "PUT", "/api/v1/proxy/groups/"+itoa(int(local["id"].(float64)))+"?user="+itoa(uid), map[string]any{"revision": rev, "name": "用户组", "kind": "select", "members": []string{"node:" + itoa(nid)}}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/proxy/groups/1?user=1", map[string]any{"revision": 1, "name": "管理员改名", "kind": "select", "members": []string{"node:" + itoa(nid)}}, 200)
	view = mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(uid), nil, 200)
	if view["groups"].([]any)[0].(map[string]any)["group"].(map[string]any)["name"] != "用户组" {
		t.Fatal("用户已修改的分组被管理员覆盖")
	}
	_ = group
}

func TestPartialNodeGrantsFollowAdminGroupVersions(t *testing.T) {
	s, admin, gate := setupGate(t)
	ctx := t.Context()
	ids := make([]int, 3)
	refs := make([]string, 3)
	for i, name := range []string{"授权甲", "授权乙", "未授权丙"} {
		node := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": name, "skip_probe": true}, 200)
		ids[i] = int(node["id"].(float64))
		refs[i] = "node:" + itoa(ids[i])
	}
	const email = "partial-groups@example.test"
	const password = "GroupTest9v2Sec"
	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": email, "password": password, "all_nodes": false, "node_ids": ids[:2]}, 200)
	uid := int(created["id"].(float64))
	owner := login(t, s, email, password)
	buf := captureLog(t)
	const trace = "01111111111111111111111111111111"
	headers := map[string]string{"traceparent": "00-" + trace + "-1111111111111111-01"}
	const proxy = "/api/v1/proxy"
	const groups = proxy + "/groups"
	adminGroup := map[string]any{"revision": 0, "name": "管理员主备", "kind": "fallback", "members": []string{refs[1], refs[2], refs[0]}}
	mustJSON(t, admin, "POST", groups, adminGroup, 200)
	mustJSON(t, admin, "POST", groups, map[string]any{"revision": 1, "name": "仅匹配一条", "members": refs[1:]}, 200)
	viewResponse := owner.do("GET", proxy, nil, headers)
	if viewResponse.Code != 200 || viewResponse.Header().Get("X-Trace-Id") != trace {
		t.Fatalf("代理页交付失败：HTTP %d", viewResponse.Code)
	}
	view := decode(t, viewResponse)
	policy := func() contracts.ProxyPolicy { return mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)) }
	p := policy()
	if len(p.Groups) != 1 || !reflect.DeepEqual(p.Groups[0].Members, []string{refs[1], refs[0]}) {
		t.Fatalf("管理员组应按授权裁剪并保留成员顺序：%+v", p.Groups)
	}
	id := p.Groups[0].ID
	root := view["layout"].([]any)[0].(map[string]any)["member_refs"]
	if !reflect.DeepEqual(root, []any{"auto", "group:" + itoa(id), refs[0], refs[1]}) {
		t.Fatalf("第一层缺少自动选择、继承组或单节点：%v", root)
	}

	links := mustJSON(t, owner, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	sub := "/sub/" + links[0].(map[string]any)["token"].(string)
	main := owner.do("GET", sub+"?target=clash", nil, headers)
	if main.Code != 200 || main.Header().Get("X-Trace-Id") != trace || strings.Contains(main.Body.String(), "仅匹配一条") || !strings.Contains(main.Body.String(), "管理员主备") {
		t.Fatalf("主订阅没有应用继承策略：HTTP %d", main.Code)
	}
	for _, key := range []string{"auto", "single", "group-" + itoa(id)} {
		res := owner.do("GET", sub+"/group/"+key, nil, headers)
		decoded, err := base64.StdEncoding.DecodeString(res.Body.String())
		if res.Code != 200 || res.Header().Get("X-Weir-Policy-Revision") != itoa(p.Revision) || res.Header().Get("Cache-Control") != "no-store" || err != nil || strings.Contains(string(decoded), "未授权丙") {
			t.Fatalf("group %s 未按授权交付：HTTP %d err=%v", key, res.Code, err)
		}
		if len(strings.Split(strings.TrimSpace(string(decoded)), "\n")) != 2 {
			t.Fatalf("group %s expected 2 nodes, got %q", key, decoded)
		}
	}
	if !strings.Contains(buf.String(), "proxy.group.inherit") || !strings.Contains(buf.String(), "subscription delivery") || !strings.Contains(buf.String(), "trace="+trace) {
		t.Fatal("缺少继承与订阅交付 trace")
	}
	if policy().Revision != p.Revision {
		t.Fatal("重复拉取修改了策略版本")
	}
	single := mustJSON(t, owner, "POST", "/api/v1/me/links", map[string]any{"all_nodes": false, "node_ids": ids[:1]}, 200)
	limited := owner.do("GET", "/sub/"+single["token"].(string)+"?target=clash", nil, headers)
	if limited.Code != 200 || strings.Contains(limited.Body.String(), "管理员主备") || !strings.Contains(limited.Body.String(), "proxies:") || strings.Contains(limited.Body.String(), "proxy-providers:") {
		t.Fatalf("只含一个继承成员的链接应保留单节点：HTTP %d %s", limited.Code, limited.Body.String())
	}

	mustJSON(t, owner, "POST", groups, map[string]any{"revision": p.Revision, "name": "越权组", "members": refs[2:]}, 400)
	mustJSON(t, owner, "POST", groups, map[string]any{"revision": p.Revision, "name": "我的组", "members": refs[:1]}, 200)
	userPath := "/api/v1/admin/users/" + itoa(uid)
	mustJSON(t, admin, "PATCH", userPath, map[string]any{"node_ids": ids[:1]}, 200)
	if res := owner.do("GET", sub+"/group/group-"+itoa(id), nil, headers); res.Code != 404 {
		t.Fatalf("授权降到一条后旧分组入口未下线：HTTP %d", res.Code)
	}
	if p = policy(); len(p.Groups) != 1 || p.Groups[0].Name != "我的组" {
		t.Fatalf("撤权后应保留用户自己的组：%+v", p.Groups)
	}

	adminGroup["revision"] = 2
	adminGroup["name"] = "更新后的主备"
	mustJSON(t, admin, "PUT", groups+"/1", adminGroup, 200)
	adminGroup["revision"] = 3
	mustJSON(t, admin, "PUT", groups+"/1", adminGroup, 200)
	versions := s.Store.Ent.ProxyGroupVersion.Query().Where(proxygroupversion.GroupIDEQ(1)).Order(proxygroupversion.ByValidFrom()).AllX(ctx)
	if len(versions) != 2 || versions[0].ValidUntil == nil || !versions[0].ValidUntil.Equal(versions[1].ValidFrom) || versions[1].ValidUntil != nil {
		t.Fatalf("分组拉链没有准确记录变更：%+v", versions)
	}
	mustJSON(t, admin, "PATCH", userPath, map[string]any{"node_ids": ids[:2]}, 200)
	mustJSON(t, owner, "GET", proxy, nil, 200)
	if p = policy(); len(p.Groups) != 2 || p.Groups[0].ID != id || p.Groups[0].Name != "更新后的主备" || p.Groups[1].Name != "我的组" {
		t.Fatalf("恢复授权后应按原编号跟随最新版：%+v", p.Groups)
	}
}

func TestProxySameNameMembersInViewAndPlan(t *testing.T) {
	s, admin, gate := setupGate(t)
	ctx := t.Context()
	refs := []string{}
	entries := []Entry{}
	for i := 0; i < 2; i++ {
		v := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": "美东", "skip_probe": true}, 200)
		id := int(v["id"].(float64))
		ref := "node:" + itoa(id)
		refs = append(refs, ref)
		entries = append(entries, Entry{NodeID: id, Ref: ref, Name: "美东", Type: "ss2022", URI: "socks5://test:secret@203.0.113.1:1080#美东"})
	}
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "same-name@example.test", "password": "SameName2026", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	view := mustJSON(t, admin, "POST", "/api/v1/proxy/groups?user="+itoa(uid), map[string]any{"revision": 0, "name": "双线路", "kind": "select", "members": refs}, 200)
	layout := view["layout"].([]any)
	root := layout[0].(map[string]any)
	rootRefs := root["member_refs"].([]any)
	if len(rootRefs) != 2 || rootRefs[0] != "auto" || rootRefs[1] != "group:1" {
		t.Fatalf("同名成员错误地单独输出：%v", rootRefs)
	}
	group := layout[2].(map[string]any)
	memberRefs := group["member_refs"].([]any)
	members := group["members"].([]any)
	if len(memberRefs) != 2 || memberRefs[0] != refs[0] || memberRefs[1] != refs[1] || members[0] == members[1] {
		t.Fatalf("页面布局丢失或混淆同名线路：%v", group)
	}
	user := s.Store.Ent.User.GetX(ctx, uid)
	planned, err := s.planEntries(ctx, user, entries, false)
	if err != nil {
		t.Fatal(err)
	}
	plan, items := s.subPlan(ctx, planned)
	names := []string{"美东", "美东（" + refs[1] + "）"}
	groups, _ := plan.Layout(names, items)
	if !reflect.DeepEqual(groups[2].MemberRefs, refs) || len(groups[0].MemberRefs) != 2 {
		t.Fatalf("真实计划丢失同名线路：%+v", groups)
	}
	path := "/api/v1/proxy/groups/1?user=" + itoa(uid)
	invalid := mustJSON(t, admin, "PUT", path, map[string]any{"revision": 1, "name": "双线路", "kind": "select", "members": []string{}}, 400)
	if invalid["error"].(map[string]any)["code"] != "invalid_group_members" || mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Revision != 1 {
		t.Fatal("移除最后成员必须拒绝且不写入", invalid)
	}
	actor, err := s.systemActor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		code, result := call(actor, func(c *gin.Context) { s.writeProxyGroup(c, false) }, method, gin.Params{{Key: "group", Value: "1"}}, url.Values{"user": {itoa(uid)}}, map[string]any{"revision": 1, "name": "试运行", "kind": "select", "members": refs[:1]}, true)
		if code != 200 || result["dry_run"] == nil || mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Revision != 1 {
			t.Fatalf("分组 %s 试运行写入：%d %v", method, code, result)
		}
	}
	user.Update().SetAllNodes(false).SetNodeIds([]int{entries[0].NodeID}).ExecX(ctx)
	planned, err = s.planEntries(ctx, user, entries, false)
	if err != nil {
		t.Fatal(err)
	}
	plan, items = s.subPlan(ctx, planned)
	groups, _ = plan.Layout(names[:1], items)
	if len(items) != 1 || !reflect.DeepEqual(groups[1].MemberRefs, refs[:1]) || !reflect.DeepEqual(groups[2].MemberRefs, refs[:1]) || len(groups[0].MemberRefs) != 2 {
		t.Fatalf("重新授权后仍输出失效引用：%+v", groups)
	}
	view = mustJSON(t, admin, "GET", "/api/v1/proxy?user="+itoa(uid), nil, 200)
	membersView := view["groups"].([]any)[0].(map[string]any)["members"].([]any)
	if membersView[1].(map[string]any)["available"] != false || membersView[1].(map[string]any)["reason"] == "" {
		t.Fatal("失效成员缺少原因", membersView)
	}
}

func TestClientIdentificationHistory(t *testing.T) {
	for ua, want := range map[string]string{
		"FlClash/v0.9.2 clash-verge Platform/windows": "FlClash", "FlClash/v0.9.3 clash-verge Platform/android": "FlClash",
		"Clash-Verge-Rev/2.4 clash.meta": "Clash Verge Rev", "Clash Party/1.0 mihomo": "Clash Party", "mihomo.party/1.0 clash-verge": "Mihomo Party", "FlyClash/1.0 clash-verge": "FlyClash", "ClashMetaForAndroid/2 mihomo": "Clash Meta for Android", "nyanpasu clash-verge": "Clash Nyanpasu", "Stash/3 clash": "Stash", "Shadowrocket/2.2": "Shadowrocket", "": "",
	} {
		if got := clientName(ua); got != want {
			t.Errorf("%s = %q，期望 %q", ua, got, want)
		}
	}
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	links := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	lid := int(links[0].(map[string]any)["id"].(float64))
	row := s.Store.Ent.SubPull.Create().SetLinkID(lid).SetUserID(1).SetAt(time.Now()).SetUserAgent("FlClash/v0.9.3 clash-verge Platform/android").SetClient("Clash Verge").SetStatus("ok").SaveX(ctx)
	v := mustJSON(t, admin, "GET", "/api/v1/me/link-stats", nil, 200)["items"].([]any)[0].(map[string]any)
	if v["clients"].([]any)[0].(map[string]any)["name"] != "FlClash" || v["last_pull"].(map[string]any)["client"] != "FlClash" {
		t.Fatalf("历史识别=%v", v)
	}
	if s.Store.Ent.SubPull.GetX(ctx, row.ID).Client != "Clash Verge" {
		t.Fatal("修改了历史行")
	}
}

func TestProxyGroupCapabilities(t *testing.T) {
	s, admin, gate := setupGate(t)
	ctx := t.Context()
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(gate.id), "preset": "ss2022", "skip_probe": true}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "group-draft@example.test", "password": "GroupDraft2026", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)
	args := map[string]any{"revision": 0, "user_id": uid, "name": "草稿主备", "members": "node:" + itoa(int(n["id"].(float64)))}
	text, bad := toolText(t, h, m.webToken, "submit_draft", map[string]any{"explain": "建立主备组", "steps": []any{map[string]any{"action": "proxy.group_create", "args": args}}})
	if bad {
		t.Fatal(text)
	}
	if len(mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Groups) != 0 {
		t.Fatal("预演写入了分组")
	}
	d := mustJSON(t, admin, "GET", "/api/v1/admin/ai/drafts", nil, 200)["drafts"].([]any)[0].(map[string]any)
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", nil, 200)
	p := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	if len(p.Groups) != 1 || p.Groups[0].Name != "草稿主备" {
		t.Fatalf("确认后=%+v", p.Groups)
	}
	id := p.Groups[0].ID
	ref, ok, err := s.resolveObject(ctx, "proxy_group", itoa(uid)+":"+itoa(id))
	if err != nil || !ok || ref.Owner != uid || ref.Name != "草稿主备" {
		t.Fatalf("复合对象引用=%+v %v %v", ref, ok, err)
	}
	if _, ok, err := s.resolveObject(ctx, "proxy_group", "999999:"+itoa(id)); err != nil || ok {
		t.Fatalf("用户局部编号串到了其他用户: ok=%v err=%v", ok, err)
	}
	actor := systemActor(ctx)
	actor.Set("account", s.Store.Ent.User.GetX(ctx, 1))
	x := &execCtx{actor: actor, created: map[string]int{}, tags: map[string]string{}}
	update, _ := findOpCap("proxy.group_update")
	undo, err := update.exec(ctx, s, x, &DraftStep{Args: map[string]any{"revision": p.Revision, "user_id": uid, "group_id": id, "name": "改名", "interval_seconds": 120}})
	if err != nil || undo == nil {
		t.Fatalf("更新=%v", err)
	}
	if err := undo(ctx); err != nil {
		t.Fatal(err)
	}
	g := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Groups[0]
	if g.Name != "草稿主备" || g.IntervalSeconds != contracts.DefaultGroupIntervalSeconds || !reflect.DeepEqual(g.Members, p.Groups[0].Members) {
		t.Fatalf("更新撤回=%+v", g)
	}
	create, _ := findOpCap("proxy.group_create")
	args["name"] = "可撤回的新组"
	args["revision"] = mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Revision
	undo, err = create.exec(ctx, s, x, &DraftStep{Args: args})
	if err != nil || undo == nil {
		t.Fatalf("新建=%v", err)
	}
	if err := undo(ctx); err != nil {
		t.Fatal(err)
	}
	if groups := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Groups; len(groups) != 1 || groups[0].ID != id {
		t.Fatalf("新建撤回=%+v", groups)
	}
}

func TestEffectiveMinuteBoundary(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	at := minuteOf(time.Now()).Add(-time.Minute)
	for i, bytes := range []int64{(1 << 20) - 1, 1 << 20, 2 << 20} {
		s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(i + 1).SetAt(at).SetBytes(bytes).SetSeconds(20).ExecX(ctx)
	}
	s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(4).SetAt(minuteOf(time.Now())).SetBytes(10 << 20).SetSeconds(20).ExecX(ctx)
	r, err := s.userRatesAt(ctx, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(r) != 2 || r[pathKey(2, 0)].P90 != float64(1<<20)/20 || r[pathKey(4, 0)].known() {
		t.Fatalf("边界=%+v", r)
	}
	// 同一分钟的两次小增量累计达到阈值后才参与，不按单次上报过滤。
	s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(5).SetAt(at).SetBytes(512<<10).SetSeconds(10).OnConflictColumns(ratesample.FieldUserID, ratesample.FieldNodeID, ratesample.FieldChainID, ratesample.FieldAt).AddBytes(512 << 10).AddSeconds(10).ExecX(ctx)
	s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(5).SetAt(at).SetBytes(512<<10).SetSeconds(10).OnConflictColumns(ratesample.FieldUserID, ratesample.FieldNodeID, ratesample.FieldChainID, ratesample.FieldAt).AddBytes(512 << 10).AddSeconds(10).ExecX(ctx)
	r, err = s.userRatesAt(ctx, 1, time.Now())
	if err != nil || r[pathKey(5, 0)].Minutes != 1 || r[pathKey(5, 0)].P90 != float64(1<<20)/20 {
		t.Fatalf("累计=%+v %v", r, err)
	}
	if got := p90([]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}); got != 9 {
		t.Fatal(got)
	}
}

func TestIdleMeterAndLiveUnknown(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "idle@example.test", "password": "Idle2026", "all_nodes": true}, 200)
	report := func(seq int64, status string) {
		t.Helper()
		if code, b := g.call("POST", "/api/v1/agent/meter", contracts.MeterReport{Protocol: 2, Epoch: "idle", Seq: seq, Status: status}); code != 200 {
			t.Fatalf("%d %s", code, b)
		}
	}
	report(1, "unavailable")
	if s.Store.Ent.Sample.Query().Where(sample.ScopeEQ(sample.ScopeUser)).CountX(ctx) != 0 {
		t.Fatal("不可用上报产生样本")
	}
	report(2, "fresh")
	if rows := s.Store.Ent.Sample.Query().Where(sample.ScopeEQ(sample.ScopeUser)).AllX(ctx); len(rows) != 2 || rows[0].Traffic != 0 || rows[1].Traffic != 0 {
		t.Fatalf("空闲=%+v", rows)
	}
	if points, err := s.history(ctx, sample.ScopeUser, 2, 1); err != nil || points[len(points)-1].Traffic == nil || *points[len(points)-1].Traffic != 0 || points[0].Traffic != nil {
		t.Fatalf("曲线=%+v %v", points, err)
	}
	// 事务失败时撤回已写的样本和累计计数。
	s.Store.Ent.Sample.Delete().ExecX(ctx)
	cred := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(2)).OnlyX(ctx)
	gate := s.Store.Ent.Gate.GetX(ctx, int(g.id))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.applyMeter(cancelled, gate, contracts.MeterReport{Protocol: 2, Epoch: "failure", Seq: 3, Status: "fresh", Usage: []contracts.MeterSample{{StatsKey: cred.StatsKey, Down: 1}}}); err == nil {
		t.Fatal("取消应失败")
	}
	if s.Store.Ent.Sample.Query().Where(sample.ScopeEQ(sample.ScopeUser)).CountX(ctx) != 0 {
		t.Fatal("失败产生假零")
	}
	var hub liveHub
	now := time.Now()
	for i, users := range [][]contracts.MeterSample{{{StatsKey: "idle"}}, {{StatsKey: "idle"}}, nil, {{StatsKey: "idle", Down: 10}}, {{StatsKey: "idle", Down: 1}}} {
		hub.ingest(1, contracts.LiveReport{At: now.Add(time.Duration(i) * 2 * time.Second), Users: users})
	}
	frames := hub.frames(1, time.Time{})
	if len(frames) != 4 {
		t.Fatal(len(frames))
	}
	if r, ok := frames[0].Keys["idle"]; !ok || r.Down != 0 {
		t.Fatal("已知空闲应为零")
	}
	for _, f := range frames[1:] {
		if _, ok := f.Keys["idle"]; ok {
			t.Fatal("缺失、首次或回退应未知")
		}
	}
	_, _ = json.Marshal(frames)
}

func TestGroupRulesPresetInheritanceAndStrictReject(t *testing.T) {
	s, admin, gate := setupGate(t)
	ctx := t.Context()
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) {
		return "checker", "group-rules-test", nil
	}
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) { return nil, nil }
	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": "直连甲", "skip_probe": true}, 200)["id"].(float64))
	n2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": "直连乙", "skip_probe": true}, 200)["id"].(float64))
	n3 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "name": "兜底丙", "skip_probe": true}, 200)["id"].(float64))
	refs := []string{"node:" + itoa(n1), "node:" + itoa(n2)}

	initView := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	var githubDomains []string
	for _, item := range initView["presets"].([]any) {
		m := item.(map[string]any)
		if m["key"] == "github" {
			for _, d := range m["domains"].([]any) {
				githubDomains = append(githubDomains, d.(string))
			}
		}
	}
	if len(githubDomains) < 5 {
		t.Fatalf("缺少 GitHub 快捷预设：%v", initView["presets"])
	}

	gCreated := mustJSON(t, admin, "POST", "/api/v1/proxy/groups", map[string]any{"revision": 0, "name": "GitHub直连", "kind": "url-test", "members": refs}, 200)
	gid := int(gCreated["id"].(float64))
	rev := int(gCreated["policy"].(map[string]any)["revision"].(float64))

	appended := mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev,
		"source":   strings.Join(githubDomains, "\n"),
		"target":   "group:" + itoa(gid),
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))
	appended = mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev,
		"source":   "auto-pool.example.com",
		"target":   "auto",
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))

	// 验证命中测试与 used_by 统计
	matchGH := mustJSON(t, admin, "POST", "/api/v1/proxy/custom/test", map[string]any{"revision": rev, "target": "api.github.com"}, 200)
	if matchGH["match"].(map[string]any)["policy"] != "GitHub直连" {
		t.Fatalf("GitHub 未命中固定分组：%v", matchGH)
	}
	matchAuto := mustJSON(t, admin, "POST", "/api/v1/proxy/custom/test", map[string]any{"revision": rev, "target": "auto-pool.example.com"}, 200)
	if matchAuto["match"].(map[string]any)["policy"] != "自动选择" {
		t.Fatalf("auto 规则未命中自动选择：%v", matchAuto)
	}
	adminGroupView := appended["groups"].([]any)[0].(map[string]any)
	if len(adminGroupView["used_by"].([]any)) != len(githubDomains) {
		t.Fatalf("分组 used_by 未统计关联规则：%v", adminGroupView["used_by"])
	}
	activeVer := s.Store.Ent.ProxyGroupVersion.Query().Where(proxygroupversion.GroupIDEQ(gid), proxygroupversion.ValidUntilIsNil()).OnlyX(ctx)
	if len(activeVer.Snapshot.Rules) != len(githubDomains) {
		t.Fatalf("拉链表快照未记录分组规则：%+v", activeVer.Snapshot.Rules)
	}

	// 普通用户具备两条授权成员时，同时继承分组与分组绑定的规则（不继承非分组的 auto 规则）
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "dev@example.test", "password": "DevUser2026", "all_nodes": false, "node_ids": []int{n1, n2, n3},
	}, 200)
	member := login(t, s, "dev@example.test", "DevUser2026")
	mView := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	mGroups := mView["groups"].([]any)
	if len(mGroups) != 1 {
		t.Fatalf("普通用户未继承分组：%v", mGroups)
	}
	localGID := int(mGroups[0].(map[string]any)["group"].(map[string]any)["id"].(float64))
	mEntries := mView["custom"].(map[string]any)["entries"].([]any)
	if len(mEntries) != len(githubDomains) {
		t.Fatalf("普通用户继承规则数不符：got=%d want=%d (%v)", len(mEntries), len(githubDomains), mEntries)
	}
	var ghEntryID, ghcrEntryID string
	for _, raw := range mEntries {
		e := raw.(map[string]any)
		if e["target"] != "group:"+itoa(localGID) {
			t.Fatalf("继承规则未映射到用户本地分组编号：%v", e)
		}
		if e["value"] == "github.com" {
			ghEntryID = e["id"].(string)
		}
		if e["value"] == "ghcr.io" {
			ghcrEntryID = e["id"].(string)
		}
	}

	links := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	subToken := links[0].(map[string]any)["token"].(string)
	clashSub := member.do("GET", "/sub/"+subToken+"?target=clash", nil, nil).Body.String()
	if !strings.Contains(clashSub, "DOMAIN-SUFFIX,github.com,GitHub直连") {
		t.Fatalf("普通用户 Clash 订阅缺少继承分组规则：\n%s", clashSub)
	}

	// 普通用户修改一条继承规则（转本地）、删除一条继承规则（记拒绝），管理员再新增一条规则时互不干扰
	mRev := int(mView["policy"].(map[string]any)["revision"].(float64))
	mView = mustJSON(t, member, "PATCH", "/api/v1/proxy/custom/entries/"+ghEntryID, map[string]any{"revision": mRev, "target": "direct"}, 200)
	mRev = int(mView["policy"].(map[string]any)["revision"].(float64))
	mView = mustJSON(t, member, "DELETE", "/api/v1/proxy/custom/entries/"+ghcrEntryID, map[string]any{"revision": mRev}, 200)

	appended = mustJSON(t, admin, "POST", "/api/v1/proxy/custom/append", map[string]any{
		"revision": rev, "source": "git.io", "target": "group:" + itoa(gid),
	}, 200)
	rev = int(appended["policy"].(map[string]any)["revision"].(float64))

	mView = mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	byVal := map[string]map[string]any{}
	for _, raw := range mView["custom"].(map[string]any)["entries"].([]any) {
		e := raw.(map[string]any)
		byVal[e["value"].(string)] = e
	}
	if byVal["github.com"]["target"] != "direct" || byVal["ghcr.io"] != nil || byVal["git.io"] == nil || byVal["git.io"]["target"] != "group:"+itoa(localGID) {
		t.Fatalf("本地覆盖、拒绝记录与增量继承未同时生效：%v", byVal)
	}

	// 停用组内全部节点时（仍保留兜底节点 n3 可输出订阅），固定分组规则严格输出 REJECT 并下发告警
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(n1), map[string]any{"enabled": false}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(n2), map[string]any{"enabled": false}, 200)
	emptyGroupView := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	firstAdminRule := emptyGroupView["custom"].(map[string]any)["entries"].([]any)[0].(map[string]any)
	if firstAdminRule["effective_target"] != "reject" || firstAdminRule["warning"] == nil {
		t.Fatalf("空组规则未标出拒绝告警：%v", firstAdminRule)
	}
	adminLinks := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	adminToken := adminLinks[0].(map[string]any)["token"].(string)
	adminClash := admin.do("GET", "/sub/"+adminToken+"?target=clash", nil, nil).Body.String()
	if !strings.Contains(adminClash, "DOMAIN-SUFFIX,github.com,REJECT") || strings.Contains(adminClash, "DOMAIN-SUFFIX,github.com,PROXY") {
		t.Fatalf("空组规则未严格输出 REJECT：\n%s", adminClash)
	}

	// 删除分组时：管理员本地规则停用并保留提示；普通用户未改动的继承规则移除、已改动的本地规则保留
	rev = int(emptyGroupView["policy"].(map[string]any)["revision"].(float64))
	afterDel := mustJSON(t, admin, "DELETE", "/api/v1/proxy/groups/"+itoa(gid), map[string]any{"revision": rev}, 200)
	delRule := afterDel["custom"].(map[string]any)["entries"].([]any)[0].(map[string]any)
	notice, _ := delRule["notice"].(string)
	if delRule["enabled"] != false || !strings.Contains(notice, "已删除") {
		t.Fatalf("删组后本地规则未停用并写明原因：%v", delRule)
	}
	mAfterDel := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	mRemaining := mAfterDel["custom"].(map[string]any)["entries"].([]any)
	if len(mRemaining) != 1 || mRemaining[0].(map[string]any)["value"] != "github.com" || mRemaining[0].(map[string]any)["target"] != "direct" {
		t.Fatalf("管理员删组后普通用户规则清理异常：%v", mRemaining)
	}
}

func TestProxyGroupEdgeInterval600sLazyAndNonEdge30s(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	db := s.Store.Ent

	cert := db.Certificate.Create().
		SetName("edge-group-cert").
		SetDomain("origin.example.test").
		SetSource(certificate.SourceAcme).
		SetCertPem("").
		SetKeyPem("").
		SetNotAfter(time.Now().Add(24 * time.Hour)).
		SaveX(ctx)
	pool := db.EdgePool.Create().SetName("分组优选池").SaveX(ctx)
	db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("12340001").SetAddr("104.16.70.1").SetLabel("E1").SetState(edgecandidate.StateActive).SaveX(ctx)

	edgeNodeRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(fg.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2053,
		"name":         "CF优选节点",
		"edge_mode":    "edge",
		"edge_pool_id": pool.ID,
		"settings":     map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws"},
		"skip_probe":   true,
	}, 200)
	edgeNodeID := int(edgeNodeRes["id"].(float64))

	plainNodeRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(fg.id),
		"preset":     "ss2022",
		"name":       "普通直连节点",
		"skip_probe": true,
	}, 200)
	plainNodeID := int(plainNodeRes["id"].(float64))

	createdUser := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":     "pg-edge@example.test",
		"password":  "GroupEdge2026",
		"all_nodes": true,
		"unlimited": true,
	}, 200)
	uid := int(createdUser["id"].(float64))
	userDetail := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid), nil, 200)
	token := userDetail["link_items"].([]any)[0].(map[string]any)["token"].(string)

	userClient := login(t, s, "pg-edge@example.test", "GroupEdge2026")
	view := mustJSON(t, userClient, "GET", "/api/v1/proxy", nil, 200)
	rev := int(view["policy"].(map[string]any)["revision"].(float64))

	// 创建 1 个仅含 CF 节点的组（请求间隔 30s -> 输出时升至 600s + lazy:true）和 1 个仅含普通节点的组（保留 30s + lazy:false）
	cfCreated := mustJSON(t, userClient, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision":         rev,
		"name":             "优选测速组",
		"kind":             "url-test",
		"members":          []string{"node:" + itoa(edgeNodeID)},
		"interval_seconds": 30,
	}, 200)
	rev = int(cfCreated["policy"].(map[string]any)["revision"].(float64))
	mustJSON(t, userClient, "POST", "/api/v1/proxy/groups", map[string]any{
		"revision":         rev,
		"name":             "普通测速组",
		"kind":             "url-test",
		"members":          []string{"node:" + itoa(plainNodeID)},
		"interval_seconds": 30,
	}, 200)

	// 1. mihomo 订阅校验
	mihomoResp := admin.do("GET", "/sub/"+token+"?target=mihomo", nil, nil)
	if mihomoResp.Code != 200 {
		t.Fatalf("mihomo sub = %d %s", mihomoResp.Code, mihomoResp.Body.String())
	}
	if strings.Contains(mihomoResp.Body.String(), "Weir · 候选探测") {
		t.Fatalf("mihomo sub must not contain hidden probe group: %s", mihomoResp.Body.String())
	}
	var mihomoDoc struct {
		Proxies   []map[string]any          `yaml:"proxies"`
		Groups    []map[string]any          `yaml:"proxy-groups"`
		Providers map[string]map[string]any `yaml:"proxy-providers"`
	}
	if err := yaml.Unmarshal(mihomoResp.Body.Bytes(), &mihomoDoc); err != nil {
		t.Fatal(err)
	}
	if len(mihomoDoc.Proxies) == 0 || len(mihomoDoc.Providers) != 0 {
		t.Fatalf("expected inline proxies and no proxy-providers in mihomo sub: %s", mihomoResp.Body.String())
	}
	seenGroups := map[string]bool{}
	for _, g := range mihomoDoc.Groups {
		name, _ := g["name"].(string)
		if g["type"] == "select" || name == subout.GroupCenterDirect {
			continue
		}
		seenGroups[name] = true
		wantInterval, wantLazy := 30, true
		if name == "自动选择" || name == "优选测速组 · 自动选择" {
			wantInterval = contracts.DefaultEdgeGroupIntervalSeconds
		} else if name != "普通测速组 · 自动选择" {
			t.Fatalf("unexpected url-test group %q", name)
		}
		if g["interval"] != wantInterval || g["lazy"] != wantLazy {
			t.Fatalf("mihomo group %q interval=%v lazy=%v, want interval=%d lazy=%v", name, g["interval"], g["lazy"], wantInterval, wantLazy)
		}
	}
	if len(seenGroups) != 3 {
		t.Fatalf("expected 3 automatic groups, got %+v", seenGroups)
	}

	// 2. sing-box 订阅校验：CF 组 600s、非 CF 组 30s
	sbResp := admin.do("GET", "/sub/"+token+"?target=sing-box", nil, nil)
	if sbResp.Code != 200 {
		t.Fatalf("sing-box sub = %d %s", sbResp.Code, sbResp.Body.String())
	}
	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbResp.Body.Bytes(), &sbDoc); err != nil {
		t.Fatal(err)
	}
	sbIntervals := map[string]string{}
	for _, ob := range sbDoc.Outbounds {
		if ob["type"] == "urltest" {
			tag, _ := ob["tag"].(string)
			iv, _ := ob["interval"].(string)
			sbIntervals[tag] = iv
		}
	}
	for tag, want := range map[string]string{
		"自动选择":         "600s",
		"优选测速组 · 自动选择": "600s",
		"普通测速组 · 自动选择": "30s",
	} {
		if sbIntervals[tag] != want {
			t.Fatalf("singbox %q interval=%q want %q (all=%+v)", tag, sbIntervals[tag], want, sbIntervals)
		}
	}
}

func TestMigrateGroupInterval300Idempotent(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "preset": "ss2022", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "mig300@example.test", "password": "Mig300Password", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	userRow := s.Store.Ent.User.GetX(ctx, uid)
	pol := contracts.ProxyPolicy{
		Version:  3,
		Revision: 1,
		Groups: []contracts.ProxyGroup{
			{ID: 1, Name: "旧默认30", Kind: "url-test", Members: []string{"node:" + itoa(nid)}, IntervalSeconds: 30, ToleranceMS: 50},
			{ID: 2, Name: "自定义60", Kind: "fallback", Members: []string{"node:" + itoa(nid)}, IntervalSeconds: 60, ToleranceMS: 50},
		},
	}
	userRow.Update().SetProxyPolicy(mustPolicyMap(t, pol)).ExecX(ctx)
	if err := s.migrateGroupInterval300(ctx); err != nil {
		t.Fatal(err)
	}
	after := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	if after.Groups[0].IntervalSeconds != 300 || after.Groups[1].IntervalSeconds != 60 || after.Revision != 2 {
		t.Fatalf("unexpected migrated policy: %+v", after)
	}
	after.Groups[0].IntervalSeconds = 30
	s.Store.Ent.User.UpdateOneID(uid).SetProxyPolicy(mustPolicyMap(t, after)).ExecX(ctx)
	if err := s.migrateGroupInterval300(ctx); err != nil {
		t.Fatal(err)
	}
	reloaded := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	if reloaded.Groups[0].IntervalSeconds != 30 {
		t.Fatalf("migration was not idempotent: %+v", reloaded)
	}
}

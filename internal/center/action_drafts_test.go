package center

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func TestMultiStepDraftRefsEditsAndRollback(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)
	ctx := t.Context()
	latest := func() map[string]any {
		list := mustJSON(t, admin, "GET", "/api/v1/admin/ai/drafts", nil, 200)["drafts"].([]any)
		return list[len(list)-1].(map[string]any)
	}
	submit := func(steps []any) (string, bool) {
		return toolText(t, h, m.webToken, "submit_draft", map[string]any{"explain": "开用户并建两个链接", "steps": steps})
	}
	// 后面的步骤引用前面新建的对象；引用不存在的名字、类型不对时交回原因，不弹窗。
	if text, isErr := submit([]any{map[string]any{"action": "link.create", "args": map[string]any{"user_id": "$nobody"}}}); !isErr || !strings.Contains(text, "$nobody") {
		t.Fatalf("bad ref = %q", text)
	}
	if text, isErr := submit([]any{map[string]any{"action": "admin.role", "args": map[string]any{}}}); !isErr || !strings.Contains(text, "没有能力") {
		t.Fatalf("action outside the catalog = %q", text)
	}
	steps := []any{
		map[string]any{"action": "user.create", "as": "xm", "args": map[string]any{"email": "xm@example.test", "name": "小明", "quota_gb": 20, "expires_days": 30}},
		map[string]any{"action": "link.create", "args": map[string]any{"user_id": "$xm", "name": "手机"}},
		map[string]any{"action": "link.create", "args": map[string]any{"user_id": "$xm", "name": "电脑"}},
	}
	if text, isErr := submit(steps); isErr {
		t.Fatal(text)
	}
	d := latest()
	first := d["steps"].([]any)[0].(map[string]any)
	// 确认窗字段带中文名与单位。
	for _, f := range first["fields"].([]any) {
		if fm := f.(map[string]any); fm["key"] == "quota_gb" && (fm["label"] != "流量额度" || fm["display"] != "20 GB") {
			t.Fatalf("field = %v", fm)
		}
	}
	// 管理员在确认窗里把额度改成 5 GB：改过的字段做标记并重新试运行，整体生效。
	response := admin.do("POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", map[string]any{"edits": map[string]any{"0": map[string]any{"quota_gb": 5}}}, map[string]string{"traceparent": "00-12345678901234567890123456789012-1234567890123456-01"})
	if response.Code != 200 {
		t.Fatalf("apply = %d %s", response.Code, response.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	u, err := s.Store.Ent.User.Query().Where(user.EmailEQ("xm@example.test")).Only(ctx)
	if err != nil || u.Quota != 5<<30 {
		t.Fatalf("user = %+v %v", u, err)
	}
	// 新用户默认一条链接 + 草稿建的两条；初始密码只交给确认者。
	if n, _ := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Count(ctx); n != 3 {
		t.Fatalf("links = %d", n)
	}
	if out := res["outputs"].([]any); len(out) != 1 || out[0].(map[string]any)["password"] == "" {
		t.Fatalf("outputs = %v", res["outputs"])
	}
	a, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).Only(ctx)
	if err != nil || !strings.Contains(a.Target, "dsh 草稿 · 管理员确认") || a.Detail["steps"] == nil || a.Detail["trace_id"] != "12345678901234567890123456789012" || a.Detail["request_id"] != response.Header().Get("X-Request-Id") {
		t.Fatalf("audit = %+v %v", a, err)
	}
	if edited := a.Detail["steps"].([]any)[0].(map[string]any)["edited"].([]any); len(edited) != 1 || edited[0] != "quota_gb" {
		t.Fatalf("audit edited = %v", a.Detail["steps"])
	}

	// 任一步失败全部不生效：第二步新建同一个邮箱会失败，第一步建的用户被撤回。
	dup := []any{
		map[string]any{"action": "user.create", "as": "a", "args": map[string]any{"email": "twin@example.test"}},
		map[string]any{"action": "user.create", "args": map[string]any{"email": "twin@example.test"}},
	}
	if text, isErr := submit(dup); isErr {
		t.Fatal(text)
	}
	d = latest()
	w := admin.do("POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", nil, nil)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "前面的步骤已撤回") {
		t.Fatalf("failing draft = %d %s", w.Code, w.Body.String())
	}
	if n, _ := s.Store.Ent.User.Query().Where(user.EmailEQ("twin@example.test")).Count(ctx); n != 0 {
		t.Fatal("the first step must be rolled back")
	}

	// 依据的数据已被改动：拒绝确认，让 dsh 重新生成。
	if text, isErr := submit([]any{map[string]any{"action": "user.update", "args": map[string]any{"user_id": u.ID, "quota_gb": 50}}}); isErr {
		t.Fatal(text)
	}
	d = latest()
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(u.ID), map[string]any{"quota": 7 << 30}, 200)
	if w := admin.do("POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", nil, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "draft_stale") {
		t.Fatalf("stale draft = %d %s", w.Code, w.Body.String())
	}
	// 危险操作（删除用户）要求当前密码。
	if text, isErr := submit([]any{map[string]any{"action": "user.delete", "args": map[string]any{"user_id": u.ID}}}); isErr {
		t.Fatal(text)
	}
	var del map[string]any
	for _, x := range mustJSON(t, admin, "GET", "/api/v1/admin/ai/drafts", nil, 200)["drafts"].([]any) {
		if x.(map[string]any)["danger"] == true {
			del = x.(map[string]any)
		}
	}
	// 危险步骤只在确认窗里标出，确认时不再要求密码。
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+del["id"].(string)+"/apply", map[string]any{}, 200)
	if n, _ := s.Store.Ent.User.Query().Where(user.EmailEQ("xm@example.test")).Count(ctx); n != 0 {
		t.Fatal("user must be deleted")
	}
}

func TestDraftOriginFiveStatesDirtyValuesAndPolicyEquivalence(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	validCases := []struct {
		origin    DraftOrigin
		wantScope string
		wantJudge bool
		wantAuto  bool
	}{
		{DraftOriginAdminChat, "dsh", false, false},
		{DraftOriginConsole, "dsh", false, false},
		{DraftOriginSecurityEvent, "analysis", true, true},
		{DraftOriginOpsAnalysis, "observation", true, false},
		{DraftOriginLayaRemediation, "laya_remediation", true, false},
	}

	ev := &SecurityEvent{ID: 301, SourceIP: "198.51.100.31", Status: "analyzing", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	grant := securityRunGrant{RunID: randomHex(16), EventID: ev.ID, TraceID: ev.TraceID, Until: time.Now().Add(time.Minute)}
	boundCtx := context.WithValue(withTrace(ctx, ev.TraceID), securityRunKey{}, grant)

	for _, tc := range validCases {
		pol, err := draftPolicy(tc.origin)
		if err != nil {
			t.Fatalf("draftPolicy(%q) err: %v", tc.origin, err)
		}
		if pol.CapScope != tc.wantScope || pol.NeedsLayaRejudge != tc.wantJudge || pol.AllowAutoApply != tc.wantAuto {
			t.Fatalf("draftPolicy(%q) = %+v, want scope=%s judge=%v auto=%v", tc.origin, pol, tc.wantScope, tc.wantJudge, tc.wantAuto)
		}
		blockDraft := &Draft{
			ID:     randomToken(12),
			Kind:   "actions",
			Origin: tc.origin,
			Status: "passed",
			Steps:  []DraftStep{{Action: "defense.block", Args: map[string]any{"event_id": float64(ev.ID), "minutes": float64(60)}}},
		}
		if err := canApplyDraft(blockDraft); err != nil {
			t.Fatalf("canApplyDraft(%q, passed) err: %v", tc.origin, err)
		}
		pendingDraft := *blockDraft
		pendingDraft.Status = ""
		if err := canApplyDraft(&pendingDraft); err == nil {
			t.Fatalf("canApplyDraft(%q, empty status) expected error", tc.origin)
		}
		_, gotAuto := automaticRequestGrant(boundCtx, blockDraft)
		if gotAuto != tc.wantAuto {
			t.Fatalf("origin %q: AllowAutoApply=%v != automaticRequestGrant=%v", tc.origin, tc.wantAuto, gotAuto)
		}
	}

	dirtyOrigins := []DraftOrigin{"", "dsh", "analysis", "observation", "unknown", "ADMIN_CHAT"}
	for idx, dirty := range dirtyOrigins {
		if _, err := draftPolicy(dirty); !errors.Is(err, errInvalidDraftOrigin) {
			t.Fatalf("draftPolicy(%q) expected errInvalidDraftOrigin, got %v", dirty, err)
		}
		if _, err := s.submitActionDraft(ctx, dirty, "dirty origin", []DraftStep{{Action: "source.create", Args: map[string]any{"name": "X"}}}); !errors.Is(err, errInvalidDraftOrigin) {
			t.Fatalf("submitActionDraft(%q) expected errInvalidDraftOrigin, got %v", dirty, err)
		}
		if err := s.saveDraft(ctx, &Draft{ID: "save-dirty", Kind: "actions", Origin: dirty, Status: "passed"}); !errors.Is(err, errInvalidDraftOrigin) {
			t.Fatalf("saveDraft(%q) expected errInvalidDraftOrigin, got %v", dirty, err)
		}
		if err := canApplyDraft(&Draft{Origin: dirty, Status: "passed"}); !errors.Is(err, errInvalidDraftOrigin) {
			t.Fatalf("canApplyDraft(%q) expected errInvalidDraftOrigin, got %v", dirty, err)
		}

		// 验证持久化层旧草稿（无 origin 或仅含旧 source 字段）被 loadDraft / HTTP 接口硬拒绝 invalid_draft_origin，绝不回落。
		legacyID := "legacy-" + itoa(idx)
		legacyJSON := `{"id":"` + legacyID + `","kind":"actions","origin":"` + string(dirty) + `","status":"passed","explain":"legacy","steps":[]}`
		if dirty == "" {
			legacyJSON = `{"id":"` + legacyID + `","kind":"actions","source":"dsh","status":"passed","explain":"legacy","steps":[]}`
		}
		if err := s.Store.KV.Set(ctx, draftPrefix+legacyID, legacyJSON, time.Hour); err != nil {
			t.Fatal(err)
		}
		if _, err := s.loadDraft(ctx, legacyID); !errors.Is(err, errInvalidDraftOrigin) {
			t.Fatalf("loadDraft(%q) expected errInvalidDraftOrigin, got %v", dirty, err)
		}
		for _, method := range []string{"GET", "POST", "DELETE"} {
			path := "/api/v1/admin/ai/drafts/" + legacyID
			if method == "POST" {
				path += "/apply"
			}
			res := mustJSON(t, admin, method, path, nil, 422)
			if errObj, ok := res["error"].(map[string]any); !ok || errObj["code"] != "invalid_draft_origin" {
				t.Fatalf("%s %s (%q) expected 422 invalid_draft_origin, got %v", method, path, dirty, res)
			}
		}
	}
	// 确认脏草稿不会混入待确认清单
	if list := mustJSON(t, admin, "GET", "/api/v1/admin/ai/drafts", nil, 200)["drafts"].([]any); len(list) != 0 {
		t.Fatalf("pendingDrafts leaked legacy/invalid drafts: %v", list)
	}
}

func TestMCPOriginResolutionAndScopeEnforcement(t *testing.T) {
	parallelTest(t)
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands) == 0 {
		t.Fatal(cands, err)
	}
	model := opsLaya(t, "suspicious")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	m := &mcpServer{
		webToken:         randomToken(32),
		analystToken:     randomToken(32),
		observationToken: randomToken(32),
	}
	h := s.mcpHandler(m)

	// 插入两条不同观察点的真实观察记录，供 observationToken/securityRunGrant 按 trace 查询判定。
	bucketTrace := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	kernelTrace := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := s.Store.Ent.Resource.Create().SetKind(observationKind).SetKey("obs-bucket").
		SetData(map[string]any{"point": "edge.bucket", "trace_id": bucketTrace}).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Ent.Resource.Create().SetKind(observationKind).SetKey("obs-kernel").
		SetData(map[string]any{"point": "gate.kernel", "trace_id": kernelTrace}).Save(ctx); err != nil {
		t.Fatal(err)
	}

	reqWith := func(token, trace string) *http.Request {
		r := httptest.NewRequest("POST", "http://127.0.0.1/mcp", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		if trace != "" {
			r.Header.Set("traceparent", "00-"+trace+"-0123456789abcdef-01")
			r = r.WithContext(withTrace(r.Context(), trace))
		}
		return r
	}

	if got, ok := s.resolveMCPOrigin(reqWith(m.webToken, ""), m); !ok || got != DraftOriginAdminChat {
		t.Fatalf("webToken -> (%q, %v), want %q", got, ok, DraftOriginAdminChat)
	}
	if got, ok := s.resolveMCPOrigin(reqWith(m.analystToken, ""), m); !ok || got != DraftOriginSecurityEvent {
		t.Fatalf("analystToken -> (%q, %v), want %q", got, ok, DraftOriginSecurityEvent)
	}
	obsKernelReq := reqWith(m.observationToken, kernelTrace)
	if got, ok := s.resolveMCPOrigin(obsKernelReq, m); !ok || got != DraftOriginOpsAnalysis {
		t.Fatalf("observationToken(gate.kernel) -> (%q, %v), want %q", got, ok, DraftOriginOpsAnalysis)
	}
	obsBucketReq := reqWith(m.observationToken, bucketTrace)
	if got, ok := s.resolveMCPOrigin(obsBucketReq, m); !ok || got != DraftOriginLayaRemediation {
		t.Fatalf("observationToken(edge.bucket) -> (%q, %v), want %q", got, ok, DraftOriginLayaRemediation)
	}
	// 验证 securityRunGrant(Observation=true, Point="" 但 trace 指向 edge.bucket) 同样准确解析为 laya_remediation
	grantReq := httptest.NewRequest("POST", "http://127.0.0.1/mcp", nil)
	grantReq = grantReq.WithContext(context.WithValue(grantReq.Context(), securityRunKey{}, securityRunGrant{
		RunID: "r1", TraceID: bucketTrace, Until: time.Now().Add(time.Minute), Observation: true,
	}))
	if got, ok := s.resolveMCPOrigin(grantReq, m); !ok || got != DraftOriginLayaRemediation {
		t.Fatalf("grant(Observation=true, trace=bucket) -> (%q, %v), want %q", got, ok, DraftOriginLayaRemediation)
	}

	// 验证 ops_analysis 排除 ai.profile.update 但允许 edge.enable
	if _, failed := toolText(t, h, m.observationToken, "submit_draft", map[string]any{
		"explain": "尝试自改 AI 配置", "steps": []any{map[string]any{"action": "ai.profile.update", "args": map[string]any{"text": "{}"}}},
	}); !failed {
		t.Fatal("ops_analysis must exclude ai.profile.update")
	}

	// 验证 laya_remediation（带 bucketTrace）：仅放行 edge.pool.*，严禁 edge.enable / ai.profile.update / node.update / defense.block
	callBucket := func(name string, args any) (string, bool) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		r := httptest.NewRequest("POST", "http://127.0.0.1/mcp", strings.NewReader(string(b)))
		r.Header.Set("Authorization", "Bearer "+m.observationToken)
		r.Header.Set("traceparent", "00-"+bucketTrace+"-0123456789abcdef-01")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Result map[string]any `json:"result"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		content := out.Result["content"].([]any)[0].(map[string]any)
		return content["text"].(string), out.Result["isError"] == true
	}
	for _, denied := range []map[string]any{
		{"action": "edge.enable", "args": map[string]any{"node_id": n.ID, "edge_pool_id": pool.ID, "cdn_host": "cdn.example.test"}},
		{"action": "node.update", "args": map[string]any{"node_id": n.ID, "name": "hack"}},
		{"action": "ai.profile.update", "args": map[string]any{"text": "{}"}},
		{"action": "defense.block", "args": map[string]any{"event_id": 1, "minutes": 10}},
	} {
		if text, failed := callBucket("submit_draft", map[string]any{"explain": "越权动作", "steps": []any{denied}}); !failed {
			t.Fatalf("laya_remediation unexpectedly allowed %v: %s", denied["action"], text)
		}
	}
	revBefore := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision
	text, failed := callBucket("draft_edge_change", map[string]any{
		"action": "edge.pool.adopt_candidate", "explain": "采纳优质公网候选进入 shadow",
		"edge_pool_id": pool.ID, "addr": "104.16.9.9", "dry_run": false,
	})
	if failed || !strings.Contains(text, `"pending_confirmation"`) {
		t.Fatalf("laya_remediation adopt_candidate draft failed: failed=%v text=%s", failed, text)
	}
	// 草稿未确认前候选与池版本零变动，草稿 origin 为 laya_remediation
	if s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision != revBefore {
		t.Fatal("laya_remediation mutated pool without admin confirmation")
	}
	d := latestDraft(t, admin)
	if d["origin"] != string(DraftOriginLayaRemediation) || d["status"] != "passed" {
		t.Fatalf("unexpected draft metadata: %v", d)
	}
}

func TestDraftTopoExecutionCycleAndUndefinedAliasRejection(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)

	// 1. 逆序输入：[link.create($u), user.create(as: "u")] 按拓扑序创建用户后再建链接
	text, isErr := toolText(t, h, m.webToken, "submit_draft", map[string]any{
		"explain": "拓扑排序执行：先建用户后建链接",
		"steps": []any{
			map[string]any{"action": "link.create", "args": map[string]any{"user_id": "$u", "name": "拓扑链接"}},
			map[string]any{"action": "user.create", "as": "u", "args": map[string]any{"email": "topo@example.test", "name": "拓扑用户"}},
		},
	})
	if isErr {
		t.Fatalf("reverse-order topo draft failed: %s", text)
	}
	d := latestDraft(t, admin)
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", nil, 200)
	u, err := s.Store.Ent.User.Query().Where(user.EmailEQ("topo@example.test")).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	links, err := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).All(ctx)
	if err != nil || len(links) != 2 {
		t.Fatalf("expected 2 links (default + topo link), got %+v (%v)", links, err)
	}

	// 2. 显式拒绝自环（$n -> $n）与两步双向循环依赖（$n1 <-> $n2）
	if errText, bad := toolText(t, h, m.webToken, "submit_draft", map[string]any{
		"explain": "自环依赖测试",
		"steps": []any{
			map[string]any{"action": "node.create", "as": "selfn", "args": map[string]any{"gate_id": g.id, "preset": "ss2022", "chain_kind": "node", "chain_node_id": "$selfn"}},
		},
	}); !bad || !strings.Contains(errText, "循环依赖") {
		t.Fatalf("expected self-loop rejection, got bad=%v text=%s", bad, errText)
	}
	if errText, bad := toolText(t, h, m.webToken, "submit_draft", map[string]any{
		"explain": "双向环依赖测试",
		"steps": []any{
			map[string]any{"action": "node.create", "as": "na", "args": map[string]any{"gate_id": g.id, "preset": "ss2022", "chain_kind": "node", "chain_node_id": "$nb"}},
			map[string]any{"action": "node.create", "as": "nb", "args": map[string]any{"gate_id": g.id, "preset": "ss2022", "chain_kind": "node", "chain_node_id": "$na"}},
		},
	}); !bad || !strings.Contains(errText, "循环依赖") {
		t.Fatalf("expected 2-node cycle rejection, got bad=%v text=%s", bad, errText)
	}

	// 3. 未定义别名在 submit_draft 与直接调用 resolveStepArgs 均明确报错
	if errText, bad := toolText(t, h, m.webToken, "submit_draft", map[string]any{
		"explain": "未定义成员别名",
		"steps": []any{
			map[string]any{"action": "proxy.group_create", "args": map[string]any{"user_id": u.ID, "revision": 0, "name": "g", "kind": "urltest", "members": "node:$ghost"}},
		},
	}); !bad || !strings.Contains(errText, "未定义别名") {
		t.Fatalf("expected undefined member alias rejection, got bad=%v text=%s", bad, errText)
	}
	if _, err := resolveStepArgs(&execCtx{created: map[string]int{}, tags: map[string]string{}},
		[]Param{{Key: "user_id", Kind: "ref", Ref: "user"}}, map[string]any{"user_id": "$missing"}); err == nil {
		t.Fatal("resolveStepArgs must reject unresolved $missing")
	}
}

func TestNodeUpdateDraftEdgeModeAndPoolWithRollback(t *testing.T) {
	parallelTest(t)
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	// 从 off 状态开始，改设 edge+direct 与 edge_pool_id
	n = n.Update().SetEdgeMode("off").ClearEdgePoolID().SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir"}).SaveX(ctx)
	cands, _ := s.nodeEdgeCandidates(ctx, pool.ID)
	cands[1] = cands[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx)
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)

	text, isErr := toolText(t, h, m.webToken, "submit_draft", map[string]any{
		"explain": "经 node.update 绑定优选模式与入口池",
		"steps": []any{
			map[string]any{"action": "node.update", "args": map[string]any{"node_id": n.ID, "edge_mode": "edge+direct", "edge_pool_id": pool.ID}},
		},
	})
	if isErr {
		t.Fatalf("node.update edge draft failed: %s", text)
	}
	d := latestDraft(t, admin)
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d["id"].(string)+"/apply", nil, 200)
	updated := s.Store.Ent.Node.GetX(ctx, n.ID)
	if updated.EdgeMode != "edge+direct" || updated.EdgePoolID == nil || *updated.EdgePoolID != pool.ID {
		t.Fatalf("node.update did not apply edge fields: mode=%s pool=%v", updated.EdgeMode, updated.EdgePoolID)
	}

	// 执行失败时撤回必须恢复 edge_mode 与 edge_pool_id 到改前值
	text, isErr = toolText(t, h, m.webToken, "submit_draft", map[string]any{
		"explain": "测试 node.update 失败回滚优选配置",
		"steps": []any{
			map[string]any{"action": "node.update", "args": map[string]any{"node_id": n.ID, "edge_mode": "off"}},
			map[string]any{"action": "user.create", "args": map[string]any{"email": "dup-node-undo@example.test"}},
			map[string]any{"action": "user.create", "args": map[string]any{"email": "dup-node-undo@example.test"}},
		},
	})
	if isErr {
		t.Fatalf("submit rollback draft failed: %s", text)
	}
	d2 := latestDraft(t, admin)
	if w := admin.do("POST", "/api/v1/admin/ai/drafts/"+d2["id"].(string)+"/apply", nil, nil); w.Code != 422 {
		t.Fatalf("expected rollback failure status 422, got %d (%s)", w.Code, w.Body.String())
	}
	reverted := s.Store.Ent.Node.GetX(ctx, n.ID)
	if reverted.EdgeMode != "edge+direct" || reverted.EdgePoolID == nil || *reverted.EdgePoolID != pool.ID {
		t.Fatalf("node.update undo did not restore edge fields: mode=%s pool=%v", reverted.EdgeMode, reverted.EdgePoolID)
	}
}

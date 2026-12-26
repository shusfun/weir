package center

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgefeed"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func TestEdgeFeedLifecycleSSRFADR0008AndImport(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	poolRes := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":      "自动优选源池",
		"min_users": 1,
	}, 200)
	pid := int(poolRes["id"].(float64))
	feedsPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/feeds"
	importPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/candidates/import"

	// 1. 普通用户禁止访问 feeds 与 import 接口（403）
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "feednorm@test.example", "password": "Passw0rd"}, 200)
	ordinary := login(t, s, "feednorm@test.example", "Passw0rd")
	ordinary.router = admin.router
	mustJSON(t, ordinary, "GET", feedsPath, nil, 403)
	mustJSON(t, ordinary, "POST", feedsPath, map[string]any{"name": "x", "url": "https://example.com/ips.txt"}, 403)
	mustJSON(t, ordinary, "POST", importPath, map[string]any{"text": "198.51.100.10"}, 403)

	// 2. AllowPrivateSources=false 时严格拦截内网/环回/metadata/file URL（SSRF 防护）
	for _, badURL := range []string{
		"http://127.0.0.1:8080/ips.txt",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5/cf.csv",
		"file:///etc/passwd",
		"https://user:secret@example.com/ips.txt",
	} {
		mustJSON(t, admin, "POST", feedsPath, map[string]any{
			"name": "bad-" + randomHex(4),
			"url":  badURL,
		}, 400)
	}
	// 无效参数拦截
	mustJSON(t, admin, "POST", feedsPath, map[string]any{"name": "bad-interval", "url": "https://example.com/ips.txt", "interval_minutes": 1}, 400)
	mustJSON(t, admin, "POST", feedsPath, map[string]any{"name": "bad-state", "url": "https://example.com/ips.txt", "target_state": "active"}, 400)
	mustJSON(t, admin, "POST", feedsPath, map[string]any{"name": "bad-gate", "url": "https://example.com/ips.txt", "fetch_gate_id": 99999}, 400)

	// 3. 启动可控外部优选源服务
	var mode atomic.Int32 // 0=ok list A, 1=500 fail, 2=empty/private-only invalid, 3=ok list B
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream down"))
		case 2:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("127.0.0.1\n10.0.0.2\n"))
		case 3:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("198.51.100.30#SJC\n"))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("198.51.100.10#HKG\n198.51.100.11:8443#LAX\n192.168.1.1\n"))
		}
	}))
	defer srv.Close()
	s.AllowPrivateSources = true

	// 未同步初始状态必须为 unknown / nil last_count
	created := mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":              "开源优选源",
		"url":               srv.URL + "/feed.txt?token=secret123",
		"format":            "auto",
		"interval_minutes":  30,
		"max_candidates":    10,
		"default_port":      2053,
		"target_state":      "shadow",
		"auto_retire_stale": true,
		"prune_after_hours": 1,
	}, 201)
	feedObj := created["feed"].(map[string]any)
	fid := int(feedObj["id"].(float64))
	if feedObj["last_status"] != "unknown" || feedObj["last_count"] != nil {
		t.Fatalf("expected unknown/nil before first sync, got %v", feedObj)
	}
	// 同名校验 409
	mustJSON(t, admin, "POST", feedsPath, map[string]any{"name": "开源优选源", "url": srv.URL + "/dup.txt"}, 409)

	// 4. 首次同步写入 2 条有效候选并拒绝 192.168.1.1
	syncRes := mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 200)
	summary := syncRes["summary"].(map[string]any)
	if summary["added"] != float64(2) || summary["invalid_count"] != float64(1) {
		t.Fatalf("unexpected first sync summary: %v", summary)
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid)).Order(edgecandidate.ByID()).All(ctx)
	if err != nil || len(cands) != 2 {
		t.Fatalf("expected 2 candidates after first sync, got %d (%v)", len(cands), err)
	}
	if cands[0].Port != 2053 || cands[0].ColoHint != "HKG" || cands[0].FeedID == nil || *cands[0].FeedID != fid || cands[0].LastSeenAt == nil {
		t.Fatalf("unexpected candidate metadata: %+v", cands[0])
	}

	// 将第一条升为 active 并挂载仅 edge 模式节点，验证最后一条 active 保护
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates/"+cands[0].Code+"/transition", map[string]any{
		"to_state": "active",
		"reason":   "test_active",
	}, 200)
	cert := s.Store.Ent.Certificate.Create().SetName("feed cert").SetDomain("feed.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(g.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2053,
		"name":         "FeedEdgeOnly",
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": pid,
		"settings":     map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/feedws"},
	}, 200)

	// 5. ADR 0008：上游 500 或解析出 0 条有效条目时不覆盖/不退役现有候选，且报错信息脱敏 query
	mode.Store(1)
	fail500 := mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 502)
	errBody := fail500["error"].(map[string]any)
	if errBody["detail"] == "" {
		t.Fatalf("expected non-empty error detail on 502: %v", fail500)
	}
	mode.Store(2)
	mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 502)
	// 查询 feed 状态：last_status="error" 且既有 2 条候选丝毫未损
	listAfterFail := mustJSON(t, admin, "GET", feedsPath, nil, 200)["feeds"].([]any)
	fAfterFail := listAfterFail[0].(map[string]any)
	if fAfterFail["last_status"] != "error" {
		t.Fatalf("expected last_status=error after empty result, got %v", fAfterFail)
	}
	if cnt := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.StateNEQ(edgecandidate.StateRetired)).CountX(ctx); cnt != 2 {
		t.Fatalf("ADR 0008 violated: existing candidates modified on failure, active/shadow count=%d", cnt)
	}

	// 验证 last_error 脱敏不会原样回显 token=secret123
	sanitized := sanitizeEdgeFeedErr(errNetWrapTest{url: srv.URL + "/feed.txt?token=secret123"})
	if sanitized == "" || sanitized == srv.URL+"/feed.txt?token=secret123" || (len(sanitized) > 0 && containsToken(sanitized, "secret123")) {
		t.Fatalf("expected query token redacted in sanitized error, got %q", sanitized)
	}

	// 6. auto_retire_stale：把旧两条候选的 last_seen_at 回拨 3 小时后同步新名单
	staleAt := time.Now().UTC().Add(-3 * time.Hour)
	s.Store.Ent.EdgeCandidate.Update().Where(edgecandidate.PoolIDEQ(pid)).SetLastSeenAt(staleAt).ExecX(ctx)
	mode.Store(3)
	staleSync := mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 200)
	staleSummary := staleSync["summary"].(map[string]any)
	if staleSummary["added"] != float64(1) || staleSummary["retired"] != float64(1) || staleSummary["skipped_last_active"] != float64(1) {
		t.Fatalf("expected added=1 retired=1 skipped_last_active=1, got %v", staleSummary)
	}
	activeRow := s.Store.Ent.EdgeCandidate.GetX(ctx, cands[0].ID)
	retiredRow := s.Store.Ent.EdgeCandidate.GetX(ctx, cands[1].ID)
	if activeRow.State != edgecandidate.StateActive {
		t.Fatalf("last active candidate should be preserved for edge-only node, got %s", activeRow.State)
	}
	if retiredRow.State != edgecandidate.StateRetired || retiredRow.StateReason != "feed_stale_retired" {
		t.Fatalf("stale shadow candidate should be retired cleanly, got state=%s reason=%s", retiredRow.State, retiredRow.StateReason)
	}

	// 7. SyncDueEdgeFeeds 跳过未到期源，仅刷新到期启用源
	notDueFeed := mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":             "未到期源",
		"url":              srv.URL + "/due.txt",
		"interval_minutes": 120,
		"enabled":          false,
	}, 201)["feed"].(map[string]any)
	notDueID := int(notDueFeed["id"].(float64))
	// 启用但最近 10 分钟刚同步过：不该再触发
	s.Store.Ent.EdgeFeed.UpdateOneID(fid).SetLastSyncAt(time.Now().UTC().Add(-10 * time.Minute)).ExecX(ctx)
	prevSyncAt := s.Store.Ent.EdgeFeed.GetX(ctx, fid).LastSyncAt
	if err := s.SyncDueEdgeFeeds(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("SyncDueEdgeFeeds(not due) unexpected err: %v", err)
	}
	afterSkipAt := s.Store.Ent.EdgeFeed.GetX(ctx, fid).LastSyncAt
	if !afterSkipAt.Equal(*prevSyncAt) {
		t.Fatalf("expected non-due feed skipped, sync time changed from %v to %v", prevSyncAt, afterSkipAt)
	}
	// 回调 last_sync_at 为 2 小时前，使其到期并执行
	s.Store.Ent.EdgeFeed.UpdateOneID(fid).SetLastSyncAt(time.Now().UTC().Add(-2 * time.Hour)).ExecX(ctx)
	if err := s.SyncDueEdgeFeeds(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("SyncDueEdgeFeeds(due) unexpected err: %v", err)
	}
	if !s.Store.Ent.EdgeFeed.GetX(ctx, fid).LastSyncAt.After(*prevSyncAt) {
		t.Fatalf("expected due feed synced")
	}
	if s.Store.Ent.EdgeFeed.GetX(ctx, notDueID).LastStatus != "unknown" {
		t.Fatalf("disabled feed should remain untouched (unknown)")
	}

	// 8. DELETE feed 清理候选上的 feed_id，但不删除候选本身
	mustJSON(t, admin, "DELETE", feedsPath+"/"+itoa(fid), nil, 200)
	if exists := s.Store.Ent.EdgeFeed.Query().Where(edgefeed.IDEQ(fid)).ExistX(ctx); exists {
		t.Fatalf("expected feed %d deleted", fid)
	}
	kept := s.Store.Ent.EdgeCandidate.GetX(ctx, cands[0].ID)
	if kept.FeedID != nil {
		t.Fatalf("expected candidate feed_id cleared after feed delete, got %v", *kept.FeedID)
	}

	// 9. 手动批量导入 dry_run 预览与确认落库（含多端口与已存在去重）
	importPayload := map[string]any{
		"text":         "198.51.100.30:2053#已存在\n198.51.100.30:8443#新端口\n203.0.113.50#新候选\n10.0.0.1\n",
		"default_port": 2053,
		"target_state": "proposed",
		"dry_run":      true,
	}
	preview := mustJSON(t, admin, "POST", importPath, importPayload, 200)
	if preview["new_count"] != float64(2) || preview["existing_count"] != float64(1) || preview["invalid_count"] != float64(1) {
		t.Fatalf("unexpected dry_run preview: %v", preview)
	}
	importPayload["dry_run"] = false
	committed := mustJSON(t, admin, "POST", importPath, importPayload, 200)
	if committed["added"] != float64(2) || committed["updated"] != float64(1) {
		t.Fatalf("unexpected committed import: %v", committed)
	}
}

type errNetWrapTest struct{ url string }

func (e errNetWrapTest) Error() string { return `Get "` + e.url + `": dial tcp: i/o timeout` }

func containsToken(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}

func TestEdgeFeedAuditCascadeRootGuardManualClaimAndSyncFailure(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	poolRes := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":      "边界回归测试池",
		"min_users": 1,
	}, 200)
	pid := int(poolRes["id"].(float64))
	feedsPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/feeds"
	importPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/candidates/import"

	var listVer atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch listVer.Load() {
		case 1:
			// 包含 198.51.100.10（覆盖手动候选）与 198.51.100.20（源候选）
			_, _ = w.Write([]byte("198.51.100.10\n198.51.100.20\n"))
		case 2:
			// 第二轮移除 .10 与 .20，仅留 .30：手动 .10 绝不接管归属/淘汰；存量根路径最后 active 也受保护
			_, _ = w.Write([]byte("198.51.100.30\n"))
		case 3:
			// 第三轮引入全新候选 .77，保证 Changed=true 从而触发 afterEdgePoolMutation
			_, _ = w.Write([]byte("198.51.100.77\n"))
		default:
			_, _ = w.Write([]byte("198.51.100.10\n"))
		}
	}))
	defer srv.Close()
	s.AllowPrivateSources = true

	// 1. 导入超大体 (>2 MiB) 必须返回 400 edge_feed_too_large，且修订冲突返回 409 edge_pool_conflict
	oversized := strings.Repeat("a", (2<<20)+100*1024)
	tooLargeRes := mustJSON(t, admin, "POST", importPath, map[string]any{"text": oversized}, 400)
	if errMap(tooLargeRes)["code"] != "edge_feed_too_large" {
		t.Fatalf("expected 400 edge_feed_too_large, got %v", tooLargeRes)
	}

	// 2. 创建手工候选（source=manual, feed_id=nil）且作为唯一 active，挂存量根路径 "/" 的 edge+direct 节点
	manRes := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates", map[string]any{
		"addr":   "198.51.100.10",
		"port":   2053,
		"source": "manual",
		"state":  "active",
	}, 200)
	manCode := manRes["code"].(string)
	cert := s.Store.Ent.Certificate.Create().SetName("feed root cert").SetDomain("root.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	rootNode := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "vless-ws-tls", "cert_id": cert.ID, "port": 2053, "name": "RootPathEdge", "skip_probe": true,
		"edge_mode": "edge", "edge_pool_id": pid, "settings": map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/r"},
	}, 200)
	// 将存量节点强行改为根路径 edge+direct，模拟升级前存量根路径场景（edge_score 同样按 edge 保护最后 active）
	s.Store.Ent.Node.UpdateOneID(int(rootNode["id"].(float64))).SetEdgeMode("edge+direct").SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/"}).ExecX(ctx)

	// 3. 创建优选源，验证同步、手工候选防接管、存量根路径防全灭、无备注默认带端口标签及审计日志
	feedCreated := mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":              "归属保护源",
		"url":               srv.URL + "/ips.txt",
		"default_port":      2053,
		"target_state":      "shadow",
		"auto_retire_stale": true,
		"prune_after_hours": 1,
	}, 201)["feed"].(map[string]any)
	fid := int(feedCreated["id"].(float64))

	listVer.Store(1)
	mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 200)

	// 手工候选不得被接管 feed_id，且新源候选 198.51.100.20:2053 默认标签含端口
	manAfterSync := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.CodeEQ(manCode)).OnlyX(ctx)
	if manAfterSync.FeedID != nil {
		t.Fatalf("manual candidate must not be claimed by feed, got feed_id=%d", *manAfterSync.FeedID)
	}
	feedCand := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.AddrEQ("198.51.100.20"), edgecandidate.PortEQ(2053)).OnlyX(ctx)
	if feedCand.Label != "198.51.100.20:2053" {
		t.Fatalf("expected default port label 198.51.100.20:2053, got %q", feedCand.Label)
	}

	// 验证订阅名称兜底包含端口（即使候选 label 清空）：短暂转为 active 校验订阅名称再退回 shadow
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates/"+feedCand.Code+"/transition", map[string]any{"to_state": "active"}, 200)
	s.Store.Ent.EdgeCandidate.UpdateOneID(feedCand.ID).SetLabel("").ExecX(ctx)
	u := s.Store.Ent.User.Create().SetEmail("subname@test.example").SetPasswordHash("x").SetRole(user.RoleUser).SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("默认").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	_ = s.SyncUser(ctx, u.ID)
	entries, err := s.linkEntries(ctx, u, l)
	if err != nil {
		t.Fatal(err)
	}
	foundPortLabel := false
	for _, e := range entries {
		if e.EdgeCandidateCode == feedCand.Code && strings.Contains(e.Name, "198.51.100.20:2053") {
			foundPortLabel = true
		}
	}
	if !foundPortLabel {
		t.Fatalf("expected subscription name fallback to include addr:port, got %+v", entries)
	}

	// 退回 shadow 并使全部 last_seen_at 过期，切 listVer=2 验证：手工候选不被接管也不被淘汰，feed 候选 .20 被正常淘汰
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates/"+feedCand.Code+"/transition", map[string]any{"to_state": "shadow"}, 200)
	s.Store.Ent.EdgeCandidate.Update().Where(edgecandidate.PoolIDEQ(pid)).SetLastSeenAt(time.Now().UTC().Add(-3 * time.Hour)).ExecX(ctx)
	listVer.Store(2)
	s2Res := mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 200)["summary"].(map[string]any)
	if s2Res["retired"] != float64(1) {
		t.Fatalf("expected only feed-owned .20 retired while manual .10 untouched, got %v", s2Res)
	}
	if s.Store.Ent.EdgeCandidate.GetX(ctx, manAfterSync.ID).State != edgecandidate.StateActive {
		t.Fatalf("manual candidate was unexpectedly retired")
	}

	// 另验证存量根路径 "/" edge+direct 唯一 active（由 feed 写入）受 HasSpareActiveForNodes 保护不被淘汰
	rootOnlyPoolID := int(mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{"name": "根路径防全灭池", "min_users": 1}, 200)["id"].(float64))
	s.Store.Ent.Node.UpdateOneID(int(rootNode["id"].(float64))).SetEdgePoolID(rootOnlyPoolID).ExecX(ctx)
	rfid := int(mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(rootOnlyPoolID)+"/feeds", map[string]any{
		"name": "根路径保护源", "url": srv.URL + "/root.txt", "target_state": "shadow", "auto_retire_stale": true, "prune_after_hours": 1,
	}, 201)["feed"].(map[string]any)["id"].(float64))
	listVer.Store(0) // returns 198.51.100.10
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(rootOnlyPoolID)+"/feeds/"+itoa(rfid)+"/sync", nil, 200)
	rfCand := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(rootOnlyPoolID)).OnlyX(ctx)
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(rootOnlyPoolID)+"/candidates/"+rfCand.Code+"/transition", map[string]any{"to_state": "active"}, 200)
	s.Store.Ent.EdgeCandidate.UpdateOneID(rfCand.ID).SetLastSeenAt(time.Now().UTC().Add(-3 * time.Hour)).ExecX(ctx)
	listVer.Store(2) // returns 198.51.100.30 (added as shadow, only 1 active left)
	rootSummary := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(rootOnlyPoolID)+"/feeds/"+itoa(rfid)+"/sync", nil, 200)["summary"].(map[string]any)
	if rootSummary["skipped_last_active"] != float64(1) || s.Store.Ent.EdgeCandidate.GetX(ctx, rfCand.ID).State != edgecandidate.StateActive {
		t.Fatalf("root-skipped edge+direct node failed to protect last active candidate: %v", rootSummary)
	}

	// 4. afterEdgePoolMutation 失败时：import 与 feed sync 均返回 500 edge_pool_sync_failed + committed:true，绝不伪报 200
	s.edgePoolAfterMutateHook = func(context.Context, int) error {
		return errors.New("injected_mutation_sync_failure")
	}
	impSyncFail := mustJSON(t, admin, "POST", importPath, map[string]any{"text": "198.51.100.88:443"}, 500)
	impErr := errMap(impSyncFail)
	if impErr["code"] != "edge_pool_sync_failed" || impErr["committed"] != true || impErr["added"] != float64(1) {
		t.Fatalf("expected 500 edge_pool_sync_failed + committed:true on import, got %v", impSyncFail)
	}
	// 虽然同步失败报错 500，但候选确实已写入数据库且审计记为 sync_failed
	if exists := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.AddrEQ("198.51.100.88")).ExistX(ctx); !exists {
		t.Fatalf("expected committed candidate 198.51.100.88 to exist despite sync failure")
	}

	listVer.Store(3)
	feedSyncFail := mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 500)
	feedErr := errMap(feedSyncFail)
	if feedErr["code"] != "edge_pool_sync_failed" || feedErr["committed"] != true {
		t.Fatalf("expected 500 edge_pool_sync_failed + committed:true on feed sync, got %v", feedSyncFail)
	}
	fErrRow := s.Store.Ent.EdgeFeed.GetX(ctx, fid)
	if fErrRow.LastStatus != "error" || !strings.Contains(fErrRow.LastError, "候选已写入") {
		t.Fatalf("expected EdgeFeed error noting committed data, got status=%s err=%q", fErrRow.LastStatus, fErrRow.LastError)
	}
	s.edgePoolAfterMutateHook = nil

	// 验证审计日志已覆盖 edge_feed.create / edge_feed.sync / edge_candidate.import
	if cnt := s.Store.Ent.Audit.Query().Where(audit.ActionIn("edge_feed.create", "edge_feed.sync", "edge_candidate.import")).CountX(ctx); cnt < 3 {
		t.Fatalf("expected edge feed/import audit rows, got %d", cnt)
	}

	// 5. 删 EdgePool 级联删除 EdgeFeed 且 delete-preview 返回 feed_count
	orphanPool := s.Store.Ent.EdgePool.Create().SetName("孤儿源待删池").SaveX(ctx)
	orphanFeed := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(orphanPool.ID)+"/feeds", map[string]any{
		"name": "随池级联删源", "url": srv.URL + "/orphan.txt",
	}, 201)["feed"].(map[string]any)
	delPrev := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(orphanPool.ID)+"/delete-preview", nil, 200)
	if delPrev["feed_count"] != float64(1) {
		t.Fatalf("expected feed_count=1 in delete-preview, got %v", delPrev)
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/edge-pools/"+itoa(orphanPool.ID), nil, 204)
	if exists := s.Store.Ent.EdgeFeed.Query().Where(edgefeed.IDEQ(int(orphanFeed["id"].(float64)))).ExistX(ctx); exists {
		t.Fatalf("expected EdgeFeed deleted with EdgePool cascade")
	}
	if err := s.SyncDueEdgeFeeds(ctx, time.Now().UTC().Add(2*time.Hour)); err != nil {
		t.Fatalf("SyncDueEdgeFeeds after pool delete should not fail on orphan feeds: %v", err)
	}

	// 6. 删 Gate 时，delete-preview 列出 edge_feeds，删除事务自动停用源并清空 fetch_gate_id（绝不静默切回直连）
	gate2 := pairFakeGate(t, admin)
	boundFeed := mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":          "绑定VPS抓取源",
		"url":           srv.URL + "/gate2.txt",
		"enabled":       true,
		"fetch_gate_id": gate2.id,
	}, 201)["feed"].(map[string]any)
	bfID := int(boundFeed["id"].(float64))
	gatePrev := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(gate2.id))+"/delete-preview", map[string]any{}, 200)
	impact := gatePrev["impact"].(map[string]any)
	if len(impact["edge_feeds"].([]any)) != 1 {
		t.Fatalf("expected bound edge_feed in gate delete-preview, got %v", impact)
	}
	delGateBody := map[string]any{"preview_token": gatePrev["preview_token"]}
	if impact["require_confirm_name"] == true {
		delGateBody["confirm_name"] = impact["gate"].(map[string]any)["name"]
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/gates/"+itoa(int(gate2.id)), delGateBody, 200)
	bfAfter := s.Store.Ent.EdgeFeed.GetX(ctx, bfID)
	if bfAfter.Enabled || bfAfter.FetchGateID != nil || bfAfter.LastStatus != "error" || !strings.Contains(bfAfter.LastError, "已删除") {
		t.Fatalf("expected EdgeFeed disabled with cleared fetch_gate_id on gate delete, got %+v", bfAfter)
	}

	// 收尾 verify edgepool exists check (prevents unused import edgepool)
	if cnt := s.Store.Ent.EdgePool.Query().Where(edgepool.IDEQ(pid)).CountX(ctx); cnt != 1 {
		t.Fatal("unexpected pool count")
	}
}

func TestEdgeFeedDeleteConcurrentWithSyncNoOrphanCandidates(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()
	s.AllowPrivateSources = true

	pid := int(mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":      "并发删源防孤儿池",
		"min_users": 1,
	}, 200)["id"].(float64))
	feedsPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/feeds"

	apiFetchStarted := make(chan struct{})
	var apiStartOnce sync.Once
	apiReleaseFetch := make(chan struct{})
	dueFetchStarted := make(chan struct{})
	var dueStartOnce sync.Once
	dueReleaseFetch := make(chan struct{})
	var apiCall atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api.txt":
			if apiCall.Add(1) == 1 {
				_, _ = w.Write([]byte("198.51.100.10:443\n"))
				return
			}
			apiStartOnce.Do(func() { close(apiFetchStarted) })
			select {
			case <-apiReleaseFetch:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte("198.51.100.99:443\n"))
		case "/due.txt":
			dueStartOnce.Do(func() { close(dueFetchStarted) })
			select {
			case <-dueReleaseFetch:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte("203.0.113.77:443\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. 先同步首轮候选，使池中存在属于 fid 的候选记录
	fid := int(mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":    "手触发并发删源",
		"url":     srv.URL + "/api.txt",
		"enabled": false,
	}, 201)["feed"].(map[string]any)["id"].(float64))
	mustJSON(t, admin, "POST", feedsPath+"/"+itoa(fid)+"/sync", nil, 200)
	if cnt := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.FeedIDEQ(fid)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 initial feed candidate, got %d", cnt)
	}

	// 2. 启动第二轮同步并阻塞在外部 HTTP 抓取阶段；此时删除同一优选源必须不被阻塞且返回 200
	syncRespCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		syncRespCh <- admin.do("POST", feedsPath+"/"+itoa(fid)+"/sync", nil, nil)
	}()

	select {
	case <-apiFetchStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for syncEdgeFeed to enter HTTP fetch")
	}

	delCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		delCh <- admin.do("DELETE", feedsPath+"/"+itoa(fid), nil, nil)
	}()
	select {
	case delW := <-delCh:
		if delW.Code != 200 {
			t.Fatalf("expected concurrent deleteEdgeFeed 200 while fetch blocked, got %d: %s", delW.Code, delW.Body.String())
		}
	case <-time.After(2 * time.Second):
		close(apiReleaseFetch)
		t.Fatal("deleteEdgeFeed blocked on external HTTP fetch; pool lock must not cover network I/O")
	}

	// 放行外部抓取后，syncEdgeFeedNow 应检测到源已被删并返回 404 edge_feed_not_found，且绝不写入新候选或留下悬挂 feed_id
	close(apiReleaseFetch)
	select {
	case syncW := <-syncRespCh:
		if syncW.Code != 404 {
			t.Fatalf("expected 404 after concurrent feed delete during fetch, got %d: %s", syncW.Code, syncW.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(syncW.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid json response: %v", err)
		}
		if errMap(body)["code"] != "edge_feed_not_found" {
			t.Fatalf("expected edge_feed_not_found, got %v", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for syncEdgeFeedNow to finish after delete")
	}

	if exists := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.AddrEQ("198.51.100.99")).ExistX(ctx); exists {
		t.Fatal("orphan candidate 198.51.100.99 written after feed deletion")
	}
	if orphanCnt := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.FeedIDNotNil()).CountX(ctx); orphanCnt != 0 {
		t.Fatalf("expected 0 candidates with non-nil feed_id after delete, got %d", orphanCnt)
	}

	// 3. SyncDueEdgeFeeds 抓取期间源被删除：删除不被阻塞，SyncDueEdgeFeeds 静默跳过已删源并返回 nil，0 条孤儿候选落库
	fid2 := int(mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":    "定时并发删源",
		"url":     srv.URL + "/due.txt",
		"enabled": true,
	}, 201)["feed"].(map[string]any)["id"].(float64))

	dueErrCh := make(chan error, 1)
	go func() {
		dueErrCh <- s.SyncDueEdgeFeeds(ctx, time.Now().UTC())
	}()
	select {
	case <-dueFetchStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SyncDueEdgeFeeds to enter HTTP fetch")
	}

	mustJSON(t, admin, "DELETE", feedsPath+"/"+itoa(fid2), nil, 200)
	close(dueReleaseFetch)

	select {
	case err := <-dueErrCh:
		if err != nil {
			t.Fatalf("SyncDueEdgeFeeds should ignore concurrently deleted feed, got err: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SyncDueEdgeFeeds to finish")
	}
	if exists := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.AddrEQ("203.0.113.77")).ExistX(ctx); exists {
		t.Fatal("orphan candidate 203.0.113.77 written by SyncDueEdgeFeeds after feed deletion")
	}
	if orphanCnt := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.FeedIDNotNil()).CountX(ctx); orphanCnt != 0 {
		t.Fatalf("expected 0 candidates with non-nil feed_id after scheduled sync + delete, got %d", orphanCnt)
	}
}

type edgeFeedPoolLockHook struct {
	inner     store.Locker
	target    string
	once      sync.Once
	entered   chan struct{}
	release   chan struct{}
	mu        sync.Mutex
	seenDoFor int
}

func (l *edgeFeedPoolLockHook) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	if name == l.target {
		l.mu.Lock()
		l.seenDoFor++
		l.mu.Unlock()
	}
	return l.inner.Do(ctx, name, func(lockCtx context.Context) error {
		if name == l.target {
			blockedHere := false
			l.once.Do(func() {
				blockedHere = true
				close(l.entered)
			})
			if blockedHere {
				select {
				case <-l.release:
				case <-lockCtx.Done():
					return lockCtx.Err()
				}
			}
		}
		return fn(lockCtx)
	})
}

func (l *edgeFeedPoolLockHook) TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error) {
	return l.inner.TryDo(ctx, name, wait, fn)
}

func (l *edgeFeedPoolLockHook) HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(ctx context.Context) error) error {
	return l.inner.HoldSession(ctx, name, probeInterval, fn)
}

func TestEdgeFeedConcurrentUpdateAndPoolDeleteSafety(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()
	s.AllowPrivateSources = true

	pid := int(mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":      "并发改配删池安全池",
		"min_users": 1,
	}, 200)["id"].(float64))
	feedsPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/feeds"

	type gateChan struct {
		started chan struct{}
		once    sync.Once
		release chan struct{}
	}
	newGate := func() *gateChan {
		return &gateChan{started: make(chan struct{}), release: make(chan struct{})}
	}
	okGate := newGate()
	dueGate := newGate()
	errGate := newGate()
	emptyGate := newGate()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var g *gateChan
		status := http.StatusOK
		body := ""
		switch r.URL.Path {
		case "/old.txt":
			g = okGate
			body = "198.51.100.11:443\n"
		case "/due-old.txt":
			g = dueGate
			body = "198.51.100.12:443\n"
		case "/err-old.txt":
			g = errGate
			status = http.StatusInternalServerError
			body = "upstream fail"
		case "/empty-old.txt":
			g = emptyGate
			body = "127.0.0.1\n"
		case "/new.txt":
			body = "198.51.100.88:443\n"
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if g != nil {
			g.once.Do(func() { close(g.started) })
			select {
			case <-g.release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	// 1. 抓取成功中途 PATCH 改 URL：PATCH 不阻塞且返回 200；抓取返回后丢弃旧响应，返回 409 edge_feed_changed 且不污染新配置
	f1 := int(mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":    "改配丢旧响应",
		"url":     srv.URL + "/old.txt",
		"enabled": false,
	}, 201)["feed"].(map[string]any)["id"].(float64))

	syncCh := make(chan *httptest.ResponseRecorder, 1)
	go func() { syncCh <- admin.do("POST", feedsPath+"/"+itoa(f1)+"/sync", nil, nil) }()
	select {
	case <-okGate.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for okGate start")
	}

	patchCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		patchCh <- admin.do("PATCH", feedsPath+"/"+itoa(f1), map[string]any{"url": srv.URL + "/new.txt"}, nil)
	}()
	select {
	case pw := <-patchCh:
		if pw.Code != 200 {
			close(okGate.release)
			t.Fatalf("expected non-blocking PATCH 200 during fetch, got %d: %s", pw.Code, pw.Body.String())
		}
	case <-time.After(2 * time.Second):
		close(okGate.release)
		t.Fatal("updateEdgeFeed blocked on in-flight HTTP fetch")
	}

	close(okGate.release)
	sw := <-syncCh
	if sw.Code != 409 {
		t.Fatalf("expected 409 edge_feed_changed on stale fetch, got %d: %s", sw.Code, sw.Body.String())
	}
	var swBody map[string]any
	if err := json.Unmarshal(sw.Body.Bytes(), &swBody); err != nil {
		t.Fatal(err)
	}
	if errMap(swBody)["code"] != "edge_feed_changed" {
		t.Fatalf("expected edge_feed_changed code, got %v", swBody)
	}
	if exists := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.AddrEQ("198.51.100.11")).ExistX(ctx); exists {
		t.Fatal("stale candidate 198.51.100.11 should be discarded when feed URL changed")
	}
	f1Row := s.Store.Ent.EdgeFeed.GetX(ctx, f1)
	if f1Row.LastStatus != "unknown" || f1Row.LastSyncAt != nil {
		t.Fatalf("new feed config status polluted by stale sync: status=%s syncAt=%v", f1Row.LastStatus, f1Row.LastSyncAt)
	}

	// 2. SyncDueEdgeFeeds 抓取途中改 URL：静默忽略并跳过，不写旧 IP
	fDue := int(mustJSON(t, admin, "POST", feedsPath, map[string]any{
		"name":    "定时改配跳过",
		"url":     srv.URL + "/due-old.txt",
		"enabled": true,
	}, 201)["feed"].(map[string]any)["id"].(float64))
	dueErrCh := make(chan error, 1)
	go func() { dueErrCh <- s.SyncDueEdgeFeeds(ctx, time.Now().UTC()) }()
	select {
	case <-dueGate.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for dueGate start")
	}
	mustJSON(t, admin, "PATCH", feedsPath+"/"+itoa(fDue), map[string]any{"url": srv.URL + "/new.txt"}, 200)
	close(dueGate.release)
	if err := <-dueErrCh; err != nil {
		t.Fatalf("SyncDueEdgeFeeds should skip concurrently updated feed cleanly, got: %v", err)
	}
	if exists := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.AddrEQ("198.51.100.12")).ExistX(ctx); exists {
		t.Fatal("stale due candidate 198.51.100.12 written after config change")
	}
	mustJSON(t, admin, "PATCH", feedsPath+"/"+itoa(fDue), map[string]any{"enabled": false}, 200)

	// 3. 抓取失败(500)与空列表(parse)期间改配：绝不把旧错误回写到新配置
	for _, tc := range []struct {
		name string
		path string
		gate *gateChan
	}{
		{name: "抓取失败改配不写error", path: "/err-old.txt", gate: errGate},
		{name: "空结果改配不写error", path: "/empty-old.txt", gate: emptyGate},
	} {
		fid := int(mustJSON(t, admin, "POST", feedsPath, map[string]any{
			"name":    tc.name,
			"url":     srv.URL + tc.path,
			"enabled": false,
		}, 201)["feed"].(map[string]any)["id"].(float64))
		respCh := make(chan *httptest.ResponseRecorder, 1)
		go func() { respCh <- admin.do("POST", feedsPath+"/"+itoa(fid)+"/sync", nil, nil) }()
		select {
		case <-tc.gate.started:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s timed out waiting for fetch start", tc.name)
		}
		mustJSON(t, admin, "PATCH", feedsPath+"/"+itoa(fid), map[string]any{"url": srv.URL + "/new.txt"}, 200)
		close(tc.gate.release)
		rw := <-respCh
		if rw.Code != 409 {
			t.Fatalf("%s expected 409 edge_feed_changed, got %d: %s", tc.name, rw.Code, rw.Body.String())
		}
		row := s.Store.Ent.EdgeFeed.GetX(ctx, fid)
		if row.LastStatus != "unknown" || row.LastError != "" {
			t.Fatalf("%s stale error polluted updated feed: status=%s err=%q", tc.name, row.LastStatus, row.LastError)
		}
	}

	// 4. createEdgeFeed 与 deleteEdgePool 共用池级锁，绝不留下指向已删 pool_id 的孤儿 EdgeFeed
	pid2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":      "删池建源互斥池",
		"min_users": 1,
	}, 200)["id"].(float64))
	origLock := s.Store.Lock
	hook := &edgeFeedPoolLockHook{
		inner:   origLock,
		target:  "edge-feed-pool:" + itoa(pid2),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	s.Store.Lock = hook
	defer func() { s.Store.Lock = origLock }()

	delDoneCh := make(chan *httptest.ResponseRecorder, 1)
	go func() { delDoneCh <- admin.do("DELETE", "/api/v1/admin/edge-pools/"+itoa(pid2), nil, nil) }()
	select {
	case <-hook.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for deleteEdgePool to acquire pool lock")
	}

	createDoneCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		createDoneCh <- admin.do("POST", "/api/v1/admin/edge-pools/"+itoa(pid2)+"/feeds", map[string]any{
			"name": "竞态建源",
			"url":  srv.URL + "/new.txt",
		}, nil)
	}()
	select {
	case cw := <-createDoneCh:
		close(hook.release)
		t.Fatalf("createEdgeFeed returned %d before deleteEdgePool released pool lock", cw.Code)
	case <-time.After(100 * time.Millisecond):
	}

	close(hook.release)
	dw := <-delDoneCh
	if dw.Code != 204 {
		t.Fatalf("expected deleteEdgePool 204, got %d: %s", dw.Code, dw.Body.String())
	}
	cw := <-createDoneCh
	if cw.Code != 404 {
		t.Fatalf("expected createEdgeFeed 404 after pool delete, got %d: %s", cw.Code, cw.Body.String())
	}
	hook.mu.Lock()
	seenCalls := hook.seenDoFor
	hook.mu.Unlock()
	if seenCalls < 2 {
		t.Fatalf("expected both deleteEdgePool and createEdgeFeed to lock %s, got %d calls", hook.target, seenCalls)
	}
	if orphanFeeds := s.Store.Ent.EdgeFeed.Query().Where(edgefeed.PoolIDEQ(pid2)).CountX(ctx); orphanFeeds != 0 {
		t.Fatalf("expected 0 orphan feeds for deleted pool %d, got %d", pid2, orphanFeeds)
	}
}

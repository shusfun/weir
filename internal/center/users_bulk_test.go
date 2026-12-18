package center

import (
	"fmt"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func TestBulkRenewDryRunAndExecute(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	loc := time.Local
	now := time.Now().In(loc)
	expiredAt := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, loc).AddDate(0, 0, -5)
	activeBase := now.AddDate(0, 0, 10)
	activeAt := time.Date(activeBase.Year(), activeBase.Month(), activeBase.Day(), 23, 59, 59, 0, loc)

	uExpRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "bulk-exp@example.test", "name": "ExpUser", "expires_at": expiredAt,
	}, 200)
	uActRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "bulk-act@example.test", "name": "ActUser", "expires_at": activeAt,
	}, 200)
	uUnlimRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "bulk-unlim@example.test", "name": "UnlimUser",
	}, 200)

	uExpID := int(uExpRes["id"].(float64))
	uActID := int(uActRes["id"].(float64))
	uUnlimID := int(uUnlimRes["id"].(float64))

	// 给过期用户加一条随账号到期、一条提前结束、一条不限期链接（ADR 0006）。
	expMatching := s.Store.Ent.Link.Create().SetUserID(uExpID).SetName("匹配到期").SetToken(linkToken()).SetEndsAt(expiredAt).SaveX(ctx)
	expCustom := s.Store.Ent.Link.Create().SetUserID(uExpID).SetName("提前结束").SetToken(linkToken()).SetEndsAt(expiredAt.Add(-time.Hour)).SaveX(ctx)
	// 创建时带的默认链接 EndsAt==nil，也应保留原样。
	actMatching := s.Store.Ent.Link.Create().SetUserID(uActID).SetName("活跃顺延").SetToken(linkToken()).SetEndsAt(activeAt).SaveX(ctx)

	// 参数校验。
	mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{"ids": []int{}, "days": 30}, 400)
	mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{"ids": []int{uExpID}, "days": 0}, 400)
	mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{"ids": []int{uExpID}, "days": 10, "base": "invalid"}, 400)

	// dry_run 预览：去重并按 user_id 升序，长期有效跳过，过期默认 today，未过期默认 expiry。
	dry := mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{
		"ids":     []int{uUnlimID, uActID, uExpID, uActID, 99999},
		"days":    30,
		"dry_run": true,
	}, 200)
	if dry["dry_run"] != true {
		t.Fatalf("expected dry_run=true, got %v", dry)
	}
	eligible := dry["eligible"].([]any)
	if len(eligible) != 2 {
		t.Fatalf("expected 2 eligible users, got %d (%v)", len(eligible), eligible)
	}
	first := eligible[0].(map[string]any)
	second := eligible[1].(map[string]any)
	if int(first["user_id"].(float64)) != uExpID || int(second["user_id"].(float64)) != uActID {
		t.Fatalf("eligible not sorted ascending by user_id: %v", eligible)
	}
	if first["base"] != "today" || second["base"] != "expiry" {
		t.Fatalf("unexpected default base: first=%v second=%v", first["base"], second["base"])
	}

	wantExpTarget := now.AddDate(0, 0, 30)
	wantExpTime := time.Date(wantExpTarget.Year(), wantExpTarget.Month(), wantExpTarget.Day(), 23, 59, 59, 0, loc)
	gotExpPreview, _ := time.Parse(time.RFC3339Nano, first["new_expires_at"].(string))
	if !gotExpPreview.Equal(wantExpTime) {
		t.Fatalf("expired user today+30 = %v, want %v", gotExpPreview, wantExpTime)
	}
	wantActTarget := activeAt.AddDate(0, 0, 30)
	wantActTime := time.Date(wantActTarget.Year(), wantActTarget.Month(), wantActTarget.Day(), 23, 59, 59, 0, loc)
	gotActPreview, _ := time.Parse(time.RFC3339Nano, second["new_expires_at"].(string))
	if !gotActPreview.Equal(wantActTime) {
		t.Fatalf("active user expiry+30 = %v, want %v", gotActPreview, wantActTime)
	}

	skipped := dry["skipped"].([]any)
	if len(skipped) != 2 {
		t.Fatalf("expected 2 skipped items (unlimited + missing), got %v", skipped)
	}
	skipByUID := map[int]map[string]any{}
	for _, raw := range skipped {
		m := raw.(map[string]any)
		skipByUID[int(m["user_id"].(float64))] = m
	}
	if skipByUID[uUnlimID]["reason_code"] != "unlimited_expiry" || skipByUID[99999]["reason_code"] != "user_not_found" {
		t.Fatalf("unexpected skipped reasons: %+v", skipByUID)
	}

	// 制造 uActID 的快照冲突，验证部分失败与仅重试失败项。
	snapshots := dry["snapshots"].(map[string]any)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uActID), map[string]any{"quota": 2048}, 200)

	execRes := mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{
		"ids":                []int{uUnlimID, uActID, uExpID},
		"days":               30,
		"dry_run":            false,
		"expected_snapshots": snapshots,
	}, 200)
	resByUID := map[int]map[string]any{}
	for _, raw := range execRes["results"].([]any) {
		m := raw.(map[string]any)
		resByUID[int(m["user_id"].(float64))] = m
	}
	if resByUID[uExpID]["ok"] != true || resByUID[uExpID]["changed"] != true {
		t.Fatalf("uExpID should succeed: %+v", resByUID[uExpID])
	}
	if resByUID[uActID]["ok"] != false || resByUID[uActID]["error_code"] != "snapshot_conflict" {
		t.Fatalf("uActID should fail with snapshot_conflict: %+v", resByUID[uActID])
	}
	if resByUID[uUnlimID]["ok"] != true || resByUID[uUnlimID]["skipped"] != true || resByUID[uUnlimID]["reason_code"] != "unlimited_expiry" {
		t.Fatalf("uUnlimID should be skipped: %+v", resByUID[uUnlimID])
	}

	// 验证 ADR 0006 链接顺延明细：匹配链接顺延，提前结束与不限期保留原样。
	ren := resByUID[uExpID]["renewal"].(map[string]any)
	extended := ren["extended"].([]any)
	preserved := ren["preserved"].([]any)
	if len(extended) != 1 || int(extended[0].(map[string]any)["id"].(float64)) != expMatching.ID {
		t.Fatalf("unexpected extended links: %v", extended)
	}
	if len(preserved) != 2 {
		t.Fatalf("expected 2 preserved links (default + custom), got %v", preserved)
	}
	if !s.Store.Ent.Link.GetX(ctx, expMatching.ID).EndsAt.Equal(wantExpTime) {
		t.Fatalf("matching link ends_at not extended to %v", wantExpTime)
	}
	if !s.Store.Ent.Link.GetX(ctx, expCustom.ID).EndsAt.Equal(*expCustom.EndsAt) {
		t.Fatal("custom link ends_at should stay preserved")
	}

	// 验证 uActID 未被修改，随后用失败结果里返回的新快照「仅重试失败项」。
	if !s.Store.Ent.User.GetX(ctx, uActID).ExpiresAt.Equal(activeAt) {
		t.Fatal("conflicted user expiry must not be changed")
	}
	retryRes := mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{
		"ids":     []int{uActID},
		"days":    30,
		"dry_run": false,
		"expected_snapshots": map[string]any{
			itoa(uActID): resByUID[uActID]["snapshot"],
		},
	}, 200)
	retryItem := retryRes["results"].([]any)[0].(map[string]any)
	if retryItem["ok"] != true || retryItem["changed"] != true {
		t.Fatalf("retry should succeed: %+v", retryItem)
	}
	if !s.Store.Ent.Link.GetX(ctx, actMatching.ID).EndsAt.Equal(wantActTime) {
		t.Fatalf("retried active matching link ends_at not extended to %v", wantActTime)
	}

	// 验证显式 base="today" 对未过期用户生效。
	todayOverride := mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-renew", map[string]any{
		"ids":     []int{uActID},
		"days":    5,
		"base":    "today",
		"dry_run": true,
	}, 200)
	overrideItem := todayOverride["eligible"].([]any)[0].(map[string]any)
	wantOverrideTarget := now.AddDate(0, 0, 5)
	wantOverrideTime := time.Date(wantOverrideTarget.Year(), wantOverrideTarget.Month(), wantOverrideTarget.Day(), 23, 59, 59, 0, loc)
	gotOverrideTime, _ := time.Parse(time.RFC3339Nano, overrideItem["new_expires_at"].(string))
	if overrideItem["base"] != "today" || !gotOverrideTime.Equal(wantOverrideTime) {
		t.Fatalf("explicit base=today failed: base=%v got=%v want=%v", overrideItem["base"], gotOverrideTime, wantOverrideTime)
	}
}

func TestBulkDisableDryRunExecuteAndLockOrder(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "BulkDisableNode", "preset": "vless-reality", "skip_probe": true}, 200)
	adminUser := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	u1Res := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "bd-1@example.test", "password": "BulkDis2026!", "all_nodes": true, "unlimited": true}, 200)
	u2Res := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "bd-2@example.test", "all_nodes": true, "unlimited": true}, 200)
	uDisRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "bd-off@example.test", "enabled": false, "unlimited": true}, 200)

	u1ID := int(u1Res["id"].(float64))
	u2ID := int(u2Res["id"].(float64))
	uDisID := int(uDisRes["id"].(float64))

	u1Client := login(t, s, "bd-1@example.test", "BulkDis2026!")
	mustJSON(t, u1Client, "GET", "/api/v1/me", nil, 200)
	revBefore := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision

	dry := mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-disable", map[string]any{
		"ids":     []int{u2ID, adminUser.ID, uDisID, u1ID},
		"dry_run": true,
	}, 200)
	eligible := dry["eligible"].([]any)
	if len(eligible) != 2 || int(eligible[0].(map[string]any)["user_id"].(float64)) != u1ID || int(eligible[1].(map[string]any)["user_id"].(float64)) != u2ID {
		t.Fatalf("unexpected bulk-disable eligible: %v", eligible)
	}
	skipped := dry["skipped"].([]any)
	skipReasons := map[int]string{}
	for _, raw := range skipped {
		m := raw.(map[string]any)
		skipReasons[int(m["user_id"].(float64))] = m["reason_code"].(string)
	}
	if skipReasons[adminUser.ID] != "admin_protected" || skipReasons[uDisID] != "already_disabled" {
		t.Fatalf("unexpected bulk-disable skip reasons: %+v", skipReasons)
	}

	// 制造 u2 快照冲突并监控升序锁。
	snapshots := dry["snapshots"].(map[string]any)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(u2ID), map[string]any{"quota": 4096}, 200)

	spy := &recordingLocker{inner: s.Store.Lock}
	s.Store.Lock = spy
	res := mustJSON(t, admin, "POST", "/api/v1/admin/users/bulk-disable", map[string]any{
		"ids":                []int{u2ID, adminUser.ID, uDisID, u1ID},
		"dry_run":            false,
		"expected_snapshots": snapshots,
	}, 200)

	order := spy.userWriteOrder()
	if len(order) != 4 {
		t.Fatalf("expected 4 user-write locks, got %v", order)
	}
	for i := 1; i < len(order); i++ {
		if order[i] <= order[i-1] {
			t.Fatalf("bulk-disable lock order not strictly ascending: %v", order)
		}
	}

	resByUID := map[int]map[string]any{}
	for _, raw := range res["results"].([]any) {
		m := raw.(map[string]any)
		resByUID[int(m["user_id"].(float64))] = m
	}
	if resByUID[u1ID]["ok"] != true || resByUID[u1ID]["changed"] != true {
		t.Fatalf("u1 should be disabled: %+v", resByUID[u1ID])
	}
	if resByUID[u2ID]["ok"] != false || resByUID[u2ID]["error_code"] != "snapshot_conflict" {
		t.Fatalf("u2 should conflict: %+v", resByUID[u2ID])
	}
	if resByUID[adminUser.ID]["skipped"] != true || resByUID[adminUser.ID]["reason_code"] != "admin_protected" {
		t.Fatalf("admin should be skipped: %+v", resByUID[adminUser.ID])
	}
	if s.Store.Ent.User.GetX(ctx, u1ID).Enabled {
		t.Fatal("u1 must be disabled in DB")
	}
	if !s.Store.Ent.User.GetX(ctx, u2ID).Enabled || !s.Store.Ent.User.GetX(ctx, adminUser.ID).Enabled {
		t.Fatal("u2 and admin must remain enabled")
	}
	// 验证 u1 会话已清理且 Gate 配置版本推进并将凭据标记为 disabled。
	mustJSON(t, u1Client, "GET", "/api/v1/me", nil, 401)
	gAfter := s.Store.Ent.Gate.GetX(ctx, gid)
	if gAfter.ConfigRevision <= revBefore {
		t.Fatalf("expected Gate ConfigRevision to advance (%d -> %d)", revBefore, gAfter.ConfigRevision)
	}
	cfg, err := s.compileGateConfig(ctx, gAfter)
	if err != nil {
		t.Fatal(err)
	}
	u1Cred := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(u1ID), credential.InternalEQ(false)).OnlyX(ctx)
	foundDisabled := false
	for _, cr := range cfg.Credentials {
		if cr.StatsKey == u1Cred.StatsKey {
			if cr.Revoke != "disabled" {
				t.Fatalf("expected credential revoke=disabled, got %q", cr.Revoke)
			}
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("u1 credential %s missing from gate config", u1Cred.StatsKey)
	}
}

func TestMySubscriptionStatusFields(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	now := time.Now().In(time.Local)
	expTarget := now.AddDate(0, 0, 5)
	expAt := time.Date(expTarget.Year(), expTarget.Month(), expTarget.Day(), 23, 59, 59, 0, time.Local)

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "me-sub@example.test", "password": "SubUser2026!",
		"quota": 1000, "unlimited": false, "monthly_reset": true, "expires_at": expAt,
	}, 200)
	uid := int(uRes["id"].(float64))
	s.Store.Ent.User.UpdateOneID(uid).SetUsed(850).ExecX(ctx)

	viewer := login(t, s, "me-sub@example.test", "SubUser2026!")
	subView := mustJSON(t, viewer, "GET", "/api/v1/me/subscription", nil, 200)
	if subView["expiry_status"] != "expiring" {
		t.Fatalf("expiry_status = %v, want expiring", subView["expiry_status"])
	}
	if int(subView["days_left"].(float64)) != 5 {
		t.Fatalf("days_left = %v, want 5", subView["days_left"])
	}
	if subView["reset_in_days"] == nil {
		t.Fatal("expected reset_in_days to be populated when monthly_reset=true")
	}
	if subView["traffic_state"] != "warning" {
		t.Fatalf("traffic_state = %v, want warning", subView["traffic_state"])
	}

	// 切换为不限期 + 不限流量后再验证。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{
		"expires_at": nil, "unlimited": true, "monthly_reset": false,
	}, 200)
	subUnlim := mustJSON(t, viewer, "GET", "/api/v1/me/subscription", nil, 200)
	if subUnlim["expiry_status"] != "unlimited" || subUnlim["days_left"] != nil || subUnlim["reset_in_days"] != nil || subUnlim["traffic_state"] != "unlimited" {
		t.Fatalf("unexpected unlimited /me/subscription status fields: %+v", subUnlim)
	}
}

func TestUserLinkRotateChainDeletionsProduceTombstones(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "Revoke-Node", "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(nRes["id"].(float64))

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "tomb-ops@example.test", "name": "TombOps", "all_nodes": true, "unlimited": true, "allow_chain": true,
	}, 200)
	uid := int(uRes["id"].(float64))

	// 默认链接 l1 + 第二条链接 l2。
	links := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links", nil, 200)["items"].([]any)
	l1ID := int(links[0].(map[string]any)["id"].(float64))
	l2Res := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(uid)+"/links", map[string]any{"name": "第二条", "all_nodes": true}, 200)
	l2ID := int(l2Res["id"].(float64))

	// 新建一条用户链式代理。
	chRes := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(uid)+"/chains", map[string]any{
		"name": "链式测试", "entry_node_id": nid,
		"exit": map[string]any{"kind": "socks5", "address": "203.0.113.5", "port": 1080}, "skip_probe": true,
	}, 200)
	chID := int(chRes["id"].(float64))

	assertTombstone := func(statsKey, wantReason string) {
		t.Helper()
		row, err := s.Store.Ent.Resource.Query().
			Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(trafficLeakResourceKey(gid, statsKey))).
			Only(ctx)
		if err != nil {
			t.Fatalf("missing tombstone for statsKey=%s (%s): %v", statsKey, wantReason, err)
		}
		var tomb credTombstone
		if err := decodeResourceData(row.Data, &tomb); err != nil {
			t.Fatal(err)
		}
		if tomb.Reason != wantReason || tomb.RevokedRevision == 0 {
			t.Fatalf("tombstone mismatch for %s: got reason=%s rev=%d, want reason=%s rev>0", statsKey, tomb.Reason, tomb.RevokedRevision, wantReason)
		}
	}

	// 1. 轮换 l1 凭据 -> link_rotated。
	l1DirectBefore := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l1ID), credential.ChainIDIsNil(), credential.InternalEQ(false)).OnlyX(ctx)
	mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/users/%d/links/%d/rotate", uid, l1ID), map[string]any{"credentials": true}, 200)
	assertTombstone(l1DirectBefore.StatsKey, credRevokeLinkRotated)

	// 2. 删除 l1 -> link_deleted。
	l1DirectAfter := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l1ID), credential.ChainIDIsNil(), credential.InternalEQ(false)).OnlyX(ctx)
	mustJSON(t, admin, "DELETE", fmt.Sprintf("/api/v1/admin/users/%d/links/%d", uid, l1ID), nil, 204)
	assertTombstone(l1DirectAfter.StatsKey, credRevokeLinkDeleted)

	// 3. 删除链式代理 -> chain_removed。
	chCred := s.Store.Ent.Credential.Query().Where(credential.ChainIDEQ(chID), credential.InternalEQ(false)).OnlyX(ctx)
	mustJSON(t, admin, "DELETE", fmt.Sprintf("/api/v1/admin/users/%d/chains/%d", uid, chID), nil, 204)
	assertTombstone(chCred.StatsKey, credRevokeChainRemoved)

	// 4. 删除用户 -> user_deleted。
	l2Cred := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l2ID), credential.InternalEQ(false)).OnlyX(ctx)
	mustJSON(t, admin, "DELETE", fmt.Sprintf("/api/v1/admin/users/%d", uid), nil, 204)
	assertTombstone(l2Cred.StatsKey, credRevokeUserDeleted)
}

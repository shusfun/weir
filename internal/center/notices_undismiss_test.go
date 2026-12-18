package center

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func TestNoticeDismissEvictsOldestOver500AndKeepsNewest(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	aid := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx).ID

	seed := make(map[string]any, 505)
	base := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	for i := 0; i < 505; i++ {
		seed[fmt.Sprintf("old-%03d", i)] = base + int64(i)*1000
	}
	if err := s.Store.Ent.Setting.Create().SetKey(dismissKey(aid)).SetValue(seed).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	mustJSON(t, admin, "POST", "/api/v1/admin/notices/fresh-notice-506/dismiss", map[string]any{}, 200)

	records, err := s.dismissedRecords(ctx, aid)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != maxDismissedNotices {
		t.Fatalf("dismissed count = %d, want %d", len(records), maxDismissedNotices)
	}
	if _, ok := records["fresh-notice-506"]; !ok {
		t.Fatal("newly dismissed notice missing after eviction")
	}
	for i := 0; i < 6; i++ {
		key := fmt.Sprintf("old-%03d", i)
		if _, ok := records[key]; ok {
			t.Fatalf("oldest notice %s should have been evicted", key)
		}
	}
	for i := 6; i < 505; i++ {
		key := fmt.Sprintf("old-%03d", i)
		if _, ok := records[key]; !ok {
			t.Fatalf("newer notice %s should have been retained", key)
		}
	}
}

func TestNoticeDismissAndUndismissConcurrentLocking(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	aid := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx).ID

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("concurrent-%02d", i)
			mustJSON(t, admin, "POST", "/api/v1/admin/notices/"+id+"/dismiss", map[string]any{}, 200)
		}()
	}
	wg.Wait()

	records, err := s.dismissedRecords(ctx, aid)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 20 {
		t.Fatalf("concurrent dismiss lost writes: got %d, want 20", len(records))
	}

	for i := 0; i < 10; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("concurrent-%02d", i)
			mustJSON(t, admin, "POST", "/api/v1/admin/notices/"+id+"/undismiss", map[string]any{}, 200)
		}()
	}
	wg.Wait()

	records, err = s.dismissedRecords(ctx, aid)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 10 {
		t.Fatalf("concurrent undismiss inconsistent: got %d, want 10", len(records))
	}
	for i := 0; i < 10; i++ {
		if _, ok := records[fmt.Sprintf("concurrent-%02d", i)]; ok {
			t.Fatalf("concurrent-%02d should be undismissed", i)
		}
	}
	for i := 10; i < 20; i++ {
		if _, ok := records[fmt.Sprintf("concurrent-%02d", i)]; !ok {
			t.Fatalf("concurrent-%02d should remain dismissed", i)
		}
	}
}

func TestNoticeIncludeDismissedUndismissAndQuickRenewAction(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	// 创建普通用户并确认无权访问管理员通知接口。
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "notice-user@example.test", "password": "Passw0rd"}, 200)
	norm := login(t, s, "notice-user@example.test", "Passw0rd")
	mustJSON(t, norm, "GET", "/api/v1/admin/notices?include_dismissed=1", nil, 403)
	mustJSON(t, norm, "POST", "/api/v1/admin/notices/any/undismiss", map[string]any{}, 403)

	// 设置 Gate（带 renewal_cycle）与 Exit（不带 renewal_cycle）即将到期。
	dueSoon := time.Now().In(time.Local).AddDate(0, 0, 2).Format("2006-01-02")
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"expires_at":    dueSoon,
		"renewal_cycle": "monthly",
	}, 200)
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":       "socks5",
		"remark":     "ExpiringExit",
		"address":    "203.0.113.50",
		"port":       1080,
		"expires_at": dueSoon,
	}, 200)
	eid := int(ex["id"].(float64))

	// 检查 gate_expiry 与 exit_expiry 的就地续费 action 元数据。
	list := mustJSON(t, admin, "GET", "/api/v1/admin/notices", nil, 200)
	notices := list["notices"].([]any)
	findNotice := func(list []any, prefix string) map[string]any {
		for _, raw := range list {
			m := raw.(map[string]any)
			if id, _ := m["id"].(string); len(id) >= len(prefix) && id[:len(prefix)] == prefix {
				return m
			}
		}
		return nil
	}
	gateNotice := findNotice(notices, "gate-expiry:"+itoa(gid)+":")
	exitNotice := findNotice(notices, "exit-expiry:"+itoa(eid)+":")
	if gateNotice == nil || exitNotice == nil {
		t.Fatalf("missing expiry notices: %v", notices)
	}
	gateAction := gateNotice["action"].(map[string]any)
	if gateAction["kind"] != "renew" ||
		gateAction["target_type"] != "gate" ||
		int(gateAction["target_id"].(float64)) != gid ||
		gateAction["renewal_cycle"] != "monthly" ||
		gateAction["can_quick_renew"] != true ||
		gateAction["expected_expires_at"] == "" {
		t.Fatalf("unexpected gate renew action: %v", gateAction)
	}
	exitAction := exitNotice["action"].(map[string]any)
	if exitAction["kind"] != "renew" ||
		exitAction["target_type"] != "exit" ||
		int(exitAction["target_id"].(float64)) != eid ||
		exitAction["renewal_cycle"] != "" ||
		exitAction["can_quick_renew"] != false ||
		exitAction["expected_expires_at"] == "" {
		t.Fatalf("unexpected exit renew action: %v", exitAction)
	}

	// 验证可以直接用通知上的 expected_expires_at + renewal_cycle 调用续费接口。
	renewed := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"cycle":               gateAction["renewal_cycle"],
		"expected_expires_at": gateAction["expected_expires_at"],
	}, 200)
	if renewed["expiry_status"] != "ok" {
		t.Fatalf("renew using notice metadata failed: %v", renewed)
	}

	// 测试忽略、include_dismissed=1、恢复及审计。
	exitNoticeID := exitNotice["id"].(string)
	mustJSON(t, admin, "POST", "/api/v1/admin/notices/"+exitNoticeID+"/dismiss", map[string]any{}, 200)

	defaultRes := mustJSON(t, admin, "GET", "/api/v1/admin/notices", nil, 200)
	if findNotice(defaultRes["notices"].([]any), exitNoticeID) != nil {
		t.Fatalf("dismissed notice should not appear in default list")
	}
	if int(defaultRes["dismissed"].(float64)) < 1 {
		t.Fatalf("expected dismissed count >= 1, got %v", defaultRes["dismissed"])
	}

	withDismissed := mustJSON(t, admin, "GET", "/api/v1/admin/notices?include_dismissed=1", nil, 200)
	gotDismissed := findNotice(withDismissed["notices"].([]any), exitNoticeID)
	if gotDismissed == nil {
		t.Fatalf("include_dismissed=1 should include %s", exitNoticeID)
	}
	if gotDismissed["dismissed"] != true || gotDismissed["dismissed_at"] == nil || gotDismissed["dismissed_at"] == "" {
		t.Fatalf("dismissed notice missing flags: %v", gotDismissed)
	}

	undismissRes := mustJSON(t, admin, "POST", "/api/v1/admin/notices/"+exitNoticeID+"/undismiss", map[string]any{}, 200)
	if undismissRes["ok"] != true || undismissRes["dismissed"] != false {
		t.Fatalf("unexpected undismiss response: %v", undismissRes)
	}
	// 幂等再调用一次。
	mustJSON(t, admin, "POST", "/api/v1/admin/notices/"+exitNoticeID+"/undismiss", map[string]any{}, 200)

	afterUndismiss := mustJSON(t, admin, "GET", "/api/v1/admin/notices", nil, 200)
	restored := findNotice(afterUndismiss["notices"].([]any), exitNoticeID)
	if restored == nil {
		t.Fatalf("undismissed notice should return to default list")
	}
	if _, hasDismissed := restored["dismissed"]; hasDismissed {
		t.Fatalf("restored notice should not carry dismissed=true: %v", restored)
	}

	// 验证审计记录写入。
	audits := s.Store.Ent.Audit.Query().AllX(ctx)
	hasUndismissAudit := false
	for _, a := range audits {
		if a.Action == "notice.undismiss" && a.Target == "notice:"+exitNoticeID && a.Result == "ok" {
			hasUndismissAudit = true
			break
		}
	}
	if !hasUndismissAudit {
		t.Fatal("missing notice.undismiss audit log")
	}

	// 验证历史 RFC3339 字符串格式在读取与淘汰时也兼容。
	aid := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx).ID
	_ = s.Store.Ent.Setting.Create().SetKey(dismissKey(aid)).SetValue(map[string]any{
		exitNoticeID: time.Now().UTC().Format(time.RFC3339),
	}).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	withLegacy := mustJSON(t, admin, "GET", "/api/v1/admin/notices?include_dismissed=1", nil, 200)
	legacyItem := findNotice(withLegacy["notices"].([]any), exitNoticeID)
	if legacyItem == nil || legacyItem["dismissed"] != true || legacyItem["dismissed_at"] == nil {
		t.Fatalf("legacy RFC3339 dismissed entry not handled: %v", legacyItem)
	}
}

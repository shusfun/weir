package center

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/packages/contracts"
)

func TestComputeExpiryCalendarDays(t *testing.T) {
	parallelTest(t)
	loc := time.Local
	now := time.Date(2026, 6, 10, 14, 30, 0, 0, loc)
	if st, days := computeExpiry(nil, now); st != "unset" || days != nil {
		t.Fatalf("nil expiry = %q %v", st, days)
	}
	yesterday := time.Date(2026, 6, 9, 23, 59, 59, 0, loc)
	if st, days := computeExpiry(&yesterday, now); st != "expired" || days == nil || *days != -1 {
		t.Fatalf("yesterday = %q %v", st, days)
	}
	today := time.Date(2026, 6, 10, 0, 5, 0, 0, loc)
	if st, days := computeExpiry(&today, now); st != "expiring" || days == nil || *days != 0 {
		t.Fatalf("today = %q %v", st, days)
	}
	day7 := time.Date(2026, 6, 17, 1, 0, 0, 0, loc)
	if st, days := computeExpiry(&day7, now); st != "expiring" || days == nil || *days != 7 {
		t.Fatalf("day7 = %q %v", st, days)
	}
	day8 := time.Date(2026, 6, 18, 0, 0, 0, 0, loc)
	if st, days := computeExpiry(&day8, now); st != "ok" || days == nil || *days != 8 {
		t.Fatalf("day8 = %q %v", st, days)
	}
}

func TestGateAndExitExpiryMetadataZeroReloadAndValidation(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	var probeCalls atomic.Int32
	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			probeCalls.Add(1)
			return contracts.ActionResult{OK: true, Result: map[string]any{"mode": "proxy", "latency_ms": 10, "exit_ip": "198.51.100.70"}}
		},
	})

	gid := int(g.id)
	beforeGate := s.Store.Ent.Gate.GetX(ctx, gid)
	beforeRev := beforeGate.ConfigRevision

	// 1. VPS 非法参数与过长备注报错。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"expires_at": "not-a-date"}, 400)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"billing_note": strings.Repeat("续", 201)}, 400)

	// 2. 纯元数据（expires_at + billing_note）保存：三态保留 + 零 ConfigRevision 递增！
	dueSoon := time.Now().In(time.Local).AddDate(0, 0, 3).Format("2006-01-02")
	gUpdated := mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"expires_at":   dueSoon,
		"billing_note": "Bandwagon $49/yr",
	}, 200)
	if gUpdated["expiry_status"] != "expiring" || gUpdated["expires_date"] != dueSoon || gUpdated["billing_note"] != "Bandwagon $49/yr" {
		t.Fatalf("gate view = %v", gUpdated)
	}
	if gotRev := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; gotRev != beforeRev {
		t.Fatalf("metadata edit bumped gate revision: %d -> %d", beforeRev, gotRev)
	}

	// 只传 name="" 或未传 expires_at，保留原 expires_at，不 bump。
	gNoteOnly := mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"billing_note": "Renewed $49/yr"}, 200)
	if gNoteOnly["expires_at"] == nil || gNoteOnly["billing_note"] != "Renewed $49/yr" {
		t.Fatalf("omitting expires_at cleared it: %v", gNoteOnly)
	}
	if gotRev := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; gotRev != beforeRev {
		t.Fatalf("note-only edit bumped gate revision: %d -> %d", beforeRev, gotRev)
	}

	// 改相同 public_host / kernel_pins 与仅改 name 仍零递增（ADR 0040）；200 个中文字符备注可通过。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"public_host": gUpdated["public_host"], "kernel_pins": map[string]string{}}, 200)
	if gotRev := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; gotRev != beforeRev {
		t.Fatalf("no-op config patch bumped revision: %d -> %d", beforeRev, gotRev)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"name": "HK-Renamed", "billing_note": strings.Repeat("续", 200)}, 200)
	if gotRev := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; gotRev != beforeRev {
		t.Fatalf("name/cjk-note change bumped revision: want %d got %d", beforeRev, gotRev)
	}
	if s.Store.Ent.Gate.GetX(ctx, gid).Name != "HK-Renamed" {
		t.Fatalf("gate not renamed")
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"public_host": "203.0.113.250"}, 200)
	if gotRev := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; gotRev != beforeRev+1 {
		t.Fatalf("public_host change did not bump revision: want %d got %d", beforeRev+1, gotRev)
	}

	// 传 expires_at: null 清空到期时间。
	gCleared := mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"expires_at": nil}, 200)
	if gCleared["expires_at"] != nil || gCleared["expires_date"] != "" || gCleared["expiry_status"] != "unset" {
		t.Fatalf("null expires_at did not clear: %v", gCleared)
	}

	// 3. 出口到期校验与零重载测试。
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "blackhole", "expires_at": dueSoon}, 400)
	relay := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "name": "node-x", "skip_probe": true}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "node", "node_id": int(relay["id"].(float64)), "expires_at": dueSoon}, 400)

	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":         "socks5",
		"remark":       "StaticISP-US",
		"address":      "203.0.113.99",
		"port":         1080,
		"username":     "u",
		"password":     "p",
		"expires_at":   dueSoon,
		"billing_note": "ISP $9/mo SecretAccount",
	}, 200)
	eid := int(ex["id"].(float64))
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/routes", map[string]any{"exit_id": eid, "domain": "domain:isp.test", "priority": 1}, 200)
	revBeforeExitMeta := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision
	probesBefore := probeCalls.Load()

	// 纯更新出口 expires_at 与 billing_note：不得触发 Gate 实测也不得递增 Gate ConfigRevision！
	nextDue := time.Now().In(time.Local).AddDate(0, 0, 20).Format("2006-01-02")
	exMeta := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"expires_at":   nextDue,
		"billing_note": "ISP $9/mo SecretUpdated",
	}, 200)
	if exMeta["expiry_status"] != "ok" || exMeta["expires_date"] != nextDue || exMeta["billing_note"] != "ISP $9/mo SecretUpdated" {
		t.Fatalf("exit metadata update = %v", exMeta)
	}
	if probeCalls.Load() != probesBefore {
		t.Fatalf("metadata edit triggered unexpected probe calls: %d -> %d", probesBefore, probeCalls.Load())
	}
	if s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision != revBeforeExitMeta {
		t.Fatalf("exit metadata edit bumped gate revision")
	}
	// 删除绑定模拟缺失/未应用状态，纯改 billing_note / expires_at 仍不得触发重测或递增 ConfigRevision。
	s.Store.Ent.ExitBinding.Delete().ExecX(ctx)
	revBeforeMissingMeta := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision
	probesBeforeMissing := probeCalls.Load()
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"billing_note": "MetaOnly-NoBindingRetry"}, 200)
	if probeCalls.Load() != probesBeforeMissing || s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision != revBeforeMissingMeta {
		t.Fatalf("pure metadata PATCH retried missing binding: probes %d->%d rev %d->%d", probesBeforeMissing, probeCalls.Load(), revBeforeMissingMeta, s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision)
	}

	// 验证管理员可见与非管理员隔离：普通用户不能访问 /admin/notices，且普通用户自有过期出口不会污染管理员告警。
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "norm@example.test", "password": "Passw0rd", "all_nodes": false, "allow_chain": true}, 200)
	uid := int(u["id"].(float64))
	normClient := &testClient{t: t, router: admin.router}
	mustJSON(t, normClient, "POST", "/api/v1/auth/login", map[string]any{"email": "norm@example.test", "password": "Passw0rd"}, 200)
	mustJSON(t, normClient, "GET", "/api/v1/admin/notices", nil, 403)
	// 普通用户读写 /me/exits 禁止设置且不返回 billing_note；get_proxy 模型视图同样不得泄露嵌套出口 billing_note。
	mustJSON(t, normClient, "POST", "/api/v1/me/exits", map[string]any{"kind": "socks5", "address": "198.51.100.88", "port": 1080, "billing_note": "ForbiddenNote"}, 403)
	userOwnedExp := time.Now().In(time.Local).AddDate(0, 0, -1)
	uExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindSocks5).
		SetRemark("UserOwnedExp").
		SetAddress("203.0.113.100").
		SetPort(1080).
		SetTag("user-exp-ignored").
		SetExpiresAt(userOwnedExp).
		SetBillingNote("ADMIN_ONLY_NOTE_DO_NOT_LEAK").
		SetEnabled(true).
		SaveX(ctx)
	meExits := mustJSON(t, normClient, "GET", "/api/v1/me/exits", nil, 200)
	if strings.Contains(mustString(meExits), "ADMIN_ONLY_NOTE_DO_NOT_LEAK") || strings.Contains(mustString(meExits), `"billing_note"`) {
		t.Fatalf("/me/exits leaked billing_note: %v", meExits)
	}
	meExitSingle := mustJSON(t, normClient, "GET", "/api/v1/me/exits/"+itoa(uExit.ID), nil, 200)
	if _, hasBilling := meExitSingle["billing_note"]; hasBilling {
		t.Fatalf("/me/exits/:eid leaked billing_note: %v", meExitSingle)
	}
	mustJSON(t, normClient, "PATCH", "/api/v1/me/exits/"+itoa(uExit.ID), map[string]any{"billing_note": "UserOverwriteAttempt"}, 403)
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)
	s.Store.Ent.User.UpdateOneID(uid).SetAllNodes(true).ExecX(ctx)
	typeExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindSocks5).
		SetRemark("UserTypeProxy").
		SetAddress("203.0.113.101").
		SetPort(1080).
		SetTag("user-type-billing").
		SetPolicyType("ss2022").
		SetBillingNote("TypeExit-PrivateNote").
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(uid).SetName("ss2022").SetEntryNodeID(int(relay["id"].(float64))).SetExitID(typeExit.ID).SetEnabled(true).SaveX(ctx)
	meProxy := mustJSON(t, normClient, "GET", "/api/v1/proxy", nil, 200)
	if strings.Contains(mustString(meProxy), "TypeExit-PrivateNote") || strings.Contains(mustString(meProxy), `"billing_note"`) {
		t.Fatalf("/api/v1/proxy leaked billing_note: %v", meProxy)
	}
	modelText, isErr := toolText(t, h, m.webToken, "get_proxy", map[string]any{"user_id": uid})
	if isErr {
		t.Fatal(modelText)
	}
	if strings.Contains(modelText, "billing_note") || strings.Contains(modelText, "TypeExit-PrivateNote") {
		t.Fatalf("get_proxy model output leaked billing_note: %s", modelText)
	}
	// 验证管理员恢复 soon 期限后，/admin/notices 输出脱敏通知（不含 billing_note 或地址/凭据），也不包含普通用户自有出口。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{"expires_at": dueSoon, "billing_note": "TOP_SECRET_GATE_BILLING"}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"expires_at": dueSoon, "billing_note": "TOP_SECRET_EXIT_BILLING"}, 200)
	noticesRes := mustJSON(t, admin, "GET", "/api/v1/admin/notices", nil, 200)
	noticesJSON := mustString(noticesRes)
	if !strings.Contains(noticesJSON, "gate-expiry:"+itoa(gid)+":") || !strings.Contains(noticesJSON, "exit-expiry:"+itoa(eid)+":") {
		t.Fatalf("missing expiry notices: %s", noticesJSON)
	}
	if strings.Contains(noticesJSON, "exit-expiry:"+itoa(uExit.ID)+":") || strings.Contains(noticesJSON, "TOP_SECRET_GATE_BILLING") || strings.Contains(noticesJSON, "TOP_SECRET_EXIT_BILLING") || strings.Contains(noticesJSON, "203.0.113.99") {
		t.Fatalf("notice leaked sensitive or non-admin data: %s", noticesJSON)
	}
}

func TestNotifyExpirySanitizedAndTriStateDays(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	var mu sync.Mutex
	var msgs []string
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		msgs = append(msgs, body["text"].(string))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()

	// 未传 gate_expiry_days / exit_expiry_days 时，*int 默认保持 3。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":      true,
		"bot_token":    "123:XYZ",
		"chat_id":      "99",
		"api_base":     tg.URL,
		"gate_offline": false,
	}, 200)
	st := mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
	if int(st["gate_expiry_days"].(float64)) != 3 || int(st["exit_expiry_days"].(float64)) != 3 {
		t.Fatalf("default notify expiry days = %v", st)
	}

	due2 := time.Now().In(time.Local).AddDate(0, 0, 2)
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetName("SENSITIVE-GATE-NAME").SetPublicHost("203.0.113.55").SetExpiresAt(due2).SetBillingNote("SENSITIVE-GATE-BILLING").ExecX(ctx)
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":         "socks5",
		"remark":       "SENSITIVE-EXIT-REMARK",
		"address":      "198.51.100.77",
		"port":         1080,
		"password":     "SENSITIVE-PASS",
		"expires_at":   due2.Format("2006-01-02"),
		"billing_note": "SENSITIVE-EXIT-BILLING",
	}, 200)
	eid := int(ex["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "user-exp@example.test", "password": "Passw0rd", "all_nodes": false}, 200)
	s.Store.Ent.Exit.Create().
		SetOwnerUserID(int(u["id"].(float64))).
		SetKind(entexit.KindSocks5).
		SetRemark("USER-EXIT-IGNORED").
		SetAddress("198.51.100.78").
		SetPort(1080).
		SetTag("user-alert-ignored").
		SetExpiresAt(due2).
		SetEnabled(true).
		SaveX(ctx)

	if err := s.CheckAlerts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	joined := strings.Join(msgs, "\n")
	count := len(msgs)
	mu.Unlock()
	if count != 2 || !strings.Contains(joined, "VPS #"+itoa(int(g.id))) || !strings.Contains(joined, "出口 #"+itoa(eid)) {
		t.Fatalf("alerts (%d) = %s", count, joined)
	}
	for _, secret := range []string{"SENSITIVE-GATE-NAME", "SENSITIVE-EXIT-REMARK", "SENSITIVE-GATE-BILLING", "SENSITIVE-EXIT-BILLING", "203.0.113.55", "198.51.100.77", "SENSITIVE-PASS"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("telegram alert leaked %q in %s", secret, joined)
		}
	}

	// 显式传 0 关掉提醒，清除去重键后再跑应不再发任何告警。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":          true,
		"chat_id":          "99",
		"api_base":         tg.URL,
		"gate_offline":     false,
		"gate_expiry_days": 0,
		"exit_expiry_days": 0,
	}, 200)
	dateStr := formatExpiryDate(&due2)
	_ = s.Store.KV.Del(ctx, "notified:gate-expiry:"+itoa(int(g.id))+":"+dateStr)
	_ = s.Store.KV.Del(ctx, "notified:exit-expiry:"+itoa(eid)+":"+dateStr)
	if err := s.CheckAlerts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	countAfter := len(msgs)
	mu.Unlock()
	if countAfter != 2 {
		t.Fatalf("explicit 0 did not disable expiry alerts: msgs = %v", msgs)
	}
}

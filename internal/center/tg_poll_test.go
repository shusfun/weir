package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/audit"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/node"
)

type tgCapturedAnswer struct {
	CallbackQueryID string `json:"callback_query_id"`
	Text            string `json:"text"`
	ShowAlert       bool   `json:"show_alert"`
}

type tgCapturedMessage struct {
	ChatID      string `json:"chat_id"`
	Text        string `json:"text"`
	ReplyMarkup *struct {
		InlineKeyboard [][]TelegramInlineButton `json:"inline_keyboard"`
	} `json:"reply_markup"`
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for: %s", desc)
}

func TestNotifyAdminTGUserIDsValidationAndHotReload(t *testing.T) {
	oldBackoff := tgPollerBackoff
	tgPollerBackoff = 20 * time.Millisecond
	t.Cleanup(func() { tgPollerBackoff = oldBackoff })

	s, admin := newInstalledServer(t)

	var mu sync.Mutex
	var getUpdatesPaths []string
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			getUpdatesPaths = append(getUpdatesPaths, r.URL.Path)
		}
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer tg.Close()

	// 非正整数（0 / 负数）直接 400 invalid_admin_tg_user_ids
	for _, bad := range [][]int64{{0}, {-1}, {1001, 0}, {1001, -99}} {
		w := admin.do("PUT", "/api/v1/admin/settings/notify", map[string]any{
			"enabled":           true,
			"bot_token":         "111:TOKEN_A",
			"chat_id":           "-100123",
			"api_base":          tg.URL,
			"admin_tg_user_ids": bad,
		}, nil)
		if w.Code != 400 || decode(t, w)["error"].(map[string]any)["code"] != "invalid_admin_tg_user_ids" {
			t.Fatalf("bad ids %v: got %d %s", bad, w.Code, w.Body.String())
		}
	}

	// 超过 20 个唯一正整数直接 400 invalid_admin_tg_user_ids
	tooMany := make([]int64, 21)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	wTooMany := admin.do("PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":           true,
		"bot_token":         "111:TOKEN_A",
		"chat_id":           "-100123",
		"api_base":          tg.URL,
		"admin_tg_user_ids": tooMany,
	}, nil)
	if wTooMany.Code != 400 || decode(t, wTooMany)["error"].(map[string]any)["code"] != "invalid_admin_tg_user_ids" {
		t.Fatalf("too many ids: got %d %s", wTooMany.Code, wTooMany.Body.String())
	}

	// 开启 interactive_enabled 但白名单为空 -> 400 invalid_admin_tg_user_ids
	wEmptyWL := admin.do("PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "111:TOKEN_A",
		"chat_id":             "-100123",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{},
	}, nil)
	if wEmptyWL.Code != 400 || decode(t, wEmptyWL)["error"].(map[string]any)["code"] != "invalid_admin_tg_user_ids" {
		t.Fatalf("empty whitelist with interactive_enabled: got %d %s", wEmptyWL.Code, wEmptyWL.Body.String())
	}

	// 开启 interactive_enabled 但 enabled=false -> 400 invalid_notify_settings
	wDisabled := admin.do("PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             false,
		"interactive_enabled": true,
		"bot_token":           "111:TOKEN_A",
		"chat_id":             "-100123",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{1001},
	}, nil)
	if wDisabled.Code != 400 || decode(t, wDisabled)["error"].(map[string]any)["code"] != "invalid_notify_settings" {
		t.Fatalf("interactive_enabled with enabled=false: got %d %s", wDisabled.Code, wDisabled.Body.String())
	}

	// 启动后台轮询器，先验证去重保序（含恰好 20 个去重后结果）
	pollCtx, cancelPoll := context.WithCancel(t.Context())
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		s.StartTelegramPoller(pollCtx)
	}()
	t.Cleanup(func() {
		cancelPoll()
		<-pollDone
	})

	inputIDs := []int64{300, 100, 300, 200, 100}
	for i := int64(1); i <= 17; i++ {
		inputIDs = append(inputIDs, 1000+i)
	}
	res := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "111:TOKEN_A",
		"chat_id":             "-100123",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   inputIDs,
	}, 200)
	gotIDs := res["admin_tg_user_ids"].([]any)
	if len(gotIDs) != 20 || int64(gotIDs[0].(float64)) != 300 || int64(gotIDs[1].(float64)) != 100 || int64(gotIDs[2].(float64)) != 200 {
		t.Fatalf("dedup order mismatch: %v", gotIDs)
	}

	waitUntil(t, 2*time.Second, "poller uses TOKEN_A", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range getUpdatesPaths {
			if p == "/bot111:TOKEN_A/getUpdates" {
				return true
			}
		}
		return false
	})

	// 修改 BotToken 触发热重载，旧协程停止、新协程切到 TOKEN_B
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "222:TOKEN_B",
		"chat_id":             "-100123",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{300},
	}, 200)
	waitUntil(t, 2*time.Second, "poller hot reloads to TOKEN_B", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range getUpdatesPaths {
			if p == "/bot222:TOKEN_B/getUpdates" {
				return true
			}
		}
		return false
	})

	// 关闭 interactive_enabled 后轮询停止并上报 running=false
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": false,
		"chat_id":             "-100123",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{300},
	}, 200)
	waitUntil(t, 2*time.Second, "poller becomes idle", func() bool {
		v := mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
		ps := v["poller_status"].(map[string]any)
		return ps["running"] == false
	})
}

func TestTGButtonsSignatureAndADR0041(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	var mu sync.Mutex
	var sent []tgCapturedMessage
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var msg tgCapturedMessage
		_ = json.Unmarshal(b, &msg)
		mu.Lock()
		sent = append(sent, msg)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "333:BTN_SECRET",
		"chat_id":             "777",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{9001},
	}, 200)

	due := time.Date(2026, 12, 31, 23, 59, 59, 0, time.Local)

	// 关键规则（N3）：renewal_cycle 为空时不生成「我已续费」按钮，也不写入 KV
	btnNil, err := s.buildExpiryRenewalButton(ctx, "gate", 12, &due, "")
	if err != nil || btnNil != nil {
		t.Fatalf("empty renewal_cycle must not generate button: btn=%+v err=%v", btnNil, err)
	}
	if keys, err := s.Store.KV.Keys(ctx, tgCallbackKVPrefix, 10); err != nil || len(keys) != 0 {
		t.Fatalf("empty renewal_cycle wrote KV keys: %v err=%v", keys, err)
	}

	// 生成续费按钮 & 节点重测按钮
	renewBtn, err := s.buildExpiryRenewalButton(ctx, "gate", 12, &due, "monthly")
	if err != nil || renewBtn == nil {
		t.Fatalf("buildExpiryRenewalButton failed: %v", err)
	}
	if len(renewBtn.CallbackData) != 36 || len(renewBtn.CallbackData) > 64 {
		t.Fatalf("callback_data length = %d (%q), want exact 36 <= 64", len(renewBtn.CallbackData), renewBtn.CallbackData)
	}
	if !strings.HasPrefix(renewBtn.CallbackData, "v1:") {
		t.Fatalf("unexpected callback_data prefix: %q", renewBtn.CallbackData)
	}
	if !strings.Contains(renewBtn.Text, "VPS #12") || !strings.Contains(renewBtn.Text, "2026-12-31") {
		t.Fatalf("unexpected renewal button text: %q", renewBtn.Text)
	}

	retestBtn, err := s.buildNodeRetestButton(ctx, 45)
	if err != nil || retestBtn == nil {
		t.Fatalf("buildNodeRetestButton failed: %v", err)
	}
	if len(retestBtn.CallbackData) != 36 {
		t.Fatalf("retest callback_data length = %d", len(retestBtn.CallbackData))
	}
	if !strings.Contains(retestBtn.Text, "节点 #45") {
		t.Fatalf("unexpected retest button text: %q", retestBtn.Text)
	}

	if err := s.sendTelegramWithButtons(ctx, "VPS #12 · 将于 2026-12-31 到期", [][]TelegramInlineButton{{*renewBtn, *retestBtn}}); err != nil {
		t.Fatalf("sendTelegramWithButtons failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || sent[0].ReplyMarkup == nil || len(sent[0].ReplyMarkup.InlineKeyboard) != 1 || len(sent[0].ReplyMarkup.InlineKeyboard[0]) != 2 {
		t.Fatalf("unexpected sent payload: %+v", sent)
	}
	if sent[0].ReplyMarkup.InlineKeyboard[0][0].CallbackData != renewBtn.CallbackData {
		t.Fatalf("sent callback_data mismatch")
	}
}

func TestTGCallbackAuthTamperDoubleClickAndCAS(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	var mu sync.Mutex
	var answers []tgCapturedAnswer
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/answerCallbackQuery") {
			var a tgCapturedAnswer
			_ = json.Unmarshal(b, &a)
			mu.Lock()
			answers = append(answers, a)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "444:CB_TOKEN",
		"chat_id":             "5555",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{8801},
	}, 200)
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}

	nowLocal := time.Now().In(time.Local)
	due := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 23, 59, 59, 0, time.Local).AddDate(0, 0, 5)
	wantGateExp := addMonthsClamped(due, 1)
	wantGateDate := formatExpiryDate(&wantGateExp)
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).
		SetName("SECRET-GATE-NAME").
		SetProviderName("SECRET-PROVIDER").
		SetBillingNote("SECRET-BILLING-NOTE").
		SetRenewalCycle("monthly").
		SetRenewalAmountMinor(9900).
		SetRenewalCurrency("CNY").
		SetExpiresAt(due).
		ExecX(ctx)

	btn, err := s.buildExpiryRenewalButton(ctx, "gate", int(fg.id), &due, "monthly")
	if err != nil || btn == nil {
		t.Fatalf("buildExpiryRenewalButton: %v", err)
	}
	for _, secret := range []string{"SECRET-GATE-NAME", "SECRET-PROVIDER", "SECRET-BILLING-NOTE", "9900", "99"} {
		if strings.Contains(btn.Text, secret) {
			t.Fatalf("ADR 0041 violation in button text %q: leaked %q", btn.Text, secret)
		}
	}

	// 1. 非白名单 from.id 拒绝，记安全审计，不消费 nonce
	if err := s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
		ID:      "cb-bad-user",
		From:    tgUser{ID: 9999},
		Message: &tgMessage{Chat: tgChat{ID: 5555}},
		Data:    btn.CallbackData,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. 非目标 chat_id 拒绝，记安全审计，不消费 nonce
	if err := s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
		ID:      "cb-bad-chat",
		From:    tgUser{ID: 8801},
		Message: &tgMessage{Chat: tgChat{ID: 6666}},
		Data:    btn.CallbackData,
	}); err != nil {
		t.Fatal(err)
	}

	// 3. HMAC 篡改拒绝，记安全审计，不消费 nonce
	tampered := btn.CallbackData[:len(btn.CallbackData)-1]
	if btn.CallbackData[len(btn.CallbackData)-1] == 'a' {
		tampered += "b"
	} else {
		tampered += "a"
	}
	if err := s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
		ID:      "cb-tampered",
		From:    tgUser{ID: 8801},
		Message: &tgMessage{Chat: tgChat{ID: 5555}},
		Data:    tampered,
	}); err != nil {
		t.Fatal(err)
	}

	if cnt := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("security.tg-callback-rejected")).CountX(ctx); cnt != 2 {
		t.Fatalf("security.tg-callback-rejected audit count = %d, want 2", cnt)
	}
	if cnt := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("security.tg-callback-invalid")).CountX(ctx); cnt != 1 {
		t.Fatalf("security.tg-callback-invalid audit count = %d, want 1", cnt)
	}

	// 4. 并发双击同一个有效回调：GetDel 原子消费，仅成功一次
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
				ID:      fmt.Sprintf("cb-race-%d", idx),
				From:    tgUser{ID: 8801},
				Message: &tgMessage{Chat: tgChat{ID: 5555}},
				Data:    btn.CallbackData,
			})
		}(i)
	}
	wg.Wait()

	mu.Lock()
	successCount := 0
	expiredCount := 0
	for _, a := range answers {
		if strings.HasPrefix(a.CallbackQueryID, "cb-race-") {
			if strings.Contains(a.Text, "已顺延 VPS #"+itoa(int(fg.id))) && strings.Contains(a.Text, wantGateDate) {
				successCount++
				for _, secret := range []string{"SECRET-GATE-NAME", "SECRET-PROVIDER", "SECRET-BILLING-NOTE", "9900", "CNY"} {
					if strings.Contains(a.Text, secret) {
						t.Fatalf("ADR 0041 violation in answer %q: leaked %q", a.Text, secret)
					}
				}
			} else if a.Text == "该操作已失效或已处理" {
				expiredCount++
			} else {
				t.Fatalf("unexpected race answer: %+v", a)
			}
		}
	}
	mu.Unlock()
	if successCount != 1 || expiredCount != 5 {
		t.Fatalf("race results: success=%d expired=%d, answers=%+v", successCount, expiredCount, answers)
	}
	gAfter := s.Store.Ent.Gate.GetX(ctx, int(fg.id))
	if got := formatExpiryDate(gAfter.ExpiresAt); got != wantGateDate {
		t.Fatalf("gate expires_at after double-click = %s, want %s", got, wantGateDate)
	}

	// 5. 与网页并发续费 CAS 冲突拒绝（网页先续费 -> TG 点击同批按钮报冲突，不双顺延）
	exitDue := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 23, 59, 59, 0, time.Local).AddDate(0, 0, 4)
	wantExitWebExp := addMonthsClamped(exitDue, 1)
	wantExitWebDate := formatExpiryDate(&wantExitWebExp)
	wantExitTGExp := addMonthsClamped(wantExitWebExp, 1)
	wantExitTGDate := formatExpiryDate(&wantExitTGExp)
	exitRow := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("SECRET-EXIT-REMARK").
		SetAddress("198.51.100.88").
		SetPort(1080).
		SetTag("secret-exit-tag").
		SetProviderName("SECRET-EXIT-PROVIDER").
		SetBillingNote("SECRET-EXIT-NOTE").
		SetRenewalCycle("monthly").
		SetRenewalAmountMinor(5000).
		SetRenewalCurrency("USD").
		SetExpiresAt(exitDue).
		SetEnabled(true).
		SaveX(ctx)

	exitBtn, err := s.buildExpiryRenewalButton(ctx, "exit", exitRow.ID, &exitDue, "monthly")
	if err != nil || exitBtn == nil {
		t.Fatalf("buildExpiryRenewalButton(exit): %v", err)
	}

	// 网页先续费（2026-11-15 -> 2026-12-15）
	mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(exitRow.ID)+"/renew", map[string]any{
		"expected_expires_at": exitDue.UTC().Format(time.RFC3339Nano),
	}, 200)

	// TG 点击过时按钮 -> CAS 冲突提示「到期日已变更，无需重复续费」，且不顺延到 2027-01-15
	if err := s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
		ID:      "cb-cas-conflict",
		From:    tgUser{ID: 8801},
		Message: &tgMessage{Chat: tgChat{ID: 5555}},
		Data:    exitBtn.CallbackData,
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	var casReply string
	for _, a := range answers {
		if a.CallbackQueryID == "cb-cas-conflict" {
			casReply = a.Text
		}
	}
	mu.Unlock()
	if casReply != "到期日已变更，无需重复续费" {
		t.Fatalf("CAS conflict reply = %q, want 到期日已变更，无需重复续费", casReply)
	}
	exitAfter := s.Store.Ent.Exit.GetX(ctx, exitRow.ID)
	if got := formatExpiryDate(exitAfter.ExpiresAt); got != wantExitWebDate {
		t.Fatalf("exit expires_at after CAS conflict = %s, want %s", got, wantExitWebDate)
	}

	// 再测 TG 正常续费出口并校验 ADR 0041 脱敏
	curExp := *exitAfter.ExpiresAt
	exitBtn2, err := s.buildExpiryRenewalButton(ctx, "exit", exitRow.ID, &curExp, "monthly")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
		ID:      "cb-exit-ok",
		From:    tgUser{ID: 8801},
		Message: &tgMessage{Chat: tgChat{ID: 5555}},
		Data:    exitBtn2.CallbackData,
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	var exitOKReply string
	for _, a := range answers {
		if a.CallbackQueryID == "cb-exit-ok" {
			exitOKReply = a.Text
		}
	}
	mu.Unlock()
	if !strings.Contains(exitOKReply, "出口 #"+itoa(exitRow.ID)) || !strings.Contains(exitOKReply, wantExitTGDate) {
		t.Fatalf("exit ok reply = %q, want date %s", exitOKReply, wantExitTGDate)
	}
	for _, secret := range []string{"SECRET-EXIT-REMARK", "SECRET-EXIT-PROVIDER", "SECRET-EXIT-NOTE", "5000", "USD"} {
		if strings.Contains(exitOKReply, secret) {
			t.Fatalf("ADR 0041 violation in exit reply %q: leaked %q", exitOKReply, secret)
		}
	}
}

func TestTGCallbackNodeRetestAndADR0041(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	var mu sync.Mutex
	var answers []tgCapturedAnswer
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/answerCallbackQuery") {
			var a tgCapturedAnswer
			_ = json.Unmarshal(b, &a)
			mu.Lock()
			answers = append(answers, a)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "555:RETEST_TOKEN",
		"chat_id":             "3333",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{4242},
	}, 200)
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}

	created := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    fg.id,
		"preset":     "ss2022",
		"name":       "SECRET-NODE-NAME",
		"skip_probe": true,
	}, 200)
	nodeID := int(created["id"].(float64))
	if _, err := s.Store.Ent.Node.UpdateOneID(nodeID).SetName("SECRET-NODE-NAME").Save(ctx); err != nil {
		t.Fatal(err)
	}
	nRow, err := s.Store.Ent.Node.Query().Where(node.IDEQ(nodeID)).Only(ctx)
	if err != nil || nRow.Name != "SECRET-NODE-NAME" {
		t.Fatalf("node setup failed: %v", err)
	}

	btn, err := s.buildNodeRetestButton(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(btn.Text, "SECRET-NODE-NAME") || !strings.Contains(btn.Text, "节点 #"+itoa(nodeID)) {
		t.Fatalf("unexpected retest button text: %q", btn.Text)
	}

	if err := s.handleTelegramCallback(ctx, cfg, &tgCallbackQuery{
		ID:      "cb-retest-1",
		From:    tgUser{ID: 4242},
		Message: &tgMessage{Chat: tgChat{ID: 3333}},
		Data:    btn.CallbackData,
	}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(answers) != 1 || answers[0].Text != fmt.Sprintf("已触发节点 #%d 重新实测", nodeID) {
		t.Fatalf("unexpected retest answer: %+v", answers)
	}
	if strings.Contains(answers[0].Text, "SECRET-NODE-NAME") {
		t.Fatalf("ADR 0041 violation in retest answer: %q", answers[0].Text)
	}
	if cnt := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("node.retest"), audit.TargetEQ("node:"+itoa(nodeID))).CountX(ctx); cnt != 1 {
		t.Fatalf("node.retest audit count = %d, want 1", cnt)
	}
}

func TestTGPollerOffsetPersistenceAcrossLeaderFailover(t *testing.T) {
	oldBackoff := tgPollerBackoff
	tgPollerBackoff = 20 * time.Millisecond
	t.Cleanup(func() { tgPollerBackoff = oldBackoff })

	s1, admin, fg := setupGate(t)
	ctx := t.Context()

	nowLocal := time.Now().In(time.Local)
	due := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 23, 59, 59, 0, time.Local).AddDate(0, 0, 5)
	wantExp := addMonthsClamped(due, 1)
	wantDate := formatExpiryDate(&wantExp)
	s1.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetRenewalCycle("monthly").SetExpiresAt(due).ExecX(ctx)
	btn, err := s1.buildExpiryRenewalButton(ctx, "gate", int(fg.id), &due, "monthly")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var offsets []int64
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			var req struct {
				Offset int64 `json:"offset"`
			}
			_ = json.Unmarshal(b, &req)
			mu.Lock()
			offsets = append(offsets, req.Offset)
			mu.Unlock()
			if req.Offset <= 500 {
				resp, _ := json.Marshal(map[string]any{
					"ok": true,
					"result": []map[string]any{{
						"update_id": 500,
						"callback_query": map[string]any{
							"id":      "cb-failover-500",
							"from":    map[string]any{"id": 7001},
							"message": map[string]any{"message_id": 1, "chat": map[string]any{"id": 6001}},
							"data":    btn.CallbackData,
						},
					}},
				})
				_, _ = w.Write(resp)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           "666:FAILOVER_TOKEN",
		"chat_id":             "6001",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{7001},
	}, 200)

	// 主节点 1 启动并消费 update_id=500
	ctx1, cancel1 := context.WithCancel(ctx)
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		s1.StartTelegramPoller(ctx1)
	}()

	// 备用节点 2 共享同一个 Store（竞争 tg-updates-leader 锁）
	s2 := &Server{
		Config:     s1.Config,
		Store:      s1.Store,
		Crypto:     s1.Crypto,
		storeReady: make(chan struct{}, 1),
	}
	ctx2, cancel2 := context.WithCancel(ctx)
	done2 := make(chan struct{})
	t.Cleanup(func() {
		cancel1()
		cancel2()
		<-done1
		<-done2
	})
	go func() {
		defer close(done2)
		s2.StartTelegramPoller(ctx2)
	}()

	waitUntil(t, 3*time.Second, "leader 1 persists offset 501", func() bool {
		v, ok, err := s1.Store.KV.Get(ctx, tgUpdatesOffsetKey)
		return err == nil && ok && v == "501"
	})

	// 模拟主节点 1 失锁/下线，切主到节点 2
	cancel1()
	<-done1

	waitUntil(t, 3*time.Second, "leader 2 polls from persisted offset 501", func() bool {
		st := s2.telegramPollerStatus(ctx, NotifySettings{BotToken: ""})
		if !st.Running {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		return len(offsets) >= 2 && offsets[len(offsets)-1] == 501
	})

	// 确认 update_id=500 没有被重放（只处理了 1 次）
	gAfter := s1.Store.Ent.Gate.GetX(ctx, int(fg.id))
	if got := formatExpiryDate(gAfter.ExpiresAt); got != wantDate {
		t.Fatalf("gate expires_at = %s, want %s", got, wantDate)
	}
}

func TestTGPoller409WebhookConflictAndTokenSanitization(t *testing.T) {
	oldBackoff := tgPollerBackoff
	tgPollerBackoff = 20 * time.Millisecond
	t.Cleanup(func() { tgPollerBackoff = oldBackoff })

	s, admin := newInstalledServer(t)
	secretToken := "998877:SUPER_SECRET_BOT_TOKEN"

	var mode atomic.Int32 // 0 = 409 conflict, 1 = error containing token
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			if mode.Load() == 0 {
				w.WriteHeader(http.StatusConflict)
				_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":409,"description":"Conflict: webhook active on https://api.telegram.org/bot%s/getUpdates"}`, secretToken)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":502,"description":"upstream failed at https://api.telegram.org/bot%s/getUpdates?token=%s"}`, secretToken, secretToken)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           secretToken,
		"chat_id":             "12345",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{5001},
	}, 200)

	pollCtx, cancelPoll := context.WithCancel(t.Context())
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		s.StartTelegramPoller(pollCtx)
	}()
	t.Cleanup(func() {
		cancelPoll()
		<-pollDone
	})

	// 1. 409 Webhook 冲突上报
	var view map[string]any
	waitUntil(t, 2*time.Second, "409 webhook_conflict reported", func() bool {
		view = mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
		ps := view["poller_status"].(map[string]any)
		return ps["webhook_conflict"] == true && ps["last_error"] == tgWebhookConflictMessage
	})
	if strings.Contains(mustString(view), secretToken) {
		t.Fatalf("GET notify leaked bot token on 409: %s", mustString(view))
	}

	// 2. 含真实 BotToken 的上游错误也必须彻底脱敏
	mode.Store(1)
	waitUntil(t, 2*time.Second, "502 sanitized error reported", func() bool {
		view = mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
		ps := view["poller_status"].(map[string]any)
		errStr, _ := ps["last_error"].(string)
		return ps["webhook_conflict"] == false && strings.Contains(errStr, "telegram_http_502")
	})
	rawView := mustString(view)
	if strings.Contains(rawView, secretToken) || strings.Contains(rawView, "SUPER_SECRET_BOT_TOKEN") {
		t.Fatalf("GET notify leaked bot token in last_error: %s", rawView)
	}
}

type failingOffsetKV struct {
	store.KV
	err error
}

func (f failingOffsetKV) Get(ctx context.Context, key string) (string, bool, error) {
	if key == tgUpdatesOffsetKey {
		return "", false, f.err
	}
	return f.KV.Get(ctx, key)
}

type capturedLogRecord struct {
	Level slog.Level
	Msg   string
	Attrs map[string]any
}

type captureSlogHandler struct {
	mu      sync.Mutex
	records []capturedLogRecord
}

func (h *captureSlogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *captureSlogHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]any{}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, capturedLogRecord{
		Level: r.Level,
		Msg:   r.Message,
		Attrs: attrs,
	})
	h.mu.Unlock()
	return nil
}
func (h *captureSlogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureSlogHandler) WithGroup(string) slog.Handler      { return h }

func TestLoadTelegramOffsetErrorsQuarantineAndPollerFailClosed(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 1. 键不存在 -> 正常返回 0, nil
	off, err := s.loadTelegramOffset(ctx)
	if err != nil || off != 0 {
		t.Fatalf("missing offset: got (%d, %v), want (0, nil)", off, err)
	}

	// 2. 合法正整数 -> 正常返回
	if err := s.saveTelegramOffset(ctx, 123); err != nil {
		t.Fatal(err)
	}
	off, err = s.loadTelegramOffset(ctx)
	if err != nil || off != 123 {
		t.Fatalf("valid offset: got (%d, %v), want (123, nil)", off, err)
	}

	// 3. 非法字符串 offset 与负值 offset -> 记录结构化 slog.Warn、隔离损坏值并禁止静默吞错
	capHandler := &captureSlogHandler{}
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(capHandler))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	for _, bad := range []struct {
		name     string
		val      string
		negative bool
	}{
		{name: "non_integer", val: "not-an-int", negative: false},
		{name: "negative", val: "-42", negative: true},
	} {
		if err := s.Store.KV.Set(ctx, tgUpdatesOffsetKey, bad.val, 0); err != nil {
			t.Fatal(err)
		}
		off, err := s.loadTelegramOffset(ctx)
		if err == nil || off != 0 {
			t.Fatalf("%s: expected error and offset=0, got (%d, %v)", bad.name, off, err)
		}
		if _, found, getErr := s.Store.KV.Get(ctx, tgUpdatesOffsetKey); getErr != nil || found {
			t.Fatalf("%s: corrupted key must be removed/quarantined, found=%v err=%v", bad.name, found, getErr)
		}
		if qVal, qFound, qErr := s.Store.KV.Get(ctx, tgUpdatesOffsetKey+":corrupted"); qErr != nil || !qFound || qVal != bad.val {
			t.Fatalf("%s: quarantined value mismatch: val=%q found=%v err=%v", bad.name, qVal, qFound, qErr)
		}
		// 隔离后下次加载可安全恢复为 0, nil
		offAfter, errAfter := s.loadTelegramOffset(ctx)
		if errAfter != nil || offAfter != 0 {
			t.Fatalf("%s recovery: got (%d, %v), want (0, nil)", bad.name, offAfter, errAfter)
		}
	}

	capHandler.mu.Lock()
	warnCount := 0
	for _, r := range capHandler.records {
		if r.Level == slog.LevelWarn && strings.Contains(r.Msg, "telegram offset") {
			warnCount++
		}
	}
	capHandler.mu.Unlock()
	if warnCount < 2 {
		t.Fatalf("expected >= 2 structured slog.Warn records, got %d (%+v)", warnCount, capHandler.records)
	}

	// 4. KV 读取失败 -> 返回错误，poller 暴露脱敏后的可见错误且绝不回退 0 调用 getUpdates
	secretToken := "777888:KV_FAIL_TOKEN"
	var getUpdatesCalls atomic.Int32
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			getUpdatesCalls.Add(1)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer tg.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":             true,
		"interactive_enabled": true,
		"bot_token":           secretToken,
		"chat_id":             "12345",
		"api_base":            tg.URL,
		"admin_tg_user_ids":   []int64{5001},
	}, 200)
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}

	origKV := s.Store.KV
	s.Store.KV = failingOffsetKV{KV: origKV, err: errors.New("kv backend down token=" + secretToken)}
	t.Cleanup(func() { s.Store.KV = origKV })

	if _, err := s.loadTelegramOffset(ctx); err == nil {
		t.Fatalf("expected KV read error from loadTelegramOffset")
	}

	if err := s.runTelegramPollerLeader(ctx, cfg, secretToken); err == nil {
		t.Fatalf("expected runTelegramPollerLeader to return KV error")
	}
	if getUpdatesCalls.Load() != 0 {
		t.Fatalf("poller must NOT fall back to offset 0 when KV fails: getUpdates called %d times", getUpdatesCalls.Load())
	}
	st := s.telegramPollerStatus(ctx, cfg)
	if st.Running || st.WebhookConflict || !strings.Contains(st.LastError, "kv backend down") {
		t.Fatalf("unexpected poller status on KV failure: %+v", st)
	}
	if strings.Contains(st.LastError, secretToken) || strings.Contains(st.LastError, "KV_FAIL_TOKEN") {
		t.Fatalf("poller last_error leaked bot token: %q", st.LastError)
	}
}

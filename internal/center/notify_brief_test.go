package center

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

type briefSpyKV struct {
	store.KV
	gets   int
	sets   int
	setNXs int
	dels   int
}

func (k *briefSpyKV) Get(ctx context.Context, key string) (string, bool, error) {
	if strings.HasPrefix(key, dailyBriefKVPrefix) {
		k.gets++
	}
	return k.KV.Get(ctx, key)
}

func (k *briefSpyKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if strings.HasPrefix(key, dailyBriefKVPrefix) {
		k.sets++
	}
	return k.KV.Set(ctx, key, value, ttl)
}

func (k *briefSpyKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	if strings.HasPrefix(key, dailyBriefKVPrefix) {
		k.setNXs++
	}
	return k.KV.SetNX(ctx, key, value, ttl)
}

func (k *briefSpyKV) Del(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		if strings.HasPrefix(key, dailyBriefKVPrefix) {
			k.dels++
		}
	}
	return k.KV.Del(ctx, keys...)
}

func (k *briefSpyKV) total() int { return k.gets + k.sets + k.setNXs + k.dels }

func (k *briefSpyKV) reset() { k.gets, k.sets, k.setNXs, k.dels = 0, 0, 0, 0 }

func newFakeTelegramServer(t *testing.T, statusCode *atomic.Int32) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var msgs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := statusCode.Load()
		if code == 0 {
			code = 200
		}
		if code != 200 {
			w.WriteHeader(int(code))
			_, _ = w.Write([]byte(`{"ok":false}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		msgs = append(msgs, body.Text)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		cp := make([]string, len(msgs))
		copy(cp, msgs)
		return cp
	}
}

func TestNotifyDailyBriefSettingsValidationAndPreserve(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	// 默认 GET 回读包含 daily_brief 默认值。
	def := mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
	dbView, ok := def["daily_brief"].(map[string]any)
	if !ok || dbView["enabled"] != false || dbView["time"] != "09:00" {
		t.Fatalf("unexpected default daily_brief: %+v", def["daily_brief"])
	}

	// 非法时间必须返回 422 invalid_daily_brief_time。
	for _, bad := range []string{"25:00", "9:00", "", "24:00", "09:60", "ab:cd", " 09:00"} {
		w := admin.do("PUT", "/api/v1/admin/settings/notify", map[string]any{
			"enabled":     false,
			"daily_brief": map[string]any{"enabled": true, "time": bad},
		}, nil)
		if w.Code != 422 || !strings.Contains(w.Body.String(), "invalid_daily_brief_time") {
			t.Fatalf("time=%q got %d %s, want 422 invalid_daily_brief_time", bad, w.Code, w.Body.String())
		}
	}

	// 合法 09:30 保存并回读一致。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"bot_token":   "123:ABC",
		"chat_id":     "42",
		"daily_brief": map[string]any{"enabled": true, "time": "09:30"},
	}, 200)
	got := mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
	dbGot := got["daily_brief"].(map[string]any)
	if dbGot["enabled"] != true || dbGot["time"] != "09:30" {
		t.Fatalf("after PUT 09:30 got %+v", dbGot)
	}

	// 管家补充：开启简报并设成 10:30，再 PUT 一份不带 daily_brief 的通知设置，GET 仍保留开启与 10:30。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"chat_id":     "42",
		"daily_brief": map[string]any{"enabled": true, "time": "10:30"},
	}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":            true,
		"chat_id":            "42",
		"user_quota_percent": 85,
	}, 200)
	afterOmit := mustJSON(t, admin, "GET", "/api/v1/admin/settings/notify", nil, 200)
	dbOmit := afterOmit["daily_brief"].(map[string]any)
	if dbOmit["enabled"] != true || dbOmit["time"] != "10:30" {
		t.Fatalf("PUT without daily_brief must preserve existing value, got %+v", dbOmit)
	}
	if afterOmit["user_quota_percent"] != float64(85) {
		t.Fatalf("expected user_quota_percent updated to 85, got %v", afterOmit["user_quota_percent"])
	}
}

func TestDailyBriefScheduleDedupAndRetry(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	var tgStatus atomic.Int32
	tgStatus.Store(200)
	tg, getMsgs := newFakeTelegramServer(t, &tgStatus)

	origKV := s.Store.KV
	spy := &briefSpyKV{KV: origKV}
	s.Store.KV = spy
	defer func() { s.Store.KV = origKV }()

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	kvKey := dailyBriefKVPrefix + now.Format("2006-01-02")

	// 准备一点业务数据以便检查简报内容（含熔断中、影子/执行/回退计数、不泄密）。
	fEmail := "secret-user@example.test"
	s.Store.Ent.User.Create().SetEmail(fEmail).SetName("Priv").SetPasswordHash("x").ExecX(ctx)
	if err := s.saveAutoOptimizeCircuit(ctx, autoOptimizeCircuitState{
		Open:   true,
		Reason: "连续 2 次回退",
	}); err != nil {
		t.Fatal(err)
	}
	for _, run := range []autoOptimizeRun{
		{ID: "db-sh", Mode: "shadow", Status: "shadow_recorded", CreatedAt: now.UTC().Add(-2 * time.Hour)},
		{ID: "db-ap", Mode: "auto", Status: "applied", CreatedAt: now.UTC().Add(-3 * time.Hour)},
		{ID: "db-rb", Mode: "auto", Status: "rolled_back", CreatedAt: now.UTC().Add(-4 * time.Hour)},
		{ID: "db-rbf", Mode: "auto", Status: "rollback_failed", CreatedAt: now.UTC().Add(-5 * time.Hour)},
		{ID: "db-old", Mode: "auto", Status: "applied", CreatedAt: now.UTC().Add(-26 * time.Hour)},
	} {
		if err := s.saveAutoOptimizeRun(ctx, &run); err != nil {
			t.Fatal(err)
		}
	}

	// 1) 未开启简报：不发、零 KV 写入/读取。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"bot_token":   "123:ABC",
		"chat_id":     "42",
		"api_base":    tg.URL,
		"daily_brief": map[string]any{"enabled": false, "time": "11:00"},
	}, 200)
	spy.reset()
	if err := s.DailyBrief(ctx, now); err != nil {
		t.Fatalf("disabled DailyBrief err = %v", err)
	}
	if spy.total() != 0 || len(getMsgs()) != 0 {
		t.Fatalf("disabled must do zero KV/TG ops, kv=%+v msgs=%d", spy, len(getMsgs()))
	}

	// 2) 开启但 Time 设为 now 之后 1 小时：不发、零 KV 写入/读取。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"chat_id":     "42",
		"api_base":    tg.URL,
		"daily_brief": map[string]any{"enabled": true, "time": "13:00"},
	}, 200)
	spy.reset()
	if err := s.DailyBrief(ctx, now); err != nil {
		t.Fatalf("future DailyBrief err = %v", err)
	}
	if spy.total() != 0 || len(getMsgs()) != 0 {
		t.Fatalf("before scheduled time must do zero KV/TG ops, kv=%+v msgs=%d", spy, len(getMsgs()))
	}

	// 3) 设为 now 之前，且 Telegram 假服务返回 500：返回错误、KV 键被删。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"chat_id":     "42",
		"api_base":    tg.URL,
		"daily_brief": map[string]any{"enabled": true, "time": "11:00"},
	}, 200)
	tgStatus.Store(500)
	if err := s.DailyBrief(ctx, now); err == nil {
		t.Fatal("expected error when Telegram returns 500")
	}
	if _, found, err := origKV.Get(ctx, kvKey); err != nil || found {
		t.Fatalf("KV key must be deleted after send failure, found=%v err=%v", found, err)
	}

	// 4) 恢复 200：重试成功发送 1 条，KV 值变为 sent；再调一次不再发。
	tgStatus.Store(200)
	if err := s.DailyBrief(ctx, now); err != nil {
		t.Fatalf("retry DailyBrief err = %v", err)
	}
	if val, found, err := origKV.Get(ctx, kvKey); err != nil || !found || val != "sent" {
		t.Fatalf("KV after send = %q found=%v err=%v, want sent", val, found, err)
	}
	if err := s.DailyBrief(ctx, now.Add(time.Minute)); err != nil {
		t.Fatalf("duplicate DailyBrief err = %v", err)
	}
	msgs := getMsgs()
	if len(msgs) != 1 {
		t.Fatalf("want exactly 1 sent message, got %d: %v", len(msgs), msgs)
	}
	text := msgs[0]
	t.Logf("DAILY_BRIEF_SAMPLE:\n%s", text)
	for _, want := range []string{
		"Weir 每日简报 12-28",
		"订阅：当前推测断档链接 0 条",
		"线路：单点池",
		"低冗余池",
		"自优化：近 24 小时影子 1 次 / 执行 1 次 / 回退 2 次 / 拦下 0 次 / 撤销失败 0 次，当前模式：关闭",
		"熔断中：连续 2 次回退",
		"待处理草稿：0 份",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("brief missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, fEmail) {
		t.Fatalf("brief must not leak user email:\n%s", text)
	}
}

func TestDailyBriefPartialFailureShowsUnknown(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	s.hooks.briefPendingDrafts = func(context.Context) ([]*Draft, int, error) {
		return nil, 0, errors.New("kv read failed")
	}

	var tgStatus atomic.Int32
	tgStatus.Store(200)
	tg, getMsgs := newFakeTelegramServer(t, &tgStatus)

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"bot_token":   "123:ABC",
		"chat_id":     "42",
		"api_base":    tg.URL,
		"daily_brief": map[string]any{"enabled": true, "time": "08:00"},
	}, 200)

	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	if err := s.DailyBrief(ctx, now); err != nil {
		t.Fatalf("DailyBrief should succeed despite partial collector failure: %v", err)
	}
	msgs := getMsgs()
	if len(msgs) != 1 {
		t.Fatalf("want 1 message sent, got %d", len(msgs))
	}
	text := msgs[0]
	for _, want := range []string{
		"订阅：当前推测断档链接 0 条",
		"线路：单点池",
		"自优化：近 24 小时影子 0 次 / 执行 0 次 / 回退 0 次 / 拦下 0 次 / 撤销失败 0 次",
		"待处理草稿：未知",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("partial brief missing %q:\n%s", want, text)
		}
	}
}

func TestDailyBriefAutoOptimizeFourExtraStates(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	var tgStatus atomic.Int32
	tgStatus.Store(200)
	tg, getMsgs := newFakeTelegramServer(t, &tgStatus)

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled":     true,
		"bot_token":   "123:ABC",
		"chat_id":     "42",
		"api_base":    tg.URL,
		"daily_brief": map[string]any{"enabled": true, "time": "08:00"},
	}, 200)

	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	nowUTC := now.UTC()
	for _, r := range []autoOptimizeRun{
		{ID: "b1", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusBlocked, Target: "gate:1", CreatedAt: nowUTC.Add(-time.Hour)},
		{ID: "b2", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusBlocked, Target: "gate:1", CreatedAt: nowUTC.Add(-2 * time.Hour)},
		{ID: "rvg1", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRevoking, Target: "gate:1", CreatedAt: nowUTC.Add(-time.Hour)},
		{ID: "rvd1", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRevoked, Target: "gate:1", CreatedAt: nowUTC.Add(-time.Hour)},
		{ID: "rvf1", Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusRevokeFailed, Target: "gate:1", CreatedAt: nowUTC.Add(-time.Hour)},
	} {
		rr := r
		if err := s.saveAutoOptimizeRun(ctx, &rr); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.DailyBrief(ctx, now); err != nil {
		t.Fatalf("DailyBrief failed: %v", err)
	}
	msgs := getMsgs()
	if len(msgs) != 1 {
		t.Fatalf("want 1 message, got %d", len(msgs))
	}
	text := msgs[0]
	for _, want := range []string{
		"拦下 2 次",
		"撤销中 1 次",
		"已撤销 1 次",
		"撤销失败 1 次",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("brief missing %q:\n%s", want, text)
		}
	}
	// 固定五项为 0 也输出；「撤销中 / 已撤销 / 未知」为 0 时省略。
	textZero := s.buildDailyBrief(ctx, nowUTC.Add(48*time.Hour), now.Add(48*time.Hour), defaultNotify())
	for _, wantZero := range []string{
		"影子 0 次 / 执行 0 次 / 回退 0 次 / 拦下 0 次 / 撤销失败 0 次",
	} {
		if !strings.Contains(textZero, wantZero) {
			t.Fatalf("brief missing fixed zero count %q:\n%s", wantZero, textZero)
		}
	}
	for _, absent := range []string{"撤销中", "已撤销", "未知"} {
		if strings.Contains(textZero, absent+" ") {
			t.Fatalf("brief should omit zero count %q:\n%s", absent, textZero)
		}
	}
}

func TestNotifyPutSettingsReadErrorReturns503(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	corrupt := map[string]any{"enabled": "not-a-bool", "bot_token": "ENC:keep-me", "daily_brief": map[string]any{"enabled": true, "time": "09:30"}}
	s.Store.Ent.Setting.Create().
		SetKey(notifyKey).
		SetValue(corrupt).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		ExecX(ctx)

	resp := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled": true,
		"chat_id": "12345",
	}, 503)
	if resp["error"].(map[string]any)["code"] != "settings_unavailable" {
		t.Fatalf("unexpected error response: %v", resp)
	}
	row := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(notifyKey)).OnlyX(ctx)
	if row.Value["bot_token"] != "ENC:keep-me" || row.Value["enabled"] != "not-a-bool" {
		t.Fatalf("corrupted/existing notify setting was overwritten: %#v", row.Value)
	}
}

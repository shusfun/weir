package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/subsource"
)

// Telegram 通知与周期任务（订阅源定时刷新、WebDAV 自动备份）。通知只含名称与数值，不含任何凭据或订阅地址；
// 同一事件 24 小时内只发一次。

const notifyKey = "notify"

// DailyBriefSettings 是每日 Telegram 简报设置。
type DailyBriefSettings struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"` // 本地时区 HH:MM（00:00–23:59）
}

// NotifySettings 是通知设置；Bot Token 加密保存、只写不读。
type NotifySettings struct {
	Enabled            bool                `json:"enabled"`
	BotToken           string              `json:"bot_token,omitempty"`
	ChatID             string              `json:"chat_id"`
	APIBase            string              `json:"api_base"` // 默认 https://api.telegram.org，可填自建反代
	GateOffline        bool                `json:"gate_offline"`
	UserQuota          int                 `json:"user_quota_percent"` // 用户用量达到该百分比时提醒，0 关闭
	UserExpiry         int                 `json:"user_expiry_days"`   // 用户到期前若干天提醒，0 关闭
	SourceExpiry       int                 `json:"source_expiry_days"` // 订阅源（机场）到期前若干天提醒，0 关闭
	GateExpiry         *int                `json:"gate_expiry_days"`   // VPS 到期前若干天提醒，nil 默认 3，0 关闭
	ExitExpiry         *int                `json:"exit_expiry_days"`   // 外部出口到期前若干天提醒，nil 默认 3，0 关闭
	InteractiveEnabled bool                `json:"interactive_enabled"`
	AdminTGUserIDs     []int64             `json:"admin_tg_user_ids"`
	DailyBrief         *DailyBriefSettings `json:"daily_brief,omitempty"`
}

func defaultDailyBrief() *DailyBriefSettings {
	return &DailyBriefSettings{Enabled: false, Time: "09:00"}
}

func cloneDailyBrief(b *DailyBriefSettings) *DailyBriefSettings {
	if b == nil {
		return defaultDailyBrief()
	}
	cp := *b
	return &cp
}

func parseDailyBriefTime(v string) (hour, minute int, ok bool) {
	if len(v) != 5 || v[2] != ':' {
		return 0, 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if v[i] < '0' || v[i] > '9' {
			return 0, 0, false
		}
	}
	hour = int(v[0]-'0')*10 + int(v[1]-'0')
	minute = int(v[3]-'0')*10 + int(v[4]-'0')
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

func defaultNotify() NotifySettings {
	return NotifySettings{
		APIBase: "https://api.telegram.org", GateOffline: true,
		UserQuota: 90, UserExpiry: 3, SourceExpiry: 3,
		GateExpiry: intPtr(3), ExitExpiry: intPtr(3),
		AdminTGUserIDs: []int64{},
		DailyBrief:     defaultDailyBrief(),
	}
}

func effectiveNotifyDays(v *int, fallback int) int {
	if v == nil {
		return fallback
	}
	return *v
}

func (s *Server) notifyRoutes(admin *gin.RouterGroup) {
	s.alertRoutes(admin)
	admin.GET("/settings/notify", s.getNotify)
	admin.PUT("/settings/notify", s.putNotify)
	admin.POST("/settings/notify/test", s.testNotify)
}

func (s *Server) notifySettings(ctx context.Context) (NotifySettings, error) {
	cfg := defaultNotify()
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(notifyKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	b, err := json.Marshal(row.Value)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}
	if cfg.AdminTGUserIDs == nil {
		cfg.AdminTGUserIDs = []int64{}
	}
	if cfg.DailyBrief == nil {
		cfg.DailyBrief = defaultDailyBrief()
	}
	return cfg, nil
}

func normalizeAdminTGUserIDs(ids []int64) ([]int64, error) {
	out := make([]int64, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, errors.New("non-positive admin tg user id")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > 20 {
			return nil, errors.New("too many admin tg user ids")
		}
	}
	return out, nil
}

func (s *Server) notifyView(ctx context.Context, cfg NotifySettings) (gin.H, error) {
	v, encErr := toMap(cfg)
	if encErr != nil {
		return nil, encErr
	}
	delete(v, "bot_token")
	v["token_set"] = cfg.BotToken != ""
	v["gate_expiry_days"] = effectiveNotifyDays(cfg.GateExpiry, 3)
	v["exit_expiry_days"] = effectiveNotifyDays(cfg.ExitExpiry, 3)
	if cfg.AdminTGUserIDs == nil {
		v["admin_tg_user_ids"] = []int64{}
	} else {
		v["admin_tg_user_ids"] = cfg.AdminTGUserIDs
	}
	v["daily_brief"] = cloneDailyBrief(cfg.DailyBrief)
	v["poller_status"] = s.telegramPollerStatus(ctx, cfg)
	return v, nil
}

func (s *Server) getNotify(c *gin.Context) {
	cfg, err := s.notifySettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	view, encErr := s.notifyView(c.Request.Context(), cfg)
	if encErr != nil {
		failInternal(c, 500, "encode_failed", encErr)
		return
	}
	c.JSON(200, view)
}

func (s *Server) putNotify(c *gin.Context) {
	var req struct {
		NotifySettings
	}
	if !bind(c, &req) {
		return
	}
	cfg := req.NotifySettings
	cfg.APIBase = strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if cfg.APIBase == "" {
		cfg.APIBase = defaultNotify().APIBase
	}
	if u, err := url.Parse(cfg.APIBase); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" {
		failure(c, 400, "invalid_notify_settings")
		return
	}
	cleanTGIDs, err := normalizeAdminTGUserIDs(cfg.AdminTGUserIDs)
	if err != nil {
		failure(c, 400, "invalid_admin_tg_user_ids")
		return
	}
	cfg.AdminTGUserIDs = cleanTGIDs
	gateExpiryDays := effectiveNotifyDays(cfg.GateExpiry, 3)
	exitExpiryDays := effectiveNotifyDays(cfg.ExitExpiry, 3)
	if len(cfg.ChatID) > 64 || strings.ContainsAny(cfg.ChatID, " /?&#\r\n") || cfg.UserQuota < 0 || cfg.UserQuota > 100 || cfg.UserExpiry < 0 || cfg.UserExpiry > 60 ||
		cfg.SourceExpiry < 0 || cfg.SourceExpiry > 60 || gateExpiryDays < 0 || gateExpiryDays > 60 || exitExpiryDays < 0 || exitExpiryDays > 60 ||
		len(cfg.BotToken) > 256 || strings.ContainsAny(cfg.BotToken, "/?#\r\n ") {
		failure(c, 400, "invalid_notify_settings")
		return
	}
	if cfg.DailyBrief != nil {
		if _, _, ok := parseDailyBriefTime(cfg.DailyBrief.Time); !ok {
			failDetail(c, 422, "invalid_daily_brief_time", "简报时间要写成 HH:MM", nil)
			return
		}
	}
	ctx := c.Request.Context()
	old, err := s.notifySettings(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	if cfg.DailyBrief == nil {
		cfg.DailyBrief = cloneDailyBrief(old.DailyBrief)
	}
	if cfg.BotToken == "" {
		cfg.BotToken = old.BotToken
	} else {
		var err error
		if cfg.BotToken, err = s.Crypto.Encrypt(cfg.BotToken); err != nil {
			failInternal(c, 500, "encrypt_failed", err)
			return
		}
	}
	if cfg.InteractiveEnabled {
		if !cfg.Enabled || strings.TrimSpace(cfg.ChatID) == "" || cfg.BotToken == "" {
			failure(c, 400, "invalid_notify_settings")
			return
		}
		if len(cfg.AdminTGUserIDs) == 0 {
			failure(c, 400, "invalid_admin_tg_user_ids")
			return
		}
	}
	cfgData, encErr := toMap(cfg)
	if encErr != nil {
		failInternal(c, 500, "encode_failed", encErr)
		return
	}
	if err := s.Store.Ent.Setting.Create().SetKey(notifyKey).SetValue(cfgData).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.reloadTelegramPoller()
	s.audit(c, "settings.notify", "", "ok")
	view, encErr := s.notifyView(ctx, cfg)
	if encErr != nil {
		failInternal(c, 500, "encode_failed", encErr)
		return
	}
	c.JSON(200, view)
}

// Notify 发送一条 Telegram 消息。
func (s *Server) Notify(ctx context.Context, text string) error {
	return s.sendTelegramWithButtons(ctx, text, nil)
}

func (s *Server) sendTelegramWithButtons(ctx context.Context, text string, buttons [][]TelegramInlineButton) error {
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		return err
	}
	if !cfg.Enabled || cfg.BotToken == "" || cfg.ChatID == "" {
		return errors.New("notify_not_configured")
	}
	token, err := s.reveal(cfg.BotToken)
	if err != nil {
		return err
	}
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if apiBase == "" {
		apiBase = defaultNotify().APIBase
	}
	payload := map[string]any{
		"chat_id":                  cfg.ChatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	if len(buttons) > 0 {
		var rows [][]TelegramInlineButton
		for _, row := range buttons {
			if len(row) > 0 {
				rows = append(rows, row)
			}
		}
		if len(rows) > 0 {
			payload["reply_markup"] = map[string]any{
				"inline_keyboard": rows,
			}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", apiBase+"/bot"+token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return errors.New(redactTelegramError(err.Error(), token))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return errors.New("notify_unreachable") // 不回传含 Token 的地址
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("notify_http_%d", resp.StatusCode)
	}
	var result struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil || !result.OK {
		return errors.New("notify_invalid_response")
	}
	return nil
}

func (s *Server) notifySecurityTighten(ctx context.Context) error {
	rules, err := s.alertRules(ctx)
	if err != nil {
		return err
	}
	if !rules.Rules[alertSecurityTighten].Telegram {
		return nil
	}
	return s.Notify(ctx, s.brandName(ctx)+" 已临时收紧安全策略。\n/ops/observe?tab=security")
}

func (s *Server) testNotify(c *gin.Context) {
	ctx := c.Request.Context()
	if err := s.Notify(ctx, s.brandName(ctx)+" 测试通知：通知设置可用。"); err != nil {
		failDetail(c, 502, "notify_failed", err.Error(), nil)
		return
	}
	c.JSON(200, gin.H{"sent": true})
}

// The certificate renewal producer reports immediately and shares the registry's
// delivery key with the periodic health check. Its raw error stays in the console.
func (s *Server) notifyOnce(ctx context.Context, key, _ string) {
	rest, ok := strings.CutPrefix(key, "cert-renew:")
	idText, _, found := strings.Cut(rest, ":")
	id := atoiOr(idText)
	if !ok || !found || id <= 0 {
		return
	}
	c, err := s.Store.Ent.Certificate.Get(ctx, id)
	if err != nil {
		return
	}
	rules, err := s.alertRules(ctx)
	if err != nil || !rules.Rules[alertCertificateFailed].Telegram {
		return
	}
	now := time.Now().UTC()
	a := newAlert(now, alertCertificateFailed, "warning", "certificate", id, c.Name, "", "", "/gates?certs=1&focus=cert:"+itoa(id))
	a.message = "证书续签失败"
	if err := s.Store.Lock.Do(ctx, "alert-delivery", func(ctx context.Context) error {
		return s.sendActiveAlert(ctx, now, a, 0, "")
	}); err != nil && err.Error() != "notify_not_configured" {
		s.tasks.note("certificate-alert-delivery", err)
	}
}

// CheckAlerts evaluates the registry and delivers configured notifications.
func (s *Server) CheckAlerts(ctx context.Context, now time.Time) error {
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		return err
	}
	rules, err := s.alertRules(ctx)
	if err != nil {
		return err
	}
	conditions, err := s.alertConditions(ctx, now, rules)
	if err != nil {
		return err
	}
	return s.deliverAlerts(ctx, now, rules, cfg, conditions)
}

// RefreshSources 每分钟由 maintenance 调用：挑出到期的订阅源（各自的刷新间隔，未设置时跟随全局），
// 逐个交给 refreshOneSource 按选路拉取并检测。每个源用 KV 占位防止上一轮还没跑完又被重复拉起。
func (s *Server) RefreshSources(ctx context.Context, now time.Time) (err error) {
	due := 0
	finish := operationStage(ctx, "subscription.refresh.schedule", "due", stageValue(func() slog.Value { return slog.IntValue(due) }))
	defer func() { finish(err) }()
	st, err := s.subscriptionSettings(ctx)
	if err != nil {
		return err
	}
	rows, err := s.Store.Ent.SubSource.Query().Where(subsource.EnabledEQ(true)).All(ctx)
	if err != nil {
		return err
	}
	for _, src := range rows {
		hours := sourceRefreshHours(src, st)
		next := sourceNextRefresh(src, hours)
		if next == nil {
			continue
		}
		if next.After(now) {
			// 两次拉取之间补测一轮：间隔过半仍没测过就用缓存节点在上次的 Gate 上重新检测，不重新下载。
			if s.reprobeDue(src, hours, now) {
				if ok, e := s.Store.KV.SetNX(ctx, "source-refreshing:"+itoa(src.ID), now.Format(time.RFC3339), 10*time.Minute); e == nil && ok {
					srcRow := src
					key := "source-refreshing:" + itoa(srcRow.ID)
					if !s.startBG(func(bg context.Context) {
						defer func() {
							cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(bg), 5*time.Second)
							defer cancel()
							if st, ready := s.storeSnapshot(); ready {
								_ = st.KV.Del(cleanCtx, key)
							}
						}()
						if e := s.reprobeSource(withTrace(bg, "source-reprobe:"+randomHex(6)), srcRow); e != nil {
							s.tasks.note("subscription-source-reprobe", e)
						}
					}) {
						_ = s.Store.KV.Del(context.WithoutCancel(ctx), key)
					}
				}
			}
			continue
		}
		if ok, e := s.Store.KV.SetNX(ctx, "source-refreshing:"+itoa(src.ID), now.Format(time.RFC3339), 10*time.Minute); e != nil || !ok {
			continue
		}
		srcRow := src
		key := "source-refreshing:" + itoa(srcRow.ID)
		if s.startBG(func(bg context.Context) {
			defer func() {
				cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(bg), 5*time.Second)
				defer cancel()
				if st, ready := s.storeSnapshot(); ready {
					_ = st.KV.Del(cleanCtx, key)
				}
			}()
			if _, _, _, e := s.refreshOneSource(withTrace(bg, "source-refresh:"+randomHex(6)), srcRow); e != nil {
				s.tasks.note("subscription-source-refresh", e)
			}
		}) {
			due++
		} else {
			_ = s.Store.KV.Del(context.WithoutCancel(ctx), key)
		}
	}
	return nil
}

// AutoBackup 按 WebDAV 设置的间隔自动备份。
func (s *Server) AutoBackup(ctx context.Context, now time.Time) error {
	cfg, err := s.webdavConfig(ctx)
	if err != nil || !cfg.Auto || cfg.URL == "" {
		return err
	}
	if cfg.LastRunAt != nil && now.Sub(*cfg.LastRunAt) < time.Duration(cfg.Hours)*time.Hour {
		return nil
	}
	_, err = s.RunWebdavBackup(ctx)
	return err
}

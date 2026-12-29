package center

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const (
	tgUpdatesOffsetKey       = "tg:updates-offset"
	tgCallbackKVPrefix       = "tg:cb:"
	tgCallbackKVTTL          = 7 * 24 * time.Hour
	tgCallbackHMACPurpose    = "tg-callback-hmac"
	tgLeaderLockName         = "tg-updates-leader"
	tgLeaderProbeInterval    = 15 * time.Second
	tgWebhookConflictMessage = "Bot 已启用 Webhook，与长轮询冲突，请先删除 Webhook 或关闭快捷按钮"
)

var (
	tgBotPathTokenRe = regexp.MustCompile(`(?i)/bot[^/\s"'?#]+`)
	tgPollerStates   sync.Map // weak.Pointer[Server] -> *tgPollerState
)

// TelegramInlineButton 表示 Telegram InlineKeyboard 按钮。
type TelegramInlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

// TelegramPollerStatus 表示长轮询运行时的只读状态，错误文本经过严格脱敏。
type TelegramPollerStatus struct {
	Running         bool       `json:"running"`
	LastError       string     `json:"last_error"`
	WebhookConflict bool       `json:"webhook_conflict"`
	UpdatedAt       *time.Time `json:"updated_at"`
}

type tgPollerState struct {
	mu       sync.Mutex
	reloadCh chan struct{}
	status   TelegramPollerStatus
}

type tgCallbackPayload struct {
	Action            string    `json:"action"`
	TargetType        string    `json:"target_type"`
	TargetID          int       `json:"target_id"`
	ExpectedExpiresAt *string   `json:"expected_expires_at,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

type tgUpdate struct {
	UpdateID      int64            `json:"update_id"`
	CallbackQuery *tgCallbackQuery `json:"callback_query,omitempty"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message,omitempty"`
	Data    string     `json:"data"`
}

type tgUser struct {
	ID int64 `json:"id"`
}

type tgMessage struct {
	MessageID int64  `json:"message_id"`
	Chat      tgChat `json:"chat"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

func (s *Server) tgPoller() *tgPollerState {
	key := weak.Make(s)
	if existing, ok := tgPollerStates.Load(key); ok {
		return existing.(*tgPollerState)
	}
	state := &tgPollerState{
		reloadCh: make(chan struct{}, 1),
	}
	actual, loaded := tgPollerStates.LoadOrStore(key, state)
	if !loaded {
		runtime.AddCleanup(s, func(key weak.Pointer[Server]) { tgPollerStates.Delete(key) }, key)
	}
	return actual.(*tgPollerState)
}

func (s *Server) reloadTelegramPoller() {
	st := s.tgPoller()
	select {
	case st.reloadCh <- struct{}{}:
	default:
	}
}

func (s *Server) setPollerStatus(running bool, lastErr string, webhookConflict bool, token string) {
	st := s.tgPoller()
	now := time.Now().UTC()
	cleaned := redactTelegramError(lastErr, token)
	st.mu.Lock()
	st.status = TelegramPollerStatus{
		Running:         running,
		LastError:       cleaned,
		WebhookConflict: webhookConflict,
		UpdatedAt:       &now,
	}
	st.mu.Unlock()
}

func (s *Server) telegramPollerStatus(_ context.Context, cfg NotifySettings) TelegramPollerStatus {
	st := s.tgPoller()
	st.mu.Lock()
	out := st.status
	st.mu.Unlock()
	if out.UpdatedAt != nil {
		t := *out.UpdatedAt
		out.UpdatedAt = &t
	}
	token, _ := s.reveal(cfg.BotToken)
	out.LastError = redactTelegramError(out.LastError, token)
	return out
}

func redactTelegramError(msg, token string) string {
	if msg == "" {
		return ""
	}
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[redacted]")
		if esc := url.QueryEscape(token); esc != "" && esc != token {
			msg = strings.ReplaceAll(msg, esc, "[redacted]")
		}
		if pEsc := url.PathEscape(token); pEsc != "" && pEsc != token {
			msg = strings.ReplaceAll(msg, pEsc, "[redacted]")
		}
	}
	msg = tgBotPathTokenRe.ReplaceAllString(msg, "/bot[redacted]")
	return redact(msg)
}

func (s *Server) signTGCallbackNonce(nonce string) (string, error) {
	if s.Crypto == nil {
		return "", errors.New("crypto unavailable")
	}
	subkey := s.Crypto.DeriveSubkey(tgCallbackHMACPurpose)
	if len(subkey) == 0 {
		return "", errors.New("hmac subkey unavailable")
	}
	mac := hmac.New(sha256.New, subkey)
	mac.Write([]byte(nonce))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:8]), nil
}

func (s *Server) issueTGCallbackButton(ctx context.Context, text string, payload tgCallbackPayload) (*TelegramInlineButton, error) {
	if s.Store == nil || s.Store.KV == nil {
		return nil, errors.New("store unavailable")
	}
	var rawNonce [8]byte
	if _, err := rand.Read(rawNonce[:]); err != nil {
		return nil, err
	}
	nonce := hex.EncodeToString(rawNonce[:])
	hmac16, err := s.signTGCallbackNonce(nonce)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if err := s.Store.KV.Set(ctx, tgCallbackKVPrefix+nonce, string(encoded), tgCallbackKVTTL); err != nil {
		return nil, err
	}
	return &TelegramInlineButton{
		Text:         text,
		CallbackData: "v1:" + nonce + ":" + hmac16,
	}, nil
}

// buildExpiryRenewalButton 构造到期提醒的「我已续费」一次性签名按钮。
// 若 renewalCycle 为空则按 N3 规则不生成按钮；文案遵守 ADR 0041，仅包含对象类型、编号与到期日期。
func (s *Server) buildExpiryRenewalButton(ctx context.Context, targetType string, targetID int, expiresAt *time.Time, renewalCycle string) (*TelegramInlineButton, error) {
	cycle := strings.TrimSpace(renewalCycle)
	if cycle == "" {
		return nil, nil
	}
	if _, ok := renewalCycleMonths[cycle]; !ok {
		return nil, errors.New("invalid_renewal_cycle")
	}
	if targetID <= 0 {
		return nil, errors.New("invalid_target_id")
	}
	var label string
	switch targetType {
	case "gate":
		label = "VPS #" + itoa(targetID)
	case "exit":
		label = "出口 #" + itoa(targetID)
	default:
		return nil, errors.New("invalid_target_type")
	}
	text := "我已续费（" + label + "）"
	expStr := ""
	if expiresAt != nil {
		expStr = expiresAt.UTC().Format(time.RFC3339Nano)
		if date := formatExpiryDate(expiresAt); date != "" {
			text = "我已续费（" + label + " · " + date + "）"
		}
	}
	return s.issueTGCallbackButton(ctx, text, tgCallbackPayload{
		Action:            "renew",
		TargetType:        targetType,
		TargetID:          targetID,
		ExpectedExpiresAt: &expStr,
		CreatedAt:         time.Now().UTC(),
	})
}

// buildNodeRetestButton 构造节点告警的「重新实测」一次性签名按钮，文案仅含节点编号。
func (s *Server) buildNodeRetestButton(ctx context.Context, nodeID int) (*TelegramInlineButton, error) {
	if nodeID <= 0 {
		return nil, errors.New("invalid_node_id")
	}
	text := "重新实测（节点 #" + itoa(nodeID) + "）"
	return s.issueTGCallbackButton(ctx, text, tgCallbackPayload{
		Action:     "retest",
		TargetType: "node",
		TargetID:   nodeID,
		CreatedAt:  time.Now().UTC(),
	})
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}

func parseTGCallbackData(data string) (nonce string, hmacHex string, ok bool) {
	if len(data) != 36 || !strings.HasPrefix(data, "v1:") {
		return "", "", false
	}
	rest := data[3:]
	if len(rest) != 33 || rest[16] != ':' {
		return "", "", false
	}
	nonce = rest[:16]
	hmacHex = rest[17:]
	if !isLowerHex(nonce) || !isLowerHex(hmacHex) {
		return "", "", false
	}
	return nonce, hmacHex, true
}

// StartTelegramPoller 在中心生命周期内持续维护 Telegram 选主长轮询，支持配置热重载与优雅退出。
func (s *Server) StartTelegramPoller(ctx context.Context) {
	st := s.tgPoller()
	for {
		if ctx.Err() != nil {
			s.setPollerStatus(false, "", false, "")
			return
		}
		select {
		case <-st.reloadCh:
		default:
		}

		s.state.RLock()
		installed := s.Config.Installed && s.Store != nil
		s.state.RUnlock()
		if !installed {
			s.setPollerStatus(false, "", false, "")
			select {
			case <-ctx.Done():
				return
			case <-s.storeReady:
			case <-st.reloadCh:
			}
			continue
		}

		cfg, err := s.notifySettings(ctx)
		if err != nil {
			if ctx.Err() != nil {
				s.setPollerStatus(false, "", false, "")
				return
			}
			s.setPollerStatus(false, err.Error(), false, "")
			if !waitPollerRetry(ctx, st.reloadCh, s.tgPollerBackoffDuration()) {
				s.setPollerStatus(false, "", false, "")
				return
			}
			continue
		}

		if !cfg.Enabled || !cfg.InteractiveEnabled || cfg.BotToken == "" || len(cfg.AdminTGUserIDs) == 0 {
			s.setPollerStatus(false, "", false, "")
			select {
			case <-ctx.Done():
				return
			case <-st.reloadCh:
			}
			continue
		}

		token, err := s.reveal(cfg.BotToken)
		if err != nil || token == "" {
			msg := "Bot Token 解密失败"
			if err != nil {
				msg = err.Error()
			}
			s.setPollerStatus(false, msg, false, token)
			if !waitPollerRetry(ctx, st.reloadCh, s.tgPollerBackoffDuration()) {
				s.setPollerStatus(false, "", false, "")
				return
			}
			continue
		}

		loopCtx, cancelLoop := context.WithCancel(ctx)
		loopDone := make(chan error, 1)
		// 归属：StartTelegramPoller（已在 s.startBG 内）；各分支均 cancelLoop() 并等待 <-loopDone 回收。
		go func() {
			loopDone <- s.runTelegramPollerLeader(loopCtx, cfg, token)
		}()

		reloaded := false
		var loopErr error
		select {
		case <-ctx.Done():
			cancelLoop()
			<-loopDone
			s.setPollerStatus(false, "", false, "")
			return
		case <-st.reloadCh:
			reloaded = true
			cancelLoop()
			<-loopDone
		case loopErr = <-loopDone:
			cancelLoop()
		}

		if reloaded {
			continue
		}
		if loopErr != nil && ctx.Err() == nil {
			s.setPollerStatus(false, loopErr.Error(), false, token)
		}
		if !waitPollerRetry(ctx, st.reloadCh, s.tgPollerBackoffDuration()) {
			s.setPollerStatus(false, "", false, "")
			return
		}
	}
}

func waitPollerRetry(ctx context.Context, reloadCh <-chan struct{}, d time.Duration) bool {
	if d <= 0 {
		d = time.Millisecond
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-reloadCh:
		return true
	case <-timer.C:
		return true
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		d = time.Millisecond
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Server) runTelegramPollerLeader(ctx context.Context, cfg NotifySettings, token string) error {
	return s.Store.Lock.HoldSession(ctx, tgLeaderLockName, tgLeaderProbeInterval, func(leaderCtx context.Context) error {
		offset, err := s.loadTelegramOffset(leaderCtx)
		if err != nil {
			s.setPollerStatus(false, redactTelegramError(err.Error(), token), false, token)
			return err
		}
		s.setPollerStatus(true, "", false, token)
		timeout := defaultTGLongPollTimeoutSeconds
		if timeout < 1 {
			timeout = 1
		}
		client := &http.Client{Timeout: time.Duration(timeout+15) * time.Second}
		for leaderCtx.Err() == nil {
			updates, conflict, err := s.fetchTelegramUpdates(leaderCtx, client, cfg.APIBase, token, offset, timeout)
			if leaderCtx.Err() != nil {
				return nil
			}
			if conflict {
				s.setPollerStatus(true, tgWebhookConflictMessage, true, token)
				if !sleepWithContext(leaderCtx, s.tgPollerBackoffDuration()) {
					return nil
				}
				continue
			}
			if err != nil {
				s.setPollerStatus(true, err.Error(), false, token)
				if !sleepWithContext(leaderCtx, s.tgPollerBackoffDuration()) {
					return nil
				}
				continue
			}
			s.setPollerStatus(true, "", false, token)
			for i := range updates {
				if leaderCtx.Err() != nil {
					return nil
				}
				u := updates[i]
				if u.CallbackQuery != nil {
					if cbErr := s.handleTelegramCallback(leaderCtx, cfg, u.CallbackQuery); cbErr != nil && leaderCtx.Err() == nil {
						s.setPollerStatus(true, cbErr.Error(), false, token)
					}
				}
				if u.UpdateID >= offset {
					offset = u.UpdateID + 1
					if saveErr := s.saveTelegramOffset(leaderCtx, offset); saveErr != nil && leaderCtx.Err() == nil {
						s.setPollerStatus(true, saveErr.Error(), false, token)
					}
				}
			}
		}
		return nil
	})
}

func (s *Server) loadTelegramOffset(ctx context.Context) (int64, error) {
	if s.Store == nil || s.Store.KV == nil {
		return 0, errors.New("kv store unavailable")
	}
	raw, ok, err := s.Store.KV.Get(ctx, tgUpdatesOffsetKey)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	v, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if parseErr != nil || v < 0 {
		slog.Warn("telegram offset corrupted and quarantined",
			"key", tgUpdatesOffsetKey,
			"raw", redact(raw),
			"negative", parseErr == nil && v < 0,
			"err", sanitizeReasonError(parseErr),
		)
		_ = s.Store.KV.Set(ctx, tgUpdatesOffsetKey+":corrupted", raw, 7*24*time.Hour)
		if delErr := s.Store.KV.Del(ctx, tgUpdatesOffsetKey); delErr != nil {
			return 0, fmt.Errorf("telegram_offset_quarantine_failed: %w", delErr)
		}
		return 0, errors.New("telegram_offset_invalid: 损坏的 offset 已隔离并安全重置")
	}
	return v, nil
}

func (s *Server) saveTelegramOffset(ctx context.Context, offset int64) error {
	return s.Store.KV.Set(ctx, tgUpdatesOffsetKey, strconv.FormatInt(offset, 10), 0)
}

func (s *Server) fetchTelegramUpdates(ctx context.Context, client *http.Client, apiBase, token string, offset int64, timeout int) ([]tgUpdate, bool, error) {
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if base == "" {
		base = defaultNotify().APIBase
	}
	payload := map[string]any{
		"timeout":         timeout,
		"allowed_updates": []string{"callback_query"},
	}
	if offset > 0 {
		payload["offset"] = offset
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, false, errors.New(redactTelegramError(err.Error(), token))
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/bot"+token+"/getUpdates", bytes.NewReader(body))
	if err != nil {
		return nil, false, errors.New(redactTelegramError(err.Error(), token))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, errors.New(redactTelegramError(err.Error(), token))
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, false, errors.New(redactTelegramError(err.Error(), token))
	}
	var decoded struct {
		OK          bool       `json:"ok"`
		ErrorCode   int        `json:"error_code"`
		Description string     `json:"description"`
		Result      []tgUpdate `json:"result"`
	}
	if len(rawBody) > 0 {
		if err := json.Unmarshal(rawBody, &decoded); err != nil {
			if resp.StatusCode == http.StatusConflict {
				return nil, true, nil
			}
			return nil, false, fmt.Errorf("telegram_invalid_response: status=%d", resp.StatusCode)
		}
	}
	if resp.StatusCode == http.StatusConflict || (!decoded.OK && decoded.ErrorCode == http.StatusConflict) {
		return nil, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		if decoded.Description != "" {
			return nil, false, fmt.Errorf("telegram_http_%d: %s", resp.StatusCode, redactTelegramError(decoded.Description, token))
		}
		return nil, false, fmt.Errorf("telegram_http_%d", resp.StatusCode)
	}
	if !decoded.OK {
		if decoded.Description != "" {
			return nil, false, errors.New(redactTelegramError(decoded.Description, token))
		}
		return nil, false, errors.New("telegram_invalid_response")
	}
	return decoded.Result, false, nil
}

func (s *Server) answerCallbackQuery(ctx context.Context, cfg NotifySettings, callbackID, text string, showAlert bool) error {
	if callbackID == "" {
		return nil
	}
	token, err := s.reveal(cfg.BotToken)
	if err != nil {
		return err
	}
	if token == "" {
		return errors.New("notify_not_configured")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if base == "" {
		base = defaultNotify().APIBase
	}
	body, err := json.Marshal(map[string]any{
		"callback_query_id": callbackID,
		"text":              text,
		"show_alert":        showAlert,
	})
	if err != nil {
		return errors.New(redactTelegramError(err.Error(), token))
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/bot"+token+"/answerCallbackQuery", bytes.NewReader(body))
	if err != nil {
		return errors.New(redactTelegramError(err.Error(), token))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return errors.New(redactTelegramError(err.Error(), token))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("answer_callback_http_%d", resp.StatusCode)
	}
	return nil
}

func (s *Server) handleTelegramCallback(ctx context.Context, cfg NotifySettings, cb *tgCallbackQuery) error {
	if cb == nil || cb.ID == "" {
		return nil
	}
	var chatID int64
	if cb.Message != nil {
		chatID = cb.Message.Chat.ID
	}
	chatMatch := cb.Message != nil && strconv.FormatInt(chatID, 10) == strings.TrimSpace(cfg.ChatID)
	userMatch := cb.From.ID > 0 && slices.Contains(cfg.AdminTGUserIDs, cb.From.ID)
	if !chatMatch || !userMatch {
		if s.Store != nil {
			_, _ = s.Store.Ent.Audit.Create().
				SetAction("security.tg-callback-rejected").
				SetTarget("tg_user:" + strconv.FormatInt(cb.From.ID, 10)).
				SetResult("warning").
				SetDetail(map[string]any{
					"chat_match": chatMatch,
					"user_match": userMatch,
					"tg_user_id": cb.From.ID,
					"chat_id":    chatID,
				}).
				Save(ctx)
		}
		return s.answerCallbackQuery(ctx, cfg, cb.ID, "无权执行该操作", true)
	}

	nonce, hmacHex, ok := parseTGCallbackData(cb.Data)
	if !ok {
		return s.answerCallbackQuery(ctx, cfg, cb.ID, "操作签名无效", true)
	}
	expectedMAC, err := s.signTGCallbackNonce(nonce)
	if err != nil || subtle.ConstantTimeCompare([]byte(hmacHex), []byte(expectedMAC)) != 1 {
		if s.Store != nil {
			_, _ = s.Store.Ent.Audit.Create().
				SetAction("security.tg-callback-invalid").
				SetTarget("tg_user:" + strconv.FormatInt(cb.From.ID, 10)).
				SetResult("warning").
				SetDetail(map[string]any{
					"tg_user_id": cb.From.ID,
				}).
				Save(ctx)
		}
		return s.answerCallbackQuery(ctx, cfg, cb.ID, "操作签名无效", true)
	}

	raw, found, err := s.Store.KV.GetDel(ctx, tgCallbackKVPrefix+nonce)
	if err != nil {
		_ = s.answerCallbackQuery(ctx, cfg, cb.ID, "系统暂时不可用，请稍后重试", true)
		return err
	}
	if !found {
		return s.answerCallbackQuery(ctx, cfg, cb.ID, "该操作已失效或已处理", false)
	}

	var payload tgCallbackPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil { // json-err-tolerated: notifies Telegram user of invalid context and aborts callback
		slog.WarnContext(ctx, "decode tg callback payload failed", "err", sanitizeReasonError(err))
		return s.answerCallbackQuery(ctx, cfg, cb.ID, "操作上下文无效", true)
	}

	adminUser, err := s.Store.Ent.User.Query().
		Where(user.RoleEQ(user.RoleAdmin), user.EnabledEQ(true)).
		Order(ent.Asc(user.FieldID)).
		First(ctx)
	if err != nil {
		_ = s.answerCallbackQuery(ctx, cfg, cb.ID, "未找到可用的中心管理员账户", true)
		return err
	}
	originIP := "tg:" + strconv.FormatInt(cb.From.ID, 10)

	switch payload.Action {
	case "renew":
		req := assetRenewRequest{
			ExpectedExpiresAt: payload.ExpectedExpiresAt,
			hasExpected:       true,
		}
		switch payload.TargetType {
		case "gate":
			g, err := s.renewGateByID(ctx, adminUser.ID, originIP, payload.TargetID, req)
			if err != nil {
				return s.answerRenewError(ctx, cfg, cb.ID, err)
			}
			msg := fmt.Sprintf("已顺延 VPS #%d 到期日至 %s", g.ID, formatExpiryDate(g.ExpiresAt))
			return s.answerCallbackQuery(ctx, cfg, cb.ID, msg, false)
		case "exit":
			e, err := s.renewExitByID(ctx, adminUser.ID, originIP, payload.TargetID, req)
			if err != nil {
				return s.answerRenewError(ctx, cfg, cb.ID, err)
			}
			msg := fmt.Sprintf("已顺延出口 #%d 到期日至 %s", e.ID, formatExpiryDate(e.ExpiresAt))
			return s.answerCallbackQuery(ctx, cfg, cb.ID, msg, false)
		default:
			return s.answerCallbackQuery(ctx, cfg, cb.ID, "不支持的续费对象", true)
		}

	case "retest":
		if payload.TargetType != "node" || payload.TargetID <= 0 {
			return s.answerCallbackQuery(ctx, cfg, cb.ID, "不支持的实测对象", true)
		}
		actorCtx, err := s.systemActor(ctx)
		if err != nil {
			_ = s.answerCallbackQuery(ctx, cfg, cb.ID, "未找到可用的中心管理员账户", true)
			return err
		}
		code, _ := call(actorCtx, s.testNodeHandler, "POST", pathOf("id", itoa(payload.TargetID)), nil, nil, false)
		auditResult := "ok"
		replyText := fmt.Sprintf("已触发节点 #%d 重新实测", payload.TargetID)
		showAlert := false
		if code >= 400 {
			auditResult = "failed"
			replyText = fmt.Sprintf("节点 #%d 无法重新实测", payload.TargetID)
			showAlert = true
		}
		s.recordAssetAudit(ctx, adminUser.ID, originIP, "node.retest", "node:"+itoa(payload.TargetID), auditResult)
		return s.answerCallbackQuery(ctx, cfg, cb.ID, replyText, showAlert)

	default:
		return s.answerCallbackQuery(ctx, cfg, cb.ID, "不支持的操作类型", true)
	}
}

func (s *Server) answerRenewError(ctx context.Context, cfg NotifySettings, callbackID string, err error) error {
	var re *assetRenewError
	if errors.As(err, &re) {
		switch re.Code {
		case "expiry_conflict":
			return s.answerCallbackQuery(ctx, cfg, callbackID, "到期日已变更，无需重复续费", true)
		case "missing_renewal_cycle":
			return s.answerCallbackQuery(ctx, cfg, callbackID, "未设置续费周期，请在控制台操作", true)
		case "gate_not_found", "exit_not_found":
			return s.answerCallbackQuery(ctx, cfg, callbackID, "目标对象不存在", true)
		}
	}
	return s.answerCallbackQuery(ctx, cfg, callbackID, "续费失败，请前往控制台查看", true)
}

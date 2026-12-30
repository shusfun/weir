package center

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) judgeRoutes(admin *gin.RouterGroup) {
	admin.GET("/defense/judge", s.getJudge)
	admin.PUT("/defense/judge", s.putJudge)
	admin.DELETE("/defense/judge", s.deleteJudge)
	admin.POST("/defense/judge/test", s.testJudge)
	admin.POST("/defense/judge/models", s.listJudgeModels)
}

// judgeCanReuseSavedKey 判断是否可复用已存 Key。
// Key 归属于接口地址，同一地址切换协议允许复用；地址变更或显式清除 Key 时不可复用。
func judgeCanReuseSavedKey(norm string, saved judgeSettings, clearKey bool) bool {
	return !clearKey && saved.Key != "" && norm == saved.BaseURL
}

func (s *Server) getJudge(c *gin.Context) {
	j, _, err := s.readJudgeSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "judge_configuration_unavailable", err)
		return
	}
	view, err := s.judgeSettingsView(c.Request.Context(), j)
	if err != nil {
		failInternal(c, 503, "judge_configuration_unavailable", err)
		return
	}
	c.JSON(200, view)
}

func (s *Server) putJudge(c *gin.Context) {
	var req struct {
		Enabled        bool   `json:"enabled"`
		Protocol       string `json:"protocol"`
		BaseURL        string `json:"base_url"`
		Model          string `json:"model"`
		Key            string `json:"key"`
		ClearKey       bool   `json:"clear_key"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if !bindAdminSettings(c, &req) {
		return
	}
	ctx := c.Request.Context()
	old, revision, err := s.readJudgeSettings(ctx)
	if err != nil {
		failInternal(c, 503, "judge_configuration_unavailable", err)
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL != "" {
		norm, urlErr := validateJudgeBaseURL(baseURL)
		if urlErr != nil {
			failure(c, 400, judgeBaseURLErrorCode(urlErr))
			return
		}
		baseURL = norm
	}
	protocol := ""
	if baseURL != "" || req.Protocol != "" {
		proto, ok := parseJudgeProtocol(req.Protocol)
		if !ok {
			failure(c, 400, "invalid_judge_protocol")
			return
		}
		protocol = string(proto)
	}
	model := strings.TrimSpace(req.Model)
	if !validateJudgeTimeout(req.TimeoutSeconds) || !validateJudgeModel(model, req.Enabled) {
		failure(c, 400, "invalid_judge_settings")
		return
	}
	newKey := strings.TrimSpace(req.Key)
	if req.ClearKey && newKey != "" {
		failure(c, 400, "invalid_secret_replacement")
		return
	}
	if len(newKey) > judgeMaxKeyLen {
		failure(c, 400, "invalid_judge_settings")
		return
	}
	if req.Enabled && (baseURL == "" || model == "") {
		failure(c, 400, "invalid_judge_settings")
		return
	}
	// Key 归属于接口地址，同一地址切换协议允许复用；地址变更时要求重填。
	if !req.ClearKey && newKey == "" && old.Key != "" && !judgeCanReuseSavedKey(baseURL, old, req.ClearKey) {
		failure(c, 400, "judge_key_required")
		return
	}
	var sealedKey, plainKey string
	switch {
	case req.ClearKey:
		sealedKey, plainKey = "", ""
	case newKey != "":
		plainKey = newKey
		sealed, encErr := s.Crypto.Encrypt(newKey)
		if encErr != nil {
			failInternal(c, 500, "encrypt_failed", encErr)
			return
		}
		sealedKey = sealed
	default:
		sealedKey = old.Key
		if sealedKey != "" {
			revealed, decErr := s.reveal(sealedKey)
			if decErr != nil {
				failInternal(c, 503, "judge_credentials_unavailable", decErr)
				return
			}
			plainKey = revealed
		}
	}
	if req.Enabled && !isLoopbackJudgeURL(baseURL) && sealedKey == "" {
		failure(c, 400, "invalid_judge_settings")
		return
	}
	next := judgeSettings{
		Enabled:        req.Enabled,
		Protocol:       protocol,
		BaseURL:        baseURL,
		Model:          model,
		Key:            sealedKey,
		TimeoutSeconds: effectiveJudgeTimeout(req.TimeoutSeconds),
	}
	fp := ""
	if baseURL != "" && model != "" {
		fp = judgeFingerprint(protocol, baseURL, model, plainKey)
	}
	value, err := toMap(next)
	if err != nil {
		failInternal(c, 500, "invalid_judge_settings", err)
		return
	}
	verified := false
	err = s.Store.Lock.Do(ctx, judgeSettingsLockKey, func(ctx context.Context) error {
		_, current, readErr := s.readJudgeSettings(ctx)
		if readErr != nil {
			return readErr
		}
		if current != revision {
			return errors.New("judge_configuration_changed")
		}
		if fp != "" {
			_, ok, kvErr := s.Store.KV.Get(ctx, judgeVerificationKey(fp))
			if kvErr != nil {
				return kvErr
			}
			verified = ok
		}
		if next.Enabled && !verified {
			return errors.New("judge_verification_required")
		}
		if saveErr := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(value).
			OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); saveErr != nil {
			return saveErr
		}
		if !next.Enabled || old.Protocol != next.Protocol || old.BaseURL != next.BaseURL || old.Model != next.Model || old.Key != next.Key {
			s.clearJudgeHealth()
		}
		return nil
	})
	if err != nil {
		switch err.Error() {
		case "judge_configuration_changed", "judge_verification_required":
			failure(c, 409, err.Error())
		default:
			failInternal(c, 503, "judge_configuration_unavailable", err)
		}
		return
	}
	s.audit(c, "defense.judge", "", "ok")
	s.notifyConsole("judge", "")
	s.notifyConsole("defense", "")
	c.JSON(200, gin.H{
		"enabled":         next.Enabled,
		"protocol":        next.Protocol,
		"base_url":        next.BaseURL,
		"model":           next.Model,
		"key_set":         next.Key != "",
		"timeout_seconds": next.TimeoutSeconds,
		"verified":        verified,
		"health":          s.judgeHealthFromSettings(next),
	})
}

func (s *Server) deleteJudge(c *gin.Context) {
	ctx := c.Request.Context()
	if err := s.Store.Lock.Do(ctx, judgeSettingsLockKey, func(ctx context.Context) error {
		old, _, err := s.readJudgeSettings(ctx)
		if err != nil {
			return err
		}
		if _, err := s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(judgeSettingKey)).Exec(ctx); err != nil {
			return err
		}
		if old.BaseURL != "" && old.Model != "" {
			plainKey := ""
			if old.Key != "" {
				revealed, decErr := s.reveal(old.Key)
				if decErr != nil {
					slog.WarnContext(ctx, "delete judge: decrypt api key failed", "stage", "reveal_key", "trace", traceOf(ctx), "err", sanitizeReasonError(decErr))
				} else {
					plainKey = revealed
				}
			}
			if old.Key == "" || plainKey != "" {
				if delErr := s.Store.KV.Del(ctx, judgeVerificationKey(judgeFingerprint(old.Protocol, old.BaseURL, old.Model, plainKey))); delErr != nil {
					slog.WarnContext(ctx, "delete judge: delete verification key failed", "stage", "delete_verification", "trace", traceOf(ctx), "err", sanitizeReasonError(delErr))
				}
			}
		}
		s.clearJudgeHealth()
		return nil
	}); err != nil {
		failInternal(c, 503, "judge_configuration_unavailable", err)
		return
	}
	s.audit(c, "defense.judge.delete", "", "ok")
	s.notifyConsole("judge", "")
	s.notifyConsole("defense", "")
	c.Status(204)
}

func judgeVerdictOK(v *Verdict) bool {
	if v == nil {
		return false
	}
	return v.Code == "" || v.Code == "low_confidence" || v.Code == "insufficient_evidence"
}

func (s *Server) testJudge(c *gin.Context) {
	ctx := c.Request.Context()
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, (16<<10)+1))
	if err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	if len(rawBody) > 16<<10 {
		failure(c, 400, "invalid_request")
		return
	}
	saved, _, err := s.readJudgeSettings(ctx)
	if err != nil {
		failInternal(c, 503, "judge_configuration_unavailable", err)
		return
	}
	var target judgeSettings
	trimmed := strings.TrimSpace(string(rawBody))
	if trimmed == "" {
		if saved.BaseURL == "" || saved.Model == "" {
			failure(c, 400, "invalid_judge_settings")
			return
		}
		norm, urlErr := validateJudgeBaseURL(saved.BaseURL)
		if urlErr != nil {
			failure(c, 400, judgeBaseURLErrorCode(urlErr))
			return
		}
		proto, ok := parseJudgeProtocol(saved.Protocol)
		if !ok {
			failure(c, 400, "invalid_judge_protocol")
			return
		}
		plainKey := ""
		if saved.Key != "" {
			plainKey, err = s.reveal(saved.Key)
			if err != nil {
				failInternal(c, 503, "judge_credentials_unavailable", err)
				return
			}
		} else if !isLoopbackJudgeURL(norm) {
			failure(c, 400, "judge_key_required")
			return
		}
		target = judgeSettings{
			Protocol:       string(proto),
			BaseURL:        norm,
			Model:          saved.Model,
			Key:            plainKey,
			TimeoutSeconds: effectiveJudgeTimeout(saved.TimeoutSeconds),
		}
	} else {
		var draft struct {
			Protocol       string `json:"protocol"`
			BaseURL        string `json:"base_url"`
			Model          string `json:"model"`
			Key            string `json:"key"`
			ClearKey       bool   `json:"clear_key"`
			TimeoutSeconds int    `json:"timeout_seconds"`
		}
		if err := contracts.DecodeStrict([]byte(trimmed), &draft, 16<<10); err != nil {
			failure(c, 400, "invalid_request")
			return
		}
		norm, urlErr := validateJudgeBaseURL(draft.BaseURL)
		if urlErr != nil {
			failure(c, 400, judgeBaseURLErrorCode(urlErr))
			return
		}
		proto, ok := parseJudgeProtocol(draft.Protocol)
		if !ok {
			failure(c, 400, "invalid_judge_protocol")
			return
		}
		model := strings.TrimSpace(draft.Model)
		if !validateJudgeModel(model, true) || !validateJudgeTimeout(draft.TimeoutSeconds) {
			failure(c, 400, "invalid_judge_settings")
			return
		}
		draftKey := strings.TrimSpace(draft.Key)
		if draft.ClearKey && draftKey != "" {
			failure(c, 400, "invalid_secret_replacement")
			return
		}
		if len(draftKey) > judgeMaxKeyLen {
			failure(c, 400, "invalid_judge_settings")
			return
		}
		plainKey := draftKey
		if draft.ClearKey {
			plainKey = ""
			if !isLoopbackJudgeURL(norm) {
				failure(c, 400, "judge_key_required")
				return
			}
		} else if plainKey == "" {
			// Key 归属于接口地址，同一地址切换协议允许复用；地址变更时要求重填。
			if judgeCanReuseSavedKey(norm, saved, draft.ClearKey) {
				plainKey, err = s.reveal(saved.Key)
				if err != nil {
					failInternal(c, 503, "judge_credentials_unavailable", err)
					return
				}
			} else if !isLoopbackJudgeURL(norm) || saved.Key != "" {
				failure(c, 400, "judge_key_required")
				return
			}
		}
		target = judgeSettings{
			Protocol:       string(proto),
			BaseURL:        norm,
			Model:          model,
			Key:            plainKey,
			TimeoutSeconds: effectiveJudgeTimeout(draft.TimeoutSeconds),
			draftTest:      true,
		}
	}
	profile, err := s.aiProfile(ctx)
	if err != nil {
		failInternal(c, 503, "ai_profile_unavailable", err)
		return
	}
	cfg := profile.Effective.Observations["security"]
	cfg.Enabled = true
	if strings.TrimSpace(cfg.Question) == "" {
		cfg.Question = "Classify whether this security event is normal activity or suspicious abuse."
	}
	if len(cfg.Criteria) == 0 {
		cfg.Criteria = defaultObservationCriteria("security")
	}
	v, _ := s.classifyConfigured(ctx, target, judgeSyntheticTestEvent, cfg, profile.Revision)
	ok := judgeVerdictOK(v)
	result := "failed"
	if ok {
		fp := judgeFingerprint(target.Protocol, target.BaseURL, target.Model, target.Key)
		if kvErr := s.Store.KV.Set(ctx, judgeVerificationKey(fp), taskTrace(ctx), judgeVerifiedTTL); kvErr != nil {
			failInternal(c, 503, "save_failed", kvErr)
			return
		}
		result = "ok"
		s.notifyConsole("judge", "")
	} else if !target.draftTest {
		s.notifyConsole("judge", "")
	}
	s.audit(c, "defense.judge.test", "", result)
	var latencyMS int64
	if v != nil {
		latencyMS = v.LatencyMS
	}
	c.JSON(200, gin.H{
		"ok":         ok,
		"verdict":    v,
		"latency_ms": latencyMS,
	})
}

func (s *Server) listJudgeModels(c *gin.Context) {
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, (16<<10)+1))
	if err != nil || len(rawBody) > 16<<10 {
		failure(c, 400, "invalid_request")
		return
	}
	var req struct {
		Protocol string `json:"protocol"`
		BaseURL  string `json:"base_url"`
		Key      string `json:"key"`
		ClearKey bool   `json:"clear_key"`
	}
	if err := contracts.DecodeStrict(rawBody, &req, 16<<10); err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	proto, ok := parseJudgeProtocol(req.Protocol)
	if !ok {
		failure(c, 400, "invalid_judge_protocol")
		return
	}
	norm, urlErr := validateJudgeBaseURL(req.BaseURL)
	if urlErr != nil {
		failure(c, 400, judgeBaseURLErrorCode(urlErr))
		return
	}
	newKey := strings.TrimSpace(req.Key)
	if req.ClearKey && newKey != "" {
		failure(c, 400, "invalid_secret_replacement")
		return
	}
	if len(newKey) > judgeMaxKeyLen {
		failure(c, 400, "invalid_judge_settings")
		return
	}
	ctx := c.Request.Context()
	plainKey := newKey
	if plainKey == "" {
		if !req.ClearKey {
			saved, _, readErr := s.readJudgeSettings(ctx)
			if readErr != nil {
				failInternal(c, 503, "judge_configuration_unavailable", readErr)
				return
			}
			// Key 归属于接口地址，同一地址切换协议允许复用；地址变更时要求重填。
			if judgeCanReuseSavedKey(norm, saved, req.ClearKey) {
				plainKey, err = s.reveal(saved.Key)
				if err != nil {
					failInternal(c, 503, "judge_credentials_unavailable", err)
					return
				}
			}
		}
		if plainKey == "" && !isLoopbackJudgeURL(norm) {
			failure(c, 400, "judge_key_required")
			return
		}
	}
	s.judgeClientOnce.Do(func() {
		s.judgeClient = newJudgeHTTPClient()
	})
	resp, status, code, fetchErr := fetchJudgeModels(ctx, s.judgeClient, string(proto), norm, plainKey)
	if fetchErr != nil {
		failure(c, status, code)
		return
	}
	c.JSON(200, resp)
}

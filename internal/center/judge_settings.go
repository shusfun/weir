package center

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/diagnostic"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	judgeSettingKey      = "judge"
	judgeSettingsLockKey = "judge-settings"
	judgeVerifiedTTL     = 24 * time.Hour
)

// judgeSettings 保存在设置键 judge 下，Key 加密保存、只写不读。
type judgeSettings struct {
	Enabled        bool   `json:"enabled"`
	Protocol       string `json:"protocol"`
	BaseURL        string `json:"base_url"`
	Model          string `json:"model"`
	Key            string `json:"key,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	// draftTest 标记未保存草稿的试判：只计用量，不改写已保存配置的健康态。
	draftTest bool
}

type judgeHealthState struct {
	sync.RWMutex
	epoch      uint64
	hasCall    bool
	ok         bool
	code       string
	observedAt time.Time
	model      string
	latencyMS  int64
	// lastConfigReason 记录最近一次已启用配置不可用时已告警的原因，仅在原因变化时重记，避免刷屏。
	lastConfigReason string
}

func (s *Server) judgeHealthEpoch() uint64 {
	s.judgeState.RLock()
	epoch := s.judgeState.epoch
	s.judgeState.RUnlock()
	return epoch
}

// recordJudgeHealth 只在调用开始时采样的 epoch 仍是当前代次时写入；配置被改或清空后，旧配置的在途结果被丢弃。
func (s *Server) recordJudgeHealth(epoch uint64, ok bool, code, model string, latencyMS int64) bool {
	s.judgeState.Lock()
	defer s.judgeState.Unlock()
	if s.judgeState.epoch != epoch {
		return false
	}
	s.judgeState.hasCall = true
	s.judgeState.ok = ok
	s.judgeState.code = code
	s.judgeState.observedAt = time.Now().UTC()
	s.judgeState.model = model
	s.judgeState.latencyMS = latencyMS
	return true
}

func (s *Server) clearJudgeHealth() {
	s.judgeState.Lock()
	s.judgeState.epoch++
	s.judgeState.hasCall = false
	s.judgeState.ok = false
	s.judgeState.code = ""
	s.judgeState.observedAt = time.Time{}
	s.judgeState.model = ""
	s.judgeState.latencyMS = 0
	s.judgeState.lastConfigReason = ""
	s.judgeState.Unlock()
}

func (s *Server) noteJudgeConfigIssue(ctx context.Context, reason string, err error) {
	s.judgeState.Lock()
	changed := s.judgeState.lastConfigReason != reason
	s.judgeState.lastConfigReason = reason
	s.judgeState.Unlock()
	if !changed {
		return
	}
	args := []any{"reason", reason, "trace", traceOf(ctx)}
	if err != nil {
		args = append(args, "err", sanitizeReasonError(err))
	}
	slog.WarnContext(ctx, "judge configuration unavailable", args...)
}

func (s *Server) clearJudgeConfigIssue() {
	s.judgeState.Lock()
	s.judgeState.lastConfigReason = ""
	s.judgeState.Unlock()
}

func (s *Server) judgeHealthFromSettings(j judgeSettings) componentHealth {
	if !j.Enabled {
		return componentHealth{State: "disabled"}
	}
	if j.BaseURL != "" {
		if _, ok := parseJudgeProtocol(j.Protocol); !ok {
			return componentHealth{State: "failed", Code: "invalid_judge_protocol", Model: j.Model}
		}
	}
	s.judgeState.RLock()
	hasCall := s.judgeState.hasCall
	ok := s.judgeState.ok
	code := s.judgeState.code
	at := s.judgeState.observedAt
	model := s.judgeState.model
	s.judgeState.RUnlock()
	if !hasCall {
		return componentHealth{State: "unknown", Model: j.Model}
	}
	if model == "" {
		model = j.Model
	}
	if ok {
		return componentHealth{State: "ok", ObservedAt: &at, Model: model}
	}
	return componentHealth{State: "failed", Code: code, ObservedAt: &at, Model: model}
}

func (s *Server) judgeHealthSnapshot(ctx context.Context) componentHealth {
	j, _, err := s.readJudgeSettings(ctx)
	if err != nil {
		return componentHealth{State: "unknown", Code: "judge_configuration_unavailable"}
	}
	h := s.judgeHealthFromSettings(j)
	if j.Enabled && h.Code != "invalid_judge_protocol" && j.Key != "" {
		if _, decErr := s.reveal(j.Key); decErr != nil {
			return componentHealth{State: "unknown", Code: "judge_credentials_unavailable", Model: j.Model}
		}
	}
	return h
}

func (s *Server) readJudgeSettings(ctx context.Context) (judgeSettings, string, error) {
	var j judgeSettings
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(judgeSettingKey)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return j, "", err
	}
	if err == nil {
		raw, mErr := json.Marshal(row.Value)
		if mErr != nil {
			return j, "", mErr
		}
		if dErr := contracts.DecodeStrict(raw, &j, 16<<10); dErr != nil {
			return j, "", dErr
		}
	}
	canonical, mErr := json.Marshal(j)
	if mErr != nil {
		return j, "", mErr
	}
	return j, digest(string(canonical)), nil
}

// judgeConfig 返回解密后的可用配置；未启用或未配置时静默返回 false，不打日志；
// 已启用但配置不可用时 fail-closed 返回 false，并按原因去重记录脱敏告警。
func (s *Server) judgeConfig(ctx context.Context) (judgeSettings, bool) {
	j, _, err := s.readJudgeSettings(ctx)
	if err != nil {
		s.noteJudgeConfigIssue(ctx, "judge_configuration_unavailable", err)
		return judgeSettings{}, false
	}
	if !j.Enabled {
		s.clearJudgeConfigIssue()
		return judgeSettings{}, false
	}
	if j.BaseURL == "" || j.Model == "" {
		s.noteJudgeConfigIssue(ctx, "invalid_judge_settings", nil)
		return judgeSettings{}, false
	}
	if _, ok := parseJudgeProtocol(j.Protocol); !ok {
		s.noteJudgeConfigIssue(ctx, "invalid_judge_protocol", nil)
		return judgeSettings{}, false
	}
	if _, err := validateJudgeBaseURL(j.BaseURL); err != nil {
		s.noteJudgeConfigIssue(ctx, judgeBaseURLErrorCode(err), err)
		return judgeSettings{}, false
	}
	if j.Key != "" {
		plain, err := s.reveal(j.Key)
		if err != nil {
			s.noteJudgeConfigIssue(ctx, "judge_credentials_unavailable", err)
			return judgeSettings{}, false
		}
		j.Key = plain
	} else if !isLoopbackJudgeURL(j.BaseURL) {
		s.noteJudgeConfigIssue(ctx, "judge_key_required", nil)
		return judgeSettings{}, false
	}
	s.clearJudgeConfigIssue()
	j.TimeoutSeconds = effectiveJudgeTimeout(j.TimeoutSeconds)
	return j, true
}

func (s *Server) judgeSettingsView(ctx context.Context, j judgeSettings) (map[string]any, error) {
	verified := false
	health := s.judgeHealthFromSettings(j)
	if j.Key != "" {
		plainKey, err := s.reveal(j.Key)
		if err != nil {
			slog.WarnContext(ctx, "decrypt judge api key failed", "trace", traceOf(ctx), "err", sanitizeReasonError(err))
			if health.Code != "invalid_judge_protocol" {
				health = componentHealth{State: "unknown", Code: "judge_credentials_unavailable", Model: j.Model}
			}
		} else if j.BaseURL != "" && j.Model != "" {
			_, ok, kvErr := s.Store.KV.Get(ctx, judgeVerificationKey(judgeFingerprint(j.Protocol, j.BaseURL, j.Model, plainKey)))
			if kvErr != nil {
				return nil, kvErr
			}
			verified = ok
		}
	} else if j.BaseURL != "" && j.Model != "" {
		_, ok, kvErr := s.Store.KV.Get(ctx, judgeVerificationKey(judgeFingerprint(j.Protocol, j.BaseURL, j.Model, "")))
		if kvErr != nil {
			return nil, kvErr
		}
		verified = ok
	}
	return map[string]any{
		"enabled":         j.Enabled,
		"protocol":        j.Protocol,
		"base_url":        j.BaseURL,
		"model":           j.Model,
		"key_set":         j.Key != "",
		"timeout_seconds": effectiveJudgeTimeout(j.TimeoutSeconds),
		"verified":        verified,
		"health":          health,
	}, nil
}

func validateJudgeTimeout(seconds int) bool {
	return seconds == 0 || (seconds >= judgeMinTimeoutSeconds && seconds <= judgeMaxTimeoutSeconds)
}

func validateJudgeModel(model string, required bool) bool {
	if model == "" {
		return !required
	}
	return len(model) >= 1 && len(model) <= judgeMaxModelLen && !strings.ContainsAny(model, "\r\n")
}

// recordJudgeCall 记录判断模型的调用次数、失败次数及上游报告的 token 用量。
func (s *Server) recordJudgeCall(ctx context.Context, calls int, failed bool, promptTokens, completionTokens int64, usageReported bool) {
	if calls <= 0 {
		return
	}
	loc, tz := s.aiBusinessLocation(ctx)
	dayKey := time.Now().In(loc).Format(time.DateOnly)
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.Store.Lock.Do(recCtx, aiCostGateLockKey, func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		rec, exists, err := loadAIUsageDayTx(ctx, tx, dayKey, tz)
		if err != nil {
			return err
		}
		rec.Judge.Calls += int64(calls)
		if failed {
			rec.Judge.Failures++
		}
		if usageReported {
			rec.Judge.UsageReportedCalls++
			rec.Judge.PromptTokens += max(int64(0), promptTokens)
			rec.Judge.CompletionTokens += max(int64(0), completionTokens)
		}
		if err := saveAIUsageDayTx(ctx, tx, dayKey, rec, exists); err != nil {
			return err
		}
		return tx.Commit()
	}); err != nil {
		slog.WarnContext(ctx, "record judge usage failed", "trace", traceOf(ctx), "day", dayKey, "err", sanitizeReasonError(err))
	}
}

func judgeDiagnosticEvidence(j judgeSettings) map[string]any {
	return map[string]any{
		"enabled":  j.Enabled,
		"protocol": j.Protocol,
		"base_url": judgeBaseURLHost(j.BaseURL),
		"key_set":  j.Key != "",
	}
}

func (s *Server) fillAIProfileRuntimeEvidence(ctx context.Context, revision string, observations map[string]any, ext map[string]string) (map[string]any, error) {
	j, _, err := s.readJudgeSettings(ctx)
	if err != nil {
		return nil, err
	}
	d := s.dshSettings(ctx)
	if j.Model != "" {
		ext["configured_model"] = diagnostic.Text(j.Model)
	}
	ext["configured_dsh_version"] = d.Version
	return map[string]any{
		"revision":     revision,
		"observations": observations,
		"judge":        judgeDiagnosticEvidence(j),
		"dsh": map[string]any{
			"enabled":          d.Enabled,
			"auto_analyze":     d.AutoAnalyze,
			"observed_version": "unknown",
		},
	}, nil
}

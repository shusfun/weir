package center

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// classify 让判断模型判断一个事件；事件文本不含来源地址、账号、令牌或密钥原文。
func (s *Server) classify(ctx context.Context, j judgeSettings, event string) (*Verdict, error) {
	profile, err := s.aiProfile(ctx)
	if err != nil {
		return &Verdict{Model: j.Model, Outcome: "unknown", Category: "unknown", Code: "ai_profile_unavailable"}, err
	}
	cfg := profile.Effective.Observations["security"]
	return s.classifyConfigured(ctx, j, event, cfg, profile.Revision)
}

func (s *Server) classifyConfigured(ctx context.Context, j judgeSettings, event string, cfg observationConfig, revision string) (*Verdict, error) {
	verdict := &Verdict{
		Model:          j.Model,
		ProfileVersion: revision,
		Question:       cfg.Question,
		Threshold:      cfg.Confidence,
		Outcome:        "unknown",
		Category:       "unknown",
	}
	if !cfg.Enabled {
		verdict.Code = "observation_disabled"
		return verdict, nil
	}
	baseURL, err := validateJudgeBaseURL(j.BaseURL)
	if err != nil || j.Model == "" {
		verdict.Code = "judge_unreachable"
		if err == nil {
			err = errors.New("judge model is empty")
		}
		return verdict, err
	}
	criteria := cfg.Criteria
	if len(criteria) == 0 {
		criteria = defaultObservationCriteria("security")
	}
	systemPrompt := buildJudgeSystemPrompt(cfg.Question, criteria)
	userMessage := buildJudgeUserMessage(event, j.Key)
	timeout := time.Duration(effectiveJudgeTimeout(j.TimeoutSeconds)) * time.Second
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s.judgeClientOnce.Do(func() {
		s.judgeClient = newJudgeHTTPClient()
	})
	healthEpoch := s.judgeHealthEpoch()
	res := callJudgeAPI(callCtx, s.judgeClient, judgeClientConfig{
		Protocol:       j.Protocol,
		BaseURL:        baseURL,
		Model:          j.Model,
		APIKey:         j.Key,
		TimeoutSeconds: effectiveJudgeTimeout(j.TimeoutSeconds),
	}, systemPrompt, userMessage)
	verdict.Attempts = res.Attempts
	verdict.LatencyMS = res.LatencyMS
	failed := res.Err != nil
	if failed {
		verdict.Code = res.Code
		if verdict.Code == "" {
			verdict.Code = "judge_unreachable"
		}
	} else {
		verdict.Category, verdict.Outcome, verdict.Code = applyJudgeThreshold(res.Choice, res.Confidence, cfg.Confidence)
		verdict.Confidence = res.Confidence
	}
	slog.InfoContext(ctx, "judge classify", "trace", traceOf(ctx), "code", verdict.Code, "status", res.HTTPStatus, "ms", res.LatencyMS, "attempts", res.Attempts)
	if s.Store != nil {
		if !j.draftTest {
			s.recordJudgeHealth(healthEpoch, !failed, verdict.Code, j.Model, res.LatencyMS)
		}
		if res.Attempts > 0 {
			s.recordJudgeCall(ctx, res.Attempts, failed, res.PromptTokens, res.CompletionTokens, res.UsageReported)
		}
	}
	if failed {
		return verdict, res.Err
	}
	return verdict, nil
}

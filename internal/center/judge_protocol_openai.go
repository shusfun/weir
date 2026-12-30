package center

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type openaiChatJudgeAdapter struct{}

func (openaiChatJudgeAdapter) protocol() judgeProtocol {
	return judgeProtocolOpenAIChat
}

func (openaiChatJudgeAdapter) setAuthHeaders(h http.Header, apiKey string) {
	if apiKey != "" {
		h.Set("Authorization", "Bearer "+apiKey)
	}
}

func (openaiChatJudgeAdapter) endpoint(baseURL, _ string) string {
	return baseURL + "/chat/completions"
}

func (openaiChatJudgeAdapter) requestVariants(cfg judgeClientConfig, systemPrompt, userMessage string) []any {
	msgs := []judgeChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMessage},
	}
	return []any{
		judgeChatRequest{
			Model:          cfg.Model,
			Temperature:    0,
			MaxTokens:      judgeMaxTokens,
			Messages:       msgs,
			ResponseFormat: judgeResponseFormatSchema(),
		},
		judgeChatRequest{
			Model:          cfg.Model,
			Temperature:    0,
			MaxTokens:      judgeMaxTokens,
			Messages:       msgs,
			ResponseFormat: judgeResponseFormatObject(),
		},
	}
}

func (openaiChatJudgeAdapter) parseResponse(body []byte) (judgeParsedOutput, error) {
	var env judgeEnvelope
	if err := decodeJudgeEnvelope(body, &env); err != nil {
		return judgeParsedOutput{}, err
	}
	if len(env.Choices) != 1 {
		return judgeParsedOutput{}, errors.New("invalid choices count")
	}
	ch := env.Choices[0]
	if ch.FinishReason == "length" {
		return judgeParsedOutput{}, errors.New("response truncated")
	}
	content, err := extractBareJSONObject(ch.Message.Content)
	if err != nil {
		return judgeParsedOutput{}, err
	}
	choice, conf, err := validateJudgeAnswer(content)
	if err != nil {
		return judgeParsedOutput{}, err
	}
	var pt, ct int64
	var usageOK bool
	if env.Usage != nil {
		pt, ct, usageOK = normalizeJudgeUsage(env.Usage.PromptTokens, env.Usage.CompletionTokens)
	}
	return judgeParsedOutput{
		choice:           choice,
		confidence:       conf,
		promptTokens:     pt,
		completionTokens: ct,
		usageReported:    usageOK,
	}, nil
}

func (openaiChatJudgeAdapter) initialModelsQuery() url.Values {
	return nil
}

func (openaiChatJudgeAdapter) parseModelsPage(body []byte) ([]judgeModelItem, url.Values, bool, error) {
	return parseOpenAIModelsPage(body)
}

func parseOpenAIModelsPage(body []byte) ([]judgeModelItem, url.Values, bool, error) {
	var env struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := decodeJudgeEnvelope(body, &env); err != nil {
		return nil, nil, false, err
	}
	if env.Data == nil {
		return nil, nil, false, errors.New("missing models data array")
	}
	items := make([]judgeModelItem, 0, len(env.Data))
	for _, m := range env.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			return nil, nil, false, errors.New("empty model id")
		}
		items = append(items, judgeModelItem{ID: id})
	}
	return items, nil, false, nil
}

package center

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

const (
	judgeAnthropicVersion  = "2023-06-01"
	judgeAnthropicToolName = "submit_judgment"
	judgeAnthropicPageSize = "1000"
)

type judgeAnthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type judgeAnthropicToolChoice struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type judgeAnthropicRequest struct {
	Model       string                   `json:"model"`
	MaxTokens   int                      `json:"max_tokens"`
	Temperature float64                  `json:"temperature"`
	System      string                   `json:"system"`
	Messages    []judgeChatMessage       `json:"messages"`
	Tools       []judgeAnthropicTool     `json:"tools"`
	ToolChoice  judgeAnthropicToolChoice `json:"tool_choice"`
}

type judgeAnthropicEnvelope struct {
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type  string          `json:"type"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	Usage *struct {
		InputTokens  *int64 `json:"input_tokens"`
		OutputTokens *int64 `json:"output_tokens"`
	} `json:"usage"`
}

type anthropicJudgeAdapter struct{}

func (anthropicJudgeAdapter) protocol() judgeProtocol {
	return judgeProtocolAnthropic
}

func (anthropicJudgeAdapter) setAuthHeaders(h http.Header, apiKey string) {
	h.Set("anthropic-version", judgeAnthropicVersion)
	if apiKey != "" {
		h.Set("x-api-key", apiKey)
	}
}

func (anthropicJudgeAdapter) endpoint(baseURL, _ string) string {
	return baseURL + "/messages"
}

func (anthropicJudgeAdapter) requestVariants(cfg judgeClientConfig, systemPrompt, userMessage string) []any {
	return []any{
		judgeAnthropicRequest{
			Model:       cfg.Model,
			MaxTokens:   judgeMaxTokens,
			Temperature: 0,
			System:      systemPrompt,
			Messages:    []judgeChatMessage{{Role: "user", Content: userMessage}},
			Tools: []judgeAnthropicTool{
				{
					Name:        judgeAnthropicToolName,
					Description: "Submit the structured judgment verdict.",
					InputSchema: judgeJSONSchema(),
				},
			},
			ToolChoice: judgeAnthropicToolChoice{
				Type: "tool",
				Name: judgeAnthropicToolName,
			},
		},
	}
}

func (anthropicJudgeAdapter) parseResponse(body []byte) (judgeParsedOutput, error) {
	var env judgeAnthropicEnvelope
	if err := decodeJudgeEnvelope(body, &env); err != nil {
		return judgeParsedOutput{}, err
	}
	if env.StopReason == "max_tokens" {
		return judgeParsedOutput{}, errors.New("response truncated")
	}
	var matched []json.RawMessage
	for _, block := range env.Content {
		if block.Type == "tool_use" && block.Name == judgeAnthropicToolName {
			matched = append(matched, block.Input)
		}
	}
	if len(matched) != 1 {
		return judgeParsedOutput{}, errors.New("invalid tool_use count")
	}
	content, err := extractBareJSONObject(string(matched[0]))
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
		pt, ct, usageOK = normalizeJudgeUsage(env.Usage.InputTokens, env.Usage.OutputTokens)
	}
	return judgeParsedOutput{
		choice:           choice,
		confidence:       conf,
		promptTokens:     pt,
		completionTokens: ct,
		usageReported:    usageOK,
	}, nil
}

func (anthropicJudgeAdapter) initialModelsQuery() url.Values {
	return url.Values{"limit": {judgeAnthropicPageSize}}
}

func (anthropicJudgeAdapter) parseModelsPage(body []byte) ([]judgeModelItem, url.Values, bool, error) {
	var env struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
		HasMore bool   `json:"has_more"`
		LastID  string `json:"last_id"`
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
		items = append(items, judgeModelItem{
			ID:   id,
			Name: strings.TrimSpace(m.DisplayName),
		})
	}
	if !env.HasMore {
		return items, nil, false, nil
	}
	lastID := strings.TrimSpace(env.LastID)
	if lastID == "" {
		return nil, nil, false, errors.New("missing last_id for pagination")
	}
	return items, url.Values{
		"limit":    {judgeAnthropicPageSize},
		"after_id": {lastID},
	}, true, nil
}

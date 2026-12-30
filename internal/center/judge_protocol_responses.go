package center

import (
	"errors"
	"net/http"
	"net/url"
)

type judgeResponsesRequest struct {
	Model           string                `json:"model"`
	Instructions    string                `json:"instructions"`
	Input           string                `json:"input"`
	Temperature     float64               `json:"temperature"`
	MaxOutputTokens int                   `json:"max_output_tokens"`
	Text            judgeResponsesTextCfg `json:"text"`
}

type judgeResponsesTextCfg struct {
	Format map[string]any `json:"format"`
}

type judgeResponsesEnvelope struct {
	Status string `json:"status"`
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Usage *struct {
		InputTokens  *int64 `json:"input_tokens"`
		OutputTokens *int64 `json:"output_tokens"`
	} `json:"usage"`
}

type openaiResponsesJudgeAdapter struct{}

func (openaiResponsesJudgeAdapter) protocol() judgeProtocol {
	return judgeProtocolOpenAIResponses
}

func (openaiResponsesJudgeAdapter) setAuthHeaders(h http.Header, apiKey string) {
	if apiKey != "" {
		h.Set("Authorization", "Bearer "+apiKey)
	}
}

func (openaiResponsesJudgeAdapter) endpoint(baseURL, _ string) string {
	return baseURL + "/responses"
}

func (openaiResponsesJudgeAdapter) requestVariants(cfg judgeClientConfig, systemPrompt, userMessage string) []any {
	return []any{
		judgeResponsesRequest{
			Model:           cfg.Model,
			Instructions:    systemPrompt,
			Input:           userMessage,
			Temperature:     0,
			MaxOutputTokens: judgeMaxTokens,
			Text: judgeResponsesTextCfg{
				Format: map[string]any{
					"type":   "json_schema",
					"name":   judgeSchemaName,
					"strict": true,
					"schema": judgeJSONSchema(),
				},
			},
		},
		judgeResponsesRequest{
			Model:           cfg.Model,
			Instructions:    systemPrompt,
			Input:           userMessage,
			Temperature:     0,
			MaxOutputTokens: judgeMaxTokens,
			Text: judgeResponsesTextCfg{
				Format: judgeResponseFormatObject(),
			},
		},
	}
}

func (openaiResponsesJudgeAdapter) parseResponse(body []byte) (judgeParsedOutput, error) {
	var env judgeResponsesEnvelope
	if err := decodeJudgeEnvelope(body, &env); err != nil {
		return judgeParsedOutput{}, err
	}
	if env.Status == "incomplete" {
		return judgeParsedOutput{}, errors.New("response truncated")
	}
	var texts []string
	for _, out := range env.Output {
		if out.Type != "message" {
			continue
		}
		for _, item := range out.Content {
			if item.Type == "output_text" {
				texts = append(texts, item.Text)
			}
		}
	}
	if len(texts) != 1 {
		return judgeParsedOutput{}, errors.New("invalid output_text count")
	}
	content, err := extractBareJSONObject(texts[0])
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

func (openaiResponsesJudgeAdapter) initialModelsQuery() url.Values {
	return nil
}

func (openaiResponsesJudgeAdapter) parseModelsPage(body []byte) ([]judgeModelItem, url.Values, bool, error) {
	return parseOpenAIModelsPage(body)
}

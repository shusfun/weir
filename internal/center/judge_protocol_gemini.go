package center

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

const (
	// Gemini 2.5 等思考模型会把思考 token 计入输出上限，留足余量避免判决 JSON 被截断。
	judgeGeminiMaxOutputTokens = 1024
	judgeGeminiPageSize        = "1000"
)

type judgeGeminiPart struct {
	Text string `json:"text"`
}

type judgeGeminiContent struct {
	Role  string            `json:"role,omitempty"`
	Parts []judgeGeminiPart `json:"parts"`
}

type judgeGeminiRequest struct {
	SystemInstruction judgeGeminiContent   `json:"systemInstruction"`
	Contents          []judgeGeminiContent `json:"contents"`
	GenerationConfig  map[string]any       `json:"generationConfig"`
}

type judgeGeminiEnvelope struct {
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      struct {
			Parts []judgeGeminiPart `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     *int64 `json:"promptTokenCount"`
		CandidatesTokenCount *int64 `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}

type geminiJudgeAdapter struct{}

func (geminiJudgeAdapter) protocol() judgeProtocol {
	return judgeProtocolGemini
}

func (geminiJudgeAdapter) setAuthHeaders(h http.Header, apiKey string) {
	if apiKey != "" {
		h.Set("x-goog-api-key", apiKey)
	}
}

func (geminiJudgeAdapter) endpoint(baseURL, model string) string {
	name := strings.TrimPrefix(strings.TrimSpace(model), "models/")
	return baseURL + "/models/" + url.PathEscape(name) + ":generateContent"
}

func geminiResponseSchema() (map[string]any, error) {
	return buildGeminiResponseSchema(judgeJSONSchema())
}

func buildGeminiResponseSchema(src map[string]any) (map[string]any, error) {
	rootType, ok := src["type"].(string)
	if !ok || rootType == "" {
		return nil, errors.New("judge schema missing root type")
	}
	srcProps, ok := src["properties"].(map[string]any)
	if !ok {
		return nil, errors.New("judge schema missing properties")
	}
	choiceProp, ok := srcProps["choice"].(map[string]any)
	if !ok {
		return nil, errors.New("judge schema missing choice property")
	}
	choiceType, ok := choiceProp["type"].(string)
	if !ok || choiceType == "" {
		return nil, errors.New("judge schema missing choice type")
	}
	confProp, ok := srcProps["confidence"].(map[string]any)
	if !ok {
		return nil, errors.New("judge schema missing confidence property")
	}
	confType, ok := confProp["type"].(string)
	if !ok || confType == "" {
		return nil, errors.New("judge schema missing confidence type")
	}
	confidenceSchema := map[string]any{
		"type": strings.ToUpper(confType),
	}
	// Gemini generateContent responseSchema 支持数值 minimum/maximum；解析侧 validateJudgeAnswer 仍做越界兜底。
	if minVal, ok := confProp["minimum"]; ok {
		confidenceSchema["minimum"] = minVal
	}
	if maxVal, ok := confProp["maximum"]; ok {
		confidenceSchema["maximum"] = maxVal
	}
	return map[string]any{
		"type": strings.ToUpper(rootType),
		"properties": map[string]any{
			"choice": map[string]any{
				"type": strings.ToUpper(choiceType),
				"enum": choiceProp["enum"],
			},
			"confidence": confidenceSchema,
		},
		"required": src["required"],
	}, nil
}

func (geminiJudgeAdapter) requestVariants(cfg judgeClientConfig, systemPrompt, userMessage string) []any {
	genCfg := map[string]any{
		"temperature":      0,
		"maxOutputTokens":  judgeGeminiMaxOutputTokens,
		"responseMimeType": "application/json",
	}
	schema, err := geminiResponseSchema()
	if err != nil {
		// 不降级为无 schema 请求：返回空变体，由 callJudgeAPI 按 invalid_response 失败。
		slog.Error("build gemini response schema failed", "stage", "gemini_response_schema", "err", redact(err.Error()))
		return nil
	}
	genCfg["responseSchema"] = schema
	return []any{
		judgeGeminiRequest{
			SystemInstruction: judgeGeminiContent{
				Parts: []judgeGeminiPart{{Text: systemPrompt}},
			},
			Contents: []judgeGeminiContent{
				{
					Role:  "user",
					Parts: []judgeGeminiPart{{Text: userMessage}},
				},
			},
			GenerationConfig: genCfg,
		},
	}
}

func (geminiJudgeAdapter) parseResponse(body []byte) (judgeParsedOutput, error) {
	var env judgeGeminiEnvelope
	if err := decodeJudgeEnvelope(body, &env); err != nil {
		return judgeParsedOutput{}, err
	}
	if len(env.Candidates) != 1 {
		return judgeParsedOutput{}, errors.New("invalid candidates count")
	}
	cand := env.Candidates[0]
	if cand.FinishReason == "MAX_TOKENS" {
		return judgeParsedOutput{}, errors.New("response truncated")
	}
	var b strings.Builder
	for _, part := range cand.Content.Parts {
		b.WriteString(part.Text)
	}
	content, err := extractBareJSONObject(b.String())
	if err != nil {
		return judgeParsedOutput{}, err
	}
	choice, conf, err := validateJudgeAnswer(content)
	if err != nil {
		return judgeParsedOutput{}, err
	}
	var pt, ct int64
	var usageOK bool
	if env.UsageMetadata != nil {
		pt, ct, usageOK = normalizeJudgeUsage(env.UsageMetadata.PromptTokenCount, env.UsageMetadata.CandidatesTokenCount)
	}
	return judgeParsedOutput{
		choice:           choice,
		confidence:       conf,
		promptTokens:     pt,
		completionTokens: ct,
		usageReported:    usageOK,
	}, nil
}

func (geminiJudgeAdapter) initialModelsQuery() url.Values {
	return url.Values{"pageSize": {judgeGeminiPageSize}}
}

func (geminiJudgeAdapter) parseModelsPage(body []byte) ([]judgeModelItem, url.Values, bool, error) {
	var env struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := decodeJudgeEnvelope(body, &env); err != nil {
		return nil, nil, false, err
	}
	if env.Models == nil {
		return nil, nil, false, errors.New("missing models array")
	}
	items := make([]judgeModelItem, 0, len(env.Models))
	for _, m := range env.Models {
		if !slices.Contains(m.SupportedGenerationMethods, "generateContent") {
			continue
		}
		id := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
		if id == "" {
			return nil, nil, false, errors.New("empty model id")
		}
		items = append(items, judgeModelItem{
			ID:   id,
			Name: strings.TrimSpace(m.DisplayName),
		})
	}
	next := strings.TrimSpace(env.NextPageToken)
	if next == "" {
		return items, nil, false, nil
	}
	return items, url.Values{
		"pageSize":  {judgeGeminiPageSize},
		"pageToken": {next},
	}, true, nil
}

package center

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

type judgeProtocol string

const (
	judgeProtocolOpenAIChat      judgeProtocol = "openai_chat"
	judgeProtocolOpenAIResponses judgeProtocol = "openai_responses"
	judgeProtocolAnthropic       judgeProtocol = "anthropic"
	judgeProtocolGemini          judgeProtocol = "gemini"
)

// judgeProtocols 是有序全集；前端 apps/console/src/features/ai/judge-protocol.ts 的 JUDGE_PROTOCOLS 由同步测试逐项比对。
var judgeProtocols = []judgeProtocol{judgeProtocolOpenAIChat, judgeProtocolOpenAIResponses, judgeProtocolAnthropic, judgeProtocolGemini}

// judgeChoices 是三选一判决枚举的唯一真源，四个协议适配器的 schema 与响应校验均从它派生。
var judgeChoices = []string{"normal", "suspicious", "unknown"}

const judgeSchemaName = "weir_judgment"

func parseJudgeProtocol(raw string) (judgeProtocol, bool) {
	switch judgeProtocol(raw) {
	case judgeProtocolOpenAIChat, judgeProtocolOpenAIResponses, judgeProtocolAnthropic, judgeProtocolGemini:
		return judgeProtocol(raw), true
	default:
		return "", false
	}
}

// judgeJSONSchema 定义三选一判决 JSON Schema 的唯一真源。
func judgeJSONSchema() map[string]any {
	choices := make([]string, len(judgeChoices))
	copy(choices, judgeChoices)
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"choice", "confidence"},
		"properties": map[string]any{
			"choice": map[string]any{
				"type": "string",
				"enum": choices,
			},
			"confidence": map[string]any{
				"type":    "number",
				"minimum": 0,
				"maximum": 1,
			},
		},
	}
}

type judgeParsedOutput struct {
	choice           string
	confidence       float64
	promptTokens     int64
	completionTokens int64
	usageReported    bool
}

type judgeModelItem struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type judgeModelsResponse struct {
	Models    []judgeModelItem `json:"models"`
	Truncated bool             `json:"truncated,omitempty"`
}

type judgeProtocolAdapter interface {
	protocol() judgeProtocol
	setAuthHeaders(h http.Header, apiKey string)
	endpoint(baseURL, model string) string
	requestVariants(cfg judgeClientConfig, systemPrompt, userMessage string) []any
	parseResponse(body []byte) (judgeParsedOutput, error)
	initialModelsQuery() url.Values
	parseModelsPage(body []byte) (items []judgeModelItem, nextQuery url.Values, hasMore bool, err error)
}

func judgeAdapterFor(raw string) (judgeProtocolAdapter, error) {
	proto, ok := parseJudgeProtocol(raw)
	if !ok {
		return nil, errors.New("invalid judge protocol")
	}
	switch proto {
	case judgeProtocolOpenAIChat:
		return openaiChatJudgeAdapter{}, nil
	case judgeProtocolOpenAIResponses:
		return openaiResponsesJudgeAdapter{}, nil
	case judgeProtocolAnthropic:
		return anthropicJudgeAdapter{}, nil
	case judgeProtocolGemini:
		return geminiJudgeAdapter{}, nil
	default:
		return nil, fmt.Errorf("unsupported judge protocol: %s", proto)
	}
}

func extractBareJSONObject(raw string) ([]byte, error) {
	content := strings.TrimSpace(raw)
	if content == "" || content[0] != '{' || content[len(content)-1] != '}' {
		return nil, errors.New("content is not a bare JSON object")
	}
	return []byte(content), nil
}

func validateJudgeAnswer(content []byte) (string, float64, error) {
	var ans judgeAnswer
	if err := contracts.DecodeStrict(content, &ans, judgeMaxResponseBytes); err != nil {
		return "", 0, fmt.Errorf("invalid judgment JSON: %w", err)
	}
	if ans.Choice == nil || ans.Confidence == nil {
		return "", 0, errors.New("missing judgment fields")
	}
	if !slices.Contains(judgeChoices, *ans.Choice) {
		return "", 0, errors.New("invalid choice")
	}
	c := *ans.Confidence
	if math.IsNaN(c) || math.IsInf(c, 0) || c < 0 || c > 1 {
		return "", 0, errors.New("invalid confidence")
	}
	return *ans.Choice, c, nil
}

func normalizeJudgeUsage(prompt, completion *int64) (int64, int64, bool) {
	var pt, ct int64
	var reported bool
	if prompt != nil && *prompt >= 0 {
		pt = *prompt
		reported = true
	}
	if completion != nil && *completion >= 0 {
		ct = *completion
		reported = true
	}
	if !reported {
		return 0, 0, false
	}
	return pt, ct, true
}

func decodeJudgeEnvelope(body []byte, dst any) error {
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("invalid response envelope: %w", err)
	}
	return nil
}

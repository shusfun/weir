package center

import (
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
)

func jsonText(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil { // json-err-tolerated: display/log JSON formatter returns explicit <unknown:encode_failed> marker
		slog.Warn("encode json text failed", "err", sanitizeReasonError(err))
		return "<unknown:encode_failed>"
	}
	return string(b)
}

// argShape 是写进日志的参数概况：只记每个参数的类型（编号传成字符串这类问题一眼能看出来），
// 草稿只记各步的能力名；不记参数值，避免把邮箱、名称或模型误填的机密写进日志。
func argShape(raw json.RawMessage) string {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil { // json-err-tolerated: log-only argument shape formatter returns explicit parse error label
		slog.Warn("decode mcp arg shape failed", "err", sanitizeReasonError(err))
		return "(不是 JSON 对象)"
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		switch v := args[k].(type) {
		case []any:
			if k == "steps" {
				var actions []string
				for _, st := range v {
					m, _ := st.(map[string]any)
					a, _ := m["action"].(string)
					actions = append(actions, a)
				}
				parts = append(parts, "steps:["+strings.Join(actions, ",")+"]")
				continue
			}
			parts = append(parts, k+":array")
		case float64:
			parts = append(parts, k+":number")
		case string:
			parts = append(parts, k+":string")
		case bool:
			parts = append(parts, k+":bool")
		case nil:
			parts = append(parts, k+":null")
		default:
			parts = append(parts, k+":object")
		}
	}
	return strings.Join(parts, " ")
}

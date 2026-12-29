package center

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
)

// subContentDigest 是订阅内容的规范摘要：只覆盖会改变客户端配置的输入（节点链接与凭据、名称、分组与规则、授权与资产、品牌导入名、刷新间隔），
// 排除健康、速率、名次这类观测字段。同一份资产两次计算必须相同。
func subContentDigest(target string, body []byte) string {
	normalized := body
	if target == "weir" {
		normalized = canonicalWeirBody(body)
	}
	sum := sha256.Sum256(normalized)
	return hex.EncodeToString(sum[:])
}

func canonicalWeirBody(body []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil { // json-err-tolerated: digest falls back to raw body bytes when body is not JSON
		slog.Warn("decode weir subscription body for digest failed", "err", sanitizeReasonError(err))
		return body
	}
	if rawNodes, ok := doc["nodes"].([]any); ok {
		for _, item := range rawNodes {
			if node, ok := item.(map[string]any); ok {
				delete(node, "rank")
				delete(node, "health")
				delete(node, "rate_bps")
				delete(node, "rate_minutes")
				delete(node, "rate_from")
			}
		}
	}
	out, err := json.Marshal(doc)
	if err != nil { // json-err-tolerated: digest falls back to raw body bytes when canonical re-encode fails
		slog.Warn("encode canonical weir subscription body for digest failed", "err", sanitizeReasonError(err))
		return body
	}
	return out
}

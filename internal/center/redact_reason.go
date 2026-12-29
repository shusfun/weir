package center

import "strings"

// sanitizeReasonError 复用 requestLog 所用的 redact 与 redactText 脱敏，并截断到 240 个字符，
// 避免数据库密码、凭据、URL 参数、UUID 等原文写入运行记录、运维记录、审计或 HTTP 响应。
func sanitizeReasonError(err error) string {
	if err == nil {
		return ""
	}
	return sanitizeReasonText(err.Error())
}

// sanitizeReasonText 对纯文本原因执行与 sanitizeReasonError 相同的脱敏与截断规则。
func sanitizeReasonText(raw string) string {
	msg := strings.TrimSpace(redactText(redact(raw)))
	if msg == "" {
		return ""
	}
	return clipRunes(msg, 240)
}

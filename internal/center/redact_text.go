package center

import (
	"net/url"
	"regexp"
	"strings"
)

// 外部文本里夹带凭据的统一脱敏。

func buildSecretKeyPattern() string {
	// 单一词表：裸词或 _ / - 分隔时大小写不敏感；无分隔符的 camelCase 前缀要求关键字首字母大写，
	// 避免误伤 bypass、BYPASS、compass、oauth 等普通词。
	words := []string{
		`password`, `passwd`, `pass`, `token`, `secret`,
		`private[_-]?key`, `api[_-]?key`, `psk`, `uuid`, `auth`,
	}
	camelAny := make([]string, len(words))
	camelTitle := make([]string, len(words))
	for i, w := range words {
		camelAny[i] = strings.ToUpper(w[:1]) + `(?i:` + w[1:] + `)`
		t := strings.ToUpper(w[:1]) + w[1:]
		if base, ok := strings.CutSuffix(t, `[_-]?key`); ok {
			t = base + `[_-]?[Kk]ey`
		}
		camelTitle[i] = t
	}
	const prefix = `(?:[A-Za-z0-9]+[_-])*`
	return `(?:` + prefix + `(?:(?i:` + strings.Join(words, "|") + `)` +
		`|[A-Za-z0-9]*[a-z0-9](?:` + strings.Join(camelAny, "|") + `)` +
		`|[A-Za-z0-9]*[A-Z](?:` + strings.Join(camelTitle, "|") + `)))`
}

// 字段名识别不到的机密：日志、错误、外部文本里夹带的凭据。凭据 UUID 只用作节点密码，对象编号都是整数或十六进制，不会误伤。
var (
	secretKeyPattern = buildSecretKeyPattern()
	secretValuePart  = `("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;&"'}\]]+)`
	secretPEM        = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)
	secretUUID       = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	secretLink       = regexp.MustCompile(`(?i)\b(vless|vmess|trojan|ss|ssr|hysteria2|hy2|tuic|socks5?|https?|anytls|wireguard|wg)://[^\s"'<>]+`)
	secretBearer     = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=:-]+`)
	secretJSONPair   = regexp.MustCompile(`("` + secretKeyPattern + `"\s*:\s*)` + secretValuePart)
	secretPair       = regexp.MustCompile(`\b(` + secretKeyPattern + `\s*[=:]\s*)` + secretValuePart)
	secretSubID      = regexp.MustCompile(`/sub/[A-Za-z0-9_-]{16,}`)
)

func replaceSecretValue(re *regexp.Regexp, s string) string {
	return re.ReplaceAllStringFunc(s, func(match string) string {
		parts := re.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		prefix, val := parts[1], parts[2]
		switch {
		case len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"':
			return prefix + `"<redacted>"`
		case len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'':
			return prefix + `'<redacted>'`
		default:
			return prefix + `<redacted>`
		}
	})
}

func redactText(s string) string {
	if s == "" {
		return s
	}
	s = secretPEM.ReplaceAllString(s, "<redacted>")
	s = secretLink.ReplaceAllStringFunc(s, maskURL)
	s = secretSubID.ReplaceAllString(s, "/sub/<redacted>")
	s = secretBearer.ReplaceAllString(s, "Bearer <redacted>")
	s = replaceSecretValue(secretJSONPair, s)
	s = replaceSecretValue(secretPair, s)
	return secretUUID.ReplaceAllString(s, "<redacted>")
}

// maskURL 只留协议与主机（订阅地址的路径和查询里常带令牌，节点链接的用户名就是密码）。
func maskURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Hostname() == "" || !strings.Contains(u.Hostname(), ".") && !strings.Contains(u.Hostname(), ":") {
		return "<redacted>"
	}
	return u.Scheme + "://" + u.Hostname() + "/<redacted>"
}

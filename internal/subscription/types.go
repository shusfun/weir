package subscription

import (
	"encoding/base64"
	"strings"
)

const (
	// MaxBodyBytes bounds upstream subscription payloads and imported inventories.
	MaxBodyBytes = 2 << 20
	// UserAgent is the default HTTP User-Agent sent when fetching subscription URLs.
	UserAgent = "Weir outbound-subscription/1.0"
)

// ParsedLink holds a normalized node extracted from a share URI.
type ParsedLink struct {
	// Provenance fields stay internal and never participate in endpoint credentials.
	OriginalName string
	SourceGroup  string
	SourceName   string
	Identity     string
	Remark       string
	Protocol     string
	Address      string
	Port         int
	Username     string
	Password     string
	RawLink      string
	SettingsJSON string
}

// SkippedLink reports a single URI that could not be parsed.
type SkippedLink struct {
	Raw      string `json:"raw"`
	Reason   string `json:"reason"`
	Protocol string `json:"protocol,omitempty"`
}

// ParseResult pairs successfully parsed nodes with skipped entries.
type ParseResult struct {
	Nodes   []ParsedLink  `json:"nodes"`
	Skipped []SkippedLink `json:"skipped"`
}

// ShadowTLSSettings describes a SIP003 ShadowTLS v3 wrapper in front of Shadowsocks.
type ShadowTLSSettings struct {
	Host     string `json:"host"`
	Password string `json:"password"`
	Version  int    `json:"version"`
}

// Settings carries protocol-specific transport, TLS, and plugin options serialized into SettingsJSON.
type Settings struct {
	SSR               *SSRSettings       `json:"ssr,omitempty"`
	Snell             *SnellSettings     `json:"snell,omitempty"`
	WireGuard         *WireGuardSettings `json:"wireguard,omitempty"`
	Security          string             `json:"security,omitempty"`
	Network           string             `json:"network,omitempty"`
	TLS               bool               `json:"tls,omitempty"`
	Reality           bool               `json:"reality,omitempty"`
	SNI               string             `json:"sni,omitempty"`
	Host              string             `json:"host,omitempty"`
	Path              string             `json:"path,omitempty"`
	Flow              string             `json:"flow,omitempty"`
	Fingerprint       string             `json:"fp,omitempty"`
	PublicKey         string             `json:"pbk,omitempty"`
	ShortID           string             `json:"sid,omitempty"`
	ALPN              []string           `json:"alpn,omitempty"`
	Method            string             `json:"method,omitempty"`
	ServiceName       string             `json:"service_name,omitempty"`
	Mode              string             `json:"mode,omitempty"`
	UserAgent         string             `json:"user_agent,omitempty"`
	XPaddingBytes     string             `json:"x_padding_bytes,omitempty"`
	XPaddingObfsMode  *bool              `json:"x_padding_obfs_mode,omitempty"`
	XPaddingKey       string             `json:"x_padding_key,omitempty"`
	XPaddingHeader    string             `json:"x_padding_header,omitempty"`
	XPaddingPlacement string             `json:"x_padding_placement,omitempty"`
	AllowInsecure     bool               `json:"allow_insecure,omitempty"`
	VmessUnsupported  bool               `json:"vmess_unsupported,omitempty"`
	UnsupportedFields []string           `json:"unsupported_fields,omitempty"`
	Obfs              string             `json:"obfs,omitempty"`
	ObfsPassword      string             `json:"obfs_password,omitempty"`
	CongestionControl string             `json:"congestion_control,omitempty"`
	ZeroRTT           bool               `json:"zero_rtt,omitempty"`
	SPKI              string             `json:"spki,omitempty"`
	CertificatePin    string             `json:"certificate_pin,omitempty"`
	ShadowTLS         *ShadowTLSSettings `json:"shadowtls,omitempty"`
}

// DecodeBody extracts non-comment URI lines from a raw or base64-encoded subscription payload.
func DecodeBody(body []byte) []string {
	content := strings.TrimSpace(string(body))
	if content == "" {
		return nil
	}
	if decoded, ok := tryDecodeBase64(content); ok {
		content = strings.TrimSpace(decoded)
	}
	rawLines := strings.FieldsFunc(content, func(r rune) bool {
		return r == '\r' || r == '\n'
	})
	uriLines := make([]string, 0, len(rawLines))
	for i := range rawLines {
		trimmed := strings.TrimSpace(rawLines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(trimmed, "://") {
			uriLines = append(uriLines, trimmed)
		}
	}
	return uriLines
}

func tryDecodeBase64(input string) (string, bool) {
	compact := stripASCIIWhitespace(strings.TrimSpace(input))
	if compact == "" {
		return "", false
	}
	unpadded := strings.TrimRight(compact, "=")
	padded := compact
	if rem := len(compact) % 4; rem != 0 {
		padded += strings.Repeat("=", 4-rem)
	}
	decoders := []struct {
		enc   *base64.Encoding
		value string
	}{
		{base64.StdEncoding, padded},
		{base64.RawURLEncoding, unpadded},
		{base64.RawStdEncoding, unpadded},
	}
	for _, attempt := range decoders {
		if raw, err := attempt.enc.DecodeString(attempt.value); err == nil {
			return string(raw), true
		}
	}
	return "", false
}

func stripASCIIWhitespace(s string) string {
	if !strings.ContainsAny(s, " \t\r\n") {
		return s
	}
	var buf strings.Builder
	buf.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
		default:
			buf.WriteByte(s[i])
		}
	}
	return buf.String()
}

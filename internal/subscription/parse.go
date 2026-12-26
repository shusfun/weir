package subscription

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

var (
	queryAliasGroups = [][]string{
		{"security", "tls"},
		{"type", "network"},
		{"sni", "servername", "serverName", "peer"},
		{"fp", "fingerprint"},
		{"pbk", "publicKey"},
		{"sid", "shortId"},
		{"serviceName", "service_name"},
		{"obfs-password", "obfs_password"},
		{"allowInsecure", "allow_insecure", "skip-cert-verify", "insecure"},
	}

	queryBoolKeys = []string{
		"allowInsecure",
		"allow_insecure",
		"skip-cert-verify",
		"insecure",
		"zero_rtt_handshake",
		"xPaddingObfsMode",
	}

	xhttpOnlyKeys = []string{
		"mode",
		"xPaddingBytes",
		"xPaddingObfsMode",
		"xPaddingKey",
		"xPaddingHeader",
		"xPaddingPlacement",
	}

	recognizedQueryKeys = map[string]struct{}{
		"security": {}, "tls": {}, "type": {}, "network": {},
		"sni": {}, "servername": {}, "serverName": {}, "peer": {},
		"host": {}, "path": {}, "flow": {},
		"fp": {}, "fingerprint": {}, "pbk": {}, "publicKey": {},
		"sid": {}, "shortId": {}, "serviceName": {}, "service_name": {},
		"mode": {}, "User-Agent": {},
		"xPaddingBytes": {}, "xPaddingObfsMode": {}, "xPaddingKey": {},
		"xPaddingHeader": {}, "xPaddingPlacement": {},
		"allowInsecure": {}, "allow_insecure": {}, "skip-cert-verify": {}, "insecure": {},
		"alpn": {}, "obfs": {}, "obfs-password": {}, "obfs_password": {},
		"congestion_control": {}, "zero_rtt_handshake": {},
		"spki": {}, "pinSHA256": {},
	}
)

// ParseBody decodes a subscription payload and returns the successfully parsed nodes.
func ParseBody(body []byte) ([]ParsedLink, error) {
	parsed, err := ParseLinks(DecodeBody(body))
	if err != nil {
		return nil, err
	}
	return parsed.Nodes, nil
}

// ParseLinks parses each share URI, collecting failures into Skipped.
// It returns an error when the input is non-empty and no URI can be parsed.
func ParseLinks(links []string) (ParseResult, error) {
	out := ParseResult{Nodes: make([]ParsedLink, 0, len(links))}
	for _, raw := range links {
		node, err := ParseLink(raw)
		if err != nil {
			out.Skipped = append(out.Skipped, SkippedLink{
				Raw:      raw,
				Reason:   err.Error(),
				Protocol: extractScheme(raw),
			})
			continue
		}
		out.Nodes = append(out.Nodes, node)
	}
	if len(out.Nodes) == 0 && len(links) > 0 {
		return out, errors.New("no supported subscription links found")
	}
	return out, nil
}

// ParseLink dispatches a single share URI to its protocol parser.
func ParseLink(raw string) (ParsedLink, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedLink{}, errors.New("empty link")
	}
	scheme := extractScheme(trimmed)
	switch scheme {
	case "vless", "trojan", "tuic", "anytls":
		return parseGenericURI(trimmed, scheme)
	case "hysteria2", "hy2":
		return parseGenericURI(trimmed, "hysteria2")
	case "http", "https":
		return parseGenericURI(trimmed, "http")
	case "socks5", "socks", "socks5-tls":
		return parseGenericURI(trimmed, "socks5")
	case "ss":
		return parseShadowsocksURI(trimmed)
	case "ssr":
		return parseSSRLink(trimmed)
	case "vmess":
		return parseVMessLink(trimmed)
	case "snell", "wireguard":
		return parseExtendedLink(trimmed, scheme)
	default:
		return ParsedLink{}, errors.New("unsupported link")
	}
}

func parseShareURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse share url: %w", err)
	}
	return parsed, nil
}

func extractScheme(raw string) string {
	trimmed := strings.TrimSpace(raw)
	scheme, _, found := strings.Cut(trimmed, "://")
	if !found || scheme == "" {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(scheme))
}

func parseGenericURI(raw, protocol string) (ParsedLink, error) {
	u, err := parseShareURL(raw)
	if err != nil {
		return ParsedLink{}, err
	}
	host := strings.TrimSpace(u.Hostname())
	portText := u.Port()
	port, _ := strconv.Atoi(portText)
	if port == 0 && portText == "" && protocol == "http" {
		if strings.EqualFold(u.Scheme, "https") {
			port = 443
		} else {
			port = 80
		}
	}
	if host == "" || port <= 0 || port > 65535 {
		return ParsedLink{}, errors.New("invalid endpoint")
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ParsedLink{}, errors.New("invalid query encoding")
	}
	cfg, err := settingsFromQuery(params, host)
	if err != nil {
		return ParsedLink{}, err
	}
	if u.Path != "" && u.Path != "/" {
		cfg.UnsupportedFields = append(cfg.UnsupportedFields, "uri_path")
	}

	user, pass := applyProtocolCredentialsAndTLS(protocol, u, &cfg)
	if requiresCredentials(protocol, user, pass) {
		return ParsedLink{}, errors.New("missing credentials")
	}
	// Avoid populating SNI with IP literals so TLS clients do not send invalid server_name extensions.
	if cfg.TLS && cfg.SNI == "" && net.ParseIP(host) == nil {
		cfg.SNI = host
	}

	encoded, err := json.Marshal(cfg)
	if err != nil {
		return ParsedLink{}, fmt.Errorf("encode settings: %w", err)
	}
	node := ParsedLink{
		Remark:       strings.TrimSpace(u.Fragment),
		Protocol:     protocol,
		Address:      host,
		Port:         port,
		Username:     user,
		Password:     pass,
		RawLink:      raw,
		SettingsJSON: string(encoded),
	}
	node.Identity = StableIdentity(raw, node)
	return node, nil
}

func applyProtocolCredentialsAndTLS(protocol string, u *url.URL, cfg *Settings) (user, pass string) {
	switch protocol {
	case "vless":
		user = strings.TrimSpace(u.User.Username())
	case "trojan":
		if cfg.Security == "" {
			cfg.Security = "tls"
			cfg.TLS = true
		}
		pass, _ = u.User.Password()
		if pass == "" {
			pass = u.User.Username()
		}
	case "hysteria2", "anytls":
		pass = userInfoString(u.User)
		cfg.Security = "tls"
		cfg.TLS = true
	case "tuic":
		user = u.User.Username()
		pass, _ = u.User.Password()
		cfg.Security = "tls"
		cfg.TLS = true
	case "http", "socks5":
		user = u.User.Username()
		pass, _ = u.User.Password()
		if strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "socks5-tls") {
			cfg.Security = "tls"
			cfg.TLS = true
		}
	}
	return user, pass
}

func requiresCredentials(protocol, user, pass string) bool {
	if protocol == "http" || protocol == "socks5" {
		return false
	}
	if protocol == "tuic" {
		return user == "" || pass == ""
	}
	return user == "" && pass == ""
}

func parseShadowsocksURI(raw string) (ParsedLink, error) {
	u, err := parseShareURL(raw)
	if err != nil {
		return ParsedLink{}, err
	}
	host := strings.TrimSpace(u.Hostname())
	port, _ := strconv.Atoi(u.Port())
	creds := userInfoString(u.User)

	// Legacy SIP002/base64 form encodes userinfo@host:port together before '?' or '#'.
	if host == "" || port == 0 {
		body := raw[len("ss://"):]
		if cut := strings.IndexAny(body, "?#"); cut >= 0 {
			body = body[:cut]
		}
		if decoded, ok := tryDecodeBase64(body); ok {
			if inner, innerErr := url.Parse("ss://" + decoded); innerErr == nil {
				host = inner.Hostname()
				port, _ = strconv.Atoi(inner.Port())
				if inner.User != nil {
					creds = userInfoString(inner.User)
				}
			}
		}
	}
	if host == "" || port <= 0 || port > 65535 || creds == "" {
		return ParsedLink{}, errors.New("invalid ss link")
	}
	if decoded, ok := tryDecodeBase64(creds); ok {
		creds = decoded
	}
	method, password, ok := strings.Cut(creds, ":")
	method = strings.TrimSpace(method)
	if !ok || method == "" || strings.TrimSpace(password) == "" {
		return ParsedLink{}, errors.New("invalid ss credentials")
	}
	if err := validateSS2022(method, password); err != nil {
		return ParsedLink{}, err
	}

	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ParsedLink{}, errors.New("invalid query encoding")
	}
	var shadowTLS *ShadowTLSSettings
	if entries := params["plugin"]; len(entries) == 1 && strings.HasPrefix(entries[0], "shadow-tls") {
		shadowTLS, err = parseShadowTLSOptions(entries[0])
		if err != nil {
			return ParsedLink{}, err
		}
		params.Del("plugin")
	}

	cfg, err := settingsFromQuery(params, host)
	if err != nil {
		return ParsedLink{}, err
	}
	cfg.ShadowTLS = shadowTLS
	cfg.Method = method
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return ParsedLink{}, fmt.Errorf("encode ss settings: %w", err)
	}
	node := ParsedLink{
		Remark:       strings.TrimSpace(u.Fragment),
		Protocol:     "shadowsocks",
		Address:      host,
		Port:         port,
		Username:     method,
		Password:     password,
		RawLink:      raw,
		SettingsJSON: string(encoded),
	}
	node.Identity = StableIdentity(raw, node)
	return node, nil
}

// parseShadowTLSOptions accepts only SIP003 shadow-tls v3 plugin strings.
func parseShadowTLSOptions(rawPlugin string) (*ShadowTLSSettings, error) {
	segments := strings.Split(rawPlugin, ";")
	if len(segments) == 0 || segments[0] != "shadow-tls" {
		return nil, errors.New("unsupported plugin")
	}
	cfg := &ShadowTLSSettings{Version: 3}
	for _, entry := range segments[1:] {
		key, val, _ := strings.Cut(entry, "=")
		switch key {
		case "host":
			cfg.Host = val
		case "password":
			cfg.Password = val
		case "version":
			ver, err := strconv.Atoi(val)
			if err != nil || ver != 3 {
				return nil, errors.New("only shadow-tls v3 is supported")
			}
			cfg.Version = ver
		default:
			return nil, errors.New("unsupported shadow-tls option")
		}
	}
	if cfg.Host == "" || cfg.Password == "" || len(cfg.Host) > 253 || strings.ContainsAny(cfg.Host, "/:@ ") {
		return nil, errors.New("invalid shadow-tls options")
	}
	return cfg, nil
}

func userInfoString(info *url.Userinfo) string {
	if info == nil {
		return ""
	}
	name := info.Username()
	if secret, hasSecret := info.Password(); hasSecret {
		return name + ":" + secret
	}
	return name
}

func settingsFromQuery(params url.Values, host string) (Settings, error) {
	if err := validateQueryStrictness(params); err != nil {
		return Settings{}, err
	}

	security := strings.ToLower(lookupFirst(params, "security", "tls"))
	network := strings.ToLower(lookupFirst(params, "type", "network"))
	cfg := Settings{
		Security:          security,
		Network:           network,
		SNI:               lookupFirst(params, "sni", "servername", "serverName", "peer"),
		Host:              lookupFirst(params, "host"),
		Path:              lookupFirst(params, "path"),
		Flow:              lookupFirst(params, "flow"),
		Fingerprint:       lookupFirst(params, "fp", "fingerprint"),
		PublicKey:         lookupFirst(params, "pbk", "publicKey"),
		ShortID:           lookupFirst(params, "sid", "shortId"),
		ServiceName:       lookupFirst(params, "serviceName", "service_name"),
		AllowInsecure:     parseBoolFlag(lookupFirst(params, "allowInsecure", "allow_insecure", "skip-cert-verify", "insecure")),
		Obfs:              lookupFirst(params, "obfs"),
		ObfsPassword:      lookupFirst(params, "obfs-password", "obfs_password"),
		CongestionControl: lookupFirst(params, "congestion_control"),
		ZeroRTT:           parseBoolFlag(lookupFirst(params, "zero_rtt_handshake")),
		SPKI:              lookupFirst(params, "spki"),
		CertificatePin:    lookupFirst(params, "pinSHA256"),
	}

	cfg.UnsupportedFields = collectUnsupportedKeys(params)
	if cfg.SNI == "" && security != "" && security != "none" {
		cfg.SNI = host
	}

	if ua := lookupFirst(params, "User-Agent"); ua != "" {
		if err := ValidateUserAgent(ua); err != nil {
			return Settings{}, err
		}
		switch network {
		case "ws", "httpupgrade", "xhttp":
			cfg.UserAgent = ua
		default:
			cfg.UnsupportedFields = append(cfg.UnsupportedFields, "User-Agent")
		}
	}

	if network == "xhttp" {
		cfg.Mode = lookupFirst(params, "mode")
		cfg.XPaddingBytes = lookupFirst(params, "xPaddingBytes")
		if flag := lookupFirst(params, "xPaddingObfsMode"); flag != "" {
			v := parseBoolFlag(flag)
			cfg.XPaddingObfsMode = &v
		}
		cfg.XPaddingKey = lookupFirst(params, "xPaddingKey")
		cfg.XPaddingHeader = lookupFirst(params, "xPaddingHeader")
		cfg.XPaddingPlacement = lookupFirst(params, "xPaddingPlacement")
	} else {
		for _, k := range xhttpOnlyKeys {
			if lookupFirst(params, k) != "" {
				cfg.UnsupportedFields = append(cfg.UnsupportedFields, k)
			}
		}
	}
	sort.Strings(cfg.UnsupportedFields)

	switch security {
	case "tls":
		cfg.TLS = true
	case "reality":
		cfg.Reality = true
	}
	if alpn := lookupFirst(params, "alpn"); alpn != "" {
		cfg.ALPN = splitDelimited(alpn)
	}
	return cfg, nil
}

// Reject repeated keys, disagreeing aliases, and malformed booleans so callers
// cannot silently pick an unintended credential or TLS setting.
func validateQueryStrictness(params url.Values) error {
	for _, vals := range params {
		if len(vals) != 1 {
			return errors.New("duplicate subscription parameter")
		}
	}
	for _, group := range queryAliasGroups {
		var matched string
		hasMatched := false
		for _, key := range group {
			vals, ok := params[key]
			if !ok {
				continue
			}
			if hasMatched && vals[0] != matched {
				return errors.New("conflicting subscription aliases")
			}
			matched = vals[0]
			hasMatched = true
		}
	}
	for _, key := range queryBoolKeys {
		vals, ok := params[key]
		if !ok {
			continue
		}
		if !isValidBoolLiteral(vals[0]) {
			return errors.New("invalid subscription boolean")
		}
	}
	return nil
}

func collectUnsupportedKeys(params url.Values) []string {
	var unsupported []string
	for key, vals := range params {
		if len(vals) == 0 || vals[0] == "" {
			continue
		}
		if _, ok := recognizedQueryKeys[key]; ok {
			continue
		}
		if (key == "encryption" || key == "headerType") && vals[0] == "none" {
			continue
		}
		unsupported = append(unsupported, key)
	}
	return unsupported
}

func lookupFirst(params url.Values, keys ...string) string {
	for _, k := range keys {
		if v := params.Get(k); v != "" {
			return v
		}
	}
	return ""
}

func isValidBoolLiteral(raw string) bool {
	switch strings.ToLower(raw) {
	case "", "0", "false", "no", "off", "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseBoolFlag(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func splitDelimited(raw string) []string {
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '|' || r == ' '
	})
	items := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if trimmed := strings.TrimSpace(tok); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}

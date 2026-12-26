// Package subout 把节点链接列表渲染成各客户端的订阅格式（Clash / mihomo、sing-box、Surge / Loon / QuanX、Egern、Base64）。
// 输入只有链接文本：中心生成的自有节点与订阅引擎处理后的外部节点走同一条输出路径。
package subout

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/shusfun/weir/internal/subscription"
	"gopkg.in/yaml.v3"
)

const defaultBrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func supportsTLSFingerprint(protocol string) bool {
	switch protocol {
	case "vless", "vmess", "trojan":
		return true
	default:
		return false
	}
}

// ClashProxy 与订阅共用单节点渲染，不依赖分组、规则或 provider。
func ClashProxy(link string) (map[string]any, error) {
	proxies, _, err := clashProxies([]string{link}, map[string]bool{})
	if err != nil {
		return nil, err
	}
	if len(proxies) != 1 {
		return nil, fmt.Errorf("客户端配置必须包含一个节点")
	}
	return proxies[0], nil
}

func clashOutput(links []string) ([]byte, error) {
	proxies, names, err := clashProxies(links, map[string]bool{"PROXY": true, "DIRECT": true, "REJECT": true})
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{"mixed-port": 7890, "mode": "rule", "proxies": proxies, "proxy-groups": []any{map[string]any{"name": "PROXY", "type": "select", "proxies": names, "empty-fallback": "REJECT"}}, "rules": []string{"MATCH,PROXY"}}
	if clashHasDomainServer(proxies) {
		cfg["dns"] = clashProxyServerDNS()
	}
	return yaml.Marshal(cfg)
}

// clashProxies 把链接转成 Clash 的 proxies，names 与 links 一一对应（重名时加序号）。
func clashProxies(links []string, usedNames map[string]bool) ([]map[string]any, []string, error) {
	nodes, err := parseOutputLinks(links)
	if err != nil {
		return nil, nil, err
	}
	proxies := []map[string]any{}
	if len(nodes.Skipped) > 0 {
		return nil, nil, fmt.Errorf("unrecognized nodes")
	}
	names := []string{}
	for i, n := range nodes.Nodes {
		var settings subscription.Settings
		json.Unmarshal([]byte(n.SettingsJSON), &settings)
		if !supportedSubscriptionSettings(n.Protocol, settings) {
			return nil, nil, fmt.Errorf("unsupported transport")
		}
		if settings.SPKI != "" && settings.CertificatePin == "" {
			return nil, nil, fmt.Errorf("unsupported SPKI-only pin for Clash")
		}
		name := n.Remark
		if name == "" {
			name = fmt.Sprintf("Node-%d", i+1)
		}
		name = uniqueNodeName(name, usedNames)
		p := map[string]any{"name": name, "type": n.Protocol, "server": n.Address, "port": n.Port, "udp": true}
		if n.Protocol == "snell" || n.Protocol == "wireguard" {
			if err := extendedClash(p, n, settings); err != nil {
				return nil, nil, err
			}
			proxies = append(proxies, p)
			names = append(names, name)
			continue
		}
		switch n.Protocol {
		case "ssr":
			p["cipher"], p["password"] = settings.Method, n.Password
			p["protocol"], p["obfs"] = settings.SSR.Protocol, settings.SSR.Obfs
			if settings.SSR.ProtocolParam != "" {
				p["protocol-param"] = settings.SSR.ProtocolParam
			}
			if settings.SSR.ObfsParam != "" {
				p["obfs-param"] = settings.SSR.ObfsParam
			}
		case "vless", "vmess":
			p["uuid"] = n.Username
			if n.Protocol == "vmess" {
				p["alterId"] = 0
				p["cipher"] = settings.Method
			}
		case "trojan", "anytls":
			p["password"] = n.Password
		case "http", "socks5":
			p["username"] = n.Username
			p["password"] = n.Password
		case "hysteria2", "tuic":
			p["password"] = n.Password
			if n.Protocol == "tuic" {
				p["uuid"] = n.Username
				if settings.CongestionControl != "" {
					p["congestion-controller"] = settings.CongestionControl
				}
				p["reduce-rtt"] = settings.ZeroRTT
			}
			if settings.Obfs != "" {
				p["obfs"] = settings.Obfs
				p["obfs-password"] = settings.ObfsPassword
			}
			if settings.CertificatePin != "" {
				p["fingerprint"] = settings.CertificatePin
			}
		case "ss", "shadowsocks":
			p["type"] = "ss"
			p["cipher"] = settings.Method
			p["password"] = n.Password
			if st := settings.ShadowTLS; st != nil {
				p["plugin"] = "shadow-tls"
				p["client-fingerprint"] = "chrome"
				p["plugin-opts"] = map[string]any{"host": st.Host, "password": st.Password, "version": st.Version}
			}
		default:
			return nil, nil, fmt.Errorf("unsupported protocol %s", n.Protocol)
		}
		if settings.TLS || settings.Security == "tls" || settings.Reality {
			p["tls"] = true
		}
		if settings.SNI != "" {
			switch n.Protocol {
			case "vless", "vmess":
				p["servername"] = settings.SNI
			case "trojan", "hysteria2", "tuic", "anytls", "http", "socks5":
				p["sni"] = settings.SNI
			}
		}
		if settings.Network != "" && settings.Network != "tcp" && n.Protocol != "hysteria2" && n.Protocol != "tuic" {
			if settings.Network == "httpupgrade" {
				p["network"] = "ws"
			} else {
				p["network"] = settings.Network
			}
		}
		if settings.Flow != "" {
			p["flow"] = settings.Flow
		}
		if settings.Reality {
			p["reality-opts"] = map[string]any{"public-key": settings.PublicKey, "short-id": settings.ShortID}
			p["client-fingerprint"] = settings.Fingerprint
		}
		if settings.Network == "ws" {
			headers := map[string]any{
				"User-Agent": firstNonEmptyString(settings.UserAgent, defaultBrowserUserAgent),
			}
			if settings.Host != "" {
				headers["Host"] = settings.Host
			}
			p["ws-opts"] = map[string]any{"path": settings.Path, "headers": headers}
		}
		if settings.Network == "httpupgrade" {
			path := settings.Path
			if path == "" {
				path = "/"
			}
			headers := map[string]any{
				"User-Agent": firstNonEmptyString(settings.UserAgent, defaultBrowserUserAgent),
			}
			if settings.Host != "" {
				headers["Host"] = settings.Host
			}
			p["ws-opts"] = map[string]any{"path": path, "v2ray-http-upgrade": true, "headers": headers}
		}
		if settings.Network == "grpc" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": settings.ServiceName}
		}
		if settings.Network == "xhttp" {
			xo := map[string]any{
				"host":    settings.Host,
				"path":    settings.Path,
				"mode":    settings.Mode,
				"headers": map[string]any{"User-Agent": firstNonEmptyString(settings.UserAgent, defaultBrowserUserAgent)},
			}
			if settings.XPaddingBytes != "" {
				xo["x-padding-bytes"] = settings.XPaddingBytes
			}
			if settings.XPaddingObfsMode != nil {
				xo["x-padding-obfs-mode"] = *settings.XPaddingObfsMode
			}
			if settings.XPaddingKey != "" {
				xo["x-padding-key"] = settings.XPaddingKey
			}
			if settings.XPaddingHeader != "" {
				xo["x-padding-header"] = settings.XPaddingHeader
			}
			if settings.XPaddingPlacement != "" {
				xo["x-padding-placement"] = settings.XPaddingPlacement
			}
			p["xhttp-opts"] = xo
		}
		if len(settings.ALPN) > 0 {
			p["alpn"] = settings.ALPN
		}
		if settings.AllowInsecure {
			p["skip-cert-verify"] = true
		}
		fp := settings.Fingerprint
		if fp == "" && (settings.TLS || settings.Security == "tls" || settings.Reality) && supportsTLSFingerprint(n.Protocol) {
			fp = "chrome"
		}
		if fp != "" {
			p["client-fingerprint"] = fp
		}
		proxies = append(proxies, p)
		names = append(names, name)
	}
	return proxies, names, nil
}
func singboxOutput(links []string) ([]byte, error) {
	out, endpoints, names, err := singboxNodes(links, map[string]bool{"proxy": true})
	if err != nil {
		return nil, err
	}
	out = append([]map[string]any{{"type": "selector", "tag": "proxy", "outbounds": names}}, out...)
	cfg := map[string]any{"outbounds": out, "route": map[string]any{"final": "proxy"}}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// singboxNodes 把链接转成 sing-box 的出站与 WireGuard 端点；names 与 links 一一对应。
func singboxNodes(links []string, usedNames map[string]bool) ([]map[string]any, []map[string]any, []string, error) {
	nodes, err := parseOutputLinks(links)
	if err != nil {
		return nil, nil, nil, err
	}
	out := []map[string]any{}
	endpoints := []map[string]any{}
	if len(nodes.Skipped) > 0 {
		return nil, nil, nil, fmt.Errorf("unrecognized nodes")
	}
	names := []string{}
	for i, n := range nodes.Nodes {
		var settings subscription.Settings
		json.Unmarshal([]byte(n.SettingsJSON), &settings)
		if !supportedSubscriptionSettings(n.Protocol, settings) {
			return nil, nil, nil, fmt.Errorf("unsupported transport")
		}
		if settings.Network == "xhttp" {
			return nil, nil, nil, fmt.Errorf("sing-box does not support XHTTP transport")
		}
		name := n.Remark
		if name == "" {
			name = fmt.Sprintf("Node-%d", i+1)
		}
		name = uniqueNodeName(name, usedNames)
		p := map[string]any{"tag": name, "type": n.Protocol, "server": n.Address, "server_port": n.Port}
		if n.Protocol == "wireguard" {
			ep, e := wireGuardEndpoint(n, settings, name)
			if e != nil {
				return nil, nil, nil, e
			}
			endpoints = append(endpoints, ep)
			names = append(names, name)
			continue
		}
		switch n.Protocol {
		case "vless", "vmess":
			p["uuid"] = n.Username
			if n.Protocol == "vmess" {
				p["security"] = settings.Method
			}
		case "trojan", "anytls":
			p["password"] = n.Password
		case "http", "socks5":
			if n.Protocol == "socks5" {
				if settings.TLS || settings.Security == "tls" {
					return nil, nil, nil, fmt.Errorf("sing-box SOCKS TLS outbound unsupported")
				}
				p["type"] = "socks"
				p["version"] = "5"
			}
			p["username"] = n.Username
			p["password"] = n.Password
		case "hysteria2", "tuic":
			p["password"] = n.Password
			if n.Protocol == "tuic" {
				p["uuid"] = n.Username
				if settings.CongestionControl != "" {
					p["congestion_control"] = settings.CongestionControl
				}
				p["zero_rtt_handshake"] = settings.ZeroRTT
			}
			if settings.Obfs != "" {
				p["obfs"] = map[string]any{"type": settings.Obfs, "password": settings.ObfsPassword}
			}
		case "ss", "shadowsocks":
			p["type"] = "shadowsocks"
			p["method"] = settings.Method
			p["password"] = n.Password
			if st := settings.ShadowTLS; st != nil {
				// sing-box：Shadowsocks 经 detour 走一个 ShadowTLS 出站，由它连服务器并完成握手伪装。
				stTag := uniqueNodeName(name+" · shadowtls", usedNames)
				out = append(out, map[string]any{"type": "shadowtls", "tag": stTag, "server": n.Address, "server_port": n.Port, "version": st.Version, "password": st.Password,
					"tls": map[string]any{"enabled": true, "server_name": st.Host, "utls": map[string]any{"enabled": true, "fingerprint": "chrome"}}})
				delete(p, "server")
				delete(p, "server_port")
				p["detour"] = stTag
			}
		default:
			return nil, nil, nil, fmt.Errorf("unsupported protocol")
		}
		if settings.Flow != "" {
			p["flow"] = settings.Flow
		}
		if settings.TLS || settings.Reality || settings.Security == "tls" {
			tls := map[string]any{"enabled": true, "server_name": settings.SNI}
			if len(settings.ALPN) > 0 {
				tls["alpn"] = settings.ALPN
			}
			if settings.AllowInsecure {
				tls["insecure"] = true
			}
			if settings.SPKI != "" {
				tls["certificate_public_key_sha256"] = []string{settings.SPKI}
			} else if settings.CertificatePin != "" {
				return nil, nil, nil, fmt.Errorf("certificate pin conversion requires SPKI")
			}
			fp := settings.Fingerprint
			if fp == "" && supportsTLSFingerprint(n.Protocol) {
				fp = "chrome"
			}
			if settings.Reality {
				tls["reality"] = map[string]any{"enabled": true, "public_key": settings.PublicKey, "short_id": settings.ShortID}
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
			} else if fp != "" {
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
			}
			p["tls"] = tls
		}
		if settings.Network == "ws" {
			headers := map[string]string{
				"User-Agent": firstNonEmptyString(settings.UserAgent, defaultBrowserUserAgent),
			}
			if settings.Host != "" {
				headers["Host"] = settings.Host
			}
			p["transport"] = map[string]any{"type": "ws", "path": settings.Path, "headers": headers}
		}
		if settings.Network == "httpupgrade" {
			transport := map[string]any{
				"type":    "httpupgrade",
				"headers": map[string]string{"User-Agent": firstNonEmptyString(settings.UserAgent, defaultBrowserUserAgent)},
			}
			if settings.Path != "" {
				transport["path"] = settings.Path
			}
			if settings.Host != "" {
				transport["host"] = settings.Host
			}
			p["transport"] = transport
		}
		if settings.Network == "grpc" {
			p["transport"] = map[string]any{"type": "grpc", "service_name": settings.ServiceName}
		}
		out = append(out, p)
		names = append(names, name)
	}
	return out, endpoints, names, nil
}

func supportedSubscriptionSettings(protocol string, s subscription.Settings) bool {
	if protocol == "ssr" {
		return s.SSR != nil && s.Snell == nil && s.WireGuard == nil && len(s.UnsupportedFields) == 0
	}
	if s.SSR != nil {
		return false
	}
	if protocol == "snell" {
		return s.Snell != nil && s.WireGuard == nil && len(s.UnsupportedFields) == 0
	}
	if protocol == "wireguard" {
		return s.WireGuard != nil && s.Snell == nil && len(s.UnsupportedFields) == 0
	}
	if s.Snell != nil || s.WireGuard != nil {
		return false
	}
	if s.VmessUnsupported || len(s.UnsupportedFields) > 0 {
		return false
	}
	if s.Security != "" && s.Security != "none" && s.Security != "tls" && s.Security != "reality" {
		return false
	}
	httpTransport := s.Network == "ws" || s.Network == "xhttp" || s.Network == "httpupgrade"
	if s.Host != "" && !httpTransport || s.Path != "" && !httpTransport || s.UserAgent != "" && !httpTransport || s.ServiceName != "" && s.Network != "grpc" || s.Flow != "" && protocol != "vless" || !s.Reality && (s.PublicKey != "" || s.ShortID != "") {
		return false
	}
	if s.Network != "xhttp" && (s.XPaddingBytes != "" || s.XPaddingObfsMode != nil || s.XPaddingKey != "" || s.XPaddingHeader != "" || s.XPaddingPlacement != "") {
		return false
	}
	tls := s.TLS || s.Reality || s.Security == "tls"
	if s.Network == "xhttp" && (protocol != "vless" || !tls || s.Reality) {
		return false
	}
	if s.Network == "httpupgrade" && ((protocol != "vless" && protocol != "vmess" && protocol != "trojan") || s.Reality) {
		return false
	}
	if s.Flow != "" && (s.Flow != "xtls-rprx-vision" || !tls || s.Network != "" && s.Network != "tcp") {
		return false
	}
	if !tls && (s.SNI != "" || len(s.ALPN) > 0 || s.AllowInsecure || s.Fingerprint != "") {
		return false
	}
	if protocol == "shadowsocks" && (tls || s.Network != "" && s.Network != "tcp") {
		return false
	}
	if protocol == "http" || protocol == "socks5" || protocol == "anytls" {
		if s.Reality || s.Network != "" && s.Network != "tcp" {
			return false
		}
	}
	if protocol == "hysteria2" || protocol == "tuic" {
		if s.Reality || s.Security != "" && s.Security != "tls" || s.Host != "" || s.Path != "" || s.Flow != "" || s.PublicKey != "" || s.ShortID != "" || s.ServiceName != "" || s.Fingerprint != "" {
			return false
		}
		if protocol == "hysteria2" && (s.CongestionControl != "" || s.ZeroRTT || s.Obfs != "" && s.Obfs != "salamander" || s.ObfsPassword != "" && s.Obfs == "" || s.Obfs == "salamander" && s.ObfsPassword == "") {
			return false
		}
		if protocol == "tuic" && (s.Obfs != "" || s.ObfsPassword != "" || s.CongestionControl != "" && s.CongestionControl != "cubic" && s.CongestionControl != "bbr" && s.CongestionControl != "new_reno") {
			return false
		}
		return s.Network == "" || s.Network == "udp" || s.Network == "quic"
	}
	if s.Obfs != "" || s.ObfsPassword != "" || s.CongestionControl != "" || s.ZeroRTT || s.SPKI != "" || s.CertificatePin != "" {
		return false
	}
	return s.Network == "" || s.Network == "tcp" || s.Network == "ws" || s.Network == "grpc" || s.Network == "xhttp" || s.Network == "httpupgrade"
}

func parseOutputLinks(links []string) (subscription.ParseResult, error) {
	normalized := make([]string, len(links))
	copy(normalized, links)
	for i, link := range links {
		u, err := url.Parse(link)
		if err != nil {
			continue
		}
		q := u.Query()
		network := q.Get("type")
		if network == "" {
			network = q.Get("network")
		}
		switch network {
		case "grpc":
			authority := q.Get("authority")
			if authority == "" {
				continue
			}
			for _, key := range []string{"sni", "servername", "serverName", "peer"} {
				if name := q.Get(key); name != "" && name != authority {
					return subscription.ParseResult{}, fmt.Errorf("gRPC authority differs from the TLS server name")
				}
			}
			q.Set("sni", authority)
			q.Del("authority")
		case "xhttp":
			if host := q.Get("xhttp-host"); host != "" {
				if q.Get("host") != "" && q.Get("host") != host {
					return subscription.ParseResult{}, fmt.Errorf("conflicting XHTTP host values")
				}
				q.Set("host", host)
				q.Del("xhttp-host")
			}
		default:
			continue
		}
		u.RawQuery = q.Encode()
		normalized[i] = u.String()
	}
	return subscription.ParseLinks(normalized)
}

func uniqueNodeName(name string, used map[string]bool) string {
	original := name
	for suffix := 2; used[name]; suffix++ {
		name = fmt.Sprintf("%s (%d)", original, suffix)
	}
	used[name] = true
	return name
}

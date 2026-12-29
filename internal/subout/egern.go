package subout

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/shusfun/weir/internal/subrender"
	"github.com/shusfun/weir/internal/subscription"
	"gopkg.in/yaml.v3"
)

// EgernTLSFingerprintReason 是 Egern 不支持客户端 TLS 指纹时的统一告警说明。
const EgernTLSFingerprintReason = "Egern 不支持 TLS 指纹，已按客户端默认输出。"

// EgernLinkWarning 检查单条节点链接是否触发 Egern 兼容告警。
// 带稳定 Ref 的订阅链路传入 id=item.Ref 与 name="TLS 指纹"，由前端按 Ref 映射到节点显示名并合并；
// 无 Ref 的订阅组预览传入 id=""、name=""，以节点备注作为 name 直接显示到节点。
func EgernLinkWarning(link, ref, name string) (RuleImpact, bool) {
	parsed, err := subscription.ParseLinks([]string{link})
	if err != nil || len(parsed.Nodes) != 1 {
		return RuleImpact{}, false
	}
	var s subscription.Settings
	if err := json.Unmarshal([]byte(parsed.Nodes[0].SettingsJSON), &s); err != nil {
		slog.Error("EgernLinkWarning decode settings failed", "ref", ref, "err", err)
		if name == "" {
			name = strings.TrimSpace(parsed.Nodes[0].Remark)
		}
		if name == "" {
			name = "TLS 指纹"
		}
		return RuleImpact{ID: ref, Name: name, Reason: "节点参数无法解析，TLS 指纹兼容性未知。"}, true
	}
	if s.Fingerprint == "" {
		return RuleImpact{}, false
	}
	if name == "" {
		name = strings.TrimSpace(parsed.Nodes[0].Remark)
	}
	if name == "" {
		name = "TLS 指纹"
	}
	return RuleImpact{ID: ref, Name: name, Reason: EgernTLSFingerprintReason}, true
}

// EgernNodeListWarnings 对节点链接列表逐行复用 EgernLinkWarning，返回兼容告警列表。
func EgernNodeListWarnings(nodeList string) []RuleImpact {
	var warnings []RuleImpact
	for line := range strings.SplitSeq(nodeList, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if w, ok := EgernLinkWarning(line, "", ""); ok {
			warnings = append(warnings, w)
		}
	}
	return warnings
}

// Field mapping follows JS 参考实现 4952c16 render-egern.js (MIT). No unknown
// protocol fallback: emitting an unauthenticated proxy would lose credentials.
func egernOutput(links []string) ([]byte, error) {
	proxies, names, err := egernNodes(links, ReservedGroupSet(nil))
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(map[string]any{"general": map[string]any{"dns_server": subrender.DomesticPlainDNS(), "ipv6": subrender.DefaultDNSIPv6}, "proxies": proxies, "policy_groups": []any{map[string]any{"select": map[string]any{"name": GroupProxy, "policies": names}}}, "rules": []any{map[string]any{"default": map[string]any{"policy": GroupProxy}}}})
}

// egernNodes 把链接转成 Egern 的 proxies；names 与 links 一一对应。
func egernNodes(links []string, used map[string]bool) ([]any, []string, error) {
	parsed, err := subscription.ParseLinks(links)
	if err != nil || len(parsed.Skipped) > 0 {
		return nil, nil, fmt.Errorf("invalid Egern nodes")
	}
	proxies := []any{}
	names := []string{}
	for i, n := range parsed.Nodes {
		var s subscription.Settings
		if err = json.Unmarshal([]byte(n.SettingsJSON), &s); err != nil {
			return nil, nil, err
		}
		if !supportedSubscriptionSettings(n.Protocol, s) || s.Network == "httpupgrade" || s.Network == "xhttp" || s.UserAgent != "" || s.SPKI != "" || s.CertificatePin != "" || s.Obfs != "" || s.ObfsPassword != "" || s.ZeroRTT {
			return nil, nil, fmt.Errorf("unsupported Egern fields")
		}
		// Egern official docs only expose certificate pinning (fingerprint_sha256), not client TLS fingerprints.
		// Allow Weir's auto-injected default "chrome" to fall back to client default; reject explicit overrides.
		if s.Fingerprint != "" && !strings.EqualFold(s.Fingerprint, "chrome") {
			return nil, nil, fmt.Errorf("unsupported Egern client fingerprint")
		}
		if s.Flow != "" && n.Protocol != "vless" || s.Reality && n.Protocol != "vless" || s.Reality && s.Network != "" && s.Network != "tcp" {
			return nil, nil, fmt.Errorf("unsupported Egern Reality")
		}
		if s.CongestionControl != "" && n.Protocol != "tuic" {
			return nil, nil, fmt.Errorf("unsupported Egern congestion")
		}
		if len(s.ALPN) > 0 && n.Protocol != "tuic" {
			return nil, nil, fmt.Errorf("unsupported Egern ALPN")
		}
		name := n.Remark
		if name == "" {
			name = fmt.Sprintf("Node-%d", i+1)
		}
		name = uniqueNodeName(name, used)
		names = append(names, name)
		p := map[string]any{"name": name, "server": n.Address, "port": n.Port}
		kind := n.Protocol
		if kind == "trojan" && !s.TLS {
			return nil, nil, fmt.Errorf("Egern Trojan requires TLS")
		}
		switch kind {
		case "trojan":
			p["password"] = n.Password
			p["skip_tls_verify"] = s.AllowInsecure
			if s.SNI != "" {
				p["sni"] = s.SNI
			}
		case "vless":
			p["user_id"] = n.Username
			if s.Flow != "" {
				p["flow"] = s.Flow
			}
		case "vmess":
			p["user_id"] = n.Username
			p["security"] = s.Method
		case "shadowsocks":
			p["method"] = s.Method
			p["password"] = n.Password
		case "hysteria2":
			p["auth"] = n.Password
			p["skip_tls_verify"] = s.AllowInsecure
			if s.SNI != "" {
				p["sni"] = s.SNI
			}
		case "tuic":
			p["uuid"] = n.Username
			p["password"] = n.Password
			p["version"] = 5
			cc := s.CongestionControl
			if cc == "" {
				cc = subrender.DefaultTUICCongestionControl
			}
			p["congestion_control"] = cc
			p["skip_tls_verify"] = s.AllowInsecure
			if s.SNI != "" {
				p["sni"] = s.SNI
			}
			if len(s.ALPN) > 0 {
				p["alpn"] = s.ALPN
			}
		case "anytls":
			if s.AllowInsecure {
				return nil, nil, fmt.Errorf("Egern AnyTLS insecure option not mapped")
			}
			p["password"] = n.Password
			p["udp_relay"] = true
			if s.SNI != "" {
				p["sni"] = s.SNI
			}
		default:
			return nil, nil, fmt.Errorf("unsupported Egern protocol")
		}
		if kind == "vless" || kind == "vmess" || kind == "trojan" {
			var tls map[string]any
			if s.TLS || s.Reality {
				tls = map[string]any{"skip_tls_verify": s.AllowInsecure, "sni": s.SNI}
			}
			transport := map[string]any{}
			switch s.Network {
			case "ws":
				path := s.Path
				if path == "" {
					path = "/"
				}
				if kind == "trojan" {
					ws := map[string]any{"enabled": true, "path": path}
					if s.Host != "" {
						ws["host"] = s.Host
					}
					p["websocket"] = ws
				} else {
					headers := map[string]string{}
					if s.Host != "" {
						headers["Host"] = s.Host
					}
					ws := map[string]any{"path": path, "headers": headers}
					key := "ws"
					if tls != nil {
						key = "wss"
						for k, v := range tls {
							ws[k] = v
						}
					}
					transport[key] = ws
				}
			case "grpc":
				service := s.ServiceName
				if service == "" {
					service = "grpc"
				}
				transport["grpc"] = map[string]any{"service_name": service}
				if tls != nil {
					transport["tls"] = tls
				}
			default:
				if tls != nil {
					transport["tls"] = tls
				}
			}
			if s.Reality && tls != nil {
				tls["reality"] = map[string]any{"public_key": s.PublicKey, "short_id": s.ShortID}
			}
			if len(transport) > 0 {
				p["transport"] = transport
			}
		}
		proxies = append(proxies, map[string]any{kind: p})
	}
	return proxies, names, nil
}

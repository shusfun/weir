package center

import (
	"context"
	"net"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
)

// DisplaySummary is safe to embed in user-facing choices. It contains no
// credentials, source members, or administrator exit endpoints.
type DisplaySummary struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Region  string `json:"region"`
	Country string `json:"country,omitempty"`
}

func (s *Server) exitPlace(ctx context.Context, e *ent.Exit) geoPlace {
	return s.exitPlaceThroughNodes(ctx, e, map[int]bool{})
}

func (s *Server) exitPlaceThroughNodes(ctx context.Context, e *ent.Exit, seen map[int]bool) geoPlace {
	if e == nil {
		return geoPlace{Why: "没有出口"}
	}
	if e.Kind == "freedom" {
		if g, err := s.Store.Ent.Gate.Get(ctx, exitGateID(e)); err == nil {
			return s.locate(ctx, g.PublicHost)
		}
		return geoPlace{Why: "VPS 不存在"}
	}
	if e.Kind == "node" && e.ExitNodeID != nil && !seen[*e.ExitNodeID] && len(seen) < 8 {
		seen[*e.ExitNodeID] = true
		if n, err := s.Store.Ent.Node.Get(ctx, *e.ExitNodeID); err == nil {
			if downstream, err := s.Store.Ent.Exit.Get(ctx, n.ExitID); err == nil {
				if place, ok := s.observedExitPlace(ctx, downstream, n.GateID); ok {
					return place
				}
				return s.exitPlaceThroughNodes(ctx, downstream, seen)
			}
		}
	}
	return geoPlace{Why: "落地位置按测试位置分别记录"}
}

// observedExitPlace 只读取指定入口 VPS 的实测落地，不用中心或其他 VPS 的结果填。
func (s *Server) observedExitPlace(ctx context.Context, e *ent.Exit, gateID int) (geoPlace, bool) {
	if e == nil || gateID == 0 {
		return geoPlace{}, false
	}
	p, ok := s.loadLocatedProbe(ctx, exitOwner(e.ID), "gate", gateID)
	if !ok || !p.OK || p.Mode != "proxy" || net.ParseIP(p.ExitIP) == nil {
		return geoPlace{}, false
	}
	if p.Place != nil {
		return *p.Place, true
	}
	return s.locate(ctx, p.ExitIP), true
}

func (s *Server) exitSummary(ctx context.Context, e *ent.Exit, chainName string) DisplaySummary {
	p := s.exitPlace(ctx, e)
	name := strings.TrimSpace(chainName)
	kind := "unknown"
	if e != nil {
		kind = string(e.Kind)
		if v := strings.TrimSpace(e.Remark); v != "" {
			name = v
		}
	}
	if name == "" {
		name = subscriptionPlace(p)
	}
	return DisplaySummary{Name: name, Kind: kind, Region: subscriptionPlace(p), Country: placeCountry(p)}
}

func (s *Server) exitSummaryOnGate(ctx context.Context, e *ent.Exit, chainName string, gateID int) DisplaySummary {
	summary := s.exitSummary(ctx, e, chainName)
	if e == nil || e.Kind == "freedom" || gateID == 0 {
		return summary
	}
	place, ok := s.observedExitPlace(ctx, e, gateID)
	if !ok {
		return summary
	}
	region := subscriptionPlace(place)
	summary.Region = region
	summary.Country = placeCountry(place)
	if strings.TrimSpace(summary.Name) == "" || summary.Name == "地区未知" {
		summary.Name = region
	}
	return summary
}

func (s *Server) isDefaultDirectNodeName(ctx context.Context, n *ent.Node, g *ent.Gate, e *ent.Exit) bool {
	if n == nil || g == nil || e != nil && e.Kind != "freedom" {
		return false
	}
	name, gateName := strings.TrimSpace(n.Name), strings.TrimSpace(g.Name)
	if name == "" || name == gateName {
		return true
	}
	if n.Preset == "" {
		return false
	}
	preset, ok := s.presetByID(ctx, n.Preset)
	return ok && name == gateName+" "+preset.Name
}

func nodeShortTransportTag(n *ent.Node) string {
	if n == nil {
		return ""
	}
	switch {
	case n.Security == "reality":
		return "REALITY"
	case n.Protocol == "hysteria2":
		return "Hy2"
	case n.Protocol == "tuic":
		return "TUIC"
	case n.Protocol == "anytls":
		return "AnyTLS"
	case n.Protocol == "shadowtls":
		return "ShadowTLS"
	case n.Protocol == "wireguard":
		return "WG"
	case n.Protocol == "shadowsocks":
		return "SS2022"
	case n.Protocol == "socks":
		return "SOCKS5"
	case n.Protocol == "http":
		return "HTTP"
	case n.Protocol == "vmess" && n.Network == "ws":
		return "VMess-WS"
	case n.Protocol == "trojan" && n.Network == "ws":
		return "Trojan-WS"
	case n.Protocol == "trojan" && n.Network == "grpc":
		return "Trojan-gRPC"
	case n.Network == "xhttp":
		return "XHTTP"
	case n.Network == "grpc":
		return "gRPC"
	case n.Network == "ws":
		return "WS"
	case n.Protocol == "trojan":
		return "Trojan"
	case n.Protocol == "vless":
		return "VLESS"
	case n.Protocol == "vmess":
		return "VMess"
	default:
		return ""
	}
}

func (s *Server) nodeDisplayName(ctx context.Context, n *ent.Node, g *ent.Gate, e *ent.Exit, ch *ent.Chain) string {
	return s.nodeDisplayNameWithDefault(ctx, n, g, e, ch, s.isDefaultDirectNodeName(ctx, n, g, e))
}

func (s *Server) nodeDisplayNameWithDefault(ctx context.Context, n *ent.Node, g *ent.Gate, e *ent.Exit, ch *ent.Chain, defaultName bool) string {
	if e != nil && e.Kind != "freedom" {
		fallback := ""
		if ch != nil && e.PolicyType == "" {
			fallback = ch.Name
		}
		gid := 0
		if g != nil {
			gid = g.ID
		}
		summary := s.exitSummaryOnGate(ctx, e, fallback, gid)
		name := summary.Name
		if g != nil && strings.TrimSpace(g.Name) != "" {
			name = strings.TrimSpace(g.Name) + " → " + name
		}
		return countryFlag(summary.Country) + summary.Region + " · " + name
	}
	var place geoPlace
	var name string
	if n != nil {
		name = strings.TrimSpace(n.Name)
	}
	if g != nil {
		place = s.locate(ctx, g.PublicHost)
		if name == "" || defaultName {
			name = strings.TrimSpace(g.Name)
		}
	}
	region := countryFlag(placeCountry(place)) + subscriptionPlace(place)
	if name == "" {
		return region
	}
	return region + " · " + name
}

func placeCountry(p geoPlace) string {
	if !p.Known {
		return ""
	}
	return strings.ToUpper(p.Country)
}

func countryFlag(code string) string {
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
		return ""
	}
	return string([]rune{0x1F1E6 + rune(code[0]-'A'), 0x1F1E6 + rune(code[1]-'A')}) + " "
}

func (s *Server) nodeChoice(ctx context.Context, n *ent.Node, g *ent.Gate, ch *ent.Chain) map[string]any {
	eid := n.ExitID
	if ch != nil {
		eid = ch.ExitID
	}
	e, _ := s.Store.Ent.Exit.Get(ctx, eid)
	v := map[string]any{"id": n.ID, "role": string(n.Role), "name": n.Name, "display_name": s.nodeDisplayName(ctx, n, g, e, ch), "protocol": n.Protocol, "network": n.Network, "security": n.Security, "preset": n.Preset, "gate_id": n.GateID, "port": n.Port}
	if g != nil {
		v["gate_name"], v["host"] = g.Name, g.PublicHost
	}
	if e != nil {
		fallback := ""
		if ch != nil && e.PolicyType == "" {
			fallback = ch.Name
		}
		gid := 0
		if g != nil {
			gid = g.ID
		}
		v["exit_summary"] = s.exitSummaryOnGate(ctx, e, fallback, gid)
	}
	return v
}

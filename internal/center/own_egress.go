package center

import (
	"context"
	"log/slog"
	"net/netip"
	"strings"

	"github.com/shusfun/weir/internal/publicnet"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

var gateHostPublicIPKeys = []string{
	"public_ip",
	"public_ipv4",
	"public_ipv6",
	"egress_ip",
	"egress_ipv4",
	"egress_ipv6",
}

func parsePublicIPAddr(raw string) (netip.Addr, bool) {
	s := strings.Trim(strings.TrimSpace(raw), "[]")
	if s == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.IsValid() || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	if !publicnet.Public(addr) {
		return netip.Addr{}, false
	}
	return addr, true
}

// isKnownOwnEgressIP 实时判断 rawIP 是否精确匹配己方未撤销 Gate 或启用 Exit 的公网出口 IP。
// 无效、私网或查询失败一律返回 false（失败闭合到更严的基础阈值），不做静态缓存避免撤机或改 IP 残留。
func (s *Server) isKnownOwnEgressIP(ctx context.Context, rawIP string) bool {
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return false
	}
	target, ok := parsePublicIPAddr(rawIP)
	if !ok {
		return false
	}
	gates, err := s.Store.Ent.Gate.Query().
		Where(gate.StatusEQ(gate.StatusActive)).
		Select(gate.FieldPublicHost, gate.FieldHost).
		All(ctx)
	if err != nil {
		slog.WarnContext(ctx, "query active gates for own egress ip failed", "error", err)
		return false
	}
	for _, g := range gates {
		if ip, ok := parsePublicIPAddr(g.PublicHost); ok && ip == target {
			return true
		}
		if g.Host == nil {
			continue
		}
		for _, key := range gateHostPublicIPKeys {
			if raw, ok := g.Host[key].(string); ok {
				if ip, ok := parsePublicIPAddr(raw); ok && ip == target {
					return true
				}
			}
		}
	}
	exits, err := s.Store.Ent.Exit.Query().
		Where(entexit.EnabledEQ(true), entexit.AddressNEQ("")).
		Select(entexit.FieldAddress).
		All(ctx)
	if err != nil {
		slog.WarnContext(ctx, "query enabled exits for own egress ip failed", "error", err)
		return false
	}
	for _, e := range exits {
		if ip, ok := parsePublicIPAddr(e.Address); ok && ip == target {
			return true
		}
	}
	return false
}

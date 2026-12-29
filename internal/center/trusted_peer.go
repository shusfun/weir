package center

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

func allLoopbackForwarded(xff string) bool {
	parts := strings.Split(xff, ",")
	seen := false
	for i := len(parts) - 1; i >= 0; i-- {
		raw := strings.TrimSpace(parts[i])
		if raw == "" {
			return false
		}
		addr := parseValidAddr(raw)
		if !addr.IsValid() {
			return false
		}
		if !addr.IsLoopback() {
			return false
		}
		seen = true
	}
	return seen
}

// forwardedPeerAddr 解析直连或经本机回环反代转发的对端地址。
// allowDirectFallback 为 false 时，经回环反代收到非法转发头且无合法替代头则返回无效地址，避免误判为回环直连；
// 为 true 时回退到直连地址（保持 clientIP 原有行为）。
func forwardedPeerAddr(r *http.Request, allowDirectFallback bool) netip.Addr {
	if r == nil {
		return netip.Addr{}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if fromLocalProxy(r) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if v := lastUntrustedForwarded(xff); v != "" {
				if addr := parseValidAddr(v); addr.IsValid() {
					return addr
				}
			}
			if !allLoopbackForwarded(xff) {
				if v := normalizeIP(r.Header.Get("X-Real-IP")); v != "" {
					if addr := parseValidAddr(v); addr.IsValid() {
						return addr
					}
				}
				if !allowDirectFallback {
					return netip.Addr{}
				}
			}
		}
		if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" {
			if addr := parseValidAddr(xr); addr.IsValid() {
				return addr
			}
			if !allowDirectFallback {
				return netip.Addr{}
			}
		}
	}
	return parseValidAddr(host)
}

func parseValidAddr(raw string) netip.Addr {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || !addr.IsValid() {
		return netip.Addr{}
	}
	return addr.Unmap()
}

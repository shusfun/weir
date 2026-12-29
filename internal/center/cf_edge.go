package center

// 本文件负责中心边缘接入：边缘状态、真实 IP 采信、中心主机名来源放行与对应中间件。

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

const (
	cfEdgeHostsCacheTTL  = 30 * time.Second
	cfEdgeRefreshTimeout = 10 * time.Second
)

var (
	errEdgeOriginForbidden  = errors.New("edge_origin_forbidden")
	errEdgeHostsUnavailable = errors.New("edge_hosts_unavailable")
	errEdgeGatesUnavailable = errors.New("edge_gates_unavailable")
)

type cfEdgeState struct {
	ranges   atomic.Pointer[cfRangeSet]
	rangesMu sync.Mutex

	mu                  sync.Mutex
	refreshTimeout      time.Duration
	hosts               []string
	hostsLoaded         bool
	hostsAt             time.Time
	hostsRetryAt        time.Time
	hostsFailCount      int
	hostsGen            uint64
	hostsFlight         singleflight.Group
	gateDir             *gateIPDirectory
	gateLoaded          bool
	gateAt              time.Time
	gateRetryAt         time.Time
	gateFailCount       int
	gateGen             uint64
	gateResolveFailures []gateResolveFailure
	gateResolveFailedAt time.Time
	gateFlight          singleflight.Group
}

// invalidateCFEdge 在中心接入配置写入后清掉 cfEdgeHosts 结果的缓存。
func (s *Server) invalidateCFEdge() {
	s.cfEdge.mu.Lock()
	s.cfEdge.hosts = nil
	s.cfEdge.hostsLoaded = false
	s.cfEdge.hostsAt = time.Time{}
	s.cfEdge.hostsRetryAt = time.Time{}
	s.cfEdge.hostsFailCount = 0
	s.cfEdge.hostsGen++
	s.cfEdge.mu.Unlock()
}

func (s *Server) edgeRefreshTimeout() time.Duration {
	s.cfEdge.mu.Lock()
	d := s.cfEdge.refreshTimeout
	s.cfEdge.mu.Unlock()
	if d > 0 {
		return d
	}
	return cfEdgeRefreshTimeout
}

// edgePeer 按与 clientIP 一致的规则提取直连或经本机回环反代转发的对端地址。
// 经回环反代时若转发头含非法 IP 且无合法 X-Real-IP，返回无效地址以防误判为回环直连。
func edgePeer(r *http.Request) netip.Addr {
	return forwardedPeerAddr(r, false)
}

// normalizeEdgeHost 去掉端口、末尾点号与 IPv6 方括号并统一小写，用于中心主机名精确比对。
func normalizeEdgeHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "[") {
		end := strings.IndexByte(h, ']')
		if end < 0 {
			return ""
		}
		h = h[1:end]
	} else if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

func hostInList(host string, hosts []string) bool {
	norm := normalizeEdgeHost(host)
	if norm == "" || len(hosts) == 0 {
		return false
	}
	for _, h := range hosts {
		if normalizeEdgeHost(h) == norm {
			return true
		}
	}
	return false
}

func edgeAllowed(host string, peer netip.Addr, hosts []string, gateIPs []netip.Addr, ranges *cfRangeSet) bool {
	if !hostInList(host, hosts) {
		return true
	}
	if !peer.IsValid() {
		return false
	}
	peer = peer.Unmap()
	if peer.IsLoopback() || ranges.contains(peer) {
		return true
	}
	for _, gip := range gateIPs {
		if gip.IsValid() && gip.Unmap() == peer {
			return true
		}
	}
	return false
}

type edgeHostsResult struct {
	hosts []string
	known bool
	err   error
}

func (s *Server) cachedCFEdgeHosts(ctx context.Context) ([]string, error) {
	now := time.Now()
	s.cfEdge.mu.Lock()
	if !s.cfEdge.hostsRetryAt.IsZero() {
		if now.Before(s.cfEdge.hostsRetryAt) {
			loaded := s.cfEdge.hostsLoaded
			var out []string
			if loaded {
				out = append([]string(nil), s.cfEdge.hosts...)
			}
			s.cfEdge.mu.Unlock()
			if loaded {
				return out, nil
			}
			return nil, errEdgeHostsUnavailable
		}
	} else if s.cfEdge.hostsLoaded && !s.cfEdge.hostsAt.IsZero() && now.Sub(s.cfEdge.hostsAt) < cfEdgeHostsCacheTTL {
		out := append([]string(nil), s.cfEdge.hosts...)
		s.cfEdge.mu.Unlock()
		return out, nil
	}
	s.cfEdge.mu.Unlock()

	refreshCtx, cancelRefresh := context.WithTimeout(context.WithoutCancel(ctx), s.edgeRefreshTimeout())
	defer cancelRefresh()
	v, _, _ := s.cfEdge.hostsFlight.Do("edge-hosts", func() (any, error) {
		now := time.Now()
		s.cfEdge.mu.Lock()
		if !s.cfEdge.hostsRetryAt.IsZero() {
			if now.Before(s.cfEdge.hostsRetryAt) {
				loaded := s.cfEdge.hostsLoaded
				var out []string
				if loaded {
					out = append([]string(nil), s.cfEdge.hosts...)
				}
				s.cfEdge.mu.Unlock()
				if loaded {
					return edgeHostsResult{hosts: out, known: true}, nil
				}
				return edgeHostsResult{err: errEdgeHostsUnavailable}, nil
			}
		} else if s.cfEdge.hostsLoaded && !s.cfEdge.hostsAt.IsZero() && now.Sub(s.cfEdge.hostsAt) < cfEdgeHostsCacheTTL {
			out := append([]string(nil), s.cfEdge.hosts...)
			s.cfEdge.mu.Unlock()
			return edgeHostsResult{hosts: out, known: true}, nil
		}
		gen := s.cfEdge.hostsGen
		s.cfEdge.mu.Unlock()

		var (
			raw []string
			err error
		)
		if s.cfEdgeHostsFn != nil {
			raw, err = s.cfEdgeHostsFn(refreshCtx)
		} else if _, ready := s.storeSnapshot(); ready {
			raw, err = s.cfEdgeHosts(refreshCtx)
		} else {
			// store 未就绪时不置 loaded、不缓存空值，也不进入退避，以便就绪后立即可读。
			s.cfEdge.mu.Lock()
			loaded := s.cfEdge.hostsLoaded
			var out []string
			if loaded {
				out = append([]string(nil), s.cfEdge.hosts...)
			}
			s.cfEdge.mu.Unlock()
			if loaded {
				return edgeHostsResult{hosts: out, known: true}, nil
			}
			return edgeHostsResult{err: errEdgeHostsUnavailable}, nil
		}
		if err != nil {
			operationStage(refreshCtx, "cf.edge.hosts_unavailable")(err)
			s.cfEdge.mu.Lock()
			if s.cfEdge.hostsGen == gen {
				backoff := gateIPsBackoff(s.cfEdge.hostsFailCount)
				s.cfEdge.hostsFailCount++
				s.cfEdge.hostsRetryAt = time.Now().Add(backoff)
			}
			loaded := s.cfEdge.hostsLoaded
			var out []string
			if loaded {
				out = append([]string(nil), s.cfEdge.hosts...)
			}
			s.cfEdge.mu.Unlock()
			if loaded {
				return edgeHostsResult{hosts: out, known: true}, nil
			}
			return edgeHostsResult{err: err}, nil
		}
		hosts := make([]string, 0, len(raw))
		for _, h := range raw {
			if norm := normalizeEdgeHost(h); norm != "" {
				hosts = append(hosts, norm)
			}
		}
		s.cfEdge.mu.Lock()
		if s.cfEdge.hostsGen == gen {
			s.cfEdge.hosts = hosts
			s.cfEdge.hostsLoaded = true
			s.cfEdge.hostsAt = time.Now()
			s.cfEdge.hostsRetryAt = time.Time{}
			s.cfEdge.hostsFailCount = 0
		}
		s.cfEdge.mu.Unlock()
		return edgeHostsResult{hosts: append([]string(nil), hosts...), known: true}, nil
	})
	res, ok := v.(edgeHostsResult)
	if !ok {
		return nil, errEdgeHostsUnavailable
	}
	if !res.known {
		if res.err != nil {
			return nil, res.err
		}
		return nil, errEdgeHostsUnavailable
	}
	return append([]string(nil), res.hosts...), nil
}

// cfRealIPMiddleware 只在请求经本机回环反代转发且对端落在 CF 段、CF-Connecting-IP 合法时改写转发头；
// 其他情况一律删除 CF-Connecting-IP，防止下游读取伪造值。
func (s *Server) cfRealIPMiddleware(c *gin.Context) {
	peer := edgePeer(c.Request)
	ranges := s.cfRanges(c.Request.Context())
	if fromLocalProxy(c.Request) && peer.IsValid() && ranges.contains(peer) {
		if cfIP := parseValidAddr(c.GetHeader("CF-Connecting-IP")); cfIP.IsValid() {
			c.Request.Header.Set("X-Forwarded-For", cfIP.String())
			c.Request.Header.Set("X-Real-IP", cfIP.String())
			c.Set("edge_peer", peer)
			c.Set("edge_via_cf", true)
			c.Next()
			return
		}
	}
	c.Request.Header.Del("CF-Connecting-IP")
	c.Next()
}

// cfEdgeOriginMiddleware 对已登记在 cfEdgeHosts 的中心主机名限制来源为 CF 段、活跃 Gate IP 或回环地址。
func (s *Server) cfEdgeOriginMiddleware(c *gin.Context) {
	host := normalizeEdgeHost(requestHost(c.Request))
	hosts, err := s.cachedCFEdgeHosts(c.Request.Context())
	if err != nil {
		// 失败开放：避免配置存储瞬时抖动把整个中心控制台与 Gate 心跳锁死。
		operationStage(c.Request.Context(), "cf.edge.hosts_unavailable", "host", host)(err)
		c.Next()
		return
	}
	if !hostInList(host, hosts) {
		c.Next()
		return
	}
	var peer netip.Addr
	if v, ok := c.Get("edge_peer"); ok {
		if p, ok := v.(netip.Addr); ok {
			peer = p
		}
	}
	if !peer.IsValid() {
		peer = edgePeer(c.Request)
	}
	ranges := s.cfRanges(c.Request.Context())
	if edgeAllowed(host, peer, hosts, nil, ranges) {
		c.Next()
		return
	}
	gateIPs, known := s.cachedGateIPs(c.Request.Context())
	if !known {
		// 失败开放：冷启动从未成功加载过 Gate 列表时，避免把合法 Gate 心跳拦成 403。
		operationStage(c.Request.Context(), "cf.edge.gates_unavailable", "host", host)(errEdgeGatesUnavailable)
		c.Next()
		return
	}
	if edgeAllowed(host, peer, hosts, gateIPs, ranges) {
		c.Next()
		return
	}
	peerStr := "unknown"
	if peer.IsValid() {
		peerStr = peer.String()
	}
	c.Set("edge_blocked", "origin_forbidden")
	c.Set("edge_peer", peer)
	operationStage(c.Request.Context(), "cf.edge.block", "peer", peerStr, "host", host, "reason", "origin_forbidden")(errEdgeOriginForbidden)
	failDetail(c, http.StatusForbidden, "edge_origin_forbidden", "该地址只接受经 Cloudflare 的访问", nil)
}

package center

import (
	"container/list"
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/geoip"
)

const (
	resolveCacheMaxEntries = 4096
	resolveCacheTTL        = 10 * time.Minute
)

// IP 定位：链路页把 VPS 与出口放到地图上。数据来自 DB-IP Lite（中心每月下载一次）；
// 域名先解析再查；查不到时如实显示「位置未知」，不放到默认坐标上。

type geoLocator interface {
	Lookup(ip string) (geoip.Location, bool)
	Status() geoip.Status
}

func (s *Server) geoDB() geoLocator {
	if s.GeoDB != nil {
		return s.GeoDB
	}
	s.geoOnce.Do(func() { s.geo = geoip.OpenBackground(filepath.Join(s.dataDir(), "geoip")) })
	return s.geo
}

// RefreshGeoIP 在数据缺失或过期时后台下载（维护任务每分钟调用，失败 6 小时内不重试）。
func (s *Server) RefreshGeoIP(ctx context.Context, now time.Time) {
	if s.GeoDB != nil || ctx.Err() != nil {
		return
	}
	db := s.geoDB().(*geoip.DB)
	s.startBG(func(bg context.Context) {
		_ = db.Refresh(bg, now)
	})
}

// geoPlace 是地图上的一个位置；Known 为假时 Why 写明原因。
type geoPlace struct {
	Known bool `json:"known"`
	geoip.Location
	Why string `json:"why,omitempty"`
}

type hostResolveCache struct {
	mu      sync.Mutex
	maxSize int
	ttl     time.Duration
	entries map[string]*list.Element
	order   *list.List // front = 最近访问，back = 最旧
}

type resolvedEntry struct {
	host string
	ip   string
	at   time.Time
}

func (c *hostResolveCache) initLocked() {
	if c.maxSize <= 0 {
		c.maxSize = resolveCacheMaxEntries
	}
	if c.ttl <= 0 {
		c.ttl = resolveCacheTTL
	}
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
		c.order = list.New()
	}
}

func (c *hostResolveCache) get(host string, now time.Time) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	el, ok := c.entries[host]
	if !ok {
		return "", false
	}
	ent := el.Value.(*resolvedEntry)
	if now.Sub(ent.at) >= c.ttl {
		c.order.Remove(el)
		delete(c.entries, host)
		return "", false
	}
	c.order.MoveToFront(el)
	return ent.ip, true
}

func (c *hostResolveCache) put(host, ip string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	if el, ok := c.entries[host]; ok {
		ent := el.Value.(*resolvedEntry)
		ent.ip = ip
		ent.at = now
		c.order.MoveToFront(el)
		return
	}
	for c.order.Len() >= c.maxSize {
		back := c.order.Back()
		if back == nil {
			break
		}
		old := back.Value.(*resolvedEntry)
		delete(c.entries, old.host)
		c.order.Remove(back)
	}
	c.entries[host] = c.order.PushFront(&resolvedEntry{host: host, ip: ip, at: now})
}

func (c *hostResolveCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// resolveHost 把域名解析成第一个公网 IP（按 Server 有界 LRU 缓存 10 分钟）；IP 原样返回。
func (s *Server) resolveHost(ctx context.Context, host string) string {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" || net.ParseIP(host) != nil {
		return host
	}
	now := time.Now()
	if ip, ok := s.resolveCache.get(host, now); ok {
		return ip
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ip := ""
	if ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host); err == nil {
		for _, x := range ips {
			if publicAddr(x) {
				ip = x.String()
				break
			}
		}
	}
	s.resolveCache.put(host, ip, time.Now())
	return ip
}

// locate 查询一个地址（IP 或域名）的位置。
func (s *Server) locate(ctx context.Context, host string) geoPlace {
	if strings.TrimSpace(host) == "" {
		return geoPlace{Why: "没有地址"}
	}
	db := s.geoDB()
	if st := db.Status(); !st.Ready {
		return geoPlace{Why: firstNonEmpty(st.Error, "IP 定位数据还没有下载")}
	}
	ip := s.resolveHost(ctx, host)
	if ip == "" {
		return geoPlace{Why: host + " 解析不到公网地址"}
	}
	if !publicAddr(net.ParseIP(ip)) {
		return geoPlace{Why: ip + " 不是公网地址"}
	}
	loc, ok := db.Lookup(ip)
	if !ok {
		return geoPlace{Location: geoip.Location{IP: ip}, Why: "定位数据里没有 " + ip}
	}
	return geoPlace{Known: true, Location: loc}
}

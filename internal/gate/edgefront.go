package gate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	edgeHCHitMaxBytes       = int64(64 << 10)
	edgeStalledMinBytes     = int64(4 << 10)
	edgeHCHitMaxDuration    = 10 * time.Second
	edgeActiveSliceGapMax   = 2 * time.Second
	edgeActiveFirstSliceMin = time.Millisecond
	edgeFrontLiveActiveTTL  = 10 * time.Second // 与中心 liveStale 一致（5 × liveEvery）
	maxEdgeObsBuckets       = 4096
	maxEdgeObsLinkTags      = 64
	maxActiveEdgeConns      = 16384

	edgeFallbackIndexHTML    = "<!DOCTYPE html>\n<html lang=\"en\">\n<head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>Welcome</title><style>body{font-family:system-ui,-apple-system,sans-serif;max-width:42rem;margin:4rem auto;padding:0 1.25rem;color:#222;line-height:1.6}</style></head>\n<body><h1>Welcome</h1><p>This site is online.</p></body>\n</html>\n"
	edgeFallbackNotFoundHTML = "<!DOCTYPE html>\n<html lang=\"en\">\n<head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>404 Not Found</title><style>body{font-family:system-ui,-apple-system,sans-serif;max-width:42rem;margin:4rem auto;padding:0 1.25rem;color:#222;line-height:1.6}</style></head>\n<body><h1>404 Not Found</h1><p>The requested resource could not be found.</p></body>\n</html>\n"
)

var coloPattern = regexp.MustCompile(`^[A-Z0-9]{2,16}$`)

type edgeFrontBindError struct {
	port int
	err  error
}

func (e *edgeFrontBindError) Error() string {
	return fmt.Sprintf("edgefront bind port %d: %v", e.port, e.err)
}

func (e *edgeFrontBindError) Unwrap() error { return e.err }

type compiledEdgeRoute struct {
	route           contracts.EdgeFrontRoute
	normPathPrefix  string
	normLinkPrefix  string
	origPath        string
	origPathRoot    bool
	normOrigService string
}

func (c compiledEdgeRoute) matchLen() int {
	if c.route.Direct {
		if c.route.Transport == contracts.EdgeTransportGRPC {
			return len(c.normOrigService)
		}
		return len(c.origPath)
	}
	return max(len(c.normPathPrefix), len(c.normLinkPrefix))
}

type edgeListenerState struct {
	cert      *tls.Certificate
	certID    int64
	certSum   string
	snis      []string
	routes    []compiledEdgeRoute
	trustedCF []netip.Prefix
}

type edgeFrontListener struct {
	port   int
	certID int64
	rawLn  net.Listener
	srv    *http.Server
	state  atomic.Pointer[edgeListenerState]
	done   chan struct{}
}

type edgeFrontService struct {
	certsDir     string
	netbucketDir string
	listenHost   string // 生产为空（0.0.0.0）；仅单测覆盖为 127.0.0.1
	nowFn        func() time.Time
	errLog       *log.Logger

	mu        sync.Mutex
	listeners map[int]*edgeFrontListener
	cfg       *contracts.EdgeFrontConfig

	cacheMu sync.RWMutex
	cache   *netbucket.VIndexCache

	geoDBDir string
	geoDB    *gateGeoDB
	liveGeo  *clientGeoAggregator
	batchGeo *clientGeoAggregator

	activeMu        sync.Mutex
	activeConns     map[uint64]*activeEdgeConn
	activeSeq       atomic.Uint64
	activeLiveAt    time.Time
	activeBatchAt   time.Time
	activeDropped   int64
	activeTruncated bool

	h2cTransport   *http2.Transport
	http1Transport *http.Transport
	obs            *edgeObsAggregator
}

// activeEdgeConn 在连接存续期间仅持 clientHash（HMAC-SHA256 64 位），零明文 IP。
// 通过 liveLast*/batchLast* 两个独立水位实现长连接周期实时采样与关闭尾段结算，杜绝重复计数。
type activeEdgeConn struct {
	id            uint64
	via           string
	nodeID        int64
	linkTag       string
	colo          string
	geo           contracts.ClientGeoKey
	clientHash    uint64
	up            atomic.Int64
	down          atomic.Int64
	failed        atomic.Bool
	lastSeen      atomic.Int64
	liveLastUp    int64
	liveLastDown  int64
	liveFailed    bool
	batchLastUp   int64
	batchLastDown int64
	batchFailed   bool
}

type byteCountReader struct {
	src     io.ReadCloser
	counter *atomic.Int64
	conn    *activeEdgeConn
	nowFn   func() time.Time
}

func (br *byteCountReader) Read(p []byte) (int, error) {
	n, err := br.src.Read(p)
	if n > 0 {
		br.counter.Add(int64(n))
		if br.conn != nil && br.nowFn != nil {
			br.conn.lastSeen.Store(br.nowFn().UTC().UnixNano())
		}
	}
	return n, err
}

func (br *byteCountReader) Close() error {
	return br.src.Close()
}

func newEdgeFrontService(certsDir, netbucketDir, listenHost string) *edgeFrontService {
	h2cDialer := &net.Dialer{Timeout: 5 * time.Second}
	return &edgeFrontService{
		certsDir:     certsDir,
		netbucketDir: netbucketDir,
		listenHost:   listenHost,
		nowFn:        time.Now,
		errLog:       log.New(io.Discard, "", 0),
		listeners:    map[int]*edgeFrontListener{},
		geoDB:        newGateGeoDB(""),
		liveGeo:      newClientGeoAggregator(contracts.MaxClientGeoAggEntries),
		batchGeo:     newClientGeoAggregator(contracts.MaxClientGeoAggEntries),
		activeConns:  map[uint64]*activeEdgeConn{},
		h2cTransport: &http2.Transport{
			AllowHTTP: true,
			DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
				return h2cDialer.DialContext(ctx, network, addr)
			},
		},
		http1Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			ResponseHeaderTimeout: 30 * time.Second,
			DisableCompression:    true,
			MaxIdleConns:          256,
			MaxIdleConnsPerHost:   128,
			WriteBufferSize:       128 << 10,
			ReadBufferSize:        128 << 10,
		},
		obs: newEdgeObsAggregator(),
	}
}

func (s *edgeFrontService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *edgeFrontService) ReloadNetbucket(dir string) {
	if dir == "" {
		dir = s.netbucketDir
	}
	if dir == "" {
		return
	}
	next := netbucket.OpenDir(dir)
	s.cacheMu.Lock()
	old := s.cache
	s.cache = next
	s.cacheMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	if s.geoDB != nil {
		s.geoDB.SetNetbucket(next)
	}
}

func (s *edgeFrontService) ReloadGeoIP(dir string) error {
	if strings.TrimSpace(dir) != "" {
		s.geoDBDir = dir
	}
	if s.geoDB == nil {
		s.geoDB = newGateGeoDB(s.geoDBDir)
	} else if s.geoDBDir != "" {
		s.geoDB.mu.Lock()
		s.geoDB.dir = s.geoDBDir
		s.geoDB.mu.Unlock()
	}
	s.cacheMu.RLock()
	nb := s.cache
	s.cacheMu.RUnlock()
	s.geoDB.SetNetbucket(nb)
	return s.geoDB.Reload()
}

func (s *edgeFrontService) registerActiveEdgeConn(via string, nodeID int64, linkTag, colo string, geo contracts.ClientGeoKey, clientHash uint64, started time.Time) *activeEdgeConn {
	if clientHash == 0 || nodeID <= 0 {
		return nil
	}
	id := s.activeSeq.Add(1)
	conn := &activeEdgeConn{
		id:         id,
		via:        via,
		nodeID:     nodeID,
		linkTag:    linkTag,
		colo:       colo,
		geo:        geo,
		clientHash: clientHash,
	}
	conn.lastSeen.Store(started.UTC().UnixNano())
	s.activeMu.Lock()
	if len(s.activeConns) >= maxActiveEdgeConns {
		s.activeDropped++
		s.activeTruncated = true
		s.activeMu.Unlock()
		return nil
	}
	if s.activeConns == nil {
		s.activeConns = map[uint64]*activeEdgeConn{}
	}
	s.activeConns[id] = conn
	s.activeMu.Unlock()
	return conn
}

func (s *edgeFrontService) settleEdgeConnLocked(c *activeEdgeConn, now time.Time, liveOnly, drainOnly bool) {
	curUp := c.up.Load()
	curDown := c.down.Load()
	curFailed := c.failed.Load()
	seenAt := time.Unix(0, c.lastSeen.Load()).UTC()
	if seenAt.IsZero() || seenAt.Before(now.Add(-time.Hour)) {
		seenAt = now
	}
	if !drainOnly && s.liveGeo != nil {
		du := max(int64(0), curUp-c.liveLastUp)
		dd := max(int64(0), curDown-c.liveLastDown)
		var errs int64
		if curFailed && !c.liveFailed {
			errs = 1
			c.liveFailed = true
		}
		c.liveLastUp = curUp
		c.liveLastDown = curDown
		s.liveGeo.Record(contracts.ClientGeoSourceEdgeFront, c.via, c.nodeID, "", c.linkTag, c.geo, c.clientHash, true, du, dd, errs, 0, c.colo, seenAt)
	}
	if !liveOnly && s.batchGeo != nil {
		du := max(int64(0), curUp-c.batchLastUp)
		dd := max(int64(0), curDown-c.batchLastDown)
		var errs int64
		if curFailed && !c.batchFailed {
			errs = 1
			c.batchFailed = true
		}
		c.batchLastUp = curUp
		c.batchLastDown = curDown
		s.batchGeo.Record(contracts.ClientGeoSourceEdgeFront, c.via, c.nodeID, "", c.linkTag, c.geo, c.clientHash, true, du, dd, errs, 0, c.colo, seenAt)
	}
}

func (s *edgeFrontService) liveObserverActiveLocked(now time.Time) bool {
	if s.activeLiveAt.IsZero() {
		return false
	}
	if now.IsZero() {
		now = s.now().UTC()
	}
	age := now.UTC().Sub(s.activeLiveAt)
	return age >= -time.Second && age <= edgeFrontLiveActiveTTL
}

func (s *edgeFrontService) finishActiveEdgeConn(c *activeEdgeConn, failed bool, lowGoodput int64, now time.Time) {
	if c == nil {
		return
	}
	if failed {
		c.failed.Store(true)
	}
	c.lastSeen.Store(now.UTC().UnixNano())
	s.activeMu.Lock()
	delete(s.activeConns, c.id)
	liveActive := s.liveObserverActiveLocked(now)
	s.settleEdgeConnLocked(c, now, false, !liveActive)
	if lowGoodput > 0 {
		if liveActive && s.liveGeo != nil {
			s.liveGeo.Record(contracts.ClientGeoSourceEdgeFront, c.via, c.nodeID, "", c.linkTag, c.geo, c.clientHash, true, 0, 0, 0, lowGoodput, c.colo, now)
		}
		if s.batchGeo != nil {
			s.batchGeo.Record(contracts.ClientGeoSourceEdgeFront, c.via, c.nodeID, "", c.linkTag, c.geo, c.clientHash, true, 0, 0, 0, lowGoodput, c.colo, now)
		}
	}
	s.activeMu.Unlock()
}

func (s *edgeFrontService) collectEdgeClientGeo(live bool) contracts.EdgeFrontClientGeoReply {
	now := s.now().UTC()
	s.activeMu.Lock()
	var windowMS int64
	var resuming bool
	if live {
		if !s.activeLiveAt.IsZero() {
			if s.liveObserverActiveLocked(now) {
				windowMS = now.Sub(s.activeLiveAt).Milliseconds()
			} else {
				resuming = true
			}
		}
		s.activeLiveAt = now
		if windowMS <= 0 {
			windowMS = contracts.ClientGeoLiveWindowMS
		}
	} else {
		if !s.activeBatchAt.IsZero() {
			windowMS = now.Sub(s.activeBatchAt).Milliseconds()
		}
		s.activeBatchAt = now
		if windowMS <= 0 {
			windowMS = contracts.ClientGeoBatchWindowMS
		}
	}
	if windowMS > contracts.MaxClientGeoWindowMS {
		windowMS = contracts.MaxClientGeoWindowMS
	}
	if live && resuming {
		// 观察者中断超过活跃窗口后恢复：丢弃陈旧 live 残余并将存续连接 live 水位推进到当前值，避免空闲积压形成假突发。
		for _, c := range s.activeConns {
			c.liveLastUp = c.up.Load()
			c.liveLastDown = c.down.Load()
			c.liveFailed = c.failed.Load()
		}
		if s.liveGeo != nil {
			_, _, _ = s.liveGeo.Drain()
		}
	} else {
		for _, c := range s.activeConns {
			s.settleEdgeConnLocked(c, now, live, !live)
		}
	}
	activeDrop := s.activeDropped
	activeTrunc := s.activeTruncated
	s.activeDropped = 0
	s.activeTruncated = false
	s.activeMu.Unlock()

	agg := s.batchGeo
	if live {
		agg = s.liveGeo
	}
	var samples []contracts.ClientGeoSample
	var dropped int64
	var truncated bool
	if agg != nil {
		samples, dropped, truncated = agg.Drain()
	}
	return contracts.EdgeFrontClientGeoReply{
		WindowMS:  windowMS,
		Samples:   samples,
		Dropped:   dropped + activeDrop,
		Truncated: truncated || activeTrunc,
		DBReady:   s.geoDB != nil && s.geoDB.Ready(),
	}
}

func (s *edgeFrontService) LiveClientGeo() contracts.EdgeFrontClientGeoReply {
	return s.collectEdgeClientGeo(true)
}

func (s *edgeFrontService) DrainClientGeo() contracts.EdgeFrontClientGeoReply {
	return s.collectEdgeClientGeo(false)
}

func (s *edgeFrontService) SetNetbucketCache(c *netbucket.VIndexCache) {
	s.cacheMu.Lock()
	old := s.cache
	s.cache = c
	s.cacheMu.Unlock()
	if old != nil && old != c {
		_ = old.Close()
	}
}

func (s *edgeFrontService) lookupBucket(rawIP string) string {
	rawIP = strings.TrimSpace(rawIP)
	if rawIP == "" {
		return netbucket.BucketUnknown
	}
	s.cacheMu.RLock()
	cache := s.cache
	s.cacheMu.RUnlock()
	if cache == nil {
		return netbucket.BucketUnknown
	}
	return cache.Lookup(rawIP)
}

func (s *edgeFrontService) HeldPorts() map[int]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int]bool, len(s.listeners))
	for port := range s.listeners {
		out[port] = true
	}
	return out
}

func (s *edgeFrontService) DrainObs() []contracts.EdgeObsBucketReport {
	if s.obs == nil {
		return nil
	}
	return s.obs.Drain()
}

func (s *edgeFrontService) Close() {
	s.mu.Lock()
	listeners := s.listeners
	s.listeners = map[int]*edgeFrontListener{}
	s.cfg = nil
	s.mu.Unlock()
	for _, ln := range listeners {
		closeEdgeFrontListener(ln)
	}
	s.SetNetbucketCache(nil)
	if s.geoDB != nil {
		s.geoDB.Close()
	}
}

func closeEdgeFrontListener(ln *edgeFrontListener) {
	if ln == nil {
		return
	}
	if ln.srv != nil {
		_ = ln.srv.Close()
	}
	if ln.rawLn != nil {
		_ = ln.rawLn.Close()
	}
	if ln.done != nil {
		select {
		case <-ln.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func cloneEdgeFrontConfig(cfg *contracts.EdgeFrontConfig) *contracts.EdgeFrontConfig {
	if cfg == nil {
		return nil
	}
	cp := *cfg
	cp.TrustedCloudflare = append([]string(nil), cfg.TrustedCloudflare...)
	cp.Listeners = make([]contracts.EdgeFrontListener, len(cfg.Listeners))
	for i, l := range cfg.Listeners {
		lc := l
		lc.SNIs = append([]string(nil), l.SNIs...)
		lc.Routes = append([]contracts.EdgeFrontRoute(nil), l.Routes...)
		cp.Listeners[i] = lc
	}
	return &cp
}

func parseTrustedCloudflare(raw []string) ([]netip.Prefix, error) {
	if len(raw) == 0 {
		return contracts.DefaultCloudflarePrefixes(), nil
	}
	out := make([]netip.Prefix, 0, len(raw))
	for _, item := range raw {
		p, err := netip.ParsePrefix(strings.TrimSpace(item))
		if err != nil {
			return nil, errors.New("edge_front_trusted_cloudflare_invalid")
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func loadEdgeFrontCert(certsDir string, certID int64) (*tls.Certificate, string, error) {
	crtPath := filepath.Join(certsDir, strconv.FormatInt(certID, 10)+".crt")
	keyPath := filepath.Join(certsDir, strconv.FormatInt(certID, 10)+".key")
	cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil {
		return nil, "", fmt.Errorf("edgefront 证书 %d 不可读: %w", certID, err)
	}
	if len(cert.Certificate) == 0 {
		return nil, "", fmt.Errorf("edgefront 证书 %d 缺少证书链", certID)
	}
	if cert.Leaf == nil {
		leaf, parseErr := x509.ParseCertificate(cert.Certificate[0])
		if parseErr != nil {
			return nil, "", fmt.Errorf("edgefront 证书 %d 无效: %w", certID, parseErr)
		}
		cert.Leaf = leaf
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return &cert, hex.EncodeToString(sum[:]), nil
}

func normalizeSNIs(snis []string) []string {
	if len(snis) == 0 {
		return nil
	}
	out := make([]string, 0, len(snis))
	for _, s := range snis {
		n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

func compileEdgeRoutes(routes []contracts.EdgeFrontRoute) []compiledEdgeRoute {
	out := make([]compiledEdgeRoute, 0, len(routes))
	for _, r := range routes {
		origPath, origPathRoot := preserveOrigPath(r.OrigPath)
		out = append(out, compiledEdgeRoute{
			route:           r,
			normPathPrefix:  normalizePathPrefix(r.PathPrefix),
			normLinkPrefix:  strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(r.LinkTagPrefix), "/"), "-"),
			origPath:        origPath,
			origPathRoot:    origPathRoot,
			normOrigService: strings.Trim(strings.TrimSpace(r.OrigServiceName), "/"),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].route.Direct != out[j].route.Direct {
			return !out[i].route.Direct
		}
		return out[i].matchLen() > out[j].matchLen()
	})
	return out
}

// preserveOrigPath 拆分传输路径保真与根路径安全判定：保留客户端订阅约定的合法尾斜杠，同时用 path.Clean 识别根等价路径。
func preserveOrigPath(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = strings.TrimSpace(p[:i])
	}
	if p == "" {
		return "", true
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p, path.Clean(p) == "/"
}

func normalizePathPrefix(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p != "/" {
		p = strings.TrimRight(p, "/")
	}
	return p
}

func (s *edgeFrontService) ReloadCerts() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ln := range s.listeners {
		cur := ln.state.Load()
		if cur == nil {
			continue
		}
		cert, sum, err := loadEdgeFrontCert(s.certsDir, ln.certID)
		if err != nil {
			return err
		}
		if sum == cur.certSum {
			continue
		}
		next := *cur
		next.cert = cert
		next.certSum = sum
		ln.state.Store(&next)
	}
	return nil
}

// ValidateConfig 仅校验配置合法性与证书可读性，不改变正在运行的监听。
func (s *edgeFrontService) ValidateConfig(cfg *contracts.EdgeFrontConfig) error {
	if cfg == nil || len(cfg.Listeners) == 0 {
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if _, err := parseTrustedCloudflare(cfg.TrustedCloudflare); err != nil {
		return err
	}
	seenPorts := map[int]bool{}
	for _, l := range cfg.Listeners {
		if seenPorts[l.Port] {
			return fmt.Errorf("edgefront listener port %d duplicate", l.Port)
		}
		seenPorts[l.Port] = true
		if _, _, err := loadEdgeFrontCert(s.certsDir, l.CertID); err != nil {
			return err
		}
		for _, r := range l.Routes {
			if r.BackendPort == l.Port {
				return fmt.Errorf("edgefront listener port %d conflicts with backend port", l.Port)
			}
		}
	}
	return nil
}

// Apply 原子应用新 EdgeFront 配置：先全量校验与预绑定新端口，任一步失败均保持旧监听不受影响。
func (s *edgeFrontService) Apply(cfg *contracts.EdgeFrontConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if cfg == nil || len(cfg.Listeners) == 0 {
		old := s.listeners
		s.listeners = map[int]*edgeFrontListener{}
		s.cfg = cloneEdgeFrontConfig(cfg)
		for _, ln := range old {
			closeEdgeFrontListener(ln)
		}
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	trustedCF, err := parseTrustedCloudflare(cfg.TrustedCloudflare)
	if err != nil {
		return err
	}

	type preparedListener struct {
		port   int
		certID int64
		state  *edgeListenerState
		rawLn  net.Listener
	}
	prepared := make([]preparedListener, 0, len(cfg.Listeners))
	seenPorts := map[int]bool{}
	for _, l := range cfg.Listeners {
		if seenPorts[l.Port] {
			return fmt.Errorf("edgefront listener port %d duplicate", l.Port)
		}
		seenPorts[l.Port] = true
		for _, r := range l.Routes {
			if r.BackendPort == l.Port {
				return fmt.Errorf("edgefront listener port %d conflicts with backend port", l.Port)
			}
		}
		cert, sum, err := loadEdgeFrontCert(s.certsDir, l.CertID)
		if err != nil {
			return err
		}
		prepared = append(prepared, preparedListener{
			port:   l.Port,
			certID: l.CertID,
			state: &edgeListenerState{
				cert:      cert,
				certID:    l.CertID,
				certSum:   sum,
				snis:      normalizeSNIs(l.SNIs),
				routes:    compileEdgeRoutes(l.Routes),
				trustedCF: trustedCF,
			},
		})
	}

	host := s.listenHost
	if host == "" {
		host = "0.0.0.0"
	}
	var openedNew []net.Listener
	cleanupNew := func() {
		for _, raw := range openedNew {
			_ = raw.Close()
		}
	}
	for i := range prepared {
		if _, exists := s.listeners[prepared[i].port]; exists {
			continue
		}
		rawLn, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(prepared[i].port)))
		if err != nil {
			cleanupNew()
			return &edgeFrontBindError{port: prepared[i].port, err: err}
		}
		prepared[i].rawLn = rawLn
		openedNew = append(openedNew, rawLn)
	}

	wantPorts := make(map[int]bool, len(prepared))
	for _, p := range prepared {
		wantPorts[p.port] = true
	}
	for port, ln := range s.listeners {
		if !wantPorts[port] {
			closeEdgeFrontListener(ln)
			delete(s.listeners, port)
		}
	}

	for _, p := range prepared {
		if existing, ok := s.listeners[p.port]; ok {
			existing.certID = p.certID
			existing.state.Store(p.state)
			continue
		}
		ln := &edgeFrontListener{
			port:   p.port,
			certID: p.certID,
			rawLn:  p.rawLn,
			done:   make(chan struct{}),
		}
		ln.state.Store(p.state)
		tlsCfg := &tls.Config{
			MinVersion: tls.VersionTLS12,
			NextProtos: []string{"h2", "http/1.1"},
			GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
				st := ln.state.Load()
				if st == nil || st.cert == nil {
					return nil, errors.New("edgefront certificate unavailable")
				}
				if len(st.snis) > 0 && !matchSNIList(hello.ServerName, st.snis) {
					return nil, errors.New("edgefront sni mismatch")
				}
				return st.cert, nil
			},
		}
		tlsLn := tls.NewListener(p.rawLn, tlsCfg)
		srv := &http.Server{
			Handler:           http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.serveHTTP(ln, w, r) }),
			ErrorLog:          s.errLog,
			ReadHeaderTimeout: 10 * time.Second,
		}
		_ = http2.ConfigureServer(srv, &http2.Server{
			MaxUploadBufferPerConnection: 4 << 20,
			MaxUploadBufferPerStream:     2 << 20,
			MaxReadFrameSize:             1 << 20,
		})
		ln.srv = srv
		s.listeners[p.port] = ln
		go func(l *edgeFrontListener, inner net.Listener) {
			defer close(l.done)
			_ = l.srv.Serve(inner)
		}(ln, tlsLn)
	}
	s.cfg = cloneEdgeFrontConfig(cfg)
	return nil
}

func matchSNIList(serverName string, patterns []string) bool {
	sni := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(serverName)), ".")
	if sni == "" {
		return false
	}
	for _, pat := range patterns {
		if sni == pat {
			return true
		}
		if strings.HasPrefix(pat, "*.") {
			suffix := pat[1:] // ".example.com"
			if strings.HasSuffix(sni, suffix) && len(sni) > len(suffix) {
				prefix := sni[:len(sni)-len(suffix)]
				if !strings.Contains(prefix, ".") {
					return true
				}
			}
		}
	}
	return false
}

func serveStaticFallback(w http.ResponseWriter, r *http.Request) {
	reqPath := r.URL.Path
	if reqPath == "" {
		reqPath = "/"
	}
	if (reqPath == "/" || reqPath == "/index.html") && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		writeStaticFallback(w, r.Method, http.StatusOK, edgeFallbackIndexHTML)
		return
	}
	writeStaticFallback(w, r.Method, http.StatusNotFound, edgeFallbackNotFoundHTML)
}

func writeStaticFallback(w http.ResponseWriter, method string, status int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(status)
	if method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func (s *edgeFrontService) serveHTTP(ln *edgeFrontListener, w http.ResponseWriter, r *http.Request) {
	st := ln.state.Load()
	if st == nil {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	route, linkTag, rewrittenPath, ok := matchEdgeFrontRoute(st.routes, r.URL.Path)
	if !ok {
		serveStaticFallback(w, r)
		return
	}

	trusted := isTrustedPeer(remoteAddrIP(r.RemoteAddr), st.trustedCF)
	var bucketID, colo string
	var geoKey contracts.ClientGeoKey
	var clientHash uint64
	var geoVia, geoLinkTag string
	if !route.Direct && trusted {
		// 仅对可信 Cloudflare 对端且非 Direct 路由读取 CF-Connecting-IP；查桶/查库并哈希后即弃用原 IP，零日志零落盘。
		cfIP := r.Header.Get("CF-Connecting-IP")
		bucketID = s.lookupBucket(cfIP)
		colo = parseCFRayColo(r.Header.Get("CF-Ray"))
		if linkTag != contracts.EdgeInternalProbeLinkTag {
			geoKey, clientHash, _ = s.geoDB.LookupAndHash(cfIP)
			geoVia = contracts.ClientGeoViaEdge
			geoLinkTag = linkTag
		}
	} else if route.Direct {
		// edge+direct 直连路由直接取 RemoteAddr 在栈内查库并哈希，避免与后端 Xray 127.0.0.1 双重盲区。
		peerIP := remoteAddrIP(r.RemoteAddr)
		if peerIP.IsValid() {
			geoKey, clientHash, _ = s.geoDB.LookupAndHash(peerIP.String())
			geoVia = contracts.ClientGeoViaDirect
		}
	}

	started := s.now()
	activeConn := s.registerActiveEdgeConn(geoVia, route.NodeID, geoLinkTag, colo, geoKey, clientHash, started)
	var bytesDown int64
	var activeDur time.Duration
	var failed bool

	switch route.Transport {
	case contracts.EdgeTransportWS, contracts.EdgeTransportHTTPUpgrade:
		if isUpgradeRequest(r) {
			bytesDown, activeDur, failed = s.forwardUpgradeWithConn(w, r, route.BackendPort, rewrittenPath, started, activeConn)
		} else {
			bytesDown, activeDur, failed = s.forwardHTTPWithConn(w, r, route.BackendPort, rewrittenPath, false, started, activeConn)
		}
	case contracts.EdgeTransportXHTTP, contracts.EdgeTransportGRPC:
		bytesDown, activeDur, failed = s.forwardHTTPWithConn(w, r, route.BackendPort, rewrittenPath, true, started, activeConn)
	default:
		http.Error(w, "unsupported transport", http.StatusBadGateway)
		failed = true
	}

	ended := s.now()
	var lowGoodput int64
	if !route.Direct && trusted && isBelowGoodput(bytesDown, activeDur.Milliseconds(), route.MinGoodputBps) {
		lowGoodput = 1
	}
	s.finishActiveEdgeConn(activeConn, failed, lowGoodput, ended)

	if !route.Direct && trusted && s.obs != nil && linkTag != contracts.EdgeInternalProbeLinkTag {
		s.obs.Record(route, bucketID, colo, linkTag, bytesDown, activeDur, failed, ended)
	}
}

func remoteAddrIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(host), "[]"))
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func isTrustedPeer(addr netip.Addr, prefixes []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func parseCFRayColo(cfRay string) string {
	cfRay = strings.TrimSpace(cfRay)
	idx := strings.LastIndexByte(cfRay, '-')
	if idx < 0 || idx+1 >= len(cfRay) {
		return ""
	}
	colo := strings.ToUpper(strings.TrimSpace(cfRay[idx+1:]))
	if !coloPattern.MatchString(colo) {
		return ""
	}
	return colo
}

func validLinkTag(tag string) bool {
	return tag != "" && len(tag) <= 64 && !strings.ContainsAny(tag, "/\\\r\n\x00")
}

func matchEdgeFrontRoute(routes []compiledEdgeRoute, reqPath string) (contracts.EdgeFrontRoute, string, string, bool) {
	if reqPath == "" {
		reqPath = "/"
	}
	for _, c := range routes {
		if c.route.Direct {
			switch c.route.Transport {
			case contracts.EdgeTransportWS, contracts.EdgeTransportHTTPUpgrade:
				if c.origPath != "" && !c.origPathRoot && reqPath == c.origPath {
					return c.route, "", reqPath, true
				}
			case contracts.EdgeTransportXHTTP:
				if c.origPath != "" && !c.origPathRoot {
					prefix := strings.TrimRight(c.origPath, "/") + "/"
					if reqPath == c.origPath || strings.HasPrefix(reqPath, prefix) {
						return c.route, "", reqPath, true
					}
				}
			case contracts.EdgeTransportGRPC:
				if c.normOrigService != "" && strings.HasPrefix(reqPath, "/"+c.normOrigService+"/") {
					return c.route, "", reqPath, true
				}
			}
			continue
		}

		if c.route.Transport == contracts.EdgeTransportGRPC {
			if c.normLinkPrefix == "" || !strings.HasPrefix(reqPath, "/") {
				continue
			}
			trimmed := strings.TrimPrefix(reqPath, "/")
			svcName, methodRest, hasSlash := strings.Cut(trimmed, "/")
			if !hasSlash || svcName == "" || methodRest == "" {
				continue
			}
			var matched bool
			var linkTag string
			if svcName == c.normLinkPrefix {
				matched = true
			} else if strings.HasPrefix(svcName, c.normLinkPrefix+"-") {
				matched = true
				candTag := strings.TrimPrefix(svcName, c.normLinkPrefix+"-")
				if validLinkTag(candTag) {
					linkTag = candTag
				}
			}
			if !matched {
				continue
			}
			origSvc := c.normOrigService
			if origSvc == "" {
				origSvc = "weir"
			}
			return c.route, linkTag, "/" + origSvc + "/" + methodRest, true
		}

		if c.normPathPrefix == "" || c.normPathPrefix == "/" {
			continue
		}
		var matched bool
		var rest string
		if reqPath == c.normPathPrefix {
			matched = true
		} else if strings.HasPrefix(reqPath, c.normPathPrefix+"/") {
			matched = true
			rest = strings.TrimPrefix(reqPath, c.normPathPrefix+"/")
		}
		if !matched {
			continue
		}
		var linkTag, suffix string
		if rest != "" {
			tag, tail, hasTail := strings.Cut(rest, "/")
			if validLinkTag(tag) {
				linkTag = tag
				if hasTail && tail != "" {
					suffix = "/" + tail
				}
			} else {
				suffix = "/" + rest
			}
		}
		origPath := c.origPath
		if origPath == "" {
			origPath = "/"
		}
		return c.route, linkTag, joinRewrittenPath(origPath, suffix), true
	}
	return contracts.EdgeFrontRoute{}, "", "", false
}

func joinRewrittenPath(origPath, suffix string) string {
	if suffix == "" || suffix == "/" {
		return origPath
	}
	if origPath == "" || origPath == "/" {
		if !strings.HasPrefix(suffix, "/") {
			return "/" + suffix
		}
		return suffix
	}
	return strings.TrimRight(origPath, "/") + "/" + strings.TrimLeft(suffix, "/")
}

func stripProxyOriginHeaders(h http.Header) {
	for k := range h {
		lower := strings.ToLower(k)
		if strings.HasPrefix(lower, "cf-") || lower == "x-forwarded-for" || lower == "x-real-ip" || lower == "forwarded" {
			delete(h, k)
		}
	}
}

func isUpgradeRequest(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Upgrade")) != "" {
		return true
	}
	for _, val := range r.Header.Values("Connection") {
		for _, tok := range strings.Split(val, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
				return true
			}
		}
	}
	return false
}

// activeTransferTimer 仅累计连续写入活跃时间片，排除长连接空闲期对 goodput 的污染。
type activeTransferTimer struct {
	mu       sync.Mutex
	nowFn    func() time.Time
	started  time.Time
	lastAt   time.Time
	hasWrite bool
	active   time.Duration
}

func newActiveTransferTimer(started time.Time, nowFn func() time.Time) *activeTransferTimer {
	return &activeTransferTimer{
		nowFn:   nowFn,
		started: started,
	}
}

func (t *activeTransferTimer) now() time.Time {
	if t.nowFn != nil {
		return t.nowFn()
	}
	return time.Now()
}

func (t *activeTransferTimer) ObserveWrite(n int) {
	if n <= 0 {
		return
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.hasWrite {
		delta := now.Sub(t.started)
		if delta < edgeActiveFirstSliceMin {
			delta = edgeActiveFirstSliceMin
		} else if delta > edgeActiveSliceGapMax {
			delta = edgeActiveSliceGapMax
		}
		t.active += delta
		t.lastAt = now
		t.hasWrite = true
		return
	}
	gap := now.Sub(t.lastAt)
	t.lastAt = now
	if gap > 0 && gap <= edgeActiveSliceGapMax {
		t.active += gap
	}
}

func (t *activeTransferTimer) ActiveDuration() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active
}

type countingResponseWriter struct {
	w      http.ResponseWriter
	status int
	bytes  int64
	timer  *activeTransferTimer
	conn   *activeEdgeConn
	nowFn  func() time.Time
}

func (cw *countingResponseWriter) Header() http.Header { return cw.w.Header() }

func (cw *countingResponseWriter) WriteHeader(code int) {
	if cw.status == 0 {
		cw.status = code
	}
	cw.w.WriteHeader(code)
}

func (cw *countingResponseWriter) Write(p []byte) (int, error) {
	if cw.status == 0 {
		cw.status = http.StatusOK
	}
	n, err := cw.w.Write(p)
	if n > 0 {
		cw.bytes += int64(n)
		if cw.conn != nil {
			cw.conn.down.Add(int64(n))
			if cw.nowFn != nil {
				cw.conn.lastSeen.Store(cw.nowFn().UTC().UnixNano())
			}
		}
		if cw.timer != nil {
			cw.timer.ObserveWrite(n)
		}
	}
	return n, err
}

func (cw *countingResponseWriter) Flush() {
	if f, ok := cw.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (cw *countingResponseWriter) Unwrap() http.ResponseWriter { return cw.w }

func (s *edgeFrontService) forwardHTTP(w http.ResponseWriter, r *http.Request, backendPort int, rewrittenPath string, useH2C bool, started time.Time) (int64, time.Duration, bool) {
	return s.forwardHTTPWithConn(w, r, backendPort, rewrittenPath, useH2C, started, nil)
}

func (s *edgeFrontService) forwardHTTPWithConn(w http.ResponseWriter, r *http.Request, backendPort int, rewrittenPath string, useH2C bool, started time.Time, activeConn *activeEdgeConn) (int64, time.Duration, bool) {
	targetURL := &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(backendPort)),
	}
	if activeConn != nil && r.Body != nil {
		r = r.Clone(r.Context())
		r.Body = &byteCountReader{src: r.Body, counter: &activeConn.up, conn: activeConn, nowFn: s.now}
	}
	var proxyErr atomic.Bool
	cw := &countingResponseWriter{w: w, timer: newActiveTransferTimer(started, s.now), conn: activeConn, nowFn: s.now}
	var tr http.RoundTripper = s.http1Transport
	if useH2C {
		tr = s.h2cTransport
	}
	rp := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		ErrorLog:      s.errLog,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			pr.Out.Host = pr.In.Host
			pr.Out.URL.Path = rewrittenPath
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			stripProxyOriginHeaders(pr.Out.Header)
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
			proxyErr.Store(true)
			rw.WriteHeader(http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(cw, r)
	failed := proxyErr.Load() || cw.status >= 500
	return cw.bytes, cw.timer.ActiveDuration(), failed
}

type byteCountWriter struct {
	dst     io.Writer
	total   atomic.Int64
	timer   *activeTransferTimer
	counter *atomic.Int64
	conn    *activeEdgeConn
	nowFn   func() time.Time
}

func (b *byteCountWriter) Write(p []byte) (int, error) {
	n, err := b.dst.Write(p)
	if n > 0 {
		b.total.Add(int64(n))
		if b.counter != nil {
			b.counter.Add(int64(n))
		}
		if b.conn != nil && b.nowFn != nil {
			b.conn.lastSeen.Store(b.nowFn().UTC().UnixNano())
		}
		if b.timer != nil {
			b.timer.ObserveWrite(n)
		}
	}
	return n, err
}

func closeWriteSide(c net.Conn) {
	type closeWriter interface {
		CloseWrite() error
	}
	if cw, ok := c.(closeWriter); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

var edgeUpgradeCopyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 128<<10)
		return &buf
	},
}

func enableTCPNoDelay(c net.Conn) {
	for c != nil {
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			return
		}
		if wrapped, ok := c.(interface{ NetConn() net.Conn }); ok {
			c = wrapped.NetConn()
			continue
		}
		return
	}
}

func copyWithPooledBuf(dst io.Writer, src io.Reader) error {
	bp := edgeUpgradeCopyBufPool.Get().(*[]byte)
	defer edgeUpgradeCopyBufPool.Put(bp)
	_, err := io.CopyBuffer(dst, src, *bp)
	return err
}

func (s *edgeFrontService) forwardUpgrade(w http.ResponseWriter, r *http.Request, backendPort int, rewrittenPath string, started time.Time) (int64, time.Duration, bool) {
	return s.forwardUpgradeWithConn(w, r, backendPort, rewrittenPath, started, nil)
}

func (s *edgeFrontService) forwardUpgradeWithConn(w http.ResponseWriter, r *http.Request, backendPort int, rewrittenPath string, started time.Time, activeConn *activeEdgeConn) (int64, time.Duration, bool) {
	backendConn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(r.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(backendPort)))
	if err != nil {
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return 0, 0, true
	}
	enableTCPNoDelay(backendConn)

	outReq := r.Clone(r.Context())
	outReq.Proto = "HTTP/1.1"
	outReq.ProtoMajor = 1
	outReq.ProtoMinor = 1
	outReq.Close = false
	outReq.Body = nil
	outReq.ContentLength = 0
	outReq.RequestURI = ""
	outReq.URL.Scheme = ""
	outReq.URL.Host = ""
	outReq.URL.Path = rewrittenPath
	outReq.URL.RawPath = ""
	outReq.Host = r.Host
	stripProxyOriginHeaders(outReq.Header)

	if err := outReq.Write(backendConn); err != nil {
		_ = backendConn.Close()
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return 0, 0, true
	}

	backendReader := bufio.NewReader(backendConn)
	resp, err := http.ReadResponse(backendReader, outReq)
	if err != nil {
		_ = backendConn.Close()
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return 0, 0, true
	}

	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer resp.Body.Close()
		defer backendConn.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		timer := newActiveTransferTimer(started, s.now)
		n, _ := io.Copy(&byteCountWriter{dst: w, timer: timer}, resp.Body)
		return n, timer.ActiveDuration(), resp.StatusCode >= 500
	}

	clientConn, clientRW, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = resp.Body.Close()
		_ = backendConn.Close()
		http.Error(w, "hijack unavailable", http.StatusBadGateway)
		return 0, 0, true
	}
	defer clientConn.Close()
	defer backendConn.Close()
	enableTCPNoDelay(clientConn)
	_ = clientConn.SetDeadline(time.Time{})

	var hdrBuf strings.Builder
	hdrBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = resp.Header.Write(&hdrBuf)
	hdrBuf.WriteString("\r\n")
	if _, err := io.WriteString(clientConn, hdrBuf.String()); err != nil {
		return 0, 0, true
	}
	_ = resp.Body.Close()

	downCounter := &byteCountWriter{dst: clientConn, timer: newActiveTransferTimer(started, s.now), conn: activeConn, nowFn: s.now}
	var upCounter io.Writer = backendConn
	if activeConn != nil {
		downCounter.counter = &activeConn.down
		upCounter = &byteCountWriter{dst: backendConn, counter: &activeConn.up, conn: activeConn, nowFn: s.now}
	}
	if buffered := backendReader.Buffered(); buffered > 0 {
		if _, err := io.CopyN(downCounter, backendReader, int64(buffered)); err != nil {
			return downCounter.total.Load(), downCounter.timer.ActiveDuration(), true
		}
	}
	if buffered := clientRW.Reader.Buffered(); buffered > 0 {
		if _, err := io.CopyN(upCounter, clientRW.Reader, int64(buffered)); err != nil {
			return downCounter.total.Load(), downCounter.timer.ActiveDuration(), true
		}
	}

	var wg sync.WaitGroup
	var copyErr atomic.Bool
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := copyWithPooledBuf(downCounter, backendConn); err != nil && !errors.Is(err, net.ErrClosed) {
			copyErr.Store(true)
		}
		closeWriteSide(clientConn)
	}()
	go func() {
		defer wg.Done()
		if err := copyWithPooledBuf(upCounter, clientConn); err != nil && !errors.Is(err, net.ErrClosed) {
			copyErr.Store(true)
		}
		closeWriteSide(backendConn)
	}()
	wg.Wait()
	return downCounter.total.Load(), downCounter.timer.ActiveDuration(), copyErr.Load()
}

type edgeObsKey struct {
	NodeID        int64
	CandidateCode string
	BucketID      string
	Colo          string
	HourAt        time.Time
}

type edgeObsEntry struct {
	report contracts.EdgeObsBucketReport
	tags   map[string]bool
}

type edgeObsAggregator struct {
	mu      sync.Mutex
	buckets map[edgeObsKey]*edgeObsEntry
}

func newEdgeObsAggregator() *edgeObsAggregator {
	return &edgeObsAggregator{buckets: map[edgeObsKey]*edgeObsEntry{}}
}

func isBelowGoodput(bytesDown, activeDurMS, thresholdBps int64) bool {
	if thresholdBps <= 0 {
		return false
	}
	if activeDurMS <= 0 {
		activeDurMS = 1
	}
	if bytesDown <= math.MaxInt64/1000 {
		return bytesDown*1000/activeDurMS < thresholdBps
	}
	return float64(bytesDown)*1000.0/float64(activeDurMS) < float64(thresholdBps)
}

func (a *edgeObsAggregator) Record(route contracts.EdgeFrontRoute, bucketID, colo, linkTag string, bytesDown int64, activeDur time.Duration, failed bool, now time.Time) {
	if route.Direct || linkTag == contracts.EdgeInternalProbeLinkTag {
		return
	}
	if bytesDown < 0 {
		bytesDown = 0
	}
	if activeDur < 0 {
		activeDur = 0
	}
	if strings.TrimSpace(bucketID) == "" {
		bucketID = netbucket.BucketUnknown
	}
	if !failed && bytesDown < edgeStalledMinBytes && activeDur >= edgeHCHitMaxDuration {
		return
	}
	key := edgeObsKey{
		NodeID:        route.NodeID,
		CandidateCode: route.CandidateCode,
		BucketID:      bucketID,
		Colo:          colo,
		HourAt:        now.UTC().Truncate(time.Hour),
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.buckets[key]
	if !ok {
		if len(a.buckets) >= maxEdgeObsBuckets {
			return
		}
		entry = &edgeObsEntry{
			report: contracts.EdgeObsBucketReport{
				NodeID:        key.NodeID,
				CandidateCode: key.CandidateCode,
				BucketID:      key.BucketID,
				Colo:          key.Colo,
				HourAt:        key.HourAt,
			},
			tags: map[string]bool{},
		}
		a.buckets[key] = entry
	}
	if validLinkTag(linkTag) && len(entry.tags) < maxEdgeObsLinkTags {
		entry.tags[linkTag] = true
	}
	switch {
	case failed:
		entry.report.ErrCount++
	case bytesDown >= edgeHCHitMaxBytes:
		durMS := max(int64(1), activeDur.Milliseconds())
		entry.report.TrafficConns++
		entry.report.BytesDown += bytesDown
		entry.report.DurationMS += durMS
		if route.MinGoodputBps > 0 && isBelowGoodput(bytesDown, durMS, route.MinGoodputBps) {
			entry.report.LowGoodputConns++
		}
	case bytesDown >= edgeStalledMinBytes && activeDur >= edgeHCHitMaxDuration:
		durMS := max(int64(1), activeDur.Milliseconds())
		entry.report.TrafficConns++
		entry.report.BytesDown += bytesDown
		entry.report.DurationMS += durMS
		threshold := route.MinGoodputBps
		if threshold <= 0 {
			threshold = contracts.DefaultStalledTransferBytesPerSec
		}
		if isBelowGoodput(bytesDown, durMS, threshold) {
			entry.report.LowGoodputConns++
		}
	default:
		// !failed && bytesDown < 64 KiB && activeDur < 10s
		entry.report.HCHits++
	}
}

func (a *edgeObsAggregator) Drain() []contracts.EdgeObsBucketReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.buckets) == 0 {
		return nil
	}
	out := make([]contracts.EdgeObsBucketReport, 0, len(a.buckets))
	for _, entry := range a.buckets {
		rep := entry.report
		if len(entry.tags) > 0 {
			rep.LinkTagsSeen = make([]string, 0, len(entry.tags))
			for tag := range entry.tags {
				rep.LinkTagsSeen = append(rep.LinkTagsSeen, tag)
			}
			sort.Strings(rep.LinkTagsSeen)
		}
		out = append(out, rep)
	}
	a.buckets = map[edgeObsKey]*edgeObsEntry{}
	sortEdgeObsReports(out)
	return out
}

func sortEdgeObsReports(list []contracts.EdgeObsBucketReport) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.NodeID != b.NodeID {
			return a.NodeID < b.NodeID
		}
		if a.CandidateCode != b.CandidateCode {
			return a.CandidateCode < b.CandidateCode
		}
		if a.BucketID != b.BucketID {
			return a.BucketID < b.BucketID
		}
		if a.Colo != b.Colo {
			return a.Colo < b.Colo
		}
		return a.HourAt.Before(b.HourAt)
	})
}

func mergeEdgeObsReports(existing, incoming []contracts.EdgeObsBucketReport) []contracts.EdgeObsBucketReport {
	if len(existing) == 0 && len(incoming) == 0 {
		return nil
	}
	agg := map[edgeObsKey]*edgeObsEntry{}
	add := func(r contracts.EdgeObsBucketReport) {
		key := edgeObsKey{
			NodeID:        r.NodeID,
			CandidateCode: r.CandidateCode,
			BucketID:      r.BucketID,
			Colo:          r.Colo,
			HourAt:        r.HourAt.UTC().Truncate(time.Hour),
		}
		entry, ok := agg[key]
		if !ok {
			if len(agg) >= maxEdgeObsBuckets {
				return
			}
			entry = &edgeObsEntry{
				report: contracts.EdgeObsBucketReport{
					NodeID:        key.NodeID,
					CandidateCode: key.CandidateCode,
					BucketID:      key.BucketID,
					Colo:          key.Colo,
					HourAt:        key.HourAt,
				},
				tags: map[string]bool{},
			}
			agg[key] = entry
		}
		entry.report.HCHits += r.HCHits
		entry.report.TrafficConns += r.TrafficConns
		entry.report.LowGoodputConns += r.LowGoodputConns
		entry.report.BytesDown += r.BytesDown
		entry.report.DurationMS += r.DurationMS
		entry.report.ErrCount += r.ErrCount
		for _, tag := range r.LinkTagsSeen {
			if validLinkTag(tag) && len(entry.tags) < maxEdgeObsLinkTags {
				entry.tags[tag] = true
			}
		}
	}
	for _, r := range existing {
		add(r)
	}
	for _, r := range incoming {
		add(r)
	}
	out := make([]contracts.EdgeObsBucketReport, 0, len(agg))
	for _, entry := range agg {
		rep := entry.report
		if len(entry.tags) > 0 {
			rep.LinkTagsSeen = make([]string, 0, len(entry.tags))
			for tag := range entry.tags {
				rep.LinkTagsSeen = append(rep.LinkTagsSeen, tag)
			}
			sort.Strings(rep.LinkTagsSeen)
		}
		out = append(out, rep)
	}
	sortEdgeObsReports(out)
	return out
}

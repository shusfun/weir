package gate

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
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
	edgeFrontProbePath     = "/__weir/probe/down"
	maxScoutProbeBytes     = int64(2 << 20)
	defaultScoutProbeBytes = int64(256 << 10)
	scoutProbeClockSkew    = 5 * time.Minute

	edgeHCHitMaxBytes    = int64(64 << 10)
	edgeHCHitMaxDuration = 10 * time.Second
	maxEdgeObsBuckets    = 4096
	maxEdgeObsLinkTags   = 64
)

var (
	coloPattern   = regexp.MustCompile(`^[A-Z0-9]{2,16}$`)
	probeChunkBuf = func() []byte {
		// 确定性不可压缩伪随机填充块，避免压测或中转压缩失真。
		buf := make([]byte, 32<<10)
		var state uint64 = 0x9e3779b97f4a7c15
		for i := range buf {
			state ^= state >> 12
			state ^= state << 25
			state ^= state >> 27
			buf[i] = byte((state * 0x2545f4914f6cdd1d) >> 56)
		}
		return buf
	}()
)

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
	canonicalPrefix string
}

type edgeListenerState struct {
	cert        *tls.Certificate
	certID      int64
	certSum     string
	snis        []string
	routes      []compiledEdgeRoute
	trustedCF   []netip.Prefix
	probeSecret *contracts.ScoutProbeSecret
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

	h2cTransport   *http2.Transport
	http1Transport *http.Transport
	obs            *edgeObsAggregator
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
	if cfg.ScoutProbeSecret != nil {
		sec := *cfg.ScoutProbeSecret
		cp.ScoutProbeSecret = &sec
	}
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
		normPath := normalizePathPrefix(r.PathPrefix)
		normLink := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(r.LinkTagPrefix), "/"), "-")
		out = append(out, compiledEdgeRoute{
			route:           r,
			normPathPrefix:  normPath,
			normLinkPrefix:  normLink,
			canonicalPrefix: fmt.Sprintf("/w/%d/%s/", r.NodeID, r.CandidateCode),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		li := max(len(out[i].normPathPrefix), len(out[i].normLinkPrefix))
		lj := max(len(out[j].normPathPrefix), len(out[j].normLinkPrefix))
		return li > lj
	})
	return out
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
	var secretCopy *contracts.ScoutProbeSecret
	if cfg.ScoutProbeSecret != nil {
		sc := *cfg.ScoutProbeSecret
		secretCopy = &sc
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
				cert:        cert,
				certID:      l.CertID,
				certSum:     sum,
				snis:        normalizeSNIs(l.SNIs),
				routes:      compileEdgeRoutes(l.Routes),
				trustedCF:   trustedCF,
				probeSecret: secretCopy,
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
		_ = http2.ConfigureServer(srv, &http2.Server{})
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

func (s *edgeFrontService) serveHTTP(ln *edgeFrontListener, w http.ResponseWriter, r *http.Request) {
	st := ln.state.Load()
	if st == nil {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == edgeFrontProbePath {
		s.handleProbeDown(st.probeSecret, w, r)
		return
	}
	route, linkTag, rewrittenPath, ok := matchEdgeFrontRoute(st.routes, r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}

	trusted := isTrustedPeer(remoteAddrIP(r.RemoteAddr), st.trustedCF)
	var bucketID, colo string
	if trusted {
		// 仅对可信 Cloudflare 对端读取 CF-Connecting-IP；查桶后即弃用原 IP，零日志零落盘。
		bucketID = s.lookupBucket(r.Header.Get("CF-Connecting-IP"))
		colo = parseCFRayColo(r.Header.Get("CF-Ray"))
	}

	started := s.now()
	var bytesDown int64
	var failed bool

	switch route.Transport {
	case contracts.EdgeTransportWS, contracts.EdgeTransportHTTPUpgrade:
		if isUpgradeRequest(r) {
			bytesDown, failed = s.forwardUpgrade(w, r, route.BackendPort, rewrittenPath)
		} else {
			bytesDown, failed = s.forwardHTTP(w, r, route.BackendPort, rewrittenPath, false)
		}
	case contracts.EdgeTransportXHTTP, contracts.EdgeTransportGRPC:
		bytesDown, failed = s.forwardHTTP(w, r, route.BackendPort, rewrittenPath, true)
	default:
		http.Error(w, "unsupported transport", http.StatusBadGateway)
		failed = true
	}

	if trusted && s.obs != nil {
		dur := s.now().Sub(started)
		if dur < 0 {
			dur = 0
		}
		s.obs.Record(route, bucketID, colo, linkTag, bytesDown, dur, failed, s.now())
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
	// gRPC 请求形如 /<serviceName>/<method>
	if strings.HasPrefix(reqPath, "/") {
		trimmed := strings.TrimPrefix(reqPath, "/")
		svcName, methodRest, hasSlash := strings.Cut(trimmed, "/")
		if hasSlash && svcName != "" {
			for _, c := range routes {
				if c.route.Transport != contracts.EdgeTransportGRPC || c.normLinkPrefix == "" {
					continue
				}
				if svcName == c.normLinkPrefix || strings.HasPrefix(svcName, c.normLinkPrefix+"-") {
					linkTag := ""
					basePrefix := fmt.Sprintf("w-%d-%s-", c.route.NodeID, c.route.CandidateCode)
					if strings.HasPrefix(svcName, basePrefix) {
						candTag := strings.TrimPrefix(svcName, basePrefix)
						if validLinkTag(candTag) {
							linkTag = candTag
						}
					}
					origSvc := strings.Trim(c.route.OrigServiceName, "/")
					if origSvc == "" {
						origSvc = "weir"
					}
					return c.route, linkTag, "/" + origSvc + "/" + methodRest, true
				}
			}
		}
	}

	for _, c := range routes {
		if c.normPathPrefix == "" {
			continue
		}
		matched := false
		var suffix string
		if c.normPathPrefix == "/" {
			matched = true
			suffix = reqPath
		} else if reqPath == c.normPathPrefix {
			matched = true
			suffix = ""
		} else if strings.HasPrefix(reqPath, c.normPathPrefix+"/") {
			matched = true
			suffix = strings.TrimPrefix(reqPath, c.normPathPrefix)
		}
		if !matched {
			continue
		}
		linkTag := ""
		if strings.HasPrefix(reqPath, c.canonicalPrefix) {
			rest := strings.TrimPrefix(reqPath, c.canonicalPrefix)
			tag, tail, hasTail := strings.Cut(rest, "/")
			if validLinkTag(tag) {
				linkTag = tag
				if hasTail && tail != "" {
					suffix = "/" + tail
				} else {
					suffix = ""
				}
			}
		}
		origPath := c.route.OrigPath
		if origPath == "" {
			origPath = "/"
		}
		rewritten := joinRewrittenPath(origPath, suffix)
		return c.route, linkTag, rewritten, true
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

type countingResponseWriter struct {
	w      http.ResponseWriter
	status int
	bytes  int64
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
	cw.bytes += int64(n)
	return n, err
}

func (cw *countingResponseWriter) Flush() {
	if f, ok := cw.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (cw *countingResponseWriter) Unwrap() http.ResponseWriter { return cw.w }

func (s *edgeFrontService) forwardHTTP(w http.ResponseWriter, r *http.Request, backendPort int, rewrittenPath string, useH2C bool) (int64, bool) {
	targetURL := &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(backendPort)),
	}
	var proxyErr atomic.Bool
	cw := &countingResponseWriter{w: w}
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
	return cw.bytes, failed
}

type byteCountWriter struct {
	dst   io.Writer
	total atomic.Int64
}

func (b *byteCountWriter) Write(p []byte) (int, error) {
	n, err := b.dst.Write(p)
	b.total.Add(int64(n))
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

func (s *edgeFrontService) forwardUpgrade(w http.ResponseWriter, r *http.Request, backendPort int, rewrittenPath string) (int64, bool) {
	backendConn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(r.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(backendPort)))
	if err != nil {
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return 0, true
	}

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
		return 0, true
	}

	backendReader := bufio.NewReader(backendConn)
	resp, err := http.ReadResponse(backendReader, outReq)
	if err != nil {
		_ = backendConn.Close()
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return 0, true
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
		n, _ := io.Copy(w, resp.Body)
		return n, resp.StatusCode >= 500
	}

	clientConn, clientRW, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = resp.Body.Close()
		_ = backendConn.Close()
		http.Error(w, "hijack unavailable", http.StatusBadGateway)
		return 0, true
	}
	defer clientConn.Close()
	defer backendConn.Close()
	_ = clientConn.SetDeadline(time.Time{})

	var hdrBuf strings.Builder
	hdrBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = resp.Header.Write(&hdrBuf)
	hdrBuf.WriteString("\r\n")
	if _, err := io.WriteString(clientConn, hdrBuf.String()); err != nil {
		return 0, true
	}
	_ = resp.Body.Close()

	downCounter := &byteCountWriter{dst: clientConn}
	if buffered := backendReader.Buffered(); buffered > 0 {
		if _, err := io.CopyN(downCounter, backendReader, int64(buffered)); err != nil {
			return downCounter.total.Load(), true
		}
	}
	if buffered := clientRW.Reader.Buffered(); buffered > 0 {
		if _, err := io.CopyN(backendConn, clientRW.Reader, int64(buffered)); err != nil {
			return downCounter.total.Load(), true
		}
	}

	var wg sync.WaitGroup
	var copyErr atomic.Bool
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := io.Copy(downCounter, backendConn); err != nil && !errors.Is(err, net.ErrClosed) {
			copyErr.Store(true)
		}
		closeWriteSide(clientConn)
	}()
	go func() {
		defer wg.Done()
		if _, err := io.Copy(backendConn, clientConn); err != nil && !errors.Is(err, net.ErrClosed) {
			copyErr.Store(true)
		}
		closeWriteSide(backendConn)
	}()
	wg.Wait()
	return downCounter.total.Load(), copyErr.Load()
}

func (s *edgeFrontService) handleProbeDown(secret *contracts.ScoutProbeSecret, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if secret == nil || strings.TrimSpace(secret.Secret) == "" ||
		strings.TrimSpace(r.Header.Get("X-Weir-Probe-Sig")) == "" ||
		strings.TrimSpace(r.Header.Get("X-Weir-Probe-Ts")) == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	reqBytes := defaultScoutProbeBytes
	if raw := strings.TrimSpace(r.URL.Query().Get("bytes")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 || v > maxScoutProbeBytes {
			http.Error(w, "invalid bytes", http.StatusBadRequest)
			return
		}
		reqBytes = v
	}
	if !verifyScoutProbeAuth(r, secret, reqBytes, s.now()) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(reqBytes, 10))
	w.WriteHeader(http.StatusOK)

	rem := reqBytes
	for rem > 0 {
		n := int64(len(probeChunkBuf))
		if rem < n {
			n = rem
		}
		written, err := w.Write(probeChunkBuf[:n])
		if err != nil || written == 0 {
			return
		}
		rem -= int64(written)
	}
}

// ComputeScoutProbeHMAC 计算测速端点的标准 HMAC-SHA256 签名。
func ComputeScoutProbeHMAC(secret string, reqBytes, ts int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%s\n%s\n%d\n%d", http.MethodGet, edgeFrontProbePath, reqBytes, ts)
	return hex.EncodeToString(mac.Sum(nil))
}

// SignScoutProbeRequest 为测速请求注入时间戳与 HMAC 签名请求头。
func SignScoutProbeRequest(req *http.Request, secret string, reqBytes int64, now time.Time) {
	if req == nil || strings.TrimSpace(secret) == "" {
		return
	}
	ts := now.UTC().Unix()
	req.Header.Set("X-Weir-Probe-Ts", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Weir-Probe-Sig", ComputeScoutProbeHMAC(secret, reqBytes, ts))
}

func verifyScoutProbeAuth(r *http.Request, secret *contracts.ScoutProbeSecret, reqBytes int64, now time.Time) bool {
	if secret == nil || strings.TrimSpace(secret.Secret) == "" || !now.Before(secret.ExpiresAt) {
		return false
	}
	if keyID := strings.TrimSpace(r.Header.Get("X-Weir-Probe-Key")); keyID != "" {
		if subtle.ConstantTimeCompare([]byte(keyID), []byte(secret.KeyID)) != 1 {
			return false
		}
	}
	tsStr := strings.TrimSpace(r.Header.Get("X-Weir-Probe-Ts"))
	sigHex := strings.TrimSpace(r.Header.Get("X-Weir-Probe-Sig"))
	if tsStr == "" || sigHex == "" {
		return false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	diff := now.UTC().Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > int64(scoutProbeClockSkew.Seconds()) {
		return false
	}
	gotSig, err := hex.DecodeString(sigHex)
	if err != nil || len(gotSig) != sha256.Size {
		return false
	}
	wantHex := ComputeScoutProbeHMAC(secret.Secret, reqBytes, ts)
	wantSig, _ := hex.DecodeString(wantHex)
	return hmac.Equal(gotSig, wantSig)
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

func (a *edgeObsAggregator) Record(route contracts.EdgeFrontRoute, bucketID, colo, linkTag string, bytesDown int64, dur time.Duration, failed bool, now time.Time) {
	if strings.TrimSpace(bucketID) == "" {
		bucketID = netbucket.BucketUnknown
	}
	if !failed && bytesDown < edgeHCHitMaxBytes && dur >= edgeHCHitMaxDuration {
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
		entry.report.TrafficConns++
		entry.report.BytesDown += bytesDown
		entry.report.DurationMS += dur.Milliseconds()
	default:
		// !failed && bytesDown < 64 KiB && dur < 10s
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

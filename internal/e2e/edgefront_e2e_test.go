//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"golang.org/x/sync/errgroup"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/center"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	entgate "github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

func edgeE2ERoutePrefixFromDeployed(t *testing.T, efPath string, nodeID int, candCode string) contracts.EdgeFrontRoute {
	t.Helper()
	raw, err := os.ReadFile(efPath)
	if err != nil {
		t.Fatalf("read deployed edgefront.json: %v", err)
	}
	var cfg contracts.EdgeFrontConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse deployed edgefront.json: %v", err)
	}
	for _, l := range cfg.Listeners {
		for _, r := range l.Routes {
			if !r.Direct && r.NodeID == int64(nodeID) && r.CandidateCode == candCode {
				return r
			}
		}
	}
	t.Fatalf("missing edgefront route for node=%d cand=%s in %s", nodeID, candCode, efPath)
	return contracts.EdgeFrontRoute{}
}

type edgeE2EXDBSegment struct {
	start  netip.Addr
	end    netip.Addr
	region string
}

func init() {
	if os.Getenv("WEIR_E2E_STUB_XRAY") == "1" {
		os.Exit(edgeE2ERunStubXray(os.Args[1:]))
	}
}

func edgeE2ERunStubXray(args []string) int {
	var testOnly bool
	var configPath string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-test":
			testOnly = true
		case "-config":
			if i+1 < len(args) {
				configPath = args[i+1]
				i++
			}
		}
	}
	if configPath == "" {
		return 1
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return 1
	}
	var cfg struct {
		Inbounds []struct {
			Tag  string `json:"tag"`
			Port int    `json:"port"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return 1
	}
	if testOnly {
		return 0
	}
	var apiPort int
	for _, in := range cfg.Inbounds {
		if in.Tag == "api" && in.Port > 0 {
			apiPort = in.Port
			break
		}
	}
	if apiPort == 0 {
		return 1
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", apiPort))
	if err != nil {
		return 1
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	<-sigCh
	_ = ln.Close()
	return 0
}

func edgeE2ESeedStubXray(t *testing.T, e *env) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	escaped := strings.ReplaceAll(exe, `'`, `'\''`)
	script := fmt.Sprintf("#!/bin/sh\nWEIR_E2E_STUB_XRAY=1 exec '%s' \"$@\"\n", escaped)
	if _, err := (kernels.Cache{Dir: filepath.Join(e.s.Config.DataDir, "kernels")}).Put("xray", "26.3.27", runtime.GOARCH, []byte(script)); err != nil {
		t.Fatal(err)
	}
}

// setupCenterWithoutXray 启动仅包含中心（SQLite）的测试环境，不依赖真实 Xray / mihomo 内核。
func setupCenterWithoutXray(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "center", "config.json")
	cfg, _ := center.LoadConfig(path)
	cfg.DataDir = filepath.Join(dir, "center-data")
	seedSubscriptionGeoIP(t, filepath.Join(cfg.DataDir, "subcheck", "mihomo"))
	if source := os.Getenv("WEIR_E2E_GEOIP"); source != "" {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		geoDir := filepath.Join(cfg.DataDir, "geoip")
		if err = os.MkdirAll(geoDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(geoDir, "dbip-city-lite.mmdb"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	token, err := center.Initialize(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ = center.LoadConfig(path)
	s, err := center.New(cfg, path, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Router())
	jar, _ := cookiejar.New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); s.Close(); srv.Close() })
	e := &env{t: t, s: s, url: srv.URL, admin: &http.Client{Jar: jar, Timeout: 30 * time.Second}, dir: dir, ctx: ctx}
	e.post("/api/v1/setup/install", map[string]any{"store": map[string]any{"driver": "sqlite", "sqlite_path": filepath.Join(dir, "center.db")}, "email": "admin@e2e.test", "password": "E2eAdmin1"}, map[string]string{"Authorization": "Bearer " + token})
	return e
}

func edgeE2EGenCAAndLeaf(t *testing.T, dnsNames []string, ips []net.IP) (certChainPEM, keyPEM string, pool *x509.CertPool, leafCert tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caSerial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          caSerial,
		Subject:               pkix.Name{CommonName: "Weir EdgeFront E2E CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafSerial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	cn := "edge-e2e.test"
	if len(dnsNames) > 0 {
		cn = dnsNames[0]
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	keyBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER})

	certChainPEM = string(leafPEM) + string(caPEM)
	keyPEM = string(keyBytes)

	var bundle bytes.Buffer
	if sysPath := os.Getenv("SSL_CERT_FILE"); sysPath != "" {
		if sysBytes, readErr := os.ReadFile(sysPath); readErr == nil {
			bundle.Write(sysBytes)
			bundle.WriteByte('\n')
		}
	}
	bundle.Write(caPEM)
	caPath := filepath.Join(t.TempDir(), "edge-e2e-ca.pem")
	if err := os.WriteFile(caPath, bundle.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	// Xray 26.3.27 removed allowInsecure; trust the isolated test CA via SSL_CERT_FILE.
	t.Setenv("SSL_CERT_FILE", caPath)

	pool = x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("failed to append test CA to CertPool")
	}
	pair, err := tls.X509KeyPair([]byte(certChainPEM), keyBytes)
	if err != nil {
		t.Fatal(err)
	}
	return certChainPEM, keyPEM, pool, pair
}

func edgeE2EBuildXDB(t *testing.T, dir string) {
	t.Helper()
	segs := []edgeE2EXDBSegment{
		{start: netip.MustParseAddr("114.114.114.1"), end: netip.MustParseAddr("114.114.114.255"), region: "中国|广东省|深圳市|电信|CN"},
		{start: netip.MustParseAddr("119.29.29.1"), end: netip.MustParseAddr("119.29.29.255"), region: "中国|北京市|北京市|联通|CN"},
	}
	var buf bytes.Buffer
	const headerLen = xdb.HeaderInfoLength
	const vIndexLen = xdb.VectorIndexRows * xdb.VectorIndexCols * xdb.VectorIndexSize
	dataStart := uint32(headerLen + vIndexLen)
	buf.Write(make([]byte, int(dataStart)))

	type regPtr struct {
		offset uint32
		length uint16
	}
	ptrs := make([]regPtr, len(segs))
	for i, seg := range segs {
		ptrs[i] = regPtr{offset: uint32(buf.Len()), length: uint16(len(seg.region))}
		buf.WriteString(seg.region)
	}

	type vecEntry struct{ sPtr, ePtr uint32 }
	vec := make([]vecEntry, xdb.VectorIndexRows*xdb.VectorIndexCols)
	segStartPtr := uint32(buf.Len())
	segSize := uint32(xdb.IPv4.SegmentIndexSize)
	for i, seg := range segs {
		sb := seg.start.As4()
		eb := seg.end.As4()
		pos := uint32(buf.Len())
		buf.Write([]byte{sb[3], sb[2], sb[1], sb[0]})
		buf.Write([]byte{eb[3], eb[2], eb[1], eb[0]})
		var meta [6]byte
		binary.LittleEndian.PutUint16(meta[0:2], ptrs[i].length)
		binary.LittleEndian.PutUint32(meta[2:6], ptrs[i].offset)
		buf.Write(meta[:])
		vIdx := int(sb[0])*xdb.VectorIndexCols + int(sb[1])
		if vec[vIdx].sPtr == 0 {
			vec[vIdx].sPtr = pos
		}
		vec[vIdx].ePtr = pos
	}
	segEndPtr := uint32(buf.Len() - int(segSize))
	raw := buf.Bytes()
	binary.LittleEndian.PutUint16(raw[0:2], xdb.Structure30)
	binary.LittleEndian.PutUint16(raw[2:4], uint16(xdb.VectorIndexPolicy))
	binary.LittleEndian.PutUint32(raw[4:8], 1700000000)
	binary.LittleEndian.PutUint32(raw[8:12], segStartPtr)
	binary.LittleEndian.PutUint32(raw[12:16], segEndPtr)
	binary.LittleEndian.PutUint16(raw[16:18], uint16(xdb.IPv4VersionNo))
	binary.LittleEndian.PutUint16(raw[18:20], 4)

	for i, v := range vec {
		if v.sPtr == 0 {
			continue
		}
		off := headerLen + i*xdb.VectorIndexSize
		binary.LittleEndian.PutUint32(raw[off:off+4], v.sPtr)
		binary.LittleEndian.PutUint32(raw[off+4:off+8], v.ePtr)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, contracts.NetbucketV4Name)
	if err := os.WriteFile(outPath, raw, 0644); err != nil {
		t.Fatal(err)
	}
	cache := netbucket.OpenDir(dir)
	defer func() { _ = cache.Close() }()
	if got := cache.Lookup("114.114.114.5"); got != "cn:ct:guangdong" {
		t.Fatalf("seeded xdb lookup(114.114.114.5) = %q, want cn:ct:guangdong", got)
	}
}

func edgeE2EEnsureLoopIP(t *testing.T, ip string) {
	t.Helper()
	if err := addLoopIP(ip); err != nil && !errors.Is(err, syscall.EEXIST) {
		t.Fatalf("addLoopIP(%s): %v", ip, err)
	}
}

func edgeE2EStartGate(t *testing.T, e *env, name string, seedXDB bool) (int, gate.Paths, *gate.Helper, func()) {
	t.Helper()
	inv := e.inviteGate(name)
	gd := filepath.Join(e.dir, name)
	p := gate.Paths{
		Config:     filepath.Join(gd, "agent.json"),
		Data:       filepath.Join(gd, "data"),
		Socket:     filepath.Join("/tmp", "weir-"+name+".sock"),
		CoresDir:   filepath.Join(gd, "cores"),
		CertsDir:   filepath.Join(gd, "certs"),
		KernelsDir: filepath.Join(gd, "kernels"),
		Root:       filepath.Join(gd, "root"),
		RunAs:      e.runAs,
	}
	if seedXDB {
		edgeE2EBuildXDB(t, filepath.Join(p.Data, "netbucket"))
	}

	helperCtx, stopHelper := context.WithCancel(e.ctx)
	helperDone := make(chan struct{})
	helper := gate.NewHelper(p)
	go func() {
		defer close(helperDone)
		_ = gate.ServeHelper(helperCtx, helper)
	}()
	t.Cleanup(func() {
		stopHelper()
		<-helperDone
	})
	eventually(t, 5*time.Second, name+" helper socket", func() bool {
		_, err := os.Stat(p.Socket)
		return err == nil
	})

	if err := gate.Pair(e.ctx, p, e.url, inv["token"].(string), name, "", false); err != nil {
		t.Fatal(err)
	}
	a, err := gate.NewAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	a.MeterEvery = time.Second
	a.HeartbeatEvery = time.Second
	a.EdgeObsEvery = 400 * time.Millisecond
	a.ReportEvery = 1

	agentCtx, cancelAgent := context.WithCancel(e.ctx)
	agentDone := make(chan struct{})
	var stopOnce sync.Once
	stopAgent := func() {
		stopOnce.Do(func() {
			cancelAgent()
			<-agentDone
		})
	}
	go func() {
		defer close(agentDone)
		_ = a.Run(agentCtx)
	}()
	t.Cleanup(stopAgent)

	var gateID int
	eventually(t, 15*time.Second, name+" heartbeat", func() bool {
		g, err := e.s.Store.Ent.Gate.Query().Where(entgate.NameEQ(name)).Only(e.ctx)
		if err == nil && g.LastSeenAt != nil {
			gateID = g.ID
			return true
		}
		return false
	})
	e.paths = p
	e.gateID = gateID
	e.stopAgent = stopAgent
	return gateID, p, helper, stopAgent
}

func edgeE2EHelperUnixClient(socket string) *http.Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
		},
	}
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

func edgeE2EDrainHelperObs(t *testing.T, socket string) []contracts.EdgeObsBucketReport {
	t.Helper()
	hc := edgeE2EHelperUnixClient(socket)
	defer hc.CloseIdleConnections()
	resp, err := hc.Post("http://helper/edgefront/obs/drain", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("helper obs drain = %d %s", resp.StatusCode, body)
	}
	var out []contracts.EdgeObsBucketReport
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func edgeE2EIsUpgradeRequest(r *http.Request) bool {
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

func edgeE2ECloseWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

func edgeE2EStartCFEdgeProxy(t *testing.T, serverCert tls.Certificate, upstreamPool *x509.CertPool, upstreamAddr, sni, localBindIP string, injectHeaders map[string]string) int {
	t.Helper()
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxyPort := rawLn.Addr().(*net.TCPAddr).Port

	dialUpstream := func(ctx context.Context, cfg *tls.Config) (net.Conn, error) {
		d := &net.Dialer{Timeout: 5 * time.Second}
		if localBindIP != "" {
			ip := net.ParseIP(localBindIP)
			if ip == nil {
				return nil, fmt.Errorf("invalid localBindIP %q", localBindIP)
			}
			d.LocalAddr = &net.TCPAddr{IP: ip}
		}
		return (&tls.Dialer{NetDialer: d, Config: cfg}).DialContext(ctx, "tcp", upstreamAddr)
	}

	h2Transport := &http2.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs:    upstreamPool,
			ServerName: sni,
			NextProtos: []string{"h2"},
		},
		DialTLSContext: func(ctx context.Context, _ string, _ string, cfg *tls.Config) (net.Conn, error) {
			return dialUpstream(ctx, cfg)
		},
	}
	t.Cleanup(h2Transport.CloseIdleConnections)

	targetURL := &url.URL{Scheme: "https", Host: upstreamAddr}

	handleUpgrade := func(w http.ResponseWriter, r *http.Request) {
		upConn, err := dialUpstream(r.Context(), &tls.Config{
			RootCAs:    upstreamPool,
			ServerName: sni,
			NextProtos: []string{"http/1.1"},
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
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
		outReq.Host = sni
		for k, v := range injectHeaders {
			outReq.Header.Set(k, v)
		}
		if err := outReq.Write(upConn); err != nil {
			_ = upConn.Close()
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		upReader := bufio.NewReader(upConn)
		resp, err := http.ReadResponse(upReader, outReq)
		if err != nil {
			_ = upConn.Close()
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			defer resp.Body.Close()
			defer upConn.Close()
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
			return
		}
		clientConn, clientRW, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = resp.Body.Close()
			_ = upConn.Close()
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer clientConn.Close()
		defer upConn.Close()
		_ = clientConn.SetDeadline(time.Time{})

		var hdrBuf strings.Builder
		hdrBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
		_ = resp.Header.Write(&hdrBuf)
		hdrBuf.WriteString("\r\n")
		if _, err := io.WriteString(clientConn, hdrBuf.String()); err != nil {
			return
		}
		_ = resp.Body.Close()
		if n := upReader.Buffered(); n > 0 {
			if _, err := io.CopyN(clientConn, upReader, int64(n)); err != nil {
				return
			}
		}
		if n := clientRW.Reader.Buffered(); n > 0 {
			if _, err := io.CopyN(upConn, clientRW.Reader, int64(n)); err != nil {
				return
			}
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = io.Copy(clientConn, upConn)
			edgeE2ECloseWrite(clientConn)
		}()
		go func() {
			defer wg.Done()
			_, _ = io.Copy(upConn, clientConn)
			edgeE2ECloseWrite(upConn)
		}()
		wg.Wait()
	}

	rp := &httputil.ReverseProxy{
		Transport:     h2Transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			pr.Out.Host = sni
			pr.Out.URL.Path = pr.In.URL.Path
			pr.Out.URL.RawPath = pr.In.URL.RawPath
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			for k, v := range injectHeaders {
				pr.Out.Header.Set(k, v)
			}
		},
	}

	tlsLn := tls.NewListener(rawLn, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{serverCert},
		NextProtos:   []string{"h2", "http/1.1"},
	})
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if edgeE2EIsUpgradeRequest(r) {
				handleUpgrade(w, r)
				return
			}
			rp.ServeHTTP(w, r)
		}),
	}
	_ = http2.ConfigureServer(srv, &http2.Server{})
	go func() { _ = srv.Serve(tlsLn) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = tlsLn.Close()
	})
	return proxyPort
}

func edgeE2EStartXrayClient(t *testing.T, bin, dir, label, transport string, port int, uuid, sni, pathOrSvc string) (int, func()) {
	t.Helper()
	socks := freePort(t)
	stream := map[string]any{
		"network":  transport,
		"security": "tls",
	}
	switch transport {
	case contracts.EdgeTransportWS:
		stream["wsSettings"] = map[string]any{
			"path":    pathOrSvc,
			"headers": map[string]any{"Host": sni},
		}
		stream["tlsSettings"] = map[string]any{
			"serverName": sni,
			"alpn":       []string{"http/1.1"},
		}
	case contracts.EdgeTransportHTTPUpgrade:
		stream["httpupgradeSettings"] = map[string]any{
			"path": pathOrSvc,
			"host": sni,
		}
		stream["tlsSettings"] = map[string]any{
			"serverName": sni,
			"alpn":       []string{"http/1.1"},
		}
	case contracts.EdgeTransportXHTTP:
		stream["xhttpSettings"] = map[string]any{
			"path": pathOrSvc,
			"host": sni,
			"mode": "stream-one",
		}
		stream["tlsSettings"] = map[string]any{
			"serverName": sni,
			"alpn":       []string{"h2"},
		}
	case contracts.EdgeTransportGRPC:
		stream["grpcSettings"] = map[string]any{
			"serviceName": pathOrSvc,
		}
		stream["tlsSettings"] = map[string]any{
			"serverName": sni,
			"alpn":       []string{"h2"},
		}
	default:
		t.Fatalf("unsupported xray transport %q", transport)
	}

	doc := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []any{map[string]any{
			"listen":   "127.0.0.1",
			"port":     socks,
			"protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": false},
		}},
		"outbounds": []any{map[string]any{
			"protocol": "vless",
			"settings": map[string]any{
				"vnext": []any{map[string]any{
					"address": "127.0.0.1",
					"port":    port,
					"users": []any{map[string]any{
						"id":         uuid,
						"encryption": "none",
					}},
				}},
			},
			"streamSettings": stream,
		}},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, fmt.Sprintf("xray-ef-%s-%d.json", label, socks))
	if err := os.WriteFile(cfgPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", "-config", cfgPath)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)
	return socks, stop
}

func edgeE2EAssertNoSensitiveHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for k, vals := range h {
		lower := strings.ToLower(k)
		if strings.HasPrefix(lower, "cf-") || lower == "x-forwarded-for" || lower == "x-real-ip" || lower == "forwarded" {
			t.Fatalf("sensitive origin header leaked to backend: %s: %v", k, vals)
		}
	}
}

type edgeE2ECapturedReq struct {
	path string
	hdr  http.Header
}

func edgeE2EStartUpgradeCaptureServer(t *testing.T, port int) (<-chan edgeE2ECapturedReq, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan edgeE2ECapturedReq, 16)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ch <- edgeE2ECapturedReq{path: r.URL.Path, hdr: r.Header.Clone()}
			conn, rw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			defer conn.Close()
			_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			if n := rw.Reader.Buffered(); n > 0 {
				_, _ = io.CopyN(conn, rw.Reader, int64(n))
			}
			_, _ = io.Copy(conn, conn)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	stop := func() {
		_ = srv.Close()
		_ = ln.Close()
	}
	t.Cleanup(stop)
	return ch, stop
}

func edgeE2EStartH2CCaptureServer(t *testing.T, port int, grpcMode bool) (<-chan edgeE2ECapturedReq, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan edgeE2ECapturedReq, 16)
	srv := &http.Server{
		Handler: h2c.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			ch <- edgeE2ECapturedReq{path: r.URL.Path, hdr: r.Header.Clone()}
			if grpcMode {
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("grpc-ok"))
				w.Header().Set("Grpc-Status", "0")
				w.Header().Set("Grpc-Message", "ok")
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("xhttp-ok"))
		}), &http2.Server{}),
	}
	go func() { _ = srv.Serve(ln) }()
	stop := func() {
		_ = srv.Close()
		_ = ln.Close()
	}
	t.Cleanup(stop)
	return ch, stop
}

func edgeE2EReserveDistinctFreePorts(t *testing.T, n int) []int {
	t.Helper()
	listeners := make([]net.Listener, 0, n)
	ports := make([]int, 0, n)
	for i := 0; i < n; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	for _, ln := range listeners {
		_ = ln.Close()
	}
	return ports
}

type edgeE2EStatusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *edgeE2EStatusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *edgeE2EStatusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *edgeE2EStatusRecorder) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

type edgeE2ERoundTripFunc func(*http.Request) (*http.Response, error)

func (f edgeE2ERoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func edgeE2EPairAndAuthGate(t *testing.T, e *env, baseURL string, hc *http.Client, name string) (int64, string) {
	t.Helper()
	inv := e.inviteGate(name)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pairBody, _ := json.Marshal(contracts.PairRequest{
		Name:      name,
		PublicKey: base64.StdEncoding.EncodeToString(pub),
		Token:     inv["token"].(string),
		Role:      contracts.GateRoleGate,
	})
	resp, err := hc.Post(baseURL+"/api/v1/agent/pair", "application/json", bytes.NewReader(pairBody))
	if err != nil {
		t.Fatal(err)
	}
	var pr contracts.PairResult
	err = json.NewDecoder(resp.Body).Decode(&pr)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || err != nil || pr.GateID <= 0 {
		t.Fatalf("pair %s: status=%d err=%v pr=%+v", name, resp.StatusCode, err, pr)
	}

	chBody, _ := json.Marshal(map[string]int64{"gate_id": pr.GateID})
	chResp, err := hc.Post(baseURL+"/api/v1/agent/challenge", "application/json", bytes.NewReader(chBody))
	if err != nil {
		t.Fatal(err)
	}
	var chOut struct {
		Challenge string `json:"challenge"`
	}
	err = json.NewDecoder(chResp.Body).Decode(&chOut)
	chResp.Body.Close()
	if chResp.StatusCode != http.StatusOK || err != nil || chOut.Challenge == "" {
		t.Fatalf("challenge %s: status=%d err=%v", name, chResp.StatusCode, err)
	}

	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(chOut.Challenge)))
	authBody, _ := json.Marshal(map[string]any{
		"gate_id":   pr.GateID,
		"challenge": chOut.Challenge,
		"signature": sig,
	})
	authResp, err := hc.Post(baseURL+"/api/v1/agent/auth", "application/json", bytes.NewReader(authBody))
	if err != nil {
		t.Fatal(err)
	}
	var authOut struct {
		Token string `json:"token"`
	}
	err = json.NewDecoder(authResp.Body).Decode(&authOut)
	authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK || err != nil || authOut.Token == "" {
		t.Fatalf("auth %s: status=%d err=%v", name, authResp.StatusCode, err)
	}
	return pr.GateID, authOut.Token
}

func TestE2EEdgeFrontTransportsAndPrivacy(t *testing.T) {
	e := setup(t)
	const sni = "cdn.edge-e2e.test"
	const candCode = "cf110001"
	const clientIP = "114.114.114.5"
	const cfSourceIP = "104.16.0.10"

	certPEM, keyPEM, caPool, leafCert := edgeE2EGenCAAndLeaf(t, []string{sni}, []net.IP{net.ParseIP("127.0.0.1")})
	certRes := e.post("/api/v1/admin/certs", map[string]any{
		"name":     "edgefront-transports-cert",
		"domain":   sni,
		"cert_pem": certPEM,
		"key_pem":  keyPEM,
	}, nil)
	certID := int(certRes["id"].(float64))

	edgeE2EEnsureLoopIP(t, cfSourceIP)
	gateID, paths, helper, stopAgent := edgeE2EStartGate(t, e, "ef-transports", true)
	e.s.Store.Ent.Gate.UpdateOneID(gateID).SetPublicHost("127.0.0.1").ExecX(e.ctx)

	poolRes := e.post("/api/v1/admin/edge-pools", map[string]any{
		"name": "edgefront-e2e-pool",
		"candidates": []map[string]any{{
			"code":  candCode,
			"addr":  "104.16.10.1",
			"label": "CF-Primary",
			"state": "active",
		}},
	}, nil)
	poolID := int(poolRes["id"].(float64))

	wsNode := e.post("/api/v1/admin/nodes", map[string]any{
		"gate_id":      gateID,
		"preset":       "vless-ws-tls",
		"name":         "ef-ws",
		"port":         2053,
		"cert_id":      certID,
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": poolID,
		"settings":     map[string]any{"cdn_host": sni, "ws_path": "/ws-orig"},
	}, nil)
	wsNodeID := int(wsNode["id"].(float64))

	directExit := e.s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gateID), entexit.TagEQ("direct")).OnlyX(e.ctx)
	huNode := e.s.Store.Ent.Node.Create().
		SetGateID(gateID).
		SetExitID(directExit.ID).
		SetName("ef-httpupgrade").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(2083).
		SetNetwork(contracts.EdgeTransportHTTPUpgrade).
		SetSecurity("tls").
		SetCertID(certID).
		SetEdgeMode("edge").
		SetEdgePoolID(poolID).
		SetSettings(map[string]any{
			"cdn_host":         sni,
			"httpupgrade_path": "/hu-orig",
			"ws_path":          "/hu-orig",
			"tls_sni":          sni,
		}).
		SaveX(e.ctx)
	huNodeID := huNode.ID

	xhttpNode := e.post("/api/v1/admin/nodes", map[string]any{
		"gate_id":      gateID,
		"preset":       "vless-xhttp-tls",
		"name":         "ef-xhttp",
		"port":         2087,
		"cert_id":      certID,
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": poolID,
		"settings":     map[string]any{"cdn_host": sni, "xhttp_path": "/xh-orig", "xhttp_mode": "stream-one"},
	}, nil)
	xhttpNodeID := int(xhttpNode["id"].(float64))

	grpcNode := e.post("/api/v1/admin/nodes", map[string]any{
		"gate_id":      gateID,
		"preset":       "vless-grpc-tls",
		"name":         "ef-grpc",
		"port":         2096,
		"cert_id":      certID,
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": poolID,
		"settings":     map[string]any{"cdn_host": sni, "grpc_service_name": "weir-grpc-orig"},
	}, nil)
	grpcNodeID := int(grpcNode["id"].(float64))

	type userInfo struct {
		uid     int
		linkTag string
		uuids   map[int]string
	}
	var users []userInfo
	nodeIDs := []int{wsNodeID, huNodeID, xhttpNodeID, grpcNodeID}
	for i := 1; i <= 3; i++ {
		uRes := e.post("/api/v1/admin/users", map[string]any{
			"email":     fmt.Sprintf("ef-user-%d@e2e.test", i),
			"password":  "E2eUser1",
			"all_nodes": true,
			"unlimited": true,
		}, nil)
		uid := int(uRes["id"].(float64))
		if err := e.s.SyncUser(e.ctx, uid); err != nil {
			t.Fatal(err)
		}
		lk := e.s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(e.ctx)
		if lk.EdgeLinkTag == nil || *lk.EdgeLinkTag == "" {
			t.Fatalf("user %d link missing edge_link_tag", uid)
		}
		creds := map[int]string{}
		for _, nid := range nodeIDs {
			cr := e.s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(nid)).OnlyX(e.ctx)
			creds[nid] = cr.UUID
		}
		users = append(users, userInfo{uid: uid, linkTag: *lk.EdgeLinkTag, uuids: creds})
	}
	e.s.Store.Ent.Gate.UpdateOneID(gateID).AddConfigRevision(1).ExecX(e.ctx)
	e.appliedGate(gateID, "edgefront 4 transports configuration")

	// 硬断言 Xray 落盘配置：log.access=="none"、零 trustedXForwardedFor、回环后端 security=="none"。
	xrayCfgBytes, err := os.ReadFile(filepath.Join(paths.CoresDir, "xray.json"))
	if err != nil {
		t.Fatalf("read deployed xray.json: %v", err)
	}
	xrayCfgLower := strings.ToLower(string(xrayCfgBytes))
	if strings.Contains(xrayCfgLower, "trustedxforwardedfor") || strings.Contains(xrayCfgLower, "trusted_x_forwarded_for") {
		t.Fatalf("deployed xray.json unexpectedly contains trustedXForwardedFor: %s", xrayCfgBytes)
	}
	var xrayDoc map[string]any
	if err := json.Unmarshal(xrayCfgBytes, &xrayDoc); err != nil {
		t.Fatal(err)
	}
	if logMap, _ := xrayDoc["log"].(map[string]any); logMap == nil || logMap["access"] != "none" {
		t.Fatalf("deployed xray.json log.access = %v, want none", xrayDoc["log"])
	}
	managedCount := 0
	for _, rawIn := range xrayDoc["inbounds"].([]any) {
		in := rawIn.(map[string]any)
		tag, _ := in["tag"].(string)
		if !strings.HasPrefix(tag, "inbound-") {
			continue
		}
		managedCount++
		if in["listen"] != "127.0.0.1" {
			t.Fatalf("edge backend inbound %s listen = %v, want 127.0.0.1", tag, in["listen"])
		}
		ss, _ := in["streamSettings"].(map[string]any)
		if ss == nil || ss["security"] != "none" {
			t.Fatalf("edge backend inbound %s streamSettings = %+v, want security=none", tag, ss)
		}
		if _, hasTLS := ss["tlsSettings"]; hasTLS {
			t.Fatalf("edge backend inbound %s unexpectedly has tlsSettings: %+v", tag, ss)
		}
	}
	if managedCount != 4 {
		t.Fatalf("deployed xray.json managed backend inbounds = %d, want 4", managedCount)
	}

	halfBlob := bytes.Repeat([]byte("e"), 48<<10) // 2 * 48 KiB = 96 KiB (> 64 KiB 阈值)
	totalLen := len(halfBlob) * 2
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(halfBlob)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(20 * time.Millisecond)
		_, _ = w.Write(halfBlob)
	}))
	t.Cleanup(target.Close)

	cfHeaders := map[string]string{
		"CF-Connecting-IP": clientIP,
		"CF-Ray":           "8a123456-HKG",
		"CF-Visitor":       `{"scheme":"https"}`,
		"X-Forwarded-For":  clientIP,
		"X-Real-IP":        clientIP,
		"Forwarded":        "for=" + clientIP,
	}

	transports := []struct {
		transport string
		nodeID    int
		efPort    int
	}{
		{contracts.EdgeTransportWS, wsNodeID, 2053},
		{contracts.EdgeTransportHTTPUpgrade, huNodeID, 2083},
		{contracts.EdgeTransportXHTTP, xhttpNodeID, 2087},
		{contracts.EdgeTransportGRPC, grpcNodeID, 2096},
	}

	for _, tc := range transports {
		t.Run("transport-"+tc.transport, func(t *testing.T) {
			proxyPort := edgeE2EStartCFEdgeProxy(
				t,
				leafCert,
				caPool,
				net.JoinHostPort("127.0.0.1", strconv.Itoa(tc.efPort)),
				sni,
				cfSourceIP,
				cfHeaders,
			)
			route := edgeE2ERoutePrefixFromDeployed(t, filepath.Join(paths.CoresDir, "edgefront.json"), tc.nodeID, candCode)
			for idx, u := range users {
				var pathOrSvc string
				if tc.transport == contracts.EdgeTransportGRPC {
					pathOrSvc = route.LinkTagPrefix + u.linkTag
				} else {
					pathOrSvc = strings.TrimRight(route.PathPrefix, "/") + "/" + u.linkTag
				}
				socksPort, stopXray := edgeE2EStartXrayClient(
					t,
					e.xray,
					e.dir,
					fmt.Sprintf("%s-u%d", tc.transport, idx+1),
					tc.transport,
					proxyPort,
					u.uuids[tc.nodeID],
					sni,
					pathOrSvc,
				)
				defer stopXray()
				var lastErr error
				eventually(t, 25*time.Second, fmt.Sprintf("%s user %d proxy transfer", tc.transport, idx+1), func() bool {
					lastErr = fetchVia(socksPort, target.URL+"/payload", totalLen)
					return lastErr == nil
				})
			}
			eventually(t, 15*time.Second, tc.transport+" edge-obs ingested", func() bool {
				rows, qErr := e.s.Store.Ent.EdgeObsRollup.Query().
					Where(
						edgeobsrollup.NodeIDEQ(tc.nodeID),
						edgeobsrollup.CandidateCodeEQ(candCode),
						edgeobsrollup.BucketIDEQ("cn:ct:guangdong"),
					).
					All(e.ctx)
				if qErr != nil || len(rows) == 0 {
					return false
				}
				var totalConns, totalBytes int64
				for _, r := range rows {
					if r.Colo == "HKG" {
						totalConns += r.TrafficConns
						totalBytes += r.BytesDown
					}
				}
				return totalConns >= 3 && totalBytes >= int64(3*totalLen)
			})
		})
	}

	// 验证 EdgeBucketUser 与 Link.LastBucketID，以及物化 EdgeScore 评分接口。
	for _, nid := range nodeIDs {
		buCount := e.s.Store.Ent.EdgeBucketUser.Query().
			Where(
				edgebucketuser.NodeIDEQ(nid),
				edgebucketuser.CandidateCodeEQ(candCode),
				edgebucketuser.BucketIDEQ("cn:ct:guangdong"),
				edgebucketuser.HitEQ(true),
			).
			CountX(e.ctx)
		if buCount != 3 {
			t.Fatalf("node %d EdgeBucketUser hit count = %d, want 3", nid, buCount)
		}
	}
	for _, u := range users {
		lk := e.s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.uid)).OnlyX(e.ctx)
		if lk.LastBucketID != "cn:ct:guangdong" {
			t.Fatalf("user %d Link.LastBucketID = %q, want cn:ct:guangdong", u.uid, lk.LastBucketID)
		}
	}

	if err := e.s.MaterializeEdgeScores(e.ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	scoresBody, _ := e.get(fmt.Sprintf("/api/v1/admin/edge-pools/%d/scores?bucket_id=cn:ct:guangdong", poolID), nil)
	var scoresResp struct {
		Scores []map[string]any `json:"scores"`
	}
	if err := json.Unmarshal(scoresBody, &scoresResp); err != nil {
		t.Fatal(err)
	}
	if len(scoresResp.Scores) != 4 {
		t.Fatalf("materialized cn:ct:guangdong scores count = %d, want 4 (%s)", len(scoresResp.Scores), scoresBody)
	}
	for _, nid := range nodeIDs {
		sc := e.s.Store.Ent.EdgeScore.Query().
			Where(
				edgescore.NodeIDEQ(nid),
				edgescore.CandidateCodeEQ(candCode),
				edgescore.BucketIDEQ("cn:ct:guangdong"),
			).
			OnlyX(e.ctx)
		if sc.DistinctUsers != 3 || sc.ActiveClientHours != 3 || sc.HitClientHours != 3 ||
			sc.Reachability == nil || sc.GoodputP50Bps == nil || *sc.GoodputP50Bps <= 0 ||
			sc.CompositeScore == nil || *sc.CompositeScore <= 0 {
			t.Fatalf("node %d materialized EdgeScore invalid: %+v", nid, sc)
		}
	}

	// 硬断言零客户端 IP 落盘与零泄漏。
	for _, line := range helper.Sup.Logs("xray") {
		if strings.Contains(line, clientIP) {
			t.Fatalf("xray daemon log leaked client IP %s: %s", clientIP, line)
		}
	}
	for _, rootDir := range []string{paths.CoresDir, paths.Data} {
		if err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || strings.HasSuffix(path, ".xdb") {
				return walkErr
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(raw), clientIP) {
				t.Fatalf("file %s on disk leaked client IP %s", path, clientIP)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range e.s.Store.Ent.Audit.Query().AllX(e.ctx) {
		raw, _ := json.Marshal(row)
		if strings.Contains(string(raw), clientIP) {
			t.Fatalf("audit row leaked client IP %s: %s", clientIP, raw)
		}
	}
	for _, row := range e.s.Store.Ent.EdgeObsRollup.Query().AllX(e.ctx) {
		raw, _ := json.Marshal(row)
		if strings.Contains(string(raw), clientIP) {
			t.Fatalf("EdgeObsRollup leaked client IP %s: %s", clientIP, raw)
		}
	}
	for _, row := range e.s.Store.Ent.EdgeScore.Query().AllX(e.ctx) {
		raw, _ := json.Marshal(row)
		if strings.Contains(string(raw), clientIP) {
			t.Fatalf("EdgeScore leaked client IP %s: %s", clientIP, raw)
		}
	}

	// 线上报文级硬断言：切到本地捕获后端验证 4 种传输在真实 Helper EdgeFront 下全部剥除 CF-* / XFF 头。
	stopAgent()
	capPorts := edgeE2EReserveDistinctFreePorts(t, 4)
	wsCapPrefix, _ := contracts.EdgeCandidateRoutePrefix("e2e-salt", int64(wsNodeID), candCode, contracts.EdgeTransportWS)
	huCapPrefix, _ := contracts.EdgeCandidateRoutePrefix("e2e-salt", int64(huNodeID), candCode, contracts.EdgeTransportHTTPUpgrade)
	xhCapPrefix, _ := contracts.EdgeCandidateRoutePrefix("e2e-salt", int64(xhttpNodeID), candCode, contracts.EdgeTransportXHTTP)
	_, grCapLinkPrefix := contracts.EdgeCandidateRoutePrefix("e2e-salt", int64(grpcNodeID), candCode, contracts.EdgeTransportGRPC)
	captureCfg := &contracts.EdgeFrontConfig{
		TrustedCloudflare: contracts.DefaultCloudflareCIDRs(),
		Listeners: []contracts.EdgeFrontListener{
			{
				Port:   2053,
				CertID: int64(certID),
				SNIs:   []string{sni},
				Routes: []contracts.EdgeFrontRoute{{
					NodeID: int64(wsNodeID), CandidateCode: candCode, PathPrefix: wsCapPrefix,
					Transport: contracts.EdgeTransportWS, BackendPort: capPorts[0], OrigPath: "/ws-orig",
				}},
			},
			{
				Port:   2083,
				CertID: int64(certID),
				SNIs:   []string{sni},
				Routes: []contracts.EdgeFrontRoute{{
					NodeID: int64(huNodeID), CandidateCode: candCode, PathPrefix: huCapPrefix,
					Transport: contracts.EdgeTransportHTTPUpgrade, BackendPort: capPorts[1], OrigPath: "/hu-orig",
				}},
			},
			{
				Port:   2087,
				CertID: int64(certID),
				SNIs:   []string{sni},
				Routes: []contracts.EdgeFrontRoute{{
					NodeID: int64(xhttpNodeID), CandidateCode: candCode, PathPrefix: xhCapPrefix,
					Transport: contracts.EdgeTransportXHTTP, BackendPort: capPorts[2], OrigPath: "/xh-orig",
				}},
			},
			{
				Port:   2096,
				CertID: int64(certID),
				SNIs:   []string{sni},
				Routes: []contracts.EdgeFrontRoute{{
					NodeID: int64(grpcNodeID), CandidateCode: candCode, LinkTagPrefix: grCapLinkPrefix,
					Transport: contracts.EdgeTransportGRPC, BackendPort: capPorts[3], OrigServiceName: "weir-grpc-orig",
				}},
			},
		},
	}
	res := helper.Apply(e.ctx, gate.ApplyRequest{EdgeFront: captureCfg})
	if !res.OK {
		t.Fatalf("helper.Apply capture backends failed: %+v", res)
	}

	wsCap, stopWS := edgeE2EStartUpgradeCaptureServer(t, capPorts[0])
	defer stopWS()
	huCap, stopHU := edgeE2EStartUpgradeCaptureServer(t, capPorts[1])
	defer stopHU()
	xhCap, stopXH := edgeE2EStartH2CCaptureServer(t, capPorts[2], false)
	defer stopXH()
	grCap, stopGR := edgeE2EStartH2CCaptureServer(t, capPorts[3], true)
	defer stopGR()

	tagSample := users[0].linkTag
	dialCFUpgrade := func(efPort int, reqPath string) {
		t.Helper()
		d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(cfSourceIP)}}
		conn, err := (&tls.Dialer{
			NetDialer: d,
			Config:    &tls.Config{RootCAs: caPool, ServerName: sni, NextProtos: []string{"http/1.1"}},
		}).DialContext(e.ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		rawReq := "GET " + reqPath + " HTTP/1.1\r\n" +
			"Host: " + sni + "\r\n" +
			"Connection: Upgrade\r\n" +
			"Upgrade: websocket\r\n" +
			"CF-Connecting-IP: " + clientIP + "\r\n" +
			"CF-Ray: 8a123456-HKG\r\n" +
			"CF-Visitor: {\"scheme\":\"https\"}\r\n" +
			"X-Forwarded-For: " + clientIP + "\r\n" +
			"X-Real-IP: " + clientIP + "\r\n" +
			"Forwarded: for=" + clientIP + "\r\n\r\n"
		if _, err := io.WriteString(conn, rawReq); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("upgrade status on port %d = %d, want 101", efPort, resp.StatusCode)
		}
	}

	dialCFUpgrade(2053, wsCapPrefix+"/"+tagSample)
	gotWS := <-wsCap
	if gotWS.path != "/ws-orig" {
		t.Fatalf("ws rewritten path = %q, want /ws-orig", gotWS.path)
	}
	edgeE2EAssertNoSensitiveHeaders(t, gotWS.hdr)

	dialCFUpgrade(2083, huCapPrefix+"/"+tagSample)
	gotHU := <-huCap
	if gotHU.path != "/hu-orig" {
		t.Fatalf("httpupgrade rewritten path = %q, want /hu-orig", gotHU.path)
	}
	edgeE2EAssertNoSensitiveHeaders(t, gotHU.hdr)

	h2cDial := &http2.Transport{
		TLSClientConfig: &tls.Config{RootCAs: caPool, ServerName: sni, NextProtos: []string{"h2"}},
		DialTLSContext: func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
			d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(cfSourceIP)}}
			return (&tls.Dialer{NetDialer: d, Config: cfg}).DialContext(ctx, network, addr)
		},
	}
	defer h2cDial.CloseIdleConnections()
	h2Client := &http.Client{Transport: h2cDial}

	xhReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("https://127.0.0.1:2087%s/%s", xhCapPrefix, tagSample), strings.NewReader("xh"))
	xhReq.Host = sni
	for k, v := range cfHeaders {
		xhReq.Header.Set(k, v)
	}
	xhResp, err := h2Client.Do(xhReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, xhResp.Body)
	xhResp.Body.Close()
	if xhResp.StatusCode != http.StatusOK {
		t.Fatalf("xhttp status = %d", xhResp.StatusCode)
	}
	gotXH := <-xhCap
	if gotXH.path != "/xh-orig" {
		t.Fatalf("xhttp rewritten path = %q, want /xh-orig", gotXH.path)
	}
	edgeE2EAssertNoSensitiveHeaders(t, gotXH.hdr)

	grReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("https://127.0.0.1:2096/%s%s/Tun", grCapLinkPrefix, tagSample), strings.NewReader("gr"))
	grReq.Host = sni
	grReq.Header.Set("Content-Type", "application/grpc")
	grReq.Header.Set("TE", "trailers")
	for k, v := range cfHeaders {
		grReq.Header.Set(k, v)
	}
	grResp, err := h2Client.Do(grReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, grResp.Body)
	grResp.Body.Close()
	if grResp.StatusCode != http.StatusOK {
		t.Fatalf("grpc status = %d", grResp.StatusCode)
	}
	gotGR := <-grCap
	if gotGR.path != "/weir-grpc-orig/Tun" {
		t.Fatalf("grpc rewritten path = %q, want /weir-grpc-orig/Tun", gotGR.path)
	}
	edgeE2EAssertNoSensitiveHeaders(t, gotGR.hdr)
}

func TestE2EEdgeFrontRejectsForgedCFHeaders(t *testing.T) {
	e := setup(t)
	const sni = "forged.edge-e2e.test"
	const candCode = "cf220001"
	const forgedClientIP = "114.114.114.5"
	const untrustedPeerIP = "198.51.100.20"
	const trustedCFIP = "104.16.0.11"

	certPEM, keyPEM, caPool, leafCert := edgeE2EGenCAAndLeaf(t, []string{sni}, []net.IP{net.ParseIP("127.0.0.1")})
	certRes := e.post("/api/v1/admin/certs", map[string]any{
		"name":     "edgefront-forged-cert",
		"domain":   sni,
		"cert_pem": certPEM,
		"key_pem":  keyPEM,
	}, nil)
	certID := int(certRes["id"].(float64))

	edgeE2EEnsureLoopIP(t, untrustedPeerIP)
	edgeE2EEnsureLoopIP(t, trustedCFIP)

	gateID, paths, helper, stopAgent := edgeE2EStartGate(t, e, "ef-forged", true)
	e.s.Store.Ent.Gate.UpdateOneID(gateID).SetPublicHost("127.0.0.1").ExecX(e.ctx)

	poolRes := e.post("/api/v1/admin/edge-pools", map[string]any{
		"name": "forged-cf-pool",
		"candidates": []map[string]any{{
			"code":  candCode,
			"addr":  "104.16.20.1",
			"label": "CF-1",
			"state": "active",
		}},
	}, nil)
	poolID := int(poolRes["id"].(float64))

	wsNode := e.post("/api/v1/admin/nodes", map[string]any{
		"gate_id":      gateID,
		"preset":       "vless-ws-tls",
		"name":         "ef-forged-ws",
		"port":         2053,
		"cert_id":      certID,
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": poolID,
		"settings":     map[string]any{"cdn_host": sni, "ws_path": "/ws-forged"},
	}, nil)
	wsNodeID := int(wsNode["id"].(float64))

	uRes := e.post("/api/v1/admin/users", map[string]any{
		"email":     "forged-cf@e2e.test",
		"password":  "E2eUser1",
		"all_nodes": true,
		"unlimited": true,
	}, nil)
	uid := int(uRes["id"].(float64))
	lk := e.s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(e.ctx)
	cr := e.s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(wsNodeID)).OnlyX(e.ctx)
	linkTag := *lk.EdgeLinkTag
	e.appliedGate(gateID, "edgefront forged cf node applied")

	blob := bytes.Repeat([]byte("f"), 96<<10)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(blob)
	}))
	t.Cleanup(target.Close)

	forgedHeaders := map[string]string{
		"CF-Connecting-IP": forgedClientIP,
		"CF-Ray":           "forged-HKG",
		"CF-Visitor":       `{"scheme":"https"}`,
		"X-Forwarded-For":  forgedClientIP,
		"X-Real-IP":        forgedClientIP,
		"Forwarded":        "for=" + forgedClientIP,
	}

	forgedRoute := edgeE2ERoutePrefixFromDeployed(t, filepath.Join(paths.CoresDir, "edgefront.json"), wsNodeID, candCode)
	forgedDialPath := strings.TrimRight(forgedRoute.PathPrefix, "/") + "/" + linkTag

	// 1. 非 Cloudflare 源 IP（127.0.0.1 与 198.51.100.20）发起真实 Xray 代理流量并伪造 CF-* / XFF 头。
	for _, peerIP := range []string{"127.0.0.1", untrustedPeerIP} {
		proxyPort := edgeE2EStartCFEdgeProxy(
			t,
			leafCert,
			caPool,
			"127.0.0.1:2053",
			sni,
			peerIP,
			forgedHeaders,
		)
		socksPort, stopXray := edgeE2EStartXrayClient(
			t,
			e.xray,
			e.dir,
			"forged-"+strings.ReplaceAll(peerIP, ".", "-"),
			contracts.EdgeTransportWS,
			proxyPort,
			cr.UUID,
			sni,
			forgedDialPath,
		)
		defer stopXray()
		eventually(t, 20*time.Second, "forged peer proxy transfer "+peerIP, func() bool {
			return fetchVia(socksPort, target.URL+"/forged", len(blob)) == nil
		})
	}

	time.Sleep(1200 * time.Millisecond)
	if drained := edgeE2EDrainHelperObs(t, paths.Socket); len(drained) != 0 {
		t.Fatalf("untrusted peer forged headers produced helper obs: %+v", drained)
	}
	if cnt := e.s.Store.Ent.EdgeObsRollup.Query().CountX(e.ctx); cnt != 0 {
		t.Fatalf("untrusted peer forged headers wrote %d EdgeObsRollup rows, want 0", cnt)
	}
	if cnt := e.s.Store.Ent.EdgeBucketUser.Query().CountX(e.ctx); cnt != 0 {
		t.Fatalf("untrusted peer forged headers wrote %d EdgeBucketUser rows, want 0", cnt)
	}
	lkAfter := e.s.Store.Ent.Link.GetX(e.ctx, lk.ID)
	if lkAfter.LastBucketID != "" {
		t.Fatalf("untrusted peer mutated Link.LastBucketID = %q, want empty", lkAfter.LastBucketID)
	}

	// 2. 线上报文硬断言：非 CF 对端伪造头被彻底剥离；同节点切换到 CF 对端 IP 时正常分桶且同样零敏感头泄漏。
	stopAgent()
	capPort := edgeE2EReserveDistinctFreePorts(t, 1)[0]
	forgedOpaquePrefix, _ := contracts.EdgeCandidateRoutePrefix("e2e-salt", int64(wsNodeID), candCode, contracts.EdgeTransportWS)
	res := helper.Apply(e.ctx, gate.ApplyRequest{
		EdgeFront: &contracts.EdgeFrontConfig{
			TrustedCloudflare: contracts.DefaultCloudflareCIDRs(),
			Listeners: []contracts.EdgeFrontListener{{
				Port:   2053,
				CertID: int64(certID),
				SNIs:   []string{sni},
				Routes: []contracts.EdgeFrontRoute{{
					NodeID: int64(wsNodeID), CandidateCode: candCode, PathPrefix: forgedOpaquePrefix,
					Transport: contracts.EdgeTransportWS, BackendPort: capPort, OrigPath: "/ws-forged",
				}},
			}},
		},
	})
	if !res.OK {
		t.Fatalf("helper.Apply capture backend failed: %+v", res)
	}
	capCh, stopCap := edgeE2EStartUpgradeCaptureServer(t, capPort)
	defer stopCap()

	sendWithSourceIP := func(srcIP string) {
		t.Helper()
		d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(srcIP)}}
		conn, err := (&tls.Dialer{
			NetDialer: d,
			Config:    &tls.Config{RootCAs: caPool, ServerName: sni, NextProtos: []string{"http/1.1"}},
		}).DialContext(e.ctx, "tcp", "127.0.0.1:2053")
		if err != nil {
			t.Fatal(err)
		}
		rawReq := fmt.Sprintf("GET %s/%s HTTP/1.1\r\n", forgedOpaquePrefix, linkTag) +
			"Host: " + sni + "\r\n" +
			"Connection: Upgrade\r\n" +
			"Upgrade: websocket\r\n" +
			"CF-Connecting-IP: " + forgedClientIP + "\r\n" +
			"CF-Ray: forged-HKG\r\n" +
			"CF-Visitor: {\"scheme\":\"https\"}\r\n" +
			"X-Forwarded-For: " + forgedClientIP + "\r\n" +
			"X-Real-IP: " + forgedClientIP + "\r\n" +
			"Forwarded: for=" + forgedClientIP + "\r\n\r\n"
		if _, err := io.WriteString(conn, rawReq); err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			_ = conn.Close()
			t.Fatalf("upgrade status = %d, want 101", resp.StatusCode)
		}
		_ = conn.Close()
	}

	for _, srcIP := range []string{"127.0.0.1", untrustedPeerIP} {
		sendWithSourceIP(srcIP)
		got := <-capCh
		if got.path != "/ws-forged" {
			t.Fatalf("untrusted %s backend path = %q, want /ws-forged", srcIP, got.path)
		}
		edgeE2EAssertNoSensitiveHeaders(t, got.hdr)
		if obs := edgeE2EDrainHelperObs(t, paths.Socket); len(obs) != 0 {
			t.Fatalf("untrusted peer %s produced obs: %+v", srcIP, obs)
		}
	}

	// 对照组：来自 Cloudflare CIDR 的连接应剥离请求头并正常分桶至 cn:ct:guangdong。
	sendWithSourceIP(trustedCFIP)
	gotCF := <-capCh
	if gotCF.path != "/ws-forged" {
		t.Fatalf("trusted CF backend path = %q, want /ws-forged", gotCF.path)
	}
	edgeE2EAssertNoSensitiveHeaders(t, gotCF.hdr)
	eventually(t, 5*time.Second, "trusted CF peer produces bucket obs", func() bool {
		obs := edgeE2EDrainHelperObs(t, paths.Socket)
		if len(obs) == 0 {
			return false
		}
		return obs[0].BucketID == "cn:ct:guangdong" && obs[0].Colo == "HKG" &&
			len(obs[0].LinkTagsSeen) == 1 && obs[0].LinkTagsSeen[0] == linkTag
	})
}

func TestE2EEdgeFrontStaticFallbackAndDirectRoutes(t *testing.T) {
	e := setupCenterWithoutXray(t)
	edgeE2ESeedStubXray(t, e)
	const sni = "fallback.edge-e2e.test"
	const candCode = "cf330001"
	const cfSourceIP = "104.16.0.12"
	const clientIP = "114.114.114.5"

	certPEM, keyPEM, caPool, _ := edgeE2EGenCAAndLeaf(t, []string{sni}, []net.IP{net.ParseIP("127.0.0.1")})
	certRes := e.post("/api/v1/admin/certs", map[string]any{
		"name":     "edgefront-fallback-cert",
		"domain":   sni,
		"cert_pem": certPEM,
		"key_pem":  keyPEM,
	}, nil)
	certID := int(certRes["id"].(float64))

	edgeE2EEnsureLoopIP(t, cfSourceIP)
	_, paths, helper, stopAgent := edgeE2EStartGate(t, e, "ef-fallback-direct", true)

	if err := os.MkdirAll(paths.CertsDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.CertsDir, strconv.Itoa(certID)+".crt"), []byte(certPEM), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.CertsDir, strconv.Itoa(certID)+".key"), []byte(keyPEM), 0600); err != nil {
		t.Fatal(err)
	}
	stopAgent()

	capPorts := edgeE2EReserveDistinctFreePorts(t, 4)
	wsCandPrefix, _ := contracts.EdgeCandidateRoutePrefix("e2e-fallback-salt", 101, candCode, contracts.EdgeTransportWS)
	res := helper.Apply(e.ctx, gate.ApplyRequest{
		EdgeFront: &contracts.EdgeFrontConfig{
			TrustedCloudflare: contracts.DefaultCloudflareCIDRs(),
			Listeners: []contracts.EdgeFrontListener{{
				Port:   2083,
				CertID: int64(certID),
				SNIs:   []string{sni},
				Routes: []contracts.EdgeFrontRoute{
					{NodeID: 101, Direct: true, Transport: contracts.EdgeTransportWS, BackendPort: capPorts[1], OrigPath: "/ws-direct"},
					{NodeID: 102, Direct: true, Transport: contracts.EdgeTransportXHTTP, BackendPort: capPorts[2], OrigPath: "/xh-direct"},
					{NodeID: 103, Direct: true, Transport: contracts.EdgeTransportGRPC, BackendPort: capPorts[3], OrigServiceName: "direct.e2e.Tunnel"},
					{NodeID: 101, CandidateCode: candCode, PathPrefix: wsCandPrefix, Transport: contracts.EdgeTransportWS, BackendPort: capPorts[0], OrigPath: "/ws-cand"},
				},
			}},
		},
	})
	if !res.OK {
		t.Fatalf("helper.Apply static/direct config failed: %+v", res)
	}

	candCap, stopCand := edgeE2EStartUpgradeCaptureServer(t, capPorts[0])
	defer stopCand()
	dirWSCap, stopDirWS := edgeE2EStartUpgradeCaptureServer(t, capPorts[1])
	defer stopDirWS()
	dirXHCap, stopDirXH := edgeE2EStartH2CCaptureServer(t, capPorts[2], false)
	defer stopDirXH()
	dirGRCap, stopDirGR := edgeE2EStartH2CCaptureServer(t, capPorts[3], true)
	defer stopDirGR()

	h2cDial := &http2.Transport{
		TLSClientConfig: &tls.Config{RootCAs: caPool, ServerName: sni, NextProtos: []string{"h2"}},
		DialTLSContext: func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
			d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(cfSourceIP)}}
			return (&tls.Dialer{NetDialer: d, Config: cfg}).DialContext(ctx, network, addr)
		},
	}
	defer h2cDial.CloseIdleConnections()
	h2Client := &http.Client{Transport: h2cDial, Timeout: 10 * time.Second}

	for _, okPath := range []string{"/", "/index.html"} {
		req, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, "https://127.0.0.1:2083"+okPath, nil)
		req.Host = sni
		resp, err := h2Client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		lower := strings.ToLower(string(b))
		if resp.StatusCode != http.StatusOK || !strings.Contains(lower, "<html") || strings.Contains(lower, "weir") || strings.Contains(lower, "proxy") {
			t.Fatalf("fallback 200 %s invalid: status=%d body=%s", okPath, resp.StatusCode, b)
		}
	}
	var want404Body string
	for _, nfReq := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/"},
		{http.MethodGet, "/__weir/probe/down?bytes=1024"},
		{http.MethodGet, "/w/101/" + candCode + "/tag1"},
		{http.MethodGet, "/ws-direct/sub"},
		{http.MethodGet, "/unknown-scan"},
	} {
		req, _ := http.NewRequestWithContext(e.ctx, nfReq.method, "https://127.0.0.1:2083"+nfReq.path, nil)
		req.Host = sni
		resp, err := h2Client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("fallback 404 %s %s status = %d", nfReq.method, nfReq.path, resp.StatusCode)
		}
		if want404Body == "" {
			want404Body = string(b)
		} else if string(b) != want404Body {
			t.Fatalf("404 Oracle diff on %s %s", nfReq.method, nfReq.path)
		}
	}

	dialCFWS := func(reqPath string) {
		t.Helper()
		d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(cfSourceIP)}}
		conn, err := (&tls.Dialer{NetDialer: d, Config: &tls.Config{RootCAs: caPool, ServerName: sni, NextProtos: []string{"http/1.1"}}}).DialContext(e.ctx, "tcp", "127.0.0.1:2083")
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		rawReq := "GET " + reqPath + " HTTP/1.1\r\nHost: " + sni + "\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nCF-Connecting-IP: " + clientIP + "\r\nCF-Ray: 1-HKG\r\n\r\n"
		if _, err := io.WriteString(conn, rawReq); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("WS %s failed: resp=%v err=%v", reqPath, resp, err)
		}
	}

	dialCFWS("/ws-direct")
	if got := <-dirWSCap; got.path != "/ws-direct" {
		t.Fatalf("direct ws path = %q", got.path)
	} else {
		edgeE2EAssertNoSensitiveHeaders(t, got.hdr)
	}

	xhReq, _ := http.NewRequestWithContext(e.ctx, http.MethodPost, "https://127.0.0.1:2083/xh-direct/s1", strings.NewReader("xh"))
	xhReq.Host = sni
	xhReq.Header.Set("CF-Connecting-IP", clientIP)
	xhReq.Header.Set("CF-Ray", "1-HKG")
	xhResp, err := h2Client.Do(xhReq)
	if err != nil || xhResp.StatusCode != http.StatusOK {
		t.Fatalf("direct xhttp failed: resp=%v err=%v", xhResp, err)
	}
	xhResp.Body.Close()
	if got := <-dirXHCap; got.path != "/xh-direct/s1" {
		t.Fatalf("direct xhttp path = %q", got.path)
	} else {
		edgeE2EAssertNoSensitiveHeaders(t, got.hdr)
	}

	grReq, _ := http.NewRequestWithContext(e.ctx, http.MethodPost, "https://127.0.0.1:2083/direct.e2e.Tunnel/Call", strings.NewReader("gr"))
	grReq.Host = sni
	grReq.Header.Set("Content-Type", "application/grpc")
	grReq.Header.Set("CF-Connecting-IP", clientIP)
	grReq.Header.Set("CF-Ray", "1-HKG")
	grResp, err := h2Client.Do(grReq)
	if err != nil || grResp.StatusCode != http.StatusOK {
		t.Fatalf("direct grpc failed: resp=%v err=%v", grResp, err)
	}
	grResp.Body.Close()
	if got := <-dirGRCap; got.path != "/direct.e2e.Tunnel/Call" {
		t.Fatalf("direct grpc path = %q", got.path)
	} else {
		edgeE2EAssertNoSensitiveHeaders(t, got.hdr)
	}

	if obs := edgeE2EDrainHelperObs(t, paths.Socket); len(obs) != 0 {
		t.Fatalf("direct routes produced helper obs: %+v", obs)
	}

	dialCFWS(wsCandPrefix + "/tagUser1")
	if got := <-candCap; got.path != "/ws-cand" {
		t.Fatalf("candidate ws path = %q, want /ws-cand", got.path)
	}
	eventually(t, 5*time.Second, "opaque candidate route obs", func() bool {
		obs := edgeE2EDrainHelperObs(t, paths.Socket)
		return len(obs) == 1 && obs[0].NodeID == 101 && obs[0].CandidateCode == candCode &&
			len(obs[0].LinkTagsSeen) == 1 && obs[0].LinkTagsSeen[0] == "tagUser1"
	})
}

func TestE2EDistributionSingleFlightAndThrottling(t *testing.T) {
	e := setupCenterWithoutXray(t)

	oldBase, oldMax := fetch.TransientBackoffBase, fetch.TransientBackoffMax
	fetch.TransientBackoffBase = 80 * time.Millisecond
	fetch.TransientBackoffMax = 160 * time.Millisecond
	t.Cleanup(func() {
		fetch.TransientBackoffBase = oldBase
		fetch.TransientBackoffMax = oldMax
	})

	oldVer := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = oldVer })

	var status200, status503, status504, statusOther5xx atomic.Int32
	resetCounts := func() {
		status200.Store(0)
		status503.Store(0)
		status504.Store(0)
		statusOther5xx.Store(0)
	}

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &edgeE2EStatusRecorder{ResponseWriter: w}
		e.s.Router().ServeHTTP(rec, r)
		switch {
		case rec.status == http.StatusOK || rec.status == http.StatusPartialContent:
			status200.Add(1)
		case rec.status == http.StatusServiceUnavailable:
			status503.Add(1)
		case rec.status == http.StatusGatewayTimeout:
			status504.Add(1)
		case rec.status >= 500:
			statusOther5xx.Add(1)
		}
	}))
	t.Cleanup(tlsSrv.Close)

	type authedGate struct {
		id     int64
		bearer string
	}
	gates := make([]authedGate, 7)
	for i := 0; i < 7; i++ {
		gid, tok := edgeE2EPairAndAuthGate(t, e, tlsSrv.URL, tlsSrv.Client(), fmt.Sprintf("dist-gate-%d", i+1))
		gates[i] = authedGate{id: gid, bearer: tok}
	}

	newAuthedHTTP := func(bearer string) *http.Client {
		baseTransport := tlsSrv.Client().Transport
		return &http.Client{
			Transport: edgeE2ERoundTripFunc(func(req *http.Request) (*http.Response, error) {
				cloned := req.Clone(req.Context())
				cloned.Header.Set("Authorization", "Bearer "+bearer)
				return baseTransport.RoundTrip(cloned)
			}),
		}
	}

	t.Run("single-flight-3-gates-uncached-asset", func(t *testing.T) {
		resetCounts()
		for i := 0; i < 3; i++ {
			e.s.Store.Ent.Gate.UpdateOneID(int(gates[i].id)).SetArch("amd64").ExecX(e.ctx)
		}

		archiveBody := bytes.Repeat([]byte("e2e-kernel-archive-singleflight-"), 1024) // 32 KiB
		sum := sha256.Sum256(archiveBody)
		wantSHA := hex.EncodeToString(sum[:])

		var upstreamHits atomic.Int32
		gateUpstream := make(chan struct{})
		var closeOnce sync.Once
		upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamHits.Add(1)
			select {
			case <-gateUpstream:
			case <-r.Context().Done():
				return
			}
			http.ServeContent(w, r, "xray.zip", time.Time{}, bytes.NewReader(archiveBody))
		}))
		t.Cleanup(func() {
			closeOnce.Do(func() { close(gateUpstream) })
			upstream.Close()
		})
		e.s.GitHub = &ghrelease.Client{HTTP: upstream.Client()}

		e.s.Store.Ent.Resource.Create().
			SetKind("kernel-artifact").
			SetKey("xray:26.9.9:amd64").
			SetData(map[string]any{
				"schema":  contracts.KernelArtifactVersion,
				"kernel":  "xray",
				"version": "26.9.9",
				"arch":    "amd64",
				"urls":    []string{upstream.URL + "/o/r/xray.zip"},
				"sha256":  wantSHA,
				"size":    len(archiveBody),
			}).
			ExecX(e.ctx)

		// 3 台 Gate 首次同时请求未缓存资产，均应在 < 500ms 内快速返 503 asset_preparing（无阻塞、无 504）。
		var initWG sync.WaitGroup
		initErrs := make([]error, 3)
		for i := 0; i < 3; i++ {
			i := i
			initWG.Add(1)
			go func() {
				defer initWG.Done()
				req, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, tlsSrv.URL+"/api/v1/agent/kernel-assets/xray/26.9.9", nil)
				req.Header.Set("Authorization", "Bearer "+gates[i].bearer)
				started := time.Now()
				resp, err := tlsSrv.Client().Do(req)
				if err != nil {
					initErrs[i] = err
					return
				}
				defer resp.Body.Close()
				if time.Since(started) >= 500*time.Millisecond {
					initErrs[i] = errors.New("initial asset preparing response exceeded 500ms")
					return
				}
				if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
					initErrs[i] = fmt.Errorf("unexpected status=%d retry=%q", resp.StatusCode, resp.Header.Get("Retry-After"))
					return
				}
			}()
		}
		initWG.Wait()
		for i, err := range initErrs {
			if err != nil {
				t.Fatalf("gate %d initial request failed: %v", i, err)
			}
		}

		// 放行上游响应，3 台并发下载全部成功且上游仅触发 1 次下载。
		closeOnce.Do(func() { close(gateUpstream) })

		dests := make([]string, 3)
		var eg errgroup.Group
		for i := 0; i < 3; i++ {
			i := i
			dest := filepath.Join(t.TempDir(), fmt.Sprintf("xray-%d.zip", i))
			dests[i] = dest
			eg.Go(func() error {
				return fetch.Download(e.ctx, fetch.Request{
					URLs:                 []string{tlsSrv.URL + "/api/v1/agent/kernel-assets/xray/26.9.9"},
					Dest:                 dest,
					SHA256:               wantSHA,
					MaxSize:              int64(len(archiveBody)),
					HTTP:                 newAuthedHTTP(gates[i].bearer),
					MinSpeed:             -1,
					TransientRetryBudget: 30 * time.Second,
				})
			})
		}
		if err := eg.Wait(); err != nil {
			t.Fatalf("3 gates concurrent asset download failed: %v", err)
		}

		if upstreamHits.Load() != 1 {
			t.Fatalf("upstream fetch hits = %d, want 1 (singleflight)", upstreamHits.Load())
		}
		if status504.Load() != 0 || statusOther5xx.Load() != 0 {
			t.Fatalf("unexpected 5xx counts: 504=%d other5xx=%d", status504.Load(), statusOther5xx.Load())
		}
		for i, dest := range dests {
			got, err := os.ReadFile(dest)
			if err != nil || !bytes.Equal(got, archiveBody) {
				t.Fatalf("gate %d downloaded asset mismatch: err=%v len=%d", i, err, len(got))
			}
		}
		cacheEntries, err := os.ReadDir(filepath.Join(e.s.Config.DataDir, "kernel-archives"))
		if err != nil {
			t.Fatal(err)
		}
		if len(cacheEntries) != 1 || cacheEntries[0].Name() != wantSHA {
			t.Fatalf("unexpected kernel-archives entries: %+v", cacheEntries)
		}
	})

	t.Run("throttled-7-gates-shared-pacer", func(t *testing.T) {
		resetCounts()
		buildinfo.Version = "0.1.20"

		otherArch := "arm64"
		if runtime.GOARCH == "arm64" {
			otherArch = "amd64"
		}
		for _, g := range gates {
			e.s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetArch(otherArch).ExecX(e.ctx)
		}

		const rateBps = 64 << 10
		e.s.Store.Ent.Setting.Create().
			SetKey("worker-policy").
			SetValue(map[string]any{
				"schema":   1,
				"external": map[string]any{},
				"site":     map[string]any{"bandwidth_bytes_per_second": rateBps},
			}).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			ExecX(e.ctx)

		relDir := filepath.Join(e.s.Config.DataDir, "releases", "0.1.20", otherArch)
		if err := os.MkdirAll(relDir, 0o755); err != nil {
			t.Fatal(err)
		}
		releaseBody := bytes.Repeat([]byte("weir-e2e-throttled-release-chunk"), 4096) // 128 KiB
		sum := sha256.Sum256(releaseBody)
		wantSHA := hex.EncodeToString(sum[:])
		if err := os.WriteFile(filepath.Join(relDir, "weir"), releaseBody, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(relDir, "weir.sha256"), []byte(wantSHA), 0o644); err != nil {
			t.Fatal(err)
		}

		dests := make([]string, 7)
		startedAt := time.Now()
		var eg errgroup.Group
		for i, g := range gates {
			i, g := i, g
			dest := filepath.Join(t.TempDir(), fmt.Sprintf("weir-gate-%d", i))
			dests[i] = dest
			eg.Go(func() error {
				return fetch.Download(e.ctx, fetch.Request{
					URLs:                 []string{tlsSrv.URL + "/api/v1/agent/release/0.1.20"},
					Dest:                 dest,
					SHA256:               wantSHA,
					MaxSize:              int64(len(releaseBody)),
					HTTP:                 newAuthedHTTP(g.bearer),
					MinSpeed:             -1,
					TransientRetryBudget: 90 * time.Second,
				})
			})
		}
		if err := eg.Wait(); err != nil {
			t.Fatalf("7 gates concurrent release download failed: %v", err)
		}
		elapsed := time.Since(startedAt)

		if status504.Load() != 0 || statusOther5xx.Load() != 0 {
			t.Fatalf("unexpected 504/5xx during 7-gate throttled distribution: 504=%d other5xx=%d", status504.Load(), statusOther5xx.Load())
		}
		if status503.Load() < 4 {
			t.Fatalf("expected >= 4 HTTP 503 backpressure responses for 7 gates under 3 slots, got %d", status503.Load())
		}
		// 7 * 128 KiB = 896 KiB @ 64 KiB/s 全局共享限速理论至少需要 14s，验证 >= 10s。
		if elapsed < 10*time.Second {
			t.Fatalf("7 gates total download duration = %v, expected >= 10s proving global distPacer throttling", elapsed)
		}
		for i, dest := range dests {
			got, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("gate %d read file err: %v", i, err)
			}
			gotSum := sha256.Sum256(got)
			if hex.EncodeToString(gotSum[:]) != wantSHA || !bytes.Equal(got, releaseBody) {
				t.Fatalf("gate %d sha256 mismatch: got %x want %s", i, gotSum, wantSHA)
			}
		}
	})
}

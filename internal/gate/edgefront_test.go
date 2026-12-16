package gate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/packages/contracts"
)

func reserveFreeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func writeTestCertPair(t *testing.T, dir string, certID int64, dnsNames []string, ips []net.IP) (*x509.CertPool, [32]byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "weir-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	idStr := strconv.FormatInt(certID, 10)
	if err := os.WriteFile(filepath.Join(dir, idStr+".crt"), certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, idStr+".key"), keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return pool, sha256.Sum256(der)
}

type xdbSegmentSpec struct {
	start  netip.Addr
	end    netip.Addr
	region string
}

func buildTestXDBFile(t *testing.T, dir, name string, v6 bool, segs []xdbSegmentSpec) string {
	t.Helper()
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

	ipBytesFor := func(addr netip.Addr) []byte {
		if v6 {
			a := addr.As16()
			return a[:]
		}
		a := addr.As4()
		return a[:]
	}
	writeIndexAddr := func(ip []byte) {
		if v6 {
			buf.Write(ip)
			return
		}
		buf.Write([]byte{ip[3], ip[2], ip[1], ip[0]})
	}
	segSize := uint32(xdb.IPv4.SegmentIndexSize)
	if v6 {
		segSize = uint32(xdb.IPv6.SegmentIndexSize)
	}
	for i, seg := range segs {
		sb := ipBytesFor(seg.start)
		eb := ipBytesFor(seg.end)
		pos := uint32(buf.Len())
		writeIndexAddr(sb)
		writeIndexAddr(eb)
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
	if len(segs) == 0 {
		segEndPtr = segStartPtr
	}
	raw := buf.Bytes()
	binary.LittleEndian.PutUint16(raw[0:2], xdb.Structure30)
	binary.LittleEndian.PutUint16(raw[2:4], uint16(xdb.VectorIndexPolicy))
	binary.LittleEndian.PutUint32(raw[4:8], 1700000000)
	binary.LittleEndian.PutUint32(raw[8:12], segStartPtr)
	binary.LittleEndian.PutUint32(raw[12:16], segEndPtr)
	ipVer := xdb.IPv4VersionNo
	if v6 {
		ipVer = xdb.IPv6VersionNo
	}
	binary.LittleEndian.PutUint16(raw[16:18], uint16(ipVer))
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
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, raw, 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func assertNoSensitiveHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for k := range h {
		lower := strings.ToLower(k)
		if strings.HasPrefix(lower, "cf-") || lower == "x-forwarded-for" || lower == "x-real-ip" || lower == "forwarded" {
			t.Fatalf("sensitive origin header leaked to backend: %s: %v", k, h[k])
		}
	}
}

func startEchoUpgradeBackend(t *testing.T) (int, <-chan *http.Request) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	reqs := make(chan *http.Request, 16)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cloned := r.Clone(context.Background())
			reqs <- cloned
			conn, rw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				http.Error(w, err.Error(), 500)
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
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port, reqs
}

func TestEdgeFrontWSAndHTTPUpgradeStripAndRewrite(t *testing.T) {
	wsPort, wsReqs := startEchoUpgradeBackend(t)
	huPort, huReqs := startEchoUpgradeBackend(t)

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 1, []string{"edge.example.test"}, []net.IP{net.ParseIP("127.0.0.1")})
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 10, "cf1", contracts.EdgeTransportWS)
	huPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 11, "cf2", contracts.EdgeTransportHTTPUpgrade)
	cfg := &contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 1,
			SNIs:   []string{"edge.example.test"},
			Routes: []contracts.EdgeFrontRoute{
				{NodeID: 10, CandidateCode: "cf1", PathPrefix: wsPrefix, Transport: contracts.EdgeTransportWS, BackendPort: wsPort, OrigPath: "/ws-orig"},
				{NodeID: 11, CandidateCode: "cf2", PathPrefix: huPrefix, Transport: contracts.EdgeTransportHTTPUpgrade, BackendPort: huPort, OrigPath: "/hu-orig"},
			},
		}},
	}
	if err := ef.Apply(cfg); err != nil {
		t.Fatal(err)
	}

	// SNI 不匹配时必须拒绝握手。
	badConn, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)), &tls.Config{
		RootCAs:    pool,
		ServerName: "wrong.example.test",
	})
	if err == nil {
		_ = badConn.Close()
		t.Fatal("mismatched SNI handshake unexpectedly succeeded")
	}

	dialUpgrade := func(path, payload string) *http.Request {
		t.Helper()
		conn, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)), &tls.Config{
			RootCAs:    pool,
			ServerName: "edge.example.test",
			NextProtos: []string{"http/1.1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		rawReq := "GET " + path + " HTTP/1.1\r\n" +
			"Host: edge.example.test\r\n" +
			"Connection: Upgrade\r\n" +
			"Upgrade: websocket\r\n" +
			"CF-Connecting-IP: 198.51.100.77\r\n" +
			"CF-Ray: 8a123456-SJC\r\n" +
			"CF-Visitor: {\"scheme\":\"https\"}\r\n" +
			"X-Forwarded-For: 198.51.100.77\r\n" +
			"X-Real-IP: 198.51.100.77\r\n" +
			"Forwarded: for=198.51.100.77\r\n\r\n"
		if _, err := io.WriteString(conn, rawReq); err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("upgrade status = %d, want 101", resp.StatusCode)
		}
		if _, err := io.WriteString(conn, payload); err != nil {
			t.Fatal(err)
		}
		echo := make([]byte, len(payload))
		if _, err := io.ReadFull(br, echo); err != nil {
			t.Fatal(err)
		}
		if string(echo) != payload {
			t.Fatalf("echo = %q, want %q", echo, payload)
		}
		_ = conn.Close()
		return nil
	}

	dialUpgrade(wsPrefix+"/tagWS", "hello-ws-tunnel")
	wsReq := <-wsReqs
	if wsReq.URL.Path != "/ws-orig" {
		t.Fatalf("ws rewritten path = %q, want /ws-orig", wsReq.URL.Path)
	}
	assertNoSensitiveHeaders(t, wsReq.Header)

	dialUpgrade(huPrefix+"/tagHU", "hello-httpupgrade-tunnel")
	huReq := <-huReqs
	if huReq.URL.Path != "/hu-orig" {
		t.Fatalf("httpupgrade rewritten path = %q, want /hu-orig", huReq.URL.Path)
	}
	assertNoSensitiveHeaders(t, huReq.Header)

	waitEdgeObs(t, ef, "ws and httpupgrade opaque linkTags", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		return len(buckets) >= 2
	})
	obs := ef.DrainObs()
	seenTags := map[string]bool{}
	for _, r := range obs {
		for _, tag := range r.LinkTagsSeen {
			seenTags[tag] = true
		}
	}
	if !seenTags["tagWS"] || !seenTags["tagHU"] {
		t.Fatalf("opaque prefix failed to extract linkTags: %+v", obs)
	}
}

func TestEdgeFrontXHTTPAndGRPCViaH2C(t *testing.T) {
	var xhttpProto int
	var xhttpPath, xhttpQuery string
	var xhttpHdr http.Header
	xhLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = xhLn.Close() })
	xhSrv := &http.Server{
		Handler: h2c.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			xhttpProto = r.ProtoMajor
			xhttpPath = r.URL.Path
			xhttpQuery = r.URL.RawQuery
			xhttpHdr = r.Header.Clone()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("xhttp-ok"))
		}), &http2.Server{}),
	}
	go func() { _ = xhSrv.Serve(xhLn) }()
	t.Cleanup(func() { _ = xhSrv.Close() })

	var grpcProto int
	var grpcPath string
	var grpcHdr http.Header
	grLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = grLn.Close() })
	grSrv := &http.Server{
		Handler: h2c.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			grpcProto = r.ProtoMajor
			grpcPath = r.URL.Path
			grpcHdr = r.Header.Clone()
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("grpc-frame"))
			w.Header().Set("Grpc-Status", "0")
			w.Header().Set("Grpc-Message", "ok")
		}), &http2.Server{}),
	}
	go func() { _ = grSrv.Serve(grLn) }()
	t.Cleanup(func() { _ = grSrv.Close() })

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 2, []string{"h2.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	xhPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 20, "cfx", contracts.EdgeTransportXHTTP)
	_, grLinkPrefix := contracts.EdgeCandidateRoutePrefix("test-salt", 21, "cfg", contracts.EdgeTransportGRPC)
	err = ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 2,
			SNIs:   []string{"h2.example.test"},
			Routes: []contracts.EdgeFrontRoute{
				{NodeID: 20, CandidateCode: "cfx", PathPrefix: xhPrefix, Transport: contracts.EdgeTransportXHTTP, BackendPort: xhLn.Addr().(*net.TCPAddr).Port, OrigPath: "/xh"},
				{NodeID: 21, CandidateCode: "cfg", LinkTagPrefix: grLinkPrefix, Transport: contracts.EdgeTransportGRPC, BackendPort: grLn.Addr().(*net.TCPAddr).Port, OrigServiceName: "my.xray.Proxy"},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	h2Client := &http.Client{
		Transport: &http2.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "h2.example.test"},
			DialTLSContext: func(ctx context.Context, network, _ string, cfg *tls.Config) (net.Conn, error) {
				return (&tls.Dialer{Config: cfg}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)))
			},
		},
	}
	defer h2Client.CloseIdleConnections()

	req1, _ := http.NewRequest(http.MethodPost, "https://h2.example.test"+xhPrefix+"/tagX/sess1/0?seq=7", strings.NewReader("payload"))
	req1.Header.Set("CF-Connecting-IP", "203.0.113.9")
	req1.Header.Set("CF-Ray", "111-NRT")
	req1.Header.Set("X-Forwarded-For", "203.0.113.9")
	req1.Header.Set("X-Real-IP", "203.0.113.9")
	req1.Header.Set("Forwarded", "for=203.0.113.9")
	resp1, err := h2Client.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()
	if resp1.StatusCode != 200 || string(b1) != "xhttp-ok" || xhttpProto != 2 || xhttpPath != "/xh/sess1/0" || xhttpQuery != "seq=7" {
		t.Fatalf("xhttp backend = proto=%d path=%q query=%q resp=%d/%q", xhttpProto, xhttpPath, xhttpQuery, resp1.StatusCode, b1)
	}
	assertNoSensitiveHeaders(t, xhttpHdr)

	req2, _ := http.NewRequest(http.MethodPost, "https://h2.example.test/"+grLinkPrefix+"tagG/Tun", strings.NewReader("req"))
	req2.Header.Set("Content-Type", "application/grpc")
	req2.Header.Set("TE", "trailers")
	req2.Header.Set("CF-Connecting-IP", "203.0.113.9")
	req2.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp2, err := h2Client.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != 200 || string(b2) != "grpc-frame" || grpcProto != 2 || grpcPath != "/my.xray.Proxy/Tun" {
		t.Fatalf("grpc backend = proto=%d path=%q resp=%d/%q", grpcProto, grpcPath, resp2.StatusCode, b2)
	}
	if resp2.Trailer.Get("Grpc-Status") != "0" || resp2.Trailer.Get("Grpc-Message") != "ok" {
		t.Fatalf("grpc trailers lost: %+v", resp2.Trailer)
	}
	assertNoSensitiveHeaders(t, grpcHdr)

	waitEdgeObs(t, ef, "xhttp and grpc opaque linkTags", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		return len(buckets) >= 2
	})
	obs := ef.DrainObs()
	seenTags := map[string]bool{}
	for _, r := range obs {
		for _, tag := range r.LinkTagsSeen {
			seenTags[tag] = true
		}
	}
	if !seenTags["tagX"] || !seenTags["tagG"] {
		t.Fatalf("xhttp/grpc opaque prefix failed to extract linkTags: %+v", obs)
	}
}

func waitEdgeObs(t *testing.T, ef *edgeFrontService, desc string, cond func(map[edgeObsKey]*edgeObsEntry) bool) {
	t.Helper()
	if ef == nil || ef.obs == nil {
		t.Fatalf("edgefront obs aggregator is nil (%s)", desc)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		ef.obs.mu.Lock()
		if cond(ef.obs.buckets) {
			ef.obs.mu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			snap := make([]contracts.EdgeObsBucketReport, 0, len(ef.obs.buckets))
			for _, e := range ef.obs.buckets {
				snap = append(snap, e.report)
			}
			ef.obs.mu.Unlock()
			t.Fatalf("timed out waiting for edge obs (%s); buckets=%+v", desc, snap)
		}
		ef.obs.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
}

func TestEdgeFrontUntrustedCFRejectedAndZeroIPLeak(t *testing.T) {
	xdbDir := t.TempDir()
	buildTestXDBFile(t, xdbDir, contracts.NetbucketV4Name, false, []xdbSegmentSpec{
		{start: netip.MustParseAddr("114.114.114.1"), end: netip.MustParseAddr("114.114.114.255"), region: "中国|广东省|深圳市|电信|CN"},
	})
	cache := netbucket.OpenDir(xdbDir)
	t.Cleanup(func() { _ = cache.Close() })

	var mu sync.Mutex
	var loggedBytes bytes.Buffer
	var backendSeenBody string
	var backendSeenHeaders http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		backendSeenHeaders = r.Header.Clone()
		backendSeenBody = r.URL.Path
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(backend.Close)
	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(backend.URL, "http://"))
	bePort, _ := strconv.Atoi(portStr)

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 3, []string{"cf.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, xdbDir, "127.0.0.1")
	ef.errLog = newCaptureLogger(&loggedBytes)
	ef.SetNetbucketCache(cache)
	t.Cleanup(ef.Close)

	// TrustedCloudflare 不包含 127.0.0.1，模拟非 CF 对端伪造 CF-*。
	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 30, "cf1", contracts.EdgeTransportWS)
	cfg := &contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"173.245.48.0/20"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 3,
			SNIs:   []string{"cf.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID: 30, CandidateCode: "cf1", PathPrefix: wsPrefix, Transport: contracts.EdgeTransportWS, BackendPort: bePort, OrigPath: "/orig",
			}},
		}},
	}
	if err := ef.Apply(cfg); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "cf.example.test"},
		},
	}
	defer client.CloseIdleConnections()

	doReq := func(clientIP, ray string) {
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+wsPrefix+"/tagZ", nil)
		req.Host = "cf.example.test"
		req.Header.Set("CF-Connecting-IP", clientIP)
		req.Header.Set("CF-Ray", ray)
		req.Header.Set("X-Forwarded-For", clientIP)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	// 1. 伪造 CF-*：必须剥头转发且绝不入桶。
	doReq("114.114.114.5", "forged-HKG")
	if obs := ef.DrainObs(); len(obs) != 0 {
		t.Fatalf("untrusted peer CF-* must not be recorded, got %+v", obs)
	}
	mu.Lock()
	assertNoSensitiveHeaders(t, backendSeenHeaders)
	if backendSeenBody != "/orig" {
		t.Fatalf("backend path = %q", backendSeenBody)
	}
	mu.Unlock()

	// 2. 热更新白名单加入 127.0.0.1/32 并验证零 IP 入桶与 "unknown" 兜底。
	cfg.TrustedCloudflare = []string{"127.0.0.1/32"}
	if err := ef.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	doReq("114.114.114.5", "real1-HKG")
	doReq("10.0.0.8", "real2-SJC")

	waitEdgeObs(t, ef, "2 buckets enqueued", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		return len(buckets) >= 2
	})
	obs := ef.DrainObs()
	if len(obs) != 2 {
		t.Fatalf("expected 2 bucket reports, got %+v", obs)
	}
	rawJSON, _ := json.Marshal(obs)
	if strings.Contains(string(rawJSON), "114.114.114.5") || strings.Contains(string(rawJSON), "10.0.0.8") || strings.Contains(string(rawJSON), "127.0.0.1") {
		t.Fatalf("raw client IP leaked in EdgeObsBatch: %s", rawJSON)
	}
	if strings.Contains(loggedBytes.String(), "114.114.114.5") || strings.Contains(loggedBytes.String(), "10.0.0.8") {
		t.Fatalf("raw client IP leaked in edgefront logs: %s", loggedBytes.String())
	}

	gotBuckets := map[string]contracts.EdgeObsBucketReport{}
	for _, r := range obs {
		gotBuckets[r.BucketID] = r
	}
	if r, ok := gotBuckets["cn:ct:guangdong"]; !ok || r.Colo != "HKG" || r.HCHits != 1 || len(r.LinkTagsSeen) != 1 || r.LinkTagsSeen[0] != "tagZ" {
		t.Fatalf("public IP report mismatch: %+v", gotBuckets)
	}
	if r, ok := gotBuckets[netbucket.BucketUnknown]; !ok || r.Colo != "SJC" || r.HCHits != 1 {
		t.Fatalf("private IP must map strictly to unknown: %+v", gotBuckets)
	}

	// 3. VIndexCache 未就绪时严返 "unknown"。
	ef.SetNetbucketCache(nil)
	doReq("114.114.114.5", "real3-LAX")
	waitEdgeObs(t, ef, "1 unknown bucket enqueued", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		if len(buckets) != 1 {
			return false
		}
		for k := range buckets {
			return k.BucketID == netbucket.BucketUnknown
		}
		return false
	})
	obsNil := ef.DrainObs()
	if len(obsNil) != 1 || obsNil[0].BucketID != netbucket.BucketUnknown {
		t.Fatalf("unready cache must return unknown, got %+v", obsNil)
	}
}

func TestEdgeFrontObservationClassification(t *testing.T) {
	var mode atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0: // 1 KiB (< 64 KiB)
			w.WriteHeader(200)
			_, _ = w.Write(bytes.Repeat([]byte("a"), 1024))
		case 1: // 64 KiB (>= 64 KiB)
			w.WriteHeader(200)
			_, _ = w.Write(bytes.Repeat([]byte("b"), 64<<10))
		case 2: // 502 error
			w.WriteHeader(502)
		}
	}))
	t.Cleanup(backend.Close)
	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(backend.URL, "http://"))
	bePort, _ := strconv.Atoi(portStr)

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 4, []string{"obs.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	baseTime := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	curTime := baseTime
	setTime := func(ts time.Time) {
		timeMu.Lock()
		curTime = ts
		timeMu.Unlock()
	}
	var startedOnce atomic.Bool
	ef.nowFn = func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		if !startedOnce.Swap(true) {
			return baseTime
		}
		return curTime
	}

	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 40, "cf1", contracts.EdgeTransportWS)
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 4,
			SNIs:   []string{"obs.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID: 40, CandidateCode: "cf1", PathPrefix: wsPrefix, Transport: contracts.EdgeTransportWS, BackendPort: bePort,
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "obs.example.test"}}}
	defer client.CloseIdleConnections()

	call := func() {
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+wsPrefix+"/t1", nil)
		req.Host = "obs.example.test"
		req.Header.Set("CF-Connecting-IP", "203.0.113.10")
		req.Header.Set("CF-Ray", "1-SJC")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	waitTotalObs := func(want int64) {
		t.Helper()
		waitEdgeObs(t, ef, "total obs count="+strconv.FormatInt(want, 10), func(buckets map[edgeObsKey]*edgeObsEntry) bool {
			var total int64
			for _, e := range buckets {
				total += e.report.HCHits + e.report.TrafficConns + e.report.ErrCount
			}
			return total >= want
		})
	}

	// <64KiB && <10s -> HCHits++
	mode.Store(0)
	startedOnce.Store(false)
	setTime(baseTime.Add(100 * time.Millisecond))
	call()
	waitTotalObs(1)
	// >=64KiB -> TrafficConns++
	mode.Store(1)
	startedOnce.Store(false)
	setTime(baseTime.Add(100 * time.Millisecond))
	call()
	waitTotalObs(2)
	// 502 -> ErrCount++
	mode.Store(2)
	startedOnce.Store(false)
	setTime(baseTime.Add(100 * time.Millisecond))
	call()
	waitTotalObs(3)

	obs := ef.DrainObs()
	if len(obs) != 1 {
		t.Fatalf("obs = %+v", obs)
	}
	r := obs[0]
	if r.HCHits != 1 || r.TrafficConns != 1 || r.BytesDown != 64<<10 || r.ErrCount != 1 || r.DurationMS != 100 || r.LowGoodputConns != 0 {
		t.Fatalf("classification mismatch: %+v", r)
	}

	// 完整边界表驱动测试：F1 + N3（含 Direct、纯空闲、4-64KiB 速率两分支、>=64KiB 低速与达标、负脏值及合并累加）。
	cases := []struct {
		name             string
		route            contracts.EdgeFrontRoute
		bytesDown        int64
		activeDur        time.Duration
		failed           bool
		wantReports      int
		wantHCHits       int64
		wantTrafficConns int64
		wantLowGoodput   int64
		wantBytesDown    int64
		wantDurationMS   int64
		wantErrCount     int64
	}{
		{
			name:        "direct_ignored",
			route:       contracts.EdgeFrontRoute{NodeID: 41, Direct: true, Transport: contracts.EdgeTransportWS, BackendPort: 29000, OrigPath: "/ws"},
			bytesDown:   128 << 10,
			activeDur:   500 * time.Millisecond,
			wantReports: 0,
		},
		{
			name:        "pure_idle_below_4kib_and_10s",
			route:       contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1"},
			bytesDown:   4095,
			activeDur:   10 * time.Second,
			wantReports: 0,
		},
		{
			name:             "mid_4k_64k_stalled_default_threshold_low_goodput",
			route:            contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1", MinGoodputBps: 0},
			bytesDown:        16 << 10, // 16384 B / 10s = 1638 B/s < DefaultStalledTransferBytesPerSec (8192)
			activeDur:        10 * time.Second,
			wantReports:      1,
			wantTrafficConns: 1,
			wantLowGoodput:   1,
			wantBytesDown:    16 << 10,
			wantDurationMS:   10000,
		},
		{
			name:             "mid_4k_64k_n3_above_custom_min_goodput_not_dropped",
			route:            contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1", MinGoodputBps: 4096},
			bytesDown:        64000, // 64000 B / 10s = 6400 B/s >= 4096 B/s
			activeDur:        10 * time.Second,
			wantReports:      1,
			wantTrafficConns: 1,
			wantLowGoodput:   0,
			wantBytesDown:    64000,
			wantDurationMS:   10000,
		},
		{
			name:             "mid_4k_64k_n3_below_custom_min_goodput",
			route:            contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1", MinGoodputBps: 4096},
			bytesDown:        16 << 10, // 16384 B / 10s = 1638 B/s < 4096 B/s
			activeDur:        10 * time.Second,
			wantReports:      1,
			wantTrafficConns: 1,
			wantLowGoodput:   1,
			wantBytesDown:    16 << 10,
			wantDurationMS:   10000,
		},
		{
			name:             "large_64k_plus_below_min_goodput",
			route:            contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1", MinGoodputBps: 200000},
			bytesDown:        128 << 10, // 131072 B / 1s = 131072 B/s < 200000
			activeDur:        time.Second,
			wantReports:      1,
			wantTrafficConns: 1,
			wantLowGoodput:   1,
			wantBytesDown:    128 << 10,
			wantDurationMS:   1000,
		},
		{
			name:             "large_64k_plus_above_min_goodput_and_zero_dur_clamped",
			route:            contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1", MinGoodputBps: 200000},
			bytesDown:        64 << 10,
			activeDur:        0, // clamped to 1ms => 64MiB/s >= 200000
			wantReports:      1,
			wantTrafficConns: 1,
			wantLowGoodput:   0,
			wantBytesDown:    64 << 10,
			wantDurationMS:   1,
		},
		{
			name:        "small_short_hc_hit",
			route:       contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1"},
			bytesDown:   16 << 10,
			activeDur:   9999 * time.Millisecond,
			wantReports: 1,
			wantHCHits:  1,
		},
		{
			name:         "negative_dirty_inputs_and_failed",
			route:        contracts.EdgeFrontRoute{NodeID: 41, CandidateCode: "c1"},
			bytesDown:    -100,
			activeDur:    -time.Second,
			failed:       true,
			wantReports:  1,
			wantErrCount: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agg := newEdgeObsAggregator()
			agg.Record(tc.route, netbucket.BucketUnknown, "SJC", "t1", tc.bytesDown, tc.activeDur, tc.failed, baseTime)
			got := agg.Drain()
			if len(got) != tc.wantReports {
				t.Fatalf("Drain() len = %d, want %d (%+v)", len(got), tc.wantReports, got)
			}
			if tc.wantReports == 0 {
				return
			}
			rep := got[0]
			if rep.HCHits != tc.wantHCHits ||
				rep.TrafficConns != tc.wantTrafficConns ||
				rep.LowGoodputConns != tc.wantLowGoodput ||
				rep.BytesDown != tc.wantBytesDown ||
				rep.DurationMS != tc.wantDurationMS ||
				rep.ErrCount != tc.wantErrCount {
				t.Fatalf("report mismatch: got %+v, want hc=%d traffic=%d low=%d bytes=%d dur=%d err=%d",
					rep, tc.wantHCHits, tc.wantTrafficConns, tc.wantLowGoodput, tc.wantBytesDown, tc.wantDurationMS, tc.wantErrCount)
			}
		})
	}

	merged := mergeEdgeObsReports(
		[]contracts.EdgeObsBucketReport{{NodeID: 1, CandidateCode: "c1", BucketID: "b1", HourAt: baseTime, TrafficConns: 1, LowGoodputConns: 1, BytesDown: 4096, DurationMS: 10000}},
		[]contracts.EdgeObsBucketReport{{NodeID: 1, CandidateCode: "c1", BucketID: "b1", HourAt: baseTime, TrafficConns: 2, LowGoodputConns: 2, BytesDown: 8192, DurationMS: 20000}},
	)
	if len(merged) != 1 || merged[0].TrafficConns != 3 || merged[0].LowGoodputConns != 3 || merged[0].BytesDown != 12288 || merged[0].DurationMS != 30000 {
		t.Fatalf("mergeEdgeObsReports dropped LowGoodputConns or counters: %+v", merged)
	}
}

func TestEdgeFrontStaticFallbackZeroOracle(t *testing.T) {
	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 5, []string{"fallback.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	candPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 1, "c1", contracts.EdgeTransportWS)
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 5,
			SNIs:   []string{"fallback.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID:        1,
				CandidateCode: "c1",
				PathPrefix:    candPrefix,
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   29999,
				OrigPath:      "/ws-cand",
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "fallback.example.test"}}}
	defer client.CloseIdleConnections()

	assertNoFingerprintWords := func(t *testing.T, body string, hdr http.Header) {
		t.Helper()
		lower := strings.ToLower(body)
		for _, kw := range []string{"weir", "proxy", "edgefront", "xray", "probe", "cloudflare", "tunnel"} {
			if strings.Contains(lower, kw) {
				t.Fatalf("fallback leaked keyword %q: %s", kw, body)
			}
		}
		for k, vals := range hdr {
			joined := strings.ToLower(k + "=" + strings.Join(vals, ","))
			for _, kw := range []string{"weir", "probe", "xray", "edgefront"} {
				if strings.Contains(joined, kw) {
					t.Fatalf("fallback header leaked keyword %q: %s=%v", kw, k, vals)
				}
			}
		}
	}

	var indexBody string
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/"},
		{http.MethodGet, "/index.html"},
		{http.MethodHead, "/"},
		{http.MethodHead, "/index.html"},
	} {
		req, _ := http.NewRequest(tc.method, "https://127.0.0.1:"+strconv.Itoa(efPort)+tc.path, nil)
		req.Host = "fallback.example.test"
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s status = %d, want 200", tc.method, tc.path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s %s Content-Type = %q", tc.method, tc.path, ct)
		}
		assertNoFingerprintWords(t, string(b), resp.Header)
		if tc.method == http.MethodGet {
			if indexBody == "" {
				indexBody = string(b)
				if !strings.Contains(indexBody, "<html") {
					t.Fatalf("expected HTML body, got %q", indexBody)
				}
			} else if string(b) != indexBody {
				t.Fatalf("index HTML mismatch between / and /index.html")
			}
		} else if len(b) != 0 {
			t.Fatalf("HEAD %s unexpectedly returned body len=%d", tc.path, len(b))
		}
	}

	var baseline404Body string
	var baseline404CT string
	for _, tc := range []struct {
		name   string
		method string
		path   string
		probe  bool
	}{
		{name: "post_root", method: http.MethodPost, path: "/"},
		{name: "put_index", method: http.MethodPut, path: "/index.html"},
		{name: "old_probe_get", method: http.MethodGet, path: "/__weir/probe/down?bytes=1024", probe: true},
		{name: "old_probe_post", method: http.MethodPost, path: "/__weir/probe/down?bytes=1024", probe: true},
		{name: "old_canonical_prefix", method: http.MethodGet, path: "/w/1/c1/tag1"},
		{name: "scanner_wp", method: http.MethodGet, path: "/wp-login.php"},
		{name: "random_unknown", method: http.MethodGet, path: "/assets/nonexistent-1234.js"},
	} {
		req, _ := http.NewRequest(tc.method, "https://127.0.0.1:"+strconv.Itoa(efPort)+tc.path, nil)
		req.Host = "fallback.example.test"
		if tc.probe {
			req.Header.Set("X-Weir-Probe-Ts", "1700000000")
			req.Header.Set("X-Weir-Probe-Sig", strings.Repeat("a", 64))
			req.Header.Set("X-Weir-Probe-Key", "k1")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s (%s %s) status = %d, want 404 (zero Oracle)", tc.name, tc.method, tc.path, resp.StatusCode)
		}
		assertNoFingerprintWords(t, string(b), resp.Header)
		if baseline404Body == "" {
			baseline404Body = string(b)
			baseline404CT = resp.Header.Get("Content-Type")
			if !strings.HasPrefix(baseline404CT, "text/html") || !strings.Contains(baseline404Body, "<html") {
				t.Fatalf("unexpected 404 fallback content-type=%q body=%q", baseline404CT, baseline404Body)
			}
		} else if string(b) != baseline404Body || resp.Header.Get("Content-Type") != baseline404CT {
			t.Fatalf("%s differed from uniform 404 fallback (Oracle leak)", tc.name)
		}
	}
}

func TestEdgeFrontDirectRoutesAndCandidatePriority(t *testing.T) {
	// 1. 排序硬断言：无论输入顺序与前缀长度，非 Direct 候选路由恒排在 Direct 路由之前。
	compiled := compileEdgeRoutes([]contracts.EdgeFrontRoute{
		{NodeID: 1, Direct: true, Transport: contracts.EdgeTransportXHTTP, BackendPort: 29001, OrigPath: "/very/long/direct/xhttp/path"},
		{NodeID: 2, Direct: true, Transport: contracts.EdgeTransportGRPC, BackendPort: 29002, OrigServiceName: "very.long.direct.grpc.Service"},
		{NodeID: 3, CandidateCode: "c1", PathPrefix: "/s/0123456789ab", Transport: contracts.EdgeTransportWS, BackendPort: 29003, OrigPath: "/ws"},
		{NodeID: 4, CandidateCode: "c2", LinkTagPrefix: "sabcdef012345-", Transport: contracts.EdgeTransportGRPC, BackendPort: 29004, OrigServiceName: "cand.svc"},
	})
	if len(compiled) != 4 || compiled[0].route.Direct || compiled[1].route.Direct || !compiled[2].route.Direct || !compiled[3].route.Direct {
		t.Fatalf("compileEdgeRoutes failed to place all non-Direct before Direct: %+v", compiled)
	}

	// 2. 同前缀碰撞下，Candidate 路由优先于 Direct 路由（含 HTTP 候选 vs Direct gRPC），且 Direct 按传输精确匹配、原样透传、不入 obs。
	wsDirectPort, wsDirectReqs := startEchoUpgradeBackend(t)
	huDirectPort, huDirectReqs := startEchoUpgradeBackend(t)
	candPort, candReqs := startEchoUpgradeBackend(t)

	var xhCaptured string
	var xhHdr http.Header
	xhLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = xhLn.Close() })
	xhSrv := &http.Server{
		Handler: h2c.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			xhCaptured = r.URL.Path
			xhHdr = r.Header.Clone()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("direct-xhttp-ok"))
		}), &http2.Server{}),
	}
	go func() { _ = xhSrv.Serve(xhLn) }()
	t.Cleanup(func() { _ = xhSrv.Close() })

	var grCaptured string
	var grHdr http.Header
	grLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = grLn.Close() })
	grSrv := &http.Server{
		Handler: h2c.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			grCaptured = r.URL.Path
			grHdr = r.Header.Clone()
			w.Header().Set("Content-Type", "application/grpc")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("direct-grpc-ok"))
		}), &http2.Server{}),
	}
	go func() { _ = grSrv.Serve(grLn) }()
	t.Cleanup(func() { _ = grSrv.Close() })

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 6, []string{"direct.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	candWSPath, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 10, "c1", contracts.EdgeTransportWS)
	err = ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 6,
			SNIs:   []string{"direct.example.test"},
			Routes: []contracts.EdgeFrontRoute{
				// 故意把 Direct 路由放在前面，且给 Direct gRPC 设置同前缀 "cand-prio" 验证候选优先。
				{NodeID: 1, Direct: true, Transport: contracts.EdgeTransportWS, BackendPort: wsDirectPort, OrigPath: "/ws-direct"},
				{NodeID: 2, Direct: true, Transport: contracts.EdgeTransportHTTPUpgrade, BackendPort: huDirectPort, OrigPath: "/hu-direct"},
				{NodeID: 3, Direct: true, Transport: contracts.EdgeTransportXHTTP, BackendPort: xhLn.Addr().(*net.TCPAddr).Port, OrigPath: "/xh-direct"},
				{NodeID: 4, Direct: true, Transport: contracts.EdgeTransportGRPC, BackendPort: grLn.Addr().(*net.TCPAddr).Port, OrigServiceName: "direct.svc"},
				{NodeID: 5, Direct: true, Transport: contracts.EdgeTransportGRPC, BackendPort: grLn.Addr().(*net.TCPAddr).Port, OrigServiceName: "prio-collision"},
				{NodeID: 10, CandidateCode: "c1", PathPrefix: "/prio-collision", Transport: contracts.EdgeTransportWS, BackendPort: candPort, OrigPath: "/cand-ws"},
				{NodeID: 11, CandidateCode: "c2", PathPrefix: candWSPath, Transport: contracts.EdgeTransportWS, BackendPort: candPort, OrigPath: "/cand-opaque"},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	dialUpgrade := func(reqPath string) int {
		t.Helper()
		conn, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)), &tls.Config{
			RootCAs:    pool,
			ServerName: "direct.example.test",
			NextProtos: []string{"http/1.1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		rawReq := "GET " + reqPath + " HTTP/1.1\r\n" +
			"Host: direct.example.test\r\n" +
			"Connection: Upgrade\r\n" +
			"Upgrade: websocket\r\n" +
			"CF-Connecting-IP: 203.0.113.50\r\n" +
			"CF-Ray: 999-LAX\r\n" +
			"X-Forwarded-For: 203.0.113.50\r\n\r\n"
		if _, err := io.WriteString(conn, rawReq); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}

	// WS/HTTPUpgrade Direct：精确匹配 OrigPath，子路径或兄弟路径返回 404。
	if code := dialUpgrade("/ws-direct"); code != http.StatusSwitchingProtocols {
		t.Fatalf("direct ws exact path status = %d, want 101", code)
	}
	if r := <-wsDirectReqs; r.URL.Path != "/ws-direct" {
		t.Fatalf("direct ws backend path = %q, want /ws-direct", r.URL.Path)
	}
	if code := dialUpgrade("/ws-direct/sub"); code != http.StatusNotFound {
		t.Fatalf("direct ws subpath status = %d, want 404", code)
	}
	if code := dialUpgrade("/ws-direct2"); code != http.StatusNotFound {
		t.Fatalf("direct ws sibling status = %d, want 404", code)
	}

	if code := dialUpgrade("/hu-direct"); code != http.StatusSwitchingProtocols {
		t.Fatalf("direct httpupgrade exact path status = %d, want 101", code)
	}
	if r := <-huDirectReqs; r.URL.Path != "/hu-direct" {
		t.Fatalf("direct httpupgrade backend path = %q, want /hu-direct", r.URL.Path)
	}
	if code := dialUpgrade("/hu-direct/extra"); code != http.StatusNotFound {
		t.Fatalf("direct httpupgrade subpath status = %d, want 404", code)
	}

	h2Client := &http.Client{
		Transport: &http2.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "direct.example.test"},
			DialTLSContext: func(ctx context.Context, network, _ string, cfg *tls.Config) (net.Conn, error) {
				return (&tls.Dialer{Config: cfg}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)))
			},
		},
	}
	defer h2Client.CloseIdleConnections()

	doH2 := func(reqPath string) int {
		req, _ := http.NewRequest(http.MethodPost, "https://direct.example.test"+reqPath, strings.NewReader("body"))
		req.Header.Set("CF-Connecting-IP", "203.0.113.50")
		req.Header.Set("CF-Ray", "999-LAX")
		req.Header.Set("X-Forwarded-For", "203.0.113.50")
		resp, err := h2Client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}

	// XHTTP Direct：匹配 OrigPath 与 OrigPath+"/" 前缀，兄弟路径返回 404。
	if code := doH2("/xh-direct"); code != http.StatusOK || xhCaptured != "/xh-direct" {
		t.Fatalf("direct xhttp exact = code=%d path=%q", code, xhCaptured)
	}
	assertNoSensitiveHeaders(t, xhHdr)
	if code := doH2("/xh-direct/sess1/0"); code != http.StatusOK || xhCaptured != "/xh-direct/sess1/0" {
		t.Fatalf("direct xhttp subpath = code=%d path=%q", code, xhCaptured)
	}
	if code := doH2("/xh-direct2/sess1"); code != http.StatusNotFound {
		t.Fatalf("direct xhttp sibling status = %d, want 404", code)
	}

	// gRPC Direct：匹配 "/"+origServiceName+"/"，无斜杠或兄弟服务名返回 404。
	if code := doH2("/direct.svc/Tun"); code != http.StatusOK || grCaptured != "/direct.svc/Tun" {
		t.Fatalf("direct grpc = code=%d path=%q", code, grCaptured)
	}
	assertNoSensitiveHeaders(t, grHdr)
	if code := doH2("/direct.svc2/Tun"); code != http.StatusNotFound {
		t.Fatalf("direct grpc sibling status = %d, want 404", code)
	}
	if code := doH2("/direct.svc"); code != http.StatusNotFound {
		t.Fatalf("direct grpc without trailing slash status = %d, want 404", code)
	}

	// 确认所有 Direct 路由均跳过 obs 记录。
	if obs := ef.DrainObs(); len(obs) != 0 {
		t.Fatalf("direct routes must not record obs, got %+v", obs)
	}

	// 碰撞验证：Candidate WS (/prio-collision) 优先于 Direct gRPC (OrigServiceName="prio-collision")。
	if code := dialUpgrade("/prio-collision/tagP"); code != http.StatusSwitchingProtocols {
		t.Fatalf("candidate priority upgrade status = %d, want 101", code)
	}
	if r := <-candReqs; r.URL.Path != "/cand-ws" {
		t.Fatalf("expected candidate route to win over direct grpc, got backend path=%q", r.URL.Path)
	}
	waitEdgeObs(t, ef, "candidate route recorded after winning priority", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		return len(buckets) >= 1
	})
	if obs := ef.DrainObs(); len(obs) != 1 || obs[0].NodeID != 10 || obs[0].CandidateCode != "c1" {
		t.Fatalf("expected candidate obs (node=10, c1), got %+v", obs)
	}
}

func TestEdgeFrontActiveDurationWSIdleNotPenalized(t *testing.T) {
	// 1. 直接单测 activeTransferTimer 活跃时间片口径（首写 [1ms, 2s]、<=2s 累加、>2s 空闲跳过、时钟回拨保护）。
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	cur := base
	setNow := func(ts time.Time) {
		timeMu.Lock()
		cur = ts
		timeMu.Unlock()
	}
	var nowCalls atomic.Int64
	nowFn := func() time.Time {
		nowCalls.Add(1)
		timeMu.Lock()
		defer timeMu.Unlock()
		return cur
	}

	timer := newActiveTransferTimer(base, nowFn)
	timer.ObserveWrite(0) // 0 字节不计首写
	setNow(base.Add(200 * time.Microsecond))
	timer.ObserveWrite(10) // 首写 < 1ms 钳位到 1ms
	if got := timer.ActiveDuration(); got != time.Millisecond {
		t.Fatalf("first write sub-1ms = %v, want 1ms", got)
	}
	setNow(base.Add(50 * time.Millisecond))
	timer.ObserveWrite(10) // +49.8ms
	setNow(base.Add(2*time.Second + 50*time.Millisecond))
	timer.ObserveWrite(10) // ==2s 计入
	setNow(base.Add(4*time.Second + 51*time.Millisecond))
	timer.ObserveWrite(10) // 2001ms > 2s 视为空闲不计入
	setNow(base.Add(4*time.Second + 1*time.Millisecond))
	timer.ObserveWrite(10) // 时钟回拨不计负值
	if got := timer.ActiveDuration(); got != 2*time.Second+50*time.Millisecond+800*time.Microsecond {
		t.Fatalf("activeTransferTimer duration = %v, want 2.0508s", got)
	}

	// 2. 真实 TLS + WS 101 隧道验证长连接空闲期不压低 activeDur、不触发低速误判。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	step2 := make(chan struct{})
	step3 := make(chan struct{})
	step4 := make(chan struct{})
	step1Ready := make(chan struct{})
	chunk := bytes.Repeat([]byte("w"), 32<<10)

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			defer conn.Close()
			_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			<-step1Ready
			_, _ = conn.Write(chunk)
			<-step2
			_, _ = conn.Write(chunk)
			<-step3
			_, _ = conn.Write(chunk)
			<-step4
			_, _ = conn.Write(chunk)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	bePort := ln.Addr().(*net.TCPAddr).Port

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 8, []string{"idle.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	setNow(base)
	nowCalls.Store(0)
	ef.nowFn = nowFn

	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 80, "c1", contracts.EdgeTransportWS)
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 8,
			SNIs:   []string{"idle.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID:        80,
				CandidateCode: "c1",
				PathPrefix:    wsPrefix,
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   bePort,
				OrigPath:      "/ws-idle",
				MinGoodputBps: 40000, // 40 KB/s：若按 330s 寿命算会被误判低速，按 2.2s 活跃片算（59.6 KB/s）则达标
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	conn, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)), &tls.Config{
		RootCAs:    pool,
		ServerName: "idle.example.test",
		NextProtos: []string{"http/1.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	rawReq := "GET " + wsPrefix + "/tagIdle HTTP/1.1\r\n" +
		"Host: idle.example.test\r\n" +
		"Connection: Upgrade\r\n" +
		"Upgrade: websocket\r\n" +
		"CF-Connecting-IP: 203.0.113.80\r\n" +
		"CF-Ray: 888-SJC\r\n\r\n"
	if _, err := io.WriteString(conn, rawReq); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade failed: resp=%v err=%v", resp, err)
	}

	waitWriteObserved := func(prevCalls int64) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for nowCalls.Load() <= prevCalls {
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for byteCountWriter ObserveWrite")
			}
			time.Sleep(time.Millisecond)
		}
		// 留出极短窗口让同批拆分写完成 ObserveWrite，避免先推进时钟导致上一段被计入新时刻。
		time.Sleep(5 * time.Millisecond)
	}

	// 建立后空闲 30s 再首写 -> 首写钳位到 2s
	prev := nowCalls.Load()
	setNow(base.Add(30 * time.Second))
	close(step1Ready)
	buf := make([]byte, len(chunk))
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatal(err)
	}
	waitWriteObserved(prev)

	// 相邻写间隔 100ms <= 2s -> 累加 100ms (active = 2.1s)
	prev = nowCalls.Load()
	setNow(base.Add(30*time.Second + 100*time.Millisecond))
	close(step2)
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatal(err)
	}
	waitWriteObserved(prev)

	// 空闲 5 分钟 (> 2s) -> 不累加空闲期
	prev = nowCalls.Load()
	setNow(base.Add(30*time.Second + 100*time.Millisecond + 5*time.Minute))
	close(step3)
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatal(err)
	}
	waitWriteObserved(prev)

	// 再次突发写间隔 100ms <= 2s -> 累加 100ms (active = 2.2s)
	prev = nowCalls.Load()
	setNow(base.Add(30*time.Second + 200*time.Millisecond + 5*time.Minute))
	close(step4)
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatal(err)
	}
	waitWriteObserved(prev)
	_ = conn.Close()

	waitEdgeObs(t, ef, "ws active duration recorded", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		return len(buckets) >= 1
	})
	obs := ef.DrainObs()
	if len(obs) != 1 {
		t.Fatalf("obs = %+v", obs)
	}
	r := obs[0]
	if r.TrafficConns != 1 || r.BytesDown != int64(4*len(chunk)) || r.DurationMS != 2200 || r.LowGoodputConns != 0 {
		t.Fatalf("WS idle penalized activeDur or goodput: %+v (want BytesDown=%d DurationMS=2200 LowGoodputConns=0)", r, 4*len(chunk))
	}
}

func TestEdgeFrontCertHotReload(t *testing.T) {
	certDir := t.TempDir()
	_, sum1 := writeTestCertPair(t, certDir, 7, []string{"reload.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	reloadPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 1, "c1", contracts.EdgeTransportWS)
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 7,
			SNIs:   []string{"reload.example.test"},
			Routes: []contracts.EdgeFrontRoute{{NodeID: 1, CandidateCode: "c1", PathPrefix: reloadPrefix, Transport: contracts.EdgeTransportWS, BackendPort: 29998}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	peerLeafSum := func() [32]byte {
		conn, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(efPort)), &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec
			ServerName:         "reload.example.test",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		return sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	}
	if got := peerLeafSum(); got != sum1 {
		t.Fatalf("initial cert mismatch")
	}

	_, sum2 := writeTestCertPair(t, certDir, 7, []string{"reload.example.test"}, nil)
	if err := ef.ReloadCerts(); err != nil {
		t.Fatal(err)
	}
	if got := peerLeafSum(); got != sum2 || sum1 == sum2 {
		t.Fatalf("reloaded cert did not take effect")
	}
}

func TestAgentNetbucketDirectThenCenterFallbackAndEdgeObsReport(t *testing.T) {
	srcDir := t.TempDir()
	v4Path := buildTestXDBFile(t, srcDir, contracts.NetbucketV4Name, false, []xdbSegmentSpec{
		{start: netip.MustParseAddr("114.114.114.1"), end: netip.MustParseAddr("114.114.114.255"), region: "中国|广东省|深圳市|电信|CN"},
	})
	v6Path := buildTestXDBFile(t, srcDir, contracts.NetbucketV6Name, true, []xdbSegmentSpec{
		{start: netip.MustParseAddr("2001:4860::1"), end: netip.MustParseAddr("2001:4860::ffff"), region: "美国|0|0|0|US"},
	})
	v4Data, _ := os.ReadFile(v4Path)
	v6Data, _ := os.ReadFile(v6Path)
	v4Sum := sumOf(v4Data)
	v6Sum := sumOf(v6Data)

	var directFail atomic.Bool
	var directHits atomic.Int32
	directSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		if directFail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/v4.xdb":
			w.Write(v4Data)
		case "/v6.xdb":
			w.Write(v6Data)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(directSrv.Close)

	var centerNetbucketHits atomic.Int32
	var failObs atomic.Bool
	var reported []contracts.EdgeObsBatch
	var obsMu sync.Mutex
	centerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/netbucket/v4":
			centerNetbucketHits.Add(1)
			http.ServeContent(w, r, "v4", time.Now(), bytes.NewReader(v4Data))
		case "/api/v1/agent/netbucket/v6":
			centerNetbucketHits.Add(1)
			http.ServeContent(w, r, "v6", time.Now(), bytes.NewReader(v6Data))
		case "/api/v1/agent/edge-obs":
			if failObs.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			var batch contracts.EdgeObsBatch
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			obsMu.Lock()
			reported = append(reported, batch)
			obsMu.Unlock()
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(centerSrv.Close)

	// 模拟 helper 服务，记录 reload 与 obs drain 调用。
	var reloadCount atomic.Int32
	var drainedOnce atomic.Bool
	helperSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/edgefront/netbucket/reload":
			reloadCount.Add(1)
			writeJSON(w, 200, ApplyResult{OK: true})
		case "/edgefront/obs/drain":
			if drainedOnce.Swap(true) {
				writeJSON(w, 200, []contracts.EdgeObsBucketReport{})
				return
			}
			writeJSON(w, 200, []contracts.EdgeObsBucketReport{{
				NodeID:        1,
				CandidateCode: "cf1",
				BucketID:      "cn:ct:guangdong",
				Colo:          "HKG",
				HourAt:        time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
				LinkTagsSeen:  []string{"tagA"},
				HCHits:        2,
				TrafficConns:  1,
				BytesDown:     128 << 10,
				DurationMS:    300,
			}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(helperSrv.Close)

	dataDir := t.TempDir()
	a := &Agent{
		P:       Paths{Data: dataDir},
		cfg:     Config{GateID: 9, Center: centerSrv.URL},
		center:  &centerClient{center: centerSrv.URL, http: centerSrv.Client(), long: centerSrv.Client(), token: "tok", until: time.Now().Add(time.Hour)},
		helper:  &helperClient{http: &http.Client{Transport: helperTestTransport{url: helperSrv.URL, base: http.DefaultTransport}}},
		extHTTP: directSrv.Client(),
		netbucketAssets: map[string]contracts.NetbucketAsset{
			"v4": {Family: "v4", Tag: contracts.NetbucketTag, Name: contracts.NetbucketV4Name, URLs: []string{directSrv.URL + "/v4.xdb"}, SHA256: v4Sum, Size: int64(len(v4Data))},
			"v6": {Family: "v6", Tag: contracts.NetbucketTag, Name: contracts.NetbucketV6Name, URLs: []string{directSrv.URL + "/v6.xdb"}, SHA256: v6Sum, Size: int64(len(v6Data))},
		},
	}
	t.Cleanup(a.closeNetbucket)

	// 1. 直拉优先成功：不应回源中心。
	if err := a.ensureNetbucket(t.Context()); err != nil {
		t.Fatal(err)
	}
	if directHits.Load() != 2 || centerNetbucketHits.Load() != 0 || reloadCount.Load() != 1 {
		t.Fatalf("direct=%d center=%d reload=%d", directHits.Load(), centerNetbucketHits.Load(), reloadCount.Load())
	}
	a.netbucketMu.Lock()
	c := a.netbucket
	a.netbucketMu.Unlock()
	if got := c.Lookup("114.114.114.5"); got != "cn:ct:guangdong" {
		t.Fatalf("lookup v4 = %q", got)
	}
	if got := c.Lookup("2001:4860::88"); got != "intl:us" {
		t.Fatalf("lookup v6 = %q", got)
	}

	// 2. 清空缓存、直拉失败 -> 自动回源中心 /agent/netbucket/{v4,v6}。
	a.closeNetbucket()
	_ = os.RemoveAll(filepath.Join(dataDir, "netbucket"))
	directFail.Store(true)
	if err := a.ensureNetbucket(t.Context()); err != nil {
		t.Fatal(err)
	}
	if centerNetbucketHits.Load() != 2 || reloadCount.Load() != 2 {
		t.Fatalf("center fallback hits=%d reload=%d", centerNetbucketHits.Load(), reloadCount.Load())
	}

	// 3. reportEdgeObs 失败暂存并在下次合并上报。
	failObs.Store(true)
	if err := a.reportEdgeObs(t.Context()); err == nil {
		t.Fatal("expected edge-obs report failure")
	}
	failObs.Store(false)
	if err := a.reportEdgeObs(t.Context()); err != nil {
		t.Fatal(err)
	}
	obsMu.Lock()
	defer obsMu.Unlock()
	if len(reported) != 1 || reported[0].GateID != 9 || len(reported[0].Reports) != 1 || reported[0].Reports[0].BucketID != "cn:ct:guangdong" {
		t.Fatalf("reported batches = %+v", reported)
	}
}

func newCaptureLogger(buf *bytes.Buffer) *log.Logger {
	return log.New(buf, "", 0)
}

func TestEdgeFrontTrailingSlashDirectAndRootGuard(t *testing.T) {
	// 1. 路径保真与根等价判定 Unit 测试
	for _, tc := range []struct {
		raw      string
		wantPath string
		wantRoot bool
	}{
		{"", "", true},
		{"/", "/", true},
		{"//", "//", true},
		{"/.", "/.", true},
		{"/a/..", "/a/..", true},
		{"/ws/", "/ws/", false},
		{"ws/?ed=2048", "/ws/", false},
		{"/hu/", "/hu/", false},
		{"/xh/", "/xh/", false},
	} {
		gotPath, gotRoot := preserveOrigPath(tc.raw)
		if gotPath != tc.wantPath || gotRoot != tc.wantRoot {
			t.Fatalf("preserveOrigPath(%q) = (%q, %v), want (%q, %v)", tc.raw, gotPath, gotRoot, tc.wantPath, tc.wantRoot)
		}
	}

	// 2. 启动真实 EdgeFront，验证 /ws/ /hu/ /xh/ Direct 与候选转发精确保留尾斜杠且 /ws 不误命中 /ws/
	beLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bePort := beLn.Addr().(*net.TCPAddr).Port
	beSrv := &httptest.Server{
		Listener: beLn,
		Config: &http.Server{Handler: h2c.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("path=" + r.URL.Path))
		}), &http2.Server{})},
	}
	beSrv.Start()
	t.Cleanup(beSrv.Close)

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 11, []string{"slash.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("slash-salt", 1, "c1", contracts.EdgeTransportWS)
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 11,
			SNIs:   []string{"slash.example.test"},
			Routes: []contracts.EdgeFrontRoute{
				{NodeID: 1, Direct: true, Transport: contracts.EdgeTransportWS, BackendPort: bePort, OrigPath: "/ws/"},
				{NodeID: 2, Direct: true, Transport: contracts.EdgeTransportHTTPUpgrade, BackendPort: bePort, OrigPath: "/hu/"},
				{NodeID: 3, Direct: true, Transport: contracts.EdgeTransportXHTTP, BackendPort: bePort, OrigPath: "/xh/"},
				{NodeID: 1, CandidateCode: "c1", PathPrefix: wsPrefix, Transport: contracts.EdgeTransportWS, BackendPort: bePort, OrigPath: "/ws/"},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "slash.example.test"}}}
	defer client.CloseIdleConnections()

	doReq := func(reqPath string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+reqPath, nil)
		req.Host = "slash.example.test"
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(b)
	}

	for _, want := range []string{"/ws/", "/hu/", "/xh/", "/xh/seg/1"} {
		code, body := doReq(want)
		if code != http.StatusOK || body != "path="+want {
			t.Fatalf("GET %s -> (%d, %q), want (200, path=%s)", want, code, body, want)
		}
	}
	if code, body := doReq(wsPrefix + "/userA"); code != http.StatusOK || body != "path=/ws/" {
		t.Fatalf("candidate rewrite /ws/ -> (%d, %q), want (200, path=/ws/)", code, body)
	}
	// 无尾斜杠路径绝不误命中带尾斜杠 Direct 路由，统一返回 404 伪装
	for _, miss := range []string{"/ws", "/hu", "/xh"} {
		if code, _ := doReq(miss); code != http.StatusNotFound {
			t.Fatalf("GET %s -> %d, want 404 fallback", miss, code)
		}
	}
}

func TestEdgeFrontMixedTrafficExcludesProbeLinkTag(t *testing.T) {
	beLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bePort := beLn.Addr().(*net.TCPAddr).Port
	beSrv := &httptest.Server{
		Listener: beLn,
		Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		})},
	}
	beSrv.Start()
	t.Cleanup(beSrv.Close)

	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 12, []string{"probe.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("probe-salt", 7, "cf7", contracts.EdgeTransportWS)
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 12,
			SNIs:   []string{"probe.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID:        7,
				CandidateCode: "cf7",
				PathPrefix:    wsPrefix,
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   bePort,
				OrigPath:      "/ws",
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "probe.example.test"}}}
	defer client.CloseIdleConnections()

	sendCF := func(suffix string) {
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+wsPrefix+"/"+suffix, nil)
		req.Host = "probe.example.test"
		req.Header.Set("CF-Connecting-IP", "203.0.113.20")
		req.Header.Set("CF-Ray", "1-LAX")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("CF forward %s = %d, want 200", suffix, resp.StatusCode)
		}
	}

	sendCF(contracts.EdgeInternalProbeLinkTag)
	sendCF("realtag1")

	waitEdgeObs(t, ef, "realtag1 recorded once without probe", func(buckets map[edgeObsKey]*edgeObsEntry) bool {
		return len(buckets) >= 1
	})
	// 稍作等待确认若有并发延迟记录也绝不包含 probe
	time.Sleep(50 * time.Millisecond)
	reports := ef.DrainObs()
	if len(reports) != 1 {
		t.Fatalf("expected exactly 1 drained report, got %+v", reports)
	}
	rep := reports[0]
	if rep.HCHits != 1 || rep.TrafficConns != 0 || rep.ErrCount != 0 {
		t.Fatalf("probe traffic polluted counters: %+v", rep)
	}
	if len(rep.LinkTagsSeen) != 1 || rep.LinkTagsSeen[0] != "realtag1" {
		t.Fatalf("LinkTagsSeen = %+v, want [realtag1] (must exclude probe)", rep.LinkTagsSeen)
	}
}

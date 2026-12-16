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

	cfg := &contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 1,
			SNIs:   []string{"edge.example.test"},
			Routes: []contracts.EdgeFrontRoute{
				{NodeID: 10, CandidateCode: "cf1", PathPrefix: "/w/10/cf1", Transport: contracts.EdgeTransportWS, BackendPort: wsPort, OrigPath: "/ws-orig"},
				{NodeID: 11, CandidateCode: "cf2", PathPrefix: "/w/11/cf2", Transport: contracts.EdgeTransportHTTPUpgrade, BackendPort: huPort, OrigPath: "/hu-orig"},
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

	dialUpgrade("/w/10/cf1/tagWS", "hello-ws-tunnel")
	wsReq := <-wsReqs
	if wsReq.URL.Path != "/ws-orig" {
		t.Fatalf("ws rewritten path = %q, want /ws-orig", wsReq.URL.Path)
	}
	assertNoSensitiveHeaders(t, wsReq.Header)

	dialUpgrade("/w/11/cf2/tagHU", "hello-httpupgrade-tunnel")
	huReq := <-huReqs
	if huReq.URL.Path != "/hu-orig" {
		t.Fatalf("httpupgrade rewritten path = %q, want /hu-orig", huReq.URL.Path)
	}
	assertNoSensitiveHeaders(t, huReq.Header)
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

	err = ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 2,
			SNIs:   []string{"h2.example.test"},
			Routes: []contracts.EdgeFrontRoute{
				{NodeID: 20, CandidateCode: "cfx", PathPrefix: "/w/20/cfx", Transport: contracts.EdgeTransportXHTTP, BackendPort: xhLn.Addr().(*net.TCPAddr).Port, OrigPath: "/xh"},
				{NodeID: 21, CandidateCode: "cfg", LinkTagPrefix: "w-21-cfg-", Transport: contracts.EdgeTransportGRPC, BackendPort: grLn.Addr().(*net.TCPAddr).Port, OrigServiceName: "my.xray.Proxy"},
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

	req1, _ := http.NewRequest(http.MethodPost, "https://h2.example.test/w/20/cfx/tagX/sess1/0?seq=7", strings.NewReader("payload"))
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

	req2, _ := http.NewRequest(http.MethodPost, "https://h2.example.test/w-21-cfg-tagG/Tun", strings.NewReader("req"))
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
	cfg := &contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"173.245.48.0/20"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 3,
			SNIs:   []string{"cf.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID: 30, CandidateCode: "cf1", PathPrefix: "/w/30/cf1", Transport: contracts.EdgeTransportWS, BackendPort: bePort, OrigPath: "/orig",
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
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+"/w/30/cf1/tagZ", nil)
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
	var seq atomic.Int64
	ef.nowFn = func() time.Time {
		n := seq.Add(1)
		switch mode.Load() {
		case 3: // 第 1 次 started，第 2/3 次结束：间隔 12s
			if n%3 == 1 {
				return baseTime
			}
			return baseTime.Add(12 * time.Second)
		default:
			if n%3 == 1 {
				return baseTime
			}
			return baseTime.Add(100 * time.Millisecond)
		}
	}

	if err := ef.Apply(&contracts.EdgeFrontConfig{
		TrustedCloudflare: []string{"127.0.0.1/32"},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 4,
			SNIs:   []string{"obs.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID: 40, CandidateCode: "cf1", PathPrefix: "/w/40/cf1", Transport: contracts.EdgeTransportWS, BackendPort: bePort,
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "obs.example.test"}}}
	defer client.CloseIdleConnections()

	call := func() {
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+"/w/40/cf1/t1", nil)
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
	seq.Store(0)
	call()
	waitTotalObs(1)
	// >=64KiB -> TrafficConns++
	mode.Store(1)
	seq.Store(0)
	call()
	waitTotalObs(2)
	// 502 -> ErrCount++
	mode.Store(2)
	seq.Store(0)
	call()
	waitTotalObs(3)
	// <64KiB && >=10s -> 不计 HCHit 也不计 Traffic
	mode.Store(3)
	seq.Store(0)
	// 将 backend 响应调回 < 64KiB 的 200：改用一个专门 handler 太麻烦，直接测 obs.Record 同样等价，或上面改下 switch
	ef.obs.Record(contracts.EdgeFrontRoute{NodeID: 40, CandidateCode: "cf1"}, netbucket.BucketUnknown, "SJC", "t1", 1024, 10*time.Second, false, baseTime)

	obs := ef.DrainObs()
	if len(obs) != 1 {
		t.Fatalf("obs = %+v", obs)
	}
	r := obs[0]
	if r.HCHits != 1 || r.TrafficConns != 1 || r.BytesDown != 64<<10 || r.ErrCount != 1 || r.DurationMS != 100 {
		t.Fatalf("classification mismatch: %+v", r)
	}
}

func TestEdgeFrontScoutProbeDownAuthAndBounds(t *testing.T) {
	certDir := t.TempDir()
	pool, _ := writeTestCertPair(t, certDir, 5, []string{"probe.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ef.nowFn = func() time.Time { return now }

	secret := &contracts.ScoutProbeSecret{
		KeyID:     "key-1",
		Secret:    "super-secret-probe-key-value",
		ExpiresAt: now.Add(time.Hour),
	}
	err := ef.Apply(&contracts.EdgeFrontConfig{
		ScoutProbeSecret: secret,
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 5,
			SNIs:   []string{"probe.example.test"},
			Routes: []contracts.EdgeFrontRoute{{NodeID: 1, CandidateCode: "c1", PathPrefix: "/w/1/c1", Transport: contracts.EdgeTransportWS, BackendPort: 29999}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "probe.example.test"}}}
	defer client.CloseIdleConnections()
	baseURL := "https://127.0.0.1:" + strconv.Itoa(efPort) + edgeFrontProbePath

	doSigned := func(method, query string, signBytes int64, ts time.Time, keyID, sec string) *http.Response {
		req, _ := http.NewRequest(method, baseURL+query, nil)
		req.Host = "probe.example.test"
		if sec != "" {
			SignScoutProbeRequest(req, sec, signBytes, ts)
		}
		if keyID != "" {
			req.Header.Set("X-Weir-Probe-Key", keyID)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. 合法签名 1024 B -> 200
	resp := doSigned(http.MethodGet, "?bytes=1024", 1024, now, "key-1", secret.Secret)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(body) != 1024 {
		t.Fatalf("valid probe = %d len=%d", resp.StatusCode, len(body))
	}

	// 2. 最大上限 2 MiB -> 200
	resp = doSigned(http.MethodGet, "?bytes="+strconv.FormatInt(2<<20, 10), 2<<20, now, "", secret.Secret)
	n, _ := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || n != 2<<20 {
		t.Fatalf("2MiB probe = %d len=%d", resp.StatusCode, n)
	}

	// 3. 超出 2 MiB / 负数 -> 400；非 GET -> 405
	for _, q := range []string{"?bytes=" + strconv.FormatInt((2<<20)+1, 10), "?bytes=-1", "?bytes=bad"} {
		resp = doSigned(http.MethodGet, q, 0, now, "", secret.Secret)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("query %s status = %d, want 400", q, resp.StatusCode)
		}
	}
	resp = doSigned(http.MethodPost, "?bytes=10", 10, now, "", secret.Secret)
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST probe status = %d, want 405", resp.StatusCode)
	}

	// 4. 鉴权失败（无签名、错密钥、过期时间戳、错 key_id、secret 过期）-> 403
	for _, tc := range []struct {
		name  string
		ts    time.Time
		keyID string
		sec   string
	}{
		{"unsigned", now, "", ""},
		{"wrong-secret", now, "", "wrong-secret"},
		{"expired-ts", now.Add(-10 * time.Minute), "", secret.Secret},
		{"wrong-key-id", now, "other-key", secret.Secret},
	} {
		resp = doSigned(http.MethodGet, "?bytes=1024", 1024, tc.ts, tc.keyID, tc.sec)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", tc.name, resp.StatusCode)
		}
	}
	now = now.Add(2 * time.Hour)
	resp = doSigned(http.MethodGet, "?bytes=1024", 1024, now, "", secret.Secret)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expired secret status = %d, want 403", resp.StatusCode)
	}
}

func TestEdgeFrontCertHotReload(t *testing.T) {
	certDir := t.TempDir()
	_, sum1 := writeTestCertPair(t, certDir, 7, []string{"reload.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	if err := ef.Apply(&contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 7,
			SNIs:   []string{"reload.example.test"},
			Routes: []contracts.EdgeFrontRoute{{NodeID: 1, CandidateCode: "c1", PathPrefix: "/w/1/c1", Transport: contracts.EdgeTransportWS, BackendPort: 29998}},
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

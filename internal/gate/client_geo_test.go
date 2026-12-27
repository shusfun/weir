package gate

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGeoIPValidDownloadPath(t *testing.T) {
	for _, okPath := range []string{"/agent/geoip/city", "/agent/geoip/asn"} {
		if !validCenterDownloadPath(okPath) {
			t.Fatalf("expected valid download path: %s", okPath)
		}
	}
	for _, badPath := range []string{"/agent/geoip/", "/agent/geoip/../secret", "/agent/geoip/city?x=1"} {
		if validCenterDownloadPath(badPath) {
			t.Fatalf("expected rejected download path: %s", badPath)
		}
	}
}

func TestGeoIPConcurrentLookupAndReload(t *testing.T) {
	g := newGateGeoDB(t.TempDir())
	defer g.Close()

	// DB not ready: public IP still gets non-zero deterministic hmac64 hash and ok=false.
	_, h1, ok := g.LookupAndHash("203.0.113.5")
	if ok || h1 == 0 {
		t.Fatalf("expected hash!=0 ok=false when DB unready, got h=%d ok=%v", h1, ok)
	}
	_, h2, _ := g.LookupAndHash("::ffff:203.0.113.5")
	if h1 != h2 {
		t.Fatal("IPv4 and IPv4-mapped IPv6 must hash identically")
	}
	// Private / loopback / invalid must return hash=0, ok=false.
	for _, bad := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "not-an-ip", "::1", ""} {
		_, h, ok := g.LookupAndHash(bad)
		if h != 0 || ok {
			t.Fatalf("expected skip for %q, got h=%d ok=%v", bad, h, ok)
		}
	}

	// CN netbucket string parser check.
	prov, carrier := parseCNNetbucket("cn:ct:shanghai")
	if prov != "shanghai" || carrier != "ct" {
		t.Fatalf("unexpected cn netbucket parse: prov=%q carrier=%q", prov, carrier)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			for j := 0; j < 200; j++ {
				_, _, _ = g.LookupAndHash("198.51.100.9")
			}
		})
	}
	wg.Go(func() {
		for j := 0; j < 50; j++ {
			_ = g.Reload()
		}
	})
	wg.Wait()
}

func TestGeoIPExtractZipBombLimit(t *testing.T) {
	dir := t.TempDir()
	gzPath := filepath.Join(dir, "asn.mmdb.gz")
	mmdbPath := filepath.Join(dir, "asn.mmdb")
	metaPath := filepath.Join(dir, "asn.meta.json")

	raw := []byte("not-a-real-mmdb")
	rawSum := sha256.Sum256(raw)
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	_, _ = gw.Write(raw)
	_ = gw.Close()
	gzBytes := buf.Bytes()
	gzSum := sha256.Sum256(gzBytes)
	if err := os.WriteFile(gzPath, gzBytes, 0640); err != nil {
		t.Fatal(err)
	}
	meta := contracts.GeoIPAssetMeta{
		Kind:      "asn",
		GZSHA256:  hex.EncodeToString(gzSum[:]),
		GZSize:    int64(len(gzBytes)),
		RawSHA256: hex.EncodeToString(rawSum[:]),
		RawSize:   int64(len(raw)),
	}
	// Fails because payload is not a valid MMDB.
	if err := extractAndVerifyGeoIPGZ(gzPath, mmdbPath, metaPath, meta); err == nil || err.Error() != "geoip_mmdb_invalid" {
		t.Fatalf("expected geoip_mmdb_invalid, got %v", err)
	}
	// Raw digest mismatch must fail.
	badRaw := meta
	badRaw.RawSHA256 = strings.Repeat("a", 64)
	if err := extractAndVerifyGeoIPGZ(gzPath, mmdbPath, metaPath, badRaw); err == nil || err.Error() != "geoip_raw_digest_mismatch" {
		t.Fatalf("expected geoip_raw_digest_mismatch, got %v", err)
	}
	// Exceeding MaxGeoIPUncompressedASN must be rejected before extraction.
	huge := meta
	huge.RawSize = contracts.MaxGeoIPUncompressedASN + 1
	if err := extractAndVerifyGeoIPGZ(gzPath, mmdbPath, metaPath, huge); err == nil || err.Error() != "geoip_meta_invalid" {
		t.Fatalf("expected geoip_meta_invalid, got %v", err)
	}
	// GZ digest mismatch must fail.
	badGZ := meta
	badGZ.GZSHA256 = strings.Repeat("b", 64)
	if err := extractAndVerifyGeoIPGZ(gzPath, mmdbPath, metaPath, badGZ); err == nil || err.Error() != "geoip_gz_digest_mismatch" {
		t.Fatalf("expected geoip_gz_digest_mismatch, got %v", err)
	}
}

func TestClientGeoAggregatorFoldAndPendingCap(t *testing.T) {
	now := time.Now().UTC()
	agg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	// Fill 4096 distinct entries for sing-box.
	for i := 0; i < contracts.MaxClientGeoAggEntries; i++ {
		agg.Record(
			contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, 1,
			"", "",
			contracts.ClientGeoKey{Country: "US", City: fmt.Sprintf("city-%d", i)},
			uint64(i+1), true, 1, 2, 0, 0, "", now,
		)
	}
	// Overflow must increment dropped and set truncated without exceeding 4096 entries.
	agg.Record(
		contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, 1,
		"", "",
		contracts.ClientGeoKey{Country: "JP", City: "overflow"},
		999999, true, 5, 6, 0, 0, "", now,
	)
	samples, dropped, truncated := agg.Drain()
	if len(samples) > contracts.MaxClientGeoAggEntries || dropped != 1 || !truncated {
		t.Fatalf("unexpected drain result: len=%d dropped=%d truncated=%v", len(samples), dropped, truncated)
	}
	// After Drain, map must be empty and next Drain yields nothing.
	s2, d2, tr2 := agg.Drain()
	if len(s2) != 0 || d2 != 0 || tr2 {
		t.Fatalf("expected empty idle aggregator after drain, got len=%d d=%d tr=%v", len(s2), d2, tr2)
	}

	// Pending buffer hard cap 4096 evicts oldest batches first.
	pending := newPendingClientGeoBuffer(contracts.MaxClientGeoAggEntries)
	mkBatch := func(n int, marker string) contracts.ClientGeoBatch {
		list := make([]contracts.ClientGeoSample, n)
		for i := range list {
			list[i] = contracts.ClientGeoSample{
				Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
				NodeID: 1, Geo: contracts.ClientGeoKey{Country: "US", City: marker}, LastSeen: now,
			}
		}
		return contracts.ClientGeoBatch{GateID: 1, SentAt: now, WindowMS: contracts.ClientGeoBatchWindowMS, Samples: list}
	}
	pending.Push(mkBatch(3000, "old"))
	pending.Push(mkBatch(2000, "new"))
	if pending.Len() != contracts.MaxClientGeoAggEntries {
		t.Fatalf("pending len = %d, want %d", pending.Len(), contracts.MaxClientGeoAggEntries)
	}
	batches, pDrop, pTrunc := pending.PopAll()
	if pDrop != 904 || !pTrunc || len(batches) == 0 {
		t.Fatalf("unexpected pending pop: batches=%d drop=%d trunc=%v", len(batches), pDrop, pTrunc)
	}
}

func TestClientGeoSingboxPrevConnBoundsAndSpecials(t *testing.T) {
	now := time.Now().UTC()
	cfg := contracts.GateConfig{
		Inbounds: []contracts.Inbound{
			{ID: 1, Kernel: "sing-box", Protocol: "shadowtls", Tag: "stls", Port: 20001, Network: "tcp"},
			{ID: 2, Kernel: "sing-box", Protocol: "wireguard", Tag: "wg", Port: 20002, Network: "udp"},
		},
		Credentials: []contracts.Credential{
			{ID: 1, InboundID: 1, StatsKey: "internal-k", Internal: true},
		},
	}
	var stlsTag string
	for tag, id := range kernelconf.NativeInboundNames(cfg, "sing-box") {
		if id == 1 && !strings.HasSuffix(tag, "-ss") {
			stlsTag = tag
		}
	}
	plan := contracts.ConnectionObserver{Port: 28001, Secret: strings.Repeat("s", 32)}
	g := newGateGeoDB(t.TempDir())
	defer g.Close()
	c := newSingboxGeoCollector()
	liveAgg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	batchAgg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)

	mk := func(id, tag, ip, user string, up, down int64) nativeConnection {
		cn := nativeConnection{ID: id, Start: "t0", Upload: up, Download: down}
		cn.Metadata.InboundName = tag
		cn.Metadata.SourceIP = ip
		cn.Metadata.InboundUser = user
		return cn
	}

	// First frame builds baseline only; WireGuard reports unsupported_protocol.
	cov := c.absorb(cfg, plan, g, liveAgg, batchAgg, []nativeConnection{
		mk("c1", stlsTag, "203.0.113.1", "", 100, 200),
		mk("c1-ss", stlsTag+"-ss", "127.0.0.1", "", 100, 200),     // must be skipped
		mk("c-int", stlsTag, "203.0.113.2", "internal-k", 50, 50), // must be skipped
	}, now)
	foundWG := false
	for _, cv := range cov {
		if cv.NodeID == 2 && cv.Status == contracts.ClientGeoCoverageUnsupportedProtocol {
			foundWG = true
		}
	}
	if !foundWG {
		t.Fatalf("expected WireGuard unsupported_protocol coverage, got %+v", cov)
	}
	if s, _, _ := liveAgg.Drain(); len(s) != 0 {
		t.Fatalf("first frame must only establish baseline, got %+v", s)
	}

	// Second frame emits exact delta (no double counting from -ss).
	c.absorb(cfg, plan, g, liveAgg, batchAgg, []nativeConnection{
		mk("c1", stlsTag, "203.0.113.1", "", 150, 280),
		mk("c1-ss", stlsTag+"-ss", "203.0.113.1", "", 9999, 9999),
	}, now.Add(time.Second))
	samples, _, _ := liveAgg.Drain()
	if len(samples) != 1 || samples[0].Up != 50 || samples[0].Down != 80 {
		t.Fatalf("unexpected delta sample: %+v", samples)
	}

	// Binding mismatch resets baseline (no bogus delta).
	c.absorb(cfg, plan, g, liveAgg, batchAgg, []nativeConnection{
		mk("c1", stlsTag, "198.51.100.2", "", 500, 900),
	}, now.Add(2*time.Second))
	if s, _, _ := liveAgg.Drain(); len(s) != 0 {
		t.Fatalf("binding mismatch must reset baseline, got %+v", s)
	}

	// prevConn hard cap at 10000 evicts oldest.
	c2 := newSingboxGeoCollector()
	c2.warm = true
	c2.secret = plan.Secret
	var many []nativeConnection
	for i := 0; i < maxSingboxPrevConns+20; i++ {
		many = append(many, mk(fmt.Sprintf("id-%d", i), stlsTag, "203.0.113.1", "", 1, 1))
	}
	c2.absorb(cfg, plan, g, liveAgg, batchAgg, many, now)
	if len(c2.prev) > maxSingboxPrevConns || c2.evicted != 20 {
		t.Fatalf("expected prev cap %d evicted=20, got len=%d evicted=%d", maxSingboxPrevConns, len(c2.prev), c2.evicted)
	}
}

func TestClientGeoCollectorsNoIPLeakInJSONOrLogs(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	injected := []string{"203.0.113.42", "198.51.100.99", "2001:db8::abcd", "bad-ip-203.0.113.88"}
	g := newGateGeoDB(t.TempDir())
	defer g.Close()
	c := newSingboxGeoCollector()
	liveAgg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	cfg := contracts.GateConfig{
		Inbounds: []contracts.Inbound{{ID: 1, Kernel: "sing-box", Protocol: "hysteria2", Tag: "hy2", Port: 20001, Network: "udp"}},
	}
	var tag string
	for k := range kernelconf.NativeInboundNames(cfg, "sing-box") {
		tag = k
	}
	plan := contracts.ConnectionObserver{Port: 28001, Secret: strings.Repeat("s", 32)}
	var conns []nativeConnection
	for i, ip := range injected {
		cn := nativeConnection{ID: fmt.Sprintf("c-%d", i), Start: "s", Upload: 10, Download: 20}
		cn.Metadata.InboundName = tag
		cn.Metadata.SourceIP = ip
		conns = append(conns, cn)
	}
	now := time.Now().UTC()
	c.absorb(cfg, plan, g, liveAgg, nil, conns, now)
	c.absorb(cfg, plan, g, liveAgg, nil, conns, now.Add(time.Second))

	// Also exercise EdgeFront CF-Connecting-IP & RemoteAddr paths with injected IPs.
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()
	ef := newEdgeFrontService("", "", "127.0.0.1")
	defer ef.Close()
	ln := &edgeFrontListener{}
	ln.state.Store(&edgeListenerState{
		routes: []compiledEdgeRoute{{
			route: contracts.EdgeFrontRoute{
				NodeID:        1,
				CandidateCode: "c1",
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   portOf(t, backend.URL),
				PathPrefix:    "/s/abc",
				OrigPath:      "/ws",
			},
			normPathPrefix: "/s/abc",
			origPath:       "/ws",
		}},
		trustedCF: []netip.Prefix{netip.MustParsePrefix("173.245.48.0/20")},
	})
	for _, ip := range injected {
		req := httptest.NewRequest(http.MethodGet, "https://example.com/s/abc/ws", nil)
		req.RemoteAddr = "173.245.48.10:50000"
		req.Header.Set("CF-Connecting-IP", ip)
		req.Header.Set("CF-Ray", "1234567890-HKG")
		ef.serveHTTP(ln, httptest.NewRecorder(), req)
	}
	efLive := ef.LiveClientGeo()

	// Also exercise Xray error path returning non-200 containing an IP literal.
	xraySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "upstream err 203.0.113.42")
	}))
	defer xraySrv.Close()
	xc := &xrayGeoCollector{}
	xcfg := contracts.GateConfig{
		Kernels: map[string]contracts.Kernel{"xray": {Version: "26.3.27"}},
		Drivers: map[string]string{"xray": "statsUserOnline: true"},
		Ports:   contracts.PortPlan{XrayStats: portOf(t, xraySrv.URL)},
		Credentials: []contracts.Credential{
			{ID: 1, InboundID: 1, StatsKey: "u1-k1"},
		},
	}
	xCov := xc.collect(t.Context(), xcfg, 100, g, liveAgg, nil, true, now, nil)

	samples, _, _ := liveAgg.Drain()

	repJSON, _ := json.Marshal(samples)
	efJSON, _ := json.Marshal(efLive)
	xJSON, _ := json.Marshal(xCov)
	prevJSON, _ := json.Marshal(c.prev)
	combined := string(repJSON) + "\n" + string(efJSON) + "\n" + string(xJSON) + "\n" + string(prevJSON) + "\n" + logBuf.String()
	for _, ip := range injected {
		if strings.Contains(combined, ip) {
			t.Fatalf("IP literal %q leaked in output/prevConn/logs", ip)
		}
	}
}

func TestEdgeFrontClientGeoLongConnAndDirect(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("d", 100)))
	}))
	defer backend.Close()
	ef := newEdgeFrontService("", "", "127.0.0.1")
	defer ef.Close()
	tNow := time.Now().UTC()
	ef.nowFn = func() time.Time { return tNow }

	_, hash, _ := ef.geoDB.LookupAndHash("203.0.113.55")
	// Simulate an active long-lived edge connection emitting periodic incremental deltas.
	conn := ef.registerActiveEdgeConn(contracts.ClientGeoViaEdge, 10, "lnk-1", "HKG", contracts.ClientGeoKey{Country: "CN", Carrier: "ct"}, hash, tNow)
	if conn == nil {
		t.Fatal("failed to register active edge conn")
	}
	conn.up.Add(30)
	conn.down.Add(70)
	tNow = tNow.Add(2 * time.Second)
	live1 := ef.LiveClientGeo()
	if len(live1.Samples) != 1 || live1.Samples[0].Up != 30 || live1.Samples[0].Down != 70 || live1.Samples[0].Colo != "HKG" || live1.Samples[0].LinkTag != "lnk-1" {
		t.Fatalf("unexpected first live reply: %+v", live1)
	}
	// Advance bytes again before close; close must emit only tail delta (no double counting).
	conn.up.Add(10)
	conn.down.Add(20)
	tNow = tNow.Add(2 * time.Second)
	ef.finishActiveEdgeConn(conn, false, 1, tNow)
	live2 := ef.LiveClientGeo()
	if len(live2.Samples) != 1 || live2.Samples[0].Up != 10 || live2.Samples[0].Down != 20 || live2.Samples[0].LowGoodput != 1 {
		t.Fatalf("unexpected tail live reply: %+v", live2)
	}
	// Drain batch slot must equal total bytes (40 up, 90 down) exactly once.
	batch := ef.DrainClientGeo()
	if len(batch.Samples) != 1 || batch.Samples[0].Up != 40 || batch.Samples[0].Down != 90 {
		t.Fatalf("unexpected batch drain reply: %+v", batch)
	}

	// Verify edge+direct route records via=direct with empty link_tag and colo.
	ln := &edgeFrontListener{}
	ln.state.Store(&edgeListenerState{
		routes: []compiledEdgeRoute{{
			route: contracts.EdgeFrontRoute{
				NodeID:      11,
				Direct:      true,
				Transport:   contracts.EdgeTransportWS,
				BackendPort: portOf(t, backend.URL),
				OrigPath:    "/ws",
			},
			origPath: "/ws",
		}},
		trustedCF: []netip.Prefix{netip.MustParsePrefix("173.245.48.0/20")},
	})
	req := httptest.NewRequest(http.MethodPost, "https://example.com/ws", strings.NewReader("1234567890"))
	req.RemoteAddr = "203.0.113.88:40000"
	rw := httptest.NewRecorder()
	ef.serveHTTP(ln, rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", rw.Code)
	}
	directDrain := ef.DrainClientGeo()
	if len(directDrain.Samples) != 1 {
		t.Fatalf("expected 1 direct sample, got %+v", directDrain)
	}
	ds := directDrain.Samples[0]
	if ds.Via != contracts.ClientGeoViaDirect || ds.LinkTag != "" || ds.Colo != "" || ds.Up != 10 || ds.Down != 100 {
		t.Fatalf("unexpected direct sample: %+v", ds)
	}
}

func portOf(t *testing.T, rawURL string) int {
	t.Helper()
	var port int
	_, err := fmt.Sscanf(strings.TrimPrefix(rawURL, "http://127.0.0.1:"), "%d", &port)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestLiveReportBudgetTwoLevelFold(t *testing.T) {
	now := time.Now().UTC()
	rep := contracts.LiveReport{
		At:          now,
		GeoWindowMS: contracts.ClientGeoLiveWindowMS,
		Users:       []contracts.MeterSample{{StatsKey: "u1", Up: 100, Down: 200}},
		Outbounds:   []contracts.MeterSample{{StatsKey: "direct", Up: 100, Down: 200}},
	}
	// Populate > 512 distinct cities across 2 countries to force level-1/level-2 folding.
	for i := 0; i < 800; i++ {
		cc := "US"
		if i%2 == 0 {
			cc = "CN"
		}
		rep.ClientGeo = append(rep.ClientGeo, contracts.ClientGeoSample{
			Source:     contracts.ClientGeoSourceSingBox,
			Via:        contracts.ClientGeoViaDirect,
			NodeID:     1,
			Geo:        contracts.ClientGeoKey{Country: cc, Subdivision: fmt.Sprintf("s%d", i), City: fmt.Sprintf("city-%d", i), CityName: strings.Repeat("n", 80), ASN: uint32(1000 + i%300), Org: strings.Repeat("o", 100)},
			Clients:    1,
			BytesKnown: true,
			Up:         10,
			Down:       20,
			LastSeen:   now,
		})
	}
	applyLiveReportBudget(&rep)
	if !rep.GeoTruncated {
		t.Fatal("expected GeoTruncated=true")
	}
	if len(rep.ClientGeo) > contracts.MaxClientGeoLiveSamples {
		t.Fatalf("len(ClientGeo)=%d exceeds %d", len(rep.ClientGeo), contracts.MaxClientGeoLiveSamples)
	}
	geoBytes, _ := json.Marshal(rep.ClientGeo)
	totalBytes, _ := json.Marshal(rep)
	if len(geoBytes) > contracts.MaxClientGeoLiveBytes {
		t.Fatalf("ClientGeo bytes=%d exceeds %d", len(geoBytes), contracts.MaxClientGeoLiveBytes)
	}
	if len(totalBytes) > contracts.MaxLiveReportTotalBudget {
		t.Fatalf("total LiveReport bytes=%d exceeds %d", len(totalBytes), contracts.MaxLiveReportTotalBudget)
	}
	if len(rep.Users) != 1 || len(rep.Outbounds) != 1 {
		t.Fatal("budget enforcement damaged Users/Outbounds")
	}
}

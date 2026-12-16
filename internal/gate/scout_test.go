package gate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/packages/contracts"
)

func writeServerLeafCAFile(t *testing.T, dir string, srv *httptest.Server) string {
	t.Helper()
	cert := srv.Certificate()
	if cert == nil {
		t.Fatal("test TLS server has nil certificate")
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	return caPath
}

func startSignedMockCenter(t *testing.T, pub ed25519.PublicKey, handle func(w http.ResponseWriter, r *http.Request) bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/challenge":
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": "ch-test-1"})
		case "/api/v1/agent/auth":
			var req struct {
				Signature string `json:"signature"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			sig, _ := base64.StdEncoding.DecodeString(req.Signature)
			if pub != nil && !ed25519.Verify(pub, []byte("ch-test-1"), sig) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok-test-1"})
		default:
			if handle != nil && handle(w, r) {
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestScoutPairImmutableRoleAndSwitchCenter(t *testing.T) {
	var seenReq contracts.PairRequest
	pairSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/agent/pair" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&seenReq); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(contracts.PairResult{GateID: 77})
	}))
	t.Cleanup(pairSrv.Close)

	p := newTestHelperPaths(t)
	caPath := writeServerLeafCAFile(t, t.TempDir(), pairSrv)

	if err := PairWithRole(t.Context(), p, pairSrv.URL, "invite-scout", "scout-node", caPath, contracts.GateRoleScout, false); err != nil {
		t.Fatalf("PairWithRole scout failed: %v", err)
	}
	if seenReq.Role != contracts.GateRoleScout || seenReq.Name != "scout-node" {
		t.Fatalf("pair request mismatch: %+v", seenReq)
	}
	if role, err := LoadRole(p.Config); err != nil || role != contracts.GateRoleScout {
		t.Fatalf("LoadRole = %q, err=%v", role, err)
	}
	a, err := NewAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	if a.Role() != contracts.GateRoleScout || !a.isScout() {
		t.Fatalf("agent role = %q isScout=%v", a.Role(), a.isScout())
	}

	// 不可变 Role 约束：无论是否携带 replace=true，都不能把已有 scout 配置原地切换为 gate。
	for _, replace := range []bool{false, true} {
		err := PairWithRole(t.Context(), p, pairSrv.URL, "invite-gate", "scout-node", caPath, contracts.GateRoleGate, replace)
		if err == nil || !strings.Contains(err.Error(), "immutable") {
			t.Fatalf("expected immutable role error (replace=%v), got %v", replace, err)
		}
		if role, loadErr := LoadRole(p.Config); loadErr != nil || role != contracts.GateRoleScout {
			t.Fatalf("role mutated after rejected switch: %q err=%v", role, loadErr)
		}
	}

	// Helper.setCenter 改写中心地址时必须保留不可变 Role。
	h := NewHelper(p)
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/center", strings.NewReader(`{"center":"https://new-center.example.test"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /center = %d body=%s", rec.Code, rec.Body.String())
	}
	if cfg, err := LoadConfig(p.Config); err != nil || cfg.Center != "https://new-center.example.test" {
		t.Fatalf("center not updated: %+v err=%v", cfg, err)
	}
	if role, err := LoadRole(p.Config); err != nil || role != contracts.GateRoleScout {
		t.Fatalf("role lost after POST /center: %q err=%v", role, err)
	}
}

func TestScoutIsolationCapabilitiesAndProxyBlocks(t *testing.T) {
	caps := workerCapabilitiesForRole(contracts.GateRoleScout)
	if caps.Role != contracts.GateRoleScout || len(caps.ConfigFeatures) != 0 {
		t.Fatalf("scout capabilities header invalid: %+v", caps)
	}
	wantTasks := map[string]int{
		contracts.TaskEdgeDiscover:     contracts.TaskSchemaVersion(contracts.TaskEdgeDiscover),
		contracts.TaskEdgeMeasure:      contracts.TaskSchemaVersion(contracts.TaskEdgeMeasure),
		contracts.TaskTraceRead:        contracts.TaskSchemaVersion(contracts.TaskTraceRead),
		contracts.ActionReleaseReplace: contracts.TaskSchemaVersion(contracts.ActionReleaseReplace),
	}
	if !reflect.DeepEqual(caps.Tasks, wantTasks) {
		t.Fatalf("scout tasks = %+v, want %+v", caps.Tasks, wantTasks)
	}
	for _, blockedKind := range []string{
		contracts.TaskCoreInstall,
		contracts.TaskNodeProbe,
		contracts.ActionNodeTest,
		contracts.ActionPanelConfigure,
		contracts.ActionCoreRestart,
		contracts.TaskSubscriptionFetch,
		contracts.TaskLayaInstall,
	} {
		if isScoutAllowedTask(blockedKind) {
			t.Fatalf("blocked task %q unexpectedly allowed for scout", blockedKind)
		}
	}

	p := newTestHelperPaths(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privB64 := base64.StdEncoding.EncodeToString(priv)

	// 预先落盘代理残留文件，验证 role=scout 的 Helper 彻底跳过不启动。
	if err := os.MkdirAll(p.CoresDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.KernelsDir, 0750); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(p.KernelsDir, "xray.version"), []byte("1.8.24"), 0644)
	_ = os.WriteFile(filepath.Join(p.CoresDir, "xray.json"), []byte(`{}`), 0640)
	_ = os.WriteFile(filepath.Join(p.CoresDir, "edgefront.json"), []byte(`{"listeners":[{"port":443,"cert_id":1,"routes":[{"node_id":1,"candidate_code":"c","path_prefix":"/w/1/c","transport":"ws","backend_port":20001}]}]}`), 0640)
	_ = os.WriteFile(filepath.Join(p.CoresDir, "firewall.json"), []byte(`{"ports":[{"port":443,"protocol":"tcp"}]}`), 0640)

	releasePayload := []byte("fake-weir-binary-payload")
	releaseSumRaw := sha256.Sum256(releasePayload)
	releaseSum := hex.EncodeToString(releaseSumRaw[:])

	var helperCalls atomic.Int32
	helperSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		helperCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(helperSrv.Close)

	var hbSeen contracts.Heartbeat
	var taskResults []contracts.TaskUpdate
	var mu sync.Mutex
	centerSrv := startSignedMockCenter(t, pub, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/v1/agent/heartbeat/v2":
			var hb contracts.Heartbeat
			if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
				w.WriteHeader(400)
				return true
			}
			mu.Lock()
			hbSeen = hb
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(contracts.HeartbeatReply{
				HeartbeatProtocol: contracts.HeartbeatProtocol,
				Digest:            hb.Digest,
				Release: &contracts.ReleaseTarget{
					Version:      "9.9.9-scout",
					CenterSHA256: releaseSum,
					CenterSize:   int64(len(releasePayload)),
				},
			})
			return true
		case "/api/v1/agent/release/9.9.9-scout":
			http.ServeContent(w, r, "weir", time.Now(), bytes.NewReader(releasePayload))
			return true
		case "/api/v1/agent/tasks/" + strings.Repeat("a", 48) + "/renew":
			w.WriteHeader(http.StatusOK)
			return true
		case "/api/v1/agent/tasks/" + strings.Repeat("a", 48) + "/result":
			var u contracts.TaskUpdate
			_ = json.NewDecoder(r.Body).Decode(&u)
			mu.Lock()
			taskResults = append(taskResults, u)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return true
		default:
			return false
		}
	})
	caPath := writeServerLeafCAFile(t, t.TempDir(), centerSrv)

	if err := saveStoredConfig(p.Config, storedConfig{
		Center:     centerSrv.URL,
		GateID:     88,
		PrivateKey: privB64,
		CAFile:     caPath,
		Role:       contracts.GateRoleScout,
	}, ""); err != nil {
		t.Fatal(err)
	}

	// 1. Helper 隔离验证：Boot/Apply/prepareFirewall/bootFirewall 全部阻断或跳过。
	var fwCmdCount atomic.Int32
	h := NewHelper(p)
	h.edgeFrontListenHost = "127.0.0.1"
	h.firewallExec = func(context.Context, string, ...string) (string, error) {
		fwCmdCount.Add(1)
		return "ufw active", nil
	}
	h.Boot()
	if h.edgeFront != nil || len(h.Sup.Running()) != 0 || fwCmdCount.Load() != 0 {
		t.Fatalf("scout Helper.Boot started proxy components: ef=%v running=%v fw=%d", h.edgeFront != nil, h.Sup.Running(), fwCmdCount.Load())
	}
	if applyRes := h.Apply(t.Context(), ApplyRequest{}); applyRes.OK || !strings.Contains(applyRes.Error, "scout role") {
		t.Fatalf("scout Helper.Apply allowed: %+v", applyRes)
	}
	if _, err := h.prepareFirewall(t.Context(), &contracts.FirewallPlan{Ports: []contracts.FirewallPort{{Port: 443, Protocol: "tcp"}}}); err == nil || !strings.Contains(err.Error(), "scout role") {
		t.Fatalf("scout prepareFirewall = %v", err)
	}
	if err := h.bootFirewall(); err != nil || fwCmdCount.Load() != 0 {
		t.Fatalf("scout bootFirewall touched firewall: err=%v count=%d", err, fwCmdCount.Load())
	}

	// 2. Agent 隔离验证：applyLocked 拒绝；heartbeat 不调 helper 但保留自更新；非白名单任务被 executeTask 拒绝。
	a, err := NewAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	a.helper = &helperClient{http: &http.Client{Transport: helperTestTransport{url: helperSrv.URL, base: http.DefaultTransport}}}
	updatedCh := make(chan string, 1)
	a.replaceFn = func(_ context.Context, version, sum string, data []byte) error {
		if version == "9.9.9-scout" && sum == releaseSum && bytes.Equal(data, releasePayload) {
			updatedCh <- version
		}
		return nil
	}

	a.mu.Lock()
	state, applyErr := a.applyLocked(t.Context(), contracts.GateConfig{Revision: 42})
	a.mu.Unlock()
	if applyErr != nil || state.FailedRevision != 42 || !strings.Contains(state.Error, "scout role") {
		t.Fatalf("scout applyLocked = %+v err=%v", state, applyErr)
	}

	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("scout heartbeat failed: %v", err)
	}
	select {
	case ver := <-updatedCh:
		if ver != "9.9.9-scout" {
			t.Fatalf("unexpected update version %q", ver)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scout heartbeat did not preserve followCenter self-update")
	}

	if helperCalls.Load() != 0 {
		t.Fatalf("scout called helper %d times", helperCalls.Load())
	}
	mu.Lock()
	if len(hbSeen.ListeningPorts) != 0 || hbSeen.Firewall != nil || len(hbSeen.Kernels) != 0 {
		mu.Unlock()
		t.Fatalf("scout heartbeat leaked proxy host state: %+v", hbSeen)
	}
	mu.Unlock()

	forbiddenPayload, _ := json.Marshal(contracts.KernelInstallTask{
		Kernel:  "xray",
		Version: "1.8.24",
		Arch:    "amd64",
		Artifact: contracts.KernelArtifact{
			Schema:  contracts.KernelArtifactVersion,
			Kernel:  "xray",
			Version: "1.8.24",
			Arch:    "amd64",
			URLs:    []string{"https://github.com/XTLS/Xray-core/releases/download/v1.8.24/Xray-linux-64.zip"},
			SHA256:  strings.Repeat("0", 64),
			Size:    1024,
		},
	})
	if err := contracts.ValidateTaskPayload(contracts.TaskCoreInstall, contracts.TaskSchemaVersion(contracts.TaskCoreInstall), forbiddenPayload); err != nil {
		t.Fatalf("test fixture payload invalid: %v", err)
	}
	a.executeTask(t.Context(), contracts.Task{
		ID:             strings.Repeat("a", 48),
		Kind:           contracts.TaskCoreInstall,
		Version:        contracts.TaskSchemaVersion(contracts.TaskCoreInstall),
		IdempotencyKey: "k-install-1",
		Attempt:        1,
		LeaseToken:     strings.Repeat("b", 48),
		LeaseUntil:     time.Now().Add(time.Minute),
		Deadline:       time.Now().Add(time.Minute),
		Payload:        forbiddenPayload,
	})
	mu.Lock()
	defer mu.Unlock()
	if len(taskResults) != 1 || taskResults[0].Error == nil || taskResults[0].Error.Code != "scout_task_forbidden" {
		t.Fatalf("expected scout_task_forbidden result, got %+v", taskResults)
	}
}

func TestScoutEdgeDiscoverAndMeasureEndToEnd(t *testing.T) {
	// 1. EdgeDiscover 测试：正常 CF-Ray + /cdn-cgi/trace 归桶（零 IP 残留），缺失 CF-Ray，非公网 IP 拦截。
	xdbDir := t.TempDir()
	buildTestXDBFile(t, xdbDir, contracts.NetbucketV4Name, false, []xdbSegmentSpec{
		{start: netip.MustParseAddr("114.114.114.1"), end: netip.MustParseAddr("114.114.114.255"), region: "中国|广东省|深圳市|电信|CN"},
	})
	cache := netbucket.OpenDir(xdbDir)
	t.Cleanup(func() { _ = cache.Close() })

	goodTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("CF-Ray", "9a8b7c-HKG")
		_, _ = w.Write([]byte("fl=12f3\nh=" + r.Host + "\nip=114.114.114.5\ncolo=HKG\n"))
	}))
	t.Cleanup(goodTLS.Close)
	_, goodPortStr, _ := net.SplitHostPort(strings.TrimPrefix(goodTLS.URL, "https://"))
	goodPort, _ := strconv.Atoi(goodPortStr)
	goodPool := goodTLS.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs

	discoverRes, err := RunEdgeDiscover(t.Context(), contracts.EdgeDiscoverTask{
		Domains: []string{"example.com"},
		IPs:     []string{"127.0.0.1"},
	}, ScoutOptions{
		AllowLoopback: true,
		DiscoverPort:  goodPort,
		TLSConfig:     &tls.Config{RootCAs: goodPool},
		Resolver: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		BucketCache: cache,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(discoverRes.Candidates) != 1 {
		t.Fatalf("expected deduplicated 1 candidate, got %+v", discoverRes.Candidates)
	}
	cand := discoverRes.Candidates[0]
	if !cand.OK || cand.Colo != "HKG" || cand.LatencyMS < 0 || discoverRes.BucketID != "cn:ct:guangdong" {
		t.Fatalf("discover mismatch: res=%+v cand=%+v", discoverRes, cand)
	}
	rawDiscoverJSON, _ := json.Marshal(discoverRes)
	if strings.Contains(string(rawDiscoverJSON), "114.114.114.5") {
		t.Fatalf("trace IP leaked into EdgeDiscoverResult JSON: %s", rawDiscoverJSON)
	}

	noRayTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("colo=SJC\n"))
	}))
	t.Cleanup(noRayTLS.Close)
	_, noRayPortStr, _ := net.SplitHostPort(strings.TrimPrefix(noRayTLS.URL, "https://"))
	noRayPort, _ := strconv.Atoi(noRayPortStr)
	noRayRes, err := RunEdgeDiscover(t.Context(), contracts.EdgeDiscoverTask{
		IPs: []string{"127.0.0.1"},
	}, ScoutOptions{
		AllowLoopback: true,
		DiscoverPort:  noRayPort,
		DiscoverHost:  "example.com",
		TLSConfig:     &tls.Config{RootCAs: noRayTLS.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(noRayRes.Candidates) != 1 || noRayRes.Candidates[0].OK || noRayRes.Candidates[0].Error != "cf_ray_missing" {
		t.Fatalf("missing CF-Ray expected cf_ray_missing, got %+v", noRayRes.Candidates)
	}

	nonPubRes, err := RunEdgeDiscover(t.Context(), contracts.EdgeDiscoverTask{
		IPs: []string{"127.0.0.1"},
	}, ScoutOptions{AllowLoopback: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(nonPubRes.Candidates) != 1 || nonPubRes.Candidates[0].OK || nonPubRes.Candidates[0].Error != "non_public_ip" {
		t.Fatalf("loopback IP without AllowLoopback must fail with non_public_ip, got %+v", nonPubRes.Candidates)
	}

	// 2. EdgeMeasure 测试：经模拟 CF 代理 + 真实 edgeFrontService 签名端点测速、错密钥 403、私有 IP 拦截。
	certDir := t.TempDir()
	efPool, _ := writeTestCertPair(t, certDir, 12, []string{"probe.example.test"}, nil)
	efPort := reserveFreeTCPPort(t)
	ef := newEdgeFrontService(certDir, "", "127.0.0.1")
	t.Cleanup(ef.Close)

	now := time.Now().UTC()
	ef.nowFn = func() time.Time { return now }
	probeSecret := "scout-measure-secret-token"
	if err := ef.Apply(&contracts.EdgeFrontConfig{
		ScoutProbeSecret: &contracts.ScoutProbeSecret{
			KeyID:     "probe-key-1",
			Secret:    probeSecret,
			ExpiresAt: now.Add(time.Hour),
		},
		Listeners: []contracts.EdgeFrontListener{{
			Port:   efPort,
			CertID: 12,
			SNIs:   []string{"probe.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID:        50,
				CandidateCode: "cf1",
				PathPrefix:    "/w/50/cf1",
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   29997,
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// 模拟 CF 边缘在回源响应上附加 CF-Ray 响应头，同时转发 HMAC 签名请求到真实 edgeFrontService。
	originURL, _ := url.Parse("https://127.0.0.1:" + strconv.Itoa(efPort))
	rp := httputil.NewSingleHostReverseProxy(originURL)
	rp.Transport = &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: efPool, ServerName: "probe.example.test"},
	}
	rp.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Set("CF-Ray", "112233-NRT")
		return nil
	}
	cfProxy := httptest.NewTLSServer(rp)
	t.Cleanup(cfProxy.Close)
	_, cfPortStr, _ := net.SplitHostPort(strings.TrimPrefix(cfProxy.URL, "https://"))
	cfPort, _ := strconv.Atoi(cfPortStr)

	measureRes, err := RunEdgeMeasure(t.Context(), contracts.EdgeMeasureTask{
		Targets: []contracts.EdgeMeasureTarget{
			{
				NodeID:        50,
				CandidateCode: "cf1",
				IP:            "127.0.0.1",
				Port:          cfPort,
				SNI:           "example.com",
				Transport:     contracts.EdgeTransportWS,
				ProbeSecret:   probeSecret,
				DownloadBytes: 64 << 10,
			},
			{
				NodeID:        50,
				CandidateCode: "cf1",
				IP:            "127.0.0.1",
				Port:          efPort,
				SNI:           "probe.example.test",
				Transport:     contracts.EdgeTransportWS,
				ProbeSecret:   "wrong-secret",
				DownloadBytes: 64 << 10,
			},
		},
	}, ScoutOptions{
		AllowLoopback: true,
		TLSConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(measureRes.Samples) != 2 {
		t.Fatalf("samples = %+v", measureRes.Samples)
	}
	okSample := measureRes.Samples[0]
	if okSample.Status != "ok" || okSample.Colo != "NRT" || okSample.Bytes != 64<<10 || okSample.ProbeBps == nil || *okSample.ProbeBps <= 0 {
		t.Fatalf("valid measure sample mismatch: %+v", okSample)
	}
	badSample := measureRes.Samples[1]
	if badSample.Status != "failed" || badSample.Stage != "http" || badSample.Error != "http_403" {
		t.Fatalf("wrong secret sample mismatch: %+v", badSample)
	}

	nonPubMeasure, err := RunEdgeMeasure(t.Context(), contracts.EdgeMeasureTask{
		Targets: []contracts.EdgeMeasureTarget{{
			NodeID:        50,
			CandidateCode: "cf1",
			IP:            "127.0.0.1",
			Port:          efPort,
			SNI:           "probe.example.test",
			Transport:     contracts.EdgeTransportWS,
			ProbeSecret:   probeSecret,
		}},
	}, ScoutOptions{AllowLoopback: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(nonPubMeasure.Samples) != 1 || nonPubMeasure.Samples[0].Error != "non_public_ip" || nonPubMeasure.Samples[0].Stage != "connect" {
		t.Fatalf("non_public_ip measure mismatch: %+v", nonPubMeasure.Samples)
	}
}

func TestScoutRunOnceReportsToCenter(t *testing.T) {
	p := newTestHelperPaths(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	taskID := strings.Repeat("c", 48)
	leaseToken := strings.Repeat("d", 48)
	payload, _ := json.Marshal(contracts.EdgeDiscoverTask{IPs: []string{"127.0.0.1"}})

	var mu sync.Mutex
	var pollCaps *contracts.CapabilityDocument
	var renewed, progressed bool
	var reportedResult contracts.TaskUpdate
	var resultCount atomic.Int32

	centerSrv := startSignedMockCenter(t, pub, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/v1/agent/heartbeat/v2":
			var hb contracts.Heartbeat
			_ = json.NewDecoder(r.Body).Decode(&hb)
			_ = json.NewEncoder(w).Encode(contracts.HeartbeatReply{
				HeartbeatProtocol: contracts.HeartbeatProtocol,
				Digest:            hb.Digest,
			})
			return true
		case "/api/v1/agent/poll":
			var req contracts.AgentPoll
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			pollCaps = req.Capabilities
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
				Config:            &contracts.GateConfig{Revision: 100},
				Tasks: []contracts.Task{{
					ID:             taskID,
					Kind:           contracts.TaskEdgeDiscover,
					Version:        contracts.TaskSchemaVersion(contracts.TaskEdgeDiscover),
					IdempotencyKey: "once-discover-1",
					Attempt:        1,
					LeaseToken:     leaseToken,
					LeaseUntil:     time.Now().Add(time.Minute),
					Deadline:       time.Now().Add(time.Minute),
					Payload:        payload,
				}},
			})
			return true
		case "/api/v1/agent/tasks/" + taskID + "/renew":
			mu.Lock()
			renewed = true
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return true
		case "/api/v1/agent/tasks/" + taskID + "/progress":
			mu.Lock()
			progressed = true
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return true
		case "/api/v1/agent/tasks/" + taskID + "/result":
			var u contracts.TaskUpdate
			_ = json.NewDecoder(r.Body).Decode(&u)
			mu.Lock()
			reportedResult = u
			mu.Unlock()
			resultCount.Add(1)
			w.WriteHeader(http.StatusOK)
			return true
		default:
			return false
		}
	})
	caPath := writeServerLeafCAFile(t, t.TempDir(), centerSrv)

	if err := saveStoredConfig(p.Config, storedConfig{
		Center:     centerSrv.URL,
		GateID:     99,
		PrivateKey: base64.StdEncoding.EncodeToString(priv),
		CAFile:     caPath,
		Role:       contracts.GateRoleScout,
	}, ""); err != nil {
		t.Fatal(err)
	}

	helperSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("scout RunScoutOnce unexpectedly called helper: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(helperSrv.Close)

	a, err := NewAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	a.helper = &helperClient{http: &http.Client{Transport: helperTestTransport{url: helperSrv.URL, base: http.DefaultTransport}}}

	if err := a.RunScoutOnce(t.Context()); err != nil {
		t.Fatalf("RunScoutOnce failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if pollCaps == nil || pollCaps.Role != contracts.GateRoleScout {
		t.Fatalf("poll capabilities missing scout role: %+v", pollCaps)
	}
	if !renewed || !progressed || resultCount.Load() != 1 || reportedResult.Error != nil {
		t.Fatalf("task lifecycle incomplete: renewed=%v progressed=%v count=%d err=%+v", renewed, progressed, resultCount.Load(), reportedResult.Error)
	}
	var res contracts.EdgeDiscoverResult
	if err := json.Unmarshal(reportedResult.Result, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Error != "non_public_ip" {
		t.Fatalf("unexpected EdgeDiscoverResult reported by RunScoutOnce: %+v", res)
	}

	gateAgent := &Agent{role: contracts.GateRoleGate}
	if err := gateAgent.RunScoutOnce(t.Context()); err == nil {
		t.Fatal("expected gate agent RunScoutOnce to fail")
	}
}

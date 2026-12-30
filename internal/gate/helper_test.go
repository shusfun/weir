package gate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func newTestHelperPaths(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	return Paths{
		Config:     filepath.Join(root, "agent.json"),
		Data:       filepath.Join(root, "data"),
		KernelsDir: filepath.Join(root, "kernels"),
		CoresDir:   filepath.Join(root, "cores"),
		CertsDir:   filepath.Join(root, "certs"),
		Socket:     filepath.Join(root, "helper.sock"),
		Root:       filepath.Join(root, "root"),
	}
}

type helperTestTransport struct {
	url  string
	base http.RoundTripper
}

func (h helperTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme = "http"
	r.URL.Host = strings.TrimPrefix(h.url, "http://")
	return h.base.RoundTrip(r)
}

func reserveDistinctPorts(t *testing.T, count int) []int {
	t.Helper()
	seen := map[int]bool{}
	out := make([]int, 0, count)
	for len(out) < count {
		p := reserveFreeTCPPort(t)
		if p < 1024 || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func handshakeLeafSum(t *testing.T, port int, sni string) ([32]byte, error) {
	t.Helper()
	conn, err := tls.DialWithDialer(
		&net.Dialer{Timeout: time.Second},
		"tcp",
		net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		&tls.Config{
			InsecureSkipVerify: true, //nolint:gosec
			ServerName:         sni,
		},
	)
	if err != nil {
		return [32]byte{}, err
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return [32]byte{}, os.ErrInvalid
	}
	return sha256.Sum256(certs[0].Raw), nil
}

func TestHelperApplyPreciseExemptionRejectsBrowserTestCollision(t *testing.T) {
	p := newTestHelperPaths(t)
	writeTestCertPair(t, p.CertsDir, 1, []string{"ef.example.test"}, []net.IP{net.ParseIP("127.0.0.1")})

	ports := reserveDistinctPorts(t, 4)
	efPort, btPort, bePort1, bePort2 := ports[0], ports[1], ports[2], ports[3]

	h := NewHelper(p)
	h.edgeFrontListenHost = "127.0.0.1"
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	t.Cleanup(func() {
		h.mu.Lock()
		h.closeEdgeFront()
		h.closeBrowserTest()
		h.mu.Unlock()
	})
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) {
		return nil, map[int][]int{}
	}

	makeEdgeConfig := func(listenPort, backendPort int) *contracts.EdgeFrontConfig {
		return &contracts.EdgeFrontConfig{
			Listeners: []contracts.EdgeFrontListener{{
				Port:   listenPort,
				CertID: 1,
				SNIs:   []string{"ef.example.test"},
				Routes: []contracts.EdgeFrontRoute{{
					NodeID:        10,
					CandidateCode: "cf1",
					PathPrefix:    "/w/10/cf1",
					Transport:     contracts.EdgeTransportWS,
					BackendPort:   backendPort,
				}},
			}},
		}
	}

	res := h.Apply(t.Context(), ApplyRequest{
		Ports:     []int{efPort, bePort1},
		EdgeFront: makeEdgeConfig(efPort, bePort1),
	})
	if !res.OK {
		t.Fatalf("initial Apply failed: %+v", res)
	}

	// 模拟系统扫描返回当前 Helper PID (os.Getpid()) 同时持有 edgefront 端口 efPort 与 browsertest/管理端口 btPort。
	selfPID := os.Getpid()
	var extraPID atomic.Int32
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) {
		listed := []contracts.ListeningPort{
			{Port: btPort, Proto: "tcp", Process: "weir"},
			{Port: efPort, Proto: "tcp", Process: "weir"},
		}
		pids := map[int][]int{
			btPort: {selfPID},
			efPort: {selfPID},
		}
		if ext := int(extraPID.Load()); ext > 0 {
			pids[efPort] = append(pids[efPort], ext)
		}
		return listed, pids
	}

	// 1. 重绑自身已持有的 edgefront 端口 efPort 必须精确放行。
	res = h.Apply(t.Context(), ApplyRequest{
		Ports:     []int{efPort, bePort2},
		EdgeFront: makeEdgeConfig(efPort, bePort2),
	})
	if !res.OK {
		t.Fatalf("rebinding held edgefront port failed: %+v", res)
	}

	// 2. GET /status 必须仅将 efPort 归属为 edgefront，btPort 不得误标。
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status = %d body=%s", rec.Code, rec.Body.String())
	}
	var st HelperStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	owners := map[int]*contracts.PortOwner{}
	for _, lp := range st.Listening {
		owners[lp.Port] = lp.Owner
	}
	if owners[efPort] == nil || owners[efPort].Kind != "edgefront" || owners[efPort].ID != strconv.Itoa(efPort) {
		t.Fatalf("expected efPort Owner.Kind=edgefront, got %+v", owners[efPort])
	}
	if owners[btPort] != nil {
		t.Fatalf("expected btPort Owner=nil, got %+v", owners[btPort])
	}

	// 3a. 试图把 Helper 自身持有的其他端口 btPort 分配给入站时必须报冲突，严禁整体豁免 os.Getpid()。
	res = h.Apply(t.Context(), ApplyRequest{
		Ports:     []int{efPort, btPort, bePort2},
		EdgeFront: makeEdgeConfig(efPort, bePort2),
	})
	if res.OK || res.ConflictPort != btPort {
		t.Fatalf("expected ConflictPort=%d for browsertest port collision, got %+v", btPort, res)
	}

	// 3b. 试图让 edgefront 新绑到未被 h.edgeFront 持有的 btPort 时同样必须报冲突。
	res = h.Apply(t.Context(), ApplyRequest{
		Ports:     []int{btPort, bePort2},
		EdgeFront: makeEdgeConfig(btPort, bePort2),
	})
	if res.OK || res.ConflictPort != btPort {
		t.Fatalf("expected ConflictPort=%d when moving edgefront onto btPort, got %+v", btPort, res)
	}

	// 4. 若外部进程同时占用 efPort，即使在 exemptEdgeFrontPorts 中也不能忽略外部 PID 冲突。
	extraPID.Store(int32(selfPID + 9999))
	res = h.Apply(t.Context(), ApplyRequest{
		Ports:     []int{efPort, bePort2},
		EdgeFront: makeEdgeConfig(efPort, bePort2),
	})
	if res.OK || res.ConflictPort != efPort {
		t.Fatalf("expected ConflictPort=%d when external PID also holds efPort, got %+v", efPort, res)
	}
}

func TestHelperApplyEdgeFrontRollbackBootCertReloadAndDisable(t *testing.T) {
	p := newTestHelperPaths(t)
	_, sum1 := writeTestCertPair(t, p.CertsDir, 1, []string{"a.example.test", "b.example.test"}, nil)

	ports := reserveDistinctPorts(t, 6)
	portA, portB, occupiedPort, bePort, btPort, btRTCPort := ports[0], ports[1], ports[2], ports[3], ports[4], ports[5]

	h := NewHelper(p)
	h.edgeFrontListenHost = "127.0.0.1"
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) { return nil, map[int][]int{} }
	t.Cleanup(func() {
		h.mu.Lock()
		h.closeEdgeFront()
		h.closeBrowserTest()
		h.mu.Unlock()
	})

	// 1. 首次 Apply 成功绑定 portA 并持久化 edgefront.json。
	planA := &contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   portA,
			CertID: 1,
			SNIs:   []string{"a.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID:        20,
				CandidateCode: "cfA",
				PathPrefix:    "/w/20/cfA",
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   bePort,
			}},
		}},
	}
	res := h.Apply(t.Context(), ApplyRequest{Ports: []int{portA, bePort}, EdgeFront: planA})
	if !res.OK {
		t.Fatalf("initial Apply failed: %+v", res)
	}
	if got, err := handshakeLeafSum(t, portA, "a.example.test"); err != nil || got != sum1 {
		t.Fatalf("portA initial TLS failed: err=%v", err)
	}

	// 2. 下一步 Apply 切换到 portB，但携带缺失证书的 BrowserTestPlan 触发失败回滚。
	btPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	planB := &contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   portB,
			CertID: 1,
			SNIs:   []string{"b.example.test"},
			Routes: []contracts.EdgeFrontRoute{{
				NodeID:        20,
				CandidateCode: "cfB",
				PathPrefix:    "/w/20/cfB",
				Transport:     contracts.EdgeTransportWS,
				BackendPort:   bePort,
			}},
		}},
	}
	res = h.Apply(t.Context(), ApplyRequest{
		Ports:     []int{portB, bePort, btPort, btRTCPort},
		EdgeFront: planB,
		BrowserTest: &contracts.BrowserTestPlan{
			GateID:    1,
			Port:      btPort,
			RTCPort:   btRTCPort,
			CertID:    999999,
			Host:      "bt.example.test",
			Origin:    "https://bt.example.test",
			PublicKey: base64.RawURLEncoding.EncodeToString(btPub),
		},
	})
	if res.OK || !strings.Contains(res.Error, "已恢复本批配置与防火墙规则") {
		t.Fatalf("expected Apply failure with rollback notice, got %+v", res)
	}
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(portB)), 300*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatalf("rolled-back portB is still accepting connections")
	}
	if got, err := handshakeLeafSum(t, portA, "a.example.test"); err != nil || got != sum1 {
		t.Fatalf("portA was not atomically restored after rollback: err=%v", err)
	}
	persistedBytes, err := os.ReadFile(filepath.Join(p.CoresDir, "edgefront.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted contracts.EdgeFrontConfig
	if err := json.Unmarshal(persistedBytes, &persisted); err != nil || len(persisted.Listeners) != 1 || persisted.Listeners[0].Port != portA {
		t.Fatalf("edgefront.json did not preserve portA after rollback: %s", persistedBytes)
	}

	// 3. 绑定阶段竞态占坑触发 edgeFrontBindError -> 回报 ConflictPort 且不破坏旧监听 portA。
	blocker, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(occupiedPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	planOccupied := &contracts.EdgeFrontConfig{
		Listeners: []contracts.EdgeFrontListener{{
			Port:   occupiedPort,
			CertID: 1,
			SNIs:   []string{"b.example.test"},
			Routes: planA.Listeners[0].Routes,
		}},
	}
	res = h.Apply(t.Context(), ApplyRequest{Ports: []int{occupiedPort, bePort}, EdgeFront: planOccupied})
	if res.OK || res.ConflictPort != occupiedPort {
		t.Fatalf("expected bind ConflictPort=%d, got %+v", occupiedPort, res)
	}
	if got, err := handshakeLeafSum(t, portA, "a.example.test"); err != nil || got != sum1 {
		t.Fatalf("portA broken after bind failure: err=%v", err)
	}

	// 4. POST /cert?id=1 热更新证书并验证端口零中断生效。
	tmpCertDir := t.TempDir()
	_, sum2 := writeTestCertPair(t, tmpCertDir, 1, []string{"a.example.test"}, nil)
	if sum2 == sum1 {
		t.Fatal("generated identical test cert")
	}
	crtPEM, _ := os.ReadFile(filepath.Join(tmpCertDir, "1.crt"))
	keyPEM, _ := os.ReadFile(filepath.Join(tmpCertDir, "1.key"))
	certPayload, _ := json.Marshal(map[string]string{
		"cert_pem": string(crtPEM),
		"key_pem":  string(keyPEM),
	})
	certRec := httptest.NewRecorder()
	h.Handler().ServeHTTP(certRec, httptest.NewRequest(http.MethodPost, "/cert?id=1", bytes.NewReader(certPayload)))
	if certRec.Code != http.StatusOK {
		t.Fatalf("POST /cert = %d body=%s", certRec.Code, certRec.Body.String())
	}
	if got, err := handshakeLeafSum(t, portA, "a.example.test"); err != nil || got != sum2 {
		t.Fatalf("cert hot reload did not apply: err=%v same=%v", err, got == sum1)
	}

	// 5. 关闭旧 Helper 后用新 Helper.Boot() 验证从 edgefront.json 自动恢复监听。
	h.mu.Lock()
	h.closeEdgeFront()
	h.mu.Unlock()
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(portA)), 300*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatalf("portA stayed open after closeEdgeFront")
	}

	h2 := NewHelper(p)
	h2.edgeFrontListenHost = "127.0.0.1"
	h2.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	t.Cleanup(func() {
		h2.mu.Lock()
		h2.closeEdgeFront()
		h2.closeBrowserTest()
		h2.mu.Unlock()
	})
	h2.Boot()
	if got, err := handshakeLeafSum(t, portA, "a.example.test"); err != nil || got != sum2 {
		t.Fatalf("Boot() did not restore edgefront portA: err=%v", err)
	}

	// 6. POST /disable 关闭 edgeFront 并写入撤销标记，阻止后续 Apply。
	disRec := httptest.NewRecorder()
	h2.Handler().ServeHTTP(disRec, httptest.NewRequest(http.MethodPost, "/disable", nil))
	if disRec.Code != http.StatusOK {
		t.Fatalf("POST /disable = %d body=%s", disRec.Code, disRec.Body.String())
	}
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(portA)), 300*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatalf("portA remained open after POST /disable")
	}
	if applyAfter := h2.Apply(t.Context(), ApplyRequest{}); applyAfter.OK || applyAfter.Error != errGateRevoked.Error() {
		t.Fatalf("Apply after disable = %+v, want %q", applyAfter, errGateRevoked.Error())
	}
}

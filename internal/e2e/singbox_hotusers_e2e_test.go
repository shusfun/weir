//go:build e2e

package e2e

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/packages/contracts"
)

type hotUserProto struct {
	name     string
	preset   string
	needCert bool
	reality  bool
}

var hotUserAllProtos = []hotUserProto{
	{name: "vless-reality", preset: "vless-reality", reality: true},
	{name: "ss2022", preset: "ss2022"},
	{name: "trojan", preset: "trojan-tls", needCert: true},
	{name: "hysteria2", preset: "hysteria2"},
	{name: "tuic", preset: "tuic"},
	{name: "anytls", preset: "anytls", needCert: true},
}

var hotUserStatsProtos = []hotUserProto{
	{name: "vless-reality", preset: "vless-reality", reality: true},
	{name: "hysteria2", preset: "hysteria2"},
	{name: "ss2022", preset: "ss2022"},
}

func (e *env) seedSingboxPath(sb string) string {
	e.t.Helper()
	data, err := os.ReadFile(sb)
	if err != nil {
		e.t.Fatal(err)
	}
	ver := kernelReleaseVersion(e.t, sb, "sing-box")
	sum, err := (kernels.Cache{Dir: filepath.Join(e.dir, "center-data", "kernels")}).Put("sing-box", ver, "amd64", data)
	if err != nil {
		e.t.Fatal(err)
	}
	e.singboxVersion, e.singboxDigest = ver, sum
	return sb
}

func setupSingboxGate(t *testing.T, gateName string, proto hotUserProto, sbPath string) (*env, string, int) {
	t.Helper()
	e := setup(t)
	var sb string
	if sbPath == "" {
		sb = e.seedSingbox()
	} else {
		sb = e.seedSingboxPath(sbPath)
	}
	var certID any
	if proto.needCert {
		certID = seedTestCert(t, e)
	}
	e.startGate(gateName)
	eventually(t, 15*time.Second, "gate kernel install capability", func() bool {
		caps, err := e.s.Store.Tasks.Capabilities(e.ctx, e.gateID)
		return err == nil && caps.Protocol == contracts.AgentProtocol && caps.Tasks[contracts.TaskCoreInstall] == contracts.TaskVersion
	})
	e.s.Store.Ent.Gate.UpdateOneID(e.gateID).SetPublicHost("127.0.0.1").ExecX(e.ctx)
	body := map[string]any{
		"gate_id":    e.gateID,
		"preset":     proto.preset,
		"name":       "hot-" + proto.name,
		"skip_probe": true,
	}
	if proto.reality {
		dest := localTLS(t)
		body["settings"] = map[string]any{
			"reality_dest":         dest,
			"reality_server_names": "e2e.test",
		}
	}
	if proto.needCert {
		body["cert_id"] = certID
	}
	node := e.post("/api/v1/admin/nodes", body, nil)
	if gotKernel, _ := node["kernel"].(string); gotKernel != "sing-box" {
		t.Fatalf("preset %s resolved to kernel %q, want sing-box", proto.preset, gotKernel)
	}
	return e, sb, int(node["id"].(float64))
}

func seedTestCert(t *testing.T, e *env) any {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Weir hot-users test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	rootPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	rootPath := filepath.Join(e.dir, "hotusers-ca.pem")
	if err := os.WriteFile(rootPath, rootPEM, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", rootPath)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})) + string(rootPEM)
	kd, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}))
	cert := e.post("/api/v1/admin/certs", map[string]any{
		"name":     "hot-users test cert",
		"domain":   "127.0.0.1",
		"cert_pem": certPEM,
		"key_pem":  keyPEM,
	}, nil)
	return cert["id"]
}

func createNodeUser(e *env, email string, nodeID int) int {
	e.t.Helper()
	u := e.post("/api/v1/admin/users", map[string]any{
		"email":     email,
		"password":  "E2eUser1",
		"unlimited": true,
		"all_nodes": false,
		"node_ids":  []int{nodeID},
	}, nil)
	return int(u["id"].(float64))
}

func readKVKernelEvents(e *env) []map[string]any {
	e.t.Helper()
	raw, ok, err := e.s.Store.KV.Get(e.ctx, "gate-kernel-events:"+strconv.Itoa(e.gateID))
	if err != nil {
		e.t.Fatalf("read gate kernel events KV: %v", err)
	}
	if !ok || raw == "" {
		return nil
	}
	var events []map[string]any
	if err := json.Unmarshal([]byte(raw), &events); err != nil {
		e.t.Fatalf("decode gate kernel events KV: %v", err)
	}
	return events
}

func readAPIKernelEvents(e *env) []map[string]any {
	e.t.Helper()
	b, _ := e.get("/api/v1/admin/gates/"+strconv.Itoa(e.gateID), nil)
	var view struct {
		Events []map[string]any `json:"kernel_events"`
	}
	if err := json.Unmarshal(b, &view); err != nil {
		e.t.Fatalf("decode gate detail kernel_events: %v", err)
	}
	return view.Events
}

func countEventsByKind(events []map[string]any, kind string) int {
	n := 0
	for _, ev := range events {
		if ev["kernel"] == "sing-box" && ev["kind"] == kind {
			n++
		}
	}
	return n
}

func waitNewKVEvent(t *testing.T, e *env, kind string, prevCount int) map[string]any {
	t.Helper()
	var matched map[string]any
	eventually(t, 12*time.Second, "KV kernel event "+kind, func() bool {
		events := readKVKernelEvents(e)
		seen := 0
		for _, ev := range events {
			if ev["kernel"] == "sing-box" && ev["kind"] == kind {
				seen++
				matched = ev
			}
		}
		return seen > prevCount
	})
	return matched
}

func waitAPIEvent(t *testing.T, e *env, kind string) map[string]any {
	t.Helper()
	var matched map[string]any
	eventually(t, 12*time.Second, "API kernel event "+kind, func() bool {
		for _, ev := range readAPIKernelEvents(e) {
			if ev["kernel"] == "sing-box" && ev["kind"] == kind {
				matched = ev
				return true
			}
		}
		return false
	})
	return matched
}

func TestSingboxHotAddKeepsExistingStream(t *testing.T) {
	for _, proto := range hotUserAllProtos {
		t.Run(proto.name, func(t *testing.T) {
			e, sb, nid := setupSingboxGate(t, "hot-add-"+proto.name, proto, "")
			knownPayload := []byte("weir-hot-add-ok")
			known := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(knownPayload)
			}))
			t.Cleanup(known.Close)
			drip := dripServer(t)

			uidA := createNodeUser(e, "a@e2e.test", nid)
			e.applied("initial user A")

			portA := e.runSingboxClient(sb, e.subOutbound(uidA, nid))
			eventually(t, 20*time.Second, "user A initial download", func() bool {
				return fetchVia(portA, known.URL, len(knownPayload)) == nil
			})
			liveA := hold(t, portA, drip.URL)
			eventually(t, 10*time.Second, "user A long stream", func() bool { return liveA.got.Load() > 0 })

			pid := kernelPID(t, e.paths.Socket)
			if pid <= 0 {
				t.Fatalf("expected running sing-box PID, got %d", pid)
			}
			beforeA := liveA.got.Load()
			// 高频热更新事件（hot_users_succeeded）按 internal/center/kernel_events.go 仅存于 KV。
			prevSucceeded := countEventsByKind(readKVKernelEvents(e), contracts.KernelEventHotUsersSucceeded)

			uidB := createNodeUser(e, "b@e2e.test", nid)
			e.applied("hot add user B")

			if got := kernelPID(t, e.paths.Socket); got != pid {
				t.Fatalf("sing-box restarted on user add: pid %d -> %d", pid, got)
			}
			waitNewKVEvent(t, e, contracts.KernelEventHotUsersSucceeded, prevSucceeded)

			portB := e.runSingboxClient(sb, e.subOutbound(uidB, nid))
			eventually(t, 20*time.Second, "user B download", func() bool {
				return fetchVia(portB, known.URL, len(knownPayload)) == nil
			})
			eventually(t, 5*time.Second, "user A stream keeps flowing", func() bool {
				return liveA.got.Load() > beforeA
			})
			if errStr := liveA.errString(); errStr != "" {
				t.Fatalf("user A existing stream errored during hot add: %s", errStr)
			}
		})
	}
}

func TestSingboxHotRevokeDisconnectsAndDenies(t *testing.T) {
	for _, proto := range hotUserAllProtos {
		t.Run(proto.name, func(t *testing.T) {
			e, sb, nid := setupSingboxGate(t, "hot-rev-"+proto.name, proto, "")
			knownPayload := []byte("weir-hot-revoke-ok")
			known := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(knownPayload)
			}))
			t.Cleanup(known.Close)
			drip := dripServer(t)

			uidA := createNodeUser(e, "a@e2e.test", nid)
			uidB := createNodeUser(e, "b@e2e.test", nid)
			e.applied("users A and B")

			obA := e.subOutbound(uidA, nid)
			obB := e.subOutbound(uidB, nid)
			lidA := linkID(t, e, uidA)

			portA := e.runSingboxClient(sb, obA)
			portB := e.runSingboxClient(sb, obB)
			eventually(t, 20*time.Second, "user A initial download", func() bool {
				return fetchVia(portA, known.URL, len(knownPayload)) == nil
			})
			eventually(t, 20*time.Second, "user B initial download", func() bool {
				return fetchVia(portB, known.URL, len(knownPayload)) == nil
			})

			liveA := hold(t, portA, drip.URL)
			liveB := hold(t, portB, drip.URL)
			eventually(t, 10*time.Second, "both streams active", func() bool {
				return liveA.got.Load() > 0 && liveB.got.Load() > 0
			})

			pid := kernelPID(t, e.paths.Socket)
			if pid <= 0 {
				t.Fatalf("expected running sing-box PID, got %d", pid)
			}
			beforeB := liveB.got.Load()
			prevSucceeded := countEventsByKind(readKVKernelEvents(e), contracts.KernelEventHotUsersSucceeded)

			e.patch(fmt.Sprintf("/api/v1/admin/users/%d/links/%s", uidA, lidA), map[string]any{"enabled": false})
			e.applied("revoke user A link")

			if got := kernelPID(t, e.paths.Socket); got != pid {
				t.Fatalf("sing-box restarted on revoke: pid %d -> %d", pid, got)
			}
			eventually(t, 5*time.Second, "user A stream disconnected", func() bool {
				return liveA.errString() != ""
			})

			// A 的客户端进程不重启：旧会话上的新流或重连都必须被拒。
			for attempt := 1; attempt <= 3; attempt++ {
				if err := fetchVia(portA, known.URL+"/old-client-"+strconv.Itoa(attempt), len(knownPayload)); err == nil {
					t.Fatalf("revoked user A old client request %d unexpectedly succeeded", attempt)
				}
			}

			// 用 A 的旧凭据新起一个客户端，3 次请求全失败。
			freshPortA := e.runSingboxClient(sb, obA)
			for attempt := 1; attempt <= 3; attempt++ {
				if err := fetchVia(freshPortA, known.URL+"/fresh-old-cred-"+strconv.Itoa(attempt), len(knownPayload)); err == nil {
					t.Fatalf("revoked user A fresh client with old credential request %d unexpectedly succeeded", attempt)
				}
			}

			eventually(t, 5*time.Second, "user B stream unaffected", func() bool {
				return liveB.got.Load() > beforeB
			})
			if errStr := liveB.errString(); errStr != "" {
				t.Fatalf("user B stream errored after revoking A: %s", errStr)
			}

			ev := waitNewKVEvent(t, e, contracts.KernelEventHotUsersSucceeded, prevSucceeded)
			disc, ok := ev["disconnects"].(float64)
			if !ok || disc < 1 {
				t.Fatalf("expected hot_users_succeeded disconnects >= 1, got event %v", ev)
			}
		})
	}
}

func TestSingboxHotUsersStatsNoCrossTalk(t *testing.T) {
	for _, proto := range hotUserStatsProtos {
		t.Run(proto.name, func(t *testing.T) {
			e, sb, nid := setupSingboxGate(t, "hot-stats-"+proto.name, proto, "")
			const mib = 1 << 20
			blobs := map[int][]byte{
				1: bytes.Repeat([]byte("1"), 1*mib),
				2: bytes.Repeat([]byte("2"), 2*mib),
				4: bytes.Repeat([]byte("4"), 4*mib),
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mb, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
				if err != nil {
					http.NotFound(w, r)
					return
				}
				data, ok := blobs[mb]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write(data)
			}))
			t.Cleanup(srv.Close)

			uidA := createNodeUser(e, "a@e2e.test", nid)
			uidB := createNodeUser(e, "b@e2e.test", nid)
			uidC := createNodeUser(e, "c@e2e.test", nid)
			e.applied("initial users A, B, C")

			baseA := e.s.Store.Ent.User.GetX(e.ctx, uidA).Used
			baseB := e.s.Store.Ent.User.GetX(e.ctx, uidB).Used
			baseC := e.s.Store.Ent.User.GetX(e.ctx, uidC).Used

			obB := e.subOutbound(uidB, nid)
			obC := e.subOutbound(uidC, nid)
			pid := kernelPID(t, e.paths.Socket)
			if pid <= 0 {
				t.Fatalf("expected running sing-box PID, got %d", pid)
			}

			// 取消 A 授权并新增 D，验证热更新后各用户流量统计不串线。
			e.patch(fmt.Sprintf("/api/v1/admin/users/%d", uidA), map[string]any{
				"all_nodes": false,
				"node_ids":  []int{},
			})
			uidD := createNodeUser(e, "d@e2e.test", nid)
			e.applied("revoke A and add D")

			if got := kernelPID(t, e.paths.Socket); got != pid {
				t.Fatalf("sing-box restarted on revoke A + add D: pid %d -> %d", pid, got)
			}

			portB := e.runSingboxClient(sb, obB)
			portC := e.runSingboxClient(sb, obC)
			portD := e.runSingboxClient(sb, e.subOutbound(uidD, nid))

			eventually(t, 25*time.Second, "B download 2 MiB", func() bool {
				return fetchVia(portB, srv.URL+"/2", 2*mib) == nil
			})
			eventually(t, 25*time.Second, "C download 4 MiB", func() bool {
				return fetchVia(portC, srv.URL+"/4", 4*mib) == nil
			})
			eventually(t, 25*time.Second, "D download 1 MiB", func() bool {
				return fetchVia(portD, srv.URL+"/1", 1*mib) == nil
			})

			eventually(t, 30*time.Second, "traffic metering for B, C, D", func() bool {
				dB := e.s.Store.Ent.User.GetX(e.ctx, uidB).Used - baseB
				dC := e.s.Store.Ent.User.GetX(e.ctx, uidC).Used - baseC
				dD := e.s.Store.Ent.User.GetX(e.ctx, uidD).Used
				return dB >= 2*mib && dC >= 4*mib && dD >= 1*mib
			})
			// 等下一次计量上报完成，确认无延迟串记。
			settled := e.s.Store.Ent.Gate.GetX(e.ctx, e.gateID)
			var lastEpoch string
			var lastSeq int64
			deadline := time.Now().Add(15 * time.Second)
			advanced := false
			for time.Now().Before(deadline) {
				cur := e.s.Store.Ent.Gate.GetX(e.ctx, e.gateID)
				lastEpoch, lastSeq = cur.MeterEpoch, cur.MeterSeq
				if cur.MeterEpoch != settled.MeterEpoch || cur.MeterSeq > settled.MeterSeq {
					advanced = true
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if !advanced {
				t.Fatalf("timed out waiting for next meter report after traffic settled (gate=%d, epoch=%q -> %q, seq=%d -> %d)",
					e.gateID, settled.MeterEpoch, lastEpoch, settled.MeterSeq, lastSeq)
			}

			deltaA := e.s.Store.Ent.User.GetX(e.ctx, uidA).Used - baseA
			deltaB := e.s.Store.Ent.User.GetX(e.ctx, uidB).Used - baseB
			deltaC := e.s.Store.Ent.User.GetX(e.ctx, uidC).Used - baseC
			deltaD := e.s.Store.Ent.User.GetX(e.ctx, uidD).Used

			if deltaB < 2*mib || deltaB >= 3*mib {
				t.Fatalf("user B delta = %d bytes, want in [2, 3) MiB", deltaB)
			}
			if deltaC < 4*mib || deltaC >= 5*mib {
				t.Fatalf("user C delta = %d bytes, want in [4, 5) MiB", deltaC)
			}
			if deltaD < 1*mib || deltaD >= 2*mib {
				t.Fatalf("user D delta = %d bytes, want in [1, 2) MiB", deltaD)
			}
			if deltaA != 0 {
				t.Fatalf("revoked user A delta = %d bytes, want 0", deltaA)
			}
		})
	}
}

func TestSingboxHotUsersUnpatchedFallback(t *testing.T) {
	unpatched := os.Getenv("WEIR_E2E_SINGBOX_UNPATCHED")
	if unpatched == "" {
		t.Fatal("WEIR_E2E_SINGBOX_UNPATCHED not set")
	}
	e, _, nid := setupSingboxGate(t, "hot-unpatched", hotUserProto{name: "ss2022", preset: "ss2022"}, unpatched)
	_ = createNodeUser(e, "a@e2e.test", nid)
	e.applied("initial user on unpatched sing-box")

	pid := kernelPID(t, e.paths.Socket)
	if pid <= 0 {
		t.Fatalf("expected running sing-box PID, got %d", pid)
	}

	_ = createNodeUser(e, "b@e2e.test", nid)
	e.applied("add user on unpatched sing-box")

	newPID := kernelPID(t, e.paths.Socket)
	if newPID <= 0 || newPID == pid {
		t.Fatalf("unpatched sing-box should restart on user add: pid %d -> %d", pid, newPID)
	}

	fb := waitAPIEvent(t, e, contracts.KernelEventHotUsersFallback)
	reason, _ := fb["reason"].(string)
	if !strings.Contains(reason, "unpatched_binary") {
		t.Fatalf("expected hot_users_fallback reason containing unpatched_binary, got %v", fb)
	}
	if n := countEventsByKind(readKVKernelEvents(e), contracts.KernelEventHotUsersSucceeded); n != 0 {
		t.Fatalf("unpatched sing-box recorded %d hot_users_succeeded events in KV", n)
	}
	if n := countEventsByKind(readAPIKernelEvents(e), contracts.KernelEventHotUsersSucceeded); n != 0 {
		t.Fatalf("unpatched sing-box recorded %d hot_users_succeeded events in API", n)
	}
}

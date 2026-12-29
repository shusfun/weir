package center

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGateOriginValidationProbeAndAudit(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://center.example.test")

	var probed []string
	var probeErr error
	s.hooks.probeGateOrigin = func(_ context.Context, origin string) error {
		probed = append(probed, origin)
		return probeErr
	}

	// 初始为空，effective 回落到 center_origin。
	view := mustJSON(t, admin, "GET", "/api/v1/admin/gate-origin", nil, 200)
	if view["gate_origin"] != "" || view["center_origin"] != "https://center.example.test" || view["effective"] != "https://center.example.test" {
		t.Fatalf("initial view = %+v", view)
	}
	if view["center_version"] != buildinfo.Version {
		t.Fatalf("center_version = %v, want %s", view["center_version"], buildinfo.Version)
	}

	// 非法地址：明文 HTTP、回环、带路径。
	for _, bad := range []string{"http://gate.example.test", "https://127.0.0.1:8443", "https://gate.example.test/sub"} {
		res := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": bad}, 422)
		errObj := res["error"].(map[string]any)
		if errObj["code"] != "invalid_gate_origin" {
			t.Fatalf("bad=%q got %+v", bad, res)
		}
	}

	// 等于 center_origin → 422 invalid_gate_origin。
	same := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": "https://center.example.test"}, 422)
	if same["error"].(map[string]any)["code"] != "invalid_gate_origin" {
		t.Fatalf("same origin got %+v", same)
	}

	// /healthz 探测失败 → 422 gate_origin_unreachable 且未保存。
	probeErr = errors.New("connection refused")
	unreach := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": "https://gate.example.test"}, 422)
	errObj := unreach["error"].(map[string]any)
	if errObj["code"] != "gate_origin_unreachable" || !strings.Contains(errObj["detail"].(string), "https://gate.example.test/healthz") {
		t.Fatalf("unreachable got %+v", unreach)
	}
	if got, err := s.gateOriginChecked(t.Context()); err != nil || got != "" {
		t.Fatalf("gate_origin saved despite failed probe: %q err=%v", got, err)
	}

	// 探测通过 → set、change、clear 并记录对应审计。
	probeErr = nil
	setView := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": "https://gate.example.test/"}, 200)
	if setView["gate_origin"] != "https://gate.example.test" || setView["effective"] != "https://gate.example.test" {
		t.Fatalf("set view = %+v", setView)
	}
	chgView := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": "https://gate2.example.test"}, 200)
	if chgView["gate_origin"] != "https://gate2.example.test" || chgView["effective"] != "https://gate2.example.test" {
		t.Fatalf("change view = %+v", chgView)
	}
	clrView := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": ""}, 200)
	if clrView["gate_origin"] != "" || clrView["effective"] != "https://center.example.test" {
		t.Fatalf("clear view = %+v", clrView)
	}
	if len(probed) != 3 {
		t.Fatalf("probed = %v", probed)
	}

	rows := s.Store.Ent.Audit.Query().Where(audit.ActionHasPrefix("center.gate_origin.")).Order(audit.ByID()).AllX(t.Context())
	if len(rows) != 3 || rows[0].Action != "center.gate_origin.set" || rows[1].Action != "center.gate_origin.change" || rows[2].Action != "center.gate_origin.clear" {
		t.Fatalf("unexpected audits: %+v", rows)
	}
}

func TestGateOriginHeartbeatAndViewStates(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://center.example.test")
	s.hooks.probeGateOrigin = func(context.Context, string) error { return nil }

	sendHB := func(g *fakeGate, hb contracts.Heartbeat) contracts.HeartbeatReply {
		t.Helper()
		hb.Protocol = contracts.HeartbeatProtocol
		hb.Full = true
		digest, err := contracts.HeartbeatDigest(hb)
		if err != nil {
			t.Fatal(err)
		}
		hb.Digest = digest
		code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", hb)
		var reply contracts.HeartbeatReply
		if code != 200 || json.Unmarshal(body, &reply) != nil {
			t.Fatalf("heartbeat failed: %d %s", code, body)
		}
		return reply
	}

	gConn := pairFakeGate(t, admin)
	gFailed := pairFakeGate(t, admin)
	gRolled := pairFakeGate(t, admin)
	gOldVer := pairFakeGate(t, admin)
	gLoop := pairFakeGate(t, admin)
	gOffline := pairFakeGate(t, admin)
	gUnknown := pairFakeGate(t, admin)
	_ = gUnknown

	// 未配置 gate_origin 时心跳回复 gate_origin 为空。
	r0 := sendHB(gConn, contracts.Heartbeat{Version: buildinfo.Version, Arch: "amd64", Center: "https://center.example.test"})
	if r0.Center != "https://center.example.test" || r0.GateOrigin != "" {
		t.Fatalf("reply without gate_origin = %+v", r0)
	}

	const gateOrigin = "https://gate.example.test"
	mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": gateOrigin}, 200)

	now := time.Now().UTC()
	r1 := sendHB(gConn, contracts.Heartbeat{Version: buildinfo.Version, Arch: "amd64", Center: gateOrigin})
	if r1.Center != "https://center.example.test" || r1.GateOrigin != gateOrigin {
		t.Fatalf("reply with gate_origin = %+v", r1)
	}
	sendHB(gFailed, contracts.Heartbeat{
		Version: buildinfo.Version, Arch: "amd64", Center: "https://center.example.test",
		CenterSwitch: &contracts.CenterSwitchStatus{Target: gateOrigin, Error: "认证失败：401", At: now},
	})
	sendHB(gRolled, contracts.Heartbeat{
		Version: buildinfo.Version, Arch: "amd64", Center: "https://center.example.test",
		CenterSwitch: &contracts.CenterSwitchStatus{Target: gateOrigin, Error: "切换后心跳连续失败：502", RolledBack: true, At: now},
	})
	sendHB(gOldVer, contracts.Heartbeat{
		Version: "0.0.1-old", Arch: "amd64", Center: "https://center.example.test",
	})
	sendHB(gLoop, contracts.Heartbeat{
		Version: buildinfo.Version, Arch: "amd64", Center: "http://127.0.0.1:22341",
	})
	sendHB(gOffline, contracts.Heartbeat{
		Version: buildinfo.Version, Arch: "amd64", Center: "https://center.example.test",
	})
	stale := now.Add(-2 * time.Minute)
	if err := s.Store.Ent.Gate.UpdateOneID(int(gOffline.id)).SetLastSeenAt(stale).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetGateObservation(t.Context(), int(gOffline.id), store.GateObservation{SeenAt: stale}); err != nil {
		t.Fatal(err)
	}

	view := mustJSON(t, admin, "GET", "/api/v1/admin/gate-origin", nil, 200)
	byID := map[int64]map[string]any{}
	for _, raw := range view["gates"].([]any) {
		m := raw.(map[string]any)
		byID[int64(m["id"].(float64))] = m
	}
	if got := byID[gConn.id]["state"]; got != "connected" {
		t.Fatalf("gConn state = %v, want connected", got)
	}
	if m := byID[gFailed.id]; m["state"] != "switch_failed" || m["error"] != "认证失败：401" || m["target"] != gateOrigin || m["reported_at"] == nil {
		t.Fatalf("gFailed view = %+v", m)
	}
	if m := byID[gRolled.id]; m["state"] != "rolled_back" || m["error"] != "切换后心跳连续失败：502" || m["target"] != gateOrigin || m["reported_at"] == nil {
		t.Fatalf("gRolled view = %+v", m)
	}
	if got := byID[gOldVer.id]["state"]; got != "pending_upgrade" {
		t.Fatalf("gOldVer state = %v, want pending_upgrade", got)
	}
	if got := byID[gLoop.id]["state"]; got != "loopback" {
		t.Fatalf("gLoop state = %v, want loopback", got)
	}
	if got := byID[gOffline.id]["state"]; got != "offline" {
		t.Fatalf("gOffline state = %v, want offline", got)
	}
	if got := byID[gUnknown.id]["state"]; got != "unknown" {
		t.Fatalf("gUnknown state = %v, want unknown", got)
	}

	// GET /center-origin 的 pending_gates 按 gateOriginEffective 比较：已连 gateOrigin 的不应出现，仍连 center 的应出现。
	co := mustJSON(t, admin, "GET", "/api/v1/admin/center-origin", nil, 200)
	pendingIDs := map[int64]bool{}
	for _, raw := range co["pending_gates"].([]any) {
		pendingIDs[int64(raw.(map[string]any)["id"].(float64))] = true
	}
	if pendingIDs[gConn.id] || pendingIDs[gLoop.id] || !pendingIDs[gFailed.id] || !pendingIDs[gOldVer.id] {
		t.Fatalf("pending_gates mismatch: %+v", co["pending_gates"])
	}

	// 心跳不再带 center_switch 时删除 Transient 状态。
	sendHB(gFailed, contracts.Heartbeat{Version: buildinfo.Version, Arch: "amd64", Center: "https://center.example.test"})
	if _, found, err := s.Store.Transient.Get(t.Context(), gateCenterSwitchKeyPrefix+itoa(int(gFailed.id))); err != nil || found {
		t.Fatalf("expected center switch transient deleted, found=%v err=%v", found, err)
	}
}

func TestSSHInstallUsesGateOriginWhenConfigured(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://center.example.test")
	s.hooks.probeGateOrigin = func(context.Context, string) error { return nil }
	mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": "https://gate.example.test"}, 200)

	const password = "vps-root-Pa55"
	f := newFakeSSH(t, s, password, func(cmd string, out ssh.Channel) int {
		m := tokenArg.FindStringSubmatch(cmd)
		if m == nil {
			return 2
		}
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		g := &fakeGate{t: t, c: &testClient{t: t, router: admin.router}, priv: priv}
		w := g.c.do("POST", "/api/v1/agent/pair", contracts.PairRequest{Name: "x", PublicKey: base64.StdEncoding.EncodeToString(pub), Token: m[1]}, nil)
		var res contracts.PairResult
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &res) != nil {
			return 1
		}
		g.id = res.GateID
		g.auth()
		g.sendHeartbeat(contracts.Heartbeat{Version: "test", Hostname: "vps", Arch: "amd64"})
		return 0
	})
	target := map[string]any{"host": "203.0.113.20", "port": 22, "user": "root", "password": password}
	probe := mustJSON(t, admin, "POST", "/api/v1/admin/gates/ssh/probe", target, 200)
	body := map[string]any{"name": "东京-gate", "fingerprint": probe["fingerprint"].(string)}
	for k, v := range target {
		body[k] = v
	}
	res := mustJSON(t, admin, "POST", "/api/v1/admin/gates/ssh/install", body, 202)
	id := res["job"].(map[string]any)["id"].(string)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	j, ok := s.jobs.Wait(ctx, id)
	if !ok || j.Status != jobDone {
		t.Fatalf("install job = %+v ok=%v", j, ok)
	}
	cmd := <-f.cmds
	if !strings.Contains(cmd, "https://gate.example.test/install/gate.sh") || strings.Contains(cmd, "https://center.example.test") {
		t.Fatalf("ssh install cmd did not use gate_origin: %s", cmd)
	}
}

type fakeOriginResolver struct {
	fn func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

func (r fakeOriginResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return r.fn(ctx, network, host)
}

func TestGateOriginProbeDNSAndRedirectSSRF(t *testing.T) {
	for _, privateIP := range []string{"10.0.0.1", "192.168.1.1", "169.254.169.254", "127.0.0.1"} {
		t.Run("dns_to_"+privateIP, func(t *testing.T) {
			res := fakeOriginResolver{fn: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(privateIP)}, nil
			}}
			err := probeGateOriginWith(t.Context(), "https://private.example.test", res, nil)
			if err == nil || !strings.Contains(err.Error(), "public_") {
				t.Fatalf("expected public_* rejection for DNS->%s, got %v", privateIP, err)
			}
		})
	}

	t.Run("dns_rebind_rejected_on_dial", func(t *testing.T) {
		var lookups atomic.Int32
		res := fakeOriginResolver{fn: func(context.Context, string, string) ([]netip.Addr, error) {
			if lookups.Add(1) == 1 {
				return []netip.Addr{netip.MustParseAddr("113.108.0.1")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
		}}
		err := probeGateOriginWith(t.Context(), "https://rebind.example.test", res, nil)
		if err == nil || !strings.Contains(err.Error(), "public_address_private") {
			t.Fatalf("expected public_address_private on DNS rebind, got %v (lookups=%d)", err, lookups.Load())
		}
		if lookups.Load() < 2 {
			t.Fatalf("expected pre-flight and dial-time lookups, got %d", lookups.Load())
		}
	})

	for _, target := range []string{"http://169.254.169.254/latest/meta-data", "https://10.0.0.1/healthz", "https://192.168.1.1/healthz"} {
		t.Run("redirect_to_"+target, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = checkGateOriginRedirect(req, nil)
			if err == nil || !strings.Contains(err.Error(), "public_") {
				t.Fatalf("expected public_* redirect rejection for %s, got %v", target, err)
			}
		})
	}

	t.Run("redirect_to_public_not_followed", func(t *testing.T) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://other.example.test/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkGateOriginRedirect(req, nil); !errors.Is(err, http.ErrUseLastResponse) {
			t.Fatalf("expected ErrUseLastResponse for public redirect, got %v", err)
		}
	})
}

package gate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func newSwitchTestAgent(t *testing.T, initialCenter string, priv ed25519.PrivateKey, srv *httptest.Server, targetAddr string) (*Agent, Paths) {
	t.Helper()
	dir := t.TempDir()
	p := Paths{Config: filepath.Join(dir, "agent.json"), Socket: filepath.Join(dir, "h.sock"), Data: dir}
	cfg := Config{
		Center:     initialCenter,
		GateID:     7,
		PrivateKey: base64.StdEncoding.EncodeToString(priv),
	}
	if err := saveConfig(p.Config, cfg, ""); err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(NewHelper(p).Handler())
	t.Cleanup(hs.Close)

	centerClientFor = func(c Config) (*centerClient, error) {
		cc, err := newCenterClient(c)
		if err != nil {
			return nil, err
		}
		tr := srv.Client().Transport.(*http.Transport).Clone()
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, targetAddr)
		}
		cc.http = &http.Client{Transport: tr, Timeout: 5 * time.Second}
		return cc, nil
	}
	t.Cleanup(func() { centerClientFor = newCenterClient })

	cc, err := newCenterClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if srv != nil && targetAddr != "" {
		tr := srv.Client().Transport.(*http.Transport).Clone()
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, targetAddr)
		}
		cc.http = &http.Client{Transport: tr, Timeout: 5 * time.Second}
	}
	a := &Agent{
		P:      p,
		cfg:    cfg,
		center: cc,
		helper: &helperClient{http: &http.Client{Transport: helperTestTransport{url: hs.URL, base: http.DefaultTransport}}},
	}
	return a, p
}

func hostlessHeartbeatCenter(t *testing.T, pub ed25519.PublicKey, accept *atomic.Bool, onHeartbeat func(contracts.Heartbeat) (contracts.HeartbeatReply, int)) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/challenge":
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": "c-1"})
		case "/api/v1/agent/auth":
			var req struct {
				Signature string `json:"signature"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			sig, _ := base64.StdEncoding.DecodeString(req.Signature)
			if !accept.Load() || !ed25519.Verify(pub, []byte("c-1"), sig) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t-1"})
		case "/api/v1/agent/heartbeat/v2":
			var hb contracts.Heartbeat
			if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reply, code := onHeartbeat(hb)
			if code == 0 {
				code = http.StatusOK
			}
			w.WriteHeader(code)
			if code >= 200 && code < 300 {
				_ = json.NewEncoder(w).Encode(reply)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHeartbeatPrefersGateOriginAndReportsFailureBackoff(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var acceptOld, acceptNew atomic.Bool
	acceptOld.Store(true)

	var mu sync.Mutex
	var received []contracts.Heartbeat
	var gateOrigin string
	var centerReply string

	oldSrv := hostlessHeartbeatCenter(t, pub, &acceptOld, func(hb contracts.Heartbeat) (contracts.HeartbeatReply, int) {
		mu.Lock()
		received = append(received, hb)
		goURL, cURL := gateOrigin, centerReply
		mu.Unlock()
		return contracts.HeartbeatReply{
			HeartbeatProtocol: contracts.HeartbeatProtocol,
			Digest:            hb.Digest,
			Center:            cURL,
			GateOrigin:        goURL,
		}, http.StatusOK
	})
	oldAddr := oldSrv.Listener.Addr().String()
	_, oldPort, _ := net.SplitHostPort(oldAddr)
	oldOrigin := "https://old.example.com:" + oldPort

	newSrv := hostlessHeartbeatCenter(t, pub, &acceptNew, func(hb contracts.Heartbeat) (contracts.HeartbeatReply, int) {
		return contracts.HeartbeatReply{
			HeartbeatProtocol: contracts.HeartbeatProtocol,
			Digest:            hb.Digest,
			Center:            "https://cf.example.com",
			GateOrigin:        "",
		}, http.StatusOK
	})
	newAddr := newSrv.Listener.Addr().String()
	_, newPort, _ := net.SplitHostPort(newAddr)
	newOrigin := "https://gate.example.com:" + newPort

	a, p := newSwitchTestAgent(t, oldOrigin, priv, oldSrv, oldAddr)
	// 让探测客户端连向 newSrv，同时当前 center 仍指向 oldSrv。
	centerClientFor = func(c Config) (*centerClient, error) {
		cc, err := newCenterClient(c)
		if err != nil {
			return nil, err
		}
		tr := newSrv.Client().Transport.(*http.Transport).Clone()
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, newAddr)
		}
		cc.http = &http.Client{Transport: tr, Timeout: 5 * time.Second}
		return cc, nil
	}

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	a.switchNow = func() time.Time { return now }

	mu.Lock()
	centerReply = "https://cf.example.com"
	gateOrigin = newOrigin
	mu.Unlock()

	// 1. 新地址认证失败：保持原地址，下一次心跳携带 center_switch.error，10 分钟内不重试。
	if err := a.heartbeat(t.Context()); err == nil {
		t.Fatal("expected heartbeat switch error when gate_origin auth fails")
	}
	if a.center.origin() != oldOrigin {
		t.Fatalf("origin changed on failed auth: %s", a.center.origin())
	}

	// 即使新地址立刻变为可认证，在 10 分钟退避期内也不重试，并持续在心跳上报 center_switch.error。
	acceptNew.Store(true)
	now = now.Add(2 * time.Minute)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat during backoff failed: %v", err)
	}
	if a.center.origin() != oldOrigin {
		t.Fatalf("origin switched during backoff: %s", a.center.origin())
	}
	mu.Lock()
	last := received[len(received)-1]
	mu.Unlock()
	if last.CenterSwitch == nil || last.CenterSwitch.Target != newOrigin || last.CenterSwitch.RolledBack || !strings.Contains(last.CenterSwitch.Error, "authentication failed") {
		t.Fatalf("expected center_switch.error in heartbeat, got %+v", last.CenterSwitch)
	}

	// 2. 退避期过后认证成功：切到 gate_origin（而不是 Center）。
	now = now.Add(switchRetry)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat after backoff failed: %v", err)
	}
	if a.center.origin() != newOrigin {
		t.Fatalf("origin = %s, want gate_origin %s", a.center.origin(), newOrigin)
	}
	saved, err := LoadConfig(p.Config)
	if err != nil || saved.Center != newOrigin {
		t.Fatalf("persisted center = %q err=%v, want %s", saved.Center, err, newOrigin)
	}
	if st := a.centerSwitchStatus(); st != nil {
		t.Fatalf("expected switchStatus cleared after success, got %+v", st)
	}
}

func TestHeartbeatRollbackAfterConsecutiveFailures(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var accept atomic.Bool
	accept.Store(true)

	var newFail atomic.Bool
	var mu sync.Mutex
	var oldHeartbeats []contracts.Heartbeat
	var targetOrigin string

	srv := hostlessHeartbeatCenter(t, pub, &accept, func(hb contracts.Heartbeat) (contracts.HeartbeatReply, int) {
		if hb.Center == targetOrigin {
			if newFail.Load() {
				return contracts.HeartbeatReply{}, http.StatusBadGateway
			}
			return contracts.HeartbeatReply{
				HeartbeatProtocol: contracts.HeartbeatProtocol,
				Digest:            hb.Digest,
				Center:            "https://cf.example.com",
				GateOrigin:        targetOrigin,
			}, http.StatusOK
		}
		mu.Lock()
		oldHeartbeats = append(oldHeartbeats, hb)
		mu.Unlock()
		return contracts.HeartbeatReply{
			HeartbeatProtocol: contracts.HeartbeatProtocol,
			Digest:            hb.Digest,
			Center:            "https://cf.example.com",
			GateOrigin:        targetOrigin,
		}, http.StatusOK
	})
	addr := srv.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	oldOrigin := "https://old.example.com:" + port
	targetOrigin = "https://gate.example.com:" + port

	a, p := newSwitchTestAgent(t, oldOrigin, priv, srv, addr)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	a.switchNow = func() time.Time { return now }

	// 先成功切到 gate_origin。
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("initial switch heartbeat failed: %v", err)
	}
	if a.center.origin() != targetOrigin {
		t.Fatalf("origin = %s, want %s", a.center.origin(), targetOrigin)
	}

	// 切换后 10 分钟内连续失败 2 次还不回滚。
	newFail.Store(true)
	for i := 0; i < 2; i++ {
		now = now.Add(30 * time.Second)
		if err := a.heartbeat(t.Context()); err == nil {
			t.Fatalf("heartbeat failure %d unexpectedly succeeded", i+1)
		}
		if a.center.origin() != targetOrigin {
			t.Fatalf("rolled back too early after %d failures", i+1)
		}
	}

	// 第 3 次连续失败触发回滚并持久化回原地址。
	now = now.Add(30 * time.Second)
	if err := a.heartbeat(t.Context()); err == nil {
		t.Fatal("heartbeat failure 3 unexpectedly succeeded")
	}
	if a.center.origin() != oldOrigin {
		t.Fatalf("origin after rollback = %s, want %s", a.center.origin(), oldOrigin)
	}
	saved, err := LoadConfig(p.Config)
	if err != nil || saved.Center != oldOrigin {
		t.Fatalf("persisted center after rollback = %q err=%v, want %s", saved.Center, err, oldOrigin)
	}

	// 回到原地址后的心跳带 rolled_back:true，且同一目标 10 分钟内不再尝试切换。
	now = now.Add(30 * time.Second)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat on old origin after rollback failed: %v", err)
	}
	if a.center.origin() != oldOrigin {
		t.Fatalf("retried rolled-back target within backoff: %s", a.center.origin())
	}
	mu.Lock()
	last := oldHeartbeats[len(oldHeartbeats)-1]
	mu.Unlock()
	if last.CenterSwitch == nil || !last.CenterSwitch.RolledBack || last.CenterSwitch.Target != targetOrigin || !strings.Contains(last.CenterSwitch.Error, "切换后心跳连续失败：") {
		t.Fatalf("expected rolled_back status in heartbeat, got %+v", last.CenterSwitch)
	}

	// 超过 10 分钟回滚窗口后，即使新地址连续 3 次心跳失败也不再回滚。
	now = now.Add(switchRetry)
	newFail.Store(false)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("re-switch after backoff failed: %v", err)
	}
	if a.center.origin() != targetOrigin {
		t.Fatalf("origin = %s, want %s", a.center.origin(), targetOrigin)
	}
	now = now.Add(switchRollbackWindow + time.Second)
	newFail.Store(true)
	for i := 0; i < 3; i++ {
		if err := a.heartbeat(t.Context()); err == nil {
			t.Fatalf("post-window failure %d unexpectedly succeeded", i+1)
		}
	}
	if a.center.origin() != targetOrigin {
		t.Fatalf("rolled back outside 10m window: %s", a.center.origin())
	}
}

func TestHeartbeatFollowsCenterWhenGateOriginEmptyAndSkipsLoopback(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var accept atomic.Bool
	accept.Store(true)

	var targetCenter string
	srv := hostlessHeartbeatCenter(t, pub, &accept, func(hb contracts.Heartbeat) (contracts.HeartbeatReply, int) {
		return contracts.HeartbeatReply{
			HeartbeatProtocol: contracts.HeartbeatProtocol,
			Digest:            hb.Digest,
			Center:            targetCenter,
		}, http.StatusOK
	})
	addr := srv.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	oldOrigin := "https://old.example.com:" + port
	targetCenter = "https://new-center.example.com:" + port

	// gate_origin 为空 → 沿用 Center 切换。
	a, _ := newSwitchTestAgent(t, oldOrigin, priv, srv, addr)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat failed: %v", err)
	}
	if a.center.origin() != targetCenter {
		t.Fatalf("origin = %s, want %s", a.center.origin(), targetCenter)
	}

	// 回环连接不跟随切换（即使回复带 gate_origin）。
	loopSrv := hostlessHeartbeatCenter(t, pub, &accept, func(hb contracts.Heartbeat) (contracts.HeartbeatReply, int) {
		return contracts.HeartbeatReply{
			HeartbeatProtocol: contracts.HeartbeatProtocol,
			Digest:            hb.Digest,
			Center:            "https://cf.example.com",
			GateOrigin:        "https://gate.example.com",
		}, http.StatusOK
	})
	loopAgent, _ := newSwitchTestAgent(t, loopSrv.URL, priv, loopSrv, loopSrv.Listener.Addr().String())
	if err := loopAgent.heartbeat(t.Context()); err != nil {
		t.Fatalf("loopback heartbeat failed: %v", err)
	}
	if loopAgent.center.origin() != loopSrv.URL {
		t.Fatalf("loopback origin switched to %s", loopAgent.center.origin())
	}
}

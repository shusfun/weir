package gate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// 自更新失败的原因随心跳上报给中心（VPS 卡片上显示），不只留在这台 VPS 的日志里；更新成功或同版本时清空。
func TestSelfUpdateFailureIsReportedInHeartbeat(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var mu sync.Mutex
	var beats []contracts.Heartbeat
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
			if !ed25519.Verify(pub, []byte("c-1"), sig) {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t-1"})
		case "/api/v1/agent/heartbeat/v2":
			var hb contracts.Heartbeat
			_ = json.NewDecoder(r.Body).Decode(&hb)
			mu.Lock()
			beats = append(beats, hb)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(contracts.HeartbeatReply{HeartbeatProtocol: contracts.HeartbeatProtocol})
		default:
			// 中心没有这个平台的程序
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)

	// 套接字路径不能太长（macOS 上限约 104 字节）：不用 t.TempDir()
	dir, _ := os.MkdirTemp("", "gsu")
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := Paths{Config: filepath.Join(dir, "agent.json"), Socket: filepath.Join(dir, "h.sock"), Data: dir}
	cfg := Config{Center: srv.URL, GateID: 7, PrivateKey: base64.StdEncoding.EncodeToString(priv)}
	l, err := net.Listen("unix", p.Socket)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: NewHelper(p).Handler()}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { hs.Close() })
	cc, err := newCenterClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cc.http, cc.long = srv.Client(), srv.Client()
	a := &Agent{P: p, cfg: cfg, center: cc, helper: newHelperClient(p.Socket), pids: map[string]int{}}

	last := func() contracts.Heartbeat {
		t.Helper()
		if err := a.heartbeat(t.Context()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return beats[len(beats)-1]
	}
	if hb := last(); hb.SelfUpdate != nil {
		t.Fatalf("no update attempted yet: %+v", hb.SelfUpdate)
	}
	if a.selfUpdate(t.Context(), contracts.ReleaseTarget{Version: "9.9.9"}) == nil {
		t.Fatal("self update must fail when the center has no release")
	}
	hb := last()
	if hb.SelfUpdate == nil || hb.SelfUpdate.Version != "9.9.9" || !strings.Contains(hb.SelfUpdate.Error, "下载") || hb.SelfUpdate.At.IsZero() {
		t.Fatalf("self update failure not reported: %+v", hb.SelfUpdate)
	}
	a.setUpdateStatus(nil)
	if hb := last(); hb.SelfUpdate != nil {
		t.Fatalf("cleared failure still reported: %+v", hb.SelfUpdate)
	}
}

func TestRolloutRevisionBypassesAutoCooldown(t *testing.T) {
	dir, _ := os.MkdirTemp("", "gsu-cd")
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := Paths{Config: filepath.Join(dir, "agent.json"), Socket: filepath.Join(dir, "h.sock"), Data: dir}
	a := &Agent{P: p, pids: map[string]int{}}
	a.up.failedAt = time.Now()
	a.up.failedRolloutRev = 3

	// 普通自动跟随（RolloutRevision=0）或同一失败批次修订号，仍在 10 分钟冷却内静默跳过。
	if run, err := a.startUpdate(t.Context(), contracts.ReleaseTarget{Version: "0.2.0"}, false); err != nil || run != nil {
		t.Fatalf("auto mode during cooldown = (%v, %v), want (nil, nil)", run, err)
	}
	if run, err := a.startUpdate(t.Context(), contracts.ReleaseTarget{Version: "0.2.0", RolloutRevision: 3}, false); err != nil || run != nil {
		t.Fatalf("same failed rollout rev during cooldown = (%v, %v), want (nil, nil)", run, err)
	}
	// resume 递增了 RolloutRevision，应立即解除冷却启动新任务。
	run, err := a.startUpdate(t.Context(), contracts.ReleaseTarget{Version: "invalid!", RolloutRevision: 4}, false)
	if err != nil || run == nil {
		t.Fatalf("new rollout rev must bypass cooldown: run=%v err=%v", run, err)
	}
	<-run.done
	if a.up.failedRolloutRev != 4 {
		t.Fatalf("failedRolloutRev = %d, want 4", a.up.failedRolloutRev)
	}
}

func TestSelfUpdateRejectsMissingCenterSHA256WithoutRequestingCenter(t *testing.T) {
	payload := []byte("weir-center-release")
	var releaseHits atomic.Int32
	a := testAgent(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/agent/release/") {
			releaseHits.Add(1)
			w.Header().Set("X-Release-SHA256", sumOf(payload))
			_, _ = w.Write(payload)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	err := a.selfUpdate(t.Context(), contracts.ReleaseTarget{Version: "0.2.0"})
	if err == nil || !strings.Contains(err.Error(), "center_sha256") {
		t.Fatalf("expected center_sha256 error, got %v", err)
	}
	if releaseHits.Load() != 0 {
		t.Fatalf("expected 0 hits to /agent/release/ when center_sha256 missing, got %d", releaseHits.Load())
	}
}

func TestHelperClientReleaseFileStreamsBinary(t *testing.T) {
	dir, err := os.MkdirTemp("", "gsu-rel")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	payload := bytes.Repeat([]byte("streamed-weir-binary-"), 128)
	wantSum := sumOf(payload)
	binPath := filepath.Join(dir, "weir.bin")
	if err := os.WriteFile(binPath, payload, 0o755); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(dir, "h.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var gotVersion, gotSHA string
	var gotCL int64
	var gotBody []byte
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/release" && r.Method == http.MethodPost {
			gotVersion = r.Header.Get("X-Version")
			gotSHA = r.Header.Get("X-SHA256")
			gotCL = r.ContentLength
			gotBody, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { hs.Close() })

	hc := newHelperClient(sock)
	if err := hc.ReleaseFile(t.Context(), "1.2.3", wantSum, binPath); err != nil {
		t.Fatalf("ReleaseFile = %v", err)
	}
	if gotVersion != "1.2.3" || gotSHA != wantSum || gotCL != int64(len(payload)) || !bytes.Equal(gotBody, payload) {
		t.Fatalf("streamed request mismatch: ver=%q sha=%q cl=%d bodyLen=%d", gotVersion, gotSHA, gotCL, len(gotBody))
	}
	emptyPath := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := hc.ReleaseFile(t.Context(), "1.2.3", wantSum, emptyPath); err == nil {
		t.Fatal("expected empty release binary error")
	}
}

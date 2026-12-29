package gate

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/packages/contracts"
)

const testSingboxSecret = "0123456789abcdef0123456789abcdef"

var (
	fakeSingboxOnce  sync.Once
	fakeSingboxBytes []byte
	fakeSingboxErr   error
)

// buildFakeSingboxBin compiles a tiny stand-alone binary once per test process
// so Helper.Apply can exercise real Supervisor.Test / Supervisor.Start paths on
// both Windows and Linux without touching real proxy kernels.
func buildFakeSingboxBin(t *testing.T, dst string) {
	t.Helper()
	fakeSingboxOnce.Do(func() {
		dir, err := os.MkdirTemp("", "weir-fake-singbox-*")
		if err != nil {
			fakeSingboxErr = err
			return
		}
		defer os.RemoveAll(dir)
		srcPath := filepath.Join(dir, "main.go")
		binPath := filepath.Join(dir, "fake-singbox")
		src := `package main
import (
	"fmt"
	"os"
	"time"
)
func main() {
	if len(os.Args) > 1 && os.Args[1] == "check" {
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "run" {
		if os.Getenv("WEIR_FAKE_SB_FAIL_RUN") == "1" {
			fmt.Fprintln(os.Stderr, "simulated start failure")
			os.Exit(1)
		}
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(0)
}
`
		if err := os.WriteFile(srcPath, []byte(src), 0600); err != nil {
			fakeSingboxErr = err
			return
		}
		cmd := exec.Command("go", "build", "-o", binPath, srcPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			fakeSingboxErr = err
			t.Logf("fake sing-box build output: %s", out)
			return
		}
		fakeSingboxBytes, fakeSingboxErr = os.ReadFile(binPath)
	})
	if fakeSingboxErr != nil {
		t.Fatalf("build fake sing-box: %v", fakeSingboxErr)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		t.Fatalf("mkdir kernels dir: %v", err)
	}
	if err := os.WriteFile(dst, fakeSingboxBytes, 0755); err != nil {
		t.Fatalf("write fake sing-box: %v", err)
	}
}

func newSingboxHotTestHelper(t *testing.T, initialCfg []byte) (*Helper, Paths) {
	t.Helper()
	p := newTestHelperPaths(t)
	if err := os.MkdirAll(p.CoresDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.KernelsDir, 0750); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(p.KernelsDir, "sing-box-1.14.11")
	buildFakeSingboxBin(t, binPath)
	if err := os.WriteFile(filepath.Join(p.KernelsDir, "sing-box.version"), []byte("1.14.11"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.CoresDir, "sing-box.json"), initialCfg, 0640); err != nil {
		t.Fatal(err)
	}
	h := NewHelper(p)
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) {
		return nil, map[int][]int{}
	}
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	if err := h.Sup.SetArgs("sing-box", kernelconf.KernelArgs{
		Run:   []string{"run", "-c", "{config}"},
		Check: []string{"check", "-c", "{config}"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.Sup.Start("sing-box"); err != nil {
		t.Fatalf("start fake sing-box: %v", err)
	}
	t.Cleanup(func() {
		h.Sup.Stop("sing-box")
	})
	return h, p
}

func parseTestServerPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse httptest URL: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse httptest port: %v", err)
	}
	return port
}

func singboxArgs() map[string]kernelconf.KernelArgs {
	return map[string]kernelconf.KernelArgs{
		"sing-box": {
			Run:   []string{"run", "-c", "{config}"},
			Check: []string{"check", "-c", "{config}"},
		},
	}
}

func eventKinds(events []contracts.KernelEvent) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Kind)
	}
	return out
}

func TestSingboxHotUsersSuccessWithPairedShadowTLSAndRevoke(t *testing.T) {
	oldCfg := []byte(`{
  "inbounds": [
    {
      "type": "vless",
      "tag": "vl-1",
      "listen": "0.0.0.0",
      "listen_port": 14443,
      "transport": {"type": "ws", "path": "/w"},
      "users": [
        {"name": "u-keep", "uuid": "11111111-1111-4111-8111-111111111111"},
        {"name": "u-revoked", "uuid": "22222222-2222-4222-8222-222222222222"},
        {"name": "u-quiet-del", "uuid": "33333333-3333-4333-8333-333333333333"}
      ]
    },
    {
      "type": "shadowtls",
      "tag": "st-1",
      "listen": "0.0.0.0",
      "listen_port": 14444,
      "version": 3,
      "detour": "st-1-ss",
      "users": [
        {"name": "u-keep", "password": "pw1"},
        {"name": "u-revoked", "password": "pw2"}
      ]
    },
    {
      "type": "shadowsocks",
      "tag": "st-1-ss",
      "listen": "127.0.0.1",
      "listen_port": 0,
      "network": "tcp",
      "method": "2022-blake3-aes-128-gcm",
      "password": "server-key",
      "users": [
        {"name": "u-keep", "password": "pw1"},
        {"name": "u-revoked", "password": "pw2"}
      ]
    }
  ],
  "experimental": {
    "v2ray_api": {
      "listen": "127.0.0.1:10085",
      "stats": {"enabled": true, "users": ["u-keep", "u-revoked", "u-quiet-del"]}
    }
  }
}`)
	newCfg := []byte(`{
  "inbounds": [
    {
      "type": "vless",
      "tag": "vl-1",
      "listen": "0.0.0.0",
      "listen_port": 14443,
      "transport": {"type": "ws", "path": "/w"},
      "users": [
        {"name": "u-keep", "uuid": "11111111-1111-4111-8111-111111111111"},
        {"name": "u-added", "uuid": "44444444-4444-4444-8444-444444444444"}
      ]
    },
    {
      "type": "shadowtls",
      "tag": "st-1",
      "listen": "0.0.0.0",
      "listen_port": 14444,
      "version": 3,
      "detour": "st-1-ss",
      "users": [
        {"name": "u-keep", "password": "pw1"},
        {"name": "u-added", "password": "pw4"}
      ]
    },
    {
      "type": "shadowsocks",
      "tag": "st-1-ss",
      "listen": "127.0.0.1",
      "listen_port": 0,
      "network": "tcp",
      "method": "2022-blake3-aes-128-gcm",
      "password": "server-key",
      "users": [
        {"name": "u-keep", "password": "pw1"},
        {"name": "u-added", "password": "pw4"}
      ]
    }
  ],
  "experimental": {
    "v2ray_api": {
      "listen": "127.0.0.1:10085",
      "stats": {"enabled": true, "users": ["u-keep", "u-added"]}
    }
  }
}`)

	type capturedPUT struct {
		path string
		auth string
		body map[string]any
	}
	var mu sync.Mutex
	var versionHits int
	var puts []capturedPUT
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testSingboxSecret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/version" {
			mu.Lock()
			versionHits++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","premium":true,"meta":true,"weir_hot_users":1}`))
			return
		}
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/weir/inbounds/") && strings.HasSuffix(r.URL.Path, "/users") {
			raw, _ := io.ReadAll(r.Body)
			var parsed map[string]any
			_ = json.Unmarshal(raw, &parsed)
			mu.Lock()
			puts = append(puts, capturedPUT{path: r.URL.Path, auth: r.Header.Get("Authorization"), body: parsed})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(r.URL.Path, "/st-1/") {
				_, _ = w.Write([]byte(`{"ok":true,"results":[{"name":"u-revoked","closed_connections":2,"closed_sessions":1}]}`))
			} else {
				_, _ = w.Write([]byte(`{"ok":true,"results":[{"name":"u-revoked","closed_connections":3,"closed_sessions":0}]}`))
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	h, p := newSingboxHotTestHelper(t, oldCfg)
	beforePID := h.Sup.Running()["sing-box"]
	if beforePID <= 0 {
		t.Fatal("expected running fake sing-box pid")
	}

	req := ApplyRequest{
		Kernels:      map[string]string{"sing-box": "1.14.11"},
		Configs:      map[string][]byte{"sing-box": newCfg},
		Args:         singboxArgs(),
		HotUsers:     map[string]bool{"sing-box": true},
		Observers:    map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
		RevokedUsers: map[string][]string{"sing-box": {"u-revoked"}},
		Revision:     42,
		TraceID:      "trace-42",
	}
	res := h.Apply(t.Context(), req)
	if !res.OK {
		t.Fatalf("Apply failed: %+v", res)
	}
	if res.Mode != contracts.ApplyHotUsers {
		t.Fatalf("Mode = %q, want %q", res.Mode, contracts.ApplyHotUsers)
	}
	if gotPID := h.Sup.Running()["sing-box"]; gotPID != beforePID {
		t.Fatalf("sing-box restarted: before=%d after=%d", beforePID, gotPID)
	}
	if res.Disconnects["sing-box"] == nil || *res.Disconnects["sing-box"] != 6 {
		t.Fatalf("Disconnects = %v, want 6", res.Disconnects["sing-box"])
	}
	if got := eventKinds(res.Events); !reflect.DeepEqual(got, []string{contracts.KernelEventHotUsersAttempted, contracts.KernelEventHotUsersSucceeded}) {
		t.Fatalf("events = %v", got)
	}
	for _, ev := range res.Events {
		if ev.Revision != 42 || ev.TraceID != "trace-42" {
			t.Fatalf("unexpected event metadata: %+v", ev)
		}
	}
	if onDisk, err := os.ReadFile(filepath.Join(p.CoresDir, "sing-box.json")); err != nil || string(onDisk) != string(newCfg) {
		t.Fatalf("config file not updated atomically: err=%v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if versionHits != 1 {
		t.Fatalf("versionHits = %d, want 1", versionHits)
	}
	if len(puts) != 2 {
		t.Fatalf("puts = %d, want 2", len(puts))
	}
	// Sorted by tag: st-1 then vl-1
	if puts[0].path != "/weir/inbounds/st-1/users" || puts[1].path != "/weir/inbounds/vl-1/users" {
		t.Fatalf("unexpected put paths: %+v", puts)
	}
	for _, put := range puts {
		rawStats, _ := json.Marshal(put.body["stats_users"])
		if string(rawStats) != `["u-keep","u-added"]` {
			t.Fatalf("put %s stats_users = %s", put.path, rawStats)
		}
		rawRevoke, _ := json.Marshal(put.body["revoke"])
		if string(rawRevoke) != `["u-revoked"]` {
			t.Fatalf("put %s revoke = %s, want only u-revoked", put.path, rawRevoke)
		}
	}
	paired, ok := puts[0].body["paired"].(map[string]any)
	if !ok || paired["tag"] != "st-1-ss" {
		t.Fatalf("shadowtls paired missing or wrong: %+v", puts[0].body["paired"])
	}
	if _, hasPaired := puts[1].body["paired"]; hasPaired {
		t.Fatalf("vless should not have paired: %+v", puts[1].body)
	}
}

func TestSingboxHotUsersMissingDisconnectFieldIsNil(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"results":[{"name":"u1","closed_connections":2}]}`))
	}))
	defer srv.Close()

	h, _ := newSingboxHotTestHelper(t, oldCfg)
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:   map[string]string{"sing-box": "1.14.11"},
		Configs:   map[string][]byte{"sing-box": newCfg},
		Args:      singboxArgs(),
		HotUsers:  map[string]bool{"sing-box": true},
		Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
		Revision:  3,
	})
	if !res.OK || res.Mode != contracts.ApplyHotUsers {
		t.Fatalf("Apply = %+v", res)
	}
	if got, exists := res.Disconnects["sing-box"]; !exists || got != nil {
		t.Fatalf("expected nil disconnects when closed_sessions omitted, got %v (exists=%v)", got, exists)
	}
}

func TestSingboxHotUsersEmptyStatsUsersNotOmitted(t *testing.T) {
	oldCfg := []byte(`{
  "inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}],
  "experimental":{"v2ray_api":{"listen":"127.0.0.1:10085","stats":{"enabled":true,"users":["u1"]}}}
}`)
	newCfg := []byte(`{
  "inbounds":[{"type":"vless","tag":"vl-1","users":[]}],
  "experimental":{"v2ray_api":{"listen":"127.0.0.1:10085","stats":{"enabled":true,"users":[]}}}
}`)
	var rawBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
			return
		}
		rawBody, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"ok":true,"results":[]}`))
	}))
	defer srv.Close()

	h, _ := newSingboxHotTestHelper(t, oldCfg)
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:   map[string]string{"sing-box": "1.14.11"},
		Configs:   map[string][]byte{"sing-box": newCfg},
		Args:      singboxArgs(),
		HotUsers:  map[string]bool{"sing-box": true},
		Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
	})
	if !res.OK || res.Mode != contracts.ApplyHotUsers {
		t.Fatalf("Apply = %+v", res)
	}
	if !strings.Contains(string(rawBody), `"stats_users":[]`) {
		t.Fatalf("expected empty stats_users array to be sent, got %s", rawBody)
	}
}

func TestSingboxHotUsersUnpatchedVersionFallsBackWithoutPUT(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"},{"name":"u2","uuid":"2"}]}]}`)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"missing", `{"version":"sing-box 1.14.11","premium":true}`},
		{"zero", `{"version":"sing-box 1.14.11","weir_hot_users":0}`},
		{"string", `{"version":"sing-box 1.14.11","weir_hot_users":"1"}`},
		{"float", `{"version":"sing-box 1.14.11","weir_hot_users":1.5}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var putHits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					putHits.Add(1)
					http.Error(w, "should not be called", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			h, _ := newSingboxHotTestHelper(t, oldCfg)
			beforePID := h.Sup.Running()["sing-box"]
			res := h.Apply(t.Context(), ApplyRequest{
				Kernels:   map[string]string{"sing-box": "1.14.11"},
				Configs:   map[string][]byte{"sing-box": newCfg},
				Args:      singboxArgs(),
				HotUsers:  map[string]bool{"sing-box": true},
				Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
				Revision:  9,
				TraceID:   "trace-unpatched",
			})
			if putHits.Load() != 0 {
				t.Fatalf("PUT must not be called when /version lacks valid weir_hot_users, got %d", putHits.Load())
			}
			if res.Mode == contracts.ApplyHotUsers {
				t.Fatalf("expected restart fallback, got Mode=%q", res.Mode)
			}
			if got := eventKinds(res.Events); !slices.Contains(got, contracts.KernelEventHotUsersFallback) {
				t.Fatalf("expected hot_users_fallback event, got %v", got)
			}
			found := false
			for _, ev := range res.Events {
				if ev.Kind == contracts.KernelEventHotUsersFallback && strings.Contains(ev.Reason, "unpatched") && ev.Revision == 9 && ev.TraceID == "trace-unpatched" {
					found = true
				}
			}
			if !found {
				t.Fatalf("fallback event missing unpatched reason or metadata: %+v", res.Events)
			}
			if h.Sup.Running()["sing-box"] == beforePID {
				t.Fatalf("expected sing-box restart on fallback, PID stayed %d", beforePID)
			}
		})
	}
}

func TestSingboxHotUsersPutFailureFallsBackAndFailsApplyOnUnhealthyRestart(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false,"stage":"close","error":"session close failed"}`))
	}))
	defer srv.Close()

	h, _ := newSingboxHotTestHelper(t, oldCfg)
	// Point HealthPorts to a closed port so fallback restart fails health check quickly
	// (no real sing-box binary is listening).
	closedPort := reserveFreeTCPPort(t)
	t.Setenv("WEIR_FAKE_SB_FAIL_RUN", "1")
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:     map[string]string{"sing-box": "1.14.11"},
		Configs:     map[string][]byte{"sing-box": newCfg},
		HealthPorts: map[string][]int{"sing-box": {closedPort}},
		Args:        singboxArgs(),
		HotUsers:    map[string]bool{"sing-box": true},
		Observers:   map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
		Revision:    15,
		TraceID:     "trace-put-500",
	})
	if res.OK {
		t.Fatalf("expected Apply OK=false when fallback restart health check fails, got %+v", res)
	}
	if res.Mode == contracts.ApplyHotUsers {
		t.Fatalf("PUT failure must never return Mode=hot_users: %+v", res)
	}
	got := eventKinds(res.Events)
	wantPrefix := []string{
		contracts.KernelEventHotUsersAttempted,
		contracts.KernelEventHotUsersFailed,
		contracts.KernelEventHotUsersFallback,
	}
	if len(got) < len(wantPrefix) || !reflect.DeepEqual(got[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("events = %v, want prefix %v", got, wantPrefix)
	}
	failed := res.Events[1]
	for _, needle := range []string{"vl-1", "500", "close", "session close failed"} {
		if !strings.Contains(failed.Reason, needle) {
			t.Fatalf("failed reason %q missing %q", failed.Reason, needle)
		}
	}
}

func TestSingboxHotUsersProbeCacheInvalidatesOnPIDChange(t *testing.T) {
	var hits atomic.Int32
	var supported atomic.Bool
	supported.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if supported.Load() {
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11"}`))
	}))
	defer srv.Close()

	h := NewHelper(newTestHelperPaths(t))
	obs := contracts.ConnectionObserver{Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}

	if ok, why := h.probeSingboxHotUsers(t.Context(), obs, 1001); !ok || why != "" {
		t.Fatalf("first probe = (%v, %q)", ok, why)
	}
	if ok, why := h.probeSingboxHotUsers(t.Context(), obs, 1001); !ok || why != "" {
		t.Fatalf("cached probe = (%v, %q)", ok, why)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cache hit for same PID, hits=%d", hits.Load())
	}

	supported.Store(false)
	if ok, why := h.probeSingboxHotUsers(t.Context(), obs, 1002); ok || !strings.Contains(why, "unpatched") {
		t.Fatalf("probe after PID change = (%v, %q), want unpatched", ok, why)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected re-probe after PID change, hits=%d", hits.Load())
	}
}

func TestSingboxHotUsersObserverMissingAndDeltaFallback(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected call", http.StatusInternalServerError)
	}))
	defer srv.Close()

	t.Run("observer_missing", func(t *testing.T) {
		h, _ := newSingboxHotTestHelper(t, oldCfg)
		res := h.Apply(t.Context(), ApplyRequest{
			Kernels:  map[string]string{"sing-box": "1.14.11"},
			Configs:  map[string][]byte{"sing-box": newCfg},
			Args:     singboxArgs(),
			HotUsers: map[string]bool{"sing-box": true},
			Revision: 5,
		})
		if res.Mode == contracts.ApplyHotUsers {
			t.Fatalf("expected fallback, got %q", res.Mode)
		}
		found := false
		for _, ev := range res.Events {
			if ev.Kind == contracts.KernelEventHotUsersFallback && ev.Reason == "observer_missing" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected observer_missing fallback event, got %+v", res.Events)
		}
	})

	t.Run("delta_reason_no_put", func(t *testing.T) {
		// shadowtls new users empty triggers non-empty reason in singboxUserDelta
		stOld := []byte(`{"inbounds":[{"type":"shadowtls","tag":"st-1","version":3,"users":[{"name":"u1","password":"p1"}]}]}`)
		stNew := []byte(`{"inbounds":[{"type":"shadowtls","tag":"st-1","version":3,"users":[]}]}`)
		h, _ := newSingboxHotTestHelper(t, stOld)
		res := h.Apply(t.Context(), ApplyRequest{
			Kernels:   map[string]string{"sing-box": "1.14.11"},
			Configs:   map[string][]byte{"sing-box": stNew},
			Args:      singboxArgs(),
			HotUsers:  map[string]bool{"sing-box": true},
			Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
			Revision:  6,
		})
		if hits.Load() != 0 {
			t.Fatalf("must not probe or PUT when singboxUserDelta rejects hot update, hits=%d", hits.Load())
		}
		if got := eventKinds(res.Events); !slices.Contains(got, contracts.KernelEventHotUsersFallback) {
			t.Fatalf("expected hot_users_fallback event, got %v", got)
		}
	})

	t.Run("non_user_change_no_hot_event", func(t *testing.T) {
		portOld := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","listen_port":14443,"users":[{"name":"u1","uuid":"1"}]}]}`)
		portNew := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","listen_port":14444,"users":[{"name":"u1","uuid":"1"}]}]}`)
		h, _ := newSingboxHotTestHelper(t, portOld)
		res := h.Apply(t.Context(), ApplyRequest{
			Kernels:   map[string]string{"sing-box": "1.14.11"},
			Configs:   map[string][]byte{"sing-box": portNew},
			Args:      singboxArgs(),
			HotUsers:  map[string]bool{"sing-box": true},
			Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
			Revision:  7,
		})
		for _, ev := range res.Events {
			if strings.HasPrefix(ev.Kind, "hot_users_") {
				t.Fatalf("non-user change must not emit hot_users event: %+v", res.Events)
			}
		}
	})
}

func TestSingboxHotUsersUnchangedWritesConfigWithoutRestart(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte("{\n  \"inbounds\": [{\"type\":\"vless\",\"tag\":\"vl-1\",\"users\":[{\"name\":\"u1\",\"uuid\":\"1\"}]}]\n}")
	h, p := newSingboxHotTestHelper(t, oldCfg)
	beforePID := h.Sup.Running()["sing-box"]
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:  map[string]string{"sing-box": "1.14.11"},
		Configs:  map[string][]byte{"sing-box": newCfg},
		Args:     singboxArgs(),
		HotUsers: map[string]bool{"sing-box": true},
	})
	if !res.OK || res.Mode != contracts.ApplyUnchanged {
		t.Fatalf("Apply = %+v, want unchanged OK", res)
	}
	if h.Sup.Running()["sing-box"] != beforePID {
		t.Fatalf("unexpected restart on unchanged user delta")
	}
	if got, err := os.ReadFile(filepath.Join(p.CoresDir, "sing-box.json")); err != nil || string(got) != string(newCfg) {
		t.Fatalf("expected config file written back, err=%v", err)
	}
	if len(res.Events) != 0 {
		t.Fatalf("expected no hot_users events on unchanged delta, got %+v", res.Events)
	}
}

func TestNoteKernelTruncatesLongUTF8Reason(t *testing.T) {
	h := NewHelper(newTestHelperPaths(t))
	long := strings.Repeat("错", 100) // 300 bytes
	h.noteKernel("sing-box", contracts.KernelEventHotUsersFailed, 1, "t1", long, nil, nil)
	events := h.takeKernelEvents()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if len(events[0].Reason) > 200 || !utf8.ValidString(events[0].Reason) {
		t.Fatalf("reason invalid or too long: bytes=%d valid=%v", len(events[0].Reason), utf8.ValidString(events[0].Reason))
	}
}

func TestForceRestartSingboxHotUsersVsXray(t *testing.T) {
	hotDriver := "kernel: sing-box\nname: sb-hot\nmin_version: 1.12.0\nprotocols: [vless]\nfeatures: [handler_users]\nrun: [run, -c, \"{config}\"]\ncheck: [check, -c, \"{config}\"]\ntemplates:\n  root: {}\n"
	coldDriver := "kernel: sing-box\nname: sb-cold\nmin_version: 1.12.0\nprotocols: [vless]\nfeatures: [native-connections]\nrun: [run, -c, \"{config}\"]\ncheck: [check, -c, \"{config}\"]\ntemplates:\n  root: {}\n"
	xrayDriver := "kernel: xray\nname: xr-hot\nmin_version: 1.8.0\nprotocols: [vless]\nfeatures: [handler_users]\nrun: [run, -config, \"{config}\"]\ncheck: [run, -test, -config, \"{config}\"]\ntemplates:\n  root: {}\n"

	past := time.Now().Add(-time.Minute)
	basePrev := contracts.GateConfig{
		Inbounds: []contracts.Inbound{
			{ID: 1, Kernel: "sing-box", Protocol: "vless", Tag: "sb-in", Port: 10001},
			{ID: 2, Kernel: "xray", Protocol: "vless", Tag: "xr-in", Port: 10002},
		},
		Credentials: []contracts.Credential{
			{ID: 1, InboundID: 1, StatsKey: "sb-revoke", UserKey: "u1", UUID: "uuid-1"},
			{ID: 2, InboundID: 1, StatsKey: "sb-expire", UserKey: "u2", UUID: "uuid-2"},
			{ID: 3, InboundID: 1, StatsKey: "sb-exhaust", UserKey: "u3", UUID: "uuid-3"},
			{ID: 4, InboundID: 1, StatsKey: "sb-remove", UserKey: "u4", UUID: "uuid-4"},
			{ID: 5, InboundID: 1, StatsKey: "sb-rotate", UserKey: "u5", UUID: "uuid-5", Password: "old"},
			{ID: 6, InboundID: 2, StatsKey: "xr-revoke", UserKey: "u6", UUID: "uuid-6"},
			{ID: 7, InboundID: 2, StatsKey: "xr-remove", UserKey: "u7", UUID: "uuid-7"},
		},
	}

	t.Run("singbox_hot_marks_revoked_without_restart", func(t *testing.T) {
		prev := basePrev
		a := &Agent{st: State{Config: &prev}}
		next := contracts.GateConfig{
			Drivers:  map[string]string{"sing-box": hotDriver, "xray": xrayDriver},
			Inbounds: prev.Inbounds,
			Credentials: []contracts.Credential{
				{ID: 1, InboundID: 1, StatsKey: "sb-revoke", UserKey: "u1", UUID: "uuid-1", Revoke: "disabled"},
				{ID: 2, InboundID: 1, StatsKey: "sb-expire", UserKey: "u2", UUID: "uuid-2", ExpiresAt: &past},
				{ID: 3, InboundID: 1, StatsKey: "sb-exhaust", UserKey: "u3", UUID: "uuid-3"},
				// sb-remove omitted (cancelled authorization)
				{ID: 5, InboundID: 1, StatsKey: "sb-rotate", UserKey: "u5", UUID: "uuid-5", Password: "new"},
				{ID: 6, InboundID: 2, StatsKey: "xr-revoke", UserKey: "u6", UUID: "uuid-6", Revoke: "disabled"},
				// xr-remove omitted — xray should NOT populate revoked
			},
		}
		restart, revoked := a.forceRestart(next, map[string]bool{"u3": true})
		if restart["sing-box"] {
			t.Fatalf("sing-box with handler_users must not be marked for restart: %+v", restart)
		}
		if !restart["xray"] {
			t.Fatalf("xray behavior changed: restart=%+v", restart)
		}
		wantRevoked := []string{"sb-exhaust", "sb-expire", "sb-remove", "sb-revoke", "sb-rotate"}
		if !reflect.DeepEqual(revoked["sing-box"], wantRevoked) {
			t.Fatalf("revoked[sing-box] = %v, want %v", revoked["sing-box"], wantRevoked)
		}
		if len(revoked["xray"]) != 0 {
			t.Fatalf("xray must not populate revoked: %v", revoked["xray"])
		}
		// Dedup: calling again with the same state produces nothing new.
		restart2, revoked2 := a.forceRestart(next, map[string]bool{"u3": true})
		if len(restart2) != 0 || len(revoked2) != 0 {
			t.Fatalf("expected deduped empty result, got restart=%v revoked=%v", restart2, revoked2)
		}
	})

	t.Run("force_disconnect_false_returns_nil", func(t *testing.T) {
		prev := basePrev
		a := &Agent{st: State{Config: &prev}}
		off := false
		next := contracts.GateConfig{
			Drivers:         map[string]string{"sing-box": hotDriver},
			ForceDisconnect: &off,
			Inbounds:        prev.Inbounds,
			Credentials:     []contracts.Credential{{ID: 1, InboundID: 1, StatsKey: "sb-revoke", UserKey: "u1", Revoke: "disabled"}},
		}
		restart, revoked := a.forceRestart(next, nil)
		if restart != nil || revoked != nil {
			t.Fatalf("expected (nil, nil), got (%v, %v)", restart, revoked)
		}
	})

	t.Run("singbox_without_handler_users_restarts", func(t *testing.T) {
		prev := basePrev
		a := &Agent{st: State{Config: &prev}}
		next := contracts.GateConfig{
			Drivers:  map[string]string{"sing-box": coldDriver},
			Inbounds: prev.Inbounds,
			Credentials: []contracts.Credential{
				{ID: 1, InboundID: 1, StatsKey: "sb-revoke", UserKey: "u1", Revoke: "disabled"},
			},
		}
		restart, revoked := a.forceRestart(next, nil)
		if !restart["sing-box"] || len(revoked) != 0 {
			t.Fatalf("expected restart without revoked, got restart=%v revoked=%v", restart, revoked)
		}
	})
}

func TestSingboxHotUsersWriteFailureKeepsEvents(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)
	var putHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
			return
		}
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/weir/inbounds/") && strings.HasSuffix(r.URL.Path, "/users") {
			putHits.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"results":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	h, p := newSingboxHotTestHelper(t, oldCfg)
	// 让 writeAtomic 的临时路径成为目录，在 Windows 与 Linux 上都能稳定触发落盘失败而不影响前置读取 existing。
	tmpDir := filepath.Join(p.CoresDir, "sing-box.json.tmp")
	if err := os.Mkdir(tmpDir, 0750); err != nil {
		t.Fatal(err)
	}
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:   map[string]string{"sing-box": "1.14.11"},
		Configs:   map[string][]byte{"sing-box": newCfg},
		Args:      singboxArgs(),
		HotUsers:  map[string]bool{"sing-box": true},
		Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
		Revision:  7,
		TraceID:   "trace-write-fail",
	})
	if putHits.Load() != 1 {
		t.Fatalf("putHits = %d, want 1", putHits.Load())
	}
	if res.OK {
		t.Fatalf("expected Apply failure when writeAtomic fails, got %+v", res)
	}
	if res.Error == "" {
		t.Fatalf("expected non-empty Error, got %+v", res)
	}
	kinds := eventKinds(res.Events)
	if !slices.Contains(kinds, contracts.KernelEventHotUsersAttempted) {
		t.Fatalf("expected %s in events, got %v", contracts.KernelEventHotUsersAttempted, kinds)
	}
}

func TestSingboxHotUsersProbeFailureNotCached(t *testing.T) {
	t.Run("probe_failed_retries_same_pid", func(t *testing.T) {
		oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
		newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"},{"name":"u2","uuid":"2"}]}]}`)
		var versionHits atomic.Int32
		var putHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/version" {
				if versionHits.Add(1) == 1 {
					http.Error(w, "starting", http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
				return
			}
			if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/weir/inbounds/") && strings.HasSuffix(r.URL.Path, "/users") {
				putHits.Add(1)
				_, _ = w.Write([]byte(`{"ok":true,"results":[]}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		h, p := newSingboxHotTestHelper(t, oldCfg)
		cur := filepath.Join(p.CoresDir, "sing-box.json")
		samePID := h.Sup.Running()["sing-box"]
		if samePID <= 0 {
			t.Fatal("expected running fake sing-box pid")
		}
		req := ApplyRequest{
			Kernels:   map[string]string{"sing-box": "1.14.11"},
			Configs:   map[string][]byte{"sing-box": newCfg},
			Args:      singboxArgs(),
			HotUsers:  map[string]bool{"sing-box": true},
			Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
			Revision:  21,
			TraceID:   "trace-probe-retry",
		}

		res1 := ApplyResult{Disconnects: map[string]*int{}}
		handled1, err1 := h.trySingboxHotUsers(t.Context(), req, cur, oldCfg, newCfg, &res1)
		if handled1 || err1 != nil {
			t.Fatalf("first call = (handled=%v, err=%v), want (false, nil)", handled1, err1)
		}
		events1 := h.takeKernelEvents()
		foundFallback := false
		for _, ev := range events1 {
			if ev.Kind == contracts.KernelEventHotUsersFallback && strings.Contains(ev.Reason, "probe_failed") {
				foundFallback = true
			}
		}
		if !foundFallback {
			t.Fatalf("expected hot_users_fallback with probe_failed, got %+v", events1)
		}
		if gotPID := h.Sup.Running()["sing-box"]; gotPID != samePID {
			t.Fatalf("PID changed before second attempt: before=%d after=%d", samePID, gotPID)
		}

		res2 := ApplyResult{Disconnects: map[string]*int{}}
		handled2, err2 := h.trySingboxHotUsers(t.Context(), req, cur, oldCfg, newCfg, &res2)
		if !handled2 || err2 != nil {
			t.Fatalf("second call on same PID %d = (handled=%v, err=%v, reason=%q), want (true, nil)", samePID, handled2, err2, res2.Reason)
		}
		if res2.Mode != contracts.ApplyHotUsers {
			t.Fatalf("Mode = %q, want %q", res2.Mode, contracts.ApplyHotUsers)
		}
		if versionHits.Load() != 2 {
			t.Fatalf("versionHits = %d, want 2", versionHits.Load())
		}
		if putHits.Load() != 1 {
			t.Fatalf("putHits = %d, want 1", putHits.Load())
		}
	})

	t.Run("unpatched_binary_is_cached", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11"}`))
		}))
		defer srv.Close()

		h := NewHelper(newTestHelperPaths(t))
		obs := contracts.ConnectionObserver{Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}
		if ok, why := h.probeSingboxHotUsers(t.Context(), obs, 2001); ok || !strings.HasPrefix(why, "unpatched_binary") {
			t.Fatalf("first probe = (%v, %q), want unpatched_binary", ok, why)
		}
		if ok, why := h.probeSingboxHotUsers(t.Context(), obs, 2001); ok || !strings.HasPrefix(why, "unpatched_binary") {
			t.Fatalf("second probe = (%v, %q), want cached unpatched_binary", ok, why)
		}
		if hits.Load() != 1 {
			t.Fatalf("expected unpatched_binary result cached, hits=%d", hits.Load())
		}
	})
}

func TestSingboxHotUsersDisconnectsZero(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)

	t.Run("no_revoke_empty_results_is_zero", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/version" {
				_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"results":[]}`))
		}))
		defer srv.Close()

		h, _ := newSingboxHotTestHelper(t, oldCfg)
		res := h.Apply(t.Context(), ApplyRequest{
			Kernels:   map[string]string{"sing-box": "1.14.11"},
			Configs:   map[string][]byte{"sing-box": newCfg},
			Args:      singboxArgs(),
			HotUsers:  map[string]bool{"sing-box": true},
			Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
			Revision:  31,
		})
		if !res.OK || res.Mode != contracts.ApplyHotUsers {
			t.Fatalf("Apply = %+v", res)
		}
		if got := res.Disconnects["sing-box"]; got == nil || *got != 0 {
			t.Fatalf("Disconnects[sing-box] = %v, want &0", got)
		}
		found := false
		for _, ev := range res.Events {
			if ev.Kind == contracts.KernelEventHotUsersSucceeded {
				found = true
				if ev.Disconnects == nil || *ev.Disconnects != 0 {
					t.Fatalf("event disconnects = %v, want &0", ev.Disconnects)
				}
			}
		}
		if !found {
			t.Fatalf("missing %s event in %+v", contracts.KernelEventHotUsersSucceeded, res.Events)
		}
	})

	t.Run("with_revoke_zero_counts_is_zero", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/version" {
				_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"results":[{"name":"u1","closed_connections":0,"closed_sessions":0}]}`))
		}))
		defer srv.Close()

		h, _ := newSingboxHotTestHelper(t, oldCfg)
		res := h.Apply(t.Context(), ApplyRequest{
			Kernels:      map[string]string{"sing-box": "1.14.11"},
			Configs:      map[string][]byte{"sing-box": newCfg},
			Args:         singboxArgs(),
			HotUsers:     map[string]bool{"sing-box": true},
			Observers:    map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
			RevokedUsers: map[string][]string{"sing-box": {"u1"}},
			Revision:     32,
		})
		if !res.OK || res.Mode != contracts.ApplyHotUsers {
			t.Fatalf("Apply = %+v", res)
		}
		if got := res.Disconnects["sing-box"]; got == nil || *got != 0 {
			t.Fatalf("Disconnects[sing-box] = %v, want &0", got)
		}
		found := false
		for _, ev := range res.Events {
			if ev.Kind == contracts.KernelEventHotUsersSucceeded {
				found = true
				if ev.Disconnects == nil || *ev.Disconnects != 0 {
					t.Fatalf("event disconnects = %v, want &0", ev.Disconnects)
				}
			}
		}
		if !found {
			t.Fatalf("missing %s event in %+v", contracts.KernelEventHotUsersSucceeded, res.Events)
		}
	})
}

var (
	fakeXrayOnce  sync.Once
	fakeXrayBytes []byte
	fakeXrayErr   error
)

func buildFakeXrayBin(t *testing.T, dst string) {
	t.Helper()
	fakeXrayOnce.Do(func() {
		dir, err := os.MkdirTemp("", "weir-fake-xray-*")
		if err != nil {
			fakeXrayErr = err
			return
		}
		defer os.RemoveAll(dir)
		srcPath := filepath.Join(dir, "main.go")
		binPath := filepath.Join(dir, "fake-xray")
		src := `package main
import (
	"fmt"
	"os"
	"slices"
	"time"
)
func main() {
	if len(os.Args) > 2 && os.Args[1] == "api" && os.Args[2] == "adu" {
		fmt.Println("Added 1 user")
		fmt.Println("result: ok")
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "api" && os.Args[2] == "rmu" {
		fmt.Println("Removed 1 user")
		os.Exit(0)
	}
	if slices.Contains(os.Args[1:], "-test") {
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "run" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(0)
}
`
		if err := os.WriteFile(srcPath, []byte(src), 0600); err != nil {
			fakeXrayErr = err
			return
		}
		cmd := exec.Command("go", "build", "-o", binPath, srcPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			fakeXrayErr = err
			t.Logf("fake xray build output: %s", out)
			return
		}
		fakeXrayBytes, fakeXrayErr = os.ReadFile(binPath)
	})
	if fakeXrayErr != nil {
		t.Fatalf("build fake xray: %v", fakeXrayErr)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		t.Fatalf("mkdir kernels dir: %v", err)
	}
	if err := os.WriteFile(dst, fakeXrayBytes, 0755); err != nil {
		t.Fatalf("write fake xray: %v", err)
	}
}

func TestXrayHotUsersWriteFailureKeepsEvents(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"tag":"vl-1","protocol":"vless","settings":{"clients":[{"id":"11111111-1111-4111-8111-111111111111","email":"u1"}]}}]}`)
	newCfg := []byte(`{"inbounds":[{"tag":"vl-1","protocol":"vless","settings":{"clients":[{"id":"11111111-1111-4111-8111-111111111111","email":"u1"},{"id":"22222222-2222-4222-8222-222222222222","email":"u2"}]}}]}`)

	p := newTestHelperPaths(t)
	if err := os.MkdirAll(p.CoresDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.KernelsDir, 0750); err != nil {
		t.Fatal(err)
	}
	buildFakeXrayBin(t, filepath.Join(p.KernelsDir, "xray-26.3.27"))
	if err := os.WriteFile(filepath.Join(p.KernelsDir, "xray.version"), []byte("26.3.27"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.CoresDir, "xray.json"), oldCfg, 0640); err != nil {
		t.Fatal(err)
	}
	h := NewHelper(p)
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) {
		return nil, map[int][]int{}
	}
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	xrayArgs := kernelconf.KernelArgs{
		Run:   []string{"run", "-config", "{config}"},
		Check: []string{"run", "-test", "-config", "{config}"},
	}
	if err := h.Sup.SetArgs("xray", xrayArgs); err != nil {
		t.Fatal(err)
	}
	if err := h.Sup.Start("xray"); err != nil {
		t.Fatalf("start fake xray: %v", err)
	}
	t.Cleanup(func() {
		h.Sup.Stop("xray")
	})

	// Xray 热更新分支在 writeAtomic 之前不记录内核事件，这里预置一条事件以验证失败返回不会丢弃已有事件。
	pid := runningPID(h.Sup, "xray")
	h.noteKernel("xray", contracts.KernelEventHotUsersAttempted, 11, "trace-xray-write-fail", "preexisting", pid, nil)

	tmpDir := filepath.Join(p.CoresDir, "xray.json.tmp")
	if err := os.Mkdir(tmpDir, 0750); err != nil {
		t.Fatal(err)
	}
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:    map[string]string{"xray": "26.3.27"},
		Configs:    map[string][]byte{"xray": newCfg},
		StatsPorts: map[string]int{"xray": 10085},
		Args:       map[string]kernelconf.KernelArgs{"xray": xrayArgs},
		HotUsers:   map[string]bool{"xray": true},
		Revision:   11,
		TraceID:    "trace-xray-write-fail",
	})
	if res.OK {
		t.Fatalf("expected Apply failure when writeAtomic fails, got %+v", res)
	}
	if res.Error == "" {
		t.Fatalf("expected non-empty Error, got %+v", res)
	}
	if res.Events == nil {
		t.Fatalf("expected non-nil Events matching peekKernelEvents, got nil")
	}
	want := h.peekKernelEvents()
	if !reflect.DeepEqual(res.Events, want) {
		t.Fatalf("Events = %+v, want %+v", res.Events, want)
	}
}

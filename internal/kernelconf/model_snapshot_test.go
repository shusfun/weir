package kernelconf

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func normalizeSnapshotJSON(t *testing.T, raw []byte, certDir string) []byte {
	t.Helper()
	if len(raw) == 0 {
		return nil
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode snapshot json: %v", err)
	}
	normalizeGoldenPaths(doc, certDir)
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("encode snapshot json: %v", err)
	}
	return append(out, '\n')
}

func assertSnapshot(t *testing.T, name, kernel string, got []byte, certDir string) {
	t.Helper()
	dir := filepath.Join("model", "testdata", "snapshots")
	path := filepath.Join(dir, name+"-"+kernel+".json")
	normalized := normalizeSnapshotJSON(t, got, certDir)
	if os.Getenv("UPDATE_MODEL_SNAPSHOT") == "1" {
		if normalized == nil {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatalf("remove stale snapshot %s: %v", path, err)
			}
			return
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(path, normalized, 0o644); err != nil {
			t.Fatalf("write snapshot %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if normalized != nil {
			t.Fatalf("%s/%s: unexpected output (no snapshot %s)", name, kernel, path)
		}
		return
	}
	if err != nil {
		t.Fatalf("read snapshot %s: %v", path, err)
	}
	if !bytes.Equal(normalized, want) {
		t.Fatalf("%s/%s output differs from snapshot %s", name, kernel, path)
	}
}

func TestModelRefactorSnapshotByteEqual(t *testing.T) {
	dir := certs(t)
	xrayDrivers := []string{"xray-1.8", "xray-25.8", "xray-26.3", "xray-26.10"}
	for _, xray := range xrayDrivers {
		for name, cfg := range scenarios(t) {
			t.Run(xray+"/"+name, func(t *testing.T) {
				cfg.Drivers = map[string]string{
					"xray":     driverText(t, xray),
					"sing-box": driverText(t, "sing-box-1.12"),
				}
				got, err := Build(cfg, Options{CertDir: dir})
				if err != nil {
					t.Fatalf("build failed: %v", err)
				}
				assertSnapshot(t, xray+"-"+name, "xray", got.Xray, dir)
				assertSnapshot(t, xray+"-"+name, "sing-box", got.Singbox, dir)
			})
		}
	}

	// Extra edge-case scenario covering HTTP/SOCKS routeUser, explicit core override,
	// alias normalization (socks5/direct/block), and sing-box-only outbound bridge.
	extra := contracts.GateConfig{
		Ports: contracts.PortPlan{XrayStats: 21001, SingboxStats: 21002},
		Drivers: map[string]string{
			"xray":     driverText(t, "xray-26.3"),
			"sing-box": driverText(t, "sing-box-1.12"),
		},
		Inbounds: []contracts.Inbound{
			{ID: 101, Tag: "socks-entry", Kernel: "xray", Protocol: "SOCKS", Port: 26001, Network: "tcp"},
			{ID: 102, Tag: "http-entry", Kernel: "xray", Protocol: "HTTP", Port: 26002, Network: "tcp"},
			{ID: 103, Tag: "ss-override", Kernel: "sing-box", Protocol: "shadowsocks", Port: 26003, Settings: map[string]any{"ss_method": "2022-blake3-aes-128-gcm", "ss_password": "c2VydmVyLWtleS0xNi1iMDE="}},
		},
		Credentials: []contracts.Credential{
			{ID: 201, InboundID: 101, StatsKey: "s201", UserKey: "u201", UUID: "socks-login-1", Password: "pw1"},
			{ID: 202, InboundID: 102, StatsKey: "s202", UserKey: "u202", UUID: "http-login-1", Password: "pw2"},
			{ID: 203, InboundID: 103, StatsKey: "s203", UserKey: "u203", UUID: "11111111-1111-4111-8111-111111111111", Password: "pw3"},
		},
		Outbounds: []contracts.Outbound{
			{ID: 301, Tag: "s5", Protocol: "SOCKS5", Address: "203.0.113.20", Port: 1080},
			{ID: 302, Tag: "dir", Protocol: "DIRECT"},
			{ID: 303, Tag: "blk", Protocol: "BLOCK"},
		},
		Routes: []contracts.Route{
			{ID: 401, InboundTag: "socks-entry", StatsKey: "s201", OutboundTag: "s5", Priority: 1},
			{ID: 402, InboundTag: "http-entry", StatsKey: "s202", OutboundTag: "dir", Priority: 2},
			{ID: 403, Domain: "blocked.example", OutboundTag: "blk", Priority: 3},
		},
	}
	t.Run("extra-aliases-and-route-user", func(t *testing.T) {
		got, err := Build(extra, Options{CertDir: dir})
		if err != nil {
			t.Fatalf("build extra failed: %v", err)
		}
		assertSnapshot(t, "extra-aliases", "xray", got.Xray, dir)
		assertSnapshot(t, "extra-aliases", "sing-box", got.Singbox, dir)
	})

	for _, helper := range []string{"sing-box", "mihomo"} {
		t.Run("bridge/"+helper, func(t *testing.T) {
			cfg := bridgeConfig(t, helper)
			got, err := Build(cfg, Options{CertDir: dir})
			if err != nil {
				t.Fatalf("build bridge %s failed: %v", helper, err)
			}
			assertSnapshot(t, "bridge-"+helper, "xray", got.Xray, dir)
			assertSnapshot(t, "bridge-"+helper, "sing-box", got.Singbox, dir)
			assertSnapshot(t, "bridge-"+helper, "mihomo", got.Mihomo, dir)
		})
	}
}

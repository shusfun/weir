package nodeprobe

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestXrayConfigCaptureHelper(t *testing.T) {
	out := os.Getenv("WEIR_TEST_CAPTURE_XHTTP_CONFIG")
	if out == "" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) {
			data, err := os.ReadFile(os.Args[i+1])
			if err != nil {
				t.Fatalf("read captured config: %v", err)
			}
			if err := os.WriteFile(out, data, 0600); err != nil {
				t.Fatalf("write captured config: %v", err)
			}
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func assertXHTTPOutboundShape(t *testing.T, raw []byte, wantFlat bool) {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	settings := cfg["outbounds"].([]any)[0].(map[string]any)["settings"].(map[string]any)
	if wantFlat {
		if _, hasVnext := settings["vnext"]; hasVnext {
			t.Fatalf("flat xray config still contains vnext: %s", string(raw))
		}
		if got := settings["address"]; got != "proxy.example.test" {
			t.Fatalf("settings.address = %v, want proxy.example.test", got)
		}
		if got := settings["port"]; got != float64(443) {
			t.Fatalf("settings.port = %v, want 443", got)
		}
		if got := settings["id"]; got != "12345678-1234-1234-1234-123456789abc" {
			t.Fatalf("settings.id = %v, want uuid", got)
		}
		if got := settings["encryption"]; got != "none" {
			t.Fatalf("settings.encryption = %v, want none", got)
		}
		return
	}
	vnext, ok := settings["vnext"].([]any)
	if !ok || len(vnext) != 1 {
		t.Fatalf("legacy xray config missing vnext: %s", string(raw))
	}
	if _, hasAddr := settings["address"]; hasAddr {
		t.Fatalf("legacy xray config unexpectedly has flat settings.address: %s", string(raw))
	}
	entry := vnext[0].(map[string]any)
	if got := entry["address"]; got != "proxy.example.test" {
		t.Fatalf("vnext[0].address = %v, want proxy.example.test", got)
	}
	if got := entry["port"]; got != float64(443) {
		t.Fatalf("vnext[0].port = %v, want 443", got)
	}
	user := entry["users"].([]any)[0].(map[string]any)
	if got := user["id"]; got != "12345678-1234-1234-1234-123456789abc" {
		t.Fatalf("vnext[0].users[0].id = %v, want uuid", got)
	}
}

func TestXHTTPProbeConfigMatchesXrayVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := contracts.NodeTestClient{
		Target: "node-test",
		XHTTP: &contracts.XHTTPProbeClient{
			Server:      "proxy.example.test",
			Port:        443,
			UUID:        "12345678-1234-1234-1234-123456789abc",
			SNI:         "tls.example.test",
			Host:        "http.example.test",
			Path:        "/transport",
			Mode:        "auto",
			Fingerprint: "chrome",
			ALPN:        []string{"h2"},
		},
	}

	cases := []struct {
		name     string
		version  string
		wantFlat bool
	}{
		{"xray-26.12.22-uses-flat-settings", "26.12.22", true},
		{"xray-v26.12.22-uses-flat-settings", "v26.12.22", true},
		{"xray-27.0.0-uses-flat-settings", "27.0.0", true},
		{"xray-26.10.17-uses-vnext", "26.10.17", false},
	}
	for _, tc := range cases {
		t.Run("run/"+tc.name, func(t *testing.T) {
			captured := filepath.Join(t.TempDir(), "captured.json")
			t.Setenv("WEIR_TEST_CAPTURE_XHTTP_CONFIG", captured)
			_, _ = Run(t.Context(), Options{
				Binary:        os.Args[0],
				KernelVersion: tc.version,
				Check:         []string{"-test.run=^TestXrayConfigCaptureHelper$", "--", "{config}"},
				Run:           []string{"-test.run=^TestXrayConfigCaptureHelper$", "--", "{config}"},
				Client:        client,
				Target:        srv.URL,
				Token:         "test-token",
			})
			raw, err := os.ReadFile(captured)
			if err != nil {
				t.Fatalf("config was not captured: %v", err)
			}
			assertXHTTPOutboundShape(t, raw, tc.wantFlat)
		})
		t.Run("concurrency/"+tc.name, func(t *testing.T) {
			captured := filepath.Join(t.TempDir(), "captured.json")
			t.Setenv("WEIR_TEST_CAPTURE_XHTTP_CONFIG", captured)
			_, _ = RunConcurrency(t.Context(), ConcurrencyOptions{
				Binary:        os.Args[0],
				KernelVersion: tc.version,
				Check:         []string{"-test.run=^TestXrayConfigCaptureHelper$", "--", "{config}"},
				Run:           []string{"-test.run=^TestXrayConfigCaptureHelper$", "--", "{config}"},
				Client:        client,
				Target:        srv.URL,
				Token:         "test-token",
				Engine:        "xray",
				Levels:        []int{1},
				Rounds:        1,
			})
			raw, err := os.ReadFile(captured)
			if err != nil {
				t.Fatalf("config was not captured: %v", err)
			}
			assertXHTTPOutboundShape(t, raw, tc.wantFlat)
		})
	}

	for _, badVer := range []string{"", "   ", "unknown", "latest", "26.x.1"} {
		t.Run("reject-unknown-version/"+badVer, func(t *testing.T) {
			if _, err := Run(t.Context(), Options{
				Binary:        os.Args[0],
				KernelVersion: badVer,
				Client:        client,
				Target:        srv.URL,
				Token:         "test-token",
			}); err == nil {
				t.Fatalf("Run accepted invalid xray version %q", badVer)
			}
			if _, err := RunConcurrency(t.Context(), ConcurrencyOptions{
				Binary:        os.Args[0],
				KernelVersion: badVer,
				Client:        client,
				Target:        srv.URL,
				Token:         "test-token",
				Engine:        "xray",
				Levels:        []int{1},
				Rounds:        1,
			}); err == nil {
				t.Fatalf("RunConcurrency accepted invalid xray version %q", badVer)
			}
		})
	}
}

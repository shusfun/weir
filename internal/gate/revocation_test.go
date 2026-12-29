package gate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRevocationRequiresExplicitAuthenticatedResult(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		revoked bool
	}{
		{403, `{"error":{"code":"gate_revoked"}}`, true},
		{401, `{"error":{"code":"gate_revoked"}}`, false},
		{403, `{"error":{"code":"forbidden"}}`, false},
		{502, `gateway unavailable`, false},
	} {
		err := centerError(&http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))})
		if errors.Is(err, errGateRevoked) != tc.revoked {
			t.Fatalf("status %d body %s: %v", tc.status, tc.body, err)
		}
	}
}

func TestRevocationPersistsAcrossHelperAndAgentRestart(t *testing.T) {
	dir := t.TempDir()
	p := Paths{KernelsDir: filepath.Join(dir, "kernels"), CoresDir: filepath.Join(dir, "configs")}
	h := NewHelper(p)
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	w := httptest.NewRecorder()
	h.disable(w, httptest.NewRequest(http.MethodPost, "/disable", nil))
	if w.Code != 200 || !NewHelper(p).disabled() {
		t.Fatal("revocation marker not durable", w.Body.String())
	}
	NewHelper(p).Boot()
	statePath := filepath.Join(dir, "state.json")
	st, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	st.Revoked = true
	if err := st.save(statePath); err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadState(statePath)
	if err != nil || !reloaded.Revoked {
		t.Fatalf("agent reenabled after restart: revoked=%v err=%v", reloaded.Revoked, err)
	}
}

func TestMeterKernelInstancesDoNotResetOtherEngines(t *testing.T) {
	st, err := loadState(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.absorbKernel("xray", 10, "x1", map[string]Counter{"x": {Up: 100}})
	st.absorbKernel("sing-box", 11, "s1", map[string]Counter{"s": {Up: 200}})
	st.absorbKernel("xray", 10, "x2", map[string]Counter{"x": {Up: 150}})
	st.absorbKernel("sing-box", 11, "s1", map[string]Counter{"s": {Up: 250}})
	if st.Totals["x"].Up != 250 || st.Totals["s"].Up != 250 {
		t.Fatalf("isolated restart totals: %v", st.Totals)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := st.save(path); err != nil {
		t.Fatal(err)
	}
	restored, err := loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	restored.absorbKernel("sing-box", 11, "s2", map[string]Counter{"s": {Up: 300}})
	if restored.Totals["s"].Up != 550 {
		t.Fatal("PID reuse lost usage", restored.Totals)
	}
}

func TestMeterSharedCredentialHasIndependentKernelBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	st.absorbKernel("xray", 1, "x1", map[string]Counter{"same": {Up: 100}})
	st.absorbKernel("sing-box", 2, "s1", map[string]Counter{"same": {Up: 30}})
	st.absorbKernel("xray", 1, "x1", map[string]Counter{"same": {Up: 120}})
	if st.Totals["same"].Up != 150 {
		t.Fatal(st.Totals)
	}
	if err := st.save(path); err != nil {
		t.Fatal(err)
	}
	st, err = loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	st.absorbKernel("sing-box", 2, "s2", map[string]Counter{"same": {Up: 10}})
	st.absorbKernel("xray", 1, "x1", map[string]Counter{"same": {Up: 140}})
	if st.Totals["same"].Up != 180 {
		t.Fatal("one restart reset the other baseline", st.Totals)
	}
}

func TestRevocationRemovesManagedFirewallOnlyAndNeverBootsRevoked(t *testing.T) {
	p := Paths{KernelsDir: filepath.Join(t.TempDir(), "kernels"), CoresDir: filepath.Join(t.TempDir(), "config")}
	h := NewHelper(p)
	var removed []string
	h.firewallExec = func(_ context.Context, tool string, args ...string) (string, error) {
		if tool != "ufw" {
			return "", errNotInstalled
		}
		switch strings.Join(args, " ") {
		case "status":
			return "Status: active\n", nil
		case "show added":
			return "ufw allow 8443/tcp comment 'weir:tcp:8443'\nufw allow 8444/tcp comment 'weir:tcp:8444'\nufw allow 22/tcp\n", nil
		default:
			removed = append(removed, strings.Join(args, " "))
			if slices.Contains(args, "8443") {
				return "", errors.New("permission denied")
			}
			return "", nil
		}
	}
	w := httptest.NewRecorder()
	h.disable(w, httptest.NewRequest(http.MethodPost, "/disable", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), "firewall cleanup") || !h.disabled() || len(removed) != 2 || strings.Contains(strings.Join(removed, " "), "port 22 ") {
		t.Fatalf("disable=%d %s marker=%t removes=%v", w.Code, w.Body.String(), h.disabled(), removed)
	}
	if err := h.bootFirewall(); !errors.Is(err, errGateRevoked) || len(removed) != 2 {
		t.Fatalf("revoked boot=%v commands=%v", err, removed)
	}
}

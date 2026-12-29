package gate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPanelCorruptFileReturnsError(t *testing.T) {
	p := newTestHelperPaths(t)
	h := NewHelper(p)
	if err := os.MkdirAll(filepath.Dir(h.panelPath()), 0700); err != nil {
		t.Fatal(err)
	}

	// Missing panel.json is unconfigured, not an error.
	if _, ok, err := h.loadPanel(); err != nil || ok {
		t.Fatalf("missing panel.json = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// Corrupt panel.json must return a wrapped decode error instead of pretending unconfigured.
	if err := os.WriteFile(h.panelPath(), []byte(`{corrupt`), 0600); err != nil {
		t.Fatal(err)
	}
	_, ok, err := h.loadPanel()
	if ok || err == nil {
		t.Fatalf("corrupt panel.json = (ok=%v, err=%v), want (false, error)", ok, err)
	}
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("expected wrapped *json.SyntaxError, got %T: %v", err, err)
	}
	if err := h.discoverPanel(t.Context()); err == nil || !strings.Contains(err.Error(), "decode panel.json") {
		t.Fatalf("discoverPanel must refuse to overwrite corrupt panel.json, got %v", err)
	}

	st := h.panelStatus(t.Context())
	if !strings.Contains(st.Error, "decode panel.json") {
		t.Fatalf("panelStatus.Error = %q, want decode panel.json", st.Error)
	}
}

func TestSavedAuxiliaryHealthCorruptConfigReturnsError(t *testing.T) {
	p := newTestHelperPaths(t)
	h := NewHelper(p)
	cfgPath := h.Sup.config("mihomo")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0700); err != nil {
		t.Fatal(err)
	}

	// Missing config file yields no ports and no error.
	if ports, err := h.savedAuxiliaryHealth("mihomo"); err != nil || len(ports) != 0 {
		t.Fatalf("missing config = (%v, %v), want (nil, nil)", ports, err)
	}

	// Corrupt config JSON must return a wrapped decode error instead of nil ports.
	if err := os.WriteFile(cfgPath, []byte(`{not-json`), 0600); err != nil {
		t.Fatal(err)
	}
	ports, err := h.savedAuxiliaryHealth("mihomo")
	if ports != nil || err == nil {
		t.Fatalf("corrupt config = (%v, %v), want (nil, error)", ports, err)
	}
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("expected wrapped *json.SyntaxError, got %T: %v", err, err)
	}
}

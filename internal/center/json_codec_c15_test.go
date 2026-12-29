package center

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestJSONCodecC15SelectorExitIDFromAny(t *testing.T) {
	parallelTest(t)

	if id, ok, err := selectorExitIDFromAny(nil); err != nil || ok || id != 0 {
		t.Fatalf("nil selector = (%d, %v, %v), want (0, false, nil)", id, ok, err)
	}

	if _, _, err := selectorExitIDFromAny(map[string]any{"x": make(chan int)}); err == nil || !strings.Contains(err.Error(), "编码失败") {
		t.Fatalf("unmarshalable selector err = %v, want error containing %q", err, "编码失败")
	}

	if _, _, err := selectorExitIDFromAny("not-an-object"); err == nil || !strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("non-object selector err = %v, want error containing %q", err, "解码失败")
	}

	id, ok, err := selectorExitIDFromAny(map[string]any{"exit_id": 5})
	if err != nil || !ok || id != 5 {
		t.Fatalf("valid selector = (%d, %v, %v), want (5, true, nil)", id, ok, err)
	}
}

func TestJSONCodecC15MintOptimizeGrantCleanupAfterClose(t *testing.T) {
	s, _ := newInstalledServer(t)
	if _, _, err := s.mintOptimizeGrant(t.Context(), nil, "run-nil"); !errors.Is(err, errStoreClosed) {
		t.Fatalf("mintOptimizeGrant with nil store err = %v, want errStoreClosed", err)
	}

	origLogger := slog.Default()
	logH := newNotifyLogHandler("dsh optimize-run key cleanup skipped: store closed")
	slog.SetDefault(slog.New(logH))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	tok, cleanup, err := s.mintOptimizeGrant(t.Context(), s.Store, "run-c15")
	if err != nil || len(tok) != 64 || cleanup == nil {
		t.Fatalf("mintOptimizeGrant = (len=%d, cleanup=%v, err=%v), want valid token and cleanup", len(tok), cleanup != nil, err)
	}

	s.Close()
	cleanup()

	if logs := logH.String(); !strings.Contains(logs, "dsh optimize-run key cleanup skipped: store closed") || !strings.Contains(logs, errStoreClosed.Error()) {
		t.Fatalf("expected store-closed warning from optimize grant cleanup, got logs=%s", logs)
	}
}

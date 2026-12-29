package center

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func TestJSONCodecC15SelectorExitIDsFromAny(t *testing.T) {
	parallelTest(t)

	if ids, ok, err := selectorExitIDsFromAny(nil); err != nil || ok || len(ids) != 0 {
		t.Fatalf("nil selector = (%v, %v, %v), want (nil, false, nil)", ids, ok, err)
	}

	if _, _, err := selectorExitIDsFromAny(map[string]any{"x": make(chan int)}); err == nil || !strings.Contains(err.Error(), "编码失败") {
		t.Fatalf("unmarshalable selector err = %v, want error containing %q", err, "编码失败")
	}

	if _, _, err := selectorExitIDsFromAny("not-an-object"); err == nil || !strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("non-object selector err = %v, want error containing %q", err, "解码失败")
	}

	if _, _, err := selectorExitIDsFromAny(map[string]any{"exit_id": 5}); err == nil || !strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("legacy exit_id selector err = %v, want error containing %q", err, "解码失败")
	}

	ids, ok, err := selectorExitIDsFromAny(map[string]any{"exit_ids": []int{9, 5}})
	if err != nil || !ok || !slices.Equal(ids, []int{5, 9}) {
		t.Fatalf("valid selector = (%v, %v, %v), want ([5 9], true, nil)", ids, ok, err)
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

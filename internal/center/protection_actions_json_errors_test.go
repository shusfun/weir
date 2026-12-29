package center

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRemoveAutoBlockIndexCorruptPreservesOriginal(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := context.Background()
	ip := "203.0.113.88"
	key := autoBlockPrefix + digest(ip)
	corruptRaw := "{bad-json"
	if err := s.Store.KV.Set(ctx, key, corruptRaw, time.Minute); err != nil {
		t.Fatal(err)
	}

	var err error
	logs := captureWarnLogs(t, func() {
		err = s.removeAutoBlockIndex(ctx, ip, "act-1")
	})
	if err == nil {
		t.Fatalf("expected error on corrupt auto block index, got nil")
	}
	if !strings.Contains(logs, "level=WARN") {
		t.Fatalf("expected WARN log on corrupt auto block index, got: %s", logs)
	}

	gotRaw, ok, getErr := s.Store.KV.Get(ctx, key)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if !ok || gotRaw != corruptRaw {
		t.Fatalf("expected original key %q preserved with %q, got ok=%v raw=%q", key, corruptRaw, ok, gotRaw)
	}

	backupKeys, listErr := s.Store.KV.Keys(ctx, key+":corrupt:", 10)
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(backupKeys) != 1 {
		t.Fatalf("expected 1 corrupt backup key with prefix %q, got %v", key+":corrupt:", backupKeys)
	}
	backupRaw, ok, getErr := s.Store.KV.Get(ctx, backupKeys[0])
	if getErr != nil {
		t.Fatal(getErr)
	}
	if !ok || backupRaw != corruptRaw {
		t.Fatalf("expected backup key %q to hold %q, got ok=%v raw=%q", backupKeys[0], corruptRaw, ok, backupRaw)
	}
}

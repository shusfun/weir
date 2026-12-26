package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newTestRepairHelper(t *testing.T) (*Helper, string, string) {
	t.Helper()
	root := t.TempDir()
	sysRoot := filepath.Join(root, "proc-sys")
	dropIn := filepath.Join(root, "sysctl.d", "99-weir-host-repair.conf")
	dataDir := filepath.Join(root, "data")
	h := &Helper{
		P:            Paths{Data: dataDir},
		sysctlRoot:   sysRoot,
		sysctlDropIn: dropIn,
		modprobeFn:   func(context.Context, string) error { return nil },
	}
	return h, sysRoot, dropIn
}

func seedSysctl(t *testing.T, sysRoot, key, val string) string {
	t.Helper()
	p := filepath.Join(sysRoot, strings.ReplaceAll(key, ".", "/"))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(val+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHostRepairRejectsUnlistedAndDirtyValues(t *testing.T) {
	h, _, _ := newTestRepairHelper(t)
	for _, tc := range []struct{ key, val string }{
		{"net.ipv4.ip_forward", "1"},
		{"../etc/passwd", "read"},
		{"net.ipv4.tcp_congestion_control", "reno"},
		{"net.ipv4.tcp_slow_start_after_idle", ""},
		{"net.ipv4.tcp_fastopen", "3\n"},
	} {
		if _, err := h.repairHost(context.Background(), tc.key, tc.val); err == nil {
			t.Fatalf("expected rejection for %s=%q", tc.key, tc.val)
		}
	}
}

func TestHostRepairBBRModprobeAndDropInIdempotency(t *testing.T) {
	t.Run("loads_tcp_bbr_when_missing_from_available_and_persists", func(t *testing.T) {
		h, sysRoot, dropIn := newTestRepairHelper(t)
		seedSysctl(t, sysRoot, "net.ipv4.tcp_available_congestion_control", "reno cubic")
		ccFile := seedSysctl(t, sysRoot, "net.ipv4.tcp_congestion_control", "cubic")
		seedSysctl(t, sysRoot, "net.ipv4.tcp_slow_start_after_idle", "1")

		var loaded []string
		h.modprobeFn = func(_ context.Context, mod string) error {
			loaded = append(loaded, mod)
			return nil
		}

		prev, err := h.repairHost(context.Background(), "net.ipv4.tcp_congestion_control", "bbr")
		if err != nil {
			t.Fatalf("repairHost bbr failed: %v", err)
		}
		if prev != "cubic" {
			t.Fatalf("previous = %q, want cubic", prev)
		}
		if len(loaded) != 1 || loaded[0] != "tcp_bbr" {
			t.Fatalf("modprobe calls = %v, want [tcp_bbr]", loaded)
		}
		backup, err := os.ReadFile(filepath.Join(h.P.Data, "sysctl-backup-net-ipv4-tcp_congestion_control"))
		if err != nil || strings.TrimSpace(string(backup)) != "cubic" {
			t.Fatalf("backup mismatch: %q err=%v", string(backup), err)
		}
		got, _ := os.ReadFile(ccFile)
		if strings.TrimSpace(string(got)) != "bbr" {
			t.Fatalf("sysctl value = %q, want bbr", string(got))
		}

		// Update another parameter and re-apply existing key to verify idempotent drop-in update.
		if _, err := h.repairHost(context.Background(), "net.ipv4.tcp_slow_start_after_idle", "0"); err != nil {
			t.Fatalf("repairHost slow_start failed: %v", err)
		}
		if _, err := h.repairHost(context.Background(), "net.ipv4.tcp_slow_start_after_idle", "0"); err != nil {
			t.Fatalf("second repairHost slow_start failed: %v", err)
		}
		persisted, err := os.ReadFile(dropIn)
		if err != nil {
			t.Fatal(err)
		}
		text := string(persisted)
		if !strings.Contains(text, "net.ipv4.tcp_congestion_control = bbr\n") {
			t.Fatalf("missing bbr in drop-in:\n%s", text)
		}
		if count := strings.Count(text, "net.ipv4.tcp_slow_start_after_idle = 0"); count != 1 {
			t.Fatalf("expected 1 line for slow_start_after_idle, got %d:\n%s", count, text)
		}
	})

	t.Run("skips_modprobe_when_bbr_already_available", func(t *testing.T) {
		h, sysRoot, _ := newTestRepairHelper(t)
		seedSysctl(t, sysRoot, "net.ipv4.tcp_available_congestion_control", "reno cubic bbr")
		seedSysctl(t, sysRoot, "net.ipv4.tcp_congestion_control", "cubic")

		called := false
		h.modprobeFn = func(context.Context, string) error {
			called = true
			return nil
		}
		if _, err := h.repairHost(context.Background(), "net.ipv4.tcp_congestion_control", "bbr"); err != nil {
			t.Fatal(err)
		}
		if called {
			t.Fatal("modprobe must not be called when bbr is already available")
		}
	})

	t.Run("aborts_if_modprobe_tcp_bbr_fails", func(t *testing.T) {
		h, sysRoot, dropIn := newTestRepairHelper(t)
		seedSysctl(t, sysRoot, "net.ipv4.tcp_available_congestion_control", "reno cubic")
		ccFile := seedSysctl(t, sysRoot, "net.ipv4.tcp_congestion_control", "cubic")
		h.modprobeFn = func(context.Context, string) error { return errors.New("module missing") }

		if _, err := h.repairHost(context.Background(), "net.ipv4.tcp_congestion_control", "bbr"); err == nil {
			t.Fatal("expected error when modprobe tcp_bbr fails")
		}
		got, _ := os.ReadFile(ccFile)
		if strings.TrimSpace(string(got)) != "cubic" {
			t.Fatalf("sysctl mutated despite modprobe failure: %q", string(got))
		}
		if _, err := os.Stat(dropIn); !os.IsNotExist(err) {
			t.Fatalf("drop-in must not be created on modprobe failure")
		}
	})

	t.Run("rolls_back_when_persist_fails", func(t *testing.T) {
		h, sysRoot, dropIn := newTestRepairHelper(t)
		idleFile := seedSysctl(t, sysRoot, "net.ipv4.tcp_slow_start_after_idle", "1")
		if err := os.MkdirAll(dropIn, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := h.repairHost(context.Background(), "net.ipv4.tcp_slow_start_after_idle", "0"); err == nil {
			t.Fatal("expected error when drop-in target is a directory")
		}
		got, _ := os.ReadFile(idleFile)
		if strings.TrimSpace(string(got)) != "1" {
			t.Fatalf("expected rollback to 1, got %q", string(got))
		}
	})
}

func TestHostRepairConcurrentPersistSysctl(t *testing.T) {
	h, sysRoot, dropIn := newTestRepairHelper(t)
	seedSysctl(t, sysRoot, "net.ipv4.tcp_slow_start_after_idle", "1")
	seedSysctl(t, sysRoot, "net.ipv4.tcp_mtu_probing", "0")

	type repairCall struct {
		key, val string
	}
	calls := []repairCall{
		{"net.ipv4.tcp_slow_start_after_idle", "0"},
		{"net.ipv4.tcp_mtu_probing", "1"},
	}
	start := make(chan struct{})
	errs := make(chan error, len(calls))
	var wg sync.WaitGroup
	for _, c := range calls {
		wg.Add(1)
		go func(call repairCall) {
			defer wg.Done()
			<-start
			_, err := h.repairHost(context.Background(), call.key, call.val)
			errs <- err
		}(c)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent repairHost failed: %v", err)
		}
	}

	raw, err := os.ReadFile(dropIn)
	if err != nil {
		t.Fatalf("read drop-in: %v", err)
	}
	text := string(raw)
	for _, want := range []string{
		"net.ipv4.tcp_slow_start_after_idle = 0",
		"net.ipv4.tcp_mtu_probing = 1",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("drop-in missing %q after concurrent repair:\n%s", want, text)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(dropIn))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("leftover temp file in sysctl.d: %s", ent.Name())
		}
	}
}

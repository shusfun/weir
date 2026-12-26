package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTryAcquireEmptyPathIsNoop(t *testing.T) {
	release, err := TryAcquire("")
	if err != nil {
		t.Fatalf("TryAcquire empty path failed: %v", err)
	}
	release()
	release()
}

func TestTryAcquireExclusionAndReuse(t *testing.T) {
	target := filepath.Join(t.TempDir(), "nested", "apply.lock")
	release, err := TryAcquire(target)
	if err != nil {
		t.Fatalf("initial TryAcquire failed: %v", err)
	}

	if other, err := TryAcquire(target); err == nil {
		other()
		release()
		t.Fatal("expected second TryAcquire to fail while lock is held")
	} else {
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("expected ErrBusy, got %v", err)
		}
		if !strings.Contains(err.Error(), target) {
			t.Fatalf("expected lock path in error, got %v", err)
		}
	}

	if runtime.GOOS != "windows" {
		raw, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read holder pid: %v", err)
		}
		if got, want := strings.TrimSpace(string(raw)), strconv.Itoa(os.Getpid()); got != want {
			t.Fatalf("lock holder pid = %q, want %q", got, want)
		}
	}

	release()
	// Calling release a second time must be harmless.
	release()

	if _, err := os.Stat(target); err != nil {
		t.Fatalf("expected lock file to persist after release: %v", err)
	}

	reacquired, err := TryAcquire(target)
	if err != nil {
		t.Fatalf("re-acquire after release failed: %v", err)
	}
	reacquired()
}

func TestAcquireBlocksUntilReleased(t *testing.T) {
	target := filepath.Join(t.TempDir(), "sync.lock")
	firstRelease, err := Acquire(target)
	if err != nil {
		t.Fatalf("initial Acquire failed: %v", err)
	}

	acquired := make(chan func(), 1)
	errCh := make(chan error, 1)
	go func() {
		rel, err := Acquire(target)
		if err != nil {
			errCh <- err
			return
		}
		acquired <- rel
	}()

	select {
	case rel := <-acquired:
		rel()
		firstRelease()
		t.Fatal("second Acquire returned before first holder released")
	case err := <-errCh:
		firstRelease()
		t.Fatalf("second Acquire failed: %v", err)
	case <-time.After(60 * time.Millisecond):
	}

	firstRelease()

	select {
	case rel := <-acquired:
		rel()
	case err := <-errCh:
		t.Fatalf("second Acquire failed after release: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("second Acquire did not proceed after lock release")
	}
}

package gate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSupervisorBeginShutdownSuppressesCrash(t *testing.T) {
	countFile := filepath.Join(t.TempDir(), "exits")
	releaseFile := filepath.Join(t.TempDir(), "release")
	bin := buildExitKernelBinary(t, 1, countFile, releaseFile)

	events := make(chan lifeEvent, 8)
	sup := NewSupervisor(Paths{CoresDir: t.TempDir()})
	sup.stopGrace = 50 * time.Millisecond
	sup.killWait = 2 * time.Second
	sup.onLife = func(name, kind string, pid *int) {
		p := 0
		if pid != nil {
			p = *pid
		}
		select {
		case events <- lifeEvent{name: name, kind: kind, pid: p}:
		default:
		}
	}

	pr := &proc{name: "sing-box", done: make(chan struct{}), stopCh: make(chan struct{})}
	sup.mu.Lock()
	sup.procs["sing-box"] = pr
	sup.mu.Unlock()

	started := make(chan error, 1)
	go sup.keep(pr, bin, started)
	if err := <-started; err != nil {
		t.Fatalf("start kernel: %v", err)
	}

	sup.BeginShutdown()
	if err := os.WriteFile(releaseFile, []byte("sigterm"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case <-pr.done:
	case <-time.After(5 * time.Second):
		t.Fatal("supervisor did not exit after BeginShutdown and child exit")
	}

	select {
	case ev := <-events:
		t.Fatalf("BeginShutdown must suppress exit/crash events, got %+v", ev)
	default:
	}

	if err := sup.Start("sing-box"); err == nil {
		t.Fatal("Start must fail once BeginShutdown has been called")
	}

	b, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatalf("read countFile: %v", err)
	}
	if len(b) != 1 {
		t.Fatalf("kernel restarted during shutdown: exits=%d, want 1", len(b))
	}
}

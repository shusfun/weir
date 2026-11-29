package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSupervisorStopHelperProcess(t *testing.T) {
	mode := os.Getenv("WEIR_TEST_HELPER_MODE")
	if mode == "" {
		return
	}
	if mode == "graceful" {
		flag := os.Getenv("WEIR_TEST_HELPER_STOP_FILE")
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(flag); err == nil {
				os.Exit(0)
			}
			time.Sleep(15 * time.Millisecond)
		}
		os.Exit(2)
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func startSupervisorHelperProc(t *testing.T, mode, stopFile string) (*Supervisor, *proc, <-chan error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSupervisorStopHelperProcess$")
	cmd.Env = append(os.Environ(), "WEIR_TEST_HELPER_MODE="+mode, "WEIR_TEST_HELPER_STOP_FILE="+stopFile)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	pr := &proc{name: "sing-box", cmd: cmd, done: make(chan struct{})}
	waitErr := make(chan error, 1)
	go func() {
		defer close(pr.done)
		waitErr <- cmd.Wait()
	}()
	sup := NewSupervisor(Paths{})
	sup.procs["sing-box"] = pr
	return sup, pr, waitErr
}

func TestSupervisorStopGracefulBeforeKill(t *testing.T) {
	stopFile := filepath.Join(t.TempDir(), "stop")
	sup, _, waitErr := startSupervisorHelperProc(t, "graceful", stopFile)
	sup.stopGrace = 2 * time.Second
	terminated := false
	sup.terminate = func(p *os.Process) bool {
		terminated = true
		return os.WriteFile(stopFile, []byte("term"), 0600) == nil
	}
	start := time.Now()
	sup.Stop("sing-box")
	elapsed := time.Since(start)
	if !terminated {
		t.Fatal("expected graceful terminate hook to run")
	}
	if err := <-waitErr; err != nil {
		t.Fatalf("expected clean exit (code 0) via graceful terminate, got %v", err)
	}
	if elapsed >= sup.stopGrace {
		t.Fatalf("graceful stop should return as soon as child exits, took %v", elapsed)
	}
}

func TestSupervisorStopFallsBackToKill(t *testing.T) {
	sup, _, waitErr := startSupervisorHelperProc(t, "hang", "")
	sup.stopGrace = 100 * time.Millisecond
	sup.killWait = 3 * time.Second
	terminated := false
	sup.terminate = func(p *os.Process) bool {
		terminated = true
		return true
	}
	start := time.Now()
	sup.Stop("sing-box")
	elapsed := time.Since(start)
	if !terminated {
		t.Fatal("expected graceful terminate hook to run before kill fallback")
	}
	if err := <-waitErr; err == nil {
		t.Fatal("expected hung process to be terminated by Kill fallback")
	}
	if elapsed < sup.stopGrace {
		t.Fatalf("expected Stop to wait for stopGrace (%v) before kill, took %v", sup.stopGrace, elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected kill fallback to complete promptly, took %v", elapsed)
	}
}

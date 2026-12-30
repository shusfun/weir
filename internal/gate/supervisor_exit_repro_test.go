package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func buildExitKernelBinary(t *testing.T, exitCode int, countFile, waitFile string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	bin := filepath.Join(dir, "fakekernel")
	if strings.HasSuffix(os.Args[0], ".exe") {
		bin += ".exe"
	}
	code := `package main
import (
	"os"
	"time"
)
func main() {
	waitFile := ` + strconv.Quote(waitFile) + `
	if waitFile != "" {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(waitFile); err == nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	if f, err := os.OpenFile(` + strconv.Quote(countFile) + `, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString("x")
		_ = f.Close()
	}
	os.Exit(` + strconv.Itoa(exitCode) + `)
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput()
	if err != nil {
		t.Fatalf("build exit kernel binary: %v\n%s", err, out)
	}
	return bin
}

type lifeEvent struct {
	name string
	kind string
	pid  int
}

func TestSupervisorExitEventClassification(t *testing.T) {
	t.Run("clean_exit_zero_does_not_emit_crash", func(t *testing.T) {
		coresDir := t.TempDir()
		countFile := filepath.Join(t.TempDir(), "exits")
		bin := buildExitKernelBinary(t, 0, countFile, "")

		events := make(chan lifeEvent, 8)
		h := NewHelper(Paths{CoresDir: coresDir})
		h.Sup.stopGrace = 50 * time.Millisecond
		h.Sup.killWait = 2 * time.Second
		h.Sup.onLife = func(name, kind string, pid *int) {
			p := 0
			if pid != nil {
				p = *pid
			}
			h.noteKernel(name, kind, 0, "", kind, pid, nil)
			select {
			case events <- lifeEvent{name: name, kind: kind, pid: p}:
			default:
			}
		}

		pr := &proc{name: "sing-box", done: make(chan struct{}), stopCh: make(chan struct{})}
		h.Sup.mu.Lock()
		h.Sup.procs["sing-box"] = pr
		h.Sup.mu.Unlock()

		started := make(chan error, 1)
		go h.Sup.keep(pr, bin, started)
		if err := <-started; err != nil {
			t.Fatalf("start clean-exit kernel: %v", err)
		}
		defer h.Sup.Stop("sing-box")

		select {
		case ev := <-events:
			h.Sup.Stop("sing-box")
			if ev.kind == "crash" {
				t.Fatalf("clean exit (code 0) emitted crash event: %+v", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for clean-exit lifecycle event")
		}

		raw, err := os.ReadFile(filepath.Join(coresDir, "kernel-events.jsonl"))
		if err != nil {
			t.Fatalf("read kernel-events.jsonl: %v", err)
		}
		if strings.Contains(string(raw), `"kind":"crash"`) {
			t.Fatalf("kernel-events.jsonl recorded crash for exit 0: %s", string(raw))
		}
	})

	t.Run("nonzero_exit_one_emits_crash", func(t *testing.T) {
		countFile := filepath.Join(t.TempDir(), "exits")
		bin := buildExitKernelBinary(t, 1, countFile, "")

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
			t.Fatalf("start failing kernel: %v", err)
		}
		defer sup.Stop("sing-box")

		select {
		case ev := <-events:
			if ev.kind != "crash" {
				t.Fatalf("exit 1 emitted kind=%q, want crash", ev.kind)
			}
			if ev.pid <= 0 {
				t.Fatalf("exit 1 crash event missing valid pid: %+v", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for crash event on exit 1")
		}
	})

	t.Run("controlled_stop_does_not_emit_crash", func(t *testing.T) {
		countFile := filepath.Join(t.TempDir(), "exits")
		waitFile := filepath.Join(t.TempDir(), "release")
		bin := buildExitKernelBinary(t, 1, countFile, waitFile)

		events := make(chan lifeEvent, 8)
		sup := NewSupervisor(Paths{CoresDir: t.TempDir()})
		sup.stopGrace = 100 * time.Millisecond
		sup.killWait = 2 * time.Second
		sup.terminate = func(p *os.Process) bool {
			return os.WriteFile(waitFile, []byte("stop"), 0o600) == nil
		}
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
			t.Fatalf("start controlled-stop kernel: %v", err)
		}

		sup.Stop("sing-box")
		select {
		case <-pr.done:
		case <-time.After(3 * time.Second):
			t.Fatal("supervisor did not exit after Stop")
		}
		select {
		case ev := <-events:
			t.Fatalf("controlled Stop must not emit lifecycle event, got %+v", ev)
		default:
		}
	})
}

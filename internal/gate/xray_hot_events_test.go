package gate

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/packages/contracts"
)

var (
	xrayEventFakeOnce  sync.Once
	xrayEventFakeBytes []byte
	xrayEventFakeErr   error
)

func buildXrayEventFakeBin(t *testing.T, dst string) {
	t.Helper()
	xrayEventFakeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "weir-fake-xray-*")
		if err != nil {
			xrayEventFakeErr = err
			return
		}
		defer os.RemoveAll(dir)
		srcPath := filepath.Join(dir, "main.go")
		binPath := filepath.Join(dir, "fake-xray")
		src := `package main
import (
	"fmt"
	"os"
	"slices"
	"time"
)
func main() {
	if len(os.Args) > 2 && os.Args[1] == "api" && os.Args[2] == "adu" {
		if os.Getenv("WEIR_FAKE_XRAY_ADU_FAIL") == "1" {
			fmt.Fprintln(os.Stderr, "simulated adu failure")
			os.Exit(1)
		}
		fmt.Println("Added 1 user")
		fmt.Println("result: ok")
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "api" && os.Args[2] == "rmu" {
		fmt.Println("Removed 1 user")
		fmt.Println("result: ok")
		os.Exit(0)
	}
	if slices.Contains(os.Args[1:], "-test") {
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "run" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(0)
}
`
		if err := os.WriteFile(srcPath, []byte(src), 0600); err != nil {
			xrayEventFakeErr = err
			return
		}
		cmd := exec.Command("go", "build", "-o", binPath, srcPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			xrayEventFakeErr = err
			t.Logf("fake xray build output: %s", out)
			return
		}
		xrayEventFakeBytes, xrayEventFakeErr = os.ReadFile(binPath)
	})
	if xrayEventFakeErr != nil {
		t.Fatalf("build fake xray: %v", xrayEventFakeErr)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		t.Fatalf("mkdir kernels dir: %v", err)
	}
	if err := os.WriteFile(dst, xrayEventFakeBytes, 0755); err != nil {
		t.Fatalf("write fake xray: %v", err)
	}
}

func newXrayHotTestHelper(t *testing.T, initialCfg []byte) (*Helper, Paths, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen health port: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	p := newTestHelperPaths(t)
	if err := os.MkdirAll(p.CoresDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.KernelsDir, 0750); err != nil {
		t.Fatal(err)
	}
	const ver = "26.3.27"
	buildXrayEventFakeBin(t, filepath.Join(p.KernelsDir, "xray-"+ver))
	if err := os.WriteFile(filepath.Join(p.KernelsDir, "xray.version"), []byte(ver), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.CoresDir, "xray.json"), initialCfg, 0640); err != nil {
		t.Fatal(err)
	}
	h := NewHelper(p)
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) {
		return nil, map[int][]int{}
	}
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	if err := h.Sup.SetArgs("xray", kernelconf.KernelArgs{
		Run:   []string{"run", "-c", "{config}"},
		Check: []string{"run", "-test", "-c", "{config}"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.Sup.Start("xray"); err != nil {
		t.Fatalf("start fake xray: %v", err)
	}
	t.Cleanup(func() {
		h.Sup.Stop("xray")
	})
	return h, p, port
}

func xrayArgs() map[string]kernelconf.KernelArgs {
	return map[string]kernelconf.KernelArgs{
		"xray": {
			Run:   []string{"run", "-c", "{config}"},
			Check: []string{"run", "-test", "-c", "{config}"},
		},
	}
}

func TestXrayHotUsersAddSuccessEmitsEvents(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"tag":"vl-1","listen":"0.0.0.0","port":14443,"protocol":"vless","settings":{"decryption":"none","clients":[{"email":"u1","id":"11111111-1111-4111-8111-111111111111"}]}}]}`)
	newCfg := []byte(`{"inbounds":[{"tag":"vl-1","listen":"0.0.0.0","port":14443,"protocol":"vless","settings":{"decryption":"none","clients":[{"email":"u1","id":"11111111-1111-4111-8111-111111111111"},{"email":"u2","id":"22222222-2222-4222-8222-222222222222"}]}}]}`)

	h, _, port := newXrayHotTestHelper(t, oldCfg)
	beforePID := h.Sup.Running()["xray"]
	if beforePID <= 0 {
		t.Fatal("expected running fake xray pid")
	}
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:    map[string]string{"xray": "26.3.27"},
		Configs:    map[string][]byte{"xray": newCfg},
		Args:       xrayArgs(),
		HotUsers:   map[string]bool{"xray": true},
		StatsPorts: map[string]int{"xray": port},
		Revision:   77,
		TraceID:    "trace-xray-ok",
	})
	if !res.OK {
		t.Fatalf("Apply failed: %+v", res)
	}
	if res.Mode != contracts.ApplyHotUsers {
		t.Fatalf("Mode = %q, want %q", res.Mode, contracts.ApplyHotUsers)
	}
	if gotPID := h.Sup.Running()["xray"]; gotPID != beforePID {
		t.Fatalf("xray restarted: before=%d after=%d", beforePID, gotPID)
	}
	want := []string{
		contracts.KernelEventHotUsersAttempted,
		contracts.KernelEventHotUsersSucceeded,
	}
	if got := eventKinds(res.Events); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for _, ev := range res.Events {
		if ev.Kernel != "xray" || ev.Revision != 77 || ev.TraceID != "trace-xray-ok" {
			t.Fatalf("unexpected event metadata: %+v", ev)
		}
	}
}

func TestXrayHotUsersAddFailureFallsBackAndEmitsEvents(t *testing.T) {
	t.Setenv("WEIR_FAKE_XRAY_ADU_FAIL", "1")
	oldCfg := []byte(`{"inbounds":[{"tag":"vl-1","listen":"0.0.0.0","port":14443,"protocol":"vless","settings":{"decryption":"none","clients":[{"email":"u1","id":"11111111-1111-4111-8111-111111111111"}]}}]}`)
	newCfg := []byte(`{"inbounds":[{"tag":"vl-1","listen":"0.0.0.0","port":14443,"protocol":"vless","settings":{"decryption":"none","clients":[{"email":"u1","id":"11111111-1111-4111-8111-111111111111"},{"email":"u2","id":"22222222-2222-4222-8222-222222222222"}]}}]}`)

	h, _, port := newXrayHotTestHelper(t, oldCfg)
	beforePID := h.Sup.Running()["xray"]
	if beforePID <= 0 {
		t.Fatal("expected running fake xray pid")
	}
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:    map[string]string{"xray": "26.3.27"},
		Configs:    map[string][]byte{"xray": newCfg},
		Args:       xrayArgs(),
		HotUsers:   map[string]bool{"xray": true},
		StatsPorts: map[string]int{"xray": port},
		Revision:   78,
		TraceID:    "trace-xray-fail",
	})
	if !res.OK {
		t.Fatalf("Apply failed: %+v", res)
	}
	if res.Mode != contracts.ApplyRestart {
		t.Fatalf("Mode = %q, want %q", res.Mode, contracts.ApplyRestart)
	}
	if gotPID := h.Sup.Running()["xray"]; gotPID == beforePID {
		t.Fatalf("expected xray restart after adu failure, pid stayed %d", gotPID)
	}
	want := []string{
		contracts.KernelEventHotUsersAttempted,
		contracts.KernelEventHotUsersFailed,
		contracts.KernelEventHotUsersFallback,
		"stop",
		"start",
	}
	if got := eventKinds(res.Events); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for _, ev := range res.Events {
		if ev.Kernel != "xray" || ev.Revision != 78 || ev.TraceID != "trace-xray-fail" {
			t.Fatalf("unexpected event metadata: %+v", ev)
		}
	}
}

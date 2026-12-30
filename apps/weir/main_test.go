package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/selfupdate"
)

func captureDispatchOutput(t *testing.T, args []string) (int, string, string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	code := dispatch(args)
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	outB, _ := io.ReadAll(outR)
	errB, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return code, string(outB), string(errB)
}

func TestDispatchUsesSelfUpdateLocalRoleWithoutGuessing(t *testing.T) {
	oldRoleFile := selfupdate.RoleFile
	t.Cleanup(func() { selfupdate.RoleFile = oldRoleFile })

	dir := t.TempDir()
	roleFile := filepath.Join(dir, "role")
	selfupdate.RoleFile = roleFile
	// 即使同目录存在配置文件，角色文件缺失或非法时也不猜角色，直接打印通用用法并退出 2。
	_ = os.WriteFile(filepath.Join(dir, "agent.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600)

	code, stdout, stderr := captureDispatchOutput(t, nil)
	if code != 2 {
		t.Fatalf("missing role exit = %d, want 2 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if !strings.HasPrefix(stdout, "用法：\n") {
		t.Fatalf("missing role should print generic usage, got stdout=%q stderr=%q", stdout, stderr)
	}

	_ = os.WriteFile(roleFile, []byte("invalid\n"), 0o644)
	code, stdout, stderr = captureDispatchOutput(t, nil)
	if code != 2 {
		t.Fatalf("invalid role exit = %d, want 2 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if !strings.HasPrefix(stdout, "用法：\n") {
		t.Fatalf("invalid role should print generic usage, got stdout=%q stderr=%q", stdout, stderr)
	}

	_ = os.WriteFile(roleFile, []byte("gate\n"), 0o644)
	code, stdout, stderr = captureDispatchOutput(t, nil)
	if code != 2 {
		t.Fatalf("gate non-tty exit = %d, want 2 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "用法（Gate）：") {
		t.Fatalf("gate role should print gate usage, got stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestUsageForRole(t *testing.T) {
	gateUsage := usageForRole("gate")
	for _, want := range []string{"weir gate", "weir self-update", "weir version", "Gate 中文菜单"} {
		if !strings.Contains(gateUsage, want) {
			t.Fatalf("gate usage missing %q:\n%s", want, gateUsage)
		}
	}
	for _, forbid := range []string{"weir center", "weir kernel", "weir dsh", "weir laya", "打开中心"} {
		if strings.Contains(gateUsage, forbid) {
			t.Fatalf("gate usage must not contain center command %q:\n%s", forbid, gateUsage)
		}
	}

	centerUsage := usageForRole("center")
	for _, want := range []string{"weir center", "weir kernel", "weir dsh"} {
		if !strings.Contains(centerUsage, want) {
			t.Fatalf("center usage missing %q:\n%s", want, centerUsage)
		}
	}
	for _, forbid := range []string{"weir gate", "weir scout", "weir laya"} {
		if strings.Contains(centerUsage, forbid) {
			t.Fatalf("center usage must not contain %q:\n%s", forbid, centerUsage)
		}
	}

	standaloneUsage := usageForRole("standalone")
	for _, want := range []string{"weir center", "weir gate", "weir scout", "weir kernel", "weir dsh"} {
		if !strings.Contains(standaloneUsage, want) {
			t.Fatalf("standalone usage missing %q:\n%s", want, standaloneUsage)
		}
	}
	if strings.Contains(standaloneUsage, "weir laya") {
		t.Fatalf("standalone usage must not contain weir laya:\n%s", standaloneUsage)
	}
}

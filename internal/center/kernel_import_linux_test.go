//go:build linux

package center

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernels"
)

const kernelImportServiceUID = 65534
const kernelImportServiceGID = 65533

var kernelImportFixture = append(testELF(elf.EM_X86_64), []byte("offline kernel fixture")...)

func TestKernelImportServiceOwnership(t *testing.T) {
	parallelTest(t)
	// Reuse this test executable after dropping privileges in a separate process.
	if dir := os.Getenv("WEIR_TEST_KERNEL_IMPORT_ROOT"); dir != "" {
		checkImportedKernelAsService(t, dir)
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("requires root to run the service-account subprocess")
	}
	root, err := os.MkdirTemp("", "weir-test-kernel-import-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	serviceRoot := filepath.Join(root, "service")
	if err := os.Mkdir(serviceRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(serviceRoot, kernelImportServiceUID, kernelImportServiceGID); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "offline")
	if err := os.WriteFile(source, []byte(kernelImportFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(serviceRoot, "config.json")
	for name, cfg := range map[string]Config{"explicit": {DataDir: filepath.Join(serviceRoot, "configured", "data")}, "default": {}} {
		t.Run(name, func(t *testing.T) {
			dir := cfg.DataDir
			if dir == "" {
				dir = filepath.Join(serviceRoot, "data")
			}
			want := sha256.Sum256(kernelImportFixture)
			if sum, err := ImportKernel(configPath, cfg, "mihomo", "v1.2.3", "amd64", source); err != nil || sum != hex.EncodeToString(want[:]) {
				t.Fatalf("ImportKernel = %q, %v", sum, err)
			}
			cache := filepath.Join(dir, "kernels")
			if err := filepath.WalkDir(cache, func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := os.Lstat(path)
				if err != nil {
					return err
				}
				owner := info.Sys().(*syscall.Stat_t)
				if owner.Uid != kernelImportServiceUID || owner.Gid != kernelImportServiceGID {
					t.Errorf("%s owner = %d:%d", path, owner.Uid, owner.Gid)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/proc/self/exe", "-test.run=^TestKernelImportServiceOwnership$", "-test.v")
			cmd.Env = append(os.Environ(), "WEIR_TEST_KERNEL_IMPORT_ROOT="+cache)
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: kernelImportServiceUID, Gid: kernelImportServiceGID}}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("service account: %v\n%s", err, out)
			}
			t.Logf("root ImportKernel → service UID:GID %d:%d\n%s", kernelImportServiceUID, kernelImportServiceGID, out)
		})
	}
}

func checkImportedKernelAsService(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() != kernelImportServiceUID || os.Getegid() != kernelImportServiceGID {
		t.Fatal("test did not switch account")
	}
	cache := kernels.Cache{Dir: dir}
	want := sha256.Sum256(kernelImportFixture)
	digest := hex.EncodeToString(want[:])
	if _, sum, err := cache.Get("mihomo", "1.2.3", "amd64"); err != nil || sum != digest {
		t.Fatalf("Get = %q, %v", sum, err)
	}
	if _, sum, err := cache.Verify("mihomo", "1.2.3", "amd64"); err != nil || sum != digest {
		t.Fatalf("Verify = %q, %v", sum, err)
	}
	file, sum, err := cache.OpenVerified("mihomo", "1.2.3", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(file)
	if err = errors.Join(err, file.Close()); err != nil || sum != digest || string(body) != string(kernelImportFixture) {
		t.Fatalf("OpenVerified = %q, %q, %v", body, sum, err)
	}
	replacement, err := cache.Put("mihomo", "1.2.3", "amd64", []byte("service replacement"))
	if err != nil || replacement == digest {
		t.Fatalf("Put = %q, %v", replacement, err)
	}
	if _, sum, err := cache.Verify("mihomo", "1.2.3", "amd64"); err != nil || sum != replacement {
		t.Fatalf("Verify replacement = %q, %v", sum, err)
	}
	if err := cache.Remove("mihomo", "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cache.Get("mihomo", "1.2.3", "amd64"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Get after Remove = %v", err)
	}
	t.Log("Get, Verify, OpenVerified, Put, Verify replacement and Remove succeeded")
}

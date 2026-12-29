package center

import (
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shusfun/weir/internal/kernels"
)

func TestImportKernelValidatesLinuxBinaryFormatAndArch(t *testing.T) {
	parallelTest(t)
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	dataDir := filepath.Join(tmp, "data")
	cfg := Config{DataDir: dataDir}
	cache := kernels.Cache{Dir: filepath.Join(dataDir, "kernels")}

	peBytes := append([]byte{'M', 'Z', 0x90, 0x00}, make([]byte, 128)...)
	peFile := filepath.Join(tmp, "bad.exe")
	if err := os.WriteFile(peFile, peBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportKernel(cfgPath, cfg, "mihomo", "v1.19.33", "amd64", peFile); err == nil || err.Error() != "kernel_binary_not_elf" {
		t.Fatalf("ImportKernel(PE) err = %v, want kernel_binary_not_elf", err)
	}
	if _, _, err := cache.Get("mihomo", "1.19.33", "amd64"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("PE file must not be cached, got err = %v", err)
	}

	arm64ELF := testELF(elf.EM_AARCH64)
	arm64File := filepath.Join(tmp, "mihomo-arm64")
	if err := os.WriteFile(arm64File, arm64ELF, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportKernel(cfgPath, cfg, "mihomo", "v1.19.33", "amd64", arm64File); err == nil || err.Error() != "kernel_binary_architecture_mismatch" {
		t.Fatalf("ImportKernel(arm64 as amd64) err = %v, want kernel_binary_architecture_mismatch", err)
	}
	if _, _, err := cache.Get("mihomo", "1.19.33", "amd64"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mismatched ELF must not be cached, got err = %v", err)
	}

	amd64ELF := testELF(elf.EM_X86_64)
	amd64File := filepath.Join(tmp, "mihomo-amd64")
	if err := os.WriteFile(amd64File, amd64ELF, 0o600); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256(amd64ELF)
	sum, err := ImportKernel(cfgPath, cfg, "mihomo", "v1.19.33", "amd64", amd64File)
	if err != nil {
		t.Fatalf("ImportKernel(valid amd64 ELF) unexpected error: %v", err)
	}
	if sum != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("ImportKernel sum = %q, want %q", sum, hex.EncodeToString(wantSum[:]))
	}
	if _, gotSum, err := cache.Verify("mihomo", "1.19.33", "amd64"); err != nil || gotSum != sum {
		t.Fatalf("cache.Verify = %q, %v; want %q, nil", gotSum, err, sum)
	}
}

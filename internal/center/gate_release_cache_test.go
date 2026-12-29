package center

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// seedCachedGateProgram 预置与 cachedGateProgram 对齐的磁盘缓存程序及其 SHA-256 摘要，
// 使非同架构/非 Linux 宿主测试不会触发后台下载任务占用假 Gate 动作队列。
func seedCachedGateProgram(t *testing.T, s *Server, version, arch string) {
	t.Helper()
	dir := filepath.Join(s.dataDir(), "releases", version, arch)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := []byte("weir-bin-" + version + "-" + arch)
	sum := sha256.Sum256(bin)
	binPath := filepath.Join(dir, "weir")
	if err := os.WriteFile(binPath, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binPath+".sha256", []byte(hex.EncodeToString(sum[:])), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCachedGateProgramReadyWhenSeeded(t *testing.T) {
	withCenterVersion(t, "0.1.20")
	s := &Server{Config: Config{DataDir: t.TempDir()}}
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}

	if _, _, _, ready, err := s.cachedGateProgram(otherArch); err != nil || ready {
		t.Fatalf("before seed: ready=%v err=%v, want false/nil", ready, err)
	}

	seedCachedGateProgram(t, s, "0.1.20", otherArch)
	bin, sha, size, ready, err := s.cachedGateProgram(otherArch)
	if err != nil || !ready || len(sha) != 64 || size <= 0 {
		t.Fatalf("after seed: bin=%q sha=%q size=%d ready=%v err=%v", bin, sha, size, ready, err)
	}
	wantSHA := sha256.Sum256([]byte("weir-bin-0.1.20-" + otherArch))
	if sha != hex.EncodeToString(wantSHA[:]) {
		t.Fatalf("sha=%q, want %q", sha, hex.EncodeToString(wantSHA[:]))
	}

	if err := os.WriteFile(bin+".sha256", []byte(strings.Repeat("0", 64)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ready, err := s.cachedGateProgram(otherArch); err != nil || ready {
		t.Fatalf("corrupted sha: ready=%v err=%v, want false/nil", ready, err)
	}
}

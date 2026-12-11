package kernels

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheFingerprintAndVerify(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	if _, err := c.Put("xray", "26.3.27", "amd64", []byte("original")); err != nil {
		t.Fatal(err)
	}
	path, digest, err := c.Get("xray", "26.3.27", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Get("xray", "26.3.27", "amd64"); err != nil || got != digest {
		t.Fatalf("cached Get = %q, %v", got, err)
	}
	oldTime := time.Now().Add(-time.Hour)
	if err := os.WriteFile(path, []byte("tampered"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Get("xray", "26.3.27", "amd64"); err == nil {
		t.Fatal("same-length tamper returned")
	}
	if err := os.WriteFile(path, []byte("original"), 0755); err != nil {
		t.Fatal(err)
	}
	shaPath := filepath.Join(filepath.Dir(path), "sha256")
	if err := os.WriteFile(shaPath, []byte(digest+"bad"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Verify("xray", "26.3.27", "amd64"); err == nil {
		t.Fatal("Verify accepted altered sha256 file")
	}
}

func TestCacheExternalWriteAndRemoval(t *testing.T) {
	dir := t.TempDir()
	c := Cache{Dir: dir}
	versionDir := filepath.Join(dir, "xray", "1.2.3", "amd64")
	if err := os.MkdirAll(versionDir, 0755); err != nil {
		t.Fatal(err)
	}
	binary := []byte("external binary")
	if err := os.WriteFile(filepath.Join(versionDir, "xray"), binary, 0755); err != nil {
		t.Fatal(err)
	}
	sum := digestBytes(binary)
	if err := os.WriteFile(filepath.Join(versionDir, "sha256"), []byte(sum), 0644); err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Get("xray", "1.2.3", "amd64"); err != nil || got != sum {
		t.Fatalf("external cache Get = %q, %v", got, err)
	}
	if err := c.RemoveArch("xray", "1.2.3", "amd64"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Get("xray", "1.2.3", "amd64"); err == nil {
		t.Fatal("removed cache returned")
	}
}

func TestCachePutReplacesExistingFiles(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	if _, err := c.Put("mihomo", "1.0.0", "arm64", []byte("first")); err != nil {
		t.Fatal(err)
	}
	want := digestBytes([]byte("second"))
	if _, err := c.Put("mihomo", "1.0.0", "arm64", []byte("second")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Get("mihomo", "1.0.0", "arm64"); err != nil || got != want {
		t.Fatalf("replacement Get = %q, %v", got, err)
	}
}

func TestCacheConcurrentPublicationKeepsVerifiedBodyAndDigestTogether(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	if _, err := c.Put("xray", "26.3.27", "amd64", []byte("initial")); err != nil {
		t.Fatal(err)
	}
	const writers, readers, rounds = 5, 4, 20
	start := make(chan struct{})
	var wg sync.WaitGroup
	var verifiedReads atomic.Int32
	errs := make(chan error, (writers+readers)*rounds)
	for writer := range writers {
		wg.Add(1)
		go func(writer int) {
			defer wg.Done()
			<-start
			for round := range rounds {
				body := []byte(fmt.Sprintf("writer=%d round=%d payload=%s", writer, round, strings.Repeat("x", 1024)))
				if _, err := c.Put("xray", "26.3.27", "amd64", body); err != nil {
					errs <- err
					return
				}
			}
		}(writer)
	}
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range rounds {
				file, digest, err := c.OpenVerified("xray", "26.3.27", "amd64")
				if err != nil {
					t.Errorf("OpenVerified during publication: %v", err)
					continue
				}
				body, readErr := io.ReadAll(file)
				file.Close()
				if readErr != nil || digestBytes(body) != digest {
					errs <- fmt.Errorf("read verified publication: digest matched=%t, read error=%v", digestBytes(body) == digest, readErr)
				} else {
					verifiedReads.Add(1)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	if verifiedReads.Load() == 0 {
		t.Error("no successful verified reads")
	}
	for err := range errs {
		t.Error(err)
	}
}

func TestCacheOpenVerifiedBindsDigestToFileHandle(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	body := []byte("verified object")
	want, err := c.Put("xray", "1.2.3", "amd64", body)
	if err != nil {
		t.Fatal(err)
	}
	f, got, err := c.OpenVerified("xray", "1.2.3", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	read, err := io.ReadAll(f)
	if err != nil || got != want || !bytes.Equal(read, body) {
		t.Fatalf("verified body = %q digest=%q err=%v", read, got, err)
	}
}

func TestCacheRemoveOppositeLockOrdersComplete(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	first, second := oppositeCacheLockOrders(t, c)
	for _, version := range []string{first, second} {
		for _, arch := range []string{"amd64", "arm64"} {
			if _, err := c.Put("xray", version, arch, []byte(version+"-"+arch)); err != nil {
				t.Fatal(err)
			}
		}
	}
	start := make(chan struct{})
	done := make(chan error, 4)
	for _, version := range []string{first, second} {
		version := version
		go func() {
			<-start
			for range 24 {
				if err := c.Remove("xray", version); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
		go func() {
			<-start
			for i := range 24 {
				arch := []string{"amd64", "arm64"}[i%2]
				body := []byte(fmt.Sprintf("%s-%s-%d", version, arch, i))
				if _, err := c.Put("xray", version, arch, body); err != nil {
					done <- err
					return
				}
				if _, _, err := c.Get("xray", version, arch); err != nil && !errors.Is(err, os.ErrNotExist) {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	close(start)
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for range 4 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-timeout.C:
			t.Fatal("opposite-order version removals deadlocked")
		}
	}
}

func oppositeCacheLockOrders(t *testing.T, c Cache) (string, string) {
	t.Helper()
	seen := map[[2]int]string{}
	for i := range 200_000 {
		version := fmt.Sprintf("v%06d", i)
		amd64, _ := c.path("xray", version, "amd64")
		arm64, _ := c.path("xray", version, "arm64")
		a := cachePublicationLockFor(amd64).slot
		b := cachePublicationLockFor(arm64).slot
		if a == b {
			continue
		}
		if other, ok := seen[[2]int{b, a}]; ok {
			return other, version
		}
		seen[[2]int{a, b}] = version
	}
	t.Fatal("failed to find opposite lock slot pairs")
	return "", ""
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

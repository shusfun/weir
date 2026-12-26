package gate

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestDownloadCoordinatorCancellationDoesNotLeakTheSlot(t *testing.T) {
	var d downloadCoordinator
	release, err := d.acquire(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := d.acquire(ctx, true); err == nil {
		t.Fatal("parallel download bypassed slot")
	}
	release()
	release()
	unlock, err := d.acquire(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestLegacyKernelDownloadRangeResumeAndMaxSize(t *testing.T) {
	payload := bytes.Repeat([]byte("legacy-xray-binary-"), 64)
	wantSHA := sumOf(payload)
	split := 256
	var attempt int
	var sawRange string
	rejectOversize := false

	a := testAgent(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/kernels/xray/1.8.0" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if rejectOversize {
			w.Header().Set("Content-Length", strconv.FormatInt(contracts.MaxKernelArchiveBytes+1, 10))
			w.WriteHeader(http.StatusOK)
			return
		}
		attempt++
		if attempt == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload[:split])
			return
		}
		sawRange = r.Header.Get("Range")
		http.ServeContent(w, r, "xray", time.Time{}, bytes.NewReader(payload))
	})

	spec := contracts.Kernel{Version: "1.8.0", SHA256: wantSHA}
	// 1. 首次拉取提前断开，保留 kernel-downloads 下的 .part。
	if _, err := a.downloadKernel(t.Context(), "xray", spec); err == nil {
		t.Fatal("expected first truncated /agent/kernels/ download to fail")
	}
	partPath := filepath.Join(a.P.Data, "kernel-downloads", "xray-1.8.0-"+wantSHA+".part")
	if st, err := os.Stat(partPath); err != nil || st.Size() != int64(split) {
		t.Fatalf("legacy kernel partial size = (%v, %v), want %d", st, err, split)
	}

	// 2. 再次调用从 .part 发 Range 206 续传并按 SHA256 校验通过。
	got, err := a.downloadKernel(t.Context(), "xray", spec)
	if err != nil {
		t.Fatalf("resumed downloadKernel = %v", err)
	}
	if sawRange != fmt.Sprintf("bytes=%d-", split) {
		t.Fatalf("Range header = %q, want bytes=%d-", sawRange, split)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("resumed legacy kernel bytes mismatch")
	}
	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Fatalf("expected legacy .part cleaned after completion, err=%v", err)
	}

	// 3. 当服务端声明超过 contracts.MaxKernelArchiveBytes 时，downloadKernel 拒绝超限。
	rejectOversize = true
	if _, err := a.downloadKernel(t.Context(), "xray", contracts.Kernel{Version: "1.8.0", SHA256: strings.Repeat("b", 64)}); err == nil || !strings.Contains(err.Error(), "过大") {
		t.Fatalf("expected MaxKernelArchiveBytes enforcement error, got %v", err)
	}
}

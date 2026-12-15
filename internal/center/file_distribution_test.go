package center

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent"
)

func TestCenterFileDistributionServesRangeAndRecordsOnlyMetadata(t *testing.T) {
	s, _ := newInstalledServer(t)
	body := []byte("center fallback verified bytes")
	path := filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(requestLog)
	router.GET("/asset", func(c *gin.Context) {
		c.Set("gate", &ent.Gate{ID: 123})
		s.distributeFile(c, path)
	})
	trace := strings.Repeat("d", 32)
	r := httptest.NewRequest(http.MethodGet, "/asset", nil)
	r.Header.Set("Range", "bytes=7-14")
	r.Header.Set("traceparent", "00-"+trace+"-1111111111111111-01")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), body[7:15]) || w.Header().Get("Content-Range") == "" {
		t.Fatalf("range: %d %q", w.Code, w.Body.String())
	}
	rows, err := s.Store.Ent.Audit.Query().All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Action != "asset.distribute" {
			continue
		}
		found = true
		if row.Result != "ok" || row.Target != "123" || row.Detail["trace_id"] != trace || len(row.Detail) != 6 {
			t.Fatalf("distribution record: %+v", row)
		}
	}
	if !found {
		t.Fatal("distribution record missing")
	}
}

func TestKernelArchiveCacheReservesSpaceAndPrunesExpiredPartials(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old, recent, active := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for _, name := range []string{old, recent, active + ".part"} {
		file, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		size := int64(150 << 20)
		if name == active+".part" {
			size = 8
		}
		if err = file.Truncate(size); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(dir, old), now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := pruneKernelArchiveDir(t.Context(), dir, 200<<20, active, now); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{old, recent} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal("cache not bounded", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, active+".part")); err != nil {
		t.Fatal("active resumable partial removed", err)
	}
	if err := os.Chtimes(filepath.Join(dir, active+".part"), now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := pruneKernelArchiveDir(t.Context(), dir, 0, "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, active+".part")); !os.IsNotExist(err) {
		t.Fatal("expired partial retained")
	}
}

func TestCenterFileDistributionBusyReturns503AndSixKeyAudit(t *testing.T) {
	oldVer := buildinfo.Version
	buildinfo.Version = "0.1.20"
	t.Cleanup(func() { buildinfo.Version = oldVer })

	oldWait := distributionLockWait
	distributionLockWait = 10 * time.Millisecond
	t.Cleanup(func() { distributionLockWait = oldWait })

	s, _, fg := setupGate(t)
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}
	if err := s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetArch(otherArch).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	relDir := filepath.Join(s.dataDir(), "releases", "0.1.20", otherArch)
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	weirBytes := []byte("cached-weir-binary")
	sum := sha256.Sum256(weirBytes)
	wantSum := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(relDir, "weir"), weirBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "weir.sha256"), []byte(wantSum), 0o644); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	var holderErr error
	var holderWG sync.WaitGroup
	holderWG.Add(1)
	go func() {
		defer holderWG.Done()
		holderErr = s.Store.Lock.Do(t.Context(), "center-file-distribution", func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		holderWG.Wait()
	})

	reqPath := "/api/v1/agent/release/0.1.20"
	req := httptest.NewRequest(http.MethodGet, "https://example.com"+reqPath, nil)
	for k, v := range fg.requestHeaders(reqPath) {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	fg.c.router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("busy agentRelease = %d %s, want 503", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Retry-After"); got != "10" {
		t.Fatalf("Retry-After = %q, want 10", got)
	}
	if got := w.Header().Get("X-Release-SHA256"); got != "" {
		t.Fatalf("busy response must not set X-Release-SHA256, got %q", got)
	}
	var errBody struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("decode error: %v (%s)", err, w.Body.String())
	}
	if errBody.Error.Code != "distribution_busy" {
		t.Fatalf("error code = %q, want distribution_busy", errBody.Error.Code)
	}

	rows, err := s.Store.Ent.Audit.Query().All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var distRow *ent.Audit
	for _, row := range rows {
		if row.Action == "asset.distribute" {
			distRow = row
		}
	}
	if distRow == nil {
		t.Fatal("asset.distribute audit row missing")
	}
	if distRow.Result != "failed" || len(distRow.Detail) != 6 || distRow.Detail["status"] != float64(503) {
		t.Fatalf("audit row = result=%q detail=%+v", distRow.Result, distRow.Detail)
	}

	// 释放锁后正常分发并带 X-Release-SHA256 头。
	releaseOnce.Do(func() { close(release) })
	holderWG.Wait()
	if holderErr != nil {
		t.Fatal(holderErr)
	}
	req2 := httptest.NewRequest(http.MethodGet, "https://example.com"+reqPath, nil)
	for k, v := range fg.requestHeaders(reqPath) {
		req2.Header.Set(k, v)
	}
	w2 := httptest.NewRecorder()
	fg.c.router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK || w2.Header().Get("X-Release-SHA256") != wantSum || !bytes.Equal(w2.Body.Bytes(), weirBytes) {
		t.Fatalf("normal agentRelease = %d sum=%q body=%q", w2.Code, w2.Header().Get("X-Release-SHA256"), w2.Body.String())
	}
}

func TestCenterFileDistributionReleaseDownloadingReturns503RetryAfter(t *testing.T) {
	oldVer := buildinfo.Version
	buildinfo.Version = "0.1.20"
	t.Cleanup(func() { buildinfo.Version = oldVer })

	oldWait := gateProgramWait
	gateProgramWait = 25 * time.Millisecond
	t.Cleanup(func() { gateProgramWait = oldWait })

	s, admin, fg := setupGate(t)
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}
	if err := s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetArch(otherArch).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/shusfun/weir/releases/tags/v0.1.20" {
			once.Do(func() { close(started) })
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		srv.Close()
	})
	u, _ := url.Parse(srv.URL)
	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}

	// 1. agentRelease 超时返回 503 release_downloading + Retry-After: 10，且不带 X-Release-SHA256。
	reqPath := "/api/v1/agent/release/0.1.20"
	req := httptest.NewRequest(http.MethodGet, "https://example.com"+reqPath, nil)
	for k, v := range fg.requestHeaders(reqPath) {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	fg.c.router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "10" || w.Header().Get("X-Release-SHA256") != "" {
		t.Fatalf("downloading agentRelease = %d retry=%q sha=%q body=%s", w.Code, w.Header().Get("Retry-After"), w.Header().Get("X-Release-SHA256"), w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"code":"release_downloading"`) {
		t.Fatalf("agentRelease body = %s", w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("download job did not reach GitHub stub")
	}

	// 2. gateBundle 超时同样返回 503 release_downloading + Retry-After: 10。
	wb := admin.do(http.MethodGet, "/install/gate.tar.gz?arch="+otherArch, nil, nil)
	if wb.Code != http.StatusServiceUnavailable || wb.Header().Get("Retry-After") != "10" || !strings.Contains(wb.Body.String(), `"code":"release_downloading"`) {
		t.Fatalf("downloading gateBundle = %d retry=%q body=%s", wb.Code, wb.Header().Get("Retry-After"), wb.Body.String())
	}

	// 3. 调用方 ctx 取消时返回 ctx.Err()，不误判为 errReleaseDownloading。
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.gateProgram(cancelCtx, otherArch); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled gateProgram err = %v, want context.Canceled", err)
	}
}

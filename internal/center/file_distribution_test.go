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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"golang.org/x/sync/errgroup"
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

	// 同时占满 release scope 的 N=3 个并发槽位（slot-0, slot-1, slot-2）。
	slots := scopeSlotCount(distScopeRelease)
	entered := make(chan struct{}, slots)
	release := make(chan struct{})
	var releaseOnce sync.Once
	var holderErr atomic.Value
	var holderWG sync.WaitGroup
	for i := 0; i < slots; i++ {
		slotName := "center-file-dist:release:slot-" + itoa(i)
		holderWG.Add(1)
		go func() {
			defer holderWG.Done()
			err := s.Store.Lock.Do(t.Context(), slotName, func(context.Context) error {
				entered <- struct{}{}
				<-release
				return nil
			})
			if err != nil {
				holderErr.Store(err)
			}
		}()
	}
	for i := 0; i < slots; i++ {
		<-entered
	}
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
	retrySec, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || retrySec < distributionRetryAfterMin || retrySec > distributionRetryAfterMax {
		t.Fatalf("Retry-After = %q, want [%d, %d]", w.Header().Get("Retry-After"), distributionRetryAfterMin, distributionRetryAfterMax)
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

	// 释放槽位后正常分发并带 X-Release-SHA256 头。
	releaseOnce.Do(func() { close(release) })
	holderWG.Wait()
	if v := holderErr.Load(); v != nil {
		t.Fatal(v)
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
		s.stopAssetPrepares()
	})
	u, _ := url.Parse(srv.URL)
	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}

	// 1. 未缓存异构 release 不阻塞等待，必须在 < 500ms 内立即返回 503 asset_preparing + Retry-After: 5，且不带 X-Release-SHA256。
	reqPath := "/api/v1/agent/release/0.1.20"
	req := httptest.NewRequest(http.MethodGet, "https://example.com"+reqPath, nil)
	for k, v := range fg.requestHeaders(reqPath) {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	startAt := time.Now()
	fg.c.router.ServeHTTP(w, req)
	elapsed := time.Since(startAt)

	if elapsed >= 500*time.Millisecond {
		t.Fatalf("uncached agentRelease blocked for %v, want < 500ms", elapsed)
	}
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "5" || w.Header().Get("X-Release-SHA256") != "" {
		t.Fatalf("preparing agentRelease = %d retry=%q sha=%q body=%s", w.Code, w.Header().Get("Retry-After"), w.Header().Get("X-Release-SHA256"), w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"code":"asset_preparing"`) {
		t.Fatalf("agentRelease body = %s", w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background prepare job did not reach GitHub stub")
	}

	// 2. gateBundle 同样立即返回 503 release_downloading + Retry-After: 10。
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

func TestCenterDistributionSevenGatesRateLimitedRelease(t *testing.T) {
	oldVer := buildinfo.Version
	buildinfo.Version = "0.1.20"
	t.Cleanup(func() { buildinfo.Version = oldVer })

	oldMin, oldMax := distributionRetryAfterMin, distributionRetryAfterMax
	distributionRetryAfterMin, distributionRetryAfterMax = 0, 0
	t.Cleanup(func() {
		distributionRetryAfterMin, distributionRetryAfterMax = oldMin, oldMax
	})

	oldBase, oldMaxBackoff := fetch.TransientBackoffBase, fetch.TransientBackoffMax
	fetch.TransientBackoffBase = 80 * time.Millisecond
	fetch.TransientBackoffMax = 160 * time.Millisecond
	t.Cleanup(func() {
		fetch.TransientBackoffBase = oldBase
		fetch.TransientBackoffMax = oldMaxBackoff
	})

	s, admin, fg1 := setupGate(t)
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}

	// 通过 worker-policy 设置全局最低限速 64 KiB/s，驱动 distPacer 对全部并发槽实施总量限流。
	const rateBps = 64 << 10
	if err := s.Store.Ent.Setting.Create().SetKey(workerPolicyKey).SetValue(map[string]any{
		"schema":   1,
		"external": map[string]any{},
		"site":     map[string]any{"bandwidth_bytes_per_second": rateBps},
	}).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}

	relDir := filepath.Join(s.dataDir(), "releases", "0.1.20", otherArch)
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	releaseBody := bytes.Repeat([]byte("weir-release-stream-chunk-012345"), 1024) // 32 KiB
	sum := sha256.Sum256(releaseBody)
	wantSHA := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(relDir, "weir"), releaseBody, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "weir.sha256"), []byte(wantSHA), 0o644); err != nil {
		t.Fatal(err)
	}

	gates := make([]*fakeGate, 7)
	gates[0] = fg1
	for i := 1; i < 7; i++ {
		gates[i] = pairFakeGate(t, admin)
	}
	for _, g := range gates {
		if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetArch(otherArch).Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	var busyCount atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusCaptureWriter{ResponseWriter: w}
		fg1.c.router.ServeHTTP(rec, r)
		if r.URL.Path == "/api/v1/agent/release/0.1.20" && rec.status == http.StatusServiceUnavailable {
			busyCount.Add(1)
		}
	}))
	t.Cleanup(srv.Close)

	dests := make([]string, 7)
	startAt := time.Now()
	var eg errgroup.Group
	for i, g := range gates {
		i, g := i, g
		dest := filepath.Join(t.TempDir(), "weir-"+itoa(i))
		dests[i] = dest
		baseClient := srv.Client()
		authedClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				cloned := req.Clone(req.Context())
				cloned.Header.Set("Authorization", "Bearer "+g.bearer)
				return baseClient.Transport.RoundTrip(cloned)
			}),
		}
		eg.Go(func() error {
			return fetch.Download(t.Context(), fetch.Request{
				URLs:                 []string{srv.URL + "/api/v1/agent/release/0.1.20"},
				Dest:                 dest,
				SHA256:               wantSHA,
				MaxSize:              int64(len(releaseBody)),
				HTTP:                 authedClient,
				MinSpeed:             -1,
				TransientRetryBudget: 30 * time.Second,
			})
		})
	}
	if err := eg.Wait(); err != nil {
		t.Fatalf("7 gates concurrent release download failed: %v", err)
	}
	elapsed := time.Since(startAt)

	if busyCount.Load() <= 6 {
		t.Fatalf("expected > 6 HTTP 503 distribution_busy responses under N=3 rate limit, got %d", busyCount.Load())
	}
	// 7 * 32 KiB = 224 KiB @ 64 KiB/s 全局共享带宽至少持续约 3.5s（留余量检查 >= 2.5s）。
	if elapsed < 2500*time.Millisecond {
		t.Fatalf("total elapsed = %v, expected >= 2.5s proving global distPacer bounded rate", elapsed)
	}
	for i, dest := range dests {
		got, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("gate %d read file err: %v", i, err)
		}
		gotSum := sha256.Sum256(got)
		if hex.EncodeToString(gotSum[:]) != wantSHA || !bytes.Equal(got, releaseBody) {
			t.Fatalf("gate %d sha256 mismatch: got %x want %s", i, gotSum, wantSHA)
		}
	}
}

func TestCenterDistributionThreeGatesUncachedKernelArchiveSingleflight(t *testing.T) {
	oldBase, oldMax := fetch.TransientBackoffBase, fetch.TransientBackoffMax
	fetch.TransientBackoffBase = 30 * time.Millisecond
	fetch.TransientBackoffMax = 60 * time.Millisecond
	t.Cleanup(func() {
		fetch.TransientBackoffBase = oldBase
		fetch.TransientBackoffMax = oldMax
	})

	s, admin, fg1 := setupGate(t)
	g2 := pairFakeGate(t, admin)
	g3 := pairFakeGate(t, admin)
	gates := []*fakeGate{fg1, g2, g3}

	archiveBody := bytes.Repeat([]byte("kernel-archive-zip-payload-"), 128)
	sum := sha256.Sum256(archiveBody)
	wantSHA := hex.EncodeToString(sum[:])

	var upstreamHits atomic.Int32
	gateUpstream := make(chan struct{})
	var closeUpstreamOnce sync.Once
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		<-gateUpstream
		http.ServeContent(w, r, "xray.zip", time.Time{}, bytes.NewReader(archiveBody))
	}))
	t.Cleanup(func() {
		closeUpstreamOnce.Do(func() { close(gateUpstream) })
		upstream.Close()
		s.stopAssetPrepares()
	})
	s.GitHub = &ghrelease.Client{HTTP: upstream.Client()}

	if err := s.saveKernelArtifact(t.Context(), contracts.KernelArtifact{
		Schema:  contracts.KernelArtifactVersion,
		Kernel:  "xray",
		Version: "26.3.27",
		Arch:    "amd64",
		URLs:    []string{upstream.URL + "/o/r/xray.zip"},
		SHA256:  wantSHA,
		Size:    int64(len(archiveBody)),
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewTLSServer(fg1.c.router)
	t.Cleanup(srv.Close)

	// 1. 首批 3 台 Gate 同时请求未缓存内核，均应在 < 500ms 内返回 503 asset_preparing + Retry-After: 5。
	var firstWG sync.WaitGroup
	firstErrs := make([]error, 3)
	for i, g := range gates {
		i, g := i, g
		firstWG.Add(1)
		go func() {
			defer firstWG.Done()
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/v1/agent/kernel-assets/xray/26.3.27", nil)
			req.Header.Set("Authorization", "Bearer "+g.bearer)
			started := time.Now()
			resp, err := srv.Client().Do(req)
			if err != nil {
				firstErrs[i] = err
				return
			}
			defer resp.Body.Close()
			if time.Since(started) >= 500*time.Millisecond {
				firstErrs[i] = errors.New("initial response exceeded 500ms")
				return
			}
			if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
				firstErrs[i] = errors.New("unexpected status or Retry-After")
				return
			}
		}()
	}
	firstWG.Wait()
	for i, err := range firstErrs {
		if err != nil {
			t.Fatalf("gate %d first request err: %v", i, err)
		}
	}

	// 2. 放行上游响应，3 台 Gate 继续重试拉取，上游严格只请求 1 次，且 3 台全成功、SHA256 一致。
	closeUpstreamOnce.Do(func() { close(gateUpstream) })

	dests := make([]string, 3)
	var eg errgroup.Group
	for i, g := range gates {
		i, g := i, g
		dest := filepath.Join(t.TempDir(), "xray-"+itoa(i)+".zip")
		dests[i] = dest
		baseClient := srv.Client()
		authedClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				cloned := req.Clone(req.Context())
				cloned.Header.Set("Authorization", "Bearer "+g.bearer)
				return baseClient.Transport.RoundTrip(cloned)
			}),
		}
		eg.Go(func() error {
			return fetch.Download(t.Context(), fetch.Request{
				URLs:                 []string{srv.URL + "/api/v1/agent/kernel-assets/xray/26.3.27"},
				Dest:                 dest,
				SHA256:               wantSHA,
				MaxSize:              int64(len(archiveBody)),
				HTTP:                 authedClient,
				MinSpeed:             -1,
				TransientRetryBudget: 15 * time.Second,
			})
		})
	}
	if err := eg.Wait(); err != nil {
		t.Fatalf("3 gates concurrent kernel archive download failed: %v", err)
	}
	s.stopAssetPrepares()

	if upstreamHits.Load() != 1 {
		t.Fatalf("upstream fetch hits = %d, want 1 (singleflight)", upstreamHits.Load())
	}
	for i, dest := range dests {
		got, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("gate %d read archive err: %v", i, err)
		}
		if !bytes.Equal(got, archiveBody) {
			t.Fatalf("gate %d archive mismatch", i)
		}
	}
	// 验证缓存目录下仅保存目标文件，无 .part 残留。
	cacheEntries, err := os.ReadDir(filepath.Join(s.dataDir(), "kernel-archives"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cacheEntries) != 1 || cacheEntries[0].Name() != wantSHA {
		t.Fatalf("unexpected kernel-archives entries: %+v", cacheEntries)
	}
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

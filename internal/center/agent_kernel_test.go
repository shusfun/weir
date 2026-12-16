package center

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAgentKernelServesTheVerifiedOpenFile(t *testing.T) {
	s, _, fake := setupGate(t)
	body := []byte("kernel release body")
	want := sha256.Sum256(body)
	wantDigest := hex.EncodeToString(want[:])
	if _, err := s.kernelCache().Put("xray", "26.3.27", "amd64", body); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/kernels/:kernel/:version", func(c *gin.Context) {
		c.Set("gate", &ent.Gate{ID: int(fake.id), Arch: "amd64"})
		s.agentKernel(c)
	})
	request := httptest.NewRequest(http.MethodGet, "/kernels/xray/26.3.27", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("X-Kernel-SHA256") != wantDigest || response.Body.String() != string(body) {
		t.Fatalf("kernel response = status %d digest %q body %q", response.Code, response.Header().Get("X-Kernel-SHA256"), response.Body.String())
	}

	path, _, err := s.kernelCache().Get("xray", "26.3.27", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("tampered"), 0755); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/kernels/xray/26.3.27", nil))
	if response.Code != http.StatusNotFound || response.Header().Get("X-Kernel-SHA256") != "" || !strings.Contains(response.Body.String(), "kernel_not_found") {
		t.Fatalf("tampered kernel response = %d digest=%q body=%q", response.Code, response.Header().Get("X-Kernel-SHA256"), response.Body.String())
	}
}

func TestAgentNetbucketPrepareRangeAndTwoSlotLimit(t *testing.T) {
	s, _, fg := setupGate(t)
	body := bytes.Repeat([]byte("ip2region-v4-test-xdb-"), 32)
	sum := sha256.Sum256(body)
	wantSHA := hex.EncodeToString(sum[:])

	var upstreamHits atomic.Int32
	gateUpstream := make(chan struct{})
	var closeOnce sync.Once
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		<-gateUpstream
		http.ServeContent(w, r, "ip2region_v4.xdb", time.Time{}, bytes.NewReader(body))
	}))
	t.Cleanup(func() {
		closeOnce.Do(func() { close(gateUpstream) })
		upstream.Close()
		s.stopAssetPrepares()
	})
	s.GitHub = &ghrelease.Client{HTTP: upstream.Client()}
	s.netbucketURLs = map[string][]string{"v4": {upstream.URL + "/ip2region_v4.xdb"}}

	oldLookup := netbucketAssetLookup
	netbucketAssetLookup = func(family string) (contracts.NetbucketAsset, bool) {
		if family != "v4" {
			return contracts.NetbucketAsset{}, false
		}
		return contracts.NetbucketAsset{
			Family: "v4",
			Tag:    contracts.NetbucketTag,
			Name:   contracts.NetbucketV4Name,
			URLs:   []string{"https://example.invalid/ip2region_v4.xdb"},
			Size:   int64(len(body)),
			SHA256: wantSHA,
		}, true
	}
	t.Cleanup(func() { netbucketAssetLookup = oldLookup })

	// 1. 非法 family 返回 404。
	badReq := httptest.NewRequest(http.MethodGet, "https://example.com/api/v1/agent/netbucket/v5", nil)
	for k, v := range fg.requestHeaders("/api/v1/agent/netbucket/v5") {
		badReq.Header.Set(k, v)
	}
	bw := httptest.NewRecorder()
	fg.c.router.ServeHTTP(bw, badReq)
	if bw.Code != http.StatusNotFound || !strings.Contains(bw.Body.String(), "netbucket_not_found") {
		t.Fatalf("bad family = %d %s", bw.Code, bw.Body.String())
	}

	// 2. 未就绪时立刻返回 503 asset_preparing + Retry-After: 5，不阻塞。
	v4Path := "/api/v1/agent/netbucket/v4"
	req1 := httptest.NewRequest(http.MethodGet, "https://example.com"+v4Path, nil)
	for k, v := range fg.requestHeaders(v4Path) {
		req1.Header.Set(k, v)
	}
	w1 := httptest.NewRecorder()
	started := time.Now()
	fg.c.router.ServeHTTP(w1, req1)
	if time.Since(started) >= 500*time.Millisecond {
		t.Fatalf("uncached netbucket took %v, want < 500ms", time.Since(started))
	}
	if w1.Code != http.StatusServiceUnavailable || w1.Header().Get("Retry-After") != "5" || !strings.Contains(w1.Body.String(), `"code":"asset_preparing"`) {
		t.Fatalf("preparing netbucket = %d retry=%q body=%s", w1.Code, w1.Header().Get("Retry-After"), w1.Body.String())
	}

	// 3. 放行上游并等待准备完毕后，支持 Range/206 与 X-Netbucket-SHA256。
	closeOnce.Do(func() { close(gateUpstream) })
	s.prepareWG.Wait()
	if upstreamHits.Load() != 1 {
		t.Fatalf("netbucket upstream hits = %d, want 1", upstreamHits.Load())
	}

	rangeReq := httptest.NewRequest(http.MethodGet, "https://example.com"+v4Path, nil)
	rangeReq.Header.Set("Range", "bytes=10-29")
	for k, v := range fg.requestHeaders(v4Path) {
		rangeReq.Header.Set(k, v)
	}
	rw := httptest.NewRecorder()
	fg.c.router.ServeHTTP(rw, rangeReq)
	if rw.Code != http.StatusPartialContent || rw.Header().Get("X-Netbucket-SHA256") != wantSHA || !bytes.Equal(rw.Body.Bytes(), body[10:30]) {
		t.Fatalf("range netbucket = %d sha=%q body=%q", rw.Code, rw.Header().Get("X-Netbucket-SHA256"), rw.Body.String())
	}

	// 4. 占满 netbucket scope N=2 个槽位，第 3 个请求返回 503 distribution_busy。
	slots := scopeSlotCount(distScopeNetbucket)
	if slots != 2 {
		t.Fatalf("netbucket slot count = %d, want 2", slots)
	}
	entered := make(chan struct{}, slots)
	release := make(chan struct{})
	var relOnce sync.Once
	var wg sync.WaitGroup
	for i := 0; i < slots; i++ {
		name := "center-file-dist:netbucket:slot-" + itoa(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.Store.Lock.Do(t.Context(), name, func(context.Context) error {
				entered <- struct{}{}
				<-release
				return nil
			})
		}()
	}
	for i := 0; i < slots; i++ {
		<-entered
	}
	t.Cleanup(func() {
		relOnce.Do(func() { close(release) })
		wg.Wait()
	})

	busyReq := httptest.NewRequest(http.MethodGet, "https://example.com"+v4Path, nil)
	for k, v := range fg.requestHeaders(v4Path) {
		busyReq.Header.Set(k, v)
	}
	busyW := httptest.NewRecorder()
	fg.c.router.ServeHTTP(busyW, busyReq)
	if busyW.Code != http.StatusServiceUnavailable || !strings.Contains(busyW.Body.String(), `"code":"distribution_busy"`) {
		t.Fatalf("busy netbucket = %d %s", busyW.Code, busyW.Body.String())
	}
	retrySec, err := strconv.Atoi(busyW.Header().Get("Retry-After"))
	if err != nil || retrySec < distributionRetryAfterMin || retrySec > distributionRetryAfterMax {
		t.Fatalf("netbucket Retry-After = %q", busyW.Header().Get("Retry-After"))
	}
	relOnce.Do(func() { close(release) })
	wg.Wait()
}

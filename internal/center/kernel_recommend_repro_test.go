package center

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/ghrelease"
)

// writeStubMihomoRelease streams a realistic mihomo release object (~360 KiB)
// so per_page=50 (~18 MiB) exceeds both Gate's 8 MiB cap and ghrelease's 16 MiB default,
// while per_page=10 (~3.6 MiB) stays well under 8 MiB.
func writeStubMihomoRelease(w http.ResponseWriter, idx int, pub time.Time, downloads int64) {
	ver := fmt.Sprintf("1.19.%d", 50-idx)
	uploader := `{"login":"github-actions[bot]","id":41898282,"node_id":"MDM6Qm90NDE4OTgyODI=","avatar_url":"https://avatars.githubusercontent.com/in/15368?v=4","html_url":"https://github.com/apps/github-actions","type":"Bot"}`
	fmt.Fprintf(w, `{"tag_name":"v%s","name":"v%s","draft":false,"prerelease":false,"published_at":%q,"html_url":"https://github.com/MetaCubeX/mihomo/releases/tag/v%s","body":"release %s","assets":[`,
		ver, ver, pub.UTC().Format(time.RFC3339), ver, ver)
	fmt.Fprintf(w, `{"name":"mihomo-linux-amd64-v%s.gz","state":"uploaded","browser_download_url":"https://github.com/MetaCubeX/mihomo/releases/download/v%s/mihomo-linux-amd64-v%s.gz","size":10485760,"download_count":%d,"uploader":%s}`,
		ver, ver, ver, downloads, uploader)
	// Attach filler assets matching mihomo's multi-platform/arch/variant release payload.
	const fillerCount = 240
	fillerPad := strings.Repeat("x", 1100)
	for a := 0; a < fillerCount; a++ {
		fmt.Fprintf(w, `,{"name":"mihomo-filler-%03d-v%s.gz","state":"uploaded","browser_download_url":"https://github.com/MetaCubeX/mihomo/releases/download/v%s/mihomo-filler-%03d-v%s.gz","size":1024,"download_count":1,"note":"%s","uploader":%s}`,
			a, ver, ver, a, ver, fillerPad, uploader)
	}
	w.Write([]byte(`]}`))
}

func TestMihomoRecommendedHandlesLargeReleaseList(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	const totalReleases = 50
	const gateMaxBody = 8 << 20
	var mu sync.Mutex
	var seenPerPage []int
	var maxRespBytes int64
	baseTime := time.Now().UTC().Add(-2 * 24 * time.Hour)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/MetaCubeX/mihomo/releases" {
			http.NotFound(w, r)
			return
		}
		perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if perPage <= 0 {
			perPage = 30
		}
		if page <= 0 {
			page = 1
		}
		mu.Lock()
		seenPerPage = append(seenPerPage, perPage)
		mu.Unlock()

		start := (page - 1) * perPage
		end := start + perPage
		if end > totalReleases {
			end = totalReleases
		}
		w.Header().Set("Content-Type", "application/json")
		cw := &countingWriter{ResponseWriter: w}
		cw.Write([]byte("["))
		for i := start; i < end; i++ {
			if i > start {
				cw.Write([]byte(","))
			}
			// idx=0 is 2 days old (too young), idx=3 (v1.19.47) is 32 days old with highest downloads.
			pub := baseTime.Add(-time.Duration(i*10) * 24 * time.Hour)
			dl := int64(1000)
			if i == 0 {
				dl = 999999
			} else if i == 3 {
				dl = 50000
			}
			writeStubMihomoRelease(cw, i, pub, dl)
		}
		cw.Write([]byte("]"))
		mu.Lock()
		if cw.n > maxRespBytes {
			maxRespBytes = cw.n
		}
		mu.Unlock()
	}))
	defer srv.Close()

	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL, MaxBody: gateMaxBody}

	w := admin.do("GET", "/api/v1/admin/kernels/mihomo/recommended", nil, nil)
	if w.Code != 200 {
		t.Fatalf("expected 200, got %d body=%s (seenPerPage=%v maxRespBytes=%d)", w.Code, w.Body.String(), seenPerPage, maxRespBytes)
	}
	var resp struct {
		Recommended struct {
			Version string `json:"version"`
			Latest  string `json:"latest"`
		} `json:"recommended"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, w.Body.String())
	}
	if resp.Recommended.Latest != "1.19.50" || resp.Recommended.Version != "1.19.47" {
		t.Fatalf("unexpected recommendation: %+v", resp.Recommended)
	}
	mu.Lock()
	defer mu.Unlock()
	if maxRespBytes >= gateMaxBody {
		t.Fatalf("single release page exceeded Gate 8 MiB limit: %d bytes (per_page=%v)", maxRespBytes, seenPerPage)
	}
	for _, pp := range seenPerPage {
		if pp > 10 {
			t.Fatalf("expected mihomo per_page <= 10, got %v", seenPerPage)
		}
	}
}

func TestRecommendedDeterministicErrorNotRetryable(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	var hits atomic.Int32
	chunk := []byte(strings.Repeat("a", 64<<10))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		// Exceed ghrelease's 16 MiB default body limit deterministically.
		for i := 0; i < 260; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL}

	w := admin.do("GET", "/api/v1/admin/kernels/mihomo/recommended", nil, nil)
	if w.Code != 502 {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
	var errResp struct {
		Error struct {
			Code      string `json:"code"`
			Detail    string `json:"detail"`
			Retryable *bool  `json:"retryable"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal error: %v body=%s", err, w.Body.String())
	}
	if errResp.Error.Code != "release_response_too_large" {
		t.Fatalf("expected code release_response_too_large, got %q (body=%s)", errResp.Error.Code, w.Body.String())
	}
	if errResp.Error.Retryable == nil || *errResp.Error.Retryable {
		t.Fatalf("expected retryable=false, got %v (body=%s)", errResp.Error.Retryable, w.Body.String())
	}

	firstHits := hits.Load()
	if firstHits == 0 {
		t.Fatal("expected stub GitHub server to be hit at least once")
	}

	// Second call must hit the cached deterministic error without retrying upstream.
	w2 := admin.do("GET", "/api/v1/admin/kernels/mihomo/recommended", nil, nil)
	if w2.Code != 502 {
		t.Fatalf("second call expected 502, got %d body=%s", w2.Code, w2.Body.String())
	}
	var errResp2 struct {
		Error struct {
			Code      string `json:"code"`
			Retryable *bool  `json:"retryable"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &errResp2); err != nil {
		t.Fatalf("unmarshal second error: %v body=%s", err, w2.Body.String())
	}
	if errResp2.Error.Code != "release_response_too_large" || errResp2.Error.Retryable == nil || *errResp2.Error.Retryable {
		t.Fatalf("cached deterministic error lost code/retryable: %s", w2.Body.String())
	}
	if hits.Load() != firstHits {
		t.Fatalf("expected cached non-retryable error not to re-hit upstream: hits %d -> %d", firstHits, hits.Load())
	}

	// Background recommendation refresher must also skip auto-retrying after a non-retryable error.
	s.triggerRecommendation("mihomo")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state := s.recommendationRuntime()
		state.mu.Lock()
		running := state.running["mihomo"]
		_, hasSnap := state.snapshots["mihomo"]
		state.mu.Unlock()
		if hasSnap && !running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := s.readRecommendation("mihomo"); err == nil {
		t.Fatal("expected cached recommendation error")
	}
	// Backdate CheckedAt past recommendationInterval to simulate a later periodic tick.
	state := s.recommendationRuntime()
	state.mu.Lock()
	snap := state.snapshots["mihomo"]
	snap.CheckedAt = time.Now().UTC().Add(-recommendationInterval - time.Minute)
	state.snapshots["mihomo"] = snap
	state.mu.Unlock()
	// Also clear KV cache so a spurious background retry would actually hit the stub server.
	_ = s.Store.KV.Del(t.Context(), "kernel-recommend:mihomo:error")
	if _, err := s.readRecommendation("mihomo"); err == nil {
		t.Fatal("expected non-retryable recommendation error")
	}
	time.Sleep(100 * time.Millisecond)
	if hits.Load() != firstHits {
		t.Fatalf("expected background refresher not to re-hit upstream on non-retryable error: hits %d -> %d", firstHits, hits.Load())
	}
}

type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

// 没有能执行查询的 VPS 是前置条件缺失：不能报成「上游暂时不可用、正在重试」，接入 VPS 后也要很快重查。
func TestRecommendedNoCapableGateIsPreconditionNotTransient(t *testing.T) {
	code, retryable := classifyReleaseErr(fmt.Errorf("查询上游：%w", errNoWorker))
	if code != "no_capable_gate" || retryable {
		t.Fatalf("classifyReleaseErr(errNoWorker) = %q, %v; want no_capable_gate, false", code, retryable)
	}
	if ttl := recommendErrTTL(code, retryable); ttl != retryableRecommendErrTTL {
		t.Fatalf("recommendErrTTL(no_capable_gate) = %s; want %s", ttl, retryableRecommendErrTTL)
	}
	if ttl := recommendErrTTL("release_response_too_large", false); ttl != nonRetryableRecommendTTL {
		t.Fatalf("recommendErrTTL(release_response_too_large) = %s; want %s", ttl, nonRetryableRecommendTTL)
	}
}

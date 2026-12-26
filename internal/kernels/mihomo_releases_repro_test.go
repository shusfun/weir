package kernels

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/ghrelease"
)

func TestMihomoReleasesPaginatesUnderGateBodyLimit(t *testing.T) {
	const totalReleases = 50
	const gateMaxBody = 8 << 20
	var mu sync.Mutex
	var seenPerPage []int
	var maxRespBytes int64
	baseTime := time.Now().UTC().Add(-2 * 24 * time.Hour)
	uploader := `{"login":"github-actions[bot]","id":41898282,"node_id":"MDM6Qm90NDE4OTgyODI=","avatar_url":"https://avatars.githubusercontent.com/in/15368?v=4","html_url":"https://github.com/apps/github-actions","type":"Bot"}`
	fillerPad := strings.Repeat("x", 1100)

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
		var written int64
		write := func(s string) {
			n, _ := w.Write([]byte(s))
			written += int64(n)
		}
		write("[")
		for i := start; i < end; i++ {
			if i > start {
				write(",")
			}
			ver := fmt.Sprintf("1.19.%d", 50-i)
			pub := baseTime.Add(-time.Duration(i*10) * 24 * time.Hour)
			write(fmt.Sprintf(`{"tag_name":"v%s","name":"v%s","draft":false,"prerelease":false,"published_at":%q,"html_url":"https://github.com/MetaCubeX/mihomo/releases/tag/v%s","body":"release %s","assets":[`,
				ver, ver, pub.UTC().Format(time.RFC3339), ver, ver))
			write(fmt.Sprintf(`{"name":"mihomo-linux-amd64-v%s.gz","state":"uploaded","browser_download_url":"https://github.com/MetaCubeX/mihomo/releases/download/v%s/mihomo-linux-amd64-v%s.gz","size":10485760,"download_count":%d,"uploader":%s}`,
				ver, ver, ver, 1000+i, uploader))
			for a := 0; a < 240; a++ {
				write(fmt.Sprintf(`,{"name":"mihomo-filler-%03d-v%s.gz","state":"uploaded","browser_download_url":"https://github.com/MetaCubeX/mihomo/releases/download/v%s/mihomo-filler-%03d-v%s.gz","size":1024,"download_count":1,"note":"%s","uploader":%s}`,
					a, ver, ver, a, ver, fillerPad, uploader))
			}
			write("]}")
		}
		write("]")
		mu.Lock()
		if written > maxRespBytes {
			maxRespBytes = written
		}
		mu.Unlock()
	}))
	defer srv.Close()

	// Mimic Gate's 8 MiB MaxBytes limit on each release query task.
	gh := ghrelease.Client{HTTP: srv.Client(), API: srv.URL, MaxBody: gateMaxBody}
	f := Fetcher{
		Query: func(ctx context.Context, repo, tag string, perPage, page int) ([]ghrelease.Release, error) {
			return gh.ListPage(ctx, repo, perPage, page)
		},
		HTTP: srv.Client(),
		API:  srv.URL,
	}
	rels, err := f.Releases(t.Context(), "mihomo")
	if err != nil {
		if errors.Is(err, ghrelease.ErrResponseTooLarge) {
			t.Fatalf("mihomo Releases failed with ErrResponseTooLarge (seenPerPage=%v maxRespBytes=%d)", seenPerPage, maxRespBytes)
		}
		t.Fatalf("mihomo Releases failed: %v", err)
	}
	if len(rels) == 0 || rels[0].Version != "1.19.50" {
		t.Fatalf("unexpected releases: len=%d first=%+v", len(rels), rels)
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

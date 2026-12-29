package kernels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
)

func fakeGitHubSingleMihomo(t *testing.T, binary []byte) *Fetcher {
	t.Helper()
	archive := gzWith(binary)
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/MetaCubeX/mihomo/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name": "v1.19.33",
				"assets": []map[string]any{{
					"name":                 "mihomo-linux-amd64-v1.19.33.gz",
					"browser_download_url": srv.URL + "/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz",
					"digest":               digestOf(archive),
				}},
			}})
		case "/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return &Fetcher{HTTP: srv.Client(), API: srv.URL, DownloadHost: u.Host, Cache: Cache{Dir: t.TempDir()}}
}

func TestFetchValidatesLinuxBinaryFormatAndArch(t *testing.T) {
	ctx := context.Background()

	pe := append([]byte{'M', 'Z', 0x90, 0x00}, make([]byte, 128)...)
	fPE := fakeGitHubSingleMihomo(t, pe)
	if _, err := fPE.Fetch(ctx, "mihomo", "1.19.33", "amd64"); err == nil || err.Error() != "kernel_binary_not_elf" {
		t.Fatalf("Fetch(PE) err = %v, want kernel_binary_not_elf", err)
	}
	if _, _, err := fPE.Cache.Get("mihomo", "1.19.33", "amd64"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("PE binary must not be cached, got err = %v", err)
	}

	fWrongArch := fakeGitHubSingleMihomo(t, artifactELF(183))
	if _, err := fWrongArch.Fetch(ctx, "mihomo", "1.19.33", "amd64"); err == nil || err.Error() != "kernel_binary_architecture_mismatch" {
		t.Fatalf("Fetch(arm64 as amd64) err = %v, want kernel_binary_architecture_mismatch", err)
	}
	if _, _, err := fWrongArch.Cache.Get("mihomo", "1.19.33", "amd64"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mismatched ELF must not be cached, got err = %v", err)
	}

	valid := artifactELF(62)
	fOK := fakeGitHubSingleMihomo(t, valid)
	sum, err := fOK.Fetch(ctx, "mihomo", "1.19.33", "amd64")
	if err != nil {
		t.Fatalf("Fetch(valid amd64 ELF) unexpected error: %v", err)
	}
	if _, gotSum, err := fOK.Cache.Verify("mihomo", "1.19.33", "amd64"); err != nil || gotSum != sum {
		t.Fatalf("cache.Verify = %q, %v; want %q, nil", gotSum, err, sum)
	}
}

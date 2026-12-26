package gate

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/releasefiles"
)

type centerDownloadTransport struct {
	client *centerClient
	next   http.RoundTripper
	url    string
}

func (t centerDownloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != t.url || req.Method != http.MethodGet {
		return nil, errors.New("center_download_target_changed")
	}
	token, err := t.client.bearer(req.Context())
	if err != nil {
		return nil, err
	}
	copy := req.Clone(req.Context())
	copy.Header.Set("Authorization", "Bearer "+token)
	copy.Header.Set("traceparent", releasefiles.Traceparent(req.Context()))
	response, err := t.next.RoundTrip(copy)
	if err == nil && response.StatusCode == http.StatusUnauthorized {
		t.client.mu.Lock()
		t.client.until = time.Time{}
		t.client.mu.Unlock()
	}
	return response, err
}

func isLowerHex64(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == 32
}

func validCenterDownloadPath(path string) bool {
	if path == "" || strings.Contains(path, "..") || strings.ContainsAny(path, "\\?#\r\n\x00") {
		return false
	}
	for _, prefix := range []string{
		"/agent/kernel-assets/",
		"/agent/kernels/",
		"/agent/release/",
		"/agent/netbucket/",
		"/agent/geoip/",
	} {
		if strings.HasPrefix(path, prefix) && len(path) > len(prefix) {
			return true
		}
	}
	return false
}

// downloadFile authenticates each Range request without forwarding the device
// bearer to redirects. The digest is supplied by the pinned manifest or verified config.
func (c *centerClient) downloadFile(ctx context.Context, path, sha string, size int64, destination string) error {
	return c.downloadFileWithOptions(ctx, path, sha, size, destination, nil, nil)
}

func (c *centerClient) downloadFileWithOptions(ctx context.Context, path, sha string, size int64, destination string, onProgress func(fetch.Progress), logFn func(string)) error {
	if !validCenterDownloadPath(path) {
		return errors.New("center_download_path_invalid")
	}
	if !isLowerHex64(sha) {
		return errors.New("center_download_digest_invalid")
	}
	raw := c.origin() + "/api/v1" + path
	next := c.long.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client := &http.Client{
		Transport:     centerDownloadTransport{client: c, next: next, url: raw},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return fetch.Download(ctx, fetch.Request{
		URLs:       []string{raw},
		Dest:       destination,
		SHA256:     sha,
		MaxSize:    size,
		HTTP:       client,
		MinSpeed:   -1,
		OnProgress: onProgress,
		Log:        logFn,
	})
}

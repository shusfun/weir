package geoip

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gzipMMDBBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRefreshRetainsRebuildFailureReasonWhenDownloadFails(t *testing.T) {
	dir := t.TempDir()
	writeLocalMMDBs(t, dir)

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	expired := now.Add(-maxAge - time.Hour)
	for _, name := range []string{cityFile, asnFile} {
		if err := os.Chtimes(filepath.Join(dir, name), expired, expired); err != nil {
			t.Fatal(err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	if err := db.Refresh(context.Background(), now); err == nil {
		t.Fatal("expected Refresh error when local mmdb is expired and download returns 404")
	}
	gotErr := db.Status().Error
	if !strings.Contains(gotErr, "本地补建失败") || !strings.Contains(gotErr, "下载失败") {
		t.Fatalf("expected Status().Error to contain both 本地补建失败 and 下载失败, got %q", gotErr)
	}
	if !strings.Contains(gotErr, "本地定位库缺失或已过期") {
		t.Fatalf("expected Status().Error to retain Chinese rebuild failure reason, got %q", gotErr)
	}
	if strings.Contains(gotErr, "local mmdb missing or expired") {
		t.Fatalf("expected Status().Error not to contain English fragment, got %q", gotErr)
	}
}

func TestRefreshClearsRebuildReasonWhenDownloadSucceeds(t *testing.T) {
	dir := t.TempDir()
	cityRaw, asnRaw := writeLocalMMDBs(t, dir)

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	expired := now.Add(-maxAge - time.Hour)
	for _, name := range []string{cityFile, asnFile} {
		if err := os.Chtimes(filepath.Join(dir, name), expired, expired); err != nil {
			t.Fatal(err)
		}
	}

	cityGZ := gzipMMDBBytes(t, cityRaw)
	asnGZ := gzipMMDBBytes(t, asnRaw)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "dbip-city-lite-"):
			_, _ = w.Write(cityGZ)
		case strings.Contains(r.URL.Path, "dbip-asn-lite-"):
			_, _ = w.Write(asnGZ)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	if err := db.Refresh(context.Background(), now); err != nil {
		t.Fatalf("expected Refresh to succeed via download fallback, got %v", err)
	}
	st := db.Status()
	if !st.Ready || !st.ManifestReady || st.Error != "" {
		t.Fatalf("expected ready status with empty Error after successful download, got %+v", st)
	}
}

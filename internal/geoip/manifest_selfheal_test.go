package geoip

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func writeLocalMMDBs(t *testing.T, dir string) (cityRaw, asnRaw []byte) {
	t.Helper()
	cityRaw = buildMinimalMMDB("DBIP-City-Lite", buildTestCityRecord())
	asnRaw = buildMinimalMMDB("DBIP-ASN-Lite", buildTestASNRecord())
	if err := os.WriteFile(filepath.Join(dir, cityFile), cityRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, asnFile), asnRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	return cityRaw, asnRaw
}

func assertGZMatchesRaw(t *testing.T, db *DB, kind string, raw []byte) {
	t.Helper()
	f, meta, err := db.OpenCompressed(kind)
	if err != nil {
		t.Fatalf("OpenCompressed(%s): %v", kind, err)
	}
	defer func() { _ = f.Close() }()
	gzBytes, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if meta.GZSHA256 != sha256Hex(gzBytes) || meta.GZSize != int64(len(gzBytes)) {
		t.Fatalf("%s gz meta mismatch: %+v", kind, meta)
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatalf("%s invalid gzip: %v", kind, err)
	}
	gotRaw, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("%s decompress failed: %v", kind, err)
	}
	if !bytes.Equal(gotRaw, raw) || meta.RawSHA256 != sha256Hex(raw) || meta.RawSize != int64(len(raw)) {
		t.Fatalf("%s raw mismatch: got len=%d want=%d meta=%+v", kind, len(gotRaw), len(raw), meta)
	}
}

func TestManifestMissingDistFilesAndSelfHeal(t *testing.T) {
	dir := t.TempDir()
	cityRaw, asnRaw := writeLocalMMDBs(t, dir)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	st := db.Status()
	if !st.Ready {
		t.Fatalf("expected Ready=true with valid local mmdb, got %+v", st)
	}
	if st.ManifestReady {
		t.Fatalf("expected ManifestReady=false when dist files are missing, got %+v", st)
	}
	if !strings.Contains(st.ManifestError, "缺分发文件") {
		t.Fatalf("expected ManifestError to contain 缺分发文件, got %q", st.ManifestError)
	}
	if m := db.Manifest(); m.Ready || len(m.Assets) != 0 {
		t.Fatalf("expected Manifest unready, got %+v", m)
	}

	if err := db.Refresh(context.Background(), time.Now()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP requests during local self-heal, got %d", got)
	}
	st = db.Status()
	if !st.ManifestReady || st.ManifestError != "" {
		t.Fatalf("expected ManifestReady=true and empty error after self-heal, got %+v", st)
	}
	if m := db.Manifest(); !m.Ready || len(m.Assets) != 2 {
		t.Fatalf("expected Manifest ready with 2 assets, got %+v", m)
	}
	assertGZMatchesRaw(t, db, "city", cityRaw)
	assertGZMatchesRaw(t, db, "asn", asnRaw)

	// Close must clear Ready and ManifestReady.
	if err := db.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	st = db.Status()
	if st.Ready || st.ManifestReady {
		t.Fatalf("expected Ready=false and ManifestReady=false after Close, got %+v", st)
	}
}

func TestManifestTamperedMetaAndSelfHeal(t *testing.T) {
	dir := t.TempDir()
	cityRaw, asnRaw := writeLocalMMDBs(t, dir)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	if err := db.Refresh(context.Background(), time.Now()); err != nil {
		t.Fatalf("initial self-heal failed: %v", err)
	}
	// Tamper city meta raw_sha256 with a different valid 64-char hex digest.
	metaPath := filepath.Join(dir, cityMetaFile)
	rawMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta contracts.GeoIPAssetMeta
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.RawSHA256[0] == '0' {
		meta.RawSHA256 = "1" + meta.RawSHA256[1:]
	} else {
		meta.RawSHA256 = "0" + meta.RawSHA256[1:]
	}
	tampered, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, tampered, 0o600); err != nil {
		t.Fatal(err)
	}

	db2 := Open(dir)
	t.Cleanup(func() { _ = db2.Close() })
	db2.BaseURL, db2.HTTP = srv.URL, srv.Client()

	st := db2.Status()
	if st.ManifestReady || !strings.Contains(st.ManifestError, "校验不匹配") {
		t.Fatalf("expected ManifestReady=false with 校验不匹配, got %+v", st)
	}
	if err := db2.Refresh(context.Background(), time.Now()); err != nil {
		t.Fatalf("self-heal after tamper failed: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests on tamper self-heal, got %d", hits.Load())
	}
	st = db2.Status()
	if !st.ManifestReady || st.ManifestError != "" {
		t.Fatalf("expected recovery after self-heal, got %+v", st)
	}
	assertGZMatchesRaw(t, db2, "city", cityRaw)
	assertGZMatchesRaw(t, db2, "asn", asnRaw)
}

func TestManifestLoadingState(t *testing.T) {
	dir := t.TempDir()
	release := make(chan struct{})
	db := openWithHook(dir, true, func() { <-release })
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		_ = db.Close()
	})
	st := db.Status()
	if st.ManifestReady || !strings.Contains(st.ManifestError, "正在加载") {
		t.Fatalf("expected ManifestError to contain 正在加载 while background init runs, got %+v", st)
	}
	close(release)
	db.bgWG.Wait()
	st = db.Status()
	if st.ManifestReady || !strings.Contains(st.ManifestError, "缺分发文件") {
		t.Fatalf("expected 缺分发文件 after empty background load finishes, got %+v", st)
	}
}

func TestManifestMissingMMDBFallsBackToDownloadAndBackoff(t *testing.T) {
	dir := t.TempDir()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if err := db.Refresh(context.Background(), now); err == nil {
		t.Fatal("expected Refresh error when mmdb missing and download fails")
	}
	firstHits := hits.Load()
	if firstHits == 0 {
		t.Fatal("expected download attempts when local mmdb is missing")
	}
	if st := db.Status(); st.ManifestReady || !strings.Contains(st.ManifestError, "缺分发文件") {
		t.Fatalf("expected ManifestReady=false with 缺分发文件 after failed download, got %+v", st)
	}
	// Negative: within retryBackoff window, Refresh must not issue another request.
	if err := db.Refresh(context.Background(), now.Add(time.Minute)); err != nil {
		t.Fatalf("unexpected error inside backoff window: %v", err)
	}
	if hits.Load() != firstHits {
		t.Fatalf("expected no requests inside backoff window: before=%d after=%d", firstHits, hits.Load())
	}
}

func TestForceRefreshSelfHealsLocallyFirst(t *testing.T) {
	dir := t.TempDir()
	cityRaw, asnRaw := writeLocalMMDBs(t, dir)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	st, inProgress, err := db.ForceRefresh(context.Background(), time.Now())
	if err != nil || inProgress {
		t.Fatalf("ForceRefresh = (inProgress=%v, err=%v)", inProgress, err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected ForceRefresh to self-heal locally with 0 HTTP hits, got %d", hits.Load())
	}
	if !st.ManifestReady || st.ManifestError != "" {
		t.Fatalf("expected ManifestReady=true after ForceRefresh self-heal, got %+v", st)
	}
	assertGZMatchesRaw(t, db, "city", cityRaw)
	assertGZMatchesRaw(t, db, "asn", asnRaw)
}

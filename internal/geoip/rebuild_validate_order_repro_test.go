package geoip

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

func buildTestNonCNCityRecord() []byte {
	var buf bytes.Buffer
	mmdbControl(7, 1, &buf)
	mmdbStr(&buf, "country")
	mmdbControl(7, 1, &buf)
	mmdbStr(&buf, "iso_code")
	mmdbStr(&buf, "US")
	return buf.Bytes()
}

func TestRebuildValidatesCandidateCityBeforeOverwritingDistFiles(t *testing.T) {
	dir := t.TempDir()
	writeLocalMMDBs(t, dir)

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	db := Open(dir)
	if err := db.Refresh(context.Background(), now); err != nil {
		_ = db.Close()
		t.Fatalf("initial self-heal failed: %v", err)
	}
	if st := db.Status(); !st.ManifestReady {
		_ = db.Close()
		t.Fatalf("expected initial ManifestReady=true, got %+v", st)
	}
	// Close before replacing city.mmdb so Windows releases the mmap handle.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	distFiles := []string{cityGZFile, cityMetaFile, asnGZFile, asnMetaFile}
	orig := make(map[string][]byte, len(distFiles))
	for _, name := range distFiles {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		orig[name] = b
	}

	// Replace city.mmdb with a DBIP-City-Lite file that opens cleanly but has no CN prefixes.
	badCity := buildMinimalMMDB("DBIP-City-Lite", buildTestNonCNCityRecord())
	if err := os.WriteFile(filepath.Join(dir, cityFile), badCity, 0o600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)

	db2 := Open(dir)
	t.Cleanup(func() { _ = db2.Close() })
	db2.BaseURL, db2.HTTP = srv.URL, srv.Client()

	if st := db2.Status(); st.ManifestReady {
		t.Fatalf("expected ManifestReady=false after city.mmdb mismatch, got %+v", st)
	}
	if err := db2.Refresh(context.Background(), now.Add(time.Minute)); err == nil {
		t.Fatal("expected Refresh error when candidate city.mmdb fails countryPrefixes validation")
	}
	if gotErr := db2.Status().Error; !strings.Contains(gotErr, "本地补建失败") || !strings.Contains(gotErr, "中国网段为空") {
		t.Fatalf("expected Status().Error to report 本地补建失败 and 中国网段为空, got %q", gotErr)
	}
	for _, name := range distFiles {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reading %s after failed rebuild: %v", name, err)
		}
		if !bytes.Equal(got, orig[name]) {
			t.Fatalf("existing valid dist file %s was overwritten before candidate validation succeeded (orig=%d bytes, got=%d bytes)", name, len(orig[name]), len(got))
		}
	}
}

func TestRebuildDoesNotReuseStalePrefixesWhenCityReplacedWithSameModTime(t *testing.T) {
	dir := t.TempDir()
	cityRaw, _ := writeLocalMMDBs(t, dir)

	fixedTime := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	cityPath := filepath.Join(dir, cityFile)
	if err := os.Chtimes(cityPath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)

	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	if err := db.Refresh(context.Background(), fixedTime); err != nil {
		t.Fatalf("initial self-heal failed: %v", err)
	}
	origGZ, err := os.ReadFile(filepath.Join(dir, cityGZFile))
	if err != nil {
		t.Fatal(err)
	}
	origMeta, err := os.ReadFile(filepath.Join(dir, cityMetaFile))
	if err != nil {
		t.Fatal(err)
	}

	// Simulate Linux inode replacement while the old reader stays open (copy old reader to a separate file so Windows allows overwriting cityPath).
	oldCopy := filepath.Join(t.TempDir(), cityFile)
	if err := os.WriteFile(oldCopy, cityRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	oldReader, err := maxminddb.Open(oldCopy)
	if err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	prev := db.city
	db.city = oldReader
	db.mu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}

	badCity := buildMinimalMMDB("DBIP-City-Lite", buildTestNonCNCityRecord())
	if err := os.WriteFile(cityPath, badCity, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(cityPath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	db.status.ManifestReady = false
	db.mu.Unlock()

	if err := db.Refresh(context.Background(), fixedTime.Add(time.Minute)); err == nil {
		t.Fatal("expected Refresh error when candidate city.mmdb is invalid even with identical mtime")
	}
	gotGZ, err := os.ReadFile(filepath.Join(dir, cityGZFile))
	if err != nil {
		t.Fatal(err)
	}
	gotMeta, err := os.ReadFile(filepath.Join(dir, cityMetaFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotGZ, origGZ) || !bytes.Equal(gotMeta, origMeta) {
		t.Fatal("valid city dist files were overwritten using stale cached prefixes")
	}
}

package geoip

import (
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCountrySnapshotWithMMDB(t *testing.T) {
	fixture := os.Getenv("WEIR_TEST_COUNTRY_MMDB")
	if fixture == "" {
		t.Skip("WEIR_TEST_COUNTRY_MMDB not set")
	}
	dir := t.TempDir()
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, cityFile)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	db := Open(dir)
	t.Cleanup(func() {
		if db.city != nil {
			_ = db.city.Close()
		}
	})
	prefixes, initial, err := db.CountryNetworks("CN")
	if err != nil || len(prefixes) == 0 {
		t.Fatalf("snapshot ready=%v prefixes=%d: %v", initial.Ready, len(prefixes), err)
	}
	updated := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	if err = os.Chtimes(path, updated, updated); err != nil {
		t.Fatal(err)
	}
	var reads sync.WaitGroup
	for range 4 {
		reads.Go(func() {
			for range 8 {
				got, status, err := db.CountryNetworks("CN")
				if err != nil || len(got) != len(prefixes) || (!status.Fetched.Equal(initial.Fetched) && !status.Fetched.Equal(updated)) {
					t.Errorf("unexpected snapshot version=%s prefixes=%d: %v", status.Fetched, len(got), err)
				}
			}
		})
	}
	err = db.reload()
	reads.Wait()
	if err != nil || !db.Status().Fetched.Equal(updated) {
		t.Fatalf("snapshot replacement: %v, %s", err, db.Status().Fetched)
	}
	failure := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(failure.Close)
	db.BaseURL, db.HTTP = failure.URL, failure.Client()
	if err := db.Refresh(t.Context(), updated.Add(36*24*time.Hour)); err == nil {
		t.Fatal("refresh should fail")
	}
	if got, status, err := db.CountryNetworks("CN"); err != nil || len(got) != len(prefixes) || !status.Fetched.Equal(updated) {
		t.Fatalf("failed refresh lost active snapshot: %+v %v", status, err)
	}
}

// 下载的不是有效 mmdb 时不替换、不就绪，原因写进状态；按 5m→30m→2h→6h 渐进退避。
func TestRefreshRejectsInvalidDatabase(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte("not an mmdb"))
		_ = gz.Close()
	}))
	defer srv.Close()
	dir := t.TempDir()
	db := Open(dir)
	db.BaseURL, db.HTTP = srv.URL, srv.Client()
	if db.Status().Ready {
		t.Fatal("empty dir must not be ready")
	}
	now := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	if err := db.Refresh(context.Background(), now); err == nil || !strings.Contains(err.Error(), "mmdb") {
		t.Fatalf("refresh = %v", err)
	}
	if st := db.Status(); st.Ready || !strings.Contains(st.Error, "下载失败") {
		t.Fatalf("status = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, cityFile)); !os.IsNotExist(err) {
		t.Fatal("invalid file must not replace the database")
	}
	// 退避阶梯：第 1 次失败后 5m，第 2 次 30m，第 3 次 2h，第 4 次起 6h。
	steps := []struct {
		wait time.Duration
		name string
	}{
		{5 * time.Minute, "1st->5m"},
		{30 * time.Minute, "2nd->30m"},
		{2 * time.Hour, "3rd->2h"},
		{6 * time.Hour, "4th->6h"},
		{6 * time.Hour, "5th->6h"},
	}
	cur := now
	for _, st := range steps {
		before := hits
		_ = db.Refresh(context.Background(), cur.Add(st.wait-time.Second))
		if hits != before {
			t.Fatalf("%s: retried too early at %v (before=%d after=%d)", st.name, st.wait-time.Second, before, hits)
		}
		cur = cur.Add(st.wait)
		if err := db.Refresh(context.Background(), cur); err == nil {
			t.Fatalf("%s: expected error", st.name)
		}
		if hits == before {
			t.Fatalf("%s: did not retry at %v", st.name, st.wait)
		}
	}
	if _, ok := db.Lookup("8.8.8.8"); ok {
		t.Fatal("lookup without database must report unknown")
	}
}

func TestForceRefreshBypassesBackoffAndRecoversReady(t *testing.T) {
	failMode := true
	hits := 0
	cityGZ := buildTestMMDBGZ(t, "DBIP-City-Lite")
	asnGZ := buildTestMMDBGZ(t, "DBIP-ASN-Lite")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if failMode {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if strings.Contains(r.URL.Path, "city-lite") {
			_, _ = w.Write(cityGZ)
			return
		}
		_, _ = w.Write(asnGZ)
	}))
	defer srv.Close()

	dir := t.TempDir()
	db := Open(dir)
	defer func() { _ = db.Close() }()
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	now := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	if err := db.Refresh(context.Background(), now); err == nil {
		t.Fatal("expected initial failure")
	}
	// Still inside 5m backoff window: Refresh skips, ForceRefresh runs immediately.
	failMode = false
	before := hits
	if err := db.Refresh(context.Background(), now.Add(time.Minute)); err != nil {
		t.Fatalf("backoff refresh err = %v", err)
	}
	if hits != before {
		t.Fatal("Refresh must respect 5m backoff")
	}
	st, inProgress, err := db.ForceRefresh(context.Background(), now.Add(time.Minute))
	if err != nil || inProgress || !st.Ready || st.Error != "" {
		t.Fatalf("ForceRefresh = (%+v, inProgress=%v, err=%v), want ready=true", st, inProgress, err)
	}
	if hits <= before {
		t.Fatal("ForceRefresh must bypass backoff and fetch")
	}
	// Lock held -> ForceRefresh reports inProgress=true without blocking.
	db.fetchMu.Lock()
	_, inProgress, err = db.ForceRefresh(context.Background(), now.Add(2*time.Minute))
	db.fetchMu.Unlock()
	if !inProgress || err != nil {
		t.Fatalf("ForceRefresh while locked = (inProgress=%v, err=%v), want (true, nil)", inProgress, err)
	}
	// After recovery, failure counter is reset: next failure waits 5m (not 30m).
	failMode = true
	tFail := st.Fetched.Add(40 * 24 * time.Hour)
	if err := db.Refresh(context.Background(), tFail); err == nil {
		t.Fatal("expected failure after maxAge")
	}
	before = hits
	_ = db.Refresh(context.Background(), tFail.Add(5*time.Minute-time.Second))
	if hits != before {
		t.Fatal("retried before 5m after reset")
	}
	_ = db.Refresh(context.Background(), tFail.Add(5*time.Minute))
	if hits == before {
		t.Fatal("did not retry at 5m after reset (failure count was not reset)")
	}
}

func buildTestMMDBGZ(t *testing.T, dbType string) []byte {
	t.Helper()
	// Minimal valid MMDB v2.0 with 1 node (24-bit records), empty map at offset 0.
	encodeStr := func(s string) []byte {
		b := []byte{byte((2 << 5) | len(s))}
		return append(b, s...)
	}
	encodeUint16 := func(v uint16) []byte {
		if v == 0 {
			return []byte{byte(5 << 5)}
		}
		if v <= 0xff {
			return []byte{byte((5 << 5) | 1), byte(v)}
		}
		return []byte{byte((5 << 5) | 2), byte(v >> 8), byte(v)}
	}
	encodeUint32 := func(v uint32) []byte {
		return []byte{byte((6 << 5) | 4), byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
	}
	encodeUint64 := func(v uint64) []byte {
		// MMDB extended type 9 (uint64): control byte has type=0, size=8, followed by (9-7)=2.
		return []byte{
			8, 2,
			byte(v >> 56), byte(v >> 48), byte(v >> 40), byte(v >> 32),
			byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v),
		}
	}
	var mmdb []byte
	// 1 node, both records point to nodeCount+16+0 = 17 (empty map at offset 0).
	mmdb = append(mmdb, 0, 0, 17, 0, 0, 17)
	// 16-byte separator.
	mmdb = append(mmdb, make([]byte, 16)...)
	// Empty map at data section offset 0 (ASN), or {country: {iso_code: "CN"}} for City.
	if strings.Contains(dbType, "City") {
		mmdb = append(mmdb, byte((7<<5)|1)) // map(1)
		mmdb = append(mmdb, encodeStr("country")...)
		mmdb = append(mmdb, byte((7<<5)|1)) // map(1)
		mmdb = append(mmdb, encodeStr("iso_code")...)
		mmdb = append(mmdb, encodeStr("CN")...)
	} else {
		mmdb = append(mmdb, 0xe0)
	}
	// Metadata marker.
	mmdb = append(mmdb, []byte("\xab\xcd\xefMaxMind.com")...)
	// Metadata map with 7 entries.
	mmdb = append(mmdb, byte((7<<5)|7))
	mmdb = append(mmdb, encodeStr("binary_format_major_uint16")...)
	mmdb = append(mmdb, encodeUint16(2)...)
	mmdb = append(mmdb, encodeStr("binary_format_minor_uint16")...)
	mmdb = append(mmdb, encodeUint16(0)...)
	mmdb = append(mmdb, encodeStr("build_epoch")...)
	mmdb = append(mmdb, encodeUint64(uint64(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Unix()))...)
	mmdb = append(mmdb, encodeStr("database_type")...)
	mmdb = append(mmdb, encodeStr(dbType)...)
	mmdb = append(mmdb, encodeStr("ip_version")...)
	mmdb = append(mmdb, encodeUint16(4)...)
	mmdb = append(mmdb, encodeStr("node_count")...)
	mmdb = append(mmdb, encodeUint32(1)...)
	mmdb = append(mmdb, encodeStr("record_size")...)
	mmdb = append(mmdb, encodeUint16(24)...)

	var gzBuf strings.Builder
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(mmdb); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return []byte(gzBuf.String())
}

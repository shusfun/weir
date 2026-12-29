package center

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestClientQualityVisibilityThresholdsSortingAndFilters(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "q-alice@example.test", "Passw0rd1!")
	bob, _, bobLinkID := createTestUserWithLink(t, s, admin, "q-bob@example.test", "Passw0rd2!")

	aliceDev1, _ := pairTestClientDevice(t, alice, aliceLinkID, "Alice 1", "macos")
	aliceDev2, _ := pairTestClientDevice(t, alice, aliceLinkID, "Alice 2", "ios")
	aliceRevoked, _ := pairTestClientDevice(t, alice, aliceLinkID, "Alice Old", "linux")
	bobDev, _ := pairTestClientDevice(t, bob, bobLinkID, "Bob 1", "windows")

	ctx := context.Background()
	revokedAt := now.Add(-time.Hour)
	if _, err := s.Store.Ent.ClientDevice.UpdateOneID(aliceRevoked).SetRevokedAt(revokedAt).Save(ctx); err != nil {
		t.Fatal(err)
	}

	bucket := now.Truncate(time.Hour)
	insertStat := func(devID, userID int, at time.Time, line string, asn int64, org string, attempts, successes, drops int64, hist []int64) {
		t.Helper()
		if _, err := s.Store.Ent.ClientLineStat.Create().
			SetDeviceID(devID).
			SetUserID(userID).
			SetBucketAt(at).
			SetLine(line).
			SetAsn(asn).
			SetOrg(org).
			SetAttempts(attempts).
			SetSuccesses(successes).
			SetDrops(drops).
			SetLatencyHist(hist).
			Save(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Empty state returns rows: [] (not null).
	wEmpty := alice.do("GET", "/api/v1/me/client-quality", nil, nil)
	if wEmpty.Code != 200 {
		t.Fatalf("empty quality = %d %s", wEmpty.Code, wEmpty.Body.String())
	}
	var emptyRaw struct {
		Hours      int               `json:"hours"`
		MinSamples int               `json:"min_samples"`
		Rows       []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(wEmpty.Body.Bytes(), &emptyRaw); err != nil {
		t.Fatal(err)
	}
	if emptyRaw.Hours != 24 || emptyRaw.MinSamples != 20 || emptyRaw.Rows == nil || len(emptyRaw.Rows) != 0 {
		t.Fatalf("unexpected empty quality payload: %s", wEmpty.Body.String())
	}

	// Invalid hours -> 400 invalid_hours.
	if w := alice.do("GET", "/api/v1/me/client-quality?hours=5", nil, nil); w.Code != 400 || errorCodeOf(t, w) != "invalid_hours" {
		t.Fatalf("invalid hours = %d %s", w.Code, w.Body.String())
	}

	// Alice: attempts=19 (insufficient) on AS4134 / LOW-01.
	insertStat(aliceDev1, aliceID, bucket, "LOW-01", 4134, "CHINANET", 19, 19, 0, []int64{19, 0, 0, 0, 0, 0, 0, 0})
	// Alice: attempts=20 across two devices on AS4134 / OK-01 (p50=100, p90=200).
	insertStat(aliceDev1, aliceID, bucket, "OK-01", 4134, "CHINANET", 10, 9, 1, []int64{5, 4, 0, 0, 0, 0, 0, 0})
	insertStat(aliceDev2, aliceID, bucket, "OK-01", 4134, "CHINANET", 10, 9, 0, []int64{0, 6, 3, 0, 0, 0, 0, 0})
	// Alice: unknown ASN (0) with +Inf bucket -> must sort last, asn:null, org:null, p50_over/p90_over true.
	insertStat(aliceDev1, aliceID, bucket, "INF-01", 0, "", 20, 20, 0, []int64{0, 0, 0, 0, 0, 0, 0, 20})
	// Alice: empty histogram with attempts=20 -> percentiles must be JSON null.
	insertStat(aliceDev1, aliceID, bucket, "NOHIST-01", 4837, "UNICOM", 20, 20, 0, []int64{0, 0, 0, 0, 0, 0, 0, 0})
	// Alice: revoked device stat -> must NOT appear.
	insertStat(aliceRevoked, aliceID, bucket, "REVOKED-01", 4134, "CHINANET", 50, 50, 0, []int64{50, 0, 0, 0, 0, 0, 0, 0})
	// Alice: older than 24h -> must NOT appear in default 24h view.
	insertStat(aliceDev1, aliceID, bucket.Add(-25*time.Hour), "OLD-01", 4134, "CHINANET", 50, 50, 0, []int64{50, 0, 0, 0, 0, 0, 0, 0})
	// Bob: AS9929 / BOB-01 -> invisible to Alice, visible to admin.
	bobUser, err := s.Store.Ent.ClientDevice.Get(ctx, bobDev)
	if err != nil {
		t.Fatal(err)
	}
	insertStat(bobDev, bobUser.UserID, bucket, "BOB-01", 9929, "CUII", 25, 25, 0, []int64{25, 0, 0, 0, 0, 0, 0, 0})

	// Alice fetches quality (even trying ?user=<bobID> must be ignored).
	wAlice := alice.do("GET", fmt.Sprintf("/api/v1/me/client-quality?hours=24&user=%d", bobUser.UserID), nil, nil)
	if wAlice.Code != 200 {
		t.Fatalf("alice quality = %d %s", wAlice.Code, wAlice.Body.String())
	}
	var aliceResp struct {
		Rows []map[string]json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(wAlice.Body.Bytes(), &aliceResp); err != nil {
		t.Fatal(err)
	}
	if len(aliceResp.Rows) != 4 {
		t.Fatalf("alice rows = %d, want 4: %s", len(aliceResp.Rows), wAlice.Body.String())
	}

	lineOf := func(row map[string]json.RawMessage) string {
		var s string
		_ = json.Unmarshal(row["line"], &s)
		return s
	}
	// Verify ordering: AS4134 (LOW-01, OK-01), AS4837 (NOHIST-01), null ASN (INF-01).
	wantOrder := []string{"LOW-01", "OK-01", "NOHIST-01", "INF-01"}
	for i, want := range wantOrder {
		if got := lineOf(aliceResp.Rows[i]); got != want {
			t.Fatalf("row[%d].line = %q, want %q", i, got, want)
		}
	}

	// LOW-01 (attempts=19): insufficient=true and raw JSON null for success_rate/p50_ms/p90_ms.
	low := aliceResp.Rows[0]
	if string(low["insufficient"]) != "true" {
		t.Fatalf("LOW-01 insufficient = %s, want true", low["insufficient"])
	}
	for _, field := range []string{"success_rate", "p50_ms", "p90_ms"} {
		if string(low[field]) != "null" {
			t.Fatalf("LOW-01 %s = %s, want JSON null", field, low[field])
		}
	}

	// OK-01 (attempts=20 across 2 devices): success_rate=0.9, p50=100, p90=200.
	okRow := aliceResp.Rows[1]
	if string(okRow["insufficient"]) != "false" || string(okRow["devices"]) != "2" {
		t.Fatalf("OK-01 unexpected flags: %v", okRow)
	}
	var sr float64
	_ = json.Unmarshal(okRow["success_rate"], &sr)
	if math.Abs(sr-0.9) > 1e-9 || string(okRow["p50_ms"]) != "100" || string(okRow["p90_ms"]) != "200" {
		t.Fatalf("OK-01 metrics = sr:%s p50:%s p90:%s", okRow["success_rate"], okRow["p50_ms"], okRow["p90_ms"])
	}

	// NOHIST-01 (zero histogram sum): p50_ms and p90_ms are JSON null.
	noHist := aliceResp.Rows[2]
	if string(noHist["p50_ms"]) != "null" || string(noHist["p90_ms"]) != "null" {
		t.Fatalf("NOHIST-01 percentiles = p50:%s p90:%s, want null", noHist["p50_ms"], noHist["p90_ms"])
	}

	// INF-01 (unknown ASN): asn/org are JSON null, p50_ms/p90_ms=3200 with over flags.
	infRow := aliceResp.Rows[3]
	if string(infRow["asn"]) != "null" || string(infRow["org"]) != "null" {
		t.Fatalf("INF-01 asn/org = %s/%s, want null/null", infRow["asn"], infRow["org"])
	}
	if string(infRow["p50_ms"]) != "3200" || string(infRow["p90_ms"]) != "3200" || string(infRow["p50_over"]) != "true" || string(infRow["p90_over"]) != "true" {
		t.Fatalf("INF-01 overflow fields = %v", infRow)
	}

	// Admin sees both Alice and Bob (5 rows), and ?hours=168 also sees OLD-01 (6 rows).
	wAdmin := admin.do("GET", "/api/v1/me/client-quality?hours=24", nil, nil)
	if wAdmin.Code != 200 {
		t.Fatalf("admin quality = %d %s", wAdmin.Code, wAdmin.Body.String())
	}
	var adminResp struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(wAdmin.Body.Bytes(), &adminResp); err != nil {
		t.Fatal(err)
	}
	if len(adminResp.Rows) != 5 {
		t.Fatalf("admin 24h rows = %d, want 5", len(adminResp.Rows))
	}

	wWeek := admin.do("GET", fmt.Sprintf("/api/v1/me/client-quality?hours=168&user=%d", aliceID), nil, nil)
	if wWeek.Code != 200 {
		t.Fatalf("admin 168h filtered quality = %d %s", wWeek.Code, wWeek.Body.String())
	}
	var weekResp struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(wWeek.Body.Bytes(), &weekResp); err != nil {
		t.Fatal(err)
	}
	if len(weekResp.Rows) != 5 {
		t.Fatalf("admin 168h alice rows = %d, want 5", len(weekResp.Rows))
	}
}

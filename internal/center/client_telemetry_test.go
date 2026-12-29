package center

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/clientlinestat"
	"github.com/shusfun/weir/packages/clientproto"
)

func pairTestClientDevice(t *testing.T, tc *testClient, linkID int, name, platform string) (int, ed25519.PrivateKey) {
	t.Helper()
	issued := mustJSON(t, tc, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": linkID}, 201)
	_, priv, pubB64 := newTestDeviceKey(t)
	payload := signPairPayload(issued["code"].(string), pubB64, name, platform, priv)
	res := mustJSON(t, tc, "POST", "/api/v1/client/pair", payload, 201)
	return int(res["device_id"].(float64)), priv
}

func sendSignedJSON(t *testing.T, tc *testClient, method, path string, payload any, deviceID int, ts int64, nonce, remoteAddr string, priv ed25519.PrivateKey) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := newSignedDeviceRequest(method, path, raw, int64(deviceID), ts, nonce, priv)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	w := httptest.NewRecorder()
	tc.router.ServeHTTP(w, req)
	return w
}

func TestClientTelemetryIngestMergeAndRateLimit(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	clock := newTestClock(time.Date(2026, 12, 28, 12, 10, 0, 0, time.UTC))
	now := clock.now()
	s.client.now = clock.now
	s.GeoDB = fakeGeo{
		"198.51.100.10": {ASN: 4134, Org: "CHINANET"},
	}

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "tel-alice@example.test", "Passw0rd1!")
	devID, priv := pairTestClientDevice(t, alice, aliceLinkID, "Alice Mac", "macos")

	// Reject forbidden fields before anything is stored (and do not consume rate limit).
	forbiddenDomain := map[string]any{
		"window_start": now.Add(-10 * time.Minute),
		"window_end":   now,
		"domain":       "example.com",
		"lines": []map[string]any{
			{
				"line":       "HK-01",
				"attempts":   10,
				"successes":  10,
				"drops":      0,
				"latency_ms": []int64{10, 0, 0, 0, 0, 0, 0, 0},
			},
		},
	}
	w := sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", forbiddenDomain, devID, now.Unix(), "tel_forbidden_dom_01", "198.51.100.10:1234", priv)
	if w.Code != 400 || errorCodeOf(t, w) != "telemetry_field_forbidden" {
		t.Fatalf("forbidden domain = %d %s", w.Code, w.Body.String())
	}

	forbiddenConns := map[string]any{
		"window_start": now.Add(-10 * time.Minute),
		"window_end":   now,
		"connections":  []string{"1.2.3.4:443"},
		"lines": []map[string]any{
			{
				"line":       "HK-01",
				"attempts":   10,
				"successes":  10,
				"drops":      0,
				"latency_ms": []int64{10, 0, 0, 0, 0, 0, 0, 0},
			},
		},
	}
	w = sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", forbiddenConns, devID, now.Unix(), "tel_forbidden_con_01", "198.51.100.10:1234", priv)
	if w.Code != 400 || errorCodeOf(t, w) != "telemetry_field_forbidden" {
		t.Fatalf("forbidden connections = %d %s", w.Code, w.Body.String())
	}

	// Wrong histogram length -> 400 invalid_telemetry.
	badHist := map[string]any{
		"window_start": now.Add(-10 * time.Minute),
		"window_end":   now,
		"lines": []map[string]any{
			{
				"line":       "HK-01",
				"attempts":   10,
				"successes":  10,
				"drops":      0,
				"latency_ms": []int64{10, 0, 0},
			},
		},
	}
	w = sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", badHist, devID, now.Unix(), "tel_bad_hist_00001", "198.51.100.10:1234", priv)
	if w.Code != 400 || errorCodeOf(t, w) != "invalid_telemetry" {
		t.Fatalf("bad histogram = %d %s", w.Code, w.Body.String())
	}

	if n, err := s.Store.Ent.ClientLineStat.Query().Count(context.Background()); err != nil || n != 0 {
		t.Fatalf("expected 0 ClientLineStat rows after rejected uploads, got %d err=%v", n, err)
	}

	// First valid report (includes duplicate line name inside same payload to verify in-memory fold).
	first := clientproto.Telemetry{
		WindowStart: now.Add(-5 * time.Minute),
		WindowEnd:   now,
		Lines: []clientproto.LineStat{
			{
				Line:      "HK-01",
				Attempts:  10,
				Successes: 8,
				Drops:     1,
				LatencyMs: []int64{2, 3, 2, 1, 0, 0, 0, 0},
			},
			{
				Line:      "HK-01",
				Attempts:  5,
				Successes: 5,
				Drops:     0,
				LatencyMs: []int64{1, 1, 1, 1, 1, 0, 0, 0},
			},
			{
				Line:      "SG-01",
				Attempts:  4,
				Successes: 4,
				Drops:     0,
				LatencyMs: []int64{4, 0, 0, 0, 0, 0, 0, 0},
			},
		},
	}
	w = sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", first, devID, now.Unix(), "tel_valid_first_01", "198.51.100.10:1234", priv)
	if w.Code != 204 {
		t.Fatalf("first valid telemetry = %d %s", w.Code, w.Body.String())
	}

	// Second report within 50 seconds -> 429 telemetry_rate_limited.
	clock.advance(49 * time.Second)
	now = clock.now()
	w = sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", first, devID, now.Unix(), "tel_rate_limited_01", "198.51.100.10:1234", priv)
	if w.Code != 429 || errorCodeOf(t, w) != "telemetry_rate_limited" {
		t.Fatalf("rate limited telemetry = %d %s", w.Code, w.Body.String())
	}

	// Second valid report after 50 seconds in the same UTC hour merges into existing row.
	clock.advance(2 * time.Second)
	now = clock.now()
	second := clientproto.Telemetry{
		WindowStart: now.Add(-5 * time.Minute),
		WindowEnd:   now,
		Lines: []clientproto.LineStat{
			{
				Line:      "HK-01",
				Attempts:  12,
				Successes: 10,
				Drops:     2,
				LatencyMs: []int64{1, 0, 2, 0, 3, 2, 1, 1},
			},
		},
	}
	w = sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", second, devID, now.Unix(), "tel_valid_second_1", "198.51.100.10:1234", priv)
	if w.Code != 204 {
		t.Fatalf("second valid telemetry = %d %s", w.Code, w.Body.String())
	}

	bucket := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	rows, err := s.Store.Ent.ClientLineStat.Query().
		Where(clientlinestat.DeviceIDEQ(devID)).
		Order(clientlinestat.ByLine()).
		All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows len = %d, want 2 (%v)", len(rows), rows)
	}

	hk := rows[0]
	wantHist := []int64{4, 4, 5, 2, 4, 2, 1, 1}
	if hk.UserID != aliceID || !hk.BucketAt.UTC().Equal(bucket) || hk.Asn != 4134 || hk.Org != "CHINANET" {
		t.Fatalf("unexpected HK-01 metadata: user=%d bucket=%v asn=%d org=%q", hk.UserID, hk.BucketAt, hk.Asn, hk.Org)
	}
	if hk.Attempts != 27 || hk.Successes != 23 || hk.Drops != 3 || !reflect.DeepEqual(hk.LatencyHist, wantHist) {
		t.Fatalf("HK-01 merged = attempts:%d successes:%d drops:%d hist:%v", hk.Attempts, hk.Successes, hk.Drops, hk.LatencyHist)
	}

	sg := rows[1]
	if sg.Line != "SG-01" || sg.Attempts != 4 || sg.Successes != 4 || sg.Drops != 0 {
		t.Fatalf("SG-01 unexpected: %+v", sg)
	}
}

func TestClientTelemetryUnknownASNAndRateLimiterBound(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 13, 15, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "tel-noasn@example.test", "Passw0rd1!")
	devID, priv := pairTestClientDevice(t, alice, aliceLinkID, "NoASN", "linux")

	payload := clientproto.Telemetry{
		WindowStart: now.Add(-5 * time.Minute),
		WindowEnd:   now,
		Lines: []clientproto.LineStat{
			{
				Line:      "JP-01",
				Attempts:  3,
				Successes: 2,
				Drops:     1,
				LatencyMs: []int64{1, 1, 0, 0, 0, 0, 0, 0},
			},
		},
	}
	w := sendSignedJSON(t, alice, "POST", "/api/v1/client/telemetry", payload, devID, now.Unix(), "tel_unknown_asn_01", "", priv)
	if w.Code != 204 {
		t.Fatalf("unknown ASN telemetry = %d %s", w.Code, w.Body.String())
	}
	row, err := s.Store.Ent.ClientLineStat.Query().Where(clientlinestat.DeviceIDEQ(devID)).Only(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if row.Asn != 0 || row.Org != "" {
		t.Fatalf("expected asn=0 org=\"\", got asn=%d org=%q", row.Asn, row.Org)
	}

	// Ensure limiter map stays strictly bounded to clientTelemetryRateCap.
	for i := 0; i < clientTelemetryRateCap+64; i++ {
		s.client.telemetryAcquire(i+1, now)
	}
	s.client.mu.Lock()
	size := len(s.client.telemetry)
	s.client.mu.Unlock()
	if size > clientTelemetryRateCap {
		t.Fatalf("telemetry limiter size = %d, exceeds cap %d", size, clientTelemetryRateCap)
	}
}

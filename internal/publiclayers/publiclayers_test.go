package publiclayers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCatalogAndDefaultsExcludeIODA(t *testing.T) {
	cat := Catalog()
	ids := map[string]LayerSpec{}
	for _, spec := range cat {
		ids[spec.ID] = spec
	}
	if _, ok := ids["ioda"]; ok {
		t.Fatal("ioda must not be registered")
	}
	if !ids[LayerDayNight].Builtin {
		t.Fatal("daynight must be builtin")
	}
	if !ids[LayerAtlas].DefaultEnabled || !ids[LayerTor].DefaultEnabled || !ids[LayerOONI].DefaultEnabled {
		t.Fatal("atlas, tor, ooni must default to enabled")
	}
	if ids[LayerRadar].DefaultEnabled || !ids[LayerRadar].RequiresToken || ids[LayerRadar].AllowGateFetch {
		t.Fatal("radar must default off, require token, and forbid gate fetch")
	}
	if _, ok := Lookup("ioda"); ok {
		t.Fatal("Lookup(ioda) must fail")
	}
}

func TestDefaultClientBlocksLoopbackSSRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"relays":[]}`))
	}))
	defer srv.Close()

	f := Fetcher{Endpoints: Endpoints{TorDetails: srv.URL + "/details"}}
	_, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerTor})
	if err == nil {
		t.Fatal("expected default publicnet.Client to reject loopback URL")
	}
}

func TestFetchAtlasNormalizationDirtyRowsAndPagination(t *testing.T) {
	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != UserAgent {
			t.Errorf("unexpected UA: %q", r.Header.Get("User-Agent"))
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/probes":
			page := r.URL.Query().Get("page")
			switch page {
			case "":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"next": srv.URL + "/probes?page=2",
					"results": []map[string]any{
						{"id": 1, "country_code": "us", "is_anchor": false, "geometry": map[string]any{"type": "Point", "coordinates": []float64{-122.4, 37.7}}},
						{"id": 2, "country_code": "US", "is_anchor": true, "geometry": map[string]any{"type": "Point", "coordinates": []float64{-122.2, 37.5}}},
						{"id": 1, "country_code": "US", "is_anchor": false, "geometry": map[string]any{"type": "Point", "coordinates": []float64{-122.4, 37.7}}}, // dup
						{"id": 3, "country_code": "XX1", "is_anchor": false, "geometry": map[string]any{"type": "Point", "coordinates": []float64{200, 10}}},     // invalid lon
						{"id": 4, "country_code": "DE", "is_anchor": false, "geometry": nil},                                                                     // missing geom
					},
				})
			case "2":
				// Self-loop next URL must stop without infinite loop.
				_ = json.NewEncoder(w).Encode(map[string]any{
					"next": srv.URL + "/probes?page=2",
					"results": []map[string]any{
						{"id": 5, "country_code": "jp", "is_anchor": false, "geometry": map[string]any{"type": "Point", "coordinates": []float64{139.7, 35.6}}},
					},
				})
			}
		case "/anchors":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"next": "https://evil.example/steal", // cross-host next must be rejected
				"results": []map[string]any{
					{"id": 2, "country": "US", "geometry": map[string]any{"type": "Point", "coordinates": []float64{-122.2, 37.5}}},
					{"id": 100, "country": "DE", "geometry": map[string]any{"type": "Point", "coordinates": []float64{13.4, 52.5}}},
					{"id": 101, "country": "DE", "geometry": map[string]any{"type": "Point", "coordinates": []float64{13.4, 95.0}}}, // invalid lat
				},
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	f := Fetcher{
		HTTP: srv.Client(),
		Endpoints: Endpoints{
			AtlasProbes:  srv.URL + "/probes",
			AtlasAnchors: srv.URL + "/anchors",
		},
	}
	res, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerAtlas, Now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	data := res.Snapshot.Data.(AtlasData)
	if data.ProbesTotal != 3 || data.AnchorsTotal != 2 {
		t.Fatalf("unexpected totals: %+v", data)
	}
	if !res.Snapshot.Truncated {
		t.Fatal("expected truncated=true due to loop/cross-host next")
	}
	if res.Snapshot.Dropped != 3 {
		t.Fatalf("expected 3 dropped rows, got %d", res.Snapshot.Dropped)
	}
	if res.Snapshot.Attribution == "" || res.Snapshot.License == "" {
		t.Fatal("missing attribution/license")
	}
	if hits.Load() != 3 {
		t.Fatalf("expected 3 requests, got %d", hits.Load())
	}
}

func TestFetchAtlasMaxPagesTruncates(t *testing.T) {
	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		switch r.URL.Path {
		case "/probes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"next": fmt.Sprintf("%s/probes?p=%d", srv.URL, n),
				"results": []map[string]any{
					{"id": int(n), "country_code": "US", "geometry": map[string]any{"type": "Point", "coordinates": []float64{10, 10}}},
				},
			})
		case "/anchors":
			_ = json.NewEncoder(w).Encode(map[string]any{"next": "", "results": []any{}})
		}
	}))
	defer srv.Close()

	f := Fetcher{
		HTTP:      srv.Client(),
		Endpoints: Endpoints{AtlasProbes: srv.URL + "/probes", AtlasAnchors: srv.URL + "/anchors"},
	}
	res, err := f.Fetch(t.Context(), FetchRequest{
		Layer:    LayerAtlas,
		GateMode: true,
		GateFetch: func(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
			resp, err := srv.Client().Get(rawURL)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			var buf bytes.Buffer
			_, err = buf.ReadFrom(resp.Body)
			return buf.Bytes(), err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	data := res.Snapshot.Data.(AtlasData)
	if !res.Snapshot.Truncated || data.PagesFetched != GateAtlasProbesMaxPages+1 {
		t.Fatalf("expected gate mode truncation at %d probe pages + 1 anchor page, got truncated=%v pages=%d", GateAtlasProbesMaxPages, res.Snapshot.Truncated, data.PagesFetched)
	}
}

func TestFetchTorGzipIMSAndDirtyRows(t *testing.T) {
	var seenIMS string
	var return304 atomic.Bool
	var emptyMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenIMS = r.Header.Get("If-Modified-Since")
		if return304.Load() {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		var payload map[string]any
		if emptyMode.Load() {
			payload = map[string]any{"relays": []any{}}
		} else {
			payload = map[string]any{
				"relays": []map[string]any{
					{"country": "de", "as": "AS24940", "as_name": "Hetzner\nOnline", "observed_bandwidth": 1000, "ip": "1.2.3.4"},
					{"country": "DE", "as": "24940", "as_name": "Hetzner", "observed_bandwidth": 500},
					{"country": "us", "as": "bad-asn", "as_name": "IgnoredASN", "observed_bandwidth": 200},
					{"country": "invalid", "as": "AS1", "observed_bandwidth": 100}, // dropped
					{"country": "FR", "as": "AS2", "observed_bandwidth": -10},      // dropped
					{"country": "FR", "as": "AS2", "observed_bandwidth": nil},      // dropped
				},
			}
		}
		raw, _ := json.Marshal(payload)
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		_, _ = gz.Write(raw)
		_ = gz.Close()
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Last-Modified", "Mon, 22 Dec 2026 00:00:00 GMT")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	f := Fetcher{HTTP: srv.Client(), Endpoints: Endpoints{TorDetails: srv.URL}}
	res, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerTor, IfModifiedSince: "Sun, 21 Dec 2026 00:00:00 GMT"})
	if err != nil {
		t.Fatal(err)
	}
	if seenIMS != "Sun, 21 Dec 2026 00:00:00 GMT" {
		t.Fatalf("expected If-Modified-Since header, got %q", seenIMS)
	}
	if strings.Contains(string(res.JSON), "1.2.3.4") {
		t.Fatal("whitelist failed: raw IP leaked into snapshot")
	}
	data := res.Snapshot.Data.(TorData)
	if data.TotalRelays != 3 || data.TotalBandwidth != 1700 || res.Snapshot.Dropped != 3 {
		t.Fatalf("unexpected tor data: %+v dropped=%d", data, res.Snapshot.Dropped)
	}
	if len(data.ASNs) != 1 || data.ASNs[0].ASN != "AS24940" || data.ASNs[0].Name != "HetznerOnline" {
		t.Fatalf("unexpected tor asns: %+v", data.ASNs)
	}

	return304.Store(true)
	res304, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerTor, IfModifiedSince: res.LastModified})
	if err != nil || !res304.NotModified {
		t.Fatalf("expected NotModified, got %+v err=%v", res304, err)
	}

	return304.Store(false)
	emptyMode.Store(true)
	if _, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerTor}); !errors.Is(err, ErrEmptySnapshot) {
		t.Fatalf("expected ErrEmptySnapshot, got %v", err)
	}
}

func TestFetchOONILowCoveragePartialAndDirtyRows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tn := r.URL.Query().Get("test_name")
		if tn == "riseupvpn" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": []map[string]any{
				{"probe_cc": "ir", "ok_count": 10, "anomaly_count": 30, "confirmed_count": 10, "failure_count": 0, "measurement_count": 50},
				{"probe_cc": "BAD", "ok_count": 1, "anomaly_count": 0, "confirmed_count": 0, "failure_count": 0, "measurement_count": 1},
				{"probe_cc": "US", "ok_count": 0, "anomaly_count": 0, "confirmed_count": 0, "failure_count": 0, "measurement_count": 0}, // dropped
			},
		})
	}))
	defer srv.Close()

	f := Fetcher{HTTP: srv.Client(), Endpoints: Endpoints{OONIBase: srv.URL}}
	res, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerOONI})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Snapshot.Partial {
		t.Fatal("expected partial=true when riseupvpn failed")
	}
	data := res.Snapshot.Data.(OONIData)
	if len(data.Tests) != 4 || len(data.PartialTests) != 1 || data.PartialTests[0] != "riseupvpn" {
		t.Fatalf("unexpected ooni tests: %+v", data)
	}
	var sawLow bool
	for _, ts := range data.Tests {
		if ts.Name == "vanilla_tor" && ts.LowCoverage {
			sawLow = true
		}
		if len(ts.Countries) != 1 || ts.Countries[0].CC != "IR" || ts.Countries[0].AnomalyRate == nil || *ts.Countries[0].AnomalyRate != 0.8 {
			t.Fatalf("unexpected ooni country stats for %s: %+v", ts.Name, ts.Countries)
		}
	}
	if !sawLow {
		t.Fatal("vanilla_tor must be marked low_coverage")
	}
}

func TestFetchRadarAuthGateRejectionAndEmptySuccess(t *testing.T) {
	var authHeader string
	var status atomic.Int32
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		if code := int(status.Load()); code != 200 {
			w.WriteHeader(code)
			return
		}
		switch r.URL.Path {
		case "/outages":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"annotations": []any{}}})
		case "/anomalies":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"trafficAnomalies": []any{}}})
		}
	}))
	defer srv.Close()

	f := Fetcher{HTTP: srv.Client(), Endpoints: Endpoints{RadarOutages: srv.URL + "/outages", RadarAnomalies: srv.URL + "/anomalies"}}
	if _, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerRadar}); !errors.Is(err, ErrRadarTokenMissing) {
		t.Fatalf("expected ErrRadarTokenMissing, got %v", err)
	}
	if _, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerRadar, GateMode: true, RadarToken: "tok-123"}); !errors.Is(err, ErrRadarGateUnsupported) {
		t.Fatalf("expected ErrRadarGateUnsupported, got %v", err)
	}
	res, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerRadar, RadarToken: "radar-secret-token"})
	if err != nil {
		t.Fatalf("empty successful radar payload should be allowed: %v", err)
	}
	if authHeader != "Bearer radar-secret-token" {
		t.Fatalf("unexpected auth header: %q", authHeader)
	}
	if strings.Contains(string(res.JSON), "radar-secret-token") {
		t.Fatal("radar token leaked into snapshot")
	}

	status.Store(401)
	if _, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerRadar, RadarToken: "radar-secret-token"}); !errors.Is(err, ErrUnauthorized) || strings.Contains(err.Error(), "radar-secret-token") {
		t.Fatalf("expected ErrUnauthorized without token leak, got %v", err)
	}
}

func TestOversizedResponseAndAtomicStore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), defaultRadarWireLimit+1024))
	}))
	defer srv.Close()

	f := Fetcher{HTTP: srv.Client(), Endpoints: Endpoints{RadarOutages: srv.URL, RadarAnomalies: srv.URL}}
	if _, err := f.Fetch(t.Context(), FetchRequest{Layer: LayerRadar, RadarToken: "tok"}); err == nil {
		t.Fatal("expected oversized response rejection")
	}

	dir := t.TempDir()
	big := make([]byte, MaxSnapshotBytes+1)
	if err := WriteSnapshot(dir, LayerTor, big, Meta{Layer: LayerTor}); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatalf("expected ErrSnapshotTooLarge, got %v", err)
	}

	good := []byte(`{"layer":"tor","schema":1}`)
	sha, etag := ContentETag(good)
	if err := WriteSnapshot(dir, LayerTor, good, Meta{Layer: LayerTor, Schema: 1, SHA256: sha, ETag: etag}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tor.json.part")); !os.IsNotExist(err) {
		t.Fatal("leftover .part file after atomic write")
	}
	body, meta, err := ReadSnapshot(dir, LayerTor)
	if err != nil || string(body) != string(good) || meta.ETag != etag {
		t.Fatalf("roundtrip mismatch: body=%q meta=%+v err=%v", body, meta, err)
	}
	if !MatchETag(`"other", `+etag, etag) || !MatchETag("*", etag) || !MatchETag("W/"+etag, etag) || MatchETag(`"nope"`, etag) {
		t.Fatal("MatchETag mismatch")
	}
	if RetryDelay(1) != 15*time.Minute || RetryDelay(2) != 30*time.Minute || RetryDelay(10) != 6*time.Hour {
		t.Fatal("RetryDelay bounds mismatch")
	}
}

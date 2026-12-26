package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/shusfun/weir/internal/publiclayers"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func TestPublicLayersAuthStatusCodesAndSettingsSymmetry(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	// Create a regular (non-admin) user.
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "pl-user@example.test", "name": "PLUser"}, 200)
	ordinary := login(t, s, "pl-user@example.test", u["password"].(string))

	// Unauthenticated -> 401
	anon := &testClient{t: t, router: s.Router()}
	if w := anon.do("GET", "/api/v1/public-layers", nil, nil); w.Code != 401 {
		t.Fatalf("expected 401 unauth, got %d", w.Code)
	}
	if w := anon.do("PUT", "/api/v1/admin/settings/public-layers", map[string]any{"enabled": false}, nil); w.Code != 401 {
		t.Fatalf("expected 401 unauth admin PUT, got %d", w.Code)
	}

	// Regular user calling admin endpoints with valid payloads -> exact 403
	if w := ordinary.do("GET", "/api/v1/admin/settings/public-layers", nil, nil); w.Code != 403 {
		t.Fatalf("expected 403 regular GET settings, got %d %s", w.Code, w.Body.String())
	}
	if w := ordinary.do("PUT", "/api/v1/admin/settings/public-layers", map[string]any{"enabled": true, "fetch_mode": "direct"}, nil); w.Code != 403 {
		t.Fatalf("expected 403 regular PUT settings, got %d %s", w.Code, w.Body.String())
	}
	if w := ordinary.do("POST", "/api/v1/admin/public-layers/atlas/refresh", map[string]any{}, nil); w.Code != 403 {
		t.Fatalf("expected 403 regular refresh, got %d %s", w.Code, w.Body.String())
	}

	// Unknown / ioda / builtin data endpoints -> 404 public_layer_not_found
	for _, id := range []string{"ioda", "unknown", "daynight"} {
		w := admin.do("GET", "/api/v1/public-layers/"+id, nil, nil)
		if w.Code != 404 || !strings.Contains(w.Body.String(), "public_layer_not_found") {
			t.Fatalf("expected 404 public_layer_not_found for %s, got %d %s", id, w.Code, w.Body.String())
		}
	}

	// No snapshot yet -> 503 public_layer_unavailable
	w := ordinary.do("GET", "/api/v1/public-layers/atlas", nil, nil)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "public_layer_unavailable") {
		t.Fatalf("expected 503 unavailable, got %d %s", w.Code, w.Body.String())
	}

	// Validation errors -> 400 invalid_public_layer_settings
	for _, body := range []map[string]any{
		{"fetch_mode": "bogus"},
		{"fetch_mode": "gate", "fetch_gate_id": 0},
		{"fetch_mode": "gate", "fetch_gate_id": 999999},
		{"layers": map[string]any{"ioda": true}},
		{"layers": map[string]any{"radar": true}},
		{"radar_token": "abc", "clear_radar_token": true},
	} {
		w := admin.do("PUT", "/api/v1/admin/settings/public-layers", body, nil)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_public_layer_settings") {
			t.Fatalf("expected 400 invalid_public_layer_settings for %v, got %d %s", body, w.Code, w.Body.String())
		}
	}

	// Save Radar token & verify encryption + symmetry + preserve on empty + explicit clear
	saved := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"enabled":     true,
		"layers":      map[string]any{"atlas": true, "tor": true, "ooni": true, "radar": true},
		"fetch_mode":  "direct",
		"radar_token": "super-secret-radar-tok",
	}, 200)
	if saved["radar_token_set"] != true {
		t.Fatalf("expected radar_token_set=true, got %v", saved)
	}
	if strings.Contains(jsonText(saved), "super-secret-radar-tok") {
		t.Fatal("plaintext radar token exposed in response")
	}
	row := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(publicLayersSettingKey)).OnlyX(ctx)
	if strings.Contains(jsonText(row.Value), "super-secret-radar-tok") {
		t.Fatal("plaintext radar token stored in database")
	}

	// Leave radar_token empty -> preserves token
	got := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"radar_token": "   ",
	}, 200)
	if got["radar_token_set"] != true {
		t.Fatalf("empty radar_token must preserve existing token: %v", got)
	}
	getView := mustJSON(t, admin, "GET", "/api/v1/admin/settings/public-layers", nil, 200)
	if getView["radar_token_set"] != true || getView["enabled"] != true || getView["fetch_mode"] != "direct" {
		t.Fatalf("GET/PUT symmetry mismatch: %v", getView)
	}

	// Cannot clear token while radar stays enabled
	if w := admin.do("PUT", "/api/v1/admin/settings/public-layers", map[string]any{"clear_radar_token": true}, nil); w.Code != 400 {
		t.Fatalf("expected 400 clearing token while radar enabled, got %d", w.Code)
	}
	cleared := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"layers":            map[string]any{"radar": false},
		"clear_radar_token": true,
	}, 200)
	if cleared["radar_token_set"] != false {
		t.Fatalf("expected radar_token_set=false after clear, got %v", cleared)
	}

	// Disable globally -> GET data & refresh return 409 public_layer_disabled
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{"enabled": false}, 200)
	if w := ordinary.do("GET", "/api/v1/public-layers/atlas", nil, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "public_layer_disabled") {
		t.Fatalf("expected 409 disabled, got %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/public-layers/atlas/refresh", nil, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "public_layer_disabled") {
		t.Fatalf("expected 409 disabled refresh, got %d %s", w.Code, w.Body.String())
	}

	// Audit records exist for settings updates
	cnt, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("public_layers.settings.update")).Count(ctx)
	if err != nil || cnt < 3 {
		t.Fatalf("expected >=3 settings audit records, got %d err=%v", cnt, err)
	}
}

func TestPublicLayersCachingZeroWritesStaleAndUserRedaction(t *testing.T) {
	s, admin := newInstalledServer(t)
	t.Cleanup(s.Close)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "pl-viewer@example.test", "name": "Viewer"}, 200)
	ordinary := login(t, s, "pl-viewer@example.test", u["password"].(string))

	var torHits atomic.Int32
	var torMode atomic.Int32 // 0=ok, 1=304, 2=500, 3=empty
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tor":
			torHits.Add(1)
			switch torMode.Load() {
			case 1:
				w.WriteHeader(http.StatusNotModified)
			case 2:
				w.WriteHeader(http.StatusInternalServerError)
			case 3:
				_ = json.NewEncoder(w).Encode(map[string]any{"relays": []any{}})
			default:
				w.Header().Set("Last-Modified", "Mon, 22 Dec 2026 01:00:00 GMT")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"relays": []map[string]any{
						{"country": "DE", "as": "AS24940", "as_name": "Hetzner", "observed_bandwidth": 1024},
					},
				})
			}
		case "/probes":
			_ = json.NewEncoder(w).Encode(map[string]any{"next": "", "results": []map[string]any{{"id": 1, "country_code": "US", "geometry": map[string]any{"coordinates": []float64{-74, 40.7}}}}})
		case "/anchors":
			_ = json.NewEncoder(w).Encode(map[string]any{"next": "", "results": []any{}})
		case "/ooni":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": []map[string]any{{"probe_cc": "IR", "ok_count": 1, "anomaly_count": 1, "confirmed_count": 0, "failure_count": 0, "measurement_count": 2}}})
		}
	}))
	defer srv.Close()

	s.publicLayersHTTP = srv.Client()
	s.publicLayersEndpoints = publiclayers.Endpoints{
		TorDetails:   srv.URL + "/tor",
		AtlasProbes:  srv.URL + "/probes",
		AtlasAnchors: srv.URL + "/anchors",
		OONIBase:     srv.URL + "/ooni",
	}

	// Disabled global switch -> zero outbound requests & zero writes
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{"enabled": false}, 200)
	s.scheduleDuePublicLayers(t.Context(), time.Now())
	s.publicLayers.wg.Wait()
	if torHits.Load() != 0 {
		t.Fatalf("expected 0 hits while disabled, got %d", torHits.Load())
	}

	// Enable only tor for focused zero-write assertions
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"enabled": true,
		"layers":  map[string]any{"atlas": false, "tor": true, "ooni": false, "radar": false},
	}, 200)

	// First refresh writes snapshot
	mustJSON(t, admin, "POST", "/api/v1/admin/public-layers/tor/refresh", nil, 200)
	if torHits.Load() != 1 {
		t.Fatalf("expected 1 hit, got %d", torHits.Load())
	}
	dataPath := filepath.Join(s.publicLayersDir(), "tor.json")
	metaPath := filepath.Join(s.publicLayersDir(), "tor.meta.json")
	dataStat1, err := os.Stat(dataPath)
	if err != nil {
		t.Fatal(err)
	}
	metaStat1, err := os.Stat(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	origBody, _ := os.ReadFile(dataPath)

	// GET data + ETag + 304
	w := ordinary.do("GET", "/api/v1/public-layers/tor", nil, nil)
	if w.Code != 200 {
		t.Fatalf("expected 200 tor data, got %d %s", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("unexpected headers: ETag=%q Cache-Control=%q", etag, w.Header().Get("Cache-Control"))
	}
	w304 := ordinary.do("GET", "/api/v1/public-layers/tor", nil, map[string]string{"If-None-Match": etag})
	if w304.Code != 304 {
		t.Fatalf("expected 304, got %d", w304.Code)
	}

	// TTL not elapsed -> zero requests, zero writes
	s.scheduleDuePublicLayers(t.Context(), time.Now().Add(30*time.Minute))
	s.publicLayers.wg.Wait()
	if torHits.Load() != 1 {
		t.Fatalf("TTL not elapsed must not fetch again, got %d hits", torHits.Load())
	}

	// 304 Not Modified -> no rewrite of data or meta
	time.Sleep(15 * time.Millisecond)
	torMode.Store(1)
	if _, err := s.refreshOnePublicLayer(t.Context(), publiclayers.LayerTor, time.Now().Add(3*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	dataStat2, _ := os.Stat(dataPath)
	metaStat2, _ := os.Stat(metaPath)
	if !dataStat2.ModTime().Equal(dataStat1.ModTime()) || !metaStat2.ModTime().Equal(metaStat1.ModTime()) {
		t.Fatal("304 must not rewrite snapshot or meta files")
	}

	// Identical SHA-256 on forced refresh -> no rewrite of data or meta
	torMode.Store(0)
	if _, err := s.refreshOnePublicLayer(t.Context(), publiclayers.LayerTor, time.Now().Add(4*time.Hour), true); err != nil {
		t.Fatal(err)
	}
	dataStat3, _ := os.Stat(dataPath)
	metaStat3, _ := os.Stat(metaPath)
	if !dataStat3.ModTime().Equal(dataStat1.ModTime()) || !metaStat3.ModTime().Equal(metaStat1.ModTime()) {
		t.Fatal("unchanged SHA-256 must not rewrite snapshot or meta files")
	}

	// Upstream failure preserves old snapshot and marks stale; NOT added to s.tasks; user does NOT see last_error
	torMode.Store(2)
	if w := admin.do("POST", "/api/v1/admin/public-layers/tor/refresh", nil, nil); w.Code != 503 {
		t.Fatalf("expected 503 on failed refresh, got %d", w.Code)
	}
	afterBody, _ := os.ReadFile(dataPath)
	if string(afterBody) != string(origBody) {
		t.Fatal("failed refresh must preserve previous snapshot bytes")
	}
	s.tasks.mu.Lock()
	failingCount := len(s.tasks.failing)
	s.tasks.mu.Unlock()
	if failingCount != 0 || len(s.tasks.notices()) != 0 {
		t.Fatalf("public layer failure leaked into s.tasks: failing=%d notices=%v", failingCount, s.tasks.notices())
	}

	// Data still served with stale header
	wStale := ordinary.do("GET", "/api/v1/public-layers/tor", nil, nil)
	if wStale.Code != 200 || wStale.Header().Get("X-Weir-Layer-Status") != "stale" {
		t.Fatalf("expected 200 stale, got %d status=%q", wStale.Code, wStale.Header().Get("X-Weir-Layer-Status"))
	}

	// Regular user sees reason_code without last_error; admin sees last_error
	userList := mustJSON(t, ordinary, "GET", "/api/v1/public-layers", nil, 200)
	adminList := mustJSON(t, admin, "GET", "/api/v1/public-layers", nil, 200)
	findLayer := func(list map[string]any, id string) map[string]any {
		for _, raw := range list["layers"].([]any) {
			m := raw.(map[string]any)
			if m["id"] == id {
				return m
			}
		}
		return nil
	}
	uTor := findLayer(userList, "tor")
	aTor := findLayer(adminList, "tor")
	if uTor["status"] != "stale" || uTor["reason_code"] == "" {
		t.Fatalf("unexpected user tor view: %v", uTor)
	}
	if _, has := uTor["last_error"]; has {
		t.Fatalf("regular user response must not include last_error: %v", uTor)
	}
	if aTor["last_error"] == "" || aTor["last_error"] == nil {
		t.Fatalf("admin response should include last_error: %v", aTor)
	}

	// Empty snapshot also preserves old snapshot
	torMode.Store(3)
	if w := admin.do("POST", "/api/v1/admin/public-layers/tor/refresh", nil, nil); w.Code != 503 {
		t.Fatalf("expected 503 on empty snapshot refresh, got %d", w.Code)
	}
	if b, _ := os.ReadFile(dataPath); string(b) != string(origBody) {
		t.Fatal("empty snapshot must not overwrite previous valid snapshot")
	}

	// Refresh audit rows recorded
	rcnt, _ := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("public_layers.refresh")).Count(t.Context())
	if rcnt < 2 {
		t.Fatalf("expected >=2 refresh audits, got %d", rcnt)
	}
}

func TestPublicLayersCloseStopsInFlightPromptly(t *testing.T) {
	s, admin := newInstalledServer(t)
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	s.publicLayersHTTP = srv.Client()
	s.publicLayersEndpoints = publiclayers.Endpoints{TorDetails: srv.URL}
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"enabled": true,
		"layers":  map[string]any{"atlas": false, "tor": true, "ooni": false, "radar": false},
	}, 200)
	s.scheduleDuePublicLayers(context.Background(), time.Now())
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("background fetch did not start")
	}
	done := make(chan struct{})
	go func() {
		s.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close() did not exit promptly after cancelling public layers")
	}
}

func TestGateDeleteClearsPublicLayersFetchGate(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"enabled":       true,
		"fetch_mode":    "gate",
		"fetch_gate_id": gid,
		"layers":        map[string]any{"atlas": true, "tor": true, "ooni": true, "radar": false},
	}, 200)

	base := "/api/v1/admin/gates/" + itoa(gid)
	preview := mustJSON(t, admin, "POST", base+"/delete-preview", map[string]any{}, 200)
	impact := preview["impact"].(map[string]any)
	if impact["public_layers_fetch_gate"] != true {
		t.Fatalf("expected public_layers_fetch_gate=true in preview, got %v", impact)
	}
	confirm := map[string]any{
		"preview_token": preview["preview_token"],
		"confirm_name":  impact["gate"].(map[string]any)["name"],
	}
	mustJSON(t, admin, "DELETE", base, confirm, 200)

	settings := mustJSON(t, admin, "GET", "/api/v1/admin/settings/public-layers", nil, 200)
	if settings["fetch_mode"] != "gate" || settings["fetch_gate_id"] != float64(0) || settings["fetch_gate_deleted"] != true {
		t.Fatalf("expected deleted gate state without silent fallback to direct: %v", settings)
	}
	list := mustJSON(t, admin, "GET", "/api/v1/public-layers", nil, 200)
	if list["fetch_gate_deleted"] != true {
		t.Fatalf("expected fetch_gate_deleted=true in list: %v", list)
	}
	cnt, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("public_layers.fetch_gate_cleared")).Count(ctx)
	if err != nil || cnt != 1 {
		t.Fatalf("expected 1 public_layers.fetch_gate_cleared audit, got %d err=%v", cnt, err)
	}
}

func TestStaticAssetsMIMEAndCacheHeaders(t *testing.T) {
	s, _ := newInstalledServer(t)
	s.Assets = fstest.MapFS{
		"index.html":         {Data: []byte("<!doctype html><title>Weir</title>")},
		"assets/font.woff2":  {Data: []byte("woff2-bytes")},
		"assets/font.woff":   {Data: []byte("woff-bytes")},
		"assets/earth.webp":  {Data: []byte("webp-bytes")},
		"assets/earth.jpg":   {Data: []byte("jpg-bytes")},
		"assets/meta.json":   {Data: []byte(`{"ok":true}`)},
		"assets/app.js.map":  {Data: []byte(`{"version":3}`)},
		"assets/blob.xyzbin": {Data: []byte{0, 1, 2, 3}},
		"favicon.ico":        {Data: []byte("ico-bytes")},
		"robots.txt":         {Data: []byte("User-agent: *\n")},
	}
	client := &testClient{t: t, router: s.Router()}

	cases := []struct {
		path string
		mime string
		imm  bool
	}{
		{"/assets/font.woff2", "font/woff2", true},
		{"/assets/font.woff", "font/woff", true},
		{"/assets/earth.webp", "image/webp", true},
		{"/assets/earth.jpg", "image/jpeg", true},
		{"/assets/meta.json", "application/json", true},
		{"/assets/app.js.map", "application/json", true},
		{"/assets/blob.xyzbin", "application/octet-stream", true},
		{"/favicon.ico", "image/x-icon", false},
		{"/robots.txt", "text/plain; charset=utf-8", false},
	}
	for _, tc := range cases {
		w := client.do("GET", tc.path, nil, nil)
		if w.Code != 200 {
			t.Fatalf("%s: expected 200, got %d", tc.path, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != tc.mime {
			t.Fatalf("%s: expected Content-Type %q, got %q", tc.path, tc.mime, ct)
		}
		if tc.imm {
			if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
				t.Fatalf("%s: expected immutable Cache-Control, got %q", tc.path, cc)
			}
			etag := w.Header().Get("ETag")
			if !strings.HasPrefix(etag, `"sha256:`) {
				t.Fatalf("%s: expected strong sha256 ETag, got %q", tc.path, etag)
			}
			w304 := client.do("GET", tc.path, nil, map[string]string{"If-None-Match": etag})
			if w304.Code != 304 || w304.Body.Len() != 0 {
				t.Fatalf("%s: expected 304 empty body, got %d len=%d", tc.path, w304.Code, w304.Body.Len())
			}
		}
	}

	// index.html and SPA fallback must stay no-cache
	for _, p := range []string{"/", "/index.html", "/linkmap"} {
		w := client.do("GET", p, nil, nil)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("%s: unexpected index response code=%d cc=%q ct=%q", p, w.Code, w.Header().Get("Cache-Control"), w.Header().Get("Content-Type"))
		}
	}
}

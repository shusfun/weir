package center

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

func TestPublicStatusBoardValidationAndLifecycle(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	anon := &testClient{t: t, router: admin.router}

	g1 := pairFakeGate(t, admin)
	g2 := pairFakeGate(t, admin)
	gRevoked := pairFakeGate(t, admin)
	mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/gates/%d/revoke", gRevoked.id), nil, 200)

	// Empty, whitespace-only, overlong public_label, unknown gate_id, revoked gate_id, and duplicate gate_id must be rejected.
	badPayloads := []map[string]any{
		{
			"slug": "bad-empty-label",
			"data": map[string]any{
				"enabled": true,
				"title":   "Status",
				"status_board": map[string]any{
					"enabled": true,
					"gates":   []any{map[string]any{"gate_id": g1.id, "public_label": "", "region": "HK"}},
				},
			},
		},
		{
			"slug": "bad-ws-label",
			"data": map[string]any{
				"enabled": true,
				"title":   "Status",
				"status_board": map[string]any{
					"enabled": true,
					"gates":   []any{map[string]any{"gate_id": g1.id, "public_label": "   \t  ", "region": "HK"}},
				},
			},
		},
		{
			"slug": "bad-long-label",
			"data": map[string]any{
				"enabled": true,
				"title":   "Status",
				"status_board": map[string]any{
					"enabled": true,
					"gates":   []any{map[string]any{"gate_id": g1.id, "public_label": strings.Repeat("a", 61), "region": "HK"}},
				},
			},
		},
		{
			"slug": "bad-missing-gate",
			"data": map[string]any{
				"enabled": true,
				"title":   "Status",
				"status_board": map[string]any{
					"enabled": true,
					"gates":   []any{map[string]any{"gate_id": 999999, "public_label": "Node-X", "region": "US"}},
				},
			},
		},
		{
			"slug": "bad-revoked-gate",
			"data": map[string]any{
				"enabled": true,
				"title":   "Status",
				"status_board": map[string]any{
					"enabled": true,
					"gates":   []any{map[string]any{"gate_id": gRevoked.id, "public_label": "Node-R", "region": "JP"}},
				},
			},
		},
		{
			"slug": "bad-dup-gate",
			"data": map[string]any{
				"enabled": true,
				"title":   "Status",
				"status_board": map[string]any{
					"enabled": true,
					"gates": []any{
						map[string]any{"gate_id": g1.id, "public_label": "Node-A", "region": "HK"},
						map[string]any{"gate_id": g1.id, "public_label": "Node-B", "region": "HK"},
					},
				},
			},
		},
	}
	for i, payload := range badPayloads {
		if w := admin.do("POST", "/api/v1/admin/public-pages", payload, nil); w.Code != 400 {
			t.Fatalf("bad payload #%d = %d %s, want 400", i, w.Code, w.Body.String())
		}
	}

	// Default status_board is disabled; page summary omits status_board and status endpoint returns 404.
	plainPage := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{
		"slug": "plain",
		"data": map[string]any{"enabled": true, "title": "Plain Page"},
	}, 200)
	plainID := int(plainPage["id"].(float64))
	if plainSummary := mustJSON(t, anon, "GET", "/api/v1/pages/plain", nil, 200); plainSummary["status_board"] != nil {
		t.Fatalf("expected nil status_board when disabled, got %v", plainSummary["status_board"])
	}
	mustJSON(t, anon, "GET", "/api/v1/pages/plain/status", nil, 404)

	// Enable status board with require_token=true and empty status_board.title (falls back to page title).
	updated := mustJSON(t, admin, "PATCH", fmt.Sprintf("/api/v1/admin/public-pages/%d", plainID), map[string]any{
		"data": map[string]any{
			"enabled": true,
			"title":   "Edge Portal",
			"status_board": map[string]any{
				"enabled":       true,
				"require_token": true,
				"show_cpu":      true,
				"gates": []any{
					map[string]any{"gate_id": g1.id, "public_label": "  HK Edge 1  ", "region": "  HK  "},
				},
			},
		},
	}, 200)
	tok1, _ := updated["status_token"].(string)
	if len(tok1) != 64 {
		t.Fatalf("expected 64-hex initial token, got %q", tok1)
	}

	// Verify token is stored encrypted (never plaintext) and listPages does not expose token_sealed or plaintext.
	stored, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kindPage), resource.KeyEQ("plain")).Only(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sbRaw, _ := stored.Data["status_board"].(map[string]any)
	sealed, _ := sbRaw["token_sealed"].(string)
	if sealed == "" || sealed == tok1 || strings.Contains(fmt.Sprint(stored.Data), tok1) {
		t.Fatalf("token must be encrypted at rest, got %v", sbRaw)
	}
	dec, err := s.Crypto.Decrypt(sealed)
	if err != nil || dec != tok1 {
		t.Fatalf("decrypt token_sealed = %q err=%v, want %q", dec, err, tok1)
	}

	listed := mustJSON(t, admin, "GET", "/api/v1/admin/public-pages", nil, 200)["items"].([]any)
	listRaw, _ := json.Marshal(listed)
	if strings.Contains(string(listRaw), tok1) || strings.Contains(string(listRaw), sealed) || strings.Contains(string(listRaw), "token_sealed") {
		t.Fatalf("admin listPages leaked token: %s", string(listRaw))
	}

	// Public summary exposes only enabled/require_token/title (never token or gates).
	sumW := anon.do("GET", "/api/v1/pages/plain", nil, nil)
	if sumW.Code != 200 {
		t.Fatalf("public summary = %d %s", sumW.Code, sumW.Body.String())
	}
	if strings.Contains(sumW.Body.String(), tok1) || strings.Contains(sumW.Body.String(), sealed) || strings.Contains(sumW.Body.String(), "HK Edge 1") {
		t.Fatalf("public summary leaked token or gate details: %s", sumW.Body.String())
	}
	summary := decode(t, sumW)
	sbCfg := summary["status_board"].(map[string]any)
	if sbCfg["enabled"] != true || sbCfg["require_token"] != true || sbCfg["title"] != "Edge Portal" {
		t.Fatalf("unexpected public status_board summary = %v", sbCfg)
	}

	// Missing, wrong, or query-param token returns 404 page_not_found; header token returns 200.
	mustJSON(t, anon, "GET", "/api/v1/pages/plain/status", nil, 404)
	if w := anon.do("GET", "/api/v1/pages/plain/status", nil, map[string]string{"X-Weir-Status-Token": "bad"}); w.Code != 404 {
		t.Fatalf("wrong header token = %d", w.Code)
	}
	if w := anon.do("GET", "/api/v1/pages/plain/status?token="+tok1, nil, nil); w.Code != 404 {
		t.Fatalf("query token = %d, want 404", w.Code)
	}
	if w := anon.do("GET", "/api/v1/pages/plain/status", nil, map[string]string{"X-Weir-Status-Token": tok1}); w.Code != 200 {
		t.Fatalf("valid header token = %d %s", w.Code, w.Body.String())
	}

	// Saving page without status_board OR updating status_board preserves existing token_sealed!
	mustJSON(t, admin, "PATCH", fmt.Sprintf("/api/v1/admin/public-pages/%d", plainID), map[string]any{
		"data": map[string]any{"enabled": true, "title": "Edge Portal v2"},
	}, 200)
	if w := anon.do("GET", "/api/v1/pages/plain/status", nil, map[string]string{"X-Weir-Status-Token": tok1}); w.Code != 200 {
		t.Fatalf("token lost after PATCH without status_board = %d %s", w.Code, w.Body.String())
	}
	patchRes := mustJSON(t, admin, "PATCH", fmt.Sprintf("/api/v1/admin/public-pages/%d", plainID), map[string]any{
		"data": map[string]any{
			"enabled": true,
			"title":   "Edge Portal v2",
			"status_board": map[string]any{
				"enabled":       true,
				"title":         "Custom Status Title",
				"require_token": true,
				"show_cpu":      true,
				"show_mem":      true,
				"gates": []any{
					map[string]any{"gate_id": g2.id, "public_label": "JP Edge 2", "region": "JP"},
					map[string]any{"gate_id": g1.id, "public_label": "HK Edge 1", "region": "HK"},
				},
			},
		},
	}, 200)
	if patchRes["status_token"] != nil {
		t.Fatalf("expected existing token preserved without re-minting, got %v", patchRes["status_token"])
	}
	if w := anon.do("GET", "/api/v1/pages/plain/status", nil, map[string]string{"X-Weir-Status-Token": tok1}); w.Code != 200 {
		t.Fatalf("token overwritten after status_board PATCH = %d %s", w.Code, w.Body.String())
	}

	// Rotate token: old token immediately 404, new token 200, audit entry written.
	rotated := mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/public-pages/%d/status-token/rotate", plainID), nil, 200)
	tok2, _ := rotated["token"].(string)
	if len(tok2) != 64 || tok2 == tok1 {
		t.Fatalf("rotated token = %q, prev = %q", tok2, tok1)
	}
	if !auditHas(t, s, 1, "page.status_token.rotate", "page:plain", "ok") {
		t.Fatal("missing audit log for page.status_token.rotate")
	}
	if w := anon.do("GET", "/api/v1/pages/plain/status", nil, map[string]string{"X-Weir-Status-Token": tok1}); w.Code != 404 {
		t.Fatalf("old token after rotate = %d, want 404", w.Code)
	}
	if w := anon.do("GET", "/api/v1/pages/plain/status", nil, map[string]string{"X-Weir-Status-Token": tok2}); w.Code != 200 {
		t.Fatalf("new token after rotate = %d %s", w.Code, w.Body.String())
	}
}

func TestPublicStatusBoardMetricsAndPrivacy(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	anon := &testClient{t: t, router: admin.router}
	ctx := t.Context()

	gOnline := pairFakeGate(t, admin)
	gOffline := pairFakeGate(t, admin)
	gHidden := pairFakeGate(t, admin)

	// Populate sensitive fields across all gates.
	s.Store.Ent.Gate.UpdateOneID(int(gOnline.id)).
		SetName("secret-gate-online").
		SetPublicHost("203.0.113.10").
		SetBillingNote("secret-billing-online").
		SetProviderName("SecretCloudA").
		ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(gOffline.id)).
		SetName("secret-gate-offline").
		SetPublicHost("203.0.113.20").
		SetBillingNote("secret-billing-offline").
		SetProviderName("SecretCloudB").
		ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(gHidden.id)).
		SetName("secret-gate-unlisted").
		SetPublicHost("203.0.113.30").
		SetBillingNote("secret-billing-hidden").
		SetProviderName("SecretCloudC").
		ExecX(ctx)

	// Seed sing-box binary in kernel cache so vless-reality node creation succeeds.
	if _, err := s.kernelCache().Put("sing-box", "1.14.4", "amd64", []byte("sing-box-binary")); err != nil {
		t.Fatal(err)
	}

	// Create a node & user credential on gOnline to verify credentials never leak.
	nodeRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":        gOnline.id,
		"name":           "secret-node-name",
		"preset":         "vless-reality",
		"port":           1443,
		"reality_target": "secret-sni.example.test",
		"skip_probe":     true,
	}, 200)
	_ = nodeRes
	userRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":     "member@example.test",
		"password":  "Passw0rd",
		"all_nodes": false,
		"node_ids":  []any{nodeRes["id"]},
	}, 200)
	uid := int(userRes["id"].(float64))
	links := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/admin/users/%d/links", uid), nil, 200)["items"].([]any)
	linkToken := links[0].(map[string]any)["token"].(string)

	// Configure traffic quota on gOnline (1000 bytes quota) and send live heartbeat (250 bytes used = 25.0%).
	tCfg := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/admin/gates/%d/traffic", gOnline.id), nil, 200)
	mustJSON(t, admin, "PUT", fmt.Sprintf("/api/v1/admin/gates/%d/traffic", gOnline.id), map[string]any{
		"quota":     1000,
		"mode":      "sum",
		"reset_day": 1,
		"revision":  tCfg["revision"],
	}, 200)

	now := time.Now().UTC()
	cpu := 42.5
	memTotal := uint64(4 << 30)
	memUsed := uint64(1 << 30)
	rx, tx := uint64(1000), uint64(2000)
	heartbeat(t, gOnline, contracts.Heartbeat{
		Version:  "test",
		Hostname: "secret-hostname-1",
		Arch:     "amd64",
		Host: &contracts.HostSample{
			ObservedAt: now,
			BootID:     "boot-1",
			CPUPercent: &cpu,
			MemTotal:   &memTotal,
			MemUsed:    &memUsed,
			NetRxBytes: &rx,
			NetTxBytes: &tx,
		},
	})
	// Second heartbeat increments traffic counter by 100 + 150 = 250 bytes (25.0%).
	rx2, tx2 := uint64(1100), uint64(2150)
	heartbeat(t, gOnline, contracts.Heartbeat{
		Version:  "test",
		Hostname: "secret-hostname-1",
		Arch:     "amd64",
		Host: &contracts.HostSample{
			ObservedAt: now.Add(time.Second),
			BootID:     "boot-1",
			CPUPercent: &cpu,
			MemTotal:   &memTotal,
			MemUsed:    &memUsed,
			NetRxBytes: &rx2,
			NetTxBytes: &tx2,
		},
	})

	// Seed 24h samples for gOnline in two specific hours:
	// - current hour bucket (23): already has 1 sample from heartbeat; add 29 more => 30/60 = 0.5
	// - 2 hours ago bucket (21): add 60 samples => 60/60 = 1.0
	// - other hours: 0 samples => nil (not 0!)
	curMin := minuteOf(now)
	for m := 1; m <= 29; m++ {
		at := curMin.Add(-time.Duration(m) * time.Minute)
		s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(int(gOnline.id)).SetAt(at).SetTraffic(0).
			OnConflictColumns(sample.FieldScope, sample.FieldSubjectID, sample.FieldAt).Ignore().ExecX(ctx)
	}
	bucket21Start := minuteOf(now).Add(time.Minute).Add(-3 * time.Hour)
	for m := 0; m < 60; m++ {
		at := bucket21Start.Add(time.Duration(m) * time.Minute)
		s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(int(gOnline.id)).SetAt(at).SetTraffic(0).
			OnConflictColumns(sample.FieldScope, sample.FieldSubjectID, sample.FieldAt).Ignore().ExecX(ctx)
	}

	// Make gOffline explicitly offline (>90s ago) even if it had old Host data.
	staleAt := now.Add(-5 * time.Minute)
	if err := s.Store.SetGateObservation(ctx, int(gOffline.id), store.GateObservation{
		SeenAt: staleAt,
		Host:   map[string]any{"observed_at": staleAt, "cpu_percent": 99.0, "mem_used": 100, "mem_total": 200},
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Gate.UpdateOneID(int(gOffline.id)).SetLastSeenAt(staleAt).ExecX(ctx)

	// Create public page with status board enabled (no token, all metrics enabled).
	page := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{
		"slug": "status",
		"data": map[string]any{
			"enabled": true,
			"title":   "Service Status",
			"status_board": map[string]any{
				"enabled":         true,
				"title":           "Node Health",
				"require_token":   false,
				"show_cpu":        true,
				"show_mem":        true,
				"show_traffic":    true,
				"show_uptime_24h": true,
				"gates": []any{
					map[string]any{"gate_id": gOffline.id, "public_label": "Tokyo-Backup", "region": "JP"},
					map[string]any{"gate_id": gOnline.id, "public_label": "HongKong-Core", "region": "HK"},
				},
			},
		},
	}, 200)
	pageID := int(page["id"].(float64))

	w := anon.do("GET", "/api/v1/pages/status/status", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET status = %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := w.Header().Get("Vary"); got != "X-Weir-Status-Token" {
		t.Fatalf("Vary = %q", got)
	}

	rawBody := w.Body.String()
	// Strict privacy assertions: zero leaks of IPs, Gate.name, billing_note, provider_name, hostname, node/user credentials, or unlisted gate.
	for _, forbidden := range []string{
		"203.0.113.10", "203.0.113.20", "203.0.113.30",
		"secret-gate-online", "secret-gate-offline", "secret-gate-unlisted",
		"secret-billing-online", "secret-billing-offline", "secret-billing-hidden",
		"SecretCloudA", "SecretCloudB", "SecretCloudC",
		"secret-hostname-1", "secret-node-name", "secret-sni.example.test",
		linkToken, "gate_id",
	} {
		if strings.Contains(rawBody, forbidden) {
			t.Fatalf("status response leaked %q in body: %s", forbidden, rawBody)
		}
	}

	var resp contracts.PublicStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal PublicStatusResponse: %v", err)
	}
	if resp.Title != "Node Health" {
		t.Fatalf("title = %q, want Node Health", resp.Title)
	}
	obs, err := time.Parse(time.RFC3339, resp.ObservedAt)
	if err != nil || obs.Second() != 0 || obs.Location() != time.UTC {
		t.Fatalf("observed_at = %q (err=%v), want minute-truncated UTC RFC3339", resp.ObservedAt, err)
	}
	if len(resp.Gates) != 2 {
		t.Fatalf("len(gates) = %d, want 2", len(resp.Gates))
	}

	// Whitelist order preserved: [0] is Tokyo-Backup (offline), [1] is HongKong-Core (online).
	off := resp.Gates[0]
	if off.PublicLabel != "Tokyo-Backup" || off.Region != "JP" || off.Online {
		t.Fatalf("offline gate = %+v", off)
	}
	if off.CpuPercent != nil || off.MemPercent != nil || off.TrafficPercent != nil {
		t.Fatalf("offline gate must have nil cpu/mem/traffic_percent, got %+v", off)
	}
	if off.TrafficState == nil || *off.TrafficState != "unknown" {
		t.Fatalf("offline gate traffic_state = %v, want unknown", off.TrafficState)
	}
	if len(off.Uptime24h) != 24 {
		t.Fatalf("offline uptime_24h len = %d, want 24", len(off.Uptime24h))
	}
	for i, slot := range off.Uptime24h {
		if slot != nil {
			t.Fatalf("offline gate missing samples must be nil at hour %d, got %v", i, *slot)
		}
	}

	on := resp.Gates[1]
	if on.PublicLabel != "HongKong-Core" || on.Region != "HK" || !on.Online {
		t.Fatalf("online gate = %+v", on)
	}
	if on.CpuPercent == nil || *on.CpuPercent != 42.5 {
		t.Fatalf("online cpu_percent = %v, want 42.5", on.CpuPercent)
	}
	if on.MemPercent == nil || *on.MemPercent != 25.0 {
		t.Fatalf("online mem_percent = %v, want 25.0", on.MemPercent)
	}
	if on.TrafficPercent == nil || *on.TrafficPercent != 25.0 {
		t.Fatalf("online traffic_percent = %v, want 25.0", on.TrafficPercent)
	}
	if on.TrafficState == nil || *on.TrafficState != "partial" {
		t.Fatalf("online traffic_state = %v, want partial", on.TrafficState)
	}
	if len(on.Uptime24h) != 24 {
		t.Fatalf("online uptime_24h len = %d, want 24", len(on.Uptime24h))
	}
	if on.Uptime24h[21] == nil || math.Abs(*on.Uptime24h[21]-1.0) > 1e-4 {
		t.Fatalf("hour 21 uptime = %v, want 1.0", on.Uptime24h[21])
	}
	if on.Uptime24h[23] == nil || math.Abs(*on.Uptime24h[23]-0.5) > 0.05 {
		t.Fatalf("hour 23 uptime = %v, want ~0.5", on.Uptime24h[23])
	}
	if on.Uptime24h[0] != nil || on.Uptime24h[10] != nil {
		t.Fatalf("missing sample hours must be nil, got [0]=%v [10]=%v", on.Uptime24h[0], on.Uptime24h[10])
	}

	// Verify display switches off hide respective fields cleanly.
	mustJSON(t, admin, "PATCH", fmt.Sprintf("/api/v1/admin/public-pages/%d", pageID), map[string]any{
		"data": map[string]any{
			"enabled": true,
			"title":   "Service Status",
			"status_board": map[string]any{
				"enabled":         true,
				"title":           "Node Health",
				"require_token":   false,
				"show_cpu":        false,
				"show_mem":        false,
				"show_traffic":    false,
				"show_uptime_24h": false,
				"gates": []any{
					map[string]any{"gate_id": gOnline.id, "public_label": "HongKong-Core", "region": "HK"},
				},
			},
		},
	}, 200)
	w2 := anon.do("GET", "/api/v1/pages/status/status", nil, nil)
	if w2.Code != 200 {
		t.Fatalf("GET status (switches off) = %d %s", w2.Code, w2.Body.String())
	}
	var resp2 contracts.PublicStatusResponse
	if err := json.Unmarshal(w2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if len(resp2.Gates) != 1 {
		t.Fatalf("len(gates) = %d, want 1", len(resp2.Gates))
	}
	gSwOff := resp2.Gates[0]
	if gSwOff.CpuPercent != nil || gSwOff.MemPercent != nil || gSwOff.TrafficPercent != nil || gSwOff.TrafficState != nil || len(gSwOff.Uptime24h) != 0 {
		t.Fatalf("switches off must nil/empty metrics, got %+v", gSwOff)
	}

	// Revoking a whitelisted gate omits it from public status without failing the endpoint.
	s.Store.Ent.Gate.UpdateOneID(int(gOnline.id)).SetStatus(gate.StatusRevoked).ExecX(ctx)
	w3 := anon.do("GET", "/api/v1/pages/status/status", nil, nil)
	if w3.Code != 200 {
		t.Fatalf("GET status after gate revoke = %d %s", w3.Code, w3.Body.String())
	}
	var resp3 contracts.PublicStatusResponse
	if err := json.Unmarshal(w3.Body.Bytes(), &resp3); err != nil {
		t.Fatal(err)
	}
	if len(resp3.Gates) != 0 {
		t.Fatalf("revoked gate must be omitted from public status, got %+v", resp3.Gates)
	}
}

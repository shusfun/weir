package center

import (
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func TestClassifyIPType(t *testing.T) {
	cases := []struct {
		name     string
		asn      uint
		org      string
		known    bool
		wantType string
		wantRisk string
	}{
		{"hosting", 13335, "Cloudflare, Inc.", true, "hosting", "medium"},
		{"isp", 4134, "CHINANET BACKBONE", true, "isp", "low"},
		{"unknown", 0, "", false, "unknown", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ, risk := classifyIPType(tc.asn, tc.org, tc.known)
			if typ != tc.wantType || risk != tc.wantRisk {
				t.Fatalf("classifyIPType(%d, %q, %v) = (%q, %q), want (%q, %q)", tc.asn, tc.org, tc.known, typ, risk, tc.wantType, tc.wantRisk)
			}
		})
	}
}

func TestGateBenchmarkLifecycleAndAuth(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	caps, err := s.Store.Tasks.Capabilities(t.Context(), gid)
	if err != nil {
		t.Fatal(err)
	}
	if caps.Tasks == nil {
		caps.Tasks = map[string]int{}
	}
	caps.Tasks[contracts.ActionHostBench] = contracts.TaskSchemaVersion(contracts.ActionHostBench)
	if err := s.Store.Tasks.SetCapabilities(t.Context(), gid, caps); err != nil {
		t.Fatal(err)
	}

	// 未测时 GET 返回 {"measured": false}。
	empty := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/benchmark", nil, 200)
	if empty["measured"] != false {
		t.Fatalf("unmeasured GET = %v, want measured=false", empty)
	}
	if cached, err := s.cachedGateBenchmark(t.Context(), gid); err != nil || cached != nil {
		t.Fatalf("cachedGateBenchmark unmeasured = %v, %v", cached, err)
	}

	// 假 Gate 返回基准结果。
	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionHostBench: func(a contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{
				OK: true,
				Result: map[string]any{
					"ok":            true,
					"download_mbps": 123.45,
					"return_routes": map[string]any{"ct": "CN2 GIA", "cu": "9929", "cm": "CMI"},
					"exit_rtts":     []any{map[string]any{"exit_id": 1, "label": "jp", "rtt_ms": 42.5}},
					"ip_purity":     map[string]any{"type": "hosting", "risk": "medium", "google_ok": true},
				},
			}
		},
	})

	posted := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/benchmark", nil, 200)
	if posted["ok"] != true || int(posted["gate_id"].(float64)) != gid || posted["download_mbps"] != 123.45 {
		t.Fatalf("POST benchmark = %v", posted)
	}
	got := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/benchmark", nil, 200)
	if got["download_mbps"] != posted["download_mbps"] || got["measured_at"] != posted["measured_at"] {
		t.Fatalf("GET benchmark = %v, want match POST %v", got, posted)
	}
	routes, _ := got["return_routes"].(map[string]any)
	if routes["ct"] != "CN2 GIA" || routes["cu"] != "9929" || routes["cm"] != "CMI" {
		t.Fatalf("return_routes = %v", routes)
	}

	// 离线 Gate 返回 409 且不写 Resource。
	offline := pairFakeGate(t, admin)
	offID := int(offline.id)
	old := time.Now().Add(-5 * time.Minute)
	s.Store.Ent.Gate.UpdateOneID(offID).SetLastSeenAt(old).ExecX(t.Context())
	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(offID)+"/benchmark", nil, nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "gate_offline") {
		t.Fatalf("offline benchmark = %d %s", w.Code, w.Body.String())
	}
	exists := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(contracts.ResourceKindGateBenchmark), resource.KeyEQ(itoa(offID))).
		ExistX(t.Context())
	if exists {
		t.Fatal("offline benchmark must not write Resource cache")
	}

	// 非管理员访问返回 403。
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "bench-user@example.test"}, 200)
	member := login(t, s, "bench-user@example.test", u["password"].(string))
	for _, req := range []struct{ method, path string }{
		{"POST", "/api/v1/admin/gates/" + itoa(gid) + "/benchmark"},
		{"GET", "/api/v1/admin/gates/" + itoa(gid) + "/benchmark"},
	} {
		rw := member.do(req.method, req.path, nil, nil)
		if rw.Code != 403 {
			t.Fatalf("non-admin %s %s = %d, want 403", req.method, req.path, rw.Code)
		}
	}
}

func TestExitPurityFlowAndAuth(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	s.GeoDB = fakeGeo{
		"198.51.100.88": geoip.Location{IP: "198.51.100.88", Country: "JP", ASN: 16509, Org: "Amazon Data Services"},
	}
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.9", "port": 1080, "password": "secret"}, 200)
	eid := int(ex["id"].(float64))

	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 11, "exit_ip": "198.51.100.88", "udp": true}}
		},
	})

	res := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/purity", nil, 200)
	if res["ok"] != true || res["type"] != "hosting" || res["risk"] != "medium" || res["udp_ok"] != true {
		t.Fatalf("purity = %v", res)
	}
	if res["google_ok"] != nil || res["openai_ok"] != nil || res["claude_ok"] != nil {
		t.Fatalf("unprobed AI reachability must be nil, got %v", res)
	}
	cached, err := s.cachedExitPurity(t.Context(), eid)
	if err != nil || cached == nil || cached.Type != "hosting" || cached.Risk != "medium" {
		t.Fatalf("cachedExitPurity = %+v, %v", cached, err)
	}

	// 非管理员访问返回 403。
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "purity-user@example.test"}, 200)
	member := login(t, s, "purity-user@example.test", u["password"].(string))
	rw := member.do("POST", "/api/v1/admin/exits/"+itoa(eid)+"/purity", nil, nil)
	if rw.Code != 403 {
		t.Fatalf("non-admin purity = %d, want 403", rw.Code)
	}
}

func TestGateBenchmarkRequiresCapability(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/benchmark", nil, nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "gate_upgrade_required") {
		t.Fatalf("uncapable online benchmark = %d %s, want 409 gate_upgrade_required", w.Code, w.Body.String())
	}
	exists := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(contracts.ResourceKindGateBenchmark), resource.KeyEQ(itoa(gid))).
		ExistX(t.Context())
	if exists {
		t.Fatal("uncapable online benchmark must not write Resource cache")
	}
}

package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/audit"
)

type errKeysKV struct {
	store.KV
	err error
}

func (e errKeysKV) Keys(ctx context.Context, prefix string, limit int) ([]string, error) {
	return nil, e.err
}

func TestAutoOptimizeHTTPAuthAndPermissions(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "ao-user@example.test", "password": "Passw0rd"}, 200)
	user := login(t, s, "ao-user@example.test", "Passw0rd")
	anon := &testClient{t: t, router: s.Router()}

	endpoints := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/v1/admin/auto-optimize/settings", nil},
		{"PUT", "/api/v1/admin/auto-optimize/settings", map[string]any{"mode": "off"}},
		{"GET", "/api/v1/admin/auto-optimize/runs", nil},
		{"POST", "/api/v1/admin/auto-optimize/runs/missing/revoke", nil},
		{"POST", "/api/v1/admin/auto-optimize/circuit/reset", nil},
		{"GET", "/api/v1/admin/auto-optimize/overview", nil},
	}
	for _, ep := range endpoints {
		if w := user.do(ep.method, ep.path, ep.body, nil); w.Code != 403 {
			t.Fatalf("ordinary user %s %s = %d, want 403 (%s)", ep.method, ep.path, w.Code, w.Body.String())
		}
		if w := anon.do(ep.method, ep.path, ep.body, nil); w.Code != 401 {
			t.Fatalf("anonymous %s %s = %d, want 401 (%s)", ep.method, ep.path, w.Code, w.Body.String())
		}
	}
}

func TestAutoOptimizeHTTPSettingsAndRuns(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	got := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/settings", nil, 200)
	rev := got["revision"].(string)
	if got["mode"] != "off" || got["hourly_limit"] != float64(3) || got["target_cooldown_minutes"] != float64(30) ||
		got["circuit_threshold"] != float64(2) || got["min_independent_gates"] != float64(2) || rev == "" {
		t.Fatalf("unexpected default settings response: %v", got)
	}

	// Unknown mode -> 422 auto_optimize_invalid
	errResp := mustJSON(t, admin, "PUT", "/api/v1/admin/auto-optimize/settings", map[string]any{
		"mode": "invalid", "hourly_limit": 3, "target_cooldown_minutes": 30,
		"circuit_threshold": 2, "min_independent_gates": 2, "revision": rev,
	}, 422)
	errObj := errResp["error"].(map[string]any)
	if errObj["code"] != "auto_optimize_invalid" || !strings.Contains(errObj["detail"].(string), "mode") {
		t.Fatalf("unexpected invalid mode error: %v", errResp)
	}

	// Out-of-range -> 422 auto_optimize_invalid
	errResp = mustJSON(t, admin, "PUT", "/api/v1/admin/auto-optimize/settings", map[string]any{
		"mode": "shadow", "hourly_limit": 99, "target_cooldown_minutes": 30,
		"circuit_threshold": 2, "min_independent_gates": 2, "revision": rev,
	}, 422)
	if errResp["error"].(map[string]any)["code"] != "auto_optimize_invalid" {
		t.Fatalf("unexpected range error: %v", errResp)
	}

	// Wrong revision -> 409 auto_optimize_conflict
	errResp = mustJSON(t, admin, "PUT", "/api/v1/admin/auto-optimize/settings", map[string]any{
		"mode": "shadow", "hourly_limit": 4, "target_cooldown_minutes": 30,
		"circuit_threshold": 2, "min_independent_gates": 2, "revision": "wrong",
	}, 409)
	if errResp["error"].(map[string]any)["code"] != "auto_optimize_conflict" {
		t.Fatalf("unexpected conflict error: %v", errResp)
	}

	// Valid PUT -> 200
	saved := mustJSON(t, admin, "PUT", "/api/v1/admin/auto-optimize/settings", map[string]any{
		"mode": "shadow", "hourly_limit": 4, "target_cooldown_minutes": 45,
		"circuit_threshold": 3, "min_independent_gates": 2, "revision": rev,
	}, 200)
	if saved["mode"] != "shadow" || saved["revision"] == rev {
		t.Fatalf("unexpected saved response: %v", saved)
	}

	// Invalid query limit -> 400 invalid_query
	for _, q := range []string{"0", "201", "abc"} {
		resp := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/runs?limit="+q, nil, 400)
		if resp["error"].(map[string]any)["code"] != "invalid_query" {
			t.Fatalf("limit=%s expected invalid_query, got %v", q, resp)
		}
	}

	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "r1", Mode: "shadow", Status: "shadow_recorded", Target: "gate:1", CreatedAt: time.Now().UTC().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "r2", Mode: "auto", Status: "applied", Target: "gate:2", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	runsResp := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/runs?limit=10", nil, 200)
	runs := runsResp["runs"].([]any)
	if len(runs) != 2 || runs[0].(map[string]any)["id"] != "r2" || runs[1].(map[string]any)["id"] != "r1" {
		t.Fatalf("expected newest first [r2, r1], got %v", runs)
	}
}

func TestAutoOptimizeHTTPRevokeAndReset(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 404 not found
	resp := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/no-such-id/revoke", nil, 404)
	if resp["error"].(map[string]any)["code"] != "auto_optimize_run_not_found" {
		t.Fatalf("expected 404 run not found, got %v", resp)
	}

	// 409 not revocable (shadow_recorded)
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "shadow-run", Mode: "shadow", Status: "shadow_recorded", Target: "gate:1", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	resp = mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/shadow-run/revoke", nil, 409)
	if resp["error"].(map[string]any)["code"] != "auto_optimize_not_revocable" {
		t.Fatalf("expected 409 not revocable, got %v", resp)
	}

	// 422 empty inverse
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "no-inv", Mode: "auto", Status: "applied", Target: "gate:1", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	resp = mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/no-inv/revoke", nil, 422)
	errObj := resp["error"].(map[string]any)
	if errObj["code"] != "auto_optimize_revoke_failed" || errObj["detail"] != "这条记录没有撤销步骤" {
		t.Fatalf("expected 422 missing inverse, got %v", resp)
	}

	// Success case
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "ok-inv", Mode: "auto", Status: "applied", Target: "gate:1", CreatedAt: now,
		Inverse: []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
		return nil
	}
	resp = mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/ok-inv/revoke", nil, 200)
	if resp["status"] != "revoked" || resp["revoked_at"] == nil || resp["revoked_by"] == float64(0) {
		t.Fatalf("unexpected revoked response: %v", resp)
	}
	if n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke")).Count(ctx); err != nil || n != 1 {
		t.Fatalf("expected 1 revoke audit, got %d err=%v", n, err)
	}

	// Failure case
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "fail-inv", Mode: "auto", Status: "applied", Target: "gate:1", CreatedAt: now,
		Inverse: []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
		return errors.New("节点离线导致撤销失败")
	}
	resp = mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/fail-inv/revoke", nil, 422)
	if resp["error"].(map[string]any)["code"] != "auto_optimize_revoke_failed" {
		t.Fatalf("expected 422 revoke failed, got %v", resp)
	}
	loaded, err := s.loadAutoOptimizeRun(ctx, "fail-inv")
	if err != nil || loaded.Status != "revoke_failed" || loaded.Reason != "节点离线导致撤销失败" {
		t.Fatalf("unexpected failed run state: %+v err=%v", loaded, err)
	}

	// Circuit reset
	if err := s.saveAutoOptimizeCircuit(ctx, autoOptimizeCircuitState{Open: true, ConsecutiveFailures: 2, Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	reset := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/circuit/reset", nil, 200)
	if reset["open"] != false || reset["consecutive_failures"] != float64(0) {
		t.Fatalf("unexpected reset response: %v", reset)
	}
}

func TestAutoOptimizeHTTPOverview(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	for i := range 6 {
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: fmt.Sprintf("sh-%d", i), Mode: "shadow", Status: "shadow_recorded", Target: "gate:1",
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
			ID: fmt.Sprintf("ex-%d", i), Mode: "auto", Status: "applied", Target: "gate:2",
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "old-ex", Mode: "auto", Status: "rolled_back", Target: "gate:3",
		CreatedAt: now.Add(-25 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	// Pools error degrades to null + non-empty pools_error; HTTP 200.
	s.hooks.autoOptimizePoolCounts = func(ctx context.Context, now time.Time, minIndependent int) ([]poolGroupCount, error) {
		return nil, errors.New("池统计不可用")
	}
	origKV := s.Store.KV
	s.Store.KV = errKeysKV{KV: origKV, err: errors.New("kv down")}
	t.Cleanup(func() { s.Store.KV = origKV })

	w := admin.do("GET", "/api/v1/admin/auto-optimize/overview", nil, nil)
	if w.Code != 200 {
		t.Fatalf("overview status = %d: %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["pools"] != nil || body["pools_error"] != "池统计不可用" {
		t.Fatalf("unexpected pools error handling: %v", body)
	}
	if body["pending_drafts"] != nil {
		t.Fatalf("expected pending_drafts=null on error, got %#v", body["pending_drafts"])
	}
	runsMap := body["runs"].(map[string]any)
	if len(runsMap["shadow"].([]any)) != 5 || len(runsMap["executed"].([]any)) != 5 {
		t.Fatalf("expected 5 shadow and 5 executed runs, got %v", runsMap)
	}
	counts := body["counts_24h"].(map[string]any)
	if counts["shadow"] != float64(6) || counts["applied"] != float64(6) || counts["rolled_back"] != float64(0) {
		t.Fatalf("unexpected counts_24h: %v", counts)
	}
}

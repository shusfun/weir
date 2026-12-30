package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestAutoOptimizeAlertsConditions(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Closed circuit outputs an empty-severity circuit_open condition for recovery tracking.
	conds, err := s.autoOptimizeAlertConditions(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(conds) != 1 || conds[0].Kind != alertAutoOptimizeCircuitOpen || conds[0].Severity != "" {
		t.Fatalf("expected single silent circuit_open condition, got %+v", conds)
	}

	// Open circuit + recent rollback_failed + recent rolled_back + old rolled_back + shadow run.
	if err := s.saveAutoOptimizeCircuit(ctx, autoOptimizeCircuitState{
		Open:     true,
		OpenedAt: &now,
		Reason:   "连续 2 次回退",
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []autoOptimizeRun{
		{ID: "rbf-1", Mode: "auto", Status: "rollback_failed", Reason: "回退命令失败", CreatedAt: now.Add(-10 * time.Minute)},
		{ID: "rb-1", Mode: "auto", Status: "rolled_back", Reason: "延迟劣化", CreatedAt: now.Add(-20 * time.Minute)},
		{ID: "rb-old", Mode: "auto", Status: "rolled_back", Reason: "过期记录", CreatedAt: now.Add(-25 * time.Hour)},
		{ID: "sh-1", Mode: "shadow", Status: "rolled_back", Reason: "影子忽略", CreatedAt: now.Add(-5 * time.Minute)},
	} {
		if err := s.saveAutoOptimizeRun(ctx, &r); err != nil {
			t.Fatal(err)
		}
	}

	conds, err = s.autoOptimizeAlertConditions(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]alertCondition{}
	for _, c := range conds {
		byKind[c.Kind] = c
	}
	if c, ok := byKind[alertAutoOptimizeCircuitOpen]; !ok || c.Severity != "warning" || c.Href != "/ops/observe?tab=judge#auto-optimize" {
		t.Fatalf("unexpected circuit_open alert: %+v", c)
	}
	if c, ok := byKind[alertAutoOptimizeRollbackFailed]; !ok || c.Severity != "critical" {
		t.Fatalf("unexpected rollback_failed alert: %+v", c)
	}
	if c, ok := byKind[alertAutoOptimizeRolledBack]; !ok || c.Severity != "warning" {
		t.Fatalf("unexpected rolled_back alert: %+v", c)
	}
	if len(conds) != 3 {
		t.Fatalf("expected 3 conditions (old/shadow excluded), got %d: %+v", len(conds), conds)
	}

	// Verify alertRegistry and GET /api/v1/admin/alerts include circuit_open.
	for _, kind := range []string{alertAutoOptimizeCircuitOpen, alertAutoOptimizeRollbackFailed, alertAutoOptimizeRolledBack} {
		if !slices.Contains(alertRegistry, kind) {
			t.Fatalf("alertRegistry missing %s", kind)
		}
	}
	items := mustJSON(t, admin, "GET", "/api/v1/admin/alerts", nil, 200)["items"].([]any)
	foundCircuit := false
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["kind"] == alertAutoOptimizeCircuitOpen {
			foundCircuit = true
		}
	}
	if !foundCircuit {
		t.Fatalf("GET /api/v1/admin/alerts missing circuit_open: %v", items)
	}
}

func TestAutoOptimizeAlertPushDedup(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	var mu sync.Mutex
	var messages []string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		messages = append(messages, req.Text)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled": true, "bot_token": "fixture", "chat_id": "7", "api_base": sink.URL,
	}, 200)

	run := &autoOptimizeRun{
		ID:        "dedup-run-1",
		Mode:      "auto",
		Status:    "rolled_back",
		Target:    "gate:1",
		Reason:    "复测未改善",
		CreatedAt: now,
	}
	if err := s.recordAutoOptimizeOutcome(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := s.recordAutoOptimizeOutcome(ctx, run); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	got := len(messages)
	mu.Unlock()
	if got != 1 {
		t.Fatalf("expected exactly 1 pushed alert for duplicate run ID, got %d: %q", got, messages)
	}
}

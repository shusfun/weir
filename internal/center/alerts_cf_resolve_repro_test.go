package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAlertCFEdgeGateResolveEmitsRecovery(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	var mu sync.Mutex
	var messages []string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if json.NewDecoder(r.Body).Decode(&body) == nil {
			mu.Lock()
			messages = append(messages, body.Text)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled": true, "bot_token": "fixture", "chat_id": "7", "api_base": sink.URL,
	}, 200)

	t0 := time.Now().UTC()
	s.cfEdge.mu.Lock()
	s.cfEdge.gateResolveFailures = []gateResolveFailure{
		{GateID: 1, Name: "vps-a", Host: "a.example.test", Err: "dns timeout"},
	}
	s.cfEdge.gateResolveFailedAt = t0
	s.cfEdge.mu.Unlock()

	if err := s.CheckAlerts(ctx, t0); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	warnCount := 0
	for _, m := range messages {
		if strings.Contains(m, "VPS 域名解析") && strings.Contains(m, "a.example.test: dns timeout") {
			warnCount++
		}
	}
	mu.Unlock()
	if warnCount != 1 {
		t.Fatalf("expected 1 warning alert for gate resolve failure, got %q", messages)
	}

	// Clear failures: CheckAlerts must emit a recovery condition and send recovery notification.
	s.cfEdge.mu.Lock()
	s.cfEdge.gateResolveFailures = nil
	s.cfEdge.gateResolveFailedAt = time.Time{}
	s.cfEdge.mu.Unlock()

	if err := s.CheckAlerts(ctx, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	recoveredCount := 0
	for _, m := range messages {
		if strings.Contains(m, "VPS 域名解析") && strings.Contains(m, "已恢复") {
			recoveredCount++
		}
	}
	mu.Unlock()
	if recoveredCount != 1 {
		t.Fatalf("expected 1 recovery notification after gate resolve recovers, got %q", messages)
	}
}

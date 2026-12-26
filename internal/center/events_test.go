package center

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestConsoleEventsNudgeScopeAndTelemetryIsolation(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	defer s.StopStreams()
	s.events.publish("pairing", "admin-only", "admin", 0)
	s.events.publish("job", "mine", "user", 44)
	adminFrames := consoleEventFrames(t, s, true, 44)
	if !strings.Contains(adminFrames, "admin-only") || !strings.Contains(adminFrames, "mine") {
		t.Fatalf("admin did not receive both scopes: %s", adminFrames)
	}
	userFrames := consoleEventFrames(t, s, false, 44)
	if strings.Contains(userFrames, "admin-only") || !strings.Contains(userFrames, "mine") {
		t.Fatalf("user scope filter failed: %s", userFrames)
	}
	for i := 0; i < 200; i++ {
		s.events.publishTelemetry(gateTelemetry{GateID: i + 1})
	}
	if s.events.seq != 2 {
		t.Fatalf("telemetry advanced nudge sequence to %d", s.events.seq)
	}
	delta, deltaSeq := s.events.telemetrySince(199)
	if deltaSeq != 200 || len(delta) != 1 || delta[0].GateID != 200 {
		t.Fatalf("telemetry delta was not incremental: seq=%d items=%v", deltaSeq, delta)
	}
	adminTelemetry := consoleEventFramesFor(s, true, 44, 2150*time.Millisecond)
	userTelemetry := consoleEventFramesFor(s, false, 44, 2150*time.Millisecond)
	if !strings.Contains(adminTelemetry, "event: telemetry") || strings.Contains(userTelemetry, "event: telemetry") {
		t.Fatalf("telemetry scope mismatch, admin=%s user=%s", adminTelemetry, userTelemetry)
	}
	if s.events.seq != 2 {
		t.Fatalf("telemetry advanced nudge sequence after tick to %d", s.events.seq)
	}
	if _, seq := s.events.telemetrySince(0); seq != 200 {
		t.Fatalf("telemetry sequence mismatch: %d", seq)
	}
}

func TestConsoleEventsTelemetryDoesNotWakeNudgeWaiters(t *testing.T) {
	parallelTest(t)
	hub := eventHub{}
	wait := hub.wait()
	for i := 0; i < 100; i++ {
		hub.publishTelemetry(gateTelemetry{GateID: i})
	}
	select {
	case <-wait:
		t.Fatal("telemetry woke nudge stream")
	default:
	}
	if _, seq, complete := hub.since(0); !complete || seq != 0 {
		t.Fatalf("telemetry affected nudge state: seq=%d complete=%v", seq, complete)
	}
}

func TestConsoleEventsMarkTelemetryOffline(t *testing.T) {
	parallelTest(t)
	hub := eventHub{}
	seen := time.Now().Add(-2 * time.Minute).UTC()
	hub.publishTelemetry(gateTelemetry{GateID: 7, Online: true, LastSeenAt: seen})
	off, changed := hub.markTelemetryOffline(7, seen)
	if !changed || off.GateID != 7 || off.Online {
		t.Fatalf("expected offline transition, changed=%v off=%+v", changed, off)
	}
	items, seq := hub.telemetrySince(0)
	if seq != 2 || len(items) != 1 || items[0].GateID != 7 || items[0].Online {
		t.Fatalf("unexpected telemetry cache after offline transition: seq=%d items=%+v", seq, items)
	}
	if _, changed = hub.markTelemetryOffline(7, seen); changed {
		t.Fatal("repeated offline mark should be a no-op")
	}
	if _, changed = hub.markTelemetryOffline(999, seen); changed {
		t.Fatal("unknown gate offline mark should be a no-op")
	}
}

func TestConsoleEventsSQLiteNotificationBroadcast(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	defer s.StopStreams()
	events, unsubscribe := s.Store.Notifications.SubscribeConsoleEvents()
	defer unsubscribe()
	payload := []byte(`{"kind":"nudge","origin_boot":"remote"}`)
	if err := s.Store.Notifications.PublishConsoleEvent(t.Context(), payload); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-events:
		if string(got) != string(payload) {
			t.Fatalf("broadcast payload changed: %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("SQLite in-memory notification was not delivered")
	}
}

func consoleEventFrames(t *testing.T, s *Server, admin bool, uid int) string {
	return consoleEventFramesFor(s, admin, uid, 10*time.Millisecond)
}

func consoleEventFramesFor(s *Server, admin bool, uid int, duration time.Duration) string {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequest("GET", "/api/v1/me/events", nil).WithContext(ctx)
	ginContext.Request.Header.Set("Last-Event-ID", s.events.bootID()+".0.0")
	ginContext.Set("user_id", uid)
	if admin {
		ginContext.Set("role", "admin")
	} else {
		ginContext.Set("role", "user")
	}
	go func() { time.Sleep(duration); cancel() }()
	s.consoleEvents(ginContext)
	return recorder.Body.String()
}

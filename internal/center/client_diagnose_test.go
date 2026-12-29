package center

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/clientproto"
)

func TestClientDiagnoseLifecycleAndSecurity(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "diag-alice@example.test", "Passw0rd1!")
	bob, _, bobLinkID := createTestUserWithLink(t, s, admin, "diag-bob@example.test", "Passw0rd2!")

	aliceDev, alicePriv := pairTestClientDevice(t, alice, aliceLinkID, "Alice Mac", "macos")
	bobDev, _ := pairTestClientDevice(t, bob, bobLinkID, "Bob Phone", "ios")

	ctx := context.Background()

	// No diagnose record -> nil view and nil event.
	if v, err := s.clientDiagnoseView(ctx, aliceDev, now); err != nil || v != nil {
		t.Fatalf("empty clientDiagnoseView = %v err=%v", v, err)
	}
	if ev, err := s.takeDiagnoseEvent(ctx, aliceDev); err != nil || ev != nil {
		t.Fatalf("empty takeDiagnoseEvent = %v err=%v", ev, err)
	}

	// Disallowed actions -> 400 diagnose_not_allowed.
	for _, action := range []string{"shell", "exec", ""} {
		w := alice.do("POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", aliceDev), map[string]any{"action": action}, nil)
		if w.Code != 400 || errorCodeOf(t, w) != "diagnose_not_allowed" {
			t.Fatalf("action %q = %d %s", action, w.Code, w.Body.String())
		}
	}

	// speedtest_line without line -> 400 diagnose_not_allowed.
	if w := alice.do("POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", aliceDev), map[string]any{"action": "speedtest_line"}, nil); w.Code != 400 || errorCodeOf(t, w) != "diagnose_not_allowed" {
		t.Fatalf("speedtest_line missing line = %d %s", w.Code, w.Body.String())
	}

	// Regular user cannot diagnose another user's device -> 404.
	if w := alice.do("POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", bobDev), map[string]any{"action": "refetch_config"}, nil); w.Code != 404 || errorCodeOf(t, w) != "client_device_not_found" {
		t.Fatalf("alice diagnose bob device = %d %s", w.Code, w.Body.String())
	}

	// Valid diagnose request -> 202 and audit logged.
	created := mustJSON(t, alice, "POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", aliceDev), map[string]any{
		"action": "speedtest_line",
		"line":   "HK-01",
	}, 202)
	diagID := created["id"].(string)
	if diagID == "" {
		t.Fatal("empty diagnose id")
	}
	if n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("client.device.diagnose")).Count(ctx); err != nil || n != 1 {
		t.Fatalf("diagnose audit count = %d err=%v", n, err)
	}

	// First takeDiagnoseEvent returns the event; second returns nil.
	ev, err := s.takeDiagnoseEvent(ctx, aliceDev)
	if err != nil || ev == nil {
		t.Fatalf("first takeDiagnoseEvent = %v err=%v", ev, err)
	}
	if ev.Kind != clientproto.PushDiagnose || ev.Diagnose == nil || ev.Diagnose.ID != diagID || ev.Diagnose.Action != "speedtest_line" || ev.Diagnose.Line != "HK-01" {
		t.Fatalf("unexpected diagnose push event: %+v", ev)
	}
	if ev2, err := s.takeDiagnoseEvent(ctx, aliceDev); err != nil || ev2 != nil {
		t.Fatalf("second takeDiagnoseEvent = %v err=%v", ev2, err)
	}

	// Before expiry, view status is pending.
	rawView, err := s.clientDiagnoseView(ctx, aliceDev, now.Add(5*time.Minute))
	if err != nil || rawView == nil {
		t.Fatalf("pending view = %v err=%v", rawView, err)
	}
	view := rawView.(*clientDiagnoseView)
	if view.Status != "pending" || view.Result != nil || view.ID != diagID {
		t.Fatalf("unexpected pending view: %+v", view)
	}

	// After 10 minutes without response, view status becomes expired (computed at read time).
	rawExp, err := s.clientDiagnoseView(ctx, aliceDev, now.Add(10*time.Minute+time.Second))
	if err != nil || rawExp == nil {
		t.Fatalf("expired view = %v err=%v", rawExp, err)
	}
	if expView := rawExp.(*clientDiagnoseView); expView.Status != "expired" {
		t.Fatalf("expired view status = %q, want expired", expView.Status)
	}

	// Mismatched ID -> 404 diagnose_not_found.
	lat := int64(88)
	wrongRes := clientproto.DiagnoseResult{
		ID:        "wrong-id",
		Action:    "speedtest_line",
		OK:        true,
		LatencyMs: &lat,
	}
	if w := sendSignedJSON(t, alice, "POST", "/api/v1/client/diagnose-result", wrongRes, aliceDev, now.Unix(), "diag_wrong_id_0001", "", alicePriv); w.Code != 404 || errorCodeOf(t, w) != "diagnose_not_found" {
		t.Fatalf("wrong diagnose id = %d %s", w.Code, w.Body.String())
	}

	// Unknown field in diagnose result -> 400 diagnose_result_invalid.
	badRes := map[string]any{
		"id":     diagID,
		"action": "speedtest_line",
		"ok":     true,
		"stdout": "secret",
	}
	if w := sendSignedJSON(t, alice, "POST", "/api/v1/client/diagnose-result", badRes, aliceDev, now.Unix(), "diag_bad_field_001", "", alicePriv); w.Code != 400 || errorCodeOf(t, w) != "diagnose_result_invalid" {
		t.Fatalf("unknown field diagnose result = %d %s", w.Code, w.Body.String())
	}

	// Valid diagnose result -> 204 and view status becomes done.
	goodRes := clientproto.DiagnoseResult{
		ID:        diagID,
		Action:    "speedtest_line",
		OK:        true,
		LatencyMs: &lat,
	}
	if w := sendSignedJSON(t, alice, "POST", "/api/v1/client/diagnose-result", goodRes, aliceDev, now.Unix(), "diag_good_res_0001", "", alicePriv); w.Code != 204 {
		t.Fatalf("valid diagnose result = %d %s", w.Code, w.Body.String())
	}
	rawDone, err := s.clientDiagnoseView(ctx, aliceDev, now.Add(15*time.Minute))
	if err != nil || rawDone == nil {
		t.Fatalf("done view = %v err=%v", rawDone, err)
	}
	doneView := rawDone.(*clientDiagnoseView)
	if doneView.Status != "done" || doneView.Result == nil || doneView.Result.LatencyMs == nil || *doneView.Result.LatencyMs != 88 {
		t.Fatalf("unexpected done view: %+v", doneView)
	}

	// Admin can diagnose user's device; revoked device returns 409 client_device_revoked.
	mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", bobDev), map[string]any{"action": "report_errors"}, 202)
	mustJSON(t, bob, "DELETE", fmt.Sprintf("/api/v1/me/client-devices/%d", bobDev), nil, 200)
	if w := bob.do("POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", bobDev), map[string]any{"action": "report_errors"}, nil); w.Code != 409 || errorCodeOf(t, w) != "client_device_revoked" {
		t.Fatalf("revoked device diagnose = %d %s", w.Code, w.Body.String())
	}
}

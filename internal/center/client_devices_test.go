package center

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
)

func TestClientDevicesOwnershipVisibilityAndBehind(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "dev-alice@example.test", "Passw0rd1!")
	bob, bobID, bobLinkID := createTestUserWithLink(t, s, admin, "dev-bob@example.test", "Passw0rd2!")

	pairFor := func(tc *testClient, linkID int, name, platform string) int {
		t.Helper()
		issued := mustJSON(t, tc, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": linkID}, 201)
		_, priv, pubB64 := newTestDeviceKey(t)
		payload := signPairPayload(issued["code"].(string), pubB64, name, platform, priv)
		res := mustJSON(t, tc, "POST", "/api/v1/client/pair", payload, 201)
		return int(res["device_id"].(float64))
	}

	aliceDevID := pairFor(alice, aliceLinkID, "Alice Mac", "macos")
	bobDevID := pairFor(bob, bobLinkID, "Bob Phone", "ios")

	// Regular user A cannot see B's device in list (even when passing ?all=1 or ?user=B).
	listA := mustJSON(t, alice, "GET", fmt.Sprintf("/api/v1/me/client-devices?all=1&user=%d", bobID), nil, 200)
	devsA := listA["devices"].([]any)
	if len(devsA) != 1 {
		t.Fatalf("alice list len = %d, want 1 (%v)", len(devsA), devsA)
	}
	itemA := devsA[0].(map[string]any)
	if int(itemA["id"].(float64)) != aliceDevID {
		t.Fatalf("alice saw unexpected device %v", itemA)
	}
	if _, exists := itemA["user_id"]; exists {
		t.Fatalf("regular user response must not include user_id: %v", itemA)
	}
	if _, exists := itemA["user_name"]; exists {
		t.Fatalf("regular user response must not include user_name: %v", itemA)
	}

	// Regular user A gets 404 for B's detail and revoke.
	if w := alice.do("GET", fmt.Sprintf("/api/v1/me/client-devices/%d", bobDevID), nil, nil); w.Code != 404 || errorCodeOf(t, w) != "client_device_not_found" {
		t.Fatalf("alice get bob device = %d %s", w.Code, w.Body.String())
	}
	if w := alice.do("DELETE", fmt.Sprintf("/api/v1/me/client-devices/%d", bobDevID), nil, nil); w.Code != 404 || errorCodeOf(t, w) != "client_device_not_found" {
		t.Fatalf("alice revoke bob device = %d %s", w.Code, w.Body.String())
	}

	// Admin ?all=1 sees both devices with user_id and user_name.
	listAll := mustJSON(t, admin, "GET", "/api/v1/me/client-devices?all=1", nil, 200)
	devsAll := listAll["devices"].([]any)
	if len(devsAll) != 2 {
		t.Fatalf("admin all list len = %d, want 2", len(devsAll))
	}
	for _, raw := range devsAll {
		item := raw.(map[string]any)
		if item["user_id"] == nil || item["user_name"] == nil || item["user_name"] == "" {
			t.Fatalf("admin view missing user_id/user_name: %v", item)
		}
	}

	// Admin ?user=<aliceID> filters to Alice only.
	listFilter := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/me/client-devices?user=%d", aliceID), nil, 200)
	if devs := listFilter["devices"].([]any); len(devs) != 1 || int(devs[0].(map[string]any)["id"].(float64)) != aliceDevID {
		t.Fatalf("admin filtered list = %v", devs)
	}

	// Check object resolution for client_device.
	ref, ok, err := s.resolveObject(context.Background(), "client_device", fmt.Sprintf("%d", aliceDevID))
	if err != nil || !ok || ref.Name != "Alice Mac" || ref.Owner != aliceID {
		t.Fatalf("resolveObject client_device = %+v ok=%v err=%v", ref, ok, err)
	}

	// Verify behind three states: null, false, true.
	detail := mustJSON(t, alice, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", aliceDevID), nil, 200)
	if _, hasDiag := detail["diagnose"]; !hasDiag || detail["diagnose"] != nil {
		t.Fatalf("detail diagnose = %v, want explicit null", detail["diagnose"])
	}
	push := detail["push"].(map[string]any)
	if push["behind"] != nil {
		t.Fatalf("behind with empty digests = %v, want nil", push["behind"])
	}

	if _, err := s.Store.Ent.ClientDevice.UpdateOneID(aliceDevID).
		SetCenterDigest("aaa").SetDeliveredDigest("aaa").Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	detail = mustJSON(t, alice, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", aliceDevID), nil, 200)
	if got := detail["push"].(map[string]any)["behind"]; got != false {
		t.Fatalf("behind with equal digests = %v, want false", got)
	}

	if _, err := s.Store.Ent.ClientDevice.UpdateOneID(aliceDevID).
		SetCenterDigest("bbb").SetDeliveredDigest("aaa").Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	detail = mustJSON(t, alice, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", aliceDevID), nil, 200)
	if got := detail["push"].(map[string]any)["behind"]; got != true {
		t.Fatalf("behind with different digests = %v, want true", got)
	}

	// Revoke is idempotent and audits once.
	mustJSON(t, alice, "DELETE", fmt.Sprintf("/api/v1/me/client-devices/%d", aliceDevID), nil, 200)
	mustJSON(t, alice, "DELETE", fmt.Sprintf("/api/v1/me/client-devices/%d", aliceDevID), nil, 200)
	if n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("client.device.revoke")).Count(context.Background()); err != nil || n != 1 {
		t.Fatalf("revoke audit count = %d err=%v", n, err)
	}
}

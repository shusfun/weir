package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/clientlinestat"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/clientproto"
	"github.com/shusfun/weir/packages/contracts"
)

func seedFixedCenterOrigin(t *testing.T, s *Server, origin string) {
	t.Helper()
	ctx := t.Context()
	s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(originSettingKey)).ExecX(ctx)
	s.Store.Ent.Setting.Create().
		SetKey(originSettingKey).
		SetValue(map[string]any{"origin": origin}).
		SaveX(ctx)
	s.origin.Lock()
	s.origin.value, s.origin.loaded = origin, true
	s.origin.Unlock()
}

func TestClientFixTelemetryLimiterPerServer(t *testing.T) {
	parallelTest(t)
	now := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)

	s1, admin1 := newInstalledServer(t)
	s1.client.now = func() time.Time { return now }
	alice1, _, link1 := createTestUserWithLink(t, s1, admin1, "fix-tel-1@example.test", "Passw0rd1!")

	s2, admin2 := newInstalledServer(t)
	s2.client.now = func() time.Time { return now }
	alice2, _, link2 := createTestUserWithLink(t, s2, admin2, "fix-tel-2@example.test", "Passw0rd1!")

	// Reuse the exact same keypair across two independent servers to prove
	// rate limiting is scoped per Server instead of a shared package-level map.
	_, priv, pubB64 := newTestDeviceKey(t)
	pairSameKey := func(tc *testClient, linkID int, name string) int {
		t.Helper()
		issued := mustJSON(t, tc, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": linkID}, 201)
		payload := signPairPayload(issued["code"].(string), pubB64, name, "macos", priv)
		res := mustJSON(t, tc, "POST", "/api/v1/client/pair", payload, 201)
		return int(res["device_id"].(float64))
	}

	devID1 := pairSameKey(alice1, link1, "S1 Device")
	devID2 := pairSameKey(alice2, link2, "S2 Device")
	if devID1 != devID2 {
		t.Fatalf("expected matching device IDs across fresh servers, got %d and %d", devID1, devID2)
	}

	tel := clientproto.Telemetry{
		WindowStart: now.Add(-5 * time.Minute),
		WindowEnd:   now,
		Lines: []clientproto.LineStat{
			{
				Line:      "HK-01",
				Attempts:  5,
				Successes: 5,
				Drops:     0,
				LatencyMs: []int64{5, 0, 0, 0, 0, 0, 0, 0},
			},
		},
	}

	w1 := sendSignedJSON(t, alice1, "POST", "/api/v1/client/telemetry", tel, devID1, now.Unix(), "fix_tel_s1_first_01", "", priv)
	if w1.Code != 204 {
		t.Fatalf("server1 first telemetry = %d %s", w1.Code, w1.Body.String())
	}
	w2 := sendSignedJSON(t, alice2, "POST", "/api/v1/client/telemetry", tel, devID2, now.Unix(), "fix_tel_s2_first_01", "", priv)
	if w2.Code != 204 {
		t.Fatalf("server2 first telemetry = %d %s, want 204 (isolated per Server)", w2.Code, w2.Body.String())
	}
	w1Dup := sendSignedJSON(t, alice1, "POST", "/api/v1/client/telemetry", tel, devID1, now.Unix(), "fix_tel_s1_second_1", "", priv)
	if w1Dup.Code != 429 || errorCodeOf(t, w1Dup) != "telemetry_rate_limited" {
		t.Fatalf("server1 duplicate telemetry = %d %s, want 429 telemetry_rate_limited", w1Dup.Code, w1Dup.Body.String())
	}
}

func TestClientFixPushRevertLoop(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }
	seedFixedCenterOrigin(t, s, "https://panel.example.test")
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.40").ExecX(ctx)

	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "RevertNode1",
	}, 200)["id"].(float64))
	n2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true, "name": "RevertNode2",
	}, 200)["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "fix-revert@example.test", "Passw0rd1!")
	allFalse := false
	idsX := []int{n1}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &idsX}, false); err != nil {
		t.Fatal(err)
	}

	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice Revert", "macos")
	w, first := fc.hello(clientproto.FormatMihomo, "")
	if w.Code != 200 || !first.Changed || first.Config == nil {
		t.Fatalf("initial hello = %d %s", w.Code, w.Body.String())
	}
	digestX := first.Config.Digest

	if !s.client.acquirePoll(aliceID, int(fc.id)) {
		t.Fatal("acquirePoll failed")
	}
	defer s.client.releasePoll(aliceID, int(fc.id))

	// Change grant to produce digest Y and sweep -> sets pushed_digest = Y.
	idsY := []int{n1, n2}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &idsY}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.clientSweepOnce(ctx, now); err != nil {
		t.Fatalf("sweep Y err: %v", err)
	}
	afterY := s.Store.Ent.ClientDevice.GetX(ctx, int(fc.id))
	if afterY.PushedDigest == "" || afterY.PushedDigest == digestX {
		t.Fatalf("expected pushed_digest Y != X, got %q", afterY.PushedDigest)
	}

	// Revert grant back to digest X and sweep again.
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &idsX}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.clientSweepOnce(ctx, now); err != nil {
		t.Fatalf("sweep revert X err: %v", err)
	}

	// Hello(X) returns Changed=false (no DB write).
	w, unchanged := fc.hello(clientproto.FormatMihomo, digestX)
	if w.Code != 200 || unchanged.Changed {
		t.Fatalf("revert hello = %d %s", w.Code, w.Body.String())
	}

	// Long poll with 200ms timeout must NOT immediately return stale config_changed Y.
	s.client.mu.Lock()
	s.client.pollTimeout = 200 * time.Millisecond
	s.client.mu.Unlock()

	pollCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	wEv, reply := fc.events(pollCtx)
	elapsed := time.Since(start)
	if wEv.Code != 200 {
		t.Fatalf("events status = %d %s", wEv.Code, wEv.Body.String())
	}
	if len(reply.Events) != 0 {
		t.Fatalf("expected empty events after revert, got %+v in %v", reply.Events, elapsed)
	}
	if elapsed < 150*time.Millisecond {
		t.Fatalf("events returned too early (%v), expected long-poll timeout", elapsed)
	}
}

func TestClientFixOrphanDevice(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "fix-orphan-a@example.test", "Passw0rd1!")
	bob, bobID, bobLinkID := createTestUserWithLink(t, s, admin, "fix-orphan-b@example.test", "Passw0rd2!")

	fcAlice := newFakeClient(t, s, admin.router)
	aliceDevID := int(fcAlice.pair(alice, aliceLinkID, "Alice Orphan", "macos"))
	fcBob := newFakeClient(t, s, admin.router)
	bobDevID := int(fcBob.pair(bob, bobLinkID, "Bob Alive", "ios"))

	addStat := func(devID, userID int, line string) {
		t.Helper()
		s.Store.Ent.ClientLineStat.Create().
			SetDeviceID(devID).
			SetUserID(userID).
			SetBucketAt(now.Truncate(time.Hour)).
			SetLine(line).
			SetAttempts(1).
			SetSuccesses(1).
			SetDrops(0).
			SetLatencyHist([]int64{1, 0, 0, 0, 0, 0, 0, 0}).
			SaveX(ctx)
	}
	addStat(aliceDevID, aliceID, "HK-01")
	addStat(bobDevID, bobID, "SG-01")

	if err := s.Store.Ent.Link.DeleteOneID(aliceLinkID).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	w, _ := fcAlice.hello(clientproto.FormatMihomo, "")
	if w.Code != 401 || errorCodeOf(t, w) != "client_device_revoked" {
		t.Fatalf("deleted link hello = %d %s, want 401 client_device_revoked", w.Code, w.Body.String())
	}

	if err := s.pruneClientLineStats(ctx, now, contracts.RetentionPolicy{HourlyDays: 30}); err != nil {
		t.Fatalf("pruneClientLineStats: %v", err)
	}

	if exists, err := s.Store.Ent.ClientDevice.Query().All(ctx); err != nil {
		t.Fatal(err)
	} else if len(exists) != 1 || exists[0].ID != bobDevID {
		t.Fatalf("devices after prune = %+v, want only bob device %d", exists, bobDevID)
	}
	stats, err := s.Store.Ent.ClientLineStat.Query().Order(clientlinestat.ByDeviceID()).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].DeviceID != bobDevID {
		t.Fatalf("stats after prune = %+v, want only bob device %d", stats, bobDevID)
	}
}

func TestClientFixDiagnoseConcurrentTake(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "fix-diag-race@example.test", "Passw0rd1!")
	devID, _ := pairTestClientDevice(t, alice, aliceLinkID, "Race Mac", "macos")

	const goroutines = 8
	const rounds = 20
	for round := 0; round < rounds; round++ {
		rec := clientDiagnoseRecord{
			ID:          fmt.Sprintf("diag-race-%02d", round),
			Action:      "refetch_config",
			RequestedAt: now,
			Status:      "pending",
			Delivered:   false,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Store.KV.Set(ctx, clientDiagKey(devID), string(raw), clientDiagTTL); err != nil {
			t.Fatal(err)
		}

		start := make(chan struct{})
		type result struct {
			ev  *clientproto.PushEvent
			err error
		}
		resCh := make(chan result, goroutines)
		var wg sync.WaitGroup
		wg.Add(goroutines)
		for i := 0; i < goroutines; i++ {
			go func() {
				defer wg.Done()
				<-start
				ev, err := s.takeDiagnoseEvent(ctx, devID)
				resCh <- result{ev: ev, err: err}
			}()
		}
		close(start)
		wg.Wait()
		close(resCh)

		delivered := 0
		for r := range resCh {
			if r.err != nil {
				t.Fatalf("round %d takeDiagnoseEvent err: %v", round, r.err)
			}
			if r.ev != nil {
				delivered++
			}
		}
		if delivered != 1 {
			t.Fatalf("round %d delivered count = %d, want 1", round, delivered)
		}
	}
}

func TestClientFixMissingCenterOrigin(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.50").ExecX(ctx)
	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "OriginNode",
	}, 200)["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "fix-origin@example.test", "Passw0rd1!")
	allFalse := false
	ids := []int{n1}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}

	// Ensure center-origin is cleared and cache is cold.
	s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(originSettingKey)).ExecX(ctx)
	s.origin.Lock()
	s.origin.value, s.origin.loaded = "", false
	s.origin.Unlock()

	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice NoOrigin", "macos")
	w, _ := fc.hello(clientproto.FormatMihomo, "")
	if w.Code != 503 || errorCodeOf(t, w) != "settings_unavailable" {
		t.Fatalf("missing center-origin hello = %d %s, want 503 settings_unavailable", w.Code, w.Body.String())
	}
	body := decode(t, w)
	if _, hasConfig := body["config"]; hasConfig {
		t.Fatalf("error response must not include config: %s", w.Body.String())
	}

	s.Store.Ent.ClientDevice.UpdateOneID(int(fc.id)).SetFormat(clientproto.FormatMihomo).ExecX(ctx)
	if !s.client.acquirePoll(aliceID, int(fc.id)) {
		t.Fatal("acquirePoll failed")
	}
	defer s.client.releasePoll(aliceID, int(fc.id))
	err := s.clientSweepOnce(ctx, now)
	if !errors.Is(err, errClientSettingsUnavailable) {
		t.Fatalf("sweep with missing center-origin err = %v, want errClientSettingsUnavailable", err)
	}
}

func TestClientFixDeviceDetailDiagnoseView(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "fix-detail-diag@example.test", "Passw0rd1!")
	devID, priv := pairTestClientDevice(t, alice, aliceLinkID, "Alice Detail", "macos")

	// No diagnose record -> raw JSON must contain explicit "diagnose":null.
	w := alice.do("GET", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, nil)
	if w.Code != 200 {
		t.Fatalf("detail without diag = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"diagnose":null`) {
		t.Fatalf("expected raw JSON \"diagnose\":null, got %s", w.Body.String())
	}

	// Create diagnose -> detail shows diagnose.status == "pending".
	created := mustJSON(t, alice, "POST", fmt.Sprintf("/api/v1/me/client-devices/%d/diagnose", devID), map[string]any{
		"action": "speedtest_line",
		"line":   "HK-01",
	}, 202)
	diagID := created["id"].(string)

	detail := mustJSON(t, alice, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, 200)
	diag, ok := detail["diagnose"].(map[string]any)
	if !ok || diag["status"] != "pending" || diag["id"] != diagID {
		t.Fatalf("detail after create diagnose = %v, want status=pending id=%s", detail["diagnose"], diagID)
	}

	// Device submits result -> detail shows diagnose.status == "done".
	lat := int64(42)
	res := clientproto.DiagnoseResult{
		ID:        diagID,
		Action:    "speedtest_line",
		OK:        true,
		LatencyMs: &lat,
	}
	if w := sendSignedJSON(t, alice, "POST", "/api/v1/client/diagnose-result", res, devID, now.Unix(), "fix_diag_res_00001", "", priv); w.Code != 204 {
		t.Fatalf("submit diagnose result = %d %s", w.Code, w.Body.String())
	}
	detail = mustJSON(t, alice, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, 200)
	diag, ok = detail["diagnose"].(map[string]any)
	if !ok || diag["status"] != "done" || diag["id"] != diagID {
		t.Fatalf("detail after result diagnose = %v, want status=done id=%s", detail["diagnose"], diagID)
	}
}

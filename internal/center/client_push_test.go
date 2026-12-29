package center

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/clientproto"
)

func TestClientPushOfflineAndDedup(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.20").ExecX(ctx)
	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "PushNode1",
	}, 200)["id"].(float64))
	n2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true, "name": "PushNode2",
	}, 200)["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "push-alice@example.test", "Passw0rd1!")
	allFalse := false
	ids := []int{n1}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}

	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice Push", "macos")
	w, first := fc.hello(clientproto.FormatMihomo, "")
	if w.Code != 200 || !first.Changed {
		t.Fatalf("first hello = %d %s", w.Code, w.Body.String())
	}

	// Grant a second node while device is OFFLINE; sweep must NOT touch offline device.
	ids = []int{n1, n2}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.clientSweepOnce(ctx, clock.now()); err != nil {
		t.Fatalf("offline sweep err: %v", err)
	}
	dev := s.Store.Ent.ClientDevice.GetX(ctx, int(fc.id))
	if dev.PushedDigest != "" || dev.PushedAt != nil {
		t.Fatalf("offline device must not be swept: pushed_digest=%q pushed_at=%v", dev.PushedDigest, dev.PushedAt)
	}

	// Put device online (simulate active poll) and sweep twice: pushed_at must stay unchanged on 2nd sweep.
	if !s.client.acquirePoll(aliceID, int(fc.id)) {
		t.Fatal("acquirePoll failed")
	}
	defer s.client.releasePoll(aliceID, int(fc.id))

	if err := s.clientSweepOnce(ctx, clock.now()); err != nil {
		t.Fatalf("first online sweep err: %v", err)
	}
	after1 := s.Store.Ent.ClientDevice.GetX(ctx, int(fc.id))
	if after1.PushedDigest == "" || after1.PushedDigest == first.Config.Digest || after1.PushedAt == nil {
		t.Fatalf("expected push recorded: delivered=%s pushed=%s pushed_at=%v", after1.DeliveredDigest, after1.PushedDigest, after1.PushedAt)
	}

	clock.advance(2 * time.Minute)
	if err := s.clientSweepOnce(ctx, clock.now()); err != nil {
		t.Fatalf("second online sweep err: %v", err)
	}
	after2 := s.Store.Ent.ClientDevice.GetX(ctx, int(fc.id))
	if after2.PushedDigest != after1.PushedDigest || !after2.PushedAt.Equal(*after1.PushedAt) {
		t.Fatalf("repeated sweep must not re-push same digest: first=%v second=%v", after1.PushedAt, after2.PushedAt)
	}
}

func TestClientPushConnectionLimits(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "limit-alice@example.test", "Passw0rd1!")
	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice Limit", "macos")

	cancels := make([]context.CancelFunc, 0, clientMaxConnsUser)
	done := make([]chan *httptest.ResponseRecorder, 0, clientMaxConnsUser)
	for i := 0; i < clientMaxConnsUser; i++ {
		pctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		ch := make(chan *httptest.ResponseRecorder, 1)
		done = append(done, ch)
		go func() {
			w, _ := fc.events(pctx)
			ch <- w
		}()
	}
	waitClientTotalConns(t, s, clientMaxConnsUser)

	// 9th concurrent long-poll for the same user must return 429 client_connections_exhausted.
	w9, _ := fc.events(context.Background())
	if w9.Code != 429 || errorCodeOf(t, w9) != "client_connections_exhausted" {
		t.Fatalf("9th poll = %d %s, want 429 client_connections_exhausted", w9.Code, w9.Body.String())
	}

	// Cancel all 8 and verify counters release to zero cleanly.
	for _, cancel := range cancels {
		cancel()
	}
	for i, ch := range done {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatalf("poll #%d did not exit after cancel", i+1)
		}
	}
	waitClientTotalConns(t, s, 0)
	if s.client.isOnline(int(fc.id)) {
		t.Fatal("device must be offline after all polls closed")
	}

	// Verify per-user isolation: another user is not blocked when alice reaches limit.
	bob, bobID, bobLinkID := createTestUserWithLink(t, s, admin, "limit-bob@example.test", "Passw0rd2!")
	fcBob := newFakeClient(t, s, admin.router)
	fcBob.pair(bob, bobLinkID, "Bob Limit", "ios")
	for i := 0; i < clientMaxConnsUser; i++ {
		if !s.client.acquirePoll(aliceID, int(fc.id)) {
			t.Fatalf("alice acquire #%d failed", i+1)
		}
	}
	if s.client.acquirePoll(aliceID, int(fc.id)) {
		t.Fatal("alice should be blocked at per-user limit")
	}
	if !s.client.acquirePoll(bobID, int(fcBob.id)) {
		t.Fatal("bob should not be blocked by alice's limit")
	}
	s.client.releasePoll(bobID, int(fcBob.id))
	for i := 0; i < clientMaxConnsUser; i++ {
		s.client.releasePoll(aliceID, int(fc.id))
	}
}

func TestClientSweepKickWithoutStart(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	// Sweeper has not been started (sweepKick is nil): must neither block nor panic.
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.kickClientSweep()
		s.kickClientSweep()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("kickClientSweep blocked when sweeper was not started")
	}
}

func TestClientPushErrorIsolation(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.21").ExecX(ctx)
	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "IsoNode",
	}, 200)["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "iso-alice@example.test", "Passw0rd1!")
	bob, bobID, bobLinkID := createTestUserWithLink(t, s, admin, "iso-bob@example.test", "Passw0rd2!")

	// Alice has NO nodes (render returns errClientNoNodes); Bob has n1 (render succeeds).
	allFalse := false
	noNodes := []int{}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &noNodes}, false); err != nil {
		t.Fatal(err)
	}
	ids := []int{n1}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: bobID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}

	fcA := newFakeClient(t, s, admin.router)
	fcA.pair(alice, aliceLinkID, "Alice Empty", "macos")
	fcB := newFakeClient(t, s, admin.router)
	fcB.pair(bob, bobLinkID, "Bob Valid", "macos")

	s.Store.Ent.ClientDevice.UpdateOneID(int(fcA.id)).SetFormat(clientproto.FormatMihomo).ExecX(ctx)
	s.Store.Ent.ClientDevice.UpdateOneID(int(fcB.id)).SetFormat(clientproto.FormatMihomo).ExecX(ctx)
	if !s.client.acquirePoll(aliceID, int(fcA.id)) || !s.client.acquirePoll(bobID, int(fcB.id)) {
		t.Fatal("acquirePoll failed")
	}
	defer s.client.releasePoll(aliceID, int(fcA.id))
	defer s.client.releasePoll(bobID, int(fcB.id))

	err := s.clientSweepOnce(ctx, clock.now())
	if err == nil {
		t.Fatal("expected aggregated error from alice's empty link")
	}
	devB := s.Store.Ent.ClientDevice.GetX(ctx, int(fcB.id))
	if devB.PushedDigest == "" {
		t.Fatal("bob's device should still be pushed despite alice's render error")
	}
}

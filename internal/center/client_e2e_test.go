package center

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/clientproto"
)

func TestClientE2E(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.30").ExecX(ctx)

	n1 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "E2E-Node-1",
	}, 200)["id"].(float64))
	n2 := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "ss2022", "skip_probe": true, "name": "E2E-Node-2",
	}, 200)["id"].(float64))

	// 1. Admin creates user U and grants n1.
	uClient, uid, uLinkID := createTestUserWithLink(t, s, admin, "e2e-user@example.test", "Passw0rd1!")
	allFalse := false
	ids := []int{n1}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: uid, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}

	// 2. U pairs fake client.
	fc := newFakeClient(t, s, admin.router)
	devID := fc.pair(uClient, uLinkID, "U MacBook", "macos")
	if devID <= 0 {
		t.Fatalf("invalid paired device id: %d", devID)
	}

	// 3. Hello(digest="") receives ConfigEnvelope with 64-char hex digest matching subContentDigest("clash", Body).
	w, hello1 := fc.hello(clientproto.FormatMihomo, "")
	if w.Code != 200 || !hello1.Changed || hello1.Config == nil {
		t.Fatalf("first hello = %d %s", w.Code, w.Body.String())
	}
	origDigest := hello1.Config.Digest
	if len(origDigest) != 64 || hello1.Config.Format != clientproto.FormatMihomo || hello1.Config.Body == "" {
		t.Fatalf("unexpected envelope: format=%q digest_len=%d body_len=%d", hello1.Config.Format, len(origDigest), len(hello1.Config.Body))
	}
	if want := subContentDigest("clash", []byte(hello1.Config.Body)); origDigest != want {
		t.Fatalf("envelope digest = %s, want %s", origDigest, want)
	}

	// 4. Repeat Hello with same digest returns Changed=false.
	w, helloSame := fc.hello(clientproto.FormatMihomo, origDigest)
	if w.Code != 200 || helloSame.Changed || helloSame.Config != nil {
		t.Fatalf("same-digest hello = %d %s", w.Code, w.Body.String())
	}

	// 5. Start long-poll events goroutine and verify online state in device view.
	type pollRes struct {
		w     *httptest.ResponseRecorder
		reply clientproto.EventsReply
	}
	pollCh := make(chan pollRes, 1)
	go func() {
		pw, preply := fc.events(context.Background())
		pollCh <- pollRes{w: pw, reply: preply}
	}()
	waitClientOnline(t, s, int(devID))
	onlineView := mustJSON(t, uClient, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, 200)
	if onlineView["online"] != true {
		t.Fatalf("expected online=true while polling, got %v", onlineView["online"])
	}

	// 6. Admin adds n2 to U's grants and triggers sweep immediately.
	ids = []int{n1, n2}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: uid, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	if err := s.clientSweepOnce(ctx, clock.now()); err != nil {
		t.Fatalf("clientSweepOnce err: %v", err)
	}

	// 7. Long-poll wakes with config_changed and new digest != origDigest.
	var pushedDigest string
	select {
	case res := <-pollCh:
		if res.w.Code != 200 {
			t.Fatalf("events poll = %d %s", res.w.Code, res.w.Body.String())
		}
		if len(res.reply.Events) != 1 || res.reply.Events[0].Kind != clientproto.PushConfigChanged {
			t.Fatalf("unexpected push events: %+v", res.reply.Events)
		}
		pushedDigest = res.reply.Events[0].Digest
		if pushedDigest == "" || pushedDigest == origDigest {
			t.Fatalf("pushed digest = %q, want != %q", pushedDigest, origDigest)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("events poll did not receive config_changed in time")
	}

	// 8. Hello with old digest returns new envelope matching pushedDigest; device view push.behind == false.
	w, hello2 := fc.hello(clientproto.FormatMihomo, origDigest)
	if w.Code != 200 || !hello2.Changed || hello2.Config == nil {
		t.Fatalf("second hello = %d %s", w.Code, w.Body.String())
	}
	if hello2.Config.Digest != pushedDigest {
		t.Fatalf("new digest = %s, want pushed %s", hello2.Config.Digest, pushedDigest)
	}
	detail := mustJSON(t, uClient, "GET", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, 200)
	if behind := detail["push"].(map[string]any)["behind"]; behind != false {
		t.Fatalf("push.behind = %v, want false", behind)
	}

	// 9. Start another long-poll, revoke device, verify hanging poll ends with 401 and next Hello returns 401 client_device_revoked.
	revokePollCh := make(chan pollRes, 1)
	go func() {
		pw, preply := fc.events(context.Background())
		revokePollCh <- pollRes{w: pw, reply: preply}
	}()
	waitClientOnline(t, s, int(devID))
	mustJSON(t, uClient, "DELETE", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, 200)

	select {
	case res := <-revokePollCh:
		if res.w.Code != 401 || errorCodeOf(t, res.w) != "client_device_revoked" {
			t.Fatalf("revoked hanging poll = %d %s, want 401 client_device_revoked", res.w.Code, res.w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hanging events poll did not terminate on revoke")
	}

	w, _ = fc.hello(clientproto.FormatMihomo, pushedDigest)
	if w.Code != 401 || errorCodeOf(t, w) != "client_device_revoked" {
		t.Fatalf("hello after revoke = %d %s, want 401 client_device_revoked", w.Code, w.Body.String())
	}
}

package center

import (
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/packages/clientproto"
)

func TestClientEnvelopeSanitized(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }

	// Seed fixed center-origin (and refresh cache) so Hello (centerOriginChecked) and GET /sub/:token (siteOrigin) match byte-for-byte.
	seedClientCenterOrigin(t, admin, "https://panel.example.test")

	const (
		secretVPSName  = "secret-vps-name"
		secretGateIP   = "203.0.113.77"
		secretProvider = "SecretProviderOrgXYZ"
		secretRemark   = "SecretBillingNoteXYZ"
	)
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).
		SetName(secretVPSName).
		SetPublicHost(secretGateIP).
		SetProviderName(secretProvider).
		SetBillingNote(secretRemark).
		ExecX(ctx)

	// Expose node through an edge pool so the subscription connects to edge.example.test instead of the Gate's raw PublicHost.
	pool := s.Store.Ent.EdgePool.Create().SetName("SecretEdgePool").SaveX(ctx)
	s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).
		SetCode("edge01").
		SetLabel("edge-label").
		SetAddr("edge.example.test").
		SetPort(443).
		SetState(edgecandidate.StateActive).
		SaveX(ctx)

	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "PublicNode",
	}, 200)
	nodeID := int(nRes["id"].(float64))
	// Configure WS+TLS with edge mode so the client connects via edge.example.test rather than raw Gate PublicHost.
	s.Store.Ent.Node.UpdateOneID(nodeID).
		SetNetwork("ws").
		SetSecurity("tls").
		SetEdgePoolID(pool.ID).
		SetEdgeMode("edge").
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws"}).
		ExecX(ctx)

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "san-alice@example.test", "Passw0rd1!")
	allFalse := false
	ids := []int{nodeID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}
	aliceLink := s.Store.Ent.Link.Query().Where(link.ID(aliceLinkID)).OnlyX(ctx)

	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice San", "macos")
	w, reply := fc.hello(clientproto.FormatMihomo, "")
	if w.Code != 200 || !reply.Changed || reply.Config == nil {
		t.Fatalf("hello = %d %s", w.Code, w.Body.String())
	}

	rawJSON := w.Body.String()
	body := reply.Config.Body
	for _, forbidden := range []string{secretVPSName, secretGateIP, secretProvider, secretRemark, "gate_id", `"gate"`} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("envelope body leaked forbidden marker %q:\n%s", forbidden, body)
		}
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("envelope JSON leaked forbidden marker %q:\n%s", forbidden, rawJSON)
		}
	}

	// Must match GET /sub/:token?target=clash byte-for-byte.
	subResp := alice.do("GET", "/sub/"+aliceLink.Token+"?target=clash", nil, nil)
	if subResp.Code != 200 {
		t.Fatalf("GET /sub/:token = %d %s", subResp.Code, subResp.Body.String())
	}
	if body != subResp.Body.String() {
		t.Fatalf("hello body does not match /sub/:token?target=clash byte-for-byte\n--- hello ---\n%s\n--- sub ---\n%s", body, subResp.Body.String())
	}
}

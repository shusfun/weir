package center

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/clientdevice"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/packages/clientproto"
)

func createTestUserWithLink(t *testing.T, s *Server, admin *testClient, email, password string) (*testClient, int, int) {
	t.Helper()
	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    email,
		"password": password,
		"name":     email,
	}, 200)
	uid := int(created["id"].(float64))
	l, err := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).First(context.Background())
	if err != nil {
		t.Fatalf("find link for %s: %v", email, err)
	}
	return login(t, s, email, password), uid, l.ID
}

func newTestDeviceKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, base64.StdEncoding.EncodeToString(pub)
}

func signPairPayload(code, pubB64, name, platform string, priv ed25519.PrivateKey) clientproto.Pair {
	sig := ed25519.Sign(priv, clientproto.PairSigningString(code, pubB64))
	return clientproto.Pair{
		Code:      code,
		PublicKey: pubB64,
		Name:      name,
		Platform:  platform,
		Signature: base64.StdEncoding.EncodeToString(sig),
	}
}

func newSignedDeviceRequest(method, target string, body []byte, deviceID int64, ts int64, nonce string, priv ed25519.PrivateKey) *http.Request {
	req := httptest.NewRequest(method, "https://example.com"+target, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(clientproto.HeaderDevice, strconv.FormatInt(deviceID, 10))
	req.Header.Set(clientproto.HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(clientproto.HeaderNonce, nonce)
	req.Header.Set(clientproto.HeaderSignature, clientproto.SignRequest(priv, method, req.URL.Path, deviceID, ts, nonce, body))
	return req
}

func errorCodeOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := decode(t, w)
	errObj, ok := m["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error envelope, got %s", w.Body.String())
	}
	code, _ := errObj["code"].(string)
	return code
}

func TestClientPairLifecycleAndSecurity(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "alice@example.test", "Passw0rd1!")
	bob, _, bobLinkID := createTestUserWithLink(t, s, admin, "bob@example.test", "Passw0rd2!")

	// Neither regular user nor admin can issue a pair code for someone else's link.
	if w := alice.do("POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": bobLinkID}, nil); w.Code != 404 || errorCodeOf(t, w) != "link_not_found" {
		t.Fatalf("alice pair code for bob link = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": bobLinkID}, nil); w.Code != 404 || errorCodeOf(t, w) != "link_not_found" {
		t.Fatalf("admin pair code for bob link = %d %s", w.Code, w.Body.String())
	}

	// Issue pair code for Alice.
	issued := mustJSON(t, alice, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": aliceLinkID}, 201)
	code := issued["code"].(string)
	if int(issued["link_id"].(float64)) != aliceLinkID || code == "" {
		t.Fatalf("unexpected pair code reply: %v", issued)
	}

	_, priv, pubB64 := newTestDeviceKey(t)
	_, wrongPriv, _ := newTestDeviceKey(t)

	// Invalid signature must return 401 and must NOT consume the pair code.
	badSig := signPairPayload(code, pubB64, "MacBook", "macos", wrongPriv)
	if w := alice.do("POST", "/api/v1/client/pair", badSig, nil); w.Code != 401 || errorCodeOf(t, w) != "signature_invalid" {
		t.Fatalf("wrong sig pair = %d %s", w.Code, w.Body.String())
	}

	// Valid signature with the SAME pair code succeeds with 201.
	good := signPairPayload(code, pubB64, "  MacBook  ", "macos", priv)
	w := alice.do("POST", "/api/v1/client/pair", good, nil)
	if w.Code != 201 {
		t.Fatalf("valid pair = %d %s", w.Code, w.Body.String())
	}
	deviceID := int(decode(t, w)["device_id"].(float64))
	if deviceID <= 0 {
		t.Fatalf("invalid device_id: %d", deviceID)
	}

	// Verify trimmed name persisted and audit recorded.
	dev, err := s.Store.Ent.ClientDevice.Get(context.Background(), deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if dev.Name != "MacBook" {
		t.Fatalf("device name = %q, want %q", dev.Name, "MacBook")
	}
	if n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("client.device.pair")).Count(context.Background()); err != nil || n != 1 {
		t.Fatalf("pair audit count = %d err=%v", n, err)
	}

	// Reusing the same code fails with 403 pair_code_invalid and emits security event.
	if w := alice.do("POST", "/api/v1/client/pair", good, nil); w.Code != 403 || errorCodeOf(t, w) != "pair_code_invalid" {
		t.Fatalf("reused code = %d %s", w.Code, w.Body.String())
	}
	if n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("security.client-pair-rejected")).Count(context.Background()); err != nil || n != 1 {
		t.Fatalf("rejected audit count = %d err=%v", n, err)
	}

	// Duplicate public key with a fresh pair code returns 409 device_already_registered.
	issued2 := mustJSON(t, alice, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": aliceLinkID}, 201)
	dup := signPairPayload(issued2["code"].(string), pubB64, "Dup", "macos", priv)
	if w := alice.do("POST", "/api/v1/client/pair", dup, nil); w.Code != 409 || errorCodeOf(t, w) != "device_already_registered" {
		t.Fatalf("duplicate pubkey = %d %s", w.Code, w.Body.String())
	}

	// Expired pair code (via explicit clock hook) returns 403 pair_code_invalid.
	issuedBob := mustJSON(t, bob, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": bobLinkID}, 201)
	clock.advance(clientPairTTL + time.Second)
	_, bobPriv, bobPubB64 := newTestDeviceKey(t)
	expPair := signPairPayload(issuedBob["code"].(string), bobPubB64, "iPhone", "ios", bobPriv)
	if w := bob.do("POST", "/api/v1/client/pair", expPair, nil); w.Code != 403 || errorCodeOf(t, w) != "pair_code_invalid" {
		t.Fatalf("expired code = %d %s", w.Code, w.Body.String())
	}
}

func TestClientAuthMiddlewareAndZeroWrite(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now
	s.GeoDB = fakeGeo{
		"198.51.100.10": {ASN: 4134, Org: "CHINANET"},
		"198.51.100.20": {ASN: 4837, Org: "UNICOM"},
	}

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "auth-alice@example.test", "Passw0rd1!")
	issued := mustJSON(t, alice, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{"link_id": aliceLinkID}, 201)
	_, priv, pubB64 := newTestDeviceKey(t)
	_, wrongPriv, _ := newTestDeviceKey(t)
	pair := signPairPayload(issued["code"].(string), pubB64, "Laptop", "linux", priv)
	devID := int64(decode(t, alice.do("POST", "/api/v1/client/pair", pair, nil))["device_id"].(float64))

	// Mount clientDeviceAuth on a dedicated gin engine with a 204 probe handler.
	r := gin.New()
	grp := r.Group("/api/v1/client", s.clientDeviceAuth)
	grp.POST("/ping", func(c *gin.Context) {
		dev, l, u := clientDeviceFrom(c)
		if dev == nil || l == nil || u == nil {
			c.Status(500)
			return
		}
		c.Status(204)
	})
	send := func(req *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// Missing auth headers -> 401 client_auth_missing.
	if w := send(httptest.NewRequest("POST", "https://example.com/api/v1/client/ping", bytes.NewReader([]byte("{}")))); w.Code != 401 || errorCodeOf(t, w) != "client_auth_missing" {
		t.Fatalf("missing headers = %d %s", w.Code, w.Body.String())
	}

	// Clock skew -> 401 client_clock_skew.
	now := clock.now()
	req := newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix()-clientproto.MaxClockSkew-1, "nonce_clock_skew_01", priv)
	if w := send(req); w.Code != 401 || errorCodeOf(t, w) != "client_clock_skew" {
		t.Fatalf("clock skew = %d %s", w.Code, w.Body.String())
	}

	// Unknown device -> 401 signature_invalid.
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), 999999, now.Unix(), "nonce_unknown_0001", priv)
	if w := send(req); w.Code != 401 || errorCodeOf(t, w) != "signature_invalid" {
		t.Fatalf("unknown device = %d %s", w.Code, w.Body.String())
	}

	// Wrong signature must return 401 and must NOT burn the nonce.
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix(), "nonce_reuse_after_bad", wrongPriv)
	if w := send(req); w.Code != 401 || errorCodeOf(t, w) != "signature_invalid" {
		t.Fatalf("bad sig = %d %s", w.Code, w.Body.String())
	}

	// Valid request (with query string) succeeds and populates last_seen_at / ASN.
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping?foo=bar", []byte("{}"), devID, now.Unix(), "nonce_reuse_after_bad", priv)
	req.RemoteAddr = "198.51.100.10:12345"
	if w := send(req); w.Code != 204 {
		t.Fatalf("valid signed req = %d %s", w.Code, w.Body.String())
	}

	// Nonce replay -> 401 client_nonce_replayed.
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix(), "nonce_reuse_after_bad", priv)
	req.RemoteAddr = "198.51.100.10:12345"
	if w := send(req); w.Code != 401 || errorCodeOf(t, w) != "client_nonce_replayed" {
		t.Fatalf("replayed nonce = %d %s", w.Code, w.Body.String())
	}

	first, err := s.Store.Ent.ClientDevice.Query().Where(clientdevice.ID(int(devID))).Only(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.LastSeenAt == nil || first.LastAsn == nil || *first.LastAsn != 4134 || first.LastOrg != "CHINANET" {
		t.Fatalf("unexpected first touch: seen=%v asn=%v org=%q", first.LastSeenAt, first.LastAsn, first.LastOrg)
	}

	// Second request within 10 minutes with same ASN must be zero-write.
	clock.advance(5 * time.Minute)
	now = clock.now()
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix(), "nonce_zero_write_01", priv)
	req.RemoteAddr = "198.51.100.10:12345"
	if w := send(req); w.Code != 204 {
		t.Fatalf("second req = %d %s", w.Code, w.Body.String())
	}
	second, err := s.Store.Ent.ClientDevice.Get(context.Background(), int(devID))
	if err != nil {
		t.Fatal(err)
	}
	if !second.LastSeenAt.Equal(*first.LastSeenAt) || *second.LastAsn != *first.LastAsn || second.LastOrg != first.LastOrg {
		t.Fatalf("expected zero-write within 10m: first=%v second=%v", first.LastSeenAt, second.LastSeenAt)
	}

	// ASN change within 10 minutes triggers an update.
	clock.advance(time.Minute)
	now = clock.now()
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix(), "nonce_asn_change_01", priv)
	req.RemoteAddr = "198.51.100.20:12345"
	if w := send(req); w.Code != 204 {
		t.Fatalf("asn change req = %d %s", w.Code, w.Body.String())
	}
	third, err := s.Store.Ent.ClientDevice.Get(context.Background(), int(devID))
	if err != nil {
		t.Fatal(err)
	}
	if *third.LastAsn != 4837 || third.LastOrg != "UNICOM" || !third.LastSeenAt.Equal(now) {
		t.Fatalf("expected ASN update: seen=%v asn=%v org=%q", third.LastSeenAt, third.LastAsn, third.LastOrg)
	}

	// Disabled link -> 403 subscription_disabled.
	if _, err := s.Store.Ent.Link.UpdateOneID(aliceLinkID).SetEnabled(false).Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix(), "nonce_disabled_0001", priv)
	if w := send(req); w.Code != 403 || errorCodeOf(t, w) != "subscription_disabled" {
		t.Fatalf("disabled link = %d %s", w.Code, w.Body.String())
	}

	// Revoke device -> 401 client_device_revoked.
	if _, err := s.Store.Ent.Link.UpdateOneID(aliceLinkID).SetEnabled(true).Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, alice, "DELETE", fmt.Sprintf("/api/v1/me/client-devices/%d", devID), nil, 200)
	req = newSignedDeviceRequest("POST", "/api/v1/client/ping", []byte("{}"), devID, now.Unix(), "nonce_revoked_00001", priv)
	if w := send(req); w.Code != 401 || errorCodeOf(t, w) != "client_device_revoked" {
		t.Fatalf("revoked device = %d %s", w.Code, w.Body.String())
	}
}

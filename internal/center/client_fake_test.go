package center

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/clientproto"
)

type fakeClient struct {
	t        *testing.T
	s        *Server
	router   http.Handler
	priv     ed25519.PrivateKey
	pubB64   string
	id       int64
	nonceSeq atomic.Int64
}

func newFakeClient(t *testing.T, s *Server, router http.Handler) *fakeClient {
	t.Helper()
	_, priv, pubB64 := newTestDeviceKey(t)
	return &fakeClient{
		t:      t,
		s:      s,
		router: router,
		priv:   priv,
		pubB64: pubB64,
	}
}

func (fc *fakeClient) pair(owner *testClient, linkID int, name, platform string) int64 {
	fc.t.Helper()
	issued := mustJSON(fc.t, owner, "POST", "/api/v1/me/client-devices/pair-codes", map[string]any{
		"link_id": linkID,
	}, 201)
	code := issued["code"].(string)
	payload := signPairPayload(code, fc.pubB64, name, platform, fc.priv)
	res := mustJSON(fc.t, owner, "POST", "/api/v1/client/pair", payload, 201)
	fc.id = int64(res["device_id"].(float64))
	return fc.id
}

func (fc *fakeClient) signedPostRaw(ctx context.Context, path string, raw []byte) *httptest.ResponseRecorder {
	nonce := fmt.Sprintf("fc_nonce_%012d", fc.nonceSeq.Add(1))
	ts := fc.s.clientNow().Unix()
	req := newSignedDeviceRequest("POST", path, raw, fc.id, ts, nonce, fc.priv)
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	w := httptest.NewRecorder()
	fc.router.ServeHTTP(w, req)
	return w
}

func (fc *fakeClient) signedPost(ctx context.Context, path string, body any) *httptest.ResponseRecorder {
	fc.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		fc.t.Fatalf("marshal %s body: %v", path, err)
	}
	return fc.signedPostRaw(ctx, path, raw)
}

func (fc *fakeClient) hello(format, digest string) (*httptest.ResponseRecorder, clientproto.HelloReply) {
	fc.t.Helper()
	w := fc.signedPost(context.Background(), "/api/v1/client/hello", clientproto.Hello{
		Protocol:      clientproto.Protocol,
		Format:        format,
		Digest:        digest,
		ClientVersion: "fake-client/1.0",
	})
	var reply clientproto.HelloReply
	if w.Code == 200 {
		if err := json.NewDecoder(bytes.NewReader(w.Body.Bytes())).Decode(&reply); err != nil {
			fc.t.Fatalf("decode hello reply: %v (%s)", err, w.Body.String())
		}
	}
	return w, reply
}

func (fc *fakeClient) events(ctx context.Context) (*httptest.ResponseRecorder, clientproto.EventsReply) {
	w := fc.signedPostRaw(ctx, "/api/v1/client/events", []byte("{}"))
	var reply clientproto.EventsReply
	if w.Code == 200 && w.Body.Len() > 0 {
		if err := json.NewDecoder(bytes.NewReader(w.Body.Bytes())).Decode(&reply); err != nil {
			fc.t.Errorf("decode events reply: %v (%s)", err, w.Body.String())
		}
	}
	return w, reply
}

func waitClientOnline(t *testing.T, s *Server, deviceID int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.client.isOnline(deviceID) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("device %d did not come online in time", deviceID)
}

func waitClientTotalConns(t *testing.T, s *Server, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.client.mu.Lock()
		got := s.client.total
		s.client.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.client.mu.Lock()
	got := s.client.total
	s.client.mu.Unlock()
	t.Fatalf("total poll conns = %d, want %d", got, want)
}

// seedClientCenterOrigin 经管理员接口记录中心地址：客户端通道在中心地址为空时按规则拒绝下发。
func seedClientCenterOrigin(t *testing.T, admin *testClient, origin string) {
	t.Helper()
	mustJSON(t, admin, "PUT", origin+"/api/v1/admin/center-origin", map[string]string{"origin": origin}, 200)
}

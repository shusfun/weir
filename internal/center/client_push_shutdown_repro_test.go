package center

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClientEventsLongPollCanceledByServerClose(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	s.client.pollTimeout = 30 * time.Second

	waiting := make(chan struct{})
	var waitOnce sync.Once
	s.hooks.clientEventsWaiting = func() {
		waitOnce.Do(func() { close(waiting) })
	}

	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "close-poll@example.test", "Passw0rd1!")
	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Close Poll", "macos")

	baseGoroutines := runtime.NumGoroutine()
	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()

	var statusCode int
	var respBody string
	done := make(chan struct{})
	go func() {
		defer close(done)
		w, _ := fc.events(reqCtx)
		statusCode = w.Code
		respBody = w.Body.String()
	}()

	select {
	case <-waiting:
	case <-time.After(2 * time.Second):
		cancelReq()
		<-done
		t.Fatal("clientEvents did not reach waiting select promptly")
	}

	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		s.Close()
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancelReq()
		<-done
		<-closeDone
		t.Fatal("clientEvents long-poll did not exit promptly after Server.Close()")
	}

	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Server.Close() did not return promptly after canceling long-poll")
	}

	if statusCode != 503 || !strings.Contains(respBody, "client_unavailable") {
		t.Fatalf("clientEvents on Server.Close(): status=%d body=%s, want 503 client_unavailable", statusCode, respBody)
	}
	if got := s.client.onlineDeviceIDs(10); len(got) != 0 {
		t.Fatalf("expected no active poll slots after Close(), got %v", got)
	}
	if count, labels := s.activeBGSnapshot(); count != 0 {
		t.Fatalf("expected no active BG tasks after Close(), got %d: %v", count, labels)
	}
	leakDeadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > baseGoroutines+2 && time.Now().Before(leakDeadline) {
		runtime.Gosched()
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines+2 {
		t.Fatalf("possible goroutine leak after Close(): before=%d after=%d", baseGoroutines, got)
	}
}

func TestClientEventsReturns503WhenEnterBGRejected(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	alice, _, aliceLinkID := createTestUserWithLink(t, s, admin, "reject-poll@example.test", "Passw0rd1!")
	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Reject Poll", "macos")

	dev, err := s.Store.Ent.ClientDevice.Get(t.Context(), int(fc.id))
	if err != nil {
		t.Fatal(err)
	}
	// 标记后台已关闭，模拟关停阶段 enterBG 拒绝新请求。
	s.bgMu.Lock()
	s.bgClosed = true
	s.bgMu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/client/events", nil).WithContext(t.Context())
	gc, rec := newDetachedContext(req)
	gc.Set("client_device", dev)
	s.clientEvents(gc)
	gc.Writer.WriteHeaderNow()

	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "client_unavailable") {
		t.Fatalf("enterBG rejected: status=%d body=%s, want 503 client_unavailable", rec.Code, rec.Body.String())
	}
}

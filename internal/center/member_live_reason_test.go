package center

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/packages/contracts"
)

// helloCancelRecorder 在首帧 event: hello 完整 flush 后立即取消请求上下文，避免用短超时截断 ensureLive。
type helloCancelRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (r *helloCancelRecorder) Flush() {
	r.ResponseRecorder.Flush()
	body := r.ResponseRecorder.Body.String()
	if strings.Contains(body, "event: hello\n") && strings.Contains(body, "\n\n") {
		r.cancel()
	}
}

func readLinkMapLiveSSE(t *testing.T, client *testClient, path string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "https://example.com"+path, nil).WithContext(ctx)
	req.AddCookie(client.cookie)
	w := &helloCancelRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	client.router.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("GET %s status = %d, body = %s", path, w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: hello") {
		t.Fatalf("GET %s missing hello event: %s", path, body)
	}
	return body
}

func TestMemberLinkMapLiveRedactsReasons(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	s.Store.Ent.Gate.UpdateOneID(gid).
		SetName("SECRET-LIVE-VPS").
		SetPublicHost("203.0.113.88").
		SetVersion("9.9.9-secret-build").
		SetLastSeenAt(time.Now()).
		ExecX(ctx)
	if err := s.Store.SetGateObservation(ctx, gid, store.GateObservation{SeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	directExit, err := s.directExit(ctx, s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(directExit.ID).
		SetName("SECRET-LIVE-VPS VLESS + REALITY").
		SetPreset("vless-reality").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(36401).
		SetEnabled(true).
		SaveX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "live-reason-member@example.test", "all_nodes": true,
	}, 200)
	member := login(t, s, "live-reason-member@example.test", u["password"].(string))
	member.router = admin.router
	if err := s.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}

	secrets := []string{
		"SECRET-LIVE-VPS",
		"203.0.113.88",
		"secret-db-token",
		"dial tcp",
		"live.start",
		"9.9.9-secret-build",
		"SECRET-ACTION-DETAIL",
	}

	t.Run("cached_request_error", func(t *testing.T) {
		rawReason := "请求实时上报失败：dial tcp 203.0.113.88:5432: secret-db-token SECRET-LIVE-VPS"
		s.live.mu.Lock()
		g := s.live.gate(gid)
		g.frames = nil
		g.started = time.Now()
		g.requesting = false
		g.actionID = 0
		g.requestError = rawReason
		s.live.mu.Unlock()

		memberSSE := readLinkMapLiveSSE(t, member, "/api/v1/me/linkmap/live")
		for _, secret := range secrets {
			if strings.Contains(memberSSE, secret) {
				t.Fatalf("/api/v1/me/linkmap/live leaked %q: %s", secret, memberSSE)
			}
		}
		if !strings.Contains(memberSSE, `"state":"error"`) {
			t.Fatalf("expected error state for member SSE: %s", memberSSE)
		}

		adminSSE := readLinkMapLiveSSE(t, admin, "/api/v1/admin/linkmap/live")
		if !strings.Contains(adminSSE, "secret-db-token") {
			t.Fatalf("/api/v1/admin/linkmap/live should keep raw error reason for admin: %s", adminSSE)
		}
	})

	t.Run("failed_gate_action", func(t *testing.T) {
		action := s.Store.Ent.GateAction.Create().
			SetGateID(gid).
			SetKind(contracts.ActionLiveStart).
			SetStatus(gateaction.StatusFailed).
			SetError("SECRET-ACTION-DETAIL SECRET-LIVE-VPS 203.0.113.88").
			SetExpiresAt(time.Now().Add(time.Minute)).
			SaveX(ctx)
		s.live.mu.Lock()
		g := s.live.gate(gid)
		g.frames = nil
		g.started = time.Now()
		g.requesting = false
		g.requestError = ""
		g.actionID = action.ID
		s.live.mu.Unlock()

		memberSSE := readLinkMapLiveSSE(t, member, "/api/v1/me/linkmap/live")
		for _, secret := range secrets {
			if strings.Contains(memberSSE, secret) {
				t.Fatalf("/api/v1/me/linkmap/live leaked %q: %s", secret, memberSSE)
			}
		}
		if !strings.Contains(memberSSE, `"state":"error"`) {
			t.Fatalf("expected error state for member SSE: %s", memberSSE)
		}

		adminSSE := readLinkMapLiveSSE(t, admin, "/api/v1/admin/linkmap/live")
		if !strings.Contains(adminSSE, "SECRET-ACTION-DETAIL") {
			t.Fatalf("/api/v1/admin/linkmap/live should keep raw action error for admin: %s", adminSSE)
		}
	})

	t.Run("unsupported_live_capability", func(t *testing.T) {
		caps, err := s.Store.Tasks.Capabilities(ctx, gid)
		if err != nil {
			t.Fatal(err)
		}
		caps.Version = "9.9.9-secret-build"
		delete(caps.Tasks, contracts.ActionLiveStart)
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
			t.Fatal(err)
		}
		s.live.mu.Lock()
		g := s.live.gate(gid)
		g.frames = nil
		g.started = time.Time{}
		g.requesting = false
		g.requestError = ""
		g.actionID = 0
		s.live.mu.Unlock()

		memberSSE := readLinkMapLiveSSE(t, member, "/api/v1/me/linkmap/live")
		for _, secret := range secrets {
			if strings.Contains(memberSSE, secret) {
				t.Fatalf("/api/v1/me/linkmap/live leaked %q: %s", secret, memberSSE)
			}
		}
		if !strings.Contains(memberSSE, `"state":"unsupported"`) {
			t.Fatalf("expected unsupported state for member SSE: %s", memberSSE)
		}

		adminSSE := readLinkMapLiveSSE(t, admin, "/api/v1/admin/linkmap/live")
		if !strings.Contains(adminSSE, "live.start") || !strings.Contains(adminSSE, "9.9.9-secret-build") {
			t.Fatalf("/api/v1/admin/linkmap/live should keep raw capability reason for admin: %s", adminSSE)
		}
	})
}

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

func TestEnsureLiveGateCapabilityChangeOverridesCachedState(t *testing.T) {
	parallelTest(t)
	s, _, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	s.Store.Ent.Gate.UpdateOneID(gid).
		SetVersion("9.9.9-cap-test").
		SetLastSeenAt(time.Now()).
		ExecX(ctx)
	if err := s.Store.SetGateObservation(ctx, gid, store.GateObservation{SeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	origCaps, err := s.Store.Tasks.Capabilities(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	dropLiveStart := func(t *testing.T) {
		t.Helper()
		caps := contracts.CapabilityDocument{
			Protocol:       origCaps.Protocol,
			Version:        "9.9.9-cap-test",
			Arch:           origCaps.Arch,
			Tasks:          map[string]int{},
			ConfigFeatures: origCaps.ConfigFeatures,
		}
		for k, v := range origCaps.Tasks {
			if k != contracts.ActionLiveStart {
				caps.Tasks[k] = v
			}
		}
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
			t.Fatal(err)
		}
	}
	restoreLiveStart := func(t *testing.T) {
		t.Helper()
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, origCaps); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("cached_request_error_then_unsupported_and_recover", func(t *testing.T) {
		restoreLiveStart(t)
		s.live.mu.Lock()
		g := s.live.gate(gid)
		g.frames = nil
		g.started = time.Now()
		g.requesting = false
		g.actionID = 0
		g.requestError = "请求实时上报失败：stale error"
		s.live.mu.Unlock()

		dropLiveStart(t)
		st := s.ensureLive(ctx, []int{gid})[gid]
		if st.State != "unsupported" {
			t.Fatalf("expected unsupported after capability removed during requestError cache window, got %+v", st)
		}

		restoreLiveStart(t)
		st = s.ensureLive(ctx, []int{gid})[gid]
		if st.State != "requested" {
			t.Fatalf("expected requested after capability restored, got %+v", st)
		}
	})

	t.Run("failed_action_then_unsupported", func(t *testing.T) {
		restoreLiveStart(t)
		action := s.Store.Ent.GateAction.Create().
			SetGateID(gid).
			SetKind(contracts.ActionLiveStart).
			SetStatus(gateaction.StatusFailed).
			SetError("old action failure").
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

		dropLiveStart(t)
		st := s.ensureLive(ctx, []int{gid})[gid]
		if st.State != "unsupported" {
			t.Fatalf("expected unsupported after capability removed during failed action cache window, got %+v", st)
		}
	})

	t.Run("pending_action_then_unsupported", func(t *testing.T) {
		restoreLiveStart(t)
		action := s.Store.Ent.GateAction.Create().
			SetGateID(gid).
			SetKind(contracts.ActionLiveStart).
			SetStatus(gateaction.StatusRunning).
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

		dropLiveStart(t)
		st := s.ensureLive(ctx, []int{gid})[gid]
		if st.State != "unsupported" {
			t.Fatalf("expected unsupported after capability removed during pending action cache window, got %+v", st)
		}
	})

	t.Run("requesting_in_flight_then_unsupported", func(t *testing.T) {
		s.live.mu.Lock()
		g := s.live.gate(gid)
		g.frames = nil
		g.started = time.Now()
		g.requesting = true
		g.actionID = 0
		g.requestError = "请求实时上报失败：in-flight stale error"
		s.live.mu.Unlock()
		defer func() {
			s.live.mu.Lock()
			g.requesting = false
			s.live.mu.Unlock()
		}()

		dropLiveStart(t)
		st := s.ensureLive(ctx, []int{gid})[gid]
		if st.State != "unsupported" {
			t.Fatalf("expected unsupported while requesting flag is set and capability is missing, got %+v", st)
		}
	})
}

func TestLinkMapLiveSSEExitsOnCancelAfterHello(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	s.Store.Ent.Gate.UpdateOneID(gid).
		SetLastSeenAt(time.Now()).
		ExecX(ctx)
	if err := s.Store.SetGateObservation(ctx, gid, store.GateObservation{SeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "https://example.com/api/v1/admin/linkmap/live", nil).WithContext(reqCtx)
	req.AddCookie(admin.cookie)
	w := &helloCancelRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}

	done := make(chan struct{})
	go func() {
		defer close(done)
		admin.router.ServeHTTP(w, req)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cancel()
		<-done
		t.Fatal("linkMapLive SSE handler did not exit promptly after hello cancel")
	}

	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "event: hello") {
		t.Fatalf("unexpected SSE response: %d %s", w.Code, body)
	}
}

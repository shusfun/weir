package center

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
)

func TestNodeObservationSingleSourceConsistency(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	n := f.s.Store.Ent.Node.GetX(ctx, f.bad.ID)
	g := f.s.Store.Ent.Gate.GetX(ctx, n.GateID)
	// Ensure node has direct route and gate is online & ready.
	f.s.Store.Ent.Gate.UpdateOne(g).SetLastSeenAt(now).SetCenterURL("https://center.example.test").ExecX(ctx)
	g = f.s.Store.Ent.Gate.GetX(ctx, n.GateID)
	binding := f.binding(t, n)

	readAll := func(t *testing.T) (obs nodeObservation, hasObs bool, st objectState, ctxProbe, ctxReason string, lmReach *reachResult, viewStateStatus string) {
		t.Helper()
		nCur := f.s.Store.Ent.Node.GetX(ctx, n.ID)
		gCur := f.s.Store.Ent.Gate.GetX(ctx, n.GateID)
		obs, hasObs = f.s.latestNodeObservation(ctx, nCur, gCur)
		st = f.s.nodeObjectState(ctx, nCur, gCur)

		resp, code, errCode, err := f.s.buildObjectContext(ctx, objectRef{Type: "node", ID: nCur.ID, Key: itoa(nCur.ID)}, f.adminU, true)
		if err != nil || code != 200 || errCode != "" {
			t.Fatalf("buildObjectContext = code=%d errCode=%q err=%v", code, errCode, err)
		}
		ctxProbe = resp.Reach.Probe
		ctxReason = resp.Reach.ProbeReason

		lm, err := f.s.buildLinkMap(ctx, 0)
		if err != nil {
			t.Fatalf("buildLinkMap: %v", err)
		}
		for _, mg := range lm.Gates {
			for _, mn := range mg.Nodes {
				if mn.ID == nCur.ID {
					lmReach = mn.Reach
				}
			}
		}

		v := f.s.nodeView(ctx, nCur)
		if osVal, ok := v["object_state"].(objectState); ok {
			viewStateStatus = osVal.Status
		}
		return obs, hasObs, st, ctxProbe, ctxReason, lmReach, viewStateStatus
	}

	clearObs := func(t *testing.T) {
		t.Helper()
		_ = f.s.Store.KV.Del(ctx, reachKey(n.ID))
		_ = f.s.Store.KV.Del(ctx, nodeTestKey(n.ID))
	}

	t.Run("newer_reach_failure_beats_older_passed_test", func(t *testing.T) {
		clearObs(t)
		f.putTest(t, n, passedTest(now.Add(-2*time.Minute), "passed"), binding)
		f.putReach(t, n, "failed", binding, now.Add(-30*time.Second))

		obs, hasObs, st, ctxProbe, _, lmReach, viewStatus := readAll(t)
		if !hasObs || obs.Status != "failed" {
			t.Fatalf("latestNodeObservation = (%+v, %v), want failed", obs, hasObs)
		}
		if st.Status != "failed" {
			t.Fatalf("nodeObjectState = %+v, want failed (matching latestNodeObservation)", st)
		}
		if viewStatus != "failed" {
			t.Fatalf("nodeView object_state.status = %q, want failed", viewStatus)
		}
		if ctxProbe != "failed" {
			t.Fatalf("object_context reach.probe = %q, want failed", ctxProbe)
		}
		if lmReach == nil || lmReach.Status != "failed" {
			t.Fatalf("linkmap reach = %+v, want failed", lmReach)
		}
	})

	t.Run("newer_failed_test_beats_older_reach_ok", func(t *testing.T) {
		clearObs(t)
		f.putReach(t, n, "ok", binding, now.Add(-2*time.Minute))
		f.putTest(t, n, failedTest(now.Add(-30*time.Second), "握手失败"), binding)

		obs, hasObs, st, ctxProbe, ctxReason, lmReach, viewStatus := readAll(t)
		if !hasObs || obs.Status != "failed" {
			t.Fatalf("latestNodeObservation = (%+v, %v), want failed", obs, hasObs)
		}
		if st.Status != "failed" {
			t.Fatalf("nodeObjectState = %+v, want failed", st)
		}
		if viewStatus != "failed" {
			t.Fatalf("nodeView object_state.status = %q, want failed", viewStatus)
		}
		if ctxProbe != "failed" || !strings.Contains(ctxReason, "握手失败") {
			t.Fatalf("object_context reach = (%q, %q), want failed with 握手失败", ctxProbe, ctxReason)
		}
		if lmReach == nil || lmReach.Status != "failed" || !strings.Contains(lmReach.Why, "握手失败") {
			t.Fatalf("linkmap reach = %+v, want failed with 握手失败", lmReach)
		}
	})

	t.Run("newer_unknown_reach_does_not_override_older_failed_test", func(t *testing.T) {
		clearObs(t)
		f.putTest(t, n, failedTest(now.Add(-2*time.Minute), "端口拒绝"), binding)
		f.putReach(t, n, "unknown", binding, now.Add(-10*time.Second))

		obs, hasObs, st, ctxProbe, ctxReason, lmReach, viewStatus := readAll(t)
		if !hasObs || obs.Status != "failed" {
			t.Fatalf("latestNodeObservation = (%+v, %v), want failed", obs, hasObs)
		}
		if st.Status != "failed" {
			t.Fatalf("nodeObjectState = %+v, want failed", st)
		}
		if viewStatus != "failed" {
			t.Fatalf("nodeView object_state.status = %q, want failed", viewStatus)
		}
		if ctxProbe != "failed" || !strings.Contains(ctxReason, "端口拒绝") {
			t.Fatalf("object_context reach = (%q, %q), want failed with 端口拒绝", ctxProbe, ctxReason)
		}
		if lmReach == nil || lmReach.Status != "failed" {
			t.Fatalf("linkmap reach = %+v, want failed", lmReach)
		}
	})

	t.Run("newer_unknown_test_does_not_override_older_failed_reach", func(t *testing.T) {
		clearObs(t)
		f.putReach(t, n, "failed", binding, now.Add(-2*time.Minute))
		f.putTest(t, n, nodeTestResult{Status: "unknown", Why: "未测准", At: now.Add(-10 * time.Second), External: "unknown"}, binding)

		obs, hasObs, st, ctxProbe, _, lmReach, viewStatus := readAll(t)
		if !hasObs || obs.Status != "failed" {
			t.Fatalf("latestNodeObservation = (%+v, %v), want failed", obs, hasObs)
		}
		if st.Status != "failed" {
			t.Fatalf("nodeObjectState = %+v, want failed", st)
		}
		if viewStatus != "failed" {
			t.Fatalf("nodeView object_state.status = %q, want failed", viewStatus)
		}
		if ctxProbe != "failed" {
			t.Fatalf("object_context reach.probe = %q, want failed", ctxProbe)
		}
		if lmReach == nil || lmReach.Status != "failed" {
			t.Fatalf("linkmap reach = %+v, want failed", lmReach)
		}
	})

	t.Run("stale_binding_ignored_everywhere", func(t *testing.T) {
		clearObs(t)
		f.putReach(t, n, "failed", "stale-binding-old", now)
		f.putTest(t, n, failedTest(now, "旧指纹失败"), "stale-binding-old")

		obs, hasObs, st, ctxProbe, _, lmReach, viewStatus := readAll(t)
		if hasObs {
			t.Fatalf("latestNodeObservation with stale bindings = (%+v, true), want false", obs)
		}
		if st.Status != "unknown" {
			t.Fatalf("nodeObjectState with stale bindings = %+v, want unknown", st)
		}
		if viewStatus != "unknown" {
			t.Fatalf("nodeView object_state.status with stale bindings = %q, want unknown", viewStatus)
		}
		if ctxProbe != "" && ctxProbe != "unknown" {
			t.Fatalf("object_context reach.probe with stale bindings = %q, want empty or unknown", ctxProbe)
		}
		if lmReach != nil {
			t.Fatalf("linkmap reach with stale bindings = %+v, want nil", lmReach)
		}
	})

	t.Run("nodeViewReader_loadReach_corrupt_returns_false", func(t *testing.T) {
		clearObs(t)
		if err := f.s.Store.KV.Set(ctx, reachKey(n.ID), "{corrupt", time.Hour); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
		t.Cleanup(func() { slog.SetDefault(orig) })

		r := f.s.liveNodeViewReader(ctx)
		if got, ok := r.loadReach(n.ID, n, g); ok || got != (reachResult{}) {
			t.Fatalf("loadReach(corrupt) = (%+v, %v), want zero, false", got, ok)
		}
		if !strings.Contains(buf.String(), "loadReach decode failed") {
			t.Fatalf("expected decode failed log, got: %s", buf.String())
		}
	})

	t.Run("candidateNodeTestFrom_corrupt_logs_and_returns_nil", func(t *testing.T) {
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
		t.Cleanup(func() { slog.SetDefault(orig) })

		cand := &ent.EdgeCandidate{Code: "cf-1", Addr: "198.51.100.1", Port: 443, State: "active"}
		if got := candidateNodeTestFrom(ctx, n, cand, binding, "{corrupt"); got != nil {
			t.Fatalf("candidateNodeTestFrom(corrupt) = %+v, want nil", got)
		}
		if !strings.Contains(buf.String(), "candidateNodeTestFrom decode failed") {
			t.Fatalf("expected candidateNodeTestFrom decode failed log, got: %s", buf.String())
		}
	})

}

package center

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func TestPostW5UnboundNodeTestDoesNotLeak(t *testing.T) {
	cases := []struct {
		name   string
		result nodeTestResult
	}{
		{
			name: "unbound_passed",
			result: nodeTestResult{
				Status:   "passed",
				External: "passed",
				Why:      "leaked-unbound-passed-why",
				At:       time.Now().UTC(),
				TCP:      nodeprobe.Check{Status: "passed"},
				UDP:      nodeprobe.Check{Status: "passed"},
			},
		},
		{
			name: "unbound_failed",
			result: nodeTestResult{
				Status:   "failed",
				External: "failed",
				Why:      "leaked-unbound-failed-why",
				At:       time.Now().UTC(),
				TCP:      nodeprobe.Check{Status: "failed"},
				UDP:      nodeprobe.Check{Status: "failed"},
			},
		},
		{
			name: "unbound_pending",
			result: nodeTestResult{
				Status:   "pending",
				External: "unknown",
				Why:      "leaked-unbound-pending-why",
				At:       time.Now().UTC(),
				TCP:      nodeprobe.Check{Status: "unknown"},
				UDP:      nodeprobe.Check{Status: "unknown"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, n := readyDeployedNode(t, "ss2022")
			ctx := t.Context()
			g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
			raw, err := json.Marshal(storedNodeTest{Result: tc.result, Binding: ""})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Store.KV.Set(ctx, nodeTestKey(n.ID), string(raw), time.Hour); err != nil {
				t.Fatal(err)
			}

			loaded := s.loadNodeTest(ctx, n)
			if loaded != nil {
				if loaded.Status != "unknown" {
					t.Fatalf("loadNodeTest(unbound) status = %q, want unknown (full=%+v)", loaded.Status, loaded)
				}
				if strings.Contains(loaded.Why, "leaked-unbound-") {
					t.Fatalf("loadNodeTest(unbound) leaked original why=%q", loaded.Why)
				}
			}

			st := s.nodeObjectState(ctx, n, g)
			if st.Status != "unknown" {
				t.Fatalf("nodeObjectState(unbound) = %+v, want status=unknown", st)
			}
			if strings.Contains(st.Reason, "leaked-unbound-") {
				t.Fatalf("nodeObjectState(unbound) leaked original reason=%q", st.Reason)
			}

			// Direct computeNodeObjectState call must also reject unbound passed/failed verdicts.
			if tc.result.Status == "passed" || tc.result.Status == "failed" {
				direct := computeNodeObjectState(n, g, "ready", "", nodeObservation{}, false, &tc.result, time.Now(), false)
				if direct.Status != "unknown" {
					t.Fatalf("computeNodeObjectState(unbound %s) = %+v, want status=unknown", tc.result.Status, direct)
				}
			}

			adminUser, err := s.Store.Ent.User.Get(ctx, 1)
			if err != nil {
				t.Fatalf("get admin user: %v", err)
			}
			objCtx, code, errCode, err := s.buildObjectContext(ctx, objectRef{Type: "node", ID: n.ID}, adminUser, true)
			if err != nil || code != 200 || errCode != "" || objCtx == nil {
				t.Fatalf("buildObjectContext failed: code=%d errCode=%q err=%v", code, errCode, err)
			}
			if objCtx.State.Status != "unknown" {
				t.Fatalf("buildObjectContext.State = %+v, want status=unknown", objCtx.State)
			}
			if objCtx.Reach.Probe != "unknown" {
				t.Fatalf("buildObjectContext.Reach.Probe = %q, want unknown", objCtx.Reach.Probe)
			}
			if strings.Contains(objCtx.Reach.ProbeReason, "leaked-unbound-") {
				t.Fatalf("buildObjectContext.Reach.ProbeReason leaked original why=%q", objCtx.Reach.ProbeReason)
			}
		})
	}
}

func TestPostW5SourceInvariants(t *testing.T) {
	t.Run("object_context_dead_branch_removed", func(t *testing.T) {
		data, err := os.ReadFile("object_context.go")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `if isAdmin && obs.Source == "test"`) {
			t.Fatal("object_context.go still contains unreachable `if isAdmin && obs.Source == \"test\"` branch")
		}
	})

	t.Run("stale_gate_test_no_sleep_poll", func(t *testing.T) {
		data, err := os.ReadFile("node_probe_stale_gate_repro_test.go")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "time.Sleep(") {
			t.Fatal("node_probe_stale_gate_repro_test.go still uses time.Sleep polling")
		}
	})

	t.Run("gate_online_ttl_single_helper", func(t *testing.T) {
		for _, file := range []string{"node_probe_results.go", "object_state.go"} {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			src := string(data)
			if strings.Contains(src, "> gateOnlineTTL") || strings.Contains(src, ">= gateOnlineTTL") {
				t.Fatalf("%s still compares gateOnlineTTL inline instead of calling gateOfflineAt", file)
			}
		}
	})

	t.Run("candidate_decode_uses_caller_ctx", func(t *testing.T) {
		data, err := os.ReadFile("node_probe_results.go")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "decodeStoredNodeTest(context.Background()") {
			t.Fatal("node_probe_results.go still passes context.Background() to decodeStoredNodeTest")
		}
	})
}

func TestPostW5QuotaForecastZeroDailyDoesNotWarn(t *testing.T) {
	f := newScenarioFixture(t)
	now := time.Now().UTC()
	// Used=6000/10000 (60% < 80% warn threshold) with daily=0 must NOT warn.
	seedGateQuotaUsage(t, f.s, f.gateD.ID, now, 10000, 6000, 0, 5)
	w := f.admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
	}
	var adv contracts.ScenarioAdvisor
	if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
		t.Fatal(err)
	}
	for _, a := range adv.Assets {
		if a.Kind == "gate" && a.ID == f.gateD.ID {
			if a.Role == contracts.AssetRoleQuotaProtected || slices.Contains(a.Badges, "配额预警") || slices.Contains(a.Badges, "配额告急") {
				t.Fatalf("gateD with used=60%% and daily=0 unexpectedly warned: %+v", a)
			}
			return
		}
	}
	t.Fatalf("gateD %d missing from advisor assets", f.gateD.ID)
}

type captureCtxHandler struct {
	slog.Handler
	gotCtx context.Context
}

func (h *captureCtxHandler) Handle(ctx context.Context, r slog.Record) error {
	h.gotCtx = ctx
	return h.Handler.Handle(ctx, r)
}

func TestPostW5GateOfflineAtBoundary(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	mkGate := func(seen time.Time) *ent.Gate {
		return &ent.Gate{Status: gate.StatusActive, LastSeenAt: &seen, ConfigRevision: 1, AppliedRevision: 1}
	}
	if gateOfflineAt(nil, now) != true {
		t.Fatal("nil gate must be offline")
	}
	if gateOfflineAt(&ent.Gate{Status: gate.StatusActive}, now) != true {
		t.Fatal("gate with nil LastSeenAt must be offline")
	}
	if g := mkGate(now.Add(-(gateOnlineTTL - time.Nanosecond))); gateOfflineAt(g, now) || gateBlockOf(g, now, false) != "" {
		t.Fatalf("gate at TTL-1ns must be online, got offline=%v block=%q", gateOfflineAt(g, now), gateBlockOf(g, now, false))
	}
	if g := mkGate(now.Add(-gateOnlineTTL)); !gateOfflineAt(g, now) || gateBlockOf(g, now, false) != "offline" {
		t.Fatalf("gate at exact TTL must be offline, got offline=%v block=%q", gateOfflineAt(g, now), gateBlockOf(g, now, false))
	}
	if g := mkGate(now.Add(-(gateOnlineTTL + time.Nanosecond))); !gateOfflineAt(g, now) || gateBlockOf(g, now, false) != "offline" {
		t.Fatalf("gate at TTL+1ns must be offline, got offline=%v block=%q", gateOfflineAt(g, now), gateBlockOf(g, now, false))
	}
}

func TestPostW5CandidateNodeTestFromPropagatesCtx(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(t.Context(), ctxKey{}, "trace-sentinel-w5")
	var buf strings.Builder
	h := &captureCtxHandler{Handler: slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})}
	orig := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(orig) })

	n := &ent.Node{ID: 42}
	cand := &ent.EdgeCandidate{Code: "cf-1", Addr: "198.51.100.1", Port: 443, State: "active"}
	if got := candidateNodeTestFrom(ctx, n, cand, "binding-1", "{corrupt"); got != nil {
		t.Fatalf("candidateNodeTestFrom(corrupt) = %+v, want nil", got)
	}
	if h.gotCtx == nil || h.gotCtx.Value(ctxKey{}) != "trace-sentinel-w5" {
		t.Fatalf("decodeStoredNodeTest did not receive caller ctx, got=%v", h.gotCtx)
	}
	if !strings.Contains(buf.String(), "candidateNodeTestFrom decode failed") {
		t.Fatalf("expected decode failed log, got: %s", buf.String())
	}
}

func TestPostW5QuotaForecastMonthEndAndZeroDaily(t *testing.T) {
	cases := []struct {
		name      string
		fixedNow  time.Time
		dailyMode string
		wantWarn  bool
	}{
		{name: "last_hour_zero_daily", fixedNow: time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC), dailyMode: "zero", wantWarn: false},
		{name: "last_hour_extrapolated", fixedNow: time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC), dailyMode: "warn", wantWarn: true},
		{name: "last_second_extrapolated", fixedNow: time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC), dailyMode: "warn", wantWarn: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newScenarioFixture(t)
			ctx := t.Context()
			f.s.hooks.advisorNow = func() time.Time { return tc.fixedNow }
			for _, gid := range []int{f.gateA.ID, f.gateB.ID, f.gateC.ID, f.gateD.ID} {
				f.s.Store.Ent.Gate.UpdateOneID(gid).SetLastSeenAt(tc.fixedNow).ExecX(ctx)
			}
			_, next := networkPeriod(tc.fixedNow, 1)
			remDays := next.Sub(tc.fixedNow).Hours() / 24.0
			var daily uint64
			if tc.dailyMode == "warn" {
				daily = uint64(math.Round(3000.0 / max(remDays, 1e-6)))
			}
			seedGateQuotaUsage(t, f.s, f.gateD.ID, tc.fixedNow, 10000, 6000, daily, 5)
			w := f.admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
			if w.Code != 200 {
				t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
			}
			var adv contracts.ScenarioAdvisor
			if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
				t.Fatal(err)
			}
			for _, a := range adv.Assets {
				if a.Kind == "gate" && a.ID == f.gateD.ID {
					gotWarn := a.Role == contracts.AssetRoleQuotaProtected && slices.Contains(a.Badges, "配额预警")
					if gotWarn != tc.wantWarn {
						t.Fatalf("gateD warn=%v want=%v (asset=%+v)", gotWarn, tc.wantWarn, a)
					}
					return
				}
			}
			t.Fatalf("gateD %d missing from advisor assets", f.gateD.ID)
		})
	}
}

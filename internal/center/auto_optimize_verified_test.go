package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/packages/laya"
)

func runStepVerified(t *testing.T, run any, idx int) string {
	t.Helper()
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatalf("marshal run: %v", err)
	}
	var obj struct {
		Status string `json:"status"`
		Steps  []struct {
			Verified string `json:"verified"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatalf("unmarshal run: %v", err)
	}
	if idx >= len(obj.Steps) {
		t.Fatalf("step index %d out of range (len=%d, raw=%s)", idx, len(obj.Steps), string(b))
	}
	return obj.Steps[idx].Verified
}

func assertHTTPVerified(t *testing.T, admin *testClient, runID, want string) {
	t.Helper()
	runsResp := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/runs?limit=10", nil, 200)
	runsSlice, _ := runsResp["runs"].([]any)
	foundRuns := false
	for _, item := range runsSlice {
		m, _ := item.(map[string]any)
		if m["id"] == runID {
			foundRuns = true
			if got := runStepVerified(t, m, 0); got != want {
				t.Errorf("/runs run=%s steps[0].verified = %q, want %q", runID, got, want)
			}
		}
	}
	if !foundRuns {
		t.Errorf("/runs missing run id=%s", runID)
	}

	overviewResp := mustJSON(t, admin, "GET", "/api/v1/admin/auto-optimize/overview", nil, 200)
	runsGroup, _ := overviewResp["runs"].(map[string]any)
	executedSlice, _ := runsGroup["executed"].([]any)
	foundOverview := false
	for _, item := range executedSlice {
		m, _ := item.(map[string]any)
		if m["id"] == runID {
			foundOverview = true
			if got := runStepVerified(t, m, 0); got != want {
				t.Errorf("/overview run=%s steps[0].verified = %q, want %q", runID, got, want)
			}
		}
	}
	if !foundOverview {
		t.Errorf("/overview runs.executed missing run id=%s", runID)
	}
}

func TestAutoOptimizeVerifiedShadowAdoptUnmeasured(t *testing.T) {
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	layaSrv := opsLayaSequence(t, "suspicious", "normal")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
	setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
		c.HourlyLimit = 10
		c.TargetCooldownMinutes = 5
	})

	steps := []DraftStep{{Action: "edge.pool.adopt_candidate", Title: "采纳优选候选", Args: map[string]any{
		"edge_pool_id": float64(pool.ID), "addr": "104.16.8.20", "port": float64(2053), "state": "shadow",
	}}}
	r, d := makeAutoDraft(t, s, n.GateID, steps, "run-verified-shadow")
	s.runAutoOptimize(ctx, r, d)

	runs, err := s.listAutoOptimizeRuns(ctx, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if runs[0].Status != "applied" {
		t.Fatalf("expected applied, got %s (reason=%s)", runs[0].Status, runs[0].Reason)
	}
	if got := runStepVerified(t, runs[0], 0); got != "unmeasured" {
		t.Errorf("steps[0].verified = %q, want %q", got, "unmeasured")
	}
	assertHTTPVerified(t, admin, runs[0].ID, "unmeasured")
}

func TestAutoOptimizeVerifiedPromoteActiveMeasured(t *testing.T) {
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	layaSrv := opsLayaSequence(t, "suspicious", "normal")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
	stubDeployedProbe(t, s, func(ctx context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 9}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	})
	setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
		c.HourlyLimit = 10
		c.TargetCooldownMinutes = 5
	})

	cand := s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).SetCode("d0020001").SetAddr("104.16.8.21").SetLabel("e2").
		SetState(edgecandidate.StateShadow).SetQuarantineCount(1).SetStateReason("shadow-init").SaveX(ctx)
	seedEdgeDraftProbe(t, s, n, cand, "failed", 0)

	steps := []DraftStep{{Action: "edge.pool.adopt_candidate", Title: "晋升优选候选", Args: map[string]any{
		"edge_pool_id": float64(pool.ID), "candidate_code": cand.Code, "state": "active",
	}}}
	r, d := makeAutoDraft(t, s, n.GateID, steps, "run-verified-active")
	s.runAutoOptimize(ctx, r, d)

	runs, err := s.listAutoOptimizeRuns(ctx, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if runs[0].Status != "applied" {
		t.Fatalf("expected applied, got %s (reason=%s)", runs[0].Status, runs[0].Reason)
	}
	if got := runStepVerified(t, runs[0], 0); got != "measured" {
		t.Errorf("steps[0].verified = %q, want %q", got, "measured")
	}
	assertHTTPVerified(t, admin, runs[0].ID, "measured")
}

func TestAutoOptimizeVerifiedHostRepairMeasured(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	var retestOK atomic.Bool
	layaSrv := opsLayaByFlag(t, &retestOK)
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
	g := pairFakeGate(t, admin)
	seedGateCongestion(t, s, int(g.id), "cubic+fq")
	setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
		c.HourlyLimit = 10
		c.TargetCooldownMinutes = 5
	})
	stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
		next, _ := st.Args["value"].(string)
		retestOK.Store(next == "bbr")
		return func(context.Context) error { retestOK.Store(false); return nil }, nil
	})

	steps := []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{
		"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr",
	}}}
	r, d := makeAutoDraft(t, s, int(g.id), steps, "run-verified-host")
	s.runAutoOptimize(ctx, r, d)

	runs, err := s.listAutoOptimizeRuns(ctx, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if runs[0].Status != "applied" {
		t.Fatalf("expected applied, got %s (reason=%s)", runs[0].Status, runs[0].Reason)
	}
	if got := runStepVerified(t, runs[0], 0); got != "measured" {
		t.Errorf("steps[0].verified = %q, want %q", got, "measured")
	}
	assertHTTPVerified(t, admin, runs[0].ID, "measured")
}

func TestAutoOptimizeVerifiedGrantAfterClose(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := withTrace(t.Context(), randomHex(16))
	token, _, err := s.mintOptimizeGrant(ctx, s.Store, "run-after-close")
	if err != nil {
		t.Fatalf("mintOptimizeGrant: %v", err)
	}
	if _, ok := s.optimizeRunForToken(ctx, token); !ok {
		t.Fatalf("expected valid grant before close")
	}

	// 验证 optimizeRunForToken 尊重 storeSnapshot() 的 storeClosed 标记，而非直读 s.Store.KV。
	s.state.Lock()
	s.storeClosed = true
	s.state.Unlock()
	if _, ok := s.optimizeRunForToken(ctx, token); ok {
		t.Errorf("optimizeRunForToken returned true while storeClosed=true (bypassed storeSnapshot)")
	}
	s.state.Lock()
	s.storeClosed = false
	s.state.Unlock()

	s.Close()
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("optimizeRunForToken panicked after Close: %v", rec)
		}
	}()
	if _, ok := s.optimizeRunForToken(ctx, token); ok {
		t.Fatalf("optimizeRunForToken returned true after Close")
	}
}

func assertAuditTaskFailure(t *testing.T, s *Server, wantSubstr string) {
	t.Helper()
	s.tasks.mu.Lock()
	fail, ok := s.tasks.failing["auto-optimize-audit"]
	s.tasks.mu.Unlock()
	if !ok {
		t.Errorf("expected s.tasks.failing[\"auto-optimize-audit\"] to be recorded")
		return
	}
	if wantSubstr != "" && !strings.Contains(fail.msg, wantSubstr) {
		t.Errorf("s.tasks.failing[\"auto-optimize-audit\"].msg = %q, want substring %q", fail.msg, wantSubstr)
	}
}

func TestAutoOptimizeAuditFailureSurfaced(t *testing.T) {
	t.Run("store_closed_snapshot", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		s.state.Lock()
		s.storeClosed = true
		s.state.Unlock()
		defer func() {
			s.state.Lock()
			s.storeClosed = false
			s.state.Unlock()
		}()

		run := &autoOptimizeRun{ID: "run-closed", DraftID: "dr-closed", Target: "gate:1", TraceID: "tr-closed"}
		err := s.saveBlockedRun(ctx, run, "额度已满")
		if err == nil || !strings.Contains(run.Reason, "额度已满") || !strings.Contains(run.Reason, "审计记录写入失败") || !strings.Contains(run.Reason, errStoreClosed.Error()) {
			t.Errorf("saveBlockedRun with closed snapshot: err=%v reason=%q", err, run.Reason)
		}
		assertAuditTaskFailure(t, s, errStoreClosed.Error())
	})

	t.Run("ent_close", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		if err := s.Store.Ent.Close(); err != nil {
			t.Fatalf("close ent: %v", err)
		}

		runBlocked := &autoOptimizeRun{ID: "run-blk", DraftID: "dr-blk", Target: "gate:1", TraceID: "tr-blk"}
		err := s.saveBlockedRun(ctx, runBlocked, "额度已满")
		if err == nil || !strings.Contains(runBlocked.Reason, "额度已满") || !strings.Contains(runBlocked.Reason, "审计记录写入失败") {
			t.Errorf("saveBlockedRun after Ent.Close: err=%v reason=%q", err, runBlocked.Reason)
		}
		assertAuditTaskFailure(t, s, "")

		runApplied := &autoOptimizeRun{ID: "run-app", DraftID: "dr-app", Target: "gate:1", TraceID: "tr-app"}
		if appErr := s.classifyAutoOptimizeResult(ctx, runApplied, draftExecResult{RejudgeNote: "复测通过"}, nil, "tr-app", "dr-app", nil); appErr != nil {
			t.Errorf("classifyAutoOptimizeResult(applied) unexpected err=%v", appErr)
		}
		if runApplied.Status != autoOptimizeStatusApplied || !strings.Contains(runApplied.Reason, "复测通过") || !strings.Contains(runApplied.Reason, "审计记录写入失败") {
			t.Errorf("classifyAutoOptimizeResult(applied): status=%q reason=%q", runApplied.Status, runApplied.Reason)
		}

		runRoll := &autoOptimizeRun{ID: "run-roll", DraftID: "dr-roll", Target: "gate:1", TraceID: "tr-roll"}
		if rollErr := s.classifyAutoOptimizeResult(ctx, runRoll, draftExecResult{}, errors.New("retest boom"), "tr-roll", "dr-roll", nil); rollErr == nil || rollErr.Error() != "retest boom" {
			t.Errorf("classifyAutoOptimizeResult(rollback) err=%v, want retest boom", rollErr)
		}
		if runRoll.Status != autoOptimizeStatusRolledBack || !strings.Contains(runRoll.Reason, "retest boom") || !strings.Contains(runRoll.Reason, "审计记录写入失败") {
			t.Errorf("classifyAutoOptimizeResult(rollback): status=%q reason=%q", runRoll.Status, runRoll.Reason)
		}
	})
}

func TestRetestHostDraftStructuredOutcome(t *testing.T) {
	newDraft := func(gid int) *Draft {
		return &Draft{GateID: gid, Steps: []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}}
	}
	newLaya := func(t *testing.T, choice string, conf float64) *httptest.Server {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.Path, "/api/version"):
				_, _ = w.Write([]byte(`{"version":"` + strings.TrimPrefix(laya.OllayaVersion, "v") + `"}`))
			case strings.Contains(r.URL.Path, "/api/show"):
				_, _ = w.Write([]byte(`{"digest":"` + laya.ModelManifestSHA256 + `"}`))
			default:
				_, _ = fmt.Fprintf(w, `{"answers":{"category":{"choice":%q,"confidence":%.2f}}}`, choice, conf)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	cases := []struct {
		name        string
		choice      string
		conf        float64
		unavailable bool
		wantOutcome retestOutcome
		wantVerif   string
		wantReason  string
	}{
		{name: "normal_measured", choice: "normal", conf: 0.9, wantOutcome: retestOutcomeMeasured, wantVerif: draftStepMeasured},
		{name: "suspicious_needed_failed", choice: "suspicious", conf: 0.9, wantOutcome: retestOutcomeFailed, wantReason: "执行后仍然需要处理，没有改善"},
		{name: "low_confidence_normal_failed", choice: "normal", conf: 0.4, wantOutcome: retestOutcomeFailed},
		{name: "laya_unavailable_failed", choice: "normal", conf: 0.9, unavailable: true, wantOutcome: retestOutcomeFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			g := pairFakeGate(t, admin)
			seedGateCongestion(t, s, int(g.id), "cubic+fq")
			srv := newLaya(t, tc.choice, tc.conf)
			saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": srv.URL, "model": "observer"})
			if tc.unavailable {
				srv.Close()
			}
			d := newDraft(int(g.id))
			outcome, reason := s.evalHostDraftRetest(t.Context(), d)
			if outcome != tc.wantOutcome {
				t.Fatalf("outcome=%q want=%q (reason=%q)", outcome, tc.wantOutcome, reason)
			}
			if d.Steps[0].Verified != tc.wantVerif {
				t.Errorf("verified=%q want=%q", d.Steps[0].Verified, tc.wantVerif)
			}
			if tc.wantReason != "" && reason != tc.wantReason {
				t.Errorf("reason=%q want=%q", reason, tc.wantReason)
			}
		})
	}
	if isVerdictNotNeeded(nil) ||
		isVerdictNotNeeded(&Verdict{Category: "unknown", Outcome: "not_needed", Confidence: 0.9, Threshold: 0.7}) ||
		isVerdictNotNeeded(&Verdict{Category: "normal", Outcome: "unknown", Confidence: 0.9, Threshold: 0.7}) ||
		isVerdictNotNeeded(&Verdict{Category: "normal", Outcome: "not_needed", Confidence: 0.4, Threshold: 0.7}) ||
		isVerdictNotNeeded(&Verdict{Category: "suspicious", Outcome: "needed", Confidence: 0.9, Threshold: 0.7}) ||
		!isVerdictNotNeeded(&Verdict{Category: "normal", Outcome: "not_needed", Confidence: 0.9, Threshold: 0.7}) {
		t.Errorf("isVerdictNotNeeded predicate mismatch")
	}
}

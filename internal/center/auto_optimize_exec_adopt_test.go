package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

func opsLayaSequence(t *testing.T, choices ...string) *httptest.Server {
	t.Helper()
	var idx atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/api/version"):
			_, _ = w.Write([]byte(`{"version":"` + strings.TrimPrefix(laya.OllayaVersion, "v") + `"}`))
		case strings.Contains(r.URL.Path, "/api/show"):
			_, _ = w.Write([]byte(`{"digest":"` + laya.ModelManifestSHA256 + `"}`))
		default:
			i := int(idx.Add(1) - 1)
			choice := choices[len(choices)-1]
			if i < len(choices) {
				choice = choices[i]
			}
			_, _ = w.Write([]byte(`{"answers":{"category":{"choice":"` + choice + `","confidence":0.9}}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAutoOptimizeExecAdoptAppliedAndRevoke(t *testing.T) {
	t.Run("created_candidate_applied_and_revoked", func(t *testing.T) {
		s, admin, n, pool := edgeDraftFixture(t)
		ctx := t.Context()
		layaSrv := opsLayaSequence(t, "suspicious", "normal")
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) { c.HourlyLimit = 10; c.TargetCooldownMinutes = 5 })

		steps := []DraftStep{{Action: "edge.pool.adopt_candidate", Title: "采纳优选候选", Args: map[string]any{
			"edge_pool_id": float64(pool.ID), "addr": "104.16.8.10", "port": float64(2053), "state": "shadow",
		}}}
		r, d := makeAutoDraft(t, s, n.GateID, steps, "run-adopt-new")
		s.runAutoOptimize(ctx, r, d)

		runs, err := s.listAutoOptimizeRuns(ctx, 10)
		if err != nil || len(runs) != 1 {
			t.Fatalf("runs=%+v err=%v", runs, err)
		}
		run := runs[0]
		if run.Status != "applied" {
			t.Fatalf("expected applied, got %s (reason=%s)", run.Status, run.Reason)
		}
		if len(run.Inverse) != 1 || run.Inverse[0].Action != "edge.pool.unadopt_candidate" {
			t.Fatalf("unexpected inverse: %+v", run.Inverse)
		}
		cand, err := s.Store.Ent.EdgeCandidate.Query().
			Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.AddrEQ("104.16.8.10"), edgecandidate.PortEQ(2053)).
			Only(ctx)
		if err != nil || cand.State != edgecandidate.StateShadow {
			t.Fatalf("adopted candidate=%+v err=%v", cand, err)
		}
		rec, err := s.loadAutoOptimizeAdoption(ctx, run.ID, pool.ID, cand.Code)
		if err != nil || !rec.Created || rec.AdoptedState != contracts.EdgeCandidateShadow {
			t.Fatalf("adoption record=%+v err=%v", rec, err)
		}

		// 模拟池 revision 事后变化后一键撤销仍应成功。
		s.Store.Ent.EdgePool.UpdateOneID(pool.ID).AddRevision(4).ExecX(ctx)
		res := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+run.ID+"/revoke", nil, 200)
		if res["status"] != "revoked" {
			t.Fatalf("revoke status=%v res=%+v", res["status"], res)
		}
		if exists, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.IDEQ(cand.ID)).Exist(ctx); err != nil || exists {
			t.Fatalf("created candidate should be deleted after revoke: exists=%v err=%v", exists, err)
		}
		if _, err := s.loadAutoOptimizeAdoption(ctx, run.ID, pool.ID, cand.Code); !ent.IsNotFound(err) {
			t.Fatalf("adoption record should be deleted after revoke, got %v", err)
		}
	})

	t.Run("existing_candidate_applied_and_revoked", func(t *testing.T) {
		s, admin, n, pool := edgeDraftFixture(t)
		ctx := t.Context()
		layaSrv := opsLayaSequence(t, "suspicious", "normal")
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		stubDeployedProbe(t, s, func(ctx context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
			return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 9}, UDP: nodeprobe.Check{Status: "passed"}}, nil
		})
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) { c.HourlyLimit = 10; c.TargetCooldownMinutes = 5 })

		cand := s.Store.Ent.EdgeCandidate.Create().
			SetPoolID(pool.ID).SetCode("d0010001").SetAddr("104.16.8.11").SetLabel("e1").
			SetState(edgecandidate.StateShadow).SetQuarantineCount(1).SetStateReason("shadow-init").SaveX(ctx)
		seedEdgeDraftProbe(t, s, n, cand, "failed", 0)

		steps := []DraftStep{{Action: "edge.pool.adopt_candidate", Title: "晋升优选候选", Args: map[string]any{
			"edge_pool_id": float64(pool.ID), "candidate_code": cand.Code, "state": "active",
		}}}
		r, d := makeAutoDraft(t, s, n.GateID, steps, "run-adopt-exist")
		s.runAutoOptimize(ctx, r, d)

		runs, err := s.listAutoOptimizeRuns(ctx, 10)
		if err != nil || len(runs) != 1 || runs[0].Status != "applied" {
			t.Fatalf("runs=%+v err=%v", runs, err)
		}
		run := runs[0]
		if got := s.Store.Ent.EdgeCandidate.GetX(ctx, cand.ID); got.State != edgecandidate.StateActive {
			t.Fatalf("expected active after adopt, got %s", got.State)
		}
		rec, err := s.loadAutoOptimizeAdoption(ctx, run.ID, pool.ID, cand.Code)
		if err != nil || rec.Created || rec.PrevState != contracts.EdgeCandidateShadow || rec.PrevQuarantineCount != 1 || rec.PrevStateReason != "shadow-init" {
			t.Fatalf("unexpected adoption record: %+v err=%v", rec, err)
		}

		res := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+run.ID+"/revoke", nil, 200)
		if res["status"] != "revoked" {
			t.Fatalf("revoke status=%v", res["status"])
		}
		restored := s.Store.Ent.EdgeCandidate.GetX(ctx, cand.ID)
		if restored.State != edgecandidate.StateShadow || restored.QuarantineCount != 1 || restored.StateReason != "shadow-init" {
			t.Fatalf("restored mismatch: state=%s q=%d reason=%q", restored.State, restored.QuarantineCount, restored.StateReason)
		}
	})
}

func TestAutoOptimizeExecAdoptRetestFailureRollsBack(t *testing.T) {
	t.Run("created_candidate_undo_closure_deletes", func(t *testing.T) {
		// retestEdgeDraft 对仅进入 shadow 探索池且不切换活跃节点的新建候选直接放行，
		// 因此新建候选的执行中撤回闭包通过 planEdgeChange + execEdgeChange + undo(ctx) 实测。
		s, _, n, pool := edgeDraftFixture(t)
		ctx := t.Context()
		actor, err := s.systemActor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		st := &DraftStep{Action: "edge.pool.adopt_candidate", Title: "采纳优选候选", Args: map[string]any{
			"edge_pool_id": float64(pool.ID), "node_id": float64(n.ID), "addr": "104.16.8.20", "state": "shadow",
		}}
		if err := planEdgeChange(ctx, s, newPlanCtx("dsh"), st); err != nil {
			t.Fatalf("planEdgeChange failed: %v", err)
		}
		undo, err := execEdgeChange(ctx, s, &execCtx{actor: actor, created: map[string]int{}, tags: map[string]string{}}, st)
		if err != nil || undo == nil {
			t.Fatalf("execEdgeChange err=%v undoNil=%v", err, undo == nil)
		}
		if exists, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.AddrEQ("104.16.8.20")).Exist(ctx); err != nil || !exists {
			t.Fatalf("created candidate missing before undo: exists=%v err=%v", exists, err)
		}
		if err := undo(ctx); err != nil {
			t.Fatalf("undo closure failed: %v", err)
		}
		if exists, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.AddrEQ("104.16.8.20")).Exist(ctx); err != nil || exists {
			t.Fatalf("created candidate still exists after undo: exists=%v err=%v", exists, err)
		}
	})

	t.Run("existing_candidate_rolled_back", func(t *testing.T) {
		s, admin, n, pool := edgeDraftFixture(t)
		ctx := t.Context()
		layaSrv := opsLayaSequence(t, "suspicious", "suspicious")
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		stubDeployedProbe(t, s, func(ctx context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
			return nodeprobe.Result{TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "not_applicable"}}, nil
		})
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
			c.HourlyLimit = 10
			c.TargetCooldownMinutes = 5
			c.CircuitThreshold = 2
		})
		cand := s.Store.Ent.EdgeCandidate.Create().
			SetPoolID(pool.ID).SetCode("d0020001").SetAddr("104.16.8.21").SetLabel("e2").
			SetState(edgecandidate.StateShadow).SetQuarantineCount(2).SetStateReason("rb-shadow").SaveX(ctx)

		steps := []DraftStep{{Action: "edge.pool.adopt_candidate", Title: "晋升优选候选", Args: map[string]any{
			"edge_pool_id": float64(pool.ID), "candidate_code": cand.Code, "state": "active",
		}}}
		r, d := makeAutoDraft(t, s, n.GateID, steps, "run-adopt-rb-exist")
		s.runAutoOptimize(ctx, r, d)

		runs, _ := s.listAutoOptimizeRuns(ctx, 10)
		if len(runs) != 1 || runs[0].Status != "rolled_back" {
			t.Fatalf("expected rolled_back, got %+v", runs)
		}
		got := s.Store.Ent.EdgeCandidate.GetX(ctx, cand.ID)
		if got.State != edgecandidate.StateShadow || got.QuarantineCount != 2 || got.StateReason != "rb-shadow" {
			t.Fatalf("restored mismatch: state=%s q=%d reason=%q", got.State, got.QuarantineCount, got.StateReason)
		}
		cs, err := s.autoOptimizeCircuit(ctx)
		if err != nil || cs.ConsecutiveFailures != 1 {
			t.Fatalf("circuit=%+v err=%v, want ConsecutiveFailures=1", cs, err)
		}
	})
}

func TestAutoOptimizeExecAdoptBlocksNonPublic(t *testing.T) {
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	layaSrv := opsLayaSequence(t, "suspicious", "normal")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
	setAutoOptimizeMode(t, s, "auto", nil)

	steps := []DraftStep{{Action: "edge.pool.adopt_candidate", Title: "采纳内网候选", Args: map[string]any{
		"edge_pool_id": float64(pool.ID), "addr": "10.0.0.5", "state": "shadow",
	}}}
	r, d := makeAutoDraft(t, s, n.GateID, steps, "run-adopt-priv")
	s.runAutoOptimize(ctx, r, d)

	runs, _ := s.listAutoOptimizeRuns(ctx, 10)
	if len(runs) != 1 || runs[0].Status != "blocked" || !strings.Contains(runs[0].Reason, "公网") {
		t.Fatalf("expected non-public blocked, got %+v", runs)
	}
	if exists, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.AddrEQ("10.0.0.5")).Exist(ctx); err != nil || exists {
		t.Fatalf("private candidate should not be created: exists=%v err=%v", exists, err)
	}
}

func TestAutoOptimizeExecOverviewCountsRevokeFailed(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "rf-1", Mode: "auto", Status: "revoke_failed", Target: "pool:1", CreatedAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: "unk-1", Mode: "auto", Status: "unexpected_status", Target: "pool:1", CreatedAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizePoolCounts = func(ctx context.Context, now time.Time, minIndependent int) ([]poolGroupCount, error) {
		return []poolGroupCount{}, nil
	}
	w := admin.do("GET", "/api/v1/admin/auto-optimize/overview", nil, nil)
	if w.Code != 200 {
		t.Fatalf("overview status=%d: %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	counts := body["counts_24h"].(map[string]any)
	if counts["revoke_failed"] != float64(1) {
		t.Fatalf("counts_24h=%v, want revoke_failed=1", counts)
	}
}

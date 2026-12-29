package center

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func seedAdoptionFixture(t *testing.T, s *Server, rec autoOptimizeAdoption) {
	t.Helper()
	if rec.AdoptedAt.IsZero() {
		rec.AdoptedAt = time.Now().UTC()
	}
	dataMap, err := autoOptimizeToMap(rec)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Resource.Create().
		SetKind(autoOptimizeAdoptionKind).
		SetKey(autoOptimizeAdoptionKey(rec.RunID, rec.PoolID, rec.Code)).
		SetData(dataMap).
		SetCreatedAt(rec.AdoptedAt).
		ExecX(t.Context())
}

func planAndExecUnadopt(t *testing.T, s *Server, args map[string]any) (func() error, error) {
	t.Helper()
	ctx := t.Context()
	st := &DraftStep{Action: "edge.pool.unadopt_candidate", Args: args}
	if err := planEdgeUnadoptCandidate(ctx, s, newPlanCtx("dsh"), st); err != nil {
		return nil, err
	}
	undo, err := execEdgeUnadoptCandidate(ctx, s, &execCtx{}, st)
	if err != nil {
		return nil, err
	}
	if undo == nil {
		return nil, nil
	}
	return func() error { return undo(ctx) }, nil
}

func TestAutoOptimizeUnadoptRejectsForeignOrMissingRecord(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	cand := s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).SetCode("c0010001").SetAddr("104.16.3.1").SetLabel("u1").
		SetState(edgecandidate.StateShadow).SaveX(ctx)
	revBefore := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision

	// 没有任何采纳记录。
	_, err := planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-none", "edge_pool_id": float64(pool.ID), "candidate_code": cand.Code,
	})
	var ge *edgeGuardError
	if !errors.As(err, &ge) || ge.Code != "edge_unadopt_not_from_run" || !strings.Contains(ge.Message, "只能撤回同一次自优化运行采纳的候选") {
		t.Fatalf("missing record err=%v, want edge_unadopt_not_from_run", err)
	}

	// 记录属于另一个 run_id。
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-other", PoolID: pool.ID, Code: cand.Code, Created: true,
		AdoptedState: contracts.EdgeCandidateShadow,
	})
	_, err = planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-mine", "edge_pool_id": float64(pool.ID), "candidate_code": cand.Code,
	})
	if !errors.As(err, &ge) || ge.Code != "edge_unadopt_not_from_run" || !strings.Contains(ge.Message, "只能撤回同一次自优化运行采纳的候选") {
		t.Fatalf("foreign run err=%v, want edge_unadopt_not_from_run", err)
	}

	// 候选与池 revision 均未变动。
	if got := s.Store.Ent.EdgeCandidate.GetX(ctx, cand.ID); got.State != edgecandidate.StateShadow {
		t.Fatalf("candidate state changed to %s", got.State)
	}
	if rev := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision; rev != revBefore {
		t.Fatalf("pool revision changed: %d -> %d", revBefore, rev)
	}
}

func TestAutoOptimizeUnadoptRejectsStateChanged(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	// 采纳后从 shadow 自动晋升为 active。
	cand := s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).SetCode("c0020001").SetAddr("104.16.3.2").SetLabel("u2").
		SetState(edgecandidate.StateActive).SaveX(ctx)
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-state-1", PoolID: pool.ID, Code: cand.Code, Created: true,
		AdoptedState: contracts.EdgeCandidateShadow,
	})
	revBefore := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision

	_, err := planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-state-1", "edge_pool_id": float64(pool.ID), "candidate_code": cand.Code,
	})
	var ge *edgeGuardError
	if !errors.As(err, &ge) || ge.Code != "edge_unadopt_state_changed" {
		t.Fatalf("state changed (promoted) err=%v, want edge_unadopt_state_changed", err)
	}

	// 采纳后被隔离。
	cand.Update().SetState(edgecandidate.StateQuarantined).ExecX(ctx)
	_, err = planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-state-1", "edge_pool_id": float64(pool.ID), "candidate_code": cand.Code,
	})
	if !errors.As(err, &ge) || ge.Code != "edge_unadopt_state_changed" {
		t.Fatalf("state changed (quarantined) err=%v, want edge_unadopt_state_changed", err)
	}
	if rev := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision; rev != revBefore {
		t.Fatalf("pool revision changed: %d -> %d", revBefore, rev)
	}
}

func TestAutoOptimizeUnadoptProtectsLastActive(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	// 清掉 fixture 中的其他 active 候选，只保留唯一 active 候选。
	s.Store.Ent.EdgeCandidate.Delete().Where(edgecandidate.PoolIDEQ(pool.ID)).ExecX(ctx)
	only := s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).SetCode("c0030001").SetAddr("104.16.3.3").SetLabel("only").
		SetState(edgecandidate.StateActive).SaveX(ctx)
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-last-1", PoolID: pool.ID, Code: only.Code, Created: false,
		PrevState: contracts.EdgeCandidateShadow, AdoptedState: contracts.EdgeCandidateActive,
	})
	revBefore := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision

	_, err := planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-last-1", "edge_pool_id": float64(pool.ID), "candidate_code": only.Code,
	})
	var ge *edgeGuardError
	if !errors.As(err, &ge) || ge.Code != "edge_last_active_protected" || ge.Message != "入口池至少要保留一个活跃候选" {
		t.Fatalf("last active err=%v, want edge_last_active_protected", err)
	}
	if got := s.Store.Ent.EdgeCandidate.GetX(ctx, only.ID); got.State != edgecandidate.StateActive {
		t.Fatalf("only active candidate state changed to %s", got.State)
	}
	if rev := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision; rev != revBefore {
		t.Fatalf("pool revision changed: %d -> %d", revBefore, rev)
	}
}

func TestAutoOptimizeUnadoptCreatedCandidateDeletesRecord(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	cand := s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).SetCode("c0040001").SetAddr("104.16.3.4").SetPort(2053).SetLabel("new").
		SetState(edgecandidate.StateShadow).SetSource("draft").SaveX(ctx)
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-created-1", PoolID: pool.ID, Code: cand.Code, Created: true,
		AdoptedState: contracts.EdgeCandidateShadow,
	})
	// 模拟采纳后池 revision 又被其他操作修改过：unadopt 仍应基于当前 revision 成功撤回。
	s.Store.Ent.EdgePool.UpdateOneID(pool.ID).AddRevision(5).ExecX(ctx)
	revBefore := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision

	undo, err := planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-created-1", "edge_pool_id": float64(pool.ID), "addr": "104.16.3.4", "port": float64(2053),
	})
	if err != nil {
		t.Fatalf("unadopt created failed: %v", err)
	}
	if undo != nil {
		t.Fatalf("expected nil undo for deleted created candidate")
	}
	if exists, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.IDEQ(cand.ID)).Exist(ctx); err != nil || exists {
		t.Fatalf("created candidate still exists=%v err=%v", exists, err)
	}
	if _, err := s.loadAutoOptimizeAdoption(ctx, "run-created-1", pool.ID, cand.Code); !ent.IsNotFound(err) {
		t.Fatalf("adoption record should be deleted, got err=%v", err)
	}
	if rev := s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision; rev != revBefore+1 {
		t.Fatalf("pool revision=%d, want %d", rev, revBefore+1)
	}
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.unadopt")).CountX(ctx); n != 1 {
		t.Fatalf("expected 1 auto_optimize.unadopt audit, got %d", n)
	}
}

func TestAutoOptimizeUnadoptExistingCandidateRestoresSnapshot(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	cand := s.Store.Ent.EdgeCandidate.Create().
		SetPoolID(pool.ID).SetCode("c0050001").SetAddr("104.16.3.5").SetLabel("existing").
		SetState(edgecandidate.StateActive).SetQuarantineCount(0).SetStateReason("promoted").SaveX(ctx)
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-exist-1", PoolID: pool.ID, Code: cand.Code, Created: false,
		PrevState: contracts.EdgeCandidateShadow, PrevQuarantineCount: 2, PrevStateReason: "prev-shadow-reason",
		AdoptedState: contracts.EdgeCandidateActive,
	})
	// 池 revision 事后变更也应正常撤回。
	s.Store.Ent.EdgePool.UpdateOneID(pool.ID).AddRevision(3).ExecX(ctx)

	undo, err := planAndExecUnadopt(t, s, map[string]any{
		"run_id": "run-exist-1", "edge_pool_id": float64(pool.ID), "candidate_code": cand.Code,
	})
	if err != nil {
		t.Fatalf("unadopt existing failed: %v", err)
	}
	if undo == nil {
		t.Fatalf("expected non-nil undo for existing candidate")
	}
	got := s.Store.Ent.EdgeCandidate.GetX(ctx, cand.ID)
	if got.State != edgecandidate.StateShadow || got.QuarantineCount != 2 || got.StateReason != "prev-shadow-reason" {
		t.Fatalf("restored candidate mismatch: state=%s q=%d reason=%q", got.State, got.QuarantineCount, got.StateReason)
	}
	if _, err := s.loadAutoOptimizeAdoption(ctx, "run-exist-1", pool.ID, cand.Code); !ent.IsNotFound(err) {
		t.Fatalf("adoption record should be deleted, got err=%v", err)
	}
	// 执行 undo 应恢复回 active 且恢复采纳记录。
	if err := undo(); err != nil {
		t.Fatalf("undo unadopt failed: %v", err)
	}
	if after := s.Store.Ent.EdgeCandidate.GetX(ctx, cand.ID); after.State != edgecandidate.StateActive {
		t.Fatalf("expected candidate active after undo, got %s", after.State)
	}
	if rec, err := s.loadAutoOptimizeAdoption(ctx, "run-exist-1", pool.ID, cand.Code); err != nil || rec.RunID != "run-exist-1" {
		t.Fatalf("adoption record not restored after undo: rec=%+v err=%v", rec, err)
	}
}

func TestAutoOptimizeUnadoptPrunesExpiredAdoptions(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-old", PoolID: pool.ID, Code: "c0060001", Created: true,
		AdoptedState: contracts.EdgeCandidateShadow, AdoptedAt: now.Add(-31 * 24 * time.Hour),
	})
	seedAdoptionFixture(t, s, autoOptimizeAdoption{
		RunID: "run-fresh", PoolID: pool.ID, Code: "c0060002", Created: true,
		AdoptedState: contracts.EdgeCandidateShadow, AdoptedAt: now.Add(-time.Hour),
	})
	if err := s.pruneAutoOptimizeRuns(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n := s.Store.Ent.Resource.Query().Where(resource.KindEQ(autoOptimizeAdoptionKind)).CountX(ctx); n != 1 {
		t.Fatalf("expected 1 remaining adoption after prune, got %d", n)
	}
	if _, err := s.loadAutoOptimizeAdoption(ctx, "run-fresh", pool.ID, "c0060002"); err != nil {
		t.Fatalf("fresh adoption should remain: %v", err)
	}
}

func TestAutoOptimizeUnadoptSaveFailureNotSwallowed(t *testing.T) {
	s, _, _, pool := edgeDraftFixture(t)
	ctx := t.Context()
	run := &autoOptimizeRun{ID: "run-save-fail"}
	// 找不到对应 (pool, addr, port) 的新建候选 → 返回错误。
	err := s.saveAutoOptimizeAdoptions(ctx, run, []autoOptimizeAdoptSnapshot{{
		PoolID: pool.ID, Addr: "104.16.9.99", Port: 2053, Created: true, AdoptedState: contracts.EdgeCandidateShadow,
	}})
	if err == nil || !strings.Contains(err.Error(), "找不到本次新建候选") {
		t.Fatalf("expected missing created candidate error, got %v", err)
	}
	// 数据库对 (pool_id, addr, port) 有唯一索引；此处覆盖找不到新建候选的报错分支。
	// saveAutoOptimizeAdoptions 内另保留 len(matches) > 1 的防御性检查。
}

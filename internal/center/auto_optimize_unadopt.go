package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	autoOptimizeAdoptionKind = "auto-optimize-adoption"
	errMsgUnadoptNotFromRun  = "只能撤回同一次自优化运行采纳的候选"
)

type autoOptimizeAdoption struct {
	RunID               string                       `json:"run_id"`
	PoolID              int                          `json:"pool_id"`
	Code                string                       `json:"code"`
	Created             bool                         `json:"created"` // 本次新建的候选
	PrevState           contracts.EdgeCandidateState `json:"prev_state,omitempty"`
	PrevQuarantineCount int                          `json:"prev_quarantine_count"`
	PrevStateReason     string                       `json:"prev_state_reason"`
	AdoptedState        contracts.EdgeCandidateState `json:"adopted_state"` // 采纳后的状态 shadow|active
	AdoptedAt           time.Time                    `json:"adopted_at"`
}

type autoOptimizeAdoptSnapshot struct {
	PoolID       int
	Code         string
	Addr         string
	Port         int
	Created      bool
	PrevState    contracts.EdgeCandidateState
	PrevQCount   int
	PrevReason   string
	AdoptedState contracts.EdgeCandidateState
}

func autoOptimizeAdoptionKey(runID string, poolID int, code string) string {
	return runID + ":" + itoa(poolID) + ":" + strings.ToLower(strings.TrimSpace(code))
}

func decodeAutoOptimizeAdoption(row *ent.Resource) (autoOptimizeAdoption, error) {
	raw, err := json.Marshal(row.Data)
	if err != nil {
		return autoOptimizeAdoption{}, err
	}
	var rec autoOptimizeAdoption
	if err := contracts.DecodeStrict(raw, &rec, 16<<10); err != nil {
		return autoOptimizeAdoption{}, fmt.Errorf("auto-optimize adoption %q corrupted: %w", row.Key, err)
	}
	return rec, nil
}

func loadAutoOptimizeAdoptionTx(ctx context.Context, db *ent.Client, runID string, poolID int, code string) (autoOptimizeAdoption, error) {
	row, err := db.Resource.Query().
		Where(resource.KindEQ(autoOptimizeAdoptionKind), resource.KeyEQ(autoOptimizeAdoptionKey(runID, poolID, code))).
		Only(ctx)
	if err != nil {
		return autoOptimizeAdoption{}, err
	}
	return decodeAutoOptimizeAdoption(row)
}

func (s *Server) loadAutoOptimizeAdoption(ctx context.Context, runID string, poolID int, code string) (autoOptimizeAdoption, error) {
	return loadAutoOptimizeAdoptionTx(ctx, s.Store.Ent, runID, poolID, code)
}

func upsertAutoOptimizeAdoptionTx(ctx context.Context, tx *ent.Tx, rec autoOptimizeAdoption) error {
	dataMap, err := autoOptimizeToMap(rec)
	if err != nil {
		return err
	}
	return tx.Resource.Create().
		SetKind(autoOptimizeAdoptionKind).SetKey(autoOptimizeAdoptionKey(rec.RunID, rec.PoolID, rec.Code)).
		SetData(dataMap).SetCreatedAt(rec.AdoptedAt).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().Exec(ctx)
}

func (s *Server) saveAutoOptimizeAdoptions(ctx context.Context, run *autoOptimizeRun, snapshots []autoOptimizeAdoptSnapshot) error {
	if run == nil || strings.TrimSpace(run.ID) == "" {
		return errors.New("auto-optimize run id required")
	}
	if len(snapshots) == 0 {
		return nil
	}
	now := time.Now().UTC()
	return s.withEntTx(ctx, func(tx *ent.Tx) error {
		for _, snap := range snapshots {
			code := strings.ToLower(strings.TrimSpace(snap.Code))
			if snap.Created {
				matches, err := tx.EdgeCandidate.Query().
					Where(edgecandidate.PoolIDEQ(snap.PoolID), edgecandidate.AddrEQ(snap.Addr), edgecandidate.PortEQ(snap.Port)).All(ctx)
				if err != nil {
					return err
				}
				if len(matches) == 0 {
					return fmt.Errorf("找不到本次新建候选 %s:%d（入口池 #%d）", snap.Addr, snap.Port, snap.PoolID)
				}
				if len(matches) > 1 {
					return fmt.Errorf("新建候选 %s:%d 在入口池 #%d 中不唯一（%d 条）", snap.Addr, snap.Port, snap.PoolID, len(matches))
				}
				code = matches[0].Code
			}
			if code == "" {
				return fmt.Errorf("候选编号为空（入口池 #%d）", snap.PoolID)
			}
			rec := autoOptimizeAdoption{
				RunID: run.ID, PoolID: snap.PoolID, Code: code, Created: snap.Created,
				PrevState: snap.PrevState, PrevQuarantineCount: snap.PrevQCount, PrevStateReason: snap.PrevReason,
				AdoptedState: snap.AdoptedState, AdoptedAt: now,
			}
			if err := upsertAutoOptimizeAdoptionTx(ctx, tx, rec); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) pruneAutoOptimizeAdoptions(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-autoOptimizeRunRetention)
	_, err := s.Store.Ent.Resource.Delete().
		Where(resource.KindEQ(autoOptimizeAdoptionKind), resource.CreatedAtLT(cutoff)).Exec(ctx)
	return err
}

func (s *Server) buildAutoOptimizeAdoptInverse(ctx context.Context, runID string, st DraftStep) (DraftStep, autoOptimizeAdoptSnapshot, error) {
	if strings.TrimSpace(runID) == "" {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, errors.New("缺少自优化运行编号，不能生成撤销步骤")
	}
	poolID := intArg(st.Args, "edge_pool_id")
	if poolID <= 0 {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, errors.New("缺少入口池编号，不能自动执行")
	}
	if _, err := s.Store.Ent.EdgePool.Get(ctx, poolID); err != nil {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, fmt.Errorf("读不到执行前的入口池，不能自动执行：%w", err)
	}
	cands, err := s.nodeEdgeCandidates(ctx, poolID)
	if err != nil {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, fmt.Errorf("读不到优选候选，不能自动执行：%w", err)
	}
	rawAddr, rawLabel, candCode := strArg(st.Args, "addr"), strArg(st.Args, "label"), strArg(st.Args, "candidate_code")
	explicitPort, pErr := parseDraftOptionalPort(st.Args)
	if pErr != nil {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, pErr
	}
	matched, selErr := resolveEdgeCandidateSelector(cands, candCode, rawAddr, explicitPort, rawLabel)
	if selErr != nil {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, fmt.Errorf("无法定位优选候选：%w", selErr)
	}
	toState := contracts.EdgeCandidateShadow
	if rs := strings.TrimSpace(strArg(st.Args, "state")); rs != "" {
		toState = contracts.EdgeCandidateState(rs)
	} else if matched != nil && (matched.State == edgecandidate.StateShadow || matched.State == edgecandidate.StateQuarantined) {
		toState = contracts.EdgeCandidateActive
	}
	if toState != contracts.EdgeCandidateShadow && toState != contracts.EdgeCandidateActive {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, errors.New("采纳候选目标状态只能为 shadow 或 active")
	}
	if matched != nil {
		snap := autoOptimizeAdoptSnapshot{
			PoolID: poolID, Code: matched.Code, Created: false,
			PrevState: contracts.EdgeCandidateState(matched.State), PrevQCount: matched.QuarantineCount, PrevReason: matched.StateReason,
			AdoptedState: toState,
		}
		step := DraftStep{Action: "edge.pool.unadopt_candidate", Args: map[string]any{
			"run_id": runID, "edge_pool_id": float64(poolID), "candidate_code": matched.Code,
		}}
		return step, snap, nil
	}
	addr, port, parseCode := resolveCandidateAddrPort(rawAddr, explicitPort)
	if parseCode != "" {
		return DraftStep{}, autoOptimizeAdoptSnapshot{}, errors.New("只允许采纳公网候选地址")
	}
	snap := autoOptimizeAdoptSnapshot{PoolID: poolID, Addr: addr, Port: port, Created: true, AdoptedState: toState}
	step := DraftStep{Action: "edge.pool.unadopt_candidate", Args: map[string]any{
		"run_id": runID, "edge_pool_id": float64(poolID), "addr": addr, "port": float64(port),
	}}
	return step, snap, nil
}

func (s *Server) validateUnadoptInverseStep(ctx context.Context, st DraftStep) error {
	if _, ok := s.findCap("dsh", "edge.pool.unadopt_candidate"); !ok {
		return errors.New("未注册 edge.pool.unadopt_candidate 能力")
	}
	if strings.TrimSpace(strArg(st.Args, "run_id")) == "" {
		return errors.New("撤销步骤缺少 run_id")
	}
	poolID := intArg(st.Args, "edge_pool_id")
	if poolID <= 0 {
		return errors.New("撤销步骤缺少 edge_pool_id")
	}
	if _, err := s.Store.Ent.EdgePool.Get(ctx, poolID); err != nil {
		if ent.IsNotFound(err) {
			return newEdgeGuardErr("edge_pool_not_found", "指定的优选入口池不存在")
		}
		return err
	}
	if strings.TrimSpace(strArg(st.Args, "candidate_code")) == "" && strings.TrimSpace(strArg(st.Args, "addr")) == "" {
		return errors.New("撤销步骤缺少 candidate_code 或 addr")
	}
	_, err := parseDraftOptionalPort(st.Args)
	return err
}

func resolveUnadoptCandidate(cands []*ent.EdgeCandidate, args map[string]any) (*ent.EdgeCandidate, error) {
	candCode := strings.ToLower(strings.TrimSpace(strArg(args, "candidate_code")))
	rawAddr := strArg(args, "addr")
	if candCode == "" && strings.TrimSpace(rawAddr) == "" {
		return nil, newEdgeGuardErr("edge_candidate_required", "撤回采纳须提供 candidate_code 或 addr")
	}
	explicitPort, pErr := parseDraftOptionalPort(args)
	if pErr != nil {
		return nil, pErr
	}
	sel, err := resolveEdgeCandidateSelector(cands, candCode, rawAddr, explicitPort, "")
	if err != nil {
		var ge *edgeGuardError
		if errors.As(err, &ge) && ge.Code == "edge_candidate_not_found" {
			return nil, newEdgeGuardErr("edge_unadopt_not_from_run", errMsgUnadoptNotFromRun)
		}
		return nil, err
	}
	if sel == nil {
		return nil, newEdgeGuardErr("edge_unadopt_not_from_run", errMsgUnadoptNotFromRun)
	}
	return sel, nil
}

type unadoptTarget struct {
	pool    *ent.EdgePool
	cand    *ent.EdgeCandidate
	rec     autoOptimizeAdoption
	nodeIDs []int
}

func loadAndCheckUnadopt(ctx context.Context, db *ent.Client, args map[string]any, runID string, poolID int) (unadoptTarget, error) {
	if runID == "" {
		return unadoptTarget{}, newEdgeGuardErr("edge_unadopt_not_from_run", errMsgUnadoptNotFromRun)
	}
	pool, err := db.EdgePool.Get(ctx, poolID)
	if err != nil {
		if ent.IsNotFound(err) {
			return unadoptTarget{}, newEdgeGuardErr("edge_pool_not_found", "指定的优选入口池不存在")
		}
		return unadoptTarget{}, err
	}
	cands, err := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID)).Order(edgecandidate.ByID()).All(ctx)
	if err != nil {
		return unadoptTarget{}, err
	}
	sel, err := resolveUnadoptCandidate(cands, args)
	if err != nil {
		return unadoptTarget{}, err
	}
	rec, err := loadAutoOptimizeAdoptionTx(ctx, db, runID, poolID, sel.Code)
	if err != nil {
		if ent.IsNotFound(err) {
			return unadoptTarget{}, newEdgeGuardErr("edge_unadopt_not_from_run", errMsgUnadoptNotFromRun)
		}
		return unadoptTarget{}, err
	}
	if rec.RunID != runID || rec.PoolID != poolID || rec.Code != sel.Code {
		return unadoptTarget{}, newEdgeGuardErr("edge_unadopt_not_from_run", errMsgUnadoptNotFromRun)
	}
	curState := contracts.EdgeCandidateState(sel.State)
	if curState != rec.AdoptedState {
		return unadoptTarget{}, newEdgeGuardErr("edge_unadopt_state_changed", "候选在采纳后状态已变化，不能自动撤回")
	}
	nodeIDs, err := edgeNodeIDs(ctx, db, poolID)
	if err != nil {
		return unadoptTarget{}, err
	}
	if curState == contracts.EdgeCandidateActive && len(nodeIDs) > 0 {
		activeCount := 0
		for _, cd := range cands {
			if cd.State == edgecandidate.StateActive {
				activeCount++
			}
		}
		if activeCount <= 1 {
			return unadoptTarget{}, newEdgeGuardErr("edge_last_active_protected", "入口池至少要保留一个活跃候选")
		}
	}
	return unadoptTarget{pool: pool, cand: sel, rec: rec, nodeIDs: nodeIDs}, nil
}

func planEdgeUnadoptCandidate(ctx context.Context, s *Server, _ *planCtx, st *DraftStep) error {
	runID, poolID := strings.TrimSpace(strArg(st.Args, "run_id")), intArg(st.Args, "edge_pool_id")
	t, err := loadAndCheckUnadopt(ctx, s.Store.Ent, st.Args, runID, poolID)
	if err != nil {
		return err
	}
	st.EdgeBefore = &edgeDraftSnapshot{
		PoolRevision: t.pool.Revision, CandidateCode: t.cand.Code,
		PrevState: t.rec.PrevState, PrevQuarantineCount: t.rec.PrevQuarantineCount, PrevStateReason: t.rec.PrevStateReason,
		TargetState: t.rec.AdoptedState, NodeIDs: t.nodeIDs,
	}
	if t.rec.Created {
		st.Preview = []string{fmt.Sprintf("入口池 #%d，删除本次运行 %s 新建的候选 %s", poolID, runID, t.cand.Code)}
	} else {
		st.Preview = []string{fmt.Sprintf("入口池 #%d，将候选 %s 从 %s 恢复为 %s", poolID, t.cand.Code, t.rec.AdoptedState, t.rec.PrevState)}
	}
	return nil
}

func execEdgeUnadoptCandidate(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	runID, poolID := strings.TrimSpace(strArg(st.Args, "run_id")), intArg(st.Args, "edge_pool_id")
	var candCode string
	var created bool
	var stageErr error
	finish := operationStage(ctx, "auto_optimize.unadopt",
		"run_id", runID, "pool_id", poolID,
		"code", stageValue(func() slog.Value { return slog.StringValue(candCode) }),
		"created", stageValue(func() slog.Value { return slog.BoolValue(created) }),
	)
	defer func() { finish(stageErr) }()
	actorID := 0
	if x != nil && x.actor != nil {
		actorID = x.actor.GetInt("user_id")
	}
	var savedRec autoOptimizeAdoption
	stageErr = s.withEntTx(ctx, func(tx *ent.Tx) error {
		t, err := loadAndCheckUnadopt(ctx, tx.Client(), st.Args, runID, poolID)
		if err != nil {
			return err
		}
		candCode, created = t.cand.Code, t.rec.Created
		if t.rec.Created {
			n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(t.pool.Revision)).AddRevision(1).Save(ctx)
			if err != nil {
				return err
			}
			if n == 0 {
				return errEdgePoolConflict
			}
			if _, err := tx.EdgeCandidate.Delete().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(candCode)).Exec(ctx); err != nil {
				return err
			}
		} else {
			snap := &edgeDraftSnapshot{
				PoolRevision: t.pool.Revision, CandidateCode: candCode,
				PrevState: t.rec.PrevState, PrevQuarantineCount: t.rec.PrevQuarantineCount, PrevStateReason: t.rec.PrevStateReason,
				TargetState: t.rec.AdoptedState,
			}
			if err := restoreEdgeCandidateStateTx(ctx, tx, poolID, t.pool.Revision, candCode, snap); err != nil {
				return err
			}
		}
		key := autoOptimizeAdoptionKey(runID, poolID, candCode)
		if _, err := tx.Resource.Delete().Where(resource.KindEQ(autoOptimizeAdoptionKind), resource.KeyEQ(key)).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.Audit.Create().SetActor(actorID).SetAction("auto_optimize.unadopt").
			SetTarget(fmt.Sprintf("edge_pool:%d:cand:%s", poolID, candCode)).SetResult("ok").
			SetDetail(map[string]any{"run_id": runID, "pool_id": poolID, "code": candCode, "created": t.rec.Created, "trace_id": taskTrace(ctx)}).
			Save(ctx); err != nil {
			return err
		}
		savedRec = t.rec
		return nil
	})
	if stageErr != nil {
		return nil, stageErr
	}
	if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
		slog.WarnContext(ctx, "edge pool sync after unadopt failed", "pool_id", poolID, "code", candCode, "err", sanitizeReasonError(err))
	}
	if savedRec.Created {
		return nil, nil
	}
	return func(undoCtx context.Context) error {
		return s.undoEdgeUnadoptCandidate(undoCtx, poolID, candCode, savedRec)
	}, nil
}

func (s *Server) undoEdgeUnadoptCandidate(ctx context.Context, poolID int, candCode string, rec autoOptimizeAdoption) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.withEntTx(ctx, func(tx *ent.Tx) error {
		pool, err := tx.EdgePool.Get(ctx, poolID)
		if err != nil {
			return err
		}
		cand, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(candCode)).Only(ctx)
		if err != nil {
			return err
		}
		if contracts.EdgeCandidateState(cand.State) != rec.AdoptedState {
			if _, err := transitionCandidateStateTx(ctx, tx, poolID, pool.Revision, candCode, rec.AdoptedState, "undo_unadopt", "dsh"); err != nil {
				return err
			}
		}
		return upsertAutoOptimizeAdoptionTx(ctx, tx, rec)
	}); err != nil {
		return err
	}
	if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
		slog.WarnContext(ctx, "edge pool sync after undo unadopt failed", "pool_id", poolID, "code", candCode, "err", sanitizeReasonError(err))
	}
	return nil
}

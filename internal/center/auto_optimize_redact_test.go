package center

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
)

func TestAutoOptimizeReasonRedaction(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	g := pairFakeGate(t, admin)
	seedGateCongestion(t, s, int(g.id), "cubic+fq")
	setAutoOptimizeMode(t, s, autoOptimizeModeAuto, nil)

	const leakSecret = "leakpw998"
	const dsnErr = "连接失败 postgres://u:" + leakSecret + "@db:5432/x"

	// 1. runAutoOptimize -> precheckAutoOptimize -> block(err.Error()) 写入 run.Reason、audit detail 与 outcome.Reason。
	r, d := makeAutoDraft(t, s, int(g.id), []DraftStep{{
		Action: "edge.pool.retire_candidate",
		Title:  dsnErr,
		Args:   map[string]any{"gate_id": float64(g.id)},
	}}, "redact-precheck")
	outcome := s.runAutoOptimize(ctx, r, d)
	if outcome.Status != autoOptimizeStatusBlocked {
		t.Fatalf("outcome.Status = %q, want %q", outcome.Status, autoOptimizeStatusBlocked)
	}
	if strings.Contains(outcome.Reason, leakSecret) {
		t.Fatalf("outcome.Reason leaked secret: %q", outcome.Reason)
	}
	if !strings.Contains(outcome.Reason, "含只能人工确认的动作：") {
		t.Fatalf("outcome.Reason lost prefix: %q", outcome.Reason)
	}
	runs, err := s.listAutoOptimizeRuns(ctx, 10)
	if err != nil || len(runs) == 0 {
		t.Fatalf("listAutoOptimizeRuns err=%v len=%d", err, len(runs))
	}
	if strings.Contains(runs[0].Reason, leakSecret) {
		t.Fatalf("run.Reason leaked secret: %q", runs[0].Reason)
	}
	blockedAudits := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.blocked")).AllX(ctx)
	if len(blockedAudits) == 0 {
		t.Fatal("expected at least 1 auto_optimize.blocked audit row")
	}
	for _, a := range blockedAudits {
		raw, _ := json.Marshal(a.Detail)
		if strings.Contains(string(raw), leakSecret) {
			t.Fatalf("auto_optimize.blocked audit detail leaked secret: %s", raw)
		}
	}

	// 2. markOpsRecord 必须复用同一脱敏函数，剥离 postgres:// 连接串密码，覆盖 opsRecord.Reason 与 ops.auto 审计 detail。
	s.markOpsRecord(ctx, d, autoOptimizeStatusBlocked, dsnErr)
	opsRec := loadOpsRecordForTest(t, s, r.ID)
	if strings.Contains(opsRec.Reason, leakSecret) {
		t.Fatalf("opsRecord.Reason leaked secret: %q", opsRec.Reason)
	}
	opsAudits := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ops.auto")).AllX(ctx)
	if len(opsAudits) == 0 {
		t.Fatal("expected at least 1 ops.auto audit row")
	}
	for _, a := range opsAudits {
		raw, _ := json.Marshal(a.Detail)
		if strings.Contains(string(raw), leakSecret) {
			t.Fatalf("ops.auto audit detail leaked secret: %s", raw)
		}
	}

	// 3. 撤销失败 HTTP 路径：run.Reason、auto_optimize.revoke 审计 detail、HTTP 响应都不得出现密码。
	now := time.Now().UTC()
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:        "redact-revoke-1",
		Mode:      autoOptimizeModeAuto,
		Status:    autoOptimizeStatusApplied,
		Target:    "gate:" + itoa(int(g.id)),
		CreatedAt: now,
		Inverse:   []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(g.id)}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(context.Context, *gin.Context, *autoOptimizeRun) error {
		return errors.New(dsnErr)
	}
	resp := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/redact-revoke-1/revoke", nil, 422)
	respRaw, _ := json.Marshal(resp)
	if strings.Contains(string(respRaw), leakSecret) {
		t.Fatalf("revoke HTTP response leaked secret: %s", respRaw)
	}
	revokedRun, err := s.loadAutoOptimizeRun(ctx, "redact-revoke-1")
	if err != nil {
		t.Fatal(err)
	}
	if revokedRun.Status != autoOptimizeStatusRevokeFailed {
		t.Fatalf("revokedRun.Status = %q, want %q", revokedRun.Status, autoOptimizeStatusRevokeFailed)
	}
	if strings.Contains(revokedRun.Reason, leakSecret) {
		t.Fatalf("revokedRun.Reason leaked secret: %q", revokedRun.Reason)
	}
	revokeAudits := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.revoke"), audit.TargetEQ("redact-revoke-1")).AllX(ctx)
	if len(revokeAudits) == 0 {
		t.Fatal("expected at least 1 auto_optimize.revoke audit row")
	}
	for _, a := range revokeAudits {
		raw, _ := json.Marshal(a.Detail)
		if strings.Contains(string(raw), leakSecret) {
			t.Fatalf("auto_optimize.revoke audit detail leaked secret: %s", raw)
		}
	}

	// 4. finishOps 路径脱敏：opsRecord.Reason 与 ops.auto 审计 detail 均不得出现密码。
	finishRec := &opsRecord{ID: "redact-finish-ops-1", GateID: int(g.id), Origin: "health", TraceID: "tr-finish-1", CreatedAt: now, UpdatedAt: now}
	s.finishOps(ctx, finishRec, "unknown", dsnErr)
	gotFinish := loadOpsRecordForTest(t, s, finishRec.ID)
	if strings.Contains(gotFinish.Reason, leakSecret) {
		t.Fatalf("finishOps opsRecord.Reason leaked secret: %q", gotFinish.Reason)
	}
	finishAudits := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ops.auto"), audit.TargetEQ("gate:"+itoa(int(g.id)))).AllX(ctx)
	if len(finishAudits) == 0 {
		t.Fatal("expected ops.auto audit row after finishOps")
	}
	for _, a := range finishAudits {
		raw, _ := json.Marshal(a.Detail)
		if strings.Contains(string(raw), leakSecret) {
			t.Fatalf("finishOps audit detail leaked secret: %s", raw)
		}
	}

	// 5. saveBlockedRun 写审计失败路径脱敏：返回错误与 run.Reason 不得包含审计错误里的密码。
	failAuditServer, failAuditAdmin := newInstalledServer(t)
	fg := pairFakeGate(t, failAuditAdmin)
	failAuditServer.Store.Ent.Audit.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(mCtx context.Context, m ent.Mutation) (ent.Value, error) {
			if m.Op().Is(ent.OpCreate) {
				return nil, errors.New(dsnErr)
			}
			return next.Mutate(mCtx, m)
		})
	})
	blkRun := &autoOptimizeRun{ID: "redact-blk-audit-fail", Mode: autoOptimizeModeAuto, Target: "gate:" + itoa(int(fg.id)), TraceID: "tr-blk-1", CreatedAt: now}
	blkErr := failAuditServer.saveBlockedRun(ctx, blkRun, dsnErr)
	if blkErr == nil || strings.Contains(blkErr.Error(), leakSecret) || strings.Contains(blkRun.Reason, leakSecret) {
		t.Fatalf("saveBlockedRun audit-fail leaked secret: err=%v reason=%q", blkErr, blkRun.Reason)
	}

	// 6. classifyAutoOptimizeResult 路径脱敏：普通错误与 *draftExecError 均不得在 run.Reason 或审计里泄露密码。
	clsRun1 := &autoOptimizeRun{ID: "redact-cls-plain", Mode: autoOptimizeModeAuto, Target: "gate:" + itoa(int(g.id)), CreatedAt: now}
	_ = s.classifyAutoOptimizeResult(ctx, clsRun1, draftExecResult{}, errors.New(dsnErr), "tr-cls-1", "d-cls-1", nil)
	if strings.Contains(clsRun1.Reason, leakSecret) {
		t.Fatalf("classifyAutoOptimizeResult(plain) leaked secret: %q", clsRun1.Reason)
	}
	clsRun2 := &autoOptimizeRun{ID: "redact-cls-de", Mode: autoOptimizeModeAuto, Target: "gate:" + itoa(int(g.id)), CreatedAt: now}
	_ = s.classifyAutoOptimizeResult(ctx, clsRun2, draftExecResult{}, &draftExecError{Code: "draft_blocked", Message: dsnErr}, "tr-cls-2", "d-cls-2", nil)
	if strings.Contains(clsRun2.Reason, leakSecret) {
		t.Fatalf("classifyAutoOptimizeResult(draftExecError) leaked secret: %q", clsRun2.Reason)
	}
	clsAudits := s.Store.Ent.Audit.Query().Where(audit.TargetIn("redact-cls-plain", "redact-cls-de")).AllX(ctx)
	if len(clsAudits) < 2 {
		t.Fatalf("expected 2 classifyAutoOptimizeResult audit rows, got %d", len(clsAudits))
	}
	for _, a := range clsAudits {
		raw, _ := json.Marshal(a.Detail)
		if strings.Contains(string(raw), leakSecret) {
			t.Fatalf("classifyAutoOptimizeResult audit detail leaked secret: %s", raw)
		}
	}
}

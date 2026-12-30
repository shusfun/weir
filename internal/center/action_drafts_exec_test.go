package center

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func registerTestDraftCaps(t *testing.T, s *Server, caps ...Capability) {
	t.Helper()
	s.hooks.extraCaps = append(s.hooks.extraCaps, caps...)
}

func TestDraftExecApplySuccess(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	adminUser, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "两步正常确认", []DraftStep{
		{Action: "user.create", As: "u1", Args: map[string]any{"email": "c1-ok@example.test", "name": "C1用户"}},
		{Action: "link.create", Args: map[string]any{"user_id": "$u1", "name": "C1链接"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	res := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, 200)
	if res["applied"] != float64(2) {
		t.Fatalf("applied = %v, want 2", res["applied"])
	}
	u, err := s.Store.Ent.User.Query().Where(user.EmailEQ("c1-ok@example.test")).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Count(ctx); n != 2 {
		t.Fatalf("links = %d, want 2 (default + created)", n)
	}
	a, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a.Actor != adminUser.ID {
		t.Fatalf("audit actor = %d, want admin %d", a.Actor, adminUser.ID)
	}
	if a.Detail["origin"] != string(DraftOriginAdminChat) {
		t.Fatalf("audit origin = %v", a.Detail["origin"])
	}
}

func TestDraftExecStepFailureRollback(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	var events []string
	registerTestDraftCaps(t, s,
		Capability{
			Name:  "test.c1.ok1",
			Title: "测试步骤一",
			Kind:  "draft",
			Risk:  "normal",
			plan:  func(context.Context, *Server, *planCtx, *DraftStep) error { return nil },
			exec: func(context.Context, *Server, *execCtx, *DraftStep) (func(context.Context) error, error) {
				events = append(events, "exec:1")
				return func(context.Context) error {
					events = append(events, "undo:1")
					return nil
				}, nil
			},
		},
		Capability{
			Name:  "test.c1.ok2",
			Title: "测试步骤二",
			Kind:  "draft",
			Risk:  "normal",
			plan:  func(context.Context, *Server, *planCtx, *DraftStep) error { return nil },
			exec: func(context.Context, *Server, *execCtx, *DraftStep) (func(context.Context) error, error) {
				events = append(events, "exec:2")
				return func(context.Context) error {
					events = append(events, "undo:2")
					return nil
				}, nil
			},
		},
		Capability{
			Name:  "test.c1.fail",
			Title: "测试失败步骤",
			Kind:  "draft",
			Risk:  "normal",
			plan:  func(context.Context, *Server, *planCtx, *DraftStep) error { return nil },
			exec: func(context.Context, *Server, *execCtx, *DraftStep) (func(context.Context) error, error) {
				events = append(events, "exec:3")
				return nil, errors.New("boom")
			},
		},
	)
	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "验证倒序撤回", []DraftStep{
		{Action: "test.c1.ok1", Args: map[string]any{}},
		{Action: "test.c1.ok2", Args: map[string]any{}},
		{Action: "test.c1.fail", Args: map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, 422)
	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "draft_failed" {
		t.Fatalf("code = %v, want draft_failed (%v)", errObj["code"], body)
	}
	if detail, _ := errObj["detail"].(string); !strings.Contains(detail, "前面的步骤已撤回") {
		t.Fatalf("detail = %q", detail)
	}
	want := []string{"exec:1", "exec:2", "exec:3", "undo:2", "undo:1"}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	raw, ok, err := s.Store.KV.Get(ctx, draftResultPrefix+d.ID)
	if err != nil || !ok {
		t.Fatalf("draft result missing: ok=%v err=%v", ok, err)
	}
	var rec draftResult
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Status != draftFailed {
		t.Fatalf("draft result status = %q, want %q", rec.Status, draftFailed)
	}
}

func TestDraftExecStaleVersion(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	u := s.Store.Ent.User.Create().SetEmail("c1-stale@example.test").SetName("Stale").SetPasswordHash("x").SetRole(user.RoleUser).SaveX(ctx)
	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "验证版本失效", []DraftStep{
		{Action: "user.update", Args: map[string]any{"user_id": float64(u.ID), "quota_gb": float64(20)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(u.ID), map[string]any{"quota": 9 << 30}, 200)
	body := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, 409)
	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "draft_stale" {
		t.Fatalf("code = %v, want draft_stale (%v)", errObj["code"], body)
	}
}

func TestDraftExecInvalidEdit(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "验证非法 edits 下标", []DraftStep{
		{Action: "user.create", Args: map[string]any{"email": "c1-edit@example.test"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, badIdx := range []string{"99", "-1", "abc"} {
		body := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{
			"edits": map[string]any{badIdx: map[string]any{"name": "x"}},
		}, 400)
		errObj, _ := body["error"].(map[string]any)
		if errObj["code"] != "invalid_edit" {
			t.Fatalf("badIdx=%s: code = %v, want invalid_edit (%v)", badIdx, errObj["code"], body)
		}
	}
}

func TestDraftExecRetestRollbackAndFailure(t *testing.T) {
	for _, tc := range []struct {
		name          string
		conflictProbe bool
		wantOpsStatus string
	}{
		{name: "rolled_back", conflictProbe: false, wantOpsStatus: "rolled_back"},
		{name: "rollback_failed", conflictProbe: true, wantOpsStatus: "rollback_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, admin, n, pool := edgeDraftFixture(t)
			ctx := t.Context()
			model := opsJudge(t, "suspicious")
			saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": model.URL, "model": "observer"})
			cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
			if err != nil || len(cands) != 2 {
				t.Fatal(cands, err)
			}
			seedEdgeDraftProbe(t, s, n, cands[0], "failed", 0)
			stubDeployedProbe(t, s, func(ctx context.Context, _ nodeprobe.Options) (nodeprobe.Result, error) {
				if tc.conflictProbe {
					s.Store.Ent.EdgePool.UpdateOneID(pool.ID).SetName("并发修改触发回滚失败").AddRevision(1).ExecX(ctx)
				}
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "not_applicable"}}, nil
			})
			d, err := s.submitActionDraft(ctx, DraftOriginJudgeRemediation, "复测失败回退测试", []DraftStep{
				{Action: "edge.pool.adopt_candidate", Args: map[string]any{
					"node_id":      float64(n.ID),
					"edge_pool_id": float64(pool.ID),
					"addr":         "104.16.1.9",
					"state":        "active",
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			body := mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, 422)
			errObj, _ := body["error"].(map[string]any)
			if errObj["code"] != "draft_retest_failed" {
				t.Fatalf("code = %v, want draft_retest_failed (%v)", errObj["code"], body)
			}
			if errObj["ops_status"] != tc.wantOpsStatus {
				t.Fatalf("ops_status = %v, want %q (%v)", errObj["ops_status"], tc.wantOpsStatus, body)
			}
		})
	}
}

func TestExecuteDraftDirectRequireUndo(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	var events []string
	registerTestDraftCaps(t, s,
		Capability{
			Name:  "test.c1.undoable",
			Title: "可撤回步骤",
			Kind:  "draft",
			Risk:  "normal",
			plan:  func(context.Context, *Server, *planCtx, *DraftStep) error { return nil },
			exec: func(context.Context, *Server, *execCtx, *DraftStep) (func(context.Context) error, error) {
				events = append(events, "exec:1")
				return func(context.Context) error {
					events = append(events, "undo:1")
					return nil
				}, nil
			},
		},
		Capability{
			Name:  "test.c1.nilundo",
			Title: "无撤回步骤",
			Kind:  "draft",
			Risk:  "normal",
			Last:  true,
			plan:  func(context.Context, *Server, *planCtx, *DraftStep) error { return nil },
			exec: func(context.Context, *Server, *execCtx, *DraftStep) (func(context.Context) error, error) {
				events = append(events, "exec:2")
				return nil, nil
			},
		},
	)
	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "自动执行要求可撤回", []DraftStep{
		{Action: "test.c1.undoable", Args: map[string]any{}},
		{Action: "test.c1.nilundo", Args: map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := s.systemActor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	x := &execCtx{actor: actor, created: map[string]int{}, tags: map[string]string{}}
	_, err = s.executeDraft(ctx, d, x, draftExecOptions{RequireUndo: true})
	var execErr *draftExecError
	if !errors.As(err, &execErr) {
		t.Fatalf("expected *draftExecError, got %T (%v)", err, err)
	}
	if execErr.Status != 422 || execErr.Code != "draft_failed" || execErr.Stage != "exec" {
		t.Fatalf("unexpected draftExecError: %+v", execErr)
	}
	wantMsg := "第 2 步（无撤回步骤）不能撤回，自动执行不允许；本步没有执行"
	if execErr.Message != wantMsg {
		t.Fatalf("message = %q, want %q", execErr.Message, wantMsg)
	}
	wantEvents := []string{"exec:1", "undo:1"}
	if !slices.Equal(events, wantEvents) {
		t.Fatalf("events = %v, want %v", events, wantEvents)
	}
}

func TestExecuteDraftSystemActorAndNilActor(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	registerTestDraftCaps(t, s, Capability{
		Name:  "test.c1.sysok",
		Title: "系统执行步骤",
		Kind:  "draft",
		Risk:  "normal",
		plan:  func(context.Context, *Server, *planCtx, *DraftStep) error { return nil },
		exec: func(context.Context, *Server, *execCtx, *DraftStep) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		},
	})
	d, err := s.submitActionDraft(ctx, DraftOriginAdminChat, "系统执行审计测试", []DraftStep{
		{Action: "test.c1.sysok", Args: map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.executeDraft(ctx, d, &execCtx{actor: nil, created: map[string]int{}, tags: map[string]string{}}, draftExecOptions{
		RequireUndo: true,
		ActorID:     0,
		RequestID:   "req-sys-1",
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Applied != 1 {
		t.Fatalf("applied = %d, want 1", res.Applied)
	}
	a, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a.Actor != 0 || a.Detail["actor_type"] != "system" || a.Detail["request_id"] != "req-sys-1" {
		t.Fatalf("audit = actor=%d detail=%v", a.Actor, a.Detail)
	}
}

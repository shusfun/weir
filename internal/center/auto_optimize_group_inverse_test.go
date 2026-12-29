package center

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/packages/contracts"
)

func roundTripDraftSteps(t *testing.T, in []DraftStep) []DraftStep {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal inverse steps: %v", err)
	}
	var out []DraftStep
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal inverse steps: %v", err)
	}
	return out
}

func execGroupUpdateDraft(t *testing.T, s *Server, id string, step DraftStep) {
	t.Helper()
	ctx := t.Context()
	adminUser := s.Store.Ent.User.GetX(ctx, 1)
	actor := systemActor(ctx)
	actor.Set("account", adminUser)
	actor.Set("user_id", adminUser.ID)
	d := &Draft{
		ID:        id,
		Kind:      "actions",
		Origin:    DraftOriginConsole,
		Status:    "passed",
		Explain:   "正向更新分组",
		CreatedAt: time.Now().UTC(),
		Steps:     []DraftStep{step},
	}
	if err := s.planDraft(ctx, d, true); err != nil {
		t.Fatalf("planDraft forward update failed: %v", err)
	}
	if _, err := s.executeDraft(ctx, d, &execCtx{actor: actor, created: map[string]int{}, tags: map[string]string{}}, draftExecOptions{ActorID: adminUser.ID}); err != nil {
		t.Fatalf("executeDraft forward update failed: %v", err)
	}
}

func saveUserGroup(t *testing.T, s *Server, uid int, g contracts.ProxyGroup) contracts.ProxyPolicy {
	t.Helper()
	ctx := t.Context()
	u := s.Store.Ent.User.GetX(ctx, uid)
	pol, err := loadPolicy(u)
	if err != nil {
		t.Fatalf("loadPolicy: %v", err)
	}
	pol.Groups = append(pol.Groups, g)
	pm, err := policyMap(pol)
	if err != nil {
		t.Fatalf("policyMap: %v", err)
	}
	u.Update().SetProxyPolicy(pm).ExecX(ctx)
	return pol
}

func TestAutoOptimizeProxyGroupInverseDryRunAndExec(t *testing.T) {
	t.Run("static_members", func(t *testing.T) {
		s, admin, gate := setupGate(t)
		ctx := t.Context()
		n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "skip_probe": true}, 200)
		n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "skip_probe": true}, 200)
		ref1 := "node:" + itoa(int(n1["id"].(float64)))
		ref2 := "node:" + itoa(int(n2["id"].(float64)))

		uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
			"email": "opt-group-static@example.test", "password": "OptGroupStatic2026", "all_nodes": true,
		}, 200)
		uid := int(uResp["id"].(float64))

		pol := saveUserGroup(t, s, uid, contracts.ProxyGroup{
			ID:              1,
			Name:            "主备分组",
			Kind:            "url-test",
			Members:         []string{ref1},
			ToleranceMS:     50,
			IntervalSeconds: 60,
		})

		fwd := DraftStep{
			Action: "proxy.group_update",
			Args: map[string]any{
				"user_id":  float64(uid),
				"group_id": float64(1),
				"revision": float64(pol.Revision),
				"members":  ref1 + "," + ref2,
			},
		}
		inverse, dryInverse, _, err := s.buildAutoOptimizeInverse(ctx, "run-group-static", []DraftStep{fwd})
		if err != nil {
			t.Fatalf("buildAutoOptimizeInverse failed: %v", err)
		}
		if err := s.validateAutoOptimizeInverse(ctx, dryInverse); err != nil {
			t.Fatalf("validateAutoOptimizeInverse failed: %v", err)
		}

		execGroupUpdateDraft(t, s, "fwd-group-static", fwd)
		afterFwd := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
		if afterFwd.Revision != pol.Revision+1 {
			t.Fatalf("expected revision %d, got %d", pol.Revision+1, afterFwd.Revision)
		}
		if !reflect.DeepEqual(afterFwd.Groups[0].Members, []string{ref1, ref2}) {
			t.Fatalf("expected members [%s %s], got %v", ref1, ref2, afterFwd.Groups[0].Members)
		}

		adminUser := s.Store.Ent.User.GetX(ctx, 1)
		actor := systemActor(ctx)
		actor.Set("account", adminUser)
		actor.Set("user_id", adminUser.ID)
		run := &autoOptimizeRun{ID: "run-group-static", Inverse: roundTripDraftSteps(t, inverse)}
		if err := s.revokeAutoOptimizeRun(ctx, actor, run); err != nil {
			t.Fatalf("revokeAutoOptimizeRun failed: %v", err)
		}

		afterRev := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
		if !reflect.DeepEqual(afterRev.Groups[0].Members, []string{ref1}) {
			t.Fatalf("expected members restored to [%s], got %v", ref1, afterRev.Groups[0].Members)
		}
	})

	t.Run("selector_group", func(t *testing.T) {
		s, admin, _ := setupGate(t)
		ctx := t.Context()
		ex := s.Store.Ent.Exit.Create().
			SetRemark("opt-sel-exit").
			SetTag("opt-sel-exit").
			SetKind(exit.KindSocks5).
			SetAddress("198.51.100.40").
			SetPort(1080).
			SetEnabled(true).
			SaveX(ctx)
		uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
			"email": "opt-group-selector@example.test", "password": "OptGroupSel2026", "all_nodes": true,
		}, 200)
		uid := int(uResp["id"].(float64))

		pol := saveUserGroup(t, s, uid, contracts.ProxyGroup{
			ID:              1,
			Name:            "AI 原名",
			Kind:            "fallback",
			Selector:        &contracts.ProxyGroupSelector{ExitIDs: []int{ex.ID}},
			ToleranceMS:     50,
			IntervalSeconds: 60,
		})

		fwd := DraftStep{
			Action: "proxy.group_update",
			Args: map[string]any{
				"user_id":  float64(uid),
				"group_id": float64(1),
				"revision": float64(pol.Revision),
				"name":     "AI 新名",
				"selector": map[string]any{"exit_ids": []any{float64(ex.ID)}},
			},
		}
		inverse, dryInverse, _, err := s.buildAutoOptimizeInverse(ctx, "run-group-selector", []DraftStep{fwd})
		if err != nil {
			t.Fatalf("buildAutoOptimizeInverse failed: %v", err)
		}
		if err := s.validateAutoOptimizeInverse(ctx, dryInverse); err != nil {
			t.Fatalf("validateAutoOptimizeInverse failed: %v", err)
		}

		execGroupUpdateDraft(t, s, "fwd-group-selector", fwd)
		afterFwd := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
		if afterFwd.Groups[0].Name != "AI 新名" {
			t.Fatalf("expected name AI 新名, got %q", afterFwd.Groups[0].Name)
		}

		adminUser := s.Store.Ent.User.GetX(ctx, 1)
		actor := systemActor(ctx)
		actor.Set("account", adminUser)
		actor.Set("user_id", adminUser.ID)
		run := &autoOptimizeRun{ID: "run-group-selector", Inverse: roundTripDraftSteps(t, inverse)}
		if err := s.revokeAutoOptimizeRun(ctx, actor, run); err != nil {
			t.Fatalf("revokeAutoOptimizeRun failed: %v", err)
		}

		afterRev := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
		if afterRev.Groups[0].Name != "AI 原名" {
			t.Fatalf("expected name restored to AI 原名, got %q", afterRev.Groups[0].Name)
		}
		if afterRev.Groups[0].Selector == nil || !slices.Equal(afterRev.Groups[0].Selector.ExitIDs, []int{ex.ID}) {
			t.Fatalf("expected selector exit_ids=[%d], got %+v", ex.ID, afterRev.Groups[0].Selector)
		}
	})

	t.Run("zero_interval_seconds", func(t *testing.T) {
		s, admin, gate := setupGate(t)
		ctx := t.Context()
		n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "skip_probe": true}, 200)
		ref1 := "node:" + itoa(int(n1["id"].(float64)))
		uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
			"email": "opt-group-zero-int@example.test", "password": "OptGroupZero2026", "all_nodes": true,
		}, 200)
		uid := int(uResp["id"].(float64))

		pol := saveUserGroup(t, s, uid, contracts.ProxyGroup{
			ID:              1,
			Name:            "零间隔组",
			Kind:            "url-test",
			Members:         []string{ref1},
			ToleranceMS:     50,
			IntervalSeconds: 0,
		})

		fwd := DraftStep{
			Action: "proxy.group_update",
			Args: map[string]any{
				"user_id":  float64(uid),
				"group_id": float64(1),
				"revision": float64(pol.Revision),
				"name":     "零间隔组新名",
			},
		}
		inverse, dryInverse, _, err := s.buildAutoOptimizeInverse(ctx, "run-group-zero", []DraftStep{fwd})
		if err != nil {
			t.Fatalf("buildAutoOptimizeInverse failed: %v", err)
		}
		if _, has := dryInverse[0].Args["interval_seconds"]; has {
			t.Fatalf("expected interval_seconds omitted when 0, got %v", dryInverse[0].Args["interval_seconds"])
		}
		if _, has := inverse[0].Args["interval_seconds"]; has {
			t.Fatalf("expected interval_seconds omitted from inverse when 0, got %v", inverse[0].Args["interval_seconds"])
		}
		if err := s.validateAutoOptimizeInverse(ctx, dryInverse); err != nil {
			t.Fatalf("validateAutoOptimizeInverse failed: %v", err)
		}
	})
}

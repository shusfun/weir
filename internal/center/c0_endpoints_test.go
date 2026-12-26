package center

import (
	"testing"
	"time"
)

func TestPullDaysNullZeroAndWarn(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()
	today := now.Truncate(24 * time.Hour)

	u := s.Store.Ent.User.Create().SetEmail("pd@example.test").SetPasswordHash("x").SaveX(ctx)
	created := today.AddDate(0, 0, -2)
	l := s.Store.Ent.Link.Create().SetUserID(u.ID).SetToken("tok-pd-1").SetCreatedAt(created).SaveX(ctx)

	// created 当天 ok=2；昨天无记录 -> 0；今天 ok=1, failed=1 -> warn(2)。
	s.Store.Ent.SubPull.Create().SetLinkID(l.ID).SetUserID(u.ID).SetAt(created.Add(time.Hour)).SetStatus("ok").ExecX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(l.ID).SetUserID(u.ID).SetAt(created.Add(2 * time.Hour)).SetStatus("ok").ExecX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(l.ID).SetUserID(u.ID).SetAt(today.Add(time.Hour)).SetStatus("ok").ExecX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(l.ID).SetUserID(u.ID).SetAt(today.Add(2 * time.Hour)).SetStatus("failed").ExecX(ctx)

	res := mustJSON(t, admin, "GET", "/api/v1/admin/link-stats?user="+itoa(u.ID), nil, 200)
	if res["timezone"] != "UTC" || res["pull_days_from"] == "" {
		t.Fatalf("missing pull_days metadata: %v", res)
	}
	item := res["items"].([]any)[0].(map[string]any)
	days := item["pull_days"].([]any)
	states := item["pull_day_states"].([]any)
	if len(days) != 21 || len(states) != 21 {
		t.Fatalf("expected 21 entries, got %d / %d", len(days), len(states))
	}
	if days[17] != nil || states[17] != "unknown" {
		t.Fatalf("before created_at must be null/unknown, got %v/%v", days[17], states[17])
	}
	if int(days[18].(float64)) != 2 || states[18] != "ok" {
		t.Fatalf("created day expected 2/ok, got %v/%v", days[18], states[18])
	}
	if int(days[19].(float64)) != 0 || states[19] != "none" {
		t.Fatalf("empty day inside lifetime expected 0/none, got %v/%v", days[19], states[19])
	}
	if int(days[20].(float64)) != 2 || states[20] != "warn" {
		t.Fatalf("mixed day expected 2/warn, got %v/%v", days[20], states[20])
	}
}

func TestRoutesOrderOptimisticLockAndValidation(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	fg2 := pairFakeGate(t, admin)
	ctx := t.Context()

	ex1, err := s.directExit(ctx, s.Store.Ent, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	ex2, err := s.directExit(ctx, s.Store.Ent, int(fg2.id))
	if err != nil {
		t.Fatal(err)
	}
	r1 := s.Store.Ent.Route.Create().SetGateID(int(fg.id)).SetExitID(ex1.ID).SetDomain("a.example").SetPriority(10).SaveX(ctx)
	r2 := s.Store.Ent.Route.Create().SetGateID(int(fg.id)).SetExitID(ex1.ID).SetDomain("b.example").SetPriority(20).SaveX(ctx)
	other := s.Store.Ent.Route.Create().SetGateID(int(fg2.id)).SetExitID(ex2.ID).SetDomain("c.example").SetPriority(10).SaveX(ctx)

	listed := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(int(fg.id))+"/routes", nil, 200)
	rev := int64(listed["revision"].(float64))

	// 409: revision 冲突。
	conflict := mustJSON(t, admin, "PUT", "/api/v1/admin/gates/"+itoa(int(fg.id))+"/routes/order", map[string]any{
		"revision": rev + 99,
		"ids":      []int{r2.ID, r1.ID},
	}, 409)
	if conflict["error"].(map[string]any)["code"] != "revision_conflict" {
		t.Fatalf("expected revision_conflict, got %v", conflict)
	}

	// 400: 缺漏 / 重复 / 越权他机 ID / 缺 revision。
	for _, body := range []map[string]any{
		{"ids": []int{r1.ID, r2.ID}},
		{"revision": rev, "ids": []int{r1.ID}},
		{"revision": rev, "ids": []int{r1.ID, r1.ID}},
		{"revision": rev, "ids": []int{r1.ID, other.ID}},
	} {
		mustJSON(t, admin, "PUT", "/api/v1/admin/gates/"+itoa(int(fg.id))+"/routes/order", body, 400)
	}

	// 200: 原子重排并递增 revision。
	res := mustJSON(t, admin, "PUT", "/api/v1/admin/gates/"+itoa(int(fg.id))+"/routes/order", map[string]any{
		"revision": rev,
		"ids":      []int{r2.ID, r1.ID},
	}, 200)
	newRev := int64(res["revision"].(float64))
	if newRev != rev+1 {
		t.Fatalf("expected revision %d, got %d", rev+1, newRev)
	}
	listedAfter := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(int(fg.id))+"/routes", nil, 200)
	items := listedAfter["items"].([]any)
	if int(items[0].(map[string]any)["id"].(float64)) != r2.ID || int(items[1].(map[string]any)["id"].(float64)) != r1.ID {
		t.Fatalf("expected reordered [r2, r1], got %v", items)
	}
}

func TestKernelAdminCenterRunning(t *testing.T) {
	parallelTest(t)
	_, admin, _ := setupGate(t)
	res := mustJSON(t, admin, "GET", "/api/v1/admin/kernels", nil, 200)
	kernelsMap := res["kernels"].(map[string]any)
	mihomo := kernelsMap["mihomo"].(map[string]any)
	if _, ok := mihomo["center_running"]; !ok {
		t.Fatalf("expected center_running key present on mihomo kernel response: %v", mihomo)
	}
}

func TestDraftImpactDerivation(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()

	cases := []struct {
		id      string
		origin  DraftOrigin
		steps   []DraftStep
		wantNil bool
		wantRst bool
	}{
		{"d-false", DraftOriginAdminChat, []DraftStep{{Action: "link.create", Title: "建链接"}}, false, false},
		{"d-true", DraftOriginAdminChat, []DraftStep{{Action: "node.update", Title: "改节点"}}, false, true},
		{"d-host", DraftOriginOpsAnalysis, []DraftStep{{Action: "host.repair", Title: "宿主修复"}}, false, false},
		{"d-unk", DraftOriginAdminChat, []DraftStep{{Action: "mystery.action", Title: "未知动作"}}, true, false},
	}
	for _, tc := range cases {
		d := &Draft{ID: tc.id, Kind: "actions", Origin: tc.origin, Status: "passed", Explain: "test", CreatedAt: time.Now().UTC(), Steps: tc.steps}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		got := mustJSON(t, admin, "GET", "/api/v1/admin/ai/drafts/"+tc.id, nil, 200)
		impact := got["impact"].(map[string]any)
		rk := impact["restarts_kernel"]
		if tc.wantNil {
			if rk != nil {
				t.Fatalf("%s expected nil restarts_kernel, got %v", tc.id, rk)
			}
		} else {
			if b, ok := rk.(bool); !ok || b != tc.wantRst {
				t.Fatalf("%s expected restarts_kernel=%v, got %v", tc.id, tc.wantRst, rk)
			}
		}
		if impact["scope"] == "" || impact["rollback"] == "" {
			t.Fatalf("%s missing scope or rollback: %v", tc.id, impact)
		}
	}
}

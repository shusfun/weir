package center

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/packages/contracts"
)

func TestProxyGroupSelectorParamRoundTrip(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	ex := s.Store.Ent.Exit.Create().
		SetRemark("sel-exit-param").
		SetTag("sel-exit-param").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.30").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	u := s.Store.Ent.User.GetX(ctx, 1)
	pol, err := loadPolicy(u)
	if err != nil {
		t.Fatal(err)
	}
	pol.Groups = append(pol.Groups, contracts.ProxyGroup{
		ID:              1,
		Name:            "AI 专线",
		Kind:            "fallback",
		Selector:        &contracts.ProxyGroupSelector{ExitIDs: []int{ex.ID}},
		IntervalSeconds: 60,
		ToleranceMS:     50,
	})
	pm, err := policyMap(pol)
	if err != nil {
		t.Fatal(err)
	}
	u.Update().SetProxyPolicy(pm).ExecX(ctx)

	loaded, err := loadProxyGroup(ctx, s, map[string]any{
		"user_id":  float64(u.ID),
		"group_id": float64(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	args["user_id"] = float64(u.ID)
	args["group_id"] = float64(1)
	args["name"] = "AI 专线新名"

	d := &Draft{
		ID:        "repro-selector-param",
		Kind:      "actions",
		Origin:    DraftOriginConsole,
		Status:    "passed",
		Explain:   "原样回传 selector",
		CreatedAt: time.Now().UTC(),
		Steps:     []DraftStep{{Action: "proxy.group_update", Args: args}},
	}
	if err := s.planDraft(ctx, d, false); err != nil {
		t.Fatalf("planDraft rejected loadProxyGroup output with selector: %v", err)
	}
}

func TestProxyGroupSelectorParamNegative(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	ex1 := s.Store.Ent.Exit.Create().
		SetRemark("sel-exit-1").
		SetTag("sel-exit-1").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.31").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	ex2 := s.Store.Ent.Exit.Create().
		SetRemark("sel-exit-2").
		SetTag("sel-exit-2").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.32").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	u := s.Store.Ent.User.GetX(ctx, 1)
	pol, err := loadPolicy(u)
	if err != nil {
		t.Fatal(err)
	}
	pol.Groups = []contracts.ProxyGroup{
		{
			ID:              1,
			Name:            "AI 专线",
			Kind:            "fallback",
			Selector:        &contracts.ProxyGroupSelector{ExitIDs: []int{ex1.ID}},
			IntervalSeconds: 60,
			ToleranceMS:     50,
		},
		{
			ID:              2,
			Name:            "普通组",
			Kind:            "url-test",
			Members:         []string{},
			IntervalSeconds: 60,
			ToleranceMS:     50,
		},
	}
	pm, err := policyMap(pol)
	if err != nil {
		t.Fatal(err)
	}
	u.Update().SetProxyPolicy(pm).ExecX(ctx)

	cases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "different_exit_id",
			args: map[string]any{
				"user_id":  float64(u.ID),
				"group_id": float64(1),
				"revision": float64(pol.Revision),
				"selector": map[string]any{"exit_ids": []any{float64(ex2.ID)}},
			},
		},
		{
			name: "extra_selector_field",
			args: map[string]any{
				"user_id":  float64(u.ID),
				"group_id": float64(1),
				"revision": float64(pol.Revision),
				"selector": map[string]any{"exit_ids": []any{float64(ex1.ID)}, "extra": "x"},
			},
		},
		{
			name: "non_selector_group_with_selector",
			args: map[string]any{
				"user_id":  float64(u.ID),
				"group_id": float64(2),
				"revision": float64(pol.Revision),
				"selector": map[string]any{"exit_ids": []any{float64(ex1.ID)}},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &Draft{
				ID:        "neg-" + tc.name,
				Kind:      "actions",
				Origin:    DraftOriginConsole,
				Status:    "passed",
				Explain:   "负向测试 selector",
				CreatedAt: time.Now().UTC(),
				Steps:     []DraftStep{{Action: "proxy.group_update", Args: tc.args}},
			}
			err := s.planDraft(ctx, d, false)
			if err == nil || !strings.Contains(err.Error(), "分组的 AI 选择器不能通过草稿修改") {
				t.Fatalf("expected selector reject, got %v", err)
			}
		})
	}

	after := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, u.ID))
	if after.Groups[0].Selector == nil || !slices.Equal(after.Groups[0].Selector.ExitIDs, []int{ex1.ID}) {
		t.Fatalf("selector group mutated: %+v", after.Groups[0])
	}
	if after.Groups[1].Selector != nil {
		t.Fatalf("non-selector group unexpectedly gained selector: %+v", after.Groups[1])
	}
}

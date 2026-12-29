package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
)

func TestCloneSubSnapshotDeepCopy(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	orig := &ent.SubSnapshot{
		ID:         7,
		UserID:     42,
		Digest:     "abc",
		OverrideAt: &now,
		Inputs: map[string]any{
			"groups": []any{
				map[string]any{
					"name":    "main",
					"enabled": true,
					"order":   float64(1),
					"num":     json.Number("123"),
					"members": []any{"a", "b"},
					"meta":    nil,
					"emptyM":  map[string]any{},
					"emptyS":  []any{},
				},
			},
		},
	}

	cp, err := cloneSubSnapshot(orig)
	if err != nil {
		t.Fatalf("cloneSubSnapshot unexpected error: %v", err)
	}
	if cp == nil {
		t.Fatalf("cloneSubSnapshot returned nil")
	}
	if cp == orig {
		t.Fatalf("cloneSubSnapshot returned same pointer")
	}

	// 修改拷贝的嵌套 map / slice / OverrideAt，原对象不得受影响。
	*cp.OverrideAt = cp.OverrideAt.Add(time.Hour)
	groups := cp.Inputs["groups"].([]any)
	g0 := groups[0].(map[string]any)
	g0["name"] = "mutated"
	g0["members"].([]any)[0] = "z"
	cp.Inputs["extra"] = "added"

	if !orig.OverrideAt.Equal(now) {
		t.Fatalf("orig.OverrideAt mutated: got %v want %v", orig.OverrideAt, now)
	}
	origG0 := orig.Inputs["groups"].([]any)[0].(map[string]any)
	if origG0["name"] != "main" {
		t.Fatalf("orig nested map mutated: got %v want main", origG0["name"])
	}
	if origG0["members"].([]any)[0] != "a" {
		t.Fatalf("orig nested slice mutated: got %v want a", origG0["members"].([]any)[0])
	}
	if origG0["num"] != json.Number("123") {
		t.Fatalf("orig json.Number changed: got %#v", origG0["num"])
	}
	if origG0["emptyM"] == nil || len(origG0["emptyM"].(map[string]any)) != 0 {
		t.Fatalf("empty map not preserved: %#v", origG0["emptyM"])
	}
	if origG0["emptyS"] == nil || len(origG0["emptyS"].([]any)) != 0 {
		t.Fatalf("empty slice not preserved: %#v", origG0["emptyS"])
	}
	if _, exists := orig.Inputs["extra"]; exists {
		t.Fatalf("orig top-level map mutated")
	}

	nilCp, err := cloneSubSnapshot(nil)
	if err != nil || nilCp != nil {
		t.Fatalf("cloneSubSnapshot(nil) = (%v, %v), want (nil, nil)", nilCp, err)
	}
}

func TestCloneSubSnapshotRejectsUnsupportedType(t *testing.T) {
	cases := []struct {
		name     string
		badValue any
		wantType string
	}{
		{name: "func", badValue: func() {}, wantType: "func()"},
		{name: "struct", badValue: struct{}{}, wantType: "struct {}"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cache subSnapshotCache
			st := &store.Store{}
			bad := &ent.SubSnapshot{
				ID:     1,
				UserID: 99,
				Inputs: map[string]any{
					"nested": []any{map[string]any{"bad": tc.badValue}},
				},
			}

			cp, err := cloneSubSnapshot(bad)
			if err == nil {
				t.Fatalf("expected cloneSubSnapshot to reject %s, got cp=%+v (Inputs=%#v)", tc.name, cp, cp.Inputs)
			}
			if cp != nil {
				t.Fatalf("expected nil copy on error, got %+v", cp)
			}
			if !strings.Contains(err.Error(), tc.wantType) {
				t.Fatalf("expected error %q to contain type %q", err.Error(), tc.wantType)
			}

			if err := cache.setOverride(st, 99, bad); err == nil {
				t.Fatalf("expected setOverride to fail for %s", tc.name)
			}
			if got, loaded, _, err := cache.getOverrideWithGen(st, 99); loaded || got != nil || err != nil {
				t.Fatalf("expected cache not to store failed override, got snap=%+v loaded=%v err=%v", got, loaded, err)
			}

			// 已有有效缓存条目不得被失败写入覆盖。
			valid := &ent.SubSnapshot{ID: 2, UserID: 99, Inputs: map[string]any{"ok": true}}
			if err := cache.setOverride(st, 99, valid); err != nil {
				t.Fatalf("setOverride valid failed: %v", err)
			}
			if err := cache.setOverride(st, 99, bad); err == nil {
				t.Fatalf("expected setOverride to fail for %s when overwriting", tc.name)
			}
			got, loaded, _, err := cache.getOverrideWithGen(st, 99)
			if err != nil || !loaded || got == nil || got.ID != 2 || got.Inputs["ok"] != true {
				t.Fatalf("existing cache entry corrupted: got=%+v loaded=%v err=%v", got, loaded, err)
			}
		})
	}
}

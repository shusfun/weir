package center

import (
	"slices"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func TestNodeTagsNormalizeAndValidation(t *testing.T) {
	parallelTest(t)
	// NFKC normalization, trim, lowercase, and order-preserving deduplication.
	got, err := normalizeNodeTags([]string{"  ＨＫ ", "BGP", "hk", "ａｂｃ－１", "bgp", "专线"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"hk", "bgp", "abc-1", "专线"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}

	// Empty input returns empty non-nil slice.
	empty, err := normalizeNodeTags(nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty tags: %v %v", empty, err)
	}

	// Empty / whitespace-only item rejected.
	if _, err := normalizeNodeTags([]string{"hk", " \u3000 "}); err == nil {
		t.Fatal("expected empty tag to fail")
	}

	// 32 runes accepted (both ASCII and CJK); 33 runes rejected.
	ok32 := strings.Repeat("港", 32)
	if tags, err := normalizeNodeTags([]string{ok32}); err != nil || len(tags) != 1 || tags[0] != ok32 {
		t.Fatalf("expected 32-rune tag to pass, got %v %v", tags, err)
	}
	if _, err := normalizeNodeTags([]string{strings.Repeat("港", 33)}); err == nil {
		t.Fatal("expected 33-rune tag to fail")
	}

	// 10 unique tags accepted (even with duplicates in input); 11 unique tags rejected.
	ten := []string{"t1", "t2", "T1", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "ｔ２"}
	if tags, err := normalizeNodeTags(ten); err != nil || len(tags) != 10 {
		t.Fatalf("expected 10 unique tags to pass, got %v %v", tags, err)
	}
	eleven := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11"}
	if _, err := normalizeNodeTags(eleven); err == nil {
		t.Fatal("expected 11 unique tags to fail")
	}
}

func TestNodeTagsCRUDAndSubscriptionIsolation(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "HK"}}
	s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("203.0.113.1").ExecX(t.Context())

	// Create node without tags -> tags must be [].
	plain := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(g.id),
		"preset":     "vless-reality",
		"skip_probe": true,
	}, 200)
	if tags, ok := plain["tags"].([]any); !ok || len(tags) != 0 {
		t.Fatalf("expected empty tags array on create, got %#v", plain["tags"])
	}

	// Create node with unnormalized tags -> persisted normalized and returned in create/list/detail.
	tagged := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(g.id),
		"preset":     "vless-reality",
		"name":       "港线主力",
		"tags":       []string{" ＨＫ ", "BGP", "hk", "专线"},
		"skip_probe": true,
	}, 200)
	nodeID := int(tagged["id"].(float64))
	assertTags := func(got any, want ...string) {
		t.Helper()
		arr, ok := got.([]any)
		if !ok || len(arr) != len(want) {
			t.Fatalf("tags mismatch: got %#v want %v", got, want)
		}
		for i, w := range want {
			if arr[i] != w {
				t.Fatalf("tag[%d] = %v want %v", i, arr[i], w)
			}
		}
	}
	assertTags(tagged["tags"], "hk", "bgp", "专线")

	detail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(nodeID), nil, 200)
	assertTags(detail["tags"], "hk", "bgp", "专线")

	list := mustJSON(t, admin, "GET", "/api/v1/admin/nodes", nil, 200)
	items := list["items"].([]any)
	found := false
	for _, item := range items {
		m := item.(map[string]any)
		if int(m["id"].(float64)) == nodeID {
			assertTags(m["tags"], "hk", "bgp", "专线")
			found = true
		}
	}
	if !found {
		t.Fatal("tagged node missing from list")
	}

	// PATCH name without tags preserves existing tags.
	renamed := mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nodeID), map[string]any{
		"name":       "港线主力-改",
		"skip_probe": true,
	}, 200)
	assertTags(renamed["tags"], "hk", "bgp", "专线")

	// PATCH tags replaces and normalizes.
	updated := mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nodeID), map[string]any{
		"tags":       []string{"ＩＥＰＬ", "iepl", "Low-Latency"},
		"skip_probe": true,
	}, 200)
	assertTags(updated["tags"], "iepl", "low-latency")

	// PATCH empty tags clears to [].
	cleared := mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nodeID), map[string]any{
		"tags":       []string{},
		"skip_probe": true,
	}, 200)
	assertTags(cleared["tags"])

	// Invalid tags return structured 400 invalid_node_tags on both create and update.
	for _, bad := range [][]string{
		{""},
		{strings.Repeat("a", 33)},
		{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"},
	} {
		errCreate := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id":    int(g.id),
			"preset":     "vless-reality",
			"tags":       bad,
			"skip_probe": true,
		}, 400)
		if errCreate["error"].(map[string]any)["code"] != "invalid_node_tags" {
			t.Fatalf("unexpected create error code: %v", errCreate)
		}
		errPatch := mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nodeID), map[string]any{
			"tags": bad,
		}, 400)
		if errPatch["error"].(map[string]any)["code"] != "invalid_node_tags" {
			t.Fatalf("unexpected patch error code: %v", errPatch)
		}
	}

	// Re-apply tags and verify ADR 0044 subscription naming & non-admin proxy view never expose or embed tags.
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nodeID), map[string]any{
		"tags":       []string{"secret-internal-tag", "bgp"},
		"skip_probe": true,
	}, 200)

	nodeEntity := s.Store.Ent.Node.GetX(t.Context(), nodeID)
	gateEntity := s.Store.Ent.Gate.GetX(t.Context(), int(g.id))
	exitEntity := s.Store.Ent.Exit.GetX(t.Context(), nodeEntity.ExitID)
	es := []subscriptionEntry{{node: nodeEntity, gate: gateEntity, exit: exitEntity}}
	s.nameSubscriptionEntries(t.Context(), &ent.User{Role: user.RoleAdmin}, es)
	if strings.Contains(es[0].Name, "secret-internal-tag") || strings.Contains(es[0].Name, "bgp") {
		t.Fatalf("ADR 0044 subscription line name polluted by Node.tags: %q", es[0].Name)
	}

	// Non-admin proxy view must not expose node tags.
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "taguser@example.test", "password": "TagUser2026", "all_nodes": true}, 200)
	userClient := login(t, s, "taguser@example.test", "TagUser2026")
	proxy := mustJSON(t, userClient, "GET", "/api/v1/proxy", nil, 200)
	for _, typ := range proxy["types"].([]any) {
		for _, n := range typ.(map[string]any)["nodes"].([]any) {
			if _, hasTags := n.(map[string]any)["tags"]; hasTags {
				t.Fatalf("non-admin proxy view leaked node tags: %v", n)
			}
		}
	}
	_ = ent.Node{}
}

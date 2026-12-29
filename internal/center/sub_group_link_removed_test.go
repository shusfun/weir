package center

import (
	"testing"
)

func TestSubGroupLinkAndLegacyGrantRoutesRemoved(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)

	// 旧 /sub/g/:token 订阅组链接与全部旧分配/分享接口均返回 404。
	anon := &testClient{t: t, router: s.Router()}
	if w := anon.do("GET", "/sub/g/anything-legacy-token-1234", nil, nil); w.Code != 404 {
		t.Fatalf("GET /sub/g/... = %d, want 404 (body=%s)", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/api/v1/me/groups", nil},
		{"PUT", "/api/v1/admin/subscriptions/profiles/1/grants", map[string]any{"user_ids": []int{}}},
		{"POST", "/api/v1/admin/subscriptions/profiles/1/share", map[string]any{"days": 7}},
		{"DELETE", "/api/v1/admin/subscriptions/profiles/1/share", nil},
		{"GET", "/api/v1/admin/users/1/subscription-groups", nil},
		{"PUT", "/api/v1/admin/users/1/subscription-groups", map[string]any{"profile_ids": []int{}}},
	} {
		if w := admin.do(tc.method, tc.path, tc.body, nil); w.Code != 404 {
			t.Fatalf("%s %s = %d, want 404 (body=%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// 原有 /sub/:token/group/:key（Shadowrocket 在用）不受影响，仍返回 200。
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "preset": "ss2022", "skip_probe": true}, 200)
	links := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := links[0].(map[string]any)["token"].(string)
	if w := anon.do("GET", "/sub/"+token+"/group/auto", nil, nil); w.Code != 200 {
		t.Fatalf("GET /sub/:token/group/auto = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
}

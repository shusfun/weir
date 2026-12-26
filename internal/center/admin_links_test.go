package center

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAdminLinksBulkEndpointAndAuth(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	fg.serveActions(t, s, nil)
	gid := int(fg.id)

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "Edge-HK",
		"public_host": "203.0.113.10",
	}, 200)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "HK-VLESS-1",
	}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "HK-VLESS-2",
	}, 200)
	n1ID := int(n1["id"].(float64))
	n2ID := int(n2["id"].(float64))

	expires := time.Now().Add(15 * 24 * time.Hour).UTC().Truncate(time.Second)
	u1 := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "bulk-links-1@example.test", "name": "Alice", "all_nodes": true, "expires_at": expires,
	}, 200)
	u1ID := int(u1["id"].(float64))
	u2 := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "bulk-links-2@example.test", "name": "Bob", "all_nodes": false, "node_ids": []int{n1ID},
	}, 200)
	u2ID := int(u2["id"].(float64))

	// 给 Alice 加一条仅含 n2 的链接，确保 all_nodes=false / node_ids / count 都被覆盖。
	mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(u1ID)+"/links", map[string]any{
		"name": "Alice-Backup", "all_nodes": false, "node_ids": []int{n2ID},
	}, 200)

	// 普通用户访问必须返回 403。
	member := login(t, s, "bulk-links-1@example.test", u1["password"].(string))
	member.router = admin.router
	mustJSON(t, member, "GET", "/api/v1/admin/links", nil, 403)
	mustJSON(t, member, "GET", "/api/v1/admin/links?user="+itoa(u1ID), nil, 403)

	// 非法/不存在 user 参数返回 400 / 404。
	mustJSON(t, admin, "GET", "/api/v1/admin/links?user=abc", nil, 400)
	mustJSON(t, admin, "GET", "/api/v1/admin/links?user=999999", nil, 404)

	// 全量查询一次拿到所有用户链接与节点摘要，且默认不下发 entries 凭据原文。
	allRes := mustJSON(t, admin, "GET", "/api/v1/admin/links", nil, 200)
	items, ok := allRes["items"].([]any)
	if !ok || len(items) < 2 {
		t.Fatalf("expected >= 2 user groups in /admin/links, got %v", allRes)
	}
	byUID := map[int]map[string]any{}
	for _, raw := range items {
		group := raw.(map[string]any)
		uObj := group["user"].(map[string]any)
		byUID[int(uObj["id"].(float64))] = group
	}

	for _, uid := range []int{u1ID, u2ID} {
		group, ok := byUID[uid]
		if !ok {
			t.Fatalf("missing user %d in /admin/links response", uid)
		}
		wantLinks := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links", nil, 200)["items"].([]any)
		gotLinks := group["links"].([]any)
		if len(gotLinks) != len(wantLinks) {
			t.Fatalf("user %d links len mismatch: got %d want %d", uid, len(gotLinks), len(wantLinks))
		}
		for i := range wantLinks {
			want := wantLinks[i].(map[string]any)
			got := gotLinks[i].(map[string]any)
			if _, hasEntries := got["entries"]; hasEntries {
				t.Fatalf("all-user /admin/links should omit entries for user %d link %v", uid, got["id"])
			}
			for _, field := range []string{"id", "name", "token", "url", "all_nodes", "node_ids", "chain_ids", "catalog_refs", "enabled", "used", "state", "nodes", "starts_at", "ends_at", "effective_ends_at", "brand_name", "import_name", "support_url", "logo_version"} {
				wb, _ := json.Marshal(want[field])
				gb, _ := json.Marshal(got[field])
				if string(wb) != string(gb) {
					t.Fatalf("user %d link[%d] field %s mismatch: got %s want %s", uid, i, field, gb, wb)
				}
			}
		}

		wantNodes := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/nodes", nil, 200)["items"].([]any)
		gotNodes := group["nodes"].([]any)
		wnb, _ := json.Marshal(wantNodes)
		gnb, _ := json.Marshal(gotNodes)
		if string(wnb) != string(gnb) {
			t.Fatalf("user %d nodes mismatch:\ngot:  %s\nwant: %s", uid, gnb, wnb)
		}

		// 用户摘要只含页面用到的字段，不泄露密码哈希/TOTP 等敏感字段。
		uObj := group["user"].(map[string]any)
		for _, secret := range []string{"password", "password_hash", "totp_secret", "node_ids"} {
			if _, exists := uObj[secret]; exists {
				t.Fatalf("user summary leaked unexpected field %q", secret)
			}
		}
		if _, hasExpiry := uObj["expiry_status"]; !hasExpiry {
			t.Fatalf("user summary missing expiry_status: %v", uObj)
		}
		if _, hasTraffic := uObj["traffic_state"]; !hasTraffic {
			t.Fatalf("user summary missing traffic_state: %v", uObj)
		}
	}

	// 单用户查询 ?user=<uid> 带 entries，且与逐用户接口完全一致。
	singleRes := mustJSON(t, admin, "GET", "/api/v1/admin/links?user="+itoa(u1ID), nil, 200)
	singleItems := singleRes["items"].([]any)
	if len(singleItems) != 1 {
		t.Fatalf("expected 1 user group for ?user=%d, got %d", u1ID, len(singleItems))
	}
	wantU1 := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(u1ID)+"/links", nil, 200)["items"].([]any)
	gotU1 := singleItems[0].(map[string]any)["links"].([]any)
	wJSON, _ := json.Marshal(wantU1)
	gJSON, _ := json.Marshal(gotU1)
	if string(wJSON) != string(gJSON) {
		t.Fatalf("single user links mismatch:\ngot:  %s\nwant: %s", gJSON, wJSON)
	}
}

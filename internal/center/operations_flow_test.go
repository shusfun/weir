package center

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
)

func TestAuditFiltersAndSummaryIncludeAllPages(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	builders := make([]*ent.AuditCreate, 1105)
	for i := range builders {
		result := "ok"
		if i%2 == 0 {
			result = "denied policy"
		}
		builders[i] = s.Store.Ent.Audit.Create().SetActor(1).SetAction("fixture.aggregate").SetTarget("aggregate-fixture").SetResult(result).SetCreatedAt(time.Now().Add(-time.Minute))
	}
	s.Store.Ent.Audit.CreateBulk(builders...).SaveX(ctx)
	filtered := mustJSON(t, admin, "GET", "/api/v1/admin/audit?kind=failed&q=aggregate-fixture&page_size=20&page=2", nil, 200)
	if filtered["total"] != float64(553) || len(filtered["items"].([]any)) != 20 {
		t.Fatal(filtered)
	}
	start := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	summary := mustJSON(t, admin, "GET", "/api/v1/admin/audit/summary?days=1&today_from="+url.QueryEscape(start), nil, 200)
	total := 0
	for _, v := range summary["buckets"].([]any) {
		total += int(v.(map[string]any)["total"].(float64))
	}
	if total < 1105 || summary["today"].(map[string]any)["failed"].(float64) < 553 {
		t.Fatal("truncated summary", summary)
	}
}

func TestSubscriptionPreviewAuthorizationAndNoPullRecord(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "preset": "ss2022"}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "preview@example.test", "password": "Passw0rd", "quota": int64(10 << 30), "all_nodes": false, "node_ids": []int{int(n["id"].(float64))}}, 200)
	uid := int(u["id"].(float64))
	client := login(t, s, "preview@example.test", "Passw0rd")
	links := s.Store.Ent.Link.Query().AllX(t.Context())
	preview := mustJSON(t, client, "GET", "/api/v1/proxy/preview?target=clash", nil, 200)
	if !strings.Contains(preview["body"].(string), "proxies:") {
		t.Fatal("wrong selected format", preview)
	}
	mustJSON(t, client, "GET", "/api/v1/proxy/preview?user=1&target=clash", nil, 403)
	mustJSON(t, client, "GET", "/api/v1/admin/audit/summary?days=1", nil, 403)
	mustJSON(t, client, "GET", "/api/v1/admin/center/local-gate", nil, 403)
	for _, before := range links {
		after := s.Store.Ent.Link.GetX(t.Context(), before.ID)
		if !equalTime(before.LastUsedAt, after.LastUsedAt) {
			t.Fatal("preview counted as pull", uid)
		}
	}
}

func equalTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

func TestDeletedNodeCancelsPendingProbeAndRejectsLateResult(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	created := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g.id, "preset": "ss2022"}, 200)
	id := int(created["id"].(float64))
	mustJSON(t, admin, "DELETE", "/api/v1/admin/nodes/"+itoa(id), nil, 204)
	for _, key := range []string{pendingNodeProbePrefix + itoa(id), nodeTestKey(id)} {
		if _, ok, err := s.Store.KV.Get(t.Context(), key); err != nil || ok {
			t.Fatal("deleted node retains probe", key, err)
		}
	}
	if err := s.storeNodeTest(t.Context(), id, nodeTestResult{Status: "passed"}); !ent.IsNotFound(err) {
		t.Fatal("late receipt accepted", err)
	}
}

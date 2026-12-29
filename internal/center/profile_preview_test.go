package center

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/internal/subscription"
)

func TestPreviewNodesUsesCache(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer upstream.Close()
	s.AllowPrivateSources = true
	cached := s.Store.Ent.SubSource.Create().SetName("机场A").SetURL(upstream.URL + "/a").SetNodeCache(true).SaveX(ctx)
	empty := s.Store.Ent.SubSource.Create().SetName("机场B").SetURL(upstream.URL + "/b").SaveX(ctx)
	raw := []string{
		"trojan://p1@198.51.100.1:443?sni=example.com#香港 01 x0.5",
		"trojan://p2@198.51.100.2:443?sni=example.com#香港 02 x2",
		"trojan://p3@198.51.100.3:443?sni=example.com#日本 01",
		"trojan://p4@198.51.100.4:443?sni=example.com#香港 03",
	}
	source := toSource(cached)
	kvCache{s}.ForSource(source, subgroup.SourceUserAgent(source, "clash-meta/2.5.0")).Store(ctx, cached.ID, raw)
	latency := 42
	checked := time.Now().UTC()
	if err := s.saveSourceHealth(ctx, sourceHealth{SourceID: cached.ID, Generation: sourceGeneration(raw), CheckedAt: &checked, Location: "center",
		Nodes: map[string]sourceNodeHealth{
			subscription.InventoryIdentity(raw[0]): {Status: nodeAlive, LatencyMS: &latency},
			subscription.InventoryIdentity(raw[3]): {Status: nodeFailed, Why: "timeout"},
		}}); err != nil {
		t.Fatal(err)
	}

	draft := map[string]any{"name": "草稿", "source_ids": []int{cached.ID, empty.ID}, "settings": map[string]any{
		"pick": map[string]any{"regions": []string{"香港"}, "max_multiplier": 1, "include_unlabeled_multiplier": true, "only_alive": true}}}
	out := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles/preview-nodes", draft, 200)
	if hits.Load() != 0 {
		t.Fatalf("preview fetched upstream %d times", hits.Load())
	}
	nodes := out["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %v", nodes)
	}
	node := nodes[0].(map[string]any)
	if node["name"] != "🇭🇰 机场A - 香港 01 x0.5" || node["region"] != "香港" || node["multiplier"].(float64) != 0.5 || node["status"] != nodeAlive ||
		node["latency_ms"].(float64) != 42 || node["source_id"].(float64) != float64(cached.ID) || node["source_name"] != "机场A" {
		t.Fatalf("node = %v", node)
	}
	removed := map[string]float64{}
	for _, step := range out["steps"].([]any) {
		m := step.(map[string]any)
		removed[m["step"].(string)] = m["removed"].(float64)
	}
	if removed[subgroup.StepRegion] != 1 || removed[subgroup.StepMultiplier] != 1 || removed[subgroup.StepAlive] != 1 {
		t.Fatalf("steps = %v", out["steps"])
	}
	if out["merged"].(float64) != 4 || len(out["available"].(map[string]any)["regions"].([]any)) != 2 {
		t.Fatalf("summary = %v %v", out["merged"], out["available"])
	}
	var missing map[string]any
	for _, item := range out["sources"].([]any) {
		if m := item.(map[string]any); m["source_id"].(float64) == float64(empty.ID) {
			missing = m
		}
	}
	if missing == nil || missing["error"] != "source_not_cached" {
		t.Fatalf("uncached source = %v", out["sources"])
	}
	// 预览不改源状态，也不写输出缓存。
	if got := s.Store.Ent.SubSource.GetX(ctx, empty.ID); got.LastError != "" {
		t.Fatalf("preview recorded source error: %q", got.LastError)
	}
	// 坏的挑选条件在入口拒绝。
	draft["settings"] = map[string]any{"pick": map[string]any{"max_multiplier": 0}}
	mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles/preview-nodes", draft, 400)
	draft["settings"] = map[string]any{"pick": map[string]any{"unknown": true}}
	mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles/preview-nodes", draft, 400)
	if hits.Load() != 0 {
		t.Fatalf("preview fetched upstream %d times", hits.Load())
	}
}

package center

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
)

// maxAdminEdgePoolListBytes 约束单池含千级候选时 GET /api/v1/admin/edge-pools 的响应体上限。
const maxAdminEdgePoolListBytes = 64 * 1024

func seedLargeMixedEdgePool(t *testing.T) (*Server, *testClient, int, int) {
	t.Helper()
	s, admin, g := setupGate(t)
	ctx := t.Context()
	exDirect, err := s.directExit(ctx, s.Store.Ent, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	pool := s.Store.Ent.EdgePool.Create().SetName("CF-Slim-Pool").SaveX(ctx)
	const total = 1005
	// active: 10, shadow: 15, proposed: 100, quarantined: 20 (前 5 条 quarantine_count=3 触发 recommend_retire), retired: 860 (前 4 条 quarantine_count=4 不计入建议退役提示)
	for i := 0; i < total; i++ {
		st := edgecandidate.StateRetired
		qCount := 0
		switch {
		case i < 10:
			st = edgecandidate.StateActive
		case i < 25:
			st = edgecandidate.StateShadow
		case i < 125:
			st = edgecandidate.StateProposed
		case i < 145:
			st = edgecandidate.StateQuarantined
			if i < 130 {
				qCount = 3
			} else {
				qCount = 1
			}
		case i < 149:
			st = edgecandidate.StateRetired
			qCount = 4
		}
		a := 1 + (i / 250)
		b := i % 250
		s.Store.Ent.EdgeCandidate.Create().
			SetPoolID(pool.ID).
			SetCode(fmt.Sprintf("%08x", i+1)).
			SetAddr(fmt.Sprintf("104.18.%d.%d", a, b)).
			SetPort(443).
			SetLabel(fmt.Sprintf("CF-%04d", i+1)).
			SetState(st).
			SetPriority(i).
			SetQuarantineCount(qCount).
			SetSource("manual").
			SetStateReason("seed").
			ExecX(ctx)
	}
	n := s.Store.Ent.Node.Create().
		SetGateID(int(g.id)).
		SetExitID(exDirect.ID).
		SetName("CF-Slim-Node").
		SetKernel("xray").
		SetProtocol("vless").
		SetNetwork("grpc").
		SetSecurity("tls").
		SetPort(24010).
		SetEdgeMode("edge+direct").
		SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test"}).
		SaveX(ctx)
	// 仅给前 2 个候选写评分，验证 /scores 返回的候选图表元数据只含已评分候选且字段精简。
	now := time.Now().UTC().Truncate(time.Minute)
	for i := 0; i < 2; i++ {
		s.Store.Ent.EdgeScore.Create().
			SetNodeID(n.ID).
			SetCandidateCode(fmt.Sprintf("%08x", i+1)).
			SetBucketID(netbucket.BucketGlobal).
			SetSourceBucketID(netbucket.BucketGlobal).
			SetDistinctUsers(4).
			SetKAnonReady(true).
			SetReachability(0.95).
			SetCompositeScore(0.88).
			SetComputedAt(now).
			ExecX(ctx)
	}
	return s, admin, pool.ID, n.ID
}

func TestEdgePoolListAndDetailOmitCandidatesUnderSizeLimit(t *testing.T) {
	parallelTest(t)
	_, admin, poolID, _ := seedLargeMixedEdgePool(t)

	w := admin.do("GET", "/api/v1/admin/edge-pools", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET /api/v1/admin/edge-pools status=%d body=%s", w.Code, w.Body.String())
	}
	raw := w.Body.Bytes()
	if len(raw) >= maxAdminEdgePoolListBytes {
		t.Fatalf("GET /api/v1/admin/edge-pools body too large: %d bytes (limit %d)", len(raw), maxAdminEdgePoolListBytes)
	}
	var resp struct {
		EdgePools []map[string]any `json:"edge_pools"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode /admin/edge-pools: %v", err)
	}
	if len(resp.EdgePools) != 1 {
		t.Fatalf("got %d pools, want 1", len(resp.EdgePools))
	}
	checkPoolSummary := func(label string, p map[string]any) {
		t.Helper()
		if _, exists := p["candidates"]; exists {
			t.Fatalf("%s unexpectedly embeds candidates", label)
		}
		if p["candidate_count"] != float64(1005) {
			t.Fatalf("%s candidate_count=%v, want 1005", label, p["candidate_count"])
		}
		if p["active_count"] != float64(10) {
			t.Fatalf("%s active_count=%v, want 10", label, p["active_count"])
		}
		if p["recommend_retire_count"] != float64(5) {
			t.Fatalf("%s recommend_retire_count=%v, want 5", label, p["recommend_retire_count"])
		}
		counts, ok := p["counts"].(map[string]any)
		if !ok {
			t.Fatalf("%s missing counts: %T", label, p["counts"])
		}
		wantCounts := map[string]float64{
			"active":      10,
			"shadow":      15,
			"proposed":    100,
			"quarantined": 20,
			"retired":     860,
		}
		for k, want := range wantCounts {
			if counts[k] != want {
				t.Fatalf("%s counts[%s]=%v, want %v", label, k, counts[k], want)
			}
		}
		if _, ok := p["object_state"].(map[string]any); !ok {
			t.Fatalf("%s missing object_state", label)
		}
	}
	checkPoolSummary("list", resp.EdgePools[0])

	detail := mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools/"+itoa(poolID), nil, 200)
	checkPoolSummary("detail", detail)
}

func TestEdgePoolCandidatesPaginationFiltersValidationAndAuth(t *testing.T) {
	parallelTest(t)
	s, admin, poolID, _ := seedLargeMixedEdgePool(t)
	base := "/api/v1/admin/edge-pools/" + itoa(poolID) + "/candidates"

	// 默认 limit=50 offset=0
	defResp := mustJSON(t, admin, "GET", base, nil, 200)
	if defResp["total"] != float64(1005) || defResp["filtered_total"] != float64(1005) {
		t.Fatalf("default totals=%v/%v, want 1005/1005", defResp["total"], defResp["filtered_total"])
	}
	if defResp["limit"] != float64(50) || defResp["offset"] != float64(0) {
		t.Fatalf("default limit/offset=%v/%v, want 50/0", defResp["limit"], defResp["offset"])
	}
	defList, ok := defResp["candidates"].([]any)
	if !ok || len(defList) != 50 {
		t.Fatalf("default candidates len=%d, want 50", len(defList))
	}

	// 两页不重叠且顺序稳定
	p1 := mustJSON(t, admin, "GET", base+"?limit=20&offset=0", nil, 200)
	p2 := mustJSON(t, admin, "GET", base+"?limit=20&offset=20", nil, 200)
	c1 := p1["candidates"].([]any)
	c2 := p2["candidates"].([]any)
	if len(c1) != 20 || len(c2) != 20 {
		t.Fatalf("paged len=%d,%d want 20,20", len(c1), len(c2))
	}
	if c1[0].(map[string]any)["code"] != "00000001" || c2[0].(map[string]any)["code"] != "00000015" {
		t.Fatalf("unexpected page ordering: p1[0]=%v p2[0]=%v", c1[0].(map[string]any)["code"], c2[0].(map[string]any)["code"])
	}

	// 状态筛选 + counts 始终反映全池
	filtered := mustJSON(t, admin, "GET", base+"?state=quarantined&limit=10&offset=5", nil, 200)
	if filtered["total"] != float64(1005) || filtered["filtered_total"] != float64(20) {
		t.Fatalf("filtered totals=%v/%v, want 1005/20", filtered["total"], filtered["filtered_total"])
	}
	fc := filtered["candidates"].([]any)
	if len(fc) != 10 {
		t.Fatalf("filtered len=%d, want 10", len(fc))
	}
	for _, raw := range fc {
		if raw.(map[string]any)["state"] != "quarantined" {
			t.Fatalf("unexpected state in filtered page: %v", raw)
		}
	}
	fCounts := filtered["counts"].(map[string]any)
	if fCounts["active"] != float64(10) || fCounts["quarantined"] != float64(20) {
		t.Fatalf("unexpected counts on filtered response: %v", fCounts)
	}

	// 越界 offset 返回空切片
	emptyPage := mustJSON(t, admin, "GET", base+"?state=active&limit=10&offset=50", nil, 200)
	if emptyPage["filtered_total"] != float64(10) || len(emptyPage["candidates"].([]any)) != 0 {
		t.Fatalf("expected empty slice past end, got %v", emptyPage)
	}

	// 非法参数返回 400 + 对应错误码
	for _, tc := range []struct {
		query    string
		wantCode string
	}{
		{"?limit=0", "invalid_limit"},
		{"?limit=501", "invalid_limit"},
		{"?limit=-1", "invalid_limit"},
		{"?limit=abc", "invalid_limit"},
		{"?offset=-1", "invalid_offset"},
		{"?offset=abc", "invalid_offset"},
		{"?state=bogus", "invalid_candidate_state"},
	} {
		errResp := mustJSON(t, admin, "GET", base+tc.query, nil, 400)
		errObj, _ := errResp["error"].(map[string]any)
		if errObj == nil || errObj["code"] != tc.wantCode {
			t.Fatalf("GET %s error=%v, want code %s", tc.query, errResp["error"], tc.wantCode)
		}
	}

	// 不存在的池返回 404
	mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools/999999/candidates", nil, 404)

	// 普通用户必须返回 403
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "edge-slim-user@example.test", "name": "普通用户", "password": "Passw0rd",
	}, 200)
	ordinary := login(t, s, "edge-slim-user@example.test", "Passw0rd")
	for _, path := range []string{
		"/api/v1/admin/edge-pools",
		"/api/v1/admin/edge-pools/" + itoa(poolID),
		base,
		"/api/v1/admin/edge-pools/" + itoa(poolID) + "/scores",
	} {
		w := ordinary.do("GET", path, nil, nil)
		if w.Code != 403 {
			t.Fatalf("ordinary GET %s status=%d, want 403", path, w.Code)
		}
	}
}

func TestEdgePoolScoresIncludesCompactChartCandidates(t *testing.T) {
	parallelTest(t)
	_, admin, poolID, nodeID := seedLargeMixedEdgePool(t)
	resp := mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools/"+itoa(poolID)+"/scores?node_id="+itoa(nodeID), nil, 200)
	cands, ok := resp["candidates"].([]any)
	if !ok {
		t.Fatalf("scores response missing candidates chart metadata: %v", resp)
	}
	if len(cands) != 2 {
		t.Fatalf("expected 2 scored candidates, got %d", len(cands))
	}
	first := cands[0].(map[string]any)
	for _, k := range []string{"code", "addr", "port", "label", "state"} {
		if _, exists := first[k]; !exists {
			t.Fatalf("chart candidate missing %q: %v", k, first)
		}
	}
	for _, forbidden := range []string{"state_reason", "created_at", "last_seen_at", "quarantine_count", "recommend_retire"} {
		if _, exists := first[forbidden]; exists {
			t.Fatalf("chart candidate unexpectedly includes %q: %v", forbidden, first)
		}
	}
}

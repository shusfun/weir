package center

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
)

// maxAdminNodeListBytes 约束 3 个优选节点共用千级候选池时 GET /api/v1/admin/nodes 的响应体上限。
const maxAdminNodeListBytes = 64 * 1024

func seedLargeZeroActiveEdgePool(t *testing.T) (*Server, *testClient, int, []int) {
	t.Helper()
	s, admin, g := setupGate(t)
	ctx := t.Context()
	exDirect, err := s.directExit(ctx, s.Store.Ent, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	pool := s.Store.Ent.EdgePool.Create().SetName("CF-Large-Pool").SaveX(ctx)
	const total = 1005
	for i := 0; i < total; i++ {
		st := edgecandidate.StateRetired
		if i < 120 {
			st = edgecandidate.StateProposed
		} else if i < 124 {
			st = edgecandidate.StateQuarantined
		}
		a := 1 + (i / 250)
		b := i % 250
		s.Store.Ent.EdgeCandidate.Create().
			SetPoolID(pool.ID).
			SetCode(fmt.Sprintf("%08x", i+1)).
			SetAddr(fmt.Sprintf("104.16.%d.%d", a, b)).
			SetLabel(fmt.Sprintf("CF-%04d", i+1)).
			SetState(st).
			SetSource("feed").
			SetStateReason("seed").
			ExecX(ctx)
	}
	nodeIDs := make([]int, 0, 3)
	for i := 0; i < 3; i++ {
		n := s.Store.Ent.Node.Create().
			SetGateID(int(g.id)).
			SetExitID(exDirect.ID).
			SetName(fmt.Sprintf("CF-Node-%d", i+1)).
			SetKernel("xray").
			SetProtocol("vless").
			SetNetwork("grpc").
			SetSecurity("tls").
			SetPort(24000 + i).
			SetEdgeMode("edge+direct").
			SetEdgePoolID(pool.ID).
			SetSettings(map[string]any{"cdn_host": "cdn.example.test"}).
			SaveX(ctx)
		nodeIDs = append(nodeIDs, n.ID)
	}
	return s, admin, pool.ID, nodeIDs
}

func TestNodeListOmitsEdgeCandidatesUnderSizeLimit(t *testing.T) {
	parallelTest(t)
	_, admin, _, nodeIDs := seedLargeZeroActiveEdgePool(t)

	w := admin.do("GET", "/api/v1/admin/nodes", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET /api/v1/admin/nodes status=%d body=%s", w.Code, w.Body.String())
	}
	raw := w.Body.Bytes()
	if len(raw) >= maxAdminNodeListBytes {
		t.Fatalf("GET /api/v1/admin/nodes body too large: %d bytes (limit %d)", len(raw), maxAdminNodeListBytes)
	}
	var resp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode /admin/nodes: %v", err)
	}
	if len(resp.Items) != len(nodeIDs) {
		t.Fatalf("got %d nodes, want %d", len(resp.Items), len(nodeIDs))
	}
	for _, item := range resp.Items {
		if _, exists := item["edge_candidates"]; exists {
			t.Fatalf("node %v unexpectedly embeds edge_candidates", item["id"])
		}
		summary, ok := item["edge_summary"].(map[string]any)
		if !ok {
			t.Fatalf("node %v missing edge_summary: %T", item["id"], item["edge_summary"])
		}
		if summary["total"] != float64(1005) {
			t.Fatalf("node %v edge_summary.total=%v, want 1005", item["id"], summary["total"])
		}
	}

	detail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(nodeIDs[0]), nil, 200)
	if _, exists := detail["edge_candidates"]; exists {
		t.Fatalf("node detail unexpectedly embeds edge_candidates")
	}
	paged := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(nodeIDs[0])+"/edge-candidates?limit=20&offset=0", nil, 200)
	if paged["total"] != float64(1005) {
		t.Fatalf("paged total=%v, want 1005", paged["total"])
	}
	cands, ok := paged["edge_candidates"].([]any)
	if !ok || len(cands) != 20 {
		t.Fatalf("paged edge_candidates len=%d, want 20", len(cands))
	}
}

func TestEdgePoolZeroActiveStateReportedAsUnhealthy(t *testing.T) {
	parallelTest(t)
	s, admin, poolID, _ := seedLargeZeroActiveEdgePool(t)
	ctx := t.Context()

	ctxResp := mustJSON(t, admin, "GET", "/api/v1/objects/edge_pool/"+itoa(poolID)+"/context", nil, 200)
	state, _ := ctxResp["state"].(map[string]any)
	if state == nil || state["status"] == "ok" || state["status"] == "idle" {
		t.Fatalf("expected non-ok state for zero-active pool with 3 nodes, got %+v", state)
	}
	reason, _ := state["reason"].(string)
	if !strings.Contains(reason, "没有可用 IP") || !strings.Contains(reason, "3 个节点受影响") {
		t.Fatalf("unexpected reason for zero-active pool: %q", reason)
	}

	poolsResp := mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools", nil, 200)
	pools, _ := poolsResp["edge_pools"].([]any)
	if len(pools) != 1 {
		t.Fatalf("got %d pools, want 1", len(pools))
	}
	pMap := pools[0].(map[string]any)
	pState, _ := pMap["object_state"].(map[string]any)
	if pState == nil || pState["status"] != state["status"] || pState["reason"] != state["reason"] {
		t.Fatalf("pool list object_state %+v does not match context state %+v", pState, state)
	}
	if pMap["affected_node_count"] != float64(3) {
		t.Fatalf("affected_node_count=%v, want 3", pMap["affected_node_count"])
	}

	// 将其中一个节点改为纯 edge（无直连回退），状态应升级为 failed。
	n := s.Store.Ent.Node.Query().FirstX(ctx)
	s.Store.Ent.Node.UpdateOneID(n.ID).SetEdgeMode("edge").ExecX(ctx)
	ctxResp2 := mustJSON(t, admin, "GET", "/api/v1/objects/edge_pool/"+itoa(poolID)+"/context", nil, 200)
	state2, _ := ctxResp2["state"].(map[string]any)
	if state2["status"] != "failed" {
		t.Fatalf("expected failed state when edge-only node has 0 active IPs, got %+v", state2)
	}
}

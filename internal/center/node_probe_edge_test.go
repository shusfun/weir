package center

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
)

func TestCheckStaleReachabilitiesSkipsFreshNodesUnderLock(t *testing.T) {
	var calls atomic.Int32
	s, _, n := readyDeployedNode(t, "ss2022", withDeployedProbe(nil), withBatchNodeProbe(func(_ context.Context, opts nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
		// batchNodeProbeFn 全仓仅两个调用方：reach_probe.go (PublicOnly=false) 与 subscription_probe.go (PublicOnly=true)。
		// 按调用来源字段 opts.PublicOnly 区分，不依赖 ctx.Value 传递，避免 ctx 丢失导致假阴性。
		if !opts.PublicOnly {
			calls.Add(1)
		}
		out := map[string]nodeprobe.Check{}
		for _, p := range opts.Proxies {
			out[fmt.Sprint(p["name"])] = nodeprobe.Check{Status: "passed", LatencyMS: 12}
		}
		return out, nil
	}))
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	now := time.Now().UTC()
	s.Store.Ent.Gate.UpdateOne(g).SetPublicHost("203.0.113.10").SetLastSeenAt(now).SetAppliedRevision(g.ConfigRevision).ExecX(ctx)
	g = s.Store.Ent.Gate.GetX(ctx, n.GateID)

	// 首次强制探测写入新鲜结果与指纹。
	s.checkReachabilities(ctx, []int{n.ID})
	if calls.Load() != 1 {
		t.Fatalf("initial batch calls = %d, want 1", calls.Load())
	}
	// 在新鲜窗口内再次执行后台检查，持锁复检应跳过，不再重复拉起 mihomo。
	s.checkStaleReachabilities(ctx, []int{n.ID}, 5*time.Minute)
	if calls.Load() != 1 {
		t.Fatalf("stale check re-ran fresh node: calls = %d, want 1", calls.Load())
	}
	// 手动强制检查（maxAge=0）仍应立即执行。
	s.checkReachabilities(ctx, []int{n.ID})
	if calls.Load() != 2 {
		t.Fatalf("forced check calls = %d, want 2", calls.Load())
	}
}

func TestNodeEdgeProbeFromColocatedCenter(t *testing.T) {
	called := map[string]bool{}
	s, admin, n := readyDeployedNode(t, "vless-reality",
		withEdgeCandidateProbeCooldown(0),
		withDeployedProbe(func(_ context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
			proxy := opt.Client.Proxies[0]
			if proxy["servername"] != "cdn.example.test" || proxy["network"] != "grpc" || proxy["skip-cert-verify"] != nil {
				t.Errorf("invalid edge probe dial: servername=%v network=%v insecure=%v", proxy["servername"], proxy["network"], proxy["skip-cert-verify"])
			}
			if grpcOpts, _ := proxy["grpc-opts"].(map[string]any); grpcOpts == nil || !strings.HasSuffix(fmt.Sprint(grpcOpts["grpc-service-name"]), "-probe") {
				t.Errorf("expected edge probe grpc-service-name with -probe suffix, got %v", proxy["grpc-opts"])
			}
			called[fmt.Sprint(proxy["server"])] = true
			return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 19}, UDP: nodeprobe.Check{Status: "passed"}}, nil
		}),
	)
	ctx := t.Context()
	pool := s.Store.Ent.EdgePool.Create().SetName("同机实测").SaveX(ctx)
	c1 := s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010001").SetAddr("104.16.1.2").SetLabel("一").SetState(edgecandidate.StateActive).SaveX(ctx)
	c2 := s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010002").SetAddr("104.16.1.3").SetLabel("二").SetState(edgecandidate.StateActive).SaveX(ctx)
	c3 := s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010003").SetAddr("104.16.1.4").SetLabel("Shadow").SetState(edgecandidate.StateShadow).SaveX(ctx)
	n = n.Update().SetPort(2053).SetNetwork("grpc").SetSecurity("tls").SetEdgeMode("edge").SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir"}).SaveX(ctx)
	s.Store.Ent.Gate.UpdateOneID(n.GateID).SetCenterURL("http://127.0.0.1:22341").ExecX(ctx)
	path := "/api/v1/admin/nodes/" + itoa(n.ID) + "/test"
	out := mustJSON(t, admin, "POST", path, map[string]any{"include_edge": true}, 200)
	results := out["edge_results"].(map[string]any)
	if out["primary_path"] != "edge" || len(results) != 3 || !called["104.16.1.2"] || !called["104.16.1.3"] || !called["104.16.1.4"] {
		t.Fatalf("batch paths: %v", out)
	}
	for _, cd := range []*ent.EdgeCandidate{c1, c2} {
		r := s.loadCandidateNodeTest(ctx, n, cd)
		if r == nil || r.External != "passed" || r.TCP.LatencyMS != 19 {
			raw, exists, err := s.Store.KV.Get(ctx, nodeEdgeTestKey(n.ID, cd.Code))
			t.Fatalf("stored edge result for %s: %+v, raw=%q exists=%t err=%v result=%v", cd.Code, r, raw, exists, err, results[cd.Code])
		}
	}
	if r := s.loadNodeTest(ctx, n); r != nil {
		t.Fatalf("edge result changed direct result: %+v", r)
	}
	outShadow := mustJSON(t, admin, "POST", path, map[string]any{"candidate_code": c3.Code}, 200)
	if len(outShadow["edge_results"].(map[string]any)) != 1 || !called["104.16.1.4"] {
		t.Fatalf("shadow edge probe: %v", outShadow)
	}
	if sr := s.loadCandidateNodeTest(ctx, n, c3); sr == nil || sr.External != "passed" || sr.TCP.LatencyMS != 19 {
		t.Fatalf("shadow probe was not cached: %+v", sr)
	}
	out = mustJSON(t, admin, "POST", path, map[string]any{"candidate_code": c2.Code}, 200)
	if len(out["edge_results"].(map[string]any)) != 1 {
		t.Fatalf("single edge probe: %v", out)
	}

	// 私网/不可探测候选必须拒绝并标为 unknown，不能伪报 passed。
	cPrivate := s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010004").SetAddr("10.0.0.5").SetLabel("私网热备").SetState(edgecandidate.StateShadow).SaveX(ctx)
	badRes, badErr := s.probeEdgeCandidate(ctx, n, cPrivate, 0, JobRun{})
	if badErr == nil || badRes.Status != "unknown" || badRes.External != "unknown" {
		t.Fatalf("unprobeable shadow should return unknown and error, got res=%+v err=%v", badRes, badErr)
	}
}

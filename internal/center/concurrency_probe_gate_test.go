package center

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/packages/contracts"
)

func grantGateConcurrencyCap(t *testing.T, s *Server, gateID int) {
	t.Helper()
	ctx := t.Context()
	caps, _ := s.Store.Tasks.Capabilities(ctx, gateID)
	if caps.Tasks == nil {
		caps.Tasks = map[string]int{}
	}
	caps.Tasks[contracts.TaskConcurrencyProbe] = contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe)
	if err := s.Store.Tasks.SetCapabilities(ctx, gateID, caps); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrencyApplyCenterBottleneck(t *testing.T) {
	mbps10 := 10.0
	maxC := 4
	peak := 1_200_000.0
	agg := 1_200_000.0
	low := 500_000.0

	t.Run("throughput_hits_threshold", func(t *testing.T) {
		res := contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 "step",
			PayloadBytes:         contracts.ConcurrencyPayloadNone,
			MaxStableConcurrency: &maxC,
			PeakAggregateBps:     &peak,
			Stage:                contracts.ProbeStageBoth,
			ByteBudgetUsed:       4 << 20,
			ByteBudgetLimit:      contracts.DefaultThroughputByteBudget,
			Throughput: &contracts.ThroughputStageResult{
				Status:       contracts.ThroughputStatusOK,
				CDN:          contracts.ProbeCDNCloudflare,
				Connections:  2,
				TotalBytes:   4 << 20,
				DurationMS:   3400,
				AggregateBps: &agg,
				PerConnBps:   &low,
			},
		}
		applyCenterBottleneck(&res, &mbps10)
		if !res.CenterBottleneck {
			t.Fatalf("expected CenterBottleneck=true, got false: %+v", res)
		}
		if res.MaxStableConcurrency != nil || res.PeakAggregateBps != nil {
			t.Fatalf("expected nil MaxStableConcurrency and PeakAggregateBps, got %v / %v", res.MaxStableConcurrency, res.PeakAggregateBps)
		}
		if res.BottleneckReason == "" || !strings.Contains(res.BottleneckReason, "10.0") || !strings.Contains(res.BottleneckReason, "9.6") {
			t.Fatalf("unexpected BottleneckReason: %q", res.BottleneckReason)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("result Validate() failed after applyCenterBottleneck: %v", err)
		}
	})

	t.Run("peak_aggregate_fallback_hits_threshold", func(t *testing.T) {
		p := peak
		c := maxC
		res := contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 "step",
			PayloadBytes:         contracts.ConcurrencyPayloadNone,
			MaxStableConcurrency: &c,
			PeakAggregateBps:     &p,
		}
		applyCenterBottleneck(&res, &mbps10)
		if !res.CenterBottleneck || res.MaxStableConcurrency != nil || res.PeakAggregateBps != nil || res.BottleneckReason == "" {
			t.Fatalf("expected peak fallback bottleneck, got %+v", res)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("result Validate() failed: %v", err)
		}
	})

	t.Run("below_threshold_not_marked", func(t *testing.T) {
		c := maxC
		p := low
		res := contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 "step",
			PayloadBytes:         contracts.ConcurrencyPayloadNone,
			MaxStableConcurrency: &c,
			PeakAggregateBps:     &p,
			Throughput: &contracts.ThroughputStageResult{
				Status:       contracts.ThroughputStatusOK,
				AggregateBps: &low,
			},
		}
		applyCenterBottleneck(&res, &mbps10)
		if res.CenterBottleneck || res.MaxStableConcurrency == nil || res.PeakAggregateBps == nil || res.BottleneckReason != "" {
			t.Fatalf("expected not marked as bottleneck, got %+v", res)
		}
	})

	t.Run("missing_benchmark_not_marked", func(t *testing.T) {
		c := maxC
		p := peak
		res := contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 "step",
			PayloadBytes:         contracts.ConcurrencyPayloadNone,
			MaxStableConcurrency: &c,
			PeakAggregateBps:     &p,
			Throughput: &contracts.ThroughputStageResult{
				Status:       contracts.ThroughputStatusOK,
				AggregateBps: &agg,
			},
		}
		applyCenterBottleneck(&res, nil)
		if res.CenterBottleneck || res.MaxStableConcurrency == nil || res.PeakAggregateBps == nil {
			t.Fatalf("expected untouched result when center benchmark is nil, got %+v", res)
		}
	})
}

func TestConcurrencyEndpointZeroPayload(t *testing.T) {
	s, admin := newInstalledServer(t)

	if w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer deadbeef"}); w.Code != http.StatusNotFound {
		t.Fatalf("invalid token status = %d, want 404", w.Code)
	}

	token, revoke, err := s.issueConcurrencyGrant(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()

	for i := 0; i < 2; i++ {
		w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer " + token})
		if w.Code != http.StatusOK {
			t.Fatalf("hit %d status = %d %s", i+1, w.Code, w.Body.String())
		}
		if w.Body.String() != nodeprobe.ConcurrencyPingPayload {
			t.Fatalf("hit %d body = %q, want %q", i+1, w.Body.String(), nodeprobe.ConcurrencyPingPayload)
		}
		if w.Header().Get(nodeprobe.ConcurrencyHeaderIP) == "" {
			t.Fatalf("hit %d missing %s header", i+1, nodeprobe.ConcurrencyHeaderIP)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("hit %d Cache-Control = %q", i+1, w.Header().Get("Cache-Control"))
		}
	}

	if w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer " + token}); w.Code != http.StatusNotFound {
		t.Fatalf("hit over quota status = %d, want 404", w.Code)
	}
}

func TestConcurrencyRejectsInvalidParams(t *testing.T) {
	s, admin := newInstalledServer(t)
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	stubConcurrencyEngine(t, s, func(ctx context.Context, o nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
		return contracts.ConcurrencyProbeResult{
			Status:       "passed",
			Mode:         o.Mode,
			PayloadBytes: contracts.ConcurrencyPayloadNone,
			Stage:        o.Plan.Stage,
			Stages:       []contracts.ConcurrencyStageResult{},
		}, nil
	})

	exitResp := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "Param-Test", "address": "203.0.113.101", "port": 1080,
	}, 200)
	exitID := int(exitResp["id"].(float64))
	path := "/api/v1/admin/exits/" + itoa(exitID) + "/concurrency-probe"

	cases := []struct {
		name string
		body map[string]any
	}{
		{"nonzero_payload", map[string]any{"payload_bytes": 65536}},
		{"evil_cdn_target", map[string]any{"cdn_targets": []string{"https://evil.example.com"}}},
		{"budget_over_limit", map[string]any{"byte_budget": contracts.MaxThroughputByteBudget + 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := admin.do("POST", path, tc.body, nil)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_concurrency_params") {
				t.Fatalf("%s got %d %s, want 400 invalid_concurrency_params", tc.name, w.Code, w.Body.String())
			}
		})
	}
}

func TestConcurrencyExitDefaultGateSelection(t *testing.T) {
	s, admin, g1 := setupGate(t)
	g2 := pairFakeGate(t, admin)
	g3 := pairFakeGate(t, admin)
	now := time.Now().UTC()
	if code, _ := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "fast-gw", Arch: "amd64"}); code != 200 {
		t.Fatal("g2 heartbeat failed")
	}
	if code, _ := g3.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "coloc-gw", Arch: "amd64"}); code != 200 {
		t.Fatal("g3 heartbeat failed")
	}
	ctx := t.Context()
	// g1/g2 为非同机在线网关；g3 为同机网关（提供中心基准 10 Mbps）
	s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetCenterURL("https://remote-center.example.test").SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(g2.id)).SetCenterURL("https://remote-center.example.test").SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(g3.id)).SetCenterURL("http://127.0.0.1:22341").SetLastSeenAt(now).ExecX(ctx)
	grantGateConcurrencyCap(t, s, int(g1.id))
	grantGateConcurrencyCap(t, s, int(g2.id))
	grantGateConcurrencyCap(t, s, int(g3.id))

	m50, m200, m10 := 50.0, 200.0, 10.0
	if err := s.saveGateBenchmark(ctx, contracts.GateBenchmark{GateID: int(g1.id), DownloadMbps: &m50}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveGateBenchmark(ctx, contracts.GateBenchmark{GateID: int(g2.id), DownloadMbps: &m200}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveGateBenchmark(ctx, contracts.GateBenchmark{GateID: int(g3.id), DownloadMbps: &m10}); err != nil {
		t.Fatal(err)
	}
	s.origin.value, s.origin.loaded = "https://center.example.test", true

	var centerCalled atomic.Int32
	var lastCenterPlan contracts.ProbeStagePlan
	var mu sync.Mutex
	stubConcurrencyEngine(t, s, func(runCtx context.Context, o nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
		centerCalled.Add(1)
		mu.Lock()
		lastCenterPlan = o.Plan
		mu.Unlock()
		maxC := 4
		bps := 1_200_000.0
		return contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 o.Mode,
			PayloadBytes:         contracts.ConcurrencyPayloadNone,
			MaxStableConcurrency: &maxC,
			PeakAggregateBps:     &bps,
			Stage:                o.Plan.Stage,
			ByteBudgetLimit:      o.Plan.ByteBudget,
			Stages:               []contracts.ConcurrencyStageResult{},
			Throughput: &contracts.ThroughputStageResult{
				Status:       contracts.ThroughputStatusOK,
				CDN:          contracts.ProbeCDNCloudflare,
				Connections:  o.Plan.ThroughputConns,
				AggregateBps: &bps,
			},
		}, nil
	})

	var dispatchedMu sync.Mutex
	var dispatched []contracts.ConcurrencyProbeTask
	makeHandler := func(gateID int) func(contracts.Task) contracts.ActionResult {
		return func(tk contracts.Task) contracts.ActionResult {
			if tk.Kind != contracts.TaskConcurrencyProbe {
				return contracts.ActionResult{OK: false, Error: "unexpected_task"}
			}
			var payload contracts.ConcurrencyProbeTask
			if err := json.Unmarshal(tk.Payload, &payload); err != nil {
				return contracts.ActionResult{OK: false, Error: err.Error()}
			}
			dispatchedMu.Lock()
			dispatched = append(dispatched, payload)
			dispatchedMu.Unlock()
			maxC := 4
			bps := 20_000_000.0
			res := contracts.ConcurrencyProbeResult{
				Status:               "passed",
				Mode:                 "step",
				PayloadBytes:         contracts.ConcurrencyPayloadNone,
				MaxStableConcurrency: &maxC,
				PeakAggregateBps:     &bps,
				Stage:                payload.Stage,
				ByteBudgetLimit:      payload.ByteBudget,
				Stages:               []contracts.ConcurrencyStageResult{},
			}
			raw, _ := json.Marshal(res)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			return contracts.ActionResult{OK: true, Result: m}
		}
	}
	serveFakeGateConcurrencyTask(t, s, g1, makeHandler(int(g1.id)))
	serveFakeGateConcurrencyTask(t, s, g2, makeHandler(int(g2.id)))

	// 创建被 g1 (50 Mbps) 和 g2 (200 Mbps) 共同引用的出口
	sharedExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "Shared-Exit", "address": "203.0.113.88", "port": 1080,
	}, 200)
	sharedExitID := int(sharedExit["id"].(float64))
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "skip_probe": true}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g2.id), "preset": "ss2022", "skip_probe": true}, 200)
	s.Store.Ent.Node.UpdateOneID(int(n1["id"].(float64))).SetExitID(sharedExitID).ExecX(ctx)
	s.Store.Ent.Node.UpdateOneID(int(n2["id"].(float64))).SetExitID(sharedExitID).ExecX(ctx)

	// 1. 不传 location -> 自动选中带宽更高的 g2 (200 Mbps)，并下发 stage=throughput 且 Levels 为空
	resp := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(sharedExitID)+"/concurrency-probe", map[string]any{
		"stage": contracts.ProbeStageThroughput,
	}, 202)
	j := waitJobForConcurrencyTest(t, s, resp["job"].(map[string]any)["id"].(string))
	if j.Status != jobDone {
		t.Fatalf("auto gate job failed: %+v", j)
	}
	resMap := decodeJobBody(t, j)["result"].(map[string]any)
	if resMap["location"] != "gate" || int(resMap["execution_gate_id"].(float64)) != int(g2.id) {
		t.Fatalf("expected gate g2 (%d), got location=%v gate_id=%v", g2.id, resMap["location"], resMap["execution_gate_id"])
	}
	if centerCalled.Load() != 0 {
		t.Fatalf("expected center not called for auto gate selection, got %d", centerCalled.Load())
	}
	dispatchedMu.Lock()
	if len(dispatched) != 1 || dispatched[0].Stage != contracts.ProbeStageThroughput || len(dispatched[0].Levels) != 0 || dispatched[0].ByteBudget != contracts.DefaultThroughputByteBudget {
		dispatchedMu.Unlock()
		t.Fatalf("unexpected dispatched task payload: %+v", dispatched)
	}
	dispatchedMu.Unlock()

	// 1b. 显式 location: "auto" -> 同样选中带宽更高的 g2
	respAuto := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(sharedExitID)+"/concurrency-probe", map[string]any{
		"location": "auto",
	}, 202)
	jAuto := waitJobForConcurrencyTest(t, s, respAuto["job"].(map[string]any)["id"].(string))
	if jAuto.Status != jobDone {
		t.Fatalf("explicit auto gate job failed: %+v", jAuto)
	}
	aRes := decodeJobBody(t, jAuto)["result"].(map[string]any)
	if aRes["location"] != "gate" || int(aRes["execution_gate_id"].(float64)) != int(g2.id) {
		t.Fatalf("expected explicit auto gate g2 (%d), got location=%v gate_id=%v", g2.id, aRes["location"], aRes["execution_gate_id"])
	}

	// 2. 显式 location: "center" -> 走中心执行，并因 colocated g3 基准 10 Mbps、实测 1.2 MB/s 标记中心瓶颈
	respCenter := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(sharedExitID)+"/concurrency-probe", map[string]any{
		"location": "center",
	}, 202)
	jCenter := waitJobForConcurrencyTest(t, s, respCenter["job"].(map[string]any)["id"].(string))
	if jCenter.Status != jobDone {
		t.Fatalf("explicit center job failed: %+v", jCenter)
	}
	cRes := decodeJobBody(t, jCenter)["result"].(map[string]any)
	if cRes["location"] != "center" || centerCalled.Load() != 1 {
		t.Fatalf("expected center execution, got location=%v calls=%d", cRes["location"], centerCalled.Load())
	}
	if cRes["center_bottleneck"] != true || cRes["max_stable_concurrency"] != nil || cRes["peak_aggregate_bps"] != nil {
		t.Fatalf("expected center bottleneck marked and fields cleared, got %+v", cRes)
	}
	mu.Lock()
	if lastCenterPlan.Stage != contracts.ProbeStageBoth || lastCenterPlan.ByteBudget != contracts.DefaultThroughputByteBudget {
		mu.Unlock()
		t.Fatalf("unexpected center plan: %+v", lastCenterPlan)
	}
	mu.Unlock()

	// 3. pinned 出口不传 location -> 选绑定 Gate (g1)；若绑定 Gate 离线 -> 422 probe_gate_unavailable 不回退中心
	pinnedExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "Pinned-Auto", "address": "203.0.113.89", "port": 1080,
		"pin_mode": "pinned", "pinned_gate_id": int(g1.id),
	}, 200)
	pinnedID := int(pinnedExit["id"].(float64))
	respPin := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(pinnedID)+"/concurrency-probe", map[string]any{}, 202)
	jPin := waitJobForConcurrencyTest(t, s, respPin["job"].(map[string]any)["id"].(string))
	if jPin.Status != jobDone {
		t.Fatalf("pinned auto job failed: %+v", jPin)
	}
	pRes := decodeJobBody(t, jPin)["result"].(map[string]any)
	if pRes["location"] != "gate" || int(pRes["execution_gate_id"].(float64)) != int(g1.id) {
		t.Fatalf("expected pinned gate g1 (%d), got %v/%v", g1.id, pRes["location"], pRes["execution_gate_id"])
	}

	// 3b. 离线 pinned 门禁（使用无后台 poll 的 gOff，避免心跳刷新 LastSeenAt）-> 422 probe_gate_unavailable，不回退中心
	gOff := pairFakeGate(t, admin)
	grantGateConcurrencyCap(t, s, int(gOff.id))
	s.Store.Ent.Gate.UpdateOneID(int(gOff.id)).SetCenterURL("https://remote-center.example.test").SetLastSeenAt(now.Add(-5 * time.Minute)).ExecX(ctx)
	pinnedOffExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "Pinned-Off", "address": "203.0.113.91", "port": 1080,
		"pin_mode": "pinned", "pinned_gate_id": int(gOff.id),
	}, 200)
	pinnedOffID := int(pinnedOffExit["id"].(float64))
	if w := admin.do("POST", "/api/v1/admin/exits/"+itoa(pinnedOffID)+"/concurrency-probe", map[string]any{}, nil); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "probe_gate_unavailable") {
		t.Fatalf("offline pinned gate expected 422 probe_gate_unavailable, got %d %s", w.Code, w.Body.String())
	}

	// 3c. 在线但不支持 TaskConcurrencyProbe 的 pinned 门禁 -> 422 probe_gate_unavailable，不回退中心
	gNoCap := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(gNoCap.id)).SetCenterURL("https://remote-center.example.test").SetLastSeenAt(now).ExecX(ctx)
	pinnedNoCapExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "Pinned-NoCap", "address": "203.0.113.92", "port": 1080,
		"pin_mode": "pinned", "pinned_gate_id": int(gNoCap.id),
	}, 200)
	pinnedNoCapID := int(pinnedNoCapExit["id"].(float64))
	if w := admin.do("POST", "/api/v1/admin/exits/"+itoa(pinnedNoCapID)+"/concurrency-probe", map[string]any{}, nil); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "probe_gate_unavailable") {
		t.Fatalf("unsupported pinned gate expected 422 probe_gate_unavailable, got %d %s", w.Code, w.Body.String())
	}

	// 4. 无合格 Gate 的出口不传 location -> 回退到中心执行
	orphanExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "Orphan-Exit", "address": "203.0.113.90", "port": 1080,
	}, 200)
	orphanID := int(orphanExit["id"].(float64))
	respOrphan := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(orphanID)+"/concurrency-probe", map[string]any{}, 202)
	jOrphan := waitJobForConcurrencyTest(t, s, respOrphan["job"].(map[string]any)["id"].(string))
	if jOrphan.Status != jobDone {
		t.Fatalf("orphan auto job failed: %+v", jOrphan)
	}
	oRes := decodeJobBody(t, jOrphan)["result"].(map[string]any)
	if oRes["location"] != "center" || centerCalled.Load() != 2 {
		t.Fatalf("expected orphan exit fallback to center, got location=%v calls=%d", oRes["location"], centerCalled.Load())
	}
}

func TestConcurrencyBatchProbeDoesNotConsumeThroughput(t *testing.T) {
	s, admin, g1 := setupGate(t)
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	now := time.Now().UTC()
	s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetCenterURL("https://remote-center.example.test").SetLastSeenAt(now).ExecX(t.Context())
	grantGateConcurrencyCap(t, s, int(g1.id))

	var concProbeCalls atomic.Int32
	stubConcurrencyEngine(t, s, func(ctx context.Context, o nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
		concProbeCalls.Add(1)
		t.Errorf("batch probe must not call runConcurrencyProbeFn")
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode}, nil
	})
	s.hooks.measureExitProxy = func(ctx context.Context, o nodeprobe.MeasureOptions) (nodeprobe.MeasureResult, error) {
		return nodeprobe.MeasureResult{LatencyMS: 10, ExitIP: "198.51.100.42", Bytes: int64(nodeprobe.PayloadSize), DownloadMS: 100}, nil
	}
	s.hooks.runBatchSingleNodeProbe = func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 10, Bytes: int64(nodeprobe.PayloadSize)}, UDP: nodeprobe.Check{Status: "passed", LatencyMS: 12}}, nil
	}

	var concTaskCount atomic.Int32
	e1 := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "remark": "B1", "address": "203.0.113.111", "port": 1080}, 200)
	e1ID := int(e1["id"].(float64))
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "name": "BN1", "skip_probe": true}, 200)
	n1ID := int(n1["id"].(float64))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		gRow := s.Store.Ent.Gate.GetX(t.Context(), int(g1.id))
		if gRow.AppliedRevision >= gRow.ConfigRevision {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	gRow := s.Store.Ent.Gate.GetX(t.Context(), int(g1.id))
	s.Store.Ent.Gate.UpdateOne(gRow).SetAppliedRevision(gRow.ConfigRevision).SetKernelsRunning(map[string]string{"sing-box": "1.14.4"}).SetCenterURL("https://remote-center.example.test").ExecX(t.Context())

	serveFakeGateConcurrencyTask(t, s, g1, func(tk contracts.Task) contracts.ActionResult {
		if tk.Kind == contracts.TaskConcurrencyProbe {
			concTaskCount.Add(1)
			t.Errorf("batch probe must not dispatch TaskConcurrencyProbe")
		}
		return contracts.ActionResult{OK: false, Error: "unexpected"}
	})

	eb := mustJSON(t, admin, "POST", "/api/v1/admin/exits/batch-probe", map[string]any{"exit_ids": []int{e1ID}, "location": "center"}, 202)
	waitJobForConcurrencyTest(t, s, eb["job"].(map[string]any)["id"].(string))

	nb := mustJSON(t, admin, "POST", "/api/v1/admin/nodes/batch-probe", map[string]any{"node_ids": []int{n1ID}}, 202)
	waitJobForConcurrencyTest(t, s, nb["job"].(map[string]any)["id"].(string))

	if concProbeCalls.Load() != 0 {
		t.Fatalf("expected 0 runConcurrencyProbeFn calls, got %d", concProbeCalls.Load())
	}
	if concTaskCount.Load() != 0 {
		t.Fatalf("expected 0 TaskConcurrencyProbe dispatches, got %d", concTaskCount.Load())
	}
}

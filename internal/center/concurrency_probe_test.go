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

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent/audit"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func waitJobForConcurrencyTest(t *testing.T, s *Server, jobID string) Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	j, ok := s.jobs.Wait(ctx, jobID)
	if !ok || j.Status == jobRunning {
		t.Fatalf("job %s did not finish: %+v", jobID, j)
	}
	return j
}

func decodeJobBody(t *testing.T, j Job) map[string]any {
	t.Helper()
	raw, err := json.Marshal(j.Result["body"])
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func stubConcurrencyEngine(t *testing.T, fn func(context.Context, nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error)) {
	t.Helper()
	oldRun, oldBatch, oldMeasure, oldExt, oldBin := runConcurrencyProbeFunc, runBatchSingleNodeProbeFunc, measureExitProxy, externalProbeSupported, deployedProbeBinary
	externalProbeSupported = func() bool { return true }
	deployedProbeBinary = func(*Server, context.Context, string) (string, kernelconf.Driver, error) {
		return "test-mihomo", kernelconf.Driver{Run: []string{"-f", "{config}"}, Check: []string{"-t", "-f", "{config}"}}, nil
	}
	if fn != nil {
		runConcurrencyProbeFunc = fn
	}
	t.Cleanup(func() {
		runConcurrencyProbeFunc = oldRun
		runBatchSingleNodeProbeFunc = oldBatch
		measureExitProxy = oldMeasure
		externalProbeSupported = oldExt
		deployedProbeBinary = oldBin
	})
}

func serveFakeGateConcurrencyTask(t *testing.T, s *Server, fg *fakeGate, fn func(contracts.Task) contracts.ActionResult) {
	t.Helper()
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		_ = s.Store.Notifications.Publish(context.Background(), "workers")
		<-done
	})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			code, raw := fg.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
				Protocol:       contracts.AgentProtocol,
				ConfigRevision: -1,
				Resources:      contracts.WorkerResources{Concurrency: 1},
			})
			if code != 200 {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			var reply contracts.AgentPollReply
			if json.Unmarshal(raw, &reply) != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			for _, tk := range reply.Tasks {
				_, _ = fg.call("POST", "/api/v1/agent/tasks/"+tk.ID+"/renew", contracts.TaskUpdate{Attempt: tk.Attempt, LeaseToken: tk.LeaseToken})
				ar := fn(tk)
				body, _ := json.Marshal(ar.Result)
				update := contracts.TaskUpdate{Attempt: tk.Attempt, LeaseToken: tk.LeaseToken, Result: body}
				if !ar.OK {
					update.Error = &contracts.TaskError{Code: ar.Error, Origin: "fixture"}
					update.Result = nil
				}
				_, _ = fg.call("POST", "/api/v1/agent/tasks/"+tk.ID+"/result", update)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

func TestConcurrencyEndpointBoundedGrantAndHits(t *testing.T) {
	s, admin := newInstalledServer(t)

	if w := admin.do("GET", "/api/v1/probe/concurrency", nil, nil); w.Code != 404 {
		t.Fatalf("missing bearer = %d", w.Code)
	}

	token, revoke, err := s.issueConcurrencyGrant(t.Context(), 3, contracts.ConcurrencyPayloadSmall)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()

	for i := 0; i < 3; i++ {
		w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer " + token})
		if w.Code != http.StatusOK {
			t.Fatalf("hit %d = %d %s", i+1, w.Code, w.Body.String())
		}
		if w.Body.Len() != contracts.ConcurrencyPayloadSmall {
			t.Fatalf("hit %d len = %d want %d", i+1, w.Body.Len(), contracts.ConcurrencyPayloadSmall)
		}
		if w.Header().Get(nodeprobe.ConcurrencyHeaderIP) == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("hit %d headers invalid: %+v", i+1, w.Header())
		}
	}

	if w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer " + token}); w.Code != 404 {
		t.Fatalf("4th hit over maxHits = %d, want 404", w.Code)
	}

	token2, revoke2, err := s.issueConcurrencyGrant(t.Context(), 5, contracts.ConcurrencyPayloadNone)
	if err != nil {
		t.Fatal(err)
	}
	w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer " + token2})
	if w.Code != 200 || w.Body.String() != nodeprobe.ConcurrencyPingPayload {
		t.Fatalf("ping payload = %d %q", w.Code, w.Body.String())
	}
	revoke2()
	if w := admin.do("GET", "/api/v1/probe/concurrency", nil, map[string]string{"Authorization": "Bearer " + token2}); w.Code != 404 {
		t.Fatalf("revoked token = %d", w.Code)
	}
}

func TestExitConcurrencyProbePinAuthQuotaAndSnapshot(t *testing.T) {
	s, admin, g1 := setupGate(t)
	g2 := pairFakeGate(t, admin)
	if code, _ := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatal("g2 heartbeat failed")
	}
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	stubDeployedProbe(t, nil)

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "conc-u1@example.test", "password": "UserPass123", "allow_chain": true, "all_nodes": true}, 200)
	u1 := login(t, s, "conc-u1@example.test", "UserPass123")
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "conc-u2@example.test", "password": "UserPass123", "allow_chain": true, "all_nodes": true}, 200)
	u2 := login(t, s, "conc-u2@example.test", "UserPass123")

	// 给 g1 建节点使 u1 合法通过 userMayProbeGate
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "skip_probe": true}, 200)

	// 管理员代理
	adminExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "remark": "Admin-Socks", "address": "203.0.113.11", "port": 1080}, 200)
	adminExitID := int(adminExit["id"].(float64))

	// 普通用户自有代理
	u1Exit := mustJSON(t, u1, "POST", "/api/v1/me/exits", map[string]any{"kind": "socks5", "remark": "U1-Socks", "address": "203.0.113.22", "port": 1080}, 200)
	u1ExitID := int(u1Exit["id"].(float64))

	// 越权互访 404
	if w := u2.do("POST", "/api/v1/me/exits/"+itoa(u1ExitID)+"/concurrency-probe", map[string]any{}, nil); w.Code != 404 {
		t.Fatalf("u2 probe u1 exit = %d", w.Code)
	}
	if w := u1.do("POST", "/api/v1/me/exits/"+itoa(adminExitID)+"/concurrency-probe", map[string]any{}, nil); w.Code != 404 {
		t.Fatalf("u1 probe admin exit = %d", w.Code)
	}
	if w := u1.do("POST", "/api/v1/admin/exits/"+itoa(adminExitID)+"/concurrency-probe", map[string]any{}, nil); w.Code != 403 {
		t.Fatalf("u1 hit admin exit endpoint = %d", w.Code)
	}

	// 普通用户超并发配额（>8）必须严格 400
	if w := u1.do("POST", "/api/v1/me/exits/"+itoa(u1ExitID)+"/concurrency-probe", map[string]any{"mode": "step", "levels": []int{1, 16}}, nil); w.Code != 400 {
		t.Fatalf("user concurrency 16 = %d %s", w.Code, w.Body.String())
	}

	// 锁定单源代理禁止从中心或异机压测 (409)
	pinnedExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "remark": "Pinned-Exit", "address": "203.0.113.33", "port": 1080, "pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 200)
	pinnedID := int(pinnedExit["id"].(float64))
	if w := admin.do("POST", "/api/v1/admin/exits/"+itoa(pinnedID)+"/concurrency-probe", map[string]any{"location": "center"}, nil); w.Code != 409 {
		t.Fatalf("pinned exit from center = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/exits/"+itoa(pinnedID)+"/concurrency-probe", map[string]any{"location": "gate", "gate_id": int(g2.id)}, nil); w.Code != 409 {
		t.Fatalf("pinned exit from g2 = %d %s", w.Code, w.Body.String())
	}

	// 远程旧 Gate 不支持 concurrency.probe 返回 409 agent_upgrade_required，绝不静默降级
	if w := admin.do("POST", "/api/v1/admin/exits/"+itoa(pinnedID)+"/concurrency-probe", map[string]any{"location": "gate", "gate_id": int(g1.id)}, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "agent_upgrade_required") {
		t.Fatalf("unsupported gate expected 409 agent_upgrade_required, got %d %s", w.Code, w.Body.String())
	}

	// 给 g1 补上 concurrency.probe 能力后下发远程压测应成功派发并返回结果
	ctx := t.Context()
	caps, _ := s.Store.Tasks.Capabilities(ctx, int(g1.id))
	caps.Tasks[contracts.TaskConcurrencyProbe] = contracts.TaskVersion
	if err := s.Store.Tasks.SetCapabilities(ctx, int(g1.id), caps); err != nil {
		t.Fatal(err)
	}
	rate := 1.0
	bps := 200000.0
	p50 := int64(25)
	maxC := 4
	serveFakeGateConcurrencyTask(t, s, g1, func(tk contracts.Task) contracts.ActionResult {
		res := contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 "step",
			PayloadBytes:         contracts.ConcurrencyPayloadStandard,
			MaxStableConcurrency: &maxC,
			PeakAggregateBps:     &bps,
			BestP50MS:            &p50,
			ExitIPs:              []string{"198.51.100.7"},
			Stages: []contracts.ConcurrencyStageResult{{
				Concurrency:  4,
				Requests:     4,
				Succeeded:    4,
				SuccessRate:  &rate,
				DurationMS:   120,
				LatencyP50MS: &p50,
				TotalBytes:   4 * contracts.ConcurrencyPayloadStandard,
				AggregateBps: &bps,
				PerConnBps:   &bps,
			}},
		}
		raw, _ := json.Marshal(res)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return contracts.ActionResult{OK: true, Result: m}
	})
	resp := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(pinnedID)+"/concurrency-probe", map[string]any{
		"location": "gate",
		"gate_id":  int(g1.id),
		"mode":     "fixed",
		"concurrency": 4,
		"rounds":   1,
	}, 202)
	j := waitJobForConcurrencyTest(t, s, resp["job"].(map[string]any)["id"].(string))
	if j.Status != jobDone {
		t.Fatalf("gate concurrency job failed: %+v", j)
	}
	snap := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(pinnedID)+"/concurrency-probe", nil, 200)
	if snap["result"] == nil || snap["result"].(map[string]any)["location"] != "gate" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// 普通用户同时限 1 个任务：第 2 个并发压测返回 429 probe_quota_exceeded
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	stubConcurrencyEngine(t, func(runCtx context.Context, o nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-runCtx.Done():
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes}, runCtx.Err()
		}
		return contracts.ConcurrencyProbeResult{Status: "passed", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Stages: []contracts.ConcurrencyStageResult{}}, nil
	})
	r1 := mustJSON(t, u1, "POST", "/api/v1/me/exits/"+itoa(u1ExitID)+"/concurrency-probe", map[string]any{}, 202)
	<-entered
	if w := u1.do("POST", "/api/v1/me/exits/"+itoa(u1ExitID)+"/concurrency-probe", map[string]any{}, nil); w.Code != 429 || !strings.Contains(w.Body.String(), "probe_quota_exceeded") {
		close(release)
		t.Fatalf("expected 429 probe_quota_exceeded, got %d %s", w.Code, w.Body.String())
	}
	close(release)
	waitJobForConcurrencyTest(t, s, r1["job"].(map[string]any)["id"].(string))
}

func TestNodeConcurrencyProbeUserIsolationAndRedaction(t *testing.T) {
	s, admin, n := readyDeployedNode(t, "ss2022")
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "node-conc-u@example.test", "password": "UserPass123", "all_nodes": true}, 200)
	user := login(t, s, "node-conc-u@example.test", "UserPass123")

	adminOnly := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": n.GateID, "preset": "ss2022", "admin_only": true, "skip_probe": true}, 200)
	adminOnlyID := int(adminOnly["id"].(float64))

	// 普通用户禁止测 admin_only 节点或指定远程 gate_id
	if w := user.do("POST", "/api/v1/me/nodes/"+itoa(adminOnlyID)+"/concurrency-probe", map[string]any{}, nil); w.Code != 403 {
		t.Fatalf("user probe admin_only = %d", w.Code)
	}
	if w := user.do("POST", "/api/v1/me/nodes/"+itoa(n.ID)+"/concurrency-probe", map[string]any{"gate_id": n.GateID}, nil); w.Code != 403 {
		t.Fatalf("user probe with gate_id = %d", w.Code)
	}

	// 同机节点中心并发压测返回 422
	g := s.Store.Ent.Gate.GetX(t.Context(), n.GateID)
	s.Store.Ent.Gate.UpdateOne(g).SetCenterURL("http://127.0.0.1:19999").ExecX(t.Context())
	if w := user.do("POST", "/api/v1/me/nodes/"+itoa(n.ID)+"/concurrency-probe", map[string]any{}, nil); w.Code != 422 {
		t.Fatalf("colocated node expected 422, got %d %s", w.Code, w.Body.String())
	}
	// 恢复非同机标记并测脱敏剥离
	s.Store.Ent.Gate.UpdateOne(g).SetCenterURL("https://remote-center.example.test").ExecX(t.Context())

	rate := 1.0
	bps := 180000.0
	p50 := int64(30)
	maxC := 4
	drift := true
	stubConcurrencyEngine(t, func(ctx context.Context, o nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
		return contracts.ConcurrencyProbeResult{
			Status:               "passed",
			Mode:                 o.Mode,
			PayloadBytes:         o.PayloadBytes,
			MaxStableConcurrency: &maxC,
			PeakAggregateBps:     &bps,
			BestP50MS:            &p50,
			IPDrift:              &drift,
			ExitIPs:              []string{"198.51.100.1", "198.51.100.2"},
			Stages: []contracts.ConcurrencyStageResult{{
				Concurrency:  4,
				Requests:     4,
				Succeeded:    4,
				SuccessRate:  &rate,
				DurationMS:   150,
				LatencyP50MS: &p50,
				TotalBytes:   4 * contracts.ConcurrencyPayloadStandard,
				AggregateBps: &bps,
				PerConnBps:   &bps,
				ExitIPs:      []string{"198.51.100.1"},
			}},
		}, nil
	})

	resp := mustJSON(t, user, "POST", "/api/v1/me/nodes/"+itoa(n.ID)+"/concurrency-probe", map[string]any{}, 202)
	j := waitJobForConcurrencyTest(t, s, resp["job"].(map[string]any)["id"].(string))
	if j.Status != jobDone {
		t.Fatalf("user node concurrency job = %+v", j)
	}
	rawBody, _ := json.Marshal(j.Result["body"])
	if strings.Contains(string(rawBody), "198.51.100.") || strings.Contains(string(rawBody), "ip_drift") {
		t.Fatalf("user node concurrency leaked exit_ips or ip_drift: %s", string(rawBody))
	}
	snap := mustJSON(t, user, "GET", "/api/v1/me/nodes/"+itoa(n.ID)+"/concurrency-probe", nil, 200)
	rawSnap, _ := json.Marshal(snap)
	if strings.Contains(string(rawSnap), "198.51.100.") || strings.Contains(string(rawSnap), "ip_drift") {
		t.Fatalf("user GET snapshot leaked exit_ips: %s", string(rawSnap))
	}
}

func TestBatchExitAndNodeConcurrencyProbe(t *testing.T) {
	s, admin, g1 := setupGate(t)
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	stubConcurrencyEngine(t, nil)

	// 准备 2 条不限制出口 + 1 条 pinned 到 g1 的出口
	e1 := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "remark": "E1", "address": "203.0.113.51", "port": 1080}, 200)
	e2 := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "remark": "E2", "address": "203.0.113.52", "port": 1080}, 200)
	e3 := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "remark": "E3-Pin", "address": "203.0.113.53", "port": 1080, "pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 200)
	id1, id2, id3 := int(e1["id"].(float64)), int(e2["id"].(float64)), int(e3["id"].(float64))

	var measureMax atomic.Int32
	var measureCur atomic.Int32
	measureExitProxy = func(ctx context.Context, o nodeprobe.MeasureOptions) (nodeprobe.MeasureResult, error) {
		n := measureCur.Add(1)
		for {
			prev := measureMax.Load()
			if n <= prev || measureMax.CompareAndSwap(prev, n) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		measureCur.Add(-1)
		return nodeprobe.MeasureResult{LatencyMS: 18, ExitIP: "198.51.100.55", Bytes: int64(nodeprobe.PayloadSize), DownloadMS: 200}, nil
	}

	// location="center" 时，pinned 出口必须被标记为 skipped 而不发包
	batchResp := mustJSON(t, admin, "POST", "/api/v1/admin/exits/batch-probe", map[string]any{
		"exit_ids":    []int{id1, id2, id3},
		"location":    "center",
		"concurrency": 2,
	}, 202)
	j := waitJobForConcurrencyTest(t, s, batchResp["job"].(map[string]any)["id"].(string))
	body := decodeJobBody(t, j)
	if int(body["passed"].(float64)) != 2 || int(body["skipped"].(float64)) != 1 {
		t.Fatalf("batch exit probe summary = %+v", body)
	}
	if measureMax.Load() < 2 {
		t.Fatalf("expected concurrent exit batch execution >= 2, got %d", measureMax.Load())
	}

	// 验证节点批量巡检：普通用户只测授权节点，不写 storeNodeTest，不触发 ops/告警
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "name": "N1", "skip_probe": true}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "name": "N2", "skip_probe": true}, 200)
	n2ID := int(n2["id"].(float64))
	adminOnlyN := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "name": "N-AdminOnly", "admin_only": true, "skip_probe": true}, 200)
	adminOnlyNID := int(adminOnlyN["id"].(float64))

	// 等待 setupGate 后台确认节点实测凭据收敛
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		gRow := s.Store.Ent.Gate.GetX(t.Context(), int(g1.id))
		if gRow.AppliedRevision >= gRow.ConfigRevision {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "batch-u@example.test", "password": "UserPass123", "all_nodes": false, "node_ids": []int{n2ID}}, 200)
	gRow := s.Store.Ent.Gate.GetX(t.Context(), int(g1.id))
	s.Store.Ent.Gate.UpdateOne(gRow).SetAppliedRevision(gRow.ConfigRevision).SetKernelsRunning(map[string]string{"sing-box": "1.14.4"}).SetCenterURL("https://remote.example.test").ExecX(t.Context())
	u := login(t, s, "batch-u@example.test", "UserPass123")

	runBatchSingleNodeProbeFunc = func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 12, Bytes: int64(nodeprobe.PayloadSize)}, UDP: nodeprobe.Check{Status: "passed", LatencyMS: 15}}, nil
	}

	// 普通用户传越权节点直接 403
	if w := u.do("POST", "/api/v1/me/nodes/batch-probe", map[string]any{"node_ids": []int{adminOnlyNID}}, nil); w.Code != 403 {
		t.Fatalf("user batch probe admin_only = %d", w.Code)
	}

	uBatch := mustJSON(t, u, "POST", "/api/v1/me/nodes/batch-probe", map[string]any{"concurrency": 2}, 202)
	uj := waitJobForConcurrencyTest(t, s, uBatch["job"].(map[string]any)["id"].(string))
	ubody := decodeJobBody(t, uj)
	if int(ubody["total"].(float64)) != 1 || int(ubody["passed"].(float64)) != 1 {
		t.Fatalf("user batch node result = %+v", ubody)
	}
	// 普通用户批量巡检不能覆盖管理员侧 storeNodeTest
	n2Row := s.Store.Ent.Node.GetX(t.Context(), n2ID)
	if got := s.loadNodeTest(t.Context(), n2Row); got != nil {
		t.Fatalf("user batch probe polluted admin storeNodeTest: %+v", got)
	}
	// 核对审计已写入
	if !s.Store.Ent.Audit.Query().Where(audit.ActionEQ("node.batch_probe")).ExistX(t.Context()) {
		t.Fatal("missing node.batch_probe audit record")
	}

	// 管理员批量测全部节点，应覆盖并更新 storeNodeTest
	aBatch := mustJSON(t, admin, "POST", "/api/v1/admin/nodes/batch-probe", map[string]any{"node_ids": []int{n2ID}}, 202)
	aj := waitJobForConcurrencyTest(t, s, aBatch["job"].(map[string]any)["id"].(string))
	if aj.Status != jobDone {
		t.Fatalf("admin batch node job = %+v", aj)
	}
	if got := s.loadNodeTest(t.Context(), n2Row); got == nil || got.Status != "passed" {
		t.Fatalf("admin batch probe did not persist storeNodeTest: %+v", got)
	}
	_ = entexit.KindSocks5
	_ = gate.StatusActive
	_ = (&sync.Mutex{})
}

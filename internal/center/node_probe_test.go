package center

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func readyDeployedNode(t *testing.T, preset string, opts ...func(*Server)) (*Server, *testClient, *ent.Node) {
	t.Helper()
	s, admin, fake := setupGate(t, opts...)
	created := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fake.id, "preset": preset, "skip_probe": true}, 200)
	n := s.Store.Ent.Node.GetX(t.Context(), int(created["id"].(float64)))
	g := s.Store.Ent.Gate.GetX(t.Context(), n.GateID)
	s.Store.Ent.Gate.UpdateOne(g).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).SetKernelsRunning(map[string]string{n.Kernel: "1.14.4"}).SetListeningPorts([]map[string]any{{"port": n.Port, "proto": nodeProtos(n.Protocol)[0]}}).ExecX(t.Context())
	// 先取句柄：用例可能中途调用 s.Close() 把 s.Store 置空，模拟器不应再读 Server 字段。
	st := s.Store
	simCtx, stopSim := context.WithCancel(t.Context())
	doneSim := make(chan struct{})
	go func() {
		defer close(doneSim)
		timer := time.NewTicker(10 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-simCtx.Done():
				return
			case <-timer.C:
				rows, e := st.Ent.Gate.Query().All(simCtx)
				if e != nil {
					continue
				}
				for _, row := range rows {
					if row.AppliedRevision < row.ConfigRevision {
						_ = row.Update().SetAppliedRevision(row.ConfigRevision).Exec(simCtx)
					}
				}
			}
		}
	}()
	t.Cleanup(func() { stopSim(); <-doneSim })
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	return s, admin, n
}

// waitGateApplied 等模拟 VPS 把已推进的配置版本确认完，只按条件等，不按固定时长睡。
func waitGateApplied(t *testing.T, s *Server, gid int) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		g, err := s.Store.Ent.Gate.Get(t.Context(), gid)
		if err == nil && g.AppliedRevision >= g.ConfigRevision {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("gate %d did not apply config revision: %+v err=%v", gid, g, err)
		}
	}
}

func TestReachTimeoutGroups(t *testing.T) {
	checks := []probeGroupCheck{
		{group: probeGroup{gateID: 1, transport: "TCP"}, check: nodeprobe.Check{Status: "passed"}},
		{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "connect timeout"}},
		{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "连接超时"}},
	}
	got := timedOutProbeGroups(checks)
	if !got[probeGroup{gateID: 1, transport: "UDP"}] || got[probeGroup{gateID: 1, transport: "TCP"}] {
		t.Fatalf("mixed timeout groups = %#v", got)
	}
	checks = []probeGroupCheck{
		{group: probeGroup{gateID: 1, transport: "TCP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}},
		{group: probeGroup{gateID: 1, transport: "TCP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}},
	}
	got = timedOutProbeGroups(checks)
	if !got[probeGroup{gateID: 1, transport: "TCP"}] {
		t.Fatalf("TCP timeout group = %#v", got)
	}
	checks[1].check = nodeprobe.Check{}
	if timedOutProbeGroups(checks)[probeGroup{gateID: 1, transport: "TCP"}] {
		t.Fatal("submitted node without a result was omitted from timeout-group denominator")
	}
	checks[1].check = nodeprobe.Check{Status: "failed", Why: "connection refused"}
	if timedOutProbeGroups(checks)[probeGroup{gateID: 1, transport: "TCP"}] {
		t.Fatal("explicit connection failures treated as group timeout")
	}
	checks = []probeGroupCheck{{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}}}
	if timedOutProbeGroups(checks)[probeGroup{gateID: 1, transport: "UDP"}] {
		t.Fatal("single UDP timeout treated as group timeout")
	}
	checks = append(checks, probeGroupCheck{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "passed"}})
	if timedOutProbeGroups(checks)[probeGroup{gateID: 1, transport: "UDP"}] {
		t.Fatal("partial UDP success treated as group timeout")
	}
	checks = []probeGroupCheck{
		{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}},
		{group: probeGroup{gateID: 2, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}},
	}
	if timedOutProbeGroups(checks)[probeGroup{gateID: 1, transport: "UDP"}] || timedOutProbeGroups(checks)[probeGroup{gateID: 2, transport: "UDP"}] {
		t.Fatal("one timed-out UDP node per VPS must not be classified as a timed-out group")
	}
	checks = append(checks,
		probeGroupCheck{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}},
		probeGroupCheck{group: probeGroup{gateID: 1, transport: "UDP"}, check: nodeprobe.Check{Status: "failed", Why: "timeout"}},
		probeGroupCheck{group: probeGroup{gateID: 2, transport: "UDP"}, check: nodeprobe.Check{Status: "passed"}},
	)
	groups := timedOutProbeGroups(checks)
	if !groups[probeGroup{gateID: 1, transport: "UDP"}] || groups[probeGroup{gateID: 2, transport: "UDP"}] {
		t.Fatalf("one VPS success masked another VPS timeout group: %#v", groups)
	}
}

func TestDeployedProbeBinaryRejectsTamperedKernelBeforeExecution(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("mihomo is executable only on Linux amd64/arm64")
	}
	s, admin, n := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	versions := map[string]string{"xray": "26.3.27", "sing-box": "1.14.4", "mihomo": "1.19.33"}
	defaults := map[string]any{}
	for kernel, version := range versions {
		defaults[kernel] = version
	}
	if err := s.Store.Ent.Setting.Create().SetKey("kernel-defaults").SetValue(defaults).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	for kernel, version := range versions {
		path, _, err := s.kernelCache().Get(kernel, version, runtime.GOARCH)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("tampered "+kernel), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for kernel := range versions {
		if _, _, _, err := s.deployedProbeBinaryFn()(s, ctx, kernel); err == nil || !strings.Contains(err.Error(), "缓存校验失败") {
			t.Fatalf("tampered %s verification = %v", kernel, err)
		}
	}
	var starts atomic.Int32
	s.hooks.deployedNodeProbe = func(context.Context, nodeprobe.Options) (nodeprobe.Result, error) {
		starts.Add(1)
		return nodeprobe.Result{}, nil
	}
	s.hooks.externalProbeSupported = func() bool { return true }
	job := startNodeTest(t, admin, n.ID)
	result := finishNodeTest(t, s, job)
	if result.Status != "unknown" {
		t.Fatalf("tampered kernel probe result = %+v", result)
	}
	if starts.Load() != 0 {
		t.Fatal("probe kernel started after failed strong verification")
	}
}

func withDeployedProbe(run func(context.Context, nodeprobe.Options) (nodeprobe.Result, error)) func(*Server) {
	return func(s *Server) {
		s.hooks.externalProbeSupported = func() bool { return true }
		s.hooks.batchNodeProbe = func(ctx context.Context, o nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
			results := map[string]nodeprobe.Check{}
			for _, p := range o.Proxies {
				results[p["name"].(string)] = nodeprobe.Check{Status: "passed"}
			}
			return results, nil
		}
		if run != nil {
			s.hooks.deployedNodeProbe = run
		}
		s.hooks.deployedProbeBinary = func(_ *Server, _ context.Context, kernel string) (string, string, kernelconf.Driver, error) {
			if kernel == "xray" {
				return "test-xray", "26.12.22", kernelconf.Driver{Run: []string{"run", "-config", "{config}"}, Check: []string{"run", "-test", "-config", "{config}"}}, nil
			}
			return "test-mihomo", "1.19.0", kernelconf.Driver{Run: []string{"-f", "{config}"}, Check: []string{"-t", "-f", "{config}"}}, nil
		}
	}
}

func withBatchNodeProbe(fn func(context.Context, nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error)) func(*Server) {
	return func(s *Server) {
		s.hooks.batchNodeProbe = fn
	}
}

func withEdgeCandidateProbeCooldown(d time.Duration) func(*Server) {
	return func(s *Server) {
		v := d
		s.hooks.edgeCandidateProbeCooldown = &v
	}
}

func stubDeployedProbe(t *testing.T, s *Server, run func(context.Context, nodeprobe.Options) (nodeprobe.Result, error)) {
	t.Helper()
	withDeployedProbe(run)(s)
}

func startNodeTest(t *testing.T, admin *testClient, id int) Job {
	t.Helper()
	w := admin.do("POST", "/api/v1/admin/nodes/"+itoa(id)+"/test", map[string]any{}, map[string]string{"traceparent": "00-123456789012345678901234567890ab-1234567890123456-01"})
	if w.Code != 202 {
		t.Fatalf("test = %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Job Job `json:"job"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Job
}

func TestDeployedNodeTestReplacesStaleRunningTask(t *testing.T) {
	s, admin, n := readyDeployedNode(t, "ss2022", withDeployedProbe(func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	}))
	old := s.jobs.StartWith(jobSpec{ID: "stale-running-probe", Owner: 1}, func(ctx context.Context, _ JobRun) (map[string]any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s.nodeProbes.Lock()
	if s.nodeProbes.jobs == nil {
		s.nodeProbes.jobs = map[int]string{}
	}
	s.nodeProbes.jobs[n.ID] = old.ID
	s.nodeProbes.Unlock()
	raw, _ := json.Marshal(pendingNodeProbe{NodeID: n.ID, Binding: "previous-configuration", Deployed: true})
	if err := s.Store.KV.Set(t.Context(), pendingNodeProbePrefix+itoa(n.ID), string(raw), 0); err != nil {
		t.Fatal(err)
	}
	next := startNodeTest(t, admin, n.ID)
	if next.ID == old.ID {
		t.Fatal("returned obsolete job for new configuration")
	}
	if r := finishNodeTest(t, s, next); r.Status != "passed" {
		t.Fatalf("replacement probe: %+v", r)
	}
	waitCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if j, ok := s.jobs.Wait(waitCtx, old.ID); !ok || j.Status != jobCancelled {
		t.Fatalf("obsolete task not cancelled: %+v", j)
	}
}

func finishNodeTest(t *testing.T, s *Server, j Job) nodeTestResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	j, ok := s.jobs.Wait(ctx, j.ID)
	if !ok || j.Status == jobRunning {
		t.Fatalf("test did not finish: %+v", j)
	}
	b, _ := json.Marshal(j.Result["body"])
	var body struct {
		Test nodeTestResult `json:"test"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatal(err)
	}
	return body.Test
}

func TestInternalProbeCredentialLifecycle(t *testing.T) {
	s, _, n := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	s.Store.Ent.User.Update().SetQuota(1).SetUsed(1).ExecX(ctx)
	s.Store.Ent.Link.Delete().ExecX(ctx)
	before := s.Store.Ent.Gate.GetX(ctx, n.GateID).ConfigRevision
	c, err := s.ensureProbeCredential(ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.probeCredential(ctx, n)
	if err != nil || again.ID != c.ID {
		t.Fatal("同一节点必须复用长期实测凭据")
	}
	if s.Store.Ent.Gate.GetX(ctx, n.GateID).ConfigRevision != before {
		t.Fatal("读取实测凭据不应推进配置版本")
	}
	row := s.Store.Ent.Credential.GetX(ctx, c.ID)
	if !row.Internal || row.UserID != nil || row.LinkID != nil || row.Purpose != "probe" || row.ExpiresAt != nil || row.Password == c.Password {
		t.Fatal("内部凭据必须长期、独立且加密")
	}
	if err = s.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.Store.Ent.Credential.Query().Where(credential.IDEQ(c.ID)).ExistX(ctx) {
		t.Fatal("同步误删测试凭据")
	}
	if err = s.cleanupProbeCredentials(ctx, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if !s.Store.Ent.Credential.Query().Where(credential.IDEQ(c.ID)).ExistX(ctx) {
		t.Fatal("清理任务删除了长期实测凭据")
	}
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	binding, err := s.probeFingerprint(ctx, n, g)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.storeNodeTest(ctx, n.ID, nodeTestResult{Status: "passed", Binding: binding}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.rotateProbeCredential(ctx, n); err != nil {
		t.Fatal(err)
	}
	if got := s.loadNodeTest(ctx, n); got == nil || got.Status != "passed" {
		t.Fatal("轮换实测凭据不应使已有结果失效")
	}
	s.Store.Ent.Node.UpdateOne(n).SetPort(nodePort(n) + 1).ExecX(ctx)
	if got := s.loadNodeTest(ctx, s.Store.Ent.Node.GetX(ctx, n.ID)); got == nil || got.Status != "unknown" {
		t.Fatal("业务变化未失效")
	}
}

func TestDeployedNodeTestDedupTraceAndIsolation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, admin, n := readyDeployedNode(t, "ss2022", withDeployedProbe(func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nodeprobe.Result{}, ctx.Err()
		}
		if !o.UDP || o.Traceparent == "" || len(o.Client.Proxies) != 1 {
			t.Error("incomplete real client request")
		}
		if o.Client.Proxies[0]["server"] != "192.0.2.1" {
			t.Error("deployed endpoint replaced with loopback")
		}
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", Bytes: nodeprobe.PayloadSize}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	}))
	j := startNodeTest(t, admin, n.ID)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("probe not started")
	}
	if raw, ok, err := s.Store.KV.Get(t.Context(), pendingNodeProbePrefix+itoa(n.ID)); err != nil || !ok {
		t.Fatal("running probe is not durable", err)
	} else {
		var pending pendingNodeProbe
		if json.Unmarshal([]byte(raw), &pending) != nil || pending.Binding == "" || pending.Trace.ID != j.Trace {
			t.Fatal("running probe receipt is incomplete", raw)
		}
	}
	duplicate := startNodeTest(t, admin, n.ID)
	if duplicate.ID != j.ID {
		t.Fatal("duplicate test started")
	}
	if got := s.loadNodeTest(t.Context(), n); got == nil || got.Status != "running" {
		t.Fatal("running state missing from node")
	}
	close(release)
	r := finishNodeTest(t, s, j)
	if _, ok, err := s.Store.KV.Get(t.Context(), pendingNodeProbePrefix+itoa(n.ID)); err != nil || ok {
		t.Fatal("finished probe remains queued", err)
	}
	if r.Status != "passed" || calls.Load() != 1 || r.TraceID != "123456789012345678901234567890ab" {
		t.Fatalf("result: %+v", r)
	}
	row := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("node.test")).OnlyX(t.Context())
	if row.Detail["trace_id"] != r.TraceID || row.Detail["job_id"] != j.ID {
		t.Fatal("audit trace missing")
	}
	if raw, ok, _ := s.Store.KV.Get(t.Context(), nodeTestKey(n.ID)); !ok || strings.Contains(raw, "password") {
		t.Fatal("invalid stored result")
	}
	s.checkReachability(t.Context(), n.ID)
	s.CheckReachabilityAll(t.Context(), time.Date(2026, 11, 6, 10, 10, 0, 0, time.UTC))
	s.reachRunning.Lock()
	s.reachRunning.Unlock()
	if got := s.loadNodeTest(t.Context(), n); got == nil || got.Status != "passed" || calls.Load() != 1 {
		t.Fatal("定时检查覆盖了完整实测结果")
	}
	if !s.Store.Ent.Credential.Query().Where(credential.IDEQ(r.CredentialID), credential.PurposeEQ("probe"), credential.ExpiresAtIsNil()).ExistX(t.Context()) {
		t.Fatal("实测后长期内部凭据应保留")
	}
	s.Store.Ent.Gate.UpdateOneID(n.GateID).AddConfigRevision(1).ExecX(t.Context())
	if got := s.loadNodeTest(t.Context(), n); got == nil || got.Status != "passed" {
		t.Fatal("凭据回收版本变化使结果失效")
	}
	if w := admin.do("POST", "/api/v1/admin/nodes/999999/test", map[string]any{}, nil); w.Code != 404 {
		t.Fatal("missing node accepted")
	}
	s.Store.Ent.Node.UpdateOne(n).SetEnabled(false).ExecX(t.Context())
	if w := admin.do("POST", "/api/v1/admin/nodes/"+itoa(n.ID)+"/test", map[string]any{}, nil); w.Code != 422 {
		t.Fatal("disabled node accepted")
	}
}

func TestDeployedNodeTestUnknownAndDownloadGrant(t *testing.T) {
	if !customTraceRoute("/api/v1/node-test/download") {
		t.Fatal("download requests must retain trace logs")
	}
	s, admin, n := readyDeployedNode(t, "http-local", withDeployedProbe(func(context.Context, nodeprobe.Options) (nodeprobe.Result, error) {
		t.Fatal("missing origin must not run a client")
		return nodeprobe.Result{}, nil
	}))
	s.origin.value = ""
	r := finishNodeTest(t, s, startNodeTest(t, admin, n.ID))
	if r.Status != "unknown" || !strings.Contains(r.Why, "HTTPS") {
		t.Fatalf("missing origin: %+v", r)
	}
	token, revoke := s.probeGrant()
	defer revoke()
	w := admin.do("GET", "/api/v1/node-test/download", nil, map[string]string{"Authorization": "Bearer " + token})
	if w.Code != 200 || w.Body.Len() != nodeprobe.PayloadSize {
		t.Fatal("grant download invalid")
	}
	if w := admin.do("GET", "/api/v1/node-test/download", nil, map[string]string{"Authorization": "Bearer " + token}); w.Code != 404 {
		t.Fatal("replayed grant accepted")
	}
	s.nodeProbes.Lock()
	s.nodeProbes.targets["expired"] = time.Now().Add(-time.Second)
	s.nodeProbes.Unlock()
	if w := admin.do("GET", "/api/v1/node-test/download", nil, map[string]string{"Authorization": "Bearer expired"}); w.Code != 404 {
		t.Fatal("expired grant accepted")
	}
}

func TestDeployedNodeTestQueueCancelAndChangedConfiguration(t *testing.T) {
	entered, release := make(chan struct{}, 3), make(chan struct{})
	s, admin, n := readyDeployedNode(t, "ss2022", withDeployedProbe(func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return nodeprobe.Result{}, ctx.Err()
		}
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	}))
	ctx := t.Context()
	nodes := []*ent.Node{n}
	for range 2 {
		v := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": n.GateID, "preset": "ss2022", "skip_probe": true}, 200)
		nodes = append(nodes, s.Store.Ent.Node.GetX(ctx, int(v["id"].(float64))))
	}
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	ports := []map[string]any{}
	for _, n := range nodes {
		ports = append(ports, map[string]any{"port": n.Port, "proto": "tcp"})
	}
	s.Store.Ent.Gate.UpdateOne(g).SetAppliedRevision(g.ConfigRevision).SetListeningPorts(ports).ExecX(ctx)
	jobs := []Job{startNodeTest(t, admin, nodes[0].ID), startNodeTest(t, admin, nodes[1].ID)}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("首个实测没有启动")
	}
	queued := startNodeTest(t, admin, nodes[2].ID)
	select {
	case <-entered:
		t.Fatal("并发实测绕过内部授权锁，会导致内核反复重载")
	case <-time.After(100 * time.Millisecond):
	}
	if got := s.loadNodeTest(ctx, nodes[2]); got == nil || got.Status != "running" {
		t.Fatal("queued job not discoverable")
	}
	if err := s.jobs.Cancel(jobViewer{admin: true}, queued.ID); err != nil {
		t.Fatal(err)
	}
	if r := finishNodeTest(t, s, queued); r.Status != "unknown" || r.TCP.Status != "unknown" || r.External != "unknown" {
		t.Fatalf("cancel retained positive result: %+v", r)
	}
	s.Store.Ent.Node.UpdateOne(nodes[0]).SetPort(nodePort(nodes[0]) + 200).ExecX(ctx)
	close(release)
	for i, j := range jobs {
		r := finishNodeTest(t, s, j)
		if i == 0 && (r.Status != "unknown" || r.TCP.Status != "unknown") {
			t.Fatalf("changed endpoint retained result: %+v", r)
		}
		if i == 1 && r.Status != "passed" {
			t.Fatalf("unrelated node result invalidated: %+v", r)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(s.probeSlots()) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("execution slots leaked")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDeployedNodeTestFailureAndAuthorization(t *testing.T) {
	s, admin, n := readyDeployedNode(t, "ss2022")
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "node-test-user@example.test", "password": "UserTest123", "all_nodes": true}, 200)
	user := login(t, s, "node-test-user@example.test", "UserTest123")
	if w := user.do("POST", "/api/v1/admin/nodes/"+itoa(n.ID)+"/test", map[string]any{}, nil); w.Code != 403 {
		t.Fatalf("ordinary user accepted: %d %s", w.Code, w.Body.String())
	}
	g := s.Store.Ent.Gate.GetX(t.Context(), n.GateID)
	s.Store.Ent.Gate.UpdateOne(g).SetAppliedRevision(g.ConfigRevision).SetCenterURL("http://127.0.0.1:19810").ExecX(t.Context())
	stubDeployedProbe(t, s, func(context.Context, nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "failed", Why: "UDP 请求超时"}}, nil
	})
	r := finishNodeTest(t, s, startNodeTest(t, admin, n.ID))
	if r.Status != "unknown" || r.Location != "colocated" || r.External != "unknown" || r.TCP.Status != "unknown" || r.UDP.Status != "unknown" {
		t.Fatalf("partial failure flattened: %+v", r)
	}
	// 配置应用检查不覆盖手动实测结果。
	s.checkAfterApplied(t.Context(), n.ID, n.GateID)
	if got := s.loadNodeTest(t.Context(), n); got == nil || got.Status != "unknown" {
		t.Fatal("application check overwrote full result")
	}
}

func TestDeployedNodeTestCancelDiscardsLateSuccess(t *testing.T) {
	entered := make(chan struct{})
	s, admin, n := readyDeployedNode(t, "ss2022", withDeployedProbe(func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		close(entered)
		<-ctx.Done()
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	}))
	j := startNodeTest(t, admin, n.ID)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("test did not start")
	}
	if err := s.jobs.Cancel(jobViewer{admin: true}, j.ID); err != nil {
		t.Fatal(err)
	}
	r := finishNodeTest(t, s, j)
	if r.Status != "unknown" || r.TCP.Status != "unknown" || r.UDP.Status != "unknown" || r.External != "unknown" {
		t.Fatalf("cancelled task retained late success: %+v", r)
	}
	if job, _ := s.jobs.Get(j.ID); job.Status != jobCancelled {
		t.Fatalf("cancelled task status = %s", job.Status)
	}
}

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

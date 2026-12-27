package center

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func seedCrossGate(t *testing.T, s *Server, name, centerURL, publicHost string, role gate.Role, lastSeen time.Time, probeCap bool) *ent.Gate {
	t.Helper()
	ctx := t.Context()
	g := s.Store.Ent.Gate.Create().
		SetName(name).
		SetPublicKey("pk-cg-" + name).
		SetStatus(gate.StatusActive).
		SetRole(role).
		SetCenterURL(centerURL).
		SetPublicHost(publicHost).
		SetLastSeenAt(lastSeen).
		SaveX(ctx)
	tasks := map[string]int{}
	if probeCap {
		tasks[contracts.TaskNodeProbe] = contracts.TaskSchemaVersion(contracts.TaskNodeProbe)
	}
	if err := s.Store.Tasks.SetCapabilities(ctx, g.ID, contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol,
		Version:  "test",
		Arch:     "amd64",
		Tasks:    tasks,
	}); err != nil {
		t.Fatal(err)
	}
	return g
}

func seedCrossNode(t *testing.T, s *Server, g *ent.Gate, name, protocol string, port int) *ent.Node {
	t.Helper()
	ctx := t.Context()
	ex := s.Store.Ent.Exit.Create().
		SetTag("exit-cg-" + name).
		SetKind(entexit.KindFreedom).
		SaveX(ctx)
	return s.Store.Ent.Node.Create().
		SetGateID(g.ID).
		SetName(name).
		SetKernel("sing-box").
		SetProtocol(protocol).
		SetPort(port).
		SetExitID(ex.ID).
		SaveX(ctx)
}

func TestPickCrossGateExecutor(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	selfGate := seedCrossGate(t, s, "self-gate", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
	colocGate := seedCrossGate(t, s, "coloc-gate", "https://127.0.0.1:8443", "203.0.113.11", gate.RoleScout, now, true)
	offlineGate := seedCrossGate(t, s, "offline-gate", "https://center.example.test", "203.0.113.12", gate.RoleScout, now.Add(-2*time.Minute), true)
	noCapGate := seedCrossGate(t, s, "nocap-gate", "https://center.example.test", "203.0.113.13", gate.RoleScout, now, false)
	n := seedCrossNode(t, s, selfGate, "n1", "hysteria2", 443)

	// 只有节点自己、同机、离线、无能力的 Gate → 无可用执行方。
	if exec, ok := s.pickCrossGateExecutor(ctx, n); ok || exec != nil {
		t.Fatalf("expected no executor, got %+v (%v)", exec, ok)
	}

	// 新增两个普通第三方 Gate → 选 ID 最小的。
	thirdA := seedCrossGate(t, s, "third-a", "https://center.example.test", "203.0.113.20", gate.RoleGate, now, true)
	_ = seedCrossGate(t, s, "third-b", "https://center.example.test", "203.0.113.21", gate.RoleGate, now, true)
	exec, ok := s.pickCrossGateExecutor(ctx, n)
	if !ok || exec.ID != thirdA.ID {
		t.Fatalf("expected thirdA (%d), got %v (%v)", thirdA.ID, exec, ok)
	}

	// 再新增一个远程在线支持实测的 scout → 优先选 scout。
	scout := seedCrossGate(t, s, "remote-scout", "https://center.example.test", "203.0.113.30", gate.RoleScout, now, true)
	exec, ok = s.pickCrossGateExecutor(ctx, n)
	if !ok || exec.ID != scout.ID {
		t.Fatalf("expected scout (%d), got %v (%v)", scout.ID, exec, ok)
	}
	_ = colocGate
	_ = offlineGate
	_ = noCapGate
}

func TestCrossGateReachColocatedWithThirdParty(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	colocGate := seedCrossGate(t, s, "local-center-gate", "https://127.0.0.1:8443", "203.0.113.10", gate.RoleGate, now, true)
	third := seedCrossGate(t, s, "hk-scout", "https://center.example.test", "203.0.113.20", gate.RoleScout, now, true)
	n := seedCrossNode(t, s, colocGate, "local-hy2", "hysteria2", 443)

	var calls atomic.Int64
	var gotExecID atomic.Int64
	s.hooks.crossGateNodeTest = func(runCtx context.Context, id, _ int, _ JobRun) (nodeTestResult, error) {
		calls.Add(1)
		eid, _ := runCtx.Value(nodeProbeExecutionKey{}).(int)
		gotExecID.Store(int64(eid))
		if id != n.ID {
			t.Errorf("unexpected node id %d", id)
		}
		return nodeTestResult{
			Status: "passed",
			TCP:    nodeprobe.Check{Status: "passed", LatencyMS: 38},
			UDP:    nodeprobe.Check{Status: "passed", LatencyMS: 42},
		}, nil
	}

	s.checkReachabilitiesNow(ctx, []int{n.ID}, 0)
	s.waitBG(5 * time.Second)

	if calls.Load() != 1 {
		t.Fatalf("expected 1 cross-gate call, got %d", calls.Load())
	}
	if int(gotExecID.Load()) != third.ID {
		t.Fatalf("executor gate id = %d, want %d", gotExecID.Load(), third.ID)
	}
	reach, ok := s.loadReach(ctx, n.ID)
	if !ok {
		t.Fatalf("expected reach result saved for node %d", n.ID)
	}
	if reach.Status != "ok" || !strings.Contains(reach.Why, "由 "+third.Name+" 代测") || reach.LatencyMS != 42 {
		t.Fatalf("unexpected reach result: %+v", reach)
	}
	row := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("node.reach"), audit.TargetEQ("node:"+itoa(n.ID))).
		FirstX(ctx)
	if row.Result != "ok" || row.Detail["cross_gate"] != true {
		t.Fatalf("unexpected audit: %+v", row)
	}

	// 10 分钟冷却期内再次调用不得重复触发互测。
	s.checkReachabilitiesNow(ctx, []int{n.ID}, 0)
	s.waitBG(5 * time.Second)
	if calls.Load() != 1 {
		t.Fatalf("cooldown broken: expected 1 call, got %d", calls.Load())
	}
}

func TestCrossGateReachColocatedNoThirdParty(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	colocGate := seedCrossGate(t, s, "only-local", "https://127.0.0.1:8443", "203.0.113.10", gate.RoleGate, now, true)
	n := seedCrossNode(t, s, colocGate, "local-node", "vless", 443)

	var calls atomic.Int64
	s.hooks.crossGateNodeTest = func(_ context.Context, _, _ int, _ JobRun) (nodeTestResult, error) {
		calls.Add(1)
		return nodeTestResult{Status: "passed"}, nil
	}

	s.checkReachabilitiesNow(ctx, []int{n.ID}, 0)
	s.waitBG(5 * time.Second)

	if calls.Load() != 0 {
		t.Fatalf("expected 0 cross-gate calls, got %d", calls.Load())
	}
	reach, ok := s.loadReach(ctx, n.ID)
	if !ok {
		t.Fatalf("expected unknown reach saved")
	}
	if reach.Status != "unknown" || !strings.Contains(reach.Why, "无法验证外部连接") {
		t.Fatalf("unexpected reach result: %+v", reach)
	}
	if _, cdOK, _ := s.Store.KV.Get(ctx, "reach-cross:"+itoa(n.ID)); cdOK {
		t.Fatalf("cooldown key must not be consumed when no executor is available")
	}
}

func TestCrossGateReachFailedDoesNotLeakGateName(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	colocGate := seedCrossGate(t, s, "local-fail", "https://127.0.0.1:8443", "203.0.113.10", gate.RoleGate, now, true)
	secretExec := seedCrossGate(t, s, "secret-tokyo-vps", "https://center.example.test", "203.0.113.20", gate.RoleScout, now, true)
	n := seedCrossNode(t, s, colocGate, "local-hy2-fail", "hysteria2", 443)

	s.hooks.crossGateNodeTest = func(_ context.Context, _, _ int, _ JobRun) (nodeTestResult, error) {
		return nodeTestResult{
			Status: "failed",
			Why:    "UDP 握手超时",
			UDP:    nodeprobe.Check{Status: "failed", Why: "UDP 握手超时"},
		}, nil
	}

	s.checkReachabilitiesNow(ctx, []int{n.ID}, 0)
	s.waitBG(5 * time.Second)

	reach, ok := s.loadReach(ctx, n.ID)
	if !ok || reach.Status != "failed" {
		t.Fatalf("expected failed reach, got %+v (%v)", reach, ok)
	}
	if strings.Contains(reach.Why, secretExec.Name) {
		t.Fatalf("failed reach.Why must not leak executor gate name %q: %q", secretExec.Name, reach.Why)
	}
}

func TestCrossGateReachRemoteUDPAllTimeout(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	remote := seedCrossGate(t, s, "remote-udp", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
	remote = s.Store.Ent.Gate.UpdateOne(remote).SetAppliedRevision(remote.ConfigRevision).SaveX(ctx)
	scout := seedCrossGate(t, s, "udp-scout", "https://center.example.test", "203.0.113.20", gate.RoleScout, now, true)

	n1 := seedCrossNode(t, s, remote, "hy2-1", "hysteria2", 443)
	n2 := seedCrossNode(t, s, remote, "hy2-2", "hysteria2", 8443)
	if _, err := s.rotateProbeCredential(ctx, n1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.rotateProbeCredential(ctx, n2); err != nil {
		t.Fatal(err)
	}
	// rotateProbeCredential 会推进 ConfigRevision，需要同步 AppliedRevision 让 waitProbeApplied 通过。
	remote = s.Store.Ent.Gate.GetX(ctx, remote.ID)
	s.Store.Ent.Gate.UpdateOne(remote).SetAppliedRevision(remote.ConfigRevision).SetKernelsRunning(map[string]string{"sing-box": "1.12.0"}).ExecX(ctx)

	origBin, origSup, origBatch := s.hooks.deployedProbeBinary, s.hooks.externalProbeSupported, s.hooks.batchNodeProbe
	s.hooks.externalProbeSupported = func() bool { return true }
	s.hooks.deployedProbeBinary = func(_ *Server, _ context.Context, _ string) (string, string, kernelconf.Driver, error) {
		return "mihomo", "1.19.0", kernelconf.Driver{}, nil
	}
	s.hooks.batchNodeProbe = func(_ context.Context, opts nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
		out := map[string]nodeprobe.Check{}
		for _, p := range opts.Proxies {
			out[p["name"].(string)] = nodeprobe.Check{Status: "failed", Why: "连接超时"}
		}
		return out, nil
	}
	t.Cleanup(func() {
		s.hooks.deployedProbeBinary = origBin
		s.hooks.externalProbeSupported = origSup
		s.hooks.batchNodeProbe = origBatch
	})

	var calls atomic.Int64
	s.hooks.crossGateNodeTest = func(runCtx context.Context, _ int, _ int, _ JobRun) (nodeTestResult, error) {
		calls.Add(1)
		eid, _ := runCtx.Value(nodeProbeExecutionKey{}).(int)
		if eid != scout.ID {
			t.Errorf("executor = %d, want scout %d", eid, scout.ID)
		}
		return nodeTestResult{
			Status: "passed",
			UDP:    nodeprobe.Check{Status: "passed", LatencyMS: 55},
		}, nil
	}

	s.checkReachabilitiesNow(ctx, []int{n1.ID, n2.ID}, 0)
	s.waitBG(5 * time.Second)

	if calls.Load() != 2 {
		t.Fatalf("expected 2 cross-gate calls for all-timeout UDP group, got %d", calls.Load())
	}
	for _, id := range []int{n1.ID, n2.ID} {
		r, ok := s.loadReach(ctx, id)
		if !ok || r.Status != "ok" || !strings.Contains(r.Why, "由 "+scout.Name+" 代测") {
			t.Fatalf("node %d reach = %+v (%v)", id, r, ok)
		}
	}
}

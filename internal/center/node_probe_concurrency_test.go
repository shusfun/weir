package center

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

// probeConcurrencyFixture：两台 VPS，A 上 nodesOnA 个节点、B 上 1 个节点；没有持续确认版本的模拟器，
// 用例可以把 B 卡在「等待 VPS 应用配置」。
func probeConcurrencyFixture(t *testing.T, nodesOnA int, run func(context.Context, nodeprobe.Options) (nodeprobe.Result, error)) (*Server, *testClient, []*ent.Node, *ent.Node) {
	t.Helper()
	s, admin, fakeA := setupGate(t, withDeployedProbe(run))
	fakeB := pairFakeGate(t, admin)
	if code, _ := fakeB.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("heartbeat B = %d", code)
	}
	ctx := t.Context()
	// 这里不跑持续确认版本的模拟器（readyDeployedNode 会跑），下方显式确认一次，用例才能把 B 卡在等应用。
	v := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fakeB.id, "preset": "ss2022", "skip_probe": true}, 200)
	onB := s.Store.Ent.Node.GetX(ctx, int(v["id"].(float64)))
	var onA []*ent.Node
	for range nodesOnA {
		v := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": fakeA.id, "preset": "ss2022", "skip_probe": true}, 200)
		onA = append(onA, s.Store.Ent.Node.GetX(ctx, int(v["id"].(float64))))
	}
	ready := func(gid int, nodes []*ent.Node) {
		g := s.Store.Ent.Gate.GetX(ctx, gid)
		ports := []map[string]any{}
		for _, n := range nodes {
			ports = append(ports, map[string]any{"port": n.Port, "proto": nodeProtos(n.Protocol)[0]})
		}
		s.Store.Ent.Gate.UpdateOne(g).SetAppliedRevision(g.ConfigRevision).SetLastSeenAt(time.Now()).
			SetKernelsRunning(map[string]string{onB.Kernel: "1.14.4"}).SetListeningPorts(ports).ExecX(ctx)
	}
	ready(int(fakeA.id), onA)
	ready(int(fakeB.id), []*ent.Node{onB})
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	return s, admin, onA, onB
}

// 等 VPS 应用配置期间不得占用实测名额：B 卡在等应用时，A 上的实测照常执行。
func TestNodeProbeWaitingForApplyDoesNotHoldSlot(t *testing.T) {
	var entered atomic.Int32
	s, admin, onA, onB := probeConcurrencyFixture(t, 1, func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		entered.Add(1)
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	})
	ctx := t.Context()
	gB := s.Store.Ent.Gate.GetX(ctx, onB.GateID)
	s.Store.Ent.Gate.UpdateOne(gB).SetConfigRevision(gB.AppliedRevision + 1).ExecX(ctx)

	waiting := startNodeTest(t, admin, onB.ID)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if j, ok := s.jobs.Get(waiting.ID); ok && j.Step == "正在等待 VPS 应用配置" {
			break
		}
		if time.Now().After(deadline) {
			j, _ := s.jobs.Get(waiting.ID)
			t.Fatalf("B did not reach apply wait: %+v", j)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := s.nodeProbes.exec.inUse(0); got != 0 {
		t.Fatalf("waiting for apply holds %d center slots", got)
	}

	other := startNodeTest(t, admin, onA[0].ID)
	if r := finishNodeTest(t, s, other); r.Status != "passed" {
		t.Fatalf("A blocked or failed while B waits for apply: %+v", r)
	}
	if entered.Load() != 1 {
		t.Fatalf("B executed before its VPS applied config: entered=%d", entered.Load())
	}

	gB = s.Store.Ent.Gate.GetX(ctx, onB.GateID)
	s.Store.Ent.Gate.UpdateOne(gB).SetAppliedRevision(gB.ConfigRevision).ExecX(ctx)
	if r := finishNodeTest(t, s, waiting); r.Status != "passed" {
		t.Fatalf("B after apply: %+v", r)
	}
	if !s.nodeProbes.exec.idle() {
		t.Fatal("probe slots leaked after both tests finished")
	}
}

// 名额规则：同节点互斥、每台执行 VPS 有上限、中心与各 VPS 互不占用，等待被取消时归还已占部分，空闲时不留状态。
func TestNodeProbeSlotsBoundsAndRelease(t *testing.T) {
	var p nodeProbeSlots
	ctx := t.Context()
	short := func() (context.Context, context.CancelFunc) { return context.WithTimeout(ctx, 30*time.Millisecond) }

	r1, err := p.acquire(ctx, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 同一节点：第二次必须等，即使执行位置不同。
	c, cancel := short()
	if _, err := p.acquire(c, 1, 7); err == nil {
		t.Fatal("same node executed concurrently")
	}
	cancel()
	// 指定 VPS 的名额上限为 gateNodeProbeConcurrency，且不占中心名额。
	var gateReleases []func()
	for i := range gateNodeProbeConcurrency {
		r, err := p.acquire(ctx, 10+i, 7)
		if err != nil {
			t.Fatalf("gate slot %d: %v", i, err)
		}
		gateReleases = append(gateReleases, r)
	}
	c, cancel = short()
	if _, err := p.acquire(c, 99, 7); err == nil {
		t.Fatal("gate executor exceeded its concurrency")
	}
	cancel()
	if got := p.inUse(0); got != 1 {
		t.Fatalf("gate tests consumed center slots: %d", got)
	}
	// 中心本机上限 centerNodeProbeConcurrency。
	centerReleases := []func(){r1}
	for i := 1; i < centerNodeProbeConcurrency; i++ {
		r, err := p.acquire(ctx, 20+i, 0)
		if err != nil {
			t.Fatal(err)
		}
		centerReleases = append(centerReleases, r)
	}
	c, cancel = short()
	if _, err := p.acquire(c, 98, 0); err == nil {
		t.Fatal("center exceeded its concurrency")
	}
	cancel()
	// 被拒的等待者没有残留节点独占：节点 98 立刻能在别处执行。
	r98, err := p.acquire(ctx, 98, 8)
	if err != nil {
		t.Fatalf("aborted waiter leaked node token: %v", err)
	}
	r98()
	r98() // release 幂等
	for _, r := range append(centerReleases, gateReleases...) {
		r()
	}
	if !p.idle() {
		t.Fatalf("slots not idle after release: nodes=%d execs=%d", len(p.nodes), len(p.execs))
	}
}

// 后台外部检查占着串行通道与全局锁时，手动实测不再被拖住。
func TestNodeProbeNotBlockedByBackgroundReachLock(t *testing.T) {
	s, admin, onA, _ := probeConcurrencyFixture(t, 1, func(ctx context.Context, o nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	})
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.probeSlots() <- struct{}{}
		defer func() { <-s.probeSlots() }()
		_ = s.Store.Lock.Do(context.Background(), "internal-node-probes", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-done
	})
	<-held
	if r := finishNodeTest(t, s, startNodeTest(t, admin, onA[0].ID)); r.Status != "passed" {
		t.Fatalf("manual test blocked by background reach lock: %+v", r)
	}
}

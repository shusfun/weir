package center

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

func setupSiteTimeoutReachEnv(t *testing.T, s *Server, gates []*ent.Gate, nodes []*ent.Node, results func(name string) nodeprobe.Check) *[]int {
	t.Helper()
	ctx := t.Context()
	for _, n := range nodes {
		if _, err := s.rotateProbeCredential(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range gates {
		fresh := s.Store.Ent.Gate.GetX(ctx, g.ID)
		s.Store.Ent.Gate.UpdateOne(fresh).
			SetAppliedRevision(fresh.ConfigRevision).
			SetKernelsRunning(map[string]string{"sing-box": "1.12.0"}).
			ExecX(ctx)
	}
	origBin, origSup, origBatch, origCross := s.hooks.deployedProbeBinary, s.hooks.externalProbeSupported, s.hooks.batchNodeProbe, s.hooks.crossGateNodeTest
	s.hooks.externalProbeSupported = func() bool { return true }
	s.hooks.deployedProbeBinary = func(_ *Server, _ context.Context, _ string) (string, string, kernelconf.Driver, error) {
		return "mihomo", "1.19.0", kernelconf.Driver{}, nil
	}
	s.hooks.batchNodeProbe = func(_ context.Context, opts nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
		out := make(map[string]nodeprobe.Check, len(opts.Proxies))
		for _, p := range opts.Proxies {
			name := p["name"].(string)
			out[name] = results(name)
		}
		return out, nil
	}
	var (
		mu    sync.Mutex
		calls []int
	)
	s.hooks.crossGateNodeTest = func(_ context.Context, id, _ int, _ JobRun) (nodeTestResult, error) {
		mu.Lock()
		calls = append(calls, id)
		mu.Unlock()
		// 返回 unknown 让 saveCrossGateReach 不覆盖中心本轮写入的 Status/Why，便于同时核验提示文案与代测触发。
		return nodeTestResult{Status: "unknown"}, nil
	}
	t.Cleanup(func() {
		s.hooks.deployedProbeBinary = origBin
		s.hooks.externalProbeSupported = origSup
		s.hooks.batchNodeProbe = origBatch
		s.hooks.crossGateNodeTest = origCross
	})
	return &calls
}

func TestReachSiteTimeoutTriggersSingleUDPGate(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	gateA := seedCrossGate(t, s, "vps-a", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
	gateB := seedCrossGate(t, s, "vps-b", "https://center.example.test", "203.0.113.11", gate.RoleGate, now, true)
	_ = seedCrossGate(t, s, "scout-c", "https://center.example.test", "203.0.113.12", gate.RoleScout, now, true)

	aUDP1 := seedCrossNode(t, s, gateA, "a-hy2-1", "hysteria2", 443)
	aUDP2 := seedCrossNode(t, s, gateA, "a-hy2-2", "hysteria2", 8443)
	bUDP := seedCrossNode(t, s, gateB, "b-hy2-single", "hysteria2", 443)
	bTCP := seedCrossNode(t, s, gateB, "b-vless-tcp", "vless", 8443)

	tcpName := "probe-" + itoa(bTCP.ID)
	calls := setupSiteTimeoutReachEnv(t, s, []*ent.Gate{gateA, gateB}, []*ent.Node{aUDP1, aUDP2, bUDP, bTCP}, func(name string) nodeprobe.Check {
		if name == tcpName {
			return nodeprobe.Check{Status: "passed", LatencyMS: 28}
		}
		return nodeprobe.Check{Status: "failed", Why: "连接超时"}
	})

	s.checkReachabilitiesNow(ctx, []int{aUDP1.ID, aUDP2.ID, bUDP.ID, bTCP.ID}, 0)
	s.waitBG(5 * time.Second)

	called := map[int]bool{}
	for _, id := range *calls {
		called[id] = true
	}
	for _, n := range []*ent.Node{aUDP1, aUDP2, bUDP} {
		r, ok := s.loadReach(ctx, n.ID)
		if !ok {
			t.Fatalf("node %s (%d): expected reach result saved", n.Name, n.ID)
		}
		if r.Status != "unknown" {
			t.Fatalf("node %s (%d): status = %q, want unknown (why=%q)", n.Name, n.ID, r.Status, r.Why)
		}
		if !strings.Contains(r.Why, "全站") {
			t.Fatalf("node %s (%d): why = %q, want contains %q", n.Name, n.ID, r.Why, "全站")
		}
		if !called[n.ID] {
			t.Fatalf("node %s (%d): expected cross-gate probe triggered, calls=%v", n.Name, n.ID, *calls)
		}
	}
	tcpReach, ok := s.loadReach(ctx, bTCP.ID)
	if !ok || tcpReach.Status != "ok" {
		t.Fatalf("tcp node reach = %+v (%v), want ok", tcpReach, ok)
	}
	if called[bTCP.ID] {
		t.Fatalf("tcp node must not trigger cross-gate probe, calls=%v", *calls)
	}
}

func TestReachSiteTimeoutNegativeCases(t *testing.T) {
	t.Run("single_udp_timeout_other_passed", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		now := time.Now().UTC()

		gateA := seedCrossGate(t, s, "vps-a", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
		gateB := seedCrossGate(t, s, "vps-b", "https://center.example.test", "203.0.113.11", gate.RoleGate, now, true)
		_ = seedCrossGate(t, s, "scout-c", "https://center.example.test", "203.0.113.12", gate.RoleScout, now, true)

		aUDP := seedCrossNode(t, s, gateA, "a-hy2", "hysteria2", 443)
		bUDP := seedCrossNode(t, s, gateB, "b-hy2", "hysteria2", 443)

		bName := "probe-" + itoa(bUDP.ID)
		calls := setupSiteTimeoutReachEnv(t, s, []*ent.Gate{gateA, gateB}, []*ent.Node{aUDP, bUDP}, func(name string) nodeprobe.Check {
			if name == bName {
				return nodeprobe.Check{Status: "passed", LatencyMS: 33}
			}
			return nodeprobe.Check{Status: "failed", Why: "连接超时"}
		})

		s.checkReachabilitiesNow(ctx, []int{aUDP.ID, bUDP.ID}, 0)
		s.waitBG(5 * time.Second)

		r, ok := s.loadReach(ctx, aUDP.ID)
		if !ok || r.Status != "failed" {
			t.Fatalf("aUDP reach = %+v (%v), want failed", r, ok)
		}
		if len(*calls) != 0 {
			t.Fatalf("expected 0 cross-gate calls, got %v", *calls)
		}
	})

	t.Run("single_remote_udp_node_timeout", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		now := time.Now().UTC()

		gateA := seedCrossGate(t, s, "vps-a", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
		_ = seedCrossGate(t, s, "scout-c", "https://center.example.test", "203.0.113.12", gate.RoleScout, now, true)

		aUDP := seedCrossNode(t, s, gateA, "a-hy2-only", "hysteria2", 443)
		calls := setupSiteTimeoutReachEnv(t, s, []*ent.Gate{gateA}, []*ent.Node{aUDP}, func(_ string) nodeprobe.Check {
			return nodeprobe.Check{Status: "failed", Why: "timeout"}
		})

		s.checkReachabilitiesNow(ctx, []int{aUDP.ID}, 0)
		s.waitBG(5 * time.Second)

		r, ok := s.loadReach(ctx, aUDP.ID)
		if !ok || r.Status != "failed" {
			t.Fatalf("aUDP reach = %+v (%v), want failed", r, ok)
		}
		if len(*calls) != 0 {
			t.Fatalf("expected 0 cross-gate calls, got %v", *calls)
		}
	})

	t.Run("two_udp_failed_one_refused", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		now := time.Now().UTC()

		gateA := seedCrossGate(t, s, "vps-a", "https://center.example.test", "203.0.113.10", gate.RoleGate, now, true)
		gateB := seedCrossGate(t, s, "vps-b", "https://center.example.test", "203.0.113.11", gate.RoleGate, now, true)
		_ = seedCrossGate(t, s, "scout-c", "https://center.example.test", "203.0.113.12", gate.RoleScout, now, true)

		aUDP := seedCrossNode(t, s, gateA, "a-hy2", "hysteria2", 443)
		bUDP := seedCrossNode(t, s, gateB, "b-hy2", "hysteria2", 443)

		bName := "probe-" + itoa(bUDP.ID)
		calls := setupSiteTimeoutReachEnv(t, s, []*ent.Gate{gateA, gateB}, []*ent.Node{aUDP, bUDP}, func(name string) nodeprobe.Check {
			if name == bName {
				return nodeprobe.Check{Status: "failed", Why: "connection refused"}
			}
			return nodeprobe.Check{Status: "failed", Why: "连接超时"}
		})

		s.checkReachabilitiesNow(ctx, []int{aUDP.ID, bUDP.ID}, 0)
		s.waitBG(5 * time.Second)

		for _, n := range []*ent.Node{aUDP, bUDP} {
			r, ok := s.loadReach(ctx, n.ID)
			if !ok || r.Status != "failed" {
				t.Fatalf("node %s reach = %+v (%v), want failed", n.Name, r, ok)
			}
		}
		if len(*calls) != 0 {
			t.Fatalf("expected 0 cross-gate calls, got %v", *calls)
		}
	})
}

package center

import (
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

func TestListLayaTargetsEligibility(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 1. 4G 内存且已就绪的远端 VPS -> ready / can_activate
	g1 := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g1.id)).
		SetName("node-hk-1").SetPublicHost("192.0.2.28").SetArch("amd64").
		SetLastSeenAt(now).SetHost(map[string]any{"mem_total": float64(4 << 30), "disk_total": float64(40 << 30), "disk_used": float64(10 << 30)}).
		ExecX(ctx)
	_ = s.Store.Tasks.SetCapabilities(ctx, int(g1.id), contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "0.1.34", Arch: "amd64", OS: "linux",
		Tasks: map[string]int{contracts.TaskLayaPrepare: 1, contracts.TaskLayaInstall: 1, contracts.TaskLayaRemove: 1},
	})
	_ = s.recordWorkerResources(ctx, int(g1.id), contracts.WorkerResources{
		Concurrency: 1,
		Components: map[string]contracts.ComponentObservation{
			"laya": {State: "available", Version: "v0.18.0", DeploymentVersion: "v0.18.0", ImageDigest: "sha256:abc", Model: laya.DefaultModel, ObservedAt: now},
		},
	})

	// 2. 1G 内存小机 -> ineligible (内存不足)
	g2 := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g2.id)).
		SetName("Color").SetPublicHost("198.51.100.125").SetArch("amd64").
		SetLastSeenAt(now).SetHost(map[string]any{"mem_total": float64(1 << 30), "disk_total": float64(25 << 30), "disk_used": float64(4 << 30)}).
		ExecX(ctx)
	_ = s.Store.Tasks.SetCapabilities(ctx, int(g2.id), contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "0.1.34", Arch: "amd64", OS: "linux",
		Tasks: map[string]int{contracts.TaskLayaPrepare: 1, contracts.TaskLayaInstall: 1},
	})

	// 3. 4G 内存且能力满足但未部署的远端 VPS -> can_deploy
	g3 := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g3.id)).
		SetName("狗云").SetPublicHost("203.0.113.6").SetArch("amd64").
		SetLastSeenAt(now).SetHost(map[string]any{"mem_total": float64(4 << 30), "disk_total": float64(50 << 30), "disk_used": float64(5 << 30)}).
		ExecX(ctx)
	_ = s.Store.Tasks.SetCapabilities(ctx, int(g3.id), contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "0.1.34", Arch: "amd64", OS: "linux",
		Tasks: map[string]int{contracts.TaskLayaPrepare: 1, contracts.TaskLayaInstall: 1},
	})

	resp := mustJSON(t, admin, "GET", "/api/v1/admin/defense/laya/targets", nil, 200)
	rawTargets, ok := resp["targets"].([]any)
	if !ok || len(rawTargets) < 4 {
		t.Fatalf("targets = %+v", resp)
	}
	byName := map[string]map[string]any{}
	for _, item := range rawTargets {
		m := item.(map[string]any)
		byName[m["name"].(string)] = m
	}
	if byName["node-hk-1"]["status"] != "ready" || byName["node-hk-1"]["can_activate"] != true {
		t.Fatalf("readyGate = %+v", byName["node-hk-1"])
	}
	if byName["狗云"]["status"] != "can_deploy" || byName["狗云"]["can_deploy"] != true {
		t.Fatalf("eligibleGate = %+v", byName["狗云"])
	}
	if byName["Color"]["status"] != "ineligible" || byName["Color"]["can_deploy"] != false {
		t.Fatalf("smallGate = %+v", byName["Color"])
	}
}

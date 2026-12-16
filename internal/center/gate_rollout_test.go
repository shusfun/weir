package center

import (
	"testing"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

func TestGateUpdatePausePreservesManualTarget(t *testing.T) {
	g := &ent.Gate{ID: 1, Arch: "amd64"}
	devServer := &Server{}
	if target := devServer.releaseTarget(t.Context(), g.Arch, false); target != nil {
		t.Fatalf("dev build releaseTarget = %+v, want nil", target)
	}

	withCenterVersion(t, "0.2.0")
	s := &Server{Config: Config{GateUpdatesPaused: true, DataDir: t.TempDir()}}
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	if _, err := s.weirReleaseAssets(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if target := s.heartbeatRelease(t.Context(), g, "older"); target != nil {
		t.Fatal("paused rollout sent an automatic update")
	}
	target := s.releaseTarget(t.Context(), g.Arch, false)
	if target == nil || target.Version != buildinfo.Version || len(target.URLs) == 0 || len(target.SHA256) != 64 || len(target.CenterSHA256) != 64 || target.CenterSize <= 0 {
		t.Fatalf("paused rollout blocked or returned incomplete explicit target: %+v", target)
	}
	s.Config.GateUpdatesPaused = false
	if target := s.heartbeatRelease(t.Context(), g, "older"); target == nil || target.Version != buildinfo.Version || len(target.URLs) == 0 {
		t.Fatal("resumed rollout did not follow the center")
	}
}

func TestGateRolloutHardPausedAndColocatedExclusion(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	if _, err := s.weirReleaseAssets(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	mountRolloutRoutesForTest(s, admin)

	remote := pairFakeGate(t, admin)
	local := pairFakeGate(t, admin)
	ctx := t.Context()

	remoteGate, err := s.Store.Ent.Gate.Get(ctx, int(remote.id))
	if err != nil {
		t.Fatal(err)
	}
	localGate, err := s.Store.Ent.Gate.UpdateOneID(int(local.id)).SetCenterURL("https://127.0.0.1:19810").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 同机 Gate 不参与自动跟随与远程灰度批次。
	if target := s.heartbeatRelease(ctx, localGate, "0.0.1"); target != nil {
		t.Fatalf("colocated gate must not receive automatic heartbeat release, got %+v", target)
	}
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put manual = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": buildinfo.Version,
		"batches":        [][]int{{localGate.ID}},
	}, nil); w.Code != 409 {
		t.Fatalf("start rollout with colocated gate = %d %s, want 409", w.Code, w.Body.String())
	}

	// 开启硬暂停闸门：视图返回 hard_paused=true 与原因，自动模式与批量 start/resume 均禁止，但显式单台目标仍可用。
	s.Config.GateUpdatesPaused = true
	view := decode(t, admin.do("GET", "/api/v1/admin/rollout/gate", nil, nil))
	if view["hard_paused"] != true || view["hard_pause_reason"] == "" {
		t.Fatalf("hard pause view = %v", view)
	}
	if target := s.heartbeatRelease(ctx, remoteGate, "0.0.1"); target != nil {
		t.Fatalf("hard paused auto mode returned target %+v", target)
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": buildinfo.Version,
		"batches":        [][]int{{remoteGate.ID}},
	}, nil); w.Code != 409 {
		t.Fatalf("hard paused start rollout = %d %s, want 409", w.Code, w.Body.String())
	}
	if target := s.releaseTarget(ctx, remoteGate.Arch, false); target == nil || target.Version != buildinfo.Version {
		t.Fatalf("explicit releaseTarget blocked by hard pause: %+v", target)
	}

	// 解除硬暂停后启动并暂停，再开启硬暂停应拒绝 resume 并禁止心跳下发；最后解除硬暂停并恢复。
	s.Config.GateUpdatesPaused = false
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": buildinfo.Version,
		"batches":        [][]int{{remoteGate.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("start rollout = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/pause", nil, nil); w.Code != 200 {
		t.Fatalf("pause rollout = %d %s", w.Code, w.Body.String())
	}
	s.Config.GateUpdatesPaused = true
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/resume", nil, nil); w.Code != 409 {
		t.Fatalf("hard paused resume rollout = %d %s, want 409", w.Code, w.Body.String())
	}
	if target := s.heartbeatRelease(ctx, remoteGate, "0.0.1"); target != nil {
		t.Fatalf("hard paused running/paused rollout returned target %+v", target)
	}
	s.Config.GateUpdatesPaused = false
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/resume", nil, nil); w.Code != 200 {
		t.Fatalf("resume rollout = %d %s", w.Code, w.Body.String())
	}
	if target := s.heartbeatRelease(ctx, remoteGate, "0.0.1"); target == nil || target.Version != buildinfo.Version {
		t.Fatalf("resumed rollout did not dispatch target: %+v", target)
	}
	if _, err := s.Store.Ent.Gate.Query().Where(gate.IDEQ(remoteGate.ID)).Only(ctx); err != nil {
		t.Fatal(err)
	}
}

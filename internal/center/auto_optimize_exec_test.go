package center

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
	"github.com/shusfun/weir/packages/laya"
)

func opsLayaByFlag(t *testing.T, retestNormal *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/api/version"):
			_, _ = w.Write([]byte(`{"version":"` + strings.TrimPrefix(laya.OllayaVersion, "v") + `"}`))
		case strings.Contains(r.URL.Path, "/api/show"):
			_, _ = w.Write([]byte(`{"digest":"` + laya.ModelManifestSHA256 + `"}`))
		default:
			choice := "suspicious"
			if retestNormal.Load() {
				choice = "normal"
			}
			_, _ = w.Write([]byte(`{"answers":{"category":{"choice":"` + choice + `","confidence":0.9}}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setAutoOptimizeMode(t *testing.T, s *Server, mode string, mutate func(*autoOptimizeSettings)) autoOptimizeSettings {
	t.Helper()
	ctx := t.Context()
	cur, err := s.autoOptimizeSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cur.Mode = mode
	if mutate != nil {
		mutate(&cur)
	}
	saved, err := s.saveAutoOptimizeSettings(ctx, cur, cur.Revision, 1)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func makeAutoDraft(t *testing.T, s *Server, gid int, steps []DraftStep, autoRunID string) (*opsRecord, *Draft) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()
	r := &opsRecord{
		ID:        randomHex(8),
		GateID:    gid,
		Gate:      "test-gate",
		Origin:    "host.health",
		TraceID:   randomHex(16),
		Status:    "pending",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.saveOpsRecord(ctx, r); err != nil {
		t.Fatal(err)
	}
	d := &Draft{
		ID:        randomToken(12),
		Kind:      "actions",
		Origin:    DraftOriginAutoOptimize,
		Status:    "passed",
		Explain:   "自优化测试草稿",
		CreatedAt: now,
		Steps:     steps,
		GateID:    gid,
		TraceID:   r.TraceID,
		OpsRecord: r.ID,
		OpsStatus: "pending",
		AutoRunID: autoRunID,
	}
	if err := s.saveDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	return r, d
}

func seedGateCongestion(t *testing.T, s *Server, gid int, val string) {
	t.Helper()
	g := s.Store.Ent.Gate.GetX(t.Context(), gid)
	host := map[string]any{"health": map[string]any{"congestion": val}}
	if g.Host != nil {
		for k, v := range g.Host {
			if k != "health" {
				host[k] = v
			}
		}
	}
	s.Store.Ent.Gate.UpdateOneID(gid).SetHost(host).ExecX(t.Context())
}

func stubHostRepairCap(t *testing.T, fn func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error)) {
	t.Helper()
	for i := range opReadCaps {
		if opReadCaps[i].Name == "host.repair" {
			orig := opReadCaps[i].exec
			opReadCaps[i].exec = fn
			t.Cleanup(func() { opReadCaps[i].exec = orig })
			return
		}
	}
	t.Fatal("host.repair capability not found")
}

func TestAutoOptimizeExecModesAndGuards(t *testing.T) {
	t.Run("off_and_shadow", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		g := pairFakeGate(t, admin)
		seedGateCongestion(t, s, int(g.id), "cubic+fq")
		var execCalls atomic.Int32
		stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			execCalls.Add(1)
			return func(context.Context) error { return nil }, nil
		})
		steps := []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}

		// 1. Mode=off：不执行、不写记录，草稿仍 passed。
		setAutoOptimizeMode(t, s, "off", nil)
		r1, d1 := makeAutoDraft(t, s, int(g.id), steps, "run-off")
		s.runAutoOptimize(ctx, r1, d1)
		if runs, err := s.listAutoOptimizeRuns(ctx, 10); err != nil || len(runs) != 0 {
			t.Fatalf("mode=off runs=%+v err=%v", runs, err)
		}
		if execCalls.Load() != 0 {
			t.Fatal("mode=off must not execute")
		}
		if got, err := s.loadDraft(ctx, d1.ID); err != nil || got.Status != "passed" {
			t.Fatalf("draft status=%+v err=%v", got, err)
		}

		// 2. Mode=shadow：写 shadow_recorded，未执行，草稿仍 passed。
		setAutoOptimizeMode(t, s, "shadow", nil)
		r2, d2 := makeAutoDraft(t, s, int(g.id), steps, "run-shadow")
		s.runAutoOptimize(ctx, r2, d2)
		runs, err := s.listAutoOptimizeRuns(ctx, 10)
		if err != nil || len(runs) != 1 || runs[0].Status != "shadow_recorded" || len(runs[0].Inverse) != 1 {
			t.Fatalf("mode=shadow runs=%+v err=%v", runs, err)
		}
		if execCalls.Load() != 0 {
			t.Fatal("mode=shadow must not execute")
		}
		if got, err := s.loadDraft(ctx, d2.ID); err != nil || got.Status != "passed" {
			t.Fatalf("draft status=%+v err=%v", got, err)
		}
	})

	t.Run("retire_blocked_and_four_steps_blocked", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		g := pairFakeGate(t, admin)
		setAutoOptimizeMode(t, s, "auto", nil)
		seedGateCongestion(t, s, int(g.id), "cubic+fq")

		// 3. 砍类动作（edge.pool.retire_candidate）在 auto 下 blocked，草稿保留。
		rRet, dRet := makeAutoDraft(t, s, int(g.id), []DraftStep{{Action: "edge.pool.retire_candidate", Title: "退役优选候选", Args: map[string]any{"edge_pool_id": float64(1), "candidate_code": "a0010001"}}}, "run-ret")
		s.runAutoOptimize(ctx, rRet, dRet)
		runs, _ := s.listAutoOptimizeRuns(ctx, 10)
		if len(runs) != 1 || runs[0].Status != "blocked" || !strings.Contains(runs[0].Reason, "只能人工确认") {
			t.Fatalf("retire runs=%+v", runs)
		}
		if _, err := s.loadDraft(ctx, dRet.ID); err != nil {
			t.Fatalf("draft should remain for admin: %v", err)
		}

		// 5. 4 步草稿：blocked。
		step := DraftStep{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}
		r4, d4 := makeAutoDraft(t, s, int(g.id), []DraftStep{step, step, step, step}, "run-4")
		s.runAutoOptimize(ctx, r4, d4)
		runs, _ = s.listAutoOptimizeRuns(ctx, 10)
		if len(runs) < 1 || runs[0].Status != "blocked" || !strings.Contains(runs[0].Reason, "超过 3 步") {
			t.Fatalf("4-step runs=%+v", runs)
		}
	})

	t.Run("laya_unavailable_blocks", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		g := pairFakeGate(t, admin)
		setAutoOptimizeMode(t, s, "auto", nil)
		seedGateCongestion(t, s, int(g.id), "cubic+fq")
		var execCalls atomic.Int32
		stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			execCalls.Add(1)
			return func(context.Context) error { return nil }, nil
		})
		// 4. Laya 未配置 / 不可用：auto_optimize 必定 blocked。
		steps := []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}
		r, d := makeAutoDraft(t, s, int(g.id), steps, "run-nolaya")
		s.runAutoOptimize(ctx, r, d)
		runs, _ := s.listAutoOptimizeRuns(ctx, 10)
		if len(runs) != 1 || runs[0].Status != "blocked" || execCalls.Load() != 0 {
			t.Fatalf("laya unavailable runs=%+v exec=%d", runs, execCalls.Load())
		}
	})

	t.Run("nil_undo_and_revoke_and_circuit", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		var retestOK atomic.Bool
		layaSrv := opsLayaByFlag(t, &retestOK)
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		g := pairFakeGate(t, admin)
		seedGateCongestion(t, s, int(g.id), "cubic+fq")
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
			c.HourlyLimit = 5
			c.TargetCooldownMinutes = 5
			c.CircuitThreshold = 2
		})

		// 6. 第 2 步 exec 返回 nil undo：第 1 步已撤回，记录 rolled_back 或 rollback_failed。
		var stepIdx atomic.Int32
		var undone atomic.Bool
		stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			if stepIdx.Add(1) == 1 {
				return func(context.Context) error { undone.Store(true); return nil }, nil
			}
			return nil, nil
		})
		s1 := DraftStep{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}
		s2 := DraftStep{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "cubic"}}
		rNil, dNil := makeAutoDraft(t, s, int(g.id), []DraftStep{s1, s2}, "run-nil-undo")
		s.runAutoOptimize(ctx, rNil, dNil)
		runs, _ := s.listAutoOptimizeRuns(ctx, 10)
		if !undone.Load() || len(runs) != 1 || (runs[0].Status != "rolled_back" && runs[0].Status != "rollback_failed") {
			t.Fatalf("nil undo undone=%v runs=%+v", undone.Load(), runs)
		}
		// 清除熔断器并测 applied + revoke（复测判定 normal）。
		_, _ = s.resetAutoOptimizeCircuit(ctx, 1)
		var state atomic.Value
		state.Store("cubic")
		stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			prev := state.Load().(string)
			next, _ := st.Args["value"].(string)
			state.Store(next)
			retestOK.Store(next == "bbr")
			return func(context.Context) error { state.Store(prev); retestOK.Store(false); return nil }, nil
		})
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
			c.HourlyLimit = 10
			c.TargetCooldownMinutes = 5
		})
		// 先换一台 gate 避免冷却冲突。
		g2 := pairFakeGate(t, admin)
		seedGateCongestion(t, s, int(g2.id), "cubic+fq")
		rOK, dOK := makeAutoDraft(t, s, int(g2.id), []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g2.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "run-ok")
		s.runAutoOptimize(ctx, rOK, dOK)
		runs, _ = s.listAutoOptimizeRuns(ctx, 10)
		if runs[0].Status != "applied" || state.Load().(string) != "bbr" {
			t.Fatalf("expected applied/bbr, got run=%+v state=%v", runs[0], state.Load())
		}
		// 13. 撤销 applied 记录：用 Inverse 执行，目标回到执行前，Status=revoked。
		res := mustJSON(t, admin, "POST", "/api/v1/admin/auto-optimize/runs/"+runs[0].ID+"/revoke", nil, 200)
		if res["status"] != "revoked" || state.Load().(string) != "cubic" {
			t.Fatalf("revoke res=%+v state=%v", res, state.Load())
		}
	})

	t.Run("hourly_limit_and_concurrent", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		var retestOK atomic.Bool
		layaSrv := opsLayaByFlag(t, &retestOK)
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		g1 := pairFakeGate(t, admin)
		g2 := pairFakeGate(t, admin)
		seedGateCongestion(t, s, int(g1.id), "cubic+fq")
		seedGateCongestion(t, s, int(g2.id), "cubic+fq")
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) { c.HourlyLimit = 1; c.TargetCooldownMinutes = 5 })
		var execCalls atomic.Int32
		stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			execCalls.Add(1)
			retestOK.Store(true)
			return func(context.Context) error { return nil }, nil
		})
		r1, d1 := makeAutoDraft(t, s, int(g1.id), []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g1.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "run-c1")
		r2, d2 := makeAutoDraft(t, s, int(g2.id), []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g2.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "run-c2")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); s.runAutoOptimize(ctx, r1, d1) }()
		go func() { defer wg.Done(); s.runAutoOptimize(ctx, r2, d2) }()
		wg.Wait()
		if execCalls.Load() != 1 {
			t.Fatalf("concurrent HourlyLimit=1 executed %d times, want 1", execCalls.Load())
		}
		runs, _ := s.listAutoOptimizeRuns(ctx, 10)
		if len(runs) != 2 {
			t.Fatalf("expected 2 runs, got %d", len(runs))
		}
		statuses := map[string]int{}
		for _, r := range runs {
			statuses[r.Status]++
		}
		if statuses["applied"] != 1 || statuses["blocked"] != 1 {
			t.Fatalf("statuses=%v runs=%+v", statuses, runs)
		}
	})

	t.Run("retest_failure_rolls_back_and_opens_circuit", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		var decisions atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.Path, "/api/version"):
				_, _ = w.Write([]byte(`{"version":"` + strings.TrimPrefix(laya.OllayaVersion, "v") + `"}`))
			case strings.Contains(r.URL.Path, "/api/show"):
				_, _ = w.Write([]byte(`{"digest":"` + laya.ModelManifestSHA256 + `"}`))
			default:
				if decisions.Add(1) == 1 {
					_, _ = w.Write([]byte(`{"answers":{"category":{"choice":"suspicious","confidence":0.9}}}`))
					return
				}
				// 复测时仍判定 suspicious 且高置信度 → 复测未改善 → 自动倒序 undo。
				_, _ = w.Write([]byte(`{"answers":{"category":{"choice":"suspicious","confidence":0.9}}}`))
			}
		}))
		t.Cleanup(srv.Close)
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": srv.URL, "model": "observer"})
		g := pairFakeGate(t, admin)
		seedGateCongestion(t, s, int(g.id), "cubic+fq")
		setAutoOptimizeMode(t, s, "auto", func(c *autoOptimizeSettings) {
			c.HourlyLimit = 10
			c.TargetCooldownMinutes = 5
			c.CircuitThreshold = 1
		})
		var state atomic.Value
		state.Store("cubic")
		stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
			prev := state.Load().(string)
			next, _ := st.Args["value"].(string)
			state.Store(next)
			return func(context.Context) error { state.Store(prev); return nil }, nil
		})
		r1, d1 := makeAutoDraft(t, s, int(g.id), []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "run-rb1")
		s.runAutoOptimize(ctx, r1, d1)
		if state.Load().(string) != "cubic" {
			t.Fatalf("expected rollback to cubic, got %v", state.Load())
		}
		runs, _ := s.listAutoOptimizeRuns(ctx, 10)
		if len(runs) != 1 || runs[0].Status != "rolled_back" {
			t.Fatalf("expected rolled_back run, got %+v", runs)
		}
		cs, err := s.autoOptimizeCircuit(ctx)
		if err != nil || !cs.Open || cs.ConsecutiveFailures != 1 {
			t.Fatalf("circuit=%+v err=%v", cs, err)
		}
		// 9. 熔断开启后，合法草稿被拦下且未执行。
		r2, d2 := makeAutoDraft(t, s, int(g.id), []DraftStep{{Action: "host.repair", Title: "宿主修复", Args: map[string]any{"gate_id": float64(g.id), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}, "run-rb2")
		s.runAutoOptimize(ctx, r2, d2)
		runs, _ = s.listAutoOptimizeRuns(ctx, 10)
		if runs[0].Status != "blocked" || !strings.Contains(runs[0].Reason, "熔断") {
			t.Fatalf("expected circuit_open block, got %+v", runs[0])
		}
	})

	t.Run("proxy_group_only_add_and_edge_adopt_guard", func(t *testing.T) {
		s, _, n, pool := edgeDraftFixture(t)
		ctx := t.Context()
		// 创建测试分组。
		u := s.Store.Ent.User.GetX(ctx, 1)
		pol, err := loadPolicy(u)
		if err != nil {
			t.Fatal(err)
		}
		pol.Groups = append(pol.Groups, contracts.ProxyGroup{ID: 1, Name: "AI", Kind: "fallback", Members: []string{"node:" + itoa(n.ID)}, IntervalSeconds: 60})
		pm, err := policyMap(pol)
		if err != nil {
			t.Fatal(err)
		}
		u.Update().SetProxyPolicy(pm).ExecX(ctx)

		// 删成员：被拒。
		delStep := DraftStep{Action: "proxy.group_update", Title: "修改我的分组", Args: map[string]any{
			"user_id": float64(u.ID), "group_id": float64(1), "revision": float64(pol.Revision),
			"members": "node:99999",
		}}
		if err := s.checkAutoOptimizeOnlyAdd(ctx, []DraftStep{delStep}); err == nil || !strings.Contains(err.Error(), "不能删成员") {
			t.Fatalf("expected delete-member block, got %v", err)
		}
		// 换 selector.exit_ids：被拒。
		selStep := DraftStep{Action: "proxy.group_update", Title: "修改我的分组", Args: map[string]any{
			"user_id": float64(u.ID), "group_id": float64(1), "revision": float64(pol.Revision),
			"selector": map[string]any{"exit_ids": []any{float64(99)}},
		}}
		if err := s.checkAutoOptimizeOnlyAdd(ctx, []DraftStep{selStep}); err == nil || !strings.Contains(err.Error(), "换 AI 固定落地") {
			t.Fatalf("expected selector block, got %v", err)
		}
		// 只加成员：通过守卫。
		addStep := DraftStep{Action: "proxy.group_update", Title: "修改我的分组", Args: map[string]any{
			"user_id": float64(u.ID), "group_id": float64(1), "revision": float64(pol.Revision),
			"members": "node:" + itoa(n.ID) + ",node:99999",
		}}
		if err := s.checkAutoOptimizeOnlyAdd(ctx, []DraftStep{addStep}); err != nil {
			t.Fatalf("add-only should pass guard: %v", err)
		}
		// adopt_candidate 拦截非公网地址；合法公网候选生成 edge.pool.unadopt_candidate 撤销步骤。
		privStep := DraftStep{Action: "edge.pool.adopt_candidate", Args: map[string]any{"edge_pool_id": float64(pool.ID), "addr": "10.0.0.1"}}
		if err := s.checkAutoOptimizeOnlyAdd(ctx, []DraftStep{privStep}); err == nil || !strings.Contains(err.Error(), "公网") {
			t.Fatalf("expected non-public block, got %v", err)
		}
		c := s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("b0010001").SetAddr("104.16.2.2").SetLabel("s1").SetState(edgecandidate.StateShadow).SaveX(ctx)
		inv, dryInv, adoptions, err := s.buildAutoOptimizeInverse(ctx, "run-adopt-1", []DraftStep{{Action: "edge.pool.adopt_candidate", Args: map[string]any{"edge_pool_id": float64(pool.ID), "candidate_code": c.Code, "state": "active"}}})
		if err != nil {
			t.Fatalf("expected adopt_candidate inverse to succeed, got %v", err)
		}
		if len(inv) != 1 || inv[0].Action != "edge.pool.unadopt_candidate" || inv[0].Args["run_id"] != "run-adopt-1" || inv[0].Args["candidate_code"] != c.Code {
			t.Fatalf("unexpected adopt inverse: %+v", inv)
		}
		if len(dryInv) != 1 || len(adoptions) != 1 || adoptions[0].Created || adoptions[0].PrevState != contracts.EdgeCandidateShadow || adoptions[0].AdoptedState != contracts.EdgeCandidateActive {
			t.Fatalf("unexpected dryInv=%+v adoptions=%+v", dryInv, adoptions)
		}
		if err := s.validateAutoOptimizeInverse(ctx, dryInv); err != nil {
			t.Fatalf("validateAutoOptimizeInverse failed: %v", err)
		}
	})

	t.Run("non_admin_403_and_model_fault_isolation", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		// 11. 普通用户访问 runs 和 revoke 返回 403。
		mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "member-opt@example.test", "password": "Passw0rd12345"}, 200)
		member := login(t, s, "member-opt@example.test", "Passw0rd12345")
		if w := member.do("GET", "/api/v1/admin/auto-optimize/runs", nil, nil); w.Code != 403 {
			t.Fatalf("member GET runs = %d, want 403", w.Code)
		}
		if w := member.do("POST", "/api/v1/admin/auto-optimize/runs/abc/revoke", nil, nil); w.Code != 403 {
			t.Fatalf("member POST revoke = %d, want 403", w.Code)
		}

		// 12. 模型故障：dsh 返回错误 → 运维记录 unknown、无 auto 记录；poolGroupCounts / alertConditions 正常。
		layaSrv := opsLaya(t, "suspicious")
		saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
			t.Fatal(err)
		}
		g := pairFakeGate(t, admin)
		s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
			return dsh.JobResult{}, errors.New("model unreachable")
		}
		s.triggerOps(ctx, int(g.id), "host.health", "dns polluted")
		r := waitOpsRecord(t, admin, func(r map[string]any) bool { return r["status"] != "judging" && r["status"] != "drafting" })
		if r["status"] != "unknown" {
			t.Fatalf("expected unknown ops record on model error, got %+v", r)
		}
		if runs, err := s.listAutoOptimizeRuns(ctx, 10); err != nil || len(runs) != 0 {
			t.Fatalf("expected no auto runs on model error, got %+v err=%v", runs, err)
		}
		if _, err := s.poolGroupCounts(ctx, time.Now().UTC(), 2); err != nil {
			t.Fatalf("poolGroupCounts affected by model fault: %v", err)
		}
		if _, err := s.alertConditions(ctx, time.Now().UTC(), defaultAlertRules()); err != nil {
			t.Fatalf("alertConditions affected by model fault: %v", err)
		}
	})

	t.Run("audit_error_recorded_in_reason", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		run := &autoOptimizeRun{ID: "audit-err-1", Mode: "auto", Target: "gate:1"}
		res := draftExecResult{Applied: 1, RejudgeNote: "复测通过", AuditError: "审计记录写入失败：db busy"}
		if err := s.classifyAutoOptimizeResult(t.Context(), run, res, nil, "trace-1", "draft-1", nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if run.Status != "applied" || !strings.Contains(run.Reason, "审计记录写入失败：db busy") {
			t.Fatalf("expected AuditError in run.Reason, got status=%q reason=%q", run.Status, run.Reason)
		}
	})
}

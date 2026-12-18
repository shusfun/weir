package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/contracts"
)

func stubUnavailableReleaseGitHub(t *testing.T, s *Server) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}
}

func stubAvailableReleaseGitHub(t *testing.T, s *Server, versions ...string) {
	t.Helper()
	if len(versions) == 0 {
		versions = []string{buildinfo.Version}
	}
	pkgs := map[string][]byte{}
	byTag := map[string]string{}
	var srv *httptest.Server
	for _, v := range versions {
		byTag["/repos/shusfun/weir/releases/tags/v"+v] = v
		for _, arch := range []string{"amd64", "arm64"} {
			name := releaseAssetName(v, arch)
			pkgs[name] = []byte("weir-package-" + v + "-" + arch)
			if s.Config.DataDir != "" || s.Path != "" {
				dir := filepath.Join(s.dataDir(), "releases", v, arch)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				bin := []byte("weir-bin-" + v + "-" + arch)
				sum := sha256.Sum256(bin)
				if err := os.WriteFile(filepath.Join(dir, "weir"), bin, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "weir.sha256"), []byte(hex.EncodeToString(sum[:])), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v, ok := byTag[r.URL.Path]; ok {
			var as []map[string]any
			for _, arch := range []string{"amd64", "arm64"} {
				name := releaseAssetName(v, arch)
				sum := sha256.Sum256(pkgs[name])
				as = append(as, map[string]any{
					"name":                 name,
					"browser_download_url": srv.URL + "/dl/" + name,
					"digest":               "sha256:" + hex.EncodeToString(sum[:]),
					"size":                 len(pkgs[name]),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + v, "assets": as})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			if body, ok := pkgs[strings.TrimPrefix(r.URL.Path, "/dl/")]; ok {
				_, _ = w.Write(body)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}
	s.weirRel.mu.Lock()
	s.weirRel.version, s.weirRel.assets, s.weirRel.err, s.weirRel.at, s.weirRel.loading = "", nil, nil, time.Time{}, nil
	s.weirRel.mu.Unlock()
}

func mountRolloutRoutesForTest(s *Server, admin *testClient) {
	for _, ri := range admin.router.Routes() {
		if ri.Method == "GET" && ri.Path == "/api/v1/admin/rollout/gate" {
			return
		}
	}
	g := admin.router.Group("/api/v1/admin", s.authenticate, s.auditProxyDenied, requireAdmin)
	s.rolloutRoutes(g)
}

func withCenterVersion(t *testing.T, v string) {
	t.Helper()
	prev := buildinfo.Version
	buildinfo.Version = v
	t.Cleanup(func() { buildinfo.Version = prev })
}

func TestRolloutCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.0", "0.1.9", 1},
		{"0.1.9", "0.2.0", -1},
		{"0.10.0", "0.2.0", 1},
		{"v0.2.0", "0.2.0", 0},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"development", "0.2.0", 0},
		{"0.2.0", "development", 0},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Fatalf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestRolloutGateCanaryBatchProgressionAndCompletion(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	_, _ = s.weirReleaseAssets(t.Context(), true)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	fg2 := pairFakeGate(t, admin)
	fg3 := pairFakeGate(t, admin)

	ctx := t.Context()
	g1, _ := s.Store.Ent.Gate.Get(ctx, int(fg1.id))
	g2, _ := s.Store.Ent.Gate.Get(ctx, int(fg2.id))
	g3, _ := s.Store.Ent.Gate.Get(ctx, int(fg3.id))

	// 切为 manual 模式后，idle 状态不主动跟随更新。
	w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil)
	if w.Code != 200 {
		t.Fatalf("put mode = %d %s", w.Code, w.Body.String())
	}
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target != nil {
		t.Fatalf("manual idle gate received target %+v", target)
	}

	// 发起金丝雀分批灰度：[g1], [g2, g3]。
	w = admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID}, {g2.ID, g3.ID}},
		"timeout_sec":    120,
	}, nil)
	if w.Code != 200 {
		t.Fatalf("start gate rollout = %d %s", w.Code, w.Body.String())
	}
	started := decode(t, w)
	if started["state"] != "running" || started["cursor"] != float64(0) {
		t.Fatalf("started = %v", started)
	}

	// 第 1 批只允许 g1 领取，g2/g3 不得领取。
	if target := s.heartbeatRelease(ctx, g2, "0.1.9"); target != nil {
		t.Fatalf("batch 1 gate g2 received target prematurely: %+v", target)
	}
	if target := s.heartbeatRelease(ctx, g3, "0.1.9"); target != nil {
		t.Fatalf("batch 1 gate g3 received target prematurely: %+v", target)
	}
	t1 := s.heartbeatRelease(ctx, g1, "0.1.9")
	if t1 == nil || t1.Version != "0.2.0" {
		t.Fatalf("canary g1 target = %+v, want 0.2.0", t1)
	}

	st, _, _, err := s.loadGateRolloutState(ctx)
	if err != nil || st.DispatchedAt[g1.ID].IsZero() || !st.DispatchedAt[g2.ID].IsZero() {
		t.Fatalf("dispatched_at after g1 heartbeat = %+v err=%v", st.DispatchedAt, err)
	}

	// g1 上报目标版本 0.2.0，第 1 批完成并自动推进到第 2 批。
	now := time.Now().UTC()
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, "0.2.0", nil, nil, 0, now); err != nil {
		t.Fatalf("advance g1 = %v", err)
	}
	st, _, _, _ = s.loadGateRolloutState(ctx)
	if st.Cursor != 1 || st.State != "running" || !containsInt(st.CompletedGates, g1.ID) {
		t.Fatalf("after canary completion = %+v", st)
	}
	if len(st.DispatchedAt) != 0 {
		t.Fatalf("dispatched_at must reset on batch advance: %+v", st.DispatchedAt)
	}

	// 第 2 批 g2 与 g3 都可领取目标版本。
	if t2 := s.heartbeatRelease(ctx, g2, "0.1.9"); t2 == nil || t2.Version != "0.2.0" {
		t.Fatalf("batch 1 g2 target = %+v", t2)
	}
	if t3 := s.heartbeatRelease(ctx, g3, "0.1.9"); t3 == nil || t3.Version != "0.2.0" {
		t.Fatalf("batch 1 g3 target = %+v", t3)
	}

	// g2 先完成，g3 未完成时仍停留在 running。
	if err := s.advanceRolloutsOnHeartbeat(ctx, g2, "0.2.0", nil, nil, 0, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	st, _, _, _ = s.loadGateRolloutState(ctx)
	if st.State != "running" || st.Cursor != 1 {
		t.Fatalf("partial batch 1 state = %+v", st)
	}

	// g3 完成后，整体进入 completed。
	if err := s.advanceRolloutsOnHeartbeat(ctx, g3, "0.2.0", nil, nil, 0, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	st, _, _, _ = s.loadGateRolloutState(ctx)
	if st.State != "completed" || len(st.CompletedGates) != 3 {
		t.Fatalf("final gate rollout state = %+v", st)
	}

	if n, _ := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("rollout.gate.start")).Count(ctx); n != 1 {
		t.Fatalf("rollout.gate.start audit count = %d", n)
	}
}

func TestRolloutGateFailureAutoPauseResumeAndAbort(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	_, _ = s.weirReleaseAssets(t.Context(), true)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	fg2 := pairFakeGate(t, admin)
	ctx := t.Context()
	g1, _ := s.Store.Ent.Gate.Get(ctx, int(fg1.id))
	g2, _ := s.Store.Ent.Gate.Get(ctx, int(fg2.id))

	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put mode = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID}, {g2.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}

	t1 := s.heartbeatRelease(ctx, g1, "0.1.9")
	if t1 == nil || t1.RolloutRevision == 0 {
		t.Fatalf("expected g1 release target with rollout revision, got %+v", t1)
	}
	firstRev := t1.RolloutRevision

	// 早于下发时间的陈旧失败记录不得误触发 paused_on_failure。
	staleSU := &contracts.SelfUpdateStatus{Version: "0.2.0", State: "failed", Error: "old failure", At: time.Now().UTC().Add(-time.Minute)}
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, "0.1.9", nil, staleSU, 0, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	st, _, _, _ := s.loadGateRolloutState(ctx)
	if st.State != "running" {
		t.Fatalf("stale self_update failure must be ignored, got %+v", st)
	}

	// g1 上报本轮新的 self_update failed，立即自动暂停。
	su := &contracts.SelfUpdateStatus{Version: "0.2.0", State: "failed", Error: "sha256 checksum mismatch", At: time.Now().UTC()}
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, "0.1.9", nil, su, 0, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	st, _, _, _ = s.loadGateRolloutState(ctx)
	if st.State != "paused_on_failure" || st.FailedGates[g1.ID] != "sha256 checksum mismatch" {
		t.Fatalf("paused_on_failure state = %+v", st)
	}
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target != nil {
		t.Fatalf("paused_on_failure must not dispatch target: %+v", target)
	}

	// 手动恢复后清除失败态并递增 RolloutRevision；旧失败（At 早于 resume）也不得再次打回。
	for !time.Now().UTC().After(su.At) {
		time.Sleep(time.Millisecond)
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/resume", nil, nil); w.Code != 200 {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, "0.1.9", nil, su, 0, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	st, _, _, _ = s.loadGateRolloutState(ctx)
	if st.State != "running" || len(st.FailedGates) != 0 {
		t.Fatalf("resumed state = %+v", st)
	}
	tResumed := s.heartbeatRelease(ctx, g1, "0.1.9")
	if tResumed == nil || tResumed.RolloutRevision <= firstRev {
		t.Fatalf("resumed target must bump RolloutRevision (%d -> %+v)", firstRev, tResumed)
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/pause", map[string]any{"reason": "维护窗口暂停"}, nil); w.Code != 200 {
		t.Fatalf("pause = %d %s", w.Code, w.Body.String())
	}
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target != nil {
		t.Fatalf("manually paused must not dispatch target: %+v", target)
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/abort", nil, nil); w.Code != 200 {
		t.Fatalf("abort = %d %s", w.Code, w.Body.String())
	}
	st, _, _, _ = s.loadGateRolloutState(ctx)
	if st.State != "idle" || st.TargetVersion != "" || len(st.Batches) != 0 {
		t.Fatalf("aborted state = %+v", st)
	}
}

func TestRolloutTimeoutsAutoPauseBothGateAndKernel(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	_, _ = s.weirReleaseAssets(t.Context(), true)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	fg2 := pairFakeGate(t, admin)
	ctx := t.Context()
	g1, _ := s.Store.Ent.Gate.Get(ctx, int(fg1.id))
	g2, _ := s.Store.Ent.Gate.Get(ctx, int(fg2.id))

	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put mode = %d %s", w.Code, w.Body.String())
	}
	// Gate 灰度超时检测（含已下发超时与离线未领取超时）。
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID, g2.ID}},
		"timeout_sec":    30,
	}, nil); w.Code != 200 {
		t.Fatalf("start gate = %d %s", w.Code, w.Body.String())
	}
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target == nil {
		t.Fatal("expected g1 dispatch")
	}
	gst, _, _, _ := s.loadGateRolloutState(ctx)
	dispatched := gst.DispatchedAt[g1.ID]

	if err := s.CheckRolloutTimeouts(ctx, dispatched.Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}
	gst, _, _, _ = s.loadGateRolloutState(ctx)
	if gst.State != "running" {
		t.Fatalf("before timeout must stay running, got %+v", gst)
	}
	if err := s.CheckRolloutTimeouts(ctx, dispatched.Add(31*time.Second)); err != nil {
		t.Fatal(err)
	}
	gst, _, _, _ = s.loadGateRolloutState(ctx)
	if gst.State != "paused_on_failure" || gst.FailedGates[g1.ID] != "更新后超时未上报目标版本" || gst.FailedGates[g2.ID] != "节点离线或超时未领取更新" {
		t.Fatalf("after gate timeout = %+v", gst)
	}

	// 内核灰度超时检测。
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/start", map[string]any{
		"kernel":         "xray",
		"target_version": "26.3.27",
		"batches":        [][]int{{g1.ID}, {g2.ID}},
		"timeout_sec":    45,
	}, nil); w.Code != 200 {
		t.Fatalf("start kernel = %d %s", w.Code, w.Body.String())
	}
	kst, _, _, _ := s.loadKernelRolloutState(ctx)
	kDispatched := kst.DispatchedAt[g1.ID]
	if kDispatched.IsZero() {
		t.Fatal("kernel rollout start must record DispatchedAt")
	}
	if err := s.CheckRolloutTimeouts(ctx, kDispatched.Add(46*time.Second)); err != nil {
		t.Fatal(err)
	}
	kst, _, _, _ = s.loadKernelRolloutState(ctx)
	if kst.State != "paused_on_failure" || kst.FailedGates[g1.ID] != "更新后超时未上报目标版本" {
		t.Fatalf("after kernel timeout = %+v", kst)
	}
}

func TestRolloutCASConflictAndConcurrency(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	_, _ = s.weirReleaseAssets(t.Context(), true)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	ctx := t.Context()

	// 初始 revision = 0，传错 expected_revision 必须返回 409。
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{
		"mode":              "manual",
		"expected_revision": 99,
	}, nil); w.Code != 409 {
		t.Fatalf("stale expected_revision = %d %s, want 409", w.Code, w.Body.String())
	}

	// 正确 expected_revision=0 成功，revision 递增到 1。
	w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{
		"mode":              "manual",
		"expected_revision": 0,
	}, nil)
	if w.Code != 200 || decode(t, w)["revision"] != float64(1) {
		t.Fatalf("put mode with revision 0 = %d %s", w.Code, w.Body.String())
	}

	// 再次携带旧版本 0 发起 start -> 409。
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version":    "0.2.0",
		"batches":           [][]int{{int(fg1.id)}},
		"expected_revision": 0,
	}, nil); w.Code != 409 {
		t.Fatalf("stale start expected_revision = %d %s, want 409", w.Code, w.Body.String())
	}

	// 底层 DB CAS 校验：传入过期 dbRev 必须返回 errRolloutConflict。
	st, dbRev, exists, err := s.loadGateRolloutState(ctx)
	if err != nil || !exists {
		t.Fatalf("load state = %v exists=%v", err, exists)
	}
	if err := s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision+1, dbRev+100, true, time.Now().UTC()); !errors.Is(err, errRolloutConflict) {
		t.Fatalf("saveRolloutSetting with stale dbRev = %v, want errRolloutConflict", err)
	}

	// 内核 CAS 冲突检查。
	w = admin.do("POST", "/api/v1/admin/rollout/kernel/start", map[string]any{
		"kernel":            "sing-box",
		"target_version":    "1.14.4",
		"batches":           [][]int{{int(fg1.id)}},
		"expected_revision": 0,
	}, nil)
	if w.Code != 200 || decode(t, w)["revision"] != float64(1) {
		t.Fatalf("kernel start = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/pause", map[string]any{
		"expected_revision": 0,
	}, nil); w.Code != 409 {
		t.Fatalf("stale kernel pause = %d %s, want 409", w.Code, w.Body.String())
	}

	// 并发切模式时在 Lock.Do 内串行递增 Revision，不丢更新。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			mode := "auto"
			if idx%2 == 1 {
				mode = "manual"
			}
			_ = s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
				cur, curDBRev, ex, err := s.loadGateRolloutState(ctx)
				if err != nil {
					return err
				}
				cur.Mode = mode
				cur.UpdatedAt = time.Now().UTC()
				cur.Revision++
				return s.saveRolloutSetting(ctx, gateRolloutSettingKey, cur, cur.Revision, curDBRev, ex, cur.UpdatedAt)
			})
		}(i)
	}
	wg.Wait()
	finalSt, _, _, _ := s.loadGateRolloutState(ctx)
	if finalSt.Revision != 9 {
		t.Fatalf("concurrent revision = %d, want 9", finalSt.Revision)
	}
}

func TestRolloutCenterSemverYieldAndSupersede(t *testing.T) {
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0", "0.1.9")
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	ctx := t.Context()
	g1, _ := s.Store.Ent.Gate.Get(ctx, int(fg1.id))

	// 1. 新版本中心（0.2.0）切换手动灰度并发起灰度；随后模拟旧版本中心（0.1.9）收到心跳。
	withCenterVersion(t, "0.2.0")
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put mode = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	beforeSt, _, _, _ := s.loadGateRolloutState(ctx)

	buildinfo.Version = "0.1.9"
	if target := s.heartbeatRelease(ctx, g1, "0.1.8"); target != nil {
		t.Fatalf("older center must yield and never downgrade/dispatch: %+v", target)
	}
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, "0.2.0", nil, nil, 0, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckRolloutTimeouts(ctx, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/abort", nil, nil); w.Code != 409 {
		t.Fatalf("older center abort must be rejected with 409, got %d %s", w.Code, w.Body.String())
	}
	afterYield, _, _, _ := s.loadGateRolloutState(ctx)
	if afterYield.State != "running" || afterYield.Revision != beforeSt.Revision {
		t.Fatalf("older center modified newer rollout: before=%+v after=%+v", beforeSt, afterYield)
	}

	// 2. 中心升级到更高版本（0.10.0 > 0.2.0），将旧进行中批次标记为 superseded。
	buildinfo.Version = "0.10.0"
	if target := s.heartbeatRelease(ctx, g1, "0.1.8"); target != nil {
		t.Fatalf("superseding heartbeat must not dispatch obsolete target: %+v", target)
	}
	supersededSt, _, _, _ := s.loadGateRolloutState(ctx)
	if supersededSt.State != "superseded" {
		t.Fatalf("expected superseded state, got %+v", supersededSt)
	}
	view := decode(t, admin.do("GET", "/api/v1/admin/rollout/gate", nil, nil))
	if view["state"] != "superseded" {
		t.Fatalf("view state = %v, want superseded", view["state"])
	}
}

func TestKernelRolloutBatchPinsHeartbeatAndFailure(t *testing.T) {
	s, admin := newInstalledServer(t)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	fg2 := pairFakeGate(t, admin)
	fg3 := pairFakeGate(t, admin)
	ctx := t.Context()

	// 发起 xray 内核滚动升级：[g1], [g2, g3]。
	w := admin.do("POST", "/api/v1/admin/rollout/kernel/start", map[string]any{
		"kernel":         "xray",
		"target_version": "26.3.27",
		"batches":        [][]int{{int(fg1.id)}, {int(fg2.id), int(fg3.id)}},
		"timeout_sec":    300,
	}, nil)
	if w.Code != 200 {
		t.Fatalf("kernel start = %d %s", w.Code, w.Body.String())
	}

	g1, _ := s.Store.Ent.Gate.Get(ctx, int(fg1.id))
	g2, _ := s.Store.Ent.Gate.Get(ctx, int(fg2.id))
	g3, _ := s.Store.Ent.Gate.Get(ctx, int(fg3.id))
	if g1.KernelPins["xray"] != "26.3.27" || g1.ConfigRevision <= 1 {
		t.Fatalf("g1 pin/revision not updated on batch 0 dispatch: pins=%v rev=%d", g1.KernelPins, g1.ConfigRevision)
	}
	if g2.KernelPins["xray"] != "" || g3.KernelPins["xray"] != "" {
		t.Fatalf("batch 1 gates must not be pinned before batch 0 completes: g2=%v g3=%v", g2.KernelPins, g3.KernelPins)
	}

	// AppliedRevision 尚未追上 ConfigRevision 时，不能判定完成。
	now := time.Now().UTC()
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, g1.Version, map[string]string{"xray": "26.3.27"}, nil, 0, now); err != nil {
		t.Fatal(err)
	}
	kst, _, _, _ := s.loadKernelRolloutState(ctx)
	if kst.Cursor != 0 || len(kst.CompletedGates) != 0 {
		t.Fatalf("kernel rollout completed before AppliedRevision >= ConfigRevision: %+v", kst)
	}

	// g1 应用新配置并运行目标内核，第 1 批完成并自动派发第 2 批。
	g1, _ = g1.Update().SetAppliedRevision(g1.ConfigRevision).Save(ctx)
	if err := s.advanceRolloutsOnHeartbeat(ctx, g1, g1.Version, map[string]string{"xray": "26.3.27"}, nil, 0, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	kst, _, _, _ = s.loadKernelRolloutState(ctx)
	if kst.Cursor != 1 || kst.State != "running" || !containsInt(kst.CompletedGates, g1.ID) {
		t.Fatalf("after g1 kernel ack = %+v", kst)
	}

	g2, _ = s.Store.Ent.Gate.Get(ctx, g2.ID)
	g3, _ = s.Store.Ent.Gate.Get(ctx, g3.ID)
	if g2.KernelPins["xray"] != "26.3.27" || g3.KernelPins["xray"] != "26.3.27" || g2.ConfigRevision <= 1 || g3.ConfigRevision <= 1 {
		t.Fatalf("batch 1 pins/revisions not bumped: g2=%v/%d g3=%v/%d", g2.KernelPins, g2.ConfigRevision, g3.KernelPins, g3.ConfigRevision)
	}

	// g2 应用配置失败（failedRevision >= ConfigRevision），触发自动暂停。
	g2, _ = g2.Update().SetFailedRevision(g2.ConfigRevision).SetLastError("xray binary checksum failed").Save(ctx)
	if err := s.advanceRolloutsOnHeartbeat(ctx, g2, g2.Version, map[string]string{"xray": "25.1.1"}, nil, g2.FailedRevision, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	kst, _, _, _ = s.loadKernelRolloutState(ctx)
	if kst.State != "paused_on_failure" || kst.FailedGates[g2.ID] != "xray binary checksum failed" {
		t.Fatalf("expected paused_on_failure on g2 failedRevision, got %+v", kst)
	}

	// 恢复后重新递增 ConfigRevision 派发第 2 批剩余节点，并全部完成。
	prevG2Rev := g2.ConfigRevision
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/resume", nil, nil); w.Code != 200 {
		t.Fatalf("kernel resume = %d %s", w.Code, w.Body.String())
	}
	g2, _ = s.Store.Ent.Gate.Get(ctx, g2.ID)
	g3, _ = s.Store.Ent.Gate.Get(ctx, g3.ID)
	if g2.ConfigRevision <= prevG2Rev {
		t.Fatalf("resume must re-bump remaining batch gates: before=%d after=%d", prevG2Rev, g2.ConfigRevision)
	}
	g2, _ = g2.Update().SetAppliedRevision(g2.ConfigRevision).SetFailedRevision(0).SetLastError("").Save(ctx)
	g3, _ = g3.Update().SetAppliedRevision(g3.ConfigRevision).Save(ctx)

	if err := s.advanceRolloutsOnHeartbeat(ctx, g2, g2.Version, map[string]string{"xray": "26.3.27"}, nil, 0, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.advanceRolloutsOnHeartbeat(ctx, g3, g3.Version, map[string]string{"xray": "26.3.27"}, nil, 0, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	kst, _, _, _ = s.loadKernelRolloutState(ctx)
	if kst.State != "completed" || len(kst.CompletedGates) != 3 {
		t.Fatalf("final kernel rollout state = %+v", kst)
	}

	// 再测一次 pause + abort 路由。
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/start", map[string]any{
		"kernel":         "sing-box",
		"target_version": "1.14.4",
		"batches":        [][]int{{g1.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("second kernel start = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/pause", nil, nil); w.Code != 200 {
		t.Fatalf("kernel pause = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/abort", nil, nil); w.Code != 200 {
		t.Fatalf("kernel abort = %d %s", w.Code, w.Body.String())
	}
	kst, _, _, _ = s.loadKernelRolloutState(ctx)
	if kst.State != "idle" || kst.Kernel != "" || kst.TargetVersion != "" {
		t.Fatalf("aborted kernel state = %+v", kst)
	}
}

func TestRolloutModeGuardsUpToDateAndRollbackUnlock(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubAvailableReleaseGitHub(t, s, "0.2.0", "0.1.9")
	_, _ = s.weirReleaseAssets(t.Context(), true)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	fg2 := pairFakeGate(t, admin)
	ctx := t.Context()
	g1, _ := s.Store.Ent.Gate.UpdateOneID(int(fg1.id)).SetVersion("0.2.0").SetKernelsRunning(map[string]string{"xray": "26.3.27"}).Save(ctx)
	g2, _ := s.Store.Ent.Gate.UpdateOneID(int(fg2.id)).SetVersion("0.1.9").SetKernelsRunning(map[string]string{"xray": "25.1.1"}).Save(ctx)

	// 1. 自动跟随模式下拒绝启动手动灰度批次。
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g2.ID}},
	}, nil); w.Code != 409 {
		t.Fatalf("start in auto mode = %d %s, want 409", w.Code, w.Body.String())
	}

	// 2. 切为手动灰度后，校验版本号、超时范围与已达目标版本节点拦截。
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put manual = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.1.8",
		"batches":        [][]int{{g2.ID}},
	}, nil); w.Code != 400 {
		t.Fatalf("mismatched target_version = %d %s, want 400", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g2.ID}},
		"timeout_sec":    10,
	}, nil); w.Code != 400 {
		t.Fatalf("too small timeout = %d %s, want 400", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID}},
	}, nil); w.Code != 409 {
		t.Fatalf("up-to-date gate start = %d %s, want 409", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/kernel/start", map[string]any{
		"kernel":         "xray",
		"target_version": "26.3.27",
		"batches":        [][]int{{g1.ID}},
	}, nil); w.Code != 409 {
		t.Fatalf("up-to-date kernel start = %d %s, want 409", w.Code, w.Body.String())
	}

	// 3. 启动合法 Gate 灰度后，进行中不允许切回自动跟随。
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g2.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("valid manual start = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "auto"}, nil); w.Code != 409 {
		t.Fatalf("switch to auto while running = %d %s, want 409", w.Code, w.Body.String())
	}

	// 4. 灰度完成后，切回自动跟随应将状态归位 idle 并清空历史目标；随后即使中心回滚到 0.1.9，自动跟随仍正常工作。
	if err := s.advanceRolloutsOnHeartbeat(ctx, g2, "0.2.0", nil, nil, 0, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "auto"}, nil)
	if w.Code != 200 {
		t.Fatalf("switch completed to auto = %d %s", w.Code, w.Body.String())
	}
	view := decode(t, w)
	if view["state"] != "idle" || view["target_version"] != "" {
		t.Fatalf("completed -> auto must reset state to idle: %v", view)
	}
	buildinfo.Version = "0.1.9"
	_, _ = s.weirReleaseAssets(ctx, true)
	if target := s.heartbeatRelease(ctx, g2, "0.1.8"); target == nil || target.Version != "0.1.9" {
		t.Fatalf("auto mode after rollback blocked by stale completed rollout: %+v", target)
	}
}

func TestRolloutGateDefersHeartbeatWhileReleaseMetadataLoading(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	ctx := t.Context()
	g1, err := s.Store.Ent.Gate.Get(ctx, int(fg1.id))
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var srv *httptest.Server
	pkg := map[string][]byte{
		releaseAssetName("0.2.0", "amd64"): []byte("weir-amd64"),
		releaseAssetName("0.2.0", "arm64"): []byte("weir-arm64"),
	}
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/shusfun/weir/releases/tags/v0.2.0":
			once.Do(func() { close(started) })
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			var assets []map[string]any
			for _, arch := range []string{"amd64", "arm64"} {
				name := releaseAssetName("0.2.0", arch)
				sum := sha256.Sum256(pkg[name])
				assets = append(assets, map[string]any{
					"name":                 name,
					"browser_download_url": srv.URL + "/dl/" + name,
					"digest":               "sha256:" + hex.EncodeToString(sum[:]),
					"size":                 len(pkg[name]),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.2.0", "assets": assets})
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			_, _ = w.Write(pkg[strings.TrimPrefix(r.URL.Path, "/dl/")])
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		srv.Close()
	})
	u, _ := url.Parse(srv.URL)
	s.GitHub = &ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}

	// 1. 自动跟随模式（idle）下首次 GitHub 元数据还在加载：心跳返回 nil 延后一轮。
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target != nil {
		t.Fatalf("auto idle heartbeat should defer while loading, got %+v", target)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("release metadata fetch did not start")
	}
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target != nil {
		t.Fatalf("auto idle heartbeat should still defer while loading, got %+v", target)
	}

	// 2. 手动灰度（running）下元数据还在加载：返回 nil，且不写 DispatchedAt。
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put manual = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	if target := s.heartbeatRelease(ctx, g1, "0.1.9"); target != nil {
		t.Fatalf("running rollout should defer while metadata loading, got %+v", target)
	}
	st, _, _, err := s.loadGateRolloutState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.DispatchedAt[g1.ID].IsZero() {
		t.Fatalf("DispatchedAt must remain zero when heartbeat is deferred, got %+v", st.DispatchedAt)
	}

	// 3. 放行元数据并等待就绪后，下一次心跳立即下发带 URLs 与 SHA256 的目标，并写入 DispatchedAt。
	close(release)
	if _, err := s.weirReleaseAssets(ctx, true); err != nil {
		t.Fatalf("weirReleaseAssets = %v", err)
	}
	target := s.heartbeatRelease(ctx, g1, "0.1.9")
	if target == nil || target.Version != "0.2.0" || target.SHA256 == "" || len(target.URLs) == 0 || target.RolloutRevision == 0 {
		t.Fatalf("after metadata ready target = %+v", target)
	}
	st, _, _, err = s.loadGateRolloutState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.DispatchedAt[g1.ID].IsZero() {
		t.Fatalf("DispatchedAt not recorded after ready dispatch: %+v", st)
	}
}

func TestRolloutRejectsUnavailableOrEmptyURLRelease(t *testing.T) {
	withCenterVersion(t, "0.2.0")
	s, admin := newInstalledServer(t)
	stubUnavailableReleaseGitHub(t, s)
	_, _ = s.weirReleaseAssets(t.Context(), true)
	mountRolloutRoutesForTest(s, admin)

	fg1 := pairFakeGate(t, admin)
	ctx := t.Context()
	g1, err := s.Store.Ent.Gate.UpdateOneID(int(fg1.id)).SetVersion("0.1.9").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 发布清单不可用时，自动跟随心跳不得下发空 URL ReleaseTarget。
	if rel := s.heartbeatRelease(ctx, g1, "0.1.9"); rel != nil {
		t.Fatalf("unavailable release auto heartbeat = %+v, want nil", rel)
	}

	// 2. 手动灰度开启后仍未拿到有效 URLs 时，heartbeatRelease 返回 nil 且不标记 DispatchedAt。
	if w := admin.do("PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, nil); w.Code != 200 {
		t.Fatalf("put manual = %d %s", w.Code, w.Body.String())
	}
	if w := admin.do("POST", "/api/v1/admin/rollout/gate/start", map[string]any{
		"target_version": "0.2.0",
		"batches":        [][]int{{g1.ID}},
	}, nil); w.Code != 200 {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	if rel := s.heartbeatRelease(ctx, g1, "0.1.9"); rel != nil {
		t.Fatalf("unavailable release manual rollout heartbeat = %+v, want nil", rel)
	}
	st, _, _, err := s.loadGateRolloutState(ctx)
	if err != nil || !st.DispatchedAt[g1.ID].IsZero() {
		t.Fatalf("DispatchedAt must remain zero when releaseTarget is nil: %+v err=%v", st.DispatchedAt, err)
	}

	// 3. 手动立即更新（POST /admin/gates/:id/update）在无有效 URLs/SHA256 时必须明确 503 release_unavailable 拒绝，不下发动作。
	fg1.heartbeat("0.1.9")
	if w := admin.do("POST", "/api/v1/admin/gates/"+itoa(g1.ID)+"/update", nil, nil); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "release_unavailable") {
		t.Fatalf("updateGateRelease without valid URLs = %d %s, want 503 release_unavailable", w.Code, w.Body.String())
	}

	// 4. 补齐发布清单与本地缓存二进制后，返回完整 URLs、SHA256、CenterSHA256 与 CenterSize。
	stubAvailableReleaseGitHub(t, s, "0.2.0")
	if _, err := s.weirReleaseAssets(ctx, true); err != nil {
		t.Fatal(err)
	}
	rel := s.heartbeatRelease(ctx, g1, "0.1.9")
	if rel == nil || len(rel.URLs) == 0 || len(rel.SHA256) != 64 || len(rel.CenterSHA256) != 64 || rel.CenterSize <= 0 {
		t.Fatalf("available rollout target = %+v, want populated URLs, SHA256, CenterSHA256 and CenterSize", rel)
	}
}

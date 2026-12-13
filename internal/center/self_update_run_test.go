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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/layahost"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/packages/contracts"
)

func updateDir(t *testing.T) {
	t.Helper()
	old := selfupdate.Dir
	selfupdate.Dir = t.TempDir()
	t.Cleanup(func() { selfupdate.Dir = old })
}

func writeRootStatus(t *testing.T, st selfupdate.Status) {
	t.Helper()
	b, _ := json.Marshal(st)
	if err := os.WriteFile(filepath.Join(selfupdate.Dir, "status.json"), b, 0o640); err != nil {
		t.Fatal(err)
	}
}

// 预下载进行中：即使 status.json 里是上一次已结束的记录，也显示这次的进度（页面据此继续轮询）。
func TestUpdateRunPrefetchHidesFinishedStatus(t *testing.T) {
	updateDir(t)
	done := time.Now().Add(-time.Hour)
	writeRootStatus(t, selfupdate.Status{ID: "web-old", Action: "update", State: "done", Version: "0.1.1", Started: done, Finished: &done})
	s := &Server{}
	release := make(chan struct{})
	entered := make(chan struct{})
	s.jobs.Start(selfUpdateJob, "self-update", "x", func(ctx context.Context, run JobRun) (map[string]any, error) {
		run.SetOutput(map[string]any{"version": "0.1.2"})
		run.Step("中心预下载发布包")
		run.Progress(fetch.Progress{Done: 1, Total: 2, Source: "VPS 东京"})
		close(entered)
		<-release
		return nil, errors.New("写不了请求")
	})
	<-entered
	r := s.currentUpdateRun(time.Now())
	if r == nil || r.Phase != updatePrefetch || r.Status != jobRunning || r.Version != "0.1.2" || r.Source != "VPS 东京" || !r.Cancellable {
		t.Fatalf("prefetch run = %+v", r)
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*5)
	defer cancel()
	s.jobs.Wait(ctx, selfUpdateJob)
	if r := s.currentUpdateRun(time.Now()); r.Phase != updateFailed || r.Error != "写不了请求" {
		t.Fatalf("failed run = %+v", r)
	}
}

// 交接之后：更新服务没接手前是「等接手」，超过时限如实算失败并能重新发起；接手后日志接在预下载后面，
// 中心重启（任务记录没了）后仍然在。
func TestUpdateRunHandoffAndRestart(t *testing.T) {
	updateDir(t)
	s := &Server{}
	now := time.Now().UTC()
	h := selfupdate.Handoff{ID: "web-update-1", Action: "update", From: "0.1.21", Version: "0.1.22", Source: "VPS 东京", Started: now.Add(-20 * time.Second), At: now,
		Logs: []selfupdate.HandoffLog{{At: now, Text: "从 VPS 东京 下载"}}}
	if err := selfupdate.WriteHandoff(h); err != nil {
		t.Fatal(err)
	}
	if err := selfupdate.WriteRequest(selfupdate.Request{ID: h.ID, Action: h.Action, Version: h.Version}); err != nil {
		t.Fatal(err)
	}
	r := s.currentUpdateRun(now)
	if r.Phase != updateWaiting || r.Status != jobRunning || r.Version != h.Version || r.Source != "VPS 东京" || len(r.Logs) != 1 {
		t.Fatalf("waiting = %+v", r)
	}
	late := s.currentUpdateRun(now.Add(updatePickup + time.Second))
	if late.Phase != updateFailed || late.Status != jobFailed || !late.Stalled || !strings.Contains(late.Error, "weir-update.path") || late.Finished == nil {
		t.Fatalf("stalled = %+v", late)
	}
	writeRootStatus(t, selfupdate.Status{ID: h.ID, Action: h.Action, From: h.From, Version: h.Version, State: "installing", Started: now,
		Logs: []string{now.Format(time.RFC3339) + " 使用中心预下载的发布包"}})
	r = s.currentUpdateRun(now.Add(time.Minute))
	if r.Phase != updateInstalling || r.Status != jobRunning || len(r.Logs) != 2 || r.Logs[0].Text != "从 VPS 东京 下载" || r.Logs[1].Text != "使用中心预下载的发布包" || r.Source != "VPS 东京" {
		t.Fatalf("installing = %+v", r)
	}
	finished := now.Add(time.Minute)
	writeRootStatus(t, selfupdate.Status{ID: h.ID, Action: h.Action, From: h.From, Version: h.Version, State: "done", Started: now, Finished: &finished})
	if r = s.currentUpdateRun(now.Add(2 * time.Minute)); r.Phase != updateDone || r.Status != jobDone || r.Source != "VPS 东京" {
		t.Fatalf("done = %+v", r)
	}
}

// root 卡住：不再一直显示进行中。
func TestUpdateRunRootTimeout(t *testing.T) {
	updateDir(t)
	s := &Server{}
	now := time.Now().UTC()
	writeRootStatus(t, selfupdate.Status{ID: "web-1", Action: "update", State: "downloading", Started: now.Add(-updateTimeout - time.Minute), Logs: []string{}})
	if r := s.currentUpdateRun(now); r.Status != jobFailed || !strings.Contains(r.Error, "30 分钟") {
		t.Fatalf("timeout = %+v", r)
	}
}

// 状态接口只读本机：GitHub 连不上也立即返回。
func TestUpdateStatusDoesNotTouchGitHub(t *testing.T) {
	s, admin, _ := setupGate(t)
	updateDir(t)
	hit := false
	s.GitHub = fakeGitHubThatFails(&hit)
	body := mustJSON(t, admin, "GET", "/api/v1/admin/system/update/status", nil, 200)
	if hit || body["current"] == nil || body["run"] != nil {
		t.Fatalf("status = %v hit=%v", body, hit)
	}
}

func TestUpdateStatusExcludesHostOperations(t *testing.T) {
	server, admin, _ := setupGate(t)
	updateDir(t)
	now := time.Now().UTC()
	for _, action := range []string{"prepare-laya", "enable-local-gate"} {
		for _, state := range []string{"installing", "done", "failed"} {
			t.Run(action+"/"+state, func(t *testing.T) {
				status := selfupdate.Status{ID: "host-operation", Action: action, State: state, From: "0.1.22", Started: now}
				if state != "installing" {
					status.Finished = &now
				}
				writeRootStatus(t, status)
				body := mustJSON(t, admin, "GET", "/api/v1/admin/system/update/status", nil, 200)
				if body["current"] == nil || body["run"] != nil {
					t.Fatalf("host %s/%s leaked into version status: %v", action, state, body["run"])
				}
				for _, notice := range server.notices(t.Context()) {
					if notice.ID == "update-failed:"+status.ID {
						t.Fatalf("host operation emitted version update notice: %+v", notice)
					}
				}
			})
		}
	}
}

func TestUpdateRunKeepsReceiptAfterHostOperation(t *testing.T) {
	updateDir(t)
	now := time.Now().UTC()
	h := selfupdate.Handoff{ID: "web-update-1", Action: "update", From: "0.1.21", Version: "0.1.22", Started: now.Add(-time.Minute), At: now}
	if err := selfupdate.WriteHandoff(h); err != nil {
		t.Fatal(err)
	}
	writeRootStatus(t, selfupdate.Status{ID: "host-operation", Action: "prepare-laya", State: "done", Started: now})
	s := &Server{}
	if run := s.currentUpdateRun(now); run != nil {
		t.Fatalf("unverified handoff was treated as active: %+v", run)
	}
	receipt, err := json.Marshal(selfupdate.Status{ID: h.ID, Action: h.Action, State: "done", From: h.From, Version: h.Version, Started: now, Finished: &now})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(selfupdate.Dir, "operation-"+h.ID+".json"), receipt, 0o640); err != nil {
		t.Fatal(err)
	}
	if run := s.currentUpdateRun(now); run == nil || run.Status != jobDone || run.Version != h.Version {
		t.Fatalf("version receipt = %+v", run)
	}
}

// Apply 在安装回调阻塞期间，磁盘上已没有 request.json，中心 currentUpdateRun 仍无缝读到 installing 并衔接预下载日志与来源。
func TestUpdateRunApplyHandoffWhileInstallingWithoutRequestFile(t *testing.T) {
	ensureTestShell(t)

	oldVersion := buildinfo.Version
	oldDir := selfupdate.Dir
	oldWorkDir := selfupdate.WorkDir
	oldBase := selfupdate.Base
	oldRoleFile := selfupdate.RoleFile
	oldCenterCfg := selfupdate.CenterCfg
	oldGitHub := selfupdate.GitHub
	t.Cleanup(func() {
		buildinfo.Version = oldVersion
		selfupdate.Dir = oldDir
		selfupdate.WorkDir = oldWorkDir
		selfupdate.Base = oldBase
		selfupdate.RoleFile = oldRoleFile
		selfupdate.CenterCfg = oldCenterCfg
		selfupdate.GitHub = oldGitHub
	})

	root := t.TempDir()
	selfupdate.Dir = filepath.Join(root, "update")
	selfupdate.WorkDir = filepath.Join(root, "work")
	selfupdate.Base = filepath.Join(root, "opt")
	selfupdate.RoleFile = filepath.Join(root, "role")
	selfupdate.CenterCfg = filepath.Join(root, "center.json")
	for _, d := range []string{selfupdate.Dir, selfupdate.Base} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(selfupdate.RoleFile, []byte("standalone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(selfupdate.CenterCfg, []byte(`{"listen":"127.0.0.1:19810"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	buildinfo.Version = "0.1.21"

	const targetVer = "0.1.22"
	body := buildTestReleaseTarball(t, targetVer)
	prefetchPath := filepath.Join(selfupdate.Dir, selfupdate.PrefetchName(targetVer, runtime.GOARCH))
	if err := os.WriteFile(prefetchPath, body, 0o640); err != nil {
		t.Fatal(err)
	}

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/shusfun/weir/releases/tags/v"+targetVer {
			_ = json.NewEncoder(w).Encode(testReleasePayload(srv.URL, targetVer, body))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	selfupdate.GitHub = func() ghrelease.Client {
		return ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}
	}

	syncDir := t.TempDir()
	startedFile := filepath.Join(syncDir, "started")
	releaseFile := filepath.Join(syncDir, "release")
	t.Setenv("WEIR_TEST_STARTED", startedFile)
	t.Setenv("WEIR_TEST_RELEASE", releaseFile)
	t.Cleanup(func() { _ = os.WriteFile(releaseFile, []byte("1"), 0o600) })

	now := time.Now().UTC()
	h := selfupdate.Handoff{
		ID:      "web-apply-handoff-1",
		Action:  "update",
		From:    "0.1.21",
		Version: targetVer,
		Source:  "VPS 东京",
		Started: now.Add(-15 * time.Second),
		At:      now,
		Logs:    []selfupdate.HandoffLog{{At: now, Text: "从 VPS 东京 下载"}},
	}
	if err := selfupdate.WriteHandoff(h); err != nil {
		t.Fatal(err)
	}
	if err := selfupdate.WriteRequest(selfupdate.Request{ID: h.ID, Action: "update", Version: targetVer}); err != nil {
		t.Fatal(err)
	}

	applyErr := make(chan error, 1)
	go func() {
		applyErr <- selfupdate.Apply(t.Context())
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(startedFile); err == nil {
			break
		}
		select {
		case err := <-applyErr:
			t.Fatalf("Apply exited before reaching installer: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for installer to start")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := os.Lstat(filepath.Join(selfupdate.Dir, "request.json")); !os.IsNotExist(err) {
		t.Fatalf("request.json must be removed before installer blocks: %v", err)
	}

	s := &Server{}
	r := s.currentUpdateRun(time.Now())
	if r == nil {
		t.Fatal("currentUpdateRun returned nil while installer is running")
	}
	if r.Phase != updateInstalling || r.Status != jobRunning || r.Version != targetVer || r.Source != "VPS 东京" {
		t.Fatalf("installing run = %+v", r)
	}
	var logTexts []string
	for _, l := range r.Logs {
		logTexts = append(logTexts, l.Text)
	}
	joined := strings.Join(logTexts, "\n")
	if len(r.Logs) < 2 || r.Logs[0].Text != "从 VPS 东京 下载" || !strings.Contains(joined, "使用中心预下载的发布包") {
		t.Fatalf("handoff logs lost during install:\n%s", joined)
	}

	if err := os.WriteFile(releaseFile, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-applyErr:
		if err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Apply to finish")
	}

	done := s.currentUpdateRun(time.Now())
	if done == nil || done.Phase != updateDone || done.Status != jobDone || done.Source != "VPS 东京" {
		t.Fatalf("done run = %+v", done)
	}
}

func TestCleanPrefetchKeepsCurrent(t *testing.T) {
	updateDir(t)
	for _, n := range []string{"weir-0.1.1-linux-amd64.tar.gz.part", "weir-0.1.2-linux-amd64.tar.gz", "weir-0.1.2-linux-amd64.tar.gz.part", "status.json"} {
		_ = os.WriteFile(filepath.Join(selfupdate.Dir, n), nil, 0o640)
	}
	selfupdate.CleanPrefetch("weir-0.1.2-linux-amd64.tar.gz")
	list, _ := os.ReadDir(selfupdate.Dir)
	if len(list) != 3 {
		t.Fatalf("left = %v", list)
	}
	selfupdate.CleanPrefetch("")
	if list, _ = os.ReadDir(selfupdate.Dir); len(list) != 1 {
		t.Fatalf("left = %v", list)
	}
}

// 内核自动设默认：唯一的版本才设；已有默认不改；有多个版本由管理员选。
func TestEnsureKernelDefault(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := context.Background()
	if s.ensureKernelDefault(ctx, "mihomo") {
		t.Fatal("no version should not set default")
	}
	if _, err := s.kernelCache().Put("mihomo", "1.19.27", "amd64", []byte("m")); err != nil {
		t.Fatal(err)
	}
	for _, a := range s.kernelArches(ctx, "mihomo") {
		if _, err := s.kernelCache().Put("mihomo", "1.19.27", a, []byte("m")); err != nil {
			t.Fatal(err)
		}
	}
	if !s.ensureKernelDefault(ctx, "mihomo") || s.explicitDefault(ctx, "mihomo") != "1.19.27" {
		t.Fatalf("default = %q", s.explicitDefault(ctx, "mihomo"))
	}
	if _, err := s.kernelCache().Put("mihomo", "1.20.0", "amd64", []byte("n")); err != nil {
		t.Fatal(err)
	}
	if s.ensureKernelDefault(ctx, "mihomo") || s.explicitDefault(ctx, "mihomo") != "1.19.27" {
		t.Fatal("existing default must stay")
	}
	// 有多个版本、没有默认：不替管理员选
	if _, err := s.kernelCache().Put("sing-box", "1.1.0", "amd64", []byte("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.kernelCache().Put("sing-box", "1.2.0", "amd64", []byte("b")); err != nil {
		t.Fatal(err)
	}
	if s.ensureKernelDefault(ctx, "sing-box") {
		t.Fatal("several versions must not auto default")
	}
	// 没有适用驱动：不设
	if _, err := s.kernelCache().Put("xray", "0.0.1", "amd64", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if s.ensureKernelDefault(ctx, "xray") {
		t.Fatal("no driver must not auto default")
	}
}

// 中转的两段进度：VPS 下载阶段经上报接口，传回阶段按收到的字节；上报只接受发起的那台 Gate，开始上传后的旧上报丢弃。
func TestRelayProgressBothStages(t *testing.T) {
	s, admin, g := setupGate(t)
	other := pairWithToken(t, admin, decode(t, admin.do("POST", "/api/v1/admin/gates/invite", map[string]string{"name": "JP"}, nil))["token"].(string))
	other.heartbeat("test")
	content := []byte(strings.Repeat("r", 1000))
	dest := filepath.Join(t.TempDir(), "asset.part")
	events := make(chan string, 64)
	rep := fetch.Reporter{
		Step:     func(step string) { events <- "step:" + step },
		Progress: func(done, total, speed int64) { events <- "p:" + itoa(int(done)) + "/" + itoa(int(total)) },
	}
	done := make(chan error, 1)
	go func() {
		done <- s.relayFetch(context.Background(), int(g.id), contractsAsset(content), dest, rep)
	}()
	a := g.nextAction("asset.fetch")
	id, _ := a.Payload["upload_id"].(string)
	path := "/api/v1/agent/uploads/" + id
	if code, _ := other.call("POST", path+"/progress", map[string]any{"done": 1, "total": 2}); code != 404 {
		t.Fatalf("other gate progress = %d", code)
	}
	if code, body := g.call("POST", path+"/progress", map[string]any{"done": 500, "total": 1000, "source": "gh-proxy.com"}); code != 200 {
		t.Fatalf("progress = %d %s", code, body)
	}
	// 持久中转按周期读取进度；上传阶段开始前先等下载阶段被消费者观察到。
	var got []string
	observed := false
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for !observed {
		select {
		case event := <-events:
			got = append(got, event)
			observed = event == "p:500/1000"
		case <-deadline.C:
			t.Fatal("download progress was not observed")
		}
	}
	if code, body := g.rawCall("PUT", path+"?offset=0", content); code != 200 {
		t.Fatalf("chunk = %d %s", code, body)
	}
	if code, _ := g.call("POST", path+"/progress", map[string]any{"done": 600, "total": 1000}); code != 200 {
		t.Fatalf("late progress = %d", code)
	}
	g.finish(a, true, "", map[string]any{"size": len(content)})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	close(events)
	for e := range events {
		got = append(got, e)
	}
	all := strings.Join(got, "|")
	for _, want := range []string{"VPS 下载中", "p:500/1000", "传回中心", "p:1000/1000"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in %s", want, all)
		}
	}
	if strings.Contains(all, "p:600/1000") {
		t.Fatalf("late progress not dropped: %s", all)
	}
}

func contractsAsset(content []byte) contracts.AssetFetch {
	s := sha256.Sum256(content)
	return contracts.AssetFetch{URLs: []string{"https://github.com/a/b/releases/download/v1/x"}, SHA256: hex.EncodeToString(s[:]), Size: int64(len(content)), MaxSize: 1 << 20}
}

// fakeGitHubThatFails：任何访问都记下来并失败。
func fakeGitHubThatFails(hit *bool) *ghrelease.Client {
	return &ghrelease.Client{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		*hit = true
		return nil, errors.New("unreachable")
	})}}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// 「下载并设为默认」：成功后设为默认（即使已有别的默认）；下载失败时默认不变。
func TestFetchWithSetDefault(t *testing.T) {
	s, admin, _ := setupGate(t)
	fakeReleases(t, s)
	ctx := context.Background()
	mustJSON(t, admin, "PUT", "/api/v1/admin/kernels/defaults", map[string]any{"xray": "26.3.27"}, 200)
	job := mustJSON(t, admin, "POST", "/api/v1/admin/kernels/xray/fetch", map[string]any{"version": "25.1.30", "set_default": true}, 202)["job"].(map[string]any)
	waitJob(t, admin, job["id"].(string))
	if got := s.explicitDefault(ctx, "xray"); got != "25.1.30" {
		t.Fatalf("default after fetch = %q", got)
	}
	// 没有这个版本：下载失败，默认不变，也不留下「成功后设默认」的标记
	job = mustJSON(t, admin, "POST", "/api/v1/admin/kernels/xray/fetch", map[string]any{"version": "9.9.9", "set_default": true}, 202)["job"].(map[string]any)
	waitJob(t, admin, job["id"].(string))
	if got := s.explicitDefault(ctx, "xray"); got != "25.1.30" {
		t.Fatalf("default after failure = %q", got)
	}
	if _, left := s.kernelDefaultAfter.Load("kernel:xray:9.9.9"); left {
		t.Fatal("pending default left behind")
	}
}

func writeHostOperationReceipt(t *testing.T, st selfupdate.Status) {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(selfupdate.Dir, "operation-"+st.ID+".json"), b, 0o640); err != nil {
		t.Fatal(err)
	}
}

func setupStaleRecoveryServer(t *testing.T) (*Server, *testClient) {
	t.Helper()
	oldVersion := buildinfo.Version
	oldDir := selfupdate.Dir
	oldBase := selfupdate.Base
	oldRoleFile := selfupdate.RoleFile
	t.Cleanup(func() {
		buildinfo.Version = oldVersion
		selfupdate.Dir = oldDir
		selfupdate.Base = oldBase
		selfupdate.RoleFile = oldRoleFile
	})

	root := t.TempDir()
	selfupdate.Dir = filepath.Join(root, "update")
	selfupdate.Base = filepath.Join(root, "opt")
	selfupdate.RoleFile = filepath.Join(root, "role")
	if err := os.MkdirAll(selfupdate.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevDir := filepath.Join(selfupdate.Base, "releases", "0.1.38")
	if err := os.MkdirAll(prevDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prevDir, "weir"), []byte("prev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("releases", "0.1.38"), filepath.Join(selfupdate.Base, "previous")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.WriteFile(selfupdate.RoleFile, []byte("standalone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildinfo.Version = "0.1.39"

	s, admin := newInstalledServer(t)
	s.layaHosting.load = func() (layahost.Deployment, error) {
		return layahost.Deployment{}, errors.New("not_prepared")
	}
	return s, admin
}

func assertStaleConsumers(t *testing.T, s *Server, admin *testClient, now time.Time, bootID string, started time.Time, wantErrSubstr string) {
	t.Helper()

	// 1. 过期的版本更新状态：currentUpdateRun 必须投影为 failed，且不阻塞 postSelfUpdate。
	writeRootStatus(t, selfupdate.Status{
		ID:       "web-stale-update-1",
		Action:   "update",
		From:     "0.1.39",
		Version:  "0.1.40",
		State:    "installing",
		BootID:   bootID,
		Started:  started,
		Progress: &fetch.Progress{Done: 1, Total: 2},
		Logs:     []string{},
	})
	run := s.currentUpdateRun(now)
	if run == nil || run.Phase != updateFailed || run.Status != jobFailed || run.Progress != nil || run.Finished == nil || !strings.Contains(run.Error, wantErrSubstr) {
		t.Fatalf("stale update currentUpdateRun = %+v, want failed containing %q", run, wantErrSubstr)
	}
	_ = selfupdate.ClearRequest("")
	mustJSON(t, admin, "POST", "/api/v1/admin/system/update", map[string]any{"action": "rollback"}, 202)
	_ = selfupdate.ClearRequest("")

	// 2. 过期的 prepare-laya：hosting/targets/operation 全部归一为 failed/非 deploying，且不阻塞 postSelfUpdate。
	layaOp := selfupdate.Status{
		ID:       "laya-stale-0001",
		Action:   "prepare-laya",
		State:    "installing",
		BootID:   bootID,
		Started:  started,
		Progress: &fetch.Progress{Done: 1, Total: 2},
		Logs:     []string{},
	}
	writeRootStatus(t, layaOp)
	writeHostOperationReceipt(t, layaOp)

	opBody := mustJSON(t, admin, "GET", "/api/v1/admin/center/operations/"+layaOp.ID, nil, 200)
	if opBody["state"] != "failed" || opBody["finished_at"] == nil || opBody["progress"] != nil || !strings.Contains(opBody["error"].(string), wantErrSubstr) {
		t.Fatalf("getHostOperation = %+v", opBody)
	}
	hosting := mustJSON(t, admin, "GET", "/api/v1/admin/defense/laya/hosting", nil, 200)
	prep, _ := hosting["preparation"].(map[string]any)
	if prep == nil || prep["state"] != "failed" || prep["finished_at"] == nil || !strings.Contains(prep["error"].(string), wantErrSubstr) {
		t.Fatalf("getLayaHosting preparation = %+v", hosting)
	}
	targetsResp := mustJSON(t, admin, "GET", "/api/v1/admin/defense/laya/targets", nil, 200)
	for _, raw := range targetsResp["targets"].([]any) {
		item := raw.(map[string]any)
		if item["id"] == "center" && item["status"] == "deploying" {
			t.Fatalf("stale prepare-laya still shows center target as deploying: %+v", item)
		}
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/system/update", map[string]any{"action": "rollback"}, 202)
	_ = selfupdate.ClearRequest("")

	// 3. 过期的 enable-local-gate：local-gate 与 operation 端点归一为 failed，且不阻塞 postSelfUpdate。
	gateOp := selfupdate.Status{
		ID:      "local-stale-0001",
		Action:  "enable-local-gate",
		State:   "installing",
		BootID:  bootID,
		Started: started,
		Logs:    []string{},
	}
	writeRootStatus(t, gateOp)
	writeHostOperationReceipt(t, gateOp)

	localGate := mustJSON(t, admin, "GET", "/api/v1/admin/center/local-gate", nil, 200)
	op, _ := localGate["operation"].(map[string]any)
	if op == nil || op["state"] != "failed" || op["finished_at"] == nil || !strings.Contains(op["error"].(string), wantErrSubstr) {
		t.Fatalf("getLocalGate operation = %+v", localGate)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/system/update", map[string]any{"action": "rollback"}, 202)
	_ = selfupdate.ClearRequest("")
}

// 覆盖 R1-03：自更新或宿主操作超过 OperationTimeout 或系统重启前中断时，中心全部消费面统一投影为 failed 并解除阻塞。
func TestUpdateAndHostOperationStaleRecovery(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		s, admin := setupStaleRecoveryServer(t)
		now := time.Now().UTC()
		assertStaleConsumers(t, s, admin, now, "", now.Add(-updateTimeout-time.Minute), "30 分钟")
	})

	t.Run("reboot_interrupted", func(t *testing.T) {
		rawBootID, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if err != nil || strings.TrimSpace(string(rawBootID)) == "" {
			t.Skip("requires Linux /proc/sys/kernel/random/boot_id")
		}
		s, admin := setupStaleRecoveryServer(t)
		now := time.Now().UTC()
		assertStaleConsumers(t, s, admin, now, "stale-boot-id-before-reboot", now.Add(-time.Minute), "系统重启前中断")
	})
}

// 覆盖 R1-01：stalled 请求按 RequestID 精准清理并替换为新请求；并发接手或已被新请求替换时绝不误删。
func TestUpdatePostClearsStalledByRequestIDWithoutTouchingNewerRequest(t *testing.T) {
	t.Run("clears_matching_stalled_request", func(t *testing.T) {
		s, admin := setupStaleRecoveryServer(t)
		stalledAt := time.Now().UTC().Add(-updatePickup - 10*time.Second)
		if err := selfupdate.WriteHandoff(selfupdate.Handoff{
			ID:      "web-stalled-old",
			Action:  "rollback",
			From:    "0.1.39",
			Version: "0.1.38",
			Started: stalledAt,
			At:      stalledAt,
		}); err != nil {
			t.Fatal(err)
		}
		if err := selfupdate.WriteRequest(selfupdate.Request{
			ID:      "web-stalled-old",
			Action:  "rollback",
			Version: "0.1.38",
		}); err != nil {
			t.Fatal(err)
		}
		r := s.currentUpdateRun(time.Now())
		if r == nil || !r.Stalled || r.RequestID != "web-stalled-old" {
			t.Fatalf("expected stalled run with RequestID=web-stalled-old, got %+v", r)
		}

		body := mustJSON(t, admin, "POST", "/api/v1/admin/system/update", map[string]any{"action": "rollback"}, 202)
		newID, _ := body["id"].(string)
		if newID == "" || newID == "web-stalled-old" {
			t.Fatalf("unexpected new request id = %q", newID)
		}
		raw, err := os.ReadFile(filepath.Join(selfupdate.Dir, "request.json"))
		if err != nil {
			t.Fatalf("read new request.json: %v", err)
		}
		var req selfupdate.Request
		if err := json.Unmarshal(raw, &req); err != nil || req.ID != newID || req.Action != "rollback" || req.Version != "0.1.38" {
			t.Fatalf("new request.json = %s, err=%v", raw, err)
		}
	})

	t.Run("concurrent_replacement_and_pickup_preserved", func(t *testing.T) {
		s, admin := setupStaleRecoveryServer(t)
		stalledAt := time.Now().UTC().Add(-updatePickup - 10*time.Second)
		if err := selfupdate.WriteHandoff(selfupdate.Handoff{
			ID:      "web-stalled-old",
			Action:  "rollback",
			From:    "0.1.39",
			Version: "0.1.38",
			Started: stalledAt,
			At:      stalledAt,
		}); err != nil {
			t.Fatal(err)
		}
		if err := selfupdate.WriteRequest(selfupdate.Request{
			ID:      "web-fresh-new",
			Action:  "rollback",
			Version: "0.1.38",
		}); err != nil {
			t.Fatal(err)
		}

		// 若此时请求已替换为 web-fresh-new，ClearRequest("web-stalled-old") 拒绝清理且完整保留新请求。
		if err := selfupdate.ClearRequest("web-stalled-old"); err == nil || !strings.Contains(err.Error(), "新的更新请求") {
			t.Fatalf("ClearRequest(old) err = %v, want newer-request rejection", err)
		}
		raw, err := os.ReadFile(filepath.Join(selfupdate.Dir, "request.json"))
		if err != nil {
			t.Fatal(err)
		}
		var req selfupdate.Request
		if err := json.Unmarshal(raw, &req); err != nil || req.ID != "web-fresh-new" {
			t.Fatalf("newer request.json was corrupted or deleted: %s", raw)
		}
		// 中心发起接口同样拒绝覆盖正在排队的新请求。
		mustJSON(t, admin, "POST", "/api/v1/admin/system/update", map[string]any{"action": "rollback"}, 409)
		if r := s.currentUpdateRun(time.Now()); r == nil || r.RequestID != "web-fresh-new" {
			t.Fatalf("currentUpdateRun lost fresh request: %+v", r)
		}

		// 模拟 apply 刚接手（request.json 已消费，status.json 进入 downloading）：ClearRequest(oldID) 拒绝误判为空闲。
		_ = os.Remove(filepath.Join(selfupdate.Dir, "request.json"))
		writeRootStatus(t, selfupdate.Status{
			ID:      "web-stalled-old",
			Action:  "update",
			From:    "0.1.39",
			Version: "0.1.40",
			State:   "downloading",
			Started: time.Now().UTC(),
			Logs:    []string{},
		})
		if err := selfupdate.ClearRequest("web-stalled-old"); err == nil || !strings.Contains(err.Error(), "已接手") {
			t.Fatalf("ClearRequest during active pickup err = %v, want pickup rejection", err)
		}
	})
}

// 覆盖 R1-02：postSelfUpdate 提交 rollback 时固定目标版本；若期间 previous 变更，Apply 必须拒绝切回。
func TestUpdatePostRollbackPinsPreviousVersion(t *testing.T) {
	ensureTestShell(t)
	oldWorkDir := selfupdate.WorkDir
	oldCenterCfg := selfupdate.CenterCfg
	t.Cleanup(func() {
		selfupdate.WorkDir = oldWorkDir
		selfupdate.CenterCfg = oldCenterCfg
	})

	s, admin := setupStaleRecoveryServer(t)
	_ = s
	root := filepath.Dir(selfupdate.Dir)
	selfupdate.WorkDir = filepath.Join(root, "work")
	selfupdate.CenterCfg = filepath.Join(root, "center.json")
	if err := os.WriteFile(selfupdate.CenterCfg, []byte(`{"listen":"127.0.0.1:19810"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ver := range []string{"0.1.38", "0.1.39"} {
		dir := filepath.Join(selfupdate.Base, "releases", ver)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "weir"), []byte("ver-"+ver), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "install.sh"), []byte(testInstallerScript), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	recordPath := filepath.Join(root, "installer-calls.log")
	t.Setenv("WEIR_TEST_SH_RECORD", recordPath)

	body := mustJSON(t, admin, "POST", "/api/v1/admin/system/update", map[string]any{"action": "rollback"}, 202)
	reqID, _ := body["id"].(string)
	raw, err := os.ReadFile(filepath.Join(selfupdate.Dir, "request.json"))
	if err != nil {
		t.Fatalf("read rollback request.json: %v", err)
	}
	var req selfupdate.Request
	if err := json.Unmarshal(raw, &req); err != nil || req.ID != reqID || req.Action != "rollback" || req.Version != "0.1.38" {
		t.Fatalf("rollback request.json = %s, err=%v", raw, err)
	}

	// 模拟提交到执行之间本机 previous 被切换为另一版本 0.1.39。
	prevLink := filepath.Join(selfupdate.Base, "previous")
	_ = os.Remove(prevLink)
	if err := os.Symlink(filepath.Join("releases", "0.1.39"), prevLink); err != nil {
		t.Fatal(err)
	}

	applyErr := selfupdate.Apply(t.Context())
	if applyErr == nil || !strings.Contains(applyErr.Error(), "不一致") {
		t.Fatalf("Apply err = %v, want pinned previous mismatch error", applyErr)
	}
	if calls, _ := os.ReadFile(recordPath); len(calls) != 0 {
		t.Fatalf("mismatched rollback still executed installer: %s", calls)
	}
	if st, ok := selfupdate.ReadStatus(); !ok || st.State != "failed" || !strings.Contains(st.Error, "不一致") {
		t.Fatalf("status = %+v, ok=%v", st, ok)
	}
}

package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/lockfile"
)

func pkg(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

type env struct {
	ran       [][]string
	dirs      []string
	body      []byte
	downloads int
	host      string
}

// setup 准备临时目录、假 GitHub 与记录安装参数的安装器。tamper 为真时下载内容与摘要不一致。
func setup(t *testing.T, roleName string, tamper bool) *env {
	return setupVersion(t, roleName, tamper, "0.1.14")
}
func setupVersion(t *testing.T, roleName string, tamper bool, version string) *env {
	root := t.TempDir()
	Dir, WorkDir, Base = filepath.Join(root, "update"), filepath.Join(root, "work"), filepath.Join(root, "opt")
	RoleFile, CenterCfg = filepath.Join(root, "role"), filepath.Join(root, "config.json")
	for _, d := range []string{Dir, Base} {
		_ = os.MkdirAll(d, 0o755)
	}
	if roleName != "" {
		_ = os.WriteFile(RoleFile, []byte(roleName+"\n"), 0o644)
	}
	_ = os.WriteFile(CenterCfg, []byte(`{"listen":"127.0.0.1:20000"}`), 0o600)
	name := PrefetchName(version, runtime.GOARCH)
	body := pkg(t, map[string]string{"weir": "new", "install.sh": "#!/bin/sh\n", "SHA256SUMS": "x", "VERSION": version + "\n"})
	sum := sha256.Sum256(body)
	e := &env{body: body}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/shusfun/weir/releases/tags/v" + version:
			assets := []map[string]any{}
			for _, assetName := range []string{PrefetchName(version, "amd64"), PrefetchName(version, "arm64"), "checksums.txt"} {
				assets = append(assets, map[string]any{"name": assetName, "browser_download_url": srv.URL + "/dl/" + assetName, "digest": "sha256:" + hex.EncodeToString(sum[:]), "state": "uploaded", "size": len(body)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + version, "assets": assets})
		case "/dl/" + name:
			e.downloads++
			if tamper {
				_, _ = w.Write(append([]byte("x"), body...))
				return
			}
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	e.host = u.Host
	GitHub = func() ghrelease.Client { return ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host} }
	runInstaller = func(_ context.Context, dir string, args []string, log func(string)) error {
		e.ran = append(e.ran, args)
		e.dirs = append(e.dirs, dir)
		b, _ := os.ReadFile(filepath.Join(dir, "weir"))
		log("installer saw weir=" + string(b))
		return nil
	}
	return e
}

func request(t *testing.T, r Request) {
	t.Helper()
	if err := WriteRequest(r); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateDownloadsVerifiesAndRunsInstaller(t *testing.T) {
	e := setup(t, "standalone", false)
	request(t, Request{ID: "req-00000001", Action: "update", Version: "0.1.14"})
	if err := Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.ran) != 1 || strings.Join(e.ran[0], " ") != "standalone 127.0.0.1:20000" {
		t.Fatalf("installer args: %v", e.ran)
	}
	st, ok := ReadStatus()
	if !ok || st.State != "done" || st.ID != "req-00000001" || !strings.Contains(strings.Join(st.Logs, "\n"), "installer saw weir=new") {
		t.Fatalf("status: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(Dir, "request.json")); err == nil {
		t.Fatal("request must be consumed")
	}
}

func TestDigestMismatchNeverInstalls(t *testing.T) {
	e := setup(t, "center", true)
	request(t, Request{ID: "req-00000002", Action: "update", Version: "0.1.14"})
	if err := Apply(context.Background()); err == nil {
		t.Fatal("tampered package must fail")
	}
	if len(e.ran) != 0 {
		t.Fatal("installer must not run")
	}
	if st, _ := ReadStatus(); st.State != "failed" || !strings.Contains(st.Error, "摘要") {
		t.Fatalf("status: %+v", st)
	}
}

func TestRejectsBadRequests(t *testing.T) {
	e := setup(t, "standalone", false)
	for _, r := range []Request{
		{ID: "req-00000003", Action: "update", Version: "0.1.0"},         // 改名前的版本
		{ID: "req-00000004", Action: "update", Version: "1.0.0; rm -rf"}, // 不是版本号
		{ID: "req-00000005", Action: "shell"},
		{ID: "x", Action: "rollback"},
	} {
		if err := WriteRequest(r); err == nil {
			t.Fatalf("WriteRequest accepted %+v", r)
		}
		// 中心被攻破时可能绕过 WriteRequest 直接写文件：root 一侧同样拒绝。
		b, _ := json.Marshal(r)
		_ = os.WriteFile(filepath.Join(Dir, "request.json"), b, 0o640)
		if err := Apply(context.Background()); err == nil {
			t.Fatalf("Apply accepted %+v", r)
		}
	}
	// 请求文件是符号链接：拒绝，不读取目标。
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte(`{"id":"req-00000006","action":"rollback"}`), 0o600)
	_ = os.Symlink(secret, filepath.Join(Dir, "request.json"))
	if err := Apply(context.Background()); err == nil {
		t.Fatal("symlinked request must be refused")
	}
	if len(e.ran) != 0 {
		t.Fatal("installer must not run for invalid requests")
	}
}

func TestFixedHostActionsAcceptNoCallerControlledArguments(t *testing.T) {
	r := Request{ID: "fixed-op-0001", Action: "enable-local-gate", TraceID: strings.Repeat("a", 32)}
	if err := r.Valid(); err != nil {
		t.Fatalf("enable-local-gate rejected: %v", err)
	}
	r.Version = "0.1.14"
	if err := r.Valid(); err == nil {
		t.Fatal("enable-local-gate accepted a version")
	}
	r.Version = ""
	r.Sources = []ghrelease.Source{{Kind: "direct"}}
	if err := r.Valid(); err == nil {
		t.Fatal("enable-local-gate accepted sources")
	}
	if err := (Request{ID: "fixed-op-0001", Action: "enable-local-gate", TraceID: "not-a-trace"}).Valid(); err == nil {
		t.Fatal("accepted malformed trace id")
	}
	if err := (Request{ID: "fixed-op-0001", Action: "prepare-laya"}).Valid(); err == nil {
		t.Fatal("removed prepare-laya action accepted")
	}
}

func TestApplyConsumesMalformedRequest(t *testing.T) {
	setup(t, "center", false)
	path := filepath.Join(Dir, "request.json")
	if err := os.WriteFile(path, []byte("{"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background()); err == nil {
		t.Fatal("malformed request must fail")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("malformed request was not consumed: %v", err)
	}
}

func TestPendingHostOperationSurvivesPageReload(t *testing.T) {
	setup(t, "center", false)
	previous := &writer{st: Status{ID: "previous-operation", Action: "enable-local-gate", State: "done"}}
	previous.finish()
	request := Request{ID: "pending-operation", Action: "enable-local-gate", TraceID: strings.Repeat("b", 32)}
	if err := WriteRequest(request); err != nil {
		t.Fatal(err)
	}
	state, ok := ReadStatus()
	if !ok || state.ID != request.ID || state.State != "queued" || state.TraceID != request.TraceID {
		t.Fatal(state, ok)
	}
	started := &writer{st: Status{ID: request.ID, Action: request.Action, State: "installing"}}
	started.log("started")
	if state, ok := ReadStatus(); !ok || state.State != "installing" {
		t.Fatal(state, ok)
	}
}

func TestOperationReceiptSurvivesNewStatus(t *testing.T) {
	setup(t, "center", false)
	first := &writer{st: Status{ID: "local-operation-0001", Action: "enable-local-gate", State: "installing"}}
	first.log("starting")
	if got, ok := ReadOperation(first.st.ID); !ok || got.State != "installing" {
		t.Fatalf("first operation receipt: %+v, %v", got, ok)
	}
	second := &writer{st: Status{ID: "second-operation-0001", Action: "rollback", State: "installing"}}
	second.log("starting")
	if got, ok := ReadOperation(first.st.ID); !ok || got.State != "installing" {
		t.Fatalf("receipt overwritten by later status: %+v, %v", got, ok)
	}
}

func TestGateOnlyMachineSelfUpdateKeepsGateRoleAndListenAddress(t *testing.T) {
	e := setup(t, "gate", false)
	request(t, Request{ID: "req-00000007", Action: "update", Version: "0.1.14"})
	if err := Apply(context.Background()); err != nil {
		t.Fatalf("gate role: err=%v ran=%v", err, e.ran)
	}
	if len(e.ran) != 1 || len(e.ran[0]) != 2 || e.ran[0][0] != "gate" || e.ran[0][1] != "127.0.0.1:20000" {
		t.Fatalf("gate installation args: %v", e.ran)
	}
}

func TestRollbackReinstallsPreviousRelease(t *testing.T) {
	e := setup(t, "standalone", false)
	if err := WriteRequest(Request{ID: "req-00000008", Action: "rollback"}); err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background()); err == nil {
		t.Fatal("no previous release: must fail")
	}
	prev := filepath.Join(Base, "releases", "0.1.13")
	_ = os.MkdirAll(prev, 0o755)
	_ = os.WriteFile(filepath.Join(prev, "weir"), []byte("old"), 0o755)
	_ = os.WriteFile(filepath.Join(prev, "install.sh"), []byte("#!/bin/sh\n"), 0o755)
	_ = os.Symlink("releases/0.1.13", filepath.Join(Base, "previous"))
	if Previous() != "0.1.13" {
		t.Fatalf("Previous() = %q", Previous())
	}
	request(t, Request{ID: "req-00000009", Action: "rollback"})
	if err := Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.ran) != 1 || e.dirs[0] == prev {
		t.Fatalf("rollback must reinstall from a copy, ran=%v dirs=%v", e.ran, e.dirs)
	}
	if st, _ := ReadStatus(); st.State != "done" || st.Version != "0.1.13" || !strings.Contains(strings.Join(st.Logs, "\n"), "weir=old") {
		t.Fatalf("status: %+v", st)
	}
}

// 中心预下载的文件按官方摘要校验后直接使用，不再下载；被替换过的文件丢弃，按来源顺序重新下载。
func TestPrefetchedPackageIsVerifiedBeforeUse(t *testing.T) {
	e := setup(t, "standalone", false)
	name := PrefetchName("0.1.14", runtime.GOARCH)
	_ = os.WriteFile(filepath.Join(Dir, name), e.body, 0o640)
	request(t, Request{ID: "req-00000010", Action: "update", Version: "0.1.14"})
	if err := Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, _ := ReadStatus()
	if e.downloads != 0 || len(e.ran) != 1 || !strings.Contains(strings.Join(st.Logs, "\n"), "预下载") {
		t.Fatalf("downloads=%d ran=%v logs=%v", e.downloads, e.ran, st.Logs)
	}
	if _, err := os.Stat(filepath.Join(Dir, name)); err == nil {
		t.Fatal("prefetched file must be removed")
	}

	e = setup(t, "standalone", false)
	_ = os.WriteFile(filepath.Join(Dir, name), append([]byte("evil"), e.body...), 0o640)
	request(t, Request{ID: "req-00000011", Action: "update", Version: "0.1.14"})
	if err := Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, _ = ReadStatus()
	if e.downloads != 1 || !strings.Contains(strings.Join(st.Logs, "\n"), "与官方摘要不一致") {
		t.Fatalf("downloads=%d logs=%v", e.downloads, st.Logs)
	}
}

// 请求里的来源顺序被采用；只接受直连与 https 镜像前缀，gate 来源与重复项拒绝。
func TestRequestSources(t *testing.T) {
	e := setup(t, "standalone", false)
	bad := []Request{
		{ID: "req-00000020", Action: "update", Version: "0.1.14", Sources: []ghrelease.Source{{Kind: "gate", GateID: 1}}},
		{ID: "req-00000021", Action: "update", Version: "0.1.14", Sources: []ghrelease.Source{{Kind: "mirror", Prefix: "http://x.test/"}}},
		{ID: "req-00000022", Action: "update", Version: "0.1.14", Sources: []ghrelease.Source{{Kind: "direct"}, {Kind: "direct"}}},
		{ID: "req-00000023", Action: "rollback", Sources: []ghrelease.Source{{Kind: "direct"}}},
	}
	for _, r := range bad {
		if err := r.Valid(); err == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	// 第一个镜像连不上，回到直连（假 GitHub）下载
	request(t, Request{ID: "req-00000024", Action: "update", Version: "0.1.14", Sources: []ghrelease.Source{{Kind: "mirror", Prefix: "https://127.0.0.1:1/"}, {Kind: "direct"}}})
	if err := Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, _ := ReadStatus()
	if logs := strings.Join(st.Logs, "\n"); e.downloads != 1 || !strings.Contains(logs, "127.0.0.1:1") || !strings.Contains(logs, "改用 "+e.host) {
		t.Fatalf("downloads=%d logs=%s", e.downloads, logs)
	}
}

func TestUpdateDirectlySkipsWithdrawnVersion(t *testing.T) {
	old := buildinfo.Version
	buildinfo.Version = "0.1.16"
	defer func() { buildinfo.Version = old }()
	e := setupVersion(t, "center", false, "0.1.18")
	request(t, Request{ID: "skip-version-18", Action: "update", Version: "0.1.18"})
	if err := Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(e.ran) != 1 || e.downloads != 1 {
		t.Fatalf("must install target exactly once: %+v", e)
	}
	st, _ := ReadStatus()
	if st.Version != "0.1.18" || st.State != "done" {
		t.Fatalf("status=%+v", st)
	}
}

func TestUpdateRejectsWithdrawnAssetsBeforeDownload(t *testing.T) {
	e := setupVersion(t, "center", false, "0.1.18")
	original := GitHub
	GitHub = func() ghrelease.Client {
		c := original()
		c.Query = func(context.Context, string, string, int, int) ([]ghrelease.Release, error) {
			return []ghrelease.Release{{Tag: "v0.1.18"}}, nil
		}
		return c
	}
	request(t, Request{ID: "withdrawn-v18", Action: "update", Version: "0.1.18"})
	if err := Apply(t.Context()); err == nil {
		t.Fatal("withdrawn release installed")
	}
	if len(e.ran) != 0 || e.downloads != 0 {
		t.Fatal("downloaded or installed withdrawn release")
	}
}

func TestApplyRemovesRequestBeforeInstalling(t *testing.T) {
	e := setup(t, "standalone", false)
	baseInstaller := runInstaller
	var checked bool
	runInstaller = func(ctx context.Context, dir string, args []string, log func(string)) error {
		checked = true
		if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("request.json still present during installer: %v", err)
		}
		st, ok := ReadStatus()
		if !ok || st.State != "installing" || st.ID != "req-apply-001" {
			t.Fatalf("status during installer = %+v, ok=%v", st, ok)
		}
		if op, ok := ReadOperation("req-apply-001"); !ok || op.State != "installing" {
			t.Fatalf("operation receipt during installer = %+v, ok=%v", op, ok)
		}
		return baseInstaller(ctx, dir, args, log)
	}
	request(t, Request{ID: "req-apply-001", Action: "update", Version: "0.1.14"})
	if err := Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !checked || len(e.ran) != 1 {
		t.Fatalf("installer hook was not exercised: checked=%v ran=%v", checked, e.ran)
	}
	if st, ok := ReadStatus(); !ok || st.State != "done" || st.ID != "req-apply-001" {
		t.Fatalf("final status = %+v, ok=%v", st, ok)
	}
}

func TestRunDirectUpdateAndRollback(t *testing.T) {
	t.Run("update", func(t *testing.T) {
		e := setup(t, "gate", false)
		if err := os.RemoveAll(Dir); err != nil {
			t.Fatal(err)
		}
		baseInstaller := runInstaller
		runInstaller = func(ctx context.Context, dir string, args []string, log func(string)) error {
			if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
				t.Fatalf("request.json created during RunDirect: %v", err)
			}
			if st, ok := ReadStatus(); !ok || st.State != "installing" {
				t.Fatalf("status during installer = %+v, ok=%v", st, ok)
			}
			return baseInstaller(ctx, dir, args, log)
		}
		var logs []string
		err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{
			OnLog: func(line string) { logs = append(logs, line) },
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(e.ran) != 1 {
			t.Fatalf("ran = %v", e.ran)
		}
		if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("RunDirect must not create request.json: %v", err)
		}
		st, ok := ReadStatus()
		if !ok || st.State != "done" || st.Action != "update" || st.Version != "0.1.14" || !strings.HasPrefix(st.ID, "cli-") {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
		if op, ok := ReadOperation(st.ID); !ok || op.State != "done" {
			t.Fatalf("operation receipt = %+v, ok=%v", op, ok)
		}
		joined := strings.Join(logs, "\n")
		for _, want := range []string{"开始固定操作 update", "读取 GitHub 发布 v0.1.14", "installer saw weir=new", "完成"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("OnLog missing %q in:\n%s", want, joined)
			}
		}
	})

	t.Run("rollback", func(t *testing.T) {
		e := setup(t, "standalone", false)
		prev := filepath.Join(Base, "releases", "0.1.13")
		_ = os.MkdirAll(prev, 0o755)
		_ = os.WriteFile(filepath.Join(prev, "weir"), []byte("old"), 0o755)
		_ = os.WriteFile(filepath.Join(prev, "install.sh"), []byte("#!/bin/sh\n"), 0o755)
		if err := os.Symlink("releases/0.1.13", filepath.Join(Base, "previous")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		var logs []string
		err := RunDirect(t.Context(), Request{Action: "rollback"}, DirectOptions{
			OnLog: func(line string) { logs = append(logs, line) },
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(e.ran) != 1 {
			t.Fatalf("ran = %v", e.ran)
		}
		if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("RunDirect rollback must not create request.json: %v", err)
		}
		st, ok := ReadStatus()
		if !ok || st.State != "done" || st.Action != "rollback" || st.Version != "0.1.13" || !strings.HasPrefix(st.ID, "cli-") {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
		joined := strings.Join(logs, "\n")
		for _, want := range []string{"开始固定操作 rollback", "切回本机保留的 v0.1.13", "installer saw weir=old", "完成"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("OnLog missing %q in:\n%s", want, joined)
			}
		}
	})

	t.Run("rejects_host_actions", func(t *testing.T) {
		setup(t, "center", false)
		if err := RunDirect(t.Context(), Request{Action: "enable-local-gate"}, DirectOptions{}); err == nil {
			t.Fatal("RunDirect accepted enable-local-gate")
		}
		if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("request.json created: %v", err)
		}
		if _, ok := ReadStatus(); ok {
			t.Fatal("status.json should not be written for rejected action")
		}
	})
}

func TestRunDirectAndApplyShareWorkLock(t *testing.T) {
	t.Run("lock_held_blocks_rundirect", func(t *testing.T) {
		e := setup(t, "standalone", false)
		unlock, err := lockfile.TryAcquire(WorkDir + ".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		err = RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{})
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("RunDirect err = %v, want ErrBusy", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("busy RunDirect ran installer/download: ran=%v downloads=%d", e.ran, e.downloads)
		}
		if _, ok := ReadStatus(); ok {
			t.Fatal("busy RunDirect overwrote status.json")
		}
		if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("busy RunDirect created request.json: %v", err)
		}
	})

	t.Run("rundirect_blocks_apply_and_preserves_request", func(t *testing.T) {
		setup(t, "standalone", false)
		baseInstaller := runInstaller
		var applyErr error
		runInstaller = func(ctx context.Context, dir string, args []string, log func(string)) error {
			// 模拟中心或并发进程恰好写入了 request.json；RunDirect 持锁期间 Apply 必须返回 ErrBusy 且不消费请求。
			raw, _ := json.Marshal(Request{ID: "req-busy-001", Action: "rollback"})
			if err := os.WriteFile(filepath.Join(Dir, "request.json"), raw, 0o640); err != nil {
				return err
			}
			applyErr = Apply(ctx)
			return baseInstaller(ctx, dir, args, log)
		}
		if err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{}); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(applyErr, ErrBusy) {
			t.Fatalf("concurrent Apply err = %v, want ErrBusy", applyErr)
		}
		if _, err := os.Stat(filepath.Join(Dir, "request.json")); err != nil {
			t.Fatalf("busy Apply consumed request.json: %v", err)
		}
	})
}

func TestRunDirectSameVersionReinstall(t *testing.T) {
	old := buildinfo.Version
	buildinfo.Version = "0.1.14"
	t.Cleanup(func() { buildinfo.Version = old })

	t.Run("disallowed_by_default", func(t *testing.T) {
		e := setup(t, "standalone", false)
		var logs []string
		err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{
			AllowSameVersion: false,
			OnLog:            func(line string) { logs = append(logs, line) },
		})
		if err == nil || !strings.Contains(err.Error(), "已经是这个版本") {
			t.Fatalf("err = %v, want same-version rejection", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("unexpected run: ran=%v downloads=%d", e.ran, e.downloads)
		}
		if st, ok := ReadStatus(); !ok || st.State != "failed" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
		if !strings.Contains(strings.Join(logs, "\n"), "已经是这个版本") {
			t.Fatalf("logs = %v", logs)
		}
	})

	t.Run("allowed_with_reinstall_option", func(t *testing.T) {
		e := setup(t, "standalone", false)
		var logs []string
		err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{
			AllowSameVersion: true,
			OnLog:            func(line string) { logs = append(logs, line) },
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(e.ran) != 1 || e.downloads != 1 {
			t.Fatalf("expected 1 run and 1 download, got ran=%v downloads=%d", e.ran, e.downloads)
		}
		if st, ok := ReadStatus(); !ok || st.State != "done" || st.From != "0.1.14" || st.Version != "0.1.14" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
		joined := strings.Join(logs, "\n")
		for _, want := range []string{"重新安装当前版本 v0.1.14", "读取 GitHub 发布 v0.1.14", "完成"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("logs missing %q in:\n%s", want, joined)
			}
		}
	})

	t.Run("apply_still_rejects_same_version", func(t *testing.T) {
		e := setup(t, "standalone", false)
		request(t, Request{ID: "req-same-ver", Action: "update", Version: "0.1.14"})
		err := Apply(t.Context())
		if err == nil || !strings.Contains(err.Error(), "已经是这个版本") {
			t.Fatalf("Apply err = %v, want same-version rejection", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("Apply ran same-version update: ran=%v downloads=%d", e.ran, e.downloads)
		}
	})
}

func TestPersistAndConsumeFailuresAbortBeforeExecute(t *testing.T) {
	t.Run("apply_aborts_when_status_unwritable", func(t *testing.T) {
		e := setup(t, "standalone", false)
		request(t, Request{ID: "req-persist-fail", Action: "update", Version: "0.1.14"})
		if err := os.MkdirAll(filepath.Join(Dir, "status.json", "keep"), 0o755); err != nil {
			t.Fatal(err)
		}
		err := Apply(t.Context())
		if err == nil || !strings.Contains(err.Error(), "写入更新状态失败") {
			t.Fatalf("Apply err = %v, want status persist error", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("Apply executed despite persist error: ran=%v downloads=%d", e.ran, e.downloads)
		}
		if _, err := os.Stat(filepath.Join(Dir, "request.json")); err != nil {
			t.Fatalf("request.json must remain when persist fails: %v", err)
		}
	})

	t.Run("rundirect_aborts_when_dir_is_file", func(t *testing.T) {
		e := setup(t, "standalone", false)
		_ = os.RemoveAll(Dir)
		if err := os.WriteFile(Dir, []byte("not-a-dir"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{})
		if err == nil || !strings.Contains(err.Error(), "写入更新状态失败") {
			t.Fatalf("RunDirect err = %v, want status write error", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("RunDirect executed despite Dir error: ran=%v downloads=%d", e.ran, e.downloads)
		}
	})

	t.Run("rundirect_aborts_when_status_unwritable", func(t *testing.T) {
		e := setup(t, "standalone", false)
		if err := os.MkdirAll(filepath.Join(Dir, "status.json", "keep"), 0o755); err != nil {
			t.Fatal(err)
		}
		err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{})
		if err == nil || !strings.Contains(err.Error(), "写入更新状态失败") {
			t.Fatalf("RunDirect err = %v, want status persist error", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("RunDirect executed despite persist error: ran=%v downloads=%d", e.ran, e.downloads)
		}
	})

	t.Run("apply_marks_failed_and_aborts_when_remove_request_fails", func(t *testing.T) {
		e := setup(t, "standalone", false)
		origRemove := removeRequestFile
		t.Cleanup(func() { removeRequestFile = origRemove })
		removeRequestFile = func(string) error { return errors.New("unlink denied") }

		request(t, Request{ID: "req-unlink-fail", Action: "update", Version: "0.1.14"})
		err := Apply(t.Context())
		if err == nil || !strings.Contains(err.Error(), "消费更新请求失败") {
			t.Fatalf("Apply err = %v, want request consume failure", err)
		}
		if len(e.ran) != 0 || e.downloads != 0 {
			t.Fatalf("Apply executed despite remove error: ran=%v downloads=%d", e.ran, e.downloads)
		}
		st, ok := ReadStatus()
		if !ok || st.State != "failed" || st.ID != "req-unlink-fail" || !strings.Contains(st.Error, "消费更新请求失败") {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
		if op, ok := ReadOperation("req-unlink-fail"); !ok || op.State != "failed" {
			t.Fatalf("operation receipt = %+v, ok=%v", op, ok)
		}
	})
}

func TestRunDirectRespectsPendingRequest(t *testing.T) {
	e := setup(t, "standalone", false)
	prev := filepath.Join(Base, "releases", "0.1.13")
	_ = os.MkdirAll(prev, 0o755)
	_ = os.WriteFile(filepath.Join(prev, "weir"), []byte("old"), 0o755)
	_ = os.WriteFile(filepath.Join(prev, "install.sh"), []byte("#!/bin/sh\n"), 0o755)
	if err := os.Symlink("releases/0.1.13", filepath.Join(Base, "previous")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	// 预先存在一条已完成状态与待执行的面板回滚请求。
	doneAt := time.Now().UTC().Add(-time.Minute)
	doneStatus, _ := json.Marshal(Status{ID: "prev-done-01", Action: "update", State: "done", Version: "0.1.14", Started: doneAt, Finished: &doneAt})
	if err := os.WriteFile(filepath.Join(Dir, "status.json"), doneStatus, 0o640); err != nil {
		t.Fatal(err)
	}
	request(t, Request{ID: "web-rb-0001", Action: "rollback"})

	err := RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{})
	if !errors.Is(err, ErrPendingRequest) {
		t.Fatalf("RunDirect err = %v, want ErrPendingRequest", err)
	}
	if len(e.ran) != 0 || e.downloads != 0 {
		t.Fatalf("RunDirect ran despite pending request: ran=%v downloads=%d", e.ran, e.downloads)
	}
	rawStatus, err := os.ReadFile(filepath.Join(Dir, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var diskStatus Status
	if err := json.Unmarshal(rawStatus, &diskStatus); err != nil || diskStatus.ID != "prev-done-01" {
		t.Fatalf("status.json modified by rejected RunDirect: %s (%v)", rawStatus, err)
	}
	if _, err := os.Stat(filepath.Join(Dir, "request.json")); err != nil {
		t.Fatalf("request.json damaged: %v", err)
	}

	// 随后 Apply 仍正常消费并执行既定的 rollback。
	if err := Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(e.ran) != 1 {
		t.Fatalf("Apply ran = %v", e.ran)
	}
	st, ok := ReadStatus()
	if !ok || st.State != "done" || st.ID != "web-rb-0001" || st.Action != "rollback" || st.Version != "0.1.13" {
		t.Fatalf("status after Apply = %+v, ok=%v", st, ok)
	}
}

func TestStaleStatusRecoveryForWriteRequest(t *testing.T) {
	origBootID := currentBootID
	t.Cleanup(func() { currentBootID = origBootID })

	t.Run("active_same_boot_not_timed_out_blocks_write_request", func(t *testing.T) {
		setup(t, "center", false)
		currentBootID = func() string { return "boot-aaa" }
		w := newWriter(Request{ID: "op-active-001", Action: "enable-local-gate"}, nil)
		w.st.Started = time.Now().UTC().Add(-5 * time.Minute)
		if err := w.persist(func(s *Status) {}); err != nil {
			t.Fatal(err)
		}
		st, ok := ReadStatus()
		if !ok || st.BootID != "boot-aaa" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
		now := time.Now().UTC()
		if st.RebootInterrupted() || st.Stale(now) || !st.Active(now) {
			t.Fatalf("expected active non-stale status, got reboot=%v stale=%v active=%v", st.RebootInterrupted(), st.Stale(now), st.Active(now))
		}
		if err := WriteRequest(Request{ID: "op-blocked-01", Action: "rollback"}); err == nil {
			t.Fatal("WriteRequest accepted while operation active")
		}
	})

	t.Run("reboot_interrupted_unblocks_write_request", func(t *testing.T) {
		setup(t, "center", false)
		currentBootID = func() string { return "boot-aaa" }
		w := newWriter(Request{ID: "op-reboot-001", Action: "enable-local-gate"}, nil)
		w.st.Started = time.Now().UTC().Add(-2 * time.Second)
		if err := w.persist(func(s *Status) {}); err != nil {
			t.Fatal(err)
		}
		currentBootID = func() string { return "boot-bbb" }
		st, ok := ReadStatus()
		if !ok {
			t.Fatal("missing status")
		}
		now := time.Now().UTC()
		if !st.RebootInterrupted() || !st.Stale(now) || st.Active(now) {
			t.Fatalf("expected reboot-interrupted stale status, got reboot=%v stale=%v active=%v", st.RebootInterrupted(), st.Stale(now), st.Active(now))
		}
		if got := st.StaleReason(); got != "更新或宿主操作在系统重启前中断，未完成" {
			t.Fatalf("StaleReason = %q", got)
		}
		if err := WriteRequest(Request{ID: "op-after-boot", Action: "rollback"}); err != nil {
			t.Fatalf("WriteRequest after reboot failed: %v", err)
		}
		queued, ok := ReadStatus()
		if !ok || queued.ID != "op-after-boot" || queued.State != "queued" {
			t.Fatalf("queued status = %+v, ok=%v", queued, ok)
		}
	})

	t.Run("timed_out_operation_unblocks_write_request", func(t *testing.T) {
		setup(t, "center", false)
		currentBootID = func() string { return "boot-aaa" }
		w := newWriter(Request{ID: "op-timeout-01", Action: "update", Version: "0.1.14"}, nil)
		w.st.Started = time.Now().UTC().Add(-OperationTimeout - time.Minute)
		if err := w.persist(func(s *Status) {}); err != nil {
			t.Fatal(err)
		}
		st, ok := ReadStatus()
		if !ok {
			t.Fatal("missing status")
		}
		now := time.Now().UTC()
		if st.RebootInterrupted() || !st.Stale(now) || st.Active(now) {
			t.Fatalf("expected timeout stale status, got reboot=%v stale=%v active=%v", st.RebootInterrupted(), st.Stale(now), st.Active(now))
		}
		if got := st.StaleReason(); got != "更新或宿主操作超过 30 分钟没有结束" {
			t.Fatalf("StaleReason = %q", got)
		}
		if err := WriteRequest(Request{ID: "op-after-time", Action: "rollback"}); err != nil {
			t.Fatalf("WriteRequest after timeout failed: %v", err)
		}
	})

	t.Run("queued_status_never_stale", func(t *testing.T) {
		currentBootID = func() string { return "boot-bbb" }
		st := Status{
			ID:      "op-queued-01",
			Action:  "rollback",
			State:   "queued",
			BootID:  "boot-aaa",
			Started: time.Now().UTC().Add(-2 * time.Hour),
		}
		now := time.Now().UTC()
		if st.RebootInterrupted() || st.Stale(now) || !st.Active(now) {
			t.Fatalf("queued status got reboot=%v stale=%v active=%v", st.RebootInterrupted(), st.Stale(now), st.Active(now))
		}
	})
}

func TestApplyAbortsWhenRemoveRequestReturnsNotExist(t *testing.T) {
	e := setup(t, "standalone", false)
	origRemove := removeRequestFile
	t.Cleanup(func() { removeRequestFile = origRemove })
	removeRequestFile = func(string) error { return os.ErrNotExist }

	request(t, Request{ID: "req-enoent-fail", Action: "update", Version: "0.1.14"})
	err := Apply(t.Context())
	if err == nil || !strings.Contains(err.Error(), "消费更新请求失败") {
		t.Fatalf("Apply err = %v, want consume failure", err)
	}
	if len(e.ran) != 0 || e.downloads != 0 {
		t.Fatalf("Apply executed despite ENOENT on remove: ran=%v downloads=%d", e.ran, e.downloads)
	}
	st, ok := ReadStatus()
	if !ok || st.State != "failed" || st.ID != "req-enoent-fail" || !strings.Contains(st.Error, "消费更新请求失败") {
		t.Fatalf("status = %+v, ok=%v", st, ok)
	}
}

func TestClearRequestSemantics(t *testing.T) {
	t.Run("missing_dir_and_matching_id", func(t *testing.T) {
		setup(t, "center", false)
		_ = os.RemoveAll(Dir)
		if err := ClearRequest("req-missing"); err != nil {
			t.Fatalf("missing Dir returned err: %v", err)
		}
		if err := os.MkdirAll(Dir, 0o750); err != nil {
			t.Fatal(err)
		}
		request(t, Request{ID: "req-clear-1", Action: "rollback"})
		if err := ClearRequest("req-clear-1"); err != nil {
			t.Fatalf("matching ClearRequest failed: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("request.json still exists: %v", err)
		}
	})

	t.Run("refuses_when_disk_has_newer_id", func(t *testing.T) {
		setup(t, "center", false)
		request(t, Request{ID: "req-new-002", Action: "rollback"})
		err := ClearRequest("req-old-001")
		if err == nil || !strings.Contains(err.Error(), "已有新的更新请求") {
			t.Fatalf("ClearRequest err = %v, want newer request rejection", err)
		}
		raw, rerr := os.ReadFile(filepath.Join(Dir, "request.json"))
		if rerr != nil {
			t.Fatal(rerr)
		}
		var disk Request
		if err := json.Unmarshal(raw, &disk); err != nil || disk.ID != "req-new-002" {
			t.Fatalf("request.json altered: %s (%v)", raw, err)
		}
	})

	t.Run("refuses_when_already_picked_up_and_active", func(t *testing.T) {
		origBootID := currentBootID
		t.Cleanup(func() { currentBootID = origBootID })
		currentBootID = func() string { return "boot-clear" }
		setup(t, "center", false)
		w := newWriter(Request{ID: "req-active-1", Action: "update", Version: "0.1.14"}, nil)
		if err := w.persist(func(*Status) {}); err != nil {
			t.Fatal(err)
		}
		err := ClearRequest("req-active-1")
		if err == nil || !strings.Contains(err.Error(), "已接手") {
			t.Fatalf("ClearRequest err = %v, want active pickup error", err)
		}
	})
}

func TestRunDirectWaitsForRequestLockAndRespectsConcurrentWriteRequest(t *testing.T) {
	e := setup(t, "standalone", false)
	prev := filepath.Join(Base, "releases", "0.1.13")
	_ = os.MkdirAll(prev, 0o755)
	_ = os.WriteFile(filepath.Join(prev, "weir"), []byte("old"), 0o755)
	_ = os.WriteFile(filepath.Join(prev, "install.sh"), []byte("#!/bin/sh\n"), 0o755)
	if err := os.Symlink("releases/0.1.13", filepath.Join(Base, "previous")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	// 模拟 WriteRequest 持有 Dir/request.lock 停留在活跃检查与写入 request.json 之间。
	unlockReq, err := acquireRequestLock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- RunDirect(t.Context(), Request{Action: "update", Version: "0.1.14"}, DirectOptions{})
	}()
	select {
	case err := <-done:
		unlockReq()
		t.Fatalf("RunDirect bypassed request.lock: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	raw, _ := json.Marshal(Request{ID: "web-rb-concurrent", Action: "rollback", Version: "0.1.13"})
	if err := os.WriteFile(filepath.Join(Dir, "request.json"), raw, 0o640); err != nil {
		unlockReq()
		t.Fatal(err)
	}
	unlockReq()

	err = <-done
	if !errors.Is(err, ErrPendingRequest) {
		t.Fatalf("RunDirect err = %v, want ErrPendingRequest", err)
	}
	if len(e.ran) != 0 || e.downloads != 0 || Previous() != "0.1.13" {
		t.Fatalf("RunDirect mutated state: ran=%v downloads=%d prev=%q", e.ran, e.downloads, Previous())
	}

	if err := Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(e.ran) != 1 {
		t.Fatalf("Apply ran = %v", e.ran)
	}
	st, ok := ReadStatus()
	if !ok || st.State != "done" || st.ID != "web-rb-concurrent" || st.Version != "0.1.13" {
		t.Fatalf("status after Apply = %+v, ok=%v", st, ok)
	}
}

func TestRollbackRejectsExpectedVersionMismatch(t *testing.T) {
	t.Run("validates_optional_rollback_version", func(t *testing.T) {
		for _, bad := range []Request{
			{ID: "req-rb-bad-1", Action: "rollback", Version: "0.1.0"},
			{ID: "req-rb-bad-2", Action: "rollback", Version: "../0.1.13"},
			{ID: "req-rb-bad-3", Action: "rollback", Sources: []ghrelease.Source{{Kind: ghrelease.SourceDirect}}},
		} {
			if err := bad.Valid(); err == nil {
				t.Fatalf("Valid() accepted %+v", bad)
			}
		}
		for _, good := range []Request{
			{ID: "req-rb-ok-01", Action: "rollback"},
			{ID: "req-rb-ok-02", Action: "rollback", Version: "0.1.13"},
		} {
			if err := good.Valid(); err != nil {
				t.Fatalf("Valid() rejected %+v: %v", good, err)
			}
		}
	})

	t.Run("apply_and_rundirect_reject_mismatch_but_allow_match", func(t *testing.T) {
		e := setup(t, "standalone", false)
		prev := filepath.Join(Base, "releases", "0.1.13")
		_ = os.MkdirAll(prev, 0o755)
		_ = os.WriteFile(filepath.Join(prev, "weir"), []byte("old"), 0o755)
		_ = os.WriteFile(filepath.Join(prev, "install.sh"), []byte("#!/bin/sh\n"), 0o755)
		if err := os.Symlink("releases/0.1.13", filepath.Join(Base, "previous")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		request(t, Request{ID: "req-rb-mismatch", Action: "rollback", Version: "0.1.12"})
		err := Apply(t.Context())
		if err == nil || !strings.Contains(err.Error(), "不一致") {
			t.Fatalf("Apply err = %v, want mismatch error", err)
		}
		if len(e.ran) != 0 {
			t.Fatalf("Apply ran installer on mismatch: %v", e.ran)
		}
		if st, ok := ReadStatus(); !ok || st.State != "failed" {
			t.Fatalf("status after Apply mismatch = %+v, ok=%v", st, ok)
		}

		err = RunDirect(t.Context(), Request{Action: "rollback", Version: "0.1.12"}, DirectOptions{})
		if err == nil || !strings.Contains(err.Error(), "不一致") {
			t.Fatalf("RunDirect err = %v, want mismatch error", err)
		}
		if len(e.ran) != 0 {
			t.Fatalf("RunDirect ran installer on mismatch: %v", e.ran)
		}
		if st, ok := ReadStatus(); !ok || st.State != "failed" {
			t.Fatalf("status after RunDirect mismatch = %+v, ok=%v", st, ok)
		}

		if err := RunDirect(t.Context(), Request{Action: "rollback", Version: "0.1.13"}, DirectOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(e.ran) != 1 {
			t.Fatalf("matching RunDirect ran = %v", e.ran)
		}
		if st, ok := ReadStatus(); !ok || st.State != "done" || st.Version != "0.1.13" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
	})
}

func TestWriterPersistOrderAndRollbackGuard(t *testing.T) {
	t.Run("operation_write_failure_leaves_status_untouched", func(t *testing.T) {
		origOp, origStatus := writeOperationFile, writeStatusFile
		t.Cleanup(func() { writeOperationFile, writeStatusFile = origOp, origStatus })

		e := setup(t, "standalone", false)
		statusCalled := false
		writeOperationFile = func(string, []byte) error { return errors.New("op disk full") }
		writeStatusFile = func(b []byte) error {
			statusCalled = true
			return origStatus(b)
		}

		err := RunDirect(t.Context(), Request{ID: "cli-op-fail-1", Action: "update", Version: "0.1.14"}, DirectOptions{})
		if err == nil || !strings.Contains(err.Error(), "op disk full") {
			t.Fatalf("RunDirect err = %v, want op disk full", err)
		}
		if statusCalled || len(e.ran) != 0 {
			t.Fatalf("statusCalled=%v ran=%v", statusCalled, e.ran)
		}
		if _, ok := ReadStatus(); ok {
			t.Fatal("status.json must not exist after operation write failure")
		}
		if err := WriteRequest(Request{ID: "req-after-opfail", Action: "rollback"}); err != nil {
			t.Fatalf("WriteRequest blocked after operation write failure: %v", err)
		}

		err = Apply(t.Context())
		if err == nil || !strings.Contains(err.Error(), "op disk full") {
			t.Fatalf("Apply err = %v, want op disk full", err)
		}
		if statusCalled || len(e.ran) != 0 {
			t.Fatalf("Apply statusCalled=%v ran=%v", statusCalled, e.ran)
		}
		if st, ok := ReadStatus(); !ok || st.State != "queued" || st.ID != "req-after-opfail" {
			t.Fatalf("status after Apply op failure = %+v, ok=%v", st, ok)
		}
	})

	t.Run("status_write_failure_marks_receipt_failed", func(t *testing.T) {
		origOp, origStatus := writeOperationFile, writeStatusFile
		t.Cleanup(func() { writeOperationFile, writeStatusFile = origOp, origStatus })

		e := setup(t, "standalone", false)
		writeStatusFile = func([]byte) error { return errors.New("status disk full") }

		err := RunDirect(t.Context(), Request{ID: "cli-stat-fail", Action: "update", Version: "0.1.14"}, DirectOptions{})
		if err == nil || !strings.Contains(err.Error(), "status disk full") {
			t.Fatalf("RunDirect err = %v, want status disk full", err)
		}
		if len(e.ran) != 0 {
			t.Fatalf("RunDirect ran installer: %v", e.ran)
		}
		if _, err := os.Stat(filepath.Join(Dir, "status.json")); !os.IsNotExist(err) {
			t.Fatalf("status.json must not be left behind: %v", err)
		}
		op, ok := ReadOperation("cli-stat-fail")
		if !ok || op.State != "failed" || !strings.Contains(op.Error, "status disk full") || op.Finished == nil {
			t.Fatalf("operation receipt = %+v, ok=%v", op, ok)
		}
	})
}

func TestRequestLockPermissionsAndSymlinkProtection(t *testing.T) {
	t.Run("symlink_refused_without_touching_target", func(t *testing.T) {
		setup(t, "center", false)
		target := filepath.Join(t.TempDir(), "secret-target")
		if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
			t.Fatal(err)
		}
		lockPath := filepath.Join(Dir, "request.lock")
		if err := os.Symlink(target, lockPath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		unlock, err := acquireRequestLock(t.Context())
		if unlock != nil {
			unlock()
		}
		if err == nil {
			t.Fatal("acquireRequestLock accepted symlink")
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != "untouched" {
			t.Fatalf("symlink target mutated: %q (%v)", got, err)
		}
	})

	t.Run("lock_file_regular_and_group_rw_on_unix", func(t *testing.T) {
		setup(t, "center", false)
		lockPath := filepath.Join(Dir, "request.lock")
		if runtime.GOOS != "windows" {
			if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		unlock, err := acquireRequestLock(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		fi, err := os.Lstat(lockPath)
		if err != nil || !fi.Mode().IsRegular() {
			t.Fatalf("request.lock stat = %v, err=%v", fi, err)
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o660 {
			t.Fatalf("request.lock perm = %#o, want 0660", fi.Mode().Perm())
		}
	})

	t.Run("acquire_request_lock_times_out_when_busy", func(t *testing.T) {
		setup(t, "center", false)
		origTimeout, origRetry := requestLockTimeout, requestLockRetry
		t.Cleanup(func() { requestLockTimeout, requestLockRetry = origTimeout, origRetry })
		requestLockTimeout = 40 * time.Millisecond
		requestLockRetry = 10 * time.Millisecond

		unlock, err := tryAcquireRequestLock(filepath.Join(Dir, "request.lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if _, err := acquireRequestLock(t.Context()); !errors.Is(err, ErrBusy) {
			t.Fatalf("acquireRequestLock err = %v, want ErrBusy", err)
		}
	})
}

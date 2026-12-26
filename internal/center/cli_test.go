package center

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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/lockfile"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func scriptedSecrets(values ...string) func(string) (string, error) {
	return func(string) (string, error) {
		if len(values) == 0 {
			return "", errors.New("no more input")
		}
		v := values[0]
		values = values[1:]
		return v, nil
	}
}

func TestSetupCLISQLiteThenResetPassword(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	db := filepath.Join(dir, "weir.db")
	// 监听（默认）→ 存储 1 → SQLite 路径 → 邮箱 → 确认
	input := strings.Join([]string{"", "1", db, "Ops@Example.test", "y"}, "\n") + "\n"
	var out bytes.Buffer
	if err := RunSetupCLI(path, strings.NewReader(input), &out, scriptedSecrets("weak", "Passw0rd", "Passw0rd")); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "密码不符合要求") {
		t.Fatalf("weak password must be re-prompted:\n%s", out.String())
	}
	cfg, err := LoadConfig(path)
	if err != nil || !cfg.Installed || cfg.Store.Driver != store.DriverSQLite || cfg.Store.SQLitePath != db {
		t.Fatalf("config = %+v %v", cfg, err)
	}
	if err = RunSetupCLI(path, strings.NewReader(input), &out, scriptedSecrets()); err == nil {
		t.Fatal("second setup must be refused")
	}
	ctx := context.Background()
	if err = ResetAdminPassword(ctx, cfg, "ops@example.test", "weak"); err == nil {
		t.Fatal("weak reset password accepted")
	}
	if err = ResetAdminPassword(ctx, cfg, "nobody@example.test", "N3wPassword"); err == nil {
		t.Fatal("unknown admin accepted")
	}
	if err = ResetAdminPassword(ctx, cfg, "ops@example.test", "N3wPassword"); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, cfg.Store)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	admin, err := st.Ent.User.Query().Where(user.EmailEQ("ops@example.test")).Only(ctx)
	if err != nil || admin.Role != user.RoleAdmin {
		t.Fatalf("admin = %+v %v", admin, err)
	}
}

func TestSetupCLICancelWritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	input := strings.Join([]string{"", "1", filepath.Join(dir, "weir.db"), "ops@example.test", "n"}, "\n") + "\n"
	var out bytes.Buffer
	if err := RunSetupCLI(path, strings.NewReader(input), &out, scriptedSecrets("Passw0rd", "Passw0rd")); err == nil {
		t.Fatal("cancel must return an error")
	}
	if cfg, _ := LoadConfig(path); cfg.Installed {
		t.Fatal("cancelled setup must not install")
	}
}

func requirePOSIXShell(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err == nil {
		return
	}
	if runtime.GOOS == "windows" {
		gitBin := `C:\Program Files\Git\bin`
		if _, err := os.Stat(filepath.Join(gitBin, "sh.exe")); err == nil {
			t.Setenv("PATH", gitBin+string(os.PathListSeparator)+os.Getenv("PATH"))
			return
		}
	}
	t.Skip("POSIX sh is not available")
}

// 菜单的卸载只调用本机安装脚本：清单来自 uninstall-plan，取消或空白不调用，明确选 1/2 传 uninstall --keep-data / uninstall --purge，卸载后菜单退出。
func TestOperatorMenuUninstallDelegatesToInstaller(t *testing.T) {
	requirePOSIXShell(t)
	dir := t.TempDir()
	record := filepath.ToSlash(filepath.Join(dir, "args"))
	script := filepath.Join(dir, "install.sh")
	body := `#!/bin/sh
if [ "$1" = "uninstall-plan" ]; then
  cat <<'EOF'
role=center
program=/opt/sentinel-center-bin
services=weir-sentinel-center.service
config=/etc/sentinel-center-cfg
data=/var/lib/sentinel-center-data
kernels=/var/lib/sentinel-center-kernels
logs=weir-sentinel-center
EOF
  exit 0
fi
echo "$@" > '` + record + `'
if [ "$1" = "uninstall" ] && [ "$2" = "--keep-data" ]; then
  echo "Removed program and services. Kept configuration, data and downloaded kernel cache: /sentinel/center-kept."
fi
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "center.json")
	for _, tc := range []struct{ input, want, wantOut string }{
		{"8\n0\n0\n", "", "/opt/sentinel-center-bin"},
		{"8\n\n1\n", "uninstall --keep-data", "/sentinel/center-kept"},
		{"8\n2\n", "uninstall --purge", "weir-sentinel-center.service"},
	} {
		os.Remove(record)
		var out bytes.Buffer
		if err := runOperatorMenuWith(path, strings.NewReader(tc.input), &out, operatorMenuOptions{installer: script}); err != nil {
			t.Fatalf("%q: %v", tc.input, err)
		}
		got, _ := os.ReadFile(record)
		if strings.TrimSpace(string(got)) != tc.want {
			t.Fatalf("%q: installer args = %q, want %q\n%s", tc.input, got, tc.want, out.String())
		}
		for _, token := range []string{"/opt/sentinel-center-bin", "weir-sentinel-center.service", "/etc/sentinel-center-cfg", "/var/lib/sentinel-center-data", "/var/lib/sentinel-center-kernels", "journalctl -u weir-sentinel-center", tc.wantOut} {
			if !strings.Contains(out.String(), token) {
				t.Fatalf("%q: output missing %q:\n%s", tc.input, token, out.String())
			}
		}
		for _, oldPath := range []string{"/usr/local/bin/weir", "/etc/weir/center", "weir-center.service"} {
			if strings.Contains(out.String(), oldPath) {
				t.Fatalf("%q: output must not hardcode %q:\n%s", tc.input, oldPath, out.String())
			}
		}
	}

	failScript := filepath.Join(dir, "fail-install.sh")
	if err := os.WriteFile(failScript, []byte("#!/bin/sh\necho 'plan boom' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var failOut bytes.Buffer
	if err := runOperatorMenuWith(path, strings.NewReader("8\n0\n"), &failOut, operatorMenuOptions{installer: failScript}); err != nil {
		t.Fatalf("failed plan should report and stay in menu: %v", err)
	}
	if !strings.Contains(failOut.String(), "读取卸载清单失败") || !strings.Contains(failOut.String(), "plan boom") {
		t.Fatalf("expected plan failure details, got:\n%s", failOut.String())
	}

	missing := filepath.Join(dir, "missing.sh")
	var out bytes.Buffer
	if err := runOperatorMenuWith(path, strings.NewReader("8\n0\n"), &out, operatorMenuOptions{installer: missing}); err != nil || !strings.Contains(out.String(), "找不到安装脚本") {
		t.Fatalf("missing installer: %v\n%s", err, out.String())
	}
}

func TestGateMenuUninstallUsesPlanFromInstaller(t *testing.T) {
	requirePOSIXShell(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "install.sh")
	body := `#!/bin/sh
if [ "$1" = "uninstall-plan" ]; then
  cat <<'EOF'
role=gate
program=/opt/sentinel-gate-bin
services=weir-sentinel-gate.service
config=/etc/sentinel-gate-cfg
data=/var/lib/sentinel-gate-data
kernels=/opt/sentinel-gate-kernels
logs=weir-sentinel-gate
EOF
  exit 0
fi
exit 0
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runGateMenuWith(strings.NewReader("8\n0\n0\n"), &out, operatorMenuOptions{
		installer:      script,
		gateConfigPath: filepath.Join(dir, "missing-agent.json"),
	}); err != nil {
		t.Fatalf("runGateMenuWith: %v", err)
	}
	for _, want := range []string{"/opt/sentinel-gate-bin", "weir-sentinel-gate.service", "/etc/sentinel-gate-cfg", "/var/lib/sentinel-gate-data", "/opt/sentinel-gate-kernels", "journalctl -u weir-sentinel-gate"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("gate menu uninstall missing %q:\n%s", want, out.String())
		}
	}
	for _, forbid := range []string{"weir-center.service", "weir-dsh.service", "/var/lib/weir/center", "外部 PostgreSQL"} {
		if strings.Contains(out.String(), forbid) {
			t.Fatalf("gate menu uninstall must not contain %q:\n%s", forbid, out.String())
		}
	}
}

func TestRunGateMenuOmitsCenterCommands(t *testing.T) {
	var out bytes.Buffer
	if err := runGateMenuWith(strings.NewReader("0\n"), &out, operatorMenuOptions{gateConfigPath: filepath.Join(t.TempDir(), "missing-agent.json")}); err != nil {
		t.Fatalf("runGateMenuWith: %v", err)
	}
	got := out.String()
	for _, want := range []string{"Weir Gate", "服务状态", "查看日志", "重连中心", "更新 / 切回版本", "卸载"} {
		if !strings.Contains(got, want) {
			t.Fatalf("gate menu missing %q:\n%s", want, got)
		}
	}
	for _, forbid := range []string{"终端初始化", "初始化凭证", "重设管理员密码", "weir-center", "weir-dsh", "Weir 中心"} {
		if strings.Contains(got, forbid) {
			t.Fatalf("gate menu must not contain center item %q:\n%s", forbid, got)
		}
	}
}

// 菜单 6 / --token：没过期的凭证照旧返回（不打断进行中的向导），过期或丢失时换新，旧的失效。
func TestCurrentSetupTokenRotatesOnlyWhenExpired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "center.json")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	// 不能用默认端口：本机可能正跑着开发中心，轮换时会去确认它是否接受新凭证。
	cfg.Listen = "127.0.0.1:1"
	first, err := Initialize(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	got, left, rotated, err := CurrentSetupToken(path, cfg)
	if err != nil || got != first || rotated || left <= 29*time.Minute {
		t.Fatalf("fresh token: %q %v %v %v", got, left, rotated, err)
	}

	cfg.SetupExpires = time.Now().Add(-time.Minute)
	if err = saveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	second, left, rotated, err := CurrentSetupToken(path, cfg)
	if err != nil || second == first || !rotated || left != 30*time.Minute {
		t.Fatalf("expired token: %q %v %v %v", second, left, rotated, err)
	}
	if cred, _ := readSetupCredential(path); cred.Hash != digest(second) || !cred.Expires.After(time.Now().Add(29*time.Minute)) {
		t.Fatalf("rotated credential not saved: %+v", cred)
	}

	os.Remove(setupTokenPath(path))
	third, _, rotated, err := CurrentSetupToken(path, cfg)
	if err != nil || third == second || !rotated {
		t.Fatalf("missing token file: %q %v %v", third, rotated, err)
	}

	var out bytes.Buffer
	if err = RunOperatorMenu(path, strings.NewReader("6\n0\n"), &out); err != nil || !strings.Contains(out.String(), "还有 30 分钟有效") || !strings.Contains(out.String(), "\n"+third+"\n") {
		t.Fatalf("menu 6: %v\n%s", err, out.String())
	}

	cfg.Installed = true
	if _, _, _, err = CurrentSetupToken(path, cfg); err == nil {
		t.Fatal("installed center must not issue a token")
	}
}

func ensureTestShell(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err == nil {
		return
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "sh.go")
	code := `package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	if p := os.Getenv("WEIR_TEST_SH_RECORD"); p != "" {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			_, _ = fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
			_ = f.Close()
		}
	}
	if p := os.Getenv("WEIR_TEST_STARTED"); p != "" {
		_ = os.WriteFile(p, []byte("1"), 0o600)
	}
	if p := os.Getenv("WEIR_TEST_RELEASE"); p != "" {
		for {
			if _, err := os.Stat(p); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	fmt.Println("installer ok")
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "sh")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	out, err := exec.Command("go", "build", "-o", exe, src).CombinedOutput()
	if err != nil {
		t.Fatalf("build test sh stub: %v\n%s", err, out)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

const testInstallerScript = `#!/bin/sh
if [ -n "${WEIR_TEST_SH_RECORD:-}" ]; then
  printf '%s %s\n' "$0" "$*" >> "$WEIR_TEST_SH_RECORD"
fi
if [ -n "${WEIR_TEST_STARTED:-}" ]; then
  : > "$WEIR_TEST_STARTED"
fi
if [ -n "${WEIR_TEST_RELEASE:-}" ]; then
  while [ ! -f "$WEIR_TEST_RELEASE" ]; do
    sleep 0.02
  done
fi
echo "installer ok"
`

func buildTestReleaseTarball(t *testing.T, version string) []byte {
	t.Helper()
	files := map[string]string{
		"weir":       "weir-" + version,
		"install.sh": testInstallerScript,
		"SHA256SUMS": "placeholder\n",
		"VERSION":    version + "\n",
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testReleasePayload(srvURL, version string, body []byte) map[string]any {
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	var assets []map[string]any
	for _, assetName := range []string{
		selfupdate.PrefetchName(version, "amd64"),
		selfupdate.PrefetchName(version, "arm64"),
		"checksums.txt",
	} {
		assets = append(assets, map[string]any{
			"name":                 assetName,
			"browser_download_url": srvURL + "/dl/" + version + "/" + assetName,
			"digest":               digest,
			"state":                "uploaded",
			"size":                 len(body),
		})
	}
	return map[string]any{
		"tag_name":     "v" + version,
		"name":         "v" + version,
		"published_at": time.Now().UTC().Format(time.RFC3339),
		"body":         "release " + version,
		"html_url":     srvURL + "/releases/tag/v" + version,
		"assets":       assets,
	}
}

type menuUpdateEnv struct {
	root       string
	cfgPath    string
	recordPath string
}

func setupMenuUpdateEnv(t *testing.T, roleName, currentVersion string, releases map[string][]byte, latestVer string, failGitHub bool) *menuUpdateEnv {
	t.Helper()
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
	if roleName != "" {
		if err := os.WriteFile(selfupdate.RoleFile, []byte(roleName+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(selfupdate.CenterCfg, []byte(`{"listen":"127.0.0.1:19810"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	buildinfo.Version = currentVersion

	recordPath := filepath.Join(root, "installer-calls.log")
	t.Setenv("WEIR_TEST_SH_RECORD", recordPath)

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failGitHub {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		switch {
		case r.URL.Path == "/repos/shusfun/weir/releases":
			var list []map[string]any
			for ver, body := range releases {
				list = append(list, testReleasePayload(srv.URL, ver, body))
			}
			_ = json.NewEncoder(w).Encode(list)
		case r.URL.Path == "/repos/shusfun/weir/releases/latest":
			body, ok := releases[latestVer]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(testReleasePayload(srv.URL, latestVer, body))
		case strings.HasPrefix(r.URL.Path, "/repos/shusfun/weir/releases/tags/v"):
			ver := strings.TrimPrefix(r.URL.Path, "/repos/shusfun/weir/releases/tags/v")
			body, ok := releases[ver]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(testReleasePayload(srv.URL, ver, body))
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/dl/"), "/")
			if len(parts) != 2 {
				http.NotFound(w, r)
				return
			}
			body, ok := releases[parts[0]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			http.ServeContent(w, r, parts[1], time.Time{}, bytes.NewReader(body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	selfupdate.GitHub = func() ghrelease.Client {
		return ghrelease.Client{HTTP: srv.Client(), API: srv.URL, Host: u.Host}
	}

	return &menuUpdateEnv{root: root, cfgPath: selfupdate.CenterCfg, recordPath: recordPath}
}

func (e *menuUpdateEnv) installPrevious(t *testing.T, prev string) {
	t.Helper()
	prevDir := filepath.Join(selfupdate.Base, "releases", prev)
	if err := os.MkdirAll(prevDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prevDir, "weir"), []byte("prev-"+prev), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prevDir, "install.sh"), []byte(testInstallerScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("releases", prev), filepath.Join(selfupdate.Base, "previous")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func (e *menuUpdateEnv) installerCalls() string {
	b, _ := os.ReadFile(e.recordPath)
	return strings.TrimSpace(string(b))
}

func TestOperatorMenuSelfUpdate(t *testing.T) {
	t.Run("non_root_rejected", func(t *testing.T) {
		e := setupMenuUpdateEnv(t, "standalone", "0.1.39", nil, "", false)
		var out bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n0\n"), &out, operatorMenuOptions{isRoot: func() bool { return false }}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "需要 root 权限") {
			t.Fatalf("expected non-root rejection, got:\n%s", out.String())
		}
		if e.installerCalls() != "" {
			t.Fatalf("unexpected installer call: %s", e.installerCalls())
		}
	})

	t.Run("non_script_role_rejected", func(t *testing.T) {
		for _, role := range []string{"", "gate", "manual"} {
			e := setupMenuUpdateEnv(t, role, "0.1.39", nil, "", false)
			var out bytes.Buffer
			if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n0\n"), &out, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "不是用对应角色的安装脚本装的") {
				t.Fatalf("role %q: expected rejection, got:\n%s", role, out.String())
			}
		}
	})

	t.Run("github_unreachable_allows_rollback", func(t *testing.T) {
		e := setupMenuUpdateEnv(t, "standalone", "0.1.39", nil, "", true)
		e.installPrevious(t, "0.1.38")
		var out bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n3\ny\n"), &out, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"读取最新版本失败", "最新有效正式版：未知", "3) 切回本机上一版本 v0.1.38", "更新已完成，服务已重启"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		if calls := e.installerCalls(); !strings.Contains(calls, "standalone 127.0.0.1:19810") {
			t.Fatalf("installer calls = %q", calls)
		}
		if _, err := os.Lstat(filepath.Join(selfupdate.Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("request.json should not be created: %v", err)
		}
		if st, ok := selfupdate.ReadStatus(); !ok || st.Action != "rollback" || st.Version != "0.1.38" || st.State != "done" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
	})

	t.Run("option_1_upgrades_latest_and_exits_menu", func(t *testing.T) {
		releases := map[string][]byte{"0.1.40": buildTestReleaseTarball(t, "0.1.40")}
		e := setupMenuUpdateEnv(t, "standalone", "0.1.39", releases, "0.1.40", false)
		var out bytes.Buffer
		// 不提供额外 "0\n"：成功后必须自动退出旧进程菜单而不报错。
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n1\ny\n"), &out, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"9) 更新 / 切回版本", "1) 升级到最新正式版 v0.1.40", "更新已完成，服务已重启"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		if calls := e.installerCalls(); !strings.Contains(calls, "standalone 127.0.0.1:19810") {
			t.Fatalf("installer calls = %q", calls)
		}
		if _, err := os.Lstat(filepath.Join(selfupdate.Dir, "request.json")); !os.IsNotExist(err) {
			t.Fatalf("request.json should not be created: %v", err)
		}
		if st, ok := selfupdate.ReadStatus(); !ok || st.Action != "update" || st.From != "0.1.39" || st.Version != "0.1.40" || st.State != "done" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
	})

	t.Run("option_1_same_version_reinstall", func(t *testing.T) {
		releases := map[string][]byte{"0.1.40": buildTestReleaseTarball(t, "0.1.40")}
		e := setupMenuUpdateEnv(t, "center", "0.1.40", releases, "0.1.40", false)
		var out bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n1\ny\n"), &out, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"1) 重新安装当前版本 v0.1.40（修复服务）", "重新安装当前版本 v0.1.40", "更新已完成，服务已重启"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		if calls := e.installerCalls(); !strings.Contains(calls, "center 127.0.0.1:19810") {
			t.Fatalf("installer calls = %q", calls)
		}
		if st, ok := selfupdate.ReadStatus(); !ok || st.Action != "update" || st.From != "0.1.40" || st.Version != "0.1.40" || st.State != "done" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
	})

	t.Run("option_2_manual_version_valid_and_invalid", func(t *testing.T) {
		releases := map[string][]byte{"0.1.40": buildTestReleaseTarball(t, "0.1.40")}
		e := setupMenuUpdateEnv(t, "standalone", "0.1.39", releases, "0.1.40", false)

		var outBad bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n2\nabc\n0\n"), &outBad, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(outBad.String(), "版本号无效") || e.installerCalls() != "" {
			t.Fatalf("invalid manual version unexpected result:\ncalls=%q\n%s", e.installerCalls(), outBad.String())
		}

		var outOK bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n2\nv0.1.40\ny\n"), &outOK, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(outOK.String(), "更新已完成，服务已重启") {
			t.Fatalf("manual v0.1.40 did not succeed:\n%s", outOK.String())
		}
		if st, ok := selfupdate.ReadStatus(); !ok || st.Version != "0.1.40" || st.State != "done" {
			t.Fatalf("status = %+v, ok=%v", st, ok)
		}
	})

	t.Run("option_3_without_previous", func(t *testing.T) {
		releases := map[string][]byte{"0.1.40": buildTestReleaseTarball(t, "0.1.40")}
		e := setupMenuUpdateEnv(t, "standalone", "0.1.39", releases, "0.1.40", false)
		var out bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n3\n0\n"), &out, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "没有可切回的上一版本") || e.installerCalls() != "" {
			t.Fatalf("unexpected output:\n%s", out.String())
		}
	})

	t.Run("confirm_n_cancels_and_busy_lock_reports_err_busy", func(t *testing.T) {
		releases := map[string][]byte{"0.1.40": buildTestReleaseTarball(t, "0.1.40")}
		e := setupMenuUpdateEnv(t, "standalone", "0.1.39", releases, "0.1.40", false)

		var outCancel bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n1\nn\n0\n"), &outCancel, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(outCancel.String(), "已取消") || e.installerCalls() != "" {
			t.Fatalf("cancel failed:\n%s", outCancel.String())
		}
		if _, ok := selfupdate.ReadStatus(); ok {
			t.Fatal("cancelled update must not write status.json")
		}

		unlock, err := lockfile.TryAcquire(selfupdate.WorkDir + ".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		var outBusy bytes.Buffer
		if err := runOperatorMenuWith(e.cfgPath, strings.NewReader("9\n1\ny\n0\n"), &outBusy, operatorMenuOptions{isRoot: func() bool { return true }}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(outBusy.String(), selfupdate.ErrBusy.Error()) || e.installerCalls() != "" {
			t.Fatalf("busy lock should report ErrBusy:\n%s", outBusy.String())
		}
	})
}

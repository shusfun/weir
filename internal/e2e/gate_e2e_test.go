//go:build e2e

// 端到端测试：在 Linux 容器内用真实 Xray 跑通「中心 → 配对 → 下发 → 真实客户端连接 → 计量 → 额度 / 到期执行」。
// 由 deploy/e2e.py 交叉编译并在 debian 容器中运行；WEIR_E2E_XRAY 指向 Linux 版 Xray。
package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/shusfun/weir/internal/center"
	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	entgate "github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/xray"
)

type env struct {
	t      *testing.T
	s      *center.Server
	url    string
	admin  *http.Client
	xray   string
	dir    string
	ctx    context.Context
	gateID int
	// runAs 是内核降权运行的账号（空为不降权）；验收 443 端口时用一个普通账号，确认只靠 CAP_NET_BIND_SERVICE 就能监听。
	runAs string
	// paths / stopAgent：最近一次 startGate 的 Gate 目录与 Agent 的停止函数（只停 Agent，辅助程序与内核照常运行）。
	paths     gate.Paths
	stopAgent context.CancelFunc
	// gateCenter：Gate 连接中心用的地址（空为 url）；多 Gate 验收经可断开的中转连接中心。
	gateCenter string
	// 缓存登记版本与文件摘要，取自二进制自身，不取夹具目录名。
	xrayVersion    string
	xrayDigest     string
	singboxVersion string
	singboxDigest  string
}

func (e *env) post(path string, body any, header map[string]string) map[string]any {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.url+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := e.admin.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode == http.StatusAccepted {
		job, ok := out["job"].(map[string]any)
		if !ok {
			e.t.Fatalf("202 response missing job: %v", out["pending"])
		}
		// Deployed probes allow five minutes for the queue and five minutes for
		// configuration convergence before running the bounded client checks.
		deadline := time.Now().Add(12 * time.Minute)
		for time.Now().Before(deadline) {
			id, _ := job["id"].(string)
			b, _ := e.get("/api/v1/admin/jobs/"+url.PathEscape(id), nil)
			var state map[string]any
			if err := json.Unmarshal(b, &state); err != nil {
				e.t.Fatal(err)
			}
			job = state["job"].(map[string]any)
			if job["status"] != "running" {
				result, ok := job["result"].(map[string]any)
				status, _ := result["status"].(float64)
				if !ok || status == 0 || status >= 300 {
					e.t.Fatalf("%s job failed: %v result=%v", path, job["error"], result)
				}
				body, _ := result["body"].(map[string]any)
				if status == http.StatusAccepted || body["id"] == nil && body["pending"] != nil {
					e.t.Fatalf("%s finished without a resource: %v", path, body)
				}
				return body
			}
			time.Sleep(200 * time.Millisecond)
		}
		e.t.Fatalf("action job timed out: id=%v trace=%v step=%v step_max=%v", job["id"], job["trace"], job["step"], job["step_max"])
	}
	if resp.StatusCode >= 300 {
		e.t.Fatalf("%s = %d %v", path, resp.StatusCode, out)
	}
	return out
}

func eventually(t *testing.T, timeout time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// setup 启动中心（SQLite）并通过 Web 接口完成初始化，种入 Xray 内核缓存。
func setup(t *testing.T) *env {
	bin := os.Getenv("WEIR_E2E_XRAY")
	if bin == "" {
		t.Skip("WEIR_E2E_XRAY not set")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "center", "config.json")
	cfg, _ := center.LoadConfig(path)
	cfg.DataDir = filepath.Join(dir, "center-data")
	seedSubscriptionGeoIP(t, filepath.Join(cfg.DataDir, "subcheck", "mihomo"))
	// The observer reads the center's country database, independently of mihomo.
	if source := os.Getenv("WEIR_E2E_GEOIP"); source != "" {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(cfg.DataDir, "geoip")
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "dbip-city-lite.mmdb"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	token, err := center.Initialize(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ = center.LoadConfig(path)
	s, err := center.New(cfg, path, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Router())
	jar, _ := cookiejar.New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); s.Close(); srv.Close() })
	e := &env{t: t, s: s, url: srv.URL, admin: &http.Client{Jar: jar, Timeout: 30 * time.Second}, xray: bin, dir: dir, ctx: ctx}
	e.post("/api/v1/setup/install", map[string]any{"store": map[string]any{"driver": "sqlite", "sqlite_path": filepath.Join(dir, "center.db")}, "email": "admin@e2e.test", "password": "E2eAdmin1"}, map[string]string{"Authorization": "Bearer " + token})
	// 测试夹具默认关闭重启等待窗口，避免无关端到端用例被挂起；专测需显式开启。
	e.putJSON("/api/v1/admin/gates/restart-window", map[string]any{"enabled": false, "max_wait_minutes": 30, "threshold": nil})
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	xver := kernelReleaseVersion(t, bin, "xray")
	xsum, err := (kernels.Cache{Dir: filepath.Join(cfg.DataDir, "kernels")}).Put("xray", xver, "amd64", data)
	if err != nil {
		t.Fatal(err)
	}
	e.xrayVersion, e.xrayDigest = xver, xsum
	mh := os.Getenv("WEIR_E2E_MIHOMO")
	if mh == "" {
		t.Fatal("需要真实 mihomo")
	}
	mhData, err := os.ReadFile(mh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (kernels.Cache{Dir: filepath.Join(cfg.DataDir, "kernels")}).Put("mihomo", "1.19.33", "amd64", mhData); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) inviteGate(name string) map[string]any {
	e.t.Helper()
	return e.post("/api/v1/admin/gates/invite", map[string]string{"name": name}, map[string]string{
		"X-Forwarded-Proto": "https",
		"X-Forwarded-Host":  "e2e.example.test",
	})
}

// startGate 用「添加 Gate」生成的一次性凭证配对，然后运行辅助程序与 Agent（周期调短）。
func (e *env) startGate(name string) *gate.Helper {
	inv := e.inviteGate(name)
	gd := filepath.Join(e.dir, name)
	p := gate.Paths{Config: filepath.Join(gd, "agent.json"), Data: filepath.Join(gd, "data"), Socket: filepath.Join("/tmp", "weir-"+name+".sock"),
		CoresDir: filepath.Join(gd, "cores"), CertsDir: filepath.Join(gd, "certs"), KernelsDir: filepath.Join(gd, "kernels"), Root: filepath.Join(gd, "root"), RunAs: e.runAs}
	helperCtx, stopHelper := context.WithCancel(e.ctx)
	helperDone := make(chan struct{})
	helper := gate.NewHelper(p)
	go func() { defer close(helperDone); _ = gate.ServeHelper(helperCtx, helper) }()
	e.t.Cleanup(func() { stopHelper(); <-helperDone })
	eventually(e.t, 5*time.Second, "helper socket", func() bool { _, err := os.Stat(p.Socket); return err == nil })
	center := e.url
	if e.gateCenter != "" {
		center = e.gateCenter
	}
	if err := gate.Pair(e.ctx, p, center, inv["token"].(string), name, "", false); err != nil {
		e.t.Fatal(err)
	}
	e.paths = p
	e.runAgent()
	eventually(e.t, 10*time.Second, "gate heartbeat", func() bool {
		g, err := e.s.Store.Ent.Gate.Query().Where(entgate.NameEQ(name)).Only(e.ctx)
		if err == nil && g.LastSeenAt != nil {
			e.gateID = g.ID
			return true
		}
		return false
	})
	return helper
}

// runAgent 按 e.paths 启动 Agent（周期调短）；e.stopAgent 只停这个 Agent。
func (e *env) runAgent() {
	a, err := gate.NewAgent(e.paths)
	if err != nil {
		e.t.Fatal(err)
	}
	a.MeterEvery, a.HeartbeatEvery, a.ReportEvery = time.Second, time.Second, 1
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	e.stopAgent = func() { cancel(); <-done }
	go func() { defer close(done); a.Run(ctx) }()
	e.t.Cleanup(e.stopAgent)
}

func TestGateRePairAfterCenterReset(t *testing.T) {
	old := setup(t)
	old.startGate("old-center")
	old.applied("old center configuration")
	old.stopAgent()

	// Fresh centers reuse resource IDs and revision 1; old local state must not suppress their first configuration.
	e := setup(t)
	sb := e.seedSingbox()
	e.paths = old.paths
	invite := e.inviteGate("reconnected")
	if err := gate.Pair(e.ctx, e.paths, e.url, invite["token"].(string), "reconnected", "", true); err != nil {
		t.Fatal(err)
	}
	cfg, err := gate.LoadConfig(e.paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	e.gateID = int(cfg.GateID)
	e.runAgent()
	e.applied("fresh center configuration after re-pair")
	e.s.Store.Ent.Gate.UpdateOneID(e.gateID).SetPublicHost("127.0.0.1").ExecX(e.ctx)
	node := e.post("/api/v1/admin/nodes", map[string]any{"gate_id": e.gateID, "preset": "ss2022", "skip_probe": true}, nil)
	user := e.post("/api/v1/admin/users", map[string]any{"unlimited": true, "email": "repaired@e2e.test", "password": "E2eUser1"}, nil)
	e.applied("node from fresh center")
	port := e.runSingboxClient(sb, e.subOutbound(int(user["id"].(float64)), int(node["id"].(float64))))
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("repaired")) }))
	t.Cleanup(target.Close)
	eventually(t, 15*time.Second, "traffic after re-pair", func() bool {
		err := fetchVia(port, target.URL, len("repaired"))
		if err != nil {
			t.Logf("re-paired client: %v", err)
		}
		return err == nil
	})
}

// applied 等待 Gate 应用到中心最新的配置版本。
func (e *env) applied(what string) {
	e.t.Helper()
	eventually(e.t, 2*time.Minute, what, func() bool {
		g, err := e.s.Store.Ent.Gate.Get(e.ctx, e.gateID)
		if err == nil && g.LastError != "" {
			e.t.Logf("gate error: %s", g.LastError)
		}
		return err == nil && g.AppliedRevision == g.ConfigRevision && g.AppliedRevision > 0
	})
}

func TestGateRealTrafficQuotaAndExpiry(t *testing.T) {
	e := setup(t)
	e.startGate("hk")
	ctx := e.ctx
	g, _ := e.s.Store.Ent.Gate.Get(ctx, e.gateID)

	// REALITY 伪装目标：本机一个 TLS 1.3 服务。
	dest := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("dest")) }))
	dest.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	dest.StartTLS()
	t.Cleanup(dest.Close)
	priv, pub, err := xray.GenerateRealityKey()
	if err != nil {
		t.Fatal(err)
	}
	port, err := e.s.AllocateNodePort(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	direct := e.s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(g.ID), entexit.TagEQ("direct")).OnlyX(ctx)
	n := e.s.Store.Ent.Node.Create().SetGateID(g.ID).SetExitID(direct.ID).SetName("香港").SetKernel("xray").SetProtocol("vless").SetPort(port).SetNetwork("tcp").SetSecurity("reality").
		SetSettings(map[string]any{"reality_dest": dest.Listener.Addr().String(), "reality_server_names": "e2e.test", "reality_private_key": priv, "reality_public_key": pub, "reality_short_id": "a1b2c3d4"}).SaveX(ctx)
	u := e.s.Store.Ent.User.Create().SetEmail("u@e2e.test").SetPasswordHash("x").SetUnlimited(true).SetAllNodes(true).SaveX(ctx)
	link := e.s.Store.Ent.Link.Create().SetUserID(u.ID).SetToken("e2e-link").SaveX(ctx)
	uuid := "6f1c2a8e-3b4d-4c5e-9f60-7a8b9c0d1e2f"
	e.s.Store.Ent.Credential.Create().SetNodeID(n.ID).SetLinkID(link.ID).SetUserID(u.ID).SetStatsKey("c-e2e").SetUUID(uuid).SaveX(ctx)
	if err = e.s.Rebalance(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	e.s.Store.Ent.Gate.UpdateOneID(e.gateID).AddConfigRevision(1).ExecX(ctx)
	e.applied("first config")

	// 真实 Xray 客户端：本机 SOCKS5 入站 → VLESS + REALITY → Gate。
	socks := freePort(t)
	client := map[string]any{
		"log":      map[string]any{"loglevel": "warning"},
		"inbounds": []any{map[string]any{"listen": "127.0.0.1", "port": socks, "protocol": "socks", "settings": map[string]any{"udp": false}}},
		"outbounds": []any{map[string]any{"protocol": "vless", "settings": xrayVLESSOutboundSettings(t, e.xray, "127.0.0.1", port, uuid, "xtls-rprx-vision"),
			"streamSettings": map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{"serverName": "e2e.test", "publicKey": pub, "shortId": "a1b2c3d4", "fingerprint": "chrome"}}}},
	}
	cb, _ := json.Marshal(client)
	cpath := filepath.Join(e.dir, "client.json")
	os.WriteFile(cpath, cb, 0600)
	cmd := exec.Command(e.xray, "run", "-config", cpath)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })

	blob := bytes.Repeat([]byte("m"), 2<<20)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(blob) }))
	t.Cleanup(target.Close)
	proxy, _ := url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d", socks))
	fetch := func() error {
		hc := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
		resp, err := hc.Get(target.URL + "/blob")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		n, err := io.Copy(io.Discard, resp.Body)
		if err == nil && n != int64(len(blob)) {
			err = fmt.Errorf("short body %d", n)
		}
		return err
	}
	eventually(t, 20*time.Second, "first proxied download", func() bool { return fetch() == nil })

	// 计量：中心记到这次下载（≥ 2 MiB）。
	eventually(t, 20*time.Second, "metering", func() bool { return e.s.Store.Ent.User.GetX(ctx, u.ID).Used >= int64(len(blob)) })
	used := e.s.Store.Ent.User.GetX(ctx, u.ID).Used
	t.Logf("metered %d bytes", used)

	// Keep the original client and secret: subscription rejection alone cannot
	// prove that a new connection using an already imported credential is denied.
	if err = e.s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	e.applied("authorization projection")
	patch := func(path string, enabled bool, trace string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"enabled": enabled})
		req, _ := http.NewRequest("PATCH", e.url+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("traceparent", "00-"+trace+"-0123456789abcdef-01")
		resp, err := e.admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Trace-Id") != trace {
			t.Fatalf("authorization mutation %s: %d %s", path, resp.StatusCode, body)
		}
	}
	for i, path := range []string{fmt.Sprintf("/api/v1/admin/users/%d/links/%d", u.ID, link.ID), fmt.Sprintf("/api/v1/admin/users/%d", u.ID)} {
		patch(path, false, fmt.Sprintf("%032x", 0x100+i*2))
		e.applied("authorization revoked")
		for attempt := 0; attempt < 3; attempt++ {
			if fetch() == nil {
				t.Fatalf("disabled resource %s accepted a new connection with the old credential", path)
			}
		}
		patch(path, true, fmt.Sprintf("%032x", 0x101+i*2))
		e.applied("authorization restored")
		eventually(t, 20*time.Second, "restored original credential", func() bool { return fetch() == nil })
	}
	used = e.s.Store.Ent.User.GetX(ctx, u.ID).Used

	// 额度：只剩 1 MiB，再下载 2 MiB 后 Gate 本地停用该用户，新连接失败。
	e.s.Store.Ent.User.UpdateOneID(u.ID).SetUnlimited(false).SetQuota(used + 1<<20).ExecX(ctx)
	if err = e.s.Rebalance(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	e.applied("quota config")
	_ = fetch()
	eventually(t, 20*time.Second, "quota enforcement", func() bool { return fetch() != nil })

	// 续额度（不限）后恢复。
	e.s.Store.Ent.User.UpdateOneID(u.ID).SetUnlimited(true).SetQuota(0).ExecX(ctx)
	if err = e.s.Rebalance(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	e.applied("unlimited config")
	eventually(t, 20*time.Second, "recovery after renewal", func() bool { return fetch() == nil })

	// 到期：配置里写明 3 秒后到期；到点时中心不下发新配置，由 Gate 本地剔除。
	expires := time.Now().Add(3 * time.Second)
	e.s.Store.Ent.User.UpdateOneID(u.ID).SetExpiresAt(expires).ExecX(ctx)
	cred := e.s.Store.Ent.Credential.Query().OnlyX(ctx)
	cred.Update().SetExpiresAt(expires).ExecX(ctx)
	e.s.Store.Ent.Gate.UpdateOneID(e.gateID).AddConfigRevision(1).ExecX(ctx)
	if err = e.s.Rebalance(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	e.applied("expiry config")
	rev := e.s.Store.Ent.Gate.GetX(ctx, e.gateID).ConfigRevision
	eventually(t, 20*time.Second, "local expiry enforcement", func() bool { return fetch() != nil })
	if after := e.s.Store.Ent.Gate.GetX(ctx, e.gateID).ConfigRevision; after != rev {
		t.Fatalf("expiry should be enforced locally without a new config (revision %d → %d)", rev, after)
	}
	_ = ent.IsNotFound
}

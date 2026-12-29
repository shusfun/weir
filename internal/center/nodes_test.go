package center

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
)

func setupGate(t *testing.T, opts ...func(*Server)) (*Server, *testClient, *fakeGate) {
	t.Helper()
	s, admin := newInstalledServer(t, opts...)
	for _, k := range [][2]string{{"xray", "26.3.27"}, {"sing-box", "1.12.4"}, {"sing-box", "1.14.4"}, {"mihomo", "1.19.33"}} {
		if _, err := s.kernelCache().Put(k[0], k[1], "amd64", []byte(k[0]+"-binary")); err != nil {
			t.Fatal(err)
		}
	}
	g := pairFakeGate(t, admin)
	if code, _ := g.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "hk", Arch: "amd64"}); code != 200 {
		t.Fatalf("heartbeat = %d", code)
	}
	// 长期实测凭据随节点创建进入配置。只确认这一次，后面的业务版本仍由各测试显式确认。
	// 节点链会再次推进出口节点版本，需要持续确认的测试调用 followProbeRevisions。
	st := s.Store
	gateWake, unsubGate := st.Notifications.Subscribe("gate:" + itoa(int(g.id)))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		// 真实 Gate 也按周期心跳确认版本；事件只是加速，兜底节拍保证漏掉的唤醒源（如凭据同步推进的版本）不会让模拟器停住。
		beat := time.NewTicker(50 * time.Millisecond)
		defer beat.Stop()
		seen := map[int]bool{}
		for {
			wake := s.events.wait()
			if ctx.Err() != nil {
				return
			}
			rows, err := st.Ent.Credential.Query().Where(credential.PurposeEQ("probe"), credential.ExpiresAtIsNil()).All(ctx)
			if err == nil {
				for _, c := range rows {
					if seen[c.NodeID] {
						continue
					}
					n, err := st.Ent.Node.Get(ctx, c.NodeID)
					if err != nil {
						continue
					}
					gate, err := st.Ent.Gate.Get(ctx, n.GateID)
					if err != nil {
						continue
					}
					if gate.AppliedRevision < gate.ConfigRevision {
						if gate.Update().SetAppliedRevision(gate.ConfigRevision).Exec(ctx) == nil {
							seen[c.NodeID] = true
						}
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-gateWake:
			case <-beat.C:
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done; unsubGate() })
	return s, admin, g
}

// followProbeRevisions 让假 Gate 持续确认后续版本。节点链会在出口节点上再次推进配置；
// 只确认第一次时，实测会停在 waitProbeApplied，建节点后台任务因此超时。
// 不放进 setupGate：就绪测试要观察到「配置已推进、VPS 尚未应用」。
func followProbeRevisions(t *testing.T, s *Server) {
	t.Helper()
	st := s.Store
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		beat := time.NewTicker(50 * time.Millisecond)
		defer beat.Stop()
		for {
			wake := s.events.wait()
			if ctx.Err() != nil {
				return
			}
			rows, err := st.Ent.Credential.Query().Where(credential.PurposeEQ("probe"), credential.ExpiresAtIsNil()).All(ctx)
			if err == nil {
				gates := map[int]bool{}
				for _, c := range rows {
					n, err := st.Ent.Node.Get(ctx, c.NodeID)
					if err != nil {
						continue
					}
					gates[n.GateID] = true
				}
				for gid := range gates {
					gate, err := st.Ent.Gate.Get(ctx, gid)
					if err != nil || gate.AppliedRevision >= gate.ConfigRevision {
						continue
					}
					_ = gate.Update().SetAppliedRevision(gate.ConfigRevision).Exec(ctx)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-beat.C:
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func mustJSON(t *testing.T, tc *testClient, method, path string, body any, want int) map[string]any {
	t.Helper()
	out, _ := mustJSONWithHeaders(t, tc, method, path, body, nil, want)
	return out
}

// settleActionJob 在响应为 202 且属于可跟踪的 action 任务（action: 前缀，或 followNonPrefix 为 true）时，
// 轮询 /api/v1/me/jobs/:id 直到任务结束，返回最终状态码、JSON 响应体字节、解码后的 map 以及是否跟踪了任务。
func settleActionJob(t *testing.T, tc *testClient, method, path string, w *httptest.ResponseRecorder, followNonPrefix bool) (int, []byte, map[string]any, bool) {
	t.Helper()
	if w.Code != 202 {
		return w.Code, w.Body.Bytes(), nil, false
	}
	initial := decode(t, w)
	job, ok := initial["job"].(map[string]any)
	// 「同步接口超时被包装」的任务（action_jobs.go 的 action: 前缀）总是等结束再比对最终状态；
	// 接口本身返回的业务任务，只有调用方期望同步结果（followNonPrefix == true）时才等，期望 202 的原样交给调用方。
	jobID, _ := job["id"].(string)
	if !ok || job["kind"] != "action" || (!strings.HasPrefix(jobID, "action:") && !followNonPrefix) {
		return w.Code, w.Body.Bytes(), initial, false
	}
	if jobID == "" {
		t.Fatalf("%s %s missing action job id", method, path)
	}
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		j := tc.do("GET", "/api/v1/me/jobs/"+jobID, nil, nil)
		if j.Code != 200 {
			t.Fatalf("%s %s job lookup=%d", method, path, j.Code)
		}
		job = decode(t, j)["job"].(map[string]any)
		if job["status"] != "running" {
			result, ok := job["result"].(map[string]any)
			if !ok {
				t.Fatalf("%s %s action job missing result: status=%v error=%v", method, path, job["status"], job["error"])
			}
			gotStatus, _ := result["status"].(float64)
			out, _ := result["body"].(map[string]any)
			raw, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("%s %s marshal action job body: %v", method, path, err)
			}
			return int(gotStatus), raw, out, true
		}
		select {
		case <-deadline.C:
			t.Fatalf("%s %s action job did not finish", method, path)
		case <-ticker.C:
		}
	}
}

func mustJSONWithHeaders(t *testing.T, tc *testClient, method, path string, body any, headers map[string]string, want int) (map[string]any, *httptest.ResponseRecorder) {
	t.Helper()
	w := tc.do(method, path, body, headers)
	if code, _, out, settled := settleActionJob(t, tc, method, path, w, want != 202); settled {
		if code != want {
			t.Fatalf("%s %s action job = %d want %d (body=%v)", method, path, code, want, out)
		}
		return out, w
	}
	if w.Code != want {
		t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body.String())
	}
	if w.Body.Len() == 0 {
		return nil, w
	}
	return decode(t, w), w
}

func login(t *testing.T, s *Server, email, password string) *testClient {
	t.Helper()
	tc := &testClient{t: t, router: s.Router()}
	mustJSON(t, tc, "POST", "/api/v1/auth/login", map[string]string{"email": email, "password": password}, 200)
	if tc.cookie == nil {
		t.Fatal("login did not set a session")
	}
	return tc
}

func TestNodeWizardUsersLinksChainsAndSubscription(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)

	// 第一步只选协议与 VPS：REALITY 参数、端口由系统生成（skip_probe 时用第一个候选目标）。
	reality := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	st := reality["settings"].(map[string]any)
	// 443 空闲（Gate 已上报端口、没有其他程序占用）：REALITY 节点优先用 443。
	if st["reality_public_key"] == "" || st["reality_dest"] != "www.microsoft.com:443" || reality["port"].(float64) != 443 {
		t.Fatalf("reality node = %v", reality)
	}
	// 需要证书的预设拿不到证书时说明原因（测试中 ACME 不可达、没有 1Panel、没有节点证书域名）；Hysteria2 自动自签。
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "trojan-tls", "skip_probe": true}, 422)
	hy2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "hysteria2", "skip_probe": true}, 200)
	if hy2["cert_id"] == nil {
		t.Fatalf("hysteria2 must get a self-signed certificate: %v", hy2)
	}
	ss := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "skip_probe": true}, 200)
	// 端口冲突与未知 / 系统字段被拒绝。
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "port": int(ss["port"].(float64)), "skip_probe": true}, 409)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(int(ss["id"].(float64))), map[string]any{"settings": map[string]any{"clients": []any{}}}, 400)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(int(ss["id"].(float64))), map[string]any{"settings": map[string]any{"no_such_field": 1}}, 400)

	// 一个窗口建用户：未填密码时生成一次；默认全部节点、自动生成一条链接。
	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "alice@example.test", "quota": 20 << 30, "monthly_reset": true}, 200)
	password, _ := created["password"].(string)
	uid := int(created["id"].(float64))
	if password == "" || created["all_nodes"] != true || created["links"].(float64) != 1 {
		t.Fatalf("created user = %v", created)
	}
	detail := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid), nil, 200)
	links := detail["link_items"].([]any)
	first := links[0].(map[string]any)
	entries := first["entries"].([]any)
	if len(entries) != 3 {
		t.Fatalf("default link must cover all 3 nodes: %v", entries)
	}
	// 管理员看到凭据原文。
	if e := entries[0].(map[string]any); e["uuid"] == "" && e["password"] == "" {
		t.Fatalf("admin must see credentials: %v", e)
	}
	token := first["token"].(string)

	// 订阅：按 UA 选格式；浏览器显示订阅页；节点链接能被订阅解析器读回。
	w := admin.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": "v2rayN/7.0"})
	raw, _ := base64.StdEncoding.DecodeString(w.Body.String())
	uris := strings.Split(string(raw), "\n")
	if w.Code != 200 || len(uris) != 5 || !strings.Contains(w.Header().Get("Subscription-Userinfo"), "total=21474836480") {
		t.Fatalf("base64 sub = %d %q %v", w.Code, raw, w.Header())
	}
	parsed, err := subscription.ParseLinks(uris[2:])
	if err != nil || len(parsed.Nodes) != 3 || len(parsed.Skipped) != 0 {
		t.Fatalf("own share links must parse: %v %+v", err, parsed.Skipped)
	}
	hy2Cert := s.Store.Ent.Certificate.GetX(ctx, int(hy2["cert_id"].(float64)))
	wantHy2Pin, wantHy2SPKI := certPins(hy2Cert.CertPem)
	if wantHy2Pin == "" || wantHy2SPKI == "" {
		t.Fatalf("hysteria2 self-signed cert missing pins")
	}
	foundHy2URI := false
	for _, rawURI := range uris[2:] {
		if strings.HasPrefix(rawURI, "hysteria2://") {
			u, uErr := neturl.Parse(rawURI)
			if uErr != nil {
				t.Fatalf("parse hysteria2 uri: %v", uErr)
			}
			if u.Query().Get("pinSHA256") != wantHy2Pin || u.Query().Get("spki") != wantHy2SPKI {
				t.Fatalf("hysteria2 uri missing self-signed pin/spki: got pin=%q spki=%q want (%q,%q) uri=%s",
					u.Query().Get("pinSHA256"), u.Query().Get("spki"), wantHy2Pin, wantHy2SPKI, rawURI)
			}
			foundHy2URI = true
		}
	}
	if !foundHy2URI {
		t.Fatalf("hysteria2 uri not found in base64 subscription: %v", uris)
	}
	// Clash：内联 proxies 与分组规则都在整份配置里，不再使用 proxy-providers。
	if w = admin.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": "clash.meta/1.19"}); w.Code != 200 || !strings.Contains(w.Body.String(), "proxies:") || strings.Contains(w.Body.String(), "proxy-providers:") {
		t.Fatalf("clash sub = %d %s", w.Code, w.Body.String())
	}
	var clashDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(w.Body.Bytes(), &clashDoc); err != nil {
		t.Fatalf("unmarshal clash sub: %v", err)
	}
	foundHy2Clash := false
	for _, px := range clashDoc.Proxies {
		if px["type"] == "hysteria2" {
			foundHy2Clash = true
			if px["fingerprint"] != wantHy2Pin {
				t.Fatalf("clash hysteria2 fingerprint = %v, want %q", px["fingerprint"], wantHy2Pin)
			}
		}
	}
	if !foundHy2Clash {
		t.Fatalf("clash sub missing hysteria2 proxy: %+v", clashDoc.Proxies)
	}
	if w = admin.do("GET", "/sub/"+token+"/group/no-such-type", nil, nil); w.Code != 404 {
		t.Fatalf("unknown group = %d", w.Code)
	}
	if w = admin.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": "SFA/1.12"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"outbounds"`) {
		t.Fatalf("sing-box sub = %d %s", w.Code, w.Body.String())
	}
	var sbSub struct {
		Outbounds []struct {
			Type string `json:"type"`
			TLS  struct {
				CertificatePublicKeySHA256 []string `json:"certificate_public_key_sha256"`
			} `json:"tls"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &sbSub); err != nil {
		t.Fatalf("unmarshal sing-box sub: %v", err)
	}
	foundHy2SB := false
	for _, ob := range sbSub.Outbounds {
		if ob.Type == "hysteria2" {
			foundHy2SB = true
			if len(ob.TLS.CertificatePublicKeySHA256) != 1 || ob.TLS.CertificatePublicKeySHA256[0] != wantHy2SPKI {
				t.Fatalf("sing-box hysteria2 spki = %v, want [%q]", ob.TLS.CertificatePublicKeySHA256, wantHy2SPKI)
			}
		}
	}
	if !foundHy2SB {
		t.Fatalf("sing-box sub missing hysteria2 outbound: %s", w.Body.String())
	}
	if w = admin.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": "Mozilla/5.0 Chrome/130", "Accept": "text/html"}); w.Code != 200 || !strings.Contains(w.Body.String(), "console") {
		t.Fatalf("browser sub page = %d %s", w.Code, w.Body.String())
	}
	if w = admin.do("GET", "/sub/"+strings.Repeat("0", 48), nil, nil); w.Code != 404 {
		t.Fatalf("unknown token = %d", w.Code)
	}
	info := mustJSON(t, admin, "GET", "/api/v1/sub-info/"+token, nil, 200)
	if strings.Contains(w.Body.String(), "uuid") || len(info["nodes"].([]any)) != 3 {
		t.Fatalf("sub info = %v", info)
	}

	// Gate 下发：每条链接 × 节点一份凭据（这个用户 3 份，管理员的默认链接 3 份），按用户共享额度。
	cfg := g.config(0)
	if len(cfg.Inbounds) != 3 || len(cfg.Credentials) != 9 || cfg.Budgets[userKey(uid)].Allocated != 20<<30 {
		t.Fatalf("gate config inbounds=%d creds=%d budgets=%v meta=%v", len(cfg.Inbounds), len(cfg.Credentials), cfg.Budgets, cfg.Meta)
	}

	// 用户自己：新链接默认全选；最多 10 条；只能用自己的节点。
	alice := login(t, s, "alice@example.test", password)
	only := mustJSON(t, alice, "POST", "/api/v1/me/links", map[string]any{"name": "手机", "all_nodes": false, "node_ids": []int{int(reality["id"].(float64))}}, 200)
	if only["nodes"].(float64) != 1 {
		t.Fatalf("restricted link = %v", only)
	}
	for i := 0; i < 8; i++ {
		mustJSON(t, alice, "POST", "/api/v1/me/links", map[string]any{}, 200)
	}
	mustJSON(t, alice, "POST", "/api/v1/me/links", map[string]any{}, 409)
	if n, _ := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid)).Count(ctx); n != 3+1+8*3 {
		t.Fatalf("credentials = %d", n)
	}
	// 自建链式代理：出口必须是公网地址，管理员同样经过实测。
	mustJSON(t, alice, "POST", "/api/v1/me/chains", map[string]any{"name": "家宽", "entry_node_id": reality["id"], "exit": map[string]any{"kind": "socks5", "address": "192.168.1.2", "port": 1080}}, 422)
	// 普通用户不能跳过实测：Gate 离线时直接失败（不会等待探测超时）。
	s.Store.Ent.Gate.UpdateOneID(gid).ClearLastSeenAt().ExecX(ctx)
	if err := s.Store.Transient.Del(ctx, "gate-observation:"+itoa(gid)); err != nil {
		t.Fatal(err)
	}
	if w := alice.do("POST", "/api/v1/me/chains", map[string]any{"name": "家宽", "entry_node_id": reality["id"], "exit": map[string]any{"kind": "socks5", "address": "203.0.113.5", "port": 1080}, "skip_probe": true}, nil); w.Code != 202 || !strings.Contains(w.Body.String(), "gate_offline") {
		t.Fatalf("user chain without probe = %d %s", w.Code, w.Body.String())
	}
	s.Store.Ent.Gate.UpdateOneID(gid).SetLastSeenAt(time.Now()).ExecX(ctx)
	g.serveActions(t, s, nil)
	ch := mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(uid)+"/chains", map[string]any{"name": "家宽", "entry_node_id": reality["id"], "exit": map[string]any{"kind": "socks5", "address": "203.0.113.5", "port": 1080, "username": "u", "password": "p"}, "skip_probe": true}, 200)
	if ch["exit"].(map[string]any)["password"] != nil || ch["exit"].(map[string]any)["has_password"] != true {
		t.Fatalf("chain must use redacted exit view: %v", ch)
	}
	cfg = g.config(0)
	var chainRoute bool
	for _, r := range cfg.Routes {
		chainRoute = chainRoute || r.OutboundTag == "exit-"+itoa(int(ch["exit_id"].(float64)))
	}
	if !chainRoute {
		t.Fatalf("chain route missing: %+v meta=%v", cfg.Routes, cfg.Meta)
	}
	// 链接全选时包含新链；关闭用户的链式代理后其凭据不再下发。
	w = admin.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": "v2rayN"})
	raw, _ = base64.StdEncoding.DecodeString(w.Body.String())
	if !strings.Contains(string(raw), neturl.PathEscape("家宽")) {
		t.Fatalf("chain node missing from subscription: %s", raw)
	}
	before := len(cfg.Credentials)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{"allow_chain": false}, 200)
	if after := len(g.config(0).Credentials); after >= before {
		t.Fatalf("chain credentials must be withdrawn: %d -> %d", before, after)
	}

	// 隔离：其他用户看不到、改不了 alice 的链接。
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "bob@example.test", "password": "Passw0rd"}, 200)
	bob := login(t, s, "bob@example.test", "Passw0rd")
	if items := mustJSON(t, bob, "GET", "/api/v1/me/links", nil, 200)["items"].([]any); len(items) != 1 {
		t.Fatalf("bob links = %v", items)
	}
	mustJSON(t, bob, "DELETE", "/api/v1/me/links/"+itoa(int(first["id"].(float64))), nil, 404)
	mustJSON(t, bob, "GET", "/api/v1/admin/users", nil, 403)

	// 删除用户：凭据、链接一并删除，Gate 不再有其凭据。
	mustJSON(t, admin, "DELETE", "/api/v1/admin/users/"+itoa(uid), nil, 204)
	if n, _ := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).Count(ctx); n != 0 {
		t.Fatalf("links left = %d", n)
	}
	for _, c := range g.config(0).Credentials {
		if c.UserKey == userKey(uid) {
			t.Fatal("deleted user's credential still delivered")
		}
	}
}

func TestLaterProbeRevisionIsApplied(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	followProbeRevisions(t, s)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	node, err := s.Store.Ent.Node.Get(t.Context(), int(n["id"].(float64)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.bumpGate(t.Context(), node.GateID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err = s.waitProbeApplied(ctx, node); err != nil {
		t.Fatal(err)
	}
}

func TestNodeChainThroughAnotherNode(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(g.id)
	eg := pairFakeGate(t, admin)
	eg.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "exit", Arch: "amd64"})
	for _, id := range []int{gid, int(eg.id)} {
		if err := s.Store.Tasks.SetCapabilities(t.Context(), id, contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", Tasks: map[string]int{contracts.ActionChainProbe: 1, contracts.TaskCoreInstall: contracts.TaskVersion}, ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	serveUoTProbeTasks(t, g)
	exit := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(eg.id), "preset": "vless-reality", "skip_probe": true}, 200)
	entry := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "skip_probe": true, "exit": map[string]any{"kind": "node", "node_id": exit["id"]}}, 200)
	eid := int(entry["exit_id"].(float64))
	cfg := g.config(0)
	found := false
	for _, c := range eg.config(0).Credentials {
		found = found || c.StatsKey == exitCredentialKey(eid) && c.Internal
	}
	var route bool
	for _, r := range cfg.Routes {
		route = route || r.InboundTag == nodeTag(int(entry["id"].(float64))) && r.OutboundTag == "exit-"+itoa(eid)
	}
	if !found || !route {
		t.Fatalf("internal exit credential=%v route=%v meta=%v", found, route, cfg.Meta)
	}
	// 出口被引用时不能删除；自己不能作为自己的出口。
	mustJSON(t, admin, "DELETE", "/api/v1/admin/nodes/"+itoa(int(exit["id"].(float64))), nil, 409)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(int(exit["id"].(float64))), map[string]any{"exit": map[string]any{"kind": "node", "node_id": entry["id"]}, "skip_probe": true}, 422)
	// 保存失败不会留下尚未绑定的出口。
	if got := s.Store.Ent.Exit.Query().CountX(t.Context()); got != 3 {
		t.Fatalf("failed cycle update left exits: %d", got)
	}
}

func TestNextReset(t *testing.T) {
	parallelTest(t)
	loc := time.UTC
	cases := [][2]time.Time{
		{time.Date(2026, 1, 31, 8, 0, 0, 0, loc), time.Date(2026, 2, 28, 8, 0, 0, 0, loc)},
		{time.Date(2026, 3, 15, 0, 0, 0, 0, loc), time.Date(2026, 4, 15, 0, 0, 0, 0, loc)},
		{time.Date(2026, 12, 31, 0, 0, 0, 0, loc), time.Date(2027, 1, 31, 0, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		if got := nextReset(c[0]); !got.Equal(c[1]) {
			t.Fatalf("nextReset(%v) = %v, want %v", c[0], got, c[1])
		}
	}
}

// 中心还没下载内核时建节点：报内核拿不到的真实原因，不当作参数无效。
func TestCreateNodeWithoutKernelReportsKernelUnavailable(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	if code, _ := g.sendHeartbeat(contracts.Heartbeat{Version: "test", Hostname: "hk", Arch: "amd64"}); code != 200 {
		t.Fatalf("heartbeat = %d", code)
	}
	w := admin.do("POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"kernel_unavailable"`) || !strings.Contains(w.Body.String(), "sing-box") {
		t.Fatalf("create without kernel = %d %s", w.Code, w.Body.String())
	}
}

func TestNodeListeningPortPreflight(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	occupied := 23123
	s.Store.Ent.Gate.UpdateOneID(gid).SetListeningPorts([]map[string]any{{"port": occupied, "proto": "tcp", "process": "nginx"}}).ExecX(t.Context())
	path := "/api/v1/admin/nodes"
	request := map[string]any{"gate_id": gid, "preset": "ss2022", "port": occupied, "skip_probe": true}
	w := admin.do("POST", path, request, nil)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "port_in_use_on_gate") {
		t.Fatalf("create occupied port: %d %s", w.Code, w.Body.String())
	}
	request["port"] = 23124
	created := mustJSON(t, admin, "POST", path, request, 200)
	id := itoa(int(created["id"].(float64)))
	w = admin.do("PATCH", path+"/"+id, map[string]any{"port": occupied, "skip_probe": true}, nil)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "port_in_use_on_gate") {
		t.Fatalf("update occupied port: %d %s", w.Code, w.Body.String())
	}
}

func TestNodeEdgePortAllocationAndConflictRecovery(t *testing.T) {
	parallelTest(t)
	s, admin, fake := setupGate(t)
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, int(fake.id))
	cert := s.Store.Ent.Certificate.Create().SetName("test cert").SetDomain("origin.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	pool := s.Store.Ent.EdgePool.Create().SetName("优选池").SaveX(ctx)
	const path = "/api/v1/admin/nodes"
	mustJSON(t, admin, "POST", path, map[string]any{"gate_id": g.ID, "preset": "ss2022", "port": 2053, "skip_probe": true}, 200)
	g.Update().SetListeningPorts([]map[string]any{{"port": 8443}}).ExecX(ctx)
	req := map[string]any{"gate_id": g.ID, "preset": "vless-grpc-tls", "cert_id": cert.ID, "port": 443, "skip_probe": true,
		"edge_mode": "edge+direct", "edge_pool_id": pool.ID, "settings": map[string]any{"cdn_host": "cdn.example.test"}}
	if out := mustJSON(t, admin, "POST", path, req, 409); !strings.Contains(jsonText(out), `"invalid_port"`) {
		t.Fatal(out)
	}
	delete(req, "port")
	created := mustJSON(t, admin, "POST", path, req, 200)
	id := int(created["id"].(float64))
	if n := s.Store.Ent.Node.GetX(ctx, id); nodePort(n) != 2083 {
		t.Fatalf("auto-assigned port = %d, want 2083", nodePort(n))
	}
	if out := mustJSON(t, admin, "PATCH", path+"/"+itoa(id), map[string]any{"port": 443, "skip_probe": true}, 409); !strings.Contains(jsonText(out), `"invalid_port"`) {
		t.Fatal(out)
	}
	if err := s.resolvePortConflict(ctx, g, 2083); err != nil {
		t.Fatal(err)
	}
	if n := s.Store.Ent.Node.GetX(ctx, id); nodePort(n) != 2087 {
		t.Fatalf("conflict recovery port = %d, want 2087", nodePort(n))
	}
	g.Update().SetListeningPorts([]map[string]any{{"port": 8443}, {"port": 2083}, {"port": 2096}}).ExecX(ctx)
	if out := mustJSON(t, admin, "POST", path, req, 422); !strings.Contains(jsonText(out), `"edge_no_free_port"`) {
		t.Fatal(out)
	}
	if err := s.resolvePortConflict(ctx, g, 2087); !errors.Is(err, errEdgeNoFreePort) {
		t.Fatalf("exhausted conflict recovery: %v", err)
	}
	if n := s.Store.Ent.Node.GetX(ctx, id); nodePort(n) != 2087 {
		t.Fatalf("failed conflict recovery updated port to %d", nodePort(n))
	}
}

func TestNodeLegacyEdgePortCanBeDisabledAndMigrated(t *testing.T) {
	parallelTest(t)
	s, admin, fake := setupGate(t)
	ctx := t.Context()
	cert := s.Store.Ent.Certificate.Create().SetName("test cert").SetDomain("origin.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	pool := s.Store.Ent.EdgePool.Create().SetName("旧优选池").SaveX(ctx)
	to := s.Store.Ent.EdgePool.Create().SetName("另一个优选池").SaveX(ctx)
	const nodes = "/api/v1/admin/nodes"
	created := mustJSON(t, admin, "POST", nodes, map[string]any{"gate_id": int(fake.id), "preset": "vless-grpc-tls", "cert_id": cert.ID, "port": 2053, "skip_probe": true,
		"edge_mode": "edge+direct", "edge_pool_id": pool.ID, "settings": map[string]any{"cdn_host": "cdn.example.test"}}, 200)
	id := int(created["id"].(float64))
	path := nodes + "/" + itoa(id)
	s.Store.Ent.Node.UpdateOneID(id).SetPort(443).ExecX(ctx)
	mustJSON(t, admin, "PATCH", path, map[string]any{"enabled": false}, 200)
	check := func(t *testing.T, enabled bool, port int, mode string, poolID int) {
		t.Helper()
		got := s.Store.Ent.Node.GetX(ctx, id)
		if got.Enabled != enabled || nodePort(got) != port || got.EdgeMode != mode || got.CertID == nil || *got.CertID != cert.ID ||
			nodeSetting(got.Settings, "cdn_host") != "cdn.example.test" ||
			(poolID == 0 && got.EdgePoolID != nil || poolID > 0 && (got.EdgePoolID == nil || *got.EdgePoolID != poolID)) {
			t.Fatalf("node state: %+v", got)
		}
	}
	check(t, false, 443, "edge+direct", pool.ID)
	mustJSON(t, admin, "PATCH", path, map[string]any{"enabled": false, "port": 443, "edge_mode": "edge+direct", "edge_pool_id": pool.ID,
		"cert_id": cert.ID, "settings": map[string]any{"cdn_host": "cdn.example.test"}}, 200)
	for _, change := range []struct {
		name string
		body map[string]any
	}{
		{"reenable", map[string]any{"enabled": true}},
		{"port", map[string]any{"port": 12345}},
		{"mode", map[string]any{"edge_mode": "edge"}},
		{"pool", map[string]any{"edge_pool_id": to.ID}},
		{"settings", map[string]any{"settings": map[string]any{"cdn_host": "other.example.test"}}},
		{"cert", map[string]any{"cert_id": s.Store.Ent.Certificate.Create().SetName("second test cert").SetDomain(cert.Domain).SetSource(certificate.SourceUpload).
			SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx).ID}},
	} {
		t.Run(change.name, func(t *testing.T) {
			if out := mustJSON(t, admin, "PATCH", path, change.body, 422); !strings.Contains(jsonText(out), `"edge_invalid_port"`) {
				t.Fatal(out)
			}
			check(t, false, 443, "edge+direct", pool.ID)
		})
	}
	mustJSON(t, admin, "PATCH", path, map[string]any{"port": 2053, "enabled": true}, 200)
	check(t, true, 2053, "edge+direct", pool.ID)
	s.Store.Ent.Node.UpdateOneID(id).SetPort(443).ExecX(ctx)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "off"}, 200)
	check(t, true, 443, "off", 0)
}

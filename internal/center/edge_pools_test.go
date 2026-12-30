package center

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestEdgePoolCredentialLifecycleAndRate(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()
	if !supportsEdgeTransport("vless", contracts.EdgeTransportHTTPUpgrade, "tls") {
		t.Fatal("httpupgrade must be supported as an edge transport")
	}
	for _, raw := range []string{"https://example.test", "127.0.0.1", "10.0.0.5", "a..test", "bad:443"} {
		if normalizeEdgeAddr(raw) != "" {
			t.Errorf("accepted invalid or non-public address %q", raw)
		}
	}

	poolPath := "/api/v1/admin/edge-pools"
	v := mustJSON(t, admin, "POST", poolPath, map[string]any{"name": "线路池"}, 200)
	pid := int(v["id"].(float64))
	path := poolPath + "/" + itoa(pid)
	policy := v["policy"].(map[string]any)
	if policy["top_k"] != float64(3) || policy["explore_ratio_pct"] != float64(10) ||
		policy["min_users"] != float64(3) || policy["auto_promote"] != true || policy["auto_quarantine"] != true {
		t.Fatalf("unexpected default pool policy: %v", policy)
	}

	candPath := path + "/candidates"
	mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "127.0.0.1", "state": "active"}, 400)
	mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "a..test", "state": "active"}, 400)

	// 空 label 必须回落到规范化后的 addr
	c1Res := mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.8", "label": "", "state": "active"}, 200)
	c2Res := mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "EDGE.example.test.", "label": "入口二", "state": "active"}, 200)
	c3Res := mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.9", "label": "影子候选", "state": "shadow"}, 200)
	code1 := c1Res["code"].(string)
	code2 := c2Res["code"].(string)
	code3 := c3Res["code"].(string)
	if len(code1) != 8 || c1Res["label"] != "104.16.0.8" || c2Res["addr"] != "edge.example.test" {
		t.Fatalf("unexpected candidate normalization: c1=%v c2=%v", c1Res, c2Res)
	}

	// 元数据更新 + 乐观 CAS 冲突 + 禁止 PATCH 直接改状态
	pBefore := s.Store.Ent.EdgePool.GetX(ctx, pid)
	mustJSON(t, admin, "PATCH", candPath+"/"+code2, map[string]any{"label": "入口二的新标签", "revision": pBefore.Revision}, 200)
	mustJSON(t, admin, "PATCH", candPath+"/"+code2, map[string]any{"label": "并发陈旧写入", "revision": pBefore.Revision}, 409)
	mustJSON(t, admin, "PATCH", candPath+"/"+code2, map[string]any{"state": "retired"}, 409)

	// 状态迁移矩阵、隔离计数递增、激活/退回清零与 recommend_retire
	transPath := candPath + "/" + code3 + "/transition"
	mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "proposed"}, 409)
	revNow := s.Store.Ent.EdgePool.GetX(ctx, pid).Revision
	mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "active", "expected_revision": revNow - 1}, 409)
	for round := 1; round <= 3; round++ {
		qRes := mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "quarantined", "reason": "probe_fail"}, 200)
		qCand := qRes["candidate"].(map[string]any)
		if qCand["quarantine_count"] != float64(round) {
			t.Fatalf("round %d quarantine_count=%v", round, qCand["quarantine_count"])
		}
		if round < 3 {
			mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "shadow", "reason": "retry"}, 200)
		} else {
			if qCand["recommend_retire"] != true {
				t.Fatalf("expected recommend_retire=true at quarantine_count=3: %v", qCand)
			}
			rRes := mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "retired", "reason": "too_many_failures"}, 200)
			if rRes["candidate"].(map[string]any)["state"] != "retired" {
				t.Fatalf("expected retired state: %v", rRes)
			}
			// 从 retired 不允许直接跳到 active
			mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "active"}, 409)
			// retired -> shadow 清零隔离次数并恢复为 shadow
			sRes := mustJSON(t, admin, "POST", transPath, map[string]any{"to_state": "shadow", "reason": "manual_retest"}, 200)
			if sRes["candidate"].(map[string]any)["quarantine_count"] != float64(0) {
				t.Fatalf("expected retired->shadow to reset quarantine_count: %v", sRes)
			}
		}
	}

	gid := int(g.id)
	cert := s.Store.Ent.Certificate.Create().SetName("test cert").SetDomain("origin.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	req := map[string]any{"gate_id": gid, "preset": "vless-grpc-tls", "cert_id": cert.ID, "port": 2053, "name": "入口节点", "skip_probe": true, "edge_mode": "edge+direct", "edge_pool_id": pid, "settings": map[string]any{"cdn_host": "cdn.example.test"}}
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", req, 200)
	nid := int(n["id"].(float64))
	if n["edge_mode"] != "edge+direct" || n["edge_pool_name"] != "线路池" {
		t.Fatalf("node view: %v", n)
	}
	if _, exists := n["edge_candidates"]; exists {
		t.Fatalf("node view must not embed edge_candidates: %v", n)
	}
	candList := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(nid)+"/edge-candidates", nil, 200)
	if candList["total"] != float64(3) || len(candList["edge_candidates"].([]any)) != 3 {
		t.Fatalf("node edge-candidates: %v", candList)
	}
	mustJSON(t, admin, "DELETE", path, nil, 409)
	preview := mustJSON(t, admin, "POST", path+"/delete-preview", nil, 200)
	if refs, ok := preview["referencing_nodes"].([]any); !ok || len(refs) != 1 || preview["can_delete"] != false {
		t.Fatalf("preview: %v", preview)
	}

	u := s.Store.Ent.User.Create().SetEmail("edge@test.example").SetPasswordHash("test").SetRole(user.RoleUser).SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("线路").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	l = s.Store.Ent.Link.Query().Where(link.IDEQ(l.ID)).OnlyX(ctx)
	if l.EdgeLinkTag == nil || len(*l.EdgeLinkTag) != 32 {
		t.Fatalf("expected link hook 32-hex edge_link_tag, got %v", l.EdgeLinkTag)
	}
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	creds := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l.ID), credential.NodeIDEQ(nid)).AllX(ctx)
	if len(creds) != 1 {
		t.Fatalf("expected 1 shared credential across all edge candidates, got %d", len(creds))
	}
	sharedCredID := creds[0].ID

	// 设 min_users=1 以便在当前小时稳定触发探索槽，覆盖 TopK(2 active) + explore(1 shadow) + 1 direct = 4 条常规路径（全部 Shadow=false）
	s.Store.Ent.EdgePool.UpdateOneID(pid).SetMinUsers(1).ExecX(ctx)
	paths, err := s.linkEntries(ctx, u, l)
	if err != nil || len(paths) != 4 {
		t.Fatalf("paths: %d %v", len(paths), err)
	}
	edgeSalt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil || edgeSalt == "" {
		t.Fatalf("EnsureEdgeRouteSalt failed: salt=%q err=%v", edgeSalt, err)
	}
	edgeDialSeen := map[string]bool{}
	seenShadowInOrder := false
	for _, line := range paths {
		if line.Shadow {
			t.Fatalf("Wave 2C explore entry must have Shadow=false, got %+v", line)
		}
		if line.EdgeCandidateCode == "" {
			continue
		}
		if line.EdgeCandidateCode == code3 {
			seenShadowInOrder = true
		} else if seenShadowInOrder {
			t.Fatalf("shadow candidate %s overtook active candidate %s in ordering: %+v", code3, line.EdgeCandidateCode, paths)
		}
		edgeDialSeen[line.EdgeCandidateCode] = true
		parsed, err := url.Parse(line.URI)
		_, wantPrefix := contracts.EdgeCandidateRoutePrefix(edgeSalt, int64(nid), line.EdgeCandidateCode, contracts.EdgeTransportGRPC)
		wantService := wantPrefix + *l.EdgeLinkTag
		if err != nil || parsed.Hostname() != line.Host || parsed.Query().Get("sni") != "cdn.example.test" ||
			parsed.Query().Get("authority") != "cdn.example.test" || parsed.Query().Get("serviceName") != wantService ||
			strings.HasPrefix(parsed.Query().Get("serviceName"), "w-") ||
			parsed.Query().Get("fp") != "chrome" || parsed.Query().Has("allowInsecure") {
			t.Fatalf("invalid gRPC edge output for %s: uri=%q wantService=%q err=%v", line.EdgeCandidateCode, line.URI, wantService, err)
		}
	}
	if !edgeDialSeen[code1] || !edgeDialSeen[code2] || !edgeDialSeen[code3] {
		t.Fatalf("missing expected candidate dial codes: %v", edgeDialSeen)
	}

	// 将其中一个 active 置为 quarantined，仅剩 1 个 active + 1 个 shadow(探索槽) + 1 direct = 3 条路径，且单共享凭据保留
	mustJSON(t, admin, "POST", candPath+"/"+code1+"/transition", map[string]any{"to_state": "quarantined", "reason": "down"}, 200)
	credsAfter := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l.ID), credential.NodeIDEQ(nid)).AllX(ctx)
	if len(credsAfter) != 1 || credsAfter[0].ID != sharedCredID {
		t.Fatalf("quarantining candidate broke shared credential: %+v", credsAfter)
	}
	paths, err = s.linkEntries(ctx, u, l)
	if err != nil || len(paths) != 3 {
		t.Fatalf("quarantined candidate still included in paths: %d %v", len(paths), err)
	}

	// 切换仅 edge 模式后保留单凭据、订阅不再输出 direct 路径
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nid), map[string]any{"edge_mode": "edge", "skip_probe": true}, 200)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	credsEdgeOnly := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l.ID), credential.NodeIDEQ(nid)).AllX(ctx)
	if len(credsEdgeOnly) != 1 || credsEdgeOnly[0].ID != sharedCredID {
		t.Fatalf("edge mode altered shared credential: %+v", credsEdgeOnly)
	}
	pathsEdgeOnly, err := s.linkEntries(ctx, u, l)
	if err != nil || len(pathsEdgeOnly) != 2 {
		t.Fatalf("edge mode paths = %d, want 2 (1 active + 1 shadow), err=%v", len(pathsEdgeOnly), err)
	}
	for _, p := range pathsEdgeOnly {
		if p.EdgeCandidateCode == "" {
			t.Fatalf("edge-only mode emitted direct path: %+v", p)
		}
	}

	view := s.nodeView(ctx, s.Store.Ent.Node.GetX(ctx, nid))
	if _, exists := view["edge_candidates"]; exists {
		t.Fatalf("nodeView must not embed edge_candidates: %v", view)
	}
	summary, ok := view["edge_summary"].(edgeCandidateSummary)
	if !ok || summary.Total != 3 {
		t.Fatalf("expected edge_summary with Total=3 in nodeView: %#v", view["edge_summary"])
	}
}

func TestEdgePoolMembershipRevisions(t *testing.T) {
	s, admin, n, from := edgeDraftFixture(t)
	ctx := t.Context()
	to := s.Store.Ent.EdgePool.Create().SetName("另一个优选池").SaveX(ctx)
	s.Store.Ent.EdgeCandidate.Create().SetPoolID(to.ID).SetCode("b0010001").SetAddr("104.16.2.2").SetLabel("备一").SetState(edgecandidate.StateActive).ExecX(ctx)
	path := "/api/v1/admin/nodes/" + itoa(n.ID)
	checkRevisions := func(fromRev, toRev int) {
		t.Helper()
		gotFrom := s.Store.Ent.EdgePool.GetX(ctx, from.ID).Revision
		gotTo := s.Store.Ent.EdgePool.GetX(ctx, to.ID).Revision
		if gotFrom != fromRev || gotTo != toRev {
			t.Fatalf("pool revisions = %d, %d; want %d, %d", gotFrom, gotTo, fromRev, toRev)
		}
	}
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "edge", "skip_probe": true}, 200)
	checkRevisions(from.Revision, to.Revision)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_pool_id": to.ID, "skip_probe": true}, 200)
	checkRevisions(from.Revision+1, to.Revision+1)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "off", "skip_probe": true}, 200)
	checkRevisions(from.Revision+1, to.Revision+2)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "edge", "edge_pool_id": to.ID, "skip_probe": true}, 200)
	checkRevisions(from.Revision+1, to.Revision+3)
	mustJSON(t, admin, "DELETE", path, nil, 204)
	checkRevisions(from.Revision+1, to.Revision+4)
}

func TestShareLinkCloudflareXHTTP(t *testing.T) {
	port := 8443
	n := &ent.Node{ID: 7, Port: &port, Network: "xhttp", Protocol: "vless", Security: "tls", Settings: map[string]any{"xhttp_path": "/t", "xhttp_mode": "stream-one", "xhttp-host": "cf.example.test"}}
	dial := subscriptionDial{server: "104.16.0.2", sni: "cf.example.test", path: "/w/7/a0010001/0123456789abcdef0123456789abcdef", stripPin: true}
	raw, err := shareLink(n, dial, &ent.Credential{UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9"}, "测试", nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Query().Get("host") != "cf.example.test" || parsed.Query().Get("mode") != "stream-one" ||
		parsed.Query().Get("path") != dial.path || strings.Contains(raw, "allowInsecure") {
		t.Fatalf("missing XHTTP options: %s (%v)", raw, err)
	}
	client, err := nodeClient(raw)
	if err != nil || client.XHTTP == nil || client.XHTTP.Host != "cf.example.test" || client.XHTTP.Path != dial.path {
		t.Fatalf("test client: %+v (%v)", client, err)
	}

	huNode := &ent.Node{ID: 8, Port: &port, Network: contracts.EdgeTransportHTTPUpgrade, Protocol: "vless", Security: "tls", Settings: map[string]any{"httpupgrade_path": "/hu"}}
	huDial := subscriptionDial{server: "104.16.0.3", sni: "hu.example.test", host: "hu.example.test", path: "/w/8/b0010001/0123456789abcdef0123456789abcdef", stripPin: true}
	huRaw, err := shareLink(huNode, huDial, &ent.Credential{UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9"}, "HU", nil)
	if err != nil {
		t.Fatal(err)
	}
	huParsed, err := url.Parse(huRaw)
	if err != nil || huParsed.Query().Get("type") != "httpupgrade" || huParsed.Query().Get("path") != huDial.path || strings.Contains(huRaw, "allowInsecure") {
		t.Fatalf("invalid httpupgrade output: %s (%v)", huRaw, err)
	}
}

func TestEdgeCandidateMultiPortLifecycleAndSubscriptionOutput(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()

	poolRes := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":              "多端口池",
		"min_users":         1,
		"auto_adopt_probed": true,
	}, 200)
	pid := int(poolRes["id"].(float64))
	if poolRes["auto_adopt_probed"] != true {
		t.Fatalf("expected auto_adopt_probed=true, got %v", poolRes["auto_adopt_probed"])
	}
	candPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/candidates"

	// 端口脏值与冲突校验
	mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10", "port": -1, "state": "active"}, 400)
	mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10", "port": 65536, "state": "active"}, 400)
	mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10:443", "port": 2053, "state": "active"}, 400)

	// 同 IP 不同端口允许共存；同 IP 同端口被唯一约束拒绝
	c0 := mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10", "state": "active"}, 200)
	c443 := mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10:443", "state": "active"}, 200)
	c2087 := mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10", "port": 2087, "label": "专用端口", "state": "active"}, 200)
	mustJSON(t, admin, "POST", candPath, map[string]any{"addr": "104.16.0.10", "port": 443, "state": "active"}, 409)
	if c0["port"] != float64(0) || c443["addr"] != "104.16.0.10" || c443["port"] != float64(443) || c443["label"] != "104.16.0.10:443" || c2087["port"] != float64(2087) {
		t.Fatalf("unexpected multi-port candidates: c0=%v c443=%v c2087=%v", c0, c443, c2087)
	}

	// 普通用户无权操作优选池/候选管理接口
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "norm@test.example", "password": "Passw0rd"}, 200)
	ordinary := login(t, s, "norm@test.example", "Passw0rd")
	ordinary.router = admin.router
	mustJSON(t, ordinary, "POST", candPath, map[string]any{"addr": "104.16.0.11"}, 403)

	// 创建兼容 node (2053) + 校验 VLESS 与 VMess 订阅输出及改端口后探测绑定失效
	cert := s.Store.Ent.Certificate.Create().SetName("edge cert").SetDomain("origin.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(g.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2053,
		"name":         "多端口实验",
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": pid,
		"settings":     map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/wsp"},
	}, 200)
	nid := int(nRes["id"].(float64))

	u := s.Store.Ent.User.Create().SetEmail("edgeport@test.example").SetPasswordHash("test").SetRole(user.RoleUser).SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("主线").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	entries, err := s.linkEntries(ctx, u, l)
	if err != nil || len(entries) != 3 {
		t.Fatalf("expected 3 multi-port entries, got %d (%v)", len(entries), err)
	}
	portsByCode := map[string]int{}
	for _, e := range entries {
		parsed, pErr := url.Parse(e.URI)
		if pErr != nil {
			t.Fatalf("parse uri %q: %v", e.URI, pErr)
		}
		portsByCode[e.EdgeCandidateCode] = e.Port
		if e.EdgeCandidateCode == c0["code"].(string) && parsed.Port() != "2053" {
			t.Fatalf("port=0 candidate should follow node port 2053, got uri=%s", e.URI)
		}
		if e.EdgeCandidateCode == c443["code"].(string) && parsed.Port() != "443" {
			t.Fatalf("port=443 candidate should emit :443, got uri=%s", e.URI)
		}
		if e.EdgeCandidateCode == c2087["code"].(string) && parsed.Port() != "2087" {
			t.Fatalf("port=2087 candidate should emit :2087, got uri=%s", e.URI)
		}
	}
	if portsByCode[c0["code"].(string)] != 2053 || portsByCode[c443["code"].(string)] != 443 || portsByCode[c2087["code"].(string)] != 2087 {
		t.Fatalf("unexpected entry ports: %v", portsByCode)
	}

	// 验证 VMess 链接 JSON 里的 port 也跟随候选 port=443
	nPort := 2053
	vmNode := &ent.Node{ID: nid, Port: &nPort, Network: "ws", Protocol: "vmess", Security: "tls", Settings: map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/vm"}}
	vmRaw, err := shareLink(vmNode, subscriptionDial{server: "104.16.0.10", port: 443, sni: "cdn.example.test", host: "cdn.example.test", path: "/s/abc/"}, &ent.Credential{UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9"}, "VM443", nil)
	if err != nil {
		t.Fatal(err)
	}
	vmJSON, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(vmRaw, "vmess://"))
	if err != nil {
		t.Fatal(err)
	}
	var vmDoc map[string]string
	if err := json.Unmarshal(vmJSON, &vmDoc); err != nil || vmDoc["port"] != "443" {
		t.Fatalf("expected vmess port 443, got %s (%v)", vmJSON, err)
	}

	// 校验 edgeTestBinding 在修改候选端口后失效缓存
	nRow := s.Store.Ent.Node.GetX(ctx, nid)
	cRow443 := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.CodeEQ(c443["code"].(string))).OnlyX(ctx)
	bBefore := edgeTestBinding(nRow, cRow443, "base-fp")
	mustJSON(t, admin, "PATCH", candPath+"/"+c443["code"].(string), map[string]any{"port": 8443}, 200)
	cRow8443 := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.CodeEQ(c443["code"].(string))).OnlyX(ctx)
	if cRow8443.Port != 8443 || edgeTestBinding(nRow, cRow8443, "base-fp") == bBefore {
		t.Fatalf("expected candidate port change to update port and invalidate edgeTestBinding")
	}
}

func TestCreateHTTPUpgradeEdgeNode(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()

	poolRes := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":      "HTTPUpgrade测试池",
		"min_users": 1,
	}, 200)
	pid := int(poolRes["id"].(float64))
	candPath := "/api/v1/admin/edge-pools/" + itoa(pid) + "/candidates"
	candRes := mustJSON(t, admin, "POST", candPath, map[string]any{
		"addr":  "104.16.0.44",
		"port":  2087,
		"state": "active",
	}, 200)
	candCode := candRes["code"].(string)

	cert := s.Store.Ent.Certificate.Create().
		SetName("hu-cert").
		SetDomain("hu-origin.example.test").
		SetSource(certificate.SourceUpload).
		SetCertPem("").
		SetKeyPem("").
		SetNotAfter(time.Now().Add(time.Hour)).
		SaveX(ctx)

	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(g.id),
		"preset":       "vless-httpupgrade-tls",
		"cert_id":      cert.ID,
		"port":         2087,
		"name":         "HTTPUpgrade优选节点",
		"skip_probe":   true,
		"edge_mode":    "edge+direct",
		"edge_pool_id": pid,
		"settings": map[string]any{
			"httpupgrade_path": "/hu-bench",
			"httpupgrade_host": "cdn.example.test",
			"cdn_host":         "cdn.example.test",
		},
	}, 200)
	nid := int64(nRes["id"].(float64))

	gateRow := s.Store.Ent.Gate.GetX(ctx, int(g.id))
	cfg, err := s.compileGateConfig(ctx, gateRow)
	if err != nil {
		t.Fatalf("compileGateConfig: %v", err)
	}
	salt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix, _ := contracts.EdgeCandidateRoutePrefix(salt, nid, candCode, contracts.EdgeTransportHTTPUpgrade)

	var foundCandRoute, foundDirectRoute bool
	var backendPort int
	for _, ln := range cfg.EdgeFront.Listeners {
		if ln.Port != 2087 {
			continue
		}
		for _, rt := range ln.Routes {
			if rt.NodeID != nid || rt.Transport != contracts.EdgeTransportHTTPUpgrade {
				continue
			}
			if rt.OrigPath != "/hu-bench" {
				t.Fatalf("expected OrigPath /hu-bench, got %q", rt.OrigPath)
			}
			backendPort = rt.BackendPort
			if rt.Direct {
				foundDirectRoute = true
			} else if rt.CandidateCode == candCode && rt.PathPrefix == wantPrefix {
				foundCandRoute = true
			}
		}
	}
	if !foundCandRoute || !foundDirectRoute || backendPort <= 0 {
		t.Fatalf("missing httpupgrade EdgeFront routes: cand=%v direct=%v backendPort=%d", foundCandRoute, foundDirectRoute, backendPort)
	}

	certDir := t.TempDir()
	for _, ext := range []string{".crt", ".key"} {
		if err := os.WriteFile(filepath.Join(certDir, itoa(cert.ID)+ext), []byte("placeholder"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	built, err := kernelconf.Build(cfg, kernelconf.Options{CertDir: certDir, Now: time.Now()})
	if err != nil {
		t.Fatalf("kernelconf.Build: %v", err)
	}
	var sbDoc map[string]any
	if err := json.Unmarshal([]byte(built.Singbox), &sbDoc); err != nil {
		t.Fatalf("unmarshal built sing-box json: %v", err)
	}
	inbounds, _ := sbDoc["inbounds"].([]any)
	var matchedBackend bool
	for _, item := range inbounds {
		ib, _ := item.(map[string]any)
		p, _ := ib["listen_port"].(float64)
		if int(p) != backendPort {
			continue
		}
		if ib["listen"] != "127.0.0.1" {
			t.Fatalf("backend inbound listen = %v, want 127.0.0.1", ib["listen"])
		}
		tr, _ := ib["transport"].(map[string]any)
		if tr["type"] != "httpupgrade" {
			t.Fatalf("backend inbound transport type = %v, want httpupgrade", tr["type"])
		}
		if tr["path"] != "/hu-bench" || tr["host"] != "cdn.example.test" {
			t.Fatalf("unexpected backend httpupgrade transport: %+v", tr)
		}
		matchedBackend = true
	}
	if !matchedBackend {
		t.Fatalf("backend inbound on port %d not found in built sing-box config", backendPort)
	}
	if tag := nodeShortTransportTag(s.Store.Ent.Node.GetX(ctx, int(nid))); tag != "HTTPUpgrade" {
		t.Fatalf("nodeShortTransportTag(httpupgrade) = %q, want HTTPUpgrade", tag)
	}
}

func TestEdgeDraftAutoAdoptProbedPortAndRollback(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()

	poolRes := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{
		"name":              "AI草稿参数验证池",
		"min_users":         1,
		"auto_adopt_probed": false,
	}, 200)
	pid := int(poolRes["id"].(float64))
	c443 := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates", map[string]any{"addr": "104.16.0.99", "port": 443, "state": "active"}, 200)
	c2053 := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates", map[string]any{"addr": "104.16.0.99", "port": 2053, "state": "active"}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid)+"/candidates", map[string]any{"addr": "104.16.0.100", "port": 443, "state": "active"}, 200)

	cert := s.Store.Ent.Certificate.Create().SetName("draft cert").SetDomain("draft.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "vless-ws-tls", "cert_id": cert.ID, "port": 2053, "name": "DraftEdge", "skip_probe": true,
		"edge_mode": "edge+direct", "edge_pool_id": pid, "settings": map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/w"},
	}, 200)
	nid := int(nRes["id"].(float64))

	// 1. edge.pool.update_policy 的 auto_adopt_probed 放行并落库（经 admin_chat draft_edge_change），且 modelEdgePools 透出
	poolsSummaryRaw, err := s.modelEdgePools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	poolItems := poolsSummaryRaw.(map[string]any)["items"].([]map[string]any)
	if poolItems[0]["auto_adopt_probed"] != false {
		t.Fatalf("expected modelEdgePools auto_adopt_probed=false, got %v", poolItems[0]["auto_adopt_probed"])
	}

	m := &mcpServer{webToken: randomToken(32)}
	h := s.mcpHandler(m)
	out, failed := toolText(t, h, m.webToken, "draft_edge_change", map[string]any{
		"explain":           "启用批量实测自动转灰度",
		"action":            "edge.pool.update_policy",
		"edge_pool_id":      pid,
		"auto_adopt_probed": true,
		"dry_run":           false,
	})
	if failed {
		t.Fatalf("draft_edge_change(update_policy auto_adopt_probed) failed: %s", out)
	}
	var d1 struct {
		ID string `json:"draft_id"`
	}
	if err := json.Unmarshal([]byte(out), &d1); err != nil || d1.ID == "" {
		t.Fatalf("parse draft_id: %v (%s)", err, out)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d1.ID+"/apply", map[string]any{}, 200)
	if pAfter := s.Store.Ent.EdgePool.Query().Where(edgepool.IDEQ(pid)).OnlyX(ctx); !pAfter.AutoAdoptProbed {
		t.Fatalf("expected AutoAdoptProbed=true after apply")
	}

	// 2. 验证 rollback 会把 AutoAdoptProbed 还原回 true（单草稿每池限调一次：用第二个池子 adopt 失败触发整份草稿倒序回滚）
	pool2Res := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools", map[string]any{"name": "回滚对照池", "min_users": 1}, 200)
	pid2 := int(pool2Res["id"].(float64))
	mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pid2)+"/candidates", map[string]any{"addr": "104.16.0.102", "port": 443, "state": "active"}, 200)
	n2Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "vless-ws-tls", "cert_id": cert.ID, "port": 2083, "name": "DraftEdge2", "skip_probe": true,
		"edge_mode": "edge+direct", "edge_pool_id": pid2, "settings": map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/w2"},
	}, 200)
	nid2 := int(n2Res["id"].(float64))

	stubDeployedProbe(t, s, func(_ context.Context, _ nodeprobe.Options) (nodeprobe.Result, error) {
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "not_applicable"}}, nil
	})
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": opsJudge(t, "suspicious").URL, "model": "observer"})
	nRow := s.Store.Ent.Node.GetX(ctx, nid)
	c443Row := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.CodeEQ(c443["code"].(string))).OnlyX(ctx)
	seedEdgeDraftProbe(t, s, nRow, c443Row, "failed", 0)
	_ = nid

	// 第1步把 pid 的 auto_adopt_probed 改回 false，第2步对 pid2 adopt 必因复测失败触发回滚 -> pid.AutoAdoptProbed 应恢复为 true
	d2, err := s.submitActionDraft(ctx, DraftOriginJudgeRemediation, "测试 update_policy 回滚", []DraftStep{
		{Action: "edge.pool.update_policy", Args: map[string]any{"edge_pool_id": float64(pid), "auto_adopt_probed": false}},
		{Action: "edge.pool.adopt_candidate", Args: map[string]any{"edge_pool_id": float64(pid2), "node_id": float64(nid2), "addr": "104.16.0.101", "state": "active"}},
	})
	if err != nil {
		t.Fatalf("submitActionDraft: %v", err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d2.ID+"/apply", map[string]any{}, 422)
	if pRolledBack := s.Store.Ent.EdgePool.Query().Where(edgepool.IDEQ(pid)).OnlyX(ctx); !pRolledBack.AutoAdoptProbed {
		t.Fatalf("expected AutoAdoptProbed restored to true after rollback")
	}

	// 3. retire_candidate 传 port 区分同 IP 多端口候选（不报歧义冲突，精确退役 2053 端口）
	out3, failed3 := toolText(t, h, m.webToken, "draft_edge_change", map[string]any{
		"explain":      "精确退役 2053 端口候选",
		"action":       "edge.pool.retire_candidate",
		"edge_pool_id": pid,
		"addr":         "104.16.0.99",
		"port":         2053,
		"dry_run":      false,
	})
	if failed3 {
		t.Fatalf("retire_candidate with port failed: %s", out3)
	}
	var d3 struct {
		ID string `json:"draft_id"`
	}
	if err := json.Unmarshal([]byte(out3), &d3); err != nil || d3.ID == "" {
		t.Fatalf("parse d3: %v (%s)", err, out3)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d3.ID+"/apply", map[string]any{}, 200)
	if c2053After := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.CodeEQ(c2053["code"].(string))).OnlyX(ctx); c2053After.State != edgecandidate.StateRetired {
		t.Fatalf("expected 2053 candidate retired, got %s", c2053After.State)
	}
	if c443After := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pid), edgecandidate.CodeEQ(c443["code"].(string))).OnlyX(ctx); c443After.State != edgecandidate.StateActive {
		t.Fatalf("expected 443 sibling candidate preserved as active, got %s", c443After.State)
	}
}

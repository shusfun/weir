package center

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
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
	if n["edge_mode"] != "edge+direct" || n["edge_pool_name"] != "线路池" || len(n["edge_candidates"].([]any)) != 3 {
		t.Fatalf("node view: %v", n)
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
	if _, ok := view["edge_candidates"].([]gin.H); !ok {
		t.Fatalf("expected []gin.H edge_candidates in nodeView: %T", view["edge_candidates"])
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

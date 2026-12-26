package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/packages/laya"
)

func TestRejudgeRegistryKeepsExistingBranches(t *testing.T) {
	for _, action := range []string{"kernel.restart", "host.repair", "defense.block", "edge.enable", "edge.pool.adopt_candidate", "edge.pool.update_policy", "edge.pool.retire_candidate"} {
		d := &Draft{Steps: []DraftStep{{Action: action}}}
		judge := judgeForDraft(d)
		want := "gate.kernel"
		if strings.HasPrefix(action, "edge.") {
			want = "edge.bucket"
		}
		if judge.observation != want || judge.current == nil || judge.retest == nil {
			t.Fatalf("%s: %+v", action, judge)
		}
	}
	s := new(Server)
	if reason, blocked := s.retestOpsDraft(t.Context(), &Draft{Steps: []DraftStep{{Action: "defense.block"}}}); reason != "" || blocked {
		t.Fatal(reason, blocked)
	}
	if fresh, err := s.freshDNSStatus(t.Context(), &Draft{Steps: []DraftStep{{Action: "host.repair", Args: map[string]any{"key": "net.core.default_qdisc"}}}}); err != nil || fresh != "" {
		t.Fatal(fresh, err)
	}
}

func TestEdgeDraftEnableKeepsDirectAndRestoresOnUnknown(t *testing.T) {
	for _, tc := range []struct {
		name        string
		origin      DraftOrigin
		probeResult string
		wantStatus  int
		withLaya    bool
	}{
		{name: "ops_passed", origin: DraftOriginOpsAnalysis, probeResult: "passed", wantStatus: 200, withLaya: true},
		{name: "ops_unknown_rollback", origin: DraftOriginOpsAnalysis, probeResult: "unknown", wantStatus: 422, withLaya: true},
		{name: "admin_chat_skips_laya", origin: DraftOriginAdminChat, probeResult: "passed", wantStatus: 200, withLaya: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, admin, n, pool := edgeDraftFixture(t)
			ctx := t.Context()
			n = n.Update().SetEdgeMode("off").ClearEdgePoolID().SetSettings(map[string]any{"grpc_service_name": "weir"}).SaveX(ctx)
			g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
			binding, err := s.nodeTestBinding(ctx, n, g, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.storeNodeTest(ctx, n.ID, nodeTestResult{At: time.Now(), Binding: binding, Status: "failed", External: "failed", TCP: nodeprobe.Check{Status: "failed"}}); err != nil {
				t.Fatal(err)
			}
			if tc.withLaya {
				model := opsLaya(t, "suspicious")
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
			}
			stubDeployedProbe(t, s, func(_ context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
				if opt.Client.Proxies[0]["servername"] != "cdn.example.test" {
					t.Error("probe did not use Cloudflare hostname")
				}
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: tc.probeResult, LatencyMS: 11}, UDP: nodeprobe.Check{Status: "passed"}}, nil
			})
			d, err := s.submitActionDraft(ctx, tc.origin, "验证直连故障后的优选路径", []DraftStep{{Action: "edge.enable", Args: map[string]any{"node_id": float64(n.ID), "edge_pool_id": float64(pool.ID), "cdn_host": "cdn.example.test"}}})
			if err != nil {
				t.Fatal(err)
			}
			mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, tc.wantStatus)
			current := s.Store.Ent.Node.GetX(ctx, n.ID)
			if tc.wantStatus == 200 && (current.EdgeMode != "edge+direct" || current.EdgePoolID == nil || *current.EdgePoolID != pool.ID) {
				t.Fatal("did not retain direct route", current.EdgeMode, current.EdgePoolID)
			}
			if tc.wantStatus == 422 && (current.EdgeMode != "off" || current.EdgePoolID != nil || current.Settings["cdn_host"] != nil) {
				t.Fatal("did not restore node", current.EdgeMode, current.EdgePoolID)
			}
		})
	}
}

func edgeDraftFixture(t *testing.T) (*Server, *testClient, *ent.Node, *ent.EdgePool) {
	t.Helper()
	s, admin, n := readyDeployedNode(t, "vless-reality")
	ctx := t.Context()
	pool := s.Store.Ent.EdgePool.Create().SetName("优选池").SaveX(ctx)
	s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010001").SetAddr("104.16.1.2").SetLabel("一").SetState(edgecandidate.StateActive).SaveX(ctx)
	s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010002").SetAddr("104.16.1.3").SetLabel("二").SetState(edgecandidate.StateActive).SaveX(ctx)
	n = n.Update().SetPort(2053).SetNetwork("grpc").SetSecurity("tls").SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir"}).SaveX(ctx)
	s.Store.Ent.Gate.UpdateOneID(n.GateID).SetKernelsRunning(map[string]string{"xray": "26.3.27"}).ExecX(ctx)
	return s, admin, n, pool
}

func seedEdgeDraftProbe(t *testing.T, s *Server, n *ent.Node, c *ent.EdgeCandidate, status string, latency int64) {
	t.Helper()
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	binding, err := s.nodeTestBinding(ctx, n, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := nodeTestResult{At: time.Now(), Binding: binding, Status: status, External: status, TCP: nodeprobe.Check{Status: status, LatencyMS: latency}, UDP: nodeprobe.Check{Status: "not_applicable"}}
	if err := s.saveCandidateNodeTest(ctx, n, c, r); err != nil {
		t.Fatal(err)
	}
}

func TestEdgeDraftChangeDryRunConfirmAndRollback(t *testing.T) {
	for _, scenario := range []string{"retire", "adopt", "update_policy", "retest_failed", "rollback_conflict", "new_member", "stale", "disabled_laya", "disabled_laya_retest_failed"} {
		t.Run(scenario, func(t *testing.T) {
			s, admin, n, pool := edgeDraftFixture(t)
			ctx := t.Context()
			if scenario != "disabled_laya" && scenario != "disabled_laya_retest_failed" {
				model := opsLaya(t, "suspicious")
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
			}
			cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
			if err != nil || len(cands) != 2 {
				t.Fatal(cands, err)
			}
			seedEdgeDraftProbe(t, s, n, cands[0], "failed", 0)
			probes := make(chan string, 5)
			newNodeIDs := make(chan int, 1)
			stubDeployedProbe(t, s, func(ctx context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
				addr, _ := opt.Client.Proxies[0]["server"].(string)
				probes <- addr
				if scenario == "rollback_conflict" {
					s.Store.Ent.EdgePool.UpdateOneID(pool.ID).SetName("管理员同时修改").AddRevision(1).ExecX(ctx)
				}
				if scenario == "new_member" {
					cert := s.Store.Ent.Certificate.Create().SetName("test cert").SetDomain("origin.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
					created := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": n.GateID, "preset": "vless-grpc-tls", "cert_id": cert.ID, "port": 8443, "name": "复测期间新绑定", "skip_probe": true,
						"edge_mode": "edge+direct", "edge_pool_id": pool.ID, "settings": map[string]any{"cdn_host": "cdn.example.test"}}, 200)
					newNodeIDs <- int(created["id"].(float64))
				}
				if scenario == "retest_failed" || scenario == "rollback_conflict" || scenario == "new_member" || scenario == "disabled_laya_retest_failed" {
					return nodeprobe.Result{TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "not_applicable"}}, nil
				}
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 9}, UDP: nodeprobe.Check{Status: "passed"}}, nil
			})
			m := &mcpServer{webToken: randomToken(32)}
			h := s.mcpHandler(m)
			stats, failed := toolText(t, h, m.webToken, "edge_entry_stats", map[string]any{"node_id": n.ID, "candidate_code": cands[0].Code})
			if failed || !strings.Contains(stats, `"p90_bps": null`) || !strings.Contains(stats, `"status": "failed"`) || strings.Contains(stats, "cdn.example.test") {
				t.Fatal(stats)
			}
			layaTok := randomHex(32)
			layaTrace := randomHex(16)
			layaGrant := securityRunGrant{RunID: randomHex(16), TraceID: layaTrace, Until: time.Now().Add(time.Minute), Observation: true, Point: "edge.bucket"}
			if err := s.Store.KV.Set(ctx, "security-run:"+digest(layaTok), mustString(layaGrant), time.Minute); err != nil {
				t.Fatal(err)
			}
			args := map[string]any{"explain": "入口连续失败，调整候选池策略", "action": "edge.pool.retire_candidate", "node_id": n.ID, "edge_pool_id": pool.ID, "candidate_code": cands[0].Code}
			switch scenario {
			case "adopt", "retest_failed", "rollback_conflict", "new_member", "disabled_laya_retest_failed":
				args = map[string]any{"explain": "采纳健康新候选替换失效入口", "action": "edge.pool.adopt_candidate", "node_id": n.ID, "edge_pool_id": pool.ID, "addr": "104.16.1.4", "state": "active"}
			case "update_policy":
				args = map[string]any{"explain": "放宽入口池策略参数", "action": "edge.pool.update_policy", "node_id": n.ID, "edge_pool_id": pool.ID, "top_k": 4, "min_users": 5}
			}
			preview, failed := toolText(t, h, layaTok, "draft_edge_change", args)
			if failed || !strings.Contains(preview, `"dry_run": true`) || strings.Contains(preview, "draft_id") {
				t.Fatal(preview)
			}
			if d, _ := s.pendingDrafts(ctx); len(d) != 0 || s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision != pool.Revision {
				t.Fatal("dry run mutated state")
			}
			args["dry_run"] = false
			text, failed := toolText(t, h, layaTok, "draft_edge_change", args)
			var proposed struct {
				ID string `json:"draft_id"`
			}
			if failed || json.Unmarshal([]byte(text), &proposed) != nil || proposed.ID == "" {
				t.Fatal(text)
			}
			draft, err := s.loadDraft(ctx, proposed.ID)
			gotCands, _ := s.nodeEdgeCandidates(ctx, pool.ID)
			if err != nil || draft.Origin != DraftOriginLayaRemediation || draft.Steps[0].EdgeBefore == nil || draft.Steps[0].EdgeBefore.PoolRevision != pool.Revision || gotCands[0].State != edgecandidate.StateActive {
				t.Fatalf("proposal invalid or did not preserve applied config: draft=%+v err=%v", draft, err)
			}
			path := "/api/v1/admin/ai/drafts/" + proposed.ID + "/apply"
			anon := &testClient{t: t, router: s.Router()}
			if resp := anon.do("POST", path, nil, nil); resp.Code != 401 {
				t.Fatalf("unauthenticated confirmation: %d", resp.Code)
			}
			want := 200
			switch scenario {
			case "stale":
				s.Store.Ent.EdgePool.UpdateOneID(pool.ID).AddRevision(1).ExecX(ctx)
				want = 409
			case "retest_failed", "rollback_conflict", "new_member", "disabled_laya_retest_failed":
				want = 422
			}
			out := mustJSON(t, admin, "POST", path, map[string]any{}, want)
			actual := s.Store.Ent.EdgePool.GetX(ctx, pool.ID)
			actualCands, _ := s.nodeEdgeCandidates(ctx, pool.ID)
			if want == 409 {
				if len(probes) != 0 || actualCands[0].State != edgecandidate.StateActive {
					t.Fatal("blocked draft reached execution")
				}
				return
			}
			if scenario == "update_policy" {
				if len(probes) != 0 || actual.Revision != pool.Revision+1 || actual.TopK != 4 || actual.MinUsers != 5 || out["ops_status"] != "applied" {
					t.Fatalf("update_policy unexpected: probes=%d actual=%+v out=%v", len(probes), actual, out)
				}
				return
			}
			wantAddr := "104.16.1.4"
			if scenario == "retire" || scenario == "disabled_laya" {
				wantAddr = "104.16.1.3"
			}
			if len(probes) != 1 || <-probes != wantAddr {
				t.Fatal("wrong entry retested")
			}
			switch scenario {
			case "retest_failed", "disabled_laya_retest_failed":
				if actual.Revision <= pool.Revision || len(actualCands) != 2 || !strings.Contains(jsonText(out), "rolled_back") {
					t.Fatal(actualCands, out)
				}
				if scenario == "disabled_laya_retest_failed" && !strings.Contains(jsonText(out), "Laya 未启用，由管理员确认并执行后复测") {
					t.Fatalf("missing Laya-skipped note on rollback: %v", out)
				}
			case "rollback_conflict":
				if actual.Name != "管理员同时修改" || !strings.Contains(jsonText(out), "rollback_failed") {
					t.Fatal(actual.Name, out)
				}
			case "new_member":
				if actual.Revision <= pool.Revision || len(actualCands) != 3 || actualCands[2].Addr != wantAddr || actualCands[2].State != edgecandidate.StateActive || !strings.Contains(jsonText(out), "rollback_failed") || !strings.Contains(jsonText(out), errEdgeDraftStale.Error()) {
					t.Fatal(actualCands, out)
				}
				newNode := s.Store.Ent.Node.GetX(ctx, <-newNodeIDs)
				if edgeMembershipPoolID(newNode) != pool.ID {
					t.Fatal("new member lost its pool", newNode.ID)
				}
			case "retire", "disabled_laya":
				if actual.Revision != pool.Revision+1 || actualCands[0].State != edgecandidate.StateRetired || out["ops_status"] != "applied" {
					t.Fatal(actualCands, out)
				}
				if scenario == "disabled_laya" {
					a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("ai.apply")).OnlyX(ctx)
					if a.Detail["rejudge_note"] != "Laya 未启用，由管理员确认并执行后复测" {
						t.Fatalf("missing rejudge_note in audit: %v", a.Detail)
					}
				}
			case "adopt":
				if actual.Revision != pool.Revision+1 || len(actualCands) != 3 || actualCands[2].Addr != wantAddr || actualCands[2].State != edgecandidate.StateActive || out["ops_status"] != "applied" {
					t.Fatal(actualCands, out)
				}
			}
		})
	}
}

func TestEdgeImprovedCriteriaAndStandbyEvidenceView(t *testing.T) {
	int64Ptr := func(v int64) *int64 { return &v }
	floatPtr := func(v float64) *float64 { return &v }

	// 1. 统一 edgeCandidateImproved 分支
	if edgeCandidateImproved(edgePathEvidence{Status: "failed"}, edgePathEvidence{Status: "failed"}, nil) {
		t.Fatal("failed->failed must not count as improved")
	}
	if !edgeCandidateImproved(edgePathEvidence{Status: "failed"}, edgePathEvidence{Status: "passed", Latency: int64Ptr(120)}, nil) {
		t.Fatal("failed->passed recovery must count as improved")
	}
	if !edgeCandidateImproved(
		edgePathEvidence{Status: "passed", Latency: int64Ptr(40), ProbeBps: floatPtr(100_000)},
		edgePathEvidence{Status: "passed", Latency: int64Ptr(50), ProbeBps: floatPtr(250_000)},
		nil,
	) {
		t.Fatal("higher measured probe_bps must win when both sides report bandwidth")
	}
	if edgeCandidateImproved(
		edgePathEvidence{Status: "passed", Latency: int64Ptr(40), ProbeBps: floatPtr(300_000)},
		edgePathEvidence{Status: "passed", Latency: int64Ptr(30), ProbeBps: floatPtr(200_000)},
		nil,
	) {
		t.Fatal("lower probe_bps must fail even if TCP latency dropped")
	}
	if !edgeCandidateImproved(edgePathEvidence{Status: "passed", Latency: int64Ptr(80)}, edgePathEvidence{Status: "passed", Latency: int64Ptr(60)}, nil) {
		t.Fatal("lower latency must improve when probe_bps is absent")
	}
	if edgeCandidateImproved(edgePathEvidence{Status: "passed", Latency: int64Ptr(80)}, edgePathEvidence{Status: "passed", Latency: int64Ptr(80)}, nil) {
		t.Fatal("equal latency must not count as improved")
	}
	if !edgeCandidateImproved(edgePathEvidence{Status: "passed", Latency: nil}, edgePathEvidence{Status: "passed", Latency: int64Ptr(50)}, int64Ptr(50)) {
		t.Fatal("unknown baseline must compare <= peerMedianLatency")
	}
	if edgeCandidateImproved(edgePathEvidence{Status: "passed", Latency: nil}, edgePathEvidence{Status: "passed", Latency: int64Ptr(51)}, int64Ptr(50)) {
		t.Fatal("slower than peerMedianLatency must fail when baseline latency unknown")
	}

	// 2. shadow 候选证据、attachEdgeView 与脱敏 cf_dns_hostname
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	token, err := s.Crypto.Encrypt("test-only-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "z1", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{n.GateID: {GateID: n.GateID, Hostname: "edge-secret-host-1.example.test", RecordID: "r1", Type: "A", IP: "8.8.8.8"}},
	}); err != nil {
		t.Fatal(err)
	}
	// 将第2个候选置为 shadow 并写入探测结果
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands) != 2 {
		t.Fatal(cands, err)
	}
	cands[1] = cands[1].Update().SetState(edgecandidate.StateShadow).SaveX(ctx)
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	base, err := s.nodeTestBinding(ctx, n, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveCandidateNodeTest(ctx, n, cands[0], nodeTestResult{
		Binding: base, Status: "passed", External: "passed",
		TCP: nodeprobe.Check{Status: "passed", LatencyMS: 90, Bytes: 4096},
		UDP: nodeprobe.Check{Status: "passed"}, At: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveCandidateNodeTest(ctx, n, cands[1], nodeTestResult{
		Binding: base, Status: "passed", External: "passed",
		TCP: nodeprobe.Check{Status: "passed", LatencyMS: 22, Bytes: 40960},
		UDP: nodeprobe.Check{Status: "passed"}, At: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	ev, err := s.edgeEntryStats(ctx, n.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if ev.PeerMedianLatency == nil || *ev.PeerMedianLatency != 90 {
		t.Fatalf("PeerMedianLatency = %v, want 90 (from active candidate excluding shadow)", ev.PeerMedianLatency)
	}
	if strings.Contains(ev.CFDNSHostname, "edge-secret-host-1.example.test") || !strings.Contains(ev.CFDNSHostname, "<redacted:") {
		t.Fatalf("CFDNSHostname not properly masked: %q", ev.CFDNSHostname)
	}
	if len(ev.Entries) != 2 || !ev.Entries[1].Shadow || ev.Entries[1].Enabled || ev.Entries[1].Status != "passed" || ev.Entries[1].Latency == nil || *ev.Entries[1].Latency != 22 {
		t.Fatalf("shadow evidence missing in edgeEntryStats: %+v", ev.Entries)
	}
	nodeDetail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID), nil, 200)
	if _, exists := nodeDetail["edge_candidates"]; exists {
		t.Fatalf("node detail must not embed edge_candidates")
	}
	candDetail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID)+"/edge-candidates", nil, 200)
	viewCands := candDetail["edge_candidates"].([]any)
	shadowView := viewCands[1].(map[string]any)
	if shadowView["state"] != "shadow" || shadowView["probe_status"] != "passed" || shadowView["probe_latency_ms"] != float64(22) || shadowView["probe_bps"] == nil {
		t.Fatalf("listNodeEdgeCandidates did not expose shadow probe details: %v", shadowView)
	}
}

func fakeLayaByPoint(t *testing.T, defenseChoice, edgeChoice string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/api/version"):
			_ = json.NewEncoder(w).Encode(map[string]string{"version": strings.TrimPrefix(laya.OllayaVersion, "v")})
		case strings.Contains(r.URL.Path, "/api/show"):
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
		default:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			raw := jsonText(body)
			choice := defenseChoice
			if strings.Contains(raw, "edge_pool_id") || strings.Contains(raw, "k-anonymous bucket") {
				choice = edgeChoice
			}
			conf := 0.9
			if choice == "unknown" {
				choice, conf = "suspicious", 0.4
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"category": map[string]any{"choice": choice, "confidence": conf}}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHeterogeneousDraftGroupedRejudgeAndRollback(t *testing.T) {
	for _, scenario := range []string{"group_blocked", "retest_rolls_back_all"} {
		t.Run(scenario, func(t *testing.T) {
			s, admin, n, pool := edgeDraftFixture(t)
			ctx := t.Context()
			cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
			if err != nil || len(cands) != 2 {
				t.Fatal(cands, err)
			}
			seedEdgeDraftProbe(t, s, n, cands[0], "failed", 0)

			ev := &SecurityEvent{ID: 701, Kind: "auth_burst", Failures: 12, SourceIP: "198.51.100.45", Status: "analyzing", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
			if err := s.saveEvent(ctx, ev); err != nil {
				t.Fatal(err)
			}
			blockKey := blockPrefix + digest(ev.SourceIP)

			edgeVerdict := "suspicious"
			if scenario == "group_blocked" {
				edgeVerdict = "normal"
			}
			layaSrv := fakeLayaByPoint(t, "suspicious", edgeVerdict)
			saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})

			stubDeployedProbe(t, s, func(_ context.Context, _ nodeprobe.Options) (nodeprobe.Result, error) {
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "not_applicable"}}, nil
			})

			d, err := s.submitActionDraft(ctx, DraftOriginOpsAnalysis, "同时封禁异常来源并退役失效优选候选", []DraftStep{
				{Action: "defense.block", Args: map[string]any{"event_id": float64(ev.ID), "minutes": float64(15)}},
				{Action: "edge.pool.retire_candidate", Args: map[string]any{"node_id": float64(n.ID), "edge_pool_id": float64(pool.ID), "candidate_code": cands[0].Code}},
			})
			if err != nil {
				t.Fatalf("submitActionDraft failed: %v", err)
			}

			path := "/api/v1/admin/ai/drafts/" + d.ID + "/apply"
			if scenario == "group_blocked" {
				out := mustJSON(t, admin, "POST", path, map[string]any{}, 409)
				errObj, _ := out["error"].(map[string]any)
				if errObj["ops_status"] != "blocked" {
					t.Fatalf("expected error.ops_status=blocked, got %v", out)
				}
				if _, exists, _ := s.Store.KV.Get(ctx, blockKey); exists {
					t.Fatalf("defense.block ran despite edge group being blocked")
				}
				curEv, err := s.loadEvent(ctx, ev.ID)
				if err != nil || curEv.Status != "drafted" {
					t.Fatalf("security event mutated when blocked: %+v (%v)", curEv, err)
				}
				gotCands, _ := s.nodeEdgeCandidates(ctx, pool.ID)
				if gotCands[0].State != edgecandidate.StateActive {
					t.Fatalf("edge candidate mutated when blocked: %s", gotCands[0].State)
				}
				return
			}

			out := mustJSON(t, admin, "POST", path, map[string]any{}, 422)
			if !strings.Contains(jsonText(out), "rolled_back") {
				t.Fatalf("expected rolled_back on heterogeneous retest failure: %v", out)
			}
			if _, exists, _ := s.Store.KV.Get(ctx, blockKey); exists {
				t.Fatalf("defense.block was NOT rolled back on edge retest failure")
			}
			curEv, err := s.loadEvent(ctx, ev.ID)
			if err != nil || curEv.Status != "new" {
				t.Fatalf("security event status not restored on rollback: got %+v (%v)", curEv, err)
			}
			gotCands, _ := s.nodeEdgeCandidates(ctx, pool.ID)
			if gotCands[0].State != edgecandidate.StateActive {
				t.Fatalf("edge candidate was NOT rolled back: got %s, want active", gotCands[0].State)
			}
		})
	}
}

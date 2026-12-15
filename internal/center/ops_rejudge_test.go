package center

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/packages/contracts"
)

func TestRejudgeRegistryKeepsExistingBranches(t *testing.T) {
	for _, action := range []string{"kernel.restart", "host.repair", "defense.block", "edge.enable", "edge.disable_entry", "edge.replace_entry"} {
		d := &Draft{Steps: []DraftStep{{Action: action}}}
		judge := judgeForDraft(d)
		want := "gate.kernel"
		if strings.HasPrefix(action, "edge.") {
			want = "edge.entry"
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
	for _, result := range []string{"passed", "unknown"} {
		t.Run(result, func(t *testing.T) {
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
			model := opsLaya(t, "suspicious")
			saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
			stubDeployedProbe(t, func(_ context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
				if opt.Client.Proxies[0]["servername"] != "cdn.example.test" {
					t.Error("probe did not use Cloudflare hostname")
				}
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: result, LatencyMS: 11}, UDP: nodeprobe.Check{Status: "passed"}}, nil
			})
			d, err := s.submitActionDraft(ctx, "dsh", "验证直连故障后的优选路径", []DraftStep{{Action: "edge.enable", Args: map[string]any{"node_id": float64(n.ID), "edge_pool_id": float64(pool.ID), "cdn_host": "cdn.example.test"}}})
			if err != nil {
				t.Fatal(err)
			}
			status := 200
			if result == "unknown" {
				status = 422
			}
			mustJSON(t, admin, "POST", "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, status)
			current := s.Store.Ent.Node.GetX(ctx, n.ID)
			if status == 200 && (current.EdgeMode != "edge+direct" || current.EdgePoolID == nil || *current.EdgePoolID != pool.ID) {
				t.Fatal("did not retain direct route", current.EdgeMode, current.EdgePoolID)
			}
			if status == 422 && (current.EdgeMode != "off" || current.EdgePoolID != nil || current.Settings["cdn_host"] != nil) {
				t.Fatal("did not restore node", current.EdgeMode, current.EdgePoolID)
			}
		})
	}
}

func edgeDraftFixture(t *testing.T) (*Server, *testClient, *ent.Node, *ent.EdgePool) {
	t.Helper()
	s, admin, n := readyDeployedNode(t, "vless-reality")
	ctx := t.Context()
	pool := s.Store.Ent.EdgePool.Create().SetName("优选池").SetEntries([]contracts.EdgePoolEntry{
		{ID: "a001bcdef001", Addr: "104.16.1.2", Label: "一", Enabled: true},
		{ID: "a001bcdef002", Addr: "104.16.1.3", Label: "二", Enabled: true},
	}).SaveX(ctx)
	n = n.Update().SetPort(2053).SetNetwork("grpc").SetSecurity("tls").SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir"}).SaveX(ctx)
	s.Store.Ent.Gate.UpdateOneID(n.GateID).SetKernelsRunning(map[string]string{"xray": "26.3.27"}).ExecX(ctx)
	return s, admin, n, pool
}

func seedEdgeDraftProbe(t *testing.T, s *Server, n *ent.Node, e contracts.EdgePoolEntry, status string, latency int64) {
	t.Helper()
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	binding, err := s.nodeTestBinding(ctx, n, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := nodeTestResult{At: time.Now(), Binding: binding, Status: status, External: status, TCP: nodeprobe.Check{Status: status, LatencyMS: latency}, UDP: nodeprobe.Check{Status: "not_applicable"}}
	if err := s.saveEdgeNodeTest(ctx, n, e, r); err != nil {
		t.Fatal(err)
	}
}

func TestEdgeDraftChangeDryRunConfirmAndRollback(t *testing.T) {
	for _, scenario := range []string{"disable", "replace", "retest_failed", "rollback_conflict", "new_member", "stale", "disabled_laya"} {
		t.Run(scenario, func(t *testing.T) {
			s, admin, n, pool := edgeDraftFixture(t)
			ctx := t.Context()
			if scenario != "disabled_laya" {
				model := opsLaya(t, "suspicious")
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
			}
			seedEdgeDraftProbe(t, s, n, pool.Entries[0], "failed", 0)
			probes := make(chan string, 5)
			newNodeIDs := make(chan int, 1)
			stubDeployedProbe(t, func(ctx context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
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
				if scenario == "retest_failed" || scenario == "rollback_conflict" || scenario == "new_member" {
					return nodeprobe.Result{TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "not_applicable"}}, nil
				}
				return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 9}, UDP: nodeprobe.Check{Status: "passed"}}, nil
			})
			m := &mcpServer{webToken: randomToken(32)}
			h := s.mcpHandler(m)
			stats, failed := toolText(t, h, m.webToken, "edge_entry_stats", map[string]any{"node_id": n.ID, "edge_entry_id": pool.Entries[0].ID})
			if failed || !strings.Contains(stats, `"p90_bps": null`) || !strings.Contains(stats, `"status": "failed"`) || strings.Contains(stats, "cdn.example.test") {
				t.Fatal(stats)
			}
			args := map[string]any{"explain": "入口连续失败", "action": "edge.disable_entry", "node_id": n.ID, "edge_pool_id": pool.ID, "edge_entry_id": pool.Entries[0].ID}
			if scenario == "replace" || scenario == "retest_failed" || scenario == "rollback_conflict" || scenario == "new_member" {
				args["action"], args["addr"] = "edge.replace_entry", "104.16.1.4"
			}
			preview, failed := toolText(t, h, m.webToken, "draft_edge_change", args)
			if failed || !strings.Contains(preview, `"dry_run": true`) || strings.Contains(preview, "draft_id") {
				t.Fatal(preview)
			}
			if d, _ := s.pendingDrafts(ctx); len(d) != 0 || s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Revision != pool.Revision {
				t.Fatal("dry run mutated state")
			}
			args["dry_run"] = false
			text, failed := toolText(t, h, m.webToken, "draft_edge_change", args)
			var proposed struct {
				ID string `json:"draft_id"`
			}
			if failed || json.Unmarshal([]byte(text), &proposed) != nil || proposed.ID == "" {
				t.Fatal(text)
			}
			draft, err := s.loadDraft(ctx, proposed.ID)
			if err != nil || draft.Steps[0].EdgeBefore == nil || draft.Steps[0].EdgeBefore.PoolRevision != pool.Revision || !s.Store.Ent.EdgePool.GetX(ctx, pool.ID).Entries[0].Enabled {
				t.Fatal("proposal did not preserve applied config", err)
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
			case "disabled_laya":
				want = 409
			case "retest_failed", "rollback_conflict", "new_member":
				want = 422
			}
			out := mustJSON(t, admin, "POST", path, map[string]any{}, want)
			actual := s.Store.Ent.EdgePool.GetX(ctx, pool.ID)
			if want == 409 {
				if len(probes) != 0 || !actual.Entries[0].Enabled {
					t.Fatal("blocked draft reached execution")
				}
				return
			}
			wantAddr := "104.16.1.4"
			if scenario == "disable" {
				wantAddr = "104.16.1.3"
			}
			if len(probes) != 1 || <-probes != wantAddr {
				t.Fatal("wrong entry retested")
			}
			switch scenario {
			case "retest_failed":
				if actual.Revision != pool.Revision+2 || len(actual.Entries) != 2 || actual.Entries[0] != pool.Entries[0] || !strings.Contains(jsonText(out), "rolled_back") {
					t.Fatal(actual.Entries, out)
				}
			case "rollback_conflict":
				if actual.Name != "管理员同时修改" || !strings.Contains(jsonText(out), "rollback_failed") {
					t.Fatal(actual.Name, out)
				}
			case "new_member":
				if actual.Revision != pool.Revision+2 || actual.Entries[0].Enabled || len(actual.Entries) != 3 || actual.Entries[2].Addr != wantAddr || !actual.Entries[2].Enabled || !strings.Contains(jsonText(out), "rollback_failed") || !strings.Contains(jsonText(out), "draft_stale") {
					t.Fatal(actual.Entries, out)
				}
				newNode := s.Store.Ent.Node.GetX(ctx, <-newNodeIDs)
				if edgeMembershipPoolID(newNode) != pool.ID {
					t.Fatal("new member lost its pool", newNode.ID)
				}
			case "disable", "replace":
				if actual.Revision != pool.Revision+1 || actual.Entries[0].Enabled || out["ops_status"] != "applied" || scenario == "replace" && (len(actual.Entries) != 3 || actual.Entries[2].ID == actual.Entries[0].ID) {
					t.Fatal(actual.Entries, out)
				}
			}
		})
	}
}

func TestEdgeImprovedCriteriaAndStandbyEvidenceView(t *testing.T) {
	int64Ptr := func(v int64) *int64 { return &v }
	floatPtr := func(v float64) *float64 { return &v }

	// 1. 统一 edgeImproved 分支
	if edgeImproved(edgePathEvidence{Status: "failed"}, edgePathEvidence{Status: "failed"}, nil) {
		t.Fatal("failed->failed must not count as improved")
	}
	if !edgeImproved(edgePathEvidence{Status: "failed"}, edgePathEvidence{Status: "passed", Latency: int64Ptr(120)}, nil) {
		t.Fatal("failed->passed recovery must count as improved")
	}
	if !edgeImproved(
		edgePathEvidence{Status: "passed", Latency: int64Ptr(40), ProbeBps: floatPtr(100_000)},
		edgePathEvidence{Status: "passed", Latency: int64Ptr(50), ProbeBps: floatPtr(250_000)},
		nil,
	) {
		t.Fatal("higher measured probe_bps must win when both sides report bandwidth")
	}
	if edgeImproved(
		edgePathEvidence{Status: "passed", Latency: int64Ptr(40), ProbeBps: floatPtr(300_000)},
		edgePathEvidence{Status: "passed", Latency: int64Ptr(30), ProbeBps: floatPtr(200_000)},
		nil,
	) {
		t.Fatal("lower probe_bps must fail even if TCP latency dropped")
	}
	if !edgeImproved(edgePathEvidence{Status: "passed", Latency: int64Ptr(80)}, edgePathEvidence{Status: "passed", Latency: int64Ptr(60)}, nil) {
		t.Fatal("lower latency must improve when probe_bps is absent")
	}
	if edgeImproved(edgePathEvidence{Status: "passed", Latency: int64Ptr(80)}, edgePathEvidence{Status: "passed", Latency: int64Ptr(80)}, nil) {
		t.Fatal("equal latency must not count as improved")
	}
	if !edgeImproved(edgePathEvidence{Status: "passed", Latency: nil}, edgePathEvidence{Status: "passed", Latency: int64Ptr(50)}, int64Ptr(50)) {
		t.Fatal("unknown baseline must compare <= peerMedianLatency")
	}
	if edgeImproved(edgePathEvidence{Status: "passed", Latency: nil}, edgePathEvidence{Status: "passed", Latency: int64Ptr(51)}, int64Ptr(50)) {
		t.Fatal("slower than peerMedianLatency must fail when baseline latency unknown")
	}

	// 2. 热备证据、attachEdgeView 与脱敏 cf_dns_hostname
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
	// 将第2个入口停用为热备并写入探测结果
	poolEntries := append([]contracts.EdgePoolEntry(nil), pool.Entries...)
	poolEntries[1].Enabled = false
	pool = s.Store.Ent.EdgePool.UpdateOneID(pool.ID).SetEntries(poolEntries).AddRevision(1).SaveX(ctx)
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	base, err := s.nodeTestBinding(ctx, n, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveEdgeNodeTest(ctx, n, pool.Entries[0], nodeTestResult{
		Binding: base, Status: "passed", External: "passed",
		TCP: nodeprobe.Check{Status: "passed", LatencyMS: 90, Bytes: 4096},
		UDP: nodeprobe.Check{Status: "passed"}, At: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveEdgeNodeTest(ctx, n, pool.Entries[1], nodeTestResult{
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
		t.Fatalf("PeerMedianLatency = %v, want 90 (from enabled peer excluding standby)", ev.PeerMedianLatency)
	}
	if strings.Contains(ev.CFDNSHostname, "edge-secret-host-1.example.test") || !strings.Contains(ev.CFDNSHostname, "<redacted:") {
		t.Fatalf("CFDNSHostname not properly masked: %q", ev.CFDNSHostname)
	}
	if len(ev.Entries) != 2 || !ev.Entries[1].Standby || ev.Entries[1].Enabled || ev.Entries[1].Status != "passed" || ev.Entries[1].Latency == nil || *ev.Entries[1].Latency != 22 {
		t.Fatalf("standby evidence missing in edgeEntryStats: %+v", ev.Entries)
	}
	nodeDetail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID), nil, 200)
	viewEntries := nodeDetail["edge_entries"].([]any)
	standbyView := viewEntries[1].(map[string]any)
	if standbyView["standby"] != true || standbyView["probe_status"] != "passed" || standbyView["probe_latency_ms"] != float64(22) || standbyView["probe_bps"] == nil {
		t.Fatalf("attachEdgeView did not expose standby probe details: %v", standbyView)
	}
}

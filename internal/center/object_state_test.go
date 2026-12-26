package center

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAdminNodeStateDistinguishesGateBlockFromProbeFailure(t *testing.T) {
	parallelTest(t)
	s, admin, node := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	device := s.Store.Ent.Gate.GetX(ctx, node.GateID)
	binding, err := s.probeFingerprint(ctx, node, device)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.storeNodeTest(ctx, node.ID, nodeTestResult{Status: "failed", At: time.Now(), Binding: binding, TCP: nodeprobe.Check{Status: "failed"}}); err != nil {
		t.Fatal(err)
	}
	read := func(want string, blocked bool) {
		t.Helper()
		response := admin.do("GET", "/api/v1/admin/nodes", nil, map[string]string{"traceparent": "00-123456789012345678901234567890ab-1234567890123456-01"})
		if response.Code != 200 || response.Header().Get("X-Trace-Id") != "123456789012345678901234567890ab" {
			t.Fatalf("nodes = %d, trace = %q", response.Code, response.Header().Get("X-Trace-Id"))
		}
		var list struct {
			Items []struct {
				ID    int `json:"id"`
				State struct {
					Status  string `json:"status"`
					Blocked *bool  `json:"blocked_by_gate"`
				} `json:"object_state"`
			} `json:"items"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		for _, item := range list.Items {
			if item.ID != node.ID {
				continue
			}
			if item.State.Status != want || blocked && (item.State.Blocked == nil || !*item.State.Blocked) || !blocked && item.State.Blocked != nil {
				t.Fatalf("want %s, blocked=%t; got %+v", want, blocked, item.State)
			}
			return
		}
		t.Fatalf("node %d not found in list", node.ID)
	}
	offline := time.Now().Add(-time.Hour)
	s.Store.Ent.Gate.UpdateOne(device).SetLastSeenAt(offline).ExecX(ctx)
	if err := s.Store.SetGateObservation(ctx, device.ID, store.GateObservation{SeenAt: offline}); err != nil {
		t.Fatal(err)
	}
	read("stale", true)
	if err := s.Store.SetGateObservation(ctx, device.ID, store.GateObservation{SeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	read("failed", false)
}

func TestObjectStateMissingStaleRevokedAndFailed(t *testing.T) {
	parallelTest(t)
	g := &ent.Gate{Status: gate.StatusActive, ConfigRevision: 1, AppliedRevision: 1}
	if v := gateObjectState(g); v.Status != "unknown" {
		t.Fatalf("missing: %+v", v)
	}
	old := time.Now().Add(-time.Hour)
	g.LastSeenAt = &old
	if v := gateObjectState(g); v.Status != "stale" {
		t.Fatalf("stale: %+v", v)
	}
	now := time.Now()
	g.LastSeenAt = &now
	g.FailedRevision = 1
	if v := gateObjectState(g); v.Status != "failed" {
		t.Fatalf("failed: %+v", v)
	}
	g.Status = gate.StatusRevoked
	if v := gateObjectState(g); v.Status != "revoked" {
		t.Fatalf("revoked: %+v", v)
	}
	u := &ent.User{Enabled: true, Unlimited: true, ExpiresAt: &old}
	if v := userObjectState(u); v.Status != "failed" || v.Label != "已到期" {
		t.Fatalf("expired unlimited: %+v", v)
	}
	// 零额度且不限流量关闭：中性「待分配额度」，不能误标红「额度已用完」。
	zero := &ent.User{Enabled: true, Unlimited: false, Quota: 0, Used: 0}
	if v := userObjectState(zero); v.Status != "idle" || v.Label != "待分配额度" {
		t.Fatalf("zero quota: %+v", v)
	}
	zeroUsed := &ent.User{Enabled: true, Unlimited: false, Quota: 0, Used: 100}
	if v := userObjectState(zeroUsed); v.Status != "idle" || v.Label != "待分配额度" {
		t.Fatalf("zero quota with used: %+v", v)
	}
	exhausted := &ent.User{Enabled: true, Unlimited: false, Quota: 1000, Used: 1000}
	if v := userObjectState(exhausted); v.Status != "failed" || v.Label != "额度已用完" {
		t.Fatalf("exhausted quota: %+v", v)
	}
	zeroExpired := &ent.User{Enabled: true, Unlimited: false, Quota: 0, ExpiresAt: &old}
	if v := userObjectState(zeroExpired); v.Status != "failed" || v.Label != "已到期" {
		t.Fatalf("expired zero quota: %+v", v)
	}
	zeroDisabled := &ent.User{Enabled: false, Unlimited: false, Quota: 0}
	if v := userObjectState(zeroDisabled); v.Status != "disabled" || v.Label != "已停用" {
		t.Fatalf("disabled zero quota: %+v", v)
	}
	unlimitedZero := &ent.User{Enabled: true, Unlimited: true, Quota: 0}
	if v := userObjectState(unlimitedZero); v.Status != "ok" || v.Label != "可使用" {
		t.Fatalf("unlimited zero quota: %+v", v)
	}
}

func TestNodeStateRequiresCurrentExternalProtocolEvidence(t *testing.T) {
	parallelTest(t)
	now := time.Now()
	for _, tc := range []struct {
		name, status, external, udp, want string
		at                                time.Time
	}{
		{"full", "passed", "passed", "passed", "ok", now},
		{"local-only", "passed", "unknown", "passed", "partial", now},
		{"udp-missing", "passed", "passed", "unknown", "partial", now},
		{"tcp-only", "passed", "passed", "not_applicable", "partial", now},
		{"udp-failed", "failed", "passed", "failed", "failed", now},
		{"old-result", "passed", "passed", "passed", "stale", now.Add(-time.Hour)},
		{"config-changed", "unknown", "unknown", "unknown", "unknown", now},
		{"running", "running", "unknown", "unknown", "pending", now},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := nodeTestObjectState(&nodeTestResult{Status: tc.status, External: tc.external, At: tc.at, TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: tc.udp}})
			if v.Status != tc.want || v.Reason == "" || v.ObservedAt == nil {
				t.Fatalf("unexpected state: %+v", v)
			}
		})
	}
}

func TestObjectStateProxyEvidenceCoverage(t *testing.T) {
	parallelTest(t)
	now := time.Now()
	g := &ent.Gate{Status: gate.StatusActive, LastSeenAt: &now, ConfigRevision: 2, AppliedRevision: 2}
	e := &ent.Exit{Enabled: true, Kind: "socks5"}
	udp := true
	for _, tc := range []struct {
		name  string
		probe exitProbe
		has   bool
		want  string
	}{
		{"missing", exitProbe{}, false, "unknown"},
		{"stale", exitProbe{OK: true, Mode: "proxy", At: now.Add(-time.Hour), UDP: &udp}, true, "stale"},
		{"failure", exitProbe{At: now}, true, "failed"},
		{"port-only", exitProbe{OK: true, At: now}, true, "partial"},
		{"udp-unknown", exitProbe{OK: true, Mode: "proxy", At: now}, true, "partial"},
		{"complete", exitProbe{OK: true, Mode: "proxy", At: now, UDP: &udp}, true, "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := exitObjectState(e, g, tc.probe, tc.has)
			if v.Status != tc.want || v.Reason == "" || len(v.Next) == 0 {
				t.Fatalf("state: %+v", v)
			}
		})
	}
	g.Status = gate.StatusRevoked
	if v := exitObjectState(e, g, exitProbe{OK: true, At: now, UDP: &udp}, true); v.Status != "revoked" {
		t.Fatalf("revocation must override evidence: %+v", v)
	}
	e.Enabled = false
	if v := exitObjectState(e, g, exitProbe{}, false); v.Status != "disabled" {
		t.Fatalf("disabled: %+v", v)
	}
}

func TestObjectStateSourceCacheIsNotConnectivity(t *testing.T) {
	parallelTest(t)
	now, old := time.Now(), time.Now().Add(-48*time.Hour)
	for _, tc := range []struct {
		name   string
		source ent.SubSource
		hours  int
		want   string
	}{
		{"never-fetched", ent.SubSource{Enabled: true}, 0, "unknown"},
		{"failed-without-cache", ent.SubSource{Enabled: true, LastError: "timeout"}, 0, "failed"},
		{"failed-with-cache", ent.SubSource{Enabled: true, NodeCount: 4, FetchedAt: &old, LastError: "timeout"}, 24, "partial"},
		{"fresh-cache", ent.SubSource{Enabled: true, NodeCount: 4, FetchedAt: &now}, 24, "partial"},
		{"overdue-cache", ent.SubSource{Enabled: true, NodeCount: 4, FetchedAt: &old}, 24, "stale"},
		{"manual-refresh", ent.SubSource{Enabled: true, NodeCount: 4, FetchedAt: &old}, 0, "partial"},
		{"empty", ent.SubSource{Enabled: true, FetchedAt: &now}, 24, "warning"},
		{"disabled", ent.SubSource{LastError: "timeout", FetchedAt: &old}, 24, "disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := sourceObjectState(&tc.source, tc.hours)
			if v.Status != tc.want || v.ObservedAt != tc.source.FetchedAt {
				t.Fatalf("state: %+v", v)
			}
		})
	}
}

func TestColocatedNodeAndReachFreshnessWindow(t *testing.T) {
	parallelTest(t)
	s, _, n := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	binding, err := s.probeFingerprint(ctx, n, g)
	if err != nil {
		t.Fatal(err)
	}
	saveReach := func(at time.Time, status string) {
		t.Helper()
		raw, _ := json.Marshal(reachResult{Status: status, At: at, Binding: binding, Revision: g.ConfigRevision})
		if err := s.Store.KV.Set(ctx, reachKey(n.ID), string(raw), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	// 12 分钟在 10 分钟定时巡检的 15 分钟有效窗口内，不应误判过期
	saveReach(time.Now().Add(-12*time.Minute), "ok")
	if v := s.nodeObjectState(ctx, n, g); v.Status != "partial" {
		t.Fatalf("12m reach should remain fresh, got %+v", v)
	}
	saveReach(time.Now().Add(-16*time.Minute), "ok")
	if v := s.nodeObjectState(ctx, n, g); v.Status != "stale" {
		t.Fatalf("16m reach should be stale, got %+v", v)
	}
	// 同机 VPS 无法由中心外测，不应落成 stale 催促重测
	g.CenterURL = "http://127.0.0.1:22341"
	if v := s.nodeObjectState(ctx, n, g); v.Status != "unknown" || v.Label != "本机未外测" {
		t.Fatalf("colocated node should stay unknown without stale loop, got %+v", v)
	}
}

func TestExitUsageViewRecognizesAppliedBindingStatus(t *testing.T) {
	parallelTest(t)
	s, _, n := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	e := s.Store.Ent.Exit.Create().
		SetKind("http").
		SetTag("exit-shared-test").
		SetRemark("家宽").
		SetAddress("203.0.113.10").
		SetPort(8080).
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.Node.UpdateOne(n).SetExitID(e.ID).ExecX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(e.ID).
		SetGateID(n.GateID).
		SetKind("http").
		SetAddress("203.0.113.10").
		SetPort(8080).
		SetStatus(exitbinding.StatusApplied).
		SaveX(ctx)
	_, _, st, err := s.exitUsageView(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "ok" || st.Label != "已生效" {
		t.Fatalf("applied binding should yield ok/已生效, got %+v", st)
	}
}

func TestDisabledLayaCompatibilityAndCertExpiryNotices(t *testing.T) {
	parallelTest(t)
	s, _, n := readyDeployedNode(t, "ss2022")
	ctx := t.Context()
	compat := s.currentLayaCompatibility(ctx, layaSettings{Enabled: false, Mode: "center"})
	if compat.Code != "laya_disabled" || compat.EnableBackground {
		t.Fatalf("disabled laya compatibility = %+v", compat)
	}
	soon := time.Now().Add(3 * 24 * time.Hour)
	s.Store.Ent.Certificate.Create().
		SetName("测试即将到期证书").
		SetDomain("expiring.example.test").
		SetSource("acme").
		SetStatus("ready").
		SetCertPem("test-cert").
		SetKeyPem("test-key").
		SetNotAfter(soon).
		SaveX(ctx)
	ns := s.certExpiryNotices(ctx)
	if len(ns) != 1 || ns[0].Level != "warn" {
		t.Fatalf("expected 1 expiring cert notice, got %+v", ns)
	}
	crit := defaultObservationCriteria("security")
	if _, hasUnknown := crit["unknown"]; hasUnknown || crit["normal"] == "" || crit["suspicious"] == "" {
		t.Fatalf("security criteria should be crisp binary normal/suspicious, got %+v", crit)
	}
	now := time.Now()
	remote := s.Store.Ent.Gate.GetX(ctx, n.GateID)
	if err := s.recordWorkerResources(ctx, remote.ID, contracts.WorkerResources{
		Concurrency: 1,
		Components: map[string]contracts.ComponentObservation{
			"laya": {State: "available", Version: "0.18.0", ObservedAt: now},
		},
	}); err != nil {
		t.Fatal(err)
	}
	summaries := s.gateLayaSummaries(ctx, []*ent.Gate{remote})
	if summaries[remote.ID]["state"] != "idle" || summaries[remote.ID]["deployed"] != true || summaries[remote.ID]["version"] != "0.18.0" {
		t.Fatalf("expected idle/deployed gate laya summary, got %+v", summaries[remote.ID])
	}
}

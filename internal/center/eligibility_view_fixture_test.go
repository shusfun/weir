package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

type eligibilityViewFixture struct {
	f          scenarioFixture
	warnName   string
	warnIP     string
	offName    string
	offIP      string
	revName    string
	revIP      string
	gWarn      *ent.Gate
	gOffline   *ent.Gate
	gRevoked   *ent.Gate
	nWarn      *ent.Node
	nOffline   *ent.Node
	nRevoked   *ent.Node
	memberID   int
	member     *testClient
	benchCalls map[int]int
	warnRef    string
	offlineRef string
	revokedRef string
}

func setupEligibilityViewFixture(t *testing.T) *eligibilityViewFixture {
	t.Helper()
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	const (
		warnName    = "SECRET-VPS-限速"
		warnIP      = "198.51.100.77"
		offlineName = "SECRET-VPS-离线"
		offlineIP   = "198.51.100.88"
		revokedName = "SECRET-VPS-撤销"
		revokedIP   = "198.51.100.99"
	)

	makeGate := func(name, centerURL, publicHost string, status gate.Status, lastSeen time.Time) *ent.Gate {
		return f.s.Store.Ent.Gate.Create().
			SetName(name).
			SetPublicKey("pk-" + name).
			SetStatus(status).
			SetCenterURL(centerURL).
			SetPublicHost(publicHost).
			SetLastSeenAt(lastSeen).
			SetHost(map[string]any{}).
			SaveX(ctx)
	}
	makeNode := func(gateID int, name string, port int) *ent.Node {
		return f.s.Store.Ent.Node.Create().
			SetGateID(gateID).
			SetName(name).
			SetKernel("xray").
			SetProtocol("vless").
			SetPort(port).
			SetNetwork("tcp").
			SetSecurity("tls").
			SetPreset("vless-tls").
			SetSettings(map[string]any{"tls_sni": "node.example.test"}).
			SetExitID(f.exitF.ID).
			SetEnabled(true).
			SaveX(ctx)
	}

	gWarn := makeGate(warnName, "https://127.0.0.1:8443", warnIP, gate.StatusActive, now)
	gOffline := makeGate(offlineName, "https://center.example.test", offlineIP, gate.StatusActive, now.Add(-10*time.Minute))
	gRevoked := makeGate(revokedName, "https://center.example.test", revokedIP, gate.StatusRevoked, now)

	nWarn := makeNode(gWarn.ID, "node-warn-secret", 35001)
	nOffline := makeNode(gOffline.ID, "node-offline-secret", 35002)
	nRevoked := makeNode(gRevoked.ID, "node-revoked-secret", 35003)

	// 创建普通用户并授予上述节点及链接凭据。
	const memberEmail = "eligview-member@example.test"
	const memberPW = "EligViewPass2026!"
	created := mustJSON(t, f.admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":    memberEmail,
		"password": memberPW,
	}, 200)
	memberID := int(created["id"].(float64))
	memberU := f.s.Store.Ent.User.GetX(ctx, memberID)
	grantBase := "/api/v1/admin/users/" + itoa(memberID) + "/node-catalog"
	grantView := mustJSON(t, f.admin, "GET", grantBase, nil, 200)
	mustJSON(t, f.admin, "PUT", grantBase+"/grants", map[string]any{
		"refs": []string{
			"node:" + itoa(nWarn.ID),
			"node:" + itoa(nOffline.ID),
			"node:" + itoa(nRevoked.ID),
		},
		"revision": grantView["revision"],
	}, 204)
	member := login(t, f.s, memberEmail, memberPW)
	mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "default"}, 200)
	seedSelectorConsoleCreds(t, f.s, memberU, []*ent.Node{nWarn, nOffline, nRevoked})

	bwLow := 12.3
	dayBPS := 10.0 * 1e6 / 8
	dropPct := 62.5
	benches := map[int]*contracts.GateBenchmark{
		gWarn.ID: {
			OK:           true,
			GateID:       gWarn.ID,
			MeasuredAt:   now,
			DownloadMbps: &bwLow,
		},
	}
	peaks := map[int]contracts.PeakCompare{
		gWarn.ID: {
			Nodes: []contracts.PeakNode{{
				NodeID:        nWarn.ID,
				DaytimeP90BPS: &dayBPS,
				DropPct:       &dropPct,
				SamplesDay:    12,
				SamplesPeak:   12,
			}},
		},
	}
	benchCalls := map[int]int{}
	f.s.hooks.advisorGateBenchmark = func(_ context.Context, gateID int) (*contracts.GateBenchmark, error) {
		benchCalls[gateID]++
		return benches[gateID], nil
	}
	f.s.hooks.advisorPeakCompare = func(_ context.Context, gateID, _ int) (contracts.PeakCompare, error) {
		return peaks[gateID], nil
	}
	f.s.hooks.advisorGateTrafficForecast = func(_ context.Context, _ int, _ time.Time) (gateTrafficForecast, error) {
		return gateTrafficForecast{QuotaRisk: forecastRiskNone}, nil
	}

	return &eligibilityViewFixture{
		f:          f,
		warnName:   warnName,
		warnIP:     warnIP,
		offName:    offlineName,
		offIP:      offlineIP,
		revName:    revokedName,
		revIP:      revokedIP,
		gWarn:      gWarn,
		gOffline:   gOffline,
		gRevoked:   gRevoked,
		nWarn:      nWarn,
		nOffline:   nOffline,
		nRevoked:   nRevoked,
		memberID:   memberID,
		member:     member,
		benchCalls: benchCalls,
		warnRef:    "node:" + itoa(nWarn.ID),
		offlineRef: "node:" + itoa(nOffline.ID),
		revokedRef: "node:" + itoa(nRevoked.ID),
	}
}

func readEligibilityStrings(t *testing.T, m map[string]any, key string) []string {
	t.Helper()
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatalf("field %s expected []any, got %T", key, raw)
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		out = append(out, v.(string))
	}
	return out
}

func findEligibilityByRef(t *testing.T, list []any, ref string) map[string]any {
	t.Helper()
	for _, raw := range list {
		m := raw.(map[string]any)
		if m["ref"] == ref {
			return m
		}
	}
	t.Fatalf("ref %q not found in %+v", ref, list)
	return nil
}

type eligibilityViewCase struct {
	name             string
	res              gateEligibilityResult
	active           bool
	wantAdminReasons []string
	wantAdminWarns   []string
	wantUserReasons  []string
	wantUserWarns    []string
}

func eligibilityViewTableCases() []eligibilityViewCase {
	bwLow, bwOK, dropHigh, dropOK := 12.5, 100.0, 55.0, 10.0
	return []eligibilityViewCase{
		{name: "healthy_empty_omitted", active: true, res: gateEligibilityResult{Facts: gateEligibilityFacts{Online: true}}},
		{name: "offline", active: true, res: gateEligibilityResult{Excluded: false, Warnings: []string{"离线"}, Facts: gateEligibilityFacts{Online: false}}, wantAdminWarns: []string{"离线"}, wantUserWarns: []string{"离线"}},
		{name: "inactive_revoked", active: false, res: gateEligibilityResult{Excluded: true, Reasons: []string{"未启用（已撤销）"}, Facts: gateEligibilityFacts{Online: true}}, wantAdminReasons: []string{"未启用（已撤销）"}, wantUserReasons: []string{"未启用"}},
		{name: "offline_and_inactive", active: false, res: gateEligibilityResult{Excluded: true, Reasons: []string{"未启用（已撤销）"}, Warnings: []string{"离线"}, Facts: gateEligibilityFacts{Online: false}}, wantAdminReasons: []string{"未启用（已撤销）"}, wantAdminWarns: []string{"离线"}, wantUserReasons: []string{"未启用"}, wantUserWarns: []string{"离线"}},
		{name: "offline_and_inactive_and_overage_exhausted", active: false, res: gateEligibilityResult{Excluded: true, Reasons: []string{"未启用（已撤销）"}, Warnings: []string{"离线", "已标超额按量计费且本周期已用量达额度（120 GB / 100 GB）"}, Facts: gateEligibilityFacts{Online: false, QuotaExhausted: true, OverageBilling: true}}, wantAdminReasons: []string{"未启用（已撤销）"}, wantAdminWarns: []string{"离线", "已标超额按量计费且本周期已用量达额度（120 GB / 100 GB）"}, wantUserReasons: []string{"未启用"}, wantUserWarns: []string{"离线", "本周期流量已用完"}},
		{name: "quota_exhausted_only", active: true, res: gateEligibilityResult{Excluded: false, Warnings: []string{"已标超额按量计费且本周期已用量达额度（150 GB / 100 GB）"}, Facts: gateEligibilityFacts{Online: true, QuotaExhausted: true, OverageBilling: true}}, wantAdminWarns: []string{"已标超额按量计费且本周期已用量达额度（150 GB / 100 GB）"}, wantUserWarns: []string{"本周期流量已用完"}},
		{name: "colocated", active: true, res: gateEligibilityResult{Warnings: []string{"中心同机"}, Facts: gateEligibilityFacts{Online: true, Colocated: true}}, wantAdminWarns: []string{"中心同机"}, wantUserWarns: []string{"与中心同机"}},
		{name: "quota_protected", active: true, res: gateEligibilityResult{Warnings: []string{"本周期已用量达额度（110 GB / 100 GB，未标超额按量计费）"}, Facts: gateEligibilityFacts{Online: true, QuotaProtected: true, QuotaExhausted: false}}, wantAdminWarns: []string{"本周期已用量达额度（110 GB / 100 GB，未标超额按量计费）"}, wantUserWarns: []string{"流量快用完"}},
		{name: "quota_exhausted_suppresses_quota_protected_warning", active: true, res: gateEligibilityResult{Excluded: false, Warnings: []string{"已标超额按量计费且本周期已用量达额度（110 GB / 100 GB）"}, Facts: gateEligibilityFacts{Online: true, QuotaExhausted: true, QuotaProtected: true}}, wantAdminWarns: []string{"已标超额按量计费且本周期已用量达额度（110 GB / 100 GB）"}, wantUserWarns: []string{"本周期流量已用完"}},
		{name: "rate_limited_low_bandwidth", active: true, res: gateEligibilityResult{Warnings: []string{"限速机：下行带宽 12.5 Mbps（低于 25 Mbps）"}, Facts: gateEligibilityFacts{Online: true, RateLimited: true, RateLimitLowBandwidth: true, Bench: &contracts.GateBenchmark{DownloadMbps: &bwLow}, MaxDropPct: &dropOK}}, wantAdminWarns: []string{"限速机：下行带宽 12.5 Mbps（低于 25 Mbps）"}, wantUserWarns: []string{"带宽偏低"}},
		{name: "rate_limited_peak_drop", active: true, res: gateEligibilityResult{Warnings: []string{"限速机：晚高峰跌幅 55.0%（达到 50%）"}, Facts: gateEligibilityFacts{Online: true, RateLimited: true, RateLimitPeakDrop: true, Bench: &contracts.GateBenchmark{DownloadMbps: &bwOK}, MaxDropPct: &dropHigh}}, wantAdminWarns: []string{"限速机：晚高峰跌幅 55.0%（达到 50%）"}, wantUserWarns: []string{"晚高峰偏慢"}},
		{name: "rate_limited_both", active: true, res: gateEligibilityResult{Warnings: []string{"限速机：下行带宽 12.5 Mbps（低于 25 Mbps），晚高峰跌幅 55.0%（达到 50%）"}, Facts: gateEligibilityFacts{Online: true, RateLimited: true, RateLimitLowBandwidth: true, RateLimitPeakDrop: true, Bench: &contracts.GateBenchmark{DownloadMbps: &bwLow}, MaxDropPct: &dropHigh}}, wantAdminWarns: []string{"限速机：下行带宽 12.5 Mbps（低于 25 Mbps），晚高峰跌幅 55.0%（达到 50%）"}, wantUserWarns: []string{"带宽偏低", "晚高峰偏慢"}},
		{name: "rate_limited_unknown_detail_fallback", active: true, res: gateEligibilityResult{Warnings: []string{"限速机：未知原因"}, Facts: gateEligibilityFacts{Online: true, RateLimited: true}}, wantAdminWarns: []string{"限速机：未知原因"}, wantUserWarns: []string{"速度偏慢"}},
		{name: "steal_sustained", active: true, res: gateEligibilityResult{Warnings: []string{"近 1 小时平均 CPU steal 达 38.2%（阈值 30%）"}, Facts: gateEligibilityFacts{Online: true, StealSustained: true}}, wantAdminWarns: []string{"近 1 小时平均 CPU steal 达 38.2%（阈值 30%）"}, wantUserWarns: []string{"VPS 负载偏高"}},
		{name: "exit_rtt_slow", active: true, res: gateEligibilityResult{Warnings: []string{"到 AI 落地延迟 320ms，明显慢于最优入口 40ms"}, Facts: gateEligibilityFacts{Online: true, ExitRTTSlow: true}}, wantAdminWarns: []string{"到 AI 落地延迟 320ms，明显慢于最优入口 40ms"}, wantUserWarns: []string{"AI 线路延迟偏高"}},
		{name: "all_warnings_order", active: true, res: gateEligibilityResult{Warnings: []string{"中心同机", "配额预警", "限速机：晚高峰跌幅 55.0%（达到 50%）", "steal 40%", "rtt 300ms"}, Facts: gateEligibilityFacts{Online: true, Colocated: true, QuotaProtected: true, RateLimited: true, RateLimitPeakDrop: true, MaxDropPct: &dropHigh, StealSustained: true, ExitRTTSlow: true}}, wantAdminWarns: []string{"中心同机", "配额预警", "限速机：晚高峰跌幅 55.0%（达到 50%）", "steal 40%", "rtt 300ms"}, wantUserWarns: []string{"与中心同机", "流量快用完", "晚高峰偏慢", "VPS 负载偏高", "AI 线路延迟偏高"}},
	}
}

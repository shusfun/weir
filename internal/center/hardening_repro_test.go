package center

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func seedGateQuotaUsage(t *testing.T, s *Server, gid int, now time.Time, quota, usedBytes uint64, dailyBytes uint64, knownDays int) {
	t.Helper()
	ctx := t.Context()
	nowUTC := now.UTC()
	start, next := networkPeriod(nowUTC, 1)
	settings := gateTrafficSettings{
		Quota:    quota,
		Mode:     "sum",
		ResetDay: 1,
	}
	usage := gateNetworkUsage{
		Start:      start,
		Next:       next,
		TotalRX:    usedBytes / 2,
		TotalTX:    usedBytes - usedBytes/2,
		ObservedAt: nowUTC,
	}
	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(gid)).
		SetOwnerID(gid).
		SetData(mustToMap(t, settings)).
		ExecX(ctx)
	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficKind).
		SetKey(itoa(gid)).
		SetOwnerID(gid).
		SetData(mustToMap(t, usage)).
		ExecX(ctx)
	for i := 0; i < knownDays; i++ {
		day := nowUTC.AddDate(0, 0, -(i + 1))
		seedGateDailyBilled(t, s, gid, day, dailyBytes/2, dailyBytes-dailyBytes/2, "sum")
	}
}

func TestVPSAdvisorQuotaForecast(t *testing.T) {
	f := newScenarioFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	f.s.hooks.advisorNow = func() time.Time { return now }
	_, next := networkPeriod(now, 1)
	remDays := next.Sub(now).Hours() / 24.0
	critDaily := func(gap uint64) uint64 { return uint64(math.Ceil(float64(gap) / max(remDays, 1e-6))) }
	warnDaily := func(gap uint64) uint64 { return uint64(math.Round(float64(gap) / max(remDays, 1e-6))) }
	// gateA (colocated center_only): also critical quota -> center_only must win over quota_protected.
	seedGateQuotaUsage(t, f.s, f.gateA.ID, now, 10000, 9500, critDaily(1000), 5)
	// gateB (high_bandwidth 400Mbps): critical quota -> quota_protected must win over high_bandwidth.
	seedGateQuotaUsage(t, f.s, f.gateB.ID, now, 10000, 9000, critDaily(1500), 5)
	// gateD: used=60% (<80% warn threshold); warnDaily projects ~90% (inside [85%, 95%]).
	seedGateQuotaUsage(t, f.s, f.gateD.ID, now, 10000, 6000, warnDaily(3000), 5)

	// Extra idle gate with critical quota: quota_protected must win over idle_cleanup.
	gateIdleCrit := f.s.Store.Ent.Gate.Create().
		SetName("idle-crit-E").
		SetPublicKey("pk-idle-crit-E").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.50").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)
	seedGateQuotaUsage(t, f.s, gateIdleCrit.ID, now, 10000, 9600, critDaily(1000), 5)

	// Extra gate with quota risk = none (huge quota, tiny daily).
	gateNone := f.s.Store.Ent.Gate.Create().
		SetName("plenty-F").
		SetPublicKey("pk-plenty-F").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.60").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)
	f.s.Store.Ent.Node.Create().
		SetGateID(gateNone.ID).
		SetName("node-F").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(f.exitF.ID).
		SetEnabled(true).
		SaveX(ctx)
	seedGateQuotaUsage(t, f.s, gateNone.ID, now, 10_000_000, 1000, 100, 5)

	// gateC has no traffic rows -> unknown quota risk (still excluded for rate limit, NOT quota_protected).

	w := f.admin.do("GET", "/api/v1/admin/scenario/advisor", nil, nil)
	if w.Code != 200 {
		t.Fatalf("GET advisor = %d %s", w.Code, w.Body.String())
	}
	var adv contracts.ScenarioAdvisor
	if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil {
		t.Fatal(err)
	}
	assetByGate := map[int]contracts.ScenarioAsset{}
	for _, a := range adv.Assets {
		if a.Kind == "gate" {
			assetByGate[a.ID] = a
		}
	}
	for gid, a := range assetByGate {
		if slices.Contains(a.Badges, "流量配额预测未接入") {
			t.Fatalf("gate %d still has stale placeholder badge: %+v", gid, a.Badges)
		}
	}
	if got := assetByGate[f.gateA.ID].Role; got != contracts.AssetRoleCenterOnly {
		t.Fatalf("colocated gate A role = %q, want %q", got, contracts.AssetRoleCenterOnly)
	}
	if got := assetByGate[f.gateB.ID].Role; got != contracts.AssetRoleQuotaProtected {
		t.Fatalf("critical gate B role = %q, want %q", got, contracts.AssetRoleQuotaProtected)
	}
	if !slices.Contains(assetByGate[f.gateB.ID].Badges, "配额告急") {
		t.Fatalf("gate B badges missing 配额告急: %+v", assetByGate[f.gateB.ID].Badges)
	}
	if got := assetByGate[gateIdleCrit.ID].Role; got != contracts.AssetRoleQuotaProtected {
		t.Fatalf("idle critical gate role = %q, want %q", got, contracts.AssetRoleQuotaProtected)
	}
	if got := assetByGate[f.gateD.ID].Role; got != contracts.AssetRoleQuotaProtected {
		t.Fatalf("warn gate D role = %q, want %q", got, contracts.AssetRoleQuotaProtected)
	}
	if !slices.Contains(assetByGate[f.gateD.ID].Badges, "配额预警") {
		t.Fatalf("gate D badges missing 配额预警: %+v", assetByGate[f.gateD.ID].Badges)
	}
	if got := assetByGate[gateNone.ID].Role; got != contracts.AssetRolePrimaryEntry {
		t.Fatalf("none-risk gate F role = %q, want %q", got, contracts.AssetRolePrimaryEntry)
	}
	if slices.Contains(assetByGate[gateNone.ID].Badges, "配额告急") || slices.Contains(assetByGate[gateNone.ID].Badges, "配额预警") {
		t.Fatalf("none-risk gate F unexpectedly got quota badge: %+v", assetByGate[gateNone.ID].Badges)
	}
	if got := assetByGate[f.gateC.ID].Role; got == contracts.AssetRoleQuotaProtected {
		t.Fatalf("unknown-risk gate C must not be inferred as quota_protected")
	}

	// Quota-predicted and colocated gates stay in daily_gate_ids (tier-2) rather than excluded_gate_ids.
	for _, gid := range []int{f.gateA.ID, f.gateB.ID, f.gateD.ID, gateIdleCrit.ID} {
		if !slices.Contains(adv.RecommendedPlan.DailyGateIDs, gid) {
			t.Fatalf("tier-2 gate %d missing from daily_gate_ids: %+v", gid, adv.RecommendedPlan.DailyGateIDs)
		}
		if slices.Contains(adv.RecommendedPlan.ExcludedGateIDs, gid) {
			t.Fatalf("tier-2 gate %d must not be in excluded_gate_ids: %+v", gid, adv.RecommendedPlan.ExcludedGateIDs)
		}
	}
	if !slices.Contains(adv.RecommendedPlan.DailyGateIDs, gateNone.ID) {
		t.Fatalf("healthy none-risk gate %d missing from daily_gate_ids: %+v", gateNone.ID, adv.RecommendedPlan.DailyGateIDs)
	}

	adviceByKey := map[string]contracts.ScenarioAdvice{}
	for _, item := range adv.Advice {
		adviceByKey[item.ID] = item
	}
	if a, ok := adviceByKey["gate-"+itoa(f.gateB.ID)+"-quota"]; !ok || a.Severity != "critical" {
		t.Fatalf("missing critical quota advice for gate B: %+v", a)
	}
	if a, ok := adviceByKey["gate-"+itoa(f.gateD.ID)+"-quota"]; !ok || a.Severity != "warn" {
		t.Fatalf("missing warn quota advice for gate D: %+v", a)
	}
}

func TestObservationCapGuardrail(t *testing.T) {
	for _, denied := range []string{"node.delete", "exit.delete", "user.delete", "exit.create"} {
		if _, ok := findCap("observation", denied); ok {
			t.Fatalf("observation scope must forbid %s", denied)
		}
	}
	for _, c := range catalog("observation") {
		if !containsStr(c.Sources, "observation") && (c.Risk == "danger" || c.Last || c.Name == "exit.create") {
			t.Fatalf("observation scope leaked forbidden cap %q (risk=%q last=%v)", c.Name, c.Risk, c.Last)
		}
	}
	// Positive: admin dsh scope still retains full capabilities.
	for _, allowed := range []string{"node.delete", "exit.delete", "user.delete", "exit.create"} {
		if _, ok := findCap("dsh", allowed); !ok {
			t.Fatalf("dsh scope must still allow %s", allowed)
		}
	}
	// Positive: observation keeps non-dangerous operational drafts and read evidence.
	for _, allowed := range []string{"proxy.group_create", "proxy.group_update", "node.update", "host.repair", "get_observation_evidence"} {
		if _, ok := findCap("observation", allowed); !ok {
			t.Fatalf("observation scope must still allow %s", allowed)
		}
	}
}

func TestProxyHealthWhyRedaction(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	const (
		secretGateName = "secret-vps-tokyo-99"
		secretIP       = "198.51.100.77"
		secretPort     = "54321"
		secretErr      = "dial tcp 198.51.100.77:54321: connection refused"
	)

	g := s.Store.Ent.Gate.Create().
		SetName(secretGateName).
		SetPublicKey("pk-redact").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost(secretIP).
		SetLastSeenAt(now).
		SetConfigRevision(2).
		SetAppliedRevision(2).
		SetKernelsRunning(map[string]string{"xray": "26.3.27"}).
		SetListeningPorts([]map[string]any{{"port": 443}}).
		SetHost(map[string]any{}).
		SaveX(ctx)
	ex := s.Store.Ent.Exit.Create().
		SetRemark("direct").
		SetTag("direct").
		SetKind("freedom").
		SetEnabled(true).
		SaveX(ctx)
	n := s.Store.Ent.Node.Create().
		SetGateID(g.ID).
		SetName("node-redact").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(443).
		SetExitID(ex.ID).
		SetEnabled(true).
		SaveX(ctx)

	memberRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email":     "member-redact@example.test",
		"password":  "Passw0rd-redact",
		"node_ids":  []int{n.ID},
		"unlimited": true,
	}, 200)
	memberID := int(memberRes["id"].(float64))
	linkRow := s.Store.Ent.Link.Create().
		SetUserID(memberID).
		SetName("l-redact").
		SetToken("tok-redact").
		SetAllNodes(true).
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.Credential.Create().
		SetNodeID(n.ID).
		SetUserID(memberID).
		SetLinkID(linkRow.ID).
		SetStatsKey("u" + itoa(memberID) + "-redact").
		ExecX(ctx)
	member := login(t, s, "member-redact@example.test", "Passw0rd-redact")

	g = s.Store.Ent.Gate.GetX(ctx, g.ID)
	g = s.Store.Ent.Gate.UpdateOneID(g.ID).SetAppliedRevision(g.ConfigRevision).SaveX(ctx)
	fp, err := s.probeFingerprint(ctx, n, g)
	if err != nil {
		t.Fatal(err)
	}
	rawWhy := secretGateName + " " + secretErr
	rawReach, _ := json.Marshal(reachResult{
		Status:  "failed",
		Why:     rawWhy,
		At:      now,
		Binding: fp,
	})
	if err := s.Store.KV.Set(ctx, reachKey(n.ID), string(rawReach), time.Hour); err != nil {
		t.Fatal(err)
	}

	// Authorize admin to node so admin also sees node in /api/v1/proxy.
	adminU := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	s.Store.Ent.User.UpdateOneID(adminU.ID).SetAllNodes(true).ExecX(ctx)
	adminResp := admin.do("GET", "/api/v1/proxy", nil, nil)
	if adminResp.Code != 200 {
		t.Fatalf("admin GET /api/v1/proxy = %d %s", adminResp.Code, adminResp.Body.String())
	}
	if !strings.Contains(adminResp.Body.String(), secretErr) {
		t.Fatalf("admin must see full health.Why (%q), got: %s", secretErr, adminResp.Body.String())
	}

	memberResp := member.do("GET", "/api/v1/proxy", nil, nil)
	if memberResp.Code != 200 {
		t.Fatalf("member GET /api/v1/proxy = %d %s", memberResp.Code, memberResp.Body.String())
	}
	body := memberResp.Body.String()
	for _, leak := range []string{secretGateName, secretIP, secretPort, secretErr, "VPS 已撤销", "VPS 离线", "VPS 配置应用失败"} {
		if strings.Contains(body, leak) {
			t.Fatalf("member /api/v1/proxy leaked %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, "节点当前不可用") {
		t.Fatalf("member /api/v1/proxy missing redacted down message: %s", body)
	}
}

func TestOutboundBridgeScopedToReferencingKernel(t *testing.T) {
	s, _, fake := setupGate(t)
	ctx := t.Context()
	g := s.Store.Ent.Gate.GetX(ctx, int(fake.id))

	// Simulate Gate without cross-kernel outbound bridge support (or needing no bridge at all).
	// Same Gate hosts:
	// - sing-box inbound with hysteria2 chain outbound (native to sing-box, unsupported by Xray)
	// - Xray XHTTP inbound going direct (no route referencing the hy2 outbound)
	cfg := contracts.GateConfig{
		Inbounds: []contracts.Inbound{
			{ID: 1, Tag: "node-1", Kernel: "xray", Protocol: "vless", Port: 443, Network: "xhttp"},
			{ID: 2, Tag: "node-2", Kernel: "sing-box", Protocol: "hysteria2", Port: 8443},
		},
		Outbounds: []contracts.Outbound{
			{ID: 10, Tag: "hy2-chain", Protocol: "hysteria2", Address: "hy2.example.test", Port: 443, Password: "secret"},
		},
		Routes: []contracts.Route{
			{ID: 1, InboundTag: "node-2", OutboundTag: "hy2-chain", Priority: 100},
		},
	}
	need := map[string]bool{"xray": true, "sing-box": true}
	if err := s.compileOutboundBridges(ctx, g, &cfg, need); err != nil {
		t.Fatalf("compileOutboundBridges failed for unreferenced hy2 outbound on xray: %v", err)
	}
	if len(cfg.Bridges) != 0 {
		t.Fatalf("expected 0 bridges, got %+v", cfg.Bridges)
	}
}

func TestDefenseSecurityPrefixRangeQuery(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Seed boundary actions: only "security.*" should match.
	actions := []struct {
		action string
		want   bool
	}{
		{"security.login", true},
		{"security.scan", true},
		{"security-other", false},
		{"security/slash", false},
		{"security0digit", false},
		{"auth.login", false},
	}
	for _, a := range actions {
		s.Store.Ent.Audit.Create().
			SetAction(a.action).
			SetTarget("test").
			SetResult("warn").
			SetIP("203.0.113.10").
			SetCreatedAt(now).
			ExecX(ctx)
	}

	if err := s.ObserveSecurity(ctx, now); err != nil {
		t.Fatalf("ObserveSecurity failed: %v", err)
	}
	events, err := s.recentEvents(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	gotKinds := map[string]bool{}
	for _, e := range events {
		gotKinds[e.Kind] = true
	}
	if !gotKinds["login"] || !gotKinds["scan"] || len(gotKinds) != 2 {
		t.Fatalf("unexpected observed event kinds: %+v", gotKinds)
	}

	// Verify query plan for range predicate uses index on both SQLite and PostgreSQL.
	if s.Store.Driver == "postgres" {
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.QueryContext(ctx, "EXPLAIN SELECT id, action, target, result, ip, detail, created_at FROM audits WHERE id > $1 AND action >= $2 AND action < $3 ORDER BY id ASC LIMIT 50", 0, "security.", "security/")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, line)
		}
		planText := strings.Join(plan, "\n")
		if strings.Contains(planText, "Seq Scan on audits") || !strings.Contains(planText, "Index") {
			t.Fatalf("postgres range query did not use index:\n%s", planText)
		}
	} else {
		rows, err := s.Store.DB.QueryContext(ctx, "EXPLAIN QUERY PLAN SELECT id, action, target, result, ip, detail, created_at FROM audits WHERE id > ? AND action >= ? AND action < ? ORDER BY id ASC LIMIT 50", 0, "security.", "security/")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		planText := strings.Join(plan, "\n")
		if strings.Contains(planText, "SCAN audits") {
			t.Fatalf("range query regressed to full table scan:\n%s", planText)
		}
		if !strings.Contains(planText, "USING INDEX") && !strings.Contains(planText, "USING COVERING INDEX") {
			t.Fatalf("range query did not use index:\n%s", planText)
		}
	}
	// Suppress unused import warnings for helper sanity.
	_ = context.Background
	_ = ent.Client{}
	_ = node.FieldID
	_ = http.StatusOK
	_ = httptest.NewRecorder
}

func TestUoTConstantsMatchKernelconf(t *testing.T) {
	if kernelconf.UoTInboundIDBase != int64(1)<<42 {
		t.Fatalf("unexpected UoTInboundIDBase: %d", kernelconf.UoTInboundIDBase)
	}
	if kernelconf.UoTInboundTagPrefix != "weir-uot-" {
		t.Fatalf("unexpected UoTInboundTagPrefix: %q", kernelconf.UoTInboundTagPrefix)
	}
}

func TestDSHSuperviseIdleZeroSpinAndEnv(t *testing.T) {
	// Default NODE_OPTIONS applied when unset.
	envDefault := dshAgentEnv(func(string) string { return "" })
	if !slices.Contains(envDefault, "NODE_OPTIONS=--max-old-space-size=256") {
		t.Fatalf("missing default NODE_OPTIONS in %+v", envDefault)
	}
	// Preserve caller-supplied NODE_OPTIONS.
	envCustom := dshAgentEnv(func(k string) string {
		if k == "NODE_OPTIONS" {
			return "--max-old-space-size=512"
		}
		return ""
	})
	if !slices.Contains(envCustom, "NODE_OPTIONS=--max-old-space-size=512") {
		t.Fatalf("did not preserve custom NODE_OPTIONS in %+v", envCustom)
	}

	s := &Server{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var calls atomic.Int32
	var active atomic.Bool
	woke := make(chan int32, 10)
	done := make(chan struct{})
	s.wakeDSH()
	go func() {
		defer close(done)
		s.superviseDSHLoop(ctx, 30*time.Millisecond, func(context.Context) bool {
			n := calls.Add(1)
			woke <- n
			return active.Load()
		})
	}()

	// Initial reconcile runs once immediately and returns false -> ticker stopped.
	select {
	case <-woke:
	case <-time.After(time.Second):
		t.Fatal("initial reconcile did not run")
	}
	select {
	case n := <-woke:
		t.Fatalf("idle superviseDSHLoop spun unexpectedly (call #%d)", n)
	case <-time.After(120 * time.Millisecond):
	}

	// Enabling and waking triggers immediate reconcile and resumes periodic ticker.
	active.Store(true)
	s.wakeDSH()
	select {
	case <-woke:
	case <-time.After(time.Second):
		t.Fatal("wakeDSH did not trigger immediate reconcile")
	}
	select {
	case <-woke:
	case <-time.After(time.Second):
		t.Fatal("active superviseDSHLoop did not resume periodic tick")
	}

	// Disabling stops periodic ticker again.
	active.Store(false)
	s.wakeDSH()
	// Drain any buffered wakeup from right before disable.
	time.Sleep(40 * time.Millisecond)
drain:
	for {
		select {
		case <-woke:
		default:
			break drain
		}
	}
	select {
	case n := <-woke:
		t.Fatalf("disabled superviseDSHLoop kept ticking (call #%d)", n)
	case <-time.After(120 * time.Millisecond):
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("superviseDSHLoop did not exit on ctx cancel")
	}
}

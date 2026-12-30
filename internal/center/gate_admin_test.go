package center

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGateAdminEnrichedFieldsAndNonNullEvents(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)

	// 为 Gate 发送一次带网络计数器的心跳以观测流量周期用量，配置限额，并保留 kernel_events 为空以验证非 null 切片。
	rxBytes := uint64(4096)
	txBytes := uint64(8192)
	if code, raw := g.sendHeartbeat(contracts.Heartbeat{
		Version: "v0.9.0",
		Arch:    "amd64",
		Host: &contracts.HostSample{
			ObservedAt: time.Now().UTC(),
			NetRxBytes: &rxBytes,
			NetTxBytes: &txBytes,
		},
	}); code != 200 {
		t.Fatalf("heartbeat = %d %s", code, raw)
	}
	trView := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/admin/gates/%d/traffic", gid), nil, 200)
	mustJSON(t, admin, "PUT", fmt.Sprintf("/api/v1/admin/gates/%d/traffic", gid), map[string]any{
		"quota":     1000 * 1024 * 1024,
		"mode":      "sum",
		"reset_day": 1,
		"revision":  trView["revision"],
	}, 200)

	node := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gid,
		"preset":     "vless-reality",
		"skip_probe": true,
	}, 200)
	nid := int(node["id"].(float64))

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "gate-rich-u1@example.com",
	}, 200)
	uid := int(u["id"].(float64))

	now := time.Now().UTC()
	minuteAt := now.Add(-15 * time.Minute).Truncate(time.Minute)
	if err := s.Store.Ent.RateSample.Create().
		SetUserID(uid).
		SetNodeID(nid).
		SetChainID(0).
		SetAt(minuteAt).
		SetBytes(2_500_000).
		SetSeconds(2).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.Sample.Create().
		SetScope(sample.ScopeGate).
		SetSubjectID(gid).
		SetAt(minuteAt).
		SetTraffic(5_000_000).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.Sample.Create().
		SetScope(sample.ScopeUser).
		SetSubjectID(uid).
		SetAt(minuteAt).
		SetTraffic(1_234_567).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	dayToday := now.Format("2006-01-02")
	dayPrev := now.AddDate(0, 0, -2).Format("2006-01-02")
	for _, d := range []struct {
		day string
		pct float64
	}{
		{day: dayToday, pct: 100},
		{day: dayPrev, pct: 80},
	} {
		if err := s.Store.Ent.GateDailyRollup.Create().
			SetGateID(gid).
			SetDay(d.day).
			SetUptimePct(d.pct).
			SetSampleCount(10).
			SetOnlineMinutes(1000).
			Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}

	listBody := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)
	items := listBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 gate, got %d", len(items))
	}
	listGate := items[0].(map[string]any)
	detailGate := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/admin/gates/%d", gid), nil, 200)

	for label, gv := range map[string]map[string]any{"list": listGate, "detail": detailGate} {
		if _, hasPlace := gv["place"]; !hasPlace {
			t.Fatalf("%s missing place key", label)
		}
		if gv["traffic_quota"].(float64) != float64(1000*1024*1024) {
			t.Fatalf("%s traffic_quota = %v", label, gv["traffic_quota"])
		}
		if _, ok := gv["traffic_used"].(float64); !ok {
			t.Fatalf("%s traffic_used should be numeric, got %T (%v)", label, gv["traffic_used"], gv["traffic_used"])
		}
		if p90, ok := gv["rate_p90_bps"].(float64); !ok || p90 <= 0 {
			t.Fatalf("%s expected positive rate_p90_bps, got %v", label, gv["rate_p90_bps"])
		}
		if pt24, ok := gv["proxy_traffic_24h"].(float64); !ok || pt24 < 5_000_000 {
			t.Fatalf("%s expected proxy_traffic_24h >= 5000000, got %v", label, gv["proxy_traffic_24h"])
		}
		if pt7d, ok := gv["proxy_traffic_7d"].(float64); !ok || pt7d < 5_000_000 {
			t.Fatalf("%s expected proxy_traffic_7d >= 5000000, got %v", label, gv["proxy_traffic_7d"])
		}
		if au, ok := gv["active_users_24h"].(float64); !ok || au < 1 {
			t.Fatalf("%s expected active_users_24h >= 1, got %v", label, gv["active_users_24h"])
		}
		if u7, ok := gv["uptime_7d_pct"].(float64); !ok || u7 != 90 {
			t.Fatalf("%s expected uptime_7d_pct = 90, got %v", label, gv["uptime_7d_pct"])
		}
		if u30, ok := gv["uptime_30d_pct"].(float64); !ok || u30 != 90 {
			t.Fatalf("%s expected uptime_30d_pct = 90, got %v", label, gv["uptime_30d_pct"])
		}
		if u90, ok := gv["uptime_90d_pct"].(float64); !ok || u90 != 90 {
			t.Fatalf("%s expected uptime_90d_pct = 90, got %v", label, gv["uptime_90d_pct"])
		}
		eventsRaw, ok := gv["kernel_events"]
		if !ok || eventsRaw == nil {
			t.Fatalf("%s expected non-null kernel_events slice, got %v", label, eventsRaw)
		}
		if _, isSlice := eventsRaw.([]any); !isSlice {
			t.Fatalf("%s kernel_events expected array, got %T", label, eventsRaw)
		}
	}

	// 新建一个没有任何 rollup / 速率样本的 Gate，确认缺失指标保持 nil/null 而不是 0。
	g2 := pairFakeGate(t, admin)
	g2Detail := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/admin/gates/%d", g2.id), nil, 200)
	for _, key := range []string{"traffic_used", "rate_p90_bps", "uptime_7d_pct", "uptime_30d_pct", "uptime_90d_pct"} {
		if g2Detail[key] != nil {
			t.Fatalf("expected %s to be null when unknown, got %v", key, g2Detail[key])
		}
	}
	if g2Detail["kernel_events"] == nil {
		t.Fatalf("expected non-null empty kernel_events array for gate without events")
	}
}

func TestDSHArchiveAndHistoryToolsRedactFinancialFields(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)

	// 给活跃 Gate 写入财务字段（ADR 0046 严禁泄露给 dsh）。
	mustJSON(t, admin, "PATCH", fmt.Sprintf("/api/v1/admin/gates/%d", gid), map[string]any{
		"provider_name":        "SECRET_PROVIDER_ACTIVE_XYZ",
		"provider_url":         "https://secret-billing.example.invalid/active",
		"renewal_cycle":        "monthly",
		"renewal_amount_minor": 19900,
		"renewal_currency":     "CNY",
		"billing_note":         "SECRET_BILLING_NOTE_ACTIVE_XYZ",
	}, 200)

	now := time.Now().UTC()
	hourAt := now.Add(-2 * time.Hour).Truncate(time.Hour)
	directExit := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid)).OnlyX(ctx)
	activeNode := s.Store.Ent.Node.Create().SetGateID(gid).SetExitID(directExit.ID).SetName("Active-History-Node").SetKernel("xray").SetProtocol("vless").SetPort(24201).SaveX(ctx)
	peakAt := time.Date(now.Year(), now.Month(), now.Day(), 13, 0, 0, 0, time.UTC)
	if !peakAt.Before(now) {
		peakAt = peakAt.Add(-24 * time.Hour)
	}
	if err := s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(activeNode.ID).SetAt(peakAt).SetBytes(4 << 20).SetSeconds(2).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.GateHourlyRollup.Create().
		SetGateID(gid).
		SetBucketAt(hourAt).
		SetCPUAvg(18.5).
		SetCPUMax(42.0).
		SetMemAvg(35.0).
		SetDiskMax(50.0).
		SetSampleCount(12).
		SetOnlineMinutes(60).
		SetRxBpsAvg(1024).
		SetTxBpsAvg(2048).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// 写入一条已退役 GateArchive，内含全部财务敏感字段与字符串标记。
	const archivedGateID = 9001
	if err := s.Store.Ent.GateArchive.Create().
		SetGateID(archivedGateID).
		SetName("retired-edge-01").
		SetRole("edge").
		SetHostname("retired-host").
		SetPublicHost("198.51.100.77").
		SetArch("amd64").
		SetVersion("v0.9.0").
		SetPlaceJSON(map[string]any{"country": "JP", "city": "Tokyo"}).
		SetNodeNamesJSON(map[string]string{"1": "Node-Tokyo-A", "2": "Node-Tokyo-B"}).
		SetAssetJSON(map[string]any{
			"provider_name":        "SECRET_PROVIDER_ARCHIVE_ABC",
			"provider_url":         "https://secret-billing.example.invalid/archive",
			"renewal_cycle":        "yearly",
			"renewal_amount_minor": 88800,
			"renewal_currency":     "USD",
			"billing_note":         "SECRET_BILLING_NOTE_ARCHIVE_ABC",
		}).
		SetCreatedAt(now.Add(-72 * time.Hour)).
		SetDeletedAt(now.Add(-1 * time.Hour)).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.GateDailyRollup.Create().
		SetGateID(archivedGateID).
		SetDay(now.AddDate(0, 0, -1).Format("2006-01-02")).
		SetCPUAvg(11.2).
		SetCPUMax(22.4).
		SetMemAvg(40.1).
		SetDiskMax(55.0).
		SetUptimePct(99.5).
		SetSampleCount(1440).
		SetOnlineMinutes(1433).
		SetRxBytes(5000).
		SetTxBytes(9000).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.RateDailyRollup.Create().
		SetGateID(archivedGateID).
		SetNodeID(1).
		SetChainID(0).
		SetDay(now.AddDate(0, 0, -1).Format("2006-01-02")).
		SetValidMinutes(12).
		SetTotalBytes(120000).
		SetP50Bps(75000).
		SetP90Bps(96000).
		SetPeakP90Bps(150000).
		SetMaxBps(160000).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.NodeProbeHistory.Create().
		SetGateID(archivedGateID).
		SetNodeID(1).
		SetNodeName("Node-Tokyo-A").
		SetAt(now.Add(-3 * time.Hour)).
		SetStatus("ok").
		SetTCPMs(45).
		SetUDPStatus("ok").
		SetProbeBps(85000).
		SetLocation("gate").
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	m, err := s.ensureMCP()
	if err != nil {
		t.Fatal(err)
	}
	h := s.mcpHandler(m)

	// 验证 tools/list 已包含这两个新只读工具。
	_, list := mcpCall(t, h, m.webToken, "tools/list", nil)
	foundTools := map[string]bool{}
	for _, raw := range list["tools"].([]any) {
		foundTools[raw.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"list_gate_archives", "get_gate_history"} {
		if !foundTools[want] {
			t.Fatalf("missing MCP tool %q in tools/list", want)
		}
	}

	forbiddenSubstrings := []string{
		"provider_name",
		"provider_url",
		"renewal_cycle",
		"renewal_amount_minor",
		"renewal_currency",
		"billing_note",
		"asset_json",
		"SECRET_PROVIDER_ACTIVE_XYZ",
		"SECRET_BILLING_NOTE_ACTIVE_XYZ",
		"SECRET_PROVIDER_ARCHIVE_ABC",
		"SECRET_BILLING_NOTE_ARCHIVE_ABC",
		"secret-billing.example.invalid",
	}

	// 1) list_gate_archives
	archText, isErr := toolText(t, h, m.webToken, "list_gate_archives", map[string]any{})
	if isErr {
		t.Fatalf("list_gate_archives returned error: %s", archText)
	}
	for _, bad := range forbiddenSubstrings {
		if strings.Contains(archText, bad) {
			t.Fatalf("list_gate_archives leaked forbidden string %q in: %s", bad, archText)
		}
	}
	var archItems []any
	if err := json.Unmarshal([]byte(archText), &archItems); err != nil {
		t.Fatal(err)
	}
	if len(archItems) != 1 {
		t.Fatalf("expected 1 archive item, got %d", len(archItems))
	}
	archItem := archItems[0].(map[string]any)
	if int(archItem["gate_id"].(float64)) != archivedGateID || archItem["name"] != "retired-edge-01" {
		t.Fatalf("unexpected archive item: %+v", archItem)
	}

	// 2) get_gate_history (active & archived)
	for _, tc := range []struct {
		gateID   int
		rng      string
		archived bool
	}{
		{gateID: gid, rng: "7d", archived: false},
		{gateID: archivedGateID, rng: "90d", archived: true},
	} {
		histText, isErr := toolText(t, h, m.webToken, "get_gate_history", map[string]any{
			"gate_id": tc.gateID,
			"range":   tc.rng,
		})
		if isErr {
			t.Fatalf("get_gate_history(gate=%d) returned error: %s", tc.gateID, histText)
		}
		for _, bad := range forbiddenSubstrings {
			if strings.Contains(histText, bad) {
				t.Fatalf("get_gate_history(gate=%d) leaked forbidden string %q in: %s", tc.gateID, bad, histText)
			}
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(histText), &out); err != nil {
			t.Fatal(err)
		}
		if out["archived"] != tc.archived {
			t.Fatalf("gate %d archived=%v want %v", tc.gateID, out["archived"], tc.archived)
		}
		if out["summary"] == nil || out["rate_summary"] == nil || out["recent_probes"] == nil || out["kernel_events"] == nil {
			t.Fatalf("gate %d missing expected summary fields: %s", tc.gateID, histText)
		}
		rateSummary := out["rate_summary"].([]any)
		if len(rateSummary) == 0 {
			t.Fatalf("gate %d expected non-empty rate_summary: %s", tc.gateID, histText)
		}
		sr := rateSummary[0].(map[string]any)
		if tc.archived {
			if sr["quantile_source"] != "rollup_buckets" || sr["p50_bps"] != nil || sr["p90_bps"] != nil || sr["peak_p90_bps"] != nil {
				t.Fatalf("archived gate must report rollup_buckets without fabricated bucket-of-bucket quantiles: %v", sr)
			}
			if sr["max_bucket_p90_bps"] != float64(96000) || sr["max_bucket_peak_p90_bps"] != float64(150000) {
				t.Fatalf("archived gate bucket extremums mismatch: %v", sr)
			}
		} else {
			if sr["quantile_source"] != "raw_samples" || sr["p90_bps"] == nil || sr["peak_p90_bps"] == nil {
				t.Fatalf("active gate within detail window must compute exact raw_samples quantiles: %v", sr)
			}
		}
	}
}

func TestSSEBusinessEmissions(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)

	collectSince := func(seq uint64) []consoleNudge {
		nudges, _, _ := s.events.since(seq)
		return nudges
	}
	hasNudge := func(nudges []consoleNudge, kind, key string, uid int) bool {
		for _, n := range nudges {
			if n.Kind == kind && (key == "*" || n.Key == key) && (uid == 0 || n.UID == uid) {
				return true
			}
		}
		return false
	}

	// 1) Gate 离线标记（CheckpointOfflineGates）-> gate + sync
	if code, raw := g.sendHeartbeat(contracts.Heartbeat{
		Version: "v0.9.0",
		Arch:    "amd64",
		Host:    &contracts.HostSample{ObservedAt: time.Now().UTC()},
	}); code != 200 {
		t.Fatalf("heartbeat = %d %s", code, raw)
	}
	_, seq, _ := s.events.since(^uint64(0))
	if err := s.CheckpointOfflineGates(ctx, time.Now().UTC().Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	n1 := collectSince(seq)
	if !hasNudge(n1, "gate", fmt.Sprint(gid), 0) || !hasNudge(n1, "sync", "", 0) {
		t.Fatalf("expected gate + sync nudges on CheckpointOfflineGates, got %+v", n1)
	}

	// 2) Gate KernelEvents(crash) -> gate + notices；agentState failed revision -> gate + sync
	_, seq, _ = s.events.since(^uint64(0))
	if code, raw := g.sendHeartbeat(contracts.Heartbeat{
		Version: "v0.9.0",
		Arch:    "amd64",
		Host:    &contracts.HostSample{ObservedAt: time.Now().UTC()},
		KernelEvents: []contracts.KernelEvent{
			{Kind: "crash", Kernel: "xray", At: time.Now().UTC(), Reason: "exit status 2"},
		},
	}); code != 200 {
		t.Fatalf("heartbeat = %d %s", code, raw)
	}
	n2 := collectSince(seq)
	if !hasNudge(n2, "gate", fmt.Sprint(gid), 0) || !hasNudge(n2, "notices", "", 0) {
		t.Fatalf("expected gate + notices nudges on kernel crash heartbeat, got %+v", n2)
	}

	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gid,
		"preset":     "vless-reality",
		"skip_probe": true,
	}, 200)
	_, seq, _ = s.events.since(^uint64(0))
	code, raw := g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 0,
		FailedRevision:  1,
		Error:           "apply failed",
	})
	if code != 200 {
		t.Fatalf("agent state = %d %s", code, raw)
	}
	n3 := collectSince(seq)
	if !hasNudge(n3, "gate", fmt.Sprint(gid), 0) || !hasNudge(n3, "sync", "", 0) {
		t.Fatalf("expected gate + sync nudges on agentState failure, got %+v", n3)
	}

	// 3) RequestCredSync -> sync
	_, seq, _ = s.events.since(^uint64(0))
	s.RequestCredSync(ctx)
	if n := collectSince(seq); !hasNudge(n, "sync", "", 0) {
		t.Fatalf("expected sync nudge on RequestCredSync, got %+v", n)
	}

	// 4) Exits CRUD -> exits
	_, seq, _ = s.events.since(^uint64(0))
	createdExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"remark":  "sse-exit",
		"kind":    "socks5",
		"address": "203.0.113.88",
		"port":    1080,
	}, 200)
	eid := int(createdExit["id"].(float64))
	if n := collectSince(seq); !hasNudge(n, "exits", "*", 0) {
		t.Fatalf("expected exits nudge on saveExit, got %+v", n)
	}
	preview := mustJSON(t, admin, "GET", fmt.Sprintf("/api/v1/admin/exits/%d/delete-preview", eid), nil, 200)
	_, seq, _ = s.events.since(^uint64(0))
	if w := admin.do("DELETE", fmt.Sprintf("/api/v1/admin/exits/%d", eid), map[string]any{"preview_token": preview["preview_token"]}, nil); w.Code != 204 {
		t.Fatalf("DELETE exit = %d %s", w.Code, w.Body.String())
	}
	if n := collectSince(seq); !hasNudge(n, "exits", fmt.Sprint(eid), 0) {
		t.Fatalf("expected exits nudge on deleteExit, got %+v", n)
	}

	// 5) Rollout mode -> rollout
	_, seq, _ = s.events.since(^uint64(0))
	mustJSON(t, admin, "PUT", "/api/v1/admin/rollout/gate/mode", map[string]any{"mode": "manual"}, 200)
	if n := collectSince(seq); !hasNudge(n, "rollout", "gate-rollout", 0) {
		t.Fatalf("expected rollout nudge on putGateRolloutMode, got %+v", n)
	}

	// 6) Defense judge delete & markEvent -> judge + defense + notices
	_, seq, _ = s.events.since(^uint64(0))
	if w := admin.do("DELETE", "/api/v1/admin/defense/judge", nil, nil); w.Code != 204 {
		t.Fatalf("DELETE judge = %d %s", w.Code, w.Body.String())
	}
	if n := collectSince(seq); !hasNudge(n, "judge", "", 0) || !hasNudge(n, "defense", "", 0) {
		t.Fatalf("expected judge + defense nudges on deleteJudge, got %+v", n)
	}
	if err := s.saveEvent(ctx, &SecurityEvent{
		ID:        77,
		Kind:      "brute",
		Scope:     "center",
		Severity:  "high",
		SourceIP:  "203.0.113.10",
		Failures:  10,
		Status:    "new",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	_, seq, _ = s.events.since(^uint64(0))
	s.markEvent(ctx, 77, "dismissed", "ok")
	nDef := collectSince(seq)
	if !hasNudge(nDef, "defense", "77", 0) || !hasNudge(nDef, "notices", "", 0) {
		t.Fatalf("expected defense + notices nudges on markEvent, got %+v", nDef)
	}

	// 7) DSH settings -> dsh
	_, seq, _ = s.events.since(^uint64(0))
	mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": false}, 200)
	if n := collectSince(seq); !hasNudge(n, "dsh", "", 0) {
		t.Fatalf("expected dsh nudge on putDSHSettings, got %+v", n)
	}

	// 8) Users quota reset -> user-scoped "me" nudge
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "sse-user@example.com",
	}, 200)
	uid := int(u["id"].(float64))
	_, seq, _ = s.events.since(^uint64(0))
	if w := admin.do("POST", fmt.Sprintf("/api/v1/admin/users/%d/reset-usage", uid), nil, nil); w.Code != 204 {
		t.Fatalf("POST reset-usage = %d %s", w.Code, w.Body.String())
	}
	if n := collectSince(seq); !hasNudge(n, "me", "", uid) {
		t.Fatalf("expected me nudge for uid %d on reset-usage, got %+v", uid, n)
	}
}

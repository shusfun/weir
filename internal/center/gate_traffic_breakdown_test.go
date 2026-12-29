package center

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

func seedGateDailyBilled(t *testing.T, s *Server, gid int, day time.Time, rx, tx uint64, mode string) {
	t.Helper()
	dayStr := day.UTC().Format("2006-01-02")
	d := gateTrafficDaily{
		Day:        dayStr,
		GateID:     gid,
		RX:         rx,
		TX:         tx,
		Billed:     dailyBilledBytes(rx, tx, mode),
		Mode:       mode,
		ObservedAt: day.UTC(),
	}
	s.Store.Ent.Resource.Create().
		SetKind(gateTrafficDailyKind).
		SetKey(dayStr + ":" + itoa(gid)).
		SetOwnerID(gid).
		SetData(mustToMap(t, d)).
		ExecX(t.Context())
}

func seedUserDailyUsage(t *testing.T, s *Server, day time.Time, gid, uid, nid, cid int, bytes int64) {
	t.Helper()
	dayStr := day.UTC().Format("2006-01-02")
	key := dayStr + ":" + itoa(gid) + ":" + itoa(uid) + ":" + itoa(nid) + ":" + itoa(cid)
	v := dailyUsage{
		Day:        dayStr,
		GateID:     gid,
		UserID:     uid,
		NodeID:     nid,
		ChainID:    cid,
		Bytes:      bytes,
		ObservedAt: day.UTC(),
	}
	s.Store.Ent.Resource.Create().
		SetKind(dailyUsageKind).
		SetKey(key).
		SetOwnerID(uid).
		SetData(mustToMap(t, v)).
		ExecX(t.Context())
}

func TestGateTrafficBreakdownAndForecastWithData(t *testing.T) {
	parallelTest(t)
	s, admin, landing := setupGate(t)
	ctx := context.Background()
	landingID := int(landing.id)
	path := "/api/v1/admin/gates/" + itoa(landingID) + "/traffic"

	// Create a second Gate acting as relay entry, plus a third Gate whose binding overrides away.
	entry := s.Store.Ent.Gate.Create().SetName("entry-west-01").SetPublicKey("entry-pub-key").SetStatus(gate.StatusActive).SaveX(ctx)
	other := s.Store.Ent.Gate.Create().SetName("OtherEntry").SetPublicKey("other-pub-key").SetStatus(gate.StatusActive).SaveX(ctx)
	adminUser := s.Store.Ent.User.Create().SetEmail("admin-relay@example.test").SetName("管理员").SetPasswordHash("x").SaveX(ctx)

	freedomExit := s.Store.Ent.Exit.Create().SetGateID(landingID).SetKind(entexit.KindFreedom).SetTag("direct-l").SaveX(ctx)
	landingNode := s.Store.Ent.Node.Create().
		SetGateID(landingID).
		SetRole(node.RoleRelay).
		SetName("landing-node").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(freedomExit.ID).
		SaveX(ctx)
	nodeExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindNode).
		SetExitNodeID(landingNode.ID).
		SetTag("to-landing").
		SaveX(ctx)
	entryFreedom := s.Store.Ent.Exit.Create().SetGateID(entry.ID).SetKind(entexit.KindFreedom).SetTag("direct-e").SaveX(ctx)
	entryNode := s.Store.Ent.Node.Create().
		SetGateID(entry.ID).
		SetRole(node.RoleClient).
		SetName("entry-node").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(entryFreedom.ID).
		SaveX(ctx)
	relayChain := s.Store.Ent.Chain.Create().
		SetUserID(adminUser.ID).
		SetName("entry-to-landing").
		SetEntryNodeID(entryNode.ID).
		SetExitID(nodeExit.ID).
		SetEnabled(true).
		SaveX(ctx)
	// Node-level relay (ChainID=0) on entry Gate also pointing to landingNode.
	entryRelayNode := s.Store.Ent.Node.Create().
		SetGateID(entry.ID).
		SetRole(node.RoleClient).
		SetName("entry-relay-node").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(nodeExit.ID).
		SaveX(ctx)
	// Gate "other" overrides nodeExit via ExitBinding to socks5 so its traffic must NOT be attributed to landing.
	otherNode := s.Store.Ent.Node.Create().
		SetGateID(other.ID).
		SetRole(node.RoleClient).
		SetName("other-node").
		SetKernel("xray").
		SetProtocol("vless").
		SetExitID(nodeExit.ID).
		SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(nodeExit.ID).
		SetGateID(other.ID).
		SetKind(exitbinding.KindSocks5).
		SetAddress("203.0.113.10").
		SetPort(1080).
		SetStatus(exitbinding.StatusApplied).
		SetVerifiedAt(time.Now().UTC()).
		SaveX(ctx)

	// Record 2 physical NIC heartbeat samples establishing ens17 and excluded virtual ifaces.
	now := time.Now().UTC().Add(-10 * time.Second)
	rx1, tx1 := uint64(1000), uint64(2000)
	if err := s.recordGateNetwork(ctx, landingID, &contracts.HostSample{
		ObservedAt:            now,
		BootID:                "boot-1",
		PhysicalIface:         "ens17",
		ExcludedVirtualIfaces: []string{"br-abc", "docker0", "veth1"},
		NetRxBytes:            &rx1,
		NetTxBytes:            &tx1,
	}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rx2, tx2 := uint64(1500), uint64(2500)
	if err := s.recordGateNetwork(ctx, landingID, &contracts.HostSample{
		ObservedAt:            now.Add(2 * time.Second),
		BootID:                "boot-1",
		PhysicalIface:         "ens17",
		ExcludedVirtualIfaces: []string{"br-abc", "docker0", "veth1"},
		NetRxBytes:            &rx2,
		NetTxBytes:            &tx2,
	}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}

	// Seed 2 prior days of physical NIC daily totals (today already has 1000 billed from heartbeat above).
	seedGateDailyBilled(t, s, landingID, now.AddDate(0, 0, -1), 1000, 1000, "sum")
	seedGateDailyBilled(t, s, landingID, now.AddDate(0, 0, -2), 1500, 1500, "sum")
	// Total physical over 3 days = 1000 + 2000 + 3000 = 6000; daily avg = 2000.

	// Seed user metering: direct=500, chain relay=1200, node relay=300, overridden other=9999.
	seedUserDailyUsage(t, s, now, landingID, adminUser.ID, landingNode.ID, 0, 500)
	seedUserDailyUsage(t, s, now, entry.ID, adminUser.ID, entryNode.ID, relayChain.ID, 1200)
	seedUserDailyUsage(t, s, now, entry.ID, adminUser.ID, entryRelayNode.ID, 0, 300)
	seedUserDailyUsage(t, s, now, other.ID, adminUser.ID, otherNode.ID, 0, 9999)

	// Set quota so projected >= 100% triggers "critical" (current period used is 1000, daily avg is 2000).
	initial := mustJSON(t, admin, "GET", path, nil, 200)
	mustJSON(t, admin, "PUT", path, map[string]any{
		"quota":     1500,
		"mode":      "sum",
		"reset_day": 1,
		"revision":  initial["revision"],
	}, 200)

	res := mustJSON(t, admin, "GET", path+"?days=7", nil, 200)
	if res["physical_iface"] != "ens17" {
		t.Fatalf("expected physical_iface=ens17, got %v", res["physical_iface"])
	}
	excluded := res["excluded_virtual_ifaces"].([]any)
	if len(excluded) != 3 || excluded[0] != "br-abc" || excluded[1] != "docker0" || excluded[2] != "veth1" {
		t.Fatalf("unexpected excluded_virtual_ifaces: %v", excluded)
	}

	bd := res["breakdown"].(map[string]any)
	if bd["direct_proxy_bytes"] != float64(500) {
		t.Fatalf("expected direct_proxy_bytes=500, got %v", bd["direct_proxy_bytes"])
	}
	if bd["relay_landing_bytes"] != float64(1500) {
		t.Fatalf("expected relay_landing_bytes=1500, got %v", bd["relay_landing_bytes"])
	}
	if bd["non_proxy_bytes"] != float64(4000) {
		t.Fatalf("expected non_proxy_bytes=4000, got %v", bd["non_proxy_bytes"])
	}
	byEntry := bd["relay_by_entry"].([]any)
	if len(byEntry) != 1 {
		t.Fatalf("expected 1 relay_by_entry, got %v", byEntry)
	}
	e0 := byEntry[0].(map[string]any)
	if e0["gate_id"] != float64(entry.ID) || e0["gate_name"] != "entry-west-01" || e0["bytes"] != float64(1500) {
		t.Fatalf("unexpected relay_by_entry[0]: %v", e0)
	}
	byUser := bd["relay_by_user"].([]any)
	if len(byUser) != 1 {
		t.Fatalf("expected 1 relay_by_user, got %v", byUser)
	}
	u0 := byUser[0].(map[string]any)
	if u0["user_id"] != float64(adminUser.ID) || u0["user_name"] != "管理员" || u0["bytes"] != float64(1500) {
		t.Fatalf("unexpected relay_by_user[0]: %v", u0)
	}

	fc := res["forecast"].(map[string]any)
	if fc["daily_avg_bytes"] != float64(2000) {
		t.Fatalf("expected daily_avg_bytes=2000, got %v", fc["daily_avg_bytes"])
	}
	if fc["projected_monthly_bytes"] == nil {
		t.Fatalf("expected projected_monthly_bytes non-nil, got %v", fc)
	}
	if fc["estimated_days_left"] != float64(0.25) {
		t.Fatalf("expected estimated_days_left=0.25 ((1500-1000)/2000), got %v", fc["estimated_days_left"])
	}
	if fc["quota_risk"] != "critical" {
		t.Fatalf("expected quota_risk=critical, got %v", fc["quota_risk"])
	}

	// Non-admin must be rejected with 403.
	mu := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "member-traffic@example.test", "all_nodes": true,
	}, 200)
	member := login(t, s, "member-traffic@example.test", mu["password"].(string))
	member.router = admin.router
	mustJSON(t, member, "GET", path+"?days=7", nil, 403)
}

func TestGateTrafficBreakdownMissingUserMetering(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)
	path := "/api/v1/admin/gates/" + itoa(gid) + "/traffic"

	now := time.Now().UTC().Add(-10 * time.Second)
	rx1, tx1 := uint64(100), uint64(200)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now, BootID: "b1", PhysicalIface: "eth0", NetRxBytes: &rx1, NetTxBytes: &tx1}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rx2, tx2 := uint64(600), uint64(700)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now.Add(2 * time.Second), BootID: "b1", PhysicalIface: "eth0", NetRxBytes: &rx2, NetTxBytes: &tx2}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}

	res := mustJSON(t, admin, "GET", path+"?days=7", nil, 200)
	bd := res["breakdown"].(map[string]any)
	// No user metering exists -> direct_proxy_bytes and non_proxy_bytes MUST be null, never 0.
	if bd["direct_proxy_bytes"] != nil {
		t.Fatalf("expected direct_proxy_bytes=null when no user metering, got %v", bd["direct_proxy_bytes"])
	}
	if bd["non_proxy_bytes"] != nil {
		t.Fatalf("expected non_proxy_bytes=null when direct is null, got %v", bd["non_proxy_bytes"])
	}
	if bd["relay_by_entry"] == nil || len(bd["relay_by_entry"].([]any)) != 0 {
		t.Fatalf("expected empty relay_by_entry array, got %v", bd["relay_by_entry"])
	}
	if bd["relay_by_user"] == nil || len(bd["relay_by_user"].([]any)) != 0 {
		t.Fatalf("expected empty relay_by_user array, got %v", bd["relay_by_user"])
	}
	// Observed physical iface with zero virtual ifaces returns empty array (not null).
	raw, _ := json.Marshal(res["excluded_virtual_ifaces"])
	if string(raw) != "[]" {
		t.Fatalf("expected excluded_virtual_ifaces=[], got %s", raw)
	}
}

func TestGateTrafficForecastNoQuotaAndInsufficientDays(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := context.Background()
	gid := int(g.id)
	path := "/api/v1/admin/gates/" + itoa(gid) + "/traffic"

	now := time.Now().UTC().Add(-10 * time.Second)
	rx1, tx1 := uint64(0), uint64(0)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now, BootID: "b1", PhysicalIface: "ens3", NetRxBytes: &rx1, NetTxBytes: &tx1}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rx2, tx2 := uint64(500), uint64(500)
	if err := s.recordGateNetwork(ctx, gid, &contracts.HostSample{ObservedAt: now.Add(2 * time.Second), BootID: "b1", PhysicalIface: "ens3", NetRxBytes: &rx2, NetTxBytes: &tx2}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	// Only 2 days of data (today + yesterday) -> insufficient (< 3 days).
	seedGateDailyBilled(t, s, gid, now.AddDate(0, 0, -1), 500, 500, "sum")
	res2 := mustJSON(t, admin, "GET", path+"?days=7", nil, 200)
	fc2 := res2["forecast"].(map[string]any)
	if fc2["daily_avg_bytes"] != nil || fc2["projected_monthly_bytes"] != nil || fc2["estimated_days_left"] != nil || fc2["quota_risk"] != "unknown" {
		t.Fatalf("expected unknown forecast with <3 known days, got %v", fc2)
	}

	// Add a 3rd day while quota remains 0 -> estimated_days_left=null, quota_risk="none".
	seedGateDailyBilled(t, s, gid, now.AddDate(0, 0, -2), 500, 500, "sum")
	res3 := mustJSON(t, admin, "GET", path+"?days=7", nil, 200)
	fc3 := res3["forecast"].(map[string]any)
	if fc3["daily_avg_bytes"] != float64(1000) {
		t.Fatalf("expected daily_avg_bytes=1000, got %v", fc3["daily_avg_bytes"])
	}
	if fc3["projected_monthly_bytes"] == nil {
		t.Fatalf("expected projected_monthly_bytes non-nil with 3 days, got %v", fc3)
	}
	if fc3["estimated_days_left"] != nil {
		t.Fatalf("expected estimated_days_left=null when quota=0, got %v", fc3["estimated_days_left"])
	}
	if fc3["quota_risk"] != quotaRiskWhenNoQuota {
		t.Fatalf("expected quota_risk=%q when quota=0, got %v", quotaRiskWhenNoQuota, fc3["quota_risk"])
	}
}

func TestGateTrafficBreakdownNegativeNonProxyIsNullAndCapsTop20(t *testing.T) {
	parallelTest(t)
	s, admin, landing := setupGate(t)
	ctx := context.Background()
	landingID := int(landing.id)
	path := "/api/v1/admin/gates/" + itoa(landingID) + "/traffic"

	freedomExit := s.Store.Ent.Exit.Create().SetGateID(landingID).SetKind(entexit.KindFreedom).SetTag("direct-cap").SaveX(ctx)
	landingNode := s.Store.Ent.Node.Create().SetGateID(landingID).SetRole(node.RoleRelay).SetName("ln").SetKernel("xray").SetProtocol("vless").SetExitID(freedomExit.ID).SaveX(ctx)
	nodeExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindNode).SetExitNodeID(landingNode.ID).SetTag("to-ln").SaveX(ctx)

	now := time.Now().UTC()
	seedGateDailyBilled(t, s, landingID, now, 100, 100, "sum") // physical = 200

	// 25 entry gates & 25 users relaying into landingNode; total > physical -> non_proxy_bytes must be null.
	for i := 1; i <= 25; i++ {
		eg := s.Store.Ent.Gate.Create().SetName("entry-" + itoa(i)).SetPublicKey("pub-cap-" + itoa(i)).SetStatus(gate.StatusActive).SaveX(ctx)
		en := s.Store.Ent.Node.Create().SetGateID(eg.ID).SetRole(node.RoleClient).SetName("en-" + itoa(i)).SetKernel("xray").SetProtocol("vless").SetExitID(nodeExit.ID).SaveX(ctx)
		u := s.Store.Ent.User.Create().SetEmail("u" + itoa(i) + "@example.test").SetName("U" + itoa(i)).SetPasswordHash("x").SaveX(ctx)
		seedUserDailyUsage(t, s, now, eg.ID, u.ID, en.ID, 0, int64(i*10))
	}
	seedUserDailyUsage(t, s, now, landingID, 1, landingNode.ID, 0, 50)

	res := mustJSON(t, admin, "GET", path+"?days=7", nil, 200)
	bd := res["breakdown"].(map[string]any)
	if bd["non_proxy_bytes"] != nil {
		t.Fatalf("expected non_proxy_bytes=null when proxy bytes exceed physical bytes, got %v", bd["non_proxy_bytes"])
	}
	byEntry := bd["relay_by_entry"].([]any)
	byUser := bd["relay_by_user"].([]any)
	if len(byEntry) != 20 || len(byUser) != 20 {
		t.Fatalf("expected top 20 cap, got entry=%d user=%d", len(byEntry), len(byUser))
	}
	if byEntry[0].(map[string]any)["bytes"] != float64(250) || byEntry[19].(map[string]any)["bytes"] != float64(60) {
		t.Fatalf("unexpected entry sort order: first=%v last=%v", byEntry[0], byEntry[19])
	}
	if byUser[0].(map[string]any)["bytes"] != float64(250) || byUser[19].(map[string]any)["bytes"] != float64(60) {
		t.Fatalf("unexpected user sort order: first=%v last=%v", byUser[0], byUser[19])
	}
}

func TestAdvanceNetworkUsageDeltaPhysicalIfaceSwitch(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	rx1, tx1 := uint64(1000), uint64(2000)
	v, drx, dtx, err := advanceNetworkUsageDelta(gateNetworkUsage{}, &contracts.HostSample{
		ObservedAt:    now,
		BootID:        "boot-1",
		PhysicalIface: "ens17",
		NetRxBytes:    &rx1,
		NetTxBytes:    &tx1,
	}, 1)
	if err != nil || drx != 0 || dtx != 0 || v.PhysicalIface != "ens17" {
		t.Fatalf("baseline mismatch: %+v drx=%d dtx=%d err=%v", v, drx, dtx, err)
	}
	// Switching physical NIC with higher counters must NOT add a bogus diff.
	rx2, tx2 := uint64(90000), uint64(80000)
	v2, drx2, dtx2, err := advanceNetworkUsageDelta(v, &contracts.HostSample{
		ObservedAt:    now.Add(10 * time.Second),
		BootID:        "boot-1",
		PhysicalIface: "ens18",
		NetRxBytes:    &rx2,
		NetTxBytes:    &tx2,
	}, 1)
	if err != nil || drx2 != 0 || dtx2 != 0 || !v2.Partial || v2.PhysicalIface != "ens18" {
		t.Fatalf("switch mismatch: %+v drx=%d dtx=%d err=%v", v2, drx2, dtx2, err)
	}
}

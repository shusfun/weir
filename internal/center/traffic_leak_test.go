package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

func TestTombstoneCreationSnapshotAndSyncReasons(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	n1Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "HK-Node-1", "preset": "vless-reality", "skip_probe": true}, 200)
	n2Res := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "HK-Node-2", "preset": "ss2022", "skip_probe": true}, 200)
	n1ID := int(n1Res["id"].(float64))
	n2ID := int(n2Res["id"].(float64))

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"name": "Alice", "email": "alice-tomb@example.test", "password": "Tombstone2026!",
		"all_nodes": false, "node_ids": []int{n1ID, n2ID}, "unlimited": true,
	}, 200)
	uid := int(uRes["id"].(float64))
	links := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links", nil, 200)["items"].([]any)
	lid := int(links[0].(map[string]any)["id"].(float64))
	s.Store.Ent.Link.UpdateOneID(lid).SetName("MainLink").ExecX(ctx)

	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	credN2 := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(n2ID), credential.InternalEQ(false)).OnlyX(ctx)

	// 同时传入系统内部凭据、探针凭据和一条手动凭据给唯一撤销出口，验证系统/探针跳过写墓碑且全部被删。
	internalCred := s.Store.Ent.Credential.Create().SetNodeID(n1ID).SetStatsKey("int-skip-1").SetInternal(true).SaveX(ctx)
	probeCred := s.Store.Ent.Credential.Create().SetNodeID(n1ID).SetUserID(uid).SetLinkID(lid).SetStatsKey("probe-skip-1").SetProbeParentID(credN2.ID).SaveX(ctx)
	if err := revokeUserCredentials(ctx, s.Store.Ent, []*ent.Credential{internalCred, probeCred}, credRevokePlanChanged); err != nil {
		t.Fatal(err)
	}
	if s.Store.Ent.Credential.Query().Where(credential.IDIn(internalCred.ID, probeCred.ID)).CountX(ctx) != 0 {
		t.Fatal("expected internal and probe credentials to be deleted")
	}
	if s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyIn(trafficLeakResourceKey(gid, "int-skip-1"), trafficLeakResourceKey(gid, "probe-skip-1"))).CountX(ctx) != 0 {
		t.Fatal("internal and probe credentials must not produce tombstones")
	}

	// 取消节点2授权并同步，验证 SyncUser 自动写墓碑并准确推导 node_unauthorized 与完整快照。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{"node_ids": []int{n1ID}}, 200)

	tombRow, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(trafficLeakResourceKey(gid, credN2.StatsKey))).
		Only(ctx)
	if err != nil {
		t.Fatalf("missing tombstone after node unauthorize: %v", err)
	}
	var tomb credTombstone
	if err := decodeResourceData(tombRow.Data, &tomb); err != nil {
		t.Fatal(err)
	}
	if tomb.GateID != gid || tomb.NodeID != n2ID || tomb.NodeName != "HK-Node-2" ||
		tomb.UserID != uid || tomb.UserName != "Alice" || tomb.UserEmail != "alice-tomb@example.test" ||
		tomb.LinkID != lid || tomb.LinkName != "MainLink" || tomb.StatsKey != credN2.StatsKey ||
		tomb.Reason != credRevokeNodeUnauthorized || tomb.RevokedAt.IsZero() || tomb.AppliedAt != nil {
		t.Fatalf("unexpected tombstone snapshot: %+v", tomb)
	}
	g := s.Store.Ent.Gate.GetX(ctx, gid)
	if tomb.RevokedRevision != g.ConfigRevision {
		t.Fatalf("expected revoked_revision=%d aligned with gate config_revision=%d", tomb.RevokedRevision, g.ConfigRevision)
	}
}

func TestTombstoneTransactionRevisionAlignmentAndApplyMark(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "AlignNode", "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(nRes["id"].(float64))
	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "Bob", "email": "bob@example.test", "all_nodes": true, "unlimited": true}, 200)
	uid := int(uRes["id"].(float64))
	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	cred := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(nid), credential.InternalEQ(false)).OnlyX(ctx)

	if err := revokeUserCredentials(ctx, s.Store.Ent, []*ent.Credential{cred}, credRevokeLinkRotated); err != nil {
		t.Fatal(err)
	}
	tombKey := trafficLeakResourceKey(gid, cred.StatsKey)
	beforeBump := s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(tombKey)).OnlyX(ctx)
	var tomb credTombstone
	if err := decodeResourceData(beforeBump.Data, &tomb); err != nil {
		t.Fatal(err)
	}
	if tomb.RevokedRevision != 0 || tomb.AppliedAt != nil {
		t.Fatalf("expected revoked_revision=0 before bump, got %+v", tomb)
	}

	beforeRev := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision
	newRev, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	if newRev != beforeRev+1 {
		t.Fatalf("newRev = %d, want %d", newRev, beforeRev+1)
	}

	afterBump := s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(tombKey)).OnlyX(ctx)
	if err := decodeResourceData(afterBump.Data, &tomb); err != nil {
		t.Fatal(err)
	}
	if tomb.RevokedRevision != newRev {
		t.Fatalf("expected backfilled revoked_revision=%d, got %d", newRev, tomb.RevokedRevision)
	}

	// 验证事务提交后记录了 config.revision 审计。
	revAudit, err := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("config.revision"), audit.TargetEQ("gate:"+itoa(gid))).
		Order(ent.Desc(audit.FieldID)).
		First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if int64(revAudit.Detail["new_revision"].(float64)) != newRev {
		t.Fatalf("audit revision mismatch: %+v", revAudit.Detail)
	}

	// 低于 revoked_revision 的应用回报不得打标 applied_at；达到时打标。
	t1 := time.Now().UTC().Add(-5 * time.Minute)
	if err := s.markTombstonesApplied(ctx, gid, newRev-1, t1); err != nil {
		t.Fatal(err)
	}
	row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(tombKey)).OnlyX(ctx)
	_ = decodeResourceData(row.Data, &tomb)
	if tomb.AppliedAt != nil {
		t.Fatalf("must not mark applied_at for older revision: %+v", tomb)
	}

	t2 := time.Now().UTC()
	if err := s.markTombstonesApplied(ctx, gid, newRev, t2); err != nil {
		t.Fatal(err)
	}
	row = s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(tombKey)).OnlyX(ctx)
	_ = decodeResourceData(row.Data, &tomb)
	if tomb.AppliedAt == nil || !tomb.AppliedAt.Equal(t2) {
		t.Fatalf("expected applied_at=%v, got %+v", t2, tomb.AppliedAt)
	}
}

func TestTrafficLeakInspectionGracePeriodThresholdAndSanitizedAlert(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	var mu sync.Mutex
	var tgMessages []string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if json.NewDecoder(r.Body).Decode(&body) == nil {
			mu.Lock()
			tgMessages = append(tgMessages, body.Text)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled": true, "bot_token": "fixture", "chat_id": "7", "api_base": sink.URL,
	}, 200)

	// 验证老配置缺少 traffic_leak 与 pool.single_point 时能自动合并默认规则，且阈值范围校验生效。
	legacyRules := map[string]any{
		"rules": map[string]any{
			"gate_offline": map[string]any{"bell": false, "telegram": false},
		},
		"vps_traffic_warn_percent": 80,
		"vps_traffic_crit_percent": 95,
		"recovery_notify":          true,
	}
	s.Store.Ent.Setting.Create().SetKey(alertRulesKey).SetValue(legacyRules).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().ExecX(ctx)
	gotRules := mustJSON(t, admin, "GET", "/api/v1/admin/settings/alert-rules", nil, 200)
	rulesMap := gotRules["rules"].(map[string]any)
	if len(rulesMap) != len(alertRegistry) {
		t.Fatalf("expected %d alert rules, got %d", len(alertRegistry), len(rulesMap))
	}
	if _, ok := rulesMap[alertTrafficLeak]; !ok {
		t.Fatalf("missing merged default traffic_leak rule: %+v", rulesMap)
	}
	spRule, ok := rulesMap[alertPoolSinglePoint].(map[string]any)
	if !ok || spRule["bell"] != true || spRule["telegram"] != true {
		t.Fatalf("missing merged default pool.single_point rule: %+v", rulesMap[alertPoolSinglePoint])
	}
	if gotRules["traffic_leak_threshold_mib"] != float64(20) {
		t.Fatalf("expected default threshold 20 MiB, got %v", gotRules["traffic_leak_threshold_mib"])
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/alert-rules", map[string]any{"traffic_leak_threshold_mib": 0}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/alert-rules", map[string]any{"traffic_leak_threshold_mib": 10241}, 422)

	// 再配一台在线 VPS 和直连节点，让自动池自然包含 2 台 VPS，不触发 pool.single_point（不靠手工静默）。
	fg2 := pairFakeGate(t, admin)
	if code, _ := fg2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg-peer", Arch: "amd64"}); code != 200 {
		t.Fatalf("fg2 heartbeat = %d", code)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(fg2.id), "name": "PeerNode", "preset": "ss2022", "skip_probe": true}, 200)
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "SecretNodeName", "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(nRes["id"].(float64))
	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "SecretUserName", "email": "secret-user@example.test", "all_nodes": true, "unlimited": true}, 200)
	uid := int(uRes["id"].(float64))
	links := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links", nil, 200)["items"].([]any)
	lid := int(links[0].(map[string]any)["id"].(float64))
	s.Store.Ent.Link.UpdateOneID(lid).SetName("SecretLinkName").ExecX(ctx)

	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	cred := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(nid), credential.InternalEQ(false)).OnlyX(ctx)

	// 撤销凭据并推进版本，此时 Gate AppliedRevision 尚落后于 RevokedRevision。
	if err := revokeUserCredentials(ctx, s.Store.Ent, []*ent.Credential{cred}, credRevokeLinkDeleted); err != nil {
		t.Fatal(err)
	}
	rev, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	key := trafficLeakResourceKey(gid, cred.StatsKey)

	// 1. 未生效（AppliedRevision < RevokedRevision）时上报流量：不判泄漏、不建 traffic-leak、不打 applied_at。
	s.Store.Ent.Gate.UpdateOneID(gid).SetAppliedRevision(rev - 1).ExecX(ctx)
	if code, _ := fg.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
		Protocol: 2, Epoch: "e1", Seq: 1, Status: "fresh",
		Usage: []contracts.MeterSample{{StatsKey: cred.StatsKey, Up: 30 << 20, Down: 30 << 20}},
	}); code != 200 {
		t.Fatalf("meter status = %d", code)
	}
	if s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(key)).ExistX(ctx) {
		t.Fatal("must not record traffic-leak before config is applied")
	}

	// 2. 配置生效后进入 10 分钟宽限期：只推进基线，不计入 leak_bytes，也不激活告警。
	s.Store.Ent.Gate.UpdateOneID(gid).SetAppliedRevision(rev).ExecX(ctx)
	if code, _ := fg.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
		Protocol: 2, Epoch: "e1", Seq: 2, Status: "fresh",
		Usage: []contracts.MeterSample{{StatsKey: cred.StatsKey, Up: 5 << 20, Down: 5 << 20}},
	}); code != 200 {
		t.Fatalf("meter status = %d", code)
	}
	leakRow := s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(key)).OnlyX(ctx)
	var leak trafficLeakRecord
	_ = decodeResourceData(leakRow.Data, &leak)
	if leak.LeakBytes != 0 || leak.Active || leak.MeterUp != 5<<20 || leak.MeterDown != 5<<20 {
		t.Fatalf("grace period should only advance baseline: %+v", leak)
	}
	// 宽限期内触发 CheckAlerts 不应产生告警或恢复通知。
	if err := s.CheckAlerts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(tgMessages) != 0 {
		t.Fatalf("unexpected alerts during grace period: %q", tgMessages)
	}
	mu.Unlock()

	// 3. 过宽限期（将 tombstone.applied_at 拨回 11 分钟前），再增加 10 MiB（低于 20 MiB 阈值）-> 不激活。
	tombRow := s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(key)).OnlyX(ctx)
	var tomb credTombstone
	_ = decodeResourceData(tombRow.Data, &tomb)
	pastGrace := time.Now().UTC().Add(-11 * time.Minute)
	tomb.AppliedAt = &pastGrace
	tombRow.Update().SetData(mustToMap(t, tomb)).ExecX(ctx)

	if code, _ := fg.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
		Protocol: 2, Epoch: "e1", Seq: 3, Status: "fresh",
		Usage: []contracts.MeterSample{{StatsKey: cred.StatsKey, Up: 10 << 20, Down: 10 << 20}},
	}); code != 200 {
		t.Fatalf("meter status = %d", code)
	}
	leakRow = s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(key)).OnlyX(ctx)
	_ = decodeResourceData(leakRow.Data, &leak)
	if leak.LeakBytes != 10<<20 || leak.Active {
		t.Fatalf("expected 10 MiB inactive leak, got %+v", leak)
	}

	// 4. 再增加 15 MiB（累计 25 MiB > 20 MiB）-> 标记 active = true 并触发告警（Telegram 严格脱敏）。
	if code, _ := fg.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
		Protocol: 2, Epoch: "e1", Seq: 4, Status: "fresh",
		Usage: []contracts.MeterSample{{StatsKey: cred.StatsKey, Up: 15 << 20, Down: 20 << 20}},
	}); code != 200 {
		t.Fatalf("meter status = %d", code)
	}
	leakRow = s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(key)).OnlyX(ctx)
	_ = decodeResourceData(leakRow.Data, &leak)
	if leak.LeakBytes != 25<<20 || !leak.Active {
		t.Fatalf("expected 25 MiB active leak, got %+v", leak)
	}

	if err := s.CheckAlerts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	var leakAlerts []string
	for _, m := range tgMessages {
		if strings.Contains(m, "流量泄漏") {
			leakAlerts = append(leakAlerts, m)
		}
	}
	mu.Unlock()
	if len(leakAlerts) != 1 {
		t.Fatalf("expected 1 traffic leak telegram alert, got %q", tgMessages)
	}
	msg := leakAlerts[0]
	for _, sensitive := range []string{"SecretUserName", "secret-user@example.test", "SecretLinkName", "SecretNodeName", "HK-1", cred.StatsKey} {
		if strings.Contains(msg, sensitive) {
			t.Fatalf("telegram payload leaked sensitive field %q: %s", sensitive, msg)
		}
	}
	if !strings.Contains(msg, "VPS #"+itoa(gid)) || !strings.Contains(msg, "用户 #"+itoa(uid)) {
		t.Fatalf("telegram payload missing object type/id: %s", msg)
	}
}

func TestTrafficLeakAggregateSurvivesDeletedUserDismissBatchAndRecovery(t *testing.T) {
	parallelTest(t)
	s, admin, fg1 := setupGate(t)
	fg2 := pairFakeGate(t, admin)
	if code, _ := fg2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("fg2 heartbeat = %d", code)
	}
	ctx := t.Context()
	g1ID, g2ID := int(fg1.id), int(fg2.id)

	var mu sync.Mutex
	var tgMessages []string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if json.NewDecoder(r.Body).Decode(&body) == nil {
			mu.Lock()
			tgMessages = append(tgMessages, body.Text)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled": true, "bot_token": "fixture", "chat_id": "7", "api_base": sink.URL,
	}, 200)

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g1ID, "name": "G1-Node", "preset": "vless-reality", "skip_probe": true}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": g2ID, "name": "G2-Node", "preset": "ss2022", "skip_probe": true}, 200)
	n1ID, n2ID := int(n1["id"].(float64)), int(n2["id"].(float64))

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "SnapUser", "email": "snap@example.test", "all_nodes": true, "unlimited": true}, 200)
	uid := int(uRes["id"].(float64))
	links := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links", nil, 200)["items"].([]any)
	lid := int(links[0].(map[string]any)["id"].(float64))
	s.Store.Ent.Link.UpdateOneID(lid).SetName("SnapLink").ExecX(ctx)
	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	c1 := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(n1ID), credential.InternalEQ(false)).OnlyX(ctx)
	c2 := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(n2ID), credential.InternalEQ(false)).OnlyX(ctx)

	// 撤销两台 Gate 上的凭据，推进版本并使墓碑已过宽限期。
	if err := revokeUserCredentials(ctx, s.Store.Ent, []*ent.Credential{c1, c2}, credRevokeUserDeleted); err != nil {
		t.Fatal(err)
	}
	if err := s.bumpGates(ctx, []int{g1ID, g2ID}); err != nil {
		t.Fatal(err)
	}
	pastGrace := time.Now().UTC().Add(-15 * time.Minute)
	for _, p := range []struct {
		gid int
		key string
		fg  *fakeGate
	}{{g1ID, c1.StatsKey, fg1}, {g2ID, c2.StatsKey, fg2}} {
		g := s.Store.Ent.Gate.GetX(ctx, p.gid)
		s.Store.Ent.Gate.UpdateOneID(p.gid).SetAppliedRevision(g.ConfigRevision).ExecX(ctx)
		if err := s.markTombstonesApplied(ctx, p.gid, g.ConfigRevision, pastGrace); err != nil {
			t.Fatal(err)
		}
		if code, _ := p.fg.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
			Protocol: 2, Epoch: "e1", Seq: 1, Status: "fresh",
			Usage: []contracts.MeterSample{{StatsKey: p.key, Up: 25 << 20, Down: 0}},
		}); code != 200 {
			t.Fatalf("meter status = %d", code)
		}
	}

	// 删除原用户（连同其链接与额度）后，列表依然按 (user_id, link_id) 聚合并保留快照展示名。
	mustJSON(t, admin, "DELETE", "/api/v1/admin/users/"+itoa(uid), nil, 204)

	list := mustJSON(t, admin, "GET", "/api/v1/admin/traffic-leaks", nil, 200)
	items := list["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 aggregated group, got %+v", list)
	}
	grp := items[0].(map[string]any)
	if grp["user_name"] != "SnapUser" || grp["user_email"] != "snap@example.test" || grp["link_name"] != "SnapLink" ||
		grp["leak_bytes"] != float64(50<<20) || grp["reason"] != credRevokeUserDeleted {
		t.Fatalf("unexpected aggregated group: %+v", grp)
	}
	details := grp["items"].([]any)
	if len(details) != 2 {
		t.Fatalf("expected 2 per-gate items, got %+v", details)
	}

	// 触发告警后忽略单条，校验基线重置与审计与恢复通知。
	if err := s.CheckAlerts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/traffic-leaks/"+itoa(g1ID)+"/"+c1.StatsKey+"/dismiss", nil, 200)
	if !s.Store.Ent.Audit.Query().Where(audit.ActionEQ("traffic_leak.dismiss")).ExistX(ctx) {
		t.Fatal("missing traffic_leak.dismiss audit")
	}
	leak1Row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(trafficLeakResourceKey(g1ID, c1.StatsKey))).OnlyX(ctx)
	var leak1 trafficLeakRecord
	_ = decodeResourceData(leak1Row.Data, &leak1)
	if leak1.LeakBytes != 0 || leak1.Active || leak1.DismissedAt == nil || leak1.MeterUp != 25<<20 {
		t.Fatalf("dismiss should reset leak and keep baseline: %+v", leak1)
	}
	// 忽略后以同基线只再涨 5 MiB，不激活且 leak_bytes 仅记 5 MiB。
	if code, _ := fg1.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
		Protocol: 2, Epoch: "e1", Seq: 2, Status: "fresh",
		Usage: []contracts.MeterSample{{StatsKey: c1.StatsKey, Up: 30 << 20, Down: 0}},
	}); code != 200 {
		t.Fatalf("meter status = %d", code)
	}
	leak1Row = s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(trafficLeakResourceKey(g1ID, c1.StatsKey))).OnlyX(ctx)
	_ = decodeResourceData(leak1Row.Data, &leak1)
	if leak1.LeakBytes != 5<<20 || leak1.Active {
		t.Fatalf("expected 5 MiB after dismiss baseline, got %+v", leak1)
	}

	// 验证批量忽略入口。
	mustJSON(t, admin, "POST", "/api/v1/admin/traffic-leaks/dismiss", map[string]any{
		"items": []map[string]any{
			{"gate_id": g2ID, "stats_key": c2.StatsKey},
			{"gate_id": g1ID, "stats_key": c1.StatsKey},
		},
	}, 200)
	afterDismiss := mustJSON(t, admin, "GET", "/api/v1/admin/traffic-leaks", nil, 200)["items"].([]any)
	if len(afterDismiss) != 0 {
		t.Fatalf("expected 0 active leaks after batch dismiss, got %+v", afterDismiss)
	}

	// 验证恢复通知（ADR 0045）。
	if err := s.CheckAlerts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	recoveredCount := 0
	for _, m := range tgMessages {
		if strings.Contains(m, "已恢复") {
			recoveredCount++
		}
	}
	mu.Unlock()
	if recoveredCount == 0 {
		t.Fatalf("expected recovery notification after dismiss, got %q", tgMessages)
	}

	// 验证对象重新生成活跃凭据并同步生效后自清旧活跃泄漏。
	u2 := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "RecoverUser", "email": "rec@example.test", "all_nodes": false, "node_ids": []int{n1ID}, "unlimited": true}, 200)
	u2ID := int(u2["id"].(float64))
	u2Links := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(u2ID)+"/links", nil, 200)["items"].([]any)
	u2LinkID := int(u2Links[0].(map[string]any)["id"].(float64))
	if err := s.SyncUser(ctx, u2ID); err != nil {
		t.Fatal(err)
	}
	rc := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(u2ID), credential.NodeIDEQ(n1ID), credential.InternalEQ(false)).OnlyX(ctx)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(u2ID), map[string]any{"node_ids": []int{}}, 200)
	g1 := s.Store.Ent.Gate.GetX(ctx, g1ID)
	s.Store.Ent.Gate.UpdateOneID(g1ID).SetAppliedRevision(g1.ConfigRevision).ExecX(ctx)
	_ = s.markTombstonesApplied(ctx, g1ID, g1.ConfigRevision, pastGrace)
	if code, _ := fg1.call("POST", "/api/v1/agent/meter", contracts.MeterReport{
		Protocol: 2, Epoch: "e1", Seq: 3, Status: "fresh",
		Usage: []contracts.MeterSample{{StatsKey: rc.StatsKey, Up: 25 << 20}},
	}); code != 200 {
		t.Fatalf("meter status = %d", code)
	}
	rKey := trafficLeakResourceKey(g1ID, rc.StatsKey)
	if err := decodeResourceData(s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(rKey)).OnlyX(ctx).Data, &leak1); err != nil || !leak1.Active {
		t.Fatalf("expected active leak before recovery: %+v %v", leak1, err)
	}
	// 恢复授权并应用新版本：旧活跃泄漏自动清理。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(u2ID), map[string]any{"node_ids": []int{n1ID}}, 200)
	g1 = s.Store.Ent.Gate.GetX(ctx, g1ID)
	s.Store.Ent.Gate.UpdateOneID(g1ID).SetAppliedRevision(g1.ConfigRevision).ExecX(ctx)
	if err := s.markTombstonesApplied(ctx, g1ID, g1.ConfigRevision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	_ = decodeResourceData(s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(rKey)).OnlyX(ctx).Data, &leak1)
	if leak1.Active || leak1.LeakBytes != 0 || leak1.RecoveredAt == nil || leak1.UserID != u2ID || leak1.LinkID != u2LinkID {
		t.Fatalf("expected active leak self-cleared upon recovery, got %+v", leak1)
	}
}

func TestSyncRevokeReasonInferenceAllPaths(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "name": "ReasonNode", "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(nRes["id"].(float64))

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"name": "ReasonUser", "email": "reason@example.test", "all_nodes": true, "unlimited": true}, 200)
	uid := int(uRes["id"].(float64))
	links := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/links", nil, 200)["items"].([]any)
	lid := int(links[0].(map[string]any)["id"].(float64))

	// 1. 优选节点共享单凭据，撤销节点授权后写入 node_unauthorized 墓碑
	pool := s.Store.Ent.EdgePool.Create().SetName("EdgePool").SaveX(ctx)
	s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010001").SetAddr("104.16.1.1").SetLabel("A").SetState(edgecandidate.StateActive).ExecX(ctx)
	s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("a0010002").SetAddr("104.16.1.2").SetLabel("B").SetState(edgecandidate.StateActive).ExecX(ctx)
	s.Store.Ent.Node.UpdateOneID(nid).SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).ExecX(ctx)
	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	sharedCreds := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.NodeIDEQ(nid)).AllX(ctx)
	if len(sharedCreds) != 1 {
		t.Fatalf("expected 1 shared credential across edge candidates, got %d", len(sharedCreds))
	}
	sharedCred := sharedCreds[0]
	s.Store.Ent.User.UpdateOneID(uid).SetAllNodes(false).ExecX(ctx)
	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	var tomb credTombstone
	if err := decodeResourceData(s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(trafficLeakResourceKey(gid, sharedCred.StatsKey))).OnlyX(ctx).Data, &tomb); err != nil {
		t.Fatal(err)
	}
	if tomb.Reason != credRevokeNodeUnauthorized {
		t.Fatalf("expected %s, got %s", credRevokeNodeUnauthorized, tomb.Reason)
	}
	s.Store.Ent.User.UpdateOneID(uid).SetAllNodes(true).ExecX(ctx)
	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}

	// 2. 用户配额超限 + 链式关闭场景推导（直接验证 inferSyncRevokeReason 覆盖全部关键分支）
	u := s.Store.Ent.User.GetX(ctx, uid)
	lk := s.Store.Ent.Link.GetX(ctx, lid)
	n := s.Store.Ent.Node.GetX(ctx, nid)
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	sampleCred := &ent.Credential{NodeID: nid, UserID: &uid, LinkID: &lid, StatsKey: "probe-reason"}

	uDisabled := *u
	uDisabled.Enabled = false
	if got, err := s.inferSyncRevokeReason(ctx, &uDisabled, sampleCred, map[int]*ent.Link{lid: lk}, nil, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeUserDisabled {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeUserDisabled)
	}
	uExpired := *u
	uExpired.ExpiresAt = &past
	if got, err := s.inferSyncRevokeReason(ctx, &uExpired, sampleCred, map[int]*ent.Link{lid: lk}, nil, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeUserExpired {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeUserExpired)
	}
	uQuota := *u
	uQuota.Unlimited, uQuota.Quota, uQuota.Used = false, 100, 100
	if got, err := s.inferSyncRevokeReason(ctx, &uQuota, sampleCred, map[int]*ent.Link{lid: lk}, nil, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeUserQuota {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeUserQuota)
	}
	lkDisabled := *lk
	lkDisabled.Enabled = false
	if got, err := s.inferSyncRevokeReason(ctx, u, sampleCred, map[int]*ent.Link{lid: &lkDisabled}, nil, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeLinkDisabled {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeLinkDisabled)
	}
	lkExpired := *lk
	lkExpired.EndsAt = &past
	if got, err := s.inferSyncRevokeReason(ctx, u, sampleCred, map[int]*ent.Link{lid: &lkExpired}, nil, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeLinkExpired {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeLinkExpired)
	}
	if got, err := s.inferSyncRevokeReason(ctx, u, sampleCred, map[int]*ent.Link{}, nil, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeLinkDeleted {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeLinkDeleted)
	}
	cid := 99
	chainCred := &ent.Credential{NodeID: nid, UserID: &uid, LinkID: &lid, ChainID: &cid, StatsKey: "chain-reason"}
	if got, err := s.inferSyncRevokeReason(ctx, u, chainCred, map[int]*ent.Link{lid: lk}, map[int]*ent.Chain{}, map[int]*ent.Node{nid: n}, nil, now); err != nil || got != credRevokeChainRemoved {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeChainRemoved)
	}
	if got, err := s.inferSyncRevokeReason(ctx, u, sampleCred, map[int]*ent.Link{lid: lk}, nil, map[int]*ent.Node{}, map[int]*ent.Node{}, now); err != nil || got != credRevokeNodeDeleted {
		t.Fatalf("got (%s, %v), want %s", got, err, credRevokeNodeDeleted)
	}
}

func TestTombstoneAndLeakRetentionPruneSamples(t *testing.T) {
	parallelTest(t)
	s, _, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	now := time.Now().UTC()

	day := 24 * time.Hour
	oldTime := now.Add(-31 * day)
	recentTime := now.Add(-29 * day)

	fixtures := []struct {
		kind, key string
		data      any
		wantKept  bool
	}{
		{
			kind: credTombstoneKind,
			key:  trafficLeakResourceKey(gid, "offline-never-applied"),
			data: credTombstone{
				GateID: gid, StatsKey: "offline-never-applied", Reason: credRevokeUserDeleted,
				RevokedAt: oldTime, RevokedRevision: 2, AppliedAt: nil,
			},
			wantKept: true, // 离线从未生效墓碑 31 天后仍永不清理
		},
		{
			kind: credTombstoneKind,
			key:  trafficLeakResourceKey(gid, "applied-31d"),
			data: credTombstone{
				GateID: gid, StatsKey: "applied-31d", Reason: credRevokeUserDeleted,
				RevokedAt: oldTime, RevokedRevision: 2, AppliedAt: &oldTime,
			},
			wantKept: false, // 已生效超 30 天清理
		},
		{
			kind: credTombstoneKind,
			key:  trafficLeakResourceKey(gid, "applied-29d"),
			data: credTombstone{
				GateID: gid, StatsKey: "applied-29d", Reason: credRevokeUserDeleted,
				RevokedAt: oldTime, RevokedRevision: 2, AppliedAt: &recentTime,
			},
			wantKept: true,
		},
		{
			kind: trafficLeakKind,
			key:  trafficLeakResourceKey(gid, "dormant-31d"),
			data: trafficLeakRecord{
				GateID: gid, StatsKey: "dormant-31d", Active: false, LastSeenAt: oldTime, DismissedAt: &oldTime,
			},
			wantKept: false,
		},
		{
			kind: trafficLeakKind,
			key:  trafficLeakResourceKey(gid, "active-31d"),
			data: trafficLeakRecord{
				GateID: gid, StatsKey: "active-31d", Active: true, LeakBytes: 25 << 20, LastSeenAt: oldTime,
			},
			wantKept: true,
		},
	}

	for _, f := range fixtures {
		s.Store.Ent.Resource.Create().SetKind(f.kind).SetKey(f.key).SetOwnerID(gid).SetData(mustToMap(t, f.data)).ExecX(ctx)
	}

	if err := s.PruneSamples(ctx, now); err != nil {
		t.Fatal(err)
	}

	remaining := map[string]bool{}
	rows := s.Store.Ent.Resource.Query().Where(resource.KindIn(credTombstoneKind, trafficLeakKind)).AllX(ctx)
	for _, r := range rows {
		remaining[r.Kind+":"+r.Key] = true
	}
	for _, f := range fixtures {
		got := remaining[f.kind+":"+f.key]
		if got != f.wantKept {
			t.Fatalf("fixture %s:%s kept=%v, want %v", f.kind, f.key, got, f.wantKept)
		}
	}
	_ = slices.Sort[[]string]
}

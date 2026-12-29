package center

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/objecthealthhourly"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/subpull"
	"github.com/shusfun/weir/packages/contracts"
)

func TestRollupHistoryIdleSecondRunZeroWritesAndBadTrafficDay(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)
	direct := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid)).OnlyX(ctx)
	n := s.Store.Ent.Node.Create().SetGateID(gid).SetExitID(direct.ID).SetName("idle-node").SetKernel("xray").SetProtocol("vless").SetPort(24201).SaveX(ctx)

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	threeDaysAgo := now.Add(-3 * 24 * time.Hour)
	cpu := 33.5
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(gid).SetAt(threeDaysAgo).SetCPU(cpu).SaveX(ctx)
	s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(n.ID).SetAt(threeDaysAgo).SetBytes(2 << 20).SetSeconds(2).SaveX(ctx)
	// 坏的 traffic.Day 行不应中止整个 RollupHistory。
	s.Store.Ent.Resource.Create().SetKind(gateTrafficDailyKind).SetKey("bad:" + itoa(gid)).SetOwnerID(gid).SetData(map[string]any{"day": "not-a-day", "gate_id": gid, "rx": "1", "tx": "1"}).ExecX(ctx)

	if err := s.RollupHistory(ctx, now); err != nil {
		t.Fatalf("first RollupHistory failed (bad traffic.Day should be skipped): %v", err)
	}

	measured, metrics := store.ObserveQueries(ctx)
	if err := s.RollupHistory(measured, now); err != nil {
		t.Fatalf("second RollupHistory failed: %v", err)
	}
	if writes := metrics.WriteCount.Load(); writes != 0 {
		t.Fatalf("idle second RollupHistory executed %d write SQL statements, want 0", writes)
	}
}

func TestEdgeScoreIdleSecondRunZeroWritesAndUnchangedLinkBucket(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)
	direct := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid)).OnlyX(ctx)
	pool := s.Store.Ent.EdgePool.Create().SetName("idle-pool").SaveX(ctx)
	cand := s.Store.Ent.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("cand1").SetLabel("C1").SetAddr("1.1.1.1").SetPort(443).SetState("active").SaveX(ctx)
	n := s.Store.Ent.Node.Create().SetGateID(gid).SetExitID(direct.ID).SetName("edge-node").SetKernel("xray").SetProtocol("vless").SetPort(24202).SetEdgePoolID(pool.ID).SetEdgeMode("auto").SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Hour)
	u := s.Store.Ent.User.Create().SetEmail("edge-idle@example.test").SetPasswordHash("x").SaveX(ctx)
	lnk := s.Store.Ent.Link.Create().SetUserID(u.ID).SetToken("tok-edge-idle").SetEdgeLinkTag("tag-idle-1").SetLastBucketID("cn:ct:guangdong").SaveX(ctx)
	s.Store.Ent.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct:guangdong").SetColo("HKG").SetHourAt(now).SetTrafficConns(10).SetBytesDown(102400).SetDurationMs(1000).SetUpdatedAt(now).ExecX(ctx)
	s.Store.Ent.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct:guangdong").SetHourAt(now).SetUserID(u.ID).SetOffered(true).SetHit(true).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	measured, metrics := store.ObserveQueries(ctx)
	if err := s.MaterializeEdgeScores(measured, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if writes := metrics.WriteCount.Load(); writes != 0 {
		t.Fatalf("idle second MaterializeEdgeScores executed %d write SQL statements, want 0", writes)
	}

	// 同 bucket_id 再次上报不应更新 links 行。
	batch := contracts.EdgeObsBatch{
		GateID: int64(gid),
		SentAt: now,
		Reports: []contracts.EdgeObsBucketReport{{
			NodeID:        int64(n.ID),
			CandidateCode: cand.Code,
			BucketID:      lnk.LastBucketID,
			Colo:          "HKG",
			HourAt:        now,
			TrafficConns:  1,
			BytesDown:     1024,
			DurationMS:    100,
			LinkTagsSeen:  []string{"tag-idle-1"},
		}},
	}
	body, _ := json.Marshal(batch)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/edge-obs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	measuredReq, obsMetrics := store.ObserveQueries(req.Context())
	req = req.WithContext(measuredReq)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("gate", s.Store.Ent.Gate.GetX(ctx, gid))
	s.agentEdgeObs(c)
	if w.Code != 200 {
		t.Fatalf("agentEdgeObs status=%d body=%s", w.Code, w.Body.String())
	}
	// 只应写 edge_obs_rollups（1次）与 edge_bucket_users（1次），不应写 links（总写 <= 2）。
	if writes := obsMetrics.WriteCount.Load(); writes > 2 {
		t.Fatalf("agentEdgeObs with unchanged bucket_id executed %d writes, want <= 2 (skip links update)", writes)
	}
}

func TestDeleteUserCleansOwnedExitsStatsAndPrunesGroups(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)
	direct := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid)).OnlyX(ctx)
	n := s.Store.Ent.Node.Create().SetGateID(gid).SetExitID(direct.ID).SetName("u-node").SetKernel("xray").SetProtocol("vless").SetPort(24203).SaveX(ctx)

	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "del-clean@example.test", "password": "Passw0rd", "quota": 1024, "unlimited": false,
	}, 200)
	uid := int(uRes["id"].(float64))
	lnk := s.Store.Ent.Link.Query().AllX(ctx)
	var lid int
	for _, l := range lnk {
		if l.UserID == uid {
			lid = l.ID
		}
	}
	ownedExit := s.Store.Ent.Exit.Create().SetOwnerUserID(uid).SetKind("socks5").SetAddress("198.51.100.10").SetPort(1080).SetTag("u-exit").SetRemark("user exit").SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().SetExitID(ownedExit.ID).SetGateID(gid).SetKind("socks5").SetStatus(exitbinding.StatusApplied).ExecX(ctx)
	s.Store.Ent.Route.Create().SetGateID(gid).SetExitID(ownedExit.ID).SetDomain("example.test").ExecX(ctx)
	ch := s.Store.Ent.Chain.Create().SetUserID(uid).SetEntryNodeID(n.ID).SetExitID(ownedExit.ID).SetName("u-chain").SaveX(ctx)

	// 在另一个用户的客户端分组里引用该链式代理（验证 pruneGroupMembers 被调用）。
	other := s.Store.Ent.User.Create().SetEmail("other-grp@example.test").SetPasswordHash("x").SetProxyPolicy(mustPolicyMap(t, contracts.ProxyPolicy{
		Revision: 1,
		Groups:   []contracts.ProxyGroup{{ID: 1, Name: "G1", Members: []string{"chain:" + itoa(ch.ID)}}},
	})).SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Hour)
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeUser).SetSubjectID(uid).SetAt(now).SaveX(ctx)
	s.Store.Ent.RateSample.Create().SetUserID(uid).SetNodeID(n.ID).SetAt(now).SetBytes(1024).SetSeconds(1).SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lid).SetUserID(uid).SetAt(now).SetStatus("ok").ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("user").SetObjectKey(itoa(uid)).SetHourAt(now).SetState("ok").SetUpdatedAt(now).ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("exit").SetObjectKey(itoa(ownedExit.ID)).SetHourAt(now).SetState("ok").SetUpdatedAt(now).ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("chain").SetObjectKey(itoa(ch.ID)).SetHourAt(now).SetState("ok").SetUpdatedAt(now).ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("link").SetObjectKey(itoa(lid)).SetHourAt(now).SetState("ok").SetUpdatedAt(now).ExecX(ctx)

	w := admin.do("DELETE", "/api/v1/admin/users/"+itoa(uid), nil, nil)
	if w.Code != 204 {
		t.Fatalf("deleteUser status=%d body=%s", w.Code, w.Body.String())
	}

	if cnt := s.Store.Ent.Exit.Query().Where(entexit.IDEQ(ownedExit.ID)).CountX(ctx); cnt != 0 {
		t.Fatalf("owned Exit not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.ExitBinding.Query().Where(exitbinding.ExitIDEQ(ownedExit.ID)).CountX(ctx); cnt != 0 {
		t.Fatalf("ExitBinding not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.Route.Query().Where(route.ExitIDEQ(ownedExit.ID)).CountX(ctx); cnt != 0 {
		t.Fatalf("Route not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.Chain.Query().Where(chain.IDEQ(ch.ID)).CountX(ctx); cnt != 0 {
		t.Fatalf("Chain not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.Sample.Query().Where(sample.ScopeEQ(sample.ScopeUser), sample.SubjectIDEQ(uid)).CountX(ctx); cnt != 0 {
		t.Fatalf("user Sample not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.RateSample.Query().Where(ratesample.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
		t.Fatalf("RateSample not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.SubPull.Query().Where(subpull.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
		t.Fatalf("SubPull not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.Or(
		objecthealthhourly.And(objecthealthhourly.ObjectTypeEQ("user"), objecthealthhourly.ObjectKeyEQ(itoa(uid))),
		objecthealthhourly.And(objecthealthhourly.ObjectTypeEQ("exit"), objecthealthhourly.ObjectKeyEQ(itoa(ownedExit.ID))),
		objecthealthhourly.And(objecthealthhourly.ObjectTypeEQ("chain"), objecthealthhourly.ObjectKeyEQ(itoa(ch.ID))),
		objecthealthhourly.And(objecthealthhourly.ObjectTypeEQ("link"), objecthealthhourly.ObjectKeyEQ(itoa(lid))),
	)).CountX(ctx); cnt != 0 {
		t.Fatalf("ObjectHealthHourly not deleted: remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("user.delete"), audit.TargetEQ("user:"+itoa(uid))).CountX(ctx); cnt != 1 {
		t.Fatalf("user.delete audit count=%d, want 1", cnt)
	}
	// 确认另一用户的客户端分组中已移除被删链式代理引用。
	otherAfter := s.Store.Ent.User.GetX(ctx, other.ID)
	if pol := mustLoadPolicy(t, otherAfter); len(pol.Groups) != 0 {
		t.Fatalf("other user proxy_policy groups not pruned: %+v", pol.Groups)
	}
}

func TestGateHistory7dMergesRollupAndDetailSamples(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)

	now := time.Now().UTC().Truncate(time.Hour)
	fiveDaysAgo := now.Add(-5 * 24 * time.Hour)
	oneDayAgo := now.Add(-24 * time.Hour)
	cpuOld := 42.0
	cpuNew := 77.0
	s.Store.Ent.GateHourlyRollup.Create().SetGateID(gid).SetBucketAt(fiveDaysAgo).SetSampleCount(10).SetOnlineMinutes(60).SetCPUAvg(cpuOld).ExecX(ctx)
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(gid).SetAt(oneDayAgo.Add(5 * time.Minute)).SetCPU(cpuNew).SaveX(ctx)

	_, _, pts, err := s.gateHistory(ctx, gid, "7d")
	if err != nil {
		t.Fatal(err)
	}
	var gotOld, gotNew bool
	for _, p := range pts {
		if p.At.Equal(fiveDaysAgo) && p.CPU != nil && *p.CPU == cpuOld {
			gotOld = true
		}
		if p.At.Equal(oneDayAgo) && p.CPU != nil && *p.CPU == cpuNew {
			gotNew = true
		}
	}
	if !gotOld || !gotNew {
		t.Fatalf("range=7d did not merge rollup and detail samples: gotOld=%v gotNew=%v", gotOld, gotNew)
	}
}

func TestPruneMultiBatchAndRetentionPolicy(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	s.Config.Store.Maintenance.RecordBatch = 100
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	// 默认 HourlyDays=30：3 天前（72h）的 object_health_hourly 必须保留，31 天前的应被多批清理。
	keepOH := now.Add(-72 * time.Hour).Truncate(time.Hour)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("exit").SetObjectKey("99").SetHourAt(keepOH).SetState("ok").SetUpdatedAt(keepOH).ExecX(ctx)
	for i := 0; i < 150; i++ {
		at := now.Add(-31 * 24 * time.Hour).Add(-time.Duration(i) * time.Hour)
		s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("exit").SetObjectKey("1").SetHourAt(at).SetState("down").SetUpdatedAt(at).ExecX(ctx)
	}
	if err := s.pruneObjectHealthHourly(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.ObjectKeyEQ("99")).CountX(ctx); cnt != 1 {
		t.Fatalf("object_health_hourly 72h row was prematurely pruned (should follow HourlyDays=30)")
	}
	if cnt := s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.ObjectKeyEQ("1")).CountX(ctx); cnt != 0 {
		t.Fatalf("object_health_hourly multi-batch prune left %d expired rows", cnt)
	}

	// 默认 DetailDays=7：3 天前（72h）的 client_geo_minutes 必须保留，8 天前的应被多批清理。
	keepGeo := now.Add(-72 * time.Hour).Truncate(time.Minute)
	s.Store.Ent.ClientGeoMinute.Create().SetBucketAt(keepGeo).SetGateID(1).SetNodeID(1).SetSource("xray").SetVia("direct").SetGeoKey("CN").SetCountry("CN").SetLastSeenAt(keepGeo).ExecX(ctx)
	for i := 0; i < 150; i++ {
		at := now.Add(-8 * 24 * time.Hour).Add(-time.Duration(i) * time.Minute)
		s.Store.Ent.ClientGeoMinute.Create().SetBucketAt(at).SetGateID(1).SetNodeID(1).SetSource("xray").SetVia("direct").SetGeoKey("CN").SetCountry("CN").SetLastSeenAt(at).ExecX(ctx)
	}
	if err := s.pruneClientGeoMinutes(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.BucketAtEQ(keepGeo)).CountX(ctx); cnt != 1 {
		t.Fatalf("client_geo_minutes 72h row was prematurely pruned (should follow DetailDays=7)")
	}
	if cnt := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.BucketAtLT(now.Add(-7 * 24 * time.Hour))).CountX(ctx); cnt != 0 {
		t.Fatalf("client_geo_minutes multi-batch prune left expired rows")
	}

	// RateSample 多批清理。
	for i := 0; i < 150; i++ {
		at := now.Add(-8 * 24 * time.Hour).Add(-time.Duration(i) * time.Minute)
		s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(1).SetAt(at).SetBytes(1024).SetSeconds(1).ExecX(ctx)
	}
	if err := s.pruneRates(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := s.Store.Ent.RateSample.Query().CountX(ctx); cnt != 0 {
		t.Fatalf("pruneRates multi-batch left %d expired rows", cnt)
	}

	// SubPull 多批清理。
	for i := 0; i < 150; i++ {
		at := now.Add(-31 * 24 * time.Hour).Add(-time.Duration(i) * time.Minute)
		s.Store.Ent.SubPull.Create().SetLinkID(1).SetUserID(1).SetAt(at).SetStatus("ok").ExecX(ctx)
	}
	if err := s.prunePulls(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := s.Store.Ent.SubPull.Query().CountX(ctx); cnt != 0 {
		t.Fatalf("prunePulls multi-batch left %d expired rows", cnt)
	}
}

func TestPruneTrafficLeakDataPaginated(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	s.Config.Store.Maintenance.RecordBatch = 100
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	expiredAt := now.Add(-31 * 24 * time.Hour)

	for i := 0; i < 150; i++ {
		s.Store.Ent.Resource.Create().SetKind(credTombstoneKind).SetKey("tomb:" + itoa(i)).SetData(map[string]any{
			"applied_at": expiredAt,
		}).ExecX(ctx)
		s.Store.Ent.Resource.Create().SetKind(trafficLeakKind).SetKey("leak:" + itoa(i)).SetData(map[string]any{
			"active":       false,
			"last_seen_at": expiredAt,
		}).ExecX(ctx)
	}
	s.Store.Ent.Resource.Create().SetKind(credTombstoneKind).SetKey("tomb:pending").SetData(map[string]any{}).ExecX(ctx)
	s.Store.Ent.Resource.Create().SetKind(trafficLeakKind).SetKey("leak:active").SetData(map[string]any{
		"active":       true,
		"last_seen_at": expiredAt,
	}).ExecX(ctx)

	if err := s.pruneTrafficLeakData(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := s.Store.Ent.Resource.Query().Where(resource.KindEQ(credTombstoneKind)).CountX(ctx); cnt != 1 {
		t.Fatalf("remaining tombstones=%d, want 1 (pending)", cnt)
	}
	if cnt := s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind)).CountX(ctx); cnt != 1 {
		t.Fatalf("remaining leaks=%d, want 1 (active)", cnt)
	}
}

func TestZeroQuotaUserTrafficStateIsIdle(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	uZero := s.Store.Ent.User.Create().SetEmail("zero-idle@example.test").SetPasswordHash("x").SetUnlimited(false).SetQuota(0).SaveX(ctx)
	fields := subscriptionStatusFields(uZero, nil, now)
	if fields["traffic_state"] != "idle" {
		t.Fatalf("zero-quota user traffic_state = %v, want idle", fields["traffic_state"])
	}
}

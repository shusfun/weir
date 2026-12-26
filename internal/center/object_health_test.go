package center

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/objecthealthhourly"
	"github.com/shusfun/weir/internal/store/ent/sample"
)

func TestObjectHealthMatrixBatchAndNoNPlusOne(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)

	exDirect, err := s.directExit(ctx, s.Store.Ent, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	n1 := s.Store.Ent.Node.Create().SetGateID(int(fg.id)).SetExitID(exDirect.ID).SetName("H-Node-1").SetKernel("xray").SetProtocol("vless").SetPort(35001).SaveX(ctx)
	n2 := s.Store.Ent.Node.Create().SetGateID(int(fg.id)).SetExitID(exDirect.ID).SetName("H-Node-2").SetKernel("xray").SetProtocol("vless").SetPort(35002).SaveX(ctx)

	uAlice := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "hl-alice@example.test", "password": "Passw0rd", "all_nodes": false, "node_ids": []int{n1.ID},
	}, 200)
	uBob := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "hl-bob@example.test", "password": "Passw0rd", "all_nodes": false, "node_ids": []int{n2.ID},
	}, 200)
	aliceID := int(uAlice["id"].(float64))
	bobID := int(uBob["id"].(float64))
	aliceLink := s.Store.Ent.Link.Create().SetUserID(aliceID).SetToken("tok-hl-a").SaveX(ctx)
	bobLink := s.Store.Ent.Link.Create().SetUserID(bobID).SetToken("tok-hl-b").SaveX(ctx)

	// Gate 历史：前 2 小时正常、前 1 小时有崩溃、其余 unknown。
	s.Store.Ent.GateHourlyRollup.Create().SetGateID(int(fg.id)).SetBucketAt(hour.Add(-2 * time.Hour)).SetSampleCount(10).SetOnlineMinutes(60).ExecX(ctx)
	s.Store.Ent.GateHourlyRollup.Create().SetGateID(int(fg.id)).SetBucketAt(hour.Add(-1 * time.Hour)).SetSampleCount(10).SetOnlineMinutes(20).ExecX(ctx)
	s.Store.Ent.GateEventRecord.Create().SetGateID(int(fg.id)).SetAt(hour.Add(-1 * time.Hour)).SetKernel("xray").SetEvent("crash").ExecX(ctx)

	// Node 历史：仅真实探针记录，不拿 Gate 在线冒充。
	s.Store.Ent.NodeProbeHistory.Create().SetGateID(int(fg.id)).SetNodeID(n1.ID).SetAt(hour.Add(-3 * time.Hour)).SetStatus("passed").ExecX(ctx)
	s.Store.Ent.NodeProbeHistory.Create().SetGateID(int(fg.id)).SetNodeID(n1.ID).SetAt(hour.Add(-2 * time.Hour)).SetStatus("passed").ExecX(ctx)
	s.Store.Ent.NodeProbeHistory.Create().SetGateID(int(fg.id)).SetNodeID(n1.ID).SetAt(hour.Add(-2 * time.Hour).Add(5 * time.Minute)).SetStatus("failed").ExecX(ctx)
	s.Store.Ent.NodeProbeHistory.Create().SetGateID(int(fg.id)).SetNodeID(n1.ID).SetAt(hour.Add(-1 * time.Hour)).SetStatus("failed").ExecX(ctx)

	// Link 拉取历史。
	s.Store.Ent.SubPull.Create().SetLinkID(aliceLink.ID).SetUserID(aliceID).SetAt(hour.Add(-1 * time.Hour)).SetStatus("ok").ExecX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(bobLink.ID).SetUserID(bobID).SetAt(hour.Add(-1 * time.Hour)).SetStatus("failed").ExecX(ctx)

	alice := login(t, s, "hl-alice@example.test", "Passw0rd")
	alice.router = admin.router

	// 400: 缺 type、未知 type、空 keys、非法 ID、超 200 个。
	over200 := make([]string, 201)
	for i := range over200 {
		over200[i] = fmt.Sprintf("%d", i+1)
	}
	for _, path := range []string{
		"/api/v1/objects/health?keys=1",
		"/api/v1/objects/health?type=bad&keys=1",
		"/api/v1/objects/health?type=gate&keys=",
		"/api/v1/objects/health?type=gate&keys=1,,2",
		"/api/v1/objects/health?type=gate&keys=abc",
		"/api/v1/objects/health?type=gate&keys=0",
		"/api/v1/objects/health?type=gate&keys=" + strings.Join(over200, ","),
	} {
		mustJSON(t, admin, "GET", path, nil, 400)
	}

	// 403: 普通用户查询管理员专属类型。
	for _, typ := range []string{"gate", "user", "edge_pool", "route", "source", "profile", "driver", "kernel", "cert", "audit", "center"} {
		mustJSON(t, alice, "GET", "/api/v1/objects/health?type="+typ+"&keys=1", nil, 403)
	}

	// 普通用户混入他人 link ID：不泄露他人存在性（只返回本人条目）。
	mix := mustJSON(t, alice, "GET", "/api/v1/objects/health?type=link&keys="+itoa(aliceLink.ID)+","+itoa(bobLink.ID), nil, 200)
	items := mix["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["key"] != itoa(aliceLink.ID) {
		t.Fatalf("expected only alice link returned, got %v", items)
	}
	aliceBuckets := items[0].(map[string]any)["buckets"].([]any)
	if len(aliceBuckets) != 24 || aliceBuckets[22] != "ok" || aliceBuckets[21] != "unknown" {
		t.Fatalf("unexpected link buckets: %v", aliceBuckets[20:])
	}

	// Gate 与 Node 聚合语义校验。
	gRes := mustJSON(t, admin, "GET", "/api/v1/objects/health?type=gate&keys="+itoa(int(fg.id)), nil, 200)
	gb := gRes["items"].([]any)[0].(map[string]any)["buckets"].([]any)
	if gb[21] != "ok" || gb[22] != "degraded" || gb[20] != "unknown" {
		t.Fatalf("unexpected gate buckets: %v", gb[20:])
	}
	nRes := mustJSON(t, admin, "GET", "/api/v1/objects/health?type=node&keys="+itoa(n1.ID)+","+itoa(n2.ID), nil, 200)
	nItems := nRes["items"].([]any)
	nb1 := nItems[0].(map[string]any)["buckets"].([]any)
	nb2 := nItems[1].(map[string]any)["buckets"].([]any)
	if nb1[20] != "ok" || nb1[21] != "degraded" || nb1[22] != "down" || nb1[19] != "unknown" {
		t.Fatalf("unexpected n1 buckets: %v", nb1[19:])
	}
	if nb2[22] != "unknown" || nb2[23] != "unknown" {
		t.Fatalf("node without probes must be unknown, not gate online: %v", nb2[20:])
	}

	// 无 N+1：查询次数不随 keys 数量线性增长。
	manyKeys := make([]string, 30)
	for i := range manyKeys {
		manyKeys[i] = itoa(i + 1)
	}
	from := hour.Add(-23 * time.Hour)
	mSmall, smallQ := store.ObserveQueries(ctx)
	if _, err := s.collectObjectHealth(mSmall, "node", manyKeys[:2], from); err != nil {
		t.Fatal(err)
	}
	mLarge, largeQ := store.ObserveQueries(ctx)
	if _, err := s.collectObjectHealth(mLarge, "node", manyKeys, from); err != nil {
		t.Fatal(err)
	}
	if smallQ.Count.Load() != largeQ.Count.Load() {
		t.Fatalf("query count scaled with key count: small=%d large=%d", smallQ.Count.Load(), largeQ.Count.Load())
	}
}

func TestObjectHealthHourlyEventDrivenZeroIdleAndPrune(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)

	ex := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).SetRemark("OH-Exit").SetAddress("198.51.100.30").SetPort(1080).SetTag("oh-exit").SetEnabled(true).SaveX(ctx)
	n := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).SetExitID(ex.ID).SetName("OH-Node").SetKernel("xray").SetProtocol("vless").SetPort(35100).SaveX(ctx)
	u := s.Store.Ent.User.Create().SetEmail("oh-user@example.test").SetPasswordHash("x").SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().SetUserID(u.ID).SetEntryNodeID(n.ID).SetExitID(ex.ID).SetName("OH-Chain").SaveX(ctx)

	// 初始无事件：table 为空（空闲零写入）。
	if cnt := s.Store.Ent.ObjectHealthHourly.Query().CountX(ctx); cnt != 0 {
		t.Fatalf("expected 0 rows initially, got %d", cnt)
	}

	// 写回执 applied -> exit & chain 当小时写入 "ok"。
	if err := s.writeExitBinding(ctx, s.Store.Ent, ex.ID, int(fg.id), ExitSpec{Kind: "socks5", Address: "198.51.100.30", Port: 1080}, exitbinding.StatusApplied, "", nil); err != nil {
		t.Fatal(err)
	}
	// 相同状态重复写入命中内存去重缓存 -> 零 DB 查询/写入。
	measured, metrics := store.ObserveQueries(ctx)
	if err := s.recordObjectHealth(measured, s.Store.Ent, "exit", itoa(ex.ID), "ok", now, true); err != nil {
		t.Fatal(err)
	}
	if metrics.Count.Load() != 0 {
		t.Fatalf("expected 0 DB queries on duplicate cached state, got %d", metrics.Count.Load())
	}

	// 同小时实测失败 -> 合并为 "degraded"。
	if err := s.saveExitProbe(ctx, exitProbeLocationOwner(exitOwner(ex.ID), "gate", int(fg.id)), &exitProbe{OK: false, Mode: "proxy", At: now}); err != nil {
		t.Fatal(err)
	}
	res := mustJSON(t, admin, "GET", "/api/v1/objects/health?type=exit&keys="+itoa(ex.ID), nil, 200)
	eb := res["items"].([]any)[0].(map[string]any)["buckets"].([]any)
	if eb[23] != "degraded" || eb[22] != "unknown" {
		t.Fatalf("expected current hour degraded and past unknown, got %v", eb[21:])
	}
	cRes := mustJSON(t, admin, "GET", "/api/v1/objects/health?type=chain&keys="+itoa(ch.ID), nil, 200)
	cb := cRes["items"].([]any)[0].(map[string]any)["buckets"].([]any)
	if cb[23] != "degraded" {
		t.Fatalf("expected chain propagated degraded, got %v", cb[22:])
	}

	// 接入保留策略 HourlyDays（默认 30 天）：72h 保留，31d 过期清理。
	keepAt := hour.Add(-72 * time.Hour)
	oldAt := hour.Add(-31 * 24 * time.Hour)
	s.Store.Ent.ObjectHealthHourly.Create().
		SetObjectType("exit").SetObjectKey(itoa(ex.ID)).SetHourAt(keepAt).SetState("ok").SetUpdatedAt(keepAt).ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().
		SetObjectType("exit").SetObjectKey(itoa(ex.ID)).SetHourAt(oldAt).SetState("down").SetUpdatedAt(oldAt).ExecX(ctx)
	if err := s.pruneObjectHealthHourly(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.HourAtEQ(keepAt)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 72h row kept under HourlyDays=30, remaining=%d", cnt)
	}
	if cnt := s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.HourAtLT(now.AddDate(0, 0, -30))).CountX(ctx); cnt != 0 {
		t.Fatalf("expected old rows pruned, remaining=%d", cnt)
	}
}

func TestObjectHealthQueryCountAndDurationBound(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	ctx := t.Context()
	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)
	from := hour.Add(-23 * time.Hour)

	u1 := s.Store.Ent.User.Create().SetEmail("perf-u1@example.test").SetPasswordHash("x").SaveX(ctx)
	u2 := s.Store.Ent.User.Create().SetEmail("perf-u2@example.test").SetPasswordHash("x").SaveX(ctx)
	l1 := s.Store.Ent.Link.Create().SetUserID(u1.ID).SetToken("tok-perf-1").SaveX(ctx)
	l2 := s.Store.Ent.Link.Create().SetUserID(u2.ID).SetToken("tok-perf-2").SaveX(ctx)

	// 批量写入 400 条 SubPull（混合 ok / failed），验证 DB 端聚合查询次数与耗时上界。
	for i := 0; i < 200; i++ {
		st := "ok"
		if i%5 == 0 {
			st = "failed"
		}
		s.Store.Ent.SubPull.Create().SetLinkID(l1.ID).SetUserID(u1.ID).SetAt(hour.Add(-2 * time.Hour).Add(time.Duration(i%60) * time.Second)).SetStatus(st).ExecX(ctx)
		s.Store.Ent.SubPull.Create().SetLinkID(l2.ID).SetUserID(u2.ID).SetAt(hour.Add(-1 * time.Hour).Add(time.Duration(i%60) * time.Second)).SetStatus("ok").ExecX(ctx)
	}
	beforeCount := s.Store.Ent.SubPull.Query().CountX(ctx)

	mOne, qOne := store.ObserveQueries(ctx)
	start := time.Now()
	itemsOne, err := s.collectObjectHealth(mOne, "user", []string{itoa(u1.ID)}, from)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if qOne.Count.Load() != 1 {
		t.Fatalf("expected exactly 1 DB query for user health, got %d", qOne.Count.Load())
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("object health exceeded 500ms bound: %v", elapsed)
	}
	if itemsOne[0].Buckets[21] != "degraded" || itemsOne[0].Buckets[22] != "unknown" {
		t.Fatalf("unexpected aggregated user1 buckets: %v", itemsOne[0].Buckets[20:])
	}

	mMany, qMany := store.ObserveQueries(ctx)
	itemsMany, err := s.collectObjectHealth(mMany, "user", []string{itoa(u1.ID), itoa(u2.ID)}, from)
	if err != nil {
		t.Fatal(err)
	}
	if qMany.Count.Load() != 1 {
		t.Fatalf("expected constant 1 DB query for multi-user health, got %d", qMany.Count.Load())
	}
	if itemsMany[1].Buckets[22] != "ok" {
		t.Fatalf("unexpected aggregated user2 buckets: %v", itemsMany[1].Buckets[20:])
	}

	if afterCount := s.Store.Ent.SubPull.Query().CountX(ctx); afterCount != beforeCount {
		t.Fatalf("health read unexpectedly modified sub_pulls: before=%d after=%d", beforeCount, afterCount)
	}
}

func TestObjectHealthGateOnlineRollupAndOfflineSemantics(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)
	minute := now.Truncate(time.Minute)
	from := hour.Add(-23 * time.Hour)

	// 1. 新配对在线 Gate：待生效 + 真实样本经 flushGateRollups 聚合 + 首次启动/计划内重启事件，当前小时必须为 ok，过去无数据为 unknown。
	onlineGate := pairFakeGate(t, admin)
	ogID := int(onlineGate.id)
	s.Store.Ent.Gate.UpdateOneID(ogID).
		SetLastSeenAt(now.Add(-5 * time.Second)).
		SetConfigRevision(5).
		SetAppliedRevision(3).
		ExecX(ctx)
	sampleAt := minute
	if !sampleAt.Truncate(time.Hour).Equal(hour) {
		sampleAt = hour
	}
	prevSampleAt := sampleAt.Add(-time.Minute)
	if !prevSampleAt.Truncate(time.Hour).Equal(hour) {
		prevSampleAt = sampleAt.Add(time.Second)
	}
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(ogID).SetAt(prevSampleAt).SaveX(ctx)
	s.Store.Ent.Sample.Create().SetScope(sample.ScopeGate).SetSubjectID(ogID).SetAt(sampleAt).SaveX(ctx)
	if err := s.flushGateRollups(ctx, ogID, now); err != nil {
		t.Fatal(err)
	}
	// 首次启动误报 recover、计划内 start/stop(restart|force_disconnect) 不得把在线 Gate 判为故障或降级。
	s.Store.Ent.GateEventRecord.Create().SetGateID(ogID).SetAt(hour).SetKernel("xray").SetEvent("recover").SetReason("recover").ExecX(ctx)
	s.Store.Ent.GateEventRecord.Create().SetGateID(ogID).SetAt(hour).SetKernel("xray").SetEvent("stop").SetReason("restart").ExecX(ctx)
	s.Store.Ent.GateEventRecord.Create().SetGateID(ogID).SetAt(hour).SetKernel("xray").SetEvent("start").SetReason("restart").ExecX(ctx)
	s.Store.Ent.GateEventRecord.Create().SetGateID(ogID).SetAt(hour).SetKernel("xray").SetEvent("stop").SetReason("force_disconnect").ExecX(ctx)

	// 2. 旧聚合行（有样本但 online_minutes=0，无 crash）：视为观测缺失 unknown，不误判 down。
	legacyGate := pairFakeGate(t, admin)
	lgID := int(legacyGate.id)
	s.Store.Ent.Gate.UpdateOneID(lgID).SetLastSeenAt(now.Add(-5 * time.Second)).ExecX(ctx)
	s.Store.Ent.GateHourlyRollup.Create().SetGateID(lgID).SetBucketAt(hour).SetSampleCount(10).ExecX(ctx)

	// 3. 真实离线 ≥90s 且当小时无样本 -> down；当小时曾有样本后离线 ≥90s -> degraded。
	offlineDownGate := pairFakeGate(t, admin)
	odID := int(offlineDownGate.id)
	s.Store.Ent.Gate.UpdateOneID(odID).SetLastSeenAt(now.Add(-2 * time.Minute)).ExecX(ctx)

	offlineDegGate := pairFakeGate(t, admin)
	odegID := int(offlineDegGate.id)
	s.Store.Ent.Gate.UpdateOneID(odegID).SetLastSeenAt(now.Add(-2 * time.Minute)).ExecX(ctx)
	s.Store.Ent.GateHourlyRollup.Create().SetGateID(odegID).SetBucketAt(hour).SetSampleCount(5).SetOnlineMinutes(5).ExecX(ctx)

	// 4. 配置应用失败（failed_revision >= config_revision）-> degraded。
	failedGate := pairFakeGate(t, admin)
	fgID := int(failedGate.id)
	s.Store.Ent.Gate.UpdateOneID(fgID).
		SetLastSeenAt(now.Add(-5 * time.Second)).
		SetConfigRevision(4).
		SetAppliedRevision(3).
		SetFailedRevision(4).
		ExecX(ctx)
	s.Store.Ent.GateHourlyRollup.Create().SetGateID(fgID).SetBucketAt(hour).SetSampleCount(5).SetOnlineMinutes(5).ExecX(ctx)

	// 5. 从未连接过的新建待配对 Gate（LastSeenAt=nil，无样本）-> unknown。
	pendingPairGate := s.Store.Ent.Gate.Create().SetName("never-seen").SetPublicKey("pk-never-seen").SaveX(ctx)

	// 6. 非计划内 stop（非 restart / force_disconnect）且 online_minutes=0 -> down；过去整点无样本 -> unknown。
	unexpectedStopGate := pairFakeGate(t, admin)
	usID := int(unexpectedStopGate.id)
	s.Store.Ent.Gate.UpdateOneID(usID).SetLastSeenAt(now.Add(-5 * time.Second)).ExecX(ctx)
	s.Store.Ent.GateEventRecord.Create().SetGateID(usID).SetAt(hour.Add(-1 * time.Hour)).SetKernel("xray").SetEvent("stop").SetReason("unexpected").ExecX(ctx)

	// 验证批量查询数不随 Gate 数量增长（无 N+1）。
	mSmall, qSmall := store.ObserveQueries(ctx)
	if _, err := s.collectObjectHealth(mSmall, "gate", []string{itoa(ogID)}, from); err != nil {
		t.Fatal(err)
	}
	allKeys := []string{itoa(ogID), itoa(lgID), itoa(odID), itoa(odegID), itoa(fgID), itoa(pendingPairGate.ID), itoa(usID)}
	mLarge, qLarge := store.ObserveQueries(ctx)
	items, err := s.collectObjectHealth(mLarge, "gate", allKeys, from)
	if err != nil {
		t.Fatal(err)
	}
	if qSmall.Count.Load() != qLarge.Count.Load() {
		t.Fatalf("gate health query count scaled with key count: small=%d large=%d", qSmall.Count.Load(), qLarge.Count.Load())
	}

	byKey := make(map[string][]string, len(items))
	for _, it := range items {
		byKey[it.Key] = it.Buckets
	}
	if got := byKey[itoa(ogID)]; got[23] != "ok" || got[22] != "unknown" {
		t.Fatalf("fresh online gate expected [unknown, ok], got %v", got[22:])
	}
	if got := byKey[itoa(lgID)]; got[23] != "unknown" {
		t.Fatalf("legacy rollup with 0 online_minutes must be unknown, got %v", got[23])
	}
	if got := byKey[itoa(odID)]; got[23] != "down" || got[22] != "unknown" {
		t.Fatalf("offline gate without current-hour samples expected [unknown, down], got %v", got[22:])
	}
	if got := byKey[itoa(odegID)]; got[23] != "degraded" {
		t.Fatalf("offline gate with earlier current-hour samples expected degraded, got %v", got[23])
	}
	if got := byKey[itoa(fgID)]; got[23] != "degraded" {
		t.Fatalf("apply-failed gate expected degraded, got %v", got[23])
	}
	if got := byKey[itoa(pendingPairGate.ID)]; got[23] != "unknown" {
		t.Fatalf("never-connected gate expected unknown, got %v", got[23])
	}
	if got := byKey[itoa(usID)]; got[22] != "down" || got[21] != "unknown" {
		t.Fatalf("unexpected stop gate expected [unknown, down], got %v", got[21:23])
	}
}

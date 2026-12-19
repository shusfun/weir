package center

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gatehost "github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/diagnostic"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
	"gopkg.in/yaml.v3"
)

func TestEdgeV0148MinUsersOneLocalSelfHealAndStrictAIPrivacy(t *testing.T) {
	s, admin, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)

	db.EdgePool.UpdateOneID(pool.ID).
		SetTopK(1).
		SetMinUsers(1).
		SetAutoPromote(true).
		SetAutoQuarantine(true).
		ExecX(ctx)

	cActive := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14810001").SetAddr("104.16.101.1").SetLabel("Active").SetState(edgecandidate.StateActive).SaveX(ctx)
	cShadow := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14810002").SetAddr("104.16.101.2").SetLabel("Shadow").SetState(edgecandidate.StateShadow).SaveX(ctx)
	u1 := db.User.Create().SetEmail("v0148-minusers@edge.test").SetPasswordHash("x").SaveX(ctx)

	const leafBucket = "cn:ct:guangdong"
	// 唯一用户在连续 3 个小时命中 cShadow：distinct_users=1 < MinDistinctUsers(3)，但满足 min_users=1 的本地自愈条件。
	for i := 0; i < 3; i++ {
		h := now.Add(-time.Duration(i) * time.Hour)
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cShadow.Code).SetBucketID(leafBucket).SetHourAt(h).SetUserID(u1.ID).SetOffered(true).SetHit(true).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cShadow.Code).SetBucketID(leafBucket).SetColo("HKG").SetHourAt(h).SetHcHits(1).SetTrafficConns(4).SetBytesDown(500000).SetDurationMs(1000).SetErrCount(0).ExecX(ctx)

		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cActive.Code).SetBucketID(leafBucket).SetHourAt(h).SetUserID(u1.ID).SetOffered(true).SetHit(false).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cActive.Code).SetBucketID(leafBucket).SetColo("HKG").SetHourAt(h).SetHcHits(0).SetTrafficConns(4).SetBytesDown(1000).SetDurationMs(2000).SetErrCount(4).ExecX(ctx)
	}

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}

	promoted := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(cShadow.Code)).OnlyX(ctx)
	if promoted.State != edgecandidate.StateActive {
		t.Fatalf("expected min_users=1 local self-heal to promote shadow->active, got state=%s reason=%s", promoted.State, promoted.StateReason)
	}
	quarantined := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(cActive.Code)).OnlyX(ctx)
	if quarantined.State != edgecandidate.StateQuarantined {
		t.Fatalf("expected min_users=1 local self-heal to quarantine bad active, got state=%s reason=%s", quarantined.State, quarantined.StateReason)
	}

	// k_anon_ready 仍必须严格为 false（绝不能因为 min_users=1 而降低 k-匿名 3 人门槛）。
	scGlobal := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n.ID), edgescore.CandidateCodeEQ(cShadow.Code), edgescore.BucketIDEQ(netbucket.BucketGlobal)).OnlyX(ctx)
	if scGlobal.DistinctUsers != 1 || scGlobal.KAnonReady {
		t.Fatalf("expected distinct_users=1 and k_anon_ready=false, got distinct=%d k_anon=%v", scGlobal.DistinctUsers, scGlobal.KAnonReady)
	}

	// 1. 控制台管理视图 (forModel=false) 保留观测值并附 k_anon_ready=false。
	poolScores := mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools/"+itoa(pool.ID)+"/scores", nil, 200)
	rawScores, _ := poolScores["scores"].([]any)
	foundConsole := false
	for _, raw := range rawScores {
		item, _ := raw.(map[string]any)
		if item["candidate_code"] == cShadow.Code && item["bucket_id"] == netbucket.BucketGlobal {
			foundConsole = true
			if item["k_anon_ready"] != false || item["reachability"] == nil || item["goodput_p50_bps"] == nil {
				t.Fatalf("console view must keep metrics with k_anon_ready=false, got %v", item)
			}
		}
	}
	if !foundConsole {
		t.Fatalf("missing console score row for %s: %v", cShadow.Code, poolScores)
	}

	// 2. 模型/dsh 视图 (forModel=true)：edge_entry_stats、edge_pools、aiOptimizationView、collectDegradedEdgeBuckets 一律严格屏蔽 !k_anon_ready。
	m := &mcpServer{webToken: randomToken(32)}
	h := s.mcpHandler(m)

	statsText, failed := toolText(t, h, m.webToken, "edge_entry_stats", map[string]any{"node_id": n.ID})
	if failed {
		t.Fatalf("edge_entry_stats failed: %s", statsText)
	}
	if strings.Contains(statsText, cShadow.Addr) || strings.Contains(statsText, cActive.Addr) || strings.Contains(statsText, "distinct_users") {
		t.Fatalf("edge_entry_stats leaked sensitive fields: %s", statsText)
	}
	var ev edgeNodeEvidence
	if err := json.Unmarshal([]byte(statsText), &ev); err != nil {
		t.Fatalf("decode edge_entry_stats: %v (%s)", err, statsText)
	}
	for _, ent := range ev.Entries {
		if ent.KAnonReady || ent.Reachability != nil || ent.P90 != nil || ent.CompositeScore != nil || ent.ErrRate != nil || ent.LowGoodputRatio != nil {
			t.Fatalf("edge_entry_stats leaked !k_anon_ready metrics to model: %+v", ent)
		}
	}

	poolsText, failed := toolText(t, h, m.webToken, "edge_pools", map[string]any{})
	if failed || !strings.Contains(poolsText, `"min_users": 1`) {
		t.Fatalf("edge_pools tool mismatch: failed=%v text=%s", failed, poolsText)
	}

	activeBuckets, degradedBuckets, byNode, err := s.collectDegradedEdgeBuckets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if activeBuckets != 0 || degradedBuckets != 0 || len(byNode) != 0 {
		t.Fatalf("collectDegradedEdgeBuckets leaked !k_anon_ready bucket: active=%d degraded=%d nodes=%+v", activeBuckets, degradedBuckets, byNode)
	}
	optView, err := s.aiOptimizationView(ctx, defaultAIOptimizationSettings())
	if err != nil {
		t.Fatal(err)
	}
	rd, _ := optView["readiness"].(aiOptimizationReadiness)
	if rd.ActiveBucketsCount != 0 || rd.DegradedBucketsCount != 0 {
		t.Fatalf("aiOptimizationView leaked !k_anon_ready readiness counts: %+v", rd)
	}
}

func TestEdgeV0148EdgeProbeSampleVantageHTTPStatusExclusionAndRetention(t *testing.T) {
	s, admin, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)

	c1 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14820001").SetAddr("104.16.102.1").SetLabel("C1").SetState(edgecandidate.StateActive).SaveX(ctx)
	c2 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14820002").SetAddr("104.16.102.2").SetLabel("C2").SetState(edgecandidate.StateActive).SaveX(ctx)

	scout := pairFakeGate(t, admin)
	// c1：2 条 valid local_scout OK 样本（500000 bytes / 1000ms = 500000 B/s），混入 http 403/404 与 route_pending 失败样本均不得拉低 local_probe_ok_rate。
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetExecutorGateID(int(scout.id)).SetExecutorBucketID("cn:ct").SetStage("transfer").SetHTTPStatus(200).SetBytes(500000).SetDurationMs(1000).SetOk(true).SetAt(now).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetExecutorGateID(int(scout.id)).SetExecutorBucketID("cn:ct").SetStage("transfer").SetHTTPStatus(200).SetBytes(300000).SetDurationMs(1000).SetOk(true).SetAt(now.Add(-time.Minute)).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetExecutorGateID(int(scout.id)).SetExecutorBucketID("cn:ct").SetStage("http").SetHTTPStatus(403).SetOk(false).SetWhy("http 403").SetAt(now.Add(-2 * time.Minute)).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetExecutorGateID(int(scout.id)).SetExecutorBucketID("cn:ct").SetStage("http").SetHTTPStatus(404).SetOk(false).SetWhy("http 404").SetAt(now.Add(-3 * time.Minute)).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetExecutorGateID(int(scout.id)).SetExecutorBucketID("cn:ct").SetStage("route_pending").SetOk(false).SetAt(now.Add(-4 * time.Minute)).ExecX(ctx)
	// overseas_gate 仅更新 origin_check_ok，不能覆盖 local_probe_ok_rate。
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageOverseasGate).
		SetExecutorGateID(int(fg.id)).SetStage("transfer").SetOk(false).SetAt(now).ExecX(ctx)

	// c2：仅存在 center / overseas_gate 样本，没有 local_scout 样本 -> local_probe_ok_rate 必须保持 nil，origin_check_ok 有值。
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c2.Code).SetVantage(edgeprobesample.VantageCenter).
		SetStage("transfer").SetBytes(400000).SetDurationMs(1000).SetOk(true).SetAt(now).ExecX(ctx)

	// 91 天前过期样本应跟随 DailyDays (90d) 随锁会话同事务清理；15 天前仍保留。
	withinPolicy := db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetStage("transfer").SetOk(false).SetAt(now.Add(-15 * 24 * time.Hour)).SaveX(ctx)
	expired := db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetStage("transfer").SetOk(false).SetAt(now.Add(-91 * 24 * time.Hour)).SaveX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}

	sc1 := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n.ID), edgescore.CandidateCodeEQ(c1.Code), edgescore.BucketIDEQ(netbucket.BucketGlobal)).OnlyX(ctx)
	if sc1.LocalProbeOkRate == nil || *sc1.LocalProbeOkRate != 1.0 {
		t.Fatalf("expected 403/404 and route_pending excluded so local_probe_ok_rate=1.0, got %v", sc1.LocalProbeOkRate)
	}
	if sc1.LocalProbeGoodputBps == nil || *sc1.LocalProbeGoodputBps != 400000 {
		t.Fatalf("expected median local_probe_goodput_bps=400000 bytes/s, got %v", sc1.LocalProbeGoodputBps)
	}
	if sc1.OriginCheckOk == nil || *sc1.OriginCheckOk {
		t.Fatalf("expected overseas_gate sample to set origin_check_ok=false, got %v", sc1.OriginCheckOk)
	}

	sc2 := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n.ID), edgescore.CandidateCodeEQ(c2.Code), edgescore.BucketIDEQ(netbucket.BucketGlobal)).OnlyX(ctx)
	if sc2.LocalProbeOkRate != nil || sc2.LocalProbeGoodputBps != nil {
		t.Fatalf("center/overseas sample must not populate local_probe metrics: %+v", sc2)
	}
	if sc2.OriginCheckOk == nil || !*sc2.OriginCheckOk {
		t.Fatalf("expected center sample to set origin_check_ok=true, got %v", sc2.OriginCheckOk)
	}

	existsExpired, err := db.EdgeProbeSample.Query().Where(edgeprobesample.IDEQ(expired.ID)).Exist(ctx)
	if err != nil || existsExpired {
		t.Fatalf("expected expired EdgeProbeSample deleted (exist=%v err=%v)", existsExpired, err)
	}
	if existsWithin, e := db.EdgeProbeSample.Query().Where(edgeprobesample.IDEQ(withinPolicy.ID)).Exist(ctx); e != nil || !existsWithin {
		t.Fatalf("expected 15d EdgeProbeSample preserved within 90d retention (exist=%v err=%v)", existsWithin, e)
	}
}

func TestEdgeV0148LowGoodputReplacementQuarantineAndNoSpareAlertDedup(t *testing.T) {
	s, _, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)

	db.EdgePool.UpdateOneID(pool.ID).
		SetTopK(1).
		SetMinUsers(1).
		SetMinGoodputBps(100000).
		SetAutoPromote(true).
		SetAutoQuarantine(true).
		ExecX(ctx)

	cBad := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14830001").SetAddr("104.16.103.1").SetLabel("BadActive").SetState(edgecandidate.StateActive).SaveX(ctx)
	cSpare := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14830002").SetAddr("104.16.103.2").SetLabel("GoodSpare").SetState(edgecandidate.StateShadow).SaveX(ctx)
	u1 := db.User.Create().SetEmail("v0148-goodput@edge.test").SetPasswordHash("x").SaveX(ctx)

	// cBad：高连通率但连续 2 小时窗口吞吐低于 min_goodput_bps=100KB/s（20KB/s + 多数 low_goodput_conns）；
	// cSpare：有 1 条 local_scout 健康高吞吐样本，作为可用备胎。
	for i := 0; i < 2; i++ {
		h := now.Add(-time.Duration(i) * time.Hour)
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cBad.Code).SetBucketID("cn:ct").SetHourAt(h).SetUserID(u1.ID).SetOffered(true).SetHit(true).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cBad.Code).SetBucketID("cn:ct").SetColo("SJC").SetHourAt(h).
			SetHcHits(2).SetTrafficConns(4).SetLowGoodputConns(3).SetBytesDown(20000).SetDurationMs(1000).SetErrCount(0).ExecX(ctx)
	}
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(cSpare.Code).SetVantage(edgeprobesample.VantageLocalScout).
		SetStage("transfer").SetHTTPStatus(200).SetBytes(300000).SetDurationMs(1000).SetOk(true).SetAt(now).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}

	badAfter := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(cBad.Code)).OnlyX(ctx)
	spareAfter := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(cSpare.Code)).OnlyX(ctx)
	if spareAfter.State != edgecandidate.StateActive || spareAfter.StateReason != "auto_promote_replacement" {
		t.Fatalf("expected cSpare promoted as replacement, got state=%s reason=%s", spareAfter.State, spareAfter.StateReason)
	}
	if badAfter.State != edgecandidate.StateQuarantined || badAfter.StateReason != "auto_quarantine_low_goodput" {
		t.Fatalf("expected cBad quarantined for low goodput in same tx, got state=%s reason=%s", badAfter.State, badAfter.StateReason)
	}

	// 现在仅剩 cSpare 为 active；让 cSpare 在新 2 小时窗口连续低吞吐且池内再无健康 shadow，连跑两次检查 edge-no-spare 告警与审计去重。
	now2 := now.Add(3 * time.Hour)
	for i := 0; i < 2; i++ {
		h := now2.Add(-time.Duration(i) * time.Hour)
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cSpare.Code).SetBucketID("cn:ct").SetHourAt(h).SetUserID(u1.ID).SetOffered(true).SetHit(true).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cSpare.Code).SetBucketID("cn:ct").SetColo("SJC").SetHourAt(h).
			SetHcHits(2).SetTrafficConns(4).SetLowGoodputConns(4).SetBytesDown(10000).SetDurationMs(1000).SetErrCount(0).ExecX(ctx)
	}
	for round := 0; round < 2; round++ {
		if err := s.MaterializeEdgeScores(ctx, now2); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, err := s.Store.KV.Get(ctx, edgeNoSpareAlertKey(pool.ID)); err != nil || !ok {
		t.Fatalf("expected edge-no-spare alert key present (ok=%v err=%v)", ok, err)
	}
	alertCount, err := db.Audit.Query().Where(audit.ActionEQ("edge_pool.no_spare_alert"), audit.TargetEQ("edge_pool:"+itoa(pool.ID))).Count(ctx)
	if err != nil || alertCount != 1 {
		t.Fatalf("expected deduplicated single edge_pool.no_spare_alert audit, got count=%d err=%v", alertCount, err)
	}

	// 在下一轮（窗口移出旧劣化或新写入高吞吐）恢复后，edge-no-spare 应自动清除并记录恢复审计。
	now3 := now2.Add(25 * time.Hour)
	db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cSpare.Code).SetBucketID("cn:ct").SetHourAt(now3).SetUserID(u1.ID).SetOffered(true).SetHit(true).ExecX(ctx)
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cSpare.Code).SetBucketID("cn:ct").SetColo("SJC").SetHourAt(now3).
		SetHcHits(2).SetTrafficConns(4).SetLowGoodputConns(0).SetBytesDown(500000).SetDurationMs(1000).SetErrCount(0).ExecX(ctx)
	if err := s.MaterializeEdgeScores(ctx, now3); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Store.KV.Get(ctx, edgeNoSpareAlertKey(pool.ID)); err != nil || ok {
		t.Fatalf("expected edge-no-spare alert cleared after recovery (ok=%v err=%v)", ok, err)
	}
	recCount, err := db.Audit.Query().Where(audit.ActionEQ("edge_pool.no_spare_recovered"), audit.TargetEQ("edge_pool:"+itoa(pool.ID))).Count(ctx)
	if err != nil || recCount != 1 {
		t.Fatalf("expected edge_pool.no_spare_recovered audit, got count=%d err=%v", recCount, err)
	}
}

func TestEdgeV0148LegacyEdgeDirectRootPathSkippedWithoutBlockingPeers(t *testing.T) {
	s, admin, fg, peerNode, pool, cert := setupEdgeGateNodeFixture(t, "edge+direct")
	ctx := t.Context()
	db := s.Store.Ent
	db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14840001").SetAddr("104.16.104.1").SetLabel("C1").SetState(edgecandidate.StateActive).ExecX(ctx)

	// 1. 新建或更新为 edge+direct + ws_path="/" 均应明确拒绝 422 edge_direct_root_path_forbidden。
	badCreate := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(fg.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2083,
		"skip_probe":   true,
		"edge_mode":    "edge+direct",
		"edge_pool_id": pool.ID,
		"settings":     map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/"},
	}, 422)
	if code, _ := errMap(badCreate)["code"]; code != "edge_direct_root_path_forbidden" {
		t.Fatalf("expected 422 edge_direct_root_path_forbidden on create, got %v", badCreate)
	}
	badPatch := mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(peerNode.ID), map[string]any{
		"edge_mode": "edge+direct",
		"settings":  map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/"},
	}, 422)
	if code, _ := errMap(badPatch)["code"]; code != "edge_direct_root_path_forbidden" {
		t.Fatalf("expected 422 edge_direct_root_path_forbidden on patch, got %v", badPatch)
	}

	// 2. 构造存量 ws_path="/" 的 edge+direct 节点与同 Gate 正常 peerNode 共存。
	legacyNode := db.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(peerNode.ExitID).
		SetName("LegacyRootWS").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(2087).
		SetNetwork("ws").
		SetSecurity("tls").
		SetCertID(cert.ID).
		SetEdgeMode("edge+direct").
		SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/"}).
		SaveX(ctx)

	nodesList := mustJSON(t, admin, "GET", "/api/v1/admin/nodes", nil, 200)
	items, _ := nodesList["items"].([]any)
	warnings := map[int]string{}
	for _, raw := range items {
		it, _ := raw.(map[string]any)
		w, _ := it["edge_direct_warning"].(string)
		warnings[numberOf(it["id"])] = w
	}
	if warnings[legacyNode.ID] != "edge_direct_root_path_skipped" || warnings[peerNode.ID] != "" {
		t.Fatalf("unexpected edge_direct_warning map: %+v", warnings)
	}

	gRow := db.Gate.GetX(ctx, int(fg.id))
	cfg, err := s.compileGateConfig(ctx, gRow)
	if err != nil {
		t.Fatalf("compileGateConfig should skip only legacy direct route without failing gate: %v", err)
	}
	if cfg.EdgeFront == nil || len(cfg.EdgeFront.Listeners) != 2 {
		t.Fatalf("expected 2 EdgeFront listeners (peerNode + legacyNode), got %+v", cfg.EdgeFront)
	}
	var legacyCand, legacyDirect, peerCand, peerDirect int
	for _, l := range cfg.EdgeFront.Listeners {
		for _, r := range l.Routes {
			switch r.NodeID {
			case int64(legacyNode.ID):
				if r.Direct {
					legacyDirect++
				} else {
					legacyCand++
				}
			case int64(peerNode.ID):
				if r.Direct {
					peerDirect++
				} else {
					peerCand++
				}
			}
		}
	}
	if legacyDirect != 0 || legacyCand != 1 || peerDirect != 1 || peerCand != 1 {
		t.Fatalf("unexpected route isolation: legacy(direct=%d,cand=%d) peer(direct=%d,cand=%d)", legacyDirect, legacyCand, peerDirect, peerCand)
	}

	// 3. R1-01：存量根路径 legacyNode 订阅输出不得包含直连项，且自愈评估按 "edge" 保护最后一条 active 候选不被孤立隔离。
	u := db.User.Create().SetEmail("v0148-legacy-root@edge.test").SetPasswordHash("x").SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := db.Link.Create().SetUserID(u.ID).SetName("RootCheck").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	subReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+l.Token+"?target=clash", nil)
	subReq.TLS = &tls.ConnectionState{}
	subRec := httptest.NewRecorder()
	s.Router().ServeHTTP(subRec, subReq)
	if subRec.Code != 200 {
		t.Fatalf("legacy root clash = %d %s", subRec.Code, subRec.Body.String())
	}
	var subDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(subRec.Body.Bytes(), &subDoc); err != nil {
		t.Fatal(err)
	}
	var legacyDirectOut, legacyCandOut, peerDirectOut int
	for _, p := range subDoc.Proxies {
		name, _ := p["name"].(string)
		server, _ := p["server"].(string)
		if strings.Contains(name, "LegacyRootWS") {
			if server == gRow.PublicHost {
				legacyDirectOut++
			} else if server == "104.16.104.1" {
				legacyCandOut++
			}
		} else if server == gRow.PublicHost {
			peerDirectOut++
		}
	}
	if legacyDirectOut != 0 || legacyCandOut != 1 || peerDirectOut == 0 {
		t.Fatalf("unexpected subscription output for legacy root node: legacyDirect=%d legacyCand=%d peerDirect=%d body=%s",
			legacyDirectOut, legacyCandOut, peerDirectOut, subRec.Body.String())
	}

	// 将 peerNode 停用使 pool 只剩 legacyNode；即使唯一 active 候选劣化也不得隔离，同时触发 edge-no-spare。
	db.Node.UpdateOneID(peerNode.ID).SetEnabled(false).ExecX(ctx)
	db.EdgePool.UpdateOneID(pool.ID).SetMinUsers(1).SetAutoQuarantine(true).ExecX(ctx)
	now := time.Now().UTC().Truncate(time.Hour)
	db.EdgeBucketUser.Delete().Where(edgebucketuser.NodeIDEQ(legacyNode.ID), edgebucketuser.UserIDEQ(u.ID)).ExecX(ctx)
	for i := 0; i < 3; i++ {
		h := now.Add(-time.Duration(i) * time.Hour)
		db.EdgeBucketUser.Create().SetNodeID(legacyNode.ID).SetCandidateCode("14840001").SetBucketID("global").SetHourAt(h).SetUserID(u.ID).SetOffered(true).SetHit(false).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(legacyNode.ID).SetCandidateCode("14840001").SetBucketID("global").SetColo("HKG").SetHourAt(h).SetTrafficConns(5).SetErrCount(5).ExecX(ctx)
	}
	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	onlyCand := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ("14840001")).OnlyX(ctx)
	if onlyCand.State != edgecandidate.StateActive {
		t.Fatalf("legacy root-skipped node must protect sole active candidate from isolation, got state=%s reason=%s", onlyCand.State, onlyCand.StateReason)
	}
	if _, ok, err := s.Store.KV.Get(ctx, edgeNoSpareAlertKey(pool.ID)); err != nil || !ok {
		t.Fatalf("expected edge-no-spare alert when legacy root-skipped node protects last active (ok=%v err=%v)", ok, err)
	}
}

func TestEdgeV0148LegacyDraftShadowMinUsersRejected(t *testing.T) {
	s, _, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()

	cap, ok := findCap("laya_remediation", "edge.pool.update_policy")
	if !ok {
		t.Fatal("missing edge.pool.update_policy capability")
	}
	err := s.checkArgs(ctx, newPlanCtx("laya_remediation"), cap.Params, map[string]any{
		"node_id":          n.ID,
		"edge_pool_id":     pool.ID,
		"shadow_min_users": 2,
	})
	var guard *edgeGuardError
	if !errors.As(err, &guard) || guard.Code != "legacy_draft_schema_outdated" {
		t.Fatalf("expected checkArgs error code legacy_draft_schema_outdated, got err=%v", err)
	}

	m := &mcpServer{webToken: randomToken(32)}
	h := s.mcpHandler(m)
	layaTok := randomHex(32)
	grant := securityRunGrant{RunID: randomHex(16), TraceID: randomHex(16), Until: time.Now().Add(time.Minute), Observation: true, Point: "edge.bucket"}
	if err := s.Store.KV.Set(ctx, "security-run:"+digest(layaTok), mustString(grant), time.Minute); err != nil {
		t.Fatal(err)
	}
	outText, failed := toolText(t, h, layaTok, "draft_edge_change", map[string]any{
		"explain":          "测试旧字段拦截",
		"action":           "edge.pool.update_policy",
		"node_id":          n.ID,
		"edge_pool_id":     pool.ID,
		"shadow_min_users": 2,
	})
	if !failed || !strings.Contains(outText, "legacy_draft_schema_outdated") {
		t.Fatalf("expected draft_edge_change to reject shadow_min_users with legacy_draft_schema_outdated, failed=%v out=%s", failed, outText)
	}
}

func TestEdgeV0148NetbucketPreloadNoUnreadyCacheReloadAndSystemStatus(t *testing.T) {
	s, admin := newInstalledServer(t)
	t.Cleanup(s.closeNetbucketCache)
	t.Cleanup(s.stopAssetPrepares)
	ctx := t.Context()

	// 1. 初始空目录不得固化未就绪缓存，netbucketStatus 与 system_status 一致报告 not_ready。
	initial := s.netbucketStatus()
	if initial["status"] != "not_ready" || initial["v4_ready"] != false || initial["v6_ready"] != false {
		t.Fatalf("unexpected initial netbucketStatus: %v", initial)
	}
	sysBefore := mustJSON(t, admin, "GET", "/api/v1/admin/workers/system", nil, 200)
	nbBefore, _ := sysBefore["netbucket"].(map[string]any)
	if nbBefore["status"] != "not_ready" {
		t.Fatalf("expected system_status netbucket=not_ready, got %v", sysBefore["netbucket"])
	}

	// 2. 注入本地构建的合法 v4 xdb，preloadNetbucketAssets 下载、重载缓存并更新 lookupBucketInMemory 与 system_status。
	xdbPath := buildEdgeScoreTestXDB(t, []edgeTestSegment{{
		start:  netip.MustParseAddr("113.108.0.0"),
		end:    netip.MustParseAddr("113.108.255.255"),
		region: "中国|广东省|广州市|中国电信|CN",
	}})
	xdbBody, err := os.ReadFile(xdbPath)
	if err != nil {
		t.Fatal(err)
	}
	sumRaw := sha256.Sum256(xdbBody)
	wantSHA := hex.EncodeToString(sumRaw[:])

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(xdbBody)
	}))
	t.Cleanup(upstream.Close)

	s.GitHub = &ghrelease.Client{HTTP: upstream.Client()}
	s.netbucketURLs = map[string][]string{"v4": {upstream.URL + "/ip2region_v4.xdb"}}
	oldLookup := netbucketAssetLookup
	netbucketAssetLookup = func(family string) (contracts.NetbucketAsset, bool) {
		if family != "v4" {
			return contracts.NetbucketAsset{}, false
		}
		return contracts.NetbucketAsset{
			Family: "v4",
			Tag:    contracts.NetbucketTag,
			Name:   contracts.NetbucketV4Name,
			URLs:   []string{"https://example.invalid/ip2region_v4.xdb"},
			Size:   int64(len(xdbBody)),
			SHA256: wantSHA,
		}, true
	}
	t.Cleanup(func() { netbucketAssetLookup = oldLookup })

	s.preloadNetbucketAssets(ctx)
	s.prepareWG.Wait()
	s.preloadNetbucketAssets(ctx)

	after := s.netbucketStatus()
	if after["v4_ready"] != true || after["status"] != "partial" {
		t.Fatalf("expected netbucket reloaded to v4_ready=true partial, got %v", after)
	}
	sysAfter := mustJSON(t, admin, "GET", "/api/v1/admin/workers/system", nil, 200)
	nbAfter, _ := sysAfter["netbucket"].(map[string]any)
	if nbAfter["v4_ready"] != true || nbAfter["status"] != "partial" {
		t.Fatalf("expected system_status updated after preload, got %v", sysAfter["netbucket"])
	}
	if bucket := s.lookupBucketInMemory("113.108.1.2"); bucket != "cn:ct:guangdong" {
		t.Fatalf("expected in-memory bucket lookup=cn:ct:guangdong after reload, got %q", bucket)
	}
}

func TestEdgeV0148CloudflareRetryBackoffAndRetryAfter(t *testing.T) {
	oldBase := cfAPIRetryBaseDelay
	cfAPIRetryBaseDelay = time.Millisecond
	t.Cleanup(func() { cfAPIRetryBaseDelay = oldBase })

	s, _ := newInstalledServer(t)
	sealed, err := s.Crypto.Encrypt("cf-token-secret")
	if err != nil {
		t.Fatal(err)
	}

	var attempts atomic.Int32
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		switch n {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000}]}`))
		case 2:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10001}]}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ok"}}`))
		}
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	var out map[string]any
	if err := s.cfAPI(t.Context(), sealed, http.MethodGet, "/zones/z1", nil, &out); err != nil {
		t.Fatalf("cfAPI failed across 429/503 retries: %v", err)
	}
	if attempts.Load() != 3 || out["id"] != "ok" {
		t.Fatalf("unexpected retry outcome: attempts=%d out=%v", attempts.Load(), out)
	}

	// 验证 cfRetryDelay 指数退避、整数 Retry-After、HTTP-Date Retry-After 与上限截断。
	if got := cfRetryDelay(0, "10"); got != cfAPIRetryMaxDelay {
		t.Fatalf("expected capped retry delay=%v, got %v", cfAPIRetryMaxDelay, got)
	}
	if got := cfRetryDelay(0, "1"); got != time.Second {
		t.Fatalf("expected integer Retry-After 1s, got %v", got)
	}
	httpDate := time.Now().UTC().Add(2 * time.Second).Format(http.TimeFormat)
	if got := cfRetryDelay(0, httpDate); got <= 0 || got > 2500*time.Millisecond {
		t.Fatalf("expected HTTP-date Retry-After in (0, 2.5s], got %v", got)
	}
}

func TestEdgeV0148DSHRedirectSafetyAndDefaultWorkspace(t *testing.T) {
	badTargets := []string{
		"",
		"https://evil.example/steal",
		"//evil.example/steal",
		"/\\evil.example",
		"/gates\r\nSet-Cookie: a=b",
		"/gates?token=leak123",
		"/gates?NEXT_TOKEN=leak",
		"javascript:alert(1)",
	}
	for _, raw := range badTargets {
		if got := safeDSHRedirectLocation(raw); got != "/" {
			t.Fatalf("safeDSHRedirectLocation(%q) = %q, want %q", raw, got, "/")
		}
	}
	if got := safeDSHRedirectLocation("/gates?expand=1#sec-node"); got != "/gates?expand=1#sec-node" {
		t.Fatalf("valid relative location was rewritten: %q", got)
	}

	root := t.TempDir()
	layout := dsh.Layout{Root: root}
	want := filepath.Join(root, "state", "workspace", "deepseek-harness", "default-workspace")
	if got := layout.DefaultWorkspace(); got != want {
		t.Fatalf("DefaultWorkspace() = %q, want %q", got, want)
	}
}

func TestEdgeV0148OpaquePrefixProposedRouteAndPendingProbe(t *testing.T) {
	s, admin, fg, wsNode, pool, cert := setupEdgeGateNodeFixture(t, "edge+direct")
	ctx := t.Context()
	db := s.Store.Ent
	grpcNode := db.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(wsNode.ExitID).
		SetName("GRPC-Edge").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(2083).
		SetNetwork("grpc").
		SetSecurity("tls").
		SetCertID(cert.ID).
		SetEdgeMode("edge").
		SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "grpc_service_name": "weir-grpc"}).
		SaveX(ctx)
	db.Gate.UpdateOneID(int(fg.id)).SetKernelsRunning(map[string]string{"xray": "26.3.27"}).ExecX(ctx)
	s.clearAllSubscriptionCacheForTest(ctx)

	subVerBefore, err := s.Store.SubscriptionCacheVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gateRevBefore := db.Gate.GetX(ctx, int(fg.id)).ConfigRevision

	// 1. 新增 proposed 候选：必须推进 Gate ConfigRevision 但不得清空订阅缓存。
	createdCand := mustJSON(t, admin, "POST", "/api/v1/admin/edge-pools/"+itoa(pool.ID)+"/candidates", map[string]any{
		"addr":  "104.16.109.1",
		"label": "Proposed-1",
		"state": "proposed",
	}, 200)
	candCode, _ := createdCand["code"].(string)
	cand := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(candCode)).OnlyX(ctx)

	gateAfter := db.Gate.GetX(ctx, int(fg.id))
	if gateAfter.ConfigRevision <= gateRevBefore {
		t.Fatalf("expected ConfigRevision bumped for proposed candidate, before=%d after=%d", gateRevBefore, gateAfter.ConfigRevision)
	}
	subVerAfter, err := s.Store.SubscriptionCacheVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if subVerAfter != subVerBefore {
		t.Fatalf("proposed candidate creation must not invalidate subscription cache: before=%q after=%q", subVerBefore, subVerAfter)
	}

	// 2. compileGateConfig 与 renderSubscriptionEntries 的 ws/grpc 前缀均严格匹配 EdgeCandidateRoutePrefix。
	salt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := s.compileGateConfig(ctx, gateAfter)
	if err != nil {
		t.Fatal(err)
	}
	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix(salt, int64(wsNode.ID), cand.Code, "ws")
	_, grpcTagPrefix := contracts.EdgeCandidateRoutePrefix(salt, int64(grpcNode.ID), cand.Code, "grpc")
	foundWS, foundGRPC := false, false
	for _, l := range cfg.EdgeFront.Listeners {
		for _, r := range l.Routes {
			if r.CandidateCode == cand.Code && r.NodeID == int64(wsNode.ID) && r.PathPrefix == wsPrefix {
				foundWS = true
			}
			if r.CandidateCode == cand.Code && r.NodeID == int64(grpcNode.ID) && r.LinkTagPrefix == grpcTagPrefix {
				foundGRPC = true
			}
		}
	}
	if !foundWS || !foundGRPC {
		t.Fatalf("missing compiled opaque proposed route: ws=%v grpc=%v listeners=%+v", foundWS, foundGRPC, cfg.EdgeFront.Listeners)
	}

	cred := s.probeCredentialOrDummyForTest(t, ctx, wsNode)
	rendered := s.renderSubscriptionEntries(ctx, []subscriptionEntry{
		{Entry: Entry{Name: "WS", EdgeCandidateCode: cand.Code}, node: wsNode, gate: gateAfter, credential: cred, candidate: cand, linkTag: "tg"},
		{Entry: Entry{Name: "GRPC", EdgeCandidateCode: cand.Code}, node: grpcNode, gate: gateAfter, credential: cred, candidate: cand, linkTag: "tg"},
	})
	for i, item := range rendered {
		if item.Error != "" || strings.Contains(item.URI, "/w/") || strings.Contains(item.URI, "w-") {
			t.Fatalf("rendered entry %d invalid or leaked legacy prefix: %+v", i, item)
		}
	}
	uWS, _ := url.Parse(rendered[0].URI)
	uGRPC, _ := url.Parse(rendered[1].URI)
	if uWS.Query().Get("path") != wsPrefix+"/tg" || uGRPC.Query().Get("serviceName") != grpcTagPrefix+"tg" {
		t.Fatalf("rendered opaque prefixes mismatch compileGateConfig: ws=%q (want %q), grpc=%q (want %q)",
			uWS.Query().Get("path"), wsPrefix+"/tg", uGRPC.Query().Get("serviceName"), grpcTagPrefix+"tg")
	}

	// 3. AppliedRevision 落后于 ConfigRevision 时触发 probeEdgeCandidate -> route_pending，不写 EdgeProbeSample 且释放冷却锁。
	oldWait, oldPoll := edgeRouteApplyWaitTimeout, edgeRouteApplyPollInterval
	edgeRouteApplyWaitTimeout = 40 * time.Millisecond
	edgeRouteApplyPollInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		edgeRouteApplyWaitTimeout = oldWait
		edgeRouteApplyPollInterval = oldPoll
	})
	stubDeployedProbe(t, func(_ context.Context, _ nodeprobe.Options) (nodeprobe.Result, error) {
		t.Fatal("probe must not execute while route_pending")
		return nodeprobe.Result{}, nil
	})
	db.Gate.UpdateOneID(int(fg.id)).
		SetAppliedRevision(0).
		SetLastSeenAt(time.Now().UTC()).
		Where(gate.IDEQ(int(fg.id))).
		ExecX(ctx)

	res, err := s.probeEdgeCandidate(ctx, wsNode, cand, 1, JobRun{})
	if !errors.Is(err, errEdgeRoutePending) || res.Stage != "route_pending" || res.Status != "unknown" {
		t.Fatalf("expected route_pending / errEdgeRoutePending, got res=%+v err=%v", res, err)
	}
	sampleCount, err := db.EdgeProbeSample.Query().Where(edgeprobesample.NodeIDEQ(wsNode.ID), edgeprobesample.CandidateCodeEQ(cand.Code)).Count(ctx)
	if err != nil || sampleCount != 0 {
		t.Fatalf("expected 0 EdgeProbeSample written during route_pending, got %d (%v)", sampleCount, err)
	}
	if _, locked, err := s.Store.KV.Get(ctx, edgeCandidateProbeCooldownKey(wsNode.ID, cand.Code)); err != nil || locked {
		t.Fatalf("expected probe cooldown released on route_pending (locked=%v err=%v)", locked, err)
	}
}

func TestEdgeV0148NonEdgeSelfSignedPinPreservedAndStaleCDNHostIgnored(t *testing.T) {
	s, admin, hy2 := readyDeployedNode(t, "hysteria2")
	ctx := t.Context()
	db := s.Store.Ent
	gRow := db.Gate.GetX(ctx, hy2.GateID)
	db.Gate.UpdateOneID(gRow.ID).SetPublicHost("203.0.113.20").ExecX(ctx)
	gRow = db.Gate.GetX(ctx, gRow.ID)

	// 在已关闭优选（edge_mode="off"）的自签 Hysteria2 与 TUIC 节点上模拟残留 cdn_host，验证不会覆写 SNI/Host 也不会剥离指纹。
	hy2Settings := map[string]any{}
	for k, v := range hy2.Settings {
		hy2Settings[k] = v
	}
	hy2Settings["cdn_host"] = "stale-cdn.example.test"
	hy2Settings["tls_sni"] = "origin.example.test"
	hy2 = db.Node.UpdateOneID(hy2.ID).SetEdgeMode("off").SetSettings(hy2Settings).SaveX(ctx)
	if hy2.CertID == nil {
		t.Fatal("hysteria2 missing self-signed cert")
	}
	hy2Cert := db.Certificate.GetX(ctx, *hy2.CertID)
	wantPin, wantSPKI := certPins(hy2Cert.CertPem)
	if wantPin == "" || wantSPKI == "" {
		t.Fatal("missing self-signed cert pin/spki")
	}

	hy2Dial, err := nodeEdgeDialWithSalt("", hy2, gRow, nil, "")
	if err != nil {
		t.Fatalf("nodeEdgeDialWithSalt non-edge error: %v", err)
	}
	if hy2Dial.stripPin || hy2Dial.sni != "" || hy2Dial.host != "" || hy2Dial.server != "203.0.113.20" {
		t.Fatalf("unexpected non-edge dial (stale cdn_host leaked or stripPin=true): %+v", hy2Dial)
	}

	tuicNode := db.Node.Create().
		SetGateID(gRow.ID).
		SetExitID(hy2.ExitID).
		SetName("TUIC-SelfSigned").
		SetKernel("sing-box").
		SetProtocol("tuic").
		SetPort(24443).
		SetNetwork("udp").
		SetSecurity("tls").
		SetCertID(*hy2.CertID).
		SetEdgeMode("off").
		SetSettings(map[string]any{"tls_sni": "tuic-origin.example.test", "cdn_host": "stale-tuic-cdn.example.test"}).
		SaveX(ctx)
	tuicDial, err := nodeEdgeDialWithSalt("", tuicNode, gRow, nil, "")
	if err != nil {
		t.Fatalf("tuic non-edge dial error: %v", err)
	}
	if tuicDial.stripPin || tuicDial.sni != "" || tuicDial.host != "" {
		t.Fatalf("tuic non-edge dial leaked cdn_host or stripPin: %+v", tuicDial)
	}

	cred := s.probeCredentialOrDummyForTest(t, ctx, hy2)
	rendered := s.renderSubscriptionEntries(ctx, []subscriptionEntry{
		{Entry: Entry{Name: "HY2-SelfSigned"}, node: hy2, gate: gRow, credential: cred},
		{Entry: Entry{Name: "TUIC-SelfSigned"}, node: tuicNode, gate: gRow, credential: cred},
	})
	for i, wantSNI := range []string{"origin.example.test", "tuic-origin.example.test"} {
		if rendered[i].Error != "" {
			t.Fatalf("render entry %d error: %s", i, rendered[i].Error)
		}
		u, err := url.Parse(rendered[i].URI)
		if err != nil {
			t.Fatal(err)
		}
		if u.Query().Get("sni") != wantSNI || u.Query().Get("pinSHA256") != wantPin || u.Query().Get("spki") != wantSPKI {
			t.Fatalf("entry %d mismatch: sni=%q pin=%q spki=%q (want sni=%q pin=%q)",
				i, u.Query().Get("sni"), u.Query().Get("pinSHA256"), u.Query().Get("spki"), wantSNI, wantPin)
		}
	}

	// 验证管理员完整 Clash 订阅输出 Hysteria2 真实 fingerprint。
	adminDetail := mustJSON(t, admin, "GET", "/api/v1/admin/users/1", nil, 200)
	adminLinks := adminDetail["link_items"].([]any)
	adminToken := adminLinks[0].(map[string]any)["token"].(string)
	wProv := admin.do("GET", "/sub/"+adminToken+"?target=clash", nil, map[string]string{"User-Agent": "clash.meta/1.19"})
	if wProv.Code != 200 {
		t.Fatalf("clash sub = %d %s", wProv.Code, wProv.Body.String())
	}
	var clashDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(wProv.Body.Bytes(), &clashDoc); err != nil {
		t.Fatalf("yaml unmarshal clash provider: %v", err)
	}
	foundProvHy2 := false
	for _, px := range clashDoc.Proxies {
		if px["type"] == "hysteria2" {
			foundProvHy2 = true
			if px["fingerprint"] != wantPin {
				t.Fatalf("clash provider hysteria2 fingerprint = %v, want %q", px["fingerprint"], wantPin)
			}
		}
	}
	if !foundProvHy2 {
		t.Fatalf("clash provider missing hysteria2 proxy: %+v", clashDoc.Proxies)
	}

	// 验证 node_probe 链路同样为自签非优选节点保留指纹。
	var probedFingerprint any
	stubDeployedProbe(t, func(_ context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
		if len(opt.Client.Proxies) > 0 {
			probedFingerprint = opt.Client.Proxies[0]["fingerprint"]
		}
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "not_applicable"}, UDP: nodeprobe.Check{Status: "passed", LatencyMS: 11}}, nil
	})
	if _, err := s.runDeployedNodeTestNow(ctx, hy2.ID, 1, JobRun{}); err != nil {
		t.Fatalf("runDeployedNodeTestNow hy2: %v", err)
	}
	if probedFingerprint != wantPin {
		t.Fatalf("node_probe self-signed hy2 fingerprint = %v, want %q", probedFingerprint, wantPin)
	}

	// 验证 edge+direct 直连路径 stripPin=false 且带 cdn_host，而 cand != nil 优选候选保留 stripPin=true 并剥离指纹。
	pool := db.EdgePool.Create().SetName("PinCheckPool").SaveX(ctx)
	wsCert := db.Certificate.Create().SetName("ws-self-cert").SetDomain("origin.example.test").
		SetSource(certificate.SourceSelfSigned).SetCertPem(hy2Cert.CertPem).SetKeyPem(hy2Cert.KeyPem).
		SetSha256(hy2Cert.Sha256).SetNillableNotAfter(hy2Cert.NotAfter).SaveX(ctx)
	port := 2053
	wsNode := db.Node.Create().
		SetGateID(gRow.ID).SetExitID(hy2.ExitID).SetName("WS-EdgeDirect").
		SetKernel("xray").SetProtocol("vless").SetPort(port).SetNetwork("ws").SetSecurity("tls").
		SetCertID(wsCert.ID).SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).
		SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws"}).SaveX(ctx)
	directDial, err := nodeEdgeDialWithSalt("", wsNode, gRow, nil, "")
	if err != nil {
		t.Fatalf("edge+direct dial err: %v", err)
	}
	if directDial.stripPin || directDial.sni != "cdn.example.test" || directDial.host != "cdn.example.test" {
		t.Fatalf("unexpected edge+direct dial: %+v", directDial)
	}
	cand := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14890001").SetAddr("104.16.199.1").SetLabel("C").SetState(edgecandidate.StateActive).SaveX(ctx)
	salt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	candDial, err := nodeEdgeDialWithSalt(salt, wsNode, gRow, cand, "tg")
	if err != nil {
		t.Fatalf("candidate dial err: %v", err)
	}
	if !candDial.stripPin || candDial.sni != "cdn.example.test" || candDial.host != "cdn.example.test" {
		t.Fatalf("unexpected candidate dial: %+v", candDial)
	}
	if candStripped, err := shareLink(hy2, candDial, cred, "cand-link", hy2Cert); err != nil || strings.Contains(candStripped, "pinSHA256") || strings.Contains(candStripped, "spki") {
		t.Fatalf("candDial with stripPin=true must strip self-signed pin/spki: uri=%q err=%v", candStripped, err)
	}
}

func errMap(v map[string]any) map[string]any {
	m, _ := v["error"].(map[string]any)
	return m
}

func (s *Server) clearAllSubscriptionCacheForTest(ctx context.Context) {
	if s.Store != nil && s.Store.Ent != nil {
		_, _ = s.Store.Ent.SubscriptionCacheEntry.Delete().Exec(ctx)
	}
}

func (s *Server) probeCredentialOrDummyForTest(t *testing.T, ctx context.Context, n *ent.Node) *ent.Credential {
	t.Helper()
	if c, err := s.probeCredential(ctx, n); err == nil && c != nil {
		return c
	}
	u := s.Store.Ent.User.Create().SetEmail("v0148-cred-" + randomHex(4) + "@edge.test").SetPasswordHash("x").SaveX(ctx)
	return s.Store.Ent.Credential.Create().SetUserID(u.ID).SetUUID("11111111-1111-4111-8111-111111111111").SetPassword("pw").SaveX(ctx)
}

func TestEdgeV0148ProbeLinkTagExcludedFromPassiveObsAndMixedBatchAccepted(t *testing.T) {
	s, _, fg, n, pool, cert := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent

	cand := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14891001").SetAddr("104.16.191.1").SetLabel("C-Mixed").SetState(edgecandidate.StateActive).SaveX(ctx)
	u := db.User.Create().SetEmail("v0148-mixed-obs@edge.test").SetPasswordHash("x").SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := db.Link.Create().SetUserID(u.ID).SetName("MixedObs").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	l = db.Link.Query().Where(link.IDEQ(l.ID)).OnlyX(ctx)
	realTag := *l.EdgeLinkTag
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}

	gRow := db.Gate.GetX(ctx, int(fg.id))
	cfg, err := s.compileGateConfig(ctx, gRow)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EdgeFront == nil || len(cfg.EdgeFront.Listeners) != 1 || len(cfg.EdgeFront.Listeners[0].Routes) != 1 {
		t.Fatalf("unexpected EdgeFront config: %+v", cfg.EdgeFront)
	}

	beSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(beSrv.Close)
	bePort := beSrv.Listener.Addr().(*net.TCPAddr).Port

	rootDir := t.TempDir()
	certsDir := filepath.Join(rootDir, "certs")
	if err := os.MkdirAll(certsDir, 0750); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := selfSigned("cdn.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(certsDir, strconv.Itoa(cert.ID)+".crt"), []byte(certPEM), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(certsDir, strconv.Itoa(cert.ID)+".key"), []byte(keyPEM), 0600); err != nil {
		t.Fatal(err)
	}
	helper := gatehost.NewHelper(gatehost.Paths{
		Data:       filepath.Join(rootDir, "data"),
		CoresDir:   filepath.Join(rootDir, "cores"),
		CertsDir:   certsDir,
		KernelsDir: filepath.Join(rootDir, "kernels"),
		Root:       rootDir,
	})
	helper.ProcRoot = t.TempDir()

	efCfg := cfg.EdgeFront
	efCfg.TrustedCloudflare = []string{"127.0.0.1/32"}
	efCfg.Listeners[0].Routes[0].BackendPort = bePort
	routePrefix := efCfg.Listeners[0].Routes[0].PathPrefix

	var efPort int
	var applyRes gatehost.ApplyResult
	for range 5 {
		tmpLn, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		efPort = tmpLn.Addr().(*net.TCPAddr).Port
		_ = tmpLn.Close()
		efCfg.Listeners[0].Port = efPort
		applyRes = helper.Apply(ctx, gatehost.ApplyRequest{EdgeFront: efCfg})
		if applyRes.OK || applyRes.ConflictPort == 0 {
			break
		}
	}
	if !applyRes.OK {
		t.Fatalf("helper.Apply failed: %+v", applyRes)
	}
	t.Cleanup(func() {
		_, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = helper.Apply(context.Background(), gatehost.ApplyRequest{})
	})
	helperSrv := httptest.NewServer(helper.Handler())
	t.Cleanup(helperSrv.Close)

	poolRoots := x509.NewCertPool()
	poolRoots.AppendCertsFromPEM([]byte(certPEM))
	cfClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: poolRoots, ServerName: "cdn.example.test"}}}
	defer cfClient.CloseIdleConnections()

	sendViaEdgeFront := func(tag string) {
		req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+strconv.Itoa(efPort)+routePrefix+"/"+tag, nil)
		req.Host = "cdn.example.test"
		req.Header.Set("CF-Connecting-IP", "203.0.113.88")
		req.Header.Set("CF-Ray", "1-NRT")
		resp, err := cfClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("edgefront forward %s = %d", tag, resp.StatusCode)
		}
	}

	// 同时转发内部探活标签 "probe" 与真实订阅标签 realTag。
	sendViaEdgeFront(contracts.EdgeInternalProbeLinkTag)
	sendViaEdgeFront(realTag)

	var drained []contracts.EdgeObsBucketReport
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := helperSrv.Client().Post(helperSrv.URL+"/edgefront/obs/drain", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		var batch []contracts.EdgeObsBucketReport
		_ = json.NewDecoder(resp.Body).Decode(&batch)
		resp.Body.Close()
		if len(batch) > 0 {
			drained = append(drained, batch...)
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(drained) != 1 || len(drained[0].LinkTagsSeen) != 1 || drained[0].LinkTagsSeen[0] != realTag {
		t.Fatalf("expected only realTag %q in drained edgefront obs, got %+v", realTag, drained)
	}

	// 将 Gate 真正聚合出的混合批次上送到中心 /api/v1/agent/edge-obs，必须 200 OK 且入库 1 条 rollup。
	code, body := fg.call("POST", "/api/v1/agent/edge-obs", contracts.EdgeObsBatch{
		GateID:  fg.id,
		SentAt:  time.Now().UTC(),
		Reports: drained,
	})
	if code != 200 {
		t.Fatalf("ingest drained mixed batch = %d %s", code, body)
	}
	if cnt := db.EdgeObsRollup.Query().Where(edgeobsrollup.NodeIDEQ(n.ID), edgeobsrollup.CandidateCodeEQ(cand.Code)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 EdgeObsRollup row, got %d", cnt)
	}
	if cnt := db.EdgeBucketUser.Query().Where(edgebucketuser.NodeIDEQ(n.ID), edgebucketuser.UserIDEQ(u.ID), edgebucketuser.HitEQ(true)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 EdgeBucketUser hit row, got %d", cnt)
	}

	// 反例校验：若未排除 "probe" 标签直接送入中心，中心保持 fail-closed 返回 400 unknown_edge_link_tag。
	polluted := contracts.EdgeObsBatch{
		GateID: fg.id,
		SentAt: time.Now().UTC(),
		Reports: []contracts.EdgeObsBucketReport{{
			NodeID:        int64(n.ID),
			CandidateCode: cand.Code,
			BucketID:      "unknown",
			Colo:          "NRT",
			HourAt:        time.Now().UTC().Truncate(time.Hour),
			LinkTagsSeen:  []string{contracts.EdgeInternalProbeLinkTag},
			HCHits:        1,
		}},
	}
	badCode, badBody := fg.call("POST", "/api/v1/agent/edge-obs", polluted)
	if badCode != 400 || !strings.Contains(string(badBody), "unknown_edge_link_tag") {
		t.Fatalf("unfiltered probe tag = %d %s, want 400 unknown_edge_link_tag", badCode, badBody)
	}
}

func TestEdgeV0148AutoQuarantineNoSpareRespectsAutoPromoteOff(t *testing.T) {
	s, _, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)

	db.EdgePool.UpdateOneID(pool.ID).
		SetMinUsers(1).
		SetAutoPromote(false).
		SetAutoQuarantine(true).
		ExecX(ctx)

	cBadActive := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14892001").SetAddr("104.16.192.1").SetLabel("BadActive").SetState(edgecandidate.StateActive).SaveX(ctx)
	cGoodShadow := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14892002").SetAddr("104.16.192.2").SetLabel("GoodShadow").SetState(edgecandidate.StateShadow).SaveX(ctx)
	u := db.User.Create().SetEmail("v0148-no-promote@edge.test").SetPasswordHash("x").SaveX(ctx)

	for i := 0; i < 3; i++ {
		h := now.Add(-time.Duration(i) * time.Hour)
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cBadActive.Code).SetBucketID("global").SetHourAt(h).SetUserID(u.ID).SetOffered(true).SetHit(false).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cBadActive.Code).SetBucketID("global").SetColo("HKG").SetHourAt(h).SetTrafficConns(5).SetErrCount(5).ExecX(ctx)

		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cGoodShadow.Code).SetBucketID("global").SetHourAt(h).SetUserID(u.ID).SetOffered(true).SetHit(true).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cGoodShadow.Code).SetBucketID("global").SetColo("HKG").SetHourAt(h).SetHcHits(2).SetTrafficConns(5).SetBytesDown(200000).SetDurationMs(1000).SetErrCount(0).ExecX(ctx)
	}

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	gotActive := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(cBadActive.Code)).OnlyX(ctx)
	gotShadow := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(cGoodShadow.Code)).OnlyX(ctx)
	if gotShadow.State != edgecandidate.StateShadow {
		t.Fatalf("auto_promote=false must not promote shadow replacement, got state=%s reason=%s", gotShadow.State, gotShadow.StateReason)
	}
	if gotActive.State != edgecandidate.StateActive {
		t.Fatalf("must preserve sole active candidate when no replacement allowed, got state=%s", gotActive.State)
	}
	if _, ok, err := s.Store.KV.Get(ctx, edgeNoSpareAlertKey(pool.ID)); err != nil || !ok {
		t.Fatalf("expected edge-no-spare alert when replacement skipped due to auto_promote=false (ok=%v err=%v)", ok, err)
	}
}

func TestEdgeV0148ExpiredEdgeScorePurgedOnMaterializeAndFilteredInModelViews(t *testing.T) {
	s, admin, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)
	now0 := now.Add(-25 * time.Hour)

	c := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14893001").SetAddr("104.16.193.1").SetLabel("StaleCheck").SetState(edgecandidate.StateActive).SetPriority(0).SaveX(ctx)
	cFresh := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14893002").SetAddr("104.16.193.2").SetLabel("FreshCheck").SetState(edgecandidate.StateActive).SetPriority(1).SaveX(ctx)
	u1 := db.User.Create().SetEmail("v0148-stale1@edge.test").SetPasswordHash("x").SaveX(ctx)
	u2 := db.User.Create().SetEmail("v0148-stale2@edge.test").SetPasswordHash("x").SaveX(ctx)
	u3 := db.User.Create().SetEmail("v0148-stale3@edge.test").SetPasswordHash("x").SaveX(ctx)

	const staleBucket = "cn:cu:beijing"
	for _, u := range []*ent.User{u1, u2, u3} {
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(c.Code).SetBucketID(staleBucket).SetHourAt(now0).SetUserID(u.ID).SetOffered(true).SetHit(false).ExecX(ctx)
	}
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(c.Code).SetBucketID(staleBucket).SetColo("LAX").SetHourAt(now0).SetTrafficConns(10).SetErrCount(8).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now0); err != nil {
		t.Fatal(err)
	}
	if cnt := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n.ID), edgescore.BucketIDEQ(staleBucket)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 EdgeScore row for %s at now0, got %d", staleBucket, cnt)
	}

	// 推进 25 小时：该地理桶完全滑出 24h 窗口，再次物化必须在同一事务清除旧 EdgeScore 行。
	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n.ID), edgescore.BucketIDEQ(staleBucket)).CountX(ctx); cnt != 0 {
		t.Fatalf("expected stale EdgeScore row for %s purged after sliding out of 24h window, remaining=%d", staleBucket, cnt)
	}

	// 即使库里仍残留 >24h 的 k_anon_ready=true 脏行（bucket 与 global），且同池同时存在：
	// 1) 父桶继承来的低人数子桶（bucket_id="cn:cm:hainan", source_bucket_id="cn:cm", distinct_users=1, k_anon_ready=true）
	// 2) 新鲜非 k-匿名原生桶（"cn:ct:fujian", k_anon_ready=false）
	// 3) 新鲜原生 k-匿名桶（"cn:ct:guangdong", k_anon_ready=true）
	// 各读视图/订阅/AI 证据与 observations 均须同步过滤。
	staleRow := db.EdgeScore.Create().
		SetNodeID(n.ID).
		SetCandidateCode(c.Code).
		SetBucketID(staleBucket).
		SetSourceBucketID(staleBucket).
		SetDistinctUsers(5).
		SetKAnonReady(true).
		SetActiveClientHours(5).
		SetHitClientHours(1).
		SetReachability(0.2).
		SetCompositeScore(0.99).
		SetComputedAt(now.Add(-25 * time.Hour)).
		SaveX(ctx)
	db.EdgeScore.Create().
		SetNodeID(n.ID).
		SetCandidateCode(c.Code).
		SetBucketID(netbucket.BucketGlobal).
		SetSourceBucketID(netbucket.BucketGlobal).
		SetDistinctUsers(5).
		SetKAnonReady(true).
		SetActiveClientHours(5).
		SetHitClientHours(1).
		SetReachability(0.2).
		SetCompositeScore(0.99).
		SetComputedAt(now.Add(-25 * time.Hour)).
		OnConflictColumns(edgescore.FieldNodeID, edgescore.FieldCandidateCode, edgescore.FieldBucketID).
		UpdateNewValues().
		ExecX(ctx)
	db.EdgeScore.Create().
		SetNodeID(n.ID).
		SetCandidateCode(cFresh.Code).
		SetBucketID(staleBucket).
		SetSourceBucketID(staleBucket).
		SetDistinctUsers(4).
		SetKAnonReady(true).
		SetActiveClientHours(4).
		SetHitClientHours(3).
		SetReachability(0.75).
		SetCompositeScore(0.10).
		SetComputedAt(now).
		ExecX(ctx)
	db.EdgeScore.Create().
		SetNodeID(n.ID).SetCandidateCode(c.Code).SetBucketID("cn:cm:hainan").SetSourceBucketID("cn:cm").
		SetDistinctUsers(1).SetKAnonReady(true).SetActiveClientHours(1).SetHitClientHours(0).SetReachability(0.1).SetCompositeScore(0.1).SetComputedAt(now).ExecX(ctx)
	db.EdgeScore.Create().
		SetNodeID(n.ID).SetCandidateCode(c.Code).SetBucketID("cn:ct:fujian").SetSourceBucketID("cn:ct:fujian").
		SetDistinctUsers(1).SetKAnonReady(false).SetActiveClientHours(1).SetHitClientHours(0).SetReachability(0.1).SetComputedAt(now).ExecX(ctx)
	db.EdgeScore.Create().
		SetNodeID(n.ID).SetCandidateCode(c.Code).SetBucketID("cn:ct:guangdong").SetSourceBucketID("cn:ct:guangdong").
		SetDistinctUsers(4).SetKAnonReady(true).SetActiveClientHours(4).SetHitClientHours(2).SetReachability(0.5).SetCompositeScore(0.5).SetComputedAt(now).ExecX(ctx)

	if proj := projectEdgeScore(staleRow, true); proj.KAnonReady || proj.Reachability != nil {
		t.Fatalf("expected forModel=true projection to reject stale EdgeScore, got %+v", proj)
	}
	if projAdmin := projectEdgeScore(staleRow, false); projAdmin.KAnonReady || projAdmin.CompositeScore != nil {
		t.Fatalf("expected forModel=false projection to reject stale EdgeScore, got %+v", projAdmin)
	}
	if _, _, byNode, err := s.collectDegradedEdgeBuckets(ctx); err != nil || len(byNode[n.ID]) != 0 {
		t.Fatalf("expected collectDegradedEdgeBuckets to exclude stale and parent-inherited sub-buckets, err=%v byNode=%+v", err, byNode[n.ID])
	}

	// 1. 管理接口 /edge-pools/:id/scores 与 /nodes/:id 不得暴露超 24h 过期评分。
	scoresResp := mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools/"+itoa(pool.ID)+"/scores", nil, 200)
	for _, item := range scoresResp["scores"].([]any) {
		m := item.(map[string]any)
		if m["bucket_id"] == staleBucket && m["candidate_code"] == c.Code {
			t.Fatalf("listEdgeScores leaked stale >24h score: %+v", m)
		}
	}
	nodeResp := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID), nil, 200)
	for _, rawCand := range nodeResp["edge_candidates"].([]any) {
		cm := rawCand.(map[string]any)
		if cm["code"] == c.Code {
			if cm["composite_score"] != nil || cm["reachability"] != nil || cm["k_anon_ready"] != false {
				t.Fatalf("nodeView leaked stale >24h global score for %s: %+v", c.Code, cm)
			}
		}
	}

	// 2. 订阅排序同样忽略 >24h 过期评分（即使 c 过期分 0.99 也不优于新鲜 0.10 的 cFresh）。
	db.User.UpdateOneID(u1.ID).SetAllNodes(true).SetUnlimited(true).ExecX(ctx)
	lSub := db.Link.Create().SetUserID(u1.ID).SetName("StaleSortLink").SetToken(randomHex(16)).SetAllNodes(true).SetLastBucketID(staleBucket).SaveX(ctx)
	if err := s.SyncUser(ctx, u1.ID); err != nil {
		t.Fatal(err)
	}
	db.EdgePool.UpdateOneID(pool.ID).SetTopK(1).SetExploreRatioPct(0).ExecX(ctx)
	entries, err := s.selectSubscriptionEntries(ctx, db.User.GetX(ctx, u1.ID), lSub)
	if err != nil {
		t.Fatal(err)
	}
	var picked []string
	for _, e := range entries {
		if e.NodeID == n.ID {
			picked = append(picked, e.EdgeCandidateCode)
		}
	}
	if len(picked) != 1 || picked[0] != cFresh.Code {
		t.Fatalf("subscription sort must ignore stale >24h score and pick %s, got %v", cFresh.Code, picked)
	}

	// 3. 在 staleRow / 父桶继承子桶 cn:cm:hainan 仍留在 DB 时直接调用 recordPathProbe，确认仅写出原生 k-匿名新鲜桶 cn:ct:guangdong。
	probeRes1 := nodeTestResult{Status: "failed", External: "failed", Why: "probe fail 1", At: now.Add(time.Minute)}
	probeRes2 := nodeTestResult{Status: "failed", External: "failed", Why: "probe fail 2", At: now.Add(2 * time.Minute)}
	if err := s.recordPathProbe(ctx, n, c.Code, "b1", probeRes1); err != nil {
		t.Fatal(err)
	}
	if err := s.recordPathProbe(ctx, n, c.Code, "b1", probeRes2); err != nil {
		t.Fatal(err)
	}
	obsRows, err := db.Resource.Query().Where(resource.KindIn(observationPendingKind, observationKind)).All(ctx)
	if err != nil || len(obsRows) == 0 {
		t.Fatalf("expected recordPathProbe to enqueue observation record, len=%d err=%v", len(obsRows), err)
	}
	var obsBuf strings.Builder
	for _, row := range obsRows {
		raw, _ := json.Marshal(row.Data)
		obsBuf.Write(raw)
		obsBuf.WriteByte('\n')
	}
	obsStr := obsBuf.String()
	if !strings.Contains(obsStr, "cn:ct:guangdong") ||
		strings.Contains(obsStr, staleBucket) ||
		strings.Contains(obsStr, "cn:cm:hainan") ||
		strings.Contains(obsStr, `"cn:cm"`) ||
		strings.Contains(obsStr, "cn:ct:fujian") ||
		strings.Contains(obsStr, "distinct_users") {
		t.Fatalf("recordPathProbe observation filtering mismatch: %s", obsStr)
	}

	// 4. 升级前 v0.1.47 持久化积压观察队列记录必须在 processObservation 与诊断导出中就地清洗，防止旧 distinct_users/子桶/过期桶漏给 Laya。
	if _, err := db.Resource.Delete().Where(resource.KindIn(observationPendingKind, observationKind)).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var capturedLayaBodies []string
	refLaya := opsLaya(t, "normal")
	capturingLaya := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost && len(bodyBytes) > 0 {
			capturedLayaBodies = append(capturedLayaBodies, string(bodyBytes))
		}
		r.Body = io.NopCloser(strings.NewReader(string(bodyBytes)))
		r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(refLaya.URL, "http://")
		r.RequestURI = ""
		resp, reqErr := refLaya.Client().Do(r)
		if reqErr != nil {
			http.Error(w, reqErr.Error(), 502)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer capturingLaya.Close()
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": capturingLaya.URL, "model": "observer"})
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}

	legacyPayload := jsonText(map[string]any{
		"target": map[string]any{"node_id": n.ID, "candidate_code": c.Code},
		"bucket_scores": []map[string]any{
			{"bucket_id": "cn:ct:fujian", "source_bucket_id": "cn:ct:fujian", "distinct_users": 2, "k_anon_ready": false, "computed_at": now.Format(time.RFC3339)},
			{"bucket_id": "cn:cm:hainan", "source_bucket_id": "cn:cm", "distinct_users": 1, "k_anon_ready": true, "computed_at": now.Format(time.RFC3339)},
			{"bucket_id": staleBucket, "source_bucket_id": staleBucket, "distinct_users": 5, "k_anon_ready": true, "computed_at": now.Add(-25 * time.Hour).Format(time.RFC3339)},
			{"bucket_id": "cn:ct:guangdong", "source_bucket_id": "cn:ct:guangdong", "distinct_users": 4, "k_anon_ready": true, "reachability": 0.66, "computed_at": now.Format(time.RFC3339)},
		},
	})
	legacyObsID, err := s.enqueueObservation(ctx, observationInput{
		Point:    "edge.bucket",
		Resource: "node:" + itoa(n.ID) + ":cand:" + c.Code,
		Origin:   "center.recordPathProbe",
		Text:     legacyPayload,
		Identity: "legacy-v0147-backlog",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.processObservation(ctx); err != nil {
		t.Fatal(err)
	}
	if len(capturedLayaBodies) == 0 {
		t.Fatalf("expected Laya to receive processed legacy observation")
	}
	layaText := capturedLayaBodies[len(capturedLayaBodies)-1]
	diagEntry, err := s.diagnosticEntry(ctx, diagnostic.Selection{Kind: "observation", ID: legacyObsID})
	if err != nil {
		t.Fatal(err)
	}
	finalObs := readObservation(t, s, legacyObsID)
	for label, checked := range map[string]string{
		"laya_request":      layaText,
		"final_observation": finalObs.ExternalData.Text,
		"diagnostic_entry":  diagEntry.ExternalData["diagnostic_text"],
	} {
		if !strings.Contains(checked, "cn:ct:guangdong") {
			t.Fatalf("%s missing valid k-anon bucket cn:ct:guangdong: %s", label, checked)
		}
		for _, forbidden := range []string{"cn:ct:fujian", "cn:cm:hainan", staleBucket, "distinct_users", "computed_at"} {
			if strings.Contains(checked, forbidden) {
				t.Fatalf("%s leaked forbidden legacy observation content %q: %s", label, forbidden, checked)
			}
		}
	}
	if red := sanitizeObservationText("edge.bucket", `{"target":{"node_id":1},"bucket_scores":[{"distinct_users":2}`, now); strings.Contains(red, "distinct_users") {
		t.Fatalf("truncated legacy edge.bucket payload leaked distinct_users: %s", red)
	}
}

func TestEdgeV0148TrailingSlashDirectSubscriptionMatchesEdgeFront(t *testing.T) {
	s, admin, fg, wsNode, pool, cert := setupEdgeGateNodeFixture(t, "edge+direct")
	ctx := t.Context()
	db := s.Store.Ent
	db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14894001").SetAddr("104.16.194.1").SetLabel("SlashCand").SetState(edgecandidate.StateActive).ExecX(ctx)

	// 更新 wsNode 为 /ws/，并同 Gate 新建 /hu/ 与 /xh/ 节点
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(wsNode.ID), map[string]any{
		"edge_mode": "edge+direct",
		"settings":  map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws/"},
	}, 200)
	huNode := db.Node.Create().SetGateID(int(fg.id)).SetExitID(wsNode.ExitID).SetName("HU-Slash").
		SetKernel("xray").SetProtocol("vless").SetPort(2083).SetNetwork("httpupgrade").SetSecurity("tls").SetCertID(cert.ID).
		SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).SetSettings(map[string]any{"cdn_host": "cdn.example.test", "httpupgrade_path": "/hu/"}).SaveX(ctx)
	xhNode := db.Node.Create().SetGateID(int(fg.id)).SetExitID(wsNode.ExitID).SetName("XH-Slash").
		SetKernel("xray").SetProtocol("vless").SetPort(2087).SetNetwork("xhttp").SetSecurity("tls").SetCertID(cert.ID).
		SetEdgeMode("edge+direct").SetEdgePoolID(pool.ID).SetSettings(map[string]any{"cdn_host": "cdn.example.test", "xhttp_path": "/xh/"}).SaveX(ctx)

	u := db.User.Create().SetEmail("v0148-slash-sub@edge.test").SetPasswordHash("x").SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := db.Link.Create().SetUserID(u.ID).SetName("SlashLink").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	subReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+l.Token+"?target=base64", nil)
	subReq.TLS = &tls.ConnectionState{}
	subRec := httptest.NewRecorder()
	s.Router().ServeHTTP(subRec, subReq)
	if subRec.Code != 200 {
		t.Fatalf("base64 sub = %d %s", subRec.Code, subRec.Body.String())
	}
	rawBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(subRec.Body.String()))
	if err != nil {
		t.Fatal(err)
	}
	lines := string(rawBytes)
	for _, wantPath := range []string{"/ws/", "/hu/", "/xh/"} {
		if !strings.Contains(lines, "path="+url.QueryEscape(wantPath)) {
			t.Fatalf("direct subscription missing trailing slash %q in %s", wantPath, lines)
		}
	}

	gRow := db.Gate.GetX(ctx, int(fg.id))
	cfg, err := s.compileGateConfig(ctx, gRow)
	if err != nil {
		t.Fatal(err)
	}
	gotOrig := map[int64]string{}
	for _, ln := range cfg.EdgeFront.Listeners {
		for _, r := range ln.Routes {
			if r.Direct {
				gotOrig[r.NodeID] = r.OrigPath
			}
		}
	}
	if gotOrig[int64(wsNode.ID)] != "/ws/" || gotOrig[int64(huNode.ID)] != "/hu/" || gotOrig[int64(xhNode.ID)] != "/xh/" {
		t.Fatalf("unexpected compileGateConfig direct OrigPath map: %+v", gotOrig)
	}
}

func TestEdgeV0148LegacyRootDirectExcludedFromBackgroundProbesViewsAndRates(t *testing.T) {
	s, admin, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge+direct")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC()

	// 模拟升级前存量根路径 edge+direct 节点、候选与在线 Gate 状态
	n = n.Update().SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/"}).SaveX(ctx)
	c := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("14895001").SetAddr("104.16.195.1").SetLabel("RootGuardCand").SetState(edgecandidate.StateActive).SaveX(ctx)
	db.Gate.UpdateOneID(int(fg.id)).SetStatus(gate.StatusActive).SetLastSeenAt(now).SetConfigRevision(5).SetAppliedRevision(5).SetPublicHost("203.0.113.55").ExecX(ctx)
	gRow := db.Gate.GetX(ctx, int(fg.id))
	if _, err := s.ensureProbeCredential(ctx, n); err != nil {
		t.Fatal(err)
	}

	// 注入历史遗留直连失败结果、reach 失败缓存与 pending-node-probe 任务
	binding, err := s.probeFingerprint(ctx, n, gRow)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.storeNodeTest(ctx, n.ID, nodeTestResult{
		Status: "failed", Why: "legacy direct fail 203.0.113.55", At: now,
		External: "failed", Binding: binding, TCP: nodeprobe.Check{Status: "failed"}, UDP: nodeprobe.Check{Status: "unknown"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(ctx, reachKey(n.ID), jsonText(reachResult{Status: "failed", Why: "legacy timeout", At: now, Binding: binding}), time.Hour); err != nil {
		t.Fatal(err)
	}
	pendingPayload := jsonText(pendingNodeProbe{NodeID: n.ID, Actor: 1, Binding: binding, Deployed: true})
	if err := s.Store.KV.Set(ctx, pendingNodeProbePrefix+itoa(n.ID), pendingPayload, 0); err != nil {
		t.Fatal(err)
	}

	// 1. nodeView 与 object_state 对有效无直连路由节点统一走 edge 视图，绝不露出旧直连失败结论
	view := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID), nil, 200)
	if view["edge_direct_warning"] != "edge_direct_root_path_skipped" {
		t.Fatalf("expected edge_direct_root_path_skipped warning, got %v", view["edge_direct_warning"])
	}
	if view["probe_path"] != "edge" || view["test"] != nil || view["probe_why"] != "" {
		t.Fatalf("expected edge-only nodeView without stale direct test/probe_why, got probe_path=%v test=%v probe_why=%v", view["probe_path"], view["test"], view["probe_why"])
	}
	objState := view["object_state"].(map[string]any)
	if objState["status"] == "failed" {
		t.Fatalf("expected object_state not poisoned by stale direct failure, got %+v", objState)
	}
	if err := s.Store.KV.Del(ctx, reachKey(n.ID)); err != nil {
		t.Fatal(err)
	}

	// 2. checkReachability 后台批量探活直接识别 !nodeHasEffectiveDirectRoute，写入 unknown/跳过，不对外发起连接
	s.checkReachability(ctx, n.ID)
	reachAfter, okReach := s.loadReach(ctx, n.ID)
	if !okReach || reachAfter.Status != "unknown" || !strings.Contains(reachAfter.Why, "跳过") {
		t.Fatalf("expected checkReachability to skip root-direct node cleanly, ok=%v reach=%+v", okReach, reachAfter)
	}

	// 3. evaluatePathRates 与 rate_rank.planEntries 均不得将存量根路径节点视为可直连路径
	fastNode := db.Node.Create().SetGateID(int(fg.id)).SetExitID(n.ExitID).SetName("DirectPeer").
		SetKernel("xray").SetProtocol(n.Protocol).SetPort(2083).SetNetwork(n.Network).SetSecurity(n.Security).
		SetSettings(map[string]any{"ws_path": "/peer"}).SetEdgeMode("off").SaveX(ctx)
	for idx, targetNode := range []int{n.ID, fastNode.ID} {
		for _, period := range []time.Duration{3 * time.Hour, 15 * time.Hour} {
			for minute := range pathObservationSamples {
				db.RateSample.Create().SetUserID(1).SetNodeID(targetNode).
					SetAt(minuteOf(now.Add(-period - time.Minute*time.Duration(minute)))).
					SetBytes(int64(2+8*idx) * rateMinMinuteBytes).SetSeconds(30).ExecX(ctx)
			}
		}
	}
	if err := s.EvaluateObservations(ctx, now); err != nil {
		t.Fatal(err)
	}
	if cnt := db.Resource.Query().Where(resource.KindEQ(observationPendingKind), resource.KeyHasPrefix("")).CountX(ctx); cnt != 0 {
		rows := db.Resource.Query().Where(resource.KindEQ(observationPendingKind)).AllX(ctx)
		for _, row := range rows {
			if row.Data["resource"] == "node:"+itoa(n.ID) {
				t.Fatalf("legacy root edge+direct must not enter direct path rate observation: %+v", row.Data)
			}
		}
	}
	u := db.User.Create().SetEmail("v0148-root-plan@edge.test").SetPasswordHash("x").SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	planned, err := s.planEntries(ctx, u, []Entry{
		{Ref: "direct-entry", NodeID: n.ID, Host: gRow.PublicHost, Port: 2053, URI: "vless://uuid@" + gRow.PublicHost + ":2053"},
		{Ref: "edge-entry", NodeID: n.ID, Host: c.Addr, Port: 443, EdgeCandidateCode: c.Code, URI: "vless://uuid@" + c.Addr + ":443"},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(planned.Entries) != 1 || planned.Entries[0].EdgeCandidateCode != c.Code {
		t.Fatalf("planEntries must exclude empty-code direct entry on legacy root edge+direct, got %+v", planned.Entries)
	}

	// 4. resumePendingNodeProbes 必须自动销毁遗留 pending-node-probe，不触发直连实测
	s.resumePendingNodeProbes(ctx)
	if _, exists, err := s.Store.KV.Get(ctx, pendingNodeProbePrefix+itoa(n.ID)); err != nil || exists {
		t.Fatalf("resumePendingNodeProbes must clear pending direct probe for root-path edge+direct node, exists=%v err=%v", exists, err)
	}

	// 5. 编辑切换为纯 edge 模式时（即使存在残留 pending key 且未 skip_probe），也不得排队或残留直连补测任务
	if err := s.Store.KV.Set(ctx, pendingNodeProbePrefix+itoa(n.ID), pendingPayload, 0); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(n.ID), map[string]any{
		"edge_mode":  "edge",
		"settings":   map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/"},
		"skip_probe": false,
	}, 200)
	if _, exists, err := s.Store.KV.Get(ctx, pendingNodeProbePrefix+itoa(n.ID)); err != nil || exists {
		t.Fatalf("updating node to edge mode must clear pending direct probe instead of re-queueing, exists=%v err=%v", exists, err)
	}
}

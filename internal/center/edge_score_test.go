package center

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
	"github.com/shusfun/weir/internal/diagnostic"
	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
)

type testHoldCancelLocker struct {
	store.Locker
	onHoldSession func(name string, subCtx context.Context, cancel context.CancelFunc)
}

func (l *testHoldCancelLocker) HoldSession(ctx context.Context, name string, ttl time.Duration, fn func(context.Context) error) error {
	return l.Locker.HoldSession(ctx, name, ttl, func(inner context.Context) error {
		subCtx, cancel := context.WithCancel(inner)
		defer cancel()
		if l.onHoldSession != nil {
			l.onHoldSession(name, subCtx, cancel)
		}
		return fn(subCtx)
	})
}

type edgeTestSegment struct {
	start  netip.Addr
	end    netip.Addr
	region string
}

func buildEdgeScoreTestXDB(t *testing.T, segs []edgeTestSegment) string {
	t.Helper()
	var buf bytes.Buffer
	const headerLen = xdb.HeaderInfoLength
	const vIndexLen = xdb.VectorIndexRows * xdb.VectorIndexCols * xdb.VectorIndexSize
	dataStart := uint32(headerLen + vIndexLen)
	buf.Write(make([]byte, int(dataStart)))

	type regionPtr struct {
		offset uint32
		length uint16
	}
	ptrs := make([]regionPtr, len(segs))
	for i, seg := range segs {
		ptrs[i] = regionPtr{offset: uint32(buf.Len()), length: uint16(len(seg.region))}
		buf.WriteString(seg.region)
	}
	type vecEntry struct {
		sPtr uint32
		ePtr uint32
	}
	vec := make([]vecEntry, xdb.VectorIndexRows*xdb.VectorIndexCols)
	segStartPtr := uint32(buf.Len())
	segSize := uint32(xdb.IPv4.SegmentIndexSize)
	for i, seg := range segs {
		sb := seg.start.As4()
		eb := seg.end.As4()
		if sb[0] != eb[0] || sb[1] != eb[1] {
			t.Fatalf("segment %v-%v must share /16 prefix", seg.start, seg.end)
		}
		pos := uint32(buf.Len())
		buf.Write([]byte{sb[3], sb[2], sb[1], sb[0]})
		buf.Write([]byte{eb[3], eb[2], eb[1], eb[0]})
		var meta [6]byte
		binary.LittleEndian.PutUint16(meta[0:2], ptrs[i].length)
		binary.LittleEndian.PutUint32(meta[2:6], ptrs[i].offset)
		buf.Write(meta[:])
		vIdx := int(sb[0])*xdb.VectorIndexCols + int(sb[1])
		if vec[vIdx].sPtr == 0 {
			vec[vIdx].sPtr = pos
		}
		vec[vIdx].ePtr = pos
	}
	segEndPtr := uint32(buf.Len() - int(segSize))
	if len(segs) == 0 {
		segEndPtr = segStartPtr
	}
	raw := buf.Bytes()
	binary.LittleEndian.PutUint16(raw[0:2], xdb.Structure30)
	binary.LittleEndian.PutUint16(raw[2:4], uint16(xdb.VectorIndexPolicy))
	binary.LittleEndian.PutUint32(raw[4:8], 1700000000)
	binary.LittleEndian.PutUint32(raw[8:12], segStartPtr)
	binary.LittleEndian.PutUint32(raw[12:16], segEndPtr)
	binary.LittleEndian.PutUint16(raw[16:18], uint16(xdb.IPv4VersionNo))
	binary.LittleEndian.PutUint16(raw[18:20], 4)
	for i, v := range vec {
		if v.sPtr == 0 {
			continue
		}
		off := headerLen + i*xdb.VectorIndexSize
		binary.LittleEndian.PutUint32(raw[off:off+4], v.sPtr)
		binary.LittleEndian.PutUint32(raw[off+4:off+8], v.ePtr)
	}
	path := filepath.Join(t.TempDir(), "ip2region_v4.xdb")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func setupEdgeGateNodeFixture(t *testing.T, edgeMode string) (*Server, *testClient, *fakeGate, *ent.Node, *ent.EdgePool, *ent.Certificate) {
	t.Helper()
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	cert := s.Store.Ent.Certificate.Create().
		SetName("cf cert").
		SetDomain("origin.example.test").
		SetSource(certificate.SourceUpload).
		SetCertPem("CERT").
		SetKeyPem("KEY").
		SetSha256(strings.Repeat("a", 64)).
		SetNotAfter(time.Now().Add(24 * time.Hour)).
		SaveX(ctx)
	pool := s.Store.Ent.EdgePool.Create().SetName("评分入口池").SaveX(ctx)
	req := map[string]any{
		"gate_id":      int(fg.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2053,
		"skip_probe":   true,
		"edge_mode":    edgeMode,
		"edge_pool_id": pool.ID,
		"settings":     map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws"},
	}
	created := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", req, 200)
	n := s.Store.Ent.Node.GetX(ctx, int(created["id"].(float64)))
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	return s, admin, fg, n, pool, cert
}

func TestEdgeScoreDistinctUserRollupAndBetaNil(t *testing.T) {
	s, admin, _, n1, pool, cert := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)
	fg2 := pairFakeGate(t, admin)
	if code, _ := fg2.sendHeartbeat(contracts.Heartbeat{Version: "test", Arch: "amd64", ListeningPorts: []contracts.ListeningPort{}}); code != 200 {
		t.Fatalf("fg2 heartbeat = %d", code)
	}
	db.Gate.UpdateOneID(int(fg2.id)).SetKernelsRunning(map[string]string{"xray": "26.3.27"}).ExecX(ctx)
	n2 := db.Node.Create().SetGateID(int(fg2.id)).SetExitID(db.Exit.Query().Where(entexit.GateIDEQ(int(fg2.id)), entexit.TagEQ("direct")).OnlyX(ctx).ID).
		SetName("N2").SetKernel("xray").SetProtocol("vless").SetPort(2083).SetNetwork("ws").SetSecurity("tls").SetCertID(cert.ID).
		SetEdgeMode("edge").SetEdgePoolID(pool.ID).SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws"}).SaveX(ctx)
	n3 := db.Node.Create().SetGateID(n1.GateID).SetExitID(n1.ExitID).
		SetName("N3").SetKernel("xray").SetProtocol("vless").SetPort(2087).SetNetwork("ws").SetSecurity("tls").SetCertID(cert.ID).
		SetEdgeMode("edge").SetEdgePoolID(pool.ID).SetSettings(map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws"}).SaveX(ctx)

	c1 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("11110001").SetAddr("104.16.10.1").SetLabel("C1").SetState(edgecandidate.StateActive).SaveX(ctx)
	c2 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("11110002").SetAddr("104.16.10.2").SetLabel("C2").SetState(edgecandidate.StateActive).SaveX(ctx)

	u1 := db.User.Create().SetEmail("u1@edge.test").SetPasswordHash("x").SaveX(ctx)
	u2 := db.User.Create().SetEmail("u2@edge.test").SetPasswordHash("x").SaveX(ctx)
	u3 := db.User.Create().SetEmail("u3@edge.test").SetPasswordHash("x").SaveX(ctx)
	u4 := db.User.Create().SetEmail("u4@edge.test").SetPasswordHash("x").SaveX(ctx)

	// 1. 同一用户跨 3 个不同小时 + 3 个 Gate/节点 上报 c1，在每节点及全局均只有 distinct_users=1 < 3
	// 严格拒绝跨时段/跨 Gate 累加为 3 人；触发强制上卷 cn:ct:gd -> cn:ct -> cn -> global，且因 global 不足 3 人严返 reachability=nil
	const leafBucket = "cn:ct:guangdong"
	for i, nid := range []int{n1.ID, n2.ID, n3.ID} {
		h := now.Add(-time.Duration(i) * time.Hour)
		db.EdgeBucketUser.Create().SetNodeID(nid).SetCandidateCode(c1.Code).SetBucketID(leafBucket).SetHourAt(h).SetUserID(u1.ID).SetOffered(true).SetHit(true).ExecX(ctx)
		db.EdgeObsRollup.Create().SetNodeID(nid).SetCandidateCode(c1.Code).SetBucketID(leafBucket).SetColo("HKG").SetHourAt(h).SetHcHits(10).SetTrafficConns(10).SetBytesDown(512000).SetDurationMs(1000).SetErrCount(0).ExecX(ctx)
	}

	// 2. c2 在 n1 只有 EdgeObsRollup 没有 EdgeBucketUser (active_client_hours == 0)，必须严返 nil（不得凭 Beta 先验臆造）
	db.EdgeObsRollup.Create().SetNodeID(n1.ID).SetCandidateCode(c2.Code).SetBucketID(leafBucket).SetColo("SJC").SetHourAt(now).SetHcHits(5).SetTrafficConns(5).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}

	c1Leaf := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n1.ID), edgescore.CandidateCodeEQ(c1.Code), edgescore.BucketIDEQ(leafBucket)).OnlyX(ctx)
	if c1Leaf.DistinctUsers != 1 || c1Leaf.SourceBucketID != netbucket.BucketGlobal || c1Leaf.Reachability != nil || c1Leaf.CompositeScore != nil {
		t.Fatalf("expected 1 distinct user rolled up to global with nil reachability, got %+v", c1Leaf)
	}
	c2Global := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n1.ID), edgescore.CandidateCodeEQ(c2.Code), edgescore.BucketIDEQ(netbucket.BucketGlobal)).OnlyX(ctx)
	if c2Global.ActiveClientHours != 0 || c2Global.Reachability != nil || c2Global.CompositeScore != nil {
		t.Fatalf("expected active==0 to strictly return nil reachability, got %+v", c2Global)
	}

	// 3. 在 n1/c1 补齐 u2, u3 到 leafBucket (共 3 active / 3 hit)，另在 cn 写入第 4 名用户 u4 (offered=true, hit=false)
	// 验证 global active=4, hit=3 -> parent=0.75；leafBucket Beta(alpha=4) = (3 + 4*0.75) / (3 + 4) = 6/7
	db.EdgeBucketUser.Create().SetNodeID(n1.ID).SetCandidateCode(c1.Code).SetBucketID(leafBucket).SetHourAt(now).SetUserID(u2.ID).SetOffered(true).SetHit(true).ExecX(ctx)
	db.EdgeBucketUser.Create().SetNodeID(n1.ID).SetCandidateCode(c1.Code).SetBucketID(leafBucket).SetHourAt(now).SetUserID(u3.ID).SetOffered(true).SetHit(true).ExecX(ctx)
	db.EdgeBucketUser.Create().SetNodeID(n1.ID).SetCandidateCode(c1.Code).SetBucketID("cn").SetHourAt(now).SetUserID(u4.ID).SetOffered(true).SetHit(false).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	c1Global := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n1.ID), edgescore.CandidateCodeEQ(c1.Code), edgescore.BucketIDEQ(netbucket.BucketGlobal)).OnlyX(ctx)
	if c1Global.DistinctUsers != 4 || c1Global.ActiveClientHours != 4 || c1Global.HitClientHours != 3 ||
		c1Global.Reachability == nil || math.Abs(*c1Global.Reachability-0.75) > 1e-9 {
		t.Fatalf("unexpected global score: %+v", c1Global)
	}
	c1LeafAfter := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n1.ID), edgescore.CandidateCodeEQ(c1.Code), edgescore.BucketIDEQ(leafBucket)).OnlyX(ctx)
	wantISP := (3.0 + 4.0*0.75) / (3.0 + 4.0)
	wantLeafBeta := (3.0 + 4.0*wantISP) / (3.0 + 4.0)
	if c1LeafAfter.DistinctUsers != 3 || c1LeafAfter.SourceBucketID != leafBucket ||
		c1LeafAfter.Reachability == nil || math.Abs(*c1LeafAfter.Reachability-wantLeafBeta) > 1e-9 || c1LeafAfter.CompositeScore == nil {
		t.Fatalf("unexpected leaf Beta score: got=%+v wantReach=%v", c1LeafAfter, wantLeafBeta)
	}
	// 同池的 cn:ct (3人命中，直接父桶 cn=0.75) 应严格等于 Beta(hit=3, active=3, parent=0.75)=6/7
	c1ISP := db.EdgeScore.Query().Where(edgescore.NodeIDEQ(n1.ID), edgescore.CandidateCodeEQ(c1.Code), edgescore.BucketIDEQ("cn:ct")).OnlyX(ctx)
	if c1ISP.DistinctUsers != 3 || c1ISP.Reachability == nil || math.Abs(*c1ISP.Reachability-wantISP) > 1e-9 {
		t.Fatalf("unexpected isp Beta score: got=%+v want=%v", c1ISP, wantISP)
	}
}

func TestEdgeObsIngestValidationIdempotencyHoldCancelAndRetention(t *testing.T) {
	s, admin, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	cand := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("22220001").SetAddr("104.16.20.1").SetLabel("E1").SetState(edgecandidate.StateActive).SaveX(ctx)
	u := db.User.Create().SetEmail("obs@edge.test").SetPasswordHash("x").SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := db.Link.Create().SetUserID(u.ID).SetName("主线").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	l = db.Link.Query().Where(link.IDEQ(l.ID)).OnlyX(ctx)
	tag := *l.EdgeLinkTag

	now := time.Now().UTC().Truncate(time.Hour)
	// 1. 未知与空 edge_link_tag 必须严拒并保证 0 数据库写入
	for _, tc := range []struct {
		tag      string
		wantCode string
	}{
		{"", "invalid_edge_obs_batch"},
		{"deadbeefdeadbeefdeadbeefdeadbeef", "unknown_edge_link_tag"},
	} {
		badBatch := contracts.EdgeObsBatch{
			GateID: int64(fg.id),
			SentAt: time.Now().UTC(),
			Reports: []contracts.EdgeObsBucketReport{{
				NodeID: int64(n.ID), CandidateCode: cand.Code, BucketID: "cn:ct:guangdong", Colo: "HKG", HourAt: now,
				LinkTagsSeen: []string{tc.tag}, HCHits: 2, TrafficConns: 1,
			}},
		}
		code, body := fg.call("POST", "/api/v1/agent/edge-obs", badBatch)
		if code != 400 || !strings.Contains(string(body), tc.wantCode) {
			t.Fatalf("bad tag %q returned %d %s, want 400 %s", tc.tag, code, body, tc.wantCode)
		}
		if db.EdgeObsRollup.Query().CountX(ctx) != 0 || db.EdgeBucketUser.Query().CountX(ctx) != 0 {
			t.Fatalf("unknown tag mutated database")
		}
	}

	// 2. scout 角色无权上报 edge-obs
	inv := mustJSON(t, admin, "POST", "/api/v1/admin/gates/invite", map[string]any{"name": "Scout-Obs", "role": "scout"}, 201)
	scout := pairWithToken(t, admin, inv["token"].(string))
	scoutCode, scoutBody := scout.call("POST", "/api/v1/agent/edge-obs", contracts.EdgeObsBatch{
		GateID: scout.id, SentAt: time.Now().UTC(),
		Reports: []contracts.EdgeObsBucketReport{{NodeID: int64(n.ID), CandidateCode: cand.Code, BucketID: "global", HourAt: now}},
	})
	if scoutCode != 403 || !strings.Contains(string(scoutBody), "scout_cannot_report_edge_obs") {
		t.Fatalf("scout edge-obs = %d %s, want 403 scout_cannot_report_edge_obs", scoutCode, scoutBody)
	}

	// 3. 预设 offered=true；合法 tag 上报写 EdgeObsRollup + 保留 offered=true 设 hit=true + 更新 Link.last_bucket_id
	db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct:guangdong").SetHourAt(now).SetUserID(u.ID).SetOffered(true).SetHit(false).ExecX(ctx)
	goodBatch := contracts.EdgeObsBatch{
		GateID: int64(fg.id),
		SentAt: time.Now().UTC(),
		Reports: []contracts.EdgeObsBucketReport{{
			NodeID: int64(n.ID), CandidateCode: cand.Code, BucketID: "cn:ct:guangdong", Colo: "hkg", HourAt: now,
			LinkTagsSeen: []string{tag}, HCHits: 5, TrafficConns: 3, BytesDown: 2 << 20, DurationMS: 2000, ErrCount: 1,
		}},
	}
	okCode, okBody := fg.call("POST", "/api/v1/agent/edge-obs", goodBatch)
	if okCode != 200 {
		t.Fatalf("valid edge-obs = %d %s", okCode, okBody)
	}
	ro := db.EdgeObsRollup.Query().OnlyX(ctx)
	if ro.Colo != "HKG" || ro.BytesDown != 2<<20 || ro.TrafficConns != 3 {
		t.Fatalf("unexpected rollup: %+v", ro)
	}
	bu := db.EdgeBucketUser.Query().OnlyX(ctx)
	if !bu.Offered || !bu.Hit {
		t.Fatalf("expected offered=true preserved and hit=true set, got %+v", bu)
	}
	gotLink := db.Link.GetX(ctx, l.ID)
	if gotLink.LastBucketID != "cn:ct:guangdong" {
		t.Fatalf("Link.LastBucketID = %q, want cn:ct:guangdong", gotLink.LastBucketID)
	}

	// 4. 90 天清理（DailyDays）：插入 91 天前（应删除）和 15 天 / 1 天前（应保留）的样本
	staleHour := now.Add(-91 * 24 * time.Hour)
	withinPolicyHour := now.Add(-15 * 24 * time.Hour)
	freshHour := now.Add(-24 * time.Hour)
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct").SetColo("LAX").SetHourAt(staleHour).SetHcHits(1).ExecX(ctx)
	db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct").SetHourAt(staleHour).SetUserID(u.ID).SetOffered(true).SetHit(true).ExecX(ctx)
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct").SetColo("LAX").SetHourAt(withinPolicyHour).SetHcHits(1).ExecX(ctx)
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct").SetColo("LAX").SetHourAt(freshHour).SetHcHits(1).ExecX(ctx)
	db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cand.Code).SetBucketID("cn:ct").SetHourAt(freshHour).SetUserID(u.ID).SetOffered(true).SetHit(true).ExecX(ctx)

	// 5. 验证 HoldSession subCtx 在事务 Commit 前被取消时严禁提交，取消前零提交
	origLock := s.Store.Lock
	var cancelSub atomic.Pointer[context.CancelFunc]
	var armed atomic.Bool
	s.Store.Lock = &testHoldCancelLocker{
		Locker: origLock,
		onHoldSession: func(name string, _ context.Context, cancel context.CancelFunc) {
			if name == edgeScoreLockName && armed.Load() {
				cancelSub.Store(&cancel)
			}
		},
	}
	db.EdgeScore.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(mctx context.Context, m ent.Mutation) (ent.Value, error) {
			v, err := next.Mutate(mctx, m)
			if err == nil && armed.Load() {
				if fn := cancelSub.Load(); fn != nil {
					(*fn)()
				}
			}
			return v, err
		})
	})

	armed.Store(true)
	if err := s.MaterializeEdgeScores(ctx, now); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled when HoldSession subCtx cancelled before commit, got %v", err)
	}
	if db.EdgeScore.Query().CountX(ctx) != 0 {
		t.Fatalf("cancelled HoldSession committed partial EdgeScore rows")
	}
	// 事务回滚后，连 15 天清理也不应越界提交
	if db.EdgeObsRollup.Query().Where(edgeobsrollup.HourAtEQ(staleHour)).CountX(ctx) != 1 {
		t.Fatalf("cancelled HoldSession mutated rollup retention")
	}

	// 恢复正常提交并验证 90 天清理完成，15 天与 1 天前记录均保留
	armed.Store(false)
	s.Store.Lock = origLock
	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	if db.EdgeObsRollup.Query().Where(edgeobsrollup.HourAtEQ(staleHour)).CountX(ctx) != 0 ||
		db.EdgeBucketUser.Query().Where(edgebucketuser.HourAtEQ(staleHour)).CountX(ctx) != 0 {
		t.Fatalf("daily_days retention failed to prune stale rollup/bucket_user")
	}
	if db.EdgeObsRollup.Query().Where(edgeobsrollup.HourAtEQ(withinPolicyHour)).CountX(ctx) != 1 ||
		db.EdgeObsRollup.Query().Where(edgeobsrollup.HourAtEQ(freshHour)).CountX(ctx) != 1 ||
		db.EdgeBucketUser.Query().Where(edgebucketuser.HourAtEQ(freshHour)).CountX(ctx) != 1 {
		t.Fatalf("daily_days retention erroneously pruned fresh records")
	}
}

func TestEdgePrivacyCascadeDiagnosticsAndFiveLinkHooks(t *testing.T) {
	s, admin, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	c1 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("33330001").SetAddr("104.16.30.1").SetLabel("C1").SetState(edgecandidate.StateActive).SetPriority(1).SaveX(ctx)
	c2 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("33330002").SetAddr("104.16.30.2").SetLabel("C2").SetState(edgecandidate.StateActive).SetPriority(2).SaveX(ctx)
	c3 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("33330003").SetAddr("104.16.30.3").SetLabel("C3").SetState(edgecandidate.StateActive).SetPriority(3).SaveX(ctx)
	_ = c3

	// 1. 验证 5 处 Link 创建/轮换入口：全部由 Ent hook 自动写 32-hex edge_link_tag，非 Token 修改不轮换 Token/tag
	// (1) 安装默认管理员 Link (server.go)
	adminLink := db.Link.Query().Where(link.UserIDEQ(1)).OnlyX(ctx)
	if adminLink.EdgeLinkTag == nil || len(*adminLink.EdgeLinkTag) != 32 {
		t.Fatalf("install default link missing 32-hex edge_link_tag: %v", adminLink.EdgeLinkTag)
	}
	// (2) POST /admin/users 默认 Link (users.go)
	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "hookuser@edge.test", "password": "Passw0rd123", "all_nodes": true, "unlimited": true}, 200)
	uid := int(uRes["id"].(float64))
	userLink := db.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(ctx)
	if userLink.EdgeLinkTag == nil || len(*userLink.EdgeLinkTag) != 32 {
		t.Fatalf("admin create user link missing 32-hex edge_link_tag: %v", userLink.EdgeLinkTag)
	}
	// 非 Token 修改（改名字）保持原 Token 与 edge_link_tag；显式 rotate (3) 同时更新两者
	origTok, origTag := userLink.Token, *userLink.EdgeLinkTag
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid)+"/links/"+itoa(userLink.ID), map[string]any{"name": "新名称", "all_nodes": true}, 200)
	afterRename := db.Link.GetX(ctx, userLink.ID)
	if afterRename.Token != origTok || afterRename.EdgeLinkTag == nil || *afterRename.EdgeLinkTag != origTag {
		t.Fatalf("non-token update altered token/tag: tok=%q tag=%v", afterRename.Token, afterRename.EdgeLinkTag)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(uid)+"/links/"+itoa(userLink.ID)+"/rotate", nil, 200)
	afterRotate := db.Link.GetX(ctx, userLink.ID)
	if afterRotate.Token == origTok || afterRotate.EdgeLinkTag == nil || len(*afterRotate.EdgeLinkTag) != 32 || *afterRotate.EdgeLinkTag == origTag {
		t.Fatalf("rotate link did not update token and 32-hex tag: old=(%q,%q) new=(%q,%v)", origTok, origTag, afterRotate.Token, afterRotate.EdgeLinkTag)
	}
	// 冲突的 edge_link_tag 报错但绝不轮换已有 Token
	if err := db.Link.UpdateOneID(userLink.ID).SetEdgeLinkTag(*adminLink.EdgeLinkTag).Exec(ctx); err == nil {
		t.Fatal("duplicate edge_link_tag accepted")
	}
	if db.Link.GetX(ctx, userLink.ID).Token != afterRotate.Token {
		t.Fatal("duplicate edge_link_tag error rotated Link.Token")
	}
	// (4) catalog_links 建链
	linkName := "第二条"
	savedLink, err := s.saveLink(ctx, uid, 0, linkRequest{Name: &linkName, AllNodes: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	savedLink = db.Link.GetX(ctx, savedLink.ID)
	if savedLink.EdgeLinkTag == nil || len(*savedLink.EdgeLinkTag) != 32 || *savedLink.EdgeLinkTag == *afterRotate.EdgeLinkTag {
		t.Fatalf("catalog link missing distinct 32-hex edge_link_tag: %v", savedLink.EdgeLinkTag)
	}
	// (5) mail.go /auth/register 创建用户默认 Link
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/security", map[string]any{"registration_enabled": true}, 200)
	anon := &testClient{t: t, router: s.Router()}
	mustJSON(t, anon, "POST", "/api/v1/auth/register", map[string]any{"email": "reg@example.test", "password": "Passw0rd"}, 201)
	regUser := db.User.Query().Where(user.EmailEQ("reg@example.test")).OnlyX(ctx)
	regLink := db.Link.Query().Where(link.UserIDEQ(regUser.ID)).OnlyX(ctx)
	if regLink.EdgeLinkTag == nil || len(*regLink.EdgeLinkTag) != 32 {
		t.Fatalf("self-registered link missing 32-hex edge_link_tag: %v", regLink.EdgeLinkTag)
	}

	// 2. 注入内存 VIndexCache：验证冷启动订阅仅在内存查请求 IP 分桶（选出该桶最高分候选），DB/Link/日志不落盘 IP
	xdbPath := buildEdgeScoreTestXDB(t, []edgeTestSegment{{
		start:  netip.MustParseAddr("113.108.0.1"),
		end:    netip.MustParseAddr("113.108.255.254"),
		region: "中国|广东省|深圳市|电信|CN",
	}})
	cache, err := netbucket.Open(xdbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		setNetbucketCacheForTest(s, nil)
		_ = cache.Close()
	})
	setNetbucketCacheForTest(s, cache)

	// 调整 pool TopK=1：global 下 c1 胜出，cn:ct:guangdong 下 c2 胜出，用于证实查到内存桶
	db.EdgePool.UpdateOneID(pool.ID).SetTopK(1).SetExploreRatioPct(0).ExecX(ctx)
	high, low := 0.99, 0.40
	now := time.Now().UTC().Truncate(time.Hour)
	for _, sc := range []struct {
		code, bucket string
		score        float64
	}{
		{c1.Code, netbucket.BucketGlobal, high},
		{c2.Code, netbucket.BucketGlobal, low},
		{c1.Code, "cn:ct:guangdong", low},
		{c2.Code, "cn:ct:guangdong", high},
	} {
		db.EdgeScore.Create().SetNodeID(n.ID).SetCandidateCode(sc.code).SetBucketID(sc.bucket).SetSourceBucketID(sc.bucket).
			SetDistinctUsers(5).SetKAnonReady(true).SetActiveClientHours(5).SetHitClientHours(4).SetReachability(sc.score).SetCompositeScore(sc.score).SetComputedAt(now).ExecX(ctx)
	}
	if err := s.SyncUser(ctx, uid); err != nil {
		t.Fatal(err)
	}
	subReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+afterRotate.Token+"?target=base64", nil)
	subReq.TLS = &tls.ConnectionState{}
	subReq.RemoteAddr = "113.108.1.2:43210"
	subRec := httptest.NewRecorder()
	s.Router().ServeHTTP(subRec, subReq)
	if subRec.Code != 200 {
		t.Fatalf("cold-start sub pull = %d %s", subRec.Code, subRec.Body.String())
	}
	rawSub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(subRec.Body.String()))
	if err != nil || !strings.Contains(string(rawSub), c2.Addr) || strings.Contains(string(rawSub), c1.Addr) {
		t.Fatalf("expected memory netbucket to pick cn:ct:guangdong top candidate %s (%s), got %q (%v)", c2.Code, c2.Addr, string(rawSub), err)
	}
	if db.Link.GetX(ctx, afterRotate.ID).LastBucketID != "" {
		t.Fatalf("subscription pull leaked IP-derived bucket into Link.LastBucketID")
	}

	// 3. 验证 scores API 与 diagnostics.go 零泄漏（不含 EdgeBucketUser 原始行、client IP、edge_link_tag）
	db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(c1.Code).SetBucketID("cn:ct:guangdong").SetHourAt(now).SetUserID(uid).SetOffered(true).SetHit(true).ExecX(ctx)
	scoresRes := mustJSON(t, admin, "GET", "/api/v1/admin/edge-pools/"+itoa(pool.ID)+"/scores", nil, 200)
	scoresText := jsonText(scoresRes)
	for _, secret := range []string{*afterRotate.EdgeLinkTag, *savedLink.EdgeLinkTag, *adminLink.EdgeLinkTag, "113.108.1.2", `"offered"`} {
		if strings.Contains(scoresText, secret) {
			t.Fatalf("scores endpoint leaked %q: %s", secret, scoresText)
		}
	}
	diagRes := mustJSON(t, admin, "POST", "/api/v1/admin/workers/diagnostics/preview", map[string]any{
		"items": []diagnostic.Selection{
			{Kind: "gate", ID: itoa(int(fg.id))},
			{Kind: "center", ID: "current"},
			{Kind: "profile", ID: "current"},
		},
	}, 200)
	diagText := jsonText(diagRes)
	for _, secret := range []string{*afterRotate.EdgeLinkTag, *savedLink.EdgeLinkTag, *adminLink.EdgeLinkTag, *regLink.EdgeLinkTag, "113.108.1.2", "edge_bucket_user"} {
		if strings.Contains(diagText, secret) {
			t.Fatalf("diagnostic bundle leaked %q", secret)
		}
	}

	// 4. 验证 deleteUser 同事务级联清除 EdgeBucketUser
	if db.EdgeBucketUser.Query().Where(edgebucketuser.UserIDEQ(uid)).CountX(ctx) == 0 {
		t.Fatal("expected EdgeBucketUser rows for user before delete")
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/users/"+itoa(uid), nil, 204)
	if cnt := db.EdgeBucketUser.Query().Where(edgebucketuser.UserIDEQ(uid)).CountX(ctx); cnt != 0 {
		t.Fatalf("deleteUser did not cascade EdgeBucketUser deletion, remaining=%d", cnt)
	}
}

func TestEdgeAutoTransitionGuardAndPostCommitSync(t *testing.T) {
	s, _, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC().Truncate(time.Hour)

	cActive := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("44440001").SetAddr("104.16.40.1").SetLabel("Active").SetState(edgecandidate.StateActive).SaveX(ctx)
	cShadow := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("44440002").SetAddr("104.16.40.2").SetLabel("Shadow").SetState(edgecandidate.StateShadow).SaveX(ctx)
	u1 := db.User.Create().SetEmail("t1@edge.test").SetPasswordHash("x").SaveX(ctx)
	u2 := db.User.Create().SetEmail("t2@edge.test").SetPasswordHash("x").SaveX(ctx)
	u3 := db.User.Create().SetEmail("t3@edge.test").SetPasswordHash("x").SaveX(ctx)

	// 1. edge 模式仅剩最后 1 条 active 候选：即使 cActive 达隔离阈值 (3人 x 3h, 0%命中/高错) 也严禁自动隔离
	for _, uid := range []int{u1.ID, u2.ID, u3.ID} {
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cActive.Code).SetBucketID("global").SetHourAt(now).SetUserID(uid).SetOffered(true).SetHit(false).ExecX(ctx)
	}
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cActive.Code).SetBucketID("global").SetColo("HKG").SetHourAt(now).SetTrafficConns(10).SetErrCount(9).ExecX(ctx)

	revBefore := db.EdgePool.GetX(ctx, pool.ID).Revision
	gateRevBefore := db.Gate.GetX(ctx, int(fg.id)).ConfigRevision
	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	if st := db.EdgeCandidate.GetX(ctx, cActive.ID).State; st != edgecandidate.StateActive {
		t.Fatalf("last active candidate on edge-only node was erroneously quarantined: %s", st)
	}
	if db.EdgePool.GetX(ctx, pool.ID).Revision != revBefore || db.Gate.GetX(ctx, int(fg.id)).ConfigRevision != gateRevBefore {
		t.Fatalf("blocked quarantine should not bump revisions")
	}

	// 2. 让 cShadow 满足自动晋升条件（3 独立用户 * 3 active 小时, 100% 命中, 0 错误）-> shadow -> active 并递增 Revision & bumpGate
	// 晋升完成后池已有 2 个 active，因此同轮随后会安全把 cActive 隔离 (active -> quarantined, quarantine_count=1)！
	for i, u := range []*ent.User{u1, u2, u3} {
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cShadow.Code).SetBucketID("global").SetHourAt(now.Add(-time.Duration(i) * time.Hour)).SetUserID(u.ID).SetOffered(true).SetHit(true).ExecX(ctx)
	}
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cShadow.Code).SetBucketID("global").SetColo("HKG").SetHourAt(now).SetTrafficConns(20).SetErrCount(0).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	gotShadow := db.EdgeCandidate.GetX(ctx, cShadow.ID)
	gotActive := db.EdgeCandidate.GetX(ctx, cActive.ID)
	if gotShadow.State != edgecandidate.StateActive || gotActive.State != edgecandidate.StateQuarantined || gotActive.QuarantineCount != 1 {
		t.Fatalf("expected auto promote+quarantine transition, got shadow=%s active=%s(%d)", gotShadow.State, gotActive.State, gotActive.QuarantineCount)
	}
	if db.EdgePool.GetX(ctx, pool.ID).Revision <= revBefore || db.Gate.GetX(ctx, int(fg.id)).ConfigRevision <= gateRevBefore {
		t.Fatalf("auto candidate transitions must bump EdgePool.Revision and Gate.ConfigRevision")
	}

	// 3. 把节点切为 edge+direct 后，即使仅剩最后 1 条 active（gotShadow）且指标恶化也允许自动隔离（direct 兜底）
	n.Update().SetEdgeMode("edge+direct").ExecX(ctx)
	db.EdgeBucketUser.Delete().Where(edgebucketuser.CandidateCodeEQ(cShadow.Code)).ExecX(ctx)
	for _, u := range []*ent.User{u1, u2, u3} {
		db.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode(cShadow.Code).SetBucketID("global").SetHourAt(now).SetUserID(u.ID).SetOffered(true).SetHit(false).ExecX(ctx)
	}
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cShadow.Code).SetBucketID("global").SetColo("HKG").SetHourAt(now.Add(-time.Hour)).SetTrafficConns(10).SetErrCount(8).ExecX(ctx)
	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	if st := db.EdgeCandidate.GetX(ctx, cShadow.ID).State; st != edgecandidate.StateQuarantined {
		t.Fatalf("expected edge+direct node to allow auto quarantine of sole active candidate, got %s", st)
	}
}

func TestEdgeSubscriptionBucketTopKExploreAndMihomoShadow(t *testing.T) {
	s, _, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	// TopK=2, ExploreRatioPct=50 (在 4 条 active 中选 Top-2 + 1 探索位 = 3 条 active + 1 条 shadow for mihomo)
	db.EdgePool.UpdateOneID(pool.ID).SetTopK(2).SetExploreRatioPct(50).ExecX(ctx)
	a1 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("55550001").SetAddr("104.16.50.1").SetLabel("A1").SetState(edgecandidate.StateActive).SetPriority(1).SaveX(ctx)
	a2 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("55550002").SetAddr("104.16.50.2").SetLabel("A2").SetState(edgecandidate.StateActive).SetPriority(2).SaveX(ctx)
	a3 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("55550003").SetAddr("104.16.50.3").SetLabel("A3").SetState(edgecandidate.StateActive).SetPriority(3).SaveX(ctx)
	a4 := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("55550004").SetAddr("104.16.50.4").SetLabel("A4").SetState(edgecandidate.StateActive).SetPriority(4).SaveX(ctx)
	sh := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("55550005").SetAddr("104.16.50.5").SetLabel("SH").SetState(edgecandidate.StateShadow).SetPriority(5).SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Hour)
	for _, sc := range []struct {
		code  string
		score float64
	}{{a1.Code, 0.95}, {a2.Code, 0.90}, {a3.Code, 0.60}, {a4.Code, 0.50}} {
		db.EdgeScore.Create().SetNodeID(n.ID).SetCandidateCode(sc.code).SetBucketID("cn:ct:guangdong").SetSourceBucketID("cn:ct:guangdong").
			SetDistinctUsers(5).SetKAnonReady(true).SetActiveClientHours(5).SetHitClientHours(4).SetReachability(sc.score).SetCompositeScore(sc.score).SetComputedAt(now).ExecX(ctx)
	}

	u := db.User.Create().SetEmail("sub@edge.test").SetPasswordHash("x").SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := db.Link.Create().SetUserID(u.ID).SetName("主订阅").SetToken(randomHex(16)).SetAllNodes(true).SetLastBucketID("cn:ct:guangdong").SaveX(ctx)
	l = db.Link.Query().Where(link.IDEQ(l.ID)).OnlyX(ctx)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}

	// 1. 拉取 mihomo/clash：彻底移除 Weir · 候选探测 隐藏组与内联 shadow proxies，所有入选条目走 proxy-providers 且 CF 组使用 600s + lazy:true
	clashReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+l.Token+"?target=mihomo", nil)
	clashReq.TLS = &tls.ConnectionState{}
	clashRec := httptest.NewRecorder()
	s.Router().ServeHTTP(clashRec, clashReq)
	if clashRec.Code != 200 {
		t.Fatalf("mihomo sub = %d %s", clashRec.Code, clashRec.Body.String())
	}
	var doc struct {
		Proxies        []map[string]any          `yaml:"proxies"`
		ProxyGroups    []map[string]any          `yaml:"proxy-groups"`
		ProxyProviders map[string]map[string]any `yaml:"proxy-providers"`
	}
	if err := yaml.Unmarshal(clashRec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Proxies) != 0 || len(doc.ProxyProviders) == 0 {
		t.Fatalf("expected no inline proxies and non-empty proxy-providers in mihomo, got proxies=%+v providers=%+v", doc.Proxies, doc.ProxyProviders)
	}
	var autoGroup map[string]any
	for _, pg := range doc.ProxyGroups {
		if pg["name"] == "Weir · 候选探测" {
			t.Fatalf("hidden probe group Weir · 候选探测 must be removed: %+v", pg)
		}
		if pg["name"] == "自动选择" {
			autoGroup = pg
		}
	}
	if autoGroup == nil || autoGroup["type"] != "url-test" || autoGroup["interval"] != contracts.DefaultEdgeGroupIntervalSeconds || autoGroup["lazy"] != true {
		t.Fatalf("expected 自动选择 CF group 600s+lazy:true, got %+v", autoGroup)
	}
	pAutoHC, _ := doc.ProxyProviders["p-auto"]["health-check"].(map[string]any)
	if pAutoHC["interval"] != contracts.DefaultEdgeGroupIntervalSeconds || pAutoHC["lazy"] != true {
		t.Fatalf("expected p-auto health-check 600s+lazy:true, got %+v", pAutoHC)
	}
	if offeredCount := db.EdgeBucketUser.Query().Where(edgebucketuser.UserIDEQ(u.ID), edgebucketuser.OfferedEQ(true)).CountX(ctx); offeredCount != 3 {
		t.Fatalf("expected 3 offered EdgeBucketUser rows (Top-2 + 1 explore), got %d", offeredCount)
	}

	// 验证 provider 列表包含 Top-2 + 1 探索位（前 2 严格为 a1/a2，第 3 位为探索位），携带不透明 /s/<12-hex>/<tag> 且含 fp=chrome / User-Agent
	edgeSalt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil || edgeSalt == "" {
		t.Fatalf("EnsureEdgeRouteSalt failed: %v", err)
	}
	addrToCode := map[string]string{
		a1.Addr: a1.Code,
		a2.Addr: a2.Code,
		a3.Addr: a3.Code,
		a4.Addr: a4.Code,
		sh.Addr: sh.Code,
	}
	provReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+l.Token+"/provider/auto", nil)
	provReq.TLS = &tls.ConnectionState{}
	provRec := httptest.NewRecorder()
	s.Router().ServeHTTP(provRec, provReq)
	if provRec.Code != 200 {
		t.Fatalf("mihomo provider = %d %s", provRec.Code, provRec.Body.String())
	}
	var provDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(provRec.Body.Bytes(), &provDoc); err != nil {
		t.Fatal(err)
	}
	if len(provDoc.Proxies) != 3 {
		t.Fatalf("expected 3 proxies (Top2+Explore) in provider, got %d (%+v)", len(provDoc.Proxies), provDoc.Proxies)
	}
	if provDoc.Proxies[0]["server"] != a1.Addr || provDoc.Proxies[1]["server"] != a2.Addr {
		t.Fatalf("Top-2 must strictly be [a1, a2], got [%v, %v]", provDoc.Proxies[0]["server"], provDoc.Proxies[1]["server"])
	}
	exploreSrv, _ := provDoc.Proxies[2]["server"].(string)
	if exploreSrv != a3.Addr && exploreSrv != a4.Addr && exploreSrv != sh.Addr {
		t.Fatalf("unexpected 3rd explore candidate %q", exploreSrv)
	}
	for _, p := range provDoc.Proxies {
		srv, _ := p["server"].(string)
		code := addrToCode[srv]
		wantPrefix, _ := contracts.EdgeCandidateRoutePrefix(edgeSalt, int64(n.ID), code, contracts.EdgeTransportWS)
		wsOpts, _ := p["ws-opts"].(map[string]any)
		wsHeaders, _ := wsOpts["headers"].(map[string]any)
		wsPath, _ := wsOpts["path"].(string)
		if !strings.HasPrefix(wsPath, "/s/") || strings.Contains(wsPath, "/w/") || wsPath != wantPrefix+"/"+*l.EdgeLinkTag {
			t.Fatalf("provider %s ws path = %q, want %q", srv, wsPath, wantPrefix+"/"+*l.EdgeLinkTag)
		}
		if p["client-fingerprint"] != "chrome" || strings.TrimSpace(fmt.Sprint(wsHeaders["User-Agent"])) == "" {
			t.Fatalf("provider %s missing fp=chrome or User-Agent: %+v", srv, p)
		}
	}

	// 2. sing-box 订阅不含隐藏探测组、urltest 使用 600s、包含 Top-2 与不透明路径 + uTLS + User-Agent
	sbReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+l.Token+"?target=sing-box", nil)
	sbReq.TLS = &tls.ConnectionState{}
	sbRec := httptest.NewRecorder()
	s.Router().ServeHTTP(sbRec, sbReq)
	if sbRec.Code != 200 || strings.Contains(sbRec.Body.String(), "Weir · 候选探测") || strings.Contains(sbRec.Body.String(), "/w/") {
		t.Fatalf("sing-box invalid output: code=%d body=%s", sbRec.Code, sbRec.Body.String())
	}
	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbRec.Body.Bytes(), &sbDoc); err != nil {
		t.Fatal(err)
	}
	var sbAutoInterval string
	for _, ob := range sbDoc.Outbounds {
		if ob["type"] == "urltest" && ob["tag"] == "自动选择" {
			sbAutoInterval, _ = ob["interval"].(string)
		}
	}
	if sbAutoInterval != "600s" || !strings.Contains(sbRec.Body.String(), a1.Addr) || !strings.Contains(sbRec.Body.String(), a2.Addr) || !strings.Contains(sbRec.Body.String(), `"fingerprint": "chrome"`) {
		t.Fatalf("sing-box CF edge assertions failed: interval=%q body=%s", sbAutoInterval, sbRec.Body.String())
	}

	// 3. min_users=1 + explore_ratio_pct=10 且仅留 a1/a2 + 高分 shadow 时：保底探索槽必带出 shadow 且绝不越权进入 Top-2
	db.EdgeCandidate.UpdateOneID(a3.ID).SetState(edgecandidate.StateRetired).ExecX(ctx)
	db.EdgeCandidate.UpdateOneID(a4.ID).SetState(edgecandidate.StateRetired).ExecX(ctx)
	db.EdgePool.UpdateOneID(pool.ID).SetTopK(3).SetExploreRatioPct(10).SetMinUsers(1).ExecX(ctx)
	db.EdgeScore.Create().SetNodeID(n.ID).SetCandidateCode(sh.Code).SetBucketID("cn:ct:guangdong").SetSourceBucketID("cn:ct:guangdong").
		SetDistinctUsers(1).SetActiveClientHours(2).SetHitClientHours(2).SetReachability(0.99).SetCompositeScore(0.99).SetComputedAt(now).ExecX(ctx)
	min1ProvReq := httptest.NewRequest("GET", "https://center.example.test/sub/"+l.Token+"/provider/auto", nil)
	min1ProvReq.TLS = &tls.ConnectionState{}
	min1ProvRec := httptest.NewRecorder()
	s.Router().ServeHTTP(min1ProvRec, min1ProvReq)
	if min1ProvRec.Code != 200 {
		t.Fatalf("min_users=1 provider = %d %s", min1ProvRec.Code, min1ProvRec.Body.String())
	}
	var min1Doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(min1ProvRec.Body.Bytes(), &min1Doc); err != nil {
		t.Fatal(err)
	}
	if len(min1Doc.Proxies) != 3 || min1Doc.Proxies[0]["server"] != a1.Addr || min1Doc.Proxies[1]["server"] != a2.Addr || min1Doc.Proxies[2]["server"] != sh.Addr {
		t.Fatalf("expected [a1, a2, sh] under min_users=1 explore guarantee, got %+v", min1Doc.Proxies)
	}
}

func TestGateEdgeFrontScoutPortsWorkerAndExitsTopicB(t *testing.T) {
	s, admin, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	cActive := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("66660001").SetAddr("104.16.60.1").SetLabel("Active").SetState(edgecandidate.StateActive).SaveX(ctx)
	cShadow := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("66660002").SetAddr("104.16.60.2").SetLabel("Shadow").SetState(edgecandidate.StateShadow).SaveX(ctx)
	db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("66660003").SetAddr("104.16.60.3").SetLabel("Retired").SetState(edgecandidate.StateRetired).SaveX(ctx)

	// 1. compileGateConfig 为普通 Gate 编译 EdgeFront (含 CF 端口/证书/SNI/BackendPort/不透明候选路由)
	salt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gRow := db.Gate.GetX(ctx, int(fg.id))
	cfg, err := s.compileGateConfig(ctx, gRow)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EdgeFront == nil || len(cfg.EdgeFront.Listeners) != 1 || len(cfg.EdgeFront.TrustedCloudflare) == 0 {
		t.Fatalf("invalid EdgeFront config: %+v", cfg.EdgeFront)
	}
	listener := cfg.EdgeFront.Listeners[0]
	if listener.Port != 2053 || listener.CertID != int64(*n.CertID) || len(listener.Routes) != 2 {
		t.Fatalf("expected 2 routes (active+shadow) on port 2053, got %+v", listener)
	}
	backendPort := listener.Routes[0].BackendPort
	wantActivePrefix, _ := contracts.EdgeCandidateRoutePrefix(salt, int64(n.ID), cActive.Code, "ws")
	wantShadowPrefix, _ := contracts.EdgeCandidateRoutePrefix(salt, int64(n.ID), cShadow.Code, "ws")
	if backendPort < portMin || backendPort > portMax || listener.Routes[0].PathPrefix != wantActivePrefix ||
		listener.Routes[1].PathPrefix != wantShadowPrefix {
		t.Fatalf("unexpected EdgeFront routes: %+v (want %q, %q)", listener.Routes, wantActivePrefix, wantShadowPrefix)
	}

	// 2. listening_ports[].owner 投影与 GET /gates/:id/check-port
	db.Gate.UpdateOneID(gRow.ID).SetListeningPorts([]map[string]any{
		{"port": backendPort, "proto": "tcp", "process": "weir"},
		{"port": 29999, "proto": "tcp", "process": "nginx"},
	}).ExecX(ctx)
	gateViewRes := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gRow.ID), nil, 200)
	lps := gateViewRes["listening_ports"].([]any)
	foundOwner := false
	for _, rawLP := range lps {
		lp := rawLP.(map[string]any)
		if numberOf(lp["port"]) == backendPort {
			owner, _ := lp["owner"].(map[string]any)
			if owner != nil && owner["kind"] == "edge_backend" && owner["id"] == itoa(n.ID) {
				foundOwner = true
			}
		}
	}
	if !foundOwner {
		t.Fatalf("listening_ports[].owner missing edge_backend owner: %v", lps)
	}
	usedPortRes := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gRow.ID)+"/check-port?port="+itoa(backendPort), nil, 200)
	if usedPortRes["available"] != false {
		t.Fatalf("check-port expected backendPort unavailable, got %v", usedPortRes)
	}
	foreignPortRes := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gRow.ID)+"/check-port?port=29999", nil, 200)
	if foreignPortRes["available"] != false || foreignPortRes["code"] != "port_in_use_on_gate" {
		t.Fatalf("check-port expected 29999 port_in_use_on_gate, got %v", foreignPortRes)
	}
	freePortRes := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gRow.ID)+"/check-port?port=28888", nil, 200)
	if freePortRes["available"] != true {
		t.Fatalf("check-port expected 28888 available, got %v", freePortRes)
	}

	// 3. 配对 scout：空 Inbounds + nil EdgeFront、不可建节点 (400 scout_gate_cannot_host_nodes)、角色不可变 (409 gate_role_immutable)
	inv := mustJSON(t, admin, "POST", "/api/v1/admin/gates/invite", map[string]any{"name": "Scout-1", "role": "scout"}, 201)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	scout := &fakeGate{t: t, c: &testClient{t: t, router: admin.router}, priv: priv}
	pairW := scout.c.do("POST", "/api/v1/agent/pair", contracts.PairRequest{
		Name: "ignored", PublicKey: base64.StdEncoding.EncodeToString(pub), Token: inv["token"].(string), Role: "scout",
	}, nil)
	if pairW.Code != 201 {
		t.Fatalf("pair scout = %d %s", pairW.Code, pairW.Body.String())
	}
	var pr contracts.PairResult
	_ = json.Unmarshal(pairW.Body.Bytes(), &pr)
	scout.id = pr.GateID
	scout.auth()
	if hasDirect, _ := db.Exit.Query().Where(entexit.GateIDEQ(int(scout.id))).Exist(ctx); hasDirect {
		t.Fatalf("scout gate should not create direct exit")
	}
	if code, _ := scout.sendHeartbeat(contracts.Heartbeat{Version: "test", Arch: "amd64", Hostname: "scout-hk"}); code != 200 {
		t.Fatalf("scout heartbeat = %d", code)
	}
	scoutCaps := contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
		Tasks: map[string]int{contracts.TaskEdgeDiscover: 1},
	}
	pollCode, pollBody := scout.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
		Protocol: contracts.AgentProtocol, ConfigRevision: -1, Capabilities: &scoutCaps, Resources: contracts.WorkerResources{Concurrency: 2},
	})
	if pollCode != 200 {
		t.Fatalf("scout initial poll = %d %s", pollCode, pollBody)
	}
	var scoutReply contracts.AgentPollReply
	if err := json.Unmarshal(pollBody, &scoutReply); err != nil || scoutReply.Config == nil {
		t.Fatalf("missing scout config: %s (%v)", pollBody, err)
	}
	scoutCfg := *scoutReply.Config
	if len(scoutCfg.Inbounds) != 0 || scoutCfg.EdgeFront != nil || scoutCfg.Meta["role"] != contracts.GateRoleScout {
		t.Fatalf("unexpected scout GateConfig: %+v", scoutCfg)
	}
	badNodeRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(scout.id), "preset": "ss2022", "skip_probe": true}, 400)
	if jsonText(badNodeRes) == "" || !strings.Contains(jsonText(badNodeRes), "scout_gate_cannot_host_nodes") {
		t.Fatalf("expected 400 scout_gate_cannot_host_nodes, got %v", badNodeRes)
	}
	badRoleRes := mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(scout.id)), map[string]any{"role": "gate"}, 409)
	if !strings.Contains(jsonText(badRoleRes), "gate_role_immutable") {
		t.Fatalf("expected 409 gate_role_immutable, got %v", badRoleRes)
	}
	mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(int(scout.id))+"/check-port?port=20001", nil, 400)

	// 4. worker_dispatch：仅向在线 scout 派发 edge.discover（绝不派给普通 gate；已移除 edge.measure）
	fgCaps, capsErr := s.Store.Tasks.Capabilities(ctx, int(fg.id))
	if capsErr != nil {
		t.Fatal(capsErr)
	}
	if fgCaps.Tasks == nil {
		fgCaps.Tasks = map[string]int{}
	}
	fgCaps.Tasks[contracts.TaskEdgeDiscover] = 1
	if err := s.Store.Tasks.SetCapabilities(ctx, int(fg.id), fgCaps); err != nil {
		t.Fatal(err)
	}
	scoutCaps.Tasks[contracts.TaskEdgeDiscover] = 1
	if err := s.Store.Tasks.SetCapabilities(ctx, int(scout.id), scoutCaps); err != nil {
		t.Fatal(err)
	}
	stopPoll := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-stopPoll:
				return
			default:
			}
			_, body := scout.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
				Protocol: contracts.AgentProtocol, ConfigRevision: scoutCfg.Revision, Resources: contracts.WorkerResources{Concurrency: 2},
			})
			var reply contracts.AgentPollReply
			if json.Unmarshal(body, &reply) == nil && len(reply.Tasks) > 0 {
				for _, task := range reply.Tasks {
					var resBytes []byte
					if task.Kind == contracts.TaskEdgeDiscover {
						resBytes, _ = json.Marshal(contracts.EdgeDiscoverResult{
							ObservedAt: time.Now().UTC(), BucketID: "global",
							Candidates: []contracts.EdgeDiscoverCandidate{{IP: "104.16.99.1", Colo: "HKG", LatencyMS: 12, OK: true}},
						})
					}
					scout.call("POST", "/api/v1/agent/tasks/"+task.ID+"/result", contracts.TaskUpdate{
						Attempt: task.Attempt, LeaseToken: task.LeaseToken, Result: resBytes,
					})
				}
			}
			select {
			case <-stopPoll:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	dRes, dGate, dErr := s.dispatchEdgeDiscover(ctx, contracts.EdgeDiscoverTask{IPs: []string{"104.16.99.1"}}, int(fg.id))
	close(stopPoll)
	wg.Wait()
	if dErr != nil || dGate != int(scout.id) || len(dRes.Candidates) != 1 {
		t.Fatalf("dispatchEdgeDiscover: gate=%d err=%v res=%+v", dGate, dErr, dRes)
	}

	// 5. subscription_coverage + 有效直连节点 probe_bps/probe_why（纯 edge 节点屏蔽旧直连结果）+ 新建 CF 节点异步首测 + persistExit kind=node 幂等原位更新
	if err := s.storeNodeTest(ctx, n.ID, nodeTestResult{
		At: time.Now().UTC(), Status: "failed", External: "failed", Why: "probe_why_fixture",
		Binding: func() string { b, _ := s.nodeTestBinding(ctx, n, gRow, nil); return b }(),
		TCP:     nodeprobe.Check{Status: "failed", Bytes: 32768, LatencyMS: 50},
	}); err != nil {
		t.Fatal(err)
	}
	nDetail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID), nil, 200)
	if nDetail["probe_why"] != "" || nDetail["test"] != nil || nDetail["subscription_coverage"] == nil {
		t.Fatalf("edge-only node must mask stale direct probe_why/test while keeping subscription_coverage: %v", nDetail)
	}
	n = n.Update().SetEdgeMode("edge+direct").SaveX(ctx)
	if err := s.storeNodeTest(ctx, n.ID, nodeTestResult{
		At: time.Now().UTC(), Status: "failed", External: "failed", Why: "probe_why_fixture",
		Binding: func() string { b, _ := s.nodeTestBinding(ctx, n, gRow, nil); return b }(),
		TCP:     nodeprobe.Check{Status: "failed", Bytes: 32768, LatencyMS: 50},
	}); err != nil {
		t.Fatal(err)
	}
	nDirectDetail := mustJSON(t, admin, "GET", "/api/v1/admin/nodes/"+itoa(n.ID), nil, 200)
	if nDirectDetail["probe_why"] != "probe_why_fixture" || nDirectDetail["probe_bps"] == nil || nDirectDetail["subscription_coverage"] == nil {
		t.Fatalf("edge+direct non-root node missing probe_why/probe_bps/subscription_coverage: %v", nDirectDetail)
	}
	n = n.Update().SetEdgeMode("edge").SaveX(ctx)

	var firstProbed atomic.Bool
	probeDone := make(chan struct{}, 1)
	stubDeployedProbe(t, func(_ context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
		if firstProbed.CompareAndSwap(false, true) {
			close(probeDone)
		}
		return nodeprobe.Result{TCP: nodeprobe.Check{Status: "passed", LatencyMS: 12, Bytes: 32768}, UDP: nodeprobe.Check{Status: "passed"}}, nil
	})
	cert2 := db.Certificate.GetX(ctx, *n.CertID)
	db.Gate.UpdateOneID(int(fg.id)).SetKernelsRunning(map[string]string{"xray": "26.3.27"}).ExecX(ctx)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(fg.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert2.ID,
		"port":         2083,
		"skip_probe":   false,
		"edge_mode":    "edge",
		"edge_pool_id": pool.ID,
		"settings":     map[string]any{"cdn_host": "cdn.example.test", "ws_path": "/ws2"},
	}, 200)
	// 让 fg 拉取包含新节点的配置并上报 AppliedRevision，解除 runDeployedNodeTestNow 对配置生效的等待。
	pCode, pBody := fg.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
		Protocol: contracts.AgentProtocol, ConfigRevision: 0, Resources: contracts.WorkerResources{Concurrency: 2},
	})
	var fgReply contracts.AgentPollReply
	if err := json.Unmarshal(pBody, &fgReply); err != nil || fgReply.Config == nil {
		t.Fatalf("fg post-create poll = %d %s (%v)", pCode, pBody, err)
	}
	if code, body := fg.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: fgReply.Config.Revision}); code != 200 {
		t.Fatalf("fg post-create state = %d %s", code, body)
	}
	select {
	case <-probeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("expected async CF node first probe when skip_probe=false")
	}

	uOwner := db.User.Create().SetEmail("exitowner@edge.test").SetPasswordHash("x").SaveX(ctx)
	ex1, err := s.persistExit(ctx, db, int(fg.id), &uOwner.ID, "", ExitSpec{Kind: "node", NodeID: n.ID, Remark: "初版备注"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ex2, err := s.persistExit(ctx, db, int(fg.id), &uOwner.ID, "", ExitSpec{Kind: "node", NodeID: n.ID, Remark: "原位更新备注"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ex1.ID != ex2.ID || ex2.Remark != "原位更新备注" {
		t.Fatalf("persistExit kind=node did not lookup-or-create and update Remark in place: ex1=(%d,%q) ex2=(%d,%q)", ex1.ID, ex1.Remark, ex2.ID, ex2.Remark)
	}
}

func TestEdgeScoreOrphanCleanupAndAutoAdoptProbed(t *testing.T) {
	s, _, _, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent
	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)

	cActive := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("aa110001").SetAddr("198.51.100.1").SetLabel("A").SetState(edgecandidate.StateActive).SetPriority(1).SaveX(ctx)
	cDeleted := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("2bdbe3fb").SetAddr("198.51.100.2").SetLabel("Del").SetState(edgecandidate.StateProposed).SetPriority(2).SaveX(ctx)
	cLocalPass := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("aa110003").SetAddr("198.51.100.3").SetLabel("LP").SetState(edgecandidate.StateProposed).SetPriority(3).SaveX(ctx)
	cLocalFailOverseasPass := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("aa110004").SetAddr("198.51.100.4").SetLabel("Veto").SetState(edgecandidate.StateProposed).SetPriority(4).SaveX(ctx)
	cOverseasOnly := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("aa110005").SetAddr("198.51.100.5").SetLabel("OV").SetState(edgecandidate.StateProposed).SetPriority(5).SaveX(ctx)

	// 1. 制造历史观测与旧 EdgeScore，随后从 EdgeCandidate 删除 2bdbe3fb（模拟残留 rollup/sample/score）
	db.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode(cDeleted.Code).SetBucketID("global").SetColo("HKG").SetHourAt(hour).SetHcHits(3).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(cDeleted.Code).SetVantage(edgeprobesample.VantageLocalScout).SetOk(true).SetDurationMs(20).SetAt(now).ExecX(ctx)
	db.EdgeScore.Create().SetNodeID(n.ID).SetCandidateCode(cDeleted.Code).SetBucketID("global").SetSourceBucketID("global").SetComputedAt(now.Add(-time.Hour)).ExecX(ctx)
	db.EdgeCandidate.DeleteOneID(cDeleted.ID).ExecX(ctx)

	// 2. 注入 proposed 候选探活样本，先在 auto_adopt_probed=false 时物化
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(cLocalPass.Code).SetVantage(edgeprobesample.VantageLocalScout).SetOk(true).SetDurationMs(1000).SetBytes(131072).SetAt(now).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(cLocalFailOverseasPass.Code).SetVantage(edgeprobesample.VantageLocalScout).SetOk(false).SetDurationMs(500).SetAt(now).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(cLocalFailOverseasPass.Code).SetVantage(edgeprobesample.VantageOverseasGate).SetOk(true).SetDurationMs(10).SetAt(now).ExecX(ctx)
	db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(cOverseasOnly.Code).SetVantage(edgeprobesample.VantageCenter).SetOk(true).SetDurationMs(18).SetAt(now).ExecX(ctx)

	if err := s.MaterializeEdgeScores(ctx, now); err != nil {
		t.Fatal(err)
	}
	// 孤儿评分必须被自动清理
	if cnt := db.EdgeScore.Query().Where(edgescore.CandidateCodeEQ("2bdbe3fb")).CountX(ctx); cnt != 0 {
		t.Fatalf("expected orphan edge_scores for deleted candidate 2bdbe3fb cleaned, found %d", cnt)
	}
	if cnt := db.EdgeScore.Query().Where(edgescore.CandidateCodeEQ(cActive.Code)).CountX(ctx); cnt == 0 {
		t.Fatalf("expected active candidate score preserved")
	}
	// auto_adopt_probed=false 时，健康 proposed 不应自动转灰度
	if st := db.EdgeCandidate.GetX(ctx, cLocalPass.ID).State; st != edgecandidate.StateProposed {
		t.Fatalf("expected cLocalPass stay proposed when auto_adopt_probed=false, got %s", st)
	}

	// 3. 开启 auto_adopt_probed=true 且 top_k=1 (shadowCap=6)，再追加 7 个健康 proposed 校验上限拦截与本地失败一票否决
	db.EdgePool.UpdateOneID(pool.ID).SetTopK(1).SetAutoAdoptProbed(true).ExecX(ctx)
	var extraCands []*ent.EdgeCandidate
	for i := 0; i < 7; i++ {
		ec := db.EdgeCandidate.Create().
			SetPoolID(pool.ID).
			SetCode("aa11010" + itoa(i)).
			SetAddr("198.51.100." + itoa(20+i)).
			SetLabel("Cap" + itoa(i)).
			SetState(edgecandidate.StateProposed).
			SetPriority(10 + i).
			SaveX(ctx)
		db.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode(ec.Code).SetVantage(edgeprobesample.VantageLocalScout).SetOk(true).SetDurationMs(20).SetAt(now).ExecX(ctx)
		extraCands = append(extraCands, ec)
	}

	if err := s.MaterializeEdgeScores(ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	lpAfter := db.EdgeCandidate.GetX(ctx, cLocalPass.ID)
	vetoAfter := db.EdgeCandidate.GetX(ctx, cLocalFailOverseasPass.ID)
	ovAfter := db.EdgeCandidate.GetX(ctx, cOverseasOnly.ID)
	if lpAfter.State != edgecandidate.StateShadow || lpAfter.StateReason != "auto_adopt_probed" {
		t.Fatalf("expected cLocalPass -> shadow (auto_adopt_probed), got state=%s reason=%s", lpAfter.State, lpAfter.StateReason)
	}
	if vetoAfter.State != edgecandidate.StateProposed {
		t.Fatalf("expected local failure veto even when overseas probe ok, got %s", vetoAfter.State)
	}
	if ovAfter.State != edgecandidate.StateShadow {
		t.Fatalf("expected cOverseasOnly -> shadow when local sample nil and overseas/center ok, got %s", ovAfter.State)
	}
	if act := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.StateEQ(edgecandidate.StateActive)).CountX(ctx); act != 1 {
		t.Fatalf("auto_adopt_probed must never jump proposed -> active directly, activeCount=%d", act)
	}
	if shCnt := db.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.StateEQ(edgecandidate.StateShadow)).CountX(ctx); shCnt != 6 {
		t.Fatalf("expected shadow capped at max(top_k*2, 6)=6, got %d (extra[0]=%s, extra[4]=%s)", shCnt, db.EdgeCandidate.GetX(ctx, extraCands[0].ID).State, db.EdgeCandidate.GetX(ctx, extraCands[4].ID).State)
	}
}

func TestEdgePoolBatchProbeAndImmediateMaterialize(t *testing.T) {
	s, admin, fg, n, pool, _ := setupEdgeGateNodeFixture(t, "edge")
	ctx := t.Context()
	db := s.Store.Ent

	origExt := externalProbeSupported
	externalProbeSupported = func() bool { return true }
	t.Cleanup(func() { externalProbeSupported = origExt })

	db.EdgePool.UpdateOneID(pool.ID).SetAutoAdoptProbed(true).ExecX(ctx)
	cAct := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("bb220001").SetAddr("198.51.101.1").SetPort(2053).SetState(edgecandidate.StateActive).SetPriority(1).SaveX(ctx)
	cGood := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("bb220002").SetAddr("198.51.101.2").SetPort(8443).SetState(edgecandidate.StateProposed).SetPriority(2).SaveX(ctx)
	cBad := db.EdgeCandidate.Create().SetPoolID(pool.ID).SetCode("bb220003").SetAddr("198.51.101.3").SetPort(2083).SetState(edgecandidate.StateProposed).SetPriority(3).SaveX(ctx)

	probePath := "/api/v1/admin/edge-pools/" + itoa(pool.ID) + "/probe"

	// 非管理员禁止触发批量探测（403）与参数校验
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "probenorm@test.example", "password": "Passw0rd"}, 200)
	ordinary := login(t, s, "probenorm@test.example", "Passw0rd")
	ordinary.router = admin.router
	mustJSON(t, ordinary, "POST", probePath, map[string]any{}, 403)
	mustJSON(t, admin, "POST", probePath, map[string]any{"limit": 25}, 400)

	// 让 fg 上报内核运行态、拉取配置并标记 AppliedRevision 就绪
	db.Gate.UpdateOneID(int(fg.id)).SetKernelsRunning(map[string]string{"xray": "26.3.27"}).ExecX(ctx)
	if _, err := s.bumpGate(ctx, int(fg.id)); err != nil {
		t.Fatal(err)
	}
	pCode, pBody := fg.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
		Protocol: contracts.AgentProtocol, ConfigRevision: 0, Resources: contracts.WorkerResources{Concurrency: 2},
	})
	var fgReply contracts.AgentPollReply
	if err := json.Unmarshal(pBody, &fgReply); err != nil || fgReply.Config == nil {
		t.Fatalf("fg poll = %d %s (%v)", pCode, pBody, err)
	}
	if code, body := fg.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: fgReply.Config.Revision}); code != 200 {
		t.Fatalf("fg state = %d %s", code, body)
	}

	stubDeployedProbe(t, func(_ context.Context, opt nodeprobe.Options) (nodeprobe.Result, error) {
		addr := ""
		if len(opt.Client.Proxies) > 0 {
			addr, _ = opt.Client.Proxies[0]["server"].(string)
		}
		if addr == cGood.Addr {
			return nodeprobe.Result{
				TCP: nodeprobe.Check{Status: "passed", LatencyMS: 18, Bytes: 131072},
				UDP: nodeprobe.Check{Status: "passed"},
			}, nil
		}
		return nodeprobe.Result{
			TCP: nodeprobe.Check{Status: "failed", LatencyMS: 50},
			UDP: nodeprobe.Check{Status: "unknown"},
		}, errors.New("dial tcp: i/o timeout")
	})

	startRes := mustJSON(t, admin, "POST", probePath, map[string]any{
		"node_id": n.ID,
		"states":  []string{"proposed"},
		"limit":   10,
	}, 202)
	jobID := startRes["job"].(map[string]any)["id"].(string)

	var jobObj map[string]any
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		jobObj = mustJSON(t, admin, "GET", "/api/v1/admin/jobs/"+jobID, nil, 200)["job"].(map[string]any)
		st := jobObj["status"].(string)
		if st == jobDone || st == jobFailed || st == jobCancelled {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if jobObj["status"] != jobDone {
		t.Fatalf("expected batch probe job done even with one failed candidate, got %v", jobObj)
	}
	bodyMap := jobObj["result"].(map[string]any)["body"].(map[string]any)
	if bodyMap["total"] != float64(2) || bodyMap["passed"] != float64(1) || bodyMap["failed"] != float64(1) {
		t.Fatalf("unexpected batch probe summary: %v", bodyMap)
	}
	if st := db.EdgeCandidate.GetX(ctx, cGood.ID).State; st != edgecandidate.StateShadow {
		t.Fatalf("expected passed candidate auto_adopted to shadow immediately, got %s", st)
	}
	if st := db.EdgeCandidate.GetX(ctx, cBad.ID).State; st != edgecandidate.StateProposed {
		t.Fatalf("expected failed candidate remain proposed, got %s", st)
	}
	if st := db.EdgeCandidate.GetX(ctx, cAct.ID).State; st != edgecandidate.StateActive {
		t.Fatalf("expected active candidate untouched, got %s", st)
	}
}

package center

import (
	"context"
	"errors"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

const edgeScoreLockName = "edge-score"

var edgeNetbucketCaches sync.Map // filepath string -> *netbucket.VIndexCache

func (s *Server) edgeObsRoutes(ready *gin.RouterGroup) {
	ready.POST("/agent/edge-obs", s.agentAuth, s.agentCommunication, s.agentEdgeObs)
}

func (s *Server) netbucketDir() string {
	return filepath.Join(s.dataDir(), "netbucket")
}

func setNetbucketCacheForTest(s *Server, cache *netbucket.VIndexCache) {
	if s == nil {
		return
	}
	dir := s.netbucketDir()
	if cache == nil {
		edgeNetbucketCaches.Delete(dir)
		return
	}
	edgeNetbucketCaches.Store(dir, cache)
}

func (s *Server) netbucketCache() *netbucket.VIndexCache {
	if s == nil {
		return nil
	}
	dir := s.netbucketDir()
	if v, ok := edgeNetbucketCaches.Load(dir); ok {
		return v.(*netbucket.VIndexCache)
	}
	v4Path := resolveNetbucketFamilyFile(dir, "v4", "ip2region_v4.xdb")
	v6Path := resolveNetbucketFamilyFile(dir, "v6", "ip2region_v6.xdb")
	var cache *netbucket.VIndexCache
	if v4Path != "" || v6Path != "" {
		if opened, err := netbucket.Open(v4Path, v6Path); err == nil {
			cache = opened
		}
	}
	if cache == nil {
		cache = netbucket.OpenDir(dir)
	}
	actual, _ := edgeNetbucketCaches.LoadOrStore(dir, cache)
	return actual.(*netbucket.VIndexCache)
}

func resolveNetbucketFamilyFile(dir, family, stdName string) string {
	p := filepath.Join(dir, stdName)
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p
	}
	if asset, ok := netbucketAssetLookup(family); ok && asset.SHA256 != "" {
		ap := filepath.Join(dir, asset.SHA256)
		if info, err := os.Stat(ap); err == nil && !info.IsDir() {
			return ap
		}
	}
	return ""
}

// lookupBucketInMemory 仅在内存 VectorIndex 中查询订阅请求 IP 的地理桶，严禁落盘、记录日志或持久化任何 IP。
func (s *Server) lookupBucketInMemory(rawIP string) string {
	rawIP = strings.TrimSpace(rawIP)
	if rawIP == "" {
		return netbucket.BucketUnknown
	}
	addr, err := netip.ParseAddr(strings.Trim(rawIP, "[]"))
	if err != nil {
		return netbucket.BucketUnknown
	}
	cache := s.netbucketCache()
	if cache == nil {
		return netbucket.BucketUnknown
	}
	return cache.LookupAddr(addr)
}

func (s *Server) resolveSubscriptionBucket(l *ent.Link, clientIP string) string {
	if l != nil {
		if b := strings.TrimSpace(l.LastBucketID); b != "" && b != netbucket.BucketUnknown {
			return b
		}
	}
	if b := s.lookupBucketInMemory(clientIP); b != "" && b != netbucket.BucketUnknown {
		return b
	}
	return netbucket.BucketGlobal
}

func (s *Server) agentEdgeObs(c *gin.Context) {
	g := gateFrom(c)
	if g == nil {
		failure(c, 401, "unauthorized")
		return
	}
	if g.Role == gate.RoleScout {
		failure(c, 403, "scout_cannot_report_edge_obs")
		return
	}
	var batch contracts.EdgeObsBatch
	if !bind(c, &batch) {
		return
	}
	if err := batch.Validate(); err != nil {
		failDetail(c, 400, "invalid_edge_obs_batch", err.Error(), nil)
		return
	}
	if batch.GateID != int64(g.ID) {
		failure(c, 403, "gate_id_mismatch")
		return
	}
	if len(batch.Reports) == 0 {
		c.JSON(200, gin.H{"ok": true, "ingested": 0})
		return
	}

	ctx := c.Request.Context()
	nodeIDs := make([]int, 0, len(batch.Reports))
	seenNode := make(map[int]bool)
	uniqueTags := make([]string, 0)
	seenTag := make(map[string]bool)

	for _, rep := range batch.Reports {
		nid := int(rep.NodeID)
		if !seenNode[nid] {
			seenNode[nid] = true
			nodeIDs = append(nodeIDs, nid)
		}
		for _, rawTag := range rep.LinkTagsSeen {
			tag := strings.TrimSpace(rawTag)
			if tag == "" {
				failure(c, 400, "unknown_edge_link_tag")
				return
			}
			if !seenTag[tag] {
				seenTag[tag] = true
				uniqueTags = append(uniqueTags, tag)
			}
		}
	}

	ownedCount, err := s.Store.Ent.Node.Query().Where(node.IDIn(nodeIDs...), node.GateIDEQ(g.ID)).Count(ctx)
	if err != nil {
		failInternal(c, 500, "edge_obs_query_failed", err)
		return
	}
	if ownedCount != len(nodeIDs) {
		failure(c, 403, "node_not_owned")
		return
	}

	linksByTag := make(map[string]*ent.Link, len(uniqueTags))
	if len(uniqueTags) > 0 {
		rows, err := s.Store.Ent.Link.Query().
			Where(link.EdgeLinkTagIn(uniqueTags...)).
			Select(link.FieldID, link.FieldUserID, link.FieldEdgeLinkTag, link.FieldLastBucketID).
			All(ctx)
		if err != nil {
			failInternal(c, 500, "edge_obs_query_failed", err)
			return
		}
		for _, l := range rows {
			if l.EdgeLinkTag != nil {
				linksByTag[*l.EdgeLinkTag] = l
			}
		}
		for _, tag := range uniqueTags {
			if linksByTag[tag] == nil {
				failure(c, 400, "unknown_edge_link_tag")
				return
			}
		}
	}

	type rollupKey struct {
		nodeID   int
		code     string
		bucketID string
		colo     string
		hourAt   time.Time
	}
	type rollupAcc struct {
		hcHits       int64
		trafficConns int64
		bytesDown    int64
		durationMS   int64
		errCount     int64
	}
	type bucketUserKey struct {
		nodeID   int
		code     string
		bucketID string
		hourAt   time.Time
		userID   int
	}
	type linkBucketUpdate struct {
		bucketID string
		hourAt   time.Time
	}

	rollups := make(map[rollupKey]*rollupAcc, len(batch.Reports))
	bucketUsers := make(map[bucketUserKey]bool)
	linkBuckets := make(map[int]linkBucketUpdate)

	for _, rep := range batch.Reports {
		hourAt := rep.HourAt.UTC().Truncate(time.Hour)
		code := strings.ToLower(strings.TrimSpace(rep.CandidateCode))
		bucketID := strings.TrimSpace(rep.BucketID)
		colo := strings.ToUpper(strings.TrimSpace(rep.Colo))
		rk := rollupKey{
			nodeID:   int(rep.NodeID),
			code:     code,
			bucketID: bucketID,
			colo:     colo,
			hourAt:   hourAt,
		}
		acc := rollups[rk]
		if acc == nil {
			acc = &rollupAcc{}
			rollups[rk] = acc
		}
		acc.hcHits += rep.HCHits
		acc.trafficConns += rep.TrafficConns
		acc.bytesDown += rep.BytesDown
		acc.durationMS += rep.DurationMS
		acc.errCount += rep.ErrCount

		for _, rawTag := range rep.LinkTagsSeen {
			l := linksByTag[strings.TrimSpace(rawTag)]
			if l == nil {
				continue
			}
			bk := bucketUserKey{
				nodeID:   int(rep.NodeID),
				code:     code,
				bucketID: bucketID,
				hourAt:   hourAt,
				userID:   l.UserID,
			}
			bucketUsers[bk] = true
			if bucketID != "" && bucketID != netbucket.BucketUnknown {
				prev, ok := linkBuckets[l.ID]
				if !ok || !hourAt.Before(prev.hourAt) {
					linkBuckets[l.ID] = linkBucketUpdate{bucketID: bucketID, hourAt: hourAt}
				}
			}
		}
	}

	now := time.Now().UTC()
	err = s.withEntTx(ctx, func(tx *ent.Tx) error {
		for rk, acc := range rollups {
			if err := tx.EdgeObsRollup.Create().
				SetNodeID(rk.nodeID).
				SetCandidateCode(rk.code).
				SetBucketID(rk.bucketID).
				SetColo(rk.colo).
				SetHourAt(rk.hourAt).
				SetHcHits(acc.hcHits).
				SetTrafficConns(acc.trafficConns).
				SetBytesDown(acc.bytesDown).
				SetDurationMs(acc.durationMS).
				SetErrCount(acc.errCount).
				SetUpdatedAt(now).
				OnConflictColumns(
					edgeobsrollup.FieldNodeID,
					edgeobsrollup.FieldCandidateCode,
					edgeobsrollup.FieldBucketID,
					edgeobsrollup.FieldColo,
					edgeobsrollup.FieldHourAt,
				).
				AddHcHits(acc.hcHits).
				AddTrafficConns(acc.trafficConns).
				AddBytesDown(acc.bytesDown).
				AddDurationMs(acc.durationMS).
				AddErrCount(acc.errCount).
				SetUpdatedAt(now).
				Exec(ctx); err != nil {
				return err
			}
		}
		for bk := range bucketUsers {
			if err := tx.EdgeBucketUser.Create().
				SetNodeID(bk.nodeID).
				SetCandidateCode(bk.code).
				SetBucketID(bk.bucketID).
				SetHourAt(bk.hourAt).
				SetUserID(bk.userID).
				SetOffered(false).
				SetHit(true).
				OnConflictColumns(
					edgebucketuser.FieldNodeID,
					edgebucketuser.FieldCandidateCode,
					edgebucketuser.FieldBucketID,
					edgebucketuser.FieldHourAt,
					edgebucketuser.FieldUserID,
				).
				SetHit(true).
				Exec(ctx); err != nil {
				return err
			}
		}
		for linkID, upd := range linkBuckets {
			if err := tx.Link.UpdateOneID(linkID).SetLastBucketID(upd.bucketID).Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		failInternal(c, 500, "edge_obs_save_failed", err)
		return
	}
	c.JSON(200, gin.H{"ok": true, "ingested": len(batch.Reports)})
}

type edgeOfferKey struct {
	nodeID int
	code   string
}

func (s *Server) recordEdgeOffers(ctx context.Context, userID int, bucketID string, offers []edgeOfferKey, at time.Time) error {
	if userID <= 0 || len(offers) == 0 {
		return nil
	}
	bucketID = strings.TrimSpace(bucketID)
	if bucketID == "" || bucketID == netbucket.BucketUnknown {
		bucketID = netbucket.BucketGlobal
	}
	hourAt := at.UTC().Truncate(time.Hour)
	seen := make(map[edgeOfferKey]bool, len(offers))
	return s.withEntTx(ctx, func(tx *ent.Tx) error {
		for _, off := range offers {
			off.code = strings.ToLower(strings.TrimSpace(off.code))
			if off.nodeID <= 0 || off.code == "" || seen[off] {
				continue
			}
			seen[off] = true
			if err := tx.EdgeBucketUser.Create().
				SetNodeID(off.nodeID).
				SetCandidateCode(off.code).
				SetBucketID(bucketID).
				SetHourAt(hourAt).
				SetUserID(userID).
				SetOffered(true).
				SetHit(false).
				OnConflictColumns(
					edgebucketuser.FieldNodeID,
					edgebucketuser.FieldCandidateCode,
					edgebucketuser.FieldBucketID,
					edgebucketuser.FieldHourAt,
					edgebucketuser.FieldUserID,
				).
				SetOffered(true).
				Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) listEdgeScores(c *gin.Context) {
	poolID, err := strconv.Atoi(c.Param("id"))
	if err != nil || poolID <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	ctx := c.Request.Context()
	if exists, err := s.Store.Ent.EdgePool.Query().Where(edgepool.IDEQ(poolID)).Exist(ctx); err != nil {
		failInternal(c, 500, "list_edge_scores_failed", err)
		return
	} else if !exists {
		failure(c, 404, "edge_pool_not_found")
		return
	}

	var filterNodeID int
	if rawNode := strings.TrimSpace(c.Query("node_id")); rawNode != "" {
		v, err := strconv.Atoi(rawNode)
		if err != nil || v <= 0 {
			failure(c, 400, "invalid_node_id")
			return
		}
		filterNodeID = v
	}
	filterBucket := strings.TrimSpace(c.Query("bucket_id"))

	nodeQ := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(poolID))
	if filterNodeID > 0 {
		nodeQ = nodeQ.Where(node.IDEQ(filterNodeID))
	}
	nodeIDs, err := nodeQ.IDs(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_scores_failed", err)
		return
	}
	if len(nodeIDs) == 0 {
		c.JSON(200, gin.H{"scores": []gin.H{}})
		return
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID)).All(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_scores_failed", err)
		return
	}
	candCodes := make([]string, 0, len(cands))
	for _, cd := range cands {
		candCodes = append(candCodes, cd.Code)
	}
	if len(candCodes) == 0 {
		c.JSON(200, gin.H{"scores": []gin.H{}})
		return
	}
	q := s.Store.Ent.EdgeScore.Query().
		Where(edgescore.NodeIDIn(nodeIDs...), edgescore.CandidateCodeIn(candCodes...)).
		Order(edgescore.ByNodeID(), edgescore.ByCandidateCode(), edgescore.ByBucketID())
	if filterBucket != "" {
		q = q.Where(edgescore.BucketIDEQ(filterBucket))
	}
	rows, err := q.All(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_scores_failed", err)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"node_id":             r.NodeID,
			"candidate_code":      r.CandidateCode,
			"bucket_id":           r.BucketID,
			"source_bucket_id":    r.SourceBucketID,
			"distinct_users":      r.DistinctUsers,
			"active_client_hours": r.ActiveClientHours,
			"hit_client_hours":    r.HitClientHours,
			"reachability":        r.Reachability,
			"goodput_p50_bps":     r.GoodputP50Bps,
			"err_rate":            r.ErrRate,
			"composite_score":     r.CompositeScore,
			"computed_at":         r.ComputedAt,
		})
	}
	c.JSON(200, gin.H{"scores": items})
}

type edgeScoreNodeCandKey struct {
	nodeID int
	code   string
}

type edgeUserHourKey struct {
	userID int
	hourAt time.Time
}

type edgeComputedScore struct {
	nodeID            int
	candidateCode     string
	bucketID          string
	sourceBucketID    string
	distinctUsers     int
	activeClientHours int
	hitClientHours    int
	obsSamples        int64
	reachability      *float64
	goodputP50Bps     *float64
	errRate           *float64
	compositeScore    *float64
}

func bucketDepth(b string) int {
	if b == "" || b == netbucket.BucketGlobal {
		return 0
	}
	return strings.Count(b, ":") + 1
}

func medianFloat64(vals []float64) *float64 {
	if len(vals) == 0 {
		return nil
	}
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	var m float64
	if len(sorted)%2 == 1 {
		m = sorted[mid]
	} else {
		m = (sorted[mid-1] + sorted[mid]) / 2
	}
	if math.IsNaN(m) || math.IsInf(m, 0) {
		return nil
	}
	return &m
}

func computeCompositeEdgeScore(reach, goodput, errRate *float64) *float64 {
	if reach == nil || math.IsNaN(*reach) || math.IsInf(*reach, 0) {
		return nil
	}
	r := math.Max(0, math.Min(1, *reach))
	errPenalty := 0.0
	if errRate != nil && !math.IsNaN(*errRate) && !math.IsInf(*errRate, 0) {
		errPenalty = math.Max(0, math.Min(1, *errRate)) * 0.5
	}
	goodputBonus := 0.0
	if goodput != nil && *goodput > 0 && !math.IsNaN(*goodput) && !math.IsInf(*goodput, 0) {
		goodputBonus = math.Min(1.0, math.Log10(1.0+*goodput/1_000_000.0)/3.0) * 0.25
	}
	v := math.Max(0, 0.75*r+goodputBonus-errPenalty)
	return &v
}

// MaterializeEdgeScores 在分布式锁会话内物化 24h 滑动窗口边缘评分、执行非 AI 自动升降级并清理过期观测行。
func (s *Server) MaterializeEdgeScores(ctx context.Context, now time.Time) error {
	return s.Store.Lock.HoldSession(ctx, edgeScoreLockName, 15*time.Second, func(subCtx context.Context) error {
		return s.materializeEdgeScoresLocked(subCtx, now)
	})
}

func (s *Server) materializeEdgeScoresLocked(subCtx context.Context, now time.Time) error {
	if err := subCtx.Err(); err != nil {
		return err
	}
	th := contracts.DefaultEdgeScoreThresholds()
	nowUTC := now.UTC()
	nowHour := nowUTC.Truncate(time.Hour)
	windowStart := nowHour.Add(-23 * time.Hour)
	retentionCutoff := nowHour.Add(-time.Duration(th.RollupRetentionDays) * 24 * time.Hour)

	pools, err := s.Store.Ent.EdgePool.Query().All(subCtx)
	if err != nil {
		return err
	}
	poolsByID := make(map[int]*ent.EdgePool, len(pools))
	for _, p := range pools {
		poolsByID[p.ID] = p
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(subCtx)
	if err != nil {
		return err
	}
	candsByPool := make(map[int][]*ent.EdgeCandidate)
	for _, cd := range cands {
		candsByPool[cd.PoolID] = append(candsByPool[cd.PoolID], cd)
	}
	edgeNodes, err := s.Store.Ent.Node.Query().
		Where(node.EdgePoolIDNotNil(), node.EdgeModeNEQ(""), node.EdgeModeNEQ("off")).
		Order(node.ByID()).
		All(subCtx)
	if err != nil {
		return err
	}
	enabledNodesByPool := make(map[int][]*ent.Node)
	for _, n := range edgeNodes {
		if hasNodeEdgePool(n) && n.Enabled {
			enabledNodesByPool[*n.EdgePoolID] = append(enabledNodesByPool[*n.EdgePoolID], n)
		}
	}

	rollupRows, err := s.Store.Ent.EdgeObsRollup.Query().
		Where(edgeobsrollup.HourAtGTE(windowStart), edgeobsrollup.HourAtLTE(nowHour)).
		All(subCtx)
	if err != nil {
		return err
	}
	bucketUserRows, err := s.Store.Ent.EdgeBucketUser.Query().
		Where(edgebucketuser.HourAtGTE(windowStart), edgebucketuser.HourAtLTE(nowHour)).
		All(subCtx)
	if err != nil {
		return err
	}
	if err := subCtx.Err(); err != nil {
		return err
	}

	type rawBucketStats struct {
		userHours    map[edgeUserHourKey]uint8 // bit 1 = active, bit 2 = hit
		hcHits       int64
		trafficConns int64
		errCount     int64
		goodputBps   []float64
	}
	data := make(map[edgeScoreNodeCandKey]map[string]*rawBucketStats)
	ensureBucket := func(nk edgeScoreNodeCandKey, bucketID string) *rawBucketStats {
		byBucket := data[nk]
		if byBucket == nil {
			byBucket = make(map[string]*rawBucketStats)
			data[nk] = byBucket
		}
		st := byBucket[bucketID]
		if st == nil {
			st = &rawBucketStats{userHours: make(map[edgeUserHourKey]uint8)}
			byBucket[bucketID] = st
		}
		return st
	}

	for _, n := range edgeNodes {
		if n.EdgePoolID == nil {
			continue
		}
		for _, cd := range candsByPool[*n.EdgePoolID] {
			ensureBucket(edgeScoreNodeCandKey{nodeID: n.ID, code: cd.Code}, netbucket.BucketGlobal)
		}
	}

	for _, u := range bucketUserRows {
		if !u.Offered && !u.Hit {
			continue
		}
		nk := edgeScoreNodeCandKey{nodeID: u.NodeID, code: u.CandidateCode}
		uh := edgeUserHourKey{userID: u.UserID, hourAt: u.HourAt.UTC().Truncate(time.Hour)}
		var mask uint8 = 1
		if u.Hit {
			mask |= 2
		}
		for _, anc := range netbucket.BucketChain(u.BucketID) {
			st := ensureBucket(nk, anc)
			st.userHours[uh] |= mask
		}
	}

	for _, r := range rollupRows {
		nk := edgeScoreNodeCandKey{nodeID: r.NodeID, code: r.CandidateCode}
		var bps float64
		hasBps := r.BytesDown > 0 && r.DurationMs > 0
		if hasBps {
			bps = float64(r.BytesDown) * 8 * 1000 / float64(r.DurationMs)
		}
		for _, anc := range netbucket.BucketChain(r.BucketID) {
			st := ensureBucket(nk, anc)
			st.hcHits += r.HcHits
			st.trafficConns += r.TrafficConns
			st.errCount += r.ErrCount
			if hasBps {
				st.goodputBps = append(st.goodputBps, bps)
			}
		}
	}

	nodePoolMap := make(map[int]*ent.EdgePool, len(edgeNodes))
	for _, n := range edgeNodes {
		if n.EdgePoolID != nil {
			nodePoolMap[n.ID] = poolsByID[*n.EdgePoolID]
		}
	}

	var computed []edgeComputedScore

	for nk, byBucket := range data {
		policy := contracts.DefaultEdgePoolPolicy()
		if p := nodePoolMap[nk.nodeID]; p != nil {
			policy = edgePoolPolicyFromEnt(p)
		}
		minUsers := max(policy.ShadowMinUsers, th.MinDistinctUsers)

		buckets := make([]string, 0, len(byBucket))
		for b := range byBucket {
			buckets = append(buckets, b)
		}
		slices.SortFunc(buckets, func(a, b string) int {
			da, db := bucketDepth(a), bucketDepth(b)
			if da != db {
				return da - db
			}
			return strings.Compare(a, b)
		})

		resolved := make(map[string]edgeComputedScore, len(buckets))
		for _, b := range buckets {
			st := byBucket[b]
			distinctUsersMap := make(map[int]bool, len(st.userHours))
			activeHours := 0
			hitHours := 0
			for uh, mask := range st.userHours {
				distinctUsersMap[uh.userID] = true
				if mask&1 != 0 {
					activeHours++
				}
				if mask&2 != 0 {
					hitHours++
				}
			}
			distinctUsers := len(distinctUsersMap)
			obsSamples := st.trafficConns + st.hcHits
			if st.errCount > obsSamples {
				obsSamples = st.errCount
			}
			var errRate *float64
			if obsSamples > 0 {
				er := math.Min(1.0, float64(st.errCount)/float64(obsSamples))
				errRate = &er
			}
			goodput := medianFloat64(st.goodputBps)

			cs := edgeComputedScore{
				nodeID:            nk.nodeID,
				candidateCode:     nk.code,
				bucketID:          b,
				sourceBucketID:    b,
				distinctUsers:     distinctUsers,
				activeClientHours: activeHours,
				hitClientHours:    hitHours,
				obsSamples:        obsSamples,
				goodputP50Bps:     goodput,
				errRate:           errRate,
			}

			if b == netbucket.BucketGlobal {
				if activeHours > 0 && distinctUsers >= minUsers {
					r := math.Max(0, math.Min(1, float64(hitHours)/float64(activeHours)))
					cs.reachability = &r
					cs.compositeScore = computeCompositeEdgeScore(cs.reachability, cs.goodputP50Bps, cs.errRate)
				}
			} else {
				parentID := netbucket.ParentBucket(b)
				parent, hasParent := resolved[parentID]
				switch {
				case activeHours == 0:
					// 严格禁止在 active==0 时凭 Beta 先验臆造可达率
					cs.reachability = nil
					cs.compositeScore = nil
				case distinctUsers >= minUsers:
					if hasParent && parent.ReachabilitySafe() != nil {
						pr := *parent.ReachabilitySafe()
						prior := th.BetaPriorWeight
						r := math.Max(0, math.Min(1, (float64(hitHours)+prior*pr)/(float64(activeHours)+prior)))
						cs.reachability = &r
						cs.compositeScore = computeCompositeEdgeScore(cs.reachability, cs.goodputP50Bps, cs.errRate)
					} else {
						cs.reachability = nil
						cs.compositeScore = nil
					}
				default:
					// 独立用户不足 minUsers，上卷继承父桶评分与来源
					if hasParent {
						cs.sourceBucketID = parent.sourceBucketID
						cs.reachability = parent.reachability
						if parent.goodputP50Bps != nil {
							cs.goodputP50Bps = parent.goodputP50Bps
						}
						if parent.errRate != nil {
							cs.errRate = parent.errRate
						}
						cs.compositeScore = parent.compositeScore
					}
				}
			}
			resolved[b] = cs
			computed = append(computed, cs)
		}
	}

	// 汇总每个池+候选的全局观察口径，用于评估非 AI 自动晋升/隔离
	type poolCandAggKey struct {
		poolID int
		code   string
	}
	poolCandGlobal := make(map[poolCandAggKey]edgeComputedScore)
	for pID, nodes := range enabledNodesByPool {
		for _, cd := range candsByPool[pID] {
			userHours := make(map[edgeUserHourKey]uint8)
			var hcHits, trafficConns, errCount int64
			for _, n := range nodes {
				if byB := data[edgeScoreNodeCandKey{nodeID: n.ID, code: cd.Code}]; byB != nil {
					if st := byB[netbucket.BucketGlobal]; st != nil {
						for uh, m := range st.userHours {
							userHours[uh] |= m
						}
						hcHits += st.hcHits
						trafficConns += st.trafficConns
						errCount += st.errCount
					}
				}
			}
			distinct := make(map[int]bool, len(userHours))
			activeH, hitH := 0, 0
			for uh, m := range userHours {
				distinct[uh.userID] = true
				if m&1 != 0 {
					activeH++
				}
				if m&2 != 0 {
					hitH++
				}
			}
			obsSamples := trafficConns + hcHits
			if errCount > obsSamples {
				obsSamples = errCount
			}
			var reach, errRate *float64
			policy := edgePoolPolicyFromEnt(poolsByID[pID])
			minUsers := max(policy.ShadowMinUsers, th.MinDistinctUsers)
			if activeH > 0 && len(distinct) >= minUsers {
				rv := math.Max(0, math.Min(1, float64(hitH)/float64(activeH)))
				reach = &rv
			}
			if obsSamples > 0 {
				ev := math.Min(1.0, float64(errCount)/float64(obsSamples))
				errRate = &ev
			}
			poolCandGlobal[poolCandAggKey{poolID: pID, code: cd.Code}] = edgeComputedScore{
				distinctUsers:     len(distinct),
				activeClientHours: activeH,
				hitClientHours:    hitH,
				obsSamples:        obsSamples,
				reachability:      reach,
				errRate:           errRate,
			}
		}
	}

	if err := subCtx.Err(); err != nil {
		return err
	}
	tx, err := s.Store.Ent.Tx(subCtx)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, cs := range computed {
		up := tx.EdgeScore.Create().
			SetNodeID(cs.nodeID).
			SetCandidateCode(cs.candidateCode).
			SetBucketID(cs.bucketID).
			SetSourceBucketID(cs.sourceBucketID).
			SetDistinctUsers(cs.distinctUsers).
			SetActiveClientHours(cs.activeClientHours).
			SetHitClientHours(cs.hitClientHours).
			SetNillableReachability(cs.reachability).
			SetNillableGoodputP50Bps(cs.goodputP50Bps).
			SetNillableErrRate(cs.errRate).
			SetNillableCompositeScore(cs.compositeScore).
			SetComputedAt(nowUTC).
			OnConflictColumns(edgescore.FieldNodeID, edgescore.FieldCandidateCode, edgescore.FieldBucketID).
			UpdateNewValues().
			Update(func(u *ent.EdgeScoreUpsert) {
				if cs.reachability == nil {
					u.ClearReachability()
				}
				if cs.goodputP50Bps == nil {
					u.ClearGoodputP50Bps()
				}
				if cs.errRate == nil {
					u.ClearErrRate()
				}
				if cs.compositeScore == nil {
					u.ClearCompositeScore()
				}
			})
		if err := up.Exec(subCtx); err != nil {
			return err
		}
	}

	var mutatedPools []int
	for pID, nodes := range enabledNodesByPool {
		p := poolsByID[pID]
		if p == nil {
			continue
		}
		policy := edgePoolPolicyFromEnt(p)
		if !policy.AutoPromote && !policy.AutoQuarantine {
			continue
		}
		modes := make([]string, 0, len(nodes))
		for _, n := range nodes {
			modes = append(modes, effectiveEdgeMode(n.EdgeMode))
		}
		activeCount := 0
		for _, cd := range candsByPool[pID] {
			if contracts.EdgeCandidateState(cd.State) == contracts.EdgeCandidateActive {
				activeCount++
			}
		}
		poolChanged := false
		// 先执行自动晋升再评估隔离，同时动态维护 activeCount 防止最后一条 active 被并发隔离。
		for _, cd := range candsByPool[pID] {
			st := contracts.EdgeCandidateState(cd.State)
			if st != contracts.EdgeCandidateShadow {
				continue
			}
			agg := poolCandGlobal[poolCandAggKey{poolID: pID, code: cd.Code}]
			dec := contracts.EvalAutoCandidateTransition(contracts.AutoCandidateTransitionInput{
				State:                 st,
				Policy:                policy,
				Thresholds:            th,
				DistinctUsers:         agg.distinctUsers,
				ActiveClientHours:     agg.activeClientHours,
				ObsSamples:            agg.obsSamples,
				Reachability:          agg.reachability,
				ErrRate:               agg.errRate,
				PoolActiveCount:       activeCount,
				AttachedNodeEdgeModes: modes,
			})
			if dec.ShouldTransition {
				if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, cd.Code, dec.ToState, dec.Reason, "auto:edge-score"); err != nil {
					return err
				}
				if dec.ToState == contracts.EdgeCandidateActive {
					activeCount++
				}
				poolChanged = true
			}
		}
		for _, cd := range candsByPool[pID] {
			st := contracts.EdgeCandidateState(cd.State)
			if st != contracts.EdgeCandidateActive {
				continue
			}
			agg := poolCandGlobal[poolCandAggKey{poolID: pID, code: cd.Code}]
			dec := contracts.EvalAutoCandidateTransition(contracts.AutoCandidateTransitionInput{
				State:                 st,
				Policy:                policy,
				Thresholds:            th,
				DistinctUsers:         agg.distinctUsers,
				ActiveClientHours:     agg.activeClientHours,
				ObsSamples:            agg.obsSamples,
				Reachability:          agg.reachability,
				ErrRate:               agg.errRate,
				PoolActiveCount:       activeCount,
				AttachedNodeEdgeModes: modes,
			})
			if dec.ShouldTransition {
				if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, cd.Code, dec.ToState, dec.Reason, "auto:edge-score"); err != nil {
					return err
				}
				if dec.ToState == contracts.EdgeCandidateQuarantined {
					activeCount--
				}
				poolChanged = true
			}
		}
		if poolChanged {
			mutatedPools = append(mutatedPools, pID)
		}
	}

	if _, err := tx.EdgeObsRollup.Delete().Where(edgeobsrollup.HourAtLT(retentionCutoff)).Exec(subCtx); err != nil {
		return err
	}
	if _, err := tx.EdgeBucketUser.Delete().Where(edgebucketuser.HourAtLT(retentionCutoff)).Exec(subCtx); err != nil {
		return err
	}

	if err := subCtx.Err(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, pID := range mutatedPools {
		if err := s.afterEdgePoolMutation(subCtx, pID); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
	}
	return nil
}

func (c edgeComputedScore) ReachabilitySafe() *float64 {
	return c.reachability
}

func (s *Server) readNodeEdgeGlobalScores(ctx context.Context, nodeIDs []int) (map[int]map[string]*ent.EdgeScore, error) {
	if len(nodeIDs) == 0 {
		return map[int]map[string]*ent.EdgeScore{}, nil
	}
	rows, err := nodeViewRows(nodeIDs, func(ids []int) ([]*ent.EdgeScore, error) {
		return s.Store.Ent.EdgeScore.Query().
			Where(edgescore.NodeIDIn(ids...), edgescore.BucketIDEQ(netbucket.BucketGlobal)).
			All(ctx)
	})
	if err != nil {
		return nil, err
	}
	out := make(map[int]map[string]*ent.EdgeScore, len(nodeIDs))
	for _, sc := range rows {
		if out[sc.NodeID] == nil {
			out[sc.NodeID] = make(map[string]*ent.EdgeScore)
		}
		out[sc.NodeID][sc.CandidateCode] = sc
	}
	return out, nil
}

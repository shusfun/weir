package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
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
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

const edgeScoreLockName = "edge-score"

type edgeNetbucketEntry struct {
	cache  *netbucket.VIndexCache
	pinned bool
}

var edgeNetbucketCaches sync.Map // filepath string -> *edgeNetbucketEntry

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
		if prev, ok := edgeNetbucketCaches.LoadAndDelete(dir); ok {
			if entry := prev.(*edgeNetbucketEntry); entry != nil && !entry.pinned && entry.cache != nil {
				_ = entry.cache.Close()
			}
		}
		return
	}
	edgeNetbucketCaches.Store(dir, &edgeNetbucketEntry{cache: cache, pinned: true})
}

func (s *Server) openNetbucketFromDir(dir string) *netbucket.VIndexCache {
	cache := &netbucket.VIndexCache{}
	v4Path := s.resolveNetbucketFamilyFile(dir, "v4", "ip2region_v4.xdb")
	v6Path := s.resolveNetbucketFamilyFile(dir, "v6", "ip2region_v6.xdb")
	if v4Path != "" || v6Path != "" {
		_, _ = cache.ReloadFamilies(v4Path, v6Path)
	}
	return cache
}

func (s *Server) netbucketCache() *netbucket.VIndexCache {
	if s == nil {
		return nil
	}
	dir := s.netbucketDir()
	if v, ok := edgeNetbucketCaches.Load(dir); ok {
		return v.(*edgeNetbucketEntry).cache
	}
	cache := s.openNetbucketFromDir(dir)
	v4Ready, v6Ready := cache.Ready()
	if !v4Ready && !v6Ready {
		_ = cache.Close()
		return &netbucket.VIndexCache{}
	}
	actual, loaded := edgeNetbucketCaches.LoadOrStore(dir, &edgeNetbucketEntry{cache: cache})
	if loaded {
		_ = cache.Close()
	}
	return actual.(*edgeNetbucketEntry).cache
}

func (s *Server) reloadNetbucketCache() {
	if s == nil {
		return
	}
	dir := s.netbucketDir()
	v4Path := s.resolveNetbucketFamilyFile(dir, "v4", "ip2region_v4.xdb")
	v6Path := s.resolveNetbucketFamilyFile(dir, "v6", "ip2region_v6.xdb")
	if v, ok := edgeNetbucketCaches.Load(dir); ok {
		entry := v.(*edgeNetbucketEntry)
		if entry.pinned || entry.cache == nil {
			return
		}
		_, _ = entry.cache.ReloadFamilies(v4Path, v6Path)
		return
	}
	_ = s.netbucketCache()
}

func (s *Server) closeNetbucketCache() {
	if s == nil {
		return
	}
	dir := s.netbucketDir()
	v, ok := edgeNetbucketCaches.Load(dir)
	if !ok {
		return
	}
	entry := v.(*edgeNetbucketEntry)
	if entry.pinned {
		return
	}
	edgeNetbucketCaches.Delete(dir)
	if entry.cache != nil {
		_ = entry.cache.Close()
	}
}

func (s *Server) netbucketStatus() gin.H {
	v4Ready, v6Ready := false, false
	if cache := s.netbucketCache(); cache != nil {
		v4Ready, v6Ready = cache.Ready()
	}
	status := "not_ready"
	switch {
	case v4Ready && v6Ready:
		status = "ready"
	case v4Ready || v6Ready:
		status = "partial"
	}
	return gin.H{
		"v4_ready": v4Ready,
		"v6_ready": v6Ready,
		"status":   status,
	}
}

func (s *Server) resolveNetbucketFamilyFile(dir, family, stdName string) string {
	p := filepath.Join(dir, stdName)
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p
	}
	if asset, ok := s.netbucketAssetLookupFn()(family); ok && asset.SHA256 != "" {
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
	if b := s.lookupBucketInMemory(clientIP); strings.HasPrefix(b, "cn:") {
		return b
	}
	if l != nil {
		if b := strings.TrimSpace(l.LastBucketID); b != "" && b != netbucket.BucketUnknown {
			return b
		}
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
		hcHits          int64
		trafficConns    int64
		lowGoodputConns int64
		bytesDown       int64
		durationMS      int64
		errCount        int64
	}
	type bucketUserKey struct {
		nodeID   int
		code     string
		bucketID string
		hourAt   time.Time
		userID   int
	}
	type linkBucketUpdate struct {
		bucketID     string
		prevBucketID string
		hourAt       time.Time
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
		acc.lowGoodputConns += max(0, rep.LowGoodputConns)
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
					linkBuckets[l.ID] = linkBucketUpdate{bucketID: bucketID, prevBucketID: l.LastBucketID, hourAt: hourAt}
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
				SetLowGoodputConns(acc.lowGoodputConns).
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
				AddLowGoodputConns(acc.lowGoodputConns).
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
			if upd.prevBucketID == upd.bucketID {
				continue
			}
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
		c.JSON(200, gin.H{"scores": []gin.H{}, "candidates": []gin.H{}})
		return
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDEQ(poolID)).
		Select(
			edgecandidate.FieldID,
			edgecandidate.FieldCode,
			edgecandidate.FieldAddr,
			edgecandidate.FieldPort,
			edgecandidate.FieldLabel,
			edgecandidate.FieldState,
			edgecandidate.FieldPriority,
		).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_scores_failed", err)
		return
	}
	candCodes := make([]string, 0, len(cands))
	for _, cd := range cands {
		candCodes = append(candCodes, cd.Code)
	}
	if len(candCodes) == 0 {
		c.JSON(200, gin.H{"scores": []gin.H{}, "candidates": []gin.H{}})
		return
	}
	q := s.Store.Ent.EdgeScore.Query().
		Where(
			edgescore.NodeIDIn(nodeIDs...),
			edgescore.CandidateCodeIn(candCodes...),
			edgescore.ComputedAtGTE(time.Now().UTC().Add(-edgeScoreMaxAge)),
		).
		Order(edgescore.ByNodeID(), edgescore.ByCandidateCode(), edgescore.ByBucketID())
	if filterBucket != "" {
		q = q.Where(edgescore.BucketIDEQ(filterBucket))
	}
	rows, err := q.All(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_scores_failed", err)
		return
	}
	scoredCodes := make(map[string]struct{}, len(rows))
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		scoredCodes[r.CandidateCode] = struct{}{}
		proj := projectEdgeScore(r, false)
		items = append(items, gin.H{
			"node_id":                 r.NodeID,
			"candidate_code":          r.CandidateCode,
			"bucket_id":               r.BucketID,
			"source_bucket_id":        proj.SourceBucketID,
			"distinct_users":          r.DistinctUsers,
			"k_anon_ready":            proj.KAnonReady,
			"active_client_hours":     r.ActiveClientHours,
			"hit_client_hours":        r.HitClientHours,
			"traffic_conns":           proj.TrafficConns,
			"reachability":            proj.Reachability,
			"goodput_p50_bps":         proj.GoodputP50Bps,
			"low_goodput_ratio":       proj.LowGoodputRatio,
			"err_rate":                proj.ErrRate,
			"local_probe_ok_rate":     proj.LocalProbeOKRate,
			"local_probe_goodput_bps": proj.LocalProbeGoodputBps,
			"origin_check_ok":         proj.OriginCheckOK,
			"composite_score":         proj.CompositeScore,
			"computed_at":             r.ComputedAt,
		})
	}
	chartCandidates := make([]gin.H, 0, len(scoredCodes))
	for _, cd := range cands {
		if _, ok := scoredCodes[cd.Code]; !ok {
			continue
		}
		chartCandidates = append(chartCandidates, gin.H{
			"code":  cd.Code,
			"addr":  cd.Addr,
			"port":  cd.Port,
			"label": cd.Label,
			"state": contracts.EdgeCandidateState(cd.State),
		})
	}
	c.JSON(200, gin.H{"scores": items, "candidates": chartCandidates})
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
	nodeID               int
	candidateCode        string
	bucketID             string
	sourceBucketID       string
	sourceDistinctUsers  int
	distinctUsers        int
	kAnonReady           bool
	activeClientHours    int
	hitClientHours       int
	trafficConns         int64
	obsSamples           int64
	reachability         *float64
	goodputP50Bps        *float64
	lowGoodputRatio      *float64
	errRate              *float64
	localProbeOKRate     *float64
	localProbeGoodputBps *float64
	originCheckOK        *bool
	compositeScore       *float64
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

func computeCompositeEdgeScore(reach, goodput, errRate *float64, minGoodputBps int64, lowGoodputRatio *float64) *float64 {
	if reach == nil || math.IsNaN(*reach) || math.IsInf(*reach, 0) {
		return nil
	}
	r := math.Max(0, math.Min(1, *reach))
	errPenalty := 0.0
	if errRate != nil && !math.IsNaN(*errRate) && !math.IsInf(*errRate, 0) {
		errPenalty = math.Max(0, math.Min(1, *errRate)) * 0.5
	}
	goodputBonus := 0.0
	goodputPenalty := 0.0
	if goodput != nil && !math.IsNaN(*goodput) && !math.IsInf(*goodput, 0) && *goodput >= 0 {
		if *goodput > 0 {
			goodputBonus = math.Min(1.0, math.Log10(1.0+*goodput/contracts.GoodputScoreRefBytesPerSec)/3.0) * 0.25
		}
		if minGoodputBps > 0 && *goodput < float64(minGoodputBps) {
			deficit := 1.0 - (*goodput / float64(minGoodputBps))
			goodputPenalty += math.Max(0, math.Min(1, deficit)) * 0.20
		}
	}
	if lowGoodputRatio != nil && !math.IsNaN(*lowGoodputRatio) && !math.IsInf(*lowGoodputRatio, 0) && *lowGoodputRatio > 0 {
		goodputPenalty += math.Min(1.0, *lowGoodputRatio) * 0.25
	}
	v := math.Max(0, math.Min(1.0, 0.75*r+goodputBonus-errPenalty-goodputPenalty))
	return &v
}

const edgeNoSpareAlertPrefix = "edge-no-spare:"

func edgeNoSpareAlertKey(poolID int) string {
	return edgeNoSpareAlertPrefix + itoa(poolID)
}

type edgeNoSpareAlertPayload struct {
	PoolID        int       `json:"pool_id"`
	PoolName      string    `json:"pool_name"`
	CandidateCode string    `json:"candidate_code"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (s *Server) markEdgeNoSpareAlert(ctx context.Context, pool *ent.EdgePool, candCode string) {
	if s == nil || s.Store == nil || s.Store.KV == nil || pool == nil || pool.ID <= 0 {
		return
	}
	raw, err := json.Marshal(edgeNoSpareAlertPayload{
		PoolID:        pool.ID,
		PoolName:      pool.Name,
		CandidateCode: candCode,
		UpdatedAt:     time.Now().UTC(),
	})
	if err != nil { // json-err-tolerated: best-effort alert persistence; caller proceeds without blocking pool scoring
		slog.WarnContext(ctx, "encode edge-no-spare alert failed", "pool_id", pool.ID, "err", sanitizeReasonError(err))
		return
	}
	ok, kvErr := s.Store.KV.SetNX(ctx, edgeNoSpareAlertKey(pool.ID), string(raw), 7*24*time.Hour)
	if kvErr != nil {
		slog.Warn("mark edge-no-spare alert failed", "pool_id", pool.ID, "err", sanitizeReasonError(kvErr))
		return
	}
	if ok {
		_, _ = s.Store.Ent.Audit.Create().
			SetActor(0).
			SetAction("edge_pool.no_spare_alert").
			SetTarget("edge_pool:" + itoa(pool.ID)).
			SetResult("warn").
			SetDetail(map[string]any{"candidate_code": candCode}).
			Save(ctx)
		s.notifyConsole("notices", "")
	}
}

func (s *Server) clearEdgeNoSpareAlert(ctx context.Context, poolID int) {
	if s == nil || s.Store == nil || s.Store.KV == nil || poolID <= 0 {
		return
	}
	key := edgeNoSpareAlertKey(poolID)
	// 先只读检查存在性，避免 SQLite 在无告警时每 5 分钟空开写事务。
	_, present, getErr := s.Store.KV.Get(ctx, key)
	if getErr != nil {
		slog.Warn("check edge-no-spare alert failed", "pool_id", poolID, "err", sanitizeReasonError(getErr))
		return
	}
	if !present {
		return
	}
	_, existed, err := s.Store.KV.GetDel(ctx, key)
	if err != nil {
		slog.Warn("clear edge-no-spare alert failed", "pool_id", poolID, "err", sanitizeReasonError(err))
		return
	}
	if existed {
		_, _ = s.Store.Ent.Audit.Create().
			SetActor(0).
			SetAction("edge_pool.no_spare_recovered").
			SetTarget("edge_pool:" + itoa(poolID)).
			SetResult("ok").
			Save(ctx)
		s.notifyConsole("notices", "")
	}
}

func (s *Server) activeEdgeNoSpareAlerts(ctx context.Context) []edgeNoSpareAlertPayload {
	if s == nil || s.Store == nil || s.Store.KV == nil || s.Store.Ent == nil {
		return nil
	}
	pools, err := s.Store.Ent.EdgePool.Query().Select(edgepool.FieldID, edgepool.FieldName).Order(edgepool.ByID()).All(ctx)
	if err != nil {
		return nil
	}
	var out []edgeNoSpareAlertPayload
	for _, p := range pools {
		raw, ok, err := s.Store.KV.Get(ctx, edgeNoSpareAlertKey(p.ID))
		if err != nil || !ok {
			continue
		}
		item := edgeNoSpareAlertPayload{PoolID: p.ID, PoolName: p.Name}
		if err := json.Unmarshal([]byte(raw), &item); err != nil { // json-err-tolerated: skip corrupt alert payload rather than emitting incomplete item
			slog.WarnContext(ctx, "decode edge-no-spare alert failed", "pool_id", p.ID, "err", sanitizeReasonError(err))
			continue
		}
		if item.PoolName == "" {
			item.PoolName = p.Name
		}
		out = append(out, item)
	}
	return out
}

type edgeProbeAgg struct {
	localTotal           int
	localOK              int
	localGoodputBps      []float64
	localProbeOKRate     *float64
	localProbeGoodputBps *float64
	originCheckOK        *bool
}

type edgeHourStats struct {
	trafficConns    int64
	lowGoodputConns int64
	bytesDown       int64
	durationMS      int64
}

func consecutiveBadGoodputWindows(hours map[time.Time]*edgeHourStats, minGoodputBps int64) int {
	if minGoodputBps <= 0 || len(hours) == 0 {
		return 0
	}
	var latest time.Time
	hasAny := false
	for h, st := range hours {
		if st == nil || (st.trafficConns <= 0 && (st.bytesDown <= 0 || st.durationMS <= 0)) {
			continue
		}
		if !hasAny || h.After(latest) {
			latest = h
			hasAny = true
		}
	}
	if !hasAny {
		return 0
	}
	streak := 0
	for h := latest; ; h = h.Add(-time.Hour) {
		st := hours[h]
		if st == nil || (st.trafficConns <= 0 && (st.bytesDown <= 0 || st.durationMS <= 0)) {
			break
		}
		bad := false
		if st.bytesDown > 0 && st.durationMS > 0 {
			bps := float64(st.bytesDown) * 1000.0 / float64(st.durationMS)
			if bps < float64(minGoodputBps) {
				bad = true
			}
		}
		if !bad && st.trafficConns > 0 && float64(st.lowGoodputConns)/float64(st.trafficConns) >= 0.6 {
			bad = true
		}
		if !bad {
			break
		}
		streak++
	}
	return streak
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
	probeWindowStart := nowUTC.Add(-24 * time.Hour)
	retention, err := s.retentionPolicy(subCtx)
	if err != nil {
		return err
	}
	retentionCutoff := nowHour.AddDate(0, 0, -retention.Policy.DailyDays)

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
	enabledNodeByID := make(map[int]*ent.Node)
	for _, n := range edgeNodes {
		if hasNodeEdgePool(n) && n.Enabled {
			enabledNodesByPool[*n.EdgePoolID] = append(enabledNodesByPool[*n.EdgePoolID], n)
			enabledNodeByID[n.ID] = n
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
	probeRows, err := s.Store.Ent.EdgeProbeSample.Query().
		Where(edgeprobesample.AtGTE(probeWindowStart)).
		Order(edgeprobesample.ByAt(), edgeprobesample.ByID()).
		All(subCtx)
	if err != nil {
		return err
	}
	if err := subCtx.Err(); err != nil {
		return err
	}

	validNodeCand := make(map[edgeScoreNodeCandKey]bool)
	for _, n := range edgeNodes {
		if n.EdgePoolID == nil {
			continue
		}
		for _, cd := range candsByPool[*n.EdgePoolID] {
			validNodeCand[edgeScoreNodeCandKey{nodeID: n.ID, code: strings.ToLower(strings.TrimSpace(cd.Code))}] = true
		}
	}

	probeStats := make(map[edgeScoreNodeCandKey]*edgeProbeAgg)
	for _, pr := range probeRows {
		if pr.Stage == "route_pending" || (pr.Stage == "http" && (pr.HTTPStatus == 403 || pr.HTTPStatus == 404)) {
			continue
		}
		nk := edgeScoreNodeCandKey{nodeID: pr.NodeID, code: strings.ToLower(strings.TrimSpace(pr.CandidateCode))}
		if !validNodeCand[nk] {
			continue
		}
		pa := probeStats[nk]
		if pa == nil {
			pa = &edgeProbeAgg{}
			probeStats[nk] = pa
		}
		switch pr.Vantage {
		case edgeprobesample.VantageLocalScout:
			pa.localTotal++
			if pr.Ok {
				pa.localOK++
				if pr.Bytes > 0 && pr.DurationMs > 0 {
					pa.localGoodputBps = append(pa.localGoodputBps, float64(pr.Bytes)*1000.0/float64(pr.DurationMs))
				}
			}
		case edgeprobesample.VantageOverseasGate, edgeprobesample.VantageCenter:
			v := pr.Ok
			pa.originCheckOK = &v
		}
	}
	for _, pa := range probeStats {
		if pa.localTotal > 0 {
			rate := float64(pa.localOK) / float64(pa.localTotal)
			pa.localProbeOKRate = &rate
		}
		pa.localProbeGoodputBps = medianFloat64(pa.localGoodputBps)
	}

	type rawBucketStats struct {
		userHours       map[edgeUserHourKey]uint8 // bit 1 = active, bit 2 = hit
		hcHits          int64
		trafficConns    int64
		lowGoodputConns int64
		errCount        int64
		goodputBps      []float64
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
		nk := edgeScoreNodeCandKey{nodeID: u.NodeID, code: strings.ToLower(strings.TrimSpace(u.CandidateCode))}
		if !validNodeCand[nk] {
			continue
		}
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

	type poolCandAggKey struct {
		poolID int
		code   string
	}
	poolCandHours := make(map[poolCandAggKey]map[time.Time]*edgeHourStats)
	for _, r := range rollupRows {
		code := strings.ToLower(strings.TrimSpace(r.CandidateCode))
		nk := edgeScoreNodeCandKey{nodeID: r.NodeID, code: code}
		if !validNodeCand[nk] {
			continue
		}
		var bps float64
		hasBps := r.BytesDown > 0 && r.DurationMs > 0
		if hasBps {
			bps = float64(r.BytesDown) * 1000.0 / float64(r.DurationMs)
		}
		for _, anc := range netbucket.BucketChain(r.BucketID) {
			st := ensureBucket(nk, anc)
			st.hcHits += r.HcHits
			st.trafficConns += r.TrafficConns
			st.lowGoodputConns += max(0, r.LowGoodputConns)
			st.errCount += r.ErrCount
			if hasBps {
				st.goodputBps = append(st.goodputBps, bps)
			}
		}
		if n := enabledNodeByID[r.NodeID]; n != nil && n.EdgePoolID != nil {
			pk := poolCandAggKey{poolID: *n.EdgePoolID, code: code}
			byH := poolCandHours[pk]
			if byH == nil {
				byH = make(map[time.Time]*edgeHourStats)
				poolCandHours[pk] = byH
			}
			hourAt := r.HourAt.UTC().Truncate(time.Hour)
			hs := byH[hourAt]
			if hs == nil {
				hs = &edgeHourStats{}
				byH[hourAt] = hs
			}
			hs.trafficConns += r.TrafficConns
			hs.lowGoodputConns += max(0, r.LowGoodputConns)
			hs.bytesDown += r.BytesDown
			hs.durationMS += r.DurationMs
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
		minUsers := max(1, policy.MinUsers)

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

		pa := probeStats[nk]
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
			var lowGoodputRatio *float64
			if st.trafficConns > 0 {
				lgr := math.Max(0.0, math.Min(1.0, float64(st.lowGoodputConns)/float64(st.trafficConns)))
				lowGoodputRatio = &lgr
			}

			cs := edgeComputedScore{
				nodeID:              nk.nodeID,
				candidateCode:       nk.code,
				bucketID:            b,
				sourceBucketID:      b,
				sourceDistinctUsers: distinctUsers,
				distinctUsers:       distinctUsers,
				kAnonReady:          distinctUsers >= th.MinDistinctUsers,
				activeClientHours:   activeHours,
				hitClientHours:      hitHours,
				trafficConns:        st.trafficConns,
				obsSamples:          obsSamples,
				goodputP50Bps:       goodput,
				lowGoodputRatio:     lowGoodputRatio,
				errRate:             errRate,
			}
			if pa != nil && b == netbucket.BucketGlobal {
				cs.localProbeOKRate = pa.localProbeOKRate
				cs.localProbeGoodputBps = pa.localProbeGoodputBps
				cs.originCheckOK = pa.originCheckOK
			}

			if b == netbucket.BucketGlobal {
				if activeHours > 0 && distinctUsers >= minUsers {
					r := math.Max(0, math.Min(1, float64(hitHours)/float64(activeHours)))
					cs.reachability = &r
					cs.compositeScore = computeCompositeEdgeScore(cs.reachability, cs.goodputP50Bps, cs.errRate, policy.MinGoodputBps, cs.lowGoodputRatio)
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
						cs.compositeScore = computeCompositeEdgeScore(cs.reachability, cs.goodputP50Bps, cs.errRate, policy.MinGoodputBps, cs.lowGoodputRatio)
					} else {
						cs.reachability = nil
						cs.compositeScore = nil
					}
				default:
					// 独立用户不足 minUsers，上卷继承父桶评分、来源与实际 sourceDistinctUsers（用于 k_anon_ready）
					if hasParent {
						cs.sourceBucketID = parent.sourceBucketID
						cs.sourceDistinctUsers = parent.sourceDistinctUsers
						cs.kAnonReady = cs.sourceDistinctUsers >= th.MinDistinctUsers
						cs.reachability = parent.reachability
						cs.goodputP50Bps = parent.goodputP50Bps
						cs.lowGoodputRatio = parent.lowGoodputRatio
						cs.errRate = parent.errRate
						cs.trafficConns = parent.trafficConns
						cs.compositeScore = parent.compositeScore
					}
				}
			}
			resolved[b] = cs
			computed = append(computed, cs)
		}
	}

	// 汇总每个池+候选的全局观察口径与主动 Local Scout 口径，用于评估非 AI 自动晋升/隔离与替换
	type poolCandGlobalState struct {
		score                 edgeComputedScore
		consecutiveBadWindows int
		localProbeOKRate      *float64
		localProbeGoodputBps  *float64
		originCheckOK         *bool
	}
	poolCandGlobal := make(map[poolCandAggKey]poolCandGlobalState)
	for pID, nodes := range enabledNodesByPool {
		policy := edgePoolPolicyFromEnt(poolsByID[pID])
		minUsers := max(1, policy.MinUsers)
		for _, cd := range candsByPool[pID] {
			userHours := make(map[edgeUserHourKey]uint8)
			var hcHits, trafficConns, lowGoodputConns, errCount int64
			var goodputSamples []float64
			var localOKSum, localTotalSum int
			var localGoodputSamples []float64
			var originOKCount, originTotal int
			for _, n := range nodes {
				nk := edgeScoreNodeCandKey{nodeID: n.ID, code: cd.Code}
				if byB := data[nk]; byB != nil {
					if st := byB[netbucket.BucketGlobal]; st != nil {
						for uh, m := range st.userHours {
							userHours[uh] |= m
						}
						hcHits += st.hcHits
						trafficConns += st.trafficConns
						lowGoodputConns += st.lowGoodputConns
						errCount += st.errCount
						goodputSamples = append(goodputSamples, st.goodputBps...)
					}
				}
				if pa := probeStats[nk]; pa != nil {
					localOKSum += pa.localOK
					localTotalSum += pa.localTotal
					localGoodputSamples = append(localGoodputSamples, pa.localGoodputBps...)
					if pa.originCheckOK != nil {
						originTotal++
						if *pa.originCheckOK {
							originOKCount++
						}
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
			var reach, errRate, goodput, lowGoodputRatio, composite *float64
			if activeH > 0 && len(distinct) >= minUsers {
				rv := math.Max(0, math.Min(1, float64(hitH)/float64(activeH)))
				reach = &rv
			}
			if obsSamples > 0 {
				ev := math.Min(1.0, float64(errCount)/float64(obsSamples))
				errRate = &ev
			}
			goodput = medianFloat64(goodputSamples)
			if trafficConns > 0 {
				lgr := math.Max(0.0, math.Min(1.0, float64(lowGoodputConns)/float64(trafficConns)))
				lowGoodputRatio = &lgr
			}
			composite = computeCompositeEdgeScore(reach, goodput, errRate, policy.MinGoodputBps, lowGoodputRatio)

			var localOKRate *float64
			if localTotalSum > 0 {
				r := float64(localOKSum) / float64(localTotalSum)
				localOKRate = &r
			}
			var originOK *bool
			if originTotal > 0 {
				v := originOKCount*2 >= originTotal
				originOK = &v
			}
			pk := poolCandAggKey{poolID: pID, code: cd.Code}
			poolCandGlobal[pk] = poolCandGlobalState{
				score: edgeComputedScore{
					distinctUsers:     len(distinct),
					activeClientHours: activeH,
					hitClientHours:    hitH,
					trafficConns:      trafficConns,
					obsSamples:        obsSamples,
					reachability:      reach,
					goodputP50Bps:     goodput,
					lowGoodputRatio:   lowGoodputRatio,
					errRate:           errRate,
					compositeScore:    composite,
				},
				consecutiveBadWindows: consecutiveBadGoodputWindows(poolCandHours[pk], policy.MinGoodputBps),
				localProbeOKRate:      localOKRate,
				localProbeGoodputBps:  medianFloat64(localGoodputSamples),
				originCheckOK:         originOK,
			}
		}
	}

	if err := subCtx.Err(); err != nil {
		return err
	}
	// 先读取现有评分并对比变更，避免空闲周期无条件全量重写 edge_scores 与空开写事务。
	type edgeScoreRowKey struct {
		nodeID        int
		candidateCode string
		bucketID      string
	}
	existingScores, err := s.Store.Ent.EdgeScore.Query().All(subCtx)
	if err != nil {
		return err
	}
	existingByKey := make(map[edgeScoreRowKey]*ent.EdgeScore, len(existingScores))
	for _, r := range existingScores {
		existingByKey[edgeScoreRowKey{nodeID: r.NodeID, candidateCode: r.CandidateCode, bucketID: r.BucketID}] = r
	}
	boolPtrEqual := func(a, b *bool) bool {
		if a == nil && b == nil {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		return *a == *b
	}
	scoreUnchanged := func(cur *ent.EdgeScore, cs edgeComputedScore) bool {
		if cur == nil {
			return false
		}
		if nowUTC.Sub(cur.ComputedAt) >= edgeScoreMaxAge/2 {
			return false
		}
		return cur.SourceBucketID == cs.sourceBucketID &&
			cur.DistinctUsers == cs.distinctUsers &&
			cur.KAnonReady == cs.kAnonReady &&
			cur.ActiveClientHours == cs.activeClientHours &&
			cur.HitClientHours == cs.hitClientHours &&
			cur.TrafficConns == cs.trafficConns &&
			floatPtrEqual(cur.Reachability, cs.reachability) &&
			floatPtrEqual(cur.GoodputP50Bps, cs.goodputP50Bps) &&
			floatPtrEqual(cur.LowGoodputRatio, cs.lowGoodputRatio) &&
			floatPtrEqual(cur.ErrRate, cs.errRate) &&
			floatPtrEqual(cur.LocalProbeOkRate, cs.localProbeOKRate) &&
			floatPtrEqual(cur.LocalProbeGoodputBps, cs.localProbeGoodputBps) &&
			boolPtrEqual(cur.OriginCheckOk, cs.originCheckOK) &&
			floatPtrEqual(cur.CompositeScore, cs.compositeScore)
	}
	seenScoreKeys := make(map[edgeScoreRowKey]struct{}, len(computed))
	toUpsert := make([]edgeComputedScore, 0, len(computed))
	for _, cs := range computed {
		sk := edgeScoreRowKey{nodeID: cs.nodeID, candidateCode: cs.candidateCode, bucketID: cs.bucketID}
		seenScoreKeys[sk] = struct{}{}
		if scoreUnchanged(existingByKey[sk], cs) {
			continue
		}
		toUpsert = append(toUpsert, cs)
	}
	var staleScoreIDs []int
	for sk, r := range existingByKey {
		if _, ok := seenScoreKeys[sk]; !ok {
			staleScoreIDs = append(staleScoreIDs, r.ID)
		}
	}

	batch := s.pruneBatchSize()
	rollupIDs, err := s.Store.Ent.EdgeObsRollup.Query().Where(edgeobsrollup.HourAtLT(retentionCutoff)).Order(ent.Asc(edgeobsrollup.FieldID)).Limit(batch).IDs(subCtx)
	if err != nil {
		return err
	}
	userIDs, err := s.Store.Ent.EdgeBucketUser.Query().Where(edgebucketuser.HourAtLT(retentionCutoff)).Order(ent.Asc(edgebucketuser.FieldID)).Limit(batch).IDs(subCtx)
	if err != nil {
		return err
	}
	probeIDs, err := s.Store.Ent.EdgeProbeSample.Query().Where(edgeprobesample.AtLT(retentionCutoff)).Order(ent.Asc(edgeprobesample.FieldID)).Limit(batch).IDs(subCtx)
	if err != nil {
		return err
	}

	tx, err := s.Store.Ent.Tx(subCtx)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, cs := range toUpsert {
		up := tx.EdgeScore.Create().
			SetNodeID(cs.nodeID).
			SetCandidateCode(cs.candidateCode).
			SetBucketID(cs.bucketID).
			SetSourceBucketID(cs.sourceBucketID).
			SetDistinctUsers(cs.distinctUsers).
			SetKAnonReady(cs.kAnonReady).
			SetActiveClientHours(cs.activeClientHours).
			SetHitClientHours(cs.hitClientHours).
			SetTrafficConns(cs.trafficConns).
			SetNillableReachability(cs.reachability).
			SetNillableGoodputP50Bps(cs.goodputP50Bps).
			SetNillableLowGoodputRatio(cs.lowGoodputRatio).
			SetNillableErrRate(cs.errRate).
			SetNillableLocalProbeOkRate(cs.localProbeOKRate).
			SetNillableLocalProbeGoodputBps(cs.localProbeGoodputBps).
			SetNillableOriginCheckOk(cs.originCheckOK).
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
				if cs.lowGoodputRatio == nil {
					u.ClearLowGoodputRatio()
				}
				if cs.errRate == nil {
					u.ClearErrRate()
				}
				if cs.localProbeOKRate == nil {
					u.ClearLocalProbeOkRate()
				}
				if cs.localProbeGoodputBps == nil {
					u.ClearLocalProbeGoodputBps()
				}
				if cs.originCheckOK == nil {
					u.ClearOriginCheckOk()
				}
				if cs.compositeScore == nil {
					u.ClearCompositeScore()
				}
			})
		if err := up.Exec(subCtx); err != nil {
			return err
		}
	}

	if len(staleScoreIDs) > 0 {
		if _, err := tx.EdgeScore.Delete().Where(edgescore.IDIn(staleScoreIDs...)).Exec(subCtx); err != nil {
			return err
		}
	}

	var mutatedPools []int
	poolNoSpareAlert := make(map[int]string)
	for pID, nodes := range enabledNodesByPool {
		p := poolsByID[pID]
		if p == nil {
			continue
		}
		policy := edgePoolPolicyFromEnt(p)
		if !policy.AutoAdoptProbed && !policy.AutoPromote && !policy.AutoQuarantine {
			continue
		}
		minUsers := max(1, policy.MinUsers)
		modes := make([]string, 0, len(nodes))
		for _, n := range nodes {
			modes = append(modes, effectiveAutoTransitionEdgeMode(n))
		}
		candStates := make(map[string]contracts.EdgeCandidateState, len(candsByPool[pID]))
		activeCount := 0
		shadowCount := 0
		for _, cd := range candsByPool[pID] {
			st := contracts.EdgeCandidateState(cd.State)
			candStates[cd.Code] = st
			if st == contracts.EdgeCandidateActive {
				activeCount++
			} else if st == contracts.EdgeCandidateShadow {
				shadowCount++
			}
		}
		poolChanged := false
		// 先执行自动晋升再评估隔离，同时动态维护 activeCount 防止最后一条 active 被并发隔离。
		for _, cd := range candsByPool[pID] {
			st := candStates[cd.Code]
			if st != contracts.EdgeCandidateShadow {
				continue
			}
			gst := poolCandGlobal[poolCandAggKey{poolID: pID, code: cd.Code}]
			agg := gst.score
			dec := contracts.EvalAutoCandidateTransition(contracts.AutoCandidateTransitionInput{
				State:                 st,
				Policy:                policy,
				Thresholds:            th,
				DistinctUsers:         agg.distinctUsers,
				ActiveClientHours:     agg.activeClientHours,
				ObsSamples:            agg.obsSamples,
				TrafficConns:          agg.trafficConns,
				Reachability:          agg.reachability,
				GoodputP50Bps:         agg.goodputP50Bps,
				LowGoodputRatio:       agg.lowGoodputRatio,
				ErrRate:               agg.errRate,
				ConsecutiveBadWindows: gst.consecutiveBadWindows,
				PoolActiveCount:       activeCount,
				AttachedNodeEdgeModes: modes,
			})
			if dec.ShouldTransition {
				if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, cd.Code, dec.ToState, dec.Reason, "auto:edge-score"); err != nil {
					return err
				}
				candStates[cd.Code] = dec.ToState
				if dec.ToState == contracts.EdgeCandidateActive {
					activeCount++
					shadowCount--
				}
				poolChanged = true
			}
		}
		for _, cd := range candsByPool[pID] {
			st := candStates[cd.Code]
			if st != contracts.EdgeCandidateActive {
				continue
			}
			gst := poolCandGlobal[poolCandAggKey{poolID: pID, code: cd.Code}]
			agg := gst.score
			evalIn := contracts.AutoCandidateTransitionInput{
				State:                 st,
				Policy:                policy,
				Thresholds:            th,
				DistinctUsers:         agg.distinctUsers,
				ActiveClientHours:     agg.activeClientHours,
				ObsSamples:            agg.obsSamples,
				TrafficConns:          agg.trafficConns,
				Reachability:          agg.reachability,
				GoodputP50Bps:         agg.goodputP50Bps,
				LowGoodputRatio:       agg.lowGoodputRatio,
				ErrRate:               agg.errRate,
				ConsecutiveBadWindows: gst.consecutiveBadWindows,
				PoolActiveCount:       activeCount,
				AttachedNodeEdgeModes: modes,
			}
			dec := contracts.EvalAutoCandidateTransition(evalIn)
			if dec.ShouldTransition {
				if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, cd.Code, dec.ToState, dec.Reason, "auto:edge-score"); err != nil {
					return err
				}
				candStates[cd.Code] = dec.ToState
				if dec.ToState == contracts.EdgeCandidateQuarantined {
					activeCount--
				}
				poolChanged = true
				continue
			}
			if dec.Reason == "no_spare_active" {
				if !policy.AutoPromote {
					if _, exists := poolNoSpareAlert[pID]; !exists {
						poolNoSpareAlert[pID] = cd.Code
					}
					continue
				}
				// 仅剩一条 active 且触及隔离：先在同事务内晋升健康 shadow 备胎，再隔离旧 active。
				var best *ent.EdgeCandidate
				var bestComposite, bestProbeRate float64
				for _, sc := range candsByPool[pID] {
					if candStates[sc.Code] != contracts.EdgeCandidateShadow {
						continue
					}
					sgst := poolCandGlobal[poolCandAggKey{poolID: pID, code: sc.Code}]
					sagg := sgst.score
					// 排除任何处于劣化口径的备胎。
					if sagg.reachability != nil && sagg.activeClientHours >= th.QuarantineMinObsSamples && *sagg.reachability < th.QuarantineReachability {
						continue
					}
					if sagg.errRate != nil && sagg.obsSamples >= int64(th.QuarantineMinObsSamples) && *sagg.errRate > th.QuarantineMaxErrRate {
						continue
					}
					if policy.MinGoodputBps > 0 && sagg.trafficConns >= int64(th.QuarantineMinObsSamples) && sgst.consecutiveBadWindows >= 2 {
						if (sagg.goodputP50Bps != nil && *sagg.goodputP50Bps < float64(policy.MinGoodputBps)) ||
							(sagg.lowGoodputRatio != nil && *sagg.lowGoodputRatio >= 0.6) {
							continue
						}
					}
					// 必须具备正向健康证据：被动达标，或 local_scout 实测达标。
					passiveHealthy := sagg.distinctUsers >= minUsers &&
						sagg.activeClientHours > 0 &&
						sagg.obsSamples >= int64(th.QuarantineMinObsSamples) &&
						sagg.reachability != nil && *sagg.reachability >= th.PromoteMinReachability &&
						sagg.errRate != nil && *sagg.errRate <= th.PromoteMaxErrRate &&
						(policy.MinGoodputBps <= 0 ||
							((sagg.goodputP50Bps == nil || *sagg.goodputP50Bps >= float64(policy.MinGoodputBps)) &&
								(sagg.lowGoodputRatio == nil || *sagg.lowGoodputRatio < 0.6)))
					scoutHealthy := sgst.localProbeOKRate != nil && *sgst.localProbeOKRate >= 0.8 &&
						(policy.MinGoodputBps <= 0 || sgst.localProbeGoodputBps == nil || *sgst.localProbeGoodputBps >= float64(policy.MinGoodputBps))
					if !passiveHealthy && !scoutHealthy {
						continue
					}
					compScore := 0.0
					if sagg.compositeScore != nil {
						compScore = *sagg.compositeScore
					}
					probeRate := 0.0
					if sgst.localProbeOKRate != nil {
						probeRate = *sgst.localProbeOKRate
					}
					if best == nil || compScore > bestComposite ||
						(compScore == bestComposite && probeRate > bestProbeRate) ||
						(compScore == bestComposite && probeRate == bestProbeRate &&
							(sc.Priority < best.Priority || (sc.Priority == best.Priority && sc.ID < best.ID))) {
						best = sc
						bestComposite = compScore
						bestProbeRate = probeRate
					}
				}
				if best == nil {
					if _, exists := poolNoSpareAlert[pID]; !exists {
						poolNoSpareAlert[pID] = cd.Code
					}
					continue
				}
				if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, best.Code, contracts.EdgeCandidateActive, "auto_promote_replacement", "auto:edge-score"); err != nil {
					return err
				}
				candStates[best.Code] = contracts.EdgeCandidateActive
				activeCount++
				shadowCount--
				evalIn.PoolActiveCount = activeCount
				qDec := contracts.EvalAutoCandidateTransition(evalIn)
				if qDec.ShouldTransition {
					if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, cd.Code, qDec.ToState, qDec.Reason, "auto:edge-score"); err != nil {
						return err
					}
					candStates[cd.Code] = qDec.ToState
					activeCount--
				}
				poolChanged = true
			}
		}
		if policy.AutoAdoptProbed {
			shadowCap := max(policy.TopK*2, 6)
			for _, cd := range candsByPool[pID] {
				if shadowCount >= shadowCap {
					break
				}
				if candStates[cd.Code] != contracts.EdgeCandidateProposed {
					continue
				}
				gst := poolCandGlobal[poolCandAggKey{poolID: pID, code: cd.Code}]
				localFailed := gst.localProbeOKRate != nil && *gst.localProbeOKRate < 0.5
				localHealthy := gst.localProbeOKRate != nil && *gst.localProbeOKRate >= 0.5
				originHealthy := gst.originCheckOK != nil && *gst.originCheckOK
				if localFailed || (!localHealthy && !(gst.localProbeOKRate == nil && originHealthy)) {
					continue
				}
				if _, err := transitionCandidateStateTx(subCtx, tx, pID, 0, cd.Code, contracts.EdgeCandidateShadow, "auto_adopt_probed", "auto:edge-probe"); err != nil {
					return err
				}
				candStates[cd.Code] = contracts.EdgeCandidateShadow
				shadowCount++
				poolChanged = true
			}
		}
		if poolChanged {
			mutatedPools = append(mutatedPools, pID)
		}
	}

	if len(rollupIDs) > 0 {
		if _, err = tx.EdgeObsRollup.Delete().Where(edgeobsrollup.IDIn(rollupIDs...), edgeobsrollup.HourAtLT(retentionCutoff)).Exec(subCtx); err != nil {
			return err
		}
	}
	if len(userIDs) > 0 {
		if _, err = tx.EdgeBucketUser.Delete().Where(edgebucketuser.IDIn(userIDs...), edgebucketuser.HourAtLT(retentionCutoff)).Exec(subCtx); err != nil {
			return err
		}
	}
	if len(probeIDs) > 0 {
		if _, err = tx.EdgeProbeSample.Delete().Where(edgeprobesample.IDIn(probeIDs...), edgeprobesample.AtLT(retentionCutoff)).Exec(subCtx); err != nil {
			return err
		}
	}

	if err := subCtx.Err(); err != nil {
		return err
	}
	if len(toUpsert) > 0 || len(staleScoreIDs) > 0 || len(mutatedPools) > 0 || len(rollupIDs) > 0 || len(userIDs) > 0 || len(probeIDs) > 0 {
		if err := tx.Commit(); err != nil {
			return err
		}
	} else {
		_ = tx.Rollback()
	}
	for _, pID := range mutatedPools {
		if err := s.afterEdgePoolMutation(subCtx, pID); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
	}
	for _, p := range pools {
		if badCode, hasAlert := poolNoSpareAlert[p.ID]; hasAlert {
			s.markEdgeNoSpareAlert(subCtx, p, badCode)
		} else {
			s.clearEdgeNoSpareAlert(subCtx, p.ID)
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
	cutoff := time.Now().UTC().Add(-edgeScoreMaxAge)
	rows, err := nodeViewRows(nodeIDs, func(ids []int) ([]*ent.EdgeScore, error) {
		return s.Store.Ent.EdgeScore.Query().
			Where(
				edgescore.NodeIDIn(ids...),
				edgescore.BucketIDEQ(netbucket.BucketGlobal),
				edgescore.ComputedAtGTE(cutoff),
			).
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

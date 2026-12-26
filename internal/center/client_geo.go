package center

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

// agentGeoIPManifest 返回中心已校验就绪的静态 .mmdb.gz 分发资产清单；拒绝 scout。
func (s *Server) agentGeoIPManifest(c *gin.Context) {
	if gateFrom(c).Role == gate.RoleScout {
		failure(c, http.StatusForbidden, "scout_geoip_disabled")
		return
	}
	db, ok := s.geoDB().(interface {
		Manifest() contracts.GeoIPManifest
	})
	if !ok {
		c.JSON(http.StatusOK, contracts.GeoIPManifest{Ready: false})
		return
	}
	c.JSON(http.StatusOK, db.Manifest())
}

// agentGeoIPAsset 静态分发已校验的 .mmdb.gz 文件（复用 distScopeGeoIP 并发 2 限流与 Range 续传）；拒绝 scout。
func (s *Server) agentGeoIPAsset(c *gin.Context) {
	if gateFrom(c).Role == gate.RoleScout {
		failure(c, http.StatusForbidden, "scout_geoip_disabled")
		return
	}
	kind := c.Param("kind")
	if kind != "city" && kind != "asn" {
		failure(c, http.StatusNotFound, "geoip_asset_not_found")
		return
	}
	db, ok := s.geoDB().(interface {
		OpenCompressed(string) (*os.File, contracts.GeoIPAssetMeta, error)
	})
	if !ok {
		failure(c, http.StatusServiceUnavailable, "geoip_unavailable")
		return
	}
	s.distributeContentScope(c, distScopeGeoIP, func(context.Context) (*os.File, error) {
		f, meta, err := db.OpenCompressed(kind)
		if err != nil {
			failure(c, http.StatusNotFound, "geoip_asset_not_ready")
			return nil, nil
		}
		c.Header("X-GeoIP-GZ-SHA256", meta.GZSHA256)
		c.Header("X-GeoIP-Raw-SHA256", meta.RawSHA256)
		c.Header("ETag", `"sha256:`+meta.GZSHA256+`"`)
		return f, nil
	})
}

// validateClientGeoSamples 对上报样本执行按 source 的严格格式、IP 禁止与归属校验。
// allowTruncatedXray 仅在 /agent/live 且 rep.GeoTruncated == true（foldClientGeoLevel2 折叠清空了 StatsKey）时为 true。
// 返回待跳过（如内部探测 tag）后的有效样本切片；若校验失败返回非空 errorCode 与 HTTP 状态码。
func (s *Server) validateClientGeoSamples(ctx context.Context, gateID int, samples []contracts.ClientGeoSample, now time.Time, allowTruncatedXray bool) ([]contracts.ClientGeoSample, int, string) {
	if len(samples) == 0 {
		return nil, 0, ""
	}
	maxLastSeen := now.Add(5 * time.Minute)
	nodeIDSet := make(map[int]bool)
	statsKeyNode := make(map[string]int) // stats_key -> node_id
	linkTagSet := make(map[string]bool)

	valid := make([]contracts.ClientGeoSample, 0, len(samples))
	for _, sm := range samples {
		if err := sm.Validate(); err != nil {
			if err.Error() == "invalid_client_geo_key" {
				return nil, http.StatusBadRequest, "invalid_client_geo_key"
			}
			return nil, http.StatusBadRequest, "invalid_client_geo_sample"
		}
		if sm.LastSeen.After(maxLastSeen) {
			return nil, http.StatusBadRequest, "invalid_client_geo_sample"
		}
		switch sm.Source {
		case contracts.ClientGeoSourceXray:
			if (!allowTruncatedXray && sm.StatsKey == "") || sm.BytesKnown || sm.Up != 0 || sm.Down != 0 || sm.LinkTag != "" || sm.Colo != "" || sm.LowGoodput != 0 {
				return nil, http.StatusBadRequest, "invalid_client_geo_sample"
			}
		case contracts.ClientGeoSourceSingBox:
			if sm.LinkTag != "" || sm.Colo != "" || sm.LowGoodput != 0 {
				return nil, http.StatusBadRequest, "invalid_client_geo_sample"
			}
		case contracts.ClientGeoSourceEdgeFront:
			if sm.StatsKey != "" {
				return nil, http.StatusBadRequest, "invalid_client_geo_sample"
			}
			if sm.LinkTag == contracts.EdgeInternalProbeLinkTag {
				// 内部探活流量不计入客户端位置（Gate 侧已过滤，中心再兜底跳过）。
				continue
			}
		default:
			return nil, http.StatusBadRequest, "invalid_client_geo_sample"
		}
		nid := int(sm.NodeID)
		nodeIDSet[nid] = true
		if sm.StatsKey != "" {
			if prev, ok := statsKeyNode[sm.StatsKey]; ok && prev != nid {
				return nil, http.StatusForbidden, "stats_key_not_owned"
			}
			statsKeyNode[sm.StatsKey] = nid
		}
		if sm.LinkTag != "" {
			linkTagSet[sm.LinkTag] = true
		}
		valid = append(valid, sm)
	}

	if len(nodeIDSet) > 0 {
		nodeIDs := make([]int, 0, len(nodeIDSet))
		for id := range nodeIDSet {
			nodeIDs = append(nodeIDs, id)
		}
		ownedCount, err := s.Store.Ent.Node.Query().
			Where(node.IDIn(nodeIDs...), node.GateIDEQ(gateID)).
			Count(ctx)
		if err != nil {
			return nil, http.StatusInternalServerError, "client_geo_query_failed"
		}
		if ownedCount != len(nodeIDs) {
			return nil, http.StatusForbidden, "node_not_owned"
		}
	}

	if len(statsKeyNode) > 0 {
		keys := make([]string, 0, len(statsKeyNode))
		for k := range statsKeyNode {
			keys = append(keys, k)
		}
		creds, err := s.Store.Ent.Credential.Query().
			Where(credential.StatsKeyIn(keys...), credential.InternalEQ(false), credential.ProbeParentIDIsNil()).
			Select(credential.FieldStatsKey, credential.FieldNodeID).
			All(ctx)
		if err != nil {
			return nil, http.StatusInternalServerError, "client_geo_query_failed"
		}
		found := make(map[string]int, len(creds))
		for _, cr := range creds {
			found[cr.StatsKey] = cr.NodeID
		}
		for k, wantNode := range statsKeyNode {
			gotNode, ok := found[k]
			if !ok {
				return nil, http.StatusBadRequest, "unknown_stats_key"
			}
			if gotNode != wantNode {
				return nil, http.StatusForbidden, "stats_key_not_owned"
			}
		}
	}

	if len(linkTagSet) > 0 {
		tags := make([]string, 0, len(linkTagSet))
		for t := range linkTagSet {
			tags = append(tags, t)
		}
		rows, err := s.Store.Ent.Link.Query().
			Where(link.EdgeLinkTagIn(tags...)).
			Select(link.FieldEdgeLinkTag).
			All(ctx)
		if err != nil {
			return nil, http.StatusInternalServerError, "client_geo_query_failed"
		}
		found := make(map[string]bool, len(rows))
		for _, l := range rows {
			if l.EdgeLinkTag != nil {
				found[*l.EdgeLinkTag] = true
			}
		}
		for _, t := range tags {
			if !found[t] {
				return nil, http.StatusBadRequest, "unknown_edge_link_tag"
			}
		}
	}

	return valid, 0, ""
}

// agentClientGeo 接收 Gate 30 秒批次上报的客户端位置增量，校验后合并写入 ClientGeoMinute（空闲零写入）。
func (s *Server) agentClientGeo(c *gin.Context) {
	g := gateFrom(c)
	ctx := c.Request.Context()
	var windowMS int64
	var sampleCount, acceptedCount int
	var droppedCount int64
	var errCode string
	finish := operationStage(ctx, "center.client_geo.ingest",
		"gate_id", g.ID,
		"window_ms", stageValue(func() slog.Value { return slog.Int64Value(windowMS) }),
		"samples", stageValue(func() slog.Value { return slog.Int64Value(int64(sampleCount)) }),
		"accepted", stageValue(func() slog.Value { return slog.Int64Value(int64(acceptedCount)) }),
		"dropped", stageValue(func() slog.Value { return slog.Int64Value(droppedCount) }),
		"error_code", stageValue(func() slog.Value { return slog.StringValue(errCode) }),
	)
	var spanErr error
	defer func() { finish(spanErr) }()

	if g.Role == gate.RoleScout {
		errCode = "scout_cannot_report_client_geo"
		spanErr = fmt.Errorf("%s", errCode)
		failure(c, http.StatusForbidden, errCode)
		return
	}
	var batch contracts.ClientGeoBatch
	if !bind(c, &batch) {
		errCode = "invalid_request"
		spanErr = fmt.Errorf("%s", errCode)
		return
	}
	windowMS = batch.WindowMS
	sampleCount = len(batch.Samples)
	droppedCount = batch.Dropped

	if int(batch.GateID) != g.ID {
		errCode = "gate_id_mismatch"
		spanErr = fmt.Errorf("%s", errCode)
		failure(c, http.StatusForbidden, errCode)
		return
	}
	if err := batch.Validate(); err != nil {
		errCode = err.Error()
		spanErr = err
		failure(c, http.StatusBadRequest, errCode)
		return
	}
	valid, status, code := s.validateClientGeoSamples(ctx, g.ID, batch.Samples, time.Now().UTC(), false)
	if code != "" {
		errCode = code
		spanErr = fmt.Errorf("%s", code)
		if status >= 500 {
			failInternal(c, status, code, spanErr)
		} else {
			failure(c, status, code)
		}
		return
	}
	// 空闲零写入：无有效样本时不开启写事务。
	if len(valid) == 0 {
		c.JSON(http.StatusOK, gin.H{"ok": true, "accepted": 0, "dropped": batch.Dropped})
		return
	}

	type mergeKey struct {
		nodeID   int
		source   string
		via      string
		statsKey string
		linkTag  string
		geoKey   string
		colo     string
		bucketAt time.Time
	}
	merged := make(map[mergeKey]*store.ClientGeoMinuteRow, len(valid))
	for _, sm := range valid {
		bucketAt := sm.LastSeen.UTC().Truncate(time.Minute)
		geoKey := sm.Geo.Key()
		mk := mergeKey{
			nodeID:   int(sm.NodeID),
			source:   sm.Source,
			via:      sm.Via,
			statsKey: sm.StatsKey,
			linkTag:  sm.LinkTag,
			geoKey:   geoKey,
			colo:     sm.Colo,
			bucketAt: bucketAt,
		}
		row, exists := merged[mk]
		if !exists {
			r := &store.ClientGeoMinuteRow{
				GateID:      g.ID,
				NodeID:      int(sm.NodeID),
				Source:      sm.Source,
				Via:         sm.Via,
				StatsKey:    sm.StatsKey,
				LinkTag:     sm.LinkTag,
				GeoKey:      geoKey,
				Country:     sm.Geo.Country,
				Subdivision: sm.Geo.Subdivision,
				City:        sm.Geo.City,
				CityName:    sm.Geo.CityName,
				Lat:         copyFloatPtr(sm.Geo.Lat),
				Lon:         copyFloatPtr(sm.Geo.Lon),
				ASN:         int64(sm.Geo.ASN),
				Org:         sm.Geo.Org,
				Province:    sm.Geo.Province,
				Carrier:     sm.Geo.Carrier,
				Colo:        sm.Colo,
				BucketAt:    bucketAt,
				ClientsMax:  sm.Clients,
				BytesKnown:  sm.BytesKnown,
				Up:          sm.Up,
				Down:        sm.Down,
				Errors:      sm.Errors,
				LowGoodput:  sm.LowGoodput,
				LastSeenAt:  sm.LastSeen.UTC(),
			}
			merged[mk] = r
			continue
		}
		if sm.Clients > row.ClientsMax {
			row.ClientsMax = sm.Clients
		}
		row.BytesKnown = row.BytesKnown || sm.BytesKnown
		row.Up += sm.Up
		row.Down += sm.Down
		row.Errors += sm.Errors
		row.LowGoodput += sm.LowGoodput
		if sm.LastSeen.UTC().After(row.LastSeenAt) {
			row.LastSeenAt = sm.LastSeen.UTC()
		}
		if row.CityName == "" && sm.Geo.CityName != "" {
			row.CityName = sm.Geo.CityName
		}
		if row.Lat == nil && sm.Geo.Lat != nil {
			row.Lat = copyFloatPtr(sm.Geo.Lat)
		}
		if row.Lon == nil && sm.Geo.Lon != nil {
			row.Lon = copyFloatPtr(sm.Geo.Lon)
		}
		if row.Org == "" && sm.Geo.Org != "" {
			row.Org = sm.Geo.Org
		}
	}

	rows := make([]store.ClientGeoMinuteRow, 0, len(merged))
	for _, r := range merged {
		rows = append(rows, *r)
	}
	if err := s.Store.UpsertClientGeoMinutes(ctx, rows); err != nil {
		errCode = "client_geo_save_failed"
		spanErr = err
		failInternal(c, http.StatusInternalServerError, errCode, err)
		return
	}
	acceptedCount = len(valid)
	c.JSON(http.StatusOK, gin.H{"ok": true, "accepted": acceptedCount, "dropped": batch.Dropped})
}

// pruneClientGeoMinutes 按保留策略 DetailDays（默认 7 天）执行有界多批清理过期客户端位置分钟记录。
func (s *Server) pruneClientGeoMinutes(ctx context.Context, now time.Time) (err error) {
	var deleted int
	var cutoffDays int
	var errCode string
	finish := operationStage(ctx, "center.client_geo.prune",
		"deleted", stageValue(func() slog.Value { return slog.Int64Value(int64(deleted)) }),
		"cutoff_days", stageValue(func() slog.Value { return slog.Int64Value(int64(cutoffDays)) }),
		"error_code", stageValue(func() slog.Value { return slog.StringValue(errCode) }),
	)
	defer func() { finish(err) }()

	doc, err := s.retentionPolicy(ctx)
	if err != nil {
		errCode = "client_geo_retention_unavailable"
		return err
	}
	cutoffDays = doc.Policy.DetailDays
	cutoff := now.UTC().AddDate(0, 0, -cutoffDays)
	deleted, err = pruneInBatches(ctx, s.pruneBatchSize(), func(ctx context.Context, limit int) (int, error) {
		ids, qerr := s.Store.Ent.ClientGeoMinute.Query().
			Where(clientgeominute.BucketAtLT(cutoff)).
			Order(clientgeominute.ByBucketAt()).
			Limit(limit).
			IDs(ctx)
		if qerr != nil {
			errCode = "client_geo_prune_query_failed"
			return 0, qerr
		}
		if len(ids) == 0 {
			return 0, nil
		}
		n, derr := s.Store.Ent.ClientGeoMinute.Delete().
			Where(clientgeominute.IDIn(ids...), clientgeominute.BucketAtLT(cutoff)).
			Exec(ctx)
		if derr != nil {
			errCode = "client_geo_prune_delete_failed"
			return 0, derr
		}
		return n, nil
	})
	return err
}

type geoIdentityInfo struct {
	linkID int
	link   string
	userID int
	user   string
}

type geoResolver struct {
	byStatsKey    map[string]geoIdentityInfo
	byLinkTag     map[string]geoIdentityInfo
	possibleLinks map[int][]mapPossibleLink // node_id -> authorized links
	exitByNode    map[int]string
}

func (s *Server) buildGeoResolver(ctx context.Context, m *linkMap, nodes map[int]*ent.Node, creds []*ent.Credential, links map[int]*ent.Link, users map[int]*ent.User) *geoResolver {
	r := &geoResolver{
		byStatsKey:    make(map[string]geoIdentityInfo, len(creds)),
		byLinkTag:     make(map[string]geoIdentityInfo, len(links)),
		possibleLinks: make(map[int][]mapPossibleLink),
		exitByNode:    make(map[int]string, len(m.Paths)),
	}
	for _, p := range m.Paths {
		if r.exitByNode[p.NodeID] == "" {
			r.exitByNode[p.NodeID] = p.ExitID
		}
	}
	seenNodeLink := make(map[[2]int]bool)
	for _, cr := range creds {
		if cr.UserID == nil {
			continue
		}
		u := users[*cr.UserID]
		if u == nil {
			continue
		}
		info := geoIdentityInfo{
			userID: u.ID,
			user:   firstNonEmpty(u.Name, u.Email),
		}
		if cr.LinkID != nil {
			if l := links[*cr.LinkID]; l != nil {
				info.linkID = l.ID
				info.link = firstNonEmpty(l.Name, "链接 #"+itoa(l.ID))
			}
		}
		if cr.StatsKey != "" {
			r.byStatsKey[cr.StatsKey] = info
		}
		if info.linkID > 0 {
			key := [2]int{cr.NodeID, info.linkID}
			if !seenNodeLink[key] {
				seenNodeLink[key] = true
				r.possibleLinks[cr.NodeID] = append(r.possibleLinks[cr.NodeID], mapPossibleLink{
					ID:     info.linkID,
					Name:   info.link,
					UserID: info.userID,
					User:   info.user,
				})
			}
		}
	}
	for _, l := range links {
		if l == nil || l.EdgeLinkTag == nil || *l.EdgeLinkTag == "" {
			continue
		}
		u := users[l.UserID]
		if u == nil {
			continue
		}
		r.byLinkTag[*l.EdgeLinkTag] = geoIdentityInfo{
			linkID: l.ID,
			link:   firstNonEmpty(l.Name, "链接 #"+itoa(l.ID)),
			userID: u.ID,
			user:   firstNonEmpty(u.Name, u.Email),
		}
	}
	// 如果部分 LinkTag 尚未在 creds 对应的 links map 里，补查 DB 保证管理员下钻归属完整。
	if m.Admin {
		for nid := range r.possibleLinks {
			sort.Slice(r.possibleLinks[nid], func(i, j int) bool {
				return r.possibleLinks[nid][i].ID < r.possibleLinks[nid][j].ID
			})
		}
	}
	_ = ctx
	_ = nodes
	return r
}

func (s *Server) lookupMissingLinkTags(ctx context.Context, r *geoResolver, tags []string) error {
	var missing []string
	seen := make(map[string]bool)
	for _, t := range tags {
		if t == "" || seen[t] {
			continue
		}
		if _, ok := r.byLinkTag[t]; !ok {
			seen[t] = true
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	rows, err := s.Store.Ent.Link.Query().Where(link.EdgeLinkTagIn(missing...)).All(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	uids := make([]int, 0, len(rows))
	for _, l := range rows {
		uids = append(uids, l.UserID)
	}
	urows, err := s.Store.Ent.User.Query().Where(user.IDIn(uids...)).All(ctx)
	if err != nil {
		return err
	}
	umap := make(map[int]*ent.User, len(urows))
	for _, u := range urows {
		umap[u.ID] = u
	}
	for _, l := range rows {
		if l.EdgeLinkTag == nil || *l.EdgeLinkTag == "" {
			continue
		}
		u := umap[l.UserID]
		if u == nil {
			continue
		}
		r.byLinkTag[*l.EdgeLinkTag] = geoIdentityInfo{
			linkID: l.ID,
			link:   firstNonEmpty(l.Name, "链接 #"+itoa(l.ID)),
			userID: u.ID,
			user:   firstNonEmpty(u.Name, u.Email),
		}
	}
	return nil
}

func clientPlaceID(scope string, linkID, gateID, nodeID int, via, geoKey string) string {
	if scope == "link" && linkID > 0 {
		return fmt.Sprintf("link:%d:g:%d:n:%d:v:%s:%s", linkID, gateID, nodeID, via, geoKey)
	}
	return fmt.Sprintf("node:%d:g:%d:v:%s:%s", nodeID, gateID, via, geoKey)
}

func (r *geoResolver) resolveIdentity(statsKey, linkTag string) (geoIdentityInfo, bool) {
	if statsKey != "" {
		info, ok := r.byStatsKey[statsKey]
		return info, ok
	}
	if linkTag != "" {
		info, ok := r.byLinkTag[linkTag]
		return info, ok
	}
	return geoIdentityInfo{}, false
}

// buildClientPlacesFromLive 把某台 Gate 的实时位置样本映射为面向 viewer 脱敏的 mapClientPlace。
func buildClientPlacesFromLive(samples []liveGeoSample, admin bool, viewer int, res *geoResolver, gateID int) (places []mapClientPlace, unknown int, nodeScoped int) {
	type placeAcc struct {
		p        mapClientPlace
		conns    int64
		rateSum  float64
		hasRate  bool
		errs     int64
		lowGP    int64
		lastSeen time.Time
	}
	byID := make(map[string]*placeAcc)
	for _, sm := range samples {
		if sm.geo.Country == "" {
			if admin {
				unknown += int(sm.clients)
			}
			continue
		}
		info, identified := res.resolveIdentity(sm.statsKey, sm.linkTag)
		scope := "node"
		if identified && info.linkID > 0 {
			scope = "link"
		}
		// 普通用户硬边界：彻底排除无归属样本（xray 折叠空 StatsKey / sing-box 空 StatsKey / edgefront direct）及他人样本。
		if !admin {
			if scope != "link" || info.userID != viewer {
				continue
			}
		}
		if scope == "node" {
			nodeScoped++
		}
		id := clientPlaceID(scope, info.linkID, gateID, sm.nodeID, sm.via, sm.geoKey)
		acc, ok := byID[id]
		if !ok {
			p := mapClientPlace{
				ID:          id,
				Scope:       scope,
				GateID:      gateID,
				NodeID:      sm.nodeID,
				ExitID:      res.exitByNode[sm.nodeID],
				Via:         sm.via,
				Country:     sm.geo.Country,
				CountryName: countryDisplayName(sm.geo.Country),
				City:        firstNonEmpty(sm.geo.CityName, sm.geo.City),
				Lat:         copyFloatPtr(sm.geo.Lat),
				Lon:         copyFloatPtr(sm.geo.Lon),
				RateSplit:   "unsplit",
				LastSeenAt:  sm.lastSeen.UTC().Format(time.RFC3339),
			}
			if scope == "link" {
				lid, uid := info.linkID, info.userID
				p.LinkID, p.Link = &lid, info.link
				p.UserID, p.User = &uid, info.user
			} else if admin {
				p.PossibleLinks = res.possibleLinks[sm.nodeID]
			}
			if admin {
				if sm.geo.ASN > 0 {
					asn := sm.geo.ASN
					p.ASN = &asn
				}
				p.Org = sm.geo.Org
				p.Carrier = sm.geo.Carrier
				p.Province = sm.geo.Province
				p.Colo = sm.colo
			}
			acc = &placeAcc{p: p, lastSeen: sm.lastSeen}
			byID[id] = acc
		}
		if sm.clients > acc.conns {
			acc.conns = sm.clients
		}
		if sm.rateSplit == "exact" && sm.rate != nil {
			acc.rateSum += *sm.rate
			acc.hasRate = true
		}
		acc.errs += sm.errors
		acc.lowGP += sm.lowGoodput
		if sm.lastSeen.After(acc.lastSeen) {
			acc.lastSeen = sm.lastSeen
			acc.p.LastSeenAt = sm.lastSeen.UTC().Format(time.RFC3339)
			if admin && sm.colo != "" {
				acc.p.Colo = sm.colo
			}
		}
	}
	places = make([]mapClientPlace, 0, len(byID))
	for _, acc := range byID {
		c := acc.conns
		acc.p.Conns = &c
		if acc.hasRate {
			r := acc.rateSum
			acc.p.Rate = &r
			acc.p.RateSplit = "exact"
		}
		if acc.errs > 0 {
			e := acc.errs
			acc.p.Errors = &e
		}
		if acc.lowGP > 0 {
			lg := acc.lowGP
			acc.p.LowGoodput = &lg
		}
		places = append(places, acc.p)
	}
	sort.Slice(places, func(i, j int) bool { return places[i].ID < places[j].ID })
	return places, unknown, nodeScoped
}

// buildLiveClientPlaceDeltas 为 SSE 末帧生成面向 viewer 脱敏的增量与覆盖状态。
func buildLiveClientPlaceDeltas(samples []liveGeoSample, covs []contracts.ClientGeoCoverage, m *linkMap, res *geoResolver, gateID int, viewer int) ([]mapClientPlaceLiveDelta, []contracts.ClientGeoCoverage) {
	places, _, _ := buildClientPlacesFromLive(samples, m.Admin, viewer, res, gateID)
	var deltas []mapClientPlaceLiveDelta
	if len(places) > 0 {
		deltas = make([]mapClientPlaceLiveDelta, 0, len(places))
		for _, p := range places {
			deltas = append(deltas, mapClientPlaceLiveDelta{
				ID:         p.ID,
				Conns:      p.Conns,
				Rate:       p.Rate,
				RateSplit:  p.RateSplit,
				Errors:     p.Errors,
				LowGoodput: p.LowGoodput,
				LastSeenAt: p.LastSeenAt,
			})
		}
	}
	allowedNodes := map[int]bool{}
	for _, g := range m.Gates {
		if g.ID == gateID {
			for _, n := range g.Nodes {
				allowedNodes[n.ID] = true
			}
		}
	}
	var outCov []contracts.ClientGeoCoverage
	for _, cov := range covs {
		if m.Admin || cov.NodeID == 0 || allowedNodes[int(cov.NodeID)] {
			outCov = append(outCov, cov)
		}
	}
	return deltas, outCov
}

// populateClientPlaces 为 linkMap 填充指定时间窗（live / 1h / 24h）的 ClientPlaces 与 GeoCoverage。
func (s *Server) populateClientPlaces(ctx context.Context, m *linkMap, viewer int, rng string, nodes map[int]*ent.Node, creds []*ent.Credential, links map[int]*ent.Link, users map[int]*ent.User) (err error) {
	var unknownCount, nodeScopedCount int
	var placeCount int
	var errCode string
	finish := operationStage(ctx, "center.linkmap.client_places",
		"range", rng,
		"admin", m.Admin,
		"count", stageValue(func() slog.Value { return slog.Int64Value(int64(placeCount)) }),
		"unknown_count", stageValue(func() slog.Value { return slog.Int64Value(int64(unknownCount)) }),
		"node_scoped_count", stageValue(func() slog.Value { return slog.Int64Value(int64(nodeScopedCount)) }),
		"error_code", stageValue(func() slog.Value { return slog.StringValue(errCode) }),
	)
	defer func() { finish(err) }()

	res := s.buildGeoResolver(ctx, m, nodes, creds, links, users)
	m.index.geoRes = res
	m.index.viewer = viewer
	now := time.Now().UTC()

	allowedNodes := map[int]bool{}
	for _, g := range m.Gates {
		for _, n := range g.Nodes {
			allowedNodes[n.ID] = true
		}
	}
	seenCov := map[string]bool{}
	addCov := func(cov contracts.ClientGeoCoverage) {
		k := cov.Source + ":" + itoa(int(cov.NodeID)) + ":" + cov.Status
		if seenCov[k] {
			return
		}
		seenCov[k] = true
		m.GeoCoverage = append(m.GeoCoverage, cov)
	}

	if rng == "live" {
		for _, gid := range m.liveGates() {
			samples, covs := s.live.geoSnapshot(gid, now)
			if len(samples) > 0 {
				var tags []string
				for _, sm := range samples {
					if sm.linkTag != "" {
						tags = append(tags, sm.linkTag)
					}
				}
				if err = s.lookupMissingLinkTags(ctx, res, tags); err != nil {
					errCode = "link_tag_lookup_failed"
					return err
				}
				ps, unk, ns := buildClientPlacesFromLive(samples, m.Admin, viewer, res, gid)
				m.ClientPlaces = append(m.ClientPlaces, ps...)
				unknownCount += unk
				nodeScopedCount += ns
			}
			for _, cov := range covs {
				if m.Admin || cov.NodeID == 0 || allowedNodes[int(cov.NodeID)] {
					addCov(cov)
				}
			}
		}
	} else {
		window := time.Hour
		if rng == "24h" {
			window = 24 * time.Hour
		}
		cutoff := now.Add(-window).Truncate(time.Minute)
		q := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.BucketAtGTE(cutoff))
		if !m.Admin {
			var myKeys, myTags []string
			for k, info := range res.byStatsKey {
				if info.userID == viewer {
					myKeys = append(myKeys, k)
				}
			}
			for t, info := range res.byLinkTag {
				if info.userID == viewer {
					myTags = append(myTags, t)
				}
			}
			if len(myKeys) == 0 && len(myTags) == 0 {
				q = nil
			} else if len(myKeys) > 0 && len(myTags) > 0 {
				q = q.Where(clientgeominute.Or(
					clientgeominute.StatsKeyIn(myKeys...),
					clientgeominute.LinkTagIn(myTags...),
				))
			} else if len(myKeys) > 0 {
				q = q.Where(clientgeominute.StatsKeyIn(myKeys...))
			} else {
				q = q.Where(clientgeominute.LinkTagIn(myTags...))
			}
		}
		if q != nil {
			rows, qerr := q.All(ctx)
			if qerr != nil {
				errCode = "client_geo_query_failed"
				return qerr
			}
			var tags []string
			for _, row := range rows {
				if row.LinkTag != "" {
					tags = append(tags, row.LinkTag)
				}
			}
			if err = s.lookupMissingLinkTags(ctx, res, tags); err != nil {
				errCode = "link_tag_lookup_failed"
				return err
			}
			ps, unk, ns := aggregateClientGeoRows(rows, window.Seconds(), m.Admin, viewer, res)
			m.ClientPlaces = ps
			unknownCount += unk
			nodeScopedCount += ns
		}
	}

	// 普通用户覆盖提示：说明 sing-box 与 edgefront 直连节点暂不支持按个人拆分位置（R-14）。
	if !m.Admin {
		for nid := range allowedNodes {
			n := nodes[nid]
			if n == nil {
				continue
			}
			if n.Kernel == "sing-box" {
				addCov(contracts.ClientGeoCoverage{
					Source: contracts.ClientGeoSourceSingBox,
					NodeID: int64(n.ID),
					Status: contracts.ClientGeoCoverageUnsupportedProtocol,
					Reason: "sing-box 节点暂不支持按个人拆分位置",
				})
			}
			if n.EdgeMode == "edge+direct" {
				addCov(contracts.ClientGeoCoverage{
					Source: contracts.ClientGeoSourceEdgeFront,
					NodeID: int64(n.ID),
					Status: contracts.ClientGeoCoverageUnsupportedProtocol,
					Reason: "直连入口暂不支持按个人拆分位置",
				})
			}
		}
	}

	m.ClientPlacesUnknown = unknownCount
	placeCount = len(m.ClientPlaces)
	return nil
}

func aggregateClientGeoRows(rows []*ent.ClientGeoMinute, windowSecs float64, admin bool, viewer int, res *geoResolver) (places []mapClientPlace, unknown int, nodeScoped int) {
	type placeAcc struct {
		p          mapClientPlace
		conns      int64
		bytesKnown bool
		bytesSum   int64
		errs       int64
		lowGP      int64
		lastSeen   time.Time
	}
	byID := make(map[string]*placeAcc)
	for _, row := range rows {
		if row.Country == "" {
			if admin {
				unknown += int(row.ClientsMax)
			}
			continue
		}
		info, identified := res.resolveIdentity(row.StatsKey, row.LinkTag)
		scope := "node"
		if identified && info.linkID > 0 {
			scope = "link"
		}
		if !admin {
			if scope != "link" || info.userID != viewer {
				continue
			}
		}
		if scope == "node" {
			nodeScoped++
		}
		id := clientPlaceID(scope, info.linkID, row.GateID, row.NodeID, row.Via, row.GeoKey)
		acc, ok := byID[id]
		if !ok {
			p := mapClientPlace{
				ID:          id,
				Scope:       scope,
				GateID:      row.GateID,
				NodeID:      row.NodeID,
				ExitID:      res.exitByNode[row.NodeID],
				Via:         row.Via,
				Country:     row.Country,
				CountryName: countryDisplayName(row.Country),
				City:        firstNonEmpty(row.CityName, row.City),
				Lat:         copyFloatPtr(row.Lat),
				Lon:         copyFloatPtr(row.Lon),
				RateSplit:   "unsplit",
				LastSeenAt:  row.LastSeenAt.UTC().Format(time.RFC3339),
			}
			if scope == "link" {
				lid, uid := info.linkID, info.userID
				p.LinkID, p.Link = &lid, info.link
				p.UserID, p.User = &uid, info.user
			} else if admin {
				p.PossibleLinks = res.possibleLinks[row.NodeID]
			}
			if admin {
				if row.Asn > 0 {
					asn := uint32(row.Asn)
					p.ASN = &asn
				}
				p.Org = row.Org
				p.Carrier = row.Carrier
				p.Province = row.Province
				p.Colo = row.Colo
			}
			acc = &placeAcc{p: p, lastSeen: row.LastSeenAt}
			byID[id] = acc
		}
		if row.ClientsMax > acc.conns {
			acc.conns = row.ClientsMax
		}
		if row.BytesKnown {
			acc.bytesKnown = true
			acc.bytesSum += row.Up + row.Down
		}
		acc.errs += row.Errors
		acc.lowGP += row.LowGoodput
		if row.LastSeenAt.After(acc.lastSeen) {
			acc.lastSeen = row.LastSeenAt
			acc.p.LastSeenAt = row.LastSeenAt.UTC().Format(time.RFC3339)
			if admin && row.Colo != "" {
				acc.p.Colo = row.Colo
			}
		}
	}
	places = make([]mapClientPlace, 0, len(byID))
	for _, acc := range byID {
		c := acc.conns
		acc.p.Conns = &c
		if acc.bytesKnown {
			b := acc.bytesSum
			acc.p.Bytes = &b
			acc.p.RateSplit = "exact"
			if windowSecs > 0 {
				r := float64(acc.bytesSum) / windowSecs
				acc.p.Rate = &r
			}
		}
		if acc.errs > 0 {
			e := acc.errs
			acc.p.Errors = &e
		}
		if acc.lowGP > 0 {
			lg := acc.lowGP
			acc.p.LowGoodput = &lg
		}
		places = append(places, acc.p)
	}
	sort.Slice(places, func(i, j int) bool { return places[i].ID < places[j].ID })
	return places, unknown, nodeScoped
}

// clientGeoSummaryResult 是 dsh 只读工具 client_geo_summary 的返回值；严禁包含 user_id / link_id / stats_key / asn / org / carrier / province / colo。
type clientGeoSummaryResult struct {
	Range                     string                   `json:"range"`
	MinDistinctUsers          int                      `json:"min_distinct_users"`
	Countries                 []clientGeoCountryBucket `json:"countries"`
	ExcludedUnverifiableNodes int                      `json:"excluded_unverifiable_nodes"`
	CitiesSuppressed          int                      `json:"cities_suppressed"`
}

type clientGeoCountryBucket struct {
	Country       string                `json:"country"`
	DistinctUsers int                   `json:"distinct_users"`
	ConnsMax      int64                 `json:"conns_max"`
	BytesKnown    bool                  `json:"bytes_known"`
	Bytes         *int64                `json:"bytes"`
	Errors        int64                 `json:"errors"`
	LastSeenAt    string                `json:"last_seen_at"`
	Cities        []clientGeoCityBucket `json:"cities,omitempty"`
}

type clientGeoCityBucket struct {
	City          string `json:"city"`
	DistinctUsers int    `json:"distinct_users"`
	ConnsMax      int64  `json:"conns_max"`
	BytesKnown    bool   `json:"bytes_known"`
	Bytes         *int64 `json:"bytes"`
	Errors        int64  `json:"errors"`
	LastSeenAt    string `json:"last_seen_at"`
}

// clientGeoSummary 计算满足 ADR 0055（distinct user_id >= MinDistinctUsers）的全球客户端位置聚合，
// 含国家级/城市级双层门槛与补集差分防推算；无 StatsKey/LinkTag 样本（sing-box / edgefront direct）一律排除。
func (s *Server) clientGeoSummary(ctx context.Context, rng string, gateID int) (res clientGeoSummaryResult, err error) {
	var countriesCount, citiesDisclosed, citiesSuppressed, unverifiableNodes int
	var errCode string
	finish := operationStage(ctx, "dsh.client_geo.summary",
		"range", rng,
		"countries", stageValue(func() slog.Value { return slog.Int64Value(int64(countriesCount)) }),
		"cities_disclosed", stageValue(func() slog.Value { return slog.Int64Value(int64(citiesDisclosed)) }),
		"cities_suppressed", stageValue(func() slog.Value { return slog.Int64Value(int64(citiesSuppressed)) }),
		"unverifiable_nodes", stageValue(func() slog.Value { return slog.Int64Value(int64(unverifiableNodes)) }),
		"error_code", stageValue(func() slog.Value { return slog.StringValue(errCode) }),
	)
	defer func() { finish(err) }()

	if rng == "" {
		rng = "1h"
	}
	window := time.Hour
	switch rng {
	case "1h":
		window = time.Hour
	case "24h":
		window = 24 * time.Hour
	default:
		errCode = "invalid_range"
		return res, fmt.Errorf("invalid range: %s", rng)
	}
	minUsers := contracts.DefaultEdgeScoreThresholds().MinDistinctUsers
	cutoff := time.Now().UTC().Add(-window).Truncate(time.Minute)

	q := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.BucketAtGTE(cutoff))
	if gateID > 0 {
		q = q.Where(clientgeominute.GateIDEQ(gateID))
	}
	rows, err := q.All(ctx)
	if err != nil {
		errCode = "client_geo_query_failed"
		return res, err
	}

	statsKeys := map[string]bool{}
	linkTags := map[string]bool{}
	for _, r := range rows {
		if r.StatsKey != "" {
			statsKeys[r.StatsKey] = true
		}
		if r.LinkTag != "" {
			linkTags[r.LinkTag] = true
		}
	}
	userByStatsKey := map[string]int{}
	if len(statsKeys) > 0 {
		keys := make([]string, 0, len(statsKeys))
		for k := range statsKeys {
			keys = append(keys, k)
		}
		creds, qerr := s.Store.Ent.Credential.Query().
			Where(credential.StatsKeyIn(keys...), credential.InternalEQ(false), credential.ProbeParentIDIsNil(), credential.UserIDNotNil()).
			Select(credential.FieldStatsKey, credential.FieldUserID).
			All(ctx)
		if qerr != nil {
			errCode = "credential_lookup_failed"
			return res, qerr
		}
		for _, cr := range creds {
			if cr.UserID != nil {
				userByStatsKey[cr.StatsKey] = *cr.UserID
			}
		}
	}
	userByLinkTag := map[string]int{}
	if len(linkTags) > 0 {
		tags := make([]string, 0, len(linkTags))
		for t := range linkTags {
			tags = append(tags, t)
		}
		ls, qerr := s.Store.Ent.Link.Query().
			Where(link.EdgeLinkTagIn(tags...)).
			Select(link.FieldEdgeLinkTag, link.FieldUserID).
			All(ctx)
		if qerr != nil {
			errCode = "link_lookup_failed"
			return res, qerr
		}
		for _, l := range ls {
			if l.EdgeLinkTag != nil {
				userByLinkTag[*l.EdgeLinkTag] = l.UserID
			}
		}
	}

	type aggCity struct {
		display    string
		users      map[int]struct{}
		connsMax   int64
		bytesKnown bool
		bytesSum   int64
		errors     int64
		lastSeen   time.Time
	}
	type aggCountry struct {
		users      map[int]struct{}
		connsMax   int64
		bytesKnown bool
		bytesSum   int64
		errors     int64
		lastSeen   time.Time
		cities     map[string]*aggCity
	}
	unverifiable := map[int]bool{}
	countries := map[string]*aggCountry{}
	for _, row := range rows {
		uid := 0
		ok := false
		if row.StatsKey != "" {
			uid, ok = userByStatsKey[row.StatsKey]
		} else if row.LinkTag != "" {
			uid, ok = userByLinkTag[row.LinkTag]
		}
		if !ok || uid <= 0 {
			unverifiable[row.NodeID] = true
			continue
		}
		if row.Country == "" {
			continue
		}
		co := countries[row.Country]
		if co == nil {
			co = &aggCountry{users: map[int]struct{}{}, cities: map[string]*aggCity{}}
			countries[row.Country] = co
		}
		co.users[uid] = struct{}{}
		if row.ClientsMax > co.connsMax {
			co.connsMax = row.ClientsMax
		}
		if row.BytesKnown {
			co.bytesKnown = true
			co.bytesSum += row.Up + row.Down
		}
		co.errors += row.Errors
		if row.LastSeenAt.After(co.lastSeen) {
			co.lastSeen = row.LastSeenAt
		}
		ck := strings.TrimSpace(row.Subdivision) + ":" + strings.TrimSpace(row.City)
		if strings.TrimSpace(row.City) == "" && strings.TrimSpace(row.CityName) == "" {
			ck = ""
		}
		ci := co.cities[ck]
		if ci == nil {
			ci = &aggCity{display: firstNonEmpty(row.CityName, row.City), users: map[int]struct{}{}}
			co.cities[ck] = ci
		}
		ci.users[uid] = struct{}{}
		if row.ClientsMax > ci.connsMax {
			ci.connsMax = row.ClientsMax
		}
		if row.BytesKnown {
			ci.bytesKnown = true
			ci.bytesSum += row.Up + row.Down
		}
		ci.errors += row.Errors
		if row.LastSeenAt.After(ci.lastSeen) {
			ci.lastSeen = row.LastSeenAt
		}
	}

	out := make([]clientGeoCountryBucket, 0, len(countries))
	for cc, co := range countries {
		if len(co.users) < minUsers {
			continue
		}
		disclosed := make([]clientGeoCityBucket, 0)
		disclosedUsers := map[int]struct{}{}
		hiddenUsers := map[int]struct{}{}
		suppressedHere := 0
		for ck, ci := range co.cities {
			if ck == "" || len(ci.users) < minUsers {
				if ck != "" {
					suppressedHere++
				}
				for uid := range ci.users {
					hiddenUsers[uid] = struct{}{}
				}
				continue
			}
			for uid := range ci.users {
				disclosedUsers[uid] = struct{}{}
			}
			var bp *int64
			if ci.bytesKnown {
				v := ci.bytesSum
				bp = &v
			}
			disclosed = append(disclosed, clientGeoCityBucket{
				City:          ci.display,
				DistinctUsers: len(ci.users),
				ConnsMax:      ci.connsMax,
				BytesKnown:    ci.bytesKnown,
				Bytes:         bp,
				Errors:        ci.errors,
				LastSeenAt:    ci.lastSeen.UTC().Format(time.RFC3339),
			})
		}
		// 补集差分防推算：若被隐藏城市合并后的剩余独立用户或仅在隐藏城市出现的独立用户落在 (0, minUsers)，
		// 整国下沉为仅国家级聚合（清空城市列表）。
		diffUsers := 0
		for uid := range co.users {
			if _, ok := disclosedUsers[uid]; !ok {
				diffUsers++
			}
		}
		if len(disclosed) > 0 && ((len(hiddenUsers) > 0 && len(hiddenUsers) < minUsers) || (diffUsers > 0 && diffUsers < minUsers)) {
			suppressedHere += len(disclosed)
			disclosed = nil
		}
		citiesSuppressed += suppressedHere
		citiesDisclosed += len(disclosed)
		sort.Slice(disclosed, func(i, j int) bool { return disclosed[i].City < disclosed[j].City })

		var bp *int64
		if co.bytesKnown {
			v := co.bytesSum
			bp = &v
		}
		out = append(out, clientGeoCountryBucket{
			Country:       cc,
			DistinctUsers: len(co.users),
			ConnsMax:      co.connsMax,
			BytesKnown:    co.bytesKnown,
			Bytes:         bp,
			Errors:        co.errors,
			LastSeenAt:    co.lastSeen.UTC().Format(time.RFC3339),
			Cities:        disclosed,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Country < out[j].Country })
	countriesCount = len(out)
	unverifiableNodes = len(unverifiable)

	return clientGeoSummaryResult{
		Range:                     rng,
		MinDistinctUsers:          minUsers,
		Countries:                 out,
		ExcludedUnverifiableNodes: unverifiableNodes,
		CitiesSuppressed:          citiesSuppressed,
	}, nil
}

func copyFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}

func countryDisplayName(cc string) string {
	switch cc {
	case "CN":
		return "中国"
	case "US":
		return "美国"
	case "JP":
		return "日本"
	case "SG":
		return "新加坡"
	case "HK":
		return "香港"
	case "TW":
		return "台湾"
	case "KR":
		return "韩国"
	case "GB":
		return "英国"
	case "DE":
		return "德国"
	case "FR":
		return "法国"
	case "NL":
		return "荷兰"
	case "CA":
		return "加拿大"
	case "AU":
		return "澳大利亚"
	case "RU":
		return "俄罗斯"
	default:
		return cc
	}
}

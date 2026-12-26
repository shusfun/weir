package center

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/link"
	entnode "github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/nodeprobehistory"
	"github.com/shusfun/weir/internal/store/ent/objecthealthhourly"
	"github.com/shusfun/weir/internal/store/ent/subpull"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const (
	healthBucketCount           = 24
	maxHealthKeys               = 200
	maxObjectHealthCacheEntries = 4096
)

var numericObjectTypes = map[string]bool{
	"gate": true, "node": true, "user": true, "link": true, "exit": true, "chain": true,
	"edge_pool": true, "route": true, "source": true, "profile": true, "cert": true,
	"audit": true, "account_plan": true, "access_code": true, "center": true,
}

var memberAllowedObjectTypes = map[string]bool{
	"link": true, "node": true, "exit": true, "chain": true,
}

// objectHealthDedup 是有界内存去重缓存：仅保留当小时与上一小时两个整点桶，
// 单桶上限 maxObjectHealthCacheEntries 条，避免同一 (type, key, hour, state) 重复落库。
// 超出容量时跳过写入缓存（不驱逐导致抖动，DB upsert 依然幂等安全）。
type objectHealthDedup struct {
	mu      sync.Mutex
	buckets map[int64]map[string]string // hourUnix -> "type:key" -> state
}

func (d *objectHealthDedup) pruneLocked(nowHour int64) {
	prevHour := nowHour - 3600
	for h := range d.buckets {
		if h < prevHour {
			delete(d.buckets, h)
		}
	}
}

func (d *objectHealthDedup) cached(objType, objKey string, hourAt time.Time) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.buckets == nil {
		return "", false
	}
	b := d.buckets[hourAt.UTC().Unix()]
	if b == nil {
		return "", false
	}
	v, ok := b[objType+":"+objKey]
	return v, ok
}

func (d *objectHealthDedup) store(objType, objKey string, hourAt time.Time, state string) {
	h := hourAt.UTC().Unix()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.buckets == nil {
		d.buckets = make(map[int64]map[string]string, 2)
	}
	d.pruneLocked(h)
	b := d.buckets[h]
	if b == nil {
		b = make(map[string]string)
		d.buckets[h] = b
	}
	k := objType + ":" + objKey
	if _, exists := b[k]; !exists && len(b) >= maxObjectHealthCacheEntries {
		return
	}
	b[k] = state
}

// mergeHealthState 合并同一小时内的多次状态：
// 同一状态不变（零写入）；ok 与 down 混合或出现 degraded 一律记为 degraded。
func mergeHealthState(prev, next string) string {
	if prev == "" || prev == "unknown" {
		return next
	}
	if prev == next {
		return prev
	}
	return "degraded"
}

func bindingStatusToHealth(st exitbinding.Status) (string, bool) {
	switch st {
	case exitbinding.StatusApplied:
		return "ok", true
	case exitbinding.StatusFailed:
		return "down", true
	case exitbinding.StatusWaiting:
		return "degraded", true
	default:
		return "", false
	}
}

func parseExitProbeOwnerID(owner string) int {
	rest, ok := strings.CutPrefix(strings.TrimSpace(owner), "exit:")
	if !ok {
		return 0
	}
	idPart, _, _ := strings.Cut(rest, ":")
	id, err := strconv.Atoi(idPart)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// recordObjectHealth 仅在事件驱动且小时合并状态发生变化时写入 DB（空闲零写入）。
// 锁边界：在事务内调用时必须传 tx.Client() 且 useCache=false（防止回滚污染缓存，避免 SQLite 锁死）；
// 在事务外调用时传 s.Store.Ent 且 useCache=true，与 Gate 心跳事务解耦。
func (s *Server) recordObjectHealth(ctx context.Context, db *ent.Client, objType, objKey, state string, at time.Time, useCache bool) error {
	if db == nil || (objType != "exit" && objType != "chain") || objKey == "" {
		return nil
	}
	if state != "ok" && state != "degraded" && state != "down" {
		return nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	hourAt := at.UTC().Truncate(time.Hour)
	if useCache {
		if prev, ok := s.objectHealth.cached(objType, objKey, hourAt); ok && mergeHealthState(prev, state) == prev {
			return nil
		}
	}
	now := time.Now().UTC()
	existing, err := db.ObjectHealthHourly.Query().
		Where(
			objecthealthhourly.ObjectTypeEQ(objType),
			objecthealthhourly.ObjectKeyEQ(objKey),
			objecthealthhourly.HourAtEQ(hourAt),
		).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	if existing == nil {
		err = db.ObjectHealthHourly.Create().
			SetObjectType(objType).
			SetObjectKey(objKey).
			SetHourAt(hourAt).
			SetState(state).
			SetUpdatedAt(now).
			OnConflictColumns(
				objecthealthhourly.FieldObjectType,
				objecthealthhourly.FieldObjectKey,
				objecthealthhourly.FieldHourAt,
			).
			Ignore().
			Exec(ctx)
		if err != nil {
			return err
		}
		// 并发抢写导致 Ignore 时回读合并，确保状态不丢。
		existing, err = db.ObjectHealthHourly.Query().
			Where(
				objecthealthhourly.ObjectTypeEQ(objType),
				objecthealthhourly.ObjectKeyEQ(objKey),
				objecthealthhourly.HourAtEQ(hourAt),
			).Only(ctx)
		if err != nil {
			return err
		}
	}
	merged := mergeHealthState(existing.State, state)
	if merged != existing.State {
		if err = db.ObjectHealthHourly.UpdateOneID(existing.ID).SetState(merged).SetUpdatedAt(now).Exec(ctx); err != nil {
			return err
		}
	}
	if useCache {
		s.objectHealth.store(objType, objKey, hourAt, merged)
	}
	return nil
}

// recordExitHealth 同时记录出口与引用该出口的链式代理的小时健康状态。
func (s *Server) recordExitHealth(ctx context.Context, db *ent.Client, exitID int, state string, at time.Time, useCache bool) error {
	if db == nil || exitID <= 0 {
		return nil
	}
	if err := s.recordObjectHealth(ctx, db, "exit", itoa(exitID), state, at, useCache); err != nil {
		return err
	}
	chainIDs, err := db.Chain.Query().Where(chain.ExitIDEQ(exitID)).IDs(ctx)
	if err != nil {
		return err
	}
	for _, cid := range chainIDs {
		if err = s.recordObjectHealth(ctx, db, "chain", itoa(cid), state, at, useCache); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) pruneObjectHealthHourly(ctx context.Context, now time.Time) error {
	doc, err := s.retentionPolicy(ctx)
	if err != nil {
		return err
	}
	cutoff := now.UTC().AddDate(0, 0, -doc.Policy.HourlyDays)
	_, err = pruneInBatches(ctx, s.pruneBatchSize(), func(ctx context.Context, limit int) (int, error) {
		ids, qerr := s.Store.Ent.ObjectHealthHourly.Query().
			Where(objecthealthhourly.HourAtLT(cutoff)).
			Order(ent.Asc(objecthealthhourly.FieldHourAt)).
			Limit(limit).
			IDs(ctx)
		if qerr != nil || len(ids) == 0 {
			return 0, qerr
		}
		return s.Store.Ent.ObjectHealthHourly.Delete().
			Where(objecthealthhourly.IDIn(ids...), objecthealthhourly.HourAtLT(cutoff)).
			Exec(ctx)
	})
	return err
}

func parseHealthKeys(objType, raw string) ([]string, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	isNumeric := numericObjectTypes[objType]
	for _, part := range parts {
		k := strings.TrimSpace(part)
		if k == "" || !objectKey.MatchString(k) {
			return nil, false
		}
		if isNumeric {
			id, err := strconv.Atoi(k)
			if err != nil || id <= 0 || itoa(id) != k {
				return nil, false
			}
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
		if len(out) > maxHealthKeys {
			return nil, false
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func unknownBuckets() []string {
	b := make([]string, healthBucketCount)
	for i := range b {
		b[i] = "unknown"
	}
	return b
}

func bucketIdx(t, from time.Time) int {
	return int(t.UTC().Truncate(time.Hour).Sub(from) / time.Hour)
}

type objectHealthItem struct {
	Key     string   `json:"key"`
	Buckets []string `json:"buckets"`
}

func (s *Server) getObjectHealth(c *gin.Context) {
	ctx := c.Request.Context()
	objType := strings.TrimSpace(c.Query("type"))
	if !knownObjectType(objType) {
		failure(c, 400, "invalid_object_type")
		return
	}
	isAdmin := c.GetString("role") == string(user.RoleAdmin)
	ownerFilterHit := false
	keyCount := 0
	resultCount := 0
	var opErr error
	finish := operationStage(ctx, "object.health",
		"type", objType,
		"key_count", stageValue(func() slog.Value { return slog.IntValue(keyCount) }),
		"result_count", stageValue(func() slog.Value { return slog.IntValue(resultCount) }),
		"owner_filter_hit", stageValue(func() slog.Value { return slog.BoolValue(ownerFilterHit) }),
	)
	defer func() { finish(opErr) }()

	if !isAdmin && !memberAllowedObjectTypes[objType] {
		failure(c, 403, "forbidden")
		return
	}
	keys, ok := parseHealthKeys(objType, c.Query("keys"))
	if !ok {
		failure(c, 400, "invalid_keys")
		return
	}
	keyCount = len(keys)

	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if !isAdmin {
		u := c.MustGet("account").(*ent.User)
		filtered, fErr := s.filterMemberObjectKeys(readCtx, u, objType, keys)
		if fErr != nil {
			opErr = fErr
			if errors.Is(fErr, context.DeadlineExceeded) {
				failInternal(c, 503, "query_timeout", fErr)
			} else {
				failInternal(c, 503, "query_failed", fErr)
			}
			return
		}
		if len(filtered) != len(keys) {
			ownerFilterHit = true
		}
		keys = filtered
	}

	now := time.Now().UTC()
	from := now.Truncate(time.Hour).Add(-(healthBucketCount - 1) * time.Hour)
	items, err := s.collectObjectHealth(readCtx, objType, keys, from)
	if err != nil {
		opErr = err
		if errors.Is(err, context.DeadlineExceeded) {
			failInternal(c, 503, "query_timeout", err)
		} else {
			failInternal(c, 503, "query_failed", err)
		}
		return
	}
	resultCount = len(items)
	c.JSON(200, gin.H{
		"buckets_from":   from.Format(time.RFC3339),
		"bucket_seconds": 3600,
		"items":          items,
	})
}

func (s *Server) filterMemberObjectKeys(ctx context.Context, u *ent.User, objType string, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	ids := make([]int, 0, len(keys))
	for _, k := range keys {
		if id, err := strconv.Atoi(k); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	allowed := map[string]bool{}
	switch objType {
	case "link":
		rows, err := s.Store.Ent.Link.Query().Where(link.IDIn(ids...), link.UserIDEQ(u.ID)).IDs(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range rows {
			allowed[itoa(id)] = true
		}
	case "chain":
		rows, err := s.Store.Ent.Chain.Query().Where(chain.IDIn(ids...), chain.UserIDEQ(u.ID)).IDs(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range rows {
			allowed[itoa(id)] = true
		}
	case "node":
		nodes, err := s.userNodeIDs(ctx, u)
		if err != nil {
			return nil, err
		}
		for id, n := range nodes {
			if n != nil && n.Enabled {
				allowed[itoa(id)] = true
			}
		}
	case "exit":
		ownIDs, err := s.Store.Ent.Exit.Query().Where(entexit.IDIn(ids...), entexit.OwnerUserIDEQ(u.ID)).IDs(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range ownIDs {
			allowed[itoa(id)] = true
		}
		// 也允许用户查看其自建链或已授权节点所引用的管理员共享出口（不泄露他人私有出口）。
		refExitIDs, err := s.memberReferencedExitIDs(ctx, u)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if refExitIDs[id] {
				allowed[itoa(id)] = true
			}
		}
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if allowed[k] {
			out = append(out, k)
		}
	}
	return out, nil
}

func (s *Server) memberReferencedExitIDs(ctx context.Context, u *ent.User) (map[int]bool, error) {
	out := map[int]bool{}
	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if n.Enabled && n.ExitID > 0 {
			out[n.ExitID] = true
		}
	}
	chains, err := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID)).Select(chain.FieldExitID).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, ch := range chains {
		if ch.ExitID > 0 {
			out[ch.ExitID] = true
		}
	}
	return out, nil
}

func (s *Server) collectObjectHealth(ctx context.Context, objType string, keys []string, from time.Time) ([]objectHealthItem, error) {
	items := make([]objectHealthItem, len(keys))
	bucketsByKey := make(map[string][]string, len(keys))
	for i, k := range keys {
		b := unknownBuckets()
		items[i] = objectHealthItem{Key: k, Buckets: b}
		bucketsByKey[k] = b
	}
	if len(keys) == 0 {
		return items, nil
	}
	ids := make([]int, 0, len(keys))
	if numericObjectTypes[objType] {
		for _, k := range keys {
			if id, err := strconv.Atoi(k); err == nil && id > 0 {
				ids = append(ids, id)
			}
		}
	}

	switch objType {
	case "gate":
		return items, s.fillGateHealth(ctx, ids, from, bucketsByKey)
	case "node":
		return items, s.fillNodeHealth(ctx, ids, from, bucketsByKey)
	case "link":
		return items, s.fillLinkHealth(ctx, ids, from, bucketsByKey, false)
	case "user":
		return items, s.fillLinkHealth(ctx, ids, from, bucketsByKey, true)
	case "edge_pool":
		return items, s.fillEdgePoolHealth(ctx, ids, from, bucketsByKey)
	case "exit":
		return items, s.fillExitChainHealth(ctx, "exit", keys, ids, from, bucketsByKey)
	case "chain":
		return items, s.fillExitChainHealth(ctx, "chain", keys, ids, from, bucketsByKey)
	default:
		return items, nil
	}
}

func (s *Server) fillGateHealth(ctx context.Context, ids []int, from time.Time, out map[string][]string) error {
	if len(ids) == 0 {
		return nil
	}
	gates, err := s.Store.Ent.Gate.Query().
		Where(gate.IDIn(ids...)).
		Select(gate.FieldID, gate.FieldStatus, gate.FieldLastSeenAt, gate.FieldCreatedAt, gate.FieldConfigRevision, gate.FieldFailedRevision).
		All(ctx)
	if err != nil {
		return err
	}
	gateByID := make(map[int]*ent.Gate, len(gates))
	for _, g := range gates {
		gateByID[g.ID] = g
	}
	rollups, err := s.Store.Ent.GateHourlyRollup.Query().
		Where(gatehourlyrollup.GateIDIn(ids...), gatehourlyrollup.BucketAtGTE(from)).
		All(ctx)
	if err != nil {
		return err
	}
	events, err := s.Store.Ent.GateEventRecord.Query().
		Where(gateeventrecord.GateIDIn(ids...), gateeventrecord.AtGTE(from)).
		All(ctx)
	if err != nil {
		return err
	}
	type gateHourStat struct {
		sampleCount int
		onlineMins  int
		hasCrash    bool
	}
	stats := map[int][healthBucketCount]gateHourStat{}
	for _, r := range rollups {
		idx := bucketIdx(r.BucketAt, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		arr := stats[r.GateID]
		arr[idx].sampleCount += r.SampleCount
		arr[idx].onlineMins += r.OnlineMinutes
		stats[r.GateID] = arr
	}
	for _, ev := range events {
		idx := bucketIdx(ev.At, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		arr := stats[ev.GateID]
		switch ev.Event {
		case "crash":
			arr[idx].hasCrash = true
		case "stop":
			// 配置下发与撤权引发的计划内重启不是故障。
			if ev.Reason != "restart" && ev.Reason != "force_disconnect" {
				arr[idx].hasCrash = true
			}
		}
		stats[ev.GateID] = arr
	}
	now := time.Now().UTC()
	const cur = healthBucketCount - 1
	isCurrentWindow := now.Truncate(time.Hour).Equal(from.Add(cur * time.Hour))
	for _, id := range ids {
		arr := stats[id]
		buckets := out[itoa(id)]
		g := gateByID[id]
		var createdHour time.Time
		if g != nil && !g.CreatedAt.IsZero() {
			createdHour = g.CreatedAt.UTC().Truncate(time.Hour)
		}
		for i := 0; i < healthBucketCount; i++ {
			st := arr[i]
			bucketStart := from.Add(time.Duration(i) * time.Hour)
			partialAfterBirth := createdHour.IsZero() || bucketStart.After(createdHour)
			switch {
			case st.sampleCount == 0 && !st.hasCrash:
				buckets[i] = "unknown"
			case st.hasCrash:
				if st.onlineMins == 0 {
					buckets[i] = "down"
				} else {
					buckets[i] = "degraded"
				}
			case st.sampleCount > 0 && st.onlineMins == 0:
				// 已有样本但缺少 online_minutes（如升级前的旧聚合行）视为观测缺失，不误判为故障。
				buckets[i] = "unknown"
			case i < cur && partialAfterBirth && st.onlineMins < 50:
				buckets[i] = "degraded"
			case st.sampleCount > 0:
				buckets[i] = "ok"
			default:
				buckets[i] = "unknown"
			}
		}
		if !isCurrentWindow || g == nil || g.Status != gate.StatusActive {
			continue
		}
		if g.LastSeenAt != nil && now.Sub(*g.LastSeenAt) >= 90*time.Second {
			buckets[cur] = mergeHealthState(buckets[cur], "down")
		}
		if g.ConfigRevision > 0 && g.FailedRevision >= g.ConfigRevision {
			buckets[cur] = mergeHealthState(buckets[cur], "degraded")
		}
	}
	return nil
}

func hourBucketIndex(hourStr string, from time.Time) int {
	t, err := time.Parse("2006-01-02 15", hourStr)
	if err != nil {
		return -1
	}
	return int(t.UTC().Sub(from) / time.Hour)
}

func (s *Server) fillNodeHealth(ctx context.Context, ids []int, from time.Time, out map[string][]string) error {
	if len(ids) == 0 {
		return nil
	}
	var rows []struct {
		NodeID int    `json:"node_id"`
		Hour   string `json:"hour"`
		OkCnt  int    `json:"ok_cnt"`
		BadCnt int    `json:"bad_cnt"`
		DegCnt int    `json:"deg_cnt"`
	}
	err := s.Store.Ent.NodeProbeHistory.Query().
		Where(nodeprobehistory.NodeIDIn(ids...), nodeprobehistory.AtGTE(from)).
		GroupBy(nodeprobehistory.FieldNodeID).
		Aggregate(func(sel *sql.Selector) string {
			hourExpr := store.UTCHourBucketExpr(s.Store.Driver, sel, nodeprobehistory.FieldAt)
			st := sel.C(nodeprobehistory.FieldStatus)
			sel.Select(sel.C(nodeprobehistory.FieldNodeID), sql.As(hourExpr, "hour")).
				AppendSelectExprAs(store.CountStatusInExpr(st, "passed", "ok"), "ok_cnt").
				AppendSelectExprAs(store.CountStatusInExpr(st, "failed"), "bad_cnt").
				AppendSelectExprAs(store.CountStatusInExpr(st, "partial", "degraded", "timeout"), "deg_cnt")
			sel.GroupBy(hourExpr)
			return ""
		}).
		Scan(ctx, &rows)
	if err != nil {
		return err
	}
	for _, r := range rows {
		idx := hourBucketIndex(r.Hour, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		buckets := out[itoa(r.NodeID)]
		if buckets == nil {
			continue
		}
		if r.OkCnt > 0 {
			buckets[idx] = mergeHealthState(buckets[idx], "ok")
		}
		if r.BadCnt > 0 {
			buckets[idx] = mergeHealthState(buckets[idx], "down")
		}
		if r.DegCnt > 0 {
			buckets[idx] = mergeHealthState(buckets[idx], "degraded")
		}
	}
	return nil
}

func (s *Server) fillLinkHealth(ctx context.Context, ids []int, from time.Time, out map[string][]string, byUser bool) error {
	if len(ids) == 0 {
		return nil
	}
	q := s.Store.Ent.SubPull.Query().Where(subpull.AtGTE(from))
	groupField := subpull.FieldLinkID
	if byUser {
		q = q.Where(subpull.UserIDIn(ids...))
		groupField = subpull.FieldUserID
	} else {
		q = q.Where(subpull.LinkIDIn(ids...))
	}
	var rows []struct {
		ID     int    `json:"entity_id"`
		Hour   string `json:"hour"`
		OkCnt  int    `json:"ok_cnt"`
		BadCnt int    `json:"bad_cnt"`
	}
	err := q.GroupBy(groupField).
		Aggregate(func(sel *sql.Selector) string {
			hourExpr := store.UTCHourBucketExpr(s.Store.Driver, sel, subpull.FieldAt)
			st := sel.C(subpull.FieldStatus)
			sel.Select(sql.As(sel.C(groupField), "entity_id"), sql.As(hourExpr, "hour")).
				AppendSelectExprAs(store.CountStatusInExpr(st, "ok"), "ok_cnt").
				AppendSelectExprAs(store.CountStatusNotExpr(st, "ok"), "bad_cnt")
			sel.GroupBy(hourExpr)
			return ""
		}).
		Scan(ctx, &rows)
	if err != nil {
		return err
	}
	for _, r := range rows {
		idx := hourBucketIndex(r.Hour, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		buckets := out[itoa(r.ID)]
		if buckets == nil {
			continue
		}
		if r.OkCnt > 0 {
			buckets[idx] = mergeHealthState(buckets[idx], "ok")
		}
		if r.BadCnt > 0 {
			buckets[idx] = mergeHealthState(buckets[idx], "down")
		}
	}
	return nil
}

func (s *Server) fillEdgePoolHealth(ctx context.Context, poolIDs []int, from time.Time, out map[string][]string) error {
	if len(poolIDs) == 0 {
		return nil
	}
	nodes, err := s.Store.Ent.Node.Query().
		Where(entnode.EdgePoolIDIn(poolIDs...)).
		Select(entnode.FieldID, entnode.FieldEdgePoolID).
		All(ctx)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		return nil
	}
	poolByNode := make(map[int]int, len(nodes))
	nodeIDs := make([]int, 0, len(nodes))
	for _, n := range nodes {
		if n.EdgePoolID == nil {
			continue
		}
		poolByNode[n.ID] = *n.EdgePoolID
		nodeIDs = append(nodeIDs, n.ID)
	}
	if len(nodeIDs) == 0 {
		return nil
	}
	samples, err := s.Store.Ent.EdgeProbeSample.Query().
		Where(edgeprobesample.NodeIDIn(nodeIDs...), edgeprobesample.AtGTE(from)).
		Select(edgeprobesample.FieldNodeID, edgeprobesample.FieldAt, edgeprobesample.FieldOk).
		All(ctx)
	if err != nil {
		return err
	}
	for _, sm := range samples {
		idx := bucketIdx(sm.At, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		pid := poolByNode[sm.NodeID]
		st := "down"
		if sm.Ok {
			st = "ok"
		}
		if buckets := out[itoa(pid)]; buckets != nil {
			buckets[idx] = mergeHealthState(buckets[idx], st)
		}
	}
	rollups, err := s.Store.Ent.EdgeObsRollup.Query().
		Where(edgeobsrollup.NodeIDIn(nodeIDs...), edgeobsrollup.HourAtGTE(from)).
		Select(edgeobsrollup.FieldNodeID, edgeobsrollup.FieldHourAt, edgeobsrollup.FieldTrafficConns, edgeobsrollup.FieldLowGoodputConns, edgeobsrollup.FieldErrCount).
		All(ctx)
	if err != nil {
		return err
	}
	for _, r := range rollups {
		idx := bucketIdx(r.HourAt, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		total := r.TrafficConns + r.ErrCount
		if total == 0 {
			continue
		}
		st := "ok"
		if r.TrafficConns == 0 && r.ErrCount > 0 {
			st = "down"
		} else if float64(r.ErrCount)/float64(total) >= 0.2 || (r.TrafficConns > 0 && float64(r.LowGoodputConns)/float64(r.TrafficConns) >= 0.3) {
			st = "degraded"
		}
		pid := poolByNode[r.NodeID]
		if buckets := out[itoa(pid)]; buckets != nil {
			buckets[idx] = mergeHealthState(buckets[idx], st)
		}
	}
	return nil
}

func (s *Server) fillExitChainHealth(ctx context.Context, objType string, keys []string, ids []int, from time.Time, out map[string][]string) error {
	rows, err := s.Store.Ent.ObjectHealthHourly.Query().
		Where(
			objecthealthhourly.ObjectTypeEQ(objType),
			objecthealthhourly.ObjectKeyIn(keys...),
			objecthealthhourly.HourAtGTE(from),
		).All(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		idx := bucketIdx(r.HourAt, from)
		if idx < 0 || idx >= healthBucketCount {
			continue
		}
		if buckets := out[r.ObjectKey]; buckets != nil {
			buckets[idx] = mergeHealthState(buckets[idx], r.State)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// 当小时若尚无事件行，从当前 ExitBinding 快照补充（绝不伪造过去 23 小时）。
	const cur = healthBucketCount - 1
	if objType == "exit" {
		bindings, err := s.Store.Ent.ExitBinding.Query().
			Where(exitbinding.ExitIDIn(ids...)).
			Select(exitbinding.FieldExitID, exitbinding.FieldStatus).
			All(ctx)
		if err != nil {
			return err
		}
		for _, b := range bindings {
			if st, ok := bindingStatusToHealth(b.Status); ok {
				if buckets := out[itoa(b.ExitID)]; buckets != nil {
					buckets[cur] = mergeHealthState(buckets[cur], st)
				}
			}
		}
		return nil
	}
	chains, err := s.Store.Ent.Chain.Query().
		Where(chain.IDIn(ids...)).
		Select(chain.FieldID, chain.FieldExitID, chain.FieldEntryNodeID).
		All(ctx)
	if err != nil {
		return err
	}
	exitIDs := make([]int, 0, len(chains))
	nodeIDs := make([]int, 0, len(chains))
	seenExit, seenNode := map[int]bool{}, map[int]bool{}
	for _, ch := range chains {
		if ch.ExitID > 0 && !seenExit[ch.ExitID] {
			seenExit[ch.ExitID] = true
			exitIDs = append(exitIDs, ch.ExitID)
		}
		if ch.EntryNodeID > 0 && !seenNode[ch.EntryNodeID] {
			seenNode[ch.EntryNodeID] = true
			nodeIDs = append(nodeIDs, ch.EntryNodeID)
		}
	}
	if len(exitIDs) == 0 || len(nodeIDs) == 0 {
		return nil
	}
	nodes, err := s.Store.Ent.Node.Query().
		Where(entnode.IDIn(nodeIDs...)).
		Select(entnode.FieldID, entnode.FieldGateID).
		All(ctx)
	if err != nil {
		return err
	}
	gateByNode := make(map[int]int, len(nodes))
	for _, n := range nodes {
		gateByNode[n.ID] = n.GateID
	}
	bindings, err := s.Store.Ent.ExitBinding.Query().
		Where(exitbinding.ExitIDIn(exitIDs...)).
		Select(exitbinding.FieldExitID, exitbinding.FieldGateID, exitbinding.FieldStatus).
		All(ctx)
	if err != nil {
		return err
	}
	bindingMap := make(map[[2]int]exitbinding.Status, len(bindings))
	for _, b := range bindings {
		bindingMap[[2]int{b.ExitID, b.GateID}] = b.Status
	}
	for _, ch := range chains {
		gid := gateByNode[ch.EntryNodeID]
		if st, ok := bindingMap[[2]int{ch.ExitID, gid}]; ok {
			if h, hOK := bindingStatusToHealth(st); hOK {
				if buckets := out[itoa(ch.ID)]; buckets != nil {
					buckets[cur] = mergeHealthState(buckets[cur], h)
				}
			}
		}
	}
	return nil
}

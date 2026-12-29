package center

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
	entsample "github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	meterQueryChunk    = 5000
	meterMaxTxAttempts = 2 // 初次执行 + 最多 1 次针对 40P01/40001 的整体重试
)

// meterResourceWrite 把一次计量事务里对 resources 表的写操作延迟到统一排序阶段执行。
type meterResourceWrite struct {
	kind       string
	key        string
	ownerID    int
	data       map[string]any
	existingID int
	upsert     bool
}

type meterCredWrite struct {
	id   int
	up   int64
	down int64
}

type meterRateKey struct {
	userID  int
	nodeID  int
	chainID int
	at      time.Time
}

type meterRateAgg struct {
	bytes   int64
	seconds float64
}

func compareRateKey(a, b meterRateKey) int {
	if c := cmp.Compare(a.userID, b.userID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.nodeID, b.nodeID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.chainID, b.chainID); c != 0 {
		return c
	}
	return a.at.Compare(b.at)
}

func loadResourcesByKeys(ctx context.Context, db *ent.Client, kind string, keys []string) (map[string]*ent.Resource, error) {
	out := make(map[string]*ent.Resource, len(keys))
	for start := 0; start < len(keys); start += meterQueryChunk {
		end := min(start+meterQueryChunk, len(keys))
		rows, err := db.Resource.Query().Where(resource.KindEQ(kind), resource.KeyIn(keys[start:end]...)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.Key] = row
		}
	}
	return out, nil
}

func applyMeterResourceWrites(ctx context.Context, db *ent.Client, writes []meterResourceWrite) error {
	if len(writes) == 0 {
		return nil
	}
	slices.SortFunc(writes, func(a, b meterResourceWrite) int {
		if c := cmp.Compare(a.kind, b.kind); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	for _, w := range writes {
		if w.upsert {
			err := db.Resource.Create().
				SetKind(w.kind).
				SetKey(w.key).
				SetOwnerID(w.ownerID).
				SetData(w.data).
				OnConflictColumns(resource.FieldKind, resource.FieldKey).
				UpdateNewValues().
				Exec(ctx)
			if err != nil {
				return err
			}
			continue
		}
		if w.existingID > 0 {
			if err := db.Resource.UpdateOneID(w.existingID).SetOwnerID(w.ownerID).SetData(w.data).Exec(ctx); err != nil {
				return err
			}
			continue
		}
		if err := db.Resource.Create().SetKind(w.kind).SetKey(w.key).SetOwnerID(w.ownerID).SetData(w.data).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// meterDelta 按纪元与累计值算出本次新增用量：纪元变化（内核重启）时新纪元从零起算；
// 同一纪元内累计值回退视为异常，不计入、不扣减。
func meterDelta(prevEpoch string, prevUp, prevDown int64, epoch string, up, down int64) (int64, bool) {
	if up < 0 || down < 0 || up > math.MaxInt64-down {
		return 0, false
	}
	if epoch != prevEpoch {
		return up + down, true
	}
	if up < prevUp || down < prevDown {
		return 0, false
	}
	return up - prevUp + down - prevDown, true
}

// agentMeter 记账：差值同时计入用户总用量、链接用量与该用户在本 Gate 的额度用量。
// 同一纪元内序号不前进的上报（重放、重复提交）直接确认，不重复扣减。
func (s *Server) agentMeter(c *gin.Context) {
	var rep contracts.MeterReport
	if !bindWorker(c, &rep, 16<<20) {
		return
	}
	g, ctx := gateFrom(c), c.Request.Context()
	if !validMeterReport(rep) {
		failure(c, 400, "invalid_meter")
		return
	}
	var affected map[int]bool
	accepted := true
	finish := operationStage(ctx, "traffic.report", "gate_id", g.ID, "sequence", rep.Seq)
	err := s.Store.Lock.Do(ctx, "meter:"+itoa(g.ID), func(ctx context.Context) error {
		cur, err := s.Store.Ent.Gate.Get(ctx, g.ID)
		if err != nil {
			return err
		}
		if rep.Epoch == cur.MeterEpoch && rep.Seq <= cur.MeterSeq {
			return nil
		}
		if rep.Epoch != cur.MeterEpoch {
			seen, e := s.Store.Ent.Resource.Query().Where(resource.KindEQ("gate-meter-epoch"), resource.KeyEQ(itoa(g.ID)+":"+rep.Epoch)).Exist(ctx)
			if e != nil {
				return e
			}
			if seen {
				accepted = false
				return nil
			}
			if rep.Partial {
				return errMeterBaseline
			}
		}
		affected, err = s.applyMeter(ctx, cur, rep)
		if err != nil {
			return err
		}
		return nil
	})
	finish(err)
	if err != nil {
		if errors.Is(err, errMeterBaseline) {
			failure(c, 409, "meter_full_baseline_required")
			return
		}
		failInternal(c, 500, "meter_failed", err)
		return
	}
	for uid := range affected {
		if gates, err := s.rebalanceUser(ctx, uid); err == nil {
			for _, gid := range gates {
				s.waiters.notify(gid)
				_ = s.Store.Notifications.Publish(ctx, "gate:"+itoa(gid))
			}
		}
	}
	c.JSON(200, contracts.MeterAck{Epoch: rep.Epoch, Seq: rep.Seq, Accepted: accepted})
}

var errMeterBaseline = errors.New("meter full baseline required")

func validMeterReport(rep contracts.MeterReport) bool {
	if !validDomainReport(rep, time.Now()) {
		return false
	}
	if rep.Epoch == "" || len(rep.Epoch) > 100 || rep.Seq < 0 || rep.Protocol != 2 || len(rep.Usage) > 100000 || (rep.Status != "fresh" && rep.Status != "unavailable" && rep.Status != "") {
		return false
	}
	if len(rep.Rules) > 20000 {
		return false
	}
	rules := map[string]bool{}
	for _, r := range rep.Rules {
		key := r.Engine + ":" + itoa(int(r.RuleID))
		if r.RuleID <= 0 || (r.Engine != "xray" && r.Engine != "sing-box") || rules[key] || r.Up < 0 || r.Down < 0 || r.Up > math.MaxInt64-r.Down || r.ObservedAt.IsZero() || r.ObservedAt.After(time.Now().Add(5*time.Minute)) || (r.Status != "fresh" && r.Status != "unavailable") {
			return false
		}
		rules[key] = true
	}
	seen := map[string]bool{}
	for _, sample := range rep.Usage {
		if sample.StatsKey == "" || len(sample.StatsKey) > 200 || seen[sample.StatsKey] || sample.Up < 0 || sample.Down < 0 || sample.Up > math.MaxInt64-sample.Down {
			return false
		}
		seen[sample.StatsKey] = true
	}
	return true
}

func (s *Server) applyMeter(ctx context.Context, g *ent.Gate, rep contracts.MeterReport) (map[int]bool, error) {
	var (
		affected map[int]bool
		daily    map[int]int64
		err      error
	)
	for attempt := 0; attempt < meterMaxTxAttempts; attempt++ {
		affected, daily, err = s.applyMeterTx(ctx, g, rep)
		if err == nil || attempt+1 >= meterMaxTxAttempts || !store.IsRetryableTxError(err) || ctx.Err() != nil {
			break
		}
		slog.WarnContext(ctx, "meter transaction retrying after transient conflict", "gate_id", g.ID, "sequence", rep.Seq, "attempt", attempt+1, "err", redact(err.Error()))
	}
	if err != nil {
		return nil, err
	}
	// SQLite 缓存与业务表共用连接，缓存更新必须在事务释放连接之后执行。
	for id, delta := range daily {
		_, kvErr := s.Store.KV.IncrBy(ctx, dayTrafficKey(time.Now(), id), delta, 50*time.Hour)
		s.tasks.note("daily-traffic", kvErr)
	}
	return affected, nil
}

// applyMeterTx 在单个事务内完成：全量读取与内存聚合 → 按全局表序与主键/唯一键升序写入。
// 表序固定为：users → links → budgets → samples → rate_samples → credentials → resources → gates。
func (s *Server) applyMeterTx(ctx context.Context, g *ent.Gate, rep contracts.MeterReport) (map[int]bool, map[int]int64, error) {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	meterStore := *s.Store
	meterStore.Ent = tx.Client()
	worker := &Server{Store: &meterStore}

	gateNodes, err := tx.Node.Query().Where(node.GateIDEQ(g.ID)).All(ctx)
	if err != nil {
		return nil, nil, err
	}

	var resWrites []meterResourceWrite
	if rep.Epoch != g.MeterEpoch {
		epochKeys := make([]string, 0, 2)
		seenEpoch := map[string]bool{}
		for _, epoch := range []string{g.MeterEpoch, rep.Epoch} {
			if epoch == "" {
				continue
			}
			key := itoa(g.ID) + ":" + epoch
			if seenEpoch[key] {
				continue
			}
			seenEpoch[key] = true
			epochKeys = append(epochKeys, key)
		}
		if len(epochKeys) > 0 {
			existing, e := loadResourcesByKeys(ctx, tx.Client(), "gate-meter-epoch", epochKeys)
			if e != nil {
				return nil, nil, e
			}
			for _, key := range epochKeys {
				if existing[key] != nil {
					continue
				}
				resWrites = append(resWrites, meterResourceWrite{
					kind: "gate-meter-epoch",
					key:  key,
					data: map[string]any{"gate_id": g.ID},
				})
			}
		}
	}

	now := time.Now()
	nowUTC := now.UTC()
	daily := map[int]int64{}

	plan, err := worker.collectMeterRows(ctx, g, gateNodes, rep, now, daily)
	if err != nil {
		return nil, nil, err
	}
	resWrites = append(resWrites, plan.resourceWrites...)

	ruleWrites, err := worker.collectRuleMeter(ctx, g, gateNodes, rep, nowUTC)
	if err != nil {
		return nil, nil, err
	}
	resWrites = append(resWrites, ruleWrites...)

	domainWrites, err := worker.collectDomainObservations(ctx, g, gateNodes, rep)
	if err != nil {
		return nil, nil, err
	}
	resWrites = append(resWrites, domainWrites...)

	// 1. users (id 升序)
	userIDs := sortedPositiveKeys(plan.userDeltas)
	for _, uid := range userIDs {
		if err = tx.User.UpdateOneID(uid).AddUsed(plan.userDeltas[uid]).Exec(ctx); err != nil {
			return nil, nil, err
		}
	}

	// 2. links (id 升序)
	linkIDs := sortedPositiveKeys(plan.linkDeltas)
	for _, lid := range linkIDs {
		if err = tx.Link.UpdateOneID(lid).AddUsed(plan.linkDeltas[lid]).SetLastUsedAt(now).Exec(ctx); err != nil && !ent.IsNotFound(err) {
			return nil, nil, err
		}
	}

	// 3. budgets ((user_id, gate_id) 升序，本事务内 gate_id 固定为 g.ID)
	if len(userIDs) > 0 {
		existingBudgets := make(map[int]*ent.Budget, len(userIDs))
		for start := 0; start < len(userIDs); start += meterQueryChunk {
			end := min(start+meterQueryChunk, len(userIDs))
			rows, e := tx.Budget.Query().Where(budget.GateIDEQ(g.ID), budget.UserIDIn(userIDs[start:end]...)).All(ctx)
			if e != nil {
				return nil, nil, e
			}
			for _, b := range rows {
				existingBudgets[b.UserID] = b
			}
		}
		for _, uid := range userIDs {
			delta := plan.userDeltas[uid]
			b := existingBudgets[uid]
			if b == nil {
				if err = tx.Budget.Create().SetUserID(uid).SetGateID(g.ID).SetUsed(delta).SetRate(0).SetRatedAt(now).Exec(ctx); err != nil {
					return nil, nil, err
				}
				continue
			}
			rate := b.Rate
			if b.RatedAt != nil {
				if secs := now.Sub(*b.RatedAt).Seconds(); secs >= 1 {
					rate = 0.7*b.Rate + 0.3*float64(delta)/secs
				}
			}
			if err = b.Update().AddUsed(delta).SetRate(rate).SetRatedAt(now).Exec(ctx); err != nil {
				return nil, nil, err
			}
		}
	}

	// 4. samples ((scope, subject_id, at) 升序："gate" 先于 "user"，同 scope 内 subject_id 升序)
	if plan.fresh {
		if err = worker.recordTraffic(ctx, entsample.ScopeGate, g.ID, plan.gateTotal, now); err != nil {
			return nil, nil, err
		}
		sampleUserIDs := make([]int, 0, len(plan.sampleUsers))
		for uid := range plan.sampleUsers {
			sampleUserIDs = append(sampleUserIDs, uid)
		}
		slices.Sort(sampleUserIDs)
		for _, uid := range sampleUserIDs {
			if err = worker.recordTraffic(ctx, entsample.ScopeUser, uid, plan.sampleUsers[uid], now); err != nil {
				return nil, nil, err
			}
		}
	}

	// 5. rate_samples ((user_id, node_id, chain_id, at) 升序)
	if len(plan.rateAggs) > 0 {
		rateKeys := make([]meterRateKey, 0, len(plan.rateAggs))
		for k := range plan.rateAggs {
			rateKeys = append(rateKeys, k)
		}
		slices.SortFunc(rateKeys, compareRateKey)
		for _, k := range rateKeys {
			agg := plan.rateAggs[k]
			err = tx.RateSample.Create().
				SetUserID(k.userID).
				SetNodeID(k.nodeID).
				SetChainID(k.chainID).
				SetAt(k.at).
				SetBytes(agg.bytes).
				SetSeconds(agg.seconds).
				OnConflictColumns(ratesample.FieldUserID, ratesample.FieldNodeID, ratesample.FieldChainID, ratesample.FieldAt).
				AddBytes(agg.bytes).
				AddSeconds(agg.seconds).
				Exec(ctx)
			if err != nil {
				return nil, nil, err
			}
		}
	}

	// 6. credentials (id 升序)
	if len(plan.credWrites) > 0 {
		slices.SortFunc(plan.credWrites, func(a, b meterCredWrite) int {
			return cmp.Compare(a.id, b.id)
		})
		for _, cw := range plan.credWrites {
			if err = tx.Credential.UpdateOneID(cw.id).SetMeterEpoch(rep.Epoch).SetMeterUp(cw.up).SetMeterDown(cw.down).SetMeterAt(now).Exec(ctx); err != nil {
				return nil, nil, err
			}
		}
	}

	// 7. resources ((kind, key) 字典序升序)
	if err = applyMeterResourceWrites(ctx, tx.Client(), resWrites); err != nil {
		return nil, nil, err
	}

	// 8. gates (本 Gate 1 行)
	if err = tx.Gate.UpdateOneID(g.ID).SetMeterEpoch(rep.Epoch).SetMeterSeq(rep.Seq).Exec(ctx); err != nil {
		return nil, nil, err
	}

	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	return plan.affected, daily, nil
}

func sortedPositiveKeys(m map[int]int64) []int {
	out := make([]int, 0, len(m))
	for id, delta := range m {
		if delta > 0 {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

type meterRowPlan struct {
	fresh          bool
	gateTotal      int64
	affected       map[int]bool
	userDeltas     map[int]int64
	linkDeltas     map[int]int64
	sampleUsers    map[int]int64
	rateAggs       map[meterRateKey]meterRateAgg
	credWrites     []meterCredWrite
	resourceWrites []meterResourceWrite
}

func (s *Server) collectMeterRows(ctx context.Context, g *ent.Gate, gateNodes []*ent.Node, rep contracts.MeterReport, now time.Time, daily map[int]int64) (meterRowPlan, error) {
	// 历史：计数可用（fresh）时才记，这一分钟即使没有流量也记为 0；不可用时不记，图表显示为未知。
	fresh := rep.Status == "fresh" && g.Status == gate.StatusActive
	plan := meterRowPlan{
		fresh:       fresh,
		affected:    map[int]bool{},
		userDeltas:  map[int]int64{},
		linkDeltas:  map[int]int64{},
		sampleUsers: map[int]int64{},
		rateAggs:    map[meterRateKey]meterRateAgg{},
	}
	thresholdBytes := s.trafficLeakThresholdBytes(ctx)
	if len(gateNodes) == 0 {
		writes, err := s.collectRevokedMeterSamples(ctx, g, rep.Epoch, rep.Usage, now, thresholdBytes)
		if err != nil {
			return plan, err
		}
		plan.resourceWrites = writes
		return plan, nil
	}
	nodeIDs := make([]int, len(gateNodes))
	for i, n := range gateNodes {
		nodeIDs[i] = n.ID
	}
	credByKey := make(map[string]*ent.Credential, len(rep.Usage))
	if fresh {
		creds, err := s.Store.Ent.Credential.Query().Where(credential.NodeIDIn(nodeIDs...), credential.InternalEQ(false), credential.UserIDNotNil()).All(ctx)
		if err != nil {
			return plan, err
		}
		for _, cred := range creds {
			plan.sampleUsers[*cred.UserID] = 0
			credByKey[cred.StatsKey] = cred
		}
	}
	missingStatsKeys := make([]string, 0)
	for _, sample := range rep.Usage {
		if credByKey[sample.StatsKey] == nil {
			missingStatsKeys = append(missingStatsKeys, sample.StatsKey)
		}
	}
	for start := 0; start < len(missingStatsKeys); start += meterQueryChunk {
		end := min(start+meterQueryChunk, len(missingStatsKeys))
		creds, err := s.Store.Ent.Credential.Query().Where(credential.NodeIDIn(nodeIDs...), credential.StatsKeyIn(missingStatsKeys[start:end]...)).All(ctx)
		if err != nil {
			return plan, err
		}
		for _, cred := range creds {
			credByKey[cred.StatsKey] = cred
		}
	}

	nowUTC := now.UTC()
	minute := minuteOf(now)
	dayStr := nowUTC.Format("2006-01-02")
	var unknownSamples []contracts.MeterSample
	dailyAggs := map[string]*dailyUsage{}

	for _, sample := range rep.Usage {
		cred := credByKey[sample.StatsKey]
		if cred == nil {
			unknownSamples = append(unknownSamples, sample)
			continue
		}
		delta, ok := meterDelta(cred.MeterEpoch, cred.MeterUp, cred.MeterDown, rep.Epoch, sample.Up, sample.Down)
		if !ok {
			continue
		}
		plan.credWrites = append(plan.credWrites, meterCredWrite{
			id:   cred.ID,
			up:   sample.Up,
			down: sample.Down,
		})
		if fresh && !cred.Internal && cred.UserID != nil {
			if err := addRateAgg(plan.rateAggs, cred, rep.Epoch, sample.Down, now, minute); err != nil {
				return plan, err
			}
		}
		if delta > 0 {
			// 按天累计（中心本地日期），链路页显示每条路径今天的流量；内部凭据也记，用于出口一侧的连线。
			daily[cred.ID] += delta
		}
		if (fresh || delta > 0) && !cred.Internal && cred.ProbeParentID == nil && cred.UserID != nil {
			chain := 0
			if cred.ChainID != nil {
				chain = *cred.ChainID
			}
			key := fmt.Sprintf("%s:%d:%d:%d:%d", dayStr, g.ID, *cred.UserID, cred.NodeID, chain)
			agg := dailyAggs[key]
			if agg == nil {
				agg = &dailyUsage{Day: dayStr, GateID: g.ID, UserID: *cred.UserID, NodeID: cred.NodeID, ChainID: chain, ObservedAt: nowUTC}
				dailyAggs[key] = agg
			}
			if delta < 0 || agg.Bytes > math.MaxInt64-delta {
				return plan, fmt.Errorf("daily usage overflow")
			}
			agg.Bytes += delta
		}
		if cred.Internal || cred.UserID == nil {
			continue
		}
		uid := *cred.UserID
		plan.gateTotal += delta
		plan.sampleUsers[uid] += delta
		if delta == 0 {
			continue
		}
		plan.userDeltas[uid] += delta
		if cred.LinkID != nil {
			plan.linkDeltas[*cred.LinkID] += delta
		}
		plan.affected[uid] = true
	}

	if len(unknownSamples) > 0 {
		writes, err := s.collectRevokedMeterSamples(ctx, g, rep.Epoch, unknownSamples, now, thresholdBytes)
		if err != nil {
			return plan, err
		}
		plan.resourceWrites = append(plan.resourceWrites, writes...)
	}

	if len(dailyAggs) > 0 {
		keys := make([]string, 0, len(dailyAggs))
		for k := range dailyAggs {
			keys = append(keys, k)
		}
		existing, err := loadResourcesByKeys(ctx, s.Store.Ent, dailyUsageKind, keys)
		if err != nil {
			return plan, err
		}
		for _, key := range keys {
			delta := dailyAggs[key].Bytes
			v := *dailyAggs[key]
			v.Bytes = 0
			row := existing[key]
			if row != nil {
				if err = decodeResource(row, &v); err != nil {
					return plan, err
				}
			}
			if delta < 0 || v.Bytes > math.MaxInt64-delta {
				return plan, fmt.Errorf("daily usage overflow")
			}
			v.Bytes += delta
			v.ObservedAt = nowUTC
			wData, encErr := toMap(v)
			if encErr != nil {
				return plan, encErr
			}
			w := meterResourceWrite{kind: dailyUsageKind, key: key, ownerID: v.UserID, data: wData}
			if row != nil {
				w.existingID = row.ID
			}
			plan.resourceWrites = append(plan.resourceWrites, w)
		}
	}
	return plan, nil
}

// addRateAgg 汇总这条凭据这次上报窗口的下载量；纪元变化（内核重启）、间隔异常、没有下载时不记。
func addRateAgg(aggs map[meterRateKey]meterRateAgg, cred *ent.Credential, epoch string, down int64, now, minute time.Time) error {
	if cred.Internal || cred.UserID == nil || cred.MeterAt == nil || cred.MeterEpoch != epoch || down < cred.MeterDown {
		return nil
	}
	gap := now.Sub(*cred.MeterAt)
	bytes := down - cred.MeterDown
	if bytes <= 0 || gap < rateMinGap || gap > rateMaxGap {
		return nil
	}
	chainID := 0
	if cred.ChainID != nil {
		chainID = *cred.ChainID
	}
	key := meterRateKey{userID: *cred.UserID, nodeID: cred.NodeID, chainID: chainID, at: minute}
	agg := aggs[key]
	if bytes > math.MaxInt64-agg.bytes {
		return fmt.Errorf("rate sample overflow")
	}
	agg.bytes += bytes
	agg.seconds += gap.Seconds()
	aggs[key] = agg
	return nil
}

// todayTrafficDay 是按日流量缓存键里的日期段；与 dailyUsage、gateTrafficDaily、rule_meter 一样按 UTC 切日。
func todayTrafficDay(t time.Time) string { return t.UTC().Format("20060102") }

func dayTrafficKey(t time.Time, credID int) string {
	return "traffic-day:" + todayTrafficDay(t) + ":" + itoa(credID)
}

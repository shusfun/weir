package center

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/ratedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
)

func RollupPercentile(values []float64, percentile float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sort.Float64s(values)
	index := int(math.Ceil(percentile*float64(len(values)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(values) {
		index = len(values) - 1
	}
	v := values[index]
	return &v
}

func (s *Server) rollupLookback(ctx context.Context) time.Duration {
	days := 7
	if doc, err := s.retentionPolicy(ctx); err == nil && doc.Policy.DetailDays > 0 {
		days = doc.Policy.DetailDays
	}
	return time.Duration(days+1) * 24 * time.Hour
}

func (s *Server) RollupHistory(ctx context.Context, now time.Time) error {
	end := now.UTC().Add(time.Minute)
	start := end.Add(-s.rollupLookback(ctx))
	return s.rollupGateRange(ctx, 0, start, end, now.UTC())
}

func floatPtrEqual(a, b *float64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return math.Abs(*a-*b) <= 1e-9
}

func gateHourlyEqual(row *ent.GateHourlyRollup, st gateSampleStats) bool {
	return row.SampleCount == st.count &&
		row.OnlineMinutes == st.onlineMinutes &&
		floatPtrEqual(row.CPUAvg, st.cpuAvg) &&
		floatPtrEqual(row.CPUMax, st.cpuMax) &&
		floatPtrEqual(row.MemAvg, st.memAvg) &&
		floatPtrEqual(row.MemMax, st.memMax) &&
		floatPtrEqual(row.DiskMax, st.diskMax) &&
		floatPtrEqual(row.Load1Avg, st.loadAvg) &&
		floatPtrEqual(row.StealAvg, st.stealAvg) &&
		floatPtrEqual(row.RxBpsAvg, st.rxAvg) &&
		floatPtrEqual(row.TxBpsAvg, st.txAvg)
}

func gateDailyEqual(row *ent.GateDailyRollup, st gateSampleStats) bool {
	return row.SampleCount == st.count &&
		row.OnlineMinutes == st.onlineMinutes &&
		floatPtrEqual(row.UptimePct, st.uptimePct) &&
		row.RxBytes == st.rxBytes &&
		row.TxBytes == st.txBytes &&
		floatPtrEqual(row.CPUAvg, st.cpuAvg) &&
		floatPtrEqual(row.CPUMax, st.cpuMax) &&
		floatPtrEqual(row.MemAvg, st.memAvg) &&
		floatPtrEqual(row.MemMax, st.memMax) &&
		floatPtrEqual(row.DiskMax, st.diskMax) &&
		floatPtrEqual(row.Load1Avg, st.loadAvg) &&
		floatPtrEqual(row.StealAvg, st.stealAvg) &&
		floatPtrEqual(row.RxBpsAvg, st.rxAvg) &&
		floatPtrEqual(row.TxBpsAvg, st.txAvg)
}

func rateHourlyEqual(row *ent.RateHourlyRollup, nodeName string, p50, p90, maxBps *float64, validMinutes int, total int64) bool {
	return row.NodeName == nodeName &&
		floatPtrEqual(row.P50Bps, p50) &&
		floatPtrEqual(row.P90Bps, p90) &&
		floatPtrEqual(row.MaxBps, maxBps) &&
		row.ValidMinutes == validMinutes &&
		row.TotalBytes == total
}

func rateDailyEqual(row *ent.RateDailyRollup, nodeName string, p50, p90, peak, maxBps *float64, validMinutes int, total int64) bool {
	return row.NodeName == nodeName &&
		floatPtrEqual(row.P50Bps, p50) &&
		floatPtrEqual(row.P90Bps, p90) &&
		floatPtrEqual(row.PeakP90Bps, peak) &&
		floatPtrEqual(row.MaxBps, maxBps) &&
		row.ValidMinutes == validMinutes &&
		row.TotalBytes == total
}

func (s *Server) rollupGateRange(ctx context.Context, gid int, start, end, now time.Time) error {
	batch := s.pruneBatchSize()
	type gateBucket struct{ rows []*ent.Sample }
	hourly := map[string]*gateBucket{}
	daily := map[string]*gateBucket{}
	lastSampleID := 0
	for {
		query := s.Store.Ent.Sample.Query().
			Where(sample.ScopeEQ(sample.ScopeGate), sample.AtGTE(start), sample.AtLT(end), sample.IDGT(lastSampleID)).
			Order(ent.Asc(sample.FieldID)).
			Limit(batch)
		if gid > 0 {
			query = query.Where(sample.SubjectIDEQ(gid))
		}
		rows, err := query.All(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			lastSampleID = row.ID
			hour := row.At.UTC().Truncate(time.Hour)
			day := row.At.UTC().Format("2006-01-02")
			hk, dk := itoa(row.SubjectID)+":"+hour.Format(time.RFC3339), itoa(row.SubjectID)+":"+day
			if hourly[hk] == nil {
				hourly[hk] = &gateBucket{}
			}
			hourly[hk].rows = append(hourly[hk].rows, row)
			if daily[dk] == nil {
				daily[dk] = &gateBucket{}
			}
			daily[dk].rows = append(daily[dk].rows, row)
		}
		if len(rows) < batch {
			break
		}
	}

	if len(hourly) > 0 {
		existingHourly := map[string]*ent.GateHourlyRollup{}
		hq := s.Store.Ent.GateHourlyRollup.Query().
			Where(gatehourlyrollup.BucketAtGTE(start.UTC().Truncate(time.Hour)), gatehourlyrollup.BucketAtLT(end.UTC().Truncate(time.Hour).Add(time.Hour)))
		if gid > 0 {
			hq = hq.Where(gatehourlyrollup.GateIDEQ(gid))
		}
		if rows, err := hq.All(ctx); err != nil {
			return err
		} else {
			for _, r := range rows {
				existingHourly[itoa(r.GateID)+":"+r.BucketAt.UTC().Format(time.RFC3339)] = r
			}
		}
		for key, b := range hourly {
			id, bucket := parseGateBucket(key)
			stats := summarizeGateSamples(b.rows)
			stats.onlineMinutes = countSampleMinutes(b.rows, 60)
			if cur := existingHourly[key]; cur != nil && gateHourlyEqual(cur, stats) {
				continue
			}
			if err := upsertGateHourly(ctx, s.Store.Ent, id, bucket, stats); err != nil {
				return err
			}
		}
	}

	startDay := start.UTC().Truncate(24 * time.Hour)
	endDay := end.UTC().Add(24 * time.Hour).Truncate(24 * time.Hour)
	type trafficTotals struct{ rx, tx int64 }
	trafficByDay := map[string]trafficTotals{}
	lastResID := 0
	for {
		trafficQuery := s.Store.Ent.Resource.Query().
			Where(resource.KindEQ(gateTrafficDailyKind), resource.IDGT(lastResID)).
			Order(ent.Asc(resource.FieldID)).
			Limit(batch)
		if gid > 0 {
			trafficQuery = trafficQuery.Where(resource.OwnerIDEQ(gid))
		}
		trafficRows, err := trafficQuery.All(ctx)
		if err != nil {
			return err
		}
		if len(trafficRows) == 0 {
			break
		}
		for _, row := range trafficRows {
			lastResID = row.ID
			var traffic gateTrafficDaily
			if err := decodeResource(row, &traffic); err != nil {
				slog.Warn("rollup skipping malformed gateTrafficDaily row", "resource_id", row.ID, "err", redact(err.Error()))
				continue
			}
			if traffic.GateID == 0 {
				traffic.GateID = row.OwnerID
			}
			if traffic.GateID == 0 || gid > 0 && traffic.GateID != gid {
				continue
			}
			dayStart, parseErr := time.ParseInLocation("2006-01-02", traffic.Day, time.UTC)
			if parseErr != nil {
				slog.Warn("rollup skipping invalid gateTrafficDaily day", "resource_id", row.ID, "day", traffic.Day)
				continue
			}
			if dayStart.Before(startDay) || !dayStart.Before(endDay) {
				continue
			}
			if traffic.RX > uint64(^uint64(0)>>1) || traffic.TX > uint64(^uint64(0)>>1) {
				slog.Warn("rollup skipping overflowing gateTrafficDaily total", "resource_id", row.ID, "day", traffic.Day)
				continue
			}
			dk := itoa(traffic.GateID) + ":" + traffic.Day
			if daily[dk] == nil {
				daily[dk] = &gateBucket{}
			}
			trafficByDay[dk] = trafficTotals{rx: int64(traffic.RX), tx: int64(traffic.TX)}
		}
		if len(trafficRows) < batch {
			break
		}
	}

	if len(daily) > 0 {
		existingDaily := map[string]*ent.GateDailyRollup{}
		dq := s.Store.Ent.GateDailyRollup.Query().
			Where(gatedailyrollup.DayGTE(startDay.Format("2006-01-02")), gatedailyrollup.DayLT(endDay.Format("2006-01-02")))
		if gid > 0 {
			dq = dq.Where(gatedailyrollup.GateIDEQ(gid))
		}
		if rows, err := dq.All(ctx); err != nil {
			return err
		} else {
			for _, r := range rows {
				existingDaily[itoa(r.GateID)+":"+r.Day] = r
			}
		}
		for key, b := range daily {
			id, day := parseGateDay(key)
			stats := summarizeGateSamples(b.rows)
			stats.onlineMinutes = countSampleMinutes(b.rows, 1440)
			dayStart, parseErr := time.ParseInLocation("2006-01-02", day, time.UTC)
			if parseErr != nil {
				slog.Warn("rollup skipping invalid daily bucket key", "key", key)
				continue
			}
			elapsed := 1440
			if now.Before(dayStart.AddDate(0, 0, 1)) {
				elapsed = max(1, int(now.Sub(dayStart)/time.Minute))
			}
			elapsed = min(1440, elapsed)
			percent := min(100, float64(stats.onlineMinutes)/float64(elapsed)*100)
			stats.uptimePct = &percent
			if tot, ok := trafficByDay[key]; ok {
				stats.rxBytes, stats.txBytes = tot.rx, tot.tx
			}
			if cur := existingDaily[key]; cur != nil && gateDailyEqual(cur, stats) {
				continue
			}
			if err := upsertGateDaily(ctx, s.Store.Ent, id, day, stats); err != nil {
				return err
			}
		}
	}
	return s.rollupRateSamples(ctx, gid, start, end)
}

type gateSampleStats struct {
	cpuAvg, cpuMax, memAvg, memMax, diskMax, loadAvg, stealAvg, rxAvg, txAvg *float64
	count, onlineMinutes                                                     int
	uptimePct                                                                *float64
	rxBytes, txBytes                                                         int64
}

func summarizeGateSamples(rows []*ent.Sample) gateSampleStats {
	var st gateSampleStats
	var cpu, mem, load, steal, rx, tx float64
	var cn, mn, ln, sn, rn, tn int
	for _, r := range rows {
		st.count++
		if r.CPU != nil {
			cpu += *r.CPU
			cn++
			if st.cpuMax == nil || *r.CPU > *st.cpuMax {
				v := *r.CPU
				st.cpuMax = &v
			}
		}
		if r.MemUsed != nil {
			v := float64(*r.MemUsed)
			mem += v
			mn++
			if st.memMax == nil || v > *st.memMax {
				st.memMax = &v
			}
		}
		if r.DiskUsed != nil {
			v := float64(*r.DiskUsed)
			if st.diskMax == nil || v > *st.diskMax {
				st.diskMax = &v
			}
		}
		if r.Load1 != nil {
			load += *r.Load1
			ln++
		}
		if r.CPUSteal != nil {
			steal += *r.CPUSteal
			sn++
		}
		if r.NetRxBps != nil {
			rx += *r.NetRxBps
			rn++
		}
		if r.NetTxBps != nil {
			tx += *r.NetTxBps
			tn++
		}
	}
	avg := func(sum float64, n int) *float64 {
		if n == 0 {
			return nil
		}
		v := sum / float64(n)
		return &v
	}
	st.cpuAvg = avg(cpu, cn)
	st.memAvg = avg(mem, mn)
	st.loadAvg = avg(load, ln)
	st.stealAvg = avg(steal, sn)
	st.rxAvg = avg(rx, rn)
	st.txAvg = avg(tx, tn)
	return st
}
func parseGateBucket(key string) (int, time.Time) {
	parts := strings.SplitN(key, ":", 2)
	id := atoiOr(parts[0])
	t, _ := time.Parse(time.RFC3339, parts[1])
	return id, t
}
func parseGateDay(key string) (int, string) {
	parts := strings.SplitN(key, ":", 2)
	return atoiOr(parts[0]), parts[1]
}
func countSampleMinutes(rows []*ent.Sample, limit int) int {
	minutes := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		minutes[row.At.UTC().Unix()/60] = struct{}{}
	}
	return min(limit, len(minutes))
}

func upsertGateHourly(ctx context.Context, db *ent.Client, id int, at time.Time, st gateSampleStats) error {
	c := db.GateHourlyRollup.Create().SetGateID(id).SetBucketAt(at).SetSampleCount(st.count).SetOnlineMinutes(st.onlineMinutes).SetNillableCPUAvg(st.cpuAvg).SetNillableCPUMax(st.cpuMax).SetNillableMemAvg(st.memAvg).SetNillableMemMax(st.memMax).SetNillableDiskMax(st.diskMax).SetNillableLoad1Avg(st.loadAvg).SetNillableStealAvg(st.stealAvg).SetNillableRxBpsAvg(st.rxAvg).SetNillableTxBpsAvg(st.txAvg)
	return c.OnConflictColumns(gatehourlyrollup.FieldGateID, gatehourlyrollup.FieldBucketAt).UpdateNewValues().Exec(ctx)
}
func upsertGateDaily(ctx context.Context, db *ent.Client, id int, day string, st gateSampleStats) error {
	c := db.GateDailyRollup.Create().SetGateID(id).SetDay(day).SetSampleCount(st.count).SetOnlineMinutes(st.onlineMinutes).SetNillableUptimePct(st.uptimePct).SetRxBytes(st.rxBytes).SetTxBytes(st.txBytes).SetNillableCPUAvg(st.cpuAvg).SetNillableCPUMax(st.cpuMax).SetNillableMemAvg(st.memAvg).SetNillableMemMax(st.memMax).SetNillableDiskMax(st.diskMax).SetNillableLoad1Avg(st.loadAvg).SetNillableStealAvg(st.stealAvg).SetNillableRxBpsAvg(st.rxAvg).SetNillableTxBpsAvg(st.txAvg)
	return c.OnConflictColumns(gatedailyrollup.FieldGateID, gatedailyrollup.FieldDay).UpdateNewValues().Exec(ctx)
}

func (s *Server) flushGateRollups(ctx context.Context, gid int, now time.Time) error {
	end := now.UTC().Add(time.Minute)
	return s.rollupGateRange(ctx, gid, end.Add(-s.rollupLookback(ctx)), end, now.UTC())
}

func rollupRateRows(rows []*ent.RateSample) (p50, p90, max *float64, total int64) {
	values := make([]float64, 0, len(rows))
	for _, r := range rows {
		if r.Bytes < rateMinMinuteBytes || r.Seconds <= 0 {
			continue
		}
		values = append(values, float64(r.Bytes)/r.Seconds)
		total += r.Bytes
	}
	p50 = RollupPercentile(values, .5)
	p90 = RollupPercentile(values, .9)
	if len(values) > 0 {
		v := values[0]
		for _, x := range values[1:] {
			if x > v {
				v = x
			}
		}
		max = &v
	}
	return
}

type rateRollupKey struct {
	gateID, nodeID, chainID int
	nodeName                string
	bucket                  time.Time
	day                     string
}

type rateBucket struct {
	rows []*ent.RateSample
}

func (s *Server) rollupRateSamples(ctx context.Context, gid int, start, end time.Time) error {
	nodesQuery := s.Store.Ent.Node.Query()
	if gid > 0 {
		nodesQuery = nodesQuery.Where(node.GateIDEQ(gid))
	}
	nodes, err := nodesQuery.All(ctx)
	if err != nil {
		return err
	}
	gateByNode, nameByNode := make(map[int]int, len(nodes)), make(map[int]string, len(nodes))
	gateByChain, nameByChain := map[int]int{}, map[int]string{}
	nodeIDs := make([]int, 0, len(nodes))
	for _, n := range nodes {
		gateByNode[n.ID], nameByNode[n.ID] = n.GateID, n.Name
		nodeIDs = append(nodeIDs, n.ID)
	}
	archives, err := s.Store.Ent.GateArchive.Query().All(ctx)
	chainIDs := make([]int, 0)
	if err != nil {
		return err
	}
	for _, archive := range archives {
		if gid > 0 && archive.GateID != gid {
			continue
		}
		for key, name := range archive.NodeNamesJSON {
			if strings.HasPrefix(key, "node:") {
				id := atoiOr(strings.TrimPrefix(key, "node:"))
				nameByNode[id], gateByNode[id] = name, archive.GateID
				if !slices.Contains(nodeIDs, id) {
					nodeIDs = append(nodeIDs, id)
				}
			}
			if strings.HasPrefix(key, "chain:") {
				id := atoiOr(strings.TrimPrefix(key, "chain:"))
				nameByChain[id], gateByChain[id] = name, archive.GateID
				if !slices.Contains(chainIDs, id) {
					chainIDs = append(chainIDs, id)
				}
			}
		}
	}
	chainsQuery := s.Store.Ent.Chain.Query()
	if gid > 0 {
		if len(nodeIDs) == 0 {
			return nil
		}
		chainsQuery = chainsQuery.Where(chain.EntryNodeIDIn(nodeIDs...))
	}
	chains, err := chainsQuery.All(ctx)
	if err != nil {
		return err
	}
	for _, ch := range chains {
		if gateID, ok := gateByNode[ch.EntryNodeID]; ok {
			gateByChain[ch.ID], nameByChain[ch.ID] = gateID, ch.Name
			chainIDs = append(chainIDs, ch.ID)
		}
	}
	if len(nodeIDs) == 0 && len(chainIDs) == 0 {
		return nil
	}
	batch := s.pruneBatchSize()
	hourly, daily := map[rateRollupKey]*rateBucket{}, map[rateRollupKey]*rateBucket{}
	lastRateID := 0
	for {
		rows, err := s.Store.Ent.RateSample.Query().
			Where(ratesample.AtGTE(start), ratesample.AtLT(end), ratesample.IDGT(lastRateID), ratesample.Or(ratesample.NodeIDIn(nodeIDs...), ratesample.ChainIDIn(chainIDs...))).
			Order(ent.Asc(ratesample.FieldID)).
			Limit(batch).
			All(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			lastRateID = row.ID
			gateID, nodeName := gateByNode[row.NodeID], nameByNode[row.NodeID]
			if row.NodeID == 0 && row.ChainID > 0 {
				gateID, nodeName = gateByChain[row.ChainID], nameByChain[row.ChainID]
			}
			if gateID == 0 || gid > 0 && gateID != gid {
				continue
			}
			at := row.At.UTC()
			hk := rateRollupKey{gateID: gateID, nodeID: row.NodeID, chainID: row.ChainID, nodeName: nodeName, bucket: at.Truncate(time.Hour)}
			dk := hk
			dk.bucket, dk.day = time.Time{}, at.Format("2006-01-02")
			if hourly[hk] == nil {
				hourly[hk] = &rateBucket{}
			}
			if daily[dk] == nil {
				daily[dk] = &rateBucket{}
			}
			hourly[hk].rows, daily[dk].rows = append(hourly[hk].rows, row), append(daily[dk].rows, row)
		}
		if len(rows) < batch {
			break
		}
	}

	if len(hourly) > 0 {
		type rhKey struct {
			gateID, nodeID, chainID int
			bucket                  time.Time
		}
		existingHourly := map[rhKey]*ent.RateHourlyRollup{}
		rhq := s.Store.Ent.RateHourlyRollup.Query().
			Where(ratehourlyrollup.BucketAtGTE(start.UTC().Truncate(time.Hour)), ratehourlyrollup.BucketAtLT(end.UTC().Truncate(time.Hour).Add(time.Hour)))
		if gid > 0 {
			rhq = rhq.Where(ratehourlyrollup.GateIDEQ(gid))
		}
		if rows, err := rhq.All(ctx); err != nil {
			return err
		} else {
			for _, r := range rows {
				existingHourly[rhKey{gateID: r.GateID, nodeID: r.NodeID, chainID: r.ChainID, bucket: r.BucketAt.UTC().Truncate(time.Hour)}] = r
			}
		}
		for key, bucket := range hourly {
			p50, p90, maxBps, total := rollupRateRows(bucket.rows)
			validMinutes := rateValidMinutes(bucket.rows)
			if cur := existingHourly[rhKey{gateID: key.gateID, nodeID: key.nodeID, chainID: key.chainID, bucket: key.bucket}]; cur != nil && rateHourlyEqual(cur, key.nodeName, p50, p90, maxBps, validMinutes, total) {
				continue
			}
			if err := s.Store.Ent.RateHourlyRollup.Create().SetGateID(key.gateID).SetNodeID(key.nodeID).SetChainID(key.chainID).SetBucketAt(key.bucket).SetNodeName(key.nodeName).SetNillableP50Bps(p50).SetNillableP90Bps(p90).SetNillableMaxBps(maxBps).SetValidMinutes(validMinutes).SetTotalBytes(total).OnConflictColumns(ratehourlyrollup.FieldGateID, ratehourlyrollup.FieldNodeID, ratehourlyrollup.FieldChainID, ratehourlyrollup.FieldBucketAt).UpdateNewValues().Exec(ctx); err != nil {
				return err
			}
		}
	}

	if len(daily) > 0 {
		type rdKey struct {
			gateID, nodeID, chainID int
			day                     string
		}
		existingDaily := map[rdKey]*ent.RateDailyRollup{}
		rdq := s.Store.Ent.RateDailyRollup.Query().
			Where(ratedailyrollup.DayGTE(start.UTC().Format("2006-01-02")), ratedailyrollup.DayLTE(end.UTC().Format("2006-01-02")))
		if gid > 0 {
			rdq = rdq.Where(ratedailyrollup.GateIDEQ(gid))
		}
		if rows, err := rdq.All(ctx); err != nil {
			return err
		} else {
			for _, r := range rows {
				existingDaily[rdKey{gateID: r.GateID, nodeID: r.NodeID, chainID: r.ChainID, day: r.Day}] = r
			}
		}
		for key, bucket := range daily {
			p50, p90, maxBps, total := rollupRateRows(bucket.rows)
			peak := rollupPeakP90(bucket.rows)
			validMinutes := rateValidMinutes(bucket.rows)
			if cur := existingDaily[rdKey{gateID: key.gateID, nodeID: key.nodeID, chainID: key.chainID, day: key.day}]; cur != nil && rateDailyEqual(cur, key.nodeName, p50, p90, peak, maxBps, validMinutes, total) {
				continue
			}
			if err := s.Store.Ent.RateDailyRollup.Create().SetGateID(key.gateID).SetNodeID(key.nodeID).SetChainID(key.chainID).SetDay(key.day).SetNodeName(key.nodeName).SetNillableP50Bps(p50).SetNillableP90Bps(p90).SetNillablePeakP90Bps(peak).SetNillableMaxBps(maxBps).SetValidMinutes(validMinutes).SetTotalBytes(total).OnConflictColumns(ratedailyrollup.FieldGateID, ratedailyrollup.FieldNodeID, ratedailyrollup.FieldChainID, ratedailyrollup.FieldDay).UpdateNewValues().Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func upsertRateHourly(ctx context.Context, db *ent.Client, key rateRollupKey, rows []*ent.RateSample) error {
	p50, p90, maxBps, total := rollupRateRows(rows)
	validMinutes := rateValidMinutes(rows)
	return db.RateHourlyRollup.Create().SetGateID(key.gateID).SetNodeID(key.nodeID).SetChainID(key.chainID).SetBucketAt(key.bucket).SetNodeName(key.nodeName).SetNillableP50Bps(p50).SetNillableP90Bps(p90).SetNillableMaxBps(maxBps).SetValidMinutes(validMinutes).SetTotalBytes(total).OnConflictColumns(ratehourlyrollup.FieldGateID, ratehourlyrollup.FieldNodeID, ratehourlyrollup.FieldChainID, ratehourlyrollup.FieldBucketAt).UpdateNewValues().Exec(ctx)
}

func rollupPeakP90(rows []*ent.RateSample) *float64 {
	peakValues := make([]float64, 0, len(rows))
	for _, row := range rows {
		hour := row.At.UTC().Hour()
		if hour >= 12 && hour < 16 && row.Bytes >= rateMinMinuteBytes && row.Seconds > 0 {
			peakValues = append(peakValues, float64(row.Bytes)/row.Seconds)
		}
	}
	return RollupPercentile(peakValues, .9)
}

func upsertRateDaily(ctx context.Context, db *ent.Client, key rateRollupKey, rows []*ent.RateSample) error {
	p50, p90, maxBps, total := rollupRateRows(rows)
	peak := rollupPeakP90(rows)
	return db.RateDailyRollup.Create().SetGateID(key.gateID).SetNodeID(key.nodeID).SetChainID(key.chainID).SetDay(key.day).SetNodeName(key.nodeName).SetNillableP50Bps(p50).SetNillableP90Bps(p90).SetNillablePeakP90Bps(peak).SetNillableMaxBps(maxBps).SetValidMinutes(rateValidMinutes(rows)).SetTotalBytes(total).OnConflictColumns(ratedailyrollup.FieldGateID, ratedailyrollup.FieldNodeID, ratedailyrollup.FieldChainID, ratedailyrollup.FieldDay).UpdateNewValues().Exec(ctx)
}

func rateValidMinutes(rows []*ent.RateSample) int {
	minutes := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		if row.Bytes >= rateMinMinuteBytes && row.Seconds > 0 {
			minutes[row.At.UTC().Unix()/60] = struct{}{}
		}
	}
	return len(minutes)
}

func gateDailyTraffic(ctx context.Context, db *ent.Client, gid int, day string) (int64, int64, error) {
	key := day + ":" + itoa(gid)
	row, err := db.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind), resource.KeyEQ(key)).Only(ctx)
	if ent.IsNotFound(err) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	var daily gateTrafficDaily
	if err := decodeResource(row, &daily); err != nil {
		return 0, 0, err
	}
	if daily.RX > uint64(^uint64(0)>>1) || daily.TX > uint64(^uint64(0)>>1) {
		return 0, 0, errors.New("gate traffic daily total exceeds signed rollup range")
	}
	return int64(daily.RX), int64(daily.TX), nil
}

package center

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/workertask"
	"github.com/shusfun/weir/packages/contracts"
)

var errGateHistoryNotFound = errors.New("gate_not_found")

func minuteOf(t time.Time) time.Time { return t.UTC().Truncate(time.Minute) }

// recordTraffic 累加一分钟内的流量；delta 为 0 也写一条，表示这一分钟「已知为 0」。
func (s *Server) recordTraffic(ctx context.Context, scope sample.Scope, id int, delta int64, now time.Time) error {
	return s.Store.Ent.Sample.Create().SetScope(scope).SetSubjectID(id).SetAt(minuteOf(now)).SetTraffic(delta).
		OnConflictColumns(sample.FieldScope, sample.FieldSubjectID, sample.FieldAt).AddTraffic(delta).Exec(ctx)
}

// recordHost 记下 VPS 这一分钟的主机观测；读取失败的字段保持为空（未知）。
func (s *Server) recordHost(ctx context.Context, gid int, h *contracts.HostSample, now time.Time) {
	s.tasks.note("resource-samples", s.recordResourceHost(ctx, sample.ScopeGate, gid, h, now))
	// 体检里只有 DNS 污染有对应的白名单修复，其余项只展示。
	if h != nil && h.Health != nil && h.Health.DNS != nil && *h.Health.DNS == "polluted" {
		s.triggerOps(ctx, gid, "host.health", "体检发现系统 DNS 被污染")
	}
}

func (s *Server) recordResourceHost(ctx context.Context, scope sample.Scope, id int, h *contracts.HostSample, now time.Time) error {
	if h == nil || (!h.ObservedAt.IsZero() && (now.Sub(h.ObservedAt) > 90*time.Second || h.ObservedAt.After(now.Add(time.Minute)))) {
		return nil
	}
	trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	processes := map[string]contracts.ProcessSample{}
	for name, p := range h.Processes {
		if p.ObservedAt.IsZero() || now.Sub(p.ObservedAt) > 90*time.Second || p.ObservedAt.After(now.Add(time.Minute)) {
			p.State, p.CPUPercent, p.MemoryRSS, p.Error = "unknown", nil, nil, "观测已过期"
		}
		processes[name] = p
	}
	var cpuSteal *float64
	if h.Health != nil {
		cpuSteal = h.Health.CPUSteal
	}
	c := s.Store.Ent.Sample.Create().
		SetScope(scope).
		SetSubjectID(id).
		SetAt(minuteOf(now)).
		SetNillableCPU(h.CPUPercent).
		SetNillableLoad1(h.Load1).
		SetNillableCPUSteal(cpuSteal).
		SetNillableNetRxBps(h.NetRxBps).
		SetNillableNetTxBps(h.NetTxBps).
		SetProcesses(processes).
		SetObservationID(h.ObservationID).
		SetTraceID(trace.ID)
	if h.MemUsed != nil && h.MemTotal != nil {
		c.SetMemUsed(int64(*h.MemUsed)).SetMemTotal(int64(*h.MemTotal))
	}
	if h.DiskUsed != nil && h.DiskTotal != nil {
		c.SetDiskUsed(int64(*h.DiskUsed)).SetDiskTotal(int64(*h.DiskTotal))
	}
	return c.OnConflictColumns(sample.FieldScope, sample.FieldSubjectID, sample.FieldAt).
		UpdateCPU().
		UpdateLoad1().
		UpdateCPUSteal().
		UpdateNetRxBps().
		UpdateNetTxBps().
		UpdateMemUsed().
		UpdateMemTotal().
		UpdateDiskUsed().
		UpdateDiskTotal().
		UpdateProcesses().
		UpdateObservationID().
		UpdateTraceID().
		Exec(ctx)
}

const (
	pruneMaxBatches = 10
	pruneTimeBudget = 2 * time.Second
)

func (s *Server) pruneBatchSize() int {
	b := s.Config.Store.Maintenance.Effective().RecordBatch
	if b <= 0 {
		return 500
	}
	return b
}

// pruneInBatches 在单次维护周期内执行有限多批清理，兼顾追赶写入速率与避免长事务垄断写锁。
func pruneInBatches(ctx context.Context, batch int, step func(ctx context.Context, batch int) (int, error)) (total int, err error) {
	if batch <= 0 {
		batch = 500
	}
	deadline := time.Now().Add(pruneTimeBudget)
	for i := 0; i < pruneMaxBatches; i++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return total, ctxErr
		}
		n, stepErr := step(ctx, batch)
		total += n
		if stepErr != nil {
			return total, stepErr
		}
		if n < batch || !time.Now().Before(deadline) {
			break
		}
	}
	return total, nil
}

// PruneSamples 删除超过保留期的记录（每 10 分钟一次）。
func (s *Server) PruneSamples(ctx context.Context, now time.Time) error {
	if ok, err := s.Store.KV.SetNX(ctx, "sample-prune", "1", 10*time.Minute); err != nil || !ok {
		return err
	}
	doc, err := s.retentionPolicy(ctx)
	if err != nil {
		return err
	}
	batch := s.pruneBatchSize()
	cutoff := now.AddDate(0, 0, -doc.Policy.DetailDays)
	_, err = pruneInBatches(ctx, batch, func(ctx context.Context, limit int) (int, error) {
		ids, qerr := s.Store.Ent.Sample.Query().Where(sample.AtLT(cutoff)).Order(sample.ByAt()).Limit(limit).IDs(ctx)
		if qerr != nil || len(ids) == 0 {
			return 0, qerr
		}
		return s.Store.Ent.Sample.Delete().Where(sample.IDIn(ids...), sample.AtLT(cutoff)).Exec(ctx)
	})
	if perr := s.prunePulls(ctx, now); err == nil {
		err = perr
	}
	if rerr := s.pruneRates(ctx, now); err == nil {
		err = rerr
	}
	if rerr := s.pruneDailyUsage(ctx, now, doc.Policy.DailyDays); err == nil {
		err = rerr
	}
	if rerr := s.pruneHistoryRollups(ctx, now, doc.Policy); err == nil {
		err = rerr
	}
	if cerr := s.pruneClientLineStats(ctx, now, doc.Policy); err == nil {
		err = cerr
	}
	// 链路页每 30 秒续一次实时上报：这类动作只在当时有用，一小时后删掉，不留在动作记录里。
	actionCutoff := now.Add(-time.Hour)
	_, aerr := pruneInBatches(ctx, batch, func(ctx context.Context, limit int) (int, error) {
		actions, qerr := s.Store.Ent.GateAction.Query().Where(gateaction.KindEQ(contracts.ActionLiveStart), gateaction.CreatedAtLT(actionCutoff)).Limit(limit).IDs(ctx)
		if qerr != nil || len(actions) == 0 {
			return 0, qerr
		}
		if perr := s.pruneLiveActions(ctx, actions); perr != nil {
			return 0, perr
		}
		return len(actions), nil
	})
	if err == nil {
		err = aerr
	}
	if terr := s.pruneTrafficLeakData(ctx, now); err == nil {
		err = terr
	}
	if gerr := s.pruneGateTrafficDaily(ctx, now, doc.Policy.DailyDays); err == nil {
		err = gerr
	}
	if cerr := s.pruneClientGeoMinutes(ctx, now); err == nil {
		err = cerr
	}
	return err
}

func (s *Server) pruneLiveActions(ctx context.Context, ids []int) error {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := resolveDeletedActions(ctx, tx, ids); err != nil {
		return err
	}
	if _, err := tx.GateAction.Delete().Where(gateaction.IDIn(ids...)).Exec(ctx); err != nil {
		return err
	}
	return tx.Commit()
}

func resolveDeletedActions(ctx context.Context, tx *ent.Tx, ids []int) error {
	return tx.WorkerTask.Update().Where(workertask.LegacyIDIn(ids...), workertask.ProjectionAfterGTE(0)).
		SetProjectionAfter(-1).Exec(ctx)
}

// Point 是图表上的一个点；指针为空表示这段时间没有数据（未知）。
type Point struct {
	Processes map[string]contracts.ProcessSample `json:"processes,omitempty"`
	At        time.Time                          `json:"at"`
	Traffic   *int64                             `json:"traffic"`
	CPU       *float64                           `json:"cpu,omitempty"`
	CPUMax    *float64                           `json:"cpu_max,omitempty"`
	MemUsed   *int64                             `json:"mem_used,omitempty"`
	MemTotal  *int64                             `json:"mem_total,omitempty"`
	MemPct    *float64                           `json:"mem_pct,omitempty"`
	Disk      *int64                             `json:"disk_used,omitempty"`
	DiskMax   *int64                             `json:"disk_total,omitempty"`
	DiskPct   *float64                           `json:"disk_pct,omitempty"`
	Load1     *float64                           `json:"load1,omitempty"`
	CPUSteal  *float64                           `json:"cpu_steal,omitempty"`
	NetRxBps  *float64                           `json:"net_rx_bps,omitempty"`
	NetTxBps  *float64                           `json:"net_tx_bps,omitempty"`
	UptimePct *float64                           `json:"uptime_pct,omitempty"`
}

func bucketHistorySamples(scope sample.Scope, rows []*ent.Sample, start, end time.Time, step time.Duration, includeCPUMax bool) []Point {
	n := int(end.Sub(start) / step)
	out := make([]Point, n)
	cpuN := make([]int, n)
	loadN := make([]int, n)
	stealN := make([]int, n)
	rxN := make([]int, n)
	txN := make([]int, n)
	procN := make([]map[string]int, n)
	for i := range out {
		out[i].At = start.Add(time.Duration(i) * step)
	}
	addAvg := func(dst **float64, cnt *int, v *float64) {
		if v == nil {
			return
		}
		sum := *v
		if *dst != nil {
			sum += **dst
		}
		*dst = &sum
		*cnt++
	}
	for _, r := range rows {
		i := int(r.At.Sub(start) / step)
		if i < 0 || i >= n {
			continue
		}
		p := &out[i]
		if scope != sample.ScopeCenter {
			t := r.Traffic
			if p.Traffic != nil {
				t += *p.Traffic
			}
			p.Traffic = &t
		}
		if len(r.Processes) > 0 {
			if p.Processes == nil {
				p.Processes = map[string]contracts.ProcessSample{}
				procN[i] = map[string]int{}
			}
			for name, cur := range r.Processes {
				prev := p.Processes[name]
				if cur.CPUPercent != nil {
					v := *cur.CPUPercent
					if prev.CPUPercent != nil {
						v += *prev.CPUPercent
					}
					cur.CPUPercent = &v
					procN[i][name]++
				} else {
					cur.CPUPercent = prev.CPUPercent
				}
				p.Processes[name] = cur
			}
		}
		addAvg(&p.CPU, &cpuN[i], r.CPU)
		if includeCPUMax && r.CPU != nil {
			if p.CPUMax == nil || *r.CPU > *p.CPUMax {
				v := *r.CPU
				p.CPUMax = &v
			}
		}
		addAvg(&p.Load1, &loadN[i], r.Load1)
		addAvg(&p.CPUSteal, &stealN[i], r.CPUSteal)
		addAvg(&p.NetRxBps, &rxN[i], r.NetRxBps)
		addAvg(&p.NetTxBps, &txN[i], r.NetTxBps)
		if r.MemUsed != nil || r.MemTotal != nil {
			p.MemUsed, p.MemTotal = r.MemUsed, r.MemTotal
			if r.MemUsed != nil && r.MemTotal != nil && *r.MemTotal > 0 {
				v := float64(*r.MemUsed) / float64(*r.MemTotal) * 100
				p.MemPct = &v
			}
		}
		if r.DiskUsed != nil || r.DiskTotal != nil {
			p.Disk, p.DiskMax = r.DiskUsed, r.DiskTotal
			if r.DiskUsed != nil && r.DiskTotal != nil && *r.DiskTotal > 0 {
				v := float64(*r.DiskUsed) / float64(*r.DiskTotal) * 100
				p.DiskPct = &v
			}
		}
	}
	finishAvg := func(dst **float64, cnt int) {
		if cnt > 1 && *dst != nil {
			avg := **dst / float64(cnt)
			*dst = &avg
		}
	}
	for i := range out {
		for name, p := range out[i].Processes {
			if count := procN[i][name]; count > 1 && p.CPUPercent != nil {
				v := *p.CPUPercent / float64(count)
				p.CPUPercent = &v
				out[i].Processes[name] = p
			}
		}
		finishAvg(&out[i].CPU, cpuN[i])
		finishAvg(&out[i].Load1, loadN[i])
		finishAvg(&out[i].CPUSteal, stealN[i])
		finishAvg(&out[i].NetRxBps, rxN[i])
		finishAvg(&out[i].NetTxBps, txN[i])
	}
	return out
}

// history 按时间段分桶：1 小时 1 分钟一格、6 小时 5 分钟、24 小时 15 分钟。流量求和，CPU 取平均，内存与磁盘取最后一次。
func (s *Server) history(ctx context.Context, scope sample.Scope, id int, hours int) ([]Point, error) {
	step := map[int]time.Duration{1: time.Minute, 6: 5 * time.Minute, 24: 15 * time.Minute}[hours]
	if step == 0 {
		hours, step = 1, time.Minute
	}
	end := minuteOf(time.Now()).Add(time.Minute)
	start := end.Add(-time.Duration(hours) * time.Hour)
	rows, err := s.Store.Ent.Sample.Query().Where(sample.ScopeEQ(scope), sample.SubjectIDEQ(id), sample.AtGTE(start), sample.AtLT(end)).Order(sample.ByAt()).All(ctx)
	if err != nil {
		return nil, err
	}
	return bucketHistorySamples(scope, rows, start, end, step, hours > 1), nil
}

func (s *Server) gateCapacityTotalsHint(ctx context.Context, id int, g *ent.Gate) (*int64, *int64) {
	var memTotal, diskTotal *int64
	if g != nil && len(g.Host) > 0 {
		if v, ok := hostMapInt64(g.Host, "mem_total"); ok && v > 0 {
			memTotal = &v
		}
		if v, ok := hostMapInt64(g.Host, "disk_total"); ok && v > 0 {
			diskTotal = &v
		}
	}
	if memTotal != nil && diskTotal != nil {
		return memTotal, diskTotal
	}
	row, err := s.Store.Ent.Sample.Query().
		Where(sample.ScopeEQ(sample.ScopeGate), sample.SubjectIDEQ(id)).
		Order(ent.Desc(sample.FieldAt)).
		First(ctx)
	if err == nil && row != nil {
		if memTotal == nil && row.MemTotal != nil && *row.MemTotal > 0 {
			v := *row.MemTotal
			memTotal = &v
		}
		if diskTotal == nil && row.DiskTotal != nil && *row.DiskTotal > 0 {
			v := *row.DiskTotal
			diskTotal = &v
		}
	}
	return memTotal, diskTotal
}

func hostMapInt64(m map[string]any, key string) (int64, bool) {
	raw, ok := m[key]
	if !ok || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > math.MaxInt64 {
			return 0, false
		}
		return int64(v), true
	case int64:
		return v, v >= 0
	case int:
		return int64(v), v >= 0
	}
	return 0, false
}

func rollupPointMemoryDisk(p *Point, memAvg, diskMax *float64, memTotalHint, diskTotalHint *int64) {
	if memAvg != nil {
		v := int64(math.Round(*memAvg))
		p.MemUsed = &v
		if memTotalHint != nil && *memTotalHint > 0 {
			t := *memTotalHint
			p.MemTotal = &t
			pct := *memAvg / float64(t) * 100
			p.MemPct = &pct
		}
	}
	if diskMax != nil {
		v := int64(math.Round(*diskMax))
		p.Disk = &v
		if diskTotalHint != nil && *diskTotalHint > 0 {
			t := *diskTotalHint
			p.DiskMax = &t
			pct := *diskMax / float64(t) * 100
			p.DiskPct = &pct
		}
	}
}

func (s *Server) gateHourlyRollupPoints(ctx context.Context, id int, start, end time.Time, memTotalHint, diskTotalHint *int64) ([]Point, error) {
	rows, err := s.Store.Ent.GateHourlyRollup.Query().
		Where(gatehourlyrollup.GateIDEQ(id), gatehourlyrollup.BucketAtGTE(start), gatehourlyrollup.BucketAtLT(end)).
		Order(ent.Asc(gatehourlyrollup.FieldBucketAt)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	byHour := make(map[int64]*ent.GateHourlyRollup, len(rows))
	for _, r := range rows {
		byHour[r.BucketAt.UTC().Truncate(time.Hour).Unix()] = r
	}
	n := int(end.Sub(start) / time.Hour)
	out := make([]Point, n)
	for i := range out {
		at := start.Add(time.Duration(i) * time.Hour)
		out[i].At = at
		r, ok := byHour[at.Unix()]
		if !ok {
			continue
		}
		out[i].CPU = r.CPUAvg
		out[i].CPUMax = r.CPUMax
		out[i].Load1 = r.Load1Avg
		out[i].CPUSteal = r.StealAvg
		out[i].NetRxBps = r.RxBpsAvg
		out[i].NetTxBps = r.TxBpsAvg
		if r.OnlineMinutes > 0 {
			up := math.Min(100, float64(r.OnlineMinutes)/60.0*100.0)
			out[i].UptimePct = &up
		}
		rollupPointMemoryDisk(&out[i], r.MemAvg, r.DiskMax, memTotalHint, diskTotalHint)
	}
	return out, nil
}

func (s *Server) gateDailyRollupPoints(ctx context.Context, id int, now time.Time, days int, memTotalHint, diskTotalHint *int64) ([]Point, error) {
	nowUTC := now.UTC()
	today := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	fromDate := today.AddDate(0, 0, -(days - 1))
	fromDay := fromDate.Format("2006-01-02")
	toDay := today.Format("2006-01-02")
	rows, err := s.Store.Ent.GateDailyRollup.Query().
		Where(gatedailyrollup.GateIDEQ(id), gatedailyrollup.DayGTE(fromDay), gatedailyrollup.DayLTE(toDay)).
		Order(ent.Asc(gatedailyrollup.FieldDay)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	byDay := make(map[string]*ent.GateDailyRollup, len(rows))
	for _, r := range rows {
		byDay[r.Day] = r
	}
	out := make([]Point, days)
	for i := 0; i < days; i++ {
		at := fromDate.AddDate(0, 0, i)
		day := at.Format("2006-01-02")
		out[i].At = at
		r, ok := byDay[day]
		if !ok {
			continue
		}
		total := r.RxBytes + r.TxBytes
		out[i].Traffic = &total
		out[i].CPU = r.CPUAvg
		out[i].CPUMax = r.CPUMax
		out[i].Load1 = r.Load1Avg
		out[i].CPUSteal = r.StealAvg
		out[i].NetRxBps = r.RxBpsAvg
		out[i].NetTxBps = r.TxBpsAvg
		out[i].UptimePct = r.UptimePct
		rollupPointMemoryDisk(&out[i], r.MemAvg, r.DiskMax, memTotalHint, diskTotalHint)
	}
	return out, nil
}

func parseGateHistoryRange(rangeQuery, hoursQuery string) (string, bool) {
	if rangeQuery != "" {
		switch rangeQuery {
		case "1h", "6h", "24h", "7d", "30d", "90d":
			return rangeQuery, true
		default:
			return "", false
		}
	}
	if hoursQuery != "" {
		switch hoursQuery {
		case "1":
			return "1h", true
		case "6":
			return "6h", true
		case "24":
			return "24h", true
		case "168":
			return "7d", true
		case "720":
			return "30d", true
		case "2160":
			return "90d", true
		default:
			return "", false
		}
	}
	return "1h", true
}

func (s *Server) resolveGateOrArchive(ctx context.Context, id int) (*ent.Gate, *ent.GateArchive, bool, error) {
	g, err := s.Store.Ent.Gate.Get(ctx, id)
	if err == nil {
		return g, nil, false, nil
	}
	if !ent.IsNotFound(err) {
		return nil, nil, false, err
	}
	a, aerr := s.getGateArchive(ctx, id)
	if aerr == nil {
		return nil, a, true, nil
	}
	if ent.IsNotFound(aerr) {
		return nil, nil, false, errGateHistoryNotFound
	}
	return nil, nil, false, aerr
}

func (s *Server) gateHistory(ctx context.Context, id int, rangeSpec string) (granularity string, archived bool, points []Point, err error) {
	g, _, archived, err := s.resolveGateOrArchive(ctx, id)
	if err != nil {
		return "", false, nil, err
	}
	now := time.Now().UTC()
	switch rangeSpec {
	case "1h", "6h", "24h":
		hours := map[string]int{"1h": 1, "6h": 6, "24h": 24}[rangeSpec]
		pts, err := s.history(ctx, sample.ScopeGate, id, hours)
		return "minute", archived, pts, err
	case "7d":
		end := now.Truncate(time.Hour).Add(time.Hour)
		start := end.Add(-7 * 24 * time.Hour)
		memHint, diskHint := s.gateCapacityTotalsHint(ctx, id, g)
		pts, err := s.gateHourlyRollupPoints(ctx, id, start, end, memHint, diskHint)
		if err != nil {
			return "", false, nil, err
		}
		rows, err := s.Store.Ent.Sample.Query().
			Where(sample.ScopeEQ(sample.ScopeGate), sample.SubjectIDEQ(id), sample.AtGTE(start), sample.AtLT(end)).
			Order(sample.ByAt()).
			All(ctx)
		if err != nil {
			return "", false, nil, err
		}
		if len(rows) > 0 {
			samplePts := bucketHistorySamples(sample.ScopeGate, rows, start, end, time.Hour, true)
			hasSample := make([]bool, len(pts))
			for _, row := range rows {
				idx := int(row.At.UTC().Sub(start) / time.Hour)
				if idx >= 0 && idx < len(hasSample) {
					hasSample[idx] = true
				}
			}
			for i := range pts {
				if hasSample[i] && i < len(samplePts) {
					pts[i] = samplePts[i]
				}
			}
		}
		return "hour", archived, pts, nil
	case "30d":
		end := now.Truncate(time.Hour).Add(time.Hour)
		start := end.Add(-30 * 24 * time.Hour)
		memHint, diskHint := s.gateCapacityTotalsHint(ctx, id, g)
		pts, err := s.gateHourlyRollupPoints(ctx, id, start, end, memHint, diskHint)
		return "hour", archived, pts, err
	case "90d":
		memHint, diskHint := s.gateCapacityTotalsHint(ctx, id, g)
		pts, err := s.gateDailyRollupPoints(ctx, id, now, 90, memHint, diskHint)
		return "day", archived, pts, err
	default:
		return "", false, nil, errors.New("invalid_range")
	}
}

func (s *Server) gateHistoryHandler(c *gin.Context) {
	id := atoiOr(c.Param("id"))
	if id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	rangeSpec, ok := parseGateHistoryRange(c.Query("range"), c.Query("hours"))
	if !ok {
		failure(c, 400, "invalid_query")
		return
	}
	granularity, archived, points, err := s.gateHistory(c.Request.Context(), id, rangeSpec)
	if errors.Is(err, errGateHistoryNotFound) {
		failure(c, 404, "gate_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, gin.H{"granularity": granularity, "archived": archived, "points": points})
}

func (s *Server) historyHandler(scope sample.Scope, param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := atoiOr(c.Param(param))
		if id <= 0 {
			failure(c, 400, "invalid_id")
			return
		}
		hours := atoiOr(c.DefaultQuery("hours", "1"))
		points, err := s.history(c.Request.Context(), scope, id, hours)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		c.JSON(200, gin.H{"points": points})
	}
}

func (s *Server) sampleRoutes(admin *gin.RouterGroup) {
	admin.GET("/center/resources", s.centerResources)
	admin.GET("/center/resources/history", s.centerHistory)
	admin.GET("/gates/:id/history", s.gateHistoryHandler)
	admin.GET("/gates/:id/rates", s.getGateRates)
	admin.GET("/users/:uid/history", s.historyHandler(sample.ScopeUser, "uid"))
}

package center

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

const gateTrafficKind = "gate-network-usage"
const gateTrafficConfigKind = "gate-network-settings"
const gateTrafficDailyKind = "gate-traffic-daily"

var errGateTrafficRemoved = errors.New("gate_not_found")

// Deletion holds this same lock through commit. Check identity after acquiring
// it so a request authenticated before deletion cannot recreate meter rows.
func (s *Server) withGateTraffic(ctx context.Context, gid int, sample bool, fn func(context.Context, *ent.Client) error) error {
	return s.Store.Lock.Do(ctx, "gate-network:"+itoa(gid), func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		g, err := tx.Gate.Get(ctx, gid)
		if ent.IsNotFound(err) || err == nil && sample && g.Status != gate.StatusActive {
			return errGateTrafficRemoved
		}
		if err != nil {
			return err
		}
		if err := fn(ctx, tx.Client()); err != nil {
			return err
		}
		return tx.Commit()
	})
}

type gateTrafficSettings struct {
	Quota             uint64    `json:"quota"`
	Mode              string    `json:"mode"`
	ResetDay          int       `json:"reset_day"`
	OverageBilling    bool      `json:"overage_billing"`
	Calibration       *uint64   `json:"calibration,omitempty"`
	CalibrationBase   uint64    `json:"calibration_base,string"`
	CalibrationPeriod time.Time `json:"calibration_period"`
}

type gateNetworkUsage struct {
	Start         time.Time `json:"start"`
	Next          time.Time `json:"next"`
	ObservedAt    time.Time `json:"observed_at"`
	BootID        string    `json:"boot_id"`
	PhysicalIface string    `json:"physical_iface,omitempty"`
	// Comma-joined so gateNetworkUsage remains comparable with == / !=.
	ExcludedVirtualIfaces string `json:"excluded_virtual_ifaces,omitempty"`
	RX                    uint64 `json:"rx,string"`
	TX                    uint64 `json:"tx,string"`
	TotalRX               uint64 `json:"total_rx,string"`
	TotalTX               uint64 `json:"total_tx,string"`
	Partial               bool   `json:"partial"`
}

type gateTrafficDaily struct {
	Day        string    `json:"day"`
	GateID     int       `json:"gate_id"`
	RX         uint64    `json:"rx,string"`
	TX         uint64    `json:"tx,string"`
	Billed     uint64    `json:"billed,string"`
	Mode       string    `json:"mode"`
	ObservedAt time.Time `json:"observed_at"`
}

type gateTrafficDailyPoint struct {
	Day        string     `json:"day"`
	Known      bool       `json:"known"`
	RX         *uint64    `json:"rx"`
	TX         *uint64    `json:"tx"`
	Billed     *uint64    `json:"billed"`
	Mode       string     `json:"mode,omitempty"`
	ObservedAt *time.Time `json:"observed_at,omitempty"`
}

// A reset day beyond the month's last day is clamped, without letting
// time.Date roll February 31 into March. Billing boundaries use UTC.
func networkPeriod(at time.Time, day int) (time.Time, time.Time) {
	at = at.UTC()
	boundary := func(year int, month time.Month) time.Time {
		last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
		return time.Date(year, month, min(day, last), 0, 0, 0, 0, time.UTC)
	}
	start := boundary(at.Year(), at.Month())
	if at.Before(start) {
		start = boundary(at.Year(), at.Month()-1)
	}
	return start, boundary(start.Year(), start.Month()+1)
}

func readGateTraffic(ctx context.Context, db *ent.Client, gid int) (gateTrafficSettings, gateNetworkUsage, error) {
	settings := gateTrafficSettings{Mode: "sum", ResetDay: 1}
	var usage gateNetworkUsage
	for _, spec := range []struct {
		kind string
		dest any
	}{{gateTrafficConfigKind, &settings}, {gateTrafficKind, &usage}} {
		row, err := db.Resource.Query().Where(resource.KindEQ(spec.kind), resource.KeyEQ(itoa(gid))).Only(ctx)
		if ent.IsNotFound(err) {
			continue
		}
		if err != nil {
			return settings, usage, err
		}
		if err = decodeResource(row, spec.dest); err != nil {
			return settings, usage, err
		}
	}
	return settings, usage, nil
}

func advanceNetworkUsage(v gateNetworkUsage, h *contracts.HostSample, day int) (gateNetworkUsage, error) {
	next, _, _, err := advanceNetworkUsageDelta(v, h, day)
	return next, err
}

func advanceNetworkUsageDelta(v gateNetworkUsage, h *contracts.HostSample, day int) (gateNetworkUsage, uint64, uint64, error) {
	if !v.ObservedAt.IsZero() && !h.ObservedAt.After(v.ObservedAt) {
		return v, 0, 0, nil
	}
	start, next := networkPeriod(h.ObservedAt, day)
	rx, tx := *h.NetRxBytes, *h.NetTxBytes
	if v.Start != start {
		// A sample spanning the reset boundary cannot be split accurately.
		// Start a new baseline and expose the gap, rather than move bytes
		// from the preceding billing period into the new one.
		v = gateNetworkUsage{Start: start, Next: next, Partial: true}
	}
	var drx, dtx uint64
	if !v.ObservedAt.IsZero() {
		if h.BootID != "" && v.BootID != "" && h.BootID != v.BootID {
			drx, dtx = rx, tx
			v.Partial = true
		} else if h.PhysicalIface != "" && v.PhysicalIface != "" && h.PhysicalIface != v.PhysicalIface {
			// Do not subtract counters across different physical interfaces.
			v.Partial = true
		} else if rx >= v.RX && tx >= v.TX {
			drx, dtx = rx-v.RX, tx-v.TX
		} else {
			// Interface replacement/reset is not proof of a reboot.
			v.Partial = true
		}
		if math.MaxUint64-v.TotalRX < drx || math.MaxUint64-v.TotalTX < dtx {
			return v, 0, 0, errors.New("network_counter_overflow")
		}
		v.TotalRX += drx
		v.TotalTX += dtx
	}
	v.RX, v.TX, v.BootID, v.ObservedAt = rx, tx, h.BootID, h.ObservedAt.UTC()
	if h.PhysicalIface != "" {
		v.PhysicalIface = h.PhysicalIface
		v.ExcludedVirtualIfaces = strings.Join(h.ExcludedVirtualIfaces, ",")
	}
	return v, drx, dtx, nil
}

func dailyBilledBytes(rx, tx uint64, mode string) uint64 {
	switch mode {
	case "outbound":
		return tx
	case "max":
		return max(rx, tx)
	default:
		if math.MaxUint64-rx < tx {
			return math.MaxUint64
		}
		return rx + tx
	}
}

func networkBytes(v gateNetworkUsage, mode string) uint64 {
	switch mode {
	case "outbound":
		return v.TotalTX
	case "max":
		return max(v.TotalRX, v.TotalTX)
	default:
		if math.MaxUint64-v.TotalRX < v.TotalTX {
			return math.MaxUint64
		}
		return v.TotalRX + v.TotalTX
	}
}

func billedNetworkBytes(s gateTrafficSettings, v gateNetworkUsage) uint64 {
	used := networkBytes(v, s.Mode)
	if s.Calibration != nil && s.CalibrationPeriod.Equal(v.Start) {
		delta := uint64(0)
		if used > s.CalibrationBase {
			delta = used - s.CalibrationBase
		}
		if math.MaxUint64-*s.Calibration < delta {
			return math.MaxUint64
		}
		return *s.Calibration + delta
	}
	return used
}

func (s *Server) recordGateNetwork(ctx context.Context, gid int, h *contracts.HostSample, now time.Time) (err error) {
	if h == nil || h.NetRxBytes == nil || h.NetTxBytes == nil || !validHeartbeatHost(h, now) {
		return nil
	}
	finish := operationStage(ctx, "traffic.host.sample", "gate_id", gid)
	defer func() { finish(err) }()
	err = s.withGateTraffic(ctx, gid, true, func(ctx context.Context, db *ent.Client) error {
		settings, usage, err := readGateTraffic(ctx, db, gid)
		if err != nil {
			return err
		}
		if !usage.ObservedAt.IsZero() && !h.ObservedAt.After(usage.ObservedAt) {
			return nil
		}
		var drx, dtx uint64
		usage, drx, dtx, err = advanceNetworkUsageDelta(usage, h, settings.ResetDay)
		if err != nil {
			return err
		}
		usageData, encErr := toMap(usage)
		if encErr != nil {
			return encErr
		}
		if err = db.Resource.Create().SetKind(gateTrafficKind).SetKey(itoa(gid)).SetOwnerID(gid).SetData(usageData).OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		dayUTC := h.ObservedAt.UTC().Format("2006-01-02")
		dailyKey := fmt.Sprintf("%s:%d", dayUTC, gid)
		daily := gateTrafficDaily{
			Day:    dayUTC,
			GateID: gid,
			Mode:   settings.Mode,
		}
		row, err := db.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind), resource.KeyEQ(dailyKey)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if row != nil {
			if err = decodeResource(row, &daily); err != nil {
				return err
			}
		}
		if math.MaxUint64-daily.RX < drx || math.MaxUint64-daily.TX < dtx {
			return errors.New("network_counter_overflow")
		}
		daily.RX += drx
		daily.TX += dtx
		daily.Mode = settings.Mode
		daily.Billed = dailyBilledBytes(daily.RX, daily.TX, settings.Mode)
		daily.ObservedAt = h.ObservedAt.UTC()
		dailyData, encErr := toMap(daily)
		if encErr != nil {
			return encErr
		}
		if row != nil {
			return row.Update().SetData(dailyData).Exec(ctx)
		}
		return db.Resource.Create().SetKind(gateTrafficDailyKind).SetKey(dailyKey).SetOwnerID(gid).SetData(dailyData).Exec(ctx)
	})
	// An already authenticated heartbeat may have been waiting during revoke or
	// delete. Discard its late sample; the next authentication returns revocation.
	if errors.Is(err, errGateTrafficRemoved) {
		return nil
	}
	return err
}

func gateTrafficView(settings gateTrafficSettings, usage gateNetworkUsage, now time.Time) gin.H {
	start, next := networkPeriod(now, settings.ResetDay)
	state := objectState{Status: "unknown", Reason: "尚无本周期网卡计数", Next: []string{"configure"}}
	var used, totalRX, totalTX *uint64
	if usage.Start.Equal(start) && !usage.ObservedAt.IsZero() {
		n := billedNetworkBytes(settings, usage)
		used = &n
		rx, tx := usage.TotalRX, usage.TotalTX
		totalRX, totalTX = &rx, &tx
		state.ObservedAt = &usage.ObservedAt
		state.Status, state.Reason = "partial", "已观测网卡流量；启用前、重启前尾段或跨重置边界的流量可能缺失，可按供应商账单校准"
		if now.Sub(usage.ObservedAt) > 90*time.Second {
			state.Status, state.Reason = "stale", "网卡观测已过期，显示最后累计值"
		}
	}
	level := networkAlert(settings, usage, now)
	var physicalIface *string
	var excludedIfaces []string
	if usage.PhysicalIface != "" {
		p := usage.PhysicalIface
		physicalIface = &p
		excludedIfaces = []string{}
		if usage.ExcludedVirtualIfaces != "" {
			excludedIfaces = strings.Split(usage.ExcludedVirtualIfaces, ",")
		}
	}
	return gin.H{
		"settings":                settings,
		"revision":                version(settings),
		"meter_revision":          version(usage),
		"used":                    used,
		"billed":                  used,
		"total_rx":                totalRX,
		"total_tx":                totalTX,
		"daily":                   []gateTrafficDailyPoint{},
		"period_start":            start,
		"period_end":              next,
		"timezone":                "UTC",
		"state":                   state,
		"alert":                   level,
		"physical_iface":          physicalIface,
		"excluded_virtual_ifaces": excludedIfaces,
		"breakdown":               emptyGateTrafficBreakdown(),
		"forecast":                unknownGateTrafficForecast(),
	}
}

func readGateTrafficDaily(ctx context.Context, db *ent.Client, gid int, now time.Time, days int) ([]gateTrafficDailyPoint, error) {
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	nowUTC := now.UTC()
	today := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	fromDate := today.AddDate(0, 0, -(days - 1))
	fromDay := fromDate.Format("2006-01-02")
	toDay := today.Format("2006-01-02")
	nextDay := today.AddDate(0, 0, 1).Format("2006-01-02")
	rows, err := db.Resource.Query().Where(
		resource.KindEQ(gateTrafficDailyKind),
		resource.OwnerIDEQ(gid),
		resource.KeyGTE(fromDay+":"),
		resource.KeyLT(nextDay+":"),
	).All(ctx)
	if err != nil {
		return nil, err
	}
	byDay := make(map[string]gateTrafficDaily, len(rows))
	for _, row := range rows {
		var d gateTrafficDaily
		if err := decodeResource(row, &d); err != nil {
			return nil, err
		}
		if d.GateID == gid && d.Day >= fromDay && d.Day <= toDay {
			byDay[d.Day] = d
		}
	}
	out := make([]gateTrafficDailyPoint, 0, days)
	for i := 0; i < days; i++ {
		day := fromDate.AddDate(0, 0, i).Format("2006-01-02")
		if d, ok := byDay[day]; ok {
			rx, tx, billed := d.RX, d.TX, d.Billed
			obs := d.ObservedAt.UTC()
			out = append(out, gateTrafficDailyPoint{
				Day:        day,
				Known:      true,
				RX:         &rx,
				TX:         &tx,
				Billed:     &billed,
				Mode:       d.Mode,
				ObservedAt: &obs,
			})
		} else {
			out = append(out, gateTrafficDailyPoint{
				Day:   day,
				Known: false,
			})
		}
	}
	return out, nil
}

func (s *Server) pruneGateTrafficDaily(ctx context.Context, now time.Time, keepDays int) error {
	cutoff := now.UTC().AddDate(0, 0, -keepDays).Format("2006-01-02") + ":"
	return s.pruneResources(ctx, resource.KindEQ(gateTrafficDailyKind), resource.KeyLT(cutoff))
}

// gateQuotaStatus 返回本计费周期实际计费用量（无当前周期观测为 nil）、额度、是否开启超额按量计费，
// 以及实际已用量是否已达额度（额度为 0 表示不限，exhausted 恒为 false）。
func gateQuotaStatus(settings gateTrafficSettings, usage gateNetworkUsage, now time.Time) (used *uint64, quota uint64, overageBilling bool, exhausted bool) {
	overageBilling = settings.OverageBilling
	quota = settings.Quota
	if quota == 0 {
		return nil, 0, overageBilling, false
	}
	start, _ := networkPeriod(now, settings.ResetDay)
	if usage.ObservedAt.IsZero() || !usage.Start.Equal(start) {
		return nil, quota, overageBilling, false
	}
	n := billedNetworkBytes(settings, usage)
	return &n, quota, overageBilling, n >= quota
}

func networkAlert(settings gateTrafficSettings, usage gateNetworkUsage, now time.Time) string {
	start, _ := networkPeriod(now, settings.ResetDay)
	if usage.ObservedAt.IsZero() || !usage.Start.Equal(start) {
		return "unknown"
	}
	used := billedNetworkBytes(settings, usage)
	level := "none"
	if settings.Quota > 0 {
		ratio := float64(used) / float64(settings.Quota)
		if ratio >= .95 {
			level = "critical"
		} else if ratio >= .8 {
			level = "warning"
		}
	}
	return level
}

func (s *Server) getGateTraffic(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	_, _, archived, err := s.resolveGateOrArchive(ctx, id)
	if errors.Is(err, errGateHistoryNotFound) {
		failure(c, 404, "gate_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	days := 30
	if rawDays := c.Query("days"); rawDays != "" {
		d, err := strconv.Atoi(rawDays)
		if err != nil || d < 1 || d > 90 {
			failure(c, 400, "invalid_query")
			return
		}
		days = d
	}
	settings, usage, err := readGateTraffic(ctx, s.Store.Ent, id)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	now := time.Now()
	daily, err := readGateTrafficDaily(ctx, s.Store.Ent, id, now, days)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	breakdown, err := readGateTrafficBreakdown(ctx, s.Store.Ent, id, now, days, daily)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	view := gateTrafficView(settings, usage, now)
	view["days"] = days
	view["daily"] = daily
	view["archived"] = archived
	view["breakdown"] = breakdown
	view["forecast"] = computeGateTrafficForecast(settings, usage, daily, now)
	c.JSON(200, view)
}

func (s *Server) putGateTraffic(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	var req struct {
		Quota          uint64  `json:"quota"`
		Mode           string  `json:"mode"`
		ResetDay       int     `json:"reset_day"`
		OverageBilling bool    `json:"overage_billing"`
		Calibration    *uint64 `json:"calibration"`
		Revision       string  `json:"revision"`
		MeterRevision  string  `json:"meter_revision"`
	}
	if !bind(c, &req) {
		return
	}
	if req.ResetDay < 1 || req.ResetDay > 31 || req.Mode != "sum" && req.Mode != "outbound" && req.Mode != "max" || req.Quota > 1<<53 || req.Calibration != nil && *req.Calibration > 1<<53 {
		failure(c, 400, "invalid_traffic_settings")
		return
	}
	ctx := c.Request.Context()
	finish := operationStage(ctx, "traffic.host.configure", "gate_id", g.ID)
	var view gin.H
	err := s.withGateTraffic(ctx, g.ID, false, func(ctx context.Context, db *ent.Client) error {
		settings, usage, err := readGateTraffic(ctx, db, g.ID)
		if err != nil {
			return err
		}
		if req.Revision != version(settings) {
			return errors.New("traffic_settings_changed")
		}
		if req.Calibration != nil && (req.MeterRevision != version(usage) || usage.ObservedAt.IsZero() || !usage.Start.Equal(func() time.Time { start, _ := networkPeriod(time.Now(), req.ResetDay); return start }())) {
			return errors.New("traffic_sample_changed")
		}
		if req.Mode != settings.Mode || req.ResetDay != settings.ResetDay {
			settings.Calibration = nil
		}
		settings.Mode, settings.Quota, settings.ResetDay = req.Mode, req.Quota, req.ResetDay
		settings.OverageBilling = req.OverageBilling
		if req.Calibration != nil {
			settings.Calibration, settings.CalibrationBase, settings.CalibrationPeriod = req.Calibration, networkBytes(usage, settings.Mode), usage.Start
		}
		settingsData, encErr := toMap(settings)
		if encErr != nil {
			return encErr
		}
		if err = db.Resource.Create().SetKind(gateTrafficConfigKind).SetKey(itoa(g.ID)).SetOwnerID(g.ID).SetData(settingsData).OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		now := time.Now()
		daily, err := readGateTrafficDaily(ctx, db, g.ID, now, 30)
		if err != nil {
			return err
		}
		breakdown, err := readGateTrafficBreakdown(ctx, db, g.ID, now, 30, daily)
		if err != nil {
			return err
		}
		view = gateTrafficView(settings, usage, now)
		view["days"] = 30
		view["daily"] = daily
		view["breakdown"] = breakdown
		view["forecast"] = computeGateTrafficForecast(settings, usage, daily, now)
		return nil
	})
	finish(err)
	if errors.Is(err, errGateTrafficRemoved) {
		failure(c, 404, "gate_not_found")
		return
	}
	if err != nil {
		failDetail(c, 409, "traffic_save_failed", err.Error(), nil)
		return
	}
	s.audit(c, "gate.traffic.configure", itoa(g.ID), "ok")
	s.notifyConsole("gate", itoa(g.ID))
	c.JSON(200, view)
}

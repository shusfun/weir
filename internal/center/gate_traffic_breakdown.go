package center

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gatearchive"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const (
	forecastMinKnownDays  = 3
	forecastRiskWarnRatio = 0.80
	forecastRiskCritRatio = 1.00

	forecastRiskNone     = "none"
	forecastRiskWarn     = "warn"
	forecastRiskCritical = "critical"
	forecastRiskUnknown  = "unknown"

	// quotaRiskWhenNoQuota: 未配置配额 (quota == 0) 视为无配额上限，风险记为 "none"
	// （与现有 networkAlert 的无配额语义一致），estimated_days_left 仍严格返回 null。
	quotaRiskWhenNoQuota = forecastRiskNone

	maxBreakdownEntries = 20
)

type gateTrafficEntryShare struct {
	GateID   int    `json:"gate_id"`
	GateName string `json:"gate_name"`
	Bytes    uint64 `json:"bytes"`
}

type gateTrafficUserShare struct {
	UserID   int    `json:"user_id"`
	UserName string `json:"user_name"`
	Bytes    uint64 `json:"bytes"`
}

type gateTrafficBreakdown struct {
	DirectProxyBytes  *uint64                 `json:"direct_proxy_bytes"`
	RelayLandingBytes *uint64                 `json:"relay_landing_bytes"`
	NonProxyBytes     *uint64                 `json:"non_proxy_bytes"`
	RelayByEntry      []gateTrafficEntryShare `json:"relay_by_entry"`
	RelayByUser       []gateTrafficUserShare  `json:"relay_by_user"`
}

type gateTrafficForecast struct {
	DailyAvgBytes         *uint64  `json:"daily_avg_bytes"`
	ProjectedMonthlyBytes *uint64  `json:"projected_monthly_bytes"`
	EstimatedDaysLeft     *float64 `json:"estimated_days_left"`
	QuotaRisk             string   `json:"quota_risk"`
}

type exitGateKey struct {
	exitID int
	gateID int
}

func emptyGateTrafficBreakdown() gateTrafficBreakdown {
	return gateTrafficBreakdown{
		RelayByEntry: []gateTrafficEntryShare{},
		RelayByUser:  []gateTrafficUserShare{},
	}
}

func unknownGateTrafficForecast() gateTrafficForecast {
	return gateTrafficForecast{
		QuotaRisk: forecastRiskUnknown,
	}
}

func clampRoundUint64(v float64) uint64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= float64(math.MaxUint64) {
		return math.MaxUint64
	}
	return uint64(math.Round(v))
}

func addUint64Sat(a, b uint64) uint64 {
	if math.MaxUint64-a < b {
		return math.MaxUint64
	}
	return a + b
}

func computeGateTrafficForecast(settings gateTrafficSettings, usage gateNetworkUsage, daily []gateTrafficDailyPoint, now time.Time) gateTrafficForecast {
	var knownDays int
	var knownSum uint64
	for _, pt := range daily {
		if pt.Known && pt.Billed != nil {
			knownDays++
			knownSum = addUint64Sat(knownSum, *pt.Billed)
		}
	}
	if knownDays < forecastMinKnownDays {
		return unknownGateTrafficForecast()
	}

	dailyAvgFloat := float64(knownSum) / float64(knownDays)
	dailyAvg := clampRoundUint64(dailyAvgFloat)
	out := gateTrafficForecast{
		DailyAvgBytes: &dailyAvg,
		QuotaRisk:     forecastRiskUnknown,
	}

	nowUTC := now.UTC()
	start, next := networkPeriod(nowUTC, settings.ResetDay)
	if usage.ObservedAt.IsZero() || !usage.Start.Equal(start) {
		return out
	}

	used := billedNetworkBytes(settings, usage)
	remainingDays := next.Sub(nowUTC).Hours() / 24.0
	if remainingDays < 0 {
		remainingDays = 0
	}
	projectedFloat := float64(used) + dailyAvgFloat*remainingDays
	projected := clampRoundUint64(projectedFloat)
	out.ProjectedMonthlyBytes = &projected

	if settings.Quota == 0 {
		out.EstimatedDaysLeft = nil
		out.QuotaRisk = quotaRiskWhenNoQuota
		return out
	}

	if dailyAvgFloat > 0 {
		var daysLeft float64
		if used < settings.Quota {
			daysLeft = float64(settings.Quota-used) / dailyAvgFloat
		}
		rounded := math.Round(daysLeft*100) / 100
		out.EstimatedDaysLeft = &rounded
	} else {
		out.EstimatedDaysLeft = nil
	}

	ratio := projectedFloat / float64(settings.Quota)
	switch {
	case ratio >= forecastRiskCritRatio:
		out.QuotaRisk = forecastRiskCritical
	case ratio >= forecastRiskWarnRatio:
		out.QuotaRisk = forecastRiskWarn
	default:
		out.QuotaRisk = forecastRiskNone
	}
	return out
}

func readGateTrafficBreakdown(ctx context.Context, db *ent.Client, gid int, now time.Time, days int, daily []gateTrafficDailyPoint) (gateTrafficBreakdown, error) {
	out := emptyGateTrafficBreakdown()
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}

	var hasPhysical bool
	var physicalTotal uint64
	for _, pt := range daily {
		if pt.Known && pt.Billed != nil {
			hasPhysical = true
			physicalTotal = addUint64Sat(physicalTotal, *pt.Billed)
		}
	}

	// 1. Identify nodes belonging to this Gate and any exits/bindings targeting them.
	targetNodes, err := db.Node.Query().Where(node.GateIDEQ(gid)).All(ctx)
	if err != nil {
		return out, err
	}
	targetNodeIDs := make([]int, 0, len(targetNodes))
	targetNodeSet := make(map[int]bool, len(targetNodes))
	for _, n := range targetNodes {
		targetNodeIDs = append(targetNodeIDs, n.ID)
		targetNodeSet[n.ID] = true
	}

	baseExitTargets := map[int]bool{}
	bindingMatch := map[exitGateKey]bool{}
	candidateExitSet := map[int]bool{}
	if len(targetNodeIDs) > 0 {
		baseExits, err := db.Exit.Query().Where(
			entexit.KindEQ(entexit.KindNode),
			entexit.ExitNodeIDIn(targetNodeIDs...),
		).All(ctx)
		if err != nil {
			return out, err
		}
		targetExitIDs := make([]int, 0, len(baseExits))
		for _, e := range baseExits {
			baseExitTargets[e.ID] = true
			candidateExitSet[e.ID] = true
			targetExitIDs = append(targetExitIDs, e.ID)
		}
		targetBindings, err := db.ExitBinding.Query().Where(
			exitbinding.KindEQ(exitbinding.KindNode),
			exitbinding.ExitNodeIDIn(targetNodeIDs...),
		).All(ctx)
		if err != nil {
			return out, err
		}
		for _, b := range targetBindings {
			bindingMatch[exitGateKey{exitID: b.ExitID, gateID: b.GateID}] = true
			candidateExitSet[b.ExitID] = true
		}
		// Load all bindings for base exits targeting gid so an entry-gate override
		// away from gid is not falsely attributed as landing on gid.
		if len(targetExitIDs) > 0 {
			allOverrides, err := db.ExitBinding.Query().Where(
				exitbinding.ExitIDIn(targetExitIDs...),
			).All(ctx)
			if err != nil {
				return out, err
			}
			for _, b := range allOverrides {
				lands := b.Kind == exitbinding.KindNode && b.ExitNodeID != nil && targetNodeSet[*b.ExitNodeID]
				bindingMatch[exitGateKey{exitID: b.ExitID, gateID: b.GateID}] = lands
			}
		}
	}

	landsOnTarget := func(exitID, entryGateID int) bool {
		if entryGateID == gid || exitID <= 0 {
			return false
		}
		if lands, overridden := bindingMatch[exitGateKey{exitID: exitID, gateID: entryGateID}]; overridden {
			return lands
		}
		return baseExitTargets[exitID]
	}

	candidateExitIDs := make([]int, 0, len(candidateExitSet))
	for eid := range candidateExitSet {
		candidateExitIDs = append(candidateExitIDs, eid)
	}

	chainExitByID := map[int]int{}
	nodeExitByID := map[int]int{}
	hasRelayTarget := false
	if len(candidateExitIDs) > 0 {
		chains, err := db.Chain.Query().Where(chain.ExitIDIn(candidateExitIDs...)).All(ctx)
		if err != nil {
			return out, err
		}
		entryNodeIDs := make([]int, 0, len(chains))
		for _, ch := range chains {
			chainExitByID[ch.ID] = ch.ExitID
			entryNodeIDs = append(entryNodeIDs, ch.EntryNodeID)
		}
		if len(entryNodeIDs) > 0 {
			entryNodes, err := db.Node.Query().Where(node.IDIn(entryNodeIDs...)).All(ctx)
			if err != nil {
				return out, err
			}
			entryGateByNode := make(map[int]int, len(entryNodes))
			for _, n := range entryNodes {
				entryGateByNode[n.ID] = n.GateID
			}
			for _, ch := range chains {
				if eg, ok := entryGateByNode[ch.EntryNodeID]; ok && landsOnTarget(ch.ExitID, eg) {
					hasRelayTarget = true
					break
				}
			}
		}

		entryNodes, err := db.Node.Query().Where(
			node.ExitIDIn(candidateExitIDs...),
			node.GateIDNEQ(gid),
		).All(ctx)
		if err != nil {
			return out, err
		}
		for _, n := range entryNodes {
			nodeExitByID[n.ID] = n.ExitID
			if landsOnTarget(n.ExitID, n.GateID) {
				hasRelayTarget = true
			}
		}
	}

	// 2. Scan traffic-daily rows across the same UTC window as readGateTrafficDaily.
	// Note: internal hop credentials on the landing Gate are not persisted in traffic-daily;
	// relay attribution is derived from non-internal entry Gate dailyUsage rows.
	nowUTC := now.UTC()
	today := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	fromDay := today.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	toDay := today.Format("2006-01-02")
	nextDay := today.AddDate(0, 0, 1).Format("2006-01-02")

	rows, err := db.Resource.Query().Where(
		resource.KindEQ(dailyUsageKind),
		resource.KeyGTE(fromDay+":"),
		resource.KeyLT(nextDay+":"),
	).All(ctx)
	if err != nil {
		return out, err
	}

	var hasDirect, hasRelay bool
	var directSum, relaySum uint64
	entryBytes := map[int]uint64{}
	userBytes := map[int]uint64{}

	for _, row := range rows {
		var v dailyUsage
		if err := decodeResource(row, &v); err != nil {
			return out, err
		}
		if v.Day < fromDay || v.Day > toDay || v.Bytes < 0 {
			continue
		}
		b := uint64(v.Bytes)
		if v.GateID == gid {
			hasDirect = true
			directSum = addUint64Sat(directSum, b)
			continue
		}
		var exitID int
		if v.ChainID > 0 {
			exitID = chainExitByID[v.ChainID]
		} else {
			exitID = nodeExitByID[v.NodeID]
		}
		if !landsOnTarget(exitID, v.GateID) {
			continue
		}
		hasRelay = true
		relaySum = addUint64Sat(relaySum, b)
		entryBytes[v.GateID] = addUint64Sat(entryBytes[v.GateID], b)
		userBytes[v.UserID] = addUint64Sat(userBytes[v.UserID], b)
	}

	if hasDirect {
		d := directSum
		out.DirectProxyBytes = &d
	}
	if hasRelay {
		r := relaySum
		out.RelayLandingBytes = &r
	} else if !hasRelayTarget {
		var zero uint64
		out.RelayLandingBytes = &zero
	}
	if hasPhysical && out.DirectProxyBytes != nil && out.RelayLandingBytes != nil {
		d, r := *out.DirectProxyBytes, *out.RelayLandingBytes
		if math.MaxUint64-d >= r {
			proxySum := d + r
			if physicalTotal >= proxySum {
				np := physicalTotal - proxySum
				out.NonProxyBytes = &np
			}
		}
	}

	// 3. Sort and truncate to top maxBreakdownEntries, then resolve display names.
	type idBytes struct {
		id    int
		bytes uint64
	}
	topSorted := func(m map[int]uint64) []idBytes {
		items := make([]idBytes, 0, len(m))
		for id, b := range m {
			items = append(items, idBytes{id: id, bytes: b})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].bytes != items[j].bytes {
				return items[i].bytes > items[j].bytes
			}
			return items[i].id < items[j].id
		})
		if len(items) > maxBreakdownEntries {
			items = items[:maxBreakdownEntries]
		}
		return items
	}

	entryTop := topSorted(entryBytes)
	if len(entryTop) > 0 {
		ids := make([]int, len(entryTop))
		for i, item := range entryTop {
			ids[i] = item.id
		}
		gateNames := make(map[int]string, len(ids))
		gates, err := db.Gate.Query().Where(gate.IDIn(ids...)).All(ctx)
		if err != nil {
			return out, err
		}
		for _, g := range gates {
			if name := strings.TrimSpace(g.Name); name != "" {
				gateNames[g.ID] = name
			}
		}
		var missingIDs []int
		for _, id := range ids {
			if gateNames[id] == "" {
				missingIDs = append(missingIDs, id)
			}
		}
		if len(missingIDs) > 0 {
			archives, err := db.GateArchive.Query().Where(gatearchive.GateIDIn(missingIDs...)).All(ctx)
			if err != nil {
				return out, err
			}
			for _, a := range archives {
				if name := strings.TrimSpace(a.Name); name != "" {
					gateNames[a.GateID] = name
				}
			}
		}
		for _, item := range entryTop {
			name := gateNames[item.id]
			if name == "" {
				name = "Gate #" + itoa(item.id)
			}
			out.RelayByEntry = append(out.RelayByEntry, gateTrafficEntryShare{
				GateID:   item.id,
				GateName: name,
				Bytes:    item.bytes,
			})
		}
	}

	userTop := topSorted(userBytes)
	if len(userTop) > 0 {
		ids := make([]int, len(userTop))
		for i, item := range userTop {
			ids[i] = item.id
		}
		userNames := make(map[int]string, len(ids))
		users, err := db.User.Query().Where(user.IDIn(ids...)).All(ctx)
		if err != nil {
			return out, err
		}
		for _, u := range users {
			name := strings.TrimSpace(u.Name)
			if name == "" {
				name = u.Email
			}
			if name != "" {
				userNames[u.ID] = name
			}
		}
		for _, item := range userTop {
			name := userNames[item.id]
			if name == "" {
				name = "User #" + itoa(item.id)
			}
			out.RelayByUser = append(out.RelayByUser, gateTrafficUserShare{
				UserID:   item.id,
				UserName: name,
				Bytes:    item.bytes,
			})
		}
	}

	return out, nil
}

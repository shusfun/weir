package center

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/packages/contracts"
)

const ruleMeterKind = "rule-meter"
const ruleDailyKind = "rule-traffic-daily"

type ruleBaseline struct {
	Epoch       string                    `json:"epoch"`
	Revision    int64                     `json:"revision"`
	BaselineGen int64                     `json:"baseline_gen,omitempty"`
	Sample      contracts.RuleMeterSample `json:"sample"`
}

type ruleDaily struct {
	RuleID     int       `json:"rule_id"`
	Up         int64     `json:"up,string"`
	Down       int64     `json:"down,string"`
	ObservedAt time.Time `json:"observed_at"`
}

func (s *Server) collectRuleMeter(ctx context.Context, g *ent.Gate, gateNodes []*ent.Node, rep contracts.MeterReport, now time.Time) (writes []meterResourceWrite, err error) {
	finish := operationStage(ctx, "traffic.rules.report", "gate_id", g.ID, "samples", len(rep.Rules))
	defer func() { finish(err) }()
	if len(rep.Rules) == 0 {
		return nil, nil
	}
	ruleIDSet := map[int]bool{}
	ruleIDs := make([]int, 0, len(rep.Rules))
	for _, sample := range rep.Rules {
		id := int(sample.RuleID)
		if !ruleIDSet[id] {
			ruleIDSet[id] = true
			ruleIDs = append(ruleIDs, id)
		}
	}
	routeByID := make(map[int]*ent.Route, len(ruleIDs))
	for start := 0; start < len(ruleIDs); start += meterQueryChunk {
		end := min(start+meterQueryChunk, len(ruleIDs))
		rows, e := s.Store.Ent.Route.Query().Where(route.GateIDEQ(g.ID), route.IDIn(ruleIDs[start:end]...)).All(ctx)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			routeByID[r.ID] = r
		}
	}
	engineExists := map[string]bool{}
	nodeEngine := make(map[int]string, len(gateNodes))
	for _, n := range gateNodes {
		engineExists[n.Kernel] = true
		nodeEngine[n.ID] = n.Kernel
	}

	type acceptedRuleSample struct {
		sample contracts.RuleMeterSample
		key    string
		dayKey string
	}
	accepted := make([]acceptedRuleSample, 0, len(rep.Rules))
	meterKeys := make([]string, 0, len(rep.Rules))
	dayKeySet := map[string]bool{}
	dayKeys := make([]string, 0, len(rep.Rules))
	dayStr := now.Format("2006-01-02")
	for _, sample := range rep.Rules {
		r := routeByID[int(sample.RuleID)]
		if r == nil {
			continue
		}
		// A Gate can only report its own current rule and its consuming engine.
		if r.NodeID != nil {
			if nodeEngine[*r.NodeID] != sample.Engine {
				continue
			}
		} else if !engineExists[sample.Engine] {
			continue
		}
		key := fmt.Sprintf("%d:%s:%d", g.ID, sample.Engine, sample.RuleID)
		dayKey := fmt.Sprintf("%s:%d:%d", dayStr, g.ID, sample.RuleID)
		accepted = append(accepted, acceptedRuleSample{sample: sample, key: key, dayKey: dayKey})
		meterKeys = append(meterKeys, key)
		if !dayKeySet[dayKey] {
			dayKeySet[dayKey] = true
			dayKeys = append(dayKeys, dayKey)
		}
	}
	if len(accepted) == 0 {
		return nil, nil
	}
	existingMeter, e := loadResourcesByKeys(ctx, s.Store.Ent, ruleMeterKind, meterKeys)
	if e != nil {
		return nil, e
	}
	existingDaily, e := loadResourcesByKeys(ctx, s.Store.Ent, ruleDailyKind, dayKeys)
	if e != nil {
		return nil, e
	}
	dailyState := make(map[string]*ruleDaily, len(dayKeys))
	for _, item := range accepted {
		if item.sample.Up < 0 || item.sample.Down < 0 || item.sample.Up > math.MaxInt64-item.sample.Down {
			slog.WarnContext(ctx, "rule meter sample invalid; skipped",
				"gate_id", g.ID, "rule_id", item.sample.RuleID, "engine", item.sample.Engine,
				"epoch", rep.Epoch, "seq", rep.Seq, "up", item.sample.Up, "down", item.sample.Down)
			continue
		}
		row := existingMeter[item.key]
		var old ruleBaseline
		if row != nil {
			if e = decodeResource(row, &old); e != nil {
				return nil, e
			}
		}
		nextSample := item.sample
		nextGen := old.BaselineGen
		if old.Epoch == rep.Epoch && nextSample.ObservedAt.Before(old.Sample.ObservedAt) {
			slog.WarnContext(ctx, "rule meter observation clock rolled back; clamped",
				"gate_id", g.ID, "rule_id", item.sample.RuleID, "engine", item.sample.Engine,
				"epoch", rep.Epoch, "seq", rep.Seq,
				"prev_observed_at", old.Sample.ObservedAt, "new_observed_at", item.sample.ObservedAt)
			nextSample.ObservedAt = old.Sample.ObservedAt
		}
		if _, ok := meterDelta(old.Epoch, old.Sample.Up, old.Sample.Down, rep.Epoch, item.sample.Up, item.sample.Down); !ok {
			// Counter regressed within the same epoch: reset this rule's baseline with 0 delta
			// instead of failing the batch and stalling user metering.
			nextGen++
			nextSample.Status = "reset"
			slog.WarnContext(ctx, "rule meter counter regressed; baseline reset",
				"gate_id", g.ID, "rule_id", item.sample.RuleID, "engine", item.sample.Engine,
				"epoch", rep.Epoch, "seq", rep.Seq, "baseline_gen", nextGen,
				"prev_up", old.Sample.Up, "prev_down", old.Sample.Down,
				"new_up", item.sample.Up, "new_down", item.sample.Down)
			next := ruleBaseline{Epoch: rep.Epoch, Revision: rep.Revision, BaselineGen: nextGen, Sample: nextSample}
			nextData, encErr := toMap(next)
			if encErr != nil {
				return nil, encErr
			}
			mw := meterResourceWrite{kind: ruleMeterKind, key: item.key, ownerID: g.ID, data: nextData}
			if row != nil {
				mw.existingID = row.ID
			}
			writes = append(writes, mw)
			continue
		}
		up, down := item.sample.Up, item.sample.Down
		if old.Epoch == rep.Epoch {
			up -= old.Sample.Up
			down -= old.Sample.Down
		}
		d := dailyState[item.dayKey]
		if d == nil {
			d = &ruleDaily{RuleID: int(item.sample.RuleID)}
			if dayRow := existingDaily[item.dayKey]; dayRow != nil {
				if e = decodeResource(dayRow, d); e != nil {
					return nil, e
				}
			}
			dailyState[item.dayKey] = d
		}
		if up > math.MaxInt64-d.Up || down > math.MaxInt64-d.Down {
			slog.WarnContext(ctx, "rule meter daily traffic overflow; skipped",
				"gate_id", g.ID, "rule_id", item.sample.RuleID, "engine", item.sample.Engine,
				"epoch", rep.Epoch, "seq", rep.Seq,
				"daily_up", d.Up, "daily_down", d.Down, "delta_up", up, "delta_down", down)
			continue
		}
		next := ruleBaseline{Epoch: rep.Epoch, Revision: rep.Revision, BaselineGen: nextGen, Sample: nextSample}
		nextData, encErr := toMap(next)
		if encErr != nil {
			return nil, encErr
		}
		mw := meterResourceWrite{kind: ruleMeterKind, key: item.key, ownerID: g.ID, data: nextData}
		if row != nil {
			mw.existingID = row.ID
		}
		writes = append(writes, mw)
		d.Up += up
		d.Down += down
		if nextSample.ObservedAt.After(d.ObservedAt) {
			d.ObservedAt = nextSample.ObservedAt
		}
	}
	for dayKey, d := range dailyState {
		dayData, encErr := toMap(*d)
		if encErr != nil {
			return nil, encErr
		}
		dw := meterResourceWrite{kind: ruleDailyKind, key: dayKey, ownerID: g.ID, data: dayData}
		if dayRow := existingDaily[dayKey]; dayRow != nil {
			dw.existingID = dayRow.ID
		}
		writes = append(writes, dw)
	}
	return writes, nil
}

type ruleUsageView struct {
	Bytes      *int64     `json:"bytes"`
	ObservedAt *time.Time `json:"observed_at"`
	Coverage   string     `json:"coverage"`
	Reason     string     `json:"reason"`
}

func (s *Server) ruleUsageViews(ctx context.Context, g *ent.Gate, rules []*ent.Route, now time.Time) (out map[int]ruleUsageView, err error) {
	finish := operationStage(ctx, "traffic.rules.aggregate", "gate_id", g.ID)
	defer func() { finish(err) }()
	out = map[int]ruleUsageView{}
	baselines, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(ruleMeterKind), resource.OwnerIDEQ(g.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	latest := map[int]map[string]ruleBaseline{}
	for _, row := range baselines {
		var b ruleBaseline
		if err = decodeResource(row, &b); err != nil {
			return nil, err
		}
		id := int(b.Sample.RuleID)
		if latest[id] == nil {
			latest[id] = map[string]ruleBaseline{}
		}
		latest[id][b.Sample.Engine] = b
	}
	days, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(ruleDailyKind), resource.OwnerIDEQ(g.ID), resource.KeyGTE(now.AddDate(0, 0, -29).Format("2006-01-02")+":")).All(ctx)
	if err != nil {
		return nil, err
	}
	totals := map[int]int64{}
	for _, row := range days {
		var d ruleDaily
		if err = decodeResource(row, &d); err != nil {
			return nil, err
		}
		if d.Up > math.MaxInt64-d.Down || totals[d.RuleID] > math.MaxInt64-d.Up-d.Down {
			return nil, fmt.Errorf("rule traffic overflow")
		}
		totals[d.RuleID] += d.Up + d.Down
	}
	nodes, err := s.Store.Ent.Node.Query().Where(node.GateIDEQ(g.ID), node.EnabledEQ(true)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		v := ruleUsageView{Coverage: "unknown", Reason: "尚未收到此规则的原生出口计数；旧 VPS 版本不提供此能力"}
		engines := map[string]bool{}
		for _, n := range nodes {
			if r.NodeID == nil || *r.NodeID == n.ID {
				engines[n.Kernel] = true
			}
		}
		observed, fresh := 0, 0
		for engine := range engines {
			b, ok := latest[r.ID][engine]
			if !ok {
				continue
			}
			observed++
			at := b.Sample.ObservedAt
			if v.ObservedAt == nil || at.After(*v.ObservedAt) {
				copy := at
				v.ObservedAt = &copy
			}
			if b.Sample.Status == "fresh" && now.Sub(at) <= 2*time.Minute && b.Revision == g.AppliedRevision {
				fresh++
			}
		}
		if observed > 0 {
			bytes := totals[r.ID]
			v.Bytes = &bytes
			v.Coverage, v.Reason = "partial", "近 30 天已观测流量；部分内核未覆盖或最近观测已过期，不参与额度扣费"
			if fresh == len(engines) && fresh > 0 {
				v.Coverage, v.Reason = "native", "近 30 天原生出口累计；断线增量计入收到当天，可能包含内核探测流量，不参与额度扣费"
			}
		}
		out[r.ID] = v
	}
	return out, nil
}

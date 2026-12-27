package gate

import (
	"fmt"
	"log"
	"math"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

type RuleCounter struct {
	Sample contracts.RuleMeterSample `json:"sample"`
	Last   Counter                   `json:"last"`
}

func (st *State) markRulesUnavailable(wanted map[string]map[string]int64) {
	for key, row := range st.RuleCounters {
		keep := false
		for _, id := range wanted[row.Sample.Engine] {
			if id == row.Sample.RuleID {
				keep = true
				break
			}
		}
		if !keep {
			delete(st.RuleCounters, key)
			continue
		}
		row.Sample.Status = "unavailable"
		st.RuleCounters[key] = row
	}
}

func (st *State) absorbRules(engine string, raw map[int64]Counter, restarted bool, at time.Time) {
	if st.RuleCounters == nil {
		st.RuleCounters = map[string]RuleCounter{}
	}
	for id, r := range raw {
		if id <= 0 || r.Up < 0 || r.Down < 0 {
			continue
		}
		key := fmt.Sprintf("%s:%d", engine, id)
		row := st.RuleCounters[key]
		delta := r
		if !restarted {
			if r.Up >= row.Last.Up && r.Down >= row.Last.Down {
				delta.Up -= row.Last.Up
				delta.Down -= row.Last.Down
			} else {
				// Counter regressed without a known restart: re-baseline with 0 delta
				// instead of adding the raw counter value as a new increment.
				// Keep wire status "fresh" because center's validMeterReport only accepts
				// "fresh" or "unavailable".
				log.Printf("rule meter counter regressed engine=%s rule_id=%d prev_up=%d prev_down=%d new_up=%d new_down=%d; baseline reset",
					engine, id, row.Last.Up, row.Last.Down, r.Up, r.Down)
				delta = Counter{}
			}
		}
		if row.Sample.Up > math.MaxInt64-delta.Up || row.Sample.Down > math.MaxInt64-delta.Down {
			log.Printf("rule meter counter overflow engine=%s rule_id=%d cur_up=%d cur_down=%d delta_up=%d delta_down=%d; skipped",
				engine, id, row.Sample.Up, row.Sample.Down, delta.Up, delta.Down)
			continue
		}
		observedAt := at
		if !row.Sample.ObservedAt.IsZero() && observedAt.Before(row.Sample.ObservedAt) {
			log.Printf("rule meter clock rollback engine=%s rule_id=%d prev=%s got=%s; clamped",
				engine, id, row.Sample.ObservedAt.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano))
			observedAt = row.Sample.ObservedAt
		}
		row.Sample.RuleID, row.Sample.Engine = id, engine
		row.Sample.Up += delta.Up
		row.Sample.Down += delta.Down
		row.Sample.ObservedAt, row.Sample.Status = observedAt, "fresh"
		row.Last = r
		st.RuleCounters[key] = row
	}
}

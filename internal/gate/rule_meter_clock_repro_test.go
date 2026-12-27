package gate

import (
	"testing"
	"time"
)

func TestRuleMeterClockRollbackAndNonRestartRegression(t *testing.T) {
	st := State{Epoch: "ep-clock", Seq: 1}
	t0 := time.Date(2026, 12, 27, 5, 0, 10, 0, time.UTC)

	st.absorbRules("xray", map[int64]Counter{1: {Up: 10, Down: 100}}, false, t0)

	// Simulate 2s NTP backward step with normal counter growth.
	tBack := t0.Add(-2 * time.Second)
	st.absorbRules("xray", map[int64]Counter{1: {Up: 15, Down: 140}}, false, tBack)
	row := st.RuleCounters["xray:1"]
	if !row.Sample.ObservedAt.Equal(t0) {
		t.Fatalf("ObservedAt stepped backward: got %s, want %s", row.Sample.ObservedAt, t0)
	}
	if row.Sample.Up != 15 || row.Sample.Down != 140 {
		t.Fatalf("normal delta lost during clock rollback: %+v", row)
	}

	// Simulate non-restart counter regression: must re-baseline with 0 delta instead of adding raw value.
	tNext := t0.Add(2 * time.Second)
	st.absorbRules("xray", map[int64]Counter{1: {Up: 2, Down: 5}}, false, tNext)
	row = st.RuleCounters["xray:1"]
	if row.Sample.Up != 15 || row.Sample.Down != 140 {
		t.Fatalf("non-restart regression double-counted: got (%d, %d), want (15, 140)", row.Sample.Up, row.Sample.Down)
	}
	if row.Last.Up != 2 || row.Last.Down != 5 {
		t.Fatalf("baseline not updated after regression: %+v", row.Last)
	}

	// Next reading grows cleanly from the new baseline (Up +3, Down +10).
	st.absorbRules("xray", map[int64]Counter{1: {Up: 5, Down: 15}}, false, tNext.Add(time.Second))
	row = st.RuleCounters["xray:1"]
	if row.Sample.Up != 18 || row.Sample.Down != 150 {
		t.Fatalf("post-regression delta wrong: got (%d, %d), want (18, 150)", row.Sample.Up, row.Sample.Down)
	}
}

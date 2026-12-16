package contracts

import (
	"math"
	"testing"
)

func f64Ptr(v float64) *float64 { return &v }

func TestEdgeCandidateStateTransitions(t *testing.T) {
	validPairs := [][2]EdgeCandidateState{
		{EdgeCandidateProposed, EdgeCandidateShadow},
		{EdgeCandidateProposed, EdgeCandidateActive},
		{EdgeCandidateProposed, EdgeCandidateRetired},
		{EdgeCandidateShadow, EdgeCandidateActive},
		{EdgeCandidateShadow, EdgeCandidateQuarantined},
		{EdgeCandidateShadow, EdgeCandidateRetired},
		{EdgeCandidateActive, EdgeCandidateShadow},
		{EdgeCandidateActive, EdgeCandidateQuarantined},
		{EdgeCandidateActive, EdgeCandidateRetired},
		{EdgeCandidateQuarantined, EdgeCandidateShadow},
		{EdgeCandidateQuarantined, EdgeCandidateActive},
		{EdgeCandidateQuarantined, EdgeCandidateRetired},
		{EdgeCandidateRetired, EdgeCandidateShadow},
	}
	for _, pair := range validPairs {
		if !CanTransitionEdgeCandidate(pair[0], pair[1]) {
			t.Fatalf("expected transition %q -> %q to be valid", pair[0], pair[1])
		}
	}

	invalidPairs := [][2]EdgeCandidateState{
		{EdgeCandidateProposed, EdgeCandidateProposed},
		{EdgeCandidateShadow, EdgeCandidateShadow},
		{EdgeCandidateActive, EdgeCandidateActive},
		{EdgeCandidateQuarantined, EdgeCandidateQuarantined},
		{EdgeCandidateRetired, EdgeCandidateRetired},
		{EdgeCandidateShadow, EdgeCandidateProposed},
		{EdgeCandidateActive, EdgeCandidateProposed},
		{EdgeCandidateQuarantined, EdgeCandidateProposed},
		{EdgeCandidateRetired, EdgeCandidateProposed},
		{EdgeCandidateProposed, EdgeCandidateQuarantined},
		{EdgeCandidateRetired, EdgeCandidateActive},
		{EdgeCandidateRetired, EdgeCandidateQuarantined},
		{"", EdgeCandidateActive},
		{EdgeCandidateActive, ""},
		{"unknown", EdgeCandidateShadow},
	}
	for _, pair := range invalidPairs {
		if CanTransitionEdgeCandidate(pair[0], pair[1]) {
			t.Fatalf("expected transition %q -> %q to be invalid", pair[0], pair[1])
		}
	}
}

func TestEdgePoolPolicyValidate(t *testing.T) {
	if err := DefaultEdgePoolPolicy().Validate(); err != nil {
		t.Fatalf("default policy invalid: %v", err)
	}
	bad := []EdgePoolPolicy{
		{TopK: 0, ExploreRatioPct: 10, ShadowMinUsers: 3},
		{TopK: 21, ExploreRatioPct: 10, ShadowMinUsers: 3},
		{TopK: 3, ExploreRatioPct: -1, ShadowMinUsers: 3},
		{TopK: 3, ExploreRatioPct: 51, ShadowMinUsers: 3},
		{TopK: 3, ExploreRatioPct: 10, ShadowMinUsers: 0},
		{TopK: 3, ExploreRatioPct: 10, ShadowMinUsers: 101},
	}
	for i, p := range bad {
		if p.Validate() == nil {
			t.Fatalf("case %d (%+v) should fail validation", i, p)
		}
	}
}

func TestHasSpareActiveForNodesAndRetire(t *testing.T) {
	cases := []struct {
		name   string
		active int
		modes  []string
		want   bool
	}{
		{"two_active_edge", 2, []string{"edge"}, true},
		{"one_active_edge", 1, []string{"edge"}, false},
		{"one_active_mixed", 1, []string{"edge+direct", "edge"}, false},
		{"one_active_all_hybrid", 1, []string{"edge+direct"}, true},
		{"one_active_unattached", 1, nil, true},
		{"zero_active_edge", 0, []string{"edge"}, false},
		{"dirty_empty_mode", 1, []string{""}, false},
		{"dirty_empty_mode_even_two_active", 2, []string{""}, false},
		{"negative_active", -1, []string{"edge+direct"}, false},
	}
	for _, tc := range cases {
		if got := HasSpareActiveForNodes(tc.active, tc.modes); got != tc.want {
			t.Fatalf("%s: HasSpareActiveForNodes(%d, %v) = %v, want %v", tc.name, tc.active, tc.modes, got, tc.want)
		}
	}
	for _, c := range []struct {
		cnt  int
		want bool
	}{
		{-1, false},
		{0, false},
		{2, false},
		{3, true},
		{4, true},
	} {
		if got := ShouldRecommendRetire(c.cnt); got != c.want {
			t.Fatalf("ShouldRecommendRetire(%d) = %v, want %v", c.cnt, got, c.want)
		}
	}
}

func TestEvalAutoCandidateTransitionBoundaries(t *testing.T) {
	pol := DefaultEdgePoolPolicy()

	// Shadow -> Active when healthy and enough distinct users/hours.
	dec := EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:             EdgeCandidateShadow,
		Policy:            pol,
		DistinctUsers:     3,
		ActiveClientHours: 3,
		ObsSamples:        5,
		Reachability:      f64Ptr(0.90),
		ErrRate:           f64Ptr(0.02),
	})
	if !dec.ShouldTransition || dec.ToState != EdgeCandidateActive {
		t.Fatalf("expected promote decision, got %+v", dec)
	}

	// Nil / NaN / Inf metrics must never trigger promote or quarantine.
	for _, metric := range []*float64{nil, f64Ptr(math.NaN()), f64Ptr(math.Inf(1)), f64Ptr(-0.1), f64Ptr(1.1)} {
		dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
			State:                 EdgeCandidateActive,
			Policy:                pol,
			DistinctUsers:         10,
			ActiveClientHours:     10,
			ObsSamples:            10,
			Reachability:          metric,
			ErrRate:               f64Ptr(0.01),
			PoolActiveCount:       2,
			AttachedNodeEdgeModes: []string{"edge"},
		})
		if dec.ShouldTransition {
			t.Fatalf("dirty reachability %v must not transition: %+v", metric, dec)
		}
	}

	// Zero ActiveClientHours must never transition.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateActive,
		Policy:                pol,
		DistinctUsers:         5,
		ActiveClientHours:     0,
		ObsSamples:            5,
		Reachability:          f64Ptr(0.10),
		ErrRate:               f64Ptr(0.90),
		PoolActiveCount:       2,
		AttachedNodeEdgeModes: []string{"edge"},
	})
	if dec.ShouldTransition {
		t.Fatalf("zero client hours must not transition: %+v", dec)
	}

	// Fewer distinct users than max(ShadowMinUsers, 3) must not transition.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateShadow,
		Policy:                EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, ShadowMinUsers: 5, AutoPromote: true, AutoQuarantine: true},
		DistinctUsers:         4,
		ActiveClientHours:     10,
		ObsSamples:            10,
		Reachability:          f64Ptr(0.99),
		ErrRate:               f64Ptr(0.0),
		PoolActiveCount:       2,
		AttachedNodeEdgeModes: []string{"edge"},
	})
	if dec.ShouldTransition {
		t.Fatalf("insufficient distinct users must not promote: %+v", dec)
	}

	// Missing err_rate must block shadow promotion (unknown != normal).
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:             EdgeCandidateShadow,
		Policy:            pol,
		DistinctUsers:     5,
		ActiveClientHours: 5,
		Reachability:      f64Ptr(0.99),
		ErrRate:           nil,
	})
	if dec.ShouldTransition {
		t.Fatalf("unknown err_rate must not promote shadow: %+v", dec)
	}

	// Disabled AutoPromote / AutoQuarantine switches must hold.
	polOff := EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, ShadowMinUsers: 3, AutoPromote: false, AutoQuarantine: false}
	if d := EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:             EdgeCandidateShadow,
		Policy:            polOff,
		DistinctUsers:     5,
		ActiveClientHours: 5,
		Reachability:      f64Ptr(0.99),
		ErrRate:           f64Ptr(0.0),
	}); d.ShouldTransition {
		t.Fatalf("auto_promote=false should not promote: %+v", d)
	}
	if d := EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateActive,
		Policy:                polOff,
		DistinctUsers:         5,
		ActiveClientHours:     5,
		ObsSamples:            5,
		Reachability:          f64Ptr(0.10),
		ErrRate:               f64Ptr(0.90),
		PoolActiveCount:       2,
		AttachedNodeEdgeModes: []string{"edge"},
	}); d.ShouldTransition {
		t.Fatalf("auto_quarantine=false should not quarantine: %+v", d)
	}

	// Last active on an edge-only node must NOT quarantine.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateActive,
		Policy:                pol,
		DistinctUsers:         5,
		ActiveClientHours:     5,
		ObsSamples:            5,
		Reachability:          f64Ptr(0.10),
		ErrRate:               f64Ptr(0.80),
		PoolActiveCount:       1,
		AttachedNodeEdgeModes: []string{"edge"},
	})
	if dec.ShouldTransition {
		t.Fatalf("last active with edge-only node must not quarantine: %+v", dec)
	}

	// Last active on an edge+direct node MAY quarantine.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateActive,
		Policy:                pol,
		DistinctUsers:         5,
		ActiveClientHours:     5,
		ObsSamples:            5,
		Reachability:          f64Ptr(0.10),
		ErrRate:               f64Ptr(0.01),
		PoolActiveCount:       1,
		AttachedNodeEdgeModes: []string{"edge+direct"},
	})
	if !dec.ShouldTransition || dec.ToState != EdgeCandidateQuarantined {
		t.Fatalf("expected quarantine for edge+direct node: %+v", dec)
	}

	// Active quarantine on high error rate even when reachability looks high.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateActive,
		Policy:                pol,
		DistinctUsers:         5,
		ActiveClientHours:     5,
		ObsSamples:            10,
		Reachability:          f64Ptr(0.95),
		ErrRate:               f64Ptr(0.40),
		PoolActiveCount:       2,
		AttachedNodeEdgeModes: []string{"edge"},
	})
	if !dec.ShouldTransition || dec.ToState != EdgeCandidateQuarantined {
		t.Fatalf("expected quarantine on high err rate: %+v", dec)
	}
}

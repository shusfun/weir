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
		{TopK: 0, ExploreRatioPct: 10, MinUsers: 3},
		{TopK: 21, ExploreRatioPct: 10, MinUsers: 3},
		{TopK: 3, ExploreRatioPct: -1, MinUsers: 3},
		{TopK: 3, ExploreRatioPct: 51, MinUsers: 3},
		{TopK: 3, ExploreRatioPct: 10, MinUsers: 0},
		{TopK: 3, ExploreRatioPct: 10, MinUsers: 101},
		{TopK: 3, ExploreRatioPct: 10, MinUsers: 3, MinGoodputBps: -1},
		{TopK: 3, ExploreRatioPct: 10, MinUsers: 3, MinGoodputBps: MaxEdgeMinGoodputBps + 1},
	}
	for i, p := range bad {
		if p.Validate() == nil {
			t.Fatalf("case %d (%+v) should fail validation", i, p)
		}
	}
	for _, okPol := range []EdgePoolPolicy{
		{TopK: 1, ExploreRatioPct: 0, MinUsers: 1, MinGoodputBps: 0},
		{TopK: 20, ExploreRatioPct: 50, MinUsers: 100, MinGoodputBps: MaxEdgeMinGoodputBps},
	} {
		if err := okPol.Validate(); err != nil {
			t.Fatalf("valid policy %+v failed: %v", okPol, err)
		}
	}
	if err := (EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 0}).Validate(); err == nil || err.Error() != "edge_invalid_min_users" {
		t.Fatalf("expected edge_invalid_min_users, got %v", err)
	}
	if err := (EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 3, MinGoodputBps: -1}).Validate(); err == nil || err.Error() != "edge_invalid_min_goodput_bps" {
		t.Fatalf("expected edge_invalid_min_goodput_bps, got %v", err)
	}
}

func TestNormalizeEdgeAddrAndVantage(t *testing.T) {
	if GoodputScoreRefBytesPerSec != 125000.0 {
		t.Fatalf("unexpected GoodputScoreRefBytesPerSec: %v", GoodputScoreRefBytesPerSec)
	}
	if DefaultStalledTransferBytesPerSec != 8192 {
		t.Fatalf("unexpected DefaultStalledTransferBytesPerSec: %d", DefaultStalledTransferBytesPerSec)
	}
	if DefaultEdgeGroupIntervalSeconds != 600 {
		t.Fatalf("unexpected DefaultEdgeGroupIntervalSeconds: %d", DefaultEdgeGroupIntervalSeconds)
	}

	cases := []struct {
		raw  string
		want string
	}{
		{" 1.1.1.1 ", "1.1.1.1"},
		{"[2606:4700:4700::1111]", "2606:4700:4700::1111"},
		{"2606:4700:4700::1111", "2606:4700:4700::1111"},
		{"::ffff:104.16.0.1", "104.16.0.1"},
		{"EDGE.Example.TEST.", "edge.example.test"},
		{"例子.测试", "xn--fsqu00a.xn--0zwm56d"},
		{"", ""},
		{"   ", ""},
		{"127.0.0.1", ""},
		{"10.0.0.5", ""},
		{"100.64.0.1", ""},
		{"[::1]", ""},
		{"::ffff:127.0.0.1", ""},
		{"https://example.test", ""},
		{"example.test:443", ""},
		{"user@example.test", ""},
		{"example.test/ws", ""},
		{"a..test", ""},
		{"-bad.test", ""},
		{"bad-.test", ""},
		{"singlelabel", ""},
		{"1.1.1.1:443", ""},
		{"１．１．１．１", ""},
	}
	for _, tc := range cases {
		if got := NormalizeEdgeAddr(tc.raw); got != tc.want {
			t.Errorf("NormalizeEdgeAddr(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	for _, v := range []string{EdgeProbeVantageLocalScout, EdgeProbeVantageOverseasGate, EdgeProbeVantageCenter} {
		if !ValidEdgeProbeVantage(v) {
			t.Errorf("expected vantage %q to be valid", v)
		}
	}
	for _, v := range []string{"", "LOCAL_SCOUT", "scout", "gate", "unknown"} {
		if ValidEdgeProbeVantage(v) {
			t.Errorf("expected vantage %q to be invalid", v)
		}
	}
}

func TestParseEdgeAddrPortAndFeedFormat(t *testing.T) {
	if !ValidEdgeCandidatePort(0) || !ValidEdgeCandidatePort(443) || !ValidEdgeCandidatePort(65535) {
		t.Fatal("expected valid edge candidate ports 0, 443, 65535")
	}
	if ValidEdgeCandidatePort(-1) || ValidEdgeCandidatePort(65536) {
		t.Fatal("expected invalid edge candidate ports -1 and 65536")
	}

	good := []struct {
		raw      string
		wantAddr string
		wantPort int
	}{
		{" 104.16.0.1 ", "104.16.0.1", 0},
		{"104.16.0.1:443", "104.16.0.1", 443},
		{"EDGE.Example.TEST:2053", "edge.example.test", 2053},
		{"[2606:4700:4700::1111]", "2606:4700:4700::1111", 0},
		{"[2606:4700:4700::1111]:8443", "2606:4700:4700::1111", 8443},
		{"2606:4700:4700::1111", "2606:4700:4700::1111", 0},
		{"::ffff:104.16.0.2", "104.16.0.2", 0},
		{"[::ffff:104.16.0.2]:2083", "104.16.0.2", 2083},
	}
	for _, tc := range good {
		addr, port, ok := ParseEdgeAddrPort(tc.raw)
		if !ok || addr != tc.wantAddr || port != tc.wantPort {
			t.Errorf("ParseEdgeAddrPort(%q) = (%q, %d, %v), want (%q, %d, true)", tc.raw, addr, port, ok, tc.wantAddr, tc.wantPort)
		}
	}

	bad := []string{
		"", "   ", "127.0.0.1:443", "10.0.0.1", "[::1]:443",
		"104.16.0.1:0", "104.16.0.1:65536", "104.16.0.1:-1", "104.16.0.1:+443", "104.16.0.1:abc",
		"[2606:4700::1]:0", "[2606:4700::1]8443", "[example.com]:443",
		"https://104.16.0.1:443", "104.16.0.1:443/ws", "user@104.16.0.1:443",
	}
	for _, raw := range bad {
		if addr, port, ok := ParseEdgeAddrPort(raw); ok {
			t.Errorf("ParseEdgeAddrPort(%q) = (%q, %d, true), want false", raw, addr, port)
		}
	}

	for _, f := range []EdgeFeedFormat{EdgeFeedFormatAuto, EdgeFeedFormatText, EdgeFeedFormatCFSTCSV, EdgeFeedFormatJSON} {
		if !ValidEdgeFeedFormat(f) {
			t.Errorf("expected format %q to be valid", f)
		}
	}
	for _, f := range []EdgeFeedFormat{"", "csv", "yaml"} {
		if ValidEdgeFeedFormat(f) {
			t.Errorf("expected format %q to be invalid", f)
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

	// Fewer distinct users than MinUsers (including 1 when MinUsers=1 vs clamped when MinUsers=0)
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateShadow,
		Policy:                EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 5, AutoPromote: true, AutoQuarantine: true},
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
	// Personal mode: MinUsers=1 with DistinctUsers=1 must be allowed to promote and quarantine.
	personalPol := EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 1, AutoPromote: true, AutoQuarantine: true}
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateShadow,
		Policy:                personalPol,
		DistinctUsers:         1,
		ActiveClientHours:     3,
		ObsSamples:            5,
		Reachability:          f64Ptr(0.95),
		ErrRate:               f64Ptr(0.01),
		PoolActiveCount:       1,
		AttachedNodeEdgeModes: []string{"edge"},
	})
	if !dec.ShouldTransition || dec.ToState != EdgeCandidateActive {
		t.Fatalf("MinUsers=1 should allow single-user promotion, got %+v", dec)
	}
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:                 EdgeCandidateActive,
		Policy:                personalPol,
		DistinctUsers:         1,
		ActiveClientHours:     3,
		ObsSamples:            5,
		Reachability:          f64Ptr(0.20),
		ErrRate:               f64Ptr(0.01),
		PoolActiveCount:       2,
		AttachedNodeEdgeModes: []string{"edge"},
	})
	if !dec.ShouldTransition || dec.ToState != EdgeCandidateQuarantined || dec.Reason != "auto_quarantine_low_reachability" {
		t.Fatalf("MinUsers=1 should allow single-user quarantine, got %+v", dec)
	}
	// Dirty MinUsers=0 clamps to 1, so DistinctUsers=0 must hold.
	if d := EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State:             EdgeCandidateShadow,
		Policy:            EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 0, AutoPromote: true},
		DistinctUsers:     0,
		ActiveClientHours: 5,
		Reachability:      f64Ptr(1.0),
		ErrRate:           f64Ptr(0.0),
	}); d.ShouldTransition {
		t.Fatalf("dirty MinUsers=0 with 0 distinct users must not transition: %+v", d)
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
	polOff := EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 3, AutoPromote: false, AutoQuarantine: false}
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

	// Last active on an edge-only node must NOT quarantine, and reports no_spare_active.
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
	if dec.ShouldTransition || dec.Reason != "no_spare_active" {
		t.Fatalf("last active with edge-only node must not quarantine and report no_spare_active: %+v", dec)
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

	// Low-goodput quarantine boundary matrix (bytes/s).
	goodputPol := EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 1, MinGoodputBps: 100000, AutoPromote: true, AutoQuarantine: true}
	// 1. MinGoodputBps=0 disables low-goodput quarantine even with bad ratio/goodput.
	if d := EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State: EdgeCandidateActive, Policy: personalPol, DistinctUsers: 3, ActiveClientHours: 5, ObsSamples: 10, TrafficConns: 10,
		Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(1024), LowGoodputRatio: f64Ptr(0.9),
		ConsecutiveBadWindows: 3, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
	}); d.ShouldTransition {
		t.Fatalf("MinGoodputBps=0 must not trigger low_goodput quarantine: %+v", d)
	}
	// 2. ConsecutiveBadWindows < 2 or TrafficConns < 3 must hold.
	for _, tc := range []struct {
		name string
		in   AutoCandidateTransitionInput
	}{
		{"single_bad_window", AutoCandidateTransitionInput{
			State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 10, TrafficConns: 10,
			Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(50000), LowGoodputRatio: f64Ptr(0.8),
			ConsecutiveBadWindows: 1, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
		}},
		{"too_few_traffic_conns", AutoCandidateTransitionInput{
			State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 10, TrafficConns: 2,
			Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(50000), LowGoodputRatio: f64Ptr(0.8),
			ConsecutiveBadWindows: 2, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
		}},
		{"healthy_goodput_and_ratio", AutoCandidateTransitionInput{
			State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 10, TrafficConns: 10,
			Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(100000), LowGoodputRatio: f64Ptr(0.59),
			ConsecutiveBadWindows: 2, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
		}},
		{"dirty_goodput_nil_nan_inf_neg", AutoCandidateTransitionInput{
			State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 10, TrafficConns: 10,
			Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(math.NaN()), LowGoodputRatio: f64Ptr(-0.1),
			ConsecutiveBadWindows: 2, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
		}},
		{"dirty_goodput_inf_and_ratio_above_one", AutoCandidateTransitionInput{
			State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 10, TrafficConns: 10,
			Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(math.Inf(1)), LowGoodputRatio: f64Ptr(1.1),
			ConsecutiveBadWindows: 2, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
		}},
		{"dirty_negative_goodput", AutoCandidateTransitionInput{
			State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 10, TrafficConns: 10,
			Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(-5), LowGoodputRatio: nil,
			ConsecutiveBadWindows: 2, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
		}},
	} {
		if d := EvalAutoCandidateTransition(tc.in); d.ShouldTransition {
			t.Fatalf("%s must not trigger quarantine: %+v", tc.name, d)
		}
	}
	// 3. Goodput below MinGoodputBps with ConsecutiveBadWindows=2 & spare -> auto_quarantine_low_goodput.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 5, TrafficConns: 3,
		Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: f64Ptr(99999), LowGoodputRatio: f64Ptr(0.2),
		ConsecutiveBadWindows: 2, PoolActiveCount: 2, AttachedNodeEdgeModes: []string{"edge"},
	})
	if !dec.ShouldTransition || dec.ToState != EdgeCandidateQuarantined || dec.Reason != "auto_quarantine_low_goodput" {
		t.Fatalf("expected auto_quarantine_low_goodput by p50, got %+v", dec)
	}
	// 4. LowGoodputRatio >= 0.6 with nil GoodputP50Bps & no spare -> no_spare_active.
	dec = EvalAutoCandidateTransition(AutoCandidateTransitionInput{
		State: EdgeCandidateActive, Policy: goodputPol, DistinctUsers: 1, ActiveClientHours: 3, ObsSamples: 5, TrafficConns: 3,
		Reachability: f64Ptr(0.95), ErrRate: f64Ptr(0.01), GoodputP50Bps: nil, LowGoodputRatio: f64Ptr(0.6),
		ConsecutiveBadWindows: 2, PoolActiveCount: 1, AttachedNodeEdgeModes: []string{"edge"},
	})
	if dec.ShouldTransition || dec.Reason != "no_spare_active" {
		t.Fatalf("expected no_spare_active for low goodput without spare, got %+v", dec)
	}
}

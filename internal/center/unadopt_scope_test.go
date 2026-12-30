package center

import (
	"slices"
	"testing"
)

func TestUnadoptScopeExcludedFromObservation(t *testing.T) {
	const name = "edge.pool.unadopt_candidate"
	for _, scope := range []string{"observation", "judge_remediation", "analysis", "auto_optimize"} {
		caps := catalog(scope)
		var names []string
		for _, c := range caps {
			names = append(names, c.Name)
		}
		if slices.Contains(names, name) {
			t.Errorf("catalog(%q) must not include %s", scope, name)
		}
	}
	if _, ok := findCap("dsh", name); !ok {
		t.Errorf("catalog(%q) must include %s", "dsh", name)
	}
}

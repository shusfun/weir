package subout

import (
	"slices"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

// target=weir 走 Plan.Layout，不经 RenderPlanDetailed；上线前用线上数据比对时发现
// 这条路径没有丢弃精确指向中心主机的 direct / bypass 条目。
func TestWeirLayoutDropsProtectedDirectRules(t *testing.T) {
	items, plan := protectedTestFixture()
	_, rules := plan.Layout([]string{"HK"}, items)
	for _, r := range rules {
		if r.Policy == "DIRECT" && slices.ContainsFunc(r.Values, func(v string) bool {
			_, hit := MatchesProtectedHost(plan.ProtectedHosts, r.Kind, v)
			return hit
		}) {
			t.Fatalf("weir layout still has direct rule for protected host: %+v", r)
		}
	}
	keep := func(kind, value string) bool {
		return slices.ContainsFunc(rules, func(r contracts.WeirRule) bool {
			return r.Kind == kind && r.Policy == "DIRECT" && slices.Contains(r.Values, value)
		})
	}
	if !keep("domain_suffix", "example.net") || !keep("domain", "quick.example.net") || !keep("domain", "keep.example.com") {
		t.Fatalf("weir layout dropped rules that must stay: %+v", rules)
	}
	if len(plan.Custom) != 5 || plan.Custom[0].Values[0] != "weir.example.net" {
		t.Fatalf("Layout must not modify the input plan: %+v", plan.Custom)
	}
}

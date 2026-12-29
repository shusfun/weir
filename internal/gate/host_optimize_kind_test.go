package gate

import (
	"context"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestHostOptimizeRejectsNonTuningKinds(t *testing.T) {
	called := false
	h, _, _ := setupOptimizeTestEnv(t, "ens17", "1500", func(_ context.Context, _ string, _ ...string) (string, error) {
		called = true
		return "", nil
	})
	for _, item := range []contracts.HostRepairTask{
		{Key: "dns.resolvers", Value: "public"},
		{Key: "dns.recheck", Value: "read"},
	} {
		res := h.optimizeHost(context.Background(), contracts.HostOptimizeTask{
			Items: []contracts.HostRepairTask{item},
		})
		if res.OK {
			t.Fatalf("optimizeHost accepted non-tuning item %+v", item)
		}
		if len(res.Errors) == 0 || res.Errors[0].Key != item.Key || res.Errors[0].Stage != "apply" {
			t.Fatalf("unexpected errors for %+v: %+v", item, res.Errors)
		}
		if called {
			t.Fatalf("runner must not be called for %+v", item)
		}
	}
}

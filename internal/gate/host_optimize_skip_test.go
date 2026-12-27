package gate

import (
	"context"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

// 中心按旧样本追加了 net.tcpmss，但网卡实际 MTU 已是 1500：整单仍应成功，且不碰 iptables。
func TestHostOptimizeSkipsTCPMSSWhenMTUAlready1500(t *testing.T) {
	calls := 0
	h, sysRoot, _ := setupOptimizeTestEnv(t, "ens17", "1500", func(context.Context, string, ...string) (string, error) {
		calls++
		return "", nil
	})
	seedSysctl(t, sysRoot, "net.core.somaxconn", "4096")
	res := h.optimizeHost(context.Background(), contracts.HostOptimizeTask{Items: []contracts.HostRepairTask{
		{Key: "net.core.somaxconn", Value: "8192"},
		contracts.HostTCPMSSRepair,
	}})
	if !res.OK || len(res.RolledBack) != 0 || len(res.Errors) != 0 {
		t.Fatalf("want ok without rollback, got %+v", res)
	}
	if len(res.Applied) != 1 || res.Applied[0].Key != "net.core.somaxconn" || res.Applied[0].After != "8192" {
		t.Fatalf("applied = %+v", res.Applied)
	}
	if calls != 0 {
		t.Fatalf("iptables/tc must not run, got %d calls", calls)
	}
}

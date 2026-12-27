package gate

import (
	"context"

	"github.com/shusfun/weir/internal/hoststats"
	"github.com/shusfun/weir/packages/contracts"
)

var hostSampler hoststats.Sampler

func u64(v uint64) *uint64 { return &v }

// netCounters 返回物理网卡收发累计；读不到或没有物理网卡时为空。
func netCounters() (*uint64, *uint64) {
	res, ok := hoststats.ReadHostNetCounters("/proc")
	if !ok {
		return nil, nil
	}
	return u64(res.RxBytes), u64(res.TxBytes)
}

// The fallback supports older helpers without process observations.
func sampleHost() *contracts.HostSample {
	hostSampler.RefreshDNS(context.Background())
	return hostSampler.Sample("/", nil)
}

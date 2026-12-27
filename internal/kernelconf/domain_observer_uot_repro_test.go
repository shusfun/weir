package kernelconf

import (
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestNativeInboundNamesExcludesSyntheticUoT(t *testing.T) {
	const uotBase int64 = 1 << 42
	cfg := contracts.GateConfig{
		Inbounds: []contracts.Inbound{
			{ID: 7, Kernel: "sing-box", Protocol: "vless", Tag: "real-vless", Port: 20001, Network: "tcp"},
			{ID: uotBase + 1, Kernel: "sing-box", Protocol: "shadowsocks", Tag: "weir-uot-3-7", Port: 20002, Network: "tcp"},
			{ID: uotBase + 2, Kernel: "sing-box", Protocol: "shadowsocks", Tag: "weir-uot-probe-1-7", Port: 20003, Network: "tcp"},
			{ID: 99, Kernel: "sing-box", Protocol: "shadowsocks", Tag: "weir-uot-9-99", Port: 20004, Network: "tcp"},
		},
	}

	got := NativeInboundNames(cfg, "sing-box")
	if got["inbound-7-vless"] != 7 {
		t.Fatalf("expected real inbound in NativeInboundNames, got %+v", got)
	}
	for tag, id := range got {
		if id != 7 {
			t.Fatalf("synthetic UoT inbound leaked into NativeInboundNames: tag=%q id=%d (all=%+v)", tag, id, got)
		}
	}
}

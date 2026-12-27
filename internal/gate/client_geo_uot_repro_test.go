package gate

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestClientGeoSkipsSyntheticUoTInbounds(t *testing.T) {
	const uotBase int64 = 1 << 42
	now := time.Now().UTC()
	cfg := contracts.GateConfig{
		Inbounds: []contracts.Inbound{
			{ID: 7, Kernel: "sing-box", Protocol: "vless", Tag: "real-vless", Port: 20001, Network: "tcp"},
			{ID: uotBase + 1, Kernel: "sing-box", Protocol: "shadowsocks", Tag: "weir-uot-3-7", Port: 20002, Network: "tcp"},
			{ID: uotBase + 2, Kernel: "sing-box", Protocol: "shadowsocks", Tag: "weir-uot-probe-1-7", Port: 20003, Network: "tcp"},
		},
	}
	plan := contracts.ConnectionObserver{Port: 28001, Secret: strings.Repeat("s", 32)}
	geoDB := newGateGeoDB(t.TempDir())
	defer geoDB.Close()

	c := newSingboxGeoCollector()
	liveAgg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	batchAgg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)

	mk := func(id, tag, ip string, up, down int64) nativeConnection {
		cn := nativeConnection{ID: id, Start: "t0", Upload: up, Download: down}
		cn.Metadata.InboundName = tag
		cn.Metadata.SourceIP = ip
		return cn
	}

	// Frame 1: warm baseline.
	c.absorb(cfg, plan, geoDB, liveAgg, batchAgg, nil, now)

	// Frame 2: real inbound + synthetic UoT formal & probe inbounds.
	uotTag := fmt.Sprintf("inbound-%d-shadowsocks", uotBase+1)
	uotProbeTag := fmt.Sprintf("inbound-%d-shadowsocks", uotBase+2)
	c.absorb(cfg, plan, geoDB, liveAgg, batchAgg, []nativeConnection{
		mk("c-real", "inbound-7-vless", "203.0.113.10", 100, 200),
		mk("c-uot", uotTag, "203.0.113.11", 300, 400),
		mk("c-uot-probe", uotProbeTag, "203.0.113.12", 500, 600),
		mk("c-uot-tag", "weir-uot-3-7", "203.0.113.13", 700, 800),
	}, now.Add(time.Second))

	samples, _, _ := batchAgg.Drain()
	for _, sm := range samples {
		if sm.NodeID >= uotBase {
			t.Fatalf("synthetic UoT node leaked into client geo batch: %+v", sm)
		}
	}
	if len(samples) != 1 || samples[0].NodeID != 7 {
		t.Fatalf("expected only real node 7 sample, got %+v", samples)
	}

	// Direct Record guard must also reject synthetic UoT node IDs.
	directAgg := newClientGeoAggregator(contracts.MaxClientGeoAggEntries)
	directAgg.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, uotBase+5, "", "", contracts.ClientGeoKey{Country: "US"}, 42, true, 10, 20, 0, 0, "", now)
	if leaked, _, _ := directAgg.Drain(); len(leaked) != 0 {
		t.Fatalf("aggregator.Record accepted synthetic UoT node ID: %+v", leaked)
	}
}

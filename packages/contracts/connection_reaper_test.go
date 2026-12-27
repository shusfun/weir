package contracts

import "testing"

func TestConnectionReaperPlanBounds(t *testing.T) {
	if err := DefaultConnectionReaperPlan().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []ConnectionReaperPlan{
		{Enabled: true, IdleSec: 299, DefaultWater: 48},
		{Enabled: true, IdleSec: 300, DefaultWater: 0},
		{Enabled: true, IdleSec: 300, DefaultWater: 48, PerOutbound: map[string]int{"exit": 0}},
		{Enabled: true, IdleSec: 300, DefaultWater: 48, PerOutbound: map[string]int{"": 5}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	p := ConnectionReaperPlan{IdleSec: 300, DefaultWater: 48, PerOutbound: map[string]int{"hot": 10}}
	if p.Watermark("hot") != 10 || p.Watermark("other") != 48 {
		t.Fatal("watermark override")
	}
}

func TestChainedOutbound(t *testing.T) {
	for proto, want := range map[string]bool{"freedom": false, "direct": false, "blackhole": false, "block": false, "dns": false, "socks": true, "vless": true, "hysteria2": true} {
		if ChainedOutbound(Outbound{Protocol: proto}) != want {
			t.Fatalf("%s chained != %v", proto, want)
		}
	}
	if ChainedOutbound(Outbound{Protocol: "group", Members: []Outbound{{Protocol: "freedom"}}}) {
		t.Fatal("direct-only group is chained")
	}
	if !ChainedOutbound(Outbound{Protocol: "group", Members: []Outbound{{Protocol: "freedom"}, {Protocol: "trojan"}}}) {
		t.Fatal("group with a chained member is not chained")
	}
}

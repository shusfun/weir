package kernelconf

import (
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestSingboxRejectTagMatchesInbound(t *testing.T) {
	tag := rejectInboundTag("sing-box", contracts.Inbound{ID: 7, Protocol: "shadowsocks", Tag: "node-7"})
	if tag != "inbound-7-shadowsocks" {
		t.Fatalf("sing-box reject tag = %s", tag)
	}
	if rejectInboundTag("xray", contracts.Inbound{ID: 7, Protocol: "vless", Tag: "node-7"}) != "inbound-7-vless" {
		t.Fatal("xray reject tag must match the rendered inbound tag, not node-7")
	}
}

func TestRejectUDPStopsShadowsocksListen(t *testing.T) {
	sbBytes, err := rejectUDP([]byte(`{"inbounds":[{"type":"shadowsocks","tag":"inbound-7-shadowsocks"}],"route":{"rules":[]}}`), "sing-box", []string{"inbound-7-shadowsocks"})
	if err != nil {
		t.Fatalf("sing-box rejectUDP failed: %v", err)
	}
	sb := string(sbBytes)
	if !strings.Contains(sb, `"network":"tcp"`) || !strings.Contains(sb, `"action":"reject"`) {
		t.Fatalf("sing-box shadowsocks still listens for UDP: %s", sb)
	}
	xBytes, err := rejectUDP([]byte(`{"inbounds":[{"protocol":"shadowsocks","tag":"inbound-7-shadowsocks","settings":{}}],"routing":{"rules":[]},"outbounds":[]}`), "xray", []string{"inbound-7-shadowsocks"})
	if err != nil {
		t.Fatalf("xray rejectUDP failed: %v", err)
	}
	x := string(xBytes)
	if !strings.Contains(x, `"network":"tcp"`) || !strings.Contains(x, `"protocol":"blackhole"`) {
		t.Fatalf("xray shadowsocks still listens for UDP: %s", x)
	}
}

func TestRejectUDPFailsFastInsteadOfDropping(t *testing.T) {
	in := []byte(`{"inbounds":[{"tag":"in"}],"routing":{"rules":[]},"outbounds":[{"tag":"direct","protocol":"freedom"}]}`)
	outBytes, err := rejectUDP(in, "xray", []string{"in"})
	if err != nil {
		t.Fatalf("xray rejectUDP failed: %v", err)
	}
	out := string(outBytes)
	if !strings.Contains(out, `"outboundTag":"udp-reject"`) || !strings.Contains(out, `"protocol":"blackhole"`) || strings.Contains(out, `"port":1`) {
		t.Fatalf("xray udp reject = %s", out)
	}
	sbBytes, err := rejectUDP(in, "sing-box", []string{"in"})
	if err != nil {
		t.Fatalf("sing-box rejectUDP failed: %v", err)
	}
	sb := string(sbBytes)
	if !strings.Contains(sb, `"action":"reject"`) || !strings.Contains(sb, `"network":"udp"`) {
		t.Fatalf("sing-box udp reject = %s", sb)
	}
}

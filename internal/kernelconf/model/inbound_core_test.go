package model_test

import (
	"testing"

	"github.com/shusfun/weir/internal/kernelconf/model"
)

func TestInferInboundCoreAssignsProtocolOwner(t *testing.T) {
	for _, tc := range []struct {
		protocol string
		network  string
		want     string
	}{
		{"vless", "", model.CoreSingbox},
		{"vless", "tcp", model.CoreSingbox},
		{"vless", "ws", model.CoreSingbox},
		{"vless", "grpc", model.CoreSingbox},
		{"vless", "httpupgrade", model.CoreSingbox},
		{"vless", "xhttp", model.CoreXray},
		{"vless", " XHTTP ", model.CoreXray},
		{"vmess", "ws", model.CoreSingbox},
		{"trojan", "tcp", model.CoreSingbox},
		{"shadowsocks", "tcp", model.CoreSingbox},
		{"socks", "tcp", model.CoreSingbox},
		{"http", "tcp", model.CoreSingbox},
		{"unknown", "", model.CoreSingbox},
		{"hysteria2", "udp", model.CoreSingbox},
		{"tuic", "udp", model.CoreSingbox},
		{"wireguard", "udp", model.CoreSingbox},
		{"shadowtls", "tcp", model.CoreSingbox},
		{" TUIC ", "", model.CoreSingbox},
	} {
		if got := model.InferInboundCore(tc.protocol, tc.network); got != tc.want {
			t.Fatalf("InferInboundCore(%q, %q) = %s, want %s", tc.protocol, tc.network, got, tc.want)
		}
	}
	if got := model.InboundCore(model.Inbound{Protocol: "vless", Network: "xhttp", Core: "singbox"}); got != model.CoreSingbox {
		t.Fatalf("explicit core must win: %s", got)
	}
	if got := model.InboundCore(model.Inbound{Protocol: "vless", Network: "tcp", Core: "xray"}); got != model.CoreXray {
		t.Fatalf("explicit xray core must win: %s", got)
	}
}

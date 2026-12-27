package model_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/kernelconf/model"
)

const sampleUUID = "123e4567-e89b-12d3-a456-426614174000"

func TestNormalizeCore(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", model.CoreXray},
		{"   ", model.CoreXray},
		{"xray", model.CoreXray},
		{" XRAY ", model.CoreXray},
		{"unknown", model.CoreXray},
		{"sing-box", model.CoreSingbox},
		{" SING-BOX ", model.CoreSingbox},
		{"singbox", model.CoreSingbox},
		{" SingBox ", model.CoreSingbox},
	}
	for _, tc := range cases {
		if got := model.NormalizeCore(tc.in); got != tc.want {
			t.Errorf("NormalizeCore(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestInferAndResolveInboundCore(t *testing.T) {
	cases := []struct {
		in   model.Inbound
		want string
	}{
		{model.Inbound{Protocol: "vless"}, model.CoreSingbox},
		{model.Inbound{Protocol: "vless", Network: "xhttp"}, model.CoreXray},
		{model.Inbound{Protocol: "vmess"}, model.CoreSingbox},
		{model.Inbound{Protocol: "trojan"}, model.CoreSingbox},
		{model.Inbound{Protocol: "shadowsocks"}, model.CoreSingbox},
		{model.Inbound{Protocol: "socks"}, model.CoreSingbox},
		{model.Inbound{Protocol: "http"}, model.CoreSingbox},
		{model.Inbound{Protocol: "anytls"}, model.CoreSingbox},
		{model.Inbound{Protocol: ""}, model.CoreSingbox},
		{model.Inbound{Protocol: "hysteria2"}, model.CoreSingbox},
		{model.Inbound{Protocol: " HYSTERIA2 "}, model.CoreSingbox},
		{model.Inbound{Protocol: "tuic"}, model.CoreSingbox},
		{model.Inbound{Protocol: "wireguard"}, model.CoreSingbox},
		{model.Inbound{Protocol: "shadowtls"}, model.CoreSingbox},
		{model.Inbound{Protocol: "vless", Core: "singbox"}, model.CoreSingbox},
		{model.Inbound{Protocol: "vless", Core: "xray"}, model.CoreXray},
		{model.Inbound{Protocol: "hysteria2", Core: "xray"}, model.CoreXray},
		{model.Inbound{Protocol: "tuic", Core: "   "}, model.CoreSingbox},
	}
	for _, tc := range cases {
		if got := model.InboundCore(tc.in); got != tc.want {
			t.Errorf("InboundCore(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeOutboundProtocol(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"socks5", "socks"},
		{" SOCKS5 ", "socks"},
		{"direct", "freedom"},
		{" Direct ", "freedom"},
		{"block", "blackhole"},
		{" BLOCK ", "blackhole"},
		{" VLESS ", "vless"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := model.NormalizeOutboundProtocol(tc.in); got != tc.want {
			t.Errorf("NormalizeOutboundProtocol(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestOutboundProtocolSupportedCoresAndClone(t *testing.T) {
	both := []string{model.CoreXray, model.CoreSingbox}
	singOnly := []string{model.CoreSingbox}
	cases := []struct {
		proto string
		want  []string
	}{
		{"vmess", both},
		{"socks", both},
		{"socks5", both},
		{"http", both},
		{"https", both},
		{"vless", both},
		{"trojan", both},
		{"shadowsocks", both},
		{"direct", both},
		{"block", both},
		{"dns", both},
		{"freedom", both},
		{"blackhole", both},
		{"anytls", singOnly},
		{"hysteria2", singOnly},
		{"tuic", singOnly},
		{"shadowtls", singOnly},
		{"wireguard", []string{}},
		{"", []string{}},
	}
	for _, tc := range cases {
		got := model.OutboundProtocolSupportedCores(tc.proto)
		if !slices.Equal(got, tc.want) || got == nil {
			t.Errorf("OutboundProtocolSupportedCores(%q) = %#v, want %#v", tc.proto, got, tc.want)
		}
	}

	// Mutating returned slice must not corrupt internal registry.
	mut := model.OutboundProtocolSupportedCores("vless")
	mut[0] = "tampered"
	if got := model.OutboundProtocolSupportedCores("vless"); !slices.Equal(got, both) {
		t.Fatalf("registry mutated: got %#v, want %#v", got, both)
	}
}

func TestSupportsCoreAndOutboundSupportsCore(t *testing.T) {
	if !model.SupportsCore([]string{"SINGBOX"}, "sing-box") {
		t.Fatal("expected alias match for sing-box")
	}
	if model.SupportsCore([]string{"xray"}, "sing-box") {
		t.Fatal("xray-only slice must not match sing-box")
	}
	if model.SupportsCore(nil, "xray") {
		t.Fatal("nil slice must not match any core")
	}
	if model.OutboundSupportsCore(model.Outbound{Protocol: "hysteria2"}, "xray") {
		t.Fatal("hysteria2 outbound must not support xray")
	}
	if !model.OutboundSupportsCore(model.Outbound{Protocol: "hysteria2"}, "singbox") {
		t.Fatal("hysteria2 outbound must support sing-box")
	}
	if !model.OutboundSupportsCore(model.Outbound{Protocol: "direct"}, "xray") {
		t.Fatal("direct alias outbound must support xray")
	}
}

func TestResolveRuleOutbound(t *testing.T) {
	outs := []model.Outbound{
		{ID: 1, Tag: "a"},
		{ID: 2, Tag: "b"},
		{ID: 2, Tag: "b-dup"},
	}
	if _, ok := model.ResolveRuleOutbound(model.RoutingRule{OutboundID: 0}, outs); ok {
		t.Fatal("zero outbound id must not resolve")
	}
	if _, ok := model.ResolveRuleOutbound(model.RoutingRule{OutboundID: -1}, outs); ok {
		t.Fatal("negative outbound id must not resolve")
	}
	if _, ok := model.ResolveRuleOutbound(model.RoutingRule{OutboundID: 99}, outs); ok {
		t.Fatal("missing outbound id must not resolve")
	}
	got, ok := model.ResolveRuleOutbound(model.RoutingRule{OutboundID: 2}, outs)
	if !ok || got.Tag != "b" {
		t.Fatalf("got (%+v, %v), want tag b", got, ok)
	}
}

func TestValidateOutboundProfile(t *testing.T) {
	cases := []struct {
		name    string
		out     model.Outbound
		wantErr string
	}{
		{"direct-no-endpoint", model.Outbound{Protocol: "direct"}, ""},
		{"block-no-endpoint", model.Outbound{Protocol: "block"}, ""},
		{"freedom-no-endpoint", model.Outbound{Protocol: "freedom"}, ""},
		{"blackhole-no-endpoint", model.Outbound{Protocol: "blackhole"}, ""},
		{"dns-no-endpoint", model.Outbound{Protocol: "dns"}, ""},
		{"unknown-protocol-ignored", model.Outbound{Protocol: "custom"}, ""},
		{"socks5-ok", model.Outbound{Protocol: "socks5", Address: "1.2.3.4", Port: 1080}, ""},
		{"socks-missing-addr", model.Outbound{Protocol: "socks", Address: "  ", Port: 1080}, "socks outbound requires address"},
		{"http-port-zero", model.Outbound{Protocol: "http", Address: "1.2.3.4", Port: 0}, "http outbound requires valid port"},
		{"https-port-high", model.Outbound{Protocol: "https", Address: "1.2.3.4", Port: 65536}, "https outbound requires valid port"},
		{"vless-ok", model.Outbound{Protocol: "vless", Address: "a.example", Port: 443, Username: sampleUUID}, ""},
		{"vless-bad-uuid", model.Outbound{Protocol: "vless", Address: "a.example", Port: 443, Username: "nope"}, "vless outbound requires valid uuid in username"},
		{"vmess-ok", model.Outbound{Protocol: "vmess", Address: "a.example", Port: 443, Username: sampleUUID}, ""},
		{"vmess-bad-uuid", model.Outbound{Protocol: "vmess", Address: "a.example", Port: 443, Username: "bad"}, "vmess outbound requires valid uuid in username"},
		{"trojan-ok", model.Outbound{Protocol: "trojan", Address: "a.example", Port: 443, Password: "pw"}, ""},
		{"trojan-no-pw", model.Outbound{Protocol: "trojan", Address: "a.example", Port: 443, Password: " "}, "trojan outbound requires password"},
		{"anytls-ok", model.Outbound{Protocol: "anytls", Address: "a.example", Port: 443, Password: "pw"}, ""},
		{"anytls-no-pw", model.Outbound{Protocol: "anytls", Address: "a.example", Port: 443}, "anytls outbound requires password"},
		{"ss-ok", model.Outbound{Protocol: "shadowsocks", Address: "a.example", Port: 8388, Username: "aes-128-gcm", Password: "pw"}, ""},
		{"ss-no-method", model.Outbound{Protocol: "shadowsocks", Address: "a.example", Port: 8388, Password: "pw"}, "shadowsocks outbound requires method in username"},
		{"ss-no-pw", model.Outbound{Protocol: "shadowsocks", Address: "a.example", Port: 8388, Username: "aes-128-gcm"}, "shadowsocks outbound requires password"},
		{"hy2-ok", model.Outbound{Protocol: "hysteria2", Address: "a.example", Port: 443, Password: "pw"}, ""},
		{"hy2-no-pw", model.Outbound{Protocol: "hysteria2", Address: "a.example", Port: 443}, "hysteria2 outbound requires password"},
		{"tuic-ok", model.Outbound{Protocol: "tuic", Address: "a.example", Port: 443, Username: sampleUUID, Password: "pw"}, ""},
		{"tuic-bad-uuid", model.Outbound{Protocol: "tuic", Address: "a.example", Port: 443, Username: "x", Password: "pw"}, "tuic outbound requires valid uuid in username"},
		{"tuic-no-pw", model.Outbound{Protocol: "tuic", Address: "a.example", Port: 443, Username: sampleUUID}, "tuic outbound requires password"},
		{"shadowtls-ok", model.Outbound{Protocol: "shadowtls", Address: "a.example", Port: 443, Password: "pw"}, ""},
		{"shadowtls-no-pw", model.Outbound{Protocol: "shadowtls", Address: "a.example", Port: 443}, "shadowtls outbound requires password"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := model.ValidateOutboundProfile(tc.out)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestGeneratedTags(t *testing.T) {
	if got := model.GeneratedInboundTag(model.Inbound{ID: 7, Protocol: " VLESS "}); got != "inbound-7-vless" {
		t.Fatalf("GeneratedInboundTag = %q", got)
	}
	cases := []struct {
		core     string
		id       int64
		fallback string
		want     string
	}{
		{"xray", 0, " direct ", "direct"},
		{"sing-box", -5, " fallback ", "fallback"},
		{"xray", 12, "ignored", "xray-out-12"},
		{"singbox", 12, "ignored", "singbox-out-12"},
		{"sing-box", 34, "", "singbox-out-34"},
	}
	for _, tc := range cases {
		if got := model.GeneratedOutboundTag(tc.core, tc.id, tc.fallback); got != tc.want {
			t.Errorf("GeneratedOutboundTag(%q, %d, %q) = %q, want %q", tc.core, tc.id, tc.fallback, got, tc.want)
		}
	}
}

func TestRoutingRuleAppliesToCore(t *testing.T) {
	inbounds := []model.Inbound{
		{ID: 1, Protocol: "vless", Core: model.CoreXray, Remark: "edge-xray", Enabled: true, Clients: []model.Client{{ID: 101}}},
		{ID: 2, Protocol: "vless", Core: model.CoreXray, Remark: "disabled-xray", Enabled: false, Clients: []model.Client{{ID: 102}}},
		{ID: 3, Protocol: "hysteria2", Remark: "edge-sb", Enabled: true, Clients: []model.Client{{ID: 103}}},
	}
	cases := []struct {
		name     string
		rule     model.RoutingRule
		inbounds []model.Inbound
		core     string
		want     bool
	}{
		{"client-match-enabled", model.RoutingRule{ClientID: 101, InboundID: 3}, inbounds, "xray", true},
		{"client-match-wrong-core", model.RoutingRule{ClientID: 101}, inbounds, "sing-box", false},
		{"client-match-disabled", model.RoutingRule{ClientID: 102}, inbounds, "xray", false},
		{"client-missing", model.RoutingRule{ClientID: 999}, inbounds, "xray", false},
		{"inbound-id-match", model.RoutingRule{InboundID: 3, InboundTag: "edge-xray"}, inbounds, "sing-box", true},
		{"inbound-id-disabled", model.RoutingRule{InboundID: 2}, inbounds, "xray", false},
		{"inbound-id-missing", model.RoutingRule{InboundID: 99}, inbounds, "xray", false},
		{"tag-matches-generated", model.RoutingRule{InboundTag: "inbound-1-vless"}, inbounds, "xray", true},
		{"tag-matches-remark", model.RoutingRule{InboundTag: " edge-sb "}, inbounds, "sing-box", true},
		{"tag-matches-disabled", model.RoutingRule{InboundTag: "disabled-xray"}, inbounds, "xray", false},
		{"tag-missing", model.RoutingRule{InboundTag: "unknown"}, inbounds, "xray", false},
		{"global-has-enabled-core", model.RoutingRule{}, inbounds, "sing-box", true},
		{"global-empty-inbounds", model.RoutingRule{}, nil, "xray", true},
		{"global-only-disabled", model.RoutingRule{}, inbounds[1:2], "xray", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := model.RoutingRuleAppliesToCore(tc.rule, tc.inbounds, tc.core); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsUUID(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{sampleUUID, true},
		{"  " + strings.ToUpper(sampleUUID) + "  ", true},
		{"00000000-0000-0000-0000-000000000000", true},
		{"", false},
		{"123e4567e89b12d3a456426614174000", false},
		{"123e4567-e89b-12d3-a456-42661417400g", false},
		{"123e4567_e89b-12d3-a456-426614174000", false},
		{"123e4567-e89b-12d3-a456-42661417400", false},
		{"123e4567-e89b-12d3-a456-4266141740000", false},
		{"123e4567-e89b-12d3-a456-4266141740é", false},
	}
	for _, tc := range cases {
		if got := model.IsUUID(tc.in); got != tc.want {
			t.Errorf("IsUUID(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

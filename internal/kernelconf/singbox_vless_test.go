package kernelconf

import (
	"slices"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestSingboxVLESSVMessTrojanAndUoT(t *testing.T) {
	dir := certs(t)
	cfg := contracts.GateConfig{
		Drivers: map[string]string{"sing-box": driverText(t, "sing-box-1.12")},
		Ports:   contracts.PortPlan{SingboxStats: 21002},
		Inbounds: []contracts.Inbound{
			{
				ID:       1,
				Tag:      "sb-reality-tcp",
				Kernel:   "sing-box",
				Protocol: "vless",
				Port:     25001,
				Network:  "tcp",
				Security: "reality",
				Settings: map[string]any{
					"reality_dest":         "www.microsoft.com:8443",
					"reality_server_names": "www.microsoft.com, microsoft.com",
					"reality_private_key":  "kKB1Vv7m0wN3hOq1oQv0b9nN5mF3V6Q2l1c8pZ0yGXE",
					"reality_short_id":     "a1b2c3d4",
				},
			},
			{
				ID:       2,
				Tag:      "sb-reality-grpc",
				Kernel:   "sing-box",
				Protocol: "vless",
				Port:     25002,
				Network:  "grpc",
				Security: "reality",
				Settings: map[string]any{
					"grpc_service_name":   "grpc-svc",
					"reality_private_key": "kKB1Vv7m0wN3hOq1oQv0b9nN5mF3V6Q2l1c8pZ0yGXE",
					"reality_short_id":    "deadbeef",
				},
			},
			{
				ID:       3,
				Tag:      "sb-vless-ws",
				Kernel:   "sing-box",
				Protocol: "vless",
				Port:     25003,
				Network:  "ws",
				Security: "tls",
				CertID:   5,
				Settings: map[string]any{"ws_path": "/vless-ws", "ws_host": "ws.example.test", "tls_sni": "ws.example.test", "tls_alpn": "http/1.1"},
			},
			{
				ID:       4,
				Tag:      "sb-vmess-ws",
				Kernel:   "sing-box",
				Protocol: "vmess",
				Port:     25004,
				Network:  "ws",
				Security: "tls",
				CertID:   5,
				Settings: map[string]any{"ws_path": "/vmess-ws", "ws_host": "vm.example.test", "tls_sni": "vm.example.test"},
			},
			{
				ID:       5,
				Tag:      "sb-vless-hu",
				Kernel:   "sing-box",
				Protocol: "vless",
				Port:     25005,
				Network:  "httpupgrade",
				Security: "tls",
				CertID:   5,
				Settings: map[string]any{"httpupgrade_path": "/hu-secret", "httpupgrade_host": "hu.example.test", "tls_sni": "hu.example.test"},
			},
			{
				ID:       6,
				Tag:      "sb-trojan",
				Kernel:   "sing-box",
				Protocol: "trojan",
				Port:     25006,
				Network:  "tcp",
				Security: "tls",
				CertID:   5,
				Settings: map[string]any{"tls_sni": "tj.example.test", "tls_alpn": "h2,http/1.1"},
			},
		},
		Credentials: []contracts.Credential{
			{ID: 11, InboundID: 1, StatsKey: "u1-r-tcp", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"},
			{ID: 12, InboundID: 2, StatsKey: "u1-r-grpc", UserKey: "u1", UUID: "22222222-2222-4222-8222-222222222222"},
			{ID: 13, InboundID: 3, StatsKey: "u1-vl-ws", UserKey: "u1", UUID: "33333333-3333-4333-8333-333333333333"},
			{ID: 14, InboundID: 4, StatsKey: "u1-vm-ws", UserKey: "u1", UUID: "44444444-4444-4444-8444-444444444444"},
			{ID: 15, InboundID: 5, StatsKey: "u1-vl-hu", UserKey: "u1", UUID: "55555555-5555-4555-8555-555555555555"},
			{ID: 16, InboundID: 6, StatsKey: "u1-tj", UserKey: "u1", Password: "trojan-password"},
		},
		Outbounds: []contracts.Outbound{
			{
				ID:       40,
				Tag:      "ss-uot",
				Protocol: "shadowsocks",
				Address:  "198.51.100.5",
				Port:     8388,
				Username: "2022-blake3-aes-128-gcm",
				Password: "c2VydmVyLWtleS0xNi1iMDE=",
				Settings: map[string]any{"udp_over_tcp": true},
			},
		},
	}

	out, err := Build(cfg, Options{CertDir: dir})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if len(out.Xray) != 0 {
		t.Fatalf("expected no xray config, got %d bytes", len(out.Xray))
	}
	doc := decode(t, out.Singbox)
	byTag := map[string]map[string]any{}
	for _, raw := range doc["inbounds"].([]any) {
		m := raw.(map[string]any)
		byTag[m["tag"].(string)] = m
	}

	// 1. VLESS + REALITY + tcp
	rTCP := byTag["inbound-1-vless"]
	if rTCP == nil {
		t.Fatalf("missing inbound-1-vless (must use ib.stats_tag), tags=%v", byTag)
	}
	rTCPUser := rTCP["users"].([]any)[0].(map[string]any)
	if rTCPUser["name"] != "u1-r-tcp" || rTCPUser["flow"] != "xtls-rprx-vision" {
		t.Fatalf("reality tcp user = %+v", rTCPUser)
	}
	rTCPTLS := rTCP["tls"].(map[string]any)
	if rTCPTLS["enabled"] != true || rTCPTLS["server_name"] != "www.microsoft.com" {
		t.Fatalf("reality tcp tls = %+v", rTCPTLS)
	}
	rTCPReality := rTCPTLS["reality"].(map[string]any)
	hs := rTCPReality["handshake"].(map[string]any)
	if hs["server"] != "www.microsoft.com" || hs["server_port"] != float64(8443) {
		t.Fatalf("reality tcp handshake = %+v", hs)
	}
	if rTCPReality["short_id"].([]any)[0] != "a1b2c3d4" || rTCPReality["private_key"] == "" {
		t.Fatalf("reality tcp reality = %+v", rTCPReality)
	}
	if _, hasTransport := rTCP["transport"]; hasTransport {
		t.Fatalf("reality tcp must not have transport: %+v", rTCP["transport"])
	}

	// 2. VLESS + REALITY + grpc (default dest, NO flow)
	rGRPC := byTag["inbound-2-vless"]
	rGRPCUser := rGRPC["users"].([]any)[0].(map[string]any)
	if flow, exists := rGRPCUser["flow"]; exists && flow != "" {
		t.Fatalf("reality grpc user must not set flow, got %v", flow)
	}
	rGRPCHS := rGRPC["tls"].(map[string]any)["reality"].(map[string]any)["handshake"].(map[string]any)
	if rGRPCHS["server"] != "www.cloudflare.com" || rGRPCHS["server_port"] != float64(443) {
		t.Fatalf("reality grpc default handshake = %+v", rGRPCHS)
	}
	if rGRPC["transport"].(map[string]any)["type"] != "grpc" || rGRPC["transport"].(map[string]any)["service_name"] != "grpc-svc" {
		t.Fatalf("reality grpc transport = %+v", rGRPC["transport"])
	}

	// 3. VLESS + WS + TLS
	vlWS := byTag["inbound-3-vless"]
	vlWSTrans := vlWS["transport"].(map[string]any)
	if vlWSTrans["type"] != "ws" || vlWSTrans["path"] != "/vless-ws" || vlWSTrans["headers"].(map[string]any)["Host"] != "ws.example.test" {
		t.Fatalf("vless ws transport = %+v", vlWSTrans)
	}

	// 4. VMess + WS + TLS
	vmWS := byTag["inbound-4-vmess"]
	if vmWS["type"] != "vmess" || vmWS["transport"].(map[string]any)["path"] != "/vmess-ws" {
		t.Fatalf("vmess ws inbound = %+v", vmWS)
	}

	// 5. VLESS + HTTPUpgrade + TLS (must read httpupgrade_path)
	vlHU := byTag["inbound-5-vless"]
	vlHUTrans := vlHU["transport"].(map[string]any)
	if vlHUTrans["type"] != "httpupgrade" || vlHUTrans["path"] != "/hu-secret" || vlHUTrans["host"] != "hu.example.test" {
		t.Fatalf("vless httpupgrade transport = %+v", vlHUTrans)
	}

	// 6. Trojan + TLS
	tj := byTag["inbound-6-trojan"]
	if tj["type"] != "trojan" || tj["users"].([]any)[0].(map[string]any)["password"] != "trojan-password" {
		t.Fatalf("trojan inbound = %+v", tj)
	}

	// 7. v2ray_api stats include all inbounds and users
	stats := doc["experimental"].(map[string]any)["v2ray_api"].(map[string]any)["stats"].(map[string]any)
	toStrings := func(raw any) []string {
		arr := raw.([]any)
		out := make([]string, len(arr))
		for i, v := range arr {
			out[i] = v.(string)
		}
		return out
	}
	inStats := toStrings(stats["inbounds"])
	for _, want := range []string{"inbound-1-vless", "inbound-2-vless", "inbound-3-vless", "inbound-4-vmess", "inbound-5-vless", "inbound-6-trojan"} {
		if !slices.Contains(inStats, want) {
			t.Fatalf("v2ray_api stats.inbounds missing %s: %v", want, inStats)
		}
	}
	userStats := toStrings(stats["users"])
	for _, want := range []string{"u1-r-tcp", "u1-r-grpc", "u1-vl-ws", "u1-vm-ws", "u1-vl-hu", "u1-tj"} {
		if !slices.Contains(userStats, want) {
			t.Fatalf("v2ray_api stats.users missing %s: %v", want, userStats)
		}
	}

	// 8. Shadowsocks UoT outbound present
	foundUoT := false
	for _, raw := range doc["outbounds"].([]any) {
		ob := raw.(map[string]any)
		if ob["type"] == "shadowsocks" {
			uot, _ := ob["udp_over_tcp"].(map[string]any)
			if uot["enabled"] == true {
				foundUoT = true
			}
		}
	}
	if !foundUoT {
		t.Fatalf("expected shadowsocks outbound with udp_over_tcp enabled, outbounds=%+v", doc["outbounds"])
	}
}

func TestSingboxRealityInvalidDestRejected(t *testing.T) {
	cfg := contracts.GateConfig{
		Drivers: map[string]string{"sing-box": driverText(t, "sing-box-1.12")},
		Ports:   contracts.PortPlan{SingboxStats: 21002},
		Inbounds: []contracts.Inbound{
			{
				ID:       1,
				Tag:      "bad-dest",
				Kernel:   "sing-box",
				Protocol: "vless",
				Port:     25001,
				Network:  "tcp",
				Security: "reality",
				Settings: map[string]any{
					"reality_dest":        "www.microsoft.com:99999",
					"reality_private_key": "kKB1Vv7m0wN3hOq1oQv0b9nN5mF3V6Q2l1c8pZ0yGXE",
				},
			},
		},
		Credentials: []contracts.Credential{
			{ID: 11, InboundID: 1, StatsKey: "u1", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"},
		},
	}
	if _, err := Build(cfg, Options{CertDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "reality_dest") {
		t.Fatalf("expected invalid reality_dest error, got %v", err)
	}
}

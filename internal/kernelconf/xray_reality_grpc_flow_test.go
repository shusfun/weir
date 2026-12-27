package kernelconf

import (
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestXrayRealityGRPCMustNotSetVisionFlow(t *testing.T) {
	cfg := contracts.GateConfig{
		Drivers: map[string]string{"xray": driverText(t, "xray-26.3")},
		Ports:   contracts.PortPlan{XrayStats: 21001},
		Inbounds: []contracts.Inbound{
			{
				ID:       1,
				Tag:      "reality-grpc",
				Kernel:   "xray",
				Protocol: "vless",
				Port:     24001,
				Network:  "grpc",
				Security: "reality",
				Settings: map[string]any{
					"grpc_service_name":    "svc",
					"reality_dest":         "www.cloudflare.com:443",
					"reality_server_names": "www.cloudflare.com",
					"reality_private_key":  "kKB1Vv7m0wN3hOq1oQv0b9nN5mF3V6Q2l1c8pZ0yGXE",
					"reality_short_id":     "a1b2c3d4",
				},
			},
			{
				ID:       2,
				Tag:      "reality-tcp",
				Kernel:   "xray",
				Protocol: "vless",
				Port:     24002,
				Network:  "tcp",
				Security: "reality",
				Settings: map[string]any{
					"reality_dest":         "www.cloudflare.com:443",
					"reality_server_names": "www.cloudflare.com",
					"reality_private_key":  "kKB1Vv7m0wN3hOq1oQv0b9nN5mF3V6Q2l1c8pZ0yGXE",
					"reality_short_id":     "a1b2c3d4",
				},
			},
		},
		Credentials: []contracts.Credential{
			{ID: 11, InboundID: 1, StatsKey: "c11", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"},
			{ID: 12, InboundID: 2, StatsKey: "c12", UserKey: "u1", UUID: "22222222-2222-4222-8222-222222222222"},
		},
	}
	out, err := Build(cfg, Options{CertDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	doc := decode(t, out.Xray)
	byTag := map[string]map[string]any{}
	for _, raw := range doc["inbounds"].([]any) {
		m := raw.(map[string]any)
		byTag[m["tag"].(string)] = m
	}

	grpcClients := byTag["inbound-1-vless"]["settings"].(map[string]any)["clients"].([]any)
	grpcClient := grpcClients[0].(map[string]any)
	if flow, exists := grpcClient["flow"]; exists && flow != "" {
		t.Fatalf("VLESS+REALITY+gRPC client must not set flow, got %v", flow)
	}

	tcpClients := byTag["inbound-2-vless"]["settings"].(map[string]any)["clients"].([]any)
	tcpClient := tcpClients[0].(map[string]any)
	if tcpClient["flow"] != "xtls-rprx-vision" {
		t.Fatalf("VLESS+REALITY+tcp client flow = %v, want xtls-rprx-vision", tcpClient["flow"])
	}
}

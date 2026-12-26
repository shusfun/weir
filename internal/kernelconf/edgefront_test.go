package kernelconf

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestXrayHTTPUpgradeDriverInheritanceAndRendering(t *testing.T) {
	for _, drvName := range []string{"xray-1.8", "xray-26.3", "xray-26.10", "xray-26.12"} {
		t.Run(drvName, func(t *testing.T) {
			cfg := contracts.GateConfig{
				Drivers: map[string]string{"xray": driverText(t, drvName)},
				Ports:   contracts.PortPlan{XrayStats: 21001},
				Inbounds: []contracts.Inbound{
					{
						ID:       1,
						Tag:      "hu-custom",
						Kernel:   "xray",
						Protocol: "vless",
						Port:     24011,
						Network:  "httpupgrade",
						Security: "none",
						Settings: map[string]any{"ws_path": "/upgrade", "ws_host": "cdn.example.test"},
					},
					{
						ID:       2,
						Tag:      "hu-default",
						Kernel:   "xray",
						Protocol: "vmess",
						Port:     24012,
						Network:  "httpupgrade",
						Security: "none",
					},
					{
						ID:       3,
						Tag:      "hu-preset-keys",
						Kernel:   "xray",
						Protocol: "vless",
						Port:     24013,
						Network:  "httpupgrade",
						Security: "none",
						Settings: map[string]any{"httpupgrade_path": "/hu-secret", "httpupgrade_host": "hu.example.test"},
					},
				},
				Credentials: []contracts.Credential{
					{ID: 11, InboundID: 1, StatsKey: "c11", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"},
					{ID: 12, InboundID: 2, StatsKey: "c12", UserKey: "u2", UUID: "22222222-2222-4222-8222-222222222222"},
					{ID: 13, InboundID: 3, StatsKey: "c13", UserKey: "u3", UUID: "33333333-3333-4333-8333-333333333333"},
				},
			}
			out, err := Build(cfg, Options{CertDir: t.TempDir()})
			if err != nil {
				t.Fatalf("%s Build failed: %v", drvName, err)
			}
			doc := decode(t, out.Xray)
			logCfg := doc["log"].(map[string]any)
			if logCfg["access"] != "none" {
				t.Fatalf("%s log.access = %v, want none", drvName, logCfg["access"])
			}
			ins := doc["inbounds"].([]any)
			in1 := ins[0].(map[string]any)["streamSettings"].(map[string]any)
			hu1 := in1["httpupgradeSettings"].(map[string]any)
			if hu1["path"] != "/upgrade" || hu1["host"] != "cdn.example.test" {
				t.Fatalf("%s custom httpupgradeSettings = %+v", drvName, hu1)
			}
			in2 := ins[1].(map[string]any)["streamSettings"].(map[string]any)
			hu2 := in2["httpupgradeSettings"].(map[string]any)
			if hu2["path"] != "/" {
				t.Fatalf("%s default httpupgradeSettings = %+v", drvName, hu2)
			}
			if _, hasHost := hu2["host"]; hasHost {
				t.Fatalf("%s unexpected empty host in httpupgradeSettings: %+v", drvName, hu2)
			}
			in3 := ins[2].(map[string]any)["streamSettings"].(map[string]any)
			hu3 := in3["httpupgradeSettings"].(map[string]any)
			if hu3["path"] != "/hu-secret" || hu3["host"] != "hu.example.test" {
				t.Fatalf("%s preset httpupgradeSettings = %+v", drvName, hu3)
			}
		})
	}
}

func TestEdgeFrontManagedLoopbackBackends(t *testing.T) {
	certDir := certs(t)
	ws1Prefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 1, "cf1", "ws")
	ws2Prefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 1, "cf2", "ws")
	huPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 2, "cf1", "httpupgrade")
	xhPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 3, "cf1", "xhttp")
	_, grLinkPrefix := contracts.EdgeCandidateRoutePrefix("test-salt", 4, "cf1", "grpc")
	cfg := contracts.GateConfig{
		Drivers: map[string]string{"xray": driverText(t, "xray-26.3")},
		Ports:   contracts.PortPlan{XrayStats: 21001},
		Inbounds: []contracts.Inbound{
			{ID: 1, Tag: "node-ws", Kernel: "xray", Protocol: "vless", Port: 443, Network: "ws", Security: "tls", CertID: 5, Settings: map[string]any{"ws_path": "/old"}},
			{ID: 2, Tag: "node-hu", Kernel: "xray", Protocol: "vless", Port: 443, Network: "httpupgrade", Security: "tls", CertID: 5},
			{ID: 3, Tag: "node-xh", Kernel: "xray", Protocol: "vless", Port: 443, Network: "xhttp", Security: "tls", CertID: 5, Settings: map[string]any{"xhttp_mode": "auto"}},
			{ID: 4, Tag: "node-gr", Kernel: "xray", Protocol: "trojan", Port: 443, Network: "grpc", Security: "tls", CertID: 5},
		},
		Credentials: []contracts.Credential{
			{ID: 11, InboundID: 1, StatsKey: "c11", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"},
			{ID: 12, InboundID: 2, StatsKey: "c12", UserKey: "u1", UUID: "22222222-2222-4222-8222-222222222222"},
			{ID: 13, InboundID: 3, StatsKey: "c13", UserKey: "u1", UUID: "33333333-3333-4333-8333-333333333333"},
			{ID: 14, InboundID: 4, StatsKey: "c14", UserKey: "u1", Password: "pw4"},
		},
		EdgeFront: &contracts.EdgeFrontConfig{
			Listeners: []contracts.EdgeFrontListener{{
				Port:   443,
				CertID: 5,
				SNIs:   []string{"edge.example.test"},
				Routes: []contracts.EdgeFrontRoute{
					{NodeID: 1, CandidateCode: "cf1", PathPrefix: ws1Prefix, Transport: "ws", BackendPort: 29001, OrigPath: "/ws-orig"},
					{NodeID: 1, CandidateCode: "cf2", PathPrefix: ws2Prefix, Transport: "ws", BackendPort: 29001, OrigPath: "/ws-orig"},
					{NodeID: 2, CandidateCode: "cf1", PathPrefix: huPrefix, Transport: "httpupgrade", BackendPort: 29002, OrigPath: "/hu-orig"},
					{NodeID: 3, CandidateCode: "cf1", PathPrefix: xhPrefix, Transport: "xhttp", BackendPort: 29003, OrigPath: "/xh-orig"},
					{NodeID: 4, CandidateCode: "cf1", LinkTagPrefix: grLinkPrefix, Transport: "grpc", BackendPort: 29004, OrigServiceName: "grpc-orig"},
				},
			}},
		},
	}
	out, err := Build(cfg, Options{CertDir: certDir})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	doc := decode(t, out.Xray)
	logCfg := doc["log"].(map[string]any)
	if logCfg["access"] != "none" {
		t.Fatalf("log.access = %v, want none", logCfg["access"])
	}
	byTag := map[string]map[string]any{}
	for _, raw := range doc["inbounds"].([]any) {
		m := raw.(map[string]any)
		byTag[m["tag"].(string)] = m
	}
	checks := []struct {
		tag     string
		port    float64
		network string
		key     string
		subKey  string
		want    string
	}{
		{"inbound-1-vless", 29001, "ws", "wsSettings", "path", "/ws-orig"},
		{"inbound-2-vless", 29002, "httpupgrade", "httpupgradeSettings", "path", "/hu-orig"},
		{"inbound-3-vless", 29003, "xhttp", "xhttpSettings", "path", "/xh-orig"},
		{"inbound-4-trojan", 29004, "grpc", "grpcSettings", "serviceName", "grpc-orig"},
	}
	for _, tc := range checks {
		in := byTag[tc.tag]
		if in == nil {
			t.Fatalf("missing inbound %s", tc.tag)
		}
		if in["listen"] != "127.0.0.1" || in["port"] != tc.port {
			t.Fatalf("%s listen/port = %v/%v, want 127.0.0.1/%v", tc.tag, in["listen"], in["port"], tc.port)
		}
		ss := in["streamSettings"].(map[string]any)
		if ss["network"] != tc.network || ss["security"] != "none" {
			t.Fatalf("%s streamSettings = %+v", tc.tag, ss)
		}
		if _, hasTLS := ss["tlsSettings"]; hasTLS {
			t.Fatalf("%s unexpectedly kept tlsSettings: %+v", tc.tag, ss)
		}
		sub := ss[tc.key].(map[string]any)
		if sub[tc.subKey] != tc.want {
			t.Fatalf("%s %s.%s = %v, want %v", tc.tag, tc.key, tc.subKey, sub[tc.subKey], tc.want)
		}
	}
}

func TestEdgeFrontRejectsTrustedXFFAndConflicts(t *testing.T) {
	certDir := certs(t)
	cfg := sampleConfig(t)
	cfg.Inbounds[0].Settings["trustedXForwardedFor"] = true
	if _, err := Build(cfg, Options{CertDir: certDir}); err == nil || !strings.Contains(err.Error(), "trustedXForwardedFor") {
		t.Fatalf("trustedXForwardedFor in settings accepted: %v", err)
	}

	c1Prefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 1, "c1", "ws")
	c2Prefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 2, "c1", "ws")
	cfg = contracts.GateConfig{
		Drivers: map[string]string{"xray": driverText(t, "xray-26.3")},
		Ports:   contracts.PortPlan{XrayStats: 21001},
		Inbounds: []contracts.Inbound{
			{ID: 1, Tag: "n1", Kernel: "xray", Protocol: "vless", Port: 443, Network: "ws"},
			{ID: 2, Tag: "n2", Kernel: "xray", Protocol: "vless", Port: 8443, Network: "ws"},
		},
		EdgeFront: &contracts.EdgeFrontConfig{
			Listeners: []contracts.EdgeFrontListener{{
				Port:   443,
				CertID: 5,
				Routes: []contracts.EdgeFrontRoute{
					{NodeID: 1, CandidateCode: "c1", PathPrefix: c1Prefix, Transport: "ws", BackendPort: 29001, OrigPath: "/ws1"},
					{NodeID: 2, CandidateCode: "c1", PathPrefix: c2Prefix, Transport: "ws", BackendPort: 29001, OrigPath: "/ws2"},
				},
			}},
		},
	}
	if _, err := Build(cfg, Options{CertDir: certDir}); err == nil {
		t.Fatal("shared backend port across different nodes accepted")
	}
}

func TestEdgeFrontDirectRoutesAndRootPathValidation(t *testing.T) {
	certDir := certs(t)
	wsPrefix, _ := contracts.EdgeCandidateRoutePrefix("test-salt", 1, "cf1", "ws")
	cfg := contracts.GateConfig{
		Drivers: map[string]string{"xray": driverText(t, "xray-26.3")},
		Ports:   contracts.PortPlan{XrayStats: 21001},
		Inbounds: []contracts.Inbound{
			{ID: 1, Tag: "node-ed", Kernel: "xray", Protocol: "vless", Port: 443, Network: "ws", Security: "tls", CertID: 5},
			{ID: 2, Tag: "node-gr", Kernel: "xray", Protocol: "trojan", Port: 443, Network: "grpc", Security: "tls", CertID: 5},
		},
		Credentials: []contracts.Credential{
			{ID: 11, InboundID: 1, StatsKey: "c11", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"},
			{ID: 12, InboundID: 2, StatsKey: "c12", UserKey: "u1", Password: "pw2"},
		},
		EdgeFront: &contracts.EdgeFrontConfig{
			Listeners: []contracts.EdgeFrontListener{{
				Port:   443,
				CertID: 5,
				SNIs:   []string{"edge.example.test"},
				Routes: []contracts.EdgeFrontRoute{
					{NodeID: 1, CandidateCode: "cf1", PathPrefix: wsPrefix, Transport: "ws", BackendPort: 29001, OrigPath: "/ws-orig"},
					{NodeID: 1, Direct: true, Transport: "ws", BackendPort: 29001, OrigPath: "/ws-orig"},
					{NodeID: 2, Direct: true, Transport: "grpc", BackendPort: 29002, OrigServiceName: "grpc-direct"},
				},
			}},
		},
	}
	out, err := Build(cfg, Options{CertDir: certDir})
	if err != nil {
		t.Fatalf("Build with direct routes failed: %v", err)
	}
	doc := decode(t, out.Xray)
	byTag := map[string]map[string]any{}
	for _, raw := range doc["inbounds"].([]any) {
		m := raw.(map[string]any)
		byTag[m["tag"].(string)] = m
	}
	if in1 := byTag["inbound-1-vless"]; in1 == nil || in1["listen"] != "127.0.0.1" || in1["port"] != float64(29001) {
		t.Fatalf("edge+direct inbound mismatch: %+v", in1)
	}
	if in2 := byTag["inbound-2-trojan"]; in2 == nil || in2["listen"] != "127.0.0.1" || in2["port"] != float64(29002) {
		t.Fatalf("direct grpc inbound mismatch: %+v", in2)
	}

	// Direct 根路径必须拒绝。
	cfg.EdgeFront.Listeners[0].Routes[1].OrigPath = "/"
	if _, err := Build(cfg, Options{CertDir: certDir}); err == nil || !strings.Contains(err.Error(), "edge_direct_root_path_forbidden") {
		t.Fatalf("expected edge_direct_root_path_forbidden, got %v", err)
	}
}

func TestEnforceXrayLoopbackAndLogAccess(t *testing.T) {
	baseTree := func(listen, security, access string, extra map[string]any) any {
		stream := map[string]any{"network": "ws", "security": security}
		for k, v := range extra {
			stream[k] = v
		}
		doc := map[string]any{
			"log": map[string]any{"loglevel": "warning"},
			"inbounds": []any{
				map[string]any{"tag": "api", "listen": "127.0.0.1", "port": float64(21001), "protocol": "dokodemo-door"},
				map[string]any{"tag": "ef-backend", "listen": listen, "port": float64(29001), "protocol": "vless", "streamSettings": stream},
			},
			"api": map[string]any{"listen": "127.0.0.1:21001"},
		}
		if access != "<omit>" {
			doc["log"].(map[string]any)["access"] = access
		}
		raw, _ := json.Marshal(doc)
		var out any
		_ = json.Unmarshal(raw, &out)
		return out
	}

	ports := map[int]bool{}
	edgeBackends := map[int]bool{29001: true}
	certDir := t.TempDir()

	// 放行受管回环后端端口（ports 中无 29001，仅在 edgeBackends 中）。
	for _, loop := range []string{"127.0.0.1", "::1", "localhost"} {
		if err := enforce("xray", baseTree(loop, "none", "none", nil), 21001, ports, edgeBackends, certDir); err != nil {
			t.Fatalf("valid loopback %s rejected: %v", loop, err)
		}
	}

	cases := []struct {
		name string
		tree any
		want string
	}{
		{"non-loopback-0.0.0.0", baseTree("0.0.0.0", "none", "none", nil), "回环"},
		{"non-loopback-lan", baseTree("192.168.1.10", "none", "none", nil), "回环"},
		{"tls-on-backend", baseTree("127.0.0.1", "tls", "none", nil), "security=none"},
		{"missing-log-access", baseTree("127.0.0.1", "none", "<omit>", nil), "log.access"},
		{"empty-log-access", baseTree("127.0.0.1", "none", "", nil), "log.access"},
		{"file-log-access", baseTree("127.0.0.1", "none", "/var/log/xray.log", nil), "log.access"},
		{"trusted-xff", baseTree("127.0.0.1", "none", "none", map[string]any{"sockopt": map[string]any{"trustedXForwardedFor": []string{"127.0.0.1"}}}), "trustedXForwardedFor"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := enforce("xray", tc.tree, 21001, ports, edgeBackends, certDir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestHTTPUpgradeSettingsOverrideResidualWSKeys(t *testing.T) {
	in := contracts.Inbound{
		ID:       1,
		Tag:      "hu-override",
		Kernel:   "xray",
		Protocol: "vless",
		Port:     2087,
		Network:  "httpupgrade",
		Security: "none",
		Settings: map[string]any{
			"ws_path":          "/old-ws",
			"ws_host":          "old.example.test",
			"httpupgrade_path": "/new-hu",
			"httpupgrade_host": "cdn.example.test",
		},
	}
	converted, _, _, err := toInbounds(contracts.GateConfig{Inbounds: []contracts.Inbound{in}}, Options{})
	if err != nil || len(converted) != 1 {
		t.Fatalf("convertInbounds failed: %v", err)
	}
	if converted[0].WsPath != "/new-hu" || converted[0].WsHost != "cdn.example.test" {
		t.Fatalf("expected httpupgrade_* to override residual ws_*, got path=%q host=%q", converted[0].WsPath, converted[0].WsHost)
	}
}

package kernelconf

import (
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func shaperConfig(t *testing.T) contracts.GateConfig {
	t.Helper()
	cfg := sampleConfig(t)
	cfg.Inbounds = []contracts.Inbound{{ID: 1, Tag: "hk-ss", Kernel: "sing-box", Protocol: "shadowsocks", Port: 24443}}
	cfg.Credentials = cfg.Credentials[:2]
	cfg.Routes = []contracts.Route{
		{ID: 2, InboundTag: "hk-ss", StatsKey: "c11", OutboundTag: "home", Priority: 1},
		{ID: 3, StatsKey: "c12", OutboundTag: "rule-7", Priority: 2},
	}
	cfg.Outbounds = []contracts.Outbound{
		{ID: 9, Tag: "home", Protocol: "socks", Address: "203.0.113.10", Port: 1080, Username: "alice", Password: "s3cret"},
		{ID: 1<<40 + 7, RuleID: 7, Tag: "rule-7", Protocol: "socks", Address: "203.0.113.10", Port: 1080, Username: "alice", Password: "s3cret"},
	}
	spec := contracts.ExitShaperSpec{ListenPort: 31080, UpstreamAddr: "203.0.113.10", UpstreamPort: 1080, MaxConcurrency: 10, QueueMS: 1500, IdleEvictSec: 120, MaxTotalConns: 512}
	home, rule := spec, spec
	home.OutboundTag, rule.OutboundTag = "home", "rule-7"
	cfg.ExitShapers = []contracts.ExitShaperSpec{home, rule}
	return cfg
}

func singboxOutbound(t *testing.T, doc map[string]any, tag string) map[string]any {
	t.Helper()
	ids := map[string]string{"home": "singbox-out-9", "rule-7": "singbox-out-1099511627783"}
	if id, ok := ids[tag]; ok {
		tag = id
	}
	for _, raw := range doc["outbounds"].([]any) {
		o := raw.(map[string]any)
		if o["tag"] == tag {
			return o
		}
	}
	t.Fatalf("outbound %q missing", tag)
	return nil
}

// G11-1：声明了准入计划的 socks 出站改连 127.0.0.1:<ListenPort>，认证与 UoT 原样保留。
func TestShaperRewritesSocksOutboundToLoopback(t *testing.T) {
	out, err := Build(shaperConfig(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := decode(t, out.Singbox)
	for _, tag := range []string{"home", "rule-7"} {
		o := singboxOutbound(t, doc, tag)
		if o["type"] != "socks" || o["server"] != "127.0.0.1" || o["server_port"] != float64(31080) {
			t.Fatalf("%s not rewritten to loopback shaper: %v", tag, o)
		}
		if o["username"] != "alice" || o["password"] != "s3cret" {
			t.Fatalf("%s lost SOCKS5 credentials: %v", tag, o)
		}
	}
	// 除 server / server_port 外，出站与未改写时逐字段一致。
	plain := shaperConfig(t)
	plain.ExitShapers = nil
	ref, err := Build(plain, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := singboxOutbound(t, decode(t, ref.Singbox), "home")
	got := singboxOutbound(t, doc, "home")
	delete(want, "server")
	delete(want, "server_port")
	delete(got, "server")
	delete(got, "server_port")
	if !sameJSON(want, got) {
		t.Fatalf("shaper rewrite changed more than server/port:\nwant %v\ngot  %v", want, got)
	}
	if strings.Contains(string(out.Singbox), "203.0.113.10") {
		t.Fatalf("shaped upstream address still present in sing-box config:\n%s", out.Singbox)
	}
}

func TestShaperLeavesUnshapedConfigUntouched(t *testing.T) {
	cfg := shaperConfig(t)
	cfg.ExitShapers = nil
	out, err := Build(cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	o := singboxOutbound(t, decode(t, out.Singbox), "home")
	if o["server"] != "203.0.113.10" || o["server_port"] != float64(1080) {
		t.Fatalf("unshaped outbound changed: %v", o)
	}
}

// G11-2：enforce 拒绝端口冲突、非回环与绕过行为。
func TestShaperRejectsPortConflicts(t *testing.T) {
	for name, edit := range map[string]func(*contracts.GateConfig){
		"inbound": func(c *contracts.GateConfig) { c.Inbounds[0].Port = 31080 },
		"stats":   func(c *contracts.GateConfig) { c.Ports.SingboxStats = 31080 },
		"observer": func(c *contracts.GateConfig) {
			c.Observers = map[string]contracts.ConnectionObserver{"sing-box": {Port: 31080, Secret: strings.Repeat("a", 32)}}
		},
		"out of range": func(c *contracts.GateConfig) { c.ExitShapers[0].ListenPort, c.ExitShapers[1].ListenPort = 70000, 70000 },
		"split params": func(c *contracts.GateConfig) { c.ExitShapers[1].MaxConcurrency = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := shaperConfig(t)
			edit(&cfg)
			if _, err := Build(cfg, Options{}); err == nil {
				t.Fatal("expected shaper port conflict to be rejected")
			}
		})
	}
}

func TestShaperRejectsMismatchedOrMissingOutbound(t *testing.T) {
	for name, edit := range map[string]func(*contracts.GateConfig){
		"wrong upstream": func(c *contracts.GateConfig) { c.ExitShapers[0].UpstreamAddr = "198.51.100.1" },
		"missing tag":    func(c *contracts.GateConfig) { c.ExitShapers[0].OutboundTag = "ghost" },
		"not socks":      func(c *contracts.GateConfig) { c.Outbounds[0].Protocol = "http" },
		"queue too long": func(c *contracts.GateConfig) { c.ExitShapers[0].QueueMS, c.ExitShapers[1].QueueMS = 5000, 5000 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := shaperConfig(t)
			edit(&cfg)
			if _, err := Build(cfg, Options{}); err == nil {
				t.Fatal("expected invalid shaper plan to be rejected")
			}
		})
	}
}

func TestEnforceExitShapersRejectsNonLoopbackAndBypass(t *testing.T) {
	specs := map[string]int{"home": 31080}
	ups := map[string]bool{endpointKey("203.0.113.10", 1080) + "|alice": true}
	cases := map[string]string{
		"non loopback": `{"outbounds":[{"tag":"home","type":"socks","server":"203.0.113.10","server_port":1080,"username":"alice"}]}`,
		"wrong port":   `{"outbounds":[{"tag":"home","type":"socks","server":"127.0.0.1","server_port":31081,"username":"alice"}]}`,
		"bypass copy":  `{"outbounds":[{"tag":"home","type":"socks","server":"127.0.0.1","server_port":31080,"username":"alice"},{"tag":"weir-bridge-1-target","type":"socks","server":"203.0.113.10","server_port":1080,"username":"alice"}]}`,
	}
	for name, body := range cases {
		if err := enforceExitShapers("sing-box", []byte(body), specs, ups); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
	ok := `{"outbounds":[{"tag":"home","type":"socks","server":"127.0.0.1","server_port":31080,"username":"alice"},{"tag":"other","type":"socks","server":"203.0.113.10","server_port":1080,"username":"bob"}]}`
	if err := enforceExitShapers("sing-box", []byte(ok), specs, ups); err != nil {
		t.Fatalf("unrelated account on the same upstream must stay allowed: %v", err)
	}
	xray := `{"outbounds":[{"tag":"home","protocol":"socks","settings":{"address":"203.0.113.10","port":1080,"user":"alice"}}]}`
	if err := enforceExitShapers("xray", []byte(xray), specs, ups); err == nil {
		t.Fatal("xray outbound dialing the shaped upstream directly must be rejected")
	}
}

// Xray 引用同一出口时也必须经准入器，不能绕过。
func TestShaperRewritesXrayOutbound(t *testing.T) {
	cfg := shaperConfig(t)
	cfg.Inbounds = []contracts.Inbound{{
		ID: 1, Tag: "hk-ss", Kernel: "xray", Protocol: "vless", Port: 24443, Network: "tcp", Security: "reality",
		Settings: map[string]any{"reality_dest": "www.microsoft.com:443", "reality_server_names": "www.microsoft.com", "reality_private_key": "kKB1Vv7m0wN3hOq1oQv0b9nN5mF3V6Q2l1c8pZ0yGXE", "reality_short_id": "a1b2c3d4"},
	}}
	cfg.Credentials = []contracts.Credential{{ID: 11, InboundID: 1, StatsKey: "c11", UserKey: "u1", UUID: "11111111-1111-4111-8111-111111111111"}}
	cfg.Routes = cfg.Routes[:1]
	for i := range cfg.Outbounds {
		cfg.Outbounds[i].Settings = nil
	}
	out, err := Build(cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out.Xray), "203.0.113.10") || !strings.Contains(string(out.Xray), "31080") {
		t.Fatalf("xray outbound not routed through the shaper:\n%s", out.Xray)
	}
}

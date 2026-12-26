package kernelconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestXray2612UsesFlatOutboundSettings(t *testing.T) {
	dir := filepath.Join("..", "kernels", "drivers")
	src := func(n string) (string, bool) {
		b, err := os.ReadFile(filepath.Join(dir, n+".yaml"))
		return string(b), err == nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read drivers dir: %v", err)
	}
	var best Driver
	var bestFull string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".yaml")
		text, ok := src(name)
		if !ok {
			continue
		}
		drv, full, err := Resolve(text, src)
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		if drv.Kernel != "xray" || !drv.Covers("26.12.22") {
			continue
		}
		if best.Name == "" {
			best, bestFull = drv, full
		} else if cmp, err := CompareVersionsStrict(drv.MinVersion, best.MinVersion); err != nil {
			t.Fatalf("compare %s and %s: %v", drv.MinVersion, best.MinVersion, err)
		} else if cmp > 0 {
			best, bestFull = drv, full
		}
	}
	if best.Name == "" {
		t.Fatal("no xray driver covers 26.12.22")
	}

	cfg := contracts.GateConfig{
		Drivers: map[string]string{"xray": bestFull},
		Ports:   contracts.PortPlan{XrayStats: 21001},
		Inbounds: []contracts.Inbound{
			{ID: 1, Tag: "vless-in", Kernel: "xray", Protocol: "vless", Port: 24001, Network: "tcp", Security: "reality"},
		},
		Credentials: []contracts.Credential{
			{ID: 11, InboundID: 1, StatsKey: "c11", UserKey: "u11", UUID: "11111111-1111-4111-8111-111111111111"},
		},
		Outbounds: []contracts.Outbound{
			{ID: 1, Tag: "socks-out", Protocol: "socks", Address: "203.0.113.1", Port: 1080, Username: "u", Password: "p"},
			{ID: 2, Tag: "http-out", Protocol: "http", Address: "203.0.113.2", Port: 8080, Username: "u", Password: "p"},
			{ID: 3, Tag: "https-out", Protocol: "https", Address: "203.0.113.3", Port: 443, Username: "u"},
			{ID: 4, Tag: "vmess-out", Protocol: "vmess", Address: "198.51.100.1", Port: 443, Username: "33333333-3333-4333-8333-333333333333", Settings: map[string]any{"method": "aes-128-gcm"}},
			{ID: 5, Tag: "vless-out", Protocol: "vless", Address: "198.51.100.2", Port: 443, Username: "44444444-4444-4444-8444-444444444444", Settings: map[string]any{"flow": "xtls-rprx-vision"}},
			{ID: 6, Tag: "trojan-out", Protocol: "trojan", Address: "198.51.100.3", Port: 443, Password: "tp"},
			{ID: 7, Tag: "ss-out", Protocol: "shadowsocks", Address: "198.51.100.4", Port: 8388, Username: "aes-128-gcm", Password: "sp"},
		},
	}
	built, err := Build(cfg, Options{CertDir: t.TempDir()})
	if err != nil {
		t.Fatalf("driver %s Build failed: %v", best.Name, err)
	}
	doc := decode(t, built.Xray)
	outbounds := doc["outbounds"].([]any)
	byProto := map[string]map[string]any{}
	for _, raw := range outbounds {
		ob := raw.(map[string]any)
		proto := ob["protocol"].(string)
		if proto == "freedom" {
			continue
		}
		if _, exists := byProto[proto]; !exists {
			byProto[proto] = ob
		}
		settings, _ := ob["settings"].(map[string]any)
		if _, hasVnext := settings["vnext"]; hasVnext {
			t.Errorf("driver %s outbound %s (%s) still uses removed settings.vnext", best.Name, ob["tag"], proto)
		}
		if _, hasServers := settings["servers"]; hasServers {
			t.Errorf("driver %s outbound %s (%s) still uses removed settings.servers", best.Name, ob["tag"], proto)
		}
	}

	vless := byProto["vless"]["settings"].(map[string]any)
	if vless["address"] != "198.51.100.2" || vless["port"] != float64(443) || vless["id"] != "44444444-4444-4444-8444-444444444444" || vless["encryption"] != "none" || vless["flow"] != "xtls-rprx-vision" {
		t.Errorf("driver %s vless flat settings mismatch: %#v", best.Name, vless)
	}
	vmess := byProto["vmess"]["settings"].(map[string]any)
	if vmess["address"] != "198.51.100.1" || vmess["port"] != float64(443) || vmess["id"] != "33333333-3333-4333-8333-333333333333" || vmess["security"] != "aes-128-gcm" {
		t.Errorf("driver %s vmess flat settings mismatch: %#v", best.Name, vmess)
	}
	trojan := byProto["trojan"]["settings"].(map[string]any)
	if trojan["address"] != "198.51.100.3" || trojan["port"] != float64(443) || trojan["password"] != "tp" {
		t.Errorf("driver %s trojan flat settings mismatch: %#v", best.Name, trojan)
	}
	ss := byProto["shadowsocks"]["settings"].(map[string]any)
	if ss["address"] != "198.51.100.4" || ss["port"] != float64(8388) || ss["method"] != "aes-128-gcm" || ss["password"] != "sp" {
		t.Errorf("driver %s shadowsocks flat settings mismatch: %#v", best.Name, ss)
	}
	socks := byProto["socks"]["settings"].(map[string]any)
	if socks["address"] != "203.0.113.1" || socks["port"] != float64(1080) || socks["user"] != "u" || socks["pass"] != "p" {
		t.Errorf("driver %s socks flat settings mismatch: %#v", best.Name, socks)
	}
	httpOut := byProto["http"]["settings"].(map[string]any)
	if httpOut["address"] != "203.0.113.2" || httpOut["port"] != float64(8080) || httpOut["user"] != "u" || httpOut["pass"] != "p" {
		t.Errorf("driver %s http flat settings mismatch: %#v", best.Name, httpOut)
	}
}

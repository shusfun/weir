package subrender

import (
	"slices"
	"testing"
)

func TestParseBandwidthMbps(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"100", 100, true},
		{"100mbps", 100, true},
		{" 50 Mbps ", 50, true},
		{"200m", 200, true},
		{"1gbps", 1000, true},
		{"1.5G", 1500, true},
		{"2000kbps", 2, true},
		{"", 0, false},
		{"0", 0, false},
		{"-10", 0, false},
		{"100bps", 0, false},
		{"abc", 0, false},
		{"100kbps", 0, false},
	}
	for _, tc := range cases {
		got, ok := ParseBandwidthMbps(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseBandwidthMbps(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestDNSBuilders(t *testing.T) {
	srv := SingboxDNSServerMap(SingboxDNSServerSpec{Tag: "dns-cn-backup", Type: "udp", Server: "119.29.29.29"})
	if srv["server_port"] != 53 || srv["type"] != "udp" || srv["tag"] != "dns-cn-backup" {
		t.Fatalf("unexpected udp dns server: %+v", srv)
	}
	if _, hasDetour := srv["detour"]; hasDetour {
		t.Fatalf("domestic dns server must not set detour: %+v", srv)
	}
	doh := SingboxDNSServerMap(SingboxDNSServerSpec{Tag: "dns-cn", Type: "https", Server: "223.5.5.5"})
	if doh["server_port"] != 443 || doh["path"] != "/dns-query" {
		t.Fatalf("unexpected https dns server: %+v", doh)
	}
	dot := SingboxDNSServerMap(SingboxDNSServerSpec{Tag: "dns-tls", Type: "tls", Server: "1.1.1.1", Detour: "proxy"})
	if dot["server_port"] != 853 || dot["detour"] != "proxy" {
		t.Fatalf("unexpected tls dns server: %+v", dot)
	}
	tlsMap, _ := dot["tls"].(map[string]any)
	if tlsMap["enabled"] != true || tlsMap["server_name"] != "1.1.1.1" {
		t.Fatalf("unexpected dot tls: %+v", tlsMap)
	}
	dns := BuildSingboxDNSMap([]map[string]any{doh, srv}, nil, "dns-cn")
	if dns["strategy"] != DefaultSingboxDNSStrategy || dns["final"] != "dns-cn" {
		t.Fatalf("unexpected dns map: %+v", dns)
	}
	if _, hasRules := dns["rules"]; hasRules {
		t.Fatalf("empty rules should be omitted: %+v", dns)
	}
	// Returned slices must be defensive copies.
	d := DomesticPlainDNS()
	d[0] = "mutated"
	if DomesticPlainDNS()[0] != "223.5.5.5" {
		t.Fatal("DomesticPlainDNS returned shared slice")
	}
}

func TestNodeAndRuleSetBuilders(t *testing.T) {
	if SupportsTLSFingerprint("hysteria2") || SupportsTLSFingerprint("tuic") || !SupportsTLSFingerprint("vless") {
		t.Fatal("SupportsTLSFingerprint mismatch")
	}
	if DefaultFingerprint("hysteria2", "") != "" || DefaultFingerprint("vless", "") != "chrome" || DefaultFingerprint("vless", "firefox") != "firefox" {
		t.Fatal("DefaultFingerprint mismatch")
	}
	if SingboxGroupType("fallback") != "urltest" || SingboxGroupType("url-test") != "urltest" || SingboxGroupType("select") != "selector" {
		t.Fatal("SingboxGroupType mismatch")
	}
	tls := BuildSingboxTLS(SingboxTLSConfig{
		ServerName: "www.apple.com",
		Reality:    &SingboxRealityConfig{PublicKey: "pk", ShortID: "01"},
	})
	utls, _ := tls["utls"].(map[string]any)
	if utls["enabled"] != true || utls["fingerprint"] != "chrome" {
		t.Fatalf("REALITY must enable uTLS default chrome: %+v", tls)
	}
	var got map[string]any = map[string]any{}
	ApplyHysteria2SingboxOptions(func(k string, v any) { got[k] = v }, "salamander", "obfspw", "100 mbps", "500")
	if got["up_mbps"] != 100 || got["down_mbps"] != 500 {
		t.Fatalf("hy2 bandwidth mismatch: %+v", got)
	}
	obfs, _ := got["obfs"].(map[string]any)
	if obfs["type"] != "salamander" || obfs["password"] != "obfspw" {
		t.Fatalf("hy2 obfs mismatch: %+v", got)
	}
	remote := BuildSingboxRemoteRuleSet(CNDomainsRuleSetTag, "https://example.com/rs.json")
	if remote["http_client"] != RuleSetHTTPClientTag || remote["format"] != "source" || remote["download_detour"] != nil {
		t.Fatalf("unexpected remote rule_set: %+v", remote)
	}
	inline := BuildSingboxInlineRuleSet(GeoIPCNRuleSetTag, []string{"192.0.2.0/24"})
	if inline["type"] != "inline" || inline["tag"] != GeoIPCNRuleSetTag {
		t.Fatalf("unexpected inline rule_set: %+v", inline)
	}
	if !IsGeoIPCN(" CN ") || IsGeoIPCN("US") {
		t.Fatal("IsGeoIPCN mismatch")
	}
	rp := BuildClashHTTPRuleProvider("domain", "text", "https://example.com/cn.txt", "./ruleset/cn.txt", "DIRECT")
	if rp["interval"] != RuleSetUpdateIntervalSec || rp["proxy"] != "DIRECT" || rp["format"] != "text" {
		t.Fatalf("unexpected clash rule provider: %+v", rp)
	}
	ep := BuildSingboxWireGuardEndpoint(SingboxWireGuardEndpointSpec{
		Tag: "wg", Server: "wg.example", Port: 51820, Address: []string{"10.0.0.2/32"}, PrivateKey: "priv", PublicKey: "pub",
	})
	peers, _ := ep["peers"].([]any)
	peer := peers[0].(map[string]any)
	if !slices.Equal(peer["allowed_ips"].([]string), DefaultWireGuardAllowedIPs()) {
		t.Fatalf("unexpected wg allowed_ips: %+v", peer["allowed_ips"])
	}
}

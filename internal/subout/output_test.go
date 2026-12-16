package subout

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestSubscriptionXHTTPAndGRPCSettings(t *testing.T) {
	const base = "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.8:443"
	xh := base + "?type=xhttp&security=tls&sni=cdn.example.test&xhttp-host=cdn.example.test&path=%2Fweir&mode=stream-one"
	p, err := ClashProxy(xh)
	if err != nil {
		t.Fatal(err)
	}
	opt, ok := p["xhttp-opts"].(map[string]any)
	if !ok || p["network"] != "xhttp" || p["tls"] != true || opt["host"] != "cdn.example.test" || opt["path"] != "/weir" || opt["mode"] != "stream-one" {
		t.Fatalf("XHTTP options: %v", p)
	}
	if _, err := singboxOutput([]string{xh}); err == nil {
		t.Fatal("sing-box should reject an unsupported XHTTP transport")
	}
	grpc := base + "?type=grpc&security=tls&sni=cdn.example.test&authority=cdn.example.test&serviceName=weir"
	p, err = ClashProxy(grpc)
	if err != nil {
		t.Fatal(err)
	}
	opt, ok = p["grpc-opts"].(map[string]any)
	if !ok || opt["grpc-service-name"] != "weir" || p["servername"] != "cdn.example.test" {
		t.Fatalf("gRPC options: %v", p)
	}
	b, err := singboxOutput([]string{grpc})
	if err != nil || !strings.Contains(string(b), "service_name") || !strings.Contains(string(b), "cdn.example.test") {
		t.Fatalf("sing-box gRPC: %s %v", b, err)
	}
	ws := base + "?type=ws&security=tls&sni=cdn.example.test"
	p, err = ClashProxy(ws)
	if err != nil || p["ws-opts"].(map[string]any)["headers"] != nil {
		t.Fatal("empty WS Host was emitted")
	}
}

func TestHTTPUpgradeCapabilityMatrixAndRendering(t *testing.T) {
	const hu = "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.8:443?type=httpupgrade&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fw%2F1%2Fc001%2Ftag1#hu-edge"
	p, err := ClashProxy(hu)
	if err != nil {
		t.Fatalf("ClashProxy httpupgrade: %v", err)
	}
	wsOpts, ok := p["ws-opts"].(map[string]any)
	headers, _ := wsOpts["headers"].(map[string]any)
	if !ok || p["network"] != "ws" || wsOpts["v2ray-http-upgrade"] != true || wsOpts["path"] != "/w/1/c001/tag1" || headers["Host"] != "cdn.example.test" {
		t.Fatalf("unexpected clash httpupgrade proxy: %+v", p)
	}

	sb, _, err := Render([]string{hu}, "singbox")
	if err != nil {
		t.Fatalf("singbox httpupgrade: %v", err)
	}
	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sb, &sbDoc); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, ob := range sbDoc.Outbounds {
		if ob["type"] == "vless" {
			found = true
			tr, _ := ob["transport"].(map[string]any)
			if tr["type"] != "httpupgrade" || tr["path"] != "/w/1/c001/tag1" || tr["host"] != "cdn.example.test" {
				t.Fatalf("unexpected singbox httpupgrade transport: %+v", tr)
			}
		}
	}
	if !found {
		t.Fatal("missing singbox vless outbound")
	}

	for _, unsupported := range []string{"surge", "loon", "quanx", "egern"} {
		if _, _, err := Render([]string{hu}, unsupported); err == nil {
			t.Fatalf("expected %s to reject httpupgrade", unsupported)
		}
	}
	if _, _, err := Render([]string{"vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.8:443?type=httpupgrade&security=reality&pbk=abc&sni=example.com"}, "clash"); err == nil {
		t.Fatal("httpupgrade + reality must be rejected")
	}
}

func TestShadowItemsMihomoHiddenGroupAndNonMihomoIgnored(t *testing.T) {
	mainItem := Item{
		Link:   "trojan://synthetic@104.16.0.8:443?type=ws&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fw%2F1%2Fa1%2Ft1#HK-Main",
		Ref:    "node:1:edge:a1",
		Direct: true,
		Auto:   true,
	}
	shadowItem := Item{
		Link:   "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.9:443?type=httpupgrade&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fw%2F1%2Fs1%2Ft1#HK-Shadow",
		Ref:    "node:1:edge:s1",
		Direct: true,
		Auto:   false,
	}
	plan := &Plan{ShadowItems: []Item{shadowItem}}

	for _, withProviders := range []bool{false, true} {
		for _, target := range []string{"clash", "mihomo"} {
			p := &Plan{ShadowItems: []Item{shadowItem}}
			if withProviders {
				p.Providers = func(key string) string { return "https://example.test/sub/tok/provider/" + key }
			}
			body, _, _, err := RenderPlanDetailed([]Item{mainItem}, target, p)
			if err != nil {
				t.Fatalf("%s (providers=%v) failed: %v", target, withProviders, err)
			}
			var doc struct {
				Proxies     []map[string]any `yaml:"proxies"`
				ProxyGroups []map[string]any `yaml:"proxy-groups"`
				Rules       []string         `yaml:"rules"`
			}
			if err := yaml.Unmarshal(body, &doc); err != nil {
				t.Fatal(err)
			}
			wantProxies := 2
			if withProviders {
				wantProxies = 1
			}
			if len(doc.Proxies) != wantProxies {
				t.Fatalf("%s (providers=%v) expected %d proxies, got %d", target, withProviders, wantProxies, len(doc.Proxies))
			}
			var shadowGroup map[string]any
			for _, g := range doc.ProxyGroups {
				name, _ := g["name"].(string)
				if name == ShadowGroupName {
					shadowGroup = g
					continue
				}
				if rawList, ok := g["proxies"].([]any); ok {
					for _, rawMember := range rawList {
						if rawMember == ShadowGroupName || rawMember == "HK-Shadow" {
							t.Fatalf("%s group %q leaked reference to shadow %q", target, name, rawMember)
						}
					}
				}
			}
			if shadowGroup == nil {
				t.Fatalf("%s missing hidden shadow url-test group", target)
			}
			if shadowGroup["type"] != "url-test" || shadowGroup["hidden"] != true || shadowGroup["lazy"] != false {
				t.Fatalf("%s shadow group flags mismatch: %+v", target, shadowGroup)
			}
			if len(shadowGroup["proxies"].([]any)) != 1 || shadowGroup["proxies"].([]any)[0] != "HK-Shadow" {
				t.Fatalf("%s shadow group members = %v", target, shadowGroup["proxies"])
			}
			for _, r := range doc.Rules {
				if strings.Contains(r, ShadowGroupName) || strings.Contains(r, "HK-Shadow") {
					t.Fatalf("%s rule referenced shadow: %s", target, r)
				}
			}
		}
	}

	// Non-Mihomo targets must completely ignore ShadowItems.
	for _, target := range []string{"singbox", "surge", "loon", "quanx", "egern", "base64"} {
		body, _, _, err := RenderPlanDetailed([]Item{mainItem}, target, plan)
		if err != nil {
			t.Fatalf("%s failed: %v", target, err)
		}
		text := string(body)
		if target == "base64" {
			raw, decErr := base64.StdEncoding.DecodeString(text)
			if decErr != nil {
				t.Fatal(decErr)
			}
			text = string(raw)
		}
		if strings.Contains(text, "HK-Shadow") || strings.Contains(text, "104.16.0.9") || strings.Contains(text, ShadowGroupName) {
			t.Fatalf("%s leaked shadow candidate: %s", target, text)
		}
	}
}

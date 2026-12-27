package subout

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/subrender"
	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
)

func TestSubscriptionXHTTPAndGRPCSettings(t *testing.T) {
	const base = "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.8:443"
	xh := base + "?type=xhttp&security=tls&sni=cdn.example.test&xhttp-host=cdn.example.test&path=%2Fweir&mode=stream-one&xPaddingBytes=100-1000&xPaddingObfsMode=true&xPaddingKey=pad_k&xPaddingHeader=Referer&xPaddingPlacement=queryInHeader"
	p, err := ClashProxy(xh)
	if err != nil {
		t.Fatal(err)
	}
	opt, ok := p["xhttp-opts"].(map[string]any)
	xhHeaders, _ := opt["headers"].(map[string]any)
	if !ok || p["network"] != "xhttp" || p["tls"] != true || p["client-fingerprint"] != "chrome" ||
		opt["host"] != "cdn.example.test" || opt["path"] != "/weir" || opt["mode"] != "stream-one" ||
		xhHeaders["User-Agent"] != subrender.DefaultBrowserUserAgent ||
		opt["x-padding-bytes"] != "100-1000" || opt["x-padding-obfs-mode"] != true ||
		opt["x-padding-key"] != "pad_k" || opt["x-padding-header"] != "Referer" || opt["x-padding-placement"] != "queryInHeader" {
		t.Fatalf("XHTTP options: %+v", p)
	}
	if _, err := singboxOutput([]string{xh}); err == nil {
		t.Fatal("sing-box should reject an unsupported XHTTP transport")
	}

	customXH := base + "?type=xhttp&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fweir&mode=auto&fp=firefox&User-Agent=CustomBrowser%2F2.0"
	p, err = ClashProxy(customXH)
	if err != nil {
		t.Fatal(err)
	}
	opt, _ = p["xhttp-opts"].(map[string]any)
	xhHeaders, _ = opt["headers"].(map[string]any)
	if p["client-fingerprint"] != "firefox" || xhHeaders["User-Agent"] != "CustomBrowser/2.0" {
		t.Fatalf("custom fp/UA lost on XHTTP: %+v", p)
	}

	grpc := base + "?type=grpc&security=tls&sni=cdn.example.test&authority=cdn.example.test&serviceName=weir"
	p, err = ClashProxy(grpc)
	if err != nil {
		t.Fatal(err)
	}
	opt, ok = p["grpc-opts"].(map[string]any)
	if !ok || opt["grpc-service-name"] != "weir" || p["servername"] != "cdn.example.test" || p["client-fingerprint"] != "chrome" {
		t.Fatalf("gRPC options: %v", p)
	}
	b, err := singboxOutput([]string{grpc})
	if err != nil || !strings.Contains(string(b), "service_name") || !strings.Contains(string(b), "cdn.example.test") || !strings.Contains(string(b), `"fingerprint": "chrome"`) {
		t.Fatalf("sing-box gRPC: %s %v", b, err)
	}

	ws := base + "?type=ws&security=tls&sni=cdn.example.test"
	p, err = ClashProxy(ws)
	if err != nil {
		t.Fatal(err)
	}
	wsHeaders, _ := p["ws-opts"].(map[string]any)["headers"].(map[string]any)
	if _, hasHost := wsHeaders["Host"]; hasHost {
		t.Fatal("empty WS Host was emitted")
	}
	if wsHeaders["User-Agent"] != subrender.DefaultBrowserUserAgent || p["client-fingerprint"] != "chrome" {
		t.Fatalf("WS default UA or fp missing: %+v", p)
	}

	sbWS, err := singboxOutput([]string{ws + "&User-Agent=Mozilla%2F5.0"})
	if err != nil {
		t.Fatalf("sing-box WS failed: %v", err)
	}
	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbWS, &sbDoc); err != nil {
		t.Fatal(err)
	}
	for _, ob := range sbDoc.Outbounds {
		if ob["type"] == "vless" {
			tr, _ := ob["transport"].(map[string]any)
			hdrs, _ := tr["headers"].(map[string]any)
			tlsCfg, _ := ob["tls"].(map[string]any)
			utlsCfg, _ := tlsCfg["utls"].(map[string]any)
			if hdrs["User-Agent"] != "Mozilla/5.0" || utlsCfg["fingerprint"] != "chrome" {
				t.Fatalf("singbox WS UA or uTLS missing: %+v", ob)
			}
		}
	}

	// Non-TLS-uTLS protocols (e.g. hysteria2) must not receive injected client-fingerprint / utls.
	hy2 := "hysteria2://secret@198.51.100.1:443?sni=hy2.example.test#hy2"
	hy2Proxy, err := ClashProxy(hy2)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := hy2Proxy["client-fingerprint"]; exists {
		t.Fatalf("hysteria2 must not emit client-fingerprint: %+v", hy2Proxy)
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
	if !ok || p["network"] != "ws" || wsOpts["v2ray-http-upgrade"] != true || wsOpts["path"] != "/w/1/c001/tag1" || headers["Host"] != "cdn.example.test" || headers["User-Agent"] != subrender.DefaultBrowserUserAgent || p["client-fingerprint"] != "chrome" {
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
			trHeaders, _ := tr["headers"].(map[string]any)
			if tr["type"] != "httpupgrade" || tr["path"] != "/w/1/c001/tag1" || tr["host"] != "cdn.example.test" || trHeaders["User-Agent"] != subrender.DefaultBrowserUserAgent {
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

func TestNoHiddenShadowProbeGroupAndRegularEdgeExploreRendering(t *testing.T) {
	mainItem := Item{
		Link:              "trojan://synthetic@104.16.0.8:443?type=ws&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fs%2F0123456789ab%2Ft1#HK-Main",
		Ref:               "node:1:edge:a1",
		EdgeCandidateCode: "a1",
		Direct:            true,
		Auto:              true,
	}
	exploreItem := Item{
		Link:              "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.9:443?type=httpupgrade&security=tls&sni=cdn.example.test&host=cdn.example.test&path=%2Fs%2Ffedcba987654%2Ft1#HK-Explore",
		Ref:               "node:1:edge:s1",
		EdgeCandidateCode: "s1",
		Direct:            true,
		Auto:              true,
	}

	for _, target := range []string{"clash", "mihomo"} {
		p := &Plan{}
		body, _, _, err := RenderPlanDetailed([]Item{mainItem, exploreItem}, target, p)
		if err != nil {
			t.Fatalf("%s failed: %v", target, err)
		}
		if strings.Contains(string(body), "Weir · 候选探测") {
			t.Fatalf("%s must not emit hidden shadow probe group: %s", target, body)
		}
		var doc struct {
			DNS            map[string]any            `yaml:"dns"`
			Proxies        []map[string]any          `yaml:"proxies"`
			ProxyGroups    []map[string]any          `yaml:"proxy-groups"`
			ProxyProviders map[string]map[string]any `yaml:"proxy-providers"`
		}
		if err := yaml.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Proxies) != 2 || len(doc.ProxyProviders) != 0 {
			t.Fatalf("%s expected 2 inline proxies and no proxy-providers, got proxies=%d providers=%+v", target, len(doc.Proxies), doc.ProxyProviders)
		}
		var autoGroup map[string]any
		for _, g := range doc.ProxyGroups {
			if g["name"] == GroupAuto {
				autoGroup = g
			}
		}
		if autoGroup == nil || autoGroup["interval"] != contracts.DefaultEdgeGroupIntervalSeconds || autoGroup["lazy"] != true {
			t.Fatalf("%s auto group should use 600s + lazy:true, got %+v", target, autoGroup)
		}
	}

	sbBody, _, _, err := RenderPlanDetailed([]Item{mainItem, exploreItem}, "singbox", &Plan{})
	if err != nil {
		t.Fatalf("singbox failed: %v", err)
	}
	if strings.Contains(string(sbBody), "Weir · 候选探测") || !strings.Contains(string(sbBody), `"104.16.0.9"`) || !strings.Contains(string(sbBody), `"interval": "600s"`) {
		t.Fatalf("singbox edge explore output mismatch: %s", sbBody)
	}
}

func TestClashSNIFieldMatrix(t *testing.T) {
	const (
		ip   = "198.51.100.1"
		uuid = "03618a13-809f-4cbe-9a75-521f2e0b32a9"
		sni  = "cert.example.test"
	)
	encodeVMess := func(tls string, sniVal string) string {
		doc := map[string]string{
			"v": "2", "ps": "vmess-node", "add": ip, "port": "443", "id": uuid,
			"aid": "0", "scy": "auto", "net": "tcp", "type": "none", "tls": tls, "sni": sniVal,
		}
		raw, _ := json.Marshal(doc)
		return "vmess://" + base64.StdEncoding.EncodeToString(raw)
	}

	cases := []struct {
		name      string
		link      string
		wantField string // "sni", "servername", or ""
		wantVal   string
	}{
		{name: "hysteria2", link: "hysteria2://secret@" + ip + ":443?sni=" + sni + "#hy2", wantField: "sni", wantVal: sni},
		{name: "tuic", link: "tuic://" + uuid + ":secret@" + ip + ":443?sni=" + sni + "#tuic", wantField: "sni", wantVal: sni},
		{name: "trojan", link: "trojan://secret@" + ip + ":443?sni=" + sni + "#trojan", wantField: "sni", wantVal: sni},
		{name: "anytls", link: "anytls://secret@" + ip + ":443?sni=" + sni + "#anytls", wantField: "sni", wantVal: sni},
		{name: "http-tls", link: "https://user:pass@" + ip + ":443?sni=" + sni + "#https", wantField: "sni", wantVal: sni},
		{name: "socks5-tls", link: "socks5-tls://user:pass@" + ip + ":443?sni=" + sni + "#socks5-tls", wantField: "sni", wantVal: sni},
		{name: "vless-tls", link: "vless://" + uuid + "@" + ip + ":443?security=tls&sni=" + sni + "#vless", wantField: "servername", wantVal: sni},
		{name: "vmess-tls", link: encodeVMess("tls", sni), wantField: "servername", wantVal: sni},
		{name: "vless-no-sni", link: "vless://" + uuid + "@" + ip + ":80?security=none#vless-plain", wantField: ""},
		{name: "vmess-no-sni", link: encodeVMess("", ""), wantField: ""},
		{name: "http-no-sni", link: "http://user:pass@" + ip + ":8080#http-plain", wantField: ""},
		{name: "socks5-no-sni", link: "socks5://user:pass@" + ip + ":1080#socks5-plain", wantField: ""},
	}

	assertProxy := func(t *testing.T, label string, p map[string]any, wantField, wantVal string) {
		t.Helper()
		if p["server"] != ip {
			t.Fatalf("%s server = %v, want %s", label, p["server"], ip)
		}
		_, hasSNI := p["sni"]
		_, hasServername := p["servername"]
		switch wantField {
		case "sni":
			if !hasSNI || p["sni"] != wantVal {
				t.Fatalf("%s sni = %v (present=%v), want %q: %+v", label, p["sni"], hasSNI, wantVal, p)
			}
			if hasServername {
				t.Fatalf("%s must not emit servername: %+v", label, p)
			}
		case "servername":
			if !hasServername || p["servername"] != wantVal {
				t.Fatalf("%s servername = %v (present=%v), want %q: %+v", label, p["servername"], hasServername, wantVal, p)
			}
			if hasSNI {
				t.Fatalf("%s must not emit sni: %+v", label, p)
			}
		case "":
			if hasSNI || hasServername {
				t.Fatalf("%s must not emit empty sni or servername: %+v", label, p)
			}
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ClashProxy(tc.link)
			if err != nil {
				t.Fatalf("ClashProxy: %v", err)
			}
			assertProxy(t, "ClashProxy", p, tc.wantField, tc.wantVal)

			body, _, err := Render([]string{tc.link}, "clash")
			if err != nil {
				t.Fatalf("Render clash: %v", err)
			}
			var doc struct {
				Proxies []map[string]any `yaml:"proxies"`
			}
			if err := yaml.Unmarshal(body, &doc); err != nil {
				t.Fatalf("yaml.Unmarshal: %v", err)
			}
			if len(doc.Proxies) != 1 {
				t.Fatalf("expected 1 rendered proxy, got %d", len(doc.Proxies))
			}
			assertProxy(t, "Render(clash)", doc.Proxies[0], tc.wantField, tc.wantVal)
		})
	}
}

func TestClashDomainNodeEmitsProxyServerNameserver(t *testing.T) {
	items := []Item{
		{Link: "trojan://secret@node.example.test:443?security=tls&sni=node.example.test#DomainNode", Ref: "node:1", Direct: true, Auto: true},
	}
	body, _, err := RenderPlan(items, "clash", &Plan{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		DNS map[string]any `yaml:"dns"`
	}
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.DNS == nil || doc.DNS["enable"] != true {
		t.Fatalf("expected dns enabled for domain server: %s", body)
	}
	psns := toStringSlice(doc.DNS["proxy-server-nameserver"])
	defns := toStringSlice(doc.DNS["default-nameserver"])
	if len(psns) == 0 || psns[0] != "223.5.5.5" || len(defns) == 0 || defns[0] != "223.5.5.5" {
		t.Fatalf("unexpected dns nameservers: %+v", doc.DNS)
	}
	// IP-only nodes without bypass rules should not emit dns block.
	ipBody, _, err := RenderPlan([]Item{{Link: "trojan://secret@203.0.113.1:443?security=tls&sni=node.example.test#IPNode", Ref: "node:2", Direct: true, Auto: true}}, "clash", &Plan{})
	if err != nil {
		t.Fatal(err)
	}
	var ipDoc struct {
		DNS map[string]any `yaml:"dns"`
	}
	if err := yaml.Unmarshal(ipBody, &ipDoc); err != nil {
		t.Fatal(err)
	}
	if ipDoc.DNS != nil {
		t.Fatalf("did not expect dns block for IP-only nodes without bypass: %+v", ipDoc.DNS)
	}
}

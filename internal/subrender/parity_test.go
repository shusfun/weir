package subrender_test

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/sub"
	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subrender"
	"gopkg.in/yaml.v3"
)

// TestEngineParity 对同一组典型节点分别走 internal/sub 与 internal/subout 的 Clash 与 sing-box 渲染，
// 断言共享字段与安全 DNS 关键字段一致；对差异表（wave2-sub-diff.md）中「有意保留」或范围外项显式注明原因。
func TestEngineParity(t *testing.T) {
	const (
		uuid = "b831381d-6324-4d53-ad4f-8cda48b30811"
		pbk  = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		sid  = "6ba85179"
	)
	ss2022Key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")) // 16 bytes for 2022-blake3-aes-128-gcm
	ssUserInfo := base64.RawURLEncoding.EncodeToString([]byte("2022-blake3-aes-128-gcm:" + ss2022Key))

	// 注意：subout/subscription 暂不识别 Hysteria2 up/down 参数（范围外，见 wave2-sub-diff.md #26），
	// 因此主对照节点不包含 up/down；另有子用例验证 sub 侧 sing-box 正确输出 up_mbps/down_mbps。
	links := []string{
		"vless://" + uuid + "@vless.example.test:443?security=reality&sni=www.apple.com&fp=chrome&pbk=" + pbk + "&sid=" + sid + "&type=tcp&flow=xtls-rprx-vision#VLESS-REALITY",
		"hysteria2://hy2pass@hy2.example.test:443?sni=hy2.example.test&obfs=salamander&obfs-password=obfspw#HY2-OBFS",
		"tuic://" + uuid + ":tuicpass@tuic.example.test:443?sni=tuic.example.test&alpn=h3&congestion_control=bbr#TUIC-BBR",
		"ss://" + ssUserInfo + "@ss.example.test:8388#SS2022",
		"trojan://trojanpass@trojan.example.test:443?security=tls&sni=trojan.example.test&type=ws&path=%2Fws&host=cdn.example.test#TROJAN-WS",
	}
	nodeList := strings.Join(links, "\n")

	t.Run("clash_nodes", func(t *testing.T) {
		subYAML := sub.GenerateBuiltinClashConfig(nodeList, js.Obj("ruleLevel", "std", "addFlagEmoji", false))
		var subDoc struct {
			DNS     map[string]any   `yaml:"dns"`
			Proxies []map[string]any `yaml:"proxies"`
		}
		if err := yaml.Unmarshal([]byte(subYAML), &subDoc); err != nil {
			t.Fatalf("unmarshal sub clash: %v\n%s", err, subYAML)
		}

		suboutYAML, _, err := subout.Render(links, "clash")
		if err != nil {
			t.Fatalf("subout clash render: %v", err)
		}
		var suboutDoc struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if err := yaml.Unmarshal(suboutYAML, &suboutDoc); err != nil {
			t.Fatalf("unmarshal subout clash: %v\n%s", err, suboutYAML)
		}

		if len(subDoc.Proxies) != len(links) || len(suboutDoc.Proxies) != len(links) {
			t.Fatalf("proxy count mismatch: sub=%d subout=%d want=%d", len(subDoc.Proxies), len(suboutDoc.Proxies), len(links))
		}
		byName := func(ps []map[string]any) map[string]map[string]any {
			m := make(map[string]map[string]any, len(ps))
			for _, p := range ps {
				m[p["name"].(string)] = p
			}
			return m
		}
		sm, om := byName(subDoc.Proxies), byName(suboutDoc.Proxies)

		for _, name := range []string{"VLESS-REALITY", "HY2-OBFS", "TUIC-BBR", "SS2022", "TROJAN-WS"} {
			sp, op := sm[name], om[name]
			if sp == nil || op == nil {
				t.Fatalf("missing proxy %q: sub=%v subout=%v", name, sp != nil, op != nil)
			}
			for _, k := range []string{"type", "server", "port"} {
				if sp[k] != op[k] {
					t.Errorf("[%s] field %q mismatch: sub=%v subout=%v", name, k, sp[k], op[k])
				}
			}
		}

		// VLESS+REALITY+tcp
		if sm["VLESS-REALITY"]["uuid"] != om["VLESS-REALITY"]["uuid"] ||
			sm["VLESS-REALITY"]["flow"] != om["VLESS-REALITY"]["flow"] ||
			sm["VLESS-REALITY"]["client-fingerprint"] != om["VLESS-REALITY"]["client-fingerprint"] ||
			sm["VLESS-REALITY"]["servername"] != om["VLESS-REALITY"]["servername"] {
			t.Errorf("VLESS-REALITY clash mismatch: sub=%+v subout=%+v", sm["VLESS-REALITY"], om["VLESS-REALITY"])
		}
		// 豁免说明：sub 保留上游 JS 双键（同时写 servername 与 sni，见 wave2-sub-diff.md #19），subout 只按 mihomo schema 写单个键。

		// Hysteria2
		for _, k := range []string{"password", "sni", "obfs", "obfs-password"} {
			if sm["HY2-OBFS"][k] != opField(om["HY2-OBFS"], k) {
				t.Errorf("HY2-OBFS clash %q mismatch: sub=%v subout=%v", k, sm["HY2-OBFS"][k], om["HY2-OBFS"][k])
			}
		}

		// TUIC
		for _, k := range []string{"uuid", "password", "sni", "congestion-controller"} {
			if sm["TUIC-BBR"][k] != om["TUIC-BBR"][k] {
				t.Errorf("TUIC-BBR clash %q mismatch: sub=%v subout=%v", k, sm["TUIC-BBR"][k], om["TUIC-BBR"][k])
			}
		}
		if !slices.Equal(toStrs(sm["TUIC-BBR"]["alpn"]), toStrs(om["TUIC-BBR"]["alpn"])) {
			t.Errorf("TUIC-BBR clash alpn mismatch: sub=%v subout=%v", sm["TUIC-BBR"]["alpn"], om["TUIC-BBR"]["alpn"])
		}

		// SS2022
		for _, k := range []string{"cipher", "password"} {
			if sm["SS2022"][k] != om["SS2022"][k] {
				t.Errorf("SS2022 clash %q mismatch: sub=%v subout=%v", k, sm["SS2022"][k], om["SS2022"][k])
			}
		}

		// Trojan+ws+tls
		if sm["TROJAN-WS"]["password"] != om["TROJAN-WS"]["password"] ||
			sm["TROJAN-WS"]["sni"] != om["TROJAN-WS"]["sni"] ||
			sm["TROJAN-WS"]["network"] != om["TROJAN-WS"]["network"] {
			t.Errorf("TROJAN-WS clash mismatch: sub=%+v subout=%+v", sm["TROJAN-WS"], om["TROJAN-WS"])
		}
		// 豁免说明：ws-opts.headers.User-Agent 仅由 subout 自动注入（见 wave2-sub-diff.md #21），此处仅校验 path 与 Host。
		subWS := sm["TROJAN-WS"]["ws-opts"].(map[string]any)
		outWS := om["TROJAN-WS"]["ws-opts"].(map[string]any)
		if subWS["path"] != outWS["path"] || subWS["headers"].(map[string]any)["Host"] != outWS["headers"].(map[string]any)["Host"] {
			t.Errorf("TROJAN-WS clash ws-opts mismatch: sub=%+v subout=%+v", subWS, outWS)
		}
	})

	t.Run("singbox_outbounds", func(t *testing.T) {
		subJSON, subWarnings := sub.GenerateBuiltinSingboxConfig(nodeList, js.Obj("ruleLevel", "std", "addFlagEmoji", false))
		for _, w := range subWarnings {
			if w.Reason != subrender.FallbackWarningReason {
				t.Fatalf("unexpected sub singbox warning: %+v", w)
			}
		}
		var subDoc struct {
			DNS       map[string]any   `json:"dns"`
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(subJSON), &subDoc); err != nil {
			t.Fatalf("unmarshal sub singbox: %v\n%s", err, subJSON)
		}

		suboutJSON, _, err := subout.Render(links, "singbox")
		if err != nil {
			t.Fatalf("subout singbox render: %v", err)
		}
		var suboutDoc struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal(suboutJSON, &suboutDoc); err != nil {
			t.Fatalf("unmarshal subout singbox: %v\n%s", err, suboutJSON)
		}

		byTag := func(obs []map[string]any) map[string]map[string]any {
			m := make(map[string]map[string]any, len(obs))
			for _, ob := range obs {
				if tag, ok := ob["tag"].(string); ok {
					m[tag] = ob
				}
			}
			return m
		}
		sm, om := byTag(subDoc.Outbounds), byTag(suboutDoc.Outbounds)
		for _, tag := range []string{"VLESS-REALITY", "HY2-OBFS", "TUIC-BBR", "SS2022", "TROJAN-WS"} {
			sp, op := sm[tag], om[tag]
			if sp == nil || op == nil {
				t.Fatalf("missing outbound %q: sub=%v subout=%v", tag, sp != nil, op != nil)
			}
			for _, k := range []string{"type", "server", "server_port"} {
				if sp[k] != op[k] {
					t.Errorf("[%s] singbox %q mismatch: sub=%v subout=%v", tag, k, sp[k], op[k])
				}
			}
		}

		// VLESS+REALITY
		sTLS := sm["VLESS-REALITY"]["tls"].(map[string]any)
		oTLS := om["VLESS-REALITY"]["tls"].(map[string]any)
		if sm["VLESS-REALITY"]["uuid"] != om["VLESS-REALITY"]["uuid"] ||
			sm["VLESS-REALITY"]["flow"] != om["VLESS-REALITY"]["flow"] ||
			sTLS["server_name"] != oTLS["server_name"] ||
			sTLS["utls"].(map[string]any)["fingerprint"] != oTLS["utls"].(map[string]any)["fingerprint"] ||
			sTLS["reality"].(map[string]any)["public_key"] != oTLS["reality"].(map[string]any)["public_key"] ||
			sTLS["reality"].(map[string]any)["short_id"] != oTLS["reality"].(map[string]any)["short_id"] {
			t.Errorf("VLESS-REALITY singbox mismatch: sub=%+v subout=%+v", sm["VLESS-REALITY"], om["VLESS-REALITY"])
		}

		// Hysteria2 obfs + password + sni（已对齐，不再丢失 obfs）
		sObfs, _ := sm["HY2-OBFS"]["obfs"].(map[string]any)
		oObfs, _ := om["HY2-OBFS"]["obfs"].(map[string]any)
		if sm["HY2-OBFS"]["password"] != om["HY2-OBFS"]["password"] ||
			sObfs["type"] != oObfs["type"] || sObfs["password"] != oObfs["password"] ||
			sm["HY2-OBFS"]["tls"].(map[string]any)["server_name"] != om["HY2-OBFS"]["tls"].(map[string]any)["server_name"] {
			t.Errorf("HY2-OBFS singbox mismatch: sub=%+v subout=%+v", sm["HY2-OBFS"], om["HY2-OBFS"])
		}

		// TUIC
		for _, k := range []string{"uuid", "password", "congestion_control"} {
			if sm["TUIC-BBR"][k] != om["TUIC-BBR"][k] {
				t.Errorf("TUIC-BBR singbox %q mismatch: sub=%v subout=%v", k, sm["TUIC-BBR"][k], om["TUIC-BBR"][k])
			}
		}
		if !slices.Equal(toStrs(sm["TUIC-BBR"]["tls"].(map[string]any)["alpn"]), toStrs(om["TUIC-BBR"]["tls"].(map[string]any)["alpn"])) {
			t.Errorf("TUIC-BBR singbox alpn mismatch: sub=%+v subout=%+v", sm["TUIC-BBR"]["tls"], om["TUIC-BBR"]["tls"])
		}

		// SS2022
		for _, k := range []string{"method", "password"} {
			if sm["SS2022"][k] != om["SS2022"][k] {
				t.Errorf("SS2022 singbox %q mismatch: sub=%v subout=%v", k, sm["SS2022"][k], om["SS2022"][k])
			}
		}

		// Trojan+ws+tls
		sTr := sm["TROJAN-WS"]["transport"].(map[string]any)
		oTr := om["TROJAN-WS"]["transport"].(map[string]any)
		if sm["TROJAN-WS"]["password"] != om["TROJAN-WS"]["password"] ||
			sm["TROJAN-WS"]["tls"].(map[string]any)["server_name"] != om["TROJAN-WS"]["tls"].(map[string]any)["server_name"] ||
			sTr["type"] != oTr["type"] || sTr["path"] != oTr["path"] ||
			sTr["headers"].(map[string]any)["Host"] != oTr["headers"].(map[string]any)["Host"] {
			t.Errorf("TROJAN-WS singbox mismatch: sub=%+v subout=%+v", sm["TROJAN-WS"], om["TROJAN-WS"])
		}
	})

	t.Run("hysteria2_bandwidth_sub_singbox", func(t *testing.T) {
		hy2 := "hysteria2://hy2pass@hy2.example.test:443?sni=hy2.example.test&obfs=salamander&obfs-password=obfspw&up=100%20Mbps&down=500#HY2-BW"
		out, _ := sub.GenerateBuiltinSingboxConfig(hy2, js.Obj("ruleLevel", "std", "addFlagEmoji", false))
		var doc struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		var found map[string]any
		for _, ob := range doc.Outbounds {
			if ob["tag"] == "HY2-BW" {
				found = ob
			}
		}
		if found == nil {
			t.Fatalf("HY2-BW missing: %s", out)
		}
		if found["up_mbps"] != float64(100) || found["down_mbps"] != float64(500) {
			t.Errorf("expected up_mbps=100 down_mbps=500, got %+v", found)
		}
	})

	t.Run("safe_dns_shared_defaults", func(t *testing.T) {
		// Clash DNS 共享默认字段：ipv6=false、enhanced-mode=fake-ip、domestic plain DNS、fallback-filter.geoip-code=CN。
		// 豁免说明：nameserver/fallback/geosite 策略差异见 wave2-sub-diff.md #8/#9/#11（保留上游 JS 与离线无 geosite 约束）。
		subClash := sub.GenerateBuiltinClashConfig(nodeList, js.Obj("ruleLevel", "std", "addFlagEmoji", false))
		var subClashDoc struct {
			DNS map[string]any `yaml:"dns"`
		}
		if err := yaml.Unmarshal([]byte(subClash), &subClashDoc); err != nil {
			t.Fatal(err)
		}
		plan := &subout.Plan{Rules: []subout.Rule{{ID: "geo-cn", Kind: "geoip", Values: []string{"cn"}, Target: "direct"}}}
		suboutClash, _, err := subout.RenderPlan([]subout.Item{{Link: links[0], Ref: "n1", Auto: true, Direct: true}}, "clash", plan)
		if err != nil {
			t.Fatal(err)
		}
		var suboutClashDoc struct {
			DNS map[string]any `yaml:"dns"`
		}
		if err := yaml.Unmarshal(suboutClash, &suboutClashDoc); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"ipv6", "enhanced-mode", "fake-ip-range", "fake-ip-filter-mode"} {
			if subClashDoc.DNS[k] != suboutClashDoc.DNS[k] {
				t.Errorf("clash dns %q mismatch: sub=%v subout=%v", k, subClashDoc.DNS[k], suboutClashDoc.DNS[k])
			}
		}
		if subClashDoc.DNS["ipv6"] != subrender.DefaultDNSIPv6 {
			t.Errorf("clash dns ipv6 = %v, want %v", subClashDoc.DNS["ipv6"], subrender.DefaultDNSIPv6)
		}
		for _, k := range []string{"default-nameserver", "proxy-server-nameserver", "direct-nameserver"} {
			if !slices.Equal(toStrs(subClashDoc.DNS[k]), subrender.DomesticPlainDNS()) ||
				!slices.Equal(toStrs(suboutClashDoc.DNS[k]), subrender.DomesticPlainDNS()) {
				t.Errorf("clash dns %q mismatch: sub=%v subout=%v want=%v", k, subClashDoc.DNS[k], suboutClashDoc.DNS[k], subrender.DomesticPlainDNS())
			}
		}

		// sing-box DNS 共享字段：strategy=prefer_ipv4、server_port 显式存在、default_domain_resolver 为对象格式。
		// 豁免说明：上游拓扑（海外分流 vs 仅国内）差异见 wave2-sub-diff.md #16（待主控拍板）。
		subSB, _ := sub.GenerateBuiltinSingboxConfig(nodeList, js.Obj("ruleLevel", "std", "addFlagEmoji", false))
		var subSBDoc struct {
			DNS   map[string]any `json:"dns"`
			Route map[string]any `json:"route"`
		}
		if err := json.Unmarshal([]byte(subSB), &subSBDoc); err != nil {
			t.Fatal(err)
		}
		suboutSB, _, err := subout.RenderPlan([]subout.Item{{Link: links[0], Ref: "n1", Auto: true, Direct: true}}, "singbox", plan)
		if err != nil {
			t.Fatal(err)
		}
		var suboutSBDoc struct {
			DNS   map[string]any `json:"dns"`
			Route map[string]any `json:"route"`
		}
		if err := json.Unmarshal(suboutSB, &suboutSBDoc); err != nil {
			t.Fatal(err)
		}
		if subSBDoc.DNS["strategy"] != subrender.DefaultSingboxDNSStrategy || suboutSBDoc.DNS["strategy"] != subrender.DefaultSingboxDNSStrategy {
			t.Errorf("singbox dns strategy mismatch: sub=%v subout=%v want=%v", subSBDoc.DNS["strategy"], suboutSBDoc.DNS["strategy"], subrender.DefaultSingboxDNSStrategy)
		}
		for _, srv := range suboutSBDoc.DNS["servers"].([]any) {
			m := srv.(map[string]any)
			if m["type"] != "local" && m["server_port"] == nil {
				t.Errorf("subout singbox dns server %q missing explicit server_port: %+v", m["tag"], m)
			}
		}
		if _, ok := subSBDoc.Route["default_domain_resolver"].(map[string]any); !ok {
			t.Errorf("sub default_domain_resolver should be object form, got %T: %+v", subSBDoc.Route["default_domain_resolver"], subSBDoc.Route["default_domain_resolver"])
		}
		if _, ok := suboutSBDoc.Route["default_domain_resolver"].(map[string]any); !ok {
			t.Errorf("subout default_domain_resolver should be object form, got %T: %+v", suboutSBDoc.Route["default_domain_resolver"], suboutSBDoc.Route["default_domain_resolver"])
		}
	})
}

func opField(m map[string]any, k string) any { return m[k] }

func toStrs(v any) []string {
	raw, _ := v.([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

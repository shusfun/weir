package sub

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	js "github.com/shusfun/weir/internal/sub/jscompat"
)

func assertNoBlockOutboundOrRejectRef(t *testing.T, name, out string) {
	t.Helper()
	if strings.Contains(out, `"type": "block"`) || strings.Contains(out, `"type":"block"`) {
		t.Errorf("[%s] sing-box output must not contain legacy block outbound", name)
	}
	var doc struct {
		Outbounds []struct {
			Tag       string   `json:"tag"`
			Type      string   `json:"type"`
			Outbounds []string `json:"outbounds"`
			Default   string   `json:"default"`
		} `json:"outbounds"`
		Route struct {
			Final string `json:"final"`
			Rules []struct {
				Outbound string `json:"outbound"`
				Action   string `json:"action"`
			} `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("[%s] invalid JSON: %v", name, err)
	}
	for _, ob := range doc.Outbounds {
		if ob.Type == "block" {
			t.Errorf("[%s] outbound %q has removed type=block", name, ob.Tag)
		}
		for _, m := range ob.Outbounds {
			if strings.EqualFold(m, "REJECT") || strings.EqualFold(m, "REJECT-DROP") {
				t.Errorf("[%s] group %q must not reference removed REJECT member %q", name, ob.Tag, m)
			}
		}
		if strings.EqualFold(ob.Default, "REJECT") || strings.EqualFold(ob.Default, "REJECT-DROP") {
			t.Errorf("[%s] group %q default must not reference removed REJECT %q", name, ob.Tag, ob.Default)
		}
	}
	if strings.EqualFold(doc.Route.Final, "REJECT") {
		t.Errorf("[%s] route.final must not be REJECT (must append {\"action\":\"reject\"} rule and omit route.final)", name)
	}
	for i, r := range doc.Route.Rules {
		if strings.EqualFold(r.Outbound, "REJECT") || strings.EqualFold(r.Outbound, "REJECT-DROP") {
			t.Errorf("[%s] route.rules[%d] must use action=reject instead of outbound=%q", name, i, r.Outbound)
		}
	}
}

func TestSingboxNoLegacyBlockOutbound(t *testing.T) {
	nodes := strings.Join([]string{
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@hk1.example.com:443?encryption=none&security=reality&sni=www.apple.com&fp=chrome&pbk=PUBKEY123&sid=6ba85179&type=tcp&flow=xtls-rprx-vision#HK-01",
		"trojan://pass@jp.example.com:443?sni=jp.example.com#JP-01",
		"ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ=@us.example.com:8388#US-01",
	}, "\n")

	t.Run("builtin", func(t *testing.T) {
		for _, level := range []string{"base", "std", "full", "relay"} {
			out, _ := GenerateBuiltinSingboxConfig(nodes, js.Obj("ruleLevel", level))
			assertNoBlockOutboundOrRejectRef(t, "builtin/"+level, out)
		}
		emptyOut, _ := GenerateBuiltinSingboxConfig("# no nodes\n", js.Obj("ruleLevel", "std"))
		assertNoBlockOutboundOrRejectRef(t, "builtin/empty", emptyOut)
	})

	t.Run("ini_template_and_reject_rules", func(t *testing.T) {
		tpl := `[custom]
ruleset=🎯 全球直连,[]GEOIP,CN
ruleset=🛑 广告拦截,[]DOMAIN-SUFFIX,ads.example.com
ruleset=🐟 漏网之鱼,[]FINAL
custom_proxy_group=🛑 广告拦截` + "`select`[]REJECT`[]DIRECT" + `
custom_proxy_group=🐟 漏网之鱼` + "`select`[]REJECT" + `
custom_proxy_group=🚀 节点选择` + "`select`[]DIRECT`[]REJECT" + `
[Rule]
DOMAIN-SUFFIX,blocked.example.com,REJECT
DOMAIN-KEYWORD,badword,REJECT-DROP
FINAL,REJECT
`
		out, _ := RenderSingboxFromIniTemplate(tpl, js.Obj("nodeList", nodes))
		assertNoBlockOutboundOrRejectRef(t, "ini/reject", out)
		var doc struct {
			Route struct {
				Final string           `json:"final"`
				Rules []map[string]any `json:"rules"`
			} `json:"route"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		hasRejectAction := false
		for _, r := range doc.Route.Rules {
			if r["action"] == "reject" {
				hasRejectAction = true
			}
		}
		if !hasRejectAction {
			t.Errorf("expected at least one route rule with action=reject")
		}
	})

	t.Run("template_model_reject_final", func(t *testing.T) {
		proxies := objs(URLsToClashProxies(strings.Split(nodes, "\n"), js.Obj("addFlagEmoji", false)))
		tpl := "[Proxy Group]\nREJECT-GROUP = select, REJECT, DIRECT\n[Rule]\nDOMAIN-SUFFIX,block.example.com,REJECT\nFINAL,REJECT\n"
		model := ParseIniTemplate(tpl, js.Obj("proxies", proxies))
		out, _ := RenderSingboxFromTemplateModel(model, nil)
		assertNoBlockOutboundOrRejectRef(t, "model/reject-final", out)
		// Also test when first non-DNS group itself is named REJECT.
		rejectFirst := js.Obj(
			"proxies", proxies,
			"groups", js.Arr(js.Obj("name", "REJECT", "type", "select", "members", strs("DIRECT"))),
			"rules", js.Arr(js.Obj("type", "match", "policy", "REJECT")),
		)
		outFirst, _ := RenderSingboxFromTemplateModel(rejectFirst, nil)
		assertNoBlockOutboundOrRejectRef(t, "model/group-named-reject", outFirst)
		var doc struct {
			Route struct {
				Final string           `json:"final"`
				Rules []map[string]any `json:"rules"`
			} `json:"route"`
		}
		if err := json.Unmarshal([]byte(outFirst), &doc); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if doc.Route.Final != "" || len(doc.Route.Rules) == 0 || doc.Route.Rules[len(doc.Route.Rules)-1]["action"] != "reject" {
			t.Errorf("expected empty route.final and trailing action=reject rule, got final=%q rules=%v", doc.Route.Final, doc.Route.Rules)
		}
	})
}

func TestSingboxWriteKernelCheckFixtures(t *testing.T) {
	dir := os.Getenv("WEIR_SINGBOX_CHECK_DIR")
	if dir == "" {
		t.Skip("set WEIR_SINGBOX_CHECK_DIR to export configs for sing-box check -c")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	nodes := strings.Join([]string{
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@hk1.example.com:443?encryption=none&security=reality&sni=www.apple.com&fp=chrome&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=6ba85179&type=tcp&flow=xtls-rprx-vision#HK-01",
		"trojan://pass@jp.example.com:443?sni=jp.example.com#JP-01",
		"ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ=@us.example.com:8388#US-01",
	}, "\n")
	proxies := objs(URLsToClashProxies(strings.Split(nodes, "\n"), js.Obj("addFlagEmoji", false)))
	builtinStd, _ := GenerateBuiltinSingboxConfig(nodes, js.Obj("ruleLevel", "std"))
	iniMinimal, _ := RenderSingboxFromIniTemplate(GetBuiltinTemplate("clash_weir_minimal").Content, js.Obj("nodeList", nodes))
	modelReject, _ := RenderSingboxFromTemplateModel(ParseIniTemplate(
		"[Proxy Group]\nPROXY = select, HK-01, JP-01, DIRECT\nAD = select, REJECT, DIRECT\n[Rule]\nDOMAIN-SUFFIX,ads.example.com,REJECT\nGEOIP,CN,DIRECT\nFINAL,REJECT\n",
		js.Obj("proxies", proxies),
	), nil)
	builtinEmpty, _ := GenerateBuiltinSingboxConfig("# no nodes\n", js.Obj("ruleLevel", "std"))
	builtinWG, _ := GenerateBuiltinSingboxConfig(
		"wireguard://AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=@wg.example.com:51820?publickey=BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB%3D&address=10.0.0.2/32&mtu=1280#WG-01",
		js.Obj("ruleLevel", "std"),
	)
	modelWG, _ := RenderSingboxFromTemplateModel(ParseIniTemplate(
		"[Proxy Group]\nPROXY = select, WG-01, DIRECT\n[Rule]\nGEOIP,CN,DIRECT\nFINAL,PROXY\n",
		js.Obj("proxies", objs(URLsToClashProxies([]string{
			"wireguard://AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=@wg.example.com:51820?publickey=BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB%3D&address=10.0.0.2/32&mtu=1280#WG-01",
		}, js.Obj("addFlagEmoji", false)))),
	), nil)
	configs := map[string]string{
		"builtin-std.json":   builtinStd,
		"ini-minimal.json":   iniMinimal,
		"model-reject.json":  modelReject,
		"builtin-empty.json": builtinEmpty,
		"builtin-wg.json":    builtinWG,
		"model-wg.json":      modelWG,
	}
	for name, body := range configs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// If WEIR_SINGBOX_BIN is provided, run check -c directly.
	if bin := os.Getenv("WEIR_SINGBOX_BIN"); bin != "" {
		for name := range configs {
			cmd := exec.Command(bin, "check", "-c", filepath.Join(dir, name))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("%s check -c failed: %v\n%s", name, err, string(out))
			}
		}
	}
}

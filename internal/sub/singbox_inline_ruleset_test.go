package sub

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	js "github.com/shusfun/weir/internal/sub/jscompat"
)

type sbRuleSetDoc struct {
	Type  string `json:"type"`
	Tag   string `json:"tag"`
	URL   string `json:"url"`
	Rules []struct {
		IPCIDR []string `json:"ip_cidr"`
	} `json:"rules"`
}

type sbConfigDoc struct {
	DNS struct {
		Rules []struct {
			RuleSet any `json:"rule_set"`
		} `json:"rules"`
	} `json:"dns"`
	Route struct {
		RuleSet []sbRuleSetDoc `json:"rule_set"`
		Rules   []struct {
			RuleSet any `json:"rule_set"`
		} `json:"rules"`
	} `json:"route"`
}

func loadExpectedGeoIPCN(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "subout", "data", "geoip-cn.txt"))
	if err != nil {
		t.Fatalf("read geoip-cn.txt: %v", err)
	}
	var out []string
	for rawLine := range strings.SplitSeq(string(raw), "\n") {
		entry := strings.TrimSpace(rawLine)
		if entry != "" && !strings.HasPrefix(entry, "#") {
			out = append(out, entry)
		}
	}
	if len(out) <= 7000 {
		t.Fatalf("unexpected geoip-cn CIDR count: %d", len(out))
	}
	return out
}

func ruleSetTags(raw any) []string {
	switch v := raw.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func assertSingboxInlineConfig(t *testing.T, name, out string, wantGeoIPCN bool, wantCIDRs []string) {
	t.Helper()
	for _, forbidden := range []string{
		"download_detour",
		"raw.githubusercontent.com",
		"cdn.jsdelivr.net",
		"update_interval",
		`"type": "remote"`,
		`"type":"remote"`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("[%s] sing-box output must not contain %q", name, forbidden)
		}
	}
	var doc sbConfigDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("[%s] invalid sing-box JSON: %v", name, err)
	}
	defined := make(map[string]bool, len(doc.Route.RuleSet))
	for _, rs := range doc.Route.RuleSet {
		if defined[rs.Tag] {
			t.Errorf("[%s] duplicate rule_set tag %q", name, rs.Tag)
		}
		defined[rs.Tag] = true
		if rs.Type != "inline" {
			t.Errorf("[%s] rule_set %q type=%q, want inline", name, rs.Tag, rs.Type)
		}
		if rs.URL != "" {
			t.Errorf("[%s] rule_set %q must not have remote url %q", name, rs.Tag, rs.URL)
		}
	}
	if wantGeoIPCN {
		if len(doc.Route.RuleSet) != 1 {
			t.Errorf("[%s] want 1 inline rule_set (geoip-cn), got %d", name, len(doc.Route.RuleSet))
		} else {
			rs := doc.Route.RuleSet[0]
			if rs.Tag != "geoip-cn" || rs.Type != "inline" || len(rs.Rules) != 1 || !slices.Equal(rs.Rules[0].IPCIDR, wantCIDRs) {
				t.Errorf("[%s] geoip-cn inline rule_set mismatch: tag=%q type=%q rules=%d cidrs=%d want=%d",
					name, rs.Tag, rs.Type, len(rs.Rules), func() int {
						if len(rs.Rules) == 0 {
							return 0
						}
						return len(rs.Rules[0].IPCIDR)
					}(), len(wantCIDRs))
			}
		}
	} else if len(doc.Route.RuleSet) != 0 {
		t.Errorf("[%s] want no rule_set when geoip-cn is absent, got %d", name, len(doc.Route.RuleSet))
	}
	for i, r := range doc.Route.Rules {
		for _, tag := range ruleSetTags(r.RuleSet) {
			if !defined[tag] {
				t.Errorf("[%s] route.rules[%d] references undefined rule_set %q", name, i, tag)
			}
		}
	}
	for i, r := range doc.DNS.Rules {
		for _, tag := range ruleSetTags(r.RuleSet) {
			if !defined[tag] {
				t.Errorf("[%s] dns.rules[%d] references undefined rule_set %q", name, i, tag)
			}
		}
	}
}

func TestSingboxInlineRuleSet(t *testing.T) {
	wantCIDRs := loadExpectedGeoIPCN(t)
	nodeList := nodeListFixture()

	t.Run("builtin", func(t *testing.T) {
		for _, target := range []string{"singbox", "sing-box"} {
			for _, level := range []string{"base", "std", "full", "relay", "unknown"} {
				out, _, ok, err := TransformBuiltinSubscription(nodeList, target, js.Obj("ruleLevel", level))
				if err != nil || !ok {
					t.Fatalf("%s/%s failed: ok=%v err=%v", target, level, ok, err)
				}
				assertSingboxInlineConfig(t, target+"/"+level, out, true, wantCIDRs)
			}
		}
		out, _, ok, err := TransformBuiltinSubscription("# 没有节点\n", "singbox", nil)
		if err != nil || !ok {
			t.Fatalf("empty nodes failed: ok=%v err=%v", ok, err)
		}
		assertSingboxInlineConfig(t, "empty-nodes", out, true, wantCIDRs)
	})

	t.Run("ini_templates", func(t *testing.T) {
		for _, id := range BuiltinTemplateIDs {
			out, _ := RenderSingboxFromIniTemplate(GetBuiltinTemplate(id).Content, js.Obj("nodeList", nodeList))
			assertSingboxInlineConfig(t, "tpl/"+id, out, true, wantCIDRs)
		}
		out, _ := RenderSingboxFromIniTemplate(customINIFixture, js.Obj("nodeList", nodeList))
		// customINIFixture 仅含 []GEOSITE,cn 与 GEOIP,US，不含 GEOIP,CN。
		assertSingboxInlineConfig(t, "tpl/custom", out, false, wantCIDRs)
		emptyOut, _ := RenderSingboxFromIniTemplate("", js.Obj("nodeList", nodeList))
		assertSingboxInlineConfig(t, "tpl/empty", emptyOut, false, wantCIDRs)
	})

	t.Run("template_model", func(t *testing.T) {
		proxies := objs(URLsToClashProxies(sampleLinks, nil))
		model := ParseIniTemplate(customINIFixture, js.Obj("proxies", proxies))
		modelOut, _ := RenderSingboxFromTemplateModel(model, nil)
		assertSingboxInlineConfig(t, "model/custom", modelOut, false, wantCIDRs)

		emptyModel := ParseIniTemplate(customINIFixture, js.NewObject())
		nodeListOut, _ := RenderSingboxFromTemplateModel(emptyModel, js.Obj("nodeList", nodeList))
		assertSingboxInlineConfig(t, "model/nodeList", nodeListOut, false, wantCIDRs)

		noGeoModel := ParseIniTemplate("[Rule]\nDOMAIN-SUFFIX,example.com,DIRECT\nFINAL,DIRECT\n", js.Obj("proxies", proxies))
		noGeoOut, _ := RenderSingboxFromTemplateModel(noGeoModel, nil)
		assertSingboxInlineConfig(t, "model/no-geoip", noGeoOut, false, wantCIDRs)
	})

	t.Run("rule_helpers", func(t *testing.T) {
		for _, format := range []string{"singbox", "sing-box"} {
			if got := TranslateRuleLine("GEOIP,CN,DIRECT", format); !js.StrictEquals(objGet(got, "tag"), "geoip-cn") {
				t.Errorf("%s GEOIP,CN => %s", format, js.Describe(got))
			}
			for _, line := range []string{"GEOIP,US,PROXY", "GEOIP,,DIRECT", "GEOIP", "RULE-SET,ADS,REJECT", "RULE-SET,UNKNOWN,x"} {
				if got := TranslateRuleLine(line, format); got != js.Null {
					t.Errorf("%s %s => %s, want null", format, line, js.Describe(got))
				}
			}
			defs := GetRemoteProviderDefinitions(format, []any{
				js.Obj("type", "rule_set", "tag", "ADS"),
				js.Obj("type", "rule_set", "tag", "geoip-cn"),
				js.Obj("type", "rule_set", "tag", "geosite-cn"),
			})
			if len(defs.Entries()) != 1 || defs.Get("geoip-cn") == nil {
				t.Fatalf("%s provider defs mismatch: keys=%v", format, defs.Keys())
			}
			rs := defs.Get("geoip-cn").(*js.Object)
			if !js.StrictEquals(rs.Get("type"), "inline") || rs.Get("download_detour") != nil || rs.Get("url") != nil {
				t.Fatalf("%s geoip-cn def invalid: type=%v download_detour=%v url=%v", format, rs.Get("type"), rs.Get("download_detour"), rs.Get("url"))
			}
		}
		dns := BuildSingboxDNSConfig("", SafeDNSOptions{})
		if rules, ok := dns.Get("rules").(*js.Array); ok {
			for i, r := range rules.Items {
				if objGet(r, "rule_set") != nil {
					t.Errorf("dns.rules[%d] must not reference remote rule_set: %s", i, js.Describe(r))
				}
			}
		}
	})
}

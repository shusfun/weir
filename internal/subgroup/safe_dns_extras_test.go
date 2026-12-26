package subgroup

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestSafeDNSExtrasMergeWithoutDroppingDefaults(t *testing.T) {
	nodeList := "trojan://pass1@198.51.100.1:443?sni=example.com#HK"
	customDNS := strings.Join([]string{
		"fake-ip-filter:",
		"  - \"*.lan\"",
		"  - \"vpn.corp.example\"",
		"  - \"+.intra.example\"",
		"nameserver-policy:",
		"  \"+.corp.example\": system",
		"  \"+.intra.example\":",
		"    - system",
		"    - 223.5.5.5",
	}, "\n")

	for _, tc := range []struct {
		name string
		tpl  Template
	}{
		{name: "builtin", tpl: Template{}},
		{name: "ini_template", tpl: func() Template { tpl, _ := BuiltinTemplate("clash_acl4ssr_lite"); return tpl }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _, _, err := Render(nodeList, "clash", RenderOptions{
				FileName:  "测试组",
				UserAgent: "clash.meta",
				CustomDNS: customDNS,
			}, tc.tpl)
			if err != nil {
				t.Fatal(err)
			}
			var cfg map[string]any
			if err := yaml.Unmarshal(out, &cfg); err != nil {
				t.Fatal(err)
			}
			dns, ok := cfg["dns"].(map[string]any)
			if !ok {
				t.Fatalf("missing dns block: %s", out)
			}
			if dns["enable"] != true || dns["enhanced-mode"] != "fake-ip" {
				t.Fatalf("safe dns defaults overwritten: %v", dns)
			}
			filterRaw, _ := dns["fake-ip-filter"].([]any)
			var filter []string
			for _, x := range filterRaw {
				if s, ok := x.(string); ok {
					filter = append(filter, s)
				}
			}
			for _, want := range []string{"geosite:private", "*.lan", "vpn.corp.example", "+.intra.example"} {
				if !slices.Contains(filter, want) {
					t.Fatalf("fake-ip-filter missing %q: %v", want, filter)
				}
			}
			if count := slices.Index(filter, "*.lan"); count < 0 || slices.Index(filter[count+1:], "*.lan") >= 0 {
				t.Fatalf("duplicate *.lan in fake-ip-filter: %v", filter)
			}
			policy, _ := dns["nameserver-policy"].(map[string]any)
			if policy["geosite:cn"] == nil || policy["+.corp.example"] != "system" {
				t.Fatalf("nameserver-policy lost defaults or custom entries: %v", policy)
			}
		})
	}

	// Explicit full DNS block must not go through safe-DNS merge.
	explicitOut, _, _, err := Render(nodeList, "clash", RenderOptions{
		FileName:  "测试组",
		UserAgent: "clash.meta",
		CustomDNS: "enable: true\nenhanced-mode: redir-host\nnameserver:\n  - 1.1.1.1\nfake-ip-filter:\n  - \"only.example\"\n",
	}, Template{})
	if err != nil {
		t.Fatal(err)
	}
	var explicitCfg map[string]any
	if err := yaml.Unmarshal(explicitOut, &explicitCfg); err != nil {
		t.Fatal(err)
	}
	explicitDNS, _ := explicitCfg["dns"].(map[string]any)
	if explicitDNS["enhanced-mode"] != "redir-host" {
		t.Fatalf("explicit dns block was modified: %v", explicitDNS)
	}

	// Stash #SUBSCRIBED comment prefix must be preserved when merging.
	merged := mergeSafeDNSExtras("#SUBSCRIBED https://example.com/sub\ndns:\n  fake-ip-filter:\n    - \"*.lan\"\n  nameserver-policy: {}\n", customDNS)
	if !strings.HasPrefix(merged, "#SUBSCRIBED https://example.com/sub\n") || !strings.Contains(merged, "vpn.corp.example") {
		t.Fatalf("unexpected Stash merged output:\n%s", merged)
	}
}

func TestSafeDNSExtrasProtectsBuiltinPolicies(t *testing.T) {
	nodeList := "trojan://pass1@198.51.100.1:443?sni=example.com#HK"
	customDNS := strings.Join([]string{
		"nameserver-policy:",
		"  \"geosite:private\": \"8.8.8.8\"",
		"  \"GeoSite:CN\": \"8.8.8.8\"",
		"  \"geosite:geolocation-!cn\": \"system\"",
		"  \"geosite:private,+.corp.example\": \"8.8.8.8\"",
		"  \"+.corp.example\": \"system\"",
	}, "\n")

	out, _, _, err := Render(nodeList, "clash", RenderOptions{
		FileName:  "保护测试",
		UserAgent: "clash.meta",
		CustomDNS: customDNS,
	}, Template{})
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	dns, _ := cfg["dns"].(map[string]any)
	policy, _ := dns["nameserver-policy"].(map[string]any)
	if _, ok := policy["geosite:private"].([]any); !ok {
		t.Fatalf("geosite:private default policy was overwritten: %#v", policy["geosite:private"])
	}
	if _, ok := policy["geosite:cn"].([]any); !ok {
		t.Fatalf("geosite:cn default policy was overwritten: %#v", policy["geosite:cn"])
	}
	if _, ok := policy["GeoSite:CN"]; ok {
		t.Fatalf("case-variant GeoSite:CN should not be added: %#v", policy)
	}
	if _, ok := policy["geosite:geolocation-!cn"].([]any); !ok {
		t.Fatalf("geosite:geolocation-!cn default policy was overwritten: %#v", policy["geosite:geolocation-!cn"])
	}
	if _, ok := policy["geosite:private,+.corp.example"]; ok {
		t.Fatalf("composite reserved key should not be added: %#v", policy)
	}
	if policy["+.corp.example"] != "system" {
		t.Fatalf("non-reserved key +.corp.example missing: %#v", policy)
	}

	// 既有的大小写混合策略键也不得被覆写，同时非冲突新键应追加成功。
	mergedExisting := mergeSafeDNSExtras(
		"dns:\n  nameserver-policy:\n    \"+.Existing.Example\": \"223.5.5.5\"\n",
		"nameserver-policy:\n  \"+.existing.example\": \"8.8.8.8\"\n  \"+.fresh.example\": \"system\"\n",
	)
	var existingCfg map[string]any
	if err := yaml.Unmarshal([]byte(mergedExisting), &existingCfg); err != nil {
		t.Fatal(err)
	}
	existingDNS, _ := existingCfg["dns"].(map[string]any)
	existingPolicy, _ := existingDNS["nameserver-policy"].(map[string]any)
	if existingPolicy["+.Existing.Example"] != "223.5.5.5" {
		t.Fatalf("existing policy overwritten: %#v", existingPolicy)
	}
	if _, ok := existingPolicy["+.existing.example"]; ok {
		t.Fatalf("case-variant duplicate should not overwrite or append: %#v", existingPolicy)
	}
	if existingPolicy["+.fresh.example"] != "system" {
		t.Fatalf("non-conflicting key +.fresh.example missing: %#v", existingPolicy)
	}

	// 显式完整 DNS 块仍应全权交由用户定义，不受 safe-dns 合并限制。
	explicitOut, _, _, err := Render(nodeList, "clash", RenderOptions{
		FileName:  "显式测试",
		UserAgent: "clash.meta",
		CustomDNS: "enable: true\nenhanced-mode: redir-host\nnameserver:\n  - 1.1.1.1\nnameserver-policy:\n  \"geosite:private\": \"8.8.8.8\"\n",
	}, Template{})
	if err != nil {
		t.Fatal(err)
	}
	var explicitCfg map[string]any
	if err := yaml.Unmarshal(explicitOut, &explicitCfg); err != nil {
		t.Fatal(err)
	}
	explicitDNS, _ := explicitCfg["dns"].(map[string]any)
	explicitPolicy, _ := explicitDNS["nameserver-policy"].(map[string]any)
	if explicitDNS["enhanced-mode"] != "redir-host" || explicitPolicy["geosite:private"] != "8.8.8.8" {
		t.Fatalf("explicit dns override broken: %#v", explicitDNS)
	}
}

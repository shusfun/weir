package subout

import (
	"encoding/json"
	"github.com/shusfun/weir/packages/contracts"
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func testPlan() (*Plan, []Item) {
	items := []Item{
		{Link: "trojan://pass1@203.0.113.1:443?security=tls&sni=example.com#HK", Ref: "node:1", Auto: true, Direct: true},
		{Link: "trojan://pass2@203.0.113.2:443?security=tls&sni=example.com#JP", Ref: "chain:2"},
		{Link: "trojan://pass3@203.0.113.3:443?security=tls&sni=example.com#US", Ref: "node:3", Auto: true, Direct: true},
	}
	p := &Plan{Groups: []contracts.ProxyGroup{{ID: 1, Name: "主备", Kind: "fallback", Members: []string{"chain:2", "node:3"}, IntervalSeconds: 60, ToleranceMS: 50}}, Rules: []Rule{{Kind: "domain_suffix", Values: []string{"cn", "qq.com"}, Target: "direct"}, {Kind: "geoip", Values: []string{"cn"}, Target: "direct"}}, IntervalSec: 1800}
	return p, items
}
func TestPlanLayout(t *testing.T) {
	p, items := testPlan()
	l := p.layout([]string{"HK", "JP", "US"}, items)
	if len(l.Groups) != 4 || l.Groups[0].Name != "PROXY" || l.Groups[0].Kind != "select" || !reflect.DeepEqual(l.Groups[0].Members, []string{"自动选择", "主备", "HK"}) {
		t.Fatalf("布局=%+v", l.Groups)
	}
	if !reflect.DeepEqual(l.Groups[1].Members, []string{"HK", "US"}) || !l.Groups[1].Hidden || l.Groups[1].IntervalSec != contracts.DefaultGroupIntervalSeconds || l.Groups[1].ToleranceMS != 50 {
		t.Fatalf("自动选择=%+v", l.Groups[1])
	}
	if l.Groups[2].Hidden || l.Groups[2].Kind != "select" || !reflect.DeepEqual(l.Groups[2].MemberRefs, []string{"group:1:auto", "chain:2", "node:3"}) {
		t.Fatal(l.Groups[2])
	}
	if !l.Groups[3].Hidden || l.Groups[3].Kind != "fallback" || !reflect.DeepEqual(l.Groups[3].MemberRefs, []string{"chain:2", "node:3"}) {
		t.Fatal(l.Groups[3])
	}
	for i := range items {
		items[i].Auto = false
	}
	l = p.layout([]string{"HK", "JP", "US"}, items)
	for _, g := range l.Groups {
		if g.Ref == "auto" {
			t.Fatalf("自动池为空时不能输出自动组：%+v", l.Groups)
		}
	}
	if slices.Contains(l.Groups[0].MemberRefs, "auto") {
		t.Fatalf("自动池为空时 PROXY 不能包含 auto：%+v", l.Groups[0])
	}
	if _, _, rep, err := RenderPlanDetailed(items, "clash", p); err != nil || !slices.ContainsFunc(rep.Warnings, func(w RuleImpact) bool { return w.ID == "auto" && w.Reason == AutoPoolEmptyReason }) {
		t.Fatalf("自动池为空时兼容报告必须给出空池告警：%+v %v", rep.Warnings, err)
	}
	for i := range items {
		items[i].Direct = false
	}
	l = p.layout([]string{"HK", "JP", "US"}, items)
	if l.Groups[1].Ref == "auto" {
		t.Fatal("无直连时不能输出自动组")
	}
}

func TestSameNameMembersKeepDistinctRefs(t *testing.T) {
	items := []Item{{Ref: "node:1", Direct: true, Auto: true}, {Ref: "node:3"}, {Ref: "node:6"}}
	p := &Plan{Groups: []contracts.ProxyGroup{{ID: 1, Name: "链式", Kind: "select", Members: []string{"node:3", "node:6"}}}}
	lay := p.layout([]string{"直连", "美东", "美东"}, items)
	if !reflect.DeepEqual(lay.Groups[0].MemberRefs, []string{"auto", "group:1", "node:1"}) {
		t.Fatalf("组成员泄漏到顶层：%v", lay.Groups[0].MemberRefs)
	}
	if !reflect.DeepEqual(lay.Groups[1].MemberRefs, []string{"node:1"}) {
		t.Fatalf("自动选择引用错误：%v", lay.Groups[1].MemberRefs)
	}
	if !reflect.DeepEqual(lay.Groups[2].MemberRefs, []string{"node:3", "node:6"}) || lay.Groups[2].Hidden {
		t.Fatalf("同名成员丢失或手动组不可见：%+v", lay.Groups[2])
	}
	items[1].Direct, items[1].Auto = true, true
	items[2].Direct, items[2].Auto = true, true
	lay = p.layout([]string{"直连", "美东", "美东"}, items)
	if !reflect.DeepEqual(lay.Groups[1].MemberRefs, []string{"node:1", "node:3", "node:6"}) {
		t.Fatalf("自动选择混淆同名引用：%v", lay.Groups[1].MemberRefs)
	}
}

func TestManualGroupVisibleInFormats(t *testing.T) {
	for _, kind := range []string{"select", "url-test", "fallback"} {
		t.Run(kind, func(t *testing.T) {
			p, items := testPlan()
			p.Groups = []contracts.ProxyGroup{{ID: 1, Name: "手动", Kind: kind, Members: []string{"chain:2", "node:3"}, IntervalSeconds: 60, ToleranceMS: 50}}
			memberCount := 2
			if kind != "select" {
				memberCount++
			}
			items[1].Link = strings.Replace(items[1].Link, "#JP", "#美东", 1)
			items[2].Link = strings.Replace(items[2].Link, "#US", "#美东", 1)
			for _, target := range []string{"clash", "mihomo", "singbox", "shadowrocket", "surge", "loon", "quanx", "egern"} {
				t.Run(target, func(t *testing.T) {
					body, _, err := RenderPlan(items, target, p)
					if err != nil || !strings.Contains(string(body), "手动") {
						t.Fatalf("手动分组输出失败：%s %v", body, err)
					}
					switch target {
					case "clash", "mihomo", "egern":
						var cfg map[string]any
						if err := yaml.Unmarshal(body, &cfg); err != nil {
							t.Fatal(err)
						}
						key, memberKey := "proxy-groups", "proxies"
						if target == "egern" {
							key, memberKey = "policy_groups", "policies"
						}
						found := false
						for _, raw := range cfg[key].([]any) {
							g := raw.(map[string]any)
							if target == "egern" {
								if g["select"] == nil {
									continue
								}
								g = g["select"].(map[string]any)
							}
							if g["name"] != "手动" {
								continue
							}
							members := g[memberKey].([]any)
							if g["hidden"] != false || len(members) != memberCount || members[len(members)-2] == members[len(members)-1] {
								t.Fatalf("手动组不可见或同名成员丢失：%v", g)
							}
							found = true
						}
						if !found {
							t.Fatal("缺少手动组")
						}
					case "singbox":
						var cfg map[string]any
						if err := json.Unmarshal(body, &cfg); err != nil {
							t.Fatal(err)
						}
						found := false
						for _, raw := range cfg["outbounds"].([]any) {
							g := raw.(map[string]any)
							if g["tag"] != "手动" {
								continue
							}
							members := g["outbounds"].([]any)
							if g["type"] != "selector" || len(members) != memberCount || members[len(members)-2] == members[len(members)-1] {
								t.Fatalf("手动选择丢失：%v", g)
							}
							found = true
						}
						if !found {
							t.Fatal("缺少手动组")
						}
					default:
						found := false
						for _, line := range strings.Split(string(body), "\n") {
							if strings.HasPrefix(line, "手动 = select") || strings.HasPrefix(line, "static=手动,") {
								if strings.Contains(line, "hidden=true") {
									t.Fatalf("手动分组不应隐藏：%s", line)
								}
								members := strings.Split(line, ",")
								if len(members) != memberCount+1 || strings.TrimSpace(members[len(members)-2]) == strings.TrimSpace(members[len(members)-1]) {
									t.Fatalf("同名成员丢失：%s", line)
								}
								found = true
							}
						}
						if !found {
							t.Fatal("缺少手动组")
						}
					}
				})
			}
			groupB64, count, err := GroupBase64Detailed(items, p, "group-1")
			if err != nil || count != 2 || len(groupB64) == 0 {
				t.Fatalf("同名成员 group base64 不完整：count=%d err=%v", count, err)
			}
		})
	}
}

func TestRenderPlanDetailedFiltersIncompatibleNodesAndReferences(t *testing.T) {
	p := &Plan{
		Groups: []contracts.ProxyGroup{
			{ID: 1, Name: "mixed", Kind: "select", Members: []string{"node:1", "node:2"}},
			{ID: 2, Name: "unsupported-only", Kind: "select", Members: []string{"node:2"}},
		},
		Custom: []Rule{{ID: "custom-1", Kind: "domain", Values: []string{"blocked.example"}, Target: "node:2", Label: "blocked"}, {ID: "group-rule", Kind: "domain", Values: []string{"group.example"}, Target: "group:2"}},
	}
	items := []Item{
		{Link: "trojan://pass@203.0.113.1:443?sni=example.com#ok", Ref: "node:1", Auto: true, Direct: true},
		{Link: "vless://id@203.0.113.2:443?security=reality&pbk=key&sid=abcd&fp=firefox#no", Ref: "node:2", Auto: true, Direct: true},
	}
	body, _, report, err := RenderPlanDetailed(items, "surge", p)
	if err != nil {
		t.Fatal(err)
	}
	if report.IncludedNodes != 1 || len(report.ExcludedNodes) != 1 || report.ExcludedNodes[0].Ref != "node:2" || report.ExcludedNodes[0].Name != "no" {
		t.Fatalf("node report = %+v", report)
	}
	if len(report.AffectedGroups) != 2 || report.AffectedGroups[0].Removed || !report.AffectedGroups[1].Removed {
		t.Fatalf("group impacts = %+v", report.AffectedGroups)
	}
	if len(report.AffectedRules) != 2 || report.AffectedRules[0].ID != "custom-1" {
		t.Fatalf("rule impacts = %+v", report.AffectedRules)
	}
	if strings.Contains(string(body), "203.0.113.2") || strings.Contains(string(body), "unsupported-only") || !strings.Contains(string(body), "DOMAIN, blocked.example, REJECT") || !strings.Contains(string(body), "DOMAIN, group.example, REJECT") {
		t.Fatalf("filtered reference leaked or failed to reject: %s", body)
	}
}

func TestRenderPlanDetailedFailsWhenNoNodeIsCompatible(t *testing.T) {
	items := []Item{{Link: "vless://id@203.0.113.2:443?security=reality&pbk=key&sid=abcd&fp=firefox#no", Ref: "node:2"}}
	_, _, report, err := RenderPlanDetailed(items, "surge", &Plan{})
	if err == nil || !strings.Contains(err.Error(), "no compatible nodes") || report.IncludedNodes != 0 || len(report.ExcludedNodes) != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}

func TestRenderDetailedRejectsEmptyBase64(t *testing.T) {
	if body, _, report, err := RenderDetailed(nil, "base64"); err == nil || len(body) != 0 || report.IncludedNodes != 0 {
		t.Fatalf("empty base64 body=%q report=%+v err=%v", body, report, err)
	}
}

func TestEmptyPlanPreviewHasArrayMembers(t *testing.T) {
	groups, _ := (&Plan{}).Layout(nil, nil)
	b, err := json.Marshal(groups)
	if err != nil || !strings.Contains(string(b), `"members":[]`) || !strings.Contains(string(b), `"member_refs":[]`) {
		t.Fatalf("空布局应保留可供页面读取的成员数组：%s，%v", b, err)
	}
	if _, _, err := RenderPlan(nil, "mihomo", &Plan{}); err == nil {
		t.Fatal("空布局预览不能让空订阅成为有效配置")
	}
}
func TestHiddenLinesRestorePreference(t *testing.T) {
	p, items := testPlan()
	p.HiddenLines = []string{"node:3"}
	p.Groups = nil
	l := p.layout([]string{"HK", "JP", "US"}, items)
	if strings.Contains(strings.Join(l.Groups[0].Members, "|"), "US") {
		t.Fatal("关闭偏好丢失")
	}
	p.Groups = []contracts.ProxyGroup{{ID: 1, Name: "组", Kind: "select", Members: []string{"node:1"}}}
	l = p.layout([]string{"HK", "JP", "US"}, items)
	if reflect.DeepEqual(l.Groups[0].Members, []string{"自动选择", "组", "HK", "JP"}) {
		t.Fatal("组成员重复单列")
	}
}
func TestRenderPlanFormats(t *testing.T) {
	p, items := testPlan()
	for _, target := range []string{"clash", "mihomo", "singbox", "shadowrocket", "surge", "loon", "quanx", "egern", "base64"} {
		t.Run(target, func(t *testing.T) {
			b, _, err := RenderPlan(items, target, p)
			if err != nil {
				t.Fatal(err)
			}
			text := string(b)
			switch target {
			case "clash", "mihomo":
				var v map[string]any
				if yaml.Unmarshal(b, &v) != nil || !strings.Contains(text, "hidden: true") || !strings.Contains(text, "MATCH,PROXY") || strings.Contains(text, "proxy-providers:") {
					t.Fatal(text)
				}
			case "singbox":
				var v struct {
					Route struct {
						RuleSet []struct {
							Type  string `json:"type"`
							Tag   string `json:"tag"`
							Rules []struct {
								IPCIDR []string `json:"ip_cidr"`
							} `json:"rules"`
						} `json:"rule_set"`
					} `json:"route"`
				}
				if json.Unmarshal(b, &v) != nil || !strings.Contains(text, "geoip-cn") || strings.Contains(text, `"type": "fallback"`) || strings.Contains(text, "download_detour") || strings.Contains(text, "raw.githubusercontent.com") {
					t.Fatal(text)
				}
				if len(v.Route.RuleSet) != 1 || v.Route.RuleSet[0].Type != "inline" || v.Route.RuleSet[0].Tag != "geoip-cn" || len(v.Route.RuleSet[0].Rules) != 1 || len(v.Route.RuleSet[0].Rules[0].IPCIDR) <= 7000 {
					t.Fatalf("expected inline geoip-cn with >7000 CIDRs, got %+v", v.Route.RuleSet)
				}
			case "shadowrocket":
				if !strings.Contains(text, "[General]") || !strings.Contains(text, "bypass-system = true") || !strings.Contains(text, "[Proxy Group]") || !strings.Contains(text, "主备 · 主备切换 = fallback") || !strings.Contains(text, "timeout=5") || !strings.Contains(text, "[Rule]") || !strings.Contains(text, "FINAL, PROXY") {
					t.Fatal(text)
				}
			case "surge":
				if !strings.Contains(text, "hidden=true") || !strings.Contains(text, "主备 · 主备切换 = fallback") || !strings.Contains(text, "主备 = select") {
					t.Fatal(text)
				}
			case "loon":
				if strings.Contains(text, "hidden=") || !strings.Contains(text, "主备 · 主备切换 = fallback") || !strings.Contains(text, "主备 = select") {
					t.Fatal(text)
				}
			case "quanx":
				if !strings.Contains(text, "available=主备") || strings.Contains(text, "hidden=") {
					t.Fatal(text)
				}
			case "egern":
				if !strings.Contains(text, "hidden: true") || !strings.Contains(text, "fallback:") {
					t.Fatal(text)
				}
			}
			if dir := os.Getenv("KERNEL_CHECK_DIR"); dir != "" && (target == "clash" || target == "singbox") {
				if err = os.WriteFile(filepath.Join(dir, "plan-"+target+".json"), b, 0600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	for i := range items {
		items[i].Auto = false
		items[i].Direct = false
	}
	p.Groups = nil
	p.HiddenLines = []string{"node:1", "chain:2", "node:3"}
	for _, target := range []string{"clash", "singbox", "surge", "loon", "quanx", "egern"} {
		if _, _, err := RenderPlan(items, target, p); err == nil || !strings.Contains(err.Error(), "PROXY") {
			t.Fatal(target, "空 PROXY 未报错", err)
		}
	}
}
func TestShadowrocketConfAndGroupBase64(t *testing.T) {
	p, items := testPlan()
	p.GroupURL = func(key string) string { return "https://center.example/sub/token/group/" + key }
	b, ct, err := RenderPlan(items, "shadowrocket", p)
	if err != nil {
		t.Fatal(err)
	}
	if ct != "text/plain; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	text := string(b)
	for _, want := range []string{
		"bypass-system = true",
		"policy-path=https://center.example/sub/token/group/single",
		"policy-path=https://center.example/sub/token/group/auto",
		"policy-path=https://center.example/sub/token/group/group-1",
		"interval=300, timeout=5, tolerance=50",
		"interval=60, timeout=5",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("shadowrocket conf missing %q:\n%s", want, text)
		}
	}
	for _, tt := range []struct {
		key   string
		count int
	}{{"auto", 2}, {"single", 1}, {"group-1", 2}} {
		gb, count, err := GroupBase64Detailed(items, p, tt.key)
		if err != nil || count != tt.count || len(gb) == 0 {
			t.Fatalf("group %s: count=%d err=%v body=%s", tt.key, count, err, gb)
		}
	}
	if _, _, err = GroupBase64Detailed(items, p, "group-999"); err == nil {
		t.Fatal("不存在的分组不能输出凭据")
	}
	if got := TargetForUA("Shadowrocket/2.2.50 (iPhone; iOS 18.0)"); got != "base64" {
		t.Fatalf("TargetForUA(Shadowrocket) = %q, want %q", got, "base64")
	}
}

func TestNoCompatibleNodesListsExcludedProtocols(t *testing.T) {
	items := []Item{
		{Link: "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@203.0.113.1:443?security=reality&pbk=key&sid=abcd#v1", Ref: "node:1"},
		{Link: "hysteria2://secret@203.0.113.2:443?sni=hy2.example.test#h1", Ref: "node:2"},
	}
	_, _, _, err := RenderPlanDetailed(items, "quanx", &Plan{})
	if err == nil {
		t.Fatal("expected error for quanx with incompatible protocols")
	}
	msg := err.Error()
	if !strings.Contains(msg, "no compatible nodes for quanx") || !strings.Contains(msg, "hysteria2") || !strings.Contains(msg, "vless") {
		t.Fatalf("expected excluded protocol summary, got %q", msg)
	}
}
func TestPlanMatch(t *testing.T) {
	p, items := testPlan()
	p.Custom = []Rule{{ID: "local", Kind: "ip_cidr", Values: []string{"192.168.1.0/24"}, Target: "proxy"}, {ID: "site", Kind: "domain", Values: []string{"qq.com"}, Target: "proxy"}}
	for _, target := range []string{"qq.com", "192.168.1.2"} {
		m := p.Match(target, []string{"HK", "JP", "US"}, items)
		if m.Policy != "PROXY" || m.EntryID == "" {
			t.Fatal("用户清单必须先于内置规则", m)
		}
	}
	m := p.Match("10.0.0.1", []string{"HK", "JP", "US"}, items)
	if m.Policy != "DIRECT" {
		t.Fatal(m)
	}
}
func TestPlanNameCollision(t *testing.T) {
	p, items := testPlan()
	items[0].Link = strings.Replace(items[0].Link, "#HK", "#PROXY", 1)
	b, _, err := RenderPlan(items, "clash", p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "PROXY (2)") {
		t.Fatal(string(b))
	}
}

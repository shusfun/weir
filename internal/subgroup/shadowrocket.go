package subgroup

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/shusfun/weir/internal/sub"
	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subrender"
)

// ErrGroupNotFound 表示订阅组在当前模板下不存在该分组或该分组无可用节点。
var ErrGroupNotFound = errors.New("group_not_found")

const defaultShadowrocketTestURL = "http://www.gstatic.com/generate_204"

type shadowrocketModel struct {
	model        *js.Object
	orderedNames []string
	nameToURI    map[string]string
}

func buildShadowrocketModel(nodeList string, o RenderOptions, t Template) (*shadowrocketModel, error) {
	if t.Text != "" && !t.INI {
		return nil, errors.New("template_target_unsupported")
	}
	templateText := t.Text
	if templateText != "" {
		if err := CheckTemplate("ini", templateText); err != nil {
			return nil, err
		}
	} else {
		tpl := sub.GetBuiltinTemplate("clash_weir_minimal")
		if tpl == nil {
			tpl = sub.GetBuiltinTemplate("clash_acl4ssr_lite")
		}
		if tpl == nil || strings.TrimSpace(tpl.Content) == "" {
			return nil, errors.New("no_builtin_template")
		}
		templateText = tpl.Content
	}

	opts := o.object()
	var (
		proxies []*js.Object
		rawURIs []string
	)
	for _, line := range strings.Split(nodeList, "\n") {
		u := strings.TrimSpace(line)
		if u == "" || strings.HasPrefix(u, "#") {
			continue
		}
		converted := sub.URLsToClashProxies([]string{u}, opts)
		if len(converted) != 1 || converted[0] == nil {
			continue
		}
		proxies = append(proxies, converted[0])
		rawURIs = append(rawURIs, u)
	}
	if len(proxies) == 0 {
		return nil, errors.New("empty_output")
	}

	sub.DeduplicateNames(proxies)
	proxyArr := js.Arr()
	for _, p := range proxies {
		proxyArr.Push(p)
	}

	params := js.Obj(
		"nodeList", nodeList,
		"proxies", proxyArr,
		"fileName", o.FileName,
		"targetFormat", "shadowrocket",
		"ruleLevel", opts.Get("ruleLevel"),
		"interval", opts.Get("interval"),
		"managedConfigUrl", o.ManagedURL,
		"skipCertVerify", o.SkipCertVerify,
		"enableUdp", o.EnableUDP,
		"enableTfo", o.EnableTFO,
		"regionOverrides", opts.Get("regionOverrides"),
		"isMeta", opts.Get("isMeta"),
		"customDnsOverride", o.CustomDNS,
		"dnsMode", opts.Get("dnsMode"),
	)
	model := sub.NormalizeUnifiedTemplateModel(sub.BuildIniTemplateModel(templateText, params))

	orderedNames := make([]string, 0, len(proxies))
	nameToURI := make(map[string]string, len(proxies))
	for i, p := range proxies {
		name := strings.TrimSpace(js.ToString(p.Get("name")))
		if name == "" {
			continue
		}
		if _, exists := nameToURI[name]; !exists {
			orderedNames = append(orderedNames, name)
		}
		nameToURI[name] = rawURIs[i]
	}
	if len(orderedNames) == 0 {
		return nil, errors.New("empty_output")
	}
	return &shadowrocketModel{
		model:        model,
		orderedNames: orderedNames,
		nameToURI:    nameToURI,
	}, nil
}

type srGroup struct {
	name      string
	kind      string
	members   []string
	nodeNames []string
	url       string
	interval  string
	tolerance string
}

func shadowrocketPolicyPathURL(managedURL, groupName string) string {
	u, err := url.Parse(strings.TrimSpace(managedURL))
	if err != nil {
		sep := "?"
		if strings.Contains(managedURL, "?") {
			sep = "&"
		}
		return managedURL + sep + "target=base64&group=" + url.QueryEscape(groupName)
	}
	q := u.Query()
	q.Set("target", "base64")
	q.Set("group", groupName)
	u.RawQuery = q.Encode()
	return u.String()
}

func isShadowrocketBuiltinPolicy(name string) bool {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "DIRECT", "REJECT", "REJECT-DROP", "PASS":
		return true
	}
	return false
}

func isShadowrocketAutoGroup(kind string) bool {
	switch kind {
	case "url-test", "fallback", "load-balance":
		return true
	}
	return false
}

func collectShadowrocketGroups(sm *shadowrocketModel) []srGroup {
	rawGroups, _ := sm.model.Get("groups").(*js.Array)
	if rawGroups == nil {
		return nil
	}
	type rawEntry struct {
		name      string
		kind      string
		members   []string
		url       string
		interval  string
		tolerance string
	}
	entries := make([]rawEntry, 0, rawGroups.Len())
	defined := make(map[string]bool, rawGroups.Len())
	for _, item := range rawGroups.Items {
		g, ok := item.(*js.Object)
		if !ok || g == nil {
			continue
		}
		name := strings.TrimSpace(js.ToString(g.Get("name")))
		if name == "" || defined[name] {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(js.ToString(js.Or(g.Get("type"), "select"))))
		switch kind {
		case "select", "url-test", "fallback", "load-balance":
		default:
			kind = "select"
		}
		var members []string
		if arr, ok := g.Get("members").(*js.Array); ok {
			for _, mv := range arr.Items {
				m := strings.TrimSpace(js.ToString(mv))
				if m != "" {
					members = append(members, m)
				}
			}
		}
		opts, _ := g.Get("options").(*js.Object)
		testURL := defaultShadowrocketTestURL
		interval := "300"
		tolerance := "50"
		if opts != nil {
			if v := strings.TrimSpace(js.ToString(opts.Get("url"))); v != "" && v != "undefined" && v != "null" {
				testURL = v
			}
			if v := strings.TrimSpace(js.ToString(opts.Get("interval"))); v != "" && v != "undefined" && v != "null" {
				interval = v
			}
			if v := strings.TrimSpace(js.ToString(opts.Get("tolerance"))); v != "" && v != "undefined" && v != "null" {
				tolerance = v
			}
		}
		defined[name] = true
		entries = append(entries, rawEntry{
			name:      name,
			kind:      kind,
			members:   members,
			url:       testURL,
			interval:  interval,
			tolerance: tolerance,
		})
	}

	// 反复剪枝无有效成员的空分组，避免悬空组引用。
	active := make(map[string]bool, len(defined))
	for name := range defined {
		active[name] = true
	}
	for changed := true; changed; {
		changed = false
		for _, e := range entries {
			if !active[e.name] {
				continue
			}
			valid := false
			for _, m := range e.members {
				if isShadowrocketAutoGroup(e.kind) && isShadowrocketBuiltinPolicy(m) {
					continue
				}
				if isShadowrocketBuiltinPolicy(m) || (m != e.name && active[m]) {
					valid = true
					break
				}
				if _, isNode := sm.nameToURI[m]; isNode {
					valid = true
					break
				}
			}
			if !valid {
				delete(active, e.name)
				changed = true
			}
		}
	}

	out := make([]srGroup, 0, len(entries))
	for _, e := range entries {
		if !active[e.name] {
			continue
		}
		var (
			fixed     []string
			nodeNames []string
			seenFixed = map[string]bool{}
			seenNode  = map[string]bool{}
		)
		for _, m := range e.members {
			if isShadowrocketAutoGroup(e.kind) && isShadowrocketBuiltinPolicy(m) {
				continue
			}
			if isShadowrocketBuiltinPolicy(m) || (m != e.name && active[m]) {
				if !seenFixed[m] {
					seenFixed[m] = true
					fixed = append(fixed, m)
				}
				continue
			}
			if _, isNode := sm.nameToURI[m]; isNode && !seenNode[m] {
				seenNode[m] = true
				nodeNames = append(nodeNames, m)
			}
		}
		if len(fixed) == 0 && len(nodeNames) == 0 {
			continue
		}
		out = append(out, srGroup{
			name:      e.name,
			kind:      e.kind,
			members:   fixed,
			nodeNames: nodeNames,
			url:       e.url,
			interval:  e.interval,
			tolerance: e.tolerance,
		})
	}
	return out
}

func renderShadowrocket(nodeList string, o RenderOptions, t Template) ([]byte, error) {
	sm, err := buildShadowrocketModel(nodeList, o, t)
	if err != nil {
		return nil, err
	}
	groups := collectShadowrocketGroups(sm)
	if len(groups) == 0 {
		return nil, errors.New("empty_output")
	}

	managed := strings.TrimSpace(o.ManagedURL)
	var b strings.Builder
	b.WriteString("[General]\n")
	b.WriteString("bypass-system = true\n")
	b.WriteString("skip-proxy = 127.0.0.1, 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10, localhost, *.local, captive.apple.com\n")
	b.WriteString("bypass-tun = 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10\n")
	b.WriteString("dns-server = " + strings.Join(subrender.DomesticPlainDNS(), ", ") + "\n")
	b.WriteString("ipv6 = true\n")
	b.WriteString("proxy-test-url = " + defaultShadowrocketTestURL + "\n")
	b.WriteString("test-timeout = 5\n")

	if managed == "" {
		b.WriteString("\n[Proxy]\n")
		for _, name := range sm.orderedNames {
			fmt.Fprintf(&b, "%s = %s\n", name, sm.nameToURI[name])
		}
	}

	activeGroups := make(map[string]bool, len(groups))
	b.WriteString("\n[Proxy Group]\n")
	for _, g := range groups {
		activeGroups[g.name] = true
		opts := []string{g.kind}
		opts = append(opts, g.members...)
		if len(g.nodeNames) > 0 {
			if managed != "" {
				opts = append(opts, "policy-path="+shadowrocketPolicyPathURL(managed, g.name))
			} else {
				opts = append(opts, g.nodeNames...)
			}
		}
		if isShadowrocketAutoGroup(g.kind) {
			opts = append(opts, "url="+g.url, "interval="+g.interval, "timeout=5")
			if g.kind == "url-test" {
				opts = append(opts, "tolerance="+g.tolerance)
			}
		}
		fmt.Fprintf(&b, "%s = %s\n", g.name, strings.Join(opts, ", "))
	}

	b.WriteString("\n[Rule]\n")
	hasFinal := false
	if rulesArr, ok := sm.model.Get("rules").(*js.Array); ok {
		for _, item := range rulesArr.Items {
			r, ok := item.(*js.Object)
			if !ok || r == nil {
				continue
			}
			typ := strings.ToUpper(strings.TrimSpace(js.ToString(r.Get("type"))))
			val := strings.TrimSpace(js.ToString(r.Get("value")))
			policy := strings.TrimSpace(js.ToString(r.Get("policy")))
			if typ == "" || policy == "" {
				continue
			}
			if !isShadowrocketBuiltinPolicy(policy) && !activeGroups[policy] {
				continue
			}
			switch typ {
			case "MATCH", "FINAL":
				fmt.Fprintf(&b, "FINAL,%s\n", policy)
				hasFinal = true
			case "GEOIP":
				if val == "" || val == "undefined" || val == "null" {
					val = "CN"
				}
				fmt.Fprintf(&b, "GEOIP,%s,%s\n", strings.ToUpper(val), policy)
			case "RULE-SET":
				if val != "" && val != "undefined" && val != "null" {
					fmt.Fprintf(&b, "RULE-SET,%s,%s\n", val, policy)
				}
			case "IP-CIDR", "IP-CIDR6":
				if val != "" && val != "undefined" && val != "null" {
					fmt.Fprintf(&b, "%s,%s,%s,no-resolve\n", typ, val, policy)
				}
			default:
				if val != "" && val != "undefined" && val != "null" {
					fmt.Fprintf(&b, "%s,%s,%s\n", typ, val, policy)
				}
			}
		}
	}
	if !hasFinal {
		fmt.Fprintf(&b, "FINAL,%s\n", groups[0].name)
	}
	return []byte(b.String()), nil
}

// RenderGroupNodes 返回 Shadowrocket 托管配置中指定分组对应的 Base64 节点列表（用于 policy-path）。
func RenderGroupNodes(nodeList, groupName string, o RenderOptions, t Template) ([]byte, string, error) {
	sm, err := buildShadowrocketModel(nodeList, o, t)
	if err != nil {
		return nil, "", err
	}
	groups := collectShadowrocketGroups(sm)
	target := strings.TrimSpace(groupName)
	for _, g := range groups {
		if g.name != target {
			continue
		}
		if len(g.nodeNames) == 0 {
			return nil, "", ErrGroupNotFound
		}
		links := make([]string, 0, len(g.nodeNames))
		for _, name := range g.nodeNames {
			if uri, ok := sm.nameToURI[name]; ok && uri != "" {
				links = append(links, uri)
			}
		}
		if len(links) == 0 {
			return nil, "", ErrGroupNotFound
		}
		return []byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n")))), "text/plain; charset=utf-8", nil
	}
	return nil, "", ErrGroupNotFound
}

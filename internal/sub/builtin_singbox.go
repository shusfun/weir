package sub

import (
	"strings"

	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subrender"
)

// 移植自 functions/modules/subscription/builtin-singbox-generator.js

var (
	reWhitespaceRun = js.MustRegExp(`\s+`, "g")
	reCRLFTab       = js.MustRegExp(`[\r\n\t]`, "g")
)

func sanitizeSingboxName(name any) string {
	if !js.Truthy(name) {
		return "Untitled"
	}
	safe := cleanControlChars(s(name))
	safe = js.Trim(reCRLFTab.Replace(reWhitespaceRun.Replace(safe, " "), " "))
	if safe == "" {
		return "Untitled"
	}
	return safe
}

func ensureTLS(ob *js.Object) *js.Object {
	t, ok := ob.Get("tls").(*js.Object)
	if !ok || !js.Truthy(ob.Get("tls")) {
		t = js.NewObject()
		ob.Set("tls", t)
	}
	return t
}

func builtinSingboxOutboundWithWarning(proxy *js.Object) (*js.Object, *subout.RuleImpact) {
	if proxy == nil || !js.Truthy(proxy.Get("server")) || !js.Truthy(proxy.Get("port")) {
		return nil, nil
	}
	typ := js.ToLower(s(js.Or(proxy.Get("type"), "")))
	tag := sanitizeSingboxName(proxy.Get("name"))
	server := proxy.Get("server")
	port := parsePortSB(proxy.Get("port"))
	if !js.Truthy(port) {
		return nil, nil
	}
	sniOr := func() any { return js.Or(proxy.Get("sni"), proxy.Get("servername"), server) }
	ob := js.Obj("tag", tag, "type", "direct")
	base := func(t string) {
		ob.Set("type", t)
		ob.Set("server", server)
		ob.Set("server_port", port)
	}
	switch typ {
	case "ss", "shadowsocks":
		base("shadowsocks")
		ob.Set("method", js.Or(proxy.Get("cipher"), "aes-128-gcm"))
		ob.Set("password", js.Or(proxy.Get("password"), ""))
		if js.Truthy(proxy.Get("udp")) {
			ob.Set("udp_over_tcp", false)
		}
		plugin := js.Or(proxy.Get("plugin"), "")
		opts := js.Or(proxy.Get("plugin-opts"), proxy.Get("pluginOpts"), js.NewObject())
		if js.StrictEquals(plugin, "v2ray-plugin") || js.StrictEquals(objGet(opts, "mode"), "websocket") {
			ob.Set("plugin", "v2ray-plugin")
			po := []string{"mode=websocket"}
			if v := objGet(opts, "host"); js.Truthy(v) {
				po = append(po, "host="+s(v))
			}
			if v := objGet(opts, "path"); js.Truthy(v) {
				po = append(po, "path="+s(v))
			}
			if js.Truthy(objGet(opts, "tls")) || js.StrictEquals(objGet(opts, "mode"), "websocket-tls") {
				po = append(po, "tls")
			}
			ob.Set("plugin_opts", strings.Join(po, ";"))
		}
	case "vmess":
		base("vmess")
		ob.Set("uuid", js.Or(proxy.Get("uuid"), ""))
		ob.Set("security", js.Or(proxy.Get("cipher"), "auto"))
		alterID := 0.0
		if n := js.ToNumber(proxy.Get("alterId")); js.IsFinite(n) {
			alterID = n
		}
		ob.Set("alter_id", alterID)
		if js.Truthy(proxy.Get("tls")) || js.Truthy(proxy.Get("sni")) || js.Truthy(proxy.Get("servername")) || js.Truthy(proxy.Get("skip-cert-verify")) {
			tls := js.Obj("enabled", true, "server_name", sniOr())
			if skipCertVerify(proxy) {
				tls.Set("insecure", true)
			}
			ob.Set("tls", tls)
		}
		network := js.ToLower(strOr(proxy.Get("network")))
		switch network {
		case "ws":
			var headers map[string]string
			if h := js.Or(objGet(objGet(proxy.Get("ws-opts"), "headers"), "Host"), objGet(objGet(proxy.Get("wsOpts"), "headers"), "Host")); js.Truthy(h) {
				headers = map[string]string{"Host": s(h)}
			}
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:    "ws",
				Path:    strOr(js.Or(objGet(proxy.Get("ws-opts"), "path"), objGet(proxy.Get("wsOpts"), "path"))),
				Headers: headers,
			}))
		case "grpc":
			g := js.Or(proxy.Get("grpc-opts"), proxy.Get("grpcOpts"))
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:        "grpc",
				ServiceName: strOr(js.Or(objGet(g, "grpc-service-name"), objGet(g, "serviceName"))),
			}))
		case "httpupgrade":
			h := js.Or(proxy.Get("httpupgrade-opts"), proxy.Get("httpupgradeOpts"))
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type: "httpupgrade",
				Path: strOr(objGet(h, "path")),
				Host: strOr(objGet(h, "host")),
			}))
		case "", "tcp":
		default:
			// h2/http/quic 等 sing-box VMess 不支持或语义不同的传输：跳过并告警，不静默降级成裸 TCP。
			w := sbSkipWarning(tag, network)
			return nil, &w
		}
	case "vless":
		base("vless")
		ob.Set("uuid", js.Or(proxy.Get("uuid"), ""))
		if network := js.ToLower(strOr(proxy.Get("network"))); network != "" && network != "tcp" {
			switch network {
			case "ws":
				ws := js.Or(proxy.Get("ws-opts"), proxy.Get("wsOpts"))
				var headers map[string]string
				if h := objGet(objGet(ws, "headers"), "Host"); js.Truthy(h) {
					headers = map[string]string{"Host": s(h)}
				}
				ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
					Type:    "ws",
					Path:    strOr(objGet(ws, "path")),
					Headers: headers,
				}))
			case "grpc":
				g := js.Or(proxy.Get("grpc-opts"), proxy.Get("grpcOpts"))
				ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
					Type:        "grpc",
					ServiceName: strOr(objGet(g, "grpc-service-name")),
				}))
			case "httpupgrade":
				h := js.Or(proxy.Get("httpupgrade-opts"), proxy.Get("httpupgradeOpts"))
				ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
					Type: "httpupgrade",
					Path: strOr(objGet(h, "path")),
					Host: strOr(objGet(h, "host")),
				}))
			case "xhttp":
				w := sbSkipWarning(tag, "xhttp")
				return nil, &w
			default:
				w := sbSkipWarning(tag, network)
				return nil, &w
			}
		}
		if v := proxy.Get("flow"); js.Truthy(v) {
			ob.Set("flow", v)
		}
		if reality := js.Or(proxy.Get("reality_opts"), proxy.Get("reality-opts")); js.Truthy(reality) {
			ob.Set("tls", sbBuildTLSJS(subrender.SingboxTLSConfig{
				ServerName:  s(sniOr()),
				Fingerprint: s(js.Or(proxy.Get("client-fingerprint"), subrender.DefaultTLSFingerprint)),
				Reality: &subrender.SingboxRealityConfig{
					PublicKey: s(js.Or(objGet(reality, "public-key"), objGet(reality, "public_key"))),
					ShortID:   s(js.Or(objGet(reality, "short-id"), objGet(reality, "short_id"))),
				},
			}))
		}
	case "trojan":
		base("trojan")
		ob.Set("password", js.Or(proxy.Get("password"), ""))
		ob.Set("tls", js.Obj("enabled", true, "server_name", sniOr()))
		if js.StrictEquals(proxy.Get("network"), "ws") {
			ws := js.Or(proxy.Get("ws-opts"), proxy.Get("wsOpts"))
			ob.Set("transport", js.Obj("type", "ws", "path", js.Or(objGet(ws, "path"), "/"), "headers", js.Or(objGet(ws, "headers"), js.NewObject())))
		}
	case "hysteria2", "hy2":
		base("hysteria2")
		ob.Set("password", js.Or(proxy.Get("password"), ""))
		subrender.ApplyHysteria2SingboxOptions(
			func(k string, v any) { ob.Set(k, sbValueToJS(v)) },
			strOr(proxy.Get("obfs")),
			strOr(proxy.Get("obfs-password")),
			strOr(proxy.Get("up")),
			strOr(proxy.Get("down")),
		)
		tls := js.Obj("enabled", true, "server_name", sniOr())
		if alpn := proxy.Get("alpn"); js.Truthy(alpn) {
			tls.Set("alpn", arrayWrap(alpn))
		}
		ob.Set("tls", tls)
	case "tuic":
		base("tuic")
		ob.Set("uuid", js.Or(proxy.Get("uuid"), ""))
		ob.Set("password", js.Or(proxy.Get("password"), ""))
		if cc := js.Or(proxy.Get("congestion-controller"), proxy.Get("congestion-control"), proxy.Get("congestion")); js.Truthy(cc) {
			ob.Set("congestion_control", cc)
		}
		if v := proxy.Get("udp-over-stream"); v != nil {
			ob.Set("udp_over_stream", js.Truthy(v))
		}
		if proxy.Get("zero-rtt-handshake") != nil || proxy.Get("reduce-rtt") != nil {
			ob.Set("zero_rtt_handshake", js.Truthy(js.Coalesce(proxy.Get("zero-rtt-handshake"), proxy.Get("reduce-rtt"))))
		}
		if v := proxy.Get("heartbeat"); js.Truthy(v) {
			ob.Set("heartbeat", s(v))
		}
		if v := proxy.Get("network"); js.Truthy(v) {
			ob.Set("network", v)
		}
		tls := js.Obj("enabled", true, "server_name", sniOr())
		if alpn := proxy.Get("alpn"); js.Truthy(alpn) {
			tls.Set("alpn", arrayWrap(alpn))
		}
		ob.Set("tls", tls)
	case "anytls":
		base("anytls")
		ob.Set("password", js.Or(proxy.Get("password"), ""))
		ob.Set("tls", js.Obj("enabled", true, "server_name", sniOr()))
	case "snell":
		w := sbSkipWarning(tag, "snell")
		return nil, &w
	case "http", "https":
		base("http")
		if v := proxy.Get("username"); js.Truthy(v) {
			ob.Set("username", v)
		}
		if v := proxy.Get("password"); js.Truthy(v) {
			ob.Set("password", v)
		}
		if typ == "https" || js.Truthy(proxy.Get("tls")) || js.Truthy(proxy.Get("sni")) || js.Truthy(proxy.Get("servername")) {
			ob.Set("tls", js.Obj("enabled", true, "server_name", sniOr(), "insecure", skipCertVerify(proxy)))
		}
	case "socks5", "socks5-tls":
		if typ == "socks5-tls" || js.Truthy(proxy.Get("tls")) {
			w := sbSkipWarning(tag, "socks5-tls")
			return nil, &w
		}
		base("socks")
		if v := proxy.Get("username"); js.Truthy(v) {
			ob.Set("username", v)
		}
		if v := proxy.Get("password"); js.Truthy(v) {
			ob.Set("password", v)
		}
	default:
		return nil, nil
	}
	if typ != "ss" && typ != "shadowsocks" {
		if skipCertVerify(proxy) {
			t := ensureTLS(ob)
			t.Set("enabled", true)
			t.Set("insecure", true)
		}
		if sni := js.Or(proxy.Get("sni"), proxy.Get("servername")); js.Truthy(sni) {
			ensureTLS(ob).Set("server_name", sni)
		}
		if fp := proxy.Get("client-fingerprint"); js.Truthy(fp) {
			ensureTLS(ob).Set("utls", js.Obj("enabled", true, "fingerprint", fp))
		}
	}
	if js.Truthy(proxy.Get("tfo")) {
		ob.Set("tcp_fast_open", true)
	}
	return ob, nil
}

// GenerateBuiltinSingboxConfig 输出 sing-box JSON 并返回兼容告警列表（复用 internal/subout.RuleImpact）。
func GenerateBuiltinSingboxConfig(nodeList string, options *js.Object) (string, []subout.RuleImpact) {
	if options == nil {
		options = js.NewObject()
	}
	ruleLevel := options.Get("ruleLevel")
	if ruleLevel == nil {
		ruleLevel = "std"
	}
	var urls []string
	for _, l := range strings.Split(cleanControlChars(nodeList), "\n") {
		if l = js.Trim(l); l != "" && !strings.HasPrefix(l, "#") {
			urls = append(urls, l)
		}
	}
	var outbounds []*js.Object
	var endpoints []*js.Object
	var nodeRefs []*js.Object
	validNodeTags := map[string]bool{"DIRECT": true}
	var warnings []subout.RuleImpact
	type entry struct {
		tag      any
		outbound *js.Object
	}
	var entries []entry
	namer := NewUniqueNamer()
	for _, p := range URLsToClashProxies(urls, options) {
		tag := namer.GetUniqueName(sanitizeSingboxName(p.Get("name")))
		p.Set("name", tag)
		if js.ToLower(s(js.Or(p.Get("type"), ""))) == "wireguard" {
			if ep := sbBuildWireGuardEndpoint(p, tag); ep != nil {
				endpoints = append(endpoints, ep)
				nodeRefs = append(nodeRefs, ep)
				validNodeTags[tag] = true
			}
			continue
		}
		ob, warn := builtinSingboxOutboundWithWarning(p)
		if warn != nil {
			warnings = append(warnings, *warn)
		}
		if ob != nil {
			outbounds = append(outbounds, ob)
			nodeRefs = append(nodeRefs, ob)
			entries = append(entries, entry{ob.Get("tag"), ob})
			validNodeTags[strOr(ob.Get("tag"))] = true
		}
	}
	levelKey := js.ToUpper(s(js.Or(ruleLevel, "std")))
	factoryLevel := levelKey
	switch levelKey {
	case "BASE", "STD", "FULL", "RELAY":
	default:
		factoryLevel = "STD"
	}
	groups := PruneProxyGroups(asObjects(PolicyGroups(factoryLevel, nodeRefs, options)), nodeRefs)
	if levelKey == "RELAY" {
		chainTags := js.Arr()
		for _, e := range entries {
			c := e.outbound.Clone()
			c.Set("tag", "🔗 链式代理 - "+s(e.tag))
			c.Set("detour", "入口节点")
			outbounds = append(outbounds, c)
			nodeRefs = append(nodeRefs, c)
			validNodeTags[strOr(c.Get("tag"))] = true
			chainTags.Push(c.Get("tag"))
		}
		var next []*js.Object
		for _, g := range groups {
			switch {
			case js.StrictEquals(g.Get("name"), "🔗 链式代理"):
				c := g.Clone()
				c.Set("type", "select")
				c.Set("proxies", chainTags)
				next = append(next, c)
			case js.StrictEquals(g.Get("name"), "落地节点"):
			default:
				next = append(next, g)
			}
		}
		groups = PruneProxyGroups(next, nodeRefs)
	}
	type pendingGroup struct {
		name       string
		typ        string
		isFallback bool
		members    *js.Array
	}
	pendingGroups := make([]pendingGroup, 0, len(groups))
	groupTags := map[string]bool{}
	dropped := map[string]bool{}
	for _, g := range groups {
		origType := js.ToLower(strOr(g.Get("type")))
		typ := subrender.SingboxGroupType(origType)
		members := js.Arr()
		for _, m := range arrayOrEmpty(g.Get("proxies")).Items {
			if isSingboxRejectPolicy(m) {
				continue
			}
			if typ == "urltest" {
				switch js.ToUpper(s(m)) {
				case "DIRECT", "PASS":
					continue
				}
			}
			members.Push(m)
		}
		name := strOr(g.Get("name"))
		groupTags[name] = true
		pendingGroups = append(pendingGroups, pendingGroup{name: name, typ: typ, isFallback: origType == "fallback", members: members})
	}
	for changed := true; changed; {
		changed = false
		for i := range pendingGroups {
			if dropped[pendingGroups[i].name] {
				continue
			}
			filtered := js.Arr()
			for _, m := range pendingGroups[i].members.Items {
				name := s(m)
				if dropped[name] {
					continue
				}
				if !validNodeTags[name] && !groupTags[name] {
					continue
				}
				filtered.Push(m)
			}
			pendingGroups[i].members = filtered
			if filtered.Len() == 0 {
				dropped[pendingGroups[i].name] = true
				changed = true
			}
		}
	}
	groupOutbounds := js.Arr()
	for _, g := range pendingGroups {
		if dropped[g.name] {
			continue
		}
		if g.isFallback {
			warnings = append(warnings, subout.RuleImpact{Name: g.name, Reason: subrender.FallbackWarningReason})
		}
		ob := js.Obj("tag", g.name, "type", g.typ, "outbounds", g.members)
		if g.typ == "urltest" {
			ob.Set("url", gstaticURL)
			ob.Set("interval", "10m")
			ob.Set("tolerance", 50.0)
		}
		groupOutbounds.Push(ob)
	}
	rawRules := GetBuiltinRules(levelKey, "singbox")
	ruleSets := js.Arr()
	for _, kv := range GetRemoteProviderDefinitions("singbox", rawRules).Entries() {
		ruleSets.Push(kv.Value)
	}
	routeRules := js.Arr(
		js.Obj("ip_cidr", strs2("127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"), "outbound", "DIRECT"),
		js.Obj("domain_suffix", strs2("localhost"), "outbound", "DIRECT"),
	)
	for _, r := range rawRules {
		if js.StrictEquals(objGet(r, "type"), "rule_set") {
			routeRules.Push(sbApplyPolicy(js.Obj("rule_set", js.Arr(objGet(r, "tag"))), objGet(r, "outbound"), dropped))
		} else if ro, ok := r.(*js.Object); ok {
			next := ro.Clone()
			if out := next.Get("outbound"); isSingboxRejectPolicy(out) || dropped[strOr(out)] {
				next.Delete("outbound")
				next.Set("action", "reject")
			}
			routeRules.Push(next)
		} else {
			routeRules.Push(r)
		}
	}
	routeRules.Push(js.Obj("domain_suffix", strs2("cn"), "outbound", "DIRECT"))
	dns := BuildSingboxDNSConfig(js.Or(options.Get("customDnsOverride"), ""), SafeDNSOptions{Mode: options.Get("dnsMode"), ProxyGroup: DNSProxyGroup})
	dropDanglingDNSDetours(dns, dropped)
	resolver := "dns-cn-1"
	if first := objGet(dns.Get("servers"), "0"); first != nil {
		resolver = strOr(js.Or(objGet(first, "tag"), "dns-cn-1"))
	}
	final := DefaultSelectGroup
	if levelKey == "RELAY" {
		final = DefaultRelayGroup
	}
	all := js.Arr(js.Obj("tag", "DIRECT", "type", "direct"))
	for _, ob := range outbounds {
		all.Push(ob)
	}
	all.Push(groupOutbounds.Items...)
	route := js.Obj("auto_detect_interface", true, "default_domain_resolver", sbDefaultDomainResolverJS(resolver))
	if isSingboxRejectPolicy(final) || dropped[final] {
		routeRules.Push(js.Obj("action", "reject"))
	} else {
		route.Set("final", final)
	}
	if ruleSets.Len() > 0 {
		route.Set("rule_set", ruleSets)
	}
	route.Set("rules", routeRules)
	config := js.Obj(
		"log", js.Obj("level", "info"),
		"dns", dns,
		"inbounds", js.Arr(js.Obj("type", "tun", "tag", "tun-in", "address", strs2("172.19.0.1/30"), "auto_route", true, "strict_route", true, "stack", "mixed")),
		"outbounds", all,
		"route", route,
	)
	if len(endpoints) > 0 {
		epArr := js.Arr()
		for _, ep := range endpoints {
			epArr.Push(ep)
		}
		config.Set("endpoints", epArr)
	}
	out, _ := js.JSONStringifyIndent(config, "  ")
	return out + "\n", warnings
}

package sub

import (
	"strings"

	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subrender"
)

// 移植自 functions/modules/subscription/template-renderers/render-singbox.js

func sanitizeTag(v any) string {
	if t := js.Trim(strOr(v)); t != "" {
		return t
	}
	return "Untitled"
}

// parsePortSB 对应 Number.parseInt(String(port), 10)，非有限值返回 nil（undefined）。
func parsePortSB(port any) any {
	n := js.ParseInt(js.ToString(port), 10)
	if js.IsFinite(n) {
		return n
	}
	return nil
}

func sbValueToJS(v any) any {
	switch x := v.(type) {
	case int:
		return float64(x)
	case []string:
		return js.StrArr(x)
	case []int:
		a := js.Arr()
		for _, n := range x {
			a.Push(float64(n))
		}
		return a
	case []any:
		a := js.Arr()
		for _, item := range x {
			a.Push(sbValueToJS(item))
		}
		return a
	case map[string]string:
		o := js.NewObject()
		for k, val := range x {
			o.Set(k, val)
		}
		return o
	case map[string]any:
		o := js.NewObject()
		for k, val := range x {
			o.Set(k, sbValueToJS(val))
		}
		return o
	default:
		return v
	}
}

func sbBuildTransportJS(spec subrender.SingboxTransportSpec) *js.Object {
	m, ok := subrender.BuildSingboxTransport(spec)
	if !ok {
		return nil
	}
	o := js.Obj("type", m["type"])
	for _, key := range []string{"path", "host", "service_name", "headers"} {
		if val, exists := m[key]; exists {
			o.Set(key, sbValueToJS(val))
		}
	}
	return o
}

func sbBuildTLSJS(cfg subrender.SingboxTLSConfig) *js.Object {
	m := subrender.BuildSingboxTLS(cfg)
	o := js.Obj("enabled", m["enabled"], "server_name", m["server_name"])
	for _, key := range []string{"alpn", "insecure", "certificate_public_key_sha256"} {
		if val, exists := m[key]; exists {
			o.Set(key, sbValueToJS(val))
		}
	}
	if utls, ok := m["utls"].(map[string]any); ok {
		o.Set("utls", js.Obj("enabled", utls["enabled"], "fingerprint", utls["fingerprint"]))
	}
	if r, ok := m["reality"].(map[string]any); ok {
		ro := js.Obj("enabled", r["enabled"], "public_key", r["public_key"], "short_id", r["short_id"])
		if sx, exists := r["spider_x"]; exists {
			ro.Set("spider_x", sx)
		}
		o.Set("reality", ro)
	}
	return o
}

func sbDefaultDomainResolverJS(tag string) *js.Object {
	m := subrender.SingboxDefaultDomainResolver(tag)
	return js.Obj("server", m["server"])
}

func sbTLS(proxy *js.Object, server any) *js.Object {
	return js.Obj("enabled", true, "server_name", js.Coalesce(proxy.Get("servername"), proxy.Get("sni"), server), "insecure", skipCertVerify(proxy))
}

func arrayWrap(v any) *js.Array {
	if a, ok := v.(*js.Array); ok {
		return a
	}
	return js.Arr(v)
}

func sbSkipWarning(tag, reason string) subout.RuleImpact {
	return subout.RuleImpact{Name: tag, Reason: "sing-box 不支持 " + reason + "，已跳过该节点"}
}

func sbBuildOutboundWithWarning(proxy *js.Object) (any, *subout.RuleImpact) {
	if proxy == nil || !js.Truthy(proxy.Get("server")) || !js.Truthy(proxy.Get("port")) {
		return nil, nil
	}
	typ := js.ToLower(strOr(proxy.Get("type")))
	tag := sanitizeTag(proxy.Get("name"))
	server := proxy.Get("server")
	serverPort := parsePortSB(proxy.Get("port"))
	if !js.Truthy(serverPort) {
		return nil, nil
	}
	if typ == "snell" {
		w := sbSkipWarning(tag, "snell")
		return nil, &w
	}
	if js.StrictEquals(js.ToLower(strOr(proxy.Get("network"))), "xhttp") {
		w := sbSkipWarning(tag, "xhttp")
		return nil, &w
	}
	hasTLSHint := js.Truthy(proxy.Get("tls")) || js.Truthy(proxy.Get("sni")) || js.Truthy(proxy.Get("servername"))
	switch typ {
	case "http", "https":
		ob := js.Obj("tag", tag, "type", "http", "server", server, "server_port", serverPort,
			"username", js.Or(proxy.Get("username"), nil), "password", js.Or(proxy.Get("password"), nil))
		if !js.Truthy(proxy.Get("username")) {
			ob.Set("username", nil)
		}
		if !js.Truthy(proxy.Get("password")) {
			ob.Set("password", nil)
		}
		if typ == "https" || hasTLSHint {
			ob.Set("tls", sbTLS(proxy, server))
		}
		return ob, nil
	case "trojan":
		return js.Obj("tag", tag, "type", "trojan", "server", server, "server_port", serverPort,
			"password", js.Or(proxy.Get("password"), ""), "tls", sbTLS(proxy, server)), nil
	case "ss", "shadowsocks":
		ob := js.Obj("tag", tag, "type", "shadowsocks", "server", server, "server_port", serverPort,
			"method", js.Or(proxy.Get("cipher"), "aes-128-gcm"), "password", js.Or(proxy.Get("password"), ""))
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
		return ob, nil
	case "vmess":
		alterID := 0.0
		if n := js.ToNumber(proxy.Get("alterId")); js.IsFinite(n) {
			alterID = n
		}
		ob := js.Obj("tag", tag, "type", "vmess", "server", server, "server_port", serverPort, "uuid", js.Or(proxy.Get("uuid"), ""),
			"security", js.Or(proxy.Get("cipher"), "auto"), "alter_id", alterID)
		network := js.ToLower(strOr(proxy.Get("network")))
		switch network {
		case "ws":
			ws := js.Or(proxy.Get("ws-opts"), proxy.Get("wsOpts"))
			tr := sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:           "ws",
				Path:           s(js.Or(objGet(ws, "path"), "/")),
				AlwaysSendPath: true,
				AlwaysSendHdrs: true,
			})
			tr.Set("headers", js.Or(objGet(ws, "headers"), js.NewObject()))
			ob.Set("transport", tr)
		case "grpc":
			g := js.Or(proxy.Get("grpc-opts"), proxy.Get("grpcOpts"))
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:        "grpc",
				ServiceName: s(js.Or(objGet(g, "grpc-service-name"), objGet(g, "serviceName"), "grpc")),
			}))
		case "httpupgrade":
			h := js.Or(proxy.Get("httpupgrade-opts"), proxy.Get("httpupgradeOpts"))
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:           "httpupgrade",
				Path:           s(js.Or(objGet(h, "path"), "/")),
				Host:           strOr(objGet(h, "host")),
				AlwaysSendPath: true,
			}))
			if !js.Truthy(objGet(h, "host")) {
				ob.Get("transport").(*js.Object).Set("host", "")
			}
		case "h2", "http", "quic":
			w := sbSkipWarning(tag, network)
			return nil, &w
		}
		if hasTLSHint {
			tls := sbTLS(proxy, server)
			if alpn := proxy.Get("alpn"); js.Truthy(alpn) {
				tls.Set("alpn", arrayWrap(alpn))
			}
			ob.Set("tls", tls)
		}
		return ob, nil
	case "vless":
		ob := js.Obj("tag", tag, "type", "vless", "server", server, "server_port", serverPort, "uuid", js.Or(proxy.Get("uuid"), ""))
		if v := proxy.Get("flow"); js.Truthy(v) {
			ob.Set("flow", v)
		}
		network := js.ToLower(strOr(proxy.Get("network")))
		switch network {
		case "ws":
			ws := js.Or(proxy.Get("ws-opts"), proxy.Get("wsOpts"))
			tr := sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:           "ws",
				Path:           s(js.Or(objGet(ws, "path"), "/")),
				AlwaysSendPath: true,
				AlwaysSendHdrs: true,
			})
			tr.Set("headers", js.Or(objGet(ws, "headers"), js.NewObject()))
			ob.Set("transport", tr)
		case "grpc":
			g := js.Or(proxy.Get("grpc-opts"), proxy.Get("grpcOpts"))
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:        "grpc",
				ServiceName: s(js.Or(objGet(g, "grpc-service-name"), objGet(g, "serviceName"), "grpc")),
			}))
		case "httpupgrade":
			h := js.Or(proxy.Get("httpupgrade-opts"), proxy.Get("httpupgradeOpts"))
			ob.Set("transport", sbBuildTransportJS(subrender.SingboxTransportSpec{
				Type:           "httpupgrade",
				Path:           s(js.Or(objGet(h, "path"), "/")),
				Host:           strOr(objGet(h, "host")),
				AlwaysSendPath: true,
			}))
			if !js.Truthy(objGet(h, "host")) {
				ob.Get("transport").(*js.Object).Set("host", "")
			}
		}
		if hasTLSHint {
			tlsCfg := subrender.SingboxTLSConfig{
				ServerName:  s(js.Coalesce(proxy.Get("servername"), proxy.Get("sni"), server)),
				Insecure:    skipCertVerify(proxy),
				Fingerprint: strOr(js.Or(proxy.Get("client-fingerprint"), proxy.Get("clientFingerprint"), proxy.Get("fp"))),
			}
			if ro := js.Or(proxy.Get("reality-opts"), proxy.Get("realityOpts")); js.Truthy(ro) {
				tlsCfg.Reality = &subrender.SingboxRealityConfig{
					PublicKey: s(js.Or(objGet(ro, "public-key"), objGet(ro, "publicKey"), "")),
					ShortID:   s(js.Or(objGet(ro, "short-id"), objGet(ro, "shortId"), "")),
					SpiderX:   strOr(js.Or(objGet(ro, "spider-x"), objGet(ro, "spiderX"))),
				}
			}
			ob.Set("tls", sbBuildTLSJS(tlsCfg))
		}
		return ob, nil
	case "hysteria2", "hy2":
		ob := js.Obj("tag", tag, "type", "hysteria2", "server", server, "server_port", serverPort,
			"password", js.Or(proxy.Get("password"), ""))
		subrender.ApplyHysteria2SingboxOptions(
			func(k string, v any) { ob.Set(k, sbValueToJS(v)) },
			strOr(proxy.Get("obfs")),
			strOr(proxy.Get("obfs-password")),
			strOr(proxy.Get("up")),
			strOr(proxy.Get("down")),
		)
		tls := sbTLS(proxy, server)
		if alpn := proxy.Get("alpn"); js.Truthy(alpn) {
			tls.Set("alpn", arrayWrap(alpn))
		}
		ob.Set("tls", tls)
		return ob, nil
	case "tuic":
		ob := js.Obj("tag", tag, "type", "tuic", "server", server, "server_port", serverPort, "uuid", js.Or(proxy.Get("uuid"), ""),
			"password", js.Or(proxy.Get("password"), ""), "tls", sbTLS(proxy, server))
		if alpn := proxy.Get("alpn"); js.Truthy(alpn) {
			ob.Get("tls").(*js.Object).Set("alpn", arrayWrap(alpn))
		}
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
		return ob, nil
	}
	return nil, nil
}

func isSingboxRejectPolicy(v any) bool {
	switch js.ToUpper(js.Trim(strOr(v))) {
	case "REJECT", "REJECT-DROP":
		return true
	}
	return false
}

// sbBuildWireGuardEndpoint 按 sing-box 1.11+ 的 endpoints 格式构建 WireGuard，复用 internal/subrender。
func sbBuildWireGuardEndpoint(proxy *js.Object, tag string) *js.Object {
	if proxy == nil {
		return nil
	}
	server := proxy.Get("server")
	port := parsePortSB(proxy.Get("port"))
	if !js.Truthy(server) || !js.Truthy(port) {
		return nil
	}
	var addresses []string
	seenAddr := map[string]bool{}
	addAddr := func(v any) {
		if a := subrender.NormalizeCIDRAddr(strOr(v)); a != "" && !seenAddr[a] {
			seenAddr[a] = true
			addresses = append(addresses, a)
		}
	}
	if ip := proxy.Get("ip"); js.IsArray(ip) {
		for _, item := range ip.(*js.Array).Items {
			addAddr(item)
		}
	} else if js.Truthy(ip) {
		addAddr(ip)
	}
	if ipv6 := proxy.Get("ipv6"); js.IsArray(ipv6) {
		for _, item := range ipv6.(*js.Array).Items {
			addAddr(item)
		}
	} else if js.Truthy(ipv6) {
		addAddr(ipv6)
	}
	var allowed []string
	if a := proxy.Get("allowed-ips"); js.IsArray(a) && a.(*js.Array).Len() > 0 {
		for _, item := range a.(*js.Array).Items {
			allowed = append(allowed, strOr(item))
		}
	}
	var reserved []int
	if res := proxy.Get("reserved"); js.IsArray(res) && res.(*js.Array).Len() > 0 {
		for _, item := range res.(*js.Array).Items {
			if n := js.ToNumber(item); js.IsFinite(n) {
				reserved = append(reserved, int(n))
			}
		}
	}
	keepalive := 0
	if ka := js.ToNumber(js.Or(proxy.Get("persistent-keepalive"), proxy.Get("keepalive"))); js.IsFinite(ka) && ka > 0 {
		keepalive = int(ka)
	}
	mtu := 0
	if m := js.ToNumber(proxy.Get("mtu")); js.IsFinite(m) && m > 0 {
		mtu = int(m)
	}
	ep := subrender.BuildSingboxWireGuardEndpoint(subrender.SingboxWireGuardEndpointSpec{
		Tag:          tag,
		Server:       strOr(server),
		Port:         port,
		Address:      addresses,
		PrivateKey:   strOr(js.Or(proxy.Get("private-key"), "")),
		PublicKey:    strOr(js.Or(proxy.Get("public-key"), "")),
		PresharedKey: strOr(js.Or(proxy.Get("preshared-key"), proxy.Get("pre-shared-key"))),
		AllowedIPs:   allowed,
		Reserved:     reserved,
		MTU:          mtu,
		Keepalive:    keepalive,
	})
	return sbValueToJS(ep).(*js.Object)
}

func dropDanglingDNSDetours(dns *js.Object, dropped map[string]bool) {
	if len(dropped) == 0 || dns == nil {
		return
	}
	servers, ok := dns.Get("servers").(*js.Array)
	if !ok {
		return
	}
	for _, item := range servers.Items {
		so, ok := item.(*js.Object)
		if !ok {
			continue
		}
		if d := strOr(so.Get("detour")); d != "" && dropped[d] {
			so.Delete("detour")
		}
	}
}

func mapSingboxGroupType(t any) string {
	return subrender.SingboxGroupType(strOr(t))
}

// sbGroupOutbounds 构建 sing-box 策略组：统一剔除 REJECT / REJECT-DROP 成员与不存在的引用（与 internal/subout 口径一致），
// 将 fallback 降级为 urltest 并记录告警，仅在 selector 上写 default，并级联移除变空的分组。
func sbGroupOutbounds(groups []*js.Object, validNodeTags map[string]bool) ([]any, map[string]bool, []subout.RuleImpact) {
	type pending struct {
		tag        string
		mapped     string
		isFallback bool
		options    any
		members    *js.Array
	}
	list := make([]pending, 0, len(groups))
	groupTags := map[string]bool{}
	dropped := map[string]bool{}
	for _, g := range groups {
		tag := sanitizeTag(g.Get("name"))
		origType := js.ToLower(strOr(g.Get("type")))
		mapped := mapSingboxGroupType(origType)
		raw := truthyItems(arrayOrEmpty(g.Get("members")))
		members := js.Arr()
		for _, m := range raw {
			if isSingboxRejectPolicy(m) {
				continue
			}
			if mapped == "urltest" {
				switch js.ToUpper(s(m)) {
				case "DIRECT", "PASS":
					continue
				}
			}
			members.Push(m)
		}
		groupTags[tag] = true
		list = append(list, pending{
			tag:        tag,
			mapped:     mapped,
			isFallback: origType == "fallback",
			options:    g.Get("options"),
			members:    members,
		})
	}
	for changed := true; changed; {
		changed = false
		for i := range list {
			if dropped[list[i].tag] {
				continue
			}
			filtered := js.Arr()
			for _, m := range list[i].members.Items {
				name := s(m)
				if dropped[name] {
					continue
				}
				if !validNodeTags[name] && !groupTags[name] {
					continue
				}
				filtered.Push(m)
			}
			list[i].members = filtered
			if filtered.Len() == 0 {
				dropped[list[i].tag] = true
				changed = true
			}
		}
	}
	var out []any
	var warnings []subout.RuleImpact
	for _, g := range list {
		if dropped[g.tag] {
			continue
		}
		if g.isFallback {
			warnings = append(warnings, subout.RuleImpact{Name: g.tag, Reason: subrender.FallbackWarningReason})
		}
		ob := js.Obj("tag", g.tag, "type", g.mapped, "outbounds", g.members)
		if g.mapped == "urltest" {
			ob.Set("url", js.Or(objGet(g.options, "url"), gstaticURL))
			ob.Set("interval", s(js.Or(objGet(g.options, "interval"), 300.0))+"s")
		} else if g.members.Len() > 0 {
			ob.Set("default", g.members.At(0))
		}
		out = append(out, ob)
	}
	return out, dropped, warnings
}

func sbApplyPolicy(obj *js.Object, policy any, dropped map[string]bool) *js.Object {
	if isSingboxRejectPolicy(policy) || dropped[strOr(policy)] {
		obj.Set("action", "reject")
	} else {
		obj.Set("outbound", policy)
	}
	return obj
}

func mapRuleToSingbox(rule *js.Object, dropped map[string]bool) any {
	typ := js.ToLower(strOr(rule.Get("type")))
	policy := rule.Get("policy")
	switch typ {
	case "geoip":
		if !isGeoIPCN(rule.Get("value")) {
			return nil
		}
		return sbApplyPolicy(js.Obj("rule_set", js.Arr(subout.GeoIPCNRuleSetTag)), policy, dropped)
	case "match", "final":
		return sbApplyPolicy(js.NewObject(), policy, dropped)
	case "domain-suffix":
		return sbApplyPolicy(js.Obj("domain_suffix", js.Arr(rule.Get("value"))), policy, dropped)
	case "domain-keyword":
		return sbApplyPolicy(js.Obj("domain_keyword", js.Arr(rule.Get("value"))), policy, dropped)
	}
	return nil
}

// RenderSingboxFromTemplateModel 按统一模板模型输出 sing-box JSON（仅使用内嵌 geoip-cn，不输出远程 rule_set、download_detour、block 出站或旧式 wireguard 出站，ADR 0079），
// 并返回兼容告警列表（复用 internal/subout.RuleImpact）。
func RenderSingboxFromTemplateModel(modelVal any, options *js.Object) (string, []subout.RuleImpact) {
	model := NormalizeUnifiedTemplateModel(modelVal)
	proxies := modelProxies(model, options)
	outbounds := js.Arr(js.Obj("tag", "DIRECT", "type", "direct"))
	endpoints := js.Arr()
	validNodeTags := map[string]bool{"DIRECT": true}
	var warnings []subout.RuleImpact
	for _, p := range proxies {
		if p != nil && js.ToLower(strOr(p.Get("type"))) == "wireguard" {
			tag := sanitizeTag(p.Get("name"))
			if ep := sbBuildWireGuardEndpoint(p, tag); ep != nil {
				endpoints.Push(ep)
				validNodeTags[tag] = true
			}
			continue
		}
		ob, warn := sbBuildOutboundWithWarning(p)
		if warn != nil {
			warnings = append(warnings, *warn)
		}
		if ob != nil {
			outbounds.Push(ob)
			validNodeTags[strOr(objGet(ob, "tag"))] = true
		}
	}
	groupOutbounds, dropped, groupWarnings := sbGroupOutbounds(groupsWithMembers(model), validNodeTags)
	warnings = append(warnings, groupWarnings...)
	outbounds.Push(groupOutbounds...)
	rules := arrayOrEmpty(model.Get("rules")).Items
	routeRules := js.Arr()
	needGeoIPCN := false
	for _, r := range rules {
		if m := mapRuleToSingbox(objOrEmpty(r), dropped); m != nil {
			if objGet(m, "rule_set") != nil {
				needGeoIPCN = true
			}
			routeRules.Push(m)
		}
	}
	defaultOutbound := any("DIRECT")
	for _, g := range arrayOrEmpty(model.Get("groups")).Items {
		name := objGet(g, "name")
		if !js.StrictEquals(name, DNSProxyGroup) {
			defaultOutbound = js.Or(name, "DIRECT")
			break
		}
	}
	settings := model.Get("settings")
	dns := BuildSingboxDNSConfig(objGet(settings, "customDnsOverride"), SafeDNSOptions{Mode: objGet(settings, "dnsMode"), ProxyGroup: DNSProxyGroup})
	dropDanglingDNSDetours(dns, dropped)
	resolver := "dns-cn-1"
	if first := objGet(dns.Get("servers"), "0"); first != nil {
		resolver = strOr(js.Or(objGet(first, "tag"), "dns-cn-1"))
	}
	route := js.Obj("auto_detect_interface", true, "default_domain_resolver", sbDefaultDomainResolverJS(resolver))
	if isSingboxRejectPolicy(defaultOutbound) || dropped[strOr(defaultOutbound)] {
		if routeRules.Len() == 0 || !isCatchAllRejectRule(routeRules.At(routeRules.Len()-1)) {
			routeRules.Push(js.Obj("action", "reject"))
		}
	} else {
		route.Set("final", defaultOutbound)
	}
	if needGeoIPCN {
		route.Set("rule_set", js.Arr(inlineGeoIPCNRuleSetJS()))
	}
	route.Set("rules", routeRules)
	config := js.Obj(
		"log", js.Obj("level", "info"),
		"dns", dns,
		"inbounds", js.Arr(js.Obj("type", "tun", "tag", "tun-in", "address", strs2("172.19.0.1/30"), "auto_route", true, "strict_route", true, "stack", "mixed")),
		"outbounds", outbounds,
		"route", route,
	)
	if endpoints.Len() > 0 {
		config.Set("endpoints", endpoints)
	}
	out, _ := js.JSONStringifyIndent(config, "  ")
	return out + "\n", warnings
}

func isCatchAllRejectRule(v any) bool {
	o, ok := v.(*js.Object)
	if !ok {
		return false
	}
	return len(o.Entries()) == 1 && js.StrictEquals(o.Get("action"), "reject")
}

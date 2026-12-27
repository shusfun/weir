package kernelconf

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/packages/contracts"
)

const shaperLoopback = "127.0.0.1"

// applyExitShapers 把声明了准入计划的 SOCKS5 出站改连本机回环准入端口。用户名、密码与
// UDP over TCP 原样保留：SOCKS5 认证仍由内核与上游完成，准入器只做 TCP 建连准入与转发。
// 计划指向的出站必须存在、是 socks 且上游地址与计划一致，否则说明中心编排出错，整份配置拒绝生成。
func applyExitShapers(cfg contracts.GateConfig) (contracts.GateConfig, error) {
	if len(cfg.ExitShapers) == 0 {
		return cfg, nil
	}
	if err := contracts.ValidateExitShapers(cfg.ExitShapers); err != nil {
		return cfg, err
	}
	specs := make(map[string]contracts.ExitShaperSpec, len(cfg.ExitShapers))
	for _, s := range cfg.ExitShapers {
		specs[s.OutboundTag] = s
	}
	next := cfg
	next.Outbounds = append([]contracts.Outbound(nil), cfg.Outbounds...)
	found := map[string]bool{}
	for i, o := range next.Outbounds {
		s, ok := specs[o.Tag]
		if !ok {
			continue
		}
		if o.Protocol != "socks" {
			return cfg, fmt.Errorf("exit shaper %q targets a %s outbound; only socks is supported", o.Tag, o.Protocol)
		}
		if o.ClientOnly {
			return cfg, fmt.Errorf("exit shaper %q targets a client-only outbound", o.Tag)
		}
		if !strings.EqualFold(strings.Trim(o.Address, "[]"), strings.Trim(s.UpstreamAddr, "[]")) || o.Port != s.UpstreamPort {
			return cfg, fmt.Errorf("exit shaper %q upstream does not match its outbound", o.Tag)
		}
		o.Address, o.Port = shaperLoopback, s.ListenPort
		if len(o.Client) > 0 {
			o.Client = maps.Clone(o.Client)
			o.Client["server"], o.Client["port"] = shaperLoopback, s.ListenPort
		}
		next.Outbounds[i] = o
		found[o.Tag] = true
	}
	for tag := range specs {
		if !found[tag] {
			return cfg, fmt.Errorf("exit shaper %q has no matching outbound", tag)
		}
	}
	return next, nil
}

// shaperUpstreams 记下被限流上游的「地址|端口|用户名」，供生成后复核是否有出站绕过准入器。
// 带用户名区分：同一台 SOCKS5 服务上未限流的另一个账号不算绕过。
func shaperUpstreams(orig contracts.GateConfig) map[string]bool {
	if len(orig.ExitShapers) == 0 {
		return nil
	}
	tags := map[string]bool{}
	for _, s := range orig.ExitShapers {
		tags[s.OutboundTag] = true
	}
	out := map[string]bool{}
	for _, o := range orig.Outbounds {
		if tags[o.Tag] {
			out[endpointKey(o.Address, o.Port)+"|"+o.Username] = true
		}
	}
	return out
}

// checkShaperPorts 拒绝与入站、统计、桥接、观测、EdgeFront 端口冲突的准入端口。
func checkShaperPorts(specs []contracts.ExitShaperSpec, ports map[int]bool, stats ...int) error {
	for _, p := range contracts.ExitShaperPorts(specs) {
		if ports[p] {
			return fmt.Errorf("exit shaper port %d conflicts with another listener", p)
		}
		for _, sp := range stats {
			if sp == p {
				return fmt.Errorf("exit shaper port %d conflicts with a stats port", p)
			}
		}
	}
	return nil
}

// shapedKernelTags 返回某内核配置里应当连准入端口的出站（按生成后的内核标签）及其端口。
// 已交给桥接的出站改连桥接端口，由桥接内核里的目标出站经准入器出去，不在此列。
func shapedKernelTags(kernel string, kernelCfg contracts.GateConfig) map[string]int {
	if len(kernelCfg.ExitShapers) == 0 {
		return nil
	}
	ports := make(map[string]int, len(kernelCfg.ExitShapers))
	for _, s := range kernelCfg.ExitShapers {
		ports[s.OutboundTag] = s.ListenPort
	}
	out := map[string]int{}
	for _, o := range kernelCfg.Outbounds {
		if port, ok := ports[o.Tag]; ok && o.Address == shaperLoopback && o.Port == port {
			out[model.GeneratedOutboundTag(kernel, o.ID, o.Tag)] = port
		}
	}
	return out
}

// enforceExitShapers 在生成后的内核配置上复核：expected 里的出站只连 127.0.0.1:<ListenPort>，
// 且任何出站都不得以同一账号直连被限流的上游（例如桥接目标或驱动模板绕过改写）。
func enforceExitShapers(kernel string, body []byte, expected map[string]int, upstreams map[string]bool) error {
	if len(upstreams) == 0 || len(body) == 0 {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return err
	}
	type hop struct {
		tag, typ, server, user string
		port                   int
	}
	var hops []hop
	switch kernel {
	case "sing-box":
		list, _ := root["outbounds"].([]any)
		for _, raw := range list {
			o, _ := raw.(map[string]any)
			tag, _ := o["tag"].(string)
			typ, _ := o["type"].(string)
			server, _ := o["server"].(string)
			user, _ := o["username"].(string)
			port, _ := num(o["server_port"])
			hops = append(hops, hop{tag, typ, server, user, port})
		}
	case "xray":
		list, _ := root["outbounds"].([]any)
		for _, raw := range list {
			o, _ := raw.(map[string]any)
			tag, _ := o["tag"].(string)
			typ, _ := o["protocol"].(string)
			settings, _ := o["settings"].(map[string]any)
			// Xray 26.x 的 socks 出站把 address/port/user 放在 settings 顶层，旧版放在 settings.servers。
			if addr, ok := settings["address"].(string); ok {
				port, _ := num(settings["port"])
				user, _ := settings["user"].(string)
				hops = append(hops, hop{tag, typ, addr, user, port})
				continue
			}
			servers, _ := settings["servers"].([]any)
			if len(servers) == 0 {
				hops = append(hops, hop{tag: tag, typ: typ})
			}
			for _, sv := range servers {
				srv, _ := sv.(map[string]any)
				addr, _ := srv["address"].(string)
				port, _ := num(srv["port"])
				user := ""
				if users, _ := srv["users"].([]any); len(users) > 0 {
					u, _ := users[0].(map[string]any)
					user, _ = u["user"].(string)
				}
				hops = append(hops, hop{tag, typ, addr, user, port})
			}
		}
	case "mihomo":
		list, _ := root["proxies"].([]any)
		for _, raw := range list {
			o, _ := raw.(map[string]any)
			tag, _ := o["name"].(string)
			typ, _ := o["type"].(string)
			server, _ := o["server"].(string)
			user, _ := o["username"].(string)
			port, _ := num(o["port"])
			hops = append(hops, hop{tag, typ, server, user, port})
		}
	default:
		return nil
	}
	for _, h := range hops {
		if want, ok := expected[h.tag]; ok {
			if h.typ != "socks" && h.typ != "socks5" {
				return fmt.Errorf("exit shaper outbound %q rendered as %q", h.tag, h.typ)
			}
			if h.server != shaperLoopback || h.port != want {
				return fmt.Errorf("exit shaper outbound %q must dial %s:%d", h.tag, shaperLoopback, want)
			}
			continue
		}
		if h.server != "" && upstreams[endpointKey(h.server, h.port)+"|"+h.user] {
			return fmt.Errorf("outbound %q bypasses the exit shaper of its upstream", h.tag)
		}
	}
	return nil
}

func endpointKey(host string, port int) string {
	return strings.ToLower(strings.Trim(host, "[]")) + "|" + fmt.Sprint(port)
}

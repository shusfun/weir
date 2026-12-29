// Package kernelconf 把中心下发的 GateConfig 按内核驱动生成为 Xray / sing-box 的配置文件。
// 中心和 Gate 使用同一份代码：中心用于预览与检查，Gate 用于实际应用（可离线重建）。
// 配置怎么写由驱动 YAML 决定（driver.go、tmpl.go）；引擎只负责变量（view.go）与生成后的强制检查。
package kernelconf

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/packages/contracts"
)

// Options 控制生成过程。Exhausted 是本 Gate 上额度已用尽的用户键集合。
type Options struct {
	CertDir   string
	Now       time.Time
	Exhausted map[string]bool
}

// Output 是生成结果；某个内核没有需要运行的入站时对应字段为 nil。Args 是各内核的运行与自检参数（来自驱动）。
type Output struct {
	Xray    []byte
	Singbox []byte
	Mihomo  []byte
	Args    map[string]KernelArgs
}

// KernelArgs 是一个内核的运行与自检参数（{config} 待替换）。
type KernelArgs struct {
	Run   []string `json:"run"`
	Check []string `json:"check"`
}

// DriverFor 解析 GateConfig 里某内核的驱动（已在中心展开）。
func DriverFor(cfg contracts.GateConfig, kernel string) (*Driver, error) {
	text, ok := cfg.Drivers[kernel]
	if !ok || text == "" {
		return nil, nil
	}
	d, err := ParseDriver(text)
	if err != nil {
		return nil, err
	}
	if d.Kernel != kernel {
		return nil, fmt.Errorf("driver for %s declares kernel %s", kernel, d.Kernel)
	}
	return &d, nil
}

// Build 生成两个内核的配置：先按驱动检查每个入站组合，再渲染驱动模板，最后做强制检查。
func Build(cfg contracts.GateConfig, opt Options) (Output, error) {
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	out := Output{Args: map[string]KernelArgs{}}
	upstreams := shaperUpstreams(cfg)
	cfg, err := applyExitShapers(cfg)
	if err != nil {
		return out, err
	}
	origCfg := cfg
	cfg, groups, err := expandGroups(cfg)
	if err != nil {
		return out, err
	}
	groupTagByID := make(map[int64]string, len(groups))
	for _, o := range origCfg.Outbounds {
		if o.Protocol == "group" {
			groupTagByID[o.ID] = o.Tag
		}
	}
	bridges, err := bridgeViews(cfg)
	if err != nil {
		return out, err
	}
	efPlan, err := parseEdgeFrontPlan(cfg, bridges)
	if err != nil {
		return out, err
	}
	inbounds, tagToID, keyToCred, err := toInbounds(cfg, opt)
	if err != nil {
		return out, err
	}
	inbounds, edgeBackends, err := applyEdgeFrontInbounds(inbounds, cfg.Inbounds, efPlan)
	if err != nil {
		return out, err
	}
	outbounds, outByTag, err := toOutbounds(cfg)
	if err != nil {
		return out, err
	}
	routes, err := toRoutes(cfg, tagToID, keyToCred, outByTag)
	if err != nil {
		return out, err
	}
	var xrayIn, singIn []model.Inbound
	for _, in := range inbounds {
		switch in.Core {
		case "xray":
			xrayIn = append(xrayIn, in)
		case "sing-box":
			// sing-box 不接受没有用户的入站；该入站此刻没有有效凭据时跳过。
			if len(in.Clients) > 0 {
				singIn = append(singIn, in)
			}
		default:
			return out, fmt.Errorf("inbound %d: unknown kernel %q", in.ID, in.Core)
		}
	}
	ports := map[int]bool{}
	for _, in := range cfg.Inbounds {
		if spec, ok := efPlan.byNode[in.ID]; ok {
			ports[spec.BackendPort] = true
		} else {
			ports[in.Port] = true
		}
	}
	for p := range edgeBackends {
		ports[p] = true
	}
	for _, b := range bridges {
		ports[b.plan.Port] = true
	}
	for engine, o := range cfg.Observers {
		if engine != "sing-box" && engine != "mihomo" {
			return out, errors.New("unknown observer engine")
		}
		if ports[o.Port] || o.Port == cfg.Ports.XrayStats || o.Port == cfg.Ports.SingboxStats {
			return out, errors.New("native observer port conflict")
		}
		ports[o.Port] = true
	}
	if err = checkShaperPorts(cfg.ExitShapers, ports, cfg.Ports.XrayStats, cfg.Ports.SingboxStats); err != nil {
		return out, err
	}
	for _, k := range []struct {
		name string
		list []model.Inbound
	}{{"xray", xrayIn}, {"sing-box", singIn}} {
		kernel, list := k.name, k.list
		helper := false
		for _, b := range bridges {
			helper = helper || (kernel == "sing-box" && b.plan.Kernel == kernel)
		}
		if len(list) == 0 && !helper {
			continue
		}
		d, err := DriverFor(cfg, kernel)
		if err != nil {
			return out, err
		}
		if d == nil {
			return out, fmt.Errorf("%s 没有驱动，无法生成配置", kernel)
		}
		for _, in := range list {
			if in.TCPOnly && (kernel != "sing-box" || in.Protocol != "shadowsocks" || !d.Has("udp-over-tcp")) {
				return out, errors.New("TCP-only internal inbound unsupported by driver")
			}
			if err := d.Allows(in.Protocol, in.Network, in.Security); err != nil {
				return out, fmt.Errorf("inbound %d: %w", in.ID, err)
			}
		}
		stats := cfg.Ports.XrayStats
		if kernel == "sing-box" {
			stats = cfg.Ports.SingboxStats
		}
		if stats <= 0 {
			return out, fmt.Errorf("%s stats port not allocated", kernel)
		}
		var kernelRefs map[string]bool
		if len(list) > 0 && len(origCfg.Routes) > 0 {
			kernelRefs = ReferencedOutboundTags(origCfg, kernel)
		}
		kernelCfg := cfg
		if len(bridges) > 0 {
			kernelCfg = bridgedConfig(cfg, kernel, bridges)
		}
		rawOutByTag := make(map[string]contracts.Outbound, len(kernelCfg.Outbounds))
		for _, co := range kernelCfg.Outbounds {
			rawOutByTag[co.Tag] = co
		}
		kernelOutbounds := outbounds
		if len(bridges) > 0 {
			kernelOutbounds, _, err = toOutbounds(kernelCfg)
			if err != nil {
				return out, err
			}
		}
		droppedOutIDs := map[int64]bool{}
		// No public sing-box inbound means only the explicit helper routes apply.
		kernelRoutes := routes
		if len(list) == 0 {
			kernelRoutes = nil
			kernelOutbounds = outbounds[:1]
		} else if kernelRefs != nil {
			filtered := make([]model.Outbound, 0, len(kernelOutbounds))
			for _, o := range kernelOutbounds {
				if o.ID != directID && !kernelRefs[o.Tag] {
					if co, ok := rawOutByTag[o.Tag]; ok && co.Protocol != "blackhole" && co.Protocol != "freedom" {
						uot := model.ParseOutboundSettings(o.SettingsJSON).UDPOverTCP && (kernel != "sing-box" || !d.Has("udp-over-tcp"))
						unsupported := co.ClientOnly || !model.OutboundSupportsCore(model.Outbound{Protocol: co.Protocol}, kernel)
						if uot || unsupported {
							droppedOutIDs[o.ID] = true
							continue
						}
					}
				}
				filtered = append(filtered, o)
			}
			kernelOutbounds = filtered
		}
		kernelGroups := groups
		if len(list) == 0 {
			kernelGroups = nil
		} else if len(droppedOutIDs) > 0 && len(groups) > 0 {
			filtered := make([]group, 0, len(groups))
			for _, g := range groups {
				if !kernelRefs[groupTagByID[g.id]] {
					hasDropped := false
					for _, mid := range g.members {
						if droppedOutIDs[mid] {
							hasDropped = true
							break
						}
					}
					if hasDropped {
						continue
					}
				}
				filtered = append(filtered, g)
			}
			kernelGroups = filtered
		}
		if len(kernelGroups) > 0 {
			need := []string{"balancer", "observatory"}
			if kernel == "sing-box" {
				need = []string{"urltest"}
			}
			for _, f := range need {
				if !d.Has(f) {
					return out, fmt.Errorf("%s %s 不支持出口自动切换（驱动没有 %s）", kernel, d.MinVersion, f)
				}
			}
		}
		for _, o := range kernelOutbounds {
			if model.ParseOutboundSettings(o.SettingsJSON).UDPOverTCP && (kernel != "sing-box" || !d.Has("udp-over-tcp")) {
				return out, errors.New("UDP over TCP unsupported by driver")
			}
		}
		v, err := buildView(kernel, list, kernelOutbounds, kernelRoutes, kernelGroups)
		if err != nil {
			return out, err
		}
		if kernel == "sing-box" {
			if err = appendSingboxBridges(&v, bridges); err != nil {
				return out, err
			}
		}
		v.Observer, err = observerVars(*d, cfg.Observers[kernel])
		if err != nil {
			return out, err
		}
		body, err := renderWithEdgeBackends(*d, v, stats, ports, edgeBackends, opt)
		if err != nil {
			return out, err
		}
		if err = validateObserverPlan(body, kernel, cfg.Observers[kernel]); err != nil {
			return out, err
		}
		if kernel == "sing-box" && helper {
			if err = validateBridgeListeners(body, bridges); err != nil {
				return out, err
			}
		}
		if cfg.Meta != nil && cfg.Meta["dns"] == "doh" {
			version := ""
			if cfg.Kernels != nil {
				version = cfg.Kernels[kernel].Version
			}
			body, err = withDNS(body, kernel, version, cfg.Meta["direct_ipv4"] != "0")
			if err != nil {
				return out, err
			}
		}
		var reject []string
		for _, in := range cfg.Inbounds {
			if in.Kernel == kernel && in.Settings["reject_udp"] == true {
				reject = append(reject, rejectInboundTag(kernel, in))
			}
		}
		body, err = rejectUDP(body, kernel, reject)
		if err != nil {
			return out, err
		}
		body, err = selectGroupUDP(body, kernel, groups)
		if err != nil {
			return out, err
		}
		if err = enforceExitShapers(kernel, body, shapedKernelTags(kernel, kernelCfg), upstreams); err != nil {
			return out, fmt.Errorf("%s 配置未经建连准入器：%w", kernel, err)
		}
		if kernel == "xray" {
			out.Xray = body
		} else {
			out.Singbox = body
		}
		out.Args[kernel] = KernelArgs{Run: d.Run, Check: d.Check}
	}
	var args KernelArgs
	out.Mihomo, args, err = renderMihomoBridges(cfg, bridges, opt)
	if err != nil {
		return out, err
	}
	if err = enforceExitShapers("mihomo", out.Mihomo, nil, upstreams); err != nil {
		return out, fmt.Errorf("mihomo 配置未经建连准入器：%w", err)
	}
	if len(out.Mihomo) > 0 {
		out.Args["mihomo"] = args
	}
	return out, nil
}

// render 渲染驱动模板，按 strip 删字段，做强制检查，输出缩进的 JSON。
func render(d Driver, v view, stats int, ports map[int]bool, opt Options) ([]byte, error) {
	return renderWithEdgeBackends(d, v, stats, ports, nil, opt)
}

func renderWithEdgeBackends(d Driver, v view, stats int, ports, edgeBackends map[int]bool, opt Options) ([]byte, error) {
	doc, err := renderTemplate(d.Templates, "root", v.vars(stats))
	if err != nil {
		return nil, fmt.Errorf("%s 驱动 %s：%w", d.Kernel, d.Name, err)
	}
	// 经过一次 JSON 往返：数字统一、键排序，也保证输出一定是合法 JSON。
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var tree any
	if err = json.Unmarshal(b, &tree); err != nil {
		return nil, err
	}
	for _, path := range d.Strip {
		strip(tree, splitPath(path))
	}
	if err = enforce(d.Kernel, tree, stats, ports, edgeBackends, opt.CertDir); err != nil {
		return nil, fmt.Errorf("%s 驱动 %s 生成的配置不安全：%w", d.Kernel, d.Name, err)
	}
	return json.MarshalIndent(tree, "", "  ")
}

// —— 生成后的强制检查：驱动写错也绕不过 ——

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func num(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), x == float64(int(x))
	case string:
		n, err := strconv.Atoi(x)
		return n, err == nil
	}
	return 0, false
}

// enforce：统计 / API 只监听回环且用分配的端口；对外监听只用分配给节点的端口；证书只用托管目录；
// 不允许写日志文件或打开其他管理接口。
func enforce(kernel string, tree any, stats int, ports, edgeBackends map[int]bool, certDir string) error {
	root, ok := tree.(map[string]any)
	if !ok {
		return errors.New("配置顶层必须是对象")
	}
	if err := checkPaths(root, certDir); err != nil {
		return err
	}
	inbounds, _ := root["inbounds"].([]any)
	switch kernel {
	case "mihomo":
		return validateMihomoBridgeConfig(root, ports)
	case "xray":
		if hasTrustedXFFKey(root) {
			return errors.New("严禁启用 trustedXForwardedFor")
		}
		logCfg, ok := root["log"].(map[string]any)
		if !ok {
			return errors.New("Xray 日志配置缺失，必须设置 log.access 为 none")
		}
		if access, _ := logCfg["access"].(string); access != "none" {
			if access != "" {
				return errors.New("不允许把日志写到文件（log.access 必须为 none）")
			}
			return errors.New("Xray 日志配置必须设置 log.access 为 none")
		}
		if errLog, _ := logCfg["error"].(string); errLog != "" && errLog != "none" {
			return errors.New("不允许把日志写到文件")
		}
		for _, x := range inbounds {
			in, _ := x.(map[string]any)
			port, _ := num(in["port"])
			listen, _ := in["listen"].(string)
			if port == stats {
				if !isLoopback(listen) {
					return fmt.Errorf("统计端口 %d 必须只监听回环地址", port)
				}
				continue
			}
			if port < 1 || port > 65535 {
				return fmt.Errorf("invalid inbound port: %v", in["port"])
			}
			if edgeBackends[port] {
				if !isLoopback(listen) {
					return fmt.Errorf("edgefront 回环后端端口 %d 必须只监听回环地址", port)
				}
				if stream, _ := in["streamSettings"].(map[string]any); stream != nil {
					if sec, _ := stream["security"].(string); sec != "" && sec != "none" {
						return fmt.Errorf("edgefront 回环后端端口 %d 必须使用 security=none", port)
					}
				}
				continue
			}
			if !ports[port] {
				return fmt.Errorf("入站监听了没有分配的端口 %v", in["port"])
			}
		}
		if api, ok := root["api"].(map[string]any); ok {
			if l, _ := api["listen"].(string); l != "" {
				host, _, _ := net.SplitHostPort(l)
				if !isLoopback(host) {
					return errors.New("Xray API 只能监听回环地址")
				}
			}
		}
	case "sing-box":
		if log, ok := root["log"].(map[string]any); ok {
			if s, _ := log["output"].(string); s != "" {
				return errors.New("不允许把日志写到文件")
			}
		}
		for _, x := range inbounds {
			in, _ := x.(map[string]any)
			port, _ := num(in["listen_port"])
			listen, _ := in["listen"].(string)
			if isLoopback(listen) && port == 0 {
				continue // 只在回环上的内部入站（如 ShadowTLS 后面的 Shadowsocks）
			}
			if port < 1 || port > 65535 {
				return fmt.Errorf("invalid inbound port: %v", in["listen_port"])
			}
			if edgeBackends[port] {
				if !isLoopback(listen) {
					return fmt.Errorf("edgefront 回环后端端口 %d 必须只监听回环地址", port)
				}
				if t, ok := in["tls"].(map[string]any); ok && t["enabled"] == true {
					return fmt.Errorf("edgefront 回环后端端口 %d 必须使用 security=none", port)
				}
				continue
			}
			if !ports[port] {
				return fmt.Errorf("入站监听了没有分配的端口 %v", in["listen_port"])
			}
			if t, ok := in["tls"].(map[string]any); ok && t["enabled"] == true {
				if r, ok := t["reality"].(map[string]any); ok && r["enabled"] == true {
					continue
				}
				cp, _ := t["certificate_path"].(string)
				kp, _ := t["key_path"].(string)
				if cp == "" || kp == "" {
					return errors.New("sing-box TLS inbound requires a managed certificate")
				}
			}
		}
		eps, _ := root["endpoints"].([]any)
		for _, x := range eps {
			ep, _ := x.(map[string]any)
			if port, _ := num(ep["listen_port"]); !ports[port] {
				return fmt.Errorf("endpoint 监听了没有分配的端口 %v", ep["listen_port"])
			}
		}
		exp, _ := root["experimental"].(map[string]any)
		for k := range exp {
			if k != "v2ray_api" && k != "clash_api" {
				return fmt.Errorf("experimental 不允许 %s", k)
			}
		}
		if clash, ok := exp["clash_api"]; ok {
			api, _ := clash.(map[string]any)
			if len(api) != 2 {
				return errors.New("native observer permits only controller and secret")
			}
			if err := validateObserverAddress(api["external_controller"], api["secret"], ports); err != nil {
				return err
			}
		}
		api, _ := exp["v2ray_api"].(map[string]any)
		if api == nil {
			return errors.New("sing-box stats api missing")
		}
		host, port, err := net.SplitHostPort(fmt.Sprint(api["listen"]))
		if err != nil || !isLoopback(host) || port != strconv.Itoa(stats) {
			return fmt.Errorf("v2ray_api 必须只监听 127.0.0.1:%d", stats)
		}
	}
	return nil
}

// checkPaths 遍历整个配置：证书与密钥文件只能在托管的证书目录里。
func checkPaths(node any, certDir string) error {
	switch n := node.(type) {
	case map[string]any:
		for k, v := range n {
			switch k {
			case "certificateFile", "keyFile", "certificate_path", "key_path":
				s, _ := v.(string)
				if s == "" {
					continue
				}
				if certDir == "" || !strings.HasPrefix(filepath.Clean(s), filepath.Clean(certDir)+string(filepath.Separator)) {
					return fmt.Errorf("证书文件 %s 不在托管目录里", s)
				}
			default:
				if err := checkPaths(v, certDir); err != nil {
					return err
				}
			}
		}
	case []any:
		for _, v := range n {
			if err := checkPaths(v, certDir); err != nil {
				return err
			}
		}
	}
	return nil
}

// strip 按点分路径删除字段；路径不存在时忽略。
func strip(doc any, path []string) {
	if len(path) == 0 {
		return
	}
	switch node := doc.(type) {
	case map[string]any:
		if path[0] == "*" {
			for k := range node {
				if len(path) == 1 {
					delete(node, k)
				} else {
					strip(node[k], path[1:])
				}
			}
			return
		}
		if len(path) == 1 {
			delete(node, path[0])
			return
		}
		strip(node[path[0]], path[1:])
	case []any:
		if path[0] == "*" {
			for _, item := range node {
				strip(item, path[1:])
			}
		}
	}
}

func splitPath(path string) []string {
	var parts []string
	for _, p := range strings.Split(path, ".") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

// —— 「一组」出口：全部成员都下发，由内核按延迟自动选、出故障自动切换 ——

// groupMemberBase 是成员出口的 ID 起点（与其他出口不冲突）。
const groupMemberBase int64 = 1 << 30

// group 是一个组：组本身与各成员出口的 ID。
type group struct {
	id      int64
	members []int64
	udp     []int64
}

// OutboundNames 把内核里的出口标签（xray-out-<id>、singbox-out-<id>）对应回 GateConfig 的出口标签：
// 固定直连为 direct，一组的成员为「组标签-m序号」（与 Build 展开的一致）。Gate 上报实时计数时用它换算。
func OutboundNames(cfg contracts.GateConfig) map[string]string {
	out := map[string]string{}
	expanded, _, err := expandGroups(cfg)
	if err != nil {
		return out
	}
	add := func(id int64, tag string) {
		for _, k := range []string{model.CoreXray, model.CoreSingbox} {
			out[model.GeneratedOutboundTag(k, id, tag)] = tag
		}
	}
	add(directID, "direct")
	for _, o := range expanded.Outbounds {
		add(o.ID, o.Tag)
	}
	return out
}

// expandGroups 把组展开成成员出口；组本身留一个丢弃出口占位（规则照常指向它，模板再换成 balancer / urltest）。
func expandGroups(cfg contracts.GateConfig) (contracts.GateConfig, []group, error) {
	var groups []group
	var outs []contracts.Outbound
	next := groupMemberBase
	for _, o := range cfg.Outbounds {
		if o.Protocol != "group" {
			outs = append(outs, o)
			continue
		}
		if len(o.Members) == 0 || len(o.Members) > contracts.MaxGroupMembers {
			return cfg, nil, fmt.Errorf("outbound %q: a group needs 1-%d members", o.Tag, contracts.MaxGroupMembers)
		}
		outs = append(outs, contracts.Outbound{ID: o.ID, Tag: o.Tag, Protocol: "blackhole"})
		g := group{id: o.ID}
		for i, m := range o.Members {
			m.RuleID = o.RuleID
			m.ID, m.Tag = next, fmt.Sprintf("%s-m%d", o.Tag, i+1)
			next++
			outs = append(outs, m)
			g.members = append(g.members, m.ID)
			if supported, known := outboundUDP(m); known && supported {
				g.udp = append(g.udp, m.ID)
			}
		}
		groups = append(groups, g)
	}
	cfg.Outbounds = outs
	return cfg, groups, nil
}

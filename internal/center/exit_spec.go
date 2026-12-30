package center

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

// 出口的统一表示：链式代理（管理员建节点的出口、用户自建）与分流出口都先解析成 resolvedExit，
// 再按入口内核检查能不能连、由入口 Gate 实测、编译进 Gate 配置。
// 每个成员同时保留一条节点链接，实测时据此生成 mihomo 客户端。

// proxyKinds 是填地址的代理出口；link 是单条节点链接。
var proxyKinds = map[string]string{"socks5": "socks", "http": "http", "https": "https"}

type resolvedExit struct {
	Outbound   contracts.Outbound // 单个出口，或 Protocol 为 group 的一组
	Names      []string           // 成员名称（订阅源节点）
	Links      []string           // 每个成员的节点链接，与成员一一对应
	Skipped    []string           // 订阅源里匹配但不能作出口的节点及原因
	TestNodeID int                // 另一节点使用短时内部授权完成协议实测
	ExitID     int                // 已保存出口 ID（非零时用于 UoT 复用及换锁审计）
}

func (r resolvedExit) members() []contracts.Outbound {
	if r.Outbound.Protocol == "group" {
		return r.Outbound.Members
	}
	return []contracts.Outbound{r.Outbound}
}

// validHostPort 校验代理地址：主机名或 IP（IPv6 可带方括号），端口 1–65535。
func validHostPort(host string, port int) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" || len(host) > 255 || strings.ContainsAny(host, "/ @?#") || port < 1 || port > 65535 {
		return false
	}
	return net.ParseIP(host) != nil || strings.Contains(host, ".") && validHost(host)
}

// proxyExit 生成 SOCKS5 / HTTP / HTTPS 代理出口（HTTPS 是经 TLS 连接的 HTTP 代理，证书按地址校验）。
func proxyExit(kind, address string, port int, username, password string) contracts.Outbound {
	o := contracts.Outbound{Protocol: proxyKinds[kind], Address: strings.Trim(strings.TrimSpace(address), "[]"), Port: port, Username: username, Password: password}
	if kind == "https" {
		o.Settings = map[string]any{"security": "tls", "tls": true, "sni": o.Address}
	}
	return o
}

// proxyLink 是代理出口对应的节点链接（实测时生成客户端用）。
func proxyLink(kind, address string, port int, username, password string) string {
	scheme := map[string]string{"socks5": "socks5", "http": "http", "https": "https"}[kind]
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(strings.Trim(strings.TrimSpace(address), "[]"), strconv.Itoa(port))}
	if username != "" || password != "" {
		u.User = url.UserPassword(username, password)
	}
	return u.String()
}

// subscriptionURL 判断粘贴的是不是订阅地址：http(s) 地址带路径或查询参数（代理地址只有主机和端口）。
func subscriptionURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return (u.Path != "" && u.Path != "/") || u.RawQuery != ""
}

// linkOutbound 把一条节点链接转成出口；表达不了的参数明确报错，不悄悄丢掉。
func linkOutbound(n subscription.ParsedLink) (contracts.Outbound, error) {
	return confirmedLinkOutbound(n, nil)
}

func confirmedLinkOutbound(n subscription.ParsedLink, confirmations []string) (contracts.Outbound, error) {
	var s subscription.Settings
	if n.SettingsJSON != "" {
		if err := json.Unmarshal([]byte(n.SettingsJSON), &s); err != nil {
			slog.Warn("parse exit link settings failed", "err", sanitizeReasonError(err))
			return contracts.Outbound{}, wrapErrCause("节点参数无法解析", err)
		}
	}
	switch {
	case len(s.UnsupportedFields) > 0:
		return contracts.Outbound{}, fmt.Errorf("含有出口不支持的参数 %s", strings.Join(s.UnsupportedFields, "、"))
	case s.VmessUnsupported:
		return contracts.Outbound{}, errors.New("VMess 参数不受支持（如 alterId 不为 0）")
	case s.AllowInsecure && !confirmedIdentity(n.RawLink, confirmations):
		return contracts.Outbound{}, errors.New("这个节点要求跳过证书校验，请针对这条节点显式确认")
	}
	o := contracts.Outbound{Address: n.Address, Port: n.Port, Username: n.Username, Password: n.Password}
	switch n.Protocol {
	case "vless", "vmess", "trojan", "shadowsocks", "hysteria2", "tuic", "anytls", "wireguard", "snell", "ssr":
		o.Protocol = n.Protocol
	case "socks5":
		o.Protocol = "socks"
	case "http":
		o.Protocol = "http"
		if s.TLS || s.Security == "tls" {
			o.Protocol = "https"
		}
	default:
		return contracts.Outbound{}, fmt.Errorf("%s 节点不能作出口", n.Protocol)
	}
	if n.RawLink != "" {
		o.Client, _ = clientOutbound(n.RawLink)
		delete(o.Client, "name")
	}
	if s.CertificatePin != "" {
		pin, err := hex.DecodeString(strings.ReplaceAll(s.CertificatePin, ":", ""))
		if err != nil || len(pin) != 32 {
			return contracts.Outbound{}, errors.New("证书指纹必须为 SHA256 摘要")
		}
	}
	if s.SPKI != "" {
		pin, err := base64.StdEncoding.DecodeString(s.SPKI)
		if err != nil || len(pin) != 32 {
			return contracts.Outbound{}, errors.New("证书公钥指纹必须为 SHA256 摘要")
		}
	}
	if s.AllowInsecure || s.Snell != nil || s.WireGuard != nil || s.ShadowTLS != nil || s.CertificatePin != "" || s.SPKI != "" || n.Protocol == "ssr" {
		if len(o.Client) == 0 {
			return contracts.Outbound{}, errors.New("辅助内核不能表达此节点的完整参数")
		}
		o.ClientOnly = true
		return o, nil
	}
	if o.Protocol == "shadowsocks" {
		o.Username, s.Method = strings.TrimSpace(s.Method), ""
		if o.Username == "" {
			o.Username = strings.TrimSpace(n.Username)
		}
	}
	set := model.OutboundSettings{Obfs: s.Obfs, ObfsPassword: s.ObfsPassword, CongestionControl: s.CongestionControl, ZeroRTT: s.ZeroRTT,
		Security: s.Security, Network: s.Network, TLS: s.TLS, Reality: s.Reality, SNI: s.SNI, Host: s.Host, Path: s.Path, Flow: s.Flow,
		Fingerprint: s.Fingerprint, PublicKey: s.PublicKey, ShortID: s.ShortID, ALPN: s.ALPN, Method: s.Method, ServiceName: s.ServiceName, Mode: s.Mode}
	if set.Security == "none" {
		set.Security = ""
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return contracts.Outbound{}, fmt.Errorf("编码节点参数失败: %w", err)
	}
	managed, err := model.ManagedOutboundSettings(model.Outbound{Protocol: o.Protocol, SettingsJSON: string(raw)})
	if err != nil {
		return contracts.Outbound{}, fmt.Errorf("参数不能作出口：%v", err)
	}
	if o.Protocol == "hysteria2" || o.Protocol == "tuic" || o.Protocol == "anytls" {
		managed.Network = "" // 这些协议没有传输层选项，网络由协议决定
	}
	b, err := json.Marshal(managed)
	if err != nil {
		return contracts.Outbound{}, fmt.Errorf("编码出口设置失败: %w", err)
	}
	if err := json.Unmarshal(b, &o.Settings); err != nil {
		return contracts.Outbound{}, fmt.Errorf("解码出口设置失败: %w", err)
	}
	return o, nil
}

// parseExitLink 解析单条节点链接作出口。订阅地址不接受：出口只能是一个确定的节点。
func parseExitLink(raw string) (contracts.Outbound, string, error) {
	return parseConfirmedExitLink(raw, nil)
}

func parseConfirmedExitLink(raw string, confirmations []string) (contracts.Outbound, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16384 || strings.ContainsAny(raw, "\r\n") {
		return contracts.Outbound{}, "", errors.New("请粘贴一条节点链接")
	}
	if subscriptionURL(raw) {
		return contracts.Outbound{}, "", errors.New("这是订阅地址，不能作出口；请粘贴其中一个节点的链接")
	}
	n, err := subscription.ParseLink(raw)
	if err != nil {
		return contracts.Outbound{}, "", errors.New("无法识别的节点链接（支持 VLESS、VMess、Trojan、SS、SSR、Hysteria2、TUIC、AnyTLS、WireGuard、Snell、SOCKS5、HTTP）")
	}
	o, err := confirmedLinkOutbound(n, confirmations)
	if err != nil {
		return contracts.Outbound{}, "", err
	}
	return o, n.Remark, nil
}

// checkOutboundKernel 确认入口用的内核能作客户端连接这些出口（协议有出口模板、传输在 outbound_networks 里）。
func (s *Server) checkOutboundKernel(ctx context.Context, entry *ent.Gate, kernel string, members []contracts.Outbound) error {
	if kernel == "" {
		return nil
	}
	for _, m := range members {
		if _, err := s.outboundExecutor(ctx, entry, kernel, m); err != nil {
			return err
		}
	}
	return nil
}

// probeTarget 是实测时经出口访问的地址：中心的回显接口（顺带拿到实际出口 IP）；没记录公共地址时用通用连通检查。
func (s *Server) probeTarget(ctx context.Context) string {
	if o := s.centerOrigin(ctx); o != "" {
		return strings.TrimRight(o, "/") + "/api/v1/ip"
	}
	return "https://www.gstatic.com/generate_204"
}

// probePayload 是公开的固定下载，不带令牌，只用于经代理测量速率。
func (s *Server) probePayload(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/octet-stream", nodeprobe.Payload("weir-exit-probe"))
}

// probeDownload 是与节点实测同长度的固定下载。没有公网地址时不编造下载点。
func (s *Server) probeDownload(ctx context.Context) string {
	if o := s.centerOrigin(ctx); o != "" {
		return strings.TrimRight(o, "/") + "/api/v1/probe/payload"
	}
	return ""
}

// clientOutbound 与订阅复用同一个 mihomo 单代理条目。
func clientOutbound(link string) (map[string]any, error) { return subout.ClashProxy(link) }

// exitProbe 是一次实测的结果；保存在 exit-probe:<所属对象>，链路页据此显示实际出口 IP 与延迟。
type exitProbe struct {
	resolved json.RawMessage

	OK        bool      `json:"ok"`
	Corrupt   bool      `json:"corrupt,omitempty"`
	Mode      string    `json:"mode"` // proxy：按协议完成真实请求
	LatencyMS int64     `json:"latency_ms,omitempty"`
	ExitIP    string    `json:"exit_ip,omitempty"`
	Note      string    `json:"note,omitempty"`
	Error     string    `json:"error,omitempty"`
	At        time.Time `json:"at"`
	// UDP 是 SOCKS5 等出口的实测结果。没有测过时为空，页面显示未知。
	UDP *bool `json:"udp,omitempty"`
	// Location 是实测位置：center 或 gate。缺省不代表某一台 VPS 可用。
	Location string `json:"location,omitempty"`
	GateID   int    `json:"gate_id,omitempty"`
	// 下载与落地只属于这一次、这一个测试位置。缺省表示未知，不是 0。
	Bytes         int64     `json:"download_bytes,omitempty"`
	DownloadMS    int64     `json:"download_ms,omitempty"`
	RateBps       *int64    `json:"rate_bps,omitempty"`
	DownloadError string    `json:"download_error,omitempty"`
	Place         *geoPlace `json:"place,omitempty"`
	// AI 是经该出口实测的三家 AI 固定端点分类结果，键限于 contracts.AIProbeProviders()。
	AI map[string]string `json:"ai,omitempty"`
}

type aiProbeCtxKey struct{}

// withAIProbe 标记本次出口实测要求 Gate 同步探测三家 AI 固定端点。
func withAIProbe(ctx context.Context) context.Context {
	return context.WithValue(ctx, aiProbeCtxKey{}, true)
}

func aiProbeRequested(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(aiProbeCtxKey{}).(bool)
	return v
}

func exitProbeKey(owner string) string { return "exit-probe:" + owner }

func (s *Server) saveExitProbe(ctx context.Context, owner string, p *exitProbe) error {
	if p == nil || owner == "" {
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err = s.Store.KV.Set(ctx, exitProbeKey(owner), string(b), 0); err != nil {
		return err
	}
	if exitID := parseExitProbeOwnerID(owner); exitID > 0 && !p.At.IsZero() {
		state := "down"
		if p.OK {
			state = "ok"
		}
		if hErr := s.recordExitHealth(ctx, s.Store.Ent, exitID, state, p.At, true); hErr != nil {
			s.tasks.note("object-health-probe", fmt.Errorf("exit %d: %w", exitID, hErr))
		} else {
			s.tasks.note("object-health-probe", nil)
		}
	}
	return nil
}

func (s *Server) loadExitProbe(ctx context.Context, owner string) (exitProbe, bool) {
	raw, ok, err := s.Store.KV.Get(ctx, exitProbeKey(owner))
	if err != nil {
		slog.ErrorContext(ctx, "loadExitProbe kv read failed", "owner", owner, "err", sanitizeReasonError(err))
		return exitProbe{}, false
	}
	if !ok {
		return exitProbe{}, false
	}
	var p exitProbe
	if err := json.Unmarshal([]byte(raw), &p); err != nil { // json-err-tolerated: treat corrupt cached exit probe as cache miss
		slog.ErrorContext(ctx, "loadExitProbe decode failed", "owner", owner, "err", sanitizeReasonError(err))
		return exitProbe{}, false
	}
	return p, true
}

// probeExit 不把端口可达当作协议实测成功。
func (s *Server) probeExit(ctx context.Context, entry *ent.Gate, ex resolvedExit, publicOnly bool) (*exitProbe, error) {
	if ex.ExitID > 0 {
		ctx = withProbeExitID(ctx, ex.ExitID)
	}
	if ex.TestNodeID != 0 {
		return s.probeUoT(ctx, entry, ex.TestNodeID, ex.ExitID, publicOnly)
	}
	kernels, profiles, err := s.gateKernels(ctx, entry, map[string]bool{"mihomo": true})
	if err != nil {
		return nil, err
	}
	members := ex.members()
	var last error
	var first *exitProbe
	for i, m := range members {
		if i >= 5 {
			break
		}
		if i >= len(ex.Links) || ex.Links[i] == "" {
			return nil, errors.New("出口缺少可实测的客户端配置")
		}
		client, err := clientOutbound(ex.Links[i])
		if err != nil {
			return nil, fmt.Errorf("出口客户端配置无法生成：%w", err)
		}
		payload := map[string]any{"address": m.Address, "port": m.Port, "public_only": publicOnly, "target": s.probeTarget(ctx)}
		if aiProbeRequested(ctx) {
			payload["ai_probe"] = true
		}
		if download := s.probeDownload(ctx); download != "" {
			payload["download"] = download
		}
		raw, err := json.Marshal(map[string]any{"kernels": kernels, "drivers": profiles, "client": client})
		if err != nil {
			return nil, fmt.Errorf("编码出口实测参数失败: %w", err)
		}
		var config map[string]any
		if err := json.Unmarshal(raw, &config); err != nil {
			return nil, fmt.Errorf("解码出口实测参数失败: %w", err)
		}
		for k, v := range config {
			payload[k] = v
		}
		// 第一次实测要先把 mihomo 拉到 Gate，不能把下载时间算进短连接时限里。
		jobStep(ctx, fmt.Sprintf("正在经出口实测（第 %d/%d 个成员）", i+1, min(len(members), 5)), 3*time.Minute)
		finish := operationStage(ctx, "exit.probe.connect", "gate.id", entry.ID, "echo", probeHost(s.probeTarget(ctx)))
		res, err := s.gateProbe(ctx, entry, contracts.ActionChainProbe, payload, 3*time.Minute)
		finish(err)
		if err != nil {
			last = err
			continue
		}
		p := &exitProbe{OK: true, Mode: "proxy", At: time.Now().UTC()}
		applyProbeFields(p, res)
		s.finishProbe(ctx, p)
		if ex.Outbound.Protocol != "group" {
			return p, nil
		}
		if first == nil {
			first = p
		}
		if p.UDP != nil {
			if members[i].Settings == nil {
				members[i].Settings = map[string]any{}
			}
			members[i].Settings["udp"] = *p.UDP
		}
	}
	if first != nil {
		// 仅把这次 VPS 实测得到的能力写入本次解析快照。
		if ex.Outbound.Settings == nil {
			ex.Outbound.Settings = map[string]any{}
		}
		ex.Outbound.Settings["udp_members"] = len(udpMembers(members))
		delete(ex.Outbound.Settings, "udp_supported")
		if allUDPKnown(members) && len(udpMembers(members)) == 0 {
			ex.Outbound.Settings["udp_supported"] = false
		}
		return first, nil
	}
	return nil, fmt.Errorf("chain_probe_failed: %w", last)
}

func probeHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func applyProbeFields(p *exitProbe, res map[string]any) {
	if p == nil || res == nil {
		return
	}
	if v, ok := res["latency_ms"].(float64); ok {
		p.LatencyMS = int64(v)
	}
	if v, ok := res["exit_ip"].(string); ok {
		p.ExitIP = v
	}
	if v, ok := res["udp"].(bool); ok {
		p.UDP = &v
	}
	if v, ok := res["download_bytes"].(float64); ok {
		p.Bytes = int64(v)
	}
	if v, ok := res["download_ms"].(float64); ok {
		p.DownloadMS = int64(v)
	}
	if v, ok := res["download_error"].(string); ok {
		p.DownloadError = v
	}
	if raw, ok := res["ai"].(map[string]any); ok {
		ai := make(map[string]string)
		for _, provider := range contracts.AIProbeProviders() {
			v, ok := raw[provider].(string)
			if !ok || !contracts.ValidAIProbeStatus(v) {
				continue
			}
			ai[provider] = v
		}
		if len(ai) > 0 {
			p.AI = ai
		}
	}
}

// finishProbe 把这一次实测的落地和速率写全。下载没完成时保留连通结果，速率留空。
func (s *Server) finishProbe(ctx context.Context, p *exitProbe) {
	if p == nil || !p.OK {
		return
	}
	finish := operationStage(ctx, "exit.probe.place", "exit_ip", p.ExitIP)
	if net.ParseIP(p.ExitIP) == nil {
		why := "回显没有给出可解析的出口 IP"
		if s.centerOrigin(ctx) == "" {
			why = "中心没有记录公网地址，测不到落地 IP"
		}
		p.ExitIP = ""
		place := geoPlace{Why: why}
		p.Place = &place
	} else {
		place := s.locate(ctx, p.ExitIP)
		p.Place = &place
	}
	finish(nil)
	if p.DownloadError == "" && p.Bytes == 0 && s.probeDownload(ctx) == "" {
		p.DownloadError = "中心没有记录公网地址，测不到下载速率"
	}
	if p.DownloadError == "" && p.Bytes == 0 && s.probeDownload(ctx) != "" {
		p.DownloadError = "没有返回下载结果"
	}
	if p.DownloadError == "" && p.Bytes > 0 && p.Bytes != int64(contracts.ProbePayloadSize) {
		p.DownloadError = "下载没有完成"
	}
	if p.DownloadError == "" && p.Bytes == int64(contracts.ProbePayloadSize) && p.DownloadMS <= 0 {
		p.DownloadError = "下载耗时不可用"
	}
	p.RateBps = nil
	if p.DownloadError != "" || p.Bytes != int64(contracts.ProbePayloadSize) || p.DownloadMS <= 0 {
		return
	}
	rate := p.Bytes * 1000 / p.DownloadMS
	p.RateBps = &rate
}

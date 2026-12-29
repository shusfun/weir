package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	entnode "github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

// 订阅源里的节点作出口（分流规则的出口、建节点的出口、用户自建链式代理共用）：
//   - 单个节点：稳定连接身份，名称只用于旧数据首次绑定；
//   - 一组：名称正则筛选，全部成员都下发给 Gate，由内核按延迟自动选、出故障自动切换（中心不替内核挑节点），最多 50 个；
//     内核版本不支持时保存报错，不悄悄退回单个节点。
// 订阅源刷新后成员随之更新；刷新失败或一时没有匹配时保留上一次可用的；从没解析成功过时丢弃流量，不改成直连。
// 管理员可以选任意订阅源（source_id）；用户自建只能选授权给他的单个机场节点（ref：source:<id> / manual:<id>）。
// 订阅组匿名分享删除后（D3）旧记录里的 profile_id 无法可靠映射到单个节点，一律判为不可用，需要重新选择。
// 能作出口的协议与参数由 linkOutbound 决定；匹配到但不能作出口的节点跳过并写明原因。

// resolveSpec 找出匹配的节点并转成出口：单个节点得到普通出口，一组得到 group 出口（全部成员）。
// publicOnly 为真（用户自建）时只接受公网地址的节点；kernels 是会用到这个出口的内核（入口节点的，或这台 VPS 上的全部），
// 有一个内核连不上的成员跳过并写明原因（否则整份 Gate 配置会被拒绝）。
func (s *Server) resolveSpec(ctx context.Context, g *ent.Gate, kernels []string, sp sourceSpec, publicOnly bool) (resolvedExit, error) {
	sp, err := s.bindSourceIdentity(ctx, sp)
	if err != nil {
		return resolvedExit{}, err
	}
	links, err := s.specLinks(ctx, sp)
	if err != nil {
		return resolvedExit{}, err
	}
	allowed := s.outboundFilter(ctx, g, kernels)
	var re *regexp.Regexp
	if sp.Mode == "filter" {
		if re, err = regexp.Compile(sp.Match); err != nil {
			return resolvedExit{}, errors.New("筛选条件不是有效的正则")
		}
	}
	parsed, err := subscription.ParseLinks(links)
	if err != nil {
		return resolvedExit{}, err
	}
	var ex resolvedExit
	var members []contracts.Outbound
	seen := map[string]bool{}
	for _, n := range parsed.Nodes {
		if sp.Mode == "filter" && !re.MatchString(n.Remark) || sp.Mode != "filter" && (sp.Identity != "" && subscription.InventoryIdentity(n.RawLink) != sp.Identity || sp.Identity == "" && n.Remark != sp.Match) {
			continue
		}
		identity := subscription.InventoryIdentity(n.RawLink)
		if seen[identity] {
			continue
		}
		seen[identity] = true
		// 机场节点给普通用户看时只显示「机场 · 协议」，与订阅里的命名一致，不暴露机场原始备注。
		label := n.Remark
		if sp.Ref != "" {
			label = memberExternalEntryName(n.Protocol)
		}
		if publicOnly && (literalPrivate(n.Address) || strings.EqualFold(n.Address, "localhost")) {
			ex.Skipped = append(ex.Skipped, label+"：不是公网地址")
			continue
		}
		o, err := confirmedLinkOutbound(n, sp.InsecureIdentities)
		if err == nil {
			err = allowed(o)
		}
		if err != nil {
			ex.Skipped = append(ex.Skipped, label+"："+err.Error())
			continue
		}
		if supported, known := outboundKnownUDP(o); known {
			if o.Settings == nil {
				o.Settings = map[string]any{}
			}
			o.Settings["udp"] = supported
		}
		members = append(members, o)
		ex.Names, ex.Links = append(ex.Names, label), append(ex.Links, n.RawLink)
		if sp.Mode != "filter" {
			break
		}
	}
	label := sp.Match
	if sp.Ref != "" {
		label = "授权的机场节点"
	}
	switch {
	case len(members) == 0 && len(ex.Skipped) > 0:
		return resolvedExit{}, fmt.Errorf("匹配「%s」的节点都不能作出口（%s）", label, strings.Join(firstN(ex.Skipped, 3), "；"))
	case len(members) == 0:
		return resolvedExit{}, fmt.Errorf("没有匹配「%s」的节点", label)
	case len(members) > contracts.MaxGroupMembers:
		return resolvedExit{}, fmt.Errorf("匹配到 %d 个节点，一组最多 %d 个，请收紧筛选条件", len(members), contracts.MaxGroupMembers)
	case sp.Mode == "filter":
		udp := udpMembers(members)
		settings := map[string]any{"udp_members": len(udp)}
		if len(members) > 0 && allUDPKnown(members) && len(udp) == 0 {
			settings["udp_supported"] = false
		}
		ex.Outbound = contracts.Outbound{Protocol: "group", Members: members, Settings: settings}
	default:
		ex.Outbound = members[0]
	}
	return ex, nil
}

// outboundFilter 返回一个检查：这些内核能否作客户端连接某个出口。读不到驱动时不过滤（编译 Gate 配置时会如实报错）。
func (s *Server) outboundFilter(ctx context.Context, g *ent.Gate, kernels []string) func(contracts.Outbound) error {
	if g != nil && s.bridgeSupport(ctx, g) {
		return func(o contracts.Outbound) error {
			for _, kernel := range kernels {
				if _, err := s.outboundExecutor(ctx, g, kernel, o); err != nil {
					return err
				}
			}
			return nil
		}
	}
	var drivers []kernelconf.Driver
	if g != nil && len(kernels) > 0 {
		need := map[string]bool{}
		for _, k := range kernels {
			need[k] = true
		}
		if _, profiles, err := s.gateKernels(ctx, g, need); err == nil {
			for k := range need {
				if d, err := kernelconf.ParseDriver(profiles[k]); err == nil {
					drivers = append(drivers, d)
				}
			}
		}
	}
	return func(o contracts.Outbound) error {
		network, _ := o.Settings["network"].(string)
		for _, d := range drivers {
			if err := d.OutboundAllows(model.NormalizeOutboundProtocol(o.Protocol), network); err != nil {
				return err
			}
		}
		return nil
	}
}

func (s *Server) gateExitKernels(ctx context.Context, gid int) ([]string, error) {
	nodes, err := s.Store.Ent.Node.Query().Where(entnode.GateIDEQ(gid)).All(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range nodes {
		if n.Kernel != "" && !seen[n.Kernel] {
			seen[n.Kernel] = true
			out = append(out, n.Kernel)
		}
	}
	return out, nil
}

func firstN(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

// owner 包含出口身份与测试位置；命名空间仅在这里追加。
func sourceExitKey(owner string) string { return "source-exit:" + owner }

type storedExit struct {
	Outbound contracts.Outbound `json:"outbound"`
	Names    []string           `json:"names"`
	Skipped  []string           `json:"skipped,omitempty"` // 匹配到但不能作出口的节点及原因
	At       time.Time          `json:"at"`
}

// refreshSourceExit 解析并保存；结果有变化时让 Gate 重新下发。解析失败保留上一次可用的。
// probe 为真时（定时刷新用户出口）成员变化后先经 Gate 实测：订阅源里的域名可能已改指内网，字面检查拦不住。
// 实测不过保留上一次可用的出口，和保存时的规则一致。保存路径已经实测过，传 false。
func (s *Server) refreshSourceExit(ctx context.Context, owner string, gid int, sp sourceSpec, publicOnly, probe bool) error {
	exitID := parseExitOwnerID(owner)
	if exitID > 0 {
		ctx = withProbeExitID(ctx, exitID)
		e, err := s.Store.Ent.Exit.Get(ctx, exitID)
		if err != nil {
			return err
		}
		if gid > 0 {
			if err = checkExitPinPolicy(e, gid); err != nil {
				return err
			}
		}
		// 机场节点授权可能已被收回：刷新时重新核对归属用户的授权，不靠保存时的结论。
		if sp.Ref != "" {
			if e.OwnerUserID == nil {
				return errors.New("invalid_chain: 机场节点只用于用户自建链式代理")
			}
			if err = s.checkSourceAccess(ctx, sp, chainCtx{userID: *e.OwnerUserID}); err != nil {
				return err
			}
		}
	}
	sp, err := s.bindStoredSourceIdentity(ctx, owner, gid, sp)
	if err != nil {
		return err
	}
	var g *ent.Gate
	var kernels []string
	if gid > 0 {
		g, err = s.Store.Ent.Gate.Get(ctx, gid)
		if err != nil {
			return err
		}
		kernels, err = s.gateExitKernels(ctx, gid)
		if err != nil {
			return err
		}
	}
	ex, err := s.resolveSpec(ctx, g, kernels, sp, publicOnly)
	if err != nil {
		return err
	}
	if exitID > 0 {
		ex.ExitID = exitID
	}
	if g != nil && ex.Outbound.Protocol == "group" {
		if err := s.checkGroupSupport(ctx, g, kernels...); err != nil {
			return err
		}
	}
	cacheOwner := owner
	if gid > 0 {
		cacheOwner = sourceExitGateOwner(owner, gid)
	}
	prev, _, err := s.loadExit(ctx, cacheOwner)
	if err != nil {
		return err
	}
	var binding *ent.ExitBinding
	if gid > 0 {
		binding, err = s.exitBinding(ctx, atoiOr(strings.TrimPrefix(owner, "exit:")), gid)
		if err != nil {
			return err
		}
		if probe && exitID > 0 && binding == nil {
			return errors.New("binding_missing")
		}
		if binding != nil && len(binding.Resolved) > 0 {
			if err := json.Unmarshal(binding.Resolved, &prev); err != nil {
				return fmt.Errorf("读取已验证订阅快照：%w", err)
			}
		}
	}
	a, err := json.Marshal(ex.Outbound)
	if err != nil {
		return fmt.Errorf("编码订阅源出口失败: %w", err)
	}
	b, err := json.Marshal(prev.Outbound)
	if err != nil {
		return fmt.Errorf("编码已保存订阅源出口失败: %w", err)
	}
	if string(a) == string(b) && slices.Equal(ex.Skipped, prev.Skipped) && slices.Equal(ex.Names, prev.Names) {
		return nil
	}
	var measured *exitProbe
	if probe && gid > 0 && string(a) != string(b) {
		if measured, err = s.probeExit(ctx, g, ex, publicOnly); err != nil {
			return fmt.Errorf("订阅源出口成员变化后实测未通过，保留上一次可用的出口：%w", err)
		}
	}
	raw, err := json.Marshal(storedExit{Outbound: ex.Outbound, Names: ex.Names, Skipped: ex.Skipped, At: time.Now().UTC()})
	if err != nil {
		return err
	}
	if binding != nil {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if exitID > 0 {
			freshExit, err := tx.Exit.Get(ctx, exitID)
			if err != nil {
				return err
			}
			if !freshExit.Enabled {
				return errors.New("exit_disabled")
			}
			if err = checkExitPinPolicy(freshExit, gid); err != nil {
				return err
			}
		}
		srcMap, err := sp.toMap()
		if err != nil {
			return err
		}
		if err = tx.ExitBinding.UpdateOneID(binding.ID).SetResolved(raw).SetSource(srcMap).Exec(ctx); err != nil {
			return err
		}
		if err = tx.Gate.UpdateOneID(gid).AddConfigRevision(1).Exec(ctx); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		s.recordRevision(ctx, gid, g.ConfigRevision, g.ConfigRevision+1)
		s.waiters.notify(gid)
		if err := s.Store.Notifications.Publish(ctx, "gate:"+itoa(gid)); err != nil {
			s.tasks.note("source-notify", fmt.Errorf("gate %d: %w", gid, err))
		} else {
			s.tasks.note("source-notify", nil)
		}
	}
	if err := s.Store.KV.Set(ctx, sourceExitKey(cacheOwner), string(raw), 0); err != nil {
		return err
	}
	location := "center"
	if gid > 0 {
		location = "gate"
	}
	if err := s.Store.KV.Del(ctx, exitProbeKey(exitProbeLocationOwner(owner, location, gid))); err != nil {
		return err
	}
	if err := s.invalidateExitDependents(ctx, atoiOr(strings.TrimPrefix(owner, "exit:"))); err != nil {
		return err
	}
	if measured != nil {
		return s.saveLocatedProbe(ctx, owner, location, gid, measured)
	}
	return nil
}

func outboundKnownUDP(o contracts.Outbound) (supported, known bool) {
	var measured *bool
	if o.Settings != nil {
		if v, ok := o.Settings["udp"].(bool); ok {
			measured = &v
		}
	}
	return udpKind(o.Protocol, measured)
}

func (s *Server) loadExit(ctx context.Context, owner string) (storedExit, bool, error) {
	raw, ok, err := s.Store.KV.Get(ctx, sourceExitKey(owner))
	if err != nil {
		return storedExit{}, false, err
	}
	if !ok {
		return storedExit{}, false, nil
	}
	return decodeStoredExit([]byte(raw))
}

func (s *Server) loadGateExit(ctx context.Context, exitID, gateID int) (storedExit, bool, error) {
	b, err := s.exitBinding(ctx, exitID, gateID)
	if ent.IsNotFound(err) {
		return storedExit{}, false, nil
	}
	if err != nil {
		return storedExit{}, false, err
	}
	if b == nil || b.Kind != exitbinding.KindSource {
		return storedExit{}, false, nil
	}
	return decodeStoredExit(b.Resolved)
}

// exitView 给页面显示当前用的是哪些节点。
func (s *Server) exitView(ctx context.Context, owner string) (map[string]any, error) {
	v, ok, err := s.loadExit(ctx, owner)
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{"resolved": nil}, nil
	}
	return storedExitView(v), nil
}

func storedExitView(v storedExit) map[string]any {
	return map[string]any{"resolved": v.Names, "group": v.Outbound.Protocol == "group", "skipped": v.Skipped, "at": v.At}
}

// groupFeatures 是「一组」在各内核上需要的特性。
var groupFeatures = map[string][]string{"xray": {"balancer", "observatory"}, "sing-box": {"urltest"}}

// checkGroupSupport 确认这台 Gate 上用到的内核版本支持出口自动切换；kernels 为空时检查这台 Gate 上节点用到的全部内核。
// 不支持时报错（保存时），不悄悄退回单个节点。
func (s *Server) checkGroupSupport(ctx context.Context, g *ent.Gate, kernels ...string) error {
	need := map[string]bool{}
	for _, k := range kernels {
		if k != "" {
			need[k] = true
		}
	}
	if len(need) == 0 {
		nodes, err := s.Store.Ent.Node.Query().Where(entnode.GateIDEQ(g.ID), entnode.EnabledEQ(true)).All(ctx)
		if err != nil {
			return err
		}
		for _, n := range nodes {
			need[n.Kernel] = true
		}
	}
	if len(need) == 0 {
		return nil
	}
	_, profiles, err := s.gateKernels(ctx, g, need)
	if err != nil {
		return fmt.Errorf("无法确认内核是否支持出口自动切换：%v", err)
	}
	for k := range need {
		p, err := kernelconf.ParseDriver(profiles[k])
		if err != nil {
			return err
		}
		for _, f := range groupFeatures[k] {
			if !p.Has(f) {
				return fmt.Errorf("%s %s 不支持出口自动切换（驱动没有 %s），请改选单个节点或升级内核", k, p.MinVersion, f)
			}
		}
	}
	return nil
}

// RefreshSourceExits 在订阅源刷新后更新全部订阅源节点出口（维护任务每分钟调用；失败的保持上一次）。
func (s *Server) RefreshSourceExits(ctx context.Context) {
	bindings, err := s.Store.Ent.ExitBinding.Query().Where(exitbinding.KindEQ(exitbinding.KindSource)).All(ctx)
	if err != nil {
		s.tasks.note("refresh-source-exits", err)
		return
	}
	s.tasks.note("refresh-source-exits", nil)
	var firstErr error
	for _, binding := range bindings {
		e, err := s.Store.Ent.Exit.Get(ctx, binding.ExitID)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("exit %d: %w", binding.ExitID, err)
			}
			continue
		}
		if !e.Enabled || checkExitPinPolicy(e, binding.GateID) != nil {
			continue
		}
		// 刷新该 VPS 正在使用的来源；未通过的新期望配置不能借周期刷新替换旧快照。
		sp, err := specOf(binding.Source)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("exit %d gate %d: %w", e.ID, binding.GateID, err)
			}
			continue
		}
		if err := s.refreshSourceExit(ctx, exitOwner(e.ID), binding.GateID, sp, e.OwnerUserID != nil, true); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("exit %d gate %d: %w", e.ID, binding.GateID, err)
		}
	}
	s.tasks.note("source-exit", firstErr)
}

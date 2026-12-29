package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
)

// 节点能不能从外面连上：需要放行的端口（协议决定 TCP / UDP）、Gate 本机防火墙有没有放行、
// 中心通过 mihomo 完成协议连接；中心与 Gate 在同一台机器时结果为未知。云厂商安全组由用户管理。

type portNeed struct {
	Port     int    `json:"port"`
	Proto    string `json:"proto"`    // tcp / udp
	Firewall string `json:"firewall"` // open（未启用或已放行）/ blocked / unknown
	Why      string `json:"why,omitempty"`
}

// nodeProtos 是节点监听的协议：QUIC 类与 WireGuard 用 UDP，Shadowsocks 同时用 TCP 与 UDP，其他 TCP。
func nodeProtos(protocol string) []string {
	if isUDPProbeProtocol(protocol) {
		return []string{"udp"}
	}
	switch protocol {
	case "shadowsocks", "socks":
		return []string{"tcp", "udp"}
	}
	return []string{"tcp"}
}

// nodePorts 列出节点要放行的端口，并对照 Gate 上报的本机防火墙。
func nodePorts(n *ent.Node, g *ent.Gate) []portNeed {
	if isRelayNode(n) || nodePort(n) == 0 {
		return nil
	}
	var out []portNeed
	port := nodePort(n)
	for _, proto := range nodeProtos(n.Protocol) {
		p := portNeed{Port: port, Proto: proto}
		p.Firewall, p.Why = firewallAllows(g, port, proto)
		out = append(out, p)
	}
	return out
}

// firewallAllows 判断本机防火墙是否放行某端口；读不到防火墙时为 unknown。
func firewallAllows(g *ent.Gate, port int, proto string) (string, string) {
	if g == nil || g.Firewall == nil {
		return "unknown", "VPS 没有上报防火墙状态"
	}
	tool, _ := g.Firewall["tool"].(string)
	active, _ := g.Firewall["active"].(bool)
	if e, _ := g.Firewall["error"].(string); e != "" {
		return "unknown", tool + "：" + e
	}
	if tool == "none" {
		return "open", "本机没有防火墙"
	}
	if !active {
		return "open", tool + " 未启用"
	}
	rules, _ := g.Firewall["rules"].([]any)
	for _, r := range rules {
		if ruleCovers(fmt.Sprint(r), port, proto) {
			return "open", tool + " 已放行"
		}
	}
	return "blocked", fmt.Sprintf("%s 没有放行 %d/%s", tool, port, proto)
}

// ruleCovers：规则形如 443、443/tcp、20000:20100/udp。
func ruleCovers(rule string, port int, proto string) bool {
	ports, p, hasProto := strings.Cut(rule, "/")
	if hasProto && p != proto {
		return false
	}
	lo, hi, isRange := strings.Cut(ports, ":")
	a, err := strconv.Atoi(lo)
	if err != nil {
		return false
	}
	b := a
	if isRange {
		if b, err = strconv.Atoi(hi); err != nil {
			return false
		}
	}
	return port >= a && port <= b
}

// reachResult 是中心从外部连接节点端口的结果；保存在 reach:node:<id>。
// LatencyMS 是从中心所在位置建立 TCP 连接用的时间，只在节点状况里显示；代理页排序看节点自己统计的速率，不看它。
type reachResult struct {
	Revision  int64     `json:"revision"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	Status    string    `json:"status"` // ok / failed / unknown
	Why       string    `json:"why,omitempty"`
	LatencyMS int       `json:"latency_ms,omitempty"`
	At        time.Time `json:"at"`
	Binding   string    `json:"binding"`
	TraceID   string    `json:"trace_id,omitempty"`
}

func reachKey(id int) string { return "reach:node:" + itoa(id) }

func (s *Server) loadReach(ctx context.Context, id int) (reachResult, bool) {
	raw, ok, err := s.Store.KV.Get(ctx, reachKey(id))
	if err != nil {
		slog.ErrorContext(ctx, "loadReach kv read failed", "node_id", id, "err", sanitizeReasonError(err))
		return reachResult{}, false
	}
	if !ok {
		return reachResult{}, false
	}
	var r reachResult
	if err = json.Unmarshal([]byte(raw), &r); err != nil { // json-err-tolerated: treat corrupt cached reach probe as cache miss
		slog.ErrorContext(ctx, "loadReach decode failed", "node_id", id, "err", sanitizeReasonError(err))
		return reachResult{}, false
	}
	n, err := s.Store.Ent.Node.Get(ctx, id)
	if err != nil {
		return reachResult{}, false
	}
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		return reachResult{}, false
	}
	binding, err := s.probeFingerprint(ctx, n, g)
	if err != nil || r.Binding == "" || r.Binding != binding {
		return reachResult{}, false
	}
	return r, true
}

// nodeReadiness 使用与下发相同的凭据与额度规则，避免把未启用入站误判为网络故障。
func (s *Server) nodeReadiness(ctx context.Context, n *ent.Node, g *ent.Gate) (string, string) {
	var inputs nodeReadinessInputs
	if g != nil {
		if isRelayNode(n) {
			inputs.uot, inputs.err = s.uotCapability(ctx, g.ID)
		} else {
			inputs.pool, inputs.err = s.liveNodeViewReader(ctx).edgePool(n)
			if inputs.err == nil {
				inputs.data, inputs.err = s.readNodeCredentials(ctx, []*ent.Node{n}, nil)
			}
		}
	}
	return evaluateNodeReadiness(n, g, inputs, time.Now())
}

type nodeCredentials struct {
	byNode  map[int][]*ent.Credential
	users   map[int]*ent.User
	links   map[int]*ent.Link
	chains  map[int]*ent.Chain
	budgets map[[2]int]*ent.Budget
}

// exitIDs adds the chains referenced by the catalog entries to the same read.
func (s *Server) readNodeCredentials(ctx context.Context, nodes []*ent.Node, exitIDs []int) (nodeCredentials, error) {
	db := s.Store.Ent
	d := nodeCredentials{byNode: map[int][]*ent.Credential{}, budgets: map[[2]int]*ent.Budget{}}
	nodeIDs, gateIDs := []int{}, []int{}
	for _, n := range nodes {
		gateIDs = append(gateIDs, n.GateID)
		if !isRelayNode(n) || len(exitIDs) != 0 {
			nodeIDs = append(nodeIDs, n.ID)
		}
	}
	rows, err := nodeViewRows(nodeIDs, func(ids []int) ([]*ent.Credential, error) {
		return db.Credential.Query().Where(credential.NodeIDIn(ids...)).Select(credential.FieldNodeID, credential.FieldUserID, credential.FieldLinkID, credential.FieldChainID, credential.FieldInternal, credential.FieldPurpose, credential.FieldProbeParentID).All(ctx)
	})
	if err != nil {
		return d, err
	}
	var userIDs, linkIDs, chainIDs []int
	for _, row := range rows {
		d.byNode[row.NodeID] = append(d.byNode[row.NodeID], row)
		if row.Internal || row.ProbeParentID != nil || row.UserID == nil {
			continue
		}
		userIDs = append(userIDs, *row.UserID)
		if row.LinkID != nil {
			linkIDs = append(linkIDs, *row.LinkID)
		}
		if row.ChainID != nil {
			chainIDs = append(chainIDs, *row.ChainID)
		}
	}
	d.users, err = nodeViewMap(userIDs, func(ids []int) ([]*ent.User, error) {
		return db.User.Query().Where(user.IDIn(ids...)).Select(user.FieldEnabled, user.FieldUnlimited, user.FieldAllowChain, user.FieldExpiresAt).All(ctx)
	}, func(v *ent.User) int { return v.ID })
	if err != nil {
		return d, err
	}
	d.links, err = nodeViewMap(linkIDs, func(ids []int) ([]*ent.Link, error) {
		return db.Link.Query().Where(link.IDIn(ids...)).Select(link.FieldEnabled, link.FieldStartsAt, link.FieldEndsAt).All(ctx)
	}, func(v *ent.Link) int { return v.ID })
	if err != nil {
		return d, err
	}
	d.chains, err = readNodeViewChains(ctx, db, chainIDs, exitIDs)
	if err != nil {
		return d, err
	}
	var limited []int
	for id, u := range d.users {
		if u.Enabled && !u.Unlimited {
			limited = append(limited, id)
		}
	}
	for gateChunk := range slices.Chunk(dedupe(gateIDs), 500) {
		budgets, err := nodeViewRows(limited, func(ids []int) ([]*ent.Budget, error) {
			return db.Budget.Query().Where(budget.UserIDIn(ids...), budget.GateIDIn(gateChunk...)).All(ctx)
		})
		if err != nil {
			return d, err
		}
		for _, b := range budgets {
			d.budgets[[2]int{b.UserID, b.GateID}] = b
		}
	}
	return d, nil
}

func readNodeViewChains(ctx context.Context, db *ent.Client, ids, exitIDs []int) (map[int]*ent.Chain, error) {
	return nodeViewMapEither(ids, exitIDs, func(ids, exitIDs []int) ([]*ent.Chain, error) {
		return db.Chain.Query().Where(chain.Or(chain.IDIn(ids...), chain.ExitIDIn(exitIDs...))).Order(ent.Asc(chain.FieldID)).All(ctx)
	}, func(v *ent.Chain) int { return v.ID })
}

type nodeReadinessInputs struct {
	data nodeCredentials
	pool *ent.EdgePool
	uot  bool
	err  error
}

func evaluateNodeReadiness(n *ent.Node, g *ent.Gate, in nodeReadinessInputs, now time.Time) (string, string) {
	if g == nil {
		return "unknown", "VPS 状态未知"
	}
	if isRelayNode(n) {
		if in.err != nil {
			return "unknown", "无法读取 VPS 能力状态"
		}
		if !in.uot {
			return "uot_unsupported", "VPS 当前内核不支持内部加密中转（UDP over TCP）"
		}
		if g.AppliedRevision < g.ConfigRevision {
			return "pending", "等待 VPS 应用中转配置"
		}
		return "ready", ""
	}
	if in.err != nil {
		return "unknown", "无法读取节点配置状态"
	}
	if !slices.ContainsFunc(in.data.byNode[n.ID], func(c *ent.Credential) bool {
		return in.usableCredential(c, n, g.ID, now)
	}) {
		return "credentials", "没有有效使用凭据，请分配用户并创建可用订阅；同时检查到期时间和额度"
	}
	if g.AppliedRevision < g.ConfigRevision {
		return "pending", "等待 VPS 应用配置"
	}
	if g.KernelsRunning == nil {
		return "unknown", "尚未收到内核运行状态"
	}
	if g.KernelsRunning[n.Kernel] == "" {
		return "kernel", "节点内核未运行，请查看内核诊断"
	}
	for _, p := range g.ListeningPorts {
		if fmt.Sprint(p["port"]) == strconv.Itoa(nodePort(n)) {
			return "ready", ""
		}
	}
	return "listener", "内核没有监听节点端口，请查看内核诊断"
}

func (in nodeReadinessInputs) usableCredential(c *ent.Credential, n *ent.Node, gateID int, now time.Time) bool {
	if c.ProbeParentID != nil {
		return false
	}
	if c.Internal {
		return c.Purpose != "probe"
	}
	if c.UserID == nil {
		return false
	}
	u := in.data.users[*c.UserID]
	if u == nil || !u.Enabled {
		return false
	}
	var l *ent.Link
	if c.LinkID != nil {
		l = in.data.links[*c.LinkID]
		if l == nil || !l.Enabled {
			return false
		}
	}
	if c.ChainID != nil {
		ch := in.data.chains[*c.ChainID]
		if ch == nil || !ch.Enabled || !u.AllowChain {
			return false
		}
	}
	b := in.data.budgets[[2]int{u.ID, gateID}]
	return windowState(u, l, now) == "active" && (u.Unlimited || b != nil && b.Allocated > b.Used)
}

type nodeReachChecks struct {
	sync.Mutex
	pending map[int]bool
}

func (s *Server) refreshGateReachability(gid int) {
	s.reachChecks.Lock()
	if s.reachChecks.pending == nil {
		s.reachChecks.pending = map[int]bool{}
	}
	if _, exists := s.reachChecks.pending[gid]; exists {
		s.reachChecks.pending[gid] = true
		s.reachChecks.Unlock()
		return
	}
	s.reachChecks.pending[gid] = false
	s.reachChecks.Unlock()
	started := s.startBG(func(bg context.Context) {
		ctx, stopWatch := cancelOnStop(bg, s.events.stopped())
		defer stopWatch()
		defer func() {
			s.reachChecks.Lock()
			delete(s.reachChecks.pending, gid)
			s.reachChecks.Unlock()
		}()
		for {
			if ctx.Err() == nil {
				st, ready := s.storeSnapshot()
				if !ready {
					return
				}
				ids, err := st.Ent.Node.Query().Where(node.GateIDEQ(gid), node.EnabledEQ(true)).IDs(ctx)
				if err == nil {
					var stale []int
					for _, id := range ids {
						result, valid := s.loadReach(ctx, id)
						if !valid || time.Since(result.At) >= 10*time.Minute {
							stale = append(stale, id)
						}
					}
					// 内部测试授权会推进应用版本；只有业务配置改变才需要再次检查，避免循环发放凭据。
					if len(stale) > 0 {
						s.checkStaleReachabilities(ctx, stale, 9*time.Minute)
					}
				}
				s.notifyConsole("gate", itoa(gid))
			}
			s.reachChecks.Lock()
			if ctx.Err() == nil && s.reachChecks.pending[gid] {
				s.reachChecks.pending[gid] = false
				s.reachChecks.Unlock()
				continue
			}
			delete(s.reachChecks.pending, gid)
			s.reachChecks.Unlock()
			return
		}
	})
	if !started {
		s.reachChecks.Lock()
		delete(s.reachChecks.pending, gid)
		s.reachChecks.Unlock()
	}
}

// colocated：Gate 经本机回环连接中心（单机），从中心测不出外部能不能连上。
func colocated(g *ent.Gate) bool {
	return g.CenterURL != "" && loopbackURL(g.CenterURL)
}

func loopbackURL(raw string) bool {
	host := raw
	if i := strings.Index(raw, "://"); i >= 0 {
		host = raw[i+3:]
	}
	host, _, _ = strings.Cut(host, "/")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// checkAfterApplied 等这台 VPS 应用了包含新节点的配置（最多 60 秒）再检查外部连接：配置还没生效时端口没在监听，
// 马上检查只会得到「连不上」。建节点向导在结果出来之前一直刷新。
func (s *Server) checkAfterApplied(ctx context.Context, nodeID, gateID int) {
	st, ready := s.storeSnapshot()
	if !ready {
		return
	}
	ctx, stopWatch := cancelOnStop(ctx, s.events.stopped())
	defer stopWatch()

	if g, err := st.Ent.Gate.Get(ctx, gateID); err == nil {
		want := g.ConfigRevision
		for i := 0; i < 30 && g.AppliedRevision < want && g.FailedRevision < want; i++ {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if g, err = st.Ent.Gate.Get(ctx, gateID); err != nil {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	cur, ready := s.storeSnapshot()
	if ready && cur == st {
		s.startBG(s.resumePendingNodeProbes)
		s.startBG(s.resumePendingExits)
		s.checkReachability(ctx, nodeID)
	}
}

// 单节点检查与定时批量检查使用同一条协议实测路径。
func (s *Server) checkReachability(ctx context.Context, id int) {
	s.checkReachabilities(ctx, []int{id})
}

// CheckReachabilityAll 每 10 分钟检查全部启用的节点（维护任务调用；后台进行，不占维护锁）。
func (s *Server) CheckReachabilityAll(ctx context.Context, now time.Time) {
	if now.Minute()%10 != 0 || !s.reachRunning.TryLock() {
		return
	}
	ids, err := s.Store.Ent.Node.Query().Where(node.EnabledEQ(true)).IDs(ctx)
	if err != nil {
		s.reachRunning.Unlock()
		return
	}
	traced := ctx
	started := s.startBG(func(bg context.Context) {
		defer s.reachRunning.Unlock()
		if _, ready := s.storeSnapshot(); !ready {
			return
		}
		runCtx, stopWatch := cancelOnStop(inheritTrace(bg, traced), s.events.stopped())
		defer stopWatch()
		s.checkStaleReachabilities(runCtx, ids, 5*time.Minute)
	})
	if !started {
		s.reachRunning.Unlock()
	}
}

// 多个公网 IPv4 无法确定客户端应连接哪一个，留给管理员选择。
func (s *Server) localPublicHost() (string, error) {
	addrs, err := s.localInterfaceAddrsFn()()
	if err != nil {
		return "", err
	}
	host := ""
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.To4() == nil || !publicAddr(ipn.IP) {
			continue
		}
		ip := ipn.IP.String()
		if host != "" && host != ip {
			return "", nil
		}
		host = ip
	}
	return host, nil
}

// publicHostHint 是单机安装时建议的公网地址：本机网卡上的唯一公网 IPv4。
func (s *Server) publicHostHint(g *ent.Gate) string {
	if g.PublicHost != "" || !colocated(g) {
		return ""
	}
	host, _ := s.localPublicHost()
	return host
}

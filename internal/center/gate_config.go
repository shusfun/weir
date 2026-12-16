package center

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

const scoutProbeSecretResourceKind = "scout-probe-secret"

func userKey(uid int) string { return fmt.Sprintf("u%d", uid) }

func directIPv4(g *ent.Gate) string {
	if g == nil || g.Host == nil {
		return "1"
	}
	health, _ := g.Host["health"].(map[string]any)
	if v, ok := health["ipv6"].(bool); ok && v {
		return "0"
	}
	return "1"
}

// compileGateConfig 把数据库状态编译成某台 Gate 的完整期望配置。
// 停用的用户、链接、链式代理不下发凭据；到期与额度由 Gate 依据配置在本地执行。
func (s *Server) compileGateConfig(ctx context.Context, g *ent.Gate) (contracts.GateConfig, error) {
	if g.Role == gate.RoleScout {
		return contracts.GateConfig{
			Revision:  g.ConfigRevision,
			Version:   buildinfo.Version,
			TraceID:   taskTrace(ctx),
			Inbounds:  []contracts.Inbound{},
			EdgeFront: nil,
			Budgets:   map[string]contracts.GateBudget{},
			Meta:      map[string]string{"role": contracts.GateRoleScout},
		}, nil
	}
	g, err := s.ensureStatsPorts(ctx, g)
	if err != nil {
		return contracts.GateConfig{}, err
	}
	cfg := contracts.GateConfig{
		Revision: g.ConfigRevision, Version: buildinfo.Version, TraceID: taskTrace(ctx),
		Ports:   contracts.PortPlan{XrayStats: g.XrayStatsPort, SingboxStats: g.SingboxStatsPort},
		Budgets: map[string]contracts.GateBudget{}, Meta: map[string]string{"dns": "doh", "direct_ipv4": directIPv4(g)},
	}
	nodes, err := s.Store.Ent.Node.Query().Where(node.GateIDEQ(g.ID), node.EnabledEQ(true)).Order(ent.Asc(node.FieldID)).All(ctx)
	if err != nil {
		return cfg, err
	}
	need, byID, nodeRejectUDP, ids, certs := map[string]bool{}, map[int]*ent.Node{}, map[int]bool{}, []int{}, map[int]bool{}
	for _, n := range nodes {
		byID[n.ID] = n
		if supported, known := s.nodeUDP(ctx, n); known && !supported {
			nodeRejectUDP[n.ID] = true
		}
		if !clientAuthorizableNode(n) {
			continue
		}
		settings := kernelNodeSettings(n.Settings)
		if nodeRejectUDP[n.ID] {
			settings["reject_udp"] = true
		}
		in := contracts.Inbound{ID: int64(n.ID), Tag: nodeTag(n.ID), Kernel: n.Kernel, Protocol: n.Protocol, Port: nodePort(n), Network: n.Network, Security: n.Security, Settings: settings}
		if n.CertID != nil {
			in.CertID = int64(*n.CertID)
			if !certs[*n.CertID] {
				certs[*n.CertID] = true
				ct, err := s.Store.Ent.Certificate.Get(ctx, *n.CertID)
				if err != nil {
					return cfg, fmt.Errorf("node %d certificate: %w", n.ID, err)
				}
				ref := contracts.CertRef{ID: int64(ct.ID), SHA256: ct.Sha256}
				if ct.Source == certificate.SourcePanel {
					// 1Panel 证书：私钥只在 Gate 本机，1Panel 续签后摘要会变；摘要不进配置，免得每次续签都重新下发。
					ref.SHA256, ref.Panel = "", ct.Domain
				}
				cfg.Certs = append(cfg.Certs, ref)
			}
		}
		cfg.Inbounds = append(cfg.Inbounds, in)
		need[n.Kernel] = true
		ids = append(ids, n.ID)
	}
	chainKeys := map[int][]string{}
	if len(ids) > 0 {
		if chainKeys, err = s.addCredentials(ctx, g, &cfg, ids); err != nil {
			return cfg, err
		}
	}
	nodeRoutes, err := s.compileRoutes(ctx, g, &cfg, nodes, chainKeys)
	if err != nil {
		return cfg, err
	}
	if err = s.compileUoTReceiversWithNodes(ctx, g, &cfg, need, byID, nodeRoutes, nodeRejectUDP); err != nil {
		return cfg, err
	}
	if err = s.compileOutboundBridges(ctx, g, &cfg, need); err != nil {
		return cfg, err
	}
	if cfg.Kernels, cfg.Drivers, err = s.gateKernels(ctx, g, need); err != nil {
		return cfg, err
	}
	guardGroups(&cfg, need)
	if err = s.compileDomainObservers(ctx, g, &cfg); err != nil {
		return cfg, err
	}
	if caps, err := s.Store.Tasks.Capabilities(ctx, g.ID); err == nil && caps.ConfigFeatures[contracts.ConfigFirewall] >= 1 {
		cfg.Firewall = contracts.InboundFirewall(cfg.Inbounds)
	}
	if err = s.compileBrowserTest(ctx, g, &cfg); err != nil {
		return cfg, err
	}
	if err = s.compileEdgeFront(ctx, g, nodes, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (s *Server) ensureScoutProbeSecret(ctx context.Context, gateID int) (*contracts.ScoutProbeSecret, error) {
	now := time.Now().UTC()
	row, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(scoutProbeSecretResourceKind), resource.KeyEQ(itoa(gateID))).
		Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if row != nil {
		var sec contracts.ScoutProbeSecret
		if decodeResourceData(row.Data, &sec) == nil && sec.Validate() == nil && sec.ExpiresAt.After(now.Add(time.Hour)) {
			return &sec, nil
		}
	}
	sec := contracts.ScoutProbeSecret{
		KeyID:     randomToken(8),
		Secret:    randomToken(32),
		ExpiresAt: now.Add(24 * time.Hour),
	}
	data := map[string]any{
		"key_id":     sec.KeyID,
		"secret":     sec.Secret,
		"expires_at": sec.ExpiresAt,
	}
	if row == nil {
		err = s.Store.Ent.Resource.Create().
			SetKind(scoutProbeSecretResourceKind).
			SetKey(itoa(gateID)).
			SetOwnerID(gateID).
			SetData(data).
			OnConflictColumns(resource.FieldKind, resource.FieldKey).
			UpdateNewValues().
			Exec(ctx)
	} else {
		err = row.Update().SetData(data).Exec(ctx)
	}
	if err != nil {
		return nil, err
	}
	return &sec, nil
}

func (s *Server) compileEdgeFront(ctx context.Context, g *ent.Gate, nodes []*ent.Node, cfg *contracts.GateConfig) error {
	var edgeNodes []*ent.Node
	poolIDSet := map[int]bool{}
	var poolIDs []int
	for _, n := range nodes {
		if !n.Enabled || !clientAuthorizableNode(n) || !hasNodeEdgePool(n) {
			continue
		}
		edgeNodes = append(edgeNodes, n)
		pid := *n.EdgePoolID
		if !poolIDSet[pid] {
			poolIDSet[pid] = true
			poolIDs = append(poolIDs, pid)
		}
	}
	if len(edgeNodes) == 0 {
		if _, err := s.ensureEdgeBackendPortsDB(ctx, s.Store.Ent, g, nil); err != nil {
			return err
		}
		return nil
	}
	backendPorts, err := s.ensureEdgeBackendPortsDB(ctx, s.Store.Ent, g, edgeNodes)
	if err != nil {
		return err
	}
	secret, err := s.ensureScoutProbeSecret(ctx, g.ID)
	if err != nil {
		return err
	}
	cands, err := s.Store.Ent.EdgeCandidate.Query().
		Where(
			edgecandidate.PoolIDIn(poolIDs...),
			edgecandidate.StateIn(edgecandidate.StateActive, edgecandidate.StateShadow),
		).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		return err
	}
	candsByPool := map[int][]*ent.EdgeCandidate{}
	for _, cd := range cands {
		candsByPool[cd.PoolID] = append(candsByPool[cd.PoolID], cd)
	}

	type listenerKey struct {
		port   int
		certID int64
	}
	type listenerAcc struct {
		snis   map[string]bool
		routes []contracts.EdgeFrontRoute
	}
	byListener := map[listenerKey]*listenerAcc{}
	for _, n := range edgeNodes {
		if n.CertID == nil || *n.CertID <= 0 {
			continue
		}
		lk := listenerKey{port: nodePort(n), certID: int64(*n.CertID)}
		acc := byListener[lk]
		if acc == nil {
			acc = &listenerAcc{snis: map[string]bool{}, routes: []contracts.EdgeFrontRoute{}}
			byListener[lk] = acc
		}
		if host := normalizeEdgeAddr(nodeSetting(n.Settings, "cdn_host")); host != "" {
			acc.snis[host] = true
		}
		if sni := normalizeEdgeAddr(nodeSetting(n.Settings, "tls_sni")); sni != "" {
			acc.snis[sni] = true
		}
		var origPath, origServiceName string
		switch n.Network {
		case contracts.EdgeTransportWS:
			origPath = firstNonEmpty(nodeSetting(n.Settings, "ws_path"), "/")
		case contracts.EdgeTransportHTTPUpgrade:
			origPath = firstNonEmpty(nodeSetting(n.Settings, "httpupgrade_path"), nodeSetting(n.Settings, "ws_path"), "/")
		case contracts.EdgeTransportXHTTP:
			origPath = firstNonEmpty(nodeSetting(n.Settings, "xhttp_path"), "/")
		case contracts.EdgeTransportGRPC:
			origServiceName = nodeSetting(n.Settings, "grpc_service_name")
		}
		bPort := backendPorts[n.ID]
		for _, cd := range candsByPool[*n.EdgePoolID] {
			route := contracts.EdgeFrontRoute{
				NodeID:          int64(n.ID),
				CandidateCode:   cd.Code,
				Transport:       n.Network,
				BackendPort:     bPort,
				OrigPath:        origPath,
				OrigServiceName: origServiceName,
			}
			if n.Network == contracts.EdgeTransportGRPC {
				prefix := fmt.Sprintf("w-%d-%s-", n.ID, cd.Code)
				route.LinkTagPrefix = prefix
				route.PathPrefix = "/" + prefix
			} else {
				route.PathPrefix = fmt.Sprintf("/w/%d/%s/", n.ID, cd.Code)
			}
			acc.routes = append(acc.routes, route)
		}
	}
	keys := make([]listenerKey, 0, len(byListener))
	for lk := range byListener {
		keys = append(keys, lk)
	}
	slices.SortFunc(keys, func(a, b listenerKey) int {
		if a.port != b.port {
			return a.port - b.port
		}
		return int(a.certID - b.certID)
	})
	listeners := make([]contracts.EdgeFrontListener, 0, len(keys))
	for _, lk := range keys {
		acc := byListener[lk]
		snis := make([]string, 0, len(acc.snis))
		for sni := range acc.snis {
			snis = append(snis, sni)
		}
		sort.Strings(snis)
		listeners = append(listeners, contracts.EdgeFrontListener{
			Port:   lk.port,
			CertID: lk.certID,
			SNIs:   snis,
			Routes: acc.routes,
		})
	}
	ef := contracts.EdgeFrontConfig{
		Listeners:         listeners,
		TrustedCloudflare: contracts.DefaultCloudflareCIDRs(),
		ScoutProbeSecret:  secret,
	}
	if err := ef.Validate(); err != nil {
		return err
	}
	cfg.EdgeFront = &ef
	return nil
}

func kernelNodeSettings(src map[string]any) map[string]any {
	settings := make(map[string]any, len(src))
	for k, v := range src {
		if k != "cdn_host" {
			settings[k] = v
		}
	}
	return settings
}

// guardGroups：「一组」出口保存时已确认内核支持自动切换；之后内核换成不支持的版本时，只把这一组改成丢弃并提示，
// 不让整份配置生成失败，也不悄悄退回单个节点。
func guardGroups(cfg *contracts.GateConfig, kernels map[string]bool) {
	var why string
	for k := range kernels {
		p, err := kernelconf.ParseDriver(cfg.Drivers[k])
		if err != nil {
			why = k + " 驱动无效"
			break
		}
		for _, f := range groupFeatures[k] {
			if !p.Has(f) {
				why = k + " " + p.MinVersion + " 不支持出口自动切换（驱动没有 " + f + "）"
			}
		}
	}
	if why == "" {
		return
	}
	for i, o := range cfg.Outbounds {
		if o.Protocol == "group" {
			cfg.Outbounds[i] = contracts.Outbound{ID: o.ID, Tag: o.Tag, Protocol: "blackhole"}
			cfg.Meta[o.Tag] = why + "，暂时丢弃经这一组的流量"
		}
	}
}

// addCredentials 下发本 Gate 节点上的凭据与相关用户的额度；返回各自建链式代理的凭据，供生成路由。
func (s *Server) addCredentials(ctx context.Context, g *ent.Gate, cfg *contracts.GateConfig, nodeIDs []int) (map[int][]string, error) {
	creds, err := s.Store.Ent.Credential.Query().Where(credential.NodeIDIn(nodeIDs...)).Order(ent.Asc(credential.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	users, links, chains := map[int]*ent.User{}, map[int]*ent.Link{}, map[int]*ent.Chain{}
	chainKeys := map[int][]string{}
	for _, c := range creds {
		if c.ProbeParentID != nil {
			continue
		}
		item := contracts.Credential{ID: int64(c.ID), InboundID: int64(c.NodeID), StatsKey: c.StatsKey, UUID: c.UUID, Password: c.Password}
		if c.Internal {
			if c.Purpose == "probe" {
				if c.ExpiresAt != nil {
					continue
				}
				if item.UUID, err = s.reveal(c.UUID); err != nil {
					return nil, err
				}
				if item.Password, err = s.reveal(c.Password); err != nil {
					return nil, err
				}
			}
			item.UserKey, item.Internal = "internal", true
			cfg.Credentials = append(cfg.Credentials, item)
			continue
		}
		if c.UserID == nil {
			continue
		}
		u, ok := users[*c.UserID]
		if !ok {
			if u, err = s.Store.Ent.User.Get(ctx, *c.UserID); err != nil {
				return nil, err
			}
			users[u.ID] = u
		}
		key := userKey(u.ID)
		if !u.Enabled {
			item.UserKey = key
			item.Revoke = "disabled"
			cfg.Credentials = append(cfg.Credentials, item)
			continue
		}
		var lk *ent.Link
		if c.LinkID != nil {
			l, ok := links[*c.LinkID]
			if !ok {
				if l, err = s.Store.Ent.Link.Get(ctx, *c.LinkID); err != nil {
					return nil, err
				}
				links[l.ID] = l
			}
			if !l.Enabled {
				item.UserKey = key
				item.Revoke = "disabled"
				cfg.Credentials = append(cfg.Credentials, item)
				continue
			}
			lk = l
		}
		if c.ChainID != nil {
			ch, ok := chains[*c.ChainID]
			if !ok {
				if ch, err = s.Store.Ent.Chain.Get(ctx, *c.ChainID); err != nil {
					return nil, err
				}
				chains[ch.ID] = ch
			}
			if !ch.Enabled || !u.AllowChain {
				continue
			}
			chainKeys[ch.ID] = append(chainKeys[ch.ID], c.StatsKey)
		}
		item.UserKey = key
		item.StartsAt, item.ExpiresAt = linkWindow(u, lk)
		cfg.Credentials = append(cfg.Credentials, item)
		if _, done := cfg.Budgets[key]; done {
			continue
		}
		if u.Unlimited {
			cfg.Budgets[key] = contracts.GateBudget{Unlimited: true}
			continue
		}
		// 尚无额度记录时按 0 下发（该用户在本 Gate 暂不可用），由额度重新分配补上。
		b, err := s.Store.Ent.Budget.Query().Where(budget.UserIDEQ(u.ID), budget.GateIDEQ(g.ID)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if b != nil {
			cfg.Budgets[key] = contracts.GateBudget{Allocated: b.Allocated, Used: b.Used}
		} else {
			cfg.Budgets[key] = contracts.GateBudget{}
		}
	}
	return chainKeys, nil
}

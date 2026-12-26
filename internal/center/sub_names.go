package center

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

var countryShortNames = map[string]string{
	"CN": "中国", "HK": "香港", "MO": "澳门", "TW": "台湾", "JP": "日本", "KR": "韩国", "SG": "新加坡", "MY": "马来西亚", "TH": "泰国", "VN": "越南", "PH": "菲律宾", "ID": "印度尼西亚", "IN": "印度", "PK": "巴基斯坦", "BD": "孟加拉国", "NP": "尼泊尔", "LK": "斯里兰卡", "KH": "柬埔寨", "LA": "老挝", "MM": "缅甸", "MN": "蒙古", "KZ": "哈萨克斯坦", "UZ": "乌兹别克斯坦",
	"US": "美国", "CA": "加拿大", "MX": "墨西哥", "BR": "巴西", "AR": "阿根廷", "CL": "智利", "CO": "哥伦比亚", "PE": "秘鲁", "PA": "巴拿马", "CR": "哥斯达黎加",
	"GB": "英国", "DE": "德国", "FR": "法国", "NL": "荷兰", "BE": "比利时", "LU": "卢森堡", "CH": "瑞士", "AT": "奥地利", "IT": "意大利", "ES": "西班牙", "PT": "葡萄牙", "IE": "爱尔兰", "SE": "瑞典", "NO": "挪威", "FI": "芬兰", "DK": "丹麦", "IS": "冰岛", "PL": "波兰", "CZ": "捷克", "SK": "斯洛伐克", "HU": "匈牙利", "RO": "罗马尼亚", "BG": "保加利亚", "GR": "希腊", "TR": "土耳其", "UA": "乌克兰", "RU": "俄罗斯", "EE": "爱沙尼亚", "LV": "拉脱维亚", "LT": "立陶宛", "RS": "塞尔维亚", "HR": "克罗地亚", "SI": "斯洛文尼亚", "AL": "阿尔巴尼亚", "MD": "摩尔多瓦", "BY": "白俄罗斯",
	"AU": "澳大利亚", "NZ": "新西兰", "AE": "阿联酋", "SA": "沙特阿拉伯", "IL": "以色列", "IR": "伊朗", "IQ": "伊拉克", "QA": "卡塔尔", "BH": "巴林", "OM": "阿曼", "JO": "约旦", "ZA": "南非", "EG": "埃及", "NG": "尼日利亚", "KE": "肯尼亚", "MA": "摩洛哥", "TN": "突尼斯", "MU": "毛里求斯", "SC": "塞舌尔",
}

func subscriptionPlace(p geoPlace) string {
	if !p.Known || p.Country == "" {
		return "地区未知"
	}
	code := strings.ToUpper(p.Country)
	if code == "US" {
		switch {
		case p.Lon < -104:
			return "美西"
		case p.Lon > -87:
			return "美东"
		default:
			return "美中"
		}
	}
	if name := countryShortNames[code]; name != "" {
		return name
	}
	return code
}

type subscriptionEntry struct {
	Entry
	node       *ent.Node
	gate       *ent.Gate
	credential *ent.Credential
	chain      *ent.Chain
	exit       *ent.Exit
	candidate  *ent.EdgeCandidate
	linkTag    string
	edgeOrder  int
}

func (s *Server) selectSubscriptionEntries(ctx context.Context, u *ent.User, l *ent.Link) ([]subscriptionEntry, error) {
	out, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l)
	return out, err
}

func selectEdgeCandidatesForSubscription(
	linkID int,
	nodeID int,
	bucketID string,
	now time.Time,
	policy contracts.EdgePoolPolicy,
	activeCands []*ent.EdgeCandidate,
	shadowCands []*ent.EdgeCandidate,
	scores map[string]*ent.EdgeScore,
	globalScores map[string]*ent.EdgeScore,
) []*ent.EdgeCandidate {
	if len(activeCands) == 0 && len(shadowCands) == 0 {
		return nil
	}
	freshNow := now.UTC()
	scoreOf := func(code string) (composite float64, reach float64, has bool) {
		sc := scores[code]
		if !edgeScoreFreshAt(sc, freshNow) {
			sc = nil
		}
		if sc == nil {
			if candGlobal := globalScores[code]; edgeScoreFreshAt(candGlobal, freshNow) {
				sc = candGlobal
			}
		}
		if sc != nil && sc.CompositeScore != nil {
			r := 0.0
			if sc.Reachability != nil {
				r = *sc.Reachability
			}
			return *sc.CompositeScore, r, true
		}
		return 0, 0, false
	}
	sortCandidates := func(cands []*ent.EdgeCandidate) []*ent.EdgeCandidate {
		sorted := slices.Clone(cands)
		slices.SortStableFunc(sorted, func(a, b *ent.EdgeCandidate) int {
			ca, ra, ha := scoreOf(a.Code)
			cb, rb, hb := scoreOf(b.Code)
			if ha != hb {
				if ha {
					return -1
				}
				return 1
			}
			if ha {
				if c := cmp.Compare(cb, ca); c != 0 {
					return c
				}
				if c := cmp.Compare(rb, ra); c != 0 {
					return c
				}
			}
			if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		return sorted
	}
	sortedActive := sortCandidates(activeCands)
	topK := policy.TopK
	if topK <= 0 {
		topK = contracts.DefaultEdgePoolPolicy().TopK
	}
	actualTopK := min(topK, len(sortedActive))
	// TopK 严格只从 active 候选选取；shadow 只能进入探索槽位，严禁越权替补 TopK。
	selected := slices.Clone(sortedActive[:actualTopK])
	restActive := sortedActive[actualTopK:]
	if policy.ExploreRatioPct <= 0 {
		return selected
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%d:%d:%s:%d", linkID, nodeID, bucketID, now.UTC().Truncate(time.Hour).Unix())
	hashVal := h.Sum64()
	scaled := actualTopK * policy.ExploreRatioPct
	slots := scaled / 100
	if int(hashVal%100) < scaled%100 {
		slots++
	}
	forcedShadowExplore := false
	if policy.MinUsers == 1 && policy.ExploreRatioPct > 0 && len(shadowCands) > 0 && slots == 0 {
		slots = 1
		forcedShadowExplore = true
	}
	if slots <= 0 {
		return selected
	}
	sortedShadow := sortCandidates(shadowCands)
	if forcedShadowExplore {
		pick := int((hashVal / 100) % uint64(len(sortedShadow)))
		return append(selected, sortedShadow[pick])
	}
	explorePool := append(slices.Clone(restActive), sortedShadow...)
	if len(explorePool) == 0 {
		return selected
	}
	if slots > len(explorePool) {
		slots = len(explorePool)
	}
	start := int((hashVal / 100) % uint64(len(explorePool)))
	for i := 0; i < slots; i++ {
		selected = append(selected, explorePool[(start+i)%len(explorePool)])
	}
	return selected
}

func (s *Server) selectSubscriptionEntriesWithBucket(ctx context.Context, u *ent.User, l *ent.Link) ([]subscriptionEntry, string, error) {
	bucketID := s.resolveSubscriptionBucket(l, subscriptionClientIPFromContext(ctx))
	linkTag := ""
	if l != nil && l.EdgeLinkTag != nil {
		linkTag = strings.TrimSpace(*l.EdgeLinkTag)
	}
	creds, err := s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l.ID), credential.InternalEQ(false), credential.ProbeParentIDIsNil()).Order(ent.Asc(credential.FieldNodeID), ent.Asc(credential.FieldID)).All(ctx)
	if err != nil {
		return nil, "", err
	}
	disabled := map[string]bool{}
	for _, t := range loadPolicy(u).Disabled {
		disabled[t] = true
	}
	ti := s.typeIndex(ctx)
	authorized, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return nil, "", err
	}
	viaExit := map[int]bool{}
	if u.AllowChain {
		for _, c := range creds {
			if c.ChainID != nil {
				ch, err := s.Store.Ent.Chain.Get(ctx, *c.ChainID)
				if err == nil && ch.Enabled && s.exitPolicy(ctx, ch.ExitID) != "" {
					viaExit[c.NodeID] = true
				}
			}
		}
	}
	edgeNodeIDs := []int{}
	seenEdgeNode := map[int]bool{}
	for _, c := range creds {
		n := authorized[c.NodeID]
		if n != nil && n.Enabled && hasNodeEdgePool(n) && !seenEdgeNode[n.ID] {
			seenEdgeNode[n.ID] = true
			edgeNodeIDs = append(edgeNodeIDs, n.ID)
		}
	}
	now := time.Now()
	nowUTC := now.UTC()
	scoresByNodeBucket := map[int]map[string]*ent.EdgeScore{}
	scoresByNodeGlobal := map[int]map[string]*ent.EdgeScore{}
	if len(edgeNodeIDs) > 0 {
		buckets := []string{netbucket.BucketGlobal}
		if bucketID != "" && bucketID != netbucket.BucketGlobal {
			buckets = append(buckets, bucketID)
		}
		scoreRows, err := s.Store.Ent.EdgeScore.Query().
			Where(
				edgescore.NodeIDIn(edgeNodeIDs...),
				edgescore.BucketIDIn(buckets...),
				edgescore.ComputedAtGTE(nowUTC.Add(-edgeScoreMaxAge)),
			).
			All(ctx)
		if err != nil {
			return nil, "", err
		}
		for _, sc := range scoreRows {
			if sc.BucketID == netbucket.BucketGlobal {
				if scoresByNodeGlobal[sc.NodeID] == nil {
					scoresByNodeGlobal[sc.NodeID] = map[string]*ent.EdgeScore{}
				}
				scoresByNodeGlobal[sc.NodeID][sc.CandidateCode] = sc
			}
			if sc.BucketID == bucketID {
				if scoresByNodeBucket[sc.NodeID] == nil {
					scoresByNodeBucket[sc.NodeID] = map[string]*ent.EdgeScore{}
				}
				scoresByNodeBucket[sc.NodeID][sc.CandidateCode] = sc
			}
		}
	}

	out := []subscriptionEntry{}
	pools := map[int]*ent.EdgePool{}
	poolCands := map[int][]*ent.EdgeCandidate{}
	for _, c := range creds {
		if authorized[c.NodeID] == nil {
			continue
		}
		n, err := s.Store.Ent.Node.Get(ctx, c.NodeID)
		if err != nil || !n.Enabled {
			continue
		}
		typ := ti.of(n).Key
		if disabled[typ] || c.ChainID == nil && viaExit[c.NodeID] {
			continue
		}
		g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil || g.Status != "active" {
			continue
		}
		eid := n.ExitID
		var ch *ent.Chain
		if c.ChainID != nil {
			if !u.AllowChain {
				continue
			}
			ch, err = s.Store.Ent.Chain.Get(ctx, *c.ChainID)
			if err != nil || !ch.Enabled || ch.UserID != u.ID || ch.EntryNodeID != n.ID {
				continue
			}
			eid = ch.ExitID
		}
		ex, err := s.Store.Ent.Exit.Get(ctx, eid)
		if err != nil {
			return nil, "", err
		}
		if !ex.Enabled {
			continue
		}
		baseRef := "node:" + itoa(n.ID)
		if ch != nil && ex.PolicyType == "" {
			baseRef = "chain:" + itoa(ch.ID)
		}
		supported, known := s.exitUDPOnGate(ctx, eid, n.GateID, map[int]bool{})
		if ch == nil {
			supported, known = s.nodeRouteUDP(ctx, n, &u.ID, false, map[int]bool{})
		}
		if n.Protocol == "http" || n.Protocol == "shadowtls" {
			supported, known = false, true
		}
		var udpPtr *bool
		if known {
			v := supported
			udpPtr = &v
		}
		makeEntry := func(host, ref string, cand *ent.EdgeCandidate, shadow bool, order int) subscriptionEntry {
			item := subscriptionEntry{
				Entry: Entry{
					Ref:               ref,
					NodeID:            n.ID,
					ChainID:           0,
					EdgeCandidateCode: "",
					Shadow:            shadow,
					Chained:           ex.Kind != "freedom",
					Protocol:          n.Protocol,
					Type:              typ,
					Host:              host,
					Port:              nodePort(n),
					UUID:              c.UUID,
					Password:          c.Password,
					UDP:               udpPtr,
				},
				node:       n,
				gate:       g,
				credential: c,
				chain:      ch,
				exit:       ex,
				candidate:  cand,
				linkTag:    linkTag,
				edgeOrder:  order,
			}
			if ch != nil {
				item.ChainID = ch.ID
			}
			if cand != nil {
				item.EdgeCandidateCode = cand.Code
				if cand.Port > 0 {
					item.Port = cand.Port
				}
			}
			return item
		}

		if !hasNodeEdgePool(n) {
			out = append(out, makeEntry(g.PublicHost, baseRef, nil, false, 0))
			continue
		}
		pool, loaded := pools[n.ID]
		if !loaded {
			pool, err = s.nodeEdgePool(ctx, n)
			if err != nil {
				return nil, "", err
			}
			pools[n.ID] = pool
			if pool != nil {
				poolCands[pool.ID], err = s.nodeEdgeCandidates(ctx, pool.ID)
				if err != nil {
					return nil, "", err
				}
			}
		}
		if nodeHasEffectiveDirectRoute(n) {
			out = append(out, makeEntry(g.PublicHost, baseRef, nil, false, 0))
		}
		if pool == nil {
			continue
		}
		var activeCands, shadowCands []*ent.EdgeCandidate
		for _, cd := range poolCands[pool.ID] {
			switch contracts.EdgeCandidateState(cd.State) {
			case contracts.EdgeCandidateActive:
				activeCands = append(activeCands, cd)
			case contracts.EdgeCandidateShadow:
				shadowCands = append(shadowCands, cd)
			}
		}
		chosen := selectEdgeCandidatesForSubscription(l.ID, n.ID, bucketID, now, edgePoolPolicyFromEnt(pool), activeCands, shadowCands, scoresByNodeBucket[n.ID], scoresByNodeGlobal[n.ID])
		for idx, cd := range chosen {
			out = append(out, makeEntry(cd.Addr, baseRef+":edge:"+cd.Code, cd, false, idx+1))
		}
	}
	slices.SortStableFunc(out, func(a, b subscriptionEntry) int {
		if a.NodeID != b.NodeID {
			return cmp.Compare(a.NodeID, b.NodeID)
		}
		if a.ChainID != b.ChainID {
			return cmp.Compare(a.ChainID, b.ChainID)
		}
		return cmp.Compare(a.edgeOrder, b.edgeOrder)
	})
	return out, bucketID, nil
}

func (s *Server) nameSubscriptionEntries(ctx context.Context, u *ent.User, es []subscriptionEntry) {
	if len(es) == 0 {
		return
	}
	isAdmin := u != nil && u.Role == user.RoleAdmin
	viewerID := 0
	if u != nil {
		viewerID = u.ID
	}
	reader := s.liveNodeViewReader(ctx)
	reader.presets = s.presetMap(ctx, nil)
	type nodeKey struct {
		gateID, nodeID int
		node           *ent.Node
	}
	defaultByNode := map[nodeKey]bool{}
	defaultCount := map[int]int{}
	defaultNames := make([]bool, len(es))
	for i, e := range es {
		if e.gate == nil || e.node == nil || e.chain != nil || e.Chained || e.exit != nil && e.exit.Kind != "freedom" {
			continue
		}
		key := nodeKey{gateID: e.gate.ID, nodeID: e.node.ID}
		if key.nodeID == 0 {
			key.node = e.node
		}
		defaultName, seen := defaultByNode[key]
		if !seen {
			defaultName = reader.isDefaultDirectNodeName(e.node, e.gate, e.exit)
			if !isAdmin && !defaultName {
				gateName := strings.TrimSpace(e.gate.Name)
				defaultName = gateName != "" && strings.Contains(strings.TrimSpace(e.node.Name), gateName)
			}
			defaultByNode[key] = defaultName
			if defaultName {
				defaultCount[e.gate.ID]++
			}
		}
		defaultNames[i] = defaultName
	}
	counts := map[string]int{}
	for i := range es {
		e := &es[i]
		defaultName := defaultNames[i]
		if e.chain != nil || e.Chained {
			defaultName = reader.isDefaultDirectNodeName(e.node, e.gate, e.exit)
		}
		if isAdmin {
			e.Name = reader.nodeDisplayNameWithDefault(e.node, e.gate, e.exit, e.chain, defaultName)
		} else {
			e.Name = reader.memberSubscriptionNodeDisplayName(e.node, e.gate, e.exit, e.chain, viewerID, defaultName)
		}
		if defaultNames[i] && defaultCount[e.gate.ID] > 1 {
			if tag := nodeShortTransportTag(e.node); tag != "" {
				e.Name += " · " + tag
			}
		}
		if e.candidate != nil {
			e.Name += " · " + firstNonEmpty(e.candidate.Label, formatEdgeAddrPort(e.candidate.Addr, e.candidate.Port))
		}
		counts[e.Name]++
	}
	used := map[string]bool{}
	for i := range es {
		used[es[i].Name] = true
	}
	seq := map[string]int{}
	for i := range es {
		base := es[i].Name
		if counts[base] > 1 {
			for {
				seq[base]++
				cand := fmt.Sprintf("%s %02d", base, seq[base])
				if !used[cand] {
					used[cand] = true
					es[i].Name = cand
					break
				}
			}
		}
	}
}

func (s *Server) renderSubscriptionEntries(ctx context.Context, es []subscriptionEntry) []Entry {
	var edgeSalt string
	var edgeSaltErr error
	hasEdgeCandidate := false
	for _, e := range es {
		if e.candidate != nil && e.Error == "" {
			hasEdgeCandidate = true
			break
		}
	}
	if hasEdgeCandidate {
		if s.Store == nil {
			edgeSaltErr = fmt.Errorf("存储不可用，无法派生优选路由前缀")
		} else {
			edgeSalt, edgeSaltErr = s.Store.EnsureEdgeRouteSalt(ctx)
		}
	}
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		var cert *ent.Certificate
		var err error
		if e.node.CertID != nil {
			cert, err = s.Store.Ent.Certificate.Get(ctx, *e.node.CertID)
			if err != nil {
				e.Error = "证书状态未知"
			} else if ok, why := certUsable(cert, time.Now()); !ok {
				e.Error = why
			}
		}
		if e.Error == "" {
			var dial subscriptionDial
			if e.candidate != nil && edgeSaltErr != nil {
				err = edgeSaltErr
			} else {
				dial, err = nodeEdgeDialWithSalt(edgeSalt, e.node, e.gate, e.candidate, e.linkTag)
			}
			if err == nil {
				e.URI, err = shareLink(e.node, dial, e.credential, e.Name, cert)
			}
			if err != nil {
				e.Error = err.Error()
			}
		}
		out = append(out, e.Entry)
	}
	return out
}

func subscriptionInfoLinks(u *ent.User, l *ent.Link) []string {
	remaining := "剩余 不限"
	if !u.Unlimited {
		if u.Quota <= 0 {
			remaining = "待分配额度"
		} else {
			remaining = fmt.Sprintf("剩余 %.1f GB", float64(max(int64(0), u.Quota-u.Used))/(1<<30))
		}
	}
	expiry := "到期 长期有效"
	if _, end := linkWindow(u, l); end != nil {
		expiry = "到期 " + end.Format("2006-01-02")
	}
	out := []string{}
	for _, text := range []string{remaining, expiry} {
		out = append(out, (&url.URL{Scheme: "trojan", User: url.User("weir-info"), Host: "127.0.0.1:1", RawQuery: "security=none&type=tcp", Fragment: text}).String())
	}
	return out
}

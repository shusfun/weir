package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func policyTargetSet(p contracts.ProxyPolicy) map[string]bool {
	out := map[string]bool{"direct": true, "proxy": true, "auto": true}
	for _, g := range p.Groups {
		out["group:"+itoa(g.ID)] = true
	}
	return out
}

// 只转换内存；首次实际写入时与业务改动一起保存。
func migrateProxyTargets(p contracts.ProxyPolicy) contracts.ProxyPolicy {
	if p.Version >= 3 {
		return p
	}
	valid := policyTargetSet(p)
	old := len(p.Groups) > 0 || len(p.Custom.Entries) > 0 || p.Custom.Pending != nil || p.Custom.Source != ""
	convert := func(entries []contracts.CustomEntry) []contracts.CustomEntry {
		entries = slices.Clone(entries)
		for i := range entries {
			e := &entries[i]
			if e.Target == "reject" {
				e.Enabled = false
				e.Notice = "已不支持拒绝"
			} else if e.Target != "direct" && e.Target != "proxy" && !(p.Custom.Version != 2 && valid[e.Target]) {
				e.Target = "proxy"
			}
		}
		return entries
	}
	p.Custom.Entries = convert(p.Custom.Entries)
	if p.Custom.Pending != nil {
		pending := *p.Custom.Pending
		pending.Entries = convert(pending.Entries)
		p.Custom.Pending = &pending
	}
	for i := range p.Groups {
		if p.Groups[i].IntervalSeconds == 0 {
			p.Groups[i].IntervalSeconds = 60
		}
		if p.Groups[i].Kind == "" {
			p.Groups[i].Kind = "url-test"
		}
	}
	p.TargetMigration = nil
	if old {
		p.TargetMigration = []string{"旧代理目标已统一为走 PROXY；拒绝条目已停用；类别策略与速度选路已移除"}
	}
	p.Version = 3
	return p
}

const groupInterval300MigrationKey = "migration:group-interval-300"

// migrateGroupInterval300 将存量默认 30s 的普通分组幂等升级为 300s，KV 标记确保只执行一次。
func (s *Server) migrateGroupInterval300(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	if _, done, err := s.Store.KV.Get(ctx, groupInterval300MigrationKey); err != nil {
		return err
	} else if done {
		return nil
	}
	users, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		err = s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(u.ID), func(ctx context.Context) error {
			latest, e := s.Store.Ent.User.Get(ctx, u.ID)
			if e != nil {
				if ent.IsNotFound(e) {
					return nil
				}
				return e
			}
			p, e := loadPolicy(latest)
			if e != nil {
				return e
			}
			changed := false
			for i := range p.Groups {
				if p.Groups[i].IntervalSeconds == 30 {
					p.Groups[i].IntervalSeconds = contracts.DefaultGroupIntervalSeconds
					changed = true
				}
			}
			if !changed {
				return nil
			}
			p.Revision++
			pm, e := policyMap(p)
			if e != nil {
				return e
			}
			return latest.Update().SetProxyPolicy(pm).Exec(ctx)
		})
		if err != nil {
			return err
		}
	}
	return s.Store.KV.Set(ctx, groupInterval300MigrationKey, "1", 0)
}

func cloneStringMap(src map[string]string) map[string]string {
	dst := map[string]string{}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

type proxyLine struct {
	Ref        string   `json:"ref"`
	Name       string   `json:"name"`
	NodeID     int      `json:"node_id"`
	ChainID    int      `json:"chain_id,omitempty"`
	GateID     int      `json:"gate_id,omitempty"`
	EntryGroup string   `json:"entry_group,omitempty"`
	GateName   string   `json:"gate_name,omitempty"`
	GateStatus string   `json:"gate_status"`
	Health     string   `json:"health"`
	Why        string   `json:"why,omitempty"`
	Available  bool     `json:"available"`
	Chained    bool     `json:"chained"`
	Reasons    []string `json:"reasons,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

func (s *Server) proxyLines(ctx context.Context, u *ent.User, admin bool) ([]proxyLine, error) {
	return s.proxyLinesWithEligibility(ctx, u, admin, nil)
}

func (s *Server) proxyLinesWithEligibility(ctx context.Context, u *ent.User, admin bool, eligibility map[int]gateEligibilityResult) ([]proxyLine, error) {
	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return nil, err
	}
	chains, err := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID)).Order(ent.Asc(chain.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	pol, ti, err := s.loadPolicyAndTypes(ctx, u)
	if err != nil {
		return nil, err
	}
	defaults := map[int]*ent.Chain{}
	var extra []*ent.Chain
	for _, ch := range chains {
		ex, err := s.Store.Ent.Exit.Get(ctx, ch.ExitID)
		if err != nil {
			return nil, err
		}
		if ex.PolicyType != "" {
			if ch.Enabled && u.AllowChain {
				defaults[ch.EntryNodeID] = ch
			}
		} else {
			extra = append(extra, ch)
		}
	}
	lines := []proxyLine{}
	appendLine := func(n *ent.Node, ch *ent.Chain, ref string, available bool, why string) error {
		g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil {
			return err
		}
		if g.Status != gate.StatusActive {
			available = false
			if admin {
				why = "VPS 已撤销"
			} else {
				why = "节点当前不可用"
			}
		}
		h := s.healthOf(ctx, n, g)
		if ch != nil {
			if p, ok := s.loadExitProbe(ctx, exitOwner(ch.ExitID)); ok && !p.OK {
				h = nodeHealth{Status: "down", Why: "出口实测失败"}
			}
		}
		status := "unknown"
		if g.Status != gate.StatusActive {
			status = "offline"
		} else if g.LastSeenAt != nil {
			if time.Since(*g.LastSeenAt) < gateOnlineTTL {
				status = "online"
			} else {
				status = "offline"
			}
		}
		exitID := n.ExitID
		if ch != nil {
			exitID = ch.ExitID
		}
		ex, err := s.Store.Ent.Exit.Get(ctx, exitID)
		if err != nil {
			return err
		}
		if !ex.Enabled {
			available, why = false, "出口已停用"
		}
		var v map[string]any
		gateName := ""
		if admin {
			v = s.nodeChoice(ctx, n, g, ch)
			gateName = g.Name
		} else {
			v = s.memberNodeChoice(ctx, n, g, ch, u.ID)
		}
		lineWhy := h.Why
		if !admin {
			lineWhy = redactHealthWhy(h)
		}
		line := proxyLine{Ref: ref, Name: fmt.Sprint(v["display_name"]), NodeID: n.ID, GateID: g.ID, GateName: gateName, GateStatus: status, Health: h.Status, Why: lineWhy, Available: available, Chained: ex.Kind != "freedom"}
		if ch != nil {
			line.ChainID = ch.ID
		}
		if why != "" {
			line.Why = why
		}
		// 资格字段须在下方普通用户脱敏清零 GateID 之前填入。
		if res, ok := eligibility[g.ID]; ok {
			line.Reasons, line.Warnings = eligibilityView(res, admin, g.Status == gate.StatusActive)
		} else if g.Status != gate.StatusActive {
			line.Reasons, line.Warnings = eligibilityView(evaluateGateEligibility(gateEligibilityInput{Gate: g}), admin, false)
		}
		lines = append(lines, line)
		return nil
	}
	for _, n := range sortedNodes(nodes) {
		available := n.Enabled && !slices.Contains(pol.Disabled, ti.of(n).Key)
		why := ""
		if !available {
			why = "节点或所属类型已停用"
		}
		if err := appendLine(n, defaults[n.ID], "node:"+itoa(n.ID), available, why); err != nil {
			return nil, err
		}
	}
	for _, ch := range extra {
		n := nodes[ch.EntryNodeID]
		if n == nil {
			continue
		}
		available := n.Enabled && ch.Enabled && u.AllowChain && !slices.Contains(pol.Disabled, ti.of(n).Key)
		why := ""
		if !available {
			why = "链式线路或入口节点已停用"
		}
		if err := appendLine(n, ch, "chain:"+itoa(ch.ID), available, why); err != nil {
			return nil, err
		}
	}
	if !admin && len(lines) > 0 {
		gateIDs := make([]int, 0, len(lines))
		seen := make(map[int]struct{}, len(lines))
		for _, line := range lines {
			if line.GateID == 0 {
				continue
			}
			if _, ok := seen[line.GateID]; !ok {
				seen[line.GateID] = struct{}{}
				gateIDs = append(gateIDs, line.GateID)
			}
		}
		slices.Sort(gateIDs)
		buckets := make(map[int]string, len(gateIDs))
		for i, gid := range gateIDs {
			buckets[gid] = "entry-" + itoa(i+1)
		}
		for i := range lines {
			if lines[i].GateID == 0 {
				continue
			}
			lines[i].EntryGroup = buckets[lines[i].GateID]
			lines[i].GateID = 0
		}
	}
	items, err := s.nodeCatalog(ctx, u, false)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if (item.Kind != "source" && item.Kind != "manual") || !item.Authorized || !item.Selected || item.State.Status == "unavailable" || item.State.Status == "disabled" {
			continue
		}
		name := memberExternalEntryName(item.Protocol)
		if admin {
			name = firstNonEmpty(subout.CleanLabel(item.Name), name)
		}
		lines = append(lines, proxyLine{
			Ref:        item.Ref,
			Name:       name,
			GateStatus: "unknown",
			Health:     "unknown",
			Available:  true,
		})
	}
	return lines, nil
}

func proxyTargetSet(_ []proxyLine, p contracts.ProxyPolicy) map[string]bool {
	return policyTargetSet(p)
}

func (s *Server) proxyTargets(_ context.Context, _ *ent.User, p contracts.ProxyPolicy) (map[string]bool, error) {
	return policyTargetSet(p), nil
}

func groupWithBoundRules(p contracts.ProxyPolicy, g contracts.ProxyGroup) contracts.ProxyGroup {
	target := "group:" + itoa(g.ID)
	var rules []contracts.GroupRule
	for i, e := range p.Custom.Entries {
		if e.Enabled && e.Target == target {
			rules = append(rules, contracts.GroupRule{Kind: e.Kind, Value: e.Value, Order: i})
		}
	}
	g.Rules = rules
	return g
}

func detachDeletedGroupRules(entries []contracts.CustomEntry, groupID int, groupName string) ([]contracts.CustomEntry, bool) {
	target := "group:" + itoa(groupID)
	changed := false
	out := make([]contracts.CustomEntry, 0, len(entries))
	for _, e := range entries {
		if e.Target != target {
			out = append(out, e)
			continue
		}
		changed = true
		if e.Inherited != nil {
			continue
		}
		e.Enabled = false
		e.Target = "proxy"
		e.Notice = fmt.Sprintf("原目标分组「%s」已删除，规则已停用，请重新选择走向", groupName)
		out = append(out, e)
	}
	return out, changed
}

func proxyGroupsView(p contracts.ProxyPolicy, lines []proxyLine, minimums map[int]int, expanded map[int][]string, minIndependent *int) []gin.H {
	byRef := map[string]proxyLine{}
	for _, l := range lines {
		byRef[l.Ref] = l
	}
	usedBy := map[int][]string{}
	for _, e := range p.Custom.Entries {
		if !strings.HasPrefix(e.Target, "group:") {
			continue
		}
		if gid, err := strconv.Atoi(strings.TrimPrefix(e.Target, "group:")); err == nil && gid > 0 {
			usedBy[gid] = append(usedBy[gid], e.Value)
		}
	}
	out := []gin.H{}
	for _, g := range p.Groups {
		members := []gin.H{}
		valid := 0
		candGates := map[string]struct{}{}
		eligGates := map[string]struct{}{}
		addGate := func(m map[string]struct{}, l proxyLine) {
			if l.GateID > 0 {
				m["g:"+itoa(l.GateID)] = struct{}{}
			} else if l.EntryGroup != "" {
				m["e:"+l.EntryGroup] = struct{}{}
			}
		}
		if g.Selector != nil {
			for _, ref := range expanded[g.ID] {
				l := byRef[ref]
				addGate(eligGates, l)
				members = append(members, gin.H{"ref": ref, "line": l, "available": true, "reason": ""})
				valid++
			}
		} else {
			for _, ref := range g.Members {
				l, ok := byRef[ref]
				why := l.Why
				if !ok {
					why = "线路已删除或取消授权"
				} else {
					addGate(candGates, l)
				}
				if ok && l.Available {
					addGate(eligGates, l)
					valid++
				}
				members = append(members, gin.H{"ref": ref, "line": l, "available": ok && l.Available, "reason": why})
			}
		}
		used := usedBy[g.ID]
		if used == nil {
			used = []string{}
		}
		minimum := max(1, minimums[g.ID])
		effective := "reject"
		reason := ""
		if g.Selector != nil {
			if valid > 0 {
				effective = "group:" + itoa(g.ID)
			} else {
				reason = "AI 专线暂无合格入口"
			}
		} else if valid >= minimum {
			effective = "group:" + itoa(g.ID)
		}
		item := gin.H{
			"group":            g,
			"members":          members,
			"valid_members":    valid,
			"eligible_lines":   valid,
			"eligible_gates":   len(eligGates),
			"used_by":          used,
			"effective_target": effective,
		}
		var lowRedundancy any
		if minIndependent != nil {
			low := poolLowRedundancy(len(eligGates), *minIndependent)
			if g.Selector != nil {
				lowRedundancy = low
			} else {
				lowRedundancy = len(g.Members) > 0 && low
			}
		}
		if g.Selector != nil {
			item["candidate_lines"], item["candidate_gates"], item["excluded_count"] = nil, nil, nil
			item["low_redundancy"] = lowRedundancy
		} else {
			candLines := len(g.Members)
			item["candidate_lines"], item["candidate_gates"], item["excluded_count"] = candLines, len(candGates), candLines-valid
			item["low_redundancy"] = lowRedundancy
		}
		if reason != "" {
			item["reason"] = reason
		}
		if g.Selector != nil {
			item["selector"] = g.Selector
		}
		out = append(out, item)
	}
	return out
}

type proxyGroupRequest struct {
	Name            string                        `json:"name"`
	Kind            string                        `json:"kind"`
	Members         []string                      `json:"members"`
	Selector        *contracts.ProxyGroupSelector `json:"selector,omitempty"`
	ToleranceMS     *int                          `json:"tolerance_ms"`
	Revision        *int                          `json:"revision"`
	IntervalSeconds int                           `json:"interval_seconds"`
}

func validateProxyGroup(g contracts.ProxyGroup, p contracts.ProxyPolicy, targets map[string]bool) (string, string) {
	if g.Name == "" || utf8.RuneCountInString(g.Name) > 80 || subout.CleanLabel(g.Name) != g.Name {
		return "name", "名称不能为空，最多 80 个字，不能包含逗号、引号、换行等分隔符"
	}
	if subout.IsReservedGroupName(g.Name) {
		return "name", "名称与内置分组重名"
	}
	for _, other := range p.Groups {
		if other.ID != g.ID && strings.EqualFold(other.Name, g.Name) {
			return "name", "已有同名分组"
		}
	}
	if g.Kind != "select" && g.Kind != "url-test" && g.Kind != "fallback" {
		return "kind", "请选择分组方式"
	}
	if g.Selector != nil {
		if g.Selector.ExitID <= 0 {
			return "selector", "选择器出口编号须大于 0"
		}
		if g.Kind != "fallback" {
			return "selector", "选择器组方式须为 fallback"
		}
		if len(g.Members) > 0 {
			return "members", "选择器组不能指定静态成员"
		}
	} else {
		if len(g.Members) < 1 || len(g.Members) > contracts.MaxGroupMembers {
			return "members", "请选择 1 至 50 条线路"
		}
		seen := map[string]bool{}
		for _, ref := range g.Members {
			if seen[ref] || !subout.IsSelectableMemberRef(ref) || !targets[ref] {
				return "members", "成员只能是已授权且启用的具体线路，不能重复或引用分组"
			}
			seen[ref] = true
		}
	}
	if g.ToleranceMS < 0 || g.ToleranceMS > 10000 {
		return "tolerance_ms", "延迟容差须为 0 至 10000 毫秒"
	}
	if g.IntervalSeconds < 30 || g.IntervalSeconds > 86400 {
		return "interval_seconds", "探测间隔须为 30 至 86400 秒"
	}
	return "", ""
}

func (s *Server) writeProxyGroup(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	id := 0
	var err error
	if c.Request.Method != "POST" {
		id, err = strconv.Atoi(c.Param("group"))
		if err != nil || id <= 0 {
			failure(c, 400, "invalid_id")
			return
		}
	}
	var req proxyGroupRequest
	if !bind(c, &req) {
		return
	}
	ctx := WithRevisionCause(c.Request.Context(), "proxy.group", c.GetInt("user_id"))
	var result contracts.ProxyGroup
	var field, detail string
	conflict := errors.New("proxy revision conflict")
	notFound, invalid, unprocessable := errors.New("group not found"), errors.New("invalid group"), errors.New("unprocessable group")
	isDry := c.GetBool(dryRunKey)
	var dryUser *ent.User
	var dryPolicy contracts.ProxyPolicy
	var dryPreview []string
	err = s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(u.ID), func(ctx context.Context) error {
		latest, e := s.Store.Ent.User.Get(ctx, u.ID)
		if e != nil {
			return e
		}
		latest, e = s.syncGroupInheritanceLocked(ctx, latest, !isDry)
		if e != nil {
			return e
		}
		p, e := loadPolicy(latest)
		if e != nil {
			return e
		}
		if req.Revision == nil || *req.Revision != p.Revision {
			return conflict
		}
		i := slices.IndexFunc(p.Groups, func(g contracts.ProxyGroup) bool { return g.ID == id })
		if id > 0 && i < 0 {
			return notFound
		}
		if c.Request.Method == "DELETE" {
			result = p.Groups[i]
		} else {
			if id == 0 && len(p.Groups) >= contracts.MaxProxyGroups {
				field, detail = "name", "每个用户最多 20 个分组"
				return invalid
			}
			var selector *contracts.ProxyGroupSelector
			if req.Selector != nil {
				copied := *req.Selector
				selector = &copied
			} else if id > 0 && p.Groups[i].Selector != nil && len(req.Members) == 0 {
				copied := *p.Groups[i].Selector
				selector = &copied
			}
			if selector != nil && len(req.Members) > 0 {
				field, detail = "members", "选择器组不能同时指定静态成员"
				return unprocessable
			}
			result = contracts.ProxyGroup{ID: id, Name: strings.TrimSpace(req.Name), Kind: req.Kind, Members: req.Members, Selector: selector, IntervalSeconds: req.IntervalSeconds, ToleranceMS: 50}
			if result.Kind == "" {
				if result.Selector != nil {
					result.Kind = "fallback"
				} else {
					result.Kind = "url-test"
				}
			}
			if req.ToleranceMS != nil {
				result.ToleranceMS = *req.ToleranceMS
			}
			if result.IntervalSeconds == 0 {
				result.IntervalSeconds = contracts.DefaultGroupIntervalSeconds
			}
			var targets map[string]bool
			if result.Selector != nil {
				result.Members = nil
				if result.Selector.ExitID > 0 {
					ex, exErr := s.Store.Ent.Exit.Get(ctx, result.Selector.ExitID)
					if ent.IsNotFound(exErr) {
						field, detail = "selector", "选择器出口不存在"
						return unprocessable
					}
					if exErr != nil {
						return exErr
					}
					if !ex.Enabled {
						field, detail = "selector", "选择器出口已停用"
						return unprocessable
					}
				}
			} else {
				grants, e := s.catalogGrants(ctx, latest.ID)
				if e != nil {
					return e
				}
				for _, ref := range result.Members {
					if subout.IsAirportRef(ref) && !grants[ref] {
						field, detail = "members", "只能选择授权给你的机场节点"
						return unprocessable
					}
				}
				lines, e := s.proxyLines(ctx, latest, s.actorIsAdmin(c))
				if e != nil {
					return e
				}
				targets = map[string]bool{}
				for _, line := range lines {
					if line.Available {
						targets[line.Ref] = true
					}
				}
			}
			field, detail = validateProxyGroup(result, p, targets)
			if field != "" {
				return invalid
			}
		}
		if c.Request.Method == "DELETE" {
			p.Groups = slices.Delete(p.Groups, i, i+1)
			markInheritedGroup(&p, id, groupRejected)
			if updatedEntries, changed := detachDeletedGroupRules(p.Custom.Entries, id, result.Name); changed {
				p.Custom.Entries = updatedEntries
				p.Custom.Revision++
			}
		} else if id > 0 {
			p.Groups[i] = result
			markInheritedGroup(&p, id, groupCustomized)
			target := "group:" + itoa(id)
			for idx := range p.Custom.Entries {
				if p.Custom.Entries[idx].Target == target && p.Custom.Entries[idx].Inherited != nil {
					p.Custom.Entries[idx].Inherited = nil
				}
			}
		} else {
			result.ID = allocateProxyGroupID(&p)
			p.Groups = append(p.Groups, result)
		}
		if isDry {
			dryUser = cloneUserCopy(latest)
			dryPolicy = clonePolicyForSnapshot(p.Normalized())
			dryPreview = []string{"分组「" + result.Name + "」；客户端下次更新订阅时生效"}
			return nil
		}
		p.Revision++
		tx, e := s.Store.Ent.Tx(ctx)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if latest.Role == user.RoleAdmin {
			if e = writeGroupVersion(ctx, tx, latest.ID, groupWithBoundRules(p, result), c.Request.Method == "DELETE"); e != nil {
				return e
			}
		}
		pm, e := policyMap(p)
		if e != nil {
			return e
		}
		if e = tx.User.UpdateOneID(latest.ID).SetProxyPolicy(pm).Exec(ctx); e != nil {
			return e
		}
		if e = tx.Audit.Create().SetActor(c.GetInt("user_id")).SetAction("proxy.group." + strings.ToLower(c.Request.Method)).
			SetTarget("proxy_group:" + itoa(latest.ID) + ":" + itoa(result.ID)).SetResult("ok").SetIP(c.ClientIP()).SetDetail(traceDetail(c)).Exec(ctx); e != nil {
			return e
		}
		return tx.Commit()
	})
	if errors.Is(err, conflict) {
		failure(c, 409, "proxy_revision_conflict")
		return
	}
	if errors.Is(err, notFound) {
		failure(c, 404, "proxy_group_not_found")
		return
	}
	if errors.Is(err, unprocessable) {
		failDetail(c, 422, "invalid_group_"+field, detail, gin.H{"field": field})
		return
	}
	if errors.Is(err, invalid) {
		failDetail(c, 400, "invalid_group_"+field, detail, gin.H{"field": field})
		return
	}
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	if c.Writer.Written() {
		return
	}
	if isDry {
		siteOrigin, oErr := s.siteOriginChecked(c)
		if oErr != nil {
			failInternal(c, 503, "settings_unavailable", oErr)
			return
		}
		impact, pErr := s.previewSubscriptionImpact(withProtectedSiteOrigin(ctx, siteOrigin), s.actorIsAdmin(c), []subCandidate{{
			User:   dryUser,
			Policy: &dryPolicy,
		}})
		if pErr != nil {
			failPreviewImpact(c, pErr)
			return
		}
		dryRun(c, dryResult{Preview: dryPreview, Impact: &impact})
		return
	}
	u, err = s.refreshGroupInheritance(ctx, u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if err := s.clearSubOverride(ctx, u.ID, "proxy.group."+strings.ToLower(c.Request.Method)); err != nil {
		s.failClearSubOverride(c, err)
		return
	}
	savedPol, _ := loadPolicy(u)
	slog.InfoContext(ctx, "proxy group saved",
		"trace", taskTrace(ctx), "operation", "proxy.group."+strings.ToLower(c.Request.Method),
		"user_id", u.ID, "group_id", result.ID, "policy_revision", savedPol.Revision,
		"member_count", len(result.Members), "result", "ok",
		"code.function.name", "writeProxyGroup", "code.file.path", "internal/center/proxy_groups.go")
	v, err := s.proxyView(ctx, u, s.actorIsAdmin(c))
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	v["group_id"] = result.ID
	v["id"] = result.ID
	c.JSON(200, v)
}

func (s *Server) ackProxyMigration(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	var req struct {
		Revision *int `json:"revision"`
	}
	if !bind(c, &req) {
		return
	}
	conflict := errors.New("proxy revision conflict")
	err := s.Store.Lock.Do(c.Request.Context(), "proxy-policy:"+itoa(u.ID), func(ctx context.Context) error {
		latest, err := s.Store.Ent.User.Get(ctx, u.ID)
		if err != nil {
			return err
		}
		p, err := loadPolicy(latest)
		if err != nil {
			return err
		}
		if req.Revision == nil || *req.Revision != p.Revision {
			return conflict
		}
		p.TargetMigration = nil
		p.MigrationConfirmed = true
		if dryRun(c, dryResult{Preview: []string{"确认已阅读目标迁移提示"}}) {
			return nil
		}
		p.Revision++
		pm, err := policyMap(p)
		if err != nil {
			return err
		}
		u, err = latest.Update().SetProxyPolicy(pm).Save(ctx)
		return err
	})
	if errors.Is(err, conflict) {
		failure(c, 409, "proxy_revision_conflict")
		return
	}
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	if c.Writer.Written() {
		return
	}
	s.audit(c, "proxy.migration.ack", "user:"+itoa(u.ID), "ok")
	c.JSON(200, gin.H{"ok": true})
}

// 普通账号访问管理员路径时也留下拒绝记录，路径参数不参与归属判断。
func (s *Server) auditProxyDenied(c *gin.Context) {
	if strings.Contains(c.FullPath(), "/proxy") {
		if u, ok := c.Get("account"); ok {
			if account, ok := u.(*ent.User); ok && account.Role != user.RoleAdmin {
				s.audit(c, "proxy.denied", "user:"+c.Param("uid"), "forbidden")
			}
		}
	}
	c.Next()
}

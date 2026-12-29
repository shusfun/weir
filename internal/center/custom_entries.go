package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/text/width"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

// 新清单只去重，不精简覆盖关系：重排、启停或不同走向可能让原本被遮住的规则生效。
func parseCustomEntries(source string) customResult {
	r := customResult{Rules: []customRule{}, Counts: map[string]int{}, Unused: []customUnused{}, Warnings: []string{}}
	seen := map[customRule]bool{}
	for i, raw := range strings.Split(strings.TrimPrefix(source, "\xef\xbb\xbf"), "\n") {
		line := strings.TrimSpace(width.Fold.String(raw))
		if customCommentLine(line) {
			continue
		}
		r.Total++
		items, why := parseCustomLine(line)
		if why != "" {
			r.Unused = append(r.Unused, customUnused{Line: i + 1, Text: strings.TrimSpace(raw), Reason: why})
		}
		for _, item := range items {
			if seen[item] {
				r.Reduced++
				continue
			}
			seen[item] = true
			r.Rules = append(r.Rules, item)
			r.Counts[item.Kind]++
			r.Warnings = append(r.Warnings, optimizeCustomRules(item.line()).Warnings...)
		}
	}
	return r
}

type customEntryRequest struct {
	Revision *int    `json:"revision"`
	Source   string  `json:"source"`
	Target   *string `json:"target"`
	Kind     *string `json:"kind"`
	Value    *string `json:"value"`
	Enabled  *bool   `json:"enabled"`
	Bypass   *bool   `json:"bypass"`
	Position *int    `json:"position"`
}

func customEntrySupportsBypass(kind, target string) bool {
	return target == "direct" && (kind == "domain" || kind == "domain_suffix" || kind == "ip_cidr")
}

func customBypassRejectionReason(kind, target string) string {
	if target != "direct" {
		return "仅「直连」规则可开启彻底绕过"
	}
	if kind == "domain_keyword" {
		return "包含域名关键词规则，关键词不支持彻底绕过；请改用完整域名/后缀或关闭彻底绕过"
	}
	return "该规则类型或走向不支持彻底绕过"
}

func (s *Server) parseCustomList(c *gin.Context, admin bool) {
	if _, ok := s.proxySubject(c, admin); !ok {
		return
	}
	var req customEntryRequest
	if !bind(c, &req) {
		return
	}
	if len(req.Source) > customMaxSource {
		failure(c, 400, "custom_rules_too_large")
		return
	}
	r := parseCustomEntries(req.Source)
	if len(r.Rules) > customMaxRules {
		failure(c, 400, "custom_rules_too_large")
		return
	}
	c.JSON(200, r)
}

func (s *Server) appendCustomEntries(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	var err error
	inhCtx := WithRevisionCause(c.Request.Context(), "proxy.group", c.GetInt("user_id"))
	if c.GetBool(dryRunKey) {
		u, err = s.syncGroupInheritanceLocked(inhCtx, u, false)
	} else {
		u, err = s.refreshGroupInheritance(inhCtx, u.ID)
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	var req customEntryRequest
	if !bind(c, &req) {
		return
	}
	if len(req.Source) > customMaxSource {
		failure(c, 400, "custom_rules_too_large")
		return
	}
	r := parseCustomEntries(req.Source)
	pol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	entries := slices.Clone(pol.Custom.Entries)
	seen := map[customRule]bool{}
	for _, e := range entries {
		seen[customRule{e.Kind, e.Value}] = true
	}
	target := "proxy"
	if req.Target != nil {
		target = *req.Target
	}
	bypass := req.Bypass != nil && *req.Bypass
	if bypass {
		if target != "direct" {
			failDetail(c, 400, "invalid_custom_bypass", customBypassRejectionReason("", target), nil)
			return
		}
		for _, item := range r.Rules {
			if item.Kind == "domain_keyword" {
				failDetail(c, 400, "invalid_custom_bypass", customBypassRejectionReason(item.Kind, target), nil)
				return
			}
		}
	}
	for _, item := range r.Rules {
		if seen[item] {
			r.Reduced++
			continue
		}
		entries = append(entries, contracts.CustomEntry{ID: randomHex(12), Kind: item.Kind, Value: item.Value, Target: target, Enabled: true, Bypass: bypass})
		seen[item] = true
	}
	s.writeCustomEntries(c, u, req.Revision, entries, req.Source, &r)
}

func (s *Server) changeCustomEntry(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	var err error
	inhCtx := WithRevisionCause(c.Request.Context(), "proxy.group", c.GetInt("user_id"))
	if c.GetBool(dryRunKey) {
		u, err = s.syncGroupInheritanceLocked(inhCtx, u, false)
	} else {
		u, err = s.refreshGroupInheritance(inhCtx, u.ID)
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	var req customEntryRequest
	if !bind(c, &req) {
		return
	}
	pol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	entries := slices.Clone(pol.Custom.Entries)
	i := slices.IndexFunc(entries, func(e contracts.CustomEntry) bool { return e.ID == c.Param("entry") })
	if i < 0 {
		failure(c, 404, "custom_entry_not_found")
		return
	}
	if c.Request.Method == "DELETE" {
		entries = slices.Delete(entries, i, i+1)
	} else {
		e := &entries[i]
		if req.Kind != nil {
			e.Kind = *req.Kind
		}
		if req.Value != nil {
			e.Value = *req.Value
		}
		if req.Target != nil {
			e.Target = *req.Target
		}
		if req.Enabled != nil {
			e.Enabled = *req.Enabled
		}
		if req.Bypass != nil {
			e.Bypass = *req.Bypass
		} else if !customEntrySupportsBypass(e.Kind, e.Target) {
			e.Bypass = false
		}
		if req.Position != nil {
			if *req.Position < 0 || *req.Position >= len(entries) {
				failure(c, 400, "invalid_custom_position")
				return
			}
			value := entries[i]
			entries = slices.Delete(entries, i, i+1)
			entries = slices.Insert(entries, *req.Position, value)
		}
	}
	s.writeCustomEntries(c, u, req.Revision, entries, "", nil)
}

func policyFingerprint(p contracts.ProxyPolicy) (string, error) {
	return policyFingerprintWith(p, json.Marshal)
}

func policyFingerprintWith(p contracts.ProxyPolicy, marshal func(any) ([]byte, error)) (string, error) {
	b, err := marshal(p)
	if err != nil {
		return "", fmt.Errorf("%w: 编码代理策略指纹失败: %w", errEncodeFailed, err)
	}
	return digest(string(b)), nil
}

func reconcileInheritedRuleEdits(base contracts.ProxyPolicy, entries []contracts.CustomEntry) ([]contracts.CustomEntry, []contracts.RejectedInheritedRule) {
	next := slices.Clone(entries)
	oldByID := make(map[string]contracts.CustomEntry, len(base.Custom.Entries))
	oldOrder := make(map[string]int, len(base.Custom.Entries))
	for i, e := range base.Custom.Entries {
		oldByID[e.ID] = e
		oldOrder[e.ID] = i
	}
	nextIndex := make(map[string]int, len(next))
	reordered := map[string]bool{}
	maxPrevOld := -1
	var maxPrevID string
	for i, e := range next {
		nextIndex[e.ID] = i
		if oi, ok := oldOrder[e.ID]; ok {
			if oi < maxPrevOld {
				reordered[e.ID] = true
				reordered[maxPrevID] = true
			} else {
				maxPrevOld = oi
				maxPrevID = e.ID
			}
		}
	}
	rejected := slices.Clone(base.RejectedRules)
	addRejected := func(r contracts.RejectedInheritedRule) {
		if !slices.Contains(rejected, r) {
			rejected = append(rejected, r)
		}
	}
	for _, old := range base.Custom.Entries {
		if old.Inherited == nil {
			continue
		}
		ni, exists := nextIndex[old.ID]
		if !exists {
			addRejected(contracts.RejectedInheritedRule{OwnerID: old.Inherited.OwnerID, GroupID: old.Inherited.GroupID, Kind: old.Kind, Value: old.Value})
			continue
		}
		cur := &next[ni]
		if cur.Kind != old.Kind || cur.Value != old.Value || cur.Target != old.Target || cur.Enabled != old.Enabled || cur.Bypass != old.Bypass || reordered[old.ID] {
			cur.Inherited = nil
			if cur.Kind != old.Kind || cur.Value != old.Value {
				addRejected(contracts.RejectedInheritedRule{OwnerID: old.Inherited.OwnerID, GroupID: old.Inherited.GroupID, Kind: old.Kind, Value: old.Value})
			}
		} else {
			ref := *old.Inherited
			cur.Inherited = &ref
		}
	}
	for i := range next {
		if old, ok := oldByID[next[i].ID]; !ok || old.Inherited == nil {
			next[i].Inherited = nil
		}
	}
	return next, rejected
}

func (s *Server) validateCustomEntries(c *gin.Context, _ *ent.User, base contracts.ProxyPolicy, entries []contracts.CustomEntry) bool {
	if len(entries) > customMaxRules {
		failure(c, 400, "custom_rules_too_large")
		return false
	}
	targets := policyTargetSet(base)
	old := map[string]contracts.CustomEntry{}
	for _, e := range base.Custom.Entries {
		old[e.ID] = e
	}
	ids, rules := map[string]bool{}, map[customRule]bool{}
	total := 0
	for i := range entries {
		e := &entries[i]
		if e.ID == "" {
			e.ID = randomHex(12)
		}
		if len(e.ID) > 80 || ids[e.ID] {
			failure(c, 400, "invalid_custom_entry")
			return false
		}
		ids[e.ID] = true
		if _, exists := customCanonical[e.Kind]; !exists {
			failure(c, 400, "invalid_custom_entry")
			return false
		}
		if strings.ContainsAny(e.Value, ",\r\n") {
			failure(c, 400, "invalid_custom_entry")
			return false
		}
		rule, why := customTyped(e.Kind, strings.TrimSpace(e.Value))
		if why != "" {
			failDetail(c, 400, "invalid_custom_entry", why, nil)
			return false
		}
		e.Value = rule.Value
		total += len(e.Value)
		if total > customMaxSource {
			failure(c, 400, "custom_rules_too_large")
			return false
		}
		if rules[rule] {
			failure(c, 400, "duplicate_custom_entry")
			return false
		}
		rules[rule] = true
		if !targets[e.Target] && !(e.Target == "reject" && !e.Enabled && old[e.ID].Target == "reject") {
			if e.Target == "" {
				failDetail(c, 422, "invalid_rule_target", "规则目标不能为空，请选择直连、代理、自动选择或已有的分组", nil)
			} else {
				failDetail(c, 422, "invalid_rule_target", fmt.Sprintf("不支持的规则目标「%s」，请选择直连、代理、自动选择或已有的分组", e.Target), nil)
			}
			return false
		}
		if e.Bypass && !customEntrySupportsBypass(e.Kind, e.Target) {
			failDetail(c, 400, "invalid_custom_bypass", customBypassRejectionReason(e.Kind, e.Target), nil)
			return false
		}
		if old[e.ID].Notice != "" && e.Target != "reject" {
			e.Notice = ""
		}

	}
	var protectedRefs []ruleRef
	isPut := c.Request != nil && c.Request.Method == "PUT"
	for i := range entries {
		e := &entries[i]
		if e.Target != "direct" && !e.Bypass {
			continue
		}
		if oldE, existed := old[e.ID]; existed && oldE.Kind == e.Kind && oldE.Value == e.Value && oldE.Target == e.Target && oldE.Bypass == e.Bypass {
			// 允许停用历史保护主机直连条目，以及单条增删改其它条目时不被历史遗留条目阻塞。
			if !e.Enabled || (!isPut && oldE.Enabled) {
				continue
			}
		}
		protectedRefs = append(protectedRefs, ruleRef{
			Kind:   e.Kind,
			Value:  e.Value,
			Target: e.Target,
			Bypass: e.Bypass,
			Source: "custom",
		})
	}
	if len(protectedRefs) > 0 {
		siteOrigin, err := s.siteOriginChecked(c)
		if err != nil {
			failInternal(c, 503, "settings_unavailable", err)
			return false
		}
		if err := s.validateProtectedDirect(withProtectedSiteOrigin(c.Request.Context(), siteOrigin), protectedRefs); err != nil {
			respondProtectedDirectError(c, err)
			return false
		}
	}
	return true
}

// 内核检查在锁外执行；提交时验证同一份基础设置，锁内重读避免与分类设置相互覆盖。
func (s *Server) writeCustomEntries(c *gin.Context, u *ent.User, revision *int, entries []contracts.CustomEntry, source string, parsed *customResult, onCommit ...func(context.Context, *ent.Client) error) {
	ctx := c.Request.Context()
	base, baseErr := loadPolicy(u)
	if baseErr != nil {
		failInternal(c, 503, "query_failed", baseErr)
		return
	}
	if revision == nil || *revision != base.Revision {
		failure(c, 409, "custom_revision_conflict")
		return
	}
	if len(entries) > customMaxRules || len(source) > customMaxSource {
		failure(c, 400, "custom_rules_too_large")
		return
	}
	if !s.validateCustomEntries(c, u, base, entries) {
		return
	}
	if c.GetBool(dryRunKey) {
		candidate := clonePolicyForSnapshot(base)
		candidate.Custom.Entries = slices.Clone(entries)
		candidate.Custom.Pending = nil
		candidate = candidate.Normalized()
		siteOrigin, oErr := s.siteOriginChecked(c)
		if oErr != nil {
			failInternal(c, 503, "settings_unavailable", oErr)
			return
		}
		impact, pErr := s.previewSubscriptionImpact(withProtectedSiteOrigin(ctx, siteOrigin), s.actorIsAdmin(c), []subCandidate{{
			User:   cloneUserCopy(u),
			Policy: &candidate,
		}})
		if pErr != nil {
			failPreviewImpact(c, pErr)
			return
		}
		dryRun(c, dryResult{
			Preview: []string{fmt.Sprintf("清单共 %d 条；按顺序优先匹配，保存后客户端下次更新订阅时生效", len(entries))},
			Impact:  &impact,
		})
		return
	}
	candidate := base
	candidate.Custom.Entries = entries
	candidate.Custom.Pending = nil
	jobStep(ctx, "检查完整候选订阅", 60*time.Second)
	check := s.checkCustomRules(ctx, u, candidate)
	if ctx.Err() != nil {
		failDetail(c, 409, "job_cancelled", "已取消，没有保存任何改动", nil)
		return
	}
	if !jobCommit(c) {
		return
	}
	jobStep(ctx, "保存清单", 0)
	conflict := errors.New("custom settings changed during check")
	ownerUpdated := false
	err := s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(u.ID), func(ctx context.Context) error {
		latest, err := s.Store.Ent.User.Get(ctx, u.ID)
		if err != nil {
			return err
		}
		pol, pErr := loadPolicy(latest)
		if pErr != nil {
			return pErr
		}
		if faultErr := s.checkFault("policyFingerprint"); faultErr != nil {
			return fmt.Errorf("%w: %w", errEncodeFailed, faultErr)
		}
		polFP, fpErr := policyFingerprint(pol)
		if fpErr != nil {
			return fpErr
		}
		baseFP, fpErr := policyFingerprint(base)
		if fpErr != nil {
			return fpErr
		}
		if polFP != baseFP {
			return conflict
		}
		reconciled, rejected := reconcileInheritedRuleEdits(pol, entries)
		pol.Custom.Check = &check
		if check.Status == "failed" {
			pol.Custom.Pending = &contracts.CustomCandidate{Entries: entries, Source: source}
		} else {
			if source != "" {
				pol.Custom.Source = source
			}
			pol.Revision++
			pol.RejectedRules = rejected
			pol.Custom.Revision++
			pol.Custom.Entries = reconciled
			pol.Custom.Pending = nil
		}
		pm, encErr := policyMap(pol)
		if encErr != nil {
			return encErr
		}
		if (len(onCommit) == 0 && latest.Role != user.RoleAdmin) || check.Status == "failed" {
			u, err = latest.Update().SetProxyPolicy(pm).Save(ctx)
			return err
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		updated, err := tx.User.UpdateOneID(u.ID).SetProxyPolicy(pm).Save(ctx)
		if err != nil {
			return err
		}
		if latest.Role == user.RoleAdmin {
			for _, g := range pol.Groups {
				if err = writeGroupVersion(ctx, tx, latest.ID, groupWithBoundRules(pol, g), false); err != nil {
					return err
				}
			}
		}
		for _, commit := range onCommit {
			if err = commit(ctx, tx.Client()); err != nil {
				return err
			}
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		u = updated.Unwrap()
		ownerUpdated = latest.Role == user.RoleAdmin
		return nil
	})
	if errors.Is(err, conflict) {
		failure(c, 409, "custom_revision_conflict")
		return
	}
	if errors.Is(err, errEncodeFailed) {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	if check.Status == "failed" {
		s.audit(c, "proxy.custom_rules", "user:"+itoa(u.ID), "failed")
		failDetail(c, 422, "custom_check_failed", check.Detail, nil)
		return
	}
	if ownerUpdated {
		s.refreshGlobalFollowers(ctx, u.ID)
	}
	s.audit(c, "proxy.custom_rules", "user:"+itoa(u.ID), "ok")
	if err := s.clearSubOverride(ctx, u.ID, "proxy.custom_rules"); err != nil {
		s.failClearSubOverride(c, err)
		return
	}
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	v, err := s.proxyViewWithOrigin(ctx, u, s.actorIsAdmin(c), siteOrigin)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	if custom, ok := v["custom"].(gin.H); ok {
		pol, pErr := loadPolicy(u)
		if pErr != nil {
			failInternal(c, 503, "query_failed", pErr)
			return
		}
		attachCustomEntryShadowing(custom, pol.Custom.Entries)
	}
	if parsed != nil {
		v["parsed"] = parsed
	}
	c.JSON(200, v)
}

type customEntryShadow struct {
	ShadowStatus    string `json:"shadow_status"`
	ShadowedByIndex *int   `json:"shadowed_by_index,omitempty"`
	ShadowedByID    string `json:"shadowed_by_id,omitempty"`
	ShadowedByLine  int    `json:"shadowed_by_line,omitempty"`
	ShadowedByValue string `json:"shadowed_by_value,omitempty"`
}

type preparedShadowEntry struct {
	index     int
	id        string
	kind      string
	value     string
	norm      string
	target    string
	bypass    bool
	prefix    netip.Prefix
	hasPrefix bool
}

func prepareShadowEntry(index int, e contracts.CustomEntry) (preparedShadowEntry, bool) {
	p := preparedShadowEntry{
		index:  index,
		id:     e.ID,
		kind:   e.Kind,
		value:  e.Value,
		target: e.Target,
		bypass: e.Bypass && e.Target == "direct",
	}
	switch e.Kind {
	case "domain", "domain_suffix", "domain_keyword":
		p.norm = strings.ToLower(strings.TrimSpace(e.Value))
		return p, p.norm != ""
	case "ip_cidr":
		pre, ok := customPrefix(strings.TrimSpace(e.Value))
		if !ok {
			return preparedShadowEntry{}, false
		}
		p.prefix, p.hasPrefix = pre, true
		return p, true
	default:
		return preparedShadowEntry{}, false
	}
}

func customEntryShadowCovers(prev, cur preparedShadowEntry) bool {
	switch cur.kind {
	case "domain":
		switch prev.kind {
		case "domain":
			return cur.norm == prev.norm
		case "domain_suffix":
			return cur.norm == prev.norm || strings.HasSuffix(cur.norm, "."+prev.norm)
		case "domain_keyword":
			return prev.norm != "" && strings.Contains(cur.norm, prev.norm)
		}
	case "domain_suffix":
		switch prev.kind {
		case "domain_suffix":
			return cur.norm == prev.norm || strings.HasSuffix(cur.norm, "."+prev.norm)
		case "domain_keyword":
			return prev.norm != "" && strings.Contains(cur.norm, prev.norm)
		}
	case "domain_keyword":
		if prev.kind == "domain_keyword" {
			return prev.norm != "" && strings.Contains(cur.norm, prev.norm)
		}
	case "ip_cidr":
		if prev.kind == "ip_cidr" && prev.hasPrefix && cur.hasPrefix {
			return prev.prefix.Addr().Is4() == cur.prefix.Addr().Is4() &&
				prev.prefix.Bits() <= cur.prefix.Bits() &&
				prev.prefix.Contains(cur.prefix.Addr())
		}
	}
	return false
}

// analyzeCustomEntryShadowing evaluates top-down rule shadowing among enabled
// custom entries for domain, domain_suffix, domain_keyword, and ip_cidr.
func analyzeCustomEntryShadowing(entries []contracts.CustomEntry) []customEntryShadow {
	out := make([]customEntryShadow, len(entries))
	active := make([]preparedShadowEntry, 0, len(entries))
	for i, e := range entries {
		cur, known := prepareShadowEntry(i, e)
		if !known {
			out[i] = customEntryShadow{ShadowStatus: "unknown"}
			continue
		}
		if !e.Enabled {
			out[i] = customEntryShadow{ShadowStatus: "none"}
			continue
		}
		shadow := customEntryShadow{ShadowStatus: "none"}
		sameTargetNonBypass := false
		for _, prev := range active {
			if customEntryShadowCovers(prev, cur) {
				if prev.target != cur.target {
					if sameTargetNonBypass {
						continue
					}
					idx := prev.index
					shadow = customEntryShadow{
						ShadowStatus:    "shadowed",
						ShadowedByIndex: &idx,
						ShadowedByID:    prev.id,
						ShadowedByLine:  idx + 1,
						ShadowedByValue: prev.value,
					}
					break
				}
				if !prev.bypass && cur.bypass {
					sameTargetNonBypass = true
					continue
				}
				idx := prev.index
				shadow = customEntryShadow{
					ShadowStatus:    "redundant",
					ShadowedByIndex: &idx,
					ShadowedByID:    prev.id,
					ShadowedByLine:  idx + 1,
					ShadowedByValue: prev.value,
				}
				break
			}
		}
		out[i] = shadow
		active = append(active, cur)
	}
	return out
}

func attachCustomEntryShadowing(custom gin.H, entries []contracts.CustomEntry) {
	if custom == nil {
		return
	}
	entryViews, ok := custom["entries"].([]gin.H)
	if !ok {
		return
	}
	shadows := analyzeCustomEntryShadowing(entries)
	for i := 0; i < len(entryViews) && i < len(shadows); i++ {
		sh := shadows[i]
		entryViews[i]["shadow_status"] = sh.ShadowStatus
		if sh.ShadowedByIndex != nil {
			entryViews[i]["shadowed_by_index"] = *sh.ShadowedByIndex
			entryViews[i]["shadowed_by_id"] = sh.ShadowedByID
			entryViews[i]["shadowed_by_line"] = sh.ShadowedByLine
			entryViews[i]["shadowed_by_value"] = sh.ShadowedByValue
		}
	}
}

func (s *Server) testCustomEntry(c *gin.Context, admin bool) {
	u, ok := s.proxySubject(c, admin)
	if !ok {
		return
	}
	var err error
	u, err = s.refreshGroupInheritance(WithRevisionCause(c.Request.Context(), "proxy.group", c.GetInt("user_id")), u.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	var req struct {
		Target   string                 `json:"target"`
		Revision *int                   `json:"revision"`
		Entry    *contracts.CustomEntry `json:"entry"`
	}
	if !bind(c, &req) {
		return
	}
	pol, pErr := loadPolicy(u)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	if req.Revision == nil || *req.Revision != pol.Revision {
		failure(c, 409, "custom_revision_conflict")
		return
	}
	i := slices.IndexFunc(pol.Custom.Entries, func(e contracts.CustomEntry) bool { return e.ID == c.Param("entry") })
	if i < 0 {
		failure(c, 404, "custom_entry_not_found")
		return
	}
	basePol := pol
	pol.Custom.Entries = slices.Clone(pol.Custom.Entries)
	if req.Entry != nil {
		e := *req.Entry
		e.ID = pol.Custom.Entries[i].ID
		pol.Custom.Entries[i] = e
		if !s.validateCustomEntries(c, u, basePol, pol.Custom.Entries) {
			return
		}
	}
	target := customTestTarget(req.Target)
	if target == "" {
		failure(c, 400, "invalid_test_target")
		return
	}
	e := pol.Custom.Entries[i]
	addr, _ := netip.ParseAddr(target)
	// 内网保护规则不参与“本条是否匹配”的判断。
	matched := false
	switch e.Kind {
	case "domain":
		matched = !addr.IsValid() && target == e.Value
	case "domain_suffix":
		matched = !addr.IsValid() && (target == e.Value || strings.HasSuffix(target, "."+e.Value))
	case "domain_keyword":
		matched = !addr.IsValid() && strings.Contains(target, e.Value)
	case "ip_cidr":
		pre, err := netip.ParsePrefix(e.Value)
		matched = err == nil && addr.IsValid() && pre.Contains(addr.Unmap())
	}
	s.respondCustomMatch(c, u, pol, target, gin.H{"entry_id": e.ID, "entry_matches": matched, "entry_enabled": e.Enabled, "revision": pol.Custom.Revision})
}

func (s *Server) respondCustomMatch(c *gin.Context, u *ent.User, pol contracts.ProxyPolicy, target string, out gin.H) {
	p, err := s.customPlanned(c.Request.Context(), u, pol)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	plan, items := s.subPlan(c.Request.Context(), p)
	names := make([]string, len(p.Entries))
	for i, e := range p.Entries {
		names[i] = e.Name
	}
	out["target"], out["match"] = target, plan.Match(target, names, items)
	c.JSON(200, out)
}

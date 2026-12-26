package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/subgrant"
	"github.com/shusfun/weir/internal/store/ent/subnode"
	"github.com/shusfun/weir/internal/store/ent/subprofile"
	"github.com/shusfun/weir/internal/store/ent/subsource"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/sub"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/internal/subout"
)

// profileSettings 是订阅组可覆盖的设置；缺省字段沿用全局默认。
const maxSubscriptionOutputBytes = 16 << 20

type profileSettings struct {
	Engine           *string `json:"engine,omitempty"`
	Template         *string `json:"template,omitempty"`
	RuleLevel        *string `json:"rule_level,omitempty"`
	FlagEmoji        *bool   `json:"flag_emoji,omitempty"`
	PrependManual    *bool   `json:"prepend_manual,omitempty"`
	ManualPrefix     *string `json:"manual_prefix,omitempty"`
	PrependSources   *bool   `json:"prepend_sources,omitempty"`
	PrependGroupName *bool   `json:"prepend_group_name,omitempty"`
	FilterInclude    *string `json:"filter_include,omitempty"`
	FilterExclude    *string `json:"filter_exclude,omitempty"`
	TrafficNodes     *bool   `json:"traffic_nodes,omitempty"`
	EnableUDP        *bool   `json:"enable_udp,omitempty"`
	EnableTFO        *bool   `json:"enable_tfo,omitempty"`
	SkipCertVerify   *bool   `json:"skip_cert_verify,omitempty"`
	DNSMode          *string `json:"dns_mode,omitempty"`
	CustomDNS        *string `json:"custom_dns,omitempty"`
	RegionOverrides  *[]any  `json:"region_overrides,omitempty"`
	// Pick 是挑选条件：订阅组不保存固定节点清单，每次按最新节点重新挑选。
	Pick *subgroup.Pick `json:"pick,omitempty"`
}

func decodeProfileSettings(m map[string]any) (profileSettings, error) {
	var ps profileSettings
	if len(m) == 0 {
		return ps, nil
	}
	b, _ := json.Marshal(m)
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ps); err != nil {
		return ps, err
	}
	if ps.Engine != nil && !validSubscriptionEngine(*ps.Engine) {
		return ps, errors.New("invalid_engine")
	}
	if ps.Pick != nil {
		if err := ps.Pick.Validate(); err != nil {
			return ps, fmt.Errorf("invalid_pick: %w", err)
		}
	}
	var regions []any
	for _, field := range []struct {
		name string
		text *string
	}{{"filter_include", ps.FilterInclude}, {"filter_exclude", ps.FilterExclude}} {
		if field.text != nil {
			if err := sub.ValidateFilterRules(*field.text); err != nil {
				return ps, fmt.Errorf("invalid_%s: %w", field.name, err)
			}
		}
	}
	if ps.RegionOverrides != nil {
		regions = *ps.RegionOverrides
	}
	return ps, checkSubscriptionRendering(deref(ps.DNSMode), deref(ps.CustomDNS), regions)
}

func (s *Server) profileView(ctx context.Context, p *ent.SubProfile) (gin.H, error) {
	grants, err := s.Store.Ent.SubGrant.Query().Where(subgrant.ProfileIDEQ(p.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	users := make([]int, 0, len(grants))
	for _, g := range grants {
		users = append(users, g.UserID)
	}
	return profileViewWithUsers(p, users), nil
}

func profileViewWithUsers(p *ent.SubProfile, users []int) gin.H {
	v := gin.H{"id": p.ID, "name": p.Name, "enabled": p.Enabled, "all_sources": p.AllSources, "source_ids": p.SourceIds, "node_ids": p.NodeIds,
		"operators": p.Operators, "settings": p.Settings, "expires_at": p.ExpiresAt, "downloads": p.Downloads, "position": p.Position,
		"members": p.Members, "user_ids": users, "shared": p.ShareToken != "", "share_expires_at": p.ShareExpiresAt}
	return v
}

func (s *Server) profileViews(ctx context.Context, items []*ent.SubProfile) ([]gin.H, error) {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	grants, err := s.Store.Ent.SubGrant.Query().Where(subgrant.ProfileIDIn(ids...)).Order(ent.Asc(subgrant.FieldUserID)).All(ctx)
	if err != nil {
		return nil, err
	}
	byProfile := map[int][]int{}
	for _, grant := range grants {
		byProfile[grant.ProfileID] = append(byProfile[grant.ProfileID], grant.UserID)
	}
	out := make([]gin.H, 0, len(items))
	for _, item := range items {
		users := byProfile[item.ID]
		if users == nil {
			users = []int{}
		}
		out = append(out, profileViewWithUsers(item, users))
	}
	return out, nil
}

func (s *Server) listSubProfiles(c *gin.Context) {
	ctx := c.Request.Context()
	items, err := s.Store.Ent.SubProfile.Query().Order(ent.Asc(subprofile.FieldPosition), ent.Asc(subprofile.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out, err := s.profileViews(ctx, items)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}

	c.JSON(200, gin.H{"items": out})
}

func (s *Server) saveProfile(c *gin.Context) {
	if err := s.Store.Lock.Do(c.Request.Context(), "subscription-profiles", func(context.Context) error {
		s.saveProfileLocked(c)
		return nil
	}); err != nil {
		failInternal(c, 503, "save_failed", err)
	}
}

func (s *Server) saveProfileLocked(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req profileDraft
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	var m *ent.SubProfileMutation
	var create *ent.SubProfileCreate
	var update *ent.SubProfileUpdateOne
	candidate := &ent.SubProfile{Enabled: true}
	if id == 0 {
		if req.Name == nil {
			failure(c, 400, "invalid_name")
			return
		}
		create = s.Store.Ent.SubProfile.Create()
		n, _ := s.Store.Ent.SubProfile.Query().Count(ctx)
		create.SetPosition(n)
		m = create.Mutation()
	} else {
		old, err := s.Store.Ent.SubProfile.Get(ctx, id)
		if err != nil {
			failure(c, 404, "profile_not_found")
			return
		}
		update = old.Update()
		m = update.Mutation()
		*candidate = *old
	}
	applied, bad := s.applyProfileDraft(ctx, candidate, req)
	if bad != nil {
		failDetail(c, bad.status, bad.code, bad.detail, nil)
		return
	}
	if req.Name != nil {
		m.SetName(candidate.Name)
	}
	if req.Enabled != nil {
		m.SetEnabled(candidate.Enabled)
	}
	if req.AllSources != nil {
		m.SetAllSources(candidate.AllSources)
	}
	if req.SourceIDs != nil || req.NodeIDs != nil || req.Members != nil {
		m.SetSourceIds(candidate.SourceIds)
		m.SetNodeIds(candidate.NodeIds)
	}
	if req.Members != nil {
		m.SetMembers(candidate.Members)
	} else if applied.membersCleared {
		m.ClearMembers()
	}
	if req.Operators != nil {
		m.SetOperators(candidate.Operators)
	}
	if req.Settings != nil {
		m.SetSettings(candidate.Settings)
	}
	if len(req.ExpiresAt) > 0 {
		if candidate.ExpiresAt == nil {
			m.ClearExpiresAt()
		} else {
			m.SetExpiresAt(*candidate.ExpiresAt)
		}
	}
	if dryRun(c, dryResult{Preview: []string{"保存订阅组；分配了它的用户下次更新订阅时拿到新内容"}}) {
		return
	}
	var p *ent.SubProfile
	var err error
	if create != nil {
		p, err = create.Save(ctx)
	} else {
		p, err = update.Save(ctx)
	}
	if err != nil {
		failure(c, 400, "save_failed")
		return
	}
	s.invalidateGroups(ctx)
	s.audit(c, "subscription.profile.save", "profile:"+itoa(p.ID), "ok")
	view, err := s.profileView(ctx, p)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, view)
}

func (s *Server) deleteProfile(c *gin.Context) {
	if err := s.Store.Lock.Do(c.Request.Context(), "subscription-profiles", func(context.Context) error {
		s.deleteProfileLocked(c)
		return nil
	}); err != nil {
		failInternal(c, 503, "delete_failed", err)
	}
}

func (s *Server) deleteProfileLocked(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	parents, err := s.profileParents(ctx, id)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if len(parents) > 0 {
		failDetail(c, 409, "profile_in_use", strings.Join(parents, "、"), nil)
		return
	}
	if !s.checkExitSourceDeletion(c, 0, id) {
		return
	}
	if c.GetBool(dryRunKey) {
		p, err := s.Store.Ent.SubProfile.Get(ctx, id)
		if err != nil {
			failure(c, 404, "profile_not_found")
			return
		}
		users, _ := s.Store.Ent.SubGrant.Query().Where(subgrant.ProfileIDEQ(id)).Count(ctx)
		dryRun(c, dryResult{Preview: []string{fmt.Sprintf("删除订阅组「%s」：分配给 %d 个用户的订阅地址随即失效", p.Name, users)}})
		return
	}
	if _, err := s.Store.Ent.SubGrant.Delete().Where(subgrant.ProfileIDEQ(id)).Exec(ctx); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	if err := s.Store.Ent.SubProfile.DeleteOneID(id).Exec(ctx); err != nil {
		failure(c, 404, "profile_not_found")
		return
	}
	s.invalidateGroups(ctx)
	s.audit(c, "subscription.profile.delete", "profile:"+itoa(id), "ok")
	c.Status(204)
}

// groupInput 汇集订阅组的源、手动节点与合并后的设置。
func (s *Server) groupInput(ctx context.Context, p *ent.SubProfile, ua string) ([]subgroup.Source, []subgroup.ManualNode, subgroup.Options, subgroup.Template, SubscriptionSettings, error) {
	g, err := s.subscriptionSettings(ctx)
	if err != nil {
		return nil, nil, subgroup.Options{}, subgroup.Template{}, g, err
	}
	ps, err := decodeProfileSettings(p.Settings)
	if err != nil {
		return nil, nil, subgroup.Options{}, subgroup.Template{}, g, err
	}
	if p.Members != nil {
		if err := validateMemberResources(ctx, s.Store.Ent, p); err != nil {
			return nil, nil, subgroup.Options{}, subgroup.Template{}, g, err
		}
	}
	o, g := groupNodeOptions(p, ps, g, ua)
	o.CacheOnly = cacheOnly(ctx)
	if o.Pick.OnlyAlive || o.CacheOnly {
		o.Health = s.sourceHealthLookup
	}
	tpl, err := s.resolveTemplate(ctx, g.Template)
	if err != nil {
		return nil, nil, o, tpl, g, err
	}
	sq := s.Store.Ent.SubSource.Query().Where(subsource.EnabledEQ(true))
	nq := s.Store.Ent.SubNode.Query().Where(subnode.EnabledEQ(true))
	sourceIDs, nodeIDs := groupMemberIDs(p)
	if !p.AllSources {
		sq = sq.Where(subsource.IDIn(sourceIDs...))
		nq = nq.Where(subnode.IDIn(nodeIDs...))
	}
	srcRows, err := sq.Order(ent.Asc(subsource.FieldPosition), ent.Asc(subsource.FieldID)).All(ctx)
	if err != nil {
		return nil, nil, o, tpl, g, err
	}
	nodeRows, err := nq.Order(ent.Asc(subnode.FieldPosition), ent.Asc(subnode.FieldID)).All(ctx)
	if err != nil {
		return nil, nil, o, tpl, g, err
	}
	sources, manual, o := groupNodeInputs(p, srcRows, nodeRows, o, g.TrafficNodes)
	return sources, manual, o, tpl, g, nil
}

func groupNodeOptions(p *ent.SubProfile, ps profileSettings, g SubscriptionSettings, ua string) (subgroup.Options, SubscriptionSettings) {
	o := subgroup.Options{UserAgent: ua, PrependManual: g.PrependManual, ManualPrefix: g.ManualPrefix, PrependSources: g.PrependSources, PrependGroupName: g.PrependGroupName,
		FlagEmoji: g.FlagEmoji, Operators: p.Operators, DefaultOperators: g.DefaultOperators, LegacyTransform: g.LegacyTransform,
		FilterInclude: strings.TrimSpace(g.FilterInclude + "\n" + deref(ps.FilterInclude)), FilterExclude: strings.TrimSpace(g.FilterExclude + "\n" + deref(ps.FilterExclude))}
	for v, dst := range map[*bool]*bool{ps.PrependManual: &o.PrependManual, ps.PrependSources: &o.PrependSources, ps.PrependGroupName: &o.PrependGroupName, ps.FlagEmoji: &o.FlagEmoji, ps.TrafficNodes: &g.TrafficNodes} {
		if v != nil {
			*dst = *v
		}
	}
	for v, dst := range map[*bool]*bool{ps.EnableUDP: &g.EnableUDP, ps.EnableTFO: &g.EnableTFO, ps.SkipCertVerify: &g.SkipCertVerify} {
		if v != nil {
			*dst = *v
		}
	}
	if ps.DNSMode != nil {
		g.DNSMode = *ps.DNSMode
	}
	if ps.CustomDNS != nil {
		g.CustomDNS = *ps.CustomDNS
	}
	if ps.RegionOverrides != nil {
		g.RegionOverrides = *ps.RegionOverrides
	}
	if ps.ManualPrefix != nil && strings.TrimSpace(*ps.ManualPrefix) != "" {
		o.ManualPrefix = *ps.ManualPrefix
	}
	if ps.Pick != nil {
		o.Pick = *ps.Pick
	}
	if ps.RuleLevel != nil && *ps.RuleLevel != "" {
		g.RuleLevel = *ps.RuleLevel
	}
	if ps.Engine != nil {
		g.Engine = *ps.Engine
	}
	if ps.Template != nil {
		g.Template = *ps.Template
	}
	return o, g
}

func groupMemberIDs(p *ent.SubProfile) (sourceIDs, nodeIDs []int) {
	sourceIDs, nodeIDs = p.SourceIds, p.NodeIds
	if p.Members != nil {
		sourceIDs, nodeIDs = nil, nil
		for _, member := range p.Members {
			if member.Kind == "source" {
				sourceIDs = append(sourceIDs, member.ID)
			}
			if member.Kind == "node" {
				nodeIDs = append(nodeIDs, member.ID)
			}
		}
	}
	return sourceIDs, nodeIDs
}

func groupNodeInputs(p *ent.SubProfile, srcRows []*ent.SubSource, nodeRows []*ent.SubNode, o subgroup.Options, trafficNodes bool) ([]subgroup.Source, []subgroup.ManualNode, subgroup.Options) {
	o.Members = p.Members
	srcRows = orderBy(srcRows, p.SourceIds, p.AllSources, func(v *ent.SubSource) int { return v.ID })
	nodeRows = orderBy(nodeRows, p.NodeIds, p.AllSources, func(v *ent.SubNode) int { return v.ID })
	sources := make([]subgroup.Source, 0, len(srcRows))
	for _, v := range srcRows {
		sources = append(sources, toSource(v))
	}
	manual := make([]subgroup.ManualNode, 0, len(nodeRows))
	for _, v := range nodeRows {
		manual = append(manual, subgroup.ManualNode{ID: v.ID, Name: v.Name, URL: v.URL, Group: v.Group, FilterInclude: v.FilterInclude, FilterExclude: v.FilterExclude, Operators: v.Operators, PlusAsSpace: v.PlusAsSpace})
	}
	if trafficNodes {
		o.Prepended = trafficNotices(srcRows, p.ExpiresAt)
	}
	return sources, manual, o
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// orderBy 按订阅组里保存的顺序排列（全部源时保持全局顺序）。
func orderBy[T any](rows []T, order []int, all bool, id func(T) int) []T {
	if all || len(order) == 0 {
		return rows
	}
	pos := map[int]int{}
	for i, v := range order {
		pos[v] = i
	}
	out := make([]T, len(rows))
	copy(out, rows)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && pos[id(out[j])] < pos[id(out[j-1])]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// trafficNotices 生成「流量剩余」「到期时间」提示节点：只用上游明确报告的数值，缺失时不生成（不当作 0）。
func trafficNotices(sources []*ent.SubSource, profileExpires *time.Time) []string {
	var remaining int64
	var expire int64
	known := false
	for _, s := range sources {
		ui := parseUserInfo(s.UserInfo)
		if ui == nil || s.ExcludeTraffic {
			continue
		}
		if used, total, ok := sourceTraffic(ui); ok {
			known = true
			if r := total - used; r > 0 {
				remaining += r
			}
		}
		if e := ui["expire"]; e > 0 && (expire == 0 || e < expire) {
			expire = e
		}
	}
	if profileExpires != nil {
		expire = profileExpires.Unix()
	}
	var out []string
	if known {
		out = append(out, subgroup.NoticeNode("流量剩余 ≫ "+subgroup.FormatBytes(remaining)))
	}
	if expire > 0 {
		out = append(out, subgroup.NoticeNode("到期时间 ≫ "+time.Unix(expire, 0).Format("2006-01-02")))
	}
	return out
}

// groupNodes 返回订阅组节点列表：命中缓存直接返回；否则拉取并按全局设置缓存。
func (s *Server) groupNodes(ctx context.Context, p *ent.SubProfile, ua string, refresh bool) (string, []subgroup.SourceResult, subgroup.Template, SubscriptionSettings, error) {
	ctx, finish := s.startSubscriptionRun(ctx, p.ID)
	remaining := maxSubscriptionMembers
	body, results, tpl, settings, err := s.groupNodesAt(ctx, p, ua, refresh, map[int]bool{}, 0, &remaining, nil)
	if err != nil {
		now := time.Now().UTC()
		recordSubscriptionStage(ctx, p.ID, subgroup.Stage{Operation: "subscription.resolve", Started: now, Finished: now, Error: err.Error()}, "center.groupNodesAt")
	}
	finish(err)
	return body, results, tpl, settings, err
}

// report 不为 nil 时填入本组（不含嵌套组内部）的处理过程，供编辑预览。
func (s *Server) groupNodesAt(ctx context.Context, p *ent.SubProfile, ua string, refresh bool, path map[int]bool, depth int, remaining *int, report *subgroup.Report) (string, []subgroup.SourceResult, subgroup.Template, SubscriptionSettings, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, subgroup.Template{}, SubscriptionSettings{}, err
	}
	if depth > 3 || path[p.ID] {
		return "", nil, subgroup.Template{}, SubscriptionSettings{}, fmt.Errorf("profile_graph_invalid")
	}
	if depth > 0 && (!p.Enabled || p.ExpiresAt != nil && !time.Now().Before(*p.ExpiresAt)) {
		return "", nil, subgroup.Template{}, SubscriptionSettings{}, fmt.Errorf("profile_member_inactive")
	}
	path[p.ID] = true
	defer delete(path, p.ID)
	ctx = s.subscriptionContext(ctx, p.ID)
	var generation string
	var generationErr error
	if !isPreview(ctx) {
		generation, generationErr = s.Store.SubscriptionCacheVersion(ctx)
	}
	sources, manual, o, tpl, g, err := s.groupInput(ctx, p, ua)
	if err != nil {
		return "", nil, tpl, g, err
	}
	*remaining -= len(sources) + len(manual)
	if *remaining < 0 {
		return "", nil, tpl, g, fmt.Errorf("profile_expansion_exceeded")
	}
	var nestedResults []subgroup.SourceResult
	if p.Members != nil {
		o.Nested = map[int]string{}
		nestedBytes := 0
		for _, member := range p.Members {
			if member.Kind != "profile" {
				continue
			}
			*remaining -= 1
			if *remaining < 0 {
				return "", nil, tpl, g, fmt.Errorf("profile_expansion_exceeded")
			}
			child, err := s.Store.Ent.SubProfile.Get(ctx, member.ID)
			if err != nil {
				return "", nil, tpl, g, fmt.Errorf("unknown_profile")
			}
			body, results, _, _, err := s.groupNodesAt(ctx, child, ua, refresh, path, depth+1, remaining, nil)
			if err != nil {
				return "", nil, tpl, g, err
			}
			nestedBytes += len(body)
			if nestedBytes > maxSubscriptionOutputBytes {
				return "", nil, tpl, g, errors.New("profile_output_too_large")
			}
			o.Nested[child.ID] = body
			nestedResults = append(nestedResults, results...)
		}
	}
	dependencies := append([]subgroup.Source(nil), sources...)
	key := "sub-group:" + itoa(p.ID) + ":" + version(struct {
		Generation string
		Semantics  string
		Sources    []subgroup.Source
		Manual     []subgroup.ManualNode
		Options    subgroup.Options
		Template   subgroup.Template
		Settings   SubscriptionSettings
	}{generation, "directional-v2", dependencies, manual, o, tpl, g})
	cacheable := !isPreview(ctx) && g.CacheMinutes > 0 && generationErr == nil
	for _, result := range nestedResults {
		if result.Error != "" {
			cacheable = false
		}
	}
	if !refresh && cacheable {
		if raw, ok, _ := s.Store.KV.Get(ctx, key); ok {
			if len(raw) > maxSubscriptionOutputBytes {
				return "", nil, tpl, g, errors.New("profile_output_too_large")
			}
			now := time.Now().UTC()
			recordSubscriptionStage(ctx, p.ID, subgroup.Stage{Operation: "subscription.cache_hit", Started: now, Finished: now}, "center.groupNodesAt")
			slog.InfoContext(ctx, "subscription group cache", "trace", taskTrace(ctx), "profile", p.ID, "outcome", "hit")
			return raw, nil, tpl, g, nil
		}
	}
	o.DeferCacheWrite = true
	list, results, combined, combineErr := subgroup.CombineReport(ctx, s.subFetcher(), kvCache{s}, sources, manual, o, maxSubscriptionOutputBytes)
	if report != nil {
		*report = combined
	}
	if combineErr != nil {
		return "", results, tpl, g, combineErr
	}
	if len(list) > maxSubscriptionOutputBytes {
		return "", results, tpl, g, errors.New("profile_output_too_large")
	}
	if !o.CacheOnly {
		s.recordResults(ctx, results)
	}
	results = append(results, nestedResults...)
	for _, result := range results {
		if result.Error != "" {
			cacheable = false
		}
	}
	if cacheable && !isPreview(ctx) {
		current, err := s.Store.SubscriptionCacheVersion(ctx)
		if err == nil && current == generation {
			limits := s.Config.Subscriptions.effective()
			if len(list) <= limits.CacheItemBytes {
				err = s.Store.WriteSubscriptionOutputCache(ctx, key, list, time.Duration(g.CacheMinutes)*time.Minute, store.SubscriptionCacheBudget{Bytes: limits.CacheTotalBytes, Entries: limits.CacheEntries})
				if !errors.Is(err, store.ErrSubscriptionCacheCapacity) {
					s.tasks.note("subscription-output-cache", err)
				}
			}
		}
	}
	return list, results, tpl, g, nil
}

// Generation invalidation also fences an in-flight fetch from repopulating a
// cache entry after its dependencies changed. Old entries expire by their TTL.
func (s *Server) invalidateGroups(ctx context.Context) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := s.Store.InvalidateSubscriptionCache(cleanup)
	s.tasks.note("subscription-cache-invalidation", err)
}

// previewProfile 管理员预览：实时拉取（不使用输出缓存），返回节点、每个源的结果与所选格式的输出。
func (s *Server) previewProfile(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req struct {
		Target string `json:"target"`
	}
	_ = c.ShouldBindJSON(&req)
	ctx := c.Request.Context()
	p, err := s.Store.Ent.SubProfile.Get(ctx, id)
	if err != nil {
		failure(c, 404, "profile_not_found")
		return
	}
	ctx, finish := s.startSubscriptionRun(ctx, p.ID)
	var runErr error
	defer func() { finish(runErr) }()
	list, results, tpl, g, err := s.groupNodes(ctx, p, "clash-meta/2.5.0", true)
	if err != nil {
		runErr = err
		failDetail(c, 422, "preview_failed", err.Error(), nil)
		return
	}
	nodes := []string{}
	for _, l := range strings.Split(strings.TrimSpace(list), "\n") {
		if l != "" {
			nodes = append(nodes, l)
		}
	}
	out := gin.H{"nodes": nodes, "sources": results}
	if req.Target != "" {
		body, ct, report, err := s.renderGroup(ctx, p, list, req.Target, s.renderOptions(p, g, "clash-meta/2.5.0", "", ""), tpl)
		if err != nil {
			runErr = err
			out["output_error"] = err.Error()
		} else {
			out["output"], out["content_type"] = string(body), ct
			out["compatibility"] = []subout.CompatibilityReport{report}
			if checkKernel(req.Target) != "" {
				out["check"] = s.checkSubscription(ctx, req.Target, body)
			}
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		runErr = err
		failure(c, 500, "response_encoding_failed")
		return
	}
	if err := writeSubscriptionBody(c, ctx, p.ID, "application/json; charset=utf-8", encoded); err != nil {
		runErr = err
	}
}

func (s *Server) renderGroup(ctx context.Context, p *ent.SubProfile, list, target string, options subgroup.RenderOptions, tpl subgroup.Template) ([]byte, string, subout.CompatibilityReport, error) {
	started := time.Now().UTC()
	var body []byte
	var contentType string
	var report subout.CompatibilityReport
	var err error
	if options.Engine == "external" {
		err = errors.New("external_conversion_removed")
	} else {
		body, contentType, report, err = subgroup.Render(list, target, options, tpl)
	}
	if err == nil && len(body) > maxSubscriptionOutputBytes {
		body, err = nil, errors.New("profile_output_too_large")
	}
	stageErr := err
	if err != nil && subscriptionStageCode(err.Error()) == "stage_failed" {
		stageErr = errors.New("format_conversion_failed")
	}
	subscriptionStageResult(ctx, p.ID, "subscription.render", "center.renderGroup", started, stageErr)
	return body, contentType, report, err
}

func (s *Server) renderOptions(p *ent.SubProfile, g SubscriptionSettings, ua, query, managed string) subgroup.RenderOptions {
	level := g.RuleLevel
	return subgroup.RenderOptions{Engine: g.Engine, ExternalTemplate: g.Template, FileName: p.Name, RuleLevel: level, Interval: g.UpdateInterval * 3600, SkipCertVerify: g.SkipCertVerify,
		EnableUDP: g.EnableUDP, EnableTFO: g.EnableTFO, DNSMode: g.DNSMode, CustomDNS: g.CustomDNS, RegionOverrides: g.RegionOverrides, UserAgent: ua, Query: query, ManagedURL: managed}
}

// shareProfile 生成（或轮换）匿名分享令牌；令牌只在本次响应中返回，有效期 1–365 天。
func (s *Server) shareProfile(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req struct {
		Days int `json:"days"`
	}
	if !bind(c, &req) {
		return
	}
	if req.Days < 1 || req.Days > 365 {
		failure(c, 400, "invalid_share_days")
		return
	}
	ctx := c.Request.Context()
	token := randomToken(24)
	exp := time.Now().AddDate(0, 0, req.Days)
	if err := s.Store.Ent.SubProfile.UpdateOneID(id).SetShareToken(digest(token)).SetShareExpiresAt(exp).Exec(ctx); err != nil {
		failure(c, 404, "profile_not_found")
		return
	}
	s.audit(c, "subscription.profile.share", "profile:"+itoa(id), "ok")
	c.JSON(200, gin.H{"url": s.siteOrigin(c) + "/sub/g/" + token, "expires_at": exp})
}

func (s *Server) unshareProfile(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := s.Store.Ent.SubProfile.UpdateOneID(id).SetShareToken("").ClearShareExpiresAt().Exec(c.Request.Context()); err != nil {
		failure(c, 404, "profile_not_found")
		return
	}
	s.audit(c, "subscription.profile.unshare", "profile:"+itoa(id), "ok")
	c.Status(204)
}

// myGroups 列出分配给当前用户的订阅组与各自的订阅地址。
func (s *Server) myGroups(c *gin.Context) {
	u := c.MustGet("account").(*ent.User)
	ctx := c.Request.Context()
	grants, err := s.Store.Ent.SubGrant.Query().Where(subgrant.UserIDEQ(u.ID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out := []gin.H{}
	ids := make([]int, 0, len(grants))
	for _, grant := range grants {
		ids = append(ids, grant.ProfileID)
	}
	profiles := map[int]*ent.SubProfile{}
	if len(ids) > 0 {
		rows, err := s.Store.Ent.SubProfile.Query().Where(subprofile.IDIn(ids...), subprofile.EnabledEQ(true)).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, row := range rows {
			profiles[row.ID] = row
		}
	}
	for _, g := range grants {
		p := profiles[g.ProfileID]
		if p == nil {
			continue
		}
		out = append(out, gin.H{"id": p.ID, "name": p.Name, "url": s.siteOrigin(c) + "/sub/g/" + g.Token, "expires_at": p.ExpiresAt, "last_used_at": g.LastUsedAt})
	}
	c.JSON(200, gin.H{"items": out})
}

// serveGroup 输出订阅组：令牌是用户的分配令牌或匿名分享令牌。用户停用 / 到期、分享撤下 / 过期都拒绝；
// 订阅组到期同样返回 403，不生成看似可用的占位节点。
func (s *Server) serveGroup(c *gin.Context) {
	if !s.Config.Installed || s.Store == nil {
		failure(c, 503, "setup_required")
		return
	}
	ctx := c.Request.Context()
	if !s.rate(c, "sub-group", 120) {
		return
	}
	token := c.Param("token")
	if len(token) < 16 || len(token) > 128 {
		failure(c, 404, "subscription_not_found")
		return
	}
	if n, err := s.Store.KV.Incr(ctx, "limit:sub-group-token:"+digest(token), 10*time.Minute); err != nil {
		failInternal(c, 503, "rate_limit_unavailable", err)
		return
	} else if n > 120 {
		failure(c, 429, "rate_limited")
		return
	}
	if wantsBrowserPage(c) && s.disguised(ctx) {
		disguisePage(c)
		return
	}
	var p *ent.SubProfile
	if g, err := s.Store.Ent.SubGrant.Query().Where(subgrant.TokenEQ(token)).Only(ctx); err == nil {
		u, err := s.Store.Ent.User.Get(ctx, g.UserID)
		if err != nil || !u.Enabled || u.ExpiresAt != nil && time.Now().After(*u.ExpiresAt) {
			failure(c, 403, "subscription_inactive")
			return
		}
		if p, err = s.Store.Ent.SubProfile.Get(ctx, g.ProfileID); err != nil {
			failure(c, 404, "subscription_not_found")
			return
		}
		c.Request = c.Request.WithContext(context.WithValue(ctx, catalogSubjectKey{}, u))
		_ = g.Update().SetLastUsedAt(time.Now()).Exec(ctx)
	} else if sp, err := s.Store.Ent.SubProfile.Query().Where(subprofile.ShareTokenEQ(digest(token))).Only(ctx); err == nil {
		if sp.ShareExpiresAt == nil || time.Now().After(*sp.ShareExpiresAt) {
			failure(c, 403, "subscription_inactive")
			return
		}
		p = sp
	} else {
		failure(c, 404, "subscription_not_found")
		return
	}
	s.writeGroup(c, p, "", false)
}

// writeGroup 输出订阅组内容；target 为空时按 UA 与查询参数判断格式。
func (s *Server) writeGroup(c *gin.Context, p *ent.SubProfile, forced string, allowRefresh bool) {
	ctx := c.Request.Context()
	if !p.Enabled {
		failure(c, 404, "subscription_not_found")
		return
	}
	if p.ExpiresAt != nil && !time.Now().Before(*p.ExpiresAt) {
		failure(c, 403, "subscription_inactive")
		return
	}
	ctx, finish := s.startSubscriptionRun(ctx, p.ID)
	var runErr error
	defer func() { finish(runErr) }()
	ua := c.GetHeader("User-Agent")
	target := forced
	if target == "" {
		target = subgroup.Target(ua, c.Request.URL.RawQuery)
	}
	var list string
	var g SubscriptionSettings
	var tpl subgroup.Template
	{
		var err error
		if list, _, tpl, g, err = s.groupNodes(ctx, p, ua, allowRefresh && c.Query("refresh") != ""); err != nil {
			runErr = err
			failInternal(c, 503, "subscription_unavailable", err)
			return
		}
	}
	managed := s.siteOrigin(c) + c.Request.URL.Path
	var filterErr error
	list, filterErr = s.filterCatalogGroup(ctx, list)
	if filterErr != nil {
		runErr = filterErr
		failure(c, 403, "subscription_no_authorized_nodes")
		return
	}
	brand, err := s.readBrand(ctx)
	if err != nil {
		runErr = err
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	meta := brand.forSubscription(p.Name)
	options := s.renderOptions(p, g, ua, c.Request.URL.RawQuery, managed)
	options.FileName = meta.ImportName
	if groupName := strings.TrimSpace(c.Query("group")); groupName != "" &&
		strings.EqualFold(strings.TrimSpace(c.Query("target")), "base64") &&
		(forced == "" || strings.EqualFold(forced, "shadowrocket")) {
		c.Header("Cache-Control", "no-store")
		if options.Engine == "external" {
			runErr = errors.New("external_conversion_removed")
			failure(c, 422, "format_conversion_failed")
			return
		}
		body, ct, err := subgroup.RenderGroupNodes(list, groupName, options, tpl)
		if err == nil && len(body) > maxSubscriptionOutputBytes {
			body, err = nil, errors.New("profile_output_too_large")
		}
		if err != nil {
			runErr = err
			if errors.Is(err, subgroup.ErrGroupNotFound) {
				failure(c, 404, "group_not_found")
				return
			}
			failure(c, 422, "format_conversion_failed")
			return
		}
		runErr = writeSubscriptionBody(c, ctx, p.ID, ct, body)
		return
	}
	body, ct, _, err := s.renderGroup(ctx, p, list, target, options, tpl)
	if err != nil {
		runErr = err
		failure(c, 422, "format_conversion_failed")
		return
	}
	_ = p.Update().AddDownloads(1).Exec(ctx)
	s.recordSubCheck(withTrace(ctx, c.GetString("trace_id")), "profile-"+itoa(p.ID), "订阅组 · "+p.Name, target, body)
	c.Header("Cache-Control", "no-store")
	c.Header("Profile-Update-Interval", itoa(g.UpdateInterval))
	meta.headers(c, managed)
	runErr = writeSubscriptionBody(c, ctx, p.ID, ct, body)
}

func userIDIn(ids []int) predicate.User { return user.IDIn(ids...) }

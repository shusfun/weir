package center

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/proxygroupversion"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	groupCustomized = "customized"
	groupRejected   = "rejected"
)

type proxyPolicyLockContextKey struct{}

func withProxyPolicyLock(ctx context.Context, uid int) context.Context {
	return context.WithValue(ctx, proxyPolicyLockContextKey{}, uid)
}

func proxyPolicyLockHeld(ctx context.Context, uid int) bool {
	held, ok := ctx.Value(proxyPolicyLockContextKey{}).(int)
	return ok && held == uid
}

func writeGroupVersion(ctx context.Context, tx *ent.Tx, ownerID int, group contracts.ProxyGroup, deleted bool) (err error) {
	finish := operationStage(ctx, "proxy.group.version", "owner_id", ownerID, "group_id", group.ID, "deleted", deleted)
	defer func() { finish(err) }()
	active, err := tx.ProxyGroupVersion.Query().Where(proxygroupversion.OwnerIDEQ(ownerID), proxygroupversion.GroupIDEQ(group.ID), proxygroupversion.ValidUntilIsNil()).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if active != nil {
		if !deleted && sameProxyGroup(active.Snapshot, group) {
			return nil
		}
		if !now.After(active.ValidFrom) {
			now = active.ValidFrom.Add(time.Microsecond)
		}
		if err := active.Update().SetValidUntil(now).Exec(ctx); err != nil {
			return err
		}
	}
	if deleted {
		return nil
	}
	return tx.ProxyGroupVersion.Create().SetOwnerID(ownerID).SetGroupID(group.ID).SetSnapshot(group).
		SetValidFrom(now).SetTraceID(taskTrace(ctx)).Exec(ctx)
}

func allocateProxyGroupID(policy *contracts.ProxyPolicy) int {
	next := max(policy.NextGroupID, 1)
	for _, group := range policy.Groups {
		next = max(next, group.ID+1)
	}
	policy.NextGroupID = next + 1
	return next
}

func groupNameTaken(groups []contracts.ProxyGroup, name string) bool {
	return slices.ContainsFunc(groups, func(group contracts.ProxyGroup) bool { return strings.EqualFold(group.Name, name) })
}

func (s *Server) refreshGroupInheritance(ctx context.Context, uid int) (account *ent.User, err error) {
	if proxyPolicyLockHeld(ctx, uid) {
		account, err = s.Store.Ent.User.Get(ctx, uid)
		if err != nil {
			return nil, err
		}
		return s.syncGroupInheritanceLocked(ctx, account, true)
	}
	err = s.Store.Lock.Do(ctx, "proxy-policy:"+itoa(uid), func(ctx context.Context) error {
		var err error
		account, err = s.Store.Ent.User.Get(ctx, uid)
		if err != nil {
			return err
		}
		account, err = s.syncGroupInheritanceLocked(ctx, account, true)
		return err
	})
	return account, err
}

func (s *Server) globalOwner(ctx context.Context) (*ent.User, error) {
	return s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).Order(ent.Asc(user.FieldCreatedAt, user.FieldID)).First(ctx)
}

func isGlobalFollower(pol contracts.ProxyPolicy) bool {
	return !pol.OverrideGlobal
}

// computeProxyModes 基于单次用户列表查询同时算出全局所有者、跟随者数量与每个用户的模式。
func computeProxyModes(items []*ent.User) (ownerID int, followers int, modes map[int]string, err error) {
	var owner *ent.User
	for _, u := range items {
		if u.Role != user.RoleAdmin {
			continue
		}
		if owner == nil || u.CreatedAt.Before(owner.CreatedAt) || (u.CreatedAt.Equal(owner.CreatedAt) && u.ID < owner.ID) {
			owner = u
		}
	}
	if owner != nil {
		ownerID = owner.ID
	}
	modes = make(map[int]string, len(items))
	for _, u := range items {
		switch {
		case owner != nil && u.ID == owner.ID:
			modes[u.ID] = contracts.ProxyModeGlobalOwner
		case u.Role == user.RoleAdmin:
			modes[u.ID] = contracts.ProxyModeCustom
		default:
			pol, pErr := loadPolicy(u)
			if pErr != nil {
				return 0, 0, nil, pErr
			}
			if pol.OverrideGlobal {
				modes[u.ID] = contracts.ProxyModeCustom
			} else {
				modes[u.ID] = contracts.ProxyModeInherit
				if u.Role == user.RoleUser && (u.AllNodes || len(u.NodeIds) > 0) && isGlobalFollower(pol) {
					followers++
				}
			}
		}
	}
	return ownerID, followers, modes, nil
}

// refreshGlobalFollowers 在全局所有者修改共享直连清单后同步所有跟随用户；单用户失败只记录告警，不影响已提交的所有者变更。
// 调用方不应持有任何用户的 proxy-policy 锁，以免与并发请求产生锁顺序冲突。
func (s *Server) refreshGlobalFollowers(ctx context.Context, ownerID int) {
	owner, err := s.globalOwner(ctx)
	if err != nil {
		if !ent.IsNotFound(err) {
			slog.WarnContext(ctx, "refresh global followers skipped: owner lookup failed", "trace", taskTrace(ctx), "owner_id", ownerID, "error", err)
		}
		return
	}
	if owner.ID != ownerID {
		return
	}
	users, err := s.Store.Ent.User.Query().
		Where(user.RoleEQ(user.RoleUser)).
		Select(user.FieldID, user.FieldRole, user.FieldAllNodes, user.FieldNodeIds, user.FieldProxyPolicy).
		Order(ent.Asc(user.FieldID)).
		All(ctx)
	if err != nil {
		slog.WarnContext(ctx, "refresh global followers skipped: list users failed", "trace", taskTrace(ctx), "owner_id", ownerID, "error", err)
		return
	}
	syncCtx := WithRevisionCause(ctx, "proxy.group", ownerID)
	for _, u := range users {
		if syncCtx.Err() != nil {
			slog.WarnContext(syncCtx, "refresh global followers stopped: context canceled", "trace", taskTrace(syncCtx), "owner_id", ownerID, "error", syncCtx.Err())
			return
		}
		pol, pErr := loadPolicy(u)
		if pErr != nil {
			slog.WarnContext(syncCtx, "refresh global follower skipped: invalid proxy policy", "trace", taskTrace(syncCtx), "owner_id", ownerID, "user_id", u.ID, "error", pErr)
			continue
		}
		if pol.OverrideGlobal {
			continue
		}
		hasInherited := len(pol.GroupInheritance) > 0 || slices.ContainsFunc(pol.Custom.Entries, func(e contracts.CustomEntry) bool { return e.Inherited != nil })
		if !u.AllNodes && len(u.NodeIds) == 0 && !hasInherited {
			continue
		}
		if _, err := s.refreshGroupInheritance(syncCtx, u.ID); err != nil {
			slog.WarnContext(syncCtx, "refresh global follower failed", "trace", taskTrace(syncCtx), "owner_id", ownerID, "user_id", u.ID, "error", err)
		}
	}
}

func (s *Server) syncGroupInheritanceLocked(ctx context.Context, account *ent.User, persist bool) (out *ent.User, err error) {
	policy, err := loadPolicy(account)
	if err != nil {
		return nil, err
	}
	hasInheritedEntries := slices.ContainsFunc(policy.Custom.Entries, func(e contracts.CustomEntry) bool { return e.Inherited != nil })
	if account.Role != user.RoleUser || policy.OverrideGlobal || (!account.AllNodes && len(account.NodeIds) == 0 && len(policy.GroupInheritance) == 0 && !hasInheritedEntries) {
		return account, nil
	}
	var owner *ent.User
	var sourceVersions []*ent.ProxyGroupVersion
	var sharedDirect []contracts.CustomEntry
	if account.AllNodes || len(account.NodeIds) > 0 {
		owner, err = s.globalOwner(ctx)
		if err != nil {
			return nil, err
		}
		sourceVersions, err = s.activeGroupVersionsFor(ctx, owner.ID, account)
		if err != nil {
			return nil, err
		}
		ownerPolicy, pErr := loadPolicy(owner)
		if pErr != nil {
			return nil, pErr
		}
		for _, e := range ownerPolicy.Custom.Entries {
			if e.Enabled && e.Target == "direct" {
				sharedDirect = append(sharedDirect, e)
			}
		}
	}
	before := slices.Clone(policy.Groups)
	beforeEntries := slices.Clone(policy.Custom.Entries)
	oldGroupNames := make(map[int]string, len(before))
	for _, g := range before {
		oldGroupNames[g.ID] = g.Name
	}
	tracked := make(map[int]bool, len(policy.GroupInheritance))
	for _, binding := range policy.GroupInheritance {
		if binding.State != groupCustomized {
			tracked[binding.LocalID] = true
		}
	}
	policy.Groups = slices.DeleteFunc(policy.Groups, func(group contracts.ProxyGroup) bool { return tracked[group.ID] })
	minimum := inheritedGroupMinMembers(account)
	type inheritedGroupRules struct {
		ownerID, groupID, localID int
		rules                     []contracts.GroupRule
	}
	var activeInherited []inheritedGroupRules
	for _, source := range sourceVersions {
		group := source.Snapshot
		if group.Selector != nil {
			copied := *group.Selector
			group.Selector = &copied
		}
		if (group.Selector == nil && len(group.Members) < minimum) || len(policy.Groups) >= contracts.MaxProxyGroups || groupNameTaken(policy.Groups, group.Name) {
			continue
		}
		index := slices.IndexFunc(policy.GroupInheritance, func(binding contracts.ProxyGroupInheritance) bool {
			return binding.OwnerID == source.OwnerID && binding.GroupID == source.GroupID
		})
		if index >= 0 {
			binding := policy.GroupInheritance[index]
			if binding.State != "" {
				continue
			}
			group.ID = binding.LocalID
		} else {
			group.ID = allocateProxyGroupID(&policy)
			policy.GroupInheritance = append(policy.GroupInheritance, contracts.ProxyGroupInheritance{
				OwnerID: source.OwnerID, GroupID: source.GroupID, LocalID: group.ID,
			})
		}
		if len(group.Rules) > 0 {
			activeInherited = append(activeInherited, inheritedGroupRules{
				ownerID: source.OwnerID, groupID: source.GroupID, localID: group.ID, rules: slices.Clone(group.Rules),
			})
		}
		group.Rules = nil
		policy.Groups = append(policy.Groups, group)
	}
	slices.SortFunc(policy.Groups, func(left, right contracts.ProxyGroup) int { return left.ID - right.ID })

	keptGroups := make(map[int]bool, len(policy.Groups))
	for _, g := range policy.Groups {
		keptGroups[g.ID] = true
	}
	prevInheritedID := map[contracts.RejectedInheritedRule]string{}
	for _, e := range beforeEntries {
		if e.Inherited != nil {
			prevInheritedID[contracts.RejectedInheritedRule{OwnerID: e.Inherited.OwnerID, GroupID: e.Inherited.GroupID, Kind: e.Kind, Value: e.Value}] = e.ID
		}
	}
	rejectedSet := make(map[contracts.RejectedInheritedRule]bool, len(policy.RejectedRules))
	for _, r := range policy.RejectedRules {
		rejectedSet[r] = true
	}
	nextEntries := make([]contracts.CustomEntry, 0, len(beforeEntries))
	seenRules := map[customRule]bool{}
	for _, e := range beforeEntries {
		if e.Inherited != nil {
			continue
		}
		if strings.HasPrefix(e.Target, "group:") {
			if gid, convErr := strconv.Atoi(strings.TrimPrefix(e.Target, "group:")); convErr == nil && !keptGroups[gid] {
				name := firstNonEmpty(oldGroupNames[gid], e.Target)
				e.Enabled = false
				e.Target = "proxy"
				e.Notice = fmt.Sprintf("原目标分组「%s」已不可用，规则已停用，请重新选择走向", name)
			}
		}
		seenRules[customRule{e.Kind, e.Value}] = true
		nextEntries = append(nextEntries, e)
	}
	type ruleCandidate struct {
		ownerID, groupID, localID int
		rule                      contracts.GroupRule
	}
	var candidates []ruleCandidate
	for _, ig := range activeInherited {
		for _, r := range ig.rules {
			candidates = append(candidates, ruleCandidate{ownerID: ig.ownerID, groupID: ig.groupID, localID: ig.localID, rule: r})
		}
	}
	slices.SortFunc(candidates, func(a, b ruleCandidate) int {
		if a.rule.Order != b.rule.Order {
			return a.rule.Order - b.rule.Order
		}
		return a.groupID - b.groupID
	})
	for _, c := range candidates {
		rk := customRule{c.rule.Kind, c.rule.Value}
		rejKey := contracts.RejectedInheritedRule{OwnerID: c.ownerID, GroupID: c.groupID, Kind: c.rule.Kind, Value: c.rule.Value}
		if rejectedSet[rejKey] || seenRules[rk] || len(nextEntries) >= customMaxRules {
			continue
		}
		seenRules[rk] = true
		id := prevInheritedID[rejKey]
		if id == "" {
			id = "inh-" + digest(fmt.Sprintf("%d:%d:%s:%s", c.ownerID, c.groupID, c.rule.Kind, c.rule.Value))[:20]
		}
		nextEntries = append(nextEntries, contracts.CustomEntry{
			ID: id, Kind: c.rule.Kind, Value: c.rule.Value, Target: "group:" + itoa(c.localID), Enabled: true,
			Inherited: &contracts.InheritedRuleRef{OwnerID: c.ownerID, GroupID: c.groupID},
		})
	}
	// 共享直连条目排在分组继承规则之后，复用同一套去重、拒绝与上限约束。
	if owner != nil {
		for _, e := range sharedDirect {
			rk := customRule{e.Kind, e.Value}
			rejKey := contracts.RejectedInheritedRule{OwnerID: owner.ID, GroupID: 0, Kind: e.Kind, Value: e.Value}
			if rejectedSet[rejKey] || seenRules[rk] || len(nextEntries) >= customMaxRules {
				continue
			}
			seenRules[rk] = true
			id := prevInheritedID[rejKey]
			if id == "" {
				id = "inh-" + digest(fmt.Sprintf("%d:0:%s:%s", owner.ID, e.Kind, e.Value))[:20]
			}
			nextEntries = append(nextEntries, contracts.CustomEntry{
				ID: id, Kind: e.Kind, Value: e.Value, Target: "direct", Enabled: true, Bypass: e.Bypass,
				Inherited: &contracts.InheritedRuleRef{OwnerID: owner.ID, GroupID: 0},
			})
		}
	}

	groupsSame := slices.EqualFunc(before, policy.Groups, sameProxyGroup)
	entriesSame := slices.EqualFunc(beforeEntries, nextEntries, sameCustomEntry)
	if groupsSame && entriesSame {
		return account, nil
	}
	if !entriesSame {
		policy.Custom.Entries = nextEntries
		policy.Custom.Revision++
	}
	policy.Revision++
	pm, err := policyMap(policy)
	if err != nil {
		return nil, err
	}
	if !persist {
		copy := *account
		copy.ProxyPolicy = pm
		return &copy, nil
	}
	finish := operationStage(ctx, "proxy.group.inherit", "user_id", account.ID, "policy_revision", policy.Revision, "group_count", len(policy.Groups))
	defer func() { finish(err) }()
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	updated, err := tx.User.UpdateOneID(account.ID).SetProxyPolicy(pm).Save(ctx)
	if err != nil {
		return nil, err
	}
	err = tx.Audit.Create().SetActor(causeFrom(ctx).Actor).SetAction("proxy.group.inherit").SetTarget("user:" + itoa(account.ID)).SetResult("ok").
		SetDetail(map[string]any{"trace_id": taskTrace(ctx), "policy_revision": policy.Revision}).Exec(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	slog.DebugContext(ctx, "proxy groups reconciled", "trace", taskTrace(ctx), "user_id", account.ID)
	return updated.Unwrap(), nil
}

func sameInheritedRef(left, right *contracts.InheritedRuleRef) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func sameCustomEntry(left, right contracts.CustomEntry) bool {
	return left.ID == right.ID && left.Kind == right.Kind && left.Value == right.Value &&
		left.Target == right.Target && left.Enabled == right.Enabled && left.Bypass == right.Bypass &&
		left.Notice == right.Notice && sameInheritedRef(left.Inherited, right.Inherited)
}

func sameGroupSelector(left, right *contracts.ProxyGroupSelector) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func sameProxyGroup(left, right contracts.ProxyGroup) bool {
	return left.ID == right.ID && left.Name == right.Name && left.Kind == right.Kind &&
		sameGroupSelector(left.Selector, right.Selector) &&
		left.IntervalSeconds == right.IntervalSeconds && left.ToleranceMS == right.ToleranceMS &&
		slices.Equal(left.Members, right.Members) && slices.Equal(left.Rules, right.Rules)
}

func (s *Server) activeGroupVersions(ctx context.Context, account *ent.User) ([]*ent.ProxyGroupVersion, error) {
	if !account.AllNodes && len(account.NodeIds) == 0 {
		return nil, nil
	}
	primary, err := s.globalOwner(ctx)
	if err != nil {
		return nil, err
	}
	return s.activeGroupVersionsFor(ctx, primary.ID, account)
}

func (s *Server) activeGroupVersionsFor(ctx context.Context, ownerID int, account *ent.User) ([]*ent.ProxyGroupVersion, error) {
	versions, err := s.Store.Ent.ProxyGroupVersion.Query().Where(proxygroupversion.OwnerIDEQ(ownerID), proxygroupversion.ValidUntilIsNil()).
		Order(ent.Asc(proxygroupversion.FieldGroupID)).All(ctx)
	if err != nil || len(versions) == 0 {
		return versions, err
	}
	nodes, err := s.userNodeIDs(ctx, account)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(nodes))
	for id := range nodes {
		allowed["node:"+itoa(id)] = true
	}
	for _, version := range versions {
		if version.Snapshot.Selector != nil {
			continue
		}
		version.Snapshot.Members = slices.DeleteFunc(version.Snapshot.Members, func(ref string) bool { return !allowed[ref] })
	}
	return versions, nil
}

func inheritedGroupMinMembers(account *ent.User) int {
	if account.AllNodes {
		return 1
	}
	return 2
}

func groupInheritanceMinimums(account *ent.User, policy contracts.ProxyPolicy) map[int]int {
	selectors := make(map[int]bool, len(policy.Groups))
	for _, g := range policy.Groups {
		if g.Selector != nil {
			selectors[g.ID] = true
		}
	}
	minimums := make(map[int]int, len(policy.GroupInheritance))
	for _, binding := range policy.GroupInheritance {
		if binding.State == "" && !selectors[binding.LocalID] {
			minimums[binding.LocalID] = inheritedGroupMinMembers(account)
		}
	}
	return minimums
}

func markInheritedGroup(policy *contracts.ProxyPolicy, id int, state string) {
	for index, binding := range policy.GroupInheritance {
		if binding.LocalID == id {
			policy.GroupInheritance[index].State = state
			return
		}
	}
}

package center

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

const scenarioV2MigrationKey = "migration:scenario-v2-groups"

// migrateScenarioV2Groups 定向迁移旧版场景分组：
// 1. 删除「高速直连」组，将其规则指向改为 auto，并移除对应继承绑定；
// 2. 将同出口且均为 node 成员的旧版「AI 极速」组原地升级为「AI 专线」选择器组（保留 ID）；
// 3. 删除指向「AI 专线」选择器组的已降级登录域名规则（保留指向其他目标的同名规则）。
// KV 标记确保正常只运行一次；清掉 KV 重跑也保持零变更零写入。
func (s *Server) migrateScenarioV2Groups(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	if _, done, err := s.Store.KV.Get(ctx, scenarioV2MigrationKey); err != nil {
		return err
	} else if done {
		return nil
	}
	demoted := make(map[string]bool, len(aiDemotedLoginDomains()))
	for _, d := range aiDemotedLoginDomains() {
		demoted[strings.ToLower(strings.TrimSpace(d))] = true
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
			if len(p.Groups) == 0 {
				return nil
			}
			hasAIGroup := slices.ContainsFunc(p.Groups, func(g contracts.ProxyGroup) bool {
				return strings.EqualFold(g.Name, contracts.ScenarioAIGroupName)
			})
			nextGroups := make([]contracts.ProxyGroup, 0, len(p.Groups))
			removedLocalIDs := map[int]bool{}
			aiTargets := map[string]bool{}
			var deletedDaily, upgradedAI, versionSyncAI []contracts.ProxyGroup
			changed := false
			entriesChanged := false

			for _, g := range p.Groups {
				if g.Name == "高速直连" {
					changed = true
					removedLocalIDs[g.ID] = true
					deletedDaily = append(deletedDaily, g)
					target := "group:" + itoa(g.ID)
					for idx := range p.Custom.Entries {
						if p.Custom.Entries[idx].Target == target {
							p.Custom.Entries[idx].Target = "auto"
							entriesChanged = true
						}
					}
					continue
				}
				if g.Name == contracts.LegacyScenarioAIGroupName && g.Selector == nil {
					if hasAIGroup {
						slog.WarnContext(ctx, "scenario v2 migration skipped legacy AI group",
							"user_id", latest.ID, "group_id", g.ID, "reason", "target group name already exists")
						nextGroups = append(nextGroups, g)
						continue
					}
					exitID, reason, qErr := s.resolveUniformNodeExit(ctx, g.Members)
					if qErr != nil {
						return qErr
					}
					if reason != "" {
						slog.WarnContext(ctx, "scenario v2 migration skipped legacy AI group",
							"user_id", latest.ID, "group_id", g.ID, "reason", reason)
						nextGroups = append(nextGroups, g)
						continue
					}
					g.Name = contracts.ScenarioAIGroupName
					g.Kind = "fallback"
					g.Selector = &contracts.ProxyGroupSelector{ExitIDs: []int{exitID}}
					g.Members = nil
					hasAIGroup = true
					changed = true
					aiTargets["group:"+itoa(g.ID)] = true
					upgradedAI = append(upgradedAI, g)
					nextGroups = append(nextGroups, g)
					continue
				}
				if g.Selector != nil && strings.EqualFold(g.Name, contracts.ScenarioAIGroupName) {
					aiTargets["group:"+itoa(g.ID)] = true
					versionSyncAI = append(versionSyncAI, g)
				}
				nextGroups = append(nextGroups, g)
			}
			demotedRemoved := false
			if len(aiTargets) > 0 && len(p.Custom.Entries) > 0 {
				nextEntries := make([]contracts.CustomEntry, 0, len(p.Custom.Entries))
				for _, entry := range p.Custom.Entries {
					if (entry.Kind == "domain" || entry.Kind == "domain_suffix") &&
						aiTargets[entry.Target] &&
						demoted[strings.ToLower(strings.TrimSpace(entry.Value))] {
						demotedRemoved = true
						entriesChanged = true
						changed = true
						continue
					}
					nextEntries = append(nextEntries, entry)
				}
				if demotedRemoved {
					p.Custom.Entries = nextEntries
				}
			}
			if !changed {
				return nil
			}
			p.Groups = nextGroups
			if len(removedLocalIDs) > 0 && len(p.GroupInheritance) > 0 {
				p.GroupInheritance = slices.DeleteFunc(p.GroupInheritance, func(b contracts.ProxyGroupInheritance) bool {
					return removedLocalIDs[b.LocalID]
				})
			}
			if entriesChanged {
				p.Custom.Revision++
			}
			p.Revision++
			tx, e := s.Store.Ent.Tx(ctx)
			if e != nil {
				return e
			}
			defer tx.Rollback()
			if latest.Role == user.RoleAdmin {
				for _, dg := range deletedDaily {
					if e = writeGroupVersion(ctx, tx, latest.ID, dg, true); e != nil {
						return e
					}
				}
				for _, ug := range upgradedAI {
					if e = writeGroupVersion(ctx, tx, latest.ID, groupWithBoundRules(p, ug), false); e != nil {
						return e
					}
				}
				if demotedRemoved {
					for _, sg := range versionSyncAI {
						if e = writeGroupVersion(ctx, tx, latest.ID, groupWithBoundRules(p, sg), false); e != nil {
							return e
						}
					}
				}
			}
			pm, e := policyMap(p)
			if e != nil {
				return e
			}
			if e = tx.User.UpdateOneID(latest.ID).SetProxyPolicy(pm).Exec(ctx); e != nil {
				return e
			}
			return tx.Commit()
		})
		if err != nil {
			return err
		}
	}
	return s.Store.KV.Set(ctx, scenarioV2MigrationKey, "1", 0)
}

func (s *Server) resolveUniformNodeExit(ctx context.Context, members []string) (int, string, error) {
	if len(members) == 0 {
		return 0, "empty members", nil
	}
	commonExitID := 0
	for _, ref := range members {
		if !strings.HasPrefix(ref, "node:") {
			return 0, "non-node member: " + ref, nil
		}
		nid, err := strconv.Atoi(strings.TrimPrefix(ref, "node:"))
		if err != nil || nid <= 0 {
			return 0, "invalid node ref: " + ref, nil
		}
		n, err := s.Store.Ent.Node.Get(ctx, nid)
		if ent.IsNotFound(err) {
			return 0, "node not found: " + ref, nil
		}
		if err != nil {
			return 0, "", err
		}
		if commonExitID == 0 {
			commonExitID = n.ExitID
		} else if n.ExitID != commonExitID {
			return 0, "members span multiple exits", nil
		}
	}
	ex, err := s.Store.Ent.Exit.Get(ctx, commonExitID)
	if ent.IsNotFound(err) {
		return 0, "exit not found", nil
	}
	if err != nil {
		return 0, "", err
	}
	if !ex.Enabled {
		return 0, "exit disabled", nil
	}
	return commonExitID, "", nil
}

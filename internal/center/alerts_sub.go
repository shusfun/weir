package center

import (
	"context"
	"fmt"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientdevice"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
)

const (
	alertSubPullGap         = "sub.pull_gap"
	alertSubProtectedDirect = "sub.protected_direct"
)

// subAlertConditions 聚合订阅侧告警条件：sub.pull_gap 与 sub.protected_direct。
func (s *Server) subAlertConditions(ctx context.Context, now time.Time, _ NotifySettings) ([]alertCondition, error) {
	now = now.UTC()
	users, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	userByID := make(map[int]*ent.User, len(users))
	for _, u := range users {
		userByID[u.ID] = u
	}
	links, err := s.Store.Ent.Link.Query().Order(ent.Asc(link.FieldUserID), ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var out []alertCondition
	if len(links) > 0 {
		month := now.Add(-pullKeep)
		day := now.Add(-24 * time.Hour)
		pullDaysFrom := now.Truncate(24*time.Hour).AddDate(0, 0, -(pullWindowDays - 1))
		stats, err := s.aggregateLinkPulls(ctx, 0, month, day, pullDaysFrom)
		if err != nil {
			return nil, err
		}
		linkIDs := make([]int, 0, len(links))
		for _, l := range links {
			linkIDs = append(linkIDs, l.ID)
		}
		deviceSeen, err := s.maxClientDeviceSeenByLink(ctx, linkIDs)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			u := userByID[l.UserID]
			if u == nil {
				continue
			}
			stat := stats[l.ID]
			var lastOKAt *time.Time
			expectedSec := 0
			if stat.lastOK != nil {
				t := stat.lastOK.At.UTC()
				if seen, ok := deviceSeen[l.ID]; ok && seen.After(t) {
					t = seen
				}
				lastOKAt = &t
				expectedSec = stat.lastOK.ExpectedIntervalSec
			}
			gapState, overdueSec := pullGapState(now, l.Enabled, windowState(u, l, now) == "active", lastOKAt, expectedSec)
			if gapState != "suspected_gap" {
				continue
			}
			name := firstNonEmpty(l.Name, "链接 #"+itoa(l.ID))
			href := "/links?user=" + itoa(l.UserID)
			a := newAlert(
				now,
				alertSubPullGap,
				"warning",
				"link",
				l.ID,
				name,
				"订阅链接「"+name+"」推测断档：超过 2 倍刷新间隔未成功拉取",
				fmt.Sprintf("已超过 2 倍刷新间隔（%d 秒）未成功拉取，超出 %d 秒。", expectedSec, overdueSec),
				href,
			)
			a.notifyName = "订阅链接 #" + itoa(l.ID)
			a.message = fmt.Sprintf("超过 2 倍刷新间隔未成功拉取（超出 %d 秒）", overdueSec)
			out = append(out, a)
		}
	}
	hosts, err := s.protectedHosts(ctx, "")
	if err != nil {
		return nil, err
	}
	if len(hosts) > 0 {
		for _, u := range users {
			pol, err := loadPolicy(u)
			if err != nil {
				return nil, err
			}
			count := 0
			for _, e := range pol.Custom.Entries {
				if !e.Enabled || (e.Target != "direct" && !e.Bypass) {
					continue
				}
				if _, ok := subout.MatchesProtectedHost(hosts, e.Kind, e.Value); ok {
					count++
				}
			}
			if count == 0 {
				continue
			}
			name := firstNonEmpty(u.Name, u.Email, "用户 #"+itoa(u.ID))
			href := "/users?user=" + itoa(u.ID)
			a := newAlert(
				now,
				alertSubProtectedDirect,
				"warning",
				"user",
				u.ID,
				name,
				fmt.Sprintf("用户「%s」有 %d 条直连规则指向中心域名，已被系统忽略", name, count),
				"建议停用或删除这些条目",
				href,
			)
			a.notifyName = "用户 #" + itoa(u.ID)
			a.message = fmt.Sprintf("有 %d 条直连规则指向中心域名，已被系统忽略", count)
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Server) maxClientDeviceSeenByLink(ctx context.Context, linkIDs []int) (map[int]time.Time, error) {
	if len(linkIDs) == 0 {
		return nil, nil
	}
	devs, err := s.Store.Ent.ClientDevice.Query().
		Where(clientdevice.LinkIDIn(linkIDs...), clientdevice.RevokedAtIsNil(), clientdevice.LastSeenAtNotNil()).
		Select(clientdevice.FieldLinkID, clientdevice.FieldLastSeenAt).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int]time.Time, len(devs))
	for _, d := range devs {
		if d.LastSeenAt == nil {
			continue
		}
		t := d.LastSeenAt.UTC()
		if cur, ok := out[d.LinkID]; !ok || t.After(cur) {
			out[d.LinkID] = t
		}
	}
	return out, nil
}

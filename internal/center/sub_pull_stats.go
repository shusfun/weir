package center

import (
	"context"
	"sort"
	"strconv"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/subpull"
	"github.com/shusfun/weir/internal/store/ent/user"
)

// 订阅链接用量统计：按链接聚合拉取次数、客户端分布与每日状态。

type clientCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// linkStats：普通用户是自己的全部链接；管理员是全部用户的链接，可用 ?user= 只看一个用户。
func (s *Server) linkStats(c *gin.Context, admin bool) {
	uid := 0
	if !admin {
		uid = c.MustGet("account").(*ent.User).ID
	} else if id, err := strconv.Atoi(c.Query("user")); err == nil && id > 0 {
		uid = id
	}
	ctx := c.Request.Context()
	out, err := s.collectLinkStatsFor(ctx, uid, true, admin)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	keepDays := int(pullKeep.Hours() / 24)
	if policyDoc, perr := s.retentionPolicy(ctx); perr == nil && policyDoc.Policy.PullDays > 0 {
		keepDays = policyDoc.Policy.PullDays
	}
	now := time.Now().UTC()
	pullDaysFrom := now.Truncate(24*time.Hour).AddDate(0, 0, -(pullWindowDays - 1))
	c.JSON(200, gin.H{"items": out, "keep_days": keepDays, "pull_days_from": pullDaysFrom.Format(time.RFC3339), "timezone": "UTC"})
}

// collectLinkStats 汇总链接最近 30 天的拉取与最近 21 天每日分布；uid 为 0 是全部用户。withSource 为假时（给 dsh）最近一次拉取不带来源 IP、
// 位置、运营商与 User-Agent，只留时间、客户端、格式与结果。
func (s *Server) collectLinkStats(ctx context.Context, uid int, withSource bool) ([]gin.H, error) {
	return s.collectLinkStatsFor(ctx, uid, withSource, false)
}

func (s *Server) collectLinkStatsFor(ctx context.Context, uid int, withSource, admin bool) ([]gin.H, error) {
	q := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID))
	if uid > 0 {
		q = q.Where(user.IDEQ(uid))
	}
	users, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	policyDoc, err := s.retentionPolicy(ctx)
	if err != nil {
		return nil, err
	}
	keepDays := policyDoc.Policy.PullDays
	if keepDays <= 0 {
		keepDays = int(pullKeep.Hours() / 24)
	}
	now := time.Now().UTC()
	today := now.Truncate(24 * time.Hour)
	pullDaysFrom := today.AddDate(0, 0, -(pullWindowDays - 1))
	retentionFloor := today.AddDate(0, 0, -keepDays)
	day, month := now.Add(-24*time.Hour), now.Add(-pullKeep)
	lq := s.Store.Ent.Link.Query().Order(ent.Asc(link.FieldUserID), ent.Asc(link.FieldID))
	if uid > 0 {
		lq.Where(link.UserIDEQ(uid))
	}
	links, err := lq.All(ctx)
	if err != nil {
		return nil, err
	}
	byUser := make(map[int][]*ent.Link)
	for _, l := range links {
		byUser[l.UserID] = append(byUser[l.UserID], l)
	}
	stats, err := s.aggregateLinkPulls(ctx, uid, month, day, pullDaysFrom)
	if err != nil {
		return nil, err
	}
	var gateNames map[int]string
	if admin && withSource {
		var gateIDs []int
		for _, stat := range stats {
			if stat.last != nil && stat.last.Path == "proxy" && stat.last.ViaGateID != nil {
				gateIDs = append(gateIDs, *stat.last.ViaGateID)
			}
		}
		gateNames, err = s.gateNamesByID(ctx, gateIDs)
		if err != nil {
			return nil, err
		}
	}
	out := []gin.H{}
	for _, u := range users {
		for _, l := range byUser[u.ID] {
			stat := stats[l.ID]
			clients := stat.clients
			sort.Slice(clients, func(i, j int) bool {
				if clients[i].Count != clients[j].Count {
					return clients[i].Count > clients[j].Count
				}
				return clients[i].Name < clients[j].Name
			})
			start, end := linkWindow(u, l)
			createdDay := l.CreatedAt.UTC().Truncate(24 * time.Hour)
			pullDays := make([]*int, pullWindowDays)
			pullDayStates := make([]string, pullWindowDays)
			for i := 0; i < pullWindowDays; i++ {
				d := pullDaysFrom.AddDate(0, 0, i)
				if d.Before(createdDay) || d.Before(retentionFloor) {
					pullDays[i] = nil
					pullDayStates[i] = "unknown"
					continue
				}
				key := d.Format("2006-01-02")
				c := stat.dailyCounts[key]
				pullDays[i] = &c
				if c == 0 {
					pullDayStates[i] = "none"
				} else if stat.dailyWarn[key] {
					pullDayStates[i] = "warn"
				} else {
					pullDayStates[i] = "ok"
				}
			}
			winState := windowState(u, l, now)
			var lastOKAt *time.Time
			expectedSec := 0
			if stat.lastOK != nil {
				t := stat.lastOK.At.UTC()
				lastOKAt = &t
				expectedSec = stat.lastOK.ExpectedIntervalSec
			}
			gapState, overdueSec := pullGapState(now, l.Enabled, winState == "active", lastOKAt, expectedSec)
			v := gin.H{"id": l.ID, "name": l.Name, "user_id": u.ID, "user": firstNonEmpty(u.Name, u.Email), "enabled": l.Enabled,
				"state": winState, "starts_at": start, "ends_at": end, "used": l.Used,
				"pulls_24h": stat.day, "pulls_30d": stat.total, "refused_30d": stat.refused, "sources_30d": stat.sources, "clients": clients, "last_used_at": l.LastUsedAt,
				"pull_days": pullDays, "pull_day_states": pullDayStates, "pull_days_from": pullDaysFrom.Format(time.RFC3339), "timezone": "UTC",
				"pull_gap": gin.H{
					"state":                 gapState,
					"last_ok_at":            lastOKAt,
					"expected_interval_sec": pullIntervalValue(expectedSec),
					"overdue_sec":           overdueSec,
				}}
			if clients == nil {
				v["clients"] = []clientCount{}
			}
			if stat.last != nil {
				if withSource {
					v["last_pull"] = s.pullView(ctx, stat.last, admin, gateNames)
				} else {
					p := stat.last
					v["last_pull"] = gin.H{"at": p.At, "target": p.Target, "client": clientName(p.UserAgent), "status": p.Status}
				}
			}
			out = append(out, v)
		}
	}
	return out, nil
}

type linkPullAggregate struct {
	total, day, refused, sources int
	clients                      []clientCount
	last                         *ent.SubPull
	lastOK                       *ent.SubPull
	dailyCounts                  map[string]int
	dailyWarn                    map[string]bool
}

// Aggregate on the database so the result never materializes a month's raw
// pull history. The number of queries is independent of users and links.
func (s *Server) aggregateLinkPulls(ctx context.Context, uid int, month, day, pullDaysFrom time.Time) (map[int]linkPullAggregate, error) {
	where := []predicate.SubPull{subpull.AtGTE(month)}
	if uid > 0 {
		where = append(where, subpull.UserIDEQ(uid))
	}
	var totals []struct {
		LinkID  int `json:"link_id"`
		Total   int `json:"total"`
		Refused int `json:"refused"`
		Sources int `json:"sources"`
	}
	err := s.Store.Ent.SubPull.Query().Where(where...).GroupBy(subpull.FieldLinkID).Aggregate(
		func(sel *sql.Selector) string {
			sel.Select(sel.C(subpull.FieldLinkID), sql.As(sql.Count("*"), "total")).
				AppendSelectExprAs(store.CountStatusNotExpr(sel.C(subpull.FieldStatus), "ok"), "refused").
				AppendSelectExprAs(store.CountDistinctExpr(sel.C(subpull.FieldIP)), "sources")
			return ""
		},
	).Scan(ctx, &totals)
	if err != nil {
		return nil, err
	}
	out := make(map[int]linkPullAggregate, len(totals))
	for _, row := range totals {
		out[row.LinkID] = linkPullAggregate{total: row.Total, refused: row.Refused, sources: row.Sources}
	}
	var days []struct {
		LinkID int `json:"link_id"`
		Count  int `json:"count"`
	}
	if err = s.Store.Ent.SubPull.Query().Where(where...).Where(subpull.AtGT(day)).GroupBy(subpull.FieldLinkID).Aggregate(ent.Count()).Scan(ctx, &days); err != nil {
		return nil, err
	}
	for _, row := range days {
		v := out[row.LinkID]
		v.day = row.Count
		out[row.LinkID] = v
	}
	// Keep the same ordered UA recognition as the public detail projection,
	// including historical rows whose stored client label is absent or stale.
	var clients []struct {
		LinkID int    `json:"link_id"`
		Name   string `json:"name"`
		Count  int    `json:"count"`
	}
	if err = s.Store.Ent.SubPull.Query().Where(where...).GroupBy(subpull.FieldLinkID).Aggregate(
		func(sel *sql.Selector) string {
			sel.Select(sel.C(subpull.FieldLinkID), sql.As(sql.Count("*"), "count")).
				AppendSelectExprAs(store.CaseContainsExpr(sel.C(subpull.FieldUserAgent), clientNames, "未识别"), "name")
			sel.GroupBy("name")
			return ""
		},
	).Scan(ctx, &clients); err != nil {
		return nil, err
	}
	for _, row := range clients {
		v := out[row.LinkID]
		v.clients = append(v.clients, clientCount{row.Name, row.Count})
		out[row.LinkID] = v
	}
	latest, err := s.Store.Ent.SubPull.Query().Where(where...).Where(func(sel *sql.Selector) {
		newer := sql.Table(subpull.Table).As("newer")
		notNewest := sql.NotExists(sql.Select(newer.C(subpull.FieldID)).From(newer).Where(sql.And(
			sql.ColumnsEQ(newer.C(subpull.FieldLinkID), sel.C(subpull.FieldLinkID)),
			sql.Or(sql.ColumnsGT(newer.C(subpull.FieldAt), sel.C(subpull.FieldAt)), sql.And(
				sql.ColumnsEQ(newer.C(subpull.FieldAt), sel.C(subpull.FieldAt)), sql.ColumnsGT(newer.C(subpull.FieldID), sel.C(subpull.FieldID)))),
		)))
		newerOK := sql.Table(subpull.Table).As("newer_ok")
		notNewestOK := sql.And(
			sql.EQ(sel.C(subpull.FieldStatus), "ok"),
			sql.NotExists(sql.Select(newerOK.C(subpull.FieldID)).From(newerOK).Where(sql.And(
				sql.ColumnsEQ(newerOK.C(subpull.FieldLinkID), sel.C(subpull.FieldLinkID)),
				sql.EQ(newerOK.C(subpull.FieldStatus), "ok"),
				sql.Or(sql.ColumnsGT(newerOK.C(subpull.FieldAt), sel.C(subpull.FieldAt)), sql.And(
					sql.ColumnsEQ(newerOK.C(subpull.FieldAt), sel.C(subpull.FieldAt)), sql.ColumnsGT(newerOK.C(subpull.FieldID), sel.C(subpull.FieldID)))),
			))),
		)
		sel.Where(sql.Or(notNewest, notNewestOK))
	}).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range latest {
		v := out[row.LinkID]
		if v.last == nil || pullNewer(row, v.last) {
			v.last = row
		}
		if row.Status == "ok" && (v.lastOK == nil || pullNewer(row, v.lastOK)) {
			v.lastOK = row
		}
		out[row.LinkID] = v
	}
	var daily []struct {
		LinkID  int    `json:"link_id"`
		Day     string `json:"day"`
		Total   int    `json:"total"`
		Refused int    `json:"refused"`
	}
	dailyWhere := []predicate.SubPull{subpull.AtGTE(pullDaysFrom)}
	if uid > 0 {
		dailyWhere = append(dailyWhere, subpull.UserIDEQ(uid))
	}
	if err = s.Store.Ent.SubPull.Query().Where(dailyWhere...).GroupBy(subpull.FieldLinkID).Aggregate(
		func(sel *sql.Selector) string {
			dayExpr := store.UTCDayBucketExpr(s.Store.Driver, sel, subpull.FieldAt)
			sel.Select(sel.C(subpull.FieldLinkID), sql.As(dayExpr, "day"), sql.As(sql.Count("*"), "total")).
				AppendSelectExprAs(store.CountStatusNotExpr(sel.C(subpull.FieldStatus), "ok"), "refused")
			sel.GroupBy(dayExpr)
			return ""
		},
	).Scan(ctx, &daily); err != nil {
		return nil, err
	}
	for _, row := range daily {
		v := out[row.LinkID]
		if v.dailyCounts == nil {
			v.dailyCounts = map[string]int{}
			v.dailyWarn = map[string]bool{}
		}
		v.dailyCounts[row.Day] = row.Total
		if row.Refused > 0 {
			v.dailyWarn[row.Day] = true
		}
		out[row.LinkID] = v
	}
	return out, nil
}

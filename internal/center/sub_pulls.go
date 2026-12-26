package center

import (
	"context"
	"sort"
	"strconv"
	"strings"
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

// 订阅管理：统计每条链接被拉取的情况（次数、最后一次、用的什么客户端、从哪里来）与用量。
// 拉取记录保留 30 天，只给链接的主人与管理员看。

const (
	pullKeep       = 30 * 24 * time.Hour
	pullWindowDays = 21
)

// 很多客户端为了兼容机场会在 UA 中带上 clash-verge，具体应用必须先于兼容标记匹配。
var clientNames = [][2]string{
	{"flclash", "FlClash"}, {"flyclash", "FlyClash"}, {"mihomo.party", "Mihomo Party"}, {"mihomo-party", "Mihomo Party"}, {"mihomo party", "Mihomo Party"}, {"clashparty", "Clash Party"}, {"clash party", "Clash Party"}, {"clash-party", "Clash Party"},
	{"stash", "Stash"}, {"nyanpasu", "Clash Nyanpasu"}, {"clashmetaforandroid", "Clash Meta for Android"},
	{"hiddify", "Hiddify"}, {"sfa", "sing-box (Android)"}, {"sfi", "sing-box (iOS)"}, {"sfm", "sing-box (macOS)"},
	{"sing-box", "sing-box"}, {"karing", "Karing"}, {"shadowrocket", "Shadowrocket"}, {"quantumult", "Quantumult X"}, {"surge", "Surge"}, {"loon", "Loon"},
	{"egern", "Egern"}, {"v2rayng", "v2rayNG"}, {"v2rayn", "v2rayN"}, {"nekobox", "NekoBox"}, {"nekoray", "NekoRay"}, {"streisand", "Streisand"},
	{"clash-verge-rev", "Clash Verge Rev"}, {"clash verge rev", "Clash Verge Rev"}, {"clashvergerev", "Clash Verge Rev"}, {"clash-verge", "Clash Verge"}, {"clash verge", "Clash Verge"}, {"clash.meta", "Clash Meta"}, {"mihomo", "mihomo"}, {"clash", "Clash"},
	{"curl", "curl"}, {"wget", "wget"},
}

func clientName(ua string) string {
	low := strings.ToLower(ua)
	for _, c := range clientNames {
		if strings.Contains(low, c[0]) {
			return c[1]
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// 按字节截断时不切断多字节字符
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// recordPull 记一次拉取；写入失败不影响订阅本身。
func (s *Server) recordPull(c *gin.Context, l *ent.Link, target, status string) {
	ua := c.GetHeader("User-Agent")
	_ = s.Store.Ent.SubPull.Create().SetLinkID(l.ID).SetUserID(l.UserID).SetAt(time.Now().UTC()).SetTarget(truncate(target, 16)).
		SetClient(clientName(ua)).SetUserAgent(truncate(ua, 256)).SetIP(truncate(c.ClientIP(), 64)).SetTraceID(c.GetString("trace_id")).SetStatus(status).Exec(context.WithoutCancel(c.Request.Context()))
}

func (s *Server) prunePulls(ctx context.Context, now time.Time) error {
	doc, err := s.retentionPolicy(ctx)
	if err != nil {
		return err
	}
	cutoff := now.Add(-time.Duration(doc.Policy.PullDays) * 24 * time.Hour)
	_, err = pruneInBatches(ctx, s.pruneBatchSize(), func(ctx context.Context, limit int) (int, error) {
		ids, qerr := s.Store.Ent.SubPull.Query().Where(subpull.AtLT(cutoff)).Order(subpull.ByAt()).Limit(limit).IDs(ctx)
		if qerr != nil || len(ids) == 0 {
			return 0, qerr
		}
		return s.Store.Ent.SubPull.Delete().Where(subpull.IDIn(ids...), subpull.AtLT(cutoff)).Exec(ctx)
	})
	return err
}

func (s *Server) pullRoutes(auth, admin *gin.RouterGroup) {
	auth.GET("/me/link-stats", func(c *gin.Context) { s.linkStats(c, false) })
	admin.GET("/link-stats", func(c *gin.Context) { s.linkStats(c, true) })
	auth.GET("/me/links/:lid/pulls", func(c *gin.Context) { s.linkPulls(c, false) })
	admin.GET("/users/:uid/links/:lid/pulls", func(c *gin.Context) { s.linkPulls(c, true) })
}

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
	out, err := s.collectLinkStats(ctx, uid, true)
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
			v := gin.H{"id": l.ID, "name": l.Name, "user_id": u.ID, "user": firstNonEmpty(u.Name, u.Email), "enabled": l.Enabled,
				"state": windowState(u, l, now), "starts_at": start, "ends_at": end, "used": l.Used,
				"pulls_24h": stat.day, "pulls_30d": stat.total, "refused_30d": stat.refused, "sources_30d": stat.sources, "clients": clients, "last_used_at": l.LastUsedAt,
				"pull_days": pullDays, "pull_day_states": pullDayStates, "pull_days_from": pullDaysFrom.Format(time.RFC3339), "timezone": "UTC"}
			if clients == nil {
				v["clients"] = []clientCount{}
			}
			if stat.last != nil {
				if withSource {
					v["last_pull"] = s.pullView(ctx, stat.last)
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
		sel.Where(sql.NotExists(sql.Select(newer.C(subpull.FieldID)).From(newer).Where(sql.And(
			sql.ColumnsEQ(newer.C(subpull.FieldLinkID), sel.C(subpull.FieldLinkID)),
			sql.Or(sql.ColumnsGT(newer.C(subpull.FieldAt), sel.C(subpull.FieldAt)), sql.And(
				sql.ColumnsEQ(newer.C(subpull.FieldAt), sel.C(subpull.FieldAt)), sql.ColumnsGT(newer.C(subpull.FieldID), sel.C(subpull.FieldID)))),
		))))
	}).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range latest {
		v := out[row.LinkID]
		v.last = row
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

func (s *Server) pullView(ctx context.Context, p *ent.SubPull) gin.H {
	v := gin.H{"at": p.At, "target": p.Target, "client": clientName(p.UserAgent), "user_agent": p.UserAgent, "ip": p.IP, "status": p.Status, "trace_id": p.TraceID}
	if p.IP != "" {
		if place := s.locate(ctx, p.IP); place.Known {
			v["place"] = strings.Join(nonEmpty(place.Country, place.Region, place.City), " · ")
			v["org"] = place.Org
		}
	}
	return v
}

func nonEmpty(v ...string) []string {
	out := v[:0:0]
	for _, s := range v {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// linkPulls 是一条链接最近的拉取记录（最多 200 条，新的在前）。
func (s *Server) linkPulls(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	l, ok := s.linkParam(c, u)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	pulls, err := s.Store.Ent.SubPull.Query().Where(subpull.LinkIDEQ(l.ID)).Order(ent.Desc(subpull.FieldAt)).Limit(200).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out := make([]gin.H, 0, len(pulls))
	for _, p := range pulls {
		out = append(out, s.pullView(ctx, p))
	}
	c.JSON(200, gin.H{"items": out})
}

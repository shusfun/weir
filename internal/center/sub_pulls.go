package center

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/subpull"
)

// 订阅管理：统计每条链接被拉取的情况（次数、最后一次、用的什么客户端、从哪里来）与用量。
// 拉取记录保留 30 天，只给链接的主人与管理员看。

const (
	pullKeep       = 30 * 24 * time.Hour
	pullWindowDays = 21
)

// classifyPullPath 根据来源 IP 与唯一 Gate IP 目录判定拉取路径：proxy / direct / ""（未知）。
func (s *Server) classifyPullPath(ctx context.Context, rawIP string) (string, *int) {
	addr := parseValidAddr(strings.Trim(strings.TrimSpace(rawIP), "[]"))
	if !addr.IsValid() {
		return "", nil
	}
	dir, ok := s.gateIPDirectorySnapshot(ctx)
	if !ok || dir == nil {
		return "", nil
	}
	if entry, hit := dir.Lookup(addr); hit {
		gid := entry.GateID
		return "proxy", &gid
	}
	if dir.UnresolvedActive > 0 || (dir.ActiveGateCount > 0 && len(dir.byAddr) == 0) {
		return "", nil
	}
	return "direct", nil
}

func pullPathLabel(p string) string {
	switch p {
	case "proxy", "direct":
		return p
	default:
		return "unknown"
	}
}

func pullIntervalValue(sec int) any {
	if sec > 0 {
		return sec
	}
	return nil
}

func pullGapState(now time.Time, enabled, active bool, lastOK *time.Time, expectedSec int) (state string, overdueSec int) {
	if !enabled || !active {
		return "inactive", 0
	}
	if lastOK == nil || expectedSec <= 0 {
		return "unknown", 0
	}
	if int64(expectedSec) > math.MaxInt64/(2*int64(time.Second)) {
		return "ok", 0
	}
	threshold := time.Duration(expectedSec) * 2 * time.Second
	elapsed := now.Sub(*lastOK)
	if elapsed > threshold {
		return "suspected_gap", int((elapsed - threshold) / time.Second)
	}
	return "ok", 0
}

func pullNewer(a, b *ent.SubPull) bool {
	if !a.At.Equal(b.At) {
		return a.At.After(b.At)
	}
	return a.ID > b.ID
}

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
func (s *Server) recordPull(c *gin.Context, l *ent.Link, target, status string, expectedIntervalSec int) {
	ua := c.GetHeader("User-Agent")
	rawIP := c.ClientIP()
	reqCtx := context.WithoutCancel(c.Request.Context())
	if expectedIntervalSec < 0 {
		expectedIntervalSec = 0
	}
	path, viaGateID := s.classifyPullPath(reqCtx, rawIP)
	q := s.Store.Ent.SubPull.Create().SetLinkID(l.ID).SetUserID(l.UserID).SetAt(time.Now().UTC()).SetTarget(truncate(target, 16)).
		SetClient(clientName(ua)).SetUserAgent(truncate(ua, 256)).SetIP(truncate(rawIP, 64)).SetTraceID(c.GetString("trace_id")).SetStatus(status).
		SetExpectedIntervalSec(expectedIntervalSec).SetPath(path)
	if viaGateID != nil {
		q.SetViaGateID(*viaGateID)
	}
	if err := q.Exec(reqCtx); err != nil {
		slog.WarnContext(reqCtx, "sub pull record failed", "err", sanitizeReasonError(err))
	}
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

// gateNamesByID 批量查询 Gate 名称（覆盖全部状态，含已撤销）；物理删除的 ID 不在返回值中。
func (s *Server) gateNamesByID(ctx context.Context, ids []int) (map[int]string, error) {
	unique := uniqueInts(ids)
	if len(unique) == 0 {
		return nil, nil
	}
	rows, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(unique...)).Select(gate.FieldID, gate.FieldName).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int]string, len(rows))
	for _, row := range rows {
		out[row.ID] = row.Name
	}
	return out, nil
}

func (s *Server) pullView(ctx context.Context, p *ent.SubPull, admin bool, gateNames map[int]string) gin.H {
	v := gin.H{
		"at":                    p.At,
		"target":                p.Target,
		"client":                clientName(p.UserAgent),
		"user_agent":            p.UserAgent,
		"status":                p.Status,
		"trace_id":              p.TraceID,
		"path":                  pullPathLabel(p.Path),
		"expected_interval_sec": pullIntervalValue(p.ExpectedIntervalSec),
	}
	// 普通用户视角下，非直连（经 Gate 代理或路径未知）的记录不得暴露 IP、归属地、运营商、Gate 名称或 ID。
	if !admin && p.Path != "direct" {
		return v
	}
	v["ip"] = p.IP
	if admin && p.Path == "proxy" && p.ViaGateID != nil {
		v["via_gate_name"] = firstNonEmpty(strings.TrimSpace(gateNames[*p.ViaGateID]), "未知")
	}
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
	var gateNames map[int]string
	if admin {
		var gateIDs []int
		for _, p := range pulls {
			if p.Path == "proxy" && p.ViaGateID != nil {
				gateIDs = append(gateIDs, *p.ViaGateID)
			}
		}
		gateNames, err = s.gateNamesByID(ctx, gateIDs)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
	}
	out := make([]gin.H, 0, len(pulls))
	for _, p := range pulls {
		out = append(out, s.pullView(ctx, p, admin, gateNames))
	}
	c.JSON(200, gin.H{"items": out})
}

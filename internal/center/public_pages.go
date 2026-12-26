package center

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

// 公开页面：匿名可访问的介绍页（/p/<slug>），可展示已分享的订阅组卡片与留言板。
// 匿名接口只投影白名单字段；卡片只指向「已分享且未过期」的订阅组，不暴露任何令牌。

const (
	kindPage      = "public-page"
	kindGuestbook = "guestbook"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
var cardIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

type pageCard struct {
	ID        string `json:"id"`
	ProfileID int    `json:"profile_id"`
	Target    string `json:"target"`
	Title     string `json:"title"`
}

type guestbookConfig struct {
	Enabled        bool `json:"enabled"`
	AllowAnonymous bool `json:"allow_anonymous"`
	RequireAudit   bool `json:"require_audit"`
}

type statusBoardGate struct {
	GateID      int    `json:"gate_id"`
	PublicLabel string `json:"public_label"`
	Region      string `json:"region"`
}

type statusBoardConfig struct {
	Enabled       bool              `json:"enabled"`
	Title         string            `json:"title"`
	RequireToken  bool              `json:"require_token"`
	TokenSealed   string            `json:"token_sealed,omitempty"`
	ShowCPU       bool              `json:"show_cpu"`
	ShowMem       bool              `json:"show_mem"`
	ShowTraffic   bool              `json:"show_traffic"`
	ShowUptime24h bool              `json:"show_uptime_24h"`
	Gates         []statusBoardGate `json:"gates"`
}

type publicPageData struct {
	Enabled     bool              `json:"enabled"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Notice      string            `json:"notice"`
	NoticeTitle string            `json:"notice_title"`
	NoticeType  string            `json:"notice_type"`
	NoticeClose bool              `json:"notice_dismissible"`
	ShowLogin   bool              `json:"show_login"`
	Theme       string            `json:"theme"`
	ShowShare   bool              `json:"show_share"`
	Cards       []pageCard        `json:"cards"`
	Guestbook   guestbookConfig   `json:"guestbook"`
	StatusBoard statusBoardConfig `json:"status_board"`
}

func decodeStrict(m map[string]any, out any) error {
	raw, _ := json.Marshal(m)
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func toMap(v any) map[string]any {
	raw, _ := json.Marshal(v)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func validText(v string, max int) bool {
	return utf8.ValidString(v) && len(v) <= max && !strings.ContainsAny(v, "\x00")
}

func (s *Server) pageRoutes(ready, admin *gin.RouterGroup) {
	ready.GET("/pages/:slug", s.publicPage)
	ready.GET("/pages/:slug/cards/:id", s.pageCard)
	ready.GET("/pages/:slug/status", s.publicStatus)
	ready.GET("/pages/:slug/guestbook", s.publicGuestbook)
	ready.POST("/pages/:slug/guestbook", s.submitGuestbook)
	admin.GET("/public-pages", s.listPages)
	admin.POST("/public-pages", s.savePage)
	admin.PATCH("/public-pages/:id", s.savePage)
	admin.DELETE("/public-pages/:id", s.deletePage)
	admin.POST("/public-pages/:id/status-token/rotate", s.rotateStatusToken)
	admin.GET("/public-pages/:id/guestbook/config", s.getGuestbookConfig)
	admin.PUT("/public-pages/:id/guestbook/config", s.putGuestbookConfig)
	admin.GET("/public-pages/:id/guestbook/messages", s.adminGuestbook)
	admin.POST("/public-pages/:id/guestbook/messages", s.moderateGuestbook)
}

func sanitizePageData(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	if sb, ok := out["status_board"].(map[string]any); ok {
		sbCopy := make(map[string]any, len(sb))
		for k, v := range sb {
			sbCopy[k] = v
		}
		sealed, _ := sbCopy["token_sealed"].(string)
		delete(sbCopy, "token_sealed")
		sbCopy["has_token"] = sealed != ""
		out["status_board"] = sbCopy
	}
	return out
}

func pageView(r *ent.Resource) gin.H {
	return gin.H{"id": r.ID, "slug": r.Key, "data": sanitizePageData(r.Data), "created_at": r.CreatedAt}
}

func (s *Server) listPages(c *gin.Context) {
	items, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kindPage)).Order(ent.Asc(resource.FieldID)).All(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		out = append(out, pageView(it))
	}
	c.JSON(200, gin.H{"items": out})
}

func (s *Server) pageByID(c *gin.Context) (*ent.Resource, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		failure(c, 400, "invalid_id")
		return nil, false
	}
	r, err := s.Store.Ent.Resource.Query().Where(resource.IDEQ(id), resource.KindEQ(kindPage)).Only(c.Request.Context())
	if err != nil {
		failure(c, 404, "page_not_found")
		return nil, false
	}
	return r, true
}

// savePage 保存页面内容；留言板设置单独保存，状态看板随页面保存并保留既有令牌。
func (s *Server) savePage(c *gin.Context) {
	var req struct {
		Slug string `json:"slug"`
		Data struct {
			Enabled     bool               `json:"enabled"`
			Title       string             `json:"title"`
			Description string             `json:"description"`
			Notice      string             `json:"notice"`
			NoticeTitle string             `json:"notice_title"`
			NoticeType  string             `json:"notice_type"`
			NoticeClose bool               `json:"notice_dismissible"`
			ShowLogin   bool               `json:"show_login"`
			Theme       string             `json:"theme"`
			ShowShare   bool               `json:"show_share"`
			Cards       []pageCard         `json:"cards"`
			Guestbook   guestbookConfig    `json:"guestbook"`
			StatusBoard *statusBoardConfig `json:"status_board"`
		} `json:"data"`
	}
	if !bind(c, &req) {
		return
	}
	d := publicPageData{
		Enabled:     req.Data.Enabled,
		Title:       req.Data.Title,
		Description: req.Data.Description,
		Notice:      req.Data.Notice,
		NoticeTitle: req.Data.NoticeTitle,
		NoticeType:  req.Data.NoticeType,
		NoticeClose: req.Data.NoticeClose,
		ShowLogin:   req.Data.ShowLogin,
		Theme:       req.Data.Theme,
		ShowShare:   req.Data.ShowShare,
		Cards:       req.Data.Cards,
	}
	if !validText(d.Title, 200) || strings.TrimSpace(d.Title) == "" || !validText(d.Description, 4000) || !validText(d.Notice, 2000) || len(d.Cards) > 24 || !catalogChoice(d.Theme, "", "violet", "ocean", "forest") || !validText(d.NoticeTitle, 200) || !catalogChoice(d.NoticeType, "", "info", "success", "warning", "error") {
		failure(c, 400, "invalid_page")
		return
	}
	ctx := c.Request.Context()
	seenCardIDs := map[string]bool{}
	for i := range d.Cards {
		card := &d.Cards[i]
		if _, err := s.Store.Ent.SubProfile.Get(ctx, card.ProfileID); err != nil || !slices.Contains(contracts.SubscriptionFormats, card.Target) || !validText(card.Title, 100) {
			failure(c, 400, "invalid_page_card")
			return
		}
		card.ID = strings.TrimSpace(card.ID)
		if card.ID != "" {
			if !cardIDPattern.MatchString(card.ID) || seenCardIDs[card.ID] {
				failure(c, 400, "invalid_page_card")
				return
			}
		} else {
			for {
				id := randomHex(6)
				if !seenCardIDs[id] {
					card.ID = id
					break
				}
			}
		}
		seenCardIDs[card.ID] = true
	}
	var old *ent.Resource
	var prev publicPageData
	isCreate := c.Param("id") == ""
	if isCreate {
		if !slugPattern.MatchString(req.Slug) {
			failure(c, 400, "invalid_slug")
			return
		}
		if req.Data.StatusBoard != nil {
			d.StatusBoard = *req.Data.StatusBoard
		}
		d.StatusBoard.TokenSealed = ""
	} else {
		var ok bool
		old, ok = s.pageByID(c)
		if !ok {
			return
		}
		if err := decodeStrict(old.Data, &prev); err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		d.Guestbook = prev.Guestbook
		if req.Data.StatusBoard == nil {
			d.StatusBoard = prev.StatusBoard
		} else {
			d.StatusBoard = *req.Data.StatusBoard
			d.StatusBoard.TokenSealed = prev.StatusBoard.TokenSealed
		}
	}
	if !s.validateStatusBoard(c, ctx, &d.StatusBoard) {
		return
	}
	var mintedToken string
	if d.StatusBoard.RequireToken && d.StatusBoard.TokenSealed == "" {
		plain := randomToken(32)
		sealed, encErr := s.Crypto.Encrypt(plain)
		if encErr != nil {
			failInternal(c, 500, "save_failed", encErr)
			return
		}
		d.StatusBoard.TokenSealed = sealed
		mintedToken = plain
	}
	var saved *ent.Resource
	var err error
	if isCreate {
		saved, err = s.Store.Ent.Resource.Create().SetKind(kindPage).SetKey(req.Slug).SetData(toMap(d)).Save(ctx)
		if err != nil {
			failure(c, 409, "slug_taken")
			return
		}
	} else {
		if saved, err = old.Update().SetData(toMap(d)).Save(ctx); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	s.audit(c, "page.save", "page:"+saved.Key, "ok")
	_, observeErr := s.enqueueObservation(ctx, observationInput{Point: "content.spam", Resource: "page:" + itoa(saved.ID), Text: d.Title + "\n" + d.Description + "\n" + d.Notice, Origin: "center.savePage"})
	s.tasks.note("observation-producer", observeErr)
	view := pageView(saved)
	if mintedToken != "" {
		view["status_token"] = mintedToken
	}
	c.JSON(200, view)
}

func (s *Server) validateStatusBoard(c *gin.Context, ctx context.Context, sb *statusBoardConfig) bool {
	sb.Title = strings.TrimSpace(sb.Title)
	if !validText(sb.Title, 200) || len(sb.Gates) > 100 {
		failure(c, 400, "invalid_status_board")
		return false
	}
	gates := make([]statusBoardGate, 0, len(sb.Gates))
	seen := make(map[int]struct{}, len(sb.Gates))
	for _, sg := range sb.Gates {
		sg.PublicLabel = strings.TrimSpace(sg.PublicLabel)
		sg.Region = strings.TrimSpace(sg.Region)
		if sg.GateID < 1 {
			failure(c, 400, "invalid_status_board")
			return false
		}
		if _, dup := seen[sg.GateID]; dup {
			failure(c, 400, "invalid_status_board")
			return false
		}
		seen[sg.GateID] = struct{}{}
		if !validText(sg.PublicLabel, 240) || utf8.RuneCountInString(sg.PublicLabel) > 60 || !validText(sg.Region, 240) || utf8.RuneCountInString(sg.Region) > 60 {
			failure(c, 400, "invalid_status_board")
			return false
		}
		if sb.Enabled {
			if sg.PublicLabel == "" {
				failure(c, 400, "invalid_status_board")
				return false
			}
			g, err := s.Store.Ent.Gate.Get(ctx, sg.GateID)
			if ent.IsNotFound(err) {
				failure(c, 400, "invalid_status_board")
				return false
			}
			if err != nil {
				failInternal(c, 503, "query_failed", err)
				return false
			}
			if g.Status != gate.StatusActive {
				failure(c, 400, "invalid_status_board")
				return false
			}
		}
		gates = append(gates, sg)
	}
	sb.Gates = gates
	return true
}

func (s *Server) rotateStatusToken(c *gin.Context) {
	r, ok := s.pageByID(c)
	if !ok {
		return
	}
	plain := randomToken(32)
	sealed, err := s.Crypto.Encrypt(plain)
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	err = s.updateResource(c.Request.Context(), kindPage, r.Key, func(cur map[string]any) (map[string]any, error) {
		var d publicPageData
		if cur == nil || decodeStrict(cur, &d) != nil {
			return nil, errors.New("page_unreadable")
		}
		d.StatusBoard.TokenSealed = sealed
		return toMap(d), nil
	})
	if err != nil {
		failInternal(c, 503, "save_failed", err)
		return
	}
	s.audit(c, "page.status_token.rotate", "page:"+r.Key, "ok")
	c.JSON(200, gin.H{"token": plain})
}

// deletePage 删除页面并一并删除它的留言。
func (s *Server) deletePage(c *gin.Context) {
	r, ok := s.pageByID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := s.Store.Ent.Resource.Delete().Where(resource.KindEQ(kindGuestbook), resource.OwnerIDEQ(r.ID)).Exec(ctx); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	if err := s.Store.Ent.Resource.DeleteOne(r).Exec(ctx); err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	s.audit(c, "page.delete", "page:"+r.Key, "ok")
	c.Status(204)
}

// publishedPage 取启用的页面；页面不存在、停用或数据损坏都按 404 处理（不区分，避免探测）。
func (s *Server) publishedPage(c *gin.Context) (*ent.Resource, publicPageData, bool) {
	var d publicPageData
	slug := c.Param("slug")
	if !slugPattern.MatchString(slug) {
		failure(c, 404, "page_not_found")
		return nil, d, false
	}
	r, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kindPage), resource.KeyEQ(slug)).Only(c.Request.Context())
	if err != nil || decodeStrict(r.Data, &d) != nil || !d.Enabled {
		failure(c, 404, "page_not_found")
		return nil, d, false
	}
	return r, d, true
}

// sharedProfile 返回仍在分享期内的订阅组（卡片只对这种订阅组生效）。
func (s *Server) sharedProfile(c *gin.Context, id int) (*ent.SubProfile, bool) {
	p, err := s.Store.Ent.SubProfile.Get(c.Request.Context(), id)
	if err != nil || !p.Enabled || p.ShareToken == "" || p.ShareExpiresAt == nil || time.Now().After(*p.ShareExpiresAt) {
		return nil, false
	}
	return p, true
}

func (s *Server) publicPage(c *gin.Context) {
	if !s.rate(c, "page", 240) {
		return
	}
	_, d, ok := s.publishedPage(c)
	if !ok {
		return
	}
	cards := []gin.H{}
	for _, card := range d.Cards {
		if card.ID == "" {
			continue
		}
		p, ok := s.sharedProfile(c, card.ProfileID)
		if !ok {
			continue
		}
		title := card.Title
		if title == "" {
			title = p.Name
		}
		cards = append(cards, gin.H{"id": card.ID, "title": title, "target": card.Target, "expires_at": p.ShareExpiresAt.Unix(), "path": "/api/v1/pages/" + c.Param("slug") + "/cards/" + card.ID})
	}
	// 公告版本只随可见内容变化：关闭偏好在内容更新后失效。
	rev := digest(d.Notice + "\x00" + d.NoticeTitle + "\x00" + d.NoticeType)
	out := gin.H{"title": d.Title, "description": d.Description, "notice": d.Notice, "notice_title": d.NoticeTitle, "notice_type": d.NoticeType,
		"notice_dismissible": d.NoticeClose, "notice_revision": rev, "show_login": d.ShowLogin, "theme": d.Theme, "show_share": d.ShowShare, "subscriptions": cards, "cards": []gin.H{}}
	if d.Guestbook.Enabled {
		out["guestbook"] = gin.H{"enabled": true, "allow_anonymous": d.Guestbook.AllowAnonymous}
	}
	if d.StatusBoard.Enabled {
		title := statusBoardTitle(d)
		out["status_board"] = contracts.PublicStatusBoardConfig{
			Enabled:      true,
			RequireToken: d.StatusBoard.RequireToken,
			Title:        &title,
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, out)
}

func statusBoardTitle(d publicPageData) string {
	if t := strings.TrimSpace(d.StatusBoard.Title); t != "" {
		return t
	}
	if t := strings.TrimSpace(d.Title); t != "" {
		return t
	}
	return "节点状态"
}

func (s *Server) validStatusToken(provided, sealed string) bool {
	if provided == "" || sealed == "" {
		return false
	}
	want, err := s.Crypto.Decrypt(sealed)
	if err != nil || want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(want)) == 1
}

// publicStatus 返回公开页的状态看板快照；页面/模块关闭或令牌无效统一返回 404，防止探测。
func (s *Server) publicStatus(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Vary", "X-Weir-Status-Token")
	if !s.rate(c, "page-status", 120) {
		return
	}
	_, d, ok := s.publishedPage(c)
	if !ok {
		return
	}
	if !d.StatusBoard.Enabled {
		failure(c, 404, "page_not_found")
		return
	}
	if d.StatusBoard.RequireToken && !s.validStatusToken(c.GetHeader("X-Weir-Status-Token"), d.StatusBoard.TokenSealed) {
		failure(c, 404, "page_not_found")
		return
	}
	ctx := c.Request.Context()
	now := time.Now().UTC()
	gateIDs := make([]int, 0, len(d.StatusBoard.Gates))
	for _, sg := range d.StatusBoard.Gates {
		if sg.GateID > 0 && strings.TrimSpace(sg.PublicLabel) != "" {
			gateIDs = append(gateIDs, sg.GateID)
		}
	}
	gateByID := map[int]*ent.Gate{}
	if len(gateIDs) > 0 {
		rows, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(gateIDs...)).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, g := range rows {
			gateByID[g.ID] = g
		}
	}
	var uptimeByGate map[int][]*float64
	if d.StatusBoard.ShowUptime24h && len(gateIDs) > 0 {
		var err error
		uptimeByGate, err = s.publicGateUptime24h(ctx, gateIDs, now)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
	}
	outGates := make([]contracts.PublicStatusGate, 0, len(d.StatusBoard.Gates))
	for _, sg := range d.StatusBoard.Gates {
		label := strings.TrimSpace(sg.PublicLabel)
		if label == "" {
			continue
		}
		g, exists := gateByID[sg.GateID]
		if !exists || g.Status != gate.StatusActive {
			continue
		}
		online := gateOnline(g)
		item := contracts.PublicStatusGate{
			PublicLabel: label,
			Region:      strings.TrimSpace(sg.Region),
			Online:      online,
			Uptime24h:   []*float64{},
		}
		if online && (d.StatusBoard.ShowCPU || d.StatusBoard.ShowMem) {
			var host contracts.HostSample
			if data, err := json.Marshal(g.Host); err == nil {
				_ = json.Unmarshal(data, &host)
			}
			if snap := snapshotHost(&host, now); snap != nil {
				if d.StatusBoard.ShowCPU && snap.CPUPercent != nil {
					v := *snap.CPUPercent
					item.CpuPercent = &v
				}
				if d.StatusBoard.ShowMem && snap.MemUsed != nil && snap.MemTotal != nil && *snap.MemTotal > 0 && *snap.MemUsed <= *snap.MemTotal {
					v := math.Round(float64(*snap.MemUsed)/float64(*snap.MemTotal)*1000) / 10
					item.MemPercent = &v
				}
			}
		}
		if d.StatusBoard.ShowTraffic {
			settings, usage, err := readGateTraffic(ctx, s.Store.Ent, g.ID)
			if err != nil {
				failInternal(c, 503, "query_failed", err)
				return
			}
			start, _ := networkPeriod(now, settings.ResetDay)
			if usage.Start.Equal(start) && !usage.ObservedAt.IsZero() {
				st := "partial"
				if now.Sub(usage.ObservedAt) > 90*time.Second {
					st = "stale"
				}
				item.TrafficState = &st
				if settings.Quota > 0 {
					used := billedNetworkBytes(settings, usage)
					pct := math.Round(float64(used)/float64(settings.Quota)*1000) / 10
					item.TrafficPercent = &pct
				}
			} else {
				st := "unknown"
				item.TrafficState = &st
			}
		}
		if d.StatusBoard.ShowUptime24h {
			if slots, ok := uptimeByGate[g.ID]; ok {
				item.Uptime24h = slots
			} else {
				item.Uptime24h = make([]*float64, 24)
			}
		}
		outGates = append(outGates, item)
	}
	c.JSON(200, contracts.PublicStatusResponse{
		Title:      statusBoardTitle(d),
		ObservedAt: now.UTC().Truncate(time.Minute).Format(time.RFC3339),
		Gates:      outGates,
	})
}

func (s *Server) publicGateUptime24h(ctx context.Context, gateIDs []int, now time.Time) (map[int][]*float64, error) {
	end := minuteOf(now).Add(time.Minute)
	start := end.Add(-24 * time.Hour)
	rows, err := s.Store.Ent.Sample.Query().
		Where(sample.ScopeEQ(sample.ScopeGate), sample.SubjectIDIn(gateIDs...), sample.AtGTE(start), sample.AtLT(end)).
		Select(sample.FieldSubjectID, sample.FieldAt).
		All(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[int][]int, len(gateIDs))
	for _, r := range rows {
		bucket := int(r.At.Sub(start) / time.Hour)
		if bucket < 0 || bucket >= 24 {
			continue
		}
		arr := counts[r.SubjectID]
		if arr == nil {
			arr = make([]int, 24)
			counts[r.SubjectID] = arr
		}
		arr[bucket]++
	}
	out := make(map[int][]*float64, len(gateIDs))
	for _, gid := range gateIDs {
		slots := make([]*float64, 24)
		if arr := counts[gid]; arr != nil {
			for i, cnt := range arr {
				if cnt <= 0 {
					continue
				}
				if cnt > 60 {
					cnt = 60
				}
				v := math.Round(float64(cnt)/60.0*10000) / 10000
				slots[i] = &v
			}
		}
		out[gid] = slots
	}
	return out, nil
}

// pageCard 下载页面上的订阅卡片：每次都重新核对页面启用、卡片存在与订阅组仍在分享期内。
func (s *Server) pageCard(c *gin.Context) {
	if !s.rate(c, "page-card", 120) {
		return
	}
	_, d, ok := s.publishedPage(c)
	if !ok {
		return
	}
	cardID := strings.TrimSpace(c.Param("id"))
	if !cardIDPattern.MatchString(cardID) {
		failure(c, 404, "subscription_not_found")
		return
	}
	var matched *pageCard
	for i := range d.Cards {
		if d.Cards[i].ID == cardID {
			matched = &d.Cards[i]
			break
		}
	}
	if matched == nil {
		failure(c, 404, "subscription_not_found")
		return
	}
	p, ok := s.sharedProfile(c, matched.ProfileID)
	if !ok {
		failure(c, 404, "subscription_not_found")
		return
	}
	s.writeGroup(c, p, matched.Target, false)
}

// ---- 留言板 ----

type guestbookMessage struct {
	Nickname  string     `json:"nickname"`
	Content   string     `json:"content"`
	Type      string     `json:"type"`
	Status    string     `json:"status"` // pending / approved / replied
	Reply     string     `json:"reply"`
	ReplyAt   *time.Time `json:"reply_at"`
	CreatedAt time.Time  `json:"created_at"`
	UserID    int        `json:"user_id,omitempty"`
	Hidden    bool       `json:"hidden,omitempty"`
}

func (m guestbookMessage) visible() bool {
	return !m.Hidden && (m.Status == "approved" || m.Status == "replied")
}

func messageRevision(r *ent.Resource) string { return digest(string(mustJSONBytes(r.Data))) }

func mustJSONBytes(v any) []byte { b, _ := json.Marshal(v); return b }

// listMessages 分页列出留言；visibleOnly 时只含已审核 / 已回复的。
func (s *Server) listMessages(c *gin.Context, pageID int, visibleOnly bool, status, search string, config *contracts.PublicGuestbookConfig) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 || page > 10000 {
		page = 1
	}
	const size = 20
	q := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kindGuestbook), resource.OwnerIDEQ(pageID))
	if visibleOnly {
		q.Where(func(sel *entsql.Selector) {
			sel.Where(entsql.Or(sqljson.ValueEQ(resource.FieldData, "approved", sqljson.Path("status")), sqljson.ValueEQ(resource.FieldData, "replied", sqljson.Path("status"))))
			sel.Where(entsql.Or(entsql.Not(sqljson.HasKey(resource.FieldData, sqljson.Path("hidden"))), sqljson.ValueEQ(resource.FieldData, false, sqljson.Path("hidden"))))
		})
	}
	if status != "" {
		q.Where(func(sel *entsql.Selector) {
			sel.Where(sqljson.ValueEQ(resource.FieldData, status, sqljson.Path("status")))
		})
	}
	if search != "" {
		q.Where(func(sel *entsql.Selector) {
			sel.Where(entsql.Or(sqljson.StringContains(resource.FieldData, search, sqljson.Path("content")), sqljson.StringContains(resource.FieldData, search, sqljson.Path("nickname"))))
		})
	}
	total, err := q.Clone().Count(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "guestbook_unavailable", err)
		return
	}
	rows, err := q.Order(ent.Desc(resource.FieldID)).Offset((page - 1) * size).Limit(size).All(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "guestbook_unavailable", err)
		return
	}
	adminItems := []contracts.AdminGuestbookMessage{}
	publicItems := []contracts.GuestbookMessage{}
	for _, r := range rows {
		var m guestbookMessage
		if decodeStrict(r.Data, &m) != nil {
			continue
		}
		if visibleOnly && !m.visible() {
			continue
		}
		var replyAt *string
		if m.ReplyAt != nil {
			v := m.ReplyAt.Format(time.RFC3339Nano)
			replyAt = &v
		}
		createdAt := m.CreatedAt.Format(time.RFC3339Nano)
		if visibleOnly {
			publicItems = append(publicItems, contracts.GuestbookMessage{Id: r.ID, Nickname: m.Nickname, Content: m.Content, Type: m.Type, Status: m.Status, Reply: m.Reply, ReplyAt: replyAt, CreatedAt: createdAt})
		} else {
			adminItems = append(adminItems, contracts.AdminGuestbookMessage{Id: r.ID, Nickname: m.Nickname, Content: m.Content, Type: m.Type, Status: m.Status, Reply: m.Reply, ReplyAt: replyAt, CreatedAt: createdAt, Revision: messageRevision(r), Visible: m.visible()})
		}
	}
	if visibleOnly {
		if config == nil {
			failInternal(c, 503, "guestbook_unavailable", errors.New("missing public guestbook configuration"))
			return
		}
		c.JSON(200, contracts.PublicGuestbookListing{Items: publicItems, Page: page, PageSize: size, Total: total, Config: *config})
		return
	}
	c.JSON(200, contracts.AdminGuestbookListing{Items: adminItems, Page: page, PageSize: size, Total: total})
}

func (s *Server) publicGuestbook(c *gin.Context) {
	if !s.rate(c, "guestbook-read", 240) {
		return
	}
	r, d, ok := s.publishedPage(c)
	if !ok {
		return
	}
	if !d.Guestbook.Enabled {
		failure(c, 404, "guestbook_not_found")
		return
	}
	c.Header("Cache-Control", "no-store")
	s.listMessages(c, r.ID, true, "", "", &contracts.PublicGuestbookConfig{Enabled: true, AllowAnonymous: d.Guestbook.AllowAnonymous})
}

var guestbookTypes = []string{"general", "feature", "bug"}

// submitGuestbook 投稿：纯文本、有长度上限、按 IP 限速；需审核时先隐藏；不允许匿名时须登录。
func (s *Server) submitGuestbook(c *gin.Context) {
	if !s.rate(c, "guestbook-post", 5) {
		return
	}
	r, d, ok := s.publishedPage(c)
	if !ok {
		return
	}
	if !d.Guestbook.Enabled {
		failure(c, 404, "guestbook_not_found")
		return
	}
	var req struct {
		Nickname string `json:"nickname"`
		Content  string `json:"content"`
		Type     string `json:"type"`
	}
	if !bind(c, &req) {
		return
	}
	u, _, ok, sessErr := s.sessionAccount(c)
	if sessErr != nil {
		failInternal(c, 503, "session_unavailable", sessErr)
		return
	}
	if (!ok || u == nil) && !d.Guestbook.AllowAnonymous {
		failure(c, 401, "login_required")
		return
	}
	req.Nickname, req.Content = strings.TrimSpace(req.Nickname), strings.TrimSpace(req.Content)
	if !validText(req.Nickname, 60) || req.Nickname == "" || !validText(req.Content, 2000) || req.Content == "" || !catalogChoice(req.Type, guestbookTypes...) {
		failure(c, 400, "invalid_guestbook")
		return
	}
	ctx := c.Request.Context()
	if n, _ := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kindGuestbook), resource.OwnerIDEQ(r.ID)).Count(ctx); n >= 5000 {
		failure(c, 409, "guestbook_full")
		return
	}
	m := guestbookMessage{Nickname: req.Nickname, Content: req.Content, Type: req.Type, Status: "approved", CreatedAt: time.Now()}
	if d.Guestbook.RequireAudit {
		m.Status = "pending"
		m.Hidden = true
	}
	if u != nil {
		m.UserID = u.ID
	}
	saved, err := s.Store.Ent.Resource.Create().SetKind(kindGuestbook).SetKey(randomToken(12)).SetOwnerID(r.ID).SetData(toMap(m)).Save(ctx)
	if err != nil {
		failInternal(c, 503, "guestbook_save_failed", err)
		return
	}
	_, observeErr := s.enqueueObservation(ctx, observationInput{Point: "content.spam", Resource: "guestbook:" + itoa(saved.ID), Text: m.Content, Origin: "center.submitGuestbook"})
	s.tasks.note("observation-producer", observeErr)
	c.JSON(201, gin.H{"pending": m.Status == "pending"})
}

func (s *Server) getGuestbookConfig(c *gin.Context) {
	r, ok := s.pageByID(c)
	if !ok {
		return
	}
	var d publicPageData
	if err := decodeStrict(r.Data, &d); err != nil {
		failInternal(c, 503, "guestbook_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"config": d.Guestbook, "revision": digest(string(mustJSONBytes(d.Guestbook)))})
}

// putGuestbookConfig 修改留言板设置需携带版本号。
func (s *Server) putGuestbookConfig(c *gin.Context) {
	r, ok := s.pageByID(c)
	if !ok {
		return
	}
	var req struct {
		Config   guestbookConfig `json:"config"`
		Revision string          `json:"revision"`
		Confirm  bool            `json:"confirm"`
	}
	if !bind(c, &req) {
		return
	}
	err := s.updateResource(c.Request.Context(), kindPage, r.Key, func(cur map[string]any) (map[string]any, error) {
		var d publicPageData
		if cur == nil || decodeStrict(cur, &d) != nil {
			return nil, errors.New("page_unreadable")
		}
		if digest(string(mustJSONBytes(d.Guestbook))) != req.Revision {
			return nil, errResourceConflict
		}
		d.Guestbook = req.Config
		return toMap(d), nil
	})
	if errors.Is(err, errResourceConflict) {
		failure(c, 409, "guestbook_changed")
		return
	}
	if err != nil {
		failInternal(c, 503, "guestbook_save_failed", err)
		return
	}
	s.audit(c, "guestbook.config", "page:"+r.Key, "ok")
	c.JSON(200, gin.H{"config": req.Config, "revision": digest(string(mustJSONBytes(req.Config)))})
}

func (s *Server) adminGuestbook(c *gin.Context) {
	r, ok := s.pageByID(c)
	if !ok {
		return
	}
	status := c.Query("status")
	if status == "all" {
		status = ""
	}
	s.listMessages(c, r.ID, false, status, strings.TrimSpace(c.Query("search")), nil)
}

// moderateGuestbook 审核 / 回复 / 删除；携带留言版本号，留言被其他操作修改时拒绝。
func (s *Server) moderateGuestbook(c *gin.Context) {
	page, ok := s.pageByID(c)
	if !ok {
		return
	}
	var req contracts.GuestbookModeration
	if !bind(c, &req) {
		return
	}
	if req.Id < 1 || req.Revision == "" || !req.Action.Valid() || !req.Status.Valid() {
		failure(c, 400, "invalid_guestbook")
		return
	}
	ctx := c.Request.Context()
	err := s.Store.Lock.Do(ctx, "guestbook:"+itoa(page.ID), func(ctx context.Context) error {
		r, err := s.Store.Ent.Resource.Query().Where(resource.IDEQ(req.Id), resource.KindEQ(kindGuestbook), resource.OwnerIDEQ(page.ID)).Only(ctx)
		if err != nil {
			return errNotFound
		}
		if messageRevision(r) != req.Revision {
			return errResourceConflict
		}
		var m guestbookMessage
		if decodeStrict(r.Data, &m) != nil {
			return errors.New("unreadable")
		}
		switch req.Action {
		case "delete":
			return s.Store.Ent.Resource.DeleteOne(r).Exec(ctx)
		case "publish":
			m.Hidden = false
			if m.Status == "pending" {
				m.Status = "approved"
			}
		case "hide":
			m.Hidden = true
		case "status":
			if !catalogChoice(string(req.Status), "pending", "approved") {
				return errBadRequest
			}
			// Changing audit state must not publish content that was hidden.
			m.Hidden = !m.visible() || req.Status == "pending"
			m.Status = string(req.Status)
		case "reply":
			reply := strings.TrimSpace(req.Reply)
			if reply == "" || !validText(reply, 2000) {
				return errBadRequest
			}
			now := time.Now()
			m.Reply, m.ReplyAt, m.Status, m.Hidden = reply, &now, "replied", false
		default:
			return errBadRequest
		}
		return r.Update().SetData(toMap(m)).Exec(ctx)
	})
	switch {
	case errors.Is(err, errResourceConflict):
		failure(c, 409, "guestbook_changed")
	case errors.Is(err, errNotFound):
		failure(c, 404, "guestbook_not_found")
	case errors.Is(err, errBadRequest):
		failure(c, 400, "invalid_guestbook")
	case err != nil:
		failInternal(c, 503, "guestbook_save_failed", err)
	default:
		s.audit(c, "guestbook."+string(req.Action), "page:"+page.Key, "ok")
		c.JSON(200, gin.H{"ok": true})
	}
}

var (
	errNotFound   = errors.New("not_found")
	errBadRequest = errors.New("bad_request")
)

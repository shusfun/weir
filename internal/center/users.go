package center

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"log/slog"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/objecthealthhourly"
	"github.com/shusfun/weir/internal/store/ent/passkey"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/recoverycode"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/subpull"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/publicnet"
)

const (
	maxLinks  = 10
	maxChains = 10
)

func (s *Server) userRoutes(auth, admin *gin.RouterGroup) {
	s.catalogRoutes(auth, admin)
	s.usageRoutes(auth, admin)
	s.credSyncRoutes(auth, admin)
	s.authNodeRoutes(admin)
	admin.GET("/users", s.listUsers)
	admin.GET("/links", s.listAllAdminLinks)
	admin.POST("/users", s.createUser)
	admin.POST("/users/bulk-renew", s.bulkRenewUsers)
	admin.POST("/users/bulk-disable", s.bulkDisableUsers)
	admin.GET("/users/:uid", s.getUser)
	admin.PATCH("/users/:uid", s.updateUser)
	admin.DELETE("/users/:uid", s.deleteUser)
	admin.POST("/users/:uid/reset-usage", s.resetUsageHandler)
	// 链接与自建链式代理：管理员按用户操作，普通用户只能操作自己的。
	for _, g := range []struct {
		r     *gin.RouterGroup
		base  string
		admin bool
	}{{admin, "/users/:uid", true}, {auth, "/me", false}} {
		admin := g.admin
		g.r.GET(g.base+"/nodes", func(c *gin.Context) { s.subjectNodes(c, admin) })
		g.r.GET(g.base+"/links", func(c *gin.Context) { s.listLinks(c, admin) })
		g.r.POST(g.base+"/links", func(c *gin.Context) { s.createLink(c, admin) })
		g.r.PATCH(g.base+"/links/:lid", func(c *gin.Context) { s.updateLink(c, admin) })
		g.r.DELETE(g.base+"/links/:lid", func(c *gin.Context) { s.deleteLink(c, admin) })
		g.r.POST(g.base+"/links/:lid/rotate", func(c *gin.Context) { s.rotateLink(c, admin) })
		g.r.GET(g.base+"/chains", func(c *gin.Context) { s.listChains(c, admin) })
		g.r.POST(g.base+"/chains", s.asJob("新建链式代理", "已取消，链式代理没有建出来", func(c *gin.Context) { s.createChain(c, admin) }))
		g.r.PATCH(g.base+"/chains/:cid", s.asJob("修改链式代理", "已取消，链式代理保持原样", func(c *gin.Context) { s.updateChain(c, admin) }))
		g.r.DELETE(g.base+"/chains/:cid", func(c *gin.Context) { s.deleteChain(c, admin) })
	}
	auth.GET("/me/chain-sources", func(c *gin.Context) { s.chainSources(c, false) })
	admin.GET("/users/:uid/chain-sources", func(c *gin.Context) { s.chainSources(c, true) })
	admin.GET("/chain-sources", func(c *gin.Context) { s.chainSources(c, true) })
	auth.GET("/me/subscription", s.mySubscription)
}

func linkToken() string { return randomToken(24) }

// subject 返回本次操作的目标用户：管理员接口取路径中的用户，否则为当前登录用户。
func (s *Server) subject(c *gin.Context, admin bool) (*ent.User, bool) {
	if !admin {
		return c.MustGet("account").(*ent.User), true
	}
	id, err := strconv.Atoi(c.Param("uid"))
	if err != nil {
		failure(c, 400, "invalid_id")
		return nil, false
	}
	u, err := s.Store.Ent.User.Get(c.Request.Context(), id)
	if err != nil {
		failure(c, 404, "user_not_found")
		return nil, false
	}
	return u, true
}

type userListSummary struct {
	links, chains int
	names         []string
}

func (s *Server) adminUserView(ctx context.Context, u *ent.User, summaries ...userListSummary) gin.H {
	v := userView(u)
	v["node_ids"], v["usage_reset_at"], v["updated_at"] = u.NodeIds, u.UsageResetAt, u.UpdatedAt
	summary := userListSummary{names: []string{}}
	if len(summaries) > 0 {
		summary = summaries[0]
	} else {
		links, _ := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Select(link.FieldName).Order(ent.Asc(link.FieldID)).All(ctx)
		summary.links = len(links)
		for _, l := range links[:min(2, len(links))] {
			summary.names = append(summary.names, l.Name)
		}
		summary.chains, _ = s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID), chain.HasExitWith(entexit.PolicyTypeEQ(""))).Count(ctx)
	}
	v["links"], v["link_names"], v["chains"] = summary.links, summary.names, summary.chains
	v["code_issuer_plan_ids"], v["code_issuer_daily_limit"] = u.CodeIssuerPlanIds, u.CodeIssuerDailyLimit
	return v
}

func (s *Server) listUsers(c *gin.Context) {
	ctx := c.Request.Context()
	items, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	links, err := s.Store.Ent.Link.Query().Select(link.FieldUserID, link.FieldName).Order(ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	var counts []struct {
		UserID int `json:"user_id"`
		Count  int `json:"count"`
	}
	err = s.Store.Ent.Chain.Query().Where(chain.HasExitWith(entexit.PolicyTypeEQ(""))).
		GroupBy(chain.FieldUserID).Aggregate(ent.Count()).Scan(ctx, &counts)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	summaries := map[int]userListSummary{}
	for _, u := range items {
		summaries[u.ID] = userListSummary{names: []string{}}
	}
	for _, l := range links {
		x := summaries[l.UserID]
		x.links++
		if len(x.names) < 2 {
			x.names = append(x.names, l.Name)
		}
		summaries[l.UserID] = x
	}
	for _, row := range counts {
		x := summaries[row.UserID]
		x.chains = row.Count
		summaries[row.UserID] = x
	}
	ownerID, followers, modes, pErr := computeProxyModes(items)
	if pErr != nil {
		failInternal(c, 503, "query_failed", pErr)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, u := range items {
		row := s.adminUserView(ctx, u, summaries[u.ID])
		row["proxy_mode"] = modes[u.ID]
		if ownerID > 0 && u.ID == ownerID {
			row["followers_count"] = followers
		}
		out = append(out, row)
	}
	c.JSON(200, gin.H{"items": out})
}

// planRequest 是「一个窗口建用户」的套餐字段；更新时缺省字段保持不变。
type planRequest struct {
	Name                 *string         `json:"name"`
	Quota                *int64          `json:"quota"`
	Unlimited            *bool           `json:"unlimited"`
	ExpiresAt            json.RawMessage `json:"expires_at"`
	MonthlyReset         *bool           `json:"monthly_reset"`
	AllNodes             *bool           `json:"all_nodes"`
	NodeIDs              *[]int          `json:"node_ids"`
	AllowChain           *bool           `json:"allow_chain"`
	Enabled              *bool           `json:"enabled"`
	CodeIssuerPlanIDs    []int           `json:"code_issuer_plan_ids"`
	CodeIssuerDailyLimit *int            `json:"code_issuer_daily_limit"`
}

func (s *Server) applyPlan(ctx context.Context, m *ent.UserMutation, p planRequest) error {
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if len(name) > 100 {
			return errors.New("invalid_name")
		}
		m.SetName(name)
	}
	if p.Quota != nil {
		if *p.Quota < 0 {
			return errors.New("invalid_quota")
		}
		m.SetQuota(*p.Quota)
	}
	if p.Unlimited != nil {
		m.SetUnlimited(*p.Unlimited)
	} else if p.Quota != nil {
		// Older clients still express unlimited as an explicitly supplied zero.
		m.SetUnlimited(*p.Quota == 0)
	}
	if len(p.ExpiresAt) > 0 {
		if string(p.ExpiresAt) == "null" {
			m.ClearExpiresAt()
		} else {
			var t time.Time
			if err := json.Unmarshal(p.ExpiresAt, &t); err != nil {
				return wrapErrCause("invalid_expires_at", err)
			}
			m.SetExpiresAt(t)
		}
	}
	if p.MonthlyReset != nil {
		m.SetMonthlyReset(*p.MonthlyReset)
	}
	if p.NodeIDs != nil {
		if _, err := s.normalizeClientNodeIDs(ctx, s.Store.Ent, *p.NodeIDs); err != nil {
			return err
		}
	}
	if p.AllowChain != nil {
		m.SetAllowChain(*p.AllowChain)
	}
	if p.CodeIssuerPlanIDs != nil {
		m.SetCodeIssuerPlanIds(dedupe(p.CodeIssuerPlanIDs))
	}
	if p.CodeIssuerDailyLimit != nil {
		if *p.CodeIssuerDailyLimit < 0 || *p.CodeIssuerDailyLimit > 100000 {
			return errors.New("invalid_code_issuer_daily_limit")
		}
		m.SetCodeIssuerDailyLimit(*p.CodeIssuerDailyLimit)
	}
	if p.Enabled != nil {
		m.SetEnabled(*p.Enabled)
	}
	return nil
}

// keepsAllNodes 判断请求有没有缩小节点范围：管理员固定包含全部节点，新节点直接进他的订阅。
// narrowedByDefault：没传 all_nodes 时算不算缩小（建用户时只传 node_ids 表示手动挑选）。
func (p planRequest) keepsAllNodes(narrowedByDefault bool) bool {
	if p.AllNodes == nil {
		return !narrowedByDefault
	}
	return *p.AllNodes
}

// EnsureAdminsAllNodes 把旧数据里没有「全部节点」的管理员改回来并补凭据；每轮维护执行一次，没有要改的就不写。
func (s *Server) EnsureAdminsAllNodes(ctx context.Context) error {
	items, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin), user.AllNodes(false)).All(ctx)
	if err != nil {
		return err
	}
	allTrue := true
	for _, u := range items {
		if _, err = s.ApplyUserGrants(ctx, GrantRequest{UserID: u.ID, AllNodes: &allTrue}, false); err != nil {
			return err
		}
	}
	return nil
}

func dedupe(ids []int) []int {
	seen, out := map[int]bool{}, []int{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// createUser 一次完成：账号、套餐（额度 / 周期 / 每月重置 / 节点）与一条默认链接。
// 未填写密码时生成一个，只在本次响应中返回。
func (s *Server) createUser(c *gin.Context) {
	var req struct {
		planRequest
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !bind(c, &req) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !validEmail(email) {
		failure(c, 400, "invalid_email")
		return
	}
	generated := ""
	if req.Password == "" {
		generated = "Mg" + randomToken(6) + "9"
		req.Password = generated
	} else if !validAccountPassword(req.Password) {
		failure(c, 400, "weak_password")
		return
	}
	if req.Role != "" && req.Role != string(user.RoleUser) {
		failure(c, 400, "invalid_user_role")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), s.passwordHashCostValue())
	if err != nil {
		failInternal(c, 500, "hash_failed", err)
		return
	}
	weak, weakReason := assessAccountPassword(req.Password, email)
	ctx := c.Request.Context()
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		failInternal(c, 500, "create_failed", err)
		return
	}
	defer tx.Rollback()
	storeCopy := *s.Store
	storeCopy.Ent = tx.Client()
	txServer := &Server{Store: &storeCopy}
	create := tx.User.Create().SetEmail(email).SetPasswordHash(string(hash)).SetPasswordWeak(weak).SetPasswordWeakReason(weakReason).SetRole(user.RoleUser)
	if err = txServer.applyPlan(ctx, create.Mutation(), req.planRequest); err != nil {
		failure(c, 400, err.Error())
		return
	}
	u, err := create.Save(ctx)
	if err != nil {
		failure(c, 409, "email_taken")
		return
	}
	if grantReq, hasGrant := planGrantRequest(u.ID, u, req.planRequest, true); hasGrant {
		if _, err = applyUserGrantTx(ctx, tx, u, grantReq); err != nil {
			failure(c, 400, err.Error())
			return
		}
		if u, err = tx.User.Get(ctx, u.ID); err != nil {
			failInternal(c, 500, "create_failed", err)
			return
		}
	}
	if _, err = tx.Link.Create().SetUserID(u.ID).SetName("默认").SetToken(linkToken()).Save(ctx); err != nil {
		failInternal(c, 500, "link_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		failInternal(c, 500, "create_failed", err)
		return
	}
	u.Unwrap()
	if err = s.SyncUser(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "user.create", "user:"+itoa(u.ID), "ok")
	out := s.adminUserView(ctx, u)
	if generated != "" {
		out["password"] = generated
	}
	c.JSON(200, out)
}

// getUser 返回用户全部信息：套餐、链接（含令牌与每个节点的凭据原文）、自建链式代理。
func (s *Server) getUser(c *gin.Context) {
	u, ok := s.subject(c, true)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	out := s.adminUserView(ctx, u)
	links, err := s.linkViews(c, u, true)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	chains, err := s.chainViews(ctx, u, true)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out["link_items"], out["chain_items"] = links, chains
	out["withheld"] = s.withheldNodes(ctx, u, true)
	c.JSON(200, out)
}

// withheldNodes 是因为额度没有发给这个用户的节点：WireGuard 没有按用户的流量统计，Gate 无法执行额度，
// 只给不限额度的用户。写明原因，不悄悄少发。
func (s *Server) withheldNodes(ctx context.Context, u *ent.User, admin bool) []gin.H {
	out := []gin.H{}
	if u.Unlimited {
		return out
	}
	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return out
	}
	ids := make([]int, 0, len(nodes))
	for id, n := range nodes {
		if n.Protocol == "wireguard" {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	reader := s.liveNodeViewReader(ctx)
	for _, id := range ids {
		n := nodes[id]
		name := n.Name
		if !admin {
			g, _ := reader.gate(n.GateID)
			e, _ := reader.exit(n.ExitID)
			name = reader.memberNodeName(n, g, e)
		}
		out = append(out, gin.H{"node_id": id, "name": name, "reason": "WireGuard 没有按用户的流量统计，无法执行额度，只发给不限额度的用户"})
	}
	return out
}

func (s *Server) updateUser(c *gin.Context) {
	u, ok := s.subject(c, true)
	if !ok {
		return
	}
	var req struct {
		planRequest
		Password string `json:"password"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	me := c.GetInt("user_id")
	if u.ID == me && req.Enabled != nil && !*req.Enabled {
		failure(c, 400, "cannot_disable_self")
		return
	}
	if u.Role == user.RoleAdmin && (!req.keepsAllNodes(false) || (req.NodeIDs != nil && (req.AllNodes == nil || !*req.AllNodes))) {
		failure(c, 400, "admin_all_nodes")
		return
	}
	// Validate before opening the transaction; the mutation is rebuilt from the
	// current row inside it, so concurrent renewals cannot use an obsolete expiry.
	if err := s.applyPlan(ctx, u.Update().Mutation(), req.planRequest); err != nil {
		failure(c, 400, err.Error())
		return
	}
	var pw passwordUpdate
	if req.Password != "" {
		if !validAccountPassword(req.Password) {
			failure(c, 400, "weak_password")
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), s.passwordHashCostValue())
		if err != nil {
			failInternal(c, 500, "hash_failed", err)
			return
		}
		weak, weakReason := assessAccountPassword(req.Password, u.Email)
		pw = passwordUpdate{hash: string(hash), weak: weak, reason: weakReason}
	}
	if c.GetBool(dryRunKey) {
		var impactPtr *subImpact
		preview := []string{}
		grantReq, hasGrant := planGrantRequest(u.ID, u, req.planRequest, false)
		if hasGrant {
			change, gErr := s.ApplyUserGrants(ctx, grantReq, true)
			if gErr != nil {
				failInternal(c, 500, "preview_failed", gErr)
				return
			}
			candUser := cloneUserWithGrantChange(u, change)
			curPol, pErr := loadPolicy(u)
			if pErr != nil {
				failInternal(c, 503, "query_failed", pErr)
				return
			}
			siteOrigin, oErr := s.siteOriginChecked(c)
			if oErr != nil {
				failInternal(c, 503, "settings_unavailable", oErr)
				return
			}
			impact, pErr := s.previewSubscriptionImpact(withProtectedSiteOrigin(ctx, siteOrigin), true, []subCandidate{{
				User:   candUser,
				Policy: &curPol,
			}})
			if pErr != nil {
				failPreviewImpact(c, pErr)
				return
			}
			impactPtr = &impact
			preview = append(preview, "节点授权变更将在用户下次更新订阅时生效")
		}
		var otherFields []string
		if req.Name != nil {
			otherFields = append(otherFields, "名称")
		}
		if req.Quota != nil {
			otherFields = append(otherFields, "流量额度")
		}
		if req.Unlimited != nil {
			otherFields = append(otherFields, "不限额度")
		}
		if len(req.ExpiresAt) > 0 {
			otherFields = append(otherFields, "到期时间")
		}
		if req.MonthlyReset != nil {
			otherFields = append(otherFields, "每月重置")
		}
		if req.AllowChain != nil {
			otherFields = append(otherFields, "允许链式代理")
		}
		if req.Enabled != nil {
			otherFields = append(otherFields, "启用状态")
		}
		if req.Password != "" {
			otherFields = append(otherFields, "密码")
		}
		if req.CodeIssuerPlanIDs != nil || req.CodeIssuerDailyLimit != nil {
			otherFields = append(otherFields, "兑换码发码权限")
		}
		if len(otherFields) > 0 {
			preview = append(preview, "同时更新字段："+strings.Join(otherFields, "、")+"（非授权字段不纳入订阅渲染预演）")
		}
		if len(preview) == 0 {
			preview = append(preview, "无变更")
		}
		dryRun(c, dryResult{Preview: preview, Impact: impactPtr})
		return
	}
	u, renewal, err := s.updateUserPlan(ctx, u.ID, req.planRequest, pw)
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	clearErr := s.clearSubOverride(ctx, u.ID, "user.update")
	if (req.Enabled != nil && !*req.Enabled) || req.Password != "" {
		s.dropSessions(ctx, u.ID)
	}
	if req.Password != "" {
		if err := s.Store.KV.Del(ctx, failedLoginAccountKey(u.Email)); err != nil {
			slog.WarnContext(ctx, "clear failed login account counter failed", "user_id", u.ID, "error", err)
		}
	}
	if err = s.SyncUser(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "user.update", "user:"+itoa(u.ID), "ok")
	s.notifyConsoleUser(u.ID, "me", "")
	if clearErr != nil {
		s.failClearSubOverride(c, clearErr)
		return
	}
	out := s.adminUserView(ctx, u)
	out["renewal"] = renewal
	c.JSON(200, out)
}

func (s *Server) dropSessions(ctx context.Context, uid int) {
	keys, _ := s.Store.KV.Keys(ctx, sessionPrefix(uid), 5000)
	for _, k := range keys {
		_ = s.Store.KV.Del(ctx, k)
	}
}

func (s *Server) deleteUser(c *gin.Context) {
	u, ok := s.subject(c, true)
	if !ok {
		return
	}
	if u.ID == c.GetInt("user_id") {
		failure(c, 400, "cannot_delete_self")
		return
	}
	ctx := c.Request.Context()
	var gates []int
	var exitBlocked bool
	var droppedRefs []string
	err := s.Store.Lock.Do(ctx, "cred-sync", func(ctx context.Context) error {
		var err error
		gates, err = s.userGates(ctx, u.ID)
		if err != nil {
			return err
		}
		// Migrate the old KV journal before opening SQLite's single writer.
		pending, e := s.pendingBumps(ctx, u.ID, true)
		if e != nil {
			return e
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()

		ownedExits, err := tx.Exit.Query().Where(entexit.OwnerUserIDEQ(u.ID)).Order(ent.Asc(entexit.FieldID)).All(ctx)
		if err != nil {
			return err
		}
		var exitPlans []*exitDeletion
		for _, ex := range ownedExits {
			plan, perr := exitDeletionPlan(ctx, tx.Client(), ex)
			if perr != nil {
				return perr
			}
			if len(plan.blocked) > 0 {
				exitBlocked = true
				return errors.New("exit_in_use")
			}
			exitPlans = append(exitPlans, plan)
			gates = append(gates, plan.gates()...)
		}
		gates = dedupe(gates)

		storeCopy := *s.Store
		storeCopy.Ent = tx.Client()
		server := &Server{Store: &storeCopy}
		if err = server.savePendingBumps(ctx, u.ID, append(pending, gates...)); err != nil {
			return err
		}

		// 收集将被清理的对象键（含用户、链接、链式代理、自建出口），用于同步清理 object_health_hourly 与客户端分组引用。
		healthPredicates := []func() error{}
		var linkKeys, chainKeys, exitKeys []string
		linkRows, err := tx.Link.Query().Where(link.UserIDEQ(u.ID)).Select(link.FieldID, link.FieldEdgeLinkTag).All(ctx)
		if err != nil {
			return err
		}
		for _, l := range linkRows {
			linkKeys = append(linkKeys, itoa(l.ID))
		}
		userChains, err := tx.Chain.Query().Where(chain.UserIDEQ(u.ID)).IDs(ctx)
		if err != nil {
			return err
		}
		for _, cid := range userChains {
			chainKeys = append(chainKeys, itoa(cid))
			droppedRefs = append(droppedRefs, "chain:"+itoa(cid))
		}
		for _, ex := range ownedExits {
			exitKeys = append(exitKeys, itoa(ex.ID))
		}
		for _, plan := range exitPlans {
			for _, ch := range plan.chains {
				chainKeys = append(chainKeys, itoa(ch.ID))
				droppedRefs = append(droppedRefs, "chain:"+itoa(ch.ID))
			}
			for _, n := range plan.nodes {
				droppedRefs = append(droppedRefs, "node:"+itoa(n.ID))
				for _, ch := range plan.nodeChain[n.ID] {
					chainKeys = append(chainKeys, itoa(ch.ID))
					droppedRefs = append(droppedRefs, "chain:"+itoa(ch.ID))
				}
			}
		}
		healthPredicates = append(healthPredicates, func() error {
			_, e := tx.ObjectHealthHourly.Delete().Where(objecthealthhourly.ObjectTypeEQ("user"), objecthealthhourly.ObjectKeyEQ(itoa(u.ID))).Exec(ctx)
			return e
		})
		if len(linkKeys) > 0 {
			healthPredicates = append(healthPredicates, func() error {
				_, e := tx.ObjectHealthHourly.Delete().Where(objecthealthhourly.ObjectTypeEQ("link"), objecthealthhourly.ObjectKeyIn(linkKeys...)).Exec(ctx)
				return e
			})
		}
		if len(chainKeys) > 0 {
			healthPredicates = append(healthPredicates, func() error {
				_, e := tx.ObjectHealthHourly.Delete().Where(objecthealthhourly.ObjectTypeEQ("chain"), objecthealthhourly.ObjectKeyIn(chainKeys...)).Exec(ctx)
				return e
			})
		}
		if len(exitKeys) > 0 {
			healthPredicates = append(healthPredicates, func() error {
				_, e := tx.ObjectHealthHourly.Delete().Where(objecthealthhourly.ObjectTypeEQ("exit"), objecthealthhourly.ObjectKeyIn(exitKeys...)).Exec(ctx)
				return e
			})
		}

		for _, del := range append([]func() error{
			func() error {
				creds, e := tx.Credential.Query().Where(credential.UserIDEQ(u.ID)).All(ctx)
				if e != nil {
					return e
				}
				var statsKeys, linkTags []string
				for _, cr := range creds {
					if cr.StatsKey != "" {
						statsKeys = append(statsKeys, cr.StatsKey)
					}
				}
				for _, l := range linkRows {
					if l.EdgeLinkTag != nil && *l.EdgeLinkTag != "" {
						linkTags = append(linkTags, *l.EdgeLinkTag)
					}
				}
				if len(statsKeys) > 0 && len(linkTags) > 0 {
					if _, e = tx.ClientGeoMinute.Delete().Where(clientgeominute.Or(
						clientgeominute.StatsKeyIn(statsKeys...),
						clientgeominute.LinkTagIn(linkTags...),
					)).Exec(ctx); e != nil {
						return e
					}
				} else if len(statsKeys) > 0 {
					if _, e = tx.ClientGeoMinute.Delete().Where(clientgeominute.StatsKeyIn(statsKeys...)).Exec(ctx); e != nil {
						return e
					}
				} else if len(linkTags) > 0 {
					if _, e = tx.ClientGeoMinute.Delete().Where(clientgeominute.LinkTagIn(linkTags...)).Exec(ctx); e != nil {
						return e
					}
				}
				return revokeUserCredentials(ctx, tx.Client(), creds, credRevokeUserDeleted)
			},
			func() error {
				for _, plan := range exitPlans {
					if e := plan.apply(ctx, tx); e != nil {
						return e
					}
				}
				return nil
			},
			func() error { _, e := tx.Link.Delete().Where(link.UserIDEQ(u.ID)).Exec(ctx); return e },
			func() error {
				_, e := tx.EdgeBucketUser.Delete().Where(edgebucketuser.UserIDEQ(u.ID)).Exec(ctx)
				return e
			},
			func() error { _, e := tx.Chain.Delete().Where(chain.UserIDEQ(u.ID)).Exec(ctx); return e },
			func() error {
				_, e := tx.Sample.Delete().Where(sample.ScopeEQ(sample.ScopeUser), sample.SubjectIDEQ(u.ID)).Exec(ctx)
				return e
			},
			func() error { _, e := tx.RateSample.Delete().Where(ratesample.UserIDEQ(u.ID)).Exec(ctx); return e },
			func() error { _, e := tx.SubPull.Delete().Where(subpull.UserIDEQ(u.ID)).Exec(ctx); return e },
			func() error { _, e := tx.Budget.Delete().Where(budget.UserIDEQ(u.ID)).Exec(ctx); return e },
			func() error { _, e := tx.Passkey.Delete().Where(passkey.UserIDEQ(u.ID)).Exec(ctx); return e },
			func() error {
				_, e := tx.RecoveryCode.Delete().Where(recoverycode.UserIDEQ(u.ID)).Exec(ctx)
				return e
			},
			func() error { return tx.User.DeleteOneID(u.ID).Exec(ctx) },
		}, healthPredicates...) {
			if err = del(); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if exitBlocked {
		failure(c, 409, "exit_in_use")
		return
	}
	if err != nil {
		failInternal(c, 503, "delete_failed", err)
		return
	}
	// 用户已提交删除：先落审计再做副作用清理与同步，避免同步失败掩盖已删除事实。
	s.audit(c, "user.delete", "user:"+itoa(u.ID), "ok")
	s.dropSessions(ctx, u.ID)
	if _, perr := s.pruneGroupMembers(ctx, droppedRefs...); perr != nil {
		slog.Warn("deleteUser pruneGroupMembers failed", "user_id", u.ID, "err", redact(perr.Error()))
	}
	// 用户链与自建出口的内部凭据随之失效。
	if _, err = s.RequestCredSync(ctx); err == nil {
		err = s.bumpGates(ctx, gates)
	}
	if err != nil {
		slog.Warn("deleteUser post-commit sync pending", "user_id", u.ID, "err", redact(err.Error()))
		c.JSON(200, gin.H{"ok": true, "deleted": true, "warning": "sync_pending"})
		return
	}
	c.Status(204)
}

// ResetUsage 清零本周期用量（各 Gate 的累计额度记录保持，额度按新剩余量重新分配）。
func (s *Server) ResetUsage(ctx context.Context, uid int, at time.Time) error {
	if err := s.Store.Ent.User.UpdateOneID(uid).SetUsed(0).SetUsageResetAt(at).Exec(ctx); err != nil {
		return err
	}
	if _, err := s.Store.Ent.Link.Update().Where(link.UserIDEQ(uid)).SetUsed(0).Save(ctx); err != nil {
		return err
	}
	err := s.Rebalance(ctx, uid)
	if err == nil {
		s.notifyConsoleUser(uid, "me", "")
	}
	return err
}

func (s *Server) resetUsageHandler(c *gin.Context) {
	u, ok := s.subject(c, true)
	if !ok {
		return
	}
	if dryRun(c, dryResult{Preview: []string{fmt.Sprintf("把 %s 的已用流量（现在 %.2f GB）清零，从现在重新计算", firstNonEmpty(u.Name, u.Email), float64(u.Used)/(1<<30))}}) {
		return
	}
	if err := s.ResetUsage(c.Request.Context(), u.ID, time.Now()); err != nil {
		failInternal(c, 500, "reset_failed", err)
		return
	}
	s.audit(c, "user.reset_usage", "user:"+itoa(u.ID), "ok")
	c.Status(204)
}

// nextReset 返回按月重置的下一个时间点（以周期起点的日期为锚，月底自动取当月最后一天）。
func nextReset(anchor time.Time) time.Time {
	y, m, d := anchor.Date()
	first := time.Date(y, m+1, 1, anchor.Hour(), anchor.Minute(), anchor.Second(), 0, anchor.Location())
	last := first.AddDate(0, 1, -1).Day()
	if d > last {
		d = last
	}
	return time.Date(first.Year(), first.Month(), d, anchor.Hour(), anchor.Minute(), anchor.Second(), 0, anchor.Location())
}

// ResetDueUsage 为到期的按月重置用户清零用量；由后台每分钟调用。
func (s *Server) ResetDueUsage(ctx context.Context, now time.Time) error {
	users, err := s.Store.Ent.User.Query().Where(user.MonthlyResetEQ(true)).All(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		at := nextReset(u.UsageResetAt)
		if now.Before(at) {
			continue
		}
		for next := nextReset(at); !now.Before(next); next = nextReset(at) {
			at = next
		}
		if err = s.ResetUsage(ctx, u.ID, at); err != nil {
			return err
		}
	}
	return nil
}

// subjectNodes returns safe choices using the subject user's effective exits.
func (s *Server) subjectNodes(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	out := []gin.H{}
	effective := map[int]*ent.Chain{}
	if u.AllowChain {
		chains, err := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID), chain.EnabledEQ(true), chain.HasExitWith(entexit.PolicyTypeNEQ(""))).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, ch := range chains {
			effective[ch.EntryNodeID] = ch
		}
	}
	for _, n := range sortedNodes(nodes) {
		if !n.Enabled {
			continue
		}
		g, _ := s.Store.Ent.Gate.Get(ctx, n.GateID)
		var item gin.H
		if admin {
			item = s.nodeChoice(ctx, n, g, effective[n.ID])
			if g != nil {
				item["gate_name"] = g.Name
			}
		} else {
			item = s.memberNodeChoice(ctx, n, g, effective[n.ID], u.ID)
		}
		out = append(out, item)
	}
	c.JSON(200, gin.H{"items": out, "allow_chain": u.AllowChain})
}

func sortedNodes(m map[int]*ent.Node) []*ent.Node {
	out := make([]*ent.Node, 0, len(m))
	for _, n := range m {
		out = append(out, n)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].ID < out[j-1].ID; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (s *Server) mySubscription(c *gin.Context) {
	u := c.MustGet("account").(*ent.User)
	links, err := s.linkViews(c, u, false)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	brand, err := s.readBrand(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	meta := brand.forSubscription("")
	for _, link := range links {
		brand.forSubscription(nodeSetting(link, "name")).fields(link)
	}
	meta.headers(c, s.siteOrigin(c)+"/links")
	payload := gin.H{
		"quota":         u.Quota,
		"unlimited":     u.Unlimited,
		"used":          u.Used,
		"expires_at":    u.ExpiresAt,
		"monthly_reset": u.MonthlyReset,
		"next_reset":    resetHint(u),
		"links":         links,
		"withheld":      s.withheldNodes(c.Request.Context(), u, false),
	}
	for k, v := range subscriptionStatusFields(u, u.ExpiresAt, time.Now()) {
		payload[k] = v
	}
	c.JSON(200, meta.fields(payload))
}

func resetHint(u *ent.User) *time.Time {
	if !u.MonthlyReset {
		return nil
	}
	t := nextReset(u.UsageResetAt)
	return &t
}

// ---- 链接 ----

func (s *Server) linkParam(c *gin.Context, u *ent.User) (*ent.Link, bool) {
	id, err := strconv.Atoi(c.Param("lid"))
	if err != nil {
		failure(c, 400, "invalid_id")
		return nil, false
	}
	l, err := s.Store.Ent.Link.Query().Where(link.IDEQ(id), link.UserIDEQ(u.ID)).Only(c.Request.Context())
	if err != nil {
		failure(c, 404, "link_not_found")
		return nil, false
	}
	return l, true
}

func formatLinkView(origin string, u *ent.User, l *ent.Link, now time.Time, nodeCount int, refs []string, entries []Entry, withCreds bool) gin.H {
	if refs == nil {
		refs = []string{}
	}
	v := gin.H{
		"id": l.ID, "name": l.Name, "token": l.Token, "url": origin + "/sub/" + l.Token,
		"all_nodes": l.AllNodes, "node_ids": l.NodeIds, "chain_ids": l.ChainIds, "enabled": l.Enabled,
		"used": l.Used, "last_used_at": l.LastUsedAt, "created_at": l.CreatedAt,
		"starts_at": l.StartsAt, "ends_at": l.EndsAt, "state": windowState(u, l, now),
		"nodes": nodeCount, "catalog_refs": refs,
	}
	// 实际结束时间：链接的结束与用户到期取早的那个（用户到期更早时页面要说明是套餐到期）
	if _, end := linkWindow(u, l); end != nil {
		v["effective_ends_at"] = end
	}
	if withCreds {
		v["entries"] = entries
	}
	return v
}

func (s *Server) linkViews(c *gin.Context, u *ent.User, withCreds bool) ([]gin.H, error) {
	ctx := c.Request.Context()
	links, err := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Order(ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	origin := s.siteOrigin(c)
	now := time.Now()
	out := make([]gin.H, 0, len(links))
	for _, l := range links {
		entries, err := s.linkEntries(ctx, u, l)
		if err != nil {
			return nil, err
		}
		refs, err := s.linkCatalogRefs(ctx, u.ID, l.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, formatLinkView(origin, u, l, now, len(entries), refs, entries, withCreds))
	}
	return out, nil
}

// listAllAdminLinks 一次返回订阅链接页所需的全部用户摘要、链接与节点摘要。
// 默认不下发 entries 凭据原文；传入 ?user=<uid> 时仅查该用户并包含 entries 供凭据折叠区展示。
func (s *Server) listAllAdminLinks(c *gin.Context) {
	ctx := c.Request.Context()
	includeEntries := false
	uq := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID))
	if rawUID := strings.TrimSpace(c.Query("user")); rawUID != "" {
		uid, err := strconv.Atoi(rawUID)
		if err != nil || uid <= 0 {
			failure(c, 400, "invalid_id")
			return
		}
		uq = uq.Where(user.IDEQ(uid))
		includeEntries = true
	}
	users, err := uq.All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if includeEntries && len(users) == 0 {
		failure(c, 404, "user_not_found")
		return
	}
	if len(users) == 0 {
		c.JSON(200, gin.H{"items": []gin.H{}})
		return
	}
	userIDs := make([]int, 0, len(users))
	for _, u := range users {
		userIDs = append(userIDs, u.ID)
	}
	links, err := s.Store.Ent.Link.Query().Where(link.UserIDIn(userIDs...)).Order(ent.Asc(link.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	linksByUser := make(map[int][]*ent.Link, len(users))
	for _, l := range links {
		linksByUser[l.UserID] = append(linksByUser[l.UserID], l)
	}
	chains, err := s.Store.Ent.Chain.Query().Where(
		chain.UserIDIn(userIDs...),
		chain.EnabledEQ(true),
		chain.HasExitWith(entexit.PolicyTypeNEQ("")),
	).WithExit().All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	effectiveByUser := make(map[int]map[int]*ent.Chain, len(users))
	for _, ch := range chains {
		if effectiveByUser[ch.UserID] == nil {
			effectiveByUser[ch.UserID] = map[int]*ent.Chain{}
		}
		effectiveByUser[ch.UserID][ch.EntryNodeID] = ch
	}
	allNodes, err := s.Store.Ent.Node.Query().Where(node.EnabledEQ(true)).Order(ent.Asc(node.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	now := time.Now()
	var snap *nodeViewSnapshot
	if len(allNodes) > 0 {
		snap, err = s.readNodeViewSnapshot(ctx, allNodes)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, ch := range chains {
			if ch.Edges.Exit != nil && snap.exits[ch.ExitID] == nil {
				snap.exits[ch.ExitID] = ch.Edges.Exit
			}
		}
	}
	snapReader := nodeViewReader{server: s, ctx: ctx, now: now, snapshot: snap}
	refRows, err := s.Store.Ent.Resource.Query().Where(
		resource.KindEQ("catalog-link"),
		resource.OwnerIDIn(userIDs...),
	).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	type linkRefKey struct{ uid, lid int }
	refsByLink := make(map[linkRefKey][]string, len(refRows))
	for _, row := range refRows {
		lid, convErr := strconv.Atoi(row.Key)
		if convErr != nil {
			continue
		}
		refs := []string{}
		if b, mErr := json.Marshal(row.Data["refs"]); mErr != nil {
			failInternal(c, 503, "query_failed", mErr)
			return
		} else if uErr := json.Unmarshal(b, &refs); uErr != nil {
			failInternal(c, 503, "query_failed", uErr)
			return
		}
		refsByLink[linkRefKey{row.OwnerID, lid}] = refs
	}
	brand, err := s.readBrand(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	origin := s.siteOrigin(c)
	out := make([]gin.H, 0, len(users))
	for _, u := range users {
		allowedSet := map[int]bool{}
		if !u.AllNodes {
			for _, id := range u.NodeIds {
				allowedSet[id] = true
			}
		}
		effective := effectiveByUser[u.ID]
		nodeItems := []gin.H{}
		for _, n := range allNodes {
			if !u.AllNodes && !allowedSet[n.ID] {
				continue
			}
			if !userCanAccessNode(u, n) {
				continue
			}
			g, gErr := snapReader.gate(n.GateID)
			if gErr != nil || g == nil || g.Role == gate.RoleScout {
				continue
			}
			item := snapReader.nodeChoice(n, g, effective[n.ID])
			item["gate_name"] = g.Name
			nodeItems = append(nodeItems, item)
		}
		uLinks := linksByUser[u.ID]
		linkItems := make([]gin.H, 0, len(uLinks))
		for _, l := range uLinks {
			entries, eErr := s.linkEntries(ctx, u, l)
			if eErr != nil {
				failInternal(c, 503, "query_failed", eErr)
				return
			}
			refs := refsByLink[linkRefKey{u.ID, l.ID}]
			v := formatLinkView(origin, u, l, now, len(entries), refs, entries, includeEntries)
			brand.forSubscription(l.Name).fields(v)
			linkItems = append(linkItems, v)
		}
		status := subscriptionStatusFields(u, u.ExpiresAt, now)
		uSummary := gin.H{
			"id": u.ID, "name": u.Name, "email": u.Email, "enabled": u.Enabled,
			"used": u.Used, "unlimited": u.Unlimited, "quota": u.Quota, "expires_at": u.ExpiresAt,
			"traffic_state": status["traffic_state"], "expiry_status": status["expiry_status"], "days_left": status["days_left"],
		}
		out = append(out, gin.H{"user": uSummary, "links": linkItems, "nodes": nodeItems})
	}
	c.JSON(200, gin.H{"items": out})
}

func (s *Server) listLinks(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	items, err := s.linkViews(c, u, true)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	brand, err := s.readBrand(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	for _, link := range items {
		brand.forSubscription(nodeSetting(link, "name")).fields(link)
	}
	c.JSON(200, gin.H{"items": items})
}

type linkRequest struct {
	CatalogRefs *[]string       `json:"catalog_refs"`
	Name        *string         `json:"name"`
	AllNodes    *bool           `json:"all_nodes"`
	NodeIDs     *[]int          `json:"node_ids"`
	ChainIDs    *[]int          `json:"chain_ids"`
	Enabled     *bool           `json:"enabled"`
	StartsAt    json.RawMessage `json:"starts_at"`
	EndsAt      json.RawMessage `json:"ends_at"`
}

// applyLink 只接受该用户自己可用的节点与自己的链式代理。cur 是修改前的链接（新建时为空），
// 只改开始或结束其中一个时与另一个已保存的值一起校验。
func (s *Server) applyLink(ctx context.Context, u *ent.User, cur *ent.Link, m *ent.LinkMutation, req linkRequest) error {
	start, startSet, err := optionalTime(req.StartsAt)
	if err != nil {
		return err
	}
	end, endSet, err := optionalTime(req.EndsAt)
	if err != nil {
		return err
	}
	if startSet || endSet {
		if cur != nil && !startSet {
			start = cur.StartsAt
		}
		if cur != nil && !endSet {
			end = cur.EndsAt
		}
		if err := checkLinkWindow(u, start, end); err != nil {
			return err
		}
		if start != nil {
			m.SetStartsAt(start.UTC())
		} else {
			m.ClearStartsAt()
		}
		if end != nil {
			m.SetEndsAt(end.UTC())
		} else {
			m.ClearEndsAt()
		}
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if len(name) > 100 {
			return errors.New("invalid_name")
		}
		m.SetName(name)
	}
	if req.AllNodes != nil {
		m.SetAllNodes(*req.AllNodes)
	}
	if req.NodeIDs != nil {
		ids := dedupe(*req.NodeIDs)
		nodes, err := s.userNodeIDs(ctx, u)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if nodes[id] == nil {
				return errors.New("node_not_allowed")
			}
		}
		m.SetNodeIds(ids)
	}
	if req.ChainIDs != nil {
		ids := dedupe(*req.ChainIDs)
		if len(ids) > 0 {
			n, err := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID), chain.IDIn(ids...), chain.HasExitWith(entexit.PolicyTypeEQ(""))).Count(ctx)
			if err != nil || n != len(ids) {
				return errors.New("chain_not_allowed")
			}
		}
		m.SetChainIds(ids)
	}
	if req.Enabled != nil {
		m.SetEnabled(*req.Enabled)
	}
	return nil
}

// createLink 新链接默认包含该用户的全部节点；每个用户最多 10 条，凭据各自独立、共享用户额度。
func (s *Server) createLink(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	var req linkRequest
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	l, err := s.saveLink(ctx, u.ID, 0, req)
	if err != nil {
		linkSaveFailure(c, err)
		return
	}
	if err = s.SyncUser(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "link.create", "link:"+itoa(l.ID), "ok")
	s.notifyConsoleUser(u.ID, "me", "")
	s.respondLink(c, u, l.ID)
}

func (s *Server) respondLink(c *gin.Context, u *ent.User, id int) {
	items, err := s.linkViews(c, u, true)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	for _, v := range items {
		if v["id"] == id {
			c.JSON(200, v)
			return
		}
	}
	failure(c, 404, "link_not_found")
}

func (s *Server) updateLink(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	l, ok := s.linkParam(c, u)
	if !ok {
		return
	}
	var req linkRequest
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	upd := l.Update()
	if err := s.applyLink(ctx, u, l, upd.Mutation(), req); err != nil {
		failure(c, 400, err.Error())
		return
	}
	if dryRun(c, dryResult{Preview: []string{"订阅地址不变；客户端下次更新订阅时拿到新内容"}}) {
		return
	}
	if _, err := s.saveLink(ctx, u.ID, l.ID, req); err != nil {
		linkSaveFailure(c, err)
		return
	}
	if err := s.SyncUser(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "link.update", "link:"+itoa(l.ID), "ok")
	s.notifyConsoleUser(u.ID, "me", "")
	s.respondLink(c, u, l.ID)
}

func (s *Server) deleteLink(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	l, ok := s.linkParam(c, u)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if dryRun(c, dryResult{Preview: []string{"删除 " + firstNonEmpty(u.Name, u.Email) + " 的订阅链接「" + firstNonEmpty(l.Name, "订阅") + "」：这个订阅地址与它在各节点上的凭据随即失效"}}) {
		return
	}
	err := s.withUserWriteLock(ctx, u.ID, func(lockCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(lockCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		creds, txErr := tx.Credential.Query().Where(credential.LinkIDEQ(l.ID)).All(lockCtx)
		if txErr != nil {
			return txErr
		}
		if txErr = revokeUserCredentials(lockCtx, tx.Client(), creds, credRevokeLinkDeleted); txErr != nil {
			return txErr
		}
		if txErr = tx.Link.DeleteOneID(l.ID).Exec(lockCtx); txErr != nil {
			return txErr
		}
		return tx.Commit()
	})
	if err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	if err := s.SyncUser(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "link.delete", "link:"+itoa(l.ID), "ok")
	s.notifyConsoleUser(u.ID, "me", "")
	c.Status(204)
}

// rotateLink 更换订阅地址；credentials 为真时同时更换该链接在所有节点上的凭据（旧客户端立即失效）。
func (s *Server) rotateLink(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	l, ok := s.linkParam(c, u)
	if !ok {
		return
	}
	var req struct {
		Credentials bool `json:"credentials"`
	}
	_ = c.ShouldBindJSON(&req)
	ctx := c.Request.Context()
	err := s.withUserWriteLock(ctx, u.ID, func(lockCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(lockCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		if _, txErr = tx.Link.UpdateOneID(l.ID).SetToken(linkToken()).Save(lockCtx); txErr != nil {
			return txErr
		}
		if req.Credentials {
			creds, qErr := tx.Credential.Query().Where(credential.LinkIDEQ(l.ID)).All(lockCtx)
			if qErr != nil {
				return qErr
			}
			if rErr := revokeUserCredentials(lockCtx, tx.Client(), creds, credRevokeLinkRotated); rErr != nil {
				return rErr
			}
		}
		return tx.Commit()
	})
	if err != nil {
		failInternal(c, 500, "update_failed", err)
		return
	}
	if req.Credentials {
		if err := s.SyncUser(ctx, u.ID); err != nil {
			failInternal(c, 500, "sync_failed", err)
			return
		}
	}
	s.audit(c, "link.rotate", "link:"+itoa(l.ID), "ok")
	s.notifyConsoleUser(u.ID, "me", "")
	s.respondLink(c, u, l.ID)
}

// ---- 用户自建链式代理：生成一个新节点（入口节点 → 出口），只在入口计量一次 ----

func (s *Server) chainViews(ctx context.Context, u *ent.User, admin bool) ([]gin.H, error) {
	items, err := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID), chain.HasExitWith(entexit.PolicyTypeEQ(""))).Order(ent.Asc(chain.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gin.H, 0, len(items))
	for _, ch := range items {
		e, err := s.Store.Ent.Exit.Get(ctx, ch.ExitID)
		if err != nil {
			return nil, err
		}
		ev, err := s.exitResourceView(ctx, e)
		if err != nil {
			return nil, err
		}
		entry, err := s.Store.Ent.Node.Get(ctx, ch.EntryNodeID)
		if err != nil {
			return nil, err
		}
		if err := s.attachMatchingProbe(ctx, ev, e.ID, entry.GateID); err != nil {
			return nil, err
		}
		var summary DisplaySummary
		if admin {
			summary = s.exitSummaryOnGate(ctx, e, ch.Name, entry.GateID)
		} else {
			summary = s.liveNodeViewReader(ctx).memberExitSummary(e, ch.Name, entry.GateID, u.ID)
			s.sanitizeMemberExitView(ctx, ev, e, u.ID)
		}
		ev["summary"] = summary
		v := gin.H{"display_name": summary.Name, "id": ch.ID, "name": ch.Name, "entry_node_id": ch.EntryNodeID, "exit_id": ch.ExitID, "exit": ev, "enabled": ch.Enabled, "created_at": ch.CreatedAt}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) listChains(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	items, err := s.chainViews(c.Request.Context(), u, admin)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, gin.H{"items": items, "allow_chain": u.AllowChain})
}

type chainRequest struct {
	Name        string   `json:"name"`
	EntryNodeID int      `json:"entry_node_id"`
	Exit        ExitSpec `json:"exit"`
	ExitID      int      `json:"exit_id"`
	Enabled     *bool    `json:"enabled"`
	SkipProbe   bool     `json:"skip_probe"` // 仅管理员可用
}

// literalPrivate 拒绝明显的私网 / 回环字面地址；域名在 Gate 上解析后再次检查。
func literalPrivate(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && !publicAddr(ip)
}

func publicAddr(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	return ok && publicnet.Public(addr)
}

// checkUserChain 校验用户自建链：入口必须是该用户可用的节点；出口可以是 SOCKS5 / HTTP(S) 代理、单条节点链接、
// 分给他的订阅组里的节点或他可用的另一节点，只允许公网地址，不接受订阅地址；由入口 Gate 实测出口可用后才保存。
func (s *Server) checkUserChain(ctx context.Context, u *ent.User, req *chainRequest, admin bool) (*ent.Node, *exitProbe, error) {
	nodes, err := s.userNodeIDs(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	entry := nodes[req.EntryNodeID]
	if entry == nil || !entry.Enabled {
		return nil, nil, errors.New("entry_not_allowed")
	}
	g, err := s.Store.Ent.Gate.Get(ctx, entry.GateID)
	if err != nil {
		return nil, nil, err
	}
	var spec *ExitSpec
	if req.Exit.Kind != "" {
		spec = &req.Exit
	}
	_, _, probe, err := s.validateExitSelection(ctx, g, entry.ID, &u.ID, req.ExitID, spec, admin && req.SkipProbe, admin, entry.Kernel)
	return entry, probe, err
}

func (s *Server) createChainNow(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	if !u.AllowChain {
		failure(c, 403, "chain_disabled")
		return
	}
	var req chainRequest
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	if n, _ := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(u.ID), chain.HasExitWith(entexit.PolicyTypeEQ(""))).Count(ctx); n >= maxChains {
		failure(c, 409, "chain_limit")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		failure(c, 400, "invalid_name")
		return
	}
	jobTitle(ctx, "新建链式代理「"+name+"」")
	entry, probe, err := s.checkUserChain(ctx, u, &req, admin)
	if err != nil {
		if s.deferExitChange(c, err) {
			return
		}
		// 校验或 Gate 实测失败也写审计：操作者、目标用户与失败结果。
		s.audit(c, "chain.create", "user:"+itoa(u.ID), "failed")
		failWithPinError(c, 422, err)
		return
	}
	if dryRun(c, dryResult{Preview: []string{"创建链式代理「" + name + "」"}}) {
		return
	}
	if !jobCommit(c) {
		return
	}
	eid := req.ExitID
	var ch *ent.Chain
	createChainCommit := func(runCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(runCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		if eid == 0 {
			e, pErr := s.persistExit(runCtx, tx.Client(), entry.GateID, &u.ID, "", req.Exit, nil)
			if pErr != nil {
				return pErr
			}
			eid = e.ID
			if bErr := s.bindApplied(runCtx, tx.Client(), eid, entry.GateID, req.Exit, probe); bErr != nil {
				return bErr
			}
		} else {
			freshExit, gErr := tx.Exit.Get(runCtx, eid)
			if gErr != nil {
				return gErr
			}
			if !freshExit.Enabled {
				return errors.New("exit_not_allowed")
			}
			if pErr := checkExitPinPolicy(freshExit, entry.GateID); pErr != nil {
				return pErr
			}
			if bErr := s.bindApplied(runCtx, tx.Client(), eid, entry.GateID, ExitSpec{}, probe); bErr != nil {
				return bErr
			}
		}
		created, cErr := tx.Chain.Create().SetUserID(u.ID).SetEntryNodeID(entry.ID).SetName(name).SetExitID(eid).Save(runCtx)
		if cErr == nil {
			cErr = tx.Commit()
		}
		if cErr != nil {
			return cErr
		}
		ch = created
		return nil
	}
	if req.ExitID > 0 {
		err = s.Store.Lock.Do(ctx, exitPolicyLockKey(req.ExitID), createChainCommit)
	} else {
		err = createChainCommit(ctx)
	}
	if err != nil {
		var pe *exitPinError
		if errors.As(err, &pe) {
			failWithPinError(c, pe.Status, err)
			return
		}
		failInternal(c, 500, "create_failed", err)
		return
	}
	e, err := s.Store.Ent.Exit.Get(ctx, eid)
	if err != nil {
		failInternal(c, 500, "query_failed", err)
		return
	}
	if err = s.refreshExit(ctx, e, probe); err != nil {
		failInternal(c, 500, "source_exit_failed", err)
		return
	}
	if err = s.afterChainChange(ctx, u.ID); err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "chain.create", "chain:"+itoa(ch.ID), "ok")
	s.respondChain(c, u, ch.ID)
}

// afterChainChange 维护出口节点上的内部凭据并同步该用户的凭据。
// afterChainChange 立即同步这个用户自己的凭据（返回给页面的链接马上可用），
// 链式代理需要的内部出口凭据与 Gate 版本交给后台合并同步，不在请求里占全局锁。
func (s *Server) afterChainChange(ctx context.Context, uid int) error {
	if _, err := s.RequestCredSync(ctx); err != nil {
		return err
	}
	err := s.SyncUser(ctx, uid)
	if err == nil {
		s.notifyConsoleUser(uid, "me", "")
	}
	return err
}

func (s *Server) respondChain(c *gin.Context, u *ent.User, id int) {
	items, err := s.chainViews(c.Request.Context(), u, s.actorIsAdmin(c))
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	for _, v := range items {
		if v["id"] == id {
			c.JSON(200, v)
			return
		}
	}
	failure(c, 404, "chain_not_found")
}

func (s *Server) chainParam(c *gin.Context, u *ent.User) (*ent.Chain, bool) {
	id, err := strconv.Atoi(c.Param("cid"))
	if err != nil {
		failure(c, 400, "invalid_id")
		return nil, false
	}
	ch, err := s.Store.Ent.Chain.Query().Where(chain.IDEQ(id), chain.UserIDEQ(u.ID), chain.HasExitWith(entexit.PolicyTypeEQ(""))).Only(c.Request.Context())
	if err != nil {
		failure(c, 404, "chain_not_found")
		return nil, false
	}
	return ch, true
}

func (s *Server) updateChainNow(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	ch, ok := s.chainParam(c, u)
	if !ok {
		return
	}
	var req struct {
		Name        *string   `json:"name"`
		EntryNodeID *int      `json:"entry_node_id"`
		ExitID      *int      `json:"exit_id"`
		Exit        *ExitSpec `json:"exit"`
		Enabled     *bool     `json:"enabled"`
		SkipProbe   bool      `json:"skip_probe"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	name, entryID, eid, enabled := ch.Name, ch.EntryNodeID, ch.ExitID, ch.Enabled
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 100 {
			failure(c, 400, "invalid_name")
			return
		}
	}
	if req.EntryNodeID != nil {
		entryID = *req.EntryNodeID
	}
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if req.ExitID != nil {
		if *req.ExitID <= 0 {
			failure(c, 400, "invalid_exit_id")
			return
		}
		eid = *req.ExitID
	}
	if req.Exit != nil && req.ExitID != nil {
		failure(c, 400, "ambiguous_exit")
		return
	}
	changed := entryID != ch.EntryNodeID || eid != ch.ExitID || req.Exit != nil
	var probe *exitProbe
	var entry *ent.Node
	var err error
	if changed {
		if !u.AllowChain {
			failure(c, 403, "chain_disabled")
			return
		}
		check := chainRequest{EntryNodeID: entryID, ExitID: eid, SkipProbe: req.SkipProbe}
		if req.Exit != nil {
			check.ExitID = 0
			check.Exit = *req.Exit
		}
		entry, probe, err = s.checkUserChain(ctx, u, &check, admin)
		if err != nil {
			if s.deferExitChange(c, err) {
				return
			}
			s.audit(c, "chain.update", "chain:"+itoa(ch.ID), "failed")
			failWithPinError(c, 422, err)
			return
		}
		if req.Exit != nil {
			*req.Exit = check.Exit
		}
	} else if enabled {
		ex, err := s.Store.Ent.Exit.Get(ctx, eid)
		if err != nil {
			failure(c, 409, "exit_not_allowed")
			return
		}
		if entryNode, nErr := s.Store.Ent.Node.Get(ctx, entryID); nErr == nil {
			if policyErr := checkExitPinPolicy(ex, entryNode.GateID); policyErr != nil {
				failWithPinError(c, 409, policyErr)
				return
			}
		}
		if !ex.Enabled {
			failure(c, 409, "exit_not_allowed")
			return
		}
	}
	if dryRun(c, dryResult{Preview: []string{"修改链式代理「" + ch.Name + "」"}}) {
		return
	}
	if !jobCommit(c) {
		return
	}
	var notifiedGateID int
	updateChainCommit := func(runCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(runCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		oldEntry, _ := tx.Node.Get(runCtx, ch.EntryNodeID)
		if req.Exit != nil {
			ex, e := s.persistExit(runCtx, tx.Client(), entry.GateID, &u.ID, "", *req.Exit, nil)
			if e != nil {
				return e
			}
			eid = ex.ID
		} else if changed && entry != nil {
			freshExit, gErr := tx.Exit.Get(runCtx, eid)
			if gErr != nil {
				return gErr
			}
			if !freshExit.Enabled {
				return errors.New("exit_not_allowed")
			}
			if pErr := checkExitPinPolicy(freshExit, entry.GateID); pErr != nil {
				return pErr
			}
		}
		if changed && entry != nil {
			spec := ExitSpec{}
			if req.Exit != nil {
				spec = *req.Exit
			}
			if txErr = s.bindApplied(runCtx, tx.Client(), eid, entry.GateID, spec, probe); txErr != nil {
				return txErr
			}
		}
		if _, txErr = tx.Chain.UpdateOneID(ch.ID).SetName(name).SetEntryNodeID(entryID).SetExitID(eid).SetEnabled(enabled).Save(runCtx); txErr != nil {
			return txErr
		}
		droppedGateID := 0
		if oldEntry != nil && ch.ExitID > 0 && (eid != ch.ExitID || entryID != ch.EntryNodeID) {
			if txErr = lockActiveGates(runCtx, tx.Client(), oldEntry.GateID); txErr != nil {
				return txErr
			}
			ug, gErr := tx.Gate.UpdateOneID(oldEntry.GateID).AddConfigRevision(1).Save(runCtx)
			if gErr != nil {
				return gErr
			}
			if txErr = recordExitRevokePendingTx(runCtx, tx, ch.ExitID, oldEntry.GateID, ug.ConfigRevision); txErr != nil {
				return txErr
			}
			droppedGateID = oldEntry.GateID
		}
		if txErr = tx.Commit(); txErr != nil {
			return txErr
		}
		notifiedGateID = droppedGateID
		return nil
	}
	if changed && req.Exit == nil && eid > 0 {
		err = s.Store.Lock.Do(ctx, exitPolicyLockKey(eid), updateChainCommit)
	} else {
		err = updateChainCommit(ctx)
	}
	if err != nil {
		var pe *exitPinError
		if errors.As(err, &pe) {
			failWithPinError(c, pe.Status, err)
			return
		}
		failInternal(c, 500, "save_failed", err)
		return
	}
	if notifiedGateID > 0 {
		s.publishOperationRevision(ctx, notifiedGateID)
	}
	if changed {
		ex, e := s.Store.Ent.Exit.Get(ctx, eid)
		if e == nil {
			e = s.refreshExit(ctx, ex, probe)
		}
		if e != nil {
			failInternal(c, 500, "source_exit_failed", e)
			return
		}
	}
	gates, err := s.userGates(ctx, u.ID)
	if err == nil {
		err = s.afterChainChange(ctx, u.ID)
	}
	if err == nil {
		err = s.bumpGates(ctx, gates)
	}
	if err != nil {
		failInternal(c, 500, "sync_failed", err)
		return
	}
	s.audit(c, "chain.update", "chain:"+itoa(ch.ID), "ok")
	s.respondChain(c, u, ch.ID)
}

func (s *Server) deleteChain(c *gin.Context, admin bool) {
	u, ok := s.subject(c, admin)
	if !ok {
		return
	}
	ch, ok := s.chainParam(c, u)
	if !ok {
		return
	}
	ctx := WithRevisionCause(c.Request.Context(), "chain.delete", c.GetInt("user_id"))
	var gates []int
	err := s.Store.Lock.Do(ctx, "cred-sync", func(ctx context.Context) error {
		tx, err := s.Store.Ent.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		current, err := tx.Chain.Query().Where(chain.IDEQ(ch.ID), chain.UserIDEQ(u.ID)).Only(ctx)
		if err != nil {
			return err
		}
		entry, err := tx.Node.Get(ctx, current.EntryNodeID)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if entry != nil {
			gates = []int{entry.GateID}
		}
		if err = removeChainTx(ctx, tx, current); err != nil {
			return err
		}
		if err = advanceRevocations(ctx, tx, gates); err != nil {
			return err
		}
		if entry != nil && current.ExitID > 0 {
			ug, gErr := tx.Gate.Get(ctx, entry.GateID)
			if gErr != nil {
				return gErr
			}
			if err = recordExitRevokePendingTx(ctx, tx, current.ExitID, entry.GateID, ug.ConfigRevision); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if err != nil {
		failInternal(c, 500, "delete_failed", err)
		return
	}
	s.notifyRevocations(ctx, gates)
	s.logDeletionCleanup(ctx, "cred.user.reconcile", s.afterChainChange(ctx, u.ID))
	_, err = s.pruneGroupMembers(ctx)
	s.logDeletionCleanup(ctx, "proxy.group.prune", err)
	s.audit(c, "chain.delete", "chain:"+itoa(ch.ID), "ok")
	c.Status(204)
}

// removeChainTx 在事务里删除链式代理、它的凭据，并从用户的链接里摘掉它。
// 删链式、删代理的级联都经这里；提交后再调用 pruneGroupMembers 清理客户端分组。
func removeChainTx(ctx context.Context, tx *ent.Tx, ch *ent.Chain) error {
	creds, err := tx.Credential.Query().Where(credential.ChainIDEQ(ch.ID)).All(ctx)
	if err != nil {
		return err
	}
	if err := revokeUserCredentials(ctx, tx.Client(), creds, credRevokeChainRemoved); err != nil {
		return err
	}
	if err := tx.Chain.DeleteOne(ch).Exec(ctx); err != nil {
		return err
	}
	links, err := tx.Link.Query().Where(link.UserIDEQ(ch.UserID)).All(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if !contains(l.ChainIds, ch.ID) {
			continue
		}
		kept := make([]int, 0, len(l.ChainIds))
		for _, id := range l.ChainIds {
			if id != ch.ID {
				kept = append(kept, id)
			}
		}
		if err = tx.Link.UpdateOne(l).SetChainIds(kept).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

package center

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/proxygroupversion"
	"github.com/shusfun/weir/internal/store/ent/user"
)

var (
	errUnknownNode            = errors.New("unknown_node")
	errRelayNodeForbidden     = errors.New("relay_node_forbidden")
	errAdminOnlyNodeForbidden = errors.New("admin_only_node_forbidden")
	errAdminAllNodes          = errors.New("admin_all_nodes")
)

type userWriteLockNode struct {
	uid  int
	prev *userWriteLockNode
}

type userWriteLockContextKey struct{}

func withUserWriteLockContext(ctx context.Context, uid int) context.Context {
	prev, _ := ctx.Value(userWriteLockContextKey{}).(*userWriteLockNode)
	return context.WithValue(ctx, userWriteLockContextKey{}, &userWriteLockNode{uid: uid, prev: prev})
}

func userWriteLockHeld(ctx context.Context, uid int) bool {
	cur, _ := ctx.Value(userWriteLockContextKey{}).(*userWriteLockNode)
	for cur != nil {
		if cur.uid == uid {
			return true
		}
		cur = cur.prev
	}
	return false
}

// withUserWriteLock 统一按 user-write:<uid> 串行化单用户的读改写操作，避免同用户并发覆盖。
func (s *Server) withUserWriteLock(ctx context.Context, uid int, fn func(context.Context) error) error {
	if fn == nil {
		return nil
	}
	if uid <= 0 || s == nil || s.Store == nil || s.Store.Lock == nil {
		return fn(ctx)
	}
	if userWriteLockHeld(ctx, uid) {
		return fn(ctx)
	}
	return s.Store.Lock.Do(ctx, "user-write:"+itoa(uid), func(lockCtx context.Context) error {
		return fn(withUserWriteLockContext(lockCtx, uid))
	})
}

func (s *Server) authNodeRoutes(admin *gin.RouterGroup) {
	admin.GET("/nodes/:id/authorized-users", s.getNodeAuthorizedUsers)
	admin.PUT("/nodes/:id/authorized-users", s.putNodeAuthorizedUsers)
}

// normalizeClientNodeIDs 对传入节点列表去重，并校验每个节点都存在且非 relay / admin_only 节点。
func (s *Server) normalizeClientNodeIDs(ctx context.Context, db *ent.Client, raw []int) ([]int, error) {
	if db == nil {
		db = s.Store.Ent
	}
	return validateClientNodeIDsTx(ctx, db, raw)
}

type nodeAuthUserResult struct {
	UserID       int    `json:"user_id"`
	OK           bool   `json:"ok"`
	Changed      bool   `json:"changed"`
	Inherited    bool   `json:"inherited"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type nodeAuthUserGroupSummary struct {
	GroupID        int    `json:"group_id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	MinMembers     int    `json:"min_members"`
	MatchedMembers int    `json:"matched_members"`
	Inherited      bool   `json:"inherited"`
	State          string `json:"state"`
}

type nodeAuthUserItem struct {
	UserID          int                        `json:"user_id"`
	Email           string                     `json:"email"`
	Name            string                     `json:"name"`
	Enabled         bool                       `json:"enabled"`
	AllNodes        bool                       `json:"all_nodes"`
	Direct          bool                       `json:"direct"`
	Inherited       bool                       `json:"inherited"`
	Authorized      bool                       `json:"authorized"`
	AuthMode        string                     `json:"auth_mode"`
	CredentialCount int                        `json:"credential_count"`
	InheritedGroups []nodeAuthUserGroupSummary `json:"inherited_groups"`
}

type nodeAuthGroupSummary struct {
	GroupID               int    `json:"group_id"`
	Name                  string `json:"name"`
	Kind                  string `json:"kind"`
	MemberCount           int    `json:"member_count"`
	InheritedUserIDs      []int  `json:"inherited_user_ids"`
	BelowThresholdUserIDs []int  `json:"below_threshold_user_ids"`
}

func (s *Server) getNodeAuthorizedUsers(c *gin.Context) {
	nodeID, err := strconv.Atoi(c.Param("id"))
	if err != nil || nodeID <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if ent.IsNotFound(err) {
		failure(c, 404, "node_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if !clientAuthorizableNode(n) {
		failure(c, 400, errRelayNodeForbidden.Error())
		return
	}

	users, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleUser)).Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	creds, err := s.Store.Ent.Credential.Query().Where(
		credential.NodeIDEQ(nodeID),
		credential.InternalEQ(false),
		credential.ProbeParentIDIsNil(),
	).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	credCounts := map[int]int{}
	for _, cr := range creds {
		if cr.UserID != nil && *cr.UserID > 0 {
			credCounts[*cr.UserID]++
		}
	}

	allNodes, err := s.Store.Ent.Node.Query().All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	clientNodes := make(map[int]bool, len(allNodes))
	for _, item := range allNodes {
		if clientAuthorizableNode(item) && !item.AdminOnly {
			clientNodes[item.ID] = true
		}
	}

	var activeGroups []*ent.ProxyGroupVersion
	if !n.AdminOnly {
		primary, adminErr := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).Order(ent.Asc(user.FieldCreatedAt, user.FieldID)).First(ctx)
		if adminErr == nil {
			rows, gErr := s.Store.Ent.ProxyGroupVersion.Query().
				Where(proxygroupversion.OwnerIDEQ(primary.ID), proxygroupversion.ValidUntilIsNil()).
				Order(ent.Asc(proxygroupversion.FieldGroupID)).All(ctx)
			if gErr != nil {
				failInternal(c, 503, "query_failed", gErr)
				return
			}
			nodeRef := "node:" + itoa(nodeID)
			for _, gv := range rows {
				if slices.Contains(gv.Snapshot.Members, nodeRef) {
					activeGroups = append(activeGroups, gv)
				}
			}
		} else if !ent.IsNotFound(adminErr) {
			failInternal(c, 503, "query_failed", adminErr)
			return
		}
	}

	groupSummaries := make([]nodeAuthGroupSummary, 0, len(activeGroups))
	groupInheritedBy := make(map[int][]int, len(activeGroups))
	groupBelowBy := make(map[int][]int, len(activeGroups))

	items := make([]nodeAuthUserItem, 0, len(users))
	for _, u := range users {
		direct := !n.AdminOnly && !u.AllNodes && slices.Contains(u.NodeIds, nodeID)
		authorized := !n.AdminOnly && (u.AllNodes || direct)
		mode := "none"
		if !n.AdminOnly {
			if u.AllNodes {
				mode = "all_nodes"
			} else if direct {
				mode = "direct"
			}
		}

		allowedRefs := make(map[string]bool, len(clientNodes))
		if u.AllNodes {
			for id := range clientNodes {
				allowedRefs["node:"+itoa(id)] = true
			}
		} else {
			for _, id := range u.NodeIds {
				if clientNodes[id] {
					allowedRefs["node:"+itoa(id)] = true
				}
			}
		}

		pol, pErr := loadPolicy(u)
		if pErr != nil {
			failInternal(c, 503, "query_failed", pErr)
			return
		}
		minMembers := inheritedGroupMinMembers(u)
		userGroups := make([]nodeAuthUserGroupSummary, 0, len(activeGroups))
		for _, gv := range activeGroups {
			matched := 0
			for _, ref := range gv.Snapshot.Members {
				if allowedRefs[ref] {
					matched++
				}
			}
			bindingState := ""
			for _, b := range pol.GroupInheritance {
				if b.OwnerID == gv.OwnerID && b.GroupID == gv.GroupID {
					bindingState = b.State
					break
				}
			}
			state := "below_threshold"
			inherited := false
			switch {
			case bindingState == groupCustomized:
				state = groupCustomized
			case bindingState == groupRejected:
				state = groupRejected
			case matched >= minMembers:
				state = "inherited"
				inherited = true
			}
			if inherited {
				groupInheritedBy[gv.GroupID] = append(groupInheritedBy[gv.GroupID], u.ID)
			} else if authorized && bindingState == "" {
				groupBelowBy[gv.GroupID] = append(groupBelowBy[gv.GroupID], u.ID)
			}
			userGroups = append(userGroups, nodeAuthUserGroupSummary{
				GroupID:        gv.GroupID,
				Name:           gv.Snapshot.Name,
				Kind:           gv.Snapshot.Kind,
				MinMembers:     minMembers,
				MatchedMembers: matched,
				Inherited:      inherited,
				State:          state,
			})
		}

		items = append(items, nodeAuthUserItem{
			UserID:          u.ID,
			Email:           u.Email,
			Name:            u.Name,
			Enabled:         u.Enabled,
			AllNodes:        u.AllNodes,
			Direct:          direct,
			Inherited:       !n.AdminOnly && u.AllNodes,
			Authorized:      authorized,
			AuthMode:        mode,
			CredentialCount: credCounts[u.ID],
			InheritedGroups: userGroups,
		})
	}

	for _, gv := range activeGroups {
		inh := groupInheritedBy[gv.GroupID]
		if inh == nil {
			inh = []int{}
		}
		below := groupBelowBy[gv.GroupID]
		if below == nil {
			below = []int{}
		}
		groupSummaries = append(groupSummaries, nodeAuthGroupSummary{
			GroupID:               gv.GroupID,
			Name:                  gv.Snapshot.Name,
			Kind:                  gv.Snapshot.Kind,
			MemberCount:           len(gv.Snapshot.Members),
			InheritedUserIDs:      inh,
			BelowThresholdUserIDs: below,
		})
	}

	c.JSON(200, gin.H{
		"node_id":          n.ID,
		"node_name":        n.Name,
		"admin_only":       n.AdminOnly,
		"credential_count": len(creds),
		"items":            items,
		"group_inheritance": gin.H{
			"min_members_all_nodes": 1,
			"min_members_direct":    2,
			"groups":                groupSummaries,
		},
	})
}

func (s *Server) putNodeAuthorizedUsers(c *gin.Context) {
	nodeID, err := strconv.Atoi(c.Param("id"))
	if err != nil || nodeID <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	var req struct {
		UserIDs *[]int `json:"user_ids"`
	}
	if !bind(c, &req) || req.UserIDs == nil {
		if req.UserIDs == nil && !c.IsAborted() {
			failure(c, 400, "invalid_request")
		}
		return
	}
	ctx := c.Request.Context()
	isDry := c.GetBool(dryRunKey)
	results, changes, err := s.SetNodeAuthorizedUsers(ctx, nodeID, *req.UserIDs, isDry)
	if ent.IsNotFound(err) {
		failure(c, 404, "node_not_found")
		return
	}
	if errors.Is(err, errRelayNodeForbidden) || errors.Is(err, errAdminOnlyNodeForbidden) {
		failure(c, 400, err.Error())
		return
	}
	if err != nil {
		failInternal(c, 500, "authorize_failed", err)
		return
	}
	if isDry {
		cands := make([]subCandidate, 0, len(changes))
		for _, ch := range changes {
			if !ch.Changed() {
				continue
			}
			u, uErr := s.Store.Ent.User.Get(ctx, ch.UserID)
			if uErr != nil {
				if ent.IsNotFound(uErr) {
					continue
				}
				failInternal(c, 500, "preview_failed", uErr)
				return
			}
			curPol, pErr := loadPolicy(u)
			if pErr != nil {
				failInternal(c, 503, "query_failed", pErr)
				return
			}
			cands = append(cands, subCandidate{
				User:   cloneUserWithGrantChange(u, ch),
				Policy: &curPol,
			})
		}
		siteOrigin, oErr := s.siteOriginChecked(c)
		if oErr != nil {
			failInternal(c, 503, "settings_unavailable", oErr)
			return
		}
		impact, pErr := s.previewSubscriptionImpact(withProtectedSiteOrigin(ctx, siteOrigin), true, cands)
		if pErr != nil {
			failPreviewImpact(c, pErr)
			return
		}
		dryRun(c, dryResult{
			Preview: []string{fmt.Sprintf("节点 #%d 授权变更：将影响 %d 位用户", nodeID, len(cands))},
			Result:  map[string]any{"node_id": nodeID, "results": results},
			Impact:  &impact,
		})
		return
	}
	s.audit(c, "node.authorize_users", "node:"+itoa(nodeID), "ok")
	var clearErrs []error
	for _, ch := range changes {
		if ch.Changed() {
			if err := s.clearSubOverride(ctx, ch.UserID, "node.authorize_users"); err != nil {
				clearErrs = append(clearErrs, fmt.Errorf("user %d: %w", ch.UserID, err))
			}
		}
	}
	if err := errors.Join(clearErrs...); err != nil {
		s.failClearSubOverride(c, err)
		return
	}
	c.JSON(200, gin.H{
		"node_id": nodeID,
		"results": results,
	})
}

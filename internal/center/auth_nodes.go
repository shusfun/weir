package center

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/node"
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

// normalizeClientNodeIDs 对传入节点列表去重，并校验每个节点都存在且非 relay 节点。
func (s *Server) normalizeClientNodeIDs(ctx context.Context, db *ent.Client, raw []int) ([]int, error) {
	if db == nil {
		db = s.Store.Ent
	}
	seen := make(map[int]bool, len(raw))
	ids := make([]int, 0, len(raw))
	for _, id := range raw {
		if id <= 0 {
			return nil, errUnknownNode
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ids, nil
	}
	rows, err := db.Node.Query().Where(node.IDIn(ids...)).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) != len(ids) {
		return nil, errUnknownNode
	}
	for _, n := range rows {
		if !clientAuthorizableNode(n) {
			return nil, errRelayNodeForbidden
		}
		if n.AdminOnly {
			return nil, errAdminOnlyNodeForbidden
		}
	}
	return ids, nil
}

func sameIntSet(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	ac := slices.Clone(a)
	bc := slices.Clone(b)
	slices.Sort(ac)
	slices.Sort(bc)
	return slices.Equal(ac, bc)
}

// applyNodeAuthMutation 在事务内将用户节点授权写入 mutation，返回更新后的 node_ids 及是否发生变更。
// u 为 nil 表示新建用户。
func (s *Server) applyNodeAuthMutation(ctx context.Context, db *ent.Client, u *ent.User, m *ent.UserMutation, nodeIDs *[]int) ([]int, bool, error) {
	if nodeIDs == nil {
		changed := u == nil || !u.AllNodes || len(u.NodeIds) > 0
		m.SetAllNodes(true)
		m.SetNodeIds([]int{})
		return []int{}, changed, nil
	}
	if u != nil && u.Role == user.RoleAdmin {
		return nil, false, errAdminAllNodes
	}
	ids, err := s.normalizeClientNodeIDs(ctx, db, *nodeIDs)
	if err != nil {
		return nil, false, err
	}
	changed := u == nil || u.AllNodes || !sameIntSet(u.NodeIds, ids)
	m.SetAllNodes(false)
	m.SetNodeIds(ids)
	return ids, changed, nil
}

// applyPlanNodeAuthMutation 在 createUser / updateUserPlan 事务内统一处理 planRequest 的节点授权字段。
func (s *Server) applyPlanNodeAuthMutation(ctx context.Context, db *ent.Client, u *ent.User, m *ent.UserMutation, plan planRequest) error {
	if u == nil {
		if plan.AllNodes == nil && plan.NodeIDs == nil {
			m.SetAllNodes(true)
			m.SetNodeIds([]int{})
			return nil
		}
		var target *[]int
		switch {
		case plan.AllNodes != nil && *plan.AllNodes:
			target = nil
		case plan.NodeIDs != nil:
			target = plan.NodeIDs
		default:
			empty := []int{}
			target = &empty
		}
		_, _, err := s.applyNodeAuthMutation(ctx, db, nil, m, target)
		return err
	}
	if plan.AllNodes == nil && plan.NodeIDs == nil {
		return nil
	}
	var target *[]int
	switch {
	case plan.AllNodes != nil && *plan.AllNodes:
		target = nil
	case plan.NodeIDs != nil:
		target = plan.NodeIDs
	default:
		kept := slices.Clone(u.NodeIds)
		if kept == nil {
			kept = []int{}
		}
		target = &kept
	}
	_, _, err := s.applyNodeAuthMutation(ctx, db, u, m, target)
	return err
}

// AuthorizeUserNodes 统一维护用户级节点授权：nodeIDs == nil 时设为 all_nodes 并清空 node_ids；
// 否则校验全部为存在且非 relay 的客户端节点后写入。发生变更且 triggerSync 为真时登记凭据同步。
func (s *Server) AuthorizeUserNodes(ctx context.Context, uid int, nodeIDs *[]int, triggerSync bool) (result []int, err error) {
	finish := operationStage(ctx, "node.authorize", "user_id", uid, "all_nodes", nodeIDs == nil)
	defer func() { finish(err) }()

	var changed bool
	err = s.withUserWriteLock(ctx, uid, func(lockCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(lockCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()

		u, txErr := tx.User.Get(lockCtx, uid)
		if txErr != nil {
			return txErr
		}
		upd := tx.User.UpdateOneID(u.ID)
		ids, didChange, txErr := s.applyNodeAuthMutation(lockCtx, tx.Client(), u, upd.Mutation(), nodeIDs)
		if txErr != nil {
			return txErr
		}
		if didChange {
			if _, txErr = upd.Save(lockCtx); txErr != nil {
				return txErr
			}
		}
		if txErr = tx.Commit(); txErr != nil {
			return txErr
		}
		result = ids
		changed = didChange
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed && triggerSync {
		if _, syncErr := s.RequestCredSync(ctx); syncErr != nil {
			return result, syncErr
		}
	}
	return result, nil
}

type nodeAuthUserResult struct {
	UserID       int    `json:"user_id"`
	OK           bool   `json:"ok"`
	Changed      bool   `json:"changed"`
	Inherited    bool   `json:"inherited"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// UpdateNodeAuthorizedUsers 按节点批量更新指定授权用户：严格按 user_id 升序逐用户加锁并独立提交，
// 跳过 all_nodes 继承用户并标注只读，有变更时合并调用一次 RequestCredSync。
func (s *Server) UpdateNodeAuthorizedUsers(ctx context.Context, nodeID int, targetUserIDs []int) (results []nodeAuthUserResult, err error) {
	finish := operationStage(ctx, "node.authorize.users", "node_id", nodeID, "target_count", len(targetUserIDs))
	defer func() { finish(err) }()

	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if !clientAuthorizableNode(n) {
		return nil, errRelayNodeForbidden
	}
	if n.AdminOnly {
		return nil, errAdminOnlyNodeForbidden
	}

	targetSet := make(map[int]bool, len(targetUserIDs))
	invalidIDs := make([]int, 0)
	candidateSet := make(map[int]bool, len(targetUserIDs))
	for _, uid := range targetUserIDs {
		if uid <= 0 {
			if !slices.Contains(invalidIDs, uid) {
				invalidIDs = append(invalidIDs, uid)
			}
			continue
		}
		targetSet[uid] = true
		candidateSet[uid] = true
	}

	users, err := s.Store.Ent.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if slices.Contains(u.NodeIds, nodeID) {
			candidateSet[u.ID] = true
		}
	}

	sort.Ints(invalidIDs)
	results = make([]nodeAuthUserResult, 0, len(invalidIDs)+len(candidateSet))
	for _, uid := range invalidIDs {
		results = append(results, nodeAuthUserResult{
			UserID:       uid,
			OK:           false,
			ErrorCode:    "user_not_found",
			ErrorMessage: "用户不存在",
		})
	}

	candidateUIDs := make([]int, 0, len(candidateSet))
	for uid := range candidateSet {
		candidateUIDs = append(candidateUIDs, uid)
	}
	// 严格按 user_id 升序加锁，防止并发按不同节点操作时交叉持锁死锁。
	sort.Ints(candidateUIDs)

	anyChanged := false
	for _, uid := range candidateUIDs {
		var item nodeAuthUserResult
		lockErr := s.withUserWriteLock(ctx, uid, func(lockCtx context.Context) error {
			tx, txErr := s.Store.Ent.Tx(lockCtx)
			if txErr != nil {
				return txErr
			}
			defer tx.Rollback()

			u, txErr := tx.User.Get(lockCtx, uid)
			if ent.IsNotFound(txErr) {
				item = nodeAuthUserResult{
					UserID:       uid,
					OK:           false,
					ErrorCode:    "user_not_found",
					ErrorMessage: "用户不存在",
				}
				return nil
			}
			if txErr != nil {
				return txErr
			}
			if u.AllNodes || u.Role == user.RoleAdmin {
				item = nodeAuthUserResult{
					UserID:    uid,
					OK:        true,
					Changed:   false,
					Inherited: true,
				}
				return nil
			}

			want := targetSet[uid]
			if want {
				freshNode, nodeErr := tx.Node.Get(lockCtx, nodeID)
				if nodeErr != nil {
					return nodeErr
				}
				if !clientAuthorizableNode(freshNode) {
					return errRelayNodeForbidden
				}
				if freshNode.AdminOnly {
					return errAdminOnlyNodeForbidden
				}
			}
			has := slices.Contains(u.NodeIds, nodeID)
			if want == has {
				item = nodeAuthUserResult{
					UserID:    uid,
					OK:        true,
					Changed:   false,
					Inherited: false,
				}
				return nil
			}

			next := make([]int, 0, len(u.NodeIds)+1)
			for _, id := range u.NodeIds {
				if id != nodeID {
					next = append(next, id)
				}
			}
			if want {
				next = append(next, nodeID)
			}
			if txErr = tx.User.UpdateOneID(uid).SetAllNodes(false).SetNodeIds(next).Exec(lockCtx); txErr != nil {
				return txErr
			}
			if txErr = tx.Commit(); txErr != nil {
				return txErr
			}
			item = nodeAuthUserResult{
				UserID:    uid,
				OK:        true,
				Changed:   true,
				Inherited: false,
			}
			anyChanged = true
			return nil
		})
		if lockErr != nil {
			errCode := "authorize_failed"
			errMsg := lockErr.Error()
			switch {
			case errors.Is(lockErr, errAdminOnlyNodeForbidden):
				errCode = errAdminOnlyNodeForbidden.Error()
				errMsg = "仅管理员实验节点不可授权给普通用户"
			case errors.Is(lockErr, errRelayNodeForbidden):
				errCode = errRelayNodeForbidden.Error()
				errMsg = "中继节点不可授权给普通用户"
			case ent.IsNotFound(lockErr):
				errCode = errUnknownNode.Error()
				errMsg = "节点不存在"
			}
			item = nodeAuthUserResult{
				UserID:       uid,
				OK:           false,
				ErrorCode:    errCode,
				ErrorMessage: errMsg,
			}
		}
		results = append(results, item)
	}

	if anyChanged {
		if _, syncErr := s.RequestCredSync(ctx); syncErr != nil {
			return results, syncErr
		}
	}
	return results, nil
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

		pol := loadPolicy(u)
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
	results, err := s.UpdateNodeAuthorizedUsers(c.Request.Context(), nodeID, *req.UserIDs)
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
	s.audit(c, "node.authorize_users", "node:"+itoa(nodeID), "ok")
	c.JSON(200, gin.H{
		"node_id": nodeID,
		"results": results,
	})
}

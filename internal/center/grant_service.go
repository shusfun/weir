package center

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
)

var (
	errNodeNotAllowed = errors.New("node_not_allowed")
)

// GrantRequest 是一次用户授权变更；nil 字段表示不改。
type GrantRequest struct {
	UserID      int
	AllNodes    *bool     // 自建节点全量授权
	NodeIDs     *[]int    // 自建节点（node:<id>），校验存在、clientAuthorizableNode、非 AdminOnly（管理员除外，沿用 auth_nodes.go 现有规则）
	CatalogRefs *[]string // 机场节点 source:<id> / manual:<id>，校验沿用 catalogLinkSelections 的存在性与 Selected 判定
}

// GrantChange 是一位用户授权的前后差异（dry 时也返回）。
type GrantChange struct {
	UserID                        int
	AllNodesBefore, AllNodesAfter bool
	NodesAdded, NodesRemoved      []int
	RefsAdded, RefsRemoved        []string
}

func (g GrantChange) Changed() bool {
	return g.AllNodesBefore != g.AllNodesAfter ||
		len(g.NodesAdded) > 0 ||
		len(g.NodesRemoved) > 0 ||
		len(g.RefsAdded) > 0 ||
		len(g.RefsRemoved) > 0
}

// ApplyUserGrants：用户级授权的唯一写入口（PATCH 用户、PUT 目录授权都调它）。
// 持 s.withUserWriteLock(uid)，单事务；dry=true 时只算差异不写库、不触发同步。
// 有变化且非 dry 时调用一次 s.RequestCredSync(ctx)（不在请求里 SyncAll / SyncUser）。
func (s *Server) ApplyUserGrants(ctx context.Context, req GrantRequest, dry bool) (change GrantChange, err error) {
	finish := operationStage(ctx, "subscription.grants.apply", "user_id", req.UserID, "dry_run", dry)
	defer func() { finish(err) }()

	if req.UserID <= 0 {
		return GrantChange{}, errors.New("user_not_found")
	}

	err = s.withUserWriteLock(ctx, req.UserID, func(lockCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(lockCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()

		u, txErr := tx.User.Get(lockCtx, req.UserID)
		if txErr != nil {
			return txErr
		}
		c, txErr := planAndApplyUserGrantTx(lockCtx, tx, u, req, dry)
		if txErr != nil {
			return txErr
		}
		if !dry && c.Changed() {
			if txErr = tx.Commit(); txErr != nil {
				return txErr
			}
		}
		change = c
		return nil
	})
	if err != nil {
		return GrantChange{}, err
	}
	if !dry && change.Changed() {
		if _, syncErr := s.RequestCredSync(ctx); syncErr != nil {
			return change, syncErr
		}
	}
	return change, nil
}

// SetNodeAuthorizedUsers：按节点设授权用户名单（PUT /admin/nodes/:id/authorized-users 调它），
// 保持 UpdateNodeAuthorizedUsers 现有逐用户升序加锁、all_nodes 继承只读、合并一次 RequestCredSync 的行为。
func (s *Server) SetNodeAuthorizedUsers(ctx context.Context, nodeID int, userIDs []int, dry bool) (results []nodeAuthUserResult, changes []GrantChange, err error) {
	finish := operationStage(ctx, "node.authorize.users", "node_id", nodeID, "target_count", len(userIDs), "dry_run", dry)
	defer func() { finish(err) }()

	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil {
		return nil, nil, err
	}
	if !clientAuthorizableNode(n) {
		return nil, nil, errRelayNodeForbidden
	}
	if n.AdminOnly {
		return nil, nil, errAdminOnlyNodeForbidden
	}

	targetSet := make(map[int]bool, len(userIDs))
	invalidIDs := make([]int, 0)
	candidateSet := make(map[int]bool, len(userIDs))
	for _, uid := range userIDs {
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
		return nil, nil, err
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
		var userChange GrantChange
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
			allFalse := false
			c, txErr := planAndApplyUserGrantTx(lockCtx, tx, u, GrantRequest{
				UserID:   uid,
				AllNodes: &allFalse,
				NodeIDs:  &next,
			}, dry)
			if txErr != nil {
				return txErr
			}
			if !dry && c.Changed() {
				if txErr = tx.Commit(); txErr != nil {
					return txErr
				}
			}
			userChange = c
			item = nodeAuthUserResult{
				UserID:    uid,
				OK:        true,
				Changed:   c.Changed(),
				Inherited: false,
			}
			if c.Changed() {
				anyChanged = true
			}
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
		} else if userChange.Changed() {
			changes = append(changes, userChange)
		}
		results = append(results, item)
	}

	if !dry && anyChanged {
		if _, syncErr := s.RequestCredSync(ctx); syncErr != nil {
			return results, changes, syncErr
		}
	}
	return results, changes, nil
}

// applyUserGrantTx：已在事务里的调用方（套餐兑换 applyAccountGrant 等）用；不加锁、不同步，由调用方负责。
func applyUserGrantTx(ctx context.Context, tx *ent.Tx, u *ent.User, req GrantRequest) (GrantChange, error) {
	return planAndApplyUserGrantTx(ctx, tx, u, req, false)
}

// pruneNodeGrantsTx：节点 / Gate 删除时从所有用户的 NodeIds 剔除 nodeIDs（nodes.go、gate_delete.go 调）。
func pruneNodeGrantsTx(ctx context.Context, tx *ent.Tx, nodeIDs []int) error {
	if len(nodeIDs) == 0 {
		return nil
	}
	users, err := tx.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if len(u.NodeIds) == 0 {
			continue
		}
		next := withoutIDs(u.NodeIds, nodeIDs)
		if len(next) == len(u.NodeIds) {
			continue
		}
		if err = tx.User.UpdateOneID(u.ID).SetNodeIds(next).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// addUserNodeGrantTx 在单用户写锁事务内把单个已校验客户端节点追加进非 all_nodes 用户的 NodeIds。
func addUserNodeGrantTx(ctx context.Context, tx *ent.Tx, u *ent.User, nodeID int) (bool, error) {
	if u.AllNodes || slices.Contains(u.NodeIds, nodeID) {
		return false, nil
	}
	next := append(slices.Clone(u.NodeIds), nodeID)
	if err := tx.User.UpdateOneID(u.ID).SetNodeIds(next).Exec(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// removeUserNodeGrantTx 在单用户写锁事务内从用户的 NodeIds 中移除单个节点（如切为 admin_only）。
func removeUserNodeGrantTx(ctx context.Context, tx *ent.Tx, u *ent.User, nodeID int) (bool, error) {
	if !slices.Contains(u.NodeIds, nodeID) {
		return false, nil
	}
	next := withoutIDs(u.NodeIds, []int{nodeID})
	if err := tx.User.UpdateOneID(u.ID).SetNodeIds(next).Exec(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func planAndApplyUserGrantTx(ctx context.Context, tx *ent.Tx, u *ent.User, req GrantRequest, dry bool) (GrantChange, error) {
	change := GrantChange{
		UserID:         u.ID,
		AllNodesBefore: u.AllNodes,
		AllNodesAfter:  u.AllNodes,
	}

	writeNative := false
	nextAllNodes := u.AllNodes
	nextNodeIDs := slices.Clone(u.NodeIds)
	if nextNodeIDs == nil {
		nextNodeIDs = []int{}
	}

	if req.AllNodes != nil || req.NodeIDs != nil {
		if req.AllNodes != nil && *req.AllNodes {
			nextAllNodes = true
			nextNodeIDs = []int{}
		} else {
			if u.Role == user.RoleAdmin {
				return GrantChange{}, errAdminAllNodes
			}
			nextAllNodes = false
			if req.NodeIDs != nil {
				validated, err := validateClientNodeIDsTx(ctx, tx.Client(), *req.NodeIDs)
				if err != nil {
					return GrantChange{}, err
				}
				nextNodeIDs = validated
			}
		}
		change.AllNodesAfter = nextAllNodes
		change.NodesAdded, change.NodesRemoved = diffIntSets(u.NodeIds, nextNodeIDs)
		if change.AllNodesBefore != change.AllNodesAfter || len(change.NodesAdded) > 0 || len(change.NodesRemoved) > 0 {
			writeNative = true
		}
	}

	writeRefs := false
	var nextRefs []string
	if req.CatalogRefs != nil {
		validatedRefs, err := validateCatalogRefsTx(ctx, tx.Client(), *req.CatalogRefs)
		if err != nil {
			return GrantChange{}, err
		}
		currentRefs, err := readCatalogGrantRefsTx(ctx, tx.Client(), u.ID)
		if err != nil {
			return GrantChange{}, err
		}
		change.RefsAdded, change.RefsRemoved = diffStringSets(currentRefs, validatedRefs)
		if len(change.RefsAdded) > 0 || len(change.RefsRemoved) > 0 {
			writeRefs = true
			nextRefs = validatedRefs
		}
	}

	if dry {
		return change, nil
	}
	if writeNative {
		if err := tx.User.UpdateOneID(u.ID).SetAllNodes(nextAllNodes).SetNodeIds(nextNodeIDs).Exec(ctx); err != nil {
			return GrantChange{}, err
		}
	}
	if writeRefs {
		if err := tx.Resource.Create().
			SetKind(catalogGrantKind).
			SetKey(itoa(u.ID)).
			SetOwnerID(u.ID).
			SetData(map[string]any{"refs": nextRefs, "trace_id": taskTrace(ctx)}).
			OnConflictColumns(resource.FieldKind, resource.FieldKey).
			UpdateNewValues().
			Exec(ctx); err != nil {
			return GrantChange{}, err
		}
	}
	return change, nil
}

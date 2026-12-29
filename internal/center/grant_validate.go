package center

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/subnode"
)

// 用户授权校验、现值读取、集合求差与授权请求构造。

func validateClientNodeIDsTx(ctx context.Context, db *ent.Client, raw []int) ([]int, error) {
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

func validateCatalogRefsTx(ctx context.Context, db *ent.Client, requested []string) ([]string, error) {
	refs := []string{}
	seen := map[string]bool{}
	for _, ref := range requested {
		kind, rawID, ok := strings.Cut(ref, ":")
		if !ok {
			return nil, errNodeNotAllowed
		}
		id, err := strconv.Atoi(rawID)
		if err != nil || id <= 0 || itoa(id) != rawID {
			return nil, errNodeNotAllowed
		}
		allowed := false
		switch kind {
		case "source":
			row, qErr := db.Resource.Query().Where(resource.IDEQ(id), resource.KindEQ(catalogSourceKind)).Only(ctx)
			if qErr != nil && !ent.IsNotFound(qErr) {
				return nil, qErr
			}
			if row != nil {
				record, rErr := catalogRecord(row)
				if rErr != nil {
					return nil, rErr
				}
				allowed = record.Selected
			}
		case "manual":
			allowed, err = db.SubNode.Query().Where(subnode.IDEQ(id)).Exist(ctx)
			if err != nil {
				return nil, err
			}
		}
		if !allowed {
			return nil, errNodeNotAllowed
		}
		if !seen[ref] {
			refs, seen[ref] = append(refs, ref), true
		}
	}
	return refs, nil
}

func readCatalogGrantRefsTx(ctx context.Context, db *ent.Client, uid int) ([]string, error) {
	row, err := db.Resource.Query().Where(resource.KindEQ(catalogGrantKind), resource.KeyEQ(itoa(uid))).Only(ctx)
	if ent.IsNotFound(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(row.Data["refs"])
	if err != nil {
		return nil, err
	}
	var refs []string
	if err = json.Unmarshal(encoded, &refs); err != nil {
		return nil, err
	}
	if refs == nil {
		refs = []string{}
	}
	return refs, nil
}

func diffIntSets(before, after []int) (added, removed []int) {
	bSet := make(map[int]bool, len(before))
	for _, id := range before {
		bSet[id] = true
	}
	aSet := make(map[int]bool, len(after))
	for _, id := range after {
		aSet[id] = true
	}
	for id := range aSet {
		if !bSet[id] {
			added = append(added, id)
		}
	}
	for id := range bSet {
		if !aSet[id] {
			removed = append(removed, id)
		}
	}
	sort.Ints(added)
	sort.Ints(removed)
	return added, removed
}

func diffStringSets(before, after []string) (added, removed []string) {
	bSet := make(map[string]bool, len(before))
	for _, r := range before {
		bSet[r] = true
	}
	aSet := make(map[string]bool, len(after))
	for _, r := range after {
		aSet[r] = true
	}
	for r := range aSet {
		if !bSet[r] {
			added = append(added, r)
		}
	}
	for r := range bSet {
		if !aSet[r] {
			removed = append(removed, r)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

func planGrantRequest(uid int, u *ent.User, plan planRequest, isCreate bool) (GrantRequest, bool) {
	req := GrantRequest{UserID: uid}
	if isCreate && plan.AllNodes == nil && plan.NodeIDs == nil {
		allTrue := true
		req.AllNodes = &allTrue
		return req, true
	}
	if plan.AllNodes == nil && plan.NodeIDs == nil {
		return req, false
	}
	switch {
	case plan.AllNodes != nil && *plan.AllNodes:
		allTrue := true
		req.AllNodes = &allTrue
	case plan.NodeIDs != nil:
		allFalse := false
		ids := slices.Clone(*plan.NodeIDs)
		req.AllNodes = &allFalse
		req.NodeIDs = &ids
	default:
		allFalse := false
		kept := []int{}
		if u != nil && len(u.NodeIds) > 0 {
			kept = slices.Clone(u.NodeIds)
		}
		req.AllNodes = &allFalse
		req.NodeIDs = &kept
	}
	return req, true
}

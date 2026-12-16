package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type exitNodeDupKey struct {
	hasOwner   bool
	ownerID    int64
	exitNodeID int64
}

type exitNodeDupRow struct {
	exitID     int64
	exitNodeID int64
	ownerID    sql.NullInt64
}

var exitPartialUniqueIndexes = []string{
	`CREATE UNIQUE INDEX IF NOT EXISTS exits_node_global_unique ON exits (kind, exit_node_id) WHERE kind = 'node' AND exit_node_id IS NOT NULL AND owner_user_id IS NULL`,
	`CREATE UNIQUE INDEX IF NOT EXISTS exits_node_owner_unique ON exits (owner_user_id, kind, exit_node_id) WHERE kind = 'node' AND exit_node_id IS NOT NULL AND owner_user_id IS NOT NULL`,
}

// checkExitConstraints 在写任何迁移记录或执行 DDL 前只读检查 kind='node' 出口是否存在重复记录：
// 若存在重复，按 ADR 0053 严禁隐式合并或兜底，直接返回包含 exit_id/exit_node_id/owner_user_id 与引用计数的错误阻断启动。
func (s *Store) checkExitConstraints(ctx context.Context) error {
	exists, err := tableExists(ctx, s.DB, s.Driver, "exits")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	rows, err := s.DB.QueryContext(ctx, `SELECT id, exit_node_id, owner_user_id FROM exits WHERE kind = 'node' AND exit_node_id IS NOT NULL ORDER BY id`)
	if err != nil {
		return err
	}
	groups := map[exitNodeDupKey][]exitNodeDupRow{}
	var order []exitNodeDupKey
	hasDuplicates := false
	for rows.Next() {
		var r exitNodeDupRow
		if scanErr := rows.Scan(&r.exitID, &r.exitNodeID, &r.ownerID); scanErr != nil {
			rows.Close()
			return scanErr
		}
		key := exitNodeDupKey{
			hasOwner:   r.ownerID.Valid,
			ownerID:    r.ownerID.Int64,
			exitNodeID: r.exitNodeID,
		}
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], r)
		if len(groups[key]) > 1 {
			hasDuplicates = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if !hasDuplicates {
		return nil
	}

	nodesExists, err := tableExists(ctx, s.DB, s.Driver, "nodes")
	if err != nil {
		return err
	}
	chainsExists, err := tableExists(ctx, s.DB, s.Driver, "chains")
	if err != nil {
		return err
	}
	routesExists, err := tableExists(ctx, s.DB, s.Driver, "routes")
	if err != nil {
		return err
	}

	var dupDetails []string
	for _, key := range order {
		items := groups[key]
		if len(items) < 2 {
			continue
		}
		for _, item := range items {
			nodeRefs, err := s.countExitTableRefs(ctx, "nodes", nodesExists, item.exitID)
			if err != nil {
				return err
			}
			chainRefs, err := s.countExitTableRefs(ctx, "chains", chainsExists, item.exitID)
			if err != nil {
				return err
			}
			routeRefs, err := s.countExitTableRefs(ctx, "routes", routesExists, item.exitID)
			if err != nil {
				return err
			}
			ownerText := "NULL"
			if item.ownerID.Valid {
				ownerText = fmt.Sprintf("%d", item.ownerID.Int64)
			}
			dupDetails = append(dupDetails, fmt.Sprintf(
				"exit_id=%d exit_node_id=%d owner_user_id=%s refs={nodes:%d,chains:%d,routes:%d}",
				item.exitID, item.exitNodeID, ownerText, nodeRefs, chainRefs, routeRefs,
			))
		}
	}
	if len(dupDetails) > 0 {
		return fmt.Errorf("duplicate kind='node' exits prevent unique constraint creation: [%s]", strings.Join(dupDetails, "; "))
	}
	return nil
}

func (s *Store) countExitTableRefs(ctx context.Context, table string, exists bool, exitID int64) (int, error) {
	if !exists {
		return 0, nil
	}
	var count int
	var query string
	switch table {
	case "nodes":
		query = `SELECT COUNT(*) FROM nodes WHERE exit_id = ` + sqlPlaceholder(s.Driver, 1)
	case "chains":
		query = `SELECT COUNT(*) FROM chains WHERE exit_id = ` + sqlPlaceholder(s.Driver, 1)
	case "routes":
		query = `SELECT COUNT(*) FROM routes WHERE exit_id = ` + sqlPlaceholder(s.Driver, 1)
	default:
		return 0, fmt.Errorf("unexpected exit reference table %q", table)
	}
	if err := s.DB.QueryRowContext(ctx, query, exitID).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// migrateExitConstraints 在建立 kind='node' 部分唯一索引前再次检查是否存在重复记录，随后创建部分唯一索引。
func (s *Store) migrateExitConstraints(ctx context.Context) error {
	if err := s.checkExitConstraints(ctx); err != nil {
		return err
	}

	for _, stmt := range exitPartialUniqueIndexes {
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

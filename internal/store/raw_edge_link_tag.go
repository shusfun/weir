package store

import (
	"context"
	"fmt"
)

const edgeLinkTagPartialUniqueIndex = `CREATE UNIQUE INDEX IF NOT EXISTS links_edge_link_tag_unique ON links (edge_link_tag) WHERE edge_link_tag IS NOT NULL AND edge_link_tag != ''`

// migrateEdgeLinkTags 在事务中以纯 Go 为存量 NULL 或空 edge_link_tag 的 Link 回填 32-hex 随机标签
// （严格保留原 Link.Token 不变），并建立非空部分唯一索引（冲突时直接报错，绝不轮换 Link.Token）。
func (s *Store) migrateEdgeLinkTags(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT id FROM links WHERE edge_link_tag IS NULL OR edge_link_tag = '' ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr != nil {
			rows.Close()
			return scanErr
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if len(ids) > 0 {
		updQuery := `UPDATE links SET edge_link_tag = ? WHERE id = ?`
		if s.Driver == DriverPostgres {
			updQuery = `UPDATE links SET edge_link_tag = $1 WHERE id = $2`
		}
		for _, id := range ids {
			tag, tagErr := newEdgeLinkTag()
			if tagErr != nil {
				return tagErr
			}
			if _, execErr := tx.ExecContext(ctx, updQuery, tag, id); execErr != nil {
				return fmt.Errorf("backfill edge_link_tag for link %d: %w", id, execErr)
			}
		}
	}

	if _, err := tx.ExecContext(ctx, edgeLinkTagPartialUniqueIndex); err != nil {
		return err
	}
	return tx.Commit()
}

package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/packages/contracts"
)

// 本文件承载 v0.1.45 -> v0.1.48 升级所需的历史结构清理与数据回填：
// 1. 跨 SQLite / PostgreSQL 查询系统目录探测已从 Ent schema 移除的历史列（edge_entry_id、edge_pools.entries、edge_pools.shadow_min_users）；
// 2. 在 Atlas 重建唯一索引前合并重复 rate_samples 与清理重复 edge 凭据，在 Atlas 建表后回填 edge_candidates、复制 shadow_min_users 到 min_users，并删除遗留索引、旧列与 scout probe secret 残留行。
// Ent 模型与 Atlas 默认保留旧列的策略均无法表达上述操作，故按仓库约定集中在本 raw SQL 文件中。

const upgradeSQLBatchSize = 500

type sqlQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func tableExists(ctx context.Context, q sqlQuerier, driver, table string) (bool, error) {
	var exists bool
	var err error
	if driver == DriverPostgres {
		err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1)`, table).Scan(&exists)
	} else {
		err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)`, table).Scan(&exists)
	}
	return exists, err
}

func columnExists(ctx context.Context, q sqlQuerier, driver, table, column string) (bool, error) {
	var exists bool
	var err error
	if driver == DriverPostgres {
		err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)`, table, column).Scan(&exists)
	} else {
		err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name = ?)`, table, column).Scan(&exists)
	}
	return exists, err
}

func sqlPlaceholder(driver string, pos int) string {
	if driver == DriverPostgres {
		return fmt.Sprintf("$%d", pos)
	}
	return "?"
}

func sqlPlaceholders(driver string, start, count int) string {
	parts := make([]string, count)
	for i := 0; i < count; i++ {
		parts[i] = sqlPlaceholder(driver, start+i)
	}
	return strings.Join(parts, ",")
}

func execInt64Batches(ctx context.Context, tx *sql.Tx, driver string, ids []int64, buildSQL func(inClause string) string) error {
	for start := 0; start < len(ids); start += upgradeSQLBatchSize {
		end := start + upgradeSQLBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		query := buildSQL(sqlPlaceholders(driver, 1, len(batch)))
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func quoteSQLIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

func dropColumnIndexes(ctx context.Context, tx *sql.Tx, driver, table, column string) error {
	var indexNames []string
	if driver == DriverPostgres {
		rows, err := tx.QueryContext(ctx, `
			SELECT i.relname
			FROM pg_index ix
			JOIN pg_class t ON t.oid = ix.indrelid
			JOIN pg_namespace ns ON ns.oid = t.relnamespace
			JOIN pg_class i ON i.oid = ix.indexrelid
			JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = ANY(ix.indkey)
			WHERE ns.nspname = current_schema()
			  AND t.relname = $1
			  AND a.attname = $2
			  AND NOT ix.indisprimary
			  AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = ix.indexrelid)
			ORDER BY i.relname`, table, column)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if scanErr := rows.Scan(&name); scanErr != nil {
				rows.Close()
				return scanErr
			}
			indexNames = append(indexNames, name)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	} else {
		rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_index_list(?) WHERE origin = 'c'`, table)
		if err != nil {
			return err
		}
		var candidates []string
		for rows.Next() {
			var name string
			if scanErr := rows.Scan(&name); scanErr != nil {
				rows.Close()
				return scanErr
			}
			candidates = append(candidates, name)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		for _, name := range candidates {
			var hasCol bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pragma_index_info(?) WHERE name = ?)`, name, column).Scan(&hasCol); err != nil {
				return err
			}
			if hasCol {
				indexNames = append(indexNames, name)
			}
		}
	}

	for _, name := range indexNames {
		if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS `+quoteSQLIdent(name)); err != nil {
			return fmt.Errorf("drop index %s on %s.%s: %w", name, table, column, err)
		}
	}
	return nil
}

type rateSampleDupKey struct {
	userID  int64
	nodeID  int64
	chainID int64
	atKey   string
}

type rateSampleDupRow struct {
	id      int64
	key     rateSampleDupKey
	bytes   int64
	seconds float64
}

func normalizeAtKey(v any) string {
	switch tv := v.(type) {
	case time.Time:
		return tv.UTC().Format(time.RFC3339Nano)
	case []byte:
		return parseAtStringKey(string(tv))
	case string:
		return parseAtStringKey(tv)
	default:
		return fmt.Sprint(tv)
	}
}

func parseAtStringKey(raw string) string {
	s := strings.TrimSpace(raw)
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05.999999999 -0700",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339Nano)
		}
	}
	return raw
}

// migrateRateSampleDedup 在 Atlas 重建 4 列唯一索引 (user_id, node_id, chain_id, at) 前合并冲突分钟采样，
// 保留每组最小 id 并累加 bytes 与 seconds；无重复时 0-op 幂等。
func (s *Store) migrateRateSampleDedup(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	exists, err := tableExists(ctx, tx, s.Driver, "rate_samples")
	if err != nil {
		return err
	}
	if !exists {
		return tx.Commit()
	}

	dupQuery := `
		SELECT r.id, r.user_id, r.node_id, r.chain_id, r.at, r.bytes, r.seconds
		FROM rate_samples r
		INNER JOIN (
			SELECT user_id, node_id, chain_id
			FROM rate_samples
			GROUP BY user_id, node_id, chain_id
			HAVING COUNT(*) > 1
		) d ON r.user_id = d.user_id AND r.node_id = d.node_id AND r.chain_id = d.chain_id
		ORDER BY r.user_id ASC, r.node_id ASC, r.chain_id ASC, r.id ASC`
	if s.Driver == DriverPostgres {
		dupQuery = `
		SELECT r.id, r.user_id, r.node_id, r.chain_id, r.at, r.bytes, r.seconds
		FROM rate_samples r
		INNER JOIN (
			SELECT user_id, node_id, chain_id, at
			FROM rate_samples
			GROUP BY user_id, node_id, chain_id, at
			HAVING COUNT(*) > 1
		) d ON r.user_id = d.user_id AND r.node_id = d.node_id AND r.chain_id = d.chain_id AND r.at = d.at
		ORDER BY r.user_id ASC, r.node_id ASC, r.chain_id ASC, r.id ASC`
	}

	rows, err := tx.QueryContext(ctx, dupQuery)
	if err != nil {
		return err
	}

	groups := map[rateSampleDupKey][]rateSampleDupRow{}
	var order []rateSampleDupKey
	for rows.Next() {
		var (
			r       rateSampleDupRow
			atRaw   any
			bytes   sql.NullInt64
			seconds sql.NullFloat64
		)
		if scanErr := rows.Scan(&r.id, &r.key.userID, &r.key.nodeID, &r.key.chainID, &atRaw, &bytes, &seconds); scanErr != nil {
			rows.Close()
			return scanErr
		}
		r.key.atKey = normalizeAtKey(atRaw)
		r.bytes = bytes.Int64
		r.seconds = seconds.Float64
		if _, seen := groups[r.key]; !seen {
			order = append(order, r.key)
		}
		groups[r.key] = append(groups[r.key], r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if len(order) == 0 {
		return tx.Commit()
	}

	updQuery := `UPDATE rate_samples SET bytes = ?, seconds = ? WHERE id = ?`
	if s.Driver == DriverPostgres {
		updQuery = `UPDATE rate_samples SET bytes = $1, seconds = $2 WHERE id = $3`
	}

	var deleteIDs []int64
	for _, key := range order {
		items := groups[key]
		if len(items) < 2 {
			continue
		}
		keepID := items[0].id
		var totalBytes int64
		var totalSeconds float64
		for i, item := range items {
			if item.bytes < 0 {
				return fmt.Errorf("negative bytes %d in rate_samples row %d", item.bytes, item.id)
			}
			if item.bytes > math.MaxInt64-totalBytes {
				return fmt.Errorf("bytes overflow merging rate_samples group %+v at row %d", key, item.id)
			}
			if math.IsNaN(item.seconds) || math.IsInf(item.seconds, 0) || item.seconds < 0 {
				return fmt.Errorf("invalid seconds %v in rate_samples row %d", item.seconds, item.id)
			}
			totalBytes += item.bytes
			totalSeconds += item.seconds
			if math.IsNaN(totalSeconds) || math.IsInf(totalSeconds, 0) {
				return fmt.Errorf("seconds overflow merging rate_samples group %+v at row %d", key, item.id)
			}
			if i > 0 {
				deleteIDs = append(deleteIDs, item.id)
			}
		}
		if _, err := tx.ExecContext(ctx, updQuery, totalBytes, totalSeconds, keepID); err != nil {
			return fmt.Errorf("merge rate_samples row %d: %w", keepID, err)
		}
	}

	if len(deleteIDs) > 0 {
		if err := execInt64Batches(ctx, tx, s.Driver, deleteIDs, func(inClause string) string {
			return `DELETE FROM rate_samples WHERE id IN (` + inClause + `)`
		}); err != nil {
			return fmt.Errorf("delete duplicate rate_samples: %w", err)
		}
	}

	return tx.Commit()
}

type credDedupKey struct {
	nodeID  int64
	linkID  sql.NullInt64
	chainID sql.NullInt64
	userID  sql.NullInt64
}

type credDedupRow struct {
	id          int64
	key         credDedupKey
	edgeEntryID sql.NullString
}

func normalizeNullInt64(v sql.NullInt64) sql.NullInt64 {
	if !v.Valid {
		return sql.NullInt64{}
	}
	return v
}

// migrateLegacyEdgeCredentials 在删除 edge_entry_id 前按 (node_id, link_id, chain_id, user_id) 去重非内部主凭据，
// 优先保留已有基础凭据（edge_entry_id 为空或 NULL），纯 edge-only 组则保留最小 id 并置空 edge_entry_id，
// 同时删除指向被删行的探测子凭据，绝不触碰 internal=true 凭据。
func (s *Store) migrateLegacyEdgeCredentials(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	exists, err := tableExists(ctx, tx, s.Driver, "credentials")
	if err != nil {
		return err
	}
	if !exists {
		return tx.Commit()
	}
	hasEdgeCol, err := columnExists(ctx, tx, s.Driver, "credentials", "edge_entry_id")
	if err != nil {
		return err
	}
	if !hasEdgeCol {
		return tx.Commit()
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT id, node_id, link_id, chain_id, user_id, edge_entry_id
		FROM credentials
		WHERE internal = false AND probe_parent_id IS NULL
		ORDER BY id ASC`)
	if err != nil {
		return err
	}

	groups := map[credDedupKey][]credDedupRow{}
	var order []credDedupKey
	for rows.Next() {
		var r credDedupRow
		if scanErr := rows.Scan(&r.id, &r.key.nodeID, &r.key.linkID, &r.key.chainID, &r.key.userID, &r.edgeEntryID); scanErr != nil {
			rows.Close()
			return scanErr
		}
		r.key.linkID = normalizeNullInt64(r.key.linkID)
		r.key.chainID = normalizeNullInt64(r.key.chainID)
		r.key.userID = normalizeNullInt64(r.key.userID)
		if _, seen := groups[r.key]; !seen {
			order = append(order, r.key)
		}
		groups[r.key] = append(groups[r.key], r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	var deleteIDs, clearEdgeIDs []int64
	for _, key := range order {
		items := groups[key]
		keepIdx := -1
		for i, item := range items {
			if !item.edgeEntryID.Valid || strings.TrimSpace(item.edgeEntryID.String) == "" {
				keepIdx = i
				break
			}
		}
		if keepIdx < 0 {
			keepIdx = 0
		}
		keep := items[keepIdx]
		if keep.edgeEntryID.Valid {
			clearEdgeIDs = append(clearEdgeIDs, keep.id)
		}
		for i, item := range items {
			if i != keepIdx {
				deleteIDs = append(deleteIDs, item.id)
			}
		}
	}

	if len(deleteIDs) > 0 {
		if err := execInt64Batches(ctx, tx, s.Driver, deleteIDs, func(inClause string) string {
			return `DELETE FROM credentials WHERE internal = false AND probe_parent_id IN (` + inClause + `)`
		}); err != nil {
			return fmt.Errorf("delete child probe credentials: %w", err)
		}
		if err := execInt64Batches(ctx, tx, s.Driver, deleteIDs, func(inClause string) string {
			return `DELETE FROM credentials WHERE internal = false AND id IN (` + inClause + `)`
		}); err != nil {
			return fmt.Errorf("delete duplicate edge credentials: %w", err)
		}
	}

	if len(clearEdgeIDs) > 0 {
		if err := execInt64Batches(ctx, tx, s.Driver, clearEdgeIDs, func(inClause string) string {
			return `UPDATE credentials SET edge_entry_id = NULL WHERE internal = false AND id IN (` + inClause + `)`
		}); err != nil {
			return fmt.Errorf("clear edge_entry_id on kept credentials: %w", err)
		}
	}

	return tx.Commit()
}

type legacyEdgePoolEntry struct {
	ID      string `json:"id"`
	Addr    string `json:"addr"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

type legacyEdgePoolRow struct {
	id      int64
	entries sql.NullString
}

func newEdgeCandidateCode(existing map[string]bool) (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		var raw [4]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		code := hex.EncodeToString(raw[:])
		if !existing[code] {
			return code, nil
		}
	}
	return "", fmt.Errorf("edge_candidate_code_exhausted")
}

func trimMaxRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for idx := range s {
		if n == max {
			return s[:idx]
		}
		n++
	}
	return s
}

// migrateLegacyEdgePoolEntriesAndDropCols 在 Atlas 建好 edge_candidates 后回填 v0.1.45 edge_pools.entries，
// 并安全清理旧列及其关联索引（edge_pools.entries、credentials.edge_entry_id、rate_samples.edge_entry_id）。
func (s *Store) migrateLegacyEdgePoolEntriesAndDropCols(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := s.migrateLegacyEdgePoolEntriesTx(ctx, tx); err != nil {
		return err
	}

	credExists, err := tableExists(ctx, tx, s.Driver, "credentials")
	if err != nil {
		return err
	}
	if credExists {
		hasCredEdgeCol, err := columnExists(ctx, tx, s.Driver, "credentials", "edge_entry_id")
		if err != nil {
			return err
		}
		if hasCredEdgeCol {
			if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS credential_node_id_edge_entry_id`); err != nil {
				return fmt.Errorf("drop credential_node_id_edge_entry_id: %w", err)
			}
			if err := dropColumnIndexes(ctx, tx, s.Driver, "credentials", "edge_entry_id"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `ALTER TABLE credentials DROP COLUMN edge_entry_id`); err != nil {
				return fmt.Errorf("drop credentials.edge_entry_id: %w", err)
			}
		}
	}

	rsExists, err := tableExists(ctx, tx, s.Driver, "rate_samples")
	if err != nil {
		return err
	}
	if rsExists {
		hasRateEdgeCol, err := columnExists(ctx, tx, s.Driver, "rate_samples", "edge_entry_id")
		if err != nil {
			return err
		}
		if hasRateEdgeCol {
			if err := dropColumnIndexes(ctx, tx, s.Driver, "rate_samples", "edge_entry_id"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `ALTER TABLE rate_samples DROP COLUMN edge_entry_id`); err != nil {
				return fmt.Errorf("drop rate_samples.edge_entry_id: %w", err)
			}
		}
	}

	return tx.Commit()
}

func (s *Store) migrateLegacyEdgePoolEntriesTx(ctx context.Context, tx *sql.Tx) error {
	poolsExist, err := tableExists(ctx, tx, s.Driver, "edge_pools")
	if err != nil {
		return err
	}
	if !poolsExist {
		return nil
	}
	hasEntriesCol, err := columnExists(ctx, tx, s.Driver, "edge_pools", "entries")
	if err != nil {
		return err
	}
	if !hasEntriesCol {
		return nil
	}

	poolRows, err := tx.QueryContext(ctx, `SELECT id, entries FROM edge_pools ORDER BY id ASC`)
	if err != nil {
		return err
	}
	var pools []legacyEdgePoolRow
	for poolRows.Next() {
		var p legacyEdgePoolRow
		if scanErr := poolRows.Scan(&p.id, &p.entries); scanErr != nil {
			poolRows.Close()
			return scanErr
		}
		pools = append(pools, p)
	}
	if err := poolRows.Err(); err != nil {
		poolRows.Close()
		return err
	}
	poolRows.Close()

	if len(pools) > 0 {
		existingAddrs := map[int64]map[string]bool{}
		existingCodes := map[int64]map[string]bool{}

		candRows, err := tx.QueryContext(ctx, `SELECT pool_id, addr, code FROM edge_candidates`)
		if err != nil {
			return err
		}
		for candRows.Next() {
			var poolID int64
			var addr, code string
			if scanErr := candRows.Scan(&poolID, &addr, &code); scanErr != nil {
				candRows.Close()
				return scanErr
			}
			if existingAddrs[poolID] == nil {
				existingAddrs[poolID] = map[string]bool{}
			}
			if existingCodes[poolID] == nil {
				existingCodes[poolID] = map[string]bool{}
			}
			if norm := contracts.NormalizeEdgeAddr(addr); norm != "" {
				existingAddrs[poolID][norm] = true
			}
			existingAddrs[poolID][strings.TrimSpace(addr)] = true
			existingCodes[poolID][code] = true
		}
		if err := candRows.Err(); err != nil {
			candRows.Close()
			return err
		}
		candRows.Close()

		insertSQL := `INSERT INTO edge_candidates (pool_id, code, addr, label, state, source, colo_hint, priority, quarantine_count, state_reason, created_at, updated_at) VALUES (` + sqlPlaceholders(s.Driver, 1, 12) + `)`
		now := time.Now().UTC()

		for _, p := range pools {
			if !p.entries.Valid {
				continue
			}
			trimmed := strings.TrimSpace(p.entries.String)
			if trimmed == "" || trimmed == "null" {
				continue
			}
			var entries []legacyEdgePoolEntry
			if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
				return fmt.Errorf("parse legacy edge_pools.entries for pool %d: %w", p.id, err)
			}
			if existingAddrs[p.id] == nil {
				existingAddrs[p.id] = map[string]bool{}
			}
			if existingCodes[p.id] == nil {
				existingCodes[p.id] = map[string]bool{}
			}
			for idx, entry := range entries {
				addr := contracts.NormalizeEdgeAddr(entry.Addr)
				if addr == "" || existingAddrs[p.id][addr] {
					continue
				}
				code, err := newEdgeCandidateCode(existingCodes[p.id])
				if err != nil {
					return err
				}
				state := "proposed"
				if entry.Enabled {
					state = "active"
				}
				label := strings.TrimSpace(entry.Label)
				if label == "" {
					label = addr
				}
				label = trimMaxRunes(label, 100)
				if _, err := tx.ExecContext(ctx, insertSQL,
					p.id, code, addr, label, state, "migration", "", idx, 0, "", now, now,
				); err != nil {
					return fmt.Errorf("backfill edge_candidate %q for pool %d: %w", addr, p.id, err)
				}
				existingAddrs[p.id][addr] = true
				existingCodes[p.id][code] = true
			}
		}
	}

	if err := dropColumnIndexes(ctx, tx, s.Driver, "edge_pools", "entries"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE edge_pools DROP COLUMN entries`); err != nil {
		return fmt.Errorf("drop edge_pools.entries: %w", err)
	}
	return nil
}

// migrateEdgeV0148Upgrade 在 Atlas 阶段后将 edge_pools.shadow_min_users 的合法值复制到 min_users 并删除旧列
// （SQLite 重建表结构与 Atlas 对齐，防止二次启动重复重建），并清理遗留的 scout probe secret 资源行。
func (s *Store) migrateEdgeV0148Upgrade(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	poolsExist, err := tableExists(ctx, tx, s.Driver, "edge_pools")
	if err != nil {
		return err
	}
	if poolsExist {
		hasShadowMinUsers, err := columnExists(ctx, tx, s.Driver, "edge_pools", "shadow_min_users")
		if err != nil {
			return err
		}
		if hasShadowMinUsers {
			if _, err := tx.ExecContext(ctx, `UPDATE edge_pools SET min_users = shadow_min_users WHERE shadow_min_users IS NOT NULL AND shadow_min_users >= 1 AND shadow_min_users <= 100`); err != nil {
				return fmt.Errorf("copy edge_pools.shadow_min_users to min_users: %w", err)
			}
			if err := dropColumnIndexes(ctx, tx, s.Driver, "edge_pools", "shadow_min_users"); err != nil {
				return err
			}
			if s.Driver == DriverPostgres {
				if _, err := tx.ExecContext(ctx, `ALTER TABLE edge_pools DROP COLUMN shadow_min_users`); err != nil {
					return fmt.Errorf("drop edge_pools.shadow_min_users: %w", err)
				}
			} else {
				sqliteRebuild := []string{
					`CREATE TABLE edge_pools_v0148_tmp (
						id integer NOT NULL PRIMARY KEY AUTOINCREMENT,
						name text NOT NULL,
						revision integer NOT NULL DEFAULT 1,
						position integer NOT NULL DEFAULT 0,
						top_k integer NOT NULL DEFAULT 3,
						explore_ratio_pct integer NOT NULL DEFAULT 10,
						min_users integer NOT NULL DEFAULT 3,
						min_goodput_bps integer NOT NULL DEFAULT 0,
						auto_adopt_probed bool NOT NULL DEFAULT false,
						auto_promote bool NOT NULL DEFAULT true,
						auto_quarantine bool NOT NULL DEFAULT true,
						created_at datetime NOT NULL,
						updated_at datetime NOT NULL
					)`,
					`INSERT INTO edge_pools_v0148_tmp (id, name, revision, position, top_k, explore_ratio_pct, min_users, min_goodput_bps, auto_adopt_probed, auto_promote, auto_quarantine, created_at, updated_at) SELECT id, name, revision, position, top_k, explore_ratio_pct, min_users, min_goodput_bps, auto_adopt_probed, auto_promote, auto_quarantine, created_at, updated_at FROM edge_pools`,
					`DROP TABLE edge_pools`,
					`ALTER TABLE edge_pools_v0148_tmp RENAME TO edge_pools`,
					`CREATE UNIQUE INDEX IF NOT EXISTS edge_pools_name_key ON edge_pools (name)`,
				}
				for _, q := range sqliteRebuild {
					if _, err := tx.ExecContext(ctx, q); err != nil {
						return fmt.Errorf("rebuild sqlite edge_pools without shadow_min_users: %w", err)
					}
				}
			}
		}
	}

	resExist, err := tableExists(ctx, tx, s.Driver, "resources")
	if err != nil {
		return err
	}
	if resExist {
		if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE kind IN ('scout-probe-secret', 'scout_probe_secret')`); err != nil {
			return fmt.Errorf("delete legacy scout probe secrets: %w", err)
		}
	}

	return tx.Commit()
}

// migrateEdgeCandidatePortIndex 在 Atlas 添加 EdgeCandidate.port 与复合唯一索引 (pool_id, addr, port) 之前，
// 移除旧的 (pool_id, addr) 唯一索引或约束，保证同 IP 多端口候选举平滑升级。
func (s *Store) migrateEdgeCandidatePortIndex(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	exists, err := tableExists(ctx, tx, s.Driver, "edge_candidates")
	if err != nil {
		return err
	}
	if !exists {
		return tx.Commit()
	}
	hasPort, err := columnExists(ctx, tx, s.Driver, "edge_candidates", "port")
	if err != nil {
		return err
	}
	if hasPort {
		return tx.Commit()
	}

	if s.Driver == DriverPostgres {
		rows, err := tx.QueryContext(ctx, `
			SELECT c.conname
			FROM pg_constraint c
			JOIN pg_class t ON t.oid = c.conrelid
			JOIN pg_namespace ns ON ns.oid = t.relnamespace
			JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = ANY(c.conkey)
			WHERE ns.nspname = current_schema()
			  AND t.relname = 'edge_candidates'
			  AND c.contype = 'u'
			  AND a.attname = 'addr'
			ORDER BY c.conname`)
		if err != nil {
			return err
		}
		var cons []string
		for rows.Next() {
			var name string
			if scanErr := rows.Scan(&name); scanErr != nil {
				rows.Close()
				return scanErr
			}
			cons = append(cons, name)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, cname := range cons {
			if _, err := tx.ExecContext(ctx, `ALTER TABLE edge_candidates DROP CONSTRAINT IF EXISTS `+quoteSQLIdent(cname)); err != nil {
				return fmt.Errorf("drop constraint %s on edge_candidates: %w", cname, err)
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS edgecandidate_pool_id_addr`); err != nil {
		return fmt.Errorf("drop edgecandidate_pool_id_addr: %w", err)
	}
	if err := dropColumnIndexes(ctx, tx, s.Driver, "edge_candidates", "addr"); err != nil {
		return err
	}
	return tx.Commit()
}

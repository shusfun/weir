package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// 变更类型：契约型定向数据迁移（将存量 JSON 中的 ProxyGroupSelector.exit_id 单字段转为 exit_ids 数组并移除旧 exit_id 键）。
// 权威来源：users.proxy_policy.groups[].selector 与 proxy_group_versions.snapshot.selector。
// 查询方式：一次性全表扫描非空 JSON 行，按主键回写实际发生变更的行；不新增索引。
// 保留期限：原地升级现有配置与版本快照，随所属用户与版本行生命周期保留。
// 旧数据：若 selector 含正整数 exit_id 且 exit_ids 缺失或为空，转换为 exit_ids: [N] 并删除 exit_id 键；
// 若已无 exit_id 键则不修改、零 UPDATE 写入（幂等）；表或列不存在时跳过。
// 关联决策：ADR 0099（动态选择器组支持绑定 1–N 个固定落地，按用户轮转主用出口，彻底移除 exit_id 单字段）。

const selectorExitIDsMigrationLockKey int64 = 7195202902

func migrateSelectorExitIDs(ctx context.Context, db *sql.DB, driver string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if driver == DriverPostgres {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock("+strconv.FormatInt(selectorExitIDsMigrationLockKey, 10)+")"); err != nil {
			return err
		}
	}

	if err = migrateUsersProxyPolicySelectorExitIDs(ctx, tx, driver); err != nil {
		return err
	}
	if err = migrateProxyGroupVersionsSelectorExitIDs(ctx, tx, driver); err != nil {
		return err
	}
	return tx.Commit()
}

type selectorJSONUpdate struct {
	id      int
	payload string
}

func migrateUsersProxyPolicySelectorExitIDs(ctx context.Context, tx *sql.Tx, driver string) error {
	hasTable, err := tableExists(ctx, tx, driver, "users")
	if err != nil || !hasTable {
		return err
	}
	hasCol, err := columnExists(ctx, tx, driver, "users", "proxy_policy")
	if err != nil || !hasCol {
		return err
	}

	rows, err := tx.QueryContext(ctx, "SELECT id, proxy_policy FROM users WHERE proxy_policy IS NOT NULL")
	if err != nil {
		return fmt.Errorf("read users.proxy_policy: %w", err)
	}
	var updates []selectorJSONUpdate
	for rows.Next() {
		var id int
		var raw any
		if scanErr := rows.Scan(&id, &raw); scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan users.proxy_policy: %w", scanErr)
		}
		doc, ok, decErr := decodeJSONObjectUseNumber(raw)
		if decErr != nil {
			rows.Close()
			return fmt.Errorf("decode users.proxy_policy (id=%d): %w", id, decErr)
		}
		if !ok {
			continue
		}
		groups, ok := doc["groups"].([]any)
		if !ok {
			continue
		}
		changed := false
		for _, item := range groups {
			g, ok := item.(map[string]any)
			if !ok {
				continue
			}
			sel, ok := g["selector"].(map[string]any)
			if !ok {
				continue
			}
			if migrateSelectorMap(sel) {
				changed = true
			}
		}
		if !changed {
			continue
		}
		payload, mErr := json.Marshal(doc)
		if mErr != nil {
			rows.Close()
			return fmt.Errorf("encode users.proxy_policy (id=%d): %w", id, mErr)
		}
		updates = append(updates, selectorJSONUpdate{id: id, payload: string(payload)})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if len(updates) == 0 {
		return nil
	}
	updQuery := "UPDATE users SET proxy_policy = " + sqlPlaceholder(driver, 1) + " WHERE id = " + sqlPlaceholder(driver, 2)
	for _, u := range updates {
		if _, err = tx.ExecContext(ctx, updQuery, u.payload, u.id); err != nil {
			return fmt.Errorf("update users.proxy_policy (id=%d): %w", u.id, err)
		}
	}
	return nil
}

func migrateProxyGroupVersionsSelectorExitIDs(ctx context.Context, tx *sql.Tx, driver string) error {
	hasTable, err := tableExists(ctx, tx, driver, "proxy_group_versions")
	if err != nil || !hasTable {
		return err
	}
	hasCol, err := columnExists(ctx, tx, driver, "proxy_group_versions", "snapshot")
	if err != nil || !hasCol {
		return err
	}

	rows, err := tx.QueryContext(ctx, "SELECT id, snapshot FROM proxy_group_versions WHERE snapshot IS NOT NULL")
	if err != nil {
		return fmt.Errorf("read proxy_group_versions.snapshot: %w", err)
	}
	var updates []selectorJSONUpdate
	for rows.Next() {
		var id int
		var raw any
		if scanErr := rows.Scan(&id, &raw); scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan proxy_group_versions.snapshot: %w", scanErr)
		}
		doc, ok, decErr := decodeJSONObjectUseNumber(raw)
		if decErr != nil {
			rows.Close()
			return fmt.Errorf("decode proxy_group_versions.snapshot (id=%d): %w", id, decErr)
		}
		if !ok {
			continue
		}
		sel, ok := doc["selector"].(map[string]any)
		if !ok || !migrateSelectorMap(sel) {
			continue
		}
		payload, mErr := json.Marshal(doc)
		if mErr != nil {
			rows.Close()
			return fmt.Errorf("encode proxy_group_versions.snapshot (id=%d): %w", id, mErr)
		}
		updates = append(updates, selectorJSONUpdate{id: id, payload: string(payload)})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if len(updates) == 0 {
		return nil
	}
	updQuery := "UPDATE proxy_group_versions SET snapshot = " + sqlPlaceholder(driver, 1) + " WHERE id = " + sqlPlaceholder(driver, 2)
	for _, u := range updates {
		if _, err = tx.ExecContext(ctx, updQuery, u.payload, u.id); err != nil {
			return fmt.Errorf("update proxy_group_versions.snapshot (id=%d): %w", u.id, err)
		}
	}
	return nil
}

func decodeJSONObjectUseNumber(raw any) (map[string]any, bool, error) {
	text, ok := rawJSONBytes(raw)
	if !ok {
		return nil, false, nil
	}
	trimmed := bytes.TrimSpace(text)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, false, err
	}
	if doc == nil {
		return nil, false, nil
	}
	return doc, true, nil
}

func migrateSelectorMap(sel map[string]any) bool {
	rawExitID, hasLegacy := sel["exit_id"]
	if !hasLegacy {
		return false
	}
	if isEmptyExitIDs(sel["exit_ids"]) {
		if n, ok := positiveIntFromJSON(rawExitID); ok {
			sel["exit_ids"] = []int{n}
		}
	}
	delete(sel, "exit_id")
	return true
}

func isEmptyExitIDs(v any) bool {
	if v == nil {
		return true
	}
	list, ok := v.([]any)
	return ok && len(list) == 0
}

func positiveIntFromJSON(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		parsed, err := strconv.ParseInt(n.String(), 10, 64)
		if err != nil || parsed <= 0 || parsed > math.MaxInt {
			return 0, false
		}
		return int(parsed), true
	case float64:
		if n <= 0 || math.Trunc(n) != n || n > float64(math.MaxInt) {
			return 0, false
		}
		return int(n), true
	case int:
		return n, n > 0
	case int64:
		if n <= 0 || n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

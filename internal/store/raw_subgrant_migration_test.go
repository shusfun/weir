package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestMigrateSubGrantsToCatalogGrants(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 构造旧版 schema 与夹具数据：仅测试文件内允许用 raw SQL 造旧表。
	setup := []string{
		`CREATE TABLE resources (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, key TEXT NOT NULL, owner_id INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE UNIQUE INDEX resources_kind_key ON resources (kind, key)`,
		`CREATE TABLE sub_nodes (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE sub_profiles (id INTEGER PRIMARY KEY, enabled INTEGER NOT NULL DEFAULT 1, expires_at TEXT, all_sources INTEGER NOT NULL DEFAULT 0, source_ids TEXT, node_ids TEXT, members TEXT)`,
		`CREATE TABLE sub_grants (id INTEGER PRIMARY KEY AUTOINCREMENT, profile_id INTEGER NOT NULL, user_id INTEGER NOT NULL, token TEXT NOT NULL UNIQUE)`,
		`INSERT INTO resources (id, kind, key, owner_id, data, created_at) VALUES (10, 'catalog-source-node', '1:a', 1, '{}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO resources (id, kind, key, owner_id, data, created_at) VALUES (11, 'catalog-source-node', '2:b', 2, '{}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO resources (id, kind, key, owner_id, data, created_at) VALUES (12, 'catalog-source-node', '3:c', 3, '{}', '2026-01-01T00:00:00Z')`,
		// 用户 2 已有 catalog-grants 行，含 extra 字段与 manual:99
		`INSERT INTO resources (kind, key, owner_id, data, created_at) VALUES ('catalog-grants', '2', 2, '{"refs":["manual:99","source:10"],"trace_id":"keep-me"}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO sub_nodes (id, name) VALUES (101, 'm1'), (102, 'm2')`,
	}
	for _, stmt := range setup {
		if _, err = db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	future := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	past := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)

	// profile 1: 启用未过期，members 引用 source 1、manual 101、子 profile 2
	// profile 2: 启用未过期，使用旧字段 source_ids=[2]
	// profile 3: 已停用（不应并入）
	// profile 4: 已过期（不应并入）
	// profile 5: 启用且 all_sources=true（含所有 catalog source 与所有 sub_nodes）
	// profile 6: 自环（不应死循环）
	inserts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO sub_profiles (id, enabled, expires_at, all_sources, source_ids, node_ids, members) VALUES (1, 1, ?, 0, NULL, NULL, '[{"kind":"source","id":1},{"kind":"node","id":101},{"kind":"profile","id":2}]')`, []any{future}},
		{`INSERT INTO sub_profiles (id, enabled, expires_at, all_sources, source_ids, node_ids, members) VALUES (2, 1, NULL, 0, '[2]', '[]', NULL)`, nil},
		{`INSERT INTO sub_profiles (id, enabled, expires_at, all_sources, source_ids, node_ids, members) VALUES (3, 0, NULL, 0, '[3]', '[102]', NULL)`, nil},
		{`INSERT INTO sub_profiles (id, enabled, expires_at, all_sources, source_ids, node_ids, members) VALUES (4, 1, ?, 0, '[3]', '[102]', NULL)`, []any{past}},
		{`INSERT INTO sub_profiles (id, enabled, expires_at, all_sources, source_ids, node_ids, members) VALUES (5, 1, NULL, 1, NULL, NULL, NULL)`, nil},
		{`INSERT INTO sub_profiles (id, enabled, expires_at, all_sources, source_ids, node_ids, members) VALUES (6, 1, NULL, 0, NULL, NULL, '[{"kind":"profile","id":6},{"kind":"node","id":102}]')`, nil},
		{`INSERT INTO sub_grants (profile_id, user_id, token) VALUES (1, 1, 't1'), (3, 1, 't2'), (4, 1, 't3')`, nil},
		{`INSERT INTO sub_grants (profile_id, user_id, token) VALUES (6, 2, 't4')`, nil},
		{`INSERT INTO sub_grants (profile_id, user_id, token) VALUES (5, 3, 't5')`, nil},
	}
	for _, ins := range inserts {
		if _, err = db.ExecContext(ctx, ins.query, ins.args...); err != nil {
			t.Fatalf("insert %q: %v", ins.query, err)
		}
	}

	// 第一次执行迁移
	if err = migrateSubGrantsToCatalogGrants(ctx, db, DriverSQLite); err != nil {
		t.Fatalf("first migrate failed: %v", err)
	}

	// sub_grants 表应已删除
	hasGrants, err := tableExists(ctx, db, DriverSQLite, "sub_grants")
	if err != nil {
		t.Fatal(err)
	}
	if hasGrants {
		t.Fatal("sub_grants table still exists after migration")
	}

	readDoc := func(uid int) map[string]any {
		t.Helper()
		var raw string
		if err := db.QueryRowContext(ctx, `SELECT data FROM resources WHERE kind = 'catalog-grants' AND key = ?`, string(rune('0'+uid))).Scan(&raw); err != nil {
			t.Fatalf("read catalog-grants for user %d: %v", uid, err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatalf("unmarshal user %d data: %v", uid, err)
		}
		return doc
	}
	refsOf := func(doc map[string]any) []string {
		b, _ := json.Marshal(doc["refs"])
		var refs []string
		_ = json.Unmarshal(b, &refs)
		return refs
	}

	// 用户 1：应得 manual:101, source:10, source:11（不含停用/过期的 source:12 与 manual:102）
	if got := refsOf(readDoc(1)); !slices.Equal(got, []string{"manual:101", "source:10", "source:11"}) {
		t.Fatalf("user 1 refs = %v", got)
	}
	// 用户 2：应并集保留 manual:99, source:10 并新增 manual:102，且保留 trace_id
	doc2 := readDoc(2)
	if got := refsOf(doc2); !slices.Equal(got, []string{"manual:102", "manual:99", "source:10"}) {
		t.Fatalf("user 2 refs = %v", got)
	}
	if doc2["trace_id"] != "keep-me" {
		t.Fatalf("user 2 trace_id lost: %v", doc2)
	}
	// 用户 3：all_sources=true -> 全部 catalog sources 与 sub_nodes
	if got := refsOf(readDoc(3)); !slices.Equal(got, []string{"manual:101", "manual:102", "source:10", "source:11", "source:12"}) {
		t.Fatalf("user 3 refs = %v", got)
	}

	// 第二次执行迁移：幂等、无报错、不重复
	if err = migrateSubGrantsToCatalogGrants(ctx, db, DriverSQLite); err != nil {
		t.Fatalf("second migrate failed: %v", err)
	}
	if got := refsOf(readDoc(2)); !slices.Equal(got, []string{"manual:102", "manual:99", "source:10"}) {
		t.Fatalf("user 2 refs after second migrate = %v", got)
	}
}

// 订阅组匿名分享删除（D3）：旧分享列与索引删除，公开页 cards 键去掉，其余页面内容不变；可重复执行。
func TestMigrateDropsSubProfileShareAndPageCards(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy-share.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	setup := []string{
		`CREATE TABLE resources (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, key TEXT NOT NULL, owner_id INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE sub_profiles (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', share_token TEXT NOT NULL DEFAULT '', share_expires_at TEXT)`,
		`CREATE INDEX subprofile_share_token ON sub_profiles (share_token)`,
		`INSERT INTO sub_profiles (id, name, share_token, share_expires_at) VALUES (1, 'g', 'tok', '2099-01-01T00:00:00Z')`,
		`INSERT INTO resources (kind, key, data, created_at) VALUES ('public-page', 'with-cards', '{"enabled":true,"title":"T","cards":[{"id":"a","profile_id":1,"target":"clash","title":""}],"guestbook":{"enabled":true}}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO resources (kind, key, data, created_at) VALUES ('public-page', 'null-cards', '{"enabled":true,"title":"N","cards":null}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO resources (kind, key, data, created_at) VALUES ('other-kind', 'keep', '{"cards":[1]}', '2026-01-01T00:00:00Z')`,
	}
	for _, stmt := range setup {
		if _, err = db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}
	for round := 1; round <= 2; round++ {
		if err = migrateSubGrantsToCatalogGrants(ctx, db, DriverSQLite); err != nil {
			t.Fatalf("migrate round %d: %v", round, err)
		}
	}
	for _, column := range []string{"share_token", "share_expires_at"} {
		if has, err := columnExists(ctx, db, DriverSQLite, "sub_profiles", column); err != nil || has {
			t.Fatalf("sub_profiles.%s still exists (err=%v)", column, err)
		}
	}
	var indexes int
	if err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'subprofile_share_token'`).Scan(&indexes); err != nil || indexes != 0 {
		t.Fatalf("share index remains: %d %v", indexes, err)
	}
	read := func(kind, key string) map[string]any {
		t.Helper()
		var raw string
		if err := db.QueryRowContext(ctx, `SELECT data FROM resources WHERE kind = ? AND key = ?`, kind, key).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	page := read("public-page", "with-cards")
	if _, ok := page["cards"]; ok || page["title"] != "T" || page["guestbook"] == nil {
		t.Fatalf("page after migrate = %v", page)
	}
	if _, ok := read("public-page", "null-cards")["cards"]; ok {
		t.Fatal("null cards key not removed")
	}
	if _, ok := read("other-kind", "keep")["cards"]; !ok {
		t.Fatal("non-page resource touched")
	}
}

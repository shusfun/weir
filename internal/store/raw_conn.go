package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
)

// 连接与 schema 的建立发生在 Ent 客户端存在之前，只能直接使用 database/sql。

// SQLite 单机低内存有界参数（面向 1C/1G 单机部署，全部集中在此处，不散落到调用方）。
const (
	sqliteMaxOpenConns      = 1
	sqliteBusyTimeoutMS     = 10000
	sqliteCacheSizeKiB      = -8000            // 负值按 KiB 计，≈ 8 MiB 上限
	sqliteMmapSizeBytes     = 0                // 禁用 mmap，避免虚拟内存与 RSS 膨胀
	sqliteWALAutoCheckpoint = 1000             // 每 1000 页（默认 4 KiB ≈ 4 MiB）自动 checkpoint
	sqliteJournalSizeLimit  = 64 * 1024 * 1024 // WAL/journal 截断上限 64 MiB
	sqliteTempStore         = "FILE"           // 临时 B-tree/排序落盘，不占内存
)

// sqliteDSN 构造单机 SQLite 连接串：外键、WAL、忙等待与有界内存/日志参数对每个新连接生效。
func sqliteDSN(path string) string {
	return fmt.Sprintf(
		"file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)&_pragma=cache_size(%d)&_pragma=mmap_size(%d)&_pragma=wal_autocheckpoint(%d)&_pragma=journal_size_limit(%d)&_pragma=temp_store(%s)",
		filepath.ToSlash(path),
		sqliteBusyTimeoutMS,
		sqliteCacheSizeKiB,
		sqliteMmapSizeBytes,
		sqliteWALAutoCheckpoint,
		sqliteJournalSizeLimit,
		sqliteTempStore,
	)
}

// openSQLiteDB 打开单机数据库：所有 PRAGMA 在 DSN 中集中下发。
func openSQLiteDB(path string) (*sql.DB, error) {
	return sql.Open("sqlite", sqliteDSN(path))
}

// openPostgresProbe 打开只用于连通性检查与只读探测的连接，不设置 search_path。
func openPostgresProbe(p PostgresConfig) (*sql.DB, error) {
	return sql.Open("pgx", postgresDSN(p))
}

// createWeirSchema 只建立经校验且以 weir 开头的独立 schema，不触碰共享实例中的其他数据。
func createWeirSchema(ctx context.Context, db *sql.DB, schema string) error {
	name, err := postgresSchemaName(schema)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+quotePGIdent(name))
	return err
}

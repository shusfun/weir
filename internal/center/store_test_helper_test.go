package center

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"

	"github.com/shusfun/weir/internal/store"
)

var (
	sqliteTplOnce  sync.Once
	sqliteTplBytes []byte
	sqliteTplErr   error
)

func loadSQLiteTemplate() ([]byte, error) {
	sqliteTplOnce.Do(func() {
		dir, err := os.MkdirTemp("", "weir-sqlite-tpl-*")
		if err != nil {
			sqliteTplErr = err
			return
		}
		defer os.RemoveAll(dir)
		dbPath := filepath.Join(dir, "weir.db")
		st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, SQLitePath: dbPath})
		if err != nil {
			sqliteTplErr = err
			return
		}
		if _, cpErr := st.DB.ExecContext(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE)`); cpErr != nil {
			_ = st.Close()
			sqliteTplErr = cpErr
			return
		}
		if err = st.Close(); err != nil {
			sqliteTplErr = err
			return
		}
		if info, statErr := os.Stat(dbPath + "-wal"); statErr == nil && info.Size() > 0 {
			sqliteTplErr = fmt.Errorf("unexpected non-empty template WAL: %d bytes", info.Size())
			return
		}
		sqliteTplBytes, sqliteTplErr = os.ReadFile(dbPath)
	})
	return sqliteTplBytes, sqliteTplErr
}

// parallelTest 仅在 SQLite 隔离模式下启用 t.Parallel()；Postgres 模式共享同一个 Redis weir:* 前缀，保持串行。
func parallelTest(t *testing.T) {
	t.Helper()
	if os.Getenv("WEIR_CENTER_STORE") != "postgres" {
		t.Parallel()
	}
}

// testStore 默认使用 SQLite；WEIR_CENTER_STORE=postgres 时改用 deploy/test.compose.yml 的 PostgreSQL + Redis：
// 每个测试新建独立数据库并在结束时删除，Redis 测试前后清空 weir: 前缀（一次性测试实例）。
func testStore(t *testing.T, dir string) map[string]any {
	t.Helper()
	if os.Getenv("WEIR_CENTER_STORE") != "postgres" {
		dbPath := filepath.Join(dir, "weir.db")
		tpl, err := loadSQLiteTemplate()
		if err != nil {
			t.Fatalf("load sqlite template: %v", err)
		}
		if err := os.WriteFile(dbPath, tpl, 0600); err != nil {
			t.Fatalf("write sqlite template: %v", err)
		}
		return map[string]any{"driver": "sqlite", "sqlite_path": dbPath}
	}
	host := os.Getenv("WEIR_TEST_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := 25432
	if raw := os.Getenv("WEIR_TEST_PG_PORT"); raw != "" {
		var err error
		if port, err = strconv.Atoi(raw); err != nil {
			t.Fatal(err)
		}
	}
	redisAddr := os.Getenv("WEIR_TEST_REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = host + ":26379"
	}
	admin, err := sql.Open("pgx", fmt.Sprintf("postgres://weir:local-test-only@%s:%d/weir?sslmode=disable", host, port))
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("weir_center_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr, Username: "weir", Password: "local-test-only"})
	flush := func() {
		ctx := context.Background()
		iter := rdb.Scan(ctx, 0, "weir:*", 500).Iterator()
		for iter.Next(ctx) {
			rdb.Del(ctx, iter.Val())
		}
	}
	flush()
	// 注册在服务器关闭之前执行（t.Cleanup 后进先出）：先关服务，再删库。
	t.Cleanup(func() {
		flush()
		rdb.Close()
		_, _ = admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		admin.Close()
	})
	return map[string]any{"driver": "postgres",
		"postgres": map[string]any{"host": host, "port": port, "user": "weir", "password": "local-test-only", "database": name, "ssl_mode": "disable"},
		"redis":    map[string]any{"address": redisAddr, "username": "weir", "password": "local-test-only"}}
}

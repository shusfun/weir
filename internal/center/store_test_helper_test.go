package center

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"

	"github.com/shusfun/weir/internal/store"
)

var (
	sqliteTplOnce  sync.Once
	sqliteTplBytes []byte
	sqliteTplErr   error
	testStoreSeq   atomic.Uint64
	pgAdminMu      sync.Mutex
	pgAdminPools   = map[string]*sql.DB{}
)

func sharedPGAdminPool(dsn string) (*sql.DB, error) {
	pgAdminMu.Lock()
	defer pgAdminMu.Unlock()
	if db, ok := pgAdminPools[dsn]; ok {
		return db, nil
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4) // 与打开上限一致：并行建库、删库时不反复新建连接
	pgAdminPools[dsn] = db
	return db, nil
}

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

// parallelTest 启用 t.Parallel()；PostgreSQL + Redis 模式下每个 testStore 分配独立数据库与 Redis 命名空间，互不干扰。
func parallelTest(t *testing.T) {
	t.Helper()
	t.Parallel()
}

// testStore 默认使用 SQLite；WEIR_CENTER_STORE=postgres 时改用 deploy/test.compose.yml 的 PostgreSQL + Redis：
// 每个测试新建独立数据库并在结束时删除，Redis 分配独立命名空间 weir:<ns>:，结束时只清理本命名空间的键（不清全库）。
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
	admin, err := sharedPGAdminPool(fmt.Sprintf("postgres://weir:local-test-only@%s:%d/weir?sslmode=disable", host, port))
	if err != nil {
		t.Fatal(err)
	}
	var rnd [4]byte
	if _, err = rand.Read(rnd[:]); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%s_%d", hex.EncodeToString(rnd[:]), testStoreSeq.Add(1))
	name := "weir_center_test_" + suffix
	ns := "t" + suffix
	if _, err = admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr, Username: "weir", Password: "local-test-only", PoolSize: 2})
	nsPattern := "weir:" + ns + ":*"
	flush := func() {
		ctx := context.Background()
		iter := rdb.Scan(ctx, 0, nsPattern, 500).Iterator()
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
	})
	// 限制每个测试实例的业务池与锁池上限（各 4），避免并行测试乘以默认 8+8 耗尽 PG max_connections。
	// 不显式设置 max_idle 与 idle_seconds，沿用生产默认（max_idle 等于 max_open、idle_seconds=300），
	// 避免并发超出空闲上限时反复关连重建导致 TIME_WAIT 耗尽本机临时端口。
	// 同链路嵌套的会话锁复用单条连接，锁池上限只需按并发持锁操作链数预留。
	return map[string]any{"driver": "postgres",
		"postgres": map[string]any{
			"host": host, "port": port, "user": "weir", "password": "local-test-only", "database": name, "ssl_mode": "disable",
			"pool":      map[string]any{"max_open": 4},
			"lock_pool": map[string]any{"max_open": 4},
		},
		"redis": map[string]any{"address": redisAddr, "username": "weir", "password": "local-test-only", "namespace": ns}}
}

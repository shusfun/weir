package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPostgresSchemaValidation(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"", DefaultPostgresSchema},
		{"weir", "weir"},
		{"weir2", "weir2"},
		{"weir_test_1", "weir_test_1"},
		{"weir_" + strings.Repeat("a", 58), "weir_" + strings.Repeat("a", 58)}, // len == 63
	}
	for _, tc := range valid {
		got, err := postgresSchemaName(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("postgresSchemaName(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
		pgCfg := Config{
			Driver:   DriverPostgres,
			Postgres: PostgresConfig{Host: "127.0.0.1", Database: "weir", User: "weir", Schema: tc.in},
			Redis:    RedisConfig{Address: "127.0.0.1:6379"},
		}
		if err := pgCfg.Validate(); err != nil {
			t.Errorf("postgres Config.Validate(%q) unexpected err: %v", tc.in, err)
		}
		if q := quotePGIdent(got); q != `"`+got+`"` {
			t.Errorf("quotePGIdent(%q) = %q, want %q", got, q, `"`+got+`"`)
		}
	}

	invalid := []string{
		"public",
		"wei",
		"xweir",
		"WEIR",
		"weir_Upper",
		"weir-dash",
		"weir.dot",
		"weir space",
		"weir;drop",
		`weir"quote`,
		"weir/slash",
		"weir中文",
		"weir\x00",
		"weir_" + strings.Repeat("a", 59), // len == 64
	}
	for _, schema := range invalid {
		if got, err := postgresSchemaName(schema); err == nil {
			t.Errorf("postgresSchemaName(%q) = %q, want error", schema, got)
		}
		pgCfg := Config{
			Driver:   DriverPostgres,
			Postgres: PostgresConfig{Host: "127.0.0.1", Database: "weir", User: "weir", Schema: schema},
			Redis:    RedisConfig{Address: "127.0.0.1:6379"},
		}
		if err := pgCfg.Validate(); err == nil {
			t.Errorf("postgres Config.Validate(%q) succeeded, want error", schema)
		}
		sqliteCfg := Config{
			Driver:     DriverSQLite,
			SQLitePath: filepath.Join(t.TempDir(), "weir.db"),
			Postgres:   PostgresConfig{Schema: schema},
		}
		if err := sqliteCfg.Validate(); err == nil {
			t.Errorf("sqlite Config.Validate(%q) succeeded, want error", schema)
		}
		if _, _, err := ProbePostgres(context.Background(), PostgresConfig{Host: "127.0.0.1", Database: "postgres", User: "weir", Schema: schema}); err == nil {
			t.Errorf("ProbePostgres(%q) succeeded, want error", schema)
		}
		if err := createWeirSchema(context.Background(), nil, schema); err == nil {
			t.Errorf("createWeirSchema(%q) succeeded, want error", schema)
		}
		if _, err := postgresHasAccounts(context.Background(), nil, schema); err == nil {
			t.Errorf("postgresHasAccounts(%q) succeeded, want error", schema)
		}
	}
}

func TestPostgresSchemaIsolation(t *testing.T) {
	if os.Getenv("WEIR_INTEGRATION") != "1" {
		t.Skip("set WEIR_INTEGRATION=1 with deploy/test.compose.yml running")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", "postgres://weir:local-test-only@127.0.0.1:25432/weir?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	dbName := fmt.Sprintf("weir_schema_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE DATABASE " + quotePGIdent(dbName)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + quotePGIdent(dbName) + " WITH (FORCE)") })

	suffix := time.Now().UnixNano()
	schema1 := fmt.Sprintf("weir_s1_%d", suffix)
	schema2 := fmt.Sprintf("weir_s2_%d", suffix)
	ns1 := fmt.Sprintf("s1_%d", suffix)
	ns2 := fmt.Sprintf("s2_%d", suffix)

	openSchema := func(schema, ns string) *Store {
		t.Helper()
		st, err := Open(ctx, Config{
			Driver:   DriverPostgres,
			Postgres: PostgresConfig{Host: "127.0.0.1", Port: 25432, User: "weir", Password: "local-test-only", Database: dbName, Schema: schema},
			Redis:    RedisConfig{Address: "127.0.0.1:26379", Username: "weir", Password: "local-test-only", Namespace: ns},
		})
		if err != nil {
			t.Fatalf("open schema %q: %v", schema, err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}

	s1 := openSchema(schema1, ns1)
	s2 := openSchema(schema2, ns2)

	// 两个 schema 各自维护独立 users 与订阅缓存状态，且 HasData 按 schema 隔离判定。
	if _, err := s1.Ent.User.Create().SetEmail("only-s1@example.test").SetPasswordHash("x").Save(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := s2.Ent.User.Query().Count(ctx); err != nil || n != 0 {
		t.Fatalf("schema2 saw schema1 users: count=%d err=%v", n, err)
	}
	cfg1 := Config{
		Driver:   DriverPostgres,
		Postgres: PostgresConfig{Host: "127.0.0.1", Port: 25432, User: "weir", Password: "local-test-only", Database: dbName, Schema: schema1},
		Redis:    RedisConfig{Address: "127.0.0.1:26379", Username: "weir", Password: "local-test-only", Namespace: ns1},
	}
	cfg2 := cfg1
	cfg2.Postgres.Schema = schema2
	cfg2.Redis.Namespace = ns2
	if has, err := HasData(ctx, cfg1); err != nil || !has {
		t.Fatalf("HasData(schema1) = (%v, %v), want (true, nil)", has, err)
	}
	if has, err := HasData(ctx, cfg2); err != nil || has {
		t.Fatalf("HasData(schema2) = (%v, %v), want (false, nil)", has, err)
	}

	// 验证订阅缓存触发器绑定到各自 schema。
	before1, err := s1.SubscriptionCacheVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before2, err := s2.SubscriptionCacheVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.Ent.Setting.Create().SetKey("schema-iso-k").SetValue(map[string]any{"v": 1}).Save(ctx); err != nil {
		t.Fatal(err)
	}
	after1, err := s1.SubscriptionCacheVersion(ctx)
	if err != nil || after1 == before1 {
		t.Fatalf("schema1 subscription cache trigger did not bump: before=%s after=%s err=%v", before1, after1, err)
	}
	after2, err := s2.SubscriptionCacheVersion(ctx)
	if err != nil || after2 != before2 {
		t.Fatalf("schema2 subscription cache bumped by schema1 write: before=%s after=%s err=%v", before2, after2, err)
	}

	// 确认未意外创建默认 weir schema。
	var hasDefault bool
	if err := s1.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = 'weir')`).Scan(&hasDefault); err != nil || hasDefault {
		t.Fatalf("unexpected default weir schema created: exists=%v err=%v", hasDefault, err)
	}
}

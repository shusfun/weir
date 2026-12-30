package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

const pgTemplatePrefix, pgTemplateLockKey = "weir_tpl_", int64(0x5745495254504c31)

var (
	pgTemplateNameRe        = regexp.MustCompile(`^weir_tpl_[a-z0-9_]+$`)
	pgSchemaVerRe           = regexp.MustCompile(`^[a-z0-9_]+$`)
	pgAdminMu, pgTplReadyMu sync.Mutex
	pgAdminPools            = map[string]*sql.DB{}
	pgTplReady              = map[string]bool{}
	pgTplNameOnce           sync.Once
	pgTplNameCache          string
	pgTplNameErr            error
	pgTestDBSeq             atomic.Uint64
)

func pgAdminPoolMaxOpen() (int, error) {
	if raw, ok := os.LookupEnv("WEIR_TEST_PG_ADMIN_MAX_OPEN"); ok && raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n, nil
		}
		return 0, fmt.Errorf("invalid WEIR_TEST_PG_ADMIN_MAX_OPEN %q: must be positive integer", raw)
	}
	return min(max(runtime.GOMAXPROCS(0)/2, 8), 16), nil
}

func sharedPGAdminPool(dsn string) (*sql.DB, error) {
	pgAdminMu.Lock()
	defer pgAdminMu.Unlock()
	if db, ok := pgAdminPools[dsn]; ok {
		return db, nil
	}
	n, err := pgAdminPoolMaxOpen()
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("pgx", dsn)
	if err == nil {
		db.SetMaxOpenConns(n)
		db.SetMaxIdleConns(n)
		pgAdminPools[dsn] = db
	}
	return db, err
}

func testPGEnv() (string, int, string, string, error) {
	host, port, redisAddr := os.Getenv("WEIR_TEST_HOST"), 25432, os.Getenv("WEIR_TEST_REDIS_ADDR")
	if host == "" {
		host = "127.0.0.1"
	}
	if raw := os.Getenv("WEIR_TEST_PG_PORT"); raw != "" {
		var err error
		if port, err = strconv.Atoi(raw); err != nil || port <= 0 || port > 65535 {
			return "", 0, "", "", fmt.Errorf("invalid WEIR_TEST_PG_PORT %q", raw)
		}
	}
	if redisAddr == "" {
		redisAddr = host + ":26379"
	}
	return host, port, redisAddr, fmt.Sprintf("postgres://weir:local-test-only@%s:%d/weir?sslmode=disable", host, port), nil
}

func locateStoreDir() (string, error) {
	for _, c := range []string{".", "../store"} {
		if info, err := os.Stat(filepath.Join(c, "ent/migrate/schema.go")); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("locate internal/store: ent/migrate/schema.go not found in '.' or '../store'")
}

func computePGTemplateName(storeDir, schemaVersion string) (string, error) {
	if schemaVersion == "" || !pgSchemaVerRe.MatchString(schemaVersion) {
		return "", fmt.Errorf("invalid schemaVersion %q", schemaVersion)
	}
	entries, err := os.ReadDir(storeDir)
	if err != nil {
		return "", err
	}
	rels := []string{"ent/migrate/schema.go"}
	for _, e := range entries {
		if n := e.Name(); !e.IsDir() && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			rels = append(rels, n)
		}
	}
	sort.Strings(rels)
	h := sha256.New()
	h.Write([]byte(schemaVersion + "\n"))
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join(storeDir, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel + "\x00" + strings.ReplaceAll(string(b), "\r\n", "\n") + "\x00"))
	}
	name := pgTemplatePrefix + schemaVersion + "_" + hex.EncodeToString(h.Sum(nil))[:12]
	if len(name) > 63 || !pgTemplateNameRe.MatchString(name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	return name, nil
}

func cachedPGTemplateName() (string, error) {
	pgTplNameOnce.Do(func() {
		dir, err := locateStoreDir()
		if err == nil {
			pgTplNameCache, err = computePGTemplateName(dir, SchemaVersion)
		}
		pgTplNameErr = err
	})
	return pgTplNameCache, pgTplNameErr
}

func withPGTemplateLock(ctx context.Context, admin *sql.DB, fn func(*sql.Conn) error) error {
	conn, err := admin.Conn(ctx)
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", pgTemplateLockKey); err != nil {
		_ = conn.Close()
		return err
	}
	defer func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(uctx, "SELECT pg_advisory_unlock($1)", pgTemplateLockKey)
		_ = conn.Close()
	}()
	return fn(conn)
}

func terminatePGBackendsAndWait(ctx context.Context, conn *sql.Conn, dbName string) error {
	if _, err := conn.ExecContext(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=$1 AND pid<>pg_backend_pid()`, dbName); err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tk := time.NewTicker(20 * time.Millisecond)
	defer tk.Stop()
	for {
		var n int
		if err := conn.QueryRowContext(wctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE datname=$1 AND pid<>pg_backend_pid()`, dbName).Scan(&n); err != nil || n == 0 {
			return err
		}
		select {
		case <-wctx.Done():
			return fmt.Errorf("wait backends on %q: %w", dbName, wctx.Err())
		case <-tk.C:
		}
	}
}

func flushTestRedisNamespace(ctx context.Context, redisAddr, ns string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr, Username: "weir", Password: "local-test-only", PoolSize: 2})
	defer func() { _ = rdb.Close() }()
	iter := rdb.Scan(ctx, 0, "weir:"+ns+":*", 500).Iterator()
	for iter.Next(ctx) {
		if err := rdb.Del(ctx, iter.Val()).Err(); err != nil {
			return err
		}
	}
	return iter.Err()
}

func reapOrphanPGTemplates(ctx context.Context, conn *sql.Conn, keepName string) error {
	rows, err := conn.QueryContext(ctx, `SELECT datname FROM pg_database WHERE datname LIKE 'weir\_tpl\_%' ESCAPE '\' AND datname<>$1`, keepName)
	if err != nil {
		return err
	}
	var orphans []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		if name != keepName && pgTemplateNameRe.MatchString(name) {
			orphans = append(orphans, name)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var errs []error
	for _, old := range orphans {
		q := quotePGIdent(old)
		if _, e := conn.ExecContext(ctx, "ALTER DATABASE "+q+" WITH IS_TEMPLATE false"); e != nil {
			errs = append(errs, fmt.Errorf("unmark %q: %w", old, e))
		} else if _, e := conn.ExecContext(ctx, "DROP DATABASE IF EXISTS "+q+" WITH (FORCE)"); e != nil {
			errs = append(errs, fmt.Errorf("drop %q: %w", old, e))
		}
	}
	return errors.Join(errs...)
}

func ensurePGTemplate(ctx context.Context, admin *sql.DB, adminDSN, host string, port int, redisAddr, tplName string) error {
	if !pgTemplateNameRe.MatchString(tplName) {
		return fmt.Errorf("invalid pg template name %q", tplName)
	}
	key := adminDSN + "|" + tplName
	isReady := func() bool { pgTplReadyMu.Lock(); defer pgTplReadyMu.Unlock(); return pgTplReady[key] }
	if isReady() {
		return nil
	}
	return withPGTemplateLock(ctx, admin, func(conn *sql.Conn) (retErr error) {
		if isReady() {
			return nil
		}
		qTpl, isTpl := quotePGIdent(tplName), false
		err := conn.QueryRowContext(ctx, `SELECT datistemplate FROM pg_database WHERE datname=$1`, tplName).Scan(&isTpl)
		needBuild := errors.Is(err, sql.ErrNoRows)
		if err != nil && !needBuild {
			return err
		}
		if err == nil && !isTpl {
			if _, err = conn.ExecContext(ctx, "DROP DATABASE IF EXISTS "+qTpl+" WITH (FORCE)"); err != nil {
				return err
			}
			needBuild = true
		}
		if needBuild {
			if _, err = conn.ExecContext(ctx, "CREATE DATABASE "+qTpl); err != nil {
				return err
			}
			defer func() {
				if retErr != nil {
					cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					defer cancel()
					_, _ = conn.ExecContext(cctx, "ALTER DATABASE "+qTpl+" WITH IS_TEMPLATE false")
					_, _ = conn.ExecContext(cctx, "DROP DATABASE IF EXISTS "+qTpl+" WITH (FORCE)")
				}
			}()
			tplNS := "tpl_" + tplName[strings.LastIndexByte(tplName, '_')+1:]
			st, err := Open(ctx, Config{
				Driver:   DriverPostgres,
				Postgres: PostgresConfig{Host: host, Port: port, User: "weir", Password: "local-test-only", Database: tplName, Pool: PoolConfig{MaxOpen: 2}, LockPool: PoolConfig{MaxOpen: 2}},
				Redis:    RedisConfig{Address: redisAddr, Username: "weir", Password: "local-test-only", Namespace: tplNS},
			})
			if err != nil {
				return fmt.Errorf("migrate template %q: %w", tplName, err)
			}
			if err = errors.Join(st.Close(), flushTestRedisNamespace(ctx, redisAddr, tplNS), terminatePGBackendsAndWait(ctx, conn, tplName)); err != nil {
				return err
			}
			if _, err = conn.ExecContext(ctx, "ALTER DATABASE "+qTpl+" WITH IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
				return err
			}
		}
		if err = reapOrphanPGTemplates(ctx, conn, tplName); err != nil {
			return err
		}
		pgTplReadyMu.Lock()
		pgTplReady[key] = true
		pgTplReadyMu.Unlock()
		return nil
	})
}

func randomTestSuffix() (string, error) {
	var rnd [4]byte
	_, err := rand.Read(rnd[:])
	return fmt.Sprintf("%s_%d", hex.EncodeToString(rnd[:]), pgTestDBSeq.Add(1)), err
}

func createPGDatabase(t *testing.T, prefix string, useTemplate bool) (string, int, string, string, *sql.DB) {
	t.Helper()
	host, port, redisAddr, dsn, err := testPGEnv()
	mustNoErr(t, err)
	admin, err := sharedPGAdminPool(dsn)
	mustNoErr(t, err)
	sfx, err := randomTestSuffix()
	mustNoErr(t, err)
	dbName, stmt := prefix+"_"+sfx, "CREATE DATABASE "+quotePGIdent(prefix+"_"+sfx)
	if useTemplate {
		tplName, err := cachedPGTemplateName()
		mustNoErr(t, err)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		mustNoErr(t, ensurePGTemplate(ctx, admin, dsn, host, port, redisAddr, tplName))
		stmt += " TEMPLATE " + quotePGIdent(tplName)
	}
	_, err = admin.Exec(stmt)
	mustNoErr(t, err)
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + quotePGIdent(dbName) + " WITH (FORCE)") })
	return host, port, redisAddr, dbName, admin
}

func openPostgresWithMode(t *testing.T, useTemplate bool) *Store {
	t.Helper()
	if os.Getenv("WEIR_INTEGRATION") != "1" {
		t.Skip("set WEIR_INTEGRATION=1 with deploy/test.compose.yml running")
	}
	host, port, redisAddr, dbName, _ := createPGDatabase(t, map[bool]string{true: "weir_store_test", false: "weir_store_empty"}[useTemplate], useTemplate)
	sfx, err := randomTestSuffix()
	mustNoErr(t, err)
	ns := "st_" + sfx
	t.Cleanup(func() { _ = flushTestRedisNamespace(context.Background(), redisAddr, ns) })
	s, err := Open(context.Background(), Config{
		Driver:   DriverPostgres,
		Postgres: PostgresConfig{Host: host, Port: port, User: "weir", Password: "local-test-only", Database: dbName},
		Redis:    RedisConfig{Address: redisAddr, Username: "weir", Password: "local-test-only", Namespace: ns},
	})
	mustNoErr(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPGTemplateHashAndEnv(t *testing.T) {
	dir, want := t.TempDir(), "weir_tpl_2026010101_975cf4769489"
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		mustNoErr(t, os.MkdirAll(filepath.Dir(p), 0o755))
		mustNoErr(t, os.WriteFile(p, []byte(body), 0o600))
	}
	write("ent/migrate/schema.go", "package migrate\n")
	write("a.go", "package store\r\n")
	write("a_test.go", "package store // ignored\n")
	for _, tc := range []struct {
		rel, body, ver string
		same, fail     bool
	}{{"", "", "2026010101", true, false}, {"a.go", "package store\n", "2026010101", true, false}, {"a_test.go", "package store // changed\n", "2026010101", true, false}, {"", "", "2026010102", false, false}, {"a.go", "package store // v2\n", "2026010101", false, false}, {"", "", "", false, true}} {
		if tc.rel != "" {
			write(tc.rel, tc.body)
		}
		got, err := computePGTemplateName(dir, tc.ver)
		if (err != nil) != tc.fail || (!tc.fail && (got == want) != tc.same) {
			t.Fatalf("case %+v -> (%q, %v), want same=%v fail=%v", tc, got, err, tc.same, tc.fail)
		}
	}
	if _, err := computePGTemplateName(t.TempDir(), "2026010101"); err == nil {
		t.Fatal("missing schema.go should fail")
	}
	repoTpl, err := cachedPGTemplateName()
	if err != nil || !strings.HasPrefix(repoTpl, pgTemplatePrefix+SchemaVersion+"_") || len(repoTpl) > 63 {
		t.Fatalf("cachedPGTemplateName = (%q, %v)", repoTpl, err)
	}
	t.Logf("store repo template name: %s", repoTpl)
	for _, tc := range []struct {
		raw  string
		want int
		bad  bool
	}{{"", min(max(runtime.GOMAXPROCS(0)/2, 8), 16), false}, {"12", 12, false}, {"0", 0, true}, {"-1", 0, true}, {"abc", 0, true}, {" ", 0, true}} {
		t.Setenv("WEIR_TEST_PG_ADMIN_MAX_OPEN", tc.raw)
		if n, err := pgAdminPoolMaxOpen(); (err != nil) != tc.bad || (!tc.bad && n != tc.want) {
			t.Fatalf("maxOpen(%q) = (%d, %v), want (%d, err=%v)", tc.raw, n, err, tc.want, tc.bad)
		}
	}
}

func TestPGTemplateIntegration(t *testing.T) {
	if os.Getenv("WEIR_INTEGRATION") != "1" {
		t.Skip("set WEIR_INTEGRATION=1 with deploy/test.compose.yml running")
	}
	for label, s := range map[string]*Store{"cloned": openPostgresForTest(t), "empty": openPostgresEmptyForTest(t)} {
		var ver string
		if err := s.DB.QueryRowContext(t.Context(), `SELECT version FROM schema_migrations WHERE status='applied' AND stage='complete'`).Scan(&ver); err != nil || ver != SchemaVersion {
			t.Fatalf("%s schema_migrations = (%q, %v), want %q", label, ver, err, SchemaVersion)
		}
	}
	_, _, _, dsn, err := testPGEnv()
	mustNoErr(t, err)
	admin, err := sharedPGAdminPool(dsn)
	mustNoErr(t, err)
	tplName, err := cachedPGTemplateName()
	mustNoErr(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var isTpl, allowConn bool
	if err := admin.QueryRowContext(ctx, `SELECT datistemplate, datallowconn FROM pg_database WHERE datname=$1`, tplName).Scan(&isTpl, &allowConn); err != nil || !isTpl || allowConn {
		t.Fatalf("template flags = (%v, %v, %v), want (true, false, nil)", isTpl, allowConn, err)
	}
	errs, start := make(chan error, 16), time.Now()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			sfx, e := randomTestSuffix()
			q := quotePGIdent(fmt.Sprintf("weir_store_clone_%d_%s", i, sfx))
			if e == nil {
				_, e = admin.ExecContext(ctx, "CREATE DATABASE "+q+" TEMPLATE "+quotePGIdent(tplName))
			}
			if e == nil {
				_, e = admin.ExecContext(ctx, "DROP DATABASE IF EXISTS "+q+" WITH (FORCE)")
			}
			if e != nil {
				errs <- e
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent clone/drop: %v", err)
	}
	t.Logf("store 16x concurrent clone+drop elapsed: %v", time.Since(start))
	sfx, err := randomTestSuffix()
	mustNoErr(t, err)
	oldTpl, sentinel, lookalike := "weir_tpl_old_"+sfx, "weir_sentinel_"+sfx, "weirXtplX"+sfx
	t.Cleanup(func() {
		_, _ = admin.Exec("ALTER DATABASE " + quotePGIdent(oldTpl) + " WITH IS_TEMPLATE false")
		for _, db := range []string{oldTpl, sentinel, lookalike} {
			_, _ = admin.Exec("DROP DATABASE IF EXISTS " + quotePGIdent(db) + " WITH (FORCE)")
		}
	})
	mustNoErr(t, withPGTemplateLock(ctx, admin, func(conn *sql.Conn) error {
		for _, q := range []string{"CREATE DATABASE " + quotePGIdent(oldTpl), "CREATE DATABASE " + quotePGIdent(sentinel), "CREATE DATABASE " + quotePGIdent(lookalike), "ALTER DATABASE " + quotePGIdent(oldTpl) + " WITH IS_TEMPLATE true ALLOW_CONNECTIONS false"} {
			if _, e := conn.ExecContext(ctx, q); e != nil {
				return e
			}
		}
		return reapOrphanPGTemplates(ctx, conn, tplName)
	}))
	for name, want := range map[string]int{oldTpl: 0, sentinel: 1, lookalike: 1, tplName: 1} {
		var cnt int
		if err := admin.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_database WHERE datname=$1`, name).Scan(&cnt); err != nil || cnt != want {
			t.Fatalf("db %q count=%d err=%v, want %d", name, cnt, err, want)
		}
	}
}

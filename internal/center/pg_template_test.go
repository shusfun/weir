package center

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

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"

	"github.com/shusfun/weir/internal/store"
)

const pgTemplatePrefix, pgTemplateLockKey = "weir_tpl_", int64(0x5745495254504c31)

var (
	pgTemplateNameRe = regexp.MustCompile(`^weir_tpl_[a-z0-9_]+$`)
	pgSchemaVerRe    = regexp.MustCompile(`^[a-z0-9_]+$`)
	pgTplNameOnce    sync.Once
	pgTplNameCache   string
	pgTplNameErr     error
	pgTplReadyMu     sync.Mutex
	pgTplReady       = map[string]bool{}
	pgCloneSeq       atomic.Uint64
)

func quotePGIdent(ident string) string { return pgx.Identifier{ident}.Sanitize() }

func pgAdminPoolMaxOpen() (int, error) {
	if raw, ok := os.LookupEnv("WEIR_TEST_PG_ADMIN_MAX_OPEN"); ok && raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid WEIR_TEST_PG_ADMIN_MAX_OPEN %q: must be positive integer", raw)
		}
		return n, nil
	}
	return min(max(runtime.GOMAXPROCS(0)/2, 8), 16), nil
}

func testPGEnv() (host string, port int, redisAddr, adminDSN string, err error) {
	host, port = os.Getenv("WEIR_TEST_HOST"), 25432
	if host == "" {
		host = "127.0.0.1"
	}
	if raw := os.Getenv("WEIR_TEST_PG_PORT"); raw != "" {
		if port, err = strconv.Atoi(raw); err != nil || port <= 0 || port > 65535 {
			return "", 0, "", "", fmt.Errorf("invalid WEIR_TEST_PG_PORT %q", raw)
		}
	}
	if redisAddr = os.Getenv("WEIR_TEST_REDIS_ADDR"); redisAddr == "" {
		redisAddr = host + ":26379"
	}
	return host, port, redisAddr, fmt.Sprintf("postgres://weir:local-test-only@%s:%d/weir?sslmode=disable", host, port), nil
}

func locateStoreDir() (string, error) {
	for _, c := range []string{".", filepath.Join("..", "store")} {
		if info, err := os.Stat(filepath.Join(c, "ent", "migrate", "schema.go")); err == nil && !info.IsDir() {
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
			pgTplNameCache, err = computePGTemplateName(dir, store.SchemaVersion)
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
		if _, err := conn.ExecContext(ctx, "ALTER DATABASE "+q+" WITH IS_TEMPLATE false"); err != nil {
			errs = append(errs, fmt.Errorf("unmark %q: %w", old, err))
			continue
		}
		if _, err := conn.ExecContext(ctx, "DROP DATABASE IF EXISTS "+q+" WITH (FORCE)"); err != nil {
			errs = append(errs, fmt.Errorf("drop %q: %w", old, err))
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
	return withPGTemplateLock(ctx, admin, func(conn *sql.Conn) error {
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
			if _, derr := conn.ExecContext(ctx, "DROP DATABASE IF EXISTS "+qTpl+" WITH (FORCE)"); derr != nil {
				return derr
			}
			needBuild = true
		}
		if needBuild {
			if err := buildPGTemplateLocked(ctx, conn, host, port, redisAddr, tplName, qTpl); err != nil {
				return err
			}
		}
		if err := reapOrphanPGTemplates(ctx, conn, tplName); err != nil {
			return err
		}
		pgTplReadyMu.Lock()
		pgTplReady[key] = true
		pgTplReadyMu.Unlock()
		return nil
	})
}

func buildPGTemplateLocked(ctx context.Context, conn *sql.Conn, host string, port int, redisAddr, tplName, qTpl string) (retErr error) {
	if _, err := conn.ExecContext(ctx, "CREATE DATABASE "+qTpl); err != nil {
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
	st, err := store.Open(ctx, store.Config{
		Driver:   store.DriverPostgres,
		Postgres: store.PostgresConfig{Host: host, Port: port, User: "weir", Password: "local-test-only", Database: tplName, Pool: store.PoolConfig{MaxOpen: 2}, LockPool: store.PoolConfig{MaxOpen: 2}},
		Redis:    store.RedisConfig{Address: redisAddr, Username: "weir", Password: "local-test-only", Namespace: tplNS},
	})
	if err != nil {
		return fmt.Errorf("migrate template %q: %w", tplName, err)
	}
	if err := errors.Join(st.Close(), flushTestRedisNamespace(ctx, redisAddr, tplNS), terminatePGBackendsAndWait(ctx, conn, tplName)); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "ALTER DATABASE "+qTpl+" WITH IS_TEMPLATE true ALLOW_CONNECTIONS false")
	return err
}

func clonePGDatabaseFromTemplate(ctx context.Context, admin *sql.DB, dbName, tplName string) error {
	_, err := admin.ExecContext(ctx, "CREATE DATABASE "+quotePGIdent(dbName)+" TEMPLATE "+quotePGIdent(tplName))
	return err
}

func randomPGTestSuffix() (string, error) {
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s_%d", hex.EncodeToString(rnd[:]), pgCloneSeq.Add(1)), nil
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
	if got, err := computePGTemplateName(dir, "2026010101"); err != nil || got != want {
		t.Fatalf("got (%q, %v), want %q", got, err, want)
	}
	write("a.go", "package store\n")
	write("a_test.go", "package store // changed\n")
	if got, err := computePGTemplateName(dir, "2026010101"); err != nil || got != want {
		t.Fatalf("CRLF/test altered hash: (%q, %v)", got, err)
	}
	if got, err := computePGTemplateName(dir, "2026010102"); err != nil || got == want {
		t.Fatalf("schemaVersion ignored: (%q, %v)", got, err)
	}
	write("a.go", "package store // v2\n")
	if got, err := computePGTemplateName(dir, "2026010101"); err != nil || got == want {
		t.Fatalf("file change ignored: (%q, %v)", got, err)
	}
	if _, err := computePGTemplateName(dir, ""); err == nil {
		t.Fatal("empty schemaVersion should fail")
	}
	if _, err := computePGTemplateName(t.TempDir(), "2026010101"); err == nil {
		t.Fatal("missing schema.go should fail")
	}
	repoTpl, err := cachedPGTemplateName()
	if err != nil || !strings.HasPrefix(repoTpl, pgTemplatePrefix+store.SchemaVersion+"_") || len(repoTpl) > 63 {
		t.Fatalf("cachedPGTemplateName = (%q, %v)", repoTpl, err)
	}
	t.Logf("center repo template name: %s", repoTpl)
	t.Setenv("WEIR_TEST_PG_ADMIN_MAX_OPEN", "")
	if n, err := pgAdminPoolMaxOpen(); err != nil || n < 8 || n > 16 {
		t.Fatalf("default maxOpen = (%d, %v), want [8,16]", n, err)
	}
	t.Setenv("WEIR_TEST_PG_ADMIN_MAX_OPEN", "12")
	if n, err := pgAdminPoolMaxOpen(); err != nil || n != 12 {
		t.Fatalf("maxOpen(12) = (%d, %v)", n, err)
	}
	for _, bad := range []string{"0", "-1", "abc", " "} {
		t.Setenv("WEIR_TEST_PG_ADMIN_MAX_OPEN", bad)
		if n, err := pgAdminPoolMaxOpen(); err == nil {
			t.Fatalf("maxOpen(%q) = %d, want error", bad, n)
		}
	}
}

func TestPGTemplateIntegration(t *testing.T) {
	if os.Getenv("WEIR_CENTER_STORE") != "postgres" {
		t.Skip("set WEIR_CENTER_STORE=postgres with deploy/test.compose.yml running")
	}
	host, port, redisAddr, dsn, err := testPGEnv()
	mustNoErr(t, err)
	admin, err := sharedPGAdminPool(dsn)
	mustNoErr(t, err)
	tplName, err := cachedPGTemplateName()
	mustNoErr(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	mustNoErr(t, ensurePGTemplate(ctx, admin, dsn, host, port, redisAddr, tplName))
	var isTpl, allowConn bool
	if err := admin.QueryRowContext(ctx, `SELECT datistemplate, datallowconn FROM pg_database WHERE datname=$1`, tplName).Scan(&isTpl, &allowConn); err != nil || !isTpl || allowConn {
		t.Fatalf("template flags = (%v, %v, %v), want (true, false, nil)", isTpl, allowConn, err)
	}
	errs, start := make(chan error, 16), time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sfx, err := randomPGTestSuffix()
			if err != nil {
				errs <- err
				return
			}
			db := fmt.Sprintf("weir_center_clone_%d_%s", idx, sfx)
			if err := clonePGDatabaseFromTemplate(ctx, admin, db, tplName); err != nil {
				errs <- fmt.Errorf("clone %s: %w", db, err)
				return
			}
			if _, err := admin.ExecContext(ctx, "DROP DATABASE IF EXISTS "+quotePGIdent(db)+" WITH (FORCE)"); err != nil {
				errs <- fmt.Errorf("drop %s: %w", db, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent clone/drop: %v", err)
	}
	t.Logf("center 16x concurrent clone+drop elapsed: %v", time.Since(start))
	sfx, err := randomPGTestSuffix()
	mustNoErr(t, err)
	oldTpl, sentinel, lookalike, checkDB := "weir_tpl_old_"+sfx, "weir_sentinel_"+sfx, "weirXtplX"+sfx, "weir_center_chk_"+sfx
	t.Cleanup(func() {
		_, _ = admin.Exec("ALTER DATABASE " + quotePGIdent(oldTpl) + " WITH IS_TEMPLATE false")
		for _, db := range []string{oldTpl, sentinel, lookalike, checkDB} {
			_, _ = admin.Exec("DROP DATABASE IF EXISTS " + quotePGIdent(db) + " WITH (FORCE)")
		}
	})
	mustNoErr(t, clonePGDatabaseFromTemplate(ctx, admin, checkDB, tplName))
	chk, err := sql.Open("pgx", fmt.Sprintf("postgres://weir:local-test-only@%s:%d/%s?sslmode=disable", host, port, checkDB))
	mustNoErr(t, err)
	defer func() { _ = chk.Close() }()
	var ver string
	if err := chk.QueryRowContext(ctx, `SELECT version FROM weir.schema_migrations WHERE status='applied' AND stage='complete'`).Scan(&ver); err != nil || ver != store.SchemaVersion {
		t.Fatalf("cloned schema_migrations = (%q, %v), want %q", ver, err, store.SchemaVersion)
	}
	mustNoErr(t, withPGTemplateLock(ctx, admin, func(conn *sql.Conn) error {
		for _, db := range []string{oldTpl, sentinel, lookalike} {
			if _, err := conn.ExecContext(ctx, "CREATE DATABASE "+quotePGIdent(db)); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, "ALTER DATABASE "+quotePGIdent(oldTpl)+" WITH IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
			return err
		}
		return reapOrphanPGTemplates(ctx, conn, tplName)
	}))
	for _, tc := range []struct {
		n string
		w int
	}{{oldTpl, 0}, {sentinel, 1}, {lookalike, 1}, {tplName, 1}} {
		var cnt int
		if err := admin.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_database WHERE datname=$1`, tc.n).Scan(&cnt); err != nil || cnt != tc.w {
			t.Fatalf("db %q count=%d err=%v, want %d", tc.n, cnt, err, tc.w)
		}
	}
}

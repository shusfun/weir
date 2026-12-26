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

	"github.com/redis/go-redis/v9"
)

func TestRedisNamespaceValidation(t *testing.T) {
	valid := []struct {
		ns   string
		want string
	}{
		{"", "weir:"},
		{"a", "weir:a:"},
		{"0", "weir:0:"},
		{"ns-1_2", "weir:ns-1_2:"},
		{strings.Repeat("a", 63), "weir:" + strings.Repeat("a", 63) + ":"},
	}
	for _, tc := range valid {
		got, err := redisKeyPrefix(tc.ns)
		if err != nil || got != tc.want {
			t.Errorf("redisKeyPrefix(%q) = (%q, %v), want (%q, nil)", tc.ns, got, err, tc.want)
		}
		pgCfg := Config{
			Driver:   DriverPostgres,
			Postgres: PostgresConfig{Host: "127.0.0.1", Database: "weir", User: "weir"},
			Redis:    RedisConfig{Address: "127.0.0.1:6379", Namespace: tc.ns},
		}
		if err := pgCfg.Validate(); err != nil {
			t.Errorf("postgres Config.Validate(%q) unexpected err: %v", tc.ns, err)
		}
	}

	invalid := []string{
		strings.Repeat("a", 64),
		"Upper",
		"with:colon",
		"with*glob",
		"with?glob",
		"with[bracket",
		"with]bracket",
		`with\slash`,
		"with space",
		"-leading-dash",
		"_leading_under",
		"中文",
		"bad\x00byte",
		"a/b",
	}
	for _, ns := range invalid {
		if got, err := redisKeyPrefix(ns); err == nil {
			t.Errorf("redisKeyPrefix(%q) = %q, want error", ns, got)
		}
		pgCfg := Config{
			Driver:   DriverPostgres,
			Postgres: PostgresConfig{Host: "127.0.0.1", Database: "weir", User: "weir"},
			Redis:    RedisConfig{Address: "127.0.0.1:6379", Namespace: ns},
		}
		if err := pgCfg.Validate(); err == nil {
			t.Errorf("postgres Config.Validate(%q) succeeded, want error", ns)
		}
		sqliteCfg := Config{
			Driver:     DriverSQLite,
			SQLitePath: filepath.Join(t.TempDir(), "weir.db"),
			Redis:      RedisConfig{Namespace: ns},
		}
		if err := sqliteCfg.Validate(); err == nil {
			t.Errorf("sqlite Config.Validate(%q) succeeded, want error", ns)
		}
	}
}

func TestRedisNamespaceIsolation(t *testing.T) {
	if os.Getenv("WEIR_INTEGRATION") != "1" {
		t.Skip("set WEIR_INTEGRATION=1 with deploy/test.compose.yml running")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", "postgres://weir:local-test-only@127.0.0.1:25432/weir?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	dbName := fmt.Sprintf("weir_ns_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE DATABASE " + dbName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + dbName + " WITH (FORCE)") })

	raw := redis.NewClient(&redis.Options{Addr: "127.0.0.1:26379", Username: "weir", Password: "local-test-only"})
	t.Cleanup(func() { _ = raw.Close() })

	ns1 := fmt.Sprintf("ns1_%d", time.Now().UnixNano())
	ns2 := fmt.Sprintf("ns2_%d", time.Now().UnixNano())
	sentinelKey := fmt.Sprintf("weir:sentinel_%d", time.Now().UnixNano())
	cleanPrefix := func(prefix string) {
		iter := raw.Scan(ctx, 0, prefix+"*", 200).Iterator()
		for iter.Next(ctx) {
			_ = raw.Del(ctx, iter.Val()).Err()
		}
	}
	t.Cleanup(func() {
		cleanPrefix("weir:" + ns1 + ":")
		cleanPrefix("weir:" + ns2 + ":")
		_ = raw.Del(ctx, sentinelKey).Err()
	})
	if err := raw.Set(ctx, sentinelKey, "keep", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}

	openNS := func(ns string) *Store {
		t.Helper()
		st, err := Open(ctx, Config{
			Driver:   DriverPostgres,
			Postgres: PostgresConfig{Host: "127.0.0.1", Port: 25432, User: "weir", Password: "local-test-only", Database: dbName},
			Redis:    RedisConfig{Address: "127.0.0.1:26379", Username: "weir", Password: "local-test-only", Namespace: ns},
		})
		if err != nil {
			t.Fatalf("open namespace %q: %v", ns, err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}

	s1 := openNS(ns1)
	s1b := openNS(ns1)
	s2 := openNS(ns2)

	// KV 隔离：同名键互不覆盖，Keys 互不可见，物理键带 weir:<ns>: 前缀。
	if err := s1.KV.Set(ctx, "shared", "from-ns1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s2.KV.Set(ctx, "shared", "from-ns2", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s1.KV.Get(ctx, "shared"); err != nil || !ok || v != "from-ns1" {
		t.Fatalf("s1 get shared = (%q, %v, %v), want from-ns1", v, ok, err)
	}
	if v, ok, err := s2.KV.Get(ctx, "shared"); err != nil || !ok || v != "from-ns2" {
		t.Fatalf("s2 get shared = (%q, %v, %v), want from-ns2", v, ok, err)
	}
	if v, err := raw.Get(ctx, "weir:"+ns1+":shared").Result(); err != nil || v != "from-ns1" {
		t.Fatalf("raw ns1 key = (%q, %v)", v, err)
	}
	if v, err := raw.Get(ctx, "weir:"+ns2+":shared").Result(); err != nil || v != "from-ns2" {
		t.Fatalf("raw ns2 key = (%q, %v)", v, err)
	}
	if err := s1.KV.Set(ctx, "only-ns1", "1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if keys, err := s2.KV.Keys(ctx, "only-", 10); err != nil || len(keys) != 0 {
		t.Fatalf("s2 Keys leaked ns1 keys: %v %v", keys, err)
	}
	if err := s1.KV.Del(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s2.KV.Get(ctx, "shared"); err != nil || !ok || v != "from-ns2" {
		t.Fatalf("s1 Del affected s2: (%q, %v, %v)", v, ok, err)
	}
	// 默认前缀键不受命名空间清理影响。
	cleanPrefix("weir:" + ns1 + ":")
	if v, err := raw.Get(ctx, sentinelKey).Result(); err != nil || v != "keep" {
		t.Fatalf("sentinel key modified: (%q, %v)", v, err)
	}

	// Pub/Sub 通知隔离：不同命名空间不串台，同命名空间互通。
	ch1, unsub1 := s1.Notifications.Subscribe("topic")
	defer unsub1()
	ch1b, unsub1b := s1b.Notifications.Subscribe("topic")
	defer unsub1b()
	ch2, unsub2 := s2.Notifications.Subscribe("topic")
	defer unsub2()

	if err := s1.Notifications.Publish(ctx, "topic"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch1:
	case <-time.After(time.Second):
		t.Fatal("s1 did not receive its own notification")
	}
	select {
	case <-ch1b:
	case <-time.After(time.Second):
		t.Fatal("s1b in same namespace did not receive s1 notification")
	}
	select {
	case <-ch2:
		t.Fatal("s2 in different namespace received s1 notification")
	case <-time.After(100 * time.Millisecond):
	}

	con1b, unsubCon1b := s1b.Notifications.SubscribeConsoleEvents()
	defer unsubCon1b()
	con2, unsubCon2 := s2.Notifications.SubscribeConsoleEvents()
	defer unsubCon2()
	if err := s1.Notifications.PublishConsoleEvent(ctx, []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-con1b:
	case <-time.After(time.Second):
		t.Fatal("s1b in same namespace did not receive console event")
	}
	select {
	case <-con2:
		t.Fatal("s2 in different namespace received console event")
	case <-time.After(100 * time.Millisecond):
	}

	// Advisory lock 隔离：同库不同命名空间不互斥，同命名空间仍互斥。
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s1.Lock.HoldSession(ctx, "shared-lock", time.Second, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-done
	})
	<-held

	ns2Acquired, err := s2.Lock.TryDo(ctx, "shared-lock", 0, func(context.Context) error { return nil })
	if err != nil || !ns2Acquired {
		t.Fatalf("s2 lock blocked by s1 in different namespace: acquired=%v err=%v", ns2Acquired, err)
	}
	ns1bAcquired, err := s1b.Lock.TryDo(ctx, "shared-lock", 0, func(context.Context) error { return nil })
	if err != nil || ns1bAcquired {
		t.Fatalf("s1b lock should be blocked by s1 in same namespace: acquired=%v err=%v", ns1bAcquired, err)
	}
}

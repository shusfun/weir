package store

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/shusfun/weir/internal/store/ent/user"
)

func openSQLiteForTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), Config{Driver: DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "weir.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// openPostgresForTest 只在 WEIR_INTEGRATION=1 时连接 deploy/test.compose.yml 的一次性容器。
// 每次新建独立数据库并在结束时删除，不触碰容器里本地开发环境使用的 gate 库。
func openPostgresForTest(t *testing.T) *Store {
	t.Helper()
	if os.Getenv("WEIR_INTEGRATION") != "1" {
		t.Skip("set WEIR_INTEGRATION=1 with deploy/test.compose.yml running")
	}
	admin, err := sql.Open("pgx", "postgres://weir:local-test-only@127.0.0.1:25432/weir?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	name := fmt.Sprintf("weir_store_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	s, err := Open(context.Background(), Config{
		Driver:   DriverPostgres,
		Postgres: PostgresConfig{Host: "127.0.0.1", Port: 25432, User: "weir", Password: "local-test-only", Database: name},
		Redis:    RedisConfig{Address: "127.0.0.1:26379", Username: "weir", Password: "local-test-only"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func backends(t *testing.T) map[string]func(*testing.T) *Store {
	return map[string]func(*testing.T) *Store{"sqlite": openSQLiteForTest, "postgres": openPostgresForTest}
}

func TestValidateRejectsIncompleteConfig(t *testing.T) {
	for _, c := range []Config{{}, {Driver: DriverSQLite}, {Driver: DriverSQLite, SQLitePath: "relative.db"}, {Driver: DriverPostgres, Postgres: PostgresConfig{Host: "h", Database: "d", User: "u"}}, {Driver: "mysql"}} {
		if c.Validate() == nil {
			t.Fatalf("%+v should be rejected", c)
		}
	}
}

func TestStoreBackends(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := context.Background()
			if err := s.Ping(ctx); err != nil {
				t.Fatal(err)
			}
			email := "admin-" + name + "-" + time.Now().Format("150405.000000") + "@example.test"
			u, err := s.Ent.User.Create().SetEmail(email).SetPasswordHash("x").SetRole(user.RoleAdmin).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Ent.User.Query().Where(user.EmailEQ(email)).Only(ctx)
			if err != nil || got.ID != u.ID || got.Role != user.RoleAdmin || got.ExpiresAt != nil {
				t.Fatalf("got %+v, %v", got, err)
			}
			testKV(t, s.KV, "test:"+name+":"+time.Now().Format("150405.000000")+":")
			testLocker(t, s.Lock, "test-"+name)
		})
	}
}

func testKV(t *testing.T, kv KV, p string) {
	ctx := context.Background()
	if _, ok, err := kv.Get(ctx, p+"missing"); ok || err != nil {
		t.Fatalf("missing key: ok=%v err=%v", ok, err)
	}
	if err := kv.Set(ctx, p+"a", "1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := kv.Get(ctx, p+"a"); !ok || v != "1" {
		t.Fatalf("get a = %q %v", v, ok)
	}
	if ok, _ := kv.SetNX(ctx, p+"a", "2", time.Minute); ok {
		t.Fatal("SetNX must not overwrite a live key")
	}
	if ok, err := kv.SetNX(ctx, p+"b", "2", time.Minute); !ok || err != nil {
		t.Fatalf("SetNX new key: %v %v", ok, err)
	}
	if v, ok, _ := kv.GetDel(ctx, p+"b"); !ok || v != "2" {
		t.Fatalf("GetDel = %q %v", v, ok)
	}
	if _, ok, _ := kv.GetDel(ctx, p+"b"); ok {
		t.Fatal("GetDel must consume the key")
	}
	for want := int64(1); want <= 3; want++ {
		if n, err := kv.Incr(ctx, p+"count", time.Minute); err != nil || n != want {
			t.Fatalf("Incr = %d %v, want %d", n, err, want)
		}
	}
	for i, want := range []int64{5000, 5250} {
		if n, err := kv.IncrBy(ctx, p+"bytes", []int64{5000, 250}[i], time.Minute); err != nil || n != want {
			t.Fatalf("IncrBy = %d %v, want %d", n, err, want)
		}
	}
	if err := kv.Del(ctx, p+"bytes"); err != nil {
		t.Fatal(err)
	}
	keys, err := kv.Keys(ctx, p, 10)
	if err != nil || len(keys) != 2 {
		t.Fatalf("Keys = %v %v", keys, err)
	}
	if _, err = kv.Keys(ctx, p, 1); !errors.Is(err, ErrTooMany) {
		t.Fatalf("Keys over limit err = %v", err)
	}
	if err = kv.Set(ctx, p+"short", "x", time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, ok, _ := kv.Get(ctx, p+"short"); ok {
		t.Fatal("expired key still readable")
	}
	if ok, _ := kv.SetNX(ctx, p+"short", "y", time.Minute); !ok {
		t.Fatal("SetNX must replace an expired key")
	}
	if err = kv.Del(ctx, p+"a", p+"count", p+"short"); err != nil {
		t.Fatal(err)
	}
	if keys, _ = kv.Keys(ctx, p, 10); len(keys) != 0 {
		t.Fatalf("keys after Del = %v", keys)
	}
}

func testLocker(t *testing.T, l Locker, name string) {
	var active, maxActive int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := l.Do(context.Background(), name, func(context.Context) error {
				n := atomic.AddInt32(&active, 1)
				for {
					m := atomic.LoadInt32(&maxActive)
					if n <= m || atomic.CompareAndSwapInt32(&maxActive, m, n) {
						break
					}
				}
				time.Sleep(10 * time.Millisecond)
				atomic.AddInt32(&active, -1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if maxActive != 1 {
		t.Fatalf("lock allowed %d concurrent holders", maxActive)
	}
}

func TestKVTTL(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := context.Background()
			prefix := fmt.Sprintf("test:ttl:%s:%d:", name, time.Now().UnixNano())
			perm, finite, expired := prefix+"perm", prefix+"finite", prefix+"expired"
			t.Cleanup(func() { _ = s.KV.Del(context.Background(), perm, finite, expired) })

			if ttl, ok, err := s.KV.TTL(ctx, prefix+"missing"); err != nil || ok || ttl != 0 {
				t.Fatalf("missing key TTL = (%v, %v, %v), want (0, false, nil)", ttl, ok, err)
			}

			if err := s.KV.Set(ctx, perm, "1", 0); err != nil {
				t.Fatal(err)
			}
			if ttl, ok, err := s.KV.TTL(ctx, perm); err != nil || !ok || ttl != 0 {
				t.Fatalf("permanent key TTL = (%v, %v, %v), want (0, true, nil)", ttl, ok, err)
			}

			if err := s.KV.Set(ctx, finite, "1", 30*time.Second); err != nil {
				t.Fatal(err)
			}
			if ttl, ok, err := s.KV.TTL(ctx, finite); err != nil || !ok || ttl <= 20*time.Second || ttl > 30*time.Second {
				t.Fatalf("finite key TTL = (%v, %v, %v), want (20s..30s], true, nil)", ttl, ok, err)
			}

			if s.Driver == DriverSQLite {
				s.Ent.KV.Create().SetID(expired).SetValue("x").SetExpiresAt(time.Now().Add(-time.Minute).UnixMilli()).ExecX(ctx)
			} else {
				deadline := time.Now().Add(3 * time.Second)
				if err := s.KV.Set(ctx, expired, "x", 20*time.Millisecond); err != nil {
					t.Fatal(err)
				}
				for {
					_, found, err := s.KV.Get(ctx, expired)
					if err != nil || time.Now().After(deadline) {
						t.Fatalf("waiting for expiry: %v", err)
					}
					if !found {
						break
					}
					time.Sleep(time.Millisecond)
				}
			}
			if ttl, ok, err := s.KV.TTL(ctx, expired); err != nil || ok || ttl != 0 {
				t.Fatalf("expired key TTL = (%v, %v, %v), want (0, false, nil)", ttl, ok, err)
			}
		})
	}
}

func TestRedisKVTTL(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	var reply string

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if !strings.HasPrefix(line, "*") {
						_, _ = c.Write([]byte("-ERR expected array\r\n"))
						return
					}
					n, err := strconv.Atoi(strings.TrimSpace(line[1:]))
					if err != nil || n < 1 {
						_, _ = c.Write([]byte("-ERR invalid array len\r\n"))
						return
					}
					args := make([]string, n)
					for i := 0; i < n; i++ {
						hdr, err := r.ReadString('\n')
						if err != nil || !strings.HasPrefix(hdr, "$") {
							return
						}
						sz, err := strconv.Atoi(strings.TrimSpace(hdr[1:]))
						if err != nil || sz < 0 {
							return
						}
						buf := make([]byte, sz+2)
						if _, err := io.ReadFull(r, buf); err != nil {
							return
						}
						args[i] = string(buf[:sz])
					}
					switch strings.ToUpper(args[0]) {
					case "PTTL":
						if len(args) != 2 || args[1] != redisRootPrefix+"sample-key" {
							_, _ = c.Write([]byte("-ERR unexpected key\r\n"))
							continue
						}
						mu.Lock()
						out := reply
						mu.Unlock()
						_, _ = c.Write([]byte(out))
					case "HELLO":
						_, _ = c.Write([]byte("*0\r\n"))
					case "QUIT":
						_, _ = c.Write([]byte("+OK\r\n"))
						return
					default:
						_, _ = c.Write([]byte("+OK\r\n"))
					}
				}
			}(conn)
		}
	}()

	client := redis.NewClient(&redis.Options{
		Addr:            ln.Addr().String(),
		Protocol:        2,
		DisableIdentity: true,
		MaxRetries:      -1,
	})
	t.Cleanup(func() { _ = client.Close() })

	kv := newRedisKV(client, redisRootPrefix)
	ctx := context.Background()
	cases := []struct {
		name    string
		resp    string
		wantTTL time.Duration
		wantOK  bool
		wantErr bool
	}{
		{name: "missing", resp: ":-2\r\n", wantTTL: 0, wantOK: false},
		{name: "permanent", resp: ":-1\r\n", wantTTL: 0, wantOK: true},
		{name: "finite", resp: ":15000\r\n", wantTTL: 15 * time.Second, wantOK: true},
		{name: "zero-boundary", resp: ":0\r\n", wantTTL: 0, wantOK: false},
		{name: "error", resp: "-ERR boom\r\n", wantTTL: 0, wantOK: false, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			reply = tc.resp
			mu.Unlock()
			gotTTL, gotOK, err := kv.TTL(ctx, "sample-key")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr=%v", err, tc.wantErr)
			}
			if gotTTL != tc.wantTTL || gotOK != tc.wantOK {
				t.Fatalf("TTL = (%v, %v), want (%v, %v)", gotTTL, gotOK, tc.wantTTL, tc.wantOK)
			}
		})
	}
}

func TestRedisKVSetNXUsesSetCommand(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	var lastArgs []string
	var reply string

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if !strings.HasPrefix(line, "*") {
						_, _ = c.Write([]byte("-ERR expected array\r\n"))
						return
					}
					n, err := strconv.Atoi(strings.TrimSpace(line[1:]))
					if err != nil || n < 1 {
						_, _ = c.Write([]byte("-ERR invalid array len\r\n"))
						return
					}
					args := make([]string, n)
					for i := 0; i < n; i++ {
						hdr, err := r.ReadString('\n')
						if err != nil || !strings.HasPrefix(hdr, "$") {
							return
						}
						sz, err := strconv.Atoi(strings.TrimSpace(hdr[1:]))
						if err != nil || sz < 0 {
							return
						}
						buf := make([]byte, sz+2)
						if _, err := io.ReadFull(r, buf); err != nil {
							return
						}
						args[i] = string(buf[:sz])
					}
					cmd := strings.ToUpper(args[0])
					switch cmd {
					case "SETNX":
						mu.Lock()
						lastArgs = append([]string(nil), args...)
						mu.Unlock()
						_, _ = c.Write([]byte("-NOPERM User weir has no permissions to run the 'setnx' command\r\n"))
					case "SET":
						mu.Lock()
						lastArgs = append([]string(nil), args...)
						out := reply
						mu.Unlock()
						_, _ = c.Write([]byte(out))
					case "HELLO":
						_, _ = c.Write([]byte("*0\r\n"))
					case "QUIT":
						_, _ = c.Write([]byte("+OK\r\n"))
						return
					default:
						_, _ = c.Write([]byte("+OK\r\n"))
					}
				}
			}(conn)
		}
	}()

	client := redis.NewClient(&redis.Options{
		Addr:            ln.Addr().String(),
		Protocol:        2,
		DisableIdentity: true,
		MaxRetries:      -1,
	})
	t.Cleanup(func() { _ = client.Close() })

	kv := newRedisKV(client, redisRootPrefix)
	ctx := context.Background()

	cases := []struct {
		name     string
		ttl      time.Duration
		resp     string
		wantOK   bool
		wantErr  bool
		wantArgs []string
	}{
		{
			name:     "ttl_zero_created",
			ttl:      0,
			resp:     "+OK\r\n",
			wantOK:   true,
			wantArgs: []string{"set", redisRootPrefix + "k0", "v0", "nx"},
		},
		{
			name:     "ttl_zero_exists",
			ttl:      0,
			resp:     "$-1\r\n",
			wantOK:   false,
			wantArgs: []string{"set", redisRootPrefix + "k0", "v0", "nx"},
		},
		{
			name:     "ttl_positive_created",
			ttl:      30 * time.Second,
			resp:     "+OK\r\n",
			wantOK:   true,
			wantArgs: []string{"set", redisRootPrefix + "k0", "v0", "ex", "30", "nx"},
		},
		{
			name:     "ttl_positive_exists",
			ttl:      30 * time.Second,
			resp:     "$-1\r\n",
			wantOK:   false,
			wantArgs: []string{"set", redisRootPrefix + "k0", "v0", "ex", "30", "nx"},
		},
		{
			name:    "redis_error",
			ttl:     0,
			resp:    "-ERR boom\r\n",
			wantOK:  false,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			reply = tc.resp
			lastArgs = nil
			mu.Unlock()

			ok, err := kv.SetNX(ctx, "k0", "v0", tc.ttl)
			if (err != nil) != tc.wantErr {
				t.Fatalf("SetNX err = %v, wantErr=%v", err, tc.wantErr)
			}
			if ok != tc.wantOK {
				t.Fatalf("SetNX ok = %v, want %v (err=%v)", ok, tc.wantOK, err)
			}
			mu.Lock()
			got := append([]string(nil), lastArgs...)
			mu.Unlock()
			if len(got) == 0 || !strings.EqualFold(got[0], "SET") {
				t.Fatalf("expected SET command, got args=%v", got)
			}
			if len(tc.wantArgs) > 0 {
				if len(got) != len(tc.wantArgs) {
					t.Fatalf("args = %v, want %v", got, tc.wantArgs)
				}
				for i := range tc.wantArgs {
					if !strings.EqualFold(got[i], tc.wantArgs[i]) {
						t.Fatalf("args[%d] = %q, want %q (all=%v)", i, got[i], tc.wantArgs[i], got)
					}
				}
			}
		})
	}
}

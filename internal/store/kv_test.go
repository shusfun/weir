package store

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/kv"
)

func TestKVMGet(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := t.Context()
			prefix := fmt.Sprintf("test:mget:%d:", time.Now().UnixNano())
			key, expired := prefix+"live", prefix+"expired"
			t.Cleanup(func() { _ = s.KV.Del(context.Background(), key, expired) })
			if err := s.KV.Set(ctx, key, "", time.Minute); err != nil {
				t.Fatal(err)
			}
			if s.Driver == DriverSQLite {
				s.Ent.KV.Create().SetID(expired).SetValue("expired").SetExpiresAt(time.Now().Add(-time.Minute).UnixMilli()).ExecX(ctx)
			} else {
				deadline := time.Now().Add(3 * time.Second)
				if err := s.KV.Set(ctx, expired, "expired", time.Millisecond); err != nil {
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
			if result, err := s.KV.MGet(ctx); err != nil || result == nil || len(result) != 0 {
				t.Fatalf("empty MGet = %#v, %v", result, err)
			}
			keys := []string{key, key, expired}
			for i := range 501 {
				keys = append(keys, fmt.Sprintf("%smissing%d", prefix, i))
			}
			other := keys[len(keys)-1]
			if err := s.KV.Set(ctx, other, "end", time.Minute); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.KV.Del(context.Background(), other) })
			measured, metrics := ObserveQueries(ctx)
			got, err := s.KV.MGet(measured, keys...)
			if want := map[string]string{key: "", other: "end"}; err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("MGet = %#v, %v, want %#v", got, err, want)
			}
			if s.Driver == DriverSQLite {
				if count := metrics.Count.Load(); count != 2 {
					t.Fatalf("sql_count = %d, want 2", count)
				}
				if !s.Ent.KV.Query().Where(kv.IDEQ(expired)).ExistX(ctx) {
					t.Fatal("expired row should be excluded without being deleted")
				}
			}
		})
	}
}

func TestKVKeysPageContract(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := context.Background()
			prefix := fmt.Sprintf("page:%d:", time.Now().UnixNano())
			for _, suffix := range []string{"a", "b", "c", "d", "e"} {
				if err := s.KV.Set(ctx, prefix+suffix, suffix, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			var keys []string
			cursor := ""
			for page := 0; ; page++ {
				if page >= 10 {
					t.Fatal("pagination did not terminate")
				}
				batch, next, err := s.KV.KeysPage(ctx, prefix, cursor, 2)
				if err != nil {
					t.Fatal(err)
				}
				keys = append(keys, batch...)
				if next == "" {
					break
				}
				if next == cursor {
					t.Fatalf("pagination cursor did not advance: %q", cursor)
				}
				cursor = next
			}
			if len(keys) != 5 {
				t.Fatalf("got %d keys, want 5: %v", len(keys), keys)
			}
			seen := make(map[string]bool, len(keys))
			for _, key := range keys {
				if len(key) < len(prefix) || key[:len(prefix)] != prefix || seen[key] {
					t.Fatalf("invalid or duplicate key %q", key)
				}
				seen[key] = true
			}
		})
	}
}

func TestKVDelPrefixContract(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := t.Context()
			if err := s.KV.DelPrefix(ctx, ""); err == nil {
				t.Fatal("expected error for empty prefix")
			}
			base := fmt.Sprintf("delprefix:%d:", time.Now().UnixNano())
			targetPrefix := base + "1:"
			deleteKeys := []string{
				targetPrefix + "a",
				targetPrefix + "b",
				targetPrefix + "nested:c",
			}
			keepKeys := []string{
				base + "10:a",
				base + "2:a",
			}
			t.Cleanup(func() {
				_ = s.KV.Del(context.Background(), append(append([]string{}, deleteKeys...), keepKeys...)...)
			})
			for _, k := range append(append([]string{}, deleteKeys...), keepKeys...) {
				if err := s.KV.Set(ctx, k, "v", time.Minute); err != nil {
					t.Fatalf("seed %s: %v", k, err)
				}
			}
			if err := s.KV.DelPrefix(ctx, targetPrefix); err != nil {
				t.Fatalf("DelPrefix: %v", err)
			}
			for _, k := range deleteKeys {
				if _, found, err := s.KV.Get(ctx, k); err != nil || found {
					t.Fatalf("key %s should be deleted: found=%v err=%v", k, found, err)
				}
			}
			for _, k := range keepKeys {
				if _, found, err := s.KV.Get(ctx, k); err != nil || !found {
					t.Fatalf("key %s should remain: found=%v err=%v", k, found, err)
				}
			}
		})
	}
}

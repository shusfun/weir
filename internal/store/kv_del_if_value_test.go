package store

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKVDelIfValue(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := t.Context()
			prefix := fmt.Sprintf("test:delifvalue:%d:", time.Now().UnixNano())
			key := prefix + "claim"
			emptyKey := prefix + "empty"
			expiredKey := prefix + "expired"
			raceKey := prefix + "race"
			t.Cleanup(func() {
				_ = s.KV.Del(context.Background(), key, emptyKey, expiredKey, raceKey)
			})

			// Missing key returns (false, nil).
			if deleted, err := s.KV.DelIfValue(ctx, key, "v1"); err != nil || deleted {
				t.Fatalf("missing key DelIfValue = (%v, %v), want (false, nil)", deleted, err)
			}
			// Missing key must not match empty value either.
			if deleted, err := s.KV.DelIfValue(ctx, emptyKey, ""); err != nil || deleted {
				t.Fatalf("missing key empty DelIfValue = (%v, %v), want (false, nil)", deleted, err)
			}

			// Value mismatch leaves the key intact.
			if err := s.KV.Set(ctx, key, "owner-a", time.Minute); err != nil {
				t.Fatal(err)
			}
			if deleted, err := s.KV.DelIfValue(ctx, key, "owner-b"); err != nil || deleted {
				t.Fatalf("mismatch DelIfValue = (%v, %v), want (false, nil)", deleted, err)
			}
			if got, ok, err := s.KV.Get(ctx, key); err != nil || !ok || got != "owner-a" {
				t.Fatalf("key after mismatch = (%q, %v, %v), want (owner-a, true, nil)", got, ok, err)
			}

			// Matching value deletes atomically.
			if deleted, err := s.KV.DelIfValue(ctx, key, "owner-a"); err != nil || !deleted {
				t.Fatalf("matching DelIfValue = (%v, %v), want (true, nil)", deleted, err)
			}
			if _, ok, err := s.KV.Get(ctx, key); err != nil || ok {
				t.Fatalf("key after matching delete = (ok=%v, err=%v), want absent", ok, err)
			}

			// Existing empty value matches "" and deletes.
			if err := s.KV.Set(ctx, emptyKey, "", time.Minute); err != nil {
				t.Fatal(err)
			}
			if deleted, err := s.KV.DelIfValue(ctx, emptyKey, ""); err != nil || !deleted {
				t.Fatalf("empty value DelIfValue = (%v, %v), want (true, nil)", deleted, err)
			}

			// Expired key with matching value returns (false, nil).
			if s.Driver == DriverSQLite {
				s.Ent.KV.Create().SetID(expiredKey).SetValue("stale").SetExpiresAt(time.Now().Add(-time.Minute).UnixMilli()).ExecX(ctx)
			} else {
				deadline := time.Now().Add(3 * time.Second)
				if err := s.KV.Set(ctx, expiredKey, "stale", time.Millisecond); err != nil {
					t.Fatal(err)
				}
				for {
					_, found, err := s.KV.Get(ctx, expiredKey)
					if err != nil || time.Now().After(deadline) {
						t.Fatalf("waiting for expiry: %v", err)
					}
					if !found {
						break
					}
					time.Sleep(time.Millisecond)
				}
			}
			if deleted, err := s.KV.DelIfValue(ctx, expiredKey, "stale"); err != nil || deleted {
				t.Fatalf("expired key DelIfValue = (%v, %v), want (false, nil)", deleted, err)
			}

			// Concurrent deletes with matching value succeed exactly once.
			if err := s.KV.Set(ctx, raceKey, "tok", time.Minute); err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			var wins atomic.Int32
			for range 12 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					deleted, err := s.KV.DelIfValue(ctx, raceKey, "tok")
					if err != nil {
						t.Errorf("concurrent DelIfValue error: %v", err)
						return
					}
					if deleted {
						wins.Add(1)
					}
				}()
			}
			close(start)
			wg.Wait()
			if got := wins.Load(); got != 1 {
				t.Fatalf("concurrent DelIfValue wins = %d, want 1", got)
			}
		})
	}
}

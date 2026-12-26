package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

func TestPoolChurnDefaultsUnit(t *testing.T) {
	const wantIdleSeconds = 300 // Matches DefaultPoolIdleSeconds.

	eff := (PoolConfig{}).Effective()
	if eff.MaxIdle != eff.MaxOpen {
		t.Fatalf("default MaxIdle=%d, want equal to MaxOpen=%d", eff.MaxIdle, eff.MaxOpen)
	}
	if eff.IdleSeconds != wantIdleSeconds {
		t.Fatalf("default IdleSeconds=%d, want %d", eff.IdleSeconds, wantIdleSeconds)
	}

	narrowed := (PoolConfig{MaxOpen: 4}).Effective()
	if narrowed.MaxOpen != 4 || narrowed.MaxIdle != 4 || narrowed.IdleSeconds != wantIdleSeconds {
		t.Fatalf("MaxOpen=4 effective=%+v, want MaxOpen=4 MaxIdle=4 IdleSeconds=%d", narrowed, wantIdleSeconds)
	}

	explicit := (PoolConfig{MaxOpen: 10, MaxIdle: 3, LifetimeSeconds: 900, IdleSeconds: 120}).Effective()
	if explicit.MaxOpen != 10 || explicit.MaxIdle != 3 || explicit.LifetimeSeconds != 900 || explicit.IdleSeconds != 120 {
		t.Fatalf("explicit effective=%+v, want explicit values preserved", explicit)
	}
}

func TestPostgresPoolChurnRepro(t *testing.T) {
	s := openPostgresForTest(t)
	lockPG, ok := s.Lock.(pgLocker)
	if !ok {
		t.Fatalf("expected pgLocker for postgres store, got %T", s.Lock)
	}

	const (
		goroutines = 16
		loops      = 50
	)
	ctx := context.Background()

	runBurst := func(name string, fn func(g, i int) error) {
		t.Helper()
		start := make(chan struct{})
		errs := make(chan error, goroutines)
		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				for i := 0; i < loops; i++ {
					if err := fn(id, i); err != nil {
						errs <- fmt.Errorf("%s g=%d i=%d: %w", name, id, i, err)
						return
					}
				}
			}(g)
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	}

	// Business pool burst: concurrent simple Ent queries exceed legacy MaxIdle=2.
	runBurst("query", func(g, i int) error {
		_, err := s.Ent.User.Query().Count(ctx)
		return err
	})

	// Lock pool burst: distinct lock names allow >2 concurrent lock connections.
	runBurst("lock", func(g, i int) error {
		return s.Lock.Do(ctx, fmt.Sprintf("pool-churn-%d", g), func(fnCtx context.Context) error {
			_, err := s.Ent.User.Query().Count(fnCtx)
			return err
		})
	})

	bizStats := s.DB.Stats()
	lockStats := lockPG.db.Stats()
	t.Logf("business pool: max_open=%d open=%d max_idle_closed=%d max_idle_time_closed=%d max_lifetime_closed=%d",
		bizStats.MaxOpenConnections, bizStats.OpenConnections, bizStats.MaxIdleClosed, bizStats.MaxIdleTimeClosed, bizStats.MaxLifetimeClosed)
	t.Logf("lock pool: max_open=%d open=%d max_idle_closed=%d max_idle_time_closed=%d max_lifetime_closed=%d",
		lockStats.MaxOpenConnections, lockStats.OpenConnections, lockStats.MaxIdleClosed, lockStats.MaxIdleTimeClosed, lockStats.MaxLifetimeClosed)

	if bizStats.MaxIdleClosed != 0 {
		t.Errorf("business pool MaxIdleClosed=%d, want 0", bizStats.MaxIdleClosed)
	}
	if lockStats.MaxIdleClosed != 0 {
		t.Errorf("lock pool MaxIdleClosed=%d, want 0", lockStats.MaxIdleClosed)
	}
}

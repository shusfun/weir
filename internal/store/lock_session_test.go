package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalLockerHoldSessionMutexAndCancel(t *testing.T) {
	locker := newLocalLocker()

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- locker.HoldSession(t.Context(), "session-a", 10*time.Millisecond, func(ctx context.Context) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	<-entered

	// Contending HoldSession on the same name respects ctx cancellation.
	waitCtx, waitCancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer waitCancel()
	if err := locker.HoldSession(waitCtx, "session-a", 10*time.Millisecond, func(context.Context) error {
		t.Error("cancelled waiter entered session")
		return nil
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}

	// Independent lock name does not block.
	if err := locker.HoldSession(t.Context(), "session-b", 0, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("independent session failed: %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("holder failed: %v", err)
	}

	// Active holder responds to parent context cancellation.
	holderCtx, holderCancel := context.WithCancel(t.Context())
	defer holderCancel()
	started := make(chan struct{})
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- locker.HoldSession(holderCtx, "session-a", 10*time.Millisecond, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	<-started
	holderCancel()
	if err := <-holderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// ── Fake PostgreSQL advisory-lock driver for race-safe pgLocker unit tests ──

type fakePGCluster struct {
	mu           sync.Mutex
	held         map[int64]*fakePGConn
	conns        []*fakePGConn
	failProbeAt  atomic.Int64 // 0 = never fail; N > 0 = fail on N-th SELECT 1
	probeCalls   atomic.Int64
	unlockCalls  atomic.Int64
	closedBadCnt atomic.Int64
}

func newFakePGCluster() *fakePGCluster {
	return &fakePGCluster{held: make(map[int64]*fakePGConn)}
}

func (c *fakePGCluster) openDB(t *testing.T) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&fakePGConnector{cluster: c})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type fakePGConnector struct{ cluster *fakePGCluster }

func (c *fakePGConnector) Connect(context.Context) (driver.Conn, error) {
	conn := &fakePGConn{cluster: c.cluster}
	c.cluster.mu.Lock()
	c.cluster.conns = append(c.cluster.conns, conn)
	c.cluster.mu.Unlock()
	return conn, nil
}

func (c *fakePGConnector) Driver() driver.Driver { return nil }

type fakePGConn struct {
	cluster *fakePGCluster
	mu      sync.Mutex
	closed  bool
	tainted bool
}

func (c *fakePGConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("not implemented")
}

func (c *fakePGConn) Begin() (driver.Tx, error) {
	return nil, errors.New("not implemented")
}

func (c *fakePGConn) Close() error {
	c.mu.Lock()
	wasClosed := c.closed
	wasTainted := c.tainted
	c.closed = true
	c.mu.Unlock()
	if !wasClosed && wasTainted {
		c.cluster.closedBadCnt.Add(1)
	}
	// Closing physical session releases any held advisory locks, just like PostgreSQL.
	c.cluster.mu.Lock()
	for k, owner := range c.cluster.held {
		if owner == c {
			delete(c.cluster.held, k)
		}
	}
	c.cluster.mu.Unlock()
	return nil
}

func (c *fakePGConn) ResetSession(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.tainted {
		return driver.ErrBadConn
	}
	return nil
}

func (c *fakePGConn) IsValid() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed && !c.tainted
}

// CheckNamedValue allows database/sql to call ResetSession / discard via Raw.
func (c *fakePGConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.closed || c.tainted {
		c.mu.Unlock()
		return nil, driver.ErrBadConn
	}
	c.mu.Unlock()

	switch {
	case strings.Contains(query, "pg_try_advisory_lock"):
		key := args[0].Value.(int64)
		c.cluster.mu.Lock()
		_, busy := c.cluster.held[key]
		if !busy {
			c.cluster.held[key] = c
		}
		c.cluster.mu.Unlock()
		return &fakeSingleRow{cols: []string{"pg_try_advisory_lock"}, val: !busy}, nil

	case strings.Contains(query, "pg_advisory_unlock"):
		key := args[0].Value.(int64)
		c.cluster.unlockCalls.Add(1)
		c.cluster.mu.Lock()
		owner, ok := c.cluster.held[key]
		unlocked := ok && owner == c
		if unlocked {
			delete(c.cluster.held, key)
		}
		c.cluster.mu.Unlock()
		return &fakeSingleRow{cols: []string{"pg_advisory_unlock"}, val: unlocked}, nil

	case strings.TrimSpace(query) == "SELECT 1":
		n := c.cluster.probeCalls.Add(1)
		if failAt := c.cluster.failProbeAt.Load(); failAt > 0 && n >= failAt {
			c.mu.Lock()
			c.tainted = true
			c.mu.Unlock()
			return nil, errors.New("simulated connection drop")
		}
		return &fakeSingleRow{cols: []string{"?column?"}, val: int64(1)}, nil

	default:
		return nil, errors.New("unexpected query: " + query)
	}
}

type fakeSingleRow struct {
	cols []string
	val  driver.Value
	read bool
}

func (r *fakeSingleRow) Columns() []string { return r.cols }
func (r *fakeSingleRow) Close() error      { return nil }
func (r *fakeSingleRow) Next(dest []driver.Value) error {
	if r.read {
		return io.EOF
	}
	r.read = true
	dest[0] = r.val
	return nil
}

func TestPgLockerHoldSessionProbeAndCancel(t *testing.T) {
	t.Run("probes_and_clean_unlock", func(t *testing.T) {
		cluster := newFakePGCluster()
		locker := pgLocker{db: cluster.openDB(t)}

		err := locker.HoldSession(t.Context(), "sess-clean", 10*time.Millisecond, func(ctx context.Context) error {
			deadline := time.Now().Add(time.Second)
			for cluster.probeCalls.Load() < 3 {
				if time.Now().After(deadline) {
					return errors.New("expected periodic SELECT 1 probes")
				}
				time.Sleep(5 * time.Millisecond)
			}
			return ctx.Err()
		})
		if err != nil {
			t.Fatalf("HoldSession failed: %v", err)
		}
		if cluster.unlockCalls.Load() != 1 {
			t.Fatalf("expected 1 unlock call, got %d", cluster.unlockCalls.Load())
		}
	})

	t.Run("probe_failure_cancels_fn_and_discards_conn", func(t *testing.T) {
		cluster := newFakePGCluster()
		cluster.failProbeAt.Store(2)
		locker := pgLocker{db: cluster.openDB(t)}

		var fnStopped atomic.Bool
		err := locker.HoldSession(t.Context(), "sess-drop", 10*time.Millisecond, func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				fnStopped.Store(true)
				return ctx.Err()
			case <-time.After(2 * time.Second):
				return errors.New("fn was not cancelled after probe failure")
			}
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if !fnStopped.Load() {
			t.Fatal("expected fn to stop on subCtx cancellation")
		}
		// Probe failure must discard the connection instead of calling pg_advisory_unlock on a broken session.
		if cluster.unlockCalls.Load() != 0 {
			t.Fatalf("expected 0 unlock calls after probe failure, got %d", cluster.unlockCalls.Load())
		}
		// Reset failure injection and verify lock is free for a subsequent session.
		cluster.failProbeAt.Store(0)
		if err := locker.HoldSession(t.Context(), "sess-drop", 0, func(context.Context) error { return nil }); err != nil {
			t.Fatalf("lock remained stuck after discarded conn: %v", err)
		}
	})

	t.Run("mutual_exclusion_and_waiter_cancel", func(t *testing.T) {
		cluster := newFakePGCluster()
		locker := pgLocker{db: cluster.openDB(t)}

		var active, maxActive atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := locker.HoldSession(t.Context(), "sess-mutex", 8*time.Millisecond, func(ctx context.Context) error {
					cur := active.Add(1)
					for {
						prev := maxActive.Load()
						if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
							break
						}
					}
					time.Sleep(25 * time.Millisecond)
					active.Add(-1)
					return nil
				})
				if err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if maxActive.Load() != 1 {
			t.Fatalf("expected mutual exclusion (maxActive=1), got %d", maxActive.Load())
		}
	})
}

func TestPostgresHoldSessionIntegration(t *testing.T) {
	s := openPostgresForTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.Lock.HoldSession(ctx, "pg-session-int", 20*time.Millisecond, func(subCtx context.Context) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-subCtx.Done():
				return subCtx.Err()
			}
		})
	}()
	<-entered

	waitCtx, waitCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer waitCancel()
	if err := s.Lock.HoldSession(waitCtx, "pg-session-int", 20*time.Millisecond, func(context.Context) error {
		t.Error("contending HoldSession acquired held lock")
		return nil
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded while held, got %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("HoldSession failed: %v", err)
	}
}

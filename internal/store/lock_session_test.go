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
	mu                sync.Mutex
	held              map[int64]*fakePGConn
	heldCount         map[int64]int
	conns             []*fakePGConn
	onConnect         func(ctx context.Context) error
	failProbeAt       atomic.Int64 // 0 = never fail; N > 0 = fail on N-th SELECT 1
	probeCalls        atomic.Int64
	unlockCalls       atomic.Int64
	closedBadCnt      atomic.Int64
	closedWithHeldCnt atomic.Int64
}

func newFakePGCluster() *fakePGCluster {
	return &fakePGCluster{
		held:      make(map[int64]*fakePGConn),
		heldCount: make(map[int64]int),
	}
}

func (c *fakePGCluster) openDB(t *testing.T) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&fakePGConnector{cluster: c})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type fakePGConnector struct{ cluster *fakePGCluster }

func (c *fakePGConnector) Connect(ctx context.Context) (driver.Conn, error) {
	c.cluster.mu.Lock()
	hook := c.cluster.onConnect
	c.cluster.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return nil, err
		}
	}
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
	heldAny := false
	for k, owner := range c.cluster.held {
		if owner == c {
			heldAny = true
			delete(c.cluster.held, k)
			delete(c.cluster.heldCount, k)
		}
	}
	c.cluster.mu.Unlock()
	if !wasClosed && heldAny {
		c.cluster.closedWithHeldCnt.Add(1)
	}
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
		owner, busy := c.cluster.held[key]
		acquired := !busy || owner == c
		if acquired {
			c.cluster.held[key] = c
			c.cluster.heldCount[key]++
		}
		c.cluster.mu.Unlock()
		return &fakeSingleRow{cols: []string{"pg_try_advisory_lock"}, val: acquired}, nil

	case strings.Contains(query, "pg_advisory_unlock"):
		key := args[0].Value.(int64)
		c.cluster.unlockCalls.Add(1)
		c.cluster.mu.Lock()
		owner, ok := c.cluster.held[key]
		unlocked := ok && owner == c
		if unlocked {
			c.cluster.heldCount[key]--
			if c.cluster.heldCount[key] <= 0 {
				delete(c.cluster.held, key)
				delete(c.cluster.heldCount, key)
			}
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
		locker := newPGLocker(cluster.openDB(t), redisRootPrefix)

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
		locker := newPGLocker(cluster.openDB(t), redisRootPrefix)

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
		locker := newPGLocker(cluster.openDB(t), redisRootPrefix)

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

func TestLocalLockerTryDo(t *testing.T) {
	locker := newLocalLocker()
	wantErr := errors.New("fn failed")

	// 已取消的 ctx 即使锁空闲也不执行 fn。
	cancelledCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	acquired, err := locker.TryDo(cancelledCtx, "try-cancel-pre", time.Second, func(context.Context) error {
		t.Fatal("cancelled ctx entered fn")
		return nil
	})
	if acquired || !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled TryDo = (%v, %v), want (false, context.Canceled)", acquired, err)
	}

	// 占住锁，测试 wait <= 0、wait 超时与等待期间取消。
	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- locker.Do(t.Context(), "try-busy", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	for _, w := range []time.Duration{0, -5 * time.Millisecond} {
		acquired, err = locker.TryDo(t.Context(), "try-busy", w, func(context.Context) error {
			t.Fatal("non-blocking TryDo entered fn while held")
			return nil
		})
		if acquired || err != nil {
			t.Fatalf("TryDo(wait=%v) while held = (%v, %v), want (false, nil)", w, acquired, err)
		}
	}

	acquired, err = locker.TryDo(t.Context(), "try-busy", 20*time.Millisecond, func(context.Context) error {
		t.Fatal("timed-out TryDo entered fn")
		return nil
	})
	if acquired || err != nil {
		t.Fatalf("timed-out TryDo = (%v, %v), want (false, nil)", acquired, err)
	}

	waitCtx, waitCancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(15 * time.Millisecond)
		waitCancel()
	}()
	acquired, err = locker.TryDo(waitCtx, "try-busy", time.Second, func(context.Context) error {
		t.Fatal("cancelled waiter entered fn")
		return nil
	})
	if acquired || !errors.Is(err, context.Canceled) {
		t.Fatalf("wait-cancelled TryDo = (%v, %v), want (false, context.Canceled)", acquired, err)
	}

	close(release)
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}

	// 拿到锁后 fn 运行超过 wait 仍使用未截断的原 ctx。
	acquired, err = locker.TryDo(t.Context(), "try-busy", 15*time.Millisecond, func(fnCtx context.Context) error {
		time.Sleep(40 * time.Millisecond)
		return fnCtx.Err()
	})
	if !acquired || err != nil {
		t.Fatalf("long fn after TryDo acquire = (%v, %v), want (true, nil)", acquired, err)
	}

	// fn 返回业务错误时 acquired 必须为 true。
	acquired, err = locker.TryDo(t.Context(), "try-busy", 0, func(context.Context) error {
		return wantErr
	})
	if !acquired || !errors.Is(err, wantErr) {
		t.Fatalf("fn error TryDo = (%v, %v), want (true, %v)", acquired, err, wantErr)
	}
}

func TestPgLockerTryDo(t *testing.T) {
	cluster := newFakePGCluster()
	locker := newPGLocker(cluster.openDB(t), redisRootPrefix)
	wantErr := errors.New("pg fn failed")

	// 已取消 ctx 不执行 fn。
	cancelledCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	acquired, err := locker.TryDo(cancelledCtx, "pg-try", time.Second, func(context.Context) error {
		t.Fatal("pre-cancelled pg TryDo entered fn")
		return nil
	})
	if acquired || !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled pg TryDo = (%v, %v), want (false, context.Canceled)", acquired, err)
	}

	// 空闲时 wait <= 0 立即成功，fn 执行超过 wait 也不被截断。
	acquired, err = locker.TryDo(t.Context(), "pg-try", 0, func(fnCtx context.Context) error {
		time.Sleep(25 * time.Millisecond)
		return fnCtx.Err()
	})
	if !acquired || err != nil {
		t.Fatalf("free non-blocking pg TryDo = (%v, %v), want (true, nil)", acquired, err)
	}
	acquired, err = locker.TryDo(t.Context(), "pg-try", 15*time.Millisecond, func(fnCtx context.Context) error {
		time.Sleep(40 * time.Millisecond)
		return fnCtx.Err()
	})
	if !acquired || err != nil {
		t.Fatalf("long fn pg TryDo = (%v, %v), want (true, nil)", acquired, err)
	}

	// 占住锁，验证非阻塞/超时返回 (false, nil) 与等待取消返回 (false, context.Canceled)。
	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- locker.Do(t.Context(), "pg-try", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	acquired, err = locker.TryDo(t.Context(), "pg-try", 0, func(context.Context) error {
		t.Fatal("non-blocking pg TryDo entered fn while held")
		return nil
	})
	if acquired || err != nil {
		t.Fatalf("held non-blocking pg TryDo = (%v, %v), want (false, nil)", acquired, err)
	}

	acquired, err = locker.TryDo(t.Context(), "pg-try", 40*time.Millisecond, func(context.Context) error {
		t.Fatal("timed-out pg TryDo entered fn")
		return nil
	})
	if acquired || err != nil {
		t.Fatalf("timed-out pg TryDo = (%v, %v), want (false, nil)", acquired, err)
	}

	waitCtx, waitCancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(20 * time.Millisecond)
		waitCancel()
	}()
	acquired, err = locker.TryDo(waitCtx, "pg-try", time.Second, func(context.Context) error {
		t.Fatal("cancelled pg waiter entered fn")
		return nil
	})
	if acquired || !errors.Is(err, context.Canceled) {
		t.Fatalf("wait-cancelled pg TryDo = (%v, %v), want (false, context.Canceled)", acquired, err)
	}

	close(release)
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}

	// 释放后立即可用，fn 报错仍返回 (true, err) 并正确解锁。
	acquired, err = locker.TryDo(t.Context(), "pg-try", 0, func(context.Context) error {
		return wantErr
	})
	if !acquired || !errors.Is(err, wantErr) {
		t.Fatalf("fn error pg TryDo = (%v, %v), want (true, %v)", acquired, err, wantErr)
	}
	acquired, err = locker.TryDo(t.Context(), "pg-try", 0, func(context.Context) error { return nil })
	if !acquired || err != nil {
		t.Fatalf("re-acquire after error = (%v, %v), want (true, nil)", acquired, err)
	}

	reservedSlots := func(l pgLocker) int {
		l.gate.mu.Lock()
		defer l.gate.mu.Unlock()
		return l.gate.reserved
	}

	// MaxOpenConns=1 下连接池被占满时，wait <= 0 必须非阻塞立即返回 (false, nil)。
	t.Run("max_open_conns_1_nonblocking", func(t *testing.T) {
		c := newFakePGCluster()
		db := c.openDB(t)
		db.SetMaxOpenConns(1)
		l := newPGLocker(db, redisRootPrefix)

		poolHeld := make(chan struct{})
		poolRelease := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- l.Do(t.Context(), "pool-lock-a", func(context.Context) error {
				close(poolHeld)
				<-poolRelease
				return nil
			})
		}()
		<-poolHeld

		for _, w := range []time.Duration{0, -5 * time.Millisecond} {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			start := time.Now()
			ok, tryErr := l.TryDo(ctx, "pool-lock-b", w, func(context.Context) error {
				t.Fatal("non-blocking TryDo entered fn while MaxOpenConns(1) pool exhausted")
				return nil
			})
			elapsed := time.Since(start)
			cancel()
			if ok || tryErr != nil {
				t.Fatalf("TryDo(wait=%v) on exhausted pool = (%v, %v), want (false, nil)", w, ok, tryErr)
			}
			if elapsed >= 100*time.Millisecond {
				t.Fatalf("TryDo(wait=%v) blocked for %v on exhausted pool", w, elapsed)
			}
		}

		close(poolRelease)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := reservedSlots(l); got != 0 {
			t.Fatalf("reserved slots after release = %d, want 0", got)
		}
		ok, err := l.TryDo(t.Context(), "pool-lock-b", 0, func(context.Context) error { return nil })
		if !ok || err != nil {
			t.Fatalf("TryDo after pool release = (%v, %v), want (true, nil)", ok, err)
		}
		if got := reservedSlots(l); got != 0 {
			t.Fatalf("reserved slots after re-acquire = %d, want 0", got)
		}
	})

	// 裸字面量 pgLocker{db: db}（gate == nil）在 MaxOpenConns=1 占满时也应立即返回 (false, nil)。
	t.Run("max_open_conns_1_bare_literal", func(t *testing.T) {
		c := newFakePGCluster()
		db := c.openDB(t)
		db.SetMaxOpenConns(1)
		l := pgLocker{db: db}

		poolHeld := make(chan struct{})
		poolRelease := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- l.Do(t.Context(), "bare-lock-a", func(context.Context) error {
				close(poolHeld)
				<-poolRelease
				return nil
			})
		}()
		<-poolHeld

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		start := time.Now()
		ok, tryErr := l.TryDo(ctx, "bare-lock-b", 0, func(context.Context) error {
			t.Fatal("bare pgLocker TryDo entered fn while pool exhausted")
			return nil
		})
		elapsed := time.Since(start)
		cancel()
		if ok || tryErr != nil {
			t.Fatalf("bare pgLocker TryDo = (%v, %v), want (false, nil)", ok, tryErr)
		}
		if elapsed >= 100*time.Millisecond {
			t.Fatalf("bare pgLocker TryDo blocked for %v", elapsed)
		}

		close(poolRelease)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		ok, tryErr = l.TryDo(t.Context(), "bare-lock-b", 0, func(context.Context) error { return nil })
		if !ok || tryErr != nil {
			t.Fatalf("bare pgLocker TryDo after release = (%v, %v), want (true, nil)", ok, tryErr)
		}
	})

	// MaxOpenConns=1 冷池建连中，另一个 TryDo(wait=0) 立即返回 (false, nil)，且原建连方能正常完成。
	t.Run("max_open_conns_1_cold_pool_connect", func(t *testing.T) {
		c := newFakePGCluster()
		connectStarted := make(chan struct{})
		allowConnect := make(chan struct{})
		var connectCalls atomic.Int32
		var firstOnce sync.Once
		c.onConnect = func(ctx context.Context) error {
			connectCalls.Add(1)
			var err error
			firstOnce.Do(func() {
				close(connectStarted)
				select {
				case <-allowConnect:
				case <-ctx.Done():
					err = ctx.Err()
				}
			})
			return err
		}
		db := c.openDB(t)
		db.SetMaxOpenConns(1)
		l := newPGLocker(db, redisRootPrefix)

		entered := make(chan struct{})
		poolRelease := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- l.Do(t.Context(), "cold-a", func(context.Context) error {
				close(entered)
				<-poolRelease
				return nil
			})
		}()
		<-connectStarted

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		start := time.Now()
		ok, tryErr := l.TryDo(ctx, "cold-b", 0, func(context.Context) error {
			t.Fatal("cold-pool TryDo entered fn while connect in flight")
			return nil
		})
		elapsed := time.Since(start)
		cancel()
		if ok || tryErr != nil {
			t.Fatalf("cold-pool TryDo = (%v, %v), want (false, nil)", ok, tryErr)
		}
		if elapsed >= 100*time.Millisecond {
			t.Fatalf("cold-pool TryDo blocked for %v", elapsed)
		}
		if got := connectCalls.Load(); got != 1 {
			t.Fatalf("connectCalls = %d, want 1 (TryDo must not open conn)", got)
		}

		close(allowConnect)
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("holder failed to finish cold connect and acquire lock")
		}
		close(poolRelease)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := reservedSlots(l); got != 0 {
			t.Fatalf("reserved slots after cold release = %d, want 0", got)
		}

		start = time.Now()
		ok, tryErr = l.TryDo(t.Context(), "cold-b", 0, func(context.Context) error { return nil })
		if !ok || tryErr != nil || time.Since(start) >= 100*time.Millisecond {
			t.Fatalf("TryDo after cold release = (%v, %v) elapsed=%v, want (true, nil) <100ms", ok, tryErr, time.Since(start))
		}
	})

	// MaxOpenConns=1 持锁时 wait>0 超时返回 (false, nil) 且归还槽位。
	t.Run("max_open_conns_1_wait_timeout_releases_slot", func(t *testing.T) {
		c := newFakePGCluster()
		db := c.openDB(t)
		db.SetMaxOpenConns(1)
		l := newPGLocker(db, redisRootPrefix)

		poolHeld := make(chan struct{})
		poolRelease := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- l.Do(t.Context(), "wait-timeout-a", func(context.Context) error {
				close(poolHeld)
				<-poolRelease
				return nil
			})
		}()
		<-poolHeld

		start := time.Now()
		ok, tryErr := l.TryDo(t.Context(), "wait-timeout-b", 30*time.Millisecond, func(context.Context) error {
			t.Fatal("timed-out pool waiter entered fn")
			return nil
		})
		elapsed := time.Since(start)
		if ok || tryErr != nil {
			t.Fatalf("wait timeout TryDo = (%v, %v), want (false, nil)", ok, tryErr)
		}
		if elapsed >= 500*time.Millisecond {
			t.Fatalf("wait timeout TryDo took %v", elapsed)
		}
		if got := reservedSlots(l); got != 1 {
			t.Fatalf("reserved slots after waiter timeout = %d, want 1 (holder only)", got)
		}

		close(poolRelease)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := reservedSlots(l); got != 0 {
			t.Fatalf("reserved slots after holder release = %d, want 0", got)
		}
		ok, tryErr = l.TryDo(t.Context(), "wait-timeout-b", 0, func(context.Context) error { return nil })
		if !ok || tryErr != nil {
			t.Fatalf("TryDo after waiter timeout & release = (%v, %v), want (true, nil)", ok, tryErr)
		}
	})
}

package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultSessionLockProbeInterval = 15 * time.Second
	sessionLockProbeTimeout         = 5 * time.Second
)

type pgLockGate struct {
	mu       sync.Mutex
	reserved int
}

// pgLocker 用 PostgreSQL 会话级咨询锁让多个中心实例互斥。咨询锁是会话函数
// （pg_try_advisory_lock / pg_advisory_unlock），Ent 没有对应的查询构造，必须在独占连接上直接调用。
type pgLocker struct {
	db   *sql.DB
	gate *pgLockGate
}

func newPGLocker(db *sql.DB) pgLocker {
	return pgLocker{db: db, gate: &pgLockGate{}}
}

func (l pgLocker) enterSlot() {
	if l.gate == nil {
		return
	}
	l.gate.mu.Lock()
	l.gate.reserved++
	l.gate.mu.Unlock()
}

func (l pgLocker) tryEnterSlot() bool {
	if l.gate == nil {
		stats := l.db.Stats()
		return stats.MaxOpenConnections <= 0 || stats.InUse < stats.MaxOpenConnections
	}
	l.gate.mu.Lock()
	defer l.gate.mu.Unlock()
	stats := l.db.Stats()
	if stats.MaxOpenConnections > 0 && max(stats.InUse, l.gate.reserved) >= stats.MaxOpenConnections {
		return false
	}
	l.gate.reserved++
	return true
}

func (l pgLocker) leaveSlot() {
	if l.gate == nil {
		return
	}
	l.gate.mu.Lock()
	if l.gate.reserved > 0 {
		l.gate.reserved--
	}
	l.gate.mu.Unlock()
}

func (l pgLocker) release(conn *sql.Conn, key int64, forceDiscard bool) {
	defer l.leaveSlot()
	releaseLockConn(conn, key, forceDiscard)
}

func lockKey(name string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("weir:" + name))
	return int64(h.Sum64())
}

func (l pgLocker) acquire(ctx context.Context, name string) (*sql.Conn, int64, error) {
	started := time.Now()
	key := lockKey(name)
	var conn *sql.Conn
	for {
		l.enterSlot()
		var err error
		conn, err = l.db.Conn(ctx)
		if err != nil {
			l.leaveSlot()
			return nil, 0, err
		}
		var acquired bool
		err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired)
		if err != nil {
			discardLockConn(conn)
			l.leaveSlot()
			return nil, 0, err
		}
		if acquired {
			break
		}
		conn.Close()
		l.leaveSlot()
		// Waiters must release pool slots: the owner needs a second connection
		// for business queries and transactions while holding its session lock.
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, 0, ctx.Err()
		case <-timer.C:
		}
	}
	recordLock(ctx, started)
	return conn, key, nil
}

func releaseLockConn(conn *sql.Conn, key int64, forceDiscard bool) {
	if forceDiscard {
		discardLockConn(conn)
		return
	}
	release, cancel := context.WithTimeout(context.Background(), sessionLockProbeTimeout)
	defer cancel()
	var unlocked bool
	if err := conn.QueryRowContext(release, `SELECT pg_advisory_unlock($1)`, key).Scan(&unlocked); err != nil || !unlocked {
		discardLockConn(conn)
		return
	}
	conn.Close()
}

func (l pgLocker) tryAcquire(ctx context.Context, name string, wait time.Duration) (*sql.Conn, int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, false, err
	}
	started := time.Now()
	key := lockKey(name)
	acquireCtx := ctx
	var cancel context.CancelFunc
	if wait > 0 {
		acquireCtx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	var conn *sql.Conn
	for {
		if wait <= 0 {
			if !l.tryEnterSlot() {
				return nil, 0, false, nil
			}
		} else {
			l.enterSlot()
		}
		var err error
		conn, err = l.db.Conn(acquireCtx)
		if err != nil {
			l.leaveSlot()
			if ctx.Err() != nil {
				return nil, 0, false, ctx.Err()
			}
			if cancel != nil && acquireCtx.Err() != nil && errors.Is(err, acquireCtx.Err()) {
				return nil, 0, false, nil
			}
			return nil, 0, false, err
		}
		var acquired bool
		err = conn.QueryRowContext(acquireCtx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired)
		if err != nil {
			discardLockConn(conn)
			l.leaveSlot()
			if ctx.Err() != nil {
				return nil, 0, false, ctx.Err()
			}
			if cancel != nil && acquireCtx.Err() != nil && errors.Is(err, acquireCtx.Err()) {
				return nil, 0, false, nil
			}
			return nil, 0, false, err
		}
		if acquired {
			break
		}
		conn.Close()
		l.leaveSlot()
		if wait <= 0 {
			return nil, 0, false, nil
		}
		// Waiters must release pool slots: the owner needs a second connection
		// for business queries and transactions while holding its session lock.
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-acquireCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				return nil, 0, false, ctx.Err()
			}
			return nil, 0, false, nil
		case <-timer.C:
		}
	}
	recordLock(ctx, started)
	return conn, key, true, nil
}

func (l pgLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	conn, key, err := l.acquire(ctx, name)
	if err != nil {
		return err
	}
	defer l.release(conn, key, false)
	return fn(ctx)
}

func (l pgLocker) TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error) {
	conn, key, acquired, err := l.tryAcquire(ctx, name, wait)
	if err != nil || !acquired {
		return false, err
	}
	defer l.release(conn, key, false)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return true, fn(ctx)
}

func (l pgLocker) HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(ctx context.Context) error) error {
	if probeInterval <= 0 {
		probeInterval = defaultSessionLockProbeInterval
	}
	conn, key, err := l.acquire(ctx, name)
	if err != nil {
		return err
	}
	subCtx, cancel := context.WithCancel(ctx)
	probeDone := make(chan struct{})
	var probeFailed atomic.Bool

	go func() {
		defer close(probeDone)
		ticker := time.NewTicker(probeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-subCtx.Done():
				return
			case <-ticker.C:
				if subCtx.Err() != nil {
					return
				}
				probeCtx, probeCancel := context.WithTimeout(subCtx, sessionLockProbeTimeout)
				var one int
				err := conn.QueryRowContext(probeCtx, `SELECT 1`).Scan(&one)
				probeCancel()
				if err != nil {
					if subCtx.Err() == nil || !errors.Is(err, context.Canceled) {
						probeFailed.Store(true)
					}
					cancel()
					return
				}
			}
		}
	}()

	defer func() {
		// Wait for the probe goroutine to stop before touching conn so the
		// underlying driver connection is never accessed concurrently.
		cancel()
		<-probeDone
		l.release(conn, key, probeFailed.Load())
	}()

	return fn(subCtx)
}

func discardLockConn(conn *sql.Conn) {
	// A canceled query may have acquired the lock before losing its reply.
	// Discard that physical session rather than returning a possible lock to
	// the pool, where a different request could accidentally re-enter it.
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

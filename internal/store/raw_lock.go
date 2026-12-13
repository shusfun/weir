package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"hash/fnv"
	"sync/atomic"
	"time"
)

const (
	defaultSessionLockProbeInterval = 15 * time.Second
	sessionLockProbeTimeout         = 5 * time.Second
)

// pgLocker 用 PostgreSQL 会话级咨询锁让多个中心实例互斥。咨询锁是会话函数
// （pg_try_advisory_lock / pg_advisory_unlock），Ent 没有对应的查询构造，必须在独占连接上直接调用。
type pgLocker struct{ db *sql.DB }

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
		var err error
		conn, err = l.db.Conn(ctx)
		if err != nil {
			return nil, 0, err
		}
		var acquired bool
		err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired)
		if err != nil {
			discardLockConn(conn)
			return nil, 0, err
		}
		if acquired {
			break
		}
		conn.Close()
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

func (l pgLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	conn, key, err := l.acquire(ctx, name)
	if err != nil {
		return err
	}
	defer releaseLockConn(conn, key, false)
	return fn(ctx)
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
		releaseLockConn(conn, key, probeFailed.Load())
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

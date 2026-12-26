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

// pgLockSessionKey uniquely identifies a pgLocker instance inside a call-chain
// context so nested calls only reuse a connection belonging to the exact same
// locker (pool, advisory lock prefix, and slot gate).
type pgLockSessionKey struct {
	db     *sql.DB
	prefix string
	gate   *pgLockGate
}

// pgHeldKey marks that the current call-chain context is actively inside the
// critical section of key on session. Reentrancy is granted only when this
// marker is present in ctx; sibling goroutines sharing an outer context must
// wait for the current holder to release key before entering.
type pgHeldKey struct {
	session *pgLockSession
	key     int64
}

// pgLockSession owns the physical PostgreSQL session shared by nested
// Do/TryDo/HoldSession calls carrying the same call-chain context.
//
// Convention for callers: the ctx passed to fn must not outlive fn. If a
// goroutine leaks it and calls the locker after the outer owner returns,
// closed is already true so the late call acquires a fresh connection and slot
// instead of touching a returned or discarded *sql.Conn. If a leaked goroutine
// still holds any inner or reentrant lock when the outer owner returns, the
// owner discards the physical connection so a still-locked session is never
// returned to the pool.
type pgLockSession struct {
	mu      sync.Mutex
	conn    *sql.Conn
	held    map[int64]int           // advisory lock key -> reentrant depth held on conn
	waiters map[int64]chan struct{} // closed when key depth drops to 0 or session closes/taints
	closed  bool                    // true once the outer owner returns
	tainted bool                    // true after a failed/canceled lock, unlock, or probe query
}

func (s *pgLockSession) wakeKeyLocked(key int64) {
	if ch, ok := s.waiters[key]; ok {
		close(ch)
		delete(s.waiters, key)
	}
}

func (s *pgLockSession) wakeAllLocked() {
	for k, ch := range s.waiters {
		close(ch)
		delete(s.waiters, k)
	}
}

type sessionAcquireStatus int

const (
	sessionAcquireAcquired sessionAcquireStatus = iota
	sessionAcquireContended
	sessionAcquireHeldBySibling
	sessionAcquireUnusable
	sessionAcquireErr
)

// pgLocker 用 PostgreSQL 会话级咨询锁让多个中心实例互斥。咨询锁是会话函数
// （pg_try_advisory_lock / pg_advisory_unlock），Ent 没有对应的查询构造，必须在独占连接上直接调用。
type pgLocker struct {
	db     *sql.DB
	prefix string
	gate   *pgLockGate
}

func newPGLocker(db *sql.DB, prefix string) pgLocker {
	return pgLocker{db: db, prefix: prefix, gate: &pgLockGate{}}
}

func (l pgLocker) sessionKey() pgLockSessionKey {
	return pgLockSessionKey{db: l.db, prefix: l.prefix, gate: l.gate}
}

func (l pgLocker) activeSession(ctx context.Context) *pgLockSession {
	s, _ := ctx.Value(l.sessionKey()).(*pgLockSession)
	return s
}

func (l pgLocker) hasHeldKey(ctx context.Context, s *pgLockSession, key int64) bool {
	return ctx.Value(pgHeldKey{session: s, key: key}) != nil
}

func (l pgLocker) sessionContext(ctx context.Context, s *pgLockSession, key int64, borrowed bool) context.Context {
	if !borrowed {
		ctx = context.WithValue(ctx, l.sessionKey(), s)
	}
	if !l.hasHeldKey(ctx, s, key) {
		ctx = context.WithValue(ctx, pgHeldKey{session: s, key: key}, struct{}{})
	}
	return ctx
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

func (l pgLocker) tryAcquireOnSession(ctx context.Context, s *pgLockSession, key int64, reentrant, wantWait bool) (sessionAcquireStatus, <-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.tainted || s.conn == nil {
		return sessionAcquireUnusable, nil, nil
	}
	if s.held[key] > 0 && !reentrant {
		// Another goroutine sharing the outer ctx holds key on this session;
		// wait until it releases without holding s.mu or touching s.conn.
		if !wantWait {
			return sessionAcquireHeldBySibling, nil, nil
		}
		ch, ok := s.waiters[key]
		if !ok {
			ch = make(chan struct{})
			s.waiters[key] = ch
		}
		return sessionAcquireHeldBySibling, ch, nil
	}
	if err := ctx.Err(); err != nil {
		return sessionAcquireErr, nil, err
	}
	var got bool
	if err := s.conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&got); err != nil {
		// A canceled or failed query may have acquired the lock before losing
		// its reply; taint the session so the owner discards the physical conn.
		s.tainted = true
		s.wakeAllLocked()
		return sessionAcquireErr, nil, err
	}
	if !got {
		if reentrant {
			s.tainted = true
			s.wakeAllLocked()
			return sessionAcquireErr, nil, errors.New("unexpected advisory lock refusal on active session")
		}
		return sessionAcquireContended, nil, nil
	}
	s.held[key]++
	return sessionAcquireAcquired, nil, nil
}

func (l pgLocker) release(s *pgLockSession, borrowed bool, key int64, forceDiscard bool) {
	if borrowed {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || s.tainted || s.conn == nil {
			return
		}
		if forceDiscard {
			s.tainted = true
			s.wakeAllLocked()
			return
		}
		releaseCtx, cancel := context.WithTimeout(context.Background(), sessionLockProbeTimeout)
		defer cancel()
		var unlocked bool
		if err := s.conn.QueryRowContext(releaseCtx, `SELECT pg_advisory_unlock($1)`, key).Scan(&unlocked); err != nil || !unlocked {
			s.tainted = true
			s.wakeAllLocked()
			return
		}
		s.held[key]--
		if s.held[key] <= 0 {
			delete(s.held, key)
			s.wakeKeyLocked(key)
		}
		return
	}
	defer l.leaveSlot()
	s.mu.Lock()
	s.closed = true
	s.wakeAllLocked()
	conn := s.conn
	cleanOwnerOnly := len(s.held) == 1 && s.held[key] == 1
	discard := forceDiscard || s.tainted || !cleanOwnerOnly
	s.conn = nil
	s.mu.Unlock()
	releaseLockConn(conn, key, discard)
}

func lockKey(prefix, name string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(prefix + name))
	return int64(h.Sum64())
}

func newPGLockSession(conn *sql.Conn, ownerKey int64) *pgLockSession {
	return &pgLockSession{
		conn:    conn,
		held:    map[int64]int{ownerKey: 1},
		waiters: make(map[int64]chan struct{}),
	}
}

func (l pgLocker) acquire(ctx context.Context, name string) (*pgLockSession, bool, int64, error) {
	started := time.Now()
	key := lockKey(l.prefix, name)
	parent := l.activeSession(ctx)
	reentrant := parent != nil && l.hasHeldKey(ctx, parent, key)
	for {
		if parent != nil {
			status, waitCh, err := l.tryAcquireOnSession(ctx, parent, key, reentrant, true)
			switch status {
			case sessionAcquireErr:
				return nil, false, 0, err
			case sessionAcquireAcquired:
				recordLock(ctx, started)
				return parent, true, key, nil
			case sessionAcquireHeldBySibling:
				select {
				case <-waitCh:
				case <-ctx.Done():
					return nil, false, 0, ctx.Err()
				}
				continue
			case sessionAcquireContended:
				// Contended with another PG session: release parent.mu before
				// sleeping so the owner can probe or unwind without blocking.
				timer := time.NewTimer(25 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, false, 0, ctx.Err()
				case <-timer.C:
				}
				continue
			case sessionAcquireUnusable:
				// Outer session already closed or tainted; fall through as a fresh chain.
				parent = nil
				reentrant = false
			}
		}
		l.enterSlot()
		conn, err := l.db.Conn(ctx)
		if err != nil {
			l.leaveSlot()
			return nil, false, 0, err
		}
		var acquired bool
		err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired)
		if err != nil {
			discardLockConn(conn)
			l.leaveSlot()
			return nil, false, 0, err
		}
		if acquired {
			recordLock(ctx, started)
			return newPGLockSession(conn, key), false, key, nil
		}
		conn.Close()
		l.leaveSlot()
		// Waiters must release pool slots: the owner needs a second connection
		// for business queries and transactions while holding its session lock.
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, false, 0, ctx.Err()
		case <-timer.C:
		}
	}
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

func (l pgLocker) tryAcquire(ctx context.Context, name string, wait time.Duration) (*pgLockSession, bool, int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, 0, false, err
	}
	started := time.Now()
	key := lockKey(l.prefix, name)
	acquireCtx := ctx
	var cancel context.CancelFunc
	if wait > 0 {
		acquireCtx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	parent := l.activeSession(ctx)
	reentrant := parent != nil && l.hasHeldKey(ctx, parent, key)
	for {
		if parent != nil {
			status, waitCh, err := l.tryAcquireOnSession(acquireCtx, parent, key, reentrant, wait > 0)
			switch status {
			case sessionAcquireErr:
				if ctx.Err() != nil {
					return nil, false, 0, false, ctx.Err()
				}
				if cancel != nil && acquireCtx.Err() != nil && errors.Is(err, acquireCtx.Err()) {
					return nil, false, 0, false, nil
				}
				return nil, false, 0, false, err
			case sessionAcquireAcquired:
				recordLock(ctx, started)
				return parent, true, key, true, nil
			case sessionAcquireHeldBySibling:
				if wait <= 0 {
					return nil, false, 0, false, nil
				}
				select {
				case <-waitCh:
				case <-acquireCtx.Done():
					if ctx.Err() != nil {
						return nil, false, 0, false, ctx.Err()
					}
					return nil, false, 0, false, nil
				}
				continue
			case sessionAcquireContended:
				if wait <= 0 {
					return nil, false, 0, false, nil
				}
				timer := time.NewTimer(25 * time.Millisecond)
				select {
				case <-acquireCtx.Done():
					timer.Stop()
					if ctx.Err() != nil {
						return nil, false, 0, false, ctx.Err()
					}
					return nil, false, 0, false, nil
				case <-timer.C:
				}
				continue
			case sessionAcquireUnusable:
				// Outer session already closed or tainted; fall through as a fresh chain.
				parent = nil
				reentrant = false
			}
		}
		if wait <= 0 {
			if !l.tryEnterSlot() {
				return nil, false, 0, false, nil
			}
		} else {
			l.enterSlot()
		}
		conn, err := l.db.Conn(acquireCtx)
		if err != nil {
			l.leaveSlot()
			if ctx.Err() != nil {
				return nil, false, 0, false, ctx.Err()
			}
			if cancel != nil && acquireCtx.Err() != nil && errors.Is(err, acquireCtx.Err()) {
				return nil, false, 0, false, nil
			}
			return nil, false, 0, false, err
		}
		var acquired bool
		err = conn.QueryRowContext(acquireCtx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired)
		if err != nil {
			discardLockConn(conn)
			l.leaveSlot()
			if ctx.Err() != nil {
				return nil, false, 0, false, ctx.Err()
			}
			if cancel != nil && acquireCtx.Err() != nil && errors.Is(err, acquireCtx.Err()) {
				return nil, false, 0, false, nil
			}
			return nil, false, 0, false, err
		}
		if acquired {
			recordLock(ctx, started)
			return newPGLockSession(conn, key), false, key, true, nil
		}
		conn.Close()
		l.leaveSlot()
		if wait <= 0 {
			return nil, false, 0, false, nil
		}
		// Waiters must release pool slots: the owner needs a second connection
		// for business queries and transactions while holding its session lock.
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-acquireCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				return nil, false, 0, false, ctx.Err()
			}
			return nil, false, 0, false, nil
		case <-timer.C:
		}
	}
}

func (l pgLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	s, borrowed, key, err := l.acquire(ctx, name)
	if err != nil {
		return err
	}
	defer l.release(s, borrowed, key, false)
	return fn(l.sessionContext(ctx, s, key, borrowed))
}

func (l pgLocker) TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error) {
	s, borrowed, key, acquired, err := l.tryAcquire(ctx, name, wait)
	if err != nil || !acquired {
		return false, err
	}
	defer l.release(s, borrowed, key, false)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return true, fn(l.sessionContext(ctx, s, key, borrowed))
}

func (l pgLocker) HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(ctx context.Context) error) error {
	if probeInterval <= 0 {
		probeInterval = defaultSessionLockProbeInterval
	}
	s, borrowed, key, err := l.acquire(ctx, name)
	if err != nil {
		return err
	}
	fnCtx := l.sessionContext(ctx, s, key, borrowed)
	subCtx, cancel := context.WithCancel(fnCtx)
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
				s.mu.Lock()
				if s.closed || s.tainted || s.conn == nil {
					tainted := s.tainted
					s.mu.Unlock()
					if tainted {
						probeFailed.Store(true)
					}
					cancel()
					return
				}
				probeCtx, probeCancel := context.WithTimeout(subCtx, sessionLockProbeTimeout)
				var one int
				err := s.conn.QueryRowContext(probeCtx, `SELECT 1`).Scan(&one)
				probeCancel()
				if err != nil {
					if subCtx.Err() == nil || !errors.Is(err, context.Canceled) {
						s.tainted = true
						s.wakeAllLocked()
						probeFailed.Store(true)
					}
					s.mu.Unlock()
					cancel()
					return
				}
				s.mu.Unlock()
			}
		}
	}()

	defer func() {
		// Wait for the probe goroutine to stop before touching the session so
		// the underlying driver connection is never accessed concurrently.
		cancel()
		<-probeDone
		l.release(s, borrowed, key, probeFailed.Load())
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

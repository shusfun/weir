package store

import (
	"context"
	"sync"
	"time"
)

// Locker 让「读出 → 修改 → 写回」这类操作在同一名字下串行执行。
// PostgreSQL 用会话级咨询锁（多实例安全）；SQLite 单进程，用进程内互斥。
type Locker interface {
	Do(ctx context.Context, name string, fn func(ctx context.Context) error) error
	TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error)
	HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(ctx context.Context) error) error
}

type localLocker struct {
	mu    sync.Mutex
	locks map[string]*localLock
}

type localLock struct {
	slot  chan struct{}
	users int
}

func newLocalLocker() *localLocker { return &localLocker{locks: map[string]*localLock{}} }

type localLockSessionKey struct {
	locker *localLocker
}

// localHeldKey marks that the current call-chain context is actively inside
// the critical section of name on session. Reentrancy is granted only when
// this marker is present; sibling goroutines sharing an outer context must
// contend on m.slot like independent callers.
type localHeldKey struct {
	session *localLockSession
	name    string
}

// localLockSession scopes reentrancy markers to a single outer lock call chain.
//
// Convention for callers: the ctx passed to fn must not outlive fn. Once the
// outer owner returns, closed becomes true so leaked contexts cannot bypass
// mutual exclusion after release.
type localLockSession struct {
	mu     sync.Mutex
	closed bool
}

func (s *localLockSession) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	return closed
}

func (s *localLockSession) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

func (l *localLocker) sessionKey() localLockSessionKey {
	return localLockSessionKey{locker: l}
}

func (l *localLocker) activeSession(ctx context.Context) *localLockSession {
	s, _ := ctx.Value(l.sessionKey()).(*localLockSession)
	return s
}

func (l *localLocker) canReenter(ctx context.Context, name string) (parent *localLockSession, reentered bool) {
	parent = l.activeSession(ctx)
	if parent == nil {
		return nil, false
	}
	if parent.isClosed() {
		return nil, false
	}
	if ctx.Value(localHeldKey{session: parent, name: name}) != nil {
		return parent, true
	}
	return parent, false
}

func (l *localLocker) retainLock(name string) *localLock {
	l.mu.Lock()
	m, ok := l.locks[name]
	if !ok {
		m = &localLock{slot: make(chan struct{}, 1)}
		l.locks[name] = m
	}
	m.users++
	l.mu.Unlock()
	return m
}

func (l *localLocker) releaseLockRef(name string, m *localLock) {
	l.mu.Lock()
	m.users--
	if m.users == 0 {
		delete(l.locks, name)
	}
	l.mu.Unlock()
}

func (l *localLocker) attachSession(ctx context.Context, parent *localLockSession, name string) (fnCtx context.Context, owner *localLockSession) {
	if parent != nil && !parent.isClosed() {
		return context.WithValue(ctx, localHeldKey{session: parent, name: name}, struct{}{}), nil
	}
	s := &localLockSession{}
	ctx = context.WithValue(ctx, l.sessionKey(), s)
	ctx = context.WithValue(ctx, localHeldKey{session: s, name: name}, struct{}{})
	return ctx, s
}

func (l *localLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	started := time.Now()
	parent, reentered := l.canReenter(ctx, name)
	if reentered {
		recordLock(ctx, started)
		return fn(ctx)
	}
	m := l.retainLock(name)
	select {
	case m.slot <- struct{}{}:
	case <-ctx.Done():
		l.releaseLockRef(name, m)
		return ctx.Err()
	}
	recordLock(ctx, started)
	defer func() {
		<-m.slot
		l.releaseLockRef(name, m)
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	fnCtx, owner := l.attachSession(ctx, parent, name)
	if owner != nil {
		defer owner.close()
	}
	return fn(fnCtx)
}

func (l *localLocker) TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	started := time.Now()
	parent, reentered := l.canReenter(ctx, name)
	if reentered {
		recordLock(ctx, started)
		return true, fn(ctx)
	}
	m := l.retainLock(name)
	acquired := false
	select {
	case m.slot <- struct{}{}:
		acquired = true
	default:
	}
	if !acquired {
		if wait <= 0 {
			l.releaseLockRef(name, m)
			return false, nil
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case m.slot <- struct{}{}:
		case <-ctx.Done():
			l.releaseLockRef(name, m)
			return false, ctx.Err()
		case <-timer.C:
			l.releaseLockRef(name, m)
			if err := ctx.Err(); err != nil {
				return false, err
			}
			return false, nil
		}
	}
	recordLock(ctx, started)
	defer func() {
		<-m.slot
		l.releaseLockRef(name, m)
	}()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	fnCtx, owner := l.attachSession(ctx, parent, name)
	if owner != nil {
		defer owner.close()
	}
	return true, fn(fnCtx)
}

func (l *localLocker) HoldSession(ctx context.Context, name string, _ time.Duration, fn func(ctx context.Context) error) error {
	return l.Do(ctx, name, func(ctx context.Context) error {
		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		return fn(subCtx)
	})
}

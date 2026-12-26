package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openPostgresDefaultLockPoolForTest(t *testing.T) *Store {
	t.Helper()
	return openPostgresForTest(t)
}

func TestPostgresLockNestedConcurrencyRepro(t *testing.T) {
	s := openPostgresDefaultLockPoolForTest(t)
	// openPostgresForTest 使用生产默认配置：LockPool.MaxOpen == 8。
	const (
		chains = 4 // > 8/5 + 1，修前 4×5=20 > 8 必死锁。
		depth  = 5
	)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	var l0Ready sync.WaitGroup
	l0Ready.Add(chains)
	allL0 := make(chan struct{})
	go func() {
		l0Ready.Wait()
		close(allL0)
	}()

	errs := make(chan error, chains)
	var wg sync.WaitGroup
	for c := 0; c < chains; c++ {
		wg.Add(1)
		go func(chain int) {
			defer wg.Done()
			var enter func(ctx context.Context, level int) error
			enter = func(ctx context.Context, level int) error {
				name := fmt.Sprintf("repro-chain-%d-l%d", chain, level)
				return s.Lock.Do(ctx, name, func(fnCtx context.Context) error {
					if level == 0 {
						l0Ready.Done()
						select {
						case <-allL0:
						case <-fnCtx.Done():
							return fnCtx.Err()
						}
					}
					if level == depth-1 {
						var n int
						return s.DB.QueryRowContext(fnCtx, "SELECT 1").Scan(&n)
					}
					return enter(fnCtx, level+1)
				})
			}
			errs <- enter(ctx, 0)
		}(c)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("5-level nested lock concurrency failed: %v", err)
		}
	}
}

func TestPostgresLockSingleConnFiveLevelNesting(t *testing.T) {
	s := openPostgresDefaultLockPoolForTest(t)
	pg, ok := s.Lock.(pgLocker)
	if !ok {
		t.Fatalf("expected pgLocker, got %T", s.Lock)
	}
	pg.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	const depth = 5
	var enter func(ctx context.Context, level int) error
	enter = func(ctx context.Context, level int) error {
		return pg.Do(ctx, fmt.Sprintf("single-conn-l%d", level), func(fnCtx context.Context) error {
			if level == depth-1 {
				var n int
				return s.DB.QueryRowContext(fnCtx, "SELECT 1").Scan(&n)
			}
			return enter(fnCtx, level+1)
		})
	}
	if err := enter(ctx, 0); err != nil {
		t.Fatalf("5-level nesting with MaxOpenConns=1 failed: %v", err)
	}
}

func TestPostgresLockSameNameReentrant(t *testing.T) {
	s := openPostgresDefaultLockPoolForTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	const lockName = "repro-same-name"
	err := s.Lock.Do(ctx, lockName, func(ctx1 context.Context) error {
		return s.Lock.Do(ctx1, lockName, func(ctx2 context.Context) error {
			ok, err := s.Lock.TryDo(ctx2, lockName, 0, func(ctx3 context.Context) error {
				// 独立调用链必须仍然被互斥拒绝。
				otherOK, otherErr := s.Lock.TryDo(ctx, lockName, 0, func(context.Context) error {
					t.Error("independent caller entered held reentrant lock")
					return nil
				})
				if otherErr != nil {
					return otherErr
				}
				if otherOK {
					return errors.New("independent caller acquired held reentrant lock")
				}
				return nil
			})
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("same-chain TryDo failed to re-enter lock")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("reentrant Do failed: %v", err)
	}

	// 退出三层后，锁必须彻底释放。
	ok, err := s.Lock.TryDo(ctx, lockName, 0, func(context.Context) error { return nil })
	if err != nil || !ok {
		t.Fatalf("lock still held after full unwind: ok=%v err=%v", ok, err)
	}
}

func TestPostgresLockNestedTryDo(t *testing.T) {
	s := openPostgresDefaultLockPoolForTest(t)
	pg := s.Lock.(pgLocker)
	pg.db.SetMaxOpenConns(2)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	busyHeld := make(chan struct{})
	busyRelease := make(chan struct{})
	busyDone := make(chan error, 1)
	var busyClosed bool
	go func() {
		busyDone <- pg.Do(ctx, "repro-busy", func(context.Context) error {
			close(busyHeld)
			<-busyRelease
			return nil
		})
	}()
	<-busyHeld
	defer func() {
		if !busyClosed {
			close(busyRelease)
			if err := <-busyDone; err != nil {
				t.Errorf("busy holder failed: %v", err)
			}
		}
	}()

	err := pg.Do(ctx, "repro-outer", func(fnCtx context.Context) error {
		// 连接池上限 2（outer + busy 已占满），内层 TryDo 仍必须复用 outer 连接成功获取新锁与重入锁。
		ok, err := pg.TryDo(fnCtx, "repro-inner", 0, func(innerCtx context.Context) error {
			reOK, reErr := pg.TryDo(innerCtx, "repro-outer", 0, func(context.Context) error { return nil })
			if reErr != nil {
				return reErr
			}
			if !reOK {
				return errors.New("nested TryDo failed to re-enter outer lock")
			}
			return nil
		})
		if err != nil || !ok {
			return fmt.Errorf("nested TryDo(repro-inner) = (%v, %v), want (true, nil)", ok, err)
		}
		// 另一条会话占住的锁仍返回 (false, nil)，且不能破坏外层连接。
		busyOK, busyErr := pg.TryDo(fnCtx, "repro-busy", 0, func(context.Context) error {
			return errors.New("entered lock held by another session")
		})
		if busyErr != nil || busyOK {
			return fmt.Errorf("nested TryDo(repro-busy) = (%v, %v), want (false, nil)", busyOK, busyErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("nested TryDo scenario failed: %v", err)
	}

	busyClosed = true
	close(busyRelease)
	if err := <-busyDone; err != nil {
		t.Fatalf("busy holder failed: %v", err)
	}
}

func TestPostgresLockHoldSessionNestedDo(t *testing.T) {
	s := openPostgresDefaultLockPoolForTest(t)
	pg := s.Lock.(pgLocker)
	pg.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	err := pg.HoldSession(ctx, "repro-hold-outer", 15*time.Millisecond, func(holdCtx context.Context) error {
		return pg.Do(holdCtx, "repro-hold-do", func(doCtx context.Context) error {
			ok, err := pg.TryDo(doCtx, "repro-hold-try", 0, func(tryCtx context.Context) error {
				return pg.HoldSession(tryCtx, "repro-hold-inner", 15*time.Millisecond, func(innerCtx context.Context) error {
					time.Sleep(60 * time.Millisecond)
					return innerCtx.Err()
				})
			})
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("nested TryDo inside HoldSession failed")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("HoldSession nested Do failed: %v", err)
	}
}

func TestPostgresLockLeakedCtxAfterOuterReturn(t *testing.T) {
	cluster := newFakePGCluster()
	db := cluster.openDB(t)
	db.SetMaxOpenConns(2)
	locker := newPGLocker(db, redisRootPrefix)

	var leakedCtx context.Context
	err := locker.Do(t.Context(), "leak-outer", func(fnCtx context.Context) error {
		leakedCtx = fnCtx
		return nil
	})
	if err != nil {
		t.Fatalf("outer Do failed: %v", err)
	}
	if got := cluster.unlockCalls.Load(); got != 1 {
		t.Fatalf("unlock calls after outer return = %d, want 1", got)
	}

	// 另一独立链路先占住 leak-outer。
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- locker.Do(t.Context(), "leak-outer", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	// 泄漏的 ctx 不能误认为自己仍持有 leak-outer，必须作为新链路去抢锁并失败返回 (false, nil)。
	ok, err := locker.TryDo(leakedCtx, "leak-outer", 0, func(context.Context) error {
		t.Error("leaked ctx bypassed mutex after outer return")
		return nil
	})
	if err != nil || ok {
		t.Fatalf("leaked ctx TryDo(leak-outer) = (%v, %v), want (false, nil)", ok, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("holder failed: %v", err)
	}

	// 外层返回后，泄漏的 ctx 仍可作为新链路正常加锁与解锁，不碰已归还连接。
	if err := locker.Do(leakedCtx, "leak-after", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("leaked ctx Do(leak-after) failed: %v", err)
	}
	if got := cluster.closedWithHeldCnt.Load(); got != 0 {
		t.Fatalf("unexpected discarded held conn count = %d, want 0", got)
	}

	// 若泄漏的 goroutine 在外层返回时仍持有内层锁，外层必须丢弃整条连接而非归还持锁连接到池。
	innerHeld := make(chan struct{})
	allowInnerExit := make(chan struct{})
	var leakedErr atomic.Value
	var wg sync.WaitGroup
	err = locker.Do(t.Context(), "leak-parent", func(fnCtx context.Context) error {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := locker.Do(fnCtx, "leak-child", func(context.Context) error {
				close(innerHeld)
				<-allowInnerExit
				return nil
			}); err != nil {
				leakedErr.Store(err)
			}
		}()
		<-innerHeld
		return nil
	})
	if err != nil {
		t.Fatalf("parent Do failed: %v", err)
	}
	close(allowInnerExit)
	wg.Wait()
	if v := leakedErr.Load(); v != nil {
		t.Fatalf("leaked child Do failed: %v", v)
	}
	if got := cluster.closedWithHeldCnt.Load(); got != 1 {
		t.Fatalf("expected parent to discard conn holding leaked child lock, got closedWithHeldCnt=%d", got)
	}
	// 连接丢弃后，child 锁必须已经释放。
	ok, err = locker.TryDo(t.Context(), "leak-child", 0, func(context.Context) error { return nil })
	if err != nil || !ok {
		t.Fatalf("leak-child stuck after parent discarded conn: ok=%v err=%v", ok, err)
	}
}

func TestLocalLockerReentrantAndNested(t *testing.T) {
	locker := newLocalLocker()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var leakedCtx context.Context
	err := locker.Do(ctx, "local-a", func(ctx1 context.Context) error {
		leakedCtx = ctx1
		return locker.Do(ctx1, "local-a", func(ctx2 context.Context) error {
			ok, err := locker.TryDo(ctx2, "local-a", 0, func(ctx3 context.Context) error {
				return locker.HoldSession(ctx3, "local-b", 10*time.Millisecond, func(ctx4 context.Context) error {
					// 独立链路仍必须互斥。
					otherA, errA := locker.TryDo(ctx, "local-a", 0, func(context.Context) error { return nil })
					otherB, errB := locker.TryDo(ctx, "local-b", 0, func(context.Context) error { return nil })
					if errA != nil || errB != nil || otherA || otherB {
						return fmt.Errorf("independent acquired held locks: a=(%v,%v) b=(%v,%v)", otherA, errA, otherB, errB)
					}
					return nil
				})
			})
			if err != nil || !ok {
				return fmt.Errorf("reentrant TryDo = (%v, %v), want (true, nil)", ok, err)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("localLocker reentrant/nested failed: %v", err)
	}

	// 退出后锁必须释放，且泄漏 ctx 不再享有重入资格。
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- locker.Do(ctx, "local-a", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ok, err := locker.TryDo(leakedCtx, "local-a", 0, func(context.Context) error {
		return errors.New("leaked ctx bypassed localLocker mutex")
	})
	if err != nil || ok {
		t.Fatalf("leaked ctx TryDo(local-a) = (%v, %v), want (false, nil)", ok, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("holder failed: %v", err)
	}

	// 已取消 ctx 在重入位置也必须返回 ctx.Err()。
	err = locker.Do(ctx, "local-cancel", func(fnCtx context.Context) error {
		cCtx, cCancel := context.WithCancel(fnCtx)
		cCancel()
		if err := locker.Do(cCtx, "local-cancel", func(context.Context) error {
			return errors.New("cancelled reentrant Do executed fn")
		}); !errors.Is(err, context.Canceled) {
			return fmt.Errorf("cancelled reentrant Do err = %v, want context.Canceled", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("localLocker cancel check failed: %v", err)
	}
}

func TestPostgresLockSiblingMutexAndCancel(t *testing.T) {
	s := openPostgresDefaultLockPoolForTest(t)
	pg := s.Lock.(pgLocker)
	pg.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// 1. 两个兄弟 goroutine 共用外层 fnCtx 同时 Do("sib-b")：必须互斥（maxActive == 1）。
	err := pg.Do(ctx, "sib-a", func(fnCtx context.Context) error {
		var active, maxActive atomic.Int32
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- pg.Do(fnCtx, "sib-b", func(bCtx context.Context) error {
					cur := active.Add(1)
					for {
						prev := maxActive.Load()
						if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
							break
						}
					}
					// 自身临界区内重入必须仍然成立。
					if err := pg.Do(bCtx, "sib-b", func(context.Context) error { return nil }); err != nil {
						active.Add(-1)
						return fmt.Errorf("self reenter sib-b failed: %w", err)
					}
					time.Sleep(80 * time.Millisecond)
					active.Add(-1)
					return nil
				})
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				return err
			}
		}
		if got := maxActive.Load(); got != 1 {
			return fmt.Errorf("siblings entered sib-b concurrently: maxActive=%d, want 1", got)
		}

		// 2. 兄弟 goroutine 并发获取不同名锁 sib-b 与 sib-c：都能进入且不死锁。
		bIn := make(chan struct{})
		cIn := make(chan struct{})
		var pwg sync.WaitGroup
		perrs := make(chan error, 2)
		pwg.Add(2)
		go func() {
			defer pwg.Done()
			perrs <- pg.Do(fnCtx, "sib-b", func(context.Context) error {
				close(bIn)
				select {
				case <-cIn:
					return nil
				case <-time.After(3 * time.Second):
					return errors.New("sib-b timed out waiting for sib-c")
				}
			})
		}()
		go func() {
			defer pwg.Done()
			perrs <- pg.Do(fnCtx, "sib-c", func(context.Context) error {
				close(cIn)
				select {
				case <-bIn:
					return nil
				case <-time.After(3 * time.Second):
					return errors.New("sib-c timed out waiting for sib-b")
				}
			})
		}()
		pwg.Wait()
		close(perrs)
		for err := range perrs {
			if err != nil {
				return err
			}
		}

		// 3. 兄弟等待 sib-b 期间 TryDo 非阻塞/超时返回 (false, nil)，Do 响应 ctx 取消。
		held := make(chan struct{})
		release := make(chan struct{})
		holderDone := make(chan error, 1)
		go func() {
			holderDone <- pg.Do(fnCtx, "sib-b", func(context.Context) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		ok, err := pg.TryDo(fnCtx, "sib-b", 0, func(context.Context) error {
			return errors.New("sibling TryDo(wait=0) bypassed mutex")
		})
		if err != nil || ok {
			close(release)
			<-holderDone
			return fmt.Errorf("sibling TryDo(wait=0) = (%v, %v), want (false, nil)", ok, err)
		}
		ok, err = pg.TryDo(fnCtx, "sib-b", 30*time.Millisecond, func(context.Context) error {
			return errors.New("sibling TryDo(wait=30ms) bypassed mutex")
		})
		if err != nil || ok {
			close(release)
			<-holderDone
			return fmt.Errorf("sibling TryDo(wait=30ms) = (%v, %v), want (false, nil)", ok, err)
		}
		waitCtx, waitCancel := context.WithTimeout(fnCtx, 40*time.Millisecond)
		defer waitCancel()
		if err := pg.Do(waitCtx, "sib-b", func(context.Context) error {
			return errors.New("cancelled sibling waiter entered sib-b")
		}); !errors.Is(err, context.DeadlineExceeded) {
			close(release)
			<-holderDone
			return fmt.Errorf("cancelled sibling waiter err = %v, want context.DeadlineExceeded", err)
		}
		close(release)
		return <-holderDone
	})
	if err != nil {
		t.Fatalf("pg sibling mutex/cancel test failed: %v", err)
	}
}

func TestLocalLockerSiblingMutexAndCancel(t *testing.T) {
	locker := newLocalLocker()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := locker.Do(ctx, "lsib-a", func(fnCtx context.Context) error {
		// 1. 两个兄弟 goroutine 共用外层 fnCtx 同时 Do("lsib-b")：必须互斥。
		var active, maxActive atomic.Int32
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- locker.Do(fnCtx, "lsib-b", func(bCtx context.Context) error {
					cur := active.Add(1)
					for {
						prev := maxActive.Load()
						if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
							break
						}
					}
					if err := locker.Do(bCtx, "lsib-b", func(context.Context) error { return nil }); err != nil {
						active.Add(-1)
						return fmt.Errorf("self reenter lsib-b failed: %w", err)
					}
					time.Sleep(80 * time.Millisecond)
					active.Add(-1)
					return nil
				})
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				return err
			}
		}
		if got := maxActive.Load(); got != 1 {
			return fmt.Errorf("local siblings entered lsib-b concurrently: maxActive=%d, want 1", got)
		}

		// 2. 兄弟 goroutine 并发获取不同名锁 lsib-b 与 lsib-c：都能进入且不死锁。
		bIn := make(chan struct{})
		cIn := make(chan struct{})
		var pwg sync.WaitGroup
		perrs := make(chan error, 2)
		pwg.Add(2)
		go func() {
			defer pwg.Done()
			perrs <- locker.Do(fnCtx, "lsib-b", func(context.Context) error {
				close(bIn)
				select {
				case <-cIn:
					return nil
				case <-time.After(3 * time.Second):
					return errors.New("lsib-b timed out waiting for lsib-c")
				}
			})
		}()
		go func() {
			defer pwg.Done()
			perrs <- locker.Do(fnCtx, "lsib-c", func(context.Context) error {
				close(cIn)
				select {
				case <-bIn:
					return nil
				case <-time.After(3 * time.Second):
					return errors.New("lsib-c timed out waiting for lsib-b")
				}
			})
		}()
		pwg.Wait()
		close(perrs)
		for err := range perrs {
			if err != nil {
				return err
			}
		}

		// 3. 兄弟等待 lsib-b 期间 TryDo 与 Do 取消。
		held := make(chan struct{})
		release := make(chan struct{})
		holderDone := make(chan error, 1)
		go func() {
			holderDone <- locker.Do(fnCtx, "lsib-b", func(context.Context) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		ok, err := locker.TryDo(fnCtx, "lsib-b", 0, func(context.Context) error {
			return errors.New("local sibling TryDo(wait=0) bypassed mutex")
		})
		if err != nil || ok {
			close(release)
			<-holderDone
			return fmt.Errorf("local sibling TryDo(wait=0) = (%v, %v), want (false, nil)", ok, err)
		}
		ok, err = locker.TryDo(fnCtx, "lsib-b", 30*time.Millisecond, func(context.Context) error {
			return errors.New("local sibling TryDo(wait=30ms) bypassed mutex")
		})
		if err != nil || ok {
			close(release)
			<-holderDone
			return fmt.Errorf("local sibling TryDo(wait=30ms) = (%v, %v), want (false, nil)", ok, err)
		}
		waitCtx, waitCancel := context.WithTimeout(fnCtx, 40*time.Millisecond)
		defer waitCancel()
		if err := locker.Do(waitCtx, "lsib-b", func(context.Context) error {
			return errors.New("cancelled local sibling waiter entered lsib-b")
		}); !errors.Is(err, context.DeadlineExceeded) {
			close(release)
			<-holderDone
			return fmt.Errorf("cancelled local sibling waiter err = %v, want context.DeadlineExceeded", err)
		}
		close(release)
		return <-holderDone
	})
	if err != nil {
		t.Fatalf("local sibling mutex/cancel test failed: %v", err)
	}
}

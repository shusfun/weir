package netbudget

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestPacerCancelledWaitRollsBackReservation(t *testing.T) {
	var p Pacer
	p.SetRate(1000) // 1000 B/s => 500 B 需要 500ms

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
			defer cancel()
			err := p.wait(ctx, 500)
			if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
				t.Errorf("expected cancellation error, got %v", err)
			}
		}()
	}
	wg.Wait()

	// 所有被取消的预占应当回滚，后续小额请求不应被幽灵配额推迟数秒。
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if err := p.wait(ctx, 50); err != nil {
		t.Fatalf("healthy request blocked by cancelled ghost quota: %v (elapsed %v)", err, time.Since(start))
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("healthy request delayed too long: %v", elapsed)
	}
}

package center

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

type trackingLocker struct {
	base store.Locker

	mu     sync.Mutex
	active map[string]int
	calls  []string
}

func newTrackingLocker(base store.Locker) *trackingLocker {
	return &trackingLocker{base: base, active: map[string]int{}}
}

func (l *trackingLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	l.mu.Lock()
	l.calls = append(l.calls, name)
	l.mu.Unlock()
	return l.base.Do(ctx, name, func(fnCtx context.Context) error {
		l.mu.Lock()
		l.active[name]++
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.active[name]--
			if l.active[name] == 0 {
				delete(l.active, name)
			}
			l.mu.Unlock()
		}()
		return fn(fnCtx)
	})
}

func (l *trackingLocker) TryDo(ctx context.Context, name string, wait time.Duration, fn func(ctx context.Context) error) (bool, error) {
	return l.base.TryDo(ctx, name, wait, fn)
}

func (l *trackingLocker) HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(ctx context.Context) error) error {
	return l.base.HoldSession(ctx, name, probeInterval, fn)
}

func (l *trackingLocker) isHeld(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active[name] > 0
}

func (l *trackingLocker) countCalls(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.calls {
		if c == name {
			n++
		}
	}
	return n
}

type hookKV struct {
	store.KV
	onGet func(ctx context.Context, key string) (string, bool, error, bool)
	onSet func(ctx context.Context, key, value string, ttl time.Duration) (error, bool)
	onSNX func(ctx context.Context, key, value string, ttl time.Duration) (bool, error, bool)
	onDel func(ctx context.Context, keys ...string) (error, bool)
}

func (h *hookKV) Get(ctx context.Context, key string) (string, bool, error) {
	if h.onGet != nil {
		if v, ok, err, handled := h.onGet(ctx, key); handled {
			return v, ok, err
		}
	}
	return h.KV.Get(ctx, key)
}

func (h *hookKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if h.onSet != nil {
		if err, handled := h.onSet(ctx, key, value, ttl); handled {
			return err
		}
	}
	return h.KV.Set(ctx, key, value, ttl)
}

func (h *hookKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	if h.onSNX != nil {
		if ok, err, handled := h.onSNX(ctx, key, value, ttl); handled {
			return ok, err
		}
	}
	return h.KV.SetNX(ctx, key, value, ttl)
}

func (h *hookKV) Del(ctx context.Context, keys ...string) error {
	if h.onDel != nil {
		if err, handled := h.onDel(ctx, keys...); handled {
			return err
		}
	}
	return h.KV.Del(ctx, keys...)
}

func TestBLeftoverApplyNowRestartWindowUsesLock(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	rev := cur.ConfigRevision
	if rev <= 0 {
		var err error
		rev, err = s.bumpGate(ctx, gid)
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	if err := s.saveRestartHold(ctx, gid, restartHold{
		Revision:   rev,
		Since:      now.Add(-time.Minute),
		Deadline:   now.Add(10 * time.Minute),
		Kind:       gateChangeRestart,
		Reason:     restartHoldReason,
		Observable: true,
	}); err != nil {
		t.Fatal(err)
	}

	origLock := s.Store.Lock
	origKV := s.Store.KV
	lockKey := restartWindowLockKey(gid)
	rec := newTrackingLocker(origLock)
	s.Store.Lock = rec
	t.Cleanup(func() {
		s.Store.Lock = origLock
		s.Store.KV = origKV
	})

	var holdReadWhileUnlocked atomic.Bool
	var allowWriteWhileUnlocked atomic.Bool
	var holdDelWhileUnlocked atomic.Bool
	s.Store.KV = &hookKV{
		KV: origKV,
		onGet: func(_ context.Context, key string) (string, bool, error, bool) {
			if key == restartHoldKey(gid) && !rec.isHeld(lockKey) {
				holdReadWhileUnlocked.Store(true)
			}
			return "", false, nil, false
		},
		onSet: func(_ context.Context, key, _ string, _ time.Duration) (error, bool) {
			if key == restartAllowKey(gid) && !rec.isHeld(lockKey) {
				allowWriteWhileUnlocked.Store(true)
			}
			return nil, false
		},
		onDel: func(_ context.Context, keys ...string) (error, bool) {
			for _, k := range keys {
				if k == restartHoldKey(gid) && !rec.isHeld(lockKey) {
					holdDelWhileUnlocked.Store(true)
				}
			}
			return nil, false
		},
	}

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, nil)
	if w.Code != 200 {
		t.Fatalf("apply-now status = %d, body = %s", w.Code, w.Body.String())
	}
	if rec.countCalls(lockKey) == 0 {
		t.Fatalf("applyNowRestartWindow did not acquire lock %q", lockKey)
	}
	if holdReadWhileUnlocked.Load() {
		t.Fatalf("applyNowRestartWindow read hold outside lock %q", lockKey)
	}
	if allowWriteWhileUnlocked.Load() {
		t.Fatalf("applyNowRestartWindow wrote allow outside lock %q", lockKey)
	}
	if holdDelWhileUnlocked.Load() {
		t.Fatalf("applyNowRestartWindow cleared hold outside lock %q", lockKey)
	}
}

func TestBLeftoverApplyNowRestartWindowConcurrentConsistency(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	rev, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := s.saveRestartHold(ctx, gid, restartHold{
		Revision:   rev,
		Since:      now.Add(-time.Minute),
		Deadline:   now.Add(10 * time.Minute),
		Kind:       gateChangeRestart,
		Reason:     restartHoldReason,
		Observable: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Deterministic race reproduction: hold restartWindowLockKey(gid) as confirmDeliveredConfig does,
	// clear the hold before releasing the lock, and verify apply-now blocks on the lock and then
	// returns 409 without writing an orphaned allow revision.
	lockAcquired := make(chan struct{})
	releaseConfirm := make(chan struct{})
	confirmDone := make(chan struct{})
	var confirmErr error
	go func() {
		defer close(confirmDone)
		confirmErr = s.Store.Lock.Do(context.Background(), restartWindowLockKey(gid), func(lctx context.Context) error {
			close(lockAcquired)
			<-releaseConfirm
			return s.clearRestartStateUpTo(lctx, gid, rev)
		})
	}()
	<-lockAcquired

	applyDone := make(chan int, 1)
	go func() {
		w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, nil)
		applyDone <- w.Code
	}()

	// Give apply-now a moment to hit either the lock or KV; if unlocked it returns 200 immediately.
	select {
	case code := <-applyDone:
		close(releaseConfirm)
		<-confirmDone
		t.Fatalf("apply-now returned %d while restartWindowLockKey was held; expected it to block on lock", code)
	case <-time.After(100 * time.Millisecond):
		close(releaseConfirm)
	}
	code := <-applyDone
	<-confirmDone
	if confirmErr != nil {
		t.Fatalf("confirm failed: %v", confirmErr)
	}
	if code != 409 {
		t.Fatalf("apply-now status = %d, want 409 after hold cleared under lock", code)
	}
	if _, hasAllow, err := s.loadRestartAllowRevision(ctx, gid); err != nil || hasAllow {
		t.Fatalf("orphaned allow left behind: hasAllow=%v err=%v", hasAllow, err)
	}
	if _, hasHold, err := s.loadRestartHold(ctx, gid); err != nil || hasHold {
		t.Fatalf("hold left behind: hasHold=%v err=%v", hasHold, err)
	}

	// Also exercise concurrent apply-now calls + confirmDeliveredConfig under -race.
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveRestartHold(ctx, gid, restartHold{
		Revision:   rev2,
		Since:      now,
		Deadline:   now.Add(10 * time.Minute),
		Kind:       gateChangeRestart,
		Reason:     restartHoldReason,
		Observable: true,
	}); err != nil {
		t.Fatal(err)
	}
	type applyResult struct {
		code int
		body string
	}
	applyCh := make(chan applyResult, 4)
	confirmErrCh := make(chan error, 1)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, nil)
			applyCh <- applyResult{code: w.Code, body: w.Body.String()}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		confirmErrCh <- s.confirmDeliveredConfig(context.Background(), gid, rev2)
	}()
	wg.Wait()
	close(applyCh)
	close(confirmErrCh)
	if err := <-confirmErrCh; err != nil {
		t.Fatalf("confirmDeliveredConfig failed: %v", err)
	}
	for res := range applyCh {
		if res.code != 200 && res.code != 409 {
			t.Fatalf("concurrent apply-now returned unexpected status %d: %s", res.code, res.body)
		}
	}
	_, hasHold, err := s.loadRestartHold(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	_, hasAllow, err := s.loadRestartAllowRevision(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	if hasHold && hasAllow {
		t.Fatalf("inconsistent restart window state: both hold and allow present")
	}
}

func TestBLeftoverPutRestartWindowSettingsNotifyQueryFailure(t *testing.T) {
	s, admin := newInstalledServer(t)
	_ = pairFakeGate(t, admin)
	logs := captureLog(t)

	boom := errors.New("gate query boom")
	s.Store.Ent.Gate.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			return nil, boom
		})
	}))

	threshold := 10
	w := admin.do("PUT", "/api/v1/admin/gates/restart-window", restartWindowSettings{
		Enabled:        true,
		MaxWaitMinutes: 30,
		Threshold:      &threshold,
	}, nil)
	if w.Code != 503 {
		t.Fatalf("expected 503 when Gate.Query fails, got %d body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v raw=%s", err, w.Body.String())
	}
	if body.Error.Code != "restart_window_notify_failed" {
		t.Fatalf("error code = %q, want %q (body=%s)", body.Error.Code, "restart_window_notify_failed", w.Body.String())
	}
	logText := logs.String()
	if !strings.Contains(logText, "restart_window.notify_gates") {
		t.Fatalf("expected restart_window.notify_gates in logs, got: %s", logText)
	}
	if !strings.Contains(logText, "failed") {
		t.Fatalf("expected failed outcome in logs, got: %s", logText)
	}
}

func TestBLeftoverRecordPendingDeliveryCorruptJSON(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gid := int(pairFakeGate(t, admin).id)
	key := deliveredPendingKey(gid)
	corruptRaw := "{broken-pending-json"
	if err := s.Store.KV.Set(ctx, key, corruptRaw, 0); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	cfg := contracts.GateConfig{
		Revision: 5,
		Version:  "v1",
		Inbounds: []contracts.Inbound{{ID: 1, Tag: "in-1", Kernel: "sing-box", Protocol: "vless", Port: 443}},
	}
	if err := s.recordPendingDelivery(ctx, gid, cfg); err != nil {
		t.Fatalf("recordPendingDelivery returned unexpected error after backup: %v", err)
	}
	logText := logs.String()
	if !strings.Contains(logText, "gate.restart_window.pending_decode") {
		t.Fatalf("expected gate.restart_window.pending_decode in logs, got: %s", logText)
	}
	if !strings.Contains(logText, "failed") {
		t.Fatalf("expected failed outcome in logs, got: %s", logText)
	}
	savedCorrupt, ok, err := s.Store.KV.Get(ctx, key+".corrupt")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || savedCorrupt != corruptRaw {
		t.Fatalf("corrupt pending payload not preserved at %s.corrupt: ok=%v got=%q want=%q", key, ok, savedCorrupt, corruptRaw)
	}
	// New pending entry should be stored cleanly.
	raw, ok, err := s.Store.KV.Get(ctx, key)
	if err != nil || !ok || raw == "" {
		t.Fatalf("expected new pending stored after backup: ok=%v err=%v raw=%q", ok, err, raw)
	}
	var p gateDeliveredProjection
	if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Revision != 5 {
		t.Fatalf("unexpected pending projection: err=%v p=%+v", err, p)
	}

	// If backing up corrupt pending fails, original key must not be overwritten.
	origKV := s.Store.KV
	t.Cleanup(func() { s.Store.KV = origKV })
	if err := origKV.Set(ctx, key, corruptRaw, 0); err != nil {
		t.Fatal(err)
	}
	_ = origKV.Del(ctx, key+".corrupt")
	backupErr := errors.New("pending corrupt backup failed")
	s.Store.KV = &hookKV{
		KV: origKV,
		onSet: func(_ context.Context, k, _ string, _ time.Duration) (error, bool) {
			if k == key+".corrupt" {
				return backupErr, true
			}
			return nil, false
		},
		onSNX: func(_ context.Context, k, _ string, _ time.Duration) (bool, error, bool) {
			if k == key+".corrupt" {
				return false, backupErr, true
			}
			return false, nil, false
		},
	}
	if err := s.recordPendingDelivery(ctx, gid, cfg); err == nil {
		t.Fatal("expected error when backing up corrupt pending KV fails")
	}
	stillRaw, ok, _ := origKV.Get(ctx, key)
	if !ok || stillRaw != corruptRaw {
		t.Fatalf("original corrupt pending overwritten on backup failure: ok=%v got=%q", ok, stillRaw)
	}
}

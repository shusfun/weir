package center

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/packages/dsh"
)

type claimRaceKV struct {
	store.KV
	key       string
	delCh     chan struct{}
	lastCtx   context.Context
	mu        sync.Mutex
	setNXErr  error
	setNXOnce bool
	setNXFake bool
	getErr    error
	getMiss   bool
}

func (k *claimRaceKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	k.mu.Lock()
	if key == k.key {
		if k.setNXErr != nil {
			err := k.setNXErr
			k.mu.Unlock()
			return false, err
		}
		if k.setNXOnce && k.setNXFake {
			k.mu.Unlock()
			return false, nil
		}
	}
	k.mu.Unlock()
	return k.KV.SetNX(ctx, key, value, ttl)
}

func (k *claimRaceKV) Get(ctx context.Context, key string) (string, bool, error) {
	k.mu.Lock()
	if key == k.key {
		if k.getErr != nil {
			err := k.getErr
			k.mu.Unlock()
			return "", false, err
		}
		if k.getMiss {
			k.mu.Unlock()
			return "", false, nil
		}
	}
	k.mu.Unlock()
	return k.KV.Get(ctx, key)
}

func (k *claimRaceKV) Del(ctx context.Context, keys ...string) error {
	k.mu.Lock()
	for _, key := range keys {
		if key == k.key {
			k.lastCtx = ctx
		}
	}
	k.mu.Unlock()
	err := k.KV.Del(ctx, keys...)
	for _, key := range keys {
		if key == k.key {
			select {
			case k.delCh <- struct{}{}:
			default:
			}
		}
	}
	return err
}

func (k *claimRaceKV) DelIfValue(ctx context.Context, key, value string) (bool, error) {
	if key == k.key {
		k.mu.Lock()
		k.lastCtx = ctx
		k.mu.Unlock()
	}
	deleted, err := k.KV.DelIfValue(ctx, key, value)
	if key == k.key {
		select {
		case k.delCh <- struct{}{}:
		default:
		}
	}
	return deleted, err
}

func TestDefenseClaimOldOwnerDoesNotDeleteNewClaim(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	ev := &SecurityEvent{ID: 9601, SourceIP: "203.0.113.21", Status: "new", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}

	rawKV := s.Store.KV
	delCh := make(chan struct{}, 4)
	s.Store.KV = &claimRaceKV{KV: rawKV, key: "defense-analyzing", delCh: delCh}

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }

	s.dsh.mu.Lock()
	s.dsh.endpoint = func() (string, string, bool) { return "http://127.0.0.1:1", "tok", true }
	s.dsh.jobRunner = func(jobCtx context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
		case <-jobCtx.Done():
			return dsh.JobResult{}, jobCtx.Err()
		}
	}
	s.dsh.mu.Unlock()
	t.Cleanup(unblock)

	w := admin.do("POST", "/api/v1/admin/defense/events/9601/analyze", nil, nil)
	if w.Code != 202 {
		t.Fatalf("expected 202, got %d %s", w.Code, w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first analyzeEvent goroutine did not enter jobRunner")
	}

	// Simulate TTL expiry followed by a new owner acquiring defense-analyzing.
	const newClaim = "9602:new-owner-token"
	if err := rawKV.Set(ctx, "defense-analyzing", newClaim, 7*time.Minute); err != nil {
		t.Fatal(err)
	}

	unblock()
	select {
	case <-delCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for old owner cleanup")
	}

	got, ok, err := rawKV.Get(ctx, "defense-analyzing")
	if err != nil || !ok || got != newClaim {
		t.Fatalf("old owner deleted or modified new owner claim: got=%q ok=%v err=%v want=%q", got, ok, err, newClaim)
	}
}

func TestDefenseClaimStatusAndConflictHideToken(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	ev := &SecurityEvent{ID: 9603, SourceIP: "203.0.113.23", Status: "new", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}

	rawKV := s.Store.KV
	delCh := make(chan struct{}, 4)
	s.Store.KV = &claimRaceKV{KV: rawKV, key: "defense-analyzing", delCh: delCh}

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }

	s.dsh.mu.Lock()
	s.dsh.endpoint = func() (string, string, bool) { return "http://127.0.0.1:1", "tok", true }
	s.dsh.jobRunner = func(jobCtx context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
		case <-jobCtx.Done():
			return dsh.JobResult{}, jobCtx.Err()
		}
	}
	s.dsh.mu.Unlock()
	t.Cleanup(unblock)

	w := admin.do("POST", "/api/v1/admin/defense/events/9603/analyze", nil, nil)
	if w.Code != 202 {
		t.Fatalf("expected 202, got %d %s", w.Code, w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("analyzeEvent goroutine did not enter jobRunner")
	}

	rawClaim, ok, err := rawKV.Get(ctx, "defense-analyzing")
	if err != nil || !ok {
		t.Fatalf("expected claim set, got ok=%v err=%v", ok, err)
	}
	idPart, token, hasSep := strings.Cut(rawClaim, ":")
	if !hasSep || idPart != "9603" || token == "" {
		t.Fatalf("expected claim format eventID:ownerToken, got %q", rawClaim)
	}
	if ttl, ttlOK, err := rawKV.TTL(ctx, defenseAnalyzingKey); err != nil || !ttlOK || ttl <= defenseAnalyzeTimeout {
		t.Fatalf("expected claim TTL > %s, got ttl=%s ok=%v err=%v", defenseAnalyzeTimeout, ttl, ttlOK, err)
	}

	wConflict := admin.do("POST", "/api/v1/admin/defense/events/9603/analyze", nil, nil)
	if wConflict.Code != 409 {
		t.Fatalf("expected 409, got %d %s", wConflict.Code, wConflict.Body.String())
	}
	if strings.Contains(wConflict.Body.String(), token) {
		t.Fatalf("409 response leaked owner token: %s", wConflict.Body.String())
	}
	var errResp struct {
		Error struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(wConflict.Body.Bytes(), &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Error.Code != "analysis_running" || errResp.Error.Detail != "事件 9603 正在分析" {
		t.Fatalf("unexpected 409 error=%+v", errResp.Error)
	}

	wList := admin.do("GET", "/api/v1/admin/defense/events", nil, nil)
	if wList.Code != 200 {
		t.Fatalf("expected 200, got %d %s", wList.Code, wList.Body.String())
	}
	if strings.Contains(wList.Body.String(), token) {
		t.Fatalf("listEvents leaked owner token: %s", wList.Body.String())
	}
	var listResp struct {
		Analyzing string `json:"analyzing"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Analyzing != "9603" {
		t.Fatalf("expected analyzing=9603, got %q", listResp.Analyzing)
	}

	unblock()
	select {
	case <-delCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claim release")
	}
}

func TestDefenseClaimConflictMessageWhenKeyMissing(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	ev := &SecurityEvent{ID: 9604, SourceIP: "203.0.113.24", Status: "new", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}

	kv := &claimRaceKV{KV: s.Store.KV, key: "defense-analyzing", setNXOnce: true, setNXFake: true, getMiss: true}
	s.Store.KV = kv

	for _, tc := range []struct {
		name   string
		getErr error
	}{
		{name: "missing", getErr: nil},
		{name: "get_error", getErr: errors.New("redis timeout")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kv.mu.Lock()
			kv.getErr = tc.getErr
			kv.getMiss = tc.getErr == nil
			kv.mu.Unlock()

			w := admin.do("POST", "/api/v1/admin/defense/events/9604/analyze", nil, nil)
			if w.Code != 409 {
				t.Fatalf("expected 409, got %d %s", w.Code, w.Body.String())
			}
			var errResp struct {
				Error struct {
					Code   string `json:"code"`
					Detail string `json:"detail"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
				t.Fatal(err)
			}
			if errResp.Error.Detail != "已有事件正在分析" {
				t.Fatalf("expected fallback detail %q, got %q", "已有事件正在分析", errResp.Error.Detail)
			}
		})
	}
}

func TestDefenseAnalyzeEventPropagatesSetNXError(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	sentinel := errors.New("redis connection refused")
	s.Store.KV = &claimRaceKV{KV: s.Store.KV, key: "defense-analyzing", setNXErr: sentinel}

	err := s.analyzeEvent(ctx, 9605)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected SetNX error %v to propagate, got %v", sentinel, err)
	}
}

func TestDefenseStartBGFailureReleasesClaimWithTimeout(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	ev := &SecurityEvent{ID: 9606, SourceIP: "203.0.113.26", Status: "new", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}

	delCh := make(chan struct{}, 1)
	raceKV := &claimRaceKV{KV: s.Store.KV, key: "defense-analyzing", delCh: delCh}
	s.Store.KV = raceKV

	s.bgMu.Lock()
	s.bgClosed = true
	s.bgMu.Unlock()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest("POST", "/api/v1/admin/defense/events/9606/analyze", nil)
	c.Request = req
	c.Params = gin.Params{{Key: "id", Value: "9606"}}

	s.analyzeEventHandler(c)
	if w.Code != 503 {
		t.Fatalf("expected 503 when startBG fails, got %d %s", w.Code, w.Body.String())
	}
	raceKV.mu.Lock()
	cleanupCtx := raceKV.lastCtx
	raceKV.mu.Unlock()
	if cleanupCtx == nil {
		t.Fatal("expected claim cleanup to be called on startBG failure")
	}
	if _, hasDeadline := cleanupCtx.Deadline(); !hasDeadline {
		t.Fatal("expected cleanup context to have a deadline on startBG failure")
	}
	if _, ok, err := s.Store.KV.Get(ctx, "defense-analyzing"); err != nil || ok {
		t.Fatalf("expected claim released on startBG failure, got ok=%v err=%v", ok, err)
	}
}

func TestParseDefenseAnalyzeEventID(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"9601", ""},
		{"9601:", ""},
		{":token", ""},
		{"abc:token", ""},
		{"0:token", ""},
		{"-5:token", ""},
		{" 9601:token", ""},
		{"9601:abcdef0123456789", "9601"},
	}
	for _, tc := range cases {
		if got := parseDefenseAnalyzeEventID(tc.raw); got != tc.want {
			t.Errorf("parseDefenseAnalyzeEventID(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

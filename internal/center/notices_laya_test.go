package center

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/layahost"
	"github.com/shusfun/weir/packages/laya"
)

func TestCenterLayaStatusFailuresAreNotCached(t *testing.T) {
	parallelTest(t)
	for _, test := range []struct {
		name  string
		cause error
	}{
		{name: "cancel", cause: context.Canceled},
		{name: "timeout", cause: context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := &Server{}
			s.layaHosting.operate = func(ctx context.Context, _ layahost.Request) (layahost.Response, error) {
				<-ctx.Done()
				return layahost.Response{}, test.cause
			}
			ctx := context.Background()
			if test.name == "cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			} else {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 10*time.Millisecond)
				defer cancel()
			}
			if s.centerLayaRunning(ctx, layahost.Deployment{Version: "v1", Spec: laya.DockerSpec{Digest: "digest"}}) {
				t.Fatal("failed status query returned running")
			}
			state := s.recommendationRuntime()
			state.mu.Lock()
			defer state.mu.Unlock()
			if !state.layaAt.IsZero() || state.layaWait != nil {
				t.Fatalf("failed query cached or left a waiter: %v", state.layaAt)
			}
		})
	}
}

func TestCenterLayaOldStatusCannotRefillAfterGenerationChanges(t *testing.T) {
	parallelTest(t)
	s := &Server{}
	statusStarted, releaseStatus := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.layaHosting.operate = func(ctx context.Context, req layahost.Request) (layahost.Response, error) {
		if req.Operation == "status" {
			once.Do(func() { close(statusStarted) })
			select {
			case <-releaseStatus:
				return layahost.Response{Status: laya.DockerStatus{State: laya.StateRunning}}, nil
			case <-ctx.Done():
				return layahost.Response{}, ctx.Err()
			}
		}
		return layahost.Response{}, errors.New("stop failed after invalidation")
	}
	doc := layahost.Deployment{Version: "v1", Spec: laya.DockerSpec{Digest: "digest"}}
	done := make(chan struct{})
	go func() { defer close(done); s.centerLayaRunning(context.Background(), doc) }()
	<-statusStarted
	_, _ = s.layaHostCall(context.Background(), doc, "stop")
	close(releaseStatus)
	<-done
	state := s.recommendationRuntime()
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.layaAt.IsZero() || state.layaKey != "" {
		t.Fatalf("in-flight stale status refilled the invalidated cache: %q %v", state.layaKey, state.layaAt)
	}
}

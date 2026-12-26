package center

import (
	"context"
	"testing"
	"time"
)

func TestConsoleEventPublishContextBoundedAndStopsOnClose(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)

	pubCtx, cancel := s.consoleEventPublishContext()
	defer cancel()
	deadline, ok := pubCtx.Deadline()
	if !ok {
		t.Fatal("consoleEventPublishContext must set a deadline")
	}
	if rem := time.Until(deadline); rem <= 0 || rem > consoleEventPublishTimeout+50*time.Millisecond {
		t.Fatalf("unexpected publish timeout remaining=%v want<=%v", rem, consoleEventPublishTimeout)
	}
	s.Close()
	select {
	case <-pubCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("consoleEventPublishContext was not canceled on Server.Close")
	}
	afterCtx, afterCancel := s.consoleEventPublishContext()
	defer afterCancel()
	if afterCtx.Err() == nil {
		t.Fatal("consoleEventPublishContext after Server.Close must already be canceled")
	}
}

func TestJobFinishContextPreservesTraceDetachesJobAndStopsOnClose(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)

	jobCtx, jobCancel := context.WithCancel(context.Background())
	jobCancel()

	src := context.WithValue(context.Background(), httpTraceKey{}, httpTrace{ID: "trace-http-1", Span: "span-1"})
	src = withTrace(src, "trace-task-1")

	finCtx, finCancel := s.jobFinishContext(jobCtx, src, jobFinishTimeout)
	defer finCancel()

	if finCtx.Err() != nil {
		t.Fatalf("jobFinishContext must ignore canceled job ctx, got %v", finCtx.Err())
	}
	if got := traceOf(finCtx); got != "trace-task-1" {
		t.Fatalf("traceOf = %q, want %q", got, "trace-task-1")
	}
	if ht, ok := finCtx.Value(httpTraceKey{}).(httpTrace); !ok || ht.ID != "trace-http-1" {
		t.Fatalf("httpTrace lost: %+v", ht)
	}
	deadline, ok := finCtx.Deadline()
	if !ok {
		t.Fatal("jobFinishContext must set a deadline")
	}
	if rem := time.Until(deadline); rem <= 0 || rem > jobFinishTimeout+50*time.Millisecond {
		t.Fatalf("unexpected job finish timeout remaining=%v want<=%v", rem, jobFinishTimeout)
	}

	s.Close()
	select {
	case <-finCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("jobFinishContext was not canceled on Server.Close")
	}
	afterCtx, afterCancel := s.jobFinishContext(context.Background(), src, jobFinishTimeout)
	defer afterCancel()
	if afterCtx.Err() == nil {
		t.Fatal("jobFinishContext after Server.Close must already be canceled")
	}
}

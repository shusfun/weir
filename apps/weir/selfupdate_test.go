package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/selfupdate"
)

func TestRunSelfUpdateApplyRetriesOnBusyAndStopsCleanly(t *testing.T) {
	t.Run("retries_busy_then_succeeds", func(t *testing.T) {
		var calls int
		var logs []string
		err := runSelfUpdateApply(t.Context(), func(context.Context) error {
			calls++
			if calls < 3 {
				return fmt.Errorf("%w: test busy", selfupdate.ErrBusy)
			}
			return nil
		}, 5*time.Millisecond, func(line string) {
			logs = append(logs, line)
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 3 {
			t.Fatalf("calls = %d, want 3", calls)
		}
		if len(logs) != 1 {
			t.Fatalf("wait prompt should log once, got %d: %v", len(logs), logs)
		}
	})

	t.Run("exits_immediately_on_non_busy_error", func(t *testing.T) {
		sentinel := errors.New("bad request")
		var calls int
		var logs []string
		err := runSelfUpdateApply(t.Context(), func(context.Context) error {
			calls++
			return sentinel
		}, 5*time.Second, func(line string) {
			logs = append(logs, line)
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want %v", err, sentinel)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
		if len(logs) != 0 {
			t.Fatalf("unexpected wait logs: %v", logs)
		}
	})

	t.Run("returns_context_error_when_cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls int
		enteredWait := make(chan struct{})
		go func() {
			<-enteredWait
			cancel()
		}()
		start := time.Now()
		err := runSelfUpdateApply(ctx, func(context.Context) error {
			calls++
			if calls == 1 {
				close(enteredWait)
			}
			return selfupdate.ErrBusy
		}, 5*time.Second, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if time.Since(start) > time.Second {
			t.Fatalf("cancellation waited too long: %v", time.Since(start))
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
	})
}

func TestParseSelfUpdateArgs(t *testing.T) {
	for _, bad := range [][]string{
		nil,
		{"--version", "v"},
		{"--rollback", "--version", "0.1.14"},
		{"--rollback", "--reinstall"},
		{"--apply", "--version", "0.1.14"},
		{"--apply", "--rollback"},
		{"--apply", "--reinstall"},
		{"0.1.14"},
	} {
		if _, code := parseSelfUpdateArgs(bad); code != 2 {
			t.Fatalf("args %v returned code %d, want 2", bad, code)
		}
	}

	opts, code := parseSelfUpdateArgs([]string{"--version", " v0.1.14 ", "--reinstall"})
	if code != 0 || opts.apply || opts.rollback || !opts.reinstall || opts.version != "0.1.14" {
		t.Fatalf("got opts=%+v code=%d", opts, code)
	}

	opts, code = parseSelfUpdateArgs([]string{"--rollback"})
	if code != 0 || opts.apply || !opts.rollback || opts.reinstall || opts.version != "" {
		t.Fatalf("got opts=%+v code=%d", opts, code)
	}

	opts, code = parseSelfUpdateArgs([]string{"--apply"})
	if code != 0 || !opts.apply || opts.rollback || opts.reinstall || opts.version != "" {
		t.Fatalf("got opts=%+v code=%d", opts, code)
	}
}

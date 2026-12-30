package center

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitCredSyncStarted(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.creds.mu.Lock()
		started := s.creds.started
		s.creds.mu.Unlock()
		if started {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("cred syncer did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func credSyncOperationLines(logText string) []string {
	var out []string
	for _, line := range strings.Split(logText, "\n") {
		if strings.Contains(line, "operation=cred.sync") {
			out = append(out, line)
		}
	}
	return out
}

func TestCredSyncerOperationReasonLog(t *testing.T) {
	t.Run("failed_summary_includes_redacted_reason", func(t *testing.T) {
		s, _, _ := setupGate(t)
		logs := captureLog(t)

		const rawSecret = "TOK-SECRET-CRED-SYNC-9876"
		const rawCreds = "user:pass@"
		var injected atomic.Bool
		origLock := s.Store.Lock
		s.Store.Lock = &testHookLocker{
			Locker: origLock,
			do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
				if name == "cred-sync" && injected.CompareAndSwap(false, true) {
					return errors.New("sync upstream https://" + rawCreds + "sub.example/api/v1/subscribe?token=" + rawSecret + ": connection refused")
				}
				return origLock.Do(lockCtx, name, fn)
			},
		}
		t.Cleanup(func() { s.Store.Lock = origLock })

		runCtx, stop := context.WithCancel(t.Context())
		exited := make(chan struct{})
		go func() {
			s.runCredSync(runCtx)
			close(exited)
		}()
		defer func() {
			stop()
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Error("cred syncer goroutine did not exit")
			}
		}()
		waitCredSyncStarted(t, s)

		seq, err := s.RequestCredSync(withTrace(t.Context(), "trace-cred-fail-1"))
		if err != nil {
			t.Fatal(err)
		}

		deadline := time.Now().Add(5 * time.Second)
		for {
			st := s.credSyncStatus()
			if st.LastError != "" && !st.Running && injected.Load() {
				if st.Done >= seq {
					t.Fatalf("failed sync unexpectedly advanced done=%d seq=%d", st.Done, seq)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for failed cred.sync summary; status=%+v logs=%s", st, logs.String())
			}
			time.Sleep(15 * time.Millisecond)
		}

		lines := credSyncOperationLines(logs.String())
		if len(lines) == 0 {
			t.Fatalf("missing operation=cred.sync summary line in logs:\n%s", logs.String())
		}
		var failLine string
		for _, line := range lines {
			if strings.Contains(line, "outcome=failed") {
				failLine = line
				break
			}
		}
		if failLine == "" {
			t.Fatalf("missing outcome=failed cred.sync summary line:\n%s", strings.Join(lines, "\n"))
		}
		if !strings.Contains(failLine, "reason=") {
			t.Fatalf("failed cred.sync summary missing reason field:\n%s", failLine)
		}
		if !strings.Contains(failLine, "https://sub.example/") || !strings.Contains(failLine, "connection refused") {
			t.Fatalf("failed cred.sync summary reason missing sanitized host/cause:\n%s", failLine)
		}
		for _, leaked := range []string{rawSecret, rawCreds, "subscribe?token="} {
			if strings.Contains(failLine, leaked) {
				t.Fatalf("failed cred.sync summary leaked secret %q:\n%s", leaked, failLine)
			}
		}
		// 失败登记退回队列，等待下一轮重试。
		s.creds.mu.Lock()
		pendingLen := len(s.creds.pending)
		s.creds.mu.Unlock()
		if pendingLen == 0 {
			t.Fatal("failed cred.sync did not requeue trace for retry")
		}
	})

	t.Run("succeeded_summary_omits_reason", func(t *testing.T) {
		s, _, _ := setupGate(t)
		logs := captureLog(t)

		runCtx, stop := context.WithCancel(t.Context())
		exited := make(chan struct{})
		go func() {
			s.runCredSync(runCtx)
			close(exited)
		}()
		defer func() {
			stop()
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Error("cred syncer goroutine did not exit")
			}
		}()
		waitCredSyncStarted(t, s)

		seq, err := s.RequestCredSync(withTrace(t.Context(), "trace-cred-ok-1"))
		if err != nil {
			t.Fatal(err)
		}

		deadline := time.Now().Add(5 * time.Second)
		for {
			st := s.credSyncStatus()
			if st.Done >= seq && !st.Running {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for succeeded cred.sync; status=%+v logs=%s", st, logs.String())
			}
			time.Sleep(15 * time.Millisecond)
		}

		lines := credSyncOperationLines(logs.String())
		if len(lines) == 0 {
			t.Fatalf("missing operation=cred.sync summary line in logs:\n%s", logs.String())
		}
		var okLine string
		for _, line := range lines {
			if strings.Contains(line, "outcome=succeeded") {
				okLine = line
				break
			}
		}
		if okLine == "" {
			t.Fatalf("missing outcome=succeeded cred.sync summary line:\n%s", strings.Join(lines, "\n"))
		}
		if strings.Contains(okLine, "reason=") {
			t.Fatalf("succeeded cred.sync summary must omit reason field:\n%s", okLine)
		}
	})
}

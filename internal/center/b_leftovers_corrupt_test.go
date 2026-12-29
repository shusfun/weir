package center

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestBLeftoverAppendKernelEventsCorruptKV(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gateID := int(pairFakeGate(t, admin).id)
	key := "gate-kernel-events:" + itoa(gateID)
	corruptRaw := "{broken-kernel-events-original"
	if err := s.Store.KV.Set(ctx, key, corruptRaw, 0); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	err := s.appendKernelEvents(ctx, gateID, 10, "trace-corrupt", []contracts.KernelEvent{
		{At: now, Kernel: "xray", Kind: contracts.KernelEventHotUsersSucceeded, Reason: "hot_users"},
	})
	if err != nil {
		t.Fatalf("appendKernelEvents returned unexpected error after backup: %v", err)
	}
	logText := logs.String()
	if !strings.Contains(logText, "kernel_events.decode") {
		t.Fatalf("expected kernel_events.decode in logs, got: %s", logText)
	}
	if !strings.Contains(logText, "failed") {
		t.Fatalf("expected failed outcome in logs, got: %s", logText)
	}
	savedCorrupt, ok, err := s.Store.KV.Get(ctx, key+".corrupt")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || savedCorrupt != corruptRaw {
		t.Fatalf("corrupt raw payload not preserved at %s.corrupt: ok=%v got=%q want=%q", key, ok, savedCorrupt, corruptRaw)
	}
	events := s.kernelEvents(ctx, gateID)
	if len(events) != 1 || events[0]["kind"] != contracts.KernelEventHotUsersSucceeded {
		t.Fatalf("expected new hot_users_succeeded event recorded, got %v", events)
	}

	// If preserving the corrupt payload fails, appendKernelEvents must return error
	// and must not overwrite the original corrupt KV value.
	origKV := s.Store.KV
	t.Cleanup(func() { s.Store.KV = origKV })
	if err := origKV.Set(ctx, key, corruptRaw, 0); err != nil {
		t.Fatal(err)
	}
	_ = origKV.Del(ctx, key+".corrupt")
	backupErr := errors.New("corrupt backup write failed")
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
	err = s.appendKernelEvents(ctx, gateID, 11, "trace-corrupt-fail", []contracts.KernelEvent{
		{At: now.Add(time.Second), Kernel: "xray", Kind: contracts.KernelEventHotUsersSucceeded},
	})
	if err == nil {
		t.Fatal("expected error when backing up corrupt KV fails")
	}
	stillRaw, ok, _ := origKV.Get(ctx, key)
	if !ok || stillRaw != corruptRaw {
		t.Fatalf("original corrupt KV overwritten on backup failure: ok=%v got=%q", ok, stillRaw)
	}
}

func TestBLeftoverSaveCFCenterLastErrorLogsSaveFailure(t *testing.T) {
	s, _ := newInstalledServer(t)
	logs := captureLog(t)
	s.Store.Ent.Setting.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			return nil, errors.New("setting save boom")
		})
	})
	s.saveCFCenterLastError(t.Context(), cfCenterAccessStored{}, "upstream failed")
	logText := logs.String()
	if !strings.Contains(logText, "cf.center.last_error.save") {
		t.Fatalf("expected cf.center.last_error.save in logs, got: %s", logText)
	}
	if !strings.Contains(logText, "failed") {
		t.Fatalf("expected failed outcome in logs, got: %s", logText)
	}
}

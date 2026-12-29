package center

import (
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestCorruptBackupSetNXFalseLogsStage(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	gid := int(pairFakeGate(t, admin).id)

	// 1. restart_window_store.go: existing delivered-pending corrupt backup must keep the old backup and log an operationStage when SetNX returns created=false.
	pendingKey := deliveredPendingKey(gid)
	oldPendingBackup := "{old-pending-backup"
	newPendingCorrupt := "{new-pending-corrupt"
	if err := s.Store.KV.Set(ctx, pendingKey+".corrupt", oldPendingBackup, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(ctx, pendingKey, newPendingCorrupt, 0); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	cfg := contracts.GateConfig{
		Revision: 7,
		Version:  "v1",
		Inbounds: []contracts.Inbound{{ID: 1, Tag: "in-1", Kernel: "sing-box", Protocol: "vless", Port: 443}},
	}
	if err := s.recordPendingDelivery(ctx, gid, cfg); err != nil {
		t.Fatalf("recordPendingDelivery err = %v", err)
	}
	if got, ok, err := s.Store.KV.Get(ctx, pendingKey+".corrupt"); err != nil || !ok || got != oldPendingBackup {
		t.Fatalf("existing pending corrupt backup must be kept: ok=%v err=%v got=%q", ok, err, got)
	}
	pendingLog := logs.String()
	if !strings.Contains(pendingLog, "gate.restart_window.pending_corrupt_backup") || !strings.Contains(pendingLog, "未另存") {
		t.Fatalf("expected operationStage log when pending corrupt backup already exists, got: %s", pendingLog)
	}

	// 2. kernel_events.go: existing kernel-events corrupt backup must keep the old backup and log an operationStage when SetNX returns created=false.
	evKey := "gate-kernel-events:" + itoa(gid)
	oldEvBackup := "{old-events-backup"
	newEvCorrupt := "{new-events-corrupt"
	if err := s.Store.KV.Set(ctx, evKey+".corrupt", oldEvBackup, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(ctx, evKey, newEvCorrupt, 0); err != nil {
		t.Fatal(err)
	}
	logs = captureLog(t)
	err := s.appendKernelEvents(ctx, gid, 8, "trace-dup-corrupt", []contracts.KernelEvent{
		{At: time.Now().UTC().Truncate(time.Millisecond), Kernel: "xray", Kind: contracts.KernelEventHotUsersSucceeded, Reason: "hot_users"},
	})
	if err != nil {
		t.Fatalf("appendKernelEvents err = %v", err)
	}
	if got, ok, err := s.Store.KV.Get(ctx, evKey+".corrupt"); err != nil || !ok || got != oldEvBackup {
		t.Fatalf("existing kernel events corrupt backup must be kept: ok=%v err=%v got=%q", ok, err, got)
	}
	evLog := logs.String()
	if !strings.Contains(evLog, "kernel_events.corrupt_backup") || !strings.Contains(evLog, "未另存") {
		t.Fatalf("expected operationStage log when kernel events corrupt backup already exists, got: %s", evLog)
	}
}

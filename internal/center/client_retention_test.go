package center

import (
	"context"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/clientlinestat"
	"github.com/shusfun/weir/packages/contracts"
)

func TestPruneClientLineStats(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "ret-alice@example.test", "Passw0rd1!")
	devID, _ := pairTestClientDevice(t, alice, aliceLinkID, "Alice Mac", "macos")

	policy := contracts.RetentionPolicy{HourlyDays: 30}
	addRow := func(dID int, bucket time.Time, line string) int {
		t.Helper()
		row, err := s.Store.Ent.ClientLineStat.Create().
			SetDeviceID(dID).
			SetUserID(aliceID).
			SetBucketAt(bucket).
			SetLine(line).
			SetAttempts(10).
			SetSuccesses(10).
			SetDrops(0).
			SetLatencyHist([]int64{10, 0, 0, 0, 0, 0, 0, 0}).
			Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}

	expiredID := addRow(devID, now.AddDate(0, 0, -31), "EXPIRED-01")
	keepID := addRow(devID, now.AddDate(0, 0, -29), "KEEP-01")
	orphanID := addRow(999999, now.Add(-time.Hour), "ORPHAN-01")

	if err := s.pruneClientLineStats(ctx, now, policy); err != nil {
		t.Fatalf("pruneClientLineStats: %v", err)
	}

	rows, err := s.Store.Ent.ClientLineStat.Query().Order(clientlinestat.ByID()).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != keepID {
		t.Fatalf("after prune rows = %+v, want only id=%d (expired=%d orphan=%d)", rows, keepID, expiredID, orphanID)
	}

	// Verify deleting all devices still cleans up remaining orphan rows via PruneSamples.
	if err := s.Store.Ent.ClientDevice.DeleteOneID(devID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneSamples(ctx, now); err != nil {
		t.Fatalf("PruneSamples: %v", err)
	}
	remaining, err := s.Store.Ent.ClientLineStat.Query().Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 rows after PruneSamples with deleted device, got %d", remaining)
	}
}

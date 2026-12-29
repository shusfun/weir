package center

import (
	"testing"
	"time"
)

func TestSubAlertClientPullGap(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	u := s.Store.Ent.User.Create().SetEmail("subalert-client@example.test").SetPasswordHash("fixture").SaveX(ctx)
	lSuppressed := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("活跃设备抑制").SetToken(randomToken(16)).SaveX(ctx)
	lRevoked := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("已撤销设备仍告警").SetToken(randomToken(16)).SaveX(ctx)
	lNoPull := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("无拉取记录").SetToken(randomToken(16)).SaveX(ctx)

	// Both links have a last OK pull older than 2*3600s (overdue).
	s.Store.Ent.SubPull.Create().SetLinkID(lSuppressed.ID).SetUserID(u.ID).SetAt(now.Add(-3 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lRevoked.ID).SetUserID(u.ID).SetAt(now.Add(-3 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)

	// Active non-revoked device seen 30m ago suppresses sub.pull_gap on lSuppressed.
	s.Store.Ent.ClientDevice.Create().
		SetUserID(u.ID).SetLinkID(lSuppressed.ID).SetPublicKey("pk-suppressed").SetName("Mac").SetPlatform("macos").
		SetLastSeenAt(now.Add(-30 * time.Minute)).
		SaveX(ctx)

	// Revoked device seen 30m ago must NOT suppress sub.pull_gap on lRevoked.
	s.Store.Ent.ClientDevice.Create().
		SetUserID(u.ID).SetLinkID(lRevoked.ID).SetPublicKey("pk-revoked").SetName("OldMac").SetPlatform("macos").
		SetLastSeenAt(now.Add(-30 * time.Minute)).
		SetRevokedAt(now.Add(-10 * time.Minute)).
		SaveX(ctx)

	// Active device on a link with NO pull records keeps the link in "unknown" (no alert).
	s.Store.Ent.ClientDevice.Create().
		SetUserID(u.ID).SetLinkID(lNoPull.ID).SetPublicKey("pk-nopull").SetName("Phone").SetPlatform("ios").
		SetLastSeenAt(now.Add(-5 * time.Minute)).
		SaveX(ctx)

	conds, err := s.alertConditions(ctx, now, defaultAlertRules())
	if err != nil {
		t.Fatal(err)
	}
	var gaps []alertCondition
	for _, c := range conds {
		if c.Kind == alertSubPullGap {
			gaps = append(gaps, c)
		}
	}
	if len(gaps) != 1 || gaps[0].ObjectID != lRevoked.ID {
		t.Fatalf("want exactly 1 sub.pull_gap on revoked link %d, got %+v", lRevoked.ID, gaps)
	}
}

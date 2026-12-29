package center

import (
	"testing"
	"time"
)

func TestSubAlertPullGapAndRecovery(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	u := s.Store.Ent.User.Create().SetEmail("subalert@example.test").SetPasswordHash("fixture").SaveX(ctx)
	lGap := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("主力订阅").SetToken(randomToken(16)).SaveX(ctx)
	lOK := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("正常订阅").SetToken(randomToken(16)).SaveX(ctx)
	lDisabled := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("停用订阅").SetToken(randomToken(16)).SetEnabled(false).SaveX(ctx)
	lExpired := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("过期订阅").SetToken(randomToken(16)).SetEndsAt(now.Add(-time.Hour)).SaveX(ctx)
	_ = s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("从未拉取").SetToken(randomToken(16)).SaveX(ctx)

	s.Store.Ent.SubPull.Create().SetLinkID(lGap.ID).SetUserID(u.ID).SetAt(now.Add(-2*time.Hour - time.Minute)).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lOK.ID).SetUserID(u.ID).SetAt(now.Add(-time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lDisabled.ID).SetUserID(u.ID).SetAt(now.Add(-24 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lExpired.ID).SetUserID(u.ID).SetAt(now.Add(-24 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)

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
	if len(gaps) != 1 {
		t.Fatalf("want 1 %s condition, got %d: %+v", alertSubPullGap, len(gaps), gaps)
	}
	g := gaps[0]
	if g.Kind != "sub.pull_gap" || g.Severity != "warning" || g.ObjectType != "link" || g.ObjectID != lGap.ID || g.Href != "/links?user="+itoa(u.ID) {
		t.Fatalf("unexpected condition: %+v", g)
	}

	// 补一条成功拉取后恢复，条件消失。
	s.Store.Ent.SubPull.Create().SetLinkID(lGap.ID).SetUserID(u.ID).SetAt(now).SetStatus("ok").SetExpectedIntervalSec(3600).SaveX(ctx)
	conds, err = s.alertConditions(ctx, now, defaultAlertRules())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range conds {
		if c.Kind == alertSubPullGap {
			t.Fatalf("expected %s condition to clear after recovery, got %+v", alertSubPullGap, c)
		}
	}
}

package center

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func TestGateCapacityNoticesAndAutomaticPlan(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := context.WithValue(t.Context(), httpTraceKey{}, httpTrace{ID: "2c3a17b1d47b4bd3aa8f692b26357a11"})
	other := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(other.id)).SetLastSeenAt(time.Now()).ExecX(ctx)
	path := "/api/v1/admin/gates/" + itoa(int(fg.id)) + "/traffic"
	v := mustJSON(t, admin, "GET", path, nil, 200)
	body := map[string]any{"quota": 1000, "mode": "sum", "reset_day": 1, "revision": v["revision"]}
	mustJSON(t, admin, "PUT", path, body, 200)
	now := time.Now().UTC()
	start, next := networkPeriod(now, 1)
	usage := gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: 800}
	saveUsage := func() {
		s.Store.Ent.Resource.Create().SetKind(gateTrafficKind).SetKey(itoa(int(fg.id))).SetData(toMap(usage)).OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().ExecX(ctx)
	}
	saveUsage()
	warning := s.gateTrafficNotices(ctx)
	if len(warning) != 1 || warning[0].Extra["alert"] != "warning" || !strings.Contains(warning[0].Action.To, "traffic=") {
		t.Fatal(warning)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/notices/"+warning[0].ID+"/dismiss", map[string]any{}, 200)
	aid := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx).ID
	if !s.dismissed(ctx, aid)[warning[0].ID] {
		t.Fatal("dismiss not stored")
	}
	usage.TotalTX = 970
	saveUsage()
	critical := s.gateTrafficNotices(ctx)
	if len(critical) != 1 || critical[0].ID == warning[0].ID || critical[0].Extra["alert"] != "critical" {
		t.Fatal(critical)
	}
	if strings.Contains(critical[0].Detail, "已自动移出内置自动选择") {
		t.Fatal("auto-exclude text shown while switch is off:", critical[0].Detail)
	}
	v = mustJSON(t, admin, "GET", path, nil, 200)
	body["revision"] = v["revision"]
	body["auto_deprioritize"] = true
	mustJSON(t, admin, "PUT", path, body, 200)
	critical = s.gateTrafficNotices(ctx)
	if len(critical) != 1 || !strings.Contains(critical[0].Detail, "；该 VPS 的节点已自动移出内置自动选择，仅保留手选") {
		t.Fatal("missing auto-exclude notice text:", critical)
	}
	// A stale high total is still a known lower bound within the same period.
	usage.ObservedAt = now.Add(-5 * time.Minute)
	saveUsage()
	if !strings.Contains(s.gateTrafficNotices(ctx)[0].Detail, "过期") {
		t.Fatal("stale status hidden")
	}
	usage.Start = start.AddDate(0, -1, 0)
	saveUsage()
	if len(s.gateTrafficNotices(ctx)) != 0 {
		t.Fatal("prior period still alerts")
	}
	// A current period can resume after missing data without losing settings.
	usage.Start, usage.Next = start, next
	usage.ObservedAt = now
	saveUsage()
	settings, _, err := readGateTraffic(ctx, s.Store.Ent, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	if !settings.AutoDeprioritize {
		t.Fatal("strategy not persisted")
	}
}

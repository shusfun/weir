package center

import (
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func TestAlertVPSTrafficCopyAndStaleness(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	start, next := networkPeriod(now, 1)

	g := s.Store.Ent.Gate.Create().
		SetName("vps-traffic-1").
		SetPublicKey("pk-vps-traffic-1").
		SetStatus(gate.StatusActive).
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.55").
		SetLastSeenAt(now).
		SetHost(map[string]any{}).
		SaveX(ctx)

	saveTraffic := func(used uint64, observedAt time.Time) {
		cfgData := mustToMap(t, gateTrafficSettings{
			Quota:    1000,
			Mode:     "sum",
			ResetDay: 1,
		})
		usageData := mustToMap(t, gateNetworkUsage{
			Start:      start,
			Next:       next,
			ObservedAt: observedAt,
			RX:         used / 2,
			TX:         used - used/2,
			TotalRX:    used / 2,
			TotalTX:    used - used/2,
		})
		s.Store.Ent.Resource.Create().
			SetKind(gateTrafficConfigKind).
			SetKey(itoa(g.ID)).
			SetOwnerID(g.ID).
			SetData(cfgData).
			OnConflictColumns(resource.FieldKind, resource.FieldKey).
			UpdateNewValues().
			ExecX(ctx)
		s.Store.Ent.Resource.Create().
			SetKind(gateTrafficKind).
			SetKey(itoa(g.ID)).
			SetOwnerID(g.ID).
			SetData(usageData).
			OnConflictColumns(resource.FieldKind, resource.FieldKey).
			UpdateNewValues().
			ExecX(ctx)
	}

	findVPSTraffic := func() alertCondition {
		t.Helper()
		rules, err := s.alertRules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conds, err := s.alertConditions(ctx, now, rules)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range conds {
			if c.Kind == alertVPSTraffic && c.ObjectID == g.ID {
				return c
			}
		}
		t.Fatalf("gate_traffic alert for gate %d not found", g.ID)
		return alertCondition{}
	}

	// 1) 用量 85%、观测时间 = now-2 分钟：含过期提示与校准提示。
	saveTraffic(850, now.Add(-2*time.Minute))
	stale := findVPSTraffic()
	if stale.Severity != "warning" {
		t.Fatalf("stale 85%% severity = %q, want warning", stale.Severity)
	}
	if !strings.Contains(stale.Detail, "观测已过期，显示最后累计值") || !strings.Contains(stale.Detail, "可按供应商账单校准") {
		t.Fatalf("stale detail missing expected copy: %q", stale.Detail)
	}
	if stale.message != stale.Detail {
		t.Fatalf("message must follow Detail: msg=%q detail=%q", stale.message, stale.Detail)
	}

	// 2) 用量 85%、观测时间 = now-10 秒：只含校准提示，不含过期提示。
	saveTraffic(850, now.Add(-10*time.Second))
	fresh := findVPSTraffic()
	if fresh.Severity != "warning" {
		t.Fatalf("fresh 85%% severity = %q, want warning", fresh.Severity)
	}
	if strings.Contains(fresh.Detail, "观测已过期，显示最后累计值") {
		t.Fatalf("fresh detail must not claim stale: %q", fresh.Detail)
	}
	if !strings.Contains(fresh.Detail, "可按供应商账单校准") {
		t.Fatalf("fresh detail missing calibration copy: %q", fresh.Detail)
	}
	if fresh.message != fresh.Detail {
		t.Fatalf("message must follow Detail: msg=%q detail=%q", fresh.message, fresh.Detail)
	}

	// 3) 用量 50%、观测时间 = now-2 分钟：Severity 为空、不带这两句。
	saveTraffic(500, now.Add(-2*time.Minute))
	low := findVPSTraffic()
	if low.Severity != "" {
		t.Fatalf("50%% severity = %q, want empty", low.Severity)
	}
	if strings.Contains(low.Detail, "观测已过期，显示最后累计值") || strings.Contains(low.Detail, "可按供应商账单校准") {
		t.Fatalf("50%% detail must not include warning suffixes: %q", low.Detail)
	}
	if low.message != low.Detail {
		t.Fatalf("message must follow Detail: msg=%q detail=%q", low.message, low.Detail)
	}
}

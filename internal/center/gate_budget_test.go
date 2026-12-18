package center

import (
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
)

func budgetRow(gid int, alloc, confirmed, used int64, rate float64) *ent.Budget {
	return &ent.Budget{GateID: gid, Allocated: alloc, Confirmed: confirmed, Used: used, Rate: rate}
}

// reserved 是各 Gate 实际可能被用掉的额度合计（新值、已确认的值、已下发未确认的值取最大）。不变量：不超过剩余额度。
func reserved(plan map[int]int64, rows []*ent.Budget) int64 {
	total := int64(0)
	for _, r := range rows {
		v := max(plan[r.GateID], r.Confirmed, r.Allocated)
		if v-r.Used > 0 {
			total += v - r.Used
		}
	}
	return total
}

func TestPlanSingleGateGetsEverything(t *testing.T) {
	parallelTest(t)
	plan := planBudgets(10<<30, []*ent.Budget{budgetRow(1, 0, 0, 3<<30, 0)}, nil)
	if plan[1] != 13<<30 {
		t.Fatalf("plan = %d", plan[1])
	}
}

func TestPlanMultiGateChunksAndNeverOverAllocates(t *testing.T) {
	parallelTest(t)
	const gib = int64(1 << 30)
	rows := []*ent.Budget{budgetRow(1, 0, 0, 0, 0), budgetRow(2, 0, 0, 0, float64(5*gib)/86400)}
	plan := planBudgets(100*gib, rows, nil)
	if plan[1] != minChunk {
		t.Fatalf("idle gate chunk = %d, want %d", plan[1], minChunk)
	}
	if plan[2] < 4*gib || plan[2] > 6*gib {
		t.Fatalf("busy gate chunk = %d, want about 5 GiB", plan[2])
	}
	// 只剩很少额度时，两台合计也不能超过剩余。
	plan = planBudgets(40<<20, rows, nil)
	if got := reserved(plan, rows); got > 40<<20 {
		t.Fatalf("reserved %d > remaining", got)
	}
}

func TestPlanShrinkWaitsForConfirmation(t *testing.T) {
	parallelTest(t)
	const gib = int64(1 << 30)
	// 用户原来只在 Gate 1 上，整份 10 GiB 已确认；现在多了 Gate 2。
	rows := []*ent.Budget{budgetRow(1, 10*gib, 10*gib, 1*gib, 0), budgetRow(2, 0, 0, 0, 0)}
	plan := planBudgets(9*gib, rows, nil)
	if plan[1] >= 10*gib {
		t.Fatalf("gate 1 must be cut back, got %d", plan[1])
	}
	// Gate 1 尚未确认下调，仍按 10 GiB 占用：Gate 2 这一轮拿不到额度，合计不超额。
	if plan[2] != 0 {
		t.Fatalf("gate 2 = %d before gate 1 confirmed the cut", plan[2])
	}
	if got := reserved(plan, rows); got > 9*gib {
		t.Fatalf("reserved %d > remaining", got)
	}
	// Gate 1 确认后再次计算：Gate 2 拿到一块。
	rows[0].Allocated, rows[0].Confirmed = plan[1], plan[1]
	plan = planBudgets(9*gib, rows, nil)
	if plan[2] != minChunk {
		t.Fatalf("gate 2 after confirm = %d", plan[2])
	}
	if got := reserved(plan, rows); got > 9*gib {
		t.Fatalf("reserved %d > remaining", got)
	}
}

// 一台 Gate 的上调已经下发、还没确认时又要下调：它可能已按上调后的值放行，另一台不能按「已下调」来拿额度。
// （容器验收 QUOTA-01 实测到两台合计 336 MiB > 200 MiB 额度。）
func TestPlanUnconfirmedRaiseStillCounts(t *testing.T) {
	parallelTest(t)
	const mib = int64(1 << 20)
	busy := float64(3 * mib) // 3 MiB/s：24 小时一块远大于剩余额度
	rows := []*ent.Budget{budgetRow(1, 168*mib, 32*mib, 4*mib, busy), budgetRow(2, 32*mib, 32*mib, 5*mib, busy)}
	remaining := 200*mib - 9*mib
	plan := planBudgets(remaining, rows, nil)
	if got := reserved(plan, rows); got > remaining {
		t.Fatalf("reserved %d MiB > remaining %d MiB: %v", got>>20, remaining>>20, plan)
	}
}

func TestPlanExhaustedUserGetsNothingMore(t *testing.T) {
	parallelTest(t)
	rows := []*ent.Budget{budgetRow(1, 5<<30, 5<<30, 5<<30, 0), budgetRow(2, 1<<30, 1<<30, 1<<30, 0)}
	plan := planBudgets(0, rows, nil)
	if plan[1] != 5<<30 || plan[2] != 1<<30 {
		t.Fatalf("plan = %v", plan)
	}
}

func TestPlanDoesNotTurnMeterOvershootIntoGrant(t *testing.T) {
	parallelTest(t)
	const mib = int64(1 << 20)
	rows := []*ent.Budget{budgetRow(1, 160*mib, 168*mib, 36*mib, 3*float64(mib)), budgetRow(2, 32*mib, 32*mib, 37*mib, 3*float64(mib))}
	plan := planBudgets(127*mib, rows, nil)
	if plan[2] > 32*mib {
		t.Fatalf("meter overshoot became a new grant: %v", plan)
	}
}

func TestPlanReclaimsFromLongOfflineGate(t *testing.T) {
	parallelTest(t)
	const gib = int64(1 << 30)
	// Gate 1 持有已确认的 10 GiB 后长期离线，一直没有确认下调；Gate 2 在线。
	rows := []*ent.Budget{budgetRow(1, 2*gib, 10*gib, 1*gib, 0), budgetRow(2, 0, 0, 0, 0)}
	plan := planBudgets(9*gib, rows, nil)
	if plan[2] != 0 {
		t.Fatalf("without timeout gate 2 must wait, got %d", plan[2])
	}
	// 超时后不再按旧值占用：Gate 2 拿到一块，离线的 Gate 1 不会再加额度。
	stale := map[int]bool{1: true}
	plan = planBudgets(9*gib, rows, stale)
	if plan[2] != minChunk {
		t.Fatalf("gate 2 after timeout = %d", plan[2])
	}
	if plan[1] > rows[0].Allocated {
		t.Fatalf("offline gate grew to %d", plan[1])
	}
	total := plan[1] - rows[0].Used + plan[2] - rows[1].Used
	if total > 9*gib {
		t.Fatalf("allocated %d > remaining", total)
	}
}

func TestPlanHighWaterHysteresisAvoidsDecayChurn(t *testing.T) {
	parallelTest(t)
	const mib = int64(1 << 20)
	// Gate 1 持有 150 MiB，当前速率对应 chunk = 100 MiB（在 [chunk, 2*chunk] 滞回区内），不应触发回收抖动。
	rows := []*ent.Budget{
		budgetRow(1, 150*mib, 150*mib, 0, float64(100*mib)/86400),
		budgetRow(2, 32*mib, 32*mib, 0, 0),
	}
	plan := planBudgets(10<<30, rows, nil)
	if plan[1] != 150*mib {
		t.Fatalf("gate 1 shrunk inside hysteresis band: got %d MiB, want 150 MiB", plan[1]>>20)
	}
	// 当速率进一步衰减到 chunk = 60 MiB（持有 150 MiB > 2*60 MiB），应回收至一块（60 MiB）。
	rows[0].Rate = float64(60*mib) / 86400
	plan = planBudgets(10<<30, rows, nil)
	if plan[1] < 59*mib || plan[1] > 61*mib {
		t.Fatalf("gate 1 did not reclaim above 2x chunk: got %d MiB, want ~60 MiB", plan[1]>>20)
	}
}

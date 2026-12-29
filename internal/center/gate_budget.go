package center

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	minChunk     int64 = 32 << 20 // 多 Gate 时每块至少 32 MiB
	chunkHorizon       = 24 * time.Hour
	// reclaimAfter：Gate 超过这么久没有心跳，不再等它确认下调，按它已上报的用量收回多出的额度。
	reclaimAfter = 24 * time.Hour
	// unconfirmable 是写入新额度、还没拿到 Gate 配置版本时的临时版本号：任何回报都不会确认它。
	unconfirmable = math.MaxInt64
)

// userGates 返回该用户当前有有效（非内部）凭据的 Gate。
func (s *Server) userGates(ctx context.Context, uid int) ([]int, error) {
	if err := s.checkFault("userGates.credentialQuery"); err != nil {
		return nil, err
	}
	creds, err := s.Store.Ent.Credential.Query().Where(credential.UserIDEQ(uid), credential.InternalEQ(false)).All(ctx)
	if err != nil || len(creds) == 0 {
		return nil, err
	}
	ids := make([]int, 0, len(creds))
	for _, c := range creds {
		ids = append(ids, c.NodeID)
	}
	nodes, err := s.Store.Ent.Node.Query().Where(node.IDIn(ids...)).All(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var gates []int
	for _, n := range nodes {
		if !seen[n.GateID] {
			seen[n.GateID] = true
			gates = append(gates, n.GateID)
		}
	}
	sort.Ints(gates)
	return gates, nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// planBudgets 是纯计算：给出每台 Gate 的新累计额度。规则：
//   - 只有一台 Gate：剩余额度整份给它（中心断线多久都不影响，也不会超额）。
//   - 多台 Gate：每块按该 Gate 上的使用速度估算约 24 小时用量，最少 32 MiB；
//     剩余不足四分之一块时补满一块，持有超过两倍块时收回到一块（避免速率自然衰减期间每 30 秒反复下发微调）。
//   - Gate 尚未确认的变化按较大的一边占用（下调前的旧值，或已下发的上调）；各 Gate 占用合计不超过剩余额度。
//   - stale 里的 Gate 已超过 reclaimAfter 没有心跳：不再按旧值占用、也不再加额度，只保留它已上报的用量与新值中较小者；
//     它离线期间按旧额度多用的部分，回来上报后照实计入用户用量。
func planBudgets(remaining int64, rows []*ent.Budget, stale map[int]bool) map[int]int64 {
	out := map[int]int64{}
	if len(rows) == 0 {
		return out
	}
	if remaining < 0 {
		remaining = 0
	}
	if len(rows) == 1 {
		out[rows[0].GateID] = rows[0].Used + remaining
		return out
	}
	for _, r := range rows {
		chunk := int64(r.Rate * chunkHorizon.Seconds())
		if chunk < minChunk {
			chunk = minChunk
		}
		if chunk > remaining {
			chunk = remaining
		}
		head := r.Allocated - r.Used
		if head < chunk/4 || head/2 > chunk {
			out[r.GateID] = r.Used + chunk
		} else {
			out[r.GateID] = r.Allocated
		}
		if stale[r.GateID] && out[r.GateID] > r.Allocated {
			out[r.GateID] = maxInt64(r.Allocated, r.Used)
		}
	}
	// held 是 Gate 此刻可能按它放行的额度：已确认的值，或已下发、还没确认的新值（上调也可能已经生效）。
	held := func(r *ent.Budget) int64 { return maxInt64(r.Allocated, r.Confirmed) }
	reserve := func(r *ent.Budget) int64 {
		if stale[r.GateID] {
			return out[r.GateID] - r.Used
		}
		return maxInt64(out[r.GateID], held(r)) - r.Used
	}
	total := int64(0)
	for _, r := range rows {
		total += maxInt64(reserve(r), 0)
	}
	over := total - remaining
	// 先削减「增加」的部分（新值高于 Gate 可能已在执行的值）；仍超出时按 Gate 顺序削减其余新值。
	for pass := 0; pass < 2 && over > 0; pass++ {
		for _, r := range rows {
			if over <= 0 {
				break
			}
			floor := maxInt64(held(r), r.Used)
			if pass == 1 || stale[r.GateID] {
				floor = r.Used
			}
			if out[r.GateID] > floor {
				cut := out[r.GateID] - floor
				if cut > over {
					cut = over
				}
				out[r.GateID] -= cut
				over -= cut
			}
		}
	}
	for _, r := range rows {
		// 已经超出本地限额的用量只记账，不把这段超用改写成新的授权额度。
		if out[r.GateID] <= r.Used && out[r.GateID] > held(r) {
			out[r.GateID] = held(r)
		}
	}
	return out
}

// rebalanceUser 重新计算并保存该用户在各 Gate 上的额度，返回额度有变化、需要下发新配置的 Gate。
// 不限额度的用户不需要额度记录（下发时标记为不限）。
func (s *Server) rebalanceUser(ctx context.Context, uid int) ([]int, error) {
	var changed []int
	err := s.Store.Lock.Do(ctx, "budget:"+itoa(uid), func(ctx context.Context) error {
		u, err := s.Store.Ent.User.Get(ctx, uid)
		if err != nil {
			return err
		}
		gates, err := s.userGates(ctx, uid)
		if err != nil {
			return err
		}
		rows := make([]*ent.Budget, 0, len(gates))
		stale := map[int]bool{}
		if gs, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(gates...)).All(ctx); err == nil {
			for _, g := range gs {
				stale[g.ID] = gateStale(g, time.Now())
			}
		}
		for _, gid := range gates {
			row, err := s.Store.Ent.Budget.Query().Where(budget.UserIDEQ(uid), budget.GateIDEQ(gid)).Only(ctx)
			if ent.IsNotFound(err) {
				row, err = s.Store.Ent.Budget.Create().SetUserID(uid).SetGateID(gid).Save(ctx)
			}
			if err != nil {
				return err
			}
			rows = append(rows, row)
		}
		// 计量事务可能在逐行读取期间提交。总用量最后读取，避免用旧总量
		// 配上新 Gate 用量，把刚消耗的额度再次分配；较新的总量只会保守少发。
		u, err = s.Store.Ent.User.Get(ctx, uid)
		if err != nil {
			return err
		}
		if u.Unlimited {
			for _, gid := range gates {
				execution, err := s.loadExecution(ctx, gid)
				if err != nil {
					return err
				}
				if !execution.Budgets[userKey(uid)].Unlimited {
					if err := s.publishExecution(ctx, gid); err != nil {
						return err
					}
					changed = append(changed, gid)
				}
			}
			return nil
		}
		for gid, alloc := range planBudgets(u.Quota-u.Used, rows, stale) {
			for _, r := range rows {
				if r.GateID != gid {
					continue
				}
				if r.Allocated == alloc {
					execution, e := s.loadExecution(ctx, gid)
					if e != nil {
						return e
					}
					if execution.Budgets[userKey(uid)].Unlimited {
						if e = s.publishExecution(ctx, gid); e != nil {
							return e
						}
						changed = append(changed, gid)
					}
					continue
				}
				// 纯记账不推进配置版本。版本先标成不可确认，Gate 确认执行状态后再写回。
				if r, err = r.Update().SetConfirmed(maxInt64(r.Allocated, r.Confirmed)).SetAllocated(alloc).SetRevision(unconfirmable).Save(ctx); err != nil {
					return err
				}
				if err = s.publishExecution(ctx, gid); err != nil {
					return err
				}
				changed = append(changed, gid)
			}
		}
		return nil
	})
	return changed, err
}

// gateStale：配对后有过心跳、但已超过 reclaimAfter 没有心跳的 Gate。
func gateStale(g *ent.Gate, now time.Time) bool {
	return g.LastSeenAt != nil && now.Sub(*g.LastSeenAt) > reclaimAfter
}

// ReclaimStaleBudgets 每 10 分钟检查一次：长期离线的 Gate 上持有额度、且同时在其他 Gate 上有节点的用户，
// 重新分配额度（收回离线 Gate 多出的部分给其他 Gate）。结果不变时不会重复下发配置。
func (s *Server) ReclaimStaleBudgets(ctx context.Context, now time.Time) error {
	if ok, err := s.Store.KV.SetNX(ctx, "budget-reclaim", "1", 10*time.Minute); err != nil || !ok {
		return err
	}
	gs, err := s.Store.Ent.Gate.Query().All(ctx)
	if err != nil || len(gs) == 0 {
		return err
	}
	ids := make([]int, 0, len(gs))
	for _, g := range gs {
		if !gateStale(g, now) {
			continue
		}
		ids = append(ids, g.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.Store.Ent.Budget.Query().Where(budget.GateIDIn(ids...), budget.ConfirmedGT(0)).All(ctx)
	if err != nil {
		return err
	}
	seen := map[int]bool{}
	for _, r := range rows {
		if seen[r.UserID] || r.Confirmed <= r.Used {
			continue
		}
		seen[r.UserID] = true
		// 回收只改额度分配。rebalanceUser 已发布执行状态；不推进配置版本，避免无意义地重写内核配置。
		if _, err = s.rebalanceUser(ctx, r.UserID); err != nil {
			return err
		}
	}
	return nil
}

// Rebalance 重新分配某用户的额度。凭据变化由 SyncUser 推进配置版本；
// 这里只发布执行状态，不改变内核配置。
func (s *Server) Rebalance(ctx context.Context, uid int) error {
	_, err := s.rebalanceUser(ctx, uid)
	return err
}

func executionKey(gid int) string { return "gate-exec:" + itoa(gid) }

func (s *Server) publishExecution(ctx context.Context, gid int) error {
	return s.Store.Lock.Do(ctx, "gate-execution:"+itoa(gid), func(ctx context.Context) error {
		return s.publishExecutionLocked(ctx, gid)
	})
}

func (s *Server) publishExecutionLocked(ctx context.Context, gid int) error {
	raw, _, err := s.Store.KV.Get(ctx, executionKey(gid))
	seq := int64(1)
	if err != nil {
		return err
	}
	if raw != "" {
		var prev contracts.GateExecution
		if err = json.Unmarshal([]byte(raw), &prev); err != nil {
			return fmt.Errorf("解析 VPS 执行快照失败: %w", err)
		}
		seq = prev.Seq + 1
	}
	rows, err := s.Store.Ent.Budget.Query().Where(budget.GateIDEQ(gid)).All(ctx)
	if err != nil {
		return err
	}
	exec := contracts.GateExecution{Seq: seq, Budgets: map[string]contracts.GateBudget{}}
	userIDs := make([]int, 0, len(rows))
	for _, row := range rows {
		userIDs = append(userIDs, row.UserID)
	}
	users, err := s.Store.Ent.User.Query().Where(user.IDIn(userIDs...)).All(ctx)
	if err != nil {
		return err
	}
	byID := map[int]*ent.User{}
	for _, u := range users {
		byID[u.ID] = u
	}
	for _, row := range rows {
		u, ok := byID[row.UserID]
		if !ok {
			return fmt.Errorf("budget user %d missing", row.UserID)
		}
		item := contracts.GateBudget{Allocated: row.Allocated, Used: row.Used}
		if u.Unlimited {
			item.Unlimited = true
		}
		exec.Budgets[userKey(u.ID)] = item
	}
	force, err := s.forceDisconnect(ctx)
	if err != nil {
		return err
	}
	exec.ForceDisconnect = &force
	body, err := json.Marshal(exec)
	if err != nil {
		return err
	}
	if err = s.Store.KV.Set(ctx, executionKey(gid), string(body), 0); err != nil {
		return err
	}
	s.waiters.notify(gid)
	_ = s.Store.Notifications.Publish(ctx, "gate:"+itoa(gid))
	return nil
}

func (s *Server) loadExecution(ctx context.Context, gid int) (contracts.GateExecution, error) {
	raw, ok, err := s.Store.KV.Get(ctx, executionKey(gid))
	if err != nil || !ok || raw == "" {
		return contracts.GateExecution{}, err
	}
	var exec contracts.GateExecution
	if err = json.Unmarshal([]byte(raw), &exec); err != nil {
		return contracts.GateExecution{}, err
	}
	return exec, nil
}

func (s *Server) confirmExecution(ctx context.Context, gid int, seq int64) error {
	if seq <= 0 {
		return nil
	}
	execution, err := s.loadExecution(ctx, gid)
	if err != nil || seq != execution.Seq {
		return err
	}
	rows, err := s.Store.Ent.Budget.Query().Where(budget.GateIDEQ(gid), budget.RevisionEQ(unconfirmable)).All(ctx)
	if err != nil {
		return err
	}
	g, err := s.Store.Ent.Gate.Get(ctx, gid)
	if err != nil {
		return err
	}
	var freed []int
	for _, row := range rows {
		err = s.Store.Lock.Do(ctx, "budget:"+itoa(row.UserID), func(ctx context.Context) error {
			current, err := s.loadExecution(ctx, gid)
			if err != nil || current.Seq != seq {
				return err
			}
			r, err := s.Store.Ent.Budget.Get(ctx, row.ID)
			if err != nil {
				return err
			}
			item, ok := current.Budgets[userKey(r.UserID)]
			if !ok || item.Allocated != r.Allocated || r.Revision != unconfirmable {
				return nil
			}
			if err = r.Update().SetConfirmed(r.Allocated).SetRevision(g.ConfigRevision).Exec(ctx); err != nil {
				return err
			}
			if r.Confirmed > r.Allocated {
				freed = append(freed, r.UserID)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, uid := range freed {
		if _, err = s.rebalanceUser(ctx, uid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) getForceDisconnect(c *gin.Context) {
	on, err := s.forceDisconnect(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, gin.H{"enabled": on})
}

func (s *Server) putForceDisconnect(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if !bind(c, &req) || req.Enabled == nil {
		failure(c, 400, "invalid_force_disconnect")
		return
	}
	value := "true"
	if !*req.Enabled {
		value = "false"
	}
	if err := s.Store.KV.Set(c.Request.Context(), "force-disconnect", value, 0); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "settings.force_disconnect", "system", value)
	c.JSON(200, gin.H{"enabled": *req.Enabled})
}

func (s *Server) forceDisconnect(ctx context.Context) (bool, error) {
	raw, ok, err := s.Store.KV.Get(ctx, "force-disconnect")
	if err != nil || !ok || raw == "" {
		return true, err
	}
	return raw != "false", nil
}

// confirmBudgets 在 Gate 回报已应用 revision 后，把该 Gate 上版本不晚于它的额度标记为已确认。
// 下调被确认后释放的额度可分给其他 Gate，因此返回需要重新平衡的用户。
func (s *Server) confirmBudgets(ctx context.Context, gid int, applied int64) ([]int, error) {
	rows, err := s.Store.Ent.Budget.Query().Where(budget.GateIDEQ(gid), budget.RevisionLTE(applied)).All(ctx)
	if err != nil {
		return nil, err
	}
	var users []int
	for _, r := range rows {
		if r.Confirmed == r.Allocated {
			continue
		}
		freed := r.Confirmed > r.Allocated
		if _, err = r.Update().SetConfirmed(r.Allocated).Save(ctx); err != nil {
			return nil, err
		}
		if freed {
			users = append(users, r.UserID)
		}
	}
	return users, nil
}

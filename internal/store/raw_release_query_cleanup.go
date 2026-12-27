package store

import (
	"context"

	"github.com/shusfun/weir/packages/contracts"
)

// 迁移：release-query-cleanup（schemaVersion 2026122701）
//
// 变更类型：
//   - 历史大对象行清理（数据清理）+ 6 张高频表的复合索引补齐（由 Ent Atlas 负责 DDL）。
//
// 权威来源：
//   - `worker_tasks`、`worker_attempts`、`worker_activity` 为任务生命周期权威表；
//     终态 `release.query` 的 `result` 为宿主加密密文，store 无法解密裁剪，且仅服务于当次一次性等待者。
//
// 查询方式：
//   - 本迁移按 `kind = 'release.query'` 与终态 `status IN ('succeeded','failed','expired','unknown','cancelled')`
//     分批（每批 ≤ 1000 行）查出 `id`，再按 `task_id IN (...)` 删除依附的 `worker_activity`、`worker_attempts` 与任务主行。
//   - 高频业务查询对应的复合索引统一声明在 `internal/store/ent/schema/*.go`，由 Ent Atlas 管理。
//
// 保留期限：
//   - 终态 `release.query` 历史行不再保留；进行中（pending/queued/leased/running/cancelling）与其他任务类型（如 `core.install`）不受影响。
//
// 旧数据：
//   - 仅删除已处于终态的 `release.query` 及其依附尝试/活动记录，不修改其他任务或写入占位值。
//   - PostgreSQL 上删除后无需手动 `VACUUM FULL`，TOAST 与死元组空间由 autovacuum 异步回收（升级文档需另行注明）。
//
// 关联决策：
//   - 线上实测终态 `release.query` 结果占 1,288 MB，且 1C/1G SQLite 单机部署要求存储有界；本清理在启动迁移阶段幂等执行，重复运行无副作用。

const releaseQueryCleanupBatchSize = 1000

var releaseQueryTerminalStatuses = []string{"succeeded", "failed", "expired", "unknown", "cancelled"}

// migrateCleanupReleaseQueryTasks 分批删除终态 release.query 任务及其 worker_activity / worker_attempts 依附行。
// Ent 不跨无外键关联的三张表做有界批删，且本逻辑需在迁移阶段直接运行于 SQLite/PG，故放在 raw_* 文件中。
func (s *Store) migrateCleanupReleaseQueryTasks(ctx context.Context) error {
	hasTasks, err := tableExists(ctx, s.DB, s.Driver, "worker_tasks")
	if err != nil || !hasTasks {
		return err
	}
	hasAttempts, err := tableExists(ctx, s.DB, s.Driver, "worker_attempts")
	if err != nil {
		return err
	}
	hasActivity, err := tableExists(ctx, s.DB, s.Driver, "worker_activity")
	if err != nil {
		return err
	}

	statusPH := sqlPlaceholders(s.Driver, 2, len(releaseQueryTerminalStatuses))
	limitPH := sqlPlaceholder(s.Driver, 2+len(releaseQueryTerminalStatuses))
	selectSQL := `SELECT id FROM worker_tasks WHERE kind = ` + sqlPlaceholder(s.Driver, 1) +
		` AND status IN (` + statusPH + `) ORDER BY id LIMIT ` + limitPH

	selectArgs := make([]any, 0, 2+len(releaseQueryTerminalStatuses))
	selectArgs = append(selectArgs, contracts.TaskReleaseQuery)
	for _, st := range releaseQueryTerminalStatuses {
		selectArgs = append(selectArgs, st)
	}
	selectArgs = append(selectArgs, releaseQueryCleanupBatchSize)

	for {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, selectSQL, selectArgs...)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if scanErr := rows.Scan(&id); scanErr != nil {
				rows.Close()
				_ = tx.Rollback()
				return scanErr
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			_ = tx.Rollback()
			return err
		}
		rows.Close()

		if len(ids) == 0 {
			_ = tx.Rollback()
			return nil
		}

		inPH := sqlPlaceholders(s.Driver, 1, len(ids))
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}

		var stmts []string
		if hasActivity {
			stmts = append(stmts, `DELETE FROM worker_activity WHERE task_id IN (`+inPH+`)`)
		}
		if hasAttempts {
			stmts = append(stmts, `DELETE FROM worker_attempts WHERE task_id IN (`+inPH+`)`)
		}
		stmts = append(stmts, `DELETE FROM worker_tasks WHERE id IN (`+inPH+`)`)

		for _, stmt := range stmts {
			if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
				_ = tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if len(ids) < releaseQueryCleanupBatchSize {
			return nil
		}
	}
}

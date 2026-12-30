package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/taskqueue"
)

func (s *Server) workerMaintenance(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	// 各类保留期清理每 10 分钟执行一次；启动后延迟约 3 分钟，与冷启动及 maintenance 全量对账错峰。
	lastPrune := time.Now().Add(-7 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			st, ready := s.storeSnapshot()
			if !ready || st == nil {
				continue
			}
			runCtx := s.hotspotContext(ctx)
			candidates, projected := 0, 0
			steps := maintenanceSteps{report: &s.tasks}
			finish := s.maintenanceStage(runCtx, "worker.maintenance", &steps,
				"projection_candidates", stageValue(func() slog.Value { return slog.IntValue(candidates) }),
				"projected", stageValue(func() slog.Value { return slog.IntValue(projected) }))
			note := steps.note
			if time.Since(lastPrune) >= 10*time.Minute {
				doc, policyErr := s.retentionPolicy(runCtx)
				note("retention-policy", policyErr)
				if policyErr == nil {
					note("worker-retention", st.Tasks.PruneObservations(runCtx, time.Now(), time.Duration(doc.Policy.TaskDays)*24*time.Hour, doc.Policy.MaxRecords))
					note("observation-analysis-retention", s.pruneObservationAnalyses(runCtx, time.Now(), time.Duration(doc.Policy.ObservationDays)*24*time.Hour, doc.Policy.MaxRecords))
					note("audit-retention", s.pruneAudit(runCtx, time.Now(), doc.Policy))
				}
				note("subscription-cache-retention", st.PruneSubscriptionCacheReservations(runCtx, s.Config.Store.Maintenance.Effective().RecordBatch))
				note("asset-relay-retention", s.pruneRelaySessions(runCtx, time.Now()))
				cacheCtx, cancelCache := context.WithTimeout(runCtx, 5*time.Second)
				err := st.Lock.Do(cacheCtx, kernelArchiveCacheLock, func(ctx context.Context) error {
					return s.pruneKernelArchives(ctx, 0, "", time.Now())
				})
				cancelCache()
				note("kernel-archive-retention", err)
				note("observation-text-retention", s.pruneTextObservations(runCtx, time.Now()))
				note("ai-usage-retention", s.pruneAIUsageDays(runCtx, time.Now()))
				note("object-health-retention", s.pruneObjectHealthHourly(runCtx, time.Now()))
				lastPrune = time.Now()
			}
			note("worker-communication", s.flushCommunication(runCtx, time.Now(), false))
			_, expireErr := st.Ent.GateAction.Update().Where(gateaction.StatusEQ(gateaction.StatusPending), gateaction.ExpiresAtLT(time.Now())).SetStatus(gateaction.StatusExpired).Save(runCtx)
			note("legacy-action-expiry", expireErr)
			note("legacy-running-orphan-reconcile", s.reconcileOrphanRunningActions(runCtx, time.Now()))
			changed, err := st.Tasks.SweepTransitions(runCtx, time.Now())
			note("worker-leases", err)
			if len(changed) > 0 {
				_ = st.Notifications.Publish(runCtx, "workers")
				for _, id := range changed {
					_ = st.Notifications.Publish(runCtx, "task:"+id)
				}
			}
			ids, projectionErr := st.Tasks.PendingProjections(runCtx, time.Now())
			candidates = len(ids)
			for _, id := range ids {
				if applyErr := s.projectLegacyTask(runCtx, id); applyErr != nil {
					projectionErr = errors.Join(projectionErr, applyErr)
				} else {
					projected++
				}
			}
			note("worker-projection", projectionErr)
			if ctx.Err() == nil {
				var workerErr error
				if steps.err != nil {
					workerErr = fmt.Errorf("%s: %w", strings.Join(steps.failed, ", "), steps.err)
				}
				s.tasks.note("worker.maintenance", workerErr)
			}
			finish()
		}
	}
}

// reconcileOrphanRunningActions 核对已超期但仍为 running 的 GateAction 与 WorkerTask，防止无主孤儿持续阻塞出口换绑。
func (s *Server) reconcileOrphanRunningActions(ctx context.Context, now time.Time) error {
	rows, err := s.Store.Ent.GateAction.Query().
		Where(gateaction.StatusEQ(gateaction.StatusRunning), gateaction.ExpiresAtLT(now)).
		All(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	var outErr error
	for _, a := range rows {
		rec, lErr := s.Store.Tasks.Legacy(ctx, a.ID)
		if errors.Is(lErr, taskqueue.ErrNotFound) {
			if uErr := s.Store.Ent.GateAction.UpdateOneID(a.ID).SetStatus(gateaction.StatusExpired).SetError("orphan_task_missing").Exec(ctx); uErr != nil {
				outErr = errors.Join(outErr, uErr)
			}
			continue
		}
		if lErr != nil {
			outErr = errors.Join(outErr, lErr)
			continue
		}
		switch rec.Status {
		case "succeeded", "failed", "expired", "unknown", "cancelled":
			if pErr := s.projectLegacyTask(ctx, rec.Task.ID); pErr != nil {
				outErr = errors.Join(outErr, pErr)
			}
			fresh, gErr := s.Store.Ent.GateAction.Get(ctx, a.ID)
			if gErr != nil {
				if !ent.IsNotFound(gErr) {
					outErr = errors.Join(outErr, gErr)
				}
				continue
			}
			if fresh.Status == gateaction.StatusRunning {
				if uErr := s.Store.Ent.GateAction.UpdateOneID(a.ID).SetStatus(gateaction.StatusExpired).SetError("orphan_terminal_task").Exec(ctx); uErr != nil {
					outErr = errors.Join(outErr, uErr)
				}
			}
		}
	}
	return outErr
}

package center

import (
	"context"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/nodeprobehistory"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/ratedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
	"time"
)

func (s *Server) pruneHistoryRollups(ctx context.Context, now time.Time, policy contracts.RetentionPolicy) error {
	batch := s.Config.Store.Maintenance.Effective().RecordBatch
	cutoffHour := now.AddDate(0, 0, -policy.HourlyDays)
	cutoffDay := now.UTC().AddDate(0, 0, -policy.DailyDays).Format("2006-01-02")
	gh, err := s.Store.Ent.GateHourlyRollup.Query().Where(gatehourlyrollup.BucketAtLT(cutoffHour)).Order(ent.Asc(gatehourlyrollup.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(gh) > 0 {
		if _, err = s.Store.Ent.GateHourlyRollup.Delete().Where(gatehourlyrollup.IDIn(gh...), gatehourlyrollup.BucketAtLT(cutoffHour)).Exec(ctx); err != nil {
			return err
		}
	}
	rh, err := s.Store.Ent.RateHourlyRollup.Query().Where(ratehourlyrollup.BucketAtLT(cutoffHour)).Order(ent.Asc(ratehourlyrollup.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(rh) > 0 {
		if _, err = s.Store.Ent.RateHourlyRollup.Delete().Where(ratehourlyrollup.IDIn(rh...), ratehourlyrollup.BucketAtLT(cutoffHour)).Exec(ctx); err != nil {
			return err
		}
	}
	gd, err := s.Store.Ent.GateDailyRollup.Query().Where(gatedailyrollup.DayLT(cutoffDay)).Order(ent.Asc(gatedailyrollup.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(gd) > 0 {
		if _, err = s.Store.Ent.GateDailyRollup.Delete().Where(gatedailyrollup.IDIn(gd...), gatedailyrollup.DayLT(cutoffDay)).Exec(ctx); err != nil {
			return err
		}
	}
	rd, err := s.Store.Ent.RateDailyRollup.Query().Where(ratedailyrollup.DayLT(cutoffDay)).Order(ent.Asc(ratedailyrollup.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(rd) > 0 {
		if _, err = s.Store.Ent.RateDailyRollup.Delete().Where(ratedailyrollup.IDIn(rd...), ratedailyrollup.DayLT(cutoffDay)).Exec(ctx); err != nil {
			return err
		}
	}
	eventCutoff := now.UTC().AddDate(0, 0, -policy.DailyDays)
	events, err := s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.AtLT(eventCutoff)).Order(ent.Asc(gateeventrecord.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(events) > 0 {
		if _, err = s.Store.Ent.GateEventRecord.Delete().Where(gateeventrecord.IDIn(events...), gateeventrecord.AtLT(eventCutoff)).Exec(ctx); err != nil {
			return err
		}
	}
	probes, err := s.Store.Ent.NodeProbeHistory.Query().Where(nodeprobehistory.AtLT(eventCutoff)).Order(ent.Asc(nodeprobehistory.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(probes) > 0 {
		if _, err = s.Store.Ent.NodeProbeHistory.Delete().Where(nodeprobehistory.IDIn(probes...), nodeprobehistory.AtLT(eventCutoff)).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Maintenance deliberately leaves excess work for the next tick so a backlog
// cannot monopolize SQLite's single writer or hold a large PostgreSQL transaction.
func (s *Server) pruneResources(ctx context.Context, predicates ...predicate.Resource) error {
	ids, err := s.Store.Ent.Resource.Query().Where(predicates...).Order(ent.Asc(resource.FieldID)).Limit(s.Config.Store.Maintenance.Effective().RecordBatch).IDs(ctx)
	if err != nil || len(ids) == 0 {
		return err
	}
	_, err = s.Store.Ent.Resource.Delete().Where(resource.IDIn(ids...), resource.And(predicates...)).Exec(ctx)
	return err
}

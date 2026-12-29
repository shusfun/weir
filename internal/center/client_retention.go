package center

import (
	"context"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientdevice"
	"github.com/shusfun/weir/internal/store/ent/clientlinestat"
	"github.com/shusfun/weir/packages/contracts"
)

// pruneOrphanClientDevices removes at most one batch of devices whose link no longer exists;
// list, detail, and quality views rely on this periodic cleanup instead of filtering inline.
func (s *Server) pruneOrphanClientDevices(ctx context.Context, batch int) error {
	if batch <= 0 {
		return nil
	}
	existingLinkIDs, err := s.Store.Ent.Link.Query().IDs(ctx)
	if err != nil {
		return err
	}
	oq := s.Store.Ent.ClientDevice.Query()
	dq := s.Store.Ent.ClientDevice.Delete()
	if len(existingLinkIDs) > 0 {
		oq.Where(clientdevice.LinkIDNotIn(existingLinkIDs...))
		dq.Where(clientdevice.LinkIDNotIn(existingLinkIDs...))
	}
	orphans, err := oq.Order(ent.Asc(clientdevice.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(orphans) > 0 {
		if _, err = dq.Where(clientdevice.IDIn(orphans...)).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// pruneClientLineStats removes at most one batch of expired rows (older than HourlyDays)
// and at most one batch of orphan rows belonging to deleted devices.
func (s *Server) pruneClientLineStats(ctx context.Context, now time.Time, policy contracts.RetentionPolicy) error {
	batch := s.Config.Store.Maintenance.Effective().RecordBatch
	if err := s.pruneOrphanClientDevices(ctx, batch); err != nil {
		return err
	}
	cutoff := now.UTC().AddDate(0, 0, -policy.HourlyDays)

	expired, err := s.Store.Ent.ClientLineStat.Query().
		Where(clientlinestat.BucketAtLT(cutoff)).
		Order(ent.Asc(clientlinestat.FieldID)).
		Limit(batch).
		IDs(ctx)
	if err != nil {
		return err
	}
	if len(expired) > 0 {
		if _, err = s.Store.Ent.ClientLineStat.Delete().
			Where(clientlinestat.IDIn(expired...), clientlinestat.BucketAtLT(cutoff)).
			Exec(ctx); err != nil {
			return err
		}
	}

	existingIDs, err := s.Store.Ent.ClientDevice.Query().IDs(ctx)
	if err != nil {
		return err
	}
	oq := s.Store.Ent.ClientLineStat.Query()
	dq := s.Store.Ent.ClientLineStat.Delete()
	if len(existingIDs) > 0 {
		oq.Where(clientlinestat.DeviceIDNotIn(existingIDs...))
		dq.Where(clientlinestat.DeviceIDNotIn(existingIDs...))
	}
	orphans, err := oq.Order(ent.Asc(clientlinestat.FieldID)).Limit(batch).IDs(ctx)
	if err != nil {
		return err
	}
	if len(orphans) > 0 {
		if _, err = dq.Where(clientlinestat.IDIn(orphans...)).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

package center

// 本文件是订阅快照服务主体：采集快照、读取与恢复覆盖、取消覆盖以及按用户与孤儿裁剪。

import (
	"context"
	"errors"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/subsnapshot"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	subSnapshotKeep           = 5
	subSnapshotCacheMaxUsers  = 10000
	subSnapshotOrphanBatchMax = 500
)

var (
	errSubSnapshotNotFound  = errors.New("subscription snapshot not found")
	errSubSnapshotForbidden = errors.New("subscription snapshot forbidden")
	errSubSnapshotInvalid   = errors.New("subscription snapshot invalid")
)

func (s *Server) latestOverrideRow(ctx context.Context, uid int) (*ent.SubSnapshot, error) {
	row, err := s.Store.Ent.SubSnapshot.Query().
		Where(subsnapshot.UserIDEQ(uid), subsnapshot.OverrideAtNotNil()).
		Order(ent.Desc(subsnapshot.FieldOverrideAt), ent.Desc(subsnapshot.FieldID)).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Server) activeSubOverride(ctx context.Context, uid int) (*ent.SubSnapshot, error) {
	if s.Store == nil || uid <= 0 {
		return nil, nil
	}
	const maxAttempts = 4
	for attempt := 0; attempt < maxAttempts; attempt++ {
		snap, loaded, gen, err := s.subSnapshots.getOverrideWithGen(s.Store, uid)
		if err != nil {
			return nil, err
		}
		if loaded {
			return snap, nil
		}
		row, err := s.latestOverrideRow(ctx, uid)
		if err != nil {
			return nil, err
		}
		if h := s.hooks.subOverrideBeforeBackfill; h != nil {
			h(uid)
		}
		applied, err := s.subSnapshots.setOverrideIfGen(s.Store, uid, gen, row)
		if err != nil {
			return nil, err
		}
		if !applied {
			continue
		}
		return cloneSubSnapshot(row)
	}
	if snap, loaded, _, err := s.subSnapshots.getOverrideWithGen(s.Store, uid); err != nil {
		return nil, err
	} else if loaded {
		return snap, nil
	}
	return nil, errors.New("subscription override cache contended")
}

func (s *Server) captureSubSnapshot(ctx context.Context, u *ent.User, p planned) error {
	if s.Store == nil || u == nil || u.ID <= 0 || p.overrideActive {
		return nil
	}
	if snap, loaded, _, err := s.subSnapshots.getOverrideWithGen(s.Store, u.ID); err != nil {
		finish := operationStage(ctx, "subscription.snapshot.capture", "user_id", u.ID)
		finish(err)
		return err
	} else if loaded && snap != nil {
		return nil
	}
	var pol contracts.ProxyPolicy
	if p.rawPolicy != nil {
		pol = *p.rawPolicy
	} else {
		var pErr error
		pol, pErr = loadPolicy(u)
		if pErr != nil {
			finish := operationStage(ctx, "subscription.snapshot.capture", "user_id", u.ID)
			finish(pErr)
			return pErr
		}
	}
	_, inputs, digest, err := canonicalSnapshotInputs(pol)
	if err != nil {
		finish := operationStage(ctx, "subscription.snapshot.capture", "user_id", u.ID)
		finish(err)
		return err
	}
	if lastDigest, loaded := s.subSnapshots.getDigest(s.Store, u.ID); loaded && lastDigest == digest {
		return nil
	}
	var wrote bool
	var runErr error
	runErr = s.Store.Lock.Do(ctx, "sub-snapshot:"+itoa(u.ID), func(ctx context.Context) error {
		snap, loaded, _, err := s.subSnapshots.getOverrideWithGen(s.Store, u.ID)
		if err != nil {
			return err
		}
		if loaded && snap != nil {
			return nil
		}
		if !loaded {
			ov, err := s.latestOverrideRow(ctx, u.ID)
			if err != nil {
				return err
			}
			if ov == nil {
				if err := s.subSnapshots.setOverride(s.Store, u.ID, nil); err != nil {
					return err
				}
			} else {
				if err := s.subSnapshots.setOverride(s.Store, u.ID, ov); err != nil {
					return err
				}
				return nil
			}
		}
		lastDigest, loaded := s.subSnapshots.getDigest(s.Store, u.ID)
		if loaded && lastDigest == digest {
			return nil
		}
		if !loaded {
			latest, err := s.Store.Ent.SubSnapshot.Query().
				Where(subsnapshot.UserIDEQ(u.ID)).
				Order(ent.Desc(subsnapshot.FieldCreatedAt), ent.Desc(subsnapshot.FieldID)).
				First(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			if err == nil {
				s.subSnapshots.setDigest(s.Store, u.ID, latest.Digest)
				if latest.Digest == digest {
					return nil
				}
			}
		}
		if _, err := s.Store.Ent.SubSnapshot.Create().
			SetUserID(u.ID).
			SetDigest(digest).
			SetInputs(inputs).
			SetCreatedAt(time.Now().UTC()).
			SetTraceID(taskTrace(ctx)).
			Save(ctx); err != nil {
			return err
		}
		wrote = true
		if err := s.pruneUserSubSnapshots(ctx, u.ID); err != nil {
			return err
		}
		s.subSnapshots.setDigest(s.Store, u.ID, digest)
		return nil
	})
	if wrote || runErr != nil {
		finish := operationStage(ctx, "subscription.snapshot.capture", "user_id", u.ID, "digest", digest[:min(12, len(digest))])
		finish(runErr)
	}
	return runErr
}

// pruneUserSubSnapshots 仅保留每个用户最新的 5 份非覆盖快照；处于覆盖生效的那份不参与裁剪。
func (s *Server) pruneUserSubSnapshots(ctx context.Context, uid int) error {
	rows, err := s.Store.Ent.SubSnapshot.Query().
		Where(subsnapshot.UserIDEQ(uid), subsnapshot.OverrideAtIsNil()).
		Order(ent.Desc(subsnapshot.FieldCreatedAt), ent.Desc(subsnapshot.FieldID)).
		All(ctx)
	if err != nil || len(rows) <= subSnapshotKeep {
		return err
	}
	dropIDs := make([]int, 0, len(rows)-subSnapshotKeep)
	for _, row := range rows[subSnapshotKeep:] {
		dropIDs = append(dropIDs, row.ID)
	}
	_, err = s.Store.Ent.SubSnapshot.Delete().Where(subsnapshot.IDIn(dropIDs...)).Exec(ctx)
	return err
}

func (s *Server) restoreSubSnapshot(ctx context.Context, actorID, uid, snapshotID int) error {
	finish := operationStage(ctx, "subscription.snapshot.restore", "user_id", uid, "snapshot_id", snapshotID, "actor_id", actorID)
	if s.Store == nil || uid <= 0 || snapshotID <= 0 {
		err := errSubSnapshotNotFound
		finish(err)
		return err
	}
	err := s.Store.Lock.Do(ctx, "sub-snapshot:"+itoa(uid), func(ctx context.Context) error {
		snap, err := s.Store.Ent.SubSnapshot.Get(ctx, snapshotID)
		if ent.IsNotFound(err) {
			return errSubSnapshotNotFound
		}
		if err != nil {
			return err
		}
		if snap.UserID != uid {
			return errSubSnapshotForbidden
		}
		if _, err := decodeSubSnapshotPolicy(snap); err != nil {
			return err
		}
		if err := s.Store.Ent.SubSnapshot.Update().
			Where(subsnapshot.UserIDEQ(uid), subsnapshot.OverrideAtNotNil()).
			ClearOverrideAt().
			ClearOverrideBy().
			Exec(ctx); err != nil {
			return err
		}
		now := time.Now().UTC()
		updated, err := s.Store.Ent.SubSnapshot.UpdateOneID(snapshotID).
			SetOverrideAt(now).
			SetOverrideBy(actorID).
			Save(ctx)
		if err != nil {
			return err
		}
		if err := s.subSnapshots.setOverride(s.Store, uid, updated); err != nil {
			return err
		}
		return s.Store.InvalidateSubscriptionCache(ctx)
	})
	finish(err)
	return err
}

func (s *Server) clearSubOverride(ctx context.Context, uid int, reason string) error {
	if s.Store == nil || uid <= 0 {
		return nil
	}
	if snap, loaded, _, err := s.subSnapshots.getOverrideWithGen(s.Store, uid); err != nil {
		finish := operationStage(ctx, "subscription.snapshot.cancel", "user_id", uid, "reason", reason)
		finish(err)
		return err
	} else if loaded && snap == nil {
		return nil
	}
	var cleared bool
	runErr := s.Store.Lock.Do(ctx, "sub-snapshot:"+itoa(uid), func(ctx context.Context) error {
		if snap, loaded, _, err := s.subSnapshots.getOverrideWithGen(s.Store, uid); err != nil {
			return err
		} else if loaded && snap == nil {
			return nil
		}
		exists, err := s.Store.Ent.SubSnapshot.Query().
			Where(subsnapshot.UserIDEQ(uid), subsnapshot.OverrideAtNotNil()).
			Exist(ctx)
		if err != nil {
			return err
		}
		if !exists {
			return s.subSnapshots.setOverride(s.Store, uid, nil)
		}
		if err := s.Store.Ent.SubSnapshot.Update().
			Where(subsnapshot.UserIDEQ(uid), subsnapshot.OverrideAtNotNil()).
			ClearOverrideAt().
			ClearOverrideBy().
			Exec(ctx); err != nil {
			return err
		}
		cleared = true
		if err := s.subSnapshots.setOverride(s.Store, uid, nil); err != nil {
			return err
		}
		return s.Store.InvalidateSubscriptionCache(ctx)
	})
	if cleared || runErr != nil {
		finish := operationStage(ctx, "subscription.snapshot.cancel", "user_id", uid, "reason", reason)
		finish(runErr)
	}
	return runErr
}

// pruneOrphanSubSnapshots 回收所属用户已删除的快照行，并清理对应内存缓存。
func (s *Server) pruneOrphanSubSnapshots(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	var uids []int
	err := s.Store.Ent.SubSnapshot.Query().
		Unique(true).
		Select(subsnapshot.FieldUserID).
		Scan(ctx, &uids)
	if err != nil || len(uids) == 0 {
		return err
	}
	existing := make(map[int]bool, len(uids))
	for start := 0; start < len(uids); start += subSnapshotOrphanBatchMax {
		end := min(start+subSnapshotOrphanBatchMax, len(uids))
		alive, qerr := s.Store.Ent.User.Query().
			Where(user.IDIn(uids[start:end]...)).
			IDs(ctx)
		if qerr != nil {
			return qerr
		}
		for _, id := range alive {
			existing[id] = true
		}
	}
	orphans := make([]int, 0)
	for _, uid := range uids {
		if !existing[uid] {
			orphans = append(orphans, uid)
		}
	}
	if len(orphans) == 0 {
		return nil
	}
	for start := 0; start < len(orphans); start += subSnapshotOrphanBatchMax {
		end := min(start+subSnapshotOrphanBatchMax, len(orphans))
		if _, err := s.Store.Ent.SubSnapshot.Delete().
			Where(subsnapshot.UserIDIn(orphans[start:end]...)).
			Exec(ctx); err != nil {
			return err
		}
	}
	s.subSnapshots.evictUsers(s.Store, orphans)
	return nil
}

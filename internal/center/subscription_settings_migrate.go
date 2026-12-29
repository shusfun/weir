package center

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

var (
	errNotifySettingConflict       = errors.New("notify setting changed concurrently during migration")
	errSubscriptionSettingConflict = errors.New("subscription setting changed concurrently during migration")
)

func (s *Server) migrateSourceRefreshHours(ctx context.Context, subRow *ent.Setting, out *SubscriptionSettings) error {
	// 先无事务只读判断是否需要迁移，常态读（notify 无 source_refresh_hours）不开写事务。
	probe, e := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(notifyKey)).Only(ctx)
	if ent.IsNotFound(e) {
		return nil
	}
	if e != nil {
		return e
	}
	raw, ok := probe.Value["source_refresh_hours"]
	if !ok {
		return nil
	}
	if isPreview(ctx) {
		if n, valid := sourceRefreshValue(raw); valid {
			out.SourceRefresh = int(n)
		}
		return nil
	}

	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, e := tx.Setting.Query().Where(setting.KeyEQ(notifyKey)).Only(ctx)
	if ent.IsNotFound(e) {
		return nil
	}
	if e != nil {
		return e
	}
	raw, ok = old.Value["source_refresh_hours"]
	if !ok {
		// 已被并发迁移完成；回读最新订阅设置以保持返回值一致。
		if cur, curErr := tx.Setting.Query().Where(setting.KeyEQ(subscriptionSettingKey)).Only(ctx); curErr == nil {
			if bb, mErr := json.Marshal(cur.Value); mErr == nil {
				if uErr := json.Unmarshal(bb, out); uErr != nil {
					return uErr
				}
			} else {
				return mErr
			}
		} else if !ent.IsNotFound(curErr) {
			return curErr
		}
		return nil
	}
	if n, valid := sourceRefreshValue(raw); valid {
		out.SourceRefresh = int(n)
	}
	value := map[string]any{}
	bb, marshalErr := json.Marshal(out)
	if marshalErr != nil {
		return marshalErr
	}
	if unmarshalErr := json.Unmarshal(bb, &value); unmarshalErr != nil {
		return unmarshalErr
	}
	updatedNotify := make(map[string]any, len(old.Value))
	for k, v := range old.Value {
		if k != "source_refresh_hours" {
			updatedNotify[k] = v
		}
	}

	curSub, subErr := tx.Setting.Query().Where(setting.KeyEQ(subscriptionSettingKey)).Only(ctx)
	switch {
	case ent.IsNotFound(subErr):
		if subRow != nil {
			return errSubscriptionSettingConflict
		}
		if werr := tx.Setting.Create().SetKey(subscriptionSettingKey).SetValue(value).SetRevision(1).Exec(ctx); werr != nil {
			if ent.IsConstraintError(werr) {
				return errSubscriptionSettingConflict
			}
			return werr
		}
	case subErr != nil:
		return subErr
	default:
		if subRow == nil || curSub.Revision != subRow.Revision {
			return errSubscriptionSettingConflict
		}
		affected, werr := tx.Setting.Update().Where(setting.KeyEQ(subscriptionSettingKey), setting.RevisionEQ(curSub.Revision)).SetValue(value).AddRevision(1).Save(ctx)
		if werr != nil {
			return werr
		}
		if affected == 0 {
			return errSubscriptionSettingConflict
		}
	}

	affected, werr := tx.Setting.Update().Where(setting.KeyEQ(notifyKey), setting.RevisionEQ(old.Revision)).SetValue(updatedNotify).AddRevision(1).Save(ctx)
	if werr != nil {
		return werr
	}
	if affected == 0 {
		return errNotifySettingConflict
	}
	return tx.Commit()
}

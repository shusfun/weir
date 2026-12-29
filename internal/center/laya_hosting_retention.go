package center

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) maintainLayaHosting(ctx context.Context, now time.Time) error {
	doc, err := s.retentionPolicy(ctx)
	if err != nil {
		return err
	}
	if err = s.Store.Lock.Do(ctx, "laya-host-retention", func(ctx context.Context) error {
		rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(layaOperationKind), resource.CreatedAtLT(now.Add(-31*time.Minute)), func(selector *entsql.Selector) {
			selector.Where(sqljson.ValueEQ(resource.FieldData, "running", sqljson.Path("status")))
		}).Order(ent.Asc(resource.FieldID)).Limit(100).All(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			var op layaHostOperation
			if err := decodeStrict(row.Data, &op); err != nil {
				return err
			}
			if op.Deadline.After(now.Add(-time.Minute)) {
				continue
			}
			op.Status, op.Code = "unknown", "laya_operation_interrupted"
			opData, encErr := toMap(op)
			if encErr != nil {
				return encErr
			}
			tx, err := s.Store.Ent.Tx(ctx)
			if err != nil {
				return err
			}
			if _, err = tx.Resource.UpdateOneID(row.ID).SetData(opData).Save(ctx); err == nil {
				_, err = tx.Audit.Create().SetActor(op.Actor).SetAction("laya.host.interrupted").SetTarget(op.ID).SetResult("unknown").SetDetail(map[string]any{"trace_id": op.TraceID, "code": op.Code, "last_stage": op.Stage}).Save(ctx)
			}
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			if err = tx.Commit(); err != nil {
				return err
			}
		}
		terminal := func(sel *entsql.Selector) {
			sel.Where(sqljson.ValueIn(resource.FieldData, []any{"succeeded", "failed", "unknown"}, sqljson.Path("status")))
		}
		if err = s.pruneResources(ctx, resource.KindEQ(layaOperationKind), terminal, resource.CreatedAtLT(now.Add(-time.Duration(doc.Policy.LayaDays)*24*time.Hour))); err != nil {
			return err
		}
		last, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(layaOperationKind), terminal).Order(ent.Desc(resource.FieldID)).Offset(doc.Policy.MaxRecords).First(ctx)
		if ent.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.pruneResources(ctx, resource.KindEQ(layaOperationKind), terminal, resource.IDLTE(last.ID), resource.CreatedAtLT(now.Add(-time.Hour)))
	}); err != nil {
		return err
	}
	return s.pruneGateLayaJobKeys(ctx, now, doc)
}

func (s *Server) pruneGateLayaJobKeys(ctx context.Context, now time.Time, doc contracts.RetentionDocument) error {
	return s.pruneGateLayaJobKeysPageSize(ctx, now, doc, 500)
}

func (s *Server) pruneGateLayaJobKeysPageSize(ctx context.Context, now time.Time, doc contracts.RetentionDocument, pageSize int) error {
	if pageSize < 1 || pageSize > 10000 {
		return errors.New("invalid Laya Gate job page size")
	}
	cursor := ""
	seenCursors := make(map[string]struct{})
	for {
		keys, nextCursor, err := s.Store.KV.KeysPage(ctx, "laya-gate-job:", cursor, pageSize)
		if err != nil {
			return err
		}
		for _, key := range keys {
			suffix := strings.TrimPrefix(key, "laya-gate-job:")
			gid, parseErr := strconv.Atoi(suffix)
			raw, ok, err := s.Store.KV.Get(ctx, key)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if parseErr != nil || gid < 1 || itoa(gid) != suffix {
				if err := s.deleteGateLayaJobKey(ctx, key, layaGateOperation{}, raw, now, doc); err != nil {
					return err
				}
				continue
			}
			var operation layaGateOperation
			decodeErr := json.Unmarshal([]byte(raw), &operation)
			if decodeErr == nil && operation.TaskID != "" {
				remove, err := s.gateLayaJobExpired(ctx, gid, operation, now)
				if err != nil {
					return err
				}
				if !remove {
					continue
				}
			}
			if err := s.deleteGateLayaJobKey(ctx, key, operation, raw, now, doc); err != nil {
				return err
			}
		}
		if nextCursor == "" {
			return nil
		}
		if _, exists := seenCursors[nextCursor]; exists {
			return errors.New("Laya Gate job key pagination cursor did not advance")
		}
		seenCursors[nextCursor] = struct{}{}
		cursor = nextCursor
	}
}

func (s *Server) gateLayaJobExpired(ctx context.Context, gid int, operation layaGateOperation, now time.Time) (bool, error) {
	if _, err := s.Store.Ent.Gate.Get(ctx, gid); ent.IsNotFound(err) {
		return true, nil
	} else if err != nil {
		return false, err
	}
	record, err := s.Store.Tasks.Get(ctx, operation.TaskID)
	if errors.Is(err, taskqueue.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !slices.Contains([]string{"succeeded", "failed", "expired", "unknown", "cancelled"}, record.Status) {
		return false, nil
	}
	needsProjection, err := s.Store.Tasks.NeedsProjection(ctx, operation.TaskID)
	if err != nil || needsProjection {
		return false, err
	}
	return !record.Task.Deadline.After(now.Add(-24 * time.Hour)), nil
}

func (s *Server) deleteGateLayaJobKey(ctx context.Context, key string, candidate layaGateOperation, candidateRaw string, now time.Time, doc contracts.RetentionDocument) error {
	suffix := strings.TrimPrefix(key, "laya-gate-job:")
	gid, err := strconv.Atoi(suffix)
	if err != nil || gid < 1 || itoa(gid) != suffix {
		return s.Store.Lock.Do(ctx, "laya-gate-confirm:invalid:"+suffix, func(ctx context.Context) error {
			current, ok, err := s.Store.KV.Get(ctx, key)
			if err != nil || !ok || current != candidateRaw {
				return err
			}
			return s.Store.KV.Del(ctx, key)
		})
	}
	return s.Store.Lock.Do(ctx, "laya-gate-confirm:"+itoa(gid), func(ctx context.Context) error {
		currentRaw, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil || !ok {
			return err
		}
		var current layaGateOperation
		decodeErr := json.Unmarshal([]byte(currentRaw), &current)
		if decodeErr == nil && (current.ID != candidate.ID || current.TaskID != candidate.TaskID) {
			return nil
		}
		if decodeErr != nil && currentRaw != candidateRaw {
			return nil
		}
		if decodeErr == nil && current.TaskID != "" {
			remove, err := s.gateLayaJobExpired(ctx, gid, current, now)
			if err != nil || !remove {
				return err
			}
		}
		return s.Store.KV.Del(ctx, key)
	})
}

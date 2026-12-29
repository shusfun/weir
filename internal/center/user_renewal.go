package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const maxBulkRenewDays = 36500

type renewalLink struct {
	ID     int        `json:"id"`
	Name   string     `json:"name"`
	EndsAt *time.Time `json:"ends_at"`
}

type renewalResult struct {
	Extended  []renewalLink `json:"extended"`
	Preserved []renewalLink `json:"preserved"`
}

type snapshotConflictError struct {
	Snapshot string
}

func (e *snapshotConflictError) Error() string { return "snapshot_conflict" }

type passwordUpdate struct {
	hash   string
	weak   bool
	reason string
}

func (s *Server) updateUserPlan(ctx context.Context, uid int, plan planRequest, pw passwordUpdate) (u *ent.User, result renewalResult, err error) {
	return s.updateUserPlanWithSnapshot(ctx, uid, plan, pw, false, "")
}

func (s *Server) updateUserPlanWithSnapshot(ctx context.Context, uid int, plan planRequest, pw passwordUpdate, checkSnapshot bool, expectedSnapshot string) (u *ent.User, result renewalResult, err error) {
	finish := operationStage(ctx, "user.plan.update", "user_id", uid)
	defer func() { finish(err) }()
	result = renewalResult{Extended: []renewalLink{}, Preserved: []renewalLink{}}
	err = s.withUserWriteLock(ctx, uid, func(lockCtx context.Context) error {
		return s.Store.Lock.Do(lockCtx, "cred-sync", func(ctx context.Context) error {
			tx, e := s.Store.Ent.Tx(ctx)
			if e != nil {
				return e
			}
			defer tx.Rollback()
			old, e := tx.User.Get(ctx, uid)
			if e != nil {
				return e
			}
			if checkSnapshot {
				actual := userSnapshotFingerprint(old)
				if actual != expectedSnapshot {
					return &snapshotConflictError{Snapshot: actual}
				}
			}
			storeCopy := *s.Store
			storeCopy.Ent = tx.Client()
			server := &Server{Store: &storeCopy}
			upd := old.Update()
			if e = server.applyPlan(ctx, upd.Mutation(), plan); e != nil {
				return e
			}
			if pw.hash != "" {
				upd.SetPasswordHash(pw.hash).SetPasswordWeak(pw.weak).SetPasswordWeakReason(pw.reason)
			}
			u, e = upd.Save(ctx)
			if e != nil {
				return e
			}
			if grantReq, hasGrant := planGrantRequest(uid, old, plan, false); hasGrant {
				if _, e = applyUserGrantTx(ctx, tx, old, grantReq); e != nil {
					return e
				}
				u, e = tx.User.Get(ctx, uid)
				if e != nil {
					return e
				}
			}
			if len(plan.ExpiresAt) > 0 {
				links, e := tx.Link.Query().Where(link.UserIDEQ(uid)).Order(ent.Asc(link.FieldID)).All(ctx)
				if e != nil {
					return e
				}
				// Only a renewal of a finite period is linked. Independent, unlimited,
				// and already customized link periods remain untouched.
				renewed := old.ExpiresAt != nil && u.ExpiresAt != nil && u.ExpiresAt.After(*old.ExpiresAt)
				for _, l := range links {
					if renewed && l.EndsAt != nil && l.EndsAt.Equal(*old.ExpiresAt) {
						// The predicate protects a concurrently customized link as well.
						n, e := tx.Link.Update().Where(link.IDEQ(l.ID), link.EndsAtEQ(*old.ExpiresAt)).SetEndsAt(*u.ExpiresAt).Save(ctx)
						if e != nil {
							return e
						}
						if n == 1 {
							result.Extended = append(result.Extended, renewalLink{l.ID, l.Name, u.ExpiresAt})
							continue
						}
					}
					result.Preserved = append(result.Preserved, renewalLink{l.ID, l.Name, l.EndsAt})
				}
			}
			if e = tx.Commit(); e != nil {
				return e
			}
			u.Unwrap()
			return nil
		})
	})
	return
}

type bulkRenewRequest struct {
	IDs               []int          `json:"ids"`
	Days              int            `json:"days"`
	Base              string         `json:"base"`
	DryRun            bool           `json:"dry_run"`
	ExpectedSnapshots map[int]string `json:"expected_snapshots"`
}

type bulkDisableRequest struct {
	IDs               []int          `json:"ids"`
	DryRun            bool           `json:"dry_run"`
	ExpectedSnapshots map[int]string `json:"expected_snapshots"`
}

type bulkEligibleItem struct {
	UserID           int        `json:"user_id"`
	Email            string     `json:"email"`
	Name             string     `json:"name"`
	Snapshot         string     `json:"snapshot"`
	CurrentExpiresAt *time.Time `json:"current_expires_at,omitempty"`
	NewExpiresAt     *time.Time `json:"new_expires_at,omitempty"`
	Base             string     `json:"base,omitempty"`
}

type bulkSkippedItem struct {
	UserID     int    `json:"user_id"`
	Email      string `json:"email,omitempty"`
	Name       string `json:"name,omitempty"`
	ReasonCode string `json:"reason_code"`
	Reason     string `json:"reason"`
	Snapshot   string `json:"snapshot,omitempty"`
}

type bulkActionResult struct {
	UserID       int            `json:"user_id"`
	Email        string         `json:"email,omitempty"`
	Name         string         `json:"name,omitempty"`
	OK           bool           `json:"ok"`
	Changed      bool           `json:"changed"`
	Skipped      bool           `json:"skipped,omitempty"`
	ReasonCode   string         `json:"reason_code,omitempty"`
	Reason       string         `json:"reason,omitempty"`
	ErrorCode    string         `json:"error_code,omitempty"`
	ErrorMessage string         `json:"error_message,omitempty"`
	Snapshot     string         `json:"snapshot,omitempty"`
	ExpiresAt    *time.Time     `json:"expires_at,omitempty"`
	Base         string         `json:"base,omitempty"`
	Renewal      *renewalResult `json:"renewal,omitempty"`
}

func normalizeUserIDs(raw []int) []int {
	ids := dedupe(raw)
	sort.Ints(ids)
	return ids
}

func userSnapshotFingerprint(u *ent.User) string {
	if u == nil {
		return ""
	}
	var exp string
	if u.ExpiresAt != nil {
		exp = u.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	return version([]any{
		u.Enabled,
		exp,
		u.Quota,
		u.Unlimited,
		u.UpdatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func computeBulkRenewExpiry(current *time.Time, days int, base string, now time.Time) (time.Time, string) {
	loc := time.Local
	nowLocal := now.In(loc)
	effectiveBase := base
	if effectiveBase == "" {
		if current == nil || !nowLocal.Before(current.In(loc)) {
			effectiveBase = "today"
		} else {
			effectiveBase = "expiry"
		}
	}
	anchor := nowLocal
	if effectiveBase == "expiry" && current != nil {
		anchor = current.In(loc)
	}
	target := anchor.AddDate(0, 0, days)
	return time.Date(target.Year(), target.Month(), target.Day(), 23, 59, 59, 0, loc), effectiveBase
}

type userBatchHandler struct {
	auditAction string
	assess      func(u *ent.User, snap string) (*bulkEligibleItem, *bulkSkippedItem)
	execute     func(lockCtx context.Context, uid int, checkSnap bool, expectedSnap string) bulkActionResult
}

func (s *Server) runUserBatch(c *gin.Context, rawIDs []int, dryRun bool, expectedSnapshots map[int]string, h userBatchHandler) {
	sortedIDs := normalizeUserIDs(rawIDs)
	if len(sortedIDs) == 0 {
		failure(c, 400, "invalid_ids")
		return
	}
	ctx := c.Request.Context()

	if dryRun {
		rows, err := s.Store.Ent.User.Query().Where(user.IDIn(sortedIDs...)).Order(ent.Asc(user.FieldID)).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		byID := make(map[int]*ent.User, len(rows))
		for _, u := range rows {
			byID[u.ID] = u
		}
		eligible := make([]bulkEligibleItem, 0, len(sortedIDs))
		skipped := make([]bulkSkippedItem, 0)
		snapshots := make(map[int]string, len(rows))
		for _, uid := range sortedIDs {
			u := byID[uid]
			if u == nil {
				skipped = append(skipped, bulkSkippedItem{
					UserID:     uid,
					ReasonCode: "user_not_found",
					Reason:     "用户不存在",
				})
				continue
			}
			snap := userSnapshotFingerprint(u)
			snapshots[uid] = snap
			item, skip := h.assess(u, snap)
			if skip != nil {
				skipped = append(skipped, *skip)
			} else if item != nil {
				eligible = append(eligible, *item)
			}
		}
		c.JSON(200, gin.H{
			"dry_run":   true,
			"eligible":  eligible,
			"skipped":   skipped,
			"snapshots": snapshots,
		})
		return
	}

	hasSnapshots := len(expectedSnapshots) > 0
	results := make([]bulkActionResult, 0, len(sortedIDs))
	outSnapshots := make(map[int]string, len(sortedIDs))
	changedIDs := make([]int, 0, len(sortedIDs))
	skippedCount := 0
	failedCount := 0

	for _, uid := range sortedIDs {
		expected, ok := expectedSnapshots[uid]
		if hasSnapshots && !ok {
			res := bulkActionResult{
				UserID:       uid,
				OK:           false,
				ErrorCode:    "snapshot_conflict",
				ErrorMessage: "缺少用户状态快照，请重新预览后重试",
			}
			if cur, getErr := s.Store.Ent.User.Get(ctx, uid); getErr == nil {
				res.Email = cur.Email
				res.Name = cur.Name
				res.Snapshot = userSnapshotFingerprint(cur)
				outSnapshots[uid] = res.Snapshot
			}
			results = append(results, res)
			failedCount++
			continue
		}

		var res bulkActionResult
		lockErr := s.withUserWriteLock(ctx, uid, func(lockCtx context.Context) error {
			res = h.execute(lockCtx, uid, hasSnapshots, expected)
			return nil
		})
		if lockErr != nil {
			res = bulkActionResult{
				UserID:       uid,
				OK:           false,
				ErrorCode:    "batch_failed",
				ErrorMessage: lockErr.Error(),
			}
		}
		if res.Snapshot != "" {
			outSnapshots[uid] = res.Snapshot
		}
		if res.Changed {
			changedIDs = append(changedIDs, uid)
		}
		if res.Skipped {
			skippedCount++
		}
		if !res.OK {
			failedCount++
		}
		results = append(results, res)
	}

	if len(changedIDs) > 0 {
		if _, err := s.RequestCredSync(ctx); err != nil {
			failInternal(c, 500, "sync_failed", err)
			return
		}
		parts := make([]string, 0, len(changedIDs))
		for _, id := range changedIDs {
			parts = append(parts, itoa(id))
		}
		s.audit(c, h.auditAction, "users:"+strings.Join(parts, ","), "ok")
	}

	c.JSON(200, gin.H{
		"dry_run":       false,
		"results":       results,
		"snapshots":     outSnapshots,
		"changed_count": len(changedIDs),
		"skipped_count": skippedCount,
		"failed_count":  failedCount,
	})
}

func (s *Server) bulkRenewUsers(c *gin.Context) {
	var req bulkRenewRequest
	if !bind(c, &req) {
		return
	}
	if req.Days <= 0 || req.Days > maxBulkRenewDays {
		failure(c, 400, "invalid_days")
		return
	}
	base := strings.TrimSpace(req.Base)
	if base != "" && base != "today" && base != "expiry" {
		failure(c, 400, "invalid_base")
		return
	}
	now := time.Now().In(time.Local)

	s.runUserBatch(c, req.IDs, req.DryRun, req.ExpectedSnapshots, userBatchHandler{
		auditAction: "user.bulk_renew",
		assess: func(u *ent.User, snap string) (*bulkEligibleItem, *bulkSkippedItem) {
			if u.ExpiresAt == nil {
				return nil, &bulkSkippedItem{
					UserID:     u.ID,
					Email:      u.Email,
					Name:       u.Name,
					ReasonCode: "unlimited_expiry",
					Reason:     "长期有效用户（无到期时间）不参与批量续期",
					Snapshot:   snap,
				}
			}
			nextExp, usedBase := computeBulkRenewExpiry(u.ExpiresAt, req.Days, base, now)
			return &bulkEligibleItem{
				UserID:           u.ID,
				Email:            u.Email,
				Name:             u.Name,
				Snapshot:         snap,
				CurrentExpiresAt: u.ExpiresAt,
				NewExpiresAt:     &nextExp,
				Base:             usedBase,
			}, nil
		},
		execute: func(lockCtx context.Context, uid int, checkSnap bool, expectedSnap string) bulkActionResult {
			cur, err := s.Store.Ent.User.Get(lockCtx, uid)
			if ent.IsNotFound(err) {
				return bulkActionResult{
					UserID:       uid,
					OK:           false,
					ErrorCode:    "user_not_found",
					ErrorMessage: "用户不存在",
				}
			}
			if err != nil {
				return bulkActionResult{
					UserID:       uid,
					OK:           false,
					ErrorCode:    "query_failed",
					ErrorMessage: err.Error(),
				}
			}
			snap := userSnapshotFingerprint(cur)
			if checkSnap && snap != expectedSnap {
				return bulkActionResult{
					UserID:       uid,
					Email:        cur.Email,
					Name:         cur.Name,
					OK:           false,
					ErrorCode:    "snapshot_conflict",
					ErrorMessage: "用户状态已变化，请重新预览后重试",
					Snapshot:     snap,
				}
			}
			if cur.ExpiresAt == nil {
				return bulkActionResult{
					UserID:     uid,
					Email:      cur.Email,
					Name:       cur.Name,
					OK:         true,
					Changed:    false,
					Skipped:    true,
					ReasonCode: "unlimited_expiry",
					Reason:     "长期有效用户（无到期时间）不参与批量续期",
					Snapshot:   snap,
				}
			}

			nextExp, usedBase := computeBulkRenewExpiry(cur.ExpiresAt, req.Days, base, now)
			rawExp, err := json.Marshal(nextExp)
			if err != nil { // json-err-tolerated: returns explicit OK=false ErrorCode=encode_failed item result
				slog.WarnContext(lockCtx, "encode bulk renew expiry failed", "user_id", uid, "err", sanitizeReasonError(err))
				return bulkActionResult{
					UserID:       uid,
					Email:        cur.Email,
					Name:         cur.Name,
					OK:           false,
					ErrorCode:    "encode_failed",
					ErrorMessage: "编码续期时间失败",
					Snapshot:     snap,
				}
			}
			updated, renewal, err := s.updateUserPlanWithSnapshot(lockCtx, uid, planRequest{ExpiresAt: rawExp}, passwordUpdate{}, checkSnap, expectedSnap)
			if err != nil {
				var conflict *snapshotConflictError
				if errors.As(err, &conflict) {
					return bulkActionResult{
						UserID:       uid,
						Email:        cur.Email,
						Name:         cur.Name,
						OK:           false,
						ErrorCode:    "snapshot_conflict",
						ErrorMessage: "用户状态已变化，请重新预览后重试",
						Snapshot:     conflict.Snapshot,
					}
				}
				return bulkActionResult{
					UserID:       uid,
					Email:        cur.Email,
					Name:         cur.Name,
					OK:           false,
					ErrorCode:    "renew_failed",
					ErrorMessage: err.Error(),
					Snapshot:     snap,
				}
			}
			return bulkActionResult{
				UserID:    uid,
				Email:     updated.Email,
				Name:      updated.Name,
				OK:        true,
				Changed:   true,
				Snapshot:  userSnapshotFingerprint(updated),
				ExpiresAt: updated.ExpiresAt,
				Base:      usedBase,
				Renewal:   &renewal,
			}
		},
	})
}

func (s *Server) bulkDisableUsers(c *gin.Context) {
	var req bulkDisableRequest
	if !bind(c, &req) {
		return
	}
	actorID := c.GetInt("user_id")

	s.runUserBatch(c, req.IDs, req.DryRun, req.ExpectedSnapshots, userBatchHandler{
		auditAction: "user.bulk_disable",
		assess: func(u *ent.User, snap string) (*bulkEligibleItem, *bulkSkippedItem) {
			if u.Role == user.RoleAdmin || u.ID == actorID {
				return nil, &bulkSkippedItem{
					UserID:     u.ID,
					Email:      u.Email,
					Name:       u.Name,
					ReasonCode: "admin_protected",
					Reason:     "管理员账号不可批量停用",
					Snapshot:   snap,
				}
			}
			if !u.Enabled {
				return nil, &bulkSkippedItem{
					UserID:     u.ID,
					Email:      u.Email,
					Name:       u.Name,
					ReasonCode: "already_disabled",
					Reason:     "用户已处于停用状态",
					Snapshot:   snap,
				}
			}
			return &bulkEligibleItem{
				UserID:           u.ID,
				Email:            u.Email,
				Name:             u.Name,
				Snapshot:         snap,
				CurrentExpiresAt: u.ExpiresAt,
			}, nil
		},
		execute: func(lockCtx context.Context, uid int, checkSnap bool, expectedSnap string) bulkActionResult {
			tx, err := s.Store.Ent.Tx(lockCtx)
			if err != nil {
				return bulkActionResult{
					UserID:       uid,
					OK:           false,
					ErrorCode:    "tx_failed",
					ErrorMessage: err.Error(),
				}
			}
			defer tx.Rollback()

			u, err := tx.User.Get(lockCtx, uid)
			if ent.IsNotFound(err) {
				return bulkActionResult{
					UserID:       uid,
					OK:           false,
					ErrorCode:    "user_not_found",
					ErrorMessage: "用户不存在",
				}
			}
			if err != nil {
				return bulkActionResult{
					UserID:       uid,
					OK:           false,
					ErrorCode:    "query_failed",
					ErrorMessage: err.Error(),
				}
			}
			snap := userSnapshotFingerprint(u)
			if checkSnap && snap != expectedSnap {
				return bulkActionResult{
					UserID:       uid,
					Email:        u.Email,
					Name:         u.Name,
					OK:           false,
					ErrorCode:    "snapshot_conflict",
					ErrorMessage: "用户状态已变化，请重新预览后重试",
					Snapshot:     snap,
				}
			}
			if u.Role == user.RoleAdmin || u.ID == actorID {
				return bulkActionResult{
					UserID:     uid,
					Email:      u.Email,
					Name:       u.Name,
					OK:         true,
					Changed:    false,
					Skipped:    true,
					ReasonCode: "admin_protected",
					Reason:     "管理员账号不可批量停用",
					Snapshot:   snap,
				}
			}
			if !u.Enabled {
				return bulkActionResult{
					UserID:     uid,
					Email:      u.Email,
					Name:       u.Name,
					OK:         true,
					Changed:    false,
					Skipped:    true,
					ReasonCode: "already_disabled",
					Reason:     "用户已处于停用状态",
					Snapshot:   snap,
				}
			}

			updated, err := tx.User.UpdateOneID(uid).SetEnabled(false).Save(lockCtx)
			if err != nil {
				return bulkActionResult{
					UserID:       uid,
					Email:        u.Email,
					Name:         u.Name,
					OK:           false,
					ErrorCode:    "disable_failed",
					ErrorMessage: err.Error(),
					Snapshot:     snap,
				}
			}
			if err = tx.Commit(); err != nil {
				return bulkActionResult{
					UserID:       uid,
					Email:        u.Email,
					Name:         u.Name,
					OK:           false,
					ErrorCode:    "commit_failed",
					ErrorMessage: err.Error(),
					Snapshot:     snap,
				}
			}
			s.dropSessions(lockCtx, uid)
			return bulkActionResult{
				UserID:   uid,
				Email:    updated.Email,
				Name:     updated.Name,
				OK:       true,
				Changed:  true,
				Snapshot: userSnapshotFingerprint(updated),
			}
		},
	})
}

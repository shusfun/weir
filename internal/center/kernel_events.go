package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/packages/contracts"
)

const kernelEventLimit = 80

func validKernelEvents(events []contracts.KernelEvent) bool {
	if len(events) > 40 {
		return false
	}
	for _, e := range events {
		if e.At.IsZero() || time.Since(e.At) > 48*time.Hour || e.At.After(time.Now().Add(time.Minute)) {
			return false
		}
		if e.Kernel != "xray" && e.Kernel != "sing-box" {
			return false
		}
		switch e.Kind {
		case "start", "stop", "crash", "recover",
			contracts.KernelEventHotUsersAttempted,
			contracts.KernelEventHotUsersSucceeded,
			contracts.KernelEventHotUsersFailed,
			contracts.KernelEventHotUsersFallback:
		default:
			return false
		}
		if len(e.Reason) > 200 || len(e.TraceID) > 64 {
			return false
		}
		if e.PID != nil && *e.PID <= 0 {
			return false
		}
		if e.Disconnects != nil && *e.Disconnects < 0 {
			return false
		}
	}
	return true
}

func (s *Server) appendKernelEvents(ctx context.Context, gateID int, revision int64, trace string, events []contracts.KernelEvent) error {
	if len(events) == 0 {
		return nil
	}
	key := "gate-kernel-events:" + itoa(gateID)
	var current []map[string]any
	if raw, ok, err := s.Store.KV.Get(ctx, key); err != nil {
		return err
	} else if ok && raw != "" {
		if decErr := json.Unmarshal([]byte(raw), &current); decErr != nil {
			// 解码失败先留存首份原始坏值再重置合并切片，避免静默清空历史也避免永久阻塞 Gate 心跳/回执。
			operationStage(ctx, "kernel_events.decode", "gate_id", gateID)(decErr)
			created, backupErr := s.Store.KV.SetNX(ctx, key+".corrupt", raw, 0)
			if backupErr != nil {
				return backupErr
			}
			if !created {
				operationStage(ctx, "kernel_events.corrupt_backup", "gate_id", gateID, "saved", false, "reason", "已有损坏备份，本次损坏值未另存")(nil)
			}
			current = nil
		}
	}
	seen := map[string]bool{}
	for _, item := range current {
		k, err := kernelEventKey(item)
		if err != nil {
			return err
		}
		seen[k] = true
	}
	changed := false
	for _, e := range events {
		item := map[string]any{
			"at": e.At, "kernel": e.Kernel, "kind": e.Kind, "pid": e.PID, "disconnects": e.Disconnects,
			"reason": e.Reason, "trace_id": firstNonEmpty(e.TraceID, trace), "revision": revision,
		}
		itemKey, err := kernelEventKey(item)
		if err != nil {
			return err
		}
		if e.Kind == "crash" && !seen[itemKey] {
			s.triggerOps(ctx, gateID, "kernel.crash", e.Kernel+" 异常退出："+e.Reason)
		}
		if e.Kind != contracts.KernelEventHotUsersAttempted && e.Kind != contracts.KernelEventHotUsersSucceeded {
			count, queryErr := s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gateID), gateeventrecord.AtEQ(e.At.UTC()), gateeventrecord.KernelEQ(e.Kernel), gateeventrecord.EventEQ(e.Kind), gateeventrecord.RevisionEQ(revision)).Count(ctx)
			if queryErr != nil {
				return queryErr
			}
			if count == 0 {
				create := s.Store.Ent.GateEventRecord.Create().SetGateID(gateID).SetAt(e.At.UTC()).SetKernel(e.Kernel).SetEvent(e.Kind).SetRevision(revision).SetReason(e.Reason).SetTraceID(firstNonEmpty(e.TraceID, trace))
				if e.PID != nil {
					create.SetPid(*e.PID)
				}
				if e.Disconnects != nil {
					create.SetDisconnects(*e.Disconnects)
				}
				if err := create.Exec(ctx); err != nil {
					return err
				}
			}
		}
		if seen[itemKey] {
			continue
		}
		seen[itemKey] = true
		current = append(current, item)
		changed = true
	}
	if !changed {
		return nil
	}
	if len(current) > kernelEventLimit {
		current = current[len(current)-kernelEventLimit:]
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return err
	}
	return s.Store.KV.Set(ctx, key, string(raw), 0)
}

func kernelEventKey(item map[string]any) (string, error) {
	b, err := json.Marshal([]any{item["at"], item["kernel"], item["kind"], item["pid"], item["reason"], item["trace_id"]})
	if err != nil {
		return "", fmt.Errorf("%w: 编码内核事件去重键失败: %w", errEncodeFailed, err)
	}
	return string(b), nil
}

func (s *Server) kernelEvents(ctx context.Context, gateID int) []map[string]any {
	out := make([]map[string]any, 0)
	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	rows, err := s.Store.Ent.GateEventRecord.Query().Where(
		gateeventrecord.GateIDEQ(gateID),
		gateeventrecord.AtGTE(cutoff),
		gateeventrecord.EventIn("start", "stop", "crash", "recover", contracts.KernelEventHotUsersFailed, contracts.KernelEventHotUsersFallback),
	).Order(ent.Asc(gateeventrecord.FieldAt)).All(ctx)
	if err != nil {
		slog.WarnContext(ctx, "failed to load persisted Gate kernel events", "gate_id", gateID, "error", err)
		return out
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		item := map[string]any{
			"at": row.At, "kernel": row.Kernel, "kind": row.Event, "reason": row.Reason,
			"trace_id": row.TraceID, "revision": row.Revision,
		}
		if row.Pid != nil {
			item["pid"] = *row.Pid
		}
		if row.Disconnects != nil {
			item["disconnects"] = *row.Disconnects
		}
		if k, keyErr := kernelEventKey(item); keyErr != nil {
			slog.ErrorContext(ctx, "kernelEventKey marshal failed", "gate_id", gateID, "error", keyErr)
		} else {
			seen[k] = true
		}
		out = append(out, item)
	}
	key := "gate-kernel-events:" + itoa(gateID)
	raw, ok, err := s.Store.KV.Get(ctx, key)
	if err != nil {
		slog.WarnContext(ctx, "failed to load cached Gate kernel events", "gate_id", gateID, "error", err)
		return out
	}
	if !ok || raw == "" {
		return out
	}
	var cached []struct {
		At          time.Time `json:"at"`
		Kernel      string    `json:"kernel"`
		Kind        string    `json:"kind"`
		PID         *int      `json:"pid"`
		Disconnects *int      `json:"disconnects"`
		Reason      string    `json:"reason"`
		TraceID     string    `json:"trace_id"`
		Revision    int64     `json:"revision"`
	}
	if err := json.Unmarshal([]byte(raw), &cached); err != nil { // json-err-tolerated: treat corrupt cached kernel events as empty overlay; DB rows remain intact
		slog.WarnContext(ctx, "failed to decode cached Gate kernel events", "gate_id", gateID, "error", sanitizeReasonError(err))
		return out
	}
	added := false
	for _, ev := range cached {
		// 高频热更新事件不落库，但 VPS 详情时间线仍需展示近 24 小时记录；只合并这两种避免与库行重复。
		if ev.Kind != contracts.KernelEventHotUsersAttempted && ev.Kind != contracts.KernelEventHotUsersSucceeded {
			continue
		}
		if ev.At.IsZero() || ev.At.Before(cutoff) {
			continue
		}
		item := map[string]any{
			"at": ev.At.UTC(), "kernel": ev.Kernel, "kind": ev.Kind, "reason": ev.Reason,
			"trace_id": ev.TraceID, "revision": ev.Revision,
		}
		if ev.PID != nil {
			item["pid"] = *ev.PID
		}
		if ev.Disconnects != nil {
			item["disconnects"] = *ev.Disconnects
		}
		itemKey, keyErr := kernelEventKey(item)
		if keyErr != nil {
			slog.ErrorContext(ctx, "kernelEventKey marshal failed", "gate_id", gateID, "error", keyErr)
			continue
		}
		if seen[itemKey] {
			continue
		}
		seen[itemKey] = true
		out = append(out, item)
		added = true
	}
	if added {
		sort.SliceStable(out, func(i, j int) bool {
			ti, _ := out[i]["at"].(time.Time)
			tj, _ := out[j]["at"].(time.Time)
			return ti.Before(tj)
		})
	}
	return out
}

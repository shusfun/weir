package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// autoBlockCorruptState 维护进程内有界损坏键集合（仅作为快速计数与上限保护），
// 权威损坏记录同时持久化在 KV（autoBlockCorruptMarkerPrefix + suffix，带 autoBlockCorruptTTL）。
// 重启后内存集合清空，清除告警前仍会通过 KV 复核是否还有未修复的损坏标记，避免任意健康写入误清告警。
type autoBlockCorruptState struct {
	sync.Mutex
	keys          map[string]struct{}
	overflow      bool
	persistFailed bool
	epoch         uint64
}

const (
	autoBlockPrefix                = "auto-block:"
	autoBlockCorruptMarkerPrefix   = "auto-block-corrupt:"
	maxAutoBlockEntries            = 32
	maxAutoBlockCorruptTrackedKeys = 128
	autoBlockCorruptTTL            = 7 * 24 * time.Hour
	maxAutoBlockCorruptBackups     = 3
)

var autoBlockCorruptSeq atomic.Uint64

type autoBlockIndexEntry struct {
	ID        string    `json:"id"`
	Automatic bool      `json:"automatic"`
	Permanent bool      `json:"permanent"`
	Until     time.Time `json:"until"`
}

func autoBlockCorruptMarkerKey(indexKey string) string {
	return autoBlockCorruptMarkerPrefix + strings.TrimPrefix(indexKey, autoBlockPrefix)
}

// recordCorruptAutoBlockKey 把损坏索引键写入带 TTL 的 KV 标记并加入有界进程内集合，
// 保证任一健康键写/删成功或进程重启后都不会误清其他仍损坏键的 auto-block-index 告警。
// 若 KV 标记持久化失败，置 persistFailed=true 以保守保留告警，避免缺失标记时被空扫描误清。
func (s *Server) recordCorruptAutoBlockKey(ctx context.Context, key string) {
	markerKey := autoBlockCorruptMarkerKey(key)
	persisted := true
	if err := s.Store.KV.Set(ctx, markerKey, "1", autoBlockCorruptTTL); err != nil {
		persisted = false
		slog.WarnContext(ctx, "save corrupt auto block index marker failed", "marker_key", markerKey, "err", sanitizeReasonError(err))
	}
	s.autoBlockCorrupt.Lock()
	s.autoBlockCorrupt.epoch++
	if !persisted {
		s.autoBlockCorrupt.persistFailed = true
	}
	if s.autoBlockCorrupt.keys == nil {
		s.autoBlockCorrupt.keys = make(map[string]struct{})
	}
	if _, exists := s.autoBlockCorrupt.keys[key]; !exists {
		if len(s.autoBlockCorrupt.keys) < maxAutoBlockCorruptTrackedKeys {
			s.autoBlockCorrupt.keys[key] = struct{}{}
		} else {
			s.autoBlockCorrupt.overflow = true
		}
	}
	s.autoBlockCorrupt.Unlock()
}

// hasPersistedCorruptAutoBlockMarkers 检查 KV 中是否仍存在任一未修复且未过期的损坏标记。
// 遇到 KV 读错或分页游标停滞时返回 (true, err)，保守保留告警避免误清。
func (s *Server) hasPersistedCorruptAutoBlockMarkers(ctx context.Context) (bool, error) {
	cursor := ""
	for {
		page, next, err := s.Store.KV.KeysPage(ctx, autoBlockCorruptMarkerPrefix, cursor, 100)
		if err != nil {
			return true, err
		}
		if len(page) > 0 {
			return true, nil
		}
		if next == "" {
			return false, nil
		}
		if next == cursor {
			return true, errors.New("auto block corrupt marker scan cursor stalled")
		}
		cursor = next
	}
}

// clearCorruptAutoBlockKey 仅在内存集合为空、未曾发生损坏标记持久化失败、
// 完整 KV 扫描确认无剩余标记且扫描期间没有新损坏记录时才清零告警。
func (s *Server) clearCorruptAutoBlockKey(ctx context.Context, key string) {
	markerKey := autoBlockCorruptMarkerKey(key)
	if err := s.Store.KV.Del(ctx, markerKey); err != nil {
		slog.WarnContext(ctx, "delete corrupt auto block index marker failed", "marker_key", markerKey, "err", sanitizeReasonError(err))
		return
	}
	s.autoBlockCorrupt.Lock()
	delete(s.autoBlockCorrupt.keys, key)
	remaining := len(s.autoBlockCorrupt.keys)
	persistFailed := s.autoBlockCorrupt.persistFailed
	epoch := s.autoBlockCorrupt.epoch
	s.autoBlockCorrupt.Unlock()
	if remaining > 0 {
		return
	}
	if persistFailed {
		slog.WarnContext(ctx, "keeping auto-block-index alert after prior marker persist failure", "marker_key", markerKey)
		return
	}
	hasMore, err := s.hasPersistedCorruptAutoBlockMarkers(ctx)
	if err != nil {
		slog.WarnContext(ctx, "verify corrupt auto block index markers failed", "err", sanitizeReasonError(err))
		return
	}
	if hasMore {
		return
	}
	s.autoBlockCorrupt.Lock()
	if len(s.autoBlockCorrupt.keys) > 0 || s.autoBlockCorrupt.persistFailed || s.autoBlockCorrupt.epoch != epoch {
		s.autoBlockCorrupt.Unlock()
		return
	}
	s.autoBlockCorrupt.overflow = false
	s.autoBlockCorrupt.Unlock()
	s.tasks.note("auto-block-index", nil)
}

// preserveCorruptAutoBlockIndex 备份损坏的索引原文以便排查：
// 备份键使用纳秒时间戳、进程内递增序号与随机后缀避免同秒碰撞并保证新旧顺序，
// 并按索引键仅保留最近 maxAutoBlockCorruptBackups 份。
func (s *Server) preserveCorruptAutoBlockIndex(ctx context.Context, op, key, raw string, err error) error {
	wrapped := fmt.Errorf("auto block index corrupt during %s: %w", op, err)
	prefix := key + ":corrupt:"
	backupKey := fmt.Sprintf("%s%020d-%08d-%s", prefix, time.Now().UTC().UnixNano(), autoBlockCorruptSeq.Add(1), randomHex(4))
	if saveErr := s.Store.KV.Set(ctx, backupKey, raw, autoBlockCorruptTTL); saveErr != nil {
		slog.WarnContext(ctx, "save corrupt auto block index backup failed", "op", op, "err", sanitizeReasonError(saveErr))
	} else {
		s.pruneCorruptAutoBlockBackups(ctx, op, prefix)
	}
	slog.WarnContext(ctx, "decode auto block index failed; preserving original entry", "op", op, "backup_key", backupKey, "err", sanitizeReasonError(err))
	s.recordCorruptAutoBlockKey(ctx, key)
	s.tasks.note("auto-block-index", wrapped)
	return wrapped
}

// pruneCorruptAutoBlockBackups 通过 KeysPage 分页取全该前缀下的所有备份键
// （KV.Keys 不保证跨后端顺序且超过 limit 会报 ErrTooMany），先去重（Redis SCAN 可能跨页重复），
// 再按字典序（即时间+序号序）仅保留最新 maxAutoBlockCorruptBackups 份。
func (s *Server) pruneCorruptAutoBlockBackups(ctx context.Context, op, prefix string) {
	seen := make(map[string]struct{})
	cursor := ""
	for {
		page, next, err := s.Store.KV.KeysPage(ctx, prefix, cursor, 100)
		if err != nil {
			slog.WarnContext(ctx, "list corrupt auto block index backups failed", "op", op, "err", sanitizeReasonError(err))
			return
		}
		for _, k := range page {
			seen[k] = struct{}{}
		}
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	if len(seen) <= maxAutoBlockCorruptBackups {
		return
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, oldKey := range keys[:len(keys)-maxAutoBlockCorruptBackups] {
		if delErr := s.Store.KV.Del(ctx, oldKey); delErr != nil {
			slog.WarnContext(ctx, "delete stale corrupt auto block index backup failed", "op", op, "backup_key", oldKey, "err", sanitizeReasonError(delErr))
		}
	}
}

func (s *Server) saveAutoBlockIndex(ctx context.Context, normIP string, entries []autoBlockIndexEntry, now time.Time) error {
	key := autoBlockPrefix + digest(normIP)
	active := make([]autoBlockIndexEntry, 0, len(entries))
	hasPermanent := false
	var maxUntil time.Time
	for _, e := range entries {
		if !e.Permanent && !e.Until.After(now) {
			continue
		}
		if e.Permanent {
			hasPermanent = true
		} else if e.Until.After(maxUntil) {
			maxUntil = e.Until
		}
		active = append(active, e)
	}
	if len(active) == 0 {
		if err := s.Store.KV.Del(ctx, key); err != nil {
			return err
		}
		s.clearCorruptAutoBlockKey(ctx, key)
		return nil
	}
	if len(active) > maxAutoBlockEntries {
		active = active[len(active)-maxAutoBlockEntries:]
	}
	ttl := time.Duration(0)
	if !hasPermanent {
		ttl = maxUntil.Sub(now)
		if ttl <= 0 {
			if err := s.Store.KV.Del(ctx, key); err != nil {
				return err
			}
			s.clearCorruptAutoBlockKey(ctx, key)
			return nil
		}
	}
	b, err := json.Marshal(active)
	if err != nil {
		return err
	}
	if err := s.Store.KV.Set(ctx, key, string(b), ttl); err != nil {
		return err
	}
	s.clearCorruptAutoBlockKey(ctx, key)
	return nil
}

func (s *Server) upsertAutoBlockIndex(ctx context.Context, action protectionAction) error {
	if action.Kind != "block" {
		return nil
	}
	normIP := normalizeIP(action.IP)
	if normIP == "" {
		return nil
	}
	key := autoBlockPrefix + digest(normIP)
	now := time.Now().UTC()
	var entries []autoBlockIndexEntry
	if raw, ok, err := s.Store.KV.Get(ctx, key); err != nil {
		return err
	} else if ok {
		if err = json.Unmarshal([]byte(raw), &entries); err != nil {
			return s.preserveCorruptAutoBlockIndex(ctx, "upsert", key, raw, err)
		}
	}
	replaced := false
	for i := range entries {
		if entries[i].ID == action.ID {
			entries[i] = autoBlockIndexEntry{ID: action.ID, Automatic: action.Automatic, Permanent: action.Permanent, Until: action.Until}
			replaced = true
			break
		}
	}
	if !replaced {
		entries = append(entries, autoBlockIndexEntry{ID: action.ID, Automatic: action.Automatic, Permanent: action.Permanent, Until: action.Until})
	}
	return s.saveAutoBlockIndex(ctx, normIP, entries, now)
}

func (s *Server) removeAutoBlockIndex(ctx context.Context, rawIP, actionID string) error {
	normIP := normalizeIP(rawIP)
	if normIP == "" {
		return nil
	}
	key := autoBlockPrefix + digest(normIP)
	raw, ok, err := s.Store.KV.Get(ctx, key)
	if err != nil || !ok {
		return err
	}
	var entries []autoBlockIndexEntry
	if err = json.Unmarshal([]byte(raw), &entries); err != nil {
		return s.preserveCorruptAutoBlockIndex(ctx, "remove", key, raw, err)
	}
	kept := entries[:0]
	for _, e := range entries {
		if e.ID != actionID {
			kept = append(kept, e)
		}
	}
	return s.saveAutoBlockIndex(ctx, normIP, kept, time.Now().UTC())
}

package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func TestC10DriverReadDBErrorNotStale(t *testing.T) {
	ctx := t.Context()

	t.Run("apply_draft_returns_503_and_does_not_cache", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		text := kernels.Builtin()["xray-26.3"]
		if _, err := s.Store.Ent.KernelDriver.Create().
			SetName("xray-26.3").
			SetKernel("xray").
			SetRevision(1).
			SetText(text).
			SetDisabled(false).
			SetNote("seed").
			SetSource("admin").
			SetActor(1).
			Save(ctx); err != nil {
			t.Fatal(err)
		}
		h, err := settingsHash(map[string]any{"t": text})
		if err != nil {
			t.Fatal(err)
		}
		savedRev := fmt.Sprintf("%t:%d:%s", false, len(text), h)
		d := &Draft{
			ID:        "draft-c10-drv-db-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"driver:xray-26.3": savedRev},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		s.dropDriverCache()

		var failDB atomic.Bool
		failDB.Store(true)
		dbErr := errors.New("kernel_driver query failed")
		s.Store.Ent.KernelDriver.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failDB.Load() {
					return nil, dbErr
				}
				return next.Query(ctx, q)
			})
		}))

		rec := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
		status, body, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec, true)
		if status != http.StatusServiceUnavailable {
			t.Fatalf("apply status = %d body=%s, want 503", status, string(body))
		}
		if !strings.Contains(string(body), "draft_version_unavailable") {
			t.Fatalf("apply body = %s, want code draft_version_unavailable", string(body))
		}

		// 解除 DB 故障后立即再读驱动，必须读到已保存的驱动（证明失败未被缓存 1 分钟）。
		failDB.Store(false)
		rec2 := admin.do(http.MethodGet, "/api/v1/admin/drivers/xray-26.3", nil, nil)
		if rec2.Code != http.StatusOK {
			t.Fatalf("GET driver after recovery status = %d body=%s, want 200", rec2.Code, rec2.Body.String())
		}
		var detail map[string]any
		if err := json.Unmarshal(rec2.Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
		drvMap, _ := detail["driver"].(map[string]any)
		if drvMap["source"] != "modified" {
			t.Fatalf("driver source after DB recovery = %v, want modified (error result was cached?)", drvMap["source"])
		}
	})

	t.Run("http_list_drivers_returns_503", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.dropDriverCache()
		s.Store.Ent.KernelDriver.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				return nil, errors.New("kernel_driver list failed")
			})
		}))
		rec := admin.do(http.MethodGet, "/api/v1/admin/drivers", nil, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "drivers_unavailable" {
			t.Fatalf("GET /drivers status = %d body=%s, want 503 drivers_unavailable", rec.Code, rec.Body.String())
		}
	})

	t.Run("http_get_presets_returns_503", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.dropDriverCache()
		s.Store.Ent.KernelDriver.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				return nil, errors.New("kernel_driver presets failed")
			})
		}))
		rec := admin.do(http.MethodGet, "/api/v1/admin/presets", nil, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "drivers_unavailable" {
			t.Fatalf("GET /presets status = %d body=%s, want 503 drivers_unavailable", rec.Code, rec.Body.String())
		}
	})

	t.Run("notices_records_driver_read_failure", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		s.dropDriverCache()
		s.Store.Ent.KernelDriver.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				return nil, errors.New("kernel_driver notices failed")
			})
		}))
		list := s.notices(ctx)
		if _, failing := hasTaskFailure(s, "driver-read"); !failing {
			t.Fatalf("expected driver-read task failure in notices()")
		}
		found := false
		for _, n := range list {
			if n.ID == "drivers-unavailable" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected drivers-unavailable notice, got %+v", list)
		}
	})
}

func TestC10ClaimOpsDraftMatchedWithUnreadableDrafts(t *testing.T) {
	ctx := t.Context()
	s, _ := newInstalledServer(t)
	now := time.Now().UTC()
	match := &Draft{
		ID:        "draft-ops-match-1",
		Origin:    DraftOriginAutoOptimize,
		Status:    "passed",
		GateID:    1,
		TraceID:   "tr-c10-match",
		CreatedAt: now,
		Steps:     []DraftStep{{Action: "host.repair", Title: "t", Args: map[string]any{"gate_id": 1}}},
	}
	if err := s.saveDraft(ctx, match); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(ctx, draftPrefix+"corrupt-c10-1", "{bad-json", time.Hour); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(orig) })

	got, err := s.claimOpsDraft(ctx, &opsRecord{ID: "ops-c10-1", GateID: 1, Origin: "health", TraceID: "tr-c10-match"}, now.Add(-time.Minute))
	if err != nil {
		t.Fatalf("claimOpsDraft unexpected err = %v", err)
	}
	if got == nil || got.ID != match.ID {
		t.Fatalf("claimOpsDraft got = %+v, want %s", got, match.ID)
	}
	if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "corrupt") && !strings.Contains(buf.String(), "unreadable") {
		t.Fatalf("expected WARN log for unreadable drafts on matched claim, got %q", buf.String())
	}
	if msg, failing := hasTaskFailure(s, "ops-record-read"); !failing {
		t.Fatalf("expected ops-record-read failure when matched draft coexists with unreadable draft, got failing=%v msg=%q", failing, msg)
	}
}

func TestC10AutoBlockIndexCorruptSetNotClearedByOtherIP(t *testing.T) {
	ctx := t.Context()
	s, _ := newInstalledServer(t)

	ipA, ipB, ipC := "198.51.100.1", "198.51.100.2", "198.51.100.3"
	keyA := autoBlockPrefix + digest(ipA)
	keyB := autoBlockPrefix + digest(ipB)

	if err := s.preserveCorruptAutoBlockIndex(ctx, "upsert", keyA, "{bad-a", errors.New("bad a")); err == nil {
		t.Fatal("expected error for keyA")
	}
	if err := s.preserveCorruptAutoBlockIndex(ctx, "upsert", keyB, "{bad-b", errors.New("bad b")); err == nil {
		t.Fatal("expected error for keyB")
	}
	if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
		t.Fatal("expected auto-block-index failing after corrupt A and B")
	}

	now := time.Now().UTC()
	entry := []autoBlockIndexEntry{{ID: "blk-1", Automatic: true, Permanent: true}}

	// 写入健康键 C 不能清除 A/B 的告警。
	if err := s.saveAutoBlockIndex(ctx, ipC, entry, now); err != nil {
		t.Fatal(err)
	}
	if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
		t.Fatal("saving healthy key C cleared corrupt alert for keys A and B")
	}

	// 修复键 A 后键 B 仍损坏，告警必须继续保留。
	if err := s.saveAutoBlockIndex(ctx, ipA, entry, now); err != nil {
		t.Fatal(err)
	}
	if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
		t.Fatal("saving key A cleared corrupt alert while key B is still corrupt")
	}

	// 修复最后一个损坏键 B 后，集合为空，告警恢复。
	if err := s.saveAutoBlockIndex(ctx, ipB, entry, now); err != nil {
		t.Fatal(err)
	}
	if msg, failing := hasTaskFailure(s, "auto-block-index"); failing {
		t.Fatalf("expected auto-block-index recovered after all corrupt keys saved, still failing: %q", msg)
	}

	// 验证超过 100 份备份时分页取全并按顺序只留最新 3 份。
	pageKey := autoBlockPrefix + digest("198.51.100.99")
	prefix := pageKey + ":corrupt:"
	for i := 0; i < 105; i++ {
		bk := fmt.Sprintf("%s%020d-%08d-aaaa", prefix, int64(i+1), i+1)
		if err := s.Store.KV.Set(ctx, bk, fmt.Sprintf("raw-%03d", i), autoBlockCorruptTTL); err != nil {
			t.Fatal(err)
		}
	}
	s.pruneCorruptAutoBlockBackups(ctx, "test", prefix)
	var kept []string
	cursor := ""
	for {
		page, next, err := s.Store.KV.KeysPage(ctx, prefix, cursor, 100)
		if err != nil {
			t.Fatal(err)
		}
		kept = append(kept, page...)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(kept) != maxAutoBlockCorruptBackups {
		t.Fatalf("kept backups after >100 prune = %d, want %d", len(kept), maxAutoBlockCorruptBackups)
	}
	sort.Strings(kept)
	var vals []string
	for _, k := range kept {
		v, ok, err := s.Store.KV.Get(ctx, k)
		if err != nil || !ok {
			t.Fatalf("get %s: ok=%v err=%v", k, ok, err)
		}
		vals = append(vals, v)
	}
	want := []string{"raw-102", "raw-103", "raw-104"}
	if strings.Join(vals, ",") != strings.Join(want, ",") {
		t.Fatalf("kept backup values = %v, want %v", vals, want)
	}
}

type c10LockAssertKV struct {
	store.KV
	mu          syncLocker
	getCalled   atomic.Int32
	delCalled   atomic.Int32
	delIfCalled atomic.Int32
	heldOnIO    atomic.Bool
}

type syncLocker interface {
	TryLock() bool
	Unlock()
}

func (k *c10LockAssertKV) checkUnlocked() {
	if !k.mu.TryLock() {
		k.heldOnIO.Store(true)
		return
	}
	k.mu.Unlock()
}

func (k *c10LockAssertKV) Get(ctx context.Context, key string) (string, bool, error) {
	if strings.HasPrefix(key, pendingNodeProbePrefix) {
		k.getCalled.Add(1)
		k.checkUnlocked()
	}
	return k.KV.Get(ctx, key)
}

func (k *c10LockAssertKV) Del(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		if strings.HasPrefix(key, pendingNodeProbePrefix) {
			k.delCalled.Add(1)
			k.checkUnlocked()
		}
	}
	return k.KV.Del(ctx, keys...)
}

func (k *c10LockAssertKV) DelIfValue(ctx context.Context, key, value string) (bool, error) {
	if strings.HasPrefix(key, pendingNodeProbePrefix) {
		k.delIfCalled.Add(1)
		k.checkUnlocked()
	}
	return k.KV.DelIfValue(ctx, key, value)
}

func TestC10PendingProbeNoKVUnderLockAndMigrateInTx(t *testing.T) {
	t.Run("pending_probe_mismatch_uses_del_if_value_without_lock", func(t *testing.T) {
		s, _, n := readyDeployedNode(t, "ss2022")
		ctx := t.Context()
		g := s.Store.Ent.Gate.GetX(ctx, n.GateID)
		s.Store.Ent.Gate.UpdateOne(g).SetPublicHost("203.0.113.10").SetLastSeenAt(time.Now().UTC()).SetAppliedRevision(g.ConfigRevision).ExecX(ctx)

		key := pendingNodeProbePrefix + itoa(n.ID)
		raw := fmt.Sprintf(`{"node_id":%d,"actor":1,"binding":"old-binding-digest","trace":{"id":"0123456789abcdef0123456789abcdef"}}`, n.ID)
		if err := s.Store.KV.Set(ctx, key, raw, 0); err != nil {
			t.Fatal(err)
		}

		origKV := s.Store.KV
		wrap := &c10LockAssertKV{KV: origKV, mu: &s.nodeProbes.Mutex}
		s.Store.KV = wrap
		t.Cleanup(func() { s.Store.KV = origKV })

		s.resumePendingNodeProbes(ctx)
		if wrap.heldOnIO.Load() {
			t.Fatal("KV operation executed while s.nodeProbes mutex was held")
		}
		if wrap.delIfCalled.Load() != 1 {
			t.Fatalf("DelIfValue calls = %d, want 1", wrap.delIfCalled.Load())
		}
		if wrap.delCalled.Load() != 0 {
			t.Fatalf("Del calls = %d, want 0 (should use DelIfValue)", wrap.delCalled.Load())
		}
		if _, ok, err := origKV.Get(ctx, key); err != nil || ok {
			t.Fatalf("expected stale pending probe deleted, ok=%v err=%v", ok, err)
		}
	})

	t.Run("migrate_source_refresh_hours_detects_concurrent_notify_update", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		if _, err := s.Store.Ent.Setting.Create().SetKey(notifyKey).SetValue(map[string]any{
			"source_refresh_hours": 6,
			"telegram_enabled":     true,
		}).SetRevision(1).Save(ctx); err != nil {
			t.Fatal(err)
		}
		// 模拟并发修改已把 notifyKey 的 revision 从 1 真实推高到 2，让条件更新 SQL 谓词真实匹配 0 行。
		var bumped bool
		s.Store.Ent.Setting.Use(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(mCtx context.Context, m ent.Mutation) (ent.Value, error) {
				if !bumped && m.Op().Is(ent.OpUpdate) {
					if sm, ok := m.(*ent.SettingMutation); ok {
						bumped = true
						if err := sm.Client().Setting.Update().
							Where(setting.KeyEQ(notifyKey)).
							SetValue(map[string]any{"source_refresh_hours": 12, "telegram_enabled": false}).
							AddRevision(1).
							Exec(mCtx); err != nil {
							return nil, err
						}
					}
				}
				return next.Mutate(mCtx, m)
			})
		})
		if _, err := s.subscriptionSettings(ctx); !errors.Is(err, errNotifySettingConflict) {
			t.Fatalf("subscriptionSettings err = %v, want %v", err, errNotifySettingConflict)
		}
		if !bumped {
			t.Fatal("expected concurrent notify update hook to trigger")
		}
		exists, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(subscriptionSettingKey)).Exist(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatal("subscriptionSettingKey persisted despite concurrent notify conflict (affected=0)")
		}
	})
}

package center

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

// TestC11LayaSingleSettingsReader 验证 Laya 设置读取已收口到 readLayaSettings，无 loadLaya 残留。
func TestC11LayaSingleSettingsReader(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var hits []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, parseErr := parser.ParseFile(fset, name, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "loadLaya" {
				pos := fset.Position(id.Pos())
				hits = append(hits, fmt.Sprintf("%s:%d", pos.Filename, pos.Line))
			}
			return true
		})
	}
	if len(hits) > 0 {
		t.Fatalf("found duplicate loadLaya references (must use readLayaSettings): %v", hits)
	}
}

type c11DupKeysPageKV struct {
	store.KV
	mu      sync.Mutex
	pages   [][]string
	cursors []string
	calls   int
}

func (k *c11DupKeysPageKV) KeysPage(ctx context.Context, prefix, cursor string, limit int) ([]string, string, error) {
	k.mu.Lock()
	idx := k.calls
	k.calls++
	k.mu.Unlock()
	if idx < len(k.pages) {
		next := ""
		if idx < len(k.cursors) {
			next = k.cursors[idx]
		}
		return k.pages[idx], next, nil
	}
	return nil, "", nil
}

// TestC11AutoBlockCorruptRestartAndDedup 验证封禁损坏集合重启不丢、有上限且备份裁剪先去重。
func TestC11AutoBlockCorruptRestartAndDedup(t *testing.T) {
	t.Run("restart_does_not_clear_corrupt_alert", func(t *testing.T) {
		ctx := t.Context()
		s1, _ := newInstalledServer(t)
		ipA := "198.51.100.11"
		ipC := "198.51.100.13"
		keyA := autoBlockPrefix + digest(ipA)

		if err := s1.preserveCorruptAutoBlockIndex(ctx, "upsert", keyA, "{bad-a", errors.New("bad a")); err == nil {
			t.Fatal("expected error for corrupt keyA")
		}
		if _, failing := hasTaskFailure(s1, "auto-block-index"); !failing {
			t.Fatal("expected auto-block-index failing on s1")
		}

		// 模拟重启：新实例内存集合为空，但共享同一 Store（KV）。
		s2 := &Server{Store: s1.Store}
		s2.tasks.note("auto-block-index", errors.New("restored alert"))
		now := time.Now().UTC()
		entry := []autoBlockIndexEntry{{ID: "blk-c", Automatic: true, Permanent: true}}
		if err := s2.saveAutoBlockIndex(ctx, ipC, entry, now); err != nil {
			t.Fatal(err)
		}
		if _, failing := hasTaskFailure(s2, "auto-block-index"); !failing {
			t.Fatal("saving healthy key C after restart cleared corrupt alert for key A")
		}

		// 修复 keyA 后告警才可恢复。
		if err := s2.saveAutoBlockIndex(ctx, ipA, entry, now); err != nil {
			t.Fatal(err)
		}
		if msg, failing := hasTaskFailure(s2, "auto-block-index"); failing {
			t.Fatalf("expected auto-block-index recovered after fixing key A, still failing: %q", msg)
		}
	})

	t.Run("prune_backups_dedups_repeated_keys", func(t *testing.T) {
		ctx := t.Context()
		s, _ := newInstalledServer(t)
		prefix := autoBlockPrefix + digest("198.51.100.21") + ":corrupt:"
		b1 := prefix + "00000000000000000001-00000001-aaaa"
		b2 := prefix + "00000000000000000002-00000002-bbbb"
		b3 := prefix + "00000000000000000003-00000003-cccc"
		for _, bk := range []string{b1, b2, b3} {
			if err := s.Store.KV.Set(ctx, bk, "raw-"+bk[len(bk)-4:], autoBlockCorruptTTL); err != nil {
				t.Fatal(err)
			}
		}

		origKV := s.Store.KV
		s.Store.KV = &c11DupKeysPageKV{
			KV:      origKV,
			pages:   [][]string{{b1, b2}, {b1, b3}, {b1}},
			cursors: []string{"c1", "c2", ""},
		}
		t.Cleanup(func() { s.Store.KV = origKV })

		s.pruneCorruptAutoBlockBackups(ctx, "test", prefix)

		for _, bk := range []string{b1, b2, b3} {
			if _, ok, err := origKV.Get(ctx, bk); err != nil || !ok {
				t.Fatalf("expected unique backup %s kept (dedup before prune), ok=%v err=%v", bk, ok, err)
			}
		}
	})

	t.Run("corrupt_set_is_bounded", func(t *testing.T) {
		ctx := t.Context()
		s, _ := newInstalledServer(t)
		for i := 0; i < 200; i++ {
			key := autoBlockPrefix + digest(fmt.Sprintf("198.51.%d.%d", i/250, (i%250)+1))
			_ = s.preserveCorruptAutoBlockIndex(ctx, "upsert", key, "{bad", errors.New("bad json"))
		}
		s.autoBlockCorrupt.Lock()
		count := len(s.autoBlockCorrupt.keys)
		s.autoBlockCorrupt.Unlock()
		if count > 128 {
			t.Fatalf("in-memory autoBlockCorrupt.keys unbounded: len=%d, want <= 128", count)
		}
	})
}

// TestC11NodeCertSettingsErrorClassification 验证证书设置区分 DB 读错与损坏，且不泄露原始错误文本。
func TestC11NodeCertSettingsErrorClassification(t *testing.T) {
	t.Run("db_error_returns_503_settings_unavailable", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		dbErr := errors.New("sentinel-cert-db-boom")
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if calledFrom("nodeCertSettings") {
					return nil, dbErr
				}
				return next.Query(ctx, q)
			})
		}))

		getRec := admin.do(http.MethodGet, "/api/v1/admin/node-certs", nil, nil)
		if getRec.Code != http.StatusServiceUnavailable || errorCodeOf(t, getRec) != "settings_unavailable" {
			t.Fatalf("GET /node-certs = %d %s, want 503 settings_unavailable", getRec.Code, getRec.Body.String())
		}
		putRec := admin.do(http.MethodPut, "/api/v1/admin/node-certs", map[string]any{"edge_domain": "edge.example.com"}, nil)
		if putRec.Code != http.StatusServiceUnavailable || errorCodeOf(t, putRec) != "settings_unavailable" {
			t.Fatalf("PUT /node-certs = %d %s, want 503 settings_unavailable", putRec.Code, putRec.Body.String())
		}
	})

	t.Run("corrupt_json_returns_500_settings_unreadable", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		if _, err := s.Store.Ent.Setting.Create().SetKey(nodeCertSettingKey).SetValue(map[string]any{"edge_domain": 12345}).Save(ctx); err != nil {
			t.Fatal(err)
		}

		getRec := admin.do(http.MethodGet, "/api/v1/admin/node-certs", nil, nil)
		if getRec.Code != http.StatusInternalServerError || errorCodeOf(t, getRec) != "settings_unreadable" {
			t.Fatalf("GET /node-certs corrupt = %d %s, want 500 settings_unreadable", getRec.Code, getRec.Body.String())
		}
		putRec := admin.do(http.MethodPut, "/api/v1/admin/node-certs", map[string]any{"edge_domain": "edge.example.com"}, nil)
		if putRec.Code != http.StatusInternalServerError || errorCodeOf(t, putRec) != "settings_unreadable" {
			t.Fatalf("PUT /node-certs corrupt = %d %s, want 500 settings_unreadable", putRec.Code, putRec.Body.String())
		}
	})

	t.Run("cert_blocker_and_trusted_cert_hide_raw_error", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		g, err := s.Store.Ent.Gate.Create().SetName("c11-g").SetPublicKey("pk-c11-cert").SetPublicHost("203.0.113.55").Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rawSecret := "sentinel-raw-cert-db-error-xyz"
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				return nil, errors.New(rawSecret)
			})
		}))

		blocker := s.certBlocker(ctx, g)
		if strings.Contains(blocker, rawSecret) {
			t.Fatalf("certBlocker leaked raw error: %q", blocker)
		}
		_, why := s.trustedCert(ctx, g)
		if strings.Contains(why, rawSecret) {
			t.Fatalf("trustedCert leaked raw error: %q", why)
		}
	})
}

// TestC11PresetsAndDriversPropagateDBError 验证 readPresets 透传 kernel-defaults 库错且对象查询不吞驱动错。
func TestC11PresetsAndDriversPropagateDBError(t *testing.T) {
	t.Run("read_presets_propagates_kernel_defaults_db_error", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		dbErr := errors.New("kernel-defaults query boom")
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if calledFrom("readPresets") {
					return nil, dbErr
				}
				return next.Query(ctx, q)
			})
		}))

		if _, err := s.readPresets(ctx, nil); !errors.Is(err, dbErr) {
			t.Fatalf("readPresets err = %v, want %v", err, dbErr)
		}
		rec := admin.do(http.MethodGet, "/api/v1/admin/presets", nil, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "drivers_unavailable" {
			t.Fatalf("GET /presets on kernel-defaults DB err = %d %s, want 503 drivers_unavailable", rec.Code, rec.Body.String())
		}
	})

	t.Run("get_object_driver_returns_503_on_driver_db_error", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.dropDriverCache()
		s.Store.Ent.KernelDriver.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				return nil, errors.New("kernel_driver object boom")
			})
		}))
		rec := admin.do(http.MethodGet, "/api/v1/admin/objects/driver/xray-26.3", nil, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "drivers_unavailable" {
			t.Fatalf("GET /objects/driver/xray-26.3 = %d %s, want 503 drivers_unavailable", rec.Code, rec.Body.String())
		}
	})
}

func calledFrom(fnSubstr string) bool {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		fr, more := frames.Next()
		if strings.Contains(fr.Function, fnSubstr) {
			return true
		}
		if !more {
			break
		}
	}
	return false
}

func isEntQueryInTx(q ent.Query) bool {
	v := reflect.ValueOf(q)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return false
	}
	cfg := v.FieldByName("config")
	if !cfg.IsValid() || cfg.Kind() != reflect.Struct {
		return false
	}
	drv := cfg.FieldByName("driver")
	if !drv.IsValid() || drv.IsNil() {
		return false
	}
	typeName := drv.Elem().Type().String()
	return strings.Contains(strings.ToLower(typeName), "txdriver")
}

// TestC11SubscriptionSettingsReadNoTxAndRevisionCheck 验证常态读不开写事务，且迁移对两个键都做 Revision 条件更新。
func TestC11SubscriptionSettingsReadNoTxAndRevisionCheck(t *testing.T) {
	t.Run("steady_read_without_source_refresh_hours_opens_no_tx", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		if _, err := s.Store.Ent.Setting.Create().SetKey(subscriptionSettingKey).SetValue(map[string]any{"flag_emoji": true}).Save(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.Ent.Setting.Create().SetKey(notifyKey).SetValue(map[string]any{"telegram_enabled": true}).Save(ctx); err != nil {
			t.Fatal(err)
		}
		sawTx := false
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if isEntQueryInTx(q) {
					sawTx = true
				}
				return next.Query(ctx, q)
			})
		}))

		if _, err := s.subscriptionSettings(ctx); err != nil {
			t.Fatal(err)
		}
		if sawTx {
			t.Fatal("steady read without notify.source_refresh_hours opened a DB transaction")
		}
	})

	t.Run("migration_detects_concurrent_subscription_setting_revision_change", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		ctx := t.Context()
		if _, err := s.Store.Ent.Setting.Create().SetKey(subscriptionSettingKey).SetValue(map[string]any{"flag_emoji": true}).SetRevision(1).Save(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.Ent.Setting.Create().SetKey(notifyKey).SetValue(map[string]any{"source_refresh_hours": 6}).SetRevision(1).Save(ctx); err != nil {
			t.Fatal(err)
		}

		// 在事务内读完 subscriptionSettingKey 后、执行迁移 UPDATE 前，真实自增其 revision 并修改字段。
		var bumped bool
		s.Store.Ent.Setting.Use(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(mCtx context.Context, m ent.Mutation) (ent.Value, error) {
				if !bumped && m.Op().Is(ent.OpUpdate) {
					sm, ok := m.(*ent.SettingMutation)
					if ok {
						bumped = true
						// 用同一事务 client 真实修改行让 revision 从 1 变为 2。
						if err := sm.Client().Setting.Update().
							Where(setting.KeyEQ(subscriptionSettingKey)).
							SetValue(map[string]any{"flag_emoji": false, "manual_prefix": "concurrent"}).
							AddRevision(1).
							Exec(mCtx); err != nil {
							return nil, err
						}
					}
				}
				return next.Mutate(mCtx, m)
			})
		})

		_, err := s.subscriptionSettings(ctx)
		if err == nil {
			t.Fatal("expected conflict error when subscriptionSettingKey revision changed concurrently")
		}
		if !bumped {
			t.Fatal("expected concurrent bump hook to trigger")
		}
	})
}

// TestC11TaskAlertExpiry 验证 taskAlertTTL 登记的键过期后自动从 notices 与 taskRecovered 清除，且未过期键不受影响。
func TestC11TaskAlertExpiry(t *testing.T) {
	var tl taskLog
	key := "certificate-alert-delivery"
	ttl := taskAlertTTL[key]
	if ttl <= 0 {
		t.Fatalf("expected positive taskAlertTTL for %s, got %v", key, ttl)
	}
	tl.note(key, errors.New("smtp temporary failure"))
	if len(tl.notices()) != 1 {
		t.Fatalf("expected active notice right after failure, got %+v", tl.notices())
	}

	// 将 updated 拨到超过 TTL 之前，触发 prune。
	tl.mu.Lock()
	f := tl.failing[key]
	f.since = time.Now().Add(-ttl - time.Minute)
	f.updated = time.Now().Add(-ttl - time.Minute)
	tl.failing[key] = f
	tl.mu.Unlock()

	if notices := tl.notices(); len(notices) != 0 {
		t.Fatalf("expected expired TTL notice cleared, got %+v", notices)
	}
	// 没有 TTL 的键（有显式恢复点的周期/按需任务）不会凭时间误清。
	persistentKey := "driver-read"
	tl.note(persistentKey, errors.New("db down"))
	tl.mu.Lock()
	pf := tl.failing[persistentKey]
	pf.since = time.Now().Add(-48 * time.Hour)
	pf.updated = time.Now().Add(-48 * time.Hour)
	tl.failing[persistentKey] = pf
	tl.mu.Unlock()
	if notices := tl.notices(); len(notices) != 1 {
		t.Fatalf("expected non-TTL notice retained until recovery, got %+v", notices)
	}
	tl.note(persistentKey, nil)
	if notices := tl.notices(); len(notices) != 0 {
		t.Fatalf("expected non-TTL notice cleared on recovery, got %+v", notices)
	}
}

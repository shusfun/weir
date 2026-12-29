package center

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
)

type c16FaultKV struct {
	store.KV
	failSetPrefix atomic.Value // string
	failKeysPage  atomic.Bool
	stallCursor   atomic.Bool
}

func (k *c16FaultKV) Set(ctx context.Context, key, val string, ttl time.Duration) error {
	if p, _ := k.failSetPrefix.Load().(string); p != "" && strings.HasPrefix(key, p) {
		return errors.New("sentinel-kv-set-boom")
	}
	return k.KV.Set(ctx, key, val, ttl)
}

func (k *c16FaultKV) KeysPage(ctx context.Context, prefix, cursor string, limit int) ([]string, string, error) {
	if k.failKeysPage.Load() {
		return nil, "", errors.New("sentinel-kv-scan-boom")
	}
	if k.stallCursor.Load() && cursor != "" {
		return nil, cursor, nil
	}
	if k.stallCursor.Load() && cursor == "" {
		return nil, "stuck-cursor", nil
	}
	return k.KV.KeysPage(ctx, prefix, cursor, limit)
}

func TestC16ResolveObjectDBErrorReturns503(t *testing.T) {
	s, admin := newInstalledServer(t)
	dbErr := errors.New("sentinel-resolve-object-db-boom")
	var injectErr atomic.Bool
	s.Store.Ent.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if injectErr.Load() && calledFrom("resolveObject") {
				return nil, dbErr
			}
			return next.Query(ctx, q)
		})
	}))

	cases := []struct {
		typ string
		key string
	}{
		{"account_plan", "999999"},
		{"access_code", "999999"},
		{"proxy_group", "999999:1"},
		{"client_device", "999999"},
		{"gate", "999999"},
		{"exit", "999999"},
		{"route", "999999"},
		{"edge_pool", "999999"},
		{"node", "999999"},
		{"user", "999999"},
		{"link", "999999"},
		{"chain", "999999"},
		{"source", "999999"},
		{"profile", "999999"},
		{"cert", "999999"},
		{"audit", "999999"},
		{"page", "nonexistent-page"},
	}

	// 正常 NotFound 仍应返回 404 object_not_found。
	for _, tc := range cases {
		rec := admin.do(http.MethodGet, "/api/v1/admin/objects/"+tc.typ+"/"+tc.key, nil, nil)
		if rec.Code != http.StatusNotFound || errorCodeOf(t, rec) != "object_not_found" {
			t.Fatalf("not found %s/%s = %d %s, want 404 object_not_found", tc.typ, tc.key, rec.Code, rec.Body.String())
		}
	}

	// 非 NotFound DB 读错必须返回 503 query_failed，不能折成 404 object_not_found。
	injectErr.Store(true)
	for _, tc := range cases {
		t.Run("db_err_"+tc.typ, func(t *testing.T) {
			rec := admin.do(http.MethodGet, "/api/v1/admin/objects/"+tc.typ+"/"+tc.key, nil, nil)
			if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "query_failed" {
				t.Fatalf("%s/%s = %d %s, want 503 query_failed", tc.typ, tc.key, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), dbErr.Error()) {
				t.Fatalf("%s/%s leaked raw db error: %s", tc.typ, tc.key, rec.Body.String())
			}
		})
	}
	injectErr.Store(false)

	// proxy_group 的 loadPolicy(u) 损坏 JSON 也应返回 503 query_failed。
	t.Run("proxy_group_corrupt_policy", func(t *testing.T) {
		ctx := t.Context()
		adminID := int(mustJSON(t, admin, http.MethodGet, "/api/v1/me", nil, http.StatusOK)["id"].(float64))
		if err := s.Store.Ent.User.UpdateOneID(adminID).SetProxyPolicy(map[string]any{"groups": "not-an-array"}).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		rec := admin.do(http.MethodGet, fmt.Sprintf("/api/v1/admin/objects/proxy_group/%d:1", adminID), nil, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "query_failed" {
			t.Fatalf("proxy_group corrupt policy = %d %s, want 503 query_failed", rec.Code, rec.Body.String())
		}
	})
}

func TestC16CheckExitPolicyTypeDBErrorReturns503(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	nRes := mustJSON(t, admin, http.MethodPost, "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "C16-PolicyType-Node",
	}, http.StatusOK)
	nid := int(nRes["id"].(float64))

	ex, err := s.Store.Ent.Exit.Create().
		SetGateID(gid).
		SetKind("socks5").
		SetTag("c16-policy").
		SetPolicyType("vless-reality").
		SetEnabled(true).
		SetAddress("198.51.100.10").
		SetPort(1080).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var mode atomic.Int32 // 0=normal, 1=db error, 2=not found
	dbErr := errors.New("sentinel-exit-policy-node-db-boom")
	s.Store.Ent.Node.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if calledFrom("checkExitPolicyType") {
				switch mode.Load() {
				case 1:
					return nil, dbErr
				case 2:
					return nil, &ent.NotFoundError{}
				}
			}
			return next.Query(ctx, q)
		})
	}))

	// DB 读失败必须返回 503，而不是 422/403 exit_not_allowed，且不得泄露原始错误。
	mode.Store(1)
	rec := admin.do(http.MethodPatch, fmt.Sprintf("/api/v1/admin/nodes/%d", nid), map[string]any{"exit_id": ex.ID}, nil)
	if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "query_failed" {
		t.Fatalf("PATCH /nodes/%d on node DB err = %d %s, want 503 query_failed", nid, rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), dbErr.Error()) {
		t.Fatalf("leaked raw db error: %s", rec.Body.String())
	}

	// checkExitPolicyType 直接调用也必须保留原始错误供 errors.Is 判断。
	if err := s.checkExitPolicyType(ctx, nid, "vless-reality"); !errors.Is(err, dbErr) {
		t.Fatalf("checkExitPolicyType err = %v, want errors.Is(err, dbErr)", err)
	}

	// Node NotFound 仍应返回 exit_not_allowed（422）。
	mode.Store(2)
	rec = admin.do(http.MethodPatch, fmt.Sprintf("/api/v1/admin/nodes/%d", nid), map[string]any{"exit_id": ex.ID}, nil)
	if rec.Code != http.StatusUnprocessableEntity || errorCodeOf(t, rec) != "exit_not_allowed" {
		t.Fatalf("PATCH /nodes/%d on node NotFound = %d %s, want 422 exit_not_allowed", nid, rec.Code, rec.Body.String())
	}
}

func TestC16AutoBlockCorruptOverflowAndPersistFailure(t *testing.T) {
	t.Run("overflow_keeps_alert_until_scan_empty", func(t *testing.T) {
		ctx := t.Context()
		s, _ := newInstalledServer(t)
		keys := make([]string, 129)
		for i := range keys {
			keys[i] = autoBlockPrefix + digest(fmt.Sprintf("198.51.%d.%d", i/250, (i%250)+1))
			_ = s.preserveCorruptAutoBlockIndex(ctx, "upsert", keys[i], "{bad", errors.New("bad json"))
		}
		s.autoBlockCorrupt.Lock()
		overflow := s.autoBlockCorrupt.overflow
		s.autoBlockCorrupt.Unlock()
		if !overflow {
			t.Fatal("expected overflow=true after 129 corrupt keys")
		}
		// 清掉前 128 个内存键，但第 129 个标记仍在 KV 中。
		for i := 0; i < 128; i++ {
			s.clearCorruptAutoBlockKey(ctx, keys[i])
		}
		if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
			t.Fatal("alert cleared while 129th corrupt marker remains in KV")
		}
		s.autoBlockCorrupt.Lock()
		overflow = s.autoBlockCorrupt.overflow
		s.autoBlockCorrupt.Unlock()
		if !overflow {
			t.Fatal("overflow cleared while 129th corrupt marker remains in KV")
		}
		// 清掉第 129 个标记后，完整扫描确认为空才允许清告警和 overflow。
		s.clearCorruptAutoBlockKey(ctx, keys[128])
		if msg, failing := hasTaskFailure(s, "auto-block-index"); failing {
			t.Fatalf("expected alert cleared after all 129 markers gone, still failing: %q", msg)
		}
		s.autoBlockCorrupt.Lock()
		overflow = s.autoBlockCorrupt.overflow
		s.autoBlockCorrupt.Unlock()
		if overflow {
			t.Fatal("expected overflow=false after clean full scan")
		}
	})

	t.Run("kv_set_failure_keeps_alert_after_clear", func(t *testing.T) {
		ctx := t.Context()
		s, _ := newInstalledServer(t)
		fkv := &c16FaultKV{KV: s.Store.KV}
		origKV := s.Store.KV
		s.Store.KV = fkv
		t.Cleanup(func() { s.Store.KV = origKV })

		fkv.failSetPrefix.Store(autoBlockCorruptMarkerPrefix)
		keyA := autoBlockPrefix + digest("198.51.100.77")
		_ = s.preserveCorruptAutoBlockIndex(ctx, "upsert", keyA, "{bad", errors.New("bad json"))
		fkv.failSetPrefix.Store("")

		// 即使内存键被清除且 KV 中查不到该 marker（因当初 Set 失败），告警仍须保持。
		s.clearCorruptAutoBlockKey(ctx, keyA)
		if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
			t.Fatal("alert cleared after KV.Set failure on corrupt marker")
		}
	})

	t.Run("scan_failure_and_stalled_cursor_keep_alert", func(t *testing.T) {
		ctx := t.Context()
		s, _ := newInstalledServer(t)
		fkv := &c16FaultKV{KV: s.Store.KV}
		origKV := s.Store.KV
		s.Store.KV = fkv
		t.Cleanup(func() { s.Store.KV = origKV })

		keyA := autoBlockPrefix + digest("198.51.100.88")
		_ = s.preserveCorruptAutoBlockIndex(ctx, "upsert", keyA, "{bad", errors.New("bad json"))

		fkv.failKeysPage.Store(true)
		s.clearCorruptAutoBlockKey(ctx, keyA)
		if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
			t.Fatal("alert cleared when KeysPage scan failed")
		}
		fkv.failKeysPage.Store(false)

		fkv.stallCursor.Store(true)
		s.clearCorruptAutoBlockKey(ctx, keyA)
		if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
			t.Fatal("alert cleared when KeysPage cursor stalled")
		}
		fkv.stallCursor.Store(false)

		// 扫描恢复且确认为空后应能清告警。
		s.clearCorruptAutoBlockKey(ctx, keyA)
		if msg, failing := hasTaskFailure(s, "auto-block-index"); failing {
			t.Fatalf("expected alert cleared after scan succeeded empty, still failing: %q", msg)
		}
	})
}

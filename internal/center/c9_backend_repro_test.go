package center

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

type c9DelFaultKV struct {
	store.KV
	delErrKey string
	delErr    error
}

func (k *c9DelFaultKV) Del(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		if k.delErrKey != "" && key == k.delErrKey {
			return k.delErr
		}
	}
	return k.KV.Del(ctx, keys...)
}

func TestMigrateSourceRefreshHoursPropagatesDBErrorAndUsesTx(t *testing.T) {
	ctx := t.Context()

	t.Run("query_error_propagates_and_returns_503", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		dbErr := errors.New("setting query failed")
		failNotify := true
		var queries int
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failNotify {
					queries++
					// 奇数次为 subscriptionSettingKey（返回 NotFound），偶数次为 migrateSourceRefreshHours 中的 notifyKey。
					if queries%2 == 0 {
						return nil, dbErr
					}
				}
				return next.Query(ctx, q)
			})
		}))
		// 直接用 subscriptionSettings 触发 migrateSourceRefreshHours（subscriptionSettingKey 不存在时）
		_, err := s.subscriptionSettings(ctx)
		if !errors.Is(err, dbErr) {
			t.Fatalf("subscriptionSettings err = %v, want %v (queries=%d)", err, dbErr, queries)
		}
		if queries != 2 {
			t.Fatalf("queries = %d, want 2", queries)
		}
		queries = 0
		rec := admin.do("GET", "/api/v1/admin/subscriptions/settings", nil, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET settings status = %d body=%s, want 503", rec.Code, rec.Body.String())
		}
		failNotify = false
	})

	t.Run("disguised_propagates_db_error_instead_of_false", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		dbErr := errors.New("disguise setting query failed")
		var queries int
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				queries++
				return nil, dbErr
			})
		}))
		rec := admin.do(http.MethodGet, "/api/v1/sub-info/nonexistent-token", nil, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("sub-info status on settings DB error = %d body=%s, want 503 (queries=%d)", rec.Code, rec.Body.String(), queries)
		}
		if !strings.Contains(rec.Body.String(), "subscription_unavailable") {
			t.Fatalf("sub-info body = %s, want error code subscription_unavailable", rec.Body.String())
		}
		if queries == 0 {
			t.Fatalf("expected Setting query interceptor to fire")
		}
	})

	t.Run("two_step_migration_rolls_back_on_second_write_error", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		if _, err := s.Store.Ent.Setting.Create().SetKey(notifyKey).SetValue(map[string]any{"source_refresh_hours": 6}).Save(ctx); err != nil {
			t.Fatal(err)
		}
		updateErr := errors.New("notify update boom")
		s.Store.Ent.Setting.Use(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				if m.Op().Is(ent.OpUpdate) {
					return nil, updateErr
				}
				return next.Mutate(ctx, m)
			})
		})
		if _, err := s.subscriptionSettings(ctx); !errors.Is(err, updateErr) {
			t.Fatalf("subscriptionSettings err = %v, want %v", err, updateErr)
		}
		exists, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(subscriptionSettingKey)).Exist(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatalf("subscriptionSettingKey persisted even though second write failed; migration was not transactional")
		}
	})
}

func TestAutoBlockCorruptBackupUniqueAndCapped(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	key := autoBlockPrefix + "test-ip-digest"
	for i := 0; i < 5; i++ {
		err := s.preserveCorruptAutoBlockIndex(ctx, "upsert", key, fmt.Sprintf("raw-%d", i), errors.New("bad json"))
		if err == nil || !strings.Contains(err.Error(), "bad json") {
			t.Fatalf("preserveCorruptAutoBlockIndex[%d] err = %v, want wrapped bad json", i, err)
		}
	}
	keys, err := s.Store.KV.Keys(ctx, key+":corrupt:", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 {
		t.Fatalf("corrupt backup count = %d (keys=%v), want 3", len(keys), keys)
	}
	sort.Strings(keys)
	var vals []string
	for _, k := range keys {
		v, ok, err := s.Store.KV.Get(ctx, k)
		if err != nil || !ok {
			t.Fatalf("get backup %s: ok=%v err=%v", k, ok, err)
		}
		vals = append(vals, v)
	}
	want := []string{"raw-2", "raw-3", "raw-4"}
	if strings.Join(vals, ",") != strings.Join(want, ",") {
		t.Fatalf("retained backup values = %v, want %v", vals, want)
	}
}

func TestClaimOpsDraftSurfacesUnreadableDrafts(t *testing.T) {
	ctx := t.Context()

	t.Run("unreadable_without_match_returns_error_and_notes_task", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		if err := s.Store.KV.Set(ctx, draftPrefix+"corrupt-draft-1", "{not-json", time.Hour); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		t.Cleanup(func() { slog.SetDefault(orig) })

		d, err := s.claimOpsDraft(ctx, &opsRecord{ID: "ops-unreadable-1", GateID: 1, Origin: "health", TraceID: "tr-1"}, time.Now().UTC().Add(-time.Minute))
		if err == nil || d != nil {
			t.Fatalf("expected error when unreadable drafts exist and no match found, got draft=%+v err=%v", d, err)
		}
		if !strings.Contains(err.Error(), "草稿读取失败，结果未知") {
			t.Fatalf("err = %q, want substring %q", err.Error(), "草稿读取失败，结果未知")
		}
		if _, failing := hasTaskFailure(s, "ops-record-read"); !failing {
			t.Fatalf("expected ops-record-read task failure")
		}
	})

	t.Run("clean_no_match_returns_nil_without_failure", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		s.tasks.note("ops-record-read", errors.New("stale read failure"))
		d, err := s.claimOpsDraft(ctx, &opsRecord{ID: "ops-clean-1", GateID: 1, Origin: "health", TraceID: "tr-2"}, time.Now().UTC().Add(-time.Minute))
		if err != nil || d != nil {
			t.Fatalf("expected (nil, nil), got draft=%+v err=%v", d, err)
		}
		if msg, failing := hasTaskFailure(s, "ops-record-read"); failing {
			t.Fatalf("expected ops-record-read recovered, still failing: %q", msg)
		}
	})
}

func TestExecuteDraftVersionReadFailureNotStale(t *testing.T) {
	ctx := t.Context()

	t.Run("ai_profile_read_failure_returns_503", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		sentinel := errors.New("ai profile revision failed")
		s.hooks.faultHook = func(site string) error {
			if site == "aiProfileRevision" {
				return sentinel
			}
			return nil
		}
		d := &Draft{
			ID:        "draft-ver-ai-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"ai-profile": "rev-1"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		_, err := s.executeDraft(ctx, d, nil, draftExecOptions{})
		var de *draftExecError
		if !errors.As(err, &de) {
			t.Fatalf("err = %v, want *draftExecError", err)
		}
		if de.Status != 503 || de.Code != "draft_version_unavailable" || de.Stage != "stale" {
			t.Fatalf("got status=%d code=%q stage=%q msg=%q, want 503 draft_version_unavailable stale", de.Status, de.Code, de.Stage, de.Message)
		}
	})

	t.Run("driver_version_failure_returns_503", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		sentinel := errors.New("driver version hash failed")
		s.hooks.faultHook = func(site string) error {
			if site == "driverVersion" {
				return sentinel
			}
			return nil
		}
		d := &Draft{
			ID:        "draft-ver-drv-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"driver:sing-box": "v1"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		_, err := s.executeDraft(ctx, d, nil, draftExecOptions{})
		var de *draftExecError
		if !errors.As(err, &de) {
			t.Fatalf("err = %v, want *draftExecError", err)
		}
		if de.Status != 503 || de.Code != "draft_version_unavailable" || de.Stage != "stale" {
			t.Fatalf("got status=%d code=%q stage=%q msg=%q, want 503 draft_version_unavailable stale", de.Status, de.Code, de.Stage, de.Message)
		}
	})

	t.Run("genuine_version_mismatch_returns_409_draft_stale", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		d := &Draft{
			ID:        "draft-ver-stale",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"ai-profile": "outdated-rev"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		_, err := s.executeDraft(ctx, d, nil, draftExecOptions{})
		var de *draftExecError
		if !errors.As(err, &de) {
			t.Fatalf("err = %v, want *draftExecError", err)
		}
		if de.Status != 409 || de.Code != "draft_stale" {
			t.Fatalf("got status=%d code=%q, want 409 draft_stale", de.Status, de.Code)
		}
	})

	t.Run("http_apply_ai_profile_read_failure_returns_503", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.hooks.faultHook = func(site string) error {
			if site == "aiProfileRevision" {
				return errors.New("ai profile revision failed")
			}
			return nil
		}
		d := &Draft{
			ID:        "draft-http-ver-ai-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"ai-profile": "rev-1"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		rec := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
		status, body, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec, true)
		if status != http.StatusServiceUnavailable || !strings.Contains(string(body), "draft_version_unavailable") {
			t.Fatalf("apply status=%d body=%s, want 503 draft_version_unavailable", status, string(body))
		}
	})

	t.Run("protection_action_not_found_is_skipped", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		d := &Draft{
			ID:        "draft-prot-missing",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"protection-action:missing-id": "rev-1"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		rec := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
		status, body, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec, true)
		if status != http.StatusConflict || !strings.Contains(string(body), "draft_stale") {
			t.Fatalf("missing protection-action apply status=%d body=%s, want 409 draft_stale (not 503)", status, string(body))
		}
	})

	t.Run("protection_action_read_error_returns_503", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		s.Store.Ent.Resource.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				return nil, errors.New("resource query failed")
			})
		}))
		d := &Draft{
			ID:        "draft-prot-read-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"protection-action:pa-1": "rev-1"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		rec := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
		status, body, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec, true)
		if status != http.StatusServiceUnavailable || !strings.Contains(string(body), "draft_version_unavailable") {
			t.Fatalf("read error protection-action apply status=%d body=%s, want 503 draft_version_unavailable", status, string(body))
		}
	})

	t.Run("protection_action_decode_error_returns_503", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		if _, err := s.Store.Ent.Resource.Create().
			SetKind(protectionActionKind).
			SetKey("pa-bad-json").
			SetData(map[string]any{"unexpected_field": "bad"}).
			Save(ctx); err != nil {
			t.Fatal(err)
		}
		d := &Draft{
			ID:        "draft-prot-bad-json",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Versions:  map[string]string{"protection-action:pa-bad-json": "rev-1"},
			Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		rec := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
		status, body, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec, true)
		if status != http.StatusServiceUnavailable || !strings.Contains(string(body), "draft_version_unavailable") {
			t.Fatalf("decode error protection-action apply status=%d body=%s, want 503 draft_version_unavailable", status, string(body))
		}
	})
}

func TestReleaseDraftApplyingFailureLoggedAndNoted(t *testing.T) {
	ctx := t.Context()
	s, admin := newInstalledServer(t)
	d := &Draft{
		ID:        "draft-del-lock-fail",
		Origin:    DraftOriginAdminChat,
		Status:    "passed",
		CreatedAt: time.Now().UTC(),
		Versions:  map[string]string{"ai-profile": "mismatch-so-fast-fail"},
		Steps:     []DraftStep{{Action: "node.create", Title: "t", Args: map[string]any{}}},
	}
	if err := s.saveDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	origLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(origLog) })

	origKV := s.Store.KV
	key := draftApplying + d.ID
	s.Store.KV = &c9DelFaultKV{KV: origKV, delErrKey: key, delErr: errors.New("kv del boom token=secretval123")}
	t.Cleanup(func() { s.Store.KV = origKV })

	rec := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
	status, _, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec, true)
	if status != http.StatusConflict {
		t.Fatalf("apply status = %d body=%s, want 409", status, rec.Body.String())
	}
	if strings.Contains(buf.String(), "secretval123") {
		t.Fatalf("WARN log leaked secret: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), d.ID) {
		t.Fatalf("expected WARN log mentioning %s, got %q", d.ID, buf.String())
	}
	if msg, failing := hasTaskFailure(s, "draft-lock-release"); !failing || strings.Contains(msg, "secretval123") {
		t.Fatalf("expected redacted draft-lock-release failure, got failing=%v msg=%q", failing, msg)
	}
	if label, ok := taskLabels["draft-lock-release"]; !ok || strings.TrimSpace(label) == "" {
		t.Fatalf("taskLabels missing draft-lock-release")
	}

	// Restore KV Del and clear lock manually, then re-apply to confirm recovery.
	s.Store.KV = origKV
	if err := origKV.Del(ctx, key); err != nil {
		t.Fatal(err)
	}
	rec2 := admin.do(http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", map[string]any{}, nil)
	status2, body2, _, _ := settleActionJob(t, admin, http.MethodPost, "/api/v1/admin/ai/drafts/"+d.ID+"/apply", rec2, true)
	if status2 != http.StatusConflict || !strings.Contains(string(body2), "draft_stale") {
		t.Fatalf("second apply status=%d body=%s, want 409 draft_stale", status2, string(body2))
	}
	if msg, failing := hasTaskFailure(s, "draft-lock-release"); failing {
		t.Fatalf("expected draft-lock-release to recover after successful Del, still failing: %q", msg)
	}
}

func TestCapabilityDisplayUnknownRefAndError(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	p := newPlanCtx("")

	var buf bytes.Buffer
	origLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(origLog) })

	gotMember := s.display(ctx, p, Param{Key: "members", Kind: "members"}, []any{
		map[string]any{"kind": "unknown_kind", "id": 1},
		map[string]any{"kind": "source", "id": 999999},
	})
	if !strings.Contains(gotMember, "未知引用") {
		t.Fatalf("members display = %q, want substring %q", gotMember, "未知引用")
	}
	gotRef := s.display(ctx, p, Param{Key: "node_id", Kind: "ref", Ref: "node"}, float64(999999))
	if !strings.Contains(gotRef, "未知引用") {
		t.Fatalf("ref display = %q, want substring %q", gotRef, "未知引用")
	}
	gotRefs := s.display(ctx, p, Param{Key: "node_ids", Kind: "refs", Ref: "node"}, []any{float64(999999)})
	if !strings.Contains(gotRefs, "未知引用") {
		t.Fatalf("refs display = %q, want substring %q", gotRefs, "未知引用")
	}
	if !strings.Contains(buf.String(), "WARN") {
		t.Fatalf("expected WARN log for unknown/failed capability reference, got %q", buf.String())
	}
}

// findHTTPTestImports 仅扫描单个非测试 Go 源文件是否导入 net/http/httptest。
func findHTTPTestImports(fset *token.FileSet, filename string, src any) ([]string, error) {
	f, err := parser.ParseFile(fset, filename, src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var offenders []string
	for _, imp := range f.Imports {
		if strings.Trim(imp.Path.Value, `"`) == "net/http/httptest" {
			offenders = append(offenders, filename)
			break
		}
	}
	return offenders, nil
}

// findHTTPTestImportsInDir 递归扫描 root 下所有非测试 *.go 文件（跳过 ent、node_modules、static）是否导入 net/http/httptest。
func findHTTPTestImportsInDir(root string) ([]string, error) {
	fset := token.NewFileSet()
	var offenders []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case "ent", "node_modules", "static":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		found, err := findHTTPTestImports(fset, path, nil)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		offenders = append(offenders, found...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(offenders)
	return offenders, nil
}

// TestNoHTTPTestInCenterProduction 递归扫描 internal/center 及其子包下所有非测试 *.go 文件（跳过 ent 等生成目录）。
func TestNoHTTPTestInCenterProduction(t *testing.T) {
	offenders, err := findHTTPTestImportsInDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Fatalf("production files in internal/center import net/http/httptest: %v", offenders)
	}
}

func TestNoHTTPTestInCenterProductionSelfTest(t *testing.T) {
	fset := token.NewFileSet()
	if got, err := findHTTPTestImports(fset, "bad_direct.go", `package center; import "net/http/httptest"`); err != nil || len(got) != 1 {
		t.Fatalf("expected direct httptest import caught, got=%v err=%v", got, err)
	}
	if got, err := findHTTPTestImports(fset, "bad_alias.go", `package center; import ht "net/http/httptest"`); err != nil || len(got) != 1 {
		t.Fatalf("expected aliased httptest import caught, got=%v err=%v", got, err)
	}
	if got, err := findHTTPTestImports(fset, "good.go", `package center; import "net/http"`); err != nil || len(got) != 0 {
		t.Fatalf("unexpected violation for net/http: got=%v err=%v", got, err)
	}
	dir := t.TempDir()
	for rel, content := range map[string]string{
		"sub/bad.go":      `package sub; import "net/http/httptest"`,
		"sub/bad_test.go": `package sub; import "net/http/httptest"`,
		"ent/gen.go":      `package ent; import "net/http/httptest"`,
		"sub/good.go":     `package sub; import "net/http"`,
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := findHTTPTestImportsInDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "sub", "bad.go")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("subpackage scan got=%v, want [%s]", got, want)
	}
}

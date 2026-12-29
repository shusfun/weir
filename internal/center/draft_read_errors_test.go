package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store"
)

type draftReadErrKV struct {
	store.KV
	errKey string
	err    error
}

func (k *draftReadErrKV) Get(ctx context.Context, key string) (string, bool, error) {
	if key == k.errKey {
		return "", false, k.err
	}
	return k.KV.Get(ctx, key)
}

func TestDraftReadErrorsPreserved(t *testing.T) {
	ctx := t.Context()
	sentinel := errors.New("kv draft read timeout")

	t.Run("pendingDrafts_records_warn_and_task_failure", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		now := time.Now().UTC()
		good := &Draft{
			ID:        "draft-good-1",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: now,
			Steps:     []DraftStep{{Action: "node.create", Title: "good"}},
		}
		if err := s.saveDraft(ctx, good); err != nil {
			t.Fatal(err)
		}
		// 写入一个触发 KV 读错误的草稿键。
		if err := s.Store.KV.Set(ctx, draftPrefix+"draft-bad-1", "{}", time.Hour); err != nil {
			t.Fatal(err)
		}
		origKV := s.Store.KV
		s.Store.KV = &draftReadErrKV{KV: origKV, errKey: draftPrefix + "draft-bad-1", err: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		var buf bytes.Buffer
		origLogger := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(origLogger) })

		list, _, err := s.pendingDrafts(ctx)
		if err != nil {
			t.Fatalf("pendingDrafts returned error on single bad key: %v", err)
		}
		if len(list) != 1 || list[0].ID != good.ID {
			t.Fatalf("pendingDrafts = %+v, want only %s", list, good.ID)
		}
		if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "draft-bad-1") {
			t.Fatalf("expected WARN log mentioning draft-bad-1, got %q", buf.String())
		}
		if msg, ok := hasTaskFailure(s, "draft-read"); !ok || !strings.Contains(msg, sentinel.Error()) {
			t.Fatalf("expected task draft-read failure with %q, got ok=%v msg=%q", sentinel.Error(), ok, msg)
		}
	})

	t.Run("http_handlers_return_503_draft_unavailable_on_read_error", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		origKV := s.Store.KV
		s.Store.KV = &draftReadErrKV{KV: origKV, errKey: draftPrefix + "err-id", err: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		assertCode := func(name string, method string, id string, handler func(*gin.Context), wantStatus int, wantCode string) {
			t.Helper()
			rec := httptest.NewRecorder()
			gc, _ := gin.CreateTestContext(rec)
			gc.Params = gin.Params{{Key: "id", Value: id}}
			gc.Request = httptest.NewRequest(method, "/api/v1/admin/ai/drafts/"+id, nil).WithContext(ctx)
			handler(gc)
			if rec.Code != wantStatus {
				t.Fatalf("%s(%s): status=%d body=%s, want %d", name, id, rec.Code, rec.Body.String(), wantStatus)
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("%s(%s): unmarshal body=%s: %v", name, id, rec.Body.String(), err)
			}
			if body.Error.Code != wantCode {
				t.Fatalf("%s(%s): code=%q, want %q (body=%s)", name, id, body.Error.Code, wantCode, rec.Body.String())
			}
		}

		assertCode("getDraft", http.MethodGet, "err-id", s.getDraft, 503, "draft_unavailable")
		assertCode("discardDraft", http.MethodDelete, "err-id", s.discardDraft, 503, "draft_unavailable")
		assertCode("applyDraft", http.MethodPost, "err-id", s.applyDraft, 503, "draft_unavailable")

		assertCode("getDraft", http.MethodGet, "missing-id", s.getDraft, 404, "draft_not_found")
		assertCode("discardDraft", http.MethodDelete, "missing-id", s.discardDraft, 404, "draft_not_found")
		assertCode("applyDraft", http.MethodPost, "missing-id", s.applyDraft, 404, "draft_not_found")
	})

	t.Run("draft_results_distinguishes_read_error_from_expired", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		now := time.Now().UTC()
		pendingMissing := draftResult{ID: "res-missing", Drawer: drawerA, Titles: []string{"missing"}, Status: draftPending, At: now}
		pendingErr := draftResult{ID: "res-err", Drawer: drawerA, Titles: []string{"err"}, Status: draftPending, At: now.Add(-time.Second)}
		for _, r := range []draftResult{pendingMissing, pendingErr} {
			b, _ := json.Marshal(r)
			if err := s.Store.KV.Set(ctx, draftResultPrefix+r.ID, string(b), time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		origKV := s.Store.KV
		s.Store.KV = &draftReadErrKV{KV: origKV, errKey: draftPrefix + "res-err", err: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		items := s.draftsForModel(ctx, drawerA)
		byID := map[string]map[string]any{}
		for _, item := range items {
			byID[item["draft"].(string)] = item
		}
		if got := byID["res-missing"]["status"]; got != draftExpired {
			t.Fatalf("missing draft status = %v, want %q", got, draftExpired)
		}
		errItem := byID["res-err"]
		if errItem["status"] != draftUnknown {
			t.Fatalf("read-error draft status = %v, want %q (item=%+v)", errItem["status"], draftUnknown, errItem)
		}
		if reason, _ := errItem["reason"].(string); !strings.Contains(reason, sentinel.Error()) {
			t.Fatalf("read-error draft reason = %q, want substring %q", reason, sentinel.Error())
		}

		// withdrawDraft: 缺键返回过期提示，读错误返回真实原因而非过期提示。
		if err := s.withdrawDraft(ctx, "res-missing"); err == nil || !strings.Contains(err.Error(), "没有这份草稿") {
			t.Fatalf("withdrawDraft missing err = %v, want 没有这份草稿", err)
		}
		if err := s.withdrawDraft(ctx, "res-err"); err == nil || strings.Contains(err.Error(), "没有这份草稿") || !strings.Contains(err.Error(), sentinel.Error()) {
			t.Fatalf("withdrawDraft read-error err = %v, want real error %q", err, sentinel.Error())
		}
	})
}

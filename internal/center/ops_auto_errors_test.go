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

type opsErrKV struct {
	store.KV
	getErrKey     string
	getErr        error
	keysErrPrefix string
	keysErr       error
}

func (k *opsErrKV) Get(ctx context.Context, key string) (string, bool, error) {
	if k.getErrKey != "" && key == k.getErrKey {
		return "", false, k.getErr
	}
	return k.KV.Get(ctx, key)
}

func (k *opsErrKV) Keys(ctx context.Context, prefix string, limit int) ([]string, error) {
	if k.keysErrPrefix != "" && prefix == k.keysErrPrefix {
		return nil, k.keysErr
	}
	return k.KV.Keys(ctx, prefix, limit)
}

func hasTaskFailure(s *Server, task string) (string, bool) {
	s.tasks.mu.Lock()
	defer s.tasks.mu.Unlock()
	f, ok := s.tasks.failing[task]
	return f.msg, ok
}

func TestOpsAutoSwallowedErrorsLoggedAndNoted(t *testing.T) {
	ctx := t.Context()

	t.Run("mark_ops_record_kv_get_error", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(orig) })

		origKV := s.Store.KV
		s.Store.KV = &opsErrKV{KV: origKV, getErrKey: opsRecordPrefix + "rec-get-err", getErr: errors.New("kv read boom")}
		t.Cleanup(func() { s.Store.KV = origKV })

		s.markOpsRecord(ctx, &Draft{ID: "d1", OpsRecord: "rec-get-err"}, "unknown", "x")
		if msg, ok := hasTaskFailure(s, "ops-record-read"); !ok || !strings.Contains(msg, "kv read boom") {
			t.Fatalf("expected task ops-record-read failure, got ok=%v msg=%q", ok, msg)
		}
		if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "read ops record for mark failed") {
			t.Fatalf("expected WARN log, got %q", buf.String())
		}
	})

	t.Run("mark_ops_record_not_found_is_debug_only", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(orig) })

		s.markOpsRecord(ctx, &Draft{ID: "d1", OpsRecord: "nonexistent"}, "unknown", "x")
		if msg, ok := hasTaskFailure(s, "ops-record-read"); ok {
			t.Fatalf("not found must not note task failure, got %q", msg)
		}
		if strings.Contains(buf.String(), "WARN") {
			t.Fatalf("not found must not log WARN, got %q", buf.String())
		}
		if !strings.Contains(buf.String(), "DEBUG") {
			t.Fatalf("expected DEBUG log for not found, got %q", buf.String())
		}
	})

	t.Run("mark_ops_record_corrupt_json", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(orig) })

		if err := s.Store.KV.Set(ctx, opsRecordPrefix+"rec-bad", "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		s.markOpsRecord(ctx, &Draft{ID: "d1", OpsRecord: "rec-bad"}, "unknown", "x")
		if _, ok := hasTaskFailure(s, "ops-record-read"); !ok {
			t.Fatal("expected task ops-record-read failure for corrupt JSON")
		}
		if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "decode ops record for mark failed") {
			t.Fatalf("expected WARN log, got %q", buf.String())
		}
	})

	t.Run("claim_ops_draft_pending_drafts_error", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(orig) })

		origKV := s.Store.KV
		s.Store.KV = &opsErrKV{KV: origKV, keysErrPrefix: draftPrefix, keysErr: errors.New("draft keys boom")}
		t.Cleanup(func() { s.Store.KV = origKV })

		got, err := s.claimOpsDraft(ctx, &opsRecord{ID: "rec-1", GateID: 1, Origin: "health"}, time.Now().UTC().Add(-time.Minute))
		if err == nil || got != nil {
			t.Fatalf("expected nil draft and error on pendingDrafts error, got draft=%+v err=%v", got, err)
		}
		if _, ok := hasTaskFailure(s, "ops-record-read"); !ok {
			t.Fatal("expected task ops-record-read failure for claimOpsDraft")
		}
		if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "list pending drafts for ops claim failed") {
			t.Fatalf("expected WARN log, got %q", buf.String())
		}
	})

	t.Run("list_ops_records_skips_corrupt_with_warn_and_count", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(orig) })

		validRec := opsRecord{ID: "good-1", GateID: 1, Status: "not_needed", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		b, _ := json.Marshal(validRec)
		if err := s.Store.KV.Set(ctx, opsRecordPrefix+"good-1", string(b), time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := s.Store.KV.Set(ctx, opsRecordPrefix+"bad-1", "{corrupt", time.Minute); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops-records", nil).WithContext(ctx)
		s.listOpsRecords(gc)
		if rec.Code != 200 {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Items        []opsRecord `json:"items"`
			CorruptCount int         `json:"corrupt_count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.CorruptCount != 1 {
			t.Fatalf("corrupt_count = %d, want 1", body.CorruptCount)
		}
		if len(body.Items) != 1 || body.Items[0].ID != "good-1" {
			t.Fatalf("items = %+v, want only good-1", body.Items)
		}
		if _, ok := hasTaskFailure(s, "ops-record-read"); !ok {
			t.Fatal("expected task ops-record-read failure for corrupt record in listOpsRecords")
		}
		if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "corrupt_count=1") {
			t.Fatalf("expected WARN with corrupt_count=1, got %q", buf.String())
		}
	})

	t.Run("run_ops_auto_unmarshal_and_marshal_errors", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		g := pairFakeGate(t, admin)
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
		t.Cleanup(func() { slog.SetDefault(orig) })

		r := &opsRecord{ID: "rec-unmarshal", GateID: int(g.id), Origin: "health", Detail: "d", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		if _, err := s.buildOpsJudgePayload(ctx, r, "{bad-json"); err == nil {
			t.Fatal("buildOpsJudgePayload unmarshal must return error instead of falling back to empty object")
		}
		if _, ok := hasTaskFailure(s, "ops-record-read"); !ok {
			t.Fatal("expected task ops-record-read failure for unmarshal error")
		}
		if !strings.Contains(buf.String(), "unmarshal gate ops text failed") {
			t.Fatalf("expected unmarshal WARN log, got %q", buf.String())
		}

		// marshal 失败时 runOpsAuto 必须 finishOps("unknown", "整理采集结果失败：...") 并返回。
		s2, admin2 := newInstalledServer(t)
		g2 := pairFakeGate(t, admin2)
		// 开启 automaticAI 所需的 dsh + judge 设置（判断模型无需真连服务，因为会在 marshal 失败处提前返回）。
		saveVerifiedJudgeFixture(t, s2, admin2, map[string]any{"base_url": "http://127.0.0.1:1", "model": "observer"})
		mustJSON(t, admin2, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com", "auto_analyze": true}, 200)
		s2.hooks.faultHook = func(site string) error {
			if site == "ops_auto.marshal" {
				return errors.New("marshal boom")
			}
			return nil
		}
		buf.Reset()
		r2 := &opsRecord{ID: "rec-marshal", GateID: int(g2.id), Origin: "health", TraceID: "tr-marshal", Detail: "d", Status: "judging", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		s2.runOpsAuto(ctx, r2)
		got := loadOpsRecordForTest(t, s2, r2.ID)
		if got.Status != "unknown" || !strings.Contains(got.Reason, "整理采集结果失败：") {
			t.Fatalf("unexpected opsRecord after marshal failure: %+v", got)
		}
		if msg, ok := hasTaskFailure(s2, "ops-record-read"); !ok || !strings.Contains(msg, "marshal boom") {
			t.Fatalf("expected ops-record-read task failure with marshal boom, got ok=%v msg=%q", ok, msg)
		}
		if !strings.Contains(buf.String(), "marshal gate ops payload failed") {
			t.Fatalf("expected marshal WARN log, got %q", buf.String())
		}
	})
}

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
	"github.com/shusfun/weir/packages/dsh"
)

type opsSetErrKV struct {
	store.KV
	setErrPrefix string
	setErr       error
}

func (k *opsSetErrKV) Set(ctx context.Context, key, val string, ttl time.Duration) error {
	if k.setErrPrefix != "" && strings.HasPrefix(key, k.setErrPrefix) {
		return k.setErr
	}
	return k.KV.Set(ctx, key, val, ttl)
}

func TestOpsAutoNoSilentDowngrade(t *testing.T) {
	ctx := t.Context()

	t.Run("build_payload_unmarshal_error_returns_decode_error", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		g := pairFakeGate(t, admin)
		r := &opsRecord{ID: "rec-bad-ops", GateID: int(g.id), Origin: "health", TraceID: "tr-bad-ops", Detail: "d", Status: "judging", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}

		for _, bad := range []string{"{corrupt-ops-json", "null"} {
			if _, err := s.buildOpsJudgePayload(ctx, r, bad); !errors.Is(err, errOpsTextDecode) {
				t.Fatalf("buildOpsJudgePayload(%q) err = %v, want errors.Is errOpsTextDecode", bad, err)
			}
		}
		if _, ok := hasTaskFailure(s, "ops-record-read"); !ok {
			t.Fatal("expected task ops-record-read failure for decode error")
		}
	})

	t.Run("claim_draft_save_error_finishes_unknown_not_no_draft", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		g := pairFakeGate(t, admin)
		judgeSrv := opsJudgeSequence(t, "suspicious")
		saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": judgeSrv.URL, "model": "observer"})
		mustJSON(t, admin, "PUT", "/api/v1/admin/dsh/settings", map[string]any{"enabled": true, "domain": "dsh.example.com", "auto_analyze": true}, 200)

		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		t.Cleanup(func() { slog.SetDefault(orig) })

		r := &opsRecord{ID: "rec-save-fail", GateID: int(g.id), Origin: "health", TraceID: "tr-save-fail", Detail: "d", Status: "judging", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		origKV := s.Store.KV
		s.dsh.jobRunner = func(runCtx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
			d := &Draft{
				ID:        "draft-claim-fail",
				Origin:    DraftOriginAutoOptimize,
				GateID:    int(g.id),
				TraceID:   r.TraceID,
				Status:    "passed",
				CreatedAt: time.Now().UTC(),
			}
			if err := s.saveDraft(runCtx, d); err != nil {
				return dsh.JobResult{}, err
			}
			s.Store.KV = &opsSetErrKV{KV: origKV, setErrPrefix: draftPrefix, setErr: errors.New("draft save boom")}
			return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "submitted draft"}}, nil
		}
		t.Cleanup(func() { s.Store.KV = origKV })

		s.runOpsAuto(ctx, r)
		got := loadOpsRecordForTest(t, s, r.ID)
		if got.Status != "unknown" {
			t.Fatalf("expected status=unknown on saveDraft error (not no_draft), got %+v", got)
		}
		if msg, ok := hasTaskFailure(s, "ops-record-save"); !ok || !strings.Contains(msg, "draft save boom") {
			t.Fatalf("expected ops-record-save failure with draft save boom, got ok=%v msg=%q", ok, msg)
		}
		if !strings.Contains(buf.String(), "save claimed ops draft failed") {
			t.Fatalf("expected WARN log for saveDraft failure, got %q", buf.String())
		}
	})

	t.Run("list_ops_records_distinguishes_draft_error_from_expired", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		now := time.Now().UTC()

		recExpired := opsRecord{ID: "rec-expired", GateID: 1, Status: "pending", DraftID: "missing-draft", CreatedAt: now, UpdatedAt: now}
		recErr := opsRecord{ID: "rec-draft-err", GateID: 1, Status: "pending", DraftID: "err-draft", CreatedAt: now.Add(-time.Second), UpdatedAt: now}
		for _, r := range []opsRecord{recExpired, recErr} {
			b, _ := json.Marshal(r)
			if err := s.Store.KV.Set(ctx, opsRecordPrefix+r.ID, string(b), time.Minute); err != nil {
				t.Fatal(err)
			}
		}

		origKV := s.Store.KV
		s.Store.KV = &opsErrKV{KV: origKV, getErrKey: draftPrefix + "err-draft", getErr: errors.New("kv draft timeout")}
		t.Cleanup(func() { s.Store.KV = origKV })

		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops/records", nil).WithContext(ctx)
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
		byID := map[string]opsRecord{}
		for _, item := range body.Items {
			byID[item.ID] = item
		}
		if byID["rec-expired"].Status != "expired" {
			t.Fatalf("missing draft should be expired, got %+v", byID["rec-expired"])
		}
		if byID["rec-draft-err"].Status != "unknown" || !strings.Contains(byID["rec-draft-err"].Reason, "kv draft timeout") {
			t.Fatalf("loadDraft KV error should be unknown with reason, got %+v", byID["rec-draft-err"])
		}
		if msg, ok := hasTaskFailure(s, "ops-record-read"); !ok || !strings.Contains(msg, "kv draft timeout") {
			t.Fatalf("expected ops-record-read failure with kv draft timeout, got ok=%v msg=%q", ok, msg)
		}
	})
}

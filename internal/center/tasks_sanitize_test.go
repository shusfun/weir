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
)

func TestTaskLogNoteRedactsSecrets(t *testing.T) {
	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(orig) })

	tl := &taskLog{}
	tl.note("ops-record-read", errors.New("connect failed: password=supersecretval token=toksecretval path=/sub/abcdef1234567890abcd"))

	tl.mu.Lock()
	f, ok := tl.failing["ops-record-read"]
	tl.mu.Unlock()
	if !ok {
		t.Fatal("expected task failure to be recorded")
	}
	for _, secret := range []string{"supersecretval", "toksecretval", "abcdef1234567890abcd"} {
		if strings.Contains(f.msg, secret) {
			t.Errorf("failing.msg leaked secret %q: %q", secret, f.msg)
		}
		if strings.Contains(buf.String(), secret) {
			t.Errorf("slog output leaked secret %q: %q", secret, buf.String())
		}
	}
}

func TestTaskLogLabelsRegistered(t *testing.T) {
	wantKeys := []string{
		"ops-record-read",
		"ops-record-save",
		"auto-optimize-revoke-save",
		"auto-optimize-audit",
		"draft-read",
		"draft-audit",
		"ops-audit",
		"auto-block-index",
		"draft-lock-release",
	}
	for _, k := range wantKeys {
		label, ok := taskLabels[k]
		if !ok || strings.TrimSpace(label) == "" {
			t.Errorf("taskLabels missing non-empty label for %q", k)
		}
	}
}

func TestOpsRecordTasksRecoverOnSuccess(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	s.tasks.note("ops-record-read", errors.New("previous read error"))
	validRec := opsRecord{ID: "good-rec", GateID: 1, Status: "not_needed", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	b, _ := json.Marshal(validRec)
	if err := s.Store.KV.Set(ctx, opsRecordPrefix+"good-rec", string(b), time.Minute); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(rec)
	gc.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops/records", nil).WithContext(ctx)
	s.listOpsRecords(gc)
	if rec.Code != 200 {
		t.Fatalf("listOpsRecords status = %d body=%s", rec.Code, rec.Body.String())
	}
	if msg, failing := hasTaskFailure(s, "ops-record-read"); failing {
		t.Fatalf("expected ops-record-read to recover after clean listOpsRecords, still failing: %q", msg)
	}

	s.tasks.note("ops-record-save", errors.New("previous save error"))
	s.markOpsRecord(ctx, &Draft{ID: "d-recover", OpsRecord: "good-rec"}, "not_needed", "ok")
	if msg, failing := hasTaskFailure(s, "ops-record-save"); failing {
		t.Fatalf("expected ops-record-save to recover after successful markOpsRecord, still failing: %q", msg)
	}

	s.tasks.note("ops-record-save", errors.New("previous finish error"))
	s.finishOps(ctx, &validRec, "not_needed", "done")
	if msg, failing := hasTaskFailure(s, "ops-record-save"); failing {
		t.Fatalf("expected ops-record-save to recover after successful finishOps, still failing: %q", msg)
	}

	s.tasks.note("auto-optimize-audit", errors.New("previous audit error"))
	if err := s.auditAutoOptimize(ctx, "auto_optimize.test", "recover-1", "ok", nil); err != nil {
		t.Fatalf("auditAutoOptimize: %v", err)
	}
	if msg, failing := hasTaskFailure(s, "auto-optimize-audit"); failing {
		t.Fatalf("expected auto-optimize-audit to recover after successful auditAutoOptimize, still failing: %q", msg)
	}

	s.tasks.note("draft-read", errors.New("previous draft read error"))
	if _, _, err := s.pendingDrafts(ctx); err != nil {
		t.Fatalf("pendingDrafts: %v", err)
	}
	if msg, failing := hasTaskFailure(s, "draft-read"); failing {
		t.Fatalf("expected draft-read to recover after clean pendingDrafts, still failing: %q", msg)
	}

	s.tasks.note("auto-optimize-revoke-save", errors.New("previous revoke save error"))
	runID := "recover-revoke-save"
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: runID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
		Target: "gate:1", CreatedAt: time.Now().UTC(),
		Inverse: []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(context.Context, *gin.Context, *autoOptimizeRun) error { return nil }
	s.tasks.note("auto-optimize-audit", errors.New("previous revoke audit error"))
	revRec := httptest.NewRecorder()
	revCtx, _ := gin.CreateTestContext(revRec)
	revCtx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/auto-optimize/runs/"+runID+"/revoke", nil).WithContext(ctx)
	revCtx.Params = gin.Params{{Key: "id", Value: runID}}
	revCtx.Set("user_id", 1)
	s.postAutoOptimizeRunRevoke(revCtx)
	if revRec.Code != 200 {
		t.Fatalf("postAutoOptimizeRunRevoke status = %d body=%s", revRec.Code, revRec.Body.String())
	}
	if msg, failing := hasTaskFailure(s, "auto-optimize-revoke-save"); failing {
		t.Fatalf("expected auto-optimize-revoke-save to recover after successful revoke save, still failing: %q", msg)
	}
	if msg, failing := hasTaskFailure(s, "auto-optimize-audit"); failing {
		t.Fatalf("expected auto-optimize-audit to recover after successful revoke audit, still failing: %q", msg)
	}

	// Failure branch of revoke where saving revoke_failed succeeds must also clear auto-optimize-revoke-save.
	s.tasks.note("auto-optimize-revoke-save", errors.New("previous revoke fail save error"))
	failRunID := "recover-revoke-fail-save"
	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID: failRunID, Mode: autoOptimizeModeAuto, Status: autoOptimizeStatusApplied,
		Target: "gate:1", CreatedAt: time.Now().UTC(),
		Inverse: []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.autoOptimizeRevoke = func(context.Context, *gin.Context, *autoOptimizeRun) error {
		return errors.New("revoke failed expectedly")
	}
	revFailRec := httptest.NewRecorder()
	revFailCtx, _ := gin.CreateTestContext(revFailRec)
	revFailCtx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/auto-optimize/runs/"+failRunID+"/revoke", nil).WithContext(ctx)
	revFailCtx.Params = gin.Params{{Key: "id", Value: failRunID}}
	revFailCtx.Set("user_id", 1)
	s.postAutoOptimizeRunRevoke(revFailCtx)
	if revFailRec.Code != 422 {
		t.Fatalf("postAutoOptimizeRunRevoke fail branch status = %d body=%s", revFailRec.Code, revFailRec.Body.String())
	}
	if msg, failing := hasTaskFailure(s, "auto-optimize-revoke-save"); failing {
		t.Fatalf("expected auto-optimize-revoke-save to recover on revoke-failed save success, still failing: %q", msg)
	}
}

func TestAutoBlockIndexTaskLabelAndRecovery(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	label, ok := taskLabels["auto-block-index"]
	if !ok || strings.TrimSpace(label) == "" {
		t.Fatalf("taskLabels missing non-empty label for auto-block-index")
	}
	_ = s.preserveCorruptAutoBlockIndex(ctx, "upsert", autoBlockPrefix+digest("198.51.100.9"), "{bad", errors.New("corrupt"))
	if _, failing := hasTaskFailure(s, "auto-block-index"); !failing {
		t.Fatalf("expected auto-block-index failure after corrupt index")
	}
	foundNotice := false
	for _, n := range s.tasks.notices() {
		if strings.HasPrefix(n.ID, "task-failed:auto-block-index:") {
			foundNotice = true
			break
		}
	}
	if !foundNotice {
		t.Fatalf("expected auto-block-index notice in s.tasks.notices(), got %+v", s.tasks.notices())
	}
	if err := s.saveAutoBlockIndex(ctx, "198.51.100.9", []autoBlockIndexEntry{
		{ID: "blk-1", Automatic: true, Permanent: true},
	}, time.Now().UTC()); err != nil {
		t.Fatalf("saveAutoBlockIndex: %v", err)
	}
	if msg, failing := hasTaskFailure(s, "auto-block-index"); failing {
		t.Fatalf("expected auto-block-index to recover after saveAutoBlockIndex, still failing: %q", msg)
	}
}

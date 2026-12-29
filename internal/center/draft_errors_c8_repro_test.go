package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
)

type c8FaultKV struct {
	store.KV
	getErrKey   string
	getErr      error
	keysErr     error
	setNXOK     bool
	setNXErr    error
	overrideSNX bool
}

func (k *c8FaultKV) Get(ctx context.Context, key string) (string, bool, error) {
	if k.getErrKey != "" && key == k.getErrKey {
		return "", false, k.getErr
	}
	return k.KV.Get(ctx, key)
}

func (k *c8FaultKV) Keys(ctx context.Context, prefix string, limit int) ([]string, error) {
	if k.keysErr != nil {
		return nil, k.keysErr
	}
	return k.KV.Keys(ctx, prefix, limit)
}

func (k *c8FaultKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	if k.overrideSNX {
		return k.setNXOK, k.setNXErr
	}
	return k.KV.SetNX(ctx, key, value, ttl)
}

func TestDraftErrorsC8Repro(t *testing.T) {
	ctx := t.Context()
	sentinel := errors.New("kv c8 sentinel failure")

	t.Run("applying_flag_read_error_in_listDrafts", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		d := &Draft{
			ID:        "draft-applying-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Steps:     []DraftStep{{Action: "node.create", Title: "test"}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		origKV := s.Store.KV
		s.Store.KV = &c8FaultKV{KV: origKV, getErrKey: draftApplying + d.ID, getErr: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		var buf bytes.Buffer
		origLog := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		t.Cleanup(func() { slog.SetDefault(origLog) })

		rec := admin.do(http.MethodGet, "/api/v1/admin/ai/drafts", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("listDrafts status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var resp struct {
			Drafts          []*Draft `json:"drafts"`
			UnreadableCount int      `json:"unreadable_count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v (body=%s)", err, rec.Body.String())
		}
		if len(resp.Drafts) != 0 {
			t.Fatalf("expected draft skipped when applying KV read fails, got %d drafts", len(resp.Drafts))
		}
		if resp.UnreadableCount != 1 {
			t.Fatalf("unreadable_count = %d, want 1 (body=%s)", resp.UnreadableCount, rec.Body.String())
		}
		if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), d.ID) {
			t.Fatalf("expected WARN log mentioning %s, got %q", d.ID, buf.String())
		}
		if msg, ok := hasTaskFailure(s, "draft-read"); !ok || !strings.Contains(msg, sentinel.Error()) {
			t.Fatalf("expected draft-read task failure with %q, got ok=%v msg=%q", sentinel.Error(), ok, msg)
		}
	})

	t.Run("applying_flag_read_error_in_withdrawDraft", func(t *testing.T) {
		s, admin, _ := setupGate(t)
		reportDrawer(t, admin, drawerA)
		_, drawerKey, why := s.activeContext(ctx)
		if drawerKey == "" {
			t.Fatalf("expected active drawer key, got why=%q", why)
		}
		d := &Draft{
			ID:        "draft-withdraw-err",
			Origin:    DraftOriginAdminChat,
			Drawer:    drawerKey,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Steps:     []DraftStep{{Action: "node.create", Title: "test"}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		origKV := s.Store.KV
		s.Store.KV = &c8FaultKV{KV: origKV, getErrKey: draftApplying + d.ID, getErr: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		err := s.withdrawDraft(ctx, d.ID)
		if err == nil || !strings.Contains(err.Error(), sentinel.Error()) {
			t.Fatalf("withdrawDraft err = %v, want error containing %q", err, sentinel.Error())
		}
		if _, ok, _ := origKV.Get(ctx, draftPrefix+d.ID); !ok {
			t.Fatalf("draft must remain stored when applying check fails")
		}
	})

	t.Run("withdrawDraft_audit_error_noted", func(t *testing.T) {
		s, admin, _ := setupGate(t)
		reportDrawer(t, admin, drawerA)
		_, drawerKey, why := s.activeContext(ctx)
		if drawerKey == "" {
			t.Fatalf("expected active drawer key, got why=%q", why)
		}
		d := &Draft{
			ID:        "draft-withdraw-audit-err",
			Origin:    DraftOriginAdminChat,
			Drawer:    drawerKey,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Steps:     []DraftStep{{Action: "node.create", Title: "test"}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		auditErr := errors.New("audit insert exploded")
		failAudit := true
		s.Store.Ent.Audit.Use(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				if failAudit && m.Op().Is(ent.OpCreate) {
					return nil, auditErr
				}
				return next.Mutate(ctx, m)
			})
		})

		var buf bytes.Buffer
		origLog := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		t.Cleanup(func() { slog.SetDefault(origLog) })

		if err := s.withdrawDraft(ctx, d.ID); err != nil {
			t.Fatalf("withdrawDraft should succeed even when audit save fails, got %v", err)
		}
		if !strings.Contains(buf.String(), "WARN") {
			t.Fatalf("expected WARN log on audit failure, got %q", buf.String())
		}
		if msg, ok := hasTaskFailure(s, "draft-audit"); !ok || !strings.Contains(msg, auditErr.Error()) {
			t.Fatalf("expected draft-audit task failure with %q, got ok=%v msg=%q", auditErr.Error(), ok, msg)
		}
		if label, ok := taskLabels["draft-audit"]; !ok || strings.TrimSpace(label) == "" {
			t.Fatalf("taskLabels missing non-empty label for draft-audit")
		}

		// Recovery assertion: once audit writes succeed again, draft-audit clears.
		failAudit = false
		d2 := &Draft{
			ID:        "draft-withdraw-audit-recover",
			Origin:    DraftOriginAdminChat,
			Drawer:    drawerKey,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Steps:     []DraftStep{{Action: "node.create", Title: "test"}},
		}
		if err := s.saveDraft(ctx, d2); err != nil {
			t.Fatal(err)
		}
		if err := s.withdrawDraft(ctx, d2.ID); err != nil {
			t.Fatalf("withdrawDraft recovery failed: %v", err)
		}
		if msg, failing := hasTaskFailure(s, "draft-audit"); failing {
			t.Fatalf("expected draft-audit to recover after successful audit write, still failing: %q", msg)
		}
	})

	t.Run("applyDraft_setnx_error_returns_503_not_409", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		d := &Draft{
			ID:        "draft-setnx-err",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Steps:     []DraftStep{{Action: "node.create", Title: "test"}},
		}
		if err := s.saveDraft(ctx, d); err != nil {
			t.Fatal(err)
		}
		origKV := s.Store.KV
		t.Cleanup(func() { s.Store.KV = origKV })

		applyPath := "/api/v1/admin/ai/drafts/" + d.ID + "/apply"
		s.Store.KV = &c8FaultKV{KV: origKV, overrideSNX: true, setNXOK: false, setNXErr: sentinel}
		rec := admin.do(http.MethodPost, applyPath, map[string]any{}, nil)
		status503, body503, _, _ := settleActionJob(t, admin, http.MethodPost, applyPath, rec, true)
		if status503 != 503 || !strings.Contains(string(body503), "draft_unavailable") {
			t.Fatalf("SetNX err: status=%d body=%s, want 503 draft_unavailable", status503, string(body503))
		}

		s.Store.KV = &c8FaultKV{KV: origKV, overrideSNX: true, setNXOK: false, setNXErr: nil}
		rec409 := admin.do(http.MethodPost, applyPath, map[string]any{}, nil)
		status409, body409, _, _ := settleActionJob(t, admin, http.MethodPost, applyPath, rec409, true)
		if status409 != 409 || !strings.Contains(string(body409), "draft_applying") {
			t.Fatalf("SetNX conflict: status=%d body=%s, want 409 draft_applying", status409, string(body409))
		}
	})

	t.Run("listDrafts_keys_error_returns_503_and_notes_task", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		origKV := s.Store.KV
		s.Store.KV = &c8FaultKV{KV: origKV, keysErr: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		rec := admin.do(http.MethodGet, "/api/v1/admin/ai/drafts", nil, nil)
		if rec.Code != 503 || !strings.Contains(rec.Body.String(), "draft_unavailable") {
			t.Fatalf("Keys err: status=%d body=%s, want 503 draft_unavailable", rec.Code, rec.Body.String())
		}
		if msg, ok := hasTaskFailure(s, "draft-read"); !ok || !strings.Contains(msg, sentinel.Error()) {
			t.Fatalf("expected draft-read task failure on Keys err with %q, got ok=%v msg=%q", sentinel.Error(), ok, msg)
		}
	})

	t.Run("listDrafts_partial_read_error_reports_unreadable_count", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		good := &Draft{
			ID:        "draft-partial-good",
			Origin:    DraftOriginAdminChat,
			Status:    "passed",
			CreatedAt: time.Now().UTC(),
			Steps:     []DraftStep{{Action: "node.create", Title: "good"}},
		}
		if err := s.saveDraft(ctx, good); err != nil {
			t.Fatal(err)
		}
		if err := s.Store.KV.Set(ctx, draftPrefix+"draft-partial-bad", "{}", time.Hour); err != nil {
			t.Fatal(err)
		}
		origKV := s.Store.KV
		s.Store.KV = &c8FaultKV{KV: origKV, getErrKey: draftPrefix + "draft-partial-bad", getErr: sentinel}
		t.Cleanup(func() { s.Store.KV = origKV })

		rec := admin.do(http.MethodGet, "/api/v1/admin/ai/drafts", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("listDrafts partial err: status=%d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var resp struct {
			Drafts          []*Draft `json:"drafts"`
			UnreadableCount int      `json:"unreadable_count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.Drafts) != 1 || resp.Drafts[0].ID != good.ID {
			t.Fatalf("drafts = %+v, want only %s", resp.Drafts, good.ID)
		}
		if resp.UnreadableCount != 1 {
			t.Fatalf("unreadable_count = %d, want 1 (body=%s)", resp.UnreadableCount, rec.Body.String())
		}
	})
}

package center

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestC16NodeCertReasonsRedactAndMap(t *testing.T) {
	var buf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	ctx := t.Context()
	rawErr := errors.New("dial https://user:super-secret@panel.example.test/api/v1/ssl?token=tok-123 failed")

	for _, op := range []string{"discover", "configure", "remove", "cert", "other"} {
		msg := panelActionReason(ctx, op, 7, rawErr)
		if strings.Contains(msg, "super-secret") || strings.Contains(msg, "tok-123") || strings.Contains(msg, "panel.example.test") {
			t.Fatalf("panelActionReason(%q) leaked raw error: %q", op, msg)
		}
		if msg == "" {
			t.Fatalf("panelActionReason(%q) returned empty message", op)
		}
	}
	if msg := panelActionReason(ctx, "discover", 7, context.DeadlineExceeded); !strings.Contains(msg, "超时") {
		t.Fatalf("panelActionReason deadline = %q", msg)
	}
	if msg := ipCertIssueReason(ctx, 7, rawErr); strings.Contains(msg, "super-secret") || strings.Contains(msg, "tok-123") {
		t.Fatalf("ipCertIssueReason leaked raw error: %q", msg)
	}
	if msg := ipCertIssueReason(ctx, 7, errIPCertRequiresOriginIP); msg != errIPCertRequiresOriginIP.Error() {
		t.Fatalf("ipCertIssueReason origin IP = %q", msg)
	}
	if msg := ipCertIssueReason(ctx, 7, settingsDecodeError{errors.New("bad json")}); !strings.Contains(msg, "已损坏") {
		t.Fatalf("ipCertIssueReason decode = %q", msg)
	}
	if msg := edgeCertReason(ctx, rawErr); strings.Contains(msg, "super-secret") || strings.Contains(msg, "tok-123") {
		t.Fatalf("edgeCertReason leaked raw error: %q", msg)
	}
	if msg := edgeCertReason(ctx, errEdgeDomainMissing); msg != errEdgeDomainMissing.Error() {
		t.Fatalf("edgeCertReason missing = %q", msg)
	}

	logged := buf.String()
	if strings.Contains(logged, "super-secret") || strings.Contains(logged, "tok-123") {
		t.Fatalf("slog output was not redacted: %s", logged)
	}
	if !strings.Contains(logged, "panel.example.test") {
		t.Fatalf("expected redacted host retained in slog, got: %s", logged)
	}
}

func TestC16PanelEndpointsDoNotLeakRawErrors(t *testing.T) {
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	rawErr := "https://admin:panel-secret@192.0.2.1/api?api_key=key-999 boom"
	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionPanelDiscover: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: false, Error: rawErr}
		},
		contracts.ActionPanelConfigure: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: false, Error: rawErr}
		},
		contracts.ActionPanelRemove: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: false, Error: rawErr}
		},
	})

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, fmt.Sprintf("/api/v1/admin/gates/%d/panel/discover", gid), nil},
		{http.MethodPut, fmt.Sprintf("/api/v1/admin/gates/%d/panel", gid), map[string]any{"port": 10086, "api_key": "valid-api-key-1234"}},
		{http.MethodDelete, fmt.Sprintf("/api/v1/admin/gates/%d/panel", gid), nil},
	} {
		rec := admin.do(tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusUnprocessableEntity || errorCodeOf(t, rec) != "panel_failed" {
			t.Fatalf("%s %s = %d %s, want 422 panel_failed", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "panel-secret") || strings.Contains(rec.Body.String(), "key-999") || strings.Contains(rec.Body.String(), "192.0.2.1") {
			t.Fatalf("%s %s leaked raw error: %s", tc.method, tc.path, rec.Body.String())
		}
	}
}

func TestC16MemberDisplayNodeNameExitLookupErr(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	nRes := mustJSON(t, admin, http.MethodPost, "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "C16-MemberName",
	}, http.StatusOK)
	n := s.Store.Ent.Node.GetX(ctx, int(nRes["id"].(float64)))
	g := s.Store.Ent.Gate.GetX(ctx, gid)

	var mode atomic.Int32 // 1=db err, 2=not found
	dbErr := errors.New("sentinel-exit-get-boom")
	s.Store.Ent.Exit.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if calledFrom("memberDisplayNodeName") {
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

	mode.Store(1)
	if _, err := s.memberDisplayNodeName(ctx, s.Store.Ent, n, g, false); !errors.Is(err, dbErr) {
		t.Fatalf("memberDisplayNodeName on DB err = %v, want errors.Is(err, dbErr)", err)
	}

	mode.Store(2)
	name, err := s.memberDisplayNodeName(ctx, s.Store.Ent, n, g, false)
	if err != nil || name == "" {
		t.Fatalf("memberDisplayNodeName on NotFound = (%q, %v), want non-empty name and nil err", name, err)
	}
}

package center

import (
	"encoding/csv"
	"net/http"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/audit"
)

func TestAuditExportAuthValidationAndCSVInjection(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "exp-member@example.test", "password": "Passw0rd",
	}, 200)
	member := login(t, s, "exp-member@example.test", "Passw0rd")
	member.router = admin.router

	// 403: 普通用户禁止导出。
	mustJSON(t, member, "GET", "/api/v1/admin/audit/export", nil, 403)

	// 400: 脏参数。
	for _, path := range []string{
		"/api/v1/admin/audit/export?kind=bogus",
		"/api/v1/admin/audit/export?scope=bogus",
		"/api/v1/admin/audit/export?id=abc",
		"/api/v1/admin/audit/export?id=0",
		"/api/v1/admin/audit/export?q=" + strings.Repeat("x", 101),
	} {
		mustJSON(t, admin, "GET", path, nil, 400)
	}

	// 写入带 CSV 公式前缀与敏感 detail 的审计记录。
	for _, target := range []string{"=CMD()", "+1+1", "-2+3", "@SUM(A1)", "\tcmd", "\rcmd"} {
		s.Store.Ent.Audit.Create().
			SetActor(1).
			SetAction("gate.update").
			SetTarget(target).
			SetResult("failed").
			SetIP("203.0.113.9").
			SetDetail(map[string]any{"password": "TOP_SECRET_PASSWORD", "trace_id": strings.Repeat("b", 32)}).
			ExecX(ctx)
	}

	w := admin.do(http.MethodGet, "/api/v1/admin/audit/export?kind=failed", nil, nil)
	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("unexpected content-type: %q", ct)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("missing attachment disposition: %q", w.Header().Get("Content-Disposition"))
	}
	body := w.Body.String()
	if strings.Contains(body, "TOP_SECRET_PASSWORD") {
		t.Fatal("audit export leaked secret from detail")
	}
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(rows) < 7 {
		t.Fatalf("expected header + 6 failed rows, got %d", len(rows))
	}
	for _, row := range rows[1:] {
		target := row[6]
		if !strings.HasPrefix(target, "'") {
			t.Fatalf("formula injection cell not escaped: %q", target)
		}
	}
	// 写审计记录 audit.export。
	if cnt := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("audit.export")).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 audit.export record, got %d", cnt)
	}
}

package center

import (
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
)

func TestDryRunQueryCannotBypassAudit(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 普通用户修改密码时拼接 ?dryRun=true：必须真实落库且写出审计记录。
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "dryrun-member@example.test", "password": "Passw0rd",
	}, 200)
	member := login(t, s, "dryrun-member@example.test", "Passw0rd")
	member.router = admin.router

	mustJSON(t, member, "POST", "/api/v1/security/password?dryRun=true", map[string]any{
		"password":     "Passw0rd",
		"new_password": "NewPassw0rd1",
	}, 200)
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auth.password.change")).CountX(ctx); n != 1 {
		t.Fatalf("expected 1 auth.password.change audit with ?dryRun=true, got %d", n)
	}

	// 管理员忽略安全事件时拼接 ?dryRun=true：必须真实更新状态且写出审计记录。
	ev := &SecurityEvent{
		ID:        901,
		Kind:      "rate-limit",
		Scope:     "login",
		Severity:  "warning",
		SourceIP:  "203.0.113.55",
		Status:    "new",
		CreatedAt: time.Now().UTC(),
	}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/defense/events/901/dismiss?dryRun=true", nil, 204)
	gotEv, err := s.loadEvent(ctx, 901)
	if err != nil {
		t.Fatal(err)
	}
	if gotEv.Status != "dismissed" {
		t.Fatalf("expected event dismissed, got %q", gotEv.Status)
	}
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("defense.dismiss")).CountX(ctx); n != 1 {
		t.Fatalf("expected 1 defense.dismiss audit with ?dryRun=true, got %d", n)
	}

	// 白名单试运行接口仍保留 preview 合同（不落库、返回 dry_run）。
	doc := mustJSON(t, admin, "GET", "/api/v1/admin/settings/retention", nil, 200)
	prevRev := doc["revision"]
	doc["policy"].(map[string]any)["audit_days"] = 60
	preview := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/retention?dryRun=true", doc, 200)
	if preview["dry_run"] == nil {
		t.Fatalf("expected dry_run payload on retention preview, got %v", preview)
	}
	after := mustJSON(t, admin, "GET", "/api/v1/admin/settings/retention", nil, 200)
	if after["revision"] != prevRev {
		t.Fatalf("allowlisted retention preview mutated policy: before=%v after=%v", prevRev, after["revision"])
	}
}

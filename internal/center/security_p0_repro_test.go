package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func TestSearchUserDoesNotLeakAdminExitRemarkOrGateName(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	mountCommandSearchForTest(s, admin.router)
	ctx := t.Context()

	// 设置敏感 Gate 名称。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(fg.id)), map[string]any{
		"name":        "SECRET-GATE-NAME",
		"public_host": "203.0.113.10",
	}, 200)

	// 创建管理员共享出口并填入敏感备注，绑定到节点。
	ex := s.Store.Ent.Exit.Create().
		SetTag("shared-exit-leak").
		SetKind(entexit.KindSocks5).
		SetAddress("198.51.100.77").
		SetPort(1080).
		SetRemark("SECRET-EXIT-REMARK").
		SetEnabled(true).
		SaveX(ctx)
	n := s.Store.Ent.Node.Create().
		SetGateID(int(fg.id)).
		SetExitID(ex.ID).
		SetName("PublicNodeAlpha").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(36001).
		SetEnabled(true).
		SaveX(ctx)

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "search-leak@example.test", "password": "Passw0rd",
		"all_nodes": false, "node_ids": []int{n.ID},
	}, 200)
	member := login(t, s, "search-leak@example.test", "Passw0rd")
	member.router = admin.router

	for _, q := range []string{"SECRET-EXIT-REMARK", "SECRET-GATE-NAME"} {
		res := mustJSON(t, member, "GET", "/api/v1/search?q="+q, nil, 200)
		if g := searchGroupByKind(res, "node"); g != nil {
			t.Fatalf("search q=%q leaked node match to regular user: %v", q, g)
		}
	}

	// 按用户可见节点名仍能搜到，但响应文本中不得包含敏感备注或 Gate 真名。
	res := mustJSON(t, member, "GET", "/api/v1/search?q=PublicNodeAlpha", nil, 200)
	g := searchGroupByKind(res, "node")
	if g == nil {
		t.Fatalf("expected node match for visible name, got %v", res)
	}
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), "SECRET-EXIT-REMARK") || strings.Contains(string(raw), "SECRET-GATE-NAME") {
		t.Fatalf("search response leaked secret remark or gate name: %s", raw)
	}
}

func TestDSHGatewayValidGrantEnforcesRequireAdminMFA(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	uid, token, ok := parseSessionCookie(admin.cookie.Value)
	if !ok {
		t.Fatal("invalid admin cookie")
	}
	grant := dshGrant{
		UserID:     uid,
		SessionKey: sessionKey(uid, token),
		IssuedAt:   time.Now().UTC(),
	}
	req := httptest.NewRequest(http.MethodGet, "https://dsh.example.test/", nil)
	req.RemoteAddr = "198.51.100.10:1234"

	// 未启用 RequireAdminMFA 时，非 MFA 管理员会话应通过。
	if !s.validGrant(req, grant) {
		t.Fatal("expected validGrant=true before enabling require_admin_mfa")
	}

	// 启用 RequireAdminMFA=true 后，非 MFA 管理员会话必须被拒绝。
	s.Store.Ent.Setting.Create().
		SetKey("security").
		SetValue(mustToMap(t, SecuritySettings{TOTP: true, Passkey: true, RequireAdminMFA: true})).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		ExecX(ctx)
	if s.validGrant(req, grant) {
		t.Fatal("expected validGrant=false when require_admin_mfa=true and sess.MFA=false")
	}

	// 策略数据损坏时必须 fail-closed 返回 false。
	s.Store.Ent.Setting.Update().
		Where(setting.KeyEQ("security")).
		SetValue(map[string]any{"require_admin_mfa": "not-a-bool"}).
		ExecX(ctx)
	if s.validGrant(req, grant) {
		t.Fatal("expected validGrant=false on malformed security policy")
	}
}

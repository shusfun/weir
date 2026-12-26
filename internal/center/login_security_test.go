package center

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/policydata"
	"github.com/shusfun/weir/internal/store/ent/audit"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/user"
)

func doFromRemoteAddr(t *testing.T, tc *testClient, remoteAddr, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf []byte
	if body != nil {
		buf, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, "https://example.com"+path, bytes.NewReader(buf))
	req.RemoteAddr = remoteAddr
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	tc.router.ServeHTTP(w, req)
	return w
}

func setAccountHumanLoginFailures(t *testing.T, s *Server, n int) {
	t.Helper()
	ctx := t.Context()
	cur, err := s.accountPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	doc := policydata.Empty()
	doc.Site["human_login_failures"] = json.RawMessage(strconv.Itoa(n))
	if err := s.saveAccountPolicy(ctx, doc, cur.Revision, 1); err != nil {
		t.Fatal(err)
	}
}

func countRepeatedLoginAudits(t *testing.T, s *Server) int {
	t.Helper()
	n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("security.repeated-login-failure")).Count(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLoginSecurityOwnEgressMatrix(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 1. 阈值边界计算与 IPv4/IPv6 规范化匹配（无缓存、私网/无效/撤机拒绝）
	g := s.Store.Ent.Gate.Create().
		SetName("egress-gate").
		SetPublicKey(randomHex(32)).
		SetStatus(gate.StatusActive).
		SetPublicHost("203.0.113.10").
		SetHost(map[string]any{"public_ipv6": "2001:db8:0:0::1"}).
		SaveX(ctx)
	s.Store.Ent.Exit.Create().
		SetRemark("egress-exit").
		SetKind(entexit.KindSocks5).
		SetAddress("198.51.100.88").
		SetPort(1080).
		SetTag("egress-exit-1").
		SetEnabled(true).
		ExecX(ctx)

	if !s.isKnownOwnEgressIP(ctx, "203.0.113.10") {
		t.Fatal("active gate IPv4 must match")
	}
	if !s.isKnownOwnEgressIP(ctx, "::ffff:203.0.113.10") {
		t.Fatal("IPv4-mapped IPv6 must match active gate IPv4")
	}
	if !s.isKnownOwnEgressIP(ctx, "2001:db8::1") {
		t.Fatal("compressed IPv6 must match gate host public_ipv6")
	}
	if !s.isKnownOwnEgressIP(ctx, "198.51.100.88") {
		t.Fatal("enabled exit IP must match")
	}
	for _, bad := range []string{"", "   ", "not-an-ip", "127.0.0.1", "10.0.0.1", "192.168.1.1", "198.51.100.99"} {
		if s.isKnownOwnEgressIP(ctx, bad) {
			t.Fatalf("unexpected match for %q", bad)
		}
	}
	if got := s.loginIPFailureThreshold(ctx, "203.0.113.10", 5); got != 15 {
		t.Fatalf("threshold(base=5, own) = %d, want 15", got)
	}
	if got := s.loginIPFailureThreshold(ctx, "203.0.113.10", 10); got != 25 {
		t.Fatalf("threshold(base=10, own) = %d, want capped 25", got)
	}
	if got := s.loginIPFailureThreshold(ctx, "203.0.113.10", 0); got != 3 {
		t.Fatalf("threshold(base=0, own) = %d, want 3", got)
	}
	if got := s.loginIPFailureThreshold(ctx, "198.51.100.99", 5); got != 5 {
		t.Fatalf("threshold(base=5, normal) = %d, want 5", got)
	}

	// 2. 普通 IP：低于阈值不弹、等于与超过阈值触发人机验证与 1 次审计告警
	anon := &testClient{t: t, router: admin.router}
	normalAddr := "198.51.100.200:5000"
	for i := 1; i <= 4; i++ {
		w := doFromRemoteAddr(t, anon, normalAddr, "POST", "/api/v1/auth/login", map[string]string{"email": "user-" + strconv.Itoa(i) + "@example.test", "password": "bad", "altcha": ""})
		if w.Code != 401 {
			t.Fatalf("normal IP fail %d: %d %s", i, w.Code, w.Body.String())
		}
		if p := decode(t, doFromRemoteAddr(t, anon, normalAddr, "GET", "/api/v1/public", nil)); p["human_login_required"] != false {
			t.Fatalf("normal IP triggered early at fail %d", i)
		}
	}
	if countRepeatedLoginAudits(t, s) != 0 {
		t.Fatal("audit fired before threshold")
	}
	if w := doFromRemoteAddr(t, anon, normalAddr, "POST", "/api/v1/auth/login", map[string]string{"email": "user-5@example.test", "password": "bad", "altcha": ""}); w.Code != 401 {
		t.Fatalf("normal IP fail 5: %d %s", w.Code, w.Body.String())
	}
	if p := decode(t, doFromRemoteAddr(t, anon, normalAddr, "GET", "/api/v1/public", nil)); p["human_login_required"] != true {
		t.Fatal("normal IP did not require challenge at threshold=5")
	}
	if w := doFromRemoteAddr(t, anon, normalAddr, "POST", "/api/v1/auth/login", map[string]string{"email": "other@example.test", "password": "bad", "altcha": ""}); w.Code != 400 {
		t.Fatalf("normal IP over threshold bypassed challenge: %d %s", w.Code, w.Body.String())
	}
	if countRepeatedLoginAudits(t, s) != 1 {
		t.Fatalf("expected 1 audit event for normal IP, got %d", countRepeatedLoginAudits(t, s))
	}

	// 3. 己方 Gate 出口 IP：5 次不同账号失败不连坐；达到 15 次触发人机验证与告警
	gateAddr := "203.0.113.10:5001"
	for i := 1; i <= 14; i++ {
		w := doFromRemoteAddr(t, anon, gateAddr, "POST", "/api/v1/auth/login", map[string]string{"email": "shared-" + strconv.Itoa(i) + "@example.test", "password": "bad", "altcha": ""})
		if w.Code != 401 {
			t.Fatalf("own gate IP fail %d: %d %s", i, w.Code, w.Body.String())
		}
		if p := decode(t, doFromRemoteAddr(t, anon, gateAddr, "GET", "/api/v1/public", nil)); p["human_login_required"] != false {
			t.Fatalf("own gate IP triggered collateral challenge at fail %d", i)
		}
	}
	if countRepeatedLoginAudits(t, s) != 1 {
		t.Fatalf("own gate IP should not emit audit before 15 failures, got %d", countRepeatedLoginAudits(t, s))
	}
	if w := doFromRemoteAddr(t, anon, gateAddr, "POST", "/api/v1/auth/login", map[string]string{"email": "shared-15@example.test", "password": "bad", "altcha": ""}); w.Code != 401 {
		t.Fatalf("own gate IP fail 15: %d %s", w.Code, w.Body.String())
	}
	if p := decode(t, doFromRemoteAddr(t, anon, gateAddr, "GET", "/api/v1/public", nil)); p["human_login_required"] != true {
		t.Fatal("own gate IP did not require challenge at bounded threshold=15")
	}
	if countRepeatedLoginAudits(t, s) != 2 {
		t.Fatalf("expected 2nd audit event at own gate threshold=15, got %d", countRepeatedLoginAudits(t, s))
	}

	// 4. 撤机后立即恢复普通阈值（无静态缓存残留）
	s.Store.Ent.Gate.UpdateOneID(g.ID).SetStatus(gate.StatusRevoked).ExecX(ctx)
	if s.isKnownOwnEgressIP(ctx, "203.0.113.10") {
		t.Fatal("revoked gate IP must no longer match own egress")
	}
	if got := s.loginIPFailureThreshold(ctx, "203.0.113.10", 5); got != 5 {
		t.Fatalf("revoked gate threshold = %d, want 5", got)
	}
	// 清零 IP 计数与限速计数后，验证第 5 次即触发
	_ = s.Store.KV.Del(ctx, "failed-login:"+digest("203.0.113.10"))
	_ = s.Store.KV.Del(ctx, "limit:login:"+digest("203.0.113.10"))
	for i := 1; i <= 5; i++ {
		if w := doFromRemoteAddr(t, anon, gateAddr, "POST", "/api/v1/auth/login", map[string]string{"email": "post-revoke-" + strconv.Itoa(i) + "@example.test", "password": "bad", "altcha": ""}); w.Code != 401 {
			t.Fatalf("post-revoke fail %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if p := decode(t, doFromRemoteAddr(t, anon, gateAddr, "GET", "/api/v1/public", nil)); p["human_login_required"] != true {
		t.Fatal("revoked gate did not revert to normal threshold=5")
	}

	// 5. 经己方在线 Gate 出口连续猜同一账号 5 次，账号维度仍严格触发人机验证与告警
	g.Update().SetStatus(gate.StatusActive).SetPublicHost("203.0.113.20").ExecX(ctx)
	gateAddr2 := "203.0.113.20:5002"
	beforeAudits := countRepeatedLoginAudits(t, s)
	for i := 1; i <= 5; i++ {
		if w := doFromRemoteAddr(t, anon, gateAddr2, "POST", "/api/v1/auth/login", map[string]string{"email": "target@example.test", "password": "bad", "altcha": ""}); w.Code != 401 {
			t.Fatalf("account fail %d via own gate: %d %s", i, w.Code, w.Body.String())
		}
	}
	// 公共端点不带邮箱：IP 未到 15，不连坐其他账号
	if p := decode(t, doFromRemoteAddr(t, anon, gateAddr2, "GET", "/api/v1/public", nil)); p["human_login_required"] != false {
		t.Fatal("own gate IP should not require challenge for unrelated users after 5 fails on one account")
	}
	// 带目标账号登录：账号计数达到 base=5，必须要求人机验证
	if w := doFromRemoteAddr(t, anon, gateAddr2, "POST", "/api/v1/auth/login", map[string]string{"email": "target@example.test", "password": "bad", "altcha": ""}); w.Code != 400 {
		t.Fatalf("account dimension bypassed via own gate: %d %s", w.Code, w.Body.String())
	}
	if got := countRepeatedLoginAudits(t, s); got != beforeAudits+1 {
		t.Fatalf("expected account repeated-login-failure audit via own gate: got %d, want %d", got, beforeAudits+1)
	}
}

func TestLoginSecurityDynamicAuditThreshold(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	setAccountHumanLoginFailures(t, s, 3)

	anon := &testClient{t: t, router: admin.router}
	addr := "198.51.100.123:6000"
	for i := 1; i <= 2; i++ {
		if w := doFromRemoteAddr(t, anon, addr, "POST", "/api/v1/auth/login", map[string]string{"email": "dyn@example.test", "password": "bad", "altcha": ""}); w.Code != 401 {
			t.Fatalf("fail %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if countRepeatedLoginAudits(t, s) != 0 {
		t.Fatal("audit fired before dynamic threshold=3")
	}
	if w := doFromRemoteAddr(t, anon, addr, "POST", "/api/v1/auth/login", map[string]string{"email": "dyn@example.test", "password": "bad", "altcha": ""}); w.Code != 401 {
		t.Fatalf("fail 3: %d %s", w.Code, w.Body.String())
	}
	if countRepeatedLoginAudits(t, s) != 1 {
		t.Fatalf("expected audit at dynamic threshold=3, got %d", countRepeatedLoginAudits(t, s))
	}
	if w := doFromRemoteAddr(t, anon, addr, "POST", "/api/v1/auth/login", map[string]string{"email": "dyn@example.test", "password": "bad", "altcha": ""}); w.Code != 400 {
		t.Fatalf("expected challenge required at dynamic threshold=3, got %d %s", w.Code, w.Body.String())
	}
}

func TestLoginSecurityPasswordResetClearsAccountCounter(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	mail := &fakeMail{}
	s.Mail = mail
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/smtp", map[string]any{"host": "smtp.example.test", "port": 465, "username": "u", "password": "smtp-secret", "from": "noreply@example.test", "use_tls": true}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "resetuser@example.test", "password": "Passw0rd"}, 200)
	u := s.Store.Ent.User.Query().Where(user.EmailEQ("resetuser@example.test")).OnlyX(ctx)

	// 1. 管理员修改密码清零 failedLoginAccountKey，从新 IP 登录不再误弹人机验证
	if err := s.Store.KV.Set(ctx, failedLoginAccountKey(u.Email), "5", 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+strconv.Itoa(u.ID), map[string]any{"password": "NewPassw0rd"}, 200)
	if _, exists, _ := s.Store.KV.Get(ctx, failedLoginAccountKey(u.Email)); exists {
		t.Fatal("admin password change did not clear failedLoginAccountKey")
	}
	anon := &testClient{t: t, router: admin.router}
	if w := doFromRemoteAddr(t, anon, "198.51.100.151:7001", "POST", "/api/v1/auth/login", map[string]string{"email": u.Email, "password": "NewPassw0rd", "altcha": ""}); w.Code != 200 {
		t.Fatalf("login after admin password change unexpectedly required challenge or failed: %d %s", w.Code, w.Body.String())
	}

	// 2. 邮箱重置密码清零 failedLoginAccountKey，从新 IP 登录不再误弹人机验证
	if err := s.Store.KV.Set(ctx, failedLoginAccountKey(u.Email), "5", 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, anon, "POST", "/api/v1/auth/email", map[string]any{"email": u.Email, "purpose": "reset"}, 200)
	code := mail.lastCode(t)
	mustJSON(t, anon, "POST", "/api/v1/auth/reset", map[string]any{"email": u.Email, "password": "ResetPass2026", "code": code}, 200)
	if _, exists, _ := s.Store.KV.Get(ctx, failedLoginAccountKey(u.Email)); exists {
		t.Fatal("email password reset did not clear failedLoginAccountKey")
	}
	if w := doFromRemoteAddr(t, anon, "198.51.100.152:7002", "POST", "/api/v1/auth/login", map[string]string{"email": u.Email, "password": "ResetPass2026", "altcha": ""}); w.Code != 200 {
		t.Fatalf("login after email password reset unexpectedly required challenge or failed: %d %s", w.Code, w.Body.String())
	}

	// sanity: 确认返回错误信息没有泄漏敏感内容
	if strings.Contains(mail.lastCode(t), "ResetPass2026") {
		t.Fatal("unexpected password in email")
	}
}

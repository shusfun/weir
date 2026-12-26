package center

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/user"
)

type faultKV struct {
	store.KV
	getErr    atomic.Pointer[error]
	getPrefix atomic.Pointer[string]
	getDelErr atomic.Pointer[error]
}

func (f *faultKV) Get(ctx context.Context, key string) (string, bool, error) {
	if p := f.getErr.Load(); p != nil && *p != nil {
		pfx := f.getPrefix.Load()
		if pfx == nil || *pfx == "" || strings.HasPrefix(key, *pfx) {
			return "", false, *p
		}
	}
	return f.KV.Get(ctx, key)
}

func (f *faultKV) GetDel(ctx context.Context, key string) (string, bool, error) {
	if p := f.getDelErr.Load(); p != nil && *p != nil {
		return "", false, *p
	}
	return f.KV.GetDel(ctx, key)
}

type faultEntDriver struct {
	dialect.Driver
	queryErr atomic.Pointer[error]
	filter   atomic.Pointer[string]
}

func (d *faultEntDriver) Query(ctx context.Context, query string, args, v any) error {
	if p := d.queryErr.Load(); p != nil && *p != nil {
		f := d.filter.Load()
		if f == nil || *f == "" || strings.Contains(query, *f) {
			return *p
		}
	}
	return d.Driver.Query(ctx, query, args, v)
}

func TestAuthenticateStoreErrorsReturn503Not401(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	origKV := s.Store.KV
	fkv := &faultKV{KV: origKV}
	s.Store.KV = fkv
	t.Cleanup(func() { s.Store.KV = origKV })

	origEnt := s.Store.Ent
	dial := dialect.SQLite
	if s.Store.Driver == store.DriverPostgres {
		dial = dialect.Postgres
	}
	fdrv := &faultEntDriver{Driver: entsql.OpenDB(dial, s.Store.DB)}
	s.Store.Ent = ent.NewClient(ent.Driver(fdrv))
	t.Cleanup(func() { s.Store.Ent = origEnt })

	// 基线：会话正常。
	if w := admin.do("GET", "/api/v1/me", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("baseline GET /me = %d %s", w.Code, w.Body.String())
	}

	// 1. KV.Get 失败：必须返回 503 session_unavailable，不能返回 401 session_expired。
	storeDown := errors.New("injected kv outage")
	sessPrefix := "session:"
	fkv.getPrefix.Store(&sessPrefix)
	fkv.getErr.Store(&storeDown)
	w := admin.do("GET", "/api/v1/me", nil, nil)
	fkv.getErr.Store(nil)
	fkv.getPrefix.Store(nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("KV.Get outage: status=%d body=%s, want 503 session_unavailable", w.Code, w.Body.String())
	}
	if code := decode(t, w)["error"].(map[string]any)["code"]; code != "session_unavailable" {
		t.Fatalf("KV.Get outage: code=%v, want session_unavailable", code)
	}
	// 故障恢复后会话必须仍然有效。
	if w := admin.do("GET", "/api/v1/me", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("after KV recovery GET /me = %d %s", w.Code, w.Body.String())
	}

	// 2. User.Get 非 NotFound 错误：必须返回 503 session_unavailable，不能返回 401 account_disabled。
	dbDown := errors.New("FATAL: sorry, too many clients already (SQLSTATE 53300)")
	usersTable := "users"
	fdrv.filter.Store(&usersTable)
	fdrv.queryErr.Store(&dbDown)
	w = admin.do("GET", "/api/v1/me", nil, nil)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("User.Get outage: status=%d body=%s, want 503 session_unavailable", w.Code, w.Body.String())
	}
	if code := decode(t, w)["error"].(map[string]any)["code"]; code != "session_unavailable" {
		t.Fatalf("User.Get outage: code=%v, want session_unavailable", code)
	}
	// 故障恢复后会话必须仍然有效。
	if w := admin.do("GET", "/api/v1/me", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("after DB recovery GET /me = %d %s", w.Code, w.Body.String())
	}

	// 3. login 查询用户失败：必须返回 503 session_unavailable，不能返回 401 invalid_credentials。
	anon := &testClient{t: t, router: admin.router}
	fdrv.filter.Store(&usersTable)
	fdrv.queryErr.Store(&dbDown)
	w = anon.do("POST", "/api/v1/auth/login", map[string]string{"email": "admin@example.test", "password": "Passw0rd"}, nil)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("login DB outage: status=%d body=%s, want 503 session_unavailable", w.Code, w.Body.String())
	}
	if code := decode(t, w)["error"].(map[string]any)["code"]; code != "session_unavailable" {
		t.Fatalf("login DB outage: code=%v, want session_unavailable", code)
	}

	// 4. 真正的会话缺失 / 用户停用仍返回 401。
	uid, tok, ok := parseSessionCookie(admin.cookie.Value)
	if !ok {
		t.Fatal("invalid admin cookie")
	}
	savedSess, found, err := origKV.Get(ctx, sessionKey(uid, tok))
	if err != nil || !found {
		t.Fatalf("expected live session: found=%v err=%v", found, err)
	}
	if err := origKV.Del(ctx, sessionKey(uid, tok)); err != nil {
		t.Fatal(err)
	}
	if w := admin.do("GET", "/api/v1/me", nil, nil); w.Code != http.StatusUnauthorized || decode(t, w)["error"].(map[string]any)["code"] != "session_expired" {
		t.Fatalf("missing session: status=%d body=%s, want 401 session_expired", w.Code, w.Body.String())
	}
	if err := origKV.Set(ctx, sessionKey(uid, tok), savedSess, sessionTTL); err != nil {
		t.Fatal(err)
	}
	origEnt.User.UpdateOneID(uid).SetEnabled(false).ExecX(ctx)
	if w := admin.do("GET", "/api/v1/me", nil, nil); w.Code != http.StatusUnauthorized || decode(t, w)["error"].(map[string]any)["code"] != "account_disabled" {
		t.Fatalf("disabled user: status=%d body=%s, want 401 account_disabled", w.Code, w.Body.String())
	}
}

func TestOtherAuthMiddlewaresStoreErrorsReturn503(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	origKV := s.Store.KV
	fkv := &faultKV{KV: origKV}
	s.Store.KV = fkv
	t.Cleanup(func() { s.Store.KV = origKV })

	origEnt := s.Store.Ent
	dial := dialect.SQLite
	if s.Store.Driver == store.DriverPostgres {
		dial = dialect.Postgres
	}
	fdrv := &faultEntDriver{Driver: entsql.OpenDB(dial, s.Store.DB)}
	s.Store.Ent = ent.NewClient(ent.Driver(fdrv))
	t.Cleanup(func() { s.Store.Ent = origEnt })

	storeDown := errors.New("injected store outage")

	// 1. completeMFA: KV.Get / User.Get / KV.GetDel 出错均返回 503 mfa_unavailable。
	setup := decode(t, admin.do("POST", "/api/v1/security/totp/setup", map[string]string{"password": "Passw0rd"}, nil))
	secret := setup["secret"].(string)
	code, _ := totp.GenerateCodeCustom(secret, time.Now(), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	mustJSON(t, admin, "POST", "/api/v1/security/totp/confirm", map[string]string{"code": code}, 200)
	anon := &testClient{t: t, router: admin.router}
	mfaLogin := decode(t, anon.do("POST", "/api/v1/auth/login", map[string]string{"email": "admin@example.test", "password": "Passw0rd"}, nil))
	challenge := mfaLogin["challenge"].(string)

	mfaPrefix := "mfa:"
	fkv.getPrefix.Store(&mfaPrefix)
	fkv.getErr.Store(&storeDown)
	w := anon.do("POST", "/api/v1/auth/mfa", map[string]string{"challenge": challenge, "code": "000000"}, nil)
	fkv.getErr.Store(nil)
	fkv.getPrefix.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "mfa_unavailable" {
		t.Fatalf("completeMFA KV.Get outage: status=%d body=%s, want 503 mfa_unavailable", w.Code, w.Body.String())
	}

	usersTable := "users"
	fdrv.filter.Store(&usersTable)
	fdrv.queryErr.Store(&storeDown)
	w = anon.do("POST", "/api/v1/auth/mfa", map[string]string{"challenge": challenge, "code": "000000"}, nil)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "mfa_unavailable" {
		t.Fatalf("completeMFA User.Get outage: status=%d body=%s, want 503 mfa_unavailable", w.Code, w.Body.String())
	}

	// 2. apiTokenAuth: Resource/User 查询失败返回 503 auth_unavailable，不能返回 401 invalid_api_token。
	adminUser := origEnt.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	rawToken := randomToken(32)
	origEnt.Resource.Create().SetKind(kindAPIToken).SetKey(digest(rawToken)).SetData(map[string]any{
		"name":       "test",
		"created_by": float64(adminUser.ID),
	}).ExecX(ctx)
	authHdr := map[string]string{"Authorization": "Bearer " + rawToken}

	resTable := "resources"
	fdrv.filter.Store(&resTable)
	fdrv.queryErr.Store(&storeDown)
	w = anon.do("GET", "/api/ext/v1/sources", nil, authHdr)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "auth_unavailable" {
		t.Fatalf("apiTokenAuth Resource outage: status=%d body=%s, want 503 auth_unavailable", w.Code, w.Body.String())
	}

	fdrv.filter.Store(&usersTable)
	fdrv.queryErr.Store(&storeDown)
	w = anon.do("GET", "/api/ext/v1/sources", nil, authHdr)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "auth_unavailable" {
		t.Fatalf("apiTokenAuth User outage: status=%d body=%s, want 503 auth_unavailable", w.Code, w.Body.String())
	}

	// 3. agentAuthenticate & agentAuth: KV/Gate 查询失败返回 503 auth_unavailable。
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	g := origEnt.Gate.Create().SetName("fault-gate").SetPublicKey(base64.StdEncoding.EncodeToString(pub)).SetStatus(gate.StatusActive).SaveX(ctx)
	ch := randomToken(32)
	if err := origKV.Set(ctx, "gate-challenge:"+itoa(g.ID)+":"+ch, "1", time.Minute); err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(ch)))
	fkv.getDelErr.Store(&storeDown)
	w = anon.do("POST", "/api/v1/agent/auth", map[string]any{"gate_id": g.ID, "challenge": ch, "signature": sig}, nil)
	fkv.getDelErr.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "auth_unavailable" {
		t.Fatalf("agentAuthenticate KV.GetDel outage: status=%d body=%s, want 503 auth_unavailable", w.Code, w.Body.String())
	}

	gatesTable := "gates"
	fdrv.filter.Store(&gatesTable)
	fdrv.queryErr.Store(&storeDown)
	w = anon.do("POST", "/api/v1/agent/auth", map[string]any{"gate_id": g.ID, "challenge": ch, "signature": sig}, nil)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "auth_unavailable" {
		t.Fatalf("agentAuthenticate Gate.Get outage: status=%d body=%s, want 503 auth_unavailable", w.Code, w.Body.String())
	}

	gateTok := randomToken(32)
	if err := origKV.Set(ctx, "gate-token:"+digest(gateTok), itoa(g.ID), 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	gateHdr := map[string]string{"Authorization": "Bearer " + gateTok}
	gateTokPrefix := "gate-token:"
	fkv.getPrefix.Store(&gateTokPrefix)
	fkv.getErr.Store(&storeDown)
	w = anon.do("POST", "/api/v1/agent/heartbeat/v2", map[string]any{}, gateHdr)
	fkv.getErr.Store(nil)
	fkv.getPrefix.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "auth_unavailable" {
		t.Fatalf("agentAuth KV.Get outage: status=%d body=%s, want 503 auth_unavailable", w.Code, w.Body.String())
	}

	fdrv.filter.Store(&gatesTable)
	fdrv.queryErr.Store(&storeDown)
	w = anon.do("POST", "/api/v1/agent/heartbeat/v2", map[string]any{}, gateHdr)
	fdrv.queryErr.Store(nil)
	fdrv.filter.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "auth_unavailable" {
		t.Fatalf("agentAuth Gate.Get outage: status=%d body=%s, want 503 auth_unavailable", w.Code, w.Body.String())
	}

	// 4. consumePassSession (passLoginFinish): KV.GetDel 出错返回 503 session_unavailable。
	fkv.getDelErr.Store(&storeDown)
	w = anon.do("POST", "/api/v1/auth/passkey/finish", map[string]any{}, map[string]string{"X-Passkey-Token": "tok"})
	fkv.getDelErr.Store(nil)
	if w.Code != http.StatusServiceUnavailable || decode(t, w)["error"].(map[string]any)["code"] != "session_unavailable" {
		t.Fatalf("consumePassSession KV.GetDel outage: status=%d body=%s, want 503 session_unavailable", w.Code, w.Body.String())
	}
}

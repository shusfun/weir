package center

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
	"golang.org/x/crypto/ssh"
)

// assertGateBundleReached 断言请求确实通过了 installAuth 进入了 gateBundle 处理器（排除 404/401/403/429 及鉴权型 503）。
func assertGateBundleReached(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code == 200 {
		if !strings.Contains(w.Header().Get("Content-Type"), "application/gzip") {
			t.Fatalf("gate.tar.gz 200 with unexpected content-type = %q", w.Header().Get("Content-Type"))
		}
		return
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("gate.tar.gz %d non-json body = %q", w.Code, w.Body.String())
	}
	errObj, _ := body["error"].(map[string]any)
	errCode, _ := errObj["code"].(string)
	if (w.Code == 409 && errCode == "architecture_unavailable") || (w.Code == 503 && errCode == "bundle_unavailable") {
		return
	}
	t.Fatalf("gate.tar.gz did not reach gateBundle: code=%d body=%s", w.Code, w.Body.String())
}

func TestPublicSurfaceBeforeInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "center.json")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	token, err := Initialize(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, path, fstest.MapFS{"index.html": {Data: []byte("<!doctype html>console")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	anon := &testClient{t: t, router: s.Router()}

	if w := anon.do("GET", "/healthz", nil, nil); w.Code != 200 {
		t.Fatalf("healthz = %d %s", w.Code, w.Body.String())
	} else {
		body := decode(t, w)
		if body["status"] != "setup_required" || body["version"] != nil {
			t.Fatalf("uninstalled healthz = %v", body)
		}
	}

	if w := anon.do("GET", "/api/v1/setup/status", nil, nil); w.Code != 200 {
		t.Fatalf("setup status = %d %s", w.Code, w.Body.String())
	} else {
		body := decode(t, w)
		if body["installed"] != false || body["ready"] != false {
			t.Fatalf("uninstalled setup status = %v", body)
		}
		if _, leaked := body["default_sqlite_path"]; leaked {
			t.Fatalf("setup status leaked default_sqlite_path: %v", body)
		}
	}

	for name, hdr := range map[string]map[string]string{
		"missing": nil,
		"empty":   {"Authorization": "Bearer "},
		"wrong":   {"Authorization": "Bearer wrong-token"},
	} {
		if w := anon.do("POST", "/api/v1/setup/verify", map[string]any{}, hdr); w.Code != 401 {
			t.Fatalf("setup verify (%s) = %d %s", name, w.Code, w.Body.String())
		}
	}

	if w := anon.do("POST", "/api/v1/setup/verify", map[string]any{}, map[string]string{"Authorization": "Bearer " + token}); w.Code != 200 {
		t.Fatalf("setup verify valid = %d %s", w.Code, w.Body.String())
	} else {
		body := decode(t, w)
		if body["valid"] != true || body["default_sqlite_path"] != DefaultSQLitePath() {
			t.Fatalf("setup verify body = %v", body)
		}
	}

	for _, p := range []string{"/install/gate.sh", "/install/gate.tar.gz"} {
		if w := anon.do("GET", p, nil, nil); w.Code != 404 {
			t.Fatalf("uninstalled %s = %d %s", p, w.Code, w.Body.String())
		}
	}
}

func TestPublicSurfaceInstalledAndInstallAuth(t *testing.T) {
	_, admin := newInstalledServer(t)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "user@example.test", "password": "Passw0rd"}, 200)

	anon := &testClient{t: t, router: admin.router}
	regular := &testClient{t: t, router: admin.router}
	if w := regular.do("POST", "/api/v1/auth/login", map[string]string{"email": "user@example.test", "password": "Passw0rd"}, nil); w.Code != 200 {
		t.Fatalf("user login = %d %s", w.Code, w.Body.String())
	}

	// /healthz & /api/v1/setup/status never expose version or default_sqlite_path across anonymous, user, or admin.
	for name, tc := range map[string]*testClient{"anon": anon, "regular": regular, "admin": admin} {
		hz := mustJSON(t, tc, "GET", "/healthz", nil, 200)
		if hz["status"] != "ok" || hz["version"] != nil {
			t.Fatalf("%s healthz = %v", name, hz)
		}
		st := mustJSON(t, tc, "GET", "/api/v1/setup/status", nil, 200)
		if st["installed"] != true || st["ready"] != true {
			t.Fatalf("%s setup status = %v", name, st)
		}
		if _, leaked := st["default_sqlite_path"]; leaked {
			t.Fatalf("%s setup status leaked default_sqlite_path: %v", name, st)
		}
	}
	if w := anon.do("POST", "/api/v1/setup/verify", map[string]any{}, map[string]string{"Authorization": "Bearer anything"}); w.Code != 409 {
		t.Fatalf("installed setup verify = %d", w.Code)
	}

	// Anonymous, invalid Bearer tokens, and regular user all receive 404 on /install/gate.*
	for name, tc := range map[string]*testClient{"anon": anon, "regular": regular} {
		for _, p := range []string{"/install/gate.sh", "/install/gate.tar.gz"} {
			if w := tc.do("GET", p, nil, nil); w.Code != 404 {
				t.Fatalf("%s %s = %d %s", name, p, w.Code, w.Body.String())
			}
		}
	}
	for name, hdr := range map[string]map[string]string{
		"empty-bearer": {"Authorization": "Bearer "},
		"short-bearer": {"Authorization": "Bearer short"},
		"bogus-hex64":  {"Authorization": "Bearer " + strings.Repeat("a", 64)},
	} {
		for _, p := range []string{"/install/gate.sh", "/install/gate.tar.gz"} {
			if w := anon.do("GET", p, nil, hdr); w.Code != 404 {
				t.Fatalf("%s %s = %d %s", name, p, w.Code, w.Body.String())
			}
		}
	}

	// 1. RequireAdminMFA off: valid admin cookie with Session.MFA=false is authorized for /install/gate.*
	if w := admin.do("GET", "/install/gate.sh", nil, nil); w.Code != 200 {
		t.Fatalf("pre-mfa-policy admin gate.sh = %d %s", w.Code, w.Body.String())
	}
	assertGateBundleReached(t, admin.do("GET", "/install/gate.tar.gz", nil, nil))

	// 2. Enable RequireAdminMFA while keeping the SAME valid admin cookie (Session.MFA=false).
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/security", map[string]any{"totp_enabled": true, "passkey_enabled": true, "require_admin_mfa": true}, 200)
	// Confirm session cookie is still genuinely valid (/me succeeds) and blocked strictly due to missing MFA.
	mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)
	if w := admin.do("GET", "/api/v1/admin/users", nil, nil); w.Code != 403 || !strings.Contains(w.Body.String(), "mfa_enrollment_or_login_required") {
		t.Fatalf("admin without mfa /admin/users = %d %s", w.Code, w.Body.String())
	}
	for _, p := range []string{"/install/gate.sh", "/install/gate.tar.gz"} {
		if w := admin.do("GET", p, nil, nil); w.Code != 404 {
			t.Fatalf("valid admin cookie with Session.MFA=false %s = %d %s", p, w.Code, w.Body.String())
		}
	}

	// 3. Enroll TOTP and complete MFA login; MFA-verified admin session is now allowed again.
	totpRes := mustJSON(t, admin, "POST", "/api/v1/security/totp/setup", map[string]string{"password": "Passw0rd"}, 200)
	secret := totpRes["secret"].(string)
	opts := totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}
	now := time.Now()
	enrollCode, _ := totp.GenerateCodeCustom(secret, now, opts)
	mustJSON(t, admin, "POST", "/api/v1/security/totp/confirm", map[string]string{"code": enrollCode}, 200)

	mfaAdmin := &testClient{t: t, router: admin.router}
	mfaLogin := mustJSON(t, mfaAdmin, "POST", "/api/v1/auth/login", map[string]string{"email": "admin@example.test", "password": "Passw0rd"}, 200)
	mfaChallenge, _ := mfaLogin["challenge"].(string)
	if mfaChallenge == "" {
		t.Fatalf("expected MFA challenge for mfaAdmin, got %v", mfaLogin)
	}
	mfaCode, _ := totp.GenerateCodeCustom(secret, now.Add(30*time.Second), opts)
	mustJSON(t, mfaAdmin, "POST", "/api/v1/auth/mfa", map[string]string{"challenge": mfaChallenge, "code": mfaCode}, 200)

	if w := mfaAdmin.do("GET", "/install/gate.sh", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `Authorization: Bearer $token`) {
		t.Fatalf("mfa admin gate.sh = %d %s", w.Code, w.Body.String())
	}
	assertGateBundleReached(t, mfaAdmin.do("GET", "/install/gate.tar.gz", nil, nil))

	// Invite generates non-pipe header-based curl command; pair token grants access until consumed by /agent/pair.
	inv := mustJSON(t, mfaAdmin, "POST", "/api/v1/admin/gates/invite", map[string]string{"name": "Tokyo-Edge"}, 201)
	pairToken := inv["token"].(string)
	cmd := inv["command"].(string)
	if !strings.Contains(cmd, "Authorization: Bearer "+pairToken) || !strings.Contains(cmd, `[ -s "$f" ]`) || strings.Contains(cmd, "| ") || strings.Contains(cmd, "?token=") {
		t.Fatalf("invite command = %s", cmd)
	}
	pairHdr := map[string]string{"Authorization": "Bearer " + pairToken}
	if w := anon.do("GET", "/install/gate.sh", nil, pairHdr); w.Code != 200 {
		t.Fatalf("pair bearer gate.sh = %d %s", w.Code, w.Body.String())
	}
	assertGateBundleReached(t, anon.do("GET", "/install/gate.tar.gz", nil, pairHdr))

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if w := anon.do("POST", "/api/v1/agent/pair", contracts.PairRequest{
		Name:      "ignored",
		PublicKey: base64.StdEncoding.EncodeToString(pub),
		Token:     pairToken,
	}, nil); w.Code != 201 {
		t.Fatalf("pair = %d %s", w.Code, w.Body.String())
	}
	for _, p := range []string{"/install/gate.sh", "/install/gate.tar.gz"} {
		if w := anon.do("GET", p, nil, pairHdr); w.Code != 404 {
			t.Fatalf("%s after pair consumed = %d %s", p, w.Code, w.Body.String())
		}
	}
}

func TestInviteGateOriginValidation(t *testing.T) {
	s, admin := newInstalledServer(t)

	doLoopbackHTTP := func(method, targetURL string, payload any, forwardedHost string) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, targetURL, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set("Content-Type", "application/json")
		if forwardedHost != "" {
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("X-Forwarded-Host", forwardedHost)
		}
		req.AddCookie(admin.cookie)
		w := httptest.NewRecorder()
		admin.router.ServeHTTP(w, req)
		return w
	}

	// 1. Center-origin registration & install/invite endpoints must normalize trailing DNS root dots
	// and reject loopback/unspecified equivalents on both registration and install/invite paths.
	for _, origin := range []string{"https://localhost.", "https://a.localhost.", "https://LOCALHOST.", "https://127.0.0.1.", "https://0.0.0.0.", "https://example.com#frag"} {
		host := strings.TrimPrefix(origin, "https://")
		host, _, _ = strings.Cut(host, "#")
		w := doLoopbackHTTP("PUT", "http://127.0.0.1:19810/api/v1/admin/center-origin", map[string]string{"origin": origin}, host)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_origin") {
			t.Fatalf("put center-origin with invalid origin %q = %d %s, want 400 invalid_origin", origin, w.Code, w.Body.String())
		}
	}

	for _, target := range []string{
		"http://127.0.0.1:19810/api/v1/admin/gates/invite",
		"https://127.0.0.1:22341/api/v1/admin/gates/invite",
		"https://localhost:22341/api/v1/admin/gates/invite",
		"https://a.localhost/api/v1/admin/gates/invite",
		"https://[::1]:22341/api/v1/admin/gates/invite",
		"https://0.0.0.0/api/v1/admin/gates/invite",
		"https://localhost./api/v1/admin/gates/invite",
		"https://a.localhost./api/v1/admin/gates/invite",
		"https://LOCALHOST./api/v1/admin/gates/invite",
		"https://127.0.0.1./api/v1/admin/gates/invite",
		"https://0.0.0.0./api/v1/admin/gates/invite",
		"https://localhost../api/v1/admin/gates/invite",
		"https://./api/v1/admin/gates/invite",
	} {
		var w *httptest.ResponseRecorder
		if strings.HasPrefix(target, "http://127.0.0.1") {
			w = doLoopbackHTTP("POST", target, map[string]string{"name": "Blocked-VPS"}, "")
		} else {
			w = admin.do("POST", target, map[string]string{"name": "Blocked-VPS"}, nil)
		}
		if w.Code != 409 || !strings.Contains(w.Body.String(), "center_origin_required") {
			t.Fatalf("invite via %s = %d %s, want 409 center_origin_required", target, w.Code, w.Body.String())
		}
	}
	if keys, err := s.Store.KV.Keys(t.Context(), "pair:", 10); err != nil || len(keys) != 0 {
		t.Fatalf("expected no orphaned pair tokens on rejected invite, keys=%v err=%v", keys, err)
	}

	// Verify sshInstall also rejects trailing-dot loopback recorded origins.
	f := newFakeSSH(t, s, "origin-ssh-Pa55", func(_ string, _ ssh.Channel) int { return 0 })
	sshTarget := map[string]any{"host": "203.0.113.30", "port": 22, "user": "root", "password": "origin-ssh-Pa55"}
	probe := mustJSON(t, admin, "POST", "/api/v1/admin/gates/ssh/probe", sshTarget, 200)
	for _, badOrigin := range []string{"https://localhost.", "https://a.localhost.", "https://127.0.0.1.", "https://example.com#frag"} {
		s.SetOriginForTest(badOrigin)
		body := map[string]any{"name": "Blocked-SSH", "fingerprint": probe["fingerprint"].(string)}
		for k, v := range sshTarget {
			body[k] = v
		}
		if w := admin.do("POST", "/api/v1/admin/gates/ssh/install", body, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "center_origin_required") {
			t.Fatalf("sshInstall with %q = %d %s, want 409 center_origin_required", badOrigin, w.Code, w.Body.String())
		}
	}
	select {
	case cmd := <-f.cmds:
		t.Fatalf("unexpected SSH command on rejected origin: %s", cmd)
	default:
	}

	// 2. Record HTTPS center-origin: both SSH tunnel loopback request and a different management HTTPS host
	// must emit the recorded center-origin URL rather than the request host.
	s.SetOriginForTest("https://center.example.test")

	tunnelW := doLoopbackHTTP("POST", "http://127.0.0.1:19810/api/v1/admin/gates/invite", map[string]string{"name": "Tunnel-VPS"}, "")
	if tunnelW.Code != 201 {
		t.Fatalf("tunnel invite with recorded origin = %d %s", tunnelW.Code, tunnelW.Body.String())
	}
	tunnelCmd := decode(t, tunnelW)["command"].(string)
	if !strings.Contains(tunnelCmd, "'https://center.example.test/install/gate.sh'") || strings.Contains(tunnelCmd, "127.0.0.1") || strings.Contains(tunnelCmd, "| ") {
		t.Fatalf("tunnel invite command = %s", tunnelCmd)
	}

	altHostW := admin.do("POST", "https://ops-entry.example.test/api/v1/admin/gates/invite", map[string]string{"name": "Alt-Host-VPS"}, nil)
	if altHostW.Code != 201 {
		t.Fatalf("alt host invite = %d %s", altHostW.Code, altHostW.Body.String())
	}
	altCmd := decode(t, altHostW)["command"].(string)
	if !strings.Contains(altCmd, "'https://center.example.test/install/gate.sh'") || strings.Contains(altCmd, "ops-entry.example.test") {
		t.Fatalf("alt host invite command = %s", altCmd)
	}
}

func TestCenterOriginLoadFailureNotCached(t *testing.T) {
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	g.sendHeartbeat(contracts.Heartbeat{Version: "test", Hostname: "origin-recovery", Arch: "amd64"})

	mustJSON(t, admin, "PUT", "https://recorded.example.test/api/v1/admin/center-origin", map[string]string{"origin": "https://recorded.example.test"}, 200)

	const password = "origin-retry-Pa55"
	f := newFakeSSH(t, s, password, func(_ string, _ ssh.Channel) int { return 0 })
	sshTarget := map[string]any{"host": "203.0.113.31", "port": 22, "user": "root", "password": password}
	probe := mustJSON(t, admin, "POST", "/api/v1/admin/gates/ssh/probe", sshTarget, 200)

	// Force cold-load of center-origin while injecting a transient DB failure on the setting lookup.
	s.origin.Lock()
	s.origin.value, s.origin.loaded = "", false
	s.origin.Unlock()

	var inject atomic.Bool
	inject.Store(true)
	s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			v, err := next.Query(ctx, q)
			if err == nil && inject.Load() {
				if rows, ok := v.([]*ent.Setting); ok {
					for _, r := range rows {
						if r.Key == originSettingKey {
							return nil, errors.New("db temporarily unavailable")
						}
					}
				}
			}
			return v, err
		})
	}))

	// 1. Transient failure must abort both inviteGate and sshInstall with 503 origin_unavailable,
	// without falling back to the request host or caching loaded=true.
	if w := admin.do("POST", "https://backup-admin.example.test/api/v1/admin/gates/invite", map[string]string{"name": "Fail-Invite"}, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "origin_unavailable") {
		t.Fatalf("invite during DB outage = %d %s, want 503 origin_unavailable", w.Code, w.Body.String())
	}
	if keys, err := s.Store.KV.Keys(t.Context(), "pair:", 10); err != nil || len(keys) != 0 {
		t.Fatalf("unexpected pair tokens issued during outage: keys=%v err=%v", keys, err)
	}

	sshBody := map[string]any{"name": "Fail-SSH", "fingerprint": probe["fingerprint"].(string), "host": "203.0.113.31", "port": 22, "user": "root", "password": password}
	if w := admin.do("POST", "https://backup-admin.example.test/api/v1/admin/gates/ssh/install", sshBody, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "origin_unavailable") {
		t.Fatalf("sshInstall during DB outage = %d %s, want 503 origin_unavailable", w.Code, w.Body.String())
	}

	if w := admin.do("GET", "https://backup-admin.example.test/install/gate.sh", nil, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "origin_unavailable") {
		t.Fatalf("/install/gate.sh during DB outage = %d %s, want 503 origin_unavailable", w.Code, w.Body.String())
	}

	// 2. Recover DB: subsequent requests must retry loading and recover https://recorded.example.test.
	inject.Store(false)
	inv := mustJSON(t, admin, "POST", "https://backup-admin.example.test/api/v1/admin/gates/invite", map[string]string{"name": "Recovered-Invite"}, 201)
	cmd := inv["command"].(string)
	if !strings.Contains(cmd, "'https://recorded.example.test/install/gate.sh'") || strings.Contains(cmd, "backup-admin.example.test") {
		t.Fatalf("recovered invite command = %s", cmd)
	}

	sshRes := mustJSON(t, admin, "POST", "https://backup-admin.example.test/api/v1/admin/gates/ssh/install", sshBody, 202)
	id := sshRes["job"].(map[string]any)["id"].(string)
	t.Cleanup(func() {
		_ = s.jobs.Cancel(jobViewer{admin: true}, id)
		wCtx, wCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer wCancel()
		s.jobs.Wait(wCtx, id)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	select {
	case sshCmd := <-f.cmds:
		if !strings.Contains(sshCmd, "'https://recorded.example.test/install/gate.sh'") || strings.Contains(sshCmd, "backup-admin.example.test") {
			t.Fatalf("recovered ssh command = %s", sshCmd)
		}
	case <-ctx.Done():
		t.Fatalf("recovered ssh job %s never ran the install command", id)
	}
}

func TestPublicSurfaceStatusBoard(t *testing.T) {
	// Pre-install: /api/v1/pages/:slug/status must return 503 setup_required.
	dir := t.TempDir()
	path := filepath.Join(dir, "center.json")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Initialize(path, cfg); err != nil {
		t.Fatal(err)
	}
	if cfg, err = LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	preSrv, err := New(cfg, path, fstest.MapFS{"index.html": {Data: []byte("<!doctype html>console")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(preSrv.Close)
	preAnon := &testClient{t: t, router: preSrv.Router()}
	if w := preAnon.do("GET", "/api/v1/pages/demo/status", nil, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "setup_required") {
		t.Fatalf("pre-install status = %d %s", w.Code, w.Body.String())
	}

	// Installed server: test non-enumeration (N2) and admin/MFA enforcement.
	_, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "user@example.test", "password": "Passw0rd"}, 200)
	regular := &testClient{t: t, router: admin.router}
	if w := regular.do("POST", "/api/v1/auth/login", map[string]string{"email": "user@example.test", "password": "Passw0rd"}, nil); w.Code != 200 {
		t.Fatalf("user login = %d %s", w.Code, w.Body.String())
	}
	anon := &testClient{t: t, router: admin.router}

	// Disabled page and disabled status_board.
	draft := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{
		"slug": "draft-board",
		"data": map[string]any{
			"enabled": false,
			"title":   "Draft",
			"status_board": map[string]any{
				"enabled": true,
				"gates":   []any{map[string]any{"gate_id": g.id, "public_label": "HK-Public", "region": "HK"}},
			},
		},
	}, 200)
	draftID := int(draft["id"].(float64))

	offBoard := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{
		"slug": "off-board",
		"data": map[string]any{
			"enabled": true,
			"title":   "Off",
			"status_board": map[string]any{
				"enabled": false,
			},
		},
	}, 200)
	_ = offBoard

	tokenBoard := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{
		"slug": "token-board",
		"data": map[string]any{
			"enabled": true,
			"title":   "Token Board",
			"status_board": map[string]any{
				"enabled":       true,
				"require_token": true,
				"gates":         []any{map[string]any{"gate_id": g.id, "public_label": "HK-Public", "region": "HK"}},
			},
		},
	}, 200)
	validToken, _ := tokenBoard["status_token"].(string)
	if validToken == "" {
		t.Fatalf("expected initial status_token on create, got %v", tokenBoard)
	}

	assertStatus404 := func(name, reqPath string, hdr map[string]string) {
		t.Helper()
		w := anon.do("GET", reqPath, nil, hdr)
		if w.Code != 404 {
			t.Fatalf("%s status = %d %s, want 404", name, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Fatalf("%s Cache-Control = %q, want private, no-store", name, got)
		}
		if got := w.Header().Get("Vary"); got != "X-Weir-Status-Token" {
			t.Fatalf("%s Vary = %q, want X-Weir-Status-Token", name, got)
		}
		body := decode(t, w)
		errObj, _ := body["error"].(map[string]any)
		if errObj["code"] != "page_not_found" {
			t.Fatalf("%s error code = %v, want page_not_found", name, body)
		}
	}

	// All missing/disabled/unauthorized conditions must be indistinguishable (404 page_not_found).
	assertStatus404("nonexistent-slug", "/api/v1/pages/missing-slug/status", nil)
	assertStatus404("invalid-slug", "/api/v1/pages/Bad_Slug/status", nil)
	assertStatus404("disabled-page", "/api/v1/pages/draft-board/status", nil)
	assertStatus404("disabled-board", "/api/v1/pages/off-board/status", nil)
	assertStatus404("missing-token", "/api/v1/pages/token-board/status", nil)
	assertStatus404("wrong-token", "/api/v1/pages/token-board/status", map[string]string{"X-Weir-Status-Token": "wrong-token"})
	assertStatus404("query-token", "/api/v1/pages/token-board/status?token="+validToken, nil)
	assertStatus404("query-header-name", "/api/v1/pages/token-board/status?X-Weir-Status-Token="+validToken, nil)

	// Valid header token returns 200 with Cache-Control and Vary headers.
	w := anon.do("GET", "/api/v1/pages/token-board/status", nil, map[string]string{"X-Weir-Status-Token": validToken})
	if w.Code != 200 {
		t.Fatalf("valid token status = %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("200 Cache-Control = %q, want private, no-store", got)
	}
	if got := w.Header().Get("Vary"); got != "X-Weir-Status-Token" {
		t.Fatalf("200 Vary = %q, want X-Weir-Status-Token", got)
	}

	// Non-admin user cannot rotate status token or save public pages.
	if r := regular.do("POST", "/api/v1/admin/public-pages/"+itoa(draftID)+"/status-token/rotate", nil, nil); r.Code != 403 {
		t.Fatalf("regular user rotate = %d %s", r.Code, r.Body.String())
	}
	if r := anon.do("POST", "/api/v1/admin/public-pages/"+itoa(draftID)+"/status-token/rotate", nil, nil); r.Code != 401 {
		t.Fatalf("anon rotate = %d %s", r.Code, r.Body.String())
	}
}

package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"github.com/shusfun/weir/internal/store/ent/user"
)

func seedSessionUser(t *testing.T, s *Server, email, rawPassword string, role user.Role, weak *bool, reason string) *entUser {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(rawPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	create := s.Store.Ent.User.Create().
		SetEmail(email).
		SetPasswordHash(string(hash)).
		SetRole(role).
		SetEnabled(true)
	if weak != nil {
		create.SetPasswordWeak(*weak).SetPasswordWeakReason(reason)
	}
	return create.SaveX(t.Context())
}

func cookieHeaderMap(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestSessionSlidingRenewalLifecycle(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 1. 刚登录/安装的会话具备 30 天 TTL，且 24 小时内重复请求不触发重写。
	if admin.cookie == nil || admin.cookie.MaxAge < int((30*24*time.Hour-time.Minute).Seconds()) {
		t.Fatalf("expected ~30d initial session cookie, got %+v", admin.cookie)
	}
	sessions := decode(t, admin.do("GET", "/api/v1/sessions", nil, nil))
	items := sessions["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["expires_in"].(float64) < float64(29*86400) {
		t.Fatalf("expected ~30d expires_in in sessions list, got %v", sessions)
	}
	wSame := admin.do("GET", "/api/v1/me", nil, nil)
	if wSame.Code != 200 {
		t.Fatalf("GET /me = %d %s", wSame.Code, wSame.Body.String())
	}
	if cookieHeaderMap(wSame, sessionCookie) != nil {
		t.Fatalf("expected no Set-Cookie within 24h renew throttle, got %v", wSame.Result().Cookies())
	}

	uid, token, ok := parseSessionCookie(admin.cookie.Value)
	if !ok {
		t.Fatalf("invalid admin cookie: %q", admin.cookie.Value)
	}
	key := sessionKey(uid, token)

	// 2. 超过 24h 后下一次访问触发滑动续期，并把 ExpiresAt 与 Cookie MaxAge 顺延至 ~30d。
	now := time.Now().UTC()
	aged := Session{
		UserID:      uid,
		MFA:         false,
		CreatedAt:   now.Add(-5 * 24 * time.Hour),
		ExpiresAt:   now.Add(25 * 24 * time.Hour),
		LastRenewed: now.Add(-25 * time.Hour),
		IP:          "127.0.0.1",
	}
	raw, _ := json.Marshal(aged)
	if err := s.Store.KV.Set(ctx, key, string(raw), 25*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	wRenew := admin.do("GET", "/api/v1/me", nil, nil)
	if wRenew.Code != 200 {
		t.Fatalf("GET /me on aged session = %d %s", wRenew.Code, wRenew.Body.String())
	}
	renewedCookie := cookieHeaderMap(wRenew, sessionCookie)
	if renewedCookie == nil || renewedCookie.MaxAge < int((30*24*time.Hour-time.Minute).Seconds()) {
		t.Fatalf("expected renewed ~30d Set-Cookie, got %+v", renewedCookie)
	}
	storedRaw, found, err := s.Store.KV.Get(ctx, key)
	if err != nil || !found {
		t.Fatalf("session missing after renewal: found=%v err=%v", found, err)
	}
	var updatedSess Session
	if err := json.Unmarshal([]byte(storedRaw), &updatedSess); err != nil {
		t.Fatal(err)
	}
	if time.Until(updatedSess.ExpiresAt) < 29*24*time.Hour || updatedSess.LastRenewed.Sub(aged.LastRenewed) < 24*time.Hour {
		t.Fatalf("expected extended KV expiry and updated LastRenewed, got %+v", updatedSess)
	}

	// 3. 升级前的 24h 旧会话（剩余 <= 15d）即便 LastRenewed 较近也立刻续期到 30d。
	legacy := Session{
		UserID:    uid,
		MFA:       false,
		CreatedAt: now.Add(-4 * time.Hour),
		ExpiresAt: now.Add(20 * time.Hour),
		IP:        "127.0.0.1",
	}
	raw, _ = json.Marshal(legacy)
	if err := s.Store.KV.Set(ctx, key, string(raw), 20*time.Hour); err != nil {
		t.Fatal(err)
	}
	wLegacy := admin.do("GET", "/api/v1/me", nil, nil)
	if wLegacy.Code != 200 {
		t.Fatalf("GET /me legacy 24h session = %d", wLegacy.Code)
	}
	legacyCookie := cookieHeaderMap(wLegacy, sessionCookie)
	if legacyCookie == nil || legacyCookie.MaxAge < int((29*24*time.Hour).Seconds()) {
		t.Fatalf("legacy 24h session should immediately upgrade to ~30d, got %+v", legacyCookie)
	}

	// 4. 接近 90 天绝对上限时截断到 CreatedAt + 90d，达到上限后不再重复重写。
	createdCap := now.Add(-70 * 24 * time.Hour)
	nearCap := Session{
		UserID:      uid,
		MFA:         false,
		CreatedAt:   createdCap,
		ExpiresAt:   now.Add(10 * 24 * time.Hour),
		LastRenewed: now.Add(-25 * time.Hour),
		IP:          "127.0.0.1",
	}
	raw, _ = json.Marshal(nearCap)
	if err := s.Store.KV.Set(ctx, key, string(raw), 10*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	wCap := admin.do("GET", "/api/v1/me", nil, nil)
	if wCap.Code != 200 {
		t.Fatalf("GET /me near 90d cap = %d", wCap.Code)
	}
	capCookie := cookieHeaderMap(wCap, sessionCookie)
	if capCookie == nil || capCookie.MaxAge > int((20*24*time.Hour+time.Minute).Seconds()) || capCookie.MaxAge < int((19*24*time.Hour).Seconds()) {
		t.Fatalf("expected capped ~20d Set-Cookie, got %+v", capCookie)
	}
	// 再次强制把 LastRenewed 往前挪但 ExpiresAt 已贴着 CreatedAt+90d：不应反复重写 Cookie。
	storedRaw, _, _ = s.Store.KV.Get(ctx, key)
	_ = json.Unmarshal([]byte(storedRaw), &updatedSess)
	updatedSess.LastRenewed = now.Add(-48 * time.Hour)
	raw, _ = json.Marshal(updatedSess)
	_ = s.Store.KV.Set(ctx, key, string(raw), 20*24*time.Hour)
	wAlreadyAtCap := admin.do("GET", "/api/v1/me", nil, nil)
	if wAlreadyAtCap.Code != 200 || cookieHeaderMap(wAlreadyAtCap, sessionCookie) != nil {
		t.Fatalf("session already at 90d cap should not rewrite cookie: status=%d cookies=%v", wAlreadyAtCap.Code, wAlreadyAtCap.Result().Cookies())
	}

	// 5. 同账户创建第二条已超 90 天绝对上限的会话：authenticate 与 dsh validGrant 拒绝、sessions 不展示。
	otherClient := &testClient{t: t, router: admin.router}
	if w := otherClient.do("POST", "/api/v1/auth/login", map[string]string{"email": "admin@example.test", "password": "Passw0rd"}, nil); w.Code != 200 {
		t.Fatalf("second login = %d", w.Code)
	}
	_, otherTok, _ := parseSessionCookie(otherClient.cookie.Value)
	otherKey := sessionKey(uid, otherTok)
	overCap := Session{
		UserID:      uid,
		MFA:         false,
		CreatedAt:   now.Add(-91 * 24 * time.Hour),
		ExpiresAt:   now.Add(5 * 24 * time.Hour),
		LastRenewed: now.Add(-25 * time.Hour),
		IP:          "198.51.100.2",
	}
	raw, _ = json.Marshal(overCap)
	_ = s.Store.KV.Set(ctx, otherKey, string(raw), 5*24*time.Hour)
	if w := otherClient.do("GET", "/api/v1/me", nil, nil); w.Code != 401 || decode(t, w)["error"].(map[string]any)["code"] != "session_expired" {
		t.Fatalf("over 90d cap must expire: %d %s", w.Code, w.Body.String())
	}
	reqDSH := httptest.NewRequest(http.MethodGet, "https://dsh.example.com/", nil)
	if s.validGrant(reqDSH, dshGrant{UserID: uid, SessionKey: otherKey}) {
		t.Fatal("dsh validGrant accepted session past 90d max cap")
	}
	if list := decode(t, admin.do("GET", "/api/v1/sessions", nil, nil)); list["all_total"] != float64(1) {
		t.Fatalf("over-90d session should not appear in active sessions list: %v", list)
	}

	// 6. 退出登录不续期，只清除会话与 Cookie。
	logoutSess := Session{
		UserID:      uid,
		MFA:         false,
		CreatedAt:   now.Add(-5 * 24 * time.Hour),
		ExpiresAt:   now.Add(25 * 24 * time.Hour),
		LastRenewed: now.Add(-48 * time.Hour),
		IP:          "127.0.0.1",
	}
	raw, _ = json.Marshal(logoutSess)
	_ = s.Store.KV.Set(ctx, key, string(raw), 25*24*time.Hour)
	wOut := admin.do("POST", "/api/v1/auth/logout", nil, nil)
	if wOut.Code != 200 {
		t.Fatalf("logout = %d", wOut.Code)
	}
	for _, c := range wOut.Result().Cookies() {
		if c.Name == sessionCookie && c.MaxAge >= 0 {
			t.Fatalf("logout must not emit positive Set-Cookie: %+v", c)
		}
	}
	if _, stillFound, _ := s.Store.KV.Get(ctx, key); stillFound {
		t.Fatal("logout must delete KV session")
	}
}

func TestAssessAccountPasswordMatrix(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		name       string
		password   string
		email      string
		wantWeak   bool
		wantReason string
	}{
		{"empty", "", "u@example.com", true, weakReasonTooShort},
		{"short_6", "Ab1!xy", "u@example.com", true, weakReasonTooShort},
		{"short_cjk", "密码哈哈12", "u@example.com", true, weakReasonTooShort},
		{"common_passw0rd_case", "Passw0rd", "u@example.com", true, weakReasonCommon},
		{"common_spaces", "  admin123  ", "u@example.com", true, weakReasonCommon},
		{"contains_local_part", "MyAlice#2026", "Alice@Example.com", true, weakReasonContainsMail},
		{"contains_full_email", "x_u@a.co_y", "u@a.co", true, weakReasonContainsMail},
		{"short_local_exempt", "ab#9Strong", "ab@example.com", false, ""},
		{"repeated_single", "aaaaaaaa", "u@example.com", true, weakReasonSequence},
		{"repeated_two_distinct", "abababab", "u@example.com", true, weakReasonSequence},
		{"periodic_3", "123123123", "u@example.com", true, weakReasonSequence},
		{"seq_digits_asc", "23456789", "u@example.com", true, weakReasonSequence},
		{"seq_alpha_desc", "HgFeDcBa", "u@example.com", true, weakReasonSequence},
		{"seq_keyboard", "sdfghjkl", "u@example.com", true, weakReasonSequence},
		{"single_class_digits", "19283746", "u@example.com", true, weakReasonSingleClass},
		{"single_class_lower_short", "azmqlpwo", "u@example.com", true, weakReasonSingleClass},
		{"single_class_cjk_short", "中文密码安全很强", "u@example.com", true, weakReasonSingleClass},
		{"passphrase_12_exempt", "correcthorse", "u@example.com", false, ""},
		{"passphrase_cjk_12_exempt", "中文密码安全很强呀长口令", "u@example.com", false, ""},
		{"strong_mixed", "Weir#Strong2026", "u@example.com", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotWeak, gotReason := assessAccountPassword(tc.password, tc.email)
			if gotWeak != tc.wantWeak || gotReason != tc.wantReason {
				t.Fatalf("assessAccountPassword(%q, %q) = (%v, %q), want (%v, %q)",
					tc.password, tc.email, gotWeak, gotReason, tc.wantWeak, tc.wantReason)
			}
		})
	}
}

func TestWeakPasswordEndToEndRemindOnly(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	// 1. 历史老用户 PasswordWeak 为 nil：登录弱密码不被拦截，且在登录时回填标记。
	legacyWeak := seedSessionUser(t, s, "legacy-weak@example.test", "123456", user.RoleUser, nil, "")
	if legacyWeak.PasswordWeak != nil {
		t.Fatalf("expected nil PasswordWeak before login, got %v", legacyWeak.PasswordWeak)
	}
	legacyClient := &testClient{t: t, router: admin.router}
	wLogin := legacyClient.do("POST", "/api/v1/auth/login", map[string]string{"email": legacyWeak.Email, "password": "123456"}, nil)
	if wLogin.Code != 200 {
		t.Fatalf("weak password login must not be blocked: %d %s", wLogin.Code, wLogin.Body.String())
	}
	loginBody := decode(t, wLogin)
	if uView := loginBody["user"].(map[string]any); uView["password_weak"] != true || uView["password_weak_reason"] != weakReasonTooShort {
		t.Fatalf("unexpected login user view: %v", uView)
	}
	meBody := decode(t, legacyClient.do("GET", "/api/v1/me", nil, nil))
	if meBody["password_weak"] != true || meBody["password_weak_reason"] != weakReasonTooShort {
		t.Fatalf("unexpected /me body: %v", meBody)
	}
	reloaded := s.Store.Ent.User.GetX(ctx, legacyWeak.ID)
	if reloaded.PasswordWeak == nil || !*reloaded.PasswordWeak || reloaded.PasswordWeakReason != weakReasonTooShort {
		t.Fatalf("expected persisted weak flag on user: %+v", reloaded)
	}

	// 历史强密码老用户登录后落库为 false。
	legacyStrong := seedSessionUser(t, s, "legacy-strong@example.test", "Weir#Strong2026", user.RoleUser, nil, "")
	strongClient := &testClient{t: t, router: admin.router}
	if w := strongClient.do("POST", "/api/v1/auth/login", map[string]string{"email": legacyStrong.Email, "password": "Weir#Strong2026"}, nil); w.Code != 200 {
		t.Fatalf("strong login = %d", w.Code)
	}
	meStrong := decode(t, strongClient.do("GET", "/api/v1/me", nil, nil))
	if meStrong["password_weak"] != false || meStrong["password_weak_reason"] != "" {
		t.Fatalf("expected strong user view, got %v", meStrong)
	}

	// 2. 开启 TOTP 的弱密码账号：在 MFA 前即评估落库，MFA 完成后返回真实状态。
	setupResp := decode(t, legacyClient.do("POST", "/api/v1/security/totp/setup", map[string]string{"password": "123456"}, nil))
	secret := setupResp["secret"].(string)
	totpCode, _ := totp.GenerateCodeCustom(secret, time.Now(), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	confirmResp := decode(t, legacyClient.do("POST", "/api/v1/security/totp/confirm", map[string]string{"code": totpCode}, nil))
	recoveryCode := confirmResp["recovery_codes"].([]any)[0].(string)

	mfaClient := &testClient{t: t, router: admin.router}
	// 清回 nil 模拟老 TOTP 账号首次登录弱密码。
	s.Store.Ent.User.UpdateOneID(legacyWeak.ID).ClearPasswordWeak().SetPasswordWeakReason("").ExecX(ctx)
	mfaLogin := decode(t, mfaClient.do("POST", "/api/v1/auth/login", map[string]string{"email": legacyWeak.Email, "password": "123456"}, nil))
	if mfaLogin["mfa_required"] != true {
		t.Fatalf("expected mfa_required, got %v", mfaLogin)
	}
	reloaded = s.Store.Ent.User.GetX(ctx, legacyWeak.ID)
	if reloaded.PasswordWeak == nil || !*reloaded.PasswordWeak || reloaded.PasswordWeakReason != weakReasonTooShort {
		t.Fatalf("expected weak flag persisted before MFA branch, got %+v", reloaded)
	}
	mfaDone := decode(t, mfaClient.do("POST", "/api/v1/auth/mfa", map[string]string{"challenge": mfaLogin["challenge"].(string), "code": recoveryCode}, nil))
	if uView := mfaDone["user"].(map[string]any); uView["password_weak"] != true || uView["password_weak_reason"] != weakReasonTooShort {
		t.Fatalf("expected weak flag in completeMFA view, got %v", uView)
	}

	// 3. 改密：少于 6 位仍走硬底线拦截；改成另一个弱密码允许并更新原因；改成强密码清除标记。
	// 注：reauth 在校验新密码前执行，故本次也会消耗 recovery_codes[1]。
	badPolicy := mfaClient.do("POST", "/api/v1/security/password", map[string]string{"password": "123456", "code": confirmResp["recovery_codes"].([]any)[1].(string), "new_password": "12345"}, nil)
	if badPolicy.Code != 400 || decode(t, badPolicy)["error"].(map[string]any)["code"] != "password_policy" {
		t.Fatalf("5-char password should still be rejected: %d %s", badPolicy.Code, badPolicy.Body.String())
	}
	if w := mfaClient.do("POST", "/api/v1/security/password", map[string]string{"password": "123456", "code": confirmResp["recovery_codes"].([]any)[2].(string), "new_password": "12345678"}, nil); w.Code != 200 {
		t.Fatalf("changing to 8-char common weak password must succeed: %d %s", w.Code, w.Body.String())
	}
	reloaded = s.Store.Ent.User.GetX(ctx, legacyWeak.ID)
	if reloaded.PasswordWeak == nil || !*reloaded.PasswordWeak || reloaded.PasswordWeakReason != weakReasonCommon {
		t.Fatalf("expected common_password persisted after changePassword, got %+v", reloaded)
	}
	// 重新登录后再改为强密码，标记清除。
	mfaClient2 := &testClient{t: t, router: admin.router}
	mfaL2 := decode(t, mfaClient2.do("POST", "/api/v1/auth/login", map[string]string{"email": legacyWeak.Email, "password": "12345678"}, nil))
	mfaClient2.do("POST", "/api/v1/auth/mfa", map[string]string{"challenge": mfaL2["challenge"].(string), "code": confirmResp["recovery_codes"].([]any)[3].(string)}, nil)
	if w := mfaClient2.do("POST", "/api/v1/security/password", map[string]string{"password": "12345678", "code": confirmResp["recovery_codes"].([]any)[4].(string), "new_password": "Weir#Strong2026"}, nil); w.Code != 200 {
		t.Fatalf("changing to strong password failed: %d %s", w.Code, w.Body.String())
	}
	reloaded = s.Store.Ent.User.GetX(ctx, legacyWeak.ID)
	if reloaded.PasswordWeak == nil || *reloaded.PasswordWeak || reloaded.PasswordWeakReason != "" {
		t.Fatalf("expected weak flag cleared after strong password, got %+v", reloaded)
	}

	// 4. 管理员创建/编辑用户：自动生成密码为强密码；手动设弱密码允许但落库；编辑改强密码清除。
	autoUser := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "auto-gen@example.test"}, 200)
	if autoUser["password_weak"] != false || autoUser["password_weak_reason"] != "" {
		t.Fatalf("auto generated user password should be strong: %v", autoUser)
	}
	manualWeak := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "manual-weak@example.test", "password": "123456"}, 200)
	if manualWeak["password_weak"] != true || manualWeak["password_weak_reason"] != weakReasonTooShort {
		t.Fatalf("manual weak user password = %v", manualWeak)
	}
	uidManual := int(manualWeak["id"].(float64))
	editedStrong := mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uidManual), map[string]any{"password": "Weir#Strong2026"}, 200)
	if editedStrong["password_weak"] != false || editedStrong["password_weak_reason"] != "" {
		t.Fatalf("expected weak cleared on admin PATCH strong password, got %v", editedStrong)
	}

	// 5. 脏值清洗：false 配非空 reason 时 userView 不外泄矛盾 reason；true 配空 reason 保留 weak=true。
	s.Store.Ent.User.UpdateOneID(uidManual).SetPasswordWeak(false).SetPasswordWeakReason(weakReasonTooShort).ExecX(ctx)
	dirtyClean := userView(s.Store.Ent.User.GetX(ctx, uidManual))
	if dirtyClean["password_weak"] != false || dirtyClean["password_weak_reason"] != "" {
		t.Fatalf("expected empty reason when password_weak=false, got %v", dirtyClean)
	}
	s.Store.Ent.User.UpdateOneID(uidManual).SetPasswordWeak(true).SetPasswordWeakReason("").ExecX(ctx)
	dirtyTrue := userView(s.Store.Ent.User.GetX(ctx, uidManual))
	if dirtyTrue["password_weak"] != true || dirtyTrue["password_weak_reason"] != "" {
		t.Fatalf("expected weak=true even with empty reason, got %v", dirtyTrue)
	}

	// 6. 邮箱重设密码与自助注册同样持久化强弱状态（且不阻断弱密码）。
	mail := &fakeMail{}
	s.Mail = mail
	anon := &testClient{t: t, router: admin.router}
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/smtp", map[string]any{"host": "smtp.example.test", "port": 465, "username": "u", "password": "smtp-secret", "from": "noreply@example.test", "use_tls": true}, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/security", map[string]any{"totp_enabled": true, "passkey_enabled": true, "registration_enabled": true, "email_verification": true}, 200)
	mustJSON(t, anon, "POST", "/api/v1/auth/email", map[string]any{"email": "reg-weak@example.test", "purpose": "register"}, 200)
	mustJSON(t, anon, "POST", "/api/v1/auth/register", map[string]any{"email": "reg-weak@example.test", "password": "111111", "code": mail.lastCode(t)}, 201)
	regUser := s.Store.Ent.User.Query().Where(user.EmailEQ("reg-weak@example.test")).OnlyX(ctx)
	if regUser.PasswordWeak == nil || !*regUser.PasswordWeak || regUser.PasswordWeakReason != weakReasonTooShort {
		t.Fatalf("registered weak user flags = %+v", regUser)
	}
	mustJSON(t, anon, "POST", "/api/v1/auth/email", map[string]any{"email": "manual-weak@example.test", "purpose": "reset"}, 200)
	mustJSON(t, anon, "POST", "/api/v1/auth/reset", map[string]any{"email": "manual-weak@example.test", "password": "Weir#Strong2026", "code": mail.lastCode(t)}, 200)
	resetUser := s.Store.Ent.User.GetX(ctx, uidManual)
	if resetUser.PasswordWeak == nil || *resetUser.PasswordWeak || resetUser.PasswordWeakReason != "" {
		t.Fatalf("reset to strong password must clear weak flag, got %+v", resetUser)
	}
	mustJSON(t, anon, "POST", "/api/v1/auth/email", map[string]any{"email": "legacy-strong@example.test", "purpose": "reset"}, 200)
	mustJSON(t, anon, "POST", "/api/v1/auth/reset", map[string]any{"email": "legacy-strong@example.test", "password": "123456", "code": mail.lastCode(t)}, 200)
	resetWeak := s.Store.Ent.User.GetX(ctx, legacyStrong.ID)
	if resetWeak.PasswordWeak == nil || !*resetWeak.PasswordWeak || resetWeak.PasswordWeakReason != weakReasonTooShort {
		t.Fatalf("reset to weak password must succeed and set weak flag, got %+v", resetWeak)
	}

	// 7. CLI ResetAdminPassword 同步更新强弱状态。
	cfg, err := LoadConfig(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := ResetAdminPassword(ctx, cfg, "admin@example.test", "123456"); err != nil {
		t.Fatal(err)
	}
	cliWeak := s.Store.Ent.User.Query().Where(user.EmailEQ("admin@example.test")).OnlyX(ctx)
	if cliWeak.PasswordWeak == nil || !*cliWeak.PasswordWeak || cliWeak.PasswordWeakReason != weakReasonTooShort {
		t.Fatalf("CLI reset weak password flags = %+v", cliWeak)
	}
	if err := ResetAdminPassword(ctx, cfg, "admin@example.test", "Weir#Strong2026"); err != nil {
		t.Fatal(err)
	}
	cliStrong := s.Store.Ent.User.Query().Where(user.EmailEQ("admin@example.test")).OnlyX(ctx)
	if cliStrong.PasswordWeak == nil || *cliStrong.PasswordWeak || cliStrong.PasswordWeakReason != "" {
		t.Fatalf("CLI reset strong password flags = %+v", cliStrong)
	}
}

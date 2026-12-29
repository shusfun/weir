package center

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"

	"github.com/shusfun/weir/internal/policydata"
	"github.com/shusfun/weir/internal/publiclayers"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/recoverycode"
	"github.com/shusfun/weir/packages/dsh"
)

type notifyDelKV struct {
	store.KV
	key   string
	delCh chan struct{}
}

func (n *notifyDelKV) Del(ctx context.Context, keys ...string) error {
	err := n.KV.Del(ctx, keys...)
	for _, k := range keys {
		if k == n.key {
			select {
			case n.delCh <- struct{}{}:
			default:
			}
		}
	}
	return err
}

func (n *notifyDelKV) DelIfValue(ctx context.Context, key, value string) (bool, error) {
	deleted, err := n.KV.DelIfValue(ctx, key, value)
	if key == n.key {
		select {
		case n.delCh <- struct{}{}:
		default:
		}
	}
	return deleted, err
}

type secFailDelKV struct {
	store.KV
	err      error
	failPref string
}

func (f secFailDelKV) Del(ctx context.Context, keys ...string) error {
	for _, k := range keys {
		if f.failPref == "" || strings.HasPrefix(k, f.failPref) {
			return f.err
		}
	}
	return f.KV.Del(ctx, keys...)
}

type countingLocker struct {
	store.Locker
	calls atomic.Int64
}

func (c *countingLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	c.calls.Add(1)
	return c.Locker.Do(ctx, name, fn)
}

func TestProtectionBlockIPv6NormalizationAndNoFullTableScan(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	doc := policydata.Empty()
	doc.Site["enabled"] = json.RawMessage(`true`)
	s.Store.Ent.Setting.Create().SetKey(protectionPolicyKey).SetValue(mustToMap(t, doc)).SaveX(ctx)

	event := &SecurityEvent{ID: 8801, SourceIP: "2001:db8::1", Status: "analyzing", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
	grant := securityRunGrant{RunID: randomHex(16), EventID: event.ID, TraceID: event.TraceID, Until: time.Now().Add(time.Minute)}
	bound := context.WithValue(withTrace(ctx, event.TraceID), securityRunKey{}, grant)
	steps := []DraftStep{{Action: "defense.block", Args: map[string]any{"event_id": float64(event.ID), "minutes": float64(60)}}}
	d, err := s.submitActionDraft(bound, DraftOriginSecurityEvent, "block ipv6", steps)
	if err != nil || d.Status != "auto_applied" {
		t.Fatalf("submitActionDraft: %+v %v", d, err)
	}

	// 展开形式 IPv6 必须同样被拦截为 403 source_blocked。
	req := httptest.NewRequest(http.MethodGet, "https://center.example.test/api/v1/public", nil)
	req.RemoteAddr = "127.0.0.1:4000"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "2001:0db8:0000:0000:0000:0000:0000:0001")
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("expected 403 for expanded IPv6 block match, got %d %s", w.Code, w.Body.String())
	}

	// 未被封禁的来源不应触发 DB 扫描（仅允许 block:/auto-block: 两次 O(1) KV 主键查询，SQLite 后端下 KV 计入 sql_count）。
	qctx, metrics := store.ObserveQueries(ctx)
	unblocked := httptest.NewRequest(http.MethodGet, "https://center.example.test/api/v1/public", nil).WithContext(qctx)
	unblocked.RemoteAddr = "127.0.0.1:4000"
	unblocked.Header.Set("X-Forwarded-Proto", "https")
	unblocked.Header.Set("X-Forwarded-For", "198.51.100.42")
	blocked, err := s.sourceBlocked(unblocked)
	if err != nil || blocked {
		t.Fatalf("expected unblocked, got blocked=%v err=%v", blocked, err)
	}
	if metrics.Count.Load() > 2 {
		t.Fatalf("expected at most 2 O(1) KV lookups for unblocked sourceBlocked, got %d", metrics.Count.Load())
	}
}

func TestClientIPUsesRightmostUntrustedAndManualBlockNormalizesIP(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	// 模拟封禁 203.0.113.5 与规范化 IPv6 2001:db8::9。
	for _, rawIP := range []string{"203.0.113.5", "2001:db8::9"} {
		b, _ := json.Marshal(blockEntry{IP: rawIP, Until: time.Now().UTC().Add(time.Hour)})
		if err := s.Store.KV.Set(ctx, blockPrefix+digest(rawIP), string(b), time.Hour); err != nil {
			t.Fatal(err)
		}
	}

	// 伪造左侧 X-Forwarded-For，右侧真实来源为被封禁的 203.0.113.5。
	req := httptest.NewRequest(http.MethodGet, "https://center.example.test/api/v1/public", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "198.51.100.99, 203.0.113.5")
	if got := clientIP(req); got != "203.0.113.5" {
		t.Fatalf("clientIP = %q, want 203.0.113.5", got)
	}
	if blocked, err := s.sourceBlocked(req); err != nil || !blocked {
		t.Fatalf("expected sourceBlocked=true for rightmost XFF, got %v err=%v", blocked, err)
	}

	// 展开形式 IPv6 也应命中手动封禁。
	req6 := httptest.NewRequest(http.MethodGet, "https://center.example.test/api/v1/public", nil)
	req6.RemoteAddr = "127.0.0.1:1234"
	req6.Header.Set("X-Forwarded-For", "2001:0db8::9")
	if blocked, err := s.sourceBlocked(req6); err != nil || !blocked {
		t.Fatalf("expected sourceBlocked=true for expanded IPv6, got %v err=%v", blocked, err)
	}

	// IPv4-mapped IPv6 也应归一化匹配。
	reqM := httptest.NewRequest(http.MethodGet, "https://center.example.test/api/v1/public", nil)
	reqM.RemoteAddr = "127.0.0.1:1234"
	reqM.Header.Set("X-Forwarded-For", "::ffff:203.0.113.5")
	if blocked, err := s.sourceBlocked(reqM); err != nil || !blocked {
		t.Fatalf("expected sourceBlocked=true for mapped IPv4, got %v err=%v", blocked, err)
	}
}

func TestConfirmTOTPAndReauthRateLimited(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	mustJSON(t, admin, "POST", "/api/v1/security/totp/setup", map[string]any{"password": "Passw0rd"}, 200)
	var got429 bool
	for i := 0; i < 25; i++ {
		w := admin.do("POST", "/api/v1/security/totp/confirm", map[string]any{"code": "000000"}, nil)
		if w.Code == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("expected 429 rate_limited on repeated confirmTOTP failures")
	}

	// reauth 也必须限速。
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "reauth-rl@example.test", "password": "Passw0rd",
	}, 200)
	u := login(t, s, "reauth-rl@example.test", "Passw0rd")
	u.router = admin.router
	var reauth429 bool
	for i := 0; i < 25; i++ {
		w := u.do("POST", "/api/v1/security/totp/setup", map[string]any{"password": "wrong"}, nil)
		if w.Code == 429 {
			reauth429 = true
			break
		}
	}
	if !reauth429 {
		t.Fatal("expected 429 rate_limited on repeated reauth failures")
	}
}

func TestSessionsValidAfterAdvancedOnSecurityMutations(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "sva@example.test", "password": "Passw0rd",
	}, 200)
	c1 := login(t, s, "sva@example.test", "Passw0rd")
	c1.router = admin.router
	// 注入 Del 失败模拟 revokeAll 未能删除旧 KV 键。
	origKV := s.Store.KV
	s.Store.KV = secFailDelKV{KV: origKV, err: errors.New("kv del boom"), failPref: "session:"}
	defer func() { s.Store.KV = origKV }()

	time.Sleep(5 * time.Millisecond)
	mustJSON(t, c1, "POST", "/api/v1/security/password", map[string]any{
		"password":     "Passw0rd",
		"new_password": "NewPassw0rd1",
	}, 200)

	// 即便 KV.Del 失败，旧会话也必须因为 SessionsValidAfter 推进而返回 401。
	if w := c1.do("GET", "/api/v1/me", nil, nil); w.Code != 401 {
		t.Fatalf("expected 401 after changePassword with failing KV.Del, got %d %s", w.Code, w.Body.String())
	}
}

func TestDiscardDraftRejectsApplyingAndPropagatesDelError(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	d := &Draft{
		ID:        "draft-applying-test",
		Origin:    DraftOriginAdminChat,
		Kind:      "ops",
		Explain:   "test",
		Status:    "passed",
		CreatedAt: time.Now().UTC(),
	}
	raw, _ := json.Marshal(d)
	if err := s.Store.KV.Set(ctx, draftPrefix+d.ID, string(raw), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(ctx, draftApplying+d.ID, "1", time.Hour); err != nil {
		t.Fatal(err)
	}
	w := admin.do("DELETE", "/api/v1/admin/ai/drafts/"+d.ID, nil, nil)
	if w.Code != 409 {
		t.Fatalf("expected 409 draft_applying, got %d %s", w.Code, w.Body.String())
	}
	// 解除 applying 锁，模拟 KV.Del 失败应返回 503。
	_ = s.Store.KV.Del(ctx, draftApplying+d.ID)
	origKV := s.Store.KV
	s.Store.KV = secFailDelKV{KV: origKV, err: errors.New("del failed"), failPref: draftPrefix}
	w2 := admin.do("DELETE", "/api/v1/admin/ai/drafts/"+d.ID, nil, nil)
	s.Store.KV = origKV
	if w2.Code != 503 {
		t.Fatalf("expected 503 on KV.Del failure, got %d %s", w2.Code, w2.Body.String())
	}
}

func TestSameOriginAndWSBrowserContextCheckScheme(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)

	// HTTPS 请求携带 http:// 同主机 Origin（无 Sec-Fetch-Site）必须被拒绝。
	req := httptest.NewRequest(http.MethodPost, "https://panel.example.com/api/v1/auth/login", strings.NewReader("{}"))
	req.RemoteAddr = "198.51.100.10:1234"
	req.Header.Set("Origin", "http://panel.example.com")
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("expected 403 origin_rejected for scheme mismatch, got %d %s", w.Code, w.Body.String())
	}

	// WebSocket 握手同样校验 Origin scheme。
	wsReq := httptest.NewRequest(http.MethodGet, "https://dsh.example.com/", nil)
	wsReq.Header.Set("Upgrade", "websocket")
	wsReq.Header.Set("Origin", "http://dsh.example.com")
	if browserContext(wsReq) {
		t.Fatal("expected browserContext=false for WS scheme mismatch")
	}
}

func TestRecommendedHandlerLogsRedactedErrAndMasksResponse(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	secretErr := "fetch https://user:secretpass@github.example.com/private/path?token=xyz failed"
	cached, _ := json.Marshal(recommendedErrorCache{Message: secretErr, Code: "upstream_unavailable", Retryable: true})
	if err := s.Store.KV.Set(ctx, "kernel-recommend:xray:error", string(cached), 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil))) // 改全局 logger，不能并行
	defer slog.SetDefault(origLogger)

	w := admin.do("GET", "/api/v1/admin/kernels/xray/recommended", nil, nil)
	if w.Code != 502 {
		t.Fatalf("expected 502, got %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "secretpass") || strings.Contains(body, "token=xyz") || strings.Contains(body, "/private/path") {
		t.Fatalf("response leaked unredacted error: %s", body)
	}
	logged := buf.String()
	if !strings.Contains(logged, "err=") {
		t.Fatalf("expected err= in request log, got %s", logged)
	}
	if strings.Contains(logged, "secretpass") || strings.Contains(logged, "token=xyz") {
		t.Fatalf("request log leaked secret: %s", logged)
	}
}

func TestDSHDiagMissAvoidsDistributedLock(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	counter := &countingLocker{Locker: s.Store.Lock}
	s.Store.Lock = counter

	req := httptest.NewRequest(http.MethodGet, "https://dsh.example.com/__weir/open?t="+strings.Repeat("a", 64), nil)
	s.recordDSHOpenFailure(req, "browser_context", "invalid_browser_context", 0, -1)
	if got := counter.calls.Load(); got != 0 {
		t.Fatalf("expected 0 lock acquisitions for unknown ticket hash, got %d", got)
	}
}

func TestObjectHealthRejectsLeadingZeroAndDisabledNodeForMember(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	exDirect, err := s.directExit(ctx, s.Store.Ent, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	nDisabled := s.Store.Ent.Node.Create().SetGateID(int(fg.id)).SetExitID(exDirect.ID).SetName("DisabledNode").SetKernel("xray").SetProtocol("vless").SetPort(36101).SetEnabled(false).SaveX(ctx)
	nEnabled := s.Store.Ent.Node.Create().SetGateID(int(fg.id)).SetExitID(exDirect.ID).SetName("EnabledNode").SetKernel("xray").SetProtocol("vless").SetPort(36102).SetEnabled(true).SaveX(ctx)

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "oh-b113@example.test", "password": "Passw0rd",
		"all_nodes": false, "node_ids": []int{nDisabled.ID, nEnabled.ID},
	}, 200)
	member := login(t, s, "oh-b113@example.test", "Passw0rd")
	member.router = admin.router

	mustJSON(t, admin, "GET", "/api/v1/objects/health?type=node&keys=01", nil, 400)
	res := mustJSON(t, member, "GET", "/api/v1/objects/health?type=node&keys="+itoa(nDisabled.ID)+","+itoa(nEnabled.ID), nil, 200)
	items := res["items"].([]any)
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["key"] == itoa(nDisabled.ID) {
			t.Fatalf("disabled node leaked in member object health: %v", items)
		}
	}
}

func TestAuditCSVNewlineAndInvalidQueryParams(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	if got := csvSafeCell("\n=1+1"); !strings.HasPrefix(got, "'") {
		t.Fatalf("csvSafeCell did not escape leading newline: %q", got)
	}
	s.Store.Ent.Audit.Create().SetActor(1).SetAction("gate.update").SetTarget("\n=1+1").SetResult("failed").SetIP("203.0.113.1").ExecX(ctx)
	w := admin.do("GET", "/api/v1/admin/audit/export?kind=failed", nil, nil)
	if w.Code != 200 {
		t.Fatalf("export status = %d %s", w.Code, w.Body.String())
	}
	rows, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 || !strings.HasPrefix(rows[1][6], "'") {
		t.Fatalf("exported CSV did not escape leading newline: %v", rows)
	}

	for _, path := range []string{
		"/api/v1/admin/audit?page=abc",
		"/api/v1/admin/audit?page_size=-5",
		"/api/v1/admin/audit?page_size=500",
		"/api/v1/admin/ai/drafts?gate_id=abc",
	} {
		mustJSON(t, admin, "GET", path, nil, 400)
	}
}

func TestAnalyzeEventConcurrentClaimSerializes(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	ev := &SecurityEvent{ID: 9501, SourceIP: "203.0.113.9", Status: "new", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}

	delCh := make(chan struct{}, 4)
	s.Store.KV = &notifyDelKV{KV: s.Store.KV, key: "defense-analyzing", delCh: delCh}

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	var runs atomic.Int32
	unblock := func() { releaseOnce.Do(func() { close(release) }) }

	s.dsh.mu.Lock()
	s.dsh.endpoint = func() (string, string, bool) { return "http://127.0.0.1:1", "tok", true }
	s.dsh.jobRunner = func(jobCtx context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
		runs.Add(1)
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
		case <-jobCtx.Done():
			return dsh.JobResult{}, jobCtx.Err()
		}
	}
	s.dsh.mu.Unlock()
	t.Cleanup(unblock)

	start := make(chan struct{})
	var wg sync.WaitGroup
	codes := make([]int, 2)
	bodies := make([]string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			w := admin.do("POST", "/api/v1/admin/defense/events/9501/analyze", nil, nil)
			codes[idx] = w.Code
			bodies[idx] = w.Body.String()
		}(i)
	}
	close(start)
	wg.Wait()

	c202, c409 := 0, 0
	var conflictBody string
	for i, code := range codes {
		if code == 202 {
			c202++
		} else if code == 409 {
			c409++
			conflictBody = bodies[i]
		}
	}
	if c202 != 1 || c409 != 1 {
		t.Fatalf("expected one 202 and one 409, got codes=%v bodies=%v", codes, bodies)
	}
	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(conflictBody), &errResp); err != nil {
		t.Fatalf("invalid 409 body %q: %v", conflictBody, err)
	}
	if errResp.Error.Code != "analysis_running" {
		t.Fatalf("expected 409 error code analysis_running, got %q (body=%s)", errResp.Error.Code, conflictBody)
	}

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first analyzeEvent goroutine did not enter jobRunner")
	}
	if val, ok, err := s.Store.KV.Get(ctx, defenseAnalyzingKey); err != nil || !ok || parseDefenseAnalyzeEventID(val) != "9501" {
		t.Fatalf("expected defense-analyzing for event 9501 while blocked, got val=%q ok=%v err=%v", val, ok, err)
	}
	if w := admin.do("POST", "/api/v1/admin/defense/events/9501/analyze", nil, nil); w.Code != 409 {
		t.Fatalf("expected 409 while analysis is still running, got %d %s", w.Code, w.Body.String())
	}

	unblock()
	select {
	case <-delCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for defense-analyzing to be released")
	}
	if _, ok, err := s.Store.KV.Get(ctx, "defense-analyzing"); err != nil || ok {
		t.Fatalf("expected defense-analyzing released after finish, got ok=%v err=%v", ok, err)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("expected exactly 1 dsh job run, got %d", got)
	}
}

func TestAnalyzeEventClaimReleasedAfterFinish(t *testing.T) {
	parallelTest(t)

	for _, tc := range []struct {
		name    string
		withDSH bool
	}{
		{name: "after_success", withDSH: true},
		{name: "after_dsh_unavailable", withDSH: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			ctx := t.Context()

			ev := &SecurityEvent{ID: 9502, SourceIP: "203.0.113.10", Status: "new", CreatedAt: time.Now().UTC(), TraceID: randomHex(16)}
			if err := s.saveEvent(ctx, ev); err != nil {
				t.Fatal(err)
			}
			delCh := make(chan struct{}, 4)
			s.Store.KV = &notifyDelKV{KV: s.Store.KV, key: "defense-analyzing", delCh: delCh}

			if tc.withDSH {
				s.dsh.mu.Lock()
				s.dsh.endpoint = func() (string, string, bool) { return "http://127.0.0.1:1", "tok", true }
				s.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
					return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "ok"}}, nil
				}
				s.dsh.mu.Unlock()
			}

			for attempt := 1; attempt <= 2; attempt++ {
				w := admin.do("POST", "/api/v1/admin/defense/events/9502/analyze", nil, nil)
				if w.Code != 202 {
					t.Fatalf("attempt %d: expected 202, got %d %s", attempt, w.Code, w.Body.String())
				}
				select {
				case <-delCh:
				case <-time.After(5 * time.Second):
					t.Fatalf("attempt %d: timed out waiting for defense-analyzing release", attempt)
				}
				if _, ok, err := s.Store.KV.Get(ctx, "defense-analyzing"); err != nil || ok {
					t.Fatalf("attempt %d: expected defense-analyzing released, got ok=%v err=%v", attempt, ok, err)
				}
			}
		})
	}
}

func TestCompleteMFAConcurrentRecoveryCodesPreserveSecondCode(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	setup := mustJSON(t, admin, "POST", "/api/v1/security/totp/setup", map[string]any{"password": "Passw0rd"}, 200)
	code, err := totp.GenerateCode(setup["secret"].(string), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	confirm := mustJSON(t, admin, "POST", "/api/v1/security/totp/confirm", map[string]any{"code": code}, 200)
	recoveryCodes := confirm["recovery_codes"].([]any)
	c1 := recoveryCodes[0].(string)
	c2 := recoveryCodes[1].(string)

	anon := &testClient{t: t, router: admin.router}
	l := mustJSON(t, anon, "POST", "/api/v1/auth/login", map[string]any{"email": "admin@example.test", "password": "Passw0rd"}, 200)
	challenge := l["challenge"].(string)

	var wg sync.WaitGroup
	codes := make([]int, 2)
	for idx, rc := range []string{c1, c2} {
		wg.Add(1)
		go func(i int, rcode string) {
			defer wg.Done()
			cl := &testClient{t: t, router: admin.router}
			w := cl.do("POST", "/api/v1/auth/mfa", map[string]any{"challenge": challenge, "code": rcode}, nil)
			codes[i] = w.Code
		}(idx, rc)
	}
	wg.Wait()
	unused := s.Store.Ent.RecoveryCode.Query().Where(recoverycode.UsedAtIsNil()).CountX(ctx)
	if unused != len(recoveryCodes)-1 {
		t.Fatalf("expected exactly 1 recovery code consumed (unused=%d/%d), statuses=%v", unused, len(recoveryCodes), codes)
	}
}

func TestPasskeyDBErrorReturns503(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	u := s.Store.Ent.User.GetX(ctx, 1)
	if err := s.Store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/security/passkeys/1", strings.NewReader(`{"password":"Passw0rd"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	c.Set("account", u)
	c.Set("user_id", u.ID)
	s.deletePasskey(c)
	if w.Code != 503 {
		t.Fatalf("expected 503 on DB error in deletePasskey, got %d %s", w.Code, w.Body.String())
	}
}

func TestPublicLayerCacheUpdatesLRUOnHit(t *testing.T) {
	parallelTest(t)
	s := &Server{}
	s.initPublicLayersRuntime()

	// 写入 A（约 5 MiB），再写入 B（约 2.5 MiB），合计 7.5 MiB <= 8 MiB。
	bodyA := make([]byte, 5*1024*1024)
	bodyB := make([]byte, 2560*1024)
	bodyC := make([]byte, 2*1024*1024)
	base := time.Now().UTC().Add(-10 * time.Second)

	r := &s.publicLayers
	r.mu.Lock()
	r.cache["a"] = &publicLayerCacheEntry{json: bodyA, hasData: true, touchedAt: base}
	r.cache["b"] = &publicLayerCacheEntry{json: bodyB, hasData: true, touchedAt: base.Add(time.Second)}
	r.memBytes = int64(len(bodyA) + len(bodyB))
	r.mu.Unlock()

	// 访问 A 刷新 touchedAt，此时 LRU 淘汰目标应变成 B。
	time.Sleep(5 * time.Millisecond)
	if _, ok := s.getPublicLayerEntry("a"); !ok {
		t.Fatal("expected cache hit for a")
	}

	r.mu.Lock()
	s.storePublicLayerCacheLocked("c", bodyC, publiclayers.Meta{}, true)
	aHas := r.cache["a"].hasData
	bHas := r.cache["b"].hasData
	r.mu.Unlock()

	if !aHas || bHas {
		t.Fatalf("expected LRU to keep recently touched a and evict b, got aHas=%v bHas=%v", aHas, bHas)
	}
}

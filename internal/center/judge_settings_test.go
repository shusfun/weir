package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/setting"
)

func opsJudge(t *testing.T, choice string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		c, conf := choice, 0.9
		if choice == "unknown" {
			c, conf = "suspicious", 0.4
		}
		_ = json.NewEncoder(w).Encode(judgeResponseEnvelope(`{"choice":"`+c+`","confidence":`+jsonText(conf)+`}`, "stop", map[string]any{"prompt_tokens": 12, "completion_tokens": 4}))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func opsJudgeByFlag(t *testing.T, retestNormal *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		choice := "suspicious"
		if retestNormal.Load() {
			choice = "normal"
		}
		_ = json.NewEncoder(w).Encode(judgeResponseEnvelope(`{"choice":"`+choice+`","confidence":0.9}`, "stop", nil))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func opsJudgeSequence(t *testing.T, choices ...string) *httptest.Server {
	t.Helper()
	var idx atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		n := int(idx.Add(1)) - 1
		choice := "normal"
		if n < len(choices) {
			choice = choices[n]
		} else if len(choices) > 0 {
			choice = choices[len(choices)-1]
		}
		_ = json.NewEncoder(w).Encode(judgeResponseEnvelope(`{"choice":"`+choice+`","confidence":0.9}`, "stop", nil))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func saveVerifiedJudgeFixture(t *testing.T, s *Server, admin *testClient, values map[string]any) map[string]any {
	t.Helper()
	base := ""
	if v, ok := values["base_url"].(string); ok {
		base = v
	}
	model := ""
	if v, ok := values["model"].(string); ok {
		model = v
	}
	key := ""
	if v, ok := values["key"].(string); ok {
		key = v
	}
	proto := string(judgeProtocolOpenAIChat)
	if v, ok := values["protocol"].(string); ok && v != "" {
		proto = v
	}
	putBody := map[string]any{
		"enabled":  false,
		"protocol": proto,
		"base_url": base,
		"model":    model,
	}
	if key != "" {
		putBody["key"] = key
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", putBody, 200)
	j, _, err := s.readJudgeSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	plainKey := ""
	if j.Key != "" {
		plainKey, err = s.reveal(j.Key)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Store.KV.Set(t.Context(), judgeVerificationKey(judgeFingerprint(j.Protocol, j.BaseURL, j.Model, plainKey)), "fixture-verified", time.Hour); err != nil {
		t.Fatal(err)
	}
	enableBody := map[string]any{
		"enabled":  true,
		"protocol": j.Protocol,
		"base_url": j.BaseURL,
		"model":    j.Model,
	}
	if ts, ok := values["timeout_seconds"]; ok {
		enableBody["timeout_seconds"] = ts
	}
	return mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", enableBody, 200)
}

func TestJudgeSettingsAPIValidationSecurityAndPermissions(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	// Empty default state
	got := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	if got["enabled"] != false || got["base_url"] != "" || got["model"] != "" || got["key_set"] != false || got["timeout_seconds"] != float64(15) || got["verified"] != false {
		t.Fatalf("unexpected default judge view: %+v", got)
	}
	if gotHealth, ok := got["health"].(map[string]any); !ok || gotHealth["state"] != "disabled" {
		t.Fatalf("expected default health.state=disabled, got %+v", got["health"])
	}

	// Enabled via fixture without any real call must return health.state=="unknown"
	enabledNoCall := judgeSettings{Enabled: true, Protocol: string(judgeProtocolOpenAIChat), BaseURL: "http://127.0.0.1:11435/v1", Model: "never-called", TimeoutSeconds: 15}
	if _, err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(mustToMap(t, enabledNoCall)).Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	noCallView := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	if h, ok := noCallView["health"].(map[string]any); !ok || h["state"] != "unknown" || h["model"] != "never-called" {
		t.Fatalf("expected never-called enabled judge health.state=unknown, got %+v", noCallView["health"])
	}
	if _, err := s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(judgeSettingKey)).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}

	// clear_key + non-empty key must return 400 invalid_secret_replacement
	conflictResp := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":   false,
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  "https://api.example.com/v1",
		"model":     "m",
		"key":       "sk-new",
		"clear_key": true,
	}, nil)
	if conflictResp.Code != 400 || !strings.Contains(conflictResp.Body.String(), "invalid_secret_replacement") {
		t.Fatalf("expected 400 invalid_secret_replacement, got %d %s", conflictResp.Code, conflictResp.Body.String())
	}

	// Non-admin user gets 403 on all 4 endpoints
	createdUser := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "member@example.com", "name": "Member"}, 200)
	user := login(t, s, "member@example.com", createdUser["password"].(string))
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/api/v1/admin/defense/judge", nil},
		{"PUT", "/api/v1/admin/defense/judge", map[string]any{"enabled": false}},
		{"DELETE", "/api/v1/admin/defense/judge", nil},
		{"POST", "/api/v1/admin/defense/judge/test", nil},
		{"POST", "/api/v1/admin/defense/judge/models", map[string]any{"protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1"}},
	} {
		if resp := user.do(tc.method, tc.path, tc.body, nil); resp.Code != 403 {
			t.Fatalf("non-admin %s %s = %d, want 403", tc.method, tc.path, resp.Code)
		}
	}

	// Invalid URLs rejected with 400 invalid_judge_url
	for _, badURL := range []string{"http://example.com/v1", "ftp://example.com/v1", "https://user:pass@example.com/v1", "https://example.com/v1?x=1", "https://example.com/v1#frag"} {
		resp := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{"enabled": false, "protocol": string(judgeProtocolOpenAIChat), "base_url": badURL, "model": "m"}, nil)
		if resp.Code != 400 || !strings.Contains(resp.Body.String(), "invalid_judge_url") {
			t.Fatalf("bad URL %q: code=%d body=%s", badURL, resp.Code, resp.Body.String())
		}
	}

	// Invalid settings rejected
	for _, bad := range []map[string]any{
		{"enabled": false, "protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1", "model": "bad\nmodel"},
		{"enabled": false, "protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1", "model": "m", "timeout_seconds": 2},
		{"enabled": false, "protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1", "model": "m", "timeout_seconds": 61},
		{"enabled": true, "protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1", "model": "m"}, // non-loopback requires key
	} {
		resp := admin.do("PUT", "/api/v1/admin/defense/judge", bad, nil)
		if resp.Code != 400 || !strings.Contains(resp.Body.String(), "invalid_judge_settings") {
			t.Fatalf("bad settings %+v: code=%d body=%s", bad, resp.Code, resp.Body.String())
		}
	}

	srv := opsJudge(t, "suspicious")
	const secretKey = "sk-never-return-me"
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "cheap-model",
		"key":      secretKey,
	}, 200)

	// GET must leak neither plaintext nor ciphertext
	row := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(judgeSettingKey)).OnlyX(t.Context())
	sealedKey, _ := row.Value["key"].(string)
	if sealedKey == "" || sealedKey == secretKey {
		t.Fatalf("stored key not encrypted properly")
	}
	getResp := admin.do("GET", "/api/v1/admin/defense/judge", nil, nil)
	if getResp.Code != 200 || strings.Contains(getResp.Body.String(), secretKey) || strings.Contains(getResp.Body.String(), sealedKey) {
		t.Fatalf("GET leaked key: code=%d body=%s", getResp.Code, getResp.Body.String())
	}

	// Changing base_url without supplying a new key fails with 400 judge_key_required
	otherSrv := opsJudge(t, "suspicious")
	resp := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": otherSrv.URL + "/v1",
		"model":    "cheap-model",
	}, nil)
	if resp.Code != 400 || !strings.Contains(resp.Body.String(), "judge_key_required") {
		t.Fatalf("expected judge_key_required on PUT base_url change, got %d %s", resp.Code, resp.Body.String())
	}

	// Draft test with changed base_url and empty key fails with 400 judge_key_required
	testDraftResp := admin.do("POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": otherSrv.URL + "/v1",
		"model":    "cheap-model",
	}, nil)
	if testDraftResp.Code != 400 || !strings.Contains(testDraftResp.Body.String(), "judge_key_required") {
		t.Fatalf("expected judge_key_required on draft test base_url change, got %d %s", testDraftResp.Code, testDraftResp.Body.String())
	}

	// Enabling without verification fails with 409 judge_verification_required
	enableResp := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  true,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "cheap-model",
	}, nil)
	if enableResp.Code != 409 || !strings.Contains(enableResp.Body.String(), "judge_verification_required") {
		t.Fatalf("expected judge_verification_required, got %d %s", enableResp.Code, enableResp.Body.String())
	}

	// Upstream 500 during test returns HTTP 200 with ok=false and verdict.code=judge_http_error
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()
	failTest := mustJSON(t, admin, "POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": failSrv.URL + "/v1",
		"model":    "cheap-model",
		"key":      "sk-other",
	}, 200)
	if failTest["ok"] != false || failTest["verdict"].(map[string]any)["code"] != "judge_http_error" {
		t.Fatalf("expected ok=false judge_http_error, got %+v", failTest)
	}

	// Successful test writes verification mark and enables saving
	okTest := mustJSON(t, admin, "POST", "/api/v1/admin/defense/judge/test", nil, 200)
	if okTest["ok"] != true {
		t.Fatalf("expected test ok=true, got %+v", okTest)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  true,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "cheap-model",
	}, 200)

	// Verify system status reports ok and ai usage records judge calls/tokens
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "ok" {
		t.Fatalf("expected judge health ok after real call, got %+v", h)
	}
	usage := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=1", nil, 200)
	jUsage := usage["totals"].(map[string]any)["judge"].(map[string]any)
	if jUsage["calls"].(float64) < 2 || jUsage["failures"].(float64) < 1 || jUsage["usage_reported_calls"].(float64) < 1 || jUsage["prompt_tokens"].(float64) < 12 {
		t.Fatalf("unexpected judge usage totals: %+v", jUsage)
	}

	// Diagnostics judge entry exposes only hostname, never full URL or secret
	diag := mustJSON(t, admin, "POST", "/api/v1/admin/workers/diagnostics/preview", map[string]any{
		"items": []map[string]any{{"kind": "judge", "id": "current"}},
	}, 200)
	diagText := jsonText(diag)
	if strings.Contains(diagText, secretKey) || strings.Contains(diagText, sealedKey) || strings.Contains(diagText, "/v1") {
		t.Fatalf("diagnostic entry leaked URL path or key: %s", diagText)
	}

	// DELETE clears setting and verification mark
	if delResp := admin.do("DELETE", "/api/v1/admin/defense/judge", nil, nil); delResp.Code != 204 {
		t.Fatalf("DELETE judge = %d, want 204", delResp.Code)
	}
	afterDel := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	if afterDel["enabled"] != false || afterDel["verified"] != false || afterDel["key_set"] != false {
		t.Fatalf("unexpected state after delete: %+v", afterDel)
	}
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "disabled" {
		t.Fatalf("expected disabled health after delete, got %+v", h)
	}
}

func TestJudgeQuietWhenUnconfiguredAndFaultDoesNotBlockFlow(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	// Unconfigured: ObserveSecurity produces zero HTTP calls and saves event with unknown/not_configured
	s.Store.Ent.Audit.Create().SetAction("security.repeated-login-failure").SetTarget("login").SetResult("warning").SetIP("203.0.113.10").SetDetail(map[string]any{}).ExecX(t.Context())
	if err := s.ObserveSecurity(t.Context(), time.Now()); err != nil {
		t.Fatalf("ObserveSecurity unconfigured failed: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("unconfigured ObserveSecurity made %d HTTP calls", hits.Load())
	}
	events, err := s.recentEvents(t.Context(), 10)
	if err != nil || len(events) != 1 || events[0].Judge == nil || events[0].Judge.Code != "not_configured" {
		t.Fatalf("unexpected unconfigured event: %+v err=%v", events, err)
	}

	// Configured upstream returning 500: event is still saved with JudgeError and zero automatic blocks
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": srv.URL, "model": "broken-model"})
	s.Store.Ent.Audit.Create().SetAction("security.repeated-login-failure").SetTarget("login").SetResult("warning").SetIP("203.0.113.11").SetDetail(map[string]any{}).ExecX(t.Context())
	if err := s.ObserveSecurity(t.Context(), time.Now()); err != nil {
		t.Fatalf("ObserveSecurity with failing judge returned error: %v", err)
	}
	events, err = s.recentEvents(t.Context(), 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("expected 2 saved events, got %d err=%v", len(events), err)
	}
	latest := events[0]
	if latest.Judge == nil || latest.Judge.Category != "unknown" || latest.Judge.Code != "judge_http_error" || latest.JudgeError == "" {
		t.Fatalf("unexpected failing judge event: %+v", latest)
	}
	blocks, _ := s.Store.KV.Keys(t.Context(), blockPrefix, 50)
	if len(blocks) != 0 {
		t.Fatalf("failing judge created unexpected blocks: %v", blocks)
	}
}

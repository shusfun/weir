package center

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/diagnostic"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

type delFailKV struct {
	store.KV
	err error
}

func (k delFailKV) Del(context.Context, ...string) error {
	return k.err
}

func TestJudgeStoredInvalidProtocolDoesNotLockSettings(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	saveLegacy := func(val map[string]any) {
		t.Helper()
		if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(val).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Missing protocol (pre-W5-A row): GET 200, protocol="", health=failed/invalid_judge_protocol, runtime zero calls.
	saveLegacy(map[string]any{"enabled": true, "base_url": srv.URL + "/v1", "model": "m"})
	got := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	health, _ := got["health"].(map[string]any)
	if got["protocol"] != "" || health["state"] != "failed" || health["code"] != "invalid_judge_protocol" {
		t.Fatalf("GET missing protocol = %+v", got)
	}
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("judgeConfig must return false for missing protocol")
	}
	s.Store.Ent.Audit.Create().SetAction("security.repeated-login-failure").SetTarget("login").SetResult("warning").SetIP("203.0.113.55").SetDetail(map[string]any{}).ExecX(t.Context())
	if err := s.ObserveSecurity(t.Context(), time.Now()); err != nil {
		t.Fatalf("ObserveSecurity failed: %v", err)
	}
	if v, err := s.classify(t.Context(), judgeSettings{Enabled: true, Protocol: "", BaseURL: srv.URL + "/v1", Model: "m"}, "evt"); err == nil || v == nil || v.Code != "invalid_judge_protocol" {
		t.Fatalf("classify missing protocol = %+v err=%v", v, err)
	}
	if resp := admin.do("POST", "/api/v1/admin/defense/judge/test", nil, nil); resp.Code != 400 || !strings.Contains(resp.Body.String(), "invalid_judge_protocol") {
		t.Fatalf("testJudge saved missing protocol = %d %s", resp.Code, resp.Body.String())
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 upstream calls, got %d", hits.Load())
	}

	diagEntry, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "judge", ID: "current"})
	if err != nil {
		t.Fatalf("diagnosticEntry failed: %v", err)
	}
	if _, exists := diagEntry.Evidence["model"]; exists {
		t.Fatalf("diagnostic Evidence must not include model, got %#v", diagEntry.Evidence)
	}
	if gotModel, exists := diagEntry.ExternalData["judge.configured_model"]; !exists || gotModel != diagnostic.Text("m") {
		t.Fatalf("diagnostic ExternalData[judge.configured_model] = %q (exists=%v), want %q", gotModel, exists, diagnostic.Text("m"))
	}
	if proto, exists := diagEntry.Evidence["protocol"]; !exists || proto != "" {
		t.Fatalf("diagnostic protocol = %#v (exists=%v), want empty string", proto, exists)
	}
	if st, ok := diagEntry.Evidence["status"].(componentHealth); !ok || st.State != "failed" || st.Code != "invalid_judge_protocol" {
		t.Fatalf("diagnostic status = %#v", diagEntry.Evidence["status"])
	}

	// PUT recovers; fresh dirty row can be DELETEd (204) and removed from DB.
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "m",
	}, 200)
	if afterPut := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200); afterPut["protocol"] != "openai_chat" {
		t.Fatalf("after PUT = %+v", afterPut)
	}
	saveLegacy(map[string]any{"enabled": true, "base_url": srv.URL + "/v1", "model": "m"})
	if resp := admin.do("DELETE", "/api/v1/admin/defense/judge", nil, nil); resp.Code != 204 {
		t.Fatalf("DELETE dirty row = %d %s, want 204", resp.Code, resp.Body.String())
	}
	if _, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(judgeSettingKey)).Only(t.Context()); !ent.IsNotFound(err) {
		t.Fatalf("setting after DELETE err=%v, want NotFound", err)
	}

	// Unknown non-empty protocol is echoed verbatim on GET and diagnostics.
	saveLegacy(map[string]any{"enabled": true, "protocol": "legacy_unknown", "base_url": srv.URL + "/v1", "model": "m"})
	gotUnknown := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	uHealth, _ := gotUnknown["health"].(map[string]any)
	if gotUnknown["protocol"] != "legacy_unknown" || uHealth["state"] != "failed" || uHealth["code"] != "invalid_judge_protocol" {
		t.Fatalf("GET legacy_unknown = %+v", gotUnknown)
	}
	diagUnknown, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "judge", ID: "current"})
	if err != nil || diagUnknown.Evidence["protocol"] != "legacy_unknown" {
		t.Fatalf("diagnostic legacy_unknown = %+v err=%v", diagUnknown.Evidence, err)
	}
	if _, exists := diagUnknown.Evidence["model"]; exists {
		t.Fatalf("diagnostic legacy_unknown Evidence must not include model, got %#v", diagUnknown.Evidence)
	}
	if gotModel, exists := diagUnknown.ExternalData["judge.configured_model"]; !exists || gotModel != diagnostic.Text("m") {
		t.Fatalf("diagnostic legacy_unknown ExternalData[judge.configured_model] = %q (exists=%v), want %q", gotModel, exists, diagnostic.Text("m"))
	}
}

func TestJudgeDiagnosticEntryConfiguredModelExternalData(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	save := func(val map[string]any) {
		t.Helper()
		if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(val).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Non-empty model (with text needing sanitization): excluded from Evidence, sanitized into ExternalData.
	rawModel := "m token=SECRETVAL"
	save(map[string]any{"enabled": false, "protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1", "model": rawModel})
	entry, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "judge", ID: "current"})
	if err != nil {
		t.Fatalf("diagnosticEntry(non-empty) failed: %v", err)
	}
	if _, exists := entry.Evidence["model"]; exists {
		t.Fatalf("Evidence must not contain model, got %#v", entry.Evidence)
	}
	gotModel, exists := entry.ExternalData["judge.configured_model"]
	wantModel := diagnostic.Text(rawModel)
	if !exists || gotModel != wantModel || strings.Contains(gotModel, "SECRETVAL") {
		t.Fatalf("ExternalData[judge.configured_model] = %q (exists=%v), want %q", gotModel, exists, wantModel)
	}

	// Empty model: neither Evidence["model"] nor ExternalData["judge.configured_model"] is present.
	save(map[string]any{"enabled": false, "protocol": string(judgeProtocolOpenAIChat), "base_url": "https://api.example.com/v1", "model": ""})
	emptyEntry, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "judge", ID: "current"})
	if err != nil {
		t.Fatalf("diagnosticEntry(empty) failed: %v", err)
	}
	if _, exists := emptyEntry.Evidence["model"]; exists {
		t.Fatalf("Evidence must not contain model for empty config, got %#v", emptyEntry.Evidence)
	}
	if val, exists := emptyEntry.ExternalData["judge.configured_model"]; exists {
		t.Fatalf("ExternalData[judge.configured_model] must be absent for empty model, got %q", val)
	}
}

func TestJudgeDeleteWarnsOnRevealAndKVDelFailure(t *testing.T) {
	// Not parallel: captures global slog.Default.
	logs := captureLog(t)
	s, admin := newInstalledServer(t)

	// 1. reveal failure logs stage=reveal_key without key ciphertext and still deletes setting (204).
	badKey := "corrupted-ciphertext-secret-marker"
	if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(mustToMap(t, judgeSettings{
		Enabled:  false,
		Protocol: string(judgeProtocolOpenAIChat),
		BaseURL:  "https://api.example.com/v1",
		Model:    "m",
		Key:      badKey,
	})).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	if resp := admin.do("DELETE", "/api/v1/admin/defense/judge", nil, nil); resp.Code != 204 {
		t.Fatalf("DELETE with undecryptable key = %d %s, want 204", resp.Code, resp.Body.String())
	}
	out := logs.String()
	if !strings.Contains(out, "stage=reveal_key") || strings.Contains(out, badKey) {
		t.Fatalf("expected stage=reveal_key without secret in logs, got:\n%s", out)
	}

	// 2. KV.Del failure logs stage=delete_verification and still deletes setting (204).
	logs.Reset()
	if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(mustToMap(t, judgeSettings{
		Enabled:  false,
		Protocol: string(judgeProtocolOpenAIChat),
		BaseURL:  "http://127.0.0.1:11435/v1",
		Model:    "m",
	})).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	origKV := s.Store.KV
	s.Store.KV = delFailKV{KV: origKV, err: errors.New("kv delete boom")}
	defer func() { s.Store.KV = origKV }()
	if resp := admin.do("DELETE", "/api/v1/admin/defense/judge", nil, nil); resp.Code != 204 {
		t.Fatalf("DELETE with KV.Del failure = %d %s, want 204", resp.Code, resp.Body.String())
	}
	if out := logs.String(); !strings.Contains(out, "stage=delete_verification") || !strings.Contains(out, "kv delete boom") {
		t.Fatalf("expected stage=delete_verification log, got:\n%s", out)
	}
	if _, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(judgeSettingKey)).Only(t.Context()); !ent.IsNotFound(err) {
		t.Fatalf("setting after DELETE err=%v, want NotFound", err)
	}
}

func TestJudgeConfigLogsDistinctReasonsOnceAndExposesHealth(t *testing.T) {
	// Not parallel: captures global slog.Default.
	logs := captureLog(t)
	s, _ := newInstalledServer(t)
	save := func(j judgeSettings) {
		t.Helper()
		if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(mustToMap(t, j)).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Disabled stays silent.
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("disabled judgeConfig must return false")
	}
	if strings.Contains(logs.String(), "judge configuration unavailable") {
		t.Fatalf("disabled judgeConfig must not log warning, got:\n%s", logs.String())
	}

	// Invalid protocol logs once across repeated calls and exposes invalid_judge_protocol health.
	save(judgeSettings{Enabled: true, Protocol: "", BaseURL: "http://127.0.0.1:11435/v1", Model: "m"})
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("expected false for invalid protocol")
	}
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("expected false for invalid protocol")
	}
	if n := strings.Count(logs.String(), "reason=invalid_judge_protocol"); n != 1 {
		t.Fatalf("expected 1 invalid_judge_protocol warning, got %d:\n%s", n, logs.String())
	}
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "failed" || h.Code != "invalid_judge_protocol" {
		t.Fatalf("health for invalid protocol = %+v", h)
	}

	// Invalid base URL switches reason and logs once.
	save(judgeSettings{Enabled: true, Protocol: string(judgeProtocolOpenAIChat), BaseURL: "https://api.example.com/v1/chat/completions", Model: "m"})
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("expected false for endpoint URL")
	}
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("expected false for endpoint URL")
	}
	if n := strings.Count(logs.String(), "reason=judge_base_url_has_endpoint"); n != 1 {
		t.Fatalf("expected 1 judge_base_url_has_endpoint warning, got %d:\n%s", n, logs.String())
	}

	// Undecryptable key switches reason, never leaks ciphertext, and exposes judge_credentials_unavailable health.
	badKey := "undecryptable-key-marker-xyz"
	save(judgeSettings{Enabled: true, Protocol: string(judgeProtocolOpenAIChat), BaseURL: "https://api.example.com/v1", Model: "m", Key: badKey})
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("expected false for undecryptable key")
	}
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("expected false for undecryptable key")
	}
	out := logs.String()
	if n := strings.Count(out, "reason=judge_credentials_unavailable"); n != 1 || strings.Contains(out, badKey) {
		t.Fatalf("expected 1 sanitized judge_credentials_unavailable warning, got %d:\n%s", n, out)
	}
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "unknown" || h.Code != "judge_credentials_unavailable" {
		t.Fatalf("health for undecryptable key = %+v", h)
	}
}

func TestNormalizeJudgeUsageRejectsAllNegative(t *testing.T) {
	parallelTest(t)
	i64 := func(v int64) *int64 { return &v }
	cases := []struct {
		name               string
		prompt, completion *int64
		wantPT, wantCT     int64
		wantOK             bool
	}{
		{"both_nil", nil, nil, 0, 0, false},
		{"neg_prompt_only", i64(-1), nil, 0, 0, false},
		{"neg_completion_only", nil, i64(-3), 0, 0, false},
		{"both_negative", i64(-1), i64(-2), 0, 0, false},
		{"zero_prompt", i64(0), nil, 0, 0, true},
		{"zero_completion", nil, i64(0), 0, 0, true},
		{"prompt_ok_completion_neg", i64(12), i64(-1), 12, 0, true},
		{"prompt_neg_completion_ok", i64(-1), i64(7), 0, 7, true},
		{"both_ok", i64(12), i64(7), 12, 7, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pt, ct, ok := normalizeJudgeUsage(tc.prompt, tc.completion)
			if pt != tc.wantPT || ct != tc.wantCT || ok != tc.wantOK {
				t.Fatalf("normalizeJudgeUsage = (%d, %d, %v), want (%d, %d, %v)", pt, ct, ok, tc.wantPT, tc.wantCT, tc.wantOK)
			}
		})
	}
}

func TestGeminiResponseSchemaBoundsAndSafeAssertions(t *testing.T) {
	parallelTest(t)
	schema, err := geminiResponseSchema()
	if err != nil {
		t.Fatalf("geminiResponseSchema error: %v", err)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("missing properties: %#v", schema)
	}
	conf, ok := props["confidence"].(map[string]any)
	if !ok || conf["minimum"] != 0 || conf["maximum"] != 1 || conf["type"] != "NUMBER" {
		t.Fatalf("unexpected confidence schema: %#v", conf)
	}
	badInputs := []map[string]any{
		{},
		{"type": 123},
		{"type": "object"},
		{"type": "object", "properties": "not-a-map"},
		{"type": "object", "properties": map[string]any{"choice": map[string]any{"type": 1}}},
		{"type": "object", "properties": map[string]any{"choice": map[string]any{"type": "string"}}},
		{"type": "object", "properties": map[string]any{"choice": map[string]any{"type": "string"}, "confidence": map[string]any{"type": 42}}},
	}
	for i, src := range badInputs {
		if _, err := buildGeminiResponseSchema(src); err == nil {
			t.Fatalf("case %d: expected error for malformed schema %#v", i, src)
		}
	}
}

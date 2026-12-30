package center

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/diagnostic"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func TestAIProfileDiagnosticJudgeEvidence(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	save := func(val map[string]any) {
		t.Helper()
		if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(val).
			OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	rawModel := "m token=SECRETVAL"
	save(map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": "https://api.example.com/v1",
		"model":    rawModel,
	})
	entry, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "profile", ID: "current"})
	if err != nil {
		t.Fatalf("diagnosticEntry(profile, non-empty model) failed: %v", err)
	}
	judgeEv, ok := entry.Evidence["judge"].(map[string]any)
	if !ok {
		t.Fatalf("Evidence[judge] missing or wrong type: %#v", entry.Evidence["judge"])
	}
	if got := judgeEv["protocol"]; got != string(judgeProtocolOpenAIResponses) {
		t.Fatalf("Evidence[judge][protocol] = %#v, want %q", got, judgeProtocolOpenAIResponses)
	}
	if _, exists := judgeEv["model"]; exists {
		t.Fatalf("Evidence[judge] must not contain model, got %#v", judgeEv)
	}
	if got := judgeEv["base_url"]; got != "api.example.com" {
		t.Fatalf("Evidence[judge][base_url] = %#v, want %q", got, "api.example.com")
	}
	if got := judgeEv["enabled"]; got != false {
		t.Fatalf("Evidence[judge][enabled] = %#v, want false", got)
	}
	if got := judgeEv["key_set"]; got != false {
		t.Fatalf("Evidence[judge][key_set] = %#v, want false", got)
	}
	gotModel, exists := entry.ExternalData["configured_model"]
	wantModel := diagnostic.Text(rawModel)
	if !exists || gotModel != wantModel || strings.Contains(gotModel, "SECRETVAL") {
		t.Fatalf("ExternalData[configured_model] = %q (exists=%v), want %q (sanitized)", gotModel, exists, wantModel)
	}

	// Empty model: configured_model key must be omitted; protocol still present.
	save(map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": "https://api.example.com/v1",
		"model":    "",
	})
	emptyEntry, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "profile", ID: "current"})
	if err != nil {
		t.Fatalf("diagnosticEntry(profile, empty model) failed: %v", err)
	}
	emptyJudgeEv, ok := emptyEntry.Evidence["judge"].(map[string]any)
	if !ok {
		t.Fatalf("Evidence[judge] missing for empty model: %#v", emptyEntry.Evidence["judge"])
	}
	if got := emptyJudgeEv["protocol"]; got != string(judgeProtocolOpenAIResponses) {
		t.Fatalf("Evidence[judge][protocol] for empty model = %#v, want %q", got, judgeProtocolOpenAIResponses)
	}
	if _, exists := emptyJudgeEv["model"]; exists {
		t.Fatalf("Evidence[judge] must not contain model for empty config, got %#v", emptyJudgeEv)
	}
	if val, exists := emptyEntry.ExternalData["configured_model"]; exists {
		t.Fatalf("ExternalData[configured_model] must be absent for empty model, got %q", val)
	}
}

func TestJudgeReuseSavedKeyAcrossProtocols(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	const savedKey = "sk-saved-cross-proto-key"
	var modelsHits, responsesHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			assertAuthHeaderExclusion(t, judgeProtocolOpenAIResponses, r.Header, savedKey)
			modelsHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "m1"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/responses":
			assertAuthHeaderExclusion(t, judgeProtocolOpenAIResponses, r.Header, savedKey)
			responsesHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(protocolOKResponse(judgeProtocolOpenAIResponses, `{"choice":"normal","confidence":0.95}`, 12, 8))
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "m1",
		"key":      savedKey,
	}, 200)

	// Same base_url, switch protocol openai_chat -> openai_responses, leave key empty.
	modelsResp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": srv.URL + "/v1/",
	}, nil)
	if modelsResp.Code != 200 || strings.Contains(modelsResp.Body.String(), savedKey) {
		t.Fatalf("/models reuse across protocol = %d %s", modelsResp.Code, modelsResp.Body.String())
	}
	if modelsHits.Load() != 1 {
		t.Fatalf("expected 1 GET /v1/models hit with saved key, got %d", modelsHits.Load())
	}

	testResp := admin.do("POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": srv.URL + "/v1/",
		"model":    "m1",
	}, nil)
	if testResp.Code != 200 || !strings.Contains(testResp.Body.String(), `"ok":true`) {
		t.Fatalf("draft /test reuse across protocol = %d %s", testResp.Code, testResp.Body.String())
	}
	if responsesHits.Load() != 1 {
		t.Fatalf("expected 1 POST /v1/responses hit with saved key, got %d", responsesHits.Load())
	}

	// Changing base_url without supplying a new key must fail with 400 judge_key_required.
	const otherURL = "https://other.example.com/v1"
	changedModels := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": otherURL,
	}, nil)
	if changedModels.Code != 400 || !strings.Contains(changedModels.Body.String(), "judge_key_required") {
		t.Fatalf("/models changed base_url = %d %s, want 400 judge_key_required", changedModels.Code, changedModels.Body.String())
	}

	changedTest := admin.do("POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": otherURL,
		"model":    "m1",
	}, nil)
	if changedTest.Code != 400 || !strings.Contains(changedTest.Body.String(), "judge_key_required") {
		t.Fatalf("/test changed base_url = %d %s, want 400 judge_key_required", changedTest.Code, changedTest.Body.String())
	}

	changedPut := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": otherURL,
		"model":    "m1",
	}, nil)
	if changedPut.Code != 400 || !strings.Contains(changedPut.Body.String(), "judge_key_required") {
		t.Fatalf("PUT changed base_url = %d %s, want 400 judge_key_required", changedPut.Code, changedPut.Body.String())
	}
}

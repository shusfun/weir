package center

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/setting"
)

func assertAuthHeaderExclusion(t *testing.T, proto judgeProtocol, h http.Header, apiKey string) {
	t.Helper()
	auth := h.Get("Authorization")
	xAPI := h.Get("x-api-key")
	goog := h.Get("x-goog-api-key")
	ver := h.Get("anthropic-version")
	switch proto {
	case judgeProtocolOpenAIChat, judgeProtocolOpenAIResponses:
		wantAuth := ""
		if apiKey != "" {
			wantAuth = "Bearer " + apiKey
		}
		if auth != wantAuth || xAPI != "" || goog != "" || ver != "" {
			t.Fatalf("%s headers invalid (key=%q): Authorization=%q x-api-key=%q x-goog-api-key=%q anthropic-version=%q", proto, apiKey, auth, xAPI, goog, ver)
		}
	case judgeProtocolAnthropic:
		if auth != "" || xAPI != apiKey || goog != "" || ver != judgeAnthropicVersion {
			t.Fatalf("%s headers invalid (key=%q): Authorization=%q x-api-key=%q x-goog-api-key=%q anthropic-version=%q", proto, apiKey, auth, xAPI, goog, ver)
		}
	case judgeProtocolGemini:
		if auth != "" || xAPI != "" || goog != apiKey || ver != "" {
			t.Fatalf("%s headers invalid (key=%q): Authorization=%q x-api-key=%q x-goog-api-key=%q anthropic-version=%q", proto, apiKey, auth, xAPI, goog, ver)
		}
	}
}

func protocolOKResponse(proto judgeProtocol, ansJSON string, pt, ct int64) map[string]any {
	switch proto {
	case judgeProtocolOpenAIChat:
		return judgeResponseEnvelope(ansJSON, "stop", map[string]any{"prompt_tokens": pt, "completion_tokens": ct})
	case judgeProtocolOpenAIResponses:
		return map[string]any{
			"status": "completed",
			"output": []map[string]any{
				{
					"type": "message",
					"content": []map[string]any{
						{"type": "output_text", "text": ansJSON},
					},
				},
			},
			"usage": map[string]any{"input_tokens": pt, "output_tokens": ct},
		}
	case judgeProtocolAnthropic:
		return map[string]any{
			"stop_reason": "tool_use",
			"content": []map[string]any{
				{"type": "tool_use", "name": "submit_judgment", "input": json.RawMessage(ansJSON)},
			},
			"usage": map[string]any{"input_tokens": pt, "output_tokens": ct},
		}
	case judgeProtocolGemini:
		return map[string]any{
			"candidates": []map[string]any{
				{
					"finishReason": "STOP",
					"content": map[string]any{
						"parts": []map[string]any{{"text": ansJSON}},
					},
				},
			},
			"usageMetadata": map[string]any{"promptTokenCount": pt, "candidatesTokenCount": ct},
		}
	default:
		panic("unknown protocol")
	}
}

func TestJudgeProtocolEnumStrictAndUnknownRejected(t *testing.T) {
	parallelTest(t)
	if len(judgeProtocols) != 4 ||
		judgeProtocols[0] != judgeProtocolOpenAIChat ||
		judgeProtocols[1] != judgeProtocolOpenAIResponses ||
		judgeProtocols[2] != judgeProtocolAnthropic ||
		judgeProtocols[3] != judgeProtocolGemini {
		t.Fatalf("unexpected judgeProtocols order: %v", judgeProtocols)
	}
	for _, bad := range []string{"", "OpenAI_Chat", "openai_chat ", "claude", "unknown"} {
		if _, ok := parseJudgeProtocol(bad); ok {
			t.Fatalf("parseJudgeProtocol(%q) = true, want false", bad)
		}
		res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
			Protocol:       bad,
			BaseURL:        "http://127.0.0.1:1",
			Model:          "m",
			TimeoutSeconds: 5,
		}, "sys", "usr")
		if res.Err == nil || res.Code != "invalid_judge_protocol" || res.Attempts != 0 {
			t.Fatalf("callJudgeAPI(%q) = %+v, want invalid_judge_protocol with 0 attempts", bad, res)
		}
	}
}

func TestJudgeAllProtocolsSuccessUsageAuthRedactionAndRedirect(t *testing.T) {
	parallelTest(t)
	const (
		apiKey = "sk-proto-secret-value"
		event  = "user login apiKey=camelSecretApiKey99 accessToken=tok999 clientSecret=csec88 dbPassword=pw777 raw=" + apiKey
	)
	for _, proto := range judgeProtocols {
		t.Run(string(proto), func(t *testing.T) {
			modelName := "cheap-model"
			wantPath := ""
			switch proto {
			case judgeProtocolOpenAIChat:
				wantPath = "/v1/chat/completions"
			case judgeProtocolOpenAIResponses:
				wantPath = "/v1/responses"
			case judgeProtocolAnthropic:
				wantPath = "/v1/messages"
			case judgeProtocolGemini:
				modelName = "models/gemini-2.5-flash"
				wantPath = "/v1beta/models/gemini-2.5-flash:generateContent"
			}

			var capturedBody string
			var capturedHeaders http.Header
			var capturedPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedPath = r.URL.Path
				capturedHeaders = r.Header.Clone()
				b, _ := io.ReadAll(r.Body)
				capturedBody = string(b)
				_ = json.NewEncoder(w).Encode(protocolOKResponse(proto, `{"choice":"suspicious","confidence":0.91}`, 33, 7))
			}))
			defer srv.Close()

			baseSuffix := "/v1"
			if proto == judgeProtocolGemini {
				baseSuffix = "/v1beta"
			}
			usrMsg := buildJudgeUserMessage(event, apiKey)
			res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
				Protocol:       string(proto),
				BaseURL:        srv.URL + baseSuffix,
				Model:          modelName,
				APIKey:         apiKey,
				TimeoutSeconds: 5,
			}, "system prompt", usrMsg)
			if res.Err != nil {
				t.Fatalf("unexpected error: %v (code=%s)", res.Err, res.Code)
			}
			if capturedPath != wantPath {
				t.Fatalf("path = %q, want %q", capturedPath, wantPath)
			}
			if res.Choice != "suspicious" || res.Confidence != 0.91 || !res.UsageReported || res.PromptTokens != 33 || res.CompletionTokens != 7 || res.Attempts != 1 {
				t.Fatalf("unexpected result: %+v", res)
			}
			assertAuthHeaderExclusion(t, proto, capturedHeaders, apiKey)
			for _, secret := range []string{apiKey, "camelSecretApiKey99", "tok999", "csec88", "pw777"} {
				if strings.Contains(capturedBody, secret) {
					t.Fatalf("secret %q leaked in request body: %s", secret, capturedBody)
				}
			}
			if proto == judgeProtocolGemini {
				var gemReq judgeGeminiRequest
				if err := json.Unmarshal([]byte(capturedBody), &gemReq); err != nil {
					t.Fatalf("decode gemini request: %v", err)
				}
				maxOut, _ := gemReq.GenerationConfig["maxOutputTokens"].(float64)
				if maxOut < 512 {
					t.Fatalf("gemini maxOutputTokens = %v, want >= 512", maxOut)
				}
			}

			// Loopback empty API key must omit auth headers.
			resNoKey := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
				Protocol:       string(proto),
				BaseURL:        srv.URL + baseSuffix,
				Model:          modelName,
				APIKey:         "",
				TimeoutSeconds: 5,
			}, "system prompt", usrMsg)
			if resNoKey.Err != nil {
				t.Fatalf("no-key call failed: %+v", resNoKey)
			}
			assertAuthHeaderExclusion(t, proto, capturedHeaders, "")

			// 302 redirect must not be followed.
			var targetHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				targetHits.Add(1)
				w.WriteHeader(200)
			}))
			defer target.Close()
			redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
			}))
			defer redir.Close()
			redirRes := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
				Protocol:       string(proto),
				BaseURL:        redir.URL + baseSuffix,
				Model:          modelName,
				APIKey:         apiKey,
				TimeoutSeconds: 5,
			}, "sys", "usr")
			if redirRes.Err == nil || redirRes.Code != "judge_http_error" || targetHits.Load() != 0 {
				t.Fatalf("302 handling failed: res=%+v targetHits=%d", redirRes, targetHits.Load())
			}
		})
	}
}

func TestJudgeAllProtocolsRejectMalformedResponses(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		proto judgeProtocol
		name  string
		body  string
	}{
		{judgeProtocolOpenAIResponses, "extra_field", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"choice\":\"normal\",\"confidence\":0.9,\"x\":1}"}]}]}`},
		{judgeProtocolOpenAIResponses, "bad_choice", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"choice\":\"bad\",\"confidence\":0.9}"}]}]}`},
		{judgeProtocolOpenAIResponses, "conf_oob", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"choice\":\"normal\",\"confidence\":1.2}"}]}]}`},
		{judgeProtocolOpenAIResponses, "incomplete", `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"{\"choice\":\"normal\",\"confidence\":0.9}"}]}]}`},
		{judgeProtocolOpenAIResponses, "two_texts", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"choice\":\"normal\",\"confidence\":0.9}"},{"type":"output_text","text":"{\"choice\":\"normal\",\"confidence\":0.9}"}]}]}`},
		{judgeProtocolAnthropic, "extra_field", `{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"submit_judgment","input":{"choice":"normal","confidence":0.9,"extra":1}}]}`},
		{judgeProtocolAnthropic, "bad_choice", `{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"submit_judgment","input":{"choice":"bad","confidence":0.9}}]}`},
		{judgeProtocolAnthropic, "conf_oob", `{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"submit_judgment","input":{"choice":"normal","confidence":-0.1}}]}`},
		{judgeProtocolAnthropic, "max_tokens", `{"stop_reason":"max_tokens","content":[{"type":"tool_use","name":"submit_judgment","input":{"choice":"normal","confidence":0.9}}]}`},
		{judgeProtocolAnthropic, "wrong_tool", `{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"other","input":{"choice":"normal","confidence":0.9}}]}`},
		{judgeProtocolAnthropic, "two_tools", `{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"submit_judgment","input":{"choice":"normal","confidence":0.9}},{"type":"tool_use","name":"submit_judgment","input":{"choice":"normal","confidence":0.9}}]}`},
		{judgeProtocolGemini, "extra_field", `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"choice\":\"normal\",\"confidence\":0.9,\"z\":1}"}]}}]}`},
		{judgeProtocolGemini, "bad_choice", `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"choice\":\"evil\",\"confidence\":0.9}"}]}}]}`},
		{judgeProtocolGemini, "conf_oob", `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"choice\":\"normal\",\"confidence\":1.5}"}]}}]}`},
		{judgeProtocolGemini, "max_tokens", `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"{\"choice\":\"normal\",\"confidence\":0.9}"}]}}]}`},
		{judgeProtocolGemini, "two_candidates", `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"choice\":\"normal\",\"confidence\":0.9}"}]}},{"finishReason":"STOP","content":{"parts":[{"text":"{\"choice\":\"normal\",\"confidence\":0.9}"}]}}]}`},
	}
	for _, tc := range cases {
		t.Run(string(tc.proto)+"_"+tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
				Protocol:       string(tc.proto),
				BaseURL:        srv.URL,
				Model:          "m",
				TimeoutSeconds: 5,
			}, "sys", "usr")
			if res.Err == nil || res.Code != "invalid_response" {
				t.Fatalf("got %+v, want invalid_response", res)
			}
		})
	}
	t.Run("gemini_concat_parts", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"choice\":\"normal\","},{"text":"\"confidence\":0.8}"}]}}]}`))
		}))
		defer srv.Close()
		res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
			Protocol:       string(judgeProtocolGemini),
			BaseURL:        srv.URL,
			Model:          "gemini-2.5-flash",
			TimeoutSeconds: 5,
		}, "sys", "usr")
		if res.Err != nil || res.Choice != "normal" || res.Confidence != 0.8 {
			t.Fatalf("got %+v, want normal 0.8", res)
		}
	})
}

func TestJudgeProtocol400FallbackBehavior(t *testing.T) {
	parallelTest(t)

	t.Run("openai_responses_fallback_once_and_second_400_fails", func(t *testing.T) {
		var formats []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req judgeResponsesRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			typ, _ := req.Text.Format["type"].(string)
			formats = append(formats, typ)
			if len(formats) == 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(protocolOKResponse(judgeProtocolOpenAIResponses, `{"choice":"normal","confidence":0.8}`, 10, 5))
		}))
		defer srv.Close()
		res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
			Protocol:       string(judgeProtocolOpenAIResponses),
			BaseURL:        srv.URL,
			Model:          "gpt-4o-mini",
			TimeoutSeconds: 5,
		}, "sys", "usr")
		if res.Err != nil || res.Attempts != 2 || len(formats) != 2 || formats[0] != "json_schema" || formats[1] != "json_object" {
			t.Fatalf("fallback failed: res=%+v formats=%v", res, formats)
		}

		var hits atomic.Int32
		always400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer always400.Close()
		res2 := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
			Protocol:       string(judgeProtocolOpenAIResponses),
			BaseURL:        always400.URL,
			Model:          "m",
			TimeoutSeconds: 5,
		}, "sys", "usr")
		if res2.Err == nil || res2.Code != "judge_http_error" || res2.Attempts != 2 || hits.Load() != 2 {
			t.Fatalf("second 400 failed: res=%+v hits=%d", res2, hits.Load())
		}
	})

	t.Run("openai_chat_second_400_fails", func(t *testing.T) {
		var hits atomic.Int32
		always400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer always400.Close()
		res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
			Protocol:       string(judgeProtocolOpenAIChat),
			BaseURL:        always400.URL,
			Model:          "m",
			TimeoutSeconds: 5,
		}, "sys", "usr")
		if res.Err == nil || res.Code != "judge_http_error" || res.Attempts != 2 || hits.Load() != 2 {
			t.Fatalf("openai_chat double 400: res=%+v hits=%d", res, hits.Load())
		}
	})

	for _, proto := range []judgeProtocol{judgeProtocolAnthropic, judgeProtocolGemini} {
		t.Run(string(proto)+"_no_400_fallback", func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer srv.Close()
			res := callJudgeAPI(t.Context(), newJudgeHTTPClient(), judgeClientConfig{
				Protocol:       string(proto),
				BaseURL:        srv.URL,
				Model:          "m",
				TimeoutSeconds: 5,
			}, "sys", "usr")
			if res.Err == nil || res.Code != "judge_http_error" || res.Attempts != 1 || hits.Load() != 1 {
				t.Fatalf("%s unexpectedly retried 400: res=%+v hits=%d", proto, res, hits.Load())
			}
		})
	}
}

func TestJudgeProtocolValidationEndpointRejectionAndFingerprint(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	// PUT / test / models reject missing or wrong-case protocol with 400 invalid_judge_protocol
	for _, badProto := range []string{"", "OpenAI_Chat"} {
		for _, tc := range []struct {
			path string
			body map[string]any
		}{
			{"/api/v1/admin/defense/judge", map[string]any{"enabled": false, "protocol": badProto, "base_url": "https://api.openai.com/v1", "model": "gpt-4o-mini"}},
			{"/api/v1/admin/defense/judge/test", map[string]any{"protocol": badProto, "base_url": "https://api.openai.com/v1", "model": "gpt-4o-mini", "key": "sk-x"}},
			{"/api/v1/admin/defense/judge/models", map[string]any{"protocol": badProto, "base_url": "https://api.openai.com/v1", "key": "sk-x"}},
		} {
			method := "POST"
			if tc.path == "/api/v1/admin/defense/judge" {
				method = "PUT"
			}
			resp := admin.do(method, tc.path, tc.body, nil)
			if resp.Code != 400 || !strings.Contains(resp.Body.String(), "invalid_judge_protocol") {
				t.Fatalf("%s %s proto=%q: code=%d body=%s", method, tc.path, badProto, resp.Code, resp.Body.String())
			}
		}
	}

	// Endpoint suffixes rejected with 400 judge_base_url_has_endpoint
	for _, badURL := range []string{
		"https://api.openai.com/v1/chat/completions",
		"https://api.openai.com/v1/responses",
		"https://api.anthropic.com/v1/messages",
		"https://api.openai.com/v1/models",
		"https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent",
	} {
		resp := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{
			"enabled":  false,
			"protocol": string(judgeProtocolOpenAIChat),
			"base_url": badURL,
			"model":    "m",
		}, nil)
		if resp.Code != 400 || !strings.Contains(resp.Body.String(), "judge_base_url_has_endpoint") {
			t.Fatalf("bad endpoint URL %q: code=%d body=%s", badURL, resp.Code, resp.Body.String())
		}
	}

	// Changing protocol changes fingerprint, invalidates verified, and requires re-test
	srv := opsJudge(t, "normal")
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"protocol": string(judgeProtocolOpenAIChat), "base_url": srv.URL + "/v1", "model": "m"})
	got := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	if got["protocol"] != "openai_chat" || got["verified"] != true {
		t.Fatalf("expected openai_chat verified=true, got %+v", got)
	}
	enableChanged := admin.do("PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  true,
		"protocol": string(judgeProtocolOpenAIResponses),
		"base_url": srv.URL + "/v1",
		"model":    "m",
	}, nil)
	if enableChanged.Code != 409 || !strings.Contains(enableChanged.Body.String(), "judge_verification_required") {
		t.Fatalf("expected 409 judge_verification_required after protocol change, got %d %s", enableChanged.Code, enableChanged.Body.String())
	}

	// Stored missing/invalid protocol stays readable on GET (200) and fails closed on judgeConfig (false).
	// Extended recovery, diagnostics, classify, and DELETE assertions live in judge_hardening_test.go.
	dirty := map[string]any{"enabled": true, "base_url": "https://api.example.com/v1", "model": "m"}
	if err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(dirty).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	getBad := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	badHealth, _ := getBad["health"].(map[string]any)
	if getBad["protocol"] != "" || badHealth["state"] != "failed" || badHealth["code"] != "invalid_judge_protocol" {
		t.Fatalf("stored missing protocol GET = %+v, want protocol=\"\" and failed/invalid_judge_protocol", getBad)
	}
	if _, ok := s.judgeConfig(t.Context()); ok {
		t.Fatal("judgeConfig must return false for stored missing protocol")
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": "https://api.example.com/v1",
		"model":    "m",
	}, 200)
	afterPut := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	if afterPut["protocol"] != "openai_chat" {
		t.Fatalf("GET after PUT openai_chat = %+v, want protocol=openai_chat", afterPut)
	}
}

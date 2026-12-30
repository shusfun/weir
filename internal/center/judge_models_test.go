package center

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestJudgeModelsAllProtocolsPaginationFilterDedupeAndSort(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	t.Run("openai_chat_and_responses", func(t *testing.T) {
		for _, proto := range []judgeProtocol{judgeProtocolOpenAIChat, judgeProtocolOpenAIResponses} {
			var gotHeader http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
					http.NotFound(w, r)
					return
				}
				gotHeader = r.Header.Clone()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{
						{"id": "gpt-4o-mini"},
						{"id": "gpt-4.1-nano"},
						{"id": "gpt-4o-mini"},
					},
				})
			}))
			defer srv.Close()

			const secret = "sk-models-openai-secret"
			resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
				"protocol": string(proto),
				"base_url": srv.URL + "/v1",
				"key":      secret,
			}, nil)
			if resp.Code != 200 || strings.Contains(resp.Body.String(), secret) {
				t.Fatalf("%s: code=%d body=%s", proto, resp.Code, resp.Body.String())
			}
			assertAuthHeaderExclusion(t, proto, gotHeader, secret)
			var out judgeModelsResponse
			if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Models) != 2 || out.Models[0].ID != "gpt-4.1-nano" || out.Models[1].ID != "gpt-4o-mini" || out.Models[0].Name != "" || out.Truncated {
				t.Fatalf("%s: unexpected models %+v", proto, out)
			}
		}
	})

	t.Run("anthropic_pagination_and_display_name", func(t *testing.T) {
		var pages atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" {
				http.NotFound(w, r)
				return
			}
			assertAuthHeaderExclusion(t, judgeProtocolAnthropic, r.Header, "sk-ant-secret")
			if r.URL.Query().Get("limit") != "1000" {
				t.Errorf("limit = %q, want 1000", r.URL.Query().Get("limit"))
			}
			if pages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data":     []map[string]any{{"id": "claude-z", "display_name": "Claude Z"}, {"id": "claude-a", "display_name": "Claude A"}},
					"has_more": true,
					"last_id":  "claude-a",
				})
				return
			}
			if r.URL.Query().Get("after_id") != "claude-a" {
				t.Errorf("after_id = %q, want claude-a", r.URL.Query().Get("after_id"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":     []map[string]any{{"id": "claude-a", "display_name": "Claude A"}, {"id": "claude-b", "display_name": "Claude B"}},
				"has_more": false,
			})
		}))
		defer srv.Close()

		resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
			"protocol": string(judgeProtocolAnthropic),
			"base_url": srv.URL + "/v1",
			"key":      "sk-ant-secret",
		}, nil)
		if resp.Code != 200 || strings.Contains(resp.Body.String(), "sk-ant-secret") {
			t.Fatalf("anthropic models: code=%d body=%s", resp.Code, resp.Body.String())
		}
		var out judgeModelsResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Models) != 3 || out.Models[0].ID != "claude-a" || out.Models[0].Name != "Claude A" || out.Models[1].ID != "claude-b" || out.Models[2].ID != "claude-z" {
			t.Fatalf("unexpected anthropic models: %+v", out)
		}
	})

	t.Run("gemini_pagination_and_generateContent_filter", func(t *testing.T) {
		var pages atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1beta/models" {
				http.NotFound(w, r)
				return
			}
			assertAuthHeaderExclusion(t, judgeProtocolGemini, r.Header, "gem-key-secret")
			if r.URL.Query().Get("pageSize") != "1000" {
				t.Errorf("pageSize = %q, want 1000", r.URL.Query().Get("pageSize"))
			}
			if pages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"models": []map[string]any{
						{"name": "models/gemini-2.5-pro", "displayName": "Gemini 2.5 Pro", "supportedGenerationMethods": []string{"generateContent"}},
						{"name": "models/text-embedding-004", "displayName": "Embedding", "supportedGenerationMethods": []string{"embedContent"}},
					},
					"nextPageToken": "page-2",
				})
				return
			}
			if r.URL.Query().Get("pageToken") != "page-2" {
				t.Errorf("pageToken = %q, want page-2", r.URL.Query().Get("pageToken"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "models/gemini-2.5-flash", "displayName": "Gemini 2.5 Flash", "supportedGenerationMethods": []string{"generateContent", "countTokens"}},
					{"name": "models/gemini-2.5-pro", "displayName": "Gemini 2.5 Pro", "supportedGenerationMethods": []string{"generateContent"}},
				},
			})
		}))
		defer srv.Close()

		resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
			"protocol": string(judgeProtocolGemini),
			"base_url": srv.URL + "/v1beta",
			"key":      "gem-key-secret",
		}, nil)
		if resp.Code != 200 || strings.Contains(resp.Body.String(), "gem-key-secret") {
			t.Fatalf("gemini models: code=%d body=%s", resp.Code, resp.Body.String())
		}
		var out judgeModelsResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Models) != 2 || out.Models[0].ID != "gemini-2.5-flash" || out.Models[0].Name != "Gemini 2.5 Flash" || out.Models[1].ID != "gemini-2.5-pro" {
			t.Fatalf("unexpected gemini models: %+v", out)
		}
	})

	t.Run("empty_list_returns_200_array", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		}))
		defer srv.Close()
		resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
			"protocol": string(judgeProtocolOpenAIChat),
			"base_url": srv.URL + "/v1",
		}, nil)
		if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"models":[]`) {
			t.Fatalf("empty list = %d %s", resp.Code, resp.Body.String())
		}
	})
}

func TestJudgeModelsKeyReusePermissionsAndSideEffects(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	var seenAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth.Store(r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "m1"}}})
	}))
	defer srv.Close()

	const savedKey = "sk-saved-models-key"
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "m1",
		"key":      savedKey,
	}, 200)

	// Same base_url without key reuses saved key and never leaks it
	seenAuth.Store("")
	reuse := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1/",
	}, nil)
	if reuse.Code != 200 || strings.Contains(reuse.Body.String(), savedKey) {
		t.Fatalf("reuse = %d %s", reuse.Code, reuse.Body.String())
	}
	if got, _ := seenAuth.Load().(string); got != "Bearer "+savedKey {
		t.Fatalf("expected reused Bearer key, got %q", got)
	}

	// Changed non-loopback base_url without key -> 400 judge_key_required
	changed := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": "https://other.example.com/v1",
	}, nil)
	if changed.Code != 400 || !strings.Contains(changed.Body.String(), "judge_key_required") {
		t.Fatalf("changed url = %d %s, want 400 judge_key_required", changed.Code, changed.Body.String())
	}

	// clear_key + non-empty key -> 400 invalid_secret_replacement
	conflict := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  srv.URL + "/v1",
		"key":       "sk-new",
		"clear_key": true,
	}, nil)
	if conflict.Code != 400 || !strings.Contains(conflict.Body.String(), "invalid_secret_replacement") {
		t.Fatalf("conflict = %d %s", conflict.Code, conflict.Body.String())
	}

	// clear_key on loopback does NOT reuse saved key
	seenAuth.Store("sentinel")
	cleared := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  srv.URL + "/v1",
		"clear_key": true,
	}, nil)
	if cleared.Code != 200 {
		t.Fatalf("cleared loopback = %d %s", cleared.Code, cleared.Body.String())
	}
	if got, _ := seenAuth.Load().(string); got != "" {
		t.Fatalf("clear_key must not reuse saved key, got Authorization=%q", got)
	}

	// clear_key on saved non-loopback base_url -> 400 judge_key_required
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": "https://remote.example.com/v1",
		"model":    "m1",
		"key":      savedKey,
	}, 200)
	clearedRemote := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  "https://remote.example.com/v1",
		"clear_key": true,
	}, nil)
	if clearedRemote.Code != 400 || !strings.Contains(clearedRemote.Body.String(), "judge_key_required") {
		t.Fatalf("cleared remote = %d %s, want 400 judge_key_required", clearedRemote.Code, clearedRemote.Body.String())
	}

	// Must not alter judge health or record judge usage
	s.judgeState.RLock()
	hasCall := s.judgeState.hasCall
	s.judgeState.RUnlock()
	if hasCall {
		t.Fatal("listing models must not mutate judge health state")
	}
	usage := mustJSON(t, admin, "GET", "/api/v1/admin/ai/usage?days=1", nil, 200)
	if calls := usage["totals"].(map[string]any)["judge"].(map[string]any)["calls"].(float64); calls != 0 {
		t.Fatalf("listing models recorded judge calls: %v", calls)
	}
}

func TestJudgeModelsErrorsLimitsAndTimeout(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	for _, tc := range []struct {
		name     string
		status   int
		wantCode string
	}{
		{"401_auth_failed", 401, "judge_auth_failed"},
		{"429_rate_limited", 429, "judge_rate_limited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
				"protocol": string(judgeProtocolOpenAIChat),
				"base_url": srv.URL + "/v1",
			}, nil)
			if resp.Code != 502 || !strings.Contains(resp.Body.String(), tc.wantCode) {
				t.Fatalf("%s = %d %s, want 502 %s", tc.name, resp.Code, resp.Body.String(), tc.wantCode)
			}
		})
	}

	t.Run("oversized_over_2MiB", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}],"pad":"` + strings.Repeat("a", judgeModelsMaxPageBytes+10) + `"}`))
		}))
		defer srv.Close()
		resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
			"protocol": string(judgeProtocolOpenAIChat),
			"base_url": srv.URL + "/v1",
		}, nil)
		if resp.Code != 502 || !strings.Contains(resp.Body.String(), "judge_models_invalid_response") {
			t.Fatalf("oversized = %d %s, want 502 judge_models_invalid_response", resp.Code, resp.Body.String())
		}
	})

	t.Run("truncated_over_2000_models", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			data := make([]map[string]string, 2005)
			for i := range data {
				data[i] = map[string]string{"id": fmt.Sprintf("model-%04d", i)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		}))
		defer srv.Close()
		resp := admin.do("POST", "/api/v1/admin/defense/judge/models", map[string]any{
			"protocol": string(judgeProtocolOpenAIChat),
			"base_url": srv.URL + "/v1",
		}, nil)
		var out judgeModelsResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if resp.Code != 200 || !out.Truncated || len(out.Models) != judgeModelsMaxCount {
			t.Fatalf("truncation = code=%d len=%d truncated=%v", resp.Code, len(out.Models), out.Truncated)
		}
	})

	t.Run("timeout_returns_504", func(t *testing.T) {
		client := &http.Client{
			Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
				return nil, timeoutNetError{msg: "i/o timeout"}
			}),
		}
		_, status, code, err := fetchJudgeModels(t.Context(), client, string(judgeProtocolOpenAIChat), "https://api.example.com/v1", "sk-x")
		if err == nil || status != 504 || code != "judge_models_timeout" {
			t.Fatalf("got status=%d code=%q err=%v, want 504 judge_models_timeout", status, code, err)
		}
	})

	t.Run("repeated_cursor_rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":     []map[string]any{{"id": "c1", "display_name": "C1"}},
				"has_more": true,
				"last_id":  "same",
			})
		}))
		defer srv.Close()
		_, status, code, err := fetchJudgeModels(t.Context(), newJudgeHTTPClient(), string(judgeProtocolAnthropic), srv.URL+"/v1", "sk-x")
		if err == nil || status != 502 || code != "judge_models_invalid_response" {
			t.Fatalf("repeated cursor = %d %s %v", status, code, err)
		}
	})

	t.Run("302_redirect_not_followed", func(t *testing.T) {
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
		_, status, code, err := fetchJudgeModels(t.Context(), newJudgeHTTPClient(), string(judgeProtocolOpenAIChat), redir.URL+"/v1", "sk-secret")
		if err == nil || status != 502 || code != "judge_http_error" || targetHits.Load() != 0 {
			t.Fatalf("302 models = %d %s %v targetHits=%d", status, code, err, targetHits.Load())
		}
	})
}

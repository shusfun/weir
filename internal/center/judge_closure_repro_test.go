package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/setting"
)

type timeoutNetError struct{ msg string }

func (e timeoutNetError) Error() string   { return e.msg }
func (e timeoutNetError) Timeout() bool   { return true }
func (e timeoutNetError) Temporary() bool { return true }

func TestJudgeHealthEpochClearDuringInFlightCall(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	inFlight := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-inFlight:
		default:
			close(inFlight)
		}
		<-release
		_ = json.NewEncoder(w).Encode(judgeResponseEnvelope(`{"choice":"normal","confidence":0.9}`, "stop", nil))
	}))
	defer srv.Close()

	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": srv.URL, "model": "old-model"})
	j, ok := s.judgeConfig(t.Context())
	if !ok {
		t.Fatal("expected judgeConfig ok")
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = s.classify(t.Context(), j, "test event")
	}()

	<-inFlight
	if resp := admin.do("DELETE", "/api/v1/admin/defense/judge", nil, nil); resp.Code != 204 {
		t.Fatalf("DELETE judge = %d, want 204", resp.Code)
	}
	close(release)
	wg.Wait()

	s.judgeState.RLock()
	hasCall := s.judgeState.hasCall
	s.judgeState.RUnlock()
	if hasCall {
		t.Fatalf("stale in-flight call overwrote cleared judge health state")
	}
	if h := s.judgeHealthFromSettings(judgeSettings{Enabled: true, Model: "new-model"}); h.State != "unknown" {
		t.Fatalf("new config health = %+v, want unknown", h)
	}
}

func TestJudgeHealthEpochPutDuringInFlightCall(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	inFlight := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-inFlight:
		default:
			close(inFlight)
		}
		<-release
		_ = json.NewEncoder(w).Encode(judgeResponseEnvelope(`{"choice":"normal","confidence":0.9}`, "stop", nil))
	}))
	defer srv.Close()

	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": srv.URL, "model": "old-model"})
	j, ok := s.judgeConfig(t.Context())
	if !ok {
		t.Fatal("expected judgeConfig ok")
	}
	if err := s.Store.KV.Set(t.Context(), judgeVerificationKey(judgeFingerprint(string(judgeProtocolOpenAIChat), srv.URL, "new-model", "")), "fixture-verified", time.Hour); err != nil {
		t.Fatal(err)
	}
	epochBefore := s.judgeHealthEpoch()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = s.classify(t.Context(), j, "test event")
	}()

	<-inFlight
	putRes := mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  true,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL,
		"model":    "new-model",
	}, 200)
	if putRes["model"] != "new-model" {
		t.Fatalf("PUT model = %v, want new-model", putRes["model"])
	}
	close(release)
	wg.Wait()

	if epochAfter := s.judgeHealthEpoch(); epochAfter <= epochBefore {
		t.Fatalf("expected judge health epoch to advance after PUT: before=%d after=%d", epochBefore, epochAfter)
	}
	s.judgeState.RLock()
	hasCall := s.judgeState.hasCall
	s.judgeState.RUnlock()
	if hasCall {
		t.Fatalf("stale in-flight call overwrote judge health state after PUT")
	}
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "unknown" || h.Model != "new-model" {
		t.Fatalf("health after PUT = %+v, want state=unknown model=new-model", h)
	}
	getRes := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	health, _ := getRes["health"].(map[string]any)
	if health["state"] != "unknown" || health["model"] != "new-model" {
		t.Fatalf("GET health after PUT = %+v, want unknown/new-model", health)
	}
}

func TestJudgeSettingsViewDecryptFailure(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	cfg := judgeSettings{
		Enabled:        true,
		Protocol:       string(judgeProtocolOpenAIChat),
		BaseURL:        "https://judge.example.com/v1",
		Model:          "cheap-model",
		Key:            "not-a-valid-ciphertext",
		TimeoutSeconds: 15,
	}
	if _, err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(mustToMap(t, cfg)).Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	res := mustJSON(t, admin, "GET", "/api/v1/admin/defense/judge", nil, 200)
	if res["verified"] != false {
		t.Fatalf("verified = %v, want false", res["verified"])
	}
	health, _ := res["health"].(map[string]any)
	if health["state"] != "unknown" || health["code"] != "judge_credentials_unavailable" {
		t.Fatalf("health = %+v, want unknown/judge_credentials_unavailable", health)
	}
}

func TestJudgeClientNetTimeoutAndRetryHTTPStatus(t *testing.T) {
	parallelTest(t)

	t.Run("net_error_timeout_classified", func(t *testing.T) {
		code := classifyJudgeContextOrNetErr(context.Background(), timeoutNetError{msg: "i/o timeout"})
		if code != "inference_timeout" {
			t.Fatalf("got %q, want inference_timeout", code)
		}
	})

	t.Run("retry_resets_http_status", func(t *testing.T) {
		var calls atomic.Int32
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Body:       http.NoBody,
						Header:     make(http.Header),
					}, nil
				}
				return nil, timeoutNetError{msg: "dial timeout"}
			}),
		}
		res := callJudgeAPI(t.Context(), client, judgeClientConfig{
			Protocol:       string(judgeProtocolOpenAIChat),
			BaseURL:        "https://judge.example.com/v1",
			Model:          "m",
			TimeoutSeconds: 5,
		}, "sys", "usr")
		if res.Attempts != 2 || res.Code != "inference_timeout" || res.HTTPStatus != 0 {
			t.Fatalf("got attempts=%d code=%q status=%d, want 2/inference_timeout/0", res.Attempts, res.Code, res.HTTPStatus)
		}
	})

	t.Run("ai_profile_unavailable_does_not_taint_health", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		// Save invalid ai-profile JSON so s.aiProfile returns an error.
		saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": "http://127.0.0.1:19999/v1", "model": "cheap-model"})
		if err := s.Store.Ent.Setting.Create().SetKey(aiProfileKey).SetValue(map[string]any{"schema": 99}).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
			t.Fatalf("create bad ai-profile: %v", err)
		}
		s.clearJudgeHealth()
		j, ok := s.judgeConfig(t.Context())
		if !ok {
			t.Fatal("expected judgeConfig ok")
		}
		v, err := s.classify(t.Context(), j, "event")
		if err == nil {
			t.Fatal("expected error from invalid ai-profile")
		}
		if v == nil || v.Code != "ai_profile_unavailable" {
			t.Fatalf("verdict = %+v, want code ai_profile_unavailable", v)
		}
		if h := s.judgeHealthSnapshot(t.Context()); h.State != "unknown" {
			t.Fatalf("health = %+v, want unknown (must not mark judge failed)", h)
		}
	})
}

func TestJudgeTestEndpointClearKey(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)

	var seenAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth.Store(r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(judgeResponseEnvelope(`{"choice":"suspicious","confidence":0.9}`, "stop", nil))
	}))
	defer srv.Close()

	// 1. clear_key + non-empty key -> 400 invalid_secret_replacement
	resp1 := admin.do("POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  "https://judge.example.com/v1",
		"model":     "cheap-model",
		"key":       "sk-new",
		"clear_key": true,
	}, nil)
	if resp1.Code != 400 || !strings.Contains(resp1.Body.String(), "invalid_secret_replacement") {
		t.Fatalf("clear_key+key = %d %s, want 400 invalid_secret_replacement", resp1.Code, resp1.Body.String())
	}

	// 2. Saved non-loopback key + clear_key:true + empty key -> 400 judge_key_required
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": "https://judge.example.com/v1",
		"model":    "cheap-model",
		"key":      "sk-saved-remote",
	}, 200)
	resp2 := admin.do("POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  "https://judge.example.com/v1",
		"model":     "cheap-model",
		"key":       "",
		"clear_key": true,
	}, nil)
	if resp2.Code != 400 || !strings.Contains(resp2.Body.String(), "judge_key_required") {
		t.Fatalf("clear_key non-loopback = %d %s, want 400 judge_key_required", resp2.Code, resp2.Body.String())
	}

	// 3. Saved loopback key + clear_key:true + empty key -> 200 and no Authorization header sent
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/judge", map[string]any{
		"enabled":  false,
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": srv.URL + "/v1",
		"model":    "cheap-model",
		"key":      "sk-saved-loopback",
	}, 200)
	seenAuth.Store("sentinel")
	resp3 := mustJSON(t, admin, "POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol":  string(judgeProtocolOpenAIChat),
		"base_url":  srv.URL + "/v1",
		"model":     "cheap-model",
		"key":       "",
		"clear_key": true,
	}, 200)
	if resp3["ok"] != true {
		t.Fatalf("clear_key loopback test = %+v, want ok=true", resp3)
	}
	if got, _ := seenAuth.Load().(string); got != "" {
		t.Fatalf("clear_key loopback sent Authorization = %q, want empty", got)
	}
}

func TestJudgeTestEndpointFailureNotification(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": failSrv.URL + "/v1", "model": "cheap-model"})

	_, seq, _ := s.events.since(0)
	hasJudgeSince := func(from uint64) (bool, uint64) {
		nudges, last, _ := s.events.since(from)
		for _, n := range nudges {
			if n.Kind == "judge" {
				return true, last
			}
		}
		return false, last
	}

	// Draft failure must NOT notify judge health change.
	mustJSON(t, admin, "POST", "/api/v1/admin/defense/judge/test", map[string]any{
		"protocol": string(judgeProtocolOpenAIChat),
		"base_url": failSrv.URL + "/v1",
		"model":    "other-model",
	}, 200)
	var found bool
	if found, seq = hasJudgeSince(seq); found {
		t.Fatal("draft test failure unexpectedly notified judge")
	}

	// Saved config failure MUST notify judge health change.
	mustJSON(t, admin, "POST", "/api/v1/admin/defense/judge/test", nil, 200)
	if found, _ = hasJudgeSince(seq); !found {
		t.Fatal("saved config test failure did not notify judge")
	}
}

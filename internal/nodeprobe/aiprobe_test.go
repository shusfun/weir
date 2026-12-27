package nodeprobe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestAIProbeClassifyResponses(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		status   int
		header   http.Header
		body     string
		err      error
		want     string
	}{
		{
			name:     "openai-401-invalid-request",
			provider: contracts.AIProviderOpenAI,
			status:   http.StatusUnauthorized,
			body:     `{"error":{"type":"invalid_request_error","message":"Missing bearer authentication"}}`,
			want:     contracts.AIProbeReachable,
		},
		{
			name:     "openai-403-geo-blocked",
			provider: contracts.AIProviderOpenAI,
			status:   http.StatusForbidden,
			body:     `{"error":{"code":"unsupported_country_region_territory","message":"Country, region, or territory not supported"}}`,
			want:     contracts.AIProbeGeoBlocked,
		},
		{
			name:     "anthropic-401-auth-error",
			provider: contracts.AIProviderAnthropic,
			status:   http.StatusUnauthorized,
			body:     `{"type":"error","error":{"type":"authentication_error","message":"x-api-key header is required"}}`,
			want:     contracts.AIProbeReachable,
		},
		{
			name:     "anthropic-403-not-available",
			provider: contracts.AIProviderAnthropic,
			status:   http.StatusForbidden,
			body:     `{"error":{"message":"Service not available in your country"}}`,
			want:     contracts.AIProbeGeoBlocked,
		},
		{
			name:     "gemini-400-api-key-invalid",
			provider: contracts.AIProviderGoogle,
			status:   http.StatusBadRequest,
			body:     `{"error":{"code":400,"status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`,
			want:     contracts.AIProbeReachable,
		},
		{
			name:     "gemini-400-failed-precondition",
			provider: contracts.AIProviderGoogle,
			status:   http.StatusBadRequest,
			body:     `{"error":{"code":400,"status":"FAILED_PRECONDITION","message":"User location is not supported for the API use."}}`,
			want:     contracts.AIProbeGeoBlocked,
		},
		{
			name:     "gemini-403-user-location",
			provider: contracts.AIProviderGoogle,
			status:   http.StatusForbidden,
			body:     `{"error":{"code":403,"message":"User location is not supported"}}`,
			want:     contracts.AIProbeGeoBlocked,
		},
		{
			name:     "cf-mitigated-header",
			provider: contracts.AIProviderOpenAI,
			status:   http.StatusForbidden,
			header:   http.Header{"Cf-Mitigated": []string{"challenge"}},
			body:     `blocked`,
			want:     contracts.AIProbeCFChallenge,
		},
		{
			name:     "cf-403-just-a-moment",
			provider: contracts.AIProviderAnthropic,
			status:   http.StatusForbidden,
			body:     `<html><title>Just a moment...</title><script src="/cdn-cgi/challenge-platform/h/b"></script></html>`,
			want:     contracts.AIProbeCFChallenge,
		},
		{
			name:     "cf-503-challenge",
			provider: contracts.AIProviderGoogle,
			status:   http.StatusServiceUnavailable,
			body:     `<div id="cf-chl-widget"></div>`,
			want:     contracts.AIProbeCFChallenge,
		},
		{
			name:     "connection-refused",
			provider: contracts.AIProviderOpenAI,
			err:      &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")},
			want:     contracts.AIProbeUnreachable,
		},
		{
			name:     "deadline-exceeded",
			provider: contracts.AIProviderAnthropic,
			err:      context.DeadlineExceeded,
			want:     contracts.AIProbeUnreachable,
		},
		{
			name:     "context-canceled",
			provider: contracts.AIProviderGoogle,
			err:      context.Canceled,
			want:     contracts.AIProbeUnknown,
		},
		{
			name:     "http-500-unknown",
			provider: contracts.AIProviderOpenAI,
			status:   http.StatusInternalServerError,
			body:     `internal server error`,
			want:     contracts.AIProbeUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyAIResponse(tc.provider, tc.status, tc.header, []byte(tc.body), tc.err)
			if got != tc.want {
				t.Fatalf("ClassifyAIResponse(%s, %d) = %q, want %q", tc.provider, tc.status, got, tc.want)
			}
		})
	}
}

func TestAIProbeNoRedirectNoCredentialsAndAllKeys(t *testing.T) {
	var redirectTargetHits atomic.Int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer redirectTarget.Close()

	var sawAuthHeader atomic.Bool
	var sawAPIKeyHeader atomic.Bool

	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuthHeader.Store(true)
		}
		if r.Header.Get("x-api-key") != "" {
			sawAPIKeyHeader.Store(true)
		}
		http.Redirect(w, r, redirectTarget.URL, http.StatusFound)
	}))
	defer openaiSrv.Close()

	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuthHeader.Store(true)
		}
		if r.Header.Get("x-api-key") != "" {
			sawAPIKeyHeader.Store(true)
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error"}}`))
	}))
	defer anthropicSrv.Close()

	googleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuthHeader.Store(true)
		}
		if r.Header.Get("x-api-key") != "" {
			sawAPIKeyHeader.Store(true)
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"details":[{"reason":"API_KEY_INVALID"}]}}`))
	}))
	defer googleSrv.Close()

	urls := map[string]string{
		contracts.AIProviderOpenAI:    openaiSrv.URL,
		contracts.AIProviderAnthropic: anthropicSrv.URL,
		contracts.AIProviderGoogle:    googleSrv.URL,
	}
	res := probeAIWithURLs(t.Context(), &http.Client{Transport: http.DefaultTransport}, func(provider string) (string, bool) {
		u, ok := urls[provider]
		return u, ok
	})

	if len(res) != 3 {
		t.Fatalf("expected 3 provider keys, got %+v", res)
	}
	if sawAuthHeader.Load() || sawAPIKeyHeader.Load() {
		t.Fatalf("expected no Authorization/x-api-key headers sent, auth=%v apiKey=%v", sawAuthHeader.Load(), sawAPIKeyHeader.Load())
	}
	if redirectTargetHits.Load() != 0 {
		t.Fatalf("expected ProbeAI not to follow redirects, got %d hits", redirectTargetHits.Load())
	}
	if res[contracts.AIProviderOpenAI] != contracts.AIProbeUnknown {
		t.Fatalf("expected openai 302 -> unknown, got %q", res[contracts.AIProviderOpenAI])
	}
	if res[contracts.AIProviderAnthropic] != contracts.AIProbeReachable {
		t.Fatalf("expected anthropic -> reachable, got %q", res[contracts.AIProviderAnthropic])
	}
	if res[contracts.AIProviderGoogle] != contracts.AIProbeReachable {
		t.Fatalf("expected google -> reachable, got %q", res[contracts.AIProviderGoogle])
	}
}

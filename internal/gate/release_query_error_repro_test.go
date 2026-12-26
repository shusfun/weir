package gate

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

type errReadCloser struct{ err error }

func (r errReadCloser) Read([]byte) (int, error) { return 0, r.err }
func (r errReadCloser) Close() error             { return nil }

func TestReleaseQueryPreservesStructuredErrorCodes(t *testing.T) {
	q := contracts.ReleaseQueryTask{Repository: "owner/repo", PerPage: 10, MaxBytes: 128}
	payload, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	task := contracts.Task{Kind: contracts.TaskReleaseQuery, Payload: payload}

	cases := []struct {
		name string
		rt   taskTransport
		want string
	}{
		{
			name: "deadline timeout",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, context.DeadlineExceeded
			},
			want: "release_timeout",
		},
		{
			name: "dns failure",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, &net.DNSError{Err: "no such host", Name: "api.github.com"}
			},
			want: "release_dns_failed",
		},
		{
			name: "publicnet unresolvable",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, errors.New("public_address_unresolvable")
			},
			want: "release_dns_failed",
		},
		{
			name: "private address rejected",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, errors.New("public_address_private")
			},
			want: "release_address_private",
		},
		{
			name: "tls failure",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, x509.UnknownAuthorityError{}
			},
			want: "release_tls_failed",
		},
		{
			name: "connection failed",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, errors.New("public_connection_failed")
			},
			want: "release_connection_failed",
		},
		{
			name: "redirect rejected",
			rt: func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://evil.example/secret-token"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    r,
				}, nil
			},
			want: "release_redirect_rejected",
		},
		{
			name: "http 401 unauthorized",
			rt: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("secret"))}, nil
			},
			want: "release_http_unauthorized",
		},
		{
			name: "http 502 server error",
			rt: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("bad gateway"))}, nil
			},
			want: "release_http_server_error",
		},
		{
			name: "http 418 rejected",
			rt: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusTeapot, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("nope"))}, nil
			},
			want: "release_http_rejected",
		},
		{
			name: "response read failed",
			rt: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: errReadCloser{err: errors.New("reset by peer secret-url")}}, nil
			},
			want: "release_read_failed",
		},
		{
			name: "response too large",
			rt: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(strings.Repeat("a", 256)))}, nil
			},
			want: "release_response_too_large",
		},
		{
			name: "response invalid json",
			rt: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{bad"))}, nil
			},
			want: "release_response_invalid",
		},
		{
			name: "url error never leaks token",
			rt: func(*http.Request) (*http.Response, error) {
				return nil, &url.Error{Op: "Get", URL: "https://api.github.com/secret-token", Err: context.DeadlineExceeded}
			},
			want: "release_timeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: tc.rt}
			_, err := executeNetworkTask(t.Context(), task, client)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.want)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "evil.example") {
				t.Fatalf("error leaked sensitive detail: %q", err.Error())
			}
			got := networkErrorCode(err)
			if got != tc.want {
				t.Fatalf("err=%q networkErrorCode=%q, want %q", err.Error(), got, tc.want)
			}
		})
	}
}

func TestExecuteTaskDeadlineExpirySkipsFinalizingAndCancelled(t *testing.T) {
	var mu sync.Mutex
	var ops []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/")
		op := parts[len(parts)-1]
		mu.Lock()
		ops = append(ops, op)
		mu.Unlock()
		switch op {
		case "renew":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"lease_until":"` + time.Now().Add(time.Minute).Format(time.RFC3339Nano) + `"}`))
		case "progress":
			w.WriteHeader(http.StatusConflict)
		case "cancelled":
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	client, err := newCenterClient(Config{Center: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	client.token = "test-token"
	client.until = time.Now().Add(time.Hour)
	client.http = srv.Client()
	client.long = srv.Client()

	deadline := time.Now().Add(150 * time.Millisecond)
	a := &Agent{
		P:      Paths{Data: t.TempDir()},
		center: client,
	}

	payload, _ := json.Marshal(contracts.SubscriptionFetchTask{
		Credentials: contracts.FetchSecrets{URL: "https://192.0.2.1:443/slow"},
		UserAgent:   "weir-test",
		MaxBytes:    1024,
	})
	task := contracts.Task{
		ID:             strings.Repeat("a", 48),
		Kind:           contracts.TaskSubscriptionFetch,
		Version:        contracts.TaskSchemaVersion(contracts.TaskSubscriptionFetch),
		TraceID:        strings.Repeat("1", 32),
		IdempotencyKey: "deadline-repro",
		Payload:        payload,
		Attempt:        1,
		LeaseToken:     strings.Repeat("b", 48),
		LeaseUntil:     deadline,
		Deadline:       deadline,
	}

	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	a.executeTask(ctx, task)

	mu.Lock()
	defer mu.Unlock()
	for _, op := range ops {
		if op == "cancelled" {
			t.Fatalf("deadline expiry sent unsolicited /cancelled (ops=%v)", ops)
		}
	}
}

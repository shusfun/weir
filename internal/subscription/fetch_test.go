package subscription

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripStub func(*http.Request) (*http.Response, error)

func (fn roundTripStub) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestPickDialAddrPolicy(t *testing.T) {
	cases := []struct {
		name         string
		host         string
		allowPrivate bool
		wantErr      bool
		wantLoopback bool
	}{
		{name: "reject loopback literal", host: "127.0.0.1", allowPrivate: false, wantErr: true},
		{name: "reject localhost", host: "localhost", allowPrivate: false, wantErr: true},
		{name: "allow loopback when opted in", host: "127.0.0.1", allowPrivate: true, wantLoopback: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr, err := pickDialAddr(context.Background(), tc.host, tc.allowPrivate)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for host %q", tc.host)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantLoopback && !addr.IsLoopback() {
				t.Fatalf("expected loopback address, got %v", addr)
			}
		})
	}
}

func TestHTTPFetcherGuardsAndLimits(t *testing.T) {
	upstreamHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("trojan://pw@example.com:443#ok"))
	})
	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)

	t.Run("rejects private target", func(t *testing.T) {
		if _, err := (HTTPFetcher{}).Fetch(context.Background(), upstream.URL, false); err == nil {
			t.Fatal("expected rejection of private address")
		}
	})

	t.Run("follows redirect when private allowed", func(t *testing.T) {
		redirHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, upstream.URL, http.StatusFound)
		})
		redir := httptest.NewServer(redirHandler)
		t.Cleanup(redir.Close)

		body, err := (HTTPFetcher{}).Fetch(context.Background(), redir.URL, true)
		if err != nil || string(body) != "trojan://pw@example.com:443#ok" {
			t.Fatalf("unexpected redirect result: body=%q err=%v", string(body), err)
		}
	})

	t.Run("enforces body size ceiling", func(t *testing.T) {
		bigHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(bytes.Repeat([]byte("z"), MaxBodyBytes+1))
		})
		big := httptest.NewServer(bigHandler)
		t.Cleanup(big.Close)

		if _, err := (HTTPFetcher{}).Fetch(context.Background(), big.URL, true); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size limit error, got %v", err)
		}
	})

	t.Run("reports non-2xx status", func(t *testing.T) {
		errHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
		errSrv := httptest.NewServer(errHandler)
		t.Cleanup(errSrv.Close)

		if _, err := (HTTPFetcher{}).Fetch(context.Background(), errSrv.URL, true); err == nil || !strings.Contains(err.Error(), "502") {
			t.Fatalf("expected HTTP 502 error, got %v", err)
		}
	})
}

func TestSafeTransportIsolation(t *testing.T) {
	tr := buildSafeTransport(false)
	if tr.Proxy != nil {
		t.Fatal("safe transport must not inherit environment proxy settings")
	}

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("trojan://pw@example.com:443#n"))
	})
	srv := httptest.NewServer(okHandler)
	t.Cleanup(srv.Close)

	called := false
	custom := &http.Client{
		Transport: roundTripStub(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, errors.New("custom transport must be bypassed")
		}),
	}
	if _, err := (HTTPFetcher{Client: custom}).Fetch(context.Background(), srv.URL, true); err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if called {
		t.Fatal("caller-provided transport was executed")
	}
}

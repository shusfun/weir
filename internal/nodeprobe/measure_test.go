package nodeprobe

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type measureTransport func(*http.Request) (*http.Response, error)

func (f measureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEchoRetriesStartupDisconnectOnly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		calls  int
	}{
		{"startup", io.EOF, 200, 2},
		{"rejected", nil, 403, 1},
		{"certificate", errors.New("certificate verification failed"), 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: measureTransport(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 && tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"ip":"203.0.113.1"}`)), Header: make(http.Header)}, nil
			})}
			ip, _, err := readEcho(t.Context(), client, "https://example.test/echo")
			if calls != tc.calls || (tc.name == "startup" && (err != nil || ip != "203.0.113.1")) || (tc.name != "startup" && err == nil) {
				t.Fatalf("calls=%d ip=%q err=%v", calls, ip, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	client := &http.Client{Transport: measureTransport(func(*http.Request) (*http.Response, error) { cancel(); return nil, io.EOF })}
	if _, _, err := readEcho(ctx, client, "https://example.test/echo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled startup: %v", err)
	}
}

func TestReadDownloadKeepsPartialBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("short"))
	}))
	defer srv.Close()
	n, _, err := ReadDownload(t.Context(), srv.Client(), srv.URL)
	if err == nil || !strings.Contains(err.Error(), "下载没有完成") || n != 5 {
		t.Fatalf("partial = %d %v", n, err)
	}
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(Payload("weir-exit-probe"))
	}))
	defer ok.Close()
	n, ms, err := ReadDownload(t.Context(), ok.Client(), ok.URL)
	if err != nil || n != PayloadSize || ms < 0 {
		t.Fatalf("complete = %d %d %v", n, ms, err)
	}
}

func TestProbeBps(t *testing.T) {
	if got := ProbeBps(0, 100); got != nil {
		t.Fatalf("zero bytes = %v", *got)
	}
	if got := ProbeBps(-1, 100); got != nil {
		t.Fatalf("negative bytes = %v", *got)
	}
	if got := ProbeBps(100, 0); got != nil {
		t.Fatalf("zero latency = %v", *got)
	}
	if got := ProbeBps(100, -5); got != nil {
		t.Fatalf("negative latency = %v", *got)
	}
	got := ProbeBps(2000, 500)
	if got == nil || *got != 4000.0 {
		t.Fatalf("ProbeBps(2000, 500) = %v, want 4000.0", got)
	}
}

func TestStagedTimeoutsAndSingleResetRetry(t *testing.T) {
	// 1. SOCKS5 dial 握手阻塞超时 -> Stage=="dial"
	t.Run("dial_stage_timeout", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		done := make(chan struct{})
		defer close(done)
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					<-done
				}(c)
			}
		}()
		proxyURL, _ := url.Parse("socks5://" + ln.Addr().String())
		tr := newStagedTransport(proxyURL, stagedTimeouts{dial: 80 * time.Millisecond, tls: time.Second, transfer: time.Second})
		defer tr.CloseIdleConnections()
		hc := &http.Client{Transport: tr}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:1/echo", nil)
		_, failure, err := doStagedRequest(t.Context(), hc, req, time.Second, 1024, nil, func() string { return "raw-dial-log" })
		if err == nil || failure == nil || failure.Stage != "dial" || failure.RawLog != "raw-dial-log" || failure.Summary == "" {
			t.Fatalf("dial failure = (%+v, %v)", failure, err)
		}
	})

	// 2. TLS 握手阻塞超时 -> Stage=="tls"
	t.Run("tls_stage_timeout", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		done := make(chan struct{})
		defer close(done)
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					var buf [256]byte
					_, _ = conn.Read(buf[:])
					<-done
				}(c)
			}
		}()
		tr := newStagedTransport(nil, stagedTimeouts{dial: time.Second, tls: 80 * time.Millisecond, transfer: time.Second})
		defer tr.CloseIdleConnections()
		hc := &http.Client{Transport: tr}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+ln.Addr().String()+"/echo", nil)
		_, failure, err := doStagedRequest(t.Context(), hc, req, time.Second, 1024, nil, func() string { return "raw-tls-log" })
		if err == nil || failure == nil || failure.Stage != "tls" || failure.RawLog != "raw-tls-log" {
			t.Fatalf("tls failure = (%+v, %v)", failure, err)
		}
	})

	// 3. 响应体传输阻塞超时 -> Stage=="transfer"
	t.Run("transfer_stage_timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		}))
		defer srv.Close()
		tr := newStagedTransport(nil, stagedTimeouts{dial: time.Second, tls: time.Second, transfer: 80 * time.Millisecond})
		defer tr.CloseIdleConnections()
		hc := &http.Client{Transport: tr}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		_, failure, err := doStagedRequest(t.Context(), hc, req, 80*time.Millisecond, 1024, nil, func() string { return "raw-xfer-log" })
		if err == nil || failure == nil || failure.Stage != "transfer" || failure.RawLog != "raw-xfer-log" {
			t.Fatalf("transfer failure = (%+v, %v)", failure, err)
		}
	})

	// 4. EOF/复位只自动重试 1 次（最多 2 次请求）
	t.Run("retry_once_then_fail", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			hj, ok := w.(http.Hijacker)
			if ok {
				c, _, err := hj.Hijack()
				if err == nil {
					_ = c.Close()
				}
			}
		}))
		defer srv.Close()
		tr := newStagedTransport(nil, stagedTimeouts{dial: time.Second, tls: time.Second, transfer: time.Second})
		defer tr.CloseIdleConnections()
		hc := &http.Client{Transport: tr}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		var retries int
		_, failure, err := doStagedRequest(t.Context(), hc, req, time.Second, 1024, func() { retries++ }, nil)
		if err == nil || failure == nil || calls.Load() != 2 || retries != 1 {
			t.Fatalf("calls=%d retries=%d failure=%+v err=%v", calls.Load(), retries, failure, err)
		}
	})
}

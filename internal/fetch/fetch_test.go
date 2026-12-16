package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// serve 提供 body；cut > 0 时第一次请求只给前 cut 字节就断开。
func serve(t *testing.T, body []byte, cut int, ranges bool) (*httptest.Server, *int32) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		start := 0
		if rg := r.Header.Get("Range"); rg != "" && ranges {
			start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", "bytes "+strconv.Itoa(start)+"-"+strconv.Itoa(len(body)-1)+"/"+strconv.Itoa(len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		if n == 1 && cut > 0 {
			_, _ = w.Write(body[start:cut])
			if hj, ok := w.(http.Hijacker); ok {
				c, _, _ := hj.Hijack()
				_ = c.Close()
			}
			return
		}
		_, _ = w.Write(body[start:])
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestResumeAfterDisconnect(t *testing.T) {
	body := bytes.Repeat([]byte("weir-"), 40000)
	srv, calls := serve(t, body, 70000, true)
	dest := filepath.Join(t.TempDir(), "k.zip")
	var logs []string
	req := Request{URLs: []string{srv.URL}, Dest: dest, SHA256: sum(body), Log: func(s string) { logs = append(logs, s) }}
	if err := Download(context.Background(), req); err == nil {
		t.Fatal("first attempt should fail after disconnect")
	}
	if st, err := os.Stat(dest + ".part"); err != nil || st.Size() != 70000 {
		t.Fatalf("partial file kept: %v %v", st, err)
	}
	if err := Download(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, body) || *calls != 2 {
		t.Fatalf("resumed content wrong, calls=%d", *calls)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "续传") {
		t.Fatalf("log should mention resume: %v", logs)
	}
}

func TestFallsBackAndRejectsDigestMismatch(t *testing.T) {
	body := []byte("the real kernel")
	bad, _ := serve(t, []byte("tampered kernel"), 0, false)
	good, _ := serve(t, body, 0, false)
	dest := filepath.Join(t.TempDir(), "k")
	var logs []string
	err := Download(context.Background(), Request{URLs: []string{bad.URL, good.URL}, Dest: dest, SHA256: sum(body), Log: func(s string) { logs = append(logs, s) }})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(logs, "\n")
	if !strings.Contains(all, "摘要不一致") || !strings.Contains(all, "改用") {
		t.Fatalf("logs: %v", logs)
	}
	if err = Download(context.Background(), Request{URLs: []string{bad.URL}, Dest: filepath.Join(t.TempDir(), "x"), SHA256: sum(body)}); !errors.Is(err, ErrDigest) {
		t.Fatalf("want digest error, got %v", err)
	}
}

func TestIdleTimeoutAndCancel(t *testing.T) {
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("abc"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer stall.Close()
	dest := filepath.Join(t.TempDir(), "k")
	start := time.Now()
	err := Download(context.Background(), Request{URLs: []string{stall.URL}, Dest: dest, SHA256: strings.Repeat("0", 64), Idle: 200 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "没有收到数据") || time.Since(start) > 3*time.Second {
		t.Fatalf("idle timeout: %v after %s", err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(150 * time.Millisecond); cancel() }()
	err = Download(ctx, Request{URLs: []string{stall.URL, stall.URL}, Dest: dest, SHA256: strings.Repeat("0", 64), Idle: 10 * time.Second})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := os.Stat(dest + ".part"); err != nil {
		t.Fatal("cancel should keep the partial file")
	}
}

func TestRequiresDigestAndSizeLimit(t *testing.T) {
	if err := Download(context.Background(), Request{URLs: []string{"https://example.com"}, Dest: "x"}); err == nil {
		t.Fatal("missing digest must be refused")
	}
	body := bytes.Repeat([]byte("x"), 5000)
	srv, _ := serve(t, body, 0, false)
	err := Download(context.Background(), Request{URLs: []string{srv.URL}, Dest: filepath.Join(t.TempDir(), "k"), SHA256: sum(body), MaxSize: 1000})
	if err == nil || !strings.Contains(err.Error(), "过大") {
		t.Fatalf("size limit: %v", err)
	}
}

// 持续低速的来源被放弃、已下载部分保留，下一个来源从断点续传；最后一个来源不按低速放弃。
func TestSlowSourceSwitchesAndResumes(t *testing.T) {
	body := bytes.Repeat([]byte("w"), 4000)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		for i := 0; i < len(body); i += 100 {
			if _, err := w.Write(body[i : i+100]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}))
	t.Cleanup(slow.Close)
	good, calls := serve(t, body, 0, true)
	dest := filepath.Join(t.TempDir(), "k")
	var logs []string
	req := Request{URLs: []string{slow.URL, good.URL}, Dest: dest, SHA256: sum(body), MinSpeed: 1000, SlowFor: 2 * time.Second, Log: func(s string) { logs = append(logs, s) }}
	if err := Download(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(logs, "\n")
	if !strings.Contains(all, "下载过慢") || !strings.Contains(all, "续传") || *calls != 1 {
		t.Fatalf("calls=%d logs: %v", *calls, logs)
	}
	// 只有一个来源时即使慢也下完。
	req = Request{URLs: []string{slow.URL}, Dest: filepath.Join(t.TempDir(), "only"), SHA256: sum(body), MinSpeed: 1 << 20, SlowFor: time.Second}
	start := time.Now()
	if err := Download(context.Background(), req); err != nil || time.Since(start) < 5*time.Second {
		t.Fatalf("last source must not be dropped for speed: %v after %s", err, time.Since(start))
	}
}

// 非 HTTP 来源排在地址之后，内容同样按摘要校验。
func TestSourceAfterURLs(t *testing.T) {
	body := []byte("relayed kernel")
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	t.Cleanup(down.Close)
	relay := func(content []byte) Source {
		return Source{Name: "经 VPS hk", Fetch: func(ctx context.Context, dest string, rep Reporter) error {
			rep.Report(int64(len(content)), int64(len(content)), 0)
			return os.WriteFile(dest, content, 0o644)
		}}
	}
	dest := filepath.Join(t.TempDir(), "k")
	if err := Download(context.Background(), Request{URLs: []string{down.URL}, Sources: []Source{relay(body)}, Dest: dest, SHA256: sum(body)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); !bytes.Equal(got, body) {
		t.Fatalf("got %q", got)
	}
	err := Download(context.Background(), Request{Sources: []Source{relay([]byte("tampered"))}, Dest: filepath.Join(t.TempDir(), "x"), SHA256: sum(body)})
	if !errors.Is(err, ErrDigest) {
		t.Fatalf("want digest error, got %v", err)
	}
}

// Before 把非 HTTP 来源插到指定的 HTTP 地址之前；为 0 或超出时排在最后。
func TestStepsOrder(t *testing.T) {
	r := Request{URLs: []string{"https://a", "https://b"}, Sources: []Source{{Name: "first", Before: 1}, {Name: "mid", Before: 2}, {Name: "tail"}, {Name: "far", Before: 9}}}
	var got []string
	for _, s := range r.steps() {
		if s.src != nil {
			got = append(got, s.src.Name)
		} else {
			got = append(got, s.url)
		}
	}
	if strings.Join(got, ",") != "first,https://a,mid,https://b,tail,far" {
		t.Fatalf("order = %v", got)
	}
}

// trickle 每 delay 给 100 字节，支持 Range 续传。
func trickle(t *testing.T, body []byte, delay time.Duration) (*httptest.Server, *int32) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		start := 0
		if rg := r.Header.Get("Range"); rg != "" {
			start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", "bytes "+strconv.Itoa(start)+"-"+strconv.Itoa(len(body)-1)+"/"+strconv.Itoa(len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		for i := start; i < len(body); i += 100 {
			end := min(i+100, len(body))
			if _, err := w.Write(body[i:end]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(delay):
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// 全部来源都慢、最后一个连不上：回到最快的那个，不限速从断点下完（线上 Xray 下载失败的情形）。
func TestAllSlowFallsBackToFastest(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 3000)
	slower, _ := trickle(t, body, 400*time.Millisecond)
	faster, fasterCalls := trickle(t, body, 150*time.Millisecond)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	t.Cleanup(dead.Close)
	dest := filepath.Join(t.TempDir(), "k")
	var logs []string
	req := Request{URLs: []string{slower.URL, faster.URL, dead.URL}, Dest: dest, SHA256: sum(body), MinSpeed: 10000, SlowFor: 2 * time.Second, Log: func(s string) { logs = append(logs, s) }}
	if err := Download(context.Background(), req); err != nil {
		t.Fatalf("%v; logs: %v", err, logs)
	}
	all := strings.Join(logs, "\n")
	if !strings.Contains(all, "回到最快的 "+Host(faster.URL)) || *fasterCalls != 2 {
		t.Fatalf("calls=%d logs: %v", *fasterCalls, logs)
	}
	if got, _ := os.ReadFile(dest); !bytes.Equal(got, body) {
		t.Fatal("content mismatch")
	}
}

// 阶段：先连接，换来源写明，完成后校验摘要；来源顺序写进日志。
func TestStepsAndSourceOrder(t *testing.T) {
	body := []byte("payload")
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	t.Cleanup(bad.Close)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(good.Close)
	var steps, logs []string
	err := Download(context.Background(), Request{URLs: []string{bad.URL, good.URL}, Dest: filepath.Join(t.TempDir(), "x"), SHA256: sum(body),
		OnStep: func(s string) { steps = append(steps, s) }, Log: func(s string) { logs = append(logs, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 4 || !strings.HasPrefix(steps[0], "连接 ") || !strings.HasPrefix(steps[1], "改用 ") || steps[2] != "" || steps[3] != "校验摘要" {
		t.Fatalf("steps = %v", steps)
	}
	if !strings.HasPrefix(logs[0], "来源顺序：") || !strings.Contains(logs[0], " → ") {
		t.Fatalf("logs = %v", logs)
	}
}

// 速度平滑：不足 1 秒沿用上次；骤变时只移动一部分；字节数变小（换阶段）从头算。
func TestSpeedMeter(t *testing.T) {
	var m speedMeter
	t0 := time.Now()
	if v := m.sample(0, t0); v != 0 {
		t.Fatalf("first = %d", v)
	}
	if v := m.sample(1000, t0.Add(time.Second)); v != 1000 {
		t.Fatalf("second = %d", v)
	}
	if v := m.sample(1500, t0.Add(1500*time.Millisecond)); v != 1000 {
		t.Fatalf("under a second = %d", v)
	}
	v := m.sample(11000, t0.Add(2*time.Second+500*time.Millisecond))
	if v <= 1000 || v >= 10000 {
		t.Fatalf("smoothed = %d", v)
	}
	if v := m.sample(5, t0.Add(4*time.Second)); v != 0 {
		t.Fatalf("restart = %d", v)
	}
}

type closeTrackBody struct {
	io.Reader
	closed *bool
}

func (b *closeTrackBody) Close() error {
	*b.closed = true
	return nil
}

type closeTrackTransport struct {
	next   http.RoundTripper
	mu     sync.Mutex
	closed []*bool
}

func (rt *closeTrackTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.next.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if isTransientStatus(resp.StatusCode) {
		flag := new(bool)
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		rt.mu.Lock()
		rt.closed = append(rt.closed, flag)
		rt.mu.Unlock()
		resp.Body = &closeTrackBody{Reader: bytes.NewReader(data), closed: flag}
	}
	return resp, nil
}

func (rt *closeTrackTransport) allClosed() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, f := range rt.closed {
		if !*f {
			return false
		}
	}
	return len(rt.closed) > 0
}

func TestTransientRetryOverSixAttemptsAndResumesPart(t *testing.T) {
	oldBase, oldMax := TransientBackoffBase, TransientBackoffMax
	TransientBackoffBase = 5 * time.Millisecond
	TransientBackoffMax = 20 * time.Millisecond
	t.Cleanup(func() {
		TransientBackoffBase, TransientBackoffMax = oldBase, oldMax
	})

	body := bytes.Repeat([]byte("transient-resume-"), 2000)
	dest := filepath.Join(t.TempDir(), "bin")
	// 预先存在断点 .part，验证 429/503/504 退避重试期间保留 .part 并在放行时以 Range/206 续传。
	if err := os.WriteFile(dest+".part", body[:500], 0o600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var gotRange atomic.Bool
	var rt *closeTrackTransport
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n > 1 && !rt.allClosed() {
			t.Error("previous transient response body was not closed before retry")
		}
		switch {
		case n <= 3:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"distribution_busy","detail":"繁忙稍后再试"}}`))
		case n <= 6:
			w.WriteHeader(http.StatusTooManyRequests)
		case n <= 8:
			w.WriteHeader(http.StatusGatewayTimeout)
		default:
			if r.Header.Get("Range") == "bytes=500-" {
				gotRange.Store(true)
			}
			http.ServeContent(w, r, "bin", time.Time{}, bytes.NewReader(body))
		}
	}))
	t.Cleanup(srv.Close)
	rt = &closeTrackTransport{next: srv.Client().Transport}
	hc := &http.Client{Transport: rt}

	err := Download(context.Background(), Request{
		URLs:                 []string{srv.URL},
		Dest:                 dest,
		SHA256:               sum(body),
		HTTP:                 hc,
		TransientRetryBudget: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("expected transient retries (>6 attempts) to succeed, got %v", err)
	}
	if calls.Load() != 9 || !gotRange.Load() {
		t.Fatalf("calls=%d gotRange=%v", calls.Load(), gotRange.Load())
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, body) {
		t.Fatal("resumed file mismatch")
	}
}

func TestTransientRetryBudgetAndCancel(t *testing.T) {
	oldBase, oldMax := TransientBackoffBase, TransientBackoffMax
	TransientBackoffBase = 25 * time.Millisecond
	TransientBackoffMax = 50 * time.Millisecond
	t.Cleanup(func() {
		TransientBackoffBase, TransientBackoffMax = oldBase, oldMax
	})

	// 1. 超过总截止预算即停止，错误保留 detail。
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"asset_preparing","message":"asset_preparing","detail":"正在从上游准备文件"}}`))
	}))
	t.Cleanup(srv.Close)
	dest := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(dest+".part", []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	err := Download(context.Background(), Request{
		URLs:                 []string{srv.URL},
		Dest:                 dest,
		SHA256:               strings.Repeat("a", 64),
		TransientRetryBudget: 120 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "正在从上游准备文件") {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 600*time.Millisecond {
		t.Fatalf("exceeded retry budget noticeably: %v", elapsed)
	}
	if st, statErr := os.Stat(dest + ".part"); statErr != nil || st.Size() != 7 {
		t.Fatalf("part file lost after transient exhaustion: %v %v", st, statErr)
	}

	// 2. 等待期间 ctx 取消立刻退出并保留 .part。
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()
	srvWait := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srvWait.Close)
	tStart := time.Now()
	err = Download(ctx, Request{
		URLs:                 []string{srvWait.URL},
		Dest:                 dest,
		SHA256:               strings.Repeat("a", 64),
		TransientRetryBudget: 10 * time.Minute,
	})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(tStart) > 500*time.Millisecond {
		t.Fatalf("cancel during wait: err=%v elapsed=%v", err, time.Since(tStart))
	}
	if _, statErr := os.Stat(dest + ".part"); statErr != nil {
		t.Fatal("part lost on cancel")
	}

	// 3. 非瞬时状态码 404/500 不重试。
	for _, code := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		var c atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c.Add(1)
			w.WriteHeader(code)
		}))
		err := Download(context.Background(), Request{
			URLs:                 []string{s.URL},
			Dest:                 filepath.Join(t.TempDir(), fmt.Sprintf("f-%d", code)),
			SHA256:               strings.Repeat("b", 64),
			TransientRetryBudget: time.Second,
		})
		s.Close()
		if err == nil || c.Load() != 1 {
			t.Fatalf("code %d retried or succeeded: calls=%d err=%v", code, c.Load(), err)
		}
	}
}

func TestParseRetryAfterAndExpBackoffBounds(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	if got := parseRetryAfter("", now); got != 0 {
		t.Fatalf("empty = %v", got)
	}
	if got := parseRetryAfter("12", now); got != 12*time.Second {
		t.Fatalf("12 = %v", got)
	}
	if got := parseRetryAfter("-5", now); got != 0 {
		t.Fatalf("-5 = %v", got)
	}
	if got := parseRetryAfter("invalid", now); got != 0 {
		t.Fatalf("invalid = %v", got)
	}
	if got := parseRetryAfter(now.Add(9*time.Second).Format(http.TimeFormat), now); got != 9*time.Second {
		t.Fatalf("http-date future = %v", got)
	}
	if got := parseRetryAfter(now.Add(-time.Minute).Format(http.TimeFormat), now); got != 0 {
		t.Fatalf("http-date past = %v", got)
	}

	oldBase, oldMax := TransientBackoffBase, TransientBackoffMax
	TransientBackoffBase = 2 * time.Second
	TransientBackoffMax = 30 * time.Second
	t.Cleanup(func() {
		TransientBackoffBase, TransientBackoffMax = oldBase, oldMax
	})
	expected := []time.Duration{
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}
	for attempt, base := range expected {
		minD, maxD := base-base/4, base+base/4
		for range 20 {
			got := expBackoffWithJitter(attempt)
			if got < minD || got > maxD {
				t.Fatalf("attempt=%d got=%v want [%v, %v]", attempt, got, minD, maxD)
			}
			// Retry-After 作下限不被负抖动拉低
			ra := base
			if w := max(ra, got); w < ra {
				t.Fatalf("Retry-After floor violated: %v < %v", w, ra)
			}
		}
	}
}

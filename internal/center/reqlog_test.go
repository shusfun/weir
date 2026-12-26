package center

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncLogBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func captureLog(t *testing.T) *syncLogBuffer {
	t.Helper()
	buf := &syncLogBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func TestRequestLogKeepsCauseAndDropsSecrets(t *testing.T) {
	buf := captureLog(t)
	ginModeOnce.Do(func() { gin.SetMode(gin.ReleaseMode) })
	r := gin.New()
	r.Use(requestLog)
	r.GET("/sub/:token", func(c *gin.Context) {
		failInternal(c, 500, "save_failed", errors.New(`fetch https://u:p@up.example/api/v1/client/subscribe?token=SRC-SECRET: unexpected EOF`))
	})
	r.GET("/conflict", func(c *gin.Context) { failDetail(c, 409, "name_taken", "DETAIL-SECRET", nil) })
	r.GET("/me", func(c *gin.Context) { failure(c, 401, "unauthorized") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/sub/LINK-SECRET?flag=clash", nil))
	id := w.Header().Get("X-Request-Id")
	if w.Code != 500 || len(id) != 12 || strings.Contains(w.Body.String(), "EOF") {
		t.Fatalf("status %d, id %q, body %s", w.Code, id, w.Body)
	}
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/conflict", nil))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/me", nil))

	out := buf.String()
	for _, want := range []string{"level=ERROR", "id=" + id, "route=/sub/:token", "code=save_failed", "https://up.example/… unexpected EOF", "level=WARN", "code=name_taken"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{"LINK-SECRET", "SRC-SECRET", "u:p@", "clash", "DETAIL-SECRET", "unauthorized"} {
		if strings.Contains(out, secret) {
			t.Errorf("log leaks %q:\n%s", secret, out)
		}
	}
}

func TestTaskLogReportsChangesOnly(t *testing.T) {
	buf := captureLog(t)
	report := taskLog{}
	report.note("renew-certs", errors.New("acme: rate limited"))
	report.note("renew-certs", errors.New("acme: rate limited"))
	report.note("renew-certs", errors.New("acme: timeout"))
	report.note("renew-certs", nil)
	report.note("renew-certs", nil)
	out := buf.String()
	if strings.Count(out, "task failed") != 2 || strings.Count(out, "task recovered") != 1 {
		t.Fatalf("want 2 failures and 1 recovery:\n%s", out)
	}
}

func TestRouterSetsRequestID(t *testing.T) {
	_, admin := newInstalledServer(t)
	if w := admin.do("GET", "/api/v1/me", nil, nil); w.Header().Get("X-Request-Id") == "" {
		t.Fatalf("no X-Request-Id: %v", w.Header())
	}
}

func TestRequestLogPropagatesTraceparentAndRecordsSuccess(t *testing.T) {
	buf := captureLog(t)
	ginModeOnce.Do(func() { gin.SetMode(gin.ReleaseMode) })
	r := gin.New()
	r.Use(requestLog)
	r.PUT("/api/v1/proxy/custom", func(c *gin.Context) {
		if c.GetString("trace_id") != "0123456789abcdef0123456789abcdef" || c.GetString("request_id") == "" {
			t.Errorf("trace context = %q %q", c.GetString("trace_id"), c.GetString("request_id"))
		}
		if got := traceOf(c.Request.Context()); got != c.GetString("trace_id") {
			t.Errorf("operation trace = %q", got)
		}
		c.Status(200)
	})
	parent := "00-0123456789abcdef0123456789abcdef-1111111111111111-01"
	req := httptest.NewRequest("PUT", "/api/v1/proxy/custom", nil)
	req.Header.Set("traceparent", parent)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 200 || w.Header().Get("X-Trace-Id") != "0123456789abcdef0123456789abcdef" || w.Header().Get("traceparent") == parent || !strings.HasPrefix(w.Header().Get("traceparent"), "00-0123456789abcdef0123456789abcdef-") {
		t.Fatalf("response trace: status=%d headers=%v", w.Code, w.Header())
	}
	if !strings.Contains(buf.String(), "level=INFO") || !strings.Contains(buf.String(), "trace=0123456789abcdef0123456789abcdef") || !strings.Contains(buf.String(), "route=/api/v1/proxy/custom") {
		t.Fatalf("success trace log = %s", buf.String())
	}
}

func TestAccountPasswordRoutesRecordSuccessfulRequests(t *testing.T) {
	for _, route := range []string{
		"/api/v1/setup/install",
		"/api/v1/auth/reset",
		"/api/v1/auth/register",
		"/api/v1/auth/verify",
		"/api/v1/security/password",
		"/api/v1/admin/users",
	} {
		if !customTraceRoute(route) {
			t.Errorf("account password route %q is not traced on success", route)
		}
	}
}

func TestWorkerTimelineRecordsSuccessfulRequest(t *testing.T) {
	buf := captureLog(t)
	r := gin.New()
	r.Use(requestLog)
	r.POST("/api/v1/admin/workers/tasks/:id/timeline", func(c *gin.Context) { c.Status(200) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/admin/workers/tasks/example/timeline", nil))
	if !strings.Contains(buf.String(), "trace="+w.Header().Get("X-Trace-Id")) || !strings.Contains(buf.String(), "route=/api/v1/admin/workers/tasks/:id/timeline") || !strings.Contains(buf.String(), "status=200") {
		t.Fatalf("successful timeline request missing from logs: %s", buf.String())
	}
}

func TestContentObservationEntryRecordsHTTPTrace(t *testing.T) {
	buf := captureLog(t)
	r := gin.New()
	r.Use(requestLog)
	for _, route := range []string{"/api/v1/admin/public-pages", "/api/v1/pages/:slug/guestbook", "/api/v1/admin/defense/laya/test"} {
		r.POST(route, func(c *gin.Context) { c.Status(201) })
	}
	for _, path := range []string{"/api/v1/admin/public-pages", "/api/v1/pages/untrusted-title/guestbook", "/api/v1/admin/defense/laya/test"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if !strings.Contains(buf.String(), "trace="+w.Header().Get("X-Trace-Id")) {
			t.Fatal("observation entry is missing its HTTP trace", path)
		}
	}
	if strings.Contains(buf.String(), "untrusted-title") {
		t.Fatal("public content slug leaked into access log")
	}
}

func TestAuditReturnsOnlyValidatedTraceProjection(t *testing.T) {
	s, admin := newInstalledServer(t)
	root := "0123456789abcdef0123456789abcdef"
	for _, trace := range []string{root, "malformed"} {
		row := s.Store.Ent.Audit.Create().SetAction("fixture.trace").SetResult("ok").SetDetail(map[string]any{"trace_id": trace, "secret": "NEVERPROJECT"}).SaveX(t.Context())
		v := mustJSON(t, admin, "GET", "/api/v1/admin/audit?id="+itoa(row.ID), nil, 200)
		item := v["items"].([]any)[0].(map[string]any)
		want := ""
		if trace == root {
			want = root
		}
		if item["trace_id"] != want || strings.Contains(jsonText(v), "NEVERPROJECT") {
			t.Fatal("unsafe audit projection", v)
		}
	}
}

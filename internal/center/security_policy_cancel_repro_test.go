package center

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
)

func TestSecurityPolicyClientCanceledDoesNotReturn503(t *testing.T) {
	t.Run("direct_security_policy_canceled_ctx", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		logs := captureLog(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		r := gin.New()
		r.Use(requestLog)
		var gotOK bool
		var gotAborted bool
		r.GET("/api/v1/admin/ai/drafts", func(c *gin.Context) {
			_, gotOK = s.securityPolicy(c)
			gotAborted = c.IsAborted()
		})

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ai/drafts", nil).WithContext(ctx)
		r.ServeHTTP(rec, req)

		if gotOK {
			t.Fatal("expected securityPolicy to return ok=false on canceled request context")
		}
		if !gotAborted {
			t.Fatal("expected securityPolicy to abort request on canceled context")
		}
		if rec.Code == http.StatusServiceUnavailable {
			t.Fatalf("canceled request returned 503: body=%s", rec.Body.String())
		}
		out := logs.String()
		if strings.Contains(out, "security_policy_unavailable") || strings.Contains(out, "level=ERROR") {
			t.Fatalf("canceled request logged unexpected error:\n%s", out)
		}
	})

	t.Run("drafts_route_canceled_during_security_policy_lookup", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		logs := captureLog(t)

		ctx, cancel := context.WithCancel(t.Context())
		var intercepted bool
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(qCtx context.Context, query ent.Query) (ent.Value, error) {
				intercepted = true
				cancel()
				return nil, context.Canceled
			})
		}))

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "https://example.com/api/v1/admin/ai/drafts", nil).WithContext(ctx)
		req.AddCookie(admin.cookie)
		admin.router.ServeHTTP(rec, req)

		if !intercepted {
			t.Fatal("expected Setting.Intercept to be hit on GET /api/v1/admin/ai/drafts")
		}
		if rec.Code == http.StatusServiceUnavailable {
			t.Fatalf("GET /api/v1/admin/ai/drafts with canceled ctx returned 503: body=%s", rec.Body.String())
		}
		out := logs.String()
		if strings.Contains(out, "security_policy_unavailable") || strings.Contains(out, "level=ERROR") {
			t.Fatalf("GET /api/v1/admin/ai/drafts with canceled ctx logged error:\n%s", out)
		}
	})

	t.Run("deadline_exceeded_still_returns_503", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		logs := captureLog(t)

		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(qCtx context.Context, query ent.Query) (ent.Value, error) {
				return nil, context.DeadlineExceeded
			})
		}))

		r := gin.New()
		r.Use(requestLog)
		r.GET("/api/v1/admin/ai/drafts", func(c *gin.Context) {
			if _, ok := s.securityPolicy(c); ok {
				c.JSON(200, gin.H{"ok": true})
			}
		})

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ai/drafts", nil).WithContext(t.Context())
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "security_policy_unavailable") {
			t.Fatalf("DeadlineExceeded must still return 503 security_policy_unavailable, got %d %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(logs.String(), "security_policy_unavailable") {
			t.Fatalf("DeadlineExceeded must still log security_policy_unavailable:\n%s", logs.String())
		}
	})

	t.Run("store_error_still_returns_503", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		logs := captureLog(t)

		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(qCtx context.Context, query ent.Query) (ent.Value, error) {
				return nil, errors.New("db offline")
			})
		}))

		r := gin.New()
		r.Use(requestLog)
		r.GET("/api/v1/admin/ai/drafts", func(c *gin.Context) {
			if _, ok := s.securityPolicy(c); ok {
				c.JSON(200, gin.H{"ok": true})
			}
		})

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ai/drafts", nil).WithContext(t.Context())
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "security_policy_unavailable") {
			t.Fatalf("store error must still return 503 security_policy_unavailable, got %d %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(logs.String(), "security_policy_unavailable") {
			t.Fatalf("store error must still log security_policy_unavailable:\n%s", logs.String())
		}
	})

	t.Run("internal_canceled_with_live_request_ctx_still_returns_503", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		logs := captureLog(t)

		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(qCtx context.Context, query ent.Query) (ent.Value, error) {
				return nil, context.Canceled
			})
		}))

		r := gin.New()
		r.Use(requestLog)
		r.GET("/api/v1/admin/ai/drafts", func(c *gin.Context) {
			if _, ok := s.securityPolicy(c); ok {
				c.JSON(200, gin.H{"ok": true})
			}
		})

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ai/drafts", nil).WithContext(t.Context())
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "security_policy_unavailable") {
			t.Fatalf("internal context.Canceled with live request ctx must return 503 security_policy_unavailable, got %d %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(logs.String(), "security_policy_unavailable") {
			t.Fatalf("internal context.Canceled with live request ctx must log security_policy_unavailable:\n%s", logs.String())
		}
	})
}

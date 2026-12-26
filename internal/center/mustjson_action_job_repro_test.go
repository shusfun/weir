package center

import (
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMustJSONWaitsForActionJobNon200Status(t *testing.T) {
	s, admin := newInstalledServer(t, func(s *Server) {
		s.hooks.actionInline = 5 * time.Millisecond
	})

	r := s.Router()
	r.POST("/api/v1/test/slow-422", func(c *gin.Context) {
		c.Set("user_id", 1)
		c.Set("role", "admin")
		s.asJob("slow-422", "cancelled", func(inner *gin.Context) {
			time.Sleep(40 * time.Millisecond)
			failure(inner, 422, "test_rejected")
		})(c)
	})
	r.POST("/api/v1/test/slow-204", func(c *gin.Context) {
		c.Set("user_id", 1)
		c.Set("role", "admin")
		s.asJob("slow-204", "cancelled", func(inner *gin.Context) {
			time.Sleep(40 * time.Millisecond)
			inner.Status(204)
		})(c)
	})
	admin.router = r

	got422 := mustJSON(t, admin, "POST", "/api/v1/test/slow-422", map[string]any{}, 422)
	errObj, _ := got422["error"].(map[string]any)
	if errObj["code"] != "test_rejected" {
		t.Fatalf("unexpected 422 body: %v", got422)
	}
	if got204 := mustJSON(t, admin, "POST", "/api/v1/test/slow-204", map[string]any{}, 204); got204 != nil {
		t.Fatalf("expected nil body for 204, got %v", got204)
	}
}

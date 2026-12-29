package center

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDetachedPreservesIdentityParamsHeadersAndBody(t *testing.T) {
	parallelTest(t)
	eng := gin.New()
	if err := eng.SetTrustedProxies([]string{"127.0.0.1", "::1"}); err != nil {
		t.Fatal(err)
	}

	var gotInner *gin.Context
	var gotRec *detachedRecorder
	var gotBody []byte
	eng.POST("/api/v1/items/:id", func(c *gin.Context) {
		c.Set("user_id", 42)
		c.Set("request_id", "req-123")
		body := []byte(`{"hello":"world"}`)
		gotInner, gotRec = detached(c, body)
		var err error
		gotBody, err = io.ReadAll(gotInner.Request.Body)
		if err != nil {
			t.Fatalf("read detached body: %v", err)
		}
		// Mutating original context after detached() must not affect inner.
		c.Set("user_id", 999)
		c.Params[0].Value = "mutated"
		c.Status(http.StatusAccepted)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/items/abc?x=1", nil)
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("X-Forwarded-For", "203.0.113.55")
	req.Header.Set("X-Custom", "v1")
	w := httptest.NewRecorder()
	eng.ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("outer code = %d, want 202", w.Code)
	}
	if gotInner.GetInt("user_id") != 42 || gotInner.GetString("request_id") != "req-123" {
		t.Fatalf("keys not preserved: user_id=%d request_id=%q", gotInner.GetInt("user_id"), gotInner.GetString("request_id"))
	}
	if gotInner.Param("id") != "abc" {
		t.Fatalf("param id = %q, want abc", gotInner.Param("id"))
	}
	if gotInner.FullPath() != "/api/v1/items/:id" {
		t.Fatalf("full path = %q", gotInner.FullPath())
	}
	if gotInner.GetHeader("X-Custom") != "v1" || gotInner.Request.RemoteAddr != "127.0.0.1:4321" {
		t.Fatalf("headers/remote not preserved: X-Custom=%q RemoteAddr=%q", gotInner.GetHeader("X-Custom"), gotInner.Request.RemoteAddr)
	}
	if gotInner.ClientIP() != "203.0.113.55" {
		t.Fatalf("ClientIP = %q, want 203.0.113.55", gotInner.ClientIP())
	}
	if string(gotBody) != `{"hello":"world"}` {
		t.Fatalf("body = %q", gotBody)
	}
	gotInner.Status(http.StatusNoContent)
	gotInner.Writer.WriteHeaderNow()
	if gotRec.Code != http.StatusNoContent {
		t.Fatalf("detached recorder code = %d, want 204", gotRec.Code)
	}
	if gotInner.Writer.Status() != http.StatusNoContent || !gotInner.Writer.Written() || gotInner.Writer.Size() != 0 {
		t.Fatalf("detached writer state: status=%d written=%v size=%d", gotInner.Writer.Status(), gotInner.Writer.Written(), gotInner.Writer.Size())
	}

	// Verify writing a JSON body on a fresh detached recorder (204 forbids response bodies).
	jsonRec := newDetachedRecorder()
	gotInner.Writer = newDetachedResponseWriter(jsonRec)
	gotInner.JSON(http.StatusCreated, gin.H{"ok": true})
	if gotInner.Writer.Status() != http.StatusCreated || gotInner.Writer.Size() <= 0 || jsonRec.Code != http.StatusCreated {
		t.Fatalf("detached writer JSON state: status=%d recCode=%d size=%d body=%q", gotInner.Writer.Status(), jsonRec.Code, gotInner.Writer.Size(), jsonRec.Body.String())
	}
}

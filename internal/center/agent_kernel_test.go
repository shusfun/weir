package center

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
)

func TestAgentKernelServesTheVerifiedOpenFile(t *testing.T) {
	s, _, fake := setupGate(t)
	body := []byte("kernel release body")
	want := sha256.Sum256(body)
	wantDigest := hex.EncodeToString(want[:])
	if _, err := s.kernelCache().Put("xray", "26.3.27", "amd64", body); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/kernels/:kernel/:version", func(c *gin.Context) {
		c.Set("gate", &ent.Gate{ID: int(fake.id), Arch: "amd64"})
		s.agentKernel(c)
	})
	request := httptest.NewRequest(http.MethodGet, "/kernels/xray/26.3.27", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("X-Kernel-SHA256") != wantDigest || response.Body.String() != string(body) {
		t.Fatalf("kernel response = status %d digest %q body %q", response.Code, response.Header().Get("X-Kernel-SHA256"), response.Body.String())
	}

	path, _, err := s.kernelCache().Get("xray", "26.3.27", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("tampered"), 0755); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/kernels/xray/26.3.27", nil))
	if response.Code != http.StatusNotFound || response.Header().Get("X-Kernel-SHA256") != "" || !strings.Contains(response.Body.String(), "kernel_not_found") {
		t.Fatalf("tampered kernel response = %d digest=%q body=%q", response.Code, response.Header().Get("X-Kernel-SHA256"), response.Body.String())
	}
}

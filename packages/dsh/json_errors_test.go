package dsh

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDSHJSONErrors(t *testing.T) {
	t.Run("install.List warns on corrupt metadata json", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)

		dir := t.TempDir()
		verDir := filepath.Join(dir, "versions", "1.0.0")
		if err := os.MkdirAll(verDir, 0o755); err != nil {
			t.Fatal(err)
		}
		metaPath := filepath.Join(verDir, "."+namespace("")+".json")
		if err := os.WriteFile(metaPath, []byte("{bad-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		in := Installer{Dir: dir}
		if got := in.List(); len(got) != 0 {
			t.Fatalf("expected empty list on corrupt metadata, got %+v", got)
		}
		if !strings.Contains(buf.String(), "level=WARN") {
			t.Fatalf("expected WARN log for corrupt metadata, got: %s", buf.String())
		}
	})

	t.Run("install.officialIntegrity wraps bad json error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "{bad-json")
		}))
		defer srv.Close()
		in := Installer{Registries: []string{srv.URL}}
		_, err := in.officialIntegrity(context.Background(), "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "官方源返回的版本信息无效：") {
			t.Fatalf("expected wrapped json error, got: %v", err)
		}
	})

	t.Run("MCPHandler warns and returns 400 on bad json", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)

		h := MCPHandler(MCPConfig{
			Authenticate: func(*http.Request) (string, bool) { return "test", true },
			Registry:     func(context.Context, string) (*Registry, error) { return &Registry{}, nil },
		})
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{bad-json"))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
		if !strings.Contains(buf.String(), "level=WARN") {
			t.Fatalf("expected WARN log for bad MCP request json, got: %s", buf.String())
		}
	})

	t.Run("parseEvents warns on bad ndjson line", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)

		parseEvents(strings.NewReader("{bad-json\n"))
		if !strings.Contains(buf.String(), "level=WARN") {
			t.Fatalf("expected WARN log for bad event line, got: %s", buf.String())
		}
	})
}

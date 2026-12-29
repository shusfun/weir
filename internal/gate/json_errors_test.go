package gate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestPanelClientRejectsCorruptJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{corrupt-json"))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	client := newPanelClient(PanelConfig{Port: port, HTTPS: false, APIKey: "test-key"})
	var out map[string]any
	err = client.do(context.Background(), http.MethodGet, "/api/v2/settings/search", nil, &out)
	if err == nil {
		t.Fatal("expected error on corrupt JSON response from 1Panel")
	}
	if !strings.Contains(err.Error(), "无法识别的内容") {
		t.Fatalf("unexpected error: %v", err)
	}
}

package center

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/publiclayers"
)

func TestPublicLayersFailureLogIncludesCodeAndRedactsURL(t *testing.T) {
	var buf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	s, admin := newInstalledServer(t)
	t.Cleanup(s.Close)

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/public-layers", map[string]any{
		"enabled": true,
		"layers":  map[string]any{"atlas": false, "tor": true, "ooni": false, "radar": false},
	}, 200)

	cases := []struct {
		name         string
		client       *http.Client
		endpoint     string
		wantCode     string
		forbidSubstr []string
	}{
		{
			name: "public_address_private",
			client: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					return nil, errors.New("public_address_private")
				}),
			},
			endpoint:     "https://user:s3cr3t@onionoo.torproject.org/details?token=secret-tok&foo=bar",
			wantCode:     "public_address_private",
			forbidSubstr: []string{"s3cr3t", "secret-tok", "foo=bar", "token="},
		},
		{
			name:     "upstream_status",
			wantCode: "upstream_status",
		},
		{
			name:     "decode",
			wantCode: "decode",
		},
	}

	// Spin up dedicated test servers for status and decode cases.
	badStatusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badStatusSrv.Close()
	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{not-json"))
	}))
	defer badJSONSrv.Close()
	cases[1].client = badStatusSrv.Client()
	cases[1].endpoint = badStatusSrv.URL + "/tor?token=secret-status"
	cases[1].forbidSubstr = []string{"secret-status", "token="}
	cases[2].client = badJSONSrv.Client()
	cases[2].endpoint = badJSONSrv.URL + "/tor?token=secret-decode"
	cases[2].forbidSubstr = []string{"secret-decode", "token="}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf.Reset()
			s.publicLayersHTTP = tc.client
			s.publicLayersEndpoints = publiclayers.Endpoints{TorDetails: tc.endpoint}
			_, err := s.refreshOnePublicLayer(t.Context(), publiclayers.LayerTor, time.Now().Add(time.Duration(i+1)*time.Hour), true)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}

			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			found := false
			for _, line := range lines {
				if line == "" {
					continue
				}
				var rec map[string]any
				if jErr := json.Unmarshal([]byte(line), &rec); jErr != nil {
					continue
				}
				if rec["msg"] == "public_layer.fetch_failed" || rec["operation"] == "public_layer.fetch" {
					if rec["layer"] == publiclayers.LayerTor && rec["mode"] == publicLayerFetchDirect && rec["code"] == tc.wantCode {
						found = true
						for _, bad := range tc.forbidSubstr {
							if strings.Contains(line, bad) {
								t.Fatalf("log line leaked forbidden substring %q: %s", bad, line)
							}
						}
					}
				}
			}
			if !found {
				t.Fatalf("expected structured failure log with layer=tor mode=direct code=%q, got:\n%s", tc.wantCode, buf.String())
			}
		})
	}
}

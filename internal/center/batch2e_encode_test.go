package center

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestBatch2EEncodeHelpersReturnErrors(t *testing.T) {
	boom := errors.New("marshal boom")
	failMarshal := func(any) ([]byte, error) { return nil, boom }

	if rev, err := announcementRevisionWith(defaultAnnouncement(), failMarshal); !errors.Is(err, errEncodeFailed) || rev != "" {
		t.Fatalf("announcementRevisionWith = (%q, %v), want errEncodeFailed", rev, err)
	}
	if rev, err := catalogRevisionWith(nil, failMarshal); !errors.Is(err, errEncodeFailed) || rev != "" {
		t.Fatalf("catalogRevisionWith = (%q, %v), want errEncodeFailed", rev, err)
	}
	if rev, err := policyFingerprintWith(contracts.ProxyPolicy{}, failMarshal); !errors.Is(err, errEncodeFailed) || rev != "" {
		t.Fatalf("policyFingerprintWith = (%q, %v), want errEncodeFailed", rev, err)
	}
	if rev, err := sourceRevisionWith([]ghrelease.Source{{Kind: ghrelease.SourceDirect}}, failMarshal); !errors.Is(err, errEncodeFailed) || rev != "" {
		t.Fatalf("sourceRevisionWith = (%q, %v), want errEncodeFailed", rev, err)
	}

	nanDoc := aiProfileDocument{
		Schema: 1,
		Site: aiProfileLayer{
			Schema: 1,
			Observations: map[string]observationConfig{
				"security": {Enabled: true, Confidence: math.NaN()},
			},
		},
	}
	if rev, err := aiProfileRevision(nanDoc); !errors.Is(err, errEncodeFailed) || rev != "" {
		t.Fatalf("aiProfileRevision(NaN) = (%q, %v), want errEncodeFailed", rev, err)
	}

	if k, err := kernelEventKey(map[string]any{"at": time.Now().UTC(), "reason": make(chan int)}); !errors.Is(err, errEncodeFailed) || k != "" {
		t.Fatalf("kernelEventKey(chan) = (%q, %v), want errEncodeFailed", k, err)
	}

	if b, err := encodeJSONBytes(map[string]any{"bad": make(chan int)}); !errors.Is(err, errEncodeFailed) || b != nil {
		t.Fatalf("encodeJSONBytes(chan) = (%v, %v), want errEncodeFailed", b, err)
	}
	if rev, err := messageRevision(&ent.Resource{Data: map[string]any{"bad": make(chan int)}}); !errors.Is(err, errEncodeFailed) || rev != "" {
		t.Fatalf("messageRevision(chan) = (%q, %v), want errEncodeFailed", rev, err)
	}
}

func TestBatch2EHTTPEncodeFailuresReturn500(t *testing.T) {
	s, admin, g := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) { return "checker", "enc-test", nil }
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) { return nil, nil }

	page := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{
		"slug": "enc-fail",
		"data": map[string]any{"enabled": true, "title": "Encode Fail Test"},
	}, 200)
	pageID := itoa(int(page["id"].(float64)))

	cases := []struct {
		name   string
		site   string
		method string
		path   string
		body   any
	}{
		{"announcement GET", "announcementRevision", "GET", "/api/v1/admin/announcement", nil},
		{"announcement PUT", "announcementRevision", "PUT", "/api/v1/admin/announcement", map[string]any{"revision": "any", "announcement": map[string]any{"type": "info", "dismissible": true}}},
		{"client catalog GET", "catalogRevision", "GET", "/api/v1/admin/clients", nil},
		{"client catalog PUT", "catalogRevision", "PUT", "/api/v1/admin/clients", map[string]any{"revision": "any", "clients": []any{}}},
		{"ai profile GET", "aiProfileRevision", "GET", "/api/v1/admin/ai/profile", nil},
		{"github sources GET", "sourceRevision", "GET", "/api/v1/admin/github-sources", nil},
		{"github sources PUT", "sourceRevision", "PUT", "/api/v1/admin/github-sources", map[string]any{"revision": "any", "sources": []any{map[string]any{"kind": "direct"}}}},
		{"guestbook config GET", "guestbookConfigRevision", "GET", "/api/v1/admin/public-pages/" + pageID + "/guestbook/config", nil},
		{"guestbook config PUT", "guestbookConfigRevision", "PUT", "/api/v1/admin/public-pages/" + pageID + "/guestbook/config", map[string]any{"revision": "any", "config": map[string]any{"enabled": false}}},
		{"custom entries policyFingerprint", "policyFingerprint", "POST", "/api/v1/proxy/custom/append", map[string]any{"revision": 0, "source": "enc.example", "target": "direct"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s.hooks.faultHook = func(site string) error {
				if site == tc.site {
					return errors.New("injected encode failure")
				}
				return nil
			}
			resp := admin.do(tc.method, tc.path, tc.body, nil)
			if resp.Code != 500 || !strings.Contains(resp.Body.String(), "encode_failed") {
				t.Fatalf("%s = %d body=%s, want 500 encode_failed", tc.name, resp.Code, resp.Body.String())
			}
		})
	}
	s.hooks.faultHook = nil
}

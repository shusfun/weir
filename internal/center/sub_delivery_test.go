package center

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestSubscriptionDeliveryRevision(t *testing.T) {
	s, admin, gate := setupGate(t)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gate.id, "preset": "ss2022", "skip_probe": true}, 200)
	links := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := links[0].(map[string]any)["token"].(string)
	view := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	revision := int(view["policy"].(map[string]any)["revision"].(float64))
	buf := captureLog(t)
	trace := "1234567890abcdef1234567890abcdef"
	headers := map[string]string{"traceparent": "00-" + trace + "-1111111111111111-01"}
	w := admin.do("POST", "/api/v1/proxy/groups", map[string]any{"revision": revision, "name": "探测组", "members": []string{"node:" + itoa(int(n["id"].(float64)))}}, headers)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	created := decode(t, w)
	groupID := int(created["id"].(float64))
	policy := created["policy"].(map[string]any)
	if int(policy["groups"].([]any)[0].(map[string]any)["interval_seconds"].(float64)) != 300 {
		t.Fatal("new groups must default to 300 seconds")
	}
	want := itoa(revision + 1)
	for _, suffix := range []string{"?target=clash", "/group/auto", "/group/group-" + itoa(groupID)} {
		w = admin.do("GET", "/sub/"+token+suffix, nil, headers)
		if w.Code != 200 || w.Header().Get("X-Weir-Policy-Revision") != want || w.Header().Get("X-Trace-Id") != trace {
			t.Fatalf("delivery metadata: %d %v", w.Code, w.Header())
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control = %q, want no-store", suffix, got)
		}
		if suffix == "?target=clash" {
			var cfg struct {
				Proxies   []map[string]any `yaml:"proxies"`
				Providers map[string]any   `yaml:"proxy-providers"`
			}
			if err := yaml.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
				t.Fatal(err)
			}
			if len(cfg.Proxies) == 0 || len(cfg.Providers) != 0 {
				t.Fatalf("expected inline proxies and no proxy-providers in clash subscription: %s", w.Body.String())
			}
		}
	}
	w = admin.do("GET", "/sub/"+token+"/group/group-999999", nil, headers)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	w = admin.do("GET", "/sub/invalid-token/group/auto", nil, headers)
	if w.Code != 404 || w.Header().Get("X-Weir-Policy-Revision") != "" {
		t.Fatal("unauthorized revision disclosure")
	}
	w = admin.do("GET", "/sub/"+token+"/group/all", nil, headers)
	if w.Code != 404 {
		t.Fatalf("dirty group key expected 404, got %d", w.Code)
	}
	// Removed /provider/ route falls through to NoRoute SPA fallback instead of serving YAML proxies.
	w = admin.do("GET", "/sub/"+token+"/provider/auto", nil, headers)
	if strings.Contains(w.Header().Get("Content-Type"), "yaml") || strings.Contains(w.Body.String(), "proxies:") {
		t.Fatalf("removed provider route still served yaml: %d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	text := buf.String()
	for _, value := range []string{"subscription delivery", "proxy group saved", "policy_revision=" + want, "provider=group-" + itoa(groupID), "member_count=1", "result=failed", "trace=" + trace} {
		if !strings.Contains(text, value) {
			t.Fatalf("missing delivery evidence %q", value)
		}
	}
	if strings.Contains(text, token) {
		t.Fatal("subscription token leaked into logs")
	}
	_ = s
}

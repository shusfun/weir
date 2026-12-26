package center

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
)

func TestCNRuleSetRouteAndSubscriptionWiring(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "CNRuleNode",
	}, 200)
	const memberEmail = "cnrule-member@example.test"
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": memberEmail, "password": "MemberPass2026", "all_nodes": true,
	}, 200)
	member := login(t, s, memberEmail, "MemberPass2026")
	links := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	if len(links) == 0 {
		t.Fatal("expected member link")
	}
	token := links[0].(map[string]any)["token"].(string)

	// Invalid / unknown token -> 404.
	anon := &testClient{t: t, router: admin.router}
	for _, bad := range []string{"short", "nonexistent-token-0123456789abcdef"} {
		if w := anon.do("GET", "/sub/"+bad+"/ruleset/"+subout.CNDomainsRuleSetTag+"?format=clash", nil, nil); w.Code != 404 {
			t.Fatalf("bad token %q got %d, want 404", bad, w.Code)
		}
	}
	// Unknown ruleset key -> 404.
	if w := anon.do("GET", "/sub/"+token+"/ruleset/unknown-key?format=clash", nil, nil); w.Code != 404 {
		t.Fatalf("unknown ruleset key got %d, want 404", w.Code)
	}
	// Unsupported format -> 400.
	if w := anon.do("GET", "/sub/"+token+"/ruleset/"+subout.CNDomainsRuleSetTag+"?format=bogus", nil, nil); w.Code != 400 {
		t.Fatalf("unsupported format got %d, want 400", w.Code)
	}

	// Ordinary user only sees their own links; admin link token is not listed under /me/links.
	adminLinks := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	if len(adminLinks) > 0 {
		adminToken := adminLinks[0].(map[string]any)["token"].(string)
		if adminToken == token {
			t.Fatal("member must not receive admin token")
		}
		for _, item := range links {
			if item.(map[string]any)["token"].(string) == adminToken {
				t.Fatal("admin token leaked into member /me/links")
			}
		}
	}

	// Valid token returns each format with ETag, Cache-Control, 304 support, and zero node/user info.
	gateRow, err := s.Store.Ent.Gate.Get(ctx, int(fg.id))
	if err != nil {
		t.Fatal(err)
	}
	formats := []struct {
		query string
		want  string
		ct    string
	}{
		{"clash", "+.tencent.com\n", "text/plain"},
		{"singbox", `"domain_suffix"`, "application/json"},
		{"surge", ".tencent.com\n", "text/plain"},
		{"loon", "DOMAIN-SUFFIX,tencent.com\n", "text/plain"},
		{"shadowrocket", ".tencent.com\n", "text/plain"},
		{"quanx", "host-suffix, tencent.com, direct\n", "text/plain"},
		{"egern", "domain_suffix_set:\n", "application/yaml"},
	}
	for _, tc := range formats {
		path := "/sub/" + token + "/ruleset/" + subout.CNDomainsRuleSetTag + "?format=" + tc.query
		w := anon.do("GET", path, nil, nil)
		if w.Code != 200 {
			t.Fatalf("format %s got %d: %s", tc.query, w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, tc.want) {
			t.Fatalf("format %s body missing %q", tc.query, tc.want)
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, tc.ct) {
			t.Fatalf("format %s content-type = %q, want %q", tc.query, ct, tc.ct)
		}
		etag := w.Header().Get("ETag")
		if etag == "" || !strings.Contains(w.Header().Get("Cache-Control"), "max-age=") {
			t.Fatalf("format %s missing ETag/Cache-Control: etag=%q cc=%q", tc.query, etag, w.Header().Get("Cache-Control"))
		}
		// Must not leak node or user info.
		for _, secret := range []string{memberEmail, token, "CNRuleNode", "MemberPass2026"} {
			if strings.Contains(body, secret) {
				t.Fatalf("format %s leaked %q", tc.query, secret)
			}
		}
		if gateRow.PublicHost != "" && strings.Contains(body, gateRow.PublicHost) {
			t.Fatalf("format %s leaked gate host %q", tc.query, gateRow.PublicHost)
		}
		if tc.query == "singbox" {
			var doc struct {
				Version int              `json:"version"`
				Rules   []map[string]any `json:"rules"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
				t.Fatalf("singbox ruleset invalid json: %v", err)
			}
			if doc.Version != 2 || len(doc.Rules) != 1 {
				t.Fatalf("unexpected singbox ruleset envelope: version=%d rules=%d", doc.Version, len(doc.Rules))
			}
		}
		// Conditional GET with ETag -> 304.
		w304 := anon.do("GET", path, nil, map[string]string{"If-None-Match": etag})
		if w304.Code != 304 {
			t.Fatalf("format %s If-None-Match got %d, want 304", tc.query, w304.Code)
		}
	}

	// Main clash subscription references the token-scoped ruleset route and emits CN-first DNS.
	subResp := anon.do("GET", "/sub/"+token+"?target=clash", nil, nil)
	if subResp.Code != 200 {
		t.Fatalf("serveSub clash got %d: %s", subResp.Code, subResp.Body.String())
	}
	subText := subResp.Body.String()
	wantURL := "/sub/" + token + "/ruleset/" + subout.CNDomainsRuleSetTag + "?format=clash"
	if !strings.Contains(subText, wantURL) || !strings.Contains(subText, "RULE-SET,"+subout.CNDomainsRuleSetTag+",DIRECT") {
		t.Fatalf("clash subscription missing ruleset reference %q:\n%s", wantURL, subText)
	}
	if !strings.Contains(subText, "https://223.5.5.5/dns-query") || !strings.Contains(subText, "fallback-filter:") {
		t.Fatalf("clash subscription missing CN-first DNS:\n%s", subText)
	}

	// Verify custom match endpoint resolves domestic domain via ruleset.
	matchResp := mustJSON(t, member, "POST", "/api/v1/proxy/custom/test", map[string]any{
		"target": "console.cloud.tencent.com",
	}, 200)
	matchObj := matchResp["match"].(map[string]any)
	if matchObj["policy"] != "DIRECT" || matchObj["kind"] != "rule_set" || matchObj["value"] != "tencent.com" {
		t.Fatalf("unexpected match result: %+v", matchObj)
	}
	if label, _ := matchObj["label"].(string); !strings.Contains(label, "国内网站（") {
		t.Fatalf("expected human-readable CN ruleset label with count, got %q", label)
	}

	// Expired link -> 403.
	past := time.Now().Add(-time.Hour)
	if err := s.Store.Ent.Link.Update().Where(link.TokenEQ(token)).SetEndsAt(past).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if w := anon.do("GET", "/sub/"+token+"/ruleset/"+subout.CNDomainsRuleSetTag+"?format=clash", nil, nil); w.Code != 403 {
		t.Fatalf("expired token got %d, want 403", w.Code)
	}
	// Disabled link -> 404.
	if err := s.Store.Ent.Link.Update().Where(link.TokenEQ(token)).ClearEndsAt().SetEnabled(false).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if w := anon.do("GET", "/sub/"+token+"/ruleset/"+subout.CNDomainsRuleSetTag+"?format=clash", nil, nil); w.Code != 404 {
		t.Fatalf("disabled token got %d, want 404", w.Code)
	}
	// Re-enable link, disable user -> 404.
	if err := s.Store.Ent.Link.Update().Where(link.TokenEQ(token)).SetEnabled(true).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.User.Update().Where(user.EmailEQ(memberEmail)).SetEnabled(false).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if w := anon.do("GET", "/sub/"+token+"/ruleset/"+subout.CNDomainsRuleSetTag+"?format=clash", nil, nil); w.Code != 404 {
		t.Fatalf("disabled user token got %d, want 404", w.Code)
	}
}

func TestSeedMihomoCNRuleSetOffline(t *testing.T) {
	home := t.TempDir()
	if err := seedMihomoCNRuleSet(home); err != nil {
		t.Fatalf("seedMihomoCNRuleSet failed: %v", err)
	}
	// Calling again is idempotent.
	if err := seedMihomoCNRuleSet(home); err != nil {
		t.Fatalf("second seedMihomoCNRuleSet failed: %v", err)
	}
	want, _, _, err := subout.RenderCNDomainsRuleSet("clash")
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("empty clash CN ruleset")
	}
	got, err := os.ReadFile(home + "/ruleset/" + subout.CNDomainsRuleSetTag + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("seeded ruleset mismatch: len=%d want=%d", len(got), len(want))
	}
}

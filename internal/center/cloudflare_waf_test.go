package center

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func TestCFWAFInstallCreatesEntrypointWhenMissing(t *testing.T) {
	var mu sync.Mutex
	var putBody map[string]any
	rulesetExists := false
	var rules []map[string]any

	_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
		mu.Lock()
		defer mu.Unlock()
		if writeCFDefaultProbe(w, r, "pro", "strict", rulesetExists, "rs-waf-new", rules) {
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == "/zones/zone-center/rulesets/phases/http_request_firewall_custom/entrypoint" {
			_ = json.Unmarshal(body, &putBody)
			rulesetExists = true
			rawRules := putBody["rules"].([]any)
			r0 := rawRules[0].(map[string]any)
			r0["id"] = "rule-created-1"
			rules = []map[string]any{r0}
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-new", "rules": rules}})
			return
		}
		t.Errorf("unexpected CF request: %s %s", r.Method, r.URL.Path)
		writeCFJSON(w, 500, map[string]any{"success": false})
	})

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-test.example.test"}, 200)
	out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 200)
	waf := out["waf"].(map[string]any)
	if waf["status"] != "installed" || waf["ruleset_id"] != "rs-waf-new" || waf["rule_id"] != "rule-created-1" {
		t.Fatalf("unexpected waf view: %v", waf)
	}
	wantExpr := `(http.host in {"panel.example.test" "cf-test.example.test"} and starts_with(http.request.uri.path, "/sub/"))`
	mu.Lock()
	r0 := putBody["rules"].([]any)[0].(map[string]any)
	mu.Unlock()
	if r0["expression"] != wantExpr || r0["action"] != "skip" || r0["ref"] != cfWAFSkipRef || r0["description"] != cfWAFSkipDesc {
		t.Fatalf("unexpected rule payload: %+v", r0)
	}
	ap := r0["action_parameters"].(map[string]any)
	if ap["ruleset"] != "current" || len(ap["phases"].([]any)) != 3 || len(ap["products"].([]any)) != 7 {
		t.Fatalf("unexpected action_parameters: %+v", ap)
	}
}

func TestCFWAFInstallInsertsAtTopAndIsIdempotent(t *testing.T) {
	var mu sync.Mutex
	rules := []map[string]any{
		{"id": "other-rule-1", "ref": "user-block", "expression": `(http.host eq "x.example.test")`, "action": "block"},
	}
	var postBody map[string]any
	postCount, patchCount := 0, 0

	_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
		mu.Lock()
		defer mu.Unlock()
		if writeCFDefaultProbe(w, r, "pro", "strict", true, "rs-waf-1", rules) {
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/rulesets/rs-waf-1/rules":
			postCount++
			_ = json.Unmarshal(body, &postBody)
			created := map[string]any{"id": "weir-rule-1"}
			for k, v := range postBody {
				if k != "position" {
					created[k] = v
				}
			}
			rules = append([]map[string]any{created}, rules...)
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-1", "rules": rules}})
		case r.Method == http.MethodPatch && r.URL.Path == "/zones/zone-center/rulesets/rs-waf-1/rules/weir-rule-1":
			patchCount++
			var p map[string]any
			_ = json.Unmarshal(body, &p)
			p["id"] = "weir-rule-1"
			rules[0] = p
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-1", "rules": rules}})
		default:
			t.Errorf("unexpected CF request: %s %s", r.Method, r.URL.Path)
			writeCFJSON(w, 500, map[string]any{"success": false})
		}
	})

	mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 200)
	mu.Lock()
	pos, _ := postBody["position"].(map[string]any)
	mu.Unlock()
	if pos == nil || pos["index"] != float64(1) {
		t.Fatalf("expected position.index=1 on POST, got %+v", postBody)
	}

	// 重复 install 必须走 PATCH，不新增规则
	mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 200)
	mu.Lock()
	defer mu.Unlock()
	if postCount != 1 || patchCount != 1 || len(rules) != 2 {
		t.Fatalf("postCount=%d patchCount=%d rules=%d", postCount, patchCount, len(rules))
	}
}

func TestCFWAFInstallFreePlanLimitAndNotes(t *testing.T) {
	t.Run("free_plan_limit_5", func(t *testing.T) {
		rules := []map[string]any{
			{"id": "r1", "ref": "u1"},
			{"id": "r2", "ref": "u2"},
			{"id": "r3", "ref": "u3"},
			{"id": "r4", "ref": "u4"},
			{"id": "r5", "ref": "u5"},
		}
		_, admin, reqs, reqMu := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
			if writeCFDefaultProbe(w, r, "free", "strict", true, "rs-free", rules) {
				return
			}
			t.Errorf("unexpected CF request: %s %s", r.Method, r.URL.Path)
			writeCFJSON(w, 500, map[string]any{"success": false})
		})
		out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 422)
		if errorObj(out)["code"] != "cf_plan_limit" {
			t.Fatalf("expected cf_plan_limit, got %v", out)
		}
		reqMu.Lock()
		for _, rq := range *reqs {
			if rq.isWrite() {
				reqMu.Unlock()
				t.Fatalf("unexpected write on free plan limit: %s %s", rq.Method, rq.Path)
			}
		}
		reqMu.Unlock()
	})

	t.Run("free_plan_bot_note", func(t *testing.T) {
		var rules []map[string]any
		exists := false
		_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
			if writeCFDefaultProbe(w, r, "free", "strict", exists, "rs-free", rules) {
				return
			}
			if r.Method == http.MethodPut && r.URL.Path == "/zones/zone-center/rulesets/phases/http_request_firewall_custom/entrypoint" {
				var p map[string]any
				_ = json.Unmarshal(body, &p)
				r0 := p["rules"].([]any)[0].(map[string]any)
				r0["id"] = "free-rule-1"
				rules = []map[string]any{r0}
				exists = true
				writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-free", "rules": rules}})
				return
			}
			writeCFJSON(w, 500, map[string]any{"success": false})
		})
		out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 200)
		notes := out["waf"].(map[string]any)["notes"].([]any)
		if len(notes) != 1 || notes[0] != cfWAFFreeBotNote {
			t.Fatalf("expected free plan Bot Fight Mode note, got %v", notes)
		}
	})
}

func TestCFWAFTestHostnameChangeSyncsRule(t *testing.T) {
	var mu sync.Mutex
	var lastExpr string
	rules := []map[string]any{{"id": "weir-rule-1", "ref": cfWAFSkipRef}}
	s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPatch && r.URL.Path == "/zones/zone-center/rulesets/rs-waf-1/rules/weir-rule-1" {
			var p map[string]any
			_ = json.Unmarshal(body, &p)
			lastExpr, _ = p["expression"].(string)
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-1", "rules": rules}})
			return
		}
		t.Errorf("unexpected CF request: %s %s", r.Method, r.URL.Path)
		writeCFJSON(w, 500, map[string]any{"success": false})
	})

	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		WAF: &cfWAFSkipState{RulesetID: "rs-waf-1", RuleID: "weir-rule-1", Hosts: []string{"panel.example.test"}},
	}); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-t1.example.test"}, 200)
	mu.Lock()
	got1 := lastExpr
	mu.Unlock()
	if !strings.Contains(got1, `"panel.example.test" "cf-t1.example.test"`) {
		t.Fatalf("expected synced expression with cf-t1, got %q", got1)
	}

	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": ""}, 200)
	mu.Lock()
	got2 := lastExpr
	mu.Unlock()
	if got2 != `(http.host in {"panel.example.test"} and starts_with(http.request.uri.path, "/sub/"))` {
		t.Fatalf("expected expression shrunk back to main host, got %q", got2)
	}
}

func TestCFWAFUninstallOwnershipAndInUseGuards(t *testing.T) {
	var mu sync.Mutex
	rulesetExists := true
	rules := []map[string]any{
		{"id": "weir-rule-1", "ref": cfWAFSkipRef},
		{"id": "other-rule-1", "ref": "user-rule"},
	}
	var deletedPaths []string

	s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
		mu.Lock()
		defer mu.Unlock()
		if writeCFDefaultProbe(w, r, "pro", "strict", rulesetExists, "rs-waf-1", rules) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/rulesets/rs-waf-1":
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-1", "rules": rules}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/zones/zone-center/rulesets/rs-waf-1/rules/"):
			deletedPaths = append(deletedPaths, r.URL.Path)
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-center/rulesets/rs-waf-1/rules/")
			kept := rules[:0]
			for _, item := range rules {
				if item["id"] != id {
					kept = append(kept, item)
				}
			}
			rules = kept
			writeCFJSON(w, 200, map[string]any{"success": true})
		case r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/rulesets/rs-waf-1/rules":
			var p map[string]any
			_ = json.Unmarshal(body, &p)
			p["id"] = "weir-rule-2"
			delete(p, "position")
			rules = append([]map[string]any{p}, rules...)
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-1", "rules": rules}})
		default:
			t.Errorf("unexpected CF request: %s %s", r.Method, r.URL.Path)
			writeCFJSON(w, 500, map[string]any{"success": false})
		}
	})

	// 主域名仍橙云 -> 409 cf_waf_in_use
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		Main: &cfCenterRecordState{Hostname: "panel.example.test", RecordID: "r1", Proxied: true},
		WAF:  &cfWAFSkipState{RulesetID: "rs-waf-1", RuleID: "weir-rule-1"},
	}); err != nil {
		t.Fatal(err)
	}
	if out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "uninstall"}, 409); errorObj(out)["code"] != "cf_waf_in_use" {
		t.Fatalf("expected cf_waf_in_use, got %v", out)
	}

	// ref 不符 -> 409 cf_rule_not_owned，无 DELETE
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		WAF: &cfWAFSkipState{RulesetID: "rs-waf-1", RuleID: "other-rule-1"},
	}); err != nil {
		t.Fatal(err)
	}
	if out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "uninstall"}, 409); errorObj(out)["code"] != "cf_rule_not_owned" {
		t.Fatalf("expected cf_rule_not_owned, got %v", out)
	}
	mu.Lock()
	delLen := len(deletedPaths)
	mu.Unlock()
	if delLen != 0 {
		t.Fatalf("unexpected DELETE when ref mismatch: %v", deletedPaths)
	}

	// 正常卸载 -> 只删自己 RuleID
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		WAF: &cfWAFSkipState{RulesetID: "rs-waf-1", RuleID: "weir-rule-1"},
	}); err != nil {
		t.Fatal(err)
	}
	off := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "uninstall"}, 200)
	if off["waf"].(map[string]any)["status"] != "not_installed" {
		t.Fatalf("expected not_installed after uninstall, got %v", off["waf"])
	}
	mu.Lock()
	if len(deletedPaths) != 1 || deletedPaths[0] != "/zones/zone-center/rulesets/rs-waf-1/rules/weir-rule-1" {
		mu.Unlock()
		t.Fatalf("unexpected deletedPaths: %v", deletedPaths)
	}
	mu.Unlock()

	// 卸载后再 install 恢复成功
	re := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 200)
	if re["waf"].(map[string]any)["status"] != "installed" || re["waf"].(map[string]any)["rule_id"] != "weir-rule-2" {
		t.Fatalf("expected reinstalled rule weir-rule-2, got %v", re["waf"])
	}
}

func TestCFWAFCheckDetectsMissingRule(t *testing.T) {
	s, admin, reqs, reqMu := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
		writeCFDefaultProbe(w, r, "pro", "strict", true, "rs-waf-1", []map[string]any{})
	})
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		WAF: &cfWAFSkipState{RulesetID: "rs-waf-1", RuleID: "weir-rule-gone"},
	}); err != nil {
		t.Fatal(err)
	}
	// GET 不打 CF
	v1 := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare/center-access", nil, 200)
	reqMu.Lock()
	getHits := len(*reqs)
	reqMu.Unlock()
	if getHits != 0 || v1["waf"].(map[string]any)["status"] != "installed" {
		t.Fatalf("GET must not call CF (hits=%d, waf=%v)", getHits, v1["waf"])
	}
	// check 核对后标记为 missing
	v2 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/check", nil, 200)
	if v2["waf"].(map[string]any)["status"] != "missing" {
		t.Fatalf("expected waf.status=missing after check, got %v", v2["waf"])
	}
}

func TestCFWAFInstallMissingIDIsError(t *testing.T) {
	_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if writeCFDefaultProbe(w, r, "pro", "strict", true, "rs-waf-1", []map[string]any{}) {
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/rulesets/rs-waf-1/rules" {
			// 模拟返回了 ruleset id 但新建规则本身没有 id
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "rs-waf-1", "rules": []map[string]any{{"ref": cfWAFSkipRef}}}})
			return
		}
		writeCFJSON(w, 500, map[string]any{"success": false})
	})
	mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}, 502)
	view := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare/center-access", nil, 200)
	if view["waf"].(map[string]any)["rule_id"] != "" || view["waf"].(map[string]any)["status"] != "error" {
		t.Fatalf("expected error state with empty rule_id, got %v", view["waf"])
	}
}

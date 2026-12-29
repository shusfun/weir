package center

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
)

type recordedCFReq struct {
	Method string
	Path   string
	Query  string
	Body   []byte
}

func (r recordedCFReq) isWrite() bool {
	return r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete
}

func newCFCenterTestEnv(t *testing.T, origin string, handler func(w http.ResponseWriter, r *http.Request, body []byte)) (*Server, *testClient, *[]recordedCFReq, *sync.Mutex) {
	t.Helper()
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	if origin != "" {
		mustJSON(t, admin, "PUT", origin+"/api/v1/admin/center-origin", map[string]string{"origin": origin}, 200)
	}
	token, err := s.Crypto.Encrypt("test-cf-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled:  true,
		Token:    token,
		ZoneID:   "zone-center",
		ZoneName: "example.test",
	}); err != nil {
		t.Fatal(err)
	}
	s.hooks.localInterfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("203.0.113.10"), Mask: net.CIDRMask(24, 32)}}, nil
	}

	var mu sync.Mutex
	var reqs []recordedCFReq
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, recordedCFReq{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.RawQuery,
			Body:   bytes.Clone(body),
		})
		mu.Unlock()
		handler(w, r, body)
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL
	return s, admin, &reqs, &mu
}

func writeCFJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeCFDefaultProbe(w http.ResponseWriter, r *http.Request, plan, sslMode string, rulesetExists bool, rulesetID string, rules []map[string]any) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center":
		writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "zone-center", "plan": map[string]any{"legacy_id": plan}}})
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/settings/ssl":
		writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "ssl", "value": sslMode}})
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/dns_records" && r.URL.Query().Get("per_page") == "1":
		writeCFJSON(w, 200, map[string]any{"success": true, "result": []cfRecord{}})
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/rulesets/phases/http_request_firewall_custom/entrypoint":
		if !rulesetExists {
			writeCFJSON(w, 404, map[string]any{"success": false, "errors": []map[string]any{{"code": 20210, "message": "not found"}}})
			return true
		}
		writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": rulesetID, "rules": rules}})
		return true
	}
	return false
}

func errorObj(out map[string]any) map[string]any {
	e, _ := out["error"].(map[string]any)
	return e
}

func TestCFCenterEdgeHosts(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	hosts, err := s.cfEdgeHosts(ctx)
	if err != nil || len(hosts) != 0 {
		t.Fatalf("expected empty hosts initially, got %v %v", hosts, err)
	}
	if err := s.saveCFCenterAccess(ctx, cfCenterAccess{
		Main: &cfCenterRecordState{Hostname: "Panel.Example.TEST", RecordID: "r1", Proxied: true},
		Test: &cfCenterRecordState{Hostname: "cf-test.example.test", RecordID: "r2", Proxied: false},
	}); err != nil {
		t.Fatal(err)
	}
	hosts, err = s.cfEdgeHosts(ctx)
	if err != nil || !slices.Equal(hosts, []string{"panel.example.test"}) {
		t.Fatalf("expected only proxied main host, got %v %v", hosts, err)
	}
	cfView := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if cfView["center_access_active"] != true {
		t.Fatalf("expected center_access_active=true, got %v", cfView["center_access_active"])
	}

	if err := s.saveCFCenterAccess(ctx, cfCenterAccess{
		Main: &cfCenterRecordState{Hostname: "panel.example.test", RecordID: "r1", Proxied: true},
		Test: &cfCenterRecordState{Hostname: "CF-Test.Example.Test", RecordID: "r2", Proxied: true},
	}); err != nil {
		t.Fatal(err)
	}
	hosts, err = s.cfEdgeHosts(ctx)
	if err != nil || !slices.Equal(hosts, []string{"panel.example.test", "cf-test.example.test"}) {
		t.Fatalf("expected both proxied hosts lowercased, got %v %v", hosts, err)
	}
}

func TestCFCenterOriginAndConfigGuards(t *testing.T) {
	s, admin, _, _ := newCFCenterTestEnv(t, "", func(w http.ResponseWriter, r *http.Request, _ []byte) {
		writeCFJSON(w, 500, map[string]any{"success": false})
	})

	view := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare/center-access", nil, 200)
	if view["configured"] != true || view["hostname"] != "" {
		t.Fatalf("unexpected initial view without origin: %v", view)
	}
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "t.example.test"}},
		{"POST", "/api/v1/admin/settings/cloudflare/center-access/check", nil},
		{"POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}},
		{"POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "install"}},
	} {
		out := mustJSON(t, admin, tc.method, tc.path, tc.body, 422)
		if errorObj(out)["code"] != "center_origin_missing" {
			t.Fatalf("%s %s expected center_origin_missing, got %v", tc.method, tc.path, out)
		}
	}

	// 记录中心 HTTPS 地址后校验 test_hostname
	mustJSON(t, admin, "PUT", "https://panel.example.test/api/v1/admin/center-origin", map[string]string{"origin": "https://panel.example.test"}, 200)
	if out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "bad.other.net"}, 422); errorObj(out)["code"] != "cf_host_out_of_zone" {
		t.Fatalf("expected cf_host_out_of_zone, got %v", out)
	}
	if out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "panel.example.test"}, 422); errorObj(out)["code"] != "invalid_test_hostname" {
		t.Fatalf("expected invalid_test_hostname for main host, got %v", out)
	}
	if out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "https://t.example.test"}, 422); errorObj(out)["code"] != "invalid_test_hostname" {
		t.Fatalf("expected invalid_test_hostname for URL, got %v", out)
	}
	okView := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "CF-Test.Example.Test"}, 200)
	if okView["test_hostname"] != "cf-test.example.test" {
		t.Fatalf("expected normalized test_hostname, got %v", okView)
	}

	// 测试记录已建时禁止改名
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		TestHostname: "cf-test.example.test",
		Test:         &cfCenterRecordState{Hostname: "cf-test.example.test", RecordID: "rec-test-1", Created: true, Proxied: true},
	}); err != nil {
		t.Fatal(err)
	}
	if out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-test2.example.test"}, 409); errorObj(out)["code"] != "cf_test_record_active" {
		t.Fatalf("expected cf_test_record_active, got %v", out)
	}
}

func TestCFCenterTestProxyCreateAndDelete(t *testing.T) {
	var mu sync.Mutex
	records := map[string]cfRecord{}
	conflictHost := "taken.example.test"
	records["foreign-1"] = cfRecord{ID: "foreign-1", Type: "A", Name: conflictHost, Content: "198.51.100.5"}

	s, admin, reqs, reqMu := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
		if writeCFDefaultProbe(w, r, "pro", "strict", false, "", nil) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/dns_records":
			name := r.URL.Query().Get("name")
			var matched []cfRecord
			for _, rec := range records {
				if rec.Name == name {
					matched = append(matched, rec)
				}
			}
			writeCFJSON(w, 200, map[string]any{"success": true, "result": matched})
		case r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/dns_records":
			var rec cfRecord
			_ = json.Unmarshal(body, &rec)
			rec.ID = "rec-test-created"
			records[rec.ID] = rec
			writeCFJSON(w, 200, map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/zones/zone-center/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-center/dns_records/")
			rec, ok := records[id]
			if !ok {
				writeCFJSON(w, 404, map[string]any{"success": false, "errors": []map[string]any{{"code": 81044}}})
				return
			}
			writeCFJSON(w, 200, map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/zones/zone-center/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-center/dns_records/")
			delete(records, id)
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": id}})
		default:
			t.Errorf("unexpected CF request: %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			writeCFJSON(w, 500, map[string]any{"success": false})
		}
	})

	// 未配置 test_hostname -> 422
	if out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}, 422); errorObj(out)["code"] != "cf_test_hostname_missing" {
		t.Fatalf("expected cf_test_hostname_missing, got %v", out)
	}

	// 同名他人记录 -> 409 且没有任何写请求发出
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": conflictHost}, 200)
	reqMu.Lock()
	*reqs = nil
	reqMu.Unlock()
	if out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}, 409); errorObj(out)["code"] != "cf_record_conflict" {
		t.Fatalf("expected cf_record_conflict, got %v", out)
	}
	reqMu.Lock()
	for _, rq := range *reqs {
		if rq.isWrite() {
			reqMu.Unlock()
			t.Fatalf("unexpected write request on conflict: %s %s", rq.Method, rq.Path)
		}
	}
	reqMu.Unlock()

	// 改用空闲测试子域名创建 -> proxied:true, created:true
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-test.example.test"}, 200)
	out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}, 200)
	testState := out["test"].(map[string]any)
	if testState["proxied"] != true || testState["created"] != true || testState["record_id"] != "rec-test-created" {
		t.Fatalf("unexpected test state: %v", testState)
	}
	mu.Lock()
	created := records["rec-test-created"]
	mu.Unlock()
	if created.Proxied == nil || !*created.Proxied || created.Type != "A" || created.Content != "203.0.113.10" {
		t.Fatalf("unexpected created DNS record: %+v", created)
	}

	// 若远端记录名称被改掉，关闭时不 DELETE
	mu.Lock()
	tmp := records["rec-test-created"]
	tmp.Name = "other.example.test"
	records["rec-test-created"] = tmp
	mu.Unlock()
	if res := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": false}, 409); errorObj(res)["code"] != "cf_record_conflict" {
		t.Fatalf("expected cf_record_conflict on name mismatch, got %v", res)
	}
	mu.Lock()
	_, stillExists := records["rec-test-created"]
	tmp.Name = "cf-test.example.test"
	records["rec-test-created"] = tmp
	mu.Unlock()
	if !stillExists {
		t.Fatal("mismatched record should not have been deleted")
	}

	// 正常关闭 -> 删除自己的 RecordID，保留他人记录
	off := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": false}, 200)
	if off["test"] != nil {
		t.Fatalf("expected test state cleared, got %v", off["test"])
	}
	mu.Lock()
	_, testExists := records["rec-test-created"]
	_, foreignExists := records["foreign-1"]
	mu.Unlock()
	if testExists || !foreignExists {
		t.Fatalf("testExists=%v foreignExists=%v", testExists, foreignExists)
	}

	audits, err := s.Store.Ent.Audit.Query().Where(audit.ActionIn("cf.center.proxy.on", "cf.center.proxy.off")).All(t.Context())
	if err != nil || len(audits) < 2 {
		t.Fatalf("expected proxy audit logs, got %d err=%v", len(audits), err)
	}
}

func TestCFCenterMainProxyTakeoverAndCreate(t *testing.T) {
	var mu sync.Mutex
	records := map[string]cfRecord{}
	proxiedFalse := false
	records["main-existing"] = cfRecord{ID: "main-existing", Type: "A", Name: "panel.example.test", Content: "203.0.113.10", Proxied: &proxiedFalse}

	s, admin, reqs, reqMu := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, body []byte) {
		rules := []map[string]any{{"id": "waf-rule-1", "ref": cfWAFSkipRef}}
		if writeCFDefaultProbe(w, r, "pro", "strict", true, "rs-waf-1", rules) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/dns_records":
			name := r.URL.Query().Get("name")
			var matched []cfRecord
			for _, rec := range records {
				if rec.Name == name {
					matched = append(matched, rec)
				}
			}
			writeCFJSON(w, 200, map[string]any{"success": true, "result": matched})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/zones/zone-center/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-center/dns_records/")
			rec := records[id]
			var patch struct {
				Proxied *bool `json:"proxied"`
			}
			_ = json.Unmarshal(body, &patch)
			if patch.Proxied != nil {
				v := *patch.Proxied
				rec.Proxied = &v
			}
			records[id] = rec
			writeCFJSON(w, 200, map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/dns_records":
			var rec cfRecord
			_ = json.Unmarshal(body, &rec)
			rec.ID = "main-created"
			records[rec.ID] = rec
			writeCFJSON(w, 200, map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/zones/zone-center/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-center/dns_records/")
			rec, ok := records[id]
			if !ok {
				writeCFJSON(w, 404, map[string]any{"success": false})
				return
			}
			writeCFJSON(w, 200, map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/zones/zone-center/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-center/dns_records/")
			delete(records, id)
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": id}})
		default:
			t.Errorf("unexpected CF request: %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			writeCFJSON(w, 500, map[string]any{"success": false})
		}
	})

	// 未装 WAF 开主域名 -> 422 cf_waf_required
	if out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "main", "proxied": true}, 422); errorObj(out)["code"] != "cf_waf_required" {
		t.Fatalf("expected cf_waf_required, got %v", out)
	}

	// 写入已安装 WAF 状态
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{
		WAF: &cfWAFSkipState{RulesetID: "rs-waf-1", RuleID: "waf-rule-1", Hosts: []string{"panel.example.test"}, InstalledAt: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	// 场景 A：已有灰云记录 -> PATCH true，关 -> PATCH false，全程无 DELETE
	reqMu.Lock()
	*reqs = nil
	reqMu.Unlock()
	on := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "main", "proxied": true}, 200)
	mainState := on["main"].(map[string]any)
	if mainState["created"] != false || mainState["original_proxied"] != false || mainState["proxied"] != true || mainState["record_id"] != "main-existing" {
		t.Fatalf("unexpected takeover state: %v", mainState)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "main", "proxied": false}, 200)
	reqMu.Lock()
	for _, rq := range *reqs {
		if rq.Method == http.MethodDelete {
			reqMu.Unlock()
			t.Fatalf("unexpected DELETE when disabling taken-over main record: %s", rq.Path)
		}
	}
	reqMu.Unlock()
	mu.Lock()
	restored := records["main-existing"]
	mu.Unlock()
	if restored.Proxied == nil || *restored.Proxied {
		t.Fatalf("expected main-existing restored to proxied=false, got %+v", restored)
	}

	// 场景 B：无记录 -> POST 新建，关 -> DELETE
	mu.Lock()
	delete(records, "main-existing")
	mu.Unlock()
	on2 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "main", "proxied": true}, 200)
	mainState2 := on2["main"].(map[string]any)
	if mainState2["created"] != true || mainState2["record_id"] != "main-created" {
		t.Fatalf("unexpected created main state: %v", mainState2)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "main", "proxied": false}, 200)
	mu.Lock()
	_, stillExists := records["main-created"]
	mu.Unlock()
	if stillExists {
		t.Fatal("expected created main record to be deleted")
	}
}

func TestCFCenterSSLModeUnsafe(t *testing.T) {
	for _, mode := range []string{"flexible", "off", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			_, admin, reqs, reqMu := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
				if writeCFDefaultProbe(w, r, "pro", mode, false, "", nil) {
					return
				}
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				writeCFJSON(w, 500, map[string]any{"success": false})
			})
			mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-test.example.test"}, 200)
			reqMu.Lock()
			*reqs = nil
			reqMu.Unlock()
			out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}, 422)
			if errorObj(out)["code"] != "cf_ssl_mode_unsafe" {
				t.Fatalf("mode=%s expected cf_ssl_mode_unsafe, got %v", mode, out)
			}
			reqMu.Lock()
			for _, rq := range *reqs {
				if rq.isWrite() {
					reqMu.Unlock()
					t.Fatalf("mode=%s emitted unexpected write request: %s %s", mode, rq.Method, rq.Path)
				}
			}
			reqMu.Unlock()
		})
	}
}

func TestCFCenterPermissionMissing(t *testing.T) {
	t.Run("dns_write_403", func(t *testing.T) {
		_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
			if writeCFDefaultProbe(w, r, "pro", "strict", false, "", nil) {
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/dns_records" {
				writeCFJSON(w, 200, map[string]any{"success": true, "result": []cfRecord{}})
				return
			}
			if r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/dns_records" {
				writeCFJSON(w, 403, map[string]any{"success": false, "errors": []map[string]any{{"code": 10000, "message": "Authentication error"}}})
				return
			}
			writeCFJSON(w, 500, map[string]any{"success": false})
		})
		mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-test.example.test"}, 200)
		out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}, 422)
		errObj := errorObj(out)
		detail, _ := errObj["detail"].(string)
		missing, _ := errObj["missing"].([]any)
		if errObj["code"] != "cf_permission_missing" || errObj["message"] != "cf_permission_missing" || !strings.Contains(detail, "DNS 编辑（Zone · DNS · Edit）") || len(missing) != 1 || missing[0] != cfPermDNSEdit {
			t.Fatalf("unexpected error response: %v", out)
		}
	})

	t.Run("check_maps_all_permissions", func(t *testing.T) {
		_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
			switch r.URL.Path {
			case "/zones/zone-center":
				writeCFJSON(w, 403, map[string]any{"success": false, "errors": []map[string]any{{"code": 9109}}})
			case "/zones/zone-center/settings/ssl":
				writeCFJSON(w, 403, map[string]any{"success": false, "errors": []map[string]any{{"code": 10000}}})
			case "/zones/zone-center/dns_records":
				writeCFJSON(w, 403, map[string]any{"success": false, "errors": []map[string]any{{"code": 10000}}})
			case "/zones/zone-center/rulesets/phases/http_request_firewall_custom/entrypoint":
				writeCFJSON(w, 404, map[string]any{"success": false, "errors": []map[string]any{{"code": 20210}}})
			default:
				writeCFJSON(w, 500, map[string]any{"success": false})
			}
		})
		out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/check", nil, 200)
		zone := out["zone"].(map[string]any)
		if zone["plan"] != "unknown" || zone["ssl_mode"] != "unknown" {
			t.Fatalf("expected unknown zone facts, got %v", zone)
		}
		var missing []string
		for _, item := range out["missing"].([]any) {
			missing = append(missing, item.(string))
		}
		want := []string{cfPermZoneRead, cfPermSettingsRd, cfPermDNSEdit}
		if !reflect.DeepEqual(missing, want) {
			t.Fatalf("missing=%v want=%v (404 entrypoint must count as permitted)", missing, want)
		}
	})
}

func TestCFCenterDeleteAccountGuard(t *testing.T) {
	cases := []struct {
		name  string
		state cfCenterAccess
	}{
		{"main_proxied", cfCenterAccess{Main: &cfCenterRecordState{Hostname: "panel.example.test", RecordID: "r1", Proxied: true}}},
		{"test_proxied", cfCenterAccess{Test: &cfCenterRecordState{Hostname: "cf-test.example.test", RecordID: "r2", Proxied: true}}},
		{"waf_installed", cfCenterAccess{WAF: &cfWAFSkipState{RulesetID: "rs-1", RuleID: "rule-1"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
				writeCFJSON(w, 500, map[string]any{"success": false})
			})
			if err := s.saveCFCenterAccess(t.Context(), tc.state); err != nil {
				t.Fatal(err)
			}
			out := mustJSON(t, admin, "DELETE", "/api/v1/admin/settings/cloudflare?force=true", nil, 409)
			if errorObj(out)["code"] != "cf_center_access_active" {
				t.Fatalf("expected cf_center_access_active, got %v", out)
			}
		})
	}

	s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
		writeCFJSON(w, 500, map[string]any{"success": false})
	})
	if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{}); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/settings/cloudflare", nil, 200)
}

func TestCFCenterCreateRecordMissingIDIsError(t *testing.T) {
	_, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if writeCFDefaultProbe(w, r, "pro", "strict", false, "", nil) {
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/zones/zone-center/dns_records" {
			writeCFJSON(w, 200, map[string]any{"success": true, "result": []cfRecord{}})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/zones/zone-center/dns_records" {
			writeCFJSON(w, 200, map[string]any{"success": true, "result": map[string]any{}})
			return
		}
		writeCFJSON(w, 500, map[string]any{"success": false})
	})
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare/center-access", map[string]any{"test_hostname": "cf-test.example.test"}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/proxy", map[string]any{"target": "test", "proxied": true}, 502)
	view := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare/center-access", nil, 200)
	if view["test"] != nil || view["last_error"] == "" {
		t.Fatalf("expected no test state and non-empty last_error, got %v", view)
	}
}

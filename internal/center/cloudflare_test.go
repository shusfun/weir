package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/acme/acmetest"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

func TestCloudflareTestRequiresZoneBeforeVerifyingPermissions(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	token, err := s.Crypto.Encrypt("test-only-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveCFAccount(ctx, cfAccount{Token: token, Prefix: "edge"}); err != nil {
		t.Fatal(err)
	}
	zones := []cfZone{{ID: "zone-one", Name: "one.example.test"}, {ID: "zone-two", Name: "two.example.test"}}
	var dnsCalls atomic.Int32
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any
		switch r.URL.Path {
		case "/zones":
			result = zones
		case "/zones/zone-two/dns_records":
			dnsCalls.Add(1)
			result = cfRecord{ID: "permission-test"}
		case "/zones/zone-two/dns_records/permission-test":
			dnsCalls.Add(1)
		default:
			t.Errorf("unexpected Cloudflare path %s", r.URL.Path)
			w.WriteHeader(500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL
	const path = "/api/v1/admin/settings/cloudflare"
	out := mustJSON(t, admin, "POST", path+"/test", nil, 200)
	if out["ok"] != false || out["need_zone"] != true || out["error"] == "" || len(out["zones"].([]any)) != 2 || dnsCalls.Load() != 0 {
		t.Fatal(out)
	}
	if out := mustJSON(t, admin, "GET", path, nil, 200); out["verified_at"] != nil || out["zone_id"] != "" {
		t.Fatal(out)
	}
	mustJSON(t, admin, "PUT", path, map[string]any{"enabled": true, "zone_id": zones[1].ID, "zone_name": zones[1].Name, "subdomain_prefix": "edge"}, 200)
	if out := mustJSON(t, admin, "POST", path+"/test", nil, 200); out["ok"] != true || out["zone_id"] != zones[1].ID || dnsCalls.Load() != 3 {
		t.Fatal(out)
	}
	if out := mustJSON(t, admin, "GET", path, nil, 200); out["verified_at"] == nil {
		t.Fatal(out)
	}
}

func TestCloudflareGateDNSResolvesDDNSAndAcceptsExplicitOrigin(t *testing.T) {
	s, admin := newInstalledServer(t)
	fg := pairFakeGate(t, admin)
	ctx := t.Context()
	gid := int(fg.id)
	gatePath := "/api/v1/admin/gates/" + itoa(gid)
	path := gatePath + "/cf-dns"
	setHost := func(host string) {
		s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost(host).ExecX(ctx)
	}
	queries := map[string][]net.IP{
		"origin.example.test":     {net.ParseIP("2606:4700::1"), net.ParseIP("2001:4860::1"), net.ParseIP("10.0.0.1"), net.ParseIP("8.8.4.4")},
		"cloudflare.example.test": {net.ParseIP("104.16.0.1"), net.ParseIP("2606:4700::1")},
		"ipv6.example.test":       {net.ParseIP("2001:4860::1")},
	}
	prevLookup := lookupPublicHost
	lookupPublicHost = func(ctx context.Context, host string) ([]net.IP, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("DDNS lookup must have a timeout")
		}
		return queries[host], nil
	}
	t.Cleanup(func() { lookupPublicHost = prevLookup })
	writes := make(chan cfRecord, 8)
	var recordIDs atomic.Int32
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		var record cfRecord
		if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		writes <- record
		if r.Method == http.MethodPost {
			record.ID = "managed-origin-" + itoa(int(recordIDs.Add(1)))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": record})
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL
	const settings = "/api/v1/admin/settings/cloudflare"
	mustJSON(t, admin, "PUT", settings, map[string]any{"enabled": true, "api_token": "test-only-token", "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": "edge"}, 200)
	if out := mustJSON(t, admin, "GET", gatePath, nil, 200); out["cf_dns_hostname"] != "" {
		t.Fatal(out)
	}

	setHost("https://Origin.example.test/path")
	result := mustJSON(t, admin, "POST", path, nil, 200)
	assertRecord := func(out map[string]any, ip, typ string) {
		t.Helper()
		if out["ip"] != ip || out["type"] != typ || len(writes) != 1 {
			t.Fatalf("expected one proxied %s write for %s: %v", typ, ip, out)
		}
		record := <-writes
		if record.Content != ip || record.Type != typ || record.Proxied == nil || !*record.Proxied || out["hostname"] != record.Name {
			t.Fatalf("wrong Cloudflare record: %+v", record)
		}
	}
	assertRecord(result, "8.8.4.4", "A")
	host := result["hostname"]
	gates := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)["items"].([]any)
	if gates[0].(map[string]any)["cf_dns_hostname"] != host || mustJSON(t, admin, "GET", gatePath, nil, 200)["cf_dns_hostname"] != host {
		t.Fatal("missing the managed hostname", host, gates)
	}
	if out := mustJSON(t, admin, "POST", path, map[string]string{"origin_ip": "127.0.0.1"}, 422); !strings.Contains(jsonText(out), `"cloudflare_invalid_origin_ip"`) || len(writes) != 0 {
		t.Fatalf("invalid explicit origin fell back to valid DDNS: %v", out)
	}
	setHost("cloudflare.example.test")
	for _, body := range []any{
		map[string]string{},
		map[string]string{"origin_ip": "8.8.8.8.example.test"},
		map[string]string{"origin_ip": "10.0.0.1"},
		map[string]string{"origin_ip": "104.16.0.1"},
		map[string]string{"origin_ip": "2606:4700::1"},
	} {
		if out := mustJSON(t, admin, "POST", path, body, 422); !strings.Contains(jsonText(out), `"cloudflare_invalid_origin_ip"`) || len(writes) != 0 {
			t.Fatal(out)
		}
	}
	mustJSON(t, admin, "POST", path, map[string]int{"origin_ip": 42}, 400)
	assertOrigin := func(out map[string]any, ip, typ string, manual bool) {
		t.Helper()
		assertRecord(out, ip, typ)
		if flag := out["manual_origin"]; flag != manual {
			t.Fatalf("manual origin = %v, want %t", flag, manual)
		}
	}
	assertOrigin(mustJSON(t, admin, "POST", path, map[string]string{"origin_ip": " [2001:4860::2] "}, 200), "2001:4860::2", "AAAA", true)
	setHost("ipv6.example.test")
	for _, body := range []any{nil, map[string]string{}} {
		assertOrigin(mustJSON(t, admin, "POST", path, body, 200), "2001:4860::2", "AAAA", true)
	}
	assertOrigin(mustJSON(t, admin, "POST", path, map[string]string{"origin_ip": "2001:4860::3"}, 200), "2001:4860::3", "AAAA", true)
	assertOrigin(mustJSON(t, admin, "POST", path, map[string]string{"origin_ip": ""}, 200), "2001:4860::1", "AAAA", false)
	setHost("8.8.4.4")
	assertOrigin(mustJSON(t, admin, "POST", path, nil, 200), "8.8.4.4", "A", false)

	for _, tc := range []struct {
		name, body string
		code       int
	}{
		{"chunked_empty", "", 200}, {"chunked_whitespace", " \t\r\n", 200},
		{"top_level_null", "null", 400}, {"array", "[]", 400}, {"number", "42", 400}, {"string", `"x"`, 400},
		{"null_origin", `{"origin_ip":null}`, 400}, {"object_origin", `{"origin_ip":{}}`, 400},
		{"unknown_key", `{"unexpected":""}`, 400}, {"trailing_value", `{} {}`, 400},
		{"at_limit", "{}" + strings.Repeat(" ", (64<<10)-2), 200},
		{"over_limit", "{}" + strings.Repeat(" ", 64<<10), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://example.com"+path, io.NopCloser(strings.NewReader(tc.body)))
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(admin.cookie)
			w := httptest.NewRecorder()
			admin.router.ServeHTTP(w, req)
			if w.Code != tc.code {
				t.Fatalf("HTTP %d, want %d: %s", w.Code, tc.code, w.Body)
			}
			if tc.code == 200 {
				assertOrigin(decode(t, w), "8.8.4.4", "A", false)
			} else if !strings.Contains(w.Body.String(), `"invalid_request"`) || len(writes) != 0 {
				t.Fatal(w.Body.String())
			}
		})
	}
	s.Store.Ent.Gate.UpdateOneID(gid).SetStatus(gate.StatusRevoked).ExecX(ctx)
	if out := mustJSON(t, admin, "POST", path, map[string]string{"origin_ip": "8.8.8.8"}, 409); !strings.Contains(jsonText(out), `"gate_not_active"`) || len(writes) != 0 {
		t.Fatal(out)
	}
}

func TestCloudflareGateDNSFamilyReplacement(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		reverse, noOld        bool
		staleOnly             bool
		oldAlreadyRemoved     bool
		failPost, failDelete  bool
		failSave              bool
		loseDeleteReply       bool
		wantCalls, wantRemote []string
		wantStatus            int
	}{
		{name: "A_to_AAAA", wantStatus: 200, wantCalls: []string{"POST new", "DELETE old"}, wantRemote: []string{"new"}},
		{name: "AAAA_to_A", reverse: true, wantStatus: 200, wantCalls: []string{"POST new", "DELETE old"}, wantRemote: []string{"new"}},
		{name: "rebind_with_stale_only", staleOnly: true, wantStatus: 200, wantCalls: []string{"POST new", "DELETE old"}, wantRemote: []string{"new"}},
		{name: "old_already_removed", oldAlreadyRemoved: true, wantStatus: 200, wantCalls: []string{"POST new", "DELETE old"}, wantRemote: []string{"new"}},
		{name: "post_failure", failPost: true, wantStatus: 502, wantCalls: []string{"POST new"}, wantRemote: []string{"old"}},
		{name: "delete_failure", failDelete: true, wantStatus: 502, wantCalls: []string{"POST new", "DELETE old"}, wantRemote: []string{"old", "new"}},
		{name: "lost_delete_response", loseDeleteReply: true, wantStatus: 502, wantCalls: []string{"POST new", "DELETE old"}, wantRemote: []string{"new"}},
		{name: "replacement_save_failure", failSave: true, wantStatus: 502, wantCalls: []string{"POST new", "DELETE new"}, wantRemote: []string{"old"}},
		{name: "first_binding_save_failure", noOld: true, failSave: true, wantStatus: 502, wantCalls: []string{"POST new", "DELETE new"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			ctx := t.Context()
			gid := int(pairFakeGate(t, admin).id)
			oldType, oldIP := "A", "8.8.8.8"
			newType, newIP := "AAAA", "2001:4860::2"
			if tc.reverse {
				oldType, newType, oldIP, newIP = newType, oldType, newIP, oldIP
			}
			const recordHostname = "retained.edge.example.test"
			remote := map[string]bool{}
			var calls []string
			remainingDeleteFailures := 0
			if tc.failDelete {
				remainingDeleteFailures = 2
			}
			var mu sync.Mutex
			const dns = "/zones/test-zone/dns_records"
			cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodPost && r.URL.Path == dns:
					calls = append(calls, "POST new")
					if tc.failPost {
						w.WriteHeader(502)
						return
					}
					var record cfRecord
					if err := json.NewDecoder(r.Body).Decode(&record); err != nil || record.Type != newType || record.Content != newIP ||
						!tc.noOld && record.Name != recordHostname || record.Proxied == nil || !*record.Proxied {
						t.Errorf("new DNS record: %+v (%v)", record, err)
					}
					remote["new"] = true
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": cfRecord{ID: "new"}})
				case r.Method == http.MethodPatch && r.URL.Path == dns+"/new":
					calls = append(calls, "PATCH new")
					if !remote["new"] {
						t.Error("PATCH reached a missing replacement")
					}
					_, _ = w.Write([]byte(`{"success":true}`))
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, dns+"/"):
					id := strings.TrimPrefix(r.URL.Path, dns+"/")
					calls = append(calls, "DELETE "+id)
					if id == "old" && remainingDeleteFailures > 0 {
						remainingDeleteFailures--
						w.WriteHeader(502)
						return
					}
					if !remote[id] {
						w.WriteHeader(404)
						return
					}
					delete(remote, id)
					if id == "old" && tc.loseDeleteReply {
						_, _ = w.Write([]byte(`{"success":`))
						return
					}
					_, _ = w.Write([]byte(`{"success":true}`))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			t.Cleanup(cf.Close)
			s.cfAPIBase = cf.URL
			token, err := s.Crypto.Encrypt("test-only-token")
			if err != nil {
				t.Fatal(err)
			}
			account := cfAccount{Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge", Records: map[int]cfManagedRecord{}}
			old := cfManagedRecord{GateID: gid, Hostname: recordHostname, RecordID: "old", Type: oldType, IP: oldIP}
			if tc.staleOnly {
				old.Type = newType
				old.RecordID = ""
				old.StaleRecordIDs = []string{"old", "", "old", "new"}
			}
			if !tc.noOld {
				account.Records[gid] = old
			}
			if !tc.noOld && !tc.oldAlreadyRemoved {
				mu.Lock()
				remote["old"] = true
				mu.Unlock()
			}
			if err := s.saveCFAccount(ctx, account); err != nil {
				t.Fatal(err)
			}
			if tc.failSave {
				var failNext atomic.Bool
				failNext.Store(true)
				s.Store.Ent.Setting.Use(func(next ent.Mutator) ent.Mutator {
					return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
						if failNext.Swap(false) {
							return nil, errors.New("CF account write unavailable")
						}
						return next.Mutate(ctx, m)
					})
				})
			}
			path := "/api/v1/admin/gates/" + itoa(gid) + "/cf-dns"
			out := mustJSON(t, admin, "POST", path, map[string]string{"origin_ip": newIP}, tc.wantStatus)
			current, err := s.readCFAccount(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, exists := current.Records[gid]
			switch {
			case tc.wantStatus == 200 || tc.failDelete || tc.loseDeleteReply:
				if got.ManualOrigin == nil || !*got.ManualOrigin || got.RecordID != "new" || got.Type != newType || got.IP != newIP || got.Hostname != recordHostname {
					t.Fatalf("replacement = %+v, response = %v", got, out)
				}
				if tc.wantStatus == 200 && (out["manual_origin"] != true || len(got.StaleRecordIDs) != 0) {
					t.Fatalf("successful cleanup left stale records: %+v, response = %v", got, out)
				}
				if tc.wantStatus == 502 && !slices.Equal(got.StaleRecordIDs, []string{"old"}) {
					t.Fatalf("unconfirmed old record was not retained: %+v", got)
				}
			case tc.noOld:
				if exists {
					t.Fatal("failed first binding left local state", got)
				}
			default:
				if !reflect.DeepEqual(got, old) {
					t.Fatalf("failed replacement changed local state: %+v, want %+v", got, old)
				}
			}
			checkRemote := func(wantCalls, wantRemote []string) {
				t.Helper()
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(calls, wantCalls) || len(remote) != len(wantRemote) {
					t.Fatalf("requests = %v, remote = %v, want requests %v and remote %v", calls, remote, wantCalls, wantRemote)
				}
				for _, id := range wantRemote {
					if !remote[id] {
						t.Fatalf("remote record %q missing from %v", id, remote)
					}
				}
			}
			checkRemote(tc.wantCalls, tc.wantRemote)
			switch {
			case tc.failSave && !tc.noOld:
				mustJSON(t, admin, "DELETE", path, nil, 200)
				checkRemote([]string{"POST new", "DELETE new", "DELETE old"}, nil)
			case tc.loseDeleteReply:
				mustJSON(t, admin, "POST", path, nil, 200)
				checkRemote([]string{"POST new", "DELETE old", "PATCH new", "DELETE old"}, []string{"new"})
				current, err := s.readCFAccount(ctx)
				if err != nil || current.Records[gid].RecordID != "new" || len(current.Records[gid].StaleRecordIDs) != 0 {
					t.Fatalf("sync failed to clear the 404 record: %+v (%v)", current.Records[gid], err)
				}
				mustJSON(t, admin, "DELETE", path, nil, 200)
				checkRemote([]string{"POST new", "DELETE old", "PATCH new", "DELETE old", "DELETE new"}, nil)
			case tc.failDelete:
				mustJSON(t, admin, "DELETE", path, nil, 502)
				checkRemote([]string{"POST new", "DELETE old", "DELETE new", "DELETE old"}, []string{"old"})
				a, err := s.readCFAccount(ctx)
				remaining := a.Records[gid]
				if err != nil || remaining.RecordID != "" || !slices.Equal(remaining.StaleRecordIDs, []string{"old"}) {
					t.Fatalf("partial unbind lost its remaining record: %+v (%v)", remaining, err)
				}
				mustJSON(t, admin, "DELETE", path, nil, 200)
				checkRemote([]string{"POST new", "DELETE old", "DELETE new", "DELETE old", "DELETE old"}, nil)
			}
			if tc.failDelete || tc.loseDeleteReply || tc.failSave && !tc.noOld {
				a, err := s.readCFAccount(ctx)
				if _, exists := a.Records[gid]; err != nil || exists {
					t.Fatalf("unbind did not clear the managed record: %+v (%v)", a.Records[gid], err)
				}
			}
		})
	}
}

func TestCloudflareLegacyOriginMode(t *testing.T) {
	for _, tc := range []struct {
		name, publicHost string
		manual           bool
	}{
		{"different_literal", "203.0.113.10", true},
		{"matching_literal", "198.51.100.88", false},
		{"domain", "origin.example.test", true},
		{"unset", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			ctx := t.Context()
			gid := int(pairFakeGate(t, admin).id)
			s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost(tc.publicHost).ExecX(ctx)
			token, err := s.Crypto.Encrypt("test-only-token")
			if err != nil {
				t.Fatal(err)
			}
			const oldIP = "198.51.100.88"
			s.Store.Ent.Setting.Create().SetKey(cfAccountKey).SetValue(map[string]any{
				"enabled": true, "api_token": token, "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": "edge",
				"managed_records": map[string]any{itoa(gid): map[string]any{
					"gate_id": gid, "hostname": "legacy.edge.example.test", "record_id": "old", "type": "A", "ip": oldIP,
				}},
			}).ExecX(ctx)
			var writes []cfRecord
			var mu sync.Mutex
			cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPatch || r.URL.Path != "/zones/test-zone/dns_records/old" {
					t.Errorf("unexpected CF request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(500)
					return
				}
				var data cfRecord
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
					t.Error(err)
				}
				mu.Lock()
				writes = append(writes, data)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"success":true}`))
			}))
			t.Cleanup(cf.Close)
			s.cfAPIBase = cf.URL
			settings := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
			view := settings["managed_records"].(map[string]any)[itoa(gid)].(map[string]any)
			if view["manual_origin"] != tc.manual || view["ip"] != oldIP {
				t.Fatal(view)
			}
			a, err := s.readCFAccount(ctx)
			if err != nil || a.Records[gid].ManualOrigin != nil {
				t.Fatalf("reading the view rewrote the legacy record: %+v (%v)", a.Records[gid], err)
			}
			path := "/api/v1/admin/gates/" + itoa(gid) + "/cf-dns"
			assertOrigin := func(body any, ip string, manual bool) {
				t.Helper()
				out := mustJSON(t, admin, "POST", path, body, 200)
				if out["ip"] != ip || out["manual_origin"] != manual {
					t.Fatal(out)
				}
			}
			assertOrigin(map[string]any{}, oldIP, tc.manual)
			assertOrigin(nil, oldIP, tc.manual)
			const autoIP = "203.0.113.10"
			s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost(autoIP).ExecX(ctx)
			assertOrigin(map[string]string{"origin_ip": ""}, autoIP, false)
			a, err = s.readCFAccount(ctx)
			rec := a.Records[gid]
			if err != nil || rec.ManualOrigin == nil || *rec.ManualOrigin || rec.IP != autoIP {
				t.Fatalf("automatic mode was not persisted: %+v (%v)", rec, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(writes) != 3 || writes[0].Content != oldIP || writes[1].Content != oldIP || writes[2].Content != autoIP {
				t.Fatalf("Cloudflare writes = %+v", writes)
			}
		})
	}
}

func TestCloudflareSettingsManagedDNSAndWildcard(t *testing.T) {
	s, admin, g := setupGate(t)
	var mu sync.Mutex
	records := map[string]cfRecord{}
	next := 0
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer test-only-token" {
			t.Error("missing bearer")
		}
		if r.URL.Path == "/zones" {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfZone{{ID: "test-zone", Name: "example.test"}}})
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/zones/test-zone/dns_records")
		if path == r.URL.Path {
			t.Errorf("request path: %s", r.URL.Path)
		}
		var result any
		switch r.Method {
		case "GET":
			result = []cfRecord{}
		case "POST", "PATCH":
			var record cfRecord
			if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
				t.Error(err)
			}
			if r.Method == "POST" {
				next++
				record.ID = itoa(next)
			} else {
				record.ID = strings.TrimPrefix(path, "/")
			}
			records[record.ID] = record
			result = record
		case "DELETE":
			delete(records, strings.TrimPrefix(path, "/"))
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL
	ca := acmetest.New(t)
	ca.FetchTXT = func(name string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		for _, r := range records {
			if r.Type == "TXT" && r.Name == name {
				return r.Content, nil
			}
		}
		return "", fmt.Errorf("missing TXT %s", name)
	}
	t.Cleanup(SetACMEDirectoryForTest(func(NodeCertSettings) string { return ca.Directory() }))
	path := "/api/v1/admin/settings/cloudflare"
	draft := mustJSON(t, admin, "POST", path+"/test", map[string]any{"api_token": "test-only-token"}, 200)
	if draft["ok"] != true || draft["zone_name"] != "example.test" || mustJSON(t, admin, "GET", path, nil, 200)["token_set"] != false {
		t.Fatalf("draft test persisted settings: %v", draft)
	}
	cfg := mustJSON(t, admin, "PUT", path, map[string]any{"enabled": true, "api_token": "test-only-token", "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": "edge"}, 200)
	if cfg["token_set"] != true || cfg["api_token"] != nil {
		t.Fatalf("unsafe configuration response %v", cfg)
	}
	row := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(cfAccountKey)).OnlyX(t.Context())
	if row.Value["api_token"] == "test-only-token" {
		t.Fatal("token stored in clear text")
	}
	mustJSON(t, admin, "POST", path+"/test", nil, 200)
	out := mustJSON(t, admin, "POST", path+"/issue-wildcard", nil, 200)
	id := int(out["cert_id"].(float64))
	cert := s.Store.Ent.Certificate.GetX(t.Context(), id)
	if cert.Source != certificate.SourceCfDNS || cert.Domain != "*.edge.example.test" || cert.NotAfter == nil {
		t.Fatalf("invalid wildcard %s %s", cert.Source, cert.Domain)
	}
	if err := s.renewCert(t.Context(), cert); err != nil {
		t.Fatalf("renewal: %v", err)
	}
	if got := s.Store.Ent.Certificate.GetX(t.Context(), id); got.RenewedAt == nil || got.Sha256 == cert.Sha256 {
		t.Fatal("certificate was not renewed in place")
	}
	gid := int(g.id)
	s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost("8.8.8.8").ExecX(t.Context())
	dns := "/api/v1/admin/gates/" + itoa(gid) + "/cf-dns"
	out = mustJSON(t, admin, "POST", dns, nil, 200)
	name, ok := out["hostname"].(string)
	if !ok || !strings.HasSuffix(name, ".edge.example.test") || s.gateCFDNSHostname(t.Context(), gid) != name {
		t.Fatalf("managed hostname: %v", out)
	}
	mu.Lock()
	count := len(records)
	for _, r := range records {
		if r.Type != "A" || r.Proxied == nil || !*r.Proxied {
			t.Errorf("managed DNS: %+v", r)
		}
	}
	mu.Unlock()
	if count != 1 {
		t.Fatalf("temporary TXT not cleaned up, records=%d", count)
	}
	mustJSON(t, admin, "DELETE", path, nil, 409)
	mustJSON(t, admin, "DELETE", dns, nil, 200)
	mustJSON(t, admin, "DELETE", path, nil, 200)
}

func TestCloudflareRetriesOrphanedDNSAfterGateDeletion(t *testing.T) {
	for _, viaSettings := range []bool{true, false} {
		t.Run(fmt.Sprintf("via_settings_%t", viaSettings), func(t *testing.T) {
			s, admin := newInstalledServer(t)
			fg := pairFakeGate(t, admin)
			gid := int(fg.id)
			g := s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost("8.8.8.8").SetLastSeenAt(time.Now()).SaveX(t.Context())
			var failDelete atomic.Bool
			var deleteCalls atomic.Int32
			failDelete.Store(true)
			cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/zones/test-zone/dns_records":
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": cfRecord{ID: "managed-dns"}})
				case r.Method == http.MethodDelete && r.URL.Path == "/zones/test-zone/dns_records/managed-dns":
					deleteCalls.Add(1)
					if failDelete.Load() {
						w.WriteHeader(502)
						_ = json.NewEncoder(w).Encode(map[string]any{"success": false})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
				default:
					t.Errorf("unexpected Cloudflare request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			t.Cleanup(cf.Close)
			s.cfAPIBase = cf.URL
			const settings = "/api/v1/admin/settings/cloudflare"
			gatePath := "/api/v1/admin/gates/" + itoa(gid)
			gateDNS := gatePath + "/cf-dns"
			recordPath := settings + "/records/" + itoa(gid)
			mustJSON(t, admin, "PUT", settings, map[string]any{"enabled": true, "api_token": "test-only-token", "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": "edge"}, 200)
			mustJSON(t, admin, "POST", gateDNS, nil, 200)
			checkRecord := func(orphaned bool, count float64) {
				t.Helper()
				out := mustJSON(t, admin, "GET", settings, nil, 200)
				record, _ := out["managed_records"].(map[string]any)[itoa(gid)].(map[string]any)
				if record["record_id"] != "managed-dns" || record["orphaned"] != orphaned || out["orphaned_records_count"] != count {
					t.Fatalf("managed record status: %v", out)
				}
			}
			checkRecord(false, 0)
			preview := mustJSON(t, admin, "POST", gatePath+"/delete-preview", nil, 200)
			removed := mustJSON(t, admin, "DELETE", gatePath, map[string]any{"preview_token": preview["preview_token"], "confirm_name": g.Name}, 200)
			if !strings.Contains(jsonText(removed["warnings"]), "Cloudflare DNS 清理失败") || deleteCalls.Load() != 1 {
				t.Fatalf("missing Cloudflare cleanup failure: %v", removed)
			}
			checkRecord(true, 1)
			failDelete.Store(false)
			retryPath := gateDNS
			if viaSettings {
				retryPath = recordPath
			}
			mustJSON(t, &testClient{t: t, router: s.Router()}, "DELETE", retryPath, nil, 401)
			mustJSON(t, admin, "DELETE", settings+"/records/0", nil, 400)
			if out := mustJSON(t, admin, "DELETE", retryPath, nil, 200); out["deleted"] != true || deleteCalls.Load() != 2 {
				t.Fatalf("orphan was not cleaned: %v", out)
			}
			if out := mustJSON(t, admin, "GET", settings, nil, 200); out["managed_records_count"] != float64(0) || out["orphaned_records_count"] != float64(0) {
				t.Fatalf("cleanup did not remove managed record: %v", out)
			}
			if out := mustJSON(t, admin, "DELETE", recordPath, nil, 404); !strings.Contains(jsonText(out), `"cf_record_not_found"`) {
				t.Fatal(out)
			}
			if out := mustJSON(t, admin, "DELETE", gateDNS, nil, 404); !strings.Contains(jsonText(out), `"gate_not_found"`) {
				t.Fatal(out)
			}
		})
	}
}

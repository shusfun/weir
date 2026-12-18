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
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/exit"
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
			if r.Method == http.MethodGet {
				result = []cfRecord{}
			} else {
				result = cfRecord{ID: "permission-test"}
			}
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
	var txtMu sync.Mutex
	txtRecords := map[string]cfRecord{}
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfRecord{}})
			return
		}
		if r.Method == http.MethodDelete {
			id := strings.TrimPrefix(r.URL.Path, "/zones/test-zone/dns_records/")
			txtMu.Lock()
			delete(txtRecords, id)
			txtMu.Unlock()
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		var record cfRecord
		if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if record.Type == "TXT" {
			id := "txt-" + itoa(int(recordIDs.Add(1)))
			record.ID = id
			txtMu.Lock()
			txtRecords[id] = record
			txtMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": record})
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
	ca := acmetest.New(t)
	ca.FetchTXT = func(name string) (string, error) {
		txtMu.Lock()
		defer txtMu.Unlock()
		for _, r := range txtRecords {
			if r.Type == "TXT" && r.Name == name {
				return r.Content, nil
			}
		}
		return "", fmt.Errorf("missing TXT %s", name)
	}
	t.Cleanup(SetACMEDirectoryForTest(func(NodeCertSettings) string { return ca.Directory() }))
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
			const recordHostname = "edge-retained-1.example.test"
			remote := map[string]bool{}
			txtRecords := map[string]cfRecord{}
			var txtSeq atomic.Int32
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
				case r.Method == http.MethodGet && r.URL.Path == dns:
					var existing []cfRecord
					if remote["old"] {
						existing = append(existing, cfRecord{ID: "old", Type: oldType, Name: recordHostname})
					}
					if remote["new"] {
						existing = append(existing, cfRecord{ID: "new", Type: newType, Name: recordHostname})
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": existing})
				case r.Method == http.MethodPost && r.URL.Path == dns:
					var record cfRecord
					if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
						t.Errorf("decode CF POST: %v", err)
						w.WriteHeader(400)
						return
					}
					if record.Type == "TXT" {
						id := "txt-" + itoa(int(txtSeq.Add(1)))
						record.ID = id
						txtRecords[id] = record
						_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": record})
						return
					}
					calls = append(calls, "POST new")
					if tc.failPost {
						w.WriteHeader(502)
						return
					}
					if record.Type != newType || record.Content != newIP ||
						!tc.noOld && record.Name != recordHostname || record.Proxied == nil || !*record.Proxied {
						t.Errorf("new DNS record: %+v", record)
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
					if strings.HasPrefix(id, "txt-") {
						delete(txtRecords, id)
						_, _ = w.Write([]byte(`{"success":true}`))
						return
					}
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
			ca := acmetest.New(t)
			ca.FetchTXT = func(name string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				for _, r := range txtRecords {
					if r.Type == "TXT" && r.Name == name {
						return r.Content, nil
					}
				}
				return "", fmt.Errorf("missing TXT %s", name)
			}
			t.Cleanup(SetACMEDirectoryForTest(func(NodeCertSettings) string { return ca.Directory() }))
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
			txtRecords := map[string]cfRecord{}
			var seq atomic.Int32
			cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				const dns = "/zones/test-zone/dns_records"
				switch {
				case r.Method == http.MethodGet && r.URL.Path == dns:
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfRecord{}})
				case r.Method == http.MethodPost && r.URL.Path == dns:
					var data cfRecord
					if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
						t.Error(err)
					}
					data.ID = "rec-" + itoa(int(seq.Add(1)))
					if data.Type == "TXT" {
						txtRecords[data.ID] = data
					} else {
						writes = append(writes, data)
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": data})
				case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, dns+"/"):
					var data cfRecord
					if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
						t.Error(err)
					}
					writes = append(writes, data)
					_, _ = w.Write([]byte(`{"success":true}`))
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, dns+"/"):
					delete(txtRecords, strings.TrimPrefix(r.URL.Path, dns+"/"))
					_, _ = w.Write([]byte(`{"success":true}`))
				default:
					t.Errorf("unexpected CF request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			t.Cleanup(cf.Close)
			s.cfAPIBase = cf.URL
			ca := acmetest.New(t)
			ca.FetchTXT = func(name string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				for _, r := range txtRecords {
					if r.Type == "TXT" && r.Name == name {
						return r.Content, nil
					}
				}
				return "", fmt.Errorf("missing TXT %s", name)
			}
			t.Cleanup(SetACMEDirectoryForTest(func(NodeCertSettings) string { return ca.Directory() }))
			settings := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
			if settings["migration_pending"] != true {
				t.Fatalf("expected migration_pending=true for legacy 2nd-level record: %v", settings)
			}
			view := settings["managed_records"].(map[string]any)[itoa(gid)].(map[string]any)
			if view["manual_origin"] != tc.manual || view["ip"] != oldIP || view["legacy"] != true {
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
			if err != nil || rec.ManualOrigin == nil || *rec.ManualOrigin || rec.IP != autoIP || !isFirstLevelCFHostname("example.test", rec.Hostname) {
				t.Fatalf("automatic mode / 1st-level migration was not persisted: %+v (%v)", rec, err)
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
	// issue-wildcard 路由已删除，必须返回 404
	mustJSON(t, admin, "POST", path+"/issue-wildcard", nil, 404)
	gid := int(g.id)
	s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost("8.8.8.8").ExecX(t.Context())
	dns := "/api/v1/admin/gates/" + itoa(gid) + "/cf-dns"
	out := mustJSON(t, admin, "POST", dns, nil, 200)
	name, ok := out["hostname"].(string)
	if !ok || !isFirstLevelCFHostname("example.test", name) || s.gateCFDNSHostname(t.Context(), gid) != name {
		t.Fatalf("managed 1st-level hostname: %v", out)
	}
	cert, err := s.findCFExactCert(t.Context(), gid, name)
	if err != nil || cert == nil || cert.Source != certificate.SourceCfDNS || cert.Domain != name || cert.NotAfter == nil {
		t.Fatalf("exact cf_dns certificate not issued: cert=%+v err=%v", cert, err)
	}
	if err := s.renewCert(t.Context(), cert); err != nil {
		t.Fatalf("renewal: %v", err)
	}
	if got := s.Store.Ent.Certificate.GetX(t.Context(), cert.ID); got.RenewedAt == nil || got.Sha256 == cert.Sha256 {
		t.Fatal("certificate was not renewed in place")
	}
	audits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("cert.renew"), audit.TargetEQ("cert:"+itoa(cert.ID))).All(t.Context())
	if err != nil || len(audits) != 1 || audits[0].Actor != 0 || audits[0].Detail["actor_type"] != "system" {
		t.Fatalf("background cert.renew system audit missing: %+v err=%v", audits, err)
	}
	accView := mustJSON(t, admin, "GET", path, nil, 200)
	if accView["migration_pending"] != false {
		t.Fatalf("expected migration_pending=false after 1st-level setup: %v", accView)
	}
	recView := accView["managed_records"].(map[string]any)[itoa(gid)].(map[string]any)
	if recView["legacy"] != false || int(recView["cert_id"].(float64)) != cert.ID {
		t.Fatalf("unexpected managed_records view: %v", recView)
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
			txtRecords := map[string]cfRecord{}
			var seq atomic.Int32
			var mu sync.Mutex
			cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				const dns = "/zones/test-zone/dns_records"
				switch {
				case r.Method == http.MethodGet && r.URL.Path == dns:
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfRecord{}})
				case r.Method == http.MethodPost && r.URL.Path == dns:
					var rec cfRecord
					_ = json.NewDecoder(r.Body).Decode(&rec)
					if rec.Type == "TXT" {
						rec.ID = "txt-" + itoa(int(seq.Add(1)))
						txtRecords[rec.ID] = rec
						_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": cfRecord{ID: "managed-dns"}})
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, dns+"/txt-"):
					delete(txtRecords, strings.TrimPrefix(r.URL.Path, dns+"/"))
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
				case r.Method == http.MethodDelete && r.URL.Path == dns+"/managed-dns":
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
			ca := acmetest.New(t)
			ca.FetchTXT = func(name string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				for _, r := range txtRecords {
					if r.Type == "TXT" && r.Name == name {
						return r.Content, nil
					}
				}
				return "", fmt.Errorf("missing TXT %s", name)
			}
			t.Cleanup(SetACMEDirectoryForTest(func(NodeCertSettings) string { return ca.Directory() }))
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

func TestCloudflareFirstLevelNamingSlugAndPrefixValidation(t *testing.T) {
	if got := gateCFSlug("My--中文_Node!!", 32); got != "my-node" {
		t.Fatalf("gateCFSlug normalized = %q, want my-node", got)
	}
	if got := gateCFSlug("中文测试!!!", 32); got != "vps" {
		t.Fatalf("gateCFSlug fallback = %q, want vps", got)
	}
	if got := gateCFSlug("alpha-beta-gamma", 11); got != "alpha-beta" {
		t.Fatalf("gateCFSlug trim trailing dash = %q, want alpha-beta", got)
	}
	emptyAcc := cfAccount{ZoneName: "example.test", Prefix: ""}
	if emptyAcc.domain() != "example.test" {
		t.Fatalf("empty prefix domain() = %q, want example.test", emptyAcc.domain())
	}
	g := &ent.Gate{ID: 12, Name: "中文节点"}
	host, err := gateCFHostname(emptyAcc, g)
	if err != nil || host != "vps-12.example.test" {
		t.Fatalf("empty prefix hostname = %q err=%v", host, err)
	}
	prefAcc := cfAccount{ZoneName: "example.test", Prefix: "cf"}
	if prefAcc.domain() != "cf.example.test" {
		t.Fatalf("prefixed domain() = %q", prefAcc.domain())
	}
	if host, err = gateCFHostname(prefAcc, g); err != nil || host != "cf-vps-12.example.test" {
		t.Fatalf("prefixed hostname = %q err=%v", host, err)
	}

	s, admin, fake := setupGate(t)
	ctx := t.Context()
	// 造一个较大 Gate ID 以校验 slugMax >= 1 边界（prefix 为 59 字符时 + "-" + "-" + "999" > 63）
	s.Store.Ent.Gate.UpdateOneID(int(fake.id)).SetName("HK").ExecX(ctx)
	const path = "/api/v1/admin/settings/cloudflare"
	mustJSON(t, admin, "PUT", path, map[string]any{"enabled": true, "api_token": "tok", "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": ""}, 200)
	for _, badPrefix := range []string{"bad--prefix", "-leading", "trailing-", strings.Repeat("a", 60)} {
		mustJSON(t, admin, "PUT", path, map[string]any{"enabled": true, "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": badPrefix}, 422)
	}
}

func TestCloudflareConflict409AndUnmanagedRecordConflict(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	s.Store.Ent.Gate.UpdateOneID(gid).SetPublicHost("8.8.8.8").SetName("hk-1").ExecX(ctx)

	var conflictType string
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/dns_records") {
			if conflictType == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfRecord{}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfRecord{{ID: "unmanaged-1", Type: conflictType, Name: "edge-hk-1-" + itoa(gid) + ".example.test"}}})
			return
		}
		w.WriteHeader(500)
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	token, _ := s.Crypto.Encrypt("tok")
	// 1. 存在未迁移旧二级记录时修改前缀返回 409 cf_migration_in_progress
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{gid: {GateID: gid, Hostname: "hk1.edge.example.test", RecordID: "r1", Type: "A", IP: "8.8.8.8"}},
	}); err != nil {
		t.Fatal(err)
	}
	out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{"enabled": true, "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": "newp"}, 409)
	if !strings.Contains(jsonText(out), `"cf_migration_in_progress"`) {
		t.Fatalf("expected cf_migration_in_progress, got %v", out)
	}

	// 2. 清空托管记录后，若 Zone 存在同名非托管 A/CNAME 返回 409 cf_record_conflict
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{},
	}); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"A", "AAAA", "CNAME"} {
		conflictType = typ
		out := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/cf-dns", nil, 409)
		if !strings.Contains(jsonText(out), `"cf_record_conflict"`) {
			t.Fatalf("expected cf_record_conflict for existing %s, got %v", typ, out)
		}
	}
}

func TestCloudflareNodeCertificateSNIAndBatchMigrationWithGlobalGate(t *testing.T) {
	// 1. nodeCertificateSNI：仅 cf_dns 移除泛域名回退，upload / onepanel 保留 cdn_host 推导
	cfWild := &ent.Certificate{Source: certificate.SourceCfDNS, Domain: "*.edge.example.test"}
	uploadWild := &ent.Certificate{Source: certificate.SourceUpload, Domain: "*.edge.example.test"}
	panelWild := &ent.Certificate{Source: certificate.SourcePanel, Domain: "*.cdn.example.test"}
	if got := nodeCertificateSNI(cfWild, map[string]any{"cdn_host": "g1.edge.example.test"}); got != "*.edge.example.test" {
		t.Fatalf("cf_dns wildcard must not derive cdn_host SNI, got %q", got)
	}
	if got := nodeCertificateSNI(uploadWild, map[string]any{"cdn_host": "g1.edge.example.test"}); got != "g1.edge.example.test" {
		t.Fatalf("upload wildcard must derive cdn_host SNI, got %q", got)
	}
	if got := nodeCertificateSNI(panelWild, map[string]any{"cdn_host": "g1.cdn.example.test"}); got != "g1.cdn.example.test" {
		t.Fatalf("1panel wildcard must derive cdn_host SNI, got %q", got)
	}

	// 2. 端到端存量迁移、崩溃/退避重试幂等、全局泛域名清理闸门与 *. cf_dns 续签拒绝
	prevPace := cfMigratePace
	cfMigratePace = 5 * time.Millisecond
	t.Cleanup(func() { cfMigratePace = prevPace })

	s, admin, fg1 := setupGate(t)
	ctx := t.Context()
	gid1 := int(fg1.id)
	fg2 := pairFakeGate(t, admin)
	gid2 := int(fg2.id)
	s.Store.Ent.Gate.UpdateOneID(gid1).SetName("Alpha").SetPublicHost("8.8.8.8").SetStatus(gate.StatusActive).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(gid2).SetName("Beta").SetPublicHost("8.8.4.4").SetStatus(gate.StatusActive).ExecX(ctx)

	wildCert := s.Store.Ent.Certificate.Create().
		SetName("CF *.edge.example.test").
		SetDomain("*.edge.example.test").
		SetSource(certificate.SourceCfDNS).
		SetStatus(certificate.StatusReady).
		SetCertPem("wild-cert").
		SetKeyPem("wild-key").
		SetSha256("wild-sha").
		SetNotAfter(time.Now().Add(60 * 24 * time.Hour)).
		SaveX(ctx)

	// 拒绝任何 *. cf_dns 续签（后台 + 手动路由）
	if err := s.renewCert(ctx, wildCert); err == nil {
		t.Fatal("expected wildcard cf_dns renewCert to be rejected")
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/certs/"+itoa(wildCert.ID)+"/renew", nil, 409)

	exit1 := s.Store.Ent.Exit.Create().SetGateID(gid1).SetKind(exit.KindFreedom).SetTag("direct-1").SaveX(ctx)
	exit2 := s.Store.Ent.Exit.Create().SetGateID(gid2).SetKind(exit.KindFreedom).SetTag("direct-2").SaveX(ctx)
	node1 := s.Store.Ent.Node.Create().SetGateID(gid1).SetExitID(exit1.ID).SetKernel("xray").SetName("n1").SetProtocol("vless").SetNetwork("ws").SetSecurity("tls").
		SetPort(2053).SetCertID(wildCert.ID).SetSettings(map[string]any{"cdn_host": "alpha.edge.example.test", "tls_sni": "alpha.edge.example.test"}).SaveX(ctx)
	node2 := s.Store.Ent.Node.Create().SetGateID(gid2).SetExitID(exit2.ID).SetKernel("xray").SetName("n2").SetProtocol("vless").SetNetwork("ws").SetSecurity("tls").
		SetPort(2083).SetCertID(wildCert.ID).SetSettings(map[string]any{"cdn_host": "beta.edge.example.test", "tls_sni": "beta.edge.example.test"}).SaveX(ctx)

	var mu sync.Mutex
	records := map[string]cfRecord{
		"old-1": {ID: "old-1", Type: "A", Name: "alpha.edge.example.test", Content: "8.8.8.8"},
		"old-2": {ID: "old-2", Type: "A", Name: "beta.edge.example.test", Content: "8.8.4.4"},
	}
	var seq atomic.Int32
	var failGate2ACME atomic.Bool
	failGate2ACME.Store(true)

	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		const dns = "/zones/test-zone/dns_records"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == dns:
			name := r.URL.Query().Get("name")
			var matches []cfRecord
			for _, rec := range records {
				if rec.Name == name {
					matches = append(matches, rec)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": matches})
		case r.Method == http.MethodPost && r.URL.Path == dns:
			var rec cfRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			if rec.Type == "TXT" && failGate2ACME.Load() && strings.Contains(rec.Name, "-"+itoa(gid2)+".") {
				w.WriteHeader(502)
				return
			}
			id := "new-" + itoa(int(seq.Add(1)))
			rec.ID = id
			records[id] = rec
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, dns+"/"):
			id := strings.TrimPrefix(r.URL.Path, dns+"/")
			var rec cfRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			rec.ID = id
			records[id] = rec
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, dns+"/"):
			id := strings.TrimPrefix(r.URL.Path, dns+"/")
			delete(records, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			w.WriteHeader(500)
		}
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

	token, _ := s.Crypto.Encrypt("test-only-token")
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge", WildcardCertID: wildCert.ID,
		Records: map[int]cfManagedRecord{
			gid1: {GateID: gid1, GateName: "Alpha", Hostname: "alpha.edge.example.test", RecordID: "old-1", Type: "A", IP: "8.8.8.8"},
			gid2: {GateID: gid2, GateName: "Beta", Hostname: "beta.edge.example.test", RecordID: "old-2", Type: "A", IP: "8.8.4.4"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	view0 := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if view0["migration_pending"] != true || len(view0["legacy_records"].([]any)) != 2 {
		t.Fatalf("expected 2 legacy records pending migration: %v", view0)
	}

	// 首轮迁移：Gate1 成功迁为一级域名+精确证书，Gate2 因 ACME TXT 失败进退避；此时泛域名证书仍被 Node2 引用不得删除！
	out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/migrate", nil, 202)
	jobID := out["job"].(map[string]any)["id"].(string)
	waitJobDone(t, admin, jobID)

	accAfter1, _ := s.readCFAccount(ctx)
	if accAfter1.WildcardCertID != wildCert.ID {
		t.Fatalf("wildcard cert cleaned prematurely while gate2 failed: %d", accAfter1.WildcardCertID)
	}
	if _, err := s.Store.Ent.Certificate.Get(ctx, wildCert.ID); err != nil {
		t.Fatalf("wildcard cert DB row deleted prematurely: %v", err)
	}
	n1Updated := s.Store.Ent.Node.GetX(ctx, node1.ID)
	wantH1 := "edge-alpha-" + itoa(gid1) + ".example.test"
	if nodeSetting(n1Updated.Settings, "cdn_host") != wantH1 || nodeSetting(n1Updated.Settings, "tls_sni") != wantH1 || n1Updated.CertID == nil || *n1Updated.CertID == wildCert.ID {
		t.Fatalf("node1 not updated atomically to exact cert: %+v", n1Updated)
	}
	if s.Store.Ent.Gate.GetX(ctx, gid1).ConfigRevision <= 0 {
		t.Fatal("gate1 ConfigRevision not incremented")
	}

	// Gate2 处于 backoff 窗口内，非 force 重跑会跳过 backoff
	resNoForce := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/migrate", nil, 202)
	waitJobDone(t, admin, resNoForce["job"].(map[string]any)["id"].(string))
	if n2Check := s.Store.Ent.Node.GetX(ctx, node2.ID); n2Check.CertID == nil || *n2Check.CertID != wildCert.ID {
		t.Fatalf("expected gate2 skipped during backoff: %+v", n2Check)
	}

	// 修复 ACME 并使用 force=true 完成迁移（验证首次建好一级 DNS 但 ACME 失败的重试仍能更新 Node2）
	failGate2ACME.Store(false)
	resForce := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/migrate?force=true", nil, 202)
	waitJobDone(t, admin, resForce["job"].(map[string]any)["id"].(string))

	accFinal, _ := s.readCFAccount(ctx)
	if accFinal.WildcardCertID != 0 {
		t.Fatalf("expected global wildcard cleanup gate to clear WildcardCertID, got %d", accFinal.WildcardCertID)
	}
	if _, err := s.Store.Ent.Certificate.Get(ctx, wildCert.ID); !ent.IsNotFound(err) {
		t.Fatalf("expected wildcard cert row deleted after all gates migrated, err=%v", err)
	}
	n2Updated := s.Store.Ent.Node.GetX(ctx, node2.ID)
	wantH2 := "edge-beta-" + itoa(gid2) + ".example.test"
	if nodeSetting(n2Updated.Settings, "cdn_host") != wantH2 || nodeSetting(n2Updated.Settings, "tls_sni") != wantH2 || n2Updated.CertID == nil || *n2Updated.CertID == wildCert.ID {
		t.Fatalf("node2 failed retry migration to exact cert: %+v", n2Updated)
	}
	viewFinal := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if viewFinal["migration_pending"] != false || len(viewFinal["legacy_records"].([]any)) != 0 {
		t.Fatalf("expected migration_pending=false at end: %v", viewFinal)
	}
}

func TestEnsureCFGreyHostRecord(t *testing.T) {
	s, admin, fake := setupGate(t)
	ctx := t.Context()
	if _, err := s.ensureCFGreyHostRecord(ctx, "dsh.example.test", "8.8.8.8"); !errors.Is(err, errCFUnconfigured) {
		t.Fatalf("expected errCFUnconfigured, got %v", err)
	}
	var mu sync.Mutex
	records := map[string]cfRecord{}
	var seq atomic.Int32
	var ops []string
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		const dns = "/zones/test-zone/dns_records"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == dns:
			name := r.URL.Query().Get("name")
			var matches []cfRecord
			for _, rec := range records {
				if rec.Name == name {
					matches = append(matches, rec)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": matches})
		case r.Method == http.MethodPost && r.URL.Path == dns:
			var rec cfRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			ops = append(ops, "POST:"+rec.Type)
			rec.ID = "svc-" + itoa(int(seq.Add(1)))
			records[rec.ID] = rec
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, dns+"/"):
			id := strings.TrimPrefix(r.URL.Path, dns+"/")
			var rec cfRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			ops = append(ops, "PATCH:"+rec.Type)
			rec.ID = id
			records[id] = rec
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rec})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, dns+"/"):
			id := strings.TrimPrefix(r.URL.Path, dns+"/")
			ops = append(ops, "DELETE:"+id)
			delete(records, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	token, _ := s.Crypto.Encrypt("tok")
	_ = s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{int(fake.id): {GateID: int(fake.id), Hostname: "edge-hk-1.example.test", RecordID: "g1", Type: "A", IP: "8.8.8.8"}},
	})
	_ = admin

	if _, err := s.ensureCFGreyHostRecord(ctx, "dsh.other.net", "8.8.8.8"); !errors.Is(err, errCFHostOutOfZone) {
		t.Fatalf("expected out-of-zone error, got %v", err)
	}
	if _, err := s.ensureCFGreyHostRecord(ctx, "edge-hk-1.example.test", "8.8.8.8"); !errors.Is(err, errCFRecordConflict) {
		t.Fatalf("expected conflict with gate managed record, got %v", err)
	}
	records["ext-1"] = cfRecord{ID: "ext-1", Type: "CNAME", Name: "taken.example.test"}
	if _, err := s.ensureCFGreyHostRecord(ctx, "taken.example.test", "8.8.8.8"); !errors.Is(err, errCFRecordConflict) {
		t.Fatalf("expected unmanaged CNAME conflict, got %v", err)
	}

	r1, err := s.ensureCFGreyHostRecord(ctx, "dsh.example.test", "8.8.8.8")
	if err != nil || r1.Type != "A" || r1.Proxied == nil || *r1.Proxied {
		t.Fatalf("unexpected created grey record: %+v err=%v", r1, err)
	}
	r2, err := s.ensureCFGreyHostRecord(ctx, "dsh.example.test", "1.1.1.1")
	if err != nil || r2.ID != r1.ID || r2.Content != "1.1.1.1" {
		t.Fatalf("same-family grey update should patch in place: %+v err=%v", r2, err)
	}
	r3, err := s.ensureCFGreyHostRecord(ctx, "dsh.example.test", "2001:4860::8888")
	if err != nil || r3.Type != "AAAA" || r3.ID == r1.ID || r3.Proxied == nil || *r3.Proxied {
		t.Fatalf("cross-family grey update failed: %+v err=%v", r3, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(ops, []string{"POST:A", "PATCH:A", "POST:AAAA", "DELETE:" + r1.ID}) {
		t.Fatalf("unexpected grey record ops: %v", ops)
	}
}

func waitJobDone(t *testing.T, admin *testClient, jobID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		res := mustJSON(t, admin, "GET", "/api/v1/admin/jobs/"+jobID, nil, 200)
		job := res["job"].(map[string]any)
		if job["status"] != "running" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish in time", jobID)
}

func TestCFMigrationPendingAndCleanupFirstLevelStaleRecords(t *testing.T) {
	s, admin, fake := setupGate(t)
	ctx := t.Context()

	gid := int(fake.id)
	certPEM, keyPEM, err := selfSigned("edge-alpha-1.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.storeCert(ctx, "CF edge-alpha-1.example.test", "edge-alpha-1.example.test", certificate.SourceCfDNS, &gid, certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	deleted := []string{}
	var failStale2 atomic.Bool
	failStale2.Store(true)
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/zones/test-zone/dns_records/"
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, prefix) {
			id := strings.TrimPrefix(r.URL.Path, prefix)
			if id == "stale-2" && failStale2.Load() {
				w.WriteHeader(502)
				return
			}
			mu.Lock()
			deleted = append(deleted, id)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
			return
		}
		w.WriteHeader(500)
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	token, _ := s.Crypto.Encrypt("test-only-token")
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{
			gid: {
				GateID:         gid,
				GateName:       "Alpha",
				Hostname:       "edge-alpha-1.example.test",
				RecordID:       "cur-1",
				Type:           "A",
				IP:             "8.8.8.8",
				StaleRecordIDs: []string{"stale-1", "stale-2", "", "cur-1", "stale-1"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	view0 := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if view0["migration_pending"] != true || len(view0["legacy_records"].([]any)) != 0 || view0["stale_records_count"] != float64(2) {
		t.Fatalf("expected migration_pending=true and stale_records_count=2 for first-level record with 2 deduped StaleRecordIDs: %v", view0)
	}
	staleList := view0["stale_records"].([]any)
	if len(staleList) != 1 {
		t.Fatalf("expected 1 stale record item, got %v", staleList)
	}
	staleItem := staleList[0].(map[string]any)
	if staleItem["gate_id"] != float64(gid) || staleItem["gate_name"] != "Alpha" || staleItem["hostname"] != "edge-alpha-1.example.test" || staleItem["orphaned"] != false {
		t.Fatalf("unexpected stale record metadata: %v", staleItem)
	}
	gotStaleIDs := []string{}
	for _, raw := range staleItem["stale_record_ids"].([]any) {
		gotStaleIDs = append(gotStaleIDs, raw.(string))
	}
	if !slices.Equal(gotStaleIDs, []string{"stale-1", "stale-2"}) {
		t.Fatalf("stale_record_ids = %v, want [stale-1 stale-2]", gotStaleIDs)
	}

	// 仍有残留 DNS 记录时禁止改 subdomain_prefix。
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{
		"enabled": true, "zone_id": "test-zone", "zone_name": "example.test", "subdomain_prefix": "newedge",
	}, 409)

	// 首轮迁移：stale-1 成功删除，stale-2 返回 502；视图继续保留剩余 stale-2 并标 migration_pending=true。
	out1 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/migrate", nil, 202)
	waitJobDone(t, admin, out1["job"].(map[string]any)["id"].(string))
	view1 := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if view1["migration_pending"] != true || view1["stale_records_count"] != float64(1) {
		t.Fatalf("expected stale-2 to keep stale_records_count=1 and migration_pending=true: %v", view1)
	}
	staleItem1 := view1["stale_records"].([]any)[0].(map[string]any)
	if staleItem1["orphaned"] != false {
		t.Fatalf("expected active record orphaned=false, got %v", staleItem1)
	}
	remIDs := staleItem1["stale_record_ids"].([]any)
	if len(remIDs) != 1 || remIDs[0] != "stale-2" {
		t.Fatalf("expected only stale-2 remaining, got %v", remIDs)
	}

	// 修复并 force 重跑：stale-2 清空，migration_pending 转为 false。
	failStale2.Store(false)
	out2 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/migrate?force=true", nil, 202)
	waitJobDone(t, admin, out2["job"].(map[string]any)["id"].(string))
	view2 := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if view2["migration_pending"] != false || view2["stale_records_count"] != float64(0) || len(view2["stale_records"].([]any)) != 0 {
		t.Fatalf("expected migration_pending=false after stale cleanup: %v", view2)
	}

	// 场景 B：已切一级域名的孤儿记录残留 StaleRecordIDs 时，也必须暴露 orphaned=true 并可通过 /migrate 清理。
	orphanID := gid + 99
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{
			orphanID: {
				GateID:         orphanID,
				GateName:       "Ghost",
				Hostname:       "edge-ghost-100.example.test",
				RecordID:       "cur-orphan",
				Type:           "A",
				IP:             "8.8.4.4",
				StaleRecordIDs: []string{"stale-orphan-1"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	viewOrphan := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if viewOrphan["migration_pending"] != true || viewOrphan["stale_records_count"] != float64(1) {
		t.Fatalf("expected orphaned first-level record stale_records_count=1: %v", viewOrphan)
	}
	orphanStaleItem := viewOrphan["stale_records"].([]any)[0].(map[string]any)
	if orphanStaleItem["orphaned"] != true {
		t.Fatalf("expected orphaned stale record item orphaned=true, got %v", orphanStaleItem)
	}
	outOrphan := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/migrate", nil, 202)
	waitJobDone(t, admin, outOrphan["job"].(map[string]any)["id"].(string))
	viewOrphanAfter := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if viewOrphanAfter["migration_pending"] != false || viewOrphanAfter["stale_records_count"] != float64(0) {
		t.Fatalf("expected orphaned stale record cleaned after migrate: %v", viewOrphanAfter)
	}

	mu.Lock()
	deletedCopy := slices.Clone(deleted)
	mu.Unlock()
	if !slices.Equal(deletedCopy, []string{"stale-1", "stale-2", "stale-orphan-1"}) {
		t.Fatalf("unexpected CF delete order/ids: %v", deletedCopy)
	}

	// 场景 C：跨托管记录存在重复 stale ID 时，stale_records_count 按去重后有效旧 ID 总数计数，并分别标记在役/孤儿 orphaned。
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled: true, Token: token, ZoneID: "test-zone", ZoneName: "example.test", Prefix: "edge",
		Records: map[int]cfManagedRecord{
			gid: {
				GateID:         gid,
				GateName:       "Alpha",
				Hostname:       "edge-alpha-1.example.test",
				RecordID:       "cur-1",
				Type:           "A",
				IP:             "8.8.8.8",
				StaleRecordIDs: []string{"stale-shared", "stale-a", "", "cur-1", "stale-a"},
			},
			orphanID: {
				GateID:         orphanID,
				GateName:       "Ghost",
				Hostname:       "edge-ghost-100.example.test",
				RecordID:       "cur-orphan",
				Type:           "A",
				IP:             "8.8.4.4",
				StaleRecordIDs: []string{"stale-shared", "stale-b", "cur-orphan"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	viewMixed := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	if viewMixed["stale_records_count"] != float64(3) {
		t.Fatalf("expected cross-record deduped stale_records_count=3, got %v", viewMixed)
	}
	mixedStale := viewMixed["stale_records"].([]any)
	if len(mixedStale) != 2 {
		t.Fatalf("expected 2 stale record groups, got %v", mixedStale)
	}
	orphanedByGate := map[float64]any{}
	for _, raw := range mixedStale {
		item := raw.(map[string]any)
		orphanedByGate[item["gate_id"].(float64)] = item["orphaned"]
	}
	if orphanedByGate[float64(gid)] != false || orphanedByGate[float64(orphanID)] != true {
		t.Fatalf("unexpected orphaned flags by gate_id: %v", orphanedByGate)
	}
}

func TestCloudflareVerifiedAtPreserveOnSaveAndClearOnChange(t *testing.T) {
	s, admin := newInstalledServer(t)
	var mu sync.Mutex
	failToken := "bad-token"
	records := map[string]cfRecord{}
	next := 0
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth := r.Header.Get("Authorization")
		if auth == "Bearer "+failToken {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": 10000, "message": "forbidden"}}})
			return
		}
		switch {
		case r.URL.Path == "/zones":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []cfZone{{ID: "zone-a", Name: "example.test"}}})
		case strings.HasPrefix(r.URL.Path, "/zones/"):
			rest := strings.TrimPrefix(r.URL.Path, "/zones/")
			parts := strings.SplitN(rest, "/", 2)
			zoneID := parts[0]
			if len(parts) == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": cfZone{ID: zoneID, Name: "example.test"}})
				return
			}
			subPath := strings.TrimPrefix(parts[1], "dns_records")
			var result any
			switch r.Method {
			case "GET":
				result = []cfRecord{}
			case "POST":
				var rec cfRecord
				_ = json.NewDecoder(r.Body).Decode(&rec)
				next++
				rec.ID = "rec-" + itoa(next)
				records[rec.ID] = rec
				result = rec
			case "DELETE":
				delete(records, strings.TrimPrefix(subPath, "/"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	path := "/api/v1/admin/settings/cloudflare"

	// 1. 先草稿测通 (token-a, zone-a)，再 PUT 保存相同凭据与 zone：verified_at 保留非空。
	draft := mustJSON(t, admin, "POST", path+"/test", map[string]any{"api_token": "token-a", "zone_id": "zone-a"}, 200)
	if draft["ok"] != true {
		t.Fatalf("draft test failed: %v", draft)
	}
	saved1 := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":          true,
		"api_token":        "token-a",
		"zone_id":          "zone-a",
		"zone_name":        "example.test",
		"subdomain_prefix": "edge1",
	}, 200)
	verified1, _ := saved1["verified_at"].(string)
	if verified1 == "" {
		t.Fatalf("expected verified_at preserved after draft test + save, got %v", saved1["verified_at"])
	}
	if _, err := time.Parse(time.RFC3339Nano, verified1); err != nil {
		t.Fatalf("invalid verified_at timestamp %q: %v", verified1, err)
	}

	// 2a. PUT 仅修改 enabled/subdomain_prefix（不传 api_token），verified_at 保持一致。
	saved2 := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":          false,
		"zone_id":          "zone-a",
		"zone_name":        "example.test",
		"subdomain_prefix": "edge2",
	}, 200)
	if saved2["verified_at"] != verified1 {
		t.Fatalf("expected verified_at kept on metadata-only edit, want %q got %v", verified1, saved2["verified_at"])
	}

	// 2b. PUT 重复传入完全相同的 api_token 与 zone_id，verified_at 仍保留。
	saved3 := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":          true,
		"api_token":        "token-a",
		"zone_id":          "zone-a",
		"zone_name":        "example.test",
		"subdomain_prefix": "edge2",
	}, 200)
	if saved3["verified_at"] != verified1 {
		t.Fatalf("expected verified_at kept on identical token save, want %q got %v", verified1, saved3["verified_at"])
	}

	// 3a. 仅修改 zone_id 为未测通的新 zone：verified_at 必须清空。
	clearedZone := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":          true,
		"zone_id":          "zone-b",
		"zone_name":        "example.test",
		"subdomain_prefix": "edge2",
	}, 200)
	if clearedZone["verified_at"] != nil {
		t.Fatalf("expected verified_at cleared on untested zone change, got %v", clearedZone["verified_at"])
	}

	// 重新对 (token-a, zone-b) 测通并保存，恢复 verified_at。
	mustJSON(t, admin, "POST", path+"/test", map[string]any{"api_token": "token-a", "zone_id": "zone-b"}, 200)
	restored := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":          true,
		"zone_id":          "zone-b",
		"zone_name":        "example.test",
		"subdomain_prefix": "edge2",
	}, 200)
	if restored["verified_at"] == nil {
		t.Fatalf("expected verified_at restored after re-test, got %v", restored)
	}

	// 3b. 仅修改 api_token 为未测通的新令牌：verified_at 必须清空。
	clearedToken := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":          true,
		"api_token":        "token-c",
		"zone_id":          "zone-b",
		"zone_name":        "example.test",
		"subdomain_prefix": "edge2",
	}, 200)
	if clearedToken["verified_at"] != nil {
		t.Fatalf("expected verified_at cleared on untested token change, got %v", clearedToken["verified_at"])
	}

	// 4. 草稿测通失败后再保存该失败凭据，verified_at 保持 nil；且覆盖原有已校验态。
	mustJSON(t, admin, "POST", path+"/test", map[string]any{"api_token": "token-a", "zone_id": "zone-b"}, 200)
	mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":   true,
		"api_token": "token-a",
		"zone_id":   "zone-b",
		"zone_name": "example.test",
	}, 200)
	if w := admin.do("POST", path+"/test", map[string]any{"api_token": failToken, "zone_id": "zone-b"}, nil); w.Code == 200 {
		t.Fatalf("expected failed draft test non-200, got %d %s", w.Code, w.Body.String())
	}
	failedSaved := mustJSON(t, admin, "PUT", path, map[string]any{
		"enabled":   true,
		"api_token": failToken,
		"zone_id":   "zone-b",
		"zone_name": "example.test",
	}, 200)
	if failedSaved["verified_at"] != nil {
		t.Fatalf("expected verified_at nil after failed draft test, got %v", failedSaved["verified_at"])
	}
	view := mustJSON(t, admin, "GET", path, nil, 200)
	if view["verified_at"] != nil {
		t.Fatalf("expected GET verified_at nil, got %v", view["verified_at"])
	}
}

func TestCloudflareOriginRulesSyncLifecycleAndPermissions(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()

	var rulesMu sync.Mutex
	var currentRules []map[string]any
	rulesetMissing := true
	force403 := false

	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/zones/zone-or/rulesets/phases/http_request_origin/entrypoint":
			rulesMu.Lock()
			defer rulesMu.Unlock()
			if force403 {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
				return
			}
			if r.Method == http.MethodGet {
				if rulesetMissing {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":20210,"message":"ruleset not found"}]}`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": true,
					"result": map[string]any{
						"id":    "rs-origin-1",
						"rules": currentRules,
					},
				})
				return
			}
			if r.Method == http.MethodPut {
				var body struct {
					Rules []map[string]any `json:"rules"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					w.WriteHeader(400)
					return
				}
				rulesetMissing = false
				currentRules = body.Rules
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": true,
					"result": map[string]any{
						"id":    "rs-origin-1",
						"rules": currentRules,
					},
				})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(cf.Close)
	s.cfAPIBase = cf.URL

	token, err := s.Crypto.Encrypt("cf-origin-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveCFAccount(ctx, cfAccount{
		Enabled:  true,
		Token:    token,
		ZoneID:   "zone-or",
		ZoneName: "example.test",
	}); err != nil {
		t.Fatal(err)
	}

	// 普通用户无权同步 Origin Rules
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "or-user@example.test", "password": "Passw0rd"}, 200)
	ordinary := login(t, s, "or-user@example.test", "Passw0rd")
	ordinary.router = admin.router
	mustJSON(t, ordinary, "POST", "/api/v1/admin/settings/cloudflare/origin-rules/sync", nil, 403)

	// 未同步前 origin_rules.status 必须为 unknown 且 count 为 nil
	initView := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)
	orInit := initView["origin_rules"].(map[string]any)
	if orInit["status"] != "unknown" || orInit["count"] != nil {
		t.Fatalf("expected unknown/nil origin_rules initially, got %v", orInit)
	}

	// 建立 CF 节点（端口 2053，cdn_host=n1.example.test）
	pool := s.Store.Ent.EdgePool.Create().SetName("or-pool").SaveX(ctx)
	cert := s.Store.Ent.Certificate.Create().SetName("n1-cert").SetDomain("n1.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(fg.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2053,
		"name":         "OR-N1",
		"skip_probe":   true,
		"edge_mode":    "edge+direct",
		"edge_pool_id": pool.ID,
		"settings":     map[string]any{"cdn_host": "n1.example.test", "ws_path": "/ws1"},
	}, 200)

	// 1. 首次 404 自动 PUT 创建 entrypoint ruleset
	sync1 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/origin-rules/sync", nil, 200)
	if sync1["ok"] != true || sync1["managed_rules"] != float64(1) {
		t.Fatalf("sync1 unexpected: %v", sync1)
	}
	if len(currentRules) != 1 || !strings.HasPrefix(currentRules[0]["ref"].(string), weirOriginRuleRefPrefix) {
		t.Fatalf("expected 1 weir-origin rule, got %+v", currentRules)
	}
	ap := currentRules[0]["action_parameters"].(map[string]any)["origin"].(map[string]any)
	if ap["port"] != float64(2053) || !strings.Contains(currentRules[0]["expression"].(string), "n1.example.test") {
		t.Fatalf("unexpected origin rule payload: %+v", currentRules[0])
	}

	// 2. 在 zone 已有用户自定义规则（含只读 version/last_updated 字段）和过期 weir-origin-* 规则时，完整保留用户规则
	rulesMu.Lock()
	currentRules = []map[string]any{
		{
			"id":           "custom-rule-1",
			"ref":          "user-custom-rule",
			"expression":   `(http.host eq "other.example.test")`,
			"action":       "route",
			"version":      "1",
			"last_updated": "2026-01-01T00:00:00Z",
			"enabled":      true,
		},
		{
			"id":         "stale-weir-1",
			"ref":        "weir-origin-deadbeef00001111",
			"expression": `(http.host eq "removed.example.test")`,
			"action":     "route",
		},
	}
	rulesMu.Unlock()

	sync2 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/origin-rules/sync", nil, 200)
	if sync2["preserved_custom"] != float64(1) || sync2["managed_rules"] != float64(1) {
		t.Fatalf("sync2 unexpected: %v", sync2)
	}
	if len(currentRules) != 2 || currentRules[0]["ref"] != "user-custom-rule" {
		t.Fatalf("expected user custom rule preserved, got %+v", currentRules)
	}
	if _, hasVer := currentRules[0]["version"]; hasVer {
		t.Fatalf("expected read-only version stripped from cloned user rule: %+v", currentRules[0])
	}

	// 3. 同域名冲突不同端口返回 409 cf_origin_rule_port_conflict
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":      int(fg.id),
		"preset":       "vless-ws-tls",
		"cert_id":      cert.ID,
		"port":         2083,
		"name":         "OR-N2-CONFLICT",
		"skip_probe":   true,
		"edge_mode":    "edge",
		"edge_pool_id": pool.ID,
		"settings":     map[string]any{"cdn_host": "n1.example.test", "ws_path": "/ws2"},
	}, 200)
	conflictOut := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/origin-rules/sync", nil, 409)
	if errMap(conflictOut)["code"] != "cf_origin_rule_port_conflict" {
		t.Fatalf("expected cf_origin_rule_port_conflict, got %v", conflictOut)
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/nodes/"+itoa(int(n2["id"].(float64))), nil, 204)

	// 4. Token 缺少权限返回 403 并落盘 permission_missing
	rulesMu.Lock()
	force403 = true
	rulesMu.Unlock()
	permOut := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/origin-rules/sync", nil, 403)
	if errMap(permOut)["code"] != "cf_origin_rules_permission_required" {
		t.Fatalf("expected cf_origin_rules_permission_required, got %v", permOut)
	}
	after403 := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)["origin_rules"].(map[string]any)
	if after403["status"] != "permission_missing" || after403["error"] == "" {
		t.Fatalf("expected permission_missing state, got %v", after403)
	}

	// 5. 停用节点后恢复同步：删除全部 weir-origin-* 规则但保留 user-custom-rule
	rulesMu.Lock()
	force403 = false
	rulesMu.Unlock()
	mustJSON(t, admin, "DELETE", "/api/v1/admin/nodes/"+itoa(int(n1["id"].(float64))), nil, 204)
	sync3 := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/origin-rules/sync", nil, 200)
	if sync3["managed_rules"] != float64(0) || sync3["preserved_custom"] != float64(1) {
		t.Fatalf("sync3 unexpected: %v", sync3)
	}
	if len(currentRules) != 1 || currentRules[0]["ref"] != "user-custom-rule" {
		t.Fatalf("expected only user custom rule remaining, got %+v", currentRules)
	}

	// 6. 变更 ZoneID 后重置陈旧 Origin Rules 状态，不能沿用旧 Zone 的已同步记录
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{
		"enabled":          true,
		"zone_id":          "zone-or-2",
		"zone_name":        "example.test",
		"subdomain_prefix": "",
	}, 200)
	afterZoneChange := mustJSON(t, admin, "GET", "/api/v1/admin/settings/cloudflare", nil, 200)["origin_rules"].(map[string]any)
	if afterZoneChange["status"] != "unknown" || afterZoneChange["count"] != nil || afterZoneChange["synced_at"] != nil || afterZoneChange["error"] != "" {
		t.Fatalf("expected origin_rules reset after zone change, got %v", afterZoneChange)
	}
}

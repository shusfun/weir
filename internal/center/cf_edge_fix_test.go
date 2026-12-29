package center

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

type failingCFRangesKV struct {
	store.KV
	getErr   atomic.Bool
	setCalls atomic.Int32
}

func (k *failingCFRangesKV) Get(ctx context.Context, key string) (string, bool, error) {
	if key == cfRangesKVKey && k.getErr.Load() {
		return "", false, errors.New("kv temp down")
	}
	return k.KV.Get(ctx, key)
}

func (k *failingCFRangesKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if key == cfRangesKVKey {
		k.setCalls.Add(1)
	}
	return k.KV.Set(ctx, key, value, ttl)
}

func TestCFRangesRefreshFailureKeepsExistingPrefixes(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	validPrefixes := []string{
		"192.0.2.0/24", "198.18.0.0/24", "198.18.1.0/24", "198.18.2.0/24", "198.18.3.0/24",
		"198.18.4.0/24", "198.18.5.0/24", "198.18.6.0/24", "198.18.7.0/24", "2001:db8:cf::/48",
	}
	var mode atomic.Int32
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":{"ipv4_cidrs":["192.0.2.0/24","198.18.0.0/24","198.18.1.0/24","198.18.2.0/24","198.18.3.0/24","198.18.4.0/24","198.18.5.0/24","198.18.6.0/24","198.18.7.0/24"],"ipv6_cidrs":["2001:db8:cf::/48"],"etag":"etag-v2"}}`))
	}))
	defer cfSrv.Close()
	s.cfAPIBase = cfSrv.URL

	baseKV := s.Store.KV
	wrapKV := &failingCFRangesKV{KV: baseKV}
	s.Store.KV = wrapKV

	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if err := s.writeCFRangesRecord(ctx, cfRangesRecord{
		Prefixes:  validPrefixes,
		Source:    cfRangesSourceRemote,
		ETag:      "etag-v1",
		FetchedAt: t0.Add(-7 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("read_error_skips_write_and_keeps_prefixes", func(t *testing.T) {
		mode.Store(0)
		wrapKV.setCalls.Store(0)
		wrapKV.getErr.Store(true)
		err := s.refreshCFRanges(ctx, t0)
		wrapKV.getErr.Store(false)
		if err == nil || !strings.Contains(err.Error(), "kv temp down") {
			t.Fatalf("expected kv temp down error, got %v", err)
		}
		if got := wrapKV.setCalls.Load(); got != 0 {
			t.Fatalf("expected 0 KV writes on temporary read error, got %d", got)
		}
		rec, ok, rErr := s.readCFRangesRecord(ctx)
		if rErr != nil || !ok || len(rec.Prefixes) != len(validPrefixes) {
			t.Fatalf("existing prefixes lost: ok=%v err=%v rec=%+v", ok, rErr, rec)
		}
	})

	t.Run("corrupt_json_fetch_fails_without_writing_empty_prefixes", func(t *testing.T) {
		mode.Store(0)
		if err := baseKV.Set(ctx, cfRangesKVKey, "{corrupt", 0); err != nil {
			t.Fatal(err)
		}
		wrapKV.setCalls.Store(0)
		if err := s.refreshCFRanges(ctx, t0); err == nil {
			t.Fatal("expected fetch error on 500")
		}
		if got := wrapKV.setCalls.Load(); got != 0 {
			t.Fatalf("expected 0 KV writes when record corrupt and fetch fails, got %d", got)
		}
	})

	t.Run("corrupt_json_fetch_succeeds_recovers", func(t *testing.T) {
		mode.Store(1)
		if err := s.refreshCFRanges(ctx, t0); err != nil {
			t.Fatalf("expected recovery on valid fetch, got %v", err)
		}
		rec, ok, err := s.readCFRangesRecord(ctx)
		if err != nil || !ok || len(rec.Prefixes) != len(validPrefixes) || rec.ETag != "etag-v2" {
			t.Fatalf("unexpected recovered record: ok=%v err=%v rec=%+v", ok, err, rec)
		}
	})
}

func TestHeartbeatReturns503WhenOriginReadFails(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://center.example.test")
	// 预加载缓存，以便各子用例只让目标 origin 读取穿透到数据库。
	if _, err := s.gateOriginChecked(t.Context()); err != nil {
		t.Fatal(err)
	}
	g := pairFakeGate(t, admin)

	var failSetting atomic.Bool
	s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if failSetting.Load() {
				return nil, errors.New("setting db down")
			}
			return next.Query(ctx, q)
		})
	}))

	send := func() (int, []byte) {
		hb := contracts.Heartbeat{
			Protocol: contracts.HeartbeatProtocol,
			Full:     true,
			Version:  buildinfo.Version,
			Arch:     "amd64",
			Center:   "https://center.example.test",
		}
		digest, err := contracts.HeartbeatDigest(hb)
		if err != nil {
			t.Fatal(err)
		}
		hb.Digest = digest
		return g.call("POST", "/api/v1/agent/heartbeat/v2", hb)
	}

	t.Run("gate_origin_read_error", func(t *testing.T) {
		s.gateOrigin.mu.Lock()
		s.gateOrigin.value, s.gateOrigin.loaded = "", false
		s.gateOrigin.mu.Unlock()
		failSetting.Store(true)
		code, body := send()
		failSetting.Store(false)
		if code != http.StatusServiceUnavailable || !strings.Contains(string(body), "heartbeat_unavailable") {
			t.Fatalf("expected 503 heartbeat_unavailable, got %d %s", code, string(body))
		}
	})

	t.Run("center_origin_read_error", func(t *testing.T) {
		if _, err := s.gateOriginChecked(t.Context()); err != nil {
			t.Fatal(err)
		}
		s.origin.Lock()
		s.origin.value, s.origin.loaded = "", false
		s.origin.Unlock()
		failSetting.Store(true)
		code, body := send()
		failSetting.Store(false)
		if code != http.StatusServiceUnavailable || !strings.Contains(string(body), "heartbeat_unavailable") {
			t.Fatalf("expected 503 heartbeat_unavailable, got %d %s", code, string(body))
		}
	})
}

func TestCFWAFUninstallEmptyRulesetIDProbeError(t *testing.T) {
	var mode atomic.Int32
	s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if strings.HasSuffix(r.URL.Path, "/entrypoint") {
			switch mode.Load() {
			case 0:
				writeCFJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "errors": []map[string]any{{"code": 9000, "message": "upstream 500"}}})
			case 1:
				writeCFJSON(w, http.StatusOK, map[string]any{"success": true, "result": map[string]any{}})
			case 2:
				writeCFJSON(w, http.StatusNotFound, map[string]any{"success": false, "errors": []map[string]any{{"code": 10003, "message": "not found"}}})
			}
			return
		}
		if writeCFDefaultProbe(w, r, "pro", "strict", false, "", nil) {
			return
		}
		t.Errorf("unexpected CF request: %s %s", r.Method, r.URL.Path)
		writeCFJSON(w, 500, map[string]any{"success": false})
	})

	seedWAF := func() {
		t.Helper()
		if err := s.saveCFCenterAccessStored(t.Context(), cfCenterAccessStored{
			cfCenterAccess: cfCenterAccess{
				WAF: &cfWAFSkipState{RulesetID: "", RuleID: "weir-rule-1"},
			},
			WAFStatus: "installed",
		}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("probe_500_keeps_local_state", func(t *testing.T) {
		seedWAF()
		mode.Store(0)
		out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "uninstall"}, http.StatusBadGateway)
		if errorObj(out)["code"] != "cloudflare_failed" {
			t.Fatalf("expected cloudflare_failed, got %v", out)
		}
		st, err := s.readCFCenterAccessStored(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if st.WAF == nil || st.WAF.RuleID != "weir-rule-1" || st.WAFStatus != "error" || st.WAFError == "" {
			t.Fatalf("expected local WAF state preserved with error, got %+v", st)
		}
	})

	t.Run("probe_200_without_id_keeps_local_state", func(t *testing.T) {
		seedWAF()
		mode.Store(1)
		mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "uninstall"}, http.StatusBadGateway)
		st, err := s.readCFCenterAccessStored(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if st.WAF == nil || st.WAF.RuleID != "weir-rule-1" || st.WAFStatus != "error" || st.WAFError == "" {
			t.Fatalf("expected local WAF state preserved on empty ruleset id, got %+v", st)
		}
	})

	t.Run("probe_404_clears_local_state", func(t *testing.T) {
		seedWAF()
		mode.Store(2)
		out := mustJSON(t, admin, "POST", "/api/v1/admin/settings/cloudflare/center-access/waf", map[string]any{"action": "uninstall"}, http.StatusOK)
		if out["waf"].(map[string]any)["status"] != "not_installed" {
			t.Fatalf("expected not_installed on 404 entrypoint, got %v", out["waf"])
		}
		st, err := s.readCFCenterAccessStored(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if st.WAF != nil || st.WAFStatus != "not_installed" {
			t.Fatalf("expected local WAF cleared on 404, got %+v", st)
		}
	})
}

func TestGateOriginSSRFRejected(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://center.example.test")

	for _, raw := range []string{"https://10.0.0.1", "https://192.168.1.1", "https://169.254.169.254"} {
		t.Run("api_"+raw, func(t *testing.T) {
			if reachableHTTPSOrigin(raw) {
				t.Fatalf("reachableHTTPSOrigin(%q) = true, want false", raw)
			}
			res := mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": raw}, http.StatusUnprocessableEntity)
			if errorObj(res)["code"] != "invalid_gate_origin" {
				t.Fatalf("PUT %q got %+v, want invalid_gate_origin", raw, res)
			}
			probeErr := defaultProbeGateOrigin(t.Context(), raw)
			if probeErr == nil || !strings.Contains(probeErr.Error(), "public_") {
				t.Fatalf("defaultProbeGateOrigin(%q) err = %v, want public_* rejection", raw, probeErr)
			}
		})
	}
}

func TestCFEdgeGateIPsSingleflightAndFailureRetention(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("203.0.113.55").SetStatus(gate.StatusActive).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	warm, ok := s.cachedGateIPs(ctx)
	if !ok || len(warm) != 1 || warm[0] != netip.MustParseAddr("203.0.113.55") {
		t.Fatalf("warm cachedGateIPs = %v (ok=%v)", warm, ok)
	}

	var queries atomic.Int32
	var blockQuery atomic.Bool
	var failQuery atomic.Bool
	s.Store.Ent.Gate.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			queries.Add(1)
			if blockQuery.Load() {
				time.Sleep(50 * time.Millisecond)
			}
			if failQuery.Load() {
				return nil, errors.New("db down")
			}
			return next.Query(ctx, q)
		})
	}))

	expire := func() {
		s.cfEdge.mu.Lock()
		s.cfEdge.gateAt = time.Now().Add(-cfEdgeGateIPsCacheTTL - time.Second)
		s.cfEdge.mu.Unlock()
	}

	t.Run("singleflight_coalesces_concurrent_refresh", func(t *testing.T) {
		expire()
		queries.Store(0)
		blockQuery.Store(true)
		var wg sync.WaitGroup
		for range 10 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, ok := s.cachedGateIPs(ctx)
				if !ok || len(got) != 1 || got[0] != netip.MustParseAddr("203.0.113.55") {
					t.Errorf("concurrent cachedGateIPs = %v (ok=%v)", got, ok)
				}
			}()
		}
		wg.Wait()
		blockQuery.Store(false)
		if got := queries.Load(); got != 1 {
			t.Fatalf("expected 1 coalesced gate DB query, got %d", got)
		}
	})

	t.Run("db_failure_retains_snapshot_and_backs_off", func(t *testing.T) {
		expire()
		queries.Store(0)
		failQuery.Store(true)
		for i := range 3 {
			got, ok := s.cachedGateIPs(ctx)
			if !ok || got == nil || len(got) != 1 || got[0] != netip.MustParseAddr("203.0.113.55") {
				t.Fatalf("call %d expected retained snapshot [203.0.113.55], got %v (ok=%v, nil=%v)", i, got, ok, got == nil)
			}
		}
		failQuery.Store(false)
		if got := queries.Load(); got != 1 {
			t.Fatalf("expected 1 DB query during backoff window, got %d", got)
		}
	})
}

func TestCFCenterPutAccountBlockedWhenActive(t *testing.T) {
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
			for _, body := range []map[string]any{
				{"enabled": true, "zone_id": "zone-other", "zone_name": "example.test"},
				{"enabled": true, "zone_id": "zone-center", "zone_name": "other.example.test"},
			} {
				out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", body, http.StatusConflict)
				e := errorObj(out)
				if e["code"] != "cf_center_access_active" || !strings.Contains(e["detail"].(string), "先关闭中心接入") {
					t.Fatalf("body=%v expected 409 cf_center_access_active with Chinese reason, got %v", body, out)
				}
			}
			// 同 zone 轮换 token 不应被误拦。
			mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{
				"enabled":   true,
				"api_token": "cf-token-rotated-1234567890",
				"zone_id":   "zone-center",
				"zone_name": "example.test",
			}, http.StatusOK)
		})
	}
}

type cfFixRecordingLocker struct {
	store.Locker
	mu    sync.Mutex
	names []string
}

func (l *cfFixRecordingLocker) Do(ctx context.Context, name string, fn func(context.Context) error) error {
	l.mu.Lock()
	l.names = append(l.names, name)
	l.mu.Unlock()
	return l.Locker.Do(ctx, name, fn)
}

func TestGateOriginPutUsesStoreLock(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.SetOriginForTest("https://center.example.test")
	s.hooks.probeGateOrigin = func(context.Context, string) error { return nil }
	rec := &cfFixRecordingLocker{Locker: s.Store.Lock}
	s.Store.Lock = rec

	mustJSON(t, admin, "PUT", "/api/v1/admin/gate-origin", map[string]any{"gate_origin": "https://gate.example.test"}, http.StatusOK)

	rec.mu.Lock()
	defer rec.mu.Unlock()
	found := false
	for _, n := range rec.names {
		if n == gateOriginSettingKey {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Store.Lock.Do(%q), recorded locks = %v", gateOriginSettingKey, rec.names)
	}
}

func TestACMEHTTP01NotBlockedByCFEdgeMiddleware(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, _ := newInstalledServer(t)
	s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
		return []string{"weir.example.test"}, nil
	}
	s.invalidateCFEdge()
	const token = "tok_0123456789abcdef"
	const keyAuth = "tok_0123456789abcdef.thumbprint"
	if err := s.Store.KV.Set(t.Context(), "acme-http01:"+token, "weir.example.test\n"+keyAuth, time.Minute); err != nil {
		t.Fatal(err)
	}
	router := s.Router()

	req := httptest.NewRequest(http.MethodGet, "http://weir.example.test"+acmeChallengePath+token, nil)
	req.Host = "weir.example.test"
	req.RemoteAddr = "127.0.0.1:41050"
	req.Header.Set("X-Forwarded-Proto", "http")
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != keyAuth {
		t.Fatalf("ACME HTTP-01 blocked: code=%d body=%q", w.Code, w.Body.String())
	}

	// 非 HTTP-01 路径仍应被 CF 源站白名单拦截。
	reqAPI := httptest.NewRequest(http.MethodGet, "https://weir.example.test/api/v1/ip", nil)
	reqAPI.Host = "weir.example.test"
	reqAPI.RemoteAddr = "127.0.0.1:41051"
	reqAPI.Header.Set("X-Forwarded-Proto", "https")
	reqAPI.Header.Set("X-Forwarded-For", "198.51.100.7")
	wAPI := httptest.NewRecorder()
	router.ServeHTTP(wAPI, reqAPI)
	if wAPI.Code != http.StatusForbidden || !strings.Contains(wAPI.Body.String(), "edge_origin_forbidden") {
		t.Fatalf("expected non-ACME request 403, got %d %s", wAPI.Code, wAPI.Body.String())
	}
}

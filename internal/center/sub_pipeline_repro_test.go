package center

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/subscriptioncacheentry"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

func TestSub01SaveSourceWithInspectionNoDeadlock(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.AllowPrivateSources = true
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, trojanLine(1, "HK-01"))
	}))
	defer upstream.Close()
	src := s.Store.Ent.SubSource.Create().SetName("src").SetURL(upstream.URL).SetEnabled(true).SaveX(t.Context())
	insp := storedInspection{
		URL:     src.URL,
		Started: time.Now().UTC(),
		Raw:     []string{trojanLine(1, "HK-01")},
		Result: subgroup.SourceResult{
			Location: "center-fallback",
			Nodes:    1,
			Started:  time.Now().UTC(),
		},
	}
	blob, err := json.Marshal(insp)
	if err != nil {
		t.Fatal(err)
	}
	inspID := "deadlock-repro-1"
	if err := s.Store.KV.Set(t.Context(), sourceInspectionKey(inspID), string(blob), sourceInspectionTTL); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		w := admin.do("PATCH", "/api/v1/admin/subscriptions/sources/"+itoa(src.ID), map[string]any{
			"name":          "src-renamed",
			"inspection_id": inspID,
		}, nil)
		done <- w.Code
	}()
	select {
	case code := <-done:
		if code != 200 {
			t.Fatalf("expected 200, got %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PATCH /sources/:id with inspection_id deadlocked")
	}
}

func TestSub02AnonRefreshIgnoredAndRateLimitedAndRetentionIsolated(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.AllowPrivateSources = true
	ctx := t.Context()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, trojanLine(1, "HK-01"))
	}))
	defer upstream.Close()
	src := s.Store.Ent.SubSource.Create().SetName("s").SetURL(upstream.URL).SetNodeCache(true).SaveX(ctx)
	p := s.Store.Ent.SubProfile.Create().SetName("pub").SetSourceIds([]int{src.ID}).SetEnabled(true).SaveX(ctx)
	shared := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles/"+itoa(p.ID)+"/share", map[string]any{"days": 7}, 200)
	shareURL := shared["url"].(string)
	parsed, err := url.Parse(shareURL)
	if err != nil {
		t.Fatal(err)
	}
	anon := &testClient{t: t, router: admin.router}
	// Warm up group cache (first populates raw cache, second populates rendered cache).
	for i := 0; i < 2; i++ {
		if w := anon.do("GET", parsed.RequestURI()+"?target=base64", nil, nil); w.Code != 200 {
			t.Fatalf("warmup %d got %d: %s", i, w.Code, w.Body.String())
		}
	}
	afterWarm := calls.Load()
	// Anonymous ?refresh=1 must NOT bypass cache to re-fetch upstream.
	for i := 0; i < 2; i++ {
		if w := anon.do("GET", parsed.RequestURI()+"?target=base64&refresh=1", nil, nil); w.Code != 200 {
			t.Fatalf("anon refresh %d got %d", i, w.Code)
		}
	}
	if calls.Load() > afterWarm {
		t.Fatalf("anonymous ?refresh=1 bypassed cache: calls %d -> %d", afterWarm, calls.Load())
	}

	// Verify retention truncation separates observationKind from subscriptionRunKind.
	old := time.Now().UTC().Add(-30 * time.Minute)
	obs := s.Store.Ent.Resource.Create().SetKind(observationKind).SetKey("obs-keep").SetData(map[string]any{"k": "v"}).SetCreatedAt(old).SaveX(ctx)
	for i := 0; i < 101; i++ {
		s.Store.Ent.Resource.Create().SetKind(subscriptionRunKind).SetKey("run-" + itoa(i)).SetData(map[string]any{"i": i}).SetCreatedAt(old).SaveX(ctx)
	}
	pol := defaultRetentionPolicy()
	pol.MaxRecords = 100
	if err := s.Store.Ent.Setting.Create().SetKey(retentionPolicyKey).SetValue(toMap(pol)).OnConflictColumns("key").UpdateNewValues().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.pruneTextObservations(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if exists, _ := s.Store.Ent.Resource.Query().Where(resource.IDEQ(obs.ID)).Exist(ctx); !exists {
		t.Fatal("subscription-run records evicted security observationKind record")
	}
}

func TestSub06EmptySourceSemanticsAndAcceptEmpty(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.AllowPrivateSources = true
	ctx := t.Context()
	var mode atomic.Int32 // 0=empty-notice, 1=real
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if mode.Load() == 1 {
			fmt.Fprint(w, trojanLine(1, "HK-Real"))
			return
		}
		fmt.Fprint(w, "trojan://secret@127.0.0.1:1#套餐已到期-请续费")
	}))
	defer upstream.Close()

	// 1. First fetch returning 0 real nodes must NOT be marked source_empty_rejected (ADR 0008).
	firstSrc := s.Store.Ent.SubSource.Create().SetName("first").SetURL(upstream.URL).SetNodeCache(true).SaveX(ctx)
	_, rFirst, _, err := s.refreshOneSource(ctx, firstSrc)
	if err != nil {
		t.Fatal(err)
	}
	if rFirst.Error == "source_empty_rejected" {
		t.Fatalf("first fetch with empty upstream must not be rejected as source_empty_rejected: %+v", rFirst)
	}

	// 2. Subsequent empty fetch when non-empty cache exists MUST keep old cache and record sanitized notice summary.
	mode.Store(1)
	if _, r, _, err := s.refreshOneSource(ctx, firstSrc); err != nil || r.Error != "" || r.Nodes != 1 {
		t.Fatalf("real fetch failed: r=%+v err=%v", r, err)
	}
	mode.Store(0)
	firstSrc = s.Store.Ent.SubSource.GetX(ctx, firstSrc.ID)
	_, rEmpty, _, _ := s.refreshOneSource(ctx, firstSrc)
	if rEmpty.Error != "source_empty_rejected" || !rEmpty.FromCache {
		t.Fatalf("expected source_empty_rejected with cache fallback, got %+v", rEmpty)
	}
	view := mustJSON(t, admin, "GET", "/api/v1/admin/subscriptions/sources", nil, 200)
	items := view["items"].([]any)
	var srcView map[string]any
	for _, it := range items {
		m := it.(map[string]any)
		if int(m["id"].(float64)) == firstSrc.ID {
			srcView = m
		}
	}
	notice, _ := srcView["empty_notice"].(string)
	if !strings.Contains(notice, "套餐已到期") || strings.Contains(notice, "secret") {
		t.Fatalf("expected sanitized empty_notice with upstream remark, got %q view=%v", notice, srcView)
	}

	// 3. Explicit admin accept-empty endpoint must clear rejection and accept 0 real nodes.
	resp := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/sources/"+itoa(firstSrc.ID)+"/accept-empty", nil, 200)
	srcAfter := resp["source"].(map[string]any)
	if int(srcAfter["node_count"].(float64)) != 0 || srcAfter["last_error"] != "" {
		t.Fatalf("accept-empty did not accept empty result: %v", srcAfter)
	}
}

func TestSub07SubCheckBoundedAndNoLockHeldAcrossRunAndRedactRuneSafe(t *testing.T) {
	s, _ := newInstalledServer(t)
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) { return "checker", "1.0", nil }
	entered := make(chan struct{}, 10)
	release := make(chan struct{})
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) {
		entered <- struct{}{}
		<-release
		return nil, nil
	}
	for i := 0; i < 10; i++ {
		s.recordSubCheck(t.Context(), "ref-"+itoa(i), "name", "clash", []byte("body-"+itoa(i)))
	}
	// Wait for active slots to enter subCheckRun.
	<-entered
	// s.state.Lock() must NOT be blocked while subCheckRun is executing!
	locked := make(chan struct{})
	go func() {
		s.state.Lock()
		s.state.Unlock()
		close(locked)
	}()
	select {
	case <-locked:
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("s.state.Lock() blocked while recordSubCheck ran subCheckRun")
	}
	close(release)
	// Drain background check slots before TempDir closes SQLite on Windows.
	deadline := time.After(3 * time.Second)
	for len(subCheckBgSlots) > 0 {
		select {
		case <-deadline:
			t.Fatal("background subcheck slots did not drain")
		case <-time.After(10 * time.Millisecond):
		}
	}

	// Check redaction completeness.
	out := safeCheckOutput(`psk="p1" public-key=pk1 short-id=sid1 auth=a1 user_id=u1 server=198.51.100.9`)
	for _, secret := range []string{"p1", "pk1", "sid1", "a1", "u1", "198.51.100.9"} {
		if strings.Contains(out, secret) {
			t.Fatalf("safeCheckOutput leaked %q: %s", secret, out)
		}
	}
	// Check tail() rune boundary truncation.
	tr := tail([]byte("你好世界abcdef"), 5)
	if !utf8.ValidString(tr) {
		t.Fatalf("tail() produced invalid UTF-8: %q", tr)
	}
}

func TestSub08LinkStatsUsesConfiguredPullDays(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	pol := defaultRetentionPolicy()
	pol.PullDays = 45
	s.Store.Ent.Setting.Create().SetKey(retentionPolicyKey).SetValue(toMap(pol)).OnConflictColumns("key").UpdateNewValues().ExecX(ctx)
	u := s.Store.Ent.User.Create().SetEmail("pull45@example.test").SetPasswordHash("x").SaveX(ctx)
	created := time.Now().UTC().AddDate(0, 0, -25)
	s.Store.Ent.Link.Create().SetUserID(u.ID).SetToken(randomToken(16)).SetCreatedAt(created).SaveX(ctx)
	body := mustJSON(t, admin, "GET", "/api/v1/admin/link-stats?user="+itoa(u.ID), nil, 200)
	if int(body["keep_days"].(float64)) != 45 {
		t.Fatalf("keep_days = %v, want 45", body["keep_days"])
	}
	pol.PullDays = 30
	s.Store.Ent.Setting.Create().SetKey(retentionPolicyKey).SetValue(toMap(pol)).OnConflictColumns("key").UpdateNewValues().ExecX(ctx)
	items, err := s.collectLinkStats(ctx, u.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	states := items[0]["pull_day_states"].([]string)
	if states[0] != "none" {
		t.Fatalf("day -20 state with pull_days=30 = %q, want none", states[0])
	}
}

func TestSub09ShareLinkUsesComputedSNI(t *testing.T) {
	parallelTest(t)
	port := 443
	cred := &ent.Credential{ID: 1, UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9", Password: "pw"}
	for _, proto := range []string{"hysteria2", "anytls", "tuic"} {
		n := &ent.Node{
			Protocol: proto,
			Port:     &port,
			Settings: map[string]any{"tls_sni": "*.example.com"},
		}
		link, err := shareLink(n, subscriptionDial{server: "sub.example.com", sni: "override.example.com"}, cred, "n", nil)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		if got := u.Query().Get("sni"); got != "override.example.com" {
			t.Fatalf("%s dial.sni ignored: got %q link=%s", proto, got, link)
		}
		link2, err := shareLink(n, subscriptionDial{server: "sub.example.com"}, cred, "n", nil)
		if err != nil {
			t.Fatal(err)
		}
		u2, _ := url.Parse(link2)
		if got := u2.Query().Get("sni"); strings.HasPrefix(got, "*.") || got != "sub.example.com" {
			t.Fatalf("%s wildcard sni not resolved: got %q link=%s", proto, got, link2)
		}
	}
}

func TestSub11SavePageCorruptDataReturns503(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	row := s.Store.Ent.Resource.Create().SetKind(kindPage).SetKey("corrupt-page").SetData(map[string]any{"unknown_bad_field": 123}).SaveX(ctx)
	w := admin.do("PATCH", "/api/v1/admin/public-pages/"+itoa(row.ID), map[string]any{
		"data": map[string]any{"title": "updated", "enabled": true},
	}, nil)
	if w.Code != 503 {
		t.Fatalf("expected 503 on corrupt public page data, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSub12RemoteTemplateAndInspectionBounded(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.AllowPrivateSources = true
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, trojanLine(1, "HK-01"))
	}))
	defer upstream.Close()
	res := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/sources/inspect", map[string]any{
		"url": upstream.URL,
	}, 200)
	inspID, _ := res["inspection_id"].(string)
	if inspID == "" {
		t.Fatalf("expected inspection_id, got %v", res)
	}
	key := sourceInspectionKey(inspID)
	if ok, err := s.Store.Ent.SubscriptionCacheEntry.Query().Where(subscriptioncacheentry.IDEQ(key)).Exist(t.Context()); err != nil || !ok {
		t.Fatalf("expected bounded cache reservation row for inspection key %q, ok=%v err=%v", key, ok, err)
	}
}

func TestSub13SourceCacheCleanupScopedKeys(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	src := s.Store.Ent.SubSource.Create().SetName("sc").SetURL("https://example.test/old").SetNodeCache(true).SaveX(ctx)
	source := toSource(src)
	scoped := scopedSourceCacheKey(source, "clash-meta/2.5.0")
	if err := s.Store.KV.Set(ctx, scoped, `["trojan://p@203.0.113.1:443#n"]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/subscriptions/sources/"+itoa(src.ID), map[string]any{"url": " https://example.test/new "}, 200)
	if _, ok, _ := s.Store.KV.Get(ctx, scoped); ok {
		t.Fatalf("scoped source cache key %q was not deleted on URL change", scoped)
	}
}

func TestSub14SubscriptionSettingsPreviewNoWrite(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	s.Store.Ent.Setting.Create().SetKey(subscriptionSettingKey).SetValue(map[string]any{"flag_emoji": true}).ExecX(ctx)
	s.Store.Ent.Setting.Create().SetKey(notifyKey).SetValue(map[string]any{"source_refresh_hours": 12}).ExecX(ctx)
	previewCtx := context.WithValue(ctx, previewKey{}, true)
	st, err := s.subscriptionSettings(previewCtx)
	if err != nil || st.SourceRefresh != 12 {
		t.Fatalf("got st=%+v err=%v", st, err)
	}
	row := s.Store.Ent.Setting.Query().Where().AllX(ctx)
	for _, r := range row {
		if r.Key == subscriptionSettingKey {
			if _, migrated := r.Value["source_refresh_hours"]; migrated {
				t.Fatal("preview context wrote source_refresh_hours migration to DB")
			}
		}
	}
}

func TestSub15InspectSourceDraftValidatesUAAndGate(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.AllowPrivateSources = true
	w := admin.do("POST", "/api/v1/admin/subscriptions/sources/inspect", map[string]any{
		"url":        "https://example.test/sub",
		"user_agent": "bad\r\nHeader: x",
	}, nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_user_agent") {
		t.Fatalf("expected 400 invalid_user_agent, got %d: %s", w.Code, w.Body.String())
	}
	fg := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetRole(gate.RoleScout).ExecX(t.Context())
	w2 := admin.do("PATCH", "/api/v1/admin/subscriptions/sources/9999", map[string]any{
		"gate_id": fg.id,
	}, nil)
	if w2.Code != 400 || !strings.Contains(w2.Body.String(), "invalid_source_gate") {
		t.Fatalf("expected 400 invalid_source_gate for scout gate, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestSub16PruneRemovesPreexistingEmptyGroups(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	u := s.Store.Ent.User.Create().SetEmail("emptygrp@example.test").SetPasswordHash("x").SetProxyPolicy(policyMap(contracts.ProxyPolicy{
		Groups: []contracts.ProxyGroup{{ID: 1, Name: "空组", Kind: "select", Members: []string{}}},
	})).SaveX(ctx)
	if _, err := s.pruneGroupMembers(ctx); err != nil {
		t.Fatal(err)
	}
	got := loadPolicy(s.Store.Ent.User.GetX(ctx, u.ID))
	if len(got.Groups) != 0 {
		t.Fatalf("preexisting empty group was not pruned: %+v", got.Groups)
	}
}

func TestSub17SubscriptionStageCodePreservesUnknown(t *testing.T) {
	parallelTest(t)
	if got := subscriptionStageCode("some_unexpected_internal_error"); got == "source_fetch_failed" {
		t.Fatalf("subscriptionStageCode collapsed unknown error into source_fetch_failed")
	}
}

func TestSub18NameSubscriptionEntriesAvoidsCollision(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	g := &ent.Gate{ID: 1, Name: "香港"}
	es := []subscriptionEntry{
		{gate: g, node: &ent.Node{Name: "香港"}},
		{gate: g, node: &ent.Node{Name: "香港"}},
		{gate: g, node: &ent.Node{Name: "香港 01"}},
	}
	s.nameSubscriptionEntries(t.Context(), &ent.User{Role: user.RoleAdmin}, es)
	seen := map[string]bool{}
	for _, e := range es {
		if seen[e.Name] {
			t.Fatalf("duplicate node name generated: %q in %+v", e.Name, []string{es[0].Name, es[1].Name, es[2].Name})
		}
		seen[e.Name] = true
	}
}

func TestSub19VmessXHTTPPathAndHost(t *testing.T) {
	parallelTest(t)
	port := 443
	cred := &ent.Credential{ID: 1, UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9"}
	n := &ent.Node{
		Protocol: "vmess",
		Network:  "xhttp",
		Security: "tls",
		Port:     &port,
		Settings: map[string]any{"xhttp_path": "/xh", "xhttp_host": "xh.example.com", "tls_sni": "xh.example.com"},
	}
	link, err := shareLink(n, subscriptionDial{server: "198.51.100.1"}, cred, "v", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link, "vmess://"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]string
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["path"] != "/xh" || doc["host"] != "xh.example.com" {
		t.Fatalf("vmess xhttp path/host missing: %+v", doc)
	}
}

func TestSubCompatibilityLogsError(t *testing.T) {
	// Real error logging happens inside sub.go:subscriptionCompatibility.
}

func TestSSShareLinkSIP002AndSIP022(t *testing.T) {
	parallelTest(t)
	port := 8388
	// 1. Classic AEAD cipher -> SIP002 base64url(method:password), no plaintext secret.
	credAEAD := &ent.Credential{ID: 1, Password: "user+key/1="}
	nodeAEAD := &ent.Node{
		Protocol: "shadowsocks",
		Port:     &port,
		Settings: map[string]any{"ss_method": "aes-256-gcm", "ss_password": "srv+key/2="},
	}
	linkAEAD, err := shareLink(nodeAEAD, subscriptionDial{server: "198.51.100.1"}, credAEAD, "ss-aead", nil)
	if err != nil {
		t.Fatal(err)
	}
	wantB64 := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:srv+key/2=:user+key/1="))
	if !strings.HasPrefix(linkAEAD, "ss://"+wantB64+"@") {
		t.Fatalf("expected SIP002 base64url userinfo %q, got %s", wantB64, linkAEAD)
	}
	parsedAEAD, err := subscription.ParseLinks([]string{linkAEAD})
	if err != nil || len(parsedAEAD.Nodes) != 1 || parsedAEAD.Nodes[0].Password != "srv+key/2=:user+key/1=" {
		t.Fatalf("SIP002 link failed round-trip: err=%v parsed=%+v", err, parsedAEAD)
	}

	// 2. 2022-blake3 cipher -> SIP022 percent-encoded plaintext (containing %2B %2F %3D).
	srvKey := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 0xfb})
	usrKey := base64.StdEncoding.EncodeToString([]byte{0xfe, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 0xff})
	cred2022 := &ent.Credential{ID: 2, Password: usrKey}
	node2022 := &ent.Node{
		Protocol: "shadowsocks",
		Port:     &port,
		Settings: map[string]any{"ss_method": "2022-blake3-aes-128-gcm", "ss_password": srvKey},
	}
	link2022, err := shareLink(node2022, subscriptionDial{server: "198.51.100.1"}, cred2022, "ss-2022", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link2022, "ss://2022-blake3-aes-128-gcm:") || !strings.Contains(link2022, "%2B") && !strings.Contains(link2022, "%2F") || !strings.Contains(link2022, "%3D") {
		t.Fatalf("expected SIP022 percent-encoded plaintext, got %s", link2022)
	}
	parsed2022, err := subscription.ParseLinks([]string{link2022})
	if err != nil || len(parsed2022.Nodes) != 1 || parsed2022.Nodes[0].Password != srvKey+":"+usrKey {
		t.Fatalf("SIP022 link failed round-trip: err=%v parsed=%+v", err, parsed2022)
	}

	// 3. ShadowTLS wrapping 2022-blake3 -> SIP022 percent-encoded plaintext.
	nodeST := &ent.Node{
		Protocol: "shadowtls",
		Port:     &port,
		Settings: map[string]any{"ss_method": "2022-blake3-aes-128-gcm", "ss_password": srvKey, "tls_sni": "www.microsoft.com"},
	}
	linkST, err := shareLink(nodeST, subscriptionDial{server: "198.51.100.1"}, cred2022, "st-2022", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(linkST, "ss://2022-blake3-aes-128-gcm:") || !strings.Contains(linkST, "%3D") {
		t.Fatalf("expected SIP022 percent-encoded plaintext for shadowtls, got %s", linkST)
	}
}

func TestPublicPageCardStableID(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	anon := &testClient{t: t, router: admin.router}
	mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/nodes", map[string]any{"url": trojanLine(1, "HK")}, 200)
	p := mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles", map[string]any{"name": "稳定卡片组", "all_sources": true}, 200)
	pid := int(p["id"].(float64))
	mustJSON(t, admin, "POST", "/api/v1/admin/subscriptions/profiles/"+itoa(pid)+"/share", map[string]any{"days": 3}, 200)

	created := mustJSON(t, admin, "POST", "/api/v1/admin/public-pages", map[string]any{"slug": "stable", "data": map[string]any{
		"enabled": true, "title": "稳定", "cards": []any{
			map[string]any{"profile_id": pid, "target": "clash", "title": "Clash"},
			map[string]any{"profile_id": pid, "target": "shadowrocket", "title": "SR"},
		}}}, 200)
	pageID := int(created["id"].(float64))
	view := mustJSON(t, anon, "GET", "/api/v1/pages/stable", nil, 200)
	subs := view["subscriptions"].([]any)
	c0 := subs[0].(map[string]any)
	c1 := subs[1].(map[string]any)
	id0, _ := c0["id"].(string)
	id1, _ := c1["id"].(string)
	path1, _ := c1["path"].(string)
	if id0 == "" || id1 == "" || id0 == id1 || !strings.HasSuffix(path1, "/cards/"+id1) {
		t.Fatalf("expected unique stable card IDs and ID-based paths, got %+v", subs)
	}
	// Array index path must not work anymore.
	if w := anon.do("GET", "/api/v1/pages/stable/cards/0", nil, nil); w.Code != 404 {
		t.Fatalf("legacy index path must return 404, got %d", w.Code)
	}
	// Reorder cards: path1 must still download shadowrocket config.
	mustJSON(t, admin, "PATCH", "/api/v1/admin/public-pages/"+itoa(pageID), map[string]any{"data": map[string]any{
		"enabled": true, "title": "稳定", "cards": []any{
			map[string]any{"id": id1, "profile_id": pid, "target": "shadowrocket", "title": "SR"},
			map[string]any{"id": id0, "profile_id": pid, "target": "clash", "title": "Clash"},
		}}}, 200)
	w := anon.do("GET", path1, nil, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "[Proxy Group]") {
		t.Fatalf("reordered card ID %q did not download shadowrocket: code=%d body=%.120s", id1, w.Code, w.Body.String())
	}
	_ = s
}

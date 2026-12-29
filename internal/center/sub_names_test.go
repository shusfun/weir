package center

import (
	"fmt"
	"hash/fnv"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestSubscriptionPlacesAndCandidateNames(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		country string
		lon     float64
		known   bool
		want    string
	}{
		{"US", -104.01, true, "美西"}, {"US", -104, true, "美中"}, {"US", -87, true, "美中"}, {"US", -86.99, true, "美东"},
		{"hk", 0, true, "香港"}, {"ZZ", 0, true, "ZZ"}, {"JP", 0, false, "地区未知"}, {"", 0, true, "地区未知"},
	} {
		if got := subscriptionPlace(geoPlace{Known: tc.known, Location: geoip.Location{Country: tc.country, Lon: tc.lon}}); got != tc.want {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

func TestSubscriptionNameFallbacksAndOrder(t *testing.T) {
	parallelTest(t)
	s, _, g := setupGate(t)
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "US", Lon: -120}, "203.0.113.2": {Country: "JP"}}
	gate := &ent.Gate{ID: int(g.id), PublicHost: "203.0.113.1"}
	es := []subscriptionEntry{
		{gate: gate, exit: &ent.Exit{Kind: "freedom"}},
		{gate: gate, exit: &ent.Exit{Kind: "freedom"}},
		{Entry: Entry{Chained: true}, gate: gate, exit: &ent.Exit{Kind: "socks5", Remark: "备注", Address: "203.0.113.2"}, chain: &ent.Chain{Name: "手动名"}},
		{Entry: Entry{Chained: true}, gate: gate, exit: &ent.Exit{Kind: "socks5", Remark: "203.0.113.1", Address: "203.0.113.2"}, chain: &ent.Chain{Name: "手动名"}},
		{Entry: Entry{Chained: true}, gate: gate, exit: &ent.Exit{Kind: "socks5", Remark: "proxy.example:1080", Address: "203.0.113.2"}, chain: &ent.Chain{Name: "203.0.113.3"}},
		{Entry: Entry{Chained: true}, gate: gate, exit: &ent.Exit{Kind: "socks5", Address: "203.0.113.3", PolicyType: "vless"}, chain: &ent.Chain{Name: "不应使用"}},
	}
	s.nameSubscriptionEntries(t.Context(), &ent.User{Role: user.RoleAdmin}, es)
	want := []string{"🇺🇸 美西 01", "🇺🇸 美西 02", "地区未知 · 备注", "地区未知 · 203.0.113.1", "地区未知 · proxy.example:1080", "地区未知"}
	for i, e := range es {
		if e.Name != want[i] {
			t.Errorf("entry %d = %q want %q", i, e.Name, want[i])
		}
	}
}

func TestChainedNamesIncludeEntryGate(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	exit := &ent.Exit{Kind: "socks5", Remark: "落地", Address: "203.0.113.2"}
	es := []subscriptionEntry{
		{Entry: Entry{Chained: true}, gate: &ent.Gate{ID: 1, Name: "东京"}, exit: exit},
		{Entry: Entry{Chained: true}, gate: &ent.Gate{ID: 2, Name: "洛杉矶"}, exit: exit},
		{gate: &ent.Gate{ID: 1, Name: "东京"}, node: &ent.Node{Name: "直连节点"}, exit: &ent.Exit{Kind: "freedom"}},
	}
	s.nameSubscriptionEntries(t.Context(), &ent.User{Role: user.RoleAdmin}, es)
	want := []string{"地区未知 · 东京 → 落地", "地区未知 · 洛杉矶 → 落地", "地区未知 · 直连节点"}
	for i, e := range es {
		if e.Name != want[i] {
			t.Errorf("entry %d = %q want %q", i, e.Name, want[i])
		}
	}
}

func TestSubscriptionInfoLinksUseRemainingAndEffectiveExpiry(t *testing.T) {
	parallelTest(t)
	userEnd := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	linkEnd := userEnd.Add(-24 * time.Hour)
	u := &ent.User{Quota: 1 << 30, Used: 2 << 30, ExpiresAt: &userEnd}
	l := &ent.Link{EndsAt: &linkEnd}
	links := subscriptionInfoLinks(u, l)
	for i, want := range []string{"剩余 0.0 GB", "到期 2026-11-30"} {
		v, err := url.Parse(links[i])
		if err != nil || v.Fragment != want || v.Host != "127.0.0.1:1" || v.User.String() != "weir-info" || v.RawQuery != "security=none&type=tcp" {
			t.Fatalf("info %d: %v %v", i, v, err)
		}
	}
	l.EndsAt = &userEnd
	u.Quota = 0
	u.Unlimited = true
	u.ExpiresAt = nil
	l.EndsAt = nil
	if v := strings.Join(subscriptionInfoLinks(u, l), "\n"); !strings.Contains(v, url.PathEscape("剩余 不限")) || !strings.Contains(v, url.PathEscape("到期 长期有效")) {
		t.Fatal(v)
	}
}

func TestSubscriptionTransportTagsForDefaultDirectNodeNames(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	ctx := t.Context()
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "HK"}, "203.0.113.2": {Country: "JP"}}
	hk := &ent.Gate{ID: 1, Name: "港线", PublicHost: "203.0.113.1"}
	jp := &ent.Gate{ID: 2, Name: "日线", PublicHost: "203.0.113.2"}
	preset, ok, pErr := s.findPresetByID(ctx, "vless-reality")
	if pErr != nil || !ok {
		t.Fatalf("missing REALITY preset: ok=%v err=%v", ok, pErr)
	}
	base := &ent.Node{ID: 1, Name: hk.Name + " " + preset.Name, Preset: preset.ID, Protocol: "vless", Security: "reality"}
	hkWS := &ent.Node{ID: 2, Name: " 港线 ", Protocol: "vmess", Network: "ws"}
	hkCustom := &ent.Node{ID: 3, Name: "手动命名", Protocol: "trojan", Network: "grpc"}
	jpXHTTP := &ent.Node{ID: 4, Protocol: "vless", Network: "xhttp"}
	jpClone := *jpXHTTP
	es := []subscriptionEntry{
		{gate: hk, node: base},
		{gate: hk, node: hkWS, exit: &ent.Exit{Kind: "freedom"}, candidate: &ent.EdgeCandidate{Label: "入口甲"}},
		{gate: hk, node: hkCustom},
		{gate: hk, node: hkWS, chain: &ent.Chain{}, exit: &ent.Exit{Kind: "freedom"}},
		{gate: jp, node: jpXHTTP},
		{gate: jp, node: &jpClone, candidate: &ent.EdgeCandidate{Label: "入口乙"}},
		{gate: jp, node: jpXHTTP, candidate: &ent.EdgeCandidate{Label: "入口丙"}},
	}
	assertNames := func(es []subscriptionEntry, want []string) {
		t.Helper()
		s.nameSubscriptionEntries(ctx, &ent.User{Role: user.RoleAdmin}, es)
		got := make([]string, 0, len(es))
		for _, e := range es {
			got = append(got, e.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("names = %q, want %q", got, want)
		}
	}
	assertNames(es, []string{
		"🇭🇰 香港 · 港线 01", "🇭🇰 香港 · 港线 · VMess-WS · 入口甲", "🇭🇰 香港 · 手动命名", "🇭🇰 香港 · 港线 02",
		"🇯🇵 日本 · 日线", "🇯🇵 日本 · 日线 · 入口乙", "🇯🇵 日本 · 日线 · 入口丙",
	})
	a := &ent.Node{Protocol: "vless", Network: "grpc"}
	b := &ent.Node{Protocol: "vless", Network: "grpc"}
	assertNames([]subscriptionEntry{{gate: hk, node: a}, {gate: hk, node: a, candidate: &ent.EdgeCandidate{Label: "备用"}}, {gate: hk, node: b}},
		[]string{"🇭🇰 香港 · 港线", "🇭🇰 香港 · 港线 · 备用", "🇭🇰 香港 · 港线 · gRPC"})
	assertNames([]subscriptionEntry{{gate: hk, node: a}, {gate: hk, node: hkCustom}, {gate: hk, node: b, chain: &ent.Chain{}}},
		[]string{"🇭🇰 香港 · 港线 01", "🇭🇰 香港 · 手动命名", "🇭🇰 香港 · 港线 02"})
}

func TestDisplaySummaryShortTransportTags(t *testing.T) {
	parallelTest(t)
	if nodeShortTransportTag(nil) != "" {
		t.Fatal("nil node must have no transport tag")
	}
	for _, tc := range []struct{ protocol, network, security, tag string }{
		{"vless", "grpc", "reality", "REALITY"},
		{"hysteria2", "", "", "Hy2"}, {"tuic", "", "", "TUIC"}, {"anytls", "", "", "AnyTLS"},
		{"shadowtls", "", "", "ShadowTLS"}, {"wireguard", "", "", "WG"}, {"shadowsocks", "", "", "SS2022"},
		{"socks", "", "", "SOCKS5"}, {"http", "", "", "HTTP"},
		{"vmess", "ws", "", "VMess-WS"}, {"trojan", "ws", "", "Trojan-WS"}, {"trojan", "grpc", "", "Trojan-gRPC"},
		{"vless", "xhttp", "", "XHTTP"}, {"vless", "grpc", "", "gRPC"}, {"vless", "ws", "", "WS"},
		{"trojan", "tcp", "", "Trojan"}, {"vless", "tcp", "", "VLESS"}, {"vmess", "tcp", "", "VMess"}, {"", "", "", ""},
	} {
		if got := nodeShortTransportTag(&ent.Node{Protocol: tc.protocol, Network: tc.network, Security: tc.security}); got != tc.tag {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}

func TestSelectEdgeCandidatesShadowExploreOnlyAndMinUsersOne(t *testing.T) {
	parallelTest(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	scoreAt := func(v float64, at time.Time) *ent.EdgeScore {
		s := v
		r := v
		return &ent.EdgeScore{CompositeScore: &s, Reachability: &r, ComputedAt: at}
	}
	score := func(v float64) *ent.EdgeScore {
		return scoreAt(v, now)
	}
	cand := func(id int, code string, prio int) *ent.EdgeCandidate {
		return &ent.EdgeCandidate{ID: id, Code: code, Priority: prio}
	}
	a1, a2, a3 := cand(1, "a1", 1), cand(2, "a2", 2), cand(3, "a3", 3)
	sh1, sh2 := cand(4, "s1", 0), cand(5, "s2", 1)
	scores := map[string]*ent.EdgeScore{
		"a1": score(0.60),
		"a2": score(0.50),
		"a3": score(0.40),
		"s1": score(0.99), // shadow 高分也不得越权进 TopK
		"s2": score(0.95),
	}

	// 1. ExploreRatioPct=0 时绝不输出 shadow
	got := selectEdgeCandidatesForSubscription(1, 2, "global", now, contracts.EdgePoolPolicy{TopK: 2, ExploreRatioPct: 0, MinUsers: 1}, []*ent.EdgeCandidate{a1, a2, a3}, []*ent.EdgeCandidate{sh1, sh2}, scores, nil)
	if len(got) != 2 || got[0].Code != "a1" || got[1].Code != "a2" {
		t.Fatalf("ExploreRatioPct=0 must select only Top-2 active, got %+v", got)
	}

	// 2. active 不足 TopK 时 shadow 仍不得替补 TopK（ExploreRatioPct=0）
	got = selectEdgeCandidatesForSubscription(1, 2, "global", now, contracts.EdgePoolPolicy{TopK: 3, ExploreRatioPct: 0, MinUsers: 1}, []*ent.EdgeCandidate{a1}, []*ent.EdgeCandidate{sh1}, scores, nil)
	if len(got) != 1 || got[0].Code != "a1" {
		t.Fatalf("shadow must not backfill TopK when active < TopK, got %+v", got)
	}

	// 3. ExploreRatioPct=100 时 TopK 在前、shadow 仅追加在 TopK 之后的探索槽
	got = selectEdgeCandidatesForSubscription(1, 2, "global", now, contracts.EdgePoolPolicy{TopK: 2, ExploreRatioPct: 100, MinUsers: 3}, []*ent.EdgeCandidate{a1, a2}, []*ent.EdgeCandidate{sh1}, scores, nil)
	if len(got) != 3 || got[0].Code != "a1" || got[1].Code != "a2" || got[2].Code != "s1" {
		t.Fatalf("expected [a1 a2 s1], got %+v", got)
	}

	// 4. 找出 slots==0 的小时：验证 MinUsers=1 && ExploreRatioPct>0 && len(shadow)>0 保底 1 探索槽（不替 TopK），而 MinUsers=3 不保底
	var zeroSlotTime time.Time
	for h := 0; h < 200; h++ {
		ts := now.Add(time.Duration(h) * time.Hour)
		hv := fnv.New64a()
		fmt.Fprintf(hv, "%d:%d:%s:%d", 9, 10, "cn:ct:gd", ts.UTC().Truncate(time.Hour).Unix())
		if int(hv.Sum64()%100) >= 20 { // actualTopK=2 * ExploreRatioPct=10 = 20
			zeroSlotTime = ts
			break
		}
	}
	if zeroSlotTime.IsZero() {
		t.Fatal("failed to find zero-slot hour")
	}
	zeroSlotScores := map[string]*ent.EdgeScore{
		"a1": scoreAt(0.60, zeroSlotTime),
		"a2": scoreAt(0.50, zeroSlotTime),
		"a3": scoreAt(0.40, zeroSlotTime),
		"s1": scoreAt(0.99, zeroSlotTime),
		"s2": scoreAt(0.95, zeroSlotTime),
	}
	gotMin3 := selectEdgeCandidatesForSubscription(9, 10, "cn:ct:gd", zeroSlotTime, contracts.EdgePoolPolicy{TopK: 2, ExploreRatioPct: 10, MinUsers: 3}, []*ent.EdgeCandidate{a1, a2, a3}, []*ent.EdgeCandidate{sh1}, zeroSlotScores, nil)
	if len(gotMin3) != 2 || gotMin3[0].Code != "a1" || gotMin3[1].Code != "a2" {
		t.Fatalf("MinUsers=3 on zero-slot hour must not explore, got %+v", gotMin3)
	}
	gotMin1 := selectEdgeCandidatesForSubscription(9, 10, "cn:ct:gd", zeroSlotTime, contracts.EdgePoolPolicy{TopK: 2, ExploreRatioPct: 10, MinUsers: 1}, []*ent.EdgeCandidate{a1, a2, a3}, []*ent.EdgeCandidate{sh1}, zeroSlotScores, nil)
	if len(gotMin1) != 3 || gotMin1[0].Code != "a1" || gotMin1[1].Code != "a2" || gotMin1[2].Code != "s1" {
		t.Fatalf("MinUsers=1 on zero-slot hour must guarantee 1 shadow explore slot after TopK, got %+v", gotMin1)
	}

	// 5. len(active)==0 && MinUsers=1 && ExploreRatioPct>0 时只出 1 个探索槽（不替满 TopK）
	gotNoActive := selectEdgeCandidatesForSubscription(9, 10, "cn:ct:gd", zeroSlotTime, contracts.EdgePoolPolicy{TopK: 3, ExploreRatioPct: 10, MinUsers: 1}, nil, []*ent.EdgeCandidate{sh1, sh2}, zeroSlotScores, nil)
	if len(gotNoActive) != 1 || (gotNoActive[0].Code != "s1" && gotNoActive[0].Code != "s2") {
		t.Fatalf("no active with MinUsers=1 must yield only 1 shadow explore slot, got %+v", gotNoActive)
	}

	// 6. 脏值边界：TopK<=0 回落默认 3、ExploreRatioPct<0 仅出 TopK 且不崩溃
	gotDirty := selectEdgeCandidatesForSubscription(1, 2, "global", now, contracts.EdgePoolPolicy{TopK: 0, ExploreRatioPct: -5, MinUsers: 1}, []*ent.EdgeCandidate{a1, a2}, []*ent.EdgeCandidate{sh1}, scores, nil)
	if len(gotDirty) != 2 || gotDirty[0].Code != "a1" || gotDirty[1].Code != "a2" {
		t.Fatalf("dirty policy handling failed: %+v", gotDirty)
	}

	// 7. 超过 24h 的过期 EdgeScore 必须忽略：高分过期候选不得优于低分新鲜候选，全过期时退回 Priority/ID
	staleScores := map[string]*ent.EdgeScore{
		"a1": scoreAt(0.99, now.Add(-25*time.Hour)),
		"a2": scoreAt(0.10, now),
		"a3": scoreAt(0.80, now),
	}
	gotStale := selectEdgeCandidatesForSubscription(1, 2, "global", now, contracts.EdgePoolPolicy{TopK: 2, ExploreRatioPct: 0, MinUsers: 1}, []*ent.EdgeCandidate{a1, a2, a3}, nil, staleScores, nil)
	if len(gotStale) != 2 || gotStale[0].Code != "a3" || gotStale[1].Code != "a2" {
		t.Fatalf("stale EdgeScore >24h must be ignored in favor of fresh scores, got %+v", gotStale)
	}
	allStale := map[string]*ent.EdgeScore{
		"a1": scoreAt(0.10, now.Add(-25*time.Hour)),
		"a2": scoreAt(0.99, now.Add(-25*time.Hour)),
		"a3": scoreAt(0.80, now.Add(-25*time.Hour)),
	}
	gotAllStale := selectEdgeCandidatesForSubscription(1, 2, "global", now, contracts.EdgePoolPolicy{TopK: 2, ExploreRatioPct: 0, MinUsers: 1}, []*ent.EdgeCandidate{a1, a2, a3}, nil, allStale, nil)
	if len(gotAllStale) != 2 || gotAllStale[0].Code != "a1" || gotAllStale[1].Code != "a2" {
		t.Fatalf("all-stale EdgeScore must fall back to Priority/ID [a1 a2], got %+v", gotAllStale)
	}
}

func TestShareLinkTLSFingerprintUserAgentAndXPadding(t *testing.T) {
	parallelTest(t)
	port := 443
	cred := &ent.Credential{UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9", Password: "secret"}
	wsNode := &ent.Node{
		ID: 11, Port: &port, Protocol: "vless", Network: "ws", Security: "tls",
		Settings: map[string]any{"ws_path": "/ws", "ws_host": "cdn.example.test", "ws_user_agent": "CustomWS/1.0"},
	}
	rawWS, err := shareLink(wsNode, subscriptionDial{server: "104.16.0.1", sni: "cdn.example.test"}, cred, "ws-tls", nil)
	if err != nil {
		t.Fatal(err)
	}
	uWS, err := url.Parse(rawWS)
	if err != nil {
		t.Fatal(err)
	}
	if uWS.Query().Get("fp") != "chrome" || uWS.Query().Get("User-Agent") != "CustomWS/1.0" {
		t.Fatalf("TLS WS fp/UA mismatch: %s", rawWS)
	}

	xhNode := &ent.Node{
		ID: 12, Port: &port, Protocol: "vless", Network: "xhttp", Security: "tls",
		Settings: map[string]any{
			"xhttp_path":              "/xh",
			"xhttp_mode":              "packet-up",
			"xhttp_host":              "cdn.example.test",
			"tls_fingerprint":         "firefox",
			"xhttp_user_agent":        "CustomXH/2.0",
			"xhttp_padding_bytes":     "100-1000",
			"xhttp_padding_obfs_mode": true,
			"xhttp_padding_key":       "pad_k",
			"xhttp_padding_header":    "Referer",
			"xhttp_padding_placement": "queryInHeader",
		},
	}
	rawXH, err := shareLink(xhNode, subscriptionDial{server: "104.16.0.2", sni: "cdn.example.test"}, cred, "xh-tls", nil)
	if err != nil {
		t.Fatal(err)
	}
	uXH, err := url.Parse(rawXH)
	if err != nil {
		t.Fatal(err)
	}
	q := uXH.Query()
	if q.Get("fp") != "firefox" || q.Get("User-Agent") != "CustomXH/2.0" ||
		q.Get("xPaddingBytes") != "100-1000" || q.Get("xPaddingObfsMode") != "true" ||
		q.Get("xPaddingKey") != "pad_k" || q.Get("xPaddingHeader") != "Referer" || q.Get("xPaddingPlacement") != "queryInHeader" {
		t.Fatalf("TLS XHTTP fp/UA/xPadding mismatch: %s", rawXH)
	}

	// 验证 renderSubscriptionEntries 使用 EnsureEdgeRouteSalt + EdgeCandidateRoutePrefix 为 WS/XHTTP/gRPC 生成不透明前缀且不依赖 /w/
	s, _, _ := setupGate(t)
	ctx := t.Context()
	salt, err := s.Store.EnsureEdgeRouteSalt(ctx)
	if err != nil || salt == "" {
		t.Fatalf("EnsureEdgeRouteSalt failed: %v", err)
	}
	c1 := &ent.EdgeCandidate{Code: "abcd0001", Addr: "104.16.10.1", Label: "C1"}
	c2 := &ent.EdgeCandidate{Code: "abcd0002", Addr: "104.16.10.2", Label: "C2"}
	grpcNode := &ent.Node{ID: 13, Port: &port, Protocol: "vless", Network: contracts.EdgeTransportGRPC, Security: "tls", Settings: map[string]any{"cdn_host": "cdn.example.test"}}
	es := []subscriptionEntry{
		{Entry: Entry{Name: "WS-1", EdgeCandidateCode: c1.Code}, node: wsNode, credential: cred, candidate: c1, linkTag: "tag01"},
		{Entry: Entry{Name: "WS-2", EdgeCandidateCode: c2.Code}, node: wsNode, credential: cred, candidate: c2, linkTag: ""},
		{Entry: Entry{Name: "XH-1", EdgeCandidateCode: c1.Code}, node: xhNode, credential: cred, candidate: c1, linkTag: "tag01"},
		{Entry: Entry{Name: "GR-1", EdgeCandidateCode: c1.Code}, node: grpcNode, credential: cred, candidate: c1, linkTag: "tag01"},
		{Entry: Entry{Name: "GR-2", EdgeCandidateCode: c2.Code}, node: grpcNode, credential: cred, candidate: c2, linkTag: ""},
	}
	rendered := s.renderSubscriptionEntries(ctx, es)
	hexPathRe := regexp.MustCompile(`^/s/[0-9a-f]{12}/`)
	hexGRPCRe := regexp.MustCompile(`^s[0-9a-f]{12}(?:-tag01)?$`)
	for i, item := range rendered {
		if item.Error != "" {
			t.Fatalf("entry %d render error: %s", i, item.Error)
		}
		if strings.Contains(item.URI, "/w/") || strings.Contains(item.URI, "w-") {
			t.Fatalf("entry %d leaked legacy /w/ prefix: %s", i, item.URI)
		}
		u, err := url.Parse(item.URI)
		if err != nil {
			t.Fatal(err)
		}
		if es[i].node.Network == contracts.EdgeTransportGRPC {
			svc := u.Query().Get("serviceName")
			pp, lp := contracts.EdgeCandidateRoutePrefix(salt, int64(es[i].node.ID), es[i].candidate.Code, contracts.EdgeTransportGRPC)
			wantSvc := lp + es[i].linkTag
			if es[i].linkTag == "" {
				wantSvc = strings.TrimSuffix(lp, "-")
			}
			if pp != "" || !hexGRPCRe.MatchString(svc) || svc != wantSvc {
				t.Fatalf("gRPC opaque serviceName mismatch: got %q want %q", svc, wantSvc)
			}
		} else {
			p := u.Query().Get("path")
			pp, _ := contracts.EdgeCandidateRoutePrefix(salt, int64(es[i].node.ID), es[i].candidate.Code, es[i].node.Network)
			wantPath := pp + "/" + es[i].linkTag
			if !hexPathRe.MatchString(p) || p != wantPath {
				t.Fatalf("HTTP opaque path mismatch: got %q want %q", p, wantPath)
			}
		}
	}
	// 同节点同 SNI 下，两个不同候选即使 linkTag 为空也必须生成不同路径/服务名
	uWS1, _ := url.Parse(rendered[0].URI)
	uWS2, _ := url.Parse(rendered[1].URI)
	if uWS1.Query().Get("path") == uWS2.Query().Get("path") {
		t.Fatalf("two WS candidates collided on path %q", uWS1.Query().Get("path"))
	}
	uGR1, _ := url.Parse(rendered[3].URI)
	uGR2, _ := url.Parse(rendered[4].URI)
	if uGR1.Query().Get("serviceName") == uGR2.Query().Get("serviceName") {
		t.Fatalf("two gRPC candidates collided on serviceName %q", uGR1.Query().Get("serviceName"))
	}
}

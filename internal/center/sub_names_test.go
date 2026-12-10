package center

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestSubscriptionPlacesAndCandidateNames(t *testing.T) {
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
	s.nameSubscriptionEntries(t.Context(), es)
	want := []string{"🇺🇸 美西 01", "🇺🇸 美西 02", "地区未知 · 备注", "地区未知 · 203.0.113.1", "地区未知 · proxy.example:1080", "地区未知 · 地区未知"}
	for i, e := range es {
		if e.Name != want[i] {
			t.Errorf("entry %d = %q want %q", i, e.Name, want[i])
		}
	}
}

func TestChainedNamesIncludeEntryGate(t *testing.T) {
	s, _, _ := setupGate(t)
	exit := &ent.Exit{Kind: "socks5", Remark: "落地", Address: "203.0.113.2"}
	es := []subscriptionEntry{
		{Entry: Entry{Chained: true}, gate: &ent.Gate{ID: 1, Name: "东京"}, exit: exit},
		{Entry: Entry{Chained: true}, gate: &ent.Gate{ID: 2, Name: "洛杉矶"}, exit: exit},
		{gate: &ent.Gate{ID: 1, Name: "东京"}, node: &ent.Node{Name: "直连节点"}, exit: &ent.Exit{Kind: "freedom"}},
	}
	s.nameSubscriptionEntries(t.Context(), es)
	want := []string{"地区未知 · 东京 → 落地", "地区未知 · 洛杉矶 → 落地", "地区未知 · 直连节点"}
	for i, e := range es {
		if e.Name != want[i] {
			t.Errorf("entry %d = %q want %q", i, e.Name, want[i])
		}
	}
}

func TestSubscriptionInfoLinksUseRemainingAndEffectiveExpiry(t *testing.T) {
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
	s, _, _ := setupGate(t)
	ctx := t.Context()
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "HK"}, "203.0.113.2": {Country: "JP"}}
	hk := &ent.Gate{ID: 1, Name: "港线", PublicHost: "203.0.113.1"}
	jp := &ent.Gate{ID: 2, Name: "日线", PublicHost: "203.0.113.2"}
	preset, ok := s.presetByID(ctx, "vless-reality")
	if !ok {
		t.Fatal("missing REALITY preset")
	}
	base := &ent.Node{ID: 1, Name: hk.Name + " " + preset.Name, Preset: preset.ID, Protocol: "vless", Security: "reality"}
	hkWS := &ent.Node{ID: 2, Name: " 港线 ", Protocol: "vmess", Network: "ws"}
	hkCustom := &ent.Node{ID: 3, Name: "手动命名", Protocol: "trojan", Network: "grpc"}
	jpXHTTP := &ent.Node{ID: 4, Protocol: "vless", Network: "xhttp"}
	jpClone := *jpXHTTP
	es := []subscriptionEntry{
		{gate: hk, node: base},
		{gate: hk, node: hkWS, exit: &ent.Exit{Kind: "freedom"}, edge: &contracts.EdgePoolEntry{Label: "入口甲"}},
		{gate: hk, node: hkCustom},
		{gate: hk, node: hkWS, chain: &ent.Chain{}, exit: &ent.Exit{Kind: "freedom"}},
		{gate: jp, node: jpXHTTP},
		{gate: jp, node: &jpClone, edge: &contracts.EdgePoolEntry{Label: "入口乙"}},
		{gate: jp, node: jpXHTTP, edge: &contracts.EdgePoolEntry{Label: "入口丙"}},
	}
	assertNames := func(es []subscriptionEntry, want []string) {
		t.Helper()
		s.nameSubscriptionEntries(ctx, es)
		got := make([]string, 0, len(es))
		for _, e := range es {
			got = append(got, e.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("names = %q, want %q", got, want)
		}
	}
	assertNames(es, []string{
		"🇭🇰 香港 · 港线 · REALITY", "🇭🇰 香港 · 港线 · VMess-WS · 入口甲", "🇭🇰 香港 · 手动命名", "🇭🇰 香港 · 港线",
		"🇯🇵 日本 · 日线", "🇯🇵 日本 · 日线 · 入口乙", "🇯🇵 日本 · 日线 · 入口丙",
	})
	a := &ent.Node{Protocol: "vless", Network: "grpc"}
	b := &ent.Node{Protocol: "vless", Network: "grpc"}
	assertNames([]subscriptionEntry{{gate: hk, node: a}, {gate: hk, node: a, edge: &contracts.EdgePoolEntry{Label: "备用"}}, {gate: hk, node: b}},
		[]string{"🇭🇰 香港 · 港线 · gRPC 01", "🇭🇰 香港 · 港线 · gRPC · 备用", "🇭🇰 香港 · 港线 · gRPC 02"})
	assertNames([]subscriptionEntry{{gate: hk, node: a}, {gate: hk, node: hkCustom}, {gate: hk, node: b, chain: &ent.Chain{}}},
		[]string{"🇭🇰 香港 · 港线 01", "🇭🇰 香港 · 手动命名", "🇭🇰 香港 · 港线 02"})
}

func TestDisplaySummaryShortTransportTags(t *testing.T) {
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

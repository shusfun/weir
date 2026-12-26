package contracts

import (
	"math"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
)

func splitIdentWords(name string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(name)
	for i, r := range rs {
		if r == '_' || r == '-' {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(r) {
			prev := rs[i-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || nextLower {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

func scanNoIPType(t *testing.T, rt reflect.Type, path string, seen map[reflect.Type]bool) {
	t.Helper()
	for rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt == reflect.TypeOf(net.IP{}) ||
		rt == reflect.TypeOf(netip.Addr{}) ||
		rt == reflect.TypeOf(netip.Prefix{}) ||
		rt == reflect.TypeOf(netip.AddrPort{}) {
		t.Fatalf("forbidden IP type %s at %s", rt, path)
	}
	if rt.Kind() == reflect.Interface {
		t.Fatalf("forbidden interface/any type %s at %s", rt, path)
	}
	switch rt.Kind() {
	case reflect.Slice, reflect.Array:
		scanNoIPType(t, rt.Elem(), path+"[]", seen)
	case reflect.Map:
		scanNoIPType(t, rt.Key(), path+".<key>", seen)
		scanNoIPType(t, rt.Elem(), path+".<val>", seen)
	case reflect.Struct:
		if seen[rt] || rt == reflect.TypeOf(time.Time{}) {
			return
		}
		seen[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			for _, w := range splitIdentWords(f.Name) {
				if w == "ip" || w == "ips" || w == "addr" || w == "addrs" || w == "address" {
					t.Fatalf("forbidden field name %q (word %q) at %s.%s", f.Name, w, path, f.Name)
				}
			}
			tagName := strings.Split(f.Tag.Get("json"), ",")[0]
			if tagName != "" && tagName != "-" {
				for _, w := range splitIdentWords(tagName) {
					if w == "ip" || w == "ips" || w == "addr" || w == "addrs" || w == "address" {
						t.Fatalf("forbidden json tag %q (word %q) at %s.%s", tagName, w, path, f.Name)
					}
				}
			}
			scanNoIPType(t, f.Type, path+"."+f.Name, seen)
		}
	}
}

func TestClientGeoContractsNoIPFields(t *testing.T) {
	roots := []any{
		ClientGeoKey{},
		ClientGeoSample{},
		ClientGeoBatch{},
		ClientGeoCoverage{},
		LiveReport{},
		GeoIPManifest{},
		GeoIPAssetMeta{},
		EdgeFrontClientGeoReply{},
	}
	seen := map[reflect.Type]bool{}
	for _, r := range roots {
		rt := reflect.TypeOf(r)
		scanNoIPType(t, rt, rt.Name(), seen)
	}
}

func TestValidateClientGeoKeyRejectsIPs(t *testing.T) {
	ips := []string{
		"1.2.3.4",
		"192.168.1.1",
		"2001:db8::1",
		"::ffff:1.2.3.4",
		"[2001:db8::1]",
		"[::1]",
	}
	for _, ip := range ips {
		cases := []struct {
			name string
			mod  func(*ClientGeoKey)
		}{
			{"sub", func(k *ClientGeoKey) { k.Subdivision = ip }},
			{"city", func(k *ClientGeoKey) { k.City = ip }},
			{"name", func(k *ClientGeoKey) { k.CityName = ip }},
			{"org", func(k *ClientGeoKey) { k.Org = ip }},
			{"prov", func(k *ClientGeoKey) { k.Province = ip }},
		}
		for _, tc := range cases {
			k := ClientGeoKey{Country: "US"}
			tc.mod(&k)
			if err := ValidateClientGeoKey(k); err == nil {
				t.Errorf("expected ValidateClientGeoKey to reject %s=%q", tc.name, ip)
			}
		}

		now := time.Now().UTC()
		sampleCases := []struct {
			name string
			mod  func(*ClientGeoSample)
		}{
			{"colo", func(s *ClientGeoSample) { s.Colo = ip }},
			{"link_tag", func(s *ClientGeoSample) { s.LinkTag = ip }},
			{"stats_key", func(s *ClientGeoSample) { s.StatsKey = ip }},
		}
		for _, tc := range sampleCases {
			s := ClientGeoSample{
				Source:   ClientGeoSourceEdgeFront,
				Via:      ClientGeoViaEdge,
				NodeID:   1,
				Geo:      ClientGeoKey{Country: "US"},
				LastSeen: now,
			}
			tc.mod(&s)
			if err := s.Validate(); err == nil {
				t.Errorf("expected sample.Validate to reject %s=%q", tc.name, ip)
			}
		}
	}

	// Control characters, bad country/carrier, invalid coordinates.
	badLat := 91.0
	badLon := -181.0
	nan := math.NaN()
	inf := math.Inf(1)
	bads := []ClientGeoKey{
		{Country: "us"},
		{Country: "USA"},
		{Country: "C1"},
		{Country: "CN", Carrier: "att"},
		{Country: "CN", City: "bad\ncity"},
		{Country: "CN", CityName: "bad\x00name"},
		{Country: "CN", City: strings.Repeat("a", MaxClientGeoCityLen+1)},
		{Country: "CN", Lat: &badLat},
		{Country: "CN", Lon: &badLon},
		{Country: "CN", Lat: &nan},
		{Country: "CN", Lon: &inf},
	}
	for i, k := range bads {
		if err := ValidateClientGeoKey(k); err == nil {
			t.Errorf("case %d: expected error for invalid key %+v", i, k)
		}
	}
}

func TestClientGeoKeyAndRound2(t *testing.T) {
	cn := ClientGeoKey{Country: "CN", Subdivision: "shanghai", Province: "shanghai", City: "shanghai", Carrier: "ct", ASN: 4134}
	if got := cn.Key(); got != "CN:shanghai:shanghai:ct:AS4134" {
		t.Fatalf("unexpected CN key: %q", got)
	}
	us := ClientGeoKey{Country: "US", Subdivision: "ca", City: "san-jose", ASN: 13335}
	if got := us.Key(); got != "US:ca:san-jose:AS13335" {
		t.Fatalf("unexpected US key: %q", got)
	}
	if got := (ClientGeoKey{}).Key(); got != "unk" {
		t.Fatalf("unexpected empty key: %q", got)
	}
	if got := Round2CoarseCoord(37.7749); got != 37.77 {
		t.Fatalf("unexpected round2: %v", got)
	}
	if got := Round2CoarseCoord(-0.001); got != 0 || math.Signbit(got) {
		t.Fatalf("unexpected round2 negative zero: %v", got)
	}
}

func TestClientGeoBatchValidate(t *testing.T) {
	now := time.Now().UTC()
	valid := ClientGeoBatch{
		GateID:   1,
		SentAt:   now,
		WindowMS: ClientGeoBatchWindowMS,
		Samples: []ClientGeoSample{
			{
				Source:     ClientGeoSourceXray,
				Via:        ClientGeoViaDirect,
				NodeID:     1,
				StatsKey:   "u1-k1",
				Geo:        ClientGeoKey{Country: "US", Subdivision: "ca", City: "san-jose", CityName: "San Jose"},
				Clients:    1,
				BytesKnown: false,
				LastSeen:   now,
			},
			{
				Source:     ClientGeoSourceSingBox,
				Via:        ClientGeoViaDirect,
				NodeID:     2,
				Geo:        ClientGeoKey{Country: "JP"},
				Clients:    2,
				BytesKnown: true,
				Up:         10,
				Down:       20,
				LastSeen:   now,
			},
			{
				Source:     ClientGeoSourceEdgeFront,
				Via:        ClientGeoViaEdge,
				NodeID:     3,
				LinkTag:    "lnk-1",
				Colo:       "HKG",
				Geo:        ClientGeoKey{Country: "CN", Carrier: "ct"},
				Clients:    1,
				BytesKnown: true,
				Up:         5,
				Down:       10,
				LowGoodput: 1,
				LastSeen:   now,
			},
		},
		Coverage: []ClientGeoCoverage{
			{Source: ClientGeoSourceSingBox, NodeID: 4, Status: ClientGeoCoverageUnsupportedProtocol, Reason: "WireGuard"},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid batch, got %v", err)
	}

	// Xray with empty StatsKey rejected.
	bad := valid
	bad.Samples = []ClientGeoSample{{
		Source: ClientGeoSourceXray, Via: ClientGeoViaDirect, NodeID: 1,
		Geo: ClientGeoKey{Country: "US"}, LastSeen: now,
	}}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for xray empty stats_key")
	}

	// BytesKnown=false with non-zero bytes rejected.
	bad.Samples = []ClientGeoSample{{
		Source: ClientGeoSourceXray, Via: ClientGeoViaDirect, NodeID: 1, StatsKey: "k",
		Geo: ClientGeoKey{Country: "US"}, BytesKnown: false, Down: 1, LastSeen: now,
	}}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for bytes_known=false with non-zero bytes")
	}

	// EdgeFront with StatsKey rejected.
	bad.Samples = []ClientGeoSample{{
		Source: ClientGeoSourceEdgeFront, Via: ClientGeoViaEdge, NodeID: 3, StatsKey: "k",
		Geo: ClientGeoKey{Country: "US"}, LastSeen: now,
	}}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for edgefront non-empty stats_key")
	}
}

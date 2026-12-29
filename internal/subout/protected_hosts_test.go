package subout

import "testing"

func TestProtectedHostDomainMatchingAndSuffixCoverage(t *testing.T) {
	hosts := []ProtectedHost{
		{Host: "weir.example.net", Source: "center_origin"},
	}

	cases := []struct {
		name      string
		kind      string
		value     string
		wantMatch bool
		wantCover bool
	}{
		{name: "exact domain", kind: "domain", value: "weir.example.net", wantMatch: true, wantCover: false},
		{name: "exact domain case and trailing dot", kind: "domain", value: " WEIR.EXAMPLE.NET. ", wantMatch: true, wantCover: false},
		{name: "domain_suffix exact", kind: "domain_suffix", value: "WEIR.example.net.", wantMatch: true, wantCover: false},
		{name: "short suffix exact", kind: "suffix", value: "weir.example.net", wantMatch: true, wantCover: false},
		{name: "domain_suffix parent", kind: "domain_suffix", value: "example.net", wantMatch: false, wantCover: true},
		{name: "short suffix parent case dot", kind: "suffix", value: " EXAMPLE.NET. ", wantMatch: false, wantCover: true},
		{name: "sibling domain", kind: "domain", value: "quick.example.net", wantMatch: false, wantCover: false},
		{name: "sibling suffix", kind: "domain_suffix", value: "quick.example.net", wantMatch: false, wantCover: false},
		{name: "non-boundary suffix", kind: "domain_suffix", value: "uapp.fun", wantMatch: false, wantCover: false},
		{name: "domain_keyword never matches", kind: "domain_keyword", value: "weir", wantMatch: false, wantCover: false},
		{name: "short keyword never matches", kind: "keyword", value: "weir.example.net", wantMatch: false, wantCover: false},
		{name: "domain parent does not cover", kind: "domain", value: "example.net", wantMatch: false, wantCover: false},
		{name: "ip_cidr on domain host", kind: "ip_cidr", value: "203.0.113.7/32", wantMatch: false, wantCover: false},
		{name: "empty value", kind: "domain", value: "   ", wantMatch: false, wantCover: false},
		{name: "unknown kind", kind: "geoip", value: "cn", wantMatch: false, wantCover: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MatchesProtectedHost(hosts, tc.kind, tc.value)
			if ok != tc.wantMatch {
				t.Fatalf("MatchesProtectedHost(%q, %q) ok=%v, want %v (got=%+v)", tc.kind, tc.value, ok, tc.wantMatch, got)
			}
			if ok && (got.Host != "weir.example.net" || got.Source != "center_origin") {
				t.Fatalf("MatchesProtectedHost(%q, %q) = %+v, want center_origin weir.example.net", tc.kind, tc.value, got)
			}

			cover, covered := CoveredByProtectedSuffix(hosts, tc.kind, tc.value)
			if covered != tc.wantCover {
				t.Fatalf("CoveredByProtectedSuffix(%q, %q) ok=%v, want %v (got=%+v)", tc.kind, tc.value, covered, tc.wantCover, cover)
			}
			if covered && (cover.Host != "weir.example.net" || cover.Source != "center_origin") {
				t.Fatalf("CoveredByProtectedSuffix(%q, %q) = %+v, want center_origin weir.example.net", tc.kind, tc.value, cover)
			}
		})
	}
}

func TestProtectedHostIPMatching(t *testing.T) {
	hosts := []ProtectedHost{
		{Host: "203.0.113.7", Source: "admin_list"},
		{Host: "2001:db8::1", Source: "center_origin"},
	}

	cases := []struct {
		name      string
		kind      string
		value     string
		wantMatch bool
		wantHost  string
	}{
		{name: "ipv4 /32", kind: "ip_cidr", value: "203.0.113.7/32", wantMatch: true, wantHost: "203.0.113.7"},
		{name: "ipv4 bare", kind: "ip_cidr", value: "203.0.113.7", wantMatch: true, wantHost: "203.0.113.7"},
		{name: "ipv4 /24 wider", kind: "ip_cidr", value: "203.0.113.0/24", wantMatch: false},
		{name: "ipv4 /31 wider", kind: "ip_cidr", value: "203.0.113.6/31", wantMatch: false},
		{name: "ipv4-mapped ipv6 /128", kind: "ip_cidr", value: "::ffff:203.0.113.7/128", wantMatch: true, wantHost: "203.0.113.7"},
		{name: "ipv4-mapped ipv6 /120 wider", kind: "ip_cidr", value: "::ffff:203.0.113.0/120", wantMatch: false},
		{name: "ipv4 other /32", kind: "ip_cidr", value: "203.0.113.8/32", wantMatch: false},
		{name: "ipv6 /128", kind: "ip_cidr", value: "2001:db8::1/128", wantMatch: true, wantHost: "2001:db8::1"},
		{name: "ipv6 expanded /128", kind: "ip_cidr", value: "2001:0db8:0000:0000:0000:0000:0000:0001/128", wantMatch: true, wantHost: "2001:db8::1"},
		{name: "ipv6 bare bracketed", kind: "ip_cidr", value: "[2001:db8::1]", wantMatch: true, wantHost: "2001:db8::1"},
		{name: "ipv6 /64 wider", kind: "ip_cidr", value: "2001:db8::/64", wantMatch: false},
		{name: "ipv6 /127 wider", kind: "ip_cidr", value: "2001:db8::/127", wantMatch: false},
		{name: "ipv4 invalid", kind: "ip_cidr", value: "not-an-ip/32", wantMatch: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MatchesProtectedHost(hosts, tc.kind, tc.value)
			if ok != tc.wantMatch {
				t.Fatalf("MatchesProtectedHost(%q, %q) ok=%v, want %v (got=%+v)", tc.kind, tc.value, ok, tc.wantMatch, got)
			}
			if ok && got.Host != tc.wantHost {
				t.Fatalf("MatchesProtectedHost(%q, %q) host=%q, want %q", tc.kind, tc.value, got.Host, tc.wantHost)
			}
			if _, covered := CoveredByProtectedSuffix(hosts, "domain_suffix", tc.value); covered {
				t.Fatalf("CoveredByProtectedSuffix should be false for IP value %q", tc.value)
			}
		})
	}
}

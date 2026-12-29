package subout

import (
	"slices"
	"strings"
	"testing"
)

func TestCNDomainsNoGenericTLD(t *testing.T) {
	allowedTLDs := []string{"cn", "xn--fiqs8s", "xn--fiqz9s"}
	var bad []string
	for _, entry := range CNDomains() {
		if !strings.Contains(entry, ".") && !slices.Contains(allowedTLDs, entry) {
			bad = append(bad, entry)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("cn-domains.txt contains disallowed single-label TLDs: %v", bad)
	}
	for _, host := range []string{"gptniubi.top", "example.wang"} {
		if suffix, ok := MatchCNDomain(host); ok {
			t.Fatalf("expected %q NOT to match CN domain list, matched %q", host, suffix)
		}
	}
	for _, host := range []string{"www.baidu.com", "a.cn"} {
		if _, ok := MatchCNDomain(host); !ok {
			t.Fatalf("expected %q to match CN domain list", host)
		}
	}
}

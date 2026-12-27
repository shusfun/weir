package center

import (
	"slices"
	"testing"
)

func TestAILoginDomains(t *testing.T) {
	withCF := mergedAIDomains(true)
	withoutCF := mergedAIDomains(false)

	if !slices.Contains(withCF, "challenges.cloudflare.com") {
		t.Fatalf("mergedAIDomains(true) must contain challenges.cloudflare.com, got %v", withCF)
	}
	if slices.Contains(withoutCF, "challenges.cloudflare.com") {
		t.Fatalf("mergedAIDomains(false) must not contain challenges.cloudflare.com, got %v", withoutCF)
	}
	for _, removed := range []string{"www.googleapis.com", "ssl.gstatic.com"} {
		if slices.Contains(withCF, removed) {
			t.Fatalf("mergedAIDomains(true) must not contain %q, got %v", removed, withCF)
		}
		if slices.Contains(withoutCF, removed) {
			t.Fatalf("mergedAIDomains(false) must not contain %q, got %v", removed, withoutCF)
		}
	}
	if slices.Contains(aiLoginDomains(), "challenges.cloudflare.com") {
		t.Fatalf("aiLoginDomains() must not contain challenges.cloudflare.com")
	}
	if !slices.Equal(aiExtendedLoginDomains(), []string{"challenges.cloudflare.com"}) {
		t.Fatalf("unexpected aiExtendedLoginDomains(): %v", aiExtendedLoginDomains())
	}

	assertUnique := func(label string, list []string) {
		t.Helper()
		seen := make(map[string]bool, len(list))
		for _, d := range list {
			if seen[d] {
				t.Fatalf("%s contains duplicate domain %q", label, d)
			}
			seen[d] = true
		}
	}
	assertUnique("mergedAIDomains(true)", withCF)
	assertUnique("mergedAIDomains(false)", withoutCF)
}

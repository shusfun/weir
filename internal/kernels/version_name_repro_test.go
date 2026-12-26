package kernels

import (
	"context"
	"strings"
	"testing"
)

// Cache directories, download tags and artifact lookups must name a parseable numeric version;
// path-safe words such as "latest" would otherwise become cache entries that sort and compare as nothing.
func TestKernelReferencesRejectNonNumericVersions(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	for _, v := range []string{"latest", "alpha", "26.x.1", "v", "1..2", "Prerelease-Alpha"} {
		if _, err := c.path("xray", v, "amd64"); err == nil {
			t.Errorf("cache path accepted version %q", v)
		}
		// The context is cancelled so a version that slips past validation fails fast instead of reaching GitHub.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := (Fetcher{}).Fetch(ctx, "xray", v, "amd64"); err == nil || !strings.Contains(err.Error(), "invalid kernel reference") {
			t.Errorf("fetch did not reject version %q before network access: %v", v, err)
		}
		if _, err := (Fetcher{}).ResolveArtifact(ctx, "xray", v, "amd64"); err == nil || !strings.Contains(err.Error(), "invalid kernel reference") {
			t.Errorf("artifact lookup did not reject version %q before network access: %v", v, err)
		}
	}
	for _, v := range []string{"26.12.22", "v1.19.36", "1.13.0-beta.1", "1.12"} {
		if _, err := c.path("xray", v, "amd64"); err != nil {
			t.Errorf("cache path rejected version %q: %v", v, err)
		}
	}
}

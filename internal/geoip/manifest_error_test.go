package geoip

import (
	"strings"
	"testing"
)

func TestManifestErrorUsesChineseAssetLabels(t *testing.T) {
	dir := t.TempDir()
	db := Open(dir)
	t.Cleanup(func() { _ = db.Close() })

	st := db.Status()
	if st.ManifestReady {
		t.Fatalf("expected ManifestReady=false when both assets are missing, got %+v", st)
	}
	const want = "城市库缺分发文件；ASN 库缺分发文件"
	if st.ManifestError != want {
		t.Fatalf("ManifestError = %q, want %q", st.ManifestError, want)
	}
	for _, forbidden := range []string{"city:", "asn:", "city：", "asn：", ";"} {
		if strings.Contains(st.ManifestError, forbidden) {
			t.Fatalf("ManifestError %q must not contain %q", st.ManifestError, forbidden)
		}
	}
}

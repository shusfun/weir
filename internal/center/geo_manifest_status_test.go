package center

import (
	"encoding/json"
	"testing"

	"github.com/shusfun/weir/internal/geoip"
)

func TestGeoRefreshReplyIncludesManifestFields(t *testing.T) {
	parallelTest(t)

	unready := formatGeoRefreshReply(geoip.Status{
		Ready:         true,
		ManifestReady: false,
		ManifestError: "城市库缺分发文件；ASN 库缺分发文件",
	}, false)
	raw, err := json.Marshal(unready)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if val, ok := m["manifest_ready"]; !ok || val != false {
		t.Fatalf("expected manifest_ready=false present in JSON, got %s", raw)
	}
	if m["manifest_error"] != "城市库缺分发文件；ASN 库缺分发文件" {
		t.Fatalf("unexpected manifest_error in JSON: %s", raw)
	}

	ready := formatGeoRefreshReply(geoip.Status{
		Ready:         true,
		ManifestReady: true,
	}, false)
	raw2, err := json.Marshal(ready)
	if err != nil {
		t.Fatal(err)
	}
	var m2 map[string]any
	if err := json.Unmarshal(raw2, &m2); err != nil {
		t.Fatal(err)
	}
	if val, ok := m2["manifest_ready"]; !ok || val != true {
		t.Fatalf("expected manifest_ready=true present in JSON, got %s", raw2)
	}
	if _, ok := m2["manifest_error"]; ok {
		t.Fatalf("expected empty manifest_error omitted in JSON, got %s", raw2)
	}
}

func TestLinkMapJSONIncludesManifestFields(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.GeoDB = hotspotGeoFixture{status: geoip.Status{
		Ready:         true,
		ManifestReady: false,
		ManifestError: "城市库缺分发文件；ASN 库缺分发文件",
	}}
	resp := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap", nil, 200)
	geo, ok := resp["geo"].(map[string]any)
	if !ok {
		t.Fatalf("expected geo object in linkmap response: %+v", resp)
	}
	if val, exists := geo["manifest_ready"]; !exists || val != false {
		t.Fatalf("expected geo.manifest_ready=false in linkmap JSON, got %+v", geo)
	}
	if geo["manifest_error"] != "城市库缺分发文件；ASN 库缺分发文件" {
		t.Fatalf("expected geo.manifest_error in linkmap JSON, got %+v", geo)
	}
}

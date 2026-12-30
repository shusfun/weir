package center

import (
	"testing"

	"github.com/gin-gonic/gin"
)

// 非本人出口的实测落地定位不得给普通用户透出 IP / 运营商 / ASN。
func TestSanitizeProbeSourceGateRedactsPlace(t *testing.T) {
	p := map[string]any{"exit_ip": "198.51.100.9", "error": "x", "probe_source_gate_name": "admin-vps",
		"place": map[string]any{"ip": "198.51.100.9", "org": "ExampleNet", "asn": "AS64500", "country": "US"}}
	sanitizeProbeSourceGate(p, true)
	place := p["place"].(map[string]any)
	if _, ok := p["exit_ip"]; ok || place["ip"] != nil || place["org"] != nil || place["asn"] != nil || place["country"] != "US" {
		t.Fatalf("probe not redacted: %#v", p)
	}
	if p["probe_source_gate_name"] != memberEntryGateLabel {
		t.Fatalf("gate name not replaced: %#v", p)
	}
	own := gin.H{"place": map[string]any{"ip": "198.51.100.9"}}
	if sanitizeProbeSourceGate(own, false); own["place"].(map[string]any)["ip"] == nil {
		t.Fatalf("own exit probe place must be kept: %#v", own)
	}
}

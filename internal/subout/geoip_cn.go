package subout

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
)

// GeoIPCNRuleSetTag is the sing-box rule_set tag for the embedded geoip-cn dataset.
const GeoIPCNRuleSetTag = "geoip-cn"

// Source: APNIC delegated-apnic-latest (snapshot date and SHA-256 recorded in data/geoip-cn.txt header).
//
//go:embed data/geoip-cn.txt
var geoipCNRaw string

var (
	geoipCNOnce  sync.Once
	geoipCNLines []string
)

// GeoIPCNCIDRs returns a cloned slice of the embedded geoip-cn CIDR prefixes.
func GeoIPCNCIDRs() []string {
	geoipCNOnce.Do(func() {
		for line := range strings.SplitSeq(geoipCNRaw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			geoipCNLines = append(geoipCNLines, line)
		}
	})
	return slices.Clone(geoipCNLines)
}

// InlineGeoIPCNRuleSet builds the sing-box inline rule_set entry for geoip-cn.
func InlineGeoIPCNRuleSet() map[string]any {
	return map[string]any{
		"type":  "inline",
		"tag":   GeoIPCNRuleSetTag,
		"rules": []map[string]any{{"ip_cidr": GeoIPCNCIDRs()}},
	}
}

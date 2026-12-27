package subout

import (
	_ "embed"
	"slices"
	"strings"
	"sync"

	"github.com/shusfun/weir/internal/subrender"
)

// GeoIPCNRuleSetTag is the sing-box rule_set tag for the embedded geoip-cn dataset.
const GeoIPCNRuleSetTag = subrender.GeoIPCNRuleSetTag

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
	return subrender.BuildSingboxInlineRuleSet(GeoIPCNRuleSetTag, GeoIPCNCIDRs())
}

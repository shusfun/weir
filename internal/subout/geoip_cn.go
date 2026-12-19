package subout

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
)

// Source: SagerNet/sing-geoip commit b9c5e675b4d5359d4b47f4434fa7ae77e9991306 (geoip-cn).
//
//go:embed data/geoip-cn.txt
var geoipCNRaw string

var (
	geoipCNOnce  sync.Once
	geoipCNLines []string
)

func geoipCNCIDRs() []string {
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

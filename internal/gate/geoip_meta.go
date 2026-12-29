package gate

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/shusfun/weir/packages/contracts"
)

func loadGateGeoMetas(dir string) map[string]contracts.GeoIPAssetMeta {
	out := make(map[string]contracts.GeoIPAssetMeta, len(gateGeoAssetSpecs))
	for _, sp := range gateGeoAssetSpecs {
		raw, err := os.ReadFile(filepath.Join(dir, sp.metaName))
		if err != nil {
			continue
		}
		var meta contracts.GeoIPAssetMeta
		if err := json.Unmarshal(raw, &meta); err != nil { // json-err-tolerated: skip corrupt local geoip metadata so asset is treated as absent
			log.Printf("operation=gate.geoip.load_meta outcome=failed kind=%s reason=%q", sp.kind, err.Error())
			continue
		}
		if meta.Kind != sp.kind || !isLowerHex64(meta.GZSHA256) || !isLowerHex64(meta.RawSHA256) ||
			meta.GZSize <= 0 || meta.GZSize > contracts.MaxGeoIPCompressedBytes ||
			meta.RawSize <= 0 || meta.RawSize > sp.maxRaw {
			continue
		}
		out[sp.kind] = meta
	}
	return out
}
